package wsagent

import (
	"errors"
	"strings"
	"testing"
)

// sleepingChildFailingStart spawns a child of the chat profile, lets its
// first turn end, stops its process, and makes the next process start fail
// with startErr. It returns the child's conversation.
func sleepingChildFailingStart(t *testing.T, startErr error) *conv {
	t.Helper()
	h := newHarness(t, map[string]string{"chat": chatProfile})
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
	c := h.runner.conv(st.ID)
	eventually(t, "the first turn settled", func() bool {
		rec := c.record()
		return rec.LastTurn != nil && !rec.TurnOpen
	})
	if _, err := h.runner.Stop(st.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "child asleep", func() bool {
		s := h.state(st.ID)
		return s.Status == StatusIdle && !s.Process
	})
	h.backend.mu.Lock()
	h.backend.startErr = startErr
	h.backend.mu.Unlock()
	return c
}

// stampInput counts one Runner.Send on the loop, as the input a drain or a
// rotation-held start then serves.
func stampInput(c *conv) {
	c.update(func(rec *Record) { rec.Sends++ })
	c.setStatus(func() { c.sends++ })
}

// TestQueuedInboxPrepareFailureMarksFailedStart: a re-ensured start that
// fails after the drain (prepareDrainedInput) settles TurnFailed and marks
// the failed start, so the startup scan's processless kick does not start
// the same failed attempt again.
func TestQueuedInboxPrepareFailureMarksFailedStart(t *testing.T) {
	t.Parallel()
	c := sleepingChildFailingStart(t, errors.New("queued start failure"))
	var prepared, skip bool
	if !c.do(func() {
		stampInput(c)
		prepared = c.prepareDrainedInput(false, []QueuedInput{{Text: "follow-up"}}, nil)
		skip = c.scanSkipsFailedStart()
	}) {
		t.Fatal("the conversation's loop is gone")
	}
	if prepared {
		t.Fatal("prepareDrainedInput succeeded despite start error")
	}
	if rec := c.record(); rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("LastTurn = %+v, want status %q", rec.LastTurn, TurnFailed)
	}
	if !skip {
		t.Fatal("the failed start is unmarked: the startup scan's processless kick would start it again")
	}
}

// TestPendingProcessStartFailureMarksFailedStart: a start a startup slot
// rotation held (holdPendingProcessStart) and whose rotation then failed
// settles TurnFailed and marks the failed start; the deferral alone marks
// nothing.
func TestPendingProcessStartFailureMarksFailedStart(t *testing.T) {
	t.Parallel()
	c := sleepingChildFailingStart(t, nil)
	p := &pendingRotation{done: make(chan struct{}), cancel: func(error) {}}
	var held, deferredSkip, failedSkip bool
	var lastErr string
	if !c.do(func() {
		stampInput(c)
		held = c.holdPendingProcessStart(p)
		deferredSkip = c.scanSkipsFailedStart()
		p.finish(errors.New("rotated start failure"), true)
		failedSkip = c.scanSkipsFailedStart()
		c.mu.Lock()
		lastErr = c.lastErr
		c.mu.Unlock()
	}) {
		t.Fatal("the conversation's loop is gone")
	}
	if !held {
		t.Fatal("a pending rotation did not hold the start")
	}
	if deferredSkip {
		t.Fatal("a held start that has not failed was marked failed")
	}
	if err := awaitRotation(p); err == nil || !strings.Contains(err.Error(), "rotated start failure") {
		t.Fatalf("rotation result = %v", err)
	}
	if rec := c.record(); rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed || !strings.Contains(lastErr, "rotated start failure") {
		t.Fatalf("LastTurn = %+v lastErr = %q, want status %q", rec.LastTurn, lastErr, TurnFailed)
	}
	if !failedSkip {
		t.Fatal("the failed start is unmarked: the startup scan's processless kick would start it again")
	}
}
