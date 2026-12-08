package jsruntime

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tv-windows/internal/model"
	"tv-windows/internal/rules"
	"tv-windows/internal/spider"
)

// The tests below run real source packs through esbuild and goja. A pack is a
// class extending Spider, which is exactly what a subscription ships, so a
// passing run means the bundler, the bridge and the promise handling agree.

// setupServer starts a CMS-shaped server the packs talk to.
func setupServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/home":
			fmt.Fprint(w, `<html><body>
				<div class="nav" data-id="1" data-name="电影">电影</div>
				<div class="nav" data-id="2" data-name="剧集">剧集</div>
			</body></html>`)
		case "/api":
			_ = r.ParseForm()
			switch r.Form.Get("ac") {
			case "flitter":
				fmt.Fprint(w, `{"class":[{"type_id":"1","type_name":"电影"}]}`)
			default:
				fmt.Fprintf(w, `{"list":[{"vod_id":"v%d","vod_name":"%s","vod_pic":"/pic.jpg"}]}`,
					len(r.Form.Get("wd")), r.Form.Get("wd"))
			}
		case "/pic.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			fmt.Fprint(w, "jpg")
		case "/raw":
			fmt.Fprint(w, "raw-body")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// buildPack writes a pack to disk and bundles it.
func buildPack(t *testing.T, source string) *Bundle {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "site.js")
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatalf("write pack: %v", err)
	}
	bundler := &Bundler{CacheDir: t.TempDir(), WorkDir: dir}
	bundle, err := bundler.Build(path)
	if err != nil {
		t.Fatalf("build pack: %v", err)
	}
	return bundle
}

// newRuntime builds a runtime over a pack.
func newRuntime(t *testing.T, source string) (*Runtime, *Host) {
	t.Helper()
	host := &Host{SiteKey: "test"}
	runtime, err := New(buildPack(t, source), host)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	return runtime, host
}

// callString invokes a method and returns its JSON text.
func callString(t *testing.T, runtime *Runtime, method string, args ...any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	value, err := runtime.Call(ctx, method, args...)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return ValueString(value)
}

const basePack = `
import {Spider, htmlQuery} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        return {class: [{type_id: '1', type_name: '电影'}]};
    }
    async categoryContent(tid, pg, filter, extend) {
        return {list: [{vod_id: tid, vod_name: pg}]};
    }
    async detailContent(ids) {
        return {list: [{vod_id: ids[0], vod_name: 'detail', vod_play_from: '线', vod_play_url: '一$http://a/1.m3u8'}]};
    }
    async searchContent(key, quick, pg) {
        return {list: [{vod_id: 'v', vod_name: key + pg}]};
    }
    async playerContent(flag, id, vipFlags) {
        return {parse: 0, url: id, header: {Referer: 'https://x/'}};
    }
}
`

// TestPackHomeContent checks the wrapper serialises an object to JSON text.
func TestPackHomeContent(t *testing.T) {
	runtime, _ := newRuntime(t, basePack)
	result := callString(t, runtime, "homeContent", true)
	decoded, err := model.Decode(1, []byte(result))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(decoded.Types) != 1 || decoded.Types[0].TypeName != "电影" {
		t.Fatalf("unexpected classes: %s", result)
	}
}

// TestPackCategoryContent checks arguments reach the pack in order.
func TestPackCategoryContent(t *testing.T) {
	runtime, _ := newRuntime(t, basePack)
	result := callString(t, runtime, "categoryContent", "电影", "2", true, map[string]string{"area": "cn"})
	if !strings.Contains(result, `"vod_id":"电影"`) || !strings.Contains(result, `"vod_name":"2"`) {
		t.Fatalf("arguments were not forwarded: %s", result)
	}
}

