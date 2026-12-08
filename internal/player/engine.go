// Package player wraps mygo-player for the app's playback needs.
//
// The wrapper exists for three reasons:
//
//   - the app opens most streams through its own local server, so the header
//     handling libmpv needs lives in one place;
//   - a source hands back a flag, a url and a header block that the detail and
//     playback pages show, and the wrapper resolves them into an OpenOptions
//     once rather than at each call site;
//   - closing a player releases a libmpv instance and must never be skipped,
//     so Close is idempotent.
package player

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	mpv "github.com/arixbit/mygo-player"
)

// ErrNoPlayer reports a call before New or after Close.
var ErrNoPlayer = errors.New("player: the player is closed")

// Video is the playback options a source describes for one episode.
type Video struct {
	// URL is the stream address. It may be a local address the server
	// serves, or a direct one.
	URL string
	// Headers are the request headers the source requires, such as a
	// Referer or an Authorization token.
	Headers map[string]string
	// UserAgent overrides the request's user agent.
	UserAgent string
	// Referer overrides the request's referer.
	Referer string
	// Title is shown in the window title and the playing bar.
	Title string
	// StartTime seeks here once the stream opens.
	StartTime time.Duration
}

// Engine owns a libmpv player and the stream it plays.
//
// The UI reads Snapshot in its view function, which runs every frame, so the
// engine keeps the snapshot in an atomic value rather than asking libmpv.
type Engine struct {
	mu       sync.Mutex
	player   *mpv.Player
	opened   Video
	closed   bool
	onChange func()
}

// New creates a player. The options are the app's defaults: hardware decoding
// on, network reconnect on, and Chinese audio and subtitles preferred.
func New(onChange func()) (*Engine, error) {
	engine := &Engine{onChange: onChange}
	keepOpen := true
	reconnect := true
	options := mpv.Options{
		HWDec:               mpv.HWDecAutoCopy,
		Quality:             mpv.QualityDefault,
		KeepOpen:            &keepOpen,
		NetworkReconnect:    &reconnect,
		Volume:              100,
		PreferredAudioLangs: []string{"zh", "chi", "zho", "chs", "cmn", "eng", "ja", "jpn"},
		PreferredSubLangs:   []string{"zh", "chi", "zho", "chs", "sc", "eng"},
		SubtitleCodepage:    "auto",
	}
	if onChange != nil {
		options.OnStateChange = onChange
	}
	p, err := mpv.New(options)
	if err != nil {
		return nil, fmt.Errorf("player: create: %w", err)
	}
	engine.player = p
	return engine, nil
}

// Open plays video, replacing whatever played before.
//
// The headers go through the per-open options so that a previous stream's
// cookie never rides along: mygo-player resets them on each Open.
func (e *Engine) Open(video Video) error {
	e.mu.Lock()
	if e.closed || e.player == nil {
		e.mu.Unlock()
		return ErrNoPlayer
	}
	e.opened = video
	e.mu.Unlock()

	options := mpv.OpenOptions{
		Headers:   cleanHeaders(video.Headers),
		UserAgent: video.UserAgent,
		Referrer:  video.Referer,
		StartTime: video.StartTime,
	}
	if err := e.player.Open(video.URL, options); err != nil {
		return fmt.Errorf("player: open %s: %w", video.URL, err)
	}
	return nil
}

// Opened returns the video passed to the last successful Open.
func (e *Engine) Opened() Video {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.opened
}

// Snapshot returns the player's state for the view function.
func (e *Engine) Snapshot() mpv.Snapshot {
	e.mu.Lock()
	p := e.player
	closed := e.closed
	e.mu.Unlock()
	if p == nil || closed {
		return mpv.Snapshot{}
	}
	return p.Snapshot()
}

// Playing reports whether the player is decoding, which is when the view
// asks for another frame after this one: nothing else redraws while a
// stream runs, since the video arrives outside the window's own events.
func (e *Engine) Playing() bool {
	e.mu.Lock()
	p := e.player
	closed := e.closed
	e.mu.Unlock()
	if p == nil || closed {
		return false
	}
	return p.Snapshot().State == mpv.StatePlaying
}

// Player exposes the libmpv player for the view helper.
//
// The view needs the *mpv.Player itself, since player.View reads the frame
// source from it.
func (e *Engine) Player() *mpv.Player {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	return e.player
}

// TogglePause pauses a playing stream and plays a paused one.
func (e *Engine) TogglePause() error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.TogglePause()
}

// SeekToJumps seeks to a position in the stream.
func (e *Engine) SeekToJumps(position time.Duration) error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.Seek(position)
}

// SeekRelative moves the position by delta.
func (e *Engine) SeekRelative(delta time.Duration) error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.SeekRelative(delta)
}

// SetVolume sets the volume in [0, 100].
func (e *Engine) SetVolume(volume float64) error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.SetVolume(volume)
}

// ToggleMute mutes or unmutes the stream.
func (e *Engine) ToggleMute() error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.ToggleMute()
}

// SetSpeed sets the playback rate.
func (e *Engine) SetSpeed(rate float64) error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.SetSpeed(rate)
}

// SelectAudioTrack switches to an audio track.
func (e *Engine) SelectAudioTrack(id int64) error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.SelectAudioTrack(id)
}

// SelectSubtitleTrack switches to a subtitle track, or turns them off.
func (e *Engine) SelectSubtitleTrack(id int64) error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.SelectSubtitleTrack(id)
}

// DisableSubtitleTrack turns subtitles off.
func (e *Engine) DisableSubtitleTrack() error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.DisableSubtitleTrack()
}

// Stop stops playback and unloads the stream.
func (e *Engine) Stop() error {
	p, err := e.live()
	if err != nil {
		return err
	}
	return p.Stop()
}

// Close releases libmpv. Calling it twice is safe.
func (e *Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	p := e.player
	e.player = nil
	e.mu.Unlock()

	if p == nil {
		return nil
	}
	return p.Close()
}

// live returns the player, or ErrNoPlayer once it closed.
func (e *Engine) live() (*mpv.Player, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.player == nil {
		return nil, ErrNoPlayer
	}
	return e.player, nil
}

// cleanHeaders drops the entries libmpv must set itself.
//
// A source describes the headers a stream needs, and some of them, such as
// User-Agent, mygo-player sets from its own option; passing both would fight.
func cleanHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	cleaned := make(map[string]string, len(headers))
	for name, value := range headers {
		if strings.TrimSpace(value) == "" {
			continue
		}
		switch strings.ToLower(name) {
		case "user-agent":
			continue
		case "referer":
			continue
		}
		cleaned[name] = value
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}
