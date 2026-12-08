// Package ui draws the windows.
//
// The pages are separate files, one per page, and each is a function taking
// the shared *App and the page's own state. MyGo calls a view on the main
// thread for every frame, so a page keeps its state in struct fields and
// reads the app's state through its accessors.
package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"tv-windows/internal/app"
	"tv-windows/internal/model"
	"tv-windows/internal/player"
)

// Root is the window's content: a router over the pages.
type Root struct {
	app    *app.App
	router *ui.Router
	// thumbs caches decoded posters, keyed by URL.
	thumbs *Thumbs
	// toast is the message the last action left, and when it should go.
	toast     string
	toastAt   time.Time
	toastKind toastKind

	// The sidebar's sections fold, so a long source list can be put away.
	sitesOpen bool
	livesOpen bool

	// pages holds the state of each page, made on first use.
	pages pageState
	// lastPage is the router path the config was last written for.
	lastPage string
}

// toastKind colors a message by what it reports.
type toastKind int

const (
	toastInfo toastKind = iota
	toastError
)

// NewRoot wires the pages to an app.
func NewRoot(a *app.App) *Root {
	root := &Root{
		app:       a,
		router:    ui.NewRouter("/home"),
		thumbs:    NewThumbs(a),
		sitesOpen: true,
		livesOpen: true,
	}
	// Every grid reads a -1 as "nothing picked"; the zero value would make
	// the first row open by itself.
	root.pages.browse = newBrowseState()
	root.pages.live.chosen = -1
	root.pages.tvguide.chosen = -1
	root.pages.search.chosen = -1
	return root
}

// View is the window's content.
func (r *Root) View(c *ui.Context) {
	r.shell(c)
}

// Router exposes the router so main can restore the last page.
func (r *Root) Router() *ui.Router { return r.router }

// App exposes the app to the pages.
func (r *Root) App() *app.App { return r.app }

// Thumbs exposes the poster cache to the pages.
func (r *Root) Thumbs() *Thumbs { return r.thumbs }

// Go navigates to a page.
func (r *Root) Go(path string) { r.router.Push(path) }

// notify records a message for the status bar.
func (r *Root) notify(message string, kind toastKind) {
	r.toast = message
	r.toastAt = time.Now()
	r.toastKind = kind
}

// errorf reports an error to the status bar and the log.
func (r *Root) errorf(format string, args ...any) {
	r.notify(fmt.Sprintf(format, args...), toastError)
}

// Thumbs decodes and caches poster images.
//
// Decoding happens on a goroutine per URL and never in the view: a view runs
// every frame, and a network request in it would stall the window.
type Thumbs struct {
	app *app.App

	mu      sync.Mutex
	bitmaps map[string]*ui.Bitmap
	failed  map[string]bool
	pending map[string]bool
}

// NewThumbs makes an empty cache.
func NewThumbs(a *app.App) *Thumbs {
	return &Thumbs{
		app:     a,
		bitmaps: map[string]*ui.Bitmap{},
		failed:  map[string]bool{},
		pending: map[string]bool{},
	}
}

// Get returns the poster for rawURL, starting its download the first time.
//
// It returns nil while the image is missing, failed, or still loading; the
// caller shows a placeholder then.
func (t *Thumbs) Get(c *ui.Context, rawURL string) *ui.Bitmap {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	t.mu.Lock()
	if bitmap, ok := t.bitmaps[rawURL]; ok {
		t.mu.Unlock()
		return bitmap
	}
	if t.failed[rawURL] {
		t.mu.Unlock()
		return nil
	}
	if t.pending[rawURL] {
		t.mu.Unlock()
		return nil
	}
	t.pending[rawURL] = true
	t.mu.Unlock()

	go t.load(rawURL)
	return nil
}

