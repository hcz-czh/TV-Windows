// Command probe exercises the protocol layer from a terminal.
//
// It is the P0 verification tool: it loads a subscription, walks one source's
// five flows, parses a live playlist, and prints what the app will see. Use it
// to check a source against the Android client without starting the UI.
//
//	go run ./cmd/probe -config https://example.com/tv.json -sites
//	go run ./cmd/probe -config https://example.com/tv.json -site a -op home
//	go run ./cmd/probe -config https://example.com/tv.json -search 示例
//	go run ./cmd/probe -live https://example.com/live.txt
//	go run ./cmd/probe -file ./vod.json -site a -op detail -id 100
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"tv-windows/internal/config"
	"tv-windows/internal/live"
	"tv-windows/internal/model"
	"tv-windows/internal/net"
	"tv-windows/internal/rules"
	"tv-windows/internal/site"
	"tv-windows/internal/spider"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "probe:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		configURL  = flag.String("config", "", "vod subscription url")
		file       = flag.String("file", "", "read the subscription body from a local file or url")
		liveSource = flag.String("live", "", "live playlist url or local file")
		siteKey    = flag.String("site", "", "site key to probe")
		op         = flag.String("op", "home", "home, category, detail, player, search")
		id         = flag.String("id", "", "video id for detail, or flag|url for player")
		keyword    = flag.String("wd", "", "search keyword")
		page       = flag.String("pg", "1", "page number")
		tid        = flag.String("tid", "", "category id (default: first category)")
		listSites  = flag.Bool("sites", false, "list the subscription's sites")
		allSearch  = flag.Bool("search", false, "search every searchable site")
		timeout    = flag.Duration("timeout", 30*time.Second, "total deadline")
		raw        = flag.Bool("raw", false, "print the decoded JSON instead of a summary")
	)
	flag.Parse()

	if *configURL == "" && *file == "" && *liveSource == "" {
		flag.Usage()
		return fmt.Errorf("nothing to do: pass -config, -file or -live")
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	http := net.New()
	if *liveSource != "" {
		return probeLive(ctx, http, *liveSource)
	}

	loader := config.NewLoader(func(ctx context.Context, rawURL string) (string, error) {
		if path, ok := localPath(rawURL); ok {
			data, err := os.ReadFile(path)
			return string(data), err
		}
		response, err := http.Get(ctx, rawURL, nil)
		if err != nil {
			return "", err
		}
		return response.Text(), nil
	}, nil)

	source := *configURL
	if source == "" {
		source = *file
	}
	state, err := loader.LoadVod(ctx, source, config.VodOptions{})
	if err != nil {
		return err
	}

	if *listSites || (*siteKey == "" && !*allSearch) {
		printSites(state)
		if *siteKey == "" && !*allSearch {
			return nil
		}
	}

	api := &site.API{
		HTTP:  http,
		Rules: rules.New(state.Rules),
		Flags: state.Flags,
	}

	if *allSearch {
		return searchAll(ctx, api, state, *keyword)
	}

	s := findSite(state, *siteKey)
	if s == nil {
		return fmt.Errorf("unknown site %q", *siteKey)
	}
	fmt.Printf("site %s (%s) type %d api %s\n", s.Name, s.Key, s.Type, s.API)

	switch strings.ToLower(*op) {
	case "home":
		result, err := api.Home(ctx, s)
		if err != nil {
			return err
		}
		printResult(result, *raw)
	case "category":
		if *tid == "" {
			home, err := api.Home(ctx, s)
			if err != nil {
				return err
			}
			if len(home.Types) > 0 {
				*tid = home.Types[0].TypeID
			}
		}
		if *tid == "" {
			return fmt.Errorf("no category to probe")
		}
		result, err := api.Category(ctx, s, site.CategoryRequest{TID: *tid, Page: *page})
		if err != nil {
			return err
		}
		printResult(result, *raw)
	case "detail":
		if *id == "" {
			return fmt.Errorf("detail needs -id")
		}
		result, err := api.Detail(ctx, s, site.DetailRequest{ID: *id})
		if err != nil {
			return err
		}
		printResult(result, *raw)
	case "player":
		if *id == "" {
			return fmt.Errorf("player needs -id as flag|url-or-id")
		}
		flagName, address, ok := strings.Cut(*id, "|")
		if !ok {
			return fmt.Errorf("player id must be flag|url")
		}
		result, err := api.Player(ctx, s, site.PlayerRequest{Flag: flagName, ID: address, QualityPosition: -1})
		if err != nil {
			return err
		}
		printResult(result, *raw)
	case "search":
		result, err := api.Search(ctx, s, *keyword, false, *page)
		if err != nil {
			return err
		}
		printResult(result, *raw)
	default:
		return fmt.Errorf("unknown -op %q", *op)
	}
	return nil
}

