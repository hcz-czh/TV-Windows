# 06 · 播放器与 MyGo 原生 UI

## 1. 依赖与版本

```go
// go.mod
module tv-windows
go 1.27.3

require (
    github.com/egoist/mygo v0.11.1          // 即时模式（immediate mode）
    github.com/arixbit/mygo-player v0.6.2   // 依赖 mygo v0.11.1
    github.com/dop251/goja v0.0.0-2026...
    github.com/evanw/esbuild v0.25.0
    github.com/gorilla/websocket v1.5.3
    github.com/PuerkitoBio/goquery v1.14.0
)
```

**版本锁定在 mygo v0.11.1**：`mygo-player v0.6.2` 的 `go.mod` 要求 `mygo v0.11.1`，而 mygo v1.0.0-beta 改成了保留模式（`ui.Signal`、`ui.Box()` 无 `c` 参数），两者 API 不兼容。实测把 mygo 升到 v1.0 后 mygo-player 有 7 处编译错误（`ui.Box` 参数数、`ui.RGB`、`ui.Context.Services`、`.Background` 缺失）。`proxy.golang.org` 上没有适配 v1.0 的 mygo-player 版本。

## 2. 入口骨架

```go
func main() {
    mygo.App.WhenReady(func() {
        root := appui.NewRoot(state)
        state.Window = mygo.NewWindow(mygo.WindowOptions{
            Title: "TV", Width: 1280, Height: 800,
            MinWidth: 900, MinHeight: 600, StateKey: "main",
            Content: appui.WindowContent(root), BackgroundColor: "#18181b",
        })
        state.Window.OnClosed(func() { state.Close() })
        appui.Restore(root, wanted)
    })
    mygo.App.Run()
}
```

**MyGo v0.11.1 视图模型的硬约束**（写 UI 时必须遵守）：

- 视图是 `func(c *ui.Context)`，**每帧调用一次**，不是一次。不要在里面做 I/O、不要在里面分配大对象。
- 构造函数都带 `c`：`ui.Box(c)`、`ui.Column(c)`、`ui.Row(c)`、`ui.Text(c, s)`、`ui.Button(c, label)`、`ui.PrimaryButton(c, label)`、`ui.TextInput(c, &s)`、`ui.Slider(c, &v, lo, hi)`、`ui.ScrollView(c)`、`ui.Spacer(c)`、`ui.Image(c, src)`、`ui.List(c, &state, n, row)`、`ui.GridView(c, &state, n, minW, rowH, item)`。
- 生成元素必须在视图内或 `Children` 内，否则 panic。
- 事件是**逐帧查询**：`.Clicked()`、`.Changed()`、`.Submitted()`；回调 `.OnClick(fn)` 在构建结束后执行。
- 主题：`c.Theme()` 返回 `*ui.Theme`（`Background/Surface/SurfaceHover/SurfacePressed/Border/Text/TextMuted/Accent/AccentHover/AccentPressed/AccentText/InactiveAccent/Danger`）；颜色 `ui.RGB(r,g,b)`、`ui.Hex("#3a3a3c")`。
- 跨 goroutine 更新：`mygo.RunOnMain(fn)` + `win.Invalidate()`（只重绘），或 `win.Update(fn)`（重建视图）；视图内用 `c.Invalidate()` / `c.After(d)`。
- 路由：`ui.NewRouter("/home")` + `router.View(c, func(r *ui.Route){...})`；`*ui.Route` 有 `Path()/Match(pattern)/Param(name)/Query(name)/Title(s)`，模式支持 `{name}` 与 `{name...}`；`router.Push/Replace/Back/Forward/Go(n)/Path()`。
- **布局铁律**：容器必须显式给尺寸（`Width/Height` 或 `FillHeight().Grow(1)`），并 `.MinWidth(0).MinHeight(0).Clip()`。否则子元素的内容尺寸会冒泡成**窗口的最小尺寸**，窗口被撑到内容高度（实测撑到 2542px）。`Absolute()` 同时以 Top/Left 定位，只给 `Bottom` 会回到顶部。
- `ui.Image` 报告自身尺寸为 min-content，libmpv 的帧会撑破容器；用 `frame.Absolute().Fill().MinWidth(0).MinHeight(0)` 让它脱离流布局。

## 3. 数据流

```
订阅 URL ─► config.Loader ─► []Site ───────────────┐
                    │                              │
                    └─► spider.Loader(懒) ─────────┤
                                                   ▼
   UI 页面 ──► site.API.{Home,Category,Detail,Search,Player} ──► model.Result
                                                   │
                                    internal/parse（parse=1 时）
                                                   │
                                                   ▼
                                  player.Engine ──► mygo-player(libmpv)
```

