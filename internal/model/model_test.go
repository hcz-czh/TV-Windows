package model

import (
	"encoding/json"
	"testing"
)

func TestVodJSONAliases(t *testing.T) {
	body := `{
		"vod_id": "1001",
		"vod_name": "测试 &amp; 影片",
		"type_name": "动作片",
		"vod_pic": "https://img.test/a.jpg",
		"vod_remarks": "HD",
		"vod_year": "2024",
		"vod_area": "大陆",
		"vod_director": "导演",
		"vod_actor": "演员",
		"vod_content": "简介",
		"vod_play_from": "线路1$$$线路2",
		"vod_play_url": "第1集$http://a/1.m3u8#第2集$http://a/2.m3u8$$$第1集$http://b/1.m3u8"
	}`
	var v Vod
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if v.ID != "1001" || v.Type != "动作片" || v.Note != "HD" {
		t.Fatalf("unexpected fields: %+v", v)
	}
	if got := v.GetName(); got != "测试 & 影片" {
		t.Fatalf("GetName = %q", got)
	}
	v.Prepare()
	if len(v.Flags) != 2 {
		t.Fatalf("len(Flags) = %d, want 2", len(v.Flags))
	}
	if v.Flags[0].Flag != "线路1" || len(v.Flags[0].Episodes) != 2 {
		t.Fatalf("flag0 = %+v", v.Flags[0])
	}
	if v.Flags[0].Episodes[0].Name != "第1集" || v.Flags[0].Episodes[0].Number != 1 {
		t.Fatalf("ep0 = %+v", v.Flags[0].Episodes[0])
	}
	if v.Flags[1].Flag != "线路2" || len(v.Flags[1].Episodes) != 1 {
		t.Fatalf("flag1 = %+v", v.Flags[1])
	}
}

func TestVodXMLNames(t *testing.T) {
	body := `{"id":"7","name":"XML片","type":"剧集","pic":"p.jpg","note":"全12集","des":"d"}`
	var v Vod
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if v.ID != "7" || v.Name != "XML片" || v.Type != "剧集" || v.Note != "全12集" || v.Des != "d" {
		t.Fatalf("got %+v", v)
	}
}

