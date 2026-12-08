package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"tv-windows/internal/model"
	"tv-windows/internal/site"
)

// sitePage draws a source's entry page: its home picks, and its categories.
func (r *Root) sitePage(c *ui.Context, route *ui.Route) {
	s, err := r.siteOf(route)
	if err != nil {
		r.failedPage(c, err)
		return
	}
	state := r.siteStateFor(s)

	if !r.runtimeAvailable(s) {
		notice(c, s.Name+" 无法在本程序运行："+r.runtimeHint(s), c.Theme().Warning)
		return
	}
	if state.home == nil {
		r.startSiteHome(s, state)
	}

	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if ui.Button(c, "←").Clicked() {
				r.router.Back()
			}
			ui.Text(c, r.siteTitle(s)).FontSize(18).Bold()
			ui.Spacer(c)
			if ui.Button(c, "搜索").Clicked() {
				r.searchFor(s)
			}
			if ui.Button(c, "刷新").Clicked() {
				state.home = nil
			}
		})

		loaded := state.home
		switch {
		case loaded == nil:
			busy(c, "正在加载…")
		case loaded.err != nil:
			r.failed(c, loaded.err)
		case loaded.result != nil:
			r.siteBody(c, s, state, loaded.result)
			return
		}
		if loaded != nil && loaded.result == nil {
			emptyList(c)
		}
	})
}

// siteBody draws a source's categories and picks.
func (r *Root) siteBody(c *ui.Context, s *model.Site, state *siteState, result *model.Result) {
	if result.Msg != "" && len(result.Types) == 0 && len(result.List) == 0 {
		notice(c, result.Msg, c.Theme().TextMuted)
		return
	}
	state.classes = result.Types
	if len(result.Types) > 0 {
		ui.Text(c, "分类").FontSize(14).Bold()
		ui.Row(c).Gap(6).Wrap().Children(func() {
			for _, class := range result.Types {
				if class == nil {
					continue
				}
				class := class
				ui.Button(c, honestName(class.TypeName, class.TypeID)).OnClick(func() {
					r.openCategory(s, class)
				})
			}
		})
	}
	if len(result.List) > 0 {
		ui.Text(c, "推荐").FontSize(14).Bold()
		r.vodGrid(c, s, result.List, &r.pages.browse.grid, &r.pages.browse.chosen)
	} else if len(result.Types) == 0 {
		emptyList(c)
	}
}

// openCategory opens a category's first page.
func (r *Root) openCategory(s *model.Site, class *model.Class) {
	r.router.Push("/site/" + s.Key + "/" + escapePath(class.TypeID))
}

// startSiteHome fetches a source's home page.
func (r *Root) startSiteHome(s *model.Site, state *siteState) {
	if r.app.Site == nil {
		return
	}
	state.home = r.fetch("site:"+s.Key, func(ctx context.Context) (*model.Result, error) {
		return r.app.Site.Home(ctx, s)
	}, func(result *model.Result, err error) {
		if err != nil {
			r.errorf("%s 首页：%v", honestName(s.Name, s.Key), err)
		}
	})
}

// siteStateFor returns a source's page state, resetting it for another
// source.
func (r *Root) siteStateFor(s *model.Site) *siteState {
	state := &r.pages.browse.site
	if state.key != s.Key {
		state.key = s.Key
		state.home = nil
		state.classes = nil
		state.tid = ""
		state.page = 1
		state.filter = map[string]string{}
		state.pageCount = 0
	}
	return state
}

// categoryPage draws a category's list with its filters and paging.
func (r *Root) categoryPage(c *ui.Context, route *ui.Route) {
	s, err := r.siteOf(route)
	if err != nil {
		r.failedPage(c, err)
		return
	}
	tid := route.Param("tid")
	if tid == "" {
		r.failedPage(c, site.ErrNoSite)
		return
	}
	state := r.siteStateFor(s)

	// The category page needs the source's class list for its filters, so a
	// direct deep link loads the home page first. The home page is the only
	// place the list comes from, and siteBody fills it in; this page has no
	// siteBody of its own, so it takes the list here.
	if state.home == nil && len(state.classes) == 0 {
		r.startSiteHome(s, state)
	}
	if len(state.classes) == 0 {
		if state.home == nil {
			busy(c, "正在加载分类…")
			return
		}
		if state.home.err != nil {
			r.failed(c, state.home.err)
			return
		}
		if state.home.result == nil {
			busy(c, "正在加载分类…")
			return
		}
		state.classes = state.home.result.Types
		if len(state.classes) == 0 {
			if msg := strings.TrimSpace(state.home.result.Msg); msg != "" {
				notice(c, msg, c.Theme().TextMuted)
			} else {
				emptyList(c)
			}
			return
		}
	}

	class := findClass(state.classes, tid)
	if class == nil {
		notice(c, "这个站点没有这个分类：" + tid, c.Theme().Danger)
		return
	}
	if state.tid != tid {
		state.tid = tid
		state.page = 1
		state.filter = map[string]string{}
		state.current = nil
	}
	if state.current == nil {
		r.startCategory(s, state, class)
	}

	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		r.categoryHeader(c, s, state, class)
		r.categoryFilters(c, state, class)

		loaded := state.current
		switch {
		case loaded == nil:
			busy(c, "正在加载…")
		case loaded.err != nil:
			r.failed(c, loaded.err)
		case loaded.result == nil || len(loaded.result.List) == 0:
			if loaded.result != nil && loaded.result.Msg != "" {
				notice(c, loaded.result.Msg, c.Theme().TextMuted)
			} else {
				emptyList(c)
			}
		default:
			r.vodGrid(c, s, loaded.result.List, &r.pages.browse.grid, &r.pages.browse.chosen)
		}
		r.categoryFooter(c, s, state, class)
	})
}

