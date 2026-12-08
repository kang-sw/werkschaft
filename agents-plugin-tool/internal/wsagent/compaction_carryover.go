package wsagent

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsaudit"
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
// metadata takes precedence over legacy XML, including an explicitly empty
// summary. Unavailable evidence leaves deterministic recovery in control.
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
	if raw, ok := ev.Meta[wsaudit.MetaCompactionSummary]; ok {
		if summary, ok := wscompact.DecodeCompactionSummaryMeta(raw); ok {
			return summary
		}
	}
	return wscompact.ParseCheckpointSummary(ev.Out)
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
func (c *conv) ringPostCutState(fromNativeNoShrink bool) (records []wslive.RingRecord, hasPriorCut, hasDelta bool) {
	if c.dir == "" {
		return nil, false, true
	}
	records = c.readRingRecords()
	if fromNativeNoShrink {
		records = withoutNewestRingCompact(records)
	}
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Kind == wslive.RingCompact && !records[i].CompactFailed {
			hasPriorCut = true
			break
		}
	}
	hasDelta = wscompact.HasPostCutDelta(records)
	return records, hasPriorCut, hasDelta
}
