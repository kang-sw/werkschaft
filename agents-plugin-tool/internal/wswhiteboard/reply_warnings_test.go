package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
)

// Tests for the non-fatal wb:reply structure/length advisories
// (replyStructureWarnings, changedReplyWarnings). They pin warning
// semantics only: how many warnings, the per-entry label, that the write
// stays accepted and stored unchanged, and that non-reply entries never
// warn. Reason wording after the label is deliberately not asserted, so
// the prose can be simplified without touching these tests.

// rwReplyWarningsOf filters Outcome.Warnings down to reply advisories by
// their stable label separator, ignoring any view/render warnings.
func rwReplyWarningsOf(out Outcome) []string {
	var got []string
	for _, w := range out.Warnings {
		if strings.Contains(w, ": wb:reply:") {
			got = append(got, w)
		}
	}
	return got
}

// rwWarningLabel returns the "topic <stem> entry <ID>: wb:reply:" prefix
// of a changedReplyWarnings warning.
func rwWarningLabel(warning string) string {
	i := strings.Index(warning, ": wb:reply:")
	if i < 0 {
		return warning
	}
	return warning[:i+len(": wb:reply:")]
}

// rwWarningEntryID extracts the entry ID from a reply warning label.
func rwWarningEntryID(t *testing.T, warning string) string {
	t.Helper()
	label := rwWarningLabel(warning)
	const marker = " entry "
	i := strings.Index(label, marker)
	if i < 0 {
		t.Fatalf("warning %q has no entry label", warning)
	}
	rest := label[i+len(marker):]
	id, _, _ := strings.Cut(rest, ":")
	return id
}

func rwReplyEntriesOf(t *testing.T, st *State, topic string) []Entry {
	t.Helper()
	var got []Entry
	for _, e := range entries(t, st, topic) {
		if e.IsReply() {
			got = append(got, e)
		}
	}
	return got
}

func rwFindEntry(t *testing.T, st *State, topic, id string) Entry {
	t.Helper()
	for _, e := range entries(t, st, topic) {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("entry %s missing in topic %s", id, topic)
	return Entry{}
}

func TestReplyStructureWarningsDirectSemantics(t *testing.T) {
	longRun := strings.Repeat("word ", 120) // 600 source runes
	for _, tc := range []struct {
		name string
		body string
		want int // number of warnings: replyStructureWarnings reports at most one
	}{
		{"empty", "", 0},
		{"short paragraph", "Short direct answer.", 0},
		{"short paragraph with inline formatting", "A **brief** answer with `code` and a [link](https://example.com).", 0},
		{"soft-wrapped single paragraph", "first line\nsecond line of the same paragraph", 0},
		{"list-like text inside a code span", "`- not a list`", 0},
		{"brief reply citing a reference", `See <ws:wref p="p1"/> for the detail.`, 0},
		{"multi-paragraph", "First paragraph.\n\nSecond paragraph.", 1},
		{"bullet list only", "- one\n- two\n- three", 1},
		{"ordered list only", "1. one\n2. two", 1},
		{"blockquote only", "> quoted answer", 1},
		{"fenced code block only", "```\nfmt.Println(1)\n```", 1},
		{"long single paragraph", strings.Repeat("a", 451), 1},
		{"long multi-reason body still one warning", longRun + "\n\n- one\n- two", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := replyStructureWarnings(tc.body); len(got) != tc.want {
				t.Fatalf("replyStructureWarnings(%q) = %v, want %d warning(s)", tc.body, got, tc.want)
			}
		})
	}
}

