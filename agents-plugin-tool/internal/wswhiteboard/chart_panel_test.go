package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

func chartPanelXML(body string) string {
	return `<wb:topic name="t"><wb:panel name="chart" title="chart">` + body + `</wb:panel></wb:topic>`
}
func chartPanelChange(old, body string) string {
	return `<wb:change><wb:old>` + old + `</wb:old><wb:new>` + body + `</wb:new></wb:change>`
}
func chartPanelApply(t *testing.T, st *State, env Env, xml string) {
	t.Helper()
	out, problems := Apply(st, xml, env)
	if len(problems) > 0 || out.Accepted == 0 {
		t.Fatalf("Apply: %+v %v", out, problems)
	}
}
func chartPanelSpy(b srcBoard, calls *[]string) Env {
	env := b.env
	env.ResolveChartSource = func(path string) (string, string, func(), error) {
		*calls = append(*calls, path)
		return b.root, path, func() {}, nil
	}
	return env
}

func TestChartPanelExamplesAndChanges(t *testing.T) {
	b := newSrcBoard(t)
	b.write(t, "spec.json", `{"mark":"bar"}`)
	b.write(t, "rows.json", `[{"x":1}]`)
	var calls []string
	env := chartPanelSpy(b, &calls)
	st := &State{}
	body := "\n    <ws:view>\n    <v:chart src=\"spec.json\"/>\n    <wb:raw><v:chart data-src=\"rows.json\">{}</v:chart></wb:raw>\n    &lt;v:chart src=\"escaped.json\"/&gt;\n    `<v:chart src=\"code.json\"/>`\n    </ws:view>\n    FIRST\n    SECOND"
	chartPanelApply(t, st, env, chartPanelXML(body))
	// Fresh topic creation replays defaults, but memoizes chart source expansion.
	if !reflect.DeepEqual(calls, []string{"spec.json", "rows.json"}) {
		t.Fatalf("reads: %v", calls)
	}
	stored := entries(t, st, "t")[0].Text
	if !strings.Contains(stored, `<v:chart src="escaped.json"/>`) || !strings.Contains(stored, "`<v:chart src=\"code.json\"/>`") || !strings.Contains(stored, `"values":[{"x":1}]`) {
		t.Fatalf("stored: %s", stored)
	}
	calls = nil
	chartPanelApply(t, st, env, chartPanelXML(chartPanelChange("FIRST", `<ws:view><v:chart src="spec.json"/></ws:view>`)+chartPanelChange("SECOND", `<ws:view>&lt;v:chart src="new-example.json"/&gt;<v:chart data-src="rows.json">{}</v:chart></ws:view>`)))
	if !reflect.DeepEqual(calls, []string{"spec.json", "rows.json"}) {
		t.Fatalf("replacement reads: %v", calls)
	}
	calls = nil
	chartPanelApply(t, st, env, chartPanelXML(chartPanelChange("new-example.json", "still-example.json")))
	if len(calls) != 0 {
		t.Fatalf("unrelated patch reread examples: %v", calls)
	}
}

func TestChartPanelSplicedEntityOpeningNoRead(t *testing.T) {
	b := newSrcBoard(t)
	b.write(t, "spec.json", `{}`)
	var calls []string
	env := chartPanelSpy(b, &calls)
	st := &State{}
	chartPanelApply(t, st, env, chartPanelXML(`<ws:view>PLACEHOLDERv:chart src="spec.json"/></ws:view>`))
	chartPanelApply(t, st, env, chartPanelXML(chartPanelChange("PLACEHOLDER", "&lt;")))
	if len(calls) != 0 {
		t.Fatalf("entity-generated opening read source after splicing: %v", calls)
	}
	var latest string
	for _, e := range entries(t, st, "t") {
		if e.Kind == EntryPanel {
			latest = e.Text
		}
	}
	if latest != `<ws:view><v:chart src="spec.json"/></ws:view>` {
		t.Fatalf("escaped example changed: %q", latest)
	}
}