func TestVodNumericID(t *testing.T) {
	var v Vod
	if err := json.Unmarshal([]byte(`{"vod_id":12345}`), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if v.ID != "12345" {
		t.Fatalf("ID = %q, want 12345", v.ID)
	}
}

func TestVodFlagsFromObjects(t *testing.T) {
	body := `{
		"vod_name":"n",
		"flags":[
			{"flag":"A","urls":"a$u1#b$u2"},
			{"flag":"B","episodes":[{"name":"第1集","url":"x"},{"name":"第2集","url":"y"}]}
		]
	}`
	var v Vod
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	v.Prepare()
	if len(v.Flags) != 2 {
		t.Fatalf("len = %d", len(v.Flags))
	}
	if len(v.Flags[0].Episodes) != 2 || v.Flags[0].Episodes[1].URL != "u2" {
		t.Fatalf("flag0 = %+v", v.Flags[0])
	}
	if v.Flags[1].Episodes[0].Name != "第1集" || v.Flags[1].Episodes[0].Number != 1 {
		t.Fatalf("flag1 = %+v", v.Flags[1])
	}
	if v.Flags[0].Position != -1 {
		t.Fatalf("default Position = %d, want -1", v.Flags[0].Position)
	}
}

func TestVodPrepareSkipsEmptyLines(t *testing.T) {
	v := &Vod{PlayFrom: "A$$$$$$C", PlayURL: "u1$$$u2$$$u3"}
	v.Prepare()
	if len(v.Flags) != 2 {
		t.Fatalf("len = %d, want 2 (blank name line skipped)", len(v.Flags))
	}
	if v.Flags[0].Flag != "A" || v.Flags[1].Flag != "C" {
		t.Fatalf("flags = %v, %v", v.Flags[0].Flag, v.Flags[1].Flag)
	}
}

func TestVodPrepareMissingURLsForFlag(t *testing.T) {
	v := &Vod{PlayFrom: "A$$$B$$$C", PlayURL: "u1"}
	v.Prepare()
	if len(v.Flags) != 1 {
		t.Fatalf("len = %d, want 1", len(v.Flags))
	}
}

func TestFlagSetEpisodes(t *testing.T) {
	f := NewFlag("线路")
	f.SetEpisodes("$http://a/1#第2集$http://a/2#http://a/3")
	if len(f.Episodes) != 3 {
		t.Fatalf("len = %d", len(f.Episodes))
	}
	if f.Episodes[0].Name != "01" || f.Episodes[0].URL != "http://a/1" {
		t.Fatalf("ep0 = %+v", f.Episodes[0])
	}
	if f.Episodes[1].Number != 2 {
		t.Fatalf("ep1.Number = %d", f.Episodes[1].Number)
	}
	if f.Episodes[2].Name != "03" || f.Episodes[2].Number != 3 {
		t.Fatalf("ep2 = %+v", f.Episodes[2])
	}
}

func TestFirstNumber(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"第12集", 12},
		{"EP05", 5},
		{"no digits", -1},
		{"", -1},
		{"2024-01-01", 2024},
	}
	for _, c := range cases {
		if got := FirstNumber(c.in); got != c.want {
			t.Errorf("FirstNumber(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestClassAliases(t *testing.T) {
	var c Class
	if err := json.Unmarshal([]byte(`{"id":"1","name":"电影"}`), &c); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if c.TypeID != "1" || c.TypeName != "电影" {
		t.Fatalf("got %+v", c)
	}
	var c2 Class
	if err := json.Unmarshal([]byte(`{"type_id":"2","type_name":"剧集","type_flag":"t"}`), &c2); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if c2.TypeID != "2" || c2.TypeFlag != "t" {
		t.Fatalf("got %+v", c2)
	}
}

func TestClassFiltersObject(t *testing.T) {
	body := `{"type_id":"1","filters":{"area":{"key":"area","name":"地区","value":[{"n":"全部","v":""},{"n":"大陆","v":"1"}]}}}`
	var c Class
	if err := json.Unmarshal([]byte(body), &c); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(c.Filters) != 1 {
		t.Fatalf("len(Filters) = %d", len(c.Filters))
	}
	f := c.Filters[0]
	if f.Key != "area" || len(f.Value) != 2 || f.Value[1].V != "1" {
		t.Fatalf("filter = %+v", f)
	}
}

func TestFilterUnmarshalDropsNulls(t *testing.T) {
	var f Filter
	if err := json.Unmarshal([]byte(`{"key":"k","name":"n","value":[null,{"n":"a","v":"1"},null]}`), &f); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(f.Value) != 1 || f.Value[0].V != "1" {
		t.Fatalf("value = %+v", f.Value)
	}
}

func TestURLShapes(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		var u URL
		if err := json.Unmarshal([]byte(`"https://a/1.m3u8"`), &u); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if u.Len() != 1 || u.V(0) != "https://a/1.m3u8" {
			t.Fatalf("got %+v", u)
		}
	})
	t.Run("pairs", func(t *testing.T) {
		var u URL
		if err := json.Unmarshal([]byte(`["线路1","https://a/1","线路2","https://a/2"]`), &u); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if u.Len() != 2 || u.N(1) != "线路2" || u.V(1) != "https://a/2" {
			t.Fatalf("got %+v", u.Values)
		}
	})
	t.Run("object", func(t *testing.T) {
		var u URL
		body := `{"values":[{"n":"a","v":"u1"},{"n":"b","v":"u2"}],"position":1}`
		if err := json.Unmarshal([]byte(body), &u); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if u.Len() != 2 || u.Current() != "u2" || u.Position != 1 {
			t.Fatalf("got %+v", u)
		}
	})
	t.Run("null", func(t *testing.T) {
		var u URL
		if err := json.Unmarshal([]byte(`null`), &u); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if u.Len() != 0 {
			t.Fatalf("got %+v", u)
		}
	})
}

