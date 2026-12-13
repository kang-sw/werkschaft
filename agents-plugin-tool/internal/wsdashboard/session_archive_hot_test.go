package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type archiveCostCounters struct {
	facts, candidates, writes, marshals int64
}

func archiveCosts(a *sessionArchive) archiveCostCounters {
	return archiveCostCounters{a.factsCollected.Load(), a.candidateRows.Load(), a.catalogWrites.Load(), archiveRowMarshals.Load()}
}

func (c archiveCostCounters) since(before archiveCostCounters) archiveCostCounters {
	return archiveCostCounters{c.facts - before.facts, c.candidates - before.candidates, c.writes - before.writes, c.marshals - before.marshals}
}

// (3792)=a: at or under target the pass is an O(1) count comparison.
func TestArchiveEvictUnderTargetDoesNoWork(t *testing.T) {
	a, _ := archiveMigrationFixture(t, archiveHotTarget)
	archiveCatalogHotForTest(t, a)
	before := archiveCosts(a)
	reads := a.registrationReads.Load()
	moved, err := a.evictPass(context.Background())
	shadowOK(t, err)
	if d := archiveCosts(a).since(before); moved != 0 || d != (archiveCostCounters{}) || a.registrationReads.Load() != reads {
		t.Fatalf("moved=%d costs=%+v", moved, d)
	}
}

// Over target, one pass collects facts, scans candidates and serializes rows
// only for its bounded selection, never for the whole hot set.
func TestArchiveEvictOverTargetBoundedCosts(t *testing.T) {
	const n = 2000
	a, _ := archiveMigrationFixture(t, n)
	archiveCatalogHotForTest(t, a)
	before := archiveCosts(a)
	moved, err := a.evictPass(context.Background())
	shadowOK(t, err)
	d := archiveCosts(a).since(before)
	if moved != archiveEvictAttempts {
		t.Fatalf("moved=%d", moved)
	}
	if d.facts > 4*archiveEvictAttempts || d.candidates > archiveEvictScanBudget || d.marshals != int64(moved) || d.writes != 0 {
		t.Fatalf("pass costs %+v exceed the per-pass bound", d)
	}
	t.Logf("hot=%d moved=%d facts=%d candidate_rows=%d marshals=%d upkeep_writes=%d", n, moved, d.facts, d.candidates, d.marshals, d.writes)
}

// A streaming Tier-5 session never rewrites its hot catalog row.
func TestArchiveUpkeepStreamingTier5WritesNothing(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 1)
	rt := &childTierRuntime{facts: map[string]ArchiveRuntimeFacts{}, busy: map[string]bool{}}
	a.rt = rt
	project := t.TempDir()
	now := a.now()
	ctx := context.Background()
	write := func(beat time.Time) {
		shadowOK(t, WriteRegistration(a.dir, Registration{ReplyID: "live", Project: project, Hosted: true, Agent: true, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339), HeartbeatAt: beat.Format(time.RFC3339)}))
		a.idx.RefreshSession("live")
		a.idx.Settle()
	}
	rt.facts["live"] = ArchiveRuntimeFacts{Known: true, Lead: true, TurnOpen: true}
	write(now)
	a.notifyArchive("live")
	_, _, err := a.upkeepStep(ctx)
	shadowOK(t, err)
	rows, err := a.meta.CatalogGet(ctx, []string{"live"})
	shadowOK(t, err)
	if rows["live"].Tier != 5 {
		t.Fatalf("initial row %+v", rows["live"])
	}
	before := archiveCosts(a)
	for i := 1; i <= 20; i++ {
		beat := now.Add(time.Duration(i) * time.Second)
		a.now = func() time.Time { return beat }
		f := rt.facts["live"]
		f.LastActiveAt = beat
		rt.facts["live"] = f
		write(beat)
		a.notifyArchive("live")
		_, _, err = a.upkeepStep(ctx)
		shadowOK(t, err)
	}
	if d := archiveCosts(a).since(before); d.writes != 0 {
		t.Fatalf("streaming tier-5 catalog writes=%d", d.writes)
	}
}

