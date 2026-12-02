package wsholdergo

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type graceProcess struct {
	*fakeProcess
	term chan struct{}
	once sync.Once
}

func (p *graceProcess) SignalTree(signal string) error {
	if signal == "TERM" {
		p.once.Do(func() { close(p.term) })
		return nil
	}
	return p.fakeProcess.SignalTree(signal)
}
func TestRequestStopSurvivesImmediateClientClose(t *testing.T) {
	clock := newClock()
	p := &graceProcess{fakeProcess: newProcess(), term: make(chan struct{})}
	t.Cleanup(p.finish)
	s := testService(t, Options{Clock: clock, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	c := testClient(t, s)
	ctx := testContext(t)
	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.Spawn(ctx, fakeSpec(t, id))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Supports("request_stop") {
		t.Fatal("request_stop not advertised")
	}
	if err = c.RequestStop(ctx, id, st.AttachmentEpoch); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.wait:
		t.Fatal("request waited until exit")
	default:
	}
	c.Close()
	wstestutil.WaitSignal(t, "holder-owned TERM", p.term)
	wstestutil.Wait(t, "holder grace armed", func() (bool, string) {
		clock.mu.Lock()
		defer clock.mu.Unlock()
		for timer := range clock.timers {
			if timer.due.Equal(clock.now.Add(5 * time.Second)) {
				return true, ""
			}
		}
		return false, "TERM grace not armed"
	})
	clock.Advance(5 * time.Second)
	wstestutil.WaitSignal(t, "holder-owned KILL after disconnect", p.closed)
	st = waitState(t, s, id, "exited")
	if st.Exit == nil {
		t.Fatal("holder failed to retain exit")
	}
}
