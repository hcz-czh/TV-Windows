package jsruntime

import (
	"context"
	"errors"
	"sync"

	"github.com/dop251/goja"
)

// host.dialog is how a source describes a small form (usually a login or a
// filter) and gets the user's answer back. Android shows it with native views
// and routes every interaction through the dialogActions object the bundle
// registered; the desktop app exposes the same protocol through DialogHandler,
// which the UI layer implements.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/method/Dialogs.java
//
// DialogRequest is one open dialog.
type DialogRequest struct {
	// ID is the callback id the source passed, or "" when it has no callback.
	ID string
	// Options is the raw JSON the source described the dialog with.
	Options string
	// Act sends one interaction back to the source. It returns the update the
	// source produced, which the UI applies to the open dialog.
	Act func(ctx context.Context, event string) (string, error)
	// Close releases the dialog and its callback slot.
	Close func()
}

// DialogHandler shows the request and returns when the dialog is dismissed.
// A nil handler makes host.dialog reject, which surfaces as a failed call.
type DialogHandler func(request *DialogRequest) error

// dialogTable holds open dialogs by callback id.
type dialogTable struct {
	mu      sync.Mutex
	open    map[string]*DialogRequest
	closed  bool
	handler DialogHandler
}

func newDialogTable() *dialogTable {
	return &dialogTable{open: map[string]*DialogRequest{}}
}

func (t *dialogTable) put(id string, request *DialogRequest) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if id != "" {
		t.open[id] = request
	}
}

func (t *dialogTable) get(id string) (*DialogRequest, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	request, ok := t.open[id]
	return request, ok
}

func (t *dialogTable) remove(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.open, id)
}

func (t *dialogTable) closeAll() {
	t.mu.Lock()
	requests := t.open
	t.open = map[string]*DialogRequest{}
	t.closed = true
	t.mu.Unlock()
	for _, request := range requests {
		if request.Close != nil {
			request.Close()
		}
	}
}

// bridgeDialog serves host.dialog.
func (h *Host) bridgeDialog(call goja.FunctionCall) goja.Value {
	options := call.Argument(0)
	if options == nil || goja.IsUndefined(options) || goja.IsNull(options) {
		return h.vm.ToValue(h.rejectedPromise(newJSError("IllegalArgumentException", "Dialog options are required")))
	}
	text := ""
	if exported, err := exportJSON(options); err == nil && exported != nil {
		text = jsonText(exported)
	} else {
		text = options.String()
	}
	id := ""
	if value := call.Argument(1); value != nil && !goja.IsUndefined(value) && !goja.IsNull(value) {
		id = value.String()
	}
	handler := h.Dialogs
	if handler == nil {
		return h.vm.ToValue(h.rejectedPromise(errors.New("jsruntime: dialogs are not available")))
	}
	request := &DialogRequest{ID: id, Options: text}
	request.Act = func(ctx context.Context, event string) (string, error) {
		return h.rt.ActOnDialog(ctx, id, event)
	}
	request.Close = func() { h.dialogs.remove(id) }
	h.dialogs.put(id, request)
	promise, resolve, reject := h.vm.NewPromise()
	go func() {
		err := handler(request)
		h.rt.Post(func() {
			h.dialogs.remove(id)
			if err != nil {
				_ = reject(errorText(err))
				return
			}
			_ = resolve(goja.Null())
		})
	}()
	return h.vm.ToValue(promise)
}

// ActOnDialog routes one interaction to the dialogActions handler, which the
// bundle registered through host.attach.
func (rt *Runtime) ActOnDialog(ctx context.Context, id, event string) (string, error) {
	value, err := rt.CallDialogAction(ctx, id, event)
	if err != nil {
		return "", err
	}
	return ValueString(value), nil
}
