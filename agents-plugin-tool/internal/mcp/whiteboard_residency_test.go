package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const residencyAskTopic = `<wb:topic name="Work"><wb:add class="check"><wb:title>Verify</wb:title></wb:add><wb:state value="discussing"/></wb:topic>`

func newResidencyStores(t *testing.T) (*WhiteboardStores, string) {
	t.Helper()
	base := wstestutil.CanonicalTempDir(t)
	stores := NewWhiteboardStores(filepath.Join(base, "dashboard"), nil)
	stores.options.Now = func() time.Time { return nudgeNow }
	t.Cleanup(func() {
		if err := stores.Close(); err != nil {
			t.Error(err)
		}
	})
	return stores, base
}

func residencyUse(t *testing.T, stores *WhiteboardStores, target nudgeTarget, fn func(*whiteboardSlot) error) {
	t.Helper()
	if err := stores.use(target.root, target.key, nil, false, fn); err != nil {
		t.Fatal(err)
	}
}

func residencySeed(t *testing.T, stores *WhiteboardStores, target nudgeTarget, commands string) {
	t.Helper()
	if err := stores.use(target.root, target.key, &wswhiteboard.State{}, true, func(slot *whiteboardSlot) error {
		_, problems, committed, err := slot.board.Apply(commands, wswhiteboard.Env{Now: nudgeNow}, nil)
		if err == nil && (len(problems) != 0 || !committed) {
			return fmt.Errorf("seed committed=%v problems=%v", committed, problems)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Drive the real idle callback at an elapsed lease, without waiting for time.
func residencyExpire(t *testing.T, stores *WhiteboardStores, target nudgeTarget) *whiteboardSlot {
	t.Helper()
	dir := stores.boardDirForKey(target.key)
	stores.mu.Lock()
	slot := stores.slots[dir]
	if slot != nil {
		if slot.timer != nil {
			slot.timer.Stop()
		}
		slot.due = time.Time{}
	}
	stores.mu.Unlock()
	if slot == nil {
		t.Fatal("expected a held slot before idle expiry")
	}
	stores.expire(dir, slot)
	if stores.holdsDir(dir) {
		t.Fatal("idle callback retained an unpinned slot")
	}
	return slot
}

func residencySource(stores *WhiteboardStores) *DashboardSessionSource {
	return &DashboardSessionSource{store: &sessionStore{boards: stores, cacheHome: filepath.Dir(stores.dashboardDir)}}
}

func residencyWantCounters(t *testing.T, stores *WhiteboardStores, open, full, evictions, reopens int64) {
	t.Helper()
	got := residencySource(stores).Counters()
	for key, want := range map[string]int64{
		"whiteboard_open": open, "whiteboard_full": full,
		"whiteboard_evictions": evictions, "whiteboard_reopens": reopens,
	} {
		if value, ok := got[key]; !ok || value != want {
			t.Fatalf("%s=%d present=%v want=%d; counters=%v", key, value, ok, want, got)
		}
	}
}

func residencyWaitTrim(t *testing.T, stores *WhiteboardStores) {
	t.Helper()
	wstestutil.Wait(t, "idle trim completed", func() (bool, string) {
		stores.mu.Lock()
		defer stores.mu.Unlock()
		return !stores.trimming && stores.idleLRU.Len() <= whiteboardIdleSlotCap,
			fmt.Sprintf("trimming=%v idle=%d slots=%d", stores.trimming, stores.idleLRU.Len(), len(stores.slots))
	})
}

func TestWhiteboardResidencyLifecycleAndHeldReaders(t *testing.T) {
	stores, root := newResidencyStores(t)
	target := nudgeTarget{"residency-lifecycle", root}
	residencyWantCounters(t, stores, 0, 0, 0, 0)
	residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
		if slot.board != nil {
			t.Fatal("missing board was created by a read")
		}
		return nil
	})
	if stores.holdsDir(stores.boardDirForKey(target.key)) || stores.Revision(root, target.key) != 0 {
		t.Fatal("empty read retained a slot or public revision")
	}
	residencySeed(t, stores, target, `<wb:topic name="Work"><wb:log>durable history</wb:log></wb:topic>`)
	first := stores.recoverySnapshot(root, target.key)
	residencyWantCounters(t, stores, 1, 1, 0, 0)
	var instance uint64
	residencyUse(t, stores, target, func(slot *whiteboardSlot) error { instance = slot.board.Instance(); return nil })
	old := residencyExpire(t, stores, target)
	closed := stores.recoverySnapshot(root, target.key)
	if !closed.known || closed.revision != first.revision || closed.hygiene != first.hygiene || closed.storeChangeSeq != first.storeChangeSeq || stores.Revision(root, target.key) != 0 {
		t.Fatalf("idle close changed recovery evidence or held-only Revision: before=%+v after=%+v", first, closed)
	}
	residencyWantCounters(t, stores, 0, 0, 1, 0)
	residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
		if slot == old || slot.board.Instance() == instance || slot.board.FullHistoryLoaded() {
			t.Fatal("reopen did not replace the instance with a partial board")
		}
		return nil
	})
	residencyWantCounters(t, stores, 1, 0, 1, 1)
	if now := stores.recoverySnapshot(root, target.key); now.storeChangeSeq != first.storeChangeSeq || now.hygiene != first.hygiene {
		t.Fatalf("read-only reopen became a mutation: %+v -> %+v", first, now)
	}
	if !stores.peekHeld(root, target.key, func(board *wswhiteboard.BoardDB) {
		state := board.State()
		if state == nil || len(state.Topics) != 1 {
			t.Fatalf("held reader lost history: %+v", state)
		}
		if log, ok := state.LatestAgent("Work"); !ok || log.Text != "durable history" {
			t.Fatalf("held reader lost log: %+v found=%v", log, ok)
		}
	}) {
		t.Fatal("peekHeld missed reopened board")
	}
	residencyWantCounters(t, stores, 1, 1, 1, 1)
	residencyExpire(t, stores, target)
	residencyUse(t, stores, target, func(*whiteboardSlot) error { return nil })
	if _, err := stores.withHeldBoard(root, wsmailbox.ReplyID(target.key), false, func(board *wswhiteboard.BoardDB) (uint64, error) {
		board.State()
		return board.Revision(), nil
	}); err != nil {
		t.Fatal(err)
	}
	residencyWantCounters(t, stores, 1, 1, 2, 2)
	// A stale timer cannot close a replacement slot or charge an eviction.
	stores.expire(stores.boardDirForKey(target.key), old)
	residencyWantCounters(t, stores, 1, 1, 2, 2)
	if err := stores.Close(); err != nil {
		t.Fatal(err)
	}
	residencyWantCounters(t, stores, 0, 0, 2, 2)
	stores.mu.Lock()
	retained := len(stores.slots) + len(stores.closedMirrors) + stores.closedLRU.Len() + stores.idleLRU.Len()
	stores.mu.Unlock()
	if retained != 0 || stores.recoverySnapshot(root, target.key).known {
		t.Fatal("Close retained residency evidence")
	}
	if err := stores.use(root, target.key, nil, false, func(*whiteboardSlot) error { return nil }); !errors.Is(err, errWhiteboardDraining) {
		t.Fatalf("admission after Close: %v", err)
	}
}

