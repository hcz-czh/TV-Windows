# 07 · 数据模型（Java bean → Go struct 字段对照）

对应 Android：`app/src/main/java/com/fongmi/android/tv/bean/*.java`

## 0. 通用约定

- 所有结构体的 JSON tag 同时兼容 **JSON 别名**（苹果 CMS 下划线风格）与原字段名（驼峰），用自定义 `UnmarshalJSON` 处理多别名。
- 枚举型整数（`type`/`parse`/`searchable`）用 `int`，**不要用 bool**，因为协议里 `1/0` 与缺省语义不同。
- 保留「零值即缺省」的判断：如 `Site.Searchable` 的零值是 `1` 而非 `0`，必须在解析后校正。

## 1. `Site`

| Java 字段 | Go 字段 | JSON | 类型 | 备注 |
|---|---|---|---|---|
| key | Key | `key` | string | 主键 |
| name | Name | `name` | string | |
| lang | Lang | `lang` | string | 简繁转换用 |
| api | API | `api` | string | |
| ext | Ext | `ext` | string | 对象/数组 → 序列化成字符串 |
| jar | Jar | `jar` | string | 空则取全局 spider |
| click | Click | `click` | string | |
| playUrl | PlayURL | `playUrl` | string | 网页源跳转前缀 |
| type | Type | `type` | int | 0/1/2/3/4 |
| hide | Hide | `hide` | int | |
| indexs | Indexs | `indexs` | int | |
| timeout | Timeout | `timeout` | int(秒) | 转毫秒时 `max(1,n)*1000` |
| searchable | Searchable | `searchable` | int | 默认 1 |
| changeable | Changeable | `changeable` | int | 默认 1 |
| quickSearch | QuickSearch | `quickSearch` | int | 默认 1 |
| danmaku | Danmaku | `danmaku` | int | 默认 1 |
| categories | Categories | `categories` | []string | 首页过滤按 typeName |
| header | Header | `header` | map[string]string | |
| style | Style | `style` | Style | |

Go 侧方法：
```go
func (s *Site) FetchExt(ctx) (string, error)  // Ext 以 http 开头则 GET
func (s *Site) Spawn(ctx, loader) (spider.Spider, error)
func (s *Site) Normalize()                     // 修正默认值
```

## 2. `Parse`

| Java | Go | JSON | 备注 |
|---|---|---|---|
| name | Name | `name` | |
| type | Type | `type` | 0 常规 / 4 god |
| url | URL | `url` | `UrlUtil.convert` 过 |
| ext | Ext | `ext` | `Ext{Flag []string, Header map[string]string}` |

`Ext.URL()`（`extUrl()`）：当 url 含 `?` 且 ext 非空时追加 `cat_ext=<base64(ext) URL_SAFE>`。

`Parse.God()` = `&Parse{Type: 4}`。

**`Config.Parses` 非空时，头部插入 `Parse.God()`**。

## 3. `Result`

```go
type Result struct {
    Types     []*Class                    // json:"class"   xml:"class>ty"
    List      []*Vod                      // json:"list"    xml:"list>video"
    Filters   map[string][]*Filter        // json:"filters"
    URL       *URL                        // json:"url"
    Header    map[string]string           // json:"header"
    Msg       string                      // json:"msg"
    Web       *Web                        // json:"web"
    Danmaku   []*Danmaku                  // json:"danmaku"
    Subs      []*Sub                      // json:"subs"
    Skips     []*SkipSegment              // json:"skips"
    PlayURL   string                      // json:"playUrl"
    Artwork   string                      // json:"artwork"
    JxFrom    string                      // json:"jxFrom"
    Flag      string                      // json:"flag"
    Desc      string                      // json:"desc"
    Format    string                      // json:"format"
    Click     string                      // json:"click"
    Key       string                      // json:"key"
    Position  *int64                      // json:"position"
    PageCount *int64                      // json:"pagecount"
    Parse     *int                        // json:"parse"
    Code      *int                        // json:"code"
    Jx        *int                        // json:"jx"
    Drm       *Drm                        // json:"drm"
    Timeshift *Timeshift                  // json:"timeshift"
}
```

构造：
```go
func FromJSON(body []byte) (*Result, error)
func FromXML(body []byte) (*Result, error)
func FromType(t int, body []byte) (*Result, error)   // t==0 → XML，否则 JSON
func Empty() *Result
func Error(msg string) *Result
```

注意 `Result.URL` 需要一个能吃掉 `string` / `[]any`(两两配对) / `object` 三形态的 `UnmarshalJSON`。

## 4. `Vod`

| Go | JSON 别名 | XML | 备注 |
|---|---|---|---|
| ID | `vod_id` | `id` | |
| Name | `vod_name` | `name` | |
| Type | `type_name` | `type` | 分类名 |
| Pic | `vod_pic` | `pic` | 相对地址需 resolve |
| Note | `vod_remarks` | `note` | 「HD」「全12集」 |
| Year | `vod_year` | `year` | |
| Area | `vod_area` | `area` | |
| Director | `vod_director` | `director` | |
| Actor | `vod_actor` | `actor` | |
| Des | `vod_content` | `des` | CDATA 简介 |
| PlayFrom | `vod_play_from` | — | `$$$` 分隔 |
| PlayURL | `vod_play_url` | — | `$$$` / `#` / `$` 三级 |
| PlayID | `vod_play_id` | — | |
| Tag | `vod_tag` | — | |
| Action | `action` | — | |
| Cate | `cate` | — | |
| Style | `style` | — | |
| Land | `land` | — | |
| Circle | `circle` | — | |
| Ratio | `ratio` | — | |
| Flags | — | `dl>dd` | XML 专用，`@flag` + Text |

