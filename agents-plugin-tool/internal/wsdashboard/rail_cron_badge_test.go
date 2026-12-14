package wsdashboard

import (
	"fmt"
	"io"
	"strings"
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
	gen       uint64 // bumped by set, as an add or removal bumps wscron's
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

func (f *fakeCronWithSummary) SummaryGen() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gen
}

func (f *fakeCronWithSummary) set(m map[string]wscron.OwnerSummary) {
	f.mu.Lock()
	f.summaries = m
	f.gen++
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
	svc.calls.Store(0) // count only this render's Summaries() calls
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

	// Register a subscriber so we can verify signalAll() fires even when rail
	// wake is skipped on unchanged counts.
	sub := &subscription{ch: make(chan struct{}, 1)}
	b.mu.Lock()
	b.subs[sub] = struct{}{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.subs, sub)
		b.mu.Unlock()
	}()
	drainSub := func() {
		for {
			select {
			case <-sub.ch:
			default:
				return
			}
		}
	}

	// CronChanged wakes railListRepoKey and causes pageCache to re-render when
	// only cron counts change, without re-reading cached session inputs.
	rendersBeforeChange := stats.RailRenders.Load()
	svc.set(map[string]wscron.OwnerSummary{
		"lead": {Recurring: 1, Once: 2},
	})
	drainSub()
	revBeforeChange := d.cronRev("lead")
	beforeChange := railWakeSeq()
	d.CronChanged("lead")
	afterChange := railWakeSeq()
	if afterChange <= beforeChange {
		t.Fatalf("CronChanged did not wake %s: before=%d after=%d", railListRepoKey, beforeChange, afterChange)
	}
	if revAfter := d.cronRev("lead"); revAfter == revBeforeChange {
		t.Fatalf("CronChanged did not bump cronRev: %q", revAfter)
	}
	select {
	case <-sub.ch:
	default:
		t.Fatal("CronChanged did not signalAll()")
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

	// Unchanged counts (e.g. recurring fire, inbox drain, one-shot retry) must
	// NOT wake railListRepoKey, but must still bump cronRev and signalAll().
	drainSub()
	revBeforeUnchanged := d.cronRev("lead")
	wakeBeforeUnchanged := railWakeSeq()
	d.CronChanged("lead")
	if wakeAfter := railWakeSeq(); wakeAfter != wakeBeforeUnchanged {
		t.Fatalf("CronChanged with unchanged counts unexpectedly woke %s: %d -> %d", railListRepoKey, wakeBeforeUnchanged, wakeAfter)
	}
	if revAfter := d.cronRev("lead"); revAfter == revBeforeUnchanged {
		t.Fatalf("CronChanged with unchanged counts did not bump cronRev: %q", revAfter)
	}
	select {
	case <-sub.ch:
	default:
		t.Fatal("CronChanged with unchanged counts did not signalAll()")
	}

	// Dropping counts to zero DOES wake railListRepoKey, and a subsequent
	// notification while still zero does NOT.
	svc.set(map[string]wscron.OwnerSummary{})
	wakeBeforeDrop := railWakeSeq()
	d.CronChanged("lead")
	if wakeAfterDrop := railWakeSeq(); wakeAfterDrop <= wakeBeforeDrop {
		t.Fatalf("CronChanged drop to zero did not wake %s: %d -> %d", railListRepoKey, wakeBeforeDrop, wakeAfterDrop)
	}
	wakeBeforeStillZero := railWakeSeq()
	d.CronChanged("lead")
	if wakeAfterStillZero := railWakeSeq(); wakeAfterStillZero != wakeBeforeStillZero {
		t.Fatalf("CronChanged while still zero unexpectedly woke %s: %d -> %d", railListRepoKey, wakeBeforeStillZero, wakeAfterStillZero)
	}

	// A schedule already held at bind (boot-loaded, non-zero generation) and
	// later removed wakes the rail: SetCron seeds railGen from SummaryGen(),
	// so an unchanged generation skips the wake and a removal moves past it.
	boot := &fakeCronWithSummary{summaries: map[string]wscron.OwnerSummary{"lead": {Recurring: 1}}, gen: 1}
	d.SetCron(boot)
	wakeBeforeBootUnchanged := railWakeSeq()
	d.CronChanged("lead")
	if got := railWakeSeq(); got != wakeBeforeBootUnchanged {
		t.Fatalf("CronChanged with boot-seeded unchanged counts woke %s: %d -> %d", railListRepoKey, wakeBeforeBootUnchanged, got)
	}
	boot.set(map[string]wscron.OwnerSummary{})
	wakeBeforeBootDelete := railWakeSeq()
	d.CronChanged("lead")
	if got := railWakeSeq(); got <= wakeBeforeBootDelete {
		t.Fatalf("deleting a boot-loaded schedule did not wake %s: %d -> %d", railListRepoKey, wakeBeforeBootDelete, got)
	}

	// A CronService without CronSummaryService wakes railListRepoKey conservatively.
	d.SetCron(fakeCronNoSummary{})
	wakeBeforePlain := railWakeSeq()
	d.CronChanged("lead")
	if wakeAfterPlain := railWakeSeq(); wakeAfterPlain <= wakeBeforePlain {
		t.Fatalf("CronChanged without CronSummaryService did not wake %s: %d -> %d", railListRepoKey, wakeBeforePlain, wakeAfterPlain)
	}
}

