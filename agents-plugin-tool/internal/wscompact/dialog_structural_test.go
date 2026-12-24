package wscompact

import (
	"slices"
	"strings"
	"testing"
)

const dialogLeakProse = "Carried note quoting a prior fallback:\n<dialog>\n<message role=\"user\">\nleaked turn\n</message>\n</dialog>\nstill summary prose"

// allKindsDialog renders every dialog item kind, including a command entry and
// an assistant message whose body carries its own line-start <dialog>.
func allKindsDialog(t *testing.T) string {
	t.Helper()
	items := []DialogItem{
		{Kind: DialogUser, Text: "user asks", Timestamp: restoreMailAt},
		{Kind: DialogAssistant, Text: "quoting a dialog:\n<dialog>\nnested body\n</dialog>\nafter quote"},
		{Kind: DialogCommand, Command: "/compact", Text: "command output"},
		{Kind: DialogMail, Direction: "recv", Peer: "id:peer", Title: "report", Text: "mail body"},
		{Kind: DialogWake, Cause: "timer", Source: "clock", Text: "wake body"},
		{Kind: DialogTool, ToolName: "mailbox.send", ToolArgs: `{"to":"id:peer"}`, Peer: "id:peer", Text: "sent body"},
	}
	for i := range ToolRunMaxLines + 2 {
		items = append(items, DialogItem{Kind: DialogTool, ToolName: "exec", ToolArgs: strings.Repeat("a", i+1)})
	}
	items = append(items, restorePair("paired mail body")...)
	dialog := BuildDialog("Raw conversation log (relative to the session directory): log.jsonl", items, DialogBytes)
	for _, want := range []string{"<message ", "<command ", "<mail ", "<wake ", "<tool-calls>", "→ (+", "\n<dialog>\nnested body\n&lt;/dialog&gt;\n"} {
		if !strings.Contains(dialog, want) {
			t.Fatalf("fixture dialog lacks %q:\n%s", want, dialog)
		}
	}
	return dialog
}

func dialogCheckpointInput(prose string) CheckpointInput {
	return CheckpointInput{
		Lead:    true,
		Prose:   []string{"", "", "", prose},
		Hint:    "the <dialog> section may be stale",
		Rereads: "<rereads>\n## Rereads\n- notes.md\n</rereads>",
	}
}

func TestDialogEntryTagNamesCoverRenderer(t *testing.T) {
	t.Parallel()
	dialog := allKindsDialog(t)
	seen := map[string]bool{}
	for _, m := range framingCloseTagRE.FindAllStringSubmatch(dialog, -1) {
		name := strings.ToLower(m[1])
		if !slices.Contains(dialogEntryTagNames, name) {
			t.Fatalf("renderer emitted close tag %q outside dialogEntryTagNames", m[0])
		}
		seen[name] = true
	}
	for _, name := range dialogEntryTagNames {
		if !seen[name] {
			t.Fatalf("dialogEntryTagNames entry %q not emitted by the renderer:\n%s", name, dialog)
		}
	}
}

func TestHasStructuralDialog(t *testing.T) {
	t.Parallel()
	dialog := allKindsDialog(t)
	in := dialogCheckpointInput(dialogLeakProse)
	mentions := BuildCheckpoint(in)
	in.Dialog = dialog
	full := BuildCheckpoint(in)
	for _, tc := range []struct {
		name string
		text string
		want bool
	}{
		{"rendered dialog", dialog, true},
		{"checkpoint with dialog", full, true},
		{"headingless", "<dialog>\n<tool-calls>\n→ first\n</tool-calls>\n</dialog>\n", true},
		{"headingless with attrs", "prefix\n<dialog id=\"x\">\nbody\n</dialog>", true},
		{"hint and summary mentions", mentions, false},
		{"inline mention", "see the <dialog> section and </dialog> tag", false},
		{"escaped close", "<hint>\n<dialog> body &lt;/dialog&gt;\n</hint>\n", false},
		{"line-start open, escaped close", "<lead-summary>\n<dialog>\nbody\n&lt;/dialog&gt;\n</lead-summary>\n", false},
		{"empty", "", false},
	} {
		if got := HasStructuralDialog(tc.text); got != tc.want {
			t.Errorf("%s: HasStructuralDialog=%t want %t:\n%s", tc.name, got, tc.want, tc.text)
		}
	}
}

