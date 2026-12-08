package server

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// handleFile serves a local file with Range support, which is what the player
// needs to seek inside a downloaded episode.
//
// Java: app/src/main/java/com/fongmi/android/tv/server/process/Local.java
// (getFile / getFolder / HttpRange)
func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	if s.config.Root == "" {
		http.NotFound(w, r)
		return
	}
	relative := strings.TrimPrefix(r.URL.Path, "/file")
	path, err := s.resolveFile(relative)
	if err != nil {
		status := http.StatusForbidden
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	if info.IsDir() {
		s.listFolder(w, path)
		return
	}
	serveFile(w, r, path, info)
}

// resolveFile maps a URL path onto a real path inside Root.
//
// The check is done on the final, symlink-resolved path: a link inside Root
// that points outside it must not be followed.
func (s *Server) resolveFile(relative string) (string, error) {
	root, err := filepath.Abs(s.config.Root)
	if err != nil {
		return "", err
	}
	cleaned := filepath.FromSlash(strings.TrimPrefix(relative, "/"))
	if cleaned == "" {
		cleaned = "."
	}
	target, err := filepath.Abs(filepath.Join(root, cleaned))
	if err != nil {
		return "", err
	}
	resolved := target
	if evaluated, evalErr := filepath.EvalSymlinks(target); evalErr == nil {
		resolved = evaluated
	} else if !errors.Is(evalErr, os.ErrNotExist) {
		return "", evalErr
	}
	if !withinRoot(resolved, root) {
		return "", errors.New("Path outside shared storage")
	}
	return resolved, nil
}

// withinRoot reports whether path is root or inside it.
//
// A plain prefix test would accept "C:/root2" for root "C:/root", so the
// separator is added before comparing.
func withinRoot(path, root string) bool {
	cleanRoot := filepath.Clean(root)
	cleanPath := filepath.Clean(path)
	if cleanPath == cleanRoot {
		return true
	}
	return strings.HasPrefix(cleanPath+string(filepath.Separator), cleanRoot+string(filepath.Separator))
}

// serveFile writes a file honouring If-None-Match and Range.
func serveFile(w http.ResponseWriter, r *http.Request, path string, info os.FileInfo) {
	size := info.Size()
	etag := fileETag(path, info.ModTime().Unix(), size)
	if matchesETag(r.Header.Get("If-None-Match"), etag) {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	resolved := parseRange(size, r.Header.Get("Range"), r.Header.Get("If-Range"), etag)
	if !resolved.satisfies() {
		w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
		http.Error(w, "", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	defer file.Close()
	mime := mimeType(path)
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", etag)
	if resolved.Requested {
		w.Header().Set("Content-Range", "bytes "+
			strconv.FormatInt(resolved.Start, 10)+"-"+
			strconv.FormatInt(resolved.End, 10)+"/"+
			strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusPartialContent)
	}
	w.Header().Set("Content-Length", strconv.FormatInt(resolved.Length, 10))
	if resolved.Start > 0 {
		if _, err := file.Seek(resolved.Start, io.SeekStart); err != nil {
			return
		}
	}
	_, _ = io.CopyN(w, file, resolved.Length)
}

// listFolder answers a directory with a JSON listing, the way the Android
// remote page expects.
func (s *Server) listFolder(w http.ResponseWriter, path string) {
	entries, err := os.ReadDir(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	type fileInfo struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Time string `json:"time"`
		Dir  int    `json:"dir"`
	}
	root, _ := filepath.Abs(s.config.Root)
	files := make([]fileInfo, 0, len(entries))
	for _, entry := range entries {
		if entry.Name() == ".tv-downloads" && entry.IsDir() {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		display := filepath.Join(path, entry.Name())
		relative := strings.TrimPrefix(display, root)
		dir := 0
		if entry.IsDir() {
			dir = 1
		}
		files = append(files, fileInfo{
			Name: entry.Name(),
			Path: filepath.ToSlash(relative),
			Time: info.ModTime().Format("2006-01-02 15:04:05"),
			Dir:  dir,
		})
	}
	parent := filepath.Dir(path)
	if path == root {
		parent = "."
	}
	writeJSON(w, map[string]any{"parent": parent, "files": files})
}

// fileETag is a stable tag for a file, the way Local.etag builds one.
func fileETag(path string, modTime, size int64) string {
	sum := sha1.Sum([]byte(path + strconv.FormatInt(modTime, 10) + strconv.FormatInt(size, 10)))
	return hex.EncodeToString(sum[:8])
}

// matchesETag reports whether If-None-Match matches the tag.
func matchesETag(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}

// mimeType maps an extension to a content type.
//
// The table only covers what a media folder holds; anything else is served as
// a binary blob so the browser downloads instead of rendering it.
func mimeType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".txt", ".log", ".m3u", ".m3u8":
		return "text/plain; charset=utf-8"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mkv":
		return "video/x-matroska"
	case ".webm":
		return "video/webm"
	case ".flv":
		return "video/x-flv"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".ts":
		return "video/mp2t"
	case ".mpd":
		return "application/dash+xml"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	case ".srt":
		return "application/x-subrip"
	default:
		return "application/octet-stream"
	}
}