// TestPackDetailContent checks an array argument and piped episodes survive.
func TestPackDetailContent(t *testing.T) {
	runtime, _ := newRuntime(t, basePack)
	result := callString(t, runtime, "detailContent", []string{"42"})
	decoded, err := model.Decode(1, []byte(result))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(decoded.List) != 1 {
		t.Fatalf("unexpected list: %s", result)
	}
	vod := decoded.List[0]
	vod.Prepare()
	if len(vod.Flags) != 1 || len(vod.Flags[0].Episodes) != 1 {
		t.Fatalf("flags were not parsed: %+v", vod.Flags)
	}
	if vod.Flags[0].Episodes[0].URL != "http://a/1.m3u8" {
		t.Fatalf("unexpected episode url: %q", vod.Flags[0].Episodes[0].URL)
	}
}

// TestPackPlayerContent checks the play object keeps its fields.
func TestPackPlayerContent(t *testing.T) {
	runtime, _ := newRuntime(t, basePack)
	result := callString(t, runtime, "playerContent", "线", "http://a/1.m3u8", []string{})
	decoded, err := model.Decode(1, []byte(result))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.URL == nil || decoded.URL.Current() != "http://a/1.m3u8" {
		t.Fatalf("unexpected url: %s", result)
	}
	if decoded.Header["Referer"] != "https://x/" {
		t.Fatalf("unexpected header: %s", result)
	}
}

// TestPackSearchReceivesPage checks the page argument is not dropped.
func TestPackSearchReceivesPage(t *testing.T) {
	runtime, _ := newRuntime(t, basePack)
	if got := callString(t, runtime, "searchContent", "abc", false, "3"); !strings.Contains(got, `"vod_name":"abc3"`) {
		t.Fatalf("page was not forwarded: %s", got)
	}
}

// TestPackNetRequest checks net.req reaches a server and returns its body.
func TestPackNetRequest(t *testing.T) {
	server := setupServer(t)
	source := fmt.Sprintf(`
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        const reply = await this.net.req(%q);
        if (reply.error) return {class: [], error: reply.error};
        return {class: [], body: reply.content, code: reply.code};
    }
}
`, server.URL+"/raw")
	runtime, _ := newRuntime(t, source)
	result := callString(t, runtime, "homeContent", true)
	if !strings.Contains(result, `"body":"raw-body"`) || !strings.Contains(result, `"code":200`) {
		t.Fatalf("unexpected reply: %s", result)
	}
}

// TestPackNetPostJSON checks the json post type sends a body.
func TestPackNetPostJSON(t *testing.T) {
	var seen string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = fmt.Sprintf("%s|%s|%v", r.Method, r.Header.Get("Content-Type"), body["wd"])
		fmt.Fprint(w, "{}")
	}))
	defer server.Close()
	source := fmt.Sprintf(`
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        const reply = await this.net.req(%q, {method: 'post', data: {wd: 'key'}});
        return {class: [], error: reply.error || ''};
    }
}
`, server.URL)
	runtime, _ := newRuntime(t, source)
	callString(t, runtime, "homeContent", true)
	if seen != "POST|application/json; charset=utf-8|key" {
		t.Fatalf("unexpected request: %q", seen)
	}
}

// TestPackNetFailureIsReported checks a transport error lands in the reply.
func TestPackNetFailureIsReported(t *testing.T) {
	source := `
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        const reply = await this.net.req('http://127.0.0.1:1/x', {timeout: 500});
        return {class: [], error: reply.error, code: reply.code};
    }
}
`
	runtime, _ := newRuntime(t, source)
	result := callString(t, runtime, "homeContent", true)
	if !strings.Contains(result, `"error":"`) || strings.Contains(result, `"error":""`) {
		t.Fatalf("failure was not reported: %s", result)
	}
}

// TestPackHTMLQuery checks the synchronous scrape helper.
func TestPackHTMLQuery(t *testing.T) {
	server := setupServer(t)
	source := fmt.Sprintf(`
import {Spider, htmlQuery} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        const reply = await this.net.req(%q);
        const doc = htmlQuery(reply.content, {queries: {nav: {selector: '.nav', fields: {id: {attribute: 'data-id'}, name: {}}}}});
        return {class: doc.nav.map(item => ({type_id: item.id, type_name: item.name}))};
    }
}
`, server.URL+"/home")
	runtime, _ := newRuntime(t, source)
	result := callString(t, runtime, "homeContent", true)
	if !strings.Contains(result, `"type_id":"1"`) || !strings.Contains(result, `"type_name":"剧集"`) {
		t.Fatalf("unexpected scrape: %s", result)
	}
}

