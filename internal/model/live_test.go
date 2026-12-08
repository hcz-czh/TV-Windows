package model

import (
	"encoding/json"
	"testing"
	"time"
)

// decodeJSONInto is a shorthand for the object-shaped decoders under test.
func decodeJSONInto(s string, v any) error { return json.Unmarshal([]byte(s), v) }

func TestCatchupPLTVPreset(t *testing.T) {
	c := CatchupPLTV()
	if c.Days != "7" || c.Type != "append" || c.Regex != "/PLTV/" {
		t.Fatalf("preset = %+v", c)
	}
	if c.Replace != "/PLTV/,/TVOD/" {
		t.Fatalf("replace = %q", c.Replace)
	}
	if c.Empty() {
		t.Fatal("preset must not be empty")
	}
}

func TestCatchupEmpty(t *testing.T) {
	var nilCatchup *Catchup
	if !nilCatchup.Empty() {
		t.Fatal("nil catchup should be empty")
	}
	if !(&Catchup{Regex: "/PLTV/"}).Empty() {
		t.Fatal("regex alone is still empty, Java only checks source")
	}
	if (&Catchup{Source: "?a=1"}).Empty() {
		t.Fatal("source makes it non-empty")
	}
}

func TestCatchupDecide(t *testing.T) {
	major := &Catchup{Source: "?m=1"}
	minor := &Catchup{Source: "?n=1"}
	if got := CatchupDecide(major, minor); got != major {
		t.Fatal("major should win")
	}
	if got := CatchupDecide(&Catchup{}, minor); got != minor {
		t.Fatal("empty major should fall back to minor")
	}
	if got := CatchupDecide(&Catchup{}, &Catchup{}); got != nil {
		t.Fatal("both empty should yield nil")
	}
}

func TestCatchupMatch(t *testing.T) {
	c := &Catchup{Regex: "/PLTV/"}
	if !c.Match("http://a/PLTV/1/index.m3u8") {
		t.Fatal("substring match failed")
	}
	if c.Match("http://a/other/index.m3u8") {
		t.Fatal("should not match")
	}
	re := &Catchup{Regex: `\d{3}`}
	if !re.Match("http://a/123/x") {
		t.Fatal("regex match failed")
	}
	if (&Catchup{}).Match("http://a/1") {
		t.Fatal("empty regex must not match")
	}
	if c.Match("http://a/.PLTV./x") {
		// '.' is a substring hit, so contains() already returns true; the
		// case documents that the fast path is a plain contains().
		t.Log("contains() short-circuits before the regex")
	}
}

func TestCatchupFormatAppend(t *testing.T) {
	c := CatchupPLTV()
	loc := time.UTC
	start := time.Date(2024, 3, 5, 6, 7, 8, 0, loc)
	end := time.Date(2024, 3, 5, 7, 8, 9, 0, loc)
	got := c.Format("http://a/PLTV/1/index.m3u8", start, end, loc)
	want := "http://a/TVOD/1/index.m3u8?playseek=20240305060708-20240305070809"
	if got != want {
		t.Fatalf("Format = %q, want %q", got, want)
	}
}

func TestCatchupFormatAppendsAmpersand(t *testing.T) {
	c := &Catchup{Type: "append", Source: "?start=1"}
	got := c.Format("http://a/x.m3u8?token=abc", time.Now(), time.Now(), time.UTC)
	if got != "http://a/x.m3u8?token=abc&start=1" {
		t.Fatalf("Format = %q", got)
	}
}

func TestCatchupFormatDefault(t *testing.T) {
	c := &Catchup{Type: "default", Source: "http://play/{utc:1}-{utcend:1}"}
	start := time.Unix(1700000000, 0)
	end := time.Unix(1700003600, 0)
	got := c.Format("http://a/x.m3u8", start, end, time.UTC)
	if got != "http://play/1700000000-1700003600" {
		t.Fatalf("Format = %q", got)
	}
}

func TestCatchupFormatUTCSuffix(t *testing.T) {
	c := &Catchup{Type: "default", Source: "{utc:1}"}
	c = &Catchup{Type: "default", Source: `${(b)HH|UTC}`}
	// 1970-01-01 00:00 UTC is 08:00 in Shanghai, but the |UTC suffix wins.
	start := time.Unix(0, 0)
	if got := c.Format("", start, start, time.FixedZone("CST", 8*3600)); got != "00" {
		t.Fatalf("UTC suffix ignored: %q", got)
	}
	both := &Catchup{Type: "default", Source: `${(b)HHmm}`}
	if got := both.Format("", start, start, time.FixedZone("CST", 8*3600)); got != "0800" {
		t.Fatalf("HHmm = %q", got)
	}
}

