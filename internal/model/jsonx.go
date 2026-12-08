// Package model holds the data structures of the TV source protocol.
//
// The types mirror the Android beans in
// app/src/main/java/com/fongmi/android/tv/bean, but decoding is written by
// hand instead of using struct tags alone, because the protocol accepts
// several aliases per logical field (Apple CMS snake_case, camelCase, and
// the short XML names).
package model

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Fields is a decoded JSON object kept as raw messages so a type can look
// up several aliases for the same logical field.
type Fields map[string]json.RawMessage

// FieldsOf decodes a JSON object into Fields. A null or non-object value
// yields nil.
func FieldsOf(data []byte) (Fields, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("model: expected a JSON object, got %.20q", trimmed)
	}
	var f Fields
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	return f, nil
}

// Raw returns the first present key's raw value. Keys are tried in order,
// so the caller lists the most specific alias first.
func (f Fields) Raw(keys ...string) (json.RawMessage, bool) {
	for _, k := range keys {
		if v, ok := f[k]; ok {
			if len(v) == 0 || string(v) == "null" {
				continue
			}
			return v, true
		}
	}
	return nil, false
}

// String decodes the first present key as a string. Numbers and booleans
// are converted to their literal text, which the protocol relies on (some
// sources send "vod_id": 12345 as a number).
func (f Fields) String(keys ...string) string {
	raw, ok := f.Raw(keys...)
	if !ok {
		return ""
	}
	return asString(raw)
}

// Int decodes the first present key as an int, with 0 for absent or
// unparsable values.
func (f Fields) Int(keys ...string) int {
	raw, ok := f.Raw(keys...)
	if !ok {
		return 0
	}
	return asInt(raw)
}

// IntPtr is Int but keeps absence distinct from zero.
func (f Fields) IntPtr(keys ...string) *int {
	raw, ok := f.Raw(keys...)
	if !ok {
		return nil
	}
	n := asInt(raw)
	return &n
}

// FloatPtr is like IntPtr for decimal fields such as "ratio".
func (f Fields) FloatPtr(keys ...string) *float64 {
	raw, ok := f.Raw(keys...)
	if !ok {
		return nil
	}
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil {
		s := asString(raw)
		v, err = strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil
		}
	}
	return &v
}

// Bool decodes the first present key as a bool. The protocol encodes
// booleans as 1/0, "1"/"0", true/false and "true"/"false".
func (f Fields) Bool(keys ...string) bool {
	raw, ok := f.Raw(keys...)
	if !ok {
		return false
	}
	switch strings.ToLower(asString(raw)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// StringSlice decodes the first present key as a list of strings, also
// accepting a single string (many sources send "categories":"电影").
func (f Fields) StringSlice(keys ...string) []string {
	raw, ok := f.Raw(keys...)
	if !ok {
		return nil
	}
	return asStringSlice(raw)
}

// StringMap decodes the first present key as a string map, also
// accepting an array of "k: v" strings and a nested {"header": {...}}
// object, which the protocol allows for per-host headers.
func (f Fields) StringMap(keys ...string) map[string]string {
	raw, ok := f.Raw(keys...)
	if !ok {
		return nil
	}
	return asStringMap(raw)
}

// Object decodes the first present key as raw JSON, for embedded
// structures such as "cate" and "style".
func (f Fields) Object(keys ...string) json.RawMessage {
	raw, _ := f.Raw(keys...)
	return raw
}

// asString converts any scalar JSON value to its literal text.
func asString(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	switch s[0] {
	case '"':
		var out string
		if err := json.Unmarshal(raw, &out); err != nil {
			return ""
		}
		return out
	case '{', '[':
		// Callers that need the object use Object; for a string field the
		// Android adapters serialise objects back to text (ExtAdapter).
		return compactJSON(raw)
	default:
		return s
	}
}

// compactJSON re-encodes raw JSON without insignificant whitespace, which
// is what Gson's JsonElement.toString does.
func compactJSON(raw json.RawMessage) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	out, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(out)
}

func asInt(raw json.RawMessage) int {
	s := asString(raw)
	if s == "" {
		return 0
	}
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	// "1.0" and other numeric forms.
	if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
		return int(f)
	}
	return 0
}

func asStringSlice(raw json.RawMessage) []string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil
	}
	switch s[0] {
	case '[':
		var out []string
		if err := json.Unmarshal(raw, &out); err == nil {
			return out
		}
		var items []any
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil
		}
		out = make([]string, 0, len(items))
		for _, it := range items {
			out = append(out, scalarText(it))
		}
		return out
	case '"':
		v := asString(raw)
		if v == "" {
			return nil
		}
		return []string{v}
	default:
		return nil
	}
}

func scalarText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

func asStringMap(raw json.RawMessage) map[string]string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil
	}
	switch s[0] {
	case '{':
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil
		}
		// A nested {"header": {...}} wrapper is unwrapped so both
		// "header": {"User-Agent": "..."} and
		// "header": {"header": {"User-Agent": "..."}} work.
		if inner, ok := m["header"]; ok && len(m) == 1 {
			return asStringMap(inner)
		}
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[k] = asString(v)
		}
		return out
	case '[':
		var items []any
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil
		}
		out := make(map[string]string, len(items))
		for _, it := range items {
			line := scalarText(it)
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		return out
	default:
		return nil
	}
}
