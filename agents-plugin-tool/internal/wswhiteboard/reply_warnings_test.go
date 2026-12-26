package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
)

func rwWarnings(out Outcome) []string {
	var got []string
	for _, w := range out.Warnings {
		if strings.Contains(w, ": wb:reply:") {
			got = append(got, w)
		}
	}
	return got
}

func rwReplies(t *testing.T, st *State, topic string) []Entry {
	t.Helper()
	var got []Entry
	for _, e := range entries(t, st, topic) {
		if e.IsReply() {
			got = append(got, e)
		}
	}
	return got
}

func rwLabel(t *testing.T, warning, topic, id string) {
	t.Helper()
	if want := fmt.Sprintf("topic %s entry %s: wb:reply:", topic, id); !strings.HasPrefix(warning, want) {
		t.Fatalf("warning %q, want label prefix %q", warning, want)
	}
}

func TestReplyStructureWarningsDirect(t *testing.T) {
	long := strings.Repeat("word ", 120) + "\n\n- one\n- two"
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"empty", "", 0},
		{"short paragraph", "Short direct answer.", 0},
		{"inline formatting", "A **brief** answer with `code` and a [link](https://example.com).", 0},
		{"soft-wrapped paragraph", "first line\nsecond line of the same paragraph", 0},
		{"list-like code span", "`- not a list`", 0},
		{"brief reply citing wref", `See <ws:wref p="p1"/> for the detail.`, 0},
		{"multi-paragraph", "First paragraph.\n\nSecond paragraph.", 1},
		{"bullet list", "- one\n- two\n- three", 1},
		{"ordered list", "1. one\n2. two", 1},
		{"blockquote", "> quoted answer", 1},
		{"fenced code block", "```\nfmt.Println(1)\n```", 1},
		{"ascii 450 runes", strings.Repeat("a", 450), 0},
		{"ascii 451 runes", strings.Repeat("a", 451), 1},
		{"korean 450 runes", strings.Repeat("한", 450), 0},
		{"korean 451 runes", strings.Repeat("한", 451), 1},
		{"trimmed outer whitespace at ceiling", " \t" + strings.Repeat("a", 450) + "  ", 0},
		{"trimmed outer whitespace over ceiling", "  " + strings.Repeat("a", 451) + " \t", 1},
		{"newline trimmed at ceiling", "\n\n" + strings.Repeat("a", 450) + "\n\n", 0},
		{"markdown source 450 runes", "**" + strings.Repeat("a", 446) + "**", 0},
		{"markdown source 452 runes", "**" + strings.Repeat("a", 448) + "**", 1},
		{"multibyte markdown source 453 runes", "**" + strings.Repeat("한", 449) + "**", 1}, // 449 + 4 markers
		{"long multi-reason body", long, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := replyStructureWarnings(tc.body); len(got) != tc.want {
				t.Fatalf("replyStructureWarnings(%q) = %v, want %d warning(s)", tc.body, got, tc.want)
			}
		})
	}
}

func TestReplyStructureApply(t *testing.T) {
	blocky := strings.Repeat("word ", 120) + "\n\n- one\n- two\n\n> quote"
	for _, tc := range []struct {
		name, cmd, topic, text, kind string
		want                         int
	}{
		{"short reply", replyXML("", "Short direct answer."), "a", "Short direct answer.", "reply", 0},
		{"brief reply citing wref", replyXML("", `See <ws:wref p="p1"/> for the detail.`), "a", `See <ws:wref p="p1"/> for the detail.`, "reply", 0},
		{"exactly 450 runes", replyXML("", strings.Repeat("a", 450)), "a", strings.Repeat("a", 450), "reply", 0},
		{"451 korean runes", replyXML("", strings.Repeat("한", 451)), "a", strings.Repeat("한", 451), "reply", 1},
		{"multi-paragraph reply", replyXML("", "First paragraph.\n\nSecond paragraph."), "a", "First paragraph.\n\nSecond paragraph.", "reply", 1},
		{"bullet list reply", replyXML("", "- one\n- two\n- three"), "a", "- one\n- two\n- three", "reply", 1},
		{"blockquote reply", replyXML("", "> quoted answer\n\nSupporting sentence."), "a", "> quoted answer\n\nSupporting sentence.", "reply", 1},
		{"fenced code reply", replyXML("", "```go\nfmt.Println(1)\n```"), "a", "```go\nfmt.Println(1)\n```", "reply", 1},
		{"long multi-reason reply", replyXML("", strings.Repeat("word ", 120)+"\n\n- one\n- two"), "a", strings.Repeat("word ", 120) + "\n\n- one\n- two", "reply", 1},
		{"structured panel", panelXML("a", "Recap", blocky) + recapGroupXML("a", "r"), "a", blocky, "panel", 0},
		{"long inline log", logXML("a", "**status** "+strings.Repeat("a", 600)), "a", "**status** " + strings.Repeat("a", 600), "log", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &State{}
			out := mustApply(t, st, tc.cmd)
			got := rwWarnings(out)
			if len(got) != tc.want {
				t.Fatalf("reply warnings = %v, want %d", got, tc.want)
			}
			if tc.want == 0 && len(out.Warnings) != 0 {
				t.Fatalf("warnings = %v, want none", out.Warnings)
			}
			var stored Entry
			for _, e := range entries(t, st, tc.topic) {
				if tc.kind == "reply" && e.IsReply() || tc.kind == "panel" && e.Kind == EntryPanel || tc.kind == "log" && e.IsLog() {
					stored = e
				}
			}
			if stored.ID == "" || stored.Text != tc.text {
				t.Fatalf("stored entry = %+v, want text %q unchanged", stored, tc.text)
			}
			if tc.want == 1 {
				rwLabel(t, got[0], tc.topic, stored.ID)
				for _, token := range []string{"accepted", "do not resend", "<wb:panel>", "<wb:reply>", `<ws:wref p="..."/>`} {
					if !strings.Contains(got[0], token) {
						t.Fatalf("warning %q lacks %q", got[0], token)
					}
				}
			}
		})
	}
	// Block Markdown logs stay refused; they never reach the advisory.
	refused(t, &State{}, logXML("a", "- one\n- two"))
}

