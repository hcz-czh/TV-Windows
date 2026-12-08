package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"tv-windows/internal/spider"
)

// proxyTimeout bounds a proxy call so a hanging source cannot pin a
// connection. Android has no such limit because its proxy runs on a shared
// executor; a desktop app cannot afford an unbounded goroutine per request.
const proxyTimeout = 60 * time.Second

// streamMaxChunk is the largest chunk a streamed proxy body may ask for.
const streamMaxChunk = 4096

// handleProxy answers both proxy shapes.
//
//   - /proxy?do=jar&siteKey=<key>&…  asks a loaded source to build a reply.
//   - /proxy?url=<encoded>            re-fetches a URL with the app's headers,
//     which is how a source works around a hot-link check.
//
// Java: app/src/main/java/com/fongmi/android/tv/server/process/Proxy.java and
// BaseLoader.proxy()
func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
	params := collectParams(r)
	if key := params["siteKey"]; key != "" {
		s.proxyThroughSource(w, r, key, params)
		return
	}
	if rawURL := params["url"]; rawURL != "" {
		s.proxyThroughURL(w, r, rawURL)
		return
	}
	http.Error(w, "Invalid proxy response", http.StatusInternalServerError)
}

// proxyThroughSource hands the request to the source that owns the key.
func (s *Server) proxyThroughSource(w http.ResponseWriter, r *http.Request, key string, params map[string]string) {
	if s.config.Sources == nil {
		http.Error(w, "Invalid proxy response", http.StatusInternalServerError)
		return
	}
	source, ok := s.config.Sources.Get(key)
	if !ok {
		http.Error(w, errUnknownSource(key).Error(), http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), proxyTimeout)
	defer cancel()
	response, err := source.Proxy(ctx, params)
	if err != nil {
		// A source that cannot proxy is a source-level failure, not a bug in
		// the server, so the message is passed through unedited.
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if response == nil {
		http.Error(w, "Invalid proxy response", http.StatusInternalServerError)
		return
	}
	writeProxyResponse(w, r, response, source)
}

// writeProxyResponse renders a spider.ProxyResponse.
//
// Java: app/src/main/java/com/fongmi/android/tv/server/process/Proxy.java
// (createResponse/markError). Two details matter to players:
//   - Content-Length and Transfer-Encoding are owned by the server.
//   - A 4xx/5xx answer carries X-TV-Proxy-Error so the player can tell a proxy
//     failure from a genuine media error.
func writeProxyResponse(w http.ResponseWriter, r *http.Request, response *spider.ProxyResponse, source Source) {
	mime := response.Mime
	if mime == "" {
		mime = "application/octet-stream"
	}
	for name, value := range response.Headers {
		if equalFoldAny(name, "Content-Length", "Transfer-Encoding") {
			continue
		}
		w.Header().Set(name, value)
	}
	if response.Stream != "" && source != nil {
		streamProxyBody(w, r, response, source, mime)
		return
	}
	if response.Status < 100 || response.Status > 599 {
		response.Status = http.StatusInternalServerError
	}
	body := response.Body
	if len(body) == 0 {
		w.Header().Set("Content-Type", mime)
		if response.Status >= 400 {
			w.Header().Set("X-TV-Proxy-Error", "1")
		}
		w.WriteHeader(response.Status)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Accept-Ranges", "bytes")
	if response.Status >= 400 {
		w.Header().Set("X-TV-Proxy-Error", "1")
	}
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(body)))
}

