// Package app holds the state the windows show and the work the pages start.
//
// It sits between the protocol packages (config, site, jsruntime, live, server)
// and the views: a page asks App for data and App keeps the loaded subscription,
// the caches and the playback engine. Nothing here draws; the view package
// does.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"tv-windows/internal/config"
	"tv-windows/internal/jsruntime"
	"tv-windows/internal/live"
	"tv-windows/internal/model"
	"tv-windows/internal/net"
	"tv-windows/internal/player"
	"tv-windows/internal/rules"
	"tv-windows/internal/server"
	"tv-windows/internal/site"
	"tv-windows/internal/spider"
)

// ErrNotReady reports an action before a subscription finished loading.
var ErrNotReady = errors.New("app: no subscription is loaded")

// Subscription is the parsed result of one subscription URL.
type Subscription struct {
	// URL is where the subscription came from, "" for a local file.
	URL string
	// Sites are the playable sources the subscription lists.
	Sites []*model.Site
	// Home is the site the subscription designates as the first one.
	Home *model.Site
	// Parses are the parsers the subscription adds, before the built-in one.
	Parses []*model.Parse
	// Lives are the live sources the subscription carries.
	Lives []*model.Live
	// Rules and Ads are the shared filters, in the order the subscription
	// lists them.
	Rules []*model.Rule
	Ads   []string
	// Headers apply to every request the subscription's sites make.
	Headers []*config.Header
	// Loaded is when the subscription was read.
	Loaded time.Time
}

// App is the running application's state.
type App struct {
	// Dir is the data directory: config, history and the spider cache.
	Dir string
	// HTTP fetches subscriptions and media. The server shares it so that
	// cookies set on a stream reach the next request.
	HTTP *net.Client
	// Server is the local HTTP server sources proxy through.
	Server *server.Server
	// Bundler compiles the JS sources.
	Bundler *jsruntime.Bundler
	// Spiders holds the JS runtimes, one per site.
	Spiders *spider.Loader
	// Factory builds the JS runtimes and owns them for the loader.
	Factory *jsruntime.Factory
	// Site is the site API: home, category, detail, search, player.
	Site *site.API
	// Player is the playback engine, nil until the first play.
	Player *player.Engine

	// Window is the window the pages live in; background work redraws it.
	Window *mygo.Window

	mu         sync.RWMutex
	source     string
	sub        *Subscription
	loading    bool
	loadErr    error
	generation int

	// picks remembers the line chosen per episode, keyed by site and vod.
	picks map[string]int
	// danmaku publishes a site's live comments, nil when none is loaded.
	danmaku jsruntime.DanmakuPublisher
}

// New makes the app state for a data directory.
func New(dir string) *App {
	return &App{
		Dir:   dir,
		picks: map[string]int{},
	}
}

// ConfigPath is where the remembered subscription URL lives.
func (a *App) ConfigPath() string { return filepath.Join(a.Dir, "config.json") }

// Sources returns the loaded subscription, or nil.
func (a *App) Sources() *Subscription {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.sub
}

// Loading reports whether a subscription is being read.
func (a *App) Loading() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.loading
}

// LoadError returns the last load failure, or nil.
func (a *App) LoadError() error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.loadErr
}

// CurrentSource returns the URL of the loaded subscription.
func (a *App) CurrentSource() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.source
}

// Load reads a subscription in the background.
//
// The pages call it from a click handler, which must return before the
// network call finishes; the result arrives through Loaded once the window
// is redrawn.
func (a *App) Load(rawURL string) {
	a.mu.Lock()
	if a.loading {
		a.mu.Unlock()
		return
	}
	a.loading = true
	a.loadErr = nil
	a.source = rawURL
	a.generation++
	generation := a.generation
	a.mu.Unlock()
	a.redraw()

	go func() {
		sub, err := a.read(context.Background(), rawURL)
		a.mu.Lock()
		if generation != a.generation {
			// Another load started; this one's result is stale.
			a.mu.Unlock()
			return
		}
		a.loading = false
		if err != nil {
			a.loadErr = err
		} else {
			a.sub = sub
			a.loadErr = nil
			a.registerSources(sub)
		}
		a.mu.Unlock()
		a.redraw()
	}()
}

// read fetches and parses a subscription URL.
func (a *App) read(ctx context.Context, rawURL string) (*Subscription, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, errors.New("app: the subscription URL is empty")
	}
	trimmed := strings.TrimSpace(rawURL)
	// A local path or file URL reads from disk instead of the network.
	if path, ok := localPath(trimmed); ok {
		body, err := readFile(path)
		if err != nil {
			return nil, err
		}
		return a.parse(ctx, trimmed, body)
	}
	if !isRemote(trimmed) {
		return nil, fmt.Errorf("app: unsupported subscription address %q", trimmed)
	}
	body, err := a.HTTP.Get(ctx, trimmed, nil)
	if err != nil {
		return nil, fmt.Errorf("app: fetch subscription: %w", err)
	}
	return a.parse(ctx, trimmed, body.Text())
}

