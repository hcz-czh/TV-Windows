# 04 · JS 运行时方案（esbuild + goja）

目标：**不改一行现有 JS 源**，就能在 Windows 上跑 FongMi 的 `.js` Spider 包。

## 1. 已实测的技术事实

在 `C:/Users/zenoh/AppData/Local/Temp/gojatest` 做过 4 组验证：

| 验证 | 结果 |
|---|---|
| goja 支持 `async/await` 语法 | ✅ `vm.RunString("(async()=>{const x=await Promise.resolve(41);return x+1})()")` 正常返回 Promise |
| goja 原生支持 ES Module | ❌ `SyntaxError: Unexpected reserved word at 1:1`（ESM 仍是未合并 PR dop251/goja#430） |
| esbuild 纯 Go 打包（自定义 plugin 解析别名） | ✅ 能产出 IIFE bundle；坑：`OnResolve` 返回的 `Path` **必须是绝对路径**，否则 `Plugin "tv" returned a non-absolute path` |
| Go 侧构造 Promise 供 JS await | ✅ `vm.NewPromise()` → goroutine 里 `resolve(vm.ToValue(...))` → `promise.State()==Fulfilled`；取值必须 `pr.Export().(*goja.Promise)` |

依赖版本（已下载验证）：
- `github.com/dop251/goja v0.0.0-20261203221755-2444fb574d84`（要求 go ≥ 1.26.0）
- `github.com/evanw/esbuild v0.25.0`（纯 Go，无 cgo）
- MyGo `v1.0.0-beta.6`、mygo-player `v0.6.2`（均要求 go ≥ 1.27.3，`go.mod` 写 `go 1.27.3` 后工具链自动切换到 go1.27.4）

**结论**：`esbuild 打成单文件 IIFE → goja 执行 → host.* 返回 goja Promise 由 goroutine resolve` 是可行架构。

## 2. 为什么不能用 QuickJS（cgo）

Android 用 quickjs-android。Windows 上可选：
- `rogchap.com/v8go` / `quickjs` cgo 绑定 → 需要 MinGW/MSVC 工具链、破坏「单 exe、交叉编译」优势，且与 MyGo 的纯 Go 生态冲突。
- **goja 是纯 Go**，`GOOS=windows GOARCH=amd64 go build` 即可，无外部依赖。

代价：goja ES 支持到 ES2020+（部分），**不支持 ESM 语法**。所以必须预打包——这恰好也是我们做「虚拟模块注入」的挂点。

## 3. 打包管线

### 3.1 源包形态

```js
// 用户源包 xx.js
import { Spider } from 'catvod';
import { load } from 'cheerio';           // 或 import * as cheerio from 'assets://js/lib/cheerio.min.js'
import CryptoJS from 'crypto-js';

class MySpider extends Spider {
  async homeContent(filter) { ... }
  async categoryContent(tid, pg, filter, extend) { ... }
  async playerContent(flag, id, vipFlags) { ... }
}
export default MySpider;
```

### 3.2 虚拟模块表（esbuild `OnResolve`/`OnLoad`）

| 说明符 | 解析为 | 载体 |
|---|---|---|
| `catvod:host` | 内嵌的 host 工厂文件 `host.js`（生成 `globalThis.__host` 的 Proxy 导出） | 字符串 |
| `catvod` | 内嵌 `catvod.js`（拷自 `quickjs/src/main/assets/js/lib/catvod.js`） | 字符串 |
| `assets://js/lib/net.js` | 内嵌 `net.js` | 字符串 |
| `assets://js/lib/dialog.js` | 内嵌 `dialog.js` | 字符串 |
| `assets://js/lib/*` | 内嵌目录里对应文件 | 字符串 |
| `cheerio` | 内嵌 `cheerio.min.js` | 字符串 |
| `crypto-js` | 内嵌 `crypto-js.js` | 字符串 |
| `gbk.js` / `iconv-lite` 等 | 内嵌 `gbk.js` | 字符串 |
| 相对路径 | 从源包所在目录解析（远程包先落地到缓存目录） | 文件 |

用 `Namespace: "tv"` 承载字符串模块，避免与文件系统路径冲突。

### 3.3 打包入口

不要直接打包用户文件——要打包 **宿主的 `spider.js` 包装层**，它负责 `import * as entry from '<user-file>'`：

