package ui

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"tv-windows/internal/live"
	"tv-windows/internal/model"
	"tv-windows/internal/player"
)

// liveState is the state of the live source list.
type liveState struct {
	// chosen is the row chosen in the list.
	chosen int
	// list is the list's scroll state.
	list ui.ListState
}

// channelsState is the state of one live source's channel list.
//
// The playlist is fetched outside the view, so the state carries what the
// last fetch produced: the groups, or the error, and whether it finished.
type channelsState struct {
	// index is the live source this state belongs to.
	index int
	// name is the source's name, for the heading.
	name string
	// groups are the parsed groups, once ready.
	groups []*model.Group
	// ready reports that a fetch finished, successfully or not.
	ready bool
	// err is why the fetch failed, "" when it worked.
	err string
	// group is the chosen group.
	group int
	// grid is the channel grid's state.
	grid ui.GridState
	// chosen is the channel chosen in the grid.
	chosen int
}

// live draws the live source list.
func (r *Root) live(c *ui.Context, route *ui.Route) {
	sub := r.app.Sources()
	if sub == nil {
		r.welcome(c)
		return
	}
	theme := c.Theme()
	ui.Column(c).Fill().Padding(20).Gap(12).Children(func() {
		ui.Text(c, "直播").FontSize(20).Bold()
		if len(sub.Lives) == 0 {
			notice(c, "这个订阅里没有直播源", theme.TextMuted)
			return
		}
		ui.Text(c, "选一个直播源；它可以是一个 m3u/txt 播放列表，也可以是订阅里自带的源。").
			FontSize(12).TextColor(theme.TextMuted)

		state := &r.pages.live
		state.list.Key = func(row int) any {
			if row < 0 || row >= len(sub.Lives) {
				return row
			}
			return sub.Lives[row].Name
		}
		state.list.Selected = &state.chosen
		state.list.Label = func(row int) string {
			if row < 0 || row >= len(sub.Lives) {
				return ""
			}
			return cleanName(sub.Lives[row].Name)
		}
		ui.List(c, &state.list, len(sub.Lives), func(row int) {
			if row < 0 || row >= len(sub.Lives) {
				return
			}
			r.liveRow(c, sub.Lives[row], len(r.liveChannels(sub.Lives[row])))
		}).FillWidth().Grow(1).Submitted()

		if state.chosen >= 0 && state.chosen < len(sub.Lives) {
			chosen := state.chosen
			state.chosen = -1
			r.router.Push("/live/" + strconv.Itoa(chosen))
		}
	})
}

// liveChannels returns the groups a source already parsed, if any.
func (r *Root) liveChannels(src *model.Live) []*model.Group {
	if src == nil {
		return nil
	}
	return src.GetGroups()
}

// liveRow draws one live source.
func (r *Root) liveRow(c *ui.Context, src *model.Live, known int) {
	theme := c.Theme()
	if src == nil {
		return
	}
	name := honestName(cleanName(src.Name), "未命名直播源")
	ui.Row(c).FillWidth().Padding(8, 10).Gap(10).AlignItems(ui.Center).Children(func() {
		r.poster(c, src.Logo, name, 40, 40)
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, name).FontSize(13).Bold().MaxLines(1).Ellipsis(name)
			facts := make([]string, 0, 3)
			switch {
			case strings.TrimSpace(src.API) != "":
				facts = append(facts, "源："+shorten(src.API, 40))
			case strings.TrimSpace(src.URL) != "":
				facts = append(facts, shorten(src.URL, 60))
			}
			if known > 0 {
				facts = append(facts, itoa(known)+" 个分组")
			}
			if src.UA != "" {
				facts = append(facts, "UA 已设置")
			}
			if len(facts) > 0 {
				ui.Text(c, joinNames(facts, " · ")).FontSize(11).TextColor(theme.TextMuted)
			}
		})
	})
}

