package wsagent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// curlApprovalCall is a prepared ws/curl request that needs an approval: its
// preflight asks, and its check follows the grant it got.
type curlApprovalCall struct {
	*curlTestTransfer
	ask      wsdashboard.CurlApproval
	grant    atomic.Pointer[wsdashboard.CurlApprovalResult]
	released atomic.Int32
	sent     chan wsdashboard.CurlAudit
	// preflight, when set, replaces asking.
	preflight func(context.Context) (wsdashboard.CurlApprovalResult, error)
}

func newCurlApprovalCall(slot, digest string) *curlApprovalCall {
	x := &curlApprovalCall{curlTestTransfer: newCurlTestTransfer(), ask: approvalTestAsk(slot, digest), sent: make(chan wsdashboard.CurlAudit, 4)}
	x.ask.Facts.Target += "?token=query-secret"
	return x
}

func (x *curlApprovalCall) request(owner string, gen uint64, wait time.Duration) CurlJobRequest {
	req := x.curlTestTransfer.request(owner, gen, wait)
	req.Prepare = func(s wsdashboard.CurlSession, _ wsdashboard.CurlRequest) (wsdashboard.CurlTransfer, error) {
		x.prepared.Add(1)
		return wsdashboard.CurlTransfer{
			Preflight: func(ctx context.Context) (wsdashboard.CurlApprovalResult, error) {
				if x.preflight != nil {
					return x.preflight(ctx)
				}
				res, err := s.RequestApproval(x.ask)
				if release := res.Release; release != nil {
					res.Release = func() {
						x.released.Add(1)
						release()
					}
					x.grant.Store(&res)
				}
				return res, err
			},
			Check: func() error {
				if g := x.grant.Load(); g != nil && !g.Granted(x.ask.Facts.SlotID) {
					return errCurlTestRevoked
				}
				return nil
			},
			Run: x.run,
		}, nil
	}
	audit := req.Audit
	req.Audit = func(res CurlJobResult, sent wsdashboard.CurlAudit) {
		x.sent <- sent
		audit(res, sent)
	}
	return req
}

// pending requires that the call ends without a job.
func (x *curlApprovalCall) pending(t *testing.T, r *Runner, owner string, gen uint64, wait time.Duration) string {
	t.Helper()
	res, err := r.RunCurlJob(context.Background(), x.request(owner, gen, wait))
	if err != nil || res.State != CurlJobPending || res.ApprovalID == "" || res.JobID != "" || res.Error != "" {
		t.Fatalf("call that needs an approval = %+v, %v", res, err)
	}
	if x.runs.Load() != 0 || x.grant.Load() != nil {
		t.Fatal("the request was sent before its approval")
	}
	audit := x.awaitAudit(t)
	if audit.State != CurlJobPending || audit.ApprovalID != res.ApprovalID || audit.JobID != "" {
		t.Fatalf("audit = %+v", audit)
	}
	if sent := receiveResearch(t, "audited target", x.sent); sent != (wsdashboard.CurlAudit{Method: "GET", Host: "example.test", Path: "/a"}) {
		t.Fatalf("audited request = %+v", sent)
	}
	x.requireNoAudit(t, "pending call")
	requireNoCurlPreflight(t, r)
	if jobs, err := r.CurlList(owner, gen); err != nil || len(jobs) != 0 {
		t.Fatalf("a pending call left jobs: %+v, %v", jobs, err)
	}
	return res.ApprovalID
}

func requireNoCurlPreflight(t *testing.T, r *Runner) {
	t.Helper()
	r.curlJobs.mu.Lock()
	defer r.curlJobs.mu.Unlock()
	if n := len(r.curlJobs.preflights); n != 0 {
		t.Fatalf("%d sessions still hold a preflight slot", n)
	}
}

