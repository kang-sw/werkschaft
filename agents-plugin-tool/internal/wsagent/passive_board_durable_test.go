package wsagent

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// Durable admission accepts the input into DurableTurn before backend submit.
// A failed submit must replay that exact text once, while a newer closure stays
// queued for the next turn instead of being consumed by the old snapshot.
func TestBoardNoticeDurableCaptureAcknowledgesExactVersion(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sessionDir := wsdashboard.SessionDir(dir, "boardretry")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fp := &failingDurableProc{quotaProc: newQuotaProc()}
	fp.failFirst.Store(true)
	r := NewRunner(Options{
		Dir: dir,
		Backends: map[string]BackendRegistration{
			BackendCodex: {ProcessKind: ProcessDurable},
		},
		Now: time.Now,
	})
	r.SetEndpoint("http://127.0.0.1:1")
	r.Start(nil)
	t.Cleanup(r.Close)
	rec := Record{ReplyID: "boardretry", Lead: true, Backend: BackendCodex, Root: t.TempDir(), WSKey: "k-board", OpenGen: 1}
	c := &conv{
		r: r, dir: sessionDir, inbox: wsinbox.Dir(sessionDir), id: rec.ReplyID,
		rec: rec, proc: fp, inboxC: make(chan struct{}, 1),
		live: newLiveWriter(sessionDir, rec.WSKey, rec.Backend, time.Now, io.Discard),
	}
	c.passive.putBoardNotice(1, "", "topic", "CAPTURED-CLOSE", 1)
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{"first"}, Operator: true, User: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.kick()
	if c.rec.DurableTurn == nil || strings.Count(c.rec.DurableTurn.Text, "CAPTURED-CLOSE") != 1 {
		t.Fatalf("durable input did not capture closure: %+v", c.rec.DurableTurn)
	}
	if block, _ := c.passive.render(1); block != "" {
		t.Fatalf("captured input was not acknowledged: %s", block)
	}
	c.passive.putBoardNotice(1, "", "topic", "LATER-CLOSE", 2)
	c.proc = fp
	c.resumeDurableTurn()
	first := fp.nextSend(t)
	if strings.Count(first.Text, "CAPTURED-CLOSE") != 1 || strings.Contains(first.Text, "LATER-CLOSE") {
		t.Fatalf("durable retry changed captured input: %s", first.Text)
	}
	c.update(func(rec *Record) { rec.DurableTurn = nil })
	c.turn = false
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{"second"}, Operator: true, User: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.kick()
	second := fp.nextSend(t)
	if strings.Contains(second.Text, "CAPTURED-CLOSE") || strings.Count(second.Text, "LATER-CLOSE") != 1 {
		t.Fatalf("new turn lost or duplicated closure: %s", second.Text)
	}
}
