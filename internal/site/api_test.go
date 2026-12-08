package site_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"tv-windows/internal/model"
	"tv-windows/internal/net"
	"tv-windows/internal/rules"
	"tv-windows/internal/site"
)

// cms serves the Apple CMS XML and JSON shapes and records every request.
type cms struct {
	server   *httptest.Server
	requests []*http.Request
	queries  []url.Values
	bodies   []string
	handler  func(w http.ResponseWriter, r *http.Request, body url.Values)
}

func newCMS(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body url.Values)) *cms {
	t.Helper()
	c := &cms{handler: handler}
	c.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := ""
		if r.Method == http.MethodPost {
			data := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(data)
			raw = string(data)
			if parsed, err := url.ParseQuery(raw); err == nil {
				r.Form = parsed
			}
		}
		_ = r.ParseForm()
		c.requests = append(c.requests, r)
		c.queries = append(c.queries, r.Form)
		c.bodies = append(c.bodies, raw)
		c.handler(w, r, r.Form)
	}))
	t.Cleanup(c.server.Close)
	return c
}

func (c *cms) lastQuery() url.Values { return c.queries[len(c.queries)-1] }

func newAPI() *site.API {
	return &site.API{HTTP: net.New(), Rules: rules.New(nil)}
}

const homeXML = `<?xml version="1.0" encoding="utf-8"?>
<rss version="5.1">
  <class><ty id="1">动作片</ty><ty id="2">喜剧片</ty></class>
  <list page="1" pagecount="10" pagesize="20" recordcount="200">
    <video>
      <id>100</id><name>示例影片</name><type>动作片</type>
      <pic>/upload/100.jpg</pic><note>HD</note><year>2024</year>
      <area>大陆</area><director>导演</director><actor>演员</actor>
      <dl><dd flag="ffm3u8"><![CDATA[第1集$https://cdn/a.m3u8#第2集$https://cdn/b.m3u8]]></dd></dl>
      <des><![CDATA[剧情]]></des>
    </video>
  </list>
</rss>`

func TestHomeType0XML(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		_, _ = w.Write([]byte(homeXML))
	})
	api := newAPI()
	s := &model.Site{Key: "a", Name: "A", Type: 0, API: c.server.URL + "/api.php/provide/vod/"}
	result, err := api.Home(context.Background(), s)
	if err != nil {
		t.Fatalf("Home: %v", err)
	}
	if len(result.Types) != 2 || result.Types[0].TypeName != "动作片" {
		t.Fatalf("types = %+v", result.Types)
	}
	if len(result.List) != 1 {
		t.Fatalf("list = %d", len(result.List))
	}
	vod := result.List[0]
	if vod.Name != "示例影片" || vod.Note != "HD" {
		t.Fatalf("vod = %+v", vod)
	}
	want := c.server.URL + "/upload/100.jpg"
	if vod.Pic != want {
		t.Fatalf("pic = %q, want %q", vod.Pic, want)
	}
	if len(vod.Flags) != 1 || len(vod.Flags[0].Episodes) != 2 {
		t.Fatalf("flags = %+v", vod.Flags)
	}
	if vod.Flags[0].Episodes[0].Name != "第1集" || vod.Flags[0].Episodes[0].URL != "https://cdn/a.m3u8" {
		t.Fatalf("episode = %+v", vod.Flags[0].Episodes[0])
	}
}

func TestHomePicTrailerKept(t *testing.T) {
	body := strings.Replace(homeXML, "/upload/100.jpg", "/upload/100.jpg@Referer=https://ref/", 1)
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(body))
	})
	api := newAPI()
	s := &model.Site{Key: "a", Type: 0, API: c.server.URL + "/api.php"}
	result, err := api.Home(context.Background(), s)
	if err != nil {
		t.Fatalf("Home: %v", err)
	}
	want := c.server.URL + "/upload/100.jpg@Referer=https://ref/"
	if got := result.List[0].Pic; got != want {
		t.Fatalf("pic = %q, want %q", got, want)
	}
}

