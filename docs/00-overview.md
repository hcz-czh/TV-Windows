# TV-Windows 设计文档总览

> 目标：用 Go + [MyGo](https://mygo.run) 重写 FongMi/TV-Android 的 Windows 桌面版，**兼容同一套订阅协议与 Spider 生态**。
> 参考实现：`C:/softdata/code/opensource/TV/TV-Android`（applicationId `com.fongmi.android.tv`，versionName 5.9.3）。

## 1. 已确认的产品/技术决策

| 决策点 | 选择 | 理由 |
|---|---|---|
| 界面形态 | **MyGo 原生 UI**（`ui` 包，Direct3D 11 绘制） | 启动快、无 webview 依赖；海报墙/列表/详情/Tab 都有现成 widget |
| 源兼容范围 | **type 0 / 1 / 2 / 4 + type 3(JS spider)** | 覆盖苹果 CMS XML、JSON Web API、纯网页、仅解析、以及 `.js` 扩展 Spider |
| 不支持（明确降级） | `csp_*.jar`(DEX)、`.py`、`node:` | 无 ART / Python / Node 运行时；加载时明确报错，不静默失败 |
| 播放内核 | **`github.com/arixbit/mygo-player`**（零 cgo libmpv） | MKV/多音轨/多字幕/HLS/自定义 header；帧进 MyGo 场景图，弹幕可直接叠加 |
| 第一步 | 本套设计文档 | 完成后再进入 P0 编码 |

## 2. 与 Android 版的模块映射

```
TV-Android                          TV-Windows
─────────────────────────────────────────────────────────────────────────
app/api/config/*.java          →   internal/config     订阅加载与分发
app/bean/*.java                →   internal/model      纯数据结构 JSON/XML 映射
catvod/utils/Decoder.java      →   internal/configdecode  传输层混淆解码
app/api/SiteApi.java           →   internal/site       Site API 分发（协议核心）
app/api/parser/LiveParser.java →   internal/live       M3U/TXT 直播解析
catvod/crawler/Spider.java     →   internal/spider      Spider 接口 + 内置实现
app/api/loader/BaseLoader.js   →   internal/spider/loader 运行时选择
quickjs/**                     →   internal/jsruntime (esbuild+goja)
quickjs/assets/js/*.js           →   internal/jsruntime/assets (原样拷贝)
quickjs/method/Global.java     →   internal/jsruntime/host     (host.* 编译到 Go)
catvod/net/Net.java            →   internal/net        HTTP 抽象（req/stream/ws/session/cache）
app/player/parse/ParseJob.java →   internal/parse      parse 解析（type 1 JSON；0/4 需浏览器）
app/server/Nano.java           →   internal/server     :9978 起扫端口的本地 HTTP 服务
app/player/engine/*            →   internal/player     mygo-player 封装
app/ui/**                      →   internal/ui         MyGo 原生界面
```

## 3. 分阶段

| 阶段 | 内容 | 验收标准 |
|---|---|---|
| **P0** | `internal/configdecode` + `internal/model` + `internal/config` + `internal/site` + `cmd/probe` | 命令行给定订阅 URL，能打印 sites 列表、首页分类、分类内容、详情、播放地址；type 0/1/2/4 全通 |
| **P1** | `internal/net` + `internal/spider` + `internal/jsruntime` | 用 `FongMi/CatVodSpider` 的 JS 示例跑通 `homeContent/categoryContent/detailContent/searchContent/playerContent` |
| **P2** | `internal/server` | `proxy://`、`assets://`、`file://`、`/proxy?do=jar&siteKey=` 全部按 Android 语义工作 |
| **P3** | MyGo 外壳 + `internal/player` + `internal/ui` | 首页海报墙 → 详情 → 剧集 → libmpv 播放（多音轨/字幕）闭环 |
| **P4** | `internal/live` + EPG + catchup | 直播源（M3U/TXT）播放、频道表、节目单 |
| **P5** | `internal/parse` 的 type 0/2/3 + WebView 嗅探 | 分享页解析出可播地址（现在 type 1 之外一律报告"需要浏览器"） |

## 4. 目录结构（最终形态）

```
TV-Windows/
├── go.mod                      module tv-windows  /  go 1.27.3
├── main.go                     mygo.App + 主窗口
├── cmd/probe/main.go           P0 协议探针 CLI
├── internal/
│   ├── configdecode/           Decoder：** base64 / 2423 AES-CBC / ./ ../ __JS __1__ __2__
│   ├── model/                  Site Parse Config Result Vod Flag Class Filter Depot ...
│   ├── config/                 VodConfig / LiveConfig / WallConfig / Depot 链
│   ├── site/                   SiteApi: homeContent/categoryContent/detailContent/playerContent/searchContent/action
│   ├── live/                   LiveParser(M3U/TXT) + EpgParser + Catchup
│   ├── net/                    Client（header/cookie/proxy/dns/timeout）、req 选项语义
│   ├── spider/                 Spider 接口（对标 catvod/crawler/Spider.java）+ loader
│   ├── jsruntime/              type 3 JS 运行时
│   │   ├── bundle.go           esbuild 进程内打包 + 虚拟模块解析
│   │   ├── runtime.go          goja 实例 + Promise 驱动 + jobs 循环
│   │   ├── host.go             host.* 全部桥接（40 方法）
│   │   ├── network.go stream.go socket.go cache.go dialog.go htmlquery.go crypto.go
│   │   ├── factory.go          实现 spider.Factory / spider.Spider
│   │   └── assets/lib/         catvod.js net.js dialog.js spider.js host.js（拷自 quickjs）
│   ├── server/                 NanoHTTPD 等价物 + 路由（Proxy/Local/Cache）
│   ├── player/                 mygo-player 封装（句柄、header、轨道）
│   ├── sniff/                  WebView 嗅探（preload.js + 会话编排，见 09）
│   └── ui/                     pages: home / detail / search / live / settings
└── docs/                       本文档集
```

## 5. 文档索引

| 文件 | 内容 |
|---|---|
| `01-protocol-config.md` | 订阅配置协议：JSON 结构、depot 链、解码算法、直播纯文本 |
| `02-protocol-site.md` | Site API 协议：type 0–4 的参数与响应、图片解析、POST 阈值 |
| `03-protocol-spider.md` | Spider 接口契约 + JS 运行时宿主桥（host.*）逐条规范 |
| `04-js-runtime.md` | JS 执行方案：esbuild 打包 + goja 执行 + Promise/异步驱动（含实测结论） |
| `05-net-and-server.md` | HTTP 抽象与本地服务端口（9978–9998）、proxy/assets/file scheme |
| `06-player-and-ui.md` | mygo-player 集成 + MyGo 原生 UI 页面结构 |
| `07-data-model.md` | Go 结构体 -> Java bean 字段级对照表 |
| `08-roadmap.md` | P0–P4 任务拆分、风险、验收清单 |
| `09-webview-sniff.md` | WebView 网页播放与 JS 层媒体嗅探（替代 D4 偏差方案） |
