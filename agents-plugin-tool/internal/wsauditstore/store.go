// Package wsauditstore persists audit envelopes in one append-only segment
// ring per session (a Type 1 store, ai-docs/manuals/performance.md): every
// body redacted before it touches disk, each body capped to head and tail,
// metadata bounded, replayed source records deduplicated, and the rings
// bounded by a per-session byte cap, a store-wide least-recently-used byte
// cap, and a retention period after each session was last seen.
//
// One writer goroutine owns every ring and file mutation; producers hand
// envelopes over without waiting on disk, and a full queue or a failed write
// drops the event with a log line rather than stalling capture. Reads are
// served from the in-memory index, which is recovered from a ring's
// segments once, on its first use; the query API's View of an unloaded ring
// reads its segments on the caller's goroutine instead, so a query never
// occupies the writer. Capture's recovery questions
// (wsaudit.SourcedSink Recover and Retained) are answered from a per-ring
// identity ledger under its own lock, never behind a disk write.
package wsauditstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsredact"
)

const (
	// DefaultIdleTTL is how long an unpinned loaded ring stays resident in
	// memory with its newest-segment handle open without activity.
	DefaultIdleTTL = 15 * time.Minute
	// DefaultMaxLoadedRings caps simultaneously loaded rings (pinned +
	// unpinned); above it, least-recently-active unpinned rings are unloaded
	// even within IdleTTL. Sized for 56-100 agent fleets so late appends and
	// dashboard reads do not LRU-thrash within the idle TTL. DefaultIdleTTL
	// still bounds idle residency.
	DefaultMaxLoadedRings = 128
)

var (
	// ErrQueueFull drops an envelope the writer has no room for.
	ErrQueueFull = errors.New("wsauditstore: write queue full; audit event dropped")
	// ErrClosed refuses calls after Close.
	ErrClosed = errors.New("wsauditstore: store closed")
)

// Options configures Open.
type Options struct {
	// Root is the audit store directory; each session's ring is a
	// subdirectory keyed by session ID.
	Root string
	// ArchiveRoot holds cold segments outside Root; empty selects its sibling
	// named filepath.Base(Root)+"-archive".
	ArchiveRoot string
	// IsAlive reads an in-memory registry on the writer, with no store locks.
	// Nil conservatively protects every known session; unknown IDs are closed.
	IsAlive func(session string) bool
	// IsRunning reports whether an alive session is running (owned and not
	// parked, or not owned and heartbeat-live). Called on the writer with no
	// store locks held, like IsAlive. Nil counts every alive session as running.
	IsRunning func(session string) bool
	// Limits are the byte caps and retention; the zero value uses
	// DefaultLimits. Invalid limits are clamped with a logged warning.
	Limits Limits
	// LiveTokens supplies the live credentials masked by exact value in every
	// stored body. It is called on the writer and must not block; nil masks by
	// pattern only.
	LiveTokens wsredact.LiveLookup
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
	// Log receives one line per dropped event, refused write, and eviction;
	// nil discards.
	Log io.Writer
	// QueueDepth bounds the envelopes waiting for the writer (default 4096).
	QueueDepth int
	// LastSeen reports a session's registry last-seen time. Every sweep and
	// Close ask it for each ring and record a newer answer, so a quiet
	// session that still heartbeats keeps its ring, even after the registry
	// pruned it while the daemon was not watching. It receives the
	// normalized session ID, which is the raw ID for every ID NormalizeID
	// keeps verbatim (registry reply IDs are). Nil skips it.
	LastSeen func(session string) (time.Time, bool)
	// SweepInterval is how often retention runs after the first sweep
	// (default one hour; negative disables the periodic sweep).
	SweepInterval time.Duration
	// DeferFirstSweep skips the retention sweep after inventory, for an owner whose
	// LastSeen cannot answer yet (a registry not loaded); it calls
	// RequestSweep once it can.
	DeferFirstSweep bool
	// ScanPace controls the pause between inventory batches; nil uses time.After.
	ScanPace func(time.Duration) <-chan time.Time
	// scanBefore is a cancellable directory-scan seam for package tests.
	scanBefore               func(context.Context, string) error
	dormantSealScan          func() // test seam: candidate identity scans
	retentionRecover         func() // test seam: transient recovery attempts
	checkpointClaimed        func() // test seam: writer claimed a jobCheckpoint
	checkpointWaitAfterClaim func() // test seam: caller entered post-claim reply wait
	// Per-store metadata budget seams; zero selects the production constants.
	pageSegmentBytes, pageSegmentAdmission int
	pageReuseObserved                      func(bytes int)
	// Call index seams; zero selects the production budget and a seeded hash.
	callIndexBytes int
	callIndexHash  func(string) uint64
	// Scan budget seams; zero selects the production constants.
	scanArchives       int
	scanInflatedBytes  int64
	lineCaptureBytes   int64
	callSelectionBytes int64
	// Archive scan slot seams; zero selects the production constant.
	archiveScanSlots   int
	archiveSlotWaiting func()
	// IdleTTL is how long an unpinned loaded ring stays resident without
	// activity before its handle and in-memory index are released (default
	// DefaultIdleTTL; negative disables time-based idle unload).
	IdleTTL time.Duration
	// MaxLoadedRings caps total loaded rings (pinned + unpinned) before
	// least-recently-active unpinned rings are unloaded even within IdleTTL
	// (default DefaultMaxLoadedRings; negative disables the LRU ceiling).
	MaxLoadedRings int
	// IdleCheckInterval is how often the writer checks for idle rings to
	// unload (default min(1m, max(IdleTTL/3, 10ms)) when IdleTTL > 0;
	// negative disables the periodic idle ticker).
	IdleCheckInterval time.Duration
}