// TestPackHTMLQueryThrows checks a bad plan throws synchronously, the way a
// try/catch in a source expects.
func TestPackHTMLQueryThrows(t *testing.T) {
	source := `
import {Spider, htmlQuery} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        try {
            htmlQuery('<html></html>', {queries: {a: {selector: '.x'}}});
            return {class: [], threw: false};
        } catch (error) {
            return {class: [], threw: true, message: String(error)};
        }
    }
}
`
	runtime, _ := newRuntime(t, source)
	result := callString(t, runtime, "homeContent", true)
	if !strings.Contains(result, `"threw":true`) || !strings.Contains(result, "HTML query requires 1..32 fields") {
		t.Fatalf("bad plan did not throw: %s", result)
	}
}

// TestPackCryptoHelpers checks the hash, random and conversion helpers.
func TestPackCryptoHelpers(t *testing.T) {
	source := `
import {Spider, md5X, sha256X, randomX, s2t, t2s, joinUrl} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        return {
            class: [],
            md5: md5X('hello'),
            sha256: sha256X('hello').length,
            random: randomX(8).length,
            randomCapped: randomX(9999),
            traditional: s2t('电影'),
            simplified: t2s('電影'),
            joined: joinUrl('https://a.com/b/c', '../d'),
            absolute: joinUrl('https://a.com/b/', '/x')
        };
    }
}
`
	runtime, _ := newRuntime(t, source)
	result := callString(t, runtime, "homeContent", true)
	sum := md5.Sum([]byte("hello"))
	if !strings.Contains(result, hex.EncodeToString(sum[:])) {
		t.Fatalf("md5 mismatch: %s", result)
	}
	for _, want := range []string{`"traditional":"電影"`, `"simplified":"电影"`,
		`"joined":"https://a.com/d"`, `"absolute":"https://a.com/x"`,
		`"randomCapped":""`, `"sha256":64`} {
		if !strings.Contains(result, want) {
			t.Fatalf("missing %s in %s", want, result)
		}
	}
}

// TestPackAESRoundTrip checks aesX encrypts and decrypts in both directions.
func TestPackAESRoundTrip(t *testing.T) {
	source := `
import {Spider, aesX, desX} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        const cipher = aesX('AES/CBC/PKCS5Padding', true, 'secret', false, '0123456789abcdef', 'abcdef0123456789', true);
        const plain = aesX('AES/CBC/PKCS5Padding', false, cipher, true, '0123456789abcdef', 'abcdef0123456789', false);
        const des = desX('DESede/CBC/PKCS5Padding', true, 'secret', false, '0123456789abcdef', 'abcdefgh', true);
        const desPlain = desX('DESede/CBC/PKCS5Padding', false, des, true, '0123456789abcdef', 'abcdefgh', false);
        return {class: [], cipher: cipher.length, plain, des: des.length, desPlain};
    }
}
`
	runtime, _ := newRuntime(t, source)
	result := callString(t, runtime, "homeContent", true)
	for _, want := range []string{`"plain":"secret"`, `"desPlain":"secret"`} {
		if !strings.Contains(result, want) {
			t.Fatalf("missing %s in %s", want, result)
		}
	}
}

// TestPackSessionCookie checks a session keeps cookies between requests.
func TestPackSessionCookie(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/set" {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			fmt.Fprint(w, "ok")
			return
		}
		cookie, err := r.Cookie("sid")
		if err != nil {
			fmt.Fprint(w, "none")
			return
		}
		fmt.Fprint(w, cookie.Value)
	}))
	defer server.Close()
	source := fmt.Sprintf(`
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        const session = this.net.session();
        try {
            await session.req(%q);
            const reply = await session.req(%q);
            const isolated = await this.net.req(%q);
            return {class: [], shared: reply.content, isolated: isolated.content};
        } finally {
            session.close();
        }
    }
}
`, server.URL+"/set", server.URL+"/get", server.URL+"/get")
	runtime, _ := newRuntime(t, source)
	result := callString(t, runtime, "homeContent", true)
	if !strings.Contains(result, `"shared":"abc"`) || !strings.Contains(result, `"isolated":"none"`) {
		t.Fatalf("session isolation broken: %s", result)
	}
}

