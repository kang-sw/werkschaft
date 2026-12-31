package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// DefaultPollInterval is the stamp-check backstop for known non-ended rows.
const DefaultPollInterval = 5 * time.Minute

// indexClockInterval preserves the previous liveness-check cadence. Between
// safety scans only an expiry/recovery of known evidence needs a targeted read.
const indexClockInterval = 30 * time.Second

// SessionData is what a SessionSource reads from one session's stores.
type SessionData struct {
	// HasBoard reports whether the session has a whiteboard.
	HasBoard bool
	// CountPolicy is the board's open policy and check items (the amber
	// "answer needed" count), which the sessions index shows beside the
	// board link; zero without a board.
	CountPolicy int
	// OpenAskIDs is the space-separated set of currently open policy/check
	// IDs from the same board read. A string keeps Session comparable.
	OpenAskIDs string
	// OpenUnheldAskIDs is OpenAskIDs without daemon-held items (the same
	// in-memory hold set as CountPolicy), for rail attention and companions.
	// It is an in-daemon projection and is not persisted in the session index.
	OpenUnheldAskIDs string
	CountUnheldAcks  int
	OpenAckIDs       string
	// Fingerprint changes whenever anything the source read changed, so the
	// index can tell a re-read that found a change from one that did not.
	Fingerprint string
	// NonLiveFingerprint and LiveStores retain the two independent fingerprint
	// parts for a live-only reread. They are retained in the derived session index.
	NonLiveFingerprint string
	LiveStores         LiveStoreFingerprint
	// SnapshotUpdatedAt is the live snapshot's updatedAt (its writer's last
	// write or heartbeat); zero when the session has no readable snapshot.
	SnapshotUpdatedAt time.Time
	// SnapshotStaleAt is the first instant the already-read snapshot is stale.
	// Zero means no snapshot evidence. The derived index retains this deadline.
	SnapshotStaleAt time.Time
	// Resumable reports a session whose record names the harness
	// conversation behind it (its harness reported one at login), which
	// the daemon needs to take the session over from a terminal.
	Resumable bool
}

// SessionSource reads a registered session's on-disk stores. With no error,
// ok distinguishes a valid identity from genuine absence or mismatch. An
// error is transient: the index retains its last good entry and retries on
// the next polling backstop, even when that entry is ended.
type SessionSource interface {
	ReadSession(reg Registration) (data SessionData, ok bool, err error)
}

// LiveSessionSource refreshes only live stores, retaining the last full read's
// record/board/mailbox evidence. The index supplies a previous successful read;
// cold sessions and changed registration identities still use ReadSession.
type LiveSessionSource interface {
	ReadLiveSession(reg Registration, previous SessionData, stores LiveStores) (SessionData, bool, error)
}

// SweepSessionSource is an optional SessionSource used during Index.Refresh()
// sweeps so sessions share sweep-scoped memos while keeping each session's
// cache invalidation on the safety backstop.
type SweepSessionSource interface {
	ReadSessionSweep(reg Registration, sweep *RefreshSweep) (SessionData, bool, error)
}

// RefreshSweep is sweep-scoped state passed to SweepSessionSource during an
// Index.Refresh() safety sweep and discarded when the sweep finishes.
type RefreshSweep struct {
	mu        sync.Mutex
	memo      map[string]string
	initial   bool
	sequences registrationSnapshot
	deferred  []string
}

// MemoString returns the cached string for key within this sweep, computing it
// once with build on the first request.
func (s *RefreshSweep) MemoString(key string, build func() string) string {
	if s == nil {
		return build()
	}
	s.mu.Lock()
	if val, ok := s.memo[key]; ok {
		s.mu.Unlock()
		return val
	}
	s.mu.Unlock()
	val := build()
	s.mu.Lock()
	if s.memo == nil {
		s.memo = map[string]string{}
	}
	if existing, ok := s.memo[key]; ok {
		s.mu.Unlock()
		return existing
	}
	s.memo[key] = val
	s.mu.Unlock()
	return val
}

// SessionForgetter is an optional interface of a SessionSource that keeps
// per-session caches: the daemon calls ForgetSession once a session left
// the index, so they do not outlive it.
type SessionForgetter interface {
	ForgetSession(replyID string)
}

// Session is one entry of the session index. It carries the reply-id and
// never the session key.
type Session struct {
	Registration
	// Live is Registration.Live at the time the index was read.
	Live     bool
	HasBoard bool
	// Hidden comes only from the dashboard sidecar, never Registration.
	// Lifecycle is derived without changing liveness or retention behavior.
	Hidden    bool
	Lifecycle SessionLifecycle
	// CountPolicy is SessionData.CountPolicy as of the last read.
	CountPolicy int
	// OpenAskIDs is SessionData.OpenAskIDs as of the last read.
	OpenAskIDs string
	// OpenUnheldAskIDs is SessionData.OpenUnheldAskIDs as of the last read.
	OpenUnheldAskIDs string
	CountUnheldAcks  int
	OpenAckIDs       string
	// Resumable is SessionData.Resumable as of the last read.
	Resumable bool
	// Label is the session's display label as of the last read
	// (label_route.go), empty when it has none.
	Label string
	// SnapshotUpdatedAt ages the session's live snapshot (SessionData). A
	// change of it alone is a heartbeat, not a session change: it does not
	// raise Rev.
	SnapshotUpdatedAt time.Time
	// Rev increases each time a re-read finds the session changed.
	Rev uint64
}

func (s Session) equal(other Session) bool {
	if !s.Registration.equal(other.Registration) {
		return false
	}
	s.Registration, other.Registration = Registration{}, Registration{}
	return s == other
}

// withClosedAt calls into the runner; callers must not hold x.mu.
func (x *Index) withClosedAt(reg Registration) Registration {
	if x.opts.ClosedAt != nil {
		reg = registrationClosedAt(reg, x.opts.ClosedAt(reg.ReplyID))
	}
	return reg
}

