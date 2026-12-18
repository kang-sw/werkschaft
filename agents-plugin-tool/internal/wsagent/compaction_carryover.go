package wsagent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
)

func (r *Runner) auditViewer() AuditViewReader {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	viewer := r.opts.AuditViewer
	sink := r.opts.AuditSink
	r.mu.Unlock()
	if viewer != nil {
		return viewer
	}
	if vr, ok := sink.(AuditViewReader); ok {
		return vr
	}
	return nil
}

// loadPriorCompactionSummary reads only the latest RAW cut. Structured
// metadata takes precedence over the checkpoint text. When the store kept that
// text only as head and tail under its body cap (StoredTrunc.Out), the
// summary is never parsed from the partial text: a warning names the session
// and audit event, and the result is wscompact.CarryoverUnavailableSummary so
// the next checkpoint shows the note instead of an empty or partial summary.
// A carryover note on the prior summary is dropped (seen once, never sticky).
// Unavailable evidence leaves deterministic recovery in control.
func (r *Runner) loadPriorCompactionSummary(ctx context.Context, replyID string) *wscompact.LeadSummary {
	if r == nil || strings.TrimSpace(replyID) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ev, ok, err := r.auditWindow().LatestCompaction(ctx, replyID)
	if err != nil || !ok {
		return nil
	}
	return r.decodePriorCompactionSummary(ev, replyID, false)
}

// decodePriorCompactionSummary applies the single carryover decoding policy to
// one prior compaction event, whether it came from the latest RAW cut or from
// a frozen audit window. historyUnknown marks a frozen window whose prior cut
// may be missing intervening history; the marker is added on a copy so the
// caller's event stays unchanged.
func (r *Runner) decodePriorCompactionSummary(ev wsaudit.Envelope, replyID string, historyUnknown bool) *wscompact.LeadSummary {
	if historyUnknown {
		meta := make(map[string]any, len(ev.Meta)+1)
		for key, value := range ev.Meta {
			meta[key] = value
		}
		meta[wsauditstore.MetaHistoryUnknown] = true
		ev.Meta = meta
	}
	if raw, ok := ev.Meta[wsaudit.MetaCompactionSummary]; ok {
		if summary, ok := wscompact.DecodeCompactionSummaryMeta(raw); ok {
			return wscompact.DropCarryoverUnavailableNote(summary)
		}
	}
	if ev.StoredTrunc != nil && ev.StoredTrunc.Out != nil {
		if r != nil {
			if log := r.opts.Log; log != nil {
				fmt.Fprintf(log, "agent %s: warning: compaction carryover unavailable: checkpoint audit event %s was stored as head and tail (%d of %d bytes) under the audit body cap; its carried summary is not parsed\n",
					replyID, ev.ID, ev.StoredTrunc.Out.HeadBytes+ev.StoredTrunc.Out.TailBytes, ev.StoredTrunc.Out.OriginalBytes)
			}
		}
		return wscompact.CarryoverUnavailableSummary()
	}
	return wscompact.DropCarryoverUnavailableNote(wscompact.ParseCheckpointSummary(ev.Out))
}

func (c *conv) readRingRecords() []wslive.RingRecord {
	if c.dir == "" {
		return nil
	}
	page, err := wslive.ReadRingPage(filepath.Join(c.dir, "ring"), "", wslive.RingHistoryCap)
	if err != nil {
		return nil
	}
	return page.Records
}

// ringPostCutState reads the conversation ring at a quiescent compaction/nudge
// boundary and reports whether a prior successful RingCompact cut exists and
// whether meaningful activity occurred after it. When c.dir is unset (synthetic
// in-memory test doubles without a ring), it reports hasPriorCut=false and
// hasDelta=true.
func (c *conv) ringPostCutState() (records []wslive.RingRecord, hasPriorCut, hasDelta bool) {
	if c.dir == "" {
		return nil, false, true
	}
	records = c.readRingRecords()
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Kind == wslive.RingCompact && !records[i].CompactFailed {
			hasPriorCut = true
			break
		}
	}
	hasDelta = wscompact.HasPostCutDelta(records)
	return records, hasPriorCut, hasDelta
}