// channels draws one live source's channels, group by group.
func (r *Root) channels(c *ui.Context, route *ui.Route) {
	sub := r.app.Sources()
	if sub == nil {
		r.welcome(c)
		return
	}
	raw := route.Param("index")
	index, err := strconv.Atoi(raw)
	if err != nil || index < 0 || index >= len(sub.Lives) {
		r.failedPage(c, errors.New("直播源编号无效"))
		return
	}
	src := sub.Lives[index]
	if src == nil {
		r.failedPage(c, errors.New("直播源不存在"))
		return
	}

	state := &r.pages.tvguide
	if state.index != index || state.name != src.Name {
		state.index = index
		state.name = src.Name
		state.groups = nil
		state.ready = false
		state.err = ""
		state.group = 0
		state.grid = ui.GridState{}
		state.chosen = -1
		r.startChannels(index, src, state)
	}

	theme := c.Theme()
	ui.Column(c).Fill().Padding(20).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if ui.Button(c, "←").Clicked() {
				r.router.Back()
			}
			ui.Text(c, honestName(cleanName(src.Name), "直播")).FontSize(18).Bold()
			ui.Spacer(c)
			if ui.Button(c, "刷新").Clicked() {
				state.groups = nil
				state.ready = false
				r.startChannels(index, src, state)
			}
		})

		switch {
		case !state.ready:
			busy(c, "正在加载频道…")
			return
		case state.err != "":
			notice(c, "加载失败："+shorten(state.err, 240), theme.Danger)
			return
		case len(state.groups) == 0:
			notice(c, "这个直播源没有频道", theme.TextMuted)
			return
		}
		if state.group < 0 || state.group >= len(state.groups) {
			state.group = 0
		}
		if len(state.groups) > 1 {
			ui.Row(c).Gap(6).Wrap().Children(func() {
				for i, group := range state.groups {
					if group == nil {
						continue
					}
					i := i
					label := honestName(cleanName(group.Name), "分组 "+itoa(i+1))
					label = label + " " + itoa(len(group.Channels))
					button := ui.Button(c, label)
					if i == state.group {
						button = ui.PrimaryButton(c, label)
					}
					if button.Clicked() && i != state.group {
						state.group = i
						state.chosen = -1
						state.grid = ui.GridState{}
					}
				}
			})
		}

		group := state.groups[state.group]
		if group == nil || len(group.Channels) == 0 {
			emptyList(c)
			return
		}
		channels := group.Channels
		state.grid.Key = func(row int) any {
			if row < 0 || row >= len(channels) {
				return row
			}
			return channelKey(channels[row], row)
		}
		state.grid.Selected = &state.chosen
		state.grid.Label = func(row int) string {
			if row < 0 || row >= len(channels) {
				return ""
			}
			return cleanName(channels[row].GetShow())
		}
		ui.GridView(c, &state.grid, len(channels), 118, 132, func(row int) {
			if row < 0 || row >= len(channels) {
				return
			}
			r.channelCard(c, src, channels[row])
		}).FillWidth().Grow(1)

		// A pick from the grid, by click or by Enter, starts the channel.
		if state.chosen >= 0 && state.chosen < len(channels) {
			row := state.chosen
			state.chosen = -1
			r.playChannel(src, channels[row])
		}
	})
}

// channelKey names a channel in the grid, so its state follows it.
func channelKey(channel *model.Channel, row int) any {
	if channel == nil {
		return row
	}
	if name := channel.GetTvgID(); name != "" {
		return name
	}
	if name := channel.GetShow(); name != "" {
		return name
	}
	return row
}

