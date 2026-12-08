# 05 · 网络层与本地服务

对应 Android：
- `catvod/src/main/java/com/github/catvod/net/{Net,NetOptions,NetRequest,OkHttp}.java`
- `app/src/main/java/com/fongmi/android/tv/server/Server.java` + `Nano.java`（NanoHTTPD fork）
- `app/src/main/java/com/fongmi/android/tv/utils/UrlUtil.java`（scheme 重写）

## 1. 两个用途不同的 HTTP 栈

| 用途 | 特征 |
|---|---|
| **协议请求**（订阅、站点 API、spider 的 `net.req`） | 需要应用级 `headers[]`、`proxy[]`、`hosts` 覆写、`doh`、按站点 `resolver`；受 `maxBytes`/`timeout` 约束 |
| **播放请求**（libmpv 拉流） | 由 mpv 自己发，Go 只负责把 header 传进去（`SetHTTPHeaders`/`SetUserAgent`/`SetReferrer`） |

两者不要混用同一个 `http.Client`。

## 2. 协议请求客户端

### 2.1 构造

```go
type Client struct {
    base     *http.Transport     // 带 Proxy / DialContext / TLSConfig
    jar      http.CookieJar      // 全局 cookie（可被 session 覆盖）
    headers  []Header            // config.headers[]：host -> header
    proxies  []ProxyRule         // config.proxy[]
    hosts    map[string]string   // config.hosts：host -> ip
    doh      []string            // config.doh
    ua       string
    timeout  time.Duration       // 默认 15s（TEXT_TIMEOUT）
}
```

### 2.2 分层拦截（顺序即优先级）

```
RequestOptions
  ├─ 1. 站点 header（site.header）
  ├─ 2. config.headers[] 里 host 匹配的 header
  ├─ 3. 调用方显式 headers（净胜）
  └─ 4. UA 兜底

Transport
  ├─ DialContext: 先查 hosts 覆写 → 再走 doh → 最后系统 DNS
  ├─ Proxy: 按 proxies[] 的 hosts 匹配选 http/socks5；无匹配走直连（或 netproxy 系统代理）
  └─ TLSConfig: InsecureSkipVerify 默认 false
```

`doh` 实现建议用 `golang.org/x/net/dns/dnsmessage` + `net.Resolver{PreferGo:true, Dial: customDialer}`，把 DoH 的 HTTPS 请求转成 DNS 报文。

### 2.3 请求选项（与 `NetOptions` 一一对应）

见 `03-protocol-spider.md` §4.2 的完整键表。Go 侧：

```go
type Options struct {
    Method      string
    PostType    string   // json | form | form-data
    Body        []byte   // 原始
    Data        any      // 结构化（互斥）
    Headers     map[string]string
    Params      map[string]any   // 多值展开
    Cookie      string
    Buffer      int
    Redirect    *bool
    Timeout     time.Duration
    CallTimeout time.Duration
    MaxBytes    int64
    // ws
    Ping, Idle  time.Duration
    Reconnect   bool
}
```

校验顺序（错误文案必须与 Android 一致，见 03 §4.2 的表格）：
`method 白名单 → postType 白名单 → data/body 互斥 → GET/HEAD 不允许 body → form 类型 data 必须是对象 → raw body 需要 Content-Type → raw body 元素 0..255 → params 值必须标量`。

### 2.4 响应归一

```go
type Response struct {
    Code    int
    Headers map[string]any   // 单值→string，多值→[]string
    Content any              // 依 Buffer 决定：string / []byte / base64 string / nil
    Error   string           // 形如 "TimeoutError: Timed out"
}
```

`Buffer`：`0`→string、`1|3`→`[]byte`、`2`→base64 string、其它→nil。

### 2.5 cookie 会话

`net.session()` 在 Android 是**独立 cookie jar 的子 Net**。Go 侧：

```go
type Session struct {
    client *Client    // 浅拷贝，但 jar 换成新的 cookiejar.New
    id     int
}
```

`getCookie(url, sessionId)` / `setCookie(url, value, sessionId)` 直接操作对应 jar。

### 2.6 流与下载

| 能力 | Go 实现 |
|---|---|
| `stream(url, opts)` | `http.Get` 返回 `resp.Body`，注册到 `streamRegistry[token]` |
| `openStream` + `streamRead(size)` | 从 `Body` 读 size 字节；`size` 限制 1..1MiB；重入保护用 mutex+bool |
| `streamClose` | `Body.Close()` + 释放 token |
| `download(url, path, opts, cb)` | 分片 `Range` 并发（`threads` 0..4），边下边写临时文件，完成后 rename；进度回调节流 100ms |
| `ws(url, opts)` | `github.com/coder/websocket`（纯 Go）；`ping`/`reconnect` 策略 |
| `connect(url, opts, cb)` | 原始 `net.Dial("tcp")` / `tls.Client`，事件回调 `open/data/close/error` |

## 3. 本地 HTTP 服务

### 3.1 为什么必须有

