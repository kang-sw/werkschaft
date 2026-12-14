package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// live_snapshot.go is ws-mcp's side of the dashboard's live layer: the
// adapter-only intake tool, the per-session snapshot writer (debounced, with
// a heartbeat), the conversation ring writes, and the mail entries the
// mailbox send and receive path adds to that ring. The schema, the reducer,
// and the ring files live in internal/wslive, which the daemon reads with.
//
// Both stores sit in the session's dashboard registry directory, beside its
// registration (wsdashboard.SessionDir), so the daemon finds them from the
// reply-id alone and the registry's pruning removes them with the session.
// Only a top-level lead session is registered, so only its stores are
// written; a child session's activity reaches the dashboard as part of its
// lead's subagent tree.
//
// Nothing here may fail or delay an intake call or a mailbox tool: the
// snapshot is written from a timer goroutine, ring and snapshot write errors
// are logged as debug events only, and each write sends the registry's
// fire-and-forget nudge (dashboardNudge). With the session's
// dashboard.enabled off, nothing is written at all.
//
// A server the dashboard daemon hosts (ServerOptions.Live) hands each
// snapshot to the daemon in memory instead (wsdashboard.HostedSlot): the
// debounced fire that writes the file on the direct path publishes the
// snapshot, and the file is written only for recovery, on its own clock: at
// a fire or heartbeat once a heartbeat interval passed since the last file
// write and the state changed since it, at a turn's end, and once more when
// the server closes (liveHub.close), which also releases the daemon's copy.
// A hosted heartbeat with nothing changed writes nothing and sends no
// nudge; its publish only moves the copy's updatedAt, so the session never
// reads as stale. A ring append signals the slot instead of nudging. A
// session whose directory the daemon does not serve (another cache home)
// stays on the direct path.
//
// The snapshot's repo fields (the session root's folder, branch, and
// upstream standing, and working-tree counts) are read here, not sent by the
// adapter: a few git reads, cached per session and refreshed at most once per
// heartbeat interval. The refresh runs on the timer goroutine, outside
// writeMu, so an intake call never waits on git; the snapshot write that
// finds the cache missing or a heartbeat interval old does wait (up to
// repoReadTimeout): a session's first snapshot, and at most one write per
// heartbeat interval after it, change or heartbeat alike, and only when a
// tool batch ended since the last read (wslive.State.BatchesEnded): the
// working tree changes through tool calls, so an idle session runs no git.

const dashboardIntakeTool = "dashboard.intake"

// isAdapterOnlyTool reports host-adapter-only dashboard tools hidden from
// agent-facing discovery (<tool-catalog>, ws/doc) while remaining in
// tools/list and callable for adapters per (72).
func isAdapterOnlyTool(name string) bool {
	return name == dashboardIntakeTool || name == dashboardInboxDrainTool
}

// A revoked registration proof forces the next generation to re-admit. Its
// current generation may finish inside the daemon's 24h archiveAdmissionCooldown
// (wsdashboard/session_archive_admission.go); leave a one-hour safety margin.
const liveAdmissionWriteHorizon = 23 * time.Hour

// liveSeams are the writer's timings and file writers (test seams).
// debounceUrgent applies to a change of the lead's phase or streamed reply,
// debounceAgent to a batch whose every change is a subagent's own activity
// (agentOnlyEvent), and debounce to every other change; changes inside one
// window coalesce into one write, and an earlier pending write is never
// pushed back. Timer goroutines read the seams, so they sit behind a lock.
type liveSeams struct {
	beforeIntakeRing func()
	beforeMailRing   func()
	admit            func(context.Context, string, string, ...sessionHotOptions) error
	debounceUrgent   time.Duration
	debounce         time.Duration
	debounceAgent    time.Duration
	heartbeat        time.Duration
	writeSnapshot    func(path string, data []byte) error
	appendRing       func(dir string, entries []wslive.RingEntry) (int, error)
	readRepo         func(root string) wslive.Repo
	// now is the clock of the snapshots' updatedAt and the hosted flush
	// clock.
	now func() time.Time
}

var (
	liveSeamMu sync.RWMutex
	liveSeam   = liveSeams{
		admit:          ensureHotSession,
		debounceUrgent: 100 * time.Millisecond,
		debounce:       250 * time.Millisecond,
		debounceAgent:  time.Second,
		heartbeat:      wslive.HeartbeatInterval,
		writeSnapshot:  writeLiveSnapshotFile,
		appendRing:     wslive.AppendRingN,
		readRepo:       readSessionRepo,
		now:            time.Now,
	}
)

func currentLiveSeams() liveSeams {
	liveSeamMu.RLock()
	defer liveSeamMu.RUnlock()
	return liveSeam
}

// setLiveSeams changes the seams under the lock and returns the previous
// value.
func setLiveSeams(change func(*liveSeams)) liveSeams {
	liveSeamMu.Lock()
	defer liveSeamMu.Unlock()
	previous := liveSeam
	change(&liveSeam)
	return previous
}

// liveHub holds the live state of every session this process received
// intake for. Its zero value is ready.
type liveHub struct {
	// Daemon-hosted writer: runner promote-before-act and ArchiveDetach own admission.
	daemonAdmission bool
	// attachMu guards only the bounded set of attachment holders and waiters.
	attachMu  sync.Mutex
	attaching map[string]*liveAttachLock
	mu        sync.Mutex
	sessions  map[string]*liveSession
	// view publishes immutable sessions and pending initializations.
	view atomic.Pointer[liveHubView]
	// initializing coordinates cold recovery per key without blocking other sessions.
	initializing map[string]chan struct{}
	// readRetained is a per-hub recovery seam; nil uses the pinned ring reader.
	readRetained func(string) ([]wslive.RingRecord, error)
	// closed is set by close: a session created after it (an intake still
	// running when its server closed) opens no hosted slot, which nothing
	// would release.
	closed bool

	// enabledMu guards enabled, each session's last resolved
	// dashboard.enabled (liveDashboardEnabled).
	enabledMu sync.Mutex
	enabled   map[string]liveEnabled
	// resolveEnabled resolves one session's dashboard.enabled; nil uses
	// Server.dashboardSessionResolve (test seam).
	resolveEnabled func(sessionKey string) (bool, error)

	// host is the daemon hosting this server (ServerOptions.Live); nil on
	// the direct path.
	host wsdashboard.LiveHost
}

