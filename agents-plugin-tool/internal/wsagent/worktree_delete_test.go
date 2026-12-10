package wsagent

import (
	"context"
	"errors"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionExecution(t *testing.T) {
	t.Parallel()
	r := &Runner{}
	c := &conv{r: r}
	r.liveOwners.Store("idle", c)
	r.liveOwners.Store("parked", parkedOwnerSentinel)
	for _, id := range []string{"idle", "parked"} {
		if owned, live := r.SessionExecution(id); !owned || live {
			t.Fatalf("%s: %v %v", id, owned, live)
		}
	}
	for _, set := range []func(){func() { c.starting = true }, func() { c.turn = true }, func() { c.bgTasks = 1 }, func() { c.rec.HolderID = "holder" }} {
		set()
		if owned, live := r.SessionExecution("idle"); !owned || !live {
			t.Fatal("execution not live")
		}
		c.starting = false
		c.turn = false
		c.bgTasks = 0
		c.rec.HolderID = ""
	}
}

func TestDeleteIdleWorktreeFailureAndLeadClosure(t *testing.T) {
	t.Parallel()
	_, _, wt, _ := releaseHarness(t)
	h := newLeadHarness(t).start()
	st, err := h.runner.CreateLead(BackendClaude, wt, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(st.ID)
	if c == nil {
		t.Fatal("missing conversation")
	}
	failed := errors.New("remove failed")
	busy, err := h.runner.DeleteIdleWorktree(wt, func() error { return failed })
	if busy || !errors.Is(err, failed) {
		t.Fatalf("%v %v", busy, err)
	}
	if c.released() != "" {
		t.Fatal("failed removal fenced session")
	}
	c.do(func() { c.mu.Lock(); c.turn = true; c.mu.Unlock() })
	busy, err = h.runner.DeleteIdleWorktree(wt, func() error { t.Fatal("removed active session"); return nil })
	if !busy || err != nil {
		t.Fatalf("%v %v", busy, err)
	}
	c.do(func() { c.mu.Lock(); c.turn = false; c.mu.Unlock() })
	busy, err = h.runner.DeleteIdleWorktree(wt, func() error { return nil })
	if busy || err != nil {
		t.Fatalf("%v %v", busy, err)
	}
	if c.released() == "" || h.state(st.ID).Status != StatusClosed {
		t.Fatal("idle session not closed and fenced")
	}
}

func TestDeleteIdleWorktreeParkedChild(t *testing.T) {
	t.Parallel()
	h, _, wt, _ := releaseHarness(t)
	h.config.ParkIdleChildren = true
	h.runner.Close()
	h.start()
	id, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only", Worktree: wt})
	proc.reply("done")
	eventually(t, "turn completed", func() bool { rec := h.record(id); return rec.LastTurn != nil && !rec.TurnOpen })
	h.asleep(id)
	eventually(t, "child parked", func() bool { return h.runner.isParked(id) })
	if owned, live := h.runner.SessionExecution(id); !owned || live {
		t.Fatalf("parked: %v %v", owned, live)
	}
	busy, err := h.runner.DeleteIdleWorktree(wt, func() error { return nil })
	if busy || err != nil {
		t.Fatalf("delete: %v %v", busy, err)
	}
	if h.state(id).Status != StatusClosed || h.runner.OwnsLive(id) {
		t.Fatal("parked child survived deletion")
	}
	if _, err := h.runner.Send(id, "wake"); err == nil {
		t.Fatal("closed child accepted wake")
	}
}

// tryDeleteTestLaunch models hosted admission's fence and row publication
// under one store lock (Hosted.admit). It does not publish a count signal.
func tryDeleteTestLaunch(jobs *fakeExecJobs, id string) bool {
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if jobs.fenced[id] {
		return false
	}
	jobs.counts[id]++
	return true
}

func TestDeleteIdleWorktreeExecJobs(t *testing.T) {
	t.Parallel()
	_, _, wt, _ := releaseHarness(t)
	h := newLeadHarness(t).start()
	st, err := h.runner.CreateLead(BackendClaude, wt, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)
	jobs.set(st.ID, 1)
	h.runner.ExecJobsChanged()
	if owned, running := h.runner.SessionExecution(st.ID); !owned || !running {
		t.Fatalf("hosted exec preview: owned=%v running=%v", owned, running)
	}
	busy, err := h.runner.DeleteIdleWorktree(wt, func() error { t.Fatal("removed checkout with live exec"); return nil })
	if !busy || err != nil {
		t.Fatalf("live exec: busy=%v err=%v", busy, err)
	}
	jobs.set(st.ID, 0)
	h.runner.ExecJobsChanged()
	failed := errors.New("Git removal failed")
	busy, err = h.runner.DeleteIdleWorktree(wt, func() error {
		if tryDeleteTestLaunch(jobs, st.ID) {
			t.Fatal("exec admitted during deletion")
		}
		return failed
	})
	if busy || !errors.Is(err, failed) {
		t.Fatalf("failed removal: busy=%v err=%v", busy, err)
	}
	if !tryDeleteTestLaunch(jobs, st.ID) {
		t.Fatal("failed removal left exec fenced")
	}
	// The count signal has not arrived: the final guard must read fresh counts
	// after fencing to observe an admission that won the race.
	busy, err = h.runner.DeleteIdleWorktree(wt, func() error { t.Fatal("unpublished exec raced removal"); return nil })
	if !busy || err != nil {
		t.Fatalf("unpublished exec: busy=%v err=%v", busy, err)
	}
	jobs.set(st.ID, 0)
	h.runner.ExecJobsChanged()
	launch := make(chan struct{})
	launched := make(chan bool, 1)
	go func() { <-launch; launched <- tryDeleteTestLaunch(jobs, st.ID) }()
	busy, err = h.runner.DeleteIdleWorktree(wt, func() error {
		// Release the competing launch only once removal entered, so this
		// observes admission against a known live deletion fence without sleeps.
		close(launch)
		if <-launched {
			t.Error("exec admitted during successful deletion")
		}
		return nil
	})
	if busy || err != nil {
		t.Fatalf("idle removal: busy=%v err=%v", busy, err)
	}
	if tryDeleteTestLaunch(jobs, st.ID) {
		t.Fatal("successful removal lifted exec fence")
	}
}

// Keep the closed incarnation resident while its loop publishes registration.
func TestDeleteIdleWorktreeClosingNotification(t *testing.T) {
	t.Parallel()
	_, _, wt, _ := releaseHarness(t)
	h := newLeadHarness(t).start()
	st, err := h.runner.CreateLead(BackendClaude, wt, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(st.ID)
	entered, resume, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unpause := func() { once.Do(func() { close(resume) }) }
	defer unpause()
	go func() {
		defer close(finished)
		c.do(func() {
			c.mu.Lock()
			c.closed = true
			c.syncStateLocked()
			c.mu.Unlock()
			close(entered)
			<-resume
		})
	}()
	wstestutil.WaitSignal(t, "closed publication entered", entered)
	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)
	done := make(chan struct{})
	go func() {
		defer close(done)
		busy, err := h.runner.DeleteIdleWorktree(wt, func() error { return nil })
		if busy || err != nil {
			t.Errorf("delete: busy=%v err=%v", busy, err)
		}
	}()
	wstestutil.WaitSignal(t, "delete during closed publication", done)
	if !tryDeleteTestLaunch(jobs, st.ID) {
		t.Error("closed session acquired temporary exec fence")
	}
	unpause()
	wstestutil.WaitSignal(t, "publication completed", finished)
}

func TestDeleteIdleWorktreeWedgedLoop(t *testing.T) {
	t.Parallel()
	_, _, wt, _ := releaseHarness(t)
	h := newLeadHarness(t).start()
	st, err := h.runner.CreateLead(BackendClaude, wt, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(st.ID)
	entered, resume, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() { close(resume); wstestutil.WaitSignal(t, "blocked loop released", finished) }()
	go func() { defer close(finished); c.do(func() { close(entered); <-resume }) }()
	wstestutil.WaitSignal(t, "loop blocked", entered)
	done := make(chan struct{})
	go func() {
		defer close(done)
		busy, err := h.runner.DeleteIdleWorktree(wt, func() error { return nil })
		if busy || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("delete: busy=%v err=%v", busy, err)
		}
	}()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 10*time.Second)))
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		t.Fatal("delete did not time out")
	}
}

