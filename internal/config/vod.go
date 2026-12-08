package config

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"tv-windows/internal/model"
)

// VodOptions configures the VOD config loader.
type VodOptions struct {
	// Web returns the key of the built-in page player. It is prepended to
	// the parse list so a page URL always has a fallback.
	WebName string
}

func (o VodOptions) webName() string {
	if o.WebName != "" {
		return o.WebName
	}
	return model.GodName
}

// VodState is the result of loading a VOD subscription.
//
// Java: api/config/VodConfig.java
type VodState struct {
	Config  *Config
	Home    *model.Site
	Wall    string
	Parse   *model.Parse
	Sites   []*model.Site
	Parses  []*model.Parse
	Rules   []*model.Rule
	Flags   []string
	Ads     []string
	Headers []*Header
	Proxy   []*Proxy
	Doh     []*DOH
	Hosts   []string
	Logo    string
	Notice  string
	Danmaku string
	// Service is kept as raw JSON: the Windows build has no subtitle
	// providers yet, but the value must survive a round trip.
	Service json.RawMessage
}

// Header is one "host -> header" entry of a subscription.
//
// Java: catvod/bean/Header.java
type Header struct {
	Host   string            `json:"host"`
	Header map[string]string `json:"header"`
}

// Proxy is one HTTP proxy entry of a subscription.
//
// Java: catvod/bean/Proxy.java
type Proxy struct {
	Name  string   `json:"name"`
	Hosts []string `json:"hosts"`
	URLs  []string `json:"urls"`
}

// DOH is one DNS-over-HTTPS entry of a subscription.
//
// Java: catvod/bean/Doh.java
type DOH struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// LiveSource is one live source entry of a subscription, before its
// playlist is downloaded.
type LiveSource struct {
	Live *model.Live
	// Key identifies the source in the user's saved settings.
	Key string
}

// LoadVod loads the VOD subscription at rawURL.
//
// The flow mirrors VodConfig.load: fetch, decode, then dispatch on the
// depot list ("urls") or the config object itself.
func (l *Loader) LoadVod(ctx context.Context, rawURL string, opts VodOptions) (*VodState, error) {
	return l.loadVod(ctx, rawURL, opts, 0)
}

func (l *Loader) loadVod(ctx context.Context, rawURL string, opts VodOptions, depth int) (*VodState, error) {
	if depth > maxDepotDepth {
		return nil, ErrTooDeep
	}
	body, err := l.fetchDecoded(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	return l.parseVod(ctx, rawURL, body, opts, depth)
}

// LoadVodText parses an already decoded VOD subscription body.
//
// It exists for the app, which decodes a subscription once and then asks
// both the VOD and the live loader about the same body.
func (l *Loader) LoadVodText(ctx context.Context, rawURL, body string, opts VodOptions) (*VodState, error) {
	return l.parseVod(ctx, rawURL, body, opts, 0)
}

func (l *Loader) parseVod(ctx context.Context, rawURL, body string, opts VodOptions, depth int) (*VodState, error) {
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
		// Only the first entry is used; the relay URL is dropped from the
		// saved list so the user does not keep a dead intermediary.
		next := l.depotConfig(depots[0], KindVod)
		_ = l.Store.Delete(rawURL, KindVod)
		return l.loadVod(ctx, next.URL, opts, depth+1)
	}
	state := &VodState{Config: l.storeConfig(rawURL, fields, KindVod)}
	if err := state.parse(fields, opts); err != nil {
		return nil, err
	}
	if err := l.Store.Save(state.Config); err != nil {
		return nil, err
	}
	return state, nil
}

// storeConfig resolves the saved subscription for rawURL and applies the
// fields a config may override.
func (l *Loader) storeConfig(rawURL string, fields model.Fields, kind Kind) *Config {
	c := l.Store.Find(rawURL, kind)
	if c == nil {
		c = NewConfig(kind)
		c.URL = rawURL
	}
	c.Logo = fields.String("logo")
	c.Notice = fields.String("notice")
	c.Danmaku = fields.String("danmaku")
	return c.Touch()
}