type liveAttachLock struct {
	mu    sync.Mutex
	users int
}

// lockAttachment serializes one key across admission, renewal and recovery.
// Cross-key hub publication remains protected by h.mu; no I/O holds attachMu.
func (h *liveHub) lockAttachment(key string) func() {
	h.attachMu.Lock()
	if h.attaching == nil {
		h.attaching = make(map[string]*liveAttachLock)
	}
	lock := h.attaching[key]
	if lock == nil {
		lock = &liveAttachLock{}
		h.attaching[key] = lock
	}
	lock.users++
	h.attachMu.Unlock()
	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		h.attachMu.Lock()
		lock.users--
		if lock.users == 0 {
			delete(h.attaching, key)
		}
		h.attachMu.Unlock()
	}
}

// liveEnabled is one session's cached dashboard.enabled and when it was
// resolved.
type liveEnabled struct {
	on bool
	at time.Time
}

// forgetEnabled drops a session's cached dashboard.enabled, so its next
// live write resolves the key again (after a config.tune).
func (h *liveHub) forgetEnabled(sessionKey string) {
	h.enabledMu.Lock()
	defer h.enabledMu.Unlock()
	delete(h.enabled, sessionKey)
}

type liveSession struct {
	// dir is the session's registry directory; nudge tells the daemon a
	// store in it changed; active reports whether the session may still be
	// written to dir (its dashboard key on, its directory unchanged).
	dir     string
	root    string
	replyID string
	nudge   func()
	active  func() bool
	// onStop removes the stopped session from its hub.
	onStop func()
	// debug records into the owning server's debug ring.
	debug func(event string, fields map[string]any)
	// slot is the hosting daemon's in-memory hand-off of this session's
	// snapshot; nil on the direct path, which writes the file and nudges at
	// every fire. Set at creation, never changed.
	slot    wsdashboard.HostedSlot
	owner   func() (func(), error)
	publish func(wslive.Snapshot)

	mu    sync.Mutex
	state *wslive.State
	timer *time.Timer
	due   time.Time
	// A callback is registered when scheduled, and retires only when stopped
	// before execution or after its actual write effects finish.
	effects     map[uint64]chan struct{}
	timerEffect uint64
	quiescing   bool
	// stopped is set once the session went inactive; its timer never arms
	// again and the hub replaces it on the next intake.
	stopped bool
	// admitted is attachment-scoped proof; stop/finish revoke it.
	admitted     bool
	rowAdmission *atomic.Bool
	admittedAt   time.Time
	refused      bool
	writeGate    atomic.Pointer[liveAdmissionGate]
	// The hosted flush clock: dirty reports a change since the last file
	// write, flushNow a turn end since it, and lastFlush is its time.
	dirty, flushNow bool
	lastFlush       time.Time
	observedLog     *wslive.ObservedLog
	// outputRates is a lazy held append handle; pendingOutputRate joins the
	// next snapshot recovery flush instead of writing on dashboard.intake.
	outputRates       *wslive.OutputRateLog
	pendingOutputRate *wslive.OutputRate

	// writeMu serializes snapshot writes, so a slow write is never
	// overtaken by an older marshal.
	writeMu sync.Mutex
	// Conversation appends acquire ownership -> mu -> ringMu, release mu,
	// append, then release ringMu and ownership. Never acquire ownership
	// while holding mu or ringMu, nor mu while holding ringMu.
	// Never take h.mu under mu/ringMu, or ownership under any of these locks.
	ringMu sync.Mutex
	// unwritten retains only uncommitted tool completions, guarded by ringMu.
	unwritten []wslive.RingEntry

	// repoMu guards the cached repo read; it is taken before writeMu and
	// held across a refresh, so two writes never read git twice.
	repoMu sync.Mutex
	repo   *wslive.Repo
	repoAt time.Time
	// repoEnds is the state's BatchesEnded at the last read.
	repoEnds uint64
}

// session is key's live session, created (created true) when the hub has
// none running in dir.
func (h *liveHub) session(key, dir, root string, nudge func(), active func() bool, debug func(string, map[string]any)) (ls *liveSession, created bool) {
	for {
		h.mu.Lock()
		if ready := h.initializing[key]; ready != nil {
			h.mu.Unlock()
			<-ready
			continue
		}
		ls = h.sessions[key]
		gate := (*liveAdmissionGate)(nil)
		if ls != nil {
			gate = ls.writeGate.Load()
		}
		if ls != nil && ls.dir == dir && (gate == nil || !gate.stopped) {
			h.mu.Unlock()
			return ls, false
		}
		if h.initializing == nil {
			h.initializing = make(map[string]chan struct{})
		}
		h.initializing[key] = make(chan struct{})
		delete(h.sessions, key)
		h.publishSessionsLocked()
		break
	}
	host := h.host
	if h.closed {
		host = nil
	}
	h.mu.Unlock()
	if ls != nil {
		ls.stop()
	}
	// Claim ownership (and its ring pin) before recovery. All disk reads and
	// takeover waits stay outside the shared hub lock.
	var slot wsdashboard.HostedSlot
	if host != nil {
		slot, _ = host.OpenHostedSlot(dir)
	}
	state := wslive.NewState(key)
	records, folded, err := wslive.ReadObservedFold(dir)
	if err == nil {
		state.SeedObserved(records)
	}
	if rate, err := wslive.ReadOutputRate(dir); err == nil && rate != nil {
		state.SeedOutputRate(rate)
	} else if err != nil {
		folded = false
	}
	if prev, err := wslive.ReadSnapshot(wslive.SnapshotPath(dir)); err == nil {
		state.SeedLastTurn(prev)
		if prev.Lead.OutputRate != nil {
			state.SeedOutputRate(prev.Lead.OutputRate)
		}
	}
	readRetained := h.readRetained
	if readRetained == nil {
		readRetained = wslive.ReadRingRecords
	}
	// ReadRingRecords initializes the owned pin once; first append reuses it.
	// Only this active session's bounded retained ring is recovered.
	if tail, err := readRetained(wslive.RingDir(dir)); err == nil {
		state.SeedCallIDs(tail)
	}
	ls = &liveSession{
		dir: dir, root: root, replyID: state.ReplyID(), admitted: true, admittedAt: currentLiveSeams().now(),
		nudge: nudge, active: active, debug: debug, state: state,
		outputRates: wslive.NewOutputRateLog(dir),
		observedLog: wslive.NewObservedLog(dir),
	}
	ls.publishAdmissionLocked()
	ls.slot = slot
	if folder, ok := slot.(wsdashboard.ObservedFoldSlot); ok && folded {
		folder.FoldsObserved()
	}
	made := ls
	ls.onStop = func() { h.drop(key, made) }
	h.mu.Lock()
	if h.sessions == nil {
		h.sessions = make(map[string]*liveSession)
	}
	h.sessions[key] = ls
	ready := h.initializing[key]
	delete(h.initializing, key)
	h.publishSessionsLocked()
	close(ready)
	h.mu.Unlock()
	return ls, true
}

