package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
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
