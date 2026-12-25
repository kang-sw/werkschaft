package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDarwinDashboardHolderLaunchWiring(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	dir, src := t.TempDir(), t.TempDir()
	own := filepath.Join(src, "ws-mcp")
	foreign := filepath.Join(src, "foreign")
	for path, body := range map[string]string{own: "own daemon bytes", foreign: "foreign daemon bytes"} {
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	hash := wsdashboard.ExecutableContentHash(own)
	canonical, err := wsdashboard.LaunchExecutable(foreign, dir)
	if err != nil {
		t.Fatal(err)
	}
	executable := wsholdergo.ExecutableIdentity{Path: own, Hash: hash}

	injected := false
	launch := dashboardHolderLaunch(dir, io.Discard, wsholdergo.EnsureOptions{Executable: executable, PrepareLaunch: func(context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
		injected = true
		return wsholdergo.ExecutableIdentity{Path: "injected"}, func() {}, nil
	}})
	if id, _, err := launch(ctx); err != nil || !injected || id.Path != "injected" {
		t.Fatalf("injected PrepareLaunch bypassed: %+v %v", id, err)
	}
	if wsdashboard.ExecutableContentHash(canonical) == hash {
		t.Fatal("injected PrepareLaunch reached the canonical restore")
	}

	// Production wiring restores this daemon's bytes at canonical and keeps the
	// captured hash as the launched identity.
	launch = dashboardHolderLaunch(dir, io.Discard, wsholdergo.EnsureOptions{Executable: executable})
	id, release, err := launch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if id.Path != canonical || id.Hash != hash || wsdashboard.ExecutableContentHash(canonical) != hash {
		t.Fatalf("holder identity=%+v canonical hash=%s", id, wsdashboard.ExecutableContentHash(canonical))
	}
	// Shard launches share PrepareLaunch on darwin.
	if dashboardShardLaunch(launch) != nil {
		t.Fatal("darwin shard launch must fall back to PrepareLaunch")
	}
}
