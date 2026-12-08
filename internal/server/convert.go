package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// Convert rewrites the app's private schemes into addresses on this server.
//
// The schemes come from a subscription: a source returns "proxy://?do=js&…" or
// "assets://js/lib/net.js" and both the player and the UI need an http URL.
//
// Java: app/src/main/java/com/fongmi/android/tv/utils/UrlUtil.java (convert)
func Convert(base string, raw string) string {
	scheme, rest, ok := splitScheme(raw)
	if !ok {
		return raw
	}
	switch strings.ToLower(scheme) {
	case "assets":
		return strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(rest, "/")
	case "proxy":
		// proxy://do=js is the same as /proxy?do=js: the "//" is replaced by
		// the route plus the question mark, which is why the rest is not
		// trimmed of its leading slash.
		prefix := strings.TrimSuffix(base, "/") + "/proxy?"
		return prefix + strings.TrimPrefix(rest, "/")
	case "file":
		prefix := strings.TrimSuffix(base, "/") + "/file"
		return prefix + escapePath(rest)
	default:
		return raw
	}
}

// splitScheme returns the scheme and the remainder of a URL.
//
// A bare "C:/path" is not a scheme: the colon must be followed by "//" for the
// value to count as one, matching UriUtil.scheme on Android.
func splitScheme(raw string) (string, string, bool) {
	index := strings.Index(raw, "://")
	if index <= 0 || index > 32 {
		return "", "", false
	}
	return raw[:index], raw[index+3:], true
}

// escapePath escapes a path but keeps the separators readable.
func escapePath(path string) string {
	escaped := url.PathEscape(path)
	escaped = strings.ReplaceAll(escaped, "%2F", "/")
	escaped = strings.ReplaceAll(escaped, "%3A", ":")
	return escaped
}

// writeJSON renders a value as JSON.
func writeJSON(w http.ResponseWriter, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
