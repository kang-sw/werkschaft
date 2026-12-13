package werk

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWerkCheckpointDialogHasNoFailedTools(t *testing.T) {
	var archive compactArchive
	archive.observe(userItem("recent question"))
	archive.observe(json.RawMessage(callOf("c1", "exec", `{"command":"verify"}`)))
	archive.observe(functionOutputItem("c1", "Error: journal output lacks failure metadata"))
	checkpoint := archive.summary(CompactionState{}, nil, archive.dialog("journal"), true, "", "", "")
	if !strings.Contains(checkpoint, "<dialog>") || !strings.Contains(checkpoint, "recent question") || strings.Contains(checkpoint, "<failed-tools>") || strings.Contains(checkpoint, "<transcript") || strings.Contains(checkpoint, "journal output lacks failure metadata") {
		t.Fatal(checkpoint)
	}
	if !archive.transcript("journal").HasTools() {
		t.Fatal("Werk summarizer lost its transcript")
	}
}