// parse fills the state from the config object.
//
// Java: VodConfig.parseConfig + initList + initSite + initParse.
func (s *VodState) parse(fields model.Fields, opts VodOptions) error {
	s.Logo = s.Config.Logo
	s.Notice = s.Config.Notice
	s.Danmaku = s.Config.Danmaku
	if raw, ok := fields.Raw("service"); ok {
		s.Service = append(json.RawMessage(nil), raw...)
	}

	s.Headers = decodeList[Header](fields, "headers")
	s.Proxy = decodeList[Proxy](fields, "proxy")
	s.Rules = decodeList[model.Rule](fields, "rules")
	s.Doh = decodeList[DOH](fields, "doh")
	s.Flags = fields.StringSlice("flags")
	s.Hosts = fields.StringSlice("hosts")
	s.Ads = fields.StringSlice("ads")
	s.Wall = fields.String("wallpaper")

	spider := fields.String("spider")
	s.Sites = decodeList[model.Site](fields, "sites")
	for _, site := range s.Sites {
		site.Normalize(spider)
	}
	s.Sites = dedupSites(s.Sites)
	if len(s.Sites) == 0 {
		s.Home = &model.Site{}
	} else {
		s.Home = model.FindSite(s.Sites, s.Config.Home)
		if s.Home == nil {
			s.Home = s.Sites[0]
		}
	}

	s.Parses = dedupParses(decodeList[model.Parse](fields, "parses"))
	// The built-in page player is always available, at the head of the
	// list, and is the default when the subscription defines no parse.
	s.Parses = append([]*model.Parse{{Name: opts.webName(), Type: 4}}, s.Parses...)
	s.Parse = findParse(s.Parses, s.Config.Parse)
	if s.Parse == nil && len(s.Parses) > 0 {
		s.Parse = s.Parses[0]
	}
	return nil
}

// decodeList decodes a JSON array of objects, tolerating malformed entries
// and skipping primitives.
func decodeList[T any](fields model.Fields, key string) []*T {
	raw, ok := fields.Raw(key)
	if !ok {
		return nil
	}
	var items []*T
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make([]*T, 0, len(items))
	for _, item := range items {
		if item != nil {
			out = append(out, item)
		}
	}
	return out
}

// decodeDepots decodes the depot list, which the protocol allows to be
// either an array or a JSON string holding one.
func decodeDepots(raw json.RawMessage) ([]*model.Depot, error) {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, `"`) {
		var inner string
		if err := json.Unmarshal(raw, &inner); err != nil {
			return nil, fmt.Errorf("config: depot list: %w", err)
		}
		trimmed = strings.TrimSpace(inner)
	}
	var depots []*model.Depot
	if err := json.Unmarshal([]byte(trimmed), &depots); err != nil {
		return nil, fmt.Errorf("config: depot list: %w", err)
	}
	out := make([]*model.Depot, 0, len(depots))
	for _, depot := range depots {
		if depot != nil && depot.URL != "" {
			out = append(out, depot)
		}
	}
	return out, nil
}

// dedupSites keeps the first site of each key, matching Stream.distinct()
// over Site.equals (which only compares the key).
func dedupSites(sites []*model.Site) []*model.Site {
	seen := make(map[string]bool, len(sites))
	out := make([]*model.Site, 0, len(sites))
	for _, site := range sites {
		if seen[site.Key] {
			continue
		}
		seen[site.Key] = true
		out = append(out, site)
	}
	return out
}

// dedupParses keeps the first parse of each name, matching Parse.equals.
func dedupParses(parses []*model.Parse) []*model.Parse {
	seen := make(map[string]bool, len(parses))
	out := make([]*model.Parse, 0, len(parses))
	for _, parse := range parses {
		if seen[parse.Name] {
			continue
		}
		seen[parse.Name] = true
		out = append(out, parse)
	}
	return out
}

// findParse returns the parse called name, or nil.
func findParse(parses []*model.Parse, name string) *model.Parse {
	for _, parse := range parses {
		if parse != nil && parse.Name == name {
			return parse
		}
	}
	return nil
}

// FindParse returns the parse called name, or an empty one.
func (s *VodState) FindParse(name string) *model.Parse {
	if p := findParse(s.Parses, name); p != nil {
		return p
	}
	return &model.Parse{}
}

// SelectHome switches the active site and records the choice.
func (s *VodState) SelectHome(site *model.Site) {
	if site == nil {
		return
	}
	s.Home = site
	if s.Config != nil {
		s.Config.Home = site.Key
	}
}

// SelectParse switches the active parse and records the choice.
func (s *VodState) SelectParse(parse *model.Parse) {
	if parse == nil {
		return
	}
	s.Parse = parse
	if s.Config != nil {
		s.Config.Parse = parse.Name
	}
}

// ParsesOfType filters the parse list by type.
func (s *VodState) ParsesOfType(typ int) []*model.Parse {
	var out []*model.Parse
	for _, parse := range s.Parses {
		if parse != nil && parse.Type == typ {
			out = append(out, parse)
		}
	}
	return out
}

// ParsesForFlag prefers the parses that declare flag and falls back to the
// whole type group when none does.
//
// Java: VodConfig.getParses(type, flag).
func (s *VodState) ParsesForFlag(typ int, flag string) []*model.Parse {
	items := s.ParsesOfType(typ)
	var matched []*model.Parse
	for _, parse := range items {
		for _, f := range parse.Flags() {
			if f == flag {
				matched = append(matched, parse)
				break
			}
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return items
}
