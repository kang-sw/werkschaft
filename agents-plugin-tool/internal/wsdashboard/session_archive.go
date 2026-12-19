package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const sessionsArchiveDirName = "sessions-archive"

// SessionArchiveRuntime releases runner ownership before a directory move.
// AdoptArchived reloads state without starting a process.
type SessionArchiveRuntime interface {
	ArchiveFacts([]string) map[string]ArchiveRuntimeFacts
	ArchiveDetach(string) error
	AdoptArchived(string) error
}

// SessionArchiveRelations supplies indexed ownership discovery for production runtimes.
type SessionArchiveRelations interface{ ArchiveRelatedIDs([]string) []string }

// SessionArchiveReady optionally blocks archive migration until runtime startup
// dependencies (such as runner records and cron) are bound.
type SessionArchiveReady interface {
	WaitArchiveReady(context.Context) error
}

// SessionArchiveExpirer optionally purges durable runner state for a
// retention-expired session whose RAM ownership was already detached.
type SessionArchiveExpirer interface {
	ExpireArchived(string) error
}

type ArchiveRuntimeFacts struct {
	Known, Resident, Parked, Closed, Retired             bool
	Lead, UserMessagePreRouter                           bool
	Parent, CompanionRole, MiniOwnerReplyID, MiniReplyID string
	LastActiveAt, CreatedAt, EndedAt                     time.Time
	UnreadMail, ExecLive                                 int
	CronHeld, CronScheduled, TurnOpen, Busy              bool
	CronUnverified                                       bool // RAM has no authoritative inbox proof; ArchiveDetach must verify.
}

var ErrArchiveBusy = errors.New("wsdashboard: session busy; archive refused")
var ErrArchiveMissing = errors.New("wsdashboard: archived session missing")

type archiveGroup struct {
	ID      string
	Members []archiveMember
	closure []string
	// parentLink is the open parent of a (3789)=a tier-1 group: its closure is
	// only the child's own subtree, and the parent is consulted solely to
	// re-derive ParentClosed under the lane.
	parentLink string
	detached   map[string]archiveFacts
}
type archiveMember struct {
	ID, Bucket string
	Row        wsmeta.CatalogRow
	Stamp      time.Time        // classification's raw registration LastSeen
	DirStamp   wsstate.DirStamp // optional classification directory identity
}

type registrationFallbackKey struct {
	dir, id string
}

// A catalog miss is reusable until invalidation. Only a stable sessions
// stamp proves the hot directory is still absent across external writes.
type registrationFallbackEntry struct {
	location wsmeta.ArchiveLocation
	rowJSON  []byte // immutable, retained only for archived and conflicting rows
	negative wsstate.DirStamp
}

