package wsagent

import (
	"context"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Empty, available audit adds nothing to the legacy checkpoint. Partial and
// unavailable evidence must retain their marker even when no tools survived.
func recoveryEvidenceTranscript(dialog wscompact.RingDialogResult, tools wscompact.ToolEvidenceSet, key string) *wscompact.Transcript {
	if tools.Status == wscompact.EvidenceAvailable && len(tools.Records) == 0 {
		return nil
	}
	return wscompact.BuildTranscript(wscompact.TranscriptInput{Dialog: dialog.Items, Pointer: "ring", Tools: tools, Secrets: []string{key}})
}

// Snapshot live capture and ring on the actor without holding runner locks.
// A parked or ended conversation has no live pipeline to drain; CurrentWindow
// still flushes the store writer. Handoff must never unpark a conversation.
func (r *Runner) companionHandoffEvidence(id string) (records []wslive.RingRecord, tools wscompact.ToolEvidenceSet) {
	readRing := func() {
		if page, err := wslive.ReadRingPage(wslive.RingDir(wsdashboard.SessionDir(r.opts.Dir, id)), "", wslive.RingHistoryCap); err == nil {
			records = page.Records
		}
	}
	if c := r.resident(id); c != nil && c.do(func() {
		tools = c.captureCompactionEvidence(id)
		readRing()
	}) {
		return records, tools
	}
	ctx, cancel := context.WithTimeout(context.Background(), compactionCaptureDrainBudget)
	defer cancel()
	tools = r.compactionToolEvidence(ctx, id)
	readRing()
	return records, tools
}
