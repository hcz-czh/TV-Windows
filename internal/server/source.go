package server

import (
	"context"
	"fmt"
	"sync"

	"tv-windows/internal/model"
	"tv-windows/internal/spider"
)

// Source is one loaded source the server can proxy for.
//
// The server never loads a source itself: the caller decides when a site is
// started, and registering it here is what makes its proxy reachable. That
// keeps a stale URL from waking up a runtime.
type Source interface {
	Proxy(ctx context.Context, params map[string]string) (*spider.ProxyResponse, error)
	// ReadStream pulls the next chunk of a streamed proxy body. It returns
	// eof once the body is finished.
	ReadStream(token string, size int) ([]byte, bool, error)
	// CloseStream releases a stream token.
	CloseStream(token string) bool
}

// SiteInfo is the part of a site the server needs to build a proxy URL.
type SiteInfo struct {
	Key  string
	Name string
	API  string
}

// SourceTable maps site keys to loaded sources.
//
// Java keeps the same mapping implicitly: BaseLoader.proxy() looks a key up
// through getSpider(). An explicit table is used here because the desktop app
// starts sources lazily from the UI.
type SourceTable struct {
	mu      sync.RWMutex
	sources map[string]loadedSource
}

type loadedSource struct {
	info   SiteInfo
	source Source
}

// NewSourceTable builds an empty table.
func NewSourceTable() *SourceTable {
	return &SourceTable{sources: map[string]loadedSource{}}
}

// Put registers a source under a site key.
func (t *SourceTable) Put(site *model.Site, source Source) {
	if t == nil || site == nil || source == nil || site.Key == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sources[site.Key] = loadedSource{
		info:   SiteInfo{Key: site.Key, Name: site.Name, API: site.API},
		source: source,
	}
}

// Get returns the source registered under key.
func (t *SourceTable) Get(key string) (Source, bool) {
	if t == nil {
		return nil, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	entry, ok := t.sources[key]
	if !ok || entry.source == nil {
		return nil, false
	}
	return entry.source, true
}

// Remove drops a key, which happens when the user switches subscriptions.
func (t *SourceTable) Remove(key string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.sources, key)
}

// Keys lists the registered keys, for diagnostics.
func (t *SourceTable) Keys() []string {
	if t == nil {
		return nil
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	keys := make([]string, 0, len(t.sources))
	for key := range t.sources {
		keys = append(keys, key)
	}
	return keys
}

// ProxyURL builds the address a source hands back to the app for one request.
//
// Java: catvod/src/main/java/com/github/catvod/crawler/Spider.java (proxyUrl)
func (s *Server) ProxyURLFor(key string, params map[string]string) string {
	builder := s.ProxyURL() + "?do=jar&siteKey=" + queryEscape(key)
	for name, value := range params {
		if name == "do" || name == "siteKey" {
			continue
		}
		builder += "&" + queryEscape(name) + "=" + queryEscape(value)
	}
	return builder
}

// errUnknownSource reports a proxy request for a key that is not loaded.
func errUnknownSource(key string) error {
	return fmt.Errorf("server: source %q is not loaded", key)
}