// Time alone (promotion cooldown expiry, 24h dormancy) makes rows selectable
// through the due index, without rescanning the hot set.
func TestArchiveTimeDrivenEligibilityViaDue(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 2)
	rt := &childTierRuntime{facts: map[string]ArchiveRuntimeFacts{}, busy: map[string]bool{}}
	a.rt = rt
	ctx := context.Background()
	now := a.now()
	project := t.TempDir()
	// fixture00000 is an ended CLI under promotion cooldown.
	shadowOK(t, a.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{ReplyID: "fixture00000", Location: wsmeta.ArchiveHot, BucketDate: "20261210", PromotedAt: now.Add(-23 * time.Hour).UnixMilli()}}, nil))
	// dormant is a parked lead last active 2h ago: tier 5 until 24h dormancy.
	shadowOK(t, WriteRegistration(a.dir, Registration{ReplyID: "dormant", Project: project, Hosted: true, Agent: true, HostStopped: true, RegisteredAt: now.Add(-2 * time.Hour).Format(time.RFC3339)}))
	a.idx.RefreshSession("dormant")
	a.idx.Settle()
	rt.facts["dormant"] = ArchiveRuntimeFacts{Known: true, Lead: true, Parked: true}
	a.notifyArchive("fixture00000")
	a.notifyArchive("dormant")
	_, _, err := a.upkeepStep(ctx)
	shadowOK(t, err)
	tiers := func() map[string]int {
		rows, err := a.meta.CatalogGet(ctx, []string{"fixture00000", "dormant"})
		shadowOK(t, err)
		return map[string]int{"fixture00000": rows["fixture00000"].Tier, "dormant": rows["dormant"].Tier}
	}
	if got := tiers(); got["fixture00000"] != 5 || got["dormant"] != 5 {
		t.Fatalf("initial tiers %v", got)
	}
	step := func(at time.Time) []string {
		a.now = func() time.Time { return at }
		shadowOK(t, a.dueStep(ctx))
		var dirty []string
		a.dirty.Range(func(k, _ any) bool { dirty = append(dirty, k.(string)); return true })
		before := archiveCosts(a)
		_, _, err := a.upkeepStep(ctx)
		shadowOK(t, err)
		if d := archiveCosts(a).since(before); d.facts > int64(len(dirty)) {
			t.Fatalf("due upkeep collected %d facts for %d due rows", d.facts, len(dirty))
		}
		return dirty
	}
	if due := step(now.Add(time.Hour)); len(due) != 0 {
		t.Fatalf("nothing is due yet, dirtied %v", due)
	}
	if due := step(now.Add(90 * time.Minute)); len(due) != 1 || due[0] != "fixture00000" {
		t.Fatalf("cooldown expiry due %v", due)
	}
	if got := tiers(); got["fixture00000"] != 2 {
		t.Fatalf("cooldown expiry tiers %v", got)
	}
	if due := step(now.Add(23 * time.Hour)); len(due) != 1 || due[0] != "dormant" {
		t.Fatalf("dormancy due %v", due)
	}
	if got := tiers(); got["dormant"] != 4 {
		t.Fatalf("dormancy tiers %v", got)
	}
	page, err := a.meta.CatalogEvictCandidates(ctx, nil, 10)
	shadowOK(t, err)
	if len(page) != 2 {
		t.Fatalf("selectable candidates %d", len(page))
	}
}

// More than one LIMIT page of refused rows at the head does not starve the
// eligible rows behind them, and the cursor wraps back to healed head rows.
func TestArchiveEvictKeysetCursorAvoidsHeadStarvationAndWraps(t *testing.T) {
	const n = 900
	a, _ := archiveMigrationFixture(t, n)
	rt := &childTierRuntime{facts: map[string]ArchiveRuntimeFacts{}, busy: map[string]bool{}}
	a.rt = rt
	ctx := context.Background()
	archiveCatalogHotForTest(t, a)
	// Stale hints: the first 300 rows (> archiveEvictPage) became busy after cataloging.
	id := func(i int) string { return fmt.Sprintf("fixture%05d", i) }
	for i := 0; i < 300; i++ {
		rt.facts[id(i)] = ArchiveRuntimeFacts{Busy: true}
	}
	moved := 0
	for pass := 0; pass < 4 && moved == 0; pass++ {
		m, err := a.evictPass(ctx)
		shadowOK(t, err)
		moved += m
	}
	if moved == 0 {
		t.Fatal("eligible rows behind a refused head starved")
	}
	// Heal the head; make every row behind the cursor busy. The cursor reaches
	// the end, wraps and archives healed head rows.
	for i := 0; i < n; i++ {
		if i < 300 {
			delete(rt.facts, id(i))
		} else {
			rt.facts[id(i)] = ArchiveRuntimeFacts{Busy: true}
		}
	}
	for pass := 0; pass < 8; pass++ {
		_, err := a.evictPass(ctx)
		shadowOK(t, err)
		if archiveLocation(t, a, id(0))[id(0)] == wsmeta.ArchiveArchived {
			return
		}
	}
	t.Fatal("cursor never wrapped back to the healed head")
}

