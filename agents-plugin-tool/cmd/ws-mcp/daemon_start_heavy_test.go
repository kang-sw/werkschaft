//go:build heavy

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDaemonStartStartsUnderLegacyLauncherLock(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildDashboardTestBin(t, "")
	env, dir := dashboardTestEnv(t)
	env = append(env, "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	lock := flock.New(filepath.Join(dir, "launcher-start.lock"))
	if ok, err := lock.TryLock(); err != nil || !ok {
		t.Fatalf("fixture launcher lock: %v, %v", ok, err)
	}
	defer lock.Close()

	// The v0.51.1 launcher waits for daemon-start with the lock still held
	// and passes no ownership marker.
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, wsdashboard.DefaultStartWait))
	defer cancel()
	start := exec.CommandContext(ctx, bin, "daemon-start", "--build-time", "123")
	start.Env = env
	out, err := start.CombinedOutput()
	if err != nil || !strings.Contains(string(out), `"outcome":"started"`) {
		t.Fatalf("daemon-start with legacy launcher lock: %v\n%s", err, out)
	}
	if ep, err := wsdashboard.ReadEndpoint(dir); err != nil {
		t.Fatalf("read daemon endpoint: %v", err)
	} else if _, err := wsdashboard.Health(ctx, dashboardTestClient, ep); err != nil {
		t.Fatalf("started daemon is unhealthy: %v", err)
	}
}

func TestDaemonStartBinaryMinorFloorRefusalAndRollback(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildDashboardTestBin(t, "")
	env, dir := dashboardTestEnv(t)
	env = append(env, "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	floorPath := filepath.Join(dir, wsdashboard.MinorFloorFile)
	if err := os.WriteFile(floorPath, []byte("99.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, wsdashboard.DefaultStartWait))
	defer cancel()

	// Without --below-floor: refused, names update path, floor stays 99.0.
	refuse := exec.CommandContext(ctx, bin, "daemon-start")
	refuse.Env = env
	refuseOut, refuseErr := refuse.CombinedOutput()
	if refuseErr == nil {
		t.Fatalf("daemon-start admitted below floor:\n%s", refuseOut)
	}
	if !strings.Contains(string(refuseOut), "update this plugin") {
		t.Fatalf("refusal missing update path:\n%s", refuseOut)
	}
	if raw, err := os.ReadFile(floorPath); err != nil || string(raw) != "99.0\n" {
		t.Fatalf("floor changed after refusal: %q (%v)", string(raw), err)
	}

	// With --below-floor: admitted, daemon starts, floor lowers to binary minor.
	rollback := exec.CommandContext(ctx, bin, "daemon-start", "--below-floor")
	rollback.Env = env
	rollbackOut, rollbackErr := rollback.CombinedOutput()
	if rollbackErr != nil || !strings.Contains(string(rollbackOut), `"outcome":"started"`) {
		t.Fatalf("daemon-start --below-floor: %v\n%s", rollbackErr, rollbackOut)
	}
	ep, err := wsdashboard.ReadEndpoint(dir)
	if err != nil {
		t.Fatalf("read endpoint: %v", err)
	}
	if _, err := wsdashboard.Health(ctx, dashboardTestClient, ep); err != nil {
		t.Fatalf("rolled-back daemon unhealthy: %v", err)
	}
	floor, exists, err := wsdashboard.ReadMinorFloor(dir)
	if err != nil || !exists {
		t.Fatalf("ReadMinorFloor = (%v, %v, %v)", floor, exists, err)
	}
	if !wsdashboard.SameMinor(floor.String()+".0", version) {
		t.Fatalf("floor after rollback = %s, want minor of %s", floor, version)
	}
}
