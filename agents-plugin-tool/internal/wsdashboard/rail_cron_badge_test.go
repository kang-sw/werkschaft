package wsdashboard

import (
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscron"
)

type fakeCronNoSummary struct{}

func (fakeCronNoSummary) List(string) ([]wscron.DashboardInfo, error) { return nil, nil }
func (fakeCronNoSummary) Delete(string, string) error                 { return wscron.ErrUnknownSchedule }

type fakeCronWithSummary struct {
	mu        sync.Mutex
	summaries map[string]wscron.OwnerSummary
	calls     atomic.Int32
}

func (f *fakeCronWithSummary) List(string) ([]wscron.DashboardInfo, error) { return nil, nil }
func (f *fakeCronWithSummary) Delete(string, string) error                 { return wscron.ErrUnknownSchedule }

func (f *fakeCronWithSummary) Summaries() map[string]wscron.OwnerSummary {
	f.calls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]wscron.OwnerSummary, len(f.summaries))
	for k, v := range f.summaries {
		out[k] = v
	}
	return out
}

func (f *fakeCronWithSummary) set(m map[string]wscron.OwnerSummary) {
	f.mu.Lock()
	f.summaries = m
	f.mu.Unlock()
}

func TestRailCronProjectionAndHover(t *testing.T) {
	now := time.Now()
	project := t.TempDir()
	stats := &streamStats{}
	d := &Daemon{
		dir:       t.TempDir(),
		log:       io.Discard,
		stats:     stats,
		broker:    newBroker(stats),
		railMsgs:  newRailMessages(),
		snapshots: &SnapshotCache{},
	}
	d.index = NewIndex(IndexOptions{Now: func() time.Time { return now }})
	d.index.sessions["lead"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "lead", Project: project, Hosted: true, HeartbeatAt: stampFor(now)}, Rev: 1}}
	d.index.sessions["peer"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "peer", Project: project, Hosted: true, HeartbeatAt: stampFor(now)}, Rev: 1}}
	d.index.publishRowsForTest()
	pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, now: func() time.Time { return now }}

	// Unbound service yields 0 with no panic.
	if got := d.cronSummaries(); got != nil {
		t.Fatalf("unbound cronSummaries() = %+v, want nil", got)
	}
	emptyView := d.railBaseView(pages)
	for _, id := range []string{"lead", "peer"} {
		row, ok := findRailRowInView(emptyView, id)
		if !ok {
			t.Fatalf("%s missing from railBaseView", id)
		}
		if row.OwnCronJobs != 0 || row.OwnCronRecurring != 0 || row.OwnCronOnce != 0 ||
			row.Hover.OwnCronJobs != 0 || row.Hover.OwnCronRecurring != 0 || row.Hover.OwnCronOnce != 0 {
			t.Fatalf("unbound %s has non-zero cron fields: row=%+v hover=%+v", id, row, row.Hover)
		}
	}

	// A CronService without CronSummaryService yields 0 with no panic.
	d.SetCron(fakeCronNoSummary{})
	if got := d.cronSummaries(); got != nil {
		t.Fatalf("plain CronService cronSummaries() = %+v, want nil", got)
	}
	plainView := d.railBaseView(pages)
	if row, ok := findRailRowInView(plainView, "lead"); !ok || row.OwnCronJobs != 0 || row.Hover.OwnCronJobs != 0 {
		t.Fatalf("plain CronService lead = %+v (ok=%v)", row, ok)
	}

	// Track session input reads: cron count updates must never re-read d.railInputs.sessions.
	var inputReads atomic.Int32
	d.railInputs.mu.Lock()
	d.railInputs.onRead = func(string) { inputReads.Add(1) }
	d.railInputs.mu.Unlock()

	// CronSummaryService populates only the owning row and its hover fields,
	// snapshotted once per render, without marking the session busy or active.
	svc := &fakeCronWithSummary{summaries: map[string]wscron.OwnerSummary{
		"lead":    {Recurring: 2, Once: 1},
		"unknown": {Recurring: 5, Once: 5},
	}}
	d.SetCron(svc)
	view := d.railBaseView(pages)
	if calls := svc.calls.Load(); calls != 1 {
		t.Fatalf("Summaries() called %d times in one railBaseView render, want 1", calls)
	}
	if n := inputReads.Load(); n != 0 {
		t.Fatalf("cron projection re-read %d cached session inputs, want 0", n)
	}
	leadRow, ok := findRailRowInView(view, "lead")
	if !ok {
		t.Fatal("lead row missing")
	}
	if leadRow.OwnCronJobs != 3 || leadRow.OwnCronRecurring != 2 || leadRow.OwnCronOnce != 1 {
		t.Fatalf("lead cron counts = total:%d rec:%d once:%d, want 3/2/1", leadRow.OwnCronJobs, leadRow.OwnCronRecurring, leadRow.OwnCronOnce)
	}
	if leadRow.Hover.OwnCronJobs != 3 || leadRow.Hover.OwnCronRecurring != 2 || leadRow.Hover.OwnCronOnce != 1 {
		t.Fatalf("lead hover cron counts = total:%d rec:%d once:%d, want 3/2/1", leadRow.Hover.OwnCronJobs, leadRow.Hover.OwnCronRecurring, leadRow.Hover.OwnCronOnce)
	}
	// Crons must not mark a session busy/active or populate hover activity.
	if leadRow.Busy || leadRow.Active || leadRow.Hover.Act != nil {
		t.Fatalf("crons altered activity state: Busy=%v Active=%v Hover.Act=%+v", leadRow.Busy, leadRow.Active, leadRow.Hover.Act)
	}
	peerRow, ok := findRailRowInView(view, "peer")
	if !ok {
		t.Fatal("peer row missing")
	}
	if peerRow.OwnCronJobs != 0 || peerRow.OwnCronRecurring != 0 || peerRow.OwnCronOnce != 0 ||
		peerRow.Hover.OwnCronJobs != 0 || peerRow.Hover.OwnCronRecurring != 0 || peerRow.Hover.OwnCronOnce != 0 {
		t.Fatalf("peer unexpectedly inherited cron counts: row=%+v hover=%+v", peerRow, peerRow.Hover)
	}

	// Cached railInputs.sessions must never retain cron counts across renders.
	d.railInputs.mu.Lock()
	cachedLead := d.railInputs.sessions["lead"].input
	d.railInputs.mu.Unlock()
	if cachedLead.OwnCronRecurring != 0 || cachedLead.OwnCronOnce != 0 {
		t.Fatalf("cron counts leaked into cached railInputs.sessions: %+v", cachedLead)
	}

	// Clearing summaries reflects immediately on the next render with zero input re-reads.
	svc.set(map[string]wscron.OwnerSummary{"peer": {Once: 1}})
	nextView := d.railBaseView(pages)
	if n := inputReads.Load(); n != 0 {
		t.Fatalf("second cron render re-read %d cached session inputs, want 0", n)
	}
	leadAfter, _ := findRailRowInView(nextView, "lead")
	peerAfter, _ := findRailRowInView(nextView, "peer")
	if leadAfter.OwnCronJobs != 0 || leadAfter.Hover.OwnCronJobs != 0 {
		t.Fatalf("lead cron counts did not clear: row=%+v hover=%+v", leadAfter, leadAfter.Hover)
	}
	if peerAfter.OwnCronJobs != 1 || peerAfter.OwnCronRecurring != 0 || peerAfter.OwnCronOnce != 1 ||
		peerAfter.Hover.OwnCronJobs != 1 || peerAfter.Hover.OwnCronRecurring != 0 || peerAfter.Hover.OwnCronOnce != 1 {
		t.Fatalf("peer cron counts = %+v hover=%+v, want 1/0/1", peerAfter, peerAfter.Hover)
	}
}

