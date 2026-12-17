package wswhiteboard

import (
	"strings"
	"testing"
)

func TestExpandChartSources(t *testing.T) {
	b := newSrcBoard(t)
	b.write(t, "spec.json", `{"mark":"bar"}`)
	b.write(t, "rows.json", `[{"x":1}]`)
	for _, tc := range []struct{ in, want string }{
		{`<ws:view><v:chart src="spec.json" title='a"&amp;b' height="200"/></ws:view>`, "<ws:view><v:chart title=\"a&#34;&amp;b\" height=\"200\">\n{\"mark\":\"bar\"}\n</v:chart></ws:view>"},
		{`<ws:view><v:chart data-src="rows.json">{"mark":"bar"}</v:chart></ws:view>`, "<ws:view><v:chart>\n{\"data\":{\"values\":[{\"x\":1}]},\"mark\":\"bar\"}\n</v:chart></ws:view>"},
	} {
		got, err := expandChartSources(b.env, tc.in, nil, nil)
		if err != nil || got != tc.want {
			t.Fatalf("got %q, %v; want %q", got, err, tc.want)
		}
	}
	for _, attrs := range []string{`src="spec.json" SRC="spec.json"`, `src="spec.json" data-src="rows.json"`, `data-src="rows.json" data-src="rows.json"`} {
		if _, err := expandChartSources(b.env, "<ws:view><v:chart "+attrs+"/></ws:view>", nil, nil); err == nil {
			t.Fatalf("accepted %s", attrs)
		}
	}
}

func TestExpandChartSourcesLiteralNoReads(t *testing.T) {
	b := newSrcBoard(t)
	const chart = `<v:chart src="missing.json"/>`
	for _, source := range []string{
		chart, "text " + chart,
		"```html\n<ws:view>" + chart + "</ws:view>\n```",
		"    <ws:view>" + chart + "</ws:view>",
		"<!--\n<ws:view>" + chart + "</ws:view>\n-->",
		"<ws:view></ws:view>" + chart,
		"<ws:view><v:article>`" + chart + "`</v:article></ws:view>",
		"<ws:view>\n```\n" + chart + "\n```\n</ws:view>",
		"<ws:view>\n$$\n" + chart + "\n$$\n</ws:view>",
		"<ws:view><ws:act name=\"test\">" + chart + "</ws:act></ws:view>",
		"<ws:view><ws:wref q=\"1\">" + chart + "</ws:wref></ws:view>",
		"<ws:view><!--" + chart + "--></ws:view>",
		"<ws:view><pre>" + chart + "</pre></ws:view>",
		"<ws:view><script>" + chart + "</script></ws:view>",
		"<ws:view><v:mermaid>" + chart + "</v:mermaid></ws:view>",
		"<ws:view><v:chart>{\"label\":\"" + chart + "\"}</v:chart></ws:view>",
		"<ws:view>\\" + chart + "</ws:view>",
	} {
		got, err := expandChartSources(b.env, source, nil, nil)
		if err != nil || got != source {
			t.Errorf("%q: got %q, %v", source, got, err)
		}
	}
}