// TestCronChangedWakesRailAfterABACountsWithInterveningRender covers counts
// going A -> B -> A while a render observed B before either notification ran:
// comparing counts would see A == A and skip the wake, leaving pageCache on B.
// The structural generation moved twice, so the rail wakes and serves A.
func TestCronChangedWakesRailAfterABACountsWithInterveningRender(t *testing.T) {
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
	leadJobs := func(view RailView) int {
		t.Helper()
		row, ok := findRailRowInView(view, "lead")
		if !ok {
			t.Fatal("lead row missing")
		}
		return row.OwnCronJobs
	}

	A := map[string]wscron.OwnerSummary{"lead": {Once: 1}}
	svc := &fakeCronWithSummary{summaries: A}
	d.SetCron(svc)
	src := d.railSource(pages, "en", "")
	page := cache.acquire(src.key)
	defer cache.release(src.key, page)
	if got, _ := cache.get(page, src, false); !got.ok || leadJobs(got.reads.(RailView)) != 1 {
		t.Fatalf("initial render: ok=%v", got.ok)
	}

	// A -> B (the one-shot settles) without its notification yet; an
	// unrelated wake (the delivery waking the session) renders B.
	svc.set(map[string]wscron.OwnerSummary{})
	b.wake("session:lead")
	if got, _ := cache.get(page, src, false); !got.ok || leadJobs(got.reads.(RailView)) != 0 {
		t.Fatalf("intervening render did not observe B (0 jobs)")
	}

	// B -> A (the woken session re-arms a one-shot), then both notifications.
	svc.set(map[string]wscron.OwnerSummary{"lead": {Once: 1}})
	before := railWakeSeq()
	d.CronChanged("lead")
	d.CronChanged("lead")
	if after := railWakeSeq(); after <= before {
		t.Fatalf("A->B->A CronChanged did not wake %s: %d -> %d", railListRepoKey, before, after)
	}
	got, _ := cache.get(page, src, false)
	if !got.ok {
		t.Fatal("render after A->B->A failed")
	}
	if n := leadJobs(got.reads.(RailView)); n != 1 {
		t.Fatalf("pageCache served stale cron count %d after A->B->A, want 1", n)
	}
}