func TestWhiteboardResidencyArchiveSummaryAndInvalidation(t *testing.T) {
	for _, action := range []string{"forget", "sweep", "remove", "remove-held"} {
		t.Run(action, func(t *testing.T) {
			stores, root := newResidencyStores(t)
			target := nudgeTarget{"residency-summary", root}
			reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(target.key)}
			src := residencySource(stores)
			residencySeed(t, stores, target, `<wb:topic name="Work"><wb:add class="check"><wb:title>Ask</wb:title></wb:add><wb:add class="announced"><wb:title>Ack</wb:title></wb:add></wb:topic>`)
			want := func(asks, acks int, known bool) {
				t.Helper()
				a, b, k := src.ArchiveCounts(reg)
				if a != asks || b != acks || k != known {
					t.Fatalf("ArchiveCounts=(%d,%d,%v), want=(%d,%d,%v)", a, b, k, asks, acks, known)
				}
			}
			want(1, 1, true)
			residencyUse(t, stores, target, func(slot *whiteboardSlot) error { _, err := slot.board.SetHold(1, true); return err })
			want(0, 1, true)
			residencyExpire(t, stores, target)
			before := stores.recoverySnapshot(root, target.key)
			want(0, 1, true)
			residencyWantCounters(t, stores, 0, 0, 1, 0)
			residencyUse(t, stores, target, func(*whiteboardSlot) error { return nil })
			want(0, 1, true)
			residencyWantCounters(t, stores, 1, 0, 1, 1)
			if action != "remove-held" {
				residencyExpire(t, stores, target)
			}
			dir := stores.boardDirForKey(target.key)
			switch action {
			case "forget":
				src.ForgetSession(reg.ReplyID)
			case "sweep":
				ran, err := stores.trySweepDir(dir, func() error { return os.RemoveAll(dir) })
				if err != nil || !ran {
					t.Fatalf("sweep ran=%v err=%v", ran, err)
				}
			default:
				if err := stores.evictAndRemoveDir(dir); err != nil {
					t.Fatal(err)
				}
			}
			want(0, 0, false)
			if stores.holdsDir(dir) || stores.recoverySnapshot(root, target.key).known {
				t.Fatal("invalidation retained a slot or mirror")
			}
			after := stores.recoverySnapshot(root, target.key)
			if action != "forget" && (after.storeChangeSeq <= before.storeChangeSeq || after.highWater <= before.storeChangeSeq) {
				t.Fatalf("removal did not fence lost mutations: before=%+v after=%+v", before, after)
			}
			if action == "forget" && after.storeChangeSeq != before.storeChangeSeq {
				t.Fatal("forget was charged as a disk mutation")
			}
			if action != "forget" {
				residencySeed(t, stores, target, `<wb:topic name="Fresh"><wb:log>new board</wb:log></wb:topic>`)
				if got := src.Counters()["whiteboard_reopens"]; got != 1 {
					t.Fatalf("disk recreation charged as reopen: %d", got)
				}
			}
		})
	}
}

