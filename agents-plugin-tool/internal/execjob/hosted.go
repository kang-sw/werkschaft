package execjob

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsracegroup"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Hosted runs the exec jobs of hosted sessions: one holder per job, so a
// job outlives the daemon that started it; output in memory rings, read
// back from the holder's own ring after a daemon restart; metadata in a
// HostedStore written at start, payload admission and end; terminal status
// copied outside the holder's directory (ExitDir), so it survives an older
// daemon's cleanup of a holder it does not know. Safe for concurrent use.
type Hosted struct {
	bash            *bashGuard
	scriptRemove    func(string) error // Unexported test seam; nil uses os.Remove.
	dev             devHostedState     // Build-tag launch env state; empty in release builds.
	outputHook      func()             // Test seam: after an append releases outputMu, before h.mu.
	remoteCleanupMu sync.Mutex         // Serializes cleanup-proof persistence and retry.
	hudLockMu       sync.Mutex         // Serializes source reconciliation, never lifecycle tracking.
	hudLockRevision uint64
	hud             hostedHUD // Protected by mu; secret is immutable after construction.

	opts        HostedOptions
	rings       *OutputRings
	lockMu      sync.Mutex
	lockTracked map[string]LockMeta
	// lockOrphans retains unowned holder identities until their domains are empty.
	lockOrphans map[string]HostedJobRow

	background  sync.WaitGroup
	closeOnce   sync.Once
	closeErr    error
	mu          sync.Mutex
	endSeq      uint64
	retention   retentionIndex
	jobs        map[string]*hostedJob
	evicted     map[string]hostedEviction // Evicted ID to owner and cause; protected by mu.
	evictedIDs  [hostedEvictedCap]string
	evictedNext int
	byHolder    map[string]*hostedJob
	// deleting holds the ids of the jobs the job cap dropped whose row
	// delete has not succeeded (still under way, or failed): a holder's end
	// for one of them leaves the exit copy to the delete, the id draw skips
	// them, and admit retries their delete and counts them toward the job
	// cap, so a failing store bounds them. deleteGen numbers the claims.
	deleting  map[string]*tombstone
	deleteGen uint64
	// retiring counts, per exec id, a predecessor's holders Start is
	// stopping whose id no live job records (one no job owns, or one of an
	// ended job): the holder may still write the exit copy at that id's
	// path, so the id is not drawn, its ended job not pruned, and both count
	// toward the job cap until the stop is confirmed (retireOld).
	retiring        map[string]int
	started         bool
	closed          bool
	retry           *time.Timer
	cancelSweep     func() bool
	cancelWaitSweep func() bool
	lastColdGC      time.Time
	lastColdGCBytes int64
	// quit closes with Close: it ends the retried holder stops
	// (retryRetire).
	quit         chan struct{}
	replayCtx    context.Context
	cancelReplay context.CancelFunc
	// ownerFences are the conversations whose new jobs are refused (a close
	// in progress); rootFences the worktrees being released, removed or
	// acquired, each with its live fences. Both under mu.
	ownerFences map[string]bool
	// agentFences are tree-stop fences, independent of ownerFences: each
	// fence taken by FenceAgentOwners holds its owners here until its own
	// release runs, so nested tree stops lift only their own holds and a
	// close fence neither grants nor revokes an agent fence. Under mu.
	agentFences map[string][]*agentFenceHold
	rootFences  map[string]*rootFence
	// race is the exec.locked race_group coordinator and grant server.
	race hostedRace
}

// tombstone is a dropped job whose row delete has not succeeded.
type tombstone struct {
	holder string
	// claim is the delete under way for the id (its claim number), 0 when
	// none: one delete at a time owns a tombstone, from fencing its job's
	// row writes through the copy's removal or the claim's release, so a
	// retry never deletes the row of a later job under the same id.
	claim uint64
}

// HostedOptions configures Hosted. Holders, Store and Sessions are
// required.
type HostedOptions struct {
	// Metadata history policy overrides; zero selects the defaults.
	// MaxResidentBytes excludes output RAM, which is governed by Ring.
	MaxResidentBytes int64
	// HistoryTTL bounds finished metadata age independently of output residency.
	HistoryTTL                       time.Duration
	MaxHistoryJobs, MinOwnerRetained int
	// LockBinary is the native controller executable. LockRoot and
	// LockProfileFile optionally isolate the shared lock root and lane profile.
	// Locks is a display-only projection; the holder owns the controller.
	LockBinary, LockRoot, LockProfileFile string
	// LockSSHProgram overrides SSH only for controller integration fixtures.
	LockSSHProgram string
	Locks          LockProjector
	// LockHosts reads configured queue totals from RAM, even if Locks is nil.
	LockHosts func() []LockHost
	// LockFinished runs once after a locked job's terminal row is persisted,
	// with no Hosted mutex held. It must return promptly. Restored terminal
	// rows have already finished and are not emitted again.
	LockFinished func(LockFinish)
	Holders      HostedHolders
	Store        HostedStore
	// ColdStore is optional; Hosted owns and closes it after draining output.
	ColdStore ColdOutputStore
	Sessions  HostedSessions
	// ExitDir holds each job holder's exit copy (wsholder.LaunchSpec.ExitCopy),
	// one file per job, named by its exec id.
	ExitDir string
	// Log receives diagnostics; nil discards them.
	Log io.Writer
	// Window replaces HostedWindow (a test seam); Now replaces time.Now.
	Window time.Duration
	Now    func() time.Time
	// Ring replaces RAM geometry; JobBytes bounds the stderr parse tail.
	Ring RingOptions
	// LiveTokens supplies the daemon's live credentials, masked by exact value
	// in the output every reader and notice gets; the stores keep raw bytes.
	// Nil leaves Ring.LiveTokens in effect.
	LiveTokens wsredact.LiveLookup
	// TotalBytes is a legacy RAM budget test seam.
	JobBytes, TotalBytes int64
	// RetireRetryMin and RetireRetryMax replace the bounds of the delay
	// between retried holder stops and reconcile scans (a test seam; zero
	// keeps retireRetryMin and retireRetryMax).
	RetireRetryMin, RetireRetryMax time.Duration
	// DeadlineAfter schedules local deadlines, output sweeps and exclusive
	// wait checks. It runs f once after d on its own goroutine and returns
	// a cancel that reports false once f has started. Nil uses time.AfterFunc.
	DeadlineAfter func(d time.Duration, f func()) (cancel func() bool)
	// OnRunning asks observers to reread owner liveness and HUD state
	// after admission, spawn, end and notice updates. A synchronous
	// completion also refreshes liveness before Launch returns, possibly
	// before the exit path saves the row. Calls can overlap and run without
	// h.mu or h.lockMu held. The callback must return promptly.
	OnRunning func()
	// RaceClock drives the race_group tie-break window; nil uses real time.
	RaceClock wslockremote.Clock
	// RaceScore rates a race_group candidate host's congestion (lower keeps
	// the candidate); nil scores every candidate equal. It runs under the
	// race coordinator's lock, so it must be cheap and must not call back
	// into Hosted.
	RaceScore func(profile, lane string) float64
}

// stopAttempt is one in-flight stop of a job: its owner asks the holder and
// every other stop of the job waits on done and reads err, which the owner
// wrote before closing done.
type stopAttempt struct {
	done chan struct{}
	err  error
}

