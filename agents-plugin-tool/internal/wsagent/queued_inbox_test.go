package wsagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestQueuedInboxDrainWindowAndBatch(t *testing.T) {
	c := &conv{inbox: t.TempDir()}
	r := &Runner{convs: map[string]*conv{"lead": c}}
	for i, text := range []string{"A", "B"} {
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{text}}, time.UnixMilli(int64(i+1))); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	c.beginInboxDrainLocked()
	records, err := wsinbox.Drain(c.inbox)
	c.trackInboxRecordsLocked(records)
	c.mu.Unlock()
	if err != nil || len(records) != 2 {
		t.Fatalf("drain: %+v, %v", records, err)
	}
	// This is the real drain-to-queue gap: inbox files have moved, but the
	// queue has not been recorded. A snapshot and a commit both see it held.
	state := r.QueuedInboxState("lead")
	if !state.Draining || state.HasQueued || len(state.IDs) != 2 {
		t.Fatalf("gap: %+v", state)
	}
	called := false
	if r.WithQueuedInboxIdle("lead", func() { called = true }) || called {
		t.Fatal("commit crossed drain gap")
	}
	state.IDs[0] = "tampered"
	for _, id := range r.QueuedInboxState("lead").IDs {
		if id == "tampered" {
			t.Fatal("snapshot aliases runner IDs")
		}
	}
	c.mu.Lock()
	ids := []string{records[0].ID(), records[1].ID()}
	c.rec.Queued = []QueuedInput{{Text: "A\n\nB", inboxIDs: ids}}
	c.mu.Unlock()
	c.endInboxDrain()
	state = r.QueuedInboxState("lead")
	if state.Draining || !state.HasQueued || len(state.IDs) != 2 {
		t.Fatalf("queued batch: %+v", state)
	}
	if r.WithQueuedInboxIdle("lead", func() { t.Error("queued commit") }) {
		t.Fatal("queued batch admitted")
	}
	// A successful next dispatch removes exactly the consumed batch.
	c.mu.Lock()
	c.beginInboxDrainLocked()
	c.rec.Queued = nil
	c.mu.Unlock()
	c.endInboxDrain()
	if !r.WithQueuedInboxIdle("lead", func() { called = true }) || !called {
		t.Fatal("delivered batch never released")
	}
}

func TestQueuedInboxConcurrentSnapshotsAndCommit(t *testing.T) {
	c := &conv{}
	r := &Runner{convs: map[string]*conv{"lead": c}}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	go func() { defer close(done); r.WithQueuedInboxIdle("lead", func() { close(entered); <-release }) }()
	wstestutil.WaitSignal(t, "commit owns inbox lock", entered)
	writerEntered, writerDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(writerDone)
		close(writerEntered)
		for i := 0; i < 200; i++ {
			c.mu.Lock()
			c.beginInboxDrainLocked()
			c.rec.Queued = append(c.rec.Queued, QueuedInput{Text: fmt.Sprint(i), inboxIDs: []string{fmt.Sprint(i)}})
			c.trackInboxRecordsLocked([]wsinbox.Record{{Name: fmt.Sprintf("%d.json", i)}})
			c.mu.Unlock()
			c.endInboxDrain()
		}
	}()
	wstestutil.WaitSignal(t, "writer attempts drain lock", writerEntered)
	unblock()
	wstestutil.WaitSignal(t, "commit released", done)
	for i := 0; i < 200; i++ {
		state := r.QueuedInboxState("lead")
		if len(state.IDs) > 0 {
			state.IDs[0] = "local copy"
		}
		r.WithQueuedInboxIdle("lead", func() {
			// Callback and drain share mu; state cannot change beneath the commit.
			if c.drainingInbox != 0 || len(c.rec.Queued) > 0 {
				t.Error("commit entered with pending input")
			}
		})
	}
	wstestutil.WaitSignal(t, "writer finished", writerDone)
}

func TestQueuedInboxIdentityIsNotPersisted(t *testing.T) {
	rec := Record{Queued: []QueuedInput{{Text: "legacy text", inboxIDs: []string{"process-only"}}}}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("process-only")) {
		t.Fatal("process identity leaked into recovery bytes")
	}
	var restored Record
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	c := &conv{rec: restored}
	r := &Runner{convs: map[string]*conv{"lead": c}}
	state := r.QueuedInboxState("lead")
	if !state.HasQueued || len(state.IDs) != 0 {
		t.Fatalf("restart fallback: %+v", state)
	}
	c.mu.Lock()
	c.rec.Queued = append(c.rec.Queued, QueuedInput{Text: "fresh text", inboxIDs: []string{"fresh"}})
	c.queuedInboxIDs = map[string]bool{"fresh": true}
	c.mu.Unlock()
	if state := r.QueuedInboxState("lead"); !state.HasQueued || len(state.IDs) != 0 {
		t.Fatalf("partial restart identity guessed: %+v", state)
	}
}

func TestQueuedInboxCommitWaitsForActiveTurn(t *testing.T) {
	c := &conv{turn: true}
	r := &Runner{convs: map[string]*conv{"lead": c}}
	if r.WithQueuedInboxIdle("lead", func() { t.Error("active turn admitted watermark") }) {
		t.Fatal("active turn guard")
	}
}

func TestQueuedInboxStateTouchesNoFiles(t *testing.T) {
	c := &conv{rec: Record{Queued: []QueuedInput{{Text: "input", inboxIDs: []string{"one"}}}}, queuedInboxIDs: map[string]bool{"one": true}}
	r := &Runner{convs: map[string]*conv{"lead": c}}
	before := wsstate.FileIOCounters()["file_io_total"]
	state := r.QueuedInboxState("lead")
	if !state.Pending() {
		t.Fatal("missing queued state")
	}
	if r.WithQueuedInboxIdle("lead", func() { t.Error("queued input admitted") }) {
		t.Fatal("queued gate")
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("runner query/gate made %d file operations", delta)
	}
	t.Log("runner queue state and gate: 0 file operations")
}
