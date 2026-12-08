package model

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Site is one source in a subscription.
//
// Java: app/src/main/java/com/fongmi/android/tv/bean/Site.java
type Site struct {
	Key         string            `json:"key"`
	Name        string            `json:"name"`
	Lang        string            `json:"lang"`
	API         string            `json:"api"`
	Ext         string            `json:"ext"`
	Jar         string            `json:"jar"`
	Click       string            `json:"click"`
	PlayURL     string            `json:"playUrl"`
	Type        int               `json:"type"`
	Hide        int               `json:"hide"`
	Indexs      int               `json:"indexs"`
	Timeout     int               `json:"timeout"`
	Searchable  int               `json:"searchable"`
	Changeable  int               `json:"changeable"`
	QuickSearch int               `json:"quickSearch"`
	Danmaku     int               `json:"danmaku"`
	Categories  []string          `json:"categories"`
	Header      map[string]string `json:"header"`
	Style       *Style            `json:"style"`
}

// UnmarshalJSON applies the Android defaults: Searchable, Changeable,
// QuickSearch and Danmaku are 1 when absent, and Ext accepts an object or
// array by keeping its compact JSON text.
func (s *Site) UnmarshalJSON(data []byte) error {
	f, err := FieldsOf(data)
	if err != nil {
		return err
	}
	if f == nil {
		return nil
	}
	s.Key = f.String("key")
	s.Name = f.String("name")
	s.Lang = f.String("lang")
	s.API = f.String("api")
	s.Ext = strings.TrimSpace(f.String("ext"))
	s.Jar = f.String("jar")
	s.Click = f.String("click")
	s.PlayURL = f.String("playUrl")
	s.Type = f.Int("type")
	s.Hide = f.Int("hide")
	s.Indexs = f.Int("indexs", "index")
	s.Timeout = f.Int("timeout")
	s.Searchable = defaultOne(f.IntPtr("searchable"))
	s.Changeable = defaultOne(f.IntPtr("changeable"))
	s.QuickSearch = defaultOne(f.IntPtr("quickSearch"))
	s.Danmaku = defaultOne(f.IntPtr("danmaku"))
	s.Categories = f.StringSlice("categories")
	s.Header = f.StringMap("header")
	if raw := f.Object("style"); raw != nil {
		var st Style
		if err := json.Unmarshal(raw, &st); err == nil {
			s.Style = &st
		}
	}
	return nil
}

func defaultOne(p *int) int {
	if p == nil {
		return 1
	}
	return *p
}