func probeLive(ctx context.Context, http *net.Client, source string) error {
	body, err := readText(ctx, http, source)
	if err != nil {
		return err
	}
	src := &model.Live{Name: "probe", URL: source}
	live.Parse(src, body)
	fmt.Printf("live %s: %d group(s)\n", src.Name, len(src.Groups))
	for _, group := range src.Groups {
		fmt.Printf("  [%s] %d channel(s)\n", group.Name, len(group.Channels))
		for i, ch := range group.Channels {
			if i >= 5 && len(group.Channels) > 8 {
				fmt.Printf("    … %d more\n", len(group.Channels)-5)
				break
			}
			fmt.Printf("    %s %s -> %s\n", ch.Number, ch.GetShow(), ch.Current())
		}
	}
	return nil
}

func searchAll(ctx context.Context, api *site.API, state *config.VodState, keyword string) error {
	if keyword == "" {
		return fmt.Errorf("-search needs -wd")
	}
	for _, s := range state.Sites {
		if s.IsHide() || s.IsEmpty() || !s.IsSearchable() {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		result, err := api.Search(ctx, s, keyword, false, "1")
		cancel()
		if err != nil {
			fmt.Printf("%-16s error: %v\n", s.Name, err)
			continue
		}
		fmt.Printf("%-16s %d hit(s)\n", s.Name, len(result.List))
		for i, vod := range result.List {
			if i >= 3 {
				break
			}
			fmt.Printf("    %s  %s  %s\n", vod.ID, vod.GetName(), vod.Note)
		}
	}
	return nil
}

func printSites(state *config.VodState) {
	fmt.Printf("subscription: %d site(s), %d parse(s), %d rule(s)\n",
		len(state.Sites), len(state.Parses), len(state.Rules))
	home := ""
	if state.Home != nil {
		home = state.Home.Key
	}
	for _, s := range state.Sites {
		mark := " "
		if s.Key == home {
			mark = "*"
		}
		fmt.Printf(" %s %-20s %-16s type %d\n", mark, s.Name, s.Key, s.Type)
	}
	if state.Parse != nil {
		fmt.Printf("parse: %s (type %d)\n", state.Parse.Name, state.Parse.Type)
	}
}

func printResult(result *model.Result, raw bool) {
	if raw {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			fmt.Println("marshal:", err)
			return
		}
		fmt.Println(string(data))
		return
	}
	if len(result.Types) > 0 {
		fmt.Printf("categories (%d):", len(result.Types))
		for i, class := range result.Types {
			if i >= 8 {
				fmt.Printf(" …")
				break
			}
			fmt.Printf(" %s=%s", class.TypeID, class.TypeName)
		}
		fmt.Println()
	}
	if len(result.Filters) > 0 {
		fmt.Printf("filters (%d categories)\n", len(result.Filters))
	}
	fmt.Printf("list (%d):\n", len(result.List))
	for i, vod := range result.List {
		if i >= 20 {
			fmt.Printf("  … %d more\n", len(result.List)-20)
			break
		}
		fmt.Printf("  %-8s %-24s %-10s %s\n", vod.ID, truncate(vod.GetName(), 24), vod.Note, vod.Pic)
		if len(vod.Flags) > 0 {
			for _, f := range vod.Flags {
				fmt.Printf("      [%s] %d episode(s)", f.Flag, len(f.Episodes))
				if len(f.Episodes) > 0 {
					fmt.Printf(" first=%s %s", f.Episodes[0].Name, f.Episodes[0].URL)
				}
				fmt.Println()
			}
		}
	}
	if result.URL.Len() > 0 {
		fmt.Printf("url: %s\n", result.URL.Current())
		for _, v := range result.URL.Values {
			fmt.Printf("  %s = %s\n", v.N, v.V)
		}
	}
	if result.Parse != nil {
		fmt.Printf("parse: %d\n", *result.Parse)
	}
	if result.Flag != "" || result.Key != "" {
		fmt.Printf("flag=%s key=%s\n", result.Flag, result.Key)
	}
	if result.Header != nil {
		fmt.Printf("header: %v\n", result.Header)
	}
	if result.Msg != "" {
		fmt.Printf("msg: %s\n", result.Msg)
	}
	if pc := result.PageCountInt(); pc > 0 {
		fmt.Printf("page %d of %d\n", result.PositionInt(), pc)
	}
}

func readText(ctx context.Context, http *net.Client, source string) (string, error) {
	if path, ok := localPath(source); ok {
		data, err := os.ReadFile(path)
		return string(data), err
	}
	response, err := http.Get(ctx, source, nil)
	if err != nil {
		return "", err
	}
	return response.Text(), nil
}

// localPath recognises a filesystem path or file:// url.
func localPath(source string) (string, bool) {
	source = strings.TrimPrefix(source, "file://")
	if i := strings.Index(source, "://"); i > 0 {
		return "", false
	}
	if strings.HasPrefix(source, "/") || (len(source) > 1 && source[1] == ':') {
		return source, true
	}
	return "", false
}

// findSite looks a site up by key.
func findSite(state *config.VodState, key string) *model.Site {
	for _, s := range state.Sites {
		if s.Key == key {
			return s
		}
	}
	return nil
}

func truncate(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit-1]) + "…"
}

var _ = spider.ErrUnsupported