func TestChartPanelBoardDBPersistence(t *testing.T) {
	b := newSrcBoard(t)
	spec := b.write(t, "spec.json", `{"description":"</v:chart></ws:view><>&","mark":"bar"}`)
	rows := b.write(t, "rows.json", `[{"x":"</v:chart></ws:view>"}]`)
	dir := t.TempDir()
	board, err := CreateBoardDB(dir, &State{}, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = board.Close() })
	apply := func(body string) {
		t.Helper()
		out, ps, committed, err := board.Apply(chartPanelXML(body), b.env, nil)
		if err != nil || len(ps) > 0 || !committed || out.Accepted == 0 {
			t.Fatalf("DB Apply: %+v %v %v %v", out, ps, committed, err)
		}
	}
	apply(`<ws:view><v:chart src="spec.json"/><v:article>Sibling</v:article></ws:view>`)
	apply(`<ws:view><v:chart data-src="rows.json">{"mark":"point"}</v:chart><v:article>Sibling</v:article></ws:view>
TOKEN`)
	apply(chartPanelChange("TOKEN", `<ws:view><v:chart src="spec.json"/></ws:view>`))
	before := board.State()
	revision := board.Revision()
	out, ps, committed, applyErr := board.Apply(chartPanelXML(chartPanelChange(`<v:article>Sibling</v:article>`, `<v:chart src="absent.json"/>`)), b.env, nil)
	if applyErr != nil || committed || out.Accepted != 0 || len(ps) == 0 || revision != board.Revision() || !reflect.DeepEqual(before, board.State()) {
		t.Fatalf("failed DB replacement changed state: %+v %v committed=%v err=%v", out, ps, committed, applyErr)
	}
	want := board.State()
	for _, e := range entries(t, want, "t") {
		if e.Kind != EntryPanel {
			continue
		}
		if strings.Contains(e.Text, "src=") || !strings.Contains(e.Text, `\u003c/v:chart\u003e`) {
			t.Fatalf("not a safe snapshot: %s", e.Text)
		}
		if !strings.Contains(e.Text, "Sibling") {
			t.Fatal("snapshot swallowed sibling")
		}
	}
	if err := os.Remove(spec); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(rows); err != nil {
		t.Fatal(err)
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if !reflect.DeepEqual(want, reopened.State()) {
		t.Fatal("snapshot changed after source deletion/reopen")
	}
	archive, err := reopened.ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	assertBoardDBArchiveState(t, archive, want)

	var allViews []string
	for _, e := range entries(t, reopened.State(), "t") {
		if e.Kind != EntryPanel {
			continue
		}
		p := &pageData{}
		rendered := string(p.renderPanel(EntryView{Entry: e}))
		if !p.hasView || !p.viewChart {
			t.Fatalf("expected viewChart on reopened panel: hasView=%t viewChart=%t", p.hasView, p.viewChart)
		}
		allViews = append(allViews, chartPanelCapturedViews(t, rendered)...)
	}
	if len(allViews) != 4 {
		t.Fatalf("captured views = %d, want 4: %v", len(allViews), allViews)
	}
	for _, v := range allViews {
		if strings.Contains(v, "src=") || strings.Contains(v, "data-src=") {
			t.Fatalf("rendered view still references source: %s", v)
		}
	}
	wantAll(t, allViews[0],
		`"mark":"bar"`,
		`\u003c/v:chart\u003e\u003c/ws:view\u003e\u003c\u003e\u0026`,
		`<v:article><p>Sibling</p></v:article>`,
	)
	wantAll(t, allViews[1],
		`"mark":"point"`,
		`\u003c/v:chart\u003e\u003c/ws:view\u003e`,
		`<v:article><p>Sibling</p></v:article>`,
	)
	wantAll(t, allViews[2],
		`"mark":"point"`,
		`\u003c/v:chart\u003e\u003c/ws:view\u003e`,
		`<v:article><p>Sibling</p></v:article>`,
	)
	wantAll(t, allViews[3],
		`"mark":"bar"`,
		`\u003c/v:chart\u003e\u003c/ws:view\u003e\u003c\u003e\u0026`,
	)
}

