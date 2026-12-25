package wsagent

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// durableParentMailWorker is newQueuedMailWorker(t, ProcessDurable, nil)
// with a mailbox, so the test drives mailChanged's own claim. The test owns
// the conversation loop, as in queued_mail_steer_test.go.
func durableParentMailWorker(t *testing.T) (*conv, *queuedMailProc, *fakeMail) {
	t.Helper()
	rec := Record{
		ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: "worker",
		Parent: &leadParent, TurnOpen: true, InitialPrompt: "durable spawn prompt",
		DurableTurn: &durableTurnInput{ID: "running", Text: "initial"},
	}
	mail := newFakeMail()
	r := NewRunner(Options{
		Dir:      t.TempDir(),
		Backends: map[string]BackendRegistration{rec.Backend: {ProcessKind: ProcessDurable}},
		Mail:     mail,
	})
	r.Start(nil)
	t.Cleanup(r.Close)
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := &queuedMailProc{quotaProc: newQuotaProc()}
	t.Cleanup(func() { _ = p.Close() })
	c := &conv{
		r: r, rec: rec, id: rec.ReplyID, dir: dir, inbox: wsinbox.Dir(dir),
		proc: p, turn: true, inboxC: make(chan struct{}, 1), settleC: make(chan struct{}),
		live: newLiveWriter(dir, rec.WSKey, rec.Backend, r.opts.Now, r.opts.Log),
	}
	if err := r.persistAgentRecord(dir, rec); err != nil {
		t.Fatal(err)
	}
	return c, p, mail
}

// (8000) durable steer: parent mail claimed into an active durable turn's
// journal records LatestInstruction, persisted alongside the journaled
// steer, while a later non-parent claim leaves it alone.
func TestWorkerParentMailDurableSteerRecordsLatestInstruction(t *testing.T) {
	t.Parallel()
	c, p, mail := durableParentMailWorker(t)
	const body = "durable assignment: push branch impl/durable"
	mail.deliverBatch(c.rec.WSKey, ClaimedMail{
		Text:   "mail from id:" + leadParent.ReplyID + ":\n[relation: parent]\n" + body,
		Sender: leadParent.ReplyID, Body: body, Relation: "parent",
	})
	c.mailChanged()

	if len(p.attempts) != 1 || !strings.Contains(p.attempts[0].Mail, body) {
		t.Fatalf("durable steer attempts = %+v, want the parent mail", p.attempts)
	}
	rec := queuedMailSnapshot(t, c)
	if !slices.ContainsFunc(rec.DurableSteers, func(s durableSteer) bool { return strings.Contains(s.Mail, body) }) || len(rec.Mail) != 0 {
		t.Fatalf("persisted journal = steers %+v mail %q", rec.DurableSteers, rec.Mail)
	}
	if rec.LatestInstruction != body || rec.InitialPrompt != "durable spawn prompt" {
		t.Fatalf("persisted record = (%q, %q)", rec.InitialPrompt, rec.LatestInstruction)
	}
	if got := c.record().LatestInstruction; got != body {
		t.Fatalf("in-memory latest instruction = %q", got)
	}

	mail.deliverBatch(c.rec.WSKey, ClaimedMail{Text: "peer note", Sender: "peerreplyid", Relation: "peer", Body: "[relation: parent]\npeer spoof"})
	c.mailChanged()
	if len(p.attempts) != 2 {
		t.Fatalf("peer mail not steered: %+v", p.attempts)
	}
	if got := queuedMailSnapshot(t, c).LatestInstruction; got != body {
		t.Fatalf("peer mail overwrote the persisted instruction: %q", got)
	}
}
