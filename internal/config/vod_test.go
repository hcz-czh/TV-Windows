package config_test

import (
	"context"
	"errors"
	"testing"

	"tv-windows/internal/config"
	"tv-windows/internal/model"
)

// fakeFetcher serves bodies by URL and records what was asked for.
type fakeFetcher struct {
	bodies map[string]string
	asked  []string
}

func (f *fakeFetcher) fetch(_ context.Context, rawURL string) (string, error) {
	f.asked = append(f.asked, rawURL)
	body, ok := f.bodies[rawURL]
	if !ok {
		return "", errors.New("404")
	}
	return body, nil
}

func newLoader(bodies map[string]string) (*config.Loader, *fakeFetcher, *config.MemoryStore) {
	ff := &fakeFetcher{bodies: bodies}
	store := config.NewMemoryStore()
	return config.NewLoader(ff.fetch, store), ff, store
}

const vodJSON = `{
  "spider": "https://host/spider.jar",
  "logo": "https://host/logo.png",
  "notice": "公告",
  "wallpaper": "https://host/wall.jpg",
  "sites": [
    {"key": "a", "name": "A", "type": 0, "api": "https://a/api.php/provide/vod/"},
    {"key": "b", "name": "B", "type": 1, "api": "https://b/api"},
    {"key": "a", "name": "A dup", "type": 0, "api": "https://a2/"}
  ],
  "parses": [
    {"name": "解析一", "type": 0, "url": "https://jx/?url="},
    {"name": "解析二", "type": 0, "url": "https://jx2/?url="}
  ],
  "flags": ["qq", "youku"],
  "ads": ["ads.example.com"],
  "hosts": ["a.com=1.2.3.4"]
}`

func TestLoadVod(t *testing.T) {
	l, _, store := newLoader(map[string]string{"https://sub/vod.json": vodJSON})
	state, err := l.LoadVod(context.Background(), "https://sub/vod.json", config.VodOptions{})
	if err != nil {
		t.Fatalf("LoadVod: %v", err)
	}
	if len(state.Sites) != 2 {
		t.Fatalf("sites = %d, want 2 after dedup: %+v", len(state.Sites), keys(state.Sites))
	}
	if state.Sites[0].Jar != "https://host/spider.jar" {
		t.Fatalf("jar not inherited: %q", state.Sites[0].Jar)
	}
	if state.Home != state.Sites[0] {
		t.Fatal("home should be the first site when unset")
	}
	if len(state.Parses) != 3 {
		t.Fatalf("parses = %d, want built-in + 2", len(state.Parses))
	}
	if state.Parses[0].Type != 4 || state.Parses[0].Name != model.GodName {
		t.Fatalf("built-in parse = %+v", state.Parses[0])
	}
	if state.Parse != state.Parses[0] {
		t.Fatal("default parse should be the built-in one")
	}
	if state.Logo != "https://host/logo.png" || state.Notice != "公告" {
		t.Fatalf("logo/notice = %q/%q", state.Logo, state.Notice)
	}
	if state.Wall != "https://host/wall.jpg" {
		t.Fatalf("wall = %q", state.Wall)
	}
	if len(state.Flags) != 2 || state.Flags[1] != "youku" {
		t.Fatalf("flags = %v", state.Flags)
	}
	if len(state.Ads) != 1 || state.Hosts[0] != "a.com=1.2.3.4" {
		t.Fatalf("ads/hosts = %v/%v", state.Ads, state.Hosts)
	}
	if got := store.Find("https://sub/vod.json", config.KindVod); got == nil {
		t.Fatal("subscription not saved")
	}
}

func keys(sites []*model.Site) []string {
	out := make([]string, len(sites))
	for i, s := range sites {
		out[i] = s.Key
	}
	return out
}

