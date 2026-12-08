package model

import (
	"encoding/json"
	"strings"
	"time"
)

// The live-side beans: Live, Group, Channel, Core, Drm, Timeshift.
//
// Java: app/src/main/java/com/fongmi/android/tv/bean/{Live,Group,Channel}.java
// and Core/Drm/Timeshift in the same package.

// Drm carries the licence material of a DRM protected channel.
type Drm struct {
	Key      string            `json:"key"`
	Type     string            `json:"type"`
	ForceKey bool              `json:"forceKey"`
	Header   map[string]string `json:"header,omitempty"`
}

// NewDrm builds a Drm; Java's factory takes the header map and force flag.
func NewDrm(key, typ string, header map[string]string, forceKey bool) *Drm {
	return &Drm{Key: key, Type: typ, Header: header, ForceKey: forceKey}
}

// UUIDKind maps the licence type to a short name the player understands.
func (d *Drm) UUIDKind() string {
	if d == nil {
		return ""
	}
	switch t := strings.ToLower(d.Type); {
	case strings.Contains(t, "playready"):
		return "playready"
	case strings.Contains(t, "widevine"):
		return "widevine"
	case strings.Contains(t, "clearkey"):
		return "clearkey"
	}
	return ""
}

// UnmarshalJSON accepts the object form and the compact
// {"key":..,"type":..,"header":{..}} form alike.
func (d *Drm) UnmarshalJSON(data []byte) error {
	f, err := FieldsOf(data)
	if err != nil || f == nil {
		return err
	}
	d.Key = f.String("key")
	d.Type = f.String("type")
	d.ForceKey = f.Bool("forceKey")
	d.Header = f.StringMap("header")
	return nil
}

// Timeshift describes a rolling window of past broadcasts addressed by a
// {time} placeholder in the URL.
type Timeshift struct {
	URL    string `json:"url"`
	Start  int64  `json:"start"`
	Window int64  `json:"window"`
}

// IsValid reports whether the window can serve a moment at now.
func (t *Timeshift) IsValid(now time.Time) bool {
	if t == nil || t.URL == "" {
		return false
	}
	lower := strings.ToLower(t.URL)
	if !strings.Contains(lower, "{time}") && !strings.Contains(lower, "%7btime%7d") {
		return false
	}
	if t.Start <= 0 || t.Start >= now.UnixMilli() || t.Window <= 0 {
		return false
	}
	return true
}

// StartAt clamps the window start to the requested moment.
func (t *Timeshift) StartAt(now time.Time) int64 {
	start := now.UnixMilli() - t.Window
	if t.Start > start {
		return t.Start
	}
	return start
}

// URLAt fills the placeholder with a millisecond timestamp.
func (t *Timeshift) URLAt(millis int64) string {
	if t == nil {
		return ""
	}
	replaced := timeshiftTimePattern.ReplaceAllString(t.URL, int64String(millis))
	return replaced
}

// Core holds the settings of the built-in playback core (an Android-only
// feature). It is decoded so a subscription round-trips unchanged.
type Core struct {
	Auth   string       `json:"auth"`
	Name   string       `json:"name"`
	Pass   string       `json:"pass"`
	Broker string       `json:"broker"`
	Domain string       `json:"domain"`
	Resp   string       `json:"resp"`
	Sign   string       `json:"sign"`
	Pkg    string       `json:"pkg"`
	So     string       `json:"so"`
	Key    string       `json:"key"`
	Option []CoreOption `json:"option"`
}

// CoreOption is one selectable core option.
type CoreOption struct {
	Key    string   `json:"key"`
	Values []string `json:"values"`
}