func TestWhiteboardResidencyCountersBypassAdmissionAndBoardLocks(t *testing.T) {
	stores, root := newResidencyStores(t)
	target := nudgeTarget{"residency-counter-locks", root}
	residencySeed(t, stores, target, `<wb:topic name="Work"><wb:log>seed</wb:log></wb:topic>`)
	entered, release, holderDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	var holderErr error
	go func() {
		defer close(holderDone)
		holderErr = stores.use(root, target.key, nil, false, func(slot *whiteboardSlot) error {
			return slot.board.Update(func(*wswhiteboard.State) error { close(entered); <-release; return nil })
		})
	}()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "counter lock holder cleanup", holderDone)
	})
	wstestutil.WaitSignal(t, "both admission and board lock held", entered)
	done := make(chan struct{})
	var counters map[string]int64
	go func() { defer close(done); counters = residencySource(stores).Counters() }()
	t.Cleanup(func() { once.Do(func() { close(release) }); wstestutil.WaitSignal(t, "counter reader cleanup", done) })
	wstestutil.WaitSignal(t, "counters while board and slot locks remain held", done)
	if counters["whiteboard_open"] != 1 || counters["whiteboard_full"] != 1 {
		t.Fatalf("locked counters=%v", counters)
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "counter lock holder released", holderDone)
	if holderErr != nil {
		t.Fatal(holderErr)
	}
}

