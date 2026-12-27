package wsagent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// curlChildFixture is a started runner with one writable child in its first
// turn: the conversation whose curl jobs must hold and wake it.
type curlChildFixture struct {
	t       *testing.T
	h       *harness
	reports *reports
	clock   *testClock
	timers  *curlTestTimers
	id      string
	proc    *fakeProc
	gen     uint64
}

func newCurlChildFixture(t *testing.T, configure func(*Options)) *curlChildFixture {
	t.Helper()
	f := &curlChildFixture{t: t, clock: newTestClock(), timers: &curlTestTimers{}}
	f.h, f.reports = agentHarness(t, func(o *Options) {
		o.Now, o.Timer = f.clock.Now, f.timers.start
		if configure != nil {
			configure(o)
		}
	})
	f.id, f.proc = f.h.agentRunning(f.h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "workdir-write"})
	f.gen = f.h.record(f.id).OpenGen
	return f
}

func (f *curlChildFixture) start() (string, *curlJob, *curlTestTransfer) {
	f.t.Helper()
	x := newCurlTestTransfer()
	id := startCurlTestJob(f.t, f.h.runner, f.id, f.gen, x)
	return id, curlTestJob(f.t, f.h.runner, id), x
}

// endTurnHeld ends the child's turn and waits until its job holds it.
func (f *curlChildFixture) endTurnHeld(text string) {
	f.t.Helper()
	f.proc.reply(text)
	wstestutil.Wait(f.t, "turn ended on hold", func() (bool, string) {
		rec, st := f.h.record(f.id), f.h.state(f.id)
		return !rec.TurnOpen && st.Status == StatusIdle && st.Holding && st.HoldingShell, fmt.Sprintf("open=%v st=%+v", rec.TurnOpen, st)
	})
}

// requireHeld is the whole contract of a hold: the job counts, the child may
// neither sleep nor report, and it was not woken.
func (f *curlChildFixture) requireHeld(why string) {
	f.t.Helper()
	c := f.h.settledLoop(f.id)
	if n := f.h.runner.execLive(f.id); n != 1 {
		f.t.Fatalf("%s: live jobs = %d", why, n)
	}
	var idle bool
	c.do(func() { idle = c.idleNow() })
	if idle {
		f.t.Fatalf("%s: the child may sleep", why)
	}
	if st := f.h.state(f.id); st.Status != StatusIdle || !st.Holding || !st.HoldingShell || !st.Process {
		f.t.Fatalf("%s: state = %+v", why, st)
	}
	// A parent's idle gate reads the same predicate, and its card the count.
	c.mu.Lock()
	keeps := c.keepsAwakeLocked()
	c.mu.Unlock()
	if self, _ := f.h.runner.BgExecCounts(f.id); !keeps || self != 1 {
		f.t.Fatalf("%s: keeps the parent awake = %v, background jobs = %d", why, keeps, self)
	}
	requireNoLeadMail(f.t, f.h, f.reports, f.id, why)
	requireNoProcSend(f.t, f.h, f.id, f.proc, why)
}

// deferDelivery makes the child's inbox refuse for now, as a session move
// does, until the returned function is called.
func (f *curlChildFixture) deferDelivery() (allow func()) {
	r := f.h.runner
	r.fenceMigrationDestination(f.id)
	return sync.OnceFunc(func() {
		r.sessionRedirectCache.mu.Lock()
		delete(r.sessionRedirectCache.destinations, f.id)
		r.sessionRedirectCache.gen++
		r.sessionRedirectCache.mu.Unlock()
	})
}

// requireWoken takes the one turn the notice of job starts.
func (f *curlChildFixture) requireWoken(p *fakeProc, job string) string {
	f.t.Helper()
	sent := p.nextSent(f.t)
	if block, ok := wsinbox.ParseExecBlock(sent); !ok || block.ID != job {
		f.t.Fatalf("wake = %q, want the notice of %s", sent, job)
	}
	return sent
}

func (f *curlChildFixture) wakeRows(job string) int {
	f.t.Helper()
	var n int
	for _, rec := range readConvRing(f.t, f.h.dir, f.id) {
		if rec.RingEntry.Kind == wslive.RingWake && rec.RingEntry.Source == job {
			n++
		}
	}
	return n
}

func (f *curlChildFixture) acceptedNotices(job string) int {
	f.t.Helper()
	var n int
	for _, event := range f.h.record(f.id).AcceptedEvents {
		if event == wsinbox.ExecEventPrefix+job+":exit" {
			n++
		}
	}
	return n
}

