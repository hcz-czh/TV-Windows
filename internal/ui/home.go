package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"tv-windows/internal/model"
)

// browseState is the state of the browsing pages: the home page, a site's
// categories, and the grids they show.
type browseState struct {
	// home is the loaded home page of the home site.
	home *load
	// homeKey is the site the home page belongs to.
	homeKey string
	// grid is the item grid of whatever list is shown.
	grid ui.GridState
	// chosen is the item chosen in the grid.
	chosen int
	// site is the state of the page of one source.
	site siteState
}

// siteState is one source's page.
type siteState struct {
	// key names the site the state belongs to; a different key resets it.
	key string
	// home is the source's home page.
	home *load
	// classes are the categories the source lists.
	classes []*model.Class
	// tid is the chosen category.
	tid string
	// current is the category page shown.
	current *load
	// page is the page number of the category list.
	page int
	// filter is the user's filter selection, by filter name.
	filter map[string]string
	// pageCount is how many pages the category has, 0 when unknown.
	pageCount int
}

// home draws the home page: the first source's picks, or a hint to load one.
func (r *Root) home(c *ui.Context, route *ui.Route) {
	sub := r.app.Sources()
	if sub == nil {
		r.welcome(c)
		return
	}
	if r.app.Loading() {
		busy(c, "正在加载订阅…")
		return
	}
	theme := c.Theme()

	// The home page shows the site the subscription designates, and falls
	// back to the first JS source when that one needs a runtime this port
	// does not have.
	target := r.homeSite()
	if target == nil {
		notice(c, "这个订阅没有可用的站点", theme.TextMuted)
		return
	}

	state := &r.pages.browse
	if state.homeKey != target.Key {
		state.homeKey = target.Key
		state.home = nil
		state.chosen = -1
	}
	if state.home == nil {
		r.startHome(target, state)
	}

	ui.Column(c).Fill().Padding(20).Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, r.siteTitle(target)).FontSize(18).Bold()
			ui.Badge(c, fmt.Sprintf("%d 个站点", len(sub.Sites)))
			ui.Spacer(c)
			if ui.Button(c, "刷新").Clicked() {
				state.home = nil
			}
		})

		loaded := state.home
		switch {
		case loaded == nil:
			busy(c, "正在加载首页…")
		case loaded.err != nil:
			r.failed(c, loaded.err)
		case loaded.result == nil || loaded.result.IsEmpty():
			emptyList(c)
		default:
			r.homeBody(c, target, loaded.result)
		}
	})
}

// welcome draws the page a fresh app starts on.
func (r *Root) welcome(c *ui.Context) {
	theme := c.Theme()
	ui.Column(c).Fill().Center().Gap(14).Children(func() {
		ui.Text(c, "TV").FontSize(40).Bold()
		// The app ships with no sources at all: every site it shows comes
		// from a subscription the user pasted, so the first screen says so.
		ui.Text(c, "一个空壳，源由你导入").FontSize(14).TextColor(theme.TextMuted)
		ui.Text(c, "支持 TVBox、唐门等 TVBox 协议格式的 JSON 订阅").
			FontSize(12).TextColor(theme.TextMuted).MaxLines(2).TextAlign(ui.Center)
		ui.PrimaryButton(c, "填入订阅地址").OnClick(func() { r.router.Push("/settings") })
		if r.app.LoadError() != nil {
			ui.Text(c, r.app.LoadError().Error()).FontSize(12).TextColor(theme.Danger)
		}
	})
}

// homeSite returns the site the home page shows.
func (r *Root) homeSite() *model.Site {
	sub := r.app.Sources()
	if sub == nil {
		return nil
	}
	if sub.Home != nil {
		if sub.Home.Type != 3 || r.runtimeAvailable(sub.Home) {
			return sub.Home
		}
	}
	for _, s := range sub.Sites {
		if s != nil && r.runtimeAvailable(s) {
			return s
		}
	}
	return nil
}