// existing is the session's live state, nil when this process has none.
func (h *liveHub) existing(key string) *liveSession {
	for {
		view := h.view.Load()
		if view == nil {
			return nil
		}
		if ready := view.initializing[key]; ready != nil {
			<-ready
			continue
		}
		return view.sessions[key]
	}
}

type liveHubView struct {
	sessions     map[string]*liveSession
	initializing map[string]chan struct{}
}

// publishSessionsLocked copies both maps under h.mu; readers never take it.
func (h *liveHub) publishSessionsLocked() {
	view := &liveHubView{sessions: make(map[string]*liveSession, len(h.sessions)), initializing: make(map[string]chan struct{}, len(h.initializing))}
	for key, ls := range h.sessions {
		view.sessions[key] = ls
	}
	for key, ready := range h.initializing {
		view.initializing[key] = ready
	}
	h.view.Store(view)
}

// drop removes ls from the hub unless a newer session already replaced it.
func (h *liveHub) drop(key string, ls *liveSession) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions[key] == ls {
		delete(h.sessions, key)
		h.publishSessionsLocked()
	}
}

func (ls *liveSession) isStopped() bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.stopped
}

// stop ends the session's writes: its pending timer is cancelled and never
// re-armed, and a hosted session's daemon copy is released (its file
// renders again).
func (ls *liveSession) stop() {
	ls.revokeAdmission()
	ls.halt()
	_ = ls.outputRates.Close()
	ls.closeObservedLog()
	if ls.slot != nil {
		ls.slot.Close()
	}
}

// closeObservedLog drains appends admitted before halt. Intake takes ringMu
// under mu, so halt must release mu before this lock is acquired.
func (ls *liveSession) closeObservedLog() {
	ls.ringMu.Lock()
	defer ls.ringMu.Unlock()
	_ = ls.observedLog.Close()
}

// halt marks the session stopped and cancels its timer; it reports whether
// the session was running.
func (ls *liveSession) halt() bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	was := !ls.stopped
	ls.stopped = true
	ls.publishAdmissionLocked()
	ls.due = time.Time{}
	if ls.timer != nil && ls.timer.Stop() {
		if done, ok := ls.effects[ls.timerEffect]; ok {
			close(done)
			delete(ls.effects, ls.timerEffect)
		}
	}
	return was
}

// close ends every session of the hub when its server closes
// (Server.Close): a hosted session writes its snapshot file once more, so a
// later reader (a restarted daemon, or the daemon once the copy is gone)
// starts from the last state, and releases the daemon's copy.
func (h *liveHub) close() {
	h.mu.Lock()
	h.closed = true
	pending := make([]chan struct{}, 0, len(h.initializing))
	for _, ready := range h.initializing {
		pending = append(pending, ready)
	}
	h.mu.Unlock()
	for _, ready := range pending {
		<-ready
	}
	h.mu.Lock()
	sessions := make([]*liveSession, 0, len(h.sessions))
	for _, ls := range h.sessions {
		sessions = append(sessions, ls)
	}
	h.sessions = nil
	h.publishSessionsLocked()
	h.closed = true
	h.mu.Unlock()
	for _, ls := range sessions {
		ls.finish()
	}
}

// finish stops the session; a hosted one flushes its snapshot file first
// and then releases its slot, before revoking admission.
func (ls *liveSession) finish() {
	defer ls.revokeAdmission()
	defer func() { _ = ls.outputRates.Close(); ls.closeObservedLog() }()
	if ls.isStopped() {
		return
	}
	if ls.slot == nil {
		ls.halt()
		return
	}
	ls.repoMu.Lock()
	var repo *wslive.Repo
	if ls.repo != nil {
		r := *ls.repo
		repo = &r
	}
	ls.repoMu.Unlock()
	ls.writeMu.Lock()
	err := ls.withSlotOwner(func() error {
		// Admission was checked while running under writeMu and ownership.
		// Halt and capture the final state before another snapshot writer enters.
		if !ls.halt() {
			return nil
		}
		ls.mu.Lock()
		snap := ls.state.Snapshot(currentLiveSeams().now().UnixMilli())
		var rate *wslive.OutputRate
		if ls.pendingOutputRate != nil {
			copy := *ls.pendingOutputRate
			rate = &copy
		}
		ls.mu.Unlock()
		snap.Repo = repo
		data, err := json.Marshal(snap.ForDisk())
		if err != nil {
			return err
		}
		if err := writeLiveSnapshot(ls.dir, data); err != nil {
			return err
		}
		return ls.outputRates.Append(rate)
	})
	ls.halt()
	ls.writeMu.Unlock()
	if err != nil && !errors.Is(err, errLiveAdmissionRetired) {
		ls.debug("dashboard.snapshot_write_error", map[string]any{"error": err.Error()})
	}
	ls.slot.Close()
}

