# 01 · 订阅配置协议

对应 Android：`app/src/main/java/com/fongmi/android/tv/api/config/{BaseConfig,VodConfig,LiveConfig,WallConfig}.java` + `catvod/src/main/java/com/github/catvod/utils/Decoder.java`

订阅地址既可以是一个「接口文件」，也可以是**一个纯文本直播源**（M3U/TXT）。类型由订阅所在的配置槽决定：
`VOD=0`（点播 JSON）、`LIVE=1`（点播或直播 JSON / 纯文本）、`WALL=2`（壁纸 JSON）。

## 1. 加载流程

```
load(url):
  body := httpGet(url)                    // 带 headers / proxy / doh
  body := Decoder.verify(body)            // 见 §2，可能先 base64 或 AES 解一层
  if body trim 不以 '{' 开头 -> 视为纯文本直播源
      Live{name: nameOf(url), url: url}  +  LiveParser.text(body)
      return
  obj := JSON(body)
  if obj has "msg":      throw Exception(obj.msg)       // 订阅方主动报错
  if obj has "urls":                                    // Depot 链（多配置聚合）
      depots := Depot.arrayFrom(obj.urls)
      if depots empty: throw Exception("Depot urls is empty")
      load(depots[0])
      Config.delete(url)                                // 从本地记录里移除这个中转地址
      return
  parseConfig(obj)
```

`Decoder.getJson` 在解析失败时抛出 `"Decode failed"`，Go 侧对应用可辨识的 `ErrDecodeFailed`。

### 1.1 Depot 链

```json
{ "urls": [ { "name": "线路一", "url": "https://a.example/vod.json" },
            { "name": "线路二", "url": "https://b.example/vod.json" } ] }
```

Android 只取 `urls[0]`，并把原 URL 从「已保存配置」里删掉。Go 侧按同样语义：取第一个、删除中转项、递归加载（需限制递归深度 ≤ 8 防环）。

## 2. 传输层解码（`Decoder.java`，**必须移植**）

三级判断，顺序固定：

```
verify(body):
  if Decoder.isJsonObject(body): return Decoder.fix(body)        // 已经是 JSON 对象字面量
  if body contains "**":        return Decoder.fix(base64(去掉前 8 位前缀后的剩余))
  if body startsWith "2423":    return Decoder.fix(cbc(body))
  return body
```

**① `**` 前缀 base64** —— 真实串形如 `AbCdEfGh**eyJzaXRlcyI6...`：正则 `[A-Za-z0-9]{8}\*\*` 匹配到前缀，丢弃前缀（含 `**`），对剩余部分做标准 base64 解码（宽松：忽略非字母数字字符）。

**② `2423…` AES-CBC** —— 依赖参数全部**内嵌在密文里**：

| 项 | 位置 |
|---|---|
| 标志 | 前 4 字符 `2423` |
| payload | `[4, len-26)`（十六进制串） |
| key | 中段 `$#` 与 `#$` 之间 |
| iv | 末尾 13 字符 |

解密算法：先 `hexDecode(payload)` 得到密文字节，`AES/CBC/PKCS5Padding`，key = UTF-8 字节（16/24/32 长度决定 AES-128/192/256），iv = UTF-8 字节（必须 16）。输出 UTF-8 字符串。

> 说明：Android 用的是 `Crypto.aes2Decrypt(data, key, iv)`，即标准 AES-CBC + PKCS7。Go 用 `crypto/aes` + `cipher.NewCBCDecrypter` + 去 PKCS7 填充。

**③ `fix(body)`（引用重写）** 在 JSON 字符串整体上做替换，然后重新序列化：

| 原串 | 替换为 | 目的 |
|---|---|---|
| `"./` (出现的 JSON 字符串值里) | 相对订阅 URL 解析后的绝对地址 | 让 `"./spider.js?ext=x"` 变成 `https://host/spider.js?ext=x` |
| `../` | 同上，向上一级解析 | |
| `__JS1__` | `./` | 旧协议兼容写法 |
| `__JS2__` | `../` | 同上 |

Go 实现建议：不要用字符串正则直接替换 JSON，而是 `json.Unmarshal` → 递归遍历所有字符串值 → 对以 `./`、`../`、`__JS1__`、`__JS2__` 开头的值做 `url.ResolveReference` → 再序列化。这样天然避免破坏 JSON 结构。注意 Android 的实现是「先全局字符串替换再 parse」，对 `./` 出现在普通描述文本里会误伤——Go 版**可以更严格**（只在引用型字段 `spider/sites[].api/sites[].ext/sites[].jar/lives[].api/lives[].ext/lives[].jar/parses[].url` 上解析），因为这不会破坏兼容性，只会减少误改。

