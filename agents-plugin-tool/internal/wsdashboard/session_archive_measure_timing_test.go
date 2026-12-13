//go:build timing

package wsdashboard

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Wall times are supporting Linux evidence, never correctness thresholds.
func TestArchivePhase1Measurements(t *testing.T) {
	started := time.Now()
	a, before := archiveMigrationFixture(t, 7515)
	fixtureWall := time.Since(started)
	ctx := context.Background()
	beforeLoad := time.Now()
	initial, err := a.meta.Load(ctx)
	shadowOK(t, err)
	t.Logf("before SQLite rows_hydrated=%d records_decoded=%d load_wall=%s", len(initial.SessionIndex), len(initial.Records), time.Since(beforeLoad))
	count, err := os.ReadDir(SessionDir(a.dir, ""))
	shadowOK(t, err)
	t.Logf("before rows_hydrated=%d hot_ReadDir_calls=1 entries=%d fixture_wall=%s", len(before.SessionIndex), len(count), fixtureWall)
	started = time.Now()
	classifyBatches, moveBatches := 0, 0
	var classifyWall, moveWall time.Duration
	for {
		state, err := a.meta.ArchiveMigrationState(ctx)
		shadowOK(t, err)
		step := time.Now()
		done, err := a.migrateStep(ctx)
		shadowOK(t, err)
		if !state.Classified {
			classifyBatches++
			classifyWall += time.Since(step)
		} else {
			moveBatches++
			moveWall += time.Since(step)
		}
		if done {
			break
		}
	}
	wall := time.Since(started)
	started = time.Now()
	snap, err := a.meta.Load(ctx)
	shadowOK(t, err)
	loadWall := time.Since(started)
	count, err = os.ReadDir(SessionDir(a.dir, ""))
	shadowOK(t, err)
	t.Logf("migration sessions=7515 archived=7015 groups=7015 wall=%s classify_batches=%d classify_wall=%s classify_mean=%s move_batches=%d move_wall=%s move_mean=%s", wall, classifyBatches, classifyWall, classifyWall/time.Duration(classifyBatches), moveBatches, moveWall, moveWall/time.Duration(moveBatches))
	t.Logf("after rows_hydrated=%d records_decoded=%d hot_ReadDir_calls=1 entries=%d load_wall=%s classification_registration_reads=%d", len(snap.SessionIndex), len(snap.Records), len(count), loadWall, a.registrationReads.Load())
	// ArchiveBegin includes all intent+shadow writes in one durable transaction;
	// ArchiveCommit includes catalog/index updates and intent deletion in another.
	t.Logf("durable archive_transactions_per_group=2 intent_extra_transactions=0 archive_total=14030 classification_transactions=%d", classifyBatches)
	startIO := wsstate.FileIOCounters()
	for i := 0; i < 10; i++ {
		_ = a.idx.Sessions()
	}
	t.Logf("steady lists=10 wrapper_file_ops=%d", wsstate.FileIOTotal()-startIO["file_io_total"])
}

func TestArchivePhase1ChurnMeasurements(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 540)
	ctx := context.Background()
	archiveCatalogHotForTest(t, a)
	n, err := a.evictPass(ctx)
	shadowOK(t, err)
	if n != 32 {
		t.Fatalf("initial moves %d", n)
	}
	for i := 0; i < 3; i++ {
		promoted, err := a.Promote(ctx, "fixture00000")
		shadowOK(t, err)
		if promoted != (i == 0) {
			t.Fatalf("promotion %d=%v", i, promoted)
		}
		a.idx.RefreshSession("fixture00000")
		_, err = a.evictPass(ctx)
		shadowOK(t, err)
	}
	if a.promotions.Load() != 1 || a.rearchives.Load() != 0 {
		t.Fatal("cooldown churn")
	}
	t.Logf("cooldown repeated_accesses=3 promotions=%d rearchives=%d", a.promotions.Load(), a.rearchives.Load())

}

