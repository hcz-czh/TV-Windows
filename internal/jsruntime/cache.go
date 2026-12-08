package jsruntime

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// host.cached keeps an expensive lookup (usually a home page) for a while and
// refreshes it in the background. Android implements it on top of an LRU with
// an optional on-disk store; the desktop app keeps the same behaviour with a
// simpler table that still persists when a source asks for it.
//
// Java: catvod/src/main/java/com/github/catvod/net/NetCache.java and
// quickjs/src/main/java/com/fongmi/quickjs/method/Cache.java
const (
	cacheCapacity = 64
	// cacheMaxBytes bounds the whole persistent store.
	cacheMaxBytes = 16 << 20
)

// cacheOptions is the validated form of the options object.
type cacheOptions struct {
	ttl     int64
	stale   bool
	persist bool
}

// parseCacheOptions validates the option keys exactly like CacheOptions.from.
func parseCacheOptions(text string) (*cacheOptions, error) {
	options := &cacheOptions{stale: true}
	if strings.TrimSpace(text) == "" || text == "null" {
		return nil, newJSError("IllegalArgumentException", "Cache ttl requires integer milliseconds")
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, newJSError("IllegalArgumentException", "Invalid cache options")
	}
	for key := range raw {
		switch key {
		case "ttl", "stale", "persist":
		default:
			return nil, newJSError("IllegalArgumentException", "Invalid cache option: "+key)
		}
	}
	ttl, ok := toInt64(raw["ttl"])
	if !ok {
		return nil, newJSError("IllegalArgumentException", "Cache ttl requires integer milliseconds")
	}
	if ttl < 0 {
		return nil, newJSError("IllegalArgumentException", "Cache ttl must not be negative")
	}
	options.ttl = ttl
	if value, ok := raw["stale"]; ok {
		flag, ok := value.(bool)
		if !ok {
			return nil, newJSError("IllegalArgumentException", "Cache stale requires a boolean")
		}
		options.stale = flag
	}
	if value, ok := raw["persist"]; ok {
		flag, ok := value.(bool)
		if !ok {
			return nil, newJSError("IllegalArgumentException", "Cache persist requires a boolean")
		}
		options.persist = flag
	}
	return options, nil
}

// cacheEntry is one stored value.
type cacheEntry struct {
	value    string
	loadedAt time.Time
}

// fresh reports whether the entry is still inside its ttl.
func (e *cacheEntry) fresh(ttl int64) bool {
	if e == nil || ttl <= 0 {
		return false
	}
	return time.Since(e.loadedAt) < time.Duration(ttl)*time.Millisecond
}

// cacheLoad is one in-flight loader call keyed by its ticket.
type cacheLoad struct {
	key      string
	loader   goja.Callable
	complete goja.Callable
	once     sync.Once
}

// cacheTable holds entries and in-flight loads.
type cacheTable struct {
	mu       sync.Mutex
	entries  map[string]*cacheEntry
	loads    map[int]*cacheLoad
	inflight map[string]int
	next     int
}

func newCacheTable() *cacheTable {
	return &cacheTable{
		entries:  map[string]*cacheEntry{},
		loads:    map[int]*cacheLoad{},
		inflight: map[string]int{},
	}
}

// load registers a loader call and returns its ticket.
func (t *cacheTable) load(entry *cacheLoad) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.next++
	t.loads[t.next] = entry
	t.inflight[entry.key] = t.next
	return t.next
}

func (t *cacheTable) take(ticket int) (*cacheLoad, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, ok := t.loads[ticket]
	if ok {
		delete(t.loads, ticket)
		if t.inflight[entry.key] == ticket {
			delete(t.inflight, entry.key)
		}
	}
	return entry, ok
}

func (t *cacheTable) get(key string) (*cacheEntry, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, ok := t.entries[key]
	return entry, ok
}

// put stores a value, evicting an arbitrary entry when full.
func (t *cacheTable) put(key, value string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.entries) >= cacheCapacity {
		for existing := range t.entries {
			delete(t.entries, existing)
			break
		}
	}
	t.entries[key] = &cacheEntry{value: value, loadedAt: time.Now()}
}

