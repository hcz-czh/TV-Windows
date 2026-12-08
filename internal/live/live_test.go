package live

import (
	"testing"

	"tv-windows/internal/model"
)

func newLive() *model.Live { return &model.Live{Name: "测试"} }

func TestParseM3UGroups(t *testing.T) {
	body := `#EXTM3U x-tvg-url="http://epg.test/e.xml"
#EXTINF:-1 tvg-id="cctv1" tvg-name="CCTV-1" tvg-logo="http://logo/1.png" tvg-chno="1" group-title="央视",CCTV1
http://a/1.m3u8
#EXTINF:-1 group-title="央视",CCTV2
http://a/2.m3u8
#EXTINF:-1 group-title="卫视",湖南卫视
http://a/3.m3u8
`
	src := newLive()
	Parse(src, body)
	if len(src.Groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(src.Groups))
	}
	if src.Groups[0].Name != "央视" || len(src.Groups[0].Channels) != 2 {
		t.Fatalf("group0 = %s / %d", src.Groups[0].Name, len(src.Groups[0].Channels))
	}
	ch := src.Groups[0].Channels[0]
	if ch.Name != "CCTV1" || ch.TvgID != "cctv1" || ch.TvgName != "CCTV-1" || ch.Logo != "http://logo/1.png" {
		t.Fatalf("channel = %+v", ch)
	}
	if ch.Number != "1" {
		t.Fatalf("Number = %q (tvg-chno should win)", ch.Number)
	}
	if len(ch.URLs) != 1 || ch.URLs[0] != "http://a/1.m3u8" {
		t.Fatalf("urls = %v", ch.URLs)
	}
	if src.Epg != "http://epg.test/e.xml" {
		t.Fatalf("Epg = %q", src.Epg)
	}
}

func TestParseM3UDefaultNumbering(t *testing.T) {
	body := `#EXTM3U
#EXTINF:-1,A
http://a/1
#EXTINF:-1,B
http://a/2
`
	src := newLive()
	Text(src, body)
	chans := src.Groups[0].Channels
	if chans[0].Number != "001" || chans[1].Number != "002" {
		t.Fatalf("numbers = %q %q", chans[0].Number, chans[1].Number)
	}
}

func TestParseTXT(t *testing.T) {
	body := `央视频道,#genre#
CCTV1,http://a/1
CCTV2,http://a/2#http://a/2b
地方频道,#genre#
湖南卫视,http://a/3
`
	src := newLive()
	Text(src, body)
	if len(src.Groups) != 2 {
		t.Fatalf("groups = %d, want 2: %+v", len(src.Groups), src.Groups)
	}
	if src.Groups[0].Name != "央视频道" || len(src.Groups[0].Channels) != 2 {
		t.Fatalf("group0 = %s / %d", src.Groups[0].Name, len(src.Groups[0].Channels))
	}
	if got := src.Groups[0].Channels[1].URLs; len(got) != 2 || got[1] != "http://a/2b" {
		t.Fatalf("urls = %v", got)
	}
	if src.Groups[1].Name != "地方频道" {
		t.Fatalf("group1 = %s", src.Groups[1].Name)
	}
}

func TestParseTXTNoGroupMarker(t *testing.T) {
	body := `CCTV1,http://a/1
CCTV2,http://a/2
`
	src := newLive()
	Text(src, body)
	if len(src.Groups) != 1 {
		t.Fatalf("groups = %d", len(src.Groups))
	}
	if src.Groups[0].Name != model.DefaultLiveGroupName {
		t.Fatalf("group name = %q", src.Groups[0].Name)
	}
	if len(src.Groups[0].Channels) != 2 {
		t.Fatalf("channels = %d", len(src.Groups[0].Channels))
	}
}

func TestParseTXTHeaderSuffix(t *testing.T) {
	body := `组,#genre#
A,http://a/1|Referer=http://ref/&User-Agent=UA1
`
	src := newLive()
	Text(src, body)
	ch := src.Groups[0].Channels[0]
	// A "|k=v" suffix only fills the header map; the UA/Referer fields are
	// reserved for the dedicated settings lines.
	if ch.Header["Referer"] != "http://ref/" || ch.Header["User-Agent"] != "UA1" {
		t.Fatalf("header = %v", ch.Header)
	}
	if got := ch.Headers()["Referer"]; got != "http://ref/" {
		t.Fatalf("effective referer = %q", got)
	}
}

func TestParseSettingsBlock(t *testing.T) {
	body := `组,#genre#
ua=MyUA
referer=http://ref/
origin=http://org
parse=1
A,http://a/1
B,http://a/2
`
	src := newLive()
	Text(src, body)
	chans := src.Groups[0].Channels
	if chans[0].UA != "MyUA" || chans[0].Referer != "http://ref/" || chans[0].Origin != "http://org" || chans[0].Parse != 1 {
		t.Fatalf("channel0 = %+v", chans[0])
	}
	// In TXT mode the settings block stays live until the next #genre#
	// marker, so later channels inherit it. This mirrors LiveParser.txt(),
	// which copies without clearing.
	if chans[1].UA != "MyUA" {
		t.Fatalf("channel1 should still inherit settings: %+v", chans[1])
	}
}

func TestParseSettingsClearedInM3U(t *testing.T) {
	body := `#EXTM3U
ua=MyUA
#EXTINF:-1,A
http://a/1
#EXTINF:-1,B
http://a/2
`
	src := newLive()
	Text(src, body)
	chans := src.Groups[0].Channels
	if chans[0].UA != "MyUA" {
		t.Fatalf("channel0 = %+v", chans[0])
	}
	if chans[1].UA != "" {
		t.Fatalf("M3U must clear settings after each URL: %+v", chans[1])
	}
}