func TestRailCronBadgeRenderAndHover(t *testing.T) {
	for _, tc := range []struct {
		name       string
		recurring  int
		once       int
		wantDigits string
	}{
		{"zero", 0, 0, ""},
		{"one recurring", 1, 0, ""},
		{"one one-shot", 0, 1, ""},
		{"mixed single digit", 2, 1, "1"},
		{"two digits", 9, 3, "2"},
		{"three digits", 80, 20, "3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			total := tc.recurring + tc.once
			in := railInput{
				Session:          Session{Registration: Registration{ReplyID: "lead"}},
				OwnCronRecurring: tc.recurring,
				OwnCronOnce:      tc.once,
			}
			row := railRow(in, true, time.Now())
			railRowHover(&row, in, nil, "", "", time.Now())
			if row.OwnCronJobs != total || row.OwnCronRecurring != tc.recurring || row.OwnCronOnce != tc.once {
				t.Fatalf("row cron counts = %d (%d/%d), want %d (%d/%d)", row.OwnCronJobs, row.OwnCronRecurring, row.OwnCronOnce, total, tc.recurring, tc.once)
			}
			html := renderNamed(t, "rrow", row)
			if strings.Contains(html, `class="cbn"`) != (total > 0) {
				t.Fatalf("cbn visibility mismatch (total=%d): %s", total, html)
			}
			// Cron schedules never mark data-bg="1".
			if strings.Contains(html, `data-bg="1"`) {
				t.Fatalf("cron badge unexpectedly set data-bg=\"1\": %s", html)
			}
			if total > 0 {
				wantTip := fmt.Sprintf("Scheduled prompts: %d (%d recurring, %d one-shot)", total, tc.recurring, tc.once)
				var wantCbn string
				if total == 1 {
					wantCbn = fmt.Sprintf(`<span class="cbn" role="img" data-cron="1" title="%s" aria-label="%s"><svg class="i" aria-hidden="true"><use href="#i-clock"/></svg></span>`, wantTip, wantTip)
					if strings.Contains(html, `d-cbn-sub`) {
						t.Fatalf("count==1 unexpectedly rendered d-cbn-sub: %s", html)
					}
					if strings.Contains(html, `data-cron="1" data-digits=`) {
						t.Fatalf("count==1 unexpectedly set data-digits: %s", html)
					}
				} else {
					wantCbn = fmt.Sprintf(`<span class="cbn" role="img" data-cron="%d" data-digits="%s" title="%s" aria-label="%s"><svg class="i" aria-hidden="true"><use href="#i-clock"/></svg><span class="d-cbn-sub" aria-hidden="true">×%d</span></span>`, total, tc.wantDigits, wantTip, wantTip, total)
				}
				if !strings.Contains(html, wantCbn) {
					t.Fatalf("missing expected cbn markup %q in %s", wantCbn, html)
				}
			}

			hover := renderNamed(t, "session-hover", row)
			if strings.Contains(hover, `class="rhc-metric cron"`) != (total > 0) {
				t.Fatalf("hover cron metric visibility mismatch (total=%d): %s", total, hover)
			}
			if total > 0 {
				wantHover := fmt.Sprintf(`<span class="rhc-metric cron"><svg class="i" aria-hidden="true"><use href="#i-clock"/></svg>scheduled <b>%d</b> <span>recurring %d · one-shot %d</span></span>`, total, tc.recurring, tc.once)
				if !strings.Contains(hover, `class="rhc-metrics"`) || !strings.Contains(hover, wantHover) {
					t.Fatalf("missing expected hover cron metric %q in %s", wantHover, hover)
				}
			}
		})
	}
}

func TestRailCronTooltipNeverExposesPromptBody(t *testing.T) {
	const secretPrompt = "SECRET_CRON_PROMPT_BODY_DO_NOT_LEAK"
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
	d.index.publishRowsForTest()
	svc := &secretPromptCronService{
		summaries: map[string]wscron.OwnerSummary{"lead": {Recurring: 1, Once: 1}},
		prompt:    secretPrompt,
	}
	d.SetCron(svc)
	pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, now: func() time.Time { return now }}
	view := d.railBaseView(pages)
	if svc.listCalls.Load() != 0 {
		t.Fatalf("railBaseView called CronService.List %d times, want 0", svc.listCalls.Load())
	}
	row, ok := findRailRowInView(view, "lead")
	if !ok || row.OwnCronJobs != 2 || row.OwnCronRecurring != 1 || row.OwnCronOnce != 1 {
		t.Fatalf("lead row = %+v (ok=%v)", row, ok)
	}
	rrowHTML := renderNamed(t, "rrow", row)
	hoverHTML := renderNamed(t, "session-hover", row)
	if strings.Contains(rrowHTML, secretPrompt) || strings.Contains(hoverHTML, secretPrompt) {
		t.Fatalf("secret cron prompt body leaked into rail or hover markup")
	}
	if !strings.Contains(rrowHTML, `title="Scheduled prompts: 2 (1 recurring, 1 one-shot)"`) {
		t.Fatalf("expected compact tooltip in rrow: %s", rrowHTML)
	}
}

type secretPromptCronService struct {
	summaries map[string]wscron.OwnerSummary
	prompt    string
	listCalls atomic.Int32
}

func (s *secretPromptCronService) List(string) ([]wscron.DashboardInfo, error) {
	s.listCalls.Add(1)
	return []wscron.DashboardInfo{{ID: "c1", Name: "secret", Prompt: s.prompt}}, nil
}

func (s *secretPromptCronService) Delete(string, string) error { return wscron.ErrUnknownSchedule }

func (s *secretPromptCronService) Summaries() map[string]wscron.OwnerSummary { return s.summaries }

func (s *secretPromptCronService) SummaryGen() uint64 { return 0 }
