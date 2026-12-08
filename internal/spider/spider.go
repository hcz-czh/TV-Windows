// Package spider declares the runtime interface a JS source implements.
//
// The Android app loads a spider from a jar/dex, a .js file, a .py file or a
// node module and calls the same 14 methods on it. The desktop app supports
// the JS runtime only, so this package defines the contract and a loader
// that fails loudly for the runtimes it cannot provide.
//
// Java: catvod/src/main/java/com/github/catvod/crawler/Spider.java
package spider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"tv-windows/internal/model"
)

// ErrUnsupported reports a source whose runtime this app cannot provide.
var ErrUnsupported = errors.New("spider: unsupported runtime")

// UnsupportedError names the runtime that would be needed.
type UnsupportedError struct {
	Kind   string // "dex", "python" or "node"
	Detail string
}

func (e *UnsupportedError) Error() string {
	switch e.Kind {
	case "dex":
		return "spider: DEX sources need the Android runtime"
	case "python":
		return "spider: Python sources need a Python runtime"
	case "node":
		return "spider: node sources need a Node runtime"
	default:
		return "spider: unsupported runtime " + e.Kind
	}
}

// Unwrap lets errors.Is(err, ErrUnsupported) match.
func (e *UnsupportedError) Unwrap() error { return ErrUnsupported }

// Spider is one loaded source instance.
//
// Every method returns the raw JSON text the source produced; the caller
// decodes it into model.Result. An empty return is not an error: the base
// class in Java answers with an empty document.
type Spider interface {
	// Init prepares the instance. Extend is the site's ext field.
	Init(ctx context.Context, extend string) error
	// HomeContent returns categories; HomeVideoContent returns picks.
	HomeContent(ctx context.Context, filter bool) (string, error)
	HomeVideoContent(ctx context.Context) (string, error)
	// CategoryContent returns one page of a category.
	CategoryContent(ctx context.Context, tid, page string, filter bool, extend map[string]string) (string, error)
	// DetailContent returns full records for the given ids.
	DetailContent(ctx context.Context, ids []string) (string, error)
	// SearchContent returns search hits; page is "1" for the first page.
	SearchContent(ctx context.Context, keyword string, quick bool, page string) (string, error)
	// PlayerContent returns the playable target for one episode.
	PlayerContent(ctx context.Context, flag, id string, vipFlags []string) (string, error)
	// LiveContent returns a playlist for a live source.
	LiveContent(ctx context.Context, url string) (string, error)
	// Action runs a source-defined action, usually a URL.
	Action(ctx context.Context, action string) (string, error)
	// IsVideoFormat lets the source override the sniffer.
	IsVideoFormat(ctx context.Context, url string) (bool, error)
	// ManualVideoCheck forces the web player even for a direct stream.
	ManualVideoCheck(ctx context.Context) (bool, error)
	// ProxyUrl returns the local proxy prefix the source should use.
	ProxyURL(ctx context.Context) string
	// Close releases the runtime.
	Close() error
}

// Runtime identifies how a source is loaded.
type Runtime int

const (
	// RuntimeJS is a bundler-packaged JavaScript source.
	RuntimeJS Runtime = iota
	// RuntimeDex is a csp_*.jar, which needs ART.
	RuntimeDex
	// RuntimePython is a .py source.
	RuntimePython
	// RuntimeNode is a node: source.
	RuntimeNode
)

// String names the runtime.
func (r Runtime) String() string {
	switch r {
	case RuntimeJS:
		return "js"
	case RuntimeDex:
		return "dex"
	case RuntimePython:
		return "python"
	case RuntimeNode:
		return "node"
	default:
		return "unknown"
	}
}

// Detect classifies a site's api value.
//
// Java: app/src/main/java/com/fongmi/android/tv/api/loader/SpiderLoader.java
func Detect(api string) Runtime {
	value := strings.TrimSpace(api)
	switch {
	case strings.HasPrefix(value, "csp_"):
		return RuntimeDex
	case strings.HasPrefix(value, "node:"):
		return RuntimeNode
	case strings.HasSuffix(strings.ToLower(value), ".py"):
		return RuntimePython
	default:
		return RuntimeJS
	}
}

// Unsupported builds the error for a runtime this app cannot run.
func Unsupported(api string) error {
	kind := Detect(api).String()
	return &UnsupportedError{Kind: kind, Detail: api}
}

// Factory builds a Spider for a site.
type Factory interface {
	// Supports reports whether this factory can build the site's source.
	Supports(site *model.Site) bool
	// Create builds a spider for the site.
	Create(ctx context.Context, site *model.Site) (Spider, error)
}

// Loader dispatches a site to the factory that supports it.
type Loader struct {
	factories []Factory
}

// NewLoader builds a loader over the given factories, in priority order.
func NewLoader(factories ...Factory) *Loader { return &Loader{factories: factories} }

// Get returns a spider for the site.
func (l *Loader) Get(ctx context.Context, site *model.Site) (Spider, error) {
	if site == nil {
		return nil, fmt.Errorf("%w: no site", ErrUnsupported)
	}
	for _, factory := range l.factories {
		if factory.Supports(site) {
			return factory.Create(ctx, site)
		}
	}
	return nil, Unsupported(site.API)
}

// ProxyResponse is one answer from a source's proxy handler.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/crawler/Spider.java (proxyResult)
type ProxyResponse struct {
	Status int
	Mime   string
	Body   []byte
	// Headers are added to the response, except Content-Length and
	// Transfer-Encoding which the server owns.
	Headers map[string]string
	// Stream is the token of a streamed body, for sources that hand back a
	// reader instead of bytes. Body is empty when it is set.
	Stream string
}
