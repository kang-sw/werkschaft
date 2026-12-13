package wsagent

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestPerCallHostedAppendRetry(t *testing.T) {
	t.Parallel()
	for _, committed := range []int{0, 1} {
		t.Run(fmt.Sprintf("committed-%d", committed), func(t *testing.T) {
			w := perCallHostedWriter(t)
			tracker := batchTracker{epoch: "retry", callIDs: true}
			w.apply(wslive.Event{Kind: wslive.KindTurnStart, At: 50})
			for _, id := range []string{"first", "second", "sibling"} {
				perCallHostedApply(t, w, tracker.addCall("batch", id, "Read", id, 1, 100))
			}
			usage := wslive.TokenUsage{Input: 12, Output: 8, CacheRead: 20, CacheWrite: 3}
			perCallHostedApply(t, w, tracker.setUsage("batch", &usage))

			// Reduce both completions in one intake so a partial append can
			// commit the first entry and fail the second.
			tracker.endCall("first", false, 2, 200)
			completed := tracker.endCall("second", false, 3, 210)
			attempts := 0
			owned := false
			w.owner = func() (func(), bool) {
				owned = true
				return func() { owned = false }, true
			}
			w.appendRing = func(dir string, entries []wslive.RingEntry) (int, error) {
				if !owned {
					t.Error("retry escaped owner fence")
				}
				attempts++
				if attempts == 1 {
					n, err := wslive.AppendRingN(dir, entries[:committed])
					if err != nil {
						return n, err
					}
					return n, errors.New("injected append failure")
				}
				return wslive.AppendRingN(dir, entries)
			}
			perCallHostedApply(t, w, completed)
			if got := len(perCallHostedRing(t, w)); got != committed || !w.ringDirty {
				t.Fatalf("failed append: persisted=%d fence=%v", got, w.ringDirty)
			}
			// Redelivery produces no new ring entries; it must neither lose
			// the queued suffix nor duplicate the committed prefix.
			perCallHostedApply(t, w, completed)
			perCallHostedApply(t, w, tracker.endCall("sibling", false, 4, 300))
			perCallHostedApply(t, w, completed)
			w.apply(wslive.Event{Kind: wslive.KindTurnEnd, At: 400})
			records := perCallHostedRing(t, w)
			var ids []string
			var total wslive.TokenUsage
			usageEntries := 0
			for _, record := range records {
				if record.Tools == nil {
					continue
				}
				ids = append(ids, record.Tools.Batches[0].CallArgs[0].ID)
				if u := record.Tools.Usage; u != nil {
					usageEntries++
					total.Input += u.Input
					total.Output += u.Output
					total.CacheRead += u.CacheRead
					total.CacheWrite += u.CacheWrite
				}
			}
			if !reflect.DeepEqual(ids, []string{"first", "second", "sibling"}) || total != usage || usageEntries != 1 {
				t.Fatalf("retry lost/duplicated/reordered calls or usage: ids=%v usage=%+v entries=%d", ids, total, usageEntries)
			}

			// Only retained identities seed a restart. Quiet replay and a live
			// redelivery of those identities must never repeat its prefix.
			restarted := newLiveWriter(w.dir, "hosted-key", "codex", w.now, w.log)
			t.Cleanup(restarted.stopStreamTimer)
			restarted.applyQuiet(wslive.Event{Kind: wslive.KindTurnStart, At: 50})
			for _, event := range completed {
				restarted.applyQuiet(*event.Live)
			}
			perCallHostedApply(t, restarted, completed)
			if got := perCallHostedRing(t, restarted); len(got) != len(records) {
				t.Fatalf("restart/quiet replay duplicated retained calls: %+v", got)
			}
		})
	}
}

func TestPerCallHostedRetryOwnerFailureAndCap(t *testing.T) {
	t.Parallel()
	w := perCallHostedWriter(t)
	var log strings.Builder
	w.log = &log
	w.owner = func() (func(), bool) { return nil, false }
	entries := []wslive.RingEntry{{Kind: wslive.RingMail, Text: "best effort"}}
	for i := 0; i < 258; i++ {
		entries = append(entries, wslive.RingEntry{Kind: wslive.RingTools, Text: fmt.Sprint(i)})
	}
	w.write(wslive.Result{Ring: entries}, nil, "test", true)
	if w.ringDirty || len(w.unwritten) != 256 || w.unwritten[0].Text != "2" || !strings.Contains(log.String(), "ring retry dropped: 2") {
		t.Fatalf("owner failure/cap: fence=%v pending=%d log=%s", w.ringDirty, len(w.unwritten), log.String())
	}
	w.owner = func() (func(), bool) { return func() {}, true }
	var got []wslive.RingEntry
	w.appendRing = func(_ string, entries []wslive.RingEntry) (int, error) {
		got = append(got, entries...)
		return len(entries), nil
	}
	w.write(wslive.Result{Ring: []wslive.RingEntry{{Kind: wslive.RingMail, Text: "next"}}}, nil, "test", true)
	if len(got) != 257 || got[0].Text != "2" || got[256].Text != "next" || len(w.unwritten) != 0 || !w.ringDirty {
		t.Fatalf("owner retry failed: entries=%d pending=%d fence=%v", len(got), len(w.unwritten), w.ringDirty)
	}
}

