package jsruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"

	network "tv-windows/internal/net"
)

// This file mirrors the net half of the Android host bridge: req, ws, cookies,
// sessions, sleep and download. A source calls them through lib/net.js, which
// always hands back the same reply shape:
//
//	{code: <status or "">, headers: {...}, content: <text or bytes>, error: <text>}
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/method/Network.java and
// catvod/src/main/java/com/github/catvod/net/NetOptions.java

// Default options, matching NetOptions.
const (
	defaultTimeout  = 10000
	defaultRedirect = 1
	// maxDownload is the ceiling for a source download, as OkHttp uses.
	maxDownload = 512 << 20
)

// buffer modes a source can ask for.
const (
	bufferText   = 0
	bufferBytes  = 1
	bufferBase64 = 2
	bufferBinary = 3
)

// jsError renders like Android's "<SimpleName>: <message>" so a source that
// logs the string sees the same text it would on a phone.
type jsError struct {
	class   string
	message string
}

func (e *jsError) Error() string { return e.class + ": " + e.message }

// newJSError builds one of those errors.
func newJSError(class, message string) error { return &jsError{class: class, message: message} }

// optionError is the shape Android throws for a bad request option.
func optionError(message string) error {
	return newJSError("IllegalArgumentException", message)
}

// errorText converts a Go error into Android's wording.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	var jsErr *jsError
	if errors.As(err, &jsErr) {
		return jsErr.Error()
	}
	var statusErr *network.StatusError
	if errors.As(err, &statusErr) {
		// Android reports the status through code, not as a failure, but a
		// non-2xx response here is a transport error; keep it readable.
		return fmt.Sprintf("IOException: HTTP %d", statusErr.Code)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "IOException: Canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "SocketTimeoutException: Timed out"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "SocketTimeoutException: Timed out"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "UnknownHostException: Host resolution failed"
	}
	message := err.Error()
	if strings.Contains(message, "x509") || strings.Contains(strings.ToLower(message), "certificate") {
		return "SSLHandshakeException: TLS verification failed"
	}
	if strings.Contains(message, "no such host") {
		return "UnknownHostException: Host resolution failed"
	}
	return "IOException: Network request failed"
}

// netOptions is the parsed form of the options object a source passes.
type netOptions struct {
	buffer      int
	redirect    int
	timeout     int
	callTimeout int
	postType    string
	method      string
	body        *string
	data        any
	headers     map[string]string
	params      any
	cookie      bool
	ping        int
	idle        int
	reconnect   bool
	maxBytes    int64
	size        int64
	threads     int
	sessionID   int
	hasSession  bool
}