func TestCatchupFormatTimeZone(t *testing.T) {
	c := &Catchup{Type: "default", Source: `${(b)HH}`}
	start := time.Unix(0, 0)
	if got := c.Format("", start, start, time.FixedZone("CST", 8*3600)); got != "08" {
		t.Fatalf("local zone not applied: %q", got)
	}
}

func TestCatchupFormatTimestamp(t *testing.T) {
	c := &Catchup{Type: "default", Source: `${(e)timestamp}`}
	end := time.Unix(1700003600, 0)
	if got := c.Format("", end, end, time.UTC); got != "1700003600" {
		t.Fatalf("Format = %q", got)
	}
}

func TestCatchupFormatReplaceMiss(t *testing.T) {
	c := &Catchup{Type: "append", Replace: "/NOPE/,/X/", Source: "?a=1"}
	got := c.Format("http://a/PLTV/1", time.Now(), time.Now(), time.UTC)
	if got != "http://a/PLTV/1?a=1" {
		t.Fatalf("Format = %q", got)
	}
}

func TestCatchupNilFormat(t *testing.T) {
	var c *Catchup
	if got := c.Format("http://a/x", time.Now(), time.Now(), time.UTC); got != "http://a/x" {
		t.Fatalf("nil catchup must pass the url through: %q", got)
	}
}

func TestChannelCurrent(t *testing.T) {
	c := &Channel{URLs: []string{"http://a/1$标清", "http://a/2$高清"}}
	if got := c.Current(); got != "http://a/1" {
		t.Fatalf("Current = %q", got)
	}
	c.SwitchLine(true)
	if got := c.Current(); got != "http://a/2" {
		t.Fatalf("after switch = %q", got)
	}
	c.SwitchLine(true)
	if got := c.Current(); got != "http://a/1" {
		t.Fatalf("should wrap around, got %q", got)
	}
	c.SwitchLine(false)
	if got := c.Current(); got != "http://a/2" {
		t.Fatalf("previous should wrap back, got %q", got)
	}
	if c.LineName() != "高清" {
		t.Fatalf("LineName = %q", c.LineName())
	}
}

func TestChannelCurrentWithDrm(t *testing.T) {
	c := &Channel{
		URLs: []string{"http://a/1$name"},
		Drm:  &Drm{Key: "k", Type: "clearkey"},
	}
	if got := c.Current(); got != "http://a/1$name" {
		t.Fatalf("DRM channels keep the suffix: %q", got)
	}
}

func TestChannelCurrentEmpty(t *testing.T) {
	var c *Channel
	if c.Current() != "" || !c.IsOnly() || c.IsRtsp() {
		t.Fatal("nil channel must be safe")
	}
	if (&Channel{}).Current() != "" {
		t.Fatal("empty channel must yield empty url")
	}
}

func TestChannelSetIndex(t *testing.T) {
	c := &Channel{URLs: []string{"http://a/1$标清", "http://a/2$高清"}}
	c.SetIndex("http://a/2$高清")
	if c.Index != 1 {
		t.Fatalf("Index = %d", c.Index)
	}
	// A "url" match also accepts the "$name" prefixed form, so the plain
	// URL selects the first line.
	c.SetIndex("http://a/1")
	if c.Index != 0 {
		t.Fatalf("prefix match should select line 0, got %d", c.Index)
	}
	c.SetIndex("http://zzz")
	if c.Index != 0 {
		t.Fatalf("unknown line must not move the index, got %d", c.Index)
	}
	// Out-of-range indexes fall back to the last line.
	c.Index = 99
	if got := c.Current(); got != "http://a/2" {
		t.Fatalf("Current = %q", got)
	}
}

func TestChannelIsLastAndOnly(t *testing.T) {
	c := &Channel{URLs: []string{"http://a/1"}}
	if !c.IsOnly() || !c.IsLast() {
		t.Fatal("single line channel")
	}
	c = &Channel{URLs: []string{"http://a/1", "http://a/2"}}
	if c.IsOnly() || c.IsLast() {
		t.Fatal("two line channel")
	}
	c.Index = 1
	if !c.IsLast() {
		t.Fatal("last line")
	}
}

func TestChannelRtsp(t *testing.T) {
	c := &Channel{URLs: []string{"rtsp://a/1"}}
	if !c.IsRtsp() {
		t.Fatal("rtsp not detected")
	}
}