// The critical path: a child that ends its turn on a detached job stays held
// while the transfer runs and while its notice cannot be delivered, however
// long that takes. Only then does it wake once, and only then does the
// result's lifetime start.
func TestCurlJobHoldLastsUntilADeferredNoticeIsAccepted(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	job, j, x := f.start()
	f.endTurnHeld("the download runs")
	f.requireHeld("transfer running")

	allow := f.deferDelivery()
	t.Cleanup(allow)
	x.finish <- curlOK("body-secret")
	wstestutil.WaitSignal(t, "transfer settled", j.done)
	f.timers.awaitArmed(t, curlNoticeRetryMin, 1)
	f.requireHeld("notice deferred")
	// Longer than the result lives once delivered; the retries back off.
	f.clock.advance(curlResultTTL + time.Minute)
	f.timers.fire(t, curlNoticeRetryMin)
	f.timers.awaitArmed(t, 2*curlNoticeRetryMin, 1)
	f.requireHeld("notice deferred beyond the lifetime")
	requireCurlJobState(t, f.h.runner, f.id, f.gen, job, CurlJobCompleted)
	if n := f.timers.armed(curlResultTTL); n != 0 {
		t.Fatalf("the lifetime started before delivery: %d timer(s)", n)
	}

	allow()
	f.timers.fire(t, 2*curlNoticeRetryMin)
	sent := f.requireWoken(f.proc, job)
	if strings.Contains(sent, "secret") {
		t.Fatalf("the notice carries the response: %q", sent)
	}
	wstestutil.WaitSignal(t, "hold released", j.released)
	if n := f.h.runner.execLive(f.id); n != 0 {
		t.Fatalf("live jobs after delivery = %d", n)
	}
	// The whole lifetime follows the acceptance.
	f.clock.advance(curlResultTTL - time.Nanosecond)
	if res := requireCurlJobState(t, f.h.runner, f.id, f.gen, job, CurlJobCompleted); res.Body != "body-secret" {
		t.Fatalf("retained result = %+v", res)
	}
	f.clock.advance(time.Nanosecond)
	requireCurlJobLost(t, f.h.runner, f.id, f.gen, job)

	requireNoLeadMail(t, f.h, f.reports, f.id, "before the woken turn ended")
	f.proc.reply("downloaded")
	eventually(t, "final report", func() bool { return len(f.reports.lead()) == 1 })
	f.h.settledLoop(f.id)
	if mails := f.reports.lead(); len(mails) != 1 || mails[0].env.Content != "downloaded" {
		t.Fatalf("lead mails = %+v", mails)
	}
	requireNoProcSend(t, f.h, f.id, f.proc, "one wake")
	if rows, accepted := f.wakeRows(job), f.acceptedNotices(job); rows != 1 || accepted != 1 {
		t.Fatalf("wakes = %d, accepted notices = %d", rows, accepted)
	}
}

// A notice the inbox already holds counts as delivered: the hold ends, the
// lifetime starts whole, and nothing wakes the child a second time.
func TestCurlJobHoldEndsOnAConfirmedDuplicate(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	job, j, x := f.start()
	f.endTurnHeld("waiting")
	event := wsinbox.ExecEventPrefix + job + ":exit"
	if out, err := f.h.runner.AdmitCompletion(f.id, f.gen, event, "admitted before"); err != nil || out != CompletionAccepted {
		t.Fatalf("first admission = %v, %v", out, err)
	}
	f.requireWoken(f.proc, job)
	f.clock.advance(curlResultTTL)
	x.finish <- curlOK("kept")
	wstestutil.WaitSignal(t, "hold released", j.released)
	if n := f.h.runner.execLive(f.id); n != 0 {
		t.Fatalf("live jobs after a duplicate = %d", n)
	}
	f.clock.advance(curlResultTTL - time.Nanosecond)
	requireCurlJobState(t, f.h.runner, f.id, f.gen, job, CurlJobCompleted)
	f.clock.advance(time.Nanosecond)
	requireCurlJobLost(t, f.h.runner, f.id, f.gen, job)
	f.proc.reply("done")
	eventually(t, "final report", func() bool { return len(f.reports.lead()) == 1 })
	requireNoProcSend(t, f.h, f.id, f.proc, "one wake")
	if n := f.wakeRows(job); n != 1 {
		t.Fatalf("wakes = %d", n)
	}
}

// curlAdmissionGate pauses the notice of one conversation at the inbox.
type curlAdmissionGate struct {
	owner            string
	reached, allowed chan struct{}
	allow            func()
	once             sync.Once
}

