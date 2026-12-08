package model

import (
	"encoding/json"
	"fmt"
	"strings"
)

// URL is the playable target of a Detail result. It appears in three
// shapes in the protocol:
//
//	"url": "https://..."
//	"url": ["线路1", "https://...", "线路2", "https://..."]
//	"url": {"values": [{"n": "线路1", "v": "https://..."}], "position": 0}
//
// Java: bean/Url.java + app/.../gson/UrlAdapter.java
type URL struct {
	Values   []*URLValue `json:"values"`
	Position int         `json:"position"`
}

// URLValue is one named target.
type URLValue struct {
	N string `json:"n"`
	V string `json:"v"`
}

// UnmarshalJSON accepts all three shapes.
func (u *URL) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		return nil
	}
	switch s[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		for i := 0; i+1 < len(items); i += 2 {
			u.Values = append(u.Values, &URLValue{
				N: asString(items[i]),
				V: asString(items[i+1]),
			})
		}
		return nil
	case '{':
		f, err := FieldsOf(data)
		if err != nil {
			return err
		}
		if f == nil {
			return nil
		}
		u.Position = f.Int("position")
		if raw, ok := f.Raw("values"); ok {
			var items []json.RawMessage
			if err := json.Unmarshal(raw, &items); err == nil {
				for _, item := range items {
					v, err := decodeValue(item)
					if err != nil || v == nil {
						continue
					}
					u.Values = append(u.Values, &URLValue{N: v.N, V: v.V})
				}
			}
		}
		return nil
	default:
		u.Values = append(u.Values, &URLValue{V: asString(data)})
		return nil
	}
}

// NewURL builds a URL holding a single unnamed target.
func NewURL(v string) *URL {
	u := &URL{}
	u.Add(v)
	return u
}

// Len returns the number of targets.
func (u *URL) Len() int {
	if u == nil {
		return 0
	}
	return len(u.Values)
}

// V returns the value at position, or "" when out of range.
func (u *URL) V(position int) string {
	if u == nil || position < 0 || position >= len(u.Values) {
		return ""
	}
	return u.Values[position].V
}

// N returns the name at position, or "" when out of range.
func (u *URL) N(position int) string {
	if u == nil || position < 0 || position >= len(u.Values) {
		return ""
	}
	return u.Values[position].N
}

// Current returns the value at Position.
func (u *URL) Current() string { return u.V(u.Position) }

// Add appends a target.
func (u *URL) Add(v string) *URL {
	u.Values = append(u.Values, &URLValue{V: v})
	return u
}

// AddNamed appends a named target.
func (u *URL) AddNamed(n, v string) *URL {
	u.Values = append(u.Values, &URLValue{N: n, V: v})
	return u
}

// Set moves the current position, clamped to the last target.
// Java: Url.set(int), which uses Math.min so an out-of-range index falls
// back to the last entry rather than failing.
func (u *URL) Set(position int) *URL {
	if u == nil {
		return nil
	}
	last := len(u.Values) - 1
	if position > last {
		position = last
	}
	if position < 0 {
		position = 0
	}
	u.Position = position
	return u
}

// Replace sets the target at the current position, appending when empty.
// Java: Url.replace(String).
func (u *URL) Replace(v string) *URL {
	if u == nil {
		return nil
	}
	if len(u.Values) == 0 {
		return u.Add(v)
	}
	u.Values[u.Position].V = v
	return u
}

// IsEmpty reports whether there is no usable target.
// Java: Url.isEmpty().
func (u *URL) IsEmpty() bool {
	return u.Len() == 0 || strings.TrimSpace(u.Current()) == ""
}

// Result is one response from a spider call.
//
// Java: app/src/main/java/com/fongmi/android/tv/bean/Result.java
type Result struct {
	Types     []*Class             `json:"class"`
	List      []*Vod               `json:"list"`
	Filters   map[string][]*Filter `json:"filters"`
	URL       *URL                 `json:"url"`
	Header    map[string]string    `json:"header"`
	Msg       string               `json:"msg"`
	Web       *Web                 `json:"web"`
	Danmaku   []*Danmaku           `json:"danmaku"`
	Subs      []*Sub               `json:"subs"`
	PlayURL   string               `json:"playUrl"`
	Artwork   string               `json:"artwork"`
	JxFrom    string               `json:"jxFrom"`
	Flag      string               `json:"flag"`
	Desc      string               `json:"desc"`
	Format    string               `json:"format"`
	Click     string               `json:"click"`
	Key       string               `json:"key"`
	Position  *int64               `json:"position"`
	PageCount *int64               `json:"pagecount"`
	Parse     *int                 `json:"parse"`
	Code      *int                 `json:"code"`
	Jx        *int                 `json:"jx"`
	Format2   string               `json:"-"`
}

// Empty returns a result that carries nothing, used as a safe default.
func Empty() *Result { return &Result{} }

// Error builds a result whose Msg explains the failure.
func Error(msg string) *Result { return &Result{Msg: msg} }

