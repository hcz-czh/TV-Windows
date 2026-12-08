// Command tv-windows is the desktop player for TVBox/唐门 subscriptions.
//
// It wires the protocol packages together, starts the local proxy server,
// and opens the MyGo window the pages live in.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"tv-windows/internal/app"
	"tv-windows/internal/jsruntime"
	"tv-windows/internal/model"
	"tv-windows/internal/net"
	"tv-windows/internal/rules"
	"tv-windows/internal/server"
	"tv-windows/internal/site"
	"tv-windows/internal/spider"
	appui "tv-windows/internal/ui"
)

func main() {
	source := flag.String("u", "", "subscription URL or config file to load at start")
	dataDir := flag.String("data", "", "data directory (default: %USERPROFILE%/.tv-windows)")
	flag.Parse()

	dir := *dataDir
	if dir == "" {
		dir = defaultDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatalf("tv-windows: data directory %s: %v", dir, err)
	}

	state := app.New(dir)
	state.HTTP = net.New()
	state.Bundler = &jsruntime.Bundler{
		CacheDir: filepath.Join(dir, "bundles"),
		WorkDir:  filepath.Join(dir, "work"),
		Fetch:    fetchURL(state.HTTP),
	}

	// The local server is where sources proxy through; it must be up before
	// the first site is created, because proxyBase is baked into the runtime.
	started, err := server.Start(server.Config{
		Sources:   server.NewSourceTable(),
		Root:      dir,
		LocalOnly: true,
		Cache:     server.NewMemoryCache(),
		Logf:      logf(os.Getenv("TV_WINDOWS_VERBOSE") != ""),
	})
	if err != nil {
		log.Fatalf("tv-windows: start server: %v", err)
	}
	state.Server = started
	defer state.Server.Close()

	state.Factory = &jsruntime.Factory{
		Bundler: state.Bundler,
		NewHost: func(s *model.Site) *jsruntime.Host {
			return &jsruntime.Host{
				HTTP:      state.HTTP,
				SiteKey:   s.Key,
				ProxyBase: state.Server.ProxyURL(),
				Rules:     rules.New(nil),
				Log:       logf(os.Getenv("TV_WINDOWS_VERBOSE") != ""),
			}
		},
		Log: logf(os.Getenv("TV_WINDOWS_VERBOSE") != ""),
	}
	state.Spiders = spider.NewLoader(state.Factory)
	state.Site = &site.API{
		HTTP:    state.HTTP,
		Spiders: state.Spiders,
		Rules:   rules.New(nil),
	}

	// A URL on the command line wins over the remembered one.
	wanted := *source

	mygo.App.WhenReady(func() {
		root := appui.NewRoot(state)
		state.Window = mygo.NewWindow(mygo.WindowOptions{
			Title:       "TV",
			Width:       1280,
			Height:      800,
			MinWidth:    900,
			MinHeight:   600,
			StateKey:    "main",
			Content:     appui.WindowContent(root),
			BackgroundColor: "#18181b",
		})
		state.Window.OnClosed(func() { state.Close() })
		if png, err := appui.IconPNG(); err == nil {
			// The mark goes in the title bar and the taskbar button.
			// Losing it costs the icon, not the app, so an error here
			// is not worth stopping for.
			_ = state.Window.SetIcon(png)
		}
		appui.Restore(root, wanted)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// fetchURL adapts the HTTP client to the bundler's loader.
func fetchURL(client *net.Client) func(specifier string) (string, error) {
	return func(specifier string) (string, error) {
		response, err := client.Get(context.Background(), specifier, nil)
		if err != nil {
			return "", err
		}
		return response.Text(), nil
	}
}

// logf returns a logger that only prints when verbose is set.
func logf(verbose bool) func(format string, args ...any) {
	if !verbose {
		return nil
	}
	return log.Printf
}

// defaultDir is where the app keeps its config, bundles and cache.
func defaultDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".tv-windows")
	}
	return ".tv-windows"
}