func chartPanelCapturedViews(t *testing.T, out string) []string {
	t.Helper()
	var views []string
	z := xhtml.NewTokenizer(strings.NewReader(out))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			return views
		}
		if tt != xhtml.StartTagToken {
			continue
		}
		tok := z.Token()
		if tok.Data != "script" {
			continue
		}
		typ, escape := "", ""
		for _, a := range tok.Attr {
			if a.Key == "type" {
				typ = a.Val
			}
			if a.Key == "data-wsv-escape" {
				escape = a.Val
			}
		}
		if typ != "text/ws-view" {
			continue
		}
		if z.Next() != xhtml.TextToken {
			t.Fatal("capture has no source")
		}
		views = append(views, strings.ReplaceAll(string(z.Text()), escape, "<"))
	}
}

func TestChartPanelDefaultsReplayMemoAndLaterApply(t *testing.T) {
	b := newSrcBoard(t)
	specPath := b.write(t, "spec.json", `{"mark":"bar"}`)
	var calls []string
	env := b.env
	env.ResolveChartSource = func(path string) (string, string, func(), error) {
		calls = append(calls, path)
		return b.root, path, func() {
			_ = os.Remove(filepath.Join(b.root, filepath.FromSlash(path)))
		}, nil
	}
	st := &State{}
	chartPanelApply(t, st, env, chartPanelXML(`<ws:view><v:chart src="spec.json"/></ws:view>`))
	if !reflect.DeepEqual(calls, []string{"spec.json"}) {
		t.Fatalf("creation reads: %v", calls)
	}
	if got := entries(t, st, "t")[0].Text; !strings.Contains(got, `"mark":"bar"`) {
		t.Fatalf("unexpected initial snapshot: %s", got)
	}
	if _, err := os.Stat(specPath); !os.IsNotExist(err) {
		t.Fatalf("expected release to remove %s, stat err=%v", specPath, err)
	}

	b.write(t, "spec.json", `{"mark":"line"}`)
	calls = nil
	chartPanelApply(t, st, env, chartPanelXML(`<ws:view><v:chart src="spec.json"/></ws:view>`))
	if !reflect.DeepEqual(calls, []string{"spec.json"}) {
		t.Fatalf("later Apply reads: %v", calls)
	}
	var latest string
	for _, e := range entries(t, st, "t") {
		if e.Kind == EntryPanel {
			latest = e.Text
		}
	}
	if !strings.Contains(latest, `"mark":"line"`) || strings.Contains(latest, `"mark":"bar"`) {
		t.Fatalf("later Apply did not read recreated file: %s", latest)
	}
}

func TestChartPanelRefusalAndAdvisory(t *testing.T) {
	b := newSrcBoard(t)
	b.write(t, "advisory.json", `{"data":{"sequence":{"stop":1000000}}}`)
	b.write(t, "bad.json", `{"data":{"url":"https://example.com"}}`)
	var calls []string
	env := chartPanelSpy(b, &calls)
	st := &State{}
	out, ps := Apply(st, chartPanelXML(`<ws:view><v:chart src="advisory.json"/></ws:view>
TOKEN`), env)
	if len(ps) > 0 || out.Accepted == 0 || len(out.Warnings) == 0 {
		t.Fatalf("advisory: %+v %v", out, ps)
	}
	for _, replacement := range []string{`<ws:view><v:chart src="bad.json"/></ws:view>`, `<ws:view><v:chart src="bad.json" data-src="bad.json"/></ws:view>`} {
		before, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		calls = nil
		out, ps = Apply(st, chartPanelXML(chartPanelChange("TOKEN", replacement)), env)
		after, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		if len(ps) == 0 || out.Accepted != 0 || string(before) != string(after) {
			t.Fatalf("refusal changed state: %+v %v", out, ps)
		}
		if strings.Contains(replacement, "data-src") && len(calls) != 0 {
			t.Fatalf("conflicting attributes read: %v", calls)
		}
	}
}