// IndexOptions configures NewIndex.
type IndexOptions struct {
	// OnListed receives valid directory names from the initial hot listing.
	OnListed func([]string)

	// SessionIndex caches derived rows; nil preserves file-only startup.
	SessionIndex SessionIndexStore
	// Dir is the daemon state directory holding the session registry.
	Dir    string
	Source SessionSource
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
	// OnChange is called, outside the index lock, with the reply-id of each
	// session a re-read found changed, added, or removed. It runs on the
	// re-read's goroutine under that session's lane, so calls for different
	// sessions may run concurrently, and calls for one session never do.
	OnChange func(replyID string)
	// OnHydrated runs under the row lane, outside the index lock, when pending
	// store hydration completes without a change that would call OnChange.
	// It lets deferred store hooks finish without waking public views.
	OnHydrated func(replyID string)
	// OnRemove is called, under the index lock, with the last registration
	// of each session a re-read or purge removes from the index. It must not
	// block or call back into the index.
	OnRemove func(replyID string, last Registration)
	// LabelLookup returns a session's display label from memory when set
	// (SQLite-backed daemons); nil falls back to reading label.json on disk.
	LabelLookup func(replyID string) string
	// Log receives one line per session added to or removed from the index;
	// nil discards them.
	Log io.Writer
	// OwnedLive reports whether this daemon's runner serves session id as an
	// open conversation. Such a session's liveness is memory: its
	// registration.json heartbeat is never rewritten, so the index treats it
	// as beating now (effective). Nil keeps every session heartbeat-read.
	// Daemon start binds this to the runner's OwnsLive, including its parked
	// sentinel; it is never persisted Registration.Hosted nor snapshot-owner
	// bookkeeping. While it reports ownership, in-process registration writes
	// keep entry.raw current synchronously (registrationChanged), point reads
	// including full ones may reuse that raw row, and RefreshKnown skips its
	// directory stat. Out-of-band edits or deletion are deferred until
	// ownership drops; memory reads preserve the last observed directory
	// stamp so the first unowned backstop or sweep still detects them.
	OwnedLive func(replyID string) bool
	// OwnedParked is the subset of OwnedLive consisting of processless, turnless
	// parked children whose liveness must use their raw registration rather than
	// the owned-live heartbeat projection.
	OwnedParked func(replyID string) bool
	// ClosedAt returns authoritative runner closure from memory. It is applied
	// before heartbeat ownership and every lifecycle/liveness projection.
	ClosedAt func(replyID string) string
	// ReconcileRegistration repairs a stale closed row during the initial
	// registry load, using the registration this read already obtained.
	ReconcileRegistration func(Registration) Registration
}

// effective returns reg with the heartbeat the daemon's own runner holds in
// memory: an owned, un-ended session beats now. It calls OwnedLive, so the
// caller must not hold x.mu (the runner's lock is above the index's).
func (x *Index) effective(reg Registration, now time.Time) Registration {
	var nowStamp string
	reg, _ = x.effectiveWithStamp(reg, now, &nowStamp)
	return reg
}

// effectiveWithStamp is effective for a pass over many rows at one now: the
// first owned row formats *nowStamp and later rows reuse it. It also reports
// whether the runner owns the row. Callers must not hold x.mu.
func (x *Index) effectiveWithStamp(reg Registration, now time.Time, nowStamp *string) (Registration, bool) {
	if x.opts.ClosedAt != nil {
		reg = registrationClosedAt(reg, x.opts.ClosedAt(reg.ReplyID))
	}
	if x.opts.OwnedLive != nil && reg.EndedAt == "" && x.opts.OwnedLive(reg.ReplyID) {
		if *nowStamp == "" {
			*nowStamp = now.UTC().Format(time.RFC3339)
		}
		reg.HeartbeatAt = *nowStamp
		return reg, true
	}
	return reg, false
}

// rfc3339Year reports whether now's UTC year fits RFC3339's four digits, so a
// stamp formatted from now parses back and an owned row is live without it.
func rfc3339Year(now time.Time) bool {
	year := now.UTC().Year()
	return year >= 0 && year <= 9999
}

// Index is the daemon's view of the registered sessions, rebuilt from disk
// and a derived SQLite cache, validated against the registry on replacement.
type Index struct {
	archive *sessionArchive
	opts    IndexOptions

	// lanesMu guards lanes, inflight, closing, and closed; idle is signaled when
	// inflight drops to zero (Settle/Close).
	lanesMu  sync.Mutex
	lanes    map[string]*lane
	inflight int
	idle     *sync.Cond
	closing  bool          // bypass cooldown waits and flush queued rereads
	closed   bool          // reject new async schedules after Close finishes
	flushC   chan struct{} // closed once when Close starts, waking cooldown sleeps
	// lastScheduled survives idle drain workers, so separate bursts still obey
	// the per-session one-second limit. Guarded by lanesMu; dropped on removal.
	lastScheduled map[string]time.Time
	// Instance-local scheduler clock/wait seams; nil uses wall time. Separate
	// from Now, which may be a fixed evidence clock in tests.
	scheduledNow  func() time.Time
	scheduledWait func(time.Duration)

	mu       sync.Mutex
	sessions map[string]*indexEntry
	// Fragment-only demand, guarded by mu. Capacity waiters share one wake
	// and retain no per-ID state until a producer slot is available.
	fragmentDemands  map[string]*fragmentDemand
	fragmentCapacity chan struct{}
	// sortedRows retains immutable order, independent of published row values.
	sortedRows                         []*indexRow
	orderBuilds                        uint64          // guarded by mu; counts order reconstruction
	readErrors                         map[string]bool // transient reads, including not-yet-indexed sessions
	registrations                      map[string]indexRegistration
	registrationGen, registrationFloor uint64
	// Instance-local seams for reads captured before a listener event and the
	// trailing async reread; configured before the index starts.
	registrationRead   func(string, string) (Registration, error)
	registrationReread func(string)
	registrationList   func(string, func(string, error), func(Registration, wsstate.DirStamp, bool, bool)) ([]Registration, error)
	// Hydration work is admitted once, after the initial whole-registry barrier.
	// Priorities use lanesMu; the instance-local step seam runs without locks.
	hydrationActive   bool // guarded by lanesMu
	hydrationPriority map[string]bool
	hydrationWake     chan struct{} // buffered promotion signal; initialized once
	hydrationStep     func(string, <-chan struct{}) bool
	hydrationStop     <-chan struct{} // daemon shutdown; nil for standalone indexes
	// Daemons pace cold work; standalone fixtures can drain without wall time.
	// Clock/timer seams are configured before starting the worker.
	hydrationPaced bool
	hydrationNow   func() time.Time
	hydrationTimer func(time.Duration) (<-chan time.Time, func())
	// Hosted clock handoffs can precede the first source read/insertion.
	liveClocks    map[string]indexLiveClock
	nextLiveClock uint64

	// loaded is set once a Refresh has read the whole registry (Loaded).
	loaded       atomic.Bool
	indexSeeded  bool            // guarded by mu
	indexDeletes map[string]bool // failed persistent removals; guarded by mu

	// sweepProbe memoizes project-root existence while a Refresh sweep runs.
	sweepProbe atomic.Pointer[projectProbe]

	// sessionsCalls counts calls to Sessions() for bounded-cost assertions.
	sessionsCalls atomic.Int64

	// readSem caps concurrent disk reads across lanes, so a bulk sweep cannot
	// park hundreds of OS threads inside a scanner-blocked file syscall. It is
	// taken only around a lane's source read, with no lock held but that
	// lane's own, so it cannot join a lock cycle.
	readSem chan struct{}
}

