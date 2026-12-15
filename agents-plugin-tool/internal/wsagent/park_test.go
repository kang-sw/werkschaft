// park_test.go holds the idle-child I/O storm fix tests: no heartbeat
// rewrites, and waiting children parked out of memory.
package wsagent

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func (r *Runner) residentConv(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.convs[id] != nil
}

func regStamp(t *testing.T, h *harness, id string) (string, time.Time) {
	t.Helper()
	path := wsdashboard.RegistrationPath(h.dir, id)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), info.ModTime()
}

// restartCounting restarts the runner over the same records with notify
// counted from after the start.
func restartCounting(h *harness, parked bool) *atomic.Int64 {
	h.runner.Close()
	h.config.ParkIdleChildren = parked
	var count atomic.Int64
	var armed atomic.Bool
	h.runner = NewRunner(h.config)
	h.runner.Start(func(string, string) {
		if armed.Load() {
			count.Add(1)
		}
	})
	h.t.Cleanup(h.runner.Close)
	ctx, cancel := wstestutil.WaitContext(h.t)
	defer cancel()
	if err := h.runner.WaitStartupLoaded(ctx); err != nil {
		h.t.Fatal(err)
	}
	armed.Store(true)
	return &count
}

func TestIdleConversationsRewriteNoRegistrationAndNotifyNothing(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	a, b := settledPair(t, h)
	notified := restartCounting(h, false)
	if !h.runner.residentConv(a) || !h.runner.residentConv(b) {
		t.Fatal("without parking the waiting children stay resident")
	}
	rawA, modA := regStamp(t, h, a)
	rawB, modB := regStamp(t, h, b)
	aConv := h.runner.conv(a)
	bConv := h.runner.conv(b)
	if aConv == nil || bConv == nil {
		t.Fatalf("expected resident convs for %s and %s", a, b)
	}
	// Drive many heartbeat intervals synchronously without sleeping.
	for range 12 {
		if !aConv.do(aConv.heartbeat) || !bConv.do(bConv.heartbeat) {
			t.Fatal("heartbeat failed on resident idle conversation")
		}
	}
	for id, was := range map[string]struct {
		raw string
		mod time.Time
	}{a: {rawA, modA}, b: {rawB, modB}} {
		raw, mod := regStamp(t, h, id)
		if raw != was.raw || !mod.Equal(was.mod) {
			t.Fatalf("%s: registration.json rewritten while idle", id)
		}
	}
	if n := notified.Load(); n != 0 {
		t.Fatalf("idle heartbeats notified the dashboard %d times", n)
	}
	if !h.runner.OwnsLive(a) || !h.runner.OwnsLive(b) {
		t.Fatal("a resident open child's liveness is the runner's")
	}
}