func TestChartPanelRefusalCurrencyArticleAdvisoryAndMissingSrc(t *testing.T) {
	b := newSrcBoard(t)
	env := b.env
	t.Run("currency article chart advisory commits with actionable warning", func(t *testing.T) {
		st := &State{}
		source := `<ws:view><v:article title="Pricing"><v:beat num="01" title="Cost"><v:em>$1.26</v:em> per request <v:metric label="Unit" value="$0.268"/><v:chart title="Spend">{"$schema":"https://vega.github.io/schema/vega/v5.json","mark":"bar"}</v:chart></v:beat></v:article></ws:view>`
		out, problems := Apply(st, chartPanelXML(source), env)
		if len(problems) > 0 || out.Accepted == 0 || len(out.Warnings) == 0 {
			t.Fatalf("expected non-blocking warning, out=%+v problems=%v", out, problems)
		}
		got := strings.Join(out.Warnings, "\n")
		for _, want := range []string{`p1 (e1):`, `warning: ws:view`, `$schema must be a Vega-Lite`, `(chart 1 "Spend")`} {
			if !strings.Contains(got, want) {
				t.Fatalf("warnings = %q, want %q", got, want)
			}
		}
		if stored := entries(t, st, "t")[0].Text; stored != source {
			t.Fatalf("authored source changed: %s", stored)
		}
	})

	t.Run("missing src after currency article refuses whole update", func(t *testing.T) {
		st := &State{}
		chartPanelApply(t, st, env, chartPanelXML(`<ws:view><v:article><v:em>$1.26</v:em> TOKEN</v:article></ws:view>`))
		before := selectorJSON(t, st)
		replacement := `<ws:view><v:article><v:beat num="01" title="Cost"><v:em>$1.26</v:em> <v:metric label="Unit" value="$0.268"/><v:chart title="Spend" src="missing.json"/></v:beat></v:article></ws:view>`
		out, problems := Apply(st, chartPanelXML(chartPanelChange("TOKEN", replacement)), env)
		if len(problems) == 0 || out.Accepted != 0 {
			t.Fatalf("missing src accepted: accepted=%d problems=%v", out.Accepted, problems)
		}
		if after := selectorJSON(t, st); after != before {
			t.Fatal("refused src changed board state")
		}
		joined := strings.Join(problems, "\n")
		if !strings.Contains(joined, "missing.json") && !strings.Contains(joined, "no such file") {
			t.Fatalf("problems = %q, want missing src path", joined)
		}
	})
}

func TestChartPanelSelectionFailureAtomicity(t *testing.T) {
	for _, tc := range []struct {
		name           string
		property, rows any
	}{
		{"missing", "missing", []int{1}},
		{"malformed", "rows[", []int{1}},
		{"dynamic", selectorMap{"signal": "path"}, []int{1}},
		{"unsupported", "rows", true},
		{"overflow", "rows", selectorRows(10001)},
	} {
		for _, inject := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/inject=%t", tc.name, inject), func(t *testing.T) {
				b := newSrcBoard(t)
				st := &State{}
				chartPanelApply(t, st, b.env, chartPanelXML(`<ws:view><v:article>Sibling</v:article></ws:view>`+"\nTOKEN"))
				d := selectorData(selectorMap{"rows": tc.rows}, tc.property)
				replacement := `<ws:view><v:chart src="bad.json"/></ws:view>`
				if inject {
					b.write(t, "bad.json", selectorJSON(t, d["values"]))
					delete(d, "values")
					replacement = `<ws:view><v:chart data-src="bad.json">` + selectorJSON(t, selectorSpec(d)) + `</v:chart></ws:view>`
				} else {
					b.write(t, "bad.json", selectorJSON(t, selectorSpec(d)))
				}
				before := selectorJSON(t, st)
				out, problems := Apply(st, chartPanelXML(chartPanelChange("TOKEN", replacement)), b.env)
				if len(problems) == 0 || out.Accepted != 0 {
					t.Fatalf("bad selection accepted: accepted=%d problems=%v", out.Accepted, problems)
				}
				if after := selectorJSON(t, st); after != before {
					t.Fatal("failed selection mutated board state")
				}
			})
		}
	}
}

