package wsagent

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type errorMailPeeker struct{ *fakeMail }

func (m *errorMailPeeker) PeekMailSenders(_, _ string) ([]string, error) {
	return nil, errors.New("peek failed")
}

func TestResidentChildParkUnparkAndClose(t *testing.T) {
	t.Parallel()
	h, got := agentHarness(t, func(o *Options) { o.ParkIdleChildren = true })
	r := h.runner
	parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	child, proc := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "workdir-write"})
	ref := ParentRef{Kind: ParentConversation, ReplyID: parent}
	check := func(want *conv) {
		t.Helper()
		r.mu.Lock()
		defer r.mu.Unlock()
		kids, exists := r.residentChildren[ref]
		if exists != (want != nil) || kids[child] != want || r.convs[child] != want {
			t.Fatalf("bucket exists=%v child=%p resident=%p, want %p", exists, kids[child], r.convs[child], want)
		}
		if !r.childrenIndex[ref][child] || r.residentChildren[leadParent][parent] != r.convs[parent] {
			t.Fatal("lost historical child edge or resident parent")
		}
	}
	first := r.resident(child)
	if first == nil {
		t.Fatal("running child missing")
	}
	rec := first.record()
	check(first)
	proc.reply("finished")
	wstestutil.Wait(t, "child completion mailed", func() (bool, string) {
		n := len(got.forRecipient(parent))
		return n == 1, fmt.Sprintf("mails=%d", n)
	})
	h.asleep(child)
	wstestutil.Wait(t, "child parked", func() (bool, string) {
		return r.isParked(child), "child still resident"
	})
	check(nil)

	if _, err := r.Send(child, "resume"); err != nil {
		t.Fatal(err)
	}
	second := r.resident(child)
	if second == nil || second == first {
		t.Fatal("unpark did not publish a new incarnation")
	}
	check(second)
	// Late cleanup from the parked loop must leave its replacement intact.
	r.mu.Lock()
	r.removeResidentLocked(first, rec)
	r.mu.Unlock()
	check(second)
	if _, err := r.CloseConversation(child); err != nil {
		t.Fatal(err)
	}
	check(nil)
}

func TestResidentChildHoldingIgnoresHistoryAndRechecksMail(t *testing.T) {
	t.Parallel()
	mail := newPeekingMail()
	ref := ParentRef{Kind: ParentConversation, ReplyID: "parent"}
	r := &Runner{opts: Options{Mail: mail}, convs: map[string]*conv{}}
	parent := &conv{r: r, dir: t.TempDir(), rec: Record{ReplyID: ref.ReplyID, WSKey: "key", Parent: &leadParent}, mailC: make(chan struct{}, 1), bgTasks: 1}
	child := &conv{r: r, dir: t.TempDir(), rec: Record{ReplyID: "child", Parent: &ref, TurnOpen: true}}
	// Deliberately disjoint fixtures expose a scan of either history or all
	// conversations, including when the resident bucket becomes empty.
	historical := &conv{r: r, dir: t.TempDir(), rec: Record{ReplyID: "old", Parent: &ref, TurnOpen: true}}
	r.convs[ref.ReplyID] = parent
	r.convs["child"] = child
	r.convs["old"] = historical
	r.indexChildLocked(historical.rec)
	r.trackResidentChildLocked(child)

	parent.signalMail()
	parent.refreshHolding()
	if !parent.holding || parent.holdingShell || mail.peekCount("key") != 0 {
		t.Fatal("active child should settle holding before checking a stale signal")
	}
	// Completion mail lands behind the already buffered watch signal.
	mail.deliverFrom("key", "child", "done")
	r.flushParentChildMail(ref.ReplyID)
	child.rec.TurnOpen = false
	parent.refreshHolding()
	if !parent.holding || parent.holdingShell || mail.peekCount("key") != 1 || len(parent.mailC) != 1 {
		t.Fatal("pending child mail lost or consumed after child settlement")
	}
	if got, err := mail.Drain(parent.rec.Root, parent.rec.WSKey, nil); err != nil || len(got) != 1 || got[0].Text != "done" {
		t.Fatalf("pending child mail = %+v, err=%v", got, err)
	}
	r.removeResidentLocked(child, child.rec)
	parent.refreshHolding()
	if !parent.holding || !parent.holdingShell {
		t.Fatal("historical child or stale signal suppressed shell-only holding")
	}
	parent.bgTasks = 0
	parent.refreshHolding()
	if parent.holding || parent.holdingShell {
		t.Fatal("empty resident bucket retained holding")
	}
}

