package mcp

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// stagedStoreFixture is a whiteboard session with its inbox, a store-write
// fault switch, and counts of both board callbacks.
type stagedStoreFixture struct {
	*whiteboardFixture
	boards        *WhiteboardStores
	reply, inbox  string
	token         string // the board incarnation new actions target
	fail          atomic.Bool
	pages, nudges atomic.Int32
	sent          int
}

// newStagedStoreFixture opens a board with topics, or none without any.
func newStagedStoreFixture(t *testing.T, base *whiteboardFixture, topics ...string) *stagedStoreFixture {
	t.Helper()
	f := &stagedStoreFixture{whiteboardFixture: base, boards: base.s.sessions.boards, reply: base.replyID(), token: "none"}
	f.inbox = f.boards.stagedInboxDir(f.reply)
	f.boards.options.Fault = func(stage string) error {
		if f.fail.Load() && stage == "transaction-begin" {
			return errors.New("write refused")
		}
		return nil
	}
	if len(topics) > 0 {
		seed := ""
		for _, topic := range topics {
			seed += `<wb:topic name="` + topic + `"><wb:log>Start</wb:log></wb:topic>`
		}
		f.update(t, seed)
		f.withBoard(t, func(board *wswhiteboard.BoardDB) { f.token = board.State().LoadedAt })
	}
	f.boards.SetChanged(func(string, string) { f.nudges.Add(1) })
	f.boards.SetStagedChanged(func(replyID string) {
		if replyID != f.reply {
			t.Errorf("page of %q changed, want %q", replyID, f.reply)
		}
		// The hook runs outside the board lock, so a reader may use it.
		f.boards.peekHeldByReplyID(replyID, func(*wswhiteboard.BoardDB) {})
		f.pages.Add(1)
	})
	return f
}

func newParallelStagedStore(t *testing.T, topics ...string) *stagedStoreFixture {
	t.Helper()
	return newStagedStoreFixture(t, newParallelWhiteboardFixture(t), topics...)
}

// withBoard is one ordinary board use; it opens the board when none is held.
func (f *stagedStoreFixture) withBoard(t *testing.T, read func(*wswhiteboard.BoardDB)) {
	t.Helper()
	err := f.boards.use(f.root, f.key, nil, true, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return errors.New("no board")
		}
		read(slot.board)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// want checks the standing quotes the lead sees and the topics still stored.
func (f *stagedStoreFixture) want(t *testing.T, step string, quotes map[string]string, stored ...string) {
	t.Helper()
	f.withBoard(t, func(board *wswhiteboard.BoardDB) {
		if got := board.RubberStampQuotes(); !maps.Equal(got, quotes) {
			t.Fatalf("%s: quotes %q, want %q", step, got, quotes)
		}
		if got := board.RubberStampTopics(); !slices.Equal(got, stored) {
			t.Fatalf("%s: stored topics %q, want %q", step, got, stored)
		}
	})
}

func (f *stagedStoreFixture) wantFailures(t *testing.T, step string, want ...wsinbox.StagedActionFailure) {
	t.Helper()
	if got := f.boards.StagedFailures(f.reply); !slices.Equal(got, want) {
		t.Fatalf("%s: failures %+v, want %+v", step, got, want)
	}
}

func (f *stagedStoreFixture) stamp(topic string, on bool) wsinbox.StagedAction {
	return wsinbox.StagedAction{Kind: wsinbox.ActionTopicRubberStamp, Topic: topic, On: &on, Incarnation: f.token}
}

// send puts one message into the inbox, each newer than the last.
func (f *stagedStoreFixture) send(t *testing.T, entry wsinbox.Entry) {
	t.Helper()
	f.sent++
	if _, _, err := wsinbox.Send(f.inbox, entry, time.Now().Add(time.Duration(f.sent)*time.Second)); err != nil {
		t.Fatal(err)
	}
}

// claim sends a message and takes it as its deliverer would.
func (f *stagedStoreFixture) claim(t *testing.T, text string, actions ...wsinbox.StagedAction) wsinbox.Record {
	t.Helper()
	f.send(t, wsinbox.Entry{Parts: []string{text}, StagedActions: actions})
	records, err := wsinbox.Drain(f.inbox)
	if err != nil || len(records) != 1 {
		t.Fatalf("claimed %d records, err %v", len(records), err)
	}
	return records[0]
}

// prepared claims a message, journals its actions and returns its entry ID.
func (f *stagedStoreFixture) prepared(t *testing.T, text string, actions ...wsinbox.StagedAction) string {
	t.Helper()
	record := f.claim(t, text, actions...)
	if err := wsinbox.PrepareStagedActions(f.inbox, []wsinbox.Record{record}); err != nil {
		t.Fatal(err)
	}
	return record.ID()
}

// accepted leaves what a crash between the acceptance and its replay leaves.
func (f *stagedStoreFixture) accepted(t *testing.T, text string, actions ...wsinbox.StagedAction) string {
	t.Helper()
	id := f.prepared(t, text, actions...)
	if err := wsinbox.AcceptStagedActions(f.inbox, []string{id}); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *stagedStoreFixture) deliver(t *testing.T, ids ...string) {
	t.Helper()
	if err := f.boards.DeliverStagedActions(f.reply, ids, nil); err != nil {
		t.Fatal(err)
	}
}

// evict closes the idle board at a known point instead of waiting for a timer.
func (f *stagedStoreFixture) evict(t *testing.T) {
	t.Helper()
	dir := f.boards.boardDirForReplyID(f.reply)
	f.boards.mu.Lock()
	slot := f.boards.slots[dir]
	if slot == nil {
		f.boards.mu.Unlock()
		t.Fatal("no board is held")
	}
	slot.timer.Stop()
	slot.due = time.Time{}
	f.boards.mu.Unlock()
	f.boards.expire(dir, slot)
	if f.boards.holdsDir(dir) {
		t.Fatal("the board is still held")
	}
}

// displace moves path aside and calls block to put something there that no
// reader takes for the original.
func displace(t *testing.T, path string, block func(path string) error) (restore func()) {
	t.Helper()
	if err := os.Rename(path, path+".aside"); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := block(path); err != nil {
		t.Fatal(err)
	}
	wsinbox.InvalidateNames()
	return func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".aside", path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		wsinbox.InvalidateNames()
	}
}

