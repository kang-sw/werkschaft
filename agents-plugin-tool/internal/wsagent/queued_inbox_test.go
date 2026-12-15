package wsagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestQueuedInboxDrainWindowAndBatch(t *testing.T) {
	t.Parallel()
	c := &conv{inbox: t.TempDir()}
	r := &Runner{convs: map[string]*conv{"lead": c}}
	for i, text := range []string{"A", "B"} {
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{text}}, time.UnixMilli(int64(i+1))); err != nil {
			t.Fatal(err)
		}
	}
	initial := r.QueuedInboxState("lead")
	c.beginInboxDrain()
	records, _ := c.drainUnconfirmedInbox(false, nil)
	if len(records) != 2 {
		t.Fatalf("drain: %+v", records)
	}
	state := r.QueuedInboxState("lead")
	if !state.Draining || state.HasQueued || len(state.IDs) != 2 || state.Epoch <= initial.Epoch {
		t.Fatalf("gap: %+v", state)
	}
	state.IDs[0] = "tampered"
	for _, id := range r.QueuedInboxState("lead").IDs {
		if id == "tampered" {
			t.Fatal("snapshot aliases runner IDs")
		}
	}
	c.mu.Lock()
	c.rec.Queued = []QueuedInput{{Text: "A\n\nB", inboxIDs: []string{records[0].ID(), records[1].ID()}}}
	c.mu.Unlock()
	c.endInboxDrain()
	queued := r.QueuedInboxState("lead")
	if queued.Draining || !queued.HasQueued || len(queued.IDs) != 2 || queued.Epoch <= state.Epoch {
		t.Fatalf("queued batch: %+v", queued)
	}
	c.beginInboxDrain()
	c.mu.Lock()
	c.rec.Queued = nil
	c.mu.Unlock()
	c.endInboxDrain()
	if state := r.QueuedInboxState("lead"); state.Pending() || state.Epoch <= queued.Epoch {
		t.Fatalf("delivered: %+v", state)
	}
}

func TestQueuedInboxConcurrentSnapshots(t *testing.T) {
	t.Parallel()
	c := &conv{}
	r := &Runner{convs: map[string]*conv{"lead": c}}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	go func() {
		defer close(done)
		close(entered)
		<-release
		for i := 0; i < 200; i++ {
			c.beginInboxDrain()
			c.mu.Lock()
			c.rec.Queued = append(c.rec.Queued, QueuedInput{Text: fmt.Sprint(i), inboxIDs: []string{fmt.Sprint(i)}})
			c.inboxEpoch++
			c.mu.Unlock()
			c.endInboxDrain()
		}
	}()
	defer func() { unblock(); wstestutil.WaitSignal(t, "queue writer joined", done) }()
	wstestutil.WaitSignal(t, "queue writer entered", entered)
	unblock()
	var epoch uint64
	for i := 0; i < 200; i++ {
		state := r.QueuedInboxState("lead")
		if state.Epoch < epoch {
			t.Fatal("epoch moved backward")
		}
		epoch = state.Epoch
		if len(state.IDs) > 0 {
			state.IDs[0] = "local copy"
		}
	}
}

