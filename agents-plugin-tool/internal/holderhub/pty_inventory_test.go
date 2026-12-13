package holderhub

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPTYReconnectRecoversExitWhileDisconnected(t *testing.T) {
	h, g, processes, _, exits := ptyHub(t)
	id := launchPTY(t, h, "terminal")
	spawnPTY(t, h, id)
	p := <-processes
	s := newGatedSink(id)
	h.AddSink(s)
	writeRecord(t, h, id, p, "before")
	s.waitOutput(t, "output before disconnect", id, "before")
	e := entryOf(h, id)
	h.mu.Lock()
	client := g.clients[harnessRole]
	h.mu.Unlock()
	// Block the event-driven reconnect census while the remote child exits.
	h.scanMu.Lock()
	locked := true
	t.Cleanup(func() {
		if locked {
			h.scanMu.Unlock()
		}
	})
	client.Close()
	if err := h.Input(id, nil, false); !errors.Is(err, wsholder.ErrDetached) {
		t.Fatalf("lost input: %v", err)
	}
	if err := h.Resize(id, 30, 90); !errors.Is(err, wsholder.ErrDetached) {
		t.Fatalf("lost resize: %v", err)
	}
	writeRecordRemote(t, p, "after")
	p.finish()
	probe, err := core.Dial(context.Background(), client.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	wstestutil.Wait(t, "child exited while detached", func() (bool, string) {
		st, err := probe.Status(context.Background(), e.raw)
		return err == nil && st.State == "exited", fmt.Sprintf("%+v %v", st, err)
	})
	h.scanMu.Unlock()
	locked = false
	h.Scan()
	wstestutil.WaitSignal(t, "reconnected final exit", e.exitDelivered)
	s.waitOutput(t, "reconnected output exactly once", id, "beforeafter")
	h.Scan()
	if entryOf(h, id) == nil || exits.Load() != 0 {
		t.Fatal("reconnect autoacked PTY exit")
	}
	if err := h.Stop(id); err != nil {
		t.Fatal(err)
	}
}

func writeRecordRemote(t *testing.T, p *ptyProcess, data string) {
	t.Helper()
	if _, err := p.write.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
}

func TestPTYSeparateGenerationDiscoveryAndMixedFullQuit(t *testing.T) {
	h, _, _, cg, coreProcesses, _ := fixture(t, nil)
	cid := reserve(t, h, cg, "exec")
	spawn(t, h, cid)
	<-coreProcesses
	cache := t.TempDir()
	processes := make(chan *ptyProcess, 8)
	var all []*ptyProcess // synchronous Spawn returns only after Starter appended.
	starter := core.StartFunc(func(_ context.Context, _ core.SpawnSpec) (core.Process, error) {
		p := &ptyProcess{process: newProcess()}
		all = append(all, p)
		processes <- p
		return p, nil
	})
	oldService, old, _ := installPTY(t, h, cache, "6", starter)
	oldID := launchPTY(t, h, "terminal")
	spawnPTY(t, h, oldID)
	<-processes
	newService, current, manager := installPTY(t, h, cache, "7", starter)
	t.Cleanup(func() {
		for _, p := range all {
			p.finish()
		}
	})
	newID := launchPTY(t, h, "pi-login")
	spawnPTY(t, h, newID)
	<-processes
	if old.record.Kind != "pty" || current.record.Kind != "pty" || cg.record.Kind != "core" {
		t.Fatal("generation kinds mixed")
	}
	h.Scan()
	index := manager.Index()
	if len(index) != 2 || len(h.List().Holders) != 3 || h.List().Incomplete {
		t.Fatalf("mixed discovery: index=%d listing=%+v", len(index), h.List())
	}
	if entryOf(h, oldID).generation != old || entryOf(h, newID).generation != current {
		t.Fatal("generation ownership changed")
	}
	for _, id := range []string{oldID, newID} {
		if err := h.Input(id, []byte("owned"), false); err != nil {
			t.Fatal(err)
		}
		if err := h.Resize(id, 32, 98); err != nil {
			t.Fatal(err)
		}
	}
	// PTY namespaces are ignored by a Core-only manager, and a Core census must
	// not prune either authenticated PTY generation.
	coreOnly, err := core.NewManager(core.EnsureOptions{CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	defer coreOnly.Close()
	records, err := coreOnly.Discover(context.Background())
	if err != nil || len(records) != 0 {
		t.Fatalf("Core enumerated PTY records: %+v %v", records, err)
	}
	future := filepath.Join(cache, "holders-go", "pty", "future.unsupported")
	if err := os.WriteFile(future, []byte("preserved"), 0600); err != nil {
		t.Fatal(err)
	}
	result, release := h.StopAllFenced()
	if len(result.Remaining) != 0 {
		release()
		t.Fatalf("mixed full quit: %+v", result)
	}
	if len(result.Stopped) != 3 {
		release()
		t.Fatalf("mixed stop inventory: %+v", result)
	}
	release()
	for _, svc := range []*core.Service{oldService, newService} {
		wstestutil.Wait(t, "PTY generation closed", func() (bool, string) { return svc.State() == "closed", svc.State() })
	}
	if raw, err := os.ReadFile(future); err != nil || string(raw) != "preserved" {
		t.Fatalf("unknown record changed: %q %v", raw, err)
	}
}

func TestPTYMixedFullQuitFailureReleasesBothFences(t *testing.T) {
	h, g, processes, _, _ := ptyHub(t)
	var cg *generation
	h.mu.Lock()
	for _, candidate := range h.generations {
		if candidate.record.Kind == "core" {
			cg = candidate
		}
	}
	h.mu.Unlock()
	// PTY failure is authoritative before lifecycle acceptance; healthy Core
	// children still stop and neither service is irreversibly drained.
	badID := launchPTY(t, h, "terminal")
	spawnPTY(t, h, badID)
	bad := <-processes
	bad.unstoppable.Store(true)
	cid := reserve(t, h, cg, "exec")
	spawn(t, h, cid)
	result, release := h.StopAllFenced()
	if len(result.Remaining) != 1 || result.Remaining[0].Info.ID != badID {
		release()
		t.Fatalf("actual remaining: %+v", result)
	}
	for _, op := range []func() error{
		func() error { _, err := h.LaunchWith(wsholder.LaunchSpec{}); return err },
		func() error { _, err := h.Launch([]byte("{\"kind\":\"terminal\"}")); return err },
	} {
		if err := op(); !errors.Is(err, wsholder.ErrStopping) {
			release()
			t.Fatalf("launch fence: %v", err)
		}
	}
	for _, generation := range []*generation{g, cg} {
		inv, err := generation.clients[harnessRole].List(context.Background(), core.ListOptions{})
		if err != nil || inv.State != "accepting" {
			release()
			t.Fatalf("failure drained generation: %+v %v", inv, err)
		}
	}
	release()
	next := launchPTY(t, h, "pi-login")
	spawnPTY(t, h, next)
	<-processes
	coreNext := reserve(t, h, cg, "lead")
	spawn(t, h, coreNext)
	bad.unstoppable.Store(false)
	result, release = h.StopAllFenced()
	defer release()
	if len(result.Remaining) != 0 {
		t.Fatalf("retry full quit: %+v", result)
	}
}
