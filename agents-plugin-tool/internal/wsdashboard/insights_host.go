package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
)

const insightsFlushInterval = 30 * time.Second

// Counts wrapper operations in deterministic performance fixtures, separately
// from SQLite's WAL-commit seam. It is nil in production.
var insightsFileHook atomic.Pointer[func(string)]

func insightsFileOperation(op string) {
	if hook := insightsFileHook.Load(); hook != nil {
		(*hook)(op)
	}
}

type insightsDelta struct {
	id      string
	records []wslive.RingRecord
}
type insightsFlushRequest struct{ done chan error }

type insightsHost struct {
	aggregate  *wsinsights.Aggregate
	evidenceMu sync.RWMutex
	evidence   map[string]insightsEvidenceCandidate
	projects   *insightsProjects
	// Called off the ring observer's goroutine. The workspace refresh layer
	// installs the worktree-to-main-root resolver here before backfill starts.
	resolveWorkspace func(string) string
	mu               sync.Mutex
	queue            []insightsDelta
	queueRecords     int
	dirtyOverflow    map[string]bool
	overflowRescan   bool
	watermarks       map[string]wsinsights.RingWatermark
	evidenceHydrated map[string]bool
	evidenceEpoch    map[string]uint64
	pendingStartup   []string
	readRingRecords  func(string) ([]wslive.RingRecord, error)
	ringReads        int
	pace             func(time.Duration) <-chan time.Time
	hydrate          chan *insightsHydrationRequest
	wake             chan struct{}
	start            chan struct{}
	startOnce        sync.Once
	stop             chan struct{}
	done             chan struct{}
	flush            chan insightsFlushRequest
	unobserve        func()
	// The loop owns these maps. Closed sessions skip unchanged generations.
	backfilled    map[string]bool
	registrations map[string]Registration
	known         map[string]bool
	pendingKnown  []string
	metaMu        sync.RWMutex
	knownCount    int
	knownSnapshot map[string]bool
	lastSyncMs    int64
}

// rememberKnown is loop-owned after durable cursor seeding, just like known.
// Each identity enters the publication queue only on its first observation.
func (h *insightsHost) rememberKnown(id string) {
	if h.known[id] {
		return
	}
	h.known[id] = true
	h.pendingKnown = append(h.pendingKnown, id)
}

// publishKnownLocked publishes only new identities at startup/drain boundaries.
// Caller holds metaMu; the hydration roster remains owned by the insights loop.
func (h *insightsHost) publishKnownLocked() {
	if len(h.pendingKnown) > 0 {
		if h.knownSnapshot == nil {
			h.knownSnapshot = make(map[string]bool, len(h.pendingKnown))
		}
		for _, id := range h.pendingKnown {
			h.knownSnapshot[id] = true
		}
		// In particular, do not retain a history-sized startup queue.
		h.pendingKnown = nil
	}
	h.knownCount = len(h.knownSnapshot)
}

// Insights is the daemon-held aggregate. Queries are RAM-only copies. It is
// independent of the optional conversation index, which may fail to open.
func (d *Daemon) Insights() *wsinsights.Aggregate {
	if d == nil || d.insights == nil {
		return nil
	}
	return d.insights.aggregate
}

type InsightsSync struct {
	wsinsights.Sync
	SessionsKnown int `json:"sessions_known"`
}

func (d *Daemon) InsightsSync() InsightsSync {
	if d == nil || d.insights == nil {
		return InsightsSync{}
	}
	h := d.insights
	s := InsightsSync{Sync: h.aggregate.Sync()}
	h.metaMu.RLock()
	s.SessionsKnown = h.knownCount
	s.LastSyncMs = max(s.LastSyncMs, h.lastSyncMs)
	// The index is an in-memory list, and includes newly registered sessions
	// even before their first ring entry arrives.
	if d.index != nil {
		for id := range d.index.sessionIdentities() {
			if !h.knownSnapshot[id] {
				s.SessionsKnown++
			}
		}
	}
	h.metaMu.RUnlock()
	return s
}

