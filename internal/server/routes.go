package server

import (
	"net/http"
	"net/url"
	"strings"
)

// routes builds the mux.
//
// Java: app/src/main/java/com/fongmi/android/tv/server/Nano.java (serve)
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/proxy", s.guard(s.handleProxy))
	mux.HandleFunc("/file/", s.guard(s.handleFile))
	mux.HandleFunc("/assets/", s.guard(s.handleAssets))
	mux.HandleFunc("/cache", s.guard(s.handleCache))
	mux.HandleFunc("/logo/", s.guard(s.handleLogo))
	mux.HandleFunc("/", s.guard(s.handleIndex))
	return mux
}

// guard rejects requests that did not come from the app itself.
//
// Java only checks the file route, because a WebView cannot fake its origin.
// The desktop app can be reached by any browser on the machine, so every route
// is checked. An empty Origin and Referer are allowed: the player and Go's own
// HTTP client send neither.
func (s *Server) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !localOrigin(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		s.logf("%s %s", r.Method, r.URL.RequestURI())
		next(w, r)
	}
}

// localOrigin reports whether the request carries no foreign origin.
func localOrigin(r *http.Request) bool {
	for _, header := range []string{"Origin", "Referer"} {
		value := strings.TrimSpace(r.Header.Get(header))
		if value == "" {
			continue
		}
		parsed, err := url.Parse(value)
		if err != nil {
			return false
		}
		host := parsed.Hostname()
		if host == "" || host == "127.0.0.1" || host == "localhost" || host == "::1" {
			continue
		}
		return false
	}
	return true
}

// handleIndex serves the built-in pages, or an empty answer.
//
// Android ships a remote-control page; the desktop app has no such page yet,
// and a 204 is enough for the UI to tell "server is up" from "server is down".
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAssets serves the embedded helper files.
func (s *Server) handleAssets(w http.ResponseWriter, r *http.Request) {
	if s.config.Assets == nil {
		http.NotFound(w, r)
		return
	}
	trimmed := strings.TrimPrefix(r.URL.Path, "/assets/")
	if trimmed == "" {
		http.NotFound(w, r)
		return
	}
	s.config.Assets.ServeHTTP(w, r)
}

// handleLogo redirects to the site logo, when one is known.
func (s *Server) handleLogo(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/logo/")
	if s.config.Sources == nil || key == "" {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/assets/logo/"+url.PathEscape(key), http.StatusTemporaryRedirect)
}