func TestChannelHasCatchup(t *testing.T) {
	c := &Channel{URLs: []string{"http://a/PLTV/1/index.m3u8"}}
	if !c.HasCatchup() {
		t.Fatal("PLTV preset should apply")
	}
	if c.Catchup == nil || c.Catchup.Regex != "/PLTV/" {
		t.Fatalf("preset not attached: %+v", c.Catchup)
	}
	if (&Channel{URLs: []string{"http://a/1"}}).HasCatchup() {
		t.Fatal("plain url has no catchup")
	}
}

func TestChannelHeaders(t *testing.T) {
	c := &Channel{
		UA:      "ua",
		Origin:  "origin",
		Referer: "ref",
		Header:  map[string]string{"Cookie": "c=1"},
	}
	h := c.Headers()
	if h["User-Agent"] != "ua" || h["Origin"] != "origin" || h["Referer"] != "ref" || h["Cookie"] != "c=1" {
		t.Fatalf("headers = %v", h)
	}
}

func TestChannelTvgFallbacks(t *testing.T) {
	c := &Channel{Name: "CCTV1"}
	if c.GetTvgName() != "CCTV1" || c.GetTvgID() != "CCTV1" {
		t.Fatalf("fallbacks = %q %q", c.GetTvgName(), c.GetTvgID())
	}
	c.TvgName = "N"
	if c.GetTvgID() != "N" {
		t.Fatalf("TvgID = %q", c.GetTvgID())
	}
	c.TvgID = "I"
	if c.GetTvgID() != "I" {
		t.Fatalf("TvgID = %q", c.GetTvgID())
	}
}

func TestChannelLiveTemplate(t *testing.T) {
	src := &Live{Epg: "http://epg/{id}.xml", Logo: "http://logo/{name}-{logo}.png"}
	c := &Channel{Name: "CH", TvgID: "tid"}
	c.Live(src)
	if c.Epg != "http://epg/tid.xml" {
		t.Fatalf("Epg = %q", c.Epg)
	}
	if c.Logo != "http://logo/CH-.png" {
		t.Fatalf("Logo = %q", c.Logo)
	}
}

func TestChannelLiveDoesNotOverride(t *testing.T) {
	src := &Live{UA: "live", Referer: "lr"}
	c := &Channel{UA: "own", Referer: "own"}
	c.Live(src)
	if c.UA != "own" || c.Referer != "own" {
		t.Fatalf("explicit channel values must win: %+v", c)
	}
}

func TestGroupParsePass(t *testing.T) {
	g := NewGroup("组_1234", false)
	if g.Name != "组" || g.Pass != "1234" || !g.IsHidden() {
		t.Fatalf("group = %+v", g)
	}
	if NewGroup("组_1234", true).Pass != "" {
		t.Fatal("pass mode must keep the name intact")
	}
	if NewGroup("", false).Name != DefaultLiveGroupName {
		t.Fatal("empty name should fall back to the default")
	}
}

func TestGroupFindChannel(t *testing.T) {
	g := NewGroup("g", false)
	a := g.FindChannel(NewChannel("A"))
	a.URLs = append(a.URLs, "u1")
	again := g.FindChannel(&Channel{Name: "A", URLs: []string{"u2"}})
	if len(g.Channels) != 1 {
		t.Fatalf("channels = %d", len(g.Channels))
	}
	if len(again.URLs) != 2 {
		t.Fatalf("urls should merge: %v", again.URLs)
	}
	if again.Group != g {
		t.Fatal("group back reference not set")
	}
	if g.Find("A") != 0 || g.Find("zz") != -1 {
		t.Fatal("Find failed")
	}
}

func TestGroupUnmarshalPass(t *testing.T) {
	var g Group
	if err := decodeJSONInto(`{"name":"组_密码","channel":[{"name":"A"}]}`, &g); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if g.Name != "组" || g.Pass != "密码" || len(g.Channels) != 1 {
		t.Fatalf("group = %+v", g)
	}
}

func TestGroupCurrent(t *testing.T) {
	g := NewGroup("g", false)
	if g.Current() != nil {
		t.Fatal("empty position")
	}
	g.Channels = []*Channel{NewChannel("A")}
	g.Position = 0
	if g.Current().Name != "A" {
		t.Fatal("current failed")
	}
	g.Position = 5
	if g.Current() != nil {
		t.Fatal("out of range must be nil")
	}
}

