package jsruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/dop251/goja"

	"tv-windows/internal/model"
	"tv-windows/internal/spider"
)

// Factory builds a JavaScript spider for a site, and the adapter below turns
// the runtime back into the spider.Spider contract.
//
// Android keeps one spider instance per site key and reuses it across calls;
// the desktop app does the same through the cache in Factory, because a pack
// usually caches its own tokens in module state.
//
// Java: app/src/main/java/com/fongmi/android/tv/api/loader/JsLoader.java
type Factory struct {
	// Bundler compiles packs. It is required.
	Bundler *Bundler
	// NewHost builds the bridge for a site. Nil uses a default host.
	NewHost func(site *model.Site) *Host
	// Danmaku receives items a live source pushes.
	Danmaku DanmakuPublisher
	// Log receives diagnostics. Nil discards them.
	Log func(format string, args ...any)

	mu      sync.Mutex
	spiders map[string]*jsSpider
}

// Supports reports whether the site's api is a JavaScript pack.
//
// Only a site that runs its own code can be a spider: the JS source of type
// 3 (a .js pack, or a remote bundle), and nothing else. A type 0, 1, 2 or 4
// site's api is a plain HTTP endpoint the site package calls directly, so
// bundling it as JavaScript only produced a parse error and a site that
// looked broken.
func (f *Factory) Supports(site *model.Site) bool {
	if site == nil || site.Type != 3 {
		return false
	}
	switch spider.Detect(site.API) {
	case spider.RuntimeJS:
		return strings.TrimSpace(site.API) != ""
	default:
		return false
	}
}

// Create builds (or returns the cached) spider for a site.
func (f *Factory) Create(ctx context.Context, site *model.Site) (spider.Spider, error) {
	if !f.Supports(site) {
		return nil, spider.Unsupported(site.API)
	}
	key := site.Key
	if key == "" {
		key = site.API
	}
	f.mu.Lock()
	if existing, ok := f.spiders[key]; ok {
		f.mu.Unlock()
		return existing, nil
	}
	f.mu.Unlock()

	bundle, err := f.Bundler.Build(site.API)
	if err != nil {
		return nil, err
	}
	host := f.newHost(site)
	runtime, err := New(bundle, host)
	if err != nil {
		return nil, err
	}
	instance := &jsSpider{runtime: runtime, site: site, proxyBase: host.ProxyBase}
	if err := instance.Init(ctx, site.Ext); err != nil {
		_ = runtime.Close()
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.spiders == nil {
		f.spiders = map[string]*jsSpider{}
	}
	if existing, ok := f.spiders[key]; ok {
		// Another goroutine won the race; keep its instance and drop ours.
		_ = runtime.Close()
		return existing, nil
	}
	f.spiders[key] = instance
	return instance, nil
}

// newHost builds the bridge for a site.
func (f *Factory) newHost(site *model.Site) *Host {
	if f.NewHost != nil {
		host := f.NewHost(site)
		if host != nil {
			if host.Danmaku == nil {
				host.Danmaku = f.Danmaku
			}
			if host.Log == nil {
				host.Log = f.Log
			}
			return host
		}
	}
	return &Host{SiteKey: site.Key, Danmaku: f.Danmaku, Log: f.Log}
}

// Close releases every cached spider.
func (f *Factory) Close() error {
	f.mu.Lock()
	instances := f.spiders
	f.spiders = nil
	f.mu.Unlock()
	var failure error
	for _, instance := range instances {
		if err := instance.Close(); err != nil && failure == nil {
			failure = err
		}
	}
	return failure
}

// jsSpider adapts a Runtime to spider.Spider.
type jsSpider struct {
	runtime   *Runtime
	site      *model.Site
	proxyBase string

	mu     sync.Mutex
	closed bool
}

// Init calls the pack's init(extend).
func (s *jsSpider) Init(ctx context.Context, extend string) error {
	_, err := s.runtime.Call(ctx, "init", extend)
	return err
}

// HomeContent returns the pack's categories.
func (s *jsSpider) HomeContent(ctx context.Context, filter bool) (string, error) {
	return s.text(ctx, "homeContent", filter)
}

// HomeVideoContent returns the pack's picks.
func (s *jsSpider) HomeVideoContent(ctx context.Context) (string, error) {
	return s.text(ctx, "homeVideoContent")
}

// CategoryContent returns one page of a category.
func (s *jsSpider) CategoryContent(ctx context.Context, tid, page string, filter bool, extend map[string]string) (string, error) {
	return s.text(ctx, "categoryContent", tid, page, filter, extend)
}

// DetailContent returns records for the given ids.
func (s *jsSpider) DetailContent(ctx context.Context, ids []string) (string, error) {
	return s.text(ctx, "detailContent", ids)
}

// SearchContent searches; the pack decides whether page matters.
func (s *jsSpider) SearchContent(ctx context.Context, keyword string, quick bool, page string) (string, error) {
	return s.text(ctx, "searchContent", keyword, quick, page)
}

// PlayerContent returns the playable target for one episode.
func (s *jsSpider) PlayerContent(ctx context.Context, flag, id string, vipFlags []string) (string, error) {
	return s.text(ctx, "playerContent", flag, id, vipFlags)
}

// LiveContent returns a playlist for a live source.
func (s *jsSpider) LiveContent(ctx context.Context, url string) (string, error) {
	return s.text(ctx, "liveContent", url)
}

// Action runs a source defined action.
func (s *jsSpider) Action(ctx context.Context, action string) (string, error) {
	return s.text(ctx, "action", action)
}

// IsVideoFormat forwards the pack's own detector.
func (s *jsSpider) IsVideoFormat(ctx context.Context, url string) (bool, error) {
	value, err := s.runtime.Call(ctx, "isVideoFormat", url)
	if err != nil {
		return false, err
	}
	return ValueBool(value), nil
}

// ManualVideoCheck forwards the pack's web-player hint.
func (s *jsSpider) ManualVideoCheck(ctx context.Context) (bool, error) {
	value, err := s.runtime.Call(ctx, "manualVideoCheck")
	if err != nil {
		return false, err
	}
	return ValueBool(value), nil
}

// ProxyURL returns the local proxy prefix the pack uses.
func (s *jsSpider) ProxyURL(context.Context) string { return s.proxyBase }

// Proxy runs the pack's proxy handler and returns the response parts.
//
// The Android proxy protocol is [status, mime, body, headers]; the desktop
// local server consumes the same shape.
func (s *jsSpider) Proxy(ctx context.Context, params map[string]string) (*spider.ProxyResponse, error) {
	value, err := s.runtime.Call(ctx, "proxy", params)
	if err != nil {
		return nil, err
	}
	return parseProxyResponse(s.runtime, value)
}

// StartDanmaku begins a live danmaku feed for one channel.
func (s *jsSpider) StartDanmaku(ctx context.Context, id string) (func(), error) {
	value, err := s.runtime.Call(ctx, "startDanmaku", id, 0)
	if err != nil {
		return nil, err
	}
	_ = value
	return func() {
		_, _ = s.runtime.Call(context.Background(), "stopDanmaku", 0)
	}, nil
}

// ReadStream pulls the next chunk of a streamed proxy body.
//
// A source that answers proxy() with {$tvStream: token} hands over a reader
// the server pumps; this is the desktop equivalent of the handler chain
// Android keeps between ProxyBody.pull() and the response stream.
func (s *jsSpider) ReadStream(token string, size int) ([]byte, bool, error) {
	if s.runtime.host == nil {
		return nil, false, errors.New("jsruntime: no host bridge")
	}
	return s.runtime.host.ReadStream(token, size)
}

// CloseStream releases a streamed proxy body.
func (s *jsSpider) CloseStream(token string) bool {
	if s.runtime.host == nil {
		return false
	}
	return s.runtime.host.CloseStream(token)
}

// Close releases the runtime.
func (s *jsSpider) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	return s.runtime.Close()
}

