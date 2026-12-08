package net

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// toUTF8 transcodes data when charset names a Chinese legacy encoding and
// the bytes are not already valid UTF-8. Anything else is returned as is:
// source APIs in the wild are UTF-8 or GBK, and guessing beyond that does
// more harm than good.
func toUTF8(data []byte, charset string) []byte {
	if len(data) == 0 || utf8.Valid(data) {
		return data
	}
	switch charset {
	case "gbk", "gb2312", "gb-2312", "gb18030", "x-gbk", "cp936":
		if out, err := decodeSimplified(data); err == nil {
			return out
		}
	case "":
		// No declared charset but the bytes are not UTF-8: the overwhelming
		// majority of such responses are GBK.
		if out, err := decodeSimplified(data); err == nil && utf8.Valid(out) {
			return out
		}
	}
	return data
}

func decodeSimplified(data []byte) ([]byte, error) {
	reader := transform.NewReader(bytes.NewReader(data), simplifiedchinese.GB18030.NewDecoder())
	var buf bytes.Buffer
	buf.Grow(len(data) * 2)
	if _, err := buf.ReadFrom(reader); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeText converts a body using a declared charset, falling back to the
// same heuristics as a source response.
func DecodeText(data []byte, charset string) string {
	return string(toUTF8(data, strings.ToLower(charset)))
}