// load downloads one poster.
func (t *Thumbs) load(rawURL string) {
	ctx, cancel := contextWithTimeout()
	defer cancel()

	var bitmap *ui.Bitmap
	response, err := t.app.HTTP.Get(ctx, rawURL, nil)
	if err == nil {
		bitmap, err = ui.DecodeBitmapScaled(response.Body, 512)
	} else if retried, retryErr := t.retry(ctx, rawURL); retryErr == nil {
		bitmap, err = ui.DecodeBitmapScaled(retried, 512)
	}

	t.mu.Lock()
	delete(t.pending, rawURL)
	if err != nil || bitmap == nil {
		t.failed[rawURL] = true
	} else {
		t.bitmaps[rawURL] = bitmap
	}
	t.mu.Unlock()

	if t.app.Window != nil {
		t.app.Window.Invalidate()
	}
}

// retry fetches a poster a second time over plain HTTP when HTTPS failed.
//
// Many of these hosts serve their images over a broken TLS endpoint: the
// same URL over HTTP answers at once. The downgrade is only for a poster, a
// public image an index page already links in the clear, and a category page
// with a wall of empty tiles is the worse outcome.
func (t *Thumbs) retry(ctx context.Context, rawURL string) ([]byte, error) {
	if !strings.HasPrefix(rawURL, "https://") {
		return nil, errNoRetry
	}
	fallback := "http://" + strings.TrimPrefix(rawURL, "https://")
	response, err := t.app.HTTP.Get(ctx, fallback, nil)
	if err != nil {
		return nil, err
	}
	return response.Body, nil
}

// errNoRetry ends retry without a request.
var errNoRetry = errors.New("thumbs: nothing to retry")

// Release drops every decoded poster, for a window that closes.
func (t *Thumbs) Release() {
	t.mu.Lock()
	bitmaps := t.bitmaps
	t.bitmaps = map[string]*ui.Bitmap{}
	t.pending = map[string]bool{}
	t.mu.Unlock()
	for _, bitmap := range bitmaps {
		bitmap.ReleasePixels()
	}
}

// placeholder renders a poster stand-in of the given size.
// placeholder stands in for a poster that has not arrived.
//
// The label is centred so that the same title never appears twice at the
// card's top-left corner, once from the image and once from the caption
// under it.
func placeholder(c *ui.Context, width, height float32, label string) ui.Element {
	return ui.Box(c).Width(width).Height(height).Radius(6).
		Background(c.Theme().Surface).Center().Children(func() {
		ui.Text(c, label).FontSize(11).TextColor(c.Theme().TextMuted).
			TextAlign(ui.Center).MaxLines(2)
	})
}

// poster draws a poster image, falling back to an empty tile.
//
// The placeholder carries no text: the card already writes the name under
// it, and a placeholder that repeats it reads as two titles.
func (r *Root) poster(c *ui.Context, rawURL, name string, width, height float32) ui.Element {
	bitmap := r.thumbs.Get(c, rawURL)
	if bitmap == nil {
		return placeholder(c, width, height, "")
	}
	return ui.Image(c, bitmap).Fit(ui.Cover).Width(width).Height(height).Radius(6)
}

// shorten clips text to a rune count, adding an ellipsis.
//
// Byte slicing would cut a Chinese title mid-rune, so this counts runes.
func shorten(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit <= 1 {
		return string(runes[:limit])
	}
	return string(runes[:limit-1]) + "…"
}

// cleanName strips the tags and entities a source may leave in a title.
//
// model.Vod.GetName does this for a vod the model decoded; a site or a live
// source name skips that path, so the page cleans those here with the same
// rules.
func cleanName(text string) string {
	return model.CleanName(text)
}

// drawVideo renders the player's frame with its controls over it.
func (r *Root) drawVideo(c *ui.Context, engine *player.Engine) ui.Element {
	p := engine.Player()
	if p == nil {
		return placeholder(c, 0, 0, "播放器未就绪")
	}
	return mpv.View(c, p)
}

// contextWithTimeout is the request budget for one poster.
func contextWithTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 20*time.Second)
}

// WindowContent adapts the root to a window's content.
//
// mygo's WindowOptions.Content takes a ui.Content, which ui.View builds; the
// indirection keeps main from importing the ui package under the same name
// as its own alias.
func WindowContent(r *Root) mygo.Content {
	return ui.View(r.View)
}
