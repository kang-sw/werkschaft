package wsdashboard

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkBoardAuditCurrent(b *testing.B) {
	proposals := make([]BoardAuditProposal, 0, 12)
	for i := 0; i < 12; i++ {
		proposals = append(proposals, BoardAuditProposal{
			Topic:           "synthetic-plan",
			Kind:            "stale_item",
			ItemID:          40 + i,
			EvidenceEntries: []string{fmt.Sprintf("e%d", i+1), fmt.Sprintf("e%d", i+20)},
			Reason:          "A later folded history entry supplies durable evidence for this item.",
			SuggestedAction: "Review the evidence and settle the synthetic item.",
		})
	}
	hub := &boardAuditHub{}
	hub.mu.Lock()
	record := hub.recordLocked("synthetic-reply")
	record.state = BoardAuditState{
		RID:         "synthetic-reply",
		Status:      "proposals",
		Topic:       "synthetic-plan",
		StartedAt:   "2026-12-31T08:00:00Z",
		CompletedAt: "2026-12-31T08:00:04Z",
		Summary:     strings.Repeat("A realistic audit summary retains a non-empty current state. ", 8),
		Proposals:   proposals,
	}
	record.changedLocked()
	hub.mu.Unlock()
	b.ReportAllocs()
	b.ResetTimer()
	var payload []byte
	for i := 0; i < b.N; i++ {
		_, payload, _ = hub.current("synthetic-reply")
	}
	b.StopTimer()
	if len(payload) == 0 {
		b.Fatal("empty board audit payload")
	}
}