```
EntryPoints: ["entry.js"]      // 生成的临时文件内容：
                               //   import * as entry from "/abs/path/user.js";
                               //   export default entry;
Bundle: true
Format:  api.FormatIIFE
Platform: api.PlatformBrowser
Target:  es2020
GlobalName: undefined
Write: false                   // 结果在内存里
AbsWorkingDir: 源包缓存目录（绝对）
Sourcemap: none
LegalComments: none
```

产物示例（约 800 字节骨架 + 用户代码）：一个 IIFE，`var __tv = (() => { ... return {default: ...} })()`。

### 3.4 缓存

打包成本 ≈ 10–50ms（小包）。仍应缓存：
- key = `sha256(bundleJS + esbuildVersion + 内嵌资产版本)`
- 存 `%LOCALAPPDATA%/TV-Windows/bundle/<key>.js`
- 命中直接读文件，否则打包后写入

## 4. 执行器

### 4.1 每个 spider 一个 goja 实例

```
Runtime{vm *goja.Runtime, loop, host *HostBridge, entry goja.Value}
```

隔离理由：不同源的全局污染（尤其 `cheerio`）会互相干扰。内存代价约 1–3MB/实例，站点按需懒加载、LRU 保活 8 个即可。

### 4.2 调用流程（以 `detailContent` 为例）

```
1. 取 bundle 文本 → vm.RunString(bundle)          // 定义 __tv
2. 取默认导出: vm.Get("__tv").ToObject(vm).Get("default") → 构造器
3. 实例化: ctor.Constructor(vm).Call(goja.Undefined())  → spider 实例
   （也可以用包装层暴露的工厂函数，推荐后者，见 3.3）
4. host.attach(spider, dialogActions)              // 由包装层调用
5. 调用方法并等待 Promise:
     ret, err := vm.RunString(`__tv.detailContent(...)`)  // 或 callable.Call
     if promise := toPromise(ret); promise != nil {
         等待 promise 结算（见 4.3）
     }
6. 结果 Go 侧 json.Marshal / 或直接取 JS 的 JSON.stringify 结果
```

### 4.3 Promise 驱动（**没有事件循环，必须自己驱动**）

goja 单线程，**所有 JS 执行必须在同一个 goroutine**（`vm` 非并发安全）。因此：

```go
type Runtime struct {
    vm   *goja.Runtime
    jobs chan func(vm *goja.Runtime)   // 所有对 vm 的写入都投递到这个队列
    done chan struct{}
}

func (r *Runtime) loop() {           // 独占 goroutine
    for job := range r.jobs { job(r.vm) }
}

// 调用并等待
func (r *Runtime) call(method string, args ...any) (json.RawMessage, error) {
    type result struct{ v goja.Value; err error }
    ch := make(chan result, 1)
    r.jobs <- func(vm *goja.Runtime) {
        v, err := vm.RunString(fmt.Sprintf(`__tv.%s(%s)`, method, encodeArgs(args)))
        ch <- result{v, err}
    }
    got := <-ch                                   // 拿的是 Promise 或立即值
    if p, ok := got.v.Export().(*goja.Promise); ok {
        // 轮询结算；结算动作发生在 host.* 的 goroutine 里
        for {
            switch p.State() {
            case goja.PromiseStateFulfilled:
                return json.Marshal(p.Result().Export())
            case goja.PromiseStateRejected:
                return nil, toError(p.Result())
            }
            time.Sleep(200 * time.Microsecond)     // 或 sync.Cond 由 resolve 唤醒
        }
    }
    return json.Marshal(got.v.Export())
}
```

**关键约束**：
- host 的异步方法（`req/ws/download/stream/sleep/cached/dialog`）在**别处 goroutine 里完成 I/O，然后把 `resolve/reject` 投递回 `r.jobs` 队列**执行，绝不直接调 `vm.*`。
- Promise 结算用 `sync.Cond` 唤醒比轮询更省 CPU；`resolve` 时 `Broadcast()`。
- 卸载 spider 时关掉 `jobs` 队列，避免泄漏 goroutine。

### 4.4 host 桥接（Go → JS）

```go
// 注册 __host
hostObj := vm.NewObject()
_ = hostObj.Set("req", func(call goja.FunctionCall) goja.Value {
    url := call.Argument(0).String()
    opts := call.Argument(1).Export()          // map[string]any
    p, resolve, reject := vm.NewPromise()
    go func() {
        res, err := h.req(context.Background(), url, opts)
        r.jobs <- func(vm *goja.Runtime) {
            if err != nil { _ = reject(vm.NewGoError(err)) } else { _ = resolve(vm.ToValue(res)) }
        }
    }()
    return vm.ToValue(p)
})
vm.Set("__host", hostObj)
```