func TestDerivedHoldingEdges(t *testing.T) {
	t.Parallel()

	parentRef := ParentRef{Kind: ParentConversation, ReplyID: "parent-conv"}
	leadRef := ParentRef{Kind: ParentLead, ReplyID: "lead-1"}

	cases := []struct {
		name      string
		setup     func(t *testing.T, r *Runner, c *conv, jobs *fakeExecJobs)
		wantHold  bool
		wantShell bool
		// wantActivityOpen expects the first refresh to open the persisted
		// active-time union segment (ActivityStartedAt set). Opening a
		// segment is itself a change notification, independent of the
		// holding flags: a running turn (c.turn) suppresses both flags
		// while bgTasks/exec still open the segment.
		wantActivityOpen bool
	}{
		{
			name:      "clean idle child",
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "hosted lead stays false across all holding signals and open child",
			setup: func(t *testing.T, r *Runner, c *conv, jobs *fakeExecJobs) {
				c.rec.Lead = true
				c.rec.Parent = nil
				c.bgTasks = 1
				timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
				t.Cleanup(func() { timer.Stop() })
				c.bgGraceTimer = timer
				jobs.set(c.rec.ReplyID, 1)
				c.heldExec = 1
				c.rec.Queued = []QueuedInput{{Text: "exec", Exec: true}}
				c.rec.Mail = []string{"pending mail"}
				c.mailDebounce.armed.Store(true)
				c.signalMail()
				c.steered = []steeredReport{{Text: "s"}}
				c.rec.Reports = []string{"rep"}
				c.cutoverNudge = "cutover"
				c.cutoverInstructing = true
				c.summaryPending = &pendingRotation{}
				c.compactPending = &compactRequest{resume: true}
				c.compacting = true
				c.compactResume = true
				kid := &conv{
					r:   r,
					dir: t.TempDir(),
					rec: Record{ReplyID: "kid", Parent: &ParentRef{Kind: ParentConversation, ReplyID: c.rec.ReplyID}, TurnOpen: true},
				}
				r.convs[kid.rec.ReplyID] = kid
				r.indexChildLocked(kid.rec)
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "closed child clears holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, jobs *fakeExecJobs) {
				c.closed = true
				c.bgTasks = 1
				jobs.set(c.rec.ReplyID, 1)
				c.rec.Mail = []string{"m"}
				c.steered = []steeredReport{{Text: "s"}}
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "running turn clears holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, jobs *fakeExecJobs) {
				c.turn = true
				c.bgTasks = 1
				jobs.set(c.rec.ReplyID, 1)
				c.rec.Mail = []string{"m"}
				c.steered = []steeredReport{{Text: "s"}}
			},
			wantHold:  false,
			wantShell: false,
			// No holding flags (the running turn suppresses them), but
			// bgTasks and the owned exec job open a union segment, so
			// the first refresh must still report a change.
			wantActivityOpen: true,
		},
		{
			name:             "bgTasks sets holdingShell",
			setup:            func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.bgTasks = 1 },
			wantHold:         true,
			wantShell:        true,
			wantActivityOpen: true,
		},
		{
			name: "bgGraceTimer sets holdingShell",
			setup: func(t *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
				t.Cleanup(func() { timer.Stop() })
				c.bgGraceTimer = timer
			},
			wantHold:  true,
			wantShell: true,
		},
		{
			name:             "ownsLiveExec sets holdingShell",
			setup:            func(_ *testing.T, _ *Runner, c *conv, jobs *fakeExecJobs) { jobs.set(c.rec.ReplyID, 1) },
			wantHold:         true,
			wantShell:        true,
			wantActivityOpen: true,
		},
		{
			name: "mixed shell and mail clears holdingShell",
			setup: func(_ *testing.T, _ *Runner, c *conv, jobs *fakeExecJobs) {
				jobs.set(c.rec.ReplyID, 1)
				c.rec.Mail = []string{"m"}
			},
			wantHold:         true,
			wantShell:        false,
			wantActivityOpen: true,
		},
		{
			name:      "heldExec sets non-shell holding",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.heldExec = 1 },
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "wakeRefused clears heldExec holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.heldExec = 1
				c.wakeRefused = true
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "queued exec sets non-shell holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.rec.Queued = []QueuedInput{{Text: "exec", Exec: true}}
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "wakeRefused clears queued exec holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.rec.Queued = []QueuedInput{{Text: "exec", Exec: true}}
				c.wakeRefused = true
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "queued non-exec does not set holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.rec.Queued = []QueuedInput{{Text: "plain", Exec: false}}
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name:      "rec.Mail sets non-shell holding",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.rec.Mail = []string{"m"} },
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "wakeRefused clears rec.Mail holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.rec.Mail = []string{"m"}
				c.wakeRefused = true
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name:      "mailDebounce armed sets non-shell holding",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.mailDebounce.armed.Store(true) },
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "wakeRefused clears mailDebounce armed holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.mailDebounce.armed.Store(true)
				c.wakeRefused = true
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name:      "mailC signal without peeker sets non-shell holding",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.signalMail() },
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "wakeRefused clears mailC signal holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.signalMail()
				c.wakeRefused = true
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "stale mailC signal cleared when MailPeeker sees empty queue",
			setup: func(_ *testing.T, r *Runner, c *conv, _ *fakeExecJobs) {
				r.opts.Mail = newPeekingMail()
				c.signalMail()
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "mailC signal retained when MailPeeker sees pending sender",
			setup: func(_ *testing.T, r *Runner, c *conv, _ *fakeExecJobs) {
				pm := newPeekingMail()
				pm.deliverFrom(c.rec.WSKey, "peer", "hello")
				r.opts.Mail = pm
				c.signalMail()
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "mailC signal retained on MailPeeker error",
			setup: func(_ *testing.T, r *Runner, c *conv, _ *fakeExecJobs) {
				r.opts.Mail = &errorMailPeeker{fakeMail: newFakeMail()}
				c.signalMail()
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "steered sets non-shell holding even when wakeRefused",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.steered = []steeredReport{{Text: "s"}}
				c.wakeRefused = true
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "rec.Reports sets non-shell holding even when wakeRefused",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.rec.Reports = []string{"r"}
				c.wakeRefused = true
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name:      "cutoverNudge sets non-shell holding",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.cutoverNudge = "cut" },
			wantHold:  true,
			wantShell: false,
		},
		{
			name:      "cutoverInstructing sets non-shell holding",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.cutoverInstructing = true },
			wantHold:  true,
			wantShell: false,
		},
		{
			name:      "summaryPending without resume does not hold",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.summaryPending = &pendingRotation{} },
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "resume summaryPending sets non-shell holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.compactResume = true
				c.summaryPending = &pendingRotation{}
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "advisory-origin internal resume sets non-shell holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.compactResume = true
				c.compactResumeInternal = true
				c.compactOrigin = wslive.TriggerAuto
				c.summaryPending = &pendingRotation{}
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name:      "compactCutResume sets non-shell holding",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.compactCutResume = true },
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "compactPending resume sets non-shell holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.compactPending = &compactRequest{resume: true}
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "compactPending without resume does not hold",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.compactPending = &compactRequest{resume: false}
			},
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "compacting with compactResume sets non-shell holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.compacting = true
				c.compactResume = true
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name:      "compacting without compactResume does not hold",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.compacting = true },
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "compactCommand with compactResume sets non-shell holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.compactCommand = true
				c.compactResume = true
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "resuming command with daemon provenance sets non-shell holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.turnDaemonInternal = true
				c.compactCommand = true
				c.compactResume = true
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name: "true continuation with daemon provenance sets non-shell holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.turnDaemonInternal = true
				c.compactResume = true
				c.compactNote = "summary"
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name:      "compactCommand without compactResume does not hold",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.compactCommand = true },
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "compactNote with compactResume sets non-shell holding",
			setup: func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) {
				c.compactNote = "summary"
				c.compactResume = true
			},
			wantHold:  true,
			wantShell: false,
		},
		{
			name:      "compactNote without compactResume does not hold",
			setup:     func(_ *testing.T, _ *Runner, c *conv, _ *fakeExecJobs) { c.compactNote = "summary" },
			wantHold:  false,
			wantShell: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Fixed fake now: segment opens read exactly this epoch ms.
			const fakeNowMs int64 = 1_700_000_000_000
			jobs := newFakeExecJobs()
			r := &Runner{
				opts:  Options{Dir: t.TempDir(), Log: io.Discard, Now: func() time.Time { return time.UnixMilli(fakeNowMs).UTC() }},
				convs: map[string]*conv{},
			}
			r.BindExecJobs(jobs)
			c := &conv{
				r:   r,
				dir: t.TempDir(),
				rec: Record{
					ReplyID: "worker-1",
					WSKey:   "worker-key-1",
					Root:    r.opts.Dir,
					Parent:  &leadRef,
				},
				mailC: make(chan struct{}, 1),
			}
			r.convs[c.rec.ReplyID] = c
			if tc.setup != nil {
				tc.setup(t, r, c, jobs)
				r.ExecJobsChanged()
			}
			changed := c.refreshHolding()
			// A segment opening is a change notification even when both
			// holding flags stay false (running-turn case above).
			wantChanged := tc.wantHold || tc.wantShell || tc.wantActivityOpen
			if changed != wantChanged || c.holding != tc.wantHold || c.holdingShell != tc.wantShell {
				t.Fatalf("refreshHolding() changed=%v holding=%v holdingShell=%v activityStartedAt=%d, want changed=%v holding=%v holdingShell=%v",
					changed, c.holding, c.holdingShell, c.rec.ActivityStartedAt, wantChanged, tc.wantHold, tc.wantShell)
			}
			if tc.wantActivityOpen {
				if c.rec.ActivityStartedAt == 0 {
					t.Fatal("refreshHolding() did not open an activity segment")
				}
				// No case here opens via TurnStartedAt, so the segment
				// start is exactly the fake now.
				if c.rec.ActivityStartedAt != fakeNowMs {
					t.Fatalf("ActivityStartedAt=%d, want %d (fake now)", c.rec.ActivityStartedAt, fakeNowMs)
				}
			} else if c.rec.ActivityStartedAt != 0 {
				t.Fatalf("ActivityStartedAt=%d, want 0 (no union source active)", c.rec.ActivityStartedAt)
			}
			activityStartedAt := c.rec.ActivityStartedAt
			if c.refreshHolding() {
				t.Fatal("second refreshHolding() unexpectedly reported a change")
			}
			if c.rec.ActivityStartedAt != activityStartedAt {
				t.Fatalf("second refreshHolding() ActivityStartedAt=%d, want unchanged %d", c.rec.ActivityStartedAt, activityStartedAt)
			}
			st := c.state()
			if st.Holding != tc.wantHold || st.HoldingShell != (tc.wantHold && tc.wantShell) {
				t.Fatalf("state Holding=%v HoldingShell=%v, want %v/%v", st.Holding, st.HoldingShell, tc.wantHold, tc.wantShell)
			}
		})
	}

	// Open direct child (ParentConversation) edges and parent shellOnly suppression.
	childCases := []struct {
		name       string
		parentBG   int
		setupKid   func(kid *conv, jobs *fakeExecJobs)
		refreshKid bool
		wantHold   bool
		wantShell  bool
	}{
		{
			name:      "child TurnOpen",
			parentBG:  1,
			setupKid:  func(kid *conv, _ *fakeExecJobs) { kid.rec.TurnOpen = true },
			wantHold:  true,
			wantShell: false,
		},
		{
			name:      "child bare live turn",
			setupKid:  func(kid *conv, _ *fakeExecJobs) { kid.turn = true },
			wantHold:  false,
			wantShell: false,
		},
		{
			name: "child live turn with TurnOpen",
			setupKid: func(kid *conv, _ *fakeExecJobs) {
				kid.turn = true
				kid.rec.TurnOpen = true
			},
			wantHold: true,
		},
		{
			name: "child true continuation despite daemon provenance",
			setupKid: func(kid *conv, _ *fakeExecJobs) {
				kid.turn = true
				kid.rec.TurnOpen = true
				kid.turnDaemonInternal = true
			},
			wantHold: true,
		},
		{
			name: "child resuming command during turn",
			setupKid: func(kid *conv, _ *fakeExecJobs) {
				kid.turn = true
				kid.compactCommand = true
				kid.compactResume = true
			},
			refreshKid: true,
			wantHold:   true,
		},
		{
			name: "child resuming cut during turn",
			setupKid: func(kid *conv, _ *fakeExecJobs) {
				kid.turn = true
				kid.compactCutResume = true
			},
			refreshKid: true,
			wantHold:   true,
		},
		{
			name:     "child bgTasks",
			setupKid: func(kid *conv, _ *fakeExecJobs) { kid.bgTasks = 1 },
			wantHold: true,
		},
		{
			name:     "child derived holding",
			setupKid: func(kid *conv, _ *fakeExecJobs) { kid.holding = true },
			wantHold: true,
		},
		{
			name:     "child spawnPending",
			setupKid: func(kid *conv, _ *fakeExecJobs) { kid.spawnPending = true },
			wantHold: true,
		},
		{
			name:     "child ownsLiveExec",
			setupKid: func(kid *conv, jobs *fakeExecJobs) { jobs.set(kid.rec.ReplyID, 1) },
			wantHold: true,
		},
		{
			name:     "child queued",
			setupKid: func(kid *conv, _ *fakeExecJobs) { kid.rec.Queued = []QueuedInput{{Text: "q"}} },
			wantHold: true,
		},
		{
			name:     "child mail",
			setupKid: func(kid *conv, _ *fakeExecJobs) { kid.rec.Mail = []string{"m"} },
			wantHold: true,
		},
		{
			name:     "child reports",
			setupKid: func(kid *conv, _ *fakeExecJobs) { kid.rec.Reports = []string{"r"} },
			wantHold: true,
		},
		{
			name: "child reports ignored under cap-abort fence",
			setupKid: func(kid *conv, _ *fakeExecJobs) {
				kid.rec.Reports = []string{"r"}
				kid.compactCapAborted = &compactCapAbort{}
			},
			wantHold: false,
		},
		{
			name:     "child unsettled sends",
			setupKid: func(kid *conv, _ *fakeExecJobs) { kid.sends = 2; kid.settled.mark = 1 },
			wantHold: true,
		},
		{
			name: "child wakeRefused clears queued/mail/reports/sends child hold",
			setupKid: func(kid *conv, _ *fakeExecJobs) {
				kid.wakeRefused = true
				kid.rec.Queued = []QueuedInput{{Text: "q"}}
				kid.rec.Mail = []string{"m"}
				kid.rec.Reports = []string{"r"}
				kid.sends = 2
			},
			wantHold: false,
		},
		{
			name: "closed child ignored even with TurnOpen",
			setupKid: func(kid *conv, _ *fakeExecJobs) {
				kid.closed = true
				kid.rec.TurnOpen = true
			},
			wantHold: false,
		},
		{
			name: "parkedOut child ignored even with TurnOpen",
			setupKid: func(kid *conv, _ *fakeExecJobs) {
				kid.parkedOut = true
				kid.rec.TurnOpen = true
				kid.rec.Reports = []string{"r"}
			},
			wantHold: false,
		},
		{
			name: "grandchild alone does not hold grandparent",
			setupKid: func(kid *conv, _ *fakeExecJobs) {
				kid.rec.Parent = &ParentRef{Kind: ParentConversation, ReplyID: "other-parent"}
				kid.rec.TurnOpen = true
			},
			wantHold: false,
		},
	}

	for _, tc := range childCases {
		t.Run("child/"+tc.name, func(t *testing.T) {
			t.Parallel()
			r, parent, kid, jobs := newHoldingPair(t, nil)
			parent.bgTasks = tc.parentBG
			tc.setupKid(kid, jobs)
			r.ExecJobsChanged()
			if tc.refreshKid {
				kid.refreshHolding()
			}
			parent.refreshHolding()
			if parent.holding != tc.wantHold || parent.holdingShell != tc.wantShell {
				t.Fatalf("parent holding=%v holdingShell=%v, want %v/%v",
					parent.holding, parent.holdingShell, tc.wantHold, tc.wantShell)
			}
		})
	}

	t.Run("child/cap-abort fence lifted restores parent holding for retained reports", func(t *testing.T) {
		t.Parallel()
		jobs := newFakeExecJobs()
		r := &Runner{
			opts:  Options{Dir: t.TempDir(), Log: io.Discard, Now: time.Now},
			convs: map[string]*conv{},
		}
		r.BindExecJobs(jobs)
		parent := &conv{
			r:   r,
			dir: t.TempDir(),
			rec: Record{ReplyID: parentRef.ReplyID, WSKey: "parent-key", Root: r.opts.Dir, Parent: &leadRef},
		}
		kid := &conv{
			r:                 r,
			dir:               t.TempDir(),
			rec:               Record{ReplyID: "child-1", WSKey: "child-key", Root: r.opts.Dir, Parent: &parentRef, Reports: []string{"retained"}},
			compactCapAborted: &compactCapAbort{},
		}
		r.convs[parent.rec.ReplyID] = parent
		r.convs[kid.rec.ReplyID] = kid
		r.indexChildLocked(kid.rec)

		if parent.refreshHolding() || parent.holding || parent.holdingShell {
			t.Fatalf("fenced child unexpectedly held parent: holding=%v holdingShell=%v", parent.holding, parent.holdingShell)
		}

		kid.mu.Lock()
		kid.compactCapAborted = nil
		kid.mu.Unlock()
		if !parent.refreshHolding() || !parent.holding || parent.holdingShell {
			t.Fatalf("lifted fence did not restore parent holding: holding=%v holdingShell=%v", parent.holding, parent.holdingShell)
		}
	})
}

