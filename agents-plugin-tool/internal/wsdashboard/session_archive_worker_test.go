package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestArchiveRepairResumeRelocatesAndCatalogsOrphans(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 0)
	ctx := context.Background()
	a.repairReadDir = func(string) ([]os.DirEntry, error) { t.Fatal("listing without inconsistency"); return nil, nil }
	shadowOK(t, a.repairStep(ctx)) // no inconsistency: archive root need not exist
	a.repairReadDir = nil
	for i := 0; i < 65; i++ {
		id := fmt.Sprintf("repair%03d", i)
		path := ArchivedSessionDir(a.dir, "20261211", id)
		shadowOK(t, os.MkdirAll(path, 0700))
		reg := Registration{ReplyID: id, RegisteredAt: a.now().Add(-48 * time.Hour).Format(time.RFC3339)}
		raw, _ := json.Marshal(reg)
		shadowOK(t, os.WriteFile(filepath.Join(path, registrationFileName), raw, 0600))
	}
	shadowOK(t, a.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{ReplyID: "repair000", Location: wsmeta.ArchiveArchived, BucketDate: "20260101"}}, nil))
	if _, _, ok := a.Resolve("repair000"); ok {
		t.Fatal("bad locator resolved")
	}
	crash := errors.New("crash after checkpoint")
	a.yield = func(context.Context) error { return crash }
	if err := a.repairStep(ctx); !errors.Is(err, crash) {
		t.Fatalf("checkpoint: %v", err)
	}
	state, err := a.meta.ArchiveRepairState(ctx)
	shadowOK(t, err)
	if !state.Pending || state.Entry != "repair063" {
		t.Fatalf("checkpoint %+v", state)
	}
	a.yield = nil
	shadowOK(t, a.repairStep(ctx))
	state, err = a.meta.ArchiveRepairState(ctx)
	shadowOK(t, err)
	if state.Pending {
		t.Fatal("repair did not complete")
	}
	rows, err := a.meta.CatalogGet(ctx, []string{"repair000", "repair064"})
	shadowOK(t, err)
	for _, id := range []string{"repair000", "repair064"} {
		r := rows[id]
		if r.Location != wsmeta.ArchiveArchived || r.BucketDate != "20261211" {
			t.Fatalf("%s %+v", id, r)
		}
	}
	if path, _, ok := a.Resolve("repair000"); !ok || path != ArchivedSessionDir(a.dir, "20261211", "repair000") {
		t.Fatal("relocated cache unresolved")
	}
}

type archiveCountSource struct {
	*fakeSource
	asks, acks int
}

func (s archiveCountSource) ArchiveCounts(Registration) (int, int, bool) { return s.asks, s.acks, true }
func TestArchiveCountsPreservesUnreadWithoutRuntimeHydration(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 0)
	ctx := context.Background()
	s := Session{Registration: Registration{ReplyID: "cold"}}
	raw, _ := json.Marshal(s)
	a.daemon.source = archiveCountSource{newFakeSource(), 4, 3}
	shadowOK(t, a.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{ReplyID: "cold", Location: wsmeta.ArchiveArchived, BucketDate: "20261211", RowJSON: raw, UnreadMail: 7}}, nil))
	shadowOK(t, a.refreshArchiveCounts(ctx, "cold"))
	rows, err := a.meta.CatalogGet(ctx, []string{"cold"})
	shadowOK(t, err)
	r := rows["cold"]
	if r.UnreadMail != 7 || r.OpenAsks != 4 || r.OpenAcks != 3 {
		t.Fatalf("counts %+v", r)
	}
	if a.hotCount() != 0 {
		t.Fatal("count refresh hydrated cold session")
	}
}
func TestArchiveEvictDebounceAndSingleFlight(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 501)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shadowOK(t, a.meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))
	armed := make(chan time.Duration, 2)
	tick := make(chan time.Time, 1)
	a.after = func(d time.Duration) <-chan time.Time { armed <- d; return tick }
	finished := make(chan struct{})
	go func() { defer close(finished); a.runWorker(ctx) }()
	defer func() { cancel(); wstestutil.WaitSignal(t, "worker stopped", finished) }()
	var duration time.Duration
	wstestutil.Wait(t, "debounce armed", func() (bool, string) {
		select {
		case duration = <-armed:
			return true, "armed"
		default:
			return false, "waiting"
		}
	})
	if duration < 30*time.Second {
		t.Fatal("debounce too short")
	}
	if a.hotCount() != 501 {
		t.Fatal("evicted before timer")
	}
	a.passing.Store(true)
	n, err := a.evictPass(ctx)
	shadowOK(t, err)
	if n != 0 {
		t.Fatal("concurrent pass entered")
	}
	a.passing.Store(false)
	tick <- a.now()
	wstestutil.Wait(t, "eviction timer moved one", func() (bool, string) { n := a.hotCount(); return n == 500, fmt.Sprint(n) })
}

