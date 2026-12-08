# 02 · Site API 协议（type 0/1/2/3/4 分发）

对应 Android：`app/src/main/java/com/fongmi/android/tv/api/SiteApi.java`（386 行）
这是整个协议的**核心**：所有点播源（无论苹果 CMS、Web API、还是 Spider）最终都归一到同一个 `Result` 结构。

## 1. 统一入口

```
call(site, params):                     // 只有 type 0/1 会用
  if extend != "": params["extend"] = extend
  if len(extend) <= 1000:  GET  site.api?<params>  with site.header
  else:                    POST site.api  body=<params>  with site.header
```

**1000 字符阈值是协议事实**（`extend.length() <= 1000`），不能改。`extend` 通常是把站点 `ext` 原样回传；spider 站点则由 spider 自己处理。

## 2. 五个主流程

### 2.1 首页 `homeContent(site)`

```
switch:
  type == 3:
      r1 := spider.homeContent(true)          // 分类树
      r2 := spider.homeVideoContent()         // 首页推荐视频（可选）
      if r2.list 非空: r1.list = r2.list
      result = r1
  type == 4:
      result = Result.fromJson(call(site.fetchExt(), {filter:"true"}))
  default:
      result = readResult(site, GET site.api)      // 按 type 选 XML/JSON
      result.list = fetchPic(site, result)         // 批量补图
setTypes(site, result)                                // 合并 filters + 按 categories 过滤
```

`setTypes`：
1. 若 `result.filters` 非空，把每个 `typeId` 对应的 `Filter[]` 挂到同名 `Class` 上
2. 若 `site.categories` 非空，只保留 `typeName` 在列表内的分类，并按 `site.categories` 顺序重排；过滤后为空则保留原样

### 2.2 分类 `categoryContent(key, tid, page, filter map, extend)`

```
switch:
  type == 3:  spider.categoryContent(tid, page, filter, extend)
  type == 4:  params["ext"] = base64(json(filter), URL_SAFE)     // note: ext 而非 extend
  type == 1 && extend != "": params["f"] = json(filter)
  default:    (无额外参数)
params["ac"] = type == 0 ? "videolist" : "detail"
params["t"]  = tid
params["pg"] = page
```

### 2.3 详情 `detailContent(key, id, builtin bool)`

```
if key == "push_agent" && id 是预览模式: 走 SpiderTestSession 预览
if key == "local_file":                 directDetail(id)      // 本地文件直接拼 Flag
isPush := key == "push_agent" && Source.isPush(id)
if isPush: id = id[7:]                                       // 去掉 "push://"
if key == "push_agent" && builtin && !isPush: directDetail(id)

switch:
  type == 3: spider.detailContent([id])
  default:   params = {ac: ac(type), ids: id?}
if isPush: vod.id = 原始 id (带 push:// 前缀)
result.vod.flags = parseFlags(vod)        // vod_play_from/url 或 vodFlags 展开成 Flag[]
```

`directDetail`（`push://`/`local_file` 无 API 场景）：造一个 `Vod`，`pic=push_image`，正文按 `\R` 拆成多行，每行一个 `Episode`，编号 `%02d`。若某行形如 `标题$URL` 且 `isNamedLine` 为真，则拆成「标题 + 地址」。

`isNamedLine(url)` 判定：无 `$` → false；`$` 位置 < 第一个 `:` → true；有 `://` 时 `$` 位置 < scheme 位置 → true；否则看 `$` 之后是否匹配推送地址正则。

### 2.4 播放 `playerContent(key, flag, id, builtin, qualityPosition)`

```
Source.prepareVodPlayback()                  // 清空上一轮的 pending
r := loadPlayerContent(...)
if qualityPosition >= 0: r.url.set(qualityPosition)
r.url = Source.fetch(r, id)                  // 走 extractor 链（push/video/webview/strm/tvbus/...）
```

`loadPlayerContent`：

```
id = SourceUrl.original(id)                  // "source://episode?...&id=" → 取 id 参数
switch:
  type == 3:
      r = Result.fromJson(spider.playerContent(flag, id, vodka.flags))
      r.vod.flags = parseFlags(r.vod)
      if flag == "": flag = r.vod.flags[0]
      r.header = site.header;  r.key = key
  type == 4:
      r = Result.fromJson(call(site, {play: id, flag: flag}))
      ...同上
  default:                                    // type 0/1/2：id 本身就是播放地址
      r.url      = id
      r.key      = key
      r.flag     = flag
      r.header   = site.header
      r.playUrl  = site.playUrl               // 网页源跳转前缀
      r.parse    = (Sniffer.isVideoFormat(id) && playUrl == "") ? 0 : 1
```