// streamProxyBody pumps a source-generated stream to the client.
//
// A browser (or mpv) opening a media element needs a Content-Type up front,
// so the status and type go out before the first chunk.
func streamProxyBody(w http.ResponseWriter, r *http.Request, response *spider.ProxyResponse, source Source, mime string) {
	w.Header().Set("Content-Type", mime)
	if response.Status >= 400 {
		w.Header().Set("X-TV-Proxy-Error", "1")
	}
	status := response.Status
	if status < 100 || status > 599 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	defer source.CloseStream(response.Stream)
	flusher, _ := w.(http.Flusher)
	for {
		chunk, eof, err := source.ReadStream(response.Stream, streamMaxChunk)
		if err != nil {
			return
		}
		if len(chunk) > 0 {
			if _, writeErr := w.Write(chunk); writeErr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if eof {
			return
		}
		select {
		case <-r.Context().Done():
			return
		default:
		}
	}
}

// proxyThroughURL fetches a URL on the caller's behalf.
//
// It exists for sources that need their own Referer or User-Agent forwarded,
// which a plain <img> or <video> tag cannot do.
func (s *Server) proxyThroughURL(w http.ResponseWriter, r *http.Request, rawURL string) {
	client := s.config.HTTP
	if client == nil {
		client = &http.Client{Timeout: proxyTimeout}
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, rawURL, r.Body)
	if err != nil {
		http.Error(w, "Invalid proxy URL", http.StatusBadRequest)
		return
	}
	for _, name := range []string{"Range", "Accept", "User-Agent"} {
		if value := r.Header.Get(name); value != "" {
			req.Header.Set(name, value)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for name, values := range resp.Header {
		if equalFoldAny(name, "Content-Length", "Transfer-Encoding", "Connection") {
			continue
		}
		for _, value := range values {
			w.Header().Add(name, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if flusher, ok := w.(http.Flusher); ok {
		_, _ = io.Copy(flushWriter{w: w, f: flusher}, resp.Body)
		return
	}
	_, _ = io.Copy(w, resp.Body)
}

// flushWriter flushes after every write so a proxied stream is not buffered.
type flushWriter struct {
	w io.Writer
	f http.Flusher
}

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if n > 0 {
		f.f.Flush()
	}
	return n, err
}

// collectParams merges the query, the form and the headers.
//
// Android adds the headers after the parameters, and the form last, so a
// source sees the same names it would on the phone.
//
// Java: Proxy.doResponse (params.putAll(headers); params.putAll(files))
func collectParams(r *http.Request) map[string]string {
	params := map[string]string{}
	query := r.URL.Query()
	for name := range query {
		params[name] = query.Get(name)
	}
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		for name := range r.PostForm {
			params[name] = r.PostForm.Get(name)
		}
	}
	for name := range r.Header {
		value := r.Header.Get(name)
		if value == "" {
			continue
		}
		params[strings.ToLower(name)] = value
	}
	return params
}

// handleCache is the source-facing key/value endpoint used by cacheResolve.
//
// Java: app/src/main/java/com/fongmi/android/tv/server/process/Cache.java
func (s *Server) handleCache(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	switch query.Get("do") {
	case "get":
		value, ok := s.cacheGet(cacheKey(query.Get("rule"), query.Get("key")))
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte(value))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// cacheKey mirrors Cache.getKey.
func cacheKey(rule, key string) string {
	if rule == "" {
		return "cache__" + key
	}
	return "cache_" + rule + "_" + key
}

// cacheGet reads one cache entry. A nil store means nothing is cached.
func (s *Server) cacheGet(key string) (string, bool) {
	if s.config.Cache == nil {
		return "", false
	}
	return s.config.Cache.Get(key)
}

// equalFoldAny reports whether value equals any candidate, ignoring case.
func equalFoldAny(value string, candidates ...string) bool {
	for _, candidate := range candidates {
		if strings.EqualFold(value, candidate) {
			return true
		}
	}
	return false
}

// queryEscape escapes a query component.
func queryEscape(value string) string { return url.QueryEscape(value) }

// intHeader reads an integer header, returning zero when absent.
func intHeader(r *http.Request, name string) int {
	value, err := strconv.Atoi(r.Header.Get(name))
	if err != nil {
		return 0
	}
	return value
}

// errBodyMissing marks a store that answered without a body.
var errBodyMissing = errors.New("server: missing body")
