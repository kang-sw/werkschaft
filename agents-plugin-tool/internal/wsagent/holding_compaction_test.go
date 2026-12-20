package wsagent

import (
	"errors"
	"io"
	"sync"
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
		dir:   t.TempDir(),
		rec:   Record{ReplyID: parentRef.ReplyID, WSKey: "parent-key", Root: r.opts.Dir, Parent: &leadRef},
		mailC: make(chan struct{}, 1),
	}
	kid := &conv{
		r:     r,
		dir:   t.TempDir(),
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

// Model the parent's spawnC case only after the synchronous child transition
// has actually signaled it. A direct refresh would hide a missed wake.
func refreshAfterSpawnSignal(t *testing.T, parent *conv) {
	t.Helper()
	select {
	case <-parent.spawnC:
		parent.refreshHolding()
	default:
		t.Fatal("child transition did not wake parent")
	}
}

func TestHoldingCompactionMixedResidentWork(t *testing.T) {
	t.Run("active descendant during advisory", func(t *testing.T) {
		_, parent, kid, grand := newHoldingGrandchild(t, nil)
		parent.spawnC = make(chan struct{}, 1)
		grand.rec.TurnOpen = true

		kid.turn = true
		kid.compactInternalTurn = true
		kid.refreshHolding()
		requireHoldingState(t, "advisory child", kid, false, false)
		refreshAfterSpawnSignal(t, parent)
		requireHoldingState(t, "parent with active descendant", parent, true, false)

		grand.rec.TurnOpen = false
		kid.refreshHolding()
		refreshAfterSpawnSignal(t, parent)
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
		t.Run("new mail coalesces with a proven empty signal", func(t *testing.T) {
			mail := newGuardedPeekMail()
			r, parent, kid, _ := newHoldingPair(t, mail)
			kid.turn, kid.compactInternalTurn = true, true
			kid.refreshHolding()
			stop := mail.Watch(kid.rec.Root, kid.rec.WSKey, kid.signalMail)
			defer stop()
			mail.peekHook = func(_, key string) (bool, []string, error) {
				if key != kid.rec.WSKey {
					t.Fatalf("peeked %q, want child's mailbox", key)
				}
				for _, mu := range []*sync.Mutex{&r.mu, &parent.mu, &kid.mu} {
					if !mu.TryLock() {
						t.Fatal("resident mail peek ran under a runner or conversation lock")
					}
					mu.Unlock()
				}
				return false, nil, nil
			}
			kid.signalMail()
			parent.refreshHolding()
			requireHoldingState(t, "empty signal", parent, false, false)
			if mail.peekCount(kid.rec.WSKey) != 1 || len(kid.mailC) != 1 {
				t.Fatal("parent must peek and leave the stale signal for the child")
			}
			mail.deliverFrom(kid.rec.WSKey, "peer", "pending")
			parent.refreshHolding()
			requireHoldingState(t, "new mail sharing the watch signal", parent, true, false)
			if len(kid.mailC) != 1 {
				t.Fatal("parent consumed the child's watch signal")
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

func newHoldingGrandchild(t *testing.T, mail LeadMail) (*Runner, *conv, *conv, *conv) {
	t.Helper()
	r, parent, child, _ := newHoldingPair(t, mail)
	childRef := ParentRef{Kind: ParentConversation, ReplyID: child.rec.ReplyID}
	grandchild := &conv{
		r:     r,
		dir:   t.TempDir(),
		rec:   Record{ReplyID: "grand-1", WSKey: "grand-key", Root: r.opts.Dir, Parent: &childRef},
		mailC: make(chan struct{}, 1),
	}
	r.convs[grandchild.rec.ReplyID] = grandchild
	r.indexChildLocked(grandchild.rec)
	return r, parent, child, grandchild
}

type drainErrMail struct {
	*guardedPeekMail
	drainErr error
}

func (m *drainErrMail) Drain(root, key string, relation func(string) string) ([]ClaimedMail, error) {
	if m.drainErr != nil {
		return nil, m.drainErr
	}
	return m.guardedPeekMail.Drain(root, key, relation)
}

func TestHoldingCompactionMailDrainRevalidates(t *testing.T) {
	failPeek := func(mail *guardedPeekMail, fail bool) {
		mail.mu.Lock()
		defer mail.mu.Unlock()
		if !fail {
			mail.peekHook = nil
			return
		}
		mail.peekHook = func(string, string) (bool, []string, error) {
			return true, nil, errors.New("peek failed")
		}
	}
	consumeMailSignal := func(t *testing.T, k *conv) {
		t.Helper()
		if len(k.mailC) != 1 {
			t.Fatalf("mail signal len=%d, want 1", len(k.mailC))
		}
		<-k.mailC
		k.mailChanged()
	}

	for _, name := range []string{"failed peek", "no peeker"} {
		t.Run("parent alone observed "+name, func(t *testing.T) {
			var mail LeadMail = newFakeMail()
			if name == "failed peek" {
				guard := newGuardedPeekMail()
				failPeek(guard, true)
				mail = guard
			}
			_, parent, kid, _ := newHoldingPair(t, mail)
			parent.spawnC = make(chan struct{}, 1)
			kid.turn, kid.compactInternalTurn = true, true
			kid.refreshHolding()
			kid.signalMail()
			parent.refreshHolding()
			requireHoldingState(t, "unverified signal", parent, true, false)
			consumeMailSignal(t, kid)
			refreshAfterSpawnSignal(t, parent)
			requireHoldingState(t, "empty drain", parent, false, false)
		})
	}

	t.Run("advisory pendingDuringTurn clears after empty drain", func(t *testing.T) {
		mail := newGuardedPeekMail()
		_, parent, child, kid := newHoldingGrandchild(t, mail)
		kid.turn = true
		kid.compactInternalTurn = true
		failPeek(mail, true)
		kid.signalMail()
		kid.refreshHolding()
		kid.mu.Lock()
		pending := kid.pendingDuringTurn
		kid.mu.Unlock()
		if !pending {
			t.Fatal("peek failure did not publish pendingDuringTurn")
		}
		child.refreshHolding()
		requireHoldingState(t, "child while advisory pending", child, true, false)
		parent.refreshHolding()
		requireHoldingState(t, "parent while advisory pending", parent, true, false)
		if len(kid.mailC) != 1 {
			t.Fatalf("peek failure consumed original mail signal: len=%d", len(kid.mailC))
		}

		failPeek(mail, false)
		consumeMailSignal(t, kid)
		kid.mu.Lock()
		pending = kid.pendingDuringTurn
		kid.mu.Unlock()
		if pending {
			t.Fatal("empty successful drain left stale pendingDuringTurn")
		}
		child.refreshHolding()
		if child.holding {
			t.Fatal("child still holds after advisory mail revalidated, losing TurnDone")
		}
		parent.refreshHolding()
		requireHoldingState(t, "parent after advisory revalidated", parent, false, false)
	})

	t.Run("idle stale holding clears and notifies", func(t *testing.T) {
		mail := newGuardedPeekMail()
		r, _, child, kid := newHoldingGrandchild(t, mail)
		failPeek(mail, true)
		kid.signalMail()
		kid.refreshHolding()
		requireHoldingState(t, "idle kid after peek failure", kid, true, false)
		child.refreshHolding()
		requireHoldingState(t, "child with stale idle hold", child, true, false)
		if len(kid.mailC) != 1 {
			t.Fatalf("peek failure consumed original mail signal: len=%d", len(kid.mailC))
		}

		var emitted []State
		stop := r.Watch(func(st State) { emitted = append(emitted, st) })
		defer stop()
		failPeek(mail, false)
		consumeMailSignal(t, kid)
		requireHoldingState(t, "idle kid after empty drain", kid, false, false)
		child.refreshHolding()
		requireHoldingState(t, "child after idle hold cleared", child, false, false)
		if len(emitted) != 1 || emitted[0].ID != kid.rec.ReplyID || emitted[0].Holding {
			t.Fatalf("watched emissions = %+v, want one cleared state for %s", emitted, kid.rec.ReplyID)
		}
	})

	t.Run("drain error retains hold", func(t *testing.T) {
		mail := &drainErrMail{guardedPeekMail: newGuardedPeekMail(), drainErr: errors.New("drain failed")}
		_, _, child, kid := newHoldingGrandchild(t, mail)
		kid.turn = true
		kid.compactInternalTurn = true
		failPeek(mail.guardedPeekMail, true)
		kid.signalMail()
		kid.refreshHolding()
		child.refreshHolding()
		requireHoldingState(t, "child before failed drain", child, true, false)

		failPeek(mail.guardedPeekMail, false)
		consumeMailSignal(t, kid)
		kid.mu.Lock()
		pending := kid.pendingDuringTurn
		kid.mu.Unlock()
		if !pending {
			t.Fatal("failed drain cleared pendingDuringTurn")
		}
		child.refreshHolding()
		requireHoldingState(t, "child after failed drain", child, true, false)
	})

	t.Run("real pending work stays held", func(t *testing.T) {
		mail := newGuardedPeekMail()
		_, _, child, kid := newHoldingGrandchild(t, mail)
		kid.bgTasks = 1
		failPeek(mail, true)
		kid.signalMail()
		kid.refreshHolding()
		requireHoldingState(t, "kid with bg work and peek failure", kid, true, false)
		child.refreshHolding()
		requireHoldingState(t, "child with kid bg work", child, true, false)

		failPeek(mail, false)
		consumeMailSignal(t, kid)
		requireHoldingState(t, "kid with bg work after drain", kid, true, true)
		child.refreshHolding()
		requireHoldingState(t, "child with kid bg work after drain", child, true, false)
	})

	t.Run("lead skips derived refresh", func(t *testing.T) {
		mail := newGuardedPeekMail()
		r, parent, _, _ := newHoldingGrandchild(t, mail)
		leadRef := ParentRef{Kind: ParentConversation, ReplyID: parent.rec.ReplyID}
		lead := &conv{
			r:       r,
			dir:     t.TempDir(),
			rec:     Record{ReplyID: "lead-hosted", WSKey: "lead-key", Root: r.opts.Dir, Lead: true, Parent: &leadRef},
			mailC:   make(chan struct{}, 1),
			holding: true,
		}
		r.convs[lead.rec.ReplyID] = lead
		var emitted []State
		stop := r.Watch(func(st State) { emitted = append(emitted, st) })
		defer stop()
		lead.signalMail()
		consumeMailSignal(t, lead)
		if !lead.holding {
			t.Fatal("lead was refreshed by empty worker drain")
		}
		if len(emitted) != 0 {
			t.Fatalf("lead emitted watched states: %+v", emitted)
		}
	})
}
