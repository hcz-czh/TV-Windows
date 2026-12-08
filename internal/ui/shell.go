package ui

import (
	"fmt"
	"strings"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo/ui"

	"tv-windows/internal/model"
	"tv-windows/internal/spider"
)

// statusHeight is the room the status bar takes.
const statusHeight float32 = 34

// sidebarWidth is the room the sidebar takes.
const sidebarWidth float32 = 220

// shell draws the frame every page lives in: a sidebar of sources, the page
// itself, and a status bar under it.
//
// The outer column is given the window's own size: left to size itself, its
// children report their content as the window's minimum, and a sidebar of 97
// sources plus a wall of posters made the window two and a half screens tall.
// Everything between it and a page also says MinHeight(0) and Clip, so a tall
// page is cut to the window rather than growing it.
func (r *Root) shell(c *ui.Context) {
	w, h := c.Size()
	ui.Column(c).Width(w).Height(h).Clip().
		Background(c.Theme().Background).Children(func() {
		ui.Row(c).FillWidth().Grow(1).MinHeight(0).Clip().Children(func() {
			ui.Box(c).Width(sidebarWidth).FillHeight().MinWidth(0).MinHeight(0).
				Clip().Children(func() {
				r.sidebar(c)
			})
			ui.Column(c).Grow(1).FillHeight().MinWidth(0).MinHeight(0).
				Clip().Children(func() {
				r.page(c)
			})
		})
		r.statusBar(c)
	})
}

// sidebar lists the subscription's sites and the pages that are not a site.
//
// The sidebar takes a *string of the chosen id and writes the click into it;
// the ids are the router's paths, so a choice pushes its page and the page
// shown is chosen back.
func (r *Root) sidebar(c *ui.Context) {
	sub := r.app.Sources()
	page := r.router.Path()

	ui.Sidebar(c, &page, func() {
		// The mark and the app's name head the sidebar, above the pages.
		// SidebarItem is a tree item, so the header is a plain row inside
		// the sidebar's own scroll rather than a section of its own.
		ui.Row(c).Padding(6, 8).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Image(c, logo).Width(22).Height(22)
			ui.Text(c, "TV").FontSize(15).Bold()
		})
		ui.SidebarSection(c, "浏览", nil, func() {
			ui.SidebarItem(c, "/home", nil, "首页")
			ui.SidebarItem(c, "/search", nil, "搜索")
			ui.SidebarItem(c, "/live", nil, "直播")
			ui.SidebarItem(c, "/settings", nil, "设置")
		})
		if sub == nil {
			return
		}
		if len(sub.Sites) > 0 {
			ui.SidebarSection(c, fmt.Sprintf("站点 %d", len(sub.Sites)), &r.sitesOpen, func() {
				for _, site := range sub.Sites {
					if site == nil {
						continue
					}
					item := ui.SidebarItem(c, "/site/"+site.Key, nil, cleanName(site.Name))
					if !r.runtimeAvailable(site) {
						item.Disabled(true).Tooltip(r.runtimeHint(site))
					}
				}
			})
		}
		if len(sub.Lives) > 0 {
			ui.SidebarSection(c, fmt.Sprintf("直播源 %d", len(sub.Lives)), &r.livesOpen, func() {
				for i, live := range sub.Lives {
					if live == nil {
						continue
					}
					ui.SidebarItem(c, fmt.Sprintf("/live/%d", i), nil, cleanName(live.Name))
				}
			})
		}
	}).Fill().MinWidth(0).MinHeight(0).Changed()

	if page != r.router.Path() {
		r.router.Push(page)
	}
}

// runtimeAvailable reports whether the app can run a site at all.
//
// A DEX or DRPY-NODE source needs the Android runtime this port does not
// have, so its page would only report the same refusal. The sidebar greys
// the entry rather than hiding it: a disabled source is more honest than a
// shorter list that looks complete.
func (r *Root) runtimeAvailable(site *model.Site) bool {
	if site == nil {
		return false
	}
	if site.Type != 3 {
		return true
	}
	return r.app.Factory != nil && r.app.Factory.Supports(site)
}

