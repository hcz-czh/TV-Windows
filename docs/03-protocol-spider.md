# 03 · Spider 契约与宿主桥（host.*）

对应 Android：
- `catvod/src/main/java/com/github/catvod/crawler/Spider.java`（Java 侧抽象类）
- `quickjs/src/main/assets/js/lib/{catvod.js,spider.js,net.js,dialog.js}`（JS 侧基类与包装）
- `quickjs/src/main/java/com/fongmi/quickjs/method/Global.java`（宿主桥 `bind()` 全清单）

Windows 版**必须实现同一套契约**，才能直接跑现有的 JS 源包。

## 1. Spider 方法契约

| 方法 | 输入 | 输出（JSON） | 说明 |
|---|---|---|---|
| `init(extend)` | `site.ext` | 无返回值 | 初始化；失败抛异常 |
| `homeContent(filter bool)` | — | `{"class":[...]}` 或 `{}` | 分类树 |
| `homeVideoContent()` | — | `{"list":[...]}` | 首页推荐，空则不覆盖 |
| `categoryContent(tid, pg, filter bool, extend)` | 固定 4 参 | `{"list":[...],"page":n,"pagecount":n}` | `extend` 是站点 `ext` |
| `detailContent(ids []string)` | 数组 | `{"list":[vod]}` | 通常只取 `ids[0]` |
| `searchContent(key, quick[, pg])` | `quick` 是 bool | `{"list":[...]}` | **3 参重载仅当 `pg != "1"`** |
| `playerContent(flag, id, vipFlags []string)` | — | `{"parse":0\|1,"url":...,"header":{},"playUrl":""}` | `playUrl` 非空表示需网页播放 |
| `liveContent(url)` | — | **字符串**（非 JSON） | 直播频道表，可返回 M3U 文本 |
| `action(action)` | 字符串 | JSON | 页面内动态请求 |
| `manualVideoCheck()` | — | bool | 是否手动判定视频 |
| `isVideoFormat(url)` | — | bool | 是否视作可直接播放 |
| `proxy(params map)` | `map[string]any` | `[code, contentType, body]` | 本地代理，见 §3 |
| `danmaku(id, emit)` | — | 返回 stop 函数 | 直播弹幕；不支持则抛错 |
| `destroy()` | — | — | 释放资源 |

基类默认实现（Go 侧同样要给默认值）：`homeContent → {"class":[]}`、`homeVideoContent → {"list":[]}`、`categoryContent → {"list":[]}`、`detailContent → {"list":[]}`、`searchContent → {"list":[]}`、`playerContent → {}`、`liveContent → ""`、`action → {}`、`manualVideoCheck/isVideoFormat → false`、`proxy → [404,"text/plain",""]`。

### 1.1 站点路由工具（spider 内部用）

| 方法 | 生成 |
|---|---|
| `proxyUrl()` / `proxyUrl(params)` / `proxyUrl(params, local)` | `http://127.0.0.1:<port>/proxy?do=jar&siteKey=<key>[&...]`，`local=false` 时用 LAN IP |
| `danmakuUrl(id)` | `spider://<siteKey>/<id>` |
| `link(name, target)` | 本地资产的 `assets://` 映射 |

## 2. JS 侧包装语义（`spider.js` 强制约定）

源包入口必须是 ES module，且 `export default class extends Spider`，否则报
`Spider requires a default class extending Spider`。

宿主侧对返回值的校验（Go 侧要照抄，保证同样的错误可见性）：
- 序列化方法：`homeContent, homeVideoContent, categoryContent, detailContent, searchContent, playerContent, liveContent, action`
- 非序列化（直接调用）：`init, proxy, manualVideoCheck, isVideoFormat`
- `liveContent` 允许返回字符串；其余必须返回对象或数组，否则
  `Spider data must be an object or array`
- `danmaku` 必须返回 stop 函数，否则 `danmaku must return a stop function`
- `destroy()` 先逐个调用 stop，再 `api.destroy()`，多个失败时抛第一个

## 3. `proxy(params)` 协议

spider 可实现 `proxy()` 把远程资源「本地化」：视频分片解密、图片防盗链、自定义 m3u8 重写等。

请求形如 `GET /proxy?do=jar&siteKey=<key>&<params...>`，宿主把 query 解析成 `map[string]any` 传给 spider，返回值是三元组 `[HTTP 状态码, Content-Type, 响应体]`。响应体可以是：
- 字符串（文本）
- 字节数组（二进制）
- `assets://` 之类的内部引用

Go 侧本地服务器必须**流式**返回大文件（视频分片），不能全量读进内存。

## 4. 宿主桥 `host.*` 完整清单

JS 侧通过 `import host from 'catvod:host'` 拿到。下表是需要实现的全部方法（**40 个**），左边是 JS 名，右边是 Go 实现要点。

### 4.1 引用与对话框