// Lock order is archive.mu, then sorted index lanes. Runner callbacks must
// enter without runner locks. Hold mu for one group or promotion only, never
// across an eviction pass; interactive promotion waits at most one group.
type sessionArchive struct {
	// The fallback cache owns this token under its leaf mutex. Its entries
	// must never retain the entire daemon or survive an archive replacement.
	registrationIdentity     *byte
	registrationCatalogReads atomic.Int64
	catalogEpoch             atomic.Uint64

	dir                                       string
	meta                                      *wsmeta.Store
	idx                                       *Index
	layout                                    *railLayoutStore
	rt                                        SessionArchiveRuntime
	daemon                                    *Daemon
	now                                       func() time.Time
	rename                                    func(string, string) error
	recheck                                   func(context.Context, archiveGroup, map[string]ArchiveRuntimeFacts) error
	mu                                        sync.Mutex // serializes catalog/location changes, including lazy recovery
	admissions                                sync.Map   // id -> admission time; RAM only, expires after cooldown
	coldReads                                 coldReadCache
	evictions                                 sync.Map
	cache                                     map[string]wsmeta.CatalogRow
	order                                     []string // least recently used first; at most 256 locations
	listedMu                                  sync.Mutex
	listed                                    []string
	listedSorted                              bool
	listedCaptured                            bool
	listedConsumed                            bool
	reconciled                                atomic.Bool // this boot recovered intents and reconciled the hot listing
	workerDone                                chan struct{}
	repairReadDir                             func(string) ([]os.DirEntry, error)
	repairBuckets                             []os.DirEntry
	wake                                      chan struct{}
	detachRefused                             sync.Map // hot member ID -> retry time; bounded by refused hot working set
	dirty                                     sync.Map
	evictRetry                                sync.Map // notified, previously refused IDs retried ahead of the cursor
	passing                                   atomic.Bool
	evictHitCap                               atomic.Bool
	skippedInvalidLogOnce                     atomic.Bool
	registrationReads, promotions, rearchives atomic.Int64
	yield                                     func(context.Context) error
	after                                     func(time.Duration) <-chan time.Time
	// upkeepAfter arms the hot-catalog upkeep and due timers separately from
	// the eviction debounce (after), so either can be driven independently.
	upkeepAfter func(time.Duration) <-chan time.Time
	// putHot overrides the hot catalog upkeep write (tests inject failures).
	putHot      func(context.Context, []wsmeta.CatalogRow, []wsmeta.HotDue, []string, *wsmeta.HotBackfill) error
	hotMu       sync.Mutex
	relSig      map[string]string // hot ID -> relational signature; bounded by the hot set
	backfillIDs []string          // one-shot backfill snapshot, released on completion
	backfilled  atomic.Bool
	backfillAt  *wsmeta.HotBackfill // RAM copy of the persisted backfill cursor after the first read
	// evictBackedOff marks the 1h zero-progress backoff that new eligibility ends.
	evictBackedOff atomic.Bool
	evictCursor    *wsmeta.EvictCursor // RAM keyset position; touched only by the single-flight pass
	evictCycle     evictCycleState     // touched only by the single-flight pass
	// evictIdle reports that the last pass completed a full keyset cycle
	// without moving anything (Rule 9: back off instead of rescanning).
	evictIdle atomic.Bool
	// Cost counters for (3792)=a contracts and measurements.
	factsCollected, catalogWrites, dueWrites, candidateRows atomic.Int64
	// Gradual retention expiry worker state and bounded-cost instrumentation.
	expiryWake      chan struct{}
	expiryReady     chan struct{}
	expiryReadyOnce sync.Once
	expiryAfter     func(time.Duration) <-chan time.Time
	expiryRemove    func(string) error // test seam for os.RemoveAll on trash dir
	expiryPassDone  func(deleted int, err error)
	expiryPassing   atomic.Bool
	expiryCursor    *wsmeta.ExpiryCursor // RAM keyset cursor; touched only by single-flight expiryPass
	expiryMu        sync.Mutex
	expiryLastPass  time.Time
	// Bounded-cost counters for expiry pass tests.
	expiryCandidatesRead, expiryFactsCollected, expiryDirsTouched, expiryDeleted atomic.Int64
	// RAM hot-row expiry basis cache for rail countdown parity (O(1) render lookup).
	hotExpiryMu sync.RWMutex
	hotExpiry   map[string]int64
	// In-memory archive high-water sequence and migration classification flag for
	// /rail/history and #r-rhseq without per-request DB metadata lookups.
	seqHigh         atomic.Int64
	seqInit         atomic.Bool
	classified      atomic.Bool
	coldReaderCalls atomic.Int64
}

func ArchivedSessionDir(dir, bucket, id string) string {
	return filepath.Join(dir, sessionsArchiveDirName, bucket, id)
}
func newSessionArchive(d *Daemon) *sessionArchive {
	if d == nil || d.meta == nil {
		return nil
	}
	a := &sessionArchive{dir: d.dir, meta: d.meta, idx: d.index, layout: d.layout, daemon: d, rt: d.archiveRuntime, now: time.Now, rename: os.Rename, wake: make(chan struct{}, 1), expiryWake: make(chan struct{}, 1), expiryReady: make(chan struct{}), cache: make(map[string]wsmeta.CatalogRow)}
	if d.index != nil {
		d.index.archive = a
	}
	a.recheck = a.recheckLadder
	return a
}
func (a *sessionArchive) Enabled() bool { return a != nil && a.meta != nil }

