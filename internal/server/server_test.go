package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tv-windows/internal/model"
	"tv-windows/internal/spider"
)

// fakeSource answers proxy calls with whatever the test configured.
type fakeSource struct {
	response *spider.ProxyResponse
	err      error
	params   map[string]string
	stream   [][]byte
	closed   bool
}

func (s *fakeSource) Proxy(_ context.Context, params map[string]string) (*spider.ProxyResponse, error) {
	s.params = params
	if s.err != nil {
		return nil, s.err
	}
	return s.response, nil
}

func (s *fakeSource) ReadStream(_ string, size int) ([]byte, bool, error) {
	if len(s.stream) == 0 {
		return nil, true, nil
	}
	chunk := s.stream[0]
	s.stream = s.stream[1:]
	return chunk, false, nil
}

func (s *fakeSource) CloseStream(string) bool {
	s.closed = true
	return true
}

// newTestServer starts a server on a free port and returns its base URL.
func newTestServer(t *testing.T, config Config) (*Server, string) {
	t.Helper()
	if config.LocalOnly == false {
		config.LocalOnly = true
	}
	server, err := StartOn(0, config)
	if err != nil {
		t.Fatalf("start server: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server, server.Address()
}

// startDynamic is newTestServer for a port chosen by the OS.
func startDynamic(t *testing.T, config Config) (*Server, string) {
	t.Helper()
	config.LocalOnly = true
	server, err := startOn(0, config)
	if err != nil {
		t.Fatalf("start server: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server, server.Address()
}

// get issues a GET and returns the response.
func get(t *testing.T, rawURL string) *http.Response {
	t.Helper()
	resp, err := http.Get(rawURL)
	if err != nil {
		t.Fatalf("get %s: %v", rawURL, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// TestProxyRoutesToSource checks a registered key reaches its source.
func TestProxyRoutesToSource(t *testing.T) {
	table := NewSourceTable()
	source := &fakeSource{response: &spider.ProxyResponse{
		Status: 200, Mime: "text/plain", Body: []byte("hello"),
	}}
	table.Put(modelSite("demo"), source)
	_, base := startDynamic(t, Config{Sources: table})
	resp := get(t, base+"/proxy?do=jar&siteKey=demo&token=abc")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "hello" {
		t.Fatalf("unexpected response: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("Content-Type") != "text/plain" {
		t.Fatalf("unexpected content type: %q", resp.Header.Get("Content-Type"))
	}
	if source.params["token"] != "abc" || source.params["siteKey"] != "demo" {
		t.Fatalf("params were not forwarded: %v", source.params)
	}
}

// TestProxyUnknownKey checks a stale key is refused instead of ignored.
func TestProxyUnknownKey(t *testing.T) {
	_, base := startDynamic(t, Config{Sources: NewSourceTable()})
	resp := get(t, base+"/proxy?do=jar&siteKey=missing")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unexpected status: %d", resp.StatusCode)
	}
}

// TestProxySourceError checks a source failure is reported, not swallowed.
func TestProxySourceError(t *testing.T) {
	table := NewSourceTable()
	table.Put(modelSite("demo"), &fakeSource{err: fmt.Errorf("boom")})
	_, base := startDynamic(t, Config{Sources: table})
	resp := get(t, base+"/proxy?siteKey=demo")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "boom") {
		t.Fatalf("unexpected response: %d %q", resp.StatusCode, body)
	}
}

// TestProxyErrorHeader checks a failing status is marked for the player.
func TestProxyErrorHeader(t *testing.T) {
	table := NewSourceTable()
	table.Put(modelSite("demo"), &fakeSource{response: &spider.ProxyResponse{
		Status: 404, Mime: "text/plain", Body: []byte("missing"),
	}})
	_, base := startDynamic(t, Config{Sources: table})
	resp := get(t, base+"/proxy?siteKey=demo")
	if resp.Header.Get("X-TV-Proxy-Error") != "1" {
		t.Fatal("error responses need the X-TV-Proxy-Error marker")
	}
}

// TestProxyDropsServerHeaders checks the source cannot set framing headers.
func TestProxyDropsServerHeaders(t *testing.T) {
	table := NewSourceTable()
	table.Put(modelSite("demo"), &fakeSource{response: &spider.ProxyResponse{
		Status:  200,
		Mime:    "text/plain",
		Body:    []byte("hello"),
		Headers: map[string]string{"Content-Length": "999", "Transfer-Encoding": "chunked", "X-Custom": "1"},
	}})
	_, base := startDynamic(t, Config{Sources: table})
	resp := get(t, base+"/proxy?siteKey=demo")
	body, _ := io.ReadAll(resp.Body)
	if resp.Header.Get("Transfer-Encoding") != "" {
		t.Fatalf("Transfer-Encoding leaked: %q", resp.Header.Get("Transfer-Encoding"))
	}
	if resp.Header.Get("X-Custom") != "1" {
		t.Fatal("a custom header was dropped")
	}
	if string(body) != "hello" {
		t.Fatalf("unexpected body: %q", body)
	}
}

// TestProxyStreamsBody checks a streamed body is pumped and closed.
func TestProxyStreamsBody(t *testing.T) {
	table := NewSourceTable()
	source := &fakeSource{
		response: &spider.ProxyResponse{Status: 200, Mime: "video/mp2t", Stream: "tok"},
		stream:   [][]byte{[]byte("chunk-1"), []byte("chunk-2")},
	}
	table.Put(modelSite("demo"), source)
	_, base := startDynamic(t, Config{Sources: table})
	resp := get(t, base+"/proxy?siteKey=demo")
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "chunk-1chunk-2" {
		t.Fatalf("unexpected body: %q", body)
	}
	if !source.closed {
		t.Fatal("the stream was not released")
	}
}

// TestProxyURLRoute checks the plain url= shape forwards headers.
func TestProxyURLRoute(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		fmt.Fprintf(w, "ua=%s", r.Header.Get("User-Agent"))
	}))
	defer origin.Close()
	_, base := startDynamic(t, Config{})
	req, _ := http.NewRequest(http.MethodGet, base+"/proxy?url="+urlQueryEscape(origin.URL), nil)
	req.Header.Set("User-Agent", "tv-test")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ua=tv-test" {
		t.Fatalf("the user agent was not forwarded: %q", body)
	}
}

// TestProxyRangeServed checks a byte range reaches the client as 206.
func TestProxyRangeServed(t *testing.T) {
	table := NewSourceTable()
	table.Put(modelSite("demo"), &fakeSource{response: &spider.ProxyResponse{
		Status: 200, Mime: "video/mp4", Body: []byte("0123456789"),
	}})
	_, base := startDynamic(t, Config{Sources: table})
	req, _ := http.NewRequest(http.MethodGet, base+"/proxy?siteKey=demo", nil)
	req.Header.Set("Range", "bytes=2-5")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || string(body) != "2345" {
		t.Fatalf("unexpected range answer: %d %q", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Range"); got != "bytes 2-5/10" {
		t.Fatalf("unexpected content range: %q", got)
	}
}

// TestProxyHeadersBecomeParams checks Android's header merge order.
func TestProxyHeadersBecomeParams(t *testing.T) {
	table := NewSourceTable()
	source := &fakeSource{response: &spider.ProxyResponse{Status: 200, Mime: "text/plain", Body: []byte("ok")}}
	table.Put(modelSite("demo"), source)
	_, base := startDynamic(t, Config{Sources: table})
	req, _ := http.NewRequest(http.MethodGet, base+"/proxy?siteKey=demo", nil)
	req.Header.Set("X-Token", "abc")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy: %v", err)
	}
	resp.Body.Close()
	if source.params["x-token"] != "abc" {
		t.Fatalf("headers are not visible to the source: %v", source.params)
	}
}

// TestFileRange checks /file serves a byte range.
func TestFileRange(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "movie.mp4")
	if err := os.WriteFile(path, []byte("0123456789"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, base := startDynamic(t, Config{Root: root})
	req, _ := http.NewRequest(http.MethodGet, base+"/file/movie.mp4", nil)
	req.Header.Set("Range", "bytes=3-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || string(body) != "3456789" {
		t.Fatalf("unexpected answer: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("unexpected content type: %q", resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatal("Accept-Ranges is required for seeking")
	}
}

// TestFileEscapeRefused checks a traversal attempt is refused.
func TestFileEscapeRefused(t *testing.T) {
	root := t.TempDir()
	_, base := startDynamic(t, Config{Root: root})
	for _, path := range []string{"/file/../secret.txt", "/file/..%2fsecret.txt", "/file/%2e%2e/secret.txt"} {
		resp := get(t, base+path)
		if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: unexpected status %d", path, resp.StatusCode)
		}
	}
}

// TestFileListing checks a directory answers with JSON.
func TestFileListing(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_, base := startDynamic(t, Config{Root: root})
	resp := get(t, base+"/file/")
	var listing struct {
		Parent string `json:"parent"`
		Files  []struct {
			Name string `json:"name"`
			Dir  int    `json:"dir"`
		} `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listing); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if listing.Parent != "." || len(listing.Files) != 2 {
		t.Fatalf("unexpected listing: %+v", listing)
	}
}

// TestFileNotModified checks the ETag short-circuits a repeat request.
func TestFileNotModified(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, base := startDynamic(t, Config{Root: root})
	first := get(t, base+"/file/a.txt")
	etag := first.Header.Get("ETag")
	if etag == "" {
		t.Fatal("no etag was sent")
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/file/a.txt", nil)
	req.Header.Set("If-None-Match", etag)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("unexpected status: %d", resp.StatusCode)
	}
}

// TestOriginGuard checks a foreign origin is refused.
func TestOriginGuard(t *testing.T) {
	_, base := startDynamic(t, Config{})
	req, _ := http.NewRequest(http.MethodGet, base+"/proxy?url=http://example.com/", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a foreign origin was allowed: %d", resp.StatusCode)
	}
}

// TestOriginGuardAllowsLocal checks a local origin passes.
func TestOriginGuardAllowsLocal(t *testing.T) {
	_, base := startDynamic(t, Config{})
	req, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	req.Header.Set("Origin", base)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("a local origin was refused: %d", resp.StatusCode)
	}
}

// TestConvertAssets checks the assets scheme rewrite.
func TestConvertAssets(t *testing.T) {
	base := "http://127.0.0.1:9978"
	cases := map[string]string{
		"assets://js/lib/net.js":     "http://127.0.0.1:9978/js/lib/net.js",
		"proxy://do=js&siteKey=demo": "http://127.0.0.1:9978/proxy?do=js&siteKey=demo",
		"file:///C:/a/b.png":         "http://127.0.0.1:9978/file/C:/a/b.png",
		"https://example.com/x.png":  "https://example.com/x.png",
		"C:/local/path.png":          "C:/local/path.png",
	}
	for input, want := range cases {
		if got := Convert(base, input); got != want {
			t.Fatalf("Convert(%q) = %q, want %q", input, got, want)
		}
	}
}

// TestParseRange checks the range parser against the Android rules.
func TestParseRange(t *testing.T) {
	etag := "abc"
	cases := []struct {
		name    string
		header  string
		ifRange string
		want    byteRange
	}{
		{"none", "", "", wholeRange(10)},
		{"closed", "bytes=2-5", "", byteRange{Start: 2, End: 5, Length: 4, Valid: true, Requested: true}},
		{"open", "bytes=3-", "", byteRange{Start: 3, End: 9, Length: 7, Valid: true, Requested: true}},
		{"suffix", "bytes=-4", "", byteRange{Start: 6, End: 9, Length: 4, Valid: true, Requested: true}},
		{"suffix too long", "bytes=-99", "", byteRange{Start: 0, End: 9, Length: 10, Valid: true, Requested: true}},
		{"past end clamps", "bytes=8-99", "", byteRange{Start: 8, End: 9, Length: 2, Valid: true, Requested: true}},
		{"beyond file", "bytes=20-", "", byteRange{Valid: false}},
		{"multi", "bytes=0-1,3-4", "", byteRange{Valid: false}},
		{"bad number", "bytes=a-b", "", byteRange{Valid: false}},
		{"if-range match", "bytes=0-1", "abc", byteRange{Start: 0, End: 1, Length: 2, Valid: true, Requested: true}},
		{"if-range differ", "bytes=0-1", "other", wholeRange(10)},
	}
	for _, testCase := range cases {
		got := parseRange(10, testCase.header, testCase.ifRange, etag)
		if got != testCase.want {
			t.Fatalf("%s: got %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}

// TestCacheEndpoint checks the cache route reads and writes.
func TestCacheEndpoint(t *testing.T) {
	store := NewMemoryCache()
	_ = store.Put("cache__token", "abc")
	_, base := startDynamic(t, Config{Cache: store})
	resp := get(t, base+"/cache?do=get&key=token")
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "abc" {
		t.Fatalf("unexpected cache body: %q", body)
	}
	missing := get(t, base+"/cache?do=get&key=none")
	if missing.StatusCode != http.StatusNoContent {
		t.Fatalf("unexpected status for a miss: %d", missing.StatusCode)
	}
}

// TestProxyURLFor checks the address builder matches the Android layout.
func TestProxyURLFor(t *testing.T) {
	server := &Server{port: 9978}
	got := server.ProxyURLFor("demo", map[string]string{"token": "a b", "do": "ignored"})
	want := "http://127.0.0.1:9978/proxy?do=jar&siteKey=demo&token=a+b"
	if got != want {
		t.Fatalf("ProxyURLFor = %q, want %q", got, want)
	}
}

// TestStartFindsFreePort checks the scan skips a taken port.
func TestStartFindsFreePort(t *testing.T) {
	first, err := StartOn(FirstPort, Config{LocalOnly: true})
	if err != nil {
		t.Skipf("port %d is busy on this machine: %v", FirstPort, err)
	}
	defer first.Close()
	second, err := Start(Config{LocalOnly: true})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer second.Close()
	if second.Port() == first.Port() {
		t.Fatalf("the scan reused port %d", first.Port())
	}
	if second.Port() <= FirstPort || second.Port() >= LastPort {
		t.Fatalf("port %d is outside the range", second.Port())
	}
}

// TestSourceTableLifecycle checks registration and removal.
func TestSourceTableLifecycle(t *testing.T) {
	table := NewSourceTable()
	source := &fakeSource{}
	site := modelSite("demo")
	table.Put(site, source)
	if _, ok := table.Get("demo"); !ok {
		t.Fatal("the source was not registered")
	}
	if keys := table.Keys(); len(keys) != 1 || keys[0] != "demo" {
		t.Fatalf("unexpected keys: %v", keys)
	}
	table.Remove("demo")
	if _, ok := table.Get("demo"); ok {
		t.Fatal("the source was not removed")
	}
}

// modelSite builds a site with a key for the tests.
func modelSite(key string) *model.Site {
	return &model.Site{Key: key, Name: key, API: "https://example.com/site.js"}
}

// urlQueryEscape escapes a query value.
func urlQueryEscape(value string) string { return url.QueryEscape(value) }
