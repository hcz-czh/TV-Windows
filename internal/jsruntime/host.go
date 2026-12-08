package jsruntime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/dop251/goja"

	"tv-windows/internal/net"
	"tv-windows/internal/rules"
	"tv-windows/internal/trans"
)

// Host is the bridge a JavaScript pack sees as globalThis.__host.
//
// Android binds the same methods on one shared object and registers it as the
// virtual module "catvod:host". The embedded lib/host.js only forwards
// globalThis.__host, so the surface below has to match exactly: a missing
// method shows up as "host.x is not a function" inside a source.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/method/Global.java
type Host struct {
	// HTTP performs every request the pack makes.
	HTTP *net.Client
	// SiteKey is the key the pack loads under; proxy urls carry it.
	SiteKey string
	// ProxyBase is the local proxy prefix, "http://127.0.0.1:9978/proxy".
	ProxyBase string
	// Local stores the pack's own key/value data.
	Local LocalStore
	// Cache stores net.cached() entries.
	Cache CacheStore
	// Rules detects playable links when a source calls isVideoFormat.
	Rules *rules.Set
	// CallTimeout bounds one spider call. Zero disables the deadline.
	CallTimeout time.Duration
	// Log receives diagnostics. Nil discards them.
	Log func(format string, args ...any)
	// Danmaku receives items a live source pushes.
	Danmaku DanmakuPublisher
	// Dialogs shows the forms a source describes. Nil rejects them.
	Dialogs DialogHandler

	vm     *goja.Runtime
	rt     *Runtime
	spider goja.Value
	dialog goja.Value

	sessions *sessionTable
	streams  *streamTable
	caches   *cacheTable
	sockets  *socketTable
	dialogs  *dialogTable
	closed   bool
}

// LocalStore persists a pack's key/value pairs.
type LocalStore interface {
	Get(key string) (string, bool)
	Set(key, value string) error
	Delete(key string) error
}

// CacheStore persists net.cached() entries across runs.
type CacheStore interface {
	Get(key string) (string, bool)
	Set(key, value string) error
	Delete(key string) error
}

// DanmakuPublisher receives one danmaku item as JSON text.
type DanmakuPublisher func(item string)

// errHost reports a call made after the runtime was released.
var errHost = errors.New("jsruntime: host is closed")

func (h *Host) logf(format string, args ...any) {
	if h == nil || h.Log == nil {
		return
	}
	h.Log(format, args...)
}

// attachRuntime links the bridge to its runtime before the bundle runs.
func (h *Host) attachRuntime(rt *Runtime) {
	h.rt = rt
	if h.HTTP == nil {
		h.HTTP = net.New()
	}
	if h.sessions == nil {
		h.sessions = newSessionTable()
	}
	if h.streams == nil {
		h.streams = newStreamTable()
	}
	if h.caches == nil {
		h.caches = newCacheTable()
	}
	if h.sockets == nil {
		h.sockets = newSocketTable()
	}
	if h.dialogs == nil {
		h.dialogs = newDialogTable()
	}
}

// close releases every live resource.
func (h *Host) close() {
	if h == nil || h.closed {
		return
	}
	h.closed = true
	h.sessions.closeAll()
	h.streams.closeAll()
	h.sockets.closeAll()
	h.dialogs.closeAll()
	h.caches.closeAll()
}

// bind installs globalThis.__host and console. It runs before the bundle so
// the helpers can reach the bridge while their modules evaluate.
func (h *Host) bind(vm *goja.Runtime) {
	h.vm = vm
	bridge := vm.NewObject()
	_ = bridge.Set("siteKey", h.SiteKey)
	for name, method := range h.methods() {
		method := method
		_ = bridge.Set(name, func(call goja.FunctionCall) goja.Value {
			return method(call)
		})
	}
	_ = vm.Set("__host", bridge)
	_ = vm.Set("console", h.console())
}

// console gives a pack the console object Android also provides.
func (h *Host) console() *goja.Object {
	object := h.vm.NewObject()
	log := func(call goja.FunctionCall) goja.Value {
		parts := make([]string, 0, len(call.Arguments))
		for _, arg := range call.Arguments {
			parts = append(parts, arg.String())
		}
		h.logf("js: %s", strings.Join(parts, " "))
		return goja.Undefined()
	}
	for _, name := range []string{"log", "info", "warn", "error", "debug", "trace"} {
		_ = object.Set(name, log)
	}
	return object
}

