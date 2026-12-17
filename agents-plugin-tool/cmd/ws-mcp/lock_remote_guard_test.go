package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	staleAt := o.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(o.Root, ".ws-prune-last"), staleAt, staleAt); err != nil {
		t.Fatal(err)
	}
	listed := 0
	o.Guard.Lister = guardListerFunc(func() ([]string, error) { listed++; return []string{"app"}, nil })
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	if listed == 0 {
		t.Fatal("guard lister did not run")
	}
	pruneExists(t, stale, true)
	pruneExists(t, cache, true)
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

func waitGuardTimerRearmed(t *testing.T, timer *controllerTimer) {
	t.Helper()
	wstestutil.Wait(t, "guard timer rearmed", func() (bool, string) {
		timer.mu.Lock()
		defer timer.mu.Unlock()
		return !timer.fired, "waiting for watcher Reset after poll"
	})
}

func TestRemoteGuardGlobMatching(t *testing.T) {
	for _, tc := range []struct {
		name            string
		literals, globs []string
		running         []string
		want            string
	}{
		{"legacy literal metachar no match", []string{"*", "[", "inspect*"}, nil, []string{"inspect"}, ""},
		{"legacy literal metachar exact", []string{"inspect*"}, nil, []string{"INSPECT*.EXE"}, "inspect*"},
		{"legacy literal star is not wildcard", []string{"inspect*"}, nil, []string{"inspect-worker"}, ""},
		{"opt-in case exe", nil, []string{"INSPECT*"}, []string{"inspect-worker"}, "INSPECT*"},
		{"opt-in tgv exe", nil, []string{"tgv-*.EXE"}, []string{"TGV-BUILD.EXE"}, "tgv-*.EXE"},
		{"opt-in question", nil, []string{"app-?"}, []string{"APP-1.exe"}, "app-?"},
		{"opt-in question bounded", nil, []string{"app-?"}, []string{"app-12"}, ""},
		{"opt-in class", nil, []string{"app-[0-9]"}, []string{"APP-5"}, "app-[0-9]"},
		{"literal first display", []string{"app-7.exe"}, []string{"app*"}, []string{"APP-7.EXE"}, "app-7.exe"},
		{"glob order first", nil, []string{"first*", "f*"}, []string{"first.exe"}, "first*"},
		{"glob order reversed", nil, []string{"f*", "first*"}, []string{"first.exe"}, "f*"},
		{"coexist literal misses glob matches", []string{"inspect*"}, []string{"inspect-*"}, []string{"inspect-worker"}, "inspect-*"},
		{"coexist literal exact beats glob", []string{"inspect*"}, []string{"inspect-*"}, []string{"inspect*"}, "inspect*"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := matchGuardProcess(tc.literals, tc.globs, tc.running)
			if err != nil || got != tc.want {
				t.Fatalf("matched=%q want=%q err=%v", got, tc.want, err)
			}
		})
	}
}

func TestRemoteGuardGlobInvalidPreflightBeforeOverrideAndEnumeration(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	controllerPut(t, filepath.Join(root, "allow"), "enabled")
	for _, globs := range [][]string{{"["}, {"*"}, {"?*"}, {"inspect*", "*?"}} {
		for _, override := range []string{"", "allow"} {
			label := override
			if label == "" {
				label = "none"
			}
			t.Run(strings.Join(globs, ",")+"/"+label, func(t *testing.T) {
				called := false
				matched, notice, err := checkRemoteGuard(root, nil, globs, override, remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) {
					called = true
					t.Error("enumerated processes before glob validation")
					return nil, nil
				})})
				if matched != "" || notice != "" || err == nil || !strings.Contains(err.Error(), "guard_process_globs") || called {
					t.Fatalf("matched=%q notice=%q err=%v called=%v", matched, notice, err, called)
				}
			})
		}
	}
	called := false
	matched, notice, err := checkRemoteGuard(root, nil, []string{"app-*"}, "allow", remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) {
		called = true
		t.Error("override enumerated processes")
		return nil, nil
	})})
	if matched != "" || notice != "" || err != nil || called {
		t.Fatalf("override bypass matched=%q notice=%q err=%v called=%v", matched, notice, err, called)
	}
}

func TestRemoteGuardGlobDirectMatchErrors(t *testing.T) {
	t.Run("lister error", func(t *testing.T) {
		sentinel := errors.New("injected lister failure")
		_, _, err := checkRemoteGuard("", nil, []string{"app-*"}, "", remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) {
			return nil, sentinel
		})})
		if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "list guard processes") {
			t.Fatal(err)
		}
	})
	t.Run("matcher error after lister", func(t *testing.T) {
		globs := []string{"app-*"}
		_, _, err := checkRemoteGuard("", nil, globs, "", remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) {
			globs[0] = "["
			return []string{"APP-7.EXE"}, nil
		})})
		globs[0] = "app-*"
		if err == nil || !strings.Contains(err.Error(), "guard process glob") {
			t.Fatal(err)
		}
	})
	t.Run("direct matcher error", func(t *testing.T) {
		if _, err := matchGuardProcess(nil, []string{"["}, []string{"app"}); err == nil || !strings.Contains(err.Error(), "guard process glob") {
			t.Fatal(err)
		}
	})
}