func TestDerivedHoldingHostedLeadRemainsFalse(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	got := &reports{}
	h.opts.ChildMail = h.recordChildMail(got)
	ex := newFakeExecJobs()
	h.execJobs = ex
	h.start()

	leadID, _ := h.runLead("lead task")
	leadConv := h.runner.conv(leadID)
	leadConv.do(func() { leadConv.endTurn("", false) })

	// Give the idle hosted lead both a running child and a live exec job.
	caller := LeadCaller(leadID, h.root, BackendClaude, h.opts.Config)
	if _, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{
		Prompt:    "child work",
		Tier:      "small",
		Authority: "read-only",
	}); err != nil {
		t.Fatalf("AgentSpawn: %v", err)
	}
	ex.set(leadID, 1)
	h.runner.ExecJobsChanged()
	leadConv.do(func() {})

	st, err := h.runner.Get(leadID)
	if err != nil {
		t.Fatalf("Get(lead): %v", err)
	}
	if st.Holding || st.HoldingShell {
		t.Fatalf("hosted lead State Holding=%v HoldingShell=%v, want false/false", st.Holding, st.HoldingShell)
	}
	snap, ok := h.runner.AgentRecord(leadID)
	if !ok || snap.Holding {
		t.Fatalf("hosted lead AgentRecord ok=%v Holding=%v, want true/false", ok, snap.Holding)
	}

	// Clearing exec jobs leaves safeStopSelfLocked unblocked by Holding even with an open child.
	ex.set(leadID, 0)
	h.runner.ExecJobsChanged()
	var safe, holding bool
	leadConv.do(func() {
		leadConv.mu.Lock()
		safe = leadConv.safeStopSelfLocked()
		holding = leadConv.holding
		leadConv.mu.Unlock()
	})
	if holding || !safe {
		t.Fatalf("hosted lead holding=%v safeStopSelf=%v, want false/true", holding, safe)
	}
}