`parse` 语义：`0` = 地址可直连播放；`1` = 需要「解析」（嗅探/WebView/第三方解析）。

### 2.5 搜索 `searchContent(site, keyword, quick, page)`

```
keyword = Trans.convert(keyword, site.lang)   // 简繁转换
switch:
  type == 3:
      if page != "1": spider.searchContent(keyword, quick, page)
      else:           spider.searchContent(keyword, quick)
  default:
      params = {wd: keyword, quick: str(quick), extend: ""}
      if page != "1": params["pg"] = page
每个 vod.site = site
```

注意：**`page == "1"` 时不传 `pg`**，这是很多 CMS 的行为差异点，必须照抄。

### 2.6 动作 `action(key, action)`

```
type == 3: Result.fromJson(spider.action(action))    // action 通常是一个 URL，spider 自己决定
type == 4: Result.fromJson(GET action)
else:      Result.empty()
```

用于「加载更多分类」「切换线路」等页面内动态请求。

### 2.7 批量补图 `fetchPic(site, result)`

仅在 `type <= 2` 且 `list` 非空且**第一个 vod 的 pic 为空**时触发：

```
if site.categories 非空: ids = {vod.id | vod.typeName in site.categories}
else:                    ids = {vod.id}
if ids 空: result.clear(); return empty
r := parseResult(site, call(site, {ac: ac(type), ids: join(",", ids)}))
if r.list 空: result.clear()
return r.list
```

## 3. 响应解析

```
parseResult(site, baseURL, body):
  r := Result.fromType(site.type, body)
  if site.type in {0, 1}: for each vod: resolvePic(vod, baseURL)
```

`Result.fromType(type, body)`：`type == 0` → XML（`<rss>`），否则 JSON。

### 3.1 `resolvePic`（相对图片地址回填）

图片可能是 `pic.png@Headers=xxx`、`/upload/a.jpg@Referer=...` 这类**带后缀**的形式：

```
if pic == "" or 已含 scheme: skip
idx := 第一个 @Headers= / @Cookie= / @Referer= / @User-Agent= 的位置
head := pic[:idx] ; suffix := pic[idx:]
resolved := baseURL.ResolveReference(head)
vod.pic = resolved + suffix
```

Go 实现：`net/url.Parse` + `ResolveReference`；若 `head` 以 `//` 开头按 scheme-relative 处理。

### 3.2 XML（苹果 CMS，type 0）

```xml
<?xml version="1.0" encoding="utf-8"?>
<rss version="5.1">
  <list page="1" pagecount="500" pagesize="20" recordcount="10000">
    <video>
      <id>123</id><tid>1</tid><name>片名</name><type>动作片</type>
      <pic>https://.../a.jpg</pic><lang>国语</lang><area>大陆</area>
      <year>2024</year><state>0</state><note>HD</note>
      <actor>...</actor><director>...</director><dl><dd flag="ffm3u8"><![CDATA[第1集$https://...m3u8#第2集$https://...]]></dd></dl>
      <des><![CDATA[剧情简介]]></des>
    </video>
  </list>
  <class><ty id="1">动作片</ty><ty id="2">喜剧片</ty></class>
  <filters>...</filters>
</rss>
```

映射到 `Vod`：`id←id, name←name, type←type, pic←pic, note←note, year←year, area←area, director←director, actor←actor, des←des`；`<dl><dd flag="X">` → `vodFlags[]`（`flag` 属性 + CDATA 文本）。

### 3.3 JSON（type 1 / 3 / 4）

```jsonc
{
  "class": [ {"type_id": 1, "type_name": "电影"} ],
  "filters": { "1": [ {"key":"area","name":"地区","value":[{"n":"全部","v":""}]} ] },
  "list": [ {"vod_id":1,"vod_name":"x","vod_pic":"","vod_remarks":"HD","type_name":"电影",
             "vod_play_from":"ffm3u8$$$ffm3u8","vod_play_url":"第1集$http://...#第2集$http://..."} ],
  "page": 1, "pagecount": 100, "limit": 20, "total": 2000,
  "msg": "", "code": 0
}
```

### 3.4 `vod_play_from` / `vod_play_url` 展开（**关键**）