func TestReplyStructureLengthBoundariesCountRunesOfStoredSource(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"ascii 450", strings.Repeat("a", 450), 0},
		{"ascii 451", strings.Repeat("a", 451), 1},
		{"korean 450 runes", strings.Repeat("한", 450), 0},
		{"korean 451 runes", strings.Repeat("한", 451), 1},
		{"trimmed outer whitespace at ceiling", " \t" + strings.Repeat("a", 450) + "  ", 0},
		{"trimmed outer whitespace over ceiling", "  " + strings.Repeat("a", 451) + " \t", 1},
		{"newline trimmed outer whitespace at ceiling", "\n\n" + strings.Repeat("a", 450) + "\n\n", 0},
		// Markdown source is counted, not rendered text: the bold markers
		// are runes of the stored source even though they render away.
		{"markdown source exactly 450", "**" + strings.Repeat("a", 446) + "**", 0},
		{"markdown source 452 renders to 448", "**" + strings.Repeat("a", 448) + "**", 1},
		{"multibyte markdown source 451", "**" + strings.Repeat("한", 449) + "**", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := replyStructureWarnings(tc.body); len(got) != tc.want {
				t.Fatalf("direct: got %d warning(s) %v, want %d", len(got), got, tc.want)
			}
			// The same boundary through Apply, unless the stored form
			// would be rewritten by XML block dedenting (leading-newline
			// case), which the direct assertion above already covers.
			if strings.HasPrefix(tc.body, "\n") {
				return
			}
			st := &State{}
			out := mustApply(t, st, replyXML("", tc.body))
			if got := rwReplyWarningsOf(out); len(got) != tc.want {
				t.Fatalf("Apply: reply warnings = %v, want %d warning(s)", got, tc.want)
			}
			replies := rwReplyEntriesOf(t, st, "a")
			if len(replies) != 1 {
				t.Fatalf("stored replies = %d, want 1", len(replies))
			}
			if replies[0].Text != tc.body {
				t.Fatalf("stored text changed:\n got %q\nwant %q", replies[0].Text, tc.body)
			}
			if tc.want == 1 {
				wantLabel := fmt.Sprintf("topic a entry %s: wb:reply:", replies[0].ID)
				if got := rwReplyWarningsOf(out)[0]; !strings.HasPrefix(got, wantLabel) {
					t.Fatalf("warning = %q, want label prefix %q", got, wantLabel)
				}
			}
		})
	}
}

func TestReplyStructureApplyAcceptsUnchangedAndWarnsOnce(t *testing.T) {
	longRun := strings.Repeat("word ", 120)
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"short single paragraph", "Short direct answer.", 0},
		{"multi-paragraph", "First paragraph.\n\nSecond paragraph.", 1},
		{"bullet list", "- one\n- two\n- three", 1},
		{"blockquote", "> quoted answer\n\nSupporting sentence.", 1},
		{"fenced code block", "```go\nfmt.Println(1)\n```", 1},
		{"over-ceiling single paragraph", strings.Repeat("a", 451), 1},
		{"long bullets and paragraphs report once", longRun + "\n\n- one\n- two", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &State{}
			out := mustApply(t, st, replyXML("", tc.body))
			got := rwReplyWarningsOf(out)
			if len(got) != tc.want {
				t.Fatalf("reply warnings = %v, want %d", got, tc.want)
			}
			replies := rwReplyEntriesOf(t, st, "a")
			if len(replies) != 1 {
				t.Fatalf("stored replies = %d, want exactly the accepted reply", len(replies))
			}
			if replies[0].Text != tc.body {
				t.Fatalf("accepted reply was rewritten:\n got %q\nwant %q", replies[0].Text, tc.body)
			}
			if tc.want == 0 && len(out.Warnings) != 0 {
				t.Fatalf("short reply must commit cleanly, warnings = %v", out.Warnings)
			}
			if tc.want == 1 {
				wantLabel := fmt.Sprintf("topic a entry %s: wb:reply:", replies[0].ID)
				if !strings.HasPrefix(got[0], wantLabel) {
					t.Fatalf("warning = %q, want label prefix %q", got[0], wantLabel)
				}
			}
		})
	}
}