// liveSessionDir returns the registry directory that holds the live stores
// of the session behind sessionKey, or false when nothing may be written for
// it: not a top-level lead session, its dashboard.enabled off, or no daemon
// state directory.
func (s *Server) liveSessionDir(sessionKey string) (string, bool) {
	entry, found := s.lookupSession(sessionKey)
	if !found {
		return "", false
	}
	return s.liveSessionDirOf(sessionKey, entry)
}

// liveSessionDirOf is liveSessionDir for a session whose entry the caller
// already resolved (intake, from the intake cache).
func (s *Server) liveSessionDirOf(sessionKey string, entry sessionEntry) (string, bool) {
	if !entry.isTopLevelLead() || !s.liveDashboardEnabled(sessionKey) {
		return "", false
	}
	dir, err := s.dashboard.stateDir()
	if err != nil {
		return "", false
	}
	return wsdashboard.SessionDir(dir, wsmailbox.ReplyID(sessionKey)), true
}

// liveSessionActive reports whether the live session behind sessionKey may
// still write to dir: liveSessionDir's answer for a timer, which resolves
// the session through the intake cache without touching its record (a
// timer's read is not activity), so a removed key stops the session within
// intakeRecheck. A record that exists but cannot be read right now
// (Windows: a reader meeting the record's replace in flight) keeps the
// session running: stopping it on a transient failure drops the turn state
// until the next intake, and a mail line sent meanwhile finds no tool row to
// flush.
func (s *Server) liveSessionActive(sessionKey, dir string) bool {
	entry, found, transient := s.activeSession(sessionKey)
	if transient {
		return true
	}
	if !found || !entry.isTopLevelLead() || !s.liveDashboardEnabled(sessionKey) {
		return false
	}
	current, err := s.dashboard.stateDir()
	if err != nil {
		return true
	}
	if s.live.host != nil && s.ownerPID > 0 && !s.terminalRowOwned(current, wsmailbox.ReplyID(sessionKey)) {
		return false
	}
	return wsdashboard.SessionDir(current, wsmailbox.ReplyID(sessionKey)) == dir
}

// liveDashboardEnabled is the session's dashboard.enabled for the live
// layer, which asks on every intake call (about ten a second while a reply
// streams) and every snapshot write. A resolution is trusted for
// dashboardRecheck, and config.tune drops it (forgetEnabled). A failed
// resolve keeps the last known value: reading it as off would stop the
// session, and the next intake would rebuild an empty wslive.State, losing
// the turn start, the subagent tree, and the usage figures. A session never
// resolved is off until a resolve succeeds.
func (s *Server) liveDashboardEnabled(sessionKey string) bool {
	h := &s.live
	h.enabledMu.Lock()
	cached, known := h.enabled[sessionKey]
	resolve := h.resolveEnabled
	h.enabledMu.Unlock()
	now := time.Now()
	if known && now.Sub(cached.at) < dashboardRecheck {
		return cached.on
	}
	if resolve == nil {
		resolve = s.dashboardSessionResolve
	}
	on, err := resolve(sessionKey)
	if err != nil {
		s.debugEvent("dashboard.enabled_resolve_error", map[string]any{"error": err.Error()})
		if !known {
			return false
		}
		on = cached.on
	}
	h.enabledMu.Lock()
	if h.enabled == nil {
		h.enabled = map[string]liveEnabled{}
	}
	h.enabled[sessionKey] = liveEnabled{on: on, at: now}
	h.enabledMu.Unlock()
	return on
}