// controlledTimers hands out one channel per timer request so a test fires
// exactly the timer it means (upkeep interval vs due ticker).
type controlledTimers struct {
	mu    sync.Mutex
	chans map[time.Duration][]chan time.Time
}

func (c *controlledTimers) after(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	c.mu.Lock()
	if c.chans == nil {
		c.chans = map[time.Duration][]chan time.Time{}
	}
	c.chans[d] = append(c.chans[d], ch)
	c.mu.Unlock()
	return ch
}

func (c *controlledTimers) pending(d time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.chans[d])
}

func (c *controlledTimers) fire(d time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := c.chans[d]
	if len(list) == 0 {
		return false
	}
	ch := list[len(list)-1]
	c.chans[d] = list[:len(list)-1]
	ch <- time.Now()
	return true
}

// Under target, an ended standalone CLI session is cataloged by the dirty
// upkeep alone, with its expiry class.
func TestArchiveWorkerCatalogsUnderTargetEndedCLI(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 10)
	timers := &controlledTimers{}
	a.upkeepAfter = timers.after
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() { defer close(finished); a.runWorker(ctx) }()
	defer func() { cancel(); wstestutil.WaitSignal(t, "worker stopped", finished) }()
	wstestutil.Wait(t, "backfill complete", func() (bool, string) {
		st, err := a.meta.HotBackfillState(context.Background())
		return err == nil && st.Complete && a.backfilled.Load(), fmt.Sprintf("%+v %v", st, err)
	})
	now := a.now()
	shadowOK(t, WriteRegistration(a.dir, Registration{ReplyID: "newcli", Project: t.TempDir(), RegisteredAt: now.Add(-2 * time.Hour).Format(time.RFC3339), EndedAt: now.Add(-time.Hour).Format(time.RFC3339)}))
	a.idx.RefreshSession("newcli")
	a.idx.Settle()
	a.notifyArchive("newcli")
	wstestutil.Wait(t, "cataloged", func() (bool, string) {
		timers.fire(archiveUpkeepInterval)
		rows, err := a.meta.CatalogGet(context.Background(), []string{"newcli"})
		row := rows["newcli"]
		return err == nil && row.Location == wsmeta.ArchiveHot && row.Tier == 2 && row.ExpiryClass == "ended_cli" && row.ExpiryBasisAt != 0, fmt.Sprintf("%+v %v", row, err)
	})
	if a.hotCount() > archiveHotTarget {
		t.Fatal("fixture exceeded target")
	}
}

