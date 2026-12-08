# 09 · WebView 网页播放与媒体嗅探

对应 Android：`ui/activity/WebActivity.java` + `utils/Sniffer.java` + `player/extractor/WebView.java`

## 0. 结论先行

| 问题 | 答案 |
|---|---|
| MyGo 有能力拦截 WebView 的网络请求吗？ | **没有公开 API**。`mygo.Protocol` 只服务自家页面；`ContentRules` 只能 block，不能 observe/redirect（Windows 后端 `internal/windows/content_rules.go` 内部确实用了 `WebResourceRequested`，但只做分类与拦截，未导出） |
| 那还能做嗅探吗？ | **能，改用 JS 层**。`PageOptions.PreloadScript` + `PreloadAllFrames` 可在**任意源、任意 frame、页面脚本之前**注入探测代码，钩住 `fetch`/`XHR`/`HTMLMediaElement.src`，效果等价于 Android 的 `Sniffer` |
| 代价 | 探不到**原生媒体引擎**自己发的请求（`<video src>` 走 src setter 可以，MSE/EME 可以；WebView2 内部 HLS 探测不行）。实践中覆盖 95% 的网页源 |

所以 `08-roadmap.md` 的 **D4 偏差被撤销**：我们做嗅探，但实现层从「Java 拦截器」换成「JS 注入钩子」。

## 1. 为什么必须做（而不是只内嵌网页播）

`Result.Parse == 1` 的来源分两类：

| 情形 | `PlayUrl` | Android 行为 | 只内嵌网页播的问题 |
|---|---|---|---|
| 直连地址，但需要浏览器 UA/Referer | 空 | `parse=0` 直接播 | 无影响 |
| 需要 JS 计算真实地址（常见） | 空 | 嗅探 → 拿到 m3u8 → 我们自己播 | **网页播放器画质不可控、无音轨字幕选择、不能记忆进度** |
| 第三方解析接口 | 有（`https://jx/?url=`） | 打开网页播 | 同上，但无更好方案 |

第二类是大头。不嗅探就只能用网页播放器，播放体验（字幕/音轨/进度/倍速）全面退化。所以嗅探是 P4 的**必做项**，不是可选项。

## 2. 架构

```
┌─────────────────────────────────────────────────────────────┐
│ Go 侧                                                        │
│  sniff.Session                                               │
│    ├─ 选目标站点 + 构造 WebView                              │
│    ├─ 注入 preload.js（嗅探钩子 + 上报通道）                  │
│    ├─ 监听上报 → 过滤 → 命中则 emit 事件                      │
│    └─ 用户/超时结束 → 交给 libmpv 播放                        │
└─────────────────────────────────────────────────────────────┘
                        │ PreloadScript / PreloadAllFrames
                        ▼
┌─────────────────────────────────────────────────────────────┐
│ WebView2 页面上下文                                          │
│  preload.js  钩 fetch / XHR / src setter / MediaSource       │
│      │ 发现候选 URL                                          │
│      ├─(通道 A) 自定义 scheme 图片请求  ← 不要求信任源        │
│      └─(通道 B) window.mygo 绑定方法    ← 需要 TrustedOrigins │
└─────────────────────────────────────────────────────────────┘
```

## 3. 两条上报通道（按安全性选）

### 通道 A：自定义 scheme（默认，推荐）

`preload.js` 在页面上下文里创建一个被丢弃的请求：

```js
const img = new Image();
img.src = 'tvsniff://hit?u=' + encodeURIComponent(url) + '&ct=' + encodeURIComponent(ct) + '&r=' + n;
```

Go 侧：

```go
mygo.Protocol.HandleFunc("tvsniff", func(w http.ResponseWriter, r *http.Request) {
    p := mygo.CallerPage(r.Context())     // 哪个 webview 报的
    onHit(p, r.URL.Query().Get("u"), r.URL.Query().Get("ct"))
    w.WriteHeader(http.StatusNoContent)
})
```

**优点**：目标站点不需要在 `TrustedOrigins` 里，`window.mygo` 不必暴露给第三方页面——安全性最好。
**缺点**：若目标站点 CSP 设了 `img-src` 白名单可能被拦。实测绝大多数视频站只限制 `script-src`，`img-src` 很宽松；被拦时可退回通道 B 或 `fetch()` 探测。
**注意**：scheme 必须在窗口创建**之前**注册（`Protocol.Handle` 文档明确要求）。

### 通道 B：绑定 Go 方法（备用）

```go
type Sniffer struct{ /* ... */ }
func (s *Sniffer) Hit(context.Context, Hit) error   // mygo.Bind(&Sniffer{})
```

页面侧 `window.mygo.sniffer.hit({...})`。需要 `PageOptions.TrustedOrigins: []string{"*"}`。