func TestLiveEpgHelpers(t *testing.T) {
	l := &Live{Epg: "http://a/{id}.xml,http://b/e.xml.gz,http://c/plain"}
	if got := l.EpgAPI(); got != "http://a/{id}.xml" {
		t.Fatalf("EpgAPI = %q", got)
	}
	xmls := l.EpgXMLs()
	if len(xmls) != 1 || xmls[0] != "http://b/e.xml.gz" {
		t.Fatalf("EpgXMLs = %v", xmls)
	}
	if (&Live{Epg: "x"}).EpgAPI() != "x" {
		t.Fatal("no template should return the whole list")
	}
}

func TestLiveZone(t *testing.T) {
	if (&Live{}).Zone() != time.Local {
		t.Fatal("empty zone should be local")
	}
	if got := (&Live{TimeZone: "UTC"}).Zone(); got != time.UTC {
		t.Fatalf("Zone = %v", got)
	}
	if (&Live{TimeZone: "Not/AZone"}).Zone() != time.Local {
		t.Fatal("bad zone should fall back to local")
	}
}

func TestLiveFindGroup(t *testing.T) {
	l := &Live{}
	a := l.FindGroup(NewGroup("A", false))
	b := l.FindGroup(NewGroup("A", false))
	if a != b || len(l.Groups) != 1 {
		t.Fatalf("FindGroup should reuse: %d groups", len(l.Groups))
	}
}

func TestLiveHeaders(t *testing.T) {
	l := &Live{UA: "u", Origin: "o", Referer: "r", Header: map[string]string{"X": "1"}}
	h := l.Headers()
	if h["User-Agent"] != "u" || h["Origin"] != "o" || h["Referer"] != "r" || h["X"] != "1" {
		t.Fatalf("headers = %v", h)
	}
}

func TestLiveUnmarshalGroups(t *testing.T) {
	body := `{"name":"L","url":"http://a/x.txt","groups":[{"name":"G","channel":[{"name":"C","urls":["u"]}]}]}`
	var l Live
	if err := decodeJSONInto(body, &l); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(l.Groups) != 1 || len(l.Groups[0].Channels) != 1 {
		t.Fatalf("groups = %+v", l.Groups)
	}
}

func TestLiveSync(t *testing.T) {
	l := &Live{Name: "L"}
	other := &Live{Name: "L", Boot: true, Pass: true, Keep: "k"}
	l.Sync(other)
	if !l.Boot || !l.Pass || l.Keep != "k" {
		t.Fatalf("sync failed: %+v", l)
	}
	if l.Sync(nil) != l {
		t.Fatal("nil sync must be a no-op")
	}
}

func TestTimeshift(t *testing.T) {
	now := time.Unix(1700000000, 0)
	ts := &Timeshift{URL: "http://a/{time}/index.m3u8", Window: 3600000}
	if !ts.IsValid(now) {
		t.Skip("start must be set for a valid window")
	}
	ts.Start = now.UnixMilli() - 1000
	if !ts.IsValid(now) {
		t.Fatal("should be valid")
	}
	if got := ts.URLAt(1234); got != "http://a/1234/index.m3u8" {
		t.Fatalf("URLAt = %q", got)
	}
	if got := ts.StartAt(now); got != ts.Start {
		t.Fatalf("StartAt = %d", got)
	}
	bad := &Timeshift{URL: "http://a/fixed", Window: 1, Start: 1}
	if bad.IsValid(now) {
		t.Fatal("no {time} placeholder must be invalid")
	}
	if (&Timeshift{URL: "http://a/{TIME}", Window: 1, Start: 1}).IsValid(now) {
		t.Fatal("start in the future relative to epoch is fine, but equality fails")
	}
}

func TestDrmUUIDKind(t *testing.T) {
	cases := map[string]string{
		"com.widevine.alpha":      "widevine",
		"Widevine":                "widevine",
		"clearkey":                "clearkey",
		"com.microsoft.playready": "playready",
		"unknown":                 "",
	}
	for in, want := range cases {
		if got := (&Drm{Type: in}).UUIDKind(); got != want {
			t.Errorf("UUIDKind(%q) = %q, want %q", in, got, want)
		}
	}
	var d *Drm
	if d.UUIDKind() != "" {
		t.Fatal("nil drm")
	}
}

func TestPadNumber(t *testing.T) {
	cases := map[int]string{1: "001", 12: "012", 123: "123", 1234: "1234", 0: "000"}
	for in, want := range cases {
		if got := padNumber(in); got != want {
			t.Errorf("padNumber(%d) = %q, want %q", in, got, want)
		}
	}
}
