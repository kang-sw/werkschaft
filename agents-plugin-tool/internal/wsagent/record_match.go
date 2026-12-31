package wsagent

import (
	"bytes"
	"encoding"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
)

// This is type metadata, not a second record/baseline cache. New fields are
// included automatically; unsupported tags, embedding and ambiguous names
// disable the proof. Custom encoders and dynamic values use the normal path.
type recordMatchField struct {
	index     int
	key       []byte
	omitEmpty bool
	supported bool
}

var recordMatchFields = recordJSONFields(reflect.TypeOf(recordPlain{}))

func recordJSONFields(t reflect.Type) []recordMatchField {
	fields := make([]recordMatchField, 0, t.NumField())
	names := make(map[string]bool)
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous {
			return nil
		}
		if !f.IsExported() || f.Tag.Get("json") == "-" {
			continue
		}
		name, options, haveOptions := strings.Cut(f.Tag.Get("json"), ",")
		if haveOptions && options != "omitempty" {
			return nil
		}
		if name == "" {
			name = f.Name
		}
		// This subset has unambiguous encoding/json tag semantics. Any other
		// spelling falls back rather than duplicating its tag-name validator.
		for _, c := range name {
			if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
				return nil
			}
		}
		if names[name] {
			return nil
		}
		names[name] = true
		key, err := json.Marshal(name)
		if err != nil {
			return nil
		}
		fields = append(fields, recordMatchField{
			index: i, key: append(key, ':'), omitEmpty: options == "omitempty",
			supported: recordJSONType(f.Type, make(map[reflect.Type]bool)),
		})
	}
	return fields
}

// Only encoding/json's built-in, deterministic encoders are eligible. Even
// pointer-only methods are rejected conservatively. Interfaces could hide a
// custom encoder; recursive types could contain cycles. Neither is proven here.
func recordJSONType(t reflect.Type, visiting map[reflect.Type]bool) bool {
	for _, method := range []reflect.Type{
		reflect.TypeOf((*json.Marshaler)(nil)).Elem(),
		reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem(),
	} {
		if t.Implements(method) || reflect.PointerTo(t).Implements(method) {
			return false
		}
	}
	if visiting[t] {
		return false
	}
	visiting[t] = true
	defer delete(visiting, t)
	switch t.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	case reflect.Pointer, reflect.Array, reflect.Slice:
		return recordJSONType(t.Elem(), visiting)
	case reflect.Map:
		return t.Key().Kind() == reflect.String &&
			recordJSONType(t.Key(), visiting) && recordJSONType(t.Elem(), visiting)
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.Anonymous {
				return false
			}
			if f.IsExported() && f.Tag.Get("json") != "-" && !recordJSONType(f.Type, visiting) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// recordMatchesPlainJSON proves exact equality with the canonical plain codec
// output, without building a whole JSON record or parsing the baseline. Each
// field consumes only its expected bytes; alternate order/escaping, whitespace,
// unknown members and journal overlays deliberately fall back to marshal/diff.
func recordMatchesPlainJSON(rec Record, raw []byte) bool {
	if len(raw) == 0 || len(recordMatchFields) == 0 || len(rec.unknown) != 0 || rec.UnansweredInputs != nil {
		return false
	}
	plain := recordPlainFields(rec)
	value := reflect.ValueOf(plain)
	if raw[0] != '{' {
		return false
	}
	raw = raw[1:]
	first := true
	for _, f := range recordMatchFields {
		v := value.Field(f.index)
		if f.omitEmpty && recordJSONEmpty(v) {
			continue
		}
		if !f.supported {
			return false
		}
		if !first {
			if len(raw) == 0 || raw[0] != ',' {
				return false
			}
			raw = raw[1:]
		}
		first = false
		if !bytes.HasPrefix(raw, f.key) {
			return false
		}
		raw = raw[len(f.key):]
		var ok bool
		raw, ok = recordJSONValue(raw, v)
		if !ok {
			return false
		}
	}
	return len(raw) == 1 && raw[0] == '}'
}

// Match encoding/json's omitempty definition, including non-nil empty slices
// and maps. A zero struct or array of positive length is never empty.
func recordJSONEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Interface, reflect.Pointer:
		return v.IsZero()
	default:
		return false
	}
}

func recordJSONValue(raw []byte, v reflect.Value) ([]byte, bool) {
	// Named types and all nontrivial values stay with encoding/json. Only
	// built-in scalars use allocation-free comparisons.
	if v.Type().PkgPath() == "" {
		switch v.Kind() {
		case reflect.String:
			s := v.String()
			simple := true
			for i := 0; i < len(s); i++ {
				c := s[i]
				if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
					simple = false
					break
				}
			}
			if simple {
				// Check both quotes at exact offsets. Never search for a
				// delimiter in a string that could inject a JSON member.
				n := len(s) + 2
				if len(raw) >= n && raw[0] == '"' && raw[n-1] == '"' && bytes.Equal(raw[1:n-1], []byte(s)) {
					return raw[n:], true
				}
				return nil, false
			}
		case reflect.Bool:
			token := "false"
			if v.Bool() {
				token = "true"
			}
			if bytes.HasPrefix(raw, []byte(token)) {
				return raw[len(token):], true
			}
			return nil, false
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			var scratch [20]byte
			token := strconv.AppendInt(scratch[:0], v.Int(), 10)
			if bytes.HasPrefix(raw, token) {
				return raw[len(token):], true
			}
			return nil, false
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			var scratch [20]byte
			token := strconv.AppendUint(scratch[:0], v.Uint(), 10)
			if bytes.HasPrefix(raw, token) {
				return raw[len(token):], true
			}
			return nil, false
		}
	}
	token, err := json.Marshal(v.Interface())
	if err != nil || !bytes.HasPrefix(raw, token) {
		return nil, false
	}
	return raw[len(token):], true
}
