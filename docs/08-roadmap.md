# 08 · 路线图、风险与兼容偏差

## 1. 阶段拆分（可直接当 issue 列表）

### P0 · 协议层（不依赖 MyGo，可独立验证）

| # | 任务 | 产出 | 验收 |
|---|---|---|---|
| P0-1 | `internal/configdecode` | `Verify([]byte) ([]byte, error)` + `Fix(json)` | 4 类输入用例全过（普通 / `**`base64 / `2423`AES / 已是 JSON） |
| P0-2 | `internal/model` | Site/Parse/Config/Result/Vod/Flag/Class/Filter/URL/Depot | 单测覆盖 07 章所有「验收用例」 |
| P0-3 | `internal/config` | `Loader.Load(url, kind)` + depot 链 + 递归保护 | 真实订阅 URL 能加载出 sites |
| P0-4 | `internal/site` | `call` + Home/Category/Detail/Search/Action（type 0/1/2/4） | 真实源可翻页、可出详情、可出播放地址 |
| P0-5 | `cmd/probe` | CLI：`probe -u <url> -site <key> -cmd home/cate/detail/search/play` | 一条命令打通全链路 |

**P0 完成即可用命令行刷任何 type 0/1/2/4 的源。这是最大的验证点。**

### P1 · Spider 运行时

| # | 任务 | 产出 | 验收 |
|---|---|---|---|
| P1-1 | `internal/net` | Options 校验 + 错误归一 + 流/下载/ws | 03 §4.2 的每条错误文案 |
| P1-2 | `internal/spider` | `Spider` 接口 + `Loader` 运行时分发 + 不支持运行时明确报错 | 03 §8 |
| P1-3 | `jsruntime/bundle` | esbuild 打包 + 虚拟模块 + 磁盘缓存 | 04 §8 前 3 条 |
| P1-4 | `jsruntime/runtime` | goja 实例 + jobs 队列 + Promise 驱动 | 并发/race 测试通过 |
| P1-5 | `jsruntime/host` | 40 个 host 方法全实现 | `CatVodSpider` 的 JS 示例跑通 5 个主流程 |

### P2 · 本地服务

| # | 任务 | 验收 |
|---|---|---|
| P2-1 | 端口 9978–9998 扫描 + 随机兜底 | 占用时自动切换 |
| P2-2 | `/proxy` `/file/` `/assets/` `/logo/` 路由 | 05 §7 |
| P2-3 | Range 支持（206） | mpv 可拖动 |
| P2-4 | scheme 重写 `assets://` `proxy://` `file://` | 05 §3.4 |
| P2-5 | 路径穿越与 Origin 校验 | 05 §7 |

### P3 · UI + 播放（到这一步才是「能用的桌面应用」）

| # | 任务 | 验收 |
|---|---|---|
| P3-1 | MyGo 窗口骨架 + 路由 + 主题 | 空窗口 < 300ms |
| P3-2 | `internal/player` 封装 + mpv-2.dll 加载 | 能播 m3u8/mp4/mkv |
| P3-3 | 首页（分类 Tab + 海报墙 + 分页） | 数据来自真实源 |
| P3-4 | 详情（线路 + 剧集 + 播放） | 点击即播 |
| P3-5 | 搜索（多站点并发 + 快速搜索） | 结果先到先显 |
| P3-6 | 设置（订阅管理 / 播放 / 网络） | 可增删改订阅 |
| P3-7 | 播放页（进度/音轨/字幕/倍速/快捷键） | 06 §8 |
| P3-8 | 播放进度持久化 + 继续观看 | 返回列表再进入可恢复 |

### P4 · 直播与增强