func TestCronChangedAndSetCronWakeRailAndRerenderCache(t *testing.T) {
	// Nil-broker guard: neither SetCron nor CronChanged panics without a broker.
	nilBroker := &Daemon{}
	nilBroker.SetCron(&fakeCronWithSummary{})
	nilBroker.CronChanged("lead")

	now := time.Now()
	project := t.TempDir()
	stats := &streamStats{}
	b := newBroker(stats)
	cache := newPageCache(b, stats)
	cache.now = func() time.Time { return now }
	cache.wait = func(time.Duration) {}
	d := &Daemon{
		dir:       t.TempDir(),
		log:       io.Discard,
		stats:     stats,
		broker:    b,
		cache:     cache,
		railMsgs:  newRailMessages(),
		snapshots: &SnapshotCache{},
	}
	d.index = NewIndex(IndexOptions{Now: func() time.Time { return now }})
	d.index.sessions["lead"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "lead", Project: project, Hosted: true, HeartbeatAt: stampFor(now)}, Rev: 1}}
	d.index.publishRowsForTest()
	pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, now: func() time.Time { return now }}

	railWakeSeq := func() uint64 {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.changed[railListRepoKey]
	}

	// Render initial rail through pageCache before any cron service is bound.
	src := d.railSource(pages, "en", "")
	page := cache.acquire(src.key)
	defer cache.release(src.key, page)
	first, _ := cache.get(page, src, false)
	if !first.ok {
		t.Fatal("initial rail render failed")
	}
	if row, ok := findRailRowInView(first.reads.(RailView), "lead"); !ok || row.OwnCronJobs != 0 {
		t.Fatalf("initial cached rail lead = %+v (ok=%v)", row, ok)
	}
	rendersAfterFirst := stats.RailRenders.Load()

	// Track session input reads after initial warm render.
	var inputReads atomic.Int32
	d.railInputs.mu.Lock()
	d.railInputs.onRead = func(string) { inputReads.Add(1) }
	d.railInputs.mu.Unlock()

	// SetCron with pre-existing (boot-loaded) schedules wakes railListRepoKey
	// and invalidates pageCache so the next rail render reflects them.
	svc := &fakeCronWithSummary{summaries: map[string]wscron.OwnerSummary{
		"lead": {Recurring: 1, Once: 0},
	}}
	beforeBind := railWakeSeq()
	d.SetCron(svc)
	afterBind := railWakeSeq()
	if afterBind <= beforeBind {
		t.Fatalf("SetCron did not wake %s: before=%d after=%d", railListRepoKey, beforeBind, afterBind)
	}
	second, _ := cache.get(page, src, false)
	if stats.RailRenders.Load() <= rendersAfterFirst {
		t.Fatalf("SetCron did not trigger rail re-render in pageCache (renders=%d)", stats.RailRenders.Load())
	}
	if row, ok := findRailRowInView(second.reads.(RailView), "lead"); !ok || row.OwnCronJobs != 1 || row.OwnCronRecurring != 1 || row.OwnCronOnce != 0 {
		t.Fatalf("after SetCron cached rail lead = %+v (ok=%v)", row, ok)
	}
	if n := inputReads.Load(); n != 0 {
		t.Fatalf("SetCron re-read %d cached session inputs, want 0", n)
	}

	// Empty owner in CronChanged is ignored and does not wake the rail.
	beforeEmpty := railWakeSeq()
	d.CronChanged("")
	if afterEmpty := railWakeSeq(); afterEmpty != beforeEmpty {
		t.Fatalf("CronChanged(\"\") unexpectedly woke %s: %d -> %d", railListRepoKey, beforeEmpty, afterEmpty)
	}

	// CronChanged wakes railListRepoKey and causes pageCache to re-render when
	// only cron counts change, without re-reading cached session inputs.
	rendersBeforeChange := stats.RailRenders.Load()
	svc.set(map[string]wscron.OwnerSummary{
		"lead": {Recurring: 1, Once: 2},
	})
	beforeChange := railWakeSeq()
	d.CronChanged("lead")
	afterChange := railWakeSeq()
	if afterChange <= beforeChange {
		t.Fatalf("CronChanged did not wake %s: before=%d after=%d", railListRepoKey, beforeChange, afterChange)
	}
	third, _ := cache.get(page, src, false)
	if stats.RailRenders.Load() <= rendersBeforeChange {
		t.Fatalf("CronChanged did not trigger rail re-render in pageCache (renders=%d)", stats.RailRenders.Load())
	}
	if row, ok := findRailRowInView(third.reads.(RailView), "lead"); !ok || row.OwnCronJobs != 3 || row.OwnCronRecurring != 1 || row.OwnCronOnce != 2 {
		t.Fatalf("after CronChanged cached rail lead = %+v (ok=%v)", row, ok)
	}
	if n := inputReads.Load(); n != 0 {
		t.Fatalf("CronChanged re-read %d cached session inputs, want 0", n)
	}
}
