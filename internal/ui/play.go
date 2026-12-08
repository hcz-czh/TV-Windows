package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo/ui"

	"tv-windows/internal/model"
	"tv-windows/internal/parse"
	"tv-windows/internal/player"
	"tv-windows/internal/site"
)

// playState is the state of the player page: what to play, and how the
// resolution is going.
type playState struct {
	// key identifies the episode the page shows.
	key string
	// siteKey, vodID, title and episode describe what is playing, for the
	// page's heading and for the line the next episode comes from.
	siteKey string
	vodID   string
	title   string
	flag    int
	episode int
	// episodes is the chosen line's episodes, for the next/previous buttons.
	episodes []*model.Episode
	// direct is a target that needs no resolution, such as a live channel.
	direct *player.Video
	// resolved is the player request.
	resolved *load
	// opened records that the resolved target went to the engine.
	opened bool
	// err is a playback error shown under the frame.
	err string
}

// start records a voD episode to resolve and then play.
func (s *playState) start(site *model.Site, vod *model.Vod, flag, episode int) {
	s.siteKey = site.Key
	s.vodID = vod.GetID()
	s.title = vod.GetName()
	s.flag = flag
	s.episode = episode
	if flag >= 0 && flag < len(vod.Flags) && vod.Flags[flag] != nil {
		s.episodes = vod.Flags[flag].Episodes
	} else {
		s.episodes = nil
	}
	s.direct = nil
	s.key = fmt.Sprintf("%s\x00%s\x00%d\x00%d", s.siteKey, s.vodID, flag, episode)
	s.resolved = nil
	s.opened = false
	s.err = ""
}

// startLive records a target that plays at once, such as a live channel.
func (s *playState) startLive(title string, video player.Video) {
	s.siteKey = ""
	s.vodID = ""
	s.title = title
	s.flag = 0
	s.episode = 0
	s.episodes = nil
	direct := video
	s.direct = &direct
	s.key = "live\x00" + video.URL
	s.resolved = nil
	s.opened = false
	s.err = ""
}

// currentEpisode returns the episode being played, or nil.
func (s *playState) currentEpisode() *model.Episode {
	if s.episode < 0 || s.episode >= len(s.episodes) {
		return nil
	}
	return s.episodes[s.episode]
}

// live reports whether the page plays a target that needs no resolution.
func (s *playState) live() bool { return s.direct != nil }

// play draws the player and its controls.
func (r *Root) play(c *ui.Context, route *ui.Route) {
	state := &r.pages.play
	if state.key == "" {
		ui.Column(c).Fill().Center().Children(func() {
			ui.Text(c, "还没有选择要播放的内容").FontSize(14).
				TextColor(c.Theme().TextMuted)
		})
		return
	}

	theme := c.Theme()
	if !state.live() {
		s := r.app.FindSite(state.siteKey)
		if s == nil {
			notice(c, "播放的站点已不在订阅里", theme.Danger)
			return
		}
		if state.resolved == nil {
			r.startResolve(s, state)
		}
	}

	// The stage fills the room the page has and the transport floats over its
	// bottom edge. Grow(1) rather than Fill(): inside a column whose height is
	// the page's, Fill asks for a share of a size that is not settled yet, and
	// the video's own size wins — which pushes the bar and the status bar out
	// of the window.
	ui.Box(c).FillWidth().Grow(1).MinHeight(0).Clip().
		Background(ui.RGB(0, 0, 0)).Children(func() {
		switch {
		case state.live():
			r.drawPlayer(c, state)
		case state.resolved == nil:
			ui.Column(c).Fill().Center().Gap(10).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "正在解析播放地址…").FontSize(13).TextColor(theme.TextMuted)
			})
		case state.resolved.err != nil:
			ui.Column(c).Fill().Center().Gap(10).Padding(28).Children(func() {
				ui.Text(c, "解析失败").FontSize(16).Bold().TextColor(theme.Danger)
				// One failure per line: a subscription lists several
				// parsers and each may be down for its own reason.
				ui.Text(c, shorten(state.resolved.err.Error(), 500)).FontSize(12).
					TextColor(theme.TextMuted).MaxLines(10)
				ui.Row(c).Gap(8).Children(func() {
					ui.Button(c, "重试").OnClick(func() { state.resolved = nil })
					ui.Button(c, "换一条线路").OnClick(func() {
						state.resolved = nil
						state.opened = false
						r.router.Back()
					})
				})
			})
		default:
			r.drawPlayer(c, state)
		}
		r.playControls(c, state)
	})
}