func TestCurlApprovalPendingCallCreatesNoJob(t *testing.T) {
	t.Parallel()
	for _, wait := range []time.Duration{0, curlTestWait} {
		t.Run(wait.String(), func(t *testing.T) {
			f := newApprovalFixture(t)
			x := newCurlApprovalCall(f.slot, "d")
			id := x.pending(t, f.r, "child", 0, wait)
			if n := f.timers.armed(curlTestWait); n != 0 {
				t.Fatalf("a pending call waits: %d timer(s)", n)
			}
			f.requireHolds("child", 1)
			if again := x.pending(t, f.r, "child", 0, wait); again != id {
				t.Fatalf("the repeated call opened %s, want %s", again, id)
			}
			f.approve(id)

			call := startCurlTestCall(f.r, context.Background(), x.request("child", 0, wait))
			wstestutil.WaitSignal(t, "approved request sent", x.entered)
			if x.released.Load() != 0 {
				t.Fatal("the approval ended before the request did")
			}
			if wait == 0 {
				reply := receiveResearch(t, "detached reply", call)
				if reply.err != nil || reply.res.State != CurlJobRunning || reply.res.ApprovalID != "" {
					t.Fatalf("approved call = %+v", reply)
				}
				j := curlTestJob(t, f.r, reply.res.JobID)
				x.finish <- curlOK("body")
				wstestutil.WaitSignal(t, "job reported", j.released)
				if n := len(f.notices("child", reply.res.JobID)); n != 1 {
					t.Fatalf("completion notices = %d", n)
				}
				if res := requireCurlJobState(t, f.r, "child", 0, reply.res.JobID, CurlJobCompleted); res.Body != "body" {
					t.Fatalf("result = %+v", res)
				}
			} else {
				x.finish <- curlOK("body")
				if reply := receiveResearch(t, "reply", call); reply.err != nil || reply.res.State != CurlJobCompleted || reply.res.Body != "body" {
					t.Fatalf("approved call = %+v", reply)
				}
			}
			if res := x.awaitAudit(t); res.State != CurlJobCompleted || res.ApprovalID != "" {
				t.Fatalf("audit = %+v", res)
			}
			if n := x.released.Load(); n != 1 || x.runs.Load() != 1 {
				t.Fatalf("released %d times over %d runs", n, x.runs.Load())
			}
			if x.grant.Load().Granted(f.slot) {
				t.Fatal("the settled request kept its approval")
			}
			f.requireHolds("child", 0)
			requireNoCurlPreflight(t, f.r)
			if next := f.pending("child", "d"); next == id {
				t.Fatal("the used approval was opened again")
			}
		})
	}
}

// An approval that ends while its request runs withholds the response, whether
// the watch or the last check sees it.
func TestCurlApprovalEndedMidTransferWithholdsTheResponse(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*approvalFixture){
		"slot changed": func(f *approvalFixture) { f.r.InvalidateCurlApprovals(f.slot) },
		"approver lost the grant": func(f *approvalFixture) {
			f.r.curlSlotsRevoked("lead", []string{f.slot}, nil)
		},
	} {
		for _, seen := range []string{"watch", "last check"} {
			t.Run(name+" "+seen, func(t *testing.T) {
				f := newApprovalFixture(t)
				x := newCurlApprovalCall(f.slot, "d")
				f.approve(x.pending(t, f.r, "child", 0, 0))
				res, err := f.r.RunCurlJob(context.Background(), x.request("child", 0, 0))
				if err != nil || res.State != CurlJobRunning {
					t.Fatalf("approved call = %+v, %v", res, err)
				}
				wstestutil.WaitSignal(t, "approved request sent", x.entered)
				j := curlTestJob(t, f.r, res.JobID)
				end(f)
				if seen == "watch" {
					f.timers.fire(t, curlCheckEvery)
					wstestutil.WaitSignal(t, "request canceled", x.canceled)
				} else {
					x.finish <- curlOK("body-secret")
				}
				wstestutil.WaitSignal(t, "job reported", j.released)
				got := requireCurlJobState(t, f.r, "child", 0, res.JobID, CurlJobFailed)
				if got.Body != "" || len(got.Headers) != 0 || got.Error == "" {
					t.Fatalf("withheld result = %+v", got)
				}
				if audit := x.awaitAudit(t); audit.State != CurlJobFailed || x.released.Load() != 1 {
					t.Fatalf("audit = %+v, released %d times", audit, x.released.Load())
				}
				if texts := f.notices("child", res.JobID); len(texts) != 1 || strings.Contains(texts[0], "secret") {
					t.Fatalf("completion notices = %q", texts)
				}
			})
		}
	}
}