| # | 任务 |
|---|---|
| P4-1 | `internal/live`：M3U/TXT 解析（`#EXTINF` 全属性 / `#genre#` / `url\|headers`） |
| P4-2 | 频道表 UI + 分组 + 收藏 |
| P4-3 | EPG 解析与展示（xmltv） |
| P4-4 | catchup（回看）与 timeshift |
| P4-5 | 弹幕（`spider.danmaku` + `emitDanmaku`） |
| P4-6 | **WebView 嗅探**（`internal/sniff`，见 `09-webview-sniff.md`） |
| P4-6a | `preload.js` 探针（fetch/XHR/src/MSE）+ 反检测伪装 |
| P4-6b | `mygo.Protocol.Handle("tvsniff")` 上报通道 |
| P4-6c | `sniff.Session` 编排 + 候选选优 + 15s 超时 |
| P4-6d | 候选列表 UI + 手动改选清晰度 |
| P4-6e | Cookie/Referer 交接 libmpv（同 `mygo.Session`） |
| P4-6f | 通道 B 降级（站点 CSP 拦 img-src 时） |
| P4-6g | 最终降级「网页直接播放」 |

## 1.1 实际进度（截至当前）

| 阶段 | 状态 | 说明 |
|---|---|---|
| P0 | ✅ 完成 | `cmd/probe` 对真实订阅可用（type 1 全通） |
| P1 | ✅ 完成 | esbuild + goja；6.8MB 的 Node 专用 Spider 不支持（已知偏差 D3） |
| P2 | ✅ 完成 | 端口扫描、`/proxy` `/file/` `/assets/` `/logo/`、Range、Origin 校验 |
| P3 | ✅ 基本完成 | 首页/分类/详情/搜索/直播/频道/播放/设置全部可用；netflix 级细节（字幕选择 UI、倍速 UI、快捷键）待补 |
| P3+ | ✅ 新增 | `internal/parse`（type 1）；`cmd/playprobe` 诊断工具 |
| P4 | ⬜ 未开始 | 直播源解析已在 P0-3 完成（M3U/TXT 双格式验证），缺频道表增强、EPG、catchup、弹幕 |
| P5 | ⬜ 未开始 | parse type 0/2/3 + WebView 嗅探 |

**已修的关键 bug**（写在这里防止回归）：
1. `Factory.Supports` 曾把所有非 DEX/Node/Python 的 api 都当 JS 打包，导致所有 `type 0/1/2` 的 CMS 站点报 `Expected ";" but found ":"`。现在只接受 `Type == 3`。
2. 播放页的 libmpv 帧曾把窗口撑到 2542px：`ui.Image` 报告 min-content 尺寸。现在用 `Absolute().Fill().MinWidth(0).MinHeight(0)`。
3. 分享页 URL 曾被直接交给 libmpv，报 `unrecognized file format (17)`。现在 `parse.NeedsParse` 会识别并走解析器。
4. 海报主机 `pic.feifeixiang.com` 的 HTTPS 握手被 RST，HTTP 正常。`Thumbs.load` 现在对 HTTPS 失败回退 HTTP。

## 2. 风险清单

| 风险 | 等级 | 影响 | 缓解 |
|---|---|---|---|
| goja 不支持 ESM | 中 | 无 esbuild 就跑不了 JS 源 | 已验证 esbuild 方案可行，作为 P1 前置 |
| goja 与 V8 语义差异（正则 lookbehind、`Intl`、`TextDecoder`） | 中 | 少数源失效 | 内嵌 polyfill（`gbk.js`）；建立「已知不兼容源」列表 |
| goja 性能（大 HTML + cheerio） | 中 | 首页加载慢 | `htmlQuery` 走 Go 侧 goquery；限制输入 2MB |
| Windows 软件渲染（非零拷贝） | 中 | 4K 高码率吃 CPU | `MaxSWRenderDim` 默认 2560；优先硬解 |
| mpv-2.dll 分发 | 低 | 缺失则不能播 | 打包脚本随 exe 附带 + 启动校验 + 明确错误文案 |
| Go 1.27 工具链自动下载 | 低 | 首次构建需联网 | CI 预置工具链；README 说明 |
| MyGo 版本与 mygo-player 绑定 | 高 | 升 mygo 就编译不过 | 已锁 mygo v0.11.1 + mygo-player v0.6.2；升级前先确认 player 有对应版本 |
| MyGo 布局把内容尺寸冒泡成窗口最小尺寸 | 高 | 窗口被撑到内容高度 | 所有容器显式 `Width/Height` + `MinWidth(0).MinHeight(0).Clip()` |
| parse 端点大面积失效 | 中 | 分享页线路全不可播 | 错误信息汇总每个解析器的原因；引导用户换线路 |
| Spider 生态演进（新 host 方法） | 中 | 新源跑不了 | `tools/sync-assets.sh` 定期同步 `quickjs/assets/js/lib` + host 清单 diff |
| 订阅方 AES 参数变更 | 低 | 部分源解不开 | 解码逻辑做成策略，日志里记录「未识别编码」并提示用户 |
| 反爬/防盗链（需要 WebView 嗅探） | 中 | 部分源不能播 | P4-6 已在 JS 层实现嗅探（见 09）；剩余风险仅为原生引擎内部请求探不到 |