func TestURLOutOfRange(t *testing.T) {
	u := &URL{}
	u.Add("only")
	if u.V(5) != "" || u.N(5) != "" {
		t.Fatalf("out of range should be empty")
	}
	if (*URL)(nil).V(0) != "" || (*URL)(nil).Len() != 0 {
		t.Fatalf("nil URL should be safe")
	}
}

func TestSiteDefaults(t *testing.T) {
	var s Site
	if err := json.Unmarshal([]byte(`{"key":"k","name":"n","api":"https://a/api.php/provide/vod"}`), &s); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if s.Searchable != 1 || s.Changeable != 1 || s.QuickSearch != 1 || s.Danmaku != 1 {
		t.Fatalf("defaults = %+v", s)
	}
	if !s.IsSearchable() || !s.IsChangeable() || !s.IsQuickSearch() {
		t.Fatal("flags should be true by default")
	}
}

func TestSiteExplicitZeroKept(t *testing.T) {
	var s Site
	if err := json.Unmarshal([]byte(`{"key":"k","searchable":0,"changeable":2}`), &s); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if s.Searchable != 0 || s.Changeable != 2 {
		t.Fatalf("got %+v", s)
	}
	if s.IsSearchable() || s.IsChangeable() {
		t.Fatal("explicit 0/2 must not be searchable/changeable")
	}
}

func TestSiteExtObject(t *testing.T) {
	var s Site
	if err := json.Unmarshal([]byte(`{"key":"k","ext":{"a":1}}`), &s); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if s.Ext != `{"a":1}` {
		t.Fatalf("Ext = %q", s.Ext)
	}
}

func TestSiteCategoriesSingleString(t *testing.T) {
	var s Site
	if err := json.Unmarshal([]byte(`{"key":"k","categories":"电影"}`), &s); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(s.Categories) != 1 || s.Categories[0] != "电影" {
		t.Fatalf("Categories = %v", s.Categories)
	}
}

func TestSiteHeaderNested(t *testing.T) {
	var s Site
	body := `{"key":"k","header":{"header":{"User-Agent":"UA"}}}`
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if s.Header["User-Agent"] != "UA" {
		t.Fatalf("Header = %v", s.Header)
	}
}

func TestSiteNormalize(t *testing.T) {
	s := &Site{Key: "k"}
	s.Normalize("spider.js")
	if s.Jar != "spider.js" {
		t.Fatalf("Jar = %q", s.Jar)
	}
	if s.TimeoutMillis() != 1000 {
		t.Fatalf("TimeoutMillis = %d", s.TimeoutMillis())
	}
	s.Timeout = 5
	if s.TimeoutMillis() != 5000 {
		t.Fatalf("TimeoutMillis = %d", s.TimeoutMillis())
	}
}

func TestStyleFor(t *testing.T) {
	if s := StyleFor(1, 0, 0); s == nil || s.Type != "rect" || s.Ratio != 1.33 {
		t.Fatalf("land: %+v", s)
	}
	if s := StyleFor(0, 1, 0); s == nil || s.Type != "oval" || s.Ratio != 1.0 {
		t.Fatalf("circle: %+v", s)
	}
	if s := StyleFor(0, 0, 0); s != nil {
		t.Fatalf("neither: %+v", s)
	}
}

func TestStyleRatioClamp(t *testing.T) {
	s := Style{Type: "rect", Ratio: 9}
	if s.GetRatio() != 4 {
		t.Fatalf("GetRatio = %v", s.GetRatio())
	}
	z := Style{}
	if z.GetType() != "rect" || z.GetRatio() != 0.75 {
		t.Fatalf("zero style = %v %v", z.GetType(), z.GetRatio())
	}
	o := Style{Type: "oval"}
	if o.GetRatio() != 1.0 || !o.IsOval() {
		t.Fatalf("oval = %+v", o)
	}
}

func TestVodResolveStyle(t *testing.T) {
	v := &Vod{}
	if v.ResolveStyle() != nil {
		t.Fatal("no hints should yield nil")
	}
	land := 1
	v.Land = &land
	if s := v.ResolveStyle(); s == nil || !s.IsLand() {
		t.Fatalf("land style = %+v", s)
	}
	v.Style = &Style{Type: "list"}
	if s := v.ResolveStyle(); s.GetType() != "list" {
		t.Fatalf("explicit style should win: %+v", s)
	}
}