**优点**：不受 CSP 限制，能传结构化数据与二进制。
**缺点**：`TrustedOrigins: ["*"]` 意味着该站点可调用**所有**已绑定方法。缓解办法：`mygo.Intercept` 中间件里按 `CallInfo.Method` 白名单过滤，只放行 `sniffer.*`：

```go
mygo.Intercept(func(ctx context.Context, call mygo.CallInfo, next func(context.Context) (any, error)) (any, error) {
    if p := mygo.CallerPage(ctx); p != nil && isUntrustedMediaPage(p) {
        if !strings.HasPrefix(call.Method, "sniffer.") {
            return nil, errors.New("mygo: method not allowed on media page")
        }
    }
    return next(ctx)
})
```

**策略**：默认 A，A 探测上报数持续为 0 且 CSP 报错时自动降级到 B。

## 4. `preload.js` 探针设计

### 4.1 要钩的点

| 钩子 | 覆盖场景 |
|---|---|
| `window.fetch` | HLS(m3u8)、DASH(mpd) 分片、封面 |
| `XMLHttpRequest.prototype.open` / `.send` | 老式播放器、`hls.js` 用 XHR |
| `HTMLMediaElement.prototype.src` setter（`defineProperty`） | `<video src>` / `<audio src>` |
| `HTMLSourceElement.prototype.src` setter | `<video><source src>` |
| `URL.createObjectURL` + `MediaSource.addSourceBuffer` 的 `mimeType` | MSE 场景（拿到 codec 信息，用于判定是否可播） |
| `Element.prototype.setAttribute`（`src`/`data-src`） | 部分懒加载/自定义播放器 |
| `navigator.sendBeacon` | 少数站点 |
| `window.WebSocket` | 少数直播用 ws 起播 |

全部包一层，**保留原行为**，不改变返回值（避免破坏播放器）。

### 4.2 过滤规则（避免把广告/图片/域名都报上来）

```
候选 URL 判定：
  1. 必须是 http(s)
  2. 扩展名或 Content-Type 命中：
       .m3u8 / .mpd / .mp4 / .mkv / .flv / .ts / .m4s / .mp3 / .m4a
       video/*  audio/*  application/vnd.apple.mpegurl  application/dash+xml
  3. 或者 URL 含 m3u8/mpd/playlist/manifest 关键字
  4. 排除黑名单：.jpg .png .gif .css .js 以及已知 ad 域名
  5. 去重（同 URL 只报一次）
  6. 计数上限 200 条 / 会话，防刷
```

### 4.3 探针文件位置

`internal/sniff/preload.js`，`//go:embed` 进二进制。**不要**放在 `assets/js/lib/`（那是 Spider 资产，同步上游的）。

### 4.4 注入

```go
wv, err := win.NewWebView(mygo.WebViewOptions{
    URL: startURL,
    Page: mygo.PageOptions{
        PreloadScript:    sniff.PreloadJS,   // 内嵌字符串
        PreloadAllFrames: true,              // iframe 里的播放器也要探
        UserAgent:        desktopChromeUA,   // 很多源按 UA 下发不同清晰度
        DevTools:         mygo.DevToolsEnabled, // dev 模式下便于调试探针
        Autoplay:         mygo.AutoplayAllow,
        BackgroundThrottling: mygo.ThrottlingOff,
    },
    Transparent: false,
})
// 放进原生 UI 树
ui.WebView(wv)
```

**必须 `PreloadAllFrames: true`**：大量站点把播放器放在 iframe 里，只注入主 frame 会探不到。

## 5. Go 侧会话编排

```go
package sniff

type Session struct {
    webview *mygo.WebView
    hits    chan Hit
    done    chan Hit
    pick    PickFunc     // 从多个候选里选最优
    timeout time.Duration
}

type Hit struct {
    URL      string
    MimeType string
    Source   string   // fetch | xhr | src | mse
    Seq      int
}

func (s *Session) Run(ctx context.Context) (*Hit, error)   // 阻塞直到选中或超时
func (s *Session) Close() error
```

### 5.1 选优策略

候选往往有多个（同一视频的分片、不同清晰度、封面、广告）。优先级：

```
1. MimeType 优先：application/vnd.apple.mpegurl > video/mp4 > video/*
2. 主播放列表优先：URL 含 master/index/playlist 且不含 segment/seg-/chunk
3. 非分片优先：排除以 .ts/.m4s 结尾（那是分片，不是入口）
4. 先到优先（同权重时）
5. 用户在 UI 里可手动改选（列出全部候选，含 URL 与类型）
```

**必须给用户「候选列表」界面**，因为自动选优不可能 100% 正确——这是与 Android 的 `Sniffer` 对话框等价的东西。

### 5.2 超时与降级

```
0s      → 打开页面，注入探针
0–15s   → 等待 hits
15s 有 hit → 停止 WebView，交给 libmpv
15s 无 hit 且 PlayUrl 非空 → 降级：不关 WebView，让它自己播（用户接受差体验）
15s 无 hit 且 PlayUrl 为空 → 报错「未嗅探到可播放地址」
```