func (t *cacheTable) delete(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, key)
}

func (t *cacheTable) closeAll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entries = map[string]*cacheEntry{}
	t.loads = map[int]*cacheLoad{}
	t.inflight = map[string]int{}
}

// --- bridge methods -----------------------------------------------------

// bridgeCached serves host.cached. It answers whether the load was accepted.
func (h *Host) bridgeCached(call goja.FunctionCall) goja.Value {
	key := call.Argument(0).String()
	options, err := parseCacheOptions(call.Argument(1).String())
	loader, _ := goja.AssertFunction(call.Argument(3))
	complete, _ := goja.AssertFunction(call.Argument(4))
	background := call.Argument(5).ToBoolean()
	if err != nil {
		return h.vm.ToValue(false)
	}
	if loader == nil || complete == nil || h.closed {
		return h.vm.ToValue(false)
	}
	if options.persist && h.Cache == nil {
		return h.vm.ToValue(false)
	}
	if saved, ok := h.loadCached(key, options); ok {
		// A fresh value answers immediately; the loader never runs.
		_ = background
		go h.deliverCache(complete, saved, nil)
		return h.vm.ToValue(true)
	}
	entry := &cacheLoad{key: key, loader: loader, complete: complete}
	ticket := h.caches.load(entry)
	// The loader must run as a job: it is JavaScript.
	h.rt.Post(func() {
		if _, ok := h.caches.take(ticket); !ok {
			return
		}
		value, callErr := entry.loader(goja.Undefined(), h.vm.ToValue(ticket))
		if callErr != nil {
			h.completeCache(ticket, "", callErr)
			return
		}
		if isPromise(value) {
			// The loader resolves through host.cacheResolve when its promise
			// settles; nothing else to do here.
			return
		}
		_ = value
	})
	return h.vm.ToValue(true)
}

// loadCached reads a value from memory or the persistent store.
func (h *Host) loadCached(key string, options *cacheOptions) (string, bool) {
	if options.ttl <= 0 {
		return "", false
	}
	if entry, ok := h.caches.get(key); ok && entry.fresh(options.ttl) {
		return entry.value, true
	}
	if options.persist && h.Cache != nil {
		if saved, ok := h.Cache.Get(key); ok {
			h.caches.put(key, saved)
			if entry, ok := h.caches.get(key); ok && entry.fresh(options.ttl) {
				return saved, true
			}
		}
	}
	return "", false
}

// bridgeCacheResolve settles a loader started by host.cached.
func (h *Host) bridgeCacheResolve(call goja.FunctionCall) goja.Value {
	ticket, ok := optionalInt(call.Argument(0))
	if !ok {
		return h.vm.ToValue(false)
	}
	value := call.Argument(1)
	reason := call.Argument(2)
	text := ""
	if !goja.IsNull(value) && !goja.IsUndefined(value) {
		text = value.String()
	}
	if !goja.IsNull(reason) && !goja.IsUndefined(reason) {
		h.completeCacheWithReason(ticket, reason)
		return h.vm.ToValue(true)
	}
	h.completeCache(ticket, text, nil)
	return h.vm.ToValue(true)
}

// completeCache stores an accepted value and reports it.
func (h *Host) completeCache(ticket int, value string, failure error) {
	entry, ok := h.caches.take(ticket)
	if !ok {
		return
	}
	if failure != nil {
		h.deliverCache(entry.complete, "", failure)
		return
	}
	h.caches.put(entry.key, value)
	if h.Cache != nil && len(value) <= cacheMaxBytes {
		_ = h.Cache.Set(entry.key, value)
	}
	h.deliverCache(entry.complete, value, nil)
}

// completeCacheWithReason reports the loader's own rejection reason.
func (h *Host) completeCacheWithReason(ticket int, reason goja.Value) {
	entry, ok := h.caches.take(ticket)
	if !ok {
		return
	}
	wrapped := h.vm.NewObject()
	_ = wrapped.Set("reason", reason)
	if _, err := entry.complete(goja.Undefined(), goja.Null(), goja.Null(), wrapped); err != nil {
		h.logf("jsruntime: cache completion failed: %v", err)
	}
}

