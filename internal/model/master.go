package model

import (
	"encoding/json"
	"strings"
)

// Vod is a video entry: a search hit, a category row, or a detail record.
//
// Java: app/src/main/java/com/fongmi/android/tv/bean/Vod.java
type Vod struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	Pic      string            `json:"pic"`
	Note     string            `json:"note"`
	Year     string            `json:"year"`
	Area     string            `json:"area"`
	Director string            `json:"director"`
	Actor    string            `json:"actor"`
	Des      string            `json:"des"`
	Tag      string            `json:"tag"`
	Cate     *Cate             `json:"cate"`
	Style    *Style            `json:"style"`
	Land     *int              `json:"land"`
	Circle   *int              `json:"circle"`
	Ratio    *float64          `json:"ratio"`
	Flags    []*Flag           `json:"flags"`
	Header   map[string]string `json:"header"`

	// PlayFrom / PlayURL are the raw "$$$"-separated columns.
	PlayFrom string `json:"playFrom"`
	PlayURL  string `json:"playUrl"`
	PlayID   string `json:"playId"`
	Action   string `json:"action"`

	// Site is filled in by the caller that produced this Vod.
	Site *Site `json:"-"`
}

// UnmarshalJSON accepts the Apple CMS snake_case names, the short XML
// names, and camelCase.
func (v *Vod) UnmarshalJSON(data []byte) error {
	f, err := FieldsOf(data)
	if err != nil {
		return err
	}
	if f == nil {
		return nil
	}
	v.ID = f.String("vod_id", "id")
	v.Name = f.String("vod_name", "name")
	v.Type = f.String("type_name", "type")
	v.Pic = f.String("vod_pic", "pic")
	v.Note = f.String("vod_remarks", "note", "remarks")
	v.Year = f.String("vod_year", "year")
	v.Area = f.String("vod_area", "area")
	v.Director = f.String("vod_director", "director")
	v.Actor = f.String("vod_actor", "actor")
	v.Des = f.String("vod_content", "des", "content")
	v.Tag = f.String("vod_tag", "tag")
	v.PlayFrom = f.String("vod_play_from", "playFrom")
	v.PlayURL = f.String("vod_play_url", "playUrl")
	v.PlayID = f.String("vod_play_id", "playId")
	v.Action = f.String("action")
	v.Header = f.StringMap("header")
	v.Land = f.IntPtr("land")
	v.Circle = f.IntPtr("circle")
	v.Ratio = f.FloatPtr("ratio")

	if raw := f.Object("cate"); raw != nil {
		var c Cate
		if err := json.Unmarshal(raw, &c); err == nil {
			v.Cate = &c
		}
	}
	if raw := f.Object("style"); raw != nil {
		var s Style
		if err := json.Unmarshal(raw, &s); err == nil {
			v.Style = &s
		}
	}
	if raw, ok := f.Raw("dl", "flags"); ok {
		v.Flags = decodeFlagList(raw)
	} else if raw, ok := f.Raw("vod_flags"); ok {
		v.Flags = decodeFlagList(raw)
	}
	return nil
}

// decodeFlagList decodes the several flag shapes: an array of Flag
// objects, and (from XML) an array of {"flag": "...", "#text": "..."}.
func decodeFlagList(raw json.RawMessage) []*Flag {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil
	}
	if s[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make([]*Flag, 0, len(items))
	for _, item := range items {
		var f Flag
		if err := json.Unmarshal(item, &f); err != nil {
			continue
		}
		out = append(out, &f)
	}
	return out
}

// GetName returns the display name with HTML entities decoded, as Java's
// Html.fromHtml(...).toString() does.
func (v *Vod) GetName() string {
	return strings.TrimSpace(htmlText(v.Name))
}

// GetID returns the trimmed id.
func (v *Vod) GetID() string { return strings.TrimSpace(v.ID) }

// Prepare fills Flags from PlayFrom/PlayURL when the source used the
// column form instead of the object form.
//
// Java: Vod.setFlags()
func (v *Vod) Prepare() {
	playURLs := strings.Split(v.PlayURL, "$$$")
	playFlags := strings.Split(v.PlayFrom, "$$$")

	if len(v.Flags) > 0 {
		for _, f := range v.Flags {
			if len(f.Episodes) == 0 {
				f.SetEpisodes(f.URLs)
			}
		}
		return
	}

	for i := range playFlags {
		name := strings.TrimSpace(playFlags[i])
		if name == "" || i >= len(playURLs) || playURLs[i] == "" {
			continue
		}
		f := NewFlag(name)
		f.SetEpisodes(playURLs[i])
		v.Flags = append(v.Flags, f)
	}
}

// CleanName strips HTML tags and decodes entities in a title a source
// supplied outside the Vod decoder, such as a site or live source name.
func CleanName(text string) string {
	return strings.TrimSpace(htmlText(text))
}

// CleanText strips the HTML from a longer text, a description or a plot
// summary, keeping its paragraph breaks.
//
// It is CleanName without the trim on each word: a summary is prose, and
// collapsing its line breaks into one paragraph is worse than an empty
// line between two of them.
func CleanText(text string) string {
	stripped := htmlText(text)
	lines := strings.Split(stripped, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// htmlText strips the small set of HTML tags sources put in names and
// decodes the entities Android's Html.fromHtml understands.
func htmlText(s string) string {
	if !strings.ContainsAny(s, "<&") {
		return s
	}
	replaced := strings.NewReplacer(
		"<br>", "\n", "<br/>", "\n", "<br />", "\n",
		"</p>", "\n", "<p>", "",
		"<b>", "", "</b>", "", "<i>", "", "</i>", "",
		"&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">",
		"&quot;", `"`, "&#39;", "'", "&apos;", "'", "&hellip;", "…",
		"&mdash;", "—", "&ndash;", "–", "&middot;", "·",
	).Replace(s)
	return stripTags(replaced)
}

// stripTags removes any remaining <...> run.
func stripTags(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
}