// text invokes a method and renders its JSON text result.
func (s *jsSpider) text(ctx context.Context, method string, args ...any) (string, error) {
	value, err := s.runtime.Call(ctx, method, args...)
	if err != nil {
		return "", err
	}
	return ValueString(value), nil
}

// parseProxyResponse validates the array a pack returned.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/crawler/Spider.java:322
func parseProxyResponse(rt *Runtime, value goja.Value) (*spider.ProxyResponse, error) {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return nil, errors.New("Proxy response requires status, MIME and body")
	}
	parsed, err := exportJSON(value)
	if err != nil {
		return nil, fmt.Errorf("jsruntime: invalid proxy response: %w", err)
	}
	items, ok := parsed.([]any)
	if !ok || len(items) < 3 {
		return nil, errors.New("Proxy response requires status, MIME and body")
	}
	status, ok := toInt(items[0])
	if !ok || status < 100 || status > 599 {
		return nil, errors.New("Proxy response status requires an integer from 100 to 599")
	}
	mime, ok := items[1].(string)
	if !ok {
		return nil, errors.New("Proxy response MIME requires a string")
	}
	response := &spider.ProxyResponse{Status: status, Mime: mime}
	switch body := items[2].(type) {
	case string:
		response.Body = []byte(body)
	case []any:
		bytes := make([]byte, len(body))
		for i, item := range body {
			number, ok := toInt(item)
			if !ok || number < 0 || number > 255 {
				return nil, errors.New("Proxy bytes must be integers from 0 to 255")
			}
			bytes[i] = byte(number)
		}
		response.Body = bytes
	case map[string]any:
		token, ok := body["$tvStream"].(string)
		if !ok {
			return nil, errors.New("Proxy response body requires text or bytes")
		}
		response.Stream = token
	case nil:
		response.Body = nil
	default:
		return nil, errors.New("Proxy response body requires text or bytes")
	}
	if len(items) > 3 && items[3] != nil {
		headers, ok := items[3].(map[string]any)
		if !ok {
			return nil, errors.New("Proxy response headers require an object")
		}
		response.Headers = map[string]string{}
		for key, item := range headers {
			switch typed := item.(type) {
			case string:
				response.Headers[key] = typed
			case []any:
				parts := make([]string, 0, len(typed))
				for _, entry := range typed {
					text, ok := entry.(string)
					if !ok {
						return nil, errors.New("Invalid proxy response header")
					}
					parts = append(parts, text)
				}
				response.Headers[key] = strings.Join(parts, ", ")
			default:
				return nil, errors.New("Invalid proxy response header")
			}
		}
	}
	return response, nil
}

// jsonTextOf is a small helper used by tests to decode a bridge reply.
func jsonTextOf(data []byte) map[string]any {
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return out
}
