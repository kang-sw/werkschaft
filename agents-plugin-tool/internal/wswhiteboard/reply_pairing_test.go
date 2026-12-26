package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	oldboard "github.com/kang-sw/devenv/internal/wswhiteboard/testdata/pre_pairing"
)

func TestReplyPanelSelectorValidation(t *testing.T) {
	for name, selector := range map[string]string{
		"empty": "", "whitespace": "   ", "overflow": strings.Repeat("x", 129),
		"UTF8 byte overflow": strings.Repeat("雪", 43), "newline": "x&#10;y",
		"CR": "x&#13;y", "UTF8": string([]byte{255}),
		"edge newline": "&#10;x",
	} {
		t.Run(name, func(t *testing.T) {
			st := &State{}
			mustApply(t, st, logXML("a", "ready")+`<wb:topic name="a"><wb:close/></wb:topic>`)
			before := st.clone()
			bad := replyXML(` panel="`+selector+`"`, "answer")
			out, ps := Apply(st, bad, Env{Now: testNow})
			if len(ps) == 0 || out.Accepted != 0 || !reflect.DeepEqual(st, before) {
				t.Fatalf("refusal mutated state: %+v %v", out, ps)
			}
			want := before.clone()
			mustApply(t, want, logXML("a", "valid sibling"))
			out, ps = Apply(st, bad+logXML("a", "valid sibling"), Env{Now: testNow})
			if len(ps) == 0 || !reflect.DeepEqual(st, want) {
				t.Fatalf("sibling lost: %+v %v", out, ps)
			}
			for _, e := range out.Effects {
				if e.Role == EntryRoleReply {
					t.Fatal("failed reply emitted effect")
				}
			}
		})
	}
	st := &State{}
	selector := strings.Repeat("雪", 42) + "xx"
	out := mustApply(t, st, replyXML(` panel="  `+selector+`  "`, "answer"))
	e := lastReply(t, st)
	if e.ForPanel != selector || len(e.ForPanel) != 128 || e.ForEntry != "" || e.PanelID != "" || len(out.Warnings) != 1 {
		t.Fatalf("trim/cap: %+v %+v", e, out)
	}
}

func TestReplyPanelBatchResolutionAndEffects(t *testing.T) {
	panel := `<wb:panel name="analysis" recap="detail">version one</wb:panel>`
	for _, selector := range []string{"analysis", "p1"} {
		for _, replyFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/replyFirst=%v", selector, replyFirst), func(t *testing.T) {
				st := &State{}
				reply := `<wb:reply panel="` + selector + `">answer</wb:reply>`
				commands := panel + reply
				if replyFirst {
					commands = reply + panel
				}
				out := mustApply(t, st, `<wb:topic name="a" recap="r">`+commands+`<wb:log>status</wb:log></wb:topic>`)
				assertReplyPanel(t, st, out, "version one")
				if len(out.Warnings) != 0 {
					t.Fatal(out.Warnings)
				}
			})
		}
	}
	for _, selector := range []string{"analysis", "p1"} {
		t.Run("last version/"+selector, func(t *testing.T) {
			st := &State{}
			out := mustApply(t, st, `<wb:topic name="a"><wb:reply panel="`+selector+`">answer</wb:reply>`+panel+`<wb:panel id="p1" recap="new">version two</wb:panel></wb:topic>`)
			assertReplyPanel(t, st, out, "version two")
		})
		t.Run("newest existing/"+selector, func(t *testing.T) {
			st := &State{}
			mustApply(t, st, `<wb:topic name="a">`+panel+`</wb:topic>`)
			mustApply(t, st, `<wb:topic name="a"><wb:panel id="p1" recap="new">version two</wb:panel></wb:topic>`)
			out := mustApply(t, st, replyXML(` panel="`+selector+`"`, "answer"))
			assertReplyPanel(t, st, out, "version two")
			pinned := lastReply(t, st)
			mustApply(t, st, `<wb:topic name="a"><wb:panel id="p1" recap="later">version three</wb:panel></wb:topic>`)
			if !reflect.DeepEqual(lastReply(t, st), pinned) {
				t.Fatal("later batch repinned historical reply")
			}
		})
	}
}