## 3. 与 Android 版的兼容偏差（明确记录，避免当成 bug）

| # | 偏差 | 原因 | 用户可见表现 |
|---|---|---|---|
| D1 | 不支持 `csp_*.jar`（DEX） | 无 ART/JVM，dex 无法执行 | 站点灰显，提示「需 ART 运行时」 |
| D2 | 不支持 `.py` 源 | 无 Python 运行时 | 同上 |
| D3 | 不支持 `node:` 源 | 无 Node 运行时 | 同上 |
| ~~D4~~ | ~~不做 WebView 深度嗅探~~ **（已撤销）** | MyGo 无原生请求拦截 API，但 `PageOptions.PreloadScript` + `PreloadAllFrames` 可在 JS 层等价实现 | 见 `09-webview-sniff.md`；D4 不再是偏差 |
| D4' | 嗅探在 JS 层而非网络层 | 拦不到 WebView2 原生媒体引擎内部请求；探针需反检测伪装 | 覆盖约 95% 网页源；极少数源降级为网页播放 |
| D5 | 网络错误「类名」不同 | Go 异常体系与 Java 不同 | 文案一致（`Timed out` 等），类名部分可能不同 |
| D6 | `Result.URL` 多线路切换依赖 `Url.Set` 夹取逻辑 | 保证 `position` 越界不崩 | 越界时回落到最后一个线路 |
| D7 | 无 Android 的 `Danmaku` 第三方弹幕库 | 播放器换了 | P4-5 自行实现或跳过 |
| D8 | 无 TVBus / Thunder 本地引擎 | Android 专用 P2P | `tvbus://`、迅雷链交给系统外链打开 |
| D9 | parse 只实现 type 1 | type 0/4 要浏览器，type 2/3 未实现 | 分享页线路显示「需要在浏览器里执行」；直链线路不受影响 |

## 4. 目录与文件清单（建库第一天要有的）

```
TV-Windows/
├── go.mod / go.sum
├── main.go
├── mygo.config.ts?          不需要（原生 UI 不走 web 模板）
├── mygo-plugin.json         仅当用 plugin 机制时
├── THIRD_PARTY.md           内嵌 JS 资产、mpv-2.dll 的许可声明
├── docs/                    本套文档
├── cmd/probe/main.go
├── internal/
│   ├── configdecode/  decoder.go decoder_test.go
│   ├── model/         site.go result.go vod.go flag.go class.go url.go config.go live.go
│   ├── config/        loader.go vod.go live.go depot.go
│   ├── site/          api.go call.go result.go pic.go
│   ├── net/           client.go options.go errors.go stream.go download.go session.go
│   ├── spider/        spider.go loader.go builtin.go
│   │   └── jsruntime/ bundle.go runtime.go host.go assets/…
│   ├── server/        server.go routes.go range.go scheme.go
│   ├── live/          parser.go m3u.go txt.go epg.go catchup.go
│   ├── player/        controller.go tracks.go
│   ├── store/         config.go history.go keep.go kv.go
│   └── ui/            app.go home.go detail.go search.go live.go settings.go playback.go
└── tools/sync-assets.sh
```

