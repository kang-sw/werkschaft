package wslockremote

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteStartKeepaliveReplacesWatchdogTicker(t *testing.T) {
	clock := newFakeClock()
	a, b := net.Pipe()
	defer b.Close()
	c := NewConn(a, a, testNonce(t), ConnOptions{Clock: clock, Keepalive: time.Minute})
	defer c.Close()
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	clock.mu.Lock()
	first := clock.ticks[0]
	clock.mu.Unlock()
	if err := c.SetKeepalive(0); err == nil {
		t.Fatal("accepted zero keepalive")
	}
	if err := c.SetKeepalive(4 * time.Second); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "old watchdog ticker stopped", first.stopped)
	wstestutil.Wait(t, "new watchdog ticker installed", func() (bool, string) {
		clock.mu.Lock()
		defer clock.mu.Unlock()
		return len(clock.ticks) == 2, fmt.Sprint(len(clock.ticks))
	})
	clock.advance(4 * time.Second)
	wstestutil.WaitSignal(t, "replacement silence budget elapsed", c.Done())
	if !errors.Is(c.Err(), ErrKeepaliveTimeout) {
		t.Fatal(c.Err())
	}
}