// TestPackLocalStorage checks the per-pack storage bridge.
func TestPackLocalStorage(t *testing.T) {
	source := `
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        this.local.set('token', {value: 'abc'});
        const read = this.local.get('token');
        this.local.delete('token');
        const gone = this.local.get('token', 'fallback');
        return {class: [], read: read.value, gone};
    }
}
`
	store := &memoryStore{values: map[string]string{}}
	host := &Host{SiteKey: "test", Local: store}
	runtime, err := New(buildPack(t, source), host)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	defer runtime.Close()
	result := callString(t, runtime, "homeContent", true)
	if !strings.Contains(result, `"read":"abc"`) || !strings.Contains(result, `"gone":"fallback"`) {
		t.Fatalf("local storage broken: %s", result)
	}
	if len(store.values) != 0 {
		t.Fatalf("delete did not clear the key: %v", store.values)
	}
}

// TestPackEval checks js.eval evaluates a script and returns its value.
func TestPackEval(t *testing.T) {
	source := `
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        const value = await this.js.eval('1 + 2');
        return {class: [], value: value};
    }
}
`
	runtime, _ := newRuntime(t, source)
	result := callString(t, runtime, "homeContent", true)
	if !strings.Contains(result, `"value":3`) {
		t.Fatalf("eval failed: %s", result)
	}
}

// TestPackRejectionSurfaces checks a thrown error reaches the caller.
func TestPackRejectionSurfaces(t *testing.T) {
	source := `
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        throw new Error('boom');
    }
}
`
	runtime, _ := newRuntime(t, source)
	_, err := runtime.Call(context.Background(), "homeContent", true)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected boom, got %v", err)
	}
}

// TestPackMissingMethod checks the adapter reports a method the pack lacks.
func TestPackMissingMethod(t *testing.T) {
	source := `
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeVideoContent() {
        return {list: []};
    }
}
`
	runtime, _ := newRuntime(t, source)
	if _, err := runtime.Call(context.Background(), "liveContent", "x"); err != nil {
		// The base class provides liveContent, so this must not fail.
		t.Fatalf("inherited method missing: %v", err)
	}
}

// TestPackTimeout checks a slow pack is stopped by the context deadline.
func TestPackTimeout(t *testing.T) {
	source := `
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        await this.net.sleep(5000);
        return {class: []};
    }
}
`
	runtime, _ := newRuntime(t, source)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := runtime.Call(ctx, "homeContent", true)
	if err == nil {
		t.Fatal("expected a timeout")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout took %v", elapsed)
	}
}

// TestPackStreamRemote checks a remote body reaches the source in chunks.
//
// Async generators, which net.streamBody consumes, are not implemented by
// goja yet, so this covers the stream(url) path a pack uses for proxy bodies.
func TestPackStreamRemote(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "hello world")
	}))
	defer server.Close()
	source := fmt.Sprintf(`
import {Spider} from 'catvod';

export default class Pack extends Spider {
    async homeContent(filter) {
        const reply = await this.net.openStream(%q);
        const parts = [];
        for (;;) {
            const chunk = await reply.read(4);
            if (chunk === null) break;
            parts.push(new TextDecoder().decode(chunk));
        }
        reply.close();
        return {class: [], chunks: parts};
    }
}
`, server.URL)
	runtime, _ := newRuntime(t, source)
	result := callString(t, runtime, "homeContent", true)
	if !strings.Contains(result, `"chunks":["hell","o wo","rld"]`) {
		t.Fatalf("unexpected chunks: %s", result)
	}
}

// TestFactorySupports checks the factory filters runtimes it cannot serve.
func TestFactorySupports(t *testing.T) {
	factory := &Factory{Bundler: &Bundler{}}
	cases := []struct {
		api  string
		want bool
	}{
		{"https://x/site.js", true},
		{"csp_abc", false},
		{"a.py", false},
		{"node:abc", false},
		{"", false},
	}
	for _, testCase := range cases {
		// A JS pack is a type 3 site's api; the same string on a type 1
		// site is a plain HTTP endpoint and must not be bundled.
		site := &model.Site{Type: 3, API: testCase.api}
		if got := factory.Supports(site); got != testCase.want {
			t.Fatalf("Supports(%q) = %v, want %v", testCase.api, got, testCase.want)
		}
	}
}

