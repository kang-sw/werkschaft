package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

type guardListerFunc func() ([]string, error)

func (f guardListerFunc) ListProcesses() ([]string, error) { return f() }
func fixedGuardLister(names ...string) ProcessLister {
	return guardListerFunc(func() ([]string, error) { return names, nil })
}

func TestRemoteGuardNames(t *testing.T) {
	for raw, want := range map[string]string{" App.EXE ": "app", `/usr/bin/APP`: "app", `C:\tools\APP.ExE`: "app", "  ": ""} {
		if got := normalizeGuardProcessName(raw); got != want {
			t.Errorf("%q -> %q want %q", raw, got, want)
		}
	}
	if got, err := matchGuardProcess([]string{"", " First.exe ", "second"}, nil, []string{"SECOND.exe", `/tools/FIRST`}); err != nil || got != "First.exe" {
		t.Fatal(got, err)
	}
	if got, err := matchGuardProcess([]string{"app"}, nil, []string{"other"}); err != nil || got != "" {
		t.Fatal(got, err)
	}
}

func TestRemoteGuardOverride(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	file := filepath.Join(root, "sub", "override")
	controllerPut(t, file, "enabled")
	for _, path := range []string{file, "sub/override"} {
		if active, notice := guardOverrideActive(root, path); !active || notice != "" {
			t.Fatalf("%s: %v %q", path, active, notice)
		}
	}
	for _, path := range []string{"", "absent", "absent/override"} {
		if active, notice := guardOverrideActive(root, path); active || notice != "" {
			t.Fatalf("missing %s: %v %q", path, active, notice)
		}
	}
	for _, path := range []string{"sub", "../override"} {
		if active, notice := guardOverrideActive(root, path); active || notice == "" {
			t.Fatalf("invalid %s: %v %q", path, active, notice)
		}
	}
	target := wstestutil.CanonicalTempDir(t)
	controllerPut(t, filepath.Join(target, "override"), "enabled")
	if err := createRemoteLink(filepath.Join(root, "linked"), target); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"linked/override", filepath.Join(root, "linked", "override")} {
		if active, notice := guardOverrideActive(root, path); active || !strings.Contains(notice, "ancestor") {
			t.Fatalf("linked parent %s: %v %q", path, active, notice)
		}
	}
	t.Run("file symlink", func(t *testing.T) {
		path := filepath.Join(root, "file-link")
		if err := os.Symlink(file, path); err != nil {
			t.Skipf("file symlinks unavailable: %v", err)
		}
		if active, notice := guardOverrideActive(root, path); active || notice == "" {
			t.Fatalf("file link: %v %q", active, notice)
		}
	})
	matched, notice, err := checkRemoteGuard(root, []string{"app"}, nil, "sub/override", remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) { t.Error("override enumerated processes"); return nil, nil })})
	if matched != "" || notice != "" || err != nil {
		t.Fatalf("override bypass: %q %q %v", matched, notice, err)
	}
}

func TestRemoteGuardWatcher(t *testing.T) {
	clock := newControllerTimerClock(time.Unix(1000, 0))
	var active atomic.Bool
	guard := remoteGuardDeps{Clock: clock, Lister: guardListerFunc(func() ([]string, error) {
		if active.Load() {
			return []string{"APP.exe"}, nil
		}
		return nil, nil
	})}
	ch, stop := startRemoteGuardWatcher(context.Background(), "", []string{"app"}, nil, "", guard, nil)
	defer stop()
	clock.waitTimer(t, remoteGuardPollInterval)
	active.Store(true)
	clock.advanceTimers(t, make(chan struct{}), remoteGuardPollInterval)
	if got := spikeResult(t, "guard trigger", ch); got != "app" {
		t.Fatal(got)
	}
}