## 5. 完成度定义（Definition of Done）

**P0 完成**：`probe -u <真实订阅>` 能打印
`站点数 / 首页分类 / 第一页视频(含图片绝对地址) / 任一片详情(线路+剧集) / 任一线路的播放地址`。

**P1 完成**：`probe -u <含 JS spider 的订阅>` 同样跑通，且 `-race` 无告警。

**MVP（P0+P1+P2+P3 核心）**：双击 exe → 输入订阅 → 看到海报墙 → 点开看片 → 有进度记忆。

**P4 完成**：直播可看（含 EPG）。

## 6. 下一步（本文件写完后立刻可执行）

```bash
# 1. 初始化模块（工具链会自动下载 go1.27.4）
cd C:/softdata/code/opensource/TV/TV-Windows
go mod init tv-windows
go get github.com/egoist/mygo@v1.0.0-beta.6
go get github.com/arixbit/mygo-player@v0.6.2
go get github.com/dop251/goja@latest
go get github.com/evanw/esbuild@v0.25.0

# 2. 先写 P0-1（解码）与 P0-2（model）—— 纯逻辑，最快见效
```

## 7. 已确认的产品范围（原待确认问题，用户已采纳建议）

| # | 问题 | **决定** |
|---|---|---|
| Q1 | 多语言 UI（简/繁/英） | **只做简体**。`Trans` 简繁转换仅用于搜索关键词（`site.lang`），不用于界面文案 |
| Q2 | 投屏 / DLNA | **不做**。Android 有，属独立功能域 |
| Q3 | 内置源 | **绝不内置**。只允许用户自行填写订阅 URL，规避灰产风险 |
| Q4 | 自动更新 | **P4 之后**用 MyGo 的 `updater` 插件实现 |
| Q5 | 数据目录 | **`%LOCALAPPDATA%/TV-Windows/`**，结构见下 |

### 7.1 数据目录结构

```
%LOCALAPPDATA%/TV-Windows/
├── config.json          订阅历史（url/type/name/logo/home）
├── history.json         播放进度
├── keep.json            收藏 / 追剧
├── site_state.json      站点 searchable/changeable 的用户覆盖
├── sites/<siteKey>/local.json     spider 的 host.local
├── cache/cached/<sha256>.bin      spider 的 host.cached
├── bundle/<sha256>.js             esbuild 打包产物缓存
└── logs/
```

P0–P2 全部用 JSON 文件；P3 视需要切 SQLite（`modernc.org/sqlite`，纯 Go）。

### 7.2 WebView 嗅探的核查结论（回应 m00266 的「不接受」）

已在 mygo `v1.0.0-beta.6` 源码中逐项核实：

| API | 位置 | 能否 observe/redirect 第三方请求 |
|---|---|---|
| `mygo.Protocol.Handle` | `protocol.go:53` | ❌ 只服务自家页面资源 |
| `CompileContentRules` | `content_rules.go:39` | ❌ 动作仅 block / block-cookies / make-https / css-display-none |
| `PageOptions.PreloadScript` + `PreloadAllFrames` | `page.go` | ✅ **任意源、任意 frame、页面脚本前注入** |
| `Page.CallAsyncFunction` / `SetUserScripts` | `internal/platform/platform.go` Page | ✅ 运行中可换脚本 |
| `Event[T].EmitPage` | `ipc.go:623` | ✅ Go↔页面双向 |
| `WebResourceRequested`（Windows） | `internal/windows/webview.go:325` | ❌ 未导出，仅供内容规则分类 |

**结论**：原生拦截不可用，但 `PreloadScript` 的 JS 层嗅探可等价实现 → 详见 `09-webview-sniff.md`。D4 撤销。
