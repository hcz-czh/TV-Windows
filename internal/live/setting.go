package live

import (
	"encoding/json"
	"strconv"
	"strings"

	"tv-windows/internal/model"
)

// MIME types the player understands for DASH and HLS streams.
const (
	mimeDASH = "application/dash+xml"
	mimeHLS  = "application/x-mpegURL"
)

// settingState accumulates the per-URL settings that appear as standalone
// lines in a playlist. Each media line consumes the pending settings and
// then clears them, so a block of settings only affects the URL that
// follows it.
//
// Java: the private Setting class in api/parser/LiveParser.java
type settingState struct {
	ua        *string
	key       *string
	typ       *string
	click     *string
	format    *string
	origin    *string
	referer   *string
	parse     *int
	forceKey  bool
	header    map[string]string
	drmHeader map[string]string
}

// find reports whether the line is a settings line rather than a channel or
// a comment.
func (s *settingState) find(line string) bool {
	for _, prefix := range []string{
		"ua", "parse", "click", "header", "format", "origin", "referer",
		"forceKey", "#EXTHTTP:", "#EXTVLCOPT:", "#KODIPROP:",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// check dispatches one settings line to its handler. Unrecognised
// #EXTVLCOPT/#KODIPROP keys are ignored, which is what the Android parser
// does once the prefix test passes.
func (s *settingState) check(line string) {
	switch {
	case strings.HasPrefix(line, "ua"):
		s.setUA(line)
	case strings.HasPrefix(line, "parse"):
		s.setParse(line)
	case strings.HasPrefix(line, "click"):
		s.click = trimValue(strings.SplitN(line, "click=", 2), 1)
	case strings.HasPrefix(line, "header"):
		s.setHeader(line)
	case strings.HasPrefix(line, "format"):
		s.setFormat(line)
	case strings.HasPrefix(line, "origin"):
		s.origin = trimValue(splitFold(line, "origin="), 1)
	case strings.HasPrefix(line, "referer"):
		s.referer = trimValue(splitFold(line, "referer="), 1)
	case strings.HasPrefix(line, "#EXTHTTP:"):
		s.setHeader(line)
	case strings.HasPrefix(line, "forceKey"):
		if parts := strings.SplitN(line, "forceKey=", 2); len(parts) > 1 {
			s.forceKey = strings.EqualFold(strings.TrimSpace(parts[1]), "true")
		}
	case strings.HasPrefix(line, "#EXTVLCOPT:http-cookie"):
		s.setCookie(line)
	case strings.HasPrefix(line, "#EXTVLCOPT:http-origin"):
		s.origin = trimValue(splitFold(line, "origin="), 1)
	case strings.HasPrefix(line, "#EXTVLCOPT:http-user-agent"):
		s.setUA(line)
	case strings.HasPrefix(line, "#EXTVLCOPT:http-referrer"):
		s.referer = trimValue(splitFold(line, "referrer="), 1)
	case strings.HasPrefix(line, "#KODIPROP:inputstream.adaptive.license_key"):
		s.setKey(line)
	case strings.HasPrefix(line, "#KODIPROP:inputstream.adaptive.license_type"):
		s.typ = trimValue(strings.SplitN(line, "license_type=", 2), 1)
	case strings.HasPrefix(line, "#KODIPROP:inputstream.adaptive.drm_legacy"):
		s.setDRMLegacy(line)
	case strings.HasPrefix(line, "#KODIPROP:inputstream.adaptive.manifest_type"):
		s.setFormat(line)
	case strings.HasPrefix(line, "#KODIPROP:inputstream.adaptive.stream_headers"):
		s.setHeaders(line)
	case strings.HasPrefix(line, "#KODIPROP:inputstream.adaptive.common_headers"):
		s.setHeaders(line)
	}
}

// copy writes the pending settings onto a channel. Only values that were
// actually seen are applied, so a second URL does not inherit a stale UA.
func (s *settingState) copy(channel *model.Channel) {
	if s.ua != nil {
		channel.UA = *s.ua
	}
	if s.parse != nil {
		channel.Parse = *s.parse
	}
	if s.click != nil {
		channel.Click = *s.click
	}
	if s.format != nil {
		channel.Format = *s.format
	}
	if s.origin != nil {
		channel.Origin = *s.origin
	}
	if s.referer != nil {
		channel.Referer = *s.referer
	}
	if len(s.header) > 0 {
		if channel.Header == nil {
			channel.Header = map[string]string{}
		}
		for k, v := range s.header {
			channel.Header[k] = v
		}
	}
	if s.key != nil && s.typ != nil {
		channel.Drm = model.NewDrm(*s.key, *s.typ, s.drmHeader, s.forceKey)
	}
}

// clear drops every pending setting.
func (s *settingState) clear() {
	s.ua, s.key, s.typ, s.click, s.format, s.origin, s.referer, s.parse = nil, nil, nil, nil, nil, nil, nil, nil
	s.forceKey = false
	s.header = map[string]string{}
	s.drmHeader = map[string]string{}
}

func (s *settingState) setUA(line string) {
	if parts := splitFold(line, "user-agent="); len(parts) > 1 {
		s.ua = pointer(cleanValue(parts[1]))
	}
	if parts := strings.SplitN(line, "ua=", 2); len(parts) > 1 {
		s.ua = pointer(cleanValue(parts[1]))
	}
}

func (s *settingState) setCookie(line string) {
	if s.header == nil {
		s.header = map[string]string{}
	}
	if parts := splitFold(line, "cookie="); len(parts) > 1 {
		s.header["Cookie"] = cleanValue(parts[1])
	}
}

func (s *settingState) setParse(line string) {
	parts := strings.SplitN(line, "parse=", 2)
	if len(parts) < 2 {
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return
	}
	s.parse = &n
}

func (s *settingState) setFormat(line string) {
	var value string
	if strings.HasPrefix(line, "format=") {
		value = cleanValue(strings.SplitN(line, "format=", 2)[1])
	}
	if parts := strings.SplitN(line, "manifest_type=", 2); len(parts) > 1 {
		value = cleanValue(parts[1])
	}
	switch value {
	case "mpd", "dash":
		value = mimeDASH
	case "hls":
		value = mimeHLS
	}
	if value != "" {
		s.format = &value
	}
}

// setHeader merges the JSON header map given by an #EXTHTTP: or header=
// line. A malformed map is ignored rather than aborting the whole playlist.
func (s *settingState) setHeader(line string) {
	source := ""
	if parts := strings.SplitN(line, "#EXTHTTP:", 2); len(parts) > 1 {
		source = strings.TrimSpace(parts[1])
	} else if parts := strings.SplitN(line, "header=", 2); len(parts) > 1 {
		source = strings.TrimSpace(parts[1])
	}
	if source == "" {
		return
	}
	var decoded map[string]string
	if err := json.Unmarshal([]byte(source), &decoded); err != nil {
		return
	}
	if s.header == nil {
		s.header = map[string]string{}
	}
	for k, v := range decoded {
		s.header[k] = v
	}
}

// setHeaders parses the "k=v&k=v" form used by stream_headers and by the
// "url?k=v&k=v" suffix of media lines.
func (s *settingState) setHeaders(line string) {
	if parts := strings.SplitN(line, "headers=", 2); len(parts) > 1 {
		s.mergeParams(strings.Split(parts[1], "&"))
		return
	}
	if strings.Contains(line, "|") {
		for _, part := range strings.Split(line, "|") {
			s.setHeaders(part)
		}
		return
	}
	s.mergeParams(strings.Split(strings.TrimSpace(line), "&"))
}

// headers is the entry point used for the "|Header=Value" suffix of a media
// line.
func (s *settingState) headers(source string) {
	s.setHeaders(source)
}

func (s *settingState) mergeParams(params []string) {
	for _, param := range params {
		if !strings.Contains(param, "=") {
			continue
		}
		kv := strings.SplitN(param, "=", 2)
		key := cleanValue(kv[0])
		value := cleanValue(kv[1])
		switch key {
		case "drmScheme":
			s.typ = &value
		case "drmLicense":
			s.key = &value
		default:
			if s.header == nil {
				s.header = map[string]string{}
			}
			s.header[key] = value
		}
	}
}

// setKey handles a licence key, either a bare value, a "key|headers" pair or
// an http(s) licence server URL.
func (s *settingState) setKey(line string) {
	parts := strings.SplitN(line, "license_key=", 2)
	raw := line
	if len(parts) > 1 {
		raw = strings.TrimSpace(parts[1])
	}
	if strings.HasPrefix(raw, "http") {
		keyParts := strings.SplitN(raw, "|", 2)
		if len(keyParts) > 1 {
			s.drmHeaders(keyParts[1])
		}
		s.key = pointer(strings.TrimSpace(keyParts[0]))
		return
	}
	s.key = pointer(cleanValue(raw))
}

func (s *settingState) drmHeaders(source string) {
	if strings.Contains(source, "|") {
		for _, part := range strings.Split(source, "|") {
			s.drmHeaders(part)
		}
		return
	}
	for _, param := range strings.Split(strings.TrimSpace(source), "&") {
		if !strings.Contains(param, "=") {
			continue
		}
		kv := strings.SplitN(param, "=", 2)
		key := cleanValue(kv[0])
		value := cleanValue(kv[1])
		switch key {
		case "drmScheme":
			s.typ = &value
		case "drmLicense":
			s.key = &value
		default:
			if s.drmHeader == nil {
				s.drmHeader = map[string]string{}
			}
			s.drmHeader[key] = value
		}
	}
}

// setDRMLegacy splits the "type|key" shorthand used by Kodi.
func (s *settingState) setDRMLegacy(line string) {
	parts := strings.SplitN(line, "drm_legacy=", 2)
	if len(parts) < 2 {
		return
	}
	split := strings.SplitN(strings.TrimSpace(parts[1]), "|", 2)
	if len(split) < 2 {
		return
	}
	typ := cleanValue(split[0])
	s.typ = &typ
	key := cleanValue(split[1])
	s.key = &key
}

// pointer is a helper for the optional fields above.
func pointer(v string) *string { return &v }

// splitFold splits on a literal separator, matching it case-insensitively by
// first locating it with a lowered copy.
func splitFold(line, sep string) []string {
	idx := strings.Index(strings.ToLower(line), strings.ToLower(sep))
	if idx < 0 {
		return nil
	}
	return []string{line[:idx], line[idx+len(sep):]}
}

// trimValue returns parts[i] trimmed, or nil when the split did not happen.
func trimValue(parts []string, i int) *string {
	if len(parts) <= i {
		return nil
	}
	return pointer(strings.TrimSpace(parts[i]))
}

// cleanValue trims and strips surrounding double quotes.
func cleanValue(v string) string {
	return strings.TrimSpace(strings.ReplaceAll(v, `"`, ""))
}
