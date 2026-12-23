package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

func TestMailboxSweepThresholdTune(t *testing.T) {
	paths := wsmailbox.Paths{Config: wsconfig.Options{ConfigHome: t.TempDir()}, State: wsstate.Options{CacheHome: t.TempDir()}}
	sent := time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
	if err := paths.Store().WithReplyLock(func(s *wsmailbox.ReplyStore) error {
		s.Queues = wsmailbox.AppendQueue(s.Queues, "recipient", wsmailbox.Envelope{ReplyTo: "id:sender", Content: "hello", SentAt: sent.Format(time.RFC3339)})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r := wsconfig.NewResolver(paths.Config, nil, nil, nil)
	tune := func(raw string) {
		t.Helper()
		if err := r.Set(mcp.DashboardMailboxUndeliveredKey, raw, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	if got := mailboxUndeliveredThreshold(paths.Config); got != 3*time.Minute {
		t.Fatalf("default = %v", got)
	}
	if err := r.Set(mcp.DashboardMailboxUndeliveredKey, "1", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err == nil {
		t.Fatal("project-scope tune accepted")
	}
	tune("10")
	if posted, err := paths.SweepUndelivered(sent.Add(4*time.Minute), mailboxUndeliveredThreshold(paths.Config)); err != nil || posted != 0 {
		t.Fatalf("threshold 10: %d, %v", posted, err)
	}
	tune("2")
	if posted, err := paths.SweepUndelivered(sent.Add(4*time.Minute), mailboxUndeliveredThreshold(paths.Config)); err != nil || posted != 1 {
		t.Fatalf("threshold 2: %d, %v", posted, err)
	}
	for _, raw := range []string{"0", "-1", "1.5", "invalid", "9223372036854775807"} {
		tune(raw) // raw store writes stand in for hand-edited invalid config.
		if got := mailboxUndeliveredThreshold(paths.Config); got != 3*time.Minute {
			t.Fatalf("invalid %q = %v", raw, got)
		}
	}
}

func TestMailboxSweepStartsWithoutDashboardSessionsAndWakes(t *testing.T) {
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	paths := wsmailbox.Paths{}
	if err := paths.Store().WithReplyLock(func(s *wsmailbox.ReplyStore) error {
		s.Queues = wsmailbox.AppendQueue(s.Queues, "recipient", wsmailbox.Envelope{ReplyTo: "id:sender", Content: "hello", SentAt: time.Now().Add(-4 * time.Minute).UTC().Format(time.RFC3339)})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wake := wswake.Mailbox.Subscribe()
	defer wake.Close()
	stop := startMailboxSweep(io.Discard)
	defer stop()
	wstestutil.WaitSignal(t, "sweep wakes waits", wake.Hard())
	s, err := paths.Store().LoadReply()
	if err != nil || len(s.Queues["sender"]) != 1 {
		t.Fatalf("system notice missing: %+v, %v", s, err)
	}
	// No listed dashboard registration was needed.
	cache, _ := wsstate.CacheRoot(wsstate.Options{})
	if _, err := os.Stat(filepath.Join(cache, "dashboard", "sessions")); !os.IsNotExist(err) {
		t.Fatalf("unexpected dashboard sessions: %v", err)
	}
}

// The reply-entry reap rides the existing safety pass (every
// mailboxSafetyInterval), never the changed-path tick: a changed store
// between safety passes must not re-run ReapReply.
func TestMailboxMaintenanceReapsReplyOnSafetyPassOnly(t *testing.T) {
	paths := wsmailbox.Paths{Config: wsconfig.Options{ConfigHome: t.TempDir()}, State: wsstate.Options{CacheHome: t.TempDir()}}
	pers, err := wsmailbox.OpenPersistent(paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pers.Close() })
	store := paths.Store()
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	if err := store.WithReplyLock(func(s *wsmailbox.ReplyStore) error {
		s.Entries = map[string]wsmailbox.ReplyEntry{
			"expiredone": {LastSeen: t0.Add(-40 * 24 * time.Hour).Format(time.RFC3339)},
			"freshone":   {LastSeen: t0.Add(-time.Hour).Format(time.RFC3339)},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	maintenance, _ := deadlineMaintenance()
	reapCalls := 0
	maintenance.reapReply = func(now time.Time) error {
		reapCalls++
		return store.ReapReply(now)
	}
	maintenance.step(t0, nil)
	if reapCalls != 1 {
		t.Fatalf("safety pass reap calls = %d, want 1", reapCalls)
	}
	if full, err := store.LoadReply(); err != nil || full.Entries["expiredone"].LastSeen != "" || full.Entries["freshone"].LastSeen == "" {
		t.Fatalf("after safety reap entries = %v, %v; want expired gone, fresh kept", full.Entries, err)
	}
	maintenance.step(t0.Add(time.Minute), []string{"reply"})
	if reapCalls != 1 {
		t.Fatalf("changed-path tick re-ran reap: calls = %d, want 1", reapCalls)
	}
	maintenance.step(t0.Add(mailboxSafetyInterval), nil)
	if reapCalls != 2 {
		t.Fatalf("next safety pass reap calls = %d, want 2", reapCalls)
	}
}
