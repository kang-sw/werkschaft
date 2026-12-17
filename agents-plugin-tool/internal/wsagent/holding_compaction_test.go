package wsagent

import (
	"errors"
	"io"
	"testing"
	"time"
)

func newHoldingPair(t *testing.T, mail LeadMail) (*Runner, *conv, *conv, *fakeExecJobs) {
	t.Helper()
	jobs := newFakeExecJobs()
	r := &Runner{
		opts:   Options{Dir: t.TempDir(), Log: io.Discard, Now: time.Now, Mail: mail},
		convs:  map[string]*conv{},
		notify: func(string, string) {},
	}
	r.BindExecJobs(jobs)
	parentRef := ParentRef{Kind: ParentConversation, ReplyID: "parent-conv"}
	leadRef := ParentRef{Kind: ParentLead, ReplyID: "lead-1"}
	parent := &conv{
		r:     r,
		rec:   Record{ReplyID: parentRef.ReplyID, WSKey: "parent-key", Root: r.opts.Dir, Parent: &leadRef},
		mailC: make(chan struct{}, 1),
	}
	kid := &conv{
		r:     r,
		rec:   Record{ReplyID: "child-1", WSKey: "child-key", Root: r.opts.Dir, Parent: &parentRef},
		mailC: make(chan struct{}, 1),
	}
	r.convs[parent.rec.ReplyID] = parent
	r.convs[kid.rec.ReplyID] = kid
	r.indexChildLocked(kid.rec)
	return r, parent, kid, jobs
}

func requireHoldingState(t *testing.T, label string, c *conv, wantHold, wantShell bool) {
	t.Helper()
	st := c.state()
	if st.Holding != wantHold || st.HoldingShell != wantShell {
		t.Fatalf("%s Holding=%v HoldingShell=%v, want %v/%v", label, st.Holding, st.HoldingShell, wantHold, wantShell)
	}
}