func TestDerivedHoldingLoopTransitions(t *testing.T) {
	t.Run("wakeRefused clears pending mail holding without mail", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, nil)
		parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
		w, wp := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "worker", Tier: "small", Authority: "workdir-write"})
		wp.reply("initial")
		wstestutil.Wait(t, "initial turn settled", func() (bool, string) {
			rec := h.record(w)
			return !rec.TurnOpen && len(got.forRecipient(parent)) == 1, fmt.Sprintf("rec=%+v mails=%d", rec, len(got.forRecipient(parent)))
		})
		h.asleep(w)

		if _, err := h.runner.SetPermissionLevel(parent, PermissionReadOnly); err != nil {
			t.Fatalf("SetPermissionLevel(parent): %v", err)
		}
		if _, err := h.runner.Deliver(w, Delivery{Text: "refused wake"}); err != nil {
			t.Fatalf("Deliver(w): %v", err)
		}
		wstestutil.Wait(t, "wake refused clears derived holding", func() (bool, string) {
			st := h.state(w)
			snap, ok := h.runner.AgentRecord(w)
			return ok && !st.Process && strings.Contains(st.Error, "above the parent's current level read-only") && !st.Holding && !st.HoldingShell && !snap.Holding,
				fmt.Sprintf("st=%+v snapHolding=%v", st, snap.Holding)
		})
		h.runner.conv(w).do(func() {})
		if len(got.forRecipient(parent)) != 1 {
			t.Fatalf("refused wake unexpectedly mailed parent: %+v", got.forRecipient(parent))
		}
	})

	t.Run("compaction pending suppresses interim TurnDone until continuation completes", func(t *testing.T) {
		t.Parallel()
		b := &wsCompactBackend{}
		got := &reports{}
		runner, _ := newMultiHarnessSlotRunner(t, t.TempDir(), nil, t.TempDir(), map[string]Backend{BackendClaude: b}, func(opts *Options) {
			opts.ChildMail = got.add
		})
		lead, err := runner.CreateLead(BackendClaude, t.TempDir(), LeadOptions{Model: "fixture-model"})
		if err != nil {
			t.Fatalf("CreateLead: %v", err)
		}
		worker, err := runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendClaude),
			Root:               lead.Root,
			Prompt:             "compact task",
			Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
			spawnerBackend:     BackendClaude,
			PermissionLevel:    PermissionReadOnly,
			delegatedAuthority: true,
		})
		if err != nil {
			t.Fatalf("Spawn: %v", err)
		}
		wstestutil.Wait(t, "worker initial prompt", func() (bool, string) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if len(b.procs) == 0 {
				return false, "no proc"
			}
			sends, _ := b.procs[0].sent()
			return len(sends) == 1, fmt.Sprintf("sends=%d", len(sends))
		})
		b.mu.Lock()
		p1 := b.procs[0]
		b.mu.Unlock()
		p1.events <- Event{SessionID: "sess-1", TurnStart: true}
		p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "interim before rotation", Final: true}}

		c := runner.conv(worker.ID)
		rotGate := newGate(t, func() { b.setOnStart(nil) })
		b.setOnStart(rotGate.wait)
		if res := runner.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
			t.Fatalf("Compact = %+v, want queued", res)
		}
		p1.events <- Event{TurnEnd: true}
		rotGate.awaitEntered(t)

		st, err := runner.Get(worker.ID)
		if err != nil {
			t.Fatalf("Get(worker): %v", err)
		}
		if !st.Holding || st.HoldingShell {
			t.Fatalf("during pending rotation Holding=%v HoldingShell=%v, want true/false", st.Holding, st.HoldingShell)
		}
		if mails := got.list(); len(mails) != 0 {
			t.Fatalf("premature child mail before rotation: %+v", mails)
		}

		rotGate.release()
		wstestutil.Wait(t, "continuation prompt sent", func() (bool, string) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if len(b.procs) < 2 {
				return false, "rotation proc not started"
			}
			sends, _ := b.procs[len(b.procs)-1].sent()
			return len(sends) == 1 && strings.Contains(sends[0], "Continue the work that was pending."), fmt.Sprintf("sends=%v", sends)
		})
		b.mu.Lock()
		p2 := b.procs[len(b.procs)-1]
		b.mu.Unlock()
		p2.events <- Event{TurnStart: true}
		p2.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "post-compact done", Final: true}}
		p2.events <- Event{TurnEnd: true}

		wstestutil.Wait(t, "single child mail after continuation", func() (bool, string) {
			mails := got.forRecipient(lead.ID)
			return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
		})
		m := got.forRecipient(lead.ID)[0]
		if m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker.ID || m.env.Content != "post-compact done" {
			t.Fatalf("child mail = %+v", m)
		}
		// The child checkpoints its result after the mailbox accepts it.
		if !c.do(func() {}) {
			t.Fatal("worker loop ended before continuation settlement")
		}
		st, err = runner.Get(worker.ID)
		if err != nil || st.Holding || st.HoldingShell {
			t.Fatalf("post-continuation State=%+v err=%v", st, err)
		}
		snap, ok := runner.AgentRecord(worker.ID)
		if !ok || snap.Holding {
			t.Fatalf("post-continuation AgentRecord ok=%v Holding=%v", ok, snap.Holding)
		}
		rec, ok := runner.RecordByReplyID(worker.ID)
		if !ok || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			t.Fatalf("post-continuation Record=%+v ok=%v", rec, ok)
		}
	})

	t.Run("cap-fenced direct child reports allow parent TurnDone and recovery lifts fence", func(t *testing.T) {
		t.Parallel()
		baseNow := time.Now()
		var skew atomic.Int64
		h, got := agentHarness(t, func(o *Options) {
			o.Now = func() time.Time { return baseNow.Add(time.Duration(skew.Load())) }
		})
		parent, parentProc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
		child, childProc := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "workdir-write"})

		const retained = "retained child report"
		childConv := h.runner.conv(child)
		childConv.do(func() {
			childConv.update(func(rec *Record) { rec.Reports = append(rec.Reports, retained) })
			childConv.compactTurnRotations = compactTurnRotationCap
			childConv.compactHardHandled, childConv.compactHardAbort = true, true
			childConv.handle(Event{TurnEnd: true})
		})
		skew.Add(int64(time.Second))

		var steered []string
		wstestutil.Wait(t, "parent steered child cap-abort notice", func() (bool, string) {
			steered, _ = parentProc.steered()
			return len(steered) == 1 && strings.Contains(steered[0], "compaction rotation cap reached"),
				fmt.Sprintf("steered=%q", steered)
		})
		parentProc.events <- Event{SteerAnswer: &SteerAnswer{}}
		parentProc.events <- Event{UserTaken: steered[0]}
		parentProc.reply("parent normal reply")

		wstestutil.Wait(t, "parent delivers TurnDone while direct child is cap-fenced", func() (bool, string) {
			st := h.state(parent)
			snap, ok := h.runner.AgentRecord(parent)
			leads := got.lead()
			return ok && !st.Holding && !st.HoldingShell && !snap.Holding && len(leads) == 1,
				fmt.Sprintf("st=%+v snapHolding=%v leads=%+v", st, snap.Holding, leads)
		})
		if gotMsg := got.lead()[0]; gotMsg.env.Content != "parent normal reply" {
			t.Fatalf("parent lead mail = %+v", gotMsg)
		}
		childConv.doT(t, func(failf func(string, ...any)) {
			childConv.mu.Lock()
			fenced := childConv.compactCapAborted != nil
			childConv.mu.Unlock()
			if !fenced || !slices.Equal(childConv.record().Reports, []string{retained}) {
				failf("fenced=%v reports=%q", fenced, childConv.record().Reports)
			}
		})

		const recovery = "parent recovery after fence"
		if _, err := h.runner.Deliver(child, Delivery{From: parent, Text: recovery}); err != nil {
			t.Fatalf("Deliver(child): %v", err)
		}
		sent := childProc.nextSent(t)
		if !strings.Contains(sent, retained) || !strings.Contains(sent, recovery) {
			t.Fatalf("recovery turn missing retained report or prompt: %q", sent)
		}
		childConv.doT(t, func(failf func(string, ...any)) {
			childConv.mu.Lock()
			fenced := childConv.compactCapAborted != nil
			childConv.mu.Unlock()
			if fenced || len(childConv.record().Reports) != 0 {
				failf("fence did not lift: fenced=%v reports=%q", fenced, childConv.record().Reports)
			}
		})
		childProc.reply("child recovered")
		wstestutil.Wait(t, "parent receives recovered child reply", func() (bool, string) {
			mails := got.forRecipient(parent)
			return len(mails) == 2 && mails[1].env.Content == "child recovered", fmt.Sprintf("mails=%+v", mails)
		})
	})
}