func TestRemoteGuardPruneRoundTripAndSkip(t *testing.T) {
	o := pruneFixture(t)
	stale := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 4)
	cache := goCacheFile(t, o, "00/old", 20*time.Hour, 16)
	start := wslockremote.Control{RemoteRoot: o.Root, PruneTTLHours: 24, PruneGocacheMaxBytes: 1, PruneGocacheProtectHours: 12, GuardProcesses: []string{"app.exe"}, GuardOverrideFile: "allow"}
	var diagnostic bytes.Buffer
	invoked := false
	startRemotePruneWith(start, o.LockRoot, &diagnostic, func(cmd *exec.Cmd) error {
		invoked = true
		if len(cmd.Args) != 3 || cmd.Args[1] != "lock-remote-prune" {
			t.Fatalf("argv=%v", cmd.Args)
		}
		code := lockRemotePruneWith(cmd.Args[2:], func(got remotePruneOptions) error {
			if !reflect.DeepEqual(got.GuardProcesses, start.GuardProcesses) || got.GuardOverrideFile != "allow" || got.GocacheMaxBytes != 1 || got.GocacheProtectHours != 12 {
				t.Fatalf("round trip: %+v", got)
			}
			got.Guard = remoteGuardDeps{Lister: fixedGuardLister("APP")}
			return remotePrune(got)
		})
		if code != 0 {
			t.Fatal(code)
		}
		return nil
	})
	if !invoked || diagnostic.Len() != 0 {
		t.Fatalf("launch=%v notice=%s", invoked, &diagnostic)
	}
	pruneExists(t, stale, true)
	pruneExists(t, cache, true)
	for _, name := range []string{".ws-prune-last", ".ws-prune-notice", ".ws-prune-admission.lock", ".ws-prune.lock"} {
		pruneExists(t, filepath.Join(o.Root, name), false)
	}
	o.GuardProcesses, o.Guard = []string{"app"}, remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) { return nil, errors.New("enumeration failed") })}
	if err := remotePrune(o); err == nil {
		t.Fatal("enumeration error did not abort prune")
	}
	pruneExists(t, filepath.Join(o.Root, ".ws-prune-last"), false)
	controllerPut(t, filepath.Join(o.Root, ".ws-prune-last"), "retained")
	controllerPut(t, filepath.Join(o.Root, ".ws-prune-notice"), "retained")
	o.Guard.Lister = fixedGuardLister("app")
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".ws-prune-last", ".ws-prune-notice"} {
		raw, _ := os.ReadFile(filepath.Join(o.Root, name))
		if string(raw) != "retained" {
			t.Fatal(name, string(raw))
		}
	}
}

func TestRemoteGuardT0OutcomeHistoryAndWake(t *testing.T) {
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "history.db")
	store, err := wslockhistory.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	for i, tc := range []struct {
		outcome, reason string
		code            int
	}{{wslock.OutcomeFail, wslock.GuardReasonBlocked, 75}, {wslock.OutcomeFenced, wslock.GuardReasonTerminated, 76}} {
		if !wslock.ValidOutcome(tc.outcome) {
			t.Fatal(tc.outcome)
		}
		id := uuid.NewString()
		outcome, _, ok := wslock.ParseResult([]byte(wslock.FormatResult(id, tc.outcome, tc.code, nil)), id, tc.code)
		if !ok || outcome != tc.outcome {
			t.Fatal(outcome, ok)
		}
		_, _, err := store.Record(wslockhistory.Entry{AttemptID: id, Lane: "lane", Outcome: tc.outcome, ExitCode: &tc.code, Reason: formatGuardNotice(tc.reason, "app"), FinishedAt: now + int64(i), StartedAt: now, HostID: "remote"})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = wslockhistory.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries := store.Snapshot().Entries
	if len(entries) != 2 {
		t.Fatalf("dropped rows: %+v", entries)
	}
	for _, e := range entries {
		if !strings.Contains(e.Reason, "guard_") {
			t.Fatal(e)
		}
	}
	w := &lockWakes{changed: make(chan struct{}, 1)}
	w.body.Profile = "remote"
	w.remote("fetching", wslockremote.Control{GuardReason: wslock.GuardReasonTerminated, GuardProcess: "app"})
	w.remote("released", wslockremote.Control{Type: wslockremote.ControlExit})
	var remote map[string]any
	if err := json.Unmarshal(w.body.Remote, &remote); err != nil {
		t.Fatal(err)
	}
	if w.body.GuardReason != wslock.GuardReasonTerminated || w.body.GuardProcess != "app" || remote["guard_reason"] != wslock.GuardReasonTerminated || remote["guard_process"] != "app" {
		t.Fatalf("wake=%+v remote=%v", w.body, remote)
	}
}