// methods is the bridge surface. It is one table so a missing method is
// obvious when comparing against Global.java.
func (h *Host) methods() map[string]func(goja.FunctionCall) goja.Value {
	return map[string]func(goja.FunctionCall) goja.Value{
		// host
		"attach":       h.bridgeAttach,
		"openWeb":      h.bridgeOpenWeb,
		"dialog":       h.bridgeDialog,
		"proxyUrl":     h.bridgeProxyURL,
		"danmakuUrl":   h.bridgeDanmakuURL,
		"emitDanmaku":  h.bridgeEmitDanmaku,
		"getUserAgent": h.bridgeUserAgent,

		// net
		"req":          h.bridgeRequest(false),
		"ws":           h.bridgeSocketRequest(),
		"getCookie":    h.bridgeGetCookie,
		"setCookie":    h.bridgeSetCookie,
		"session":      h.bridgeSession,
		"closeSession": h.bridgeCloseSession,
		"download":     h.bridgeDownload,
		"sleep":        h.bridgeSleep,
		"stream":       h.bridgeStream(false),
		"streamBody":   h.bridgeStreamBody,
		"openStream":   h.bridgeStream(true),
		"streamRead":   h.bridgeStreamRead,
		"streamClose":  h.bridgeStreamClose,

		// cache and storage
		"cached":       h.bridgeCached,
		"peek":         h.bridgePeek,
		"clearCache":   h.bridgeClearCache,
		"cacheResolve": h.bridgeCacheResolve,
		"local":        h.bridgeLocal,

		// utils
		"s2t":       h.bridgeS2T,
		"t2s":       h.bridgeT2S,
		"joinUrl":   h.bridgeJoinURL,
		"htmlQuery": h.bridgeHTMLQuery,
		"eval":      h.bridgeEval,
		"md5X":      h.bridgeMD5,
		"sha256X":   h.bridgeSHA256,
		"randomX":   h.bridgeRandom,
		"aesX":      h.bridgeAES,
		"desX":      h.bridgeDES,
		"rsaX":      h.bridgeRSA,

		// sockets
		"connect":     h.bridgeConnect,
		"socketSend":  h.bridgeSocketSend,
		"socketClose": h.bridgeSocketClose,
	}
}

// --- host ---------------------------------------------------------------

// bridgeAttach captures the wrapped spider the bundle installs.
func (h *Host) bridgeAttach(call goja.FunctionCall) goja.Value {
	h.spider = call.Argument(0)
	h.dialog = call.Argument(1)
	return goja.Null()
}

// bridgeOpenWeb logs the web player request. The desktop app has no activity
// result channel, so the request is accepted and reported.
func (h *Host) bridgeOpenWeb(call goja.FunctionCall) goja.Value {
	h.logf("js: openWeb %s", call.Argument(0).String())
	return h.vm.ToValue(true)
}

// bridgeProxyURL builds the local proxy url a source uses to serve its own
// responses through the player.
func (h *Host) bridgeProxyURL(call goja.FunctionCall) goja.Value {
	base := h.ProxyBase
	if base == "" {
		base = "http://127.0.0.1:9978/proxy"
	}
	u, err := url.Parse(base)
	if err != nil {
		return h.vm.ToValue("")
	}
	query := u.Query()
	query.Set("do", "js")
	query.Set("siteKey", h.SiteKey)
	if params, ok := call.Argument(0).Export().(map[string]any); ok {
		for key, value := range params {
			if text, ok := value.(string); ok {
				query.Set(key, text)
			}
		}
	}
	u.RawQuery = query.Encode()
	return h.vm.ToValue(u.String())
}

// bridgeDanmakuURL builds the spider:// url a live player opens for danmaku.
func (h *Host) bridgeDanmakuURL(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue("spider://" + h.SiteKey + "/" + call.Argument(0).String())
}

// bridgeEmitDanmaku forwards one item a live source produced.
func (h *Host) bridgeEmitDanmaku(call goja.FunctionCall) goja.Value {
	if h.Danmaku != nil {
		h.Danmaku(call.Argument(1).String())
	}
	return goja.Null()
}

// bridgeUserAgent reports the client user agent.
func (h *Host) bridgeUserAgent(goja.FunctionCall) goja.Value {
	return h.vm.ToValue(h.HTTP.UserAgent)
}