func TestPerCallHostedReducedCompletionPrecedesExternalAppend(t *testing.T) {
	t.Parallel()
	w := perCallHostedWriter(t)
	tracker := batchTracker{epoch: "order", callIDs: true}
	perCallHostedApply(t, w, tracker.addCall("batch", "completed", "Read", "a.go", 0, 100))
	entered, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(resume) }) }
	w.appendRing = func(dir string, entries []wslive.RingEntry) (int, error) {
		close(entered) // The reducer already emitted the completion.
		<-resume
		return wslive.AppendRingN(dir, entries)
	}
	go func() {
		defer close(done)
		for _, ev := range tracker.endCall("completed", false, 0, 200) {
			w.apply(*ev.Live)
		}
	}()
	t.Cleanup(func() { unblock(); <-done })
	wstestutil.WaitSignal(t, "reduced completion before ring append", entered)

	// Prove the paused writer actually owns the shared fence. This is a
	// deterministic negative assertion, with no scheduler observation window.
	order, release := wslive.RetainRingOrder(wslive.RingDir(w.dir))
	locked := order.TryLock()
	if locked {
		order.Unlock()
	}
	release()
	if locked {
		t.Error("reduced completion has no ordering fence before append")
	}
	wb, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{{Kind: "topic", Topic: "work", Field: "body", After: "changed"}})
	var wg sync.WaitGroup
	ready := make(chan struct{}, 2)
	errs := make(chan error, 2)
	for _, entry := range []wslive.RingEntry{wb, {Kind: wslive.RingMail, Text: "mail"}} {
		wg.Add(1)
		go func(entry wslive.RingEntry) {
			defer wg.Done()
			ready <- struct{}{}
			release := wslive.LockRingOrder(wslive.RingDir(w.dir))
			defer release()
			errs <- wslive.AppendRing(wslive.RingDir(w.dir), []wslive.RingEntry{entry})
		}(entry)
	}
	externalsDone := make(chan struct{})
	go func() { wg.Wait(); close(externalsDone) }()
	t.Cleanup(func() { unblock(); <-externalsDone })
	wstestutil.WaitSignal(t, "whiteboard/mail writer launched", ready)
	wstestutil.WaitSignal(t, "other external writer launched", ready)
	unblock()
	wstestutil.WaitSignal(t, "completion appended", done)
	wstestutil.WaitSignal(t, "external appends completed", externalsDone)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	records := perCallHostedRing(t, w)
	if len(records) != 3 {
		t.Fatalf("lost ring entries: %+v", records)
	}
	perCallHostedCall(t, records[0], "completed")
	if records[1].Kind == records[2].Kind || (records[1].Kind != wslive.RingMail && records[2].Kind != wslive.RingMail) {
		t.Fatalf("missing external whiteboard/mail entries: %+v", records)
	}
}

func TestPerCallHostedRetryUsageInUncommittedSuffix(t *testing.T) {
	t.Parallel()
	w := perCallHostedWriter(t)
	tracker := batchTracker{epoch: "suffix-usage", callIDs: true}
	perCallHostedApply(t, w, tracker.addCall("batch", "first", "Read", "a", 0, 100))
	perCallHostedApply(t, w, tracker.addCall("batch", "sibling", "Read", "b", 0, 100))
	usage := wslive.TokenUsage{Input: 12, Output: 8}
	perCallHostedApply(t, w, tracker.setUsage("batch", &usage))
	events := tracker.endCall("first", false, 0, 200)
	res, err := w.st.Apply(*events[0].Live, 200)
	if err != nil {
		t.Fatal(err)
	}
	// A committed non-tool prefix must not cause the usage-bearing tool
	// suffix to be forgotten, nor make the non-tool prefix retry.
	res.Ring = append([]wslive.RingEntry{{Kind: wslive.RingMail, Text: "prefix"}}, res.Ring...)
	attempts := 0
	w.appendRing = func(dir string, entries []wslive.RingEntry) (int, error) {
		attempts++
		if attempts == 1 {
			n, err := wslive.AppendRingN(dir, entries[:1])
			if err != nil {
				return n, err
			}
			return n, errors.New("suffix failed")
		}
		return wslive.AppendRingN(dir, entries)
	}
	w.write(res, nil, wslive.KindAgent, false)
	perCallHostedApply(t, w, tracker.endCall("sibling", false, 0, 300))
	records := perCallHostedRing(t, w)
	if len(records) != 3 || records[0].Kind != wslive.RingMail {
		t.Fatalf("prefix replayed: %+v", records)
	}
	first := perCallHostedCall(t, records[1], "first")
	last := perCallHostedCall(t, records[2], "sibling")
	if first.Usage == nil || *first.Usage != usage || last.Usage != nil {
		t.Fatalf("usage did not survive exactly once: first=%+v sibling=%+v", first.Usage, last.Usage)
	}
}