func (f *stagedStoreFixture) journalDir() string { return filepath.Join(f.inbox, "staged-pending") }

func (f *stagedStoreFixture) breakJournal(t *testing.T) (repair func()) {
	t.Helper()
	if err := os.MkdirAll(f.inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	return displace(t, f.journalDir(), func(path string) error { return os.WriteFile(path, nil, 0o600) })
}

func (f *stagedStoreFixture) breakBoard(t *testing.T) (repair func()) {
	t.Helper()
	f.evict(t)
	path := filepath.Join(f.boards.boardDirForReplyID(f.reply), ".board.sqlite")
	return displace(t, path, func(path string) error { return os.Mkdir(path, 0o755) })
}

func refusedStamp(id, topic, reason string) wsinbox.StagedActionFailure {
	return wsinbox.StagedActionFailure{EntryID: id, Topic: topic, On: true, Reason: reason}
}

func waitingOff(id, topic string) wsinbox.StagedActionFailure {
	return wsinbox.StagedActionFailure{EntryID: id, Topic: topic, Reason: "store", Retrying: true}
}

func TestWhiteboardStagedDeliveryAppliesOnce(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha")
	revision := f.boards.Revision(f.root, f.key)
	id := f.prepared(t, "ship it", f.stamp("alpha", true))
	f.deliver(t)
	f.want(t, "prepared only", nil)

	for _, step := range []string{"accepted", "accepted again"} {
		f.deliver(t, id)
		f.want(t, step, map[string]string{"alpha": "ship it"}, "alpha")
	}
	if pages := f.pages.Load(); pages != 1 {
		t.Fatalf("the ON woke the page %d times", pages)
	}
	f.deliver(t, f.prepared(t, "stop", f.stamp("alpha", false)))
	f.deliver(t)
	f.want(t, "revoked", nil)
	f.wantFailures(t, "revoked")
	if pages, nudges := f.pages.Load(), f.nudges.Load(); pages != 2 || nudges != 0 {
		t.Fatalf("%d page wakes and %d agent nudges, want 2 and 0", pages, nudges)
	}
	if got := f.boards.Revision(f.root, f.key); got != revision {
		t.Fatalf("board revision moved from %d to %d", revision, got)
	}
}

func TestWhiteboardStagedRejectsMalformedSession(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t)
	for _, reply := range []string{"", "..", "a/b"} {
		if err := f.boards.DeliverStagedActions(reply, nil, nil); err == nil {
			t.Errorf("reply ID %q was taken", reply)
		}
	}
}

