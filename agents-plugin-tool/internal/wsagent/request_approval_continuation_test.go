package wsagent

import (
	"errors"
	"strings"
	"testing"
)

// denialWorker is an idle writable child of a restarted daemon that owes it the
// restart notice. The test owns its loop.
func denialWorker(t *testing.T, kind ProcessKind) (*conv, *queuedMailProc) {
	t.Helper()
	rec := Record{ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: "worker", Parent: &leadParent}
	if kind == ProcessExternal {
		rec.HolderID = "holder"
	}
	c, p := restoreQueuedMailWorker(t, kind, rec)
	t.Cleanup(c.stopIdle)
	t.Cleanup(c.stopCompactWatchdog)
	t.Cleanup(c.disarmModelWait)
	c.setStatus(func() { c.turn, c.workerPermissionLevel = false, PermissionWorkdirWrite })
	c.r.oweRestartDenials([]Record{c.record()})
	requireOwesRestartDenial(t, c.r, "worker", true)
	return c, p
}

// denialContinue runs the continuation a completed compaction asks for.
func denialContinue(c *conv, p *queuedMailProc) {
	p.prompt = ""
	c.setStatus(func() { c.turn = false })
	c.compactNote, c.compactResume = "checkpoint", true
	c.compactIdle()
}

// requireNoStaleDenial requires that a later input that carried no notice
// cannot settle the debt a failed continuation left.
func requireNoStaleDenial(t *testing.T, c *conv) {
	t.Helper()
	c.restartDenialAccepted()
	requireOwesRestartDenial(t, c.r, "worker", true)
}

func TestRequestApprovalContinuationCarriesTheRestartNotice(t *testing.T) {
	t.Parallel()
	c, p := denialWorker(t, ProcessExternal)
	p.rejectPrompt = true
	denialContinue(c, p)
	requireRestartDenial(t, p.prompt, "checkpoint", 1)
	if c.turn {
		t.Fatal("a refused continuation opened a turn")
	}
	requireNoStaleDenial(t, c)

	p.rejectPrompt = false
	denialContinue(c, p)
	requireRestartDenial(t, p.prompt, "checkpoint", 1)
	requireOwesRestartDenial(t, c.r, "worker", false)
	if !c.turn {
		t.Fatalf("the continuation opened no turn: %s", c.lastError())
	}

	denialContinue(c, p)
	requireRestartDenial(t, p.prompt, "checkpoint", 0)
}

// A committed continuation is retried with the same text, so the commit
// settles the notice even when the process then refuses the input.
func TestRequestApprovalContinuationSettlesAtTheDurableCommit(t *testing.T) {
	t.Parallel()
	c, p := denialWorker(t, ProcessDurable)
	c.r.opts.beforeDurableWrite = func(next Record) error {
		if next.DurableTurn == nil {
			return nil
		}
		return errors.New("reject durable admission")
	}
	denialContinue(c, p)
	c.r.opts.beforeDurableWrite = nil
	if p.prompt != "" || c.rec.DurableTurn != nil {
		t.Fatalf("an uncommitted continuation was sent: %q", p.prompt)
	}
	requireNoStaleDenial(t, c)

	p.rejectPrompt = true
	denialContinue(c, p)
	if c.rec.DurableTurn == nil {
		t.Fatalf("nothing was committed: %s", c.lastError())
	}
	committed := c.rec.DurableTurn.Text
	requireRestartDenial(t, committed, "checkpoint", 1)
	requireOwesRestartDenial(t, c.r, "worker", false)

	p.rejectPrompt, p.prompt = false, ""
	c.resumeDurableTurn()
	if p.prompt != committed {
		t.Fatalf("retry = %q, want %q", p.prompt, committed)
	}
}

func TestRequestApprovalRestoredContinuationCarriesTheRestartNotice(t *testing.T) {
	t.Parallel()
	c, p := denialWorker(t, ProcessExternal)
	send := func(internal bool) error {
		p.prompt = ""
		c.setStatus(func() { c.turn = false })
		return c.sendRestoredSlotContinuation("resume the task", internal, false)
	}
	// The daemon's own summary turn is no work the child could repeat a call in.
	if err := send(true); err != nil {
		t.Fatal(err)
	}
	requireRestartDenial(t, p.prompt, "resume the task", 0)
	requireOwesRestartDenial(t, c.r, "worker", true)
	c.compactInternalTurn = false

	c.setStatus(func() { c.workerPermissionLevel = PermissionReadOnly })
	if err := send(false); err != nil {
		t.Fatal(err)
	}
	requireRestartDenial(t, p.prompt, "resume the task", 0)
	requireOwesRestartDenial(t, c.r, "worker", true)
	c.setStatus(func() { c.workerPermissionLevel = PermissionWorkdirWrite })

	p.rejectPrompt = true
	if err := send(false); err == nil {
		t.Fatal("the refused continuation succeeded")
	}
	requireRestartDenial(t, p.prompt, "resume the task", 1)
	requireNoStaleDenial(t, c)

	p.rejectPrompt = false
	if err := send(false); err != nil {
		t.Fatal(err)
	}
	requireRestartDenial(t, p.prompt, "resume the task", 1)
	if strings.Count(p.prompt, "<"+ambientBlockName+">") != 1 {
		t.Fatalf("the notice is no ambient block: %q", p.prompt)
	}
	requireOwesRestartDenial(t, c.r, "worker", false)
	if err := send(false); err != nil {
		t.Fatal(err)
	}
	requireRestartDenial(t, p.prompt, "resume the task", 0)
}