func TestHoldingCompactionMixedResidentWork(t *testing.T) {
	t.Run("active descendant during advisory", func(t *testing.T) {
		r, parent, kid, _ := newHoldingPair(t, nil)
		kidRef := ParentRef{Kind: ParentConversation, ReplyID: kid.rec.ReplyID}
		grand := &conv{
			r:   r,
			rec: Record{ReplyID: "grand-1", WSKey: "grand-key", Root: r.opts.Dir, Parent: &kidRef, TurnOpen: true},
		}
		r.convs[grand.rec.ReplyID] = grand
		r.indexChildLocked(grand.rec)

		kid.turn = true
		kid.compactInternalTurn = true
		kid.refreshHolding()
		requireHoldingState(t, "advisory child", kid, false, false)
		parent.refreshHolding()
		requireHoldingState(t, "parent with active descendant", parent, true, false)

		grand.rec.TurnOpen = false
		kid.refreshHolding()
		parent.refreshHolding()
		requireHoldingState(t, "parent after descendant settled", parent, false, false)
	})

	t.Run("covered and outstanding sends during advisory", func(t *testing.T) {
		cases := []struct {
			name        string
			sends       uint64
			settledMark uint64
			voided      uint64
			wantParent  bool
		}{
			{name: "settled covers sends", sends: 2, settledMark: 2, voided: 0, wantParent: false},
			{name: "voided covers sends", sends: 2, settledMark: 1, voided: 2, wantParent: false},
			{name: "outstanding send holds parent", sends: 2, settledMark: 1, voided: 1, wantParent: true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, parent, kid, _ := newHoldingPair(t, nil)
				kid.turn = true
				kid.compactInternalTurn = true
				kid.sends = tc.sends
				kid.settled.mark = tc.settledMark
				kid.voided = tc.voided
				kid.refreshHolding()
				requireHoldingState(t, "advisory child", kid, false, false)
				parent.refreshHolding()
				requireHoldingState(t, "parent", parent, tc.wantParent, false)
			})
		}
	})

	t.Run("pending runtime work during advisory", func(t *testing.T) {
		cases := []struct {
			name  string
			setup func(r *Runner, kid *conv, jobs *fakeExecJobs)
		}{
			{
				name: "mail",
				setup: func(_ *Runner, kid *conv, _ *fakeExecJobs) {
					kid.rec.Mail = []string{"pending mail"}
				},
			},
			{
				name: "queue",
				setup: func(_ *Runner, kid *conv, _ *fakeExecJobs) {
					kid.rec.Queued = []QueuedInput{{Text: "queued input"}}
				},
			},
			{
				name: "reports",
				setup: func(_ *Runner, kid *conv, _ *fakeExecJobs) {
					kid.rec.Reports = []string{"child report"}
				},
			},
			{
				name: "background tasks",
				setup: func(_ *Runner, kid *conv, _ *fakeExecJobs) {
					kid.bgTasks = 1
				},
			},
			{
				name: "live exec",
				setup: func(r *Runner, kid *conv, jobs *fakeExecJobs) {
					jobs.set(kid.rec.ReplyID, 1)
					r.ExecJobsChanged()
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r, parent, kid, jobs := newHoldingPair(t, nil)
				kid.turn = true
				kid.compactInternalTurn = true
				tc.setup(r, kid, jobs)
				kid.refreshHolding()
				requireHoldingState(t, "advisory child", kid, false, false)
				parent.refreshHolding()
				requireHoldingState(t, "parent", parent, true, false)
			})
		}
	})

	t.Run("stale and pending mail watch during advisory", func(t *testing.T) {
		t.Run("stale signal", func(t *testing.T) {
			mail := newPeekingMail()
			_, parent, kid, _ := newHoldingPair(t, mail)
			kid.turn = true
			kid.compactInternalTurn = true
			kid.signalMail()
			kid.refreshHolding()
			requireHoldingState(t, "advisory child", kid, false, false)
			parent.refreshHolding()
			requireHoldingState(t, "parent after stale mail", parent, false, false)
			if mail.peekCount(kid.rec.WSKey) != 1 {
				t.Fatalf("peeks = %d, want 1", mail.peekCount(kid.rec.WSKey))
			}
		})
		t.Run("pending signal", func(t *testing.T) {
			mail := newPeekingMail()
			_, parent, kid, _ := newHoldingPair(t, mail)
			kid.turn = true
			kid.compactInternalTurn = true
			mail.deliverFrom(kid.rec.WSKey, "peer", "pending")
			kid.signalMail()
			kid.refreshHolding()
			requireHoldingState(t, "advisory child", kid, false, false)
			parent.refreshHolding()
			requireHoldingState(t, "parent with pending mail", parent, true, false)
		})
	})

	t.Run("peek failure then successful empty revalidation", func(t *testing.T) {
		mail := newGuardedPeekMail()
		_, parent, kid, _ := newHoldingPair(t, mail)
		kid.turn = true
		kid.compactInternalTurn = true
		mail.mu.Lock()
		mail.peekHook = func(string, string) (bool, []string, error) {
			return true, nil, errors.New("peek failed")
		}
		mail.mu.Unlock()
		kid.signalMail()
		kid.refreshHolding()
		parent.refreshHolding()
		requireHoldingState(t, "parent after peek failure", parent, true, false)
		if len(kid.mailC) != 1 {
			t.Fatalf("mail signal consumed during failure: len=%d", len(kid.mailC))
		}

		mail.mu.Lock()
		mail.peekHook = nil
		mail.mu.Unlock()
		before := mail.peekCount(kid.rec.WSKey)
		kid.refreshHolding()
		parent.refreshHolding()
		if mail.peekCount(kid.rec.WSKey) <= before {
			t.Fatal("successful revalidation did not peek the original signal")
		}
		if len(kid.mailC) != 1 {
			t.Fatalf("mail signal consumed during revalidation: len=%d", len(kid.mailC))
		}
		requireHoldingState(t, "advisory child after revalidation", kid, false, false)
		requireHoldingState(t, "parent after revalidation", parent, false, false)
	})

	t.Run("resuming command and cut during internal turn", func(t *testing.T) {
		t.Run("command", func(t *testing.T) {
			_, parent, kid, _ := newHoldingPair(t, nil)
			kid.turn = true
			kid.compactInternalTurn = true
			kid.compactCommand = true
			kid.compactResume = true
			kid.refreshHolding()
			requireHoldingState(t, "advisory child", kid, false, false)
			parent.refreshHolding()
			requireHoldingState(t, "parent", parent, true, false)
		})
		t.Run("cut", func(t *testing.T) {
			_, parent, kid, _ := newHoldingPair(t, nil)
			kid.turn = true
			kid.compactInternalTurn = true
			kid.compactCutResume = true
			kid.refreshHolding()
			requireHoldingState(t, "advisory child", kid, false, false)
			parent.refreshHolding()
			requireHoldingState(t, "parent", parent, true, false)
		})
	})
}