// Sync copies the user's per-site settings from a previously saved site.
// Only flags the subscription leaves at their default are taken over, so a
// source cannot re-enable a site the user hid but can honour a hidden flag.
//
// Java: Site.sync() uses Math.max(1, item.x) so the stored value is at
// least 1.
func (s *Site) Sync(saved *Site) *Site {
	if s == nil || saved == nil {
		return s
	}
	if s.Changeable != 0 {
		s.Changeable = maxInt(1, saved.Changeable)
	}
	if s.Searchable != 0 {
		s.Searchable = maxInt(1, saved.Searchable)
	}
	return s
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Normalize fills in the values the protocol leaves implicit. Jar is the
// subscription's shared spider when the site does not name its own.
func (s *Site) Normalize(spider string) {
	if s.Jar == "" {
		s.Jar = spider
	}
	if s.Searchable == 0 {
		s.Searchable = 1
	}
	if s.Changeable == 0 {
		s.Changeable = 1
	}
	if s.QuickSearch == 0 {
		s.QuickSearch = 1
	}
	if s.Danmaku == 0 {
		s.Danmaku = 1
	}
}

// IsSearchable reports whether aggregate search should query this site.
func (s *Site) IsSearchable() bool { return s.Searchable == 1 }

// IsChangeable reports whether the user may switch to this site.
func (s *Site) IsChangeable() bool { return s.Changeable == 1 }

// IsQuickSearch reports whether the site participates in quick search.
func (s *Site) IsQuickSearch() bool { return s.QuickSearch == 1 }

// IsHide reports whether the site is hidden from the home page.
func (s *Site) IsHide() bool { return s.Hide == 1 }

// IsIndex reports whether the site appears in the home tab bar.
func (s *Site) IsIndex() bool { return s.Indexs == 1 }

// IsEmpty reports whether neither key nor name is set, which is how a
// failed decode is detected.
func (s *Site) IsEmpty() bool { return s.Key == "" && s.Name == "" }

// TimeoutMillis converts the protocol's seconds to the milliseconds the
// HTTP layer uses, defaulting to 1s for portability. Java returns
// Constant.TIMEOUT_PLAY for an absent value, which callers override.
func (s *Site) TimeoutMillis() int64 {
	if s.Timeout <= 0 {
		return 1000
	}
	return int64(s.Timeout) * 1000
}

// FindSite returns the site with key, or nil.
func FindSite(sites []*Site, key string) *Site {
	for _, s := range sites {
		if s.Key == key {
			return s
		}
	}
	return nil
}

// Parse is a web-page player used when a play URL is a page instead of a
// stream.
//
// Java: bean/Parse.java (not in the Android bean directory above, but the
// config member is the same shape).
type Parse struct {
	Name string    `json:"name"`
	Type int       `json:"type"`
	URL  string    `json:"url"`
	Ext  *ParseExt `json:"ext"`
}

// ParseExt carries the optional "flag" list and "header" used by the
// page player.
type ParseExt struct {
	Flag   []string          `json:"flag"`
	Header map[string]string `json:"header"`
}

// UnmarshalJSON accepts ext as an object or a JSON string.
func (e *ParseExt) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		return nil
	}
	if s[0] == '"' {
		var inner string
		if err := json.Unmarshal(data, &inner); err != nil {
			return err
		}
		s = strings.TrimSpace(inner)
		if s == "" || s == "null" {
			return nil
		}
	}
	f, err := FieldsOf([]byte(s))
	if err != nil || f == nil {
		return nil
	}
	e.Flag = f.StringSlice("flag")
	e.Header = f.StringMap("header")
	return nil
}

// GodName is the label of the built-in page player in the zh-CN UI.
const GodName = "超级解析"

// God is the built-in page player, Java's Parse.God(). The subscription
// prepends it to the parse list so a page URL always has a fallback.
func God() *Parse { return &Parse{Type: 4, Name: GodName} }

// GetName returns the parse name, or "".
func (p *Parse) GetName() string {
	if p == nil {
		return ""
	}
	return p.Name
}

// GetType returns the parse type, which only distinguishes the built-in
// player (4) from a configured one (0).
func (p *Parse) GetType() int {
	if p == nil {
		return 0
	}
	return p.Type
}

// Flags returns the stream flags the parse claims to handle.
func (p *Parse) Flags() []string {
	if p == nil || p.Ext == nil {
		return nil
	}
	return p.Ext.Flag
}

// Header returns the header map the parse needs.
func (p *Parse) Header() map[string]string {
	if p == nil || p.Ext == nil {
		return nil
	}
	return p.Ext.Header
}

// Rule is a source patching rule from a subscription's "rules" array.
//
// Java: app/src/main/java/com/fongmi/android/tv/bean/Rule.java
type Rule struct {
	Name    string   `json:"name"`
	Hosts   []string `json:"hosts"`
	Regex   []string `json:"regex"`
	Script  []string `json:"script"`
	Click   []string `json:"click"`
	Exclude []string `json:"exclude"`
}

// GetName returns the rule name, or "".
func (r *Rule) GetName() string {
	if r == nil {
		return ""
	}
	return r.Name
}

// Depot is one entry of the subscription chain.
//
// Java: bean/Depot.java
type Depot struct {
	URL  string `json:"url"`
	Name string `json:"name"`
}

// GetName falls back to the URL, matching Depot.getName().
func (d *Depot) GetName() string {
	if d == nil || d.Name == "" {
		if d == nil {
			return ""
		}
		return d.URL
	}
	return d.Name
}

// GetURL returns the depot URL, or "".
func (d *Depot) GetURL() string {
	if d == nil {
		return ""
	}
	return d.URL
}

// padNumber renders a channel number as three digits, the protocol's
// format.
func padNumber(n int) string { return fmt.Sprintf("%03d", n) }

var timeshiftTimePattern = regexp.MustCompile(`(?i)\{time\}|%7Btime%7D`)

// int64String avoids pulling strconv into live.go's call sites.
func int64String(v int64) string { return strconv.FormatInt(v, 10) }