func TestCurlApprovalPreflightFailureLeavesNothing(t *testing.T) {
	t.Parallel()
	failed := errors.New("the file changed")
	for name, tc := range map[string]struct {
		answer   func(f *approvalFixture, cancel func()) (wsdashboard.CurlApprovalResult, error)
		granted  bool
		want     error
		unfenced func(f *approvalFixture)
	}{
		"error": {want: failed, answer: func(*approvalFixture, func()) (wsdashboard.CurlApprovalResult, error) {
			return wsdashboard.CurlApprovalResult{}, failed
		}},
		"error with a grant": {want: failed, granted: true, answer: func(*approvalFixture, func()) (wsdashboard.CurlApprovalResult, error) {
			return wsdashboard.CurlApprovalResult{Granted: func(string) bool { return true }}, failed
		}},
		"no authorization": {answer: func(*approvalFixture, func()) (wsdashboard.CurlApprovalResult, error) {
			return wsdashboard.CurlApprovalResult{}, nil
		}},
		"call ended": {want: context.Canceled, granted: true, answer: func(_ *approvalFixture, cancel func()) (wsdashboard.CurlApprovalResult, error) {
			cancel()
			return wsdashboard.CurlApprovalResult{Granted: func(string) bool { return true }}, nil
		}},
		"admission refused": {granted: true,
			answer: func(f *approvalFixture, _ func()) (wsdashboard.CurlApprovalResult, error) {
				f.r.curlJobs.mu.Lock()
				f.r.curlJobs.fenced = map[string]bool{"child": true}
				f.r.curlJobs.mu.Unlock()
				return wsdashboard.CurlApprovalResult{Granted: func(string) bool { return true }}, nil
			},
			unfenced: func(f *approvalFixture) {
				f.r.curlJobs.mu.Lock()
				f.r.curlJobs.fenced = nil
				f.r.curlJobs.mu.Unlock()
			}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApprovalFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			x := newCurlApprovalCall(f.slot, "d")
			x.preflight = func(context.Context) (wsdashboard.CurlApprovalResult, error) {
				res, err := tc.answer(f, cancel)
				if tc.granted {
					res.Release = func() { x.released.Add(1) }
				}
				return res, err
			}
			res, err := f.r.RunCurlJob(ctx, x.request("child", 0, 0))
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) || res.State != "" || res.JobID != "" || res.ApprovalID != "" {
				t.Fatalf("call = %+v, %v", res, err)
			}
			x.requireNoAudit(t, "refused call")
			want := int32(0)
			if tc.granted {
				want = 1
			}
			if x.runs.Load() != 0 || x.released.Load() != want {
				t.Fatalf("runs = %d, released %d times, want %d", x.runs.Load(), x.released.Load(), want)
			}
			requireNoCurlPreflight(t, f.r)
			if tc.unfenced != nil {
				tc.unfenced(f)
			}
			// Both of the session's places are free again.
			f.start("child")
			f.start("child")
		})
	}
}

func TestCurlApprovalPreflightsCountAsRunningRequests(t *testing.T) {
	t.Parallel()
	f := newCurlJobFixture(t, "a", "b", "c", "d", "e")
	failed := errors.New("preflight over")
	var gates []*curlTestGate
	var calls []<-chan curlTestReply
	start := func(owner string) {
		t.Helper()
		g := newCurlTestGate(t)
		x := newCurlApprovalCall(curlSlotTestID(1), "d")
		x.preflight = func(context.Context) (wsdashboard.CurlApprovalResult, error) {
			g.pass()
			return wsdashboard.CurlApprovalResult{}, failed
		}
		calls = append(calls, startCurlTestCall(f.r, context.Background(), x.request(owner, 0, 0)))
		gates = append(gates, g)
		wstestutil.WaitSignal(t, "preflight running", g.entered)
	}
	// One running request and one preflight fill a session's places.
	f.start("a")
	start("a")
	f.refused("a", 0, "this session")
	f.refused("a", curlTestWait, "this session")
	for _, owner := range []string{"b", "b", "c", "c", "d", "d"} {
		start(owner)
	}
	f.refused("e", 0, "all sessions together")
	for i, g := range gates {
		g.open()
		if reply := receiveResearch(t, "preflight reply", calls[i]); !errors.Is(reply.err, failed) {
			t.Fatalf("reply = %+v", reply)
		}
	}
	requireNoCurlPreflight(t, f.r)
	f.start("a")
	f.start("e")
}