| JS 方法 | 签名 | Go 实现 |
|---|---|---|
| `attach(spider, dialogActions)` | — | 绑定 spider 实例引用 + 对话框动作表 |
| `openWeb(json)` | 同步 | 打开内嵌 webview，见 `06` |
| `dialog(json, title)` | **异步 → Promise** | 弹出表单对话框，返回用户输入 |
| `emitDanmaku(topic, json)` | 同步 | 向 UI 推送弹幕 |

### 4.2 网络（核心）

| JS 方法 | 签名 | 备注 |
|---|---|---|
| `req(url, options)` | **异步** | 返回 `{code, headers, content}`；`buffer` 决定 content 类型 |
| `ws(url, options)` | **异步** | WebSocket，回调事件 |
| `download(url, path, options, cb)` | 同步+回调 | 带进度回调、多线程、`maxBytes` 上限 |
| `sleep(ms, id)` | **异步** | → `time.After` |
| `stream(url, options)` | **异步** | 返回 `{code, headers, contentType, stream}` |
| `openStream(url, options, ...)` | **异步** | 返回可 `.read(size)` 的流，size 限 `1..1048576` |
| `streamRead(token, size)` | **异步** | 读一块；重入报 `Stream read already pending` |
| `streamClose(token)` | 同步 | |
| `streamBody(cbData, cbEnd)` | 同步 | 注册流回调 |
| `session()` / `closeSession(id)` | 同步 | 独立 cookie 会话 |
| `getCookie(url, id)` / `setCookie(url, value, id)` | 同步 | 会话级 cookie |
| `getUserAgent()` | 同步 | 默认移动端 UA |

**`options`（`NetOptions`）全部键**：

| 键 | 类型 | 语义 |
|---|---|---|
| `method` | string | `GET/HEAD/POST/PUT/PATCH/DELETE/OPTIONS`（`HEADER` 归一为 `HEAD`，其它报 `Unsupported method`） |
| `postType` | string | `json`（默认）/ `form` / `form-data`，其它报 `Unsupported postType` |
| `body` | string \| []int | 原始 body；数组元素须 0–255，否则 `Raw body bytes must be integers from 0 to 255`；**必须有 `Content-Type`**，否则 `Raw body requires Content-Type` |
| `data` | object | 结构化 body；与 `body` 互斥（`data and body are mutually exclusive`） |
| `headers` | object | 请求头 |
| `params` | object | query；值为数组则展开同名多值；其它非标量报 `Query values must be scalar` |
| `cookie` | string | 附加 Cookie |
| `buffer` | number | `0`→文本、`1\|3`→字节、`2`→base64、其它→空 |
| `redirect` | bool | 是否跟随重定向 |
| `timeout` / `callTimeout` | number(ms) | 连接/整体超时；文本默认 `15000` |
| `ping` / `idle` / `reconnect` | number/bool | WebSocket 保活参数 |
| `maxBytes` | number | 下载上限；`<=0` 报 `Invalid download size limit` |
| `size` | number | 分片大小；`<=0` 报 `Invalid download size` |
| `threads` | number | 下载线程 `0..4`，越界报 `Invalid download threads` |

GET/HEAD 带 body → `Method does not accept a body`；form 类型 `data` 必须是对象。

**错误归一化**（JS 侧 `failure()` 依赖这个形状）：
返回 `{code:"", headers:{}, content:"", error:"<Name>: <文案>"}`，文案固定集合：

| 触发 | 文案 |
|---|---|
| `SSLException` | `TLS verification failed` |
| `SocketTimeoutException` / `InterruptedIOException("timeout")` | `Timed out` |
| 取消（`InterruptedIOException` / `InterruptedException` / `CancellationException`） | `Canceled` |
| `UnknownHostException` | `Host resolution failed` |
| `IllegalArgumentException`（参数非法） | `Invalid request options` |
| 其它 | `Network request failed` |

`<Name>` 是原始异常类名，Go 侧用固定的 Go 错误名（如 `TimeoutError`、`DNSError`）——注意：**这会让依赖具体类名的 JS 源行为略有差异，但文案部分保持一致**，属于已知可接受偏差（记录在 `08-roadmap.md` 的兼容偏差清单）。

### 4.3 套接字

| JS 方法 | 说明 |
|---|---|
| `connect(url, options, cb)` | 建立原始 TCP/TLS 连接，回调事件 `{type:'open'\|'data'\|'close'\|'error', content, binary}` |
| `socketSend(id, data, bytes)` | |
| `socketClose(id, error)` | |

### 4.4 缓存与本地存储

| JS 方法 | 说明 |
|---|---|
| `cached(key, value, ttl, cbData, cbErr, background)` | 内存+磁盘缓存；`ttl` 必须安全非负整数，`stale`/`persist` 为布尔，否则报错；返回非 `true` 时 JS 侧报 `Network cache is unavailable` |
| `peek(key, id)` | 只读缓存 |
| `clearCache(key, id)` | |
| `cacheResolve(token, value, ref)` | 异步 cache 回调完成 |
| `local(get/set/remove, ...)` | 站点级持久化 KV |

### 4.5 工具