// maxConcurrentReads bounds simultaneous session source reads.
const maxConcurrentReads = 8

// lane is one session's re-read state. Re-reads are serialized per session,
// never across sessions, so a slow read of one session delays no other.
type lane struct {
	// mu is held across one re-read of the session: its registration read,
	// its store read, the apply, and the change hook. That keeps an older
	// read of the session from landing after a newer one, and lets a
	// Refresh sweep confirm a removal against the registration as it is
	// now rather than as its listing saw it.
	mu sync.Mutex
	// The rest is guarded by Index.lanesMu. refs counts the lane's holders
	// (a Refresh step, a drain worker); the lane is forgotten with its last.
	// running reports a drain worker; queued reports a re-read requested
	// that the worker has not started yet, so requests arriving while one
	// re-read runs fold into one more.
	refs    int
	running bool
	queued  bool
	full    bool
	stores  LiveStores
}

// indexRow survives metadata-entry replacement; its published Session is immutable.
type indexRow struct {
	current atomic.Pointer[Session]
}

type indexEntry struct {
	view              *indexRow
	raw               Registration
	observedStamp     wsstate.DirStamp
	dirStamp          wsstate.DirStamp
	dirStampPersisted bool
	persistPending    bool
	session           Session
	fingerprint       string
	data              SessionData
	retry             bool // bypass endedApplied until a successful read
	pendingHydration  bool // registration is known, stores have not been read
	snapshotStaleAt   time.Time
	snapshotStale     bool
	validatedAt       time.Time
}

type indexLiveClock struct {
	generation  uint64
	at, staleAt time.Time
}

// NewIndex returns an empty index; Refresh fills it.
func NewIndex(opts IndexOptions) *Index {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	x := &Index{opts: opts, sessions: map[string]*indexEntry{}, lanes: map[string]*lane{}, flushC: make(chan struct{}), hydrationWake: make(chan struct{}, 1), readErrors: map[string]bool{}, readSem: make(chan struct{}, maxConcurrentReads), indexDeletes: map[string]bool{}}
	x.idle = sync.NewCond(&x.lanesMu)
	return x
}

// Refresh re-reads every registered session: the polling backstop. It runs
// on its caller, one session at a time, each under that session's lane
// only. Unchanged rows may reuse their listed registration under sequence
// and raw-registration fences; other reads fetch it again. A session missing
// from the listing is removed only when its registration is still gone, so a
// session registered, resumed, or ended during the sweep is never removed
// or rolled back by the sweep's older listing. An ended session the index
// already holds with this same registration is not re-read (endedApplied):
// nothing serves it, so only a nudge or a resume changes it, and a resume
// rewrites its registration.
func (x *Index) Refresh() { x.RefreshCounted(wsstate.StartupPhase{}) }