// decided waits for the one turn that tells the child about id.
func (f *curlChildFixture) decided(id, state string) {
	f.t.Helper()
	sent := f.proc.nextSent(f.t)
	if n, ok := approvalNoticeOf(sent); !ok || n.ID != id || n.State != state {
		f.t.Fatalf("wake = %q, want %s %s", sent, id, state)
	}
}

func (f *curlChildFixture) requireWaits(want int) {
	f.t.Helper()
	wstestutil.Wait(f.t, fmt.Sprintf("%d waits", want), func() (bool, string) {
		n := f.h.runner.ExecLiveCounts()[f.id]
		return n == want, fmt.Sprintf("%d waits", n)
	})
}

func (f *curlChildFixture) finalReport(text string) {
	f.t.Helper()
	requireNoLeadMail(f.t, f.h, f.reports, f.id, "before the last turn ended")
	f.proc.reply(text)
	eventually(f.t, "final report", func() bool { return len(f.reports.lead()) == 1 })
	f.h.settledLoop(f.id)
	if mails := f.reports.lead(); len(mails) != 1 || mails[0].env.Content != text {
		f.t.Fatalf("lead mails = %+v", mails)
	}
	requireNoProcSend(f.t, f.h, f.id, f.proc, "after the final report")
}

// The critical path: a child that ends its turn on a pending approval is held,
// neither asleep nor reported finished, until the answer wakes it once. It
// then repeats the call, which holds it as any other request does.
func TestCurlApprovalHoldsTheChildUntilAnswered(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	r := f.h.runner
	x := newCurlApprovalCall(curlSlotTestID(1), "d")
	id := x.pending(t, r, f.id, f.gen, 0)
	f.endTurnHeld("waiting for the answer")
	f.requireHeld("approval pending")
	if err := r.DecideOwnerApproval(id, true); err != nil {
		t.Fatal(err)
	}
	f.decided(id, "approved")
	f.requireWaits(0)

	res, err := r.RunCurlJob(context.Background(), x.request(f.id, f.gen, 0))
	if err != nil || res.State != CurlJobRunning {
		t.Fatalf("approved call = %+v, %v", res, err)
	}
	wstestutil.WaitSignal(t, "approved request sent", x.entered)
	f.endTurnHeld("the request runs")
	f.requireHeld("approved request running")
	x.finish <- curlOK("body")
	f.requireWoken(f.proc, res.JobID)
	f.requireWaits(0)
	f.finalReport("done")
}

func TestCurlApprovalHoldsAddUp(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	r := f.h.runner
	first := pendingApproval(t, r, f.id, f.gen, approvalTestAsk(curlSlotTestID(1), "first"))
	second := pendingApproval(t, r, f.id, f.gen, approvalTestAsk(curlSlotTestID(1), "second"))
	job, _, x := f.start()
	f.requireWaits(3)
	f.endTurnHeld("waiting for three")
	if err := r.DecideOwnerApproval(first, false); err != nil {
		t.Fatal(err)
	}
	f.decided(first, "denied")
	f.requireWaits(2)
	f.endTurnHeld("waiting for two")
	x.finish <- curlOK("body")
	f.requireWoken(f.proc, job)
	f.requireWaits(1)
	f.endTurnHeld("waiting for one")
	f.requireHeld("one approval left")
	f.clock.advance(approvalOwnerWait)
	f.timers.fire(t, approvalOwnerWait)
	f.decided(second, "expired")
	f.requireWaits(0)
	f.finalReport("done")
}