// parseNetOptions validates an options object the way NetOptions does.
func parseNetOptions(value goja.Value) (*netOptions, error) {
	options := &netOptions{
		buffer:   bufferText,
		redirect: defaultRedirect,
		timeout:  defaultTimeout,
		maxBytes: -1,
		size:     -1,
	}
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return options, nil
	}
	raw, err := exportJSON(value)
	if err != nil {
		return nil, optionError("Invalid request options")
	}
	object, ok := raw.(map[string]any)
	if !ok {
		return nil, optionError("Invalid request options")
	}
	if item, ok := object["buffer"]; ok && item != nil {
		number, ok := toInt(item)
		if !ok || number < 0 || number > 3 {
			return nil, optionError("Buffer must be an integer from 0 to 3")
		}
		options.buffer = number
	}
	if item, ok := object["redirect"]; ok && item != nil {
		if number, ok := toInt(item); ok {
			options.redirect = number
		}
	}
	if item, ok := object["timeout"]; ok && item != nil {
		if number, ok := toInt(item); ok {
			options.timeout = number
		}
	}
	if item, ok := object["callTimeout"]; ok && item != nil {
		number, ok := toInt(item)
		if !ok || number < 0 {
			return nil, optionError("callTimeout must not be negative")
		}
		options.callTimeout = number
	}
	if item, ok := object["ping"]; ok && item != nil {
		number, ok := toInt(item)
		if !ok || number < 0 {
			return nil, optionError("ping must not be negative")
		}
		options.ping = number
	}
	if item, ok := object["idle"]; ok && item != nil {
		number, ok := toInt(item)
		if !ok || number < 0 {
			return nil, optionError("idle must not be negative")
		}
		options.idle = number
	}
	if item, ok := object["postType"]; ok && item != nil {
		if text, ok := item.(string); ok {
			options.postType = text
		}
	}
	if item, ok := object["method"]; ok && item != nil {
		if text, ok := item.(string); ok {
			options.method = text
		}
	}
	if item, ok := object["body"]; ok && item != nil {
		text, ok := item.(string)
		if !ok {
			return nil, optionError("Body must be text")
		}
		options.body = &text
	}
	if item, ok := object["data"]; ok && item != nil {
		options.data = item
	}
	if item, ok := object["params"]; ok && item != nil {
		if _, ok := item.(map[string]any); !ok {
			if _, isList := item.([]any); !isList {
				return nil, optionError("params must be an object")
			}
		}
		options.params = item
	}
	if item, ok := object["headers"]; ok && item != nil {
		options.headers = headerMap(item)
	}
	if item, ok := object["cookie"]; ok && item != nil {
		if value, ok := item.(bool); ok {
			options.cookie = value
		}
	}
	if item, ok := object["reconnect"]; ok && item != nil {
		if value, ok := item.(bool); ok {
			options.reconnect = value
		}
	}
	if item, ok := object["maxBytes"]; ok && item != nil {
		number, ok := toInt64(item)
		if !ok || number <= 0 {
			return nil, optionError("Invalid download size limit")
		}
		options.maxBytes = number
	}
	if item, ok := object["size"]; ok && item != nil {
		number, ok := toInt64(item)
		if !ok || number <= 0 {
			return nil, optionError("Invalid download size")
		}
		options.size = number
	}
	if item, ok := object["threads"]; ok && item != nil {
		number, ok := toInt(item)
		if !ok || number < 0 || number > 4 {
			return nil, optionError("Invalid download threads")
		}
		options.threads = number
	}
	if item, ok := object["netId"]; ok && item != nil {
		number, ok := toInt(item)
		if !ok || number <= 0 {
			return nil, optionError("Invalid network session")
		}
		options.sessionID = number
		options.hasSession = true
	}
	return options, nil
}

// headerMap normalises the headers option, which may itself be JSON text.
func headerMap(value any) map[string]string {
	if text, ok := value.(string); ok {
		var decoded map[string]any
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			return map[string]string{}
		}
		value = decoded
	}
	object, ok := value.(map[string]any)
	if !ok {
		return map[string]string{}
	}
	out := make(map[string]string, len(object))
	for key, item := range object {
		if text, ok := item.(string); ok {
			out[key] = strings.TrimSpace(text)
		} else if item != nil {
			out[key] = ""
		}
	}
	return out
}

// charsetOfOptions reads the charset the source declared in its headers.
func charsetOfOptions(headers map[string]string) string {
	for key, value := range headers {
		if !strings.EqualFold(key, "Content-Type") {
			continue
		}
		for _, part := range strings.Split(value, ";") {
			text := strings.TrimSpace(part)
			if strings.HasPrefix(text, "charset=") {
				return strings.ReplaceAll(text[len("charset="):], "\"", "")
			}
		}
	}
	return ""
}

// --- sessions -----------------------------------------------------------

// sessionTable holds per-request cookie jars a source created.
type sessionTable struct {
	mu       sync.Mutex
	sessions map[int]*network.Client
	next     int
}

func newSessionTable() *sessionTable {
	return &sessionTable{sessions: map[int]*network.Client{}}
}

// open registers a fresh client with its own cookie jar.
func (t *sessionTable) open(base *network.Client) int {
	jar, err := cookiejar.New(nil)
	if err != nil {
		jar = nil
	}
	client := *base
	httpClient := *base.HTTP
	httpClient.Jar = jar
	client.HTTP = &httpClient
	t.mu.Lock()
	defer t.mu.Unlock()
	t.next++
	t.sessions[t.next] = &client
	return t.next
}

func (t *sessionTable) get(id int) (*network.Client, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	client, ok := t.sessions[id]
	return client, ok
}

func (t *sessionTable) remove(id int) (*network.Client, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	client, ok := t.sessions[id]
	if ok {
		delete(t.sessions, id)
	}
	return client, ok
}

func (t *sessionTable) closeAll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sessions = map[int]*network.Client{}
}