// startHome fetches a site's home page.
func (r *Root) startHome(s *model.Site, state *browseState) {
	if r.app.Site == nil {
		return
	}
	api := r.app.Site
	state.home = r.fetch("home:"+s.Key, func(ctx context.Context) (*model.Result, error) {
		return api.Home(ctx, s)
	}, func(result *model.Result, err error) {
		if err != nil {
			r.errorf("首页：%v", err)
		}
	})
}

// homeBody draws the categories and the picks of a home page.
func (r *Root) homeBody(c *ui.Context, s *model.Site, result *model.Result) {
	theme := c.Theme()
	if len(result.Types) > 0 {
		ui.Text(c, "分类").FontSize(14).Bold()
		ui.Row(c).Gap(6).Children(func() {
			for _, class := range result.Types {
				if class == nil {
					continue
				}
				class := class
				ui.Button(c, honestName(class.TypeName, "未命名")).OnClick(func() {
					r.router.Push("/site/" + s.Key + "/" + class.TypeID)
				})
			}
		})
	}
	if len(result.List) > 0 {
		ui.Text(c, "推荐").FontSize(14).Bold()
		r.vodGrid(c, s, result.List, &r.pages.browse.grid, &r.pages.browse.chosen)
	} else if len(result.Types) == 0 {
		if result.Msg != "" {
			notice(c, result.Msg, theme.TextMuted)
			return
		}
		emptyList(c)
	}
}

// vodGrid draws a grid of posters whose clicks open the detail page.
func (r *Root) vodGrid(c *ui.Context, s *model.Site, vods []*model.Vod, grid *ui.GridState, chosen *int) {
	grid.Selected = chosen
	grid.Key = func(i int) any {
		if i < 0 || i >= len(vods) || vods[i] == nil {
			return i
		}
		return vods[i].GetID()
	}
	grid.Label = func(i int) string {
		if i < 0 || i >= len(vods) || vods[i] == nil {
			return ""
		}
		return vods[i].GetName()
	}
	ui.GridView(c, grid, len(vods), 150, 260, func(i int) {
		if i < 0 || i >= len(vods) || vods[i] == nil {
			return
		}
		r.vodCard(c, s, vods[i])
	}).FillWidth()

	if *chosen >= 0 && *chosen < len(vods) && vods[*chosen] != nil {
		vod := vods[*chosen]
		*chosen = -1
		r.openDetail(s, vod)
	}
}

// vodCard draws one poster with its title and note.
func (r *Root) vodCard(c *ui.Context, s *model.Site, vod *model.Vod) {
	theme := c.Theme()
	name := vod.GetName()
	ui.Column(c).Gap(6).Children(func() {
		r.poster(c, vod.Pic, name, 0, 170).FillWidth()
		ui.Text(c, name).FontSize(13).MaxLines(1).Bold().Ellipsis(name)
		if note := strings.TrimSpace(vod.Note); note != "" {
			ui.Text(c, shorten(note, 20)).FontSize(11).
				TextColor(theme.TextMuted).MaxLines(1).Ellipsis(note)
		}
	})
}

// openDetail pushes the detail page for a vod.
func (r *Root) openDetail(s *model.Site, vod *model.Vod) {
	if s == nil || vod == nil {
		return
	}
	id := vod.GetID()
	if id == "" {
		r.errorf("这个条目没有 id，无法打开")
		return
	}
	// The details of a click are small and kept for the detail page, so a
	// source that returns them in the list needs no second request.
	r.pages.detail.seed(s, vod)
	r.router.Push("/detail/" + s.Key + "/" + escapePath(id))
}

// escapePath makes an id safe to put in a route.
//
// A source's id is usually a plain number, but some carry a slash or a
// space; the router splits on slashes, so those are percent-encoded.
func escapePath(id string) string {
	var out strings.Builder
	for _, ch := range []byte(id) {
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9',
			ch == '-', ch == '_', ch == '.', ch == '~', ch == '@', ch == ':':
			out.WriteByte(ch)
		default:
			out.WriteString("%")
			const hex = "0123456789ABCDEF"
			out.WriteByte(hex[ch>>4])
			out.WriteByte(hex[ch&0x0f])
		}
	}
	return out.String()
}

// itoa is strconv.Itoa for the pages, kept short.
func itoa(n int) string { return fmt.Sprintf("%d", n) }