type jobKind int

const (
	jobAppend jobKind = iota
	jobCheckpoint
	jobFinalize
	jobLoss
	jobTouch
	jobDelete
	jobLoad
	jobSweep
	jobUnloadIdle
	jobBarrier
	jobApplyScanResult
	jobScanComplete
	jobReadHistory // RAM-only publication from explicit archive inspection
	jobFlushRead   // jobBarrier without retention, for read visibility
	jobRunnersKnown
)

// Checkpoint cancellation state transitions via CAS:
// queued -> running (writer claims) or queued -> cancelled (caller cancels).
const (
	jobStateQueued int32 = iota
	jobStateRunning
	jobStateCancelled
)

type job struct {
	scan    scanResult
	kind    jobKind
	session string
	ev      wsaudit.Envelope
	id      *wsaudit.SourceID
	// rec, on a sourced append, is the position of the source record that
	// yielded the event; admission judges coverage by it.
	rec    wsaudit.SourceID
	reason string
	source string
	seq    uint64
	at     time.Time
	reply  chan jobResult
	// fn, on a barrier, runs on the writer goroutine (tests reach writer
	// state through it).
	fn func()
	// cancelState, on jobCheckpoint only, coordinates queued-only cancellation
	// between Store.call and Store.handle via queued -> running|cancelled CAS.
	cancelState *atomic.Int32
}

type jobResult struct {
	err  error
	ring *ring
}

// sessionInfo is one ring directory the store knows. ring is nil until the
// ring is first used; mu guards ring reads against the writer.
type sessionInfo struct {
	baselineCache    compactionBaselineCache
	retentionHeaders *rawHeaderCache // writer-owned immutable header validation
	dir              string
	session          string
	scanned          bool // writer owned; remains true after idle unload
	scannedAtomic    atomic.Bool
	bytes            int64
	lastSeen         time.Time
	runningObserved  time.Time // writer-owned, authoritative running observations only
	tailWritten      time.Time // writer clock of last successful RAW payload, not a heartbeat
	recorded         time.Time
	historyKnown     atomic.Bool                     // RAW provenance validated in this process
	history          atomic.Pointer[historyEvidence] // immutable recovery metadata; survives unload
	windowStart      atomic.Pointer[windowState]     // nil means unknown; survives unload
	// lastActive tracks in-memory ring activity (AppendSourced, Recover,
	// Retained, RecoverCompactionBaseline, pin, unpin) under Store.mu for
	// idle unload, separate from persisted lastSeen (7-day disk retention).
	lastActive time.Time

	mu   sync.Mutex
	ring *ring
	// view is ring for readers, who never take mu (the writer holds it across
	// disk I/O); set and cleared with ring.
	view atomic.Pointer[ring]

	// led is ring's identity ledger once the ring is loaded; loading is set
	// while a load is queued, so readers queue it at most once.
	led     atomic.Pointer[ledger]
	loading atomic.Bool
	// newer is set once the ring is known to hold a newer format; age-out and
	// capacity eviction leave it alone.
	newer bool
	// tombstone records legacy whole-session recovery fixtures; ordinary
	// retention preserves the newest recovery segment instead.
	tombstone bool
	// evictFailed is writer-owned backoff after a read, freeze or deletion
	// failure. Pressure writes preserve it; only a sweep permits another try.
	evictFailed       bool
	retentionMetadata *retentionMetadata // writer-owned validated recovery metadata
	callIndexOff      bool               // under Store.reads.mu: alone outgrew the call index

	// gen and busy publish the writer's changes to the ring's files while a
	// cold reader could be reading them — loading, eviction, trimming and
	// removal: busy counts the changes under way, and gen advances as each
	// starts and ends. A cold View keeps what it read only when busy was zero
	// and gen unchanged across the read, so it never returns segments read
	// across a change, and the writer never waits on it.
	gen  atomic.Uint64
	busy atomic.Int32
}

