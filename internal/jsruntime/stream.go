package jsruntime

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// Streams let a source hand the player a body it generated itself, or read a
// remote body in chunks. Android keeps them on the call that opened them and
// drops them when it ends; the desktop app keeps them until the player closes
// them, because the proxy outlives the source call.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/method/Streams.java
const (
	// maxChunk is the ceiling for one streamRead, matching Streams.read.
	maxChunk = 1 << 20
	// readTimeout bounds a chunk read so a stalled body cannot hang a player.
	readTimeout = 30 * time.Second
)

// streamHandle is one open body, either remote or source generated.
type streamHandle struct {
	// pull returns the next chunk, or nil at the end of the body.
	pull func(size int) ([]byte, error)
	// cancel releases the producer exactly once.
	cancel func()
	once   sync.Once
	mu     sync.Mutex
	closed bool
}

// close releases the handle.
func (s *streamHandle) close() {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		if s.cancel != nil {
			s.cancel()
		}
	})
}

// isClosed reports whether close already ran.
func (s *streamHandle) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// streamTable maps the tokens the helpers pass around.
type streamTable struct {
	mu      sync.Mutex
	streams map[string]*streamHandle
	next    int
}

func newStreamTable() *streamTable {
	return &streamTable{streams: map[string]*streamHandle{}}
}

func (t *streamTable) add(handle *streamHandle) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.next++
	token := "tvstream:" + strconv.Itoa(t.next)
	t.streams[token] = handle
	return token
}

func (t *streamTable) get(token string) (*streamHandle, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	handle, ok := t.streams[token]
	return handle, ok
}

func (t *streamTable) remove(token string) (*streamHandle, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	handle, ok := t.streams[token]
	if ok {
		delete(t.streams, token)
	}
	return handle, ok
}

func (t *streamTable) closeAll() {
	t.mu.Lock()
	handles := make([]*streamHandle, 0, len(t.streams))
	for _, handle := range t.streams {
		handles = append(handles, handle)
	}
	t.streams = map[string]*streamHandle{}
	t.mu.Unlock()
	for _, handle := range handles {
		handle.close()
	}
}

// Stream opens a token for a body produced by the caller.
func (h *Host) Stream(pull func(size int) ([]byte, error), cancel func()) (string, error) {
	if h.closed {
		return "", errHost
	}
	handle := &streamHandle{pull: pull, cancel: cancel}
	return h.streams.add(handle), nil
}

// ReadStream reads one chunk for whoever holds a token.
func (h *Host) ReadStream(token string, size int) ([]byte, bool, error) {
	handle, ok := h.streams.get(token)
	if !ok {
		return nil, false, fmt.Errorf("jsruntime: unknown stream %q", token)
	}
	if size < 1 || size > maxChunk {
		return nil, false, newJSError("IllegalArgumentException", "Chunk size must be 1..1048576 bytes")
	}
	chunk, err := handle.pull(size)
	if err != nil {
		h.streams.remove(token)
		handle.close()
		return nil, false, err
	}
	if chunk == nil {
		h.streams.remove(token)
		handle.close()
		return nil, true, nil
	}
	return chunk, false, nil
}

// CloseStream releases a token.
func (h *Host) CloseStream(token string) bool {
	handle, ok := h.streams.remove(token)
	if !ok {
		return false
	}
	handle.close()
	return true
}

// bridgeStream serves host.stream (player facing) and host.openStream.
func (h *Host) bridgeStream(reader bool) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		rawURL := call.Argument(0).String()
		options, err := parseNetOptions(call.Argument(1))
		return h.async(func(ctx context.Context) (any, error) {
			if err != nil {
				return nil, err
			}
			return h.openRemoteStream(ctx, rawURL, options)
		})
	}
}