用户可点「继续用网页播放」提前降级。

### 5.3 与 libmpv 的交接

嗅探拿到的 URL **需要页面当时的 Cookie 与 Referer**：

```go
cookies, _ := wv.Session(). // 或 mygo.Cookies.List(mygo.CookieFilter{URL: hitURL})
hdr := map[string]string{
    "Referer": pageURL,
    "Cookie":  cookieString(cookies),
    "Origin":  origin(pageURL),
}
p.Open(hit.URL, player.OpenOptions{Headers: hdr, UserAgent: ua})
```

注意 `Session` 隔离：播放入口用的页面会话必须与嗅探时的 WebView 同一个 `mygo.Session`，否则拿不到 cookie。**这是最容易踩的坑**。

## 6. 与 Android 方案的差异

| 项 | Android | Windows（本方案） |
|---|---|---|
| 拦截层 | OkHttp/WebView 客户端层（Java） | 页面 JS 层（preload 注入） |
| 能拦到的 | 所有 WebView 请求 | fetch/XHR/src/MSE 赋值；**拦不到原生引擎内部请求** |
| 上报方式 | 直接回调 | 自定义 scheme 图片请求 / 绑定方法 |
| iframe | 自动 | 靠 `PreloadAllFrames: true` |
| 反调试对抗 | 较强 | 弱（部分站会检测 `fetch.toString()` 是否被改写） |
| 被站点检出风险 | 低 | **中**——需 `Function.prototype.toString` 等伪装 |

### 6.1 反检测伪装（必须做）

```js
// 保持 toString 看起来是原生的
const nativeToString = Function.prototype.toString;
const spoofed = new WeakMap();
Function.prototype.toString = function () {
  if (spoofed.has(this)) return spoofed.get(this);
  return nativeToString.call(this);
};
function disguise(fake, orig) {
  spoofed.set(fake, nativeToString.call(orig));
  Object.defineProperty(fake, 'name', { value: orig.name });
  return fake;
}
```

同类伪装还要处理：`fetch.length`、`XMLHttpRequest.prototype.open.toString()`、`HTMLMediaElement.prototype.src` 的 descriptor（`Object.getOwnPropertyDescriptor` 必须返回看起来原生的 getter/setter）。

## 7. 安全约束

| 项 | 约束 |
|---|---|
| WebView 沙箱 | `PageOptions.Untrusted` **不能开**（开了就禁止一切 Go 调用与自定义 scheme 上报） |
| 信任源 | 通道 A 保持 `TrustedOrigins` 为空；通道 B 才用 `["*"]` + `Intercept` 白名单 |
| 下载 | `OnWillDownload` 一律拒绝（只播不存） |
| 新窗口 | `SetWindowOpenHandler` 一律拒绝（或用内嵌新 WebView 替换，防弹广告窗） |
| 权限 | `SetPermissionHandler` 全拒（摄像头/麦克风/通知/地理位置） |
| 导航 | `OnWillNavigate` 允许同源与已知视频站域，拦截到未知域的跳转并提示 |
| 本地文件 | 禁止 `file://`（`LoadFile` 不用） |

## 8. 实施任务（并入 P4）

| # | 任务 | 验收 |
|---|---|---|
| P4-6a | `internal/sniff/preload.js` 探针 + 反检测伪装 | 在 3 个真实源上能探到 m3u8 |
| P4-6b | `mygo.Protocol.Handle("tvsniff", ...)` 上报通道 | 收到 hit，含 iframe 内播放器 |
| P4-6c | `sniff.Session` 编排 + 选优 + 超时 | 15s 内给出候选 |
| P4-6d | 候选列表 UI + 手动改选 | 用户可切换清晰度 |
| P4-6e | Cookie/Referer 交接给 libmpv | 带防盗链的流能播 |
| P4-6f | 通道 B 降级（CSP 拦截时） | 强制 CSP 的站点仍可用 |
| P4-6g | 降级「网页直接播放」 | `PlayUrl` 非空时可用 |

## 9. 验收用例

| 用例 | 期望 |
|---|---|
| 无 `parse` 的直连源 | 走 libmpv，不启 WebView |
| `parse=1` 且需 JS 计算 | 嗅探到 m3u8，16s 内开始 libmpv 播放 |
| 播放器在 iframe 内 | 仍能探到（`PreloadAllFrames`） |
| 站点 CSP 拦 img-src | 自动降级通道 B，仍能探到 |
| 站点检测 `fetch.toString()` | 伪装后不触发 |
| 有防盗链的流 | 交接到 libmpv 后正常播放（cookie 一致） |
| 15s 无候选 + `PlayUrl` 空 | 明确错误提示，不卡死 |
| 关闭播放页 | WebView 与探针会话一起销毁，无残留 |