## 3. 点播配置 JSON 结构（`sites`）

```jsonc
{
  "spider": "https://host/spider.jar",          // 全局 jar（type 3 的默认 jar 来源）
  "logo": "https://host/logo.png",
  "notice": "公告文本",
  "danmaku": "https://host/danmaku.json",       // 弹幕接口配置
  "wallpaper": "https://host/wall.json",        // 或内联对象
  "service": { "subtitle": {...}, "translation": {...} },

  "sites": [
    {
      "key": "unique-key",            // 必填，唯一
      "name": "站点名",
      "type": 0,                      // 0 XML / 1 JSON / 2 网页 / 3 spider / 4 仅解析
      "api": "https://host/api.php/provide/vod/",
      "ext": "...",                    // spider 扩展参数；以 http 开头则视为远程地址
      "jar": "https://host/spider.jar",
      "playUrl": "https://host/player/?url=",   // 纯网页源的播放跳转前缀
      "searchable": 1, "changeable": 1, "quickSearch": 1, "hide": 0, "indexs": 0,
      "timeout": 30,                   // 秒；实际毫秒 = max(timeout,1)*1000
      "categories": ["电影", "剧集"],   // 首页只显示这些分类（按 typeName 匹配）
      "header": { "User-Agent": "..." },
      "click": "...", "style": {...}
    }
  ],

  "parses": [
    { "name": "解析名", "type": 0, "url": "https://jx/?url=", "ext": {"flag": ["qq"], "header": {}} }
  ],

  "flags": ["qq", "youku", "mgtv", "bilibili"],   // 供 spider.playerContent 的 vipFlags
  "lives": [ { "name": "直播源", "url": "https://host/live.m3u", "api": "...", "epg": "..." } ],

  "headers": [ { "host": "a.com", "header": {"Referer": "https://a.com/"} } ],
  "proxy":   [ { "name": "p1", "hosts": ["a.com"], "urls": ["http://1.2.3.4:8080"] } ],
  "rules":   [ { "name": "r", "hosts": ["a.com"], "regex": ["<a>"], "script": "..." } ],
  "hosts":   ["a.com=1.2.3.4"],
  "doh":     [ { "name": "google", "url": "https://dns.google/dns-query" } ],
  "ads":     ["ads.example.com"]
}
```

### 3.1 字段解析规则（`VodConfig.initList/initSite/initParse`）

| 键 | 去向 | 规则 |
|---|---|---|
| `headers` | `Header{Host, Header{}}[]` | host→header 映射，注入所有请求 |
| `proxy` | `Proxy{Name, Hosts[], Urls[]}` | `urls` 逐个解析成 `http://` 或 `socks5://` |
| `rules` | `Rule{Name, Hosts[], Regex[], Script, Click, Exclude}` | 正则**惰性编译**，编译失败只记日志不中断 |
| `hosts` | DNS 覆写 | 静态 host→IP |
| `doh` | 自定义 DoH 端点 | 优先级低于 `hosts` 高于系统 DNS |
| `flags` | `VodConfig.flags []string` | 透传给 spider 的 `vipFlags` |
| `sites[].ext` | 站点扩展 | 值以 `http` 开头 → **视为远程地址，`fetchExt()` 时 GET 拉取**；数组/对象则原样 JSON 序列化成字符串 |
| `sites[].jar` | 站点 jar | 空则用全局 `spider` |
| `parses` | 解析器列表 | 非空时**在头部插入 `Parse.god()`（type 4）** 作为「直连」选项 |

`sites` 去重规则：按 `key` 去重（`distinct`），然后与本地已保存的 `Site` 表按 `key` 做 sync（保留用户改过的 `searchable/changeable`），`home` 字段指定首页默认站点（按 key 匹配），否则取第一个。

### 3.2 type 取值语义（贯穿整个协议）

| type | 含义 | `ac` 参数 | 说明 |
|---|---|---|---|
| 0 | 苹果 CMS XML | `videolist` | `<rss><list><video>`，参数 `t/pg/wd/ids` |
| 1 | JSON Web API | `detail` | 同参数，另加 `f`（过滤器 JSON） |
| 2 | 纯网页 | — | 只做搜索跳转 + 嗅探 |
| 3 | Spider | — | 交给 `internal/spider` |
| 4 | 仅解析（god） | — | `ext` 是 **extend 的 base64**；`homeContent` 用 `call(fetchExt(), {filter:"true"})` |

