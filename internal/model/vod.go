package model

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Style selects how a category or a site is presented.
//
// Java: app/src/main/java/com/fongmi/android/tv/bean/Style.java
type Style struct {
	Type  string  `json:"type"`
	Ratio float64 `json:"ratio"`
}

// StyleRect and StyleList are the two constructors the Android code uses.
func StyleRect() Style { return Style{Type: "rect", Ratio: 0.75} }
func StyleList() Style { return Style{Type: "list"} }

// StyleFor derives the layout from a Cate triple.
//
// Java: Style.get(land, circle, ratio) — landscape uses rect with a
// forced ratio above 1, portrait uses oval, and neither means the source
// did not ask for a specific layout (nil in Java).
func StyleFor(land, circle int, ratio float64) *Style {
	if land == 1 {
		if ratio == 0 {
			ratio = 1.33
		}
		return &Style{Type: "rect", Ratio: ratio}
	}
	if circle == 1 {
		if ratio == 0 {
			ratio = 1.0
		}
		return &Style{Type: "oval", Ratio: ratio}
	}
	return nil
}

// GetType returns the layout name, defaulting to rect.
func (s Style) GetType() string {
	if s.Type == "" {
		return "rect"
	}
	return s.Type
}

// GetRatio returns the aspect ratio, defaulting per layout and capped at
// 4, as Java's Style.getRatio does.
func (s Style) GetRatio() float64 {
	if s.Ratio <= 0 {
		if s.IsOval() {
			return 1.0
		}
		return 0.75
	}
	if s.Ratio > 4 {
		return 4
	}
	return s.Ratio
}

func (s Style) IsRect() bool { return s.GetType() == "rect" }
func (s Style) IsOval() bool { return s.GetType() == "oval" }
func (s Style) IsList() bool { return s.GetType() == "list" }
func (s Style) IsLand() bool { return s.IsRect() && s.GetRatio() > 1.0 }

// Cate carries the layout hints a category may return.
//
// Java: bean/Cate.java
type Cate struct {
	Land   *int     `json:"land"`
	Circle *int     `json:"circle"`
	Ratio  *float64 `json:"ratio"`
}

// GetLand / GetCircle / GetRatio follow the Java null-safe getters.
func (c *Cate) GetLand() int {
	if c == nil || c.Land == nil {
		return 0
	}
	return *c.Land
}

func (c *Cate) GetCircle() int {
	if c == nil || c.Circle == nil {
		return 0
	}
	return *c.Circle
}

func (c *Cate) GetRatio() float64 {
	if c == nil || c.Ratio == nil {
		return 0
	}
	return *c.Ratio
}

// Style derives the layout this Cate asks for.
func (c *Cate) Style() *Style { return StyleFor(c.GetLand(), c.GetCircle(), c.GetRatio()) }

// UnmarshalJSON tolerates the ratio being sent as a string.
func (c *Cate) UnmarshalJSON(data []byte) error {
	f, err := FieldsOf(data)
	if err != nil || f == nil {
		return err
	}
	c.Land = f.IntPtr("land")
	c.Circle = f.IntPtr("circle")
	c.Ratio = f.FloatPtr("ratio")
	return nil
}