// Whoever opens the board first already sees an accepted OFF, stored or not.
func TestWhiteboardStagedColdOpenRevokesFirst(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]bool{"stored": false, "write fails": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newParallelStagedStore(t, "alpha")
			f.deliver(t, f.prepared(t, "ship it", f.stamp("alpha", true)))
			id := f.accepted(t, "stop", f.stamp("alpha", false))
			f.evict(t)
			f.pages.Store(0)
			f.fail.Store(fail)
			if fail {
				f.want(t, "cold open", nil, "alpha")
				f.wantFailures(t, "cold open", waitingOff(id, "alpha"))
				f.evict(t)
				f.want(t, "second cold open", nil, "alpha")
				f.fail.Store(false)
				f.deliver(t)
			}
			f.want(t, "settled", nil)
			f.wantFailures(t, "settled")
			if f.pages.Load() == 0 || f.nudges.Load() != 0 {
				t.Fatalf("%d page wakes, %d agent nudges", f.pages.Load(), f.nudges.Load())
			}
		})
	}
}

// An old accepted ON never runs ahead of the delivery that opened the board.
func TestWhiteboardStagedColdBatchSupersedes(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha")
	old := f.accepted(t, "ship it", f.stamp("alpha", true))
	f.evict(t)
	f.deliver(t, f.prepared(t, "stop", f.stamp("alpha", false)))
	f.want(t, "after the batch", nil)
	f.wantFailures(t, "after the batch", refusedStamp(old, "alpha", "superseded"))
	if pages := f.pages.Load(); pages != 1 {
		t.Fatalf("one replay woke the page %d times", pages)
	}
}

func TestWhiteboardStagedUnavailableBoard(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha", "beta")
	f.deliver(t, f.prepared(t, "ship it", f.stamp("alpha", true)))
	repair := f.breakBoard(t)
	f.pages.Store(0)
	id := f.prepared(t, "swap", f.stamp("alpha", false), f.stamp("beta", true))
	if err := f.boards.DeliverStagedActions(f.reply, []string{id}, nil); err == nil {
		t.Fatal("an unreadable board reported success")
	}
	f.wantFailures(t, "unreadable board", waitingOff(id, "alpha"), refusedStamp(id, "beta", "store"))
	if err := f.boards.DeliverStagedActions(f.reply, nil, nil); err == nil {
		t.Fatal("the retry reported success")
	}
	if pages := f.pages.Load(); pages != 1 {
		t.Fatalf("an unchanged failure woke the page: %d wakes", pages)
	}
	repair()
	f.want(t, "repaired", nil)
	f.wantFailures(t, "repaired", refusedStamp(id, "beta", "store"))
	f.deliver(t, f.prepared(t, "again", f.stamp("beta", true)))
	f.want(t, "later ON", map[string]string{"beta": "again"}, "beta")
	f.wantFailures(t, "later ON")
}

func TestWhiteboardStagedMissingBoard(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t)
	id := f.prepared(t, "ship it", f.stamp("alpha", true), f.stamp("beta", false))
	f.deliver(t, id)
	missingOff := refusedStamp(id, "beta", "missing")
	missingOff.On = false
	f.wantFailures(t, "no board", refusedStamp(id, "alpha", "missing"), missingOff)
	if wsinbox.HasStagedActions(f.inbox) || f.boards.staged.needsRetry(f.reply) {
		t.Fatal("actions for no board are still waiting")
	}
}

// Actions without a marker: the ON is reported, the OFF revokes at once and is
// held until the journal takes it.
func TestWhiteboardStagedUnpreparedIsKept(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha", "beta")
	f.deliver(t, f.prepared(t, "ship it", f.stamp("alpha", true)))
	on := f.claim(t, "more", f.stamp("beta", true))
	off := f.claim(t, "stop", f.stamp("alpha", false))
	repair := f.breakJournal(t)
	unprepared, err := wsinbox.PrepareStagedActionsWithFallback(f.inbox, []wsinbox.Record{on, off})
	if err == nil || len(unprepared) != 2 {
		t.Fatalf("prepared on a broken journal: %d deliveries, err %v", len(unprepared), err)
	}
	f.fail.Store(true)
	if err := f.boards.DeliverStagedActions(f.reply, nil, unprepared); !errors.Is(err, errStagedPending) {
		t.Fatalf("first delivery: err %v", err)
	}
	failures := []wsinbox.StagedActionFailure{refusedStamp(on.ID(), "beta", "store"), waitingOff(off.ID(), "alpha")}
	f.want(t, "revoked in memory", nil, "alpha")
	f.wantFailures(t, "revoked in memory", failures...)

	// Neither the slot's end nor the session's drop loses the held OFF.
	f.evict(t)
	f.boards.staged.forget(f.reply)
	f.want(t, "reopened", nil, "alpha")
	f.wantFailures(t, "reopened", failures...)
	if err := f.boards.DeliverStagedActions(f.reply, nil, nil); !errors.Is(err, errStagedPending) {
		t.Fatalf("next pass: err %v", err)
	}

	repair()
	f.fail.Store(false)
	f.deliver(t)
	f.want(t, "stored", nil)
	f.wantFailures(t, "stored", failures[0])
	if f.boards.staged.needsRetry(f.reply) || wsinbox.HasStagedActions(f.inbox) {
		t.Fatal("work is left after the retry")
	}
}