// RefreshCounted refreshes registrations while recording sweep iterations.
func (x *Index) RefreshCounted(phase wsstate.StartupPhase) {
	probe := &projectProbe{}
	x.sweepProbe.Store(probe)
	defer x.sweepProbe.CompareAndSwap(probe, nil)
	sequences := x.snapshotRegistrations()
	sweep := &RefreshSweep{initial: !x.loaded.Load(), sequences: sequences}
	seen := map[string]bool{}
	type listedRow struct {
		reg         Registration
		stamp       wsstate.DirStamp
		changed     bool
		revalidated bool
	}
	var rows []listedRow
	list := x.registrationList
	if list == nil {
		list = func(dir string, failed func(string, error), listed func(Registration, wsstate.DirStamp, bool, bool)) ([]Registration, error) {
			return readRegistrationsDetailedNames(dir, failed, listed, func(names []string) {
				if sweep.initial && x.opts.OnListed != nil {
					x.opts.OnListed(names)
				}
			})
		}
	}
	_, err := list(x.opts.Dir, func(id string, err error) {
		// Remember unreadable startup rows too. This uses the listing's
		// existing read, not a second probe of an already failed file.
		seen[id] = true
		x.retryRegistration(id, sequences.sequence(id))
		fmt.Fprintf(x.opts.Log, "dashboard: read registration %s: %v\n", id, err)
	}, func(reg Registration, stamp wsstate.DirStamp, changed, revalidated bool) {
		phase.Count("registrations_listed", 1)
		rows = append(rows, listedRow{reg, stamp, changed, revalidated})
	})
	if err != nil {
		fmt.Fprintf(x.opts.Log, "dashboard: read session registry: %v\n", err)
		return
	}
	if sweep.initial {
		// Stable partition keeps listing order within each class. Every row still
		// reconciles before Loaded; only store hydration may outlive that barrier.
		active, cold := make([]listedRow, 0, len(rows)), make([]listedRow, 0, len(rows))
		for _, row := range rows {
			if x.initialActive(row.reg) {
				active = append(active, row)
			} else {
				cold = append(cold, row)
			}
		}
		rows = append(active, cold...)
	}
	for _, row := range rows {
		seen[row.reg.ReplyID] = true
		x.refreshListed(row.reg, row.stamp, row.changed, row.revalidated, sweep, phase)
	}
	x.mu.Lock()
	var gone []string
	for id := range x.sessions {
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	for id := range x.indexDeletes {
		if !seen[id] && x.sessions[id] == nil {
			gone = append(gone, id)
		}
	}
	for id := range x.readErrors {
		if !seen[id] && x.sessions[id] == nil {
			gone = append(gone, id)
		}
	}
	x.lanesMu.Lock()
	for id, state := range x.registrations {
		if !seen[id] && (state.removed != nil || x.sessions[id] == nil || x.lanes[id] != nil) {
			// The listener may have consumed its tombstone while its lane still
			// runs removal hooks. Also settle unseen writes to unindexed sessions.
			// Join that lane even after the row disappeared,
			// so this synchronous sweep returns only once those hooks finish.
			gone = append(gone, id)
		}
	}
	x.lanesMu.Unlock()
	x.mu.Unlock()
	for _, id := range gone {
		// A listing omits unreadable registrations too. Confirm absence;
		// unreadability must retain the last valid identity.
		x.rereadWithSweep(id, sweep)
	}
	x.seedSessionIndex()
	x.loaded.Store(true)
	x.startHydration(sweep.deferred)
}

// Loaded reports whether a Refresh has read the whole registry at least
// once: until then a session the index lacks may only be unread yet, so a
// store keyed by reply-id (the rail layout) must not drop it as forgotten.
func (x *Index) Loaded() bool { return x.loaded.Load() }

// hierarchyReady checks the requester's row and stored ancestors only. An
// unreadable ancestor must not become false top-level authority, but unrelated
// corrupt registrations must not stall approval replay. A missing ancestor
// without a read error was authoritatively removed by the completed listing.
func (x *Index) hierarchyReady(replyID string, ancestors ...string) bool {
	if x == nil || !x.Loaded() {
		return false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.sessions[replyID] == nil || x.readErrors[replyID] {
		return false
	}
	for _, id := range ancestors {
		if x.readErrors[id] {
			return false
		}
	}
	return true
}

// endedApplied reports whether reg is an ended registration the index
// already applied unchanged and whose project root still exists, so a
// refresh may skip re-reading it. The first refresh after a session ended
// still re-reads it (the entry holds the registration from before), and a
// removed root still drops it. A session that only stopped heartbeating
// (no EndedAt) is re-read as before.
func (x *Index) endedApplied(reg Registration) bool {
	reg = x.withClosedAt(reg)
	if reg.EndedAt == "" {
		return false
	}
	x.mu.Lock()
	entry, ok := x.sessions[reg.ReplyID]
	same := ok && !entry.retry && entry.session.Registration.equal(reg)
	x.mu.Unlock()
	if !same {
		return false
	}
	return !x.projectRemoved(reg.Project)
}

// coldApplied reports whether the sweep may skip re-reading a session whose
// registration the index already holds unchanged (heartbeat aside) and whose
// other state needs no backstop: one this daemon's runner serves (its every
// change arrives through the runner's hook, and its liveness is memory), or
// one whose heartbeat went stale and stays so (a writer that resumes rewrites
// its registration, which then differs and is re-read; the clock tick
// examines liveness). An external live session is always re-read: its board
// and mailbox change without touching the registration.
func (x *Index) coldApplied(reg Registration) bool {
	reg = x.withClosedAt(reg)
	x.mu.Lock()
	entry, ok := x.sessions[reg.ReplyID]
	var held Registration
	var heldLive bool
	if ok && !entry.retry {
		held, heldLive = entry.session.Registration, entry.session.Live
	} else {
		ok = false
	}
	x.mu.Unlock()
	if !ok {
		return false
	}
	now := x.opts.Now()
	if x.opts.OwnedLive != nil && x.opts.OwnedLive(reg.ReplyID) {
		held.HeartbeatAt, reg.HeartbeatAt = "", ""
		return held.equal(reg)
	}
	// Cold: stale before and still stale. A live-held entry whose heartbeat
	// just aged out is re-read once, so its transition is applied and announced.
	if !held.equal(reg) || heldLive || reg.Live(now) {
		return false
	}
	return !x.projectRemoved(reg.Project)
}

// Nudge schedules a re-read of the one session a nudge names (Reread) and
// returns without waiting for it. It returns false, and schedules nothing
// for a session the index does not hold, when the reply-id is malformed,
// the session is not registered, or the registration names a different
// project; a registration removed since the last poll schedules the re-read
// that drops it.
func (x *Index) Nudge(replyID, project string) bool {
	if !ValidReplyID(replyID) || project == "" {
		return false
	}
	reg, err := readRegistration(x.opts.Dir, replyID, 0)
	if err != nil {
		if (errors.Is(err, os.ErrNotExist) || errors.Is(err, errRegistrationMismatch)) && x.holds(replyID) {
			x.schedule(replyID, true, AllLiveStores)
		}
		return false
	}
	if filepath.Clean(reg.Project) != filepath.Clean(project) {
		return false
	}
	x.schedule(replyID, true, AllLiveStores)
	return true
}

// Reread schedules a full re-read off the caller. Scheduled reads start at
// most once per second per session, with a trailing read for requests arriving
// during a read or its cooldown. Different sessions still read in parallel.
// A malformed reply-id is ignored.
func (x *Index) Reread(replyID string) {
	if ValidReplyID(replyID) {
		x.schedule(replyID, true, AllLiveStores)
	}
}

// RefreshKnown checks only hot, non-ended rows. Offline-created directories
// are discovered by startup listing or a writer nudge, never by this backstop.
func (x *Index) RefreshKnown() {
	type knownRow struct {
		id    string
		stamp wsstate.DirStamp
	}
	x.mu.Lock()
	rows := make([]knownRow, 0, len(x.sessions))
	for id, entry := range x.sessions {
		if entry.raw.EndedAt == "" {
			rows = append(rows, knownRow{id, entry.observedStamp})
		}
	}
	x.mu.Unlock()
	for _, row := range rows {
		// Recheck ownership at decision time, outside x.mu: the snapshot
		// above may predate a handoff. While owned, in-process writes
		// already notify the index, so the stat is skipped; an out-of-band
		// edit or deletion is deferred until ownership drops, at most one
		// backstop interval, and the preserved observed stamp (memory reads
		// never zero it) then makes the change visible here. A handoff's
		// full Reread finds the same change sooner when ownership has
		// already dropped. Hosted persisted rows without ownership are
		// always statted.
		if x.opts.OwnedLive != nil && x.opts.OwnedLive(row.id) {
			continue
		}
		if stamp := x.readIndexStamp(row.id); stamp != row.stamp {
			x.scheduleRegistrationRead(row.id)
		}
	}
}

// RefreshSession synchronously re-reads one session under its lane on the caller.
func (x *Index) RefreshSession(replyID string) {
	if !ValidReplyID(replyID) {
		return
	}
	x.reread(replyID)
}

// RereadLive schedules a runner write without refreshing record, board, ticket
// or mailbox evidence. A caller that knows the changed store can name it;
// unknown writes conservatively refresh all live stores. Full requests win
// when coalesced with live-only requests.
func (x *Index) RereadLive(replyID string, stores ...LiveStores) {
	if !ValidReplyID(replyID) {
		return
	}
	changed := AllLiveStores
	if len(stores) > 0 {
		changed = 0
		for _, store := range stores {
			changed |= store
		}
	}
	x.schedule(replyID, false, changed)
}

// SetSnapshotUpdatedAt sets the indexed session's SnapshotUpdatedAt in
// place, for a hosted session's in-memory snapshot hand-off
// (LiveSlot.Publish): like a heartbeat-only re-read, it raises no Rev and
// calls no change hook. A handoff arriving during the first source read is
// retained until insertion; it does not create or authorize an index entry.
func (x *Index) SetSnapshotUpdatedAt(replyID string, at, staleAt time.Time) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.liveClocks == nil {
		x.liveClocks = map[string]indexLiveClock{}
	}
	x.nextLiveClock++
	x.liveClocks[replyID] = indexLiveClock{generation: x.nextLiveClock, at: at, staleAt: staleAt}
	if entry, ok := x.sessions[replyID]; ok {
		next := entry.session
		next.SnapshotUpdatedAt = at
		x.setSessionLocked(entry, next)
		entry.snapshotStaleAt = staleAt
	}
}

// RefreshClock examines only evidence already in memory. A due liveness
// transition schedules one targeted authoritative read, rather than declaring
// a legacy writer dead from an old cached heartbeat. Healthy hosted beats
// move their deadlines directly, so an idle clock tick does no filesystem work.
func (x *Index) RefreshClock() {
	now := x.opts.Now()
	x.mu.Lock()
	type clockRow struct {
		id    string
		s     Session
		stale bool
		was   bool
	}
	var rows []clockRow
	for id, entry := range x.sessions {
		rows = append(rows, clockRow{id: id, s: entry.session, stale: !entry.snapshotStaleAt.IsZero() && !now.Before(entry.snapshotStaleAt), was: entry.snapshotStale})
	}
	x.mu.Unlock()
	var due []string
	var nowStamp string
	nowYearValid := rfc3339Year(now)
	for _, row := range rows {
		id, s, stale := row.id, row.s, row.stale
		var ownedLive bool
		s.Registration, ownedLive = x.effectiveWithStamp(s.Registration, now, &nowStamp)
		// Only a transition is due: a live entry that aged out, a lifecycle
		// change, or a snapshot clock that crossed its stale deadline. An entry
		// already read as stale and unchanged is cold; a writer that resumes
		// rewrites its registration, which Refresh re-reads.
		if s.EndedAt != "" {
			continue
		}
		live := ownedLive && nowYearValid || s.Registration.Live(now)
		if s.Live != live || s.Lifecycle != deriveSessionLifecycleWithLive(s.Registration, s.Hidden, live) || stale != row.was {
			due = append(due, id)
		}
	}
	for _, id := range due {
		x.Reread(id)
	}
}

// Settle waits until every re-read Nudge and Reread scheduled has landed,
// including the ones scheduled while it waits, and initial cold hydration.
func (x *Index) Settle() {
	x.lanesMu.Lock()
	for x.inflight > 0 {
		x.idle.Wait()
	}
	x.lanesMu.Unlock()
}

// Close stops initial cold hydration, wakes cooldown-sleeping workers, flushes queued
// asynchronous rereads, waits for in-flight workers to finish, and rejects new
// async schedules. Safe to call multiple times.
func (x *Index) Close() {
	x.unlistenRegistrations()
	x.lanesMu.Lock()
	if !x.closing {
		x.closing = true
		if x.flushC != nil {
			close(x.flushC)
		}
	}
	for x.inflight > 0 {
		x.idle.Wait()
	}
	x.closed = true
	x.lanesMu.Unlock()
}

// holds reports whether the index holds replyID.
func (x *Index) holds(replyID string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	_, ok := x.sessions[replyID]
	return ok
}

// hold returns replyID's lane with one more holder; lanesMu is held.
func (x *Index) hold(replyID string) *lane {
	l := x.lanes[replyID]
	if l == nil {
		l = &lane{}
		x.lanes[replyID] = l
	}
	l.refs++
	return l
}

// unhold drops one holder of replyID's lane, forgetting the lane with its
// last; lanesMu is held.
func (x *Index) unhold(replyID string, l *lane) {
	l.refs--
	if l.refs == 0 {
		delete(x.lanes, replyID)
	}
}

// schedule asks for one more re-read of replyID, starting the session's
// drain worker when none runs.
func (x *Index) schedule(replyID string, full bool, stores LiveStores) {
	x.lanesMu.Lock()
	defer x.lanesMu.Unlock()
	if x.closed {
		return
	}
	l := x.lanes[replyID]
	if l != nil && l.running {
		l.queued = true
		l.full = l.full || full
		l.stores |= stores
		return
	}
	l = x.hold(replyID)
	l.running, l.queued, l.full, l.stores = true, true, full, stores
	x.inflight++
	go x.drain(replyID, l)
}

// drain is a session's re-read worker: it re-reads while re-reads are
// queued, then ends.
func (x *Index) drain(replyID string, l *lane) {
	for {
		l.mu.Lock()
		x.lanesMu.Lock()
		if !l.queued {
			l.running = false
			x.unhold(replyID, l)
			x.inflight--
			if x.inflight == 0 {
				x.idle.Broadcast()
			}
			x.lanesMu.Unlock()
			l.mu.Unlock()
			return
		}
		now := time.Now()
		if x.scheduledNow != nil {
			now = x.scheduledNow()
		}
		if !x.closing {
			if delay := x.lastScheduled[replyID].Add(time.Second).Sub(now); delay > 0 {
				flushC := x.flushC
				x.lanesMu.Unlock()
				l.mu.Unlock()
				if x.scheduledWait != nil {
					x.scheduledWait(delay)
				} else {
					t := time.NewTimer(delay)
					select {
					case <-t.C:
					case <-flushC:
						t.Stop()
					}
				}
				continue // keep folding requests until the trailing read starts
			}
		}
		full, stores := l.full, l.stores
		l.queued, l.full, l.stores = false, false, 0
		if x.lastScheduled == nil {
			x.lastScheduled = map[string]time.Time{}
		}
		x.lastScheduled[replyID] = now
		x.lanesMu.Unlock()
		x.readLaneLocked(replyID, full, stores, nil)
		l.mu.Unlock()
	}
}

// reread re-reads one session under its lane on the caller.
func (x *Index) reread(replyID string) {
	x.rereadWithSweep(replyID, nil)
}

func (x *Index) rereadWithSweep(replyID string, sweep *RefreshSweep) {
	x.lanesMu.Lock()
	l := x.hold(replyID)
	x.lanesMu.Unlock()
	x.readLane(replyID, l, true, AllLiveStores, sweep)
	x.lanesMu.Lock()
	x.unhold(replyID, l)
	x.lanesMu.Unlock()
}

// purge deletes one session's registry directory from disk and drops it from
// the index under its lane, calling OnChange after release when an entry was removed.
func (x *Index) purge(replyID string) error {
	if !ValidReplyID(replyID) {
		return fmt.Errorf("invalid reply-id %q", replyID)
	}
	changed := false
	err := func() error {
		paths := []string{SessionDir(x.opts.Dir, replyID)}
		if a := x.archive; a != nil {
			a.mu.Lock()
			defer a.mu.Unlock()
			// Owner before lane, like relocation. No archive mutex acquisition below.
			row, err := a.row(context.Background(), replyID)
			if err != nil {
				return err
			}
			if validArchiveBucket(row.BucketDate) {
				paths = append(paths, ArchivedSessionDir(x.opts.Dir, row.BucketDate, replyID))
			}
		}
		x.lanesMu.Lock()
		l := x.hold(replyID)
		x.lanesMu.Unlock()
		defer func() { x.lanesMu.Lock(); x.unhold(replyID, l); x.lanesMu.Unlock() }()
		l.mu.Lock()
		defer l.mu.Unlock()
		for i, path := range paths {
			err := os.RemoveAll(path)
			if i == 0 {
				// The hot directory: forget even after a partial removal.
				forgetRegistration(RegistrationPath(x.opts.Dir, replyID))
			}
			if err != nil {
				return err
			}
		}
		if a := x.archive; a != nil {
			if err := a.meta.CatalogDelete(context.Background(), []string{replyID}); err != nil {
				return err
			}
			a.noteCatalogWrite(replyID)
			a.invalidate(replyID)
		}
		seq := x.registrationSequence(replyID)
		changed = x.apply(replyID, nil)
		x.reclaimRegistration(replyID, seq)
		return nil
	}()
	// Removal callbacks can consult the runner/locator; release relocation locks.
	if err == nil && changed && x.opts.OnChange != nil {
		x.opts.OnChange(replyID)
	}
	return err
}

// readLane confirms registration absence under the session lane. An
// unreadable registration retains the entry for the next polling backstop.
func (x *Index) readLane(replyID string, l *lane, full bool, stores LiveStores, sweep *RefreshSweep) {
	l.mu.Lock()
	defer l.mu.Unlock()
	x.readLaneLocked(replyID, full, stores, sweep)
}

func (x *Index) readLaneLocked(replyID string, full bool, stores LiveStores, sweep *RefreshSweep) {
	x.readLaneListedLocked(replyID, full, stores, sweep, nil)
}

func (x *Index) readLaneListedLocked(replyID string, full bool, stores LiveStores, sweep *RefreshSweep, listed *Registration) {
	x.readLaneForLocked(replyID, full, stores, sweep, listed, nil)
}

func (x *Index) readLaneForLocked(replyID string, full bool, stores LiveStores, sweep *RefreshSweep, listed *Registration, target *fragmentRow) {
	seq := x.registrationSequence(replyID)
	pending := x.hydrationPending(replyID)
	changed := x.readAndApplyLaneLocked(replyID, full, stores, sweep, listed, target)
	if changed && x.opts.OnChange != nil {
		x.opts.OnChange(replyID)
	} else if !changed && pending && !x.hydrationPending(replyID) && x.opts.OnHydrated != nil {
		x.opts.OnHydrated(replyID)
	}
	x.reclaimRegistration(replyID, seq)
}

func (x *Index) readAndApplyLaneLocked(replyID string, full bool, stores LiveStores, sweep *RefreshSweep, listed *Registration, target *fragmentRow) bool {
	if x.readSem != nil {
		x.readSem <- struct{}{}
		defer func() { <-x.readSem }()
	}
	// A listener can change the target while demand waits for readSem.
	// Sample the apply fence with the identity check so a replacement
	// cannot be read (or fail) on behalf of an earlier generation.
	x.mu.Lock()
	seq := x.registrationSequenceLocked(replyID)
	replaced := target != nil && *target != x.fragmentRowLocked(replyID)
	x.mu.Unlock()
	if replaced {
		return false
	}
	var reg Registration
	var err error
	var stamp wsstate.DirStamp
	fromMemory := false
	// Owned point reads, full ones included, reuse the raw registration
	// held in memory: the runner is the only writer, and every in-process
	// registration write updates entry.raw synchronously
	// (registrationChanged sets retry with the new raw row; that is not a
	// read error). Sweep-driven reads are exempt: refreshListed passes a
	// nil listed row exactly when the listing detected a change, refresh
	// calls this for gone rows to confirm absence, and hydration/fragment
	// demand needs an authoritative read, so those keep the disk path.
	// The loaded and pendingHydration guards keep stale hydrated snapshot
	// rows on the disk reconciliation path until the first sweep has
	// verified them; readErrors keeps a failed sweep/source read from
	// being masked by the last raw row. Stamp stays zero for a memory
	// read and persistIndex preserves the previously observed stamp then.
	// A live slot's Close schedules a full Reread for the file snapshot;
	// while the parked sentinel still reports ownership that reread
	// reuses this raw row for registration identity but still re-reads
	// the stores in full, and disk revalidation resumes on the first
	// backstop or sweep after ownership drops.
	if sweep == nil && target == nil && x.opts.OwnedLive != nil && x.opts.OwnedLive(replyID) {
		x.mu.Lock()
		if entry := x.sessions[replyID]; entry != nil && entry.raw.EndedAt == "" && !entry.pendingHydration && !x.readErrors[replyID] && x.loaded.Load() {
			reg, fromMemory = entry.raw.clone(), true
			seq = x.registrationSequenceLocked(replyID)
		}
		x.mu.Unlock()
		if fromMemory && !x.opts.OwnedLive(replyID) {
			// Ownership dropped while the raw row was cloned: discard the
			// pre-drop snapshot and take the authoritative disk path. A
			// drop after this recheck is bounded by the sequence fence on
			// writer notifications, the handoff Reread, and the preserved
			// observed stamp waking RefreshKnown or the next sweep.
			fromMemory = false
			reg = Registration{}
		}
	}
	if !fromMemory {
		stamp = x.readIndexStamp(replyID)
		if listed != nil && sweep != nil {
			// Nudge does not bump the registration sequence: compare the raw
			// applied row too, including HeartbeatAt, before reusing a listing.
			x.mu.Lock()
			entry := x.sessions[replyID]
			if entry != nil && !entry.retry && sweep.sequences.sequence(replyID) == x.registrationSequenceLocked(replyID) && entry.raw.equal(*listed) {
				reg, fromMemory = listed.clone(), true
			}
			x.mu.Unlock()
		}
		if !fromMemory {
			if x.registrationRead != nil {
				reg, err = x.registrationRead(x.opts.Dir, replyID)
			} else {
				reg, err = readRegistration(x.opts.Dir, replyID, 0)
			}
		}
	}
	switch {
	case err == nil:
		if !x.loaded.Load() && x.opts.ReconcileRegistration != nil {
			reg = x.opts.ReconcileRegistration(reg)
		}
		return x.applyReadStamped(replyID, &reg, full, stores, sweep, stamp, seq)
	case errors.Is(err, os.ErrNotExist) || errors.Is(err, errRegistrationMismatch):
		return x.applyReadStamped(replyID, nil, full, stores, sweep, stamp, seq)
	default:
		x.retryLaneRead(replyID, seq)
		fmt.Fprintf(x.opts.Log, "dashboard: read registration %s: %v\n", replyID, err)
		return false
	}
}

// apply re-reads one session from its registration (nil when it has none)
// and its stores, and reports whether the index entry changed.
func (x *Index) apply(replyID string, reg *Registration) bool {
	return x.applyRead(replyID, reg, true, AllLiveStores, nil)
}

func (x *Index) applyRead(replyID string, reg *Registration, full bool, stores LiveStores, sweep *RefreshSweep) bool {
	return x.applyReadStamped(replyID, reg, full, stores, sweep, wsstate.DirStamp{}, x.registrationSequence(replyID))
}

func (x *Index) applyReadMemory(replyID string, reg *Registration, full bool, stores LiveStores, sweep *RefreshSweep, seq uint64) (bool, bool) {
	// A hosted heartbeat can publish while the source read is in flight.
	// Its newer clock handoff must not be rolled back by that older read.
	x.mu.Lock()
	if x.registrationSequenceLocked(replyID) != seq {
		x.mu.Unlock()
		return false, false
	}
	liveGeneration := x.liveClocks[replyID].generation
	var previous SessionData
	if entry := x.sessions[replyID]; entry != nil && reg != nil &&
		!entry.retry && entry.session.Project == reg.Project && entry.session.Agent == reg.Agent {
		previous = entry.data
	} else {
		full = true
	}
	x.mu.Unlock()
	var data SessionData
	keep := reg != nil
	if keep {
		if x.projectRemoved(reg.Project) {
			keep = false // the project root was removed
		}
	}
	var label string
	var hidden bool
	if keep {
		var err error
		if live, ok := x.opts.Source.(LiveSessionSource); ok && !full {
			data, keep, err = live.ReadLiveSession(*reg, previous, stores)
		} else if sweep != nil {
			if ss, ok := x.opts.Source.(SweepSessionSource); ok {
				data, keep, err = ss.ReadSessionSweep(*reg, sweep)
			} else {
				data, keep, err = x.opts.Source.ReadSession(*reg)
			}
		} else {
			data, keep, err = x.opts.Source.ReadSession(*reg)
		}
		if err != nil {
			x.retryLaneRead(replyID, seq)
			fmt.Fprintf(x.opts.Log, "dashboard: read session %s: %v\n", replyID, err)
			return false, false
		}
		if x.opts.LabelLookup != nil {
			label = x.opts.LabelLookup(replyID)
		} else {
			label = readSessionLabel(SessionDir(x.opts.Dir, replyID))
		}
		if reg.Hosted {
			hidden, err = ReadSessionHidden(x.opts.Dir, replyID)
			if err != nil {
				// Match the runner's fail-closed launch gate, retaining the row.
				hidden = true
				fmt.Fprintf(x.opts.Log, "dashboard: read visibility %s: %v\n", replyID, err)
			}
		}
	}
	raw := Registration{}
	if reg != nil {
		raw = reg.clone()
	}
	now := x.opts.Now()
	var eff Registration
	if keep {
		var nowStamp string
		eff, _ = x.effectiveWithStamp(*reg, now, &nowStamp)
		reg = &eff
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	state := x.registrations[replyID]
	if x.registrationSequenceLocked(replyID) != seq {
		return false, false
	}
	delete(x.readErrors, replyID)
	entry, known := x.sessions[replyID]
	if !known && state.removed != nil {
		entry, known = state.removed, true
	}
	pendingChange := state.changed
	state.removed, state.changed = nil, false
	if state.sequence != 0 {
		x.registrations[replyID] = state
	}
	if !keep {
		delete(x.liveClocks, replyID)
		x.lanesMu.Lock()
		delete(x.lastScheduled, replyID)
		x.lanesMu.Unlock()
		if !known {
			return false, true
		}
		x.sortedRows = nil
		delete(x.sessions, replyID)
		fmt.Fprintf(x.opts.Log, "dashboard: session %s removed (project %s)\n", replyID, entry.session.Project)
		if x.opts.OnRemove != nil {
			x.opts.OnRemove(replyID, entry.session.Registration)
		}
		return true, true
	}
	if clock := x.liveClocks[replyID]; clock.generation != 0 && clock.generation != liveGeneration {
		data.SnapshotUpdatedAt = clock.at
		data.SnapshotStaleAt = clock.staleAt
	}
	snapshotStale := !data.SnapshotStaleAt.IsZero() && !now.Before(data.SnapshotStaleAt)
	live := reg.Live(now)
	next := Session{Registration: *reg, Live: live, HasBoard: data.HasBoard, CountPolicy: data.CountPolicy, OpenAskIDs: data.OpenAskIDs, OpenUnheldAskIDs: data.OpenUnheldAskIDs, CountUnheldAcks: data.CountUnheldAcks, OpenAckIDs: data.OpenAckIDs, Resumable: data.Resumable, Label: label, SnapshotUpdatedAt: data.SnapshotUpdatedAt, Hidden: hidden, Lifecycle: deriveSessionLifecycleWithLive(*reg, hidden, live)}
	if x.sessions[replyID] == nil {
		next.Rev = 1
		x.putEntryLocked(replyID, &indexEntry{raw: raw, session: next, data: data, fingerprint: data.Fingerprint, snapshotStaleAt: data.SnapshotStaleAt, snapshotStale: snapshotStale, validatedAt: now})
		fmt.Fprintf(x.opts.Log, "dashboard: session %s added (project %s)\n", replyID, reg.Project)
		return true, true
	}
	entry.retry = false
	entry.pendingHydration = false
	if full {
		entry.validatedAt = now
	}
	entry.raw = raw
	entry.data = data
	sameClock := entry.snapshotStale == snapshotStale
	entry.snapshotStaleAt, entry.snapshotStale = data.SnapshotStaleAt, snapshotStale
	next.Rev = entry.session.Rev
	same := next
	same.SnapshotUpdatedAt = entry.session.SnapshotUpdatedAt
	// Retain fresh heartbeat evidence without waking every page for a timestamp
	// alone. Live and Lifecycle are still compared, including stale/recovery.
	same.HeartbeatAt = entry.session.HeartbeatAt
	if same.equal(entry.session) && data.Fingerprint == entry.fingerprint && sameClock {
		if pendingChange {
			next.Rev++
		}
		x.setSessionLocked(entry, next)
		return pendingChange, true
	}
	next.Rev++
	x.setSessionLocked(entry, next)
	entry.fingerprint = data.Fingerprint
	return true, true
}

// retry keeps ended entries eligible for the daemon's scheduled Refresh.
// It changes no revision, invokes no removal hook, and forgets no caches.
func (x *Index) retry(replyID string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.readErrors[replyID] = true
	if entry := x.sessions[replyID]; entry != nil {
		entry.retry = true
	}
}

// readError distinguishes a not-yet-indexed unreadable session from one
// known to be absent. Registration errors are checked afresh for requests
// arriving before the first successful registry sweep.
func (x *Index) readError(replyID string) error {
	x.mu.Lock()
	pending := x.readErrors[replyID]
	x.mu.Unlock()
	if pending {
		return errors.New("session read pending retry")
	}
	if x.Loaded() {
		return nil
	}
	_, err := readRegistration(x.opts.Dir, replyID, 0)
	if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errRegistrationMismatch) {
		return err
	}
	return nil
}

// Sessions returns every indexed session ordered by project, then reply-id,
// with Live evaluated now.
func (x *Index) Sessions() []Session {
	x.sessionsCalls.Add(1)
	rows := x.orderedRows()
	out := make([]Session, 0, len(rows))
	x.projectRows(rows, x.opts.Now(), func(s Session) bool {
		out = append(out, s)
		return true
	})
	return out
}

// setSessionLocked is the sole row publisher. Value changes never invalidate
// order; only the stable sort key does. Caller holds x.mu.
func (x *Index) setSessionLocked(entry *indexEntry, next Session) {
	if entry.session.Project != next.Project || entry.session.ReplyID != next.ReplyID {
		x.sortedRows = nil
		entry.view = nil // Old order snapshots retain the old sort key.
	}
	if entry.view == nil {
		entry.view = &indexRow{}
	}
	entry.session = next
	entry.view.current.Store(&next)
}

// putEntryLocked preserves a row's publication handle across metadata-entry
// replacement (notably deferred hydration), avoiding a rebuild for value changes.
func (x *Index) putEntryLocked(id string, next *indexEntry) {
	if old := x.sessions[id]; old != nil {
		next.view = old.view
		if old.session.Project != next.session.Project || old.session.ReplyID != next.session.ReplyID {
			x.sortedRows = nil
			next.view = nil // Never publish a new sort key into an old handle.
		}
	} else {
		x.sortedRows = nil
	}
	x.setSessionLocked(next, next.session)
	x.sessions[id] = next
}

// orderedRows returns immutable order, rebuilt only for membership or sort-key
// changes. The stable handles expose each row's latest immutable value.
func (x *Index) orderedRows() []*indexRow {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.sortedRows == nil {
		entries := make([]*indexEntry, 0, len(x.sessions))
		for _, entry := range x.sessions {
			entries = append(entries, entry)
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].session.Project != entries[j].session.Project {
				return entries[i].session.Project < entries[j].session.Project
			}
			return entries[i].session.ReplyID < entries[j].session.ReplyID
		})
		rows := make([]*indexRow, len(entries))
		for i, entry := range entries {
			rows[i] = entry.view
		}
		x.sortedRows = rows
		x.orderBuilds++
	}
	return x.sortedRows
}