// Style resolves a Vod's presentation: an explicit "style" object wins,
// then "land"/"circle"/"ratio", else nil.
//
// Java: Vod.getStyle()
func (v *Vod) ResolveStyle() *Style {
	if v.Style != nil {
		return v.Style
	}
	return StyleFor(derefInt(v.Land), derefInt(v.Circle), derefFloat(v.Ratio))
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func derefFloat(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// Value is one option of a Filter.
//
// Java: bean/Value.java
type Value struct {
	N        string `json:"n"`
	V        string `json:"v"`
	Selected bool   `json:"-"`
}

// Filter is one dropdown on a category page.
//
// Java: bean/Filter.java
type Filter struct {
	Key   string   `json:"key"`
	Name  string   `json:"name"`
	Init  string   `json:"init"`
	Value []*Value `json:"value"`
}

// UnmarshalJSON drops null entries from "value", as Java's
// Filter.check() does after Gson decoding.
func (f *Filter) UnmarshalJSON(data []byte) error {
	fields, err := FieldsOf(data)
	if err != nil {
		return err
	}
	if fields == nil {
		return nil
	}
	f.Key = fields.String("key")
	f.Name = fields.String("name")
	f.Init = fields.String("init", "initValue")
	raw, ok := fields.Raw("value")
	if !ok {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	for _, item := range items {
		s := strings.TrimSpace(string(item))
		if s == "" || s == "null" {
			continue
		}
		v, err := decodeValue(item)
		if err != nil || v == nil {
			continue
		}
		f.Value = append(f.Value, v)
	}
	return nil
}

func decodeValue(data []byte) (*Value, error) {
	fields, err := FieldsOf(data)
	if err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, nil
	}
	return &Value{N: fields.String("n", "name"), V: fields.String("v", "value")}, nil
}

// GetName returns the display name, defaulting to the key.
func (f *Filter) GetName() string {
	if f.Name == "" {
		return ""
	}
	return f.Name
}

// Select marks the option whose value is v.
func (f *Filter) Select(v string) string {
	for _, item := range f.Value {
		item.Selected = item.V == v
	}
	return v
}

// Selected returns the value of the selected option, or Init when
// nothing is selected, which is what the Android UI sends.
func (f *Filter) Selected() string {
	for _, item := range f.Value {
		if item.Selected {
			return item.V
		}
	}
	return f.Init
}

// Class is one category of a site.
//
// Java: bean/Class.java
type Class struct {
	TypeID   string    `json:"type_id"`
	TypeName string    `json:"type_name"`
	TypeFlag string    `json:"type_flag"`
	Filters  []*Filter `json:"filters"`
	Land     *int      `json:"land"`
	Circle   *int      `json:"circle"`
	Ratio    *float64  `json:"ratio"`
	Selected bool      `json:"-"`
}

// UnmarshalJSON accepts both "type_id"/"type_name" and the shorter
// "id"/"name" used by some sources.
func (c *Class) UnmarshalJSON(data []byte) error {
	fields, err := FieldsOf(data)
	if err != nil {
		return err
	}
	if fields == nil {
		return nil
	}
	c.TypeID = fields.String("type_id", "id")
	c.TypeName = fields.String("type_name", "name")
	c.TypeFlag = fields.String("type_flag", "flag")
	c.Land = fields.IntPtr("land")
	c.Circle = fields.IntPtr("circle")
	c.Ratio = fields.FloatPtr("ratio")
	if raw, ok := fields.Raw("filters"); ok {
		if f, err := decodeFilterList(raw); err == nil {
			c.Filters = f
		}
	}
	return nil
}

// Filters decode the two shapes a "filters" member can take: an array of
// Filter, or an object keyed by filter key.
func decodeFilterList(raw json.RawMessage) ([]*Filter, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil, nil
	}
	switch s[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		out := make([]*Filter, 0, len(items))
		for _, item := range items {
			var f Filter
			if err := json.Unmarshal(item, &f); err != nil {
				continue
			}
			out = append(out, &f)
		}
		return out, nil
	case '{':
		return decodeFilterMap(raw)
	default:
		return nil, fmt.Errorf("model: unexpected filters shape %.10q", s)
	}
}

// decodeFilterMap handles "filters": {"area": {...}, "year": {...}} and
// "filters": {"area": [{...}], "year": [{...}]}, matching
// app/.../gson/FilterAdapter.java.
func decodeFilterMap(raw json.RawMessage) ([]*Filter, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	// Preserve declaration order as far as possible: JSON objects are
	// unordered, so sort by key for a stable UI.
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortStrings(keys)

	out := make([]*Filter, 0, len(keys))
	for _, k := range keys {
		v := strings.TrimSpace(string(m[k]))
		if v == "" || v == "null" {
			continue
		}
		switch v[0] {
		case '[':
			var items []json.RawMessage
			if err := json.Unmarshal(m[k], &items); err != nil {
				continue
			}
			for _, item := range items {
				var f Filter
				if err := json.Unmarshal(item, &f); err != nil {
					continue
				}
				if f.Key == "" {
					f.Key = k
				}
				out = append(out, &f)
			}
		case '{':
			var f Filter
			if err := json.Unmarshal(m[k], &f); err != nil {
				continue
			}
			if f.Key == "" {
				f.Key = k
			}
			out = append(out, &f)
		}
	}
	return out, nil
}

// Episode is one playable item inside a Flag.
//
// Java: bean/Episode.java
type Episode struct {
	Name     string `json:"name"`
	Desc     string `json:"desc"`
	URL      string `json:"url"`
	Number   int    `json:"number"`
	Index    int    `json:"index"`
	Selected bool   `json:"-"`
}

// UnmarshalJSON derives Number from Name the way Java's constructor does.
func (e *Episode) UnmarshalJSON(data []byte) error {
	fields, err := FieldsOf(data)
	if err != nil {
		return err
	}
	if fields == nil {
		return nil
	}
	e.Name = fields.String("name")
	e.Desc = fields.String("desc")
	e.URL = fields.String("url")
	e.Index = fields.Int("index")
	if n := fields.IntPtr("number"); n != nil {
		e.Number = *n
	} else {
		e.Number = FirstNumber(e.Name)
	}
	return nil
}

// Flag is one playback line ("线路") of a Vod.
//
// Java: bean/Flag.java
type Flag struct {
	Flag     string     `json:"flag"`
	Show     string     `json:"show"`
	URLs     string     `json:"urls"`
	Episodes []*Episode `json:"episodes"`
	Selected bool       `json:"-"`
	Position int        `json:"-"`
}

// NewFlag builds a flag with the Java defaults: position -1 and an empty
// episode list.
func NewFlag(flag string) *Flag {
	return &Flag{Flag: flag, Position: -1, Episodes: []*Episode{}}
}

// GetShow returns the display name, defaulting to the flag.
func (f *Flag) GetShow() string {
	if f.Show == "" {
		return f.GetFlag()
	}
	return f.Show
}

// GetFlag returns the flag name, or "".
func (f *Flag) GetFlag() string { return f.Flag }

// UnmarshalJSON decodes a flag and, when Episodes is empty but URLs is
// set, splits URLs into episodes as Java's setEpisodes does.
func (f *Flag) UnmarshalJSON(data []byte) error {
	fields, err := FieldsOf(data)
	if err != nil {
		return err
	}
	if fields == nil {
		return nil
	}
	f.Flag = fields.String("flag")
	f.Show = fields.String("show")
	f.URLs = fields.String("url", "urls")
	f.Position = -1

	if raw, ok := fields.Raw("episodes"); ok {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err == nil {
			for _, item := range items {
				var e Episode
				if err := json.Unmarshal(item, &e); err == nil {
					f.Episodes = append(f.Episodes, &e)
				}
			}
		}
	}
	if len(f.Episodes) == 0 && f.URLs != "" {
		f.SetEpisodes(f.URLs)
	}
	return nil
}

// SetEpisodes splits a "name$url#name$url" line into episodes. The name
// part may be missing, in which case a zero-padded ordinal is used, as
// Java's String.format("%02d", i+1) does.
func (f *Flag) SetEpisodes(urls string) {
	if urls == "" {
		return
	}
	parts := strings.Split(urls, "#")
	for i, part := range parts {
		number := fmt.Sprintf("%02d", i+1)
		name, url, hasName := strings.Cut(part, "$")
		var ep *Episode
		if hasName {
			if strings.TrimSpace(name) == "" {
				name = number
			}
			ep = NewEpisode(strings.TrimSpace(name), "", url)
		} else {
			ep = NewEpisode(number, "", part)
		}
		if !f.hasEpisode(ep) {
			f.Episodes = append(f.Episodes, ep)
		}
	}
}

func (f *Flag) hasEpisode(e *Episode) bool {
	for _, it := range f.Episodes {
		if it.URL == e.URL && it.Name == e.Name {
			return true
		}
	}
	return false
}

// NewEpisode builds an episode with the derived number.
func NewEpisode(name, desc, url string) *Episode {
	return &Episode{Name: name, Desc: desc, URL: url, Number: FirstNumber(name)}
}

// NewEpisodeAt is NewEpisode with an explicit index.
func NewEpisodeAt(name, desc, url string, index int) *Episode {
	e := NewEpisode(name, desc, url)
	e.Index = index
	return e
}

// FirstNumber returns the first decimal integer in s, or -1 when there is
// none. Java: com.fongmi.android.tv.utils.Util.getNumber.
func FirstNumber(s string) int {
	start := -1
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			start = i
			break
		}
	}
	if start < 0 {
		return -1
	}
	end := start
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n := 0
	for _, c := range s[start:end] {
		n = n*10 + int(c-'0')
		if n > 1<<30 {
			return -1
		}
	}
	return n
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