func TestChartPanelAttributeOnlyDataSourceChange(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing=%v", missing), func(t *testing.T) {
			b := newSrcBoard(t)
			if !missing {
				b.write(t, "rows.json", `[{"x":1}]`)
			}
			board, err := CreateBoardDB(t.TempDir(), &State{}, BoardDBOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = board.Close() })
			initial := chartPanelXML(`<ws:view><v:chart title="Sales">{"mark":"bar"}</v:chart></ws:view>`)
			if _, ps, committed, err := board.Apply(initial, b.env, nil); err != nil || len(ps) != 0 || !committed {
				t.Fatalf("seed: %v %v %v", ps, committed, err)
			}
			before, revision := board.State(), board.Revision()
			patch := chartPanelXML(chartPanelChange(`title="Sales"`, `title="Sales" data-src="rows.json"`))
			out, ps, committed, err := board.Apply(patch, b.env, nil)
			if missing {
				if err != nil || len(ps) == 0 || committed || out.Accepted != 0 {
					t.Errorf("missing source admitted: %+v %v committed=%v err=%v", out, ps, committed, err)
				}
				if board.Revision() != revision || !reflect.DeepEqual(before, board.State()) {
					t.Error("missing source changed revision or stored body")
				}
				return
			}
			if err != nil || len(ps) != 0 || !committed {
				t.Fatalf("patch: %v %v %v", ps, committed, err)
			}
			var body string
			for _, e := range entries(t, board.State(), "t") {
				if e.Kind == EntryPanel {
					body = e.Text
				}
			}
			if strings.Contains(body, "data-src=") || !strings.Contains(body, `"values":[{"x":1}]`) || !strings.Contains(body, `title="Sales"`) {
				t.Fatalf("attribute edit did not store inline snapshot: %s", body)
			}
		})
	}
}

func TestChartPanelStoredEscapedDataSourceTitleChangeNoRead(t *testing.T) {
	for _, prefix := range []string{"", "`<!--`\n\n", "`<span title=\"`\n\n", "`<v:chart title=\"`\n\n", "`<v:chartbogus title=\"`\n\n"} {
		t.Run(prefix, func(t *testing.T) {
			b := newSrcBoard(t)
			var calls []string
			env := chartPanelSpy(b, &calls)
			st := &State{}
			chartPanelApply(t, st, env, chartPanelXML(prefix+`<ws:view>&lt;v:chart title="Sales" data-src="absent.json"&gt;{"mark":"bar"}&lt;/v:chart&gt;</ws:view>`))
			if len(calls) != 0 {
				t.Fatalf("escaped seed read sources: %v", calls)
			}
			chartPanelApply(t, st, env, chartPanelXML(chartPanelChange(`title="Sales"`, `title="Revenue"`)))
			if len(calls) != 0 {
				t.Fatalf("unrelated title edit read sources: %v", calls)
			}
			var body string
			for _, e := range entries(t, st, "t") {
				if e.Kind == EntryPanel {
					body = e.Text
				}
			}
			if body != prefix+`<ws:view><v:chart title="Revenue" data-src="absent.json">{"mark":"bar"}</v:chart></ws:view>` {
				t.Fatalf("escaped example changed unexpectedly: %s", body)
			}
		})
	}
}

func TestChartPanelOpeningsAttributes(t *testing.T) {
	for _, tc := range []struct {
		body string
		want int
	}{
		{`<v:chart title="data-src='fake.json'">`, 0},
		{`<V:CHART DATA-SRC="rows.json">`, 1},
		{`<v:chart title=">" src="rows.json">`, 1},
		{`<v:chartbogus src="rows.json">`, 0},
		{strings.Repeat(`<v:chart title="`, 10000) + `<v:chart data-src="absent.json">`, 10001},
	} {
		if got := panelChartOpenings(tc.body); len(got) != tc.want {
			t.Fatalf("openings count = %d, want %d", len(got), tc.want)
		}
	}
}