func TestHomeFetchPicWhenMissing(t *testing.T) {
	const homeNoPic = `{"class":[{"type_id":"1","type_name":"电影"}],"list":[{"vod_id":1,"vod_name":"A","vod_pic":"","type_name":"电影"}]}`
	const detailWithPic = `{"list":[{"vod_id":1,"vod_name":"A","vod_pic":"https://cdn/1.jpg"}]}`
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, form url.Values) {
		if form.Get("ids") != "" {
			_, _ = w.Write([]byte(detailWithPic))
			return
		}
		_, _ = w.Write([]byte(homeNoPic))
	})
	api := newAPI()
	s := &model.Site{Key: "b", Type: 1, API: c.server.URL + "/api"}
	result, err := api.Home(context.Background(), s)
	if err != nil {
		t.Fatalf("Home: %v", err)
	}
	if len(result.List) != 1 || result.List[0].Pic != "https://cdn/1.jpg" {
		t.Fatalf("pic not filled: %+v", result.List)
	}
}

func TestHomeCategoriesFilter(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(homeXML))
	})
	api := newAPI()
	s := &model.Site{Key: "a", Type: 0, API: c.server.URL + "/api.php", Categories: []string{"喜剧片"}}
	result, err := api.Home(context.Background(), s)
	if err != nil {
		t.Fatalf("Home: %v", err)
	}
	if len(result.Types) != 1 || result.Types[0].TypeName != "喜剧片" {
		t.Fatalf("types = %+v", result.Types)
	}
}

func TestCategoryType1Filter(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{"page":2,"pagecount":5,"list":[]}`))
	})
	api := newAPI()
	s := &model.Site{Key: "b", Type: 1, API: c.server.URL + "/api"}
	_, err := api.Category(context.Background(), s, site.CategoryRequest{
		TID:    "1",
		Page:   "2",
		Filter: map[string]string{"area": "大陆", "year": "2024"},
	})
	if err != nil {
		t.Fatalf("Category: %v", err)
	}
	q := c.lastQuery()
	if q.Get("ac") != "detail" || q.Get("t") != "1" || q.Get("pg") != "2" {
		t.Fatalf("query = %v", q)
	}
	var filter map[string]string
	if err := json.Unmarshal([]byte(q.Get("f")), &filter); err != nil {
		t.Fatalf("f = %q: %v", q.Get("f"), err)
	}
	if filter["area"] != "大陆" || filter["year"] != "2024" {
		t.Fatalf("filter = %v", filter)
	}
}

func TestCategoryType4ExtBase64(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{"list":[]}`))
	})
	api := newAPI()
	s := &model.Site{Key: "d", Type: 4, API: c.server.URL + "/api"}
	_, err := api.Category(context.Background(), s, site.CategoryRequest{
		TID:    "9",
		Page:   "1",
		Filter: map[string]string{"area": "香港"},
	})
	if err != nil {
		t.Fatalf("Category: %v", err)
	}
	q := c.lastQuery()
	raw := q.Get("ext")
	if raw == "" {
		t.Fatalf("ext missing: %v", q)
	}
	decoded, err := base64URLDecode(raw)
	if err != nil {
		t.Fatalf("ext %q: %v", raw, err)
	}
	var filter map[string]string
	if err := json.Unmarshal(decoded, &filter); err != nil {
		t.Fatalf("ext json: %v", err)
	}
	if filter["area"] != "香港" {
		t.Fatalf("filter = %v", filter)
	}
}

func base64URLDecode(s string) ([]byte, error) {
	return decodeStdURL(s)
}