func TestIdleChildParksAndRehydratesOnSend(t *testing.T) {
	t.Parallel()
	h, got := agentHarness(t, func(o *Options) { o.ParkIdleChildren = true })
	a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	ap.reply("first done")
	wstestutil.Wait(t, "first turn settled and mailed", func() (bool, string) {
		rec := h.record(a)
		mails := got.lead()
		return rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && !rec.TurnOpen && len(mails) == 1,
			fmt.Sprintf("open=%v lastTurn=%+v mails=%d", rec.TurnOpen, rec.LastTurn, len(mails))
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+a || rep.env.Content != "first done" {
		t.Fatalf("first child mail = %+v", rep)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, a, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "first done" {
		t.Fatalf("first turn wait = %+v, %v", res, err)
	}
	h.asleep(a)
	wstestutil.Wait(t, "the child parked", func() (bool, string) {
		parked := h.runner.isParked(a)
		resident := h.runner.residentConv(a)
		return parked && !resident, fmt.Sprintf("parked=%v resident=%v", parked, resident)
	})
	before := h.record(a)
	if before.ClosedAt != "" || before.Parent == nil || before.LastTurn == nil || before.LastTurn.Result.Status != TurnDone {
		t.Fatalf("a parked child's record = %+v", before)
	}
	st := h.state(a)
	if st.Status == StatusClosed || st.Lifecycle != wsdashboard.SessionChildWaiting || !st.IsChild {
		t.Fatalf("a parked child's state = %+v", st)
	}
	if !h.runner.OwnsLive(a) || !h.runner.OwnsParked(a) {
		t.Fatal("a parked child is still owned live")
	}
	if len(h.runner.AgentList(h.leadCaller())) != 1 {
		t.Fatal("agent.list lost the parked child")
	}
	// No rewrite while parked across parked-expiry sweeps.
	raw, mod := regStamp(t, h, a)
	h.runner.sweepParkedExpiry()
	h.runner.sweepParkedExpiry()
	if raw2, mod2 := regStamp(t, h, a); raw2 != raw || !mod2.Equal(mod) {
		t.Fatal("a parked child's registration was rewritten")
	}

	n := h.backend.startCount()
	if _, err := h.runner.Send(a, "second"); err != nil {
		t.Fatal(err)
	}
	if !h.runner.residentConv(a) || h.runner.isParked(a) {
		t.Fatal("a send did not rehydrate the child")
	}
	p := h.backend.waitProc(t, n)
	if text := p.nextSent(t); !strings.Contains(text, "second") {
		t.Fatalf("the woken turn = %q", text)
	}
	after := h.runner.conv(a).record()
	if after.ReplyID != a || after.WSKey != before.WSKey || after.Parent == nil || *after.Parent != *before.Parent {
		t.Fatalf("rehydrated identity changed: %+v vs %+v", after, before)
	}
	if after.LastTurn == nil || after.LastTurn.Result.Status != TurnDone || after.LastTurn.Mark != before.LastTurn.Mark {
		t.Fatalf("settlement stamp lost across the park: %+v vs %+v", after.LastTurn, before.LastTurn)
	}
	p.reply("second done")
	wstestutil.Wait(t, "second turn settled and mailed", func() (bool, string) {
		rec := h.record(a)
		mails := got.lead()
		return !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && len(mails) == 2,
			fmt.Sprintf("open=%v lastTurn=%+v mails=%d", rec.TurnOpen, rec.LastTurn, len(mails))
	})
	if rep := got.lead()[1]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+a || rep.env.Content != "second done" {
		t.Fatalf("second child mail = %+v", rep)
	}
	if res, err := h.runner.Wait(ctx, a, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "second done" {
		t.Fatalf("second turn wait = %+v, %v", res, err)
	}
	h.asleep(a)
	wstestutil.Wait(t, "parks again", func() (bool, string) {
		parked := h.runner.isParked(a)
		resident := h.runner.residentConv(a)
		return parked && !resident, fmt.Sprintf("parked=%v resident=%v", parked, resident)
	})
}

func TestDaemonStartKeepsWaitingChildrenParked(t *testing.T) {
	t.Parallel()
	h, clk := expiryHarness(t)
	a, b := settledPair(t, h)
	h.runner.Close()
	h.config.ParkIdleChildren = true
	h.start()
	if h.runner.residentConv(a) || h.runner.residentConv(b) || !h.runner.isParked(a) || !h.runner.isParked(b) {
		t.Fatal("a start built loops for waiting children")
	}
	list := h.runner.AgentList(h.leadCaller())
	if len(list) != 1 || list[0].Address != AgentAddress(a) {
		t.Fatalf("agent.list = %+v", list)
	}
	if kids := h.runner.Children(ParentRef{Kind: ParentConversation, ReplyID: a}); len(kids) != 1 || kids[0].ID != b {
		t.Fatalf("the parked child's children = %+v", kids)
	}
	// A release of the checkout they are bound in meets them.
	if len(h.runner.boundConvs(canonicalWorktreePath(h.root))) == 0 {
		t.Fatal("a checkout release does not see the parked children")
	}
	for _, id := range []string{a, b} {
		wstestutil.Wait(t, "parks again", func() (bool, string) {
			parked := h.runner.isParked(id)
			resident := h.runner.residentConv(id)
			return parked && !resident, fmt.Sprintf("id=%s parked=%v resident=%v", id, parked, resident)
		})
	}
	// Past the expiry the one sweep retires the subtree.
	clk.advance(3 * day)
	wstestutil.Wait(t, "the parked subtree expired", func() (bool, string) {
		expA := retainedExpired(h, a)
		expB := retainedExpired(h, b)
		return expA && expB, fmt.Sprintf("expA=%v expB=%v", expA, expB)
	})
}

func TestDaemonStartParkedChildWakesOnSend(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	a, _ := settledPair(t, h)
	h.runner.Close()
	h.config.ParkIdleChildren = true
	h.start()
	if !h.runner.isParked(a) {
		t.Fatal("not parked at start")
	}
	n := h.backend.startCount()
	if _, err := h.runner.Send(a, "wake up"); err != nil {
		t.Fatal(err)
	}
	p := h.backend.waitProc(t, n)
	if text := p.nextSent(t); !strings.Contains(text, "wake up") {
		t.Fatalf("woken turn = %q", text)
	}
}