`host.js`（内嵌）把 `__host` 包成默认导出：

```js
export default globalThis.__host;
```

这样 `import host from 'catvod:host'` 与 `export const {md5X, aesX, ...} = host;` 都成立（注意 `net.js` 是**直接解构 host**，所以这些属性必须在对象上真实存在）。

## 5. 内嵌 JS 资产

直接从 Android 工程拷贝（MIT/GPL 混合，需在 `THIRD_PARTY.md` 声明）：

```
internal/spider/jsruntime/assets/js/lib/
├── catvod.js        104 行   Spider 基类
├── net.js           363 行   网络/工具门面（解构 host）
├── dialog.js                 dialogActions 表
├── spider.js         69 行   宿主包装层（入口 %s 替换）
├── cheerio.min.js
├── crypto-js.js
└── gbk.js
```

用 `//go:embed assets/js/lib/*.js` 打进二进制。**升级策略**：这些文件跟随上游改动，用脚本 `tools/sync-assets.sh` 从 TV-Android 目录同步并在 CI 里 diff 报警。

## 6. 兼容性缺口与对策

| 缺口 | 影响 | 对策 |
|---|---|---|
| goja 不支持 ESM | 无法直接跑 | esbuild 预打包（已解决） |
| goja 无 `Intl` / `TextDecoder('gbk')` | 部分源用 `gbk.js` 补丁 | 内嵌 `gbk.js`；`TextDecoder` 提供 gbk/gb18030 子集 |
| goja 无 `WebAssembly` | 极少数源用 wasm | `host.wasm` 返回 `undefined`；源包已有兜底判断 |
| goja 性能低于 V8 | 大量 DOM 解析可能慢 | `htmlQuery` 走 Go 的 jsoup 等价实现，不在 JS 里解析 HTML |
| goja 无 `fetch` | 源若直接用 fetch 会失败 | 注入 `globalThis.fetch = (u,o)=>host.req(u,o)` 兜底 |
| 无 `setTimeout` 宏任务 | 部分代码依赖 | 提供 `setTimeout/clearTimeout/setInterval` 基于 host `sleep`（注意会在 host goroutine 完成） |
| 错误类名不同 | JS 源若 `error.includes('TimeoutException')` 失效 | 错误文本保持一致（`Timed out` 等），类名差异记录为已知偏差 |

## 7. 安全边界

- 所有 JS 执行在**独立 goroutine**，`recover()` 捕获 panic → 转成 `SpiderError`，不让一个源拖垮进程。
- `req`/`download` 受 `maxBytes`（默认 32MB）与 `callTimeout`（默认 15s）限制。
- `local`/`cached` 落盘路径强制在 `%LOCALAPPDATA%/TV-Windows/sites/<siteKey>/` 下，禁止 `..`。
- `openWeb` 打开的 webview 禁用下载、禁 `file://` 本地读，只允许 http(s)。

## 8. 验收用例

| 用例 | 期望 |
|---|---|
| 打包 `import {Spider} from 'catvod'` 的源 | 产物是 IIFE，goja 执行无语法错 |
| `import cheerio from 'cheerio'` | 解析到内嵌 min 文件 |
| 相对 `import './utils.js'` | 相对源包目录解析成功 |
| `net.req` 的 Promise 链（3 层 await） | 全部结算，结果正确 |
| host 方法内 panic | 转为 JS 异常，进程存活 |
| 同一源并发调 2 个方法 | 串行化通过 jobs 队列，无 data race（`-race` 通过） |
| 卸载 spider | goroutine 全退出，无泄漏 |

## 实施记录（P1 完成）

### 打包（`internal/jsruntime/bundle.go`）

`Bundler.Build(specifier)` 把站点 api 打成 IIFE：

1. `read`：`http(s)://` 走 `Fetch`，`assets://js/` 查嵌入资源，其余按本地文件读。
2. 缓存键 `bundleKey` = sha256(`bundleVersion` + specifier + 源码 + 三个 vendor 文件长度) 前 32 位十六进制；命中 `CacheDir/<key>.js` 直接返回。
3. esbuild 以 `Stdin: wrapperSource` 起手，`Format: IIFE`、`GlobalName: "__tv"`、`Target: ES2020`、`Platform: browser`。
4. 两个虚拟命名空间：
   - `tv-pack` ← 站点源码（`^tv:pack$` 解析到此）
   - `tv-helper` ← 嵌入的 `lib/*.js` 与 `vendor/*`，支持 helper 之间相对导入（`lib/catvod.js` 里的 `./net.js`）