func TestSearchFirstPageOmitsPg(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{"list":[]}`))
	})
	api := newAPI()
	s := &model.Site{Key: "b", Type: 1, API: c.server.URL + "/api"}
	if _, err := api.Search(context.Background(), s, "测试", false, "1"); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if _, ok := c.lastQuery()["pg"]; ok {
		t.Fatalf("first page must not send pg: %v", c.lastQuery())
	}
	if got := c.lastQuery().Get("wd"); got != "测试" {
		t.Fatalf("wd = %q", got)
	}
	if c.lastQuery().Get("quick") != "false" {
		t.Fatalf("quick = %q", c.lastQuery().Get("quick"))
	}
	if _, err := api.Search(context.Background(), s, "测试", false, "3"); err != nil {
		t.Fatalf("Search page 3: %v", err)
	}
	if got := c.lastQuery().Get("pg"); got != "3" {
		t.Fatalf("pg = %q", got)
	}
}

func TestSearchTranscodesKeyword(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{"list":[]}`))
	})
	api := newAPI()
	s := &model.Site{Key: "b", Type: 1, API: c.server.URL + "/api", Lang: "zh-tw"}
	if _, err := api.Search(context.Background(), s, "繁体", true, "1"); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if got := c.lastQuery().Get("wd"); got != "繁體" {
		t.Fatalf("wd = %q, want 繁體", got)
	}
}

func TestExtendOverThresholdPosts(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{"list":[]}`))
	})
	api := newAPI()
	ext := strings.Repeat("x", 1001)
	s := &model.Site{Key: "b", Type: 1, API: c.server.URL + "/api", Ext: ext}
	if _, err := api.Category(context.Background(), s, site.CategoryRequest{TID: "1", Page: "1"}); err != nil {
		t.Fatalf("Category: %v", err)
	}
	req := c.requests[len(c.requests)-1]
	if req.Method != http.MethodPost {
		t.Fatalf("method = %s, want POST", req.Method)
	}
	if !strings.Contains(c.bodies[len(c.bodies)-1], "extend=") {
		t.Fatalf("body = %q", c.bodies[len(c.bodies)-1])
	}
}

func TestExtendAtThresholdStaysGet(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{"list":[]}`))
	})
	api := newAPI()
	ext := strings.Repeat("x", 1000)
	s := &model.Site{Key: "b", Type: 1, API: c.server.URL + "/api", Ext: ext}
	if _, err := api.Category(context.Background(), s, site.CategoryRequest{TID: "1", Page: "1"}); err != nil {
		t.Fatalf("Category: %v", err)
	}
	if got := c.requests[len(c.requests)-1].Method; got != http.MethodGet {
		t.Fatalf("method = %s, want GET", got)
	}
}

const detailJSON = `{
  "list": [{
    "vod_id": 100, "vod_name": "示例影片",
    "vod_play_from": "ffm3u8$$$youku$$$",
    "vod_play_url": "第1集$https://cdn/a.m3u8#第2集$https://cdn/b.m3u8$$$第1集$https://cdn/c.m3u8$$$"
  }]
}`

func TestDetailType1Flags(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(detailJSON))
	})
	api := newAPI()
	s := &model.Site{Key: "b", Type: 1, API: c.server.URL + "/api"}
	result, err := api.Detail(context.Background(), s, site.DetailRequest{ID: "100"})
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if c.lastQuery().Get("ac") != "detail" || c.lastQuery().Get("ids") != "100" {
		t.Fatalf("query = %v", c.lastQuery())
	}
	vod := result.FirstVod()
	if vod == nil {
		t.Fatal("no vod")
	}
	if len(vod.Flags) != 2 {
		t.Fatalf("flags = %d, want 2 (empty third flag dropped)", len(vod.Flags))
	}
	if vod.Flags[0].Flag != "ffm3u8" || len(vod.Flags[0].Episodes) != 2 {
		t.Fatalf("flag0 = %+v", vod.Flags[0])
	}
	if vod.Flags[1].Flag != "youku" || len(vod.Flags[1].Episodes) != 1 {
		t.Fatalf("flag1 = %+v", vod.Flags[1])
	}
}