// sessionIdentities captures immutable order handles without projecting liveness
// or closure state. Sort-key changes leave captured identities unchanged, and
// yields run without x.mu held.
func (x *Index) sessionIdentities() iter.Seq2[string, string] {
	rows := x.orderedRows()
	return func(yield func(string, string) bool) {
		for _, row := range rows {
			s := row.current.Load()
			if !yield(s.ReplyID, s.Project) {
				return
			}
		}
	}
}

// sessionRows captures order once, then loads each current row without x.mu.
// A concurrent mutation can leave this call with a stale row or omit an inserted
// row. Sort-key changes publish a new handle, so captured rows remain ordered;
// the next call gets the new membership/order. Closure and clock-derived state
// are never cached.
func (x *Index) sessionRows() iter.Seq[Session] {
	now := x.opts.Now()
	rows := x.orderedRows()
	return func(yield func(Session) bool) { x.projectRows(rows, now, yield) }
}

func (x *Index) projectRows(rows []*indexRow, now time.Time, yield func(Session) bool) {
	var nowStamp string
	nowYearValid := rfc3339Year(now)
	for _, row := range rows {
		s := *row.current.Load()
		var ownedLive bool
		s.Registration, ownedLive = x.effectiveWithStamp(s.Registration, now, &nowStamp)
		s.Live = ownedLive && nowYearValid || s.Registration.Live(now)
		s.Lifecycle = deriveSessionLifecycleWithLive(s.Registration, s.Hidden, s.Live)
		if !yield(s) {
			return
		}
	}
}