func TestWhiteboardStagedMemoryIsBounded(t *testing.T) {
	t.Parallel()
	var table stagedInboxes
	fill := func(reply string, failures int) *stagedInbox {
		in := table.acquire(reply)
		defer table.release(reply, in)
		var reported []wsinbox.StagedActionFailure
		for i := range failures {
			reported = append(reported, refusedStamp(fmt.Sprintf("entry-%02d", i), "alpha", "store"))
		}
		if table.record(in, reported, nil, true) != (failures > 0) || table.record(in, reported, nil, true) {
			t.Fatalf("%s: a repeated outcome counts as a change", reply)
		}
		return in
	}
	fill("idle", 0)
	if len(table.byID) != 0 {
		t.Fatal("a session with nothing to show is kept")
	}
	held := fill("held", 1)
	table.mu.Lock()
	held.pending = true
	table.mu.Unlock()
	for i := range stagedInboxesMax + 10 {
		fill(fmt.Sprintf("session-%03d", i), stagedFailuresMax+4)
	}
	if n := len(table.byID); n != stagedInboxesMax || table.byID["held"] != held {
		t.Fatalf("%d sessions are kept, pending one kept: %v", n, table.byID["held"] == held)
	}
	last := table.failures(fmt.Sprintf("session-%03d", stagedInboxesMax+9))
	if len(last) != stagedFailuresMax || last[0].EntryID != "entry-04" {
		t.Fatalf("kept failures %+v", last)
	}
	table.forget("held")
	if table.byID["held"] != held {
		t.Fatal("a pending session was forgotten")
	}
}

// A send that is being admitted holds the incarnation gate. Deliveries and
// board uses queue behind it and finish once it ends.
func TestWhiteboardStagedWaitsForAdmittedSend(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha")
	id := f.prepared(t, "ship it", f.stamp("alpha", true))
	dir := f.boards.boardDirForReplyID(f.reply)
	unlock, ok := wswhiteboard.LockBoardIncarnation(dir, f.token)
	if !ok {
		t.Fatal("the board admits no send")
	}
	f.boards.mu.Lock()
	slot := f.boards.slots[dir]
	f.boards.mu.Unlock()
	delivered := make(chan error, 2)
	deliver := func() { delivered <- f.boards.DeliverStagedActions(f.reply, []string{id}, nil) }
	go deliver()
	wstestutil.Wait(t, "the delivery to hold the board's admission", func() (bool, string) {
		if slot.mu.TryLock() {
			slot.mu.Unlock()
			return false, "admission is free"
		}
		return true, ""
	})
	go deliver()
	// What the page and the sender read in the meantime waits for neither.
	f.wantFailures(t, "during the send")
	if len(delivered) != 0 {
		t.Fatal("a delivery passed the admitted send")
	}
	unlock()
	for range cap(delivered) {
		if err, ok := wstestutil.WaitSignalOr(t, "a delivery to finish", nil, delivered); !ok || err != nil {
			t.Fatalf("delivery: %v", err)
		}
	}
	f.want(t, "after the send", map[string]string{"alpha": "ship it"}, "alpha")
}

