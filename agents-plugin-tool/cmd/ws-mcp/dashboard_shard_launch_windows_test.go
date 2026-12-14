//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDashboardShardLaunchWindowsPin(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	exePath := filepath.Join(dir, "ws-mcp.exe")
	mustShardTest(t, os.WriteFile(exePath, []byte("windows-pin-v1"), 0o600))
	if f, err := pinShardExecutable(dir); err == nil {
		_ = f.Close()
		t.Fatal("expected pinShardExecutable on directory to fail")
	}

	want := wsholdergo.ExecutableIdentity{Path: exePath, Hash: "win-h1"}
	var prepareCalls atomic.Int32
	var pubReleased atomic.Bool
	launch := dashboardShardLaunch(func(context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
		prepareCalls.Add(1)
		pubReleased.Store(false)
		return want, func() { pubReleased.Store(true) }, nil
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	id1, rel1, err := launch(ctx)
	mustShardTest(t, err)
	var rel1Once sync.Once
	releasePrimary := func() { rel1Once.Do(rel1) }
	wstestutil.CloseBeforeTempDir(t, func() error { releasePrimary(); return nil })
	if id1 != want || !pubReleased.Load() || prepareCalls.Load() != 1 {
		t.Fatalf("cold windows launch: id=%+v released=%v prepares=%d", id1, pubReleased.Load(), prepareCalls.Load())
	}

	runConcurrentShardPins(t, ctx, launch, want, 4, func() {
		if prepareCalls.Load() != 1 {
			t.Fatalf("concurrent windows reuse prepareCalls=%d, want 1", prepareCalls.Load())
		}
		if err := os.Rename(exePath, exePath+".moved"); err == nil {
			t.Fatal("expected rename to fail while concurrent reader pins are held")
		}
		if err := os.Remove(exePath); err == nil {
			t.Fatal("expected remove to fail while concurrent reader pins are held")
		}
	})

	if err := os.Rename(exePath, exePath+".moved"); err == nil {
		t.Fatal("expected rename to fail while initial pin remains held")
	}
	releasePrimary()
	mustShardTest(t, os.Rename(exePath, exePath+".moved"))
}