func TestRemoteGuardGlobWatcherErrorsThenMatch(t *testing.T) {
	clock := newControllerTimerClock(time.Unix(1000, 0))
	globs := []string{"app-*"}
	var mode atomic.Int32
	notices := make(chan string, 8)
	triggered, stop := startRemoteGuardWatcher(context.Background(), "", nil, globs, "", remoteGuardDeps{
		Clock: clock,
		Lister: guardListerFunc(func() ([]string, error) {
			switch mode.Load() {
			case 1:
				return nil, errors.New("injected watcher lister failure")
			case 2:
				globs[0] = "["
				return []string{"APP-7.EXE"}, nil
			case 3:
				return []string{"APP-7.EXE"}, nil
			default:
				return nil, nil
			}
		}),
	}, func(text string) { notices <- text })
	defer stop()
	timer := clock.waitTimer(t, remoteGuardPollInterval)
	mode.Store(1)
	clock.advanceTimers(t, make(chan struct{}), remoteGuardPollInterval)
	if notice := spikeResult(t, "watcher lister notice", notices); !strings.Contains(notice, "list guard processes") || !strings.Contains(notice, "injected watcher lister failure") {
		t.Fatal(notice)
	}
	waitGuardTimerRearmed(t, timer)
	mode.Store(2)
	clock.advanceTimers(t, make(chan struct{}), remoteGuardPollInterval)
	if notice := spikeResult(t, "watcher glob notice", notices); !strings.Contains(notice, "guard process glob") || !strings.Contains(notice, "syntax error") {
		t.Fatal(notice)
	}
	waitGuardTimerRearmed(t, timer)
	globs[0] = "app-*"
	mode.Store(3)
	clock.advanceTimers(t, make(chan struct{}), remoteGuardPollInterval)
	if got := spikeResult(t, "guard trigger", triggered); got != "app-*" {
		t.Fatal(got)
	}
	stop()
	if globs[0] != "app-*" {
		t.Fatalf("globs not restored: %v", globs)
	}
}