func TestExpandChartSourcesDollarWrappedAndRefusal(t *testing.T) {
	b := newSrcBoard(t)
	b.write(t, "spec.json", `{"mark":"bar"}`)
	for _, tc := range []struct{ name, source, want string }{
		{
			"inline dollar-wrapped chart",
			`<ws:view>$<v:chart src="spec.json"/>$</ws:view>`,
			"<ws:view>$<v:chart>\n{\"mark\":\"bar\"}\n</v:chart>$</ws:view>",
		},
		{
			"article currency and inline chart",
			`<ws:view><v:article><v:em>$1.26</v:em> <v:metric label="Unit" value="$0.268"/> $<v:chart src="spec.json"/>$</v:article></ws:view>`,
			"<ws:view><v:article><v:em>$1.26</v:em> <v:metric label=\"Unit\" value=\"$0.268\"/> $<v:chart>\n{\"mark\":\"bar\"}\n</v:chart>$</v:article></ws:view>",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := expandChartSources(b.env, tc.source, nil, nil)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}

	for _, tc := range []struct{ name, source string }{
		{"inline dollar-wrapped missing src", `<ws:view>$<v:chart src="missing.json"/>$</ws:view>`},
		{"article currency before missing src", `<ws:view><v:article><v:em>$1.26</v:em> <v:metric label="Unit" value="$0.268"/><v:chart src="missing.json"/></v:article></ws:view>`},
		{"inline dollar-wrapped chart with inline body conflict", `<ws:view>$<v:chart src="spec.json">{"mark":"line"}</v:chart>$</ws:view>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := expandChartSources(b.env, tc.source, nil, nil); err == nil {
				t.Fatalf("expected expansion error, got %q", got)
			}
		})
	}
}

func TestExpandChartSourcesProvenance(t *testing.T) {
	b := newSrcBoard(t)
	b.write(t, "spec.json", "{}")
	const source = `<ws:view><v:chart src="spec.json"/></ws:view>`
	for _, tc := range []struct {
		inert, prior []int
		expanded     bool
	}{
		{[]int{0}, nil, false}, {[]int{9}, nil, false}, {nil, []int{9}, false}, {nil, []int{0}, true},
	} {
		got, err := expandChartSources(b.env, source, tc.inert, tc.prior)
		if err != nil || strings.Contains(got, "src=") == tc.expanded {
			t.Errorf("got %q, %v (%+v)", got, err, tc)
		}
	}
}

func TestExpandChartSourcesPanelLimit(t *testing.T) {
	b := newSrcBoard(t)
	b.write(t, "spec.json", `{"x":"`+strings.Repeat("x", chartMaxBytes/2)+`"}`)
	source := "<ws:view>" + strings.Repeat(`<v:chart src="spec.json"/>`, MaxPanelBytes/(chartMaxBytes/2)+1) + "</ws:view>"
	if _, err := expandChartSources(b.env, source, nil, nil); err == nil {
		t.Fatal("accepted oversized expansion")
	}
}

func TestExpandChartSourcesUnicodeAndViewBoundaries(t *testing.T) {
	b := newSrcBoard(t)
	b.write(t, "spec.json", "{}")
	b.write(t, "rows.json", "[]")
	for _, tc := range []struct {
		name, source        string
		wantError, expanded bool
	}{
		{"kelvin", "<ws:view>" + strings.Repeat("K", 100) + `<v:chart src="spec.json"></v:chart></ws:view>`, false, true},
		{"dotted-I", `<ws:view><v:chart data-src="rows.json">{"title":"İK"}</v:chart></ws:view>`, false, true},
		{"viewpoint", `<ws:view><v:chart data-src="rows.json">{"title":"</ws:viewpoint>"}</v:chart></ws:view>`, false, true},
		{"view-close", `<ws:view><v:chart data-src="rows.json">{"title":"</WS:VIEW >"}</v:chart></ws:view>`, true, false},
		{"unicode-unclosed", "<ws:view>" + strings.Repeat("K", 100) + `<v:chart src="spec.json">x</ws:view>`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := expandChartSources(b.env, tc.source, nil, nil)
			if (err != nil) != tc.wantError {
				t.Fatalf("got %q, %v; wantError %v", got, err, tc.wantError)
			}
			if err == nil && (strings.Contains(got, "src=") == tc.expanded) {
				t.Fatalf("got %q; expanded %v", got, tc.expanded)
			}
		})
	}
	const chart = `<v:chart src="missing.json"/>`
	for _, pair := range [][2]string{
		{"<!--", "-->"}, {"<pre>", "</pre>"}, {"<v:mermaid>", "</v:mermaid>"},
		{"<div title='", "'>"}, {"`", "`"}, {"$", "$"},
		{"<ws:act name=\"test\">", "</ws:act>"}, {"<ws:wref q=\"1\">", "</ws:wref>"},
		{"\n```\n", "\n```\n"}, {"\n$$\n", "\n$$\n"},
	} {
		source := "<ws:view>" + pair[0] + "</ws:view>" + pair[1] + chart
		got, err := expandChartSources(b.env, source, nil, nil)
		if err != nil || got != source {
			t.Errorf("%q: got %q, %v", source, got, err)
		}
	}
}

func TestExpandChartSourcesStackState(t *testing.T) {
	b := newSrcBoard(t)
	b.write(t, "spec.json", "{}")
	const chart = `<v:chart src="spec.json"/>`
	for _, inside := range []string{
		"<v:mermaid><v:node>" + chart + "</v:node></v:mermaid>",
		"<pre><div></pre>" + chart,
		strings.Repeat("<div>", 2000) + strings.Repeat("</span>", 2000) + strings.Repeat("x", 20000) + chart,
		"<div><div></div>" + chart + "</div>",
	} {
		got, err := expandChartSources(b.env, "<ws:view>"+inside+"</ws:view>", nil, nil)
		if err != nil || strings.Contains(got, "src=") {
			t.Fatalf("expansion failed: %v, remaining src %v", err, strings.Contains(got, "src="))
		}
	}
	for _, inside := range []string{
		"<pre><div></div>" + chart + "</pre>",
		"<v:mermaid><v:node></v:node>" + chart + "</v:mermaid>",
		"<v:mermaid><v:node><v:mermaid>" + chart + "</v:mermaid></v:node></v:mermaid>",
	} {
		source := "<ws:view>" + inside + "</ws:view>"
		got, err := expandChartSources(b.env, source, nil, nil)
		if err != nil || got != source {
			t.Fatalf("literal expansion: got %q, %v", got, err)
		}
	}
}

func TestExpandChartSourcesCurrencyVerbBacktickNoRead(t *testing.T) {
	// Literal backslash verb: price, formula containing a backtick, then a
	// backtick-quoted chart. The formula consumes its own backtick so the
	// later code span still hides missing.json.
	const fragment = "<v:em>$1.26</v:em> $\\verb|`|$ and `<v:chart src=\"missing.json\"/>`"
	t.Run("literal code chart is preserved without lookup", func(t *testing.T) {
		b := newSrcBoard(t)
		var calls []string
		b.env.ResolveChartSource = func(path string) (string, string, func(), error) {
			calls = append(calls, path)
			return b.root, path, func() {}, nil
		}
		source := "<ws:view><v:article>" + fragment + "</v:article></ws:view>"
		got, err := expandChartSources(b.env, source, nil, nil)
		if err != nil || got != source {
			t.Fatalf("got %q, %v; want unchanged %q", got, err, source)
		}
		if len(calls) != 0 {
			t.Fatalf("resolved literal code chart: %v", calls)
		}
	})
	t.Run("adjacent active chart expands once", func(t *testing.T) {
		b := newSrcBoard(t)
		b.write(t, "spec.json", `{"mark":"bar"}`)
		var calls []string
		b.env.ResolveChartSource = func(path string) (string, string, func(), error) {
			calls = append(calls, path)
			return b.root, path, func() {}, nil
		}
		source := "<ws:view><v:article>" + fragment + ` <v:chart src="spec.json"/></v:article></ws:view>`
		got, err := expandChartSources(b.env, source, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || calls[0] != "spec.json" {
			t.Fatalf("resolver calls = %v, want [spec.json]", calls)
		}
		if !strings.Contains(got, fragment) {
			t.Fatalf("literal fragment changed: %q", got)
		}
		if !strings.Contains(got, "<v:chart>\n{\"mark\":\"bar\"}\n</v:chart>") {
			t.Fatalf("active chart not expanded: %q", got)
		}
	})
}
