package execjob

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestHostedProbeIndependentAndDurable(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	root := t.TempDir()
	v, err := fx.h.Launch(context.Background(), make(chan struct{}), HostedLaunch{Owner: "lead", Tool: "exec.probe", Root: root, Cwd: root, Argv: []string{"target-only-program", "status"}, Async: true, Probe: &ProbeSpec{Profile: "builder", Project: "project"}})
	if err != nil {
		t.Fatal(err)
	}
	if v.LockDomain != "" || v.LockProfile != "" || v.ProbeProfile != "builder" || v.Tool != "exec.probe" {
		t.Fatalf("%+v", v)
	}
	spawn := fx.holders.spawnOf(v.HolderID)
	fx.h.mu.Lock()
	address, token := fx.h.jobs[v.ID].remoteCancelAddress, fx.h.jobs[v.ID].remoteCancelToken
	fx.h.mu.Unlock()
	if address == "" || token == "" || !strings.Contains(strings.Join(spawn.Argv, " "), "--cancel-address "+address+" --cancel-token "+token) {
		t.Fatal("probe cancellation not wired")
	}

	if len(spawn.Argv) < 3 || strings.Join(spawn.Argv[:3], " ") != "/native/ws-mcp lock probe" {
		t.Fatalf("%q", spawn.Argv)
	}
	result := wslockremote.ProbeResult{Outcome: "fenced", Code: 125, CircuitBreaker: "cpu_budget_exceeded", CPUPercent: 175, WindowSec: 10, ElapsedMs: 11000}
	raw, _ := json.Marshal(hostedHolderSession{ProbeID: v.ProbeID, ProbeProfile: v.ProbeProfile, CancelAddress: address, CancelToken: token})
	restored := &hostedJob{row: v.HostedJobRow}
	stdinFromHolderLocked(restored, wsholder.Info{Session: raw})
	if restored.remoteCancelAddress != address || restored.remoteCancelToken != token {
		t.Fatal("probe cancellation lost on restore")
	}
	if strings.Contains(strings.Join(spawn.Argv, " "), "--env-json") {
		t.Fatal("nil environment encoded as null")
	}
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	fx.h.rings.Append(j.out, StreamStderr, []byte(wslockremote.FormatProbeResult(v.ProbeID, result)))
	code := 125
	j.row.ExitCode = &code
	fx.h.settleProbeLocked(j)
	telemetry := j.row.ProbeResult
	fx.h.mu.Unlock()
	if !strings.Contains(telemetry, "cpu_budget_exceeded") {
		t.Fatalf("telemetry %s", telemetry)
	}
	store, err := OpenHostedStore(filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	row := v.HostedJobRow
	row.ProbeResult = telemetry
	if err := store.Put(row); err != nil {
		t.Fatal(err)
	}
	// An older writer's explicit UPDATE cannot drop additive probe columns (T0).
	if _, err := store.db.Exec("UPDATE exec_jobs SET state=? WHERE id=?", HostedExited, row.ID); err != nil {
		t.Fatal(err)
	}
	rows, err := store.Load()
	if err != nil || len(rows) != 1 || rows[0].ProbeResult != row.ProbeResult || rows[0].ProbeProfile != "builder" {
		t.Fatalf("%+v %v", rows, err)
	}
}
func TestHostedProbeRefusesReadOnlyBeforeAdmission(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	req := HostedLaunch{ReadOnly: true, Probe: &ProbeSpec{Profile: "builder"}}
	if err := fx.h.prepareProbe(&req); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatal(err)
	}
	if len(fx.h.jobs) != 0 {
		t.Fatal("admitted read-only probe")
	}
}
