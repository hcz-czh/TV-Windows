package jsruntime

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/gorilla/websocket"
)

// host.ws returns the first message of a socket and then keeps the socket
// alive for the source; host.connect is the callback based variant. Both use
// the table below so socketClose and socketSend can find their socket by id.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/method/Sockets.java
type socketHandle struct {
	id      int
	conn    *websocket.Conn
	writeMu sync.Mutex
	closed  bool
}

// socketTable maps the ids host.connect hands out.
type socketTable struct {
	mu      sync.Mutex
	sockets map[int]*socketHandle
	next    int
}

func newSocketTable() *socketTable {
	return &socketTable{sockets: map[int]*socketHandle{}}
}

func (t *socketTable) open(conn *websocket.Conn) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.next++
	handle := &socketHandle{id: t.next, conn: conn}
	t.sockets[handle.id] = handle
	return handle.id
}

func (t *socketTable) get(id int) (*socketHandle, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	handle, ok := t.sockets[id]
	return handle, ok
}

func (t *socketTable) remove(id int) (*socketHandle, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	handle, ok := t.sockets[id]
	if ok {
		delete(t.sockets, id)
	}
	return handle, ok
}

func (t *socketTable) closeAll() {
	t.mu.Lock()
	handles := make([]*socketHandle, 0, len(t.sockets))
	for _, handle := range t.sockets {
		handles = append(handles, handle)
	}
	t.sockets = map[int]*socketHandle{}
	t.mu.Unlock()
	for _, handle := range handles {
		_ = handle.conn.Close()
	}
}

// doWebSocket performs the handshake for host.ws and resolves with the first
// message, which is what the Android implementation does: the reply object is
// the first frame, and the socket stays open for later reads.
func (h *Host) doWebSocket(ctx context.Context, rawURL string, options *netOptions) (any, error) {
	dialer := websocket.Dialer{
		HandshakeTimeout: time.Duration(options.timeout) * time.Millisecond,
	}
	if options.timeout <= 0 {
		dialer.HandshakeTimeout = time.Duration(defaultTimeout) * time.Millisecond
	}
	headers := make(map[string][]string, len(options.headers))
	for key, value := range options.headers {
		headers[key] = []string{value}
	}
	conn, resp, err := dialer.DialContext(ctx, rawURL, headers)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		return map[string]any{
			"code":    code,
			"headers": map[string]any{},
			"content": "",
			"error":   "WebSocket handshake failed (HTTP " + itoa(code) + ")",
		}, nil
	}
	if options.body != nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(*options.body))
	}
	messageType, payload, err := conn.ReadMessage()
	if err != nil {
		_ = conn.Close()
		return map[string]any{
			"code":    101,
			"headers": map[string]any{},
			"content": "",
			"error":   "IOException: WebSocket closed before a message",
		}, nil
	}
	h.sockets.open(conn)
	return map[string]any{
		"code":    101,
		"headers": map[string]any{},
		"content": messageContent(h, messageType, payload),
	}, nil
}

// messageContent renders a frame as text or bytes.
func messageContent(h *Host, messageType int, payload []byte) any {
	if messageType == websocket.TextMessage {
		return string(payload)
	}
	return h.vm.ToValue(h.toArrayBuffer(payload))
}

