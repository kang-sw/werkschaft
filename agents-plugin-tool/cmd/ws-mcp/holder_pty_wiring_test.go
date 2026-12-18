package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHolderPTYWiringChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "--holder-pty-wiring-child" {
		return
	}
	printlnText := func(s string) { _, _ = io.WriteString(os.Stdout, s+"\n") }
	printlnText("READY")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		printlnText("REPLY[" + scanner.Text() + "]")
	}
	os.Exit(0)
}

func TestHolderPTYDashboardProductionWiring(t *testing.T) {
	identity, err := core.HashExecutable(buildDashboardTestBin(t, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	liveDir := filepath.Join(dir, "live")
	opts := core.EnsureOptions{CacheDir: liveDir, Executable: identity}
	first := newDashboardHolders(dir, io.Discard, &hostedExecLink{}, identity)
	events := &cutoverEvents{byID: map[string][]wsholder.Event{}}
	first.AddSink(events)
	t.Cleanup(first.Close)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The child runs TestMain, which needs a writable Windows temp directory.
	// Raw holder launches use exactly this environment; no TEMP/TMP is inherited.
	spawn := wsholder.SpawnSpec{Argv: []string{exe, "-test.run=^TestHolderPTYWiringChild$", "--", "--holder-pty-wiring-child"}, Env: map[string]string{"TEMP": os.TempDir(), "TMP": os.TempDir(), "SYSTEMROOT": os.Getenv("SYSTEMROOT"), "PATH": os.Getenv("PATH"), "HOME": os.Getenv("HOME"), "GOCACHE": os.Getenv("GOCACHE"), "GOMODCACHE": os.Getenv("GOMODCACHE")}, Mode: "pty", Rows: 31, Cols: 97}
	ids := []string{}
	pids := map[string]int{}
	for _, kind := range []string{"terminal", "pi-login"} {
		session, _ := json.Marshal(map[string]string{"kind": kind})
		id, err := first.Launch(session)
		if err != nil {
			t.Fatal(err)
		}
		if !holderhub.IsPTYID(id) || holderhub.IsCoreID(id) {
			t.Fatalf("PTY namespace %s", id)
		}
		child, err := first.Spawn(id, spawn)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		pids[id] = child.PID
	}
	coreID, err := first.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage(`{"kind":"worker"}`)})
	if err != nil {
		t.Fatal(err)
	}
	pipe := spawn
	pipe.Mode = "pipe"
	pipe.Rows, pipe.Cols = 0, 0
	if _, err = first.Spawn(coreID, pipe); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "core child reaches TestHolderPTYWiringChild", func() (bool, string) {
		var out strings.Builder
		for _, ev := range events.snapshot(coreID) {
			out.Write(ev.Data)
		}
		return strings.Contains(out.String(), "READY"), out.String()
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	coreRecords, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: liveDir})
	if err != nil {
		t.Fatal(err)
	}
	ptyRecords, err := core.Discover(ctx, core.DiscoveryOptions{Kind: "pty", CacheDir: liveDir})
	if err != nil {
		t.Fatal(err)
	}
	if len(coreRecords) != 1 || len(ptyRecords) != 1 || coreRecords[0].Record.PID == ptyRecords[0].Record.PID || coreRecords[0].Record.BinaryHash != identity.Hash || ptyRecords[0].Record.BinaryHash != identity.Hash {
		t.Fatalf("independent services Core=%+v PTY=%+v", coreRecords, ptyRecords)
	}
	bareCore, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	barePTY, err := core.Discover(ctx, core.DiscoveryOptions{Kind: "pty", CacheDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(bareCore) != 0 || len(barePTY) != 0 {
		t.Fatalf("production holders leaked into bare default path: Core=%+v PTY=%+v", bareCore, barePTY)
	}
	// The drain-only pre-cutover managers read <dir>/holders-go but never create it.
	if _, err := os.Stat(filepath.Join(dir, "holders-go")); !os.IsNotExist(err) {
		t.Fatalf("production wiring created the pre-cutover namespace: %v", err)
	}
	first.Close()
	second := newDashboardHoldersWithCore(dir, io.Discard, &hostedExecLink{}, opts)
	second.AddSink(events)
	t.Cleanup(func() {
		defer second.Close()
		result, release := second.StopAllFenced()
		release()
		pending := []string{}
		for _, survivor := range result.Remaining {
			if strings.HasPrefix(survivor.Error, "cleanup_pending:") {
				pending = append(pending, survivor.ID)
			}
		}
		if len(pending) > 0 {
			// Stop may return while Core is still draining the child. Observe
			// its exit without issuing another blocking stop inside the predicate.
			wstestutil.Wait(t, "cleanup_pending holders exit", func() (bool, string) {
				for _, id := range pending {
					exited := false
					for _, event := range events.snapshot(id) {
						if event.Event == "exit" {
							exited = true
							break
						}
					}
					if !exited {
						return false, "waiting for exit: " + id
					}
				}
				return true, "all pending holders exited"
			})
			result, release = second.StopAllFenced()
			release()
		}
		if len(result.Remaining) > 0 {
			t.Errorf("remaining children: %+v", result.Remaining)
		}
	})
	second.Scan()
	// Reopen/new launches must reuse both explicitly supplied image generations.
	for _, kind := range []string{"core", "pty"} {
		var id string
		var err error
		if kind == "core" {
			id, err = second.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
		} else {
			id, err = second.Launch([]byte(`{"kind":"terminal"}`))
		}
		if err != nil {
			t.Fatal(err)
		}
		launch := spawn
		if kind == "core" {
			launch = pipe
		}
		if _, err = second.Spawn(id, launch); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, kind+" generation child reaches TestHolderPTYWiringChild", func() (bool, string) {
			var out strings.Builder
			for _, ev := range events.snapshot(id) {
				out.Write(ev.Data)
			}
			return strings.Contains(out.String(), "READY"), out.String()
		})
		records, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: liveDir, Kind: kind})
		want := coreRecords[0].Record
		if kind == "pty" {
			want = ptyRecords[0].Record
		}
		if err != nil || len(records) != 1 || records[0].Record.ID != want.ID || records[0].Record.BinaryHash != identity.Hash {
			t.Fatalf("reopen %s generation: %+v %v", kind, records, err)
		}
		if err := second.Stop(id); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, kind+" generation child exits after Stop", func() (bool, string) {
			for _, ev := range events.snapshot(id) {
				if ev.Event == "exit" {
					return true, "child exited"
				}
			}
			return false, "waiting for child exit"
		})
	}

	for _, id := range ids {
		found := false
		for _, info := range second.List().Holders {
			if info.ID == id && info.Child != nil && info.Child.PID == pids[id] && info.Child.State == "running" {
				found = true
			}
		}
		if !found {
			t.Fatalf("replacement lost %s", id)
		}
		line := []byte("resumed\n")
		if runtime.GOOS == "windows" {
			line = []byte("resumed\r")
		}
		if err = second.Input(id, line, false); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "production PTY resumed input", func() (bool, string) {
			var out strings.Builder
			for _, ev := range events.snapshot(id) {
				out.Write(ev.Data)
			}
			return strings.Contains(out.String(), "REPLY[resumed]"), out.String()
		})
	}
	if err = second.Stop(ids[0]); err != nil {
		t.Fatal(err)
	}
	if got := second.List(); len(got.Holders) != 2 {
		t.Fatalf("target stop removed sibling: %+v", got)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, wsholder.DirName)); err == nil && len(entries) != 0 {
		t.Fatalf("new Python holders: %v", entries)
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestHolderPTYDashboardEnsureFailureDoesNotLaunchLegacy(t *testing.T) {
	dir := t.TempDir()
	// Missing Go executable fails before reserve/admission. A healthy Python on
	// PATH must never turn that error into a different child launch.
	opts := core.EnsureOptions{CacheDir: dir, Executable: core.ExecutableIdentity{Path: filepath.Join(dir, "missing-ws-mcp"), Hash: strings.Repeat("a", 64)}}
	hub := newDashboardHoldersWithCore(dir, io.Discard, &hostedExecLink{}, opts)
	defer hub.Close()
	for _, kind := range []string{"terminal", "pi-login"} {
		session, _ := json.Marshal(map[string]string{"kind": kind})
		if id, err := hub.Launch(session); err == nil || id != "" {
			t.Fatalf("failed Go ensure launched %q: %v", id, err)
		}
	}
	if got := hub.List(); len(got.Holders) != 0 {
		t.Fatalf("fallback children: %+v", got)
	}
	entries, err := os.ReadDir(filepath.Join(dir, wsholder.DirName))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("legacy launch touched holder namespace: %v", entries)
	}
}