func (s *Server) handleDashboardIntake(id json.RawMessage, args map[string]any) response {
	const tool = dashboardIntakeTool
	key, err := sessionStateKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// The intake cache, not key.json: this runs about ten times a second
	// while a reply streams, and a removed key stops it within
	// intakeRecheck.
	entry, found := s.intakeSession(key)
	if !found {
		return toolTextResponse(id, "", fmt.Errorf("%s: unknown_session: session key not found", tool))
	}
	adapter, _ := args["adapter"].(string)
	if strings.TrimSpace(adapter) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: adapter is required", tool))
	}
	rawEvents, ok := args["events"].([]any)
	if !ok {
		return toolTextResponse(id, "", fmt.Errorf("%s: events must be an array of event objects", tool))
	}
	dir, ok := s.liveSessionDirOf(key, entry)
	if !ok {
		return toolTextResponse(id, "dashboard off: nothing recorded\n", nil)
	}

	ls, created, err := s.attachLiveSession(key, dir, entry)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if ls == nil {
		return toolTextResponse(id, "dashboard off: terminal ownership changed\n", nil)
	}
	if created {
		s.seedWorkerRows(ls)
	}
	optional := false
	for _, raw := range rawEvents {
		if obj, ok := raw.(map[string]any); ok && obj["reasoningSummary"] != nil {
			optional = true
		}
	}
	capable := s.summaryCapable(ls)
	if optional && len(rawEvents) != 1 {
		return toolTextResponse(id, "", fmt.Errorf("reasoning summary requires one bounded event per intake record"))
	}
	o := s.intakeOrder()
	ordered := o != nil && o.enabled()
	var release func()
	var ownerErr error
	if optional && (!capable || adapter != s.currentHarness()) {
		return toolTextResponse(id, "", fmt.Errorf("reasoning summary not negotiated by this receiver"))
	}
	if optional || (ordered && capable) {
		var err error
		release, err = s.lockSummaryOwner(ls)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		// A previously admitted open turn has reserved the last pending slot:
		// its real end still freezes in RAM while an older commit retries.
		ls.mu.Lock()
		finishing := false
		if len(rawEvents) == 1 {
			if obj, ok := rawEvents[0].(map[string]any); ok && obj["kind"] == wslive.KindTurnEnd {
				finishing = ls.state.Snapshot(currentLiveSeams().now().UnixMilli()).Lead.ReasoningSummary != nil
			}
		}
		ls.mu.Unlock()
		if optional && !finishing {
			if err = ls.summaryStore().Available(); err != nil {
				release()
				return toolTextResponse(id, "", err)
			}
		}
	}
	// Keep an already admitted summary fence through the append. Ordinary
	// intake uses the same fence as every other conversation barrier.
	if release == nil {
		release, ownerErr = s.lockLiveRingOwner(key, ls.dir, ls.slot)
	}
	now := currentLiveSeams().now().UnixMilli()
	var (
		ring     []wslive.RingEntry
		observed []wslive.ObservedRecord
		problems []string
		applied  int
		changed  bool
		urgent   bool
		// agentOnly stays true while every change is a subagent's own.
		agentOnly bool
		reset     bool
	)
	ls.mu.Lock()
	changed = ls.state.SetAdapter(adapter)
	agentOnly = !changed
	for i, raw := range rawEvents {
		ev, derr := decodeLiveEvent(raw)
		if derr == nil {
			var res wslive.Result
			res, derr = ls.state.Apply(ev, now)
			if derr == nil {
				applied++
				changed = changed || res.Changed
				urgent = urgent || res.Urgent
				if res.Changed || len(res.Ring) > 0 {
					agentOnly = agentOnly && agentOnlyEvent(ev)
				}
				if ev.Kind == wslive.KindTurnEnd {
					// A flush point of the hosted file (liveSession.fire).
					ls.flushNow = true
				}
				reset = reset || ev.Kind == wslive.KindReset
				observed = append(observed, res.Observed...)
				if res.OutputRate != nil {
					copy := *res.OutputRate
					ls.pendingOutputRate = &copy
				}
				for _, entry := range res.Ring {
					if entry.SummaryHistory != nil {
						wslive.PrepareSummaryRing(res.Ring)
						break
					}
				}
				for _, entry := range res.Ring {
					if entry.SummaryHistory != nil {
						// Freeze the real turn before ordinary acceptance. No whole
						// batch/tools/reply retry is attached to this candidate.
						if err := ls.summaryStore().Register(entry); err != nil {
							problems = append(problems, "summary storage failure: "+err.Error())
						}
					} else {
						ring = append(ring, entry)
					}
				}
				continue
			}
		}
		problems = append(problems, fmt.Sprintf("event %d: %v", i, derr))
	}
	if changed {
		seams := currentLiveSeams()
		delay := seams.debounce
		switch {
		case urgent:
			delay = seams.debounceUrgent
		case agentOnly:
			delay = seams.debounceAgent
		}
		ls.dirty = true
		ls.scheduleLocked(delay)
	}
	if hook := currentLiveSeams().beforeIntakeRing; hook != nil {
		hook()
	}
	ls.ringMu.Lock()
	ls.mu.Unlock()
	if err := ls.observedLog.Append(observed); err != nil {
		s.debugEvent("dashboard.model_evidence_write_error", map[string]any{"error": err.Error()})
	}
	s.appendSessionRingOwned(key, ls, ring, ownerErr == nil)
	ls.ringMu.Unlock()
	if release != nil {
		release()
	}
	ls.retrySummaryCommits()
	if reset {
		s.seedWorkerRows(ls)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "ok: %d of %d events applied\n", applied, len(rawEvents))
	b.WriteString("accepts: " + strings.Join(wslive.OptionalKinds, ", ") + ", " + wslive.TaskCountsCapability)
	if capable && ls.summaryStore().Available() == nil {
		b.WriteString(", " + wslive.ReasoningSummaryCapability)
	}
	b.WriteByte('\n')
	for _, p := range problems {
		b.WriteString("skipped " + p + "\n")
	}
	return toolTextResponse(id, b.String(), nil)
}

// admitLiveSession uses the hosting daemon's serialization directly rather
// than sending an HTTP request back to that same daemon.
func (s *Server) admitLiveSession(dir, key string) error {
	if s.registrationAdmission(key, dir) != nil {
		return nil
	}
	if host, ok := s.live.host.(interface {
		PromoteSession(context.Context, string) (bool, error)
	}); ok {
		_, err := host.PromoteSession(context.Background(), wsmailbox.ReplyID(key))
		return err
	}
	return currentLiveSeams().admit(context.Background(), filepath.Dir(filepath.Dir(dir)), wsmailbox.ReplyID(key), sessionHotOptions{endpoint: s.endpoint, debug: s.debugEvent})
}

// attachLiveSession obtains admission before any registration lock or ring slot
// can create hot storage. Subsequent batches reuse the attached generation.
func (s *Server) attachLiveSession(key, dir string, entry sessionEntry) (*liveSession, bool, error) {
	releaseAttach := s.live.lockAttachment(key)
	defer releaseAttach()
	old := s.live.existing(key)
	proof := s.registrationAdmission(key, dir)
	renew := old == nil || old.dir != dir || old.isStopped() || !old.hasAdmission()
	if renew {
		if proof == nil {
			if err := s.admitLiveSession(dir, key); err != nil {
				if old != nil && old.dir == dir {
					old.mu.Lock()
					if !old.stopped {
						old.refused = true
						old.publishAdmissionLocked()
					}
					old.mu.Unlock()
				}
				return nil, false, err
			}
		}
	}
	// Retire replaced state before taking registration ownership.
	if old != nil && old.dir != dir && !old.isStopped() {
		old.stop()
	}
	var releaseRow func()
	if s.live.host != nil && s.ownerPID > 0 {
		stateDir := filepath.Dir(filepath.Dir(dir))
		var err error
		releaseRow, err = wsdashboard.LockRegistration(stateDir, wsmailbox.ReplyID(key))
		if err != nil {
			return nil, false, err
		}
		if !s.terminalRowOwned(stateDir, wsmailbox.ReplyID(key)) {
			releaseRow()
			if old := s.live.existing(key); old != nil {
				old.stop()
			}
			return nil, false, nil
		}
	}
	ls, created := s.live.session(key, dir, entry.root, func() { s.dashboardNudge(key) }, func() bool { return s.liveSessionActive(key, dir) }, s.debugEvent)
	if created {
		if s.summaryCapable(ls) {
			ls.owner = func() (func(), error) { return s.lockSummaryOwner(ls) }
			ls.publish = func(snap wslive.Snapshot) { s.publishSummaryOwned(ls, snap) }
			ls.summaryStore().SetWake(ls.slot.RingAppended)
			ls.summaryStore().SetRecovery(ls.recoverSummaryCommits)
		}
	}
	if releaseRow != nil {
		releaseRow()
	}
	if renew {
		ls.mu.Lock()
		if !ls.stopped {
			ls.admitted, ls.refused, ls.admittedAt, ls.rowAdmission = true, false, currentLiveSeams().now(), proof
			ls.publishAdmissionLocked()
		}
		ls.mu.Unlock()
	}
	return ls, created, nil
}