func TestDerivedHoldingBgGraceExpiryClearsWithoutMail(t *testing.T) {
	restoreGrace := bgResumeGrace
	bgResumeGrace = 40 * time.Millisecond
	t.Cleanup(func() { bgResumeGrace = restoreGrace })

	h, got := agentHarness(t, nil)
	a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "bg task", Tier: "small", Authority: "workdir-write"})
	one, zero := 1, 0
	c := h.runner.conv(a)
	var signal chan struct{}
	var mark uint64
	c.do(func() { signal, mark = c.settleC, c.turnMark })
	ap.events <- Event{BackgroundTasks: &one}
	ap.reply("background started")
	wstestutil.WaitSignal(t, "background interim turn settled", signal)
	c.doT(t, func(failf func(string, ...any)) {
		if c.settled.mark != mark || c.settled.Status != TurnDone || c.settled.Message != "background started" {
			failf("background interim settlement = %+v", c.settled)
		}
	})

	wstestutil.Wait(t, "idle child holds shell for bgTasks", func() (bool, string) {
		st := h.state(a)
		return st.Status == StatusIdle && st.Holding && st.HoldingShell, fmt.Sprintf("st=%+v", st)
	})
	if len(got.list()) != 0 {
		t.Fatalf("unexpected TurnDone mail while bgTasks>0: %+v", got.list())
	}

	ap.events <- Event{BackgroundTasks: &zero}
	wstestutil.Wait(t, "bgGrace expiry clears holdingShell without fallback mail", func() (bool, string) {
		st := h.state(a)
		snap, ok := h.runner.AgentRecord(a)
		return ok && !st.Holding && !st.HoldingShell && !snap.Holding, fmt.Sprintf("st=%+v snapHolding=%v", st, snap.Holding)
	})
	h.runner.conv(a).do(func() {})
	if len(got.list()) != 0 {
		t.Fatalf("bgGrace expiry synthesized fallback mail: %+v", got.list())
	}
	if rec := h.record(a); rec.TurnOpen || rec.LastTurn != nil || rec.Voided != mark {
		t.Fatalf("settled record = %+v", rec)
	}
}