type ringOrderedMailFixture struct {
	LeadMail
	drain func() ([]ClaimedMail, error)
}

func (m ringOrderedMailFixture) Drain(string, string, func(string) string) ([]ClaimedMail, error) {
	panic("row-fenced caller used unordered Drain")
}
func (m ringOrderedMailFixture) DrainRingOrdered(string, string, func(string) string) ([]ClaimedMail, error) {
	return m.drain()
}

func TestHostedMailChangedOrdersBeforeRowFence(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Dir: t.TempDir(), Log: io.Discard})
	t.Cleanup(r.Close)
	c := newLockSeamLead(t, r, "orderedmail")
	called := false
	r.opts.Mail = ringOrderedMailFixture{drain: func() ([]ClaimedMail, error) {
		called = true
		if c.rowHeld.Load() == 0 {
			t.Error("claim lost registration fence")
		}
		order, release := wslive.RetainRingOrder(wslive.RingDir(c.live.dir))
		acquired := order.TryLock()
		if acquired {
			order.Unlock()
		}
		release()
		if acquired {
			t.Error("row-fenced drain lacks outer ring order fence")
		}
		return nil, nil
	}}
	c.mailChanged()
	if !called {
		t.Fatal("ordered drain was not called")
	}
	if c.rowHeld.Load() != 0 {
		t.Fatal("registration fence leaked")
	}
	order, release := wslive.RetainRingOrder(wslive.RingDir(c.live.dir))
	acquired := order.TryLock()
	if acquired {
		order.Unlock()
	}
	release()
	if !acquired {
		t.Fatal("ordering fence leaked")
	}
}

func TestACPRecoveryToolFlushOrdersRetainedCompletion(t *testing.T) {
	w := perCallHostedWriter(t)
	dir := wslive.RingDir(w.dir)
	entered, resume, recoveryDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(resume) }) }
	attempts := 0
	w.appendRing = func(dir string, entries []wslive.RingEntry) (int, error) {
		attempts++
		if attempts == 1 {
			return 0, errors.New("initial completion failed")
		}
		// The recovery helper must itself own the barrier before reading
		// pending state; no competitor has started at this checkpoint.
		mu, release := wslive.RetainRingOrder(dir)
		acquired := mu.TryLock()
		if acquired {
			mu.Unlock()
		}
		release()
		if acquired {
			t.Error("ACP recovery append lacks the ring order fence")
		}
		close(entered)
		<-resume
		return wslive.AppendRingN(dir, entries)
	}
	w.st.RecordDoSubCall("T", "", "Read", "retained", 10, 20, false)
	w.flushTools()
	if len(w.unwritten) != 1 || !wslive.HasRingRetry(dir) {
		t.Fatal("missing retained completion")
	}
	w.st.RecordDoSubCall("A", "", "Read", "recovery", 20, 30, false)
	go func() { defer close(recoveryDone); w.flushTools() }()
	t.Cleanup(func() { unblock(); <-recoveryDone })
	wstestutil.WaitSignal(t, "ACP recovery reached fenced append", entered)
	externalDone := make(chan struct{})
	externalError := make(chan error, 1)
	go func() {
		defer close(externalDone)
		release := wslive.LockRingOrder(dir)
		defer release()
		err := wslive.FlushRingRetry(dir)
		if err == nil {
			err = wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingMail, Text: "E"}})
		}
		externalError <- err
	}()
	t.Cleanup(func() { unblock(); <-externalDone })
	unblock()
	wstestutil.WaitSignal(t, "ACP recovery flush completed", recoveryDone)
	wstestutil.WaitSignal(t, "external append completed", externalDone)
	if err := <-externalError; err != nil {
		t.Fatal(err)
	}
	records := perCallHostedRing(t, w)
	if len(records) != 3 || records[2].Kind != wslive.RingMail {
		t.Fatalf("recovery duplicated or lost suffix: %+v", records)
	}
	perCallHostedCall(t, records[0], "T")
	perCallHostedCall(t, records[1], "A")
	if len(w.unwritten) != 0 || wslive.HasRingRetry(dir) {
		t.Fatal("recovery left retry state behind")
	}
}
