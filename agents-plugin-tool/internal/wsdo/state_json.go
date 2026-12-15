package wsdo

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dop251/goja"
)

// Goja's public ExportType cannot distinguish native objects/arrays from Go
// map[string]any/[]any wrappers. Inspect only the implementation type metadata
// (never its data, and never Export, which traverses getters). Fail closed when
// an engine upgrade adds an unfamiliar implementation; the native/host tests
// pin this boundary to the Goja version in go.mod.
func isHostExport(obj *goja.Object) bool {
	impl := reflect.ValueOf(obj).Elem().FieldByName("self")
	if !impl.IsValid() || impl.Kind() != reflect.Interface || impl.IsNil() {
		return true
	}
	typ := impl.Elem().Type()
	if typ.Kind() != reflect.Pointer {
		return true
	}
	switch typ.Elem().Name() {
	case "baseObject", "arrayObject", "sparseArrayObject":
		return typ.Elem().PkgPath() != "github.com/dop251/goja"
	}
	return true
}

func (b *hostBridge) jsValue(read func() goja.Value) (v goja.Value) {
	b.state.leaveHost()
	defer b.state.enterHost()
	return read()
}

type statePathSegment struct {
	property string
	index    int64
	isIndex  bool
}

type stateEncoder struct {
	b      *hostBridge
	data   []byte
	active map[*goja.Object]bool
	path   [StateMaxDepth + 1]statePathSegment
}

func (b *hostBridge) encodeStateJSON(v goja.Value) (data string, err error) {
	e := &stateEncoder{b: b, active: make(map[*goja.Object]bool)}
	// Try preserves getter exceptions as JS exceptions. Interrupts continue to
	// unwind to Goja's outer call, with host accounting restored by jsValue.
	exception := b.vm.Try(func() { err = e.value(v, 0) })
	if exception != nil {
		return "", exception
	}
	if err != nil {
		return "", err
	}
	return string(e.data), nil
}

func (e *stateEncoder) add(s string) error {
	if len(s) > e.b.state.l.MaxInnerArgBytes-len(e.data) {
		return errors.New("state JSON exceeds byte limit")
	}
	e.data = append(e.data, s...)
	return nil
}

// Escape incrementally so even a huge string cannot allocate a huge temporary
// quoted buffer before the byte limit is checked. HTML characters stay literal.
func (e *stateEncoder) quoted(s string) error {
	if !utf8.ValidString(s) {
		return errors.New("state string is not valid UTF-8")
	}
	if err := e.add("\""); err != nil {
		return err
	}
	const hex = "0123456789abcdef"
	for _, r := range s {
		var piece string
		switch r {
		case '"':
			piece = "\\\""
		case '\\':
			piece = "\\\\"
		case '\b':
			piece = "\\b"
		case '\f':
			piece = "\\f"
		case '\n':
			piece = "\\n"
		case '\r':
			piece = "\\r"
		case '\t':
			piece = "\\t"
		default:
			if r < 0x20 {
				piece = "\\u00" + string([]byte{hex[byte(r)>>4], hex[byte(r)&15]})
			} else {
				piece = string(r)
			}
		}
		if err := e.add(piece); err != nil {
			return err
		}
	}
	return e.add("\"")
}

