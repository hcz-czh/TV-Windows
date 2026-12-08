package config_test

import (
	"context"
	"testing"

	"tv-windows/internal/config"
	"tv-windows/internal/model"
)

const liveJSON = `{
  "spider": "https://host/spider.jar",
  "lives": [
    {"name": "源一", "url": "https://host/one.m3u", "ua": "UA1"},
    {"name": "源二", "api": "csp_Live", "ext": "https://host/ext.json"},
    {"name": "源一", "url": "https://host/dup.m3u"}
  ],
  "rules": [{"name": "r", "hosts": ["host"]}],
  "ads": ["ads.example.com"]
}`

func TestLoadLiveJSON(t *testing.T) {
	l, _, store := newLoader(map[string]string{"https://sub/live.json": liveJSON})
	state, err := l.LoadLive(context.Background(), "https://sub/live.json", config.LiveOptions{})
	if err != nil {
		t.Fatalf("LoadLive: %v", err)
	}
	if state.Text {
		t.Fatal("JSON config should not be marked as text")
	}
	if len(state.Lives) != 2 {
		t.Fatalf("lives = %d, want 2 after dedup", len(state.Lives))
	}
	if state.Lives[0].Jar != "https://host/spider.jar" {
		t.Fatalf("jar not inherited: %q", state.Lives[0].Jar)
	}
	if state.Home.Name != "源一" {
		t.Fatalf("home = %q", state.Home.Name)
	}
	if len(state.Rules) != 1 || len(state.Ads) != 1 {
		t.Fatalf("rules/ads = %v/%v", state.Rules, state.Ads)
	}
	if store.Find("https://sub/live.json", config.KindLive) == nil {
		t.Fatal("subscription not saved")
	}
}

func TestLoadLiveText(t *testing.T) {
	body := `央视频道,#genre#
CCTV1,http://a/1
CCTV2,http://a/2
`
	l, _, store := newLoader(map[string]string{"https://host/live.txt": body})
	state, err := l.LoadLive(context.Background(), "https://host/live.txt", config.LiveOptions{})
	if err != nil {
		t.Fatalf("LoadLive: %v", err)
	}
	if !state.Text {
		t.Fatal("playlist should be marked as text")
	}
	if len(state.Lives) != 1 {
		t.Fatalf("lives = %d", len(state.Lives))
	}
	src := state.Home
	if src.Name != "/live.txt" {
		t.Fatalf("name = %q (UriUtil.getName returns the path)", src.Name)
	}
	if len(src.Groups) != 1 || len(src.Groups[0].Channels) != 2 {
		t.Fatalf("groups = %+v", src.Groups)
	}
	if got := store.Find("https://host/live.txt", config.KindLive); got == nil || got.Name != "/live.txt" {
		t.Fatalf("saved = %+v", got)
	}
}

func TestLoadLiveTextM3U(t *testing.T) {
	body := `#EXTM3U
#EXTINF:-1 group-title="G",C1
http://a/1
`
	l, _, _ := newLoader(map[string]string{"https://host/list.m3u": body})
	state, err := l.LoadLive(context.Background(), "https://host/list.m3u", config.LiveOptions{})
	if err != nil {
		t.Fatalf("LoadLive: %v", err)
	}
	if len(state.Home.Groups) != 1 || state.Home.Groups[0].Name != "G" {
		t.Fatalf("groups = %+v", state.Home.Groups)
	}
}

func TestLoadLiveCustomParser(t *testing.T) {
	called := false
	opts := config.LiveOptions{ParsePlaylist: func(src *model.Live, body string) error {
		called = true
		src.Groups = []*model.Group{model.NewGroup("注入", false)}
		return nil
	}}
	l, _, _ := newLoader(map[string]string{"https://host/x.txt": "anything"})
	state, err := l.LoadLive(context.Background(), "https://host/x.txt", opts)
	if err != nil {
		t.Fatalf("LoadLive: %v", err)
	}
	if !called {
		t.Fatal("custom parser not used")
	}
	if len(state.Home.Groups) != 1 {
		t.Fatalf("groups = %+v", state.Home.Groups)
	}
}

func TestLoadLiveDepot(t *testing.T) {
	bodies := map[string]string{
		"https://relay/live.json": `{"urls":[{"url":"https://real/live.json"}]}`,
		"https://real/live.json":  liveJSON,
	}
	l, _, store := newLoader(bodies)
	if err := store.Save(&config.Config{Type: int(config.KindLive), URL: "https://relay/live.json"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	state, err := l.LoadLive(context.Background(), "https://relay/live.json", config.LiveOptions{})
	if err != nil {
		t.Fatalf("LoadLive: %v", err)
	}
	if len(state.Lives) != 2 {
		t.Fatalf("lives = %d", len(state.Lives))
	}
	if store.Find("https://relay/live.json", config.KindLive) != nil {
		t.Fatal("relay should be dropped")
	}
}

func TestLoadLiveMessage(t *testing.T) {
	l, _, _ := newLoader(map[string]string{"https://host/m.json": `{"msg":"停止维护"}`})
	_, err := l.LoadLive(context.Background(), "https://host/m.json", config.LiveOptions{})
	if err == nil || err.Error() != "停止维护" {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadLiveEmpty(t *testing.T) {
	l, _, _ := newLoader(map[string]string{"https://host/e.json": ""})
	if _, err := l.LoadLive(context.Background(), "https://host/e.json", config.LiveOptions{}); err == nil {
		t.Fatal("empty body should fail")
	}
}

func TestLoadLiveHomeSelection(t *testing.T) {
	l, _, store := newLoader(map[string]string{"https://sub/live.json": liveJSON})
	if err := store.Save(&config.Config{
		Type: int(config.KindLive),
		URL:  "https://sub/live.json",
		Home: "源二",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	state, err := l.LoadLive(context.Background(), "https://sub/live.json", config.LiveOptions{})
	if err != nil {
		t.Fatalf("LoadLive: %v", err)
	}
	if state.Home.Name != "源二" {
		t.Fatalf("home = %q", state.Home.Name)
	}
	state.SelectHome(state.Lives[0])
	if state.Config.Home != "源一" {
		t.Fatalf("selection not recorded: %q", state.Config.Home)
	}
}

func TestLiveInjectLives(t *testing.T) {
	state := &config.LiveState{}
	if err := state.InjectLives(`[{"name":"缓存源","url":"https://host/c.m3u"}]`); err != nil {
		t.Fatalf("InjectLives: %v", err)
	}
	if len(state.Lives) != 1 || state.Home.Name != "缓存源" {
		t.Fatalf("state = %+v", state)
	}
	body, err := state.ToJSON()
	if err != nil {
		t.Fatalf("ToJSON: %v", err)
	}
	if body == "" {
		t.Fatal("empty JSON")
	}
}

func TestMediaName(t *testing.T) {
	cases := map[string]string{
		"https://host/a/b/live.txt": "/a/b/live.txt",
		"https://host/":             "host",
		"https://host":              "host",
	}
	for in, want := range cases {
		l, _, _ := newLoader(map[string]string{in: "组,#genre#\nA,http://a/1\n"})
		state, err := l.LoadLive(context.Background(), in, config.LiveOptions{})
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if state.Home.Name != want {
			t.Errorf("%s: name = %q, want %q", in, state.Home.Name, want)
		}
	}
}