func TestRemoteGuardGlobPrunePayloadAndSkip(t *testing.T) {
	t.Run("glob-only payload roundtrip and skip without mutation", func(t *testing.T) {
		o := pruneFixture(t)
		stale := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 4)
		cache := goCacheFile(t, o, "00/old", 20*time.Hour, 16)
		workspaceFile := filepath.Join(stale, "data")
		workspaceData, err := os.ReadFile(workspaceFile)
		if err != nil {
			t.Fatal(err)
		}
		lastMarker := filepath.Join(o.Root, ".ws-prune-last")
		controllerPut(t, lastMarker, "retained")
		controllerPut(t, filepath.Join(o.Root, ".ws-prune-notice"), "retained")
		staleAt := o.Now().Add(-2 * time.Hour)
		if err := os.Chtimes(lastMarker, staleAt, staleAt); err != nil {
			t.Fatal(err)
		}
		lastBefore, err := os.Stat(lastMarker)
		if err != nil {
			t.Fatal(err)
		}
		globs := []string{"TOOL-*.EXE", "APP-?"}
		start := wslockremote.Control{RemoteRoot: o.Root, PruneTTLHours: 24, PruneGocacheMaxBytes: 1, PruneGocacheProtectHours: 12, GuardProcessGlobs: globs}
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		var diagnostic bytes.Buffer
		invoked, pruned, listed := false, false, 0
		startRemotePruneWith(start, o.LockRoot, &diagnostic, func(cmd *exec.Cmd) error {
			invoked = true
			if len(cmd.Args) != 3 || cmd.Args[1] != "lock-remote-prune" || cmd.Args[0] != self || cmd.Dir != o.Root {
				t.Fatalf("argv=%v dir=%q self=%q", cmd.Args, cmd.Dir, self)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(cmd.Args[2]), &fields); err != nil {
				t.Fatal(err)
			}
			if _, exists := fields["GuardProcesses"]; exists {
				t.Fatal("literal guard key present in glob-only payload")
			}
			raw, exists := fields["GuardProcessGlobs"]
			if !exists {
				t.Fatal("missing GuardProcessGlobs in payload")
			}
			var decoded []string
			if err := json.Unmarshal(raw, &decoded); err != nil || len(decoded) != len(globs) || !reflect.DeepEqual(decoded, globs) {
				t.Fatalf("payload globs=%v len=%d err=%v", decoded, len(decoded), err)
			}
			code := lockRemotePruneWith(cmd.Args[2:], func(got remotePruneOptions) error {
				pruned = true
				if len(got.GuardProcesses) != 0 || len(got.GuardProcessGlobs) != len(globs) || !reflect.DeepEqual(got.GuardProcessGlobs, globs) || got.GuardOverrideFile != "" {
					t.Fatalf("round trip: %+v", got)
				}
				got.Guard = remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) {
					listed++
					return []string{"TOOL-7.EXE"}, nil
				})}
				return remotePrune(got)
			})
			if code != 0 {
				t.Fatal(code)
			}
			return nil
		})
		if !invoked || !pruned || listed == 0 || diagnostic.Len() != 0 {
			t.Fatalf("launch=%v prune=%v listed=%d notice=%s", invoked, pruned, listed, &diagnostic)
		}
		pruneExists(t, stale, true)
		pruneExists(t, cache, true)
		if raw, err := os.ReadFile(workspaceFile); err != nil || !bytes.Equal(raw, workspaceData) {
			t.Fatalf("workspace changed: %q err=%v", raw, err)
		}
		for _, name := range []string{".ws-prune-last", ".ws-prune-notice"} {
			raw, err := os.ReadFile(filepath.Join(o.Root, name))
			if err != nil || string(raw) != "retained" {
				t.Fatalf("%s=%q err=%v", name, raw, err)
			}
		}
		lastAfter, err := os.Stat(lastMarker)
		if err != nil || !lastAfter.ModTime().Equal(lastBefore.ModTime()) {
			t.Fatalf("prune marker changed: before=%v after=%v err=%v", lastBefore.ModTime(), lastAfter, err)
		}
		for _, name := range []string{".ws-prune.lock", ".ws-prune-admission.lock"} {
			pruneExists(t, filepath.Join(o.Root, name), false)
		}
	})

	t.Run("matcher error aborts without mutation", func(t *testing.T) {
		o := pruneFixture(t)
		stale := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 4)
		globs := []string{"app-*"}
		o.GuardProcessGlobs = globs
		o.Guard = remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) {
			globs[0] = "["
			return []string{"APP-7.EXE"}, nil
		})}
		err := remotePrune(o)
		globs[0] = "app-*"
		if err == nil || !strings.Contains(err.Error(), "guard process glob") {
			t.Fatal(err)
		}
		pruneExists(t, stale, true)
		pruneExists(t, filepath.Join(o.Root, ".ws-prune-last"), false)
	})

	t.Run("invalid payload rejects before prune", func(t *testing.T) {
		root := wstestutil.CanonicalTempDir(t)
		lockRoot := wstestutil.CanonicalTempDir(t)
		build := func(raw string) string {
			body, err := json.Marshal(map[string]any{"Root": root, "LockRoot": lockRoot, "GuardProcessGlobs": json.RawMessage(raw)})
			if err != nil {
				t.Fatal(err)
			}
			return string(body)
		}
		for _, raw := range []string{"null", "123", `"glob"`, "{}", "true", `["ok",null]`, `["ok",7]`, `["ok",{}]`} {
			payload := build(raw)
			var decoded remotePrunePayload
			if err := json.Unmarshal([]byte(payload), &decoded); err == nil {
				t.Fatalf("accepted invalid GuardProcessGlobs %s", raw)
			}
			called := false
			code := lockRemotePruneWith([]string{payload}, func(remotePruneOptions) error {
				called = true
				return nil
			})
			if code != 0 || called {
				t.Fatalf("raw=%s code=%d called=%v", raw, code, called)
			}
		}
		caseFoldNull, err := json.Marshal(map[string]any{"Root": root, "LockRoot": lockRoot, "guardprocessglobs": nil})
		if err != nil {
			t.Fatal(err)
		}
		invalidUTF8, err := json.Marshal(map[string]any{"Root": root, "LockRoot": lockRoot, "GuardProcessGlobs": []string{"app-X"}})
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name, payload string
		}{
			{"case-folded null", string(caseFoldNull)},
			{"invalid raw UTF-8", strings.Replace(string(invalidUTF8), "app-X", "app-\xff", 1)},
		} {
			var decoded remotePrunePayload
			if err := json.Unmarshal([]byte(tc.payload), &decoded); err == nil {
				t.Fatalf("accepted %s GuardProcessGlobs", tc.name)
			}
			called := false
			code := lockRemotePruneWith([]string{tc.payload}, func(remotePruneOptions) error {
				called = true
				return nil
			})
			if code != 0 || called {
				t.Fatalf("%s: code=%d called=%v", tc.name, code, called)
			}
		}
		emptyPayload := build("[]")
		var empty remotePrunePayload
		if err := json.Unmarshal([]byte(emptyPayload), &empty); err != nil || len(empty.GuardProcessGlobs) != 0 {
			t.Fatalf("empty globs err=%v globs=%v", err, empty.GuardProcessGlobs)
		}
		absentBody, err := json.Marshal(map[string]any{"Root": root, "LockRoot": lockRoot})
		if err != nil {
			t.Fatal(err)
		}
		var absent remotePrunePayload
		if err := json.Unmarshal(absentBody, &absent); err != nil || absent.GuardProcessGlobs != nil {
			t.Fatalf("absent globs err=%v globs=%v", err, absent.GuardProcessGlobs)
		}
	})
}