// noteCatalogWrite invalidates cached dormant membership evidence after a
// catalog mutation. Known affected IDs drop individually so unrelated
// maintenance writes do not force a full historical re-read; no IDs advances
// the catalog epoch as a conservative fallback.
func (a *sessionArchive) noteCatalogWrite(ids ...string) {
	if a == nil {
		return
	}
	if len(ids) == 0 {
		a.catalogEpoch.Add(1)
		return
	}
	if a.daemon != nil {
		a.daemon.virtualRetain.forget(ids...)
	}
}

func (a *sessionArchive) initArchiveState(ctx context.Context) {
	if a == nil || a.meta == nil {
		return
	}
	if maxSeq, err := a.meta.MaxArchiveSeq(ctx); err == nil {
		a.raiseSeqHighSilent(maxSeq)
		a.seqInit.Store(true)
	}
	if m, err := a.meta.ArchiveMigrationState(ctx); err == nil && (m.Classified || m.Complete) {
		a.classified.Store(true)
	}
}

func (a *sessionArchive) raiseSeqHighSilent(seq int64) bool {
	if a == nil || seq <= 0 {
		return false
	}
	for {
		cur := a.seqHigh.Load()
		if seq <= cur {
			return false
		}
		if a.seqHigh.CompareAndSwap(cur, seq) {
			return true
		}
	}
}

func (a *sessionArchive) raiseSeqHigh(seq int64) {
	if a.raiseSeqHighSilent(seq) {
		a.wakeRail()
	}
}

func (a *sessionArchive) wakeRail() {
	if a != nil && a.daemon != nil && a.daemon.broker != nil {
		a.daemon.broker.wake(railListRepoKey)
	}
}

func (a *sessionArchive) seqHighValue() int64 {
	if a == nil {
		return 0
	}
	if !a.seqInit.Load() && a.meta != nil {
		if maxSeq, err := a.meta.MaxArchiveSeq(context.Background()); err == nil {
			a.raiseSeqHighSilent(maxSeq)
			a.seqInit.Store(true)
		}
	}
	return a.seqHigh.Load()
}