// Session returns one indexed session, with Live evaluated now.
// After readiness, single-row demand promotes pending store hydration.
func (x *Index) Session(replyID string) (Session, bool) {
	return x.session(replyID, true)
}

// PeekSession returns the same projection without promoting hydration. Use it
// for metadata-only background callbacks and population-wide list expansion.
func (x *Index) PeekSession(replyID string) (Session, bool) {
	return x.session(replyID, false)
}

func (x *Index) session(replyID string, promote bool) (Session, bool) {
	x.mu.Lock()
	entry, ok := x.sessions[replyID]
	var s Session
	pending := false
	if ok {
		s = entry.session
		pending = entry.pendingHydration
	}
	x.mu.Unlock()
	if pending && promote {
		x.prioritizeHydration(replyID)
	}
	if ok {
		now := x.opts.Now()
		var nowStamp string
		var ownedLive bool
		s.Registration, ownedLive = x.effectiveWithStamp(s.Registration, now, &nowStamp)
		s.Live = ownedLive && rfc3339Year(now) || s.Registration.Live(now)
		s.Lifecycle = deriveSessionLifecycleWithLive(s.Registration, s.Hidden, s.Live)
	}
	return s, ok
}

func (d *Daemon) closedAt(replyID string) string {
	return agentClosedAt(d.agents, replyID)
}