Spider 通过 `proxyUrl()` 拿到 `http://127.0.0.1:<port>/proxy?do=jar&siteKey=<key>`。这个地址会被：
1. **JS 源**当作图片/视频地址直接返回给 UI；
2. **播放器**当作媒体 URL 直接播放；
3. **订阅里的 `assets://` `proxy://` `file://`** 经 `UrlUtil.convert` 改写后使用。

所以它不是可选项，是协议的一部分。

### 3.2 端口

Android：`for i := 9978; i < 9999; i++ { 尝试监听 }; 成功则 Proxy.set(i)`。
Go 侧完全一致（**9978–9998**，共 21 个候选）。失败则降级为 `:0` 随机端口（并记录，UI 里提示）。

### 3.3 路由表

| 路径 | 语义 |
|---|---|
| `/proxy?do=jar&siteKey=<key>&...` | 交给 spider 的 `proxy(params)`；`do=js`/`do=py` 走对应运行时 |
| `/proxy?url=<encoded>` | 简单代理（替目标 URL 加 header、绕 CORS/防盗链） |
| `/file/<path>` | 本地文件（相对应用数据目录），`UrlUtil.convert` 的 `file://` 目标 |
| `/assets/<path>` | 内嵌静态资源（`assets://` 目标） |
| `/logo/<siteKey>` | 站点 logo |
| `/` | 远程控制页（Android 有 `assets/remote.html`；Windows 版 P3 之前可只返回 204） |
| `/logs` | 调试日志页（dev 模式） |

### 3.4 scheme 重写（`UrlUtil.convert`）

```
assets://js/lib/net.js   ->  http://127.0.0.1:<port>/assets/js/lib/net.js
proxy://?do=js&siteKey=x ->  http://127.0.0.1:<port>/proxy?do=js&siteKey=x
file:///C:/a/b.png       ->  http://127.0.0.1:<port>/file/C:/a/b.png   (路径 URL-encode，保留 "/")
```

注意 `proxy://` 的语义是「把 `proxy://` 替换成 `/proxy?`」，即 `proxy://do=js` → `/proxy?do=js`。

### 3.5 流式与 Range

`/proxy` 返回媒体时必须支持 `Range` 请求（mpv 拖进度依赖它）：
- spider 返回 `[]byte` → 自身实现 `Range` 切片 + `Accept-Ranges: bytes` + `206 Partial Content`
- spider 返回流 → 透传 `Range` 给上游，逐块 `io.Copy`

### 3.6 访问控制

- 只监听 `127.0.0.1`（除非用户开启「局域网投屏」，此时绑 `0.0.0.0` 并要求 token query）。
- 校验 `Origin`/`Referer` 为空或本机，防止网页恶意调用。
- `/file/` 做路径穿越防护（`filepath.Clean` + 前缀校验）。

## 4. 播放头传递

mygo-player 的 `OpenOptions{Headers, UserAgent, Referrer}` 与 `Player.SetHTTPHeaders` 把 header 交给 mpv：

```
Result.header  →  SetHTTPHeaders
Result.url     →  Open(V())
```

mpv 额外需要的选项（通过 `Options.ExtraOptions` 传）：
- `--http-header-fields`（备用路径）
- `--tls-verify=no`（部分源自签证书；做成设置项，默认开验证）
- `--demuxer-lavf-o=reconnect=1` + `NetworkReconnect: true`

## 5. 代理与 DoH 的优先级冲突

`config.proxy[]` 按 `hosts` 匹配，**优先级高于系统代理**；`netproxy` 包（MyGo 自带）只作为「无匹配时」的兜底。这条规则要在设置页写清楚，避免用户误以为设了系统代理就全生效。

## 6. Go 接口草案

```go
package netp

type Client struct{ /* ... */ }

func New(cfg *model.NetConfig) *Client
func (c *Client) Do(ctx context.Context, rawURL string, o Options) (*Response, error)
func (c *Client) String(ctx context.Context, rawURL string, o Options) (string, error)
func (c *Client) Bytes(ctx context.Context, rawURL string, o Options) ([]byte, error)
func (c *Client) Session() *Session
func (c *Client) Stream(ctx context.Context, rawURL string, o Options) (*Stream, error)
func (c *Client) Download(ctx context.Context, rawURL, dst string, o Options, onProgress func(int64, int64)) error

package server

type Server struct{ port int }
func Start(h *spider.Loader, store *store.Store) (*Server, error)   // 9978..9998 扫描
func (s *Server) URL(path string, local bool) string
```

## 7. 验收用例

| 用例 | 期望 |
|---|---|
| 端口 9978 被占用 | 自动切 9979，功能正常 |
| `/proxy?do=jar&siteKey=k` | 走到对应 spider 的 `Proxy()` |
| spider 返回 `[]byte` 且请求带 `Range: bytes=100-200` | 返回 206 + 正确切片 |
| `assets://js/lib/net.js` | 200 + `application/javascript` |
| `proxy://do=js` | 正确改写为 `/proxy?do=js` |
| `/file/../../etc/passwd` | 403 |
| `net.req` 超时 | `{error:"TimeoutError: Timed out"}` |
| `config.proxy` 命中 a.com，系统代理指向 b | a.com 走 config.proxy，其它走系统代理 |
| `hosts` 覆写 a.com=1.2.3.4 | 实际连接到 1.2.3.4 |