func TestReplyStructureNonReplyEntriesEmitNoReplyWarnings(t *testing.T) {
	blocky := strings.Repeat("word ", 120) + "\n\n- one\n- two\n\n> quote"
	t.Run("long structured panel via Apply", func(t *testing.T) {
		st := &State{}
		out := mustApply(t, st, panelXML("a", "Recap", blocky))
		if got := rwReplyWarningsOf(out); len(got) != 0 {
			t.Fatalf("panel reply warnings = %v, want none", got)
		}
		found := false
		for _, e := range entries(t, st, "a") {
			if e.Kind == EntryPanel {
				found = true
				if e.Text != blocky {
					t.Fatalf("panel text changed:\n got %q\nwant %q", e.Text, blocky)
				}
			}
		}
		if !found {
			t.Fatal("panel entry missing")
		}
	})
	t.Run("accepted long inline log via Apply", func(t *testing.T) {
		line := "**status** " + strings.Repeat("a", 600)
		st := &State{}
		out := mustApply(t, st, logXML("a", line))
		if got := rwReplyWarningsOf(out); len(got) != 0 {
			t.Fatalf("log reply warnings = %v, want none", got)
		}
		var log Entry
		for _, e := range entries(t, st, "a") {
			if e.IsLog() {
				log = e
			}
		}
		if log.ID == "" || log.Text != line {
			t.Fatalf("stored log = %+v, want text %q", log, line)
		}
	})
	t.Run("block Markdown log stays refused", func(t *testing.T) {
		st := &State{}
		// applyLog rejects block Markdown; warning coverage for blocky
		// log-shaped text uses synthetic entries below instead of
		// loosening that validation.
		refused(t, st, logXML("a", "- one\n- two"))
	})
	t.Run("synthetic panels logs and system entries via changedReplyWarnings", func(t *testing.T) {
		after := &State{Topics: []TopicDoc{
			{Name: "a", Entries: []Entry{
				{ID: "e1", Kind: EntryPanel, PanelID: "p1", Recap: "r", Text: blocky},
				{ID: "e2", Kind: EntryAgent, Text: blocky},
				{ID: "e3", Kind: EntrySystem, Text: blocky},
				{ID: "e4", Kind: EntryAgent, Role: EntryRoleReply, Text: "short"},
				{ID: "e5", Kind: EntryAgent, Role: EntryRoleReply, Text: blocky},
			}},
			{Name: "b", Entries: []Entry{
				{ID: "e6", Kind: EntryAgent, Role: EntryRoleReply, Text: "one\n\ntwo"},
			}},
		}}
		got := changedReplyWarnings(&State{}, after)
		if len(got) != 2 {
			t.Fatalf("changedReplyWarnings = %v, want warnings for e5 and e6 only", got)
		}
		if label := rwWarningLabel(got[0]); label != "topic a entry e5: wb:reply:" {
			t.Fatalf("first label = %q", label)
		}
		if label := rwWarningLabel(got[1]); label != "topic b entry e6: wb:reply:" {
			t.Fatalf("second label = %q", label)
		}
	})
}

func TestReplyStructureChangedWarningsDeltaCapAndPreexisting(t *testing.T) {
	offending := strings.Repeat("a", 451)
	t.Run("independent cap of sixteen with per-entry labels", func(t *testing.T) {
		var topic TopicDoc
		topic.Name = "a"
		for i := 1; i <= 20; i++ {
			topic.Entries = append(topic.Entries, Entry{
				ID:   fmt.Sprintf("e%d", i),
				Kind: EntryAgent, Role: EntryRoleReply,
				// Multiple reasons per reply still yield one warning each.
				Text: offending + "\n\n- bullet",
			})
		}
		after := &State{Topics: []TopicDoc{topic}}
		got := changedReplyWarnings(&State{}, after)
		if len(got) != 16 {
			t.Fatalf("warnings = %v, want exactly 16", got)
		}
		for i, warning := range got {
			wantID := fmt.Sprintf("e%d", i+1)
			if label := rwWarningLabel(warning); label != fmt.Sprintf("topic a entry %s: wb:reply:", wantID) {
				t.Fatalf("warning %d label = %q, want entry %s", i, label, wantID)
			}
		}
	})
	t.Run("pre-existing replies do not warn again on unrelated additions", func(t *testing.T) {
		before := &State{Topics: []TopicDoc{{Name: "a", Entries: []Entry{
			{ID: "e1", Kind: EntryAgent, Role: EntryRoleReply, Text: offending},
		}}}}
		after := &State{Topics: []TopicDoc{{Name: "a", Entries: []Entry{
			{ID: "e1", Kind: EntryAgent, Role: EntryRoleReply, Text: offending},
			{ID: "e2", Kind: EntryAgent, Role: EntryRoleReply, Text: "short follow-up"},
			{ID: "e3", Kind: EntryAgent, Text: "- not a reply\n\n- blocky log text"},
		}}}}
		if got := changedReplyWarnings(before, after); len(got) != 0 {
			t.Fatalf("unrelated update re-warned history: %v", got)
		}
	})
	t.Run("nil after state warns nothing", func(t *testing.T) {
		if got := changedReplyWarnings(&State{}, nil); len(got) != 0 {
			t.Fatalf("nil after = %v", got)
		}
	})
}