func TestParseExtHTTP(t *testing.T) {
	body := `组,#genre#
#EXTHTTP:{"Referer":"http://r/","Cookie":"c=1"}
A,http://a/1
`
	src := newLive()
	Text(src, body)
	ch := src.Groups[0].Channels[0]
	if ch.Header["Referer"] != "http://r/" || ch.Header["Cookie"] != "c=1" {
		t.Fatalf("header = %v", ch.Header)
	}
}

func TestParseVLCAndKodiOptions(t *testing.T) {
	body := `组,#genre#
#EXTVLCOPT:http-user-agent=VLCUA
#EXTVLCOPT:http-referrer=http://vlc/
#EXTVLCOPT:http-cookie=k=v
A,http://a/1
`
	src := newLive()
	Text(src, body)
	ch := src.Groups[0].Channels[0]
	if ch.UA != "VLCUA" || ch.Referer != "http://vlc/" || ch.Header["Cookie"] != "k=v" {
		t.Fatalf("channel = %+v", ch)
	}
}

func TestParseKodiDRM(t *testing.T) {
	body := `组,#genre#
#KODIPROP:inputstream.adaptive.license_type=clearkey
#KODIPROP:inputstream.adaptive.license_key=kid:key
A,http://a/1
`
	src := newLive()
	Text(src, body)
	ch := src.Groups[0].Channels[0]
	if ch.Drm == nil || ch.Drm.Type != "clearkey" || ch.Drm.Key != "kid:key" {
		t.Fatalf("drm = %+v", ch.Drm)
	}
}

func TestParseKodiDRMLegacy(t *testing.T) {
	body := `组,#genre#
#KODIPROP:inputstream.adaptive.drm_legacy=widevine|http://lic/
A,http://a/1
`
	src := newLive()
	Text(src, body)
	ch := src.Groups[0].Channels[0]
	if ch.Drm == nil || ch.Drm.Type != "widevine" || ch.Drm.Key != "http://lic/" {
		t.Fatalf("drm = %+v", ch.Drm)
	}
}

func TestParseManifestType(t *testing.T) {
	body := `组,#genre#
#KODIPROP:inputstream.adaptive.manifest_type=mpd
A,http://a/1
`
	src := newLive()
	Text(src, body)
	if got := src.Groups[0].Channels[0].Format; got != mimeDASH {
		t.Fatalf("Format = %q, want %q", got, mimeDASH)
	}
}

func TestParseCatchupPreset(t *testing.T) {
	body := `#EXTM3U catchup="append" catchup-source="?start=${(b)yyyyMMddHHmmss}"
#EXTINF:-1,A
http://a/1
`
	src := newLive()
	Text(src, body)
	cut := src.Groups[0].Channels[0].GetCatchup()
	if cut.Type != "append" || cut.Source != "?start=${(b)yyyyMMddHHmmss}" {
		t.Fatalf("catchup = %+v", cut)
	}
	// The document level catchup is the fallback when a channel has none.
	if got := src.Groups[0].Channels[0].Catchup; got == nil {
		t.Fatal("catchup not attached")
	}
}

func TestParseIdempotent(t *testing.T) {
	src := newLive()
	Text(src, "组,#genre#\nA,http://a/1\n")
	before := len(src.Groups[0].Channels)
	Text(src, "组,#genre#\nB,http://a/2\n")
	if len(src.Groups[0].Channels) != before {
		t.Fatal("second Parse must not add groups")
	}
}

func TestParseMergesDuplicateChannel(t *testing.T) {
	src := newLive()
	Text(src, "组,#genre#\nA,http://a/1\nA,http://a/2\n")
	chans := src.Groups[0].Channels
	if len(chans) != 1 || len(chans[0].URLs) != 2 {
		t.Fatalf("channels = %d, urls = %v", len(chans), chans[0].URLs)
	}
}

func TestParseJSON(t *testing.T) {
	body := `[{"name":"组一","channel":[{"name":"A","urls":["http://a/1"]}]}]`
	src := newLive()
	JSON(src, body)
	if len(src.Groups) != 1 || src.Groups[0].Channels[0].Name != "A" {
		t.Fatalf("groups = %+v", src.Groups)
	}
	if src.Groups[0].Channels[0].Number != "001" {
		t.Fatalf("number = %q", src.Groups[0].Channels[0].Number)
	}
}

func TestParseGroupPass(t *testing.T) {
	src := newLive()
	Text(src, "组一_1234,#genre#\nA,http://a/1\n")
	g := src.Groups[0]
	if g.Name != "组一" || g.Pass != "1234" || !g.IsHidden() {
		t.Fatalf("group = %+v", g)
	}
}

func TestParseLiveInheritance(t *testing.T) {
	src := &model.Live{
		Name:    "继承",
		UA:      "LiveUA",
		Referer: "http://live/",
		Epg:     "http://epg/{id}.xml",
		Logo:    "http://logo/{name}.png",
	}
	Text(src, "组,#genre#\nA,http://a/1\n")
	ch := src.Groups[0].Channels[0]
	if ch.UA != "LiveUA" || ch.Referer != "http://live/" {
		t.Fatalf("channel = %+v", ch)
	}
	if ch.Epg != "http://epg/A.xml" {
		t.Fatalf("Epg = %q", ch.Epg)
	}
	if ch.Logo != "http://logo/A.png" {
		t.Fatalf("Logo = %q", ch.Logo)
	}
}

func TestParseSkipsComments(t *testing.T) {
	body := `#EXTM3U
# 这是注释
#EXTINF:-1,A
http://a/1
# 另一条注释
`
	src := newLive()
	Text(src, body)
	if n := len(src.Groups[0].Channels); n != 1 {
		t.Fatalf("channels = %d", n)
	}
}
