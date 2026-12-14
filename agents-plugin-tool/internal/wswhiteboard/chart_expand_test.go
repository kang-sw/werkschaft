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
		"<ws:view>$" + chart + "$</ws:view>",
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
