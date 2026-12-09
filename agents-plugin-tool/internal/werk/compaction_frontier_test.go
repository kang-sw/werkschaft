package werk

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestWerkJournalFrontierTranscriptEquivalence(t *testing.T) {
	secret := strings.Repeat("private-session-", 800)
	archive := compactArchive{secrets: []string{secret, "journal-session-key"}}
	var full []wscompact.ToolEvidence
	archive.observe(userItem("current dialog"))
	// Exceed transcript admission while fitting the replay frontier. Outputs
	// include secrets spanning the head/tail cut, escaped UTF-8 and media.
	for i := 0; i < 120; i++ {
		id := fmt.Sprint(i)
		args := `{"path":"` + secret + strings.Repeat("x", 900) + `"}`
		body := "Bearer recognized-private journal-session-key " + strings.Repeat("a", 4050) + secret + strings.Repeat("한글\"\n", 3000) + " tail"
		binary := false
		if i%8 == 0 {
			body = `[{"type":"image","data":"private-image"}]`
			binary = true
		}
		archive.observe(json.RawMessage(callOf(id, "read_file", args)))
		full = append(full, wscompact.ToolEvidence{Kind: wscompact.ToolEvidenceCall, ID: fmt.Sprintf("journal-%d", archive.order), Seq: archive.order, CallID: id, Tool: "read_file", Body: args})
		archive.observe(functionOutputItem(id, body))
		full = append(full, wscompact.ToolEvidence{Kind: wscompact.ToolEvidenceResult, ID: fmt.Sprintf("journal-%d", archive.order), Seq: archive.order, CallID: id, Body: body, Binary: binary})
	}
	actual := archive.transcript("journal")
	want := wscompact.BuildTranscript(wscompact.TranscriptInput{Dialog: archive.items, Secrets: archive.secrets, SharedOrder: true, Tools: wscompact.ToolEvidenceSet{Records: full}})
	for _, p := range append([]int{100}, wscompact.ShedPercents...) {
		if actual.Stream(p) != want.Stream(p) {
			t.Fatalf("journal changed bounded selection at %d%%", p)
		}
	}
	for _, ev := range archive.tools.Set().Records {
		if len(ev.Body) > wscompact.ToolBodyPerOutputBytes || strings.Contains(ev.Body, "private-session-") || strings.Contains(ev.Body, "recognized-private") || strings.Contains(ev.Body, "private-image") {
			t.Fatal("journal retained raw secret, media or unbounded body")
		}
	}
}

func TestWerkJournalFrontierCheckpointWindows(t *testing.T) {
	store, _, err := OpenStore(t.TempDir(), NewSessionID(), nil)
	must(t, err)
	defer store.Close()
	// Historical windows overflow the frontier, then the final window contains
	// an orphan from a previous cut and one fresh pair. No earlier tool survives.
	for cut := 1; cut <= 3; cut++ {
		for i := 0; i < wscompact.EvidenceRecentCap+20; i++ {
			id := fmt.Sprintf("old-%d-%d", cut, i)
			must(t, store.Append(json.RawMessage(callOf(id, "read_file", `{}`))))
			must(t, store.Append(functionOutputItem(id, strings.Repeat("old-output", 1100))))
		}
		must(t, store.appendBarrier(checkpointLine{K: "checkpoint", ID: NewSessionID(), Sequence: uint64(cut), Summary: "prior"}))
	}
	must(t, store.Append(functionOutputItem("old-3-0", "fresh orphan")))
	must(t, store.Append(json.RawMessage(callOf("new", "read_file", `{}`))))
	must(t, store.Append(functionOutputItem("new", "fresh result")))
	var archive compactArchive
	prior, pointer, err := store.replayCompaction(&archive)
	must(t, err)
	if prior == nil || prior.Sequence != 3 || archive.tools.Len() != 3 {
		t.Fatalf("checkpoint frontier not reset: prior=%+v len=%d", prior, archive.tools.Len())
	}
	text := archive.transcript(pointer).Stream(100)
	if strings.Contains(text, "old-output") || strings.Contains(text, `"type":"tool_call","id":"journal-1"`) {
		t.Fatal("earlier window accumulated")
	}
	rows := compactEvidenceRecords(t, text)
	if len(rows) != 3 || !rows[0].Orphan || rows[2].Orphan || rows[2].Tool != "read_file" {
		t.Fatalf("post-cut pairing changed: %+v", rows)
	}
	first := text
	var again compactArchive
	_, _, err = store.replayCompaction(&again)
	must(t, err)
	if again.transcript(pointer).Stream(100) != first {
		t.Fatal("replay frontier was nondeterministic")
	}
}