func TestCurlApprovalCloseEndsEveryRequest(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	r := f.h.runner
	ask := approvalTestAsk(curlSlotTestID(1), "approved")
	approved := pendingApproval(t, r, f.id, f.gen, ask)
	if err := r.DecideOwnerApproval(approved, true); err != nil {
		t.Fatal(err)
	}
	awaitApprovalUsable(t, r, approved)
	waiting := pendingApproval(t, r, f.id, f.gen, approvalTestAsk(curlSlotTestID(1), "waiting"))
	if _, err := r.CloseConversation(f.id); err != nil {
		t.Fatal(err)
	}
	if err := r.DecideOwnerApproval(waiting, true); err != errApprovalNotOpen {
		t.Fatalf("answer after the close = %v", err)
	}
	awaitApprovalOver(t, r, approved)
	awaitApprovalOver(t, r, waiting)
	f.requireWaits(0)
	if res, err := askApproval(r, f.id, f.gen, ask); err == nil || res.Granted != nil || res.PendingID != "" {
		t.Fatalf("request of a closed session = %+v, %v", res, err)
	}
}

// A graceful shutdown denies what is pending and wakes the child for it once:
// its process while that still takes input, else the next daemon's.
func TestCurlApprovalDrainLeavesOneDenial(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	id := pendingApproval(t, f.h.runner, f.id, f.gen, approvalTestAsk(curlSlotTestID(1), "d"))
	f.endTurnHeld("waiting")
	old := f.h.runner
	started := f.h.backend.startCount()
	old.Close()
	if res, err := askApproval(old, f.id, f.gen, approvalTestAsk(curlSlotTestID(1), "d")); err == nil || res.Granted != nil || res.PendingID != "" {
		t.Fatalf("request during shutdown = %+v, %v", res, err)
	}
	f.h.start()
	awaitApprovalStartup(t, f.h.runner)
	denials := func(p *fakeProc) (n int) {
		for {
			select {
			case text := <-p.sent:
				if notice, ok := approvalNoticeOf(text); ok && notice.ID == id && notice.State == "denied" {
					n += strings.Count(text, "[ws approval] ")
				}
			default:
				return n
			}
		}
	}
	told := denials(f.proc)
	if told == 0 {
		sent := f.h.backend.waitProc(t, started).nextSent(t)
		if notice, ok := approvalNoticeOf(sent); !ok || notice.ID != id || notice.State != "denied" {
			t.Fatalf("wake after the restart = %q", sent)
		}
		told++
	}
	f.h.settledLoop(f.id)
	for i := started; i < f.h.backend.startCount(); i++ {
		told += denials(f.h.backend.proc(i))
	}
	if told != 1 {
		t.Fatalf("the child was told %d times", told)
	}
}

func TestCurlApprovalStopTreeWithdraws(t *testing.T) {
	t.Parallel()
	timers := &curlTestTimers{}
	fx := newTreeStopFixture(t, func(h *leadHarness) { h.opts.Timer = timers.start })
	r, child := fx.h.runner, fx.tree.child
	gen := fx.h.record(child).OpenGen
	ask := approvalTestAsk(curlSlotTestID(1), "d")
	id := pendingApproval(t, r, child, gen, ask)
	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil || len(res.Failed) != 0 || !slices.Contains(res.Stopped, child) {
		t.Fatalf("StopTree = %+v, %v", res, err)
	}
	if err := r.DecideOwnerApproval(id, true); err != errApprovalNotOpen {
		t.Fatalf("answer after the stop = %v", err)
	}
	awaitApprovalOver(t, r, id)
	if n := r.ExecLiveCounts()[child]; n != 0 {
		t.Fatalf("waits after the stop = %d", n)
	}
	if rec := fx.h.record(child); rec.TurnOpen || rec.HolderID != "" {
		t.Fatalf("the stopped child was woken: open=%v holder=%q", rec.TurnOpen, rec.HolderID)
	}
	fx.assertRunnerFencesReleased(t)
	// The session stays open, and asking again is a new request.
	if next := pendingApproval(t, r, child, gen, ask); next == id {
		t.Fatal("a withdrawn request was opened again")
	}
}

// curlApprovalTree is a hosted lead that holds slot through the real grant
// store, and its writable child.
type curlApprovalTree struct {
	*leadHarness
	slots                             *fakeCurlSlots
	slot                              string
	lead, leadHolder, child, workHold string
	leadGen, gen                      uint64
}

