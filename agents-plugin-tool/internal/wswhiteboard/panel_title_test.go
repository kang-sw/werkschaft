package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
)

func titleWarnings(out Outcome) []string {
	var got []string
	for _, w := range out.Warnings {
		if strings.Contains(w, "recap= is") {
			got = append(got, w)
		}
	}
	return got
}

func lastPanel(t *testing.T, st *State, topic string) Entry {
	t.Helper()
	var got Entry
	for _, e := range entries(t, st, topic) {
		if e.Kind == EntryPanel {
			got = e
		}
	}
	if got.ID == "" {
		t.Fatalf("topic %s has no panel", topic)
	}
	return got
}

func TestPanelTitleCanonicalCreateAndPatchInherit(t *testing.T) {
	st := &State{}
	out := mustApply(t, st, `<wb:topic name="t"><wb:panel name="p" title="Plan">v1 text</wb:panel></wb:topic>`+recapGroupXML("t", "r"))
	if w := titleWarnings(out); len(w) != 0 {
		t.Fatalf("title= must not warn: %v", w)
	}
	if got := lastPanel(t, st, "t"); got.Recap != "Plan" {
		t.Fatalf("stored %+v", got)
	}
	mustApply(t, st, `<wb:topic name="t"><wb:panel name="p"><wb:change><wb:old>v1</wb:old><wb:new>v2</wb:new></wb:change></wb:panel></wb:topic>`+recapGroupXML("t", "r"))
	if got := lastPanel(t, st, "t"); got.Recap != "Plan" || !strings.Contains(got.Text, "v2 text") {
		t.Fatalf("patch must inherit title: %+v", got)
	}
}

func TestPanelRecapAliasWarnsAndStores(t *testing.T) {
	st := &State{}
	out := mustApply(t, st, `<wb:topic name="t"><wb:panel name="p" recap="Legacy">x</wb:panel></wb:topic>`)
	if got := lastPanel(t, st, "t"); got.Recap != "Legacy" {
		t.Fatalf("alias must fill the stored field: %+v", got)
	}
	w := titleWarnings(out)
	if len(w) != 1 || !strings.Contains(w[0], "title=") || !strings.Contains(w[0], "deprecated") {
		t.Fatalf("want one deprecation warning naming title=, got %v", out.Warnings)
	}
}

func TestPanelTitleAndRecapBothTitleWins(t *testing.T) {
	st := &State{}
	out := mustApply(t, st, `<wb:topic name="t"><wb:panel name="p" title="Canon" recap="Other">x</wb:panel></wb:topic>`)
	if got := lastPanel(t, st, "t"); got.Recap != "Canon" {
		t.Fatalf("title must win: %+v", got)
	}
	if w := titleWarnings(out); len(w) != 1 || !strings.Contains(w[0], "ignored") {
		t.Fatalf("want an ignored-alias warning, got %v", out.Warnings)
	}
}

func TestPanelNewWithoutTitleNamesTitle(t *testing.T) {
	st := &State{}
	problems := refused(t, st, `<wb:topic name="t"><wb:panel name="p">x</wb:panel></wb:topic>`)
	if !hasProblem(problems, "title") || hasProblem(problems, "recap") {
		t.Fatalf("problems %v must name title, not recap", problems)
	}
}

func TestStatusAttributionPrefixesTitle(t *testing.T) {
	st := statusBoard(t)
	if _, problems := Apply(st, `<wb:topic name="work"><wb:panel name="rep" title="Phase">ok</wb:panel></wb:topic>`, statusEnv()); len(problems) > 0 {
		t.Fatalf("refused: %v", problems)
	}
	if got := lastPanel(t, st, "work"); !strings.HasSuffix(got.Recap, "Phase") || got.Recap == "Phase" {
		t.Fatalf("title must carry the status attribution: %q", got.Recap)
	}
}