**所有网络/JS 调用都在 goroutine 里跑，结果回主线程**。封装在 `internal/ui/state.go` 的 `load` 上：

```go
type load struct {
    done   chan struct{}
    result *model.Result
    err    error
    key    string
}

// fetch 起一个后台请求，完成后回主线程刷新。
func (r *Root) fetch(key string, request func(context.Context) (*model.Result, error), finish func(*model.Result, error)) *load
```

视图每帧检查 `state.resolved == nil`（未开始）、`state.resolved.done` 是否已 close（未完成）、`state.resolved.err != nil`（失败），据此显示 spinner / 错误 / 内容。**不要在视图里 `<-done`**，那会卡住这一帧。

## 4. 播放器封装

### 4.1 mygo-player 能力（v0.6.2 已核实）

```go
// mpv.New(options) —— 选项是一个结构体，不是 With* 函数链
p, err := mpv.New(mpv.Options{
    HWDec:               mpv.HWDecAutoCopy,   // Windows 默认
    Volume:              100,
    KeepOpen:            &keepOpen,
    NetworkReconnect:    &reconnect,
    PreferredAudioLangs: []string{"zh", "chi", "zho", "chs", "cmn", "eng", "ja", "jpn"},
    PreferredSubLangs:   []string{"zh", "chi", "zho", "chs", "sc", "eng"},
    SubtitleCodepage:    "auto",
    OnStateChange:       onChange,
})

// Headers/UserAgent/Referrer/StartTime 在 OpenOptions 里
p.Open(url, mpv.OpenOptions{Headers: h, UserAgent: ua, Referrer: ref, StartTime: pos})

// 播放控制
p.Play() / p.Pause() / p.TogglePause() / p.Stop()
p.Seek(d) / p.SeekFast(n) / p.SeekRelative(d)

// 轨道
tracks := p.AudioTracks()          // []Track
p.SelectAudioTrack(id)
p.SubtitleTracks()
p.SelectSubtitleTrack(id) / p.DisableSubtitleTrack()
p.SetSubtitleVisible(true)
p.AddSubtitleFile(path, ...)
p.SetSubtitleCodepage("auto")

// 状态
snap := p.Snapshot()   // State/Position/Duration/Buffering/EO/VideoWidth/VideoHeight/Tracks/Chapter/CacheDuration...
p.SetSpeed(1.0) / p.SetVolume(80) / p.SetMuted(false) / p.SetLoop(true)
p.SetHWDec(player.HWDecAutoCopy)

// 渲染（关键）：mpv.View 由 mygo-player 提供，不是 ui.Image
func drawVideo(c *ui.Context, p *mpv.Player) ui.Element {
    return mpv.View(c, p)   // 帧进 MyGo 场景图，可叠加 HUD/弹幕
}
```

**渲染路径**：Windows 走**软件渲染双缓冲 `*ui.Bitmap`**（非零拷贝，桌面软件解码），macOS 才走 Metal 零拷贝。因此：
- 4K 片源在低端机可能吃 CPU，默认 `MaxSWRenderDim` 限制到 1920 或 2560；
- `View()` 内要 `p.SetRenderSize(pw, ph)` 按元素物理尺寸驱动，否则会拉伸；
- 需要「铺满」而非「信箱」时 `p.SetPanscan(1.0)`。

### 4.2 原生库分发

`mygo-player` 的 `mygo-plugin.json` 声明 6 平台原生库，Windows-amd64 是 **`mpv-2.dll`**（sha256 `93979adb82bf7e366b59798ee51773d82e34e93b412e058b7869e7a6ebbcc477`）。

**本项目的做法**：把 `mpv-2.dll` 放在 `.mygo/native/windows-amd64/` 下。mygo-player 的 `devSystemLibCandidates("windows", ...)` 会依次在 exeDir、工作目录、包目录的 `.mygo/native/windows-amd64` 里找 `mpv-2.dll`/`libmpv-2.dll`/`mpv.dll`，所以**开发时无需任何显式加载代码**，`player.New()` 自己找到。

下载地址：`https://github.com/arixbit/mygo-player/releases/download/native-mpv/mpv-2-windows-amd64-93979adb82bf.dll`（32,869,772 B）。

发布打包时把 `mpv-2.dll` 放在 exe 同级目录即可。`.mygo/` 已在 `.gitignore` 里。

### 4.3 `internal/player` 封装（已实现）