// bridgeConnect opens a socket and reports every event to a callback.
func (h *Host) bridgeConnect(call goja.FunctionCall) goja.Value {
	rawURL := call.Argument(0).String()
	options, err := parseNetOptions(call.Argument(1))
	callback, _ := goja.AssertFunction(call.Argument(2))
	if err != nil || callback == nil {
		return h.vm.ToValue(0)
	}
	// The id has to exist before the first event fires, so the socket is
	// registered here and filled in once the dial completes.
	id := h.sockets.reserve()
	go func() {
		dialer := websocket.Dialer{
			HandshakeTimeout: time.Duration(options.timeout) * time.Millisecond,
		}
		if options.timeout <= 0 {
			dialer.HandshakeTimeout = time.Duration(defaultTimeout) * time.Millisecond
		}
		headers := make(map[string][]string, len(options.headers))
		for key, value := range options.headers {
			headers[key] = []string{value}
		}
		conn, resp, dialErr := dialer.Dial(rawURL, headers)
		if dialErr != nil {
			code := 0
			if resp != nil {
				code = resp.StatusCode
			}
			h.rt.Post(func() {
				h.emitSocket(callback, map[string]any{"type": "error", "code": code, "error": dialErr.Error()})
			})
			return
		}
		h.sockets.attach(id, conn)
		h.rt.Post(func() {
			h.emitSocket(callback, map[string]any{"type": "open", "code": 101})
		})
		if options.body != nil {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(*options.body))
		}
		for {
			messageType, payload, readErr := conn.ReadMessage()
			if readErr != nil {
				h.sockets.remove(id)
				reason := readErr.Error()
				h.rt.Post(func() {
					h.emitSocket(callback, map[string]any{"type": "close", "code": closeCode(readErr), "reason": reason})
				})
				_ = conn.Close()
				return
			}
			binary := messageType != websocket.TextMessage
			event := map[string]any{"type": "message", "binary": binary}
			if binary {
				content := append([]byte(nil), payload...)
				h.rt.Post(func() {
					event["content"] = h.vm.ToValue(h.toArrayBuffer(content))
					h.emitSocket(callback, event)
				})
				continue
			}
			text := string(payload)
			h.rt.Post(func() {
				event["content"] = text
				h.emitSocket(callback, event)
			})
		}
	}()
	return h.vm.ToValue(id)
}

// emitSocket calls the source listener; it runs on the loop.
func (h *Host) emitSocket(callback goja.Callable, event map[string]any) {
	if _, err := callback(goja.Undefined(), h.vm.ToValue(event)); err != nil {
		h.logf("jsruntime: socket listener failed: %v", err)
	}
}

// bridgeSocketSend writes text or bytes to a socket.
func (h *Host) bridgeSocketSend(call goja.FunctionCall) goja.Value {
	id, ok := optionalInt(call.Argument(0))
	if !ok {
		return h.vm.ToValue(false)
	}
	handle, ok := h.sockets.get(id)
	if !ok {
		return h.vm.ToValue(false)
	}
	handle.writeMu.Lock()
	defer handle.writeMu.Unlock()
	text := call.Argument(1)
	if !goja.IsNull(text) && !goja.IsUndefined(text) {
		if err := handle.conn.WriteMessage(websocket.TextMessage, []byte(text.String())); err != nil {
			return h.vm.ToValue(false)
		}
		return h.vm.ToValue(true)
	}
	data, ok := exportBytes(call.Argument(2))
	if !ok {
		return h.vm.ToValue(false)
	}
	if err := handle.conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
		return h.vm.ToValue(false)
	}
	return h.vm.ToValue(true)
}

// bridgeSocketClose closes a socket, reporting cancellation through the code.
func (h *Host) bridgeSocketClose(call goja.FunctionCall) goja.Value {
	id, ok := optionalInt(call.Argument(0))
	if !ok {
		return goja.Null()
	}
	cancel := call.Argument(1).ToBoolean()
	handle, ok := h.sockets.remove(id)
	if !ok {
		return goja.Null()
	}
	code := websocket.CloseNormalClosure
	if cancel {
		code = websocket.CloseGoingAway
	}
	_ = handle.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(code, ""), time.Now().Add(time.Second))
	_ = handle.conn.Close()
	return goja.Null()
}

// exportBytes reads an ArrayBuffer, a typed array or a byte slice.
func exportBytes(value goja.Value) ([]byte, bool) {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return nil, false
	}
	switch typed := value.Export().(type) {
	case goja.ArrayBuffer:
		return append([]byte(nil), typed.Bytes()...), true
	case []byte:
		return typed, true
	case []any:
		out := make([]byte, len(typed))
		for i, item := range typed {
			number, ok := toInt(item)
			if !ok || number < 0 || number > 255 {
				return nil, false
			}
			out[i] = byte(number)
		}
		return out, true
	}
	return nil, false
}

// closeCode extracts the close status of a read error.
func closeCode(err error) int {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		return closeErr.Code
	}
	return websocket.CloseAbnormalClosure
}

// reserve hands out a socket id before the dial finishes.
func (t *socketTable) reserve() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.next++
	return t.next
}

// attach binds a connection to a reserved id.
func (t *socketTable) attach(id int, conn *websocket.Conn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sockets[id] = &socketHandle{id: id, conn: conn}
}

// itoa avoids importing strconv just for an error message.
func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 8)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
