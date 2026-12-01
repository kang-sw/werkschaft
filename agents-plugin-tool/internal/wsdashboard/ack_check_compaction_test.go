package wsdashboard

import (
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type queuedAnswerHost struct {
	fakeConvAgentHost
	state QueuedInboxState
	mu    sync.Mutex
}

func (h *queuedAnswerHost) QueuedInboxState(string) QueuedInboxState {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.state
	s.IDs = append([]string(nil), s.IDs...)
	return s
}

func TestAckCompactionWaitsForQueuedAnswer(t *testing.T) {
	f := newAckFixture(t)
	host := &queuedAnswerHost{state: QueuedInboxState{HasQueued: true}}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) { o.Agents = host; o.ackDelay = time.Hour })
	f.waitIndexed(ackID)
	f.seed(ackID, 1)
	f.deliver(ackID, time.UnixMilli(2), wsinbox.Chip{ID: "01", Answer: "yes", SentAt: 2})
	start := f.turn(ackID, 1, "completed")
	f.d.checkAnswers(ackID)
	if got := f.record(ackID).Through; got != 1 {
		t.Fatalf("restore advanced through %d", got)
	}
	// The commit gate must independently reject a queue appearing after read.
	s, _ := f.d.index.Session(ackID)
	f.d.commitAnswerCheck(s, f.sessionDir(ackID), f.inbox(ackID), f.record(ackID), start, nil, QueuedInboxState{})
	if got := f.record(ackID).Through; got != 1 {
		t.Fatalf("commit advanced through %d", got)
	}
	host.mu.Lock()
	host.state = QueuedInboxState{}
	host.mu.Unlock()
	f.d.checkAnswers(ackID)
	if got := f.record(ackID).Through; got != start {
		t.Fatalf("delivered through %d, want %d", got, start)
	}
}

func TestSentMarkQueuedAnswerRemainsHeld(t *testing.T) {
	rec := wsinbox.Record{Entry: wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "01", Answer: "yes", SentAt: 2}}}}
	rec.Name = "pending.json"
	drained, held := queuedInboxMarks([]wsinbox.Record{rec}, nil, QueuedInboxState{IDs: []string{rec.ID()}, HasQueued: true})
	got := sentMarks(drained, held, nil, 100)
	if len(got) != 1 || !got[0].Held {
		t.Fatalf("unsent mark: %+v", got)
	}
	drained, held = queuedInboxMarks([]wsinbox.Record{rec}, nil, QueuedInboxState{})
	got = sentMarks(drained, held, nil, 100)
	if len(got) != 1 || got[0].Held {
		t.Fatalf("sent mark: %+v", got)
	}
}

// The new projection and gate add no file operations to a warmed page/check.
func TestQueuedInboxFileOperations(t *testing.T) {
	rec := wsinbox.Record{Entry: wsinbox.Entry{Parts: []string{"<wb:answers>yes</wb:answers>"}}}
	host := &queuedAnswerHost{state: QueuedInboxState{HasQueued: true, IDs: []string{rec.ID()}}}
	d := &Daemon{ackChecks: map[string]ackCheckRecord{ackID: {Through: 20}}}
	before := wsstate.FileIOCounters()["file_io_total"]
	state := queuedInboxState(host, ackID)
	queuedInboxMarks([]wsinbox.Record{rec}, nil, state, d.cachedAnswerThrough(ackID))
	queuedInboxMarks([]wsinbox.Record{rec}, nil, QueuedInboxState{Draining: true}, d.cachedAnswerThrough(ackID))
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("queued gate/projection made %d file operations", delta)
	}
	t.Log("baseline gate/projection: 0 file operations; queued gate/projection: 0")
}

func TestQueuedInboxExactIDsAndRestartFallback(t *testing.T) {
	old := wsinbox.Record{Name: "old.json", Entry: wsinbox.Entry{Parts: []string{"ok"}}}
	newer := wsinbox.Record{Name: "new.json", Entry: old.Entry}
	delivered, held := queuedInboxMarks([]wsinbox.Record{old, newer}, nil, QueuedInboxState{HasQueued: true, IDs: []string{newer.ID()}})
	if len(delivered) != 1 || delivered[0].ID() != old.ID() || len(held) != 1 || held[0].ID() != newer.ID() {
		t.Fatalf("duplicate entries: delivered=%+v held=%+v", delivered, held)
	}
	// A single concatenated queue item retains both source IDs, regardless
	// of whether its combined text equals either original entry.
	state := QueuedInboxState{HasQueued: true, IDs: []string{old.ID(), newer.ID()}}
	delivered, held = queuedInboxMarks([]wsinbox.Record{old, newer}, nil, state)
	if len(delivered) != 0 || len(held) != 2 || !state.Pending() {
		t.Fatal("concatenated batch escaped holding")
	}
	for _, state := range []QueuedInboxState{{HasQueued: true}, {Draining: true}} {
		delivered, held = queuedInboxMarks([]wsinbox.Record{old, newer}, nil, state)
		if len(delivered) != 0 || len(held) != 0 {
			t.Fatal("unknown identities guessed delivery status")
		}
	}
}