func TestHoldingCompactionResumePublishedDuringAdvisory(t *testing.T) {
	_, parent, kid, _ := newHoldingPair(t, nil)
	kid.turn = true
	kid.compactInternalTurn = true
	kid.refreshHolding()
	parent.refreshHolding()
	requireHoldingState(t, "parent before queued resume", parent, false, false)
	if kid.canKick() {
		t.Fatal("advisory turn did not block canKick")
	}

	kid.compactPending = &compactRequest{resume: true, triggerPath: "manual"}
	kid.publishCompaction(false)
	if st := kid.state(); st.Holding || !st.Compacting {
		t.Fatalf("advisory state Holding=%v Compacting=%v, want false/true", st.Holding, st.Compacting)
	}
	parent.refreshHolding()
	requireHoldingState(t, "parent after queued manual resume", parent, true, false)

	kid.compactPending = nil
	kid.publishCompaction(false)
	parent.refreshHolding()
	requireHoldingState(t, "parent after cancelled resume", parent, false, false)
}

func TestHoldingCompactionSelfTurnDone(t *testing.T) {
	cases := []struct {
		name         string
		setup        func(c *conv)
		wantTerminal bool
	}{
		{
			name: "nonresuming compaction",
			setup: func(c *conv) {
				c.turnDaemonInternal = true
				c.compacting = true
			},
			wantTerminal: true,
		},
		{
			name: "nonresuming command",
			setup: func(c *conv) {
				c.turnDaemonInternal = true
				c.compactCommand = true
			},
			wantTerminal: true,
		},
		{
			name: "self resume",
			setup: func(c *conv) {
				c.compactResume = true
				c.compactNote = "summary"
			},
			wantTerminal: false,
		},
		{
			name: "self cut",
			setup: func(c *conv) {
				c.compactCutResume = true
			},
			wantTerminal: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, got := agentHarness(t, nil)
			id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
			c := h.settledLoop(id)
			rec := c.record()
			mark := rec.TurnMark
			var err error
			c.do(func() {
				c.setStatus(func() { c.turn = false })
				tc.setup(c)
				c.reply = "self turn done"
				err = c.completeTurn(TurnDone, "", mark)
			})
			if err != nil {
				t.Fatalf("completeTurn: %v", err)
			}
			final := c.record()
			mails := got.forRecipient(leadParent.ReplyID)
			if tc.wantTerminal {
				if final.LastTurn == nil || final.LastTurn.Mark != mark || final.LastTurn.Result.Status != TurnDone || final.Voided != 0 {
					t.Fatalf("terminal record LastTurn=%+v Voided=%d mark=%d", final.LastTurn, final.Voided, mark)
				}
				if len(mails) != 1 || mails[0].env.Content != "self turn done" {
					t.Fatalf("terminal mail = %+v", mails)
				}
				if st := h.state(id); st.Holding || st.HoldingShell {
					t.Fatalf("terminal state Holding=%v HoldingShell=%v, want false/false", st.Holding, st.HoldingShell)
				}
				return
			}
			if final.LastTurn != nil || final.Voided != mark || final.TurnOpen {
				t.Fatalf("interim record TurnOpen=%v LastTurn=%+v Voided=%d mark=%d", final.TurnOpen, final.LastTurn, final.Voided, mark)
			}
			if len(mails) != 0 {
				t.Fatalf("interim unexpectedly mailed parent: %+v", mails)
			}
			if st := h.state(id); !st.Holding || st.HoldingShell {
				t.Fatalf("interim state Holding=%v HoldingShell=%v, want true/false", st.Holding, st.HoldingShell)
			}
		})
	}
}
