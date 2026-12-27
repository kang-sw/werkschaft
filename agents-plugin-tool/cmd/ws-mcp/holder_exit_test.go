package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
)

func TestPersistHolderExitSurvivesCleanup(t *testing.T) {
	dir := t.TempDir()
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{ReplyID: "abc", Hosted: true}); err != nil {
		t.Fatal(err)
	}
	holderDir := filepath.Join(dir, wsholder.DirName, "old")
	if err := os.MkdirAll(holderDir, 0700); err != nil {
		t.Fatal(err)
	}
	desc := wsholder.Descriptor{ID: "old", PID: 99999999, Port: 1234, Token: "token", Session: json.RawMessage(`{"kind":"lead","reply_id":"abc"}`)}
	raw, _ := json.Marshal(desc)
	if err := os.WriteFile(filepath.Join(holderDir, "descriptor.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(holderDir, "exit.json"), []byte(`{"exit_code":1,"reason":"child_exited","stopped_at":"2026-01-02T00:00:00Z"}`), 0600); err != nil {
		t.Fatal(err)
	}
	manager := wsholder.New(wsholder.Options{Dir: filepath.Join(dir, wsholder.DirName), OnExit: persistHolderExit(dir, nil)})
	defer manager.Close()
	manager.Scan()
	if _, err := os.Stat(holderDir); !os.IsNotExist(err) {
		t.Fatalf("holder directory: %v", err)
	}
	row, err := wsdashboard.ReadRegistration(dir, "abc")
	if err != nil || row.HostExitCode == nil || *row.HostExitCode != 1 || row.HostExitReason != "child_exited" || row.HostStoppedAt != "2026-01-02T00:00:00Z" {
		t.Fatalf("row: %+v, %v", row, err)
	}
}

