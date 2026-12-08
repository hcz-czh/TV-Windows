// Command playprobe runs the whole play chain for one episode, outside the
// window: the subscription, the site's player request, the parser, and the
// engine.
//
// It exists because a page that fails to play says little: this reports each
// step, so a broken parser and a broken stream look different.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"tv-windows/internal/config"
	"tv-windows/internal/model"
	"tv-windows/internal/net"
	"tv-windows/internal/parse"
	"tv-windows/internal/player"
	"tv-windows/internal/rules"
	"tv-windows/internal/site"
)

func main() {
	source := flag.String("u", "", "subscription url or file")
	siteKey := flag.String("site", "", "site key")
	videoID := flag.String("id", "", "video id")
	flagIndex := flag.Int("line", 0, "line index")
	episode := flag.Int("ep", 0, "episode index")
	wait := flag.Duration("wait", 15*time.Second, "how long to watch")
	flag.Parse()
	ctx := context.Background()

	client := net.New()
	loader := config.NewLoader(func(ctx context.Context, rawURL string) (string, error) {
		if path, ok := localFile(*source); ok {
			body, err := os.ReadFile(path)
			return string(body), err
		}
		response, err := client.Get(ctx, rawURL, nil)
		if err != nil {
			return "", err
		}
		return string(response.Body), nil
	}, config.NewMemoryStore())

	sub, err := loader.LoadVod(ctx, *source, config.VodOptions{})
	if err != nil {
		fail("subscription: %v", err)
	}
	var target *model.Site
	for _, s := range sub.Sites {
		if s.Key == *siteKey {
			target = s
		}
	}
	if target == nil {
		fail("no site %q", *siteKey)
	}
	api := &site.API{HTTP: client, Rules: rules.New(sub.Rules)}

	detail, err := api.Detail(ctx, target, site.DetailRequest{ID: *videoID})
	if err != nil {
		fail("detail: %v", err)
	}
	vod := detail.FirstVod()
	if vod == nil || *flagIndex >= len(vod.Flags) {
		fail("detail: no vod or no such line")
	}
	line := vod.Flags[*flagIndex]
	if *episode >= len(line.Episodes) {
		fail("detail: no such episode")
	}
	fmt.Printf("detail: %s, line %q, %d episode(s)\n", vod.GetName(), line.GetFlag(), len(line.Episodes))

	result, err := api.Player(ctx, target, site.PlayerRequest{Flag: line.GetFlag(), ID: line.Episodes[*episode].URL})
	if err != nil {
		fail("player: %v", err)
	}
	page := result.URL.Current()
	if page == "" {
		page = result.PlayURL
	}
	fmt.Printf("player: %s (parse=%v)\n", page, ptr(result.Parse))

	if result.Parse != nil && *result.Parse == 1 {
		parsed, err := parse.New(client, sub.Parses).Resolve(ctx, page, result.Header)
		if err != nil {
			fail("parse: %v", err)
		}
		fmt.Printf("parse:  %s (from %q, headers %v)\n", parsed.URL, parsed.From, parsed.Header)
		page = parsed.URL
		result.Header = parsed.Header
	}

	engine, err := player.New(nil)
	if err != nil {
		fail("engine: %v", err)
	}
	defer engine.Close()
	video := player.Video{
		URL:       page,
		Headers:   result.Header,
		UserAgent: header(result.Header, "user-agent"),
		Referer:   header(result.Header, "referer"),
		Title:     vod.GetName(),
	}
	if err := engine.Open(video); err != nil {
		fail("open: %v", err)
	}
	deadline := time.Now().Add(*wait)
	for time.Now().Before(deadline) {
		s := engine.Snapshot()
		if s.Err != nil {
			fail("playback: %v", s.Err)
		}
		if engine.Playing() && s.Position > 2*time.Second {
			fmt.Printf("play:   playing, %.1fs of %v\n", s.Position.Seconds(), s.Duration.Round(time.Second))
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	fail("playback: no playback in %v", *wait)
}

func localFile(source string) (string, bool) {
	if source == "" {
		return "", false
	}
	if _, err := os.Stat(source); err == nil {
		abs, absErr := filepath.Abs(source)
		return abs, absErr == nil
	}
	return "", false
}

func header(h map[string]string, name string) string {
	for key, value := range h {
		if equalFold(key, name) {
			return value
		}
	}
	return ""
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func ptr(v *int) int {
	if v == nil {
		return -1
	}
	return *v
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "playprobe: "+format+"\n", args...)
	os.Exit(1)
}