func TestReplyAboutWarning(t *testing.T) {
	mk := func(inputs, about string) *State {
		st := &State{}
		mustApply(t, st, `<wb:topic name="t"><wb:panel name="p" title="P">x</wb:panel><wb:reply `+about+`>answer</wb:reply></wb:topic>`)
		// The real stamp path puts batch provenance on the first fresh entry only.
		es := st.Topics[0].MutableEntries()
		if es[0].IsReply() {
			t.Fatalf("first entry must not be the reply: %+v", es[0])
		}
		if inputs != "" {
			es[0].Inputs = []byte(inputs)
		}
		return st
	}
	for _, tc := range []struct {
		name, inputs, about string
		want                int
	}{
		{"non-empty inputs, no about", `[{"inbox_id":"a"}]`, ``, 1},
		{"non-empty inputs, about", `[{"inbox_id":"a"}]`, `about="q"`, 0},
		{"activation batch with empty inputs", `[]`, ``, 0},
		{"unstamped", ``, ``, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ReplyAboutWarnings(mk(tc.inputs, tc.about), 0)
			if len(got) != tc.want {
				t.Fatalf("warnings %v, want %d", got, tc.want)
			}
		})
	}
}

// TestReplyAboutWarningThroughApplyStamp drives the real write path: the
// stamp callback puts batch provenance on the first fresh entry only, never on
// the reply itself.
func TestReplyAboutWarningThroughApplyStamp(t *testing.T) {
	board, err := CreateBoardDB(t.TempDir(), &State{}, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = board.Close() })
	apply := func(inputs, commands string) []string {
		t.Helper()
		out, problems, committed, err := board.Apply(commands, Env{Now: applyTestNow}, func(ctx ApplyInputContext, fresh []Entry) error {
			if len(fresh) > 0 && inputs != "" {
				fresh[0].Inputs = []byte(inputs)
			}
			return nil
		})
		if err != nil || !committed || len(problems) > 0 {
			t.Fatalf("Apply = committed %v, problems %v, err %v", committed, problems, err)
		}
		var got []string
		for _, w := range out.Warnings {
			if strings.Contains(w, "wb:reply has no about") {
				got = append(got, w)
			}
		}
		return got
	}
	const named = `[{"inbox_id":"a"}]`
	if got := apply(named, `<wb:topic name="t"><wb:panel name="p" title="P">x</wb:panel><wb:reply>one</wb:reply></wb:topic>`); len(got) != 1 {
		t.Fatalf("panel+reply batch with inputs: want 1 warning, got %v", got)
	}
	if got := apply(named, `<wb:topic name="t"><wb:log>q</wb:log><wb:reply>two</wb:reply></wb:topic>`); len(got) != 1 {
		t.Fatalf("reply after log with inputs: want 1 warning, got %v", got)
	}
	if got := apply("[]", `<wb:topic name="t"><wb:log>q</wb:log><wb:reply>three</wb:reply></wb:topic>`); len(got) != 0 {
		t.Fatalf("activation [] batch must not warn: %v", got)
	}
	if got := apply(named, `<wb:topic name="t"><wb:log>q</wb:log><wb:reply about="q">four</wb:reply></wb:topic>`); len(got) != 0 {
		t.Fatalf("reply with about must not warn: %v", got)
	}
}

func TestReplyAboutWarningFloorAndCap(t *testing.T) {
	st := &State{}
	var sb strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&sb, `<wb:topic name="t%d"><wb:reply>a</wb:reply></wb:topic>`, i)
	}
	mustApply(t, st, sb.String())
	for ti := range st.Topics {
		es := st.Topics[ti].MutableEntries()
		for i := range es {
			es[i].Inputs = []byte(`[{"x":1}]`)
		}
	}
	if got := ReplyAboutWarnings(st, 0); len(got) != 16 {
		t.Fatalf("cap: got %d warnings", len(got))
	}
	if got := ReplyAboutWarnings(st, st.EntrySeq); len(got) != 0 {
		t.Fatalf("entries at or below the floor must not warn: %v", got)
	}
}
