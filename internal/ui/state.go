package ui

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"tv-windows/internal/model"
	"tv-windows/internal/site"
)

// pageState holds the state of each page.
//
// A page keeps its state across navigation: coming back from a detail to a
// category should not reload the list. Each page therefore owns a struct
// here, and the page functions read and write it.
type pageState struct {
	browse  browseState
	detail  detailState
	play    playState
	search  searchState
	live    liveState
	tvguide channelsState
	setting settingsState
}

// newBrowseState returns the browse state for a fresh app.
//
// chosen starts at -1 rather than the zero value: a grid reads it as "the
// row the user picked", and 0 would open the first item of every list by
// itself, which is how a category page landed straight on a detail page.
func newBrowseState() browseState {
	return browseState{chosen: -1}
}

// load is one async fetch a page started, and what it got.
//
// MyGo calls the view every frame on the main thread, so a page cannot block
// on the network inside it. A page instead starts a goroutine, which writes
// its result here and asks for a frame; the next view reads it.
type load struct {
	// done is closed when the fetch finished, for tests and for a page that
	// must not start a second fetch.
	done chan struct{}
	// result is what the fetch returned, read once done is closed.
	result *model.Result
	err    error
	// key identifies what was fetched, so a page can tell a stale result
	// from a fresh one after its parameters changed.
	key string
}

// fetch runs a source request in the background and reports the result into
// the returned load.
//
// The caller keeps the load and reads it when done is closed; finish is the
// page's own bookkeeping, run on the main thread with the result.
func (r *Root) fetch(key string, request func(ctx context.Context) (*model.Result, error), finish func(*model.Result, error)) *load {
	pending := &load{done: make(chan struct{}), key: key}
	go func() {
		result, err := request(context.Background())
		pending.result = result
		pending.err = err
		close(pending.done)
		// The state the fetch wrote belongs to the view's goroutine, so the
		// bookkeeping runs on the main thread before the next frame.
		mygo.RunOnMain(func() {
			finish(result, err)
			r.redraw()
		})
	}()
	return pending
}

// redraw asks the window for a frame from any goroutine.
func (r *Root) redraw() {
	if r.app.Window != nil {
		r.app.Window.Invalidate()
	}
}

// siteOf returns the site a route names, and an error for a stale link.
func (r *Root) siteOf(route *ui.Route) (*model.Site, error) {
	key := route.Param("key")
	if key == "" {
		return nil, errors.New("缺少站点参数")
	}
	s := r.app.FindSite(key)
	if s == nil {
		return nil, site.ErrNoSite
	}
	return s, nil
}

// siteTitle is the heading of a source's pages.
func (r *Root) siteTitle(s *model.Site) string {
	if s == nil {
		return ""
	}
	return cleanName(s.Name)
}

// notice draws the line a page shows while it has nothing to show.
func notice(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(13).TextColor(color).
		Padding(24, 28).Ellipsis(text)
}

// busy draws the line a page shows while a fetch runs.
func busy(c *ui.Context, text string) ui.Element {
	return ui.Row(c).Padding(24, 28).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Spinner(c)
		ui.Text(c, text).FontSize(13).TextColor(c.Theme().TextMuted)
	})
}

// failed turns a fetch error into the line a page shows.
func (r *Root) failed(c *ui.Context, err error) ui.Element {
	if err == nil {
		err = errors.New("未知错误")
	}
	return notice(c, "加载失败："+shorten(err.Error(), 200), c.Theme().Danger)
}

// empty draws the line a page shows when a fetch returned nothing.
func emptyList(c *ui.Context) ui.Element {
	return notice(c, "没有内容", c.Theme().TextMuted)
}

// toastf reports a message to the status bar.
func (r *Root) toastf(format string, args ...any) {
	r.notify(fmt.Sprintf(format, args...), toastInfo)
}

// SettingsName is the title of the settings page in the sidebar.
const SettingsName = "设置"

// guarded runs a page's action, reporting a panic rather than taking the
// window down with it.
//
// A source's JS can still surprise the bridge, and one broken source must
// not end the app; the status bar says what happened instead.
func (r *Root) guarded(name string, fn func()) {
	defer func() {
		if recovered := recover(); recovered != nil {
			r.errorf("%s: %v", name, recovered)
		}
	}()
	fn()
}

// syncMap is a small concurrent map, for results a background fetch writes
// and the view reads.
type syncMap[K comparable, V any] struct {
	mu     sync.Mutex
	values map[K]V
}

// newSyncMap makes an empty map.
func newSyncMap[K comparable, V any]() *syncMap[K, V] {
	return &syncMap[K, V]{values: map[K]V{}}
}

// Load returns the value and whether it is there.
func (m *syncMap[K, V]) Load(key K) (V, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok
}

// Store writes a value.
func (m *syncMap[K, V]) Store(key K, value V) {
	m.mu.Lock()
	m.values[key] = value
	m.mu.Unlock()
}

// Delete drops a value.
func (m *syncMap[K, V]) Delete(key K) {
	m.mu.Lock()
	delete(m.values, key)
	m.mu.Unlock()
}