func TestArchiveMigrationConcurrentPromotion(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 501)
	ctx := context.Background()
	for {
		m, err := a.meta.ArchiveMigrationState(ctx)
		shadowOK(t, err)
		if m.Classified {
			break
		}
		_, err = a.migrateStep(ctx)
		shadowOK(t, err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	check := a.recheck
	a.recheck = func(ctx context.Context, g archiveGroup, f map[string]ArchiveRuntimeFacts) error {
		select {
		case <-entered:
		default:
			close(entered)
			<-release
		}
		return check(ctx, g, f)
	}
	migration := make(chan error, 1)
	migrationDone := make(chan struct{})
	go func() { defer close(migrationDone); _, err := a.migrateStep(ctx); migration <- err }()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		wstestutil.WaitSignal(t, "migration joined", migrationDone)
	})
	wstestutil.WaitSignal(t, "migration holds group", entered)
	promotion := make(chan error, 1)
	promotionDone := make(chan struct{})
	go func() { defer close(promotionDone); _, err := a.Promote(ctx, "fixture00000"); promotion <- err }()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		wstestutil.WaitSignal(t, "promotion joined", promotionDone)
	})
	close(release)
	var migrationErr, promotionErr error
	wstestutil.Wait(t, "migration complete", func() (bool, string) {
		select {
		case migrationErr = <-migration:
			return true, "done"
		default:
			return false, "waiting"
		}
	})
	shadowOK(t, migrationErr)
	wstestutil.Wait(t, "promotion complete", func() (bool, string) {
		select {
		case promotionErr = <-promotion:
			return true, "done"
		default:
			return false, "waiting"
		}
	})
	shadowOK(t, promotionErr)
	a.idx.RefreshSession("fixture00000")
	_, err := a.evictPass(ctx)
	shadowOK(t, err)
	rows, err := a.meta.CatalogGet(ctx, []string{"fixture00000"})
	shadowOK(t, err)
	if r := rows["fixture00000"]; r.Location != wsmeta.ArchiveHot || r.PromotedAt == 0 {
		t.Fatalf("promotion overwritten: %+v", r)
	}
	if a.promotions.Load() != 1 || a.rearchives.Load() != 0 {
		t.Fatalf("promotion=%d rearchive=%d", a.promotions.Load(), a.rearchives.Load())
	}
}

func TestArchiveWorkerRetriesTransientMigrationFailure(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	a.yield = func(context.Context) error {
		calls++
		if calls == 1 {
			return errors.New("transient checkpoint failure")
		}
		return nil
	}
	armed := make(chan time.Duration, 4)
	tick := make(chan time.Time, 1)
	a.after = func(d time.Duration) <-chan time.Time { armed <- d; return tick }
	finished := make(chan struct{})
	go func() { defer close(finished); a.runWorker(ctx) }()
	defer func() { cancel(); wstestutil.WaitSignal(t, "retry worker stopped", finished) }()
	var delay time.Duration
	wstestutil.Wait(t, "migration retry armed", func() (bool, string) {
		select {
		case delay = <-armed:
			return true, "armed"
		default:
			return false, "waiting"
		}
	})
	if delay != time.Second {
		t.Fatalf("retry delay %s", delay)
	}
	a.notifyArchive("fixture00000") // Notifications remain serviceable during backoff.
	tick <- a.now()
	wstestutil.Wait(t, "worker resumed durable migration", func() (bool, string) {
		state, err := a.meta.ArchiveMigrationState(ctx)
		return err == nil && state.Complete, fmt.Sprintf("%+v %v", state, err)
	})
}

type syncArchiveLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *syncArchiveLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *syncArchiveLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func TestArchiveWorkerWakeEmptyIDDoesNotLogError(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 0)
	log := &syncArchiveLog{}
	a.daemon.log = log
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shadowOK(t, a.meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))
	shadowOK(t, a.meta.RequestArchiveRepair(ctx))
	repaired := make(chan struct{})
	var repairedOnce sync.Once
	a.repairReadDir = func(string) ([]os.DirEntry, error) {
		repairedOnce.Do(func() { close(repaired) })
		return nil, os.ErrNotExist
	}
	finished := make(chan struct{})
	go func() { defer close(finished); a.runWorker(ctx) }()
	defer func() { cancel(); wstestutil.WaitSignal(t, "empty-wake worker stopped", finished) }()
	wstestutil.WaitSignal(t, "startup empty wake serviced repair", repaired)
	wstestutil.Wait(t, "repair cleared", func() (bool, string) {
		state, err := a.meta.ArchiveRepairState(ctx)
		return err == nil && !state.Pending, fmt.Sprintf("%+v %v", state, err)
	})
	// Even if an empty/invalid key was placed into dirty directly, wake skips it cleanly.
	a.dirty.Store("", struct{}{})
	a.dirty.Store("../bad", struct{}{})
	a.serviceArchiveWake(ctx)
	if got := log.String(); got != "" {
		t.Fatalf("unexpected worker log: %q", got)
	}
}

