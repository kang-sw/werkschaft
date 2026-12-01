package execjob

import (
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func eventuallyExec(t *testing.T, what string, cond func() bool) {
	t.Helper()
	wstestutil.Wait(t, what, func() (bool, string) { return cond(), what + " not yet observed" })
}

func waitExecSignal(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	wstestutil.WaitSignal(t, what, ch)
}

func waitExecResult(t *testing.T, ch <-chan error) error {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case err := <-ch:
		return err
	case <-timer.C:
		t.Fatal("stop caller did not finish")
		return nil
	}
}

// There is no callback at stop's join boundary. Inspect only this test's
// goroutine: a channel receive in Hosted.stop proves it joined the held
// attempt. This observes state rather than assuming a scheduler delay.
func waitStopJoin(t *testing.T) {
	t.Helper()
	wstestutil.Wait(t, "stop caller joins held attempt", func() (bool, string) {
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		for _, stack := range strings.Split(string(buf[:n]), "\n\n") {
			frames := strings.Split(stack, "\n")
			if len(frames) > 1 && strings.Contains(stack, t.Name()+".func") && strings.Contains(frames[0], "[chan receive]") && strings.Contains(frames[1], "(*Hosted).stop(") {
				return true, "joiner receiving attempt completion"
			}
		}
		return false, "joiner has not reached Hosted.stop receive"
	})
}

// TestUserStopSettingStoppingFirstMarksTheJobAnAgentStopJoins: the user's stop
// sets stopping and is still in the holder; the agent's own stop joins that
// attempt, asks the holder no second time, and returns with it. The user's
// stop decided it: marked, one notice, and no completion notice.
func TestUserStopSettingStoppingFirstMarksTheJobAnAgentStopJoins(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	v := fx.asyncJob(HostedLaunch{})
	inUser := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	var calls atomic.Int32
	fx.holders.mu.Lock()
	fx.holders.beforeStop = func(string) {
		if calls.Add(1) == 1 { // later calls are the holder's own retiring
			close(inUser)
			<-release
		}
	}
	fx.holders.mu.Unlock()
	userDone := make(chan error, 1)
	t.Cleanup(func() { unblock(); waitExecResult(t, userDone) })
	go func() { _, err := fx.h.StopByUser("lead", v.ID); userDone <- err; close(userDone) }()
	waitExecSignal(t, "holder stop entered", inUser)
	agentDone := make(chan error, 1)
	t.Cleanup(func() { unblock(); waitExecResult(t, agentDone) })
	go func() { _, err := fx.h.Stop("lead", v.ID); agentDone <- err; close(agentDone) }()
	waitStopJoin(t)
	if got := calls.Load(); got != 1 {
		t.Fatalf("the holder was asked %d times while the first attempt ran, want 1", got)
	}
	unblock()
	if err := waitExecResult(t, userDone); err != nil {
		t.Fatal(err)
	}
	if err := waitExecResult(t, agentDone); err != nil {
		t.Fatal(err)
	}
	sum := fx.h.Jobs("lead")[0]
	if sum.State != HostedStopped || !sum.StoppedByUser || sum.StopNotice != StopNoticeSent || len(stopNotices(fx)) != 1 || len(fx.sessions.noticeList()) != 1 {
		t.Fatalf("job = %+v, notices %+v", sum, fx.sessions.noticeList())
	}
}

// TestFailedStopAttemptFailsItsJoinersAndTheNextUserStopStillMarks: a stop's
// holder stop fails while another stop has joined it: both see the failure,
// stopping and the intent are cleared once, and a user stop that follows
// ends the job marked, with its notice and no completion notice.
func TestFailedStopAttemptFailsItsJoinersAndTheNextUserStopStillMarks(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	v := fx.asyncJob(HostedLaunch{})
	inFirst := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	var calls atomic.Int32
	fx.holders.mu.Lock()
	fx.holders.stopErr = errors.New("holder unreachable")
	fx.holders.beforeStop = func(string) {
		if calls.Add(1) == 1 {
			close(inFirst)
			<-release
		}
	}
	fx.holders.mu.Unlock()
	first := make(chan error, 1)
	t.Cleanup(func() { unblock(); waitExecResult(t, first) })
	go func() { _, err := fx.h.StopByUser("lead", v.ID); first <- err; close(first) }()
	waitExecSignal(t, "failed holder stop entered", inFirst)
	joiner := make(chan error, 1)
	t.Cleanup(func() { unblock(); waitExecResult(t, joiner) })
	go func() { _, err := fx.h.StopByUser("lead", v.ID); joiner <- err; close(joiner) }()
	waitStopJoin(t)
	unblock()
	if err := waitExecResult(t, first); err == nil {
		t.Fatal("the first stop must fail")
	}
	if err := waitExecResult(t, joiner); err == nil {
		t.Fatal("a stop that joined the failed attempt must see its failure")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("the holder was asked %d times by the failed attempt and its joiner, want 1", got)
	}
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	intent, stopping, attempt := j.stopIntent, j.stopping, j.stopAttempt
	fx.h.mu.Unlock()
	if intent || stopping || attempt != nil {
		t.Fatalf("intent %v stopping %v attempt %v after the failed attempt", intent, stopping, attempt != nil)
	}
	fx.holders.mu.Lock()
	fx.holders.stopErr = nil
	fx.holders.mu.Unlock()
	sum, err := fx.h.StopByUser("lead", v.ID)
	if err != nil || sum.State != HostedStopped || !sum.StoppedByUser || sum.StopNotice != StopNoticeSent {
		t.Fatalf("the next stop = %+v, %v", sum, err)
	}
	for _, n := range fx.sessions.noticeList() {
		if strings.HasSuffix(n.event, ":exit") {
			t.Fatalf("a completion notice went for a user-stopped job: %+v", n)
		}
	}
	if len(stopNotices(fx)) != 1 {
		t.Fatalf("stop notices = %+v", stopNotices(fx))
	}
}
