package ui

import (
	"strings"

	"tv-windows/internal/model"
)

// Restore loads the subscription the app should show and opens the page the
// last run left off on.
//
// The subscription is loaded in the background, so the window paints its
// welcome or its busy state at once and the pages fill in when the fetch
// finishes.
func Restore(r *Root, source string) {
	if r == nil {
		return
	}
	rawURL := strings.TrimSpace(source)
	if rawURL == "" {
		rawURL = r.rememberedURL()
	}
	if rawURL != "" {
		r.loadSubscription(rawURL)
	}

	// The remembered page is only restored once there is something to show;
	// a detail page from a subscription that failed to load would be empty.
	if rawURL == "" {
		return
	}
	page := r.config().Page
	if page == "" || page == "/home" {
		return
	}
	switch {
	case page == "/search", page == "/live", page == "/settings":
		r.router.Push(page)
	case strings.HasPrefix(page, "/live/"), strings.HasPrefix(page, "/site/"):
		r.router.Push(page)
	}
	// A detail or player page is deliberately not restored: it depends on a
	// fetched record, and the list it came from is the honest place to
	// return to.
}

// rememberPageIfChanged records the current page once per change.
//
// The view runs every frame, so the write only happens when the router's
// path changed, and never for a page a restart cannot rebuild.
func (r *Root) rememberPageIfChanged() {
	path := r.router.Path()
	if path == r.lastPage {
		return
	}
	r.lastPage = path
	r.RememberPage()
}

// RememberPage records the page the app is on, for the next start.
func (r *Root) RememberPage() {
	if r == nil {
		return
	}
	path := r.router.Path()
	switch {
	case strings.HasPrefix(path, "/detail/"), path == "/play":
		return
	}
	if path == r.config().Page {
		return
	}
	_ = r.savePage(path)
}

// siteLabel is the sidebar label of a source.
func siteLabel(s *model.Site) string {
	if s == nil {
		return ""
	}
	return honestName(cleanName(s.Name), s.Key)
}