// startResolve asks the site for the playable target of an episode.
func (r *Root) startResolve(s *model.Site, state *playState) {
	if r.app.Site == nil {
		state.err = "源请求未初始化"
		return
	}
	// The protocol's player request carries the line's own flag name and
	// the episode's URL, both of which come from the detail's flag list.
	vod := &model.Vod{ID: state.vodID, Name: state.title}
	flagName := ""
	detail := &r.pages.detail
	if detail.key == s.Key+"\x00"+state.vodID && detail.loaded != nil && detail.loaded.result != nil {
		if loaded := detail.loaded.result.FirstVod(); loaded != nil {
			vod = loaded
			if state.flag >= 0 && state.flag < len(vod.Flags) && vod.Flags[state.flag] != nil {
				flagName = vod.Flags[state.flag].GetFlag()
			}
		}
	}
	episode := state.currentEpisode()
	if episode == nil || flagName == "" {
		state.resolved = &load{
			done: closedChan(),
			err:  errors.New("缺少剧集信息，请从详情页重新选择"),
		}
		return
	}

	api := r.app.Site
	request := site.PlayerRequest{Flag: flagName, ID: episode.URL}
	state.resolved = r.fetch(state.key, func(ctx context.Context) (*model.Result, error) {
		result, err := api.Player(ctx, s, request)
		if err != nil {
			return nil, err
		}
		// A source may answer with a page rather than a stream: its own
		// share page, or a player page whose address its script fetches.
		// "parse" says so, and the subscription's parsers turn it into the
		// stream; left alone, libmpv is handed an HTML page and reports
		// "unrecognized file format".
		if !parse.NeedsParse(result) {
			return result, nil
		}
		page := result.URL.Current()
		if page == "" {
			page = result.PlayURL
		}
		parser := parse.New(r.app.HTTP, r.app.Parses())
		// Android narrows the list to the parsers that claim this line's
		// flag, falling back to all of them when none does.
		parsed, err := parser.ResolveWith(ctx, page, result.Header, flagName)
		if err != nil {
			return nil, err
		}
		result.URL = model.NewURL(parsed.URL)
		if len(parsed.Header) > 0 {
			result.Header = parsed.Header
		}
		result.Parse = nil
		result.JxFrom = parsed.From
		return result, nil
	}, func(result *model.Result, err error) {
		if err != nil {
			r.errorf("解析：%v", err)
		}
	})
}

// drawPlayer shows the engine's frame, opening the target the first time.
//
// The frame is absolute rather than in the flow: an image reports its own
// size as its minimum, and libmpv's frame stretched the stage past the
// window instead of fitting it.
func (r *Root) drawPlayer(c *ui.Context, state *playState) {
	target := state.direct
	if target == nil {
		if state.resolved == nil || state.resolved.err != nil {
			return
		}
		result := state.resolved.result
		if result == nil {
			return
		}
		if result.Msg != "" && result.URL == nil && result.PlayURL == "" {
			notice(c, result.Msg, c.Theme().TextMuted)
			return
		}
		url := result.URL.Current()
		if url == "" {
			url = result.PlayURL
		}
		target = &player.Video{
			URL:       url,
			Headers:   result.Header,
			UserAgent: headerValue(result.Header, "user-agent"),
			Referer:   headerValue(result.Header, "referer"),
			Title:     state.title,
		}
	}

	engine, err := r.app.Playback()
	if err != nil {
		state.err = "播放器未就绪：" + err.Error()
		notice(c, state.err, c.Theme().Danger)
		return
	}
	if !state.opened {
		state.opened = true
		if openErr := engine.Open(*target); openErr != nil {
			state.err = openErr.Error()
			r.errorf("播放失败：%v", openErr)
		} else {
			state.err = ""
			if !state.live() {
				// The line that worked is the one to remember for next time.
				r.app.RememberLine(state.siteKey, state.vodID, state.flag)
			}
			r.rememberVolume(engine)
		}
	}

	// libmpv's frame is an image element of its own, built by the player
	// package rather than by the view.
	frame := r.drawVideo(c, engine)
	frame.Absolute().Fill().MinWidth(0).MinHeight(0)
	if state.err != "" {
		notice(c, state.err, c.Theme().Danger)
		return
	}
	// A picture that changes needs a new frame to show it.
	if engine.Playing() {
		c.After(50 * time.Millisecond)
	}
}

// playControls draws the bar over the bottom of the video.
//
// It floats rather than taking a row under the stage: a video sized by its
// own stream would otherwise push the bar out of the window. The bar has a
// background of its own so the picture behind it does not show through the
// labels.
func (r *Root) playControls(c *ui.Context, state *playState) {
	theme := c.Theme()
	engine := r.app.Player
	ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Children(func() {
		ui.Column(c).FillWidth().Padding(10, 14).Gap(6).
			Background(theme.Surface).Children(func() {
			r.playTitleRow(c, state, engine)
			if engine == nil {
				if state.err != "" {
					ui.Text(c, short(state.err)).FontSize(12).TextColor(theme.Danger)
				}
				return
			}
			r.transport(c, engine, state)
			if state.err != "" {
				ui.Text(c, shorten(state.err, 160)).FontSize(12).
					TextColor(theme.Danger)
			}
		})
	})
}