func TestAckQueuedDrainTransitionCannotAdvance(t *testing.T) {
	f := newAckFixture(t)
	host := &queuedAnswerHost{state: QueuedInboxState{Draining: true}}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) { o.Agents = host; o.ackDelay = time.Hour })
	f.waitIndexed(ackID)
	f.seed(ackID, 1)
	f.deliver(ackID, time.UnixMilli(2), wsinbox.Chip{ID: "01", Answer: "ok", SentAt: 2})
	start := f.turn(ackID, 1, "completed")
	s, _ := f.d.index.Session(ackID)
	for _, state := range []QueuedInboxState{{Draining: true}, {HasQueued: true, IDs: []string{"a", "b"}}, {HasQueued: true}} {
		host.mu.Lock()
		host.state = state
		host.mu.Unlock()
		f.d.checkAnswers(ackID)
		f.d.commitAnswerCheck(s, f.sessionDir(ackID), f.inbox(ackID), f.record(ackID), start, nil, QueuedInboxState{})
		if f.record(ackID).Through != 1 {
			t.Fatalf("advanced during transition: %+v", state)
		}
	}
}

func TestAckQueuedConcurrentDrainState(t *testing.T) {
	f := newAckFixture(t)
	host := &queuedAnswerHost{state: QueuedInboxState{Draining: true}}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) { o.Agents = host; o.ackDelay = time.Hour })
	f.waitIndexed(ackID)
	f.seed(ackID, 1)
	f.deliver(ackID, time.UnixMilli(2), wsinbox.Chip{ID: "01", Answer: "ok", SentAt: 2})
	start := f.turn(ackID, 1, "completed")
	session, _ := f.d.index.Session(ackID)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	go func() {
		defer close(done)
		close(entered)
		<-release
		for i := 0; i < 128; i++ {
			host.mu.Lock()
			if i%2 == 0 {
				host.state = QueuedInboxState{Draining: true}
			} else {
				host.state = QueuedInboxState{HasQueued: true, IDs: []string{"one", "two"}}
			}
			host.mu.Unlock()
		}
	}()
	defer func() { unblock(); wstestutil.WaitSignal(t, "drain state writer joined", done) }()
	wstestutil.WaitSignal(t, "drain gap entered", entered)
	f.d.checkAnswers(ackID)
	if f.record(ackID).Through != 1 {
		t.Fatal("drain gap advanced watermark")
	}
	unblock()
	for i := 0; i < 128; i++ {
		f.d.checkAnswers(ackID)
		f.d.commitAnswerCheck(session, f.sessionDir(ackID), f.inbox(ackID), f.record(ackID), start, nil, queuedInboxState(f.d.agents, ackID))
	}
	if f.record(ackID).Through != 1 {
		t.Fatal("concurrent drain/queue advanced watermark")
	}
}

func TestAckQueuedEpochRejectsCompletedInterveningDrain(t *testing.T) {
	f := newAckFixture(t)
	host := &queuedAnswerHost{state: QueuedInboxState{Epoch: 1}}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) { o.Agents = host; o.ackDelay = time.Hour })
	f.waitIndexed(ackID)
	f.seed(ackID, 1)
	start := f.turn(ackID, 1, "completed")
	s, _ := f.d.index.Session(ackID)
	before := queuedInboxState(host, ackID)
	// A complete drain/send can leave every pending flag false again.
	host.mu.Lock()
	host.state.Epoch += 2
	host.mu.Unlock()
	f.d.commitAnswerCheck(s, f.sessionDir(ackID), f.inbox(ackID), f.record(ackID), start, nil, before)
	if f.record(ackID).Through != 1 {
		t.Fatal("stale epoch advanced watermark")
	}
	f.d.commitAnswerCheck(s, f.sessionDir(ackID), f.inbox(ackID), f.record(ackID), start, nil, queuedInboxState(host, ackID))
	if f.record(ackID).Through != start {
		t.Fatal("stable epoch did not commit")
	}
}

func TestQueuedInboxAmbiguousHistory(t *testing.T) {
	old := wsinbox.Record{Name: "old.json", Entry: wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "01", Answer: "yes", SentAt: 10}}}}
	recent := old
	recent.Name = "recent.json"
	recent.Entry.Chips = []wsinbox.Chip{{ID: "02", Answer: "yes", SentAt: 20}}
	for _, state := range []QueuedInboxState{{Draining: true}, {HasQueued: true}, {Draining: true, IDs: []string{old.ID()}}} {
		delivered, held := queuedInboxMarks([]wsinbox.Record{old, recent}, nil, state, 20)
		if len(state.IDs) == 0 {
			if len(delivered) != 1 || delivered[0].ID() != old.ID() || len(held) != 0 {
				t.Fatalf("history: %v %v", delivered, held)
			}
		} else if len(delivered) != 0 || len(held) != 1 {
			t.Fatalf("exact pending ID lost: %v %v", delivered, held)
		}
	}
}
