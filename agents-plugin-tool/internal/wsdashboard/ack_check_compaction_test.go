package wsdashboard

import (
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type queuedAnswerHost struct {
	fakeConvAgentHost
	texts []string
	mu    sync.Mutex
}

func (h *queuedAnswerHost) QueuedInboxTexts(string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.texts...)
}

func TestAckCompactionWaitsForQueuedAnswer(t *testing.T) {
	f := newAckFixture(t)
	host := &queuedAnswerHost{texts: []string{"<wb:answers>answer</wb:answers>"}}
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
	f.d.commitAnswerCheck(s, f.sessionDir(ackID), f.inbox(ackID), f.record(ackID), start, nil)
	if got := f.record(ackID).Through; got != 1 {
		t.Fatalf("commit advanced through %d", got)
	}
	host.mu.Lock()
	host.texts = nil
	host.mu.Unlock()
	f.d.checkAnswers(ackID)
	if got := f.record(ackID).Through; got != start {
		t.Fatalf("delivered through %d, want %d", got, start)
	}
}

func TestSentMarkQueuedAnswerRemainsHeld(t *testing.T) {
	rec := wsinbox.Record{Entry: wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "01", Answer: "yes", SentAt: 2}}}}
	text := rec.Entry.Text()
	drained, held := queuedInboxMarks([]wsinbox.Record{rec}, nil, []string{text})
	got := sentMarks(drained, held, nil, 100)
	if len(got) != 1 || !got[0].Held {
		t.Fatalf("unsent mark: %+v", got)
	}
	drained, held = queuedInboxMarks([]wsinbox.Record{rec}, nil, nil)
	got = sentMarks(drained, held, nil, 100)
	if len(got) != 1 || got[0].Held {
		t.Fatalf("sent mark: %+v", got)
	}
}

// The new projection and gate add no file operations to a warmed page/check.
func TestQueuedInboxFileOperations(t *testing.T) {
	rec := wsinbox.Record{Entry: wsinbox.Entry{Parts: []string{"<wb:answers>yes</wb:answers>"}}}
	host := &queuedAnswerHost{texts: []string{rec.Entry.Text()}}
	before := wsstate.FileIOCounters()["file_io_total"]
	texts := queuedInboxTexts(host, ackID)
	queuedInboxMarks([]wsinbox.Record{rec}, nil, texts)
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("queued gate/projection made %d file operations", delta)
	}
	t.Log("baseline gate/projection: 0 file operations; queued gate/projection: 0")
}
