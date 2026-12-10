package wsagent

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestCompactionRestoreMailDedupAcrossCheckpointDialog(t *testing.T) {
	t.Parallel()
	const body = "single restored mail body 日本語"
	const stamp = "2026-12-09T00:00:00Z"
	h := newLeadHarness(t)
	h.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
		return fmt.Sprintf("<ws-restore cause=\"compaction\">\n<recent-mail>\n- id=history-1 from=id:peer at=%s\n  %s\n</recent-mail>\n</ws-restore>\n", stamp, body), nil
	}
	h.start()
	id, _ := h.runLead("task")
	at, _ := time.Parse(time.RFC3339, stamp)
	dialog := wscompact.BuildDialog("", []wscompact.DialogItem{{
		Kind: wscompact.DialogMail, Timestamp: at, HistoryKey: "history-1.json",
		Direction: "recv", Peer: "id:peer", Text: body,
	}}, wscompact.DialogBytes)
	checkpoint := wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Dialog: dialog})
	var delivered string
	c := h.runner.conv(id)
	c.do(func() { delivered = c.renderPendingNote(compactionRestoreMarker + checkpoint) })
	if strings.Count(delivered, body) != 1 || strings.Count(delivered, "[mail-ref ") != 1 || strings.Count(delivered, "[mail-body ") != 1 {
		t.Fatal("mail body must render once across assembled restore and checkpoint", delivered)
	}
	for _, want := range []string{"<ws-restore", "<recent-mail>", "<compaction-checkpoint", "<dialog>"} {
		if !strings.Contains(delivered, want) {
			t.Fatal("missing "+want, delivered)
		}
	}
}