```go
package player

var ErrNoPlayer = errors.New("player: the player is closed")

type Video struct {
    URL       string
    Headers   map[string]string
    UserAgent string
    Referer   string
    Title     string
    StartTime time.Duration
}

type Engine struct { /* mu, player, opened, closed, onChange */ }

func New(onChange func()) (*Engine, error)
func (e *Engine) Open(video Video) error
func (e *Engine) Opened() Video
func (e *Engine) Snapshot() mpv.Snapshot
func (e *Engine) Player() *mpv.Player          // 给 mpv.View(c, p) 用
func (e *Engine) Playing() bool
func (e *Engine) TogglePause() error
func (e *Engine) SeekToJumps(d time.Duration) error
func (e *Engine) SeekRelative(delta time.Duration) error
func (e *Engine) SetVolume(v float64) error
func (e *Engine) ToggleMute() error
func (e *Engine) SetSpeed(rate float64) error
func (e *Engine) SelectAudioTrack(id int64) error
func (e *Engine) SelectSubtitleTrack(id int64) error
func (e *Engine) DisableSubtitleTrack() error
func (e *Engine) Stop() error
func (e *Engine) Close() error                  // 幂等
```

创建选项：`mpv.Options{HWDec: mpv.HWDecAutoCopy, Quality: mpv.QualityDefault, KeepOpen: &true, NetworkReconnect: &true, Volume: 100, PreferredAudioLangs: []string{"zh","chi","zho","chs","cmn","eng","ja","jpn"}, PreferredSubLangs: []string{"zh","chi","zho","chs","sc","eng"}, SubtitleCodepage: "auto"}`。

`Open` 传 `mpv.OpenOptions{Headers, UserAgent, Referrer, StartTime}`。`cleanHeaders` 会**剔掉 `user-agent` 与 `referer`**：这两项由 mygo-player 自己的选项设置，同时传会打架。

### 4.3.1 地址形态分流（已实现）

| 播放地址形态 | 处理 |
|---|---|
| `http(s)://...m3u8` / `.mp4` / `.mkv` / `.flv` / `.ts` / `.mpd` 等 | 直接 `Open`，带 `Result.Header` |
| `http://host/live.php?id=X`（无扩展名的直播端点） | 直接 `Open`（`isPageAddress` 认定为流） |
| `parse == 1` 或地址不像流（分享页、播放器页） | 走 `internal/parse`，拿回真地址再 `Open` |
| `magnet:` / `thunder:` / `ed2k:` | 目前交给 libmpv，失败则报错；未实现外链到系统 |
| 解析器全部失败 | 播放页显示「解析失败」+ 每个解析器的原因 + 「重试」「换一条线路」 |

### 4.4 parse 解析（已实现 type 1，type 0/4 待做）

`internal/parse` 复刻 Android 的 `ParseJob`：

```go
var ErrNoParse = errors.New("parse: the subscription has no parser for this address")
var ErrNeedsBrowser = errors.New("parse: this parser needs a web view, which this version does not have")

type Result struct { URL string; Header map[string]string; From string }
type Parser struct { HTTP *net.Client; Parses []*model.Parse }

func New(client *net.Client, parses []*model.Parse) *Parser
func (p *Parser) Resolve(ctx context.Context, page string, header map[string]string) (*Result, error)
func (p *Parser) ResolveWith(ctx context.Context, page string, header map[string]string, flag string) (*Result, error)
func (p *Parser) HeaderFor(flag string) []*model.Parse
func NeedsParse(result *model.Result) bool
func IsPageAddress(target string) bool
```

`ResolveWith` 先跑「`ext.flag` 里声明了这个线路名」的解析器（`HeaderFor`），失败再退回整张表——与 Android 的 `VodConfig.getParses(type, flag)` 一致。

`Resolve` 只跑 `GetType() == 1`（`item.URL + page` 返回 JSON，读 `url` 或 `data.url`）。type 0（WebView）、type 4（内置超级解析）跳过；全部跳过时报 `ErrNeedsBrowser`。所有 JSON 解析器的失败会**汇总成多行**返回，因为一个订阅列多个解析器正是为了容错。

**实测**：本机网络下几个公开解析端点全部不可用（返回 HTML 引导页或 DNS 不存在），因此分享页线路在本机只能报错。直链 m3u8 线路正常播放。

**P5 待做**：
1. type 0 / 4：内嵌 WebView2，加载 `parse.URL + page`，让站点自己播；
2. 若 WebView2 提供请求拦截钩子，复刻 Android 的 `Sniffer`：抓到真实 m3u8 后转 libmpv；
3. type 2（`json:extend`）与 type 3（`json:mix`）。

这是与 Android 体验的主要差异点，记录在 `08-roadmap.md` 的兼容偏差清单。

## 5. 页面设计

### 5.1 首页（home）

