// Package trans converts search keywords between simplified and traditional
// Chinese, so a keyword typed in one script still matches a source declared
// in the other.
//
// Java: catvod/src/main/java/com/github/catvod/utils/Trans.java
package trans

import "strings"

// Convert translates text into the script lang asks for.
//
// Java: Trans.convert(String, String). An empty lang simplifies, which is
// what the simplified-only desktop UI needs.
func Convert(text, lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "":
		return ToSimplified(text)
	case "zh-tw", "zh-hk", "zh-mo", "zh-hant":
		return ToTraditional(text)
	case "zh-cn", "zh-sg", "zh-hans":
		return ToSimplified(text)
	default:
		return text
	}
}

// ToSimplified maps traditional characters to simplified ones.
// Java: Trans.t2s.
func ToSimplified(text string) string { return convert(text, fromTraditional) }

// ToTraditional maps simplified characters to traditional ones.
// Java: Trans.s2t.
func ToTraditional(text string) string { return convert(text, fromSimplified) }

func convert(text string, m map[rune]rune) string {
	if text == "" || len(m) == 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	changed := false
	for _, r := range text {
		if to, ok := m[r]; ok {
			b.WriteRune(to)
			changed = true
			continue
		}
		b.WriteRune(r)
	}
	if !changed {
		return text
	}
	return b.String()
}

// The two tables are aligned rune by rune: index i of one corresponds to
// index i of the other.
var (
	simplifiedRunes  = []rune(simplified)
	traditionalRunes = []rune(traditional)

	// fromSimplified maps simplified to traditional; fromTraditional does
	// the reverse. Both are built with last-write-wins, matching the Java
	// HashMap puts that seed S2T and T2S.
	fromSimplified  = buildTable(simplifiedRunes, traditionalRunes)
	fromTraditional = buildTable(traditionalRunes, simplifiedRunes)
)

func buildTable(src, dst []rune) map[rune]rune {
	n := min(len(src), len(dst))
	out := make(map[rune]rune, n)
	for i := 0; i < n; i++ {
		out[src[i]] = dst[i]
	}
	return out
}

// Tables exposes the aligned conversion tables for tests and tooling.
func Tables() (traditionalTable, simplifiedTable []rune) {
	return traditionalRunes, simplifiedRunes
}