func (d *Daemon) openInsights() {
	if d.meta == nil {
		return
	}
	state, err := d.meta.LoadInsights(context.Background())
	if err != nil {
		d.logInsights("load: %v", err)
		return
	}
	h := &insightsHost{
		aggregate: wsinsights.New(state), projects: newInsightsProjects(),
		wake: make(chan struct{}, 1), start: make(chan struct{}), stop: make(chan struct{}), done: make(chan struct{}), flush: make(chan insightsFlushRequest),
		readRingRecords: wslive.ReadRingRecords, pace: time.After, hydrate: make(chan *insightsHydrationRequest), watermarks: map[string]wsinsights.RingWatermark{}, dirtyOverflow: map[string]bool{}, evidenceHydrated: map[string]bool{}, evidenceEpoch: map[string]uint64{},
		backfilled: map[string]bool{}, registrations: map[string]Registration{}, known: map[string]bool{},
	}
	for _, wm := range state.Watermarks {
		h.watermarks[wm.SessionID] = wm
	}
	h.resolveWorkspace = h.projects.resolve
	for _, c := range state.Cursors {
		h.rememberKnown(c.SessionID)
	}
	h.metaMu.Lock()
	h.publishKnownLocked()
	h.metaMu.Unlock()
	d.insights = h
	// Warm retained keys before the request handler can see them.
	for _, b := range state.Buckets {
		h.projects.resolve(b.Workspace)
	}
	go d.insightsProjectsLoop(h)
	h.aggregate.Prune(wsinsights.PruneBefore(time.Now(), d.sessionRetention()))
	h.unobserve = wslive.RegisterRingObserver(func(dir string, added []wslive.RingRecord, _ []string) {
		if len(added) == 0 {
			return
		} // eviction never decrements history
		id, ok := d.replyIDFromRingDir(dir)
		if !ok {
			return
		}
		h.enqueueDelta(id, added)
		select {
		case h.wake <- struct{}{}:
		default:
		}
	})
	go d.insightsLoop(h)
	if d.index == nil {
		d.startInsightsBackfill()
	}
}

func (d *Daemon) startInsightsBackfill() {
	if d.insights != nil {
		d.insights.startOnce.Do(func() { close(d.insights.start) })
	}
}

func (d *Daemon) logInsights(format string, args ...any) {
	if d.log != nil {
		fmt.Fprintf(d.log, "dashboard: insights "+format+"\n", args...)
	}
}

func (d *Daemon) insightsSession(h *insightsHost, id string) wsinsights.Session {
	reg := h.registrations[id]
	if d.index != nil {
		if s, ok := d.index.PeekSession(id); ok {
			reg = s.Registration
		}
	}
	info := wsinsights.Session{ID: id, Harness: reg.Harness, Role: "lead"}
	if reg.Agent {
		info.Role = "worker"
	}
	info.Workspace = reg.Project
	rec, ok := d.agentRecord(id)
	if !ok && d.meta != nil {
		if stored, found, err := d.meta.Record(context.Background(), id); err == nil && found && json.Unmarshal(stored.JSON, &rec) == nil {
			ok = true
		}
	}
	if ok {
		info.Harness = rec.Backend
		info.IsChild = rec.Parent != nil
		if rec.Lead {
			info.Role = "lead"
		} else if rec.Parent != nil {
			info.Role = "worker"
		}
		if info.Workspace == "" {
			info.Workspace = rec.Root
		}
	}
	if info.Workspace != "" {
		info.Workspace = filepath.Clean(info.Workspace)
	}
	// Workspace is native-cleaned ("/p" is `\p` on Windows); compare likewise.
	if h.projects != nil && reg.GitCommonDir != "" && reg.Project != "" && filepath.Clean(reg.Project) == info.Workspace {
		if root := railRepoRoot(reg); root != "" {
			h.projects.mu.Lock()
			h.projects.aliases[info.Workspace] = root
			h.projects.aliases[root] = root
			h.projects.mu.Unlock()
		}
	}
	info.Workspace = h.resolveWorkspace(info.Workspace)
	return info
}