type childTierRuntime struct {
	archiveRuntimeFake
	facts map[string]ArchiveRuntimeFacts
	busy  map[string]bool
}

func (r *childTierRuntime) ArchiveFacts(ids []string) map[string]ArchiveRuntimeFacts {
	out := make(map[string]ArchiveRuntimeFacts, len(ids))
	for _, id := range ids {
		if f, ok := r.facts[id]; ok {
			out[id] = f
		}
	}
	return out
}

func (r *childTierRuntime) ArchiveDetach(id string) error {
	if r.busy[id] {
		return ErrArchiveBusy
	}
	return r.archiveRuntimeFake.ArchiveDetach(id)
}

// A closed child pinned by static input (unread mail, a pending report) is
// Tier 1 only when its parent is closed: under (3789)=a an open or unknown
// parent leaves it Tier 5 "pending input". When the parent was already
// evicted (present only as an archived catalog row, not in the hot index),
// populateArchiveParentClosed's archived-catalog fallback is what marks the
// parent closed, so upkeep and the eviction candidate path both see Tier 1.
func TestArchiveEvictPreservesTier1ParentClosed(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 1)
	ctx := context.Background()
	now := a.now()
	rt := &childTierRuntime{facts: map[string]ArchiveRuntimeFacts{}, busy: map[string]bool{}}
	a.rt = rt
	project := t.TempDir() // the index admits only registrations with a project
	addEnded := func(id string, agent bool) {
		shadowOK(t, WriteRegistration(a.dir, Registration{ReplyID: id, Agent: agent, Project: project, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339), EndedAt: now.Add(-47 * time.Hour).Format(time.RFC3339)}))
		a.idx.RefreshSession(id)
	}
	// childhot: the parent is hot and ended (resolved through the hot index).
	addEnded("parenthot", false)
	addEnded("childhot", true)
	rt.facts["parenthot"] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: true}
	rt.facts["childhot"] = ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "parenthot", UnreadMail: 1}
	// childarch: the parent exists only as an archived catalog row.
	addEnded("childarch", true)
	rt.facts["childarch"] = ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "parentarchived", PendingReports: 1}
	a.idx.Settle()
	for _, id := range []string{"parenthot", "childhot", "childarch"} {
		if _, hot := a.idx.PeekSession(id); !hot {
			t.Fatalf("%s must be in the hot index", id)
		}
	}
	if _, hot := a.idx.PeekSession("parentarchived"); hot {
		t.Fatal("parentarchived must not be in the hot index")
	}
	shadowOK(t, a.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{
		{ReplyID: "parentarchived", Location: wsmeta.ArchiveArchived, BucketDate: "20261210", Tier: 2},
	}, nil))

	// Without a closed parent the static pin keeps each child Tier 5.
	for _, id := range []string{"childhot", "childarch"} {
		f := archiveFacts{Session: Session{Registration: Registration{ReplyID: id, Agent: true, EndedAt: now.Format(time.RFC3339)}}, Runtime: rt.facts[id]}
		if tier, why := classifyArchiveTier(f, now); tier != 5 || why != "pending input" {
			t.Fatalf("%s with an open parent = %d %q, want 5 pending input", id, tier, why)
		}
	}

	// Upkeep derives the hot rows with the parent resolved.
	a.markDirty("childhot")
	a.markDirty("childarch")
	_, _, err := a.upkeepStep(ctx)
	shadowOK(t, err)
	rows, err := a.meta.CatalogGet(ctx, []string{"childhot", "childarch"})
	shadowOK(t, err)
	for _, id := range []string{"childhot", "childarch"} {
		if got := rows[id]; got.Location != wsmeta.ArchiveHot || got.Tier != 1 {
			t.Fatalf("%s upkeep row = location %v tier %d, want hot tier 1", id, got.Location, got.Tier)
		}
	}

	// The eviction candidate path re-derives the tier and admits the group.
	for _, id := range []string{"childhot", "childarch"} {
		g, ok, _, err := a.candidateGroup(ctx, rows[id], now, map[string]archiveFacts{}, archiveEvictFactBudget)
		shadowOK(t, err)
		if !ok {
			t.Fatalf("%s: candidateGroup refused the closed child of a closed parent", id)
		}
		found := false
		for _, m := range g.Members {
			found = found || m.ID == id
		}
		if !found {
			t.Fatalf("%s: candidate group %+v lacks the child", id, g.Members)
		}
	}
}