func statePathIdentifier(key string) bool {
	for i, r := range key {
		if i == 0 {
			if r != '_' && r != '$' && !unicode.IsLetter(r) {
				return false
			}
			continue
		}
		if r != '_' && r != '$' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return key != ""
}

func (e *stateEncoder) undefinedError(depth int) error {
	if depth == 0 {
		return errors.New("state value must not be undefined")
	}
	var sb strings.Builder
	sb.WriteString("state value must not be undefined at ")
	for i, seg := range e.path[:depth] {
		if seg.isIndex {
			sb.WriteByte('[')
			sb.WriteString(strconv.FormatInt(seg.index, 10))
			sb.WriteByte(']')
			continue
		}
		if statePathIdentifier(seg.property) {
			if i > 0 {
				sb.WriteByte('.')
			}
			sb.WriteString(seg.property)
			continue
		}
		quoted, _ := json.Marshal(seg.property)
		sb.WriteByte('[')
		sb.Write(quoted)
		sb.WriteByte(']')
	}
	return errors.New(sb.String())
}

func (e *stateEncoder) value(v goja.Value, depth int) error {
	if depth > StateMaxDepth {
		return errors.New("state JSON exceeds maximum depth")
	}
	if v == nil || goja.IsUndefined(v) {
		return e.undefinedError(depth)
	}
	if goja.IsNull(v) {
		return e.add("null")
	}
	if _, ok := v.(*goja.Symbol); ok {
		return errors.New("state symbols are forbidden")
	}
	if obj, ok := v.(*goja.Object); ok {
		if _, callable := goja.AssertFunction(v); callable {
			return errors.New("state functions are forbidden")
		}
		array := obj.ClassName() == "Array" && obj.Prototype() == e.b.arrayProto
		plain := obj.ClassName() == "Object" && (obj.Prototype() == nil || obj.Prototype() == e.b.objectProto)
		if obj == e.b.wsObject || (!array && !plain) || isHostExport(obj) {
			return errors.New("state value must be a native array or plain object; host objects are forbidden")
		}
		if e.active[obj] {
			return errors.New("state JSON contains a circular reference")
		}
		e.active[obj] = true
		defer delete(e.active, obj)
		symbols, err := e.b.ownSymbols(goja.Undefined(), obj)
		if err != nil {
			return err
		}
		if symbols.ToObject(e.b.vm).Get("length").ToInteger() != 0 {
			return errors.New("state symbol keys are forbidden")
		}
		if array {
			n := obj.Get("length").ToInteger()
			if n > int64(e.b.state.l.MaxArrayLen) {
				return errors.New("state array exceeds length limit")
			}
			for _, k := range obj.Keys() {
				i, err := strconv.ParseInt(k, 10, 64)
				if err != nil || i < 0 || i >= n || strconv.FormatInt(i, 10) != k {
					return errors.New("state array has a non-index property")
				}
			}
			if err := e.add("["); err != nil {
				return err
			}
			for i := int64(0); i < n; i++ {
				k := strconv.FormatInt(i, 10)
				own, err := e.b.hasOwn(obj, e.b.vm.ToValue(k))
				if err != nil {
					return err
				}
				if !own.ToBoolean() {
					return errors.New("state array contains a sparse hole")
				}
				if i > 0 {
					if err := e.add(","); err != nil {
						return err
					}
				}
				val := e.b.jsValue(func() goja.Value { return obj.Get(k) })
				e.path[depth] = statePathSegment{index: i, isIndex: true}
				if err := e.value(val, depth+1); err != nil {
					return err
				}
			}
			return e.add("]")
		}
		if err := e.add("{"); err != nil {
			return err
		}
		for i, k := range obj.Keys() {
			if i > 0 {
				if err := e.add(","); err != nil {
					return err
				}
			}
			if err := e.quoted(k); err != nil {
				return err
			}
			if err := e.add(":"); err != nil {
				return err
			}
			val := e.b.jsValue(func() goja.Value { return obj.Get(k) })
			e.path[depth] = statePathSegment{property: k}
			if err := e.value(val, depth+1); err != nil {
				return err
			}
		}
		return e.add("}")
	}
	switch val := v.Export().(type) {
	case bool:
		return e.add(strconv.FormatBool(val))
	case string:
		return e.quoted(val)
	case int64:
		return e.add(strconv.FormatInt(val, 10))
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return errors.New("state number must be finite")
		}
		if val == 0 {
			return e.add("0")
		}
		return e.add(strconv.FormatFloat(val, 'g', -1, 64))
	}
	return errors.New("state value is not JSON-compatible")
}

func decodeStateJSON(vm *goja.Runtime, valueJSON string) (goja.Value, error) {
	var v any
	if err := json.Unmarshal([]byte(valueJSON), &v); err != nil {
		return nil, errors.New("invalid stored state JSON")
	}
	return jsonToGoja(vm, v), nil
}

func jsonToGoja(vm *goja.Runtime, v any) goja.Value { return toNativeJSValue(vm, v) }

// Tool payloads with JSON shapes become native JS containers. Other Go values
// retain their host identity so strict state serialization can refuse them.
func toNativeJSValue(vm *goja.Runtime, v any) goja.Value {
	switch val := v.(type) {
	case map[string]any:
		obj := vm.NewObject()
		for k, child := range val {
			if err := obj.DefineDataProperty(k, toNativeJSValue(vm, child), goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_TRUE); err != nil {
				panic(err)
			}
		}
		return obj
	case []any:
		values := make([]any, len(val))
		for i, child := range val {
			values[i] = toNativeJSValue(vm, child)
		}
		return vm.NewArray(values...)
	default:
		return vm.ToValue(v)
	}
}
