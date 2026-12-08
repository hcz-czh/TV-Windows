package jsruntime

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/dop251/goja"
)

// ErrClosed reports a call on a released runtime.
var ErrClosed = errors.New("jsruntime: runtime is closed")

// callResult is what a finished call delivers to its waiting goroutine.
type callResult struct {
	value goja.Value
	err   error
}

// Runtime owns one goja VM running one source pack.
//
// goja is single threaded, so the VM lives on a private goroutine ("the
// loop") and every interaction is posted to it as a job. That is the same
// shape the Android client has: ctx.execute runs work on the JS thread while
// Kotlin callers wait on futures. Keeping the loop alive outside calls also
// lets a proxy response body pull chunks from a JS generator.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/crawler/Spider.java
type Runtime struct {
	vm     *goja.Runtime
	host   *Host
	bundle *Bundle
	spider goja.Value

	jobs chan func()
	quit chan struct{}
	// closed is closed when the loop has stopped.
	closed chan struct{}
	once   sync.Once
}

// New builds a runtime from a bundle.
func New(bundle *Bundle, host *Host) (*Runtime, error) {
	if bundle == nil {
		return nil, errors.New("jsruntime: nil bundle")
	}
	if host == nil {
		host = &Host{}
	}
	rt := &Runtime{
		vm:     goja.New(),
		host:   host,
		bundle: bundle,
		jobs:   make(chan func(), 256),
		quit:   make(chan struct{}),
		closed: make(chan struct{}),
	}
	rt.vm.SetMaxCallStackSize(8192)
	host.attachRuntime(rt)

	if err := rt.bootstrap(); err != nil {
		close(rt.closed)
		return nil, err
	}
	go rt.loop()
	return rt, nil
}

// bootstrap evaluates the bundle on the calling goroutine, before the loop
// starts. No other goroutine can touch the VM yet, so this is safe.
func (rt *Runtime) bootstrap() error {
	// The bridge must exist before the bundle runs: its helpers read
	// globalThis.__host while the module is evaluated.
	if err := installGlobals(rt.vm); err != nil {
		return fmt.Errorf("jsruntime: install globals: %w", err)
	}
	rt.host.bind(rt.vm)
	if _, err := rt.vm.RunString(rt.bundle.JS); err != nil {
		return fmt.Errorf("jsruntime: evaluate %s: %w", rt.bundle.Name, err)
	}
	rt.spider = rt.host.spider
	if rt.spider == nil || goja.IsUndefined(rt.spider) || goja.IsNull(rt.spider) {
		return fmt.Errorf("jsruntime: %s did not expose a spider", rt.bundle.Name)
	}
	return nil
}

// loop owns the VM for the lifetime of the runtime.
func (rt *Runtime) loop() {
	defer close(rt.closed)
	for {
		select {
		case job := <-rt.jobs:
			rt.runJob(job)
		case <-rt.quit:
			return
		}
	}
}

// runJob executes one job, absorbing panics: a source that throws must not
// take the runtime down.
func (rt *Runtime) runJob(job func()) {
	defer func() {
		if recovered := recover(); recovered != nil {
			rt.host.logf("jsruntime: job panicked: %v", recovered)
		}
	}()
	job()
}

// Post schedules job on the loop. Host goroutines use it to hand work back.
//
// Post never blocks: a full queue means the JavaScript source is not draining
// its own completions, so the job is dropped after the runtime closes.
func (rt *Runtime) Post(job func()) {
	select {
	case rt.jobs <- job:
	case <-rt.closed:
	}
}

// Name is the source pack's specifier.
func (rt *Runtime) Name() string {
	if rt.bundle == nil {
		return ""
	}
	return rt.bundle.Name
}

// Close stops the loop and releases host resources.
func (rt *Runtime) Close() error {
	rt.once.Do(func() {
		close(rt.quit)
		<-rt.closed
		rt.host.close()
	})
	return nil
}

// Call invokes one spider method and waits for the promise it returns.
func (rt *Runtime) Call(ctx context.Context, method string, args ...any) (goja.Value, error) {
	return rt.call(ctx, rt.spider, method, args, true)
}

// CallFunc invokes a JavaScript function on the loop and waits for whatever
// it returns, unwrapping a promise when there is one. Streams use it to pull
// chunks from a source-defined async generator.
func (rt *Runtime) CallFunc(ctx context.Context, fn goja.Value, args ...any) (goja.Value, error) {
	return rt.invoke(ctx, func(vm *goja.Runtime) (goja.Callable, goja.Value, error) {
		callable, ok := goja.AssertFunction(fn)
		if !ok {
			return nil, nil, errors.New("jsruntime: value is not a function")
		}
		return callable, goja.Undefined(), nil
	}, args, true)
}

// CallDialogAction routes an event back to the dialog action handler.
func (rt *Runtime) CallDialogAction(ctx context.Context, id, event string) (goja.Value, error) {
	if rt.host.dialog == nil || goja.IsUndefined(rt.host.dialog) {
		return nil, errors.New("jsruntime: no dialog handler")
	}
	return rt.call(ctx, rt.host.dialog, "action", []any{id, jsonValue(rt.vm, event)}, false)
}

// call posts a method invocation to the loop and waits for its outcome.
func (rt *Runtime) call(ctx context.Context, object goja.Value, method string, args []any, await bool) (goja.Value, error) {
	target, ok := object.(*goja.Object)
	if !ok {
		return nil, errors.New("jsruntime: target is not an object")
	}
	return rt.invoke(ctx, func(*goja.Runtime) (goja.Callable, goja.Value, error) {
		callable, ok := goja.AssertFunction(target.Get(method))
		if !ok {
			return nil, nil, fmt.Errorf("jsruntime: %s is not a function", method)
		}
		return callable, target, nil
	}, args, await)
}

