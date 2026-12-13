package wsdashboard

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A retained registry with four active owned rows, one external live row,
// parked children, and ended history. Source bodies are synthetic; registry,
// stamp and persistence operations run through the production paths.
func TestIndexInitialRefresh5000(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	now := time.Now().Truncate(time.Millisecond)
	source := newFakeSource()
	owned := map[string]bool{}
	parked := map[string]bool{}
	for i := 0; i < 5000; i++ {
		id := fmt.Sprintf("boot%05d", i)
		beat := now.Add(-time.Hour)
		if i == 4999 {
			beat = now
		}
		reg := register(t, dir, id, project, beat)
		if i < 4 {
			owned[id] = true
		}
		if i >= 4 && i < 3000 {
			owned[id], parked[id], reg.Agent = true, true, true
		}
		if i >= 3000 && i < 4999 {
			reg.EndedAt = stampFor(now.Add(-time.Minute))
			if i < 4000 {
				reg.Harness = "pi"
			}
		}
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		ageRegistration(t, dir, id)
		source.set(id, SessionData{HasBoard: true, CountPolicy: 2, OpenAskIDs: "1 2", Fingerprint: id, SnapshotStaleAt: now.Add(-time.Minute)})
	}
	var changes atomic.Int32
	opts := IndexOptions{Dir: dir, Source: source, SessionIndex: meta, Now: func() time.Time { return now }, LabelLookup: func(string) string { return "" }, OwnedLive: func(id string) bool { return owned[id] }, OwnedParked: func(id string) bool { return parked[id] }, OnChange: func(string) { changes.Add(1) }}
	cold := NewIndex(opts)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(cold.Close)
	t.Cleanup(unblock)
	cold.hydrationStep = func(_ string, stop <-chan struct{}) bool {
		select {
		case <-stop:
			return false
		case <-release:
			return true
		}
	}
	phase := wsstate.BeginStartupPhase()
	cold.RefreshCounted(phase)
	phase = phase.Finish()
	phase.Log(testLogWriter{t}, "fixture", "cold_5000_barrier")
	t.Logf("cold counts=%v sites=%v loaded=%v rows=%d", phase.Iterations(), phase.SiteDeltas(), cold.Loaded(), len(cold.Sessions()))
	counts := phase.Iterations()
	if counts["registrations_listed"] != 5000 || counts["full_reads"] != 5 || counts["deferred"] != 4995 {
		t.Fatalf("cold barrier counts=%v", counts)
	}
	if !cold.Loaded() || len(cold.Sessions()) != 5000 {
		t.Fatal("barrier did not cover whole registry")
	}
	pending := loadIndexSnapshot(t, meta)
	for id, row := range pending.SessionIndex {
		if id != "boot00000" && id != "boot00001" && id != "boot00002" && id != "boot00003" && id != "boot04999" && row.DirIdentity != "" {
			t.Fatalf("pending row certified: %s", id)
		}
	}
	barrierChanges := changes.Load()
	unblock()
	cold.Settle()
	drainChanges := changes.Load() - barrierChanges
	t.Logf("cold public changes: barrier=%d hydration=%d (each hydrated row gains board/ask evidence)", barrierChanges, drainChanges)
	if barrierChanges != 5000 || drainChanges != 4995 {
		t.Fatalf("public changes: barrier=%d hydration=%d", barrierChanges, drainChanges)
	}
	snap := loadIndexSnapshot(t, meta)
	for id, row := range snap.SessionIndex {
		if !row.HasBoard || row.DirIdentity == "" {
			t.Fatalf("incomplete hydrated row %s: %+v", id, row)
		}
	}
	cold.Close()
	registrationCache.mu.Lock()
	registrationCache.entries = nil
	registrationCache.mu.Unlock()
	opts.Source = newFakeSource()
	warm := NewIndex(opts)
	warm.HydrateFromSnapshot(snap)
	phase = wsstate.BeginStartupPhase()
	warm.RefreshCounted(phase)
	phase = phase.Finish()
	phase.Log(testLogWriter{t}, "fixture", "warm_5000_barrier")
	t.Logf("warm counts=%v sites=%v loaded=%v rows=%d", phase.Iterations(), phase.SiteDeltas(), warm.Loaded(), len(warm.Sessions()))
	counts = phase.Iterations()
	if counts["full_reads"] != 5 || counts["cached_skipped"] != 4995 || counts["deferred"] != 0 {
		t.Fatalf("warm barrier counts=%v", counts)
	}
	warm.Close()
}

