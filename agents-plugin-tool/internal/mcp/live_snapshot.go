package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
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