type hostedJob struct {
	// outputMu fences accepted appends against snapshots. Never acquire h.mu
	// while holding it: ingestion releases outputMu before updating the HUD.
	outputMu                        sync.Mutex
	outputPending                   int
	scriptCleaning                  bool
	metadataBytes                   int64
	retentionGlobal, retentionOwner retentionLink
	hudSummary                      *HostedSummary // Last indexed base summary; protected by h.mu.

	remoteCleanupPending bool // Proof is census-ineligible until a terminal store write succeeds.
	// durableRemoteUnverifiedTerminal is set (atomically, after a successful
	// terminal Put in save, or at restore from a loaded row) when a known
	// terminal remote snapshot with a safe profile, a domain and empty
	// cleanup reached the store. The census rechecks the live row before it
	// may mark a survivor, so a later ack or pending transition still wins.
	// Atomic so publication never takes h.mu while saveMu is held and the
	// census never acquires saveMu.
	durableRemoteUnverifiedTerminal atomic.Bool

	remoteCancelAddress, remoteCancelToken string
	// raceToken and raceAddress are a race_group sibling's memory-only grant
	// secret and endpoint (never stored). raceLostWinner marks a sibling
	// the coordinator lost before its gate (OnLose). raceEnded and raceDisp
	// record its one coordinator End and the notice Disposition it returned.
	// All under h.mu.
	raceToken, raceAddress string
	raceLostWinner         string
	raceEnded              bool
	raceDisp               wsracegroup.Disposition
	lastOutputAt           int64 // Memory-only activity time; restored jobs fall back to their start.
	// endSeq is the order the jobs ended in this daemon (0 for a restored
	// row), the tie-break of equal EndedAt.
	endSeq uint64
	// restoredTerminal is immutable: metadata retries preserve its durable previews.
	restoredTerminal bool
	// previewStored records that terminal previews are persisted in Store (set
	// under saveMu after a successful terminal Put with tails; restoredTerminal
	// implies true).
	previewStored atomic.Bool
	row           HostedJobRow
	out           *JobOutput
	done          chan struct{}
	// real holds the resolved root and working directory of a running row
	// an older daemon stored without them (restoredPlaces at restore, a
	// fallback the row does not persist). Read under h.mu by the worktree
	// fence, never rewritten.
	real []string
	// lastSeq is the last holder record taken: a replay after a daemon
	// restart starts from the ring's first record again.
	lastSeq uint64
	// Restored Core jobs accept records only from their recovery attachment.
	recovering      bool
	recoveryStarted bool
	recoveryExit    *wsholder.Event
	// stdinOpen: the job's stdin takes exec.write. writeMu orders the
	// writes, so an eof closes it only once its holder took the eof.
	stdinOpen bool
	// stdinUnknown: a rejoined job whose holder has not reported its
	// stdin yet (not attached); a write asks the listing again first.
	stdinUnknown bool
	writeMu      sync.Mutex
	// stopping records a stop in flight; its first cause chooses the end state.
	stopping bool
	// lockStopOutcome captures queued/running before stop changes the state.
	lockStopOutcome string
	// origin is who launched the job (OriginUser, or "" for an agent's),
	// set at admission; rowLocked stores it as HostedJobRow.Origin and a
	// restart restores it from there.
	origin string
	// scriptPath is a spilled Bash script; Start restores it from the script directory.
	scriptPath string
	// dev is a build-tag artifact claimed with scriptPath under scriptCleaning;
	// empty in release builds.
	dev devJobState
	// stopIntent: the stop that set stopping was the user's (stopByUser).
	// The first stop to set stopping decides it; it clears with stopping
	// when the holder did not go. userStopped commits it where the job
	// ends HostedStopped while it is set (endLocked): a stop that did not
	// end the job, or a job that ended another way first, is never marked.
	// stopOwed: the marked end owes the owner a notice (a job already
	// converted to async, past its launch); stopNotice is that notice's
	// outcome (StopNotice*), written under noticeMu (which orders its
	// admission) and h.mu, read under h.mu. None of these is stored: a
	// restart loses them.
	stopIntent     bool
	timeoutIntent  bool
	restored       bool
	cancelDeadline func() bool
	deadlineRetry  time.Duration
	// stopAttempt is the stop whose holder stop is in flight; it is the
	// only caller that asks the holder, and a stop that finds it joins it
	// (stop). Set and cleared under h.mu.
	stopAttempt *stopAttempt
	userStopped bool
	stopOwed    bool
	stopNotice  string
	noticeMu    sync.Mutex
	delivering  bool
	// deliveringC is open while a delivery (completion or user-stop) is in
	// flight and closed, under mu, once its outcome is recorded. A tree
	// stop settling this job waits on it without mu, so an outcome that
	// lands after the stop began is suppressed instead of retried, while
	// mail the outcome already admitted stays admitted.
	deliveringC chan struct{}
	// wakeSuppressed is set by StopAgentOwner before it stops and settles
	// the job: no new completion or user-stop wake starts while it is set,
	// and an in-flight wake whose admission did not land (deferred or
	// failed) is recorded suppressed/closed rather than retried. It is
	// cleared when the settle finishes, so a job whose stop failed and
	// that ends later wakes normally. Under mu; agent-origin jobs only.
	wakeSuppressed bool
	// Wait reminders have their own in-memory admission state under h.mu.
	// They never hold up a completion or a user-stop notice.
	waitInFlight bool
	// waitC is open while an exclusive-wait reminder is in flight and
	// closed, under mu, when it finishes; a tree-stop settle waits on it
	// like deliveringC.
	waitC    chan struct{}
	waitStep int
	// noticeHold keeps the owner live from the terminal transition through
	// the first notice attempt, including any wait for ID publication.
	// Protected by h.mu and never restored or reacquired for retries.
	noticeHold bool
	// publishing: a converted job's id is being handed to its caller; its
	// completion notice waits for that (deliver), so the id is out first.
	publishing bool
	// starting: Launch admitted the job and has not handed its process to
	// the holder yet; a stop then ends the job at once, and Launch, seeing
	// the end, never spawns. spawned is open while that hand-over runs; a
	// stop waits for it, so the process it starts is the one it ends.
	starting bool
	spawned  chan struct{}
	// holderPinned: a holder launched for j may run without j recording
	// it: set from j's admission until j records the holder, and kept
	// when j ended meanwhile (a stop during the launch). That holder writes
	// the exit copy at j's id's path as it goes, so j is not pruned, and
	// its id not reused, until the holder is confirmed gone
	// (retireHolder). Under h.mu.
	holderPinned bool
	// rev numbers j's row snapshots for the store (snapLocked, under h.mu);
	// saveMu orders their writes and saved is the last one written, so a
	// snapshot taken before the job's end never lands after it. A dropped
	// job's saved is the maximum: nothing writes its row again.
	rev           uint64
	saveMu        sync.Mutex
	saveErr       error
	saved         uint64
	storeInserted bool // Protected by saveMu; a successful Put established the row.
	// endStored: a terminal row of j is in the store (under saveMu). Until
	// then j's exit copy stays, and exitCopyOwed records that its removal
	// waits for that store write (or the row's delete, which removes it).
	endStored    bool
	exitCopyOwed bool
}