func TestPersistHolderExitSkipsNewerHolder(t *testing.T) {
	dir := t.TempDir()
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{ReplyID: "abc", Hosted: true}); err != nil {
		t.Fatal(err)
	}
	other := wsholder.Descriptor{ID: "new", PID: 42, Port: 1234, Token: "token", StartedAt: 20, Session: json.RawMessage(`{"kind":"lead","reply_id":"abc"}`)}
	path := filepath.Join(dir, wsholder.DirName, other.ID)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(other)
	if err := os.WriteFile(filepath.Join(path, "descriptor.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	old := wsholder.Descriptor{ID: "old", StartedAt: 10, Session: other.Session}
	if err := persistHolderExit(dir, nil)(old, wsholder.Exit{Reason: "stop"}); err != nil {
		t.Fatal(err)
	}
	row, err := wsdashboard.ReadRegistration(dir, "abc")
	if err != nil {
		t.Fatal(err)
	}
	if row.HostExitReason != "" {
		t.Fatalf("stale exit persisted: %+v", row)
	}
}

func TestPersistHolderExit(t *testing.T) {
	dir := t.TempDir()
	row := wsdashboard.Registration{ReplyID: "abc", Hosted: true, Project: "project"}
	if err := wsdashboard.WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	save := persistHolderExit(dir, nil)
	desc := wsholder.Descriptor{Session: json.RawMessage(`{"kind":"lead","reply_id":"abc"}`)}
	zero := 0
	exit := wsholder.Exit{ExitCode: &zero, Reason: "child_exit", StoppedAt: "2026-01-02T00:00:00Z"}
	if err := save(desc, exit); err != nil {
		t.Fatal(err)
	}
	got, err := wsdashboard.ReadRegistration(dir, "abc")
	if err != nil {
		t.Fatal(err)
	}
	if got.HostExitCode == nil || *got.HostExitCode != 0 || got.HostExitReason != exit.Reason || got.HostStoppedAt != exit.StoppedAt || got.Project != row.Project {
		t.Fatalf("row: %+v", got)
	}
	older := wsholder.Exit{Reason: "old", StoppedAt: "2026-01-01T00:00:00Z"}
	if err := save(desc, older); err != nil {
		t.Fatal(err)
	}
	got, _ = wsdashboard.ReadRegistration(dir, "abc")
	if got.HostExitReason != exit.Reason {
		t.Fatalf("older exit replaced newer: %+v", got)
	}
	row.Hosted = false
	if err := wsdashboard.WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	if err := save(desc, exit); err != nil {
		t.Fatal(err)
	}
	got, _ = wsdashboard.ReadRegistration(dir, "abc")
	if got.HostExitCode != nil || got.HostExitReason != "" {
		t.Fatalf("foreign row changed: %+v", got)
	}
}

func TestPersistCoreHolderExitUsesMemoryListing(t *testing.T) {
	dir := t.TempDir()
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{ReplyID: "abc", Hosted: true}); err != nil {
		t.Fatal(err)
	}
	session := json.RawMessage(`{"kind":"lead","reply_id":"abc"}`)
	old := wsholder.Descriptor{ID: "gc-old-1", StartedAt: 10, Session: session}
	listing := func() wsholder.Listing {
		return wsholder.Listing{Holders: []wsholder.Info{{ID: "gc-new-1", StartedAt: 20000, Session: session}}}
	}
	save := persistHolderExit(dir, nil, listing)
	if err := save(old, wsholder.Exit{Reason: "stop"}); err != nil {
		t.Fatal(err)
	}
	row, err := wsdashboard.ReadRegistration(dir, "abc")
	if err != nil || row.HostExitReason != "" {
		t.Fatalf("new Core lead overwritten: %+v %v", row, err)
	}
	// A regular file at holders/ makes any legacy directory read fail. The
	// supplied memory view must still allow the current Core exit to persist.
	if err := os.WriteFile(filepath.Join(dir, "holders"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	empty := func() wsholder.Listing { return wsholder.Listing{} }
	if err := persistHolderExit(dir, nil, empty)(old, wsholder.Exit{Reason: "child_exited", StoppedAt: "2026-12-02T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	row, err = wsdashboard.ReadRegistration(dir, "abc")
	if err != nil || row.HostExitReason != "child_exited" {
		t.Fatalf("Core exit absent: %+v %v", row, err)
	}
}

func TestPersistHolderExitAfterIdleStop(t *testing.T) {
	stop := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	sec := float64(stop.Unix())
	for _, tc := range []struct {
		name     string
		started  float64
		delay    time.Duration
		fraction time.Duration
		skip     bool
	}{
		{"same-second", sec - 0.25, time.Nanosecond, 0, true},
		{"late-cleanup", sec - 1, time.Minute, 0, true},
		{"restarted", sec + 0.25, time.Second, 0, false},
		{"equal", sec, time.Second, 0, false},
		{"unknown", 0, time.Second, 0, false},
		{"fractional-equal", float64(stop.Add(120*time.Nanosecond).UnixNano()) / float64(time.Second), time.Second, 120 * time.Nanosecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			row := wsdashboard.Registration{ReplyID: "abc", Hosted: true, HostStopped: true, HostExitReason: "idle_timeout", HostStoppedAt: stop.Add(tc.fraction).Format(time.RFC3339Nano)}
			if err := wsdashboard.WriteRegistration(dir, row); err != nil {
				t.Fatal(err)
			}
			desc := wsholder.Descriptor{ID: "gc-test", StartedAt: tc.started, Session: json.RawMessage(`{"kind":"lead","reply_id":"abc"}`)}
			code := 1
			exit := wsholder.Exit{Reason: "child_exited", ExitCode: &code, StoppedAt: stop.Add(tc.delay).Format(time.RFC3339Nano), Detail: "private-detail"}
			var log bytes.Buffer
			if err := persistHolderExit(dir, &log)(desc, exit); err != nil {
				t.Fatal(err)
			}
			got, err := wsdashboard.ReadRegistrationFresh(dir, row.ReplyID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.skip {
				if !strings.Contains(log.String(), "reply_id=abc") || !strings.Contains(log.String(), desc.ID) || !strings.Contains(log.String(), "started_before_idle_stop") || strings.Contains(log.String(), exit.Detail) {
					t.Errorf("unexpected skip log: %q", log.String())
				}
				if got.HostExitReason != row.HostExitReason || got.HostStoppedAt != row.HostStoppedAt || got.HostExitCode != nil {
					t.Errorf("late exit overwrote stop: %+v", got)
				}
			} else if got.HostExitReason != exit.Reason || got.HostStoppedAt != exit.StoppedAt || got.HostExitCode == nil || *got.HostExitCode != code {
				t.Errorf("crash not recorded: %+v", got)
			}
		})
	}
}