func TestReplyStructureApplyUnrelatedUpdateDoesNotRewarn(t *testing.T) {
	st := &State{}
	out := mustApply(t, st, replyXML("", strings.Repeat("a", 451)))
	if got := rwReplyWarningsOf(out); len(got) != 1 {
		t.Fatalf("first Apply reply warnings = %v, want 1", got)
	}
	out = mustApply(t, st, logXML("a", "status update"))
	if got := rwReplyWarningsOf(out); len(got) != 0 {
		t.Fatalf("unrelated update re-warned the accepted reply: %v", got)
	}
	out = mustApply(t, st, replyXML("", "short follow-up"))
	if got := rwReplyWarningsOf(out); len(got) != 0 {
		t.Fatalf("short follow-up reply warnings = %v", got)
	}
}

func TestReplyStructureWarningsNotStarvedByViewWarningsInOneApply(t *testing.T) {
	var commands strings.Builder
	viewSource := "<ws:view><v:mermaid>flowchart TD\nA[f(x)]</v:mermaid></ws:view>"
	for range 20 {
		commands.WriteString(panelXML("diagrams", "bad diagram", "<wb:raw>"+viewSource+"</wb:raw>"))
	}
	commands.WriteString(`<wb:topic name="a">`)
	longMulti := strings.Repeat("word ", 120) + "\n\n- one\n- two"
	for range 20 {
		commands.WriteString("<wb:reply>" + longMulti + "</wb:reply>")
	}
	commands.WriteString(`</wb:topic>`)

	st := &State{}
	out := mustApply(t, st, commands.String())
	replyWarnings := rwReplyWarningsOf(out)
	viewWarnings := 0
	for _, w := range out.Warnings {
		if !strings.Contains(w, ": wb:reply:") {
			viewWarnings++
		}
	}
	if len(replyWarnings) != 16 {
		t.Fatalf("reply warnings = %d (%v), want the independent cap of 16", len(replyWarnings), replyWarnings)
	}
	if viewWarnings != 16 {
		t.Fatalf("view warnings = %d, want their own cap of 16 (total %d)", viewWarnings, len(out.Warnings))
	}
	if len(out.Warnings) != 32 {
		t.Fatalf("total warnings = %d, want separate 16+16 caps", len(out.Warnings))
	}
	replies := rwReplyEntriesOf(t, st, "a")
	if len(replies) != 20 {
		t.Fatalf("accepted replies = %d, want 20 stored unchanged", len(replies))
	}
	seen := map[string]bool{}
	for i, warning := range replyWarnings {
		wantID := replies[i].ID
		if id := rwWarningEntryID(t, warning); id != wantID {
			t.Fatalf("reply warning %d labels entry %s, want first-16 entry %s", i, id, wantID)
		}
		if seen[replies[i].ID] {
			t.Fatalf("entry %s warned twice", replies[i].ID)
		}
		seen[replies[i].ID] = true
		if replies[i].Text != longMulti {
			t.Fatalf("reply %s was rewritten", replies[i].ID)
		}
	}
}

func TestReplyStructurePersistedDBReloadKeepsTextAndDoesNotRewarn(t *testing.T) {
	body := strings.Repeat("word ", 120) + "\n\n- one\n- two"
	dir := t.TempDir()
	makeLegacyBoard(t, dir, boardDBFixture())
	board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	out, problems, committed, err := board.Apply(replyXML("", body), testEnv(), nil)
	if err != nil || !committed || len(problems) > 0 {
		t.Fatalf("BoardDB.Apply = committed %v problems %v err %v", committed, problems, err)
	}
	if got := rwReplyWarningsOf(out); len(got) != 1 {
		t.Fatalf("reply warnings = %v, want 1", got)
	}
	replies := rwReplyEntriesOf(t, board.State(), "a")
	if len(replies) != 1 || replies[0].Text != body {
		t.Fatalf("stored replies = %+v, want body unchanged %q", replies, body)
	}
	id := replies[0].ID
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	reloaded := rwFindEntry(t, reopened.State(), "a", id)
	if reloaded.Text != body || !reloaded.IsReply() {
		t.Fatalf("reloaded entry = %+v, want reply text unchanged %q", reloaded, body)
	}
	out, problems, committed, err = reopened.Apply(logXML("a", "after reload"), testEnv(), nil)
	if err != nil || !committed || len(problems) > 0 {
		t.Fatalf("post-reload Apply = committed %v problems %v err %v", committed, problems, err)
	}
	if got := rwReplyWarningsOf(out); len(got) != 0 {
		t.Fatalf("reloaded history re-warned on unrelated update: %v", got)
	}
}