```
playUrls  := split(vod.vod_play_url,  "$$$")
playFlags := split(vod.vod_play_from, "$$$")

if len(vod.vodFlags) > 0:                    // XML 的 <dl><dd> 形式
    for each dd: dd.episodes = parseEpisodes(dd.urls)
else:
    for i in range(len(playFlags)):
        if playFlags[i] 非空 && i < len(playUrls) && playUrls[i] 非空:
            flags = append(flags, Flag{flag: playFlags[i], urls: playUrls[i]})
```

**两者互斥**：有 `vodFlags`（XML `dl`）就不再展开 `vod_play_*`。

### 3.5 剧集拆分（`Flag.setEpisodes`）

```
episodes := []
for part in split(urls, "#"):
    kv := split(part, "$")            // limit 2
    if len(kv) == 1: name = "" , url = kv[0]
    else:            name = kv[0], url = kv[1]
    if name == "": name = sprintf("%02d", index+1)
    episodes = append(episodes, {name: name, url: url})
```

注意 `$` 只切第一处（limit 2），因为推送地址里可能含 `$`。

### 3.6 `url` 字段（播放地址容器）

`Result.url` 不是字符串而是 `Url` 类型，支持多线路：

```jsonc
"url": "https://a.m3u8"                                          // 单线路
"url": ["线路1","https://a.m3u8","线路2","https://b.m3u8"]        // 扁平数组，两两配对
"url": {"线路1":"https://a.m3u8"}                                // 对象
```

Go 侧 `Url` 需要自定义 `UnmarshalJSON` 覆盖这三种形态，并提供 `V()`（取当前 position 的值）、`Add`、`Set(position)`（夹取到 `size-1`）。

## 4. 站点类型分流对照表

| 场景 | type | api | 额外参数 | 响应 |
|---|---|---|---|---|
| 苹果 CMS | 0 | `.../api.php/provide/vod/` | `ac=videolist&t=&pg=&wd=&ids=` | XML |
| JSON API | 1 | `.../api.php/provide/vod/` | `ac=detail&t=&pg=&wd=&f={filter}` | JSON |
| 纯网页 | 2 | 搜索页 URL | `wd=` | 无（走 WebView 嗅探） |
| Spider | 3 | `csp_xxx.jar` / `xxx.js` / `node:xxx` / `xxx.py` | 无 | spider 自行返回 |
| 仅解析 | 4 | `ext`（base64 的 extend） | `filter=true` / `ext=<b64>` / `play=&flag=` | JSON |

## 5. Go 接口草案

```go
package site

type API struct {
    HTTP *net.Client
    Loader *spider.Loader      // type 3
}

func (a *API) Home(ctx context.Context, s *model.Site) (*model.Result, error)
func (a *API) Category(ctx context.Context, s *model.Site, tid, page string, filter model.FilterVals, extend string) (*model.Result, error)
func (a *API) Detail(ctx context.Context, s *model.Site, id string, builtin bool) (*model.Result, error)
func (a *API) Player(ctx context.Context, s *model.Site, flag, id string, qualityPos int) (*model.Result, error)
func (a *API) Search(ctx context.Context, s *model.Site, keyword string, quick bool, page string) (*model.Result, error)
func (a *API) Action(ctx context.Context, s *model.Site, action string) (*model.Result, error)

// call：实现 1000 字符阈值 + GET/POST 切换
func (a *API) call(ctx context.Context, s *model.Site, params url.Values, extend string) ([]byte, error)
```

`Result` 的 `Vod.Flags` 在 `UnmarshalJSON` 之后由 `Prepare()` 统一展开（对应 Android 的 `Vod.setFlags()`），不要分散在各个流程里。

## 6. 验收用例

| 用例 | 期望 |
|---|---|
| type 0 首页 | 分类树 + 视频列表，相对图片被补成绝对 |
| type 1 分类翻页 | 请求含 `ac=detail&t=X&pg=2`，过滤时含 `f={"area":"大陆"}` |
| type 1 搜索第 1 页 | **不含 `pg`** |
| extend 长度 1001 | 改用 POST，body 为表单 |
| 详情 XML `<dl><dd flag>` | `Flags` 来自 dd，不来自 `vod_play_from` |
| 详情 `vod_play_from="a$$$b"` | 生成 2 个 Flag，空串 flag 被跳过 |
| 剧集 `第1集$http://x?a=$b` | 名称=`第1集`，地址=`http://x?a=$b` |
| 播放 type 1 | `url=id`，`parse` 由 `isVideoFormat` 决定 |
| type 4 分类 | 请求含 `ext=<base64(filter)>` |
