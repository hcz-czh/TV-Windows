package app

import (
	"fmt"
	"os"
	"strings"
)

// localPath reports whether source names a file on this machine.
//
// The Android version reads a subscription from the network only, but the
// desktop app is also a file manager: a subscription dropped on the window or
// typed as a path must load.
func localPath(source string) (string, bool) {
	trimmed := strings.TrimSpace(source)
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "file://"):
		return fileURLPath(trimmed), true
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		return "", false
	case isDrivePath(trimmed):
		return trimmed, true
	case strings.HasPrefix(trimmed, "/"), strings.HasPrefix(trimmed, `\`):
		// A rooted path is a file; a URL always starts with its scheme.
		return trimmed, true
	default:
		return "", false
	}
}

// fileURLPath turns file:///C:/a/b.json into C:/a/b.json.
func fileURLPath(source string) string {
	rest := source[len("file://"):]
	// The third slash of file:/// is the first path separator on Windows.
	rest = strings.TrimPrefix(rest, "/")
	rest = strings.ReplaceAll(rest, "/", string(os.PathSeparator))
	return rest
}

// isDrivePath reports whether source starts with a Windows drive letter.
func isDrivePath(source string) bool {
	return len(source) >= 3 && source[1] == ':' && (source[2] == '\\' || source[2] == '/') &&
		((source[0] >= 'a' && source[0] <= 'z') || (source[0] >= 'A' && source[0] <= 'Z'))
}

// isRemote reports whether source is an http(s) address.
func isRemote(source string) bool {
	lower := strings.ToLower(source)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// readFile reads a text file, refusing one too large to be a subscription.
func readFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("app: read %s: %w", path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("app: %s is a directory", path)
	}
	const maxSize = 32 << 20
	if info.Size() > maxSize {
		return "", fmt.Errorf("app: %s is larger than %d bytes", path, maxSize)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("app: read %s: %w", path, err)
	}
	return string(data), nil
}