// --- bridge methods -----------------------------------------------------

// bridgeRequest serves host.req. The options object is read here, on the
// loop, because only the loop goroutine may touch the VM.
func (h *Host) bridgeRequest(socket bool) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		rawURL := call.Argument(0).String()
		options, err := parseNetOptions(call.Argument(1))
		return h.async(func(ctx context.Context) (any, error) {
			if err != nil {
				return nil, err
			}
			return h.doRequest(ctx, rawURL, options)
		})
	}
}

// bridgeSocketRequest serves host.ws, which needs the message flow of a
// websocket rather than a single response.
func (h *Host) bridgeSocketRequest() func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		rawURL := call.Argument(0).String()
		options, err := parseNetOptions(call.Argument(1))
		return h.async(func(ctx context.Context) (any, error) {
			if err != nil {
				return nil, err
			}
			return h.doWebSocket(ctx, rawURL, options)
		})
	}
}

// doRequest performs one HTTP call and renders the reply object.
func (h *Host) doRequest(ctx context.Context, rawURL string, options *netOptions) (any, error) {
	client, err := h.clientFor(options)
	if err != nil {
		return nil, err
	}
	method, err := requestMethod(options.method)
	if err != nil {
		return nil, err
	}
	恶意 := 0
	_ = 恶意
	body, contentType, err := requestBody(options, method)
	if err != nil {
		return nil, err
	}
	target, err := applyParams(rawURL, options.params)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(options.timeout) * time.Millisecond
	if timeout <= 0 {
		timeout = time.Duration(defaultTimeout) * time.Millisecond
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(requestCtx, method, target, body)
	if err != nil {
		return nil, optionError("Invalid request options")
	}
	for key, value := range options.headers {
		req.Header.Set(key, value)
	}
	if contentType != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", contentType)
	}
	if req.Header.Get("User-Agent") == "" && client.UserAgent != "" {
		req.Header.Set("User-Agent", client.UserAgent)
	}
	httpClient := client.HTTP
	if options.redirect != defaultRedirect {
		clone := *client.HTTP
		clone.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
			if options.redirect <= 0 {
				return http.ErrUseLastResponse
			}
			if len(via) >= options.redirect {
				return errors.New("net: too many redirects")
			}
			return nil
		}
		httpClient = &clone
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	return h.responseObject(resp, data, options), nil
}

// clientFor picks the client a request runs on.
func (h *Host) clientFor(options *netOptions) (*network.Client, error) {
	if !options.hasSession {
		return h.HTTP, nil
	}
	client, ok := h.sessions.get(options.sessionID)
	if !ok {
		return nil, optionError("Invalid network session")
	}
	return client, nil
}

// requestMethod normalises the method option.
func requestMethod(raw string) (string, error) {
	if raw == "" {
		return http.MethodGet, nil
	}
	upper := strings.ToUpper(raw)
	if upper == "HEADER" {
		return http.MethodHead, nil
	}
	switch upper {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return upper, nil
	}
	return "", optionError("Unsupported method")
}

// requestBody builds the body and content type for a request.
func requestBody(options *netOptions, method string) (io.Reader, string, error) {
	hasBody := options.body != nil || options.data != nil
	if hasBody && (method == http.MethodGet || method == http.MethodHead) {
		return nil, "", optionError("Method does not accept a body")
	}
	if options.body != nil && options.data != nil {
		return nil, "", optionError("data and body are mutually exclusive")
	}
	if options.body != nil {
		contentType := ""
		for key, value := range options.headers {
			if strings.EqualFold(key, "Content-Type") {
				contentType = value
			}
		}
		if contentType == "" {
			return nil, "", optionError("Raw body requires Content-Type")
		}
		return strings.NewReader(*options.body), contentType, nil
	}
	if options.data == nil {
		return nil, "", nil
	}
	switch options.postType {
	case "", "json":
		encoded, err := json.Marshal(options.data)
		if err != nil {
			return nil, "", optionError("Invalid request options")
		}
		return strings.NewReader(string(encoded)), "application/json; charset=utf-8", nil
	case "form":
		object, ok := options.data.(map[string]any)
		if !ok {
			return nil, "", optionError("Form data must be an object")
		}
		values := url.Values{}
		for key, value := range object {
			values.Set(key, scalarText(value))
		}
		return strings.NewReader(values.Encode()), "application/x-www-form-urlencoded", nil
	case "form-data":
		object, ok := options.data.(map[string]any)
		if !ok {
			return nil, "", optionError("Form data must be an object")
		}
		// A multipart body without files is the same as a URL encoded one for
		// every source we have seen; keep the boundary-free form simple.
		values := url.Values{}
		for key, value := range object {
			values.Set(key, scalarText(value))
		}
		return strings.NewReader(values.Encode()), "application/x-www-form-urlencoded", nil
	}
	return nil, "", optionError("Unsupported postType")
}

