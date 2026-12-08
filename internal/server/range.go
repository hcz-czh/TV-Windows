package server

import (
	"errors"
	"strconv"
	"strings"
)

// byteRange is a resolved Range header.
//
// Java: app/src/main/java/com/fongmi/android/tv/server/process/Local.java (HttpRange)
type byteRange struct {
	Start int64
	End   int64
	// Length is the number of bytes to send.
	Length int64
	// Valid is false when the header asked for an unsatisfiable range.
	Valid bool
	// Requested reports whether the client sent a Range header at all.
	Requested bool
}

// errRangeIgnored keeps the parser readable; callers never see it.
var errRangeIgnored = errors.New("range ignored")

// wholeRange is the answer for a request without a usable Range header.
func wholeRange(size int64) byteRange {
	return byteRange{Start: 0, End: size - 1, Length: size, Valid: true}
}

// parseRange resolves a Range header against the file size.
//
// The Android implementation refuses multi-range requests and treats a
// mismatched If-Range as "send the whole file", because a player that cannot
// resume should restart rather than fail.
func parseRange(size int64, header, ifRange, etag string) byteRange {
	if ifRange != "" && ifRange != etag {
		header = ""
	}
	if !strings.HasPrefix(header, "bytes=") {
		return wholeRange(size)
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	if strings.Contains(spec, ",") {
		return byteRange{Valid: false}
	}
	bounds := strings.SplitN(spec, "-", 2)
	if len(bounds) != 2 {
		return byteRange{Valid: false}
	}
	first := strings.TrimSpace(bounds[0])
	last := strings.TrimSpace(bounds[1])
	if first == "" {
		suffix, err := strconv.ParseInt(last, 10, 64)
		if err != nil || size <= 0 || suffix <= 0 {
			return byteRange{Valid: false}
		}
		length := suffix
		if length > size {
			length = size
		}
		return byteRange{Start: size - length, End: size - 1, Length: length, Valid: true, Requested: true}
	}
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil {
		return byteRange{Valid: false}
	}
	end := size - 1
	if last != "" {
		end, err = strconv.ParseInt(last, 10, 64)
		if err != nil {
			return byteRange{Valid: false}
		}
	}
	if start < 0 || start >= size || end < start {
		return byteRange{Valid: false}
	}
	if end > size-1 {
		end = size - 1
	}
	return byteRange{Start: start, End: end, Length: end - start + 1, Valid: true, Requested: true}
}

// satisfies reports whether the range can be served.
func (r byteRange) satisfies() bool { return r.Valid && r.Length >= 0 }