// Channel is one live station with its alternative lines.
type Channel struct {
	URLs      []string          `json:"urls"`
	Number    string            `json:"number"`
	Logo      string            `json:"logo"`
	Epg       string            `json:"epg"`
	Name      string            `json:"name"`
	UA        string            `json:"ua"`
	Click     string            `json:"click"`
	Format    string            `json:"format"`
	Origin    string            `json:"origin"`
	Referer   string            `json:"referer"`
	TvgID     string            `json:"tvgId"`
	TvgName   string            `json:"tvgName"`
	Catchup   *Catchup          `json:"catchup"`
	Timeshift *Timeshift        `json:"timeshift"`
	Header    map[string]string `json:"header"`
	Parse     int               `json:"parse"`
	Drm       *Drm              `json:"drm"`

	// Index selects the current line in URLs.
	Index int `json:"-"`
	// Group is the owning group, set while parsing.
	Group *Group `json:"-"`
	// Show is the name shown in the UI, which falls back to Name.
	Show string `json:"-"`
}

// UnmarshalJSON decodes a channel, keeping the protocol's aliases and
// tolerating entries that omit urls.
func (c *Channel) UnmarshalJSON(data []byte) error {
	f, err := FieldsOf(data)
	if err != nil || f == nil {
		return err
	}
	c.URLs = f.StringSlice("urls")
	c.Number = f.String("number")
	c.Logo = f.String("logo")
	c.Epg = f.String("epg")
	c.Name = f.String("name")
	c.UA = f.String("ua")
	c.Click = f.String("click")
	c.Format = f.String("format")
	c.Origin = f.String("origin")
	c.Referer = f.String("referer")
	c.TvgID = f.String("tvgId", "tvg_id")
	c.TvgName = f.String("tvgName", "tvg_name")
	c.Parse = f.Int("parse")
	c.Header = f.StringMap("header")
	if raw := f.Object("catchup"); raw != nil {
		var cut Catchup
		if err := json.Unmarshal(raw, &cut); err == nil {
			c.Catchup = &cut
		}
	}
	if raw := f.Object("timeshift"); raw != nil {
		var ts Timeshift
		if err := json.Unmarshal(raw, &ts); err == nil {
			c.Timeshift = &ts
		}
	}
	if raw := f.Object("drm"); raw != nil {
		var d Drm
		if err := json.Unmarshal(raw, &d); err == nil {
			c.Drm = &d
		}
	}
	return nil
}

// NewChannel builds a channel with the given display name.
func NewChannel(name string) *Channel { return &Channel{Name: name} }

// GetName is a nil-safe accessor.
func (c *Channel) GetName() string {
	if c == nil {
		return ""
	}
	return c.Name
}

// GetShow returns the display name, falling back to the channel name.
func (c *Channel) GetShow() string {
	if c == nil {
		return ""
	}
	if c.Show != "" {
		return c.Show
	}
	return c.Name
}

// GetTvgName returns the EPG name, falling back to the channel name.
func (c *Channel) GetTvgName() string {
	if c == nil {
		return ""
	}
	if c.TvgName != "" {
		return c.TvgName
	}
	return c.Name
}

// GetTvgID returns the EPG id, falling back to the EPG name.
func (c *Channel) GetTvgID() string {
	if c == nil {
		return ""
	}
	if c.TvgID != "" {
		return c.TvgID
	}
	return c.GetTvgName()
}

// GetCatchup returns the catchup or an empty one, matching Java's
// never-null accessor.
func (c *Channel) GetCatchup() *Catchup {
	if c == nil || c.Catchup == nil {
		return &Catchup{}
	}
	return c.Catchup
}

// SetNumber formats a channel number the way the protocol does ("%03d").
func (c *Channel) SetNumber(n int) {
	c.Number = padNumber(n)
}

// Current returns the URL of the selected line. When a DRM is attached the
// whole entry is the URL, otherwise a "$name" suffix is stripped.
func (c *Channel) Current() string {
	if c == nil || len(c.URLs) == 0 {
		return ""
	}
	idx := c.Index
	if idx < 0 || idx >= len(c.URLs) {
		idx = len(c.URLs) - 1
	}
	url := c.URLs[idx]
	if c.Drm != nil {
		return url
	}
	if i := strings.IndexByte(url, '$'); i >= 0 {
		return url[:i]
	}
	return url
}