func assertReplyPanel(t *testing.T, st *State, out Outcome, payload string) {
	t.Helper()
	var target Entry
	for _, doc := range st.Topics {
		for _, e := range doc.Entries {
			if e.Kind == EntryPanel && e.Text == payload {
				target = e
			}
		}
	}
	e := lastReply(t, st)
	if target.ID == "" || e.ForPanel != target.PanelID || e.ForEntry != target.ID || e.PanelID != "" {
		t.Fatalf("pairing: reply=%+v target=%+v", e, target)
	}
	found := false
	for _, f := range out.Effects {
		if f.EntryID == e.ID && f.Role == EntryRoleReply {
			found = true
			if f.ForPanel != e.ForPanel || f.ForEntry != e.ForEntry || f.PanelID != "" {
				t.Fatalf("effect differs: %+v", f)
			}
		} else if f.ForPanel != "" || f.ForEntry != "" {
			t.Fatalf("non-reply pairing: %+v", f)
		}
	}
	if !found {
		t.Fatal("committed reply effect missing")
	}
}

func TestReplyPanelTopicLocalWarningsAndRollback(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="other"><wb:panel name="analysis" recap="other">other payload</wb:panel></wb:topic>`)
	out := mustApply(t, st, replyXML(` panel="analysis"`, "name remains local"))
	e := lastReply(t, st)
	if e.ForPanel != "analysis" || e.ForEntry != "" || len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "unresolved") {
		t.Fatalf("cross-topic name: %+v %+v", e, out)
	}
	// A prior dangling reply stays immutable when a later batch supplies its name.
	original := e
	out = mustApply(t, st, `<wb:topic name="a" recap="r"><wb:panel name="analysis" recap="local">local payload</wb:panel><wb:reply panel="analysis">local answer</wb:reply></wb:topic>`)
	if !reflect.DeepEqual(lastReply(t, st), original) {
		t.Fatal("old dangling reply rewritten")
	}
	if len(out.Warnings) != 0 {
		t.Fatal(out.Warnings)
	}
	for _, e := range entries(t, st, "a") {
		if e.IsReply() && e.Text == "local answer" && (e.ForPanel != "p2" || e.ForEntry == "") {
			t.Fatalf("same name selected foreign topic: %+v", e)
		}
	}

	cross := &State{}
	mustApply(t, cross, `<wb:topic name="other"><wb:panel name="analysis" recap="other">other payload</wb:panel></wb:topic>`)
	out = mustApply(t, cross, replyXML(` panel="p1"`, "cross topic"))
	assertReplyPanel(t, cross, out, "other payload")
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "topic-local") {
		t.Fatal(out.Warnings)
	}

	for _, commands := range []string{
		`<wb:reply panel="missing">answer</wb:reply><wb:panel name="missing">bad panel</wb:panel>`,
		`<wb:panel name="missing">bad panel</wb:panel><wb:reply panel="p1">answer</wb:reply>`,
	} {
		t.Run(commands, func(t *testing.T) {
			st := &State{}
			out, ps := Apply(st, `<wb:topic name="a">`+commands+`</wb:topic>`, Env{Now: testNow})
			e := lastReply(t, st)
			if len(ps) == 0 || out.Accepted != 1 || st.PanelCounter != 0 || e.ForEntry != "" || len(out.Warnings) != 1 {
				t.Fatalf("rollback: %+v %+v %v", e, out, ps)
			}
			for _, f := range out.Effects {
				if f.Role == EntryRoleReply && (f.ForPanel != e.ForPanel || f.ForEntry != "") {
					t.Fatalf("dangling effect: %+v", f)
				}
				if f.Kind == "panel" {
					t.Fatal("failed panel emitted effect")
				}
			}
		})
	}
}

func TestReplyPanelWarningsMergeAndWrefIsolation(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="a"><wb:panel name="analysis" recap="detail">panel payload</wb:panel></wb:topic>`)
	before := NewReferenceLookup(st)
	out := mustApply(t, st, replyXML(` panel="p1"`, "paired reply")+replyXML(` panel="missing"`, "pending reply")+panelXML("a", "lint", `<wb:raw><ws:view><v:unknown/></ws:view></wb:raw>`))
	warnings := strings.Join(out.Warnings, "\n")
	if !strings.Contains(warnings, "unresolved") || !strings.Contains(warnings, "ws:view") {
		t.Fatalf("warning list overwritten: %v", out.Warnings)
	}
	after := NewReferenceLookup(st)
	for _, key := range []string{referenceKey("p", "p1"), panelReferenceKey("a", "analysis")} {
		if !reflect.DeepEqual(after[key], before[key]) {
			t.Fatalf("reply shadowed panel wref: %+v -> %+v", before[key], after[key])
		}
	}
}