func (a *sessionArchive) isClassified(ctx context.Context) (bool, error) {
	if a == nil || a.meta == nil {
		return false, nil
	}
	if a.classified.Load() {
		return true, nil
	}
	m, err := a.meta.ArchiveMigrationState(ctx)
	if err != nil {
		return false, err
	}
	if m.Classified || m.Complete {
		a.classified.Store(true)
		return true, nil
	}
	return false, nil
}
func (a *sessionArchive) evicting(id string) bool {
	if a == nil {
		return false
	}
	_, ok := a.evictions.Load(id)
	return ok
}
func (a *sessionArchive) evictLocation(id string) {
	if a == nil {
		return
	}
	delete(a.cache, id)
	for i, v := range a.order {
		if v == id {
			a.order = append(a.order[:i], a.order[i+1:]...)
			break
		}
	}
}
func (a *sessionArchive) invalidate(id string) {
	if a == nil {
		return
	}
	a.evictLocation(id)
	registrationFallbacks.invalidate(a.dir, id)
}
func (a *sessionArchive) row(ctx context.Context, id string) (wsmeta.CatalogRow, error) {
	if r, ok := a.cache[id]; ok {
		a.evictLocation(id)
		a.remember(r)
		return r, nil
	}
	rows, err := a.meta.CatalogGet(ctx, []string{id})
	return rows[id], err
}
func (a *sessionArchive) remember(r wsmeta.CatalogRow) {
	if r.Location != wsmeta.ArchiveArchived && r.Location != wsmeta.ArchiveConflict {
		return
	}
	a.evictLocation(r.ReplyID)
	if len(a.order) >= 256 {
		a.evictLocation(a.order[0])
	}
	a.cache[r.ReplyID] = r
	a.order = append(a.order, r.ReplyID)
}
func archiveExists(path string) bool { st, err := os.Stat(path); return err == nil && st.IsDir() }
func (a *sessionArchive) lane(ids []string) func() {
	if a.idx == nil {
		return func() {}
	}
	ids = append([]string(nil), ids...)
	sort.Strings(ids)
	lanes := make([]*lane, len(ids))
	for i, id := range ids {
		a.idx.lanesMu.Lock()
		lanes[i] = a.idx.hold(id)
		a.idx.lanesMu.Unlock()
		lanes[i].mu.Lock()
	}
	return func() {
		for i := len(ids) - 1; i >= 0; i-- {
			lanes[i].mu.Unlock()
			a.idx.lanesMu.Lock()
			a.idx.unhold(ids[i], lanes[i])
			a.idx.lanesMu.Unlock()
		}
	}
}
func (a *sessionArchive) Resolve(id string) (string, wsmeta.ArchiveLocation, bool) {
	if a == nil || !ValidReplyID(id) {
		return "", "", false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	release := a.lane([]string{id})
	defer release()
	ctx := context.Background()
	if err := a.recoverID(ctx, id); err != nil {
		return "", "", false
	}
	if marked, err := a.meta.ExpiryMarked(ctx, []string{id}); err != nil || len(marked) > 0 {
		return "", "", false
	}
	hot := SessionDir(a.dir, id)
	r, err := a.row(ctx, id)
	if err != nil {
		return "", "", false
	}
	if archiveExists(hot) {
		if r.Location == wsmeta.ArchiveArchived {
			r.Location = wsmeta.ArchiveConflict
			if a.put(ctx, r) != nil {
				return "", "", false
			}
		}
		loc := wsmeta.ArchiveHot
		if r.Location == wsmeta.ArchiveConflict {
			loc = wsmeta.ArchiveConflict
		}
		return hot, loc, true
	}
	if r.Location == wsmeta.ArchiveArchived || r.Location == wsmeta.ArchiveConflict {
		if !validArchiveBucket(r.BucketDate) {
			r.Location = wsmeta.ArchiveMissing
			_ = a.put(ctx, r)
			return "", "", false
		}
		cold := ArchivedSessionDir(a.dir, r.BucketDate, id)
		if archiveExists(cold) {
			a.remember(r)
			return cold, wsmeta.ArchiveArchived, true
		}
		r.Location = wsmeta.ArchiveMissing
		_ = a.put(ctx, r)
	}
	return "", "", false
}
func (a *sessionArchive) ResolveCopy(id string) (string, bool) {
	if a == nil || !ValidReplyID(id) {
		return "", false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	release := a.lane([]string{id})
	defer release()
	if a.recoverID(context.Background(), id) != nil {
		return "", false
	}
	if marked, err := a.meta.ExpiryMarked(context.Background(), []string{id}); err != nil || len(marked) > 0 {
		return "", false
	}
	r, err := a.row(context.Background(), id)
	if err != nil || r.Location != wsmeta.ArchiveConflict || !validArchiveBucket(r.BucketDate) {
		return "", false
	}
	path := ArchivedSessionDir(a.dir, r.BucketDate, id)
	return path, archiveExists(path)
}
func (a *sessionArchive) put(ctx context.Context, r wsmeta.CatalogRow) error {
	a.coldReads.forget(r.ReplyID)
	a.invalidate(r.ReplyID)
	r.UpdatedAt = a.now().UnixMilli()
	if r.Location == wsmeta.ArchiveConflict && a.daemon != nil && a.daemon.log != nil {
		fmt.Fprintf(a.daemon.log, "dashboard: session archive conflict %s; keeping both copies\n", r.ReplyID)
	}
	if r.Location == wsmeta.ArchiveHot || r.Location == wsmeta.ArchiveConflict || r.Location == wsmeta.ArchiveArchived {
		seq, err := a.meta.CatalogPutBatchSeq(ctx, []wsmeta.CatalogRow{r}, nil)
		if err != nil {
			return err
		}
		a.noteCatalogWrite(r.ReplyID)
		a.raiseSeqHigh(seq)
	} else {
		if err := a.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{r}, nil); err != nil {
			return err
		}
		a.noteCatalogWrite(r.ReplyID)
	}
	a.invalidate(r.ReplyID)
	if r.Location == wsmeta.ArchiveMissing {
		if err := a.meta.RequestArchiveRepair(ctx); err != nil {
			return err
		}
		a.notifyArchive(r.ReplyID)
	}
	return nil
}
func renameRetry(ctx context.Context, rename func(string, string) error, src, dst string) error {
	var err error
	delay := 50 * time.Millisecond
	for n := 0; n < 6; n++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		err = rename(src, dst)
		if err == nil || !isRetryableRename(err) {
			return err
		}
		if n == 5 {
			break
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		delay = min(2*delay, time.Second)
	}
	return fmt.Errorf("retry session rename: %w", err)
}
func (a *sessionArchive) recheckGroup(ctx context.Context, g archiveGroup, facts map[string]ArchiveRuntimeFacts) error {
	for _, m := range g.Members {
		if a.recentAdmission(m.ID) {
			return ErrArchiveBusy
		}
		src := SessionDir(a.dir, m.ID)
		if !archiveExists(src) {
			return ErrArchiveMissing
		}
		if wslive.RingPinned(wslive.RingDir(src)) || (a.daemon != nil && a.daemon.live.hasOwner(m.ID)) {
			return ErrArchiveBusy
		}
		f := facts[m.ID]
		if f.Resident && !f.Parked && !f.Closed || f.ExecLive > 0 || f.CronHeld || f.CronScheduled || f.TurnOpen || f.Busy {
			return ErrArchiveBusy
		}
		if m.DirStamp.Identity != "" {
			st, err := os.Stat(src)
			if err != nil || !wsstate.MatchDirStamp(m.DirStamp, st) {
				return ErrArchiveBusy
			}
		}
		unlock, ok, err := TryLockRegistration(a.dir, m.ID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrArchiveBusy
		}
		reg, err := ReadRegistrationFresh(a.dir, m.ID)
		unlock()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if reg.Hosted && a.rt == nil {
			return ErrArchiveBusy
		}
		if !reg.LastSeen().Equal(m.Stamp) {
			return ErrArchiveBusy
		}

		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}
func (a *sessionArchive) forget(id string) {
	a.coldReads.forget(id)
	forgetRegistration(RegistrationPath(a.dir, id))
	if d := a.daemon; d != nil {
		if d.snapshots != nil {
			d.snapshots.Forget(a.dir, id)
		}
		if d.entries != nil {
			d.entries.drop(id)
		}
		if d.entryFiles != nil {
			d.entryFiles.drop(id)
		}
		if f, ok := d.source.(SessionForgetter); ok {
			f.ForgetSession(id)
		}
	}
	src := SessionDir(a.dir, id)
	wsinbox.InvalidateNames(src, filepath.Join(src, "inbox"))
}
func (a *sessionArchive) archiveGroup(ctx context.Context, g archiveGroup) error {
	if !a.Enabled() || len(g.Members) == 0 {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, m := range g.Members {
		if until, ok := a.detachRefused.Load(m.ID); ok {
			if a.now().Before(until.(time.Time)) {
				return ErrArchiveBusy
			}
			a.detachRefused.Delete(m.ID)
		}
	}
	var ids []string
	var intents []wsmeta.ArchiveIntent
	var rows []wsmeta.CatalogRow
	seen := map[string]bool{}
	for _, m := range g.Members {
		if !ValidReplyID(m.ID) || !validArchiveBucket(m.Bucket) || seen[m.ID] {
			return fmt.Errorf("invalid archive member")
		}
		seen[m.ID] = true
		ids = append(ids, m.ID)
		r := m.Row
		r.ReplyID = m.ID
		r.BucketDate = m.Bucket
		r.GroupID = g.ID
		rows = append(rows, r)
		intents = append(intents, wsmeta.ArchiveIntent{ReplyID: m.ID, GroupID: g.ID, Op: "archive", Src: filepath.ToSlash(filepath.Join(sessionsDirName, m.ID)), Dst: filepath.ToSlash(filepath.Join(sessionsArchiveDirName, m.Bucket, m.ID)), BucketDate: m.Bucket, CreatedAt: a.now().UnixMilli()})
	}
	release := a.lane(ids)
	defer release()
	for _, id := range ids {
		if err := a.recoverID(ctx, id); err != nil {
			return err
		}
	}
	if err := a.meta.ArchiveBegin(ctx, intents, a.layout.shadowRowsFor(ids)); err != nil {
		return err
	}
	defer func() {
		for _, id := range ids {
			a.invalidate(id)
		}
	}()
	var detached []string
	var moved []wsmeta.ArchiveIntent
	rollback := func(cause error) error {
		// Retain recovery authority until every reversed rename succeeds.
		repairCtx := context.WithoutCancel(ctx)
		for i := len(moved) - 1; i >= 0; i-- {
			in := moved[i]
			if err := renameRetry(repairCtx, a.rename, filepath.Join(a.dir, in.Dst), filepath.Join(a.dir, in.Src)); err != nil {
				return errors.Join(cause, err)
			}
		}
		err := a.meta.ArchiveAbort(repairCtx, g.ID)
		for _, id := range detached {
			if a.rt != nil {
				err = errors.Join(err, a.rt.AdoptArchived(id))
			}
		}
		return errors.Join(cause, err)
	}
	g.detached = make(map[string]archiveFacts)
	if len(g.closure) == 0 {
		g.closure = append([]string(nil), ids...)
	}
	facts := map[string]ArchiveRuntimeFacts{}
	if a.rt != nil {
		facts = a.rt.ArchiveFacts(ids)
	}
	if err := a.recheck(ctx, g, facts); err != nil {
		return rollback(err)
	}
	for i, in := range intents {
		// Recheck immediately before each rename: external writers do not hold an index lane.
		member := g.Members[i]
		member.DirStamp = wsstate.DirStamp{}
		fresh := map[string]ArchiveRuntimeFacts{}
		if a.rt != nil {
			fresh = a.rt.ArchiveFacts([]string{member.ID})
		}
		if err := a.recheck(ctx, archiveGroup{ID: g.ID, Members: []archiveMember{member}, closure: g.closure, parentLink: g.parentLink, detached: g.detached}, fresh); err != nil {
			return rollback(err)
		}
		if a.rt != nil {
			if err := a.rt.ArchiveDetach(in.ReplyID); err != nil {
				if errors.Is(err, ErrArchiveBusy) {
					for _, member := range g.Members {
						a.detachRefused.Store(member.ID, a.now().Add(time.Hour))
					}
				}
				return rollback(err)
			}
			detached = append(detached, in.ReplyID)
			var session Session
			_ = json.Unmarshal(member.Row.RowJSON, &session)
			if session.ReplyID == "" {
				session = Session{Registration: Registration{ReplyID: member.ID}}
			}
			// ParentClosed is re-derived under the lane; never inferred from the tier.
			g.detached[member.ID] = archiveFacts{Session: session, Runtime: fresh[member.ID], Catalog: member.Row}
		}
		a.evictions.Store(in.ReplyID, struct{}{})
		defer a.evictions.Delete(in.ReplyID)
		a.forget(in.ReplyID)
		dst := filepath.Join(a.dir, in.Dst)
		if archiveExists(dst) {
			r := rows[i]
			r.Location = wsmeta.ArchiveConflict
			if err := a.put(context.WithoutCancel(ctx), r); err != nil {
				return rollback(err)
			}
			return rollback(ErrArchiveBusy)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return rollback(err)
		}
		if err := renameRetry(ctx, a.rename, filepath.Join(a.dir, in.Src), dst); err != nil {
			return rollback(err)
		}
		moved = append(moved, in)
	}
	seq, err := a.meta.ArchiveCommit(ctx, g.ID, rows)
	if err != nil {
		return rollback(err)
	}
	memberIDs := make([]string, 0, len(rows))
	for _, r := range rows {
		memberIDs = append(memberIDs, r.ReplyID)
	}
	a.noteCatalogWrite(memberIDs...)
	a.raiseSeqHigh(seq)
	for _, r := range rows {
		a.invalidate(r.ReplyID)
		a.dropHotExpiry(r.ReplyID)
		if a.idx != nil {
			a.idx.evictArchived(r.ReplyID)
		}
		if archiveExists(SessionDir(a.dir, r.ReplyID)) {
			r.Location = wsmeta.ArchiveConflict
			if err := a.put(ctx, r); err != nil {
				return err
			}
		}
	}
	return nil
}
func validArchiveBucket(s string) bool {
	t, err := time.Parse("20060102", s)
	return err == nil && t.Format("20060102") == s
}

// InvalidateSessionArchiveLocation drops a deleted location. Call without index
// lanes or runner locks held.
func (d *Daemon) InvalidateSessionArchiveLocation(id string) {
	if d == nil || d.archive == nil {
		return
	}
	d.archive.mu.Lock()
	defer d.archive.mu.Unlock()
	d.archive.coldReads.forget(id)
	d.archive.invalidate(id)
}