func (d *Daemon) insightsDrain(h *insightsHost) {
	for {
		h.mu.Lock()
		batch := h.queue
		h.queue = nil
		h.queueRecords = 0
		overflow, rescan := h.dirtyOverflow, h.overflowRescan
		h.dirtyOverflow, h.overflowRescan = map[string]bool{}, false
		h.mu.Unlock()
		if rescan {
			h.backfilled = map[string]bool{}
			d.insightsStartup(h)
		} else {
			for id := range overflow {
				delete(h.backfilled, id)
				h.invalidateWatermark(id)
				d.insightsBackfill(h, id)
			}
		}
		if len(batch) == 0 {
			break
		}
		for _, v := range batch {
			h.invalidateWatermark(v.id)
			// Do not let a fresh live cursor leap over retained older entries.
			d.insightsBackfill(h, v.id)
			h.invalidateWatermark(v.id)
			if !h.backfilled[v.id] {
				continue
			}
			h.rememberKnown(v.id)
			session := d.insightsSession(h, v.id)
			h.aggregate.Ingest(session, v.records)
			rememberInsightsEvidence(h, session, v.records)
		}
	}
	h.metaMu.Lock()
	h.publishKnownLocked()
	h.lastSyncMs = time.Now().UnixMilli()
	h.metaMu.Unlock()
}

func (d *Daemon) insightsPersist(h *insightsHost) error {
	h.aggregate.Prune(wsinsights.PruneBefore(time.Now(), d.sessionRetention()))
	return h.aggregate.Flush(func(batch wsinsights.Batch) error { return d.meta.ApplyInsights(context.Background(), batch) })
}

func (d *Daemon) insightsLoop(h *insightsHost) {
	defer close(h.done)
	// Index hydration establishes registration attribution before any queued
	// deltas advance a cursor. Shutdown also releases this startup barrier.
	select {
	case <-h.start:
		h.pendingStartup = d.insightsStartupIDs(h)
	case <-h.stop:
		d.insightsDrain(h)
		_ = d.insightsPersist(h)
		return
	}
	// Coalesce dirty records for 30s after the first pending change, like
	// usage buckets. Continuous traffic cannot postpone persistence forever.
	var timer *time.Timer
	var flushDue <-chan time.Time
	arm := func() {
		if timer == nil && h.aggregate.Dirty() {
			timer = time.NewTimer(insightsFlushInterval)
			flushDue = timer.C
		}
	}
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
			flushDue = nil
		}
	}
	defer stopTimer()
	// Idle pruning is RAM-only until rows actually expire.
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	arm()
	var step <-chan time.Time
	if len(h.pendingStartup) > 0 {
		step = h.pace(0)
	}
	var hydration *insightsHydrationRequest
	for {
		select {
		case <-step:
			step = nil
			if len(h.pendingStartup) > 0 {
				d.insightsBackfillStep(h)
			} else if hydration != nil {
				if d.insightsHydrationStep(h, hydration) {
					hydration = nil
				}
			}
			if len(h.pendingStartup) > 0 || hydration != nil {
				step = h.pace(insightsBackfillPaceInterval)
			}
			arm()
		case req := <-h.hydrate:
			if hydration != nil {
				hydration.done <- fmt.Errorf("evidence hydration busy")
			}
			hydration = req
			d.insightsHydrationCandidates(h, req)
			step = h.pace(0)
		case <-h.wake:
			d.insightsDrain(h)
			arm()
		case req := <-h.flush:
			stopTimer()
			for len(h.pendingStartup) > 0 && !h.stopping() {
				d.insightsBackfillStep(h)
			}
			d.insightsDrain(h)
			req.done <- d.insightsPersist(h)
			arm()
		case <-flushDue:
			stopTimer()
			d.insightsDrain(h)
			if err := d.insightsPersist(h); err != nil {
				d.logInsights("flush: %v", err)
			}
			arm()
		case <-ticker.C:
			h.aggregate.Prune(wsinsights.PruneBefore(time.Now(), d.sessionRetention()))
			arm()
		case <-h.stop:
			d.insightsDrain(h)
			if err := d.insightsPersist(h); err != nil {
				d.logInsights("close: %v", err)
			}
			return
		}
	}
}

// FlushInsights drains queued deltas and commits pending history. The channel
// handshake is also the deterministic test/checkpoint seam (no timed waits).
func (d *Daemon) FlushInsights() error {
	if d == nil || d.insights == nil {
		return nil
	}
	d.startInsightsBackfill()
	h := d.insights
	req := insightsFlushRequest{make(chan error, 1)}
	select {
	case h.flush <- req:
		return <-req.done
	case <-h.done:
		return nil
	}
}

func (d *Daemon) closeInsights() {
	if d.insights == nil {
		return
	}
	h := d.insights
	h.unobserve()
	close(h.stop)
	<-h.done
	<-h.projects.done
}
