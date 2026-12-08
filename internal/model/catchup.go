package model

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Catchup describes how a live channel replays past broadcasts.
//
// Java: app/src/main/java/com/fongmi/android/tv/bean/Catchup.java
type Catchup struct {
	Type    string `json:"type"`
	Days    string `json:"days"`
	Regex   string `json:"regex"`
	Source  string `json:"source"`
	Replace string `json:"replace"`
}

var (
	catchupTokenPattern = regexp.MustCompile(`(\$?\{[^}]*\})`)
	catchupTagPattern   = regexp.MustCompile(`\{([^}]+)\}`)
)

// CatchupPLTV is the preset for the IPTV operators whose archive lives
// behind /PLTV/ with a playseek query.
func CatchupPLTV() *Catchup {
	return &Catchup{
		Days:    "7",
		Type:    "append",
		Regex:   "/PLTV/",
		Replace: "/PLTV/,/TVOD/",
		Source:  "?playseek=${(b)yyyyMMddHHmmss}-${(e)yyyyMMddHHmmss}",
	}
}

// Empty reports whether the catchup carries no playable source. Java only
// looks at Source, so a catchup with a regex but no source is still empty.
func (c *Catchup) Empty() bool {
	if c == nil {
		return true
	}
	return strings.TrimSpace(c.Source) == ""
}

// Decides picks the first catchup that has a source, or nil.
func CatchupDecide(major, minor *Catchup) *Catchup {
	if !major.Empty() {
		return major
	}
	if !minor.Empty() {
		return minor
	}
	return nil
}

// Match reports whether the channel URL is covered by the regex.
func (c *Catchup) Match(url string) bool {
	if c == nil || c.Regex == "" {
		return false
	}
	if strings.Contains(url, c.Regex) {
		return true
	}
	re, err := regexp.Compile(c.Regex)
	if err != nil {
		return false
	}
	return re.MatchString(url)
}

func (c *Catchup) isDefault() bool { return c != nil && c.Type == "default" }

// append attaches the source to the (possibly rewritten) URL.
func (c *Catchup) appendURL(url, result string) string {
	if c != nil && c.Replace != "" {
		if parts := strings.SplitN(c.Replace, ",", 2); len(parts) == 2 {
			if re, err := regexp.Compile(parts[0]); err == nil {
				url = re.ReplaceAllString(url, parts[1])
			}
		}
	}
	// A URL that already has a query needs '&' instead of '?'.
	if i := strings.IndexByte(url, '?'); i >= 0 && i < len(url)-1 {
		result = strings.Replace(result, "?", "&", 1)
	}
	return url + result
}

// Format expands the catchup tokens for the given broadcast window.
func (c *Catchup) Format(url string, start, end time.Time, loc *time.Location) string {
	if c == nil {
		return url
	}
	result := c.Source
	for _, token := range catchupTokenPattern.FindAllString(result, -1) {
		result = strings.Replace(result, token, c.formatToken(token, start, end, loc), 1)
	}
	if c.isDefault() {
		return result
	}
	return c.appendURL(url, result)
}

func (c *Catchup) formatToken(group string, start, end time.Time, loc *time.Location) string {
	m := catchupTagPattern.FindStringSubmatch(group)
	if m == nil {
		return ""
	}
	tag := m[1]
	paren := strings.IndexByte(tag, ')')
	if strings.HasPrefix(tag, "(b") && paren >= 0 {
		return formatCatchupTime(start, tag[paren+1:], loc)
	}
	if strings.HasPrefix(tag, "(e") && paren >= 0 {
		return formatCatchupTime(end, tag[paren+1:], loc)
	}
	if strings.HasPrefix(tag, "utcend:") {
		return strconv.FormatInt(end.Unix(), 10)
	}
	if strings.HasPrefix(tag, "utc:") {
		return strconv.FormatInt(start.Unix(), 10)
	}
	return ""
}

// formatCatchupTime renders a moment with a Java DateTimeFormatter pattern.
// The trailing "|UTC" suffix forces UTC, and the literal "timestamp" is the
// protocol's shorthand for seconds since the epoch.
func formatCatchupTime(t time.Time, pattern string, loc *time.Location) string {
	utc := strings.HasSuffix(pattern, "|UTC")
	if utc {
		pattern = strings.TrimSuffix(pattern, "|UTC")
	}
	if pattern == "timestamp" {
		return strconv.FormatInt(t.Unix(), 10)
	}
	zone := loc
	if utc || zone == nil {
		zone = time.UTC
	}
	return goTimeFormat(t.In(zone), pattern)
}

// goTimeFormat converts the Java pattern to Go's reference layout. Only the
// tokens live channels actually use are translated; anything else is copied
// through as a literal.
func goTimeFormat(t time.Time, java string) string {
	var b strings.Builder
	for i := 0; i < len(java); {
		switch {
		case strings.HasPrefix(java[i:], "yyyy"):
			b.WriteString("2006")
			i += 4
		case strings.HasPrefix(java[i:], "MM"):
			b.WriteString("01")
			i += 2
		case strings.HasPrefix(java[i:], "dd"):
			b.WriteString("02")
			i += 2
		case strings.HasPrefix(java[i:], "HH"):
			b.WriteString("15")
			i += 2
		case strings.HasPrefix(java[i:], "mm"):
			b.WriteString("04")
			i += 2
		case strings.HasPrefix(java[i:], "ss"):
			b.WriteString("05")
			i += 2
		case strings.HasPrefix(java[i:], "yy"):
			b.WriteString("06")
			i += 2
		default:
			b.WriteByte(java[i])
			i++
		}
	}
	return t.Format(b.String())
}

// UnmarshalJSON accepts the string form used by M3U attributes, where all
// catchup fields arrive as one "|"-separated list, as well as the object
// form used by JSON sources.
func (c *Catchup) UnmarshalJSON(data []byte) error {
	f, err := FieldsOf(data)
	if err != nil {
		return err
	}
	if f == nil {
		return nil
	}
	c.Type = f.String("type")
	c.Days = f.String("days")
	c.Regex = f.String("regex")
	c.Source = f.String("source")
	c.Replace = f.String("replace")
	return nil
}