func (ls *liveSession) hasAdmission() bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.admitted && (ls.rowAdmission == nil || ls.rowAdmission.Load())
}

// canWriteAdmission reads only RAM immediately before a disk effect. The 23h
// horizon leaves a 1h margin against the daemon stamp; refusal and writes need
// not be atomic with each other.
type liveAdmissionGate struct {
	admitted, stopped, refused bool
	admittedAt                 time.Time
	row                        *atomic.Bool
}

// publishAdmissionLocked publishes an immutable RAM view while ls.mu is held.
// Disk writers may hold ringMu, so they must never take ls.mu to read the gate.
func (ls *liveSession) publishAdmissionLocked() {
	ls.writeGate.Store(&liveAdmissionGate{ls.admitted, ls.stopped, ls.refused, ls.admittedAt, ls.rowAdmission})
}

// hasRunningAdmission is the lock-free preflight used while ringMu is held.
func (ls *liveSession) hasRunningAdmission() bool {
	gate := ls.writeGate.Load()
	return gate != nil && gate.admitted && !gate.stopped && (gate.row == nil || gate.row.Load())
}

// canWriteAdmission reads the published gate without taking ls.mu under ringMu.
func (ls *liveSession) canWriteAdmission() bool {
	gate := ls.writeGate.Load()
	return gate != nil && gate.admitted && !gate.stopped && !gate.refused &&
		(gate.row == nil || gate.row.Load() || currentLiveSeams().now().Sub(gate.admittedAt) < liveAdmissionWriteHorizon)
}

func (ls *liveSession) revokeAdmission() {
	ls.mu.Lock()
	ls.admitted = false
	ls.publishAdmissionLocked()
	if ls.rowAdmission != nil {
		ls.rowAdmission.Store(false)
	}
	ls.mu.Unlock()
}

// agentOnlyEvent reports an event that moves only a subagent's own row (and
// the subagent counts the page derives from the rows): an agent event that
// names an agent. Its snapshot write may wait debounceAgent. A permission
// prompt, a lead-level agent event (the lead's batches), a status event, and
// every other kind go out at the usual latency.
func agentOnlyEvent(ev wslive.Event) bool {
	return ev.Kind == wslive.KindAgent && ev.AgentID != ""
}

func decodeLiveEvent(raw any) (wslive.Event, error) {
	var ev wslive.Event
	if _, ok := raw.(map[string]any); !ok {
		return ev, errors.New("not an object")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return ev, err
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		return ev, fmt.Errorf("malformed event: %v", err)
	}
	return ev, nil
}

// scheduleLocked arranges a snapshot write within delay, keeping an earlier
// pending deadline. ls.mu is held.
func (ls *liveSession) scheduleLocked(delay time.Duration) {
	if ls.stopped || ls.quiescing {
		return
	}
	due := time.Now().Add(delay)
	if !ls.due.IsZero() && !due.Before(ls.due) {
		return
	}
	if ls.timer != nil && ls.timer.Stop() {
		if done, ok := ls.effects[ls.timerEffect]; ok {
			close(done)
			delete(ls.effects, ls.timerEffect)
		}
	}
	ls.due = due
	if ls.effects == nil {
		ls.effects = map[uint64]chan struct{}{}
	}
	ls.timerEffect++
	id := ls.timerEffect
	ls.effects[id] = make(chan struct{})
	ls.timer = time.AfterFunc(delay, func() {
		defer func() {
			ls.mu.Lock()
			if done, ok := ls.effects[id]; ok {
				close(done)
				delete(ls.effects, id)
			}
			ls.mu.Unlock()
		}()
		ls.fire()
	})
}

// fire hands the snapshot over, and arms the heartbeat unless a change is
// already pending. On the direct path it writes the snapshot file and
// nudges, every time; a hosted session publishes it to its slot and writes
// the file only at a flush point (the flush clock in the file comment). A
// session that went inactive (its dashboard key turned off, or its
// directory moved) is stopped instead, so the heartbeat neither writes for a
// key-off session nor keeps a session that no intake drives reading live
// forever: the next intake call starts it afresh.
func (ls *liveSession) fire() {
	if !ls.active() {
		ls.stop()
		ls.onStop()
		return
	}
	// Fenced owners retain state and re-arm without filesystem work or logs.
	if !ls.canWriteAdmission() {
		ls.mu.Lock()
		ls.due = time.Time{}
		ls.scheduleLocked(currentLiveSeams().heartbeat)
		ls.mu.Unlock()
		return
	}
	ls.retrySummaryCommits()
	seams := currentLiveSeams()
	now := seams.now()
	ls.mu.Lock()
	ends := ls.state.BatchesEnded()
	ls.mu.Unlock()
	repo, repoChanged := ls.currentRepo(now, ends)
	ls.writeMu.Lock()
	ls.mu.Lock()
	ls.due = time.Time{}
	if ls.stopped {
		// Closed meanwhile (finish wrote the last state).
		ls.mu.Unlock()
		ls.writeMu.Unlock()
		return
	}
	snap := ls.state.Snapshot(now.UnixMilli())
	var outputRate *wslive.OutputRate
	if ls.pendingOutputRate != nil {
		copy := *ls.pendingOutputRate
		outputRate = &copy
	}
	write := true
	// The flush clock before this write, restored when it fails.
	wasFlushNow, wasLastFlush := ls.flushNow, ls.lastFlush
	if ls.slot != nil {
		ls.dirty = ls.dirty || repoChanged
		write = ls.flushNow || (ls.dirty && now.Sub(ls.lastFlush) >= seams.heartbeat)
		if write {
			// Cleared before the write, so a change landing during it
			// marks the state dirty again.
			ls.dirty, ls.flushNow, ls.lastFlush = false, false, now
		}
	}
	ls.mu.Unlock()
	snap.Repo = repo
	if ls.slot != nil {
		if ls.publish != nil {
			ls.publish(snap)
		} else {
			_ = ls.withSlotOwner(func() error { ls.slot.Publish(snap); return nil })
		}
	}
	var err error
	if write {
		var data []byte
		data, err = json.Marshal(snap.ForDisk())
		if err == nil {
			err = ls.withSlotOwner(func() error {
				if err := writeLiveSnapshot(ls.dir, data); err != nil {
					return err
				}
				return ls.outputRates.Append(outputRate)
			})
		}
	}
	ls.writeMu.Unlock()
	switch {
	case err != nil:
		if !errors.Is(err, errLiveAdmissionRetired) {
			ls.debug("dashboard.snapshot_write_error", map[string]any{"error": err.Error()})
		}
		if ls.slot != nil && write {
			// Not on disk yet: the next fire or heartbeat tries again.
			ls.mu.Lock()
			ls.dirty = true
			ls.flushNow = ls.flushNow || wasFlushNow
			if ls.lastFlush.Equal(now) {
				ls.lastFlush = wasLastFlush
			}
			ls.mu.Unlock()
		}
	case write && ls.slot == nil:
		ls.nudge()
	}
	ls.mu.Lock()
	if write && err == nil && outputRate != nil && ls.pendingOutputRate != nil && *ls.pendingOutputRate == *outputRate {
		ls.pendingOutputRate = nil
	}
	if ls.due.IsZero() {
		ls.scheduleLocked(seams.heartbeat)
	}
	ls.mu.Unlock()
}

