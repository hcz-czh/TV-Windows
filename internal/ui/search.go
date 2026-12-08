package ui

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"tv-windows/internal/app"
	"tv-windows/internal/model"
)

// searchState is the state of the search page.
type searchState struct {
	// keyword is what was typed.
	keyword string
	// siteKey is the source searched; "" searches every source at once.
	siteKey string
	// results holds one load per source, keyed by site key.
	results *syncMap[string, *load]
	// settled counts finished sources, and failed how many of them failed.
	settled int
	failed  int
	// running is how many sources are still searching.
	running int
	// list is the result list's scroll state.
	list ui.ListState
	// chosen is the row chosen in the list.
	chosen int
	// started is the keyword the current results belong to.
	started string
}

// search draws the search page: a field, the sources to search, and the
// results as they arrive.
func (r *Root) search(c *ui.Context, route *ui.Route) {
	sub := r.app.Sources()
	if sub == nil {
		r.welcome(c)
		return
	}
	state := &r.pages.search
	if state.results == nil {
		state.results = newSyncMap[string, *load]()
	}
	theme := c.Theme()

	ui.Column(c).Fill().Padding(20).Gap(12).Children(func() {
		ui.Text(c, "搜索").FontSize(20).Bold()
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			input := ui.TextInput(c, &state.keyword).
				Placeholder("片名、演员、导演…").Grow(1)
			// Enter in the field starts the search, as a search field does.
			if ui.PrimaryButton(c, "搜索").Clicked() || input.Submitted() {
				r.startSearch(sub, state, state.keyword)
			}
		})

		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "来源").FontSize(12).TextColor(theme.TextMuted)
			all := ui.Button(c, "全部")
			if state.siteKey == "" {
				all = ui.PrimaryButton(c, "全部")
			}
			if all.Clicked() {
				state.siteKey = ""
				r.startSearch(sub, state, state.keyword)
			}
			for _, s := range searchableSites(sub, r) {
				s := s
				button := ui.Button(c, shorten(honestName(s.Name, s.Key), 14))
				if s.Key == state.siteKey {
					button = ui.PrimaryButton(c, shorten(honestName(s.Name, s.Key), 14))
				}
				if button.Clicked() {
					state.siteKey = s.Key
					r.startSearch(sub, state, state.keyword)
				}
			}
		})

		if state.started == "" {
			notice(c, "输入片名后按回车，或点搜索。选择「全部」会同时搜索每个源。",
				theme.TextMuted)
			return
		}
		if state.running > 0 {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "正在搜索 "+itoa(state.running)+" 个源…").
					FontSize(12).TextColor(theme.TextMuted)
			})
		}

		rows := r.collectSearch(sub, state)
		if len(rows) == 0 {
			if state.running > 0 {
				return
			}
			if state.failed > 0 {
				notice(c, "没有找到结果（"+itoa(state.failed)+" 个源请求失败）", theme.TextMuted)
				return
			}
			emptyList(c)
			return
		}

		state.list.Key = func(row int) any {
			if row < 0 || row >= len(rows) {
				return row
			}
			return rows[row].siteKey + "\x00" + rows[row].vod.GetID()
		}
		state.list.Selected = &state.chosen
		state.list.Label = func(row int) string {
			if row < 0 || row >= len(rows) {
				return ""
			}
			return rows[row].vod.GetName()
		}
		ui.List(c, &state.list, len(rows), func(row int) {
			if row < 0 || row >= len(rows) {
				return
			}
			r.searchRow(c, rows[row])
		}).FillWidth().Grow(1).Submitted()

		if state.chosen >= 0 && state.chosen < len(rows) {
			hit := rows[state.chosen]
			state.chosen = -1
			if site := r.app.FindSite(hit.siteKey); site != nil {
				r.openDetail(site, hit.vod)
			}
		}
	})
}

// searchHit is one result and the source it came from.
type searchHit struct {
	siteKey string
	site    string
	vod     *model.Vod
}

// searchableSites returns the sites a search can use.
//
// A source without search, or one whose runtime this port does not have,
// would only fail, so it is left out.
func searchableSites(sub *app.Subscription, r *Root) []*model.Site {
	sites := make([]*model.Site, 0, len(sub.Sites))
	for _, s := range sub.Sites {
		if s == nil || s.Searchable == 0 {
			continue
		}
		if !r.runtimeAvailable(s) {
			continue
		}
		sites = append(sites, s)
	}
	return sites
}

// startSearch searches the chosen source, or every source.
func (r *Root) startSearch(sub *app.Subscription, state *searchState, keyword string) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		r.errorf("请输入要搜索的内容")
		return
	}
	if r.app.Site == nil {
		r.errorf("源请求未初始化")
		return
	}
	state.keyword = keyword
	state.started = keyword
	state.results = newSyncMap[string, *load]()
	state.settled = 0
	state.failed = 0
	state.running = 0
	state.chosen = -1
	state.list = ui.ListState{}

	targets := searchableSites(sub, r)
	if state.siteKey != "" {
		if only := r.app.FindSite(state.siteKey); only != nil {
			targets = []*model.Site{only}
		}
	}
	if len(targets) == 0 {
		r.errorf("这个订阅没有可搜索的源")
		return
	}

	api := r.app.Site
	for _, s := range targets {
		s := s
		key := s.Key
		state.running++
		pending := r.fetch("search:"+key+":"+keyword, func(ctx context.Context) (*model.Result, error) {
			return api.Search(ctx, s, keyword, false, "1")
		}, func(result *model.Result, err error) {
			state.running--
			state.settled++
			if err != nil {
				state.failed++
			}
		})
		state.results.Store(key, pending)
	}
	r.toastf("正在 "+itoa(len(targets))+" 个源里搜索「%s」", shorten(keyword, 20))
}

// collectSearch gathers the results that arrived, source by source.
func (r *Root) collectSearch(sub *app.Subscription, state *searchState) []searchHit {
	hits := make([]searchHit, 0, 64)
	seen := make(map[string]bool, 64)
	for _, s := range sub.Sites {
		if s == nil {
			continue
		}
		pending, ok := state.results.Load(s.Key)
		if !ok || pending.result == nil || pending.err != nil {
			continue
		}
		for _, vod := range pending.result.List {
			if vod == nil {
				continue
			}
			id := s.Key + "\x00" + vod.GetID()
			if seen[id] {
				continue
			}
			seen[id] = true
			hits = append(hits, searchHit{
				siteKey: s.Key,
				site:    honestName(s.Name, s.Key),
				vod:     vod,
			})
		}
	}
	return hits
}

// searchRow draws one result: its poster, title, source and note.
func (r *Root) searchRow(c *ui.Context, hit searchHit) {
	theme := c.Theme()
	name := hit.vod.GetName()
	ui.Row(c).FillWidth().Padding(6, 8).Gap(10).AlignItems(ui.Center).Children(func() {
		r.poster(c, hit.vod.Pic, name, 44, 60)
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, name).FontSize(13).Bold().MaxLines(1).Ellipsis(name)
			facts := []string{hit.site}
			if note := strings.TrimSpace(hit.vod.Note); note != "" {
				facts = append(facts, note)
			}
			if year := strings.TrimSpace(hit.vod.Year); year != "" {
				facts = append(facts, year)
			}
			ui.Text(c, joinNames(facts, " · ")).FontSize(11).TextColor(theme.TextMuted)
		})
	})
}

// searchFor opens the search page for one source.
func (r *Root) searchFor(s *model.Site) {
	if s != nil {
		r.pages.search = searchState{siteKey: s.Key}
	}
	r.router.Push("/search")
}