// playTitleRow draws the way back, what is playing, and the episode buttons.
func (r *Root) playTitleRow(c *ui.Context, state *playState, engine *player.Engine) {
	theme := c.Theme()
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		if ui.Button(c, "← 返回").Clicked() {
			r.router.Back()
		}
		title := honestName(state.title, "未命名")
		ui.Text(c, shorten(title, 40)).FontSize(13).Bold().Ellipsis(title)
		if episode := state.currentEpisode(); episode != nil {
			ui.Text(c, shorten(episode.Name, 24)).FontSize(12).
				TextColor(theme.TextMuted).Ellipsis(episode.Name)
		}
		ui.Spacer(c)

		if engine == nil || state.live() || len(state.episodes) <= 1 {
			return
		}
		previous := ui.Button(c, "上一集")
		if state.episode <= 0 {
			previous.Disabled(true)
		}
		if previous.Clicked() {
			r.stepEpisode(state, -1)
		}
		next := ui.Button(c, "下一集")
		if state.episode >= len(state.episodes)-1 {
			next.Disabled(true)
		}
		if next.Clicked() {
			r.stepEpisode(state, 1)
		}
	})
}

// transport draws play/pause, the seek bar, the time and the volume.
func (r *Root) transport(c *ui.Context, engine *player.Engine, state *playState) {
	theme := c.Theme()
	snapshot := engine.Snapshot()
	live := state.live() || snapshot.Duration <= 0

	ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
		pauseLabel := "暂停"
		if snapshot.Paused || snapshot.State != mpv.StatePlaying {
			pauseLabel = "播放"
		}
		if ui.PrimaryButton(c, pauseLabel).Clicked() {
			engine.TogglePause()
		}

		// A live stream has no length to seek within, so it shows only what
		// has played and which line it is on.
		if live {
			ui.Text(c, "直播 "+clock(snapshot.Position)).FontSize(12).
				TextColor(theme.TextMuted)
			ui.Spacer(c)
		} else {
			position := snapshot.Position.Seconds()
			duration := snapshot.Duration.Seconds()
			if duration <= 0 {
				duration = 1
			}
			if position > duration {
				position = duration
			}
			seek := position
			if ui.Slider(c, &seek, 0, duration).Grow(1).Changed() {
				engine.SeekToJumps(secondsToDuration(seek))
			}
			ui.Text(c, clock(snapshot.Position)+" / "+clock(snapshot.Duration)).
				FontSize(12).TextColor(theme.TextMuted)
		}

		volume := snapshot.Volume
		if ui.Slider(c, &volume, 0, 100).Width(90).Changed() {
			_ = engine.SetVolume(volume)
			r.saveVolume(volume, snapshot.Muted)
		}
		muteLabel := "静音"
		if snapshot.Muted {
			muteLabel = "取消静音"
		}
		if ui.Button(c, muteLabel).Clicked() {
			_ = engine.ToggleMute()
			r.saveVolume(snapshot.Volume, !snapshot.Muted)
		}
		if ui.Button(c, "停止").Clicked() {
			engine.Stop()
		}
	})
}

// stepEpisode plays the neighbouring episode.
func (r *Root) stepEpisode(state *playState, step int) {
	target := state.episode + step
	if target < 0 || target >= len(state.episodes) {
		return
	}
	s := r.app.FindSite(state.siteKey)
	if s == nil {
		return
	}
	detail := &r.pages.detail
	vod := &model.Vod{ID: state.vodID, Name: state.title}
	if detail.key == s.Key+"\x00"+state.vodID && detail.loaded != nil && detail.loaded.result != nil {
		if loaded := detail.loaded.result.FirstVod(); loaded != nil {
			vod = loaded
		}
	}
	r.pages.play.start(s, vod, state.flag, target)
}

// rememberVolume applies the volume the user last set.
//
// The player starts at full volume, which is not where the user left it;
// the setting written by saveVolume is read here, once per target, so that
// a restart keeps it. Muting is left alone: the engine unmutes a new stream
// and the transport's own button is the only way back.
func (r *Root) rememberVolume(engine *player.Engine) {
	settings := r.config()
	if settings.Volume <= 0 || settings.Volume > 100 {
		return
	}
	_ = engine.SetVolume(settings.Volume)
}

// saveVolume records the volume for the next start.
func (r *Root) saveVolume(volume float64 /* the slider's value */, muted bool) {
	settings := r.config()
	settings.Volume = volume
	settings.Muted = muted
	_ = r.writeConfig(settings)
}

// headerValue looks a header up case-insensitively.
func headerValue(header map[string]string, name string) string {
	for key, value := range header {
		if strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}

// clock formats a duration as h:mm:ss or m:ss.
func clock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}

// secondsToDuration turns a slider's value into a duration.
func secondsToDuration(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second))
}

// closedChan returns a channel that is already closed, for a load that
// failed before any work started.
func closedChan() chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}

// short is the message shown under the transport when no engine exists.
func short(text string) string {
	if len([]rune(text)) > 120 {
		return shorten(text, 120)
	}
	return text
}