// UnmarshalJSON decodes a result, normalising the several spellings the
// protocol uses.
func (r *Result) UnmarshalJSON(data []byte) error {
	f, err := FieldsOf(data)
	if err != nil {
		return err
	}
	if f == nil {
		return nil
	}

	if raw, ok := f.Raw("class", "types"); ok {
		r.Types = decodeClassList(raw)
	}
	if raw, ok := f.Raw("list", "videos"); ok {
		r.List = decodeVodList(raw)
	}
	if raw, ok := f.Raw("filters"); ok {
		r.Filters = decodeFiltersMap(raw)
	}
	if raw, ok := f.Raw("url"); ok {
		var u URL
		if err := json.Unmarshal(raw, &u); err == nil {
			r.URL = &u
		}
	}
	r.Header = f.StringMap("header")
	r.Msg = f.String("msg")
	r.PlayURL = f.String("playUrl")
	r.Artwork = f.String("artwork")
	r.JxFrom = f.String("jxFrom")
	r.Flag = f.String("flag")
	r.Desc = f.String("desc")
	r.Format = f.String("format")
	r.Click = f.String("click")
	r.Key = f.String("key")
	r.Position = int64Ptr(f.IntPtr("position"))
	r.PageCount = int64Ptr(f.IntPtr("pagecount"))
	r.Parse = f.IntPtr("parse")
	r.Code = f.IntPtr("code")
	r.Jx = f.IntPtr("jx")

	if raw := f.Object("web"); raw != nil {
		var w Web
		if err := json.Unmarshal(raw, &w); err == nil {
			r.Web = &w
		}
	}
	if raw, ok := f.Raw("danmaku"); ok {
		r.Danmaku = decodeDanmakuList(raw)
	}
	if raw, ok := f.Raw("subs"); ok {
		r.Subs = decodeSubList(raw)
	}
	return nil
}

func int64Ptr(p *int) *int64 {
	if p == nil {
		return nil
	}
	v := int64(*p)
	return &v
}

func decodeClassList(raw json.RawMessage) []*Class {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make([]*Class, 0, len(items))
	for _, item := range items {
		var c Class
		if err := json.Unmarshal(item, &c); err != nil {
			continue
		}
		out = append(out, &c)
	}
	return out
}

func decodeVodList(raw json.RawMessage) []*Vod {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make([]*Vod, 0, len(items))
	for _, item := range items {
		var v Vod
		if err := json.Unmarshal(item, &v); err != nil {
			continue
		}
		out = append(out, &v)
	}
	return out
}

// decodeFiltersMap decodes the top-level "filters" object, which maps a
// category id to its filter list.
func decodeFiltersMap(raw json.RawMessage) map[string][]*Filter {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	out := make(map[string][]*Filter, len(m))
	for k, v := range m {
		items, err := decodeFilterList(v)
		if err != nil {
			continue
		}
		out[k] = items
	}
	return out
}

// Web describes a page the built-in browser player should open.
type Web struct {
	URL       string            `json:"url"`
	UserAgent string            `json:"userAgent"`
	Header    map[string]string `json:"header"`
	Referer   string            `json:"referer"`
	Origin    string            `json:"origin"`
}

// Sub is one subtitle track.
type Sub struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Lang string `json:"lang"`
}

// Danmaku is one comment, kept loose because sources vary widely.
type Danmaku struct {
	Time   float64 `json:"time"`
	Type   int     `json:"type"`
	Color  string  `json:"color"`
	Author string  `json:"author"`
	Text   string  `json:"text"`
}

func decodeDanmakuList(raw json.RawMessage) []*Danmaku {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make([]*Danmaku, 0, len(items))
	for _, item := range items {
		f, err := FieldsOf(item)
		if err != nil || f == nil {
			continue
		}
		d := &Danmaku{
			Type:   f.Int("type"),
			Color:  f.String("color"),
			Author: f.String("author"),
			Text:   f.String("text", "content", "m"),
		}
		if t := f.FloatPtr("time", "t"); t != nil {
			d.Time = *t
		}
		out = append(out, d)
	}
	return out
}

func decodeSubList(raw json.RawMessage) []*Sub {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make([]*Sub, 0, len(items))
	for _, item := range items {
		f, err := FieldsOf(item)
		if err != nil || f == nil {
			continue
		}
		out = append(out, &Sub{URL: f.String("url"), Name: f.String("name"), Lang: f.String("lang")})
	}
	return out
}

// DecodeJSON decodes a spider response body.
func DecodeJSON(body []byte) (*Result, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return Empty(), nil
	}
	var r Result
	if err := json.Unmarshal([]byte(trimmed), &r); err != nil {
		return nil, fmt.Errorf("model: decode result: %w", err)
	}
	return &r, nil
}

// DecodeJSONArray decodes a bare array of Vod, which some spiders return
// for SearchContent and CategoryContent.
func DecodeJSONArray(body []byte) ([]*Vod, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return nil, nil
	}
	if trimmed[0] != '[' {
		return nil, fmt.Errorf("model: expected a JSON array, got %.20q", trimmed)
	}
	return decodeVodList([]byte(trimmed)), nil
}

// Decode decodes by the spider's type: 0 is XML, anything else is JSON,
// matching how catvod picks a parser.
func Decode(typ int, body []byte) (*Result, error) {
	if typ == 0 {
		return DecodeXML(body)
	}
	return DecodeJSON(body)
}

// PageCountInt returns the page count, or 0.
func (r *Result) PageCountInt() int {
	if r == nil || r.PageCount == nil {
		return 0
	}
	return int(*r.PageCount)
}

// PositionInt returns the resume position, or 0.
func (r *Result) PositionInt() int64 {
	if r == nil || r.Position == nil {
		return 0
	}
	return *r.Position
}

// IsEmpty reports whether the result carries no content at all.
func (r *Result) IsEmpty() bool {
	if r == nil {
		return true
	}
	return len(r.List) == 0 && len(r.Types) == 0 && r.URL.Len() == 0 && r.Msg == "" && r.Web == nil
}

// FirstVod returns the first entry of the list, or nil. Java's Result.getVod
// returns a fresh Vod instead; a nil here makes the "no list" case explicit.
func (r *Result) FirstVod() *Vod {
	if r == nil || len(r.List) == 0 {
		return nil
	}
	return r.List[0]
}

// Clear drops the list, which fetchPic does when no pic can be filled.
// Java: Result.clear.
func (r *Result) Clear() *Result {
	if r == nil {
		return nil
	}
	r.List = nil
	return r
}