// A delivery that meets closing stores leaves its work for the next daemon.
func TestWhiteboardStagedClosingStores(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		deliver func(*testing.T, *stagedStoreFixture) error
		quotes  map[string]string
		stored  []string
	}{
		"prepared ON": {func(t *testing.T, f *stagedStoreFixture) error {
			id := f.prepared(t, "ship it", f.stamp("beta", true))
			f.closeBoards(t)
			return f.boards.DeliverStagedActions(f.reply, []string{id}, nil)
		}, map[string]string{"alpha": "first", "beta": "ship it"}, []string{"alpha", "beta"}},
		"unprepared OFF": {func(t *testing.T, f *stagedStoreFixture) error {
			record := f.claim(t, "stop", f.stamp("alpha", false))
			f.closeBoards(t)
			return f.boards.DeliverStagedActions(f.reply, nil, []wsinbox.StagedDelivery{record.Entry.StagedDelivery(record.ID())})
		}, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newParallelStagedStore(t, "alpha", "beta")
			f.deliver(t, f.prepared(t, "first", f.stamp("alpha", true)))
			if err := tc.deliver(t, f); !errors.Is(err, errWhiteboardDraining) {
				t.Fatalf("err %v", err)
			}
			if !wsinbox.HasStagedActions(f.inbox) {
				t.Fatal("no accepted marker is left")
			}
			next := NewWhiteboardStores(f.boards.dashboardDir, nil)
			t.Cleanup(func() {
				if err := next.Close(); err != nil {
					t.Error(err)
				}
			})
			f.boards = next
			f.want(t, "next daemon", tc.quotes, tc.stored...)
		})
	}
}

func (f *stagedStoreFixture) closeBoards(t *testing.T) {
	t.Helper()
	if err := f.boards.Close(); err != nil {
		t.Fatal(err)
	}
}

func (f *stagedStoreFixture) acceptedPath(id string) string {
	return filepath.Join(f.journalDir(), "accepted", id+".json")
}

// wantSettled checks that neither the journal nor memory holds anything more.
func (f *stagedStoreFixture) wantSettled(t *testing.T) {
	t.Helper()
	f.boards.staged.mu.Lock()
	kept := len(f.boards.staged.byID)
	f.boards.staged.mu.Unlock()
	if kept != 0 || wsinbox.HasStagedActions(f.inbox) {
		t.Fatalf("%d sessions are kept, journal waits: %v", kept, wsinbox.HasStagedActions(f.inbox))
	}
}

// wantUsable writes and reads the board, whose index and query headers must mark
// just the topics with a quote the lead sees.
func (f *stagedStoreFixture) wantUsable(t *testing.T, step string) {
	t.Helper()
	f.update(t, `<wb:topic name="alpha"><wb:log>`+step+`</wb:log></wb:topic>`)
	var quotes map[string]string
	f.withBoard(t, func(board *wswhiteboard.BoardDB) { quotes = board.RubberStampQuotes() })
	wantStampParity(t, f.whiteboardFixture, step, quotes, "alpha", "beta")
}

// drain is an inbox pass of a session without a runner.
func (f *stagedStoreFixture) drain(t *testing.T) {
	t.Helper()
	if out, isError := directDrain(t, f.s, f.key, nil); isError {
		t.Fatalf("drain: %s", out)
	}
}

// Nobody can tell what an unreadable marker asked for, so the lead sees no
// stamp until it is read. The page keeps what is stored, and nothing is lost.
func TestWhiteboardStagedUnreadableMarker(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		on     bool
		quotes map[string]string
		stored []string
	}{
		"OFF": {false, map[string]string{"beta": "ship it"}, []string{"beta"}},
		"ON":  {true, map[string]string{"alpha": "newer", "beta": "ship it"}, []string{"alpha", "beta"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newParallelStagedStore(t, "alpha", "beta")
			f.deliver(t, f.prepared(t, "ship it", f.stamp("alpha", true), f.stamp("beta", true)))
			f.wantUsable(t, "before")
			id := f.accepted(t, "newer", f.stamp("alpha", tc.on))
			repair := displace(t, f.acceptedPath(id), func(path string) error {
				if err := os.Symlink(path, path); err != nil {
					t.Skipf("no symbolic links: %v", err)
				}
				return nil
			})
			f.pages.Store(0)
			for _, step := range []string{"cold open", "second cold open"} {
				f.evict(t)
				// The query itself opens the board onto the unreadable marker.
				wantStampParity(t, f.whiteboardFixture, step, nil, "alpha", "beta")
				f.want(t, step, nil, "alpha", "beta")
				f.wantUsable(t, step)
				f.drain(t)
				f.want(t, step+", next pass", nil, "alpha", "beta")
				f.wantFailures(t, step)
			}
			if pages := f.pages.Load(); pages != 0 {
				t.Fatalf("the mask woke the page %d times", pages)
			}
			repair()
			f.drain(t)
			f.want(t, "repaired", tc.quotes, tc.stored...)
			f.wantUsable(t, "repaired")
			f.wantFailures(t, "repaired")
			f.wantSettled(t)
		})
	}
}