// currentRepo is the session root's cached repo read at now, and whether
// this call read it afresh with a different result. It reads when it never
// read, or when its read is a heartbeat interval old and a tool batch ended
// since it (ends, the state's BatchesEnded, moved).
func (ls *liveSession) currentRepo(now time.Time, ends uint64) (*wslive.Repo, bool) {
	ls.repoMu.Lock()
	defer ls.repoMu.Unlock()
	seams := currentLiveSeams()
	changed := false
	if ls.repo == nil || (now.Sub(ls.repoAt) >= seams.heartbeat && ends != ls.repoEnds) {
		repo := wslive.CleanRepo(seams.readRepo(ls.root))
		changed = ls.repo == nil || *ls.repo != repo
		ls.repo, ls.repoAt, ls.repoEnds = &repo, now, ends
	}
	repo := *ls.repo
	return &repo, changed
}

// repoReadTimeout bounds one session's git reads.
const repoReadTimeout = 5 * time.Second

// Leave cheap refs a live budget when a worktree scan times out, preserving
// the old branch-first partial result without exceeding the overall bound.
const repoStatusTimeout = 3 * time.Second

// readSessionRepo reads root's folder, branch standing, and working-tree
// counts; a root that is not a repository has the folder alone. A failed
// working-tree read leaves the counts zero, so the page shows no change chip
// while the branch and sync still show.
func readSessionRepo(root string) wslive.Repo {
	return readSessionRepoWith(wsgit.ExecRunner{}, root)
}

func readSessionRepoWith(runner wsgit.Runner, root string) wslive.Repo {
	repo := wslive.Repo{Folder: filepath.Base(root)}
	if root == "" {
		repo.Folder = ""
		return repo
	}
	ctx, cancel := context.WithTimeout(context.Background(), repoReadTimeout)
	defer cancel()
	if runner == nil {
		runner = wsgit.ExecRunner{}
	}
	statusCtx, stopStatus := context.WithTimeout(ctx, repoStatusTimeout)
	out, err := runner.RunGit(statusCtx, root, "--no-optional-locks", "status", "--porcelain=v2", "--branch", "--ahead-behind", "--untracked-files=normal")
	stopStatus()
	if err != nil {
		// Preserve branch data when only the working-tree read failed.
		st, ok := wsgit.BranchSync(ctx, runner, root)
		if ok {
			repo.Branch, repo.Upstream, repo.Ahead, repo.Behind = st.Head, st.Upstream, st.Ahead, st.Behind
			if st.Head == "" {
				repo.Branch, repo.Detached = st.OID, true
			}
		}
		return repo
	}
	st := wsgit.ParseStatus(out)
	if st.Branch.OID == "" || st.Branch.OID == "(initial)" {
		return repo
	}
	repo.Branch, repo.Upstream, repo.Ahead, repo.Behind = st.Branch.Head, st.Branch.Upstream, st.Branch.Ahead, st.Branch.Behind
	if st.Branch.Head == "(detached)" {
		short, err := runner.RunGit(ctx, root, "rev-parse", "--short", "HEAD")
		if err != nil || strings.TrimSpace(string(short)) == "" {
			return wslive.Repo{Folder: repo.Folder}
		}
		repo.Branch, repo.Detached = strings.TrimSpace(string(short)), true
	}
	for _, file := range st.ChangedFiles {
		x, y := file.IndexStatus, file.WorktreeStatus
		switch {
		case file.Status == "?":
			repo.Untracked++
		case file.Status == "!":
		case x == "U" || y == "U" || file.Status == "AA" || file.Status == "DD":
			repo.Modified++
		default:
			if x != "." && x != "" {
				repo.Staged++
			}
			if y != "." && y != "" {
				repo.Modified++
			}
		}
	}
	return repo
}

func writeLiveSnapshot(dir string, data []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create live snapshot dir: %w", err)
	}
	return currentLiveSeams().writeSnapshot(wslive.SnapshotPath(dir), data)
}

// lockLiveRingOwner selects the conversation writer's ownership fence. Call
// before taking liveSession.mu or ringMu; callers retain it through append.
func (s *Server) lockLiveRingOwner(sessionKey, dir string, slot wsdashboard.HostedSlot) (func(), error) {
	if owner, ok := slot.(wsdashboard.LiveSlotOwner); ok {
		o := s.intakeOrder()
		if s.ownerPID > 0 && o != nil {
			return s.lockLiveOwner(&liveSession{dir: dir, replyID: wsmailbox.ReplyID(sessionKey), slot: slot})
		}
		if release, owned := owner.LockOwner(); owned {
			return release, nil
		}
		return nil, fmt.Errorf("live connection generation retired")
	}
	return func() {}, nil
}

