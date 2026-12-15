package wswhiteboard

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// chartSnapshotSourceRows mirrors the static JSON reader's per-source cost.
func chartSnapshotSourceRows(values any, property, formatType string) (int, error) {
	if property == "" {
		return chartSnapshotRows(values), nil
	}
	if formatType != "" && formatType != "json" {
		return 0, fmt.Errorf("format.property requires a static JSON source and path")
	}
	if obj, ok := values.(map[string]any); ok && chartSnapshotTruthy(obj["signal"]) {
		return 0, fmt.Errorf("format.property requires a static JSON source and path")
	}
	if raw, ok := values.(string); ok {
		var err error
		values, err = chartSnapshotDecode(raw)
		if err != nil {
			return 0, fmt.Errorf("invalid JSON for format.property")
		}
	}
	selected, ok := chartSnapshotSelect(values, property)
	if ok {
		switch value := selected.(type) {
		case string:
			return utf8.RuneCountInString(value), nil
		case chartSnapshotStringUnits:
			return len(utf16.Decode(value)), nil
		case []any, map[string]any:
			return chartSnapshotRows(value), nil
		}
	}
	return 0, fmt.Errorf("invalid or unsupported format.property selection")
}

// JSON truthiness for the signal guard (empty objects and arrays are truthy).
func chartSnapshotTruthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	default:
		// Decoded JSON numbers retain their spelling via UseNumber.
		if number, ok := value.(interface{ Float64() (float64, error) }); ok {
			n, _ := number.Float64()
			return n != 0
		}
		if n, ok := value.(float64); ok {
			return n != 0
		}
		return true
	}
}

// Keep indexed strings as UTF-16 units: a JS string index can select half of
// an astral character, and subsequent indexing must retain that single unit.
type chartSnapshotStringUnits []uint16

func chartSnapshotOwn(value any, key string) (any, bool) {
	if obj, ok := value.(map[string]any); ok {
		v, exists := obj[key]
		return v, exists
	}
	if text, ok := value.(string); ok {
		value = chartSnapshotStringUnits(utf16.Encode([]rune(text)))
	}
	var length int
	switch v := value.(type) {
	case []any:
		length = len(v)
	case chartSnapshotStringUnits:
		length = len(v)
	default:
		return nil, false
	}
	if key == "length" {
		return length, true
	}
	index, err := strconv.Atoi(key)
	if err != nil || index < 0 || index >= length || strconv.Itoa(index) != key {
		return nil, false
	}
	switch v := value.(type) {
	case []any:
		return v[index], true
	case chartSnapshotStringUnits:
		return v[index : index+1], true
	}
	return nil, false
}

// Consume one own property at a time, preserving splitAccessPath's quote
// quirks: ordinary characters leave quoting enabled until a separator or escape.
func chartSnapshotSelect(value any, path string) (any, bool) {
	for i := 0; i < len(path); {
		bracket := path[i] == '['
		if bracket {
			i++
		} else if i > 0 {
			if path[i] != '.' {
				return nil, false
			}
			i++
		}
		canQuote := bracket || i == 0
		var quote byte
		var key strings.Builder
		for i < len(path) {
			c := path[i]
			i++
			if c == '\\' {
				if i == len(path) {
					return nil, false
				}
				_, size := utf8.DecodeRuneInString(path[i:])
				key.WriteString(path[i : i+size])
				i += size
				canQuote = false
			} else if quote != 0 {
				if c == quote {
					break
				}
				key.WriteByte(c)
			} else if canQuote && (c == '"' || c == '\'') {
				if !bracket {
					return nil, false
				}
				quote = c
				key.Reset()
			} else if (bracket && c == ']') || (!bracket && (c == '.' || c == '[')) {
				i--
				break
			} else {
				if c == '[' || c == ']' {
					return nil, false
				}
				key.WriteByte(c)
			}
		}
		if quote == 0 && key.Len() == 0 {
			return nil, false
		}
		if bracket {
			if i >= len(path) || path[i] != ']' {
				return nil, false
			}
			i++
		}
		var ok bool
		value, ok = chartSnapshotOwn(value, key.String())
		if !ok {
			return nil, false
		}
	}
	return value, true
}