func TestResultDecode(t *testing.T) {
	body := `{
		"class":[{"type_id":"1","type_name":"电影"}],
		"list":[{"vod_id":"1","vod_name":"A"}],
		"filters":{"1":[{"key":"area","name":"地区","value":[{"n":"全部","v":""}]}]},
		"url":["线路1","http://a/1.m3u8"],
		"header":{"Referer":"http://a/"},
		"msg":"ok",
		"pagecount":3,
		"parse":1,
		"code":200,
		"format":"m3u8"
	}`
	r, err := DecodeJSON([]byte(body))
	if err != nil {
		t.Fatalf("DecodeJSON: %v", err)
	}
	if len(r.Types) != 1 || len(r.List) != 1 {
		t.Fatalf("got %+v", r)
	}
	if r.URL.Len() != 1 || r.URL.V(0) != "http://a/1.m3u8" {
		t.Fatalf("URL = %+v", r.URL)
	}
	if r.PageCountInt() != 3 || *r.Parse != 1 || *r.Code != 200 {
		t.Fatalf("scalars = %+v", r)
	}
	if len(r.Filters["1"]) != 1 {
		t.Fatalf("Filters = %+v", r.Filters)
	}
	if r.Header["Referer"] != "http://a/" {
		t.Fatalf("Header = %+v", r.Header)
	}
}

func TestResultUnknownFieldsIgnored(t *testing.T) {
	r, err := DecodeJSON([]byte(`{"unknown":1,"list":[]}`))
	if err != nil {
		t.Fatalf("DecodeJSON: %v", err)
	}
	if len(r.List) != 0 {
		t.Fatalf("got %+v", r)
	}
}

func TestResultEmptyBody(t *testing.T) {
	r, err := DecodeJSON([]byte("   "))
	if err != nil {
		t.Fatalf("DecodeJSON: %v", err)
	}
	if !r.IsEmpty() {
		t.Fatalf("got %+v", r)
	}
}

func TestDecodeJSONArray(t *testing.T) {
	items, err := DecodeJSONArray([]byte(`[{"vod_id":"1"},{"vod_id":"2"}]`))
	if err != nil {
		t.Fatalf("DecodeJSONArray: %v", err)
	}
	if len(items) != 2 || items[1].ID != "2" {
		t.Fatalf("got %+v", items)
	}
}