// resolver looks a callable up on the loop goroutine, where the VM is safe.
type resolver func(vm *goja.Runtime) (fn goja.Callable, this goja.Value, err error)

// invoke posts the invocation to the loop and waits for its outcome.
func (rt *Runtime) invoke(ctx context.Context, resolve resolver, args []any, await bool) (goja.Value, error) {
	result := make(chan callResult, 1)
	rt.Post(func() {
		rt.invokeOnLoop(resolve, args, await, result)
	})
	select {
	case res := <-result:
		return res.value, res.err
	case <-ctx.Done():
		// A runaway source is stopped by interrupting the VM; the loop is
		// busy inside JavaScript, so the interrupt is the only signal it can
		// observe.
		rt.vm.Interrupt(ctx.Err())
		return nil, ctx.Err()
	case <-rt.closed:
		return nil, ErrClosed
	}
}

// invokeOnLoop runs on the loop goroutine. It must never block: the promise
// handlers it installs run as microtasks of the same job.
func (rt *Runtime) invokeOnLoop(resolve resolver, args []any, await bool, out chan<- callResult) {
	callable, this, err := resolve(rt.vm)
	if err != nil {
		out <- callResult{err: err}
		return
	}
	values := make([]goja.Value, len(args))
	for i, arg := range args {
		values[i] = rt.vm.ToValue(arg)
	}
	result, exception := rt.apply(callable, this, values)
	if exception != nil {
		out <- callResult{err: exception}
		return
	}
	if !await {
		out <- callResult{value: result}
		return
	}
	promise := rt.asPromise(result)
	if promise == nil {
		out <- callResult{value: result}
		return
	}
	// The handlers run as microtasks of this job, so the outcome arrives
	// without the loop having to poll the promise state.
	rt.watch(promise, out)
}

// apply calls fn and converts a JavaScript throw into an error.
func (rt *Runtime) apply(fn goja.Callable, this goja.Value, args []goja.Value) (value goja.Value, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			if exception, ok := recovered.(*goja.Exception); ok {
				err = exception
				return
			}
			err = fmt.Errorf("jsruntime: %v", recovered)
		}
	}()
	return fn(this, args...)
}

// asPromise returns the goja promise behind a value, or nil.
func (rt *Runtime) asPromise(value goja.Value) *goja.Promise {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return nil
	}
	promise, ok := value.Export().(*goja.Promise)
	if !ok {
		return nil
	}
	return promise
}

// watch attaches settle handlers to promise and reports the outcome.
func (rt *Runtime) watch(promise *goja.Promise, out chan<- callResult) {
	switch promise.State() {
	case goja.PromiseStateFulfilled:
		out <- callResult{value: promise.Result()}
		return
	case goja.PromiseStateRejected:
		out <- callResult{err: promiseError(promise.Result())}
		return
	}
	object := rt.vm.ToValue(promise).ToObject(rt.vm)
	then, ok := goja.AssertFunction(object.Get("then"))
	if !ok {
		out <- callResult{err: errors.New("jsruntime: promise has no then")}
		return
	}
	deliver := func(call goja.FunctionCall) goja.Value {
		value := call.Argument(0)
		out <- callResult{value: value}
		return goja.Undefined()
	}
	reject := func(call goja.FunctionCall) goja.Value {
		out <- callResult{err: promiseError(call.Argument(0))}
		return goja.Undefined()
	}
	if _, err := then(object, rt.vm.ToValue(deliver), rt.vm.ToValue(reject)); err != nil {
		out <- callResult{err: err}
	}
}

// promiseError turns a rejection reason into an error.
func promiseError(reason goja.Value) error {
	if reason == nil || goja.IsUndefined(reason) || goja.IsNull(reason) {
		return errors.New("jsruntime: the source rejected the call")
	}
	if object, ok := reason.(*goja.Object); ok {
		name := object.Get("name")
		message := object.Get("message")
		text := ""
		if message != nil && !goja.IsUndefined(message) {
			text = message.String()
		}
		if name != nil && !goja.IsUndefined(name) {
			label := name.String()
			if text == "" {
				return errors.New(label)
			}
			return fmt.Errorf("%s: %s", label, text)
		}
		if text != "" {
			return errors.New(text)
		}
	}
	return errors.New(reason.String())
}

// ValueString renders a call result the way the protocol consumes it: JSON
// text for data methods, a plain string for live playlists.
func ValueString(value goja.Value) string {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return ""
	}
	if text, ok := value.Export().(string); ok {
		return text
	}
	return value.String()
}

// ValueBool renders a predicate result.
func ValueBool(value goja.Value) bool {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return false
	}
	return value.ToBoolean()
}

// jsonValue parses JSON text into a value the VM can use, falling back to the
// raw string when the text is not JSON.
func jsonValue(vm *goja.Runtime, text string) goja.Value {
	trimmed := trimSpace(text)
	if trimmed == "" {
		return goja.Undefined()
	}
	value, err := vm.RunString("(" + trimmed + ")")
	if err != nil {
		return vm.ToValue(text)
	}
	return value
}

func trimSpace(text string) string {
	start, end := 0, len(text)
	for start < end && (text[start] == ' ' || text[start] == '\t' || text[start] == '\n' || text[start] == '\r') {
		start++
	}
	for end > start && (text[end-1] == ' ' || text[end-1] == '\t' || text[end-1] == '\n' || text[end-1] == '\r') {
		end--
	}
	return text[start:end]
}