// SetIndex picks the line that matches line, either exactly or by its
// "$name" prefix.
func (c *Channel) SetIndex(line string) {
	if c == nil {
		return
	}
	for i, url := range c.URLs {
		if url == line {
			c.Index = i
			return
		}
		if sep := strings.IndexByte(url, '$'); sep >= 0 && url[:sep] == line {
			c.Index = i
			return
		}
	}
}

// SwitchLine moves to the next or previous line, wrapping around.
func (c *Channel) SwitchLine(next bool) {
	if c == nil {
		return
	}
	size := len(c.URLs)
	if size == 0 {
		return
	}
	step := -1
	if next {
		step = 1
	}
	c.Index = ((c.Index+step)%size + size) % size
}

// IsOnly reports whether the channel has a single line.
func (c *Channel) IsOnly() bool { return c == nil || len(c.URLs) <= 1 }

// IsLast reports whether the last line is selected.
func (c *Channel) IsLast() bool {
	return c == nil || len(c.URLs) == 0 || c.Index == len(c.URLs)-1
}

// IsRtsp reports whether the current line is an RTSP stream.
func (c *Channel) IsRtsp() bool { return c != nil && strings.HasPrefix(c.Current(), "rtsp") }

// LineName is the label of the selected line, empty for a single line.
func (c *Channel) LineName() string {
	if c == nil || len(c.URLs) <= 1 {
		return ""
	}
	idx := c.Index
	if idx < 0 || idx >= len(c.URLs) {
		return ""
	}
	if parts := strings.SplitN(c.URLs[idx], "$", 2); len(parts) > 1 && parts[1] != "" {
		return parts[1]
	}
	return ""
}

// HasCatchup reports whether the channel supports replay, applying the
// /PLTV/ preset when the source defines none.
func (c *Channel) HasCatchup() bool {
	if c == nil {
		return false
	}
	cut := c.GetCatchup()
	if cut.Empty() && strings.Contains(c.Current(), "/PLTV/") {
		c.Catchup = CatchupPLTV()
		cut = c.Catchup
	}
	if cut.Regex != "" {
		return cut.Match(c.Current())
	}
	return !cut.Empty()
}

// Headers merges the header map with the UA, Origin and Referer fields.
func (c *Channel) Headers() map[string]string {
	if c == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(c.Header)+3)
	for k, v := range c.Header {
		out[k] = v
	}
	if c.UA != "" {
		out["User-Agent"] = c.UA
	}
	if c.Origin != "" {
		out["Origin"] = c.Origin
	}
	if c.Referer != "" {
		out["Referer"] = c.Referer
	}
	return out
}

// Live fills in the values a channel inherits from its live source, and
// expands the {id}/{name}/{logo}/{epg} templates.
func (c *Channel) Live(live *Live) *Channel {
	if c == nil || live == nil {
		return c
	}
	if live.UA != "" && c.UA == "" {
		c.UA = live.UA
	}
	if live.Click != "" && c.Click == "" {
		c.Click = live.Click
	}
	if len(live.Header) > 0 && len(c.Header) == 0 {
		c.Header = live.Header
	}
	if live.Origin != "" && c.Origin == "" {
		c.Origin = live.Origin
	}
	if !live.GetCatchup().Empty() && c.GetCatchup().Empty() {
		c.Catchup = live.GetCatchup()
	}
	if live.Referer != "" && c.Referer == "" {
		c.Referer = live.Referer
	}
	if strings.Contains(live.Epg, "{") && !strings.HasPrefix(c.Epg, "http") {
		c.Epg = c.expand(live.EpgAPI())
	}
	if strings.Contains(live.Logo, "{") && !strings.HasPrefix(c.Logo, "http") {
		c.Logo = c.expand(live.Logo)
	}
	return c
}

// expand substitutes the placeholders live sources may use in their EPG and
// logo templates.
func (c *Channel) expand(tpl string) string {
	return strings.NewReplacer(
		"{id}", c.GetTvgID(),
		"{name}", c.GetTvgName(),
		"{logo}", c.Logo,
		"{epg}", c.Epg,
	).Replace(tpl)
}

