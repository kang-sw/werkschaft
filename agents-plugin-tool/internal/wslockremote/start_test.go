package wslockremote

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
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

func TestValidateStartWave2aPriority(t *testing.T) {
	base := func(priority string) Control {
		return Control{
			Type:         ControlStart,
			Lane:         "build",
			Domain:       uuid.NewString(),
			Project:      "sample",
			WorktreeKey:  "wt-1",
			RemoteRoot:   t.TempDir(),
			Argv:         []string{"echo", "ok"},
			Priority:     priority,
			Exclusive:    true,
			JobBreakaway: true,
		}
	}
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", wslock.PriorityNormal},
		{wslock.PriorityNormal, wslock.PriorityNormal},
		{wslock.PriorityUser, wslock.PriorityUser},
	} {
		s := base(tc.in)
		if err := ValidateStart(&s); err != nil {
			t.Fatalf("priority %q rejected: %v", tc.in, err)
		}
		if s.Priority != tc.want || !s.Exclusive || !s.JobBreakaway {
			t.Fatalf("normalized=%+v want priority=%q", s, tc.want)
		}
	}
	for _, bad := range []string{"high", "USER", "admin", " normal"} {
		s := base(bad)
		err := ValidateStart(&s)
		if err == nil || !strings.Contains(err.Error(), "invalid priority") {
			t.Fatalf("priority %q: err=%v", bad, err)
		}
	}
}

func TestValidateStartSyncRootAndPolicy(t *testing.T) {
	base := Control{Type: ControlStart, Lane: "build", Domain: uuid.NewString(), Project: "sample", WorktreeKey: "wt-1", RemoteRoot: t.TempDir(), Argv: []string{"echo"}, Sync: []string{"."}, Excludes: []string{"a/**/b"}}
	for _, policy := range []string{"", SymlinkPreserve, SymlinkSkip, SymlinkError} {
		s := base
		s.SymlinkPolicy = policy
		if err := ValidateStart(&s); err != nil {
			t.Fatal(policy, err)
		}
	}
	for _, field := range []string{"cwd", "fetch", "symlink_policy"} {
		s := base
		switch field {
		case "cwd":
			s.Cwd = "."
		case "fetch":
			s.Fetch = []string{"."}
		case "symlink_policy":
			s.SymlinkPolicy = "follow"
		}
		if err := ValidateStart(&s); err == nil {
			t.Fatal("accepted", field)
		}
	}
}
