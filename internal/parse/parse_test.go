package parse

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"tv-windows/internal/model"
	"tv-windows/internal/net"
)

// jsonParser answers with a stream address, as the ones a subscription
// lists do.
func jsonParser(t *testing.T, handler http.HandlerFunc) (*Parser, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	parses := []*model.Parse{{Name: "test", Type: 1, URL: server.URL + "/?url="}}
	return New(net.New(), parses), server.URL
}

// TestResolveReadsTopLevelURL covers the plain answer shape.
func TestResolveReadsTopLevelURL(t *testing.T) {
	parser, base := jsonParser(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("url") == "" {
			t.Errorf("the page did not reach the parser: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"url":"https://cdn.example.com/a.m3u8"}`))
	})
	result, err := parser.Resolve(context.Background(), "https://page.example.com/share/1", nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if result.URL != "https://cdn.example.com/a.m3u8" {
		t.Fatalf("url = %q", result.URL)
	}
	if result.From != "test" {
		t.Fatalf("from = %q", result.From)
	}
	_ = base
}

// TestResolveReadsNestedURL covers the shape that puts the address under
// "data", which several parsers use.
func TestResolveReadsNestedURL(t *testing.T) {
	parser, _ := jsonParser(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"data":{"url":"https://cdn.example.com/b.m3u8"}}`))
	})
	result, err := parser.Resolve(context.Background(), "https://page.example.com/share/2", nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if result.URL != "https://cdn.example.com/b.m3u8" {
		t.Fatalf("url = %q", result.URL)
	}
}

// TestResolveKeepsStreamHeaders checks the parser's own headers reach the
// engine, which is what makes a referer-locked stream play.
func TestResolveKeepsStreamHeaders(t *testing.T) {
	parser, _ := jsonParser(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"url":"https://cdn.example.com/c.m3u8",` +
			`"Referer":"https://player.example.com/","User-Agent":"Player/1.0",` +
			`"code":200,"message":"ignored"}`))
	})
	result, err := parser.Resolve(context.Background(), "https://page.example.com/share/3", nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got := result.Header["Referer"]; got != "https://player.example.com/" {
		t.Fatalf("referer = %q", got)
	}
	if got := result.Header["User-Agent"]; got != "Player/1.0" {
		t.Fatalf("ua = %q", got)
	}
	if _, ok := result.Header["code"]; ok {
		t.Fatal("a non-header field reached the engine")
	}
}

// TestResolveFallsBackToRequestHeaders covers an answer that names none.
func TestResolveFallsBackToRequestHeaders(t *testing.T) {
	parser, _ := jsonParser(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"url":"https://cdn.example.com/d.m3u8"}`))
	})
	request := map[string]string{"Referer": "https://source.example.com/"}
	result, err := parser.Resolve(context.Background(), "https://page.example.com/4", request)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got := result.Header["Referer"]; got != "https://source.example.com/" {
		t.Fatalf("referer = %q", got)
	}
}

// TestResolveRejectsAnAnswerWithoutURL checks a useless answer is an error.
func TestResolveRejectsAnAnswerWithoutURL(t *testing.T) {
	parser, _ := jsonParser(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"msg":"fail"}`))
	})
	if _, err := parser.Resolve(context.Background(), "https://page.example.com/5", nil); err == nil {
		t.Fatal("an answer with no url resolved")
	}
}

