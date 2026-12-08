// Package config loads subscriptions: the JSON files that carry sites,
// parses and live sources, and the plain text playlists used as live
// sources.
//
// The types and the load order mirror the Android implementation in
// app/src/main/java/com/fongmi/android/tv/api/config.
package config

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"tv-windows/internal/configdecode"
	"tv-windows/internal/model"
)

// Kind is the slot a subscription is stored in. Java: BaseConfig's VOD,
// LIVE and WALL constants.
type Kind int

const (
	// KindVod holds the video on demand sources.
	KindVod Kind = 0
	// KindLive holds the live sources.
	KindLive Kind = 1
	// KindWall holds the wallpaper configuration.
	KindWall Kind = 2
)

// Errors reported by the loaders. They are distinguishable so the UI can
// show a helpful message instead of the raw transport error.
var (
	// ErrEmptyBody is returned when a subscription loads nothing.
	ErrEmptyBody = errors.New("config: empty subscription body")
	// ErrNotJSON is returned when the VOD slot does not hold a JSON object.
	ErrNotJSON = errors.New("config: subscription is not a JSON object")
	// ErrDepotEmpty is returned for a depot entry list with no usable URL.
	ErrDepotEmpty = errors.New("Depot urls is empty")
	// ErrTooDeep is returned when the depot chain loops.
	ErrTooDeep = errors.New("config: depot chain is too deep")
)

// maxDepotDepth bounds the depot chain so a looping subscription fails
// instead of recursing forever.
const maxDepotDepth = 8

// Config is one saved subscription.
//
// Java: app/src/main/java/com/fongmi/android/tv/bean/Config.java
type Config struct {
	ID      int    `json:"id"`
	Type    int    `json:"type"`
	Time    int64  `json:"time"`
	URL     string `json:"url"`
	JSON    string `json:"json"`
	Name    string `json:"name"`
	Logo    string `json:"logo"`
	Home    string `json:"home"`
	Parse   string `json:"parse"`
	Notice  string `json:"notice"`
	Danmaku string `json:"danmaku"`
}

// NewConfig builds an empty subscription for a slot.
func NewConfig(kind Kind) *Config { return &Config{Type: int(kind)} }

// IsEmpty reports whether the subscription has no URL, which is how an
// unset slot is represented.
func (c *Config) IsEmpty() bool { return c == nil || c.URL == "" }

// Desc is the label shown in the subscription list: the name, then the
// URL.
func (c *Config) Desc() string {
	if c == nil {
		return ""
	}
	if c.Name != "" {
		return c.Name
	}
	return c.URL
}

// Touch records the load time, matching Config.update().
func (c *Config) Touch() *Config {
	if c != nil {
		c.Time = time.Now().UnixMilli()
	}
	return c
}

// Store persists subscriptions. The Android app keeps them in Room; the
// Windows build only needs a handful, so the interface is tiny and P0 ships
// an in-memory implementation.
type Store interface {
	// Find returns the saved subscription for url in the given slot, or nil.
	Find(url string, kind Kind) *Config
	// Save inserts or updates one subscription.
	Save(c *Config) error
	// Delete removes the subscription for url in the given slot.
	Delete(url string, kind Kind) error
	// All returns every subscription in the given slot.
	All(kind Kind) []*Config
}

// MemoryStore is the in-memory Store used until the JSON file store lands.
type MemoryStore struct {
	items []*Config
	next  int
}

// NewMemoryStore returns an empty store.
func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

// Find implements Store.
func (s *MemoryStore) Find(rawURL string, kind Kind) *Config {
	for _, item := range s.items {
		if item.URL == rawURL && item.Type == int(kind) {
			return item
		}
	}
	return nil
}

// Save implements Store.
func (s *MemoryStore) Save(c *Config) error {
	if c == nil || c.URL == "" {
		return nil
	}
	if existing := s.Find(c.URL, Kind(c.Type)); existing != nil {
		id := existing.ID
		*existing = *c
		existing.ID = id
		return nil
	}
	s.next++
	c.ID = s.next
	s.items = append(s.items, c)
	return nil
}

// Delete implements Store.
func (s *MemoryStore) Delete(rawURL string, kind Kind) error {
	for i, item := range s.items {
		if item.URL == rawURL && item.Type == int(kind) {
			s.items = append(s.items[:i], s.items[i+1:]...)
			return nil
		}
	}
	return nil
}

// All implements Store.
func (s *MemoryStore) All(kind Kind) []*Config {
	var out []*Config
	for _, item := range s.items {
		if item.Type == int(kind) {
			out = append(out, item)
		}
	}
	return out
}

// Fetcher downloads a subscription body. The HTTP layer arrives with the
// local server in a later phase, so the loaders take the fetch as a
// parameter and tests use a fake.
type Fetcher func(ctx context.Context, rawURL string) (string, error)

// Loader loads subscriptions with a given Fetcher and Store.
type Loader struct {
	Fetch Fetcher
	Store Store
}

// NewLoader builds a loader. A nil store yields an in-memory one.
func NewLoader(fetch Fetcher, store Store) *Loader {
	if store == nil {
		store = NewMemoryStore()
	}
	return &Loader{Fetch: fetch, Store: store}
}

// fetchDecoded downloads a subscription and undoes the transport encoding.
func (l *Loader) fetchDecoded(ctx context.Context, rawURL string) (string, error) {
	if l.Fetch == nil {
		return "", errors.New("config: no fetcher configured")
	}
	body, err := l.Fetch(ctx, rawURL)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(body) == "" {
		return "", ErrEmptyBody
	}
	return configdecode.Verify(rawURL, body)
}

// depotConfig resolves a depot entry to a stored subscription, creating it
// on first use. Java: Config.find(depot, type).
func (l *Loader) depotConfig(depot *model.Depot, kind Kind) *Config {
	if existing := l.Store.Find(depot.GetURL(), kind); existing != nil {
		existing.Name = depot.GetName()
		return existing
	}
	c := NewConfig(kind)
	c.URL = depot.GetURL()
	c.Name = depot.GetName()
	if err := l.Store.Save(c); err != nil {
		return c
	}
	return c
}

// objectFields decodes a subscription body as a JSON object, returning the
// protocol's structured error when the body reports one.
func objectFields(body string) (model.Fields, error) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return nil, ErrEmptyBody
	}
	if trimmed[0] != '{' {
		return nil, ErrNotJSON
	}
	fields, err := model.FieldsOf([]byte(trimmed))
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if fields == nil {
		return nil, ErrNotJSON
	}
	if msg := fields.String("msg"); msg != "" {
		return nil, errors.New(msg)
	}
	return fields, nil
}

// subtitleName is the label used for a live source made from a bare playlist
// URL, matching UriUtil.getName: the path, else the host, else the URL.
func mediaName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	if u.Path != "" && u.Path != "/" {
		return u.Path
	}
	if u.Host != "" {
		return u.Host
	}
	return rawURL
}

// IsJSONObject reports whether the body is a JSON object literal, which is
// how a live subscription distinguishes a JSON config from a playlist.
func IsJSONObject(body string) bool {
	trimmed := strings.TrimSpace(body)
	return trimmed != "" && trimmed[0] == '{'
}

// Decode undoes a subscription's transport encoding.
//
// A subscription arrives as plain JSON, base64, or AES-CBC wrapped hex, and
// the configdecode package knows the three; this helper keeps callers that
// load both the VOD and the live view of one body from importing it.
func Decode(base, body string) (string, error) {
	return configdecode.Verify(base, body)
}