// changing marks a writer change to info's files until the returned func
// runs. Changes may nest.
func (info *sessionInfo) changing() func() {
	info.busy.Add(1)
	info.gen.Add(1)
	return func() {
		info.gen.Add(1)
		info.busy.Add(-1)
	}
}

// Store is the audit segment ring store. It implements wsaudit.SourcedSink.
type Store struct {
	readers        segmentReaders
	appendIdle     appendIdleQueue // writer-owned open append handles, ordered by use
	reads          pageCaches
	scans          pageFlights
	archiveSlots   chan struct{} // see archiveSlot
	viewCacheSlots atomic.Int32
	opts           Options
	limits         Limits

	// The writer's queue: one FIFO for every job, so a job never overtakes
	// one queued before it. Appends count against QueueDepth and are dropped
	// past it; control jobs (boundaries, losses, barriers) are never dropped.
	// closed is set under qmu, so every job accepted before Close is drained.
	qmu     sync.Mutex
	queue   []job
	appends int
	closed  bool
	wake    chan struct{}
	done    chan struct{}

	mu             sync.Mutex
	sessions       map[string]*sessionInfo   // by ring directory name
	resident       map[*sessionInfo]struct{} // rings currently resident in memory
	pins           map[string]int            // refcounted active captures, by dir name
	pinnedResident int                       // distinct resident rings with pins; guarded by mu
	total          int64

	archiveTemps         map[string]int64 // failed private-temp cleanup, writer owned
	archiveDeleted       map[string]bool  // explicit deletions fence in-flight archive scans
	segments             *segmentInventory
	runnersKnown         bool            // writer-owned boot readiness gate
	retentionStarted     bool            // registry startup gate, writer owned
	retentionPending     bool            // coalesced byte-pressure work, writer owned
	retentionStall       *retentionStall // writer-owned no-progress RAW latch
	retentionPasses      atomic.Uint64   // completed retentionPass cycles, read by Counters
	retentionSlices      atomic.Uint64   // executed retentionPass slices (completed or budget-paused)
	retentionSnapshots   atomic.Uint64   // store-wide inventory snapshots taken by retentionPass
	retentionSliceBudget int             // writer-owned test override; <= 0 uses defaultRetentionSliceBudget
	retentionCycle       *retentionCycle // writer-owned resumable pass cursor while paused between slices
	retentionFastLatches uint64          // writer-owned diagnostic count
	rawCapReported       bool            // writer owned; current RAW cap episode logged
	inventoryReady       bool            // writer owned
	sweepDeferred        bool            // writer owned
	scanCancel           context.CancelFunc
	scanDone             chan struct{}
	scanWG               sync.WaitGroup
	scanErrors           atomic.Uint64

	idx        *indexLog                 // writer goroutine only
	dirty      map[*sessionInfo]struct{} // rings with pending control lines; writer only
	idleQueued atomic.Bool               // coalesces async jobUnloadIdle from UnpinCapture

	dropped     atomic.Uint64
	queueDrops  atomic.Uint64 // queue-full drops not yet logged
	ringReloads atomic.Uint64 // successful ring recoveries in Store.info

	// cold caches the views View read from unloaded rings, and flights the
	// reads under way, by ring directory name.
	coldMu  sync.Mutex
	cold    map[string]coldView
	flights map[string]*coldFlight
}