func TestArchiveEvictSkipsInvalidIDAndIsolatesGroupErrorsAndStarvation(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 565)
	log := &syncArchiveLog{}
	a.daemon.log = log
	ctx := context.Background()
	// Inject corrupt/empty IDs into the hot index; batch calls must filter them out.
	a.idx.mu.Lock()
	a.idx.putEntryLocked("", &indexEntry{session: Session{}})
	a.idx.putEntryLocked("../bad", &indexEntry{session: Session{Registration: Registration{ReplyID: "../bad"}}})
	a.idx.mu.Unlock()
	archiveCatalogHotForTest(t, a)

	injected := errors.New("injected group failure")
	failModes := map[string]error{}
	for i := 0; i < 32; i++ {
		id := fmt.Sprintf("fixture%05d", i)
		switch {
		case i < 16:
			failModes[id] = ErrArchiveBusy
		case i < 24:
			failModes[id] = ErrArchiveMissing
		case i < 28:
			failModes[id] = wsmeta.ErrIntentPending
		default:
			failModes[id] = injected
		}
	}
	baseRecheck := a.recheck
	a.recheck = func(ctx context.Context, g archiveGroup, f map[string]ArchiveRuntimeFacts) error {
		if err, ok := failModes[g.ID]; ok {
			return err
		}
		return baseRecheck(ctx, g, f)
	}
	moved, err := a.evictPass(ctx)
	shadowOK(t, err)
	if moved != 0 {
		t.Fatalf("pass 1 moved = %d, want 0", moved)
	}
	if !a.evictHitCap.Load() {
		t.Fatal("expected pass 1 to record attempt cap hit")
	}
	if got := log.String(); !strings.Contains(got, "skipped 2 invalid reply-id(s)") || !strings.Contains(got, "injected group failure") {
		t.Fatalf("unexpected log output: %q", got)
	}
	// Pass 2 within cooldown skips the 32 refused head groups and archives the next 32.
	moved, err = a.evictPass(ctx)
	shadowOK(t, err)
	if moved != 32 {
		t.Fatalf("pass 2 moved = %d, want 32", moved)
	}
	// Explicit notification clears cooldown so a healed head group retries immediately.
	delete(failModes, "fixture00000")
	a.notifyArchive("fixture00000")
	moved, err = a.evictPass(ctx)
	shadowOK(t, err)
	if moved == 0 {
		t.Fatal("pass 3 did not move notified head group")
	}
	rows, err := a.meta.CatalogGet(ctx, []string{"fixture00000"})
	shadowOK(t, err)
	if rows["fixture00000"].Location != wsmeta.ArchiveArchived {
		t.Fatalf("fixture00000 location = %s, want archive", rows["fixture00000"].Location)
	}
}

type readyGateRuntime struct {
	archiveRuntimeFake
	entered chan struct{}
	once    sync.Once
	ready   chan struct{}
}

func (r *readyGateRuntime) ArchiveFacts(ids []string) map[string]ArchiveRuntimeFacts {
	select {
	case <-r.ready:
		return map[string]ArchiveRuntimeFacts{}
	default:
		out := make(map[string]ArchiveRuntimeFacts, len(ids))
		for _, id := range ids {
			out[id] = ArchiveRuntimeFacts{Known: true, Busy: true}
		}
		return out
	}
}

func (r *readyGateRuntime) WaitArchiveReady(ctx context.Context) error {
	r.once.Do(func() { close(r.entered) })
	select {
	case <-r.ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestArchiveWorkerWaitsForRuntimeReadyBeforeMigration(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 501)
	rt := &readyGateRuntime{
		entered: make(chan struct{}),
		ready:   make(chan struct{}),
	}
	a.rt = rt
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan struct{})
	go func() { defer close(finished); a.runWorker(ctx) }()
	defer func() { cancel(); wstestutil.WaitSignal(t, "ready-gate worker stopped", finished) }()

	wstestutil.WaitSignal(t, "worker reached WaitArchiveReady", rt.entered)
	// Confirm migration has not run or marked Complete while runtime is unready.
	state, err := a.meta.ArchiveMigrationState(ctx)
	shadowOK(t, err)
	if state.Classified || state.Complete {
		t.Fatalf("migration ran before runtime ready: %+v", state)
	}
	close(rt.ready)
	wstestutil.Wait(t, "migration completed after runtime ready", func() (bool, string) {
		s, err := a.meta.ArchiveMigrationState(ctx)
		return err == nil && s.Complete && a.hotCount() == 500, fmt.Sprintf("%+v hot=%d err=%v", s, a.hotCount(), err)
	})
}
