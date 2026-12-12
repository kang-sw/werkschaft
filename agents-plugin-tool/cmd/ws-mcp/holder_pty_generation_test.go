package main

import (
	"context"
	"encoding/json"
	"fmt"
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

// Unlike synthetic hub identities, both generations execute separately linked
// production images. Ordinary Close must leave every child owned by its image.
func TestHolderPTYDistinctExecutableGenerations(t *testing.T) {
	identities := make([]core.ExecutableIdentity, 2)
	for i := range identities {
		var err error
		identities[i], err = core.HashExecutable(buildDashboardTestBin(t, fmt.Sprintf("0.54.1-pty-generation.%d", i)), nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	if identities[0].Hash == identities[1].Hash {
		t.Fatal("version-stamped executables have identical hashes")
	}
	dir := t.TempDir()
	events := &cutoverEvents{byID: map[string][]wsholder.Event{}}
	open := func(identity core.ExecutableIdentity) *holderhub.Hub {
		h := newDashboardHoldersWithCore(dir, io.Discard, &hostedExecLink{}, core.EnsureOptions{CacheDir: dir, Executable: identity})
		h.AddSink(events)
		t.Cleanup(h.Close)
		return h
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The child runs TestMain, which needs a writable Windows temp directory.
	// Raw holder launches use exactly this environment; no TEMP/TMP is inherited.
	spec := wsholder.SpawnSpec{Argv: []string{exe, "-test.run=^TestHolderPTYWiringChild$", "--", "--holder-pty-wiring-child"}, Env: map[string]string{"TEMP": os.TempDir(), "TMP": os.TempDir(), "SYSTEMROOT": os.Getenv("SYSTEMROOT"), "PATH": os.Getenv("PATH"), "HOME": os.Getenv("HOME"), "GOCACHE": os.Getenv("GOCACHE"), "GOMODCACHE": os.Getenv("GOMODCACHE")}, Mode: "pty", Rows: 31, Cols: 97}
	pids := map[string]int{}
	launch := func(h *holderhub.Hub, kind string) string {
		raw, _ := json.Marshal(map[string]string{"kind": kind})
		id, err := h.Launch(raw)
		if err != nil {
			t.Fatal(err)
		}
		child, err := h.Spawn(id, spec)
		if err != nil {
			t.Fatal(err)
		}
		pids[id] = child.PID
		return id
	}
	first := open(identities[0])
	oldID := launch(first, "terminal")

	oldCoreID, err := first.LaunchWith(wsholder.LaunchSpec{Session: []byte(`{"kind":"worker"}`)})
	if err != nil {
		t.Fatal(err)
	}
	oldPipe := spec
	oldPipe.Mode = "pipe"
	oldPipe.Rows = 0
	oldPipe.Cols = 0
	oldChild, err := first.Spawn(oldCoreID, oldPipe)
	if err != nil {
		t.Fatal(err)
	}
	pids[oldCoreID] = oldChild.PID
	first.Close()
	current := open(identities[1])
	current.Scan()
	newID := launch(current, "pi-login")
	coreID, err := current.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage(`{"kind":"worker"}`)})
	if err != nil {
		t.Fatal(err)
	}
	pipe := spec
	pipe.Mode = "pipe"
	pipe.Rows = 0
	pipe.Cols = 0
	child, err := current.Spawn(coreID, pipe)
	if err != nil {
		t.Fatal(err)
	}
	pids[coreID] = child.PID
	current.Close()
	reopened := open(identities[1])
	t.Cleanup(func() {
		result, release := reopened.StopAllFenced()
		release()
		if len(result.Remaining) > 0 {
			t.Errorf("cleanup survivors: %+v", result)
		}
	})
	reopened.Scan()
	if reopened.List().Incomplete {
		t.Fatalf("incomplete mixed census: %+v", reopened.List())
	}
	for id, pid := range pids {
		st, err := reopened.Status(id)
		if err != nil || st.Child.PID != pid || st.Child.State != "running" {
			t.Fatalf("reopen changed %s PID%d: %+v %v", id, pid, st, err)
		}
		line := "generation-reopen\n"
		if runtime.GOOS == "windows" && holderhub.IsPTYID(id) {
			line = "generation-reopen\r"
		}
		if err := reopened.Input(id, []byte(line), false); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "generation child responds", func() (bool, string) {
			var out strings.Builder
			for _, ev := range events.snapshot(id) {
				out.Write(ev.Data)
			}
			return strings.Contains(out.String(), "REPLY[generation-reopen]"), out.String()
		})
	}
	records, err := core.Discover(context.Background(), core.DiscoveryOptions{CacheDir: dir, Kind: "pty"})
	if err != nil || len(records) != 2 {
		t.Fatalf("PTY generations=%+v %v", records, err)
	}

	coreGenerations, err := core.Discover(context.Background(), core.DiscoveryOptions{CacheDir: dir})
	if err != nil || len(coreGenerations) != 2 {
		t.Fatalf("Core generations=%+v %v", coreGenerations, err)
	}
	// Raw IDs embed the authenticated generation ID; fresh work never targets old.
	for _, pair := range []struct{ id, kind string }{{newID, "pty"}, {coreID, "core"}} {
		rs := records
		if pair.kind == "core" {
			rs = coreGenerations
		}
		for _, r := range rs {
			if r.Record.BinaryHash == identities[1].Hash && !strings.Contains(pair.id, r.Record.ID) {
				t.Fatalf("new %s launch selected another hash", pair.kind)
			}
		}
	}
	servicePIDs := map[int]bool{}
	recordBytes := map[string][]byte{}
	for _, r := range records {
		label := "older-draining"
		if r.Record.BinaryHash == identities[1].Hash {
			label = "current"
		}
		if r.Record.BinaryHash != identities[0].Hash && r.Record.BinaryHash != identities[1].Hash {
			t.Fatal("unexpected executable generation")
		}
		servicePIDs[r.Record.PID] = true
		path := filepath.Join(dir, "holders-go", "pty", r.Record.Generation()+".json")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		recordBytes[path] = raw
		t.Logf("%s PTY service PID%d hash=%s", label, r.Record.PID, r.Record.BinaryHash)
	}
	if len(servicePIDs) != 2 {
		t.Fatal("generations share a service process")
	}
	// Core-only readers enumerate the parent directory, never PTY records.
	oldReader, err := core.NewManager(core.EnsureOptions{CacheDir: dir, Executable: identities[0]})
	if err != nil {
		t.Fatal(err)
	}
	defer oldReader.Close()
	if _, err = oldReader.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	legacy := wsholder.New(wsholder.Options{Dir: filepath.Join(dir, wsholder.DirName)})
	legacy.Scan()
	legacy.Close()
	future := filepath.Join(dir, "holders-go", "pty", "future.unsupported")
	if err = os.WriteFile(future, []byte("future-record-preserved"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened.Scan()
	for path, want := range recordBytes {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(want) {
			t.Fatalf("reader rewrote %s: %v", path, err)
		}
	}
	if err = reopened.Stop(oldID); err != nil {
		t.Fatal(err)
	}

	if err := reopened.Stop(oldCoreID); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"core", "pty"} {
		wstestutil.Wait(t, "old "+kind+" generation removed by holder cleanup", func() (bool, string) {
			rs, err := core.Discover(context.Background(), core.DiscoveryOptions{CacheDir: dir, Kind: kind})
			if err != nil {
				return false, err.Error()
			}
			for _, r := range rs {
				if r.Record.BinaryHash == identities[0].Hash {
					return false, "old record retained"
				}
			}
			return len(rs) == 1, fmt.Sprintf("records=%d", len(rs))
		})
	}
	for _, id := range []string{newID, coreID} {
		st, err := reopened.Status(id)
		if err != nil || st.Child.PID != pids[id] || st.Child.State != "running" {
			t.Fatalf("targeted stop touched sibling: %+v %v", st, err)
		}
	}
	result, release := reopened.StopAllFenced()
	release()
	if len(result.Remaining) != 0 {
		t.Fatalf("full quit survivors: %+v", result)
	}
	if len(result.Stopped) != 2 {
		t.Fatalf("full quit inventory: %+v", result)
	}
	if got, err := os.ReadFile(future); err != nil || string(got) != "future-record-preserved" {
		t.Fatalf("unknown record lost: %q %v", got, err)
	}
	// A future JSON record is unsupported, never erased or treated as stopped.
	// This fixture file is removed only by its owner after both readers verify it.
	futureJSON := filepath.Join(dir, "holders-go", "pty", "future.json")
	futureBytes := []byte(`{"schema":999,"kind":"pty","protocol_version":999,"future":"preserve"}`)
	if err := os.WriteFile(futureJSON, futureBytes, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(futureJSON); err != nil && !os.IsNotExist(err) {
			t.Error(err)
		}
	})
	if _, err := oldReader.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	reopened.Scan()
	if !reopened.List().Incomplete {
		t.Fatal("future record hidden from conservative new census")
	}
	partial, release := reopened.StopAllFenced()
	release()
	if len(partial.Remaining) == 0 {
		t.Fatal("unknown future generation reported stopped")
	}
	if got, err := os.ReadFile(futureJSON); err != nil || string(got) != string(futureBytes) {
		t.Fatalf("future JSON changed: %q %v", got, err)
	}

}
