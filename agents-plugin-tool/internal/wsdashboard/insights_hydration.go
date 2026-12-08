package wsdashboard

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
)

type insightsHydrationRequest struct {
	ctx      context.Context
	snapshot InsightsOverview
	done     chan error
	ids      []string
	next     int
}

func rememberFullInsightsEvidence(h *insightsHost, session wsinsights.Session, records []wslive.RingRecord) {
	h.evidenceMu.RLock()
	epoch := h.evidenceEpoch[session.ID]
	h.evidenceMu.RUnlock()
	rememberInsightsEvidence(h, session, records)
	h.evidenceMu.Lock()
	defer h.evidenceMu.Unlock()
	if h.evidenceHydrated == nil {
		h.evidenceHydrated = map[string]bool{}
	}
	// If this ring overfills the cache itself, it is not fully hydrated.
	if epoch == h.evidenceEpoch[session.ID] {
		h.evidenceHydrated[session.ID] = true
	}
}

// Only the asynchronous job runner waits for this loop-owned recovery work.
// Options continue to estimate solely from the RAM projection.
func (d *Daemon) hydrateInsightsEvidence(ctx context.Context, snapshot InsightsOverview) error {
	if d.insights == nil {
		return nil
	}
	h := d.insights
	d.startInsightsBackfill()
	req := &insightsHydrationRequest{ctx: ctx, snapshot: snapshot, done: make(chan error, 1)}
	select {
	case h.hydrate <- req:
	case <-h.stop:
		return fmt.Errorf("insights closed")
	case <-h.done:
		return fmt.Errorf("insights closed")
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-req.done:
		return err
	case <-h.stop:
		return fmt.Errorf("insights closed")
	case <-h.done:
		return fmt.Errorf("insights closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func insightsEvidenceLabels(snapshot InsightsOverview) map[string]bool {
	labels := map[string]bool{}
	for _, w := range snapshot.Workspaces {
		if snapshot.Workspace == "" || snapshot.Workspace == w.Key {
			labels[w.Key] = true
		}
	}
	return labels
}

func (d *Daemon) insightsHydrationCandidates(h *insightsHost, req *insightsHydrationRequest) {
	// The full ID list is small RAM state. Ring reads are budgeted independently.
	labels := insightsEvidenceLabels(req.snapshot)
	for id := range h.known {
		c, ok := h.aggregate.Cursor(id)
		if !ok || c.LastAt < req.snapshot.SinceMs || c.LastAt > req.snapshot.UntilMs {
			continue
		}
		h.evidenceMu.RLock()
		hydrated := h.evidenceHydrated[id]
		h.evidenceMu.RUnlock()
		if hydrated || !d.isInsightsWatermarkEligible(h, id) || !labels[d.insightsSession(h, id).Workspace] {
			continue
		}
		req.ids = append(req.ids, id)
	}
	sort.Slice(req.ids, func(i, j int) bool {
		a, _ := h.aggregate.Cursor(req.ids[i])
		b, _ := h.aggregate.Cursor(req.ids[j])
		if a.LastAt != b.LastAt {
			return a.LastAt > b.LastAt
		}
		return req.ids[i] < req.ids[j]
	})
}

func insightsHydrationBudgetFull(h *insightsHost, snapshot InsightsOverview) bool {
	labels := insightsEvidenceLabels(snapshot)
	counts := map[string]int{}
	n := 0
	h.evidenceMu.RLock()
	defer h.evidenceMu.RUnlock()
	for _, ev := range h.evidence {
		if labels[ev.workspace] && ev.at >= snapshot.SinceMs && ev.at <= snapshot.UntilMs {
			n++
			counts[ev.evidence.Kind]++
		}
	}
	return n >= insightsEvidenceCacheItems || (counts["highlight"] >= insightsEvidencePerKind && counts["friction"] >= insightsEvidencePerKind)
}

func (d *Daemon) insightsHydrationStep(h *insightsHost, req *insightsHydrationRequest) bool {
	for n := 0; n < insightsBackfillBatchRingReads && req.next < len(req.ids); n++ {
		if err := req.ctx.Err(); err != nil {
			req.done <- err
			return true
		}
		if h.stopping() {
			req.done <- fmt.Errorf("insights closed")
			return true
		}
		if insightsHydrationBudgetFull(h, req.snapshot) {
			break
		}
		id := req.ids[req.next]
		req.next++
		insightsFileOperation("ring-history-read")
		h.ringReads++
		records, err := h.readRingRecords(filepath.Join(SessionDir(d.dir, id), "ring"))
		if err != nil {
			req.done <- err
			return true
		}
		rememberFullInsightsEvidence(h, d.insightsSession(h, id), records)
	}
	if req.next == len(req.ids) || insightsHydrationBudgetFull(h, req.snapshot) {
		req.done <- nil
		return true
	}
	return false
}
