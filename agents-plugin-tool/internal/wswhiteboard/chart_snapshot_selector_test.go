package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

type selectorMap = map[string]any

func selectorJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func selectorSnapshot(t *testing.T, spec selectorMap, inject, refuse bool) {
	t.Helper()
	b := newSrcBoard(t)
	path := "selector.json"
	var src, dataSrc *string
	body := ""
	if inject {
		data := spec["data"].(selectorMap)
		copied := selectorMap{}
		for k, v := range data {
			if k != "values" {
				copied[k] = v
			}
		}
		inline := selectorMap{}
		for k, v := range spec {
			inline[k] = v
		}
		inline["data"] = copied
		body = selectorJSON(t, inline)
		b.write(t, path, selectorJSON(t, data["values"]))
		dataSrc = &path
	} else {
		b.write(t, path, selectorJSON(t, spec))
		src = &path
	}
	got, err := chartSnapshotJSON(b.env, src, dataSrc, body)
	if refuse {
		if err == nil || got != "" {
			t.Fatalf("expected refusal: err=%v output bytes=%d", err, len(got))
		}
		return
	}
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	var actual, expected any
	if err = json.Unmarshal([]byte(got), &actual); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(selectorJSON(t, spec)), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatal("snapshot changed payload or format")
	}
}

func selectorData(v, property any) selectorMap {
	return selectorMap{"values": v, "format": selectorMap{"property": property}}
}
func selectorSpec(d any) selectorMap { return selectorMap{"mark": "point", "data": d} }
func selectorRows(n int) []int       { return make([]int, n) }

func TestChartSnapshotSelectorBoundaries(t *testing.T) {
	for _, n := range []int{10000, 10001} {
		for _, inject := range []bool{false, true} {
			for _, typ := range []string{"", "json"} {
				for _, encoded := range []bool{false, true} {
					t.Run(fmt.Sprintf("%d/inject=%t/type=%s/encoded=%t", n, inject, typ, encoded), func(t *testing.T) {
						var values any = selectorMap{"rows": selectorRows(n), "metadata": selectorRows(12000)}
						if encoded {
							if inject {
								values = selectorMap{"rows": strings.Repeat("😀", n), "metadata": selectorRows(12000)}
							} else {
								values = selectorJSON(t, values)
							}
						}
						d := selectorData(values, "rows")
						if typ != "" {
							d["format"].(selectorMap)["type"] = typ
						}
						selectorSnapshot(t, selectorSpec(d), inject, n > 10000)
					})
				}
			}
		}
	}
	for _, v := range []any{[]any{}, selectorMap{}, "", "é", "😀", "é", "😀\n😀"} {
		for _, inject := range []bool{false, true} {
			selectorSnapshot(t, selectorSpec(selectorData(selectorMap{"rows": v}, "rows")), inject, false)
		}
	}
	for _, n := range []int{9999, 10000} {
		for _, inject := range []bool{false, true} {
			spec := selectorSpec(selectorData(selectorMap{"rows": selectorMap{}}, "rows"))
			spec["datasets"] = selectorMap{"unused": selectorRows(n)}
			selectorSnapshot(t, spec, inject, n == 10000)
		}
	}
	for _, v := range []string{strings.Repeat("x", 10001), strings.Repeat("😀\n", 5000), strings.Repeat("😀\n", 5000) + "😀"} {
		for _, inject := range []bool{false, true} {
			selectorSnapshot(t, selectorSpec(selectorData(selectorMap{"rows": v}, "rows")), inject, len([]rune(v)) > 10000)
		}
	}
}

