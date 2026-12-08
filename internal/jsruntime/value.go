package jsruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dop251/goja"
)

// The bridge exchanges plain data with JavaScript, so these helpers convert
// between goja values and Go types in one place.

// errorf builds a plain error the way fmt.Errorf does.
func errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }

// exportJSON converts a JavaScript value into plain Go data through JSON,
// which flattens proxies, plain objects and arrays into the shapes the
// option parsers expect.
func exportJSON(value goja.Value) (any, error) {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return nil, nil
	}
	encoded, err := json.Marshal(value.Export())
	if err != nil {
		return nil, err
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

// jsonArgument renders an object argument back to JSON text. Android binds
// these parameters as QuickJS.Json, whose text() is what the validators parse.
func jsonArgument(vm *goja.Runtime, value goja.Value) (string, error) {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return "", nil
	}
	encoded, err := value.ToObject(vm).MarshalJSON()
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// toInt reads an integral number from decoded JSON.
func toInt(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		if typed != float64(int64(typed)) {
			return 0, false
		}
		return int(typed), true
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, false
		}
		return int(parsed), true
	}
	return 0, false
}

// toInt64 reads an integral number that may exceed int range.
func toInt64(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		if typed != float64(int64(typed)) {
			return 0, false
		}
		return int64(typed), true
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

// optionalInt reads a value that may be null or missing.
func optionalInt(value goja.Value) (int, bool) {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return 0, false
	}
	return int(value.ToInteger()), true
}

// scalarText renders a decoded JSON scalar for a query or form field.
func scalarText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case float64:
		if typed == float64(int64(typed)) {
			return fmt.Sprintf("%d", int64(typed))
		}
		return fmt.Sprintf("%v", typed)
	default:
		return fmt.Sprintf("%v", typed)
	}
}

// writeFile stores a download, creating the parent directory.
func writeFile(path string, data []byte) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, data, 0o644)
}

// errNotAnObject reports a bridge call with the wrong argument shape.
var errNotAnObject = errors.New("jsruntime: expected an object")