// applyParams merges the params option into the url.
func applyParams(rawURL string, params any) (string, error) {
	if params == nil {
		return rawURL, nil
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", optionError("Invalid request options")
	}
	query := parsed.Query()
	switch typed := params.(type) {
	case map[string]any:
		for key, value := range typed {
			if _, isObject := value.(map[string]any); isObject {
				return "", optionError("Query values must be scalar")
			}
			if _, isList := value.([]any); isList {
				return "", optionError("Query values must be scalar")
			}
			query.Set(key, scalarText(value))
		}
	case []any:
		for _, item := range typed {
			entry, ok := item.(map[string]any)
			if !ok {
				return "", optionError("params must be an object")
			}
			name := scalarText(entry["key"])
			query.Add(name, scalarText(entry["value"]))
		}
	default:
		return "", optionError("params must be an object")
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

// responseObject renders the reply the helper modules expect.
func (h *Host) responseObject(resp *http.Response, data []byte, options *netOptions) any {
	headers := map[string]any{}
	for key, values := range resp.Header {
		if len(values) == 1 {
			headers[key] = values[0]
			continue
		}
		copied := make([]any, len(values))
		for i, value := range values {
			copied[i] = value
		}
		headers[key] = copied
	}
	out := map[string]any{
		"code":    resp.StatusCode,
		"headers": headers,
	}
	switch options.buffer {
	case bufferBytes, bufferBinary:
		out["content"] = h.vm.ToValue(h.toArrayBuffer(data))
	case bufferBase64:
		out["content"] = encodeBase64(data)
	default:
		out["content"] = decodeText(data, charsetOfOptions(options.headers))
	}
	return out
}

// errorObject renders a failed request.
func (h *Host) errorObject(err error) any {
	return map[string]any{
		"code":    "",
		"headers": map[string]any{},
		"content": "",
		"error":   errorText(err),
	}
}

// decodeText converts a body using the declared charset.
func decodeText(data []byte, charset string) string {
	return network.DecodeText(data, charset)
}

// toArrayBuffer copies bytes into a JavaScript ArrayBuffer.
func (h *Host) toArrayBuffer(data []byte) goja.ArrayBuffer {
	return h.vm.NewArrayBuffer(data)
}

// --- cookies ------------------------------------------------------------

func (h *Host) bridgeGetCookie(call goja.FunctionCall) goja.Value {
	rawURL := call.Argument(0).String()
	client := h.HTTP
	if id, ok := optionalInt(call.Argument(1)); ok {
		if session, ok := h.sessions.get(id); ok {
			client = session
		}
	}
	cookie, err := cookieFor(client, rawURL)
	if err != nil {
		return h.vm.ToValue("")
	}
	return h.vm.ToValue(cookie)
}

func (h *Host) bridgeSetCookie(call goja.FunctionCall) goja.Value {
	rawURL := call.Argument(0).String()
	value := call.Argument(1).String()
	client := h.HTTP
	if id, ok := optionalInt(call.Argument(2)); ok {
		if session, ok := h.sessions.get(id); ok {
			client = session
		}
	}
	if err := setCookieFor(client, rawURL, value); err != nil {
		return h.vm.ToValue(false)
	}
	return h.vm.ToValue(true)
}

// cookieFor renders the cookie header a source would see.
func cookieFor(client *network.Client, rawURL string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	if client.HTTP.Jar == nil {
		return "", nil
	}
	parts := make([]string, 0, 4)
	for _, cookie := range client.HTTP.Jar.Cookies(parsed) {
		parts = append(parts, cookie.Name+"="+cookie.Value)
	}
	return strings.Join(parts, "; "), nil
}

// setCookieFor writes one "name=value; name2=value2" header into the jar.
func setCookieFor(client *network.Client, rawURL, value string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	if client.HTTP.Jar == nil {
		jar, err := cookiejar.New(nil)
		if err != nil {
			return err
		}
		client.HTTP.Jar = jar
	}
	header := http.Header{}
	header.Set("Cookie", value)
	client.HTTP.Jar.SetCookies(parsed, (&http.Response{Header: header}).Cookies())
	return nil
}

func (h *Host) bridgeSession(goja.FunctionCall) goja.Value {
	if h.closed {
		return h.vm.ToValue(h.rejectedPromise(errHost))
	}
	id := h.sessions.open(h.HTTP)
	return h.vm.ToValue(id)
}

func (h *Host) bridgeCloseSession(call goja.FunctionCall) goja.Value {
	if id, ok := optionalInt(call.Argument(0)); ok {
		h.sessions.remove(id)
	}
	return h.vm.ToValue(true)
}

// --- sleep --------------------------------------------------------------

func (h *Host) bridgeSleep(call goja.FunctionCall) goja.Value {
	milliseconds := call.Argument(0).ToFloat()
	if milliseconds < 0 || milliseconds != float64(int64(milliseconds)) {
		return h.vm.ToValue(h.rejectedPromise(newJSError("IllegalArgumentException", "Invalid sleep duration")))
	}
	delay := time.Duration(int64(milliseconds)) * time.Millisecond
	return h.async(func(ctx context.Context) (any, error) {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			return goja.Undefined(), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
}

// --- download -----------------------------------------------------------

// bridgeDownload fetches a file to disk and reports through a callback, which
// is how the Android helper hands the result to JavaScript.
//
// Everything that touches the VM happens here on the loop; only the transfer
// itself runs on its own goroutine.
func (h *Host) bridgeDownload(call goja.FunctionCall) goja.Value {
	rawURL := call.Argument(0).String()
	path := call.Argument(1).String()
	callback, _ := goja.AssertFunction(call.Argument(3))
	options, err := parseNetOptions(call.Argument(2))
	if path == "" {
		return goja.Null()
	}
	if err != nil {
		h.completeDownload(callback, errorText(err))
		return goja.Null()
	}
	go func() {
		failure := ""
		if err := h.downloadTo(context.Background(), rawURL, path, options); err != nil {
			failure = errorText(err)
		}
		h.rt.Post(func() { h.completeDownload(callback, failure) })
	}()
	return goja.Null()
}

// completeDownload runs the source's callback on the loop.
func (h *Host) completeDownload(callback goja.Callable, failure string) {
	if callback == nil {
		return
	}
	var arg goja.Value = goja.Null()
	if failure != "" {
		arg = h.vm.ToValue(failure)
	}
	_, _ = callback(goja.Undefined(), arg)
}

// downloadTo streams a url into a file.
func (h *Host) downloadTo(ctx context.Context, rawURL, path string, options *netOptions) error {
	client := h.HTTP
	if options != nil && options.hasSession {
		session, ok := h.sessions.get(options.sessionID)
		if !ok {
			return optionError("Invalid network session")
		}
		client = session
	}
	limit := int64(maxDownload)
	if options != nil && options.maxBytes > 0 {
		limit = options.maxBytes
	}
	resp, err := client.Get(ctx, rawURL, nil)
	if err != nil {
		return err
	}
	if int64(len(resp.Body)) > limit {
		return newJSError("IOException", "Download exceeds the size limit")
	}
	return writeFile(path, resp.Body)
}

// --- async plumbing -----------------------------------------------------

// async runs work off the VM goroutine and settles a promise on the loop.
func (h *Host) async(work func(ctx context.Context) (any, error)) goja.Value {
	promise, resolve, reject := h.vm.NewPromise()
	if h.closed {
		_ = reject(errorText(errHost))
		return h.vm.ToValue(promise)
	}
	ctx, cancel := h.Context(context.Background())
	go func() {
		defer cancel()
		value, err := work(ctx)
		h.rt.Post(func() {
			if err != nil {
				_ = reject(errorText(err))
				return
			}
			_ = resolve(value)
		})
	}()
	return h.vm.ToValue(promise)
}