func TestQueuedInboxDrainPanicCleanup(t *testing.T) {
	t.Parallel()
	c := &conv{inbox: t.TempDir()}
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Steer: true, Parts: []string{"answer"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var caught any
	func() {
		defer func() { caught = recover() }()
		c.beginInboxDrain()
		defer c.endInboxDrain()
		c.drainUnconfirmedInbox(true, func(wsinbox.Entry) bool {
			if !c.mu.TryLock() {
				t.Error("drain callback holds snapshot lock")
			} else {
				c.mu.Unlock()
			}
			panic("synthetic drain panic")
		})
	}()
	if caught != "synthetic drain panic" {
		t.Fatalf("panic: %v", caught)
	}
	r := &Runner{convs: map[string]*conv{"lead": c}}
	state := r.QueuedInboxState("lead")
	if state.Draining || state.Epoch != 2 {
		t.Fatalf("panic cleanup: %+v", state)
	}
	if !c.wmu.TryLock() {
		t.Fatal("panic leaked write lock")
	}
	c.wmu.Unlock()
}

func TestQueuedInboxEpochTracksQueueAndTurns(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, _ := h.runLead("one")
	c := h.runner.conv(id)
	c.do(func() {
		before := h.runner.QueuedInboxState(id)
		c.update(func(rec *Record) { rec.Queued = append(rec.Queued, QueuedInput{Text: "queued"}) })
		queued := h.runner.QueuedInboxState(id)
		if queued.Epoch <= before.Epoch || !queued.HasQueued {
			t.Error("queue mutation did not advance epoch")
		}
		c.setStatus(func() { c.turn = false })
		ended := h.runner.QueuedInboxState(id)
		c.setStatus(func() { c.turn = true })
		started := h.runner.QueuedInboxState(id)
		if ended.Running || !started.Running || ended.Epoch <= queued.Epoch || started.Epoch <= ended.Epoch {
			t.Errorf("turn edges: %+v %+v", ended, started)
		}
	})
}

func TestQueuedInboxIdentityIsNotPersisted(t *testing.T) {
	t.Parallel()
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

func TestQueuedInboxStateTouchesNoFiles(t *testing.T) {
	c := &conv{rec: Record{Queued: []QueuedInput{{Text: "input", inboxIDs: []string{"one"}}}}}
	r := &Runner{convs: map[string]*conv{"lead": c}}
	before := wsstate.FileIOCounters()["file_io_total"]
	if !r.QueuedInboxState("lead").Pending() {
		t.Fatal("missing queue")
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("snapshot made %d file operations", delta)
	}
}

func TestQueuedInboxPrepareFailureCompletesTurn(t *testing.T) {
	t.Parallel()
	var mailMu sync.Mutex
	var mails []wsmailbox.Envelope
	var recipients []string
	h := newHarness(t, map[string]string{"chat": chatProfile})
	h.runner.Close()
	h.config.ChildMail = func(recipient string, env wsmailbox.Envelope, _ *CollectionMailHold) error {
		mailMu.Lock()
		recipients = append(recipients, recipient)
		mails = append(mails, env)
		mailMu.Unlock()
		return nil
	}
	h.start()

	st, err := h.runner.Spawn(SpawnSpec{
		Profile: "chat",
		Root:    h.root,
		Prompt:  "initial",
		Parent:  &ParentRef{Kind: ParentLead, ReplyID: "parentreplyid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("first")
	eventually(t, "initial child mail delivered", func() bool {
		mailMu.Lock()
		defer mailMu.Unlock()
		return len(mails) == 1
	})
	if _, err := h.runner.Stop(st.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "child asleep", func() bool {
		s := h.state(st.ID)
		return s.Status == StatusIdle && !s.Process
	})

	h.backend.mu.Lock()
	h.backend.startErr = errors.New("queued start failure")
	h.backend.mu.Unlock()

	c := h.runner.conv(st.ID)
	var prepared bool
	c.do(func() {
		c.update(func(rec *Record) { rec.Sends++ })
		c.setStatus(func() { c.sends++ })
		prepared = c.prepareDrainedInput(false, []QueuedInput{{Text: "follow-up"}}, nil)
	})
	if prepared {
		t.Fatal("prepareDrainedInput succeeded despite start error")
	}
	rec := c.record()
	if rec.LastTurn == nil || rec.LastTurn.Mark != 2 || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("LastTurn = %+v, want mark=2 status=%q", rec.LastTurn, TurnFailed)
	}
	mailMu.Lock()
	defer mailMu.Unlock()
	if len(mails) != 2 || recipients[1] != "parentreplyid" || mails[1].From != "" || mails[1].ReplyTo != wsmailbox.ReplyIDPrefix+st.ID || !strings.Contains(mails[1].Content, "queued start failure") {
		t.Fatalf("mails = %+v recipients = %+v", mails, recipients)
	}
}