func TestChartSnapshotSelectorPaths(t *testing.T) {
	for _, tc := range []struct {
		path   string
		values any
	}{
		{"a.b", selectorMap{"a": selectorMap{"b": []int{1, 2}}}},
		{`a\.b`, selectorMap{"a.b": []int{1, 2}}},
		{"a[0]", selectorMap{"a": [][]int{{1, 2}}}},
		{`a["b.c"]`, selectorMap{"a": selectorMap{"b.c": []int{1, 2}}}},
		{"a['b.c']", selectorMap{"a": selectorMap{"b.c": []int{1, 2}}}},
		{`["a.b"]`, selectorMap{"a.b": []int{1, 2}}},
		{"data.O'Brien", selectorMap{"data": selectorMap{"O'Brien": []int{1, 2}}}},
		{`data.a"b`, selectorMap{"data": selectorMap{`a"b`: []int{1, 2}}}},
		{`data."literal"`, selectorMap{"data": selectorMap{`"literal"`: []int{1, 2}}}},
		{`data.a\'b`, selectorMap{"data": selectorMap{"a'b": []int{1, 2}}}},
		{`data.a\\b`, selectorMap{"data": selectorMap{`a\b`: []int{1, 2}}}},
		{`data['a\'b']`, selectorMap{"data": selectorMap{"a'b": []int{1, 2}}}},
		{`data["a\"b"]`, selectorMap{"data": selectorMap{`a"b`: []int{1, 2}}}},
		{`\a'b`, selectorMap{"a'b": []int{1, 2}}},
		{`data[\a'b]`, selectorMap{"data": selectorMap{"a'b": []int{1, 2}}}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			for _, inject := range []bool{false, true} {
				selectorSnapshot(t, selectorSpec(selectorData(tc.values, tc.path)), inject, false)
			}
		})
	}
	for _, property := range []any{"missing", "a..b", "a[", `a["b]`, `a["b`, "a[]", "a]", "a]b", `a\`, "a[datum.x]", `a["b"junk]`, "a['b'junk]", selectorMap{"signal": "path"}} {
		for _, inject := range []bool{false, true} {
			selectorSnapshot(t, selectorSpec(selectorData(selectorMap{"a": selectorMap{"b": []int{1, 2}}}, property)), inject, true)
		}
	}
	for _, v := range []any{nil, 1, true} {
		for _, inject := range []bool{false, true} {
			selectorSnapshot(t, selectorSpec(selectorData(selectorMap{"rows": v}, "rows")), inject, true)
		}
	}
	for _, v := range []any{`{"rows":`, selectorMap{"signal": "source"}} {
		selectorSnapshot(t, selectorSpec(selectorData(v, "rows")), false, true)
	}
	d := selectorData(selectorMap{"rows": []int{}}, "rows")
	d["format"].(selectorMap)["type"] = "csv"
	for _, inject := range []bool{false, true} {
		selectorSnapshot(t, selectorSpec(d), inject, true)
	}
}

func TestChartSnapshotSelectorSharedAndOverrides(t *testing.T) {
	for _, n := range []int{10000, 10001} {
		for _, reverse := range []bool{false, true} {
			for _, named := range []bool{false, true} {
				t.Run(fmt.Sprintf("%d/reverse=%t/named=%t", n, reverse, named), func(t *testing.T) {
					// Numeric spellings and object key order must merge like JavaScript values.
					var first, second any
					if err := json.Unmarshal([]byte(`{"rows":[1.0],"z":2}`), &first); err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal([]byte(`{"z":2.0,"rows":[1]}`), &second); err != nil {
						t.Fatal(err)
					}
					a, b := selectorMap{"values": first}, selectorData(second, "rows")
					spec := selectorMap{}
					if named {
						a = selectorMap{"name": "d"}
						b = selectorMap{"name": "d", "format": selectorMap{"property": "rows", "type": "json"}}
						spec["datasets"] = selectorMap{"d": selectorMap{"rows": selectorRows(n)}}
					} else {
						// One selected row plus unused rows detects accidental double counting.
						spec["datasets"] = selectorMap{"unused": selectorRows(n - 1)}
					}
					layer := []any{selectorSpec(a), selectorSpec(b)}
					if reverse {
						layer[0], layer[1] = layer[1], layer[0]
					}
					spec["layer"] = layer
					selectorSnapshot(t, spec, false, n > 10000)
				})
			}
		}
	}
	for _, n := range []int{10000, 10001} {
		for _, name := range []string{"d", "source_0"} {
			d := selectorData(selectorMap{"rows": []int{1}}, "rows")
			if name == "d" {
				d["name"] = name
			}
			spec := selectorSpec(d)
			spec["datasets"] = selectorMap{name: selectorMap{"rows": selectorRows(n)}}
			selectorSnapshot(t, spec, false, n > 10000)
		}
	}
	spec := selectorMap{"data": nil, "layer": []any{selectorMap{"mark": "point"}, selectorSpec(selectorData(selectorMap{"rows": []int{1}}, "rows"))}, "datasets": selectorMap{"source_1": selectorMap{"rows": selectorRows(10001)}}}
	selectorSnapshot(t, spec, false, true)
	for _, reverse := range []bool{false, true} {
		a := selectorSpec(selectorMap{"name": "d", "format": selectorMap{"property": "a", "feature": "a"}})
		b := selectorSpec(selectorMap{"name": "d", "format": selectorMap{"property": "b", "feature": "b"}})
		layer := []any{a, b}
		if reverse {
			layer[0], layer[1] = layer[1], layer[0]
		}
		selectorSnapshot(t, selectorMap{"layer": layer, "datasets": selectorMap{"d": selectorMap{"a": []int{1}, "b": []int{2}}}}, false, true)
	}
}

func TestChartSnapshotSelectorCompositions(t *testing.T) {
	for _, n := range []int{10000, 10001} {
		d := selectorData(selectorMap{"rows": selectorRows(n)}, "rows")
		leaf := selectorSpec(d)
		cases := []selectorMap{}
		for _, key := range []string{"layer", "hconcat", "vconcat", "concat"} {
			cases = append(cases, selectorMap{key: []any{selectorMap{"layer": []any{leaf}}}})
		}
		cases = append(cases,
			selectorMap{"facet": selectorMap{"field": "x"}, "data": d, "spec": selectorMap{"mark": "point"}},
			selectorMap{"repeat": []string{"x"}, "spec": leaf},
			selectorMap{"repeat": selectorMap{"layer": []string{"x"}}, "spec": leaf},
			selectorMap{"mark": "point", "data": selectorMap{"values": []int{}}, "transform": []any{selectorMap{"lookup": "x", "from": selectorMap{"data": d, "key": "x"}}}},
			selectorMap{"mark": "point", "data": selectorMap{"values": []int{}}, "datasets": selectorMap{"d": d["values"]}, "transform": []any{selectorMap{"lookup": "x", "from": selectorMap{"data": selectorMap{"name": "d", "format": d["format"]}, "key": "x"}}}},
		)
		for i, spec := range cases {
			t.Run(fmt.Sprintf("%d/%d", n, i), func(t *testing.T) { selectorSnapshot(t, spec, false, n > 10000) })
		}
	}
}

func TestChartSnapshotSelectorRepeatOrdering(t *testing.T) {
	generator := selectorSpec(selectorMap{"sequence": selectorMap{"start": 0, "stop": 1}})
	for i, tc := range []struct {
		view  selectorMap
		roots int
	}{
		{selectorMap{"repeat": []string{"a", "b"}, "spec": generator}, 1},
		{selectorMap{"repeat": selectorMap{"row": []string{"a", "b"}, "column": []string{"c", "d"}}, "spec": generator}, 1},
		{selectorMap{"repeat": selectorMap{"layer": []string{"a", "b"}}, "spec": generator}, 2},
		{selectorMap{"repeat": selectorMap{"row": []string{"a", "b"}}, "spec": selectorMap{"repeat": selectorMap{"layer": []string{"c", "d"}}, "spec": generator}}, 4},
	} {
		for _, n := range []int{10000 - tc.roots, 10001 - tc.roots} {
			t.Run(fmt.Sprintf("%d/%d", i, n), func(t *testing.T) {
				spec := selectorMap{"hconcat": []any{tc.view, selectorSpec(selectorData(selectorMap{"rows": []int{1, 2}}, "rows"))}, "datasets": selectorMap{fmt.Sprintf("source_%d", tc.roots): selectorMap{"rows": selectorRows(n)}}}
				// Generated rows stay advisory: they cannot make an otherwise bounded snapshot fail.
				selectorSnapshot(t, spec, false, false)
				spec["datasets"] = selectorMap{fmt.Sprintf("source_%d", tc.roots-1): []int{}}
				spec["hconcat"] = []any{tc.view, selectorSpec(selectorData(selectorMap{"rows": selectorRows(10001)}, "rows"))}
				selectorSnapshot(t, spec, false, true)
			})
		}
	}
	for _, datasets := range []any{nil, selectorMap{"repeated": []int{}}} {
		spec := selectorMap{"repeat": selectorMap{"layer": []string{"a", "b"}}, "spec": selectorSpec(selectorMap{"name": "repeated", "sequence": selectorMap{"stop": 1}})}
		if datasets != nil {
			spec["datasets"] = datasets
		}
		selectorSnapshot(t, spec, false, true)
	}
	for _, repeat := range []any{nil, false, "x", 1, []any{}, selectorMap{}, []int{1}, selectorMap{"layer": []any{}}, selectorMap{"row": "a"}, selectorMap{"column": []any{nil}}, selectorMap{"layer": selectorMap{"signal": "fields"}}, selectorMap{"unknown": []string{"a"}}, selectorMap{"row": []string{"a"}, "extra": []string{"b"}}, make([]string, 10001)} {
		selectorSnapshot(t, selectorMap{"repeat": repeat, "spec": generator}, false, true)
	}
	fields := make([]string, 101)
	for i := range fields {
		fields[i] = "a"
	}
	selectorSnapshot(t, selectorMap{"repeat": selectorMap{"row": fields, "column": fields}, "spec": generator}, false, true)
	selectorSnapshot(t, selectorMap{"repeat": selectorMap{"row": fields}, "spec": selectorMap{"repeat": selectorMap{"layer": fields}, "spec": generator}}, false, true)
	selectorSnapshot(t, selectorMap{"repeat": []string{"a"}}, false, true)
}

func TestChartSnapshotSelectorFormatValidation(t *testing.T) {
	rows := selectorMap{"rows": []int{1, 2}}
	locations := func(data selectorMap) []selectorMap {
		return []selectorMap{
			selectorSpec(data), {"hconcat": []any{selectorSpec(data)}},
			{"datasets": selectorMap{"d": rows}, "layer": []any{selectorSpec(selectorMap{"name": "d", "format": selectorMap{"property": "rows", "type": "json"}}), selectorSpec(selectorMap{"name": "d", "format": data["format"]})}},
			{"mark": "point", "data": selectorMap{"values": []int{}}, "transform": []any{selectorMap{"lookup": "x", "from": selectorMap{"data": data, "key": "x"}}}},
		}
	}
	for _, format := range []any{[]any{}, "json", 1, true, selectorMap{"signal": "inputFormat"}, selectorMap{"signal": nil}, selectorMap{"signal": "inputFormat", "type": "json", "property": "rows"}, selectorMap{"type": selectorMap{"signal": "inputFormat"}}, selectorMap{"property": selectorMap{"signal": "path"}}, selectorMap{"type": 1}, selectorMap{"property": false}} {
		for _, spec := range locations(selectorMap{"values": rows, "format": format}) {
			selectorSnapshot(t, spec, false, true)
		}
		selectorSnapshot(t, selectorSpec(selectorMap{"values": rows, "format": format}), true, true)
	}
	for _, spec := range locations(selectorData(rows, "rows")) {
		selectorSnapshot(t, spec, false, false)
	}
	for _, format := range []any{nil, selectorMap{}} {
		selectorSnapshot(t, selectorSpec(selectorMap{"values": []int{1, 2}, "format": format}), false, false)
	}
	for _, name := range []any{1, true, selectorMap{}, []any{}, nil} {
		data := selectorMap{"name": name, "values": []int{1}}
		for _, spec := range []selectorMap{selectorSpec(data), {"vconcat": []any{selectorSpec(data)}}, {"mark": "point", "data": selectorMap{"values": []int{}}, "transform": []any{selectorMap{"lookup": "x", "from": selectorMap{"data": data, "key": "x"}}}}} {
			selectorSnapshot(t, spec, false, true)
		}
	}
	for _, datasets := range []any{[]any{rows}, nil, 1, true, "d"} {
		spec := selectorSpec(selectorMap{"name": "0", "values": rows, "format": selectorMap{"property": "rows"}})
		spec["datasets"] = datasets
		selectorSnapshot(t, spec, false, true)
	}
	selectorSnapshot(t, selectorMap{"mark": "point", "data": selectorMap{"name": "0", "format": selectorMap{"property": "rows"}}, "datasets": selectorMap{"0": rows}}, false, false)
}

func TestChartSnapshotSelectorGeneratedRowsAdvisory(t *testing.T) {
	for _, stop := range []int{5000, 5001, 1000000} {
		selectorSnapshot(t, selectorMap{"repeat": selectorMap{"layer": []string{"a", "b"}}, "spec": selectorSpec(selectorMap{"sequence": selectorMap{"start": 0, "stop": stop}})}, false, false)
	}
	for _, n := range []int{10000, 10001} {
		spec := selectorMap{"hconcat": []any{
			selectorMap{"repeat": selectorMap{"layer": []string{"a", "b"}}, "spec": selectorSpec(selectorMap{"sequence": selectorMap{"stop": 1}})},
			selectorSpec(selectorData(selectorMap{"rows": []int{1}}, "rows")),
		}, "datasets": selectorMap{"source_2": selectorMap{"rows": selectorRows(n)}}}
		selectorSnapshot(t, spec, false, n > 10000)
	}
}