var _ wsaudit.SourcedSink = (*Store)(nil)

// Open reads the index and one root listing. Ring sizes and retention are
// reconciled asynchronously; WaitInventory waits for that reconciliation.
func Open(opts Options) (*Store, error) {
	if opts.Root == "" {
		return nil, errors.New("wsauditstore: root is required")
	}
	var err error
	opts.ArchiveRoot, err = archiveRoot(opts.Root, opts.ArchiveRoot)
	if err != nil {
		return nil, err
	}
	if opts.ScanPace == nil {
		opts.ScanPace = time.After
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	if opts.QueueDepth <= 0 {
		opts.QueueDepth = 4096
	}
	if opts.SweepInterval == 0 {
		opts.SweepInterval = time.Hour
	}
	if opts.IdleTTL == 0 {
		opts.IdleTTL = DefaultIdleTTL
	}
	if opts.MaxLoadedRings == 0 {
		opts.MaxLoadedRings = DefaultMaxLoadedRings
	}
	if opts.IdleCheckInterval == 0 && opts.IdleTTL > 0 {
		opts.IdleCheckInterval = min(time.Minute, max(opts.IdleTTL/3, 10*time.Millisecond))
	}
	limits := opts.Limits
	if limits == (Limits{}) {
		limits = DefaultLimits()
	}
	limits, warnings := limits.Clamp()
	for _, w := range warnings {
		fmt.Fprintf(opts.Log, "audit: %s\n", w)
	}
	if err := mkdirPrivate(opts.Root); err != nil {
		return nil, err
	}
	idx, recorded, err := openIndex(opts.Root)
	if err != nil {
		return nil, err
	}
	s := &Store{
		opts: opts, limits: limits, segments: newSegmentInventory(), archiveDeleted: map[string]bool{}, archiveTemps: map[string]int64{},
		retentionStarted: !opts.DeferFirstSweep,
		wake:             make(chan struct{}, 1), done: make(chan struct{}),
		sessions: map[string]*sessionInfo{}, resident: map[*sessionInfo]struct{}{},
		pins: map[string]int{}, idx: idx, dirty: map[*sessionInfo]struct{}{},
	}
	s.readers.now = opts.Now
	entries, err := readDir(opts.Root)
	if err != nil {
		idx.close()
		return nil, err
	}
	var targets []scanTarget
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info := &sessionInfo{dir: e.Name()}
		if literalDirPattern.MatchString(e.Name()) {
			info.session = e.Name()
		}
		if rec, ok := recorded[e.Name()]; ok {
			info.history.Store(rec.History)
			if rec.Window != nil {
				info.setWindow(*rec.Window)
			}
			if rec.Session != "" {
				info.session = rec.Session
			}
			if t, err := time.Parse(time.RFC3339Nano, rec.Seen); err == nil {
				info.recorded = t
				if t.After(info.lastSeen) {
					info.lastSeen = t
				}
			}
		}
		s.sessions[info.dir] = info
		targets = append(targets, scanTarget{dir: info.dir, info: info, gen: info.gen.Load()})
	}
	s.scans.open()
	slots := archiveScanSlots
	if opts.archiveScanSlots > 0 {
		slots = opts.archiveScanSlots
	}
	s.archiveSlots = make(chan struct{}, slots)
	if s.reads.calls.hash = opts.callIndexHash; s.reads.calls.hash == nil {
		s.reads.calls.hash = newCallHash()
	}
	s.sweepDeferred = !opts.DeferFirstSweep
	scanCtx, cancel := context.WithCancel(context.Background())
	s.scanCancel, s.scanDone = cancel, make(chan struct{})
	s.scanWG.Add(1)
	go s.run()
	go s.scanInventory(scanCtx, targets, recorded)
	return s, nil
}

// Limits returns the effective (clamped) limits.
func (s *Store) Limits() Limits { return s.limits }

// Dropped counts envelopes dropped because the queue was full, a write
// failed, or the envelope was invalid.
func (s *Store) Dropped() uint64 { return s.dropped.Load() }

// Counters is a snapshot of the store's cumulative diagnostic counters. Every
// field is read from an atomic, so Counters is safe to call concurrently with
// the writer and after Close.
type Counters struct {
	RetentionPasses uint64 // completed retentionPass entries
	ScanErrors      uint64
	Dropped         uint64 // cumulative; includes queue-full drops (same as Dropped())
	RingReloads     uint64 // successful ring recoveries in Store.info
}

