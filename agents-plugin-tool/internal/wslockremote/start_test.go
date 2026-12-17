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

func TestValidateStartWave2dFields(t *testing.T) {
	base := func(mode string) Control {
		c := Control{
			Type:              ControlStart,
			Mode:              mode,
			Lane:              "build",
			Domain:            uuid.NewString(),
			Project:           "sample",
			WorktreeKey:       "wt-1",
			RemoteRoot:        t.TempDir(),
			RemoteLinks:       map[string]string{"./deps/sdk/": `C:\SDK Cache\v1`},
			MaxCPUCount:       28,
			GuardProcesses:    []string{"render.exe"},
			GuardOverrideFile: ".ws-guard-override",
		}
		if mode != ModeHold {
			c.Argv = []string{"echo", "ok"}
		}
		return c
	}
	for _, mode := range []string{ModeRun, ModeProbe, ModeHold} {
		s := base(mode)
		if err := ValidateStart(&s); err != nil {
			t.Fatalf("mode %q rejected valid Wave 2d start: %v", mode, err)
		}
		if _, ok := s.RemoteLinks["deps/sdk"]; !ok {
			t.Fatalf("mode %q did not normalize remote_links key: %+v", mode, s.RemoteLinks)
		}
	}

	invalid := []struct {
		name   string
		mutate func(*Control)
	}{
		{"negative_max_cpu_count", func(c *Control) { c.MaxCPUCount = -1 }},
		{"remote_links_traversal_key", func(c *Control) { c.RemoteLinks = map[string]string{"../deps": "/opt/deps"} }},
		{"remote_links_overlap_key", func(c *Control) { c.RemoteLinks = map[string]string{"deps": "/a", "deps/sub": "/b"} }},
		{"remote_links_unc_target", func(c *Control) { c.RemoteLinks = map[string]string{"deps": `\\server\share`} }},
		{"guard_process_separator", func(c *Control) { c.GuardProcesses = []string{"bin/app.exe"} }},
		{"guard_process_untrimmed", func(c *Control) { c.GuardProcesses = []string{" app.exe"} }},
		{"guard_override_traversal", func(c *Control) { c.GuardOverrideFile = "../override" }},
		{"guard_override_unc", func(c *Control) { c.GuardOverrideFile = `\\server\share\flag` }},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			s := base(ModeRun)
			tc.mutate(&s)
			if err := ValidateStart(&s); err == nil {
				t.Fatalf("ValidateStart accepted %s", tc.name)
			}
		})
	}
}

func TestNormalizeStartWindowsRoot(t *testing.T) {
	for _, root := range []string{`D:/ws-lock`, `D:\ws-lock`} {
		got, err := normalizeStartRoot(root, "windows")
		if err != nil || got != `D:\ws-lock` {
			t.Fatalf("%q: %q %v", root, got, err)
		}
		got, err = normalizeStartRoot(root, "linux")
		if err != nil || got != root {
			t.Fatalf("POSIX changed: %q %v", got, err)
		}
	}
	for _, root := range []string{`D:/ws-lock/`, `D:/ws-lock/./x`, `D:/ws-lock/../x`, `D:/ws-lock//sub`} {
		if _, err := normalizeStartRoot(root, "windows"); err == nil {
			t.Fatal("accepted", root)
		}
	}
}

func TestValidateStartGuardProcessGlobs(t *testing.T) {
	base := func(mode string) Control {
		c := Control{Type: ControlStart, Mode: mode, Lane: "build", Domain: uuid.NewString(), Project: "sample", WorktreeKey: "wt-1", RemoteRoot: t.TempDir()}
		if mode != ModeHold {
			c.Argv = []string{"echo", "ok"}
		}
		return c
	}
	literals := []string{"*", "**", "*.exe", "?", "[", "[unclosed", "inspect*"}
	globs := []string{"inspect*", "tgv-*.exe", "app-?", "[a-z]*", "[*]", "*??", "??*"}
	for _, mode := range []string{ModeRun, ModeProbe, ModeHold} {
		t.Run(mode+"/legacy literals", func(t *testing.T) {
			s := base(mode)
			s.GuardProcesses = append([]string(nil), literals...)
			if err := ValidateStart(&s); err != nil {
				t.Fatalf("ValidateStart rejected legacy literals: %v", err)
			}
		})
		t.Run(mode+"/globs", func(t *testing.T) {
			s := base(mode)
			s.GuardProcesses = []string{"*", "[", "inspect*"}
			s.GuardProcessGlobs = append([]string(nil), globs...)
			if err := ValidateStart(&s); err != nil {
				t.Fatalf("ValidateStart rejected valid globs: %v", err)
			}
		})
	}
	t.Run("combined 128", func(t *testing.T) {
		s := base(ModeRun)
		for i := 0; i < 64; i++ {
			s.GuardProcesses = append(s.GuardProcesses, fmt.Sprintf("lit-%d.exe", i))
			s.GuardProcessGlobs = append(s.GuardProcessGlobs, fmt.Sprintf("app-%d*", i))
		}
		if err := ValidateStart(&s); err != nil {
			t.Fatal(err)
		}
	})
	invalid := []struct {
		name   string
		mutate func(*Control)
	}{
		{"malformed open class", func(c *Control) { c.GuardProcessGlobs = []string{"inspect["} }},
		{"malformed suffix after wildcard", func(c *Control) { c.GuardProcessGlobs = []string{"inspect*["} }},
		{"malformed class with exe suffix", func(c *Control) { c.GuardProcessGlobs = []string{"inspect[.exe"} }},
		{"empty normalized exe suffix", func(c *Control) { c.GuardProcessGlobs = []string{".exe"} }},
		{"universal star", func(c *Control) { c.GuardProcessGlobs = []string{"*"} }},
		{"universal star exe suffix", func(c *Control) { c.GuardProcessGlobs = []string{"*.exe"} }},
		{"universal question star", func(c *Control) { c.GuardProcessGlobs = []string{"?*"} }},
		{"universal star question", func(c *Control) { c.GuardProcessGlobs = []string{"*?"} }},
		{"universal double star", func(c *Control) { c.GuardProcessGlobs = []string{"**"} }},
		{"separator", func(c *Control) { c.GuardProcessGlobs = []string{"bin/app*"} }},
		{"untrimmed", func(c *Control) { c.GuardProcessGlobs = []string{" app*"} }},
		{"empty", func(c *Control) { c.GuardProcessGlobs = []string{""} }},
		{"control character", func(c *Control) { c.GuardProcessGlobs = []string{"app*\n"} }},
		{"combined 129", func(c *Control) {
			c.GuardProcesses = make([]string, 128)
			for i := range c.GuardProcesses {
				c.GuardProcesses[i] = fmt.Sprintf("lit-%d.exe", i)
			}
			c.GuardProcessGlobs = []string{"app*"}
		}},
		{"globs 129", func(c *Control) {
			for i := 0; i < 129; i++ {
				c.GuardProcessGlobs = append(c.GuardProcessGlobs, fmt.Sprintf("app-%d*", i))
			}
		}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			s := base(ModeRun)
			tc.mutate(&s)
			if err := ValidateStart(&s); err == nil {
				t.Fatalf("ValidateStart accepted %s", tc.name)
			}
		})
	}
}