func TestWhiteboardResidencyCapPreservesBusyAndRacingAdmission(t *testing.T) {
	stores, root := newResidencyStores(t)
	busy := nudgeTarget{"residency-busy", root}
	residencySeed(t, stores, busy, `<wb:topic name="Work"><wb:log>busy</wb:log></wb:topic>`)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	var heldErr error
	go func() {
		defer close(done)
		heldErr = stores.use(root, busy.key, nil, false, func(*whiteboardSlot) error { close(entered); <-release; return nil })
	}()
	t.Cleanup(func() { once.Do(func() { close(release) }); wstestutil.WaitSignal(t, "busy admission cleanup", done) })
	wstestutil.WaitSignal(t, "busy board admitted", entered)
	const extra = whiteboardIdleSlotCap + 4
	for i := range extra {
		residencySeed(t, stores, nudgeTarget{fmt.Sprintf("residency-idle-%02d", i), root}, `<wb:topic name="Work"><wb:log>idle</wb:log></wb:topic>`)
	}
	residencyWaitTrim(t, stores)
	if !stores.holdsDir(stores.boardDirForKey(busy.key)) {
		t.Fatal("cap evicted a busy board")
	}
	residencyWantCounters(t, stores, whiteboardIdleSlotCap+1, whiteboardIdleSlotCap+1, extra-whiteboardIdleSlotCap, 0)
	// Queue a second admission behind the live first one. users counts the
	// waiter before it owns slot.mu, so neither is an idle eviction candidate.
	secondDone := make(chan struct{})
	var secondErr error
	go func() {
		defer close(secondDone)
		secondErr = stores.use(root, busy.key, nil, false, func(slot *whiteboardSlot) error {
			if slot.board == nil {
				return errors.New("racing admission lost board")
			}
			return nil
		})
	}()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "racing admission cleanup", secondDone)
	})
	wstestutil.Wait(t, "second admission reserved the busy slot", func() (bool, string) {
		stores.mu.Lock()
		defer stores.mu.Unlock()
		slot := stores.slots[stores.boardDirForKey(busy.key)]
		return slot != nil && slot.users == 2, fmt.Sprintf("slot=%p", slot)
	})
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "first admission completed", done)
	wstestutil.WaitSignal(t, "racing admission completed", secondDone)
	if err := errors.Join(heldErr, secondErr); err != nil {
		t.Fatal(err)
	}
	residencyWaitTrim(t, stores)
	residencyWantCounters(t, stores, whiteboardIdleSlotCap, whiteboardIdleSlotCap, extra+1-whiteboardIdleSlotCap, 0)
}

func TestWhiteboardResidencyCapacityRechecksStaleMRU(t *testing.T) {
	stores, root := newResidencyStores(t)
	first := nudgeTarget{"residency-stale-candidate", root}
	residencySeed(t, stores, first, `<wb:topic name="Work"><wb:log>oldest</wb:log></wb:topic>`)
	stores.mu.Lock()
	old := stores.slots[stores.boardDirForKey(first.key)]
	stores.mu.Unlock()
	// Pin the oldest board through the actual audit admission, then fill the
	// idle cap. Its release moves it behind every older idle candidate.
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	var pinErr error
	go func() {
		defer close(done)
		_, pinErr = stores.withHeldBoard(root, wsmailbox.ReplyID(first.key), false, func(b *wswhiteboard.BoardDB) (uint64, error) {
			close(entered)
			<-release
			return b.Revision(), nil
		})
	}()
	t.Cleanup(func() { once.Do(func() { close(release) }); wstestutil.WaitSignal(t, "audit pin cleanup", done) })
	wstestutil.WaitSignal(t, "audit pin admitted", entered)
	for i := range whiteboardIdleSlotCap {
		residencySeed(t, stores, nudgeTarget{fmt.Sprintf("residency-mru-%02d", i), root}, `<wb:topic name="Work"><wb:log>idle</wb:log></wb:topic>`)
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "audit pin released", done)
	if pinErr != nil {
		t.Fatal(pinErr)
	}
	// expireSlot must revalidate the candidate selected before the audit pin,
	// even if another trim already brought the count down to its limit.
	stores.expireSlot(stores.boardDirForKey(first.key), old, true)
	residencyWaitTrim(t, stores)
	if !stores.holdsDir(stores.boardDirForKey(first.key)) {
		t.Fatal("stale capacity candidate evicted the new MRU")
	}
	residencyWantCounters(t, stores, whiteboardIdleSlotCap, whiteboardIdleSlotCap, 1, 0)
}