func gateCurlAdmission(t *testing.T, f *curlChildFixture) *curlAdmissionGate {
	g := &curlAdmissionGate{owner: f.id, reached: make(chan struct{}), allowed: make(chan struct{})}
	g.allow = sync.OnceFunc(func() { close(g.allowed) })
	t.Cleanup(g.allow)
	f.h.runner.opts.admitCompletionAdmitting = func(id string) {
		if id == g.owner {
			g.once.Do(func() { close(g.reached) })
			<-g.allowed
		}
	}
	return g
}

func TestCurlJobHoldCoversTheAdmissionItself(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	job, j, x := f.start()
	f.endTurnHeld("waiting")
	gate := gateCurlAdmission(t, f)
	x.finish <- curlOK("")
	wstestutil.WaitSignal(t, "admission reached", gate.reached)
	f.requireHeld("notice at the inbox")
	gate.allow()
	f.requireWoken(f.proc, job)
	wstestutil.WaitSignal(t, "hold released", j.released)
}

func TestCurlJobCloseWithdrawsTheNotice(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"running", "admission"} {
		t.Run(at, func(t *testing.T) {
			f := newCurlChildFixture(t, nil)
			done, k, y := f.start()
			y.finish <- curlOK("retained")
			wstestutil.WaitSignal(t, "retained job settled", k.released)
			job, j, x := f.start()
			var gate *curlAdmissionGate
			if at == "admission" {
				gate = gateCurlAdmission(t, f)
				x.finish <- curlOK("late")
				wstestutil.WaitSignal(t, "admission reached", gate.reached)
			}
			closed := make(chan error, 1)
			go func() {
				_, err := f.h.runner.CloseConversation(f.id)
				closed <- err
			}()
			if at == "admission" {
				wstestutil.WaitSignal(t, "close withdrew the notice", j.wake)
				gate.allow()
			} else {
				wstestutil.WaitSignal(t, "request canceled", x.canceled)
			}
			if err := receiveResearch(t, "close result", closed); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "job released", j.released)
			if x.awaitAudit(t); x.runs.Load() != 1 {
				t.Fatal("the request was sent again")
			}
			x.requireNoAudit(t, "one completion")
			for _, id := range []string{job, done} {
				requireCurlJobLost(t, f.h.runner, f.id, f.gen, id)
			}
			if n := f.h.runner.ExecLiveCounts()[f.id]; n != 0 {
				t.Fatalf("live jobs after close = %d", n)
			}
			// The closed session starts nothing.
			late := newCurlTestTransfer()
			if res, err := f.h.runner.RunCurlJob(context.Background(), late.request(f.id, f.gen, 0)); err == nil || res.State != "" || late.runs.Load() != 0 {
				t.Fatalf("request of a closed session = %+v, %v", res, err)
			}
		})
	}
}

// A close refused because a shell job still runs leaves the session usable.
func TestCurlJobRetentionSurvivesARefusedClose(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	jobs := newFakeExecJobs()
	jobs.stopErr = map[string]error{f.id: errors.New("a process survived")}
	f.h.runner.BindExecJobs(jobs)
	done, k, y := f.start()
	y.finish <- curlOK("retained")
	wstestutil.WaitSignal(t, "retained job settled", k.released)
	if _, err := f.h.runner.CloseConversation(f.id); err == nil {
		t.Fatal("the close succeeded over a surviving job")
	}
	if res := requireCurlJobState(t, f.h.runner, f.id, f.gen, done, CurlJobCompleted); res.Body != "retained" {
		t.Fatalf("result after a refused close = %+v", res)
	}
	_, j, x := f.start()
	x.finish <- curlOK("")
	wstestutil.WaitSignal(t, "job after a refused close settled", j.released)
}