func TestWaitForWorktreeCloseCompletionTimeout(t *testing.T) {
	t.Parallel()
	requests := make(chan func())
	accepted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	receiverDone := make(chan struct{})
	go func() {
		defer close(receiverDone)
		closeFn := <-requests
		close(accepted)
		<-release
		closeFn()
	}()

	timerC := make(chan time.Time, 1)
	timerStopped := make(chan struct{}, 1)
	closeRan := make(chan struct{}, 1)
	timer := func(time.Duration) (<-chan time.Time, func()) {
		return timerC, func() { timerStopped <- struct{}{} }
	}
	waitDone := make(chan struct{})
	waitResult := make(chan struct {
		accepted, timedOut bool
		err                error
	}, 1)
	go func() {
		gotAccepted, timedOut, err := waitForWorktreeClose(requests, make(chan struct{}), timer, func() error {
			closeRan <- struct{}{}
			return nil
		})
		waitResult <- struct {
			accepted, timedOut bool
			err                error
		}{gotAccepted, timedOut, err}
		close(waitDone)
	}()

	wstestutil.WaitSignal(t, "close request accepted", accepted)
	timerC <- time.Time{}
	wstestutil.WaitSignal(t, "completion timeout returned", waitDone)
	unblock()
	wstestutil.WaitSignal(t, "request receiver joined", receiverDone)
	result := <-waitResult
	if !result.accepted || !result.timedOut || !errors.Is(result.err, context.DeadlineExceeded) {
		t.Fatalf("completion wait = accepted %v timedOut %v err %v", result.accepted, result.timedOut, result.err)
	}
	select {
	case <-closeRan:
	default:
		t.Fatal("late close completion did not run")
	}
	select {
	case <-timerStopped:
	default:
		t.Fatal("completion timeout did not stop its timer")
	}
}