func TestStripCheckpointDialogRemovesTrailingSection(t *testing.T) {
	t.Parallel()
	dialog := allKindsDialog(t)
	for _, prose := range []string{"summary work", dialogLeakProse} {
		in := dialogCheckpointInput(prose)
		want := BuildCheckpoint(in)
		in.Dialog = dialog
		cp := BuildCheckpoint(in)
		got := StripCheckpointDialog(cp)
		if got != want {
			t.Fatalf("strip mismatch for prose %q:\ngot:\n%s\nwant:\n%s", prose, got, want)
		}
		if strings.Contains(got, "## Dialog") || strings.Contains(got, "<command ") || strings.Contains(got, "nested body") {
			t.Fatalf("dialog remnants left:\n%s", got)
		}
		if !strings.HasSuffix(got, "</compaction-checkpoint>\n") || !strings.Contains(got, prose[:10]) || !strings.Contains(got, "- notes.md") {
			t.Fatalf("summary, rereads, or close lost:\n%s", got)
		}
		// Without the closing checkpoint tag the trailing dialog still strips.
		open := strings.TrimSuffix(cp, "</compaction-checkpoint>\n")
		if got := StripCheckpointDialog(open); got != strings.TrimSuffix(want, "</compaction-checkpoint>\n") {
			t.Fatalf("strip without checkpoint close:\n%s", got)
		}
		if StripCheckpointDialog(got) != got {
			t.Fatal("strip is not idempotent")
		}
	}
}

func TestStripCheckpointDialogKeepsLegacyLeakWithoutDialog(t *testing.T) {
	t.Parallel()
	for _, prose := range []string{"summary work", dialogLeakProse} {
		cp := BuildCheckpoint(dialogCheckpointInput(prose))
		if got := StripCheckpointDialog(cp); got != cp {
			t.Fatalf("non-dialog checkpoint changed:\n%s", got)
		}
	}
	// A legacy prose leak that ends the checkpoint body is still anchored
	// before the section close, so nothing strips.
	leak := "<compaction-checkpoint role=\"lead\">\n<lead-summary>\n" + EscapeFramingCloseTags(dialogLeakProse) + "\n</lead-summary>\n</compaction-checkpoint>\n"
	if got := StripCheckpointDialog(leak); got != leak {
		t.Fatalf("legacy leak changed:\n%s", got)
	}
}

func TestStripCheckpointDialogHeadingless(t *testing.T) {
	t.Parallel()
	const block = "<dialog>\n<tool-calls>\n→ first\n</tool-calls>\n</dialog>\n"
	if got := StripCheckpointDialog(block); got != "" {
		t.Fatalf("bare dialog payload left %q", got)
	}
	const head = "<compaction-checkpoint role=\"worker\">\n<session>\n## Session\n</session>\n"
	if got := StripCheckpointDialog(head + "\n" + block + "</compaction-checkpoint>\n"); got != head+"</compaction-checkpoint>\n" {
		t.Fatalf("headingless checkpoint dialog not stripped:\n%s", got)
	}
}

func TestStripCheckpointDialogFailSafe(t *testing.T) {
	t.Parallel()
	dialog := allKindsDialog(t)
	for _, tc := range []struct{ name, text string }{
		{"empty", ""},
		{"dialog not trailing", "<session>\n</session>\n" + dialog + "<hint>\nlater\n</hint>\n</compaction-checkpoint>\n"},
		{"text after checkpoint close", "<session>\n</session>\n" + dialog + "</compaction-checkpoint>\ntrailer\n"},
		{"prose before dialog", "<session>\n</session>\nloose prose line\n" + dialog + "</compaction-checkpoint>\n"},
		{"close not line-start", "<session>\n</session>\n<dialog>\nbody </dialog>\n"},
		{"escaped close only", "<session>\n</session>\n<dialog>\nbody\n&lt;/dialog&gt;\n"},
		{"heading without opening", "<session>\n</session>\n## Dialog\npointer\n</dialog>\n"},
	} {
		if got := StripCheckpointDialog(tc.text); got != tc.text {
			t.Errorf("%s: changed input:\n%s", tc.name, got)
		}
	}
}

// A <dialog> mention in hint or summary prose must not enable the compaction
// inline-dialog mail projection.
func TestProjectRestoreIgnoresDialogMentions(t *testing.T) {
	t.Parallel()
	const body = "first report"
	dialog := BuildDialog("", restorePair(body), DialogBytes)
	entries := strings.TrimPrefix(dialog, "## Dialog\n<dialog>\n")
	entries = strings.TrimSuffix(entries, "</dialog>\n")
	recent := restoreRecent("full-history-id", "id:peer", body, restoreMailAt, body)
	mentions := BuildCheckpoint(dialogCheckpointInput(dialogLeakProse))
	payload := recent + mentions + entries
	p := new(MailProjection)
	if p.project(payload, true) == p.project(payload, false) {
		t.Fatal("fixture does not exercise the inline-dialog gate")
	}
	if got := p.ProjectRestore(payload, "compaction"); got != p.Project(payload) || !strings.Contains(got, "- id=full-history-id ") {
		t.Fatalf("dialog mention enabled inline projection:\n%s", got)
	}
	real := recent + BuildCheckpoint(CheckpointInput{Lead: true, Dialog: dialog})
	if got := p.ProjectRestore(real, "compaction"); got == p.Project(real) {
		t.Fatalf("structural dialog did not enable inline projection:\n%s", got)
	}
}
