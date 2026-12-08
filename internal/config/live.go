package config

import (
	"context"
	"encoding/json"
	"strings"

	"tv-windows/internal/live"
	"tv-windows/internal/model"
)

// LiveOptions configures the live config loader.
type LiveOptions struct {
	// ParsePlaylist fills a source's groups after its playlist is loaded.
	// The Android app calls LiveParser.text here; the default does the same.
	ParsePlaylist func(src *model.Live, body string) error
}

func (o LiveOptions) parse(src *model.Live, body string) error {
	if o.ParsePlaylist != nil {
		return o.ParsePlaylist(src, body)
	}
	live.Parse(src, body)
	return nil
}

// LiveState is the result of loading a live subscription.
//
// Java: api/config/LiveConfig.java
type LiveState struct {
	Config *Config
	Home   *model.Live
	Lives  []*model.Live
	Rules  []*model.Rule
	Ads    []string
	// Text is true when the subscription URL pointed straight at a
	// playlist instead of a JSON config.
	Text bool
}

// LoadLive loads the live subscription at rawURL.
//
// Java dispatch: a body that is not a JSON object is a plain playlist and
// becomes a single live source named after the URL.
func (l *Loader) LoadLive(ctx context.Context, rawURL string, opts LiveOptions) (*LiveState, error) {
	return l.loadLive(ctx, rawURL, opts, 0)
}

func (l *Loader) loadLive(ctx context.Context, rawURL string, opts LiveOptions, depth int) (*LiveState, error) {
	if depth > maxDepotDepth {
		return nil, ErrTooDeep
	}
	body, err := l.fetchDecoded(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	return l.parseLive(ctx, rawURL, body, opts, depth)
}

// LoadLiveText parses an already decoded live subscription body.
//
// It exists for the app, which decodes a subscription once and then asks
// both the VOD and the live loader about the same body.
func (l *Loader) LoadLiveText(ctx context.Context, rawURL, body string, opts LiveOptions) (*LiveState, error) {
	return l.parseLive(ctx, rawURL, body, opts, 0)
}

func (l *Loader) parseLive(ctx context.Context, rawURL, body string, opts LiveOptions, depth int) (*LiveState, error) {
	if !IsJSONObject(body) {
		return l.liveFromText(rawURL, body, opts)
	}
	fields, err := objectFields(body)
	if err != nil {
		return nil, err
	}
	if raw, ok := fields.Raw("urls"); ok {
		depots, err := decodeDepots(raw)
		if err != nil {
			return nil, err
		}
		if len(depots) == 0 {
			return nil, ErrDepotEmpty
		}
		next := l.depotConfig(depots[0], KindLive)
		_ = l.Store.Delete(rawURL, KindLive)
		return l.loadLive(ctx, next.URL, opts, depth+1)
	}
	state := &LiveState{Config: l.storeConfig(rawURL, fields, KindLive), Text: false}
	state.parseConfig(fields)
	if err := l.Store.Save(state.Config); err != nil {
		return nil, err
	}
	return state, nil
}

// liveFromText builds a source from a bare playlist.
//
// Java: LiveConfig.parseText.
func (l *Loader) liveFromText(rawURL, body string, opts LiveOptions) (*LiveState, error) {
	cfg := l.Store.Find(rawURL, KindLive)
	if cfg == nil {
		cfg = NewConfig(KindLive)
		cfg.URL = rawURL
		cfg.Name = mediaName(rawURL)
	}
	cfg.Name = mediaName(rawURL)
	cfg.Touch()
	src := &model.Live{Name: cfg.Name, URL: rawURL}
	if err := opts.parse(src, body); err != nil {
		return nil, err
	}
	if err := l.Store.Save(cfg); err != nil {
		return nil, err
	}
	return &LiveState{Config: cfg, Home: src, Lives: []*model.Live{src}, Text: true}, nil
}

// parseConfig fills the state from a JSON live config.
//
// Java: LiveConfig.parseConfig + initList + initLive.
func (s *LiveState) parseConfig(fields model.Fields) {
	s.HeadersAndLists(fields)
	spider := fields.String("spider")
	s.Lives = decodeList[model.Live](fields, "lives")
	for _, item := range s.Lives {
		if item.Jar == "" {
			item.Jar = spider
		}
	}
	s.Lives = dedupLives(s.Lives)
	if len(s.Lives) == 0 {
		s.Home = &model.Live{}
		return
	}
	s.Home = findLive(s.Lives, s.Config.Home)
	if s.Home == nil {
		s.Home = s.Lives[0]
	}
}

// HeadersAndLists decodes the networking lists a live config shares with the
// VOD one. It is exported so the shell can hand them to the HTTP layer.
func (s *LiveState) HeadersAndLists(fields model.Fields) {
	s.Rules = decodeList[model.Rule](fields, "rules")
	s.Ads = fields.StringSlice("ads")
}

// dedupLives keeps the first source of each name, matching Live.equals
// (which only compares the name).
func dedupLives(items []*model.Live) []*model.Live {
	seen := make(map[string]bool, len(items))
	out := make([]*model.Live, 0, len(items))
	for _, item := range items {
		if seen[item.Name] {
			continue
		}
		seen[item.Name] = true
		out = append(out, item)
	}
	return out
}

// findLive returns the source called name, or nil.
func findLive(items []*model.Live, name string) *model.Live {
	for _, item := range items {
		if item.Name == name {
			return item
		}
	}
	return nil
}

// SelectHome switches the active live source and records the choice.
func (s *LiveState) SelectHome(item *model.Live) {
	if item == nil {
		return
	}
	s.Home = item
	if s.Config != nil {
		s.Config.Home = item.Name
	}
}

// ToJSON serialises a live source so a playlist can be cached next to the
// subscription.
func (s *LiveState) ToJSON() (string, error) {
	body, err := json.Marshal(s.Lives)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// InjectLives installs a cached live list, which the Android app does when a
// VOD config embeds "lives".
func (s *LiveState) InjectLives(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var items []*model.Live
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return err
	}
	s.Lives = items
	if len(items) > 0 && (s.Home == nil || s.Home.IsEmpty()) {
		s.Home = items[0]
	}
	return nil
}