func TestReplyPanelFinalizationPreservesEffectSnapshots(t *testing.T) {
	st := &State{}
	mustApply(t, st, replyXML(` panel="analysis"`, "answer"))
	// Exercise the finalizer with the same shared entry backing as command snapshots.
	out := Outcome{Effects: semanticEffects(&State{}, st)}
	mustApply(t, st, `<wb:topic name="a"><wb:panel name="analysis" recap="detail">payload</wb:panel></wb:topic>`)
	snapshot := effectSnapshot(st)
	finishReplyPairings(st, &out)
	if snapshot.Topics[0].Entries[0].ForPanel != "analysis" || snapshot.Topics[0].Entries[0].ForEntry != "" {
		t.Fatal("finalizer corrupted earlier snapshot")
	}
	assertReplyPanel(t, st, out, "payload")
}

func TestReplyPanelSemanticEffectsAreReplyOnly(t *testing.T) {
	st := &State{Topics: []TopicDoc{{Name: "a", Entries: []Entry{
		{ID: "e1", Kind: EntryAgent, Role: EntryRoleReply, Text: "reply", ForPanel: "p1", ForEntry: "e3"},
		{ID: "e2", Kind: EntryAgent, Text: "log", ForPanel: "must not leak", ForEntry: "e3"},
		{ID: "e3", Kind: EntryPanel, PanelID: "p1", Text: "panel", ForPanel: "must not leak", ForEntry: "e3"},
	}}}}
	effects := semanticEffects(&State{}, st)
	for _, e := range effects {
		if e.Role == EntryRoleReply {
			if e.ForPanel != "p1" || e.ForEntry != "e3" {
				t.Fatal(e)
			}
		} else if e.ForPanel != "" || e.ForEntry != "" {
			t.Fatal(e)
		}
	}
}

func TestReplyPanelT1SQLiteAndPrePairingDecoder(t *testing.T) {
	for _, selector := range []string{"analysis", "pending"} {
		t.Run(selector, func(t *testing.T) {
			st := &State{}
			mustApply(t, st, `<wb:topic name="a"><wb:reply panel="`+selector+`">answer</wb:reply><wb:panel name="analysis" recap="detail">payload</wb:panel></wb:topic>`)
			want := lastReply(t, st)
			dir := t.TempDir()
			board := openTestBoardDB(t, dir, st, BoardDBOptions{})
			if err := board.Close(); err != nil {
				t.Fatal(err)
			}
			board = openTestBoardDB(t, dir, nil, BoardDBOptions{})
			if got := lastReply(t, board.State()); !reflect.DeepEqual(got, want) {
				t.Fatalf("restart: %+v", got)
			}
			var stored []byte
			if err := board.db.QueryRow("SELECT entry_json FROM entries WHERE entry_id=?", want.ID).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			var old oldboard.Entry
			if err := json.Unmarshal(stored, &old); err != nil {
				t.Fatal(err)
			}
			retained, err := json.Marshal(old)
			if err != nil {
				t.Fatal(err)
			}
			var restored Entry
			if err := json.Unmarshal(retained, &restored); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(restored, want) || restored.unknown != nil {
				t.Fatalf("old decoder lost pairing or new keys unknown: %+v", restored)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(retained, &fields); err != nil {
				t.Fatal(err)
			}
			if len(fields["for_panel"]) == 0 || (selector == "analysis" && len(fields["for_entry"]) == 0) {
				t.Fatalf("old marshal lost unknown keys: %s", retained)
			}
		})
	}
}