// channelCard draws one channel.
//
// The card is a column: the logo on top, then the name, then the number.
// Every row has the same height, so the grid stays on a baseline instead of
// jittering with the length of each name.
func (r *Root) channelCard(c *ui.Context, src *model.Live, channel *model.Channel) {
	if channel == nil {
		return
	}
	theme := c.Theme()
	name := honestName(cleanName(channel.GetShow()), "未命名")
	ui.Column(c).FillWidth().Height(132).Padding(6).Gap(6).AlignItems(ui.Center).Children(func() {
		r.poster(c, channel.Logo, name, 64, 64)
		ui.Text(c, shorten(name, 10)).FontSize(12).MaxLines(1).Ellipsis(name).
			TextAlign(ui.Center)
		facts := make([]string, 0, 2)
		if channel.Number != "" {
			facts = append(facts, channel.Number)
		}
		if !channel.IsOnly() {
			facts = append(facts, itoa(len(channel.URLs))+" 线路")
		}
		if len(facts) > 0 {
			ui.Text(c, joinNames(facts, " · ")).FontSize(10).
				TextColor(theme.TextMuted).TextAlign(ui.Center)
		}
	})
}

// startChannels fetches and parses a live source's playlist.
//
// A source with an api is asked through its spider, which hands back the
// playlist text; a plain source is fetched over HTTP. Either way the text
// goes through the same parser the protocol uses.
func (r *Root) startChannels(index int, src *model.Live, state *channelsState) {
	api := r.app.Site
	if api == nil {
		state.ready = true
		state.err = "网络未初始化"
		return
	}
	// The source in the subscription is shared, so parse into a copy: the
	// page may be rebuilt while another page reads the original.
	parsed := *src
	parsed.Groups = nil
	parsed.Selected = true
	go func() {
		body, err := r.fetchLive(context.Background(), src)
		if err == nil {
			err = parsePlaylist(&parsed, body)
		}
		mygo.RunOnMain(func() {
			if state.index != index || state.name != src.Name {
				// The page moved on; the work is stale.
				return
			}
			state.ready = true
			if err != nil {
				state.err = err.Error()
				state.groups = nil
			} else {
				state.err = ""
				state.groups = parsed.GetGroups()
			}
			if len(state.groups) == 0 {
				state.group = 0
			} else if state.group < 0 || state.group >= len(state.groups) {
				state.group = 0
			}
			r.redraw()
		})
	}()
}

// fetchLive reads a live source's playlist text.
func (r *Root) fetchLive(ctx context.Context, src *model.Live) (string, error) {
	if src == nil {
		return "", errors.New("没有直播源")
	}
	if strings.TrimSpace(src.API) != "" {
		site := &model.Site{
			Key:    "live:" + src.Name,
			Name:   src.Name,
			API:    src.API,
			Ext:    src.Ext,
			Jar:    src.Jar,
			Type:   3,
			Header: src.Header,
		}
		sp, err := r.app.Spiders.Get(ctx, site)
		if err != nil {
			return "", err
		}
		defer sp.Close()
		return sp.LiveContent(ctx, src.URL)
	}
	if strings.TrimSpace(src.URL) == "" {
		return "", errors.New("这个直播源没有地址")
	}
	response, err := r.app.HTTP.Get(ctx, src.URL, src.Headers())
	if err != nil {
		return "", err
	}
	return response.Text(), nil
}

// parsePlaylist fills a source's groups from its text, sniffing the shape.
func parsePlaylist(src *model.Live, body string) error {
	if strings.TrimSpace(body) == "" {
		return errors.New("直播源返回了空内容")
	}
	live.Parse(src, body)
	if len(src.GetGroups()) == 0 {
		return errors.New("没有解析出频道，检查这个源是否是 m3u 或 txt 列表")
	}
	return nil
}

// playChannel starts a channel in the player.
func (r *Root) playChannel(src *model.Live, channel *model.Channel) {
	if channel == nil {
		return
	}
	target := channel.Current()
	if target == "" {
		r.errorf("这条线路没有地址")
		return
	}
	// The channel inherits the source's settings first, so the headers a
	// stream needs are the ones the source declared.
	channel.Live(src)
	headers := channel.Headers()
	title := cleanName(channel.GetShow())
	if title == "" {
		title = "直播"
	}
	r.pages.play.startLive(title, player.Video{
		URL:       target,
		Headers:   headers,
		UserAgent: headerValue(headers, "user-agent"),
		Referer:   headerValue(headers, "referer"),
		Title:     title,
	})
	r.router.Push("/play")
}