```
┌───────────────────────────────────────────────────────────┐
│ [logo] 站点选择▾   搜索框            设置  窗口控制        │
├───────────────────────────────────────────────────────────┤
│ 分类 Tab:  推荐 | 电影 | 剧集 | 综艺 | 动漫 | 纪录片 ...   │
├───────────────────────────────────────────────────────────┤
│ ┌────┐ ┌────┐ ┌────┐ ┌────┐ ┌────┐ ┌────┐                │
│ │海报│ │海报│ │海报│ │海报│ │海报│ │海报│                │
│ │HD  │ │更新│ │    │ │    │ │    │ │    │                │
│ └────┘ └────┘ └────┘ └────┘ └────┘ └────┘                │
│  名称    名称    名称    名称    名称    名称              │
│  ...                                                       │
│              [ 加载更多 ]                                  │
└───────────────────────────────────────────────────────────┘
```

- 分类来自 `Result.Types`（`Class`），点击切 `tid` 拉 `Category`
- 海报用 `ui.GridView` + `ui.Image`；图片走本地 `/proxy` 或直连，失败显示占位
- `homeVideoContent` 有值时优先展示「推荐」
- 加载更多：`pagecount` 未到则底部按钮翻页

### 5.2 详情（detail）

```
左：大海报(240x360) + 年份/地区/演员/简介(可滚动)
右：线路 Tab: 线路1 | 线路2 | 线路3
    剧集网格: [01][02][03]...（自动换行，已看集数高亮）
    操作: ▶ 继续观看 / 收藏 / 下载
```

- 线路 = `Vod.Flags`（`Flag.flag` + `Flag.episodes`）
- 点某一集 → `site.API.Player(site, flag, ep.URL)` → `Result.URL.V()` → `player.Open`
- 记录 `position`（对应 Android 的 `Keep`/`History` 表），下次进入高亮

### 5.3 搜索（search）

```
[输入框........................] [搜索]
[精确/快速 切换]
结果网格（与首页同构）
```

- `searchable == 0` 的站点不参与
- `quickSearch == 1` 的站点在输入 3 字符后触发（对应 Android 的「快速搜索」）
- 多站点并发搜索，先到先显示（`ui.For` + signal 追加）

### 5.4 直播（live）

```
左：分组列表（央视/卫视/地方/...）  右：频道表
                                     [台标] CCTV-1 综合   [EPG: 现在/下一个]
```

- 数据来自 `LiveConfig` → `LiveParser`
- 点击频道 → `libmpv` 播放（m3u8/rtsp/rtmp）
- EPG 与 catchup 见 `05`/`08`

### 5.5 设置（settings）

| 分组 | 项 |
|---|---|
| 源 | 点播订阅、直播订阅（多配置、启停、刷新、清缓存） |
| 播放 | 硬解模式、渲染上限、默认音量、跳过片头片尾、记忆播放 |
| 网络 | 系统代理开关、并发数、超时、TLS 校验 |
| 界面 | 主题（跟随系统/深/浅）、字体缩放 |
| 调试 | 打开日志窗口、站点自检（列出不支持的运行时）、导出诊断 |

## 6. 播放器播放页（playback）

```
┌───────────────────────────────────────────────┐
│                 视频区域（16:9）                │
│                                               │
├───────────────────────────────────────────────┤
│ ▶ ━━━━━━━●────── 12:34 / 45:00   🔊 ⚙ ⛶      │
│ 线路▾  音轨▾  字幕▾  倍速▾  弹幕□             │
└───────────────────────────────────────────────┘
```

- 进度条：`Snapshot().Position/Duration`
- 音轨/字幕：`AudioTracks()`/`SubtitleTracks()` → `ui.Select`
- 弹幕（可选 P4）：用 libmpv 的 `osd-overlay` 或直接在 UI 层用 `ui.Dynamic` 叠加，帧渲染已进场景图所以可以叠
- 快捷键：`ui.Shortcut`：空格播放/暂停、←→ 5s、↑↓ 音量、F 全屏、Esc 返回

## 7. 并发与生命周期

- Spider 实例 LRU 保活 8 个，切换站点超限时 `Close()` 释放 goja 实例
- 关闭播放页：`p.Stop()` → 保存 `position` → 延迟 500ms `p.Close()`（避免 mpv 线程竞态）
- 窗口关闭：先停播放器，再停本地 HTTP server，最后 `loader.CloseAll()`

## 8. 验收用例

| 用例 | 期望 |
|---|---|
| 启动 | 空窗口 < 300ms 出现，无白屏闪烁 |
| 加载订阅 | UI 不阻塞，有 loading 态 |
| 4K HLS 播放 | 默认硬解，CPU < 25%（中端机） |
| 切换音轨 | 立即生效，进度不丢 |
| 外挂字幕 | `AddSubtitleFile` 生效 |
| 拖进度 | libmpv seek 完成，`Range` 请求本机 `/proxy` 正确 |
| 返回列表再进入 | 恢复到上次位置 |
| 关闭窗口 | 进程完全退出，无残留 mpv 子线程 |