// openRemoteStream starts a request whose body the caller reads in chunks.
func (h *Host) openRemoteStream(ctx context.Context, rawURL string, options *netOptions) (any, error) {
	client, err := h.clientFor(options)
	if err != nil {
		return nil, err
	}
	method, err := requestMethod(options.method)
	if err != nil {
		return nil, err
	}
	body, contentType, err := requestBody(options, method)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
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
	resp, err := client.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, &statusOpenError{code: resp.StatusCode}
	}
	handle := &streamHandle{
		pull: func(size int) ([]byte, error) {
			buffer := make([]byte, size)
			done := make(chan struct{})
			var (
				count   int
				readErr error
			)
			go func() {
				defer close(done)
				count, readErr = resp.Body.Read(buffer)
			}()
			select {
			case <-done:
			case <-time.After(readTimeout):
				return nil, newJSError("SocketTimeoutException", "Timed out")
			}
			// A body may return its final bytes together with io.EOF, so the
			// count is checked before the error: dropping those bytes would
			// truncate the last chunk of a file.
			if count > 0 {
				return buffer[:count], nil
			}
			if readErr == io.EOF {
				return nil, nil
			}
			if readErr != nil {
				return nil, readErr
			}
			return nil, nil
		},
		cancel: func() { _ = resp.Body.Close() },
	}
	token := h.streams.add(handle)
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
	return map[string]any{
		"code":        resp.StatusCode,
		"headers":     headers,
		"contentType": resp.Header.Get("Content-Type"),
		"token":       token,
	}, nil
}

// statusOpenError reports a non-2xx stream open the way Android's streamError
// does, without a token.
type statusOpenError struct{ code int }

func (e *statusOpenError) Error() string { return fmt.Sprintf("HTTP %d", e.code) }

// bridgeStreamBody registers a body the source generates through callbacks.
func (h *Host) bridgeStreamBody(call goja.FunctionCall) goja.Value {
	pull, _ := goja.AssertFunction(call.Argument(0))
	cancel, _ := goja.AssertFunction(call.Argument(1))
	if pull == nil {
		return h.vm.ToValue(map[string]any{"error": "Stream body requires a pull callback"})
	}
	handle := &streamHandle{
		pull: func(size int) ([]byte, error) {
			value, err := h.rt.CallFunc(context.Background(), h.vm.ToValue(pull), size)
			if err != nil {
				return nil, err
			}
			if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
				return nil, nil
			}
			data, ok := exportBytes(value)
			if !ok {
				return nil, newJSError("TypeError", "Stream body must yield bytes")
			}
			if len(data) > size {
				return nil, newJSError("IllegalStateException", "Invalid proxy stream chunk")
			}
			return data, nil
		},
		cancel: func() {
			if cancel != nil {
				_, _ = h.rt.CallFunc(context.Background(), h.vm.ToValue(cancel))
			}
		},
	}
	token := h.streams.add(handle)
	return h.vm.ToValue(map[string]any{"token": token})
}

// bridgeStreamRead reads one chunk for the openStream helper.
func (h *Host) bridgeStreamRead(call goja.FunctionCall) goja.Value {
	token := call.Argument(0).String()
	size, ok := optionalInt(call.Argument(1))
	if !ok {
		size = 65536
	}
	chunk, eof, err := h.ReadStream(token, size)
	if err != nil {
		promise, _, reject := h.vm.NewPromise()
		_ = reject(errorText(err))
		return h.vm.ToValue(promise)
	}
	promise, resolve, _ := h.vm.NewPromise()
	if eof {
		_ = resolve(goja.Null())
		return h.vm.ToValue(promise)
	}
	_ = resolve(h.vm.ToValue(h.toArrayBuffer(chunk)))
	return h.vm.ToValue(promise)
}

// bridgeStreamClose releases a token.
func (h *Host) bridgeStreamClose(call goja.FunctionCall) goja.Value {
	return h.vm.ToValue(h.CloseStream(call.Argument(0).String()))
}

// stringJoin is a small helper for error text.
func stringJoin(values ...string) string { return strings.Join(values, " ") }