// Clone returns a copy usable for cross-group deduplication.
func (c *Channel) Clone() *Channel {
	cp := *c
	cp.URLs = append([]string(nil), c.URLs...)
	if len(c.Header) > 0 {
		cp.Header = make(map[string]string, len(c.Header))
		for k, v := range c.Header {
			cp.Header[k] = v
		}
	}
	return &cp
}

// Group is a named folder of channels.
type Group struct {
	Channels []*Channel `json:"channel"`
	Name     string     `json:"name"`
	Pass     string     `json:"pass"`

	Position int `json:"-"`
}

// UnmarshalJSON decodes a group, applying the "_pass" naming rule.
func (g *Group) UnmarshalJSON(data []byte) error {
	f, err := FieldsOf(data)
	if err != nil || f == nil {
		return err
	}
	g.Name = f.String("name")
	g.Pass = f.String("pass")
	var chans []*Channel
	if raw, ok := f.Raw("channel"); ok {
		if err := json.Unmarshal(raw, &chans); err == nil {
			g.Channels = chans
		}
	}
	g.Position = -1
	g.parsePass(false)
	if g.Name == "" {
		g.Name = DefaultLiveGroupName
	}
	return nil
}

// NewGroup builds a group, splitting "name_pass" the way the protocol does.
func NewGroup(name string, pass bool) *Group {
	g := &Group{Name: name, Position: -1}
	g.parsePass(pass)
	if g.Name == "" {
		g.Name = DefaultLiveGroupName
	}
	return g
}

// DefaultLiveGroupName is the folder used when a source names no group.
const DefaultLiveGroupName = "直播"

func (g *Group) parsePass(pass bool) {
	parts := strings.SplitN(g.Name, "_", 2)
	g.Name = parts[0]
	if pass || len(parts) == 1 {
		return
	}
	g.Pass = parts[1]
}

// IsHidden reports whether the group needs a password.
func (g *Group) IsHidden() bool { return g.Pass != "" }

// IsEmpty reports whether the group holds no channels.
func (g *Group) IsEmpty() bool { return len(g.Channels) == 0 }

// Find returns the index of the channel with the given name, or -1.
func (g *Group) Find(name string) int {
	for i := len(g.Channels) - 1; i >= 0; i-- {
		if g.Channels[i].Name == name {
			return i
		}
	}
	return -1
}

// FindChannel returns the existing channel with the same name, appending it
// when absent. Both operations keep the URL suffix merging rule.
func (g *Group) FindChannel(ch *Channel) *Channel {
	for _, existing := range g.Channels {
		if existing.Name == ch.Name {
			existing.URLs = append(existing.URLs, ch.URLs...)
			return existing
		}
	}
	ch.Group = g
	ch.Index = 0
	g.Channels = append(g.Channels, ch)
	return ch
}

// Current returns the selected channel of the group.
func (g *Group) Current() *Channel {
	if g == nil || g.Position < 0 || g.Position >= len(g.Channels) {
		return nil
	}
	return g.Channels[g.Position]
}

// Live is one live source: either a text/M3U playlist URL, or a spider API.
type Live struct {
	Name     string            `json:"name"`
	URL      string            `json:"url"`
	API      string            `json:"api"`
	Ext      string            `json:"ext"`
	Jar      string            `json:"jar"`
	Click    string            `json:"click"`
	Logo     string            `json:"logo"`
	Epg      string            `json:"epg"`
	UA       string            `json:"ua"`
	Origin   string            `json:"origin"`
	Referer  string            `json:"referer"`
	TimeZone string            `json:"timeZone"`
	Keep     string            `json:"keep"`
	Timeout  int               `json:"timeout"`
	Header   map[string]string `json:"header"`
	Catchup  *Catchup          `json:"catchup"`
	Core     *Core             `json:"core"`
	Groups   []*Group          `json:"groups"`
	Boot     bool              `json:"boot"`
	Pass     bool              `json:"pass"`

	Selected bool `json:"-"`
}