// parse hands the body to the config loader and shapes the result.
func (a *App) parse(ctx context.Context, rawURL, body string) (*Subscription, error) {
	decoded, err := config.Decode(rawURL, body)
	if err != nil {
		return nil, err
	}
	loader := config.NewLoader(a.fetch, config.NewMemoryStore())
	vod, err := loader.LoadVodText(ctx, rawURL, decoded, config.VodOptions{})
	if err != nil {
		// A subscription without sites may still carry live sources, so a
		// live-only subscription is not an error.
		if live, liveErr := loader.LoadLiveText(ctx, rawURL, decoded, config.LiveOptions{}); liveErr == nil && len(live.Lives) > 0 {
			return &Subscription{
				URL:     rawURL,
				Lives:   live.Lives,
				Rules:   live.Rules,
				Ads:     live.Ads,
				Loaded:  time.Now(),
				Headers: vod.Headers,
			}, nil
		}
		return nil, err
	}
	sub := &Subscription{
		URL:     rawURL,
		Sites:   vod.Sites,
		Home:    vod.Home,
		Parses:  vod.Parses,
		Rules:   vod.Rules,
		Ads:     vod.Ads,
		Headers: vod.Headers,
		Loaded:  time.Now(),
	}
	// The subscription may carry live sources too.
	if liveState, liveErr := loader.LoadLiveText(ctx, rawURL, decoded, config.LiveOptions{}); liveErr == nil {
		sub.Lives = liveState.Lives
	}
	return sub, nil
}

// fetch reads a URL for the config loader.
func (a *App) fetch(ctx context.Context, rawURL string) (string, error) {
	response, err := a.HTTP.Get(ctx, rawURL, nil)
	if err != nil {
		return "", err
	}
	return response.Text(), nil
}

// registerSources publishes every JS site to the local server so that a
// source's proxy() works as soon as the site is used.
func (a *App) registerSources(sub *Subscription) {
	if a.Server == nil || a.Factory == nil {
		return
	}
	table := a.Server.Sources()
	if table == nil {
		return
	}
	for _, s := range sub.Sites {
		if s == nil || !a.Factory.Supports(s) {
			continue
		}
		instance, err := a.Factory.Create(context.Background(), s)
		if err != nil {
			// A site that fails to start stays listed; opening it reports
			// the same error with its own message.
			log.Printf("app: site %s: %v", s.Key, err)
			continue
		}
		if source, ok := instance.(server.Source); ok {
			table.Put(s, source)
		}
	}
	if a.Site != nil {
		a.Site.Rules = rules.New(sub.Rules)
		a.Site.Flags = flagList(sub.Parses)
	}
}

// flagList returns the parser names a source may report as vip flags.
func flagList(parses []*model.Parse) []string {
	flags := make([]string, 0, len(parses))
	for _, p := range parses {
		if p == nil || p.Name == "" {
			continue
		}
		flags = append(flags, p.Name)
	}
	return flags
}

// redraw asks the window for a frame from any goroutine.
func (a *App) redraw() {
	if a.Window == nil {
		return
	}
	a.Window.Invalidate()
}

// FindSite returns the site with the key, or nil.
func (a *App) FindSite(key string) *model.Site {
	sub := a.Sources()
	if sub == nil {
		return nil
	}
	return model.FindSite(sub.Sites, key)
}

// Sites returns the subscription's sites, or nil.
func (a *App) Sites() []*model.Site {
	if sub := a.Sources(); sub != nil {
		return sub.Sites
	}
	return nil
}

// Parses returns the subscription's parsers, or nil.
func (a *App) Parses() []*model.Parse {
	if sub := a.Sources(); sub != nil {
		return sub.Parses
	}
	return nil
}

// Lives returns the subscription's live sources, or nil.
func (a *App) Lives() []*model.Live {
	if sub := a.Sources(); sub != nil {
		return sub.Lives
	}
	return nil
}

// PickLine returns the line remembered for a vod's episode, 0 by default.
func (a *App) PickLine(siteKey, vodID string) int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.picks[pickKey(siteKey, vodID)]
}

// RememberLine records the line chosen for a vod.
func (a *App) RememberLine(siteKey, vodID string, position int) {
	a.mu.Lock()
	a.picks[pickKey(siteKey, vodID)] = position
	a.mu.Unlock()
}

// pickKey names a vod's remembered line.
func pickKey(siteKey, vodID string) string { return siteKey + "\x00" + vodID }

// Playback returns the engine, starting it on first use.
func (a *App) Playback() (*player.Engine, error) {
	a.mu.Lock()
	engine := a.Player
	a.mu.Unlock()
	if engine != nil {
		return engine, nil
	}

	created, err := player.New(func() { a.redraw() })
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	if a.Player != nil {
		// Another goroutine won; keep its engine.
		a.mu.Unlock()
		_ = created.Close()
		return a.Playback()
	}
	a.Player = created
	a.mu.Unlock()
	return created, nil
}

// Close releases the player, the spiders and the server.
func (a *App) Close() {
	a.mu.Lock()
	engine := a.Player
	a.Player = nil
	a.mu.Unlock()
	if engine != nil {
		_ = engine.Close()
	}
	if a.Factory != nil {
		_ = a.Factory.Close()
	}
	if a.Server != nil {
		_ = a.Server.Close()
	}
}

// LiveParser parses a live source's body into channels.
func LiveParser(src *model.Live, body string) {
	live.Parse(src, body)
}