// --- utils --------------------------------------------------------------

func (h *Host) bridgeS2T(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(trans.ToTraditional(call.Argument(0).String()))
}

func (h *Host) bridgeT2S(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(trans.ToSimplified(call.Argument(0).String()))
}

func (h *Host) bridgeJoinURL(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(joinURL(call.Argument(0).String(), call.Argument(1).String()))
}

func (h *Host) bridgeMD5(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(hashHex("md5", call.Argument(0).String()))
}

func (h *Host) bridgeSHA256(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(hashHex("sha256", call.Argument(0).String()))
}

func (h *Host) bridgeRandom(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(randomURLSafe(int(call.Argument(0).ToInteger())))
}

func (h *Host) bridgeAES(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(aesCipher(
		call.Argument(0).String(), call.Argument(1).ToBoolean(),
		call.Argument(2).String(), call.Argument(3).ToBoolean(),
		call.Argument(4).String(), call.Argument(5).String(),
		call.Argument(6).ToBoolean(),
	))
}

func (h *Host) bridgeDES(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(desCipher(
		call.Argument(0).String(), call.Argument(1).ToBoolean(),
		call.Argument(2).String(), call.Argument(3).ToBoolean(),
		call.Argument(4).String(), call.Argument(5).String(),
		call.Argument(6).ToBoolean(),
	))
}

func (h *Host) bridgeRSA(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(rsaCipher(
		call.Argument(0).String(), call.Argument(1).ToBoolean(), call.Argument(2).ToBoolean(),
		call.Argument(3).String(), call.Argument(4).ToBoolean(),
		call.Argument(5).String(), call.Argument(6).ToBoolean(),
	))
}

// bridgeEval runs a nested script; some sources bootstrap a second stage.
func (h *Host) bridgeEval(call goja.FunctionCall) goja.Value {
	source := call.Argument(0).String()
	if h.closed {
		return h.vm.ToValue(h.rejectedPromise(errHost))
	}
	promise, resolve, reject := h.vm.NewPromise()
	h.rt.Post(func() {
		value, err := h.evalOnLoop(source)
		if err != nil {
			_ = reject(err.Error())
			return
		}
		_ = resolve(value)
	})
	return h.vm.ToValue(promise)
}

// evalOnLoop runs eval's script on the VM goroutine.
func (h *Host) evalOnLoop(source string) (out goja.Value, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			if exception, ok := recovered.(*goja.Exception); ok {
				err = errors.New(exception.String())
				return
			}
			err = errorf("%v", recovered)
		}
	}()
	return h.vm.RunString(source)
}

// rejectedPromise builds an already-rejected promise for a synchronous error.
func (h *Host) rejectedPromise(err error) goja.Value {
	promise, _, reject := h.vm.NewPromise()
	_ = reject(err.Error())
	return h.vm.ToValue(promise)
}

// --- helpers ------------------------------------------------------------

// joinURL resolves child against parent the way UriUtil.resolve does.
func joinURL(parent, child string) string {
	base, err := url.Parse(parent)
	if err != nil {
		return child
	}
	ref, err := url.Parse(child)
	if err != nil {
		return child
	}
	return base.ResolveReference(ref).String()
}

// decodeBase64 is the loose decoder Android's Base64.DEFAULT uses: it ignores
// characters outside the alphabet and tolerates missing padding.
func decodeBase64(text string) ([]byte, error) {
	cleaned := strings.NewReplacer("\n", "", "\r", "", " ", "", "\t", "").Replace(text)
	cleaned = strings.NewReplacer("-", "+", "_", "/").Replace(cleaned)
	if pad := len(cleaned) % 4; pad != 0 {
		cleaned += strings.Repeat("=", 4-pad)
	}
	return base64.StdEncoding.DecodeString(cleaned)
}

func encodeBase64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

// jsonText renders a value as JSON for bridge results that carry JSON text.
func jsonText(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}

// Context returns a context bounded by the host call timeout.
func (h *Host) Context(ctx context.Context) (context.Context, context.CancelFunc) {
	if h == nil || h.CallTimeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, h.CallTimeout)
}

// IsVideoFormat answers a source's isVideoFormat with the shared rule set.
func (h *Host) IsVideoFormat(rawURL string) bool {
	if h != nil && h.Rules != nil {
		return h.Rules.IsVideoFormat(rawURL)
	}
	return rules.IsVideoFormat(rawURL)
}