// UnmarshalJSON decodes a live source, keeping the aliases and trimming ext.
func (l *Live) UnmarshalJSON(data []byte) error {
	f, err := FieldsOf(data)
	if err != nil || f == nil {
		return err
	}
	l.Name = f.String("name")
	l.URL = f.String("url")
	l.API = f.String("api")
	l.Ext = strings.TrimSpace(f.String("ext"))
	l.Jar = f.String("jar")
	l.Click = f.String("click")
	l.Logo = f.String("logo")
	l.Epg = f.String("epg")
	l.UA = f.String("ua")
	l.Origin = f.String("origin")
	l.Referer = f.String("referer")
	l.TimeZone = f.String("timeZone")
	l.Keep = f.String("keep")
	l.Timeout = f.Int("timeout")
	l.Header = f.StringMap("header")
	l.Boot = f.Bool("boot")
	l.Pass = f.Bool("pass")
	if raw, ok := f.Raw("groups"); ok {
		var groups []*Group
		if err := json.Unmarshal(raw, &groups); err == nil {
			l.Groups = groups
		}
	}
	if raw := f.Object("catchup"); raw != nil {
		var cut Catchup
		if err := json.Unmarshal(raw, &cut); err == nil {
			l.Catchup = &cut
		}
	}
	if raw := f.Object("core"); raw != nil {
		var core Core
		if err := json.Unmarshal(raw, &core); err == nil {
			l.Core = &core
		}
	}
	return nil
}

// GetGroups returns the groups, allocating an empty slice.
func (l *Live) GetGroups() []*Group {
	if l.Groups == nil {
		l.Groups = []*Group{}
	}
	return l.Groups
}

// GetCatchup returns the catchup or an empty one.
func (l *Live) GetCatchup() *Catchup {
	if l.Catchup == nil {
		return &Catchup{}
	}
	return l.Catchup
}

// GetHeader returns the header map, allocating it when absent.
func (l *Live) GetHeader() map[string]string {
	if l.Header == nil {
		l.Header = map[string]string{}
	}
	return l.Header
}

// Headers merges the header map with UA, Origin and Referer.
func (l *Live) Headers() map[string]string {
	out := make(map[string]string, len(l.Header)+3)
	for k, v := range l.Header {
		out[k] = v
	}
	if l.UA != "" {
		out["User-Agent"] = l.UA
	}
	if l.Origin != "" {
		out["Origin"] = l.Origin
	}
	if l.Referer != "" {
		out["Referer"] = l.Referer
	}
	return out
}

// EpgAPI returns the first EPG template in the comma separated list.
func (l *Live) EpgAPI() string {
	for _, url := range strings.Split(l.Epg, ",") {
		if strings.Contains(url, "{") {
			return url
		}
	}
	return l.Epg
}

// EpgXMLs returns the XMLTV files in the EPG list.
func (l *Live) EpgXMLs() []string {
	var out []string
	for _, epg := range strings.Split(l.Epg, ",") {
		if !strings.Contains(epg, "{") && (strings.Contains(epg, "xml") || strings.Contains(epg, "gz")) {
			out = append(out, epg)
		}
	}
	return out
}

// Zone returns the configured time zone, falling back to local time.
func (l *Live) Zone() *time.Location {
	if l.TimeZone == "" {
		return time.Local
	}
	if loc, err := time.LoadLocation(l.TimeZone); err == nil {
		return loc
	}
	return time.Local
}

// IsEmpty reports whether the source has no name, which marks a decode
// failure.
func (l *Live) IsEmpty() bool { return l.Name == "" }

// FindGroup returns the group with the given name, appending it when absent.
func (l *Live) FindGroup(g *Group) *Group {
	for _, group := range l.GetGroups() {
		if group.Name == g.Name {
			return group
		}
	}
	l.Groups = append(l.Groups, g)
	return g
}

// Sync copies the user's persistent settings from another source of the
// same name.
func (l *Live) Sync(other *Live) *Live {
	if other == nil {
		return l
	}
	l.Boot = other.Boot
	l.Pass = other.Pass
	l.Keep = other.Keep
	return l
}

// Boot flips the start-on-launch flag.
func (l *Live) BootFlag(boot bool) *Live { l.Boot = boot; return l }