func TestReplyStructureChangedWarnings(t *testing.T) {
	offending := strings.Repeat("a", 451)
	blocky := offending + "\n\n- bullet"
	reply := func(id, text string) Entry {
		return Entry{ID: id, Kind: EntryAgent, Role: EntryRoleReply, Text: text}
	}
	t.Run("non-replies ignored, offending replies labelled in topic order", func(t *testing.T) {
		after := &State{Topics: []TopicDoc{
			{Name: "a", Entries: []Entry{
				{ID: "e1", Kind: EntryPanel, PanelID: "p1", Recap: "r", Text: blocky},
				{ID: "e2", Kind: EntryAgent, Text: blocky},
				{ID: "e3", Kind: EntrySystem, Text: blocky},
				reply("e4", "short"),
				reply("e5", blocky),
			}},
			{Name: "b", Entries: []Entry{reply("e6", "one\n\ntwo")}},
		}}
		got := changedReplyWarnings(&State{EntrySeq: 0}, after)
		if len(got) != 2 {
			t.Fatalf("changedReplyWarnings = %v, want e5 and e6 only", got)
		}
		rwLabel(t, got[0], "a", "e5")
		rwLabel(t, got[1], "b", "e6")
	})
	t.Run("independent cap of sixteen in forward order", func(t *testing.T) {
		var topic TopicDoc
		topic.Name = "a"
		for i := 1; i <= 20; i++ {
			topic.Entries = append(topic.Entries, reply(fmt.Sprintf("e%d", i), blocky))
		}
		got := changedReplyWarnings(&State{EntrySeq: 0}, &State{Topics: []TopicDoc{topic}})
		if len(got) != 16 {
			t.Fatalf("warnings = %v, want exactly 16", got)
		}
		for i, w := range got {
			rwLabel(t, w, "a", fmt.Sprintf("e%d", i+1))
		}
	})
	t.Run("pre-existing replies do not re-warn", func(t *testing.T) {
		before := &State{EntrySeq: 1, Topics: []TopicDoc{{Name: "a", Entries: []Entry{reply("e1", offending)}}}}
		after := &State{EntrySeq: 3, Topics: []TopicDoc{{Name: "a", Entries: []Entry{
			reply("e1", offending),
			reply("e2", "short follow-up"),
			{ID: "e3", Kind: EntryAgent, Text: "- not a reply\n\n- blocky log text"},
		}}}}
		if got := changedReplyWarnings(before, after); len(got) != 0 {
			t.Fatalf("unrelated update re-warned history: %v", got)
		}
	})
	t.Run("nil after state", func(t *testing.T) {
		if got := changedReplyWarnings(&State{}, nil); len(got) != 0 {
			t.Fatalf("nil after = %v", got)
		}
	})
}

func TestReplyStructureLaterAppliesDoNotRewarn(t *testing.T) {
	st := &State{}
	if got := rwWarnings(mustApply(t, st, replyXML("", strings.Repeat("a", 451)))); len(got) != 1 {
		t.Fatalf("first Apply reply warnings = %v, want 1", got)
	}
	for _, cmd := range []string{logXML("a", "status update"), replyXML("", "short follow-up")} {
		if got := rwWarnings(mustApply(t, st, cmd)); len(got) != 0 {
			t.Fatalf("later Apply re-warned accepted reply: %v", got)
		}
	}
}