// admitRingWrite runs before any ownership, reducer, or ring-order lock.
// A stopped attachment cannot fence a newly admitted standalone write.
func (s *Server) admitRingWrite(key, dir string) (*liveSession, bool) {
	attached := s.live.existing(key)
	if attached != nil && attached.dir != dir {
		attached = nil
	}
	if s.live.daemonAdmission {
		return attached, true
	}
	if attached == nil || !attached.hasRunningAdmission() {
		if err := s.admitLiveSession(dir, key); err != nil {
			s.debugEvent("dashboard.ring_admission_error", map[string]any{"error": err.Error()})
			return nil, false
		}
		if attached != nil {
			gate := attached.writeGate.Load()
			if gate == nil || gate.stopped || !gate.admitted {
				attached = nil
			}
		}
	}
	return attached, true
}

// appendLiveRing writes entries under the hosted owner lock. Callers holding
// mu or ringMu must instead acquire ownership first and use the owned variant.
func (s *Server) appendLiveRing(sessionKey, dir string, slot wsdashboard.HostedSlot, entries []wslive.RingEntry) (int, bool) {
	attached, admitted := s.admitRingWrite(sessionKey, dir)
	if !admitted {
		return 0, false
	}
	release, err := s.lockLiveRingOwner(sessionKey, dir, slot)
	if err != nil {
		return 0, false
	}
	defer release()
	return s.appendLiveRingOwned(sessionKey, dir, slot, entries, attached)
}

// appendLiveRingOwned reports the committed prefix without acquiring ownership.
// attached is captured before taking ownership or reducer/ring locks.
func (s *Server) appendLiveRingOwned(sessionKey, dir string, slot wsdashboard.HostedSlot, entries []wslive.RingEntry, attached *liveSession) (int, bool) {
	if attached != nil && !attached.canWriteAdmission() {
		return 0, false
	}
	n, err := currentLiveSeams().appendRing(wslive.RingDir(dir), entries)
	if err != nil {
		s.debugEvent("dashboard.ring_write_error", map[string]any{"error": err.Error()})
	}
	if n > 0 {
		if slot != nil {
			slot.RingAppended()
		} else {
			s.dashboardNudge(sessionKey)
		}
	}
	return n, err == nil
}

// appendSessionRingOwned requires ringMu, never mu, and an ownership attempt
// made before either lock. A failed fence still drains into the retry buffer.
// Only the uncommitted tool suffix retries; other entries remain best effort.
func (s *Server) appendSessionRingOwned(key string, ls *liveSession, entries []wslive.RingEntry, owned bool) bool {
	entries = append(ls.unwritten, entries...)
	ls.unwritten = nil
	if len(entries) == 0 {
		return true
	}
	n, ok := 0, false
	if owned {
		n, ok = s.appendLiveRingOwned(key, ls.dir, ls.slot, entries, ls)
	}
	if !ok {
		for _, entry := range entries[n:] {
			if entry.Kind == wslive.RingTools {
				ls.unwritten = append(ls.unwritten, entry)
			}
		}
		const retryCap = 256
		if dropped := len(ls.unwritten) - retryCap; dropped > 0 {
			ls.unwritten = append([]wslive.RingEntry(nil), ls.unwritten[dropped:]...)
			s.debugEvent("dashboard.ring_retry_dropped", map[string]any{"dropped": dropped})
		}
	}
	return ok
}

// recordLiveMail adds a mail line to the session's conversation ring for
// each mailbox history entry just written, while the session's dashboard is
// on and it is a top-level lead. keys are those entries' history file names,
// in order; an entry whose history write failed has no key and its line no
// expansion.
func (s *Server) recordLiveMail(sessionKey string, entries []mailboxHistoryEntry, keys []string) {
	if len(entries) == 0 {
		return
	}
	dir, ok := s.liveSessionDir(sessionKey)
	if !ok {
		return
	}
	// The lead's tool calls finished since its last conversation entry come
	// first. The state is taken under mu and the ring written under ringMu,
	// as intake does, so the entries land in the order they were made. A
	// hosted session without MCP live state may still hold writer retries.
	ls := s.live.existing(sessionKey)
	var ring []wslive.RingEntry
	var release func()
	var ownerErr error
	if ls != nil {
		release, ownerErr = s.lockLiveRingOwner(sessionKey, ls.dir, ls.slot)
		if release != nil {
			defer release()
		}
		ls.mu.Lock()
		ring = ls.state.FlushTools()
		if len(ring) > 0 {
			// Pending completions changed the snapshot's tool counters.
			ls.dirty = true
			ls.scheduleLocked(currentLiveSeams().debounce)
		}
		ls.ringMu.Lock()
		ls.mu.Unlock()
		defer ls.ringMu.Unlock()
		if hook := currentLiveSeams().beforeMailRing; hook != nil {
			hook()
		}
	}
	ring = append(ring, mailRingLines(sessionKey, entries, keys)...)
	if ls != nil {
		s.appendSessionRingOwned(sessionKey, ls, ring, ownerErr == nil)
	} else {
		s.appendHostedRing(sessionKey, dir, ring)
	}
}

// mailRingLines is the conversation-ring mail line of each mailbox history
// entry of sessionKey; keys are the entries' history file names, in order.
func mailRingLines(sessionKey string, entries []mailboxHistoryEntry, keys []string) []wslive.RingEntry {
	lines := make([]wslive.RingEntry, 0, len(entries))
	for i, e := range entries {
		// The ring reaches the browser: scrub the body before the title cap.
		title := mailboxHistoryTitle(wslive.ScrubSessionKeys(e.Body, sessionKey))
		line := wslive.RingEntry{
			Kind:      wslive.RingMail,
			Direction: e.Direction,
			Peer:      e.Counterparty,
			Title:     title,
			BodyBytes: len(e.Body),
		}
		if i < len(keys) {
			line.HistoryKey = keys[i]
		}
		lines = append(lines, line)
	}
	return lines
}