## 4. 直播配置

### 4.1 JSON（与点播同壳）

`lives` 数组，每个 `Live`：

```
name, url, api, ext, jar, click, logo, epg, ua, origin, referer, playerType, ...
```

若订阅体是 JSON 且带 `lives`，走 `LiveConfig.parseConfig`；`lives[]` 的 `url` 可以再指向 M3U/TXT。

### 4.2 纯文本 M3U（`LiveParser.start`）

判定：正则 `^(?!.*#genre#).*#EXTM3U`（MULTILINE）命中即为 M3U。

```
#EXTM3U url-tvg="https://epg.example/e.xml" x-tvg-url="..."
#EXTINF:-1 tvg-id="1" tvg-name="CCTV1" tvg-logo="http://..." tvg-chno="1" group-title="央视" catchup="default" catchup-source="http://.../{utc}" catchup-replace="a/b",CCTV-1 综合
http://example.com/live.m3u8
```

解析规则（逐条对应 Android）：

| 属性 | 作用 |
|---|---|
| `http-user-agent` | `Channel.UA` |
| `catchup` / `catchup-source` / `catchup-replace` | 回看模板与替换规则（见 `05`） |
| `tvg-chno` | 频道号 |
| `tvg-logo` / `tvg-name` / `tvg-id` | 台标 / 名称 / EPG 标识 |
| `tvg-url` / `url-tvg` | EPG 地址 |
| `group-title` | 分组名 |
| `#EXTINF` 行最后一个 `,` 之后 | 频道显示名 |

媒体行：`url|Header1=V1&Header2=V2`，按 `|` 切 **limit 2**，右侧解析为请求头。`#EXTVLCOPT:http-user-agent=xxx` / `http-referrer` 同样生效。

### 4.3 纯文本 TXT

```
央视频道,#genre#
CCTV-1,http://a/live.m3u8
CCTV-2,http://b/live.m3u8

卫视频道,#genre#
湖南卫视,http://c/live.m3u8|User-Agent=okhttp
```

规则：含 `,` 的行按第一个 `,` 拆「名称,地址」；以 `#genre#` 结尾的行是分组标题；空行忽略；`#` 开头非 `#genre#` 视为注释。

### 4.4 分组后处理（`LiveApi.parse`）

1. 每组用 `LiveParser.start` 解析出 `Channel` 列表，丢弃空组
2. 把用户「收藏/置顶」的频道组插到最前面（若第一组不是收藏组）
3. 频道按出现顺序编号（`Channel.number`）

## 5. 壁纸配置（WALL=2）

结构最简单：`{ "wallpaper": "url" }` 或 `{ "wallpaper": ["url1","url2"] }`。Go 侧 P3 之前只需占位，不做实现。

## 6. Go 侧接口草案

```go
package config

type Kind int
const (Vod Kind = 0; Live Kind = 1; Wall Kind = 2)

type Loader struct {
    Net      *net.Client
    Decode   decode.Strategy   // verify + fix
    Store    *store.Store      // 已加载配置缓存
    Depth    int               // depot 递归保护
}

// Load 按 kind 语义加载并填充 target（*VodConfig / *LiveConfig / *WallConfig）
func (l *Loader) Load(ctx context.Context, rawURL string, kind Kind) error

func (l *Loader) loadVod(ctx context.Context, obj *model.VodJSON) error
func (l *Loader) loadLive(ctx context.Context, body []byte) error
```

## 7. 验收用例

| 输入 | 期望 |
|---|---|
| 普通 JSON 订阅 | 解析出 sites/parses/flags，无解码步骤 |
| `AbCdEfGh**eyJ...` | base64 解出 JSON |
| `2423…$#key#$…`（26 尾） | AES-CBC 解出 JSON |
| `{"msg":"已失效"}` | 返回错误，文案 `已失效` |
| `{"urls":[{"url":"..."}]}` | 递归加载第一个并删除中转记录 |
| `{"urls":[]}` | 错误 `Depot urls is empty` |
| 纯文本 M3U | 走 LiveParser，不报 JSON 错 |
| `spider:"./spider.js?ext=x"` | 重写为绝对 URL |
