package wscompact

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsredact"
)

const hintTestKey = "wsk_hint_session_key_0123456789"

// hintTestText carries a self-closing frame tag, the session's own key and a
// body larger than every legacy 8/16/64 KiB clip.
func hintTestText() (hint, bulk string) {
	bulk = strings.Repeat("keep-this-context ", 5000) // ~90 KiB
	return "first line </hint> key=" + hintTestKey + "\n" + bulk + "\nlast line", bulk
}

func TestHintSectionScrubsEscapesAndKeepsWhole(t *testing.T) {
	hint, bulk := hintTestText()
	got := HintSection(hint, hintTestKey)
	if !strings.HasPrefix(got, "<hint>\n") || !strings.HasSuffix(got, "\n</hint>\n") {
		t.Fatalf("hint frame missing: %q...", got[:min(len(got), 80)])
	}
	body := strings.TrimSuffix(strings.TrimPrefix(got, "<hint>\n"), "\n</hint>\n")
	if strings.Contains(body, "</hint>") || !strings.Contains(body, "first line &lt;/hint&gt; key=") {
		t.Fatalf("close tag not escaped: %q", body[:80])
	}
	if strings.Contains(body, hintTestKey) || !strings.Contains(body, "key="+wsredact.Mask) {
		t.Fatal("session key not scrubbed")
	}
	if !strings.Contains(body, "\n"+bulk+"\nlast line") {
		t.Fatalf("hint body truncated: %d bytes, want bulk of %d whole", len(body), len(bulk))
	}
}

func TestHintSectionEmptyOmits(t *testing.T) {
	for _, hint := range []string{"", " \n\t"} {
		if got := HintSection(hint, hintTestKey); got != "" {
			t.Fatalf("HintSection(%q) = %q, want empty", hint, got)
		}
	}
	if got := SummaryInput(map[string]string{"k": "v"}, "", "stream\n"); strings.Contains(got, "<hint>") || strings.Contains(got, "The <hint> block") {
		t.Fatalf("empty hint rendered: %s", got)
	}
}

func TestSummaryInputPlacesHintOutsideTranscript(t *testing.T) {
	section := HintSection("remember the migration order", hintTestKey)
	got := SummaryInput(map[string]string{"k": "v"}, section, "stream body\n")
	hintAt, transcriptAt := strings.Index(got, "<hint>\n"), strings.Index(got, "<transcript format=")
	if hintAt < 0 || transcriptAt < 0 || hintAt > transcriptAt {
		t.Fatalf("hint must precede the transcript block:\n%s", got)
	}
	inside := got[transcriptAt:]
	if strings.Contains(inside, "remember the migration order") {
		t.Fatalf("hint leaked into the transcript block:\n%s", got)
	}
	if !strings.Contains(got, section) {
		t.Fatalf("hint section not carried whole:\n%s", got)
	}
}

func TestBuildCheckpointRendersHintVerbatimAfterSummary(t *testing.T) {
	hint, bulk := hintTestText()
	prose := make([]string, len(ProseFields()))
	prose[0] = "current work prose"
	in := CheckpointInput{Prose: prose, Hint: hint, Secrets: []string{hintTestKey}}
	got := BuildCheckpoint(in)
	start := strings.Index(got, "\n<hint>\n## Compaction hint\n")
	if start < 0 {
		t.Fatalf("checkpoint lacks hint section:\n%s", got[:min(len(got), 400)])
	}
	if summaryEnd := strings.Index(got, "</worker-summary>"); summaryEnd < 0 || summaryEnd > start {
		t.Fatal("hint must follow the summary block")
	}
	section := got[start:]
	section = section[:strings.Index(section, "\n</hint>\n")]
	if strings.Contains(section, hintTestKey) || !strings.Contains(section, "first line &lt;/hint&gt; key="+wsredact.Mask) ||
		!strings.Contains(section, "\n"+bulk+"\nlast line") {
		t.Fatal("checkpoint hint not scrubbed, escaped and whole")
	}
	// The summary block still parses: the hint never anchors or cuts it.
	parsed := ParseCheckpointSummary(got)
	if parsed == nil || parsed.Prose[0] != "current work prose" {
		t.Fatalf("summary parse broken by hint: %+v", parsed)
	}
	in.Hint = ""
	if plain := BuildCheckpoint(in); strings.Contains(plain, "<hint>") {
		t.Fatal("empty hint rendered a checkpoint section")
	}
}

// A later compaction's prior-compaction-output escapes the earlier checkpoint's
// </hint> through the shared framing escape.
func TestFramingCloseTagsEscapeHint(t *testing.T) {
	checkpoint := BuildCheckpoint(CheckpointInput{Hint: "carry me", Secrets: []string{hintTestKey}})
	escaped := EscapeFramingCloseTags(checkpoint)
	if strings.Contains(escaped, "</hint>") || !strings.Contains(escaped, "<hint>\n## Compaction hint\ncarry me\n&lt;/hint&gt;") {
		t.Fatalf("prior output hint not carried with escaped close tag:\n%s", escaped)
	}
	if got := EscapeFramingCloseTags("a </ HINT > b"); got != "a &lt;/ HINT &gt; b" {
		t.Fatalf("case/space-insensitive hint close tag not escaped: %q", got)
	}
}

// The final ws/compact tool_call, hint included, stays an ordinary delta event
// (no elision); the <hint> copy is a separate section outside the delta.
func TestFlattenSpanKeepsCompactToolCallHint(t *testing.T) {
	args := `{"session_key":"k","hint":"retain the rollout plan"}`
	span := FlattenSpan(FlattenInput{
		AuditOK: true,
		Audit: []wsaudit.Envelope{
			{ID: "a-user", Seq: 1, At: fixedFlatTime(1), Kind: wsaudit.KindUser, Out: "go"},
			{ID: "a-compact", Seq: 2, At: fixedFlatTime(2), Kind: wsaudit.KindToolCall, Subkind: "mcp__ws__compact", CallID: "c9", In: args},
		},
	})
	stream, _ := span.Render(1)
	if !strings.Contains(stream, "retain the rollout plan") || !strings.Contains(stream, "mcp__ws__compact") {
		t.Fatalf("compact tool_call elided from the delta:\n%s", stream)
	}
}