// runtimeHint explains why a site is unavailable.
func (r *Root) runtimeHint(site *model.Site) string {
	if site == nil {
		return ""
	}
	if site.Type != 3 {
		return ""
	}
	switch spider.Detect(site.API) {
	case spider.RuntimeDex:
		return "该源需要 Android 运行时（DEX），本程序无法执行"
	case spider.RuntimeNode:
		return "该源需要 Node 运行时，本程序无法执行"
	case spider.RuntimePython:
		return "该源需要 Python 运行时，本程序无法执行"
	default:
		if r.app.Factory == nil || !r.app.Factory.Supports(site) {
			return "该源的 JavaScript 无法在本程序里运行"
		}
	}
	return ""
}

// page draws the router's current page.
func (r *Root) page(c *ui.Context) {
	r.router.View(c, func(route *ui.Route) {
		switch {
		case route.Match("/home"):
			route.Title("首页")
			r.home(c, route)
		case route.Match("/search"):
			route.Title("搜索")
			r.search(c, route)
		case route.Match("/live"):
			route.Title("直播")
			r.live(c, route)
		case route.Match("/live/{index}"):
			route.Title("直播")
			r.channels(c, route)
		case route.Match("/site/{key}"):
			r.sitePage(c, route)
		case route.Match("/site/{key}/{tid}"):
			r.categoryPage(c, route)
		case route.Match("/detail/{key}/{id}"):
			route.Title("详情")
			r.detail(c, route)
		case route.Match("/play"):
			route.Title("播放")
			r.play(c, route)
		case route.Match("/settings"):
			route.Title("设置")
			r.settings(c, route)
		default:
			ui.Text(c, "页面不存在").Padding(24).TextColor(c.Theme().TextMuted)
		}
	})
}

// statusBar shows the app's state: the subscription, a message, or an error.
func (r *Root) statusBar(c *ui.Context) {
	theme := c.Theme()
	// The page is recorded as it changes, so the next start opens where this
	// one was left; it is cheap because the config is small.
	r.rememberPageIfChanged()
	ui.Row(c).FillWidth().Height(statusHeight).Shrink(0).AlignItems(ui.Center).
		Padding(0, 14).Gap(12).Background(theme.Surface).Children(func() {
			switch {
			case r.app.Loading():
				ui.Spinner(c)
				ui.Text(c, "正在加载订阅…").FontSize(12).TextColor(theme.TextMuted)
			case r.app.LoadError() != nil:
				ui.Text(c, shorten(r.app.LoadError().Error(), 120)).
					FontSize(12).TextColor(theme.Danger)
			case r.toast != "" && time.Since(r.toastAt) < 6*time.Second:
				color := theme.TextMuted
				if r.toastKind == toastError {
					color = theme.Danger
				}
				ui.Text(c, shorten(r.toast, 120)).FontSize(12).TextColor(color)
			default:
				if sub := r.app.Sources(); sub != nil {
					ui.Text(c, fmt.Sprintf("%d 个站点 · %s · %s",
						len(sub.Sites), shorten(r.app.CurrentSource(), 60),
						sub.Loaded.Format("15:04"))).
						FontSize(12).TextColor(theme.TextMuted)
				} else {
					ui.Text(c, "在设置里填入订阅地址").FontSize(12).TextColor(theme.TextMuted)
				}
			}
			ui.Spacer(c)
			if r.app.Player != nil {
				snapshot := r.app.Player.Snapshot()
				if snapshot.State != mpv.StateIdle {
					label := strings.TrimSpace(snapshot.MediaTitle)
					if label == "" {
						label = r.app.Player.Opened().Title
					}
					ui.Text(c, shorten(label, 40)).FontSize(12).TextColor(theme.TextMuted)
				}
			}
		})
}