func TestLoadVodHomeAndParseSelection(t *testing.T) {
	// The remembered site and parse live on the saved subscription, not in
	// the subscription file, which is what Config.home/parse are for.
	l, _, store := newLoader(map[string]string{"https://sub/a.json": vodJSON})
	if err := store.Save(&config.Config{
		Type:  int(config.KindVod),
		URL:   "https://sub/a.json",
		Home:  "b",
		Parse: "解析二",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	state, err := l.LoadVod(context.Background(), "https://sub/a.json", config.VodOptions{})
	if err != nil {
		t.Fatalf("LoadVod: %v", err)
	}
	if state.Home.Key != "b" {
		t.Fatalf("home = %q", state.Home.Key)
	}
	if state.Parse.Name != "解析二" {
		t.Fatalf("parse = %q", state.Parse.Name)
	}
}

func TestLoadVodDepot(t *testing.T) {
	bodies := map[string]string{
		"https://relay/list.json": `{"urls":[{"name":"线路一","url":"https://real/vod.json"},{"name":"线路二","url":"https://other/vod.json"}]}`,
		"https://real/vod.json":   vodJSON,
	}
	l, ff, store := newLoader(bodies)
	// Seed the relay so the deletion can be observed.
	if err := store.Save(&config.Config{Type: int(config.KindVod), URL: "https://relay/list.json", Name: "中转"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	state, err := l.LoadVod(context.Background(), "https://relay/list.json", config.VodOptions{})
	if err != nil {
		t.Fatalf("LoadVod: %v", err)
	}
	if len(state.Sites) != 2 {
		t.Fatalf("sites = %d", len(state.Sites))
	}
	if len(ff.asked) != 2 || ff.asked[1] != "https://real/vod.json" {
		t.Fatalf("asked = %v", ff.asked)
	}
	if store.Find("https://relay/list.json", config.KindVod) != nil {
		t.Fatal("relay URL should be dropped from the saved list")
	}
	if store.Find("https://real/vod.json", config.KindVod) == nil {
		t.Fatal("resolved depot should be saved")
	}
}

func TestLoadVodDepotLoop(t *testing.T) {
	bodies := map[string]string{
		"https://loop/a.json": `{"urls":[{"url":"https://loop/b.json"}]}`,
		"https://loop/b.json": `{"urls":[{"url":"https://loop/a.json"}]}`,
	}
	l, _, _ := newLoader(bodies)
	if _, err := l.LoadVod(context.Background(), "https://loop/a.json", config.VodOptions{}); !errors.Is(err, config.ErrTooDeep) {
		t.Fatalf("err = %v, want ErrTooDeep", err)
	}
}

func TestLoadVodDepotEmpty(t *testing.T) {
	l, _, _ := newLoader(map[string]string{"https://sub/x.json": `{"urls":[]}`})
	if _, err := l.LoadVod(context.Background(), "https://sub/x.json", config.VodOptions{}); !errors.Is(err, config.ErrDepotEmpty) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadVodMessage(t *testing.T) {
	l, _, _ := newLoader(map[string]string{"https://sub/x.json": `{"msg":"订阅已失效"}`})
	_, err := l.LoadVod(context.Background(), "https://sub/x.json", config.VodOptions{})
	if err == nil || err.Error() != "订阅已失效" {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadVodNotJSON(t *testing.T) {
	l, _, _ := newLoader(map[string]string{"https://sub/x.json": "CCTV1,http://a/1\n"})
	if _, err := l.LoadVod(context.Background(), "https://sub/x.json", config.VodOptions{}); !errors.Is(err, config.ErrNotJSON) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadVodEmptyBody(t *testing.T) {
	l, _, _ := newLoader(map[string]string{"https://sub/x.json": "   "})
	if _, err := l.LoadVod(context.Background(), "https://sub/x.json", config.VodOptions{}); !errors.Is(err, config.ErrEmptyBody) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadVodEncodedBody(t *testing.T) {
	// "**" suffix in the body triggers the base64 transport encoding.
	encoded := "AbCdEfGh**eyJzaXRlcyI6W3sia2V5IjoieCIsIm5hbWUiOiJYIn1dfQ=="
	l, _, _ := newLoader(map[string]string{"https://sub/e.json": encoded})
	state, err := l.LoadVod(context.Background(), "https://sub/e.json", config.VodOptions{})
	if err != nil {
		t.Fatalf("LoadVod: %v", err)
	}
	if len(state.Sites) != 1 || state.Sites[0].Key != "x" {
		t.Fatalf("sites = %+v", state.Sites)
	}
}

func TestLoadVodCustomWebName(t *testing.T) {
	l, _, _ := newLoader(map[string]string{"https://sub/v.json": `{"sites":[{"key":"k","name":"K"}]}`})
	state, err := l.LoadVod(context.Background(), "https://sub/v.json", config.VodOptions{WebName: "网页"})
	if err != nil {
		t.Fatalf("LoadVod: %v", err)
	}
	if state.Parses[0].Name != "网页" {
		t.Fatalf("web name = %q", state.Parses[0].Name)
	}
}

func TestLoadVodNoSites(t *testing.T) {
	l, _, _ := newLoader(map[string]string{"https://sub/e.json": `{"notice":"hi"}`})
	state, err := l.LoadVod(context.Background(), "https://sub/e.json", config.VodOptions{})
	if err != nil {
		t.Fatalf("LoadVod: %v", err)
	}
	if len(state.Sites) != 0 || state.Home == nil || state.Home.Key != "" {
		t.Fatalf("empty config should still produce an empty home: %+v", state.Home)
	}
	if len(state.Parses) != 1 || state.Parse == nil {
		t.Fatalf("built-in parse missing: %+v", state.Parses)
	}
}

func TestVodSelectors(t *testing.T) {
	l, _, _ := newLoader(map[string]string{"https://sub/v.json": vodJSON})
	state, err := l.LoadVod(context.Background(), "https://sub/v.json", config.VodOptions{})
	if err != nil {
		t.Fatalf("LoadVod: %v", err)
	}
	state.SelectHome(state.Sites[1])
	if state.Config.Home != state.Sites[1].Key {
		t.Fatalf("home not recorded: %q", state.Config.Home)
	}
	state.SelectParse(state.Parses[1])
	if state.Config.Parse != state.Parses[1].Name {
		t.Fatalf("parse not recorded: %q", state.Config.Parse)
	}
	if got := state.FindParse("nope"); got.Name != "" {
		t.Fatalf("unknown parse should be empty: %+v", got)
	}
	if got := state.ParsesOfType(0); len(got) != 2 {
		t.Fatalf("type 0 parses = %d", len(got))
	}
}

func TestVodParsesForFlag(t *testing.T) {
	fields, err := model.FieldsOf([]byte(vodJSON))
	if err != nil {
		t.Fatalf("fields: %v", err)
	}
	_ = fields
	l, _, _ := newLoader(map[string]string{"https://sub/v.json": `{
	  "parses": [
	    {"name":"通用","type":0,"url":"https://jx/?url="},
	    {"name":"腾讯","type":0,"url":"https://jx2/?url=","ext":{"flag":["qq"]}}
	  ]}`})
	state, err := l.LoadVod(context.Background(), "https://sub/v.json", config.VodOptions{})
	if err != nil {
		t.Fatalf("LoadVod: %v", err)
	}
	got := state.ParsesForFlag(0, "qq")
	if len(got) != 1 || got[0].Name != "腾讯" {
		t.Fatalf("flag filter = %+v", got)
	}
	// An unknown flag falls back to every parse of that type.
	if got := state.ParsesForFlag(0, "youku"); len(got) != 2 {
		t.Fatalf("fallback = %d", len(got))
	}
}