type testLogWriter struct{ t *testing.T }

func (w testLogWriter) Write(b []byte) (int, error) { w.t.Logf("%s", b); return len(b), nil }

// Hold the completed listing before reconciliation: Loaded=false is observed
// at a known boundary rather than an arbitrary scheduling window.
func TestIndexInitialListingReconcilesOfflineRowsBeforeBarrier(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	now := time.Now()
	source := newFakeSource()
	opts := IndexOptions{Dir: dir, Source: source, SessionIndex: meta, Now: func() time.Time { return now }}
	first := NewIndex(opts)
	for _, id := range []string{"deletedrow", "replacedrow"} {
		register(t, dir, id, project, now.Add(-time.Hour))
		source.set(id, SessionData{HasBoard: true, Fingerprint: "old"})
		ageRegistration(t, dir, id)
		first.RefreshSession(id)
	}
	first.seedSessionIndex()
	snap := loadIndexSnapshot(t, meta)
	first.Close()
	if err := os.RemoveAll(SessionDir(dir, "deletedrow")); err != nil {
		t.Fatal(err)
	}
	replacement := register(t, dir, "replacedrow", t.TempDir(), now.Add(-time.Hour))
	replacement.Hosted = true
	if err := WriteRegistration(dir, replacement); err != nil {
		t.Fatal(err)
	}
	if err := WriteSessionHidden(dir, replacement.ReplyID, true); err != nil {
		t.Fatal(err)
	}
	register(t, dir, "newrow", project, now.Add(-time.Hour))
	x := NewIndex(opts)
	x.HydrateFromSnapshot(snap)
	listed, release, refreshed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(x.Close)
	t.Cleanup(unblock)
	x.registrationList = func(dir string, failed func(string, error), row func(Registration, wsstate.DirStamp, bool, bool)) ([]Registration, error) {
		regs, err := readRegistrationsDetailed(dir, failed, row)
		close(listed)
		<-release
		return regs, err
	}
	x.hydrationStep = func(_ string, stop <-chan struct{}) bool { <-stop; return false }
	phase := wsstate.BeginStartupPhase()
	go func() { x.RefreshCounted(phase); close(refreshed) }()
	wstestutil.WaitSignal(t, "whole listing returned", listed)
	if x.Loaded() {
		t.Fatal("barrier closed before listing finished")
	}
	unblock()
	wstestutil.WaitSignal(t, "whole registry reconciled", refreshed)
	if !x.Loaded() || !x.hierarchyReady("newrow") {
		t.Fatal("new membership not authoritative")
	}
	if _, ok := x.Registration("deletedrow"); ok {
		t.Fatal("offline deletion retained")
	}
	got, ok := x.Session("replacedrow")
	if !ok || got.Project != replacement.Project || !got.Hidden || got.HasBoard {
		t.Fatalf("replacement=%+v", got)
	}
	if got := phase.Iterations(); got["hidden_reads"] != 1 || got["deferred"] != 2 || got["full_reads"] != 0 {
		t.Fatalf("counts=%v", got)
	}
	persisted := loadIndexSnapshot(t, meta)
	if _, ok := persisted.SessionIndex["deletedrow"]; ok {
		t.Fatal("deleted snapshot row retained")
	}
	if row := persisted.SessionIndex["replacedrow"]; row.DirIdentity != "" || !row.Hidden {
		t.Fatalf("pending persisted as complete: %+v", row)
	}
	restart := NewIndex(opts)
	restart.HydrateFromSnapshot(persisted)
	if !restart.sessions["replacedrow"].retry {
		t.Fatal("pending snapshot did not retry after reboot")
	}
	restart.Close()
	t.Logf("hosted deferred counts=%v", phase.Iterations())
}

type initialOrderedSource struct {
	*fakeSource
	orderMu sync.Mutex
	order   []string
}

