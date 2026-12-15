package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

type chartSnapshotSource struct {
	name                 string
	values               any
	property, formatType string
	hasProperty, hasType bool
	generated            bool
	valuesPresent        bool
}

type chartSnapshotSourceKey struct{ group, value, name string }

// chartSnapshotValueKey writes a single canonical stream, rather than building
// nested serialized strings. Sorted object keys and float64 numbers match JSON
// values as seen by JavaScript (including negative zero and rounded integers).
func chartSnapshotValueKey(value any) string {
	var b strings.Builder
	var write func(any)
	token := func(s string) { b.WriteString(strconv.Itoa(len(s))); b.WriteByte(':'); b.WriteString(s) }
	number := func(f float64) {
		if f == 0 {
			f = 0
		}
		b.WriteByte('n')
		b.WriteString(strconv.FormatUint(math.Float64bits(f), 16))
		b.WriteByte(';')
	}
	write = func(v any) {
		switch x := v.(type) {
		case nil:
			b.WriteByte('z')
		case bool:
			if x {
				b.WriteByte('t')
			} else {
				b.WriteByte('f')
			}
		case string:
			b.WriteByte('s')
			token(x)
		case json.Number:
			f, _ := x.Float64()
			number(f)
		case float64:
			number(x)
		case float32:
			number(float64(x))
		case int:
			number(float64(x))
		case int64:
			number(float64(x))
		case int32:
			number(float64(x))
		case uint:
			number(float64(x))
		case uint64:
			number(float64(x))
		case []any:
			b.WriteByte('[')
			for _, item := range x {
				write(item)
			}
			b.WriteByte(']')
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			b.WriteByte('{')
			for _, k := range keys {
				token(k)
				write(x[k])
			}
			b.WriteByte('}')
		}
	}
	write(value)
	return b.String()
}

func chartSnapshotSourceCount(spec map[string]any) (int, error) {
	root, err := prepareChartSnapshot(spec)
	if err != nil {
		return 0, err
	}
	datasets, _ := spec["datasets"].(map[string]any)
	var sources []*chartSnapshotSource
	used := map[*chartSnapshotSource]bool{}
	named := map[chartSnapshotSourceKey]*chartSnapshotSource{}
	inline := map[chartSnapshotSourceKey]*chartSnapshotSource{}
	resolved := map[*chartSnapshotInput]*chartSnapshotSource{}
	keys := map[*chartSnapshotInput]string{}
	sphere := []any{map[string]any{"type": "Sphere"}}
	sphereKey := chartSnapshotValueKey(sphere)
	add := func(input *chartSnapshotInput, lookup bool) *chartSnapshotSource {
		if input == nil {
			return nil
		}
		data := input.data
		name, _ := data["name"].(string)
		if cached := resolved[input]; cached != nil && (!lookup || name == "" || cached.name == "" || name == cached.name) {
			return cached
		}
		generator := chartSnapshotGenerator(data)
		var format map[string]any
		if !generator {
			format, _ = data["format"].(map[string]any)
		}
		feature, _ := format["feature"].(string)
		mesh, _ := format["mesh"].(string)
		group := chartSnapshotValueKey([]any{feature, mesh})
		nameKey := chartSnapshotSourceKey{group: group, name: name}
		values, hasValues := data["values"]
		var key chartSnapshotSourceKey
		var source *chartSnapshotSource
		if hasValues {
			valueKey, exists := keys[input]
			if !exists {
				valueKey = chartSnapshotValueKey(values)
				keys[input] = valueKey
			}
			key = chartSnapshotSourceKey{group: group, value: valueKey}
			source = inline[key]
			if source != nil && name != "" && source.name != "" && source.name != name {
				key.name = name
				source = inline[key]
				key.name = ""
			}
		} else if name != "" && !generator {
			source = named[nameKey]
		}
		property, hasProperty := format["property"]
		formatType, hasType := format["type"]
		if source != nil {
			resolved[input] = source
			if hasValues {
				source.generated = false
			}
			if lookup {
				return source
			}
			if !source.hasProperty {
				source.property, _ = property.(string)
				source.hasProperty = hasProperty
			}
			if !source.hasType {
				source.formatType, _ = formatType.(string)
				source.hasType = hasType
			}
			if source.name != "" || name == "" {
				return source
			}
			source.name = name
		} else {
			_, isSphere := data["sphere"]
			if isSphere {
				values = sphere
			}
			source = &chartSnapshotSource{name: name, values: values, hasProperty: hasProperty, hasType: hasType, generated: generator, valuesPresent: hasValues || isSphere}
			source.property, _ = property.(string)
			source.formatType, _ = formatType.(string)
			if !generator && (hasValues || name != "") {
				resolved[input] = source
			}
			sources = append(sources, source)
			if isSphere {
				key = chartSnapshotSourceKey{group: group, value: sphereKey}
			}
			if hasValues || isSphere {
				if inline[key] == nil {
					inline[key] = source
				} else {
					key.name = name
					if inline[key] == nil {
						inline[key] = source
					}
				}
			}
		}
		if name != "" && named[nameKey] == nil {
			named[nameKey] = source
		}
		return source
	}
	var visit func(*chartSnapshotView, *chartSnapshotSource)
	visit = func(view *chartSnapshotView, inherited *chartSnapshotSource) {
		source := add(view.data, false)
		if source == nil {
			source = inherited
		}
		for _, data := range view.lookups {
			if lookup := add(data, true); lookup != nil {
				used[lookup] = true
			}
		}
		for i := 0; i < view.repeat; i++ {
			for _, child := range view.children {
				visit(child, source)
			}
		}
		if source != nil && (view.facet || len(view.children) == 0) {
			used[source] = true
		}
	}
	visit(root, nil)
	claimed := map[string]bool{}
	rows, index := 0, 0
	for _, source := range sources {
		if !used[source] && !source.valuesPresent && source.property == "" {
			continue
		}
		name := source.name
		if name == "" && used[source] {
			name = "source_" + strconv.Itoa(index)
			index++
		}
		values := source.values
		overridden := false
		if override, exists := datasets[name]; name != "" && exists {
			if claimed[name] {
				return 0, fmt.Errorf("ambiguous dataset override for chart source")
			}
			claimed[name] = true
			values, overridden = override, true
		}
		// Generators reserve names and accept overrides, but their synthetic
		// output is advisory and does not consume the explicit input budget.
		if source.generated && !overridden {
			continue
		}
		count, err := chartSnapshotSourceRows(values, source.property, source.formatType)
		if err != nil {
			return 0, err
		}
		rows += count
	}
	for name, values := range datasets {
		if !claimed[name] {
			rows += chartSnapshotRows(values)
		}
	}
	return rows, nil
}
