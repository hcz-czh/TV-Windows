// Package live parses live TV sources into the model types.
//
// The playlist side of the protocol has two shapes: M3U (the usual
// #EXTM3U/#EXTINF/#EXTGRP layout) and the plain "名称,地址" TXT lists that
// Chinese IPTV providers ship. Both carry per-line settings (UA, referer,
// DRM licence) that apply to the URLs that follow them, so parsing is a
// small state machine.
package live

import (
	"encoding/json"
	"regexp"
	"strings"

	"tv-windows/internal/model"
)

// isM3U reports whether the body is an M3U playlist. Java expresses this as
// the negative lookahead `^(?!.*#genre#).*#EXTM3U.*`, which RE2 does not
// support, so the two conditions are checked separately.
func isM3U(text string) bool {
	return strings.Contains(text, "#EXTM3U") && !strings.Contains(text, "#genre#")
}

var (
	attrHTTPUserAgent  = regexp.MustCompile(`.*http-user-agent="(.?|.+?)".*`)
	attrCatchupReplace = regexp.MustCompile(`.*catchup-replace="(.?|.+?)".*`)
	attrCatchupSource  = regexp.MustCompile(`.*catchup-source="(.?|.+?)".*`)
	attrCatchup        = regexp.MustCompile(`.*catchup="(.?|.+?)".*`)
	attrTvgChno        = regexp.MustCompile(`.*tvg-chno="(.?|.+?)".*`)
	attrTvgLogo        = regexp.MustCompile(`.*tvg-logo="(.?|.+?)".*`)
	attrTvgName        = regexp.MustCompile(`.*tvg-name="(.?|.+?)".*`)
	attrTvgURL         = regexp.MustCompile(`.*tvg-url="(.?|.+?)".*`)
	attrTvgID          = regexp.MustCompile(`.*tvg-id="(.?|.+?)".*`)
	attrURLTvg         = regexp.MustCompile(`.*url-tvg="(.?|.+?)".*`)
	attrGroupTitle     = regexp.MustCompile(`.*group-title="(.?|.+?)".*`)
	attrName           = regexp.MustCompile(`.*,(.+?)$`)
)

// extract returns the first capture of pattern, trimmed, or "".
func extract(line string, pattern *regexp.Regexp) string {
	m := pattern.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// extractAny finds the first space separated token containing one of the
// keywords and returns the part after '=' with quotes removed. It is the
// fallback for #EXTM3U headers written without the usual quoting.
func extractAny(line string, keywords ...string) string {
	for _, field := range strings.Fields(line) {
		for _, kw := range keywords {
			if strings.Contains(field, kw) {
				parts := strings.SplitN(field, "=", 2)
				if len(parts) < 2 {
					return ""
				}
				return strings.ReplaceAll(parts[1], `"`, "")
			}
		}
	}
	return ""
}

// Parse fills live.Groups from the source text. It returns the error from an
// unreadable playlist and leaves already-parsed groups untouched, matching
// the Android behaviour of being idempotent.
func Parse(src *model.Live, text string) {
	if len(src.GetGroups()) > 0 {
		return
	}
	Text(src, text)
}

// Text parses playlist text, choosing M3U or TXT by sniffing the body.
func Text(src *model.Live, text string) {
	if len(src.GetGroups()) > 0 {
		return
	}
	if isM3U(text) {
		parseM3U(src, text)
	} else {
		parseTXT(src, text)
	}
	apply(src)
}

// JSON parses the JSON array of groups some spider-backed sources return.
func JSON(src *model.Live, text string) {
	if len(src.GetGroups()) > 0 {
		return
	}
	var groups []*model.Group
	if err := json.Unmarshal([]byte(text), &groups); err != nil {
		return
	}
	src.Groups = groups
	apply(src)
}

// apply numbers the channels that have no explicit number and pushes the
// source level defaults down.
func apply(src *model.Live) {
	number := 0
	for _, group := range src.GetGroups() {
		for _, channel := range group.Channels {
			if channel.Number == "" {
				number++
				channel.SetNumber(number)
			}
			channel.Group = group
			channel.Live(src)
		}
	}
}

func normalizeNewlines(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "")
}

func parseM3U(src *model.Live, text string) {
	setting := &settingState{}
	catchup := &model.Catchup{}
	channel := model.NewChannel("")
	text = normalizeNewlines(text)

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case setting.find(line):
			setting.check(line)
		case strings.HasPrefix(strings.TrimSpace(line), "#EXTM3U"):
			catchup.Type = extract(line, attrCatchup)
			catchup.Source = extract(line, attrCatchupSource)
			catchup.Replace = extract(line, attrCatchupReplace)
			if src.Epg == "" {
				src.Epg = strings.ReplaceAll(extract(line, attrTvgURL), `"`, "")
			}
			if src.Epg == "" {
				src.Epg = strings.ReplaceAll(extract(line, attrURLTvg), `"`, "")
			}
			if src.Epg == "" {
				src.Epg = extractAny(line, "tvg-url=", "url-tvg=")
			}
		case strings.HasPrefix(strings.TrimSpace(line), "#EXTINF:"):
			group := src.FindGroup(model.NewGroup(extract(line, attrGroupTitle), src.Pass))
			channel = group.FindChannel(model.NewChannel(extract(line, attrName)))
			channel.UA = extract(line, attrHTTPUserAgent)
			channel.TvgName = extract(line, attrTvgName)
			channel.Number = extract(line, attrTvgChno)
			channel.Logo = extract(line, attrTvgLogo)
			channel.TvgID = extract(line, attrTvgID)
			unknown := &model.Catchup{
				Type:    extract(line, attrCatchup),
				Source:  extract(line, attrCatchupSource),
				Replace: extract(line, attrCatchupReplace),
			}
			channel.Catchup = model.CatchupDecide(unknown, catchup)
		case !strings.HasPrefix(line, "#") && strings.Contains(line, "://"):
			parts := strings.SplitN(line, "|", 2)
			if len(parts) > 1 {
				setting.headers(parts[1])
			}
			channel.URLs = append(channel.URLs, parts[0])
			setting.copy(channel)
			setting.clear()
		}
	}
}

func parseTXT(src *model.Live, text string) {
	setting := &settingState{}
	text = normalizeNewlines(text)

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		split := strings.SplitN(line, ",", 2)
		if setting.find(line) {
			setting.check(line)
		}
		if strings.Contains(line, "#genre#") {
			setting.clear()
			src.FindGroup(model.NewGroup(split[0], src.Pass))
		}
		if len(split) > 1 && len(src.GetGroups()) == 0 {
			src.FindGroup(model.NewGroup("", src.Pass))
		}
		if len(split) > 1 && strings.Contains(split[1], "://") {
			group := src.GetGroups()[len(src.GetGroups())-1]
			channel := group.FindChannel(model.NewChannel(split[0]))
			for _, raw := range strings.Split(split[1], "#") {
				parts := strings.SplitN(raw, "|", 2)
				if len(parts) > 1 {
					setting.headers(parts[1])
				}
				channel.URLs = append(channel.URLs, parts[0])
				setting.copy(channel)
			}
		}
	}
}