func TestWhiteboardResidencyCallbackCreationAndReplacement(t *testing.T) {
	stores, root := newResidencyStores(t)
	target := nudgeTarget{"residency-callback", root}
	dir := stores.boardDirForKey(target.key)
	// Clone publication creates a board inside an admission that found none.
	residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
		if slot.board != nil {
			return errors.New("unexpected preexisting board")
		}
		board, err := wswhiteboard.CreateBoardDB(dir, &wswhiteboard.State{}, stores.options)
		if err != nil {
			return err
		}
		slot.board = board
		_, problems, committed, err := board.Apply(`<wb:topic name="Work"><wb:log>callback content</wb:log></wb:topic>`, wswhiteboard.Env{Now: nudgeNow}, nil)
		if err == nil && (len(problems) != 0 || !committed) {
			return fmt.Errorf("callback committed=%v problems=%v", committed, problems)
		}
		return err
	})
	residencyWantCounters(t, stores, 1, 1, 0, 0)
	before := stores.recoverySnapshot(root, target.key)
	version := stores.AuditVersion(root, wsmailbox.ReplyID(target.key))
	var check nudgeBoardCheck
	residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
		check = stores.stampNudgeCheck(target, slot)
		if err := slot.board.Close(); err != nil {
			return err
		}
		board, err := wswhiteboard.OpenBoardDB(dir, nil, stores.options)
		if err == nil {
			slot.board = board
		}
		return err
	})
	after := stores.recoverySnapshot(root, target.key)
	if !before.known || !after.known || after.revision != before.revision || after.mutatedAtSeq <= before.storeChangeSeq || after.hygiene <= before.hygiene {
		t.Fatalf("callback replacement lost publication fence: before=%+v after=%+v", before, after)
	}
	residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
		if check.matches(slot) {
			t.Fatal("old check accepted a callback replacement with the same revision")
		}
		return nil
	})
	if next := stores.AuditVersion(root, wsmailbox.ReplyID(target.key)); version == "" || next == version {
		t.Fatal("audit instance fingerprint survived callback replacement")
	}
	residencyWantCounters(t, stores, 1, 0, 0, 0)
}

func TestWhiteboardResidencyCloseDrainsAdmissionAndRejectsWaiter(t *testing.T) {
	stores, root := newResidencyStores(t)
	target := nudgeTarget{"residency-close-race", root}
	residencySeed(t, stores, target, `<wb:topic name="Work"><wb:log>drain</wb:log></wb:topic>`)
	entered, release, firstDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	var firstErr, secondErr, closeErr error
	go func() {
		defer close(firstDone)
		firstErr = stores.use(root, target.key, nil, false, func(*whiteboardSlot) error { close(entered); <-release; return nil })
	}()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "draining holder cleanup", firstDone)
	})
	wstestutil.WaitSignal(t, "draining holder admitted", entered)
	secondDone := make(chan struct{})
	secondCalled := false
	go func() {
		defer close(secondDone)
		secondErr = stores.use(root, target.key, nil, false, func(*whiteboardSlot) error { secondCalled = true; return nil })
	}()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "draining waiter cleanup", secondDone)
	})
	wstestutil.Wait(t, "waiter reserved before Close", func() (bool, string) {
		stores.mu.Lock()
		defer stores.mu.Unlock()
		slot := stores.slots[stores.boardDirForKey(target.key)]
		return slot != nil && slot.users == 2, fmt.Sprintf("slot=%p", slot)
	})
	closed := make(chan struct{})
	go func() { defer close(closed); closeErr = stores.Close() }()
	t.Cleanup(func() { once.Do(func() { close(release) }); wstestutil.WaitSignal(t, "Close cleanup", closed) })
	wstestutil.Wait(t, "Close refused new admissions", func() (bool, string) { return stores.isClosed(), "waiting for drain publication" })
	if err := stores.use(root, target.key, nil, false, func(*whiteboardSlot) error { t.Error("post-Close callback ran"); return nil }); !errors.Is(err, errWhiteboardDraining) {
		t.Fatalf("post-Close admission: %v", err)
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "admitted use finished", firstDone)
	wstestutil.WaitSignal(t, "queued admission refused", secondDone)
	wstestutil.WaitSignal(t, "Close released SQLite", closed)
	if err := errors.Join(firstErr, closeErr); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(secondErr, errWhiteboardDraining) || secondCalled {
		t.Fatalf("queued admission called=%v err=%v", secondCalled, secondErr)
	}
	residencyWantCounters(t, stores, 0, 0, 0, 0)
}