func TestDetailDollarInURLKept(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{"list":[{"vod_id":1,"vod_name":"A","vod_play_from":"f","vod_play_url":"第1集$http://x/a.m3u8?token=$sig"}]}`))
	})
	api := newAPI()
	s := &model.Site{Key: "b", Type: 1, API: c.server.URL + "/api"}
	result, err := api.Detail(context.Background(), s, site.DetailRequest{ID: "1"})
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	ep := result.FirstVod().Flags[0].Episodes[0]
	if ep.URL != "http://x/a.m3u8?token=$sig" {
		t.Fatalf("url = %q", ep.URL)
	}
	if ep.Name != "第1集" {
		t.Fatalf("name = %q", ep.Name)
	}
}

func TestPlayerType1DirectStream(t *testing.T) {
	api := newAPI()
	const media = "https://cdn.example.com/live/stream.m3u8"
	s := &model.Site{Key: "b", Type: 1, API: "http://unused/", Header: map[string]string{"Referer": "https://ref/"}}
	result, err := api.Player(context.Background(), s, site.PlayerRequest{
		Flag: "ffm3u8",
		ID:   media,
	})
	if err != nil {
		t.Fatalf("Player: %v", err)
	}
	if result.URL.Current() != media {
		t.Fatalf("url = %q", result.URL.Current())
	}
	if result.Parse == nil || *result.Parse != 0 {
		want := 0
		t.Fatalf("parse = %v, want %d", ptrValue(result.Parse), want)
	}
	if result.Header["Referer"] != "https://ref/" {
		t.Fatalf("header = %v", result.Header)
	}
}

func TestPlayerType2PageNeedsParse(t *testing.T) {
	api := newAPI()
	s := &model.Site{Key: "c", Type: 2, API: "http://unused/"}
	result, err := api.Player(context.Background(), s, site.PlayerRequest{ID: "https://site/watch/1.html"})
	if err != nil {
		t.Fatalf("Player: %v", err)
	}
	if result.Parse == nil || *result.Parse != 1 {
		t.Fatalf("parse = %v, want 1 for an html page", result.Parse)
	}
}

func TestPlayerPlayURLForcesParse(t *testing.T) {
	api := newAPI()
	s := &model.Site{Key: "c", Type: 2, API: "http://unused/", PlayURL: "https://jx/?url="}
	result, err := api.Player(context.Background(), s, site.PlayerRequest{ID: "https://cdn/a.m3u8"})
	if err != nil {
		t.Fatalf("Player: %v", err)
	}
	if result.Parse == nil || *result.Parse != 1 {
		t.Fatalf("parse = %v, want 1 when playUrl is set", result.Parse)
	}
	if result.PlayURL != "https://jx/?url=" {
		t.Fatalf("playUrl = %q", result.PlayURL)
	}
}

func TestPlayerQualityPosition(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{"url":["高清","https://cdn/hd.m3u8","标清","https://cdn/sd.m3u8"],"flag":"f"}`))
	})
	api := newAPI()
	s := &model.Site{Key: "d", Type: 4, API: c.server.URL + "/api"}
	result, err := api.Player(context.Background(), s, site.PlayerRequest{Flag: "f", ID: "1", QualityPosition: 1})
	if err != nil {
		t.Fatalf("Player: %v", err)
	}
	if got := result.URL.Current(); got != "https://cdn/sd.m3u8" {
		t.Fatalf("current = %q", got)
	}
	if result.Key != "d" || result.Flag != "f" {
		t.Fatalf("key/flag = %q/%q", result.Key, result.Flag)
	}
	if got := c.lastQuery().Get("play"); got != "1" {
		t.Fatalf("play = %q", got)
	}
}