| JS 方法 | 语义 |
|---|---|
| `s2t(str)` / `t2s(str)` | 简繁互转 |
| `joinUrl(base, rel)` | URL 拼接 |
| `htmlQuery(html, planJSON)` | **jsoup 声明式查询**，见下 |
| `md5X(str)` / `sha256X(str)` | 哈希 |
| `randomX(n)` | 随机串 |
| `aesX(data, toBase64?, key, isHex?, iv?, mode?, padding?)` | 7 参 AES |
| `desX(...)` | 同签名 DES |
| `rsaX(...)` | 同签名 RSA |
| `proxyUrl(params, local)` | 见 §1.1 |
| `danmakuUrl(siteKey, id)` | `spider://siteKey/id` |

#### `htmlQuery` 计划格式

```jsonc
{
  "queries": {
    "videos": {
      "selector": ".module-item",
      "maxRows": 20,
      "fields": {
        "name":   { "selector": ".module-item-title", "attribute": "text" },
        "pic":    { "selector": "img", "attribute": "data-original" },
        "link":   { "selector": "a", "attribute": "href", "all": false }
      }
    }
  }
}
```

限额（必须照抄，否则恶意源可打爆内存）：
`MAX_INPUT = 2MB`(字符) · `MAX_PLAN = 16KB` · `MAX_QUERIES = 16` · `MAX_ROWS = 1024` · `MAX_FIELDS = 32` · `MAX_OUTPUT = 1MB`

Go 实现：用 `golang.org/x/net/html` 或 `github.com/PuerkitoBio/goquery`（后者 API 与 jsoup 更接近），`attribute` 支持 `text` / `html` / 普通属性名。

## 5. 运行时选择（对应 `BaseLoader.getSpider`）

```
api 前缀判断，顺序不能变：
  "node:"    → NodeRuntime      （Windows 版：不支持，明确报错）
  contains ".py" → PythonRuntime（不支持）
  contains ".js" → JSRuntime     （goja + esbuild，见 04）
  "csp_"     → DexRuntime        （不支持）
  其它       → BuiltinSpider     （Go 内置，按 key 分发）
```

`proxy(params)` 分发同理：`siteKey` 优先；否则看 `do=js` / `do=py` / 其它视为 jar。

## 6. 不支持的运行时如何报错（用户体验）

不要静默失败。加载订阅时对每个 site 预检：

```
if api 以 csp_ 开头  -> Status = "UnsupportedDex"
if api 以 node: 开头 -> Status = "UnsupportedNode"
if api 以 .py 结尾   -> Status = "UnsupportedPython"
```

UI 里这些站点灰显 + 提示「该源使用 DEX/Python 扩展，Windows 版暂不支持（需 ART 运行时）」。同时 `08-roadmap.md` 里保留未来用 `wazero`/WASM 或进程外 Node 补齐的选项。

## 7. Go 接口草案

```go
package spider

type Spider interface {
    Init(ctx context.Context, extend string) error
    Home(ctx context.Context, filter bool) (json.RawMessage, error)
    HomeVideo(ctx context.Context) (json.RawMessage, error)
    Category(ctx context.Context, tid, page string, filter bool, extend string) (json.RawMessage, error)
    Detail(ctx context.Context, ids []string) (json.RawMessage, error)
    Search(ctx context.Context, key string, quick bool, page string) (json.RawMessage, error)
    Player(ctx context.Context, flag, id string, vipFlags []string) (json.RawMessage, error)
    Live(ctx context.Context, url string) (string, error)
    Action(ctx context.Context, action string) (json.RawMessage, error)
    IsVideoFormat(url string) bool
    ManualVideoCheck() bool
    Proxy(ctx context.Context, params map[string]any) ([]byte, string, int, error) // body, contentType, code
    Danmaku(ctx context.Context, id string, emit func(json.RawMessage)) (stop func(), err error)
    Close() error
}

type Loader interface {
    Get(key, api, ext, jar string) (Spider, error)
    Proxy(params map[string]any) (any, error)  // 路由到对应运行时
}
```

## 8. 验收用例

| 用例 | 期望 |
|---|---|
| `import host from 'catvod:host'` | 能取到全部 40 个方法，类型正确 |
| `await this.net.req(url)` 超时 | resolve 出 `{error:"TimeoutError: Timed out"}` 而非 reject |
| `net.req(url, {method:'HEADER'})` | 归一为 HEAD 成功 |
| `net.req(url, {method:'GET', body:'x'})` | `error: "Invalid request options"` |
| `openStream().read(2*1024*1024)` | 抛 `RangeError('Chunk size must be 1..1048576 bytes')` |
| `proxyUrl({do:'x'})` | 抛 `Proxy parameters cannot override routing` |
| `page(items, 2, 20)` | `{list:slice, page:2, pagecount:ceil(total/20)}` |
| spider 返回 `null` | 报 `Spider data must be an object or array` |
| 入口无 default 类 | 报 `Spider requires a default class extending Spider` |
| `csp_*.jar` 站点 | 列表中标记不支持，不崩 |