// Exercise the Runner caller as well as the bounded wait: a timeout must
// escape to the caller while retaining the already committed release fences.
func TestDeleteIdleWorktreeCloseCompletionTimeout(t *testing.T) {
	t.Parallel()
	_, _, wt, _ := releaseHarness(t)
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour // no background clock reads during the close seam
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	var armed atomic.Bool
	now := h.opts.Now
	h.opts.Now = func() time.Time {
		// Timer is created after removal, immediately before issuing the close.
		// The accepted close reads Now while holding wmu in closeDeadBinding.
		if armed.CompareAndSwap(true, false) {
			close(entered)
			<-release
		}
		return now()
	}
	timerC := make(chan time.Time, 1)
	h.opts.Timer = func(time.Duration) (<-chan time.Time, func()) {
		armed.Store(true)
		return timerC, func() {}
	}
	h.start()
	st, err := h.runner.CreateLead(BackendClaude, wt, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(st.ID)
	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)
	done := make(chan struct{})
	var busy bool
	var deleteErr error
	go func() {
		defer close(done)
		busy, deleteErr = h.runner.DeleteIdleWorktree(wt, func() error { return nil })
	}()
	defer func() {
		unblock()
		wstestutil.WaitSignal(t, "delete caller joined", done)
		// A subsequent loop request is acknowledged only after the late close
		// callback has returned (including its buffered completion report).
		joined := make(chan struct{})
		go func() { c.do(func() {}); close(joined) }()
		wstestutil.WaitSignal(t, "late close callback joined", joined)
	}()
	wstestutil.WaitSignal(t, "closeDeadBinding clock seam entered", entered)
	timerC <- time.Time{}
	wstestutil.WaitSignal(t, "Runner completion timeout returned", done)
	if busy || !errors.Is(deleteErr, context.DeadlineExceeded) {
		t.Errorf("delete: busy=%v err=%v", busy, deleteErr)
	}
	if c.released() == "" {
		t.Error("timeout lost checkout release fence")
	}
	if tryDeleteTestLaunch(jobs, st.ID) {
		t.Error("timeout lifted execution fence")
	}
	unblock()
}