func (s *initialOrderedSource) ReadSession(reg Registration) (SessionData, bool, error) {
	s.orderMu.Lock()
	s.order = append(s.order, reg.ReplyID)
	s.orderMu.Unlock()
	return s.fakeSource.ReadSession(reg)
}
func TestIndexInitialActiveFirstExplicitAndPriorityHydration(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	now := time.Now()
	src := &initialOrderedSource{fakeSource: newFakeSource()}
	for _, id := range []string{"acold", "bcold", "xcold", "ylive", "zowned"} {
		beat := now.Add(-time.Hour)
		if id == "ylive" {
			beat = now
		}
		register(t, dir, id, project, beat)
		src.set(id, SessionData{HasBoard: true, CountPolicy: 9, Fingerprint: id})
	}
	x := NewIndex(IndexOptions{Dir: dir, Source: src, Now: func() time.Time { return now }, OwnedLive: func(id string) bool { return id == "zowned" }})
	entered, release := make(chan struct{}), make(chan struct{})
	var once, step sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(x.Close)
	t.Cleanup(unblock)
	x.hydrationStep = func(_ string, stop <-chan struct{}) bool {
		wait := false
		step.Do(func() { close(entered); wait = true })
		if wait {
			select {
			case <-stop:
				return false
			case <-release:
			}
		}
		return true
	}
	x.Refresh()
	wstestutil.WaitSignal(t, "cold worker paused", entered)
	if len(src.order) != 2 || src.order[0] != "ylive" || src.order[1] != "zowned" {
		t.Fatalf("active pass order=%v", src.order)
	}
	// Common page-open read seam used by both shell and framed pages.
	reader := pageReader{dir: dir, index: x, source: src}
	s, page, ok, err := reader.servedWithError("bcold")
	if err != nil || !ok || !s.HasBoard || s.CountPolicy != 9 || !page.HasBoard {
		t.Fatalf("explicit page: %+v %+v %v %v", s, page, ok, err)
	}
	before := wsstate.FileIOCounters()
	x.Session("xcold")
	after := wsstate.FileIOCounters()
	if after["file_io_total"] != before["file_io_total"] {
		t.Fatal("internal lookup performed file I/O")
	}
	unblock()
	x.Settle()
	src.orderMu.Lock()
	defer src.orderMu.Unlock()
	if len(src.order) != 5 || src.order[2] != "bcold" || src.order[3] != "acold" || src.order[4] != "xcold" {
		t.Fatalf("hydration order=%v", src.order)
	}
	if src.readCounts()["bcold"] != 1 {
		t.Fatal("background reread explicit access")
	}
}

type initialHydrationBlockSource struct {
	entered, release chan struct{}
	reads            atomic.Int32
}

func (s *initialHydrationBlockSource) ReadSession(Registration) (SessionData, bool, error) {
	if s.reads.Add(1) == 1 {
		close(s.entered)
		<-s.release
	}
	return SessionData{HasBoard: true, Fingerprint: "hydrated"}, true, nil
}
func TestIndexInitialHydrationCloseJoinsAndStopsQueue(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	for _, id := range []string{"closecold1", "closecold2"} {
		register(t, dir, id, project, time.Now().Add(-time.Hour))
	}
	src := &initialHydrationBlockSource{entered: make(chan struct{}), release: make(chan struct{})}
	x := NewIndex(IndexOptions{Dir: dir, Source: src})
	var once sync.Once
	unblock := func() { once.Do(func() { close(src.release) }) }
	t.Cleanup(x.Close)
	t.Cleanup(unblock)
	x.Refresh()
	wstestutil.WaitSignal(t, "background source entered", src.entered)
	closed := make(chan struct{})
	go func() { x.Close(); close(closed) }()
	wstestutil.WaitSignal(t, "close requested worker stop", x.flushC)
	select {
	case <-closed:
		t.Fatal("Close did not join current source read")
	default:
	}
	unblock()
	wstestutil.WaitSignal(t, "hydration worker joined", closed)
	if src.reads.Load() != 1 {
		t.Fatalf("Close drained cold queue: reads=%d", src.reads.Load())
	}
}

func TestInitialRefreshDonePrecedesColdHydration(t *testing.T) {
	dir := t.TempDir()
	register(t, dir, "coldbarrier", t.TempDir(), time.Now().Add(-time.Hour))
	src := &initialHydrationBlockSource{entered: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	unblock := func() { once.Do(func() { close(src.release) }) }
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Sessions: src, PollInterval: time.Hour})
	if err != nil {
		unblock()
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	t.Cleanup(unblock)
	wstestutil.WaitSignal(t, "cold read started after membership barrier", src.entered)
	wstestutil.WaitSignal(t, "initial ready before cold source release", d.InitialRefreshDone())
	if !d.Index().Loaded() {
		t.Fatal("initial refresh done preceded whole-registry barrier")
	}
	if _, ok := d.Index().Registration("coldbarrier"); !ok {
		t.Fatal("initial barrier omitted cold registration")
	}
	d.mailboxActive.mu.Lock()
	ready := d.mailboxActive.ready
	d.mailboxActive.mu.Unlock()
	if !ready {
		t.Fatal("startup mailbox roster not published")
	}
}

