package wswhiteboard

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func chartPanelXML(body string) string {
	return `<wb:topic name="t"><wb:panel name="chart" recap="chart">` + body + `</wb:panel></wb:topic>`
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
	// Creation validates a preview before applying the accepted command.
	if !reflect.DeepEqual(calls, []string{"spec.json", "rows.json", "spec.json", "rows.json"}) {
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