// The one-shot backfill resumes from its persisted cursor after a restart,
// never touches sessions-archive/, and never reruns once complete.
func TestArchiveHotBackfillRestartableOneShot(t *testing.T) {
	const n = 3*archiveBackfillBatch + 10
	a, _ := archiveMigrationFixture(t, n)
	ctx := context.Background()
	done, err := a.backfillStep(ctx)
	shadowOK(t, err)
	st, err := a.meta.HotBackfillState(ctx)
	shadowOK(t, err)
	if done || st.Complete || st.Cursor != fmt.Sprintf("fixture%05d", archiveBackfillBatch-1) {
		t.Fatalf("first batch state %+v done=%v", st, done)
	}
	// Restart: in-memory snapshot and completion flag are lost.
	a.releaseBackfill()
	a.backfilled.Store(false)
	before := archiveCosts(a)
	done, err = a.backfillStep(ctx)
	shadowOK(t, err)
	if d := archiveCosts(a).since(before); done || d.facts != archiveBackfillBatch || d.writes != archiveBackfillBatch {
		t.Fatalf("resumed batch costs %+v", d)
	}
	archiveCatalogHotForTest(t, a)
	st, err = a.meta.HotBackfillState(ctx)
	shadowOK(t, err)
	if !st.Complete || st.Version != archiveBackfillVersion {
		t.Fatalf("final state %+v", st)
	}
	rows, err := a.meta.CatalogGet(ctx, []string{"fixture00000", fmt.Sprintf("fixture%05d", n-1)})
	shadowOK(t, err)
	if len(rows) != 2 || rows["fixture00000"].Tier != 2 {
		t.Fatalf("backfilled rows %+v", rows)
	}
	if archiveExists(filepath.Join(a.dir, sessionsArchiveDirName)) {
		t.Fatal("backfill touched sessions-archive/")
	}
	// Complete never reruns, even after another restart.
	a.backfilled.Store(false)
	before = archiveCosts(a)
	done, err = a.backfillStep(ctx)
	shadowOK(t, err)
	if d := archiveCosts(a).since(before); !done || d != (archiveCostCounters{}) {
		t.Fatalf("completed backfill reran: %+v", d)
	}
}

// refuseAllFixtures puts every fixture row into a persistent refusal cooldown,
// so no candidate can progress.
func refuseAllFixtures(a *sessionArchive, n int) {
	until := a.now().Add(time.Hour)
	for i := 0; i < n; i++ {
		a.detachRefused.Store(fmt.Sprintf("fixture%05d", i), until)
	}
}

// Rule 9: more persistently non-progress Tier 1-4 rows than one pass's scan
// budget still back off once the keyset cursor completes a full cycle without
// a move; exhausting a per-pass budget alone is not progress.
func TestArchiveEvictZeroProgressCycleBacksOff(t *testing.T) {
	n := archiveHotTarget + archiveEvictScanBudget + 44
	a, _ := archiveMigrationFixture(t, n)
	archiveCatalogHotForTest(t, a)
	refuseAllFixtures(a, n)
	ctx := context.Background()
	maxPasses := (n + archiveEvictScanBudget - 1) / archiveEvictScanBudget
	for passes := 1; ; passes++ {
		moved, err := a.evictPass(ctx)
		shadowOK(t, err)
		if moved != 0 {
			t.Fatalf("pass %d moved %d", passes, moved)
		}
		if !a.evictMore(moved) {
			break
		}
		if !a.evictHitCap.Load() || passes >= maxPasses {
			t.Fatalf("pass %d: no backoff (hit_cap=%v, max %d passes)", passes, a.evictHitCap.Load(), maxPasses)
		}
	}
	// A fresh cycle with a move is progress again.
	a.detachRefused.Delete("fixture00000")
	moved, err := a.evictPass(ctx)
	shadowOK(t, err)
	if moved != 1 || !a.evictMore(moved) {
		t.Fatalf("healed pass moved=%d more=%v", moved, a.evictMore(moved))
	}
}

// The worker turns a zero-progress cycle into the 1h backoff instead of
// re-arming 30s forever, within one cycle's worth of 30s passes.
func TestArchiveWorkerZeroProgressCycleReachesHourBackoff(t *testing.T) {
	n := archiveHotTarget + archiveEvictScanBudget + 44
	a, _ := archiveMigrationFixture(t, n)
	refuseAllFixtures(a, n)
	timers := &controlledTimers{}
	a.after, a.upkeepAfter = timers.after, timers.after
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() { defer close(finished); a.runWorker(ctx) }()
	defer func() { cancel(); wstestutil.WaitSignal(t, "worker stopped", finished) }()
	fired := 0
	wstestutil.Wait(t, "1h zero-progress backoff", func() (bool, string) {
		if timers.pending(time.Hour) > 0 && a.evictBackedOff.Load() {
			return true, ""
		}
		if timers.fire(30 * time.Second) {
			fired++
		}
		return false, fmt.Sprintf("fired=%d hot=%d", fired, a.hotCount())
	})
	if maxPasses := (n + archiveEvictScanBudget - 1) / archiveEvictScanBudget; fired > maxPasses {
		t.Fatalf("30s passes before backoff=%d, want <= %d", fired, maxPasses)
	}
}