// NewHosted loads the stored jobs: finished ones with their output preview,
// running ones waiting for their holder's replay (Start).
func NewHosted(opts HostedOptions) (*Hosted, error) {
	if opts.Holders == nil || opts.Store == nil || opts.Sessions == nil {
		return nil, errors.New("hosted exec needs holders, a store, and sessions")
	}
	if opts.MaxResidentBytes <= 0 {
		opts.MaxResidentBytes = HostedMaxResidentBytes
	}
	if opts.HistoryTTL <= 0 {
		opts.HistoryTTL = hostedHistoryTTL
	}
	if opts.MaxHistoryJobs <= 0 {
		opts.MaxHistoryJobs = HostedMaxHistoryJobs
	}
	if opts.MinOwnerRetained <= 0 {
		opts.MinOwnerRetained = HostedMinOwnerRetained
	}
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	if opts.Window <= 0 {
		opts.Window = HostedWindow
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.DeadlineAfter == nil {
		opts.DeadlineAfter = func(d time.Duration, f func()) func() bool {
			return time.AfterFunc(d, f).Stop
		}
	}
	if opts.RetireRetryMin <= 0 {
		opts.RetireRetryMin = retireRetryMin
	}
	if opts.RetireRetryMax <= 0 {
		opts.RetireRetryMax = retireRetryMax
	}
	if opts.JobBytes <= 0 {
		opts.JobBytes = hostedJobBytes
	}
	if opts.Ring.Now == nil {
		opts.Ring.Now = opts.Now
	}
	if opts.Ring.RAMBytes == 0 && opts.TotalBytes > 0 {
		opts.Ring.RAMBytes = opts.TotalBytes
	}
	if opts.LiveTokens != nil {
		opts.Ring.LiveTokens = opts.LiveTokens
	}
	opts.Ring.Cold = opts.ColdStore
	opts.Ring.Logf = func(format string, args ...any) { fmt.Fprintf(opts.Log, "exec: "+format+"\n", args...) }
	opts.Ring.Hydrate = hostedHydrator(opts)
	h := &Hosted{bash: localBash, opts: opts, rings: NewOutputRings(opts.Ring), jobs: map[string]*hostedJob{}, byHolder: map[string]*hostedJob{}, deleting: map[string]*tombstone{}, retiring: map[string]int{}, quit: make(chan struct{})}
	h.initHUD()
	h.devInit()
	h.race = newHostedRace(h)
	if _, err := rand.Read(h.hud.secret[:]); err != nil {
		h.rings.CloseCold()
		return nil, fmt.Errorf("initialize exec HUD cursor: %w", err)
	}
	var rows []HostedJobRow
	var err error
	lazy, isLazy := opts.Store.(LazyHostedStore)
	if isLazy {
		rows, err = lazy.LoadMeta()
	} else {
		rows, err = opts.Store.Load()
	}
	if err != nil {
		h.rings.CloseCold()
		return nil, fmt.Errorf("load hosted exec jobs: %w", err)
	}
	slices.SortFunc(rows, func(a, b HostedJobRow) int { return compareRetentionAge(&hostedJob{row: a}, &hostedJob{row: b}) })
	for _, row := range rows {
		j := &hostedJob{row: row, done: make(chan struct{}), endStored: row.Terminal(), restored: !row.Terminal(), restoredTerminal: row.Terminal()}
		if remoteUnverifiedTerminalRow(row) {
			j.durableRemoteUnverifiedTerminal.Store(true)
		}
		// Only OriginUser is kept: an empty (older daemon's) or unknown
		// stored origin reads as an agent's job. j.origin is the one copy.
		if row.Origin == OriginUser {
			j.origin = OriginUser
		}
		j.row.Origin = ""
		if row.Terminal() {
			j.previewStored.Store(true)
		}
		if row.Terminal() {
			j.out = h.rings.NewRestoredJob(row.ID, row.Written)
		} else {
			j.out = h.resumeOutput(row)
		}
		if row.Terminal() {
			if !isLazy {
				h.rings.Restore(j.out, row.Written, row.Tails[StreamStdout], row.Tails[StreamStderr], row.Tails[StreamCombined])
			}
			close(j.done)
		} else if row.HolderID != "" {
			// stdin waits for the live holder's report (Start, or a later
			// write): the row does not record an eof exec.write sent.
			h.byHolder[row.HolderID] = j
			_, recovery := opts.Holders.(interface {
				ReplayRestored(context.Context, string) error
			})
			j.recovering = recovery && strings.HasPrefix(row.HolderID, "gc-")
			j.stdinUnknown = !row.Legacy
		}
		if !row.Terminal() && row.RealRoot == "" && row.RealCwd == "" {
			// No launch-time resolution stored: an admitted launch always
			// stores its resolved root, so only an older daemon's row lacks
			// it. Resolve now, as that daemon matched the job.
			j.real = restoredPlaces(row.Root, row.Cwd)
		}
		h.jobs[row.ID] = j
		h.retentionRefreshLocked(j)
		h.hudTouchLocked(j)
	}
	if opts.ColdStore != nil {
		if _, err := h.rings.GCNow(h.coldPolicy(true)); err != nil {
			h.logf("startup cold output GC: %v", err)
		}
		h.lastColdGC = opts.Now()
	}
	h.armOutputSweep()
	if registrar, ok := opts.Holders.(interface {
		SetDomainSurvivors(func() []wsholder.StopFailure)
	}); ok {
		registrar.SetDomainSurvivors(h.LockSurvivors)
	}
	h.replayCtx, h.cancelReplay = context.WithCancel(context.Background())
	h.syncRemoteCleanupProofs()
	if _, ok := opts.Locks.(HUDLockSource); ok {
		h.goBackground(h.watchHUDLocks)
	}
	return h, nil
}

// stdinFromHolderLocked settles a rejoined job's unknown stdin from its
// holder's listing. The holder keeps a pipe child's stdin across a daemon
// replacement and says whether an eof closed it; an attached holder that
// does not say (one that predates the field) leaves it closed, so no write
// claims success. An unattached holder (no child status) leaves it
// unknown for a later look. h.mu is held.
func stdinFromHolderLocked(j *hostedJob, info wsholder.Info) {
	var session hostedHolderSession
	if json.Unmarshal(info.Session, &session) == nil {
		j.remoteCancelAddress, j.remoteCancelToken = session.CancelAddress, session.CancelToken
	}
	if !j.stdinUnknown || info.Child == nil {
		return
	}
	j.stdinUnknown = false
	c := info.Child
	j.stdinOpen = c.State == "running" && c.InputClosed != nil && !*c.InputClosed
}

// RunningOwners counts jobs keeping each owning conversation live. This
// includes unsettled running jobs from a predecessor and jobs that ended
// here but still await their first notice admission result. Deferred retries
// do not count. It reads memory only and a nil h counts none.
func (h *Hosted) RunningOwners() map[string]int {
	out := map[string]int{}
	if h == nil {
		return out
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for owner, count := range h.hud.running {
		out[owner] = count
	}
	return out
}

// RunningAgentOwners is RunningOwners restricted to agent-origin jobs.
func (h *Hosted) RunningAgentOwners() map[string]int {
	out := map[string]int{}
	if h == nil {
		return out
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for owner, count := range h.hud.agentRunning {
		out[owner] = count
	}
	return out
}

// RunningUserOwners is RunningOwners restricted to user-origin jobs.
func (h *Hosted) RunningUserOwners() map[string]int {
	out := map[string]int{}
	if h == nil {
		return out
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for owner, count := range h.hud.userRunning {
		out[owner] = count
	}
	return out
}

// runningChanged calls OnRunning; h.mu must not be held.
func (h *Hosted) runningChanged() {
	h.syncLockJobs()
	h.hudChanged()
}

func (h *Hosted) logf(format string, args ...any) {
	fmt.Fprintf(h.opts.Log, "exec: "+format+"\n", args...)
}

// Only Core and legacy holders run hosted jobs. Keep the scan and listing
// paired so a partial shard inventory cannot defer lost-job reconciliation.
func (h *Hosted) scanExecHolders() wsholder.Listing {
	if host, ok := h.opts.Holders.(interface {
		ScanForExec()
		ListForStartup(shards bool) wsholder.Listing
	}); ok {
		host.ScanForExec()
		return host.ListForStartup(false)
	}
	h.opts.Holders.Scan()
	return h.opts.Holders.List()
}

// Start settles the jobs a predecessor left: it scans the holders, so a
// live job's holder attaches and replays its output and exit, ends a job
// whose holder is gone with the status its exit copy kept (lost without
// one), stops an exec holder no job owns, and delivers the pending
// completion notices. Run it after the sessions' side has started, since a
// notice for a conversation that side does not know yet is dropped.
func (h *Hosted) Start() {
	h.syncLockJobs()
	h.sweepScripts()
	h.devStart()
	listing := h.scanExecHolders()
	// An incomplete listing may omit a holder that still runs: a job whose
	// holder it omits is only ended by an exit copy, never lost on the
	// listing's word, and is reconciled once a scan reads every holder.
	settleLost := !listing.Incomplete
	live := map[string]bool{}
	for _, info := range listing.Holders {
		live[info.ID] = true
		execID, ok := ExecHolderID(info.Session)
		if !ok {
			continue
		}
		h.mu.Lock()
		j := h.jobs[execID]
		owned := j != nil && j.row.HolderID == info.ID
		ended := owned && j.row.Terminal()
		var pidRow HostedJobRow
		var pidRev uint64
		if owned && !ended {
			stdinFromHolderLocked(j, info)
			pidsChanged := h.holderPIDsLocked(j, info)
			advisoryChanged := info.Child != nil && info.ID == j.row.HolderID && h.cpuAdvisoryLocked(j, info.Child.CPUAdvisory)
			if pidsChanged || advisoryChanged {
				pidRow, pidRev = h.snapLocked(j)
			}
		}
		if !owned || ended {
			// Reserved before the jobs are published (this start returns).
			// A launch refused after Close leaves this reservation until
			// the next daemon retires the surviving holder.
			h.retiring[execID]++
		}
		h.mu.Unlock()
		if pidRev != 0 {
			h.save(j, pidRow, pidRev)
		}
		switch {
		case !owned:
			h.rememberOrphanLock(info)
			// Launched and never recorded (a crash between the holder's
			// start and the first row), or of a job this daemon pruned.
			h.logf("stopping exec holder %s: no job owns it", info.ID)
			h.goBackground(func() { h.retireOld(execID, info.ID) })
		case owned && !ended && info.Attached && info.Child != nil && info.Child.State == "none":
			// A correlated launch may have committed its holder before
			// Spawn. No command reached a holder that reports no child.
			h.failStart(j, info.ID, errors.New("exec: the daemon ended before the command started"))
		case ended:
			// Its job's end was stored, and the daemon went before the
			// holder's stop.
			h.goBackground(func() { h.retireOld(execID, info.ID) })
		}
	}
	h.mu.Lock()
	var gone []*hostedJob
	var replay []*hostedJob
	var stopped []*hostedJob
	for _, j := range h.jobs {
		switch {
		case j.row.Terminal():
			// A user stop before Start still awaits its first attempt.
			// deliverPending handles only retries for these notices.
			if j.stopOwed && j.noticeHold {
				stopped = append(stopped, j)
			}
		case live[j.row.HolderID]:
			replay = append(replay, j)
		default:
			gone = append(gone, j)
		}
	}
	firstStart := !h.started
	h.started = true
	h.mu.Unlock()
	// A holder the manager attached before this sink took events replays
	// its ring now. Core recovery uses a fresh attachment and waits until
	// the ordered sink has drained its replay fence before settling exits.
	var unsettled []*hostedJob
	for _, j := range replay {
		if err := h.replayHolder(j.row.HolderID); err != nil {
			h.logf("replay holder %s: %v", j.row.HolderID, err)
			unsettled = append(unsettled, j)
		}
	}
	for _, j := range gone {
		if !h.endFromExitCopy(j, settleLost) {
			h.logf("job %s: its holder is not listed and the holder census is incomplete; it stays running until a complete scan", j.row.ID)
			unsettled = append(unsettled, j)
		}
	}
	if len(unsettled) > 0 {
		h.goBackground(func() { h.reconcileUnlisted(unsettled) })
	}
	h.sweepExitCopies()
	h.deliverPending()
	for _, j := range stopped {
		h.noticeStopped(j)
	}
	h.pruneBeforeAdmit()
	h.mu.Lock()
	if !h.closed {
		for _, j := range h.jobs {
			if !j.row.Terminal() && j.row.DeadlineAt != 0 {
				h.armDeadlineLocked(j)
			}
		}
	}
	h.mu.Unlock()
	if _, ok := h.opts.Locks.(LockQueueSource); ok && firstStart {
		h.runExclusiveWaitSweep()
	}
}

// reconcileUnlisted retries missing holders and failed output recovery. A job whose
// holder is listed then replays it, and one whose holder is gone ends with
// its exit copy's status (lost without one). The jobs stay running, and
// fenced, until then. Close ends the retries.
func (h *Hosted) reconcileUnlisted(jobs []*hostedJob) {
	delay := h.opts.RetireRetryMin
	for {
		t := time.NewTimer(delay)
		select {
		case <-h.quit:
			t.Stop()
			return
		case <-t.C:
		}
		if h.quitting() {
			return
		}
		listing := h.scanExecHolders()
		if h.quitting() {
			return
		}
		if listing.Incomplete {
			delay = min(delay*2, h.opts.RetireRetryMax)
			continue
		}
		live := map[string]wsholder.Info{}
		for _, info := range listing.Holders {
			live[info.ID] = info
		}
		var unsettled []*hostedJob
		for _, j := range jobs {
			if h.quitting() {
				return
			}
			h.mu.Lock()
			ended, holder := j.row.Terminal(), j.row.HolderID
			var pidRow HostedJobRow
			var pidRev uint64
			if info, ok := live[holder]; ok && !ended {
				stdinFromHolderLocked(j, info)
				pidsChanged := h.holderPIDsLocked(j, info)
				advisoryChanged := info.Child != nil && info.ID == j.row.HolderID && h.cpuAdvisoryLocked(j, info.Child.CPUAdvisory)
				if pidsChanged || advisoryChanged {
					pidRow, pidRev = h.snapLocked(j)
				}
			}
			h.mu.Unlock()
			if pidRev != 0 {
				h.save(j, pidRow, pidRev)
			}
			if h.quitting() {
				return
			}
			switch {
			case ended:
			case live[holder].ID != "":
				if err := h.replayHolder(holder); err != nil {
					h.logf("replay holder %s: %v", holder, err)
					unsettled = append(unsettled, j)
				}
			default:
				h.endFromExitCopy(j, true)
			}
		}
		if len(unsettled) == 0 {
			return
		}
		jobs = unsettled
		delay = min(delay*2, h.opts.RetireRetryMax)
	}
}

// sweepExitCopies removes the exit copies no job row needs: a removal that
// failed, or one a predecessor never reached. A copy whose job still has a
// row, or whose row delete has not succeeded, stays.
func (h *Hosted) sweepExitCopies() {
	entries, err := os.ReadDir(h.opts.ExitDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			h.logf("sweep exit copies: %v", err)
		}
		return
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() {
			continue
		}
		h.mu.Lock()
		_, live := h.jobs[id]
		_, pending := h.deleting[id]
		h.mu.Unlock()
		if !live && !pending {
			h.removeExitCopy(id)
		}
	}
}

// endFromExitCopy ends job j, whose holder is gone, with the status its
// exit copy kept. Without a readable copy the job is lost only when
// allowLost; otherwise it stays running and endFromExitCopy reports false.
func (h *Hosted) endFromExitCopy(j *hostedJob, allowLost bool) bool {
	h.mu.Lock()
	coreHolder := strings.HasPrefix(j.row.HolderID, "gc-")
	h.mu.Unlock()
	var exit wsholder.Exit
	var raw []byte
	err := error(os.ErrNotExist)
	if !coreHolder {
		raw, err = os.ReadFile(h.exitCopyPath(j.row.ID))
	}
	if err == nil {
		err = json.Unmarshal(raw, &exit)
	}
	h.mu.Lock()
	if j.row.Terminal() {
		h.mu.Unlock()
		return true
	}
	if err != nil && !allowLost {
		h.mu.Unlock()
		return false
	}
	if err == nil {
		j.row.State = HostedExited
		if exit.Reason == "stop" && j.stopping {
			j.row.State = stoppedStateLocked(j)
		} else if h.restoredTimeoutLocked(j, exit.Reason, exit.ExitCode, exit.Signal) {
			j.row.State = HostedTimedOut
		}
		j.row.ExitCode, j.row.Signal = exit.ExitCode, exit.Signal
		if exit.Reason == "launch_failed" {
			// No process ever ran: the launch failure is the job's story, and
			// its error stands even when the exit carries no code.
			j.row.Error = launchFailedError(exit.Detail)
		} else if exit.ExitCode == nil && exit.Signal == nil && j.row.State != HostedTimedOut {
			j.row.Error = "the job's holder ended (" + exit.Reason + ") with no exit status"
		}
	} else {
		j.row.State = HostedLost
		j.row.Error = "exec job worker is no longer active: its holder is gone and left no exit status"
	}
	// A complete census can settle a vanished Core generation even when
	// recovery never attached. No subsequent exit callback must remain gated.
	j.recovering, j.recoveryStarted, j.recoveryExit = false, false, nil
	stoppedAt := ""
	if err == nil {
		stoppedAt = exit.StoppedAt
	}
	defer h.finishScriptCleanup(h.endAtLocked(j, stoppedAt))
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	h.deliverCompletion(j)
	h.noticeStopped(j)
	h.save(j, row, rev)
	h.dropExitCopy(j)
	h.runningChanged()
	return true
}

// HolderGone is the daemon's holder OnExit for an exec job's holder: the
// holder's directory is about to go, and with it the need for its exit
// copy once the job's end is stored.
func (h *Hosted) HolderGone(desc wsholder.Descriptor, exit wsholder.Exit) {
	execID, ok := ExecHolderID(desc.Session)
	if !ok {
		return
	}
	h.mu.Lock()
	j := h.jobs[execID]
	if j != nil && j.row.HolderID != desc.ID {
		// A holder of an earlier job under a reused id: the live job, and
		// the exit copy at its id's path, are not this holder's.
		current := j.row.HolderID
		h.mu.Unlock()
		h.logf("holder %s ended: job %s runs under holder %q, so it stays", desc.ID, execID, current)
		return
	}
	if j != nil {
		defer h.finishScriptCleanup(h.claimScriptLocked(j))
	}
	if b := h.byHolder[desc.ID]; b != nil && b.row.ID == execID {
		delete(h.byHolder, desc.ID)
	}
	_, pending := h.deleting[execID]
	ended := j == nil || j.row.Terminal()
	h.mu.Unlock()
	switch {
	case !ended:
		// The holder went before its exit record reached this daemon.
		h.endFromExit(j, exit)
	case j != nil:
		h.dropExitCopy(j)
	case !pending && !strings.HasPrefix(desc.ID, "gc-"):
		// The job's row delete succeeded (or no job row ever named it).
		h.removeExitCopy(execID)
	}
	// A dropped job whose row delete has not succeeded keeps its copy:
	// the delete removes it once it succeeds (forget).
}

// launchFailedError explains a child whose launch failed: the holder never
// started the process, so the exit's -1 code is not a process exit. The
// holder records the starter's error as the exit's optional Detail.
func launchFailedError(detail string) string {
	if detail != "" {
		return "launch failed: " + detail
	}
	return "launch failed"
}

// endFromExit ends running job j with the status its holder's exit.json
// kept.
func (h *Hosted) endFromExit(j *hostedJob, exit wsholder.Exit) {
	h.mu.Lock()
	if j.row.Terminal() {
		h.mu.Unlock()
		return
	}
	j.row.State = HostedExited
	if j.stopping {
		j.row.State = stoppedStateLocked(j)
	} else if h.restoredTimeoutLocked(j, exit.Reason, exit.ExitCode, exit.Signal) {
		j.row.State = HostedTimedOut
	}
	j.row.ExitCode, j.row.Signal = exit.ExitCode, exit.Signal
	if exit.Reason == "launch_failed" {
		// No process ever ran: the launch failure is the job's story, and its
		// error stands even when the exit carries no code; the generic lost
		// status below must not replace it.
		j.row.Error = launchFailedError(exit.Detail)
	} else if exit.ExitCode == nil && exit.Signal == nil && !j.stopping && j.row.State != HostedTimedOut {
		j.row.State, j.row.Error = HostedLost, "exec job worker is no longer active: its holder ended ("+exit.Reason+") with no exit status"
	}
	defer h.finishScriptCleanup(h.endAtLocked(j, exit.StoppedAt))
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	h.deliverCompletion(j)
	h.noticeStopped(j)
	h.save(j, row, rev)
	h.dropExitCopy(j)
	h.runningChanged()
}

// holderPIDsLocked repairs the Spawn handoff gap even when admission is unchanged.
// The caller holds h.mu and saves one snapshot when either identity changes.
func (h *Hosted) holderPIDsLocked(j *hostedJob, info wsholder.Info) bool {
	if j.row.LockDomain == "" || info.ID != j.row.HolderID || info.Child == nil {
		return false
	}
	changed := h.payloadPIDLocked(j, info.Child.PayloadPID)
	if j.row.PID == 0 && info.Child.State == "running" && info.Child.PID > 0 {
		j.row.PID = info.Child.PID
		changed = true
	}
	return changed
}

// payloadPIDLocked merges admission identity without changing stdin readiness.
// The caller holds h.mu and persists a snapshot only when this returns true.
func (h *Hosted) payloadPIDLocked(j *hostedJob, pid int) bool {
	if j.row.LockDomain == "" || pid <= 0 || j.row.PayloadPID == pid {
		return false
	}
	j.row.PayloadPID = pid
	return true
}

// HolderEvent takes a job holder's records (wsholder.Sink): output into the
// job's ring, the exit record as the job's end.
func (h *Hosted) HolderEvent(id string, ev wsholder.Event) {
	h.mu.Lock()
	j := h.byHolder[id]
	if j == nil {
		h.mu.Unlock()
		return
	}
	// Holder metadata is accepted before recovery replay begins. An exit
	// includes its advisory in the same terminal snapshot as the status.
	metadataChanged := false
	switch ev.Event {
	case "payload_pid", "cpu_advisory", "exec_replay_done", "exit":
		metadataChanged = h.payloadPIDLocked(j, ev.PayloadPID)
		metadataChanged = h.cpuAdvisoryLocked(j, ev.CPUAdvisory) || metadataChanged
	}
	if metadataChanged && (ev.Event != "exit" || j.recovering || j.row.Terminal() || ev.Seq != 0 && ev.Seq <= j.lastSeq) {
		row, rev := h.snapLocked(j)
		defer h.save(j, row, rev)
	}
	if j.recovering {
		switch ev.Event {
		case "exec_replay_begin":
			// A retry may replay records already accepted by an earlier
			// recovery attempt. Keep lastSeq so those bytes are not appended twice.
			j.recoveryStarted = true
		case "exec_replay_done":
			j.recovering = false
			exit := j.recoveryExit
			j.recoveryExit = nil
			h.mu.Unlock()
			if exit != nil {
				h.HolderEvent(id, *exit)
			}
			return
		case "exit":
			if j.recoveryStarted {
				copy := ev
				j.recoveryExit = &copy
			}
			h.mu.Unlock()
			return
		}
		if !j.recoveryStarted {
			h.mu.Unlock()
			return
		}
	}
	if ev.Event != "output" && ev.Event != "exit" {
		h.mu.Unlock()
		return
	}
	if ev.Seq != 0 && ev.Seq <= j.lastSeq {
		h.mu.Unlock()
		return
	}
	if ev.Seq != 0 {
		j.lastSeq = ev.Seq
	}
	if ev.Event == "output" {
		if len(ev.Data) > 0 {
			j.lastOutputAt = h.opts.Now().UnixMilli()
		}
		stream := StreamStdout
		if ev.Stream == "stderr" {
			stream = StreamStderr
		}
		// Sink delivery is serialized per holder (wsholder.Sink and
		// holderhub's entry dispatcher). Pin accepted output against retention;
		// snapshots may wait for outputMu, whose owner never needs h.mu.
		j.outputMu.Lock()
		j.outputPending++
		// Terminal never reverts. Late output must be re-sealed inside the
		// fence, before any row snapshot counts it, so the holder Ack's
		// Flush (HolderGoneDurable) commits the reopened final chunk.
		late := j.row.Terminal()
		h.mu.Unlock()
		if ev.Offset != nil && ev.CombinedOffset != nil {
			// A rejoin replays the holder's ring from its oldest record:
			// its offsets keep a reader's saved byte cursor on the same
			// bytes and mark the prefix the holder no longer has.
			h.rings.AppendAt(j.out, stream, ev.Data, *ev.Offset, *ev.CombinedOffset)
		} else {
			h.rings.Append(j.out, stream, ev.Data)
		}
		if late {
			// The late bytes reopened the sealed chunk: re-seal so it is
			// re-snapshotted and the ring's terminal state is restored
			// (lock order outputMu -> rings.mu).
			h.rings.Seal(j.out)
		}
		j.outputMu.Unlock()
		if h.outputHook != nil {
			h.outputHook()
		}
		h.mu.Lock()
		j.outputPending--
		if !j.row.Terminal() {
			h.hud.pendingOutput[j.row.ID] = j
		} else {
			// Late replay output is sequenced immediately; the active pending
			// set stays bounded by HostedMaxJobs and no global wake is sent.
			h.hudTouchLocked(j)
		}
		h.mu.Unlock()
		h.rings.WaitSpillRoom()
		return
	}
	if j.row.Terminal() {
		h.mu.Unlock()
		return
	}
	if ev.OutputBytes != nil {
		// A replay whose output records all left the holder's ring still
		// ends with the job's totals.
		h.rings.AdvanceTo(j.out, ev.StreamBytes["stdout"], ev.StreamBytes["stderr"], *ev.OutputBytes)
	}
	j.row.State = HostedExited
	if j.stopping {
		j.row.State = stoppedStateLocked(j)
	} else if h.restoredTimeoutLocked(j, ev.Reason, ev.ExitCode, ev.Signal) {
		j.row.State = HostedTimedOut
	}
	j.row.ExitCode, j.row.Signal = ev.ExitCode, ev.Signal
	if ev.Reason == "launch_failed" {
		// No process ever ran: keep the launch failure's story in the row's
		// error even though the exit carries an (invalid) -1 code.
		j.row.Error = launchFailedError(ev.Detail)
	}
	defer h.finishScriptCleanup(h.endAtLocked(j, ev.StoppedAt))
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	h.deliverCompletion(j)
	h.noticeStopped(j)
	h.save(j, row, rev)
	h.runningChanged()
	// The process ended; its holder stays until stopped, and its stop takes
	// the rest of the job's process group with it.
	h.goBackground(func() { h.stopJobHolder(j, id) })
}

func (h *Hosted) stopHolder(id string) {
	h.mu.Lock()
	j := h.byHolder[id]
	h.mu.Unlock()
	h.stopJobHolder(j, id)
}

// Keep the job reference across Stop: its OnExit callback may remove byHolder
// before Stop returns. A retained script still belongs to this job afterwards.
func (h *Hosted) stopJobHolder(j *hostedJob, id string) {
	if err := h.opts.Holders.Stop(id); err != nil &&
		(!errors.Is(err, wsholder.ErrUnknownHolder) || errors.Is(err, wsholder.ErrUnknownHolderIncomplete)) {
		h.logf("stop holder %s: %v", id, err)
		return
	}
	h.mu.Lock()
	if j != nil {
		defer h.finishScriptCleanup(h.claimScriptLocked(j))
	}
	h.mu.Unlock()
}

// retireHolder stops holder, launched for job j after j ended, and once
// it is confirmed gone removes the exit copy it left at j's id's path and
// lets j be pruned. A holder that did not go keeps j pinned, so its id is
// never reused under a copy the holder may still write, and its stop is
// retried in the background (retryRetire); the error says the first
// attempt failed.
func (h *Hosted) retireHolder(j *hostedJob, holder string) error {
	retired := func() {
		if !strings.HasPrefix(holder, "gc-") {
			h.removeExitCopy(j.row.ID)
		}
		h.mu.Lock()
		j.holderPinned = false
		defer h.finishScriptCleanup(h.claimScriptLocked(j))
		h.mu.Unlock()
		h.pruneBeforeAdmit()
	}
	if err := h.stopGone(holder); err != nil {
		h.logf("stop holder %s of ended job %s: %v; the job's id stays reserved while the stop is retried", holder, j.row.ID, err)
		h.goBackground(func() { h.retryRetire(holder, retired) })
		return fmt.Errorf("stop exec job %s's holder: %w", j.row.ID, err)
	}
	retired()
	return nil
}

// retireOld stops holder, a predecessor's holder under exec id execID
// that no live job records, and releases execID's reservation (retiring)
// once the holder is confirmed gone; a failed stop is retried
// (retryRetire).
func (h *Hosted) retireOld(execID, holder string) {
	release := func() {
		h.mu.Lock()
		if h.retiring[execID]--; h.retiring[execID] <= 0 {
			delete(h.retiring, execID)
		}
		h.mu.Unlock()
		h.pruneBeforeAdmit()
	}
	if err := h.stopGone(holder); err != nil {
		h.logf("stop exec holder %s: %v; exec id %s stays reserved while the stop is retried", holder, err, execID)
		h.retryRetire(holder, release)
		return
	}
	release()
}

// stopGone stops holder; one already gone counts as stopped.
func (h *Hosted) stopGone(holder string) error {
	if err := h.opts.Holders.Stop(holder); err != nil &&
		(!errors.Is(err, wsholder.ErrUnknownHolder) || errors.Is(err, wsholder.ErrUnknownHolderIncomplete)) {
		// Only a complete census proves absence. Retain the retirement pin and
		// domain identity when an unreadable registration may hide a live holder.
		return err
	}
	return h.reapHolderLocks(holder)
}

// retireRetryMin and retireRetryMax are the default bounds of the delay
// between retried holder stops; HostedOptions.RetireRetryMin and
// RetireRetryMax replace them per Hosted (a test seam).
const (
	retireRetryMin = time.Second
	retireRetryMax = time.Minute
)

// retryRetire retries stopping holder, doubling the delay from
// retireRetryMin up to retireRetryMax, until it is confirmed gone, and
// then runs retired. Close ends the retries: the next daemon's start stops
// the holder.
func (h *Hosted) retryRetire(holder string, retired func()) {
	delay := h.opts.RetireRetryMin
	for {
		t := time.NewTimer(delay)
		select {
		case <-h.quit:
			t.Stop()
			return
		case <-t.C:
		}
		if h.quitting() {
			return
		}
		err := h.stopGone(holder)
		if err == nil {
			retired()
			return
		}
		h.logf("stop holder %s: %v; retrying", holder, err)
		delay = min(delay*2, h.opts.RetireRetryMax)
	}
}

// resolveEndedAt parses an optional holder-recorded RFC3339/RFC3339Nano exit
// timestamp into epoch milliseconds, falling back to now when unset or invalid,
// and clamping defensively so EndedAt is never before StartedAt.
func (h *Hosted) resolveEndedAt(startedAt int64, stoppedAt string) int64 {
	var endedAt int64
	if stoppedAt != "" {
		if t, err := time.Parse(time.RFC3339Nano, stoppedAt); err == nil {
			if ms := t.UnixMilli(); ms > 0 {
				endedAt = ms
			}
		}
	}
	if endedAt <= 0 {
		endedAt = h.opts.Now().UnixMilli()
	}
	if startedAt > 0 && endedAt < startedAt {
		endedAt = startedAt
	}
	return endedAt
}

// endLocked marks j ended now and opens its waiters; a job that owes a
// notice owes it from now. h.mu is held. The caller must finish the returned
// cleanup token after releasing its entire h.mu section.
func (h *Hosted) endLocked(j *hostedJob) *scriptCleanup {
	return h.endAtLocked(j, "")
}

// endAtLocked is endLocked using an optional holder-recorded exit timestamp
// (falling back to h.opts.Now when unset or invalid). h.mu is held.
func (h *Hosted) endAtLocked(j *hostedJob, stoppedAt string) *scriptCleanup {
	h.cancelDeadlineLocked(j)
	if j.starting && j.row.LockProfile != "" {
		j.row.RemoteCleanupState = RemoteCleanupNeverStarted
	}
	// Early controller proof and pre-spawn rejection share the terminal commit
	// gate with late acknowledgements. A failed Put must leave it closed.
	if j.row.RemoteCleanupProven() {
		j.remoteCleanupPending = true
	}
	h.settleProbeLocked(j)
	// An accepted in-flight append (HolderEvent) holds outputMu without h.mu.
	// Waiting for it keeps its bytes inside the terminal seal and visible to
	// the lock-result parse (lock order h.mu -> outputMu -> rings.mu).
	j.outputMu.Lock()
	h.settleLockOutcomeLocked(j)
	h.rings.Seal(j.out)
	j.outputMu.Unlock()
	cleanup := h.claimScriptLocked(j)
	j.row.EndedAt = h.resolveEndedAt(j.row.StartedAt, stoppedAt)
	// EndedAt is milliseconds: jobs that end in one tick keep their order by
	// this sequence (the job cap drops the longest-ended first).
	h.endSeq++
	j.endSeq = h.endSeq
	j.stdinOpen = false
	if j.row.State == HostedStopped && j.stopIntent {
		// The user's stop is the one that ended it as stopped.
		j.userStopped = true
		j.stopOwed = j.row.Notify && !j.starting
	}
	if j.row.Notify && (!j.stopping || j.row.State == HostedTimedOut) && j.row.Notice == NoticeNone {
		j.row.Notice = NoticePending
	}
	if j.raceDisp.Suppress {
		// A race_group sibling that lost, or failed before its gate while
		// others race on, sends no separate mail of either kind (decisions
		// (8082), (8091)); exec.list and exec.tail carry its outcome.
		if j.row.Notice == NoticePending {
			j.row.Notice = NoticeSuppressed
		}
		j.stopOwed = false
	}
	// Any observer can reread all owners before this job reaches the
	// session. Replace its running contribution under the same lock.
	if !h.closed && (j.row.Notice == NoticePending || j.stopOwed) {
		j.noticeHold = true
		h.adjustOwnerLivenessLocked(j.row.Owner, j.origin, 1)
	}
	select {
	case <-j.done:
	default:
		close(j.done)
	}
	h.retentionRefreshLocked(j)
	h.hudTouchLocked(j)
	return cleanup
}

// rowLocked snapshots metadata only. Payload reads belong outside h.mu.
// outputMu waits for an accepted in-flight append, so the totals include it.
func (h *Hosted) rowLocked(j *hostedJob) HostedJobRow {
	j.outputMu.Lock()
	defer j.outputMu.Unlock()
	row := j.row
	row.Written = j.out.writtenSnapshot()
	row.Tails = [streamCount][]byte{}
	row.Origin = j.origin
	return row
}

// snapLocked is j's row for the store, numbered after every earlier
// snapshot. h.mu is held.
func (h *Hosted) snapLocked(j *hostedJob) (HostedJobRow, uint64) {
	h.retentionRefreshLocked(j)
	h.hudTouchLocked(j)
	j.rev++
	row := h.rowLocked(j)
	if j.publishing {
		// The id is not out yet: the stored row owes no notice.
		row.Notify, row.Notice = false, NoticeNone
	}
	return row, j.rev
}

// save stores j's snapshot row numbered rev, unless a later one is stored
// already: the writes run outside h.mu, so a running row taken before the
// job's end can reach save after the end's row did.
func (h *Hosted) save(j *hostedJob, row HostedJobRow, rev uint64) error {
	j.saveMu.Lock()
	var finish *LockFinish
	publishCleanup := false
	prune := false
	defer func() {
		j.saveMu.Unlock()
		if prune {
			h.pruneBeforeAdmit()
		}
		if publishCleanup {
			h.runningChanged()
		}
		if finish != nil && h.opts.LockFinished != nil {
			h.opts.LockFinished(*finish)
		}
	}()
	if rev <= j.saved {
		return j.saveErr
	}
	j.saved = rev
	if row.Terminal() && !j.restoredTerminal {
		h.rings.Flush()
	}
	var err error
	wroteTails := false
	if lazy, isLazy := h.opts.Store.(LazyHostedStore); row.Terminal() {
		if j.restoredTerminal && isLazy {
			err = lazy.PutMeta(row)
		} else {
			var tails [3][]byte
			covered := true
			for s := range tails {
				sl := j.out.rawTail(Stream(s), HostedPreviewBytes, true)
				if !previewCovered(sl) {
					covered = false
					break
				}
				tails[s] = sl.Data
			}
			if covered {
				row.Tails = tails
				wroteTails = true
				err = h.opts.Store.Put(row)
			} else if isLazy && j.previewStored.Load() {
				err = lazy.PutMeta(row)
			} else {
				for s := range row.Tails {
					row.Tails[s] = j.out.rawTail(Stream(s), HostedPreviewBytes, false).Data
				}
				wroteTails = true
				err = h.opts.Store.Put(row)
			}
		}
	} else if isLazy && (row.LockDomain != "" || row.CPUAdvisory.CPUTime > 0) && (j.storeInserted || j.restored) {
		err = lazy.PutMeta(row)
	} else {
		err = h.opts.Store.Put(row)
	}
	if err != nil {
		j.saveErr = err
		h.logf("store job %s: %v", row.ID, err)
		return err
	}
	j.storeInserted = true
	if remoteUnverifiedTerminalRow(row) {
		// Publish the durable-blank witness atomically: the census reads it
		// under h.mu without ever taking saveMu, and this store never takes
		// h.mu, so neither side blocks the other during the Put above.
		j.durableRemoteUnverifiedTerminal.Store(true)
	}
	if wroteTails {
		j.previewStored.Store(true)
	}
	j.saveErr = nil
	if row.RemoteCleanupProven() {
		h.mu.Lock()
		// A newer acknowledgement may have changed the proof while Put ran.
		// Only the state actually committed by this snapshot becomes eligible.
		if j.remoteCleanupPending && j.row.RemoteCleanupState == row.RemoteCleanupState {
			j.remoteCleanupPending = false
			h.hudProofChangedLocked(j)
			if h.jobs[j.row.ID] == j {
				h.hudAppendLocked(h.hudIdentityLocked(j))
			}
			publishCleanup = true
		}
		h.mu.Unlock()
	}
	if row.Terminal() && !j.endStored {
		j.endStored = true
		if row.LockDomain != "" {
			f := h.lockFinish(row)
			finish = &f
		}
		if j.exitCopyOwed {
			j.exitCopyOwed = false
			h.removeExitCopy(row.ID)
		}
	}
	prune = row.Terminal()
	if row.Terminal() {
		h.scheduleColdGC()
	}
	return nil
}

// dropExitCopy removes j's exit copy once a terminal row of j is stored.
// Until then the copy stays: a successor daemon that still reads the
// running row ends the job from the copy's status instead of as lost, and
// the next stored terminal row (save) or the row's delete (forget) removes
// it.
func (h *Hosted) dropExitCopy(j *hostedJob) {
	if strings.HasPrefix(j.row.HolderID, "gc-") {
		return
	}
	j.saveMu.Lock()
	defer j.saveMu.Unlock()
	if j.endStored {
		h.removeExitCopy(j.row.ID)
		return
	}
	j.exitCopyOwed = true
}

// removeExitCopy removes job id's exit copy; a failure stays for the next
// start's sweep (sweepExitCopies).
func (h *Hosted) removeExitCopy(id string) {
	if err := os.Remove(h.exitCopyPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		h.logf("remove job %s's exit copy: %v", id, err)
	}
}

// claimLocked starts a delete claim: the caller owns the tombstones it
// marks with the returned number. h.mu is held.
func (h *Hosted) claimLocked() uint64 {
	h.deleteGen++
	return h.deleteGen
}

// claimRetriesLocked claims every tombstone no delete owns, for a retry.
// h.mu is held.
func (h *Hosted) claimRetriesLocked() ([]string, uint64) {
	var ids []string
	claim := h.claimLocked()
	for id, t := range h.deleting {
		if t.claim == 0 {
			t.claim = claim
			ids = append(ids, id)
		}
	}
	return ids, claim
}

// ownedLocked keeps the ids whose tombstone claim still holds. h.mu is
// held.
func (h *Hosted) ownedLocked(ids []string, claim uint64) []string {
	var out []string
	for _, id := range ids {
		if t := h.deleting[id]; t != nil && t.claim == claim {
			out = append(out, id)
		}
	}
	return out
}

// forget marks dropped jobs never to be written again, then deletes the
// rows of ids, whose tombstones claim owns: a write already under way
// finishes before the delete. Only a delete that succeeded removes their
// exit copies and their tombstones; after a failure the rows and copies
// stay together for a successor, and the claim is released for the next
// admit's retry.
func (h *Hosted) forget(dropped []*hostedJob, ids []string, claim uint64) {
	for _, j := range dropped {
		j.saveMu.Lock()
		j.saved = ^uint64(0)
		j.saveMu.Unlock()
	}
	// Fenced: from here a release exposes the ids to a retry. Any exit
	// short of the tombstones' removal (a failed delete, or a panic the
	// caller recovers) releases the claim.
	settled := false
	defer func() {
		if settled {
			return
		}
		h.mu.Lock()
		for _, id := range h.ownedLocked(ids, claim) {
			h.deleting[id].claim = 0
		}
		h.mu.Unlock()
	}()
	h.mu.Lock()
	ids = h.ownedLocked(ids, claim)
	h.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	if err := h.opts.Store.Delete(ids...); err != nil {
		h.logf("drop finished jobs: %v", err)
		return
	}
	h.rings.DeleteCold(ids...)
	// Still claimed, so still reserved: no job under these ids can own
	// the copies yet.
	for _, id := range ids {
		h.removeExitCopy(id)
	}
	h.mu.Lock()
	for _, id := range h.ownedLocked(ids, claim) {
		delete(h.deleting, id)
	}
	settled = true
	h.mu.Unlock()
}

func (h *Hosted) exitCopyPath(id string) string {
	return filepath.Join(h.opts.ExitDir, id+".json")
}

// HostedLaunch is one launch.
type HostedLaunch struct {
	// ExecLockedAvailable controls the recommendation, never CPU monitoring.
	ExecLockedAvailable bool
	// Lock wraps the approved payload in a holder-owned controller.
	Lock  *LockSpec
	Probe *ProbeSpec
	// Owner is the conversation the connection's trusted binding names.
	Owner string
	Tool  string
	// Root is the session's root the call's session_key granted. Cwd has
	// passed the lexical check against it.
	Root, Cwd string
	// ReadOnly requires the resolved cwd to remain inside the resolved root
	// or one of ExtraRoots.
	ReadOnly bool
	// ExtraRoots are canonical parent-granted directories outside Root that
	// the cwd may lie in (Reach.Roots).
	ExtraRoots []string
	// Argv is what runs; Argv[0] is resolved on Environ's PATH.
	Argv []string
	// Display is the command as the approval and the listing show it;
	// Command and Shell are a shell launch's line and shell.
	Display, Command, Shell string
	// Environ is the job's whole environment; Env is the call's own overlay
	// in it, which the approval shows.
	Environ []string
	Env     map[string]string
	// Stdin is written at the start, then stdin closes. StdinSet also
	// records an explicitly empty input.
	Stdin    []byte
	StdinSet bool
	// StdinOpen keeps stdin open for Write. It requires a new-style launch
	// without Stdin.
	StdinOpen bool
	Async     bool
	// Legacy launches keep the legacy key and reply shape.
	Legacy bool
	// Window overrides the execution window of this launch (zero keeps the
	// daemon's).
	Window time.Duration
	// Timeout is a local launch's deadline, measured from its process start
	// (the hand-over to its holder): when it passes, the job is stopped
	// through its holder like exec.stop and ends HostedTimedOut, whether its
	// call is still in the window, converted to async, or async from the
	// start, and whether or not its stdin is open. Zero arms none. Launch
	// refuses a negative Timeout, and any Timeout with Lock or Probe (a
	// remote probe keeps its own remote deadline, ProbeSpec.TimeoutSec).
	Timeout time.Duration
	// CheckGen makes ExpectGen binding (zero is a real generation): a
	// conversation that has reopened since the caller decided refuses the
	// launch.
	ExpectGen uint64
	CheckGen  bool
	// UserApproved marks a launch the user explicitly asked for through a
	// trusted dashboard route (the composer's `!`): it is its own one-use
	// approval, and the agent's approval policy is neither asked nor changed.
	// Only in-process callers set it; no tool argument reaches it.
	UserApproved bool
	// ApproveModel is the originating harness's one-use approval, paired
	// with BindJob so the exact model invocation is recorded before launch.
	ApproveModel func(context.Context, HostedCall, bool) (explicit bool, err error)
	// ModelAuthority checks the live model binding before a recorded launch.
	ModelAuthority func() (immediate bool, err error)
	// CurrentReach reads live grants from memory under LockExecAuthority.
	// It must not acquire the admission guard again or the hosted job mutex.
	CurrentReach func() Reach
	// requestedPrograms preserves bare names before executable resolution.
	requestedPrograms []string
	// admittedPaths are a read-only launch's resolved path operands and
	// the rule that admitted each (confineOperands); the spawn-lock
	// re-check holds the read-root ones to CurrentReach.
	admittedPaths []admittedPath
	// OnConvert runs once when a still-running job converts to async, before
	// the job owes its completion notice, so a caller can make the exec id
	// visible ahead of the first notice admission: the job is not eligible for
	// a notice, in memory or in its stored row, until it returns. A job that
	// ends first converts nothing and never calls it. An error is logged and
	// leaves the ordinary notice as the one delivery (a lead decision: a refused
	// publication falls back to the ordinary notice as the single delivery), so
	// the callback must be all-or-nothing: it returns an error only when nothing
	// reached the owner or the client, never after a partial publication.
	OnConvert func(HostedView) error
	// BindJob commits a trusted caller's association with the allocated
	// job before its holder launch. A failed binding prevents the launch.
	BindJob func(jobID string) error
	// Origin is who launched it: OriginUser for the composer's own `!`
	// command, else (empty) the agent's tool. Kept in memory for the job
	// list and the stop notice's route.
	Origin string
}

// HostedOutcome is how a launch call ended.
type HostedOutcome int

const (
	// OutcomeDone: the job ended inside the window.
	OutcomeDone HostedOutcome = iota + 1
	// OutcomeAsync: async; the call returned at once.
	OutcomeAsync
	// OutcomeConverted: the window passed (or the daemon began a
	// replacement) with the job still running; it goes on as async.
	OutcomeConverted
)

// HostedView is a snapshot of one job.
type HostedView struct {
	HostedJobRow
	Outcome       HostedOutcome
	LockState     string
	QueuePosition int
	LockQueue     LockQueueCounts `json:"-"`
	LockHosts     []LockHost      `json:"-"`
	FetchStatus   *wslock.FetchStatus
}

// ErrExecNotFound answers an exec id the caller cannot see.
var ErrExecNotFound = errors.New("exec job not found")

// ErrExecEvicted identifies a job removed from retained history.
// It preserves the not-found contract for existing callers.
var ErrExecEvicted = fmt.Errorf("exec job evicted from retained history: %w", ErrExecNotFound)

// goBackground admits work only before Close fences admission. Add and the
// closed check share mu, so no Add can race Close's Wait. Refused work leaves
// holders alive for the next daemon's Start.
func (h *Hosted) goBackground(fn func()) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.background.Add(1)
	go func() { defer h.background.Done(); fn() }()
	return true
}

func (h *Hosted) quitting() bool {
	select {
	case <-h.quit:
		return true
	default:
		return false
	}
}

// Close joins admitted background work before closing its dependencies.
// The jobs keep running under their holders for the next daemon.
func (h *Hosted) Close() error {
	var released bool
	h.closeOnce.Do(func() {
		h.mu.Lock()
		close(h.quit)
		if h.cancelReplay != nil {
			h.cancelReplay()
		}
		h.closed = true
		if h.cancelSweep != nil {
			h.cancelSweep()
		}
		if h.cancelWaitSweep != nil {
			h.cancelWaitSweep()
		}
		for _, j := range h.jobs {
			h.cancelDeadlineLocked(j)
			// Close suppresses attempts waiting for Start or ID publication.
			// An admission already in progress releases its own hold.
			if !j.delivering && h.releaseNoticeHoldLocked(j) {
				released = true
			}
		}
		if h.retry != nil {
			h.retry.Stop()
		}
		h.mu.Unlock()
		raceErr := h.closeRace()
		h.background.Wait()
		var lockErr error
		if closer, ok := h.opts.Locks.(io.Closer); ok {
			lockErr = closer.Close()
		}
		h.rings.CloseCold()
		var coldErr error
		if h.opts.ColdStore != nil {
			coldErr = h.opts.ColdStore.Close()
		}
		h.closeErr = errors.Join(coldErr, h.opts.Store.Close(), lockErr, raceErr)
	})
	// Only owner counts changed. The lock projector is already closed.
	if released && h.opts.OnRunning != nil {
		h.opts.OnRunning()
	}
	return h.closeErr
}