// Counters snapshots the cumulative diagnostic counters. queueDrops is
// deliberately absent: it is a pending-log counter the writer resets, not a
// cumulative one.
func (s *Store) Counters() Counters {
	return Counters{
		RetentionPasses: s.retentionPasses.Load(),
		ScanErrors:      s.scanErrors.Load(),
		Dropped:         s.dropped.Load(),
		RingReloads:     s.ringReloads.Load(),
	}
}

func (s *Store) logf(format string, args ...any) {
	fmt.Fprintf(s.opts.Log, "audit: "+format+"\n", args...)
}

// Append hands ev to the writer without waiting on disk. It returns
// ErrQueueFull when the writer is behind; the event is then dropped and the
// caller logs and moves on.
func (s *Store) Append(_ context.Context, ev wsaudit.Envelope) error {
	return s.enqueue(job{kind: jobAppend, session: ev.Session, ev: ev}, true)
}

// AppendSourced hands ev to the writer under source identity id, like Append.
// rec is the position of the source record that yielded ev (id itself for an
// event keyed by its own record). An identity the store already knows it
// retains returns wsaudit.ErrDuplicateSource; the writer also skips a
// duplicate it only learns of later, and records as loss an identity whose
// rec its source's finalized boundary covers (never appending it late).
func (s *Store) AppendSourced(_ context.Context, id, rec wsaudit.SourceID, ev wsaudit.Envelope) error {
	id = normalizeSourceID(id)
	rec = normalizeSourceID(rec)
	if l := s.ledgerOf(ev.Session); l != nil && l.isRetained(id) {
		return wsaudit.ErrDuplicateSource
	}
	return s.enqueue(job{kind: jobAppend, session: ev.Session, ev: ev, id: &id, rec: rec}, true)
}