func TestDecodeXMLBody(t *testing.T) {
	body := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="5.1">
  <class>
    <ty id="1">电影</ty>
    <ty id="2">剧集</ty>
  </class>
  <list page="1" pagecount="2" pagesize="20">
    <video>
      <id>100</id><name>示例</name><type>电影</type><pic>p.jpg</pic>
      <note>HD</note><year>2024</year><area>大陆</area>
      <des><![CDATA[一段简介]]></des>
      <dl>
        <dd flag="线路1">第1集$http://a/1#第2集$http://a/2</dd>
        <dd flag="线路2">第1集$http://b/1</dd>
      </dl>
    </video>
  </list>
</rss>`
	r, err := DecodeXML([]byte(body))
	if err != nil {
		t.Fatalf("DecodeXML: %v", err)
	}
	if len(r.Types) != 2 || r.Types[0].TypeID != "1" || r.Types[1].TypeName != "剧集" {
		t.Fatalf("Types = %+v", r.Types)
	}
	if len(r.List) != 1 {
		t.Fatalf("List = %+v", r.List)
	}
	v := r.List[0]
	if v.ID != "100" || v.Name != "示例" || v.Des != "一段简介" {
		t.Fatalf("vod = %+v", v)
	}
	if len(v.Flags) != 2 || len(v.Flags[0].Episodes) != 2 {
		t.Fatalf("flags = %+v", v.Flags)
	}
	if v.Flags[0].Episodes[1].URL != "http://a/2" {
		t.Fatalf("ep = %+v", v.Flags[0].Episodes[1])
	}
}

func TestDecodeXMLMalformed(t *testing.T) {
	r, err := DecodeXML([]byte(`<rss><class><ty id="1">x`))
	if err != nil {
		t.Fatalf("DecodeXML should not fail: %v", err)
	}
	if r == nil {
		t.Fatal("nil result")
	}
}

func TestDecodeByType(t *testing.T) {
	xmlBody := []byte(`<rss><list><video><id>1</id></video></list></rss>`)
	r, err := Decode(0, xmlBody)
	if err != nil || len(r.List) != 1 {
		t.Fatalf("Decode(0): %v %+v", err, r)
	}
	jsonBody := []byte(`{"list":[{"vod_id":"2"}]}`)
	r, err = Decode(1, jsonBody)
	if err != nil || r.List[0].ID != "2" {
		t.Fatalf("Decode(1): %v %+v", err, r)
	}
}

func TestDecodeVodXML(t *testing.T) {
	body := []byte(`<rss><list><video><id>9</id><dl><dd flag="A">1$u</dd></dl></video></list></rss>`)
	v, err := DecodeVodXML(body)
	if err != nil {
		t.Fatalf("DecodeVodXML: %v", err)
	}
	if v.ID != "9" || len(v.Flags) != 1 {
		t.Fatalf("got %+v", v)
	}
}

func TestGodParse(t *testing.T) {
	g := God()
	if g.Type != 4 {
		t.Fatalf("God().Type = %d", g.Type)
	}
}

func TestParseExtString(t *testing.T) {
	var p Parse
	body := `{"name":"jx","type":0,"url":"https://jx.test/?url=","ext":"{\"flag\":[\"qq\"],\"header\":{\"Referer\":\"r\"}}"}`
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if p.Ext == nil || len(p.Ext.Flag) != 1 || p.Ext.Header["Referer"] != "r" {
		t.Fatalf("Ext = %+v", p.Ext)
	}
}

func TestFieldsHelpers(t *testing.T) {
	f, err := FieldsOf([]byte(`{"a":1,"b":"2","c":true,"d":[1,"x"],"e":{"header":{"h":"v"}},"f":"1.5"}`))
	if err != nil {
		t.Fatalf("FieldsOf: %v", err)
	}
	if f.Int("a") != 1 || f.Int("b") != 2 || f.Int("nope") != 0 {
		t.Fatalf("Int helpers failed")
	}
	if !f.Bool("c") || f.Bool("a") == false {
		// "a" is 1, which the protocol treats as true
		if !f.Bool("a") {
			t.Fatalf("Bool(1) should be true")
		}
	}
	if got := f.StringSlice("d"); len(got) != 2 || got[1] != "x" {
		t.Fatalf("StringSlice = %v", got)
	}
	if got := f.StringMap("e"); got["h"] != "v" {
		t.Fatalf("StringMap = %v", got)
	}
	if p := f.FloatPtr("f"); p == nil || *p != 1.5 {
		t.Fatalf("FloatPtr = %v", p)
	}
}

func TestFieldsNonObject(t *testing.T) {
	if _, err := FieldsOf([]byte(`[1,2]`)); err == nil {
		t.Fatal("want error for array")
	}
	if f, err := FieldsOf([]byte(`null`)); err != nil || f != nil {
		t.Fatalf("null: %v %v", f, err)
	}
}

func TestHtmlText(t *testing.T) {
	cases := map[string]string{
		"a &amp; b": "a & b",
		"<b>粗</b>体": "粗体",
		"行1<br>行2":  "行1\n行2",
		"&nbsp;空格":  " 空格",
		"plain":     "plain",
	}
	for in, want := range cases {
		if got := htmlText(in); got != want {
			t.Errorf("htmlText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindSite(t *testing.T) {
	sites := []*Site{{Key: "a"}, {Key: "b"}}
	if s := FindSite(sites, "b"); s == nil || s.Key != "b" {
		t.Fatal("FindSite failed")
	}
	if FindSite(sites, "zz") != nil {
		t.Fatal("want nil")
	}
}
