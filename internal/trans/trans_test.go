package trans_test

import (
	"testing"

	"tv-windows/internal/trans"
)

func TestToSimplified(t *testing.T) {
	cases := map[string]string{
		"":         "",
		"繁體中文":     "繁体中文",
		"萬與醜專業叢東絲": "万与丑专业丛东丝",
		"abc 123":  "abc 123",
		"简体已简体":    "简体已简体",
	}
	for in, want := range cases {
		if got := trans.ToSimplified(in); got != want {
			t.Errorf("ToSimplified(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestToTraditional(t *testing.T) {
	cases := map[string]string{
		"":         "",
		"繁体中文":     "繁體中文",
		"万与丑专业丛东丝": "萬與醜專業叢東絲",
		"abc 123":  "abc 123",
	}
	for in, want := range cases {
		if got := trans.ToTraditional(in); got != want {
			t.Errorf("ToTraditional(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConvertUsesLang(t *testing.T) {
	cases := []struct{ lang, in, want string }{
		{"", "繁體", "繁体"},
		{"zh-cn", "繁體", "繁体"},
		{"zh-hans", "繁體", "繁体"},
		{"zh-tw", "繁体", "繁體"},
		{"zh-hk", "繁体", "繁體"},
		{"zh-hant", "繁体", "繁體"},
		{"en", "繁体", "繁体"},
		{"ZH-TW", "繁体", "繁體"},
	}
	for _, c := range cases {
		if got := trans.Convert(c.in, c.lang); got != c.want {
			t.Errorf("Convert(%q, %q) = %q, want %q", c.in, c.lang, got, c.want)
		}
	}
}

// The tables must stay aligned, otherwise a conversion silently drops
// characters.
func TestTablesAligned(t *testing.T) {
	trad, simp := trans.Tables()
	if len(trad) != len(simp) {
		t.Fatalf("table lengths differ: %d vs %d", len(trad), len(simp))
	}
	if len(trad) == 0 {
		t.Fatal("empty tables")
	}
}

func TestRoundTrip(t *testing.T) {
	const text = "我来测试一下这个影片的搜索功能"
	if got := trans.ToSimplified(trans.ToTraditional(text)); got != text {
		t.Fatalf("round trip = %q, want %q", got, text)
	}
}