// AppendCheckpoint places a completed input replacement behind preceding audit
// events. It is never dropped for queue depth, and waits for the writer. If
// ctx ends while the job is still queued, the checkpoint is cancelled before
// the writer executes it; once the writer claims it, AppendCheckpoint waits for
// the writer's real outcome rather than returning ctx.Err().
func (s *Store) AppendCheckpoint(ctx context.Context, id wsaudit.SourceID, ev wsaudit.Envelope) error {
	id = normalizeSourceID(id)
	if ev.Kind != wsaudit.KindCompaction || id.Source == "" || id.Seq == 0 || id.Tee || id.Key != "" {
		return errors.New("invalid audit checkpoint")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := s.call(ctx, job{
		kind:        jobCheckpoint,
		session:     ev.Session,
		ev:          ev,
		id:          &id,
		rec:         id,
		cancelState: new(atomic.Int32),
	})
	return err
}

// enqueue appends j to the writer's queue in call order. A droppable job
// (an append) is refused with ErrQueueFull once QueueDepth appends wait.
func (s *Store) enqueue(j job, droppable bool) error {
	s.qmu.Lock()
	if s.closed {
		s.qmu.Unlock()
		return ErrClosed
	}
	if droppable && s.appends >= s.opts.QueueDepth {
		s.qmu.Unlock()
		// No log line here: the log may be a file, and the producer must not
		// wait on it. The writer reports the count once it catches up.
		s.dropped.Add(1)
		s.queueDrops.Add(1)
		return ErrQueueFull
	}
	s.queue = append(s.queue, j)
	if droppable {
		s.appends++
	}
	s.qmu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

// take removes every queued job, oldest first.
func (s *Store) take() []job {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	batch := s.queue
	s.queue = nil
	s.appends = 0
	return batch
}

func (s *Store) isClosed() bool {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	return s.closed && len(s.queue) == 0
}

// Recover reports what is retained for session and source, from memory. For
// a ring not yet loaded it queues the load and answers zero: the writer
// applies the same retained and boundary rule to every AppendSourced, so an
// early answer costs at most a renumbered seq, never a duplicate or a late
// append.
func (s *Store) Recover(session, source string) wsaudit.Recovery {
	l := s.ledgerOf(session)
	if l == nil {
		return wsaudit.Recovery{}
	}
	return l.recovery(wsaudit.NormalizeID(source))
}

// Retained reports whether the identity id is retained for session, from
// memory (false for a ring not yet loaded, whose load it queues).
func (s *Store) Retained(session string, id wsaudit.SourceID) bool {
	l := s.ledgerOf(session)
	return l != nil && l.isRetained(normalizeSourceID(id))
}

// Preload queues loading a session's ring, when one exists and is not loaded,
// so capture's recovery questions find it in memory. It never blocks.
func (s *Store) Preload(session string) {
	_ = s.ledgerOf(session)
}

// ledgerOf returns a known session's identity ledger, queuing its ring's
// load when it is not in memory yet (nil then, and for an unknown session).
func (s *Store) ledgerOf(session string) *ledger {
	dir := sessionDirName(wsaudit.NormalizeID(session))
	now := s.opts.Now()
	s.mu.Lock()
	info := s.sessions[dir]
	if info != nil {
		info.lastActive = maxTime(info.lastActive, now)
	}
	s.mu.Unlock()
	if info == nil {
		return nil
	}
	if l := info.led.Load(); l != nil {
		return l
	}
	if info.loading.CompareAndSwap(false, true) {
		if err := s.control(job{kind: jobLoad, session: session}); err != nil {
			info.loading.Store(false)
		}
	}
	return nil
}

// PinCapture marks session as having an active capture attached, protecting
// its ring from idle TTL and LRU ceiling eviction until a matching
// UnpinCapture runs. Pins retain only bounded metadata/offset indexes and
// segment handles, never event bodies. Calls are refcounted so multiple sources
// capturing into the same session stay protected until the last detaches.
func (s *Store) PinCapture(session string) {
	dir := sessionDirName(wsaudit.NormalizeID(session))
	now := s.opts.Now()
	s.mu.Lock()
	s.pins[dir]++
	if info := s.sessions[dir]; info != nil {
		if _, loaded := s.resident[info]; loaded && s.pins[dir] == 1 {
			s.pinnedResident++
		}
		info.lastActive = maxTime(info.lastActive, now)
	}
	s.mu.Unlock()
}

// UnpinCapture releases one active-capture pin on session. When the store is
// above MaxLoadedRings, it queues an asynchronous idle-eviction pass so
// unpinned rings drain back under the ceiling without waiting for the next
// timer tick or write.
func (s *Store) UnpinCapture(session string) {
	dir := sessionDirName(wsaudit.NormalizeID(session))
	now := s.opts.Now()
	s.mu.Lock()
	if n := s.pins[dir]; n <= 1 {
		if info := s.sessions[dir]; n == 1 && info != nil {
			if _, loaded := s.resident[info]; loaded {
				s.pinnedResident--
			}
		}
		delete(s.pins, dir)
	} else {
		s.pins[dir] = n - 1
	}
	if info := s.sessions[dir]; info != nil {
		info.lastActive = maxTime(info.lastActive, now)
	}
	overCap := s.opts.MaxLoadedRings > 0 && len(s.resident) > s.opts.MaxLoadedRings
	s.mu.Unlock()
	if overCap && s.idleQueued.CompareAndSwap(false, true) {
		if err := s.control(job{kind: jobUnloadIdle}); err != nil {
			s.idleQueued.Store(false)
		}
	}
}

// UnloadIdle runs idle TTL and LRU ring eviction on the writer goroutine and
// waits for it to finish.
func (s *Store) UnloadIdle(ctx context.Context) error {
	_, err := s.call(ctx, job{kind: jobUnloadIdle})
	return err
}

// LoadedRings reports how many session rings are currently loaded in memory
// with their in-memory index. Idle append handles may already be closed.
func (s *Store) LoadedRings() int {
	return s.loadedCount()
}

func (s *Store) loadedCount() int {
	s.mu.Lock()
	n := len(s.resident)
	s.mu.Unlock()
	return n
}

// Finalize advances a source's finalized boundary (wsaudit.Recovery.Boundary).
// It runs in call order with every other job and is never dropped. The
// boundary is persisted with a ready append batch, ahead of the next record,
// or when the writer next idles.
func (s *Store) Finalize(_ context.Context, session, source string, boundary uint64) error {
	return s.control(job{kind: jobFinalize, session: session, source: source, seq: boundary})
}

// RecordLoss records that the source record id was finalized without being
// retained. Like Finalize it is never dropped.
func (s *Store) RecordLoss(_ context.Context, session string, id wsaudit.SourceID, reason string) error {
	return s.control(job{kind: jobLoss, session: session, id: &id, reason: reason})
}

// Touch records a lifecycle last-seen time for a session's ring (session
// registration, end, the registry's last copy before it drops a session, or
// daemon start from surviving registrations). An unchanged or older time,
// or a session without a ring, writes nothing. A zero time observes lifecycle
// and invalidates a deferred seal without recording a timestamp. Push every
// IsAlive flip here; a stalled store does not poll for callback-only closes.
func (s *Store) Touch(session string, at time.Time) {
	_ = s.control(job{kind: jobTouch, session: session, at: at})
}

// MarkRunnersKnown signals that runner ownership is known. It is non-blocking,
// idempotent, and queued to the writer as a control job that is never dropped.
// Before this signal provisional running protection records no activity.
func (s *Store) MarkRunnersKnown() {
	_ = s.control(job{kind: jobRunnersKnown})
}

// DeleteSession removes a session's whole audit ring, for an explicit session
// deletion (Decision 8). It returns once the ring is gone.
func (s *Store) DeleteSession(ctx context.Context, session string) error {
	_, err := s.call(ctx, job{kind: jobDelete, session: session})
	return err
}

// Flush waits until every job queued before it has run and any pending
// control lines have been written.
func (s *Store) Flush(ctx context.Context) error {
	_, err := s.call(ctx, job{kind: jobBarrier})
	return err
}

// flushForRead is Flush for read visibility: queued jobs and pending control
// lines land, but the reply never waits for a retention pass. Pressure that
// is already pending is still serviced at the writer's batch boundary.
func (s *Store) flushForRead(ctx context.Context) error {
	_, err := s.call(ctx, job{kind: jobFlushRead})
	return err
}

// RequestSweep queues a retention sweep without waiting for it.
func (s *Store) RequestSweep() {
	_ = s.control(job{kind: jobSweep})
}

// Sweep runs retention now and waits for it.
func (s *Store) Sweep(ctx context.Context) error {
	// Queue before waiting: this opens the registry gate and lets scan completion
	// perform a deferred pass. A second sweep would retry failed victims twice.
	if _, err := s.call(ctx, job{kind: jobSweep}); err != nil {
		return err
	}
	return s.WaitInventory(ctx)
}

// control queues a job that must not be dropped.
func (s *Store) control(j job) error {
	return s.enqueue(j, false)
}

func (s *Store) call(ctx context.Context, j job) (jobResult, error) {
	if j.cancelState != nil {
		if err := ctx.Err(); err != nil {
			return jobResult{}, err
		}
	}
	j.reply = make(chan jobResult, 1)
	if err := s.control(j); err != nil {
		return jobResult{}, err
	}
	select {
	case res := <-j.reply:
		return res, res.err
	case <-ctx.Done():
		if j.cancelState != nil && !j.cancelState.CompareAndSwap(jobStateQueued, jobStateCancelled) {
			if s.opts.checkpointWaitAfterClaim != nil {
				s.opts.checkpointWaitAfterClaim()
			}
			select {
			case res := <-j.reply:
				return res, res.err
			case <-s.done:
				return s.replyOrClosed(j.reply)
			}
		}
		return jobResult{}, ctx.Err()
	case <-s.done:
		return s.replyOrClosed(j.reply)
	}
}

// replyOrClosed prefers a reply already buffered before s.done closed (the
// writer sends j.reply strictly before closing s.done on shutdown drain).
func (s *Store) replyOrClosed(reply <-chan jobResult) (jobResult, error) {
	select {
	case res := <-reply:
		return res, res.err
	default:
		return jobResult{}, ErrClosed
	}
}

// Close drains the queue, writes any pending control lines, and closes every
// held handle.
func (s *Store) Close() error {
	// First: a scan may be waiting on the writer, which still runs here.
	s.scans.close()
	s.qmu.Lock()
	s.closed = true
	s.qmu.Unlock()
	s.scanCancel()
	s.scanWG.Wait()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	<-s.done
	s.coldMu.Lock()
	s.cold = nil
	s.coldMu.Unlock()
	s.clearPageReads(nil, true)
	return nil
}