// regOwned reports whether reg is a session this daemon's runner serves, so
// its liveness is the runner's memory and not its on-disk heartbeat.
func (d *Daemon) regOwned(reg Registration) bool {
	reg = registrationClosedAt(reg, d.closedAt(reg.ReplyID))
	return d.index != nil && d.index.opts.OwnedLive != nil && reg.EndedAt == "" && d.index.opts.OwnedLive(reg.ReplyID)
}

// regLive is Registration.Live for a registration read from disk: a session
// the daemon's runner serves is live while it is, whatever its row's
// heartbeat says (the runner never rewrites it).
func (d *Daemon) regLive(reg Registration, now time.Time) bool {
	reg = registrationClosedAt(reg, d.closedAt(reg.ReplyID))
	return reg.Live(now) || d.regOwned(reg)
}

// evictArchived removes membership while the caller holds the session lane.
func (x *Index) evictArchived(replyID string) {
	if x == nil {
		return
	}
	if x.apply(replyID, nil) && x.opts.OnChange != nil {
		x.opts.OnChange(replyID)
	}
}

// membershipCount avoids building the session projection for maintenance wakes.
func (x *Index) membershipCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.sessions)
}

// memberIDs returns the sorted member reply-ids without projecting sessions,
// for callers such as archive backfill and lead nudge roster discovery.
func (x *Index) memberIDs() []string {
	x.mu.Lock()
	ids := make([]string, 0, len(x.sessions))
	for id := range x.sessions {
		ids = append(ids, id)
	}
	x.mu.Unlock()
	sort.Strings(ids)
	return ids
}