func TestWhiteboardResidencyStagedReplayPrecedesReopenedReader(t *testing.T) {
	f := newParallelStagedStore(t, "alpha")
	target := nudgeTarget{f.key, f.root}
	f.accepted(t, "approve topic", f.stamp("alpha", true))
	residencyExpire(t, f.boards, target)
	residencyWantCounters(t, f.boards, 0, 0, 1, 0)
	residencyUse(t, f.boards, target, func(slot *whiteboardSlot) error {
		if _, ok := slot.board.RubberStampQuotes()["alpha"]; !ok {
			return errors.New("reopened reader ran before accepted staged replay")
		}
		return nil
	})
	residencyWantCounters(t, f.boards, 1, 0, 1, 1)
	if f.pages.Load() != 1 || f.nudges.Load() != 0 {
		t.Fatalf("replay pages=%d nudges=%d", f.pages.Load(), f.nudges.Load())
	}
	residencyUse(t, f.boards, target, func(*whiteboardSlot) error { return nil })
	if f.pages.Load() != 1 {
		t.Fatal("unchanged reader repeated staged replay")
	}
}

func TestWhiteboardResidencyMigrationCopyAndDiscardPublishGauges(t *testing.T) {
	n, targets := newResidencyNudges(t, 2)
	source, destination := targets[0], targets[1]
	residencySeed(t, n.stores, source, residencyAskTopic)
	migration := NewSessionMigrationStores(SessionMigrationStoresOptions{
		DashboardDir: n.dir, Boards: n.stores, CacheHome: n.cache, SessionRecords: n.records,
	})
	src := wsagent.MigrationSessionRef{Root: source.root, WSKey: source.key, ReplyID: wsmailbox.ReplyID(source.key)}
	dst := wsagent.MigrationSessionRef{Root: destination.root, WSKey: destination.key, ReplyID: wsmailbox.ReplyID(destination.key)}
	if err := migration.CopyWhiteboard(context.Background(), src, dst); err != nil {
		t.Fatal(err)
	}
	if copied := n.stores.recoverySnapshot(destination.root, destination.key); !copied.known || copied.mutatedAtSeq == 0 {
		t.Fatalf("clone callback did not publish recovery evidence: %+v", copied)
	}
	if got := residencySource(n.stores).Counters()["whiteboard_open"]; got != 2 {
		t.Fatalf("open after copy=%d want=2", got)
	}
	residencyExpire(t, n.stores, destination)
	before := n.stores.recoverySnapshot(destination.root, destination.key)
	if err := migration.DiscardDestination(context.Background(), dst); err != nil {
		t.Fatal(err)
	}
	after := n.stores.recoverySnapshot(destination.root, destination.key)
	if after.known || after.storeChangeSeq <= before.storeChangeSeq {
		t.Fatalf("migration discard retained recovery state: before=%+v after=%+v", before, after)
	}
	residencyWantCounters(t, n.stores, 1, 1, 1, 0)
	if !n.stores.peekHeld(source.root, source.key, func(*wswhiteboard.BoardDB) {}) {
		t.Fatal("discarding destination detached the source board")
	}
}