// TestFactoryIgnoresPlainEndpoint checks a CMS site is never bundled.
//
// A type 0, 1, 2 or 4 site's api is an HTTP endpoint the site package calls
// itself. Bundling it as JavaScript was a bug: it parsed the endpoint as a
// script and reported a syntax error for every such site.
func TestFactoryIgnoresPlainEndpoint(t *testing.T) {
	factory := &Factory{Bundler: &Bundler{}}
	for _, typ := range []int{0, 1, 2, 4} {
		site := &model.Site{Type: typ, API: "http://api.example.com/api.php/provide/vod/"}
		if factory.Supports(site) {
			t.Fatalf("type %d site was bundled as JavaScript", typ)
		}
	}
}

// TestFactoryCreate checks the factory builds one runtime per site key.
func TestFactoryCreate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "site.js")
	if err := os.WriteFile(path, []byte(basePack), 0o644); err != nil {
		t.Fatalf("write pack: %v", err)
	}
	factory := &Factory{Bundler: &Bundler{CacheDir: t.TempDir(), WorkDir: dir}}
	defer factory.Close()
	site := &model.Site{Key: "demo", Type: 3, API: path}
	first, err := factory.Create(context.Background(), site)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	second, err := factory.Create(context.Background(), site)
	if err != nil {
		t.Fatalf("create again: %v", err)
	}
	if first != second {
		t.Fatal("the factory rebuilt a live spider")
	}
}

// TestFactoryRejectsDex checks an unsupported api is reported as such.
func TestFactoryRejectsDex(t *testing.T) {
	factory := &Factory{Bundler: &Bundler{}}
	_, err := factory.Create(context.Background(), &model.Site{Key: "x", API: "csp_abc"})
	if err == nil || !strings.Contains(err.Error(), "DEX") {
		t.Fatalf("expected a DEX error, got %v", err)
	}
}

// TestBundlerCaches checks a second build reuses the cached bundle.
func TestBundlerCaches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "site.js")
	if err := os.WriteFile(path, []byte(basePack), 0o644); err != nil {
		t.Fatalf("write pack: %v", err)
	}
	cache := t.TempDir()
	bundler := &Bundler{CacheDir: cache, WorkDir: dir}
	first, err := bundler.Build(path)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 1 {
		t.Fatalf("bundle was not cached: %v %v", entries, err)
	}
	second, err := bundler.Build(path)
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if first.Key != second.Key || first.JS != second.JS {
		t.Fatal("the cached bundle differs from the built one")
	}
}

// TestBundlerReportsSyntaxErrors checks esbuild diagnostics reach the caller.
func TestBundlerReportsSyntaxErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "site.js")
	if err := os.WriteFile(path, []byte("export default class {"), 0o644); err != nil {
		t.Fatalf("write pack: %v", err)
	}
	_, err := (&Bundler{WorkDir: dir}).Build(path)
	if err == nil || !strings.Contains(err.Error(), "site.js") {
		t.Fatalf("expected a syntax error, got %v", err)
	}
}

// TestParseNetOptions checks the option validator follows NetOptions.
func TestParseNetOptions(t *testing.T) {
	cases := []struct {
		name string
		json string
		want string
	}{
		{"buffer", `{"buffer":9}`, "Buffer must be an integer from 0 to 3"},
		{"download", `{"maxBytes":0}`, "Invalid download size limit"},
		{"threads", `{"threads":9}`, "Invalid download threads"},
		{"callTimeout", `{"callTimeout":-1}`, "callTimeout must not be negative"},
		{"body", `{"body":{}}`, "Body must be text"},
	}
	runtime, _ := newRuntime(t, basePack)
	for _, testCase := range cases {
		value, err := runtime.vm.RunString("(" + testCase.json + ")")
		if err != nil {
			t.Fatalf("%s: %v", testCase.name, err)
		}
		if _, err := parseNetOptions(value); err == nil || !strings.Contains(err.Error(), testCase.want) {
			t.Fatalf("%s: got %v, want %s", testCase.name, err, testCase.want)
		}
	}
}

