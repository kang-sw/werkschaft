package wswhiteboard

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChartSnapshotJSON(t *testing.T) {
	for _, tc := range []struct {
		name, file, body string
		inject           bool
		problem, want    string
	}{
		{"order and precision", ` { "z":9007199254740993,"a":1.2300e+42 } `, "", false, "", `{"z":9007199254740993,"a":1.2300e+42}`},
		{"inject precision", `[9007199254740993,1.2300e+42]`, `{"width":9007199254740993}`, true, "", `{"data":{"values":[9007199254740993,1.2300e+42]},"width":9007199254740993}`},
		{"named format", `{}`, `{"data":{"name":"kept","format":{"type":"json"}},"datasets":{"other":[]}}`, true, "", `{"data":{"format":{"type":"json"},"name":"kept","values":{}},"datasets":{"other":[]}}`},
		{"subview override", `[]`, `{"layer":[{"data":{"values":[1]}}]}`, true, "", ""},
		{"escape", `{"description":"</v:chart>\n</ws:view><>&" }`, "", false, "", `{"description":"\u003c/v:chart\u003e\n\u003c/ws:view\u003e\u003c\u003e\u0026"}`},
		{"inject escape", `[{"x":"</ws:view>&"}]`, `{}`, true, "", ""},
		{"advisory", `{"data":{"sequence":{"stop":1000000}},"transform":[{"calculate":"sequence(1000000)","bin":{"maxbins":1000000},"density":"x","steps":1000000}],"encoding":{"x":{"axis":{"tickCount":1000000}}},"href":"javascript:bad","bind":{},"__proto__":{}}`, "", false, "", ""},
		{"null spec", "null", "", false, "object", ""},
		{"array spec", "[]", "", false, "object", ""},
		{"broken", "{", "", false, "JSON", ""},
		{"trailing", "{} {}", "", false, "exactly one", ""},
		{"trailing junk", "{} junk", "", false, "exactly one", ""},
		{"null payload", "null", "{}", true, "array or object", ""},
		{"scalar payload", "1", "{}", true, "array or object", ""},
		{"string payload", `"rows"`, "{}", true, "array or object", ""},
		{"payload trailing", "[] false", "{}", true, "exactly one", ""},
		{"url", `{"layer":[{"data":{"url":null}}]}`, "", false, "data.url", ""},
		{"dataset url", `{"datasets":{"x":{"url":"file.json"}}}`, "", false, "datasets", ""},
		{"image string", `{"mark":"image"}`, "", false, "image", ""},
		{"image object", `{"layer":[{"mark":{"type":"image"}}]}`, "", false, "image", ""},
		{"image array", `{"mark":[{"type":"image"}]}`, "", false, "image", ""},
		{"raw cap", strings.Repeat(" ", chartMaxBytes+1), "", false, "256 KiB", ""},
		{"escaped cap", `{"x":"` + strings.Repeat("<", chartMaxBytes/6) + `"}`, "", false, "256 KiB", ""},
		{"injected cap", `["` + strings.Repeat("x", chartMaxBytes-4) + `"]`, "{}", true, "256 KiB", ""},
		{"row cap", `{"data":{"values":[` + strings.Repeat("0,", chartMaxRows) + `0]}}`, "", false, "inline rows", ""},
		{"row boundary", `{"data":{"values":[` + strings.Repeat("0,", chartMaxRows-1) + `0]}}`, "", false, "", ""},
		{"string rows", `{"data":{"values":"` + strings.Repeat(`x\n`, chartMaxRows) + `x"}}`, "", false, "inline rows", ""},
		{"aggregate nested rows", `{"datasets":{"x":[` + strings.Repeat("0,", chartMaxRows-1) + `0]},"layer":[{"data":{"values":[0]}}]}`, "", false, "inline rows", ""},
		{"array data malformed", `{"data":[{"values":[` + strings.Repeat("0,", chartMaxRows) + `0]}]}`, "", false, "data must be an object", ""},
		{"array datasets malformed", `{"datasets":[{"x":[` + strings.Repeat("0,", chartMaxRows) + `0]}]}`, "", false, "datasets must be an object", ""},
		{"byte boundary", `{"x":"` + strings.Repeat("x", chartMaxBytes-8) + `"}`, "", false, "", ""},
		{"named generated dataset allowed", `[]`, `{"data":{"name":"kept"},"datasets":{"source_0":[]}}`, true, "", ""},
		{"generated lookalike allowed", `[]`, `{"data":{"name":"source_x"},"datasets":{"source_0":[]}}`, true, "", ""},
		{"injected row cap", `[` + strings.Repeat("0,", chartMaxRows) + `0]`, "{}", true, "inline rows", ""},
		{"injected aggregate cap", `[0]`, `{"datasets":{"x":[` + strings.Repeat("0,", chartMaxRows-1) + `0]}}`, true, "inline rows", ""},
		{"graticule advisory", `{"data":{"graticule":{}}}`, "", false, "", ""},
		{"ambiguous generators", `{"data":{"sequence":{"stop":10},"graticule":{}}}`, "", false, "ambiguous", ""},
		{"ambiguous values generator", `{"data":{"values":[],"sphere":true}}`, "", false, "ambiguous", ""},
		{"nested dataset url control", `{"layer":[{"datasets":{"x":{"url":"file.json"}}}]}`, "", false, "", ""},
		{"nested dataset spec control", `{"layer":[{"datasets":{"x":{"data":{"url":"file.json"}}}}]}`, "", false, "data.url", ""},
		{"nested datasets not charged", `{"layer":[{"datasets":{"x":[` + strings.Repeat("0,", chartMaxRows) + `0]}}]}`, "", false, "", ""},
		{"payload field immunity", `{"data":{"values":[{"url":"x","image":true,"mark":"image","data":{"url":"x","values":[]},"datasets":{"x":{"url":"x"}}}]},"datasets":{"unused":[{"mark":{"type":"image"},"data":{"url":"x"}}]}}`, "", false, "", ""},
		{"object payload immunity", `{"data":{"values":{"mark":"image","data":{"url":"x"}}},"datasets":{"unused":{"data":{"url":"x"},"mark":"image"}}}`, "", false, "", ""},
		{"array data payload boundary", `{"data":[{"values":[{"data":{"url":"x"},"mark":"image"}]}]}`, "", false, "data must be an object", ""},
		{"object row boundary", `{"data":{"values":{"a":1}},"datasets":{"unused":[` + strings.Repeat("0,", chartMaxRows-2) + `0]}}`, "", false, "", ""},
		{"object row cap", `{"data":{"values":{"a":1}},"datasets":{"unused":[` + strings.Repeat("0,", chartMaxRows-1) + `0]}}`, "", false, "inline rows", ""},
		{"injected object boundary", `{"a":1}`, `{"datasets":{"unused":[` + strings.Repeat("0,", chartMaxRows-2) + `0]}}`, true, "", ""},
		{"injected object cap", `{"a":1}`, `{"datasets":{"unused":[` + strings.Repeat("0,", chartMaxRows-1) + `0]}}`, true, "inline rows", ""},
		{"unused object cap", `{"data":{"values":[` + strings.Repeat("0,", chartMaxRows-1) + `0]},"datasets":{"unused":{"a":1}}}`, "", false, "inline rows", ""},
		{"subview object cap", `{"layer":[{"data":{"values":{"a":1}}}],"datasets":{"unused":[` + strings.Repeat("0,", chartMaxRows-1) + `0]}}`, "", false, "inline rows", ""},
		{"payload descendants not charged", `{"data":{"values":{"data":{"values":[` + strings.Repeat("0,", chartMaxRows) + `0]},"datasets":{"x":[1]}}}}`, "", false, "", ""},
		{"injected payload immunity", `{"url":"x","mark":"image","data":{"url":"x","values":[` + strings.Repeat("0,", chartMaxRows) + `0]}}`, `{}`, true, "", ""},
		{"raw string boundary", `{"data":{"values":"` + strings.Repeat(`x\n`, chartMaxRows-1) + `x"}}`, "", false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newSrcBoard(t)
			b.write(t, "chart.json", tc.file)
			path := "chart.json"
			var src, dataSrc *string
			if tc.inject {
				dataSrc = &path
			} else {
				src = &path
			}
			got, err := chartSnapshotJSON(b.env, src, dataSrc, tc.body)
			if tc.problem != "" {
				if err == nil || !strings.Contains(err.Error(), tc.problem) || got != "" {
					t.Fatalf("got %q, %v; want %s", got, err, tc.problem)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !json.Valid([]byte(got)) || strings.ContainsAny(got, "<>&") {
				t.Fatalf("unsafe JSON: %s", got)
			}
			if tc.want != "" && got != tc.want {
				t.Fatalf("got %s; want %s", got, tc.want)
			}
		})
	}
}

func TestChartSnapshotJSONConflictsBeforeRead(t *testing.T) {
	path, empty := "missing.json", ""
	for _, tc := range []struct {
		name, body   string
		src, dataSrc *string
	}{
		{"absent", "", nil, nil},
		{"empty src", "", &empty, nil},
		{"empty data-src", "{}", nil, &empty},
		{"both", "", &path, &path},
		{"inline body", "{}", &path, nil},
		{"invalid inline", "{", nil, &path},
		{"nonobject inline", "[]", nil, &path},
		{"null data", `{"data":null}`, nil, &path},
		{"array data", `{"data":[]}`, nil, &path},
		{"values", `{"data":{"values":null}}`, nil, &path},
		{"url", `{"data":{"url":null}}`, nil, &path},
		{"sequence", `{"data":{"sequence":null}}`, nil, &path},
		{"graticule", `{"data":{"graticule":null}}`, nil, &path},
		{"sphere", `{"data":{"sphere":null}}`, nil, &path},
		{"named collision nested", `{"data":{"name":"mine"},"layer":[{"datasets":{"mine":[]}}]}`, nil, &path},
		{"generated named", `{"data":{"name":"source_12"}}`, nil, &path},
		{"generated unnamed", `{"datasets":{"source_0":[]}}`, nil, &path},
		{"generated empty", `{"data":{"name":""},"layer":[{"datasets":{"source_99":[]}}]}`, nil, &path},
		{"generated array dataset", `{"datasets":[{"source_2":[]}]}`, nil, &path},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := Env{ResolveChartSource: func(string) (string, string, func(), error) {
				t.Fatal("read attempted before conflict validation")
				return "", "", nil, nil
			}}
			got, err := chartSnapshotJSON(env, tc.src, tc.dataSrc, tc.body)
			if err == nil || got != "" {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}