// categoryHeader draws the title and the back button of a category.
func (r *Root) categoryHeader(c *ui.Context, s *model.Site, state *siteState, class *model.Class) {
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		if ui.Button(c, "←").Clicked() {
			r.router.Back()
		}
		ui.Text(c, r.siteTitle(s)).FontSize(13).TextColor(c.Theme().TextMuted)
		ui.Text(c, "/").FontSize(13).TextColor(c.Theme().TextMuted)
		ui.Text(c, honestName(class.TypeName, class.TypeID)).FontSize(18).Bold()
		ui.Spacer(c)
		if ui.Button(c, "搜索").Clicked() {
			r.searchFor(s)
		}
	})
}

// categoryFilters draws one row per filter group of the category.
func (r *Root) categoryFilters(c *ui.Context, state *siteState, class *model.Class) {
	if len(class.Filters) == 0 {
		return
	}
	if state.filter == nil {
		state.filter = map[string]string{}
	}
	ui.Column(c).Gap(6).Children(func() {
		for _, filter := range class.Filters {
			if filter == nil || len(filter.Value) == 0 {
				continue
			}
			filter := filter
			current := state.filter[filter.Key]
			if current == "" {
				current = filter.Init
			}
			ui.Row(c).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
				ui.Text(c, honestName(filter.Name, filter.Key)).FontSize(12).
					TextColor(c.Theme().TextMuted).Width(64)
				for _, value := range filter.Value {
					if value == nil {
						continue
					}
					value := value
					label := honestName(value.N, value.V)
					button := ui.Button(c, label)
					if value.V == current {
						button = ui.PrimaryButton(c, label)
					}
					if button.Clicked() && value.V != current {
						state.filter[filter.Key] = value.V
						state.page = 1
						state.current = nil
					}
				}
			})
		}
	})
}

// categoryFooter draws the paging controls.
func (r *Root) categoryFooter(c *ui.Context, s *model.Site, state *siteState, class *model.Class) {
	if state.current == nil || state.current.result == nil {
		return
	}
	if state.current.result.PageCount != nil {
		state.pageCount = int(*state.current.result.PageCount)
	}
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		back := ui.Button(c, "上一页").Disabled(state.page <= 1)
		if back.Clicked() {
			state.page--
			state.current = nil
		}
		ui.Text(c, fmt.Sprintf("第 %d 页", state.page)).FontSize(12).
			TextColor(c.Theme().TextMuted)
		next := ui.Button(c, "下一页").Disabled(state.pageCount > 0 && state.page >= state.pageCount)
		if next.Clicked() {
			state.page++
			state.current = nil
		}
		ui.Spacer(c)
		if ui.Button(c, "跳页").Clicked() {
			state.page++
			state.current = nil
		}
		_ = s
		_ = class
	})
}

// startCategory fetches one category page.
func (r *Root) startCategory(s *model.Site, state *siteState, class *model.Class) {
	if r.app.Site == nil {
		return
	}
	request := site.CategoryRequest{
		TID:    class.TypeID,
		Page:   fmt.Sprintf("%d", state.page),
		Filter: copyFilter(state.filter, class),
		Extend: copyFilter(state.filter, class),
	}
	key := fmt.Sprintf("category:%s:%s:%d:%v", s.Key, class.TypeID, state.page, state.filter)
	api := r.app.Site
	state.current = r.fetch(key, func(ctx context.Context) (*model.Result, error) {
		return api.Category(ctx, s, request)
	}, func(result *model.Result, err error) {
		if err != nil {
			r.errorf("分类：%v", err)
		}
	})
}

// copyFilter returns the filter selection with each group's default filled
// in, which is what the protocol sends.
func copyFilter(selection map[string]string, class *model.Class) map[string]string {
	out := map[string]string{}
	for _, filter := range class.Filters {
		if filter == nil {
			continue
		}
		value := selection[filter.Key]
		if value == "" {
			value = filter.Init
			if value == "" && len(filter.Value) > 0 && filter.Value[0] != nil {
				value = filter.Value[0].V
			}
		}
		if value != "" {
			out[filter.Key] = value
		}
	}
	return out
}

// findClass returns the class with the id, or nil.
func findClass(classes []*model.Class, tid string) *model.Class {
	for _, class := range classes {
		if class == nil {
			continue
		}
		if class.TypeID == tid {
			return class
		}
	}
	return nil
}

// failedPage draws the line for a route that cannot be resolved.
func (r *Root) failedPage(c *ui.Context, err error) {
	ui.Column(c).Fill().Padding(28).Gap(12).Children(func() {
		ui.Text(c, "打不开这个页面").FontSize(16).Bold()
		ui.Text(c, err.Error()).FontSize(12).TextColor(c.Theme().Danger)
		ui.Button(c, "返回").OnClick(func() { r.router.Back() })
	})
}

// trimName is the title of a vod, cleaned.
func trimName(vod *model.Vod) string {
	if vod == nil {
		return ""
	}
	return vod.GetName()
}

// joinNames lists names with a separator, skipping empties.
func joinNames(names []string, separator string) string {
	kept := make([]string, 0, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) != "" {
			kept = append(kept, strings.TrimSpace(name))
		}
	}
	return strings.Join(kept, separator)
}