func TestStemAdoptsLongReplyWithoutRewarningHistory(t *testing.T) {
	oldBody := strings.Repeat("a", 451)
	setup := func(t *testing.T) (*State, string) {
		t.Helper()
		st := &State{}
		mustApply(t, st, `<wb:topic name="Long old title"><wb:reply>`+oldBody+`</wb:reply></wb:topic>`)
		replies := rwReplies(t, st, "Long old title")
		if len(replies) != 1 || replies[0].ID != "e1" || st.EntrySeq < 1 {
			t.Fatalf("setup replies = %+v, EntrySeq %d", replies, st.EntrySeq)
		}
		return st, replies[0].ID
	}
	t.Run("adoption alone warns nothing", func(t *testing.T) {
		st, oldID := setup(t)
		out := mustApply(t, st, `<wb:topic name="old" label="Long old title"/>`)
		if got := rwWarnings(out); len(got) != 0 {
			t.Fatalf("adoption alone re-warned history: %v", got)
		}
		if st.Labels["old"] != "Long old title" {
			t.Fatalf("labels = %v, want adoption under old", st.Labels)
		}
		replies := rwReplies(t, st, "old")
		if len(replies) != 1 || replies[0].ID != oldID || replies[0].Text != oldBody {
			t.Fatalf("adopted replies = %+v, want history retained under old", replies)
		}
	})
	t.Run("adoption with a new long reply warns only for it under the stem", func(t *testing.T) {
		st, oldID := setup(t)
		newBody := strings.Repeat("b", 451)
		out := mustApply(t, st, `<wb:topic name="old" label="Long old title"><wb:reply>`+newBody+`</wb:reply></wb:topic>`)
		got := rwWarnings(out)
		if len(got) != 1 {
			t.Fatalf("reply warnings = %v, want only the new reply", got)
		}
		replies := rwReplies(t, st, "old")
		if len(replies) != 2 || replies[0].ID != oldID || replies[0].Text != oldBody || replies[1].Text != newBody {
			t.Fatalf("replies = %+v, want old history plus new reply unchanged", replies)
		}
		rwLabel(t, got[0], "old", replies[1].ID)
		if strings.Contains(got[0], " entry "+oldID+":") {
			t.Fatalf("warning %q re-warns adopted history %s", got[0], oldID)
		}
	})
}

func TestReplyStructureWarningsNotStarvedByViewWarningsInOneApply(t *testing.T) {
	var commands strings.Builder
	view := "<wb:raw><ws:view><v:mermaid>flowchart TD\nA[f(x)]</v:mermaid></ws:view></wb:raw>"
	for range 20 {
		commands.WriteString(panelXML("diagrams", "bad diagram", view))
	}
	long := strings.Repeat("word ", 120) + "\n\n- one\n- two"
	commands.WriteString(`<wb:topic name="a">`)
	for range 20 {
		commands.WriteString("<wb:reply>" + long + "</wb:reply>")
	}
	commands.WriteString(`</wb:topic>`)
	commands.WriteString(recapGroupXML("diagrams", "r"))

	st := &State{}
	out := mustApply(t, st, commands.String())
	replyWarnings := rwWarnings(out)
	if len(replyWarnings) != 16 || len(out.Warnings) != 32 {
		t.Fatalf("warnings: reply %d total %d, want independent 16+16 (%v)", len(replyWarnings), len(out.Warnings), out.Warnings)
	}
	replies := rwReplies(t, st, "a")
	if len(replies) != 20 {
		t.Fatalf("accepted replies = %d, want 20 stored unchanged", len(replies))
	}
	for i, w := range replyWarnings {
		rwLabel(t, w, "a", replies[i].ID)
		if replies[i].Text != long {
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
	if got := rwWarnings(out); len(got) != 1 {
		t.Fatalf("reply warnings = %v, want 1", got)
	}
	replies := rwReplies(t, board.State(), "a")
	if len(replies) != 1 || replies[0].Text != body {
		t.Fatalf("stored replies = %+v, want body unchanged %q", replies, body)
	}
	id := replies[0].ID
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	var reloaded Entry
	for _, e := range entries(t, reopened.State(), "a") {
		if e.ID == id {
			reloaded = e
		}
	}
	if reloaded.Text != body || !reloaded.IsReply() {
		t.Fatalf("reloaded entry = %+v, want reply text unchanged %q", reloaded, body)
	}
	out, problems, committed, err = reopened.Apply(logXML("a", "after reload"), testEnv(), nil)
	if err != nil || !committed || len(problems) > 0 {
		t.Fatalf("post-reload Apply = committed %v problems %v err %v", committed, problems, err)
	}
	if got := rwWarnings(out); len(got) != 0 {
		t.Fatalf("reloaded history re-warned on unrelated update: %v", got)
	}
}