func TestPlayerType4MissingURL(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{}`))
	})
	api := newAPI()
	s := &model.Site{Key: "d", Type: 4, API: c.server.URL + "/api"}
	if _, err := api.Player(context.Background(), s, site.PlayerRequest{Flag: "f", ID: "1"}); err == nil {
		t.Fatal("empty url should be an error")
	}
}

func TestActionType4(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		_, _ = w.Write([]byte(`{"list":[{"vod_id":1,"vod_name":"more"}]}`))
	})
	api := newAPI()
	s := &model.Site{Key: "d", Type: 4, API: c.server.URL + "/api"}
	result, err := api.Action(context.Background(), s, c.server.URL+"/action")
	if err != nil {
		t.Fatalf("Action: %v", err)
	}
	if len(result.List) != 1 {
		t.Fatalf("list = %d", len(result.List))
	}
}

func TestActionCMSEmpty(t *testing.T) {
	api := newAPI()
	s := &model.Site{Key: "b", Type: 1, API: "http://unused/"}
	result, err := api.Action(context.Background(), s, "anything")
	if err != nil {
		t.Fatalf("Action: %v", err)
	}
	if !result.IsEmpty() {
		t.Fatalf("expected an empty result, got %+v", result)
	}
}

func TestDetailLocalFile(t *testing.T) {
	api := newAPI()
	s := &model.Site{Key: site.LocalKey}
	result, err := api.Detail(context.Background(), s, site.DetailRequest{ID: "D:/movies/a.mkv"})
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	vod := result.FirstVod()
	if vod == nil || len(vod.Flags) != 1 || len(vod.Flags[0].Episodes) != 1 {
		t.Fatalf("vod = %+v", vod)
	}
	if vod.Flags[0].Episodes[0].URL != "D:/movies/a.mkv" {
		t.Fatalf("episode url = %q", vod.Flags[0].Episodes[0].URL)
	}
}

func TestDetailPushMultiLine(t *testing.T) {
	api := newAPI()
	s := &model.Site{Key: site.PushKey}
	result, err := api.Detail(context.Background(), s, site.DetailRequest{
		ID: "第1集$https://cdn/a.m3u8\nhttps://cdn/b.m3u8",
	})
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	vod := result.FirstVod()
	if vod == nil || len(vod.Flags) != 1 {
		t.Fatalf("vod = %+v", vod)
	}
	eps := vod.Flags[0].Episodes
	if len(eps) != 2 {
		t.Fatalf("episodes = %d", len(eps))
	}
	if eps[0].Name != "第1集" || eps[0].URL != "https://cdn/a.m3u8" {
		t.Fatalf("episode0 = %+v", eps[0])
	}
	if eps[1].Name != "02" || eps[1].URL != "https://cdn/b.m3u8" {
		t.Fatalf("episode1 = %+v", eps[1])
	}
}

func TestUnknownSiteKey(t *testing.T) {
	api := newAPI()
	if _, err := api.Home(context.Background(), nil); err == nil {
		t.Fatal("nil site should fail")
	}
	if _, err := api.Detail(context.Background(), nil, site.DetailRequest{ID: "1"}); err == nil {
		t.Fatal("nil site should fail")
	}
}

func TestHTTPErrorSurfaces(t *testing.T) {
	c := newCMS(t, func(w http.ResponseWriter, _ *http.Request, _ url.Values) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("blocked"))
	})
	api := newAPI()
	s := &model.Site{Key: "b", Type: 1, API: c.server.URL + "/api"}
	_, err := api.Home(context.Background(), s)
	if err == nil {
		t.Fatal("403 should fail")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnsupportedSpiderRuntime(t *testing.T) {
	api := newAPI()
	s := &model.Site{Key: "e", Type: 3, API: "csp_Test"}
	_, err := api.Home(context.Background(), s)
	if err == nil || !strings.Contains(err.Error(), "DEX") {
		want := "a DEX runtime error"
		t.Fatalf("err = %v, want %s", err, want)
	}
}

func TestSourceURLUnwrapped(t *testing.T) {
	api := newAPI()
	s := &model.Site{Key: "b", Type: 1, API: "http://unused/"}
	result, err := api.Player(context.Background(), s, site.PlayerRequest{
		ID: "source://episode?id=https://cdn/a.m3u8&target=webview",
	})
	if err != nil {
		t.Fatalf("Player: %v", err)
	}
	if got := result.URL.Current(); got != "https://cdn/a.m3u8" {
		t.Fatalf("url = %q", got)
	}
}

func TestHomeVideoMergesList(t *testing.T) {
	stub := &stubFactory{spider: &stubSpider{
		home:  `{"class":[{"type_id":"1","type_name":"电影"}]}`,
		video: `{"list":[{"vod_id":1,"vod_name":"推荐"}]}`,
	}}
	api := &site.API{HTTP: net.New(), Spiders: newLoader(stub), Rules: rules.New(nil)}
	s := &model.Site{Key: "s", Type: 3, API: "csp_x"}
	result, err := api.Home(context.Background(), s)
	if err != nil {
		t.Fatalf("Home: %v", err)
	}
	if len(result.Types) != 1 || len(result.List) != 1 || result.List[0].Name != "推荐" {
		t.Fatalf("result = %+v", result)
	}
}

func TestCategoryViaSpider(t *testing.T) {
	seen := ""
	stub := &stubFactory{spider: &stubSpider{
		category: func(tid, page string, filter bool, extend map[string]string) string {
			seen = fmt.Sprintf("%s|%s|%v|%v", tid, page, filter, extend)
			return `{"list":[{"vod_id":2,"vod_name":"S"}]}`
		},
	}}
	api := &site.API{HTTP: net.New(), Spiders: newLoader(stub), Rules: rules.New(nil)}
	s := &model.Site{Key: "s", Type: 3, API: "spider.js"}
	result, err := api.Category(context.Background(), s, site.CategoryRequest{
		TID:           "7",
		Page:          "2",
		FilterEnabled: true,
		Filter:        map[string]string{"area": "美国"},
	})
	if err != nil {
		t.Fatalf("Category: %v", err)
	}
	if seen != "7|2|true|map[area:美国]" {
		t.Fatalf("spider saw %q", seen)
	}
	if len(result.List) != 1 || result.List[0].Site != s {
		t.Fatalf("list = %+v", result.List)
	}
}

func TestSearchViaSpiderFirstPage(t *testing.T) {
	pages := []string{}
	stub := &stubFactory{spider: &stubSpider{
		search: func(keyword string, quick bool, page string) string {
			pages = append(pages, fmt.Sprintf("%s|%v|%s", keyword, quick, page))
			return `{"list":[]}`
		},
	}}
	api := &site.API{HTTP: net.New(), Spiders: newLoader(stub), Rules: rules.New(nil)}
	s := &model.Site{Key: "s", Type: 3, API: "spider.js"}
	if _, err := api.Search(context.Background(), s, "k", false, "1"); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if _, err := api.Search(context.Background(), s, "k", false, "2"); err != nil {
		t.Fatalf("Search page 2: %v", err)
	}
	if len(pages) != 2 || pages[0] != "k|false|" || pages[1] != "k|false|2" {
		t.Fatalf("pages = %v", pages)
	}
}

func TestDetailViaSpider(t *testing.T) {
	stub := &stubFactory{spider: &stubSpider{
		detail: func(ids []string) string {
			if len(ids) != 1 || ids[0] != "42" {
				t.Errorf("ids = %v", ids)
			}
			return `{"list":[{"vod_id":"42","vod_name":"S","vod_play_from":"f","vod_play_url":"1$https://cdn/a.m3u8"}]}`
		},
	}}
	api := &site.API{HTTP: net.New(), Spiders: newLoader(stub), Rules: rules.New(nil)}
	s := &model.Site{Key: "s", Type: 3, API: "spider.js"}
	result, err := api.Detail(context.Background(), s, site.DetailRequest{ID: "42"})
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if len(result.FirstVod().Flags) != 1 {
		t.Fatalf("flags = %+v", result.FirstVod().Flags)
	}
}

func TestPlayerViaSpiderFlags(t *testing.T) {
	stub := &stubFactory{spider: &stubSpider{
		player: func(flag, id string, vip []string) string {
			return `{"url":"https://cdn/a.m3u8","flag":"f"}`
		},
	}}
	api := &site.API{HTTP: net.New(), Spiders: newLoader(stub), Rules: rules.New(nil), Flags: []string{"qq"}}
	s := &model.Site{Key: "s", Type: 3, API: "spider.js", Header: map[string]string{"Referer": "https://r/"}}
	result, err := api.Player(context.Background(), s, site.PlayerRequest{Flag: "f", ID: "1"})
	if err != nil {
		t.Fatalf("Player: %v", err)
	}
	if result.URL.Current() != "https://cdn/a.m3u8" {
		t.Fatalf("url = %q", result.URL.Current())
	}
	if result.Header["Referer"] != "https://r/" {
		t.Fatalf("header = %v", result.Header)
	}
}