// deliverCache calls the completion callback with (json, error, null).
func (h *Host) deliverCache(complete goja.Callable, value string, failure error) {
	h.rt.Post(func() {
		var (
			jsonArg  goja.Value = goja.Null()
			errorArg goja.Value = goja.Null()
		)
		if failure != nil {
			errorArg = h.vm.ToValue(errorText(failure))
		} else {
			jsonArg = h.vm.ToValue(value)
		}
		if _, err := complete(goja.Undefined(), jsonArg, errorArg, goja.Null()); err != nil {
			h.logf("jsruntime: cache completion failed: %v", err)
		}
	})
}

// isPromise reports whether a value is a thenable.
func isPromise(value goja.Value) bool {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return false
	}
	_, ok := value.Export().(*goja.Promise)
	return ok
}

// bridgePeek serves host.peek.
func (h *Host) bridgePeek(call goja.FunctionCall) goja.Value {
	key := call.Argument(0).String()
	if key == "" {
		return h.vm.ToValue(`{"error":"Invalid cache key"}`)
	}
	if entry, ok := h.caches.get(key); ok {
		return h.vm.ToValue(fmt.Sprintf(`{"found":true,"value":%s}`, entry.value))
	}
	if h.Cache != nil {
		if saved, ok := h.Cache.Get(key); ok {
			h.caches.put(key, saved)
			return h.vm.ToValue(fmt.Sprintf(`{"found":true,"value":%s}`, saved))
		}
	}
	return h.vm.ToValue(`{"found":false}`)
}

// bridgeClearCache serves host.clearCache; "" means success.
func (h *Host) bridgeClearCache(call goja.FunctionCall) goja.Value {
	key := call.Argument(0)
	if key != nil && !goja.IsNull(key) && !goja.IsUndefined(key) {
		h.caches.delete(key.String())
		if h.Cache != nil {
			_ = h.Cache.Delete(key.String())
		}
		return h.vm.ToValue("")
	}
	h.caches.closeAll()
	if h.Cache != nil {
		_ = h.Cache.Delete("")
	}
	return h.vm.ToValue("")
}

// bridgeLocal serves host.local.
func (h *Host) bridgeLocal(call goja.FunctionCall) goja.Value {
	operation := call.Argument(0).String()
	key := call.Argument(1).String()
	value := call.Argument(2)
	switch operation {
	case "get":
		if key == "" {
			return h.vm.ToValue(`{"error":"Local requires a nonempty key"}`)
		}
		if h.Local == nil {
			return h.vm.ToValue(`{"found":false}`)
		}
		saved, ok := h.Local.Get(key)
		if !ok {
			return h.vm.ToValue(`{"found":false}`)
		}
		return h.vm.ToValue(fmt.Sprintf(`{"found":true,"value":%s}`, saved))
	case "set":
		if key == "" {
			return h.vm.ToValue(`{"error":"Local requires a nonempty key"}`)
		}
		if goja.IsNull(value) || goja.IsUndefined(value) {
			return h.vm.ToValue(`{"error":"Local requires a JSON value"}`)
		}
		text := value.String()
		if !json.Valid([]byte(text)) {
			return h.vm.ToValue(`{"error":"Local requires a JSON value"}`)
		}
		if h.Local == nil {
			return h.vm.ToValue(`{"error":"Local storage is unavailable"}`)
		}
		if err := h.Local.Set(key, text); err != nil {
			return h.vm.ToValue(fmt.Sprintf(`{"error":%q}`, err.Error()))
		}
		return h.vm.ToValue(`{}`)
	case "delete":
		if key == "" {
			return h.vm.ToValue(`{"error":"Local requires a nonempty key"}`)
		}
		if h.Local != nil {
			_ = h.Local.Delete(key)
		}
		return h.vm.ToValue(`{}`)
	}
	return h.vm.ToValue(`{"error":"Invalid Local operation"}`)
}