// TestRequestMethod checks the method aliases.
func TestRequestMethod(t *testing.T) {
	if method, err := requestMethod("HEADER"); err != nil || method != http.MethodHead {
		t.Fatalf("HEADER = %q %v", method, err)
	}
	if _, err := requestMethod("TRACE"); err == nil {
		t.Fatal("TRACE should be rejected")
	}
}

// TestRuleSetOnHost checks isVideoFormat uses the injected rule set.
func TestRuleSetOnHost(t *testing.T) {
	host := &Host{Rules: rules.New(nil)}
	if !host.IsVideoFormat("https://example.com/hls/stream/index.m3u8?token=1") {
		t.Fatal("plain m3u8 was not detected")
	}
	if host.IsVideoFormat("https://example.com/page.html") {
		t.Fatal("an html page was treated as video")
	}
}

// TestJSProxyResponse checks a proxy reply is validated like Android does.
func TestJSProxyResponse(t *testing.T) {
	runtime, _ := newRuntime(t, basePack)
	cases := []struct {
		source string
		want   string
	}{
		{"[200, 'text/plain', 'ok']", ""},
		{"[99, 'text/plain', 'ok']", "100 to 599"},
		{"[200, 1, 'ok']", "MIME requires a string"},
		{"[200, 'text/plain']", "requires status, MIME and body"},
	}
	for _, testCase := range cases {
		value, err := runtime.vm.RunString(testCase.source)
		if err != nil {
			t.Fatalf("%s: %v", testCase.source, err)
		}
		response, err := parseProxyResponse(runtime, value)
		if testCase.want == "" {
			if err != nil || response.Status != 200 || string(response.Body) != "ok" {
				t.Fatalf("%s: %v %+v", testCase.source, err, response)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), testCase.want) {
			t.Fatalf("%s: got %v, want %s", testCase.source, err, testCase.want)
		}
	}
}

// memoryStore is a LocalStore for the storage test.
type memoryStore struct {
	values map[string]string
}

func (s *memoryStore) Get(key string) (string, bool) {
	value, ok := s.values[key]
	return value, ok
}

func (s *memoryStore) Set(key, value string) error {
	s.values[key] = value
	return nil
}

func (s *memoryStore) Delete(key string) error {
	delete(s.values, key)
	return nil
}

// TestAdapterSatisfiesSpider checks jsSpider implements the interface.
func TestAdapterSatisfiesSpider(t *testing.T) {
	var _ spider.Spider = (*jsSpider)(nil)
}

func TestRemoteSiblingResolvesProxyURL(t *testing.T) {
	// Proxy URLs carry a second scheme inside their path; a naive path join
	// would turn "https://" into "https:/" and the fetch would 404.
	b := &Bundler{}
	got, ok := b.remoteSibling(
		"https://gh-proxy.org/https://raw.githubusercontent.com/u/r/main/js/lib/drpy2.min.js",
		"tv:pack",
		"./drpy-core-lite.min.js",
	)
	if !ok {
		t.Fatal("remoteSibling did not resolve a relative import")
	}
	want := "https://gh-proxy.org/https://raw.githubusercontent.com/u/r/main/js/lib/drpy-core-lite.min.js"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRemoteSiblingLeavesPackagesAlone(t *testing.T) {
	b := &Bundler{}
	if _, ok := b.remoteSibling("https://host/x.js", "tv:pack", "cheerio"); ok {
		t.Fatal("remoteSibling claimed a bare specifier")
	}
}

func TestRemoteSiblingSkipsEmbeddedHelpers(t *testing.T) {
	// lib/catvod.js imports ./net.js, which must come from the asset tree.
	b := &Bundler{}
	if _, ok := b.remoteSibling("https://host/x.js", "lib/catvod.js", "./net.js"); ok {
		t.Fatal("remoteSibling took an embedded helper import")
	}
}