解析器对未识别的 import 返回空结果，交给 esbuild 正常按文件系统解析，因此站点自己的多文件包照常工作。

**关键点**：`wrapperSource` 是 `js/lib/spider.js` 的等价实现，但 `import * as entry from '%s'` 改成了固定的 `from 'tv:pack'`——Android 用 `String.format` 注入引号包裹的 api，桌面端用虚拟模块名，避免路径出现在打包产物里。

### 运行时（`internal/jsruntime/runtime.go`）

goja 是单线程的，所以 VM 独占一条 goroutine（“the loop”），所有交互以 job 投递：

- `Post(job)` 非阻塞入队；队列满且运行时已关闭时丢弃。
- `Call(ctx, method, args...)`：POST 一个 job → job 内 `apply` 取函数并调用 → 若返回值是 Promise，`watch` 注册 `then` → 结果经带缓冲 channel 回到等待方。
- `ctx.Done()` 时 `vm.Interrupt(ctx.Err())`：loop 此时正卡在 JS 里，中断是唯一能传达的信号。
- **goja 微任务语义（实测）**：Go 侧 resolve 一个 promise 后，已注册的 `then` 回调在同一 job 的微任务 drain 里执行，`promise.State()` 立刻变 `Fulfilled`。所以 `watch` 不必"再转一圈"。

`CallFunc(ctx, fn, args...)` 调用裸函数值，供流式读取与弹窗回调用。

### 桥（`internal/jsruntime/host.go` 及分文件）

`globalThis.__host` 40 个方法，与 `Global.java` 一一对应：

| 分组 | 方法 | 文件 |
|---|---|---|
| host | `attach` `openWeb` `dialog` `proxyUrl` `danmakuUrl` `emitDanmaku` `getUserAgent` | `host.go` |
| net | `req` `ws` `getCookie` `setCookie` `session` `closeSession` `download` `sleep` | `network.go` |
| stream | `stream` `streamBody` `openStream` `streamRead` `streamClose` | `stream.go` |
| cache | `cached` `peek` `clearCache` `cacheResolve` `local` | `cache.go` |
| utils | `s2t` `t2s` `joinUrl` `htmlQuery` `eval` `md5X` `sha256X` `randomX` `aesX` `desX` `rsaX` | `host.go` `htmlquery.go` `crypto.go` |
| socket | `connect` `socketSend` `socketClose` | `socket.go` |

`bind` 还装了 `console`；`globals.go` 补上 goja 缺失的 `TextEncoder` / `TextDecoder`（QuickJS 有，源码依赖它们处理字节）。

**同步 vs 异步**：`htmlQuery`、`s2t`、`md5X` 等同步方法在出错时 `panic(vm.ToValue(...))`——Java 侧是抛异常，源码用 `try/catch` 捕获。`req`、`sleep`、`eval` 等异步方法返回 Promise。把同步方法写成 rejected promise 会让 `try/catch` 失效（已踩过一次）。

### 与 Android 的行为差异

| 项 | Android | 桌面端 |
|---|---|---|
| `net.streamBody` | 消费 async generator | **不可用**：goja 尚未实现 async generator（`SyntaxError: Async generators are not supported yet`）。已提供 `net.openStream` 的 `read()` 路径作为替代 |
| `host.wasm` | 暴露 WASM 运行时 | 空对象（未实现） |
| `download` 的 form-data | OkHttp MultipartBody | 降级为 urlencoded（已知缺陷） |
| 弹幕 `startDanmaku` | 完整生命周期 | 适配器已接，UI 在 P4 |

### 测试

`internal/jsruntime/runtime_test.go` 用真实的 esbuild + goja 跑内联源码包，覆盖：5 个主流程、`net.req` 打 httptest、POST JSON、传输失败、`htmlQuery` 成功与同步抛错、加密辅助（md5/sha256/random/s2t/t2s/joinUrl）、AES 与 DES 往返、session cookie 隔离、localStorage、`js.eval`、rejection 冒泡、超时中断、远程流分块、Factory 的能力判定与实例复用、Bundler 缓存与语法错误、NetOptions 校验文案、proxy 响应校验。