// A marker that lost its content never becomes readable. It stops mattering
// once every stamp it may have revoked was set again or is off.
func TestWhiteboardStagedCorruptMarker(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha", "beta")
	f.deliver(t, f.prepared(t, "ship it", f.stamp("alpha", true), f.stamp("beta", true)))
	id := f.accepted(t, "stop", f.stamp("alpha", false))
	if err := os.WriteFile(f.acceptedPath(id), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.evict(t)
	f.want(t, "cold open", nil, "alpha", "beta")
	f.wantUsable(t, "cold open")
	f.deliver(t, f.prepared(t, "again", f.stamp("alpha", true)))
	f.want(t, "one set again", nil, "alpha", "beta")
	f.deliver(t, f.prepared(t, "stop", f.stamp("beta", false)))
	f.want(t, "other one off", map[string]string{"alpha": "again"}, "alpha")
	f.wantUsable(t, "other one off")
	f.wantFailures(t, "other one off")
	f.wantSettled(t)
}

// A board that cannot store a known OFF withholds that topic alone.
func TestWhiteboardStagedFailedWriteKeepsOthers(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha", "beta")
	f.deliver(t, f.prepared(t, "ship it", f.stamp("alpha", true), f.stamp("beta", true)))
	wantStampParity(t, f.whiteboardFixture, "committed", map[string]string{"alpha": "ship it", "beta": "ship it"}, "alpha", "beta")
	id := f.accepted(t, "stop", f.stamp("alpha", false))
	f.evict(t)
	f.fail.Store(true)
	// The query itself opens the board and meets the failed write.
	wantStampParity(t, f.whiteboardFixture, "write fails", map[string]string{"beta": "ship it"}, "alpha", "beta")
	f.want(t, "write fails", map[string]string{"beta": "ship it"}, "alpha", "beta")
	f.wantFailures(t, "write fails", waitingOff(id, "alpha"))
	f.fail.Store(false)
	f.deliver(t)
	f.want(t, "stored", map[string]string{"beta": "ship it"}, "beta")
	wantStampParity(t, f.whiteboardFixture, "stored", map[string]string{"beta": "ship it"}, "alpha", "beta")
	f.wantSettled(t)
}

// A delivered entry whose marker cannot be moved is accepted by a later inbox
// pass, once, without anyone naming it again.
func TestWhiteboardStagedRetriesAcceptance(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha", "beta")
	f.deliver(t, f.prepared(t, "ship it", f.stamp("alpha", true)))
	id := f.prepared(t, "swap", f.stamp("alpha", false), f.stamp("beta", true))
	blocked := f.acceptedPath(id)
	if err := os.MkdirAll(filepath.Join(blocked, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.pages.Store(0)
	if err := f.boards.DeliverStagedActions(f.reply, []string{id}, nil); err == nil {
		t.Fatal("a marker that did not move reported success")
	}
	f.want(t, "not accepted", nil, "alpha")

	// Neither the slot's end nor the session's drop loses the entry.
	f.evict(t)
	f.boards.staged.forget(f.reply)
	f.want(t, "reopened", nil, "alpha")
	f.wantUsable(t, "reopened")
	f.drain(t)
	f.want(t, "next pass", nil, "alpha")
	if pages := f.pages.Load(); pages != 0 {
		t.Fatalf("the page woke %d times before anything changed", pages)
	}

	if err := os.RemoveAll(blocked); err != nil {
		t.Fatal(err)
	}
	wsinbox.InvalidateNames()
	f.drain(t)
	f.want(t, "accepted", map[string]string{"beta": "swap"}, "beta")
	if pages := f.pages.Load(); pages != 1 {
		t.Fatalf("the acceptance woke the page %d times", pages)
	}
	f.wantSettled(t)

	f.deliver(t, f.prepared(t, "again", f.stamp("alpha", true)))
	f.drain(t)
	f.deliver(t, id)
	f.want(t, "delivered twice", map[string]string{"alpha": "again", "beta": "swap"}, "alpha", "beta")
}

// The page shows which topics are on, not the words that set them.
func TestWhiteboardStagedNewQuoteKeepsPage(t *testing.T) {
	t.Parallel()
	f := newParallelStagedStore(t, "alpha")
	for _, quote := range []string{"ship it", "still fine"} {
		f.deliver(t, f.prepared(t, quote, f.stamp("alpha", true)))
		f.want(t, quote, map[string]string{"alpha": quote}, "alpha")
	}
	if pages := f.pages.Load(); pages != 1 {
		t.Fatalf("the page woke %d times", pages)
	}
}
