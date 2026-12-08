package ui

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"tv-windows/internal/model"
	"tv-windows/internal/site"
)

// detailState is the state of the detail page.
type detailState struct {
	// key identifies what the page shows: "site\x00id".
	key string
	// siteKey and vodID are the route's parameters.
	siteKey string
	vodID   string
	// carried is the vod the list handed over, shown while the detail loads.
	carried *model.Vod
	// loaded is the detail request.
	loaded *load
	// flag is the chosen line, by its position in the detail's flags.
	flag int
	// episode is the chosen episode of that line.
	episode int
	// list is the episode list's scroll state.
	list ui.ListState
}

// seed records a vod the list already carried, so the page shows its poster
// and title at once.
func (s *detailState) seed(site *model.Site, vod *model.Vod) {
	s.carried = vod
	s.siteKey = site.Key
	s.vodID = vod.GetID()
	s.key = site.Key + "\x00" + vod.GetID()
	s.loaded = nil
	s.flag = 0
	s.episode = 0
	s.list = ui.ListState{}
}

// detail draws one video: its poster, its info, its lines and episodes.
func (r *Root) detail(c *ui.Context, route *ui.Route) {
	s, err := r.siteOf(route)
	if err != nil {
		r.failedPage(c, err)
		return
	}
	id := route.Param("id")
	if id == "" {
		r.failedPage(c, site.ErrNoSite)
		return
	}
	state := &r.pages.detail
	key := s.Key + "\x00" + id
	if state.key != key {
		state.key = key
		state.siteKey = s.Key
		state.vodID = id
		state.carried = nil
		state.loaded = nil
		state.flag = 0
		state.episode = 0
		state.list = ui.ListState{}
	}
	if state.loaded == nil {
		r.startDetail(s, state, id)
	}

	ui.Column(c).Fill().Padding(20).Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if ui.Button(c, "←").Clicked() {
				r.router.Back()
			}
			ui.Text(c, r.siteTitle(s)).FontSize(13).TextColor(c.Theme().TextMuted)
			ui.Spacer(c)
		})

		loaded := state.loaded
		switch {
		case loaded == nil || (loaded.result == nil && loaded.err == nil):
			r.detailHeader(c, state.carried)
			busy(c, "正在加载详情…")
		case loaded.err != nil:
			r.detailHeader(c, state.carried)
			r.failed(c, loaded.err)
		default:
			vod := loaded.result.FirstVod()
			if vod == nil {
				r.detailHeader(c, state.carried)
				emptyList(c)
				return
			}
			if state.carried == nil {
				state.carried = vod
			}
			r.detailHeader(c, vod)
			r.detailBody(c, s, state, vod)
		}
	})
}

// startDetail fetches one video's detail.
func (r *Root) startDetail(s *model.Site, state *detailState, id string) {
	if r.app.Site == nil {
		return
	}
	api := r.app.Site
	state.loaded = r.fetch("detail:"+s.Key+":"+id, func(ctx context.Context) (*model.Result, error) {
		return api.Detail(ctx, s, site.DetailRequest{ID: id})
	}, func(result *model.Result, err error) {
		if err != nil {
			r.errorf("详情：%v", err)
		}
	})
}

// detailHeader draws the poster and the facts about a video.
func (r *Root) detailHeader(c *ui.Context, vod *model.Vod) {
	theme := c.Theme()
	if vod == nil {
		return
	}
	ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
		r.poster(c, vod.Pic, vod.GetName(), 140, 190)
		ui.Column(c).Grow(1).Gap(6).Children(func() {
			ui.Text(c, vod.GetName()).FontSize(22).Bold().MaxLines(2).Ellipsis(vod.GetName())

			facts := make([]string, 0, 4)
			for _, fact := range []string{vod.Year, vod.Area, vod.Type, vod.Note} {
				if text := strings.TrimSpace(fact); text != "" {
					facts = append(facts, text)
				}
			}
			if len(facts) > 0 {
				ui.Text(c, joinNames(facts, " · ")).FontSize(12).TextColor(theme.TextMuted)
			}
			if director := strings.TrimSpace(vod.Director); director != "" {
				ui.Text(c, "导演："+shorten(director, 60)).FontSize(12).
					TextColor(theme.TextMuted).MaxLines(1).Ellipsis(director)
			}
			if actor := strings.TrimSpace(vod.Actor); actor != "" {
				ui.Text(c, "演员："+shorten(actor, 80)).FontSize(12).
					TextColor(theme.TextMuted).MaxLines(2).Ellipsis(actor)
			}
			// The description arrives as HTML from most sources; shown as
			// it is, the tags read as text in the paragraph.
			if content := model.CleanText(vod.Des); content != "" {
				ui.Text(c, shorten(content, 400)).FontSize(12).
					TextColor(theme.TextMuted).MaxLines(6)
			}
		})
	})
}

