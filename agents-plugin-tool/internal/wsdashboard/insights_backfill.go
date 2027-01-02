package wsdashboard

import (
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	insightsBackfillBatchSessions  = 32
	insightsBackfillBatchRingReads = 8
	insightsBackfillPaceInterval   = 10 * time.Millisecond
	insightsMaxQueueDeltas         = 1024
	insightsMaxQueueRecords        = 4096
	insightsMaxOverflowIDs         = 256
)

func (h *insightsHost) stopping() bool {
	select {
	case <-h.stop:
		return true
	default:
		return false
	}
}

// Ownership deliberately ignores EndedAt: a close publication can race the
// runner relinquishing its session. The same callback feeds Index.effective.
func (d *Daemon) ownsLiveSession(id string) bool {
	if d.index != nil && d.index.opts.OwnedLive != nil {
		return d.index.opts.OwnedLive(id)
	}
	if owner, ok := d.agents.(interface{ OwnsLive(string) bool }); ok {
		return owner.OwnsLive(id)
	}
	return false
}

func (d *Daemon) isInsightsWatermarkEligible(h *insightsHost, id string) bool {
	if wslive.RingPinned(filepath.Join(SessionDir(d.dir, id), "ring")) {
		return false
	}
	if host, ok := d.agents.(AgentSessionMetaHost); ok {
		if meta, found := host.SessionMeta(id); found {
			if meta.Active || meta.HasProcess {
				return false
			}
			// Ownership includes parked children and keeps their indexed
			// heartbeat fresh. A child with no process or active work can use
			// the fingerprint gate without publishing a conversation close.
			if meta.IsChild {
				return true
			}
		}
	}
	if d.ownsLiveSession(id) {
		return false
	}
	if d.index != nil {
		if s, ok := d.index.PeekSession(id); ok {
			return !s.Live
		}
	}
	if reg, ok := h.registrations[id]; ok {
		return !reg.Live(time.Now())
	}
	// A directory absent from the registry is retired. A running owner and a
	// pinned ring were excluded above, including during registry retirement.
	return true
}

func (h *insightsHost) invalidateWatermark(id string) {
	if _, ok := h.watermarks[id]; ok {
		delete(h.watermarks, id)
		h.aggregate.DeleteWatermark(id)
	}
}

func (h *insightsHost) enqueueDelta(id string, added []wslive.RingRecord) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.queue) >= insightsMaxQueueDeltas || h.queueRecords+len(added) > insightsMaxQueueRecords {
		if len(h.dirtyOverflow) < insightsMaxOverflowIDs {
			if h.dirtyOverflow == nil {
				h.dirtyOverflow = map[string]bool{}
			}
			h.dirtyOverflow[id] = true
		}
		if len(h.dirtyOverflow) >= insightsMaxOverflowIDs {
			h.overflowRescan = true
		}
		return
	}
	// wslive.RingObserver delivers read-only, exact-cap shared slices; retain
	// added directly without copying (Ingest copies before sorting and
	// rememberInsightsEvidence only reads).
	h.queue = append(h.queue, insightsDelta{id, added})
	h.queueRecords += len(added)
}

func (d *Daemon) insightsBackfill(h *insightsHost, id string) {
	if h.backfilled[id] || h.stopping() {
		return
	}
	if _, ok := h.registrations[id]; !ok {
		if d.index != nil {
			if s, exists := d.index.PeekSession(id); exists {
				h.registrations[id] = s.Registration
			}
		}
		if _, ok := h.registrations[id]; !ok {
			insightsFileOperation("registration-read")
			if reg, err := d.registrationFallback(id, true); err == nil {
				h.registrations[id] = reg
			} else if !errors.Is(err, fs.ErrNotExist) {
				d.logInsights("registration %s: %v", id, err)
				return
			}
		}
	}
	dir := filepath.Join(SessionDir(d.dir, id), "ring")
	// Capture BEFORE reading. If an append races the read, the old fingerprint
	// forces reconciliation next restart even if this read happened to see it.
	preFP, fpErr := wslive.RingWatermarkFingerprint(dir)
	c, _ := h.aggregate.Cursor(id)
	wm, exists := h.watermarks[id]
	if fpErr == nil && exists && wm.Fingerprint == preFP && wm.CursorName == c.Name && wm.CursorEntries == c.Entries && d.isInsightsWatermarkEligible(h, id) {
		h.backfilled[id] = true
		h.rememberKnown(id)
		return
	}
	insightsFileOperation("ring-history-read")
	h.ringReads++
	records, err := h.readRingRecords(dir)
	if err != nil {
		d.logInsights("backfill %s: %v", id, err)
		return
	}
	h.backfilled[id] = true
	h.rememberKnown(id)
	session := d.insightsSession(h, id)
	h.aggregate.Ingest(session, records)
	rememberFullInsightsEvidence(h, session, records)
	if fpErr == nil && d.isInsightsWatermarkEligible(h, id) {
		c, _ = h.aggregate.Cursor(id)
		next := wsinsights.RingWatermark{SessionID: id, Fingerprint: preFP, CursorName: c.Name, CursorEntries: c.Entries, UpdatedAt: time.Now().UnixMilli()}
		if !exists || wm.Fingerprint != next.Fingerprint || wm.CursorName != next.CursorName || wm.CursorEntries != next.CursorEntries {
			h.watermarks[id] = next
			h.aggregate.SetWatermark(next)
		}
	} else {
		h.invalidateWatermark(id)
	}
}

func (d *Daemon) insightsStartupIDs(h *insightsHost) []string {
	ids := map[string]bool{}
	if d.index != nil {
		for _, s := range d.index.Sessions() {
			ids[s.ReplyID] = true
			h.registrations[s.ReplyID] = s.Registration
		}
	}
	insightsFileOperation("sessions-readdir")
	if entries, err := wsstate.ReadDir(filepath.Join(d.dir, sessionsDirName)); err == nil {
		for _, ent := range entries {
			if ent.IsDir() && ValidReplyID(ent.Name()) {
				ids[ent.Name()] = true
			}
		}
	}
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
		h.rememberKnown(id)
	}
	sort.Strings(keys)
	h.metaMu.Lock()
	h.publishKnownLocked()
	h.metaMu.Unlock()
	return keys
}

func (d *Daemon) insightsBackfillStep(h *insightsHost) {
	reads := h.ringReads
	for n := 0; n < insightsBackfillBatchSessions && len(h.pendingStartup) > 0 && h.ringReads-reads < insightsBackfillBatchRingReads; n++ {
		if h.stopping() {
			h.pendingStartup = nil
			return
		}
		id := h.pendingStartup[0]
		h.pendingStartup = h.pendingStartup[1:]
		d.insightsBackfill(h, id)
	}
}

// Full recovery is reserved for overflow and explicit checkpoints, and always
// precedes queued deltas so newer cursor names cannot skip dropped history.
func (d *Daemon) insightsStartup(h *insightsHost) {
	h.pendingStartup = d.insightsStartupIDs(h)
	for len(h.pendingStartup) > 0 && !h.stopping() {
		d.insightsBackfillStep(h)
	}
}
