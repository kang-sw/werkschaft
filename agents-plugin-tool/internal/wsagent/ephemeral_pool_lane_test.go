package wsagent

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestEphemeralPoolLanesRunSideBySide(t *testing.T) {
	t.Parallel()
	entered, release := make(chan string, 3), make(chan struct{})
	backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
		p := newFakeEphemeralProcess(idx, true)
		reply := p.onSend
		p.onSend = func(p *fakeEphemeralProcess, text string) {
			entered <- text
			<-release
			reply(p, text)
		}
		return p
	}}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1,
	})
	defer pool.Close()
	spec := func(lane string) AcquireSpec {
		return AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: PureOneShot, SystemPrompt: "s", Lane: lane}
	}
	if slotKeyFor(spec(" ")) != slotKeyFor(spec("")) {
		t.Fatal("a blank lane is not the shared slot")
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	results := make(chan error, 3)
	run := func(lane, prompt string) {
		go func() {
			_, err := pool.Execute(ctx, EphemeralRequest{Acquire: spec(lane), Prompt: prompt})
			results <- err
		}()
	}

	// Neither turn can end before both have begun.
	run("a", "a1")
	run("b", "b1")
	started := map[string]bool{ephemeralAwait(t, "first turn", entered): true, ephemeralAwait(t, "second turn", entered): true}
	if !started["a1"] || !started["b1"] || pool.SlotCount() != 2 {
		t.Fatalf("started %v on %d slots", started, pool.SlotCount())
	}
	// The same lane, spelled with spaces, waits for its slot.
	run(" a ", "a2")
	waitEphemeralQueue(t, pool, spec("a"))
	if len(entered) != 0 || pool.SlotCount() != 2 {
		t.Fatalf("the queued call ran: %d entered, %d slots", len(entered), pool.SlotCount())
	}
	close(release)
	for range 3 {
		if err := ephemeralAwait(t, "result", results); err != nil {
			t.Fatal(err)
		}
	}
	if pool.SlotCount() != 2 {
		t.Fatalf("%d slots, want 2", pool.SlotCount())
	}
}

// activityInSend delivers a whole turn before Send returns. Its events channel
// has no buffer, so each delivery waits for the pool to read.
type activityInSend struct {
	*fakeEphemeralProcess
	fired  chan struct{}
	calls  atomic.Int32
	before int32 // callbacks seen after metadata only
}

func (p *activityInSend) Send(string) error {
	p.events <- Event{Live: &wslive.Event{Kind: wslive.KindStatus}}
	p.events <- Event{SessionID: "metadata"} // the status event is handled now
	p.before = p.calls.Load()
	p.events <- Event{TurnStart: true}
	<-p.fired
	p.events <- Event{ModelContent: true}
	p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "ok", Final: true}}
	p.events <- Event{TurnEnd: true}
	return nil
}

func TestEphemeralPoolOnTurnActivityFiresOnceDuringSend(t *testing.T) {
	t.Parallel()
	proc := &activityInSend{fakeEphemeralProcess: newFakeEphemeralProcess(1, true), fired: make(chan struct{})}
	proc.events = make(chan Event)
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends: map[string]Backend{BackendClaude: ephemeralBackendFunc(func(context.Context, StartSpec) (Process, error) {
			return proc, nil
		})},
		ScratchRoot: t.TempDir(), SweepInterval: -1,
	})
	defer pool.Close()
	reply, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire: AcquireSpec{Harness: BackendClaude, Model: "haiku"}, Prompt: "x",
		OnTurnActivity: func() {
			if proc.calls.Add(1) == 1 {
				close(proc.fired)
			}
		},
	})
	if err != nil || reply != "ok" {
		t.Fatalf("Execute = %q, %v", reply, err)
	}
	if calls := proc.calls.Load(); calls != 1 || proc.before != 0 {
		t.Fatalf("callback ran %d times, %d of them on metadata", calls, proc.before)
	}
}
