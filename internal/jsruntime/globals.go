package jsruntime

import (
	"github.com/dop251/goja"

	network "tv-windows/internal/net"
)

// TextEncoder and TextDecoder are part of the JavaScript runtime Android's
// QuickJS build provides, and sources use them for both scraped bytes and
// generated bodies. goja ships neither, so they are installed next to the host
// bridge.
//
// Java: quickjs's stdlib exposes them; nothing in the app implements them.

// installGlobals adds the missing standard globals.
func installGlobals(vm *goja.Runtime) error {
	if err := vm.Set("TextEncoder", textEncoderConstructor(vm)); err != nil {
		return err
	}
	return vm.Set("TextDecoder", textDecoderConstructor(vm))
}

// textEncoderConstructor builds the TextEncoder class.
func textEncoderConstructor(vm *goja.Runtime) func(call goja.ConstructorCall) *goja.Object {
	return func(call goja.ConstructorCall) *goja.Object {
		object := vm.NewObject()
		_ = object.Set("encoding", "utf-8")
		_ = object.Set("encode", func(call goja.FunctionCall) goja.Value {
			text := ""
			if arg := call.Argument(0); !goja.IsUndefined(arg) {
				text = arg.String()
			}
			return bytesToView(vm, []byte(text))
		})
		return object
	}
}

// textDecoderConstructor builds the TextDecoder class.
func textDecoderConstructor(vm *goja.Runtime) func(call goja.ConstructorCall) *goja.Object {
	return func(call goja.ConstructorCall) *goja.Object {
		label := "utf-8"
		if arg := call.Argument(0); !goja.IsUndefined(arg) && !goja.IsNull(arg) {
			label = arg.String()
		}
		object := vm.NewObject()
		_ = object.Set("encoding", label)
		_ = object.Set("decode", func(call goja.FunctionCall) goja.Value {
			data := viewBytes(call.Argument(0))
			if data == nil {
				return vm.ToValue("")
			}
			if isUTF8Label(label) {
				return vm.ToValue(string(data))
			}
			return vm.ToValue(network.DecodeText(data, label))
		})
		return object
	}
}

// isUTF8Label reports whether a decoder label means UTF-8.
func isUTF8Label(label string) bool {
	switch lowerASCII(label) {
	case "", "utf-8", "utf8", "unicode-1-1-utf-8":
		return true
	}
	return false
}

// bytesToView wraps bytes in a Uint8Array, which is what encode() must return.
func bytesToView(vm *goja.Runtime, data []byte) goja.Value {
	value, err := vm.RunString("(function(bytes){return new Uint8Array(bytes);})")
	if err != nil {
		return vm.ToValue(data)
	}
	callable, ok := goja.AssertFunction(value)
	if !ok {
		return vm.ToValue(data)
	}
	view, err := callable(goja.Undefined(), vm.ToValue(bytesToArrayBuffer(vm, data)))
	if err != nil {
		return vm.ToValue(data)
	}
	return view
}

// bytesToArrayBuffer copies bytes into an ArrayBuffer. goja sizes the buffer
// from the slice it is handed, so the bytes are passed through directly.
func bytesToArrayBuffer(vm *goja.Runtime, data []byte) goja.ArrayBuffer {
	copied := make([]byte, len(data))
	copy(copied, data)
	return vm.NewArrayBuffer(copied)
}

// viewBytes reads the bytes behind an ArrayBuffer or a typed array.
func viewBytes(value goja.Value) []byte {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return nil
	}
	switch typed := value.Export().(type) {
	case goja.ArrayBuffer:
		return typed.Bytes()
	case []byte:
		return typed
	}
	// A typed array exports as a slice of its element values, so the length
	// and contents are read from the object instead of the export.
	object, ok := value.(*goja.Object)
	if !ok {
		return nil
	}
	lengthValue := object.Get("length")
	if lengthValue == nil || goja.IsUndefined(lengthValue) {
		return nil
	}
	length := int(lengthValue.ToInteger())
	if length <= 0 || length > 64<<20 {
		return nil
	}
	out := make([]byte, length)
	for i := 0; i < length; i++ {
		out[i] = byte(object.Get(itoa(i)).ToInteger())
	}
	return out
}

// lowerASCII lowercases ASCII without allocating a new table lookup.
func lowerASCII(text string) string {
	out := make([]byte, len(text))
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return string(out)
}