// detailBody draws the lines and the episodes of a video.
func (r *Root) detailBody(c *ui.Context, s *model.Site, state *detailState, vod *model.Vod) {
	theme := c.Theme()
	if len(vod.Flags) == 0 {
		notice(c, "这个条目没有播放地址", theme.TextMuted)
		return
	}
	if state.flag >= len(vod.Flags) || state.flag < 0 {
		state.flag = 0
	}
	// A remembered line wins over the source's own order, as the Android
	// player does: an episode's line is where the user last found it.
	if remembered := r.app.PickLine(s.Key, vod.GetID()); remembered > 0 && remembered < len(vod.Flags) {
		state.flag = remembered
	}

	ui.Row(c).Gap(6).Wrap().Children(func() {
		for i, flag := range vod.Flags {
			if flag == nil {
				continue
			}
			i, flag := i, flag
			label := honestName(flag.GetShow(), "线路 "+itoa(i+1))
			button := ui.Button(c, label)
			if i == state.flag {
				button = ui.PrimaryButton(c, label)
			}
			if button.Clicked() && i != state.flag {
				state.flag = i
				state.episode = 0
				state.list = ui.ListState{}
			}
		}
	})

	flag := vod.Flags[state.flag]
	if flag == nil || len(flag.Episodes) == 0 {
		notice(c, "这条线路没有剧集", theme.TextMuted)
		return
	}
	episodes := flag.Episodes
	if state.episode < 0 || state.episode >= len(episodes) {
		state.episode = 0
	}

	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "选集").FontSize(14).Bold()
		ui.Text(c, itoa(len(episodes))+" 集").FontSize(12).TextColor(theme.TextMuted)
		ui.Spacer(c)
		if ui.PrimaryButton(c, "播放").Clicked() {
			r.playEpisode(s, vod, state.flag, state.episode)
		}
	})

	// The list is virtualized: a source can list thousands of episodes and
	// the view runs every frame.
	state.list.Key = func(row int) any {
		if row < 0 || row >= len(episodes) || episodes[row] == nil {
			return row
		}
		return row
	}
	state.list.Selected = &state.episode
	state.list.Label = func(row int) string {
		if row < 0 || row >= len(episodes) || episodes[row] == nil {
			return ""
		}
		return episodes[row].Name
	}
	ui.List(c, &state.list, len(episodes), func(row int) {
		if row < 0 || row >= len(episodes) || episodes[row] == nil {
			return
		}
		episode := episodes[row]
		ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, shorten(episode.Name, 24)).FontSize(12).Grow(1).
				Ellipsis(honestName(episode.Name, itoa(row+1)))
			if desc := strings.TrimSpace(episode.Desc); desc != "" {
				ui.Text(c, shorten(desc, 16)).FontSize(11).TextColor(theme.TextMuted)
			}
		})
	}).FillWidth().Height(180).Submitted()

	// A double click or Enter on the list plays the episode it names.
	if state.list.Selected != nil && *state.list.Selected != state.episode {
		state.episode = *state.list.Selected
	}
	if ui.Button(c, "播放选中").Clicked() {
		r.playEpisode(s, vod, state.flag, state.episode)
	}
}

// playEpisode resolves an episode and opens the player.
//
// The player page shows the resolution's progress, so the fetch happens
// there rather than here: a click only records what to play.
func (r *Root) playEpisode(s *model.Site, vod *model.Vod, flag, episode int) {
	if s == nil || vod == nil {
		return
	}
	r.pages.play.start(s, vod, flag, episode)
	r.router.Push("/play")
}