// A catalog-hot Tier 1-4 row whose session left the hot index is dirtied by
// the pass that meets it and demoted by upkeep, leaving the candidate index.
func TestArchivePhantomHotRowLeavesCandidateIndex(t *testing.T) {
	n := archiveHotTarget + 1
	a, _ := archiveMigrationFixture(t, n)
	ctx := context.Background()
	archiveCatalogHotForTest(t, a)
	refuseAllFixtures(a, n)
	phantom := wsmeta.CatalogRow{ReplyID: "phantom", Location: wsmeta.ArchiveHot, Tier: 1, ArchiveActivity: 1, BucketDate: "20261210", DateSource: "activity"}
	shadowOK(t, a.meta.CatalogPutHot(ctx, []wsmeta.CatalogRow{phantom}, nil, nil, nil))
	_, err := a.evictPass(ctx)
	shadowOK(t, err)
	if _, ok := a.dirty.Load("phantom"); !ok {
		t.Fatal("phantom candidate not dirtied")
	}
	_, _, err = a.upkeepStep(ctx)
	shadowOK(t, err)
	page, err := a.meta.CatalogEvictCandidates(ctx, nil, 4)
	shadowOK(t, err)
	for _, r := range page {
		if r.ReplyID == "phantom" {
			t.Fatal("phantom row still selectable")
		}
	}
	rows, err := a.meta.CatalogGet(ctx, []string{"phantom"})
	shadowOK(t, err)
	if r := rows["phantom"]; r.Location != wsmeta.ArchiveHot || r.Tier != 0 {
		t.Fatalf("phantom row %+v", r)
	}
}

// A failed upkeep write keeps its batch dirty and its relational signatures
// uncommitted, so the retry re-derives the row and re-spreads to the parent.
func TestArchiveUpkeepFailureKeepsDirtyAndRelationalSpread(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 0)
	a.rt = &childTierRuntime{facts: map[string]ArchiveRuntimeFacts{
		"lead": {Known: true, Lead: true},
		"kid":  {Known: true, Closed: true, Parent: "lead"},
	}, busy: map[string]bool{}}
	project := t.TempDir()
	now := a.now()
	for _, id := range []string{"lead", "kid"} {
		reg := Registration{ReplyID: id, Project: project, Hosted: true, Agent: true, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}
		if id == "kid" {
			reg.EndedAt = now.Add(-time.Hour).Format(time.RFC3339)
		}
		shadowOK(t, WriteRegistration(a.dir, reg))
		a.idx.RefreshSession(id)
	}
	a.idx.Settle()
	ctx := context.Background()
	injected := errors.New("injected upkeep write failure")
	a.putHot = func(context.Context, []wsmeta.CatalogRow, []wsmeta.HotDue, []string, *wsmeta.HotBackfill) error {
		return injected
	}
	a.markDirty("kid")
	if _, _, err := a.upkeepStep(ctx); !errors.Is(err, injected) {
		t.Fatalf("upkeep err=%v", err)
	}
	if _, ok := a.dirty.Load("kid"); !ok {
		t.Fatal("failed batch dropped from the dirty queue")
	}
	a.hotMu.Lock()
	_, committed := a.relSig["kid"]
	a.hotMu.Unlock()
	if committed {
		t.Fatal("relational signature committed before the catalog write")
	}
	// The retry alone must re-spread to the parent.
	a.dirty.Delete("lead")
	a.putHot = nil
	_, _, err := a.upkeepStep(ctx)
	shadowOK(t, err)
	if _, ok := a.dirty.Load("lead"); !ok {
		t.Fatal("retry lost the relational spread to the parent")
	}
	rows, err := a.meta.CatalogGet(ctx, []string{"kid"})
	shadowOK(t, err)
	if rows["kid"].Location != wsmeta.ArchiveHot {
		t.Fatalf("kid row %+v", rows["kid"])
	}
	a.hotMu.Lock()
	_, committed = a.relSig["kid"]
	a.hotMu.Unlock()
	if !committed {
		t.Fatal("relational signature not committed after the write")
	}
}
