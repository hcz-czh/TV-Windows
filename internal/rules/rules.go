// Package rules applies a subscription's "rules" to a URL.
//
// A rule pins the regexes the sniffer should treat as playback addresses and
// the ones it must exclude, scoped by host.
//
// Java: app/src/main/java/com/fongmi/android/tv/bean/Rule.java and
// app/src/main/java/com/fongmi/android/tv/utils/Sniffer.java
package rules

import (
	"net/url"
	"regexp"
	"strings"

	"tv-windows/internal/model"
)

// sniffer is Java's Sniffer.SNIFFER: the last-resort playback address test.
var sniffer = regexp.MustCompile(`(?i)https?://[^\s]{12,}\.(?:m3u8|mp4|mkv|flv|mp3|m4a|aac|mpd)|https?://.*?video/tos[^\s]*|rtmp:[^\s]+`)

// Set is a compiled rule list.
type Set struct {
	rules []*compiled
}

type compiled struct {
	rule    *model.Rule
	regex   []*regexp.Regexp
	exclude []*regexp.Regexp
	hosts   []string
}

// New compiles rules, dropping expressions Go's RE2 cannot handle the same
// way Java drops a PatternSyntaxException.
func New(items []*model.Rule) *Set {
	s := &Set{}
	for _, item := range items {
		if item == nil {
			continue
		}
		c := &compiled{
			rule:    item,
			regex:   compileAll(item.Regex),
			exclude: compileAll(item.Exclude),
			hosts:   item.Hosts,
		}
		s.rules = append(s.rules, c)
	}
	return s
}

func compileAll(expressions []string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, 0, len(expressions))
	for _, expression := range expressions {
		if expression == "" {
			continue
		}
		if re, err := regexp.Compile(expression); err == nil {
			out = append(out, re)
		}
	}
	return out
}

// Match returns the first rule whose hosts match the URL's host or the host
// inside its "url" query parameter, or nil.
func (s *Set) Match(rawURL string) *model.Rule {
	if s == nil || len(s.rules) == 0 {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return nil
	}
	hosts := u.Hostname() + "," + hostOf(u.Query().Get("url"))
	for _, c := range s.rules {
		for _, host := range c.hosts {
			if containOrMatch(hosts, host) {
				return c.rule
			}
		}
	}
	return nil
}

// IsVideoFormat reports whether a URL looks like a playable stream, applying
// the matching rule when one exists.
//
// Java: Sniffer.isVideoFormat(String).
func (s *Set) IsVideoFormat(rawURL string) bool {
	return isVideoFormat(rawURL, s.Match(rawURL))
}

// IsVideoFormat is the stateless form, used when a site has no rule.
func IsVideoFormat(rawURL string) bool { return isVideoFormat(rawURL, nil) }

func isVideoFormat(rawURL string, rule *model.Rule) bool {
	for _, exclude := range ruleSlice(rule, func(r *model.Rule) []string { return r.Exclude }) {
		if exclude != "" && strings.Contains(rawURL, exclude) {
			return false
		}
	}
	for _, expression := range ruleSlice(rule, func(r *model.Rule) []string { return r.Exclude }) {
		if re, err := regexp.Compile(expression); err == nil && re.MatchString(rawURL) {
			return false
		}
	}
	for _, needle := range ruleSlice(rule, func(r *model.Rule) []string { return r.Regex }) {
		if needle != "" && strings.Contains(rawURL, needle) {
			return true
		}
	}
	for _, expression := range ruleSlice(rule, func(r *model.Rule) []string { return r.Regex }) {
		if re, err := regexp.Compile(expression); err == nil && re.MatchString(rawURL) {
			return true
		}
	}
	path := stripQueryAndFragment(rawURL)
	if strings.Contains(rawURL, "url=http") || strings.Contains(rawURL, "v=http") || strings.Contains(path, ".html") {
		return false
	}
	return sniffer.MatchString(rawURL)
}

func ruleSlice(rule *model.Rule, pick func(*model.Rule) []string) []string {
	if rule == nil {
		return nil
	}
	return pick(rule)
}

func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// containOrMatch is Java's Util.containOrMatch: substring first, then a full
// regex match, failing closed on an invalid expression.
func containOrMatch(text, expression string) bool {
	if expression == "" {
		return false
	}
	if strings.Contains(text, expression) {
		return true
	}
	re, err := regexp.Compile("^(?:" + expression + ")$")
	if err != nil {
		return false
	}
	return re.MatchString(text)
}

// stripQueryAndFragment drops the query and fragment, keeping the path.
// Java: UriUtil.stripQueryAndFragment.
func stripQueryAndFragment(rawURL string) string {
	if i := strings.IndexAny(rawURL, "?#"); i >= 0 {
		return rawURL[:i]
	}
	return rawURL
}