// TestResolveRejectsHTML checks a page-shaped answer is an error rather
// than a stream address.
func TestResolveRejectsHTML(t *testing.T) {
	parser, _ := jsonParser(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!DOCTYPE html><html></html>`))
	})
	_, err := parser.Resolve(context.Background(), "https://page.example.com/6", nil)
	if err == nil {
		t.Fatal("an HTML page resolved as a stream")
	}
	if errors.Is(err, ErrNeedsBrowser) {
		t.Fatalf("a broken parser was reported as missing: %v", err)
	}
}

// TestResolveReportsMissingParsers checks an empty list is reported, not
// silently passed through: the caller needs to say why nothing played.
func TestResolveReportsMissingParsers(t *testing.T) {
	if _, err := New(net.New(), nil).Resolve(context.Background(), "https://x/1", nil); !errors.Is(err, ErrNoParse) {
		t.Fatalf("err = %v, want ErrNoParse", err)
	}
}

// TestResolveReportsBrowserOnly checks a list of page parsers says so,
// rather than reporting the absence of a parser.
func TestResolveReportsBrowserOnly(t *testing.T) {
	parses := []*model.Parse{
		{Name: "page", Type: 0, URL: "https://jx.example.com/?url="},
		{Name: "builtin", Type: 4},
	}
	_, err := New(net.New(), parses).Resolve(context.Background(), "https://x/2", nil)
	if !errors.Is(err, ErrNeedsBrowser) {
		t.Fatalf("err = %v, want ErrNeedsBrowser", err)
	}
}

// TestResolveSkipsBrowserParsers checks a JSON parser after a page parser
// is still tried.
func TestResolveSkipsBrowserParsers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"url":"https://cdn.example.com/e.m3u8"}`))
	}))
	t.Cleanup(server.Close)
	parses := []*model.Parse{
		{Name: "page", Type: 0, URL: "https://jx.example.com/?url="},
		{Name: "json", Type: 1, URL: server.URL + "/?url="},
	}
	result, err := New(net.New(), parses).Resolve(context.Background(), "https://x/3", nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if result.From != "json" {
		t.Fatalf("from = %q", result.From)
	}
}

// TestHeaderForFiltersByFlag covers the ext flag list.
func TestHeaderForFiltersByFlag(t *testing.T) {
	parses := []*model.Parse{
		{Name: "all", Type: 1, URL: "https://a/"},
		{Name: "m3u8", Type: 1, URL: "https://b/", Ext: &model.ParseExt{Flag: []string{"m3u8"}}},
	}
	parser := New(net.New(), parses)
	matched := parser.HeaderFor("m3u8")
	if len(matched) != 1 || matched[0].GetName() != "m3u8" {
		t.Fatalf("matched %d parser(s)", len(matched))
	}
	// A flag no parser names keeps the whole list.
	if got := parser.HeaderFor("nope"); len(got) != 2 {
		t.Fatalf("an unknown flag kept %d parser(s), want all", len(got))
	}
}

// jsonUnused keeps the encoding/json import honest when the file's helpers
// change.
var _ = json.Marshal

// TestResolveWithPrefersTheLineParser checks a parser that claims the line
// runs before the general list.
func TestResolveWithPrefersTheLineParser(t *testing.T) {
	general := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"url":"https://cdn.example.com/general.m3u8"}`))
	}))
	t.Cleanup(general.Close)
	specific := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"url":"https://cdn.example.com/specific.m3u8"}`))
	}))
	t.Cleanup(specific.Close)

	parses := []*model.Parse{
		{Name: "general", Type: 1, URL: general.URL + "/?url="},
		{Name: "m3u8", Type: 1, URL: specific.URL + "/?url=", Ext: &model.ParseExt{Flag: []string{"m3u8"}}},
	}
	result, err := New(net.New(), parses).ResolveWith(context.Background(), "https://x/1", nil, "m3u8")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if result.From != "m3u8" {
		t.Fatalf("from = %q, want the parser that claims the line", result.From)
	}
}

// TestResolveWithFallsBackToTheWholeList checks a narrow list that fails
// still tries the rest.
func TestResolveWithFallsBackToTheWholeList(t *testing.T) {
	general := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"url":"https://cdn.example.com/general.m3u8"}`))
	}))
	t.Cleanup(general.Close)

	parses := []*model.Parse{
		{Name: "general", Type: 1, URL: general.URL + "/?url="},
		{Name: "m3u8", Type: 1, URL: "http://127.0.0.1:1/?url=", Ext: &model.ParseExt{Flag: []string{"m3u8"}}},
	}
	result, err := New(net.New(), parses).ResolveWith(context.Background(), "https://x/2", nil, "m3u8")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if result.From != "general" {
		t.Fatalf("from = %q, want the fallback", result.From)
	}
}