```go
func (v *Vod) Prepare()    // 等价于 Vod.setFlags()，见 02 §3.4
func (v *Vod) Site() *Site // 由调用方回填
```

## 5. `Flag` / `Episode`

```go
type Flag struct {
    Flag     string     `json:"flag"`
    Show     string     `json:"show"`
    URLs     string     `json:"urls"`
    Episodes []*Episode `json:"episodes"`
    Selected bool       `json:"-"`
    Position int        `json:"-"`      // 默认 -1
}

type Episode struct {
    Name   string `json:"name"`
    Desc   string `json:"desc"`
    URL    string `json:"url"`
    Number int    `json:"-"`
}
```

`Episode.Number` = `Util.GetNumber(name)`：从名称里取第一个数字，无则 `-1`（用于「下一集」定位）。

## 6. `Class` / `Filter` / `Value`

```go
type Class struct {
    TypeID   string    // json:"type_id" | "id"     xml:@id
    TypeName string    // json:"type_name" | "name" xml:text
    TypeFlag string    // json:"type_flag"
    Filters  []*Filter // 由 setTypes 合并进来
    Land     *int
    Circle   *int
    Ratio    *float64
    Selected bool
}

type Filter struct {
    Key   string   `json:"key"`
    Name  string   `json:"name"`
    Init  string   `json:"init"`
    Value []*Value `json:"value"`
}

type Value struct {
    N string `json:"n"`
    V string `json:"v"`
}
```

## 7. `Config` / `Depot` / `Live` / `Channel` / `Group`

```go
type Config struct {
    ID    int    // 本地记录主键
    Type  int    // 0 vod / 1 live / 2 wall
    Time  int64
    URL   string
    JSON  string
    Name  string
    Logo  string
    Home  string   // 首页默认站点的 key
    Parse int
    // transient
    Notice  string
    Danmaku string
    Service *Service
}

type Depot struct {
    URL  string `json:"url"`
    Name string `json:"name"`
}

type Live struct {
    Name   string
    URL    string
    API    string
    Ext    string
    Jar    string
    Click  string
    Logo   string
    EPG    string
    UA     string
    Origin string
    Referer string
    Groups []*Group
}

type Group struct {
    Name     string
    Channels []*Channel
}

type Channel struct {
    Name         string
    URLs         []string
    Number       int
    Logo         string
    EPG          string
    UA           string
    Click        string
    Format       string
    Origin       string
    Referer      string
    TVGID        string
    TVGName      string
    Catchup      *Catchup
    Timeshift    *Timeshift
    Header       map[string]string
    Parse        int
    Drm          *Drm
}
```

## 8. 辅助结构

```go
type Header struct {          // config.headers[]
    Host   string            `json:"host"`
    Header map[string]string `json:"header"`
}

type ProxyRule struct {       // config.proxy[]
    Name  string   `json:"name"`
    Hosts []string `json:"hosts"`
    URLs  []string `json:"urls"`
}

type Rule struct {            // config.rules[]
    Name    string   `json:"name"`
    Hosts   []string `json:"hosts"`
    Regex   []string `json:"regex"`
    Script  string   `json:"script"`
    Click   string   `json:"click"`
    Exclude []string `json:"exclude"`
}

type Service struct {
    Subtitle    map[string]string `json:"subtitle"`
    Translation *Translation      `json:"translation"`
}

type Catchup struct {
    Replace string `json:"replace"`
    Source  string `json:"source"`
}

type Timeshift struct {
    // 时移参数，见 Android bean/Timeshift.java
}

type Drm struct {
    // 加密方案参数，见 Android bean/Drm.java
}

type Web struct {
    URL    string `json:"url"`
    UserAgent string `json:"userAgent"`
    // ...
}
```

## 9. 持久化

Android 用 Room（`AppDatabase` + `Migrations`）。Go 侧建议：

| 表 | 用途 | 实现 |
|---|---|---|
| `config` | 订阅历史（url/type/name/logo/home） | SQLite（modernc.org/sqlite，纯 Go）或 JSON 文件 |
| `keep` | 收藏 / 追剧 | 同上 |
| `history` | 播放进度（vodId, flag, epIdx, position） | 同上 |
| `site_state` | 每个站点的 searchable/changeable 用户覆盖 | 同上 |
| `local_kv` | spider 的 `host.local` | 文件：`sites/<key>/local.json` |
| `cache` | spider 的 `host.cached` | 文件：`cache/<sha256>.bin` + `.meta` |

**P0–P2 阶段用 JSON 文件即可**，P3 再换 SQLite（避免过早引入迁移复杂度）。数据库要提供 `Migrations` 等价的版本迁移机制。

## 10. 时间与编号约定

- `Site.Timeout` / `NetOptions.Timeout` 全部用毫秒存，秒→毫秒在解析时一次性转换。
- `Episode.Number` 与 `Channel.Number` 都是「人类可见编号」，仅用于显示与「下一集」，不参与排序。
- 播放位置用 `time.Duration`；持久化用秒（int64）以兼容 Android 数据。

## 11. 验收用例

| 用例 | 期望 |
|---|---|
| JSON `vod_id` 与 XML `id` | 都能解到 `Vod.ID` |
| `vod_play_from` 缺失但 `dl>dd` 存在 | `Flags` 来自 dd |
| `"url": ["n1","u1","n2","u2"]` | `URL.Len()==2`，`V(0).N=="n1"` |
| `timeout: 0` | 归一为 1000ms |
| 空 `sites: []` | 不 panic，返回空列表 |
| 未知字段 | 忽略，不报错 |