func newCurlApprovalTree(t *testing.T) *curlApprovalTree {
	t.Helper()
	h, _ := agentLeadHarness(t)
	f := &curlApprovalTree{leadHarness: h, slot: curlSlotTestID(1)}
	f.slots = newFakeCurlSlots(f.slot, curlSlotTestID(2))
	f.slots.r = h.runner
	h.runner.SetCurlSlotValidator(f.slots.Grantable)
	lead := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto", CurlSlotGrants: []string{f.slot}})
	f.lead = lead.ID
	h.send(f.lead, "go")
	f.leadHolder = h.holder(f.lead)
	h.holders.out(f.leadHolder, turnLines("lead-s1", "lead-u1", "ok")...)
	h.idle(f.lead)
	res, err := h.runner.AgentSpawn(h.caller(lead), AgentSpawnRequest{Prompt: "work", Tier: "claude.small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	f.child = agentID(res.Address)
	f.workHold = h.holder(f.child)
	h.holders.out(f.workHold, stateLine(HarnessRunning), initLine("child-s1", "dontAsk"))
	f.leadGen, f.gen = h.record(f.lead).OpenGen, h.record(f.child).OpenGen
	return f
}

func (f *curlApprovalTree) pending(digest string) string {
	f.t.Helper()
	return pendingApproval(f.t, f.runner, f.child, f.gen, approvalTestAsk(f.slot, digest))
}

func (f *curlApprovalTree) approve(id string) {
	f.t.Helper()
	if err := f.runner.DecideAncestorApproval(f.lead, f.leadGen, id, true); err != nil {
		f.t.Fatal(err)
	}
	awaitApprovalUsable(f.t, f.runner, id)
}

func (f *curlApprovalTree) setGrants(ids ...string) {
	f.t.Helper()
	if _, err := f.runner.SetCurlSlotGrants(f.lead, ids); err != nil {
		f.t.Fatal(err)
	}
}

// Real writes of the grant list and a slot's removal reach the broker.
func TestCurlApprovalFollowsRealGrants(t *testing.T) {
	t.Parallel()
	for name, revoke := range map[string]func(*curlApprovalTree){
		"revoked": func(f *curlApprovalTree) { f.setGrants(curlSlotTestID(2)) },
		"slot removed": func(f *curlApprovalTree) {
			if err := f.slots.Delete(f.slot, nil, nil); err != nil {
				f.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCurlApprovalTree(t)
			r := f.runner
			used := f.pending("used")
			f.approve(used)
			grant, err := askApproval(r, f.child, f.gen, approvalTestAsk(f.slot, "used"))
			if err != nil || grant.Granted == nil || !grant.Granted(f.slot) {
				t.Fatalf("grant = %+v, %v", grant, err)
			}
			unused := f.pending("unused")
			f.approve(unused)
			waiting := f.pending("waiting")
			if ids := ownerApprovalIDs(r); len(ids) != 0 {
				t.Fatalf("the user was asked before the lead: %v", ids)
			}

			revoke(f)
			// A revocation passes the open request on. Without the slot there
			// is nothing left to approve.
			want := []string{waiting}
			if name == "slot removed" {
				want = []string{}
				awaitApprovalOver(t, r, waiting)
			}
			if ids := ownerApprovalIDs(r); !slices.Equal(ids, want) {
				t.Fatalf("user queue = %v, want %v", ids, want)
			}
			awaitApprovalOver(t, r, unused)
			if err := r.DecideAncestorApproval(f.lead, f.leadGen, waiting, true); err != errApprovalNotOpen {
				t.Fatalf("answer without the grant = %v", err)
			}
			if name == "revoked" {
				f.setGrants(f.slot)
			}
			if grant.Granted(f.slot) {
				t.Fatal("the request outlived its approver's grant")
			}
			if err := r.DecideAncestorApproval(f.lead, f.leadGen, waiting, true); err != errApprovalNotOpen {
				t.Fatalf("a regrant took the request back from the user: %v", err)
			}
			if next := f.pending("unused"); next == unused {
				t.Fatal("the approval survived the loss of its approver's grant")
			}
		})
	}
	t.Run("unrelated grant", func(t *testing.T) {
		f := newCurlApprovalTree(t)
		id := f.pending("d")
		f.setGrants(f.slot, curlSlotTestID(2))
		f.setGrants(f.slot)
		requireApprovalStage(t, f.runner, id, approvalAtAncestor)
		f.approve(id)
	})
}