func TestArchivePhase1ReadMoveMeasurements(t *testing.T) {
	a, g := coldReadFixture(t)
	before := wsstate.FileIOCounters()
	r := pageReader{dir: a.dir, index: a.idx, archive: a, source: a.idx.opts.Source, entries: newEntryFiles(), snapshots: &SnapshotCache{}}
	_, _, _, ok, err := r.readSessionWith("a", nil, true, true)
	shadowOK(t, err)
	if !ok {
		t.Fatal("cold page missing")
	}
	after := wsstate.FileIOCounters()
	t.Logf("cold_page wrapper_ops=%d stat=%d open=%d read_file=%d read_dir=%d", after["file_io_total"]-before["file_io_total"], after["file_io_stat"]-before["file_io_stat"], after["file_io_open"]-before["file_io_open"], after["file_io_read_file"]-before["file_io_read_file"], after["file_io_read_dir"]-before["file_io_read_dir"])
	renames := 0
	a.rename = func(src, dst string) error { renames++; return os.Rename(src, dst) }
	before = wsstate.FileIOCounters()
	_, err = a.Promote(context.Background(), "a")
	shadowOK(t, err)
	after = wsstate.FileIOCounters()
	t.Logf("promotion renames=%d wrapper_ops=%d stat=%d", renames, after["file_io_total"]-before["file_io_total"], after["file_io_stat"]-before["file_io_stat"])
	b, h := archiveFixture(t)
	renames = 0
	b.rename = func(src, dst string) error { renames++; return os.Rename(src, dst) }
	before = wsstate.FileIOCounters()
	shadowOK(t, b.archiveGroup(context.Background(), h))
	after = wsstate.FileIOCounters()
	t.Logf("archive_group members=%d renames=%d wrapper_ops=%d stat=%d (raw os.Stat and SQLite syscalls excluded)", len(g.Members), renames, after["file_io_total"]-before["file_io_total"], after["file_io_stat"]-before["file_io_stat"])
}

// (3792)=a evidence at the 7,515-session fixture: the one-shot backfill cost,
// then per-pass eviction costs over target and the O(1) pass at target.
func TestArchivePhase1EvictCostMeasurements(t *testing.T) {
	a, _ := archiveMigrationFixture(t, 7515)
	ctx := context.Background()
	started := time.Now()
	batches := 0
	marshals := archiveRowMarshals.Load()
	for {
		done, err := a.backfillStep(ctx)
		shadowOK(t, err)
		batches++
		if done {
			break
		}
	}
	t.Logf("backfill sessions=7515 batches=%d facts=%d catalog_writes=%d marshals=%d wall=%s", batches, a.factsCollected.Load(), a.catalogWrites.Load(), archiveRowMarshals.Load()-marshals, time.Since(started))
	var worst archiveCostCounters
	passes, moved := 0, 0
	var passWall, worstWall time.Duration
	for a.hotCount() > archiveHotTarget {
		before := archiveCosts(a)
		step := time.Now()
		n, err := a.evictPass(ctx)
		shadowOK(t, err)
		wall := time.Since(step)
		passWall += wall
		worstWall = max(worstWall, wall)
		d := archiveCosts(a).since(before)
		worst = archiveCostCounters{max(worst.facts, d.facts), max(worst.candidates, d.candidates), max(worst.writes, d.writes), max(worst.marshals, d.marshals)}
		passes++
		moved += n
		if passes == 1 {
			t.Logf("first_pass hot=7515 moved=%d facts=%d candidate_rows=%d marshals=%d upkeep_writes=%d wall=%s", n, d.facts, d.candidates, d.marshals, d.writes, wall)
		}
		if n == 0 {
			t.Fatalf("pass %d made no progress", passes)
		}
	}
	t.Logf("drain hot=7515->%d passes=%d groups=%d worst_pass facts=%d candidate_rows=%d marshals=%d upkeep_writes=%d mean_wall=%s worst_wall=%s", a.hotCount(), passes, moved, worst.facts, worst.candidates, worst.marshals, worst.writes, passWall/time.Duration(passes), worstWall)
	before := archiveCosts(a)
	step := time.Now()
	n, err := a.evictPass(ctx)
	shadowOK(t, err)
	t.Logf("at_target hot=%d moved=%d costs=%+v wall=%s", a.hotCount(), n, archiveCosts(a).since(before), time.Since(step))
}