// A graceful shutdown fails what runs, leaves exactly one notice behind, and
// never sends the request again.
func TestCurlJobDrainLeavesOneFailureNotice(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	job, j, x := f.start()
	f.endTurnHeld("waiting")
	inline := newCurlTestTransfer()
	call := startCurlTestCall(f.h.runner, context.Background(), inline.request(f.id, f.gen, curlTestWait))
	wstestutil.WaitSignal(t, "inline request sent", inline.entered)
	old := f.h.runner
	old.Close()
	wstestutil.WaitSignal(t, "request canceled", x.canceled)
	wstestutil.WaitSignal(t, "job released", j.released)
	if res := x.awaitAudit(t); res.State != CurlJobFailed {
		t.Fatalf("drained state = %s", res.State)
	}
	if reply := receiveResearch(t, "drained inline reply", call); reply.err == nil || reply.res.State != CurlJobFailed {
		t.Fatalf("drained inline reply = %+v", reply)
	}
	late := newCurlTestTransfer()
	if res, err := old.RunCurlJob(context.Background(), late.request(f.id, f.gen, 0)); err == nil || res.State != "" || late.runs.Load() != 0 {
		t.Fatalf("request during shutdown = %+v, %v", res, err)
	}
	if n := f.acceptedNotices(job); n != 1 {
		t.Fatalf("accepted notices = %d", n)
	}

	f.h.start()
	wstestutil.Wait(t, "one failure wake", func() (bool, string) {
		n := f.wakeRows(job)
		return n == 1, fmt.Sprintf("%d wake rows", n)
	})
	f.h.settledLoop(f.id)
	var texts []string
	for _, rec := range readConvRing(t, f.h.dir, f.id) {
		if rec.RingEntry.Kind == wslive.RingWake && rec.RingEntry.Source == job {
			texts = append(texts, rec.RingEntry.Text)
		}
	}
	if len(texts) != 1 || !strings.Contains(texts[0], CurlJobFailed) || strings.Contains(texts[0], "secret") {
		t.Fatalf("wakes after the restart = %q", texts)
	}
	requireCurlJobLost(t, f.h.runner, f.id, f.gen, job)
	if n := f.acceptedNotices(job); n != 1 || x.runs.Load() != 1 || inline.runs.Load() != 1 {
		t.Fatalf("after the restart: notices=%d runs=%d inline=%d", n, x.runs.Load(), inline.runs.Load())
	}
}

// A shutdown does not wait for an inbox that keeps refusing.
func TestCurlJobDrainEndsWhileDeliveryIsDeferred(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	_, j, x := f.start()
	t.Cleanup(f.deferDelivery())
	x.finish <- curlOK("")
	f.timers.awaitArmed(t, curlNoticeRetryMin, 1)
	closed := make(chan struct{})
	go func() {
		f.h.runner.Close()
		close(closed)
	}()
	wstestutil.WaitSignal(t, "shutdown", closed)
	wstestutil.WaitSignal(t, "job released", j.released)
}

func TestCurlJobStopTreeCancelsWithoutAWake(t *testing.T) {
	t.Parallel()
	timers := &curlTestTimers{}
	fx := newTreeStopFixture(t, func(h *leadHarness) { h.opts.Timer = timers.start })
	r, child := fx.h.runner, fx.tree.child
	gen := fx.h.record(child).OpenGen
	x := newCurlTestTransfer()
	job := startCurlTestJob(t, r, child, gen, x)
	j := curlTestJob(t, r, job)
	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil || len(res.Failed) != 0 || !slices.Contains(res.Stopped, child) {
		t.Fatalf("StopTree = %+v, %v", res, err)
	}
	wstestutil.WaitSignal(t, "request canceled", x.canceled)
	wstestutil.WaitSignal(t, "job released", j.released)
	for _, event := range fx.h.record(child).AcceptedEvents {
		if strings.Contains(event, job) {
			t.Fatalf("a stopped tree was sent a wake: %s", event)
		}
	}
	if n := r.ExecLiveCounts()[child]; n != 0 {
		t.Fatalf("live jobs after the stop = %d", n)
	}
	// The session stays open: its result is readable and it may start again.
	requireCurlJobState(t, r, child, gen, job, CurlJobStopped)
	fx.assertRunnerFencesReleased(t)
	startCurlTestJob(t, r, child, gen, newCurlTestTransfer())
}

func TestCurlJobStopTreeSafeOnlyLeavesTheRequestAlone(t *testing.T) {
	t.Parallel()
	fx := newLoneTreeStopFixture(t)
	r, lead := fx.h.runner, fx.tree.lead
	gen := fx.h.record(lead).OpenGen
	x := newCurlTestTransfer()
	job := startCurlTestJob(t, r, lead, gen, x)
	if _, err := fx.awaitStopTree(lead, true); !isConflict(err) {
		t.Fatalf("safe-only stop = %v, want a conflict", err)
	}
	if err := curlTestJob(t, r, job).ctx.Err(); err != nil || x.runs.Load() != 1 {
		t.Fatalf("the refused stop reached the request: %v", err)
	}
	requireCurlJobState(t, r, lead, gen, job, CurlJobRunning)
	fx.assertRunnerFencesReleased(t)
	startCurlTestJob(t, r, lead, gen, newCurlTestTransfer())
}