func TestIndexInitialPendingInboxKeepsFullBoardPoke(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	register(t, dir, "pendinginbox", project, time.Now().Add(-time.Hour))
	src := &liveCountingSource{fakeSource: newFakeSource()}
	src.set("pendinginbox", SessionData{HasBoard: true, Fingerprint: "board"})
	x := NewIndex(IndexOptions{Dir: dir, Source: src})
	t.Cleanup(x.Close)
	// Keep the cold worker parked while the ordinary inbox notification's
	// asynchronous lane hydrates the row. Close releases and joins the worker.
	x.hydrationStep = func(_ string, stop <-chan struct{}) bool { <-stop; return false }
	x.Refresh()
	s, ok := x.Session("pendinginbox")
	if !ok || s.HasBoard {
		t.Fatalf("expected listed row before board hydration: %+v", s)
	}
	stats := &streamStats{}
	d := &Daemon{index: x, stats: stats, broker: newBroker(stats)}
	d.inboxChanged(s)
	wstestutil.Wait(t, "pending inbox full read landed", func() (bool, string) {
		x.mu.Lock()
		entry := x.sessions[s.ReplyID]
		ready := entry != nil && !entry.pendingHydration && entry.session.HasBoard
		x.mu.Unlock()
		return ready, fmt.Sprintf("full reads=%v", src.readCounts())
	})
	// A caller can retain the pending Session past hydration. The current
	// indexed board still requires the full poke on that later notification.
	d.inboxChanged(s)
	wstestutil.Wait(t, "stale pending session full board poke", func() (bool, string) {
		reads := src.readCounts()[s.ReplyID]
		return reads == 2, fmt.Sprintf("full reads=%d", reads)
	})
	x.Close()
	if live, _ := src.liveCount(); live != 0 || src.readCounts()[s.ReplyID] != 2 {
		t.Fatalf("pending inbox used incomplete live evidence: live=%d reads=%v", live, src.readCounts())
	}
}

func TestIndexInitialHydrationCompletesWithoutEmptyPublicChange(t *testing.T) {
	dir := t.TempDir()
	register(t, dir, "emptycold", t.TempDir(), time.Now().Add(-time.Hour))
	var changes, hydrated atomic.Int32
	x := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), OnChange: func(string) { changes.Add(1) }, OnHydrated: func(string) { hydrated.Add(1) }})
	t.Cleanup(x.Close)
	x.Refresh()
	x.Settle()
	if changes.Load() != 1 || hydrated.Load() != 1 {
		t.Fatalf("empty hydration: public changes=%d completion hooks=%d, want 1 each", changes.Load(), hydrated.Load())
	}
	if s, _ := x.Session("emptycold"); s.Rev != 1 {
		t.Fatalf("empty hydration raised revision: %d", s.Rev)
	}
}

func TestIndexInitialDeferredChangeDefersStoreHooks(t *testing.T) {
	f := startPageFixture(t)
	// This fixture installs a deferred row manually. Keep the registration
	// listener's full reread from hydrating it before the explicit hydration.
	f.d.index.unlistenRegistrations()
	f.d.index.Settle()
	reg := register(t, f.dir, "hookcold", t.TempDir(), time.Now().Add(-time.Hour))
	x := f.d.index
	sweep := &RefreshSweep{initial: true, sequences: x.snapshotRegistrations()}
	x.refreshListed(reg, wsstate.DirStamp{}, true, false, sweep)
	if !x.hydrationPending(reg.ReplyID) {
		t.Fatal("fixture did not defer cold stores")
	}
	f.d.inboxMu.Lock()
	_, scanned := f.d.answerPending[reg.ReplyID]
	f.d.inboxMu.Unlock()
	if scanned {
		t.Fatal("lightweight notification scanned the answer journal")
	}
	if err := x.hydratePending(reg.ReplyID); err != nil {
		t.Fatal(err)
	}
	f.d.inboxMu.Lock()
	_, scanned = f.d.answerPending[reg.ReplyID]
	f.d.inboxMu.Unlock()
	if !scanned {
		t.Fatal("full hydration did not run deferred store hooks")
	}
}
