package werk

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// werkLosslessProse returns authored prose of at least n bytes whose tail
// differs from its head, so any prefix cut is detectable.
func werkLosslessProse(tag string, n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(tag + " decision anchor internal/pkg/file.go:42 결정 ")
	}
	b.WriteString("END-" + tag)
	return b.String()
}

func werkReplyResponse(text string) *Response {
	return &Response{Output: []json.RawMessage{json.RawMessage(msgItem(text))}}
}

func TestReadCompactProseAcceptsLongReplyAndRejectsAboveCeiling(t *testing.T) {
	t.Parallel()
	fields := wscompact.ProseFields()
	want := make([]string, len(fields))
	object := map[string]string{}
	for i, f := range fields {
		want[i] = werkLosslessProse(f.Key, 6<<10)
		object[f.Key] = want[i]
	}
	raw, _ := json.Marshal(object)
	if len(raw) <= 32<<10 {
		t.Fatalf("fixture must exceed the former 32 KiB reply cap: %d", len(raw))
	}
	prose, err := readCompactProse(werkReplyResponse(string(raw)), nil, []string{"fixture-secret-value"})
	if err != nil {
		t.Fatalf("reply of %d bytes rejected: %v", len(raw), err)
	}
	if !reflect.DeepEqual(prose, want) {
		t.Fatal("readCompactProse changed authored prose")
	}

	// A >2 KiB field merges over long prior prose without cutting either side.
	prior := &wscompact.LeadSummary{Prose: make([]string, len(fields))}
	for i := range prior.Prose {
		prior.Prose[i] = werkLosslessProse("prior", 20<<10)
	}
	next := werkLosslessProse("next", 3<<10)
	delta, _ := json.Marshal(map[string]string{"next_step": next})
	prose, err = readCompactProse(werkReplyResponse(string(delta)), prior, nil)
	if err != nil || prose[4] != next || prose[0] != prior.Prose[0] || prose[6] != prior.Prose[6] {
		t.Fatalf("delta merge cut prose: err=%v", err)
	}

	huge, _ := json.Marshal(map[string]string{"current_work": strings.Repeat("y", wscompact.MaxLeadSummaryBytes)})
	if prose, err := readCompactProse(werkReplyResponse(string(huge)), nil, nil); err == nil || prose != nil {
		t.Fatalf("reply above the %d byte ceiling accepted", wscompact.MaxLeadSummaryBytes)
	}
}

func TestFormatPriorProseJSONCarriesLongPriorWhole(t *testing.T) {
	t.Parallel()
	prior := &wscompact.LeadSummary{Prose: make([]string, len(wscompact.ProseFields()))}
	for i, f := range wscompact.ProseFields() {
		prior.Prose[i] = werkLosslessProse(f.Key, 5<<10)
	}
	prior.Prose[0] = "token fixture-secret-value " + prior.Prose[0]
	out := formatPriorProseJSON(prior, []string{"fixture-secret-value"})
	if len(out) <= 16<<10 {
		t.Fatalf("fixture must exceed the former 16 KiB cut: %d", len(out))
	}
	var snap wscompact.SummarySnapshot
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatalf("prior summary JSON invalid (%d bytes): %v", len(out), err)
	}
	got := snap.Summary()
	for i := range prior.Prose {
		want := wscompact.Scrub(prior.Prose[i], "fixture-secret-value")
		if got.Prose[i] != want {
			t.Fatalf("prior field %d changed: %d vs %d bytes", i, len(got.Prose[i]), len(want))
		}
	}
	if strings.Contains(out, "fixture-secret-value") {
		t.Fatal("prior summary leaked a secret")
	}
}

// readSegment reads whole lines (os.ReadFile + newline split), so a
// near-1 MiB checkpoint must reload intact after reopening the store.
func TestCheckpointNearOneMiBReloadsIntact(t *testing.T) {
	t.Parallel()
	dir, session := t.TempDir(), NewSessionID()
	prose := make([]string, len(wscompact.ProseFields()))
	for i, f := range wscompact.ProseFields() {
		prose[i] = werkLosslessProse(f.Key, 140<<10)
	}
	structured := wscompact.SnapshotFromSummary(&wscompact.LeadSummary{Prose: prose, Paths: []string{"a.md"}})
	cp := checkpointLine{
		K: "checkpoint", ID: NewSessionID(), At: 1, Sequence: 1,
		Summary:           wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Prose: prose}),
		StructuredSummary: structured,
	}
	if len(cp.Summary) < 900<<10 {
		t.Fatalf("fixture must be near 1 MiB: %d", len(cp.Summary))
	}
	store, _, err := OpenStore(dir, session, nil)
	must(t, err)
	must(t, store.appendBarrier(cp))
	must(t, store.Close())

	reopened, _, err := OpenStore(dir, session, nil)
	must(t, err)
	defer reopened.Close()
	got := reopened.checkpointLine()
	if got == nil || got.Summary != cp.Summary || !reflect.DeepEqual(got.StructuredSummary, structured) {
		t.Fatal("reopened store lost or changed the checkpoint")
	}
	var archive compactArchive
	prior, _, err := reopened.replayCompaction(&archive)
	must(t, err)
	if prior == nil || prior.Summary != cp.Summary || !reflect.DeepEqual(prior.StructuredSummary.Summary().Prose, prose) {
		t.Fatal("replayCompaction lost or changed the checkpoint")
	}
}

func TestProseInstructionsDetailedContinuity(t *testing.T) {
	t.Parallel()
	fields := wscompact.ProseFields()
	for _, lead := range []bool{false, true} {
		got := proseInstructions(lead)
		for _, banned := range []string{"2,048", "2048", "32,768", "32768", "briefly"} {
			if strings.Contains(strings.ToLower(got), banned) {
				t.Fatalf("proseInstructions(lead=%v) contains banned brevity/cap token %q: %s", lead, banned, got)
			}
		}
		for _, want := range []string{
			"incremental delta merge",
			"detailed, thorough continuity prose",
			"exact file paths",
			"symbol anchors",
			"commit hashes",
			"ticket stems",
			"agent IDs",
			"settled decisions with their rationale",
			"verification status",
			"Write every summary field strictly in English regardless of transcript language; keep non-English text only for short exact quotes of the user's verbatim input embedded in otherwise-English prose.",
			"Omit credentials and raw tool output.",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("proseInstructions(lead=%v) missing %q: %s", lead, want, got)
			}
		}
		for _, f := range fields {
			if !strings.Contains(got, f.Key) {
				t.Fatalf("proseInstructions(lead=%v) missing field %q: %s", lead, f.Key, got)
			}
		}
	}
}
