package wsagent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// agy_worker_recycle_prelaunch_test.go aligns the #320 parked-entry
// recycle with the pre-launch version probe (ticket
// 261225-feat-agy-prelaunch-version-probe-cutover-gate, item 8): a
// verified cold launch starts its sharded agy worker under the exec
// cutover and the idle-stop recycle keeps it (ON -> ON) on the same
// bearer, while a failed probe still discovers the version from the live
// ACP report and recycles once into the cutover (OFF -> ON, one fresh
// bearer, the (6659) cutover-equality mismatch).

// preLaunchRecycleInitialize is the fake agy's initialize answer reporting
// version: the probed version, so the live report agrees with the probe
// (the shared fake's 1.5.10 predates the cutover's Since).
func preLaunchRecycleInitialize(version string) string {
	return `{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"` + version + `"},"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}`
}

// newPreLaunchRecycleHarness is newRecycleAgyHarness (sharded, with the
// physical-host identity) whose agy registration carries the shipped exec
// cutover with its pre-launch probe, launches a real file (a probeable
// fingerprint) with no stored version, injects probe, binds hosted exec
// jobs, and answers initialize with version 1.6.4. It returns the launch
// fingerprint.
func newPreLaunchRecycleHarness(t *testing.T, probe *preLaunchProbe) (*leadHarness, *agyShardACPResponder, *shardFakeHolders, string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "agy")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := os.WriteFile(bin, []byte("fake agy"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, real := AgyBackend{}.registration()
	var wrapped bool
	h, acp, shardHost, _ := newAgyShardHarness(t, true, func(o *Options) {
		o.Holders = &recycleShardIdentityHolders{shardFakeHolders: o.Holders.(*shardFakeHolders)}
		reg := o.Backends[BackendAgy]
		reg.Backend = AgyBackend{Command: bin}
		reg.ExecCutover = real.ExecCutover
		o.Backends[BackendAgy] = reg
		o.probeHarnessVersion = probe.run
		wrapped = true
	})
	if !wrapped {
		t.Fatal("the harness option was not applied")
	}
	h.execJobs = newFakeExecJobs()
	h.runner.BindExecJobs(h.execJobs)
	acp.mu.Lock()
	acp.onMethod = func(_, method string, _ json.RawMessage) (string, string, bool, bool) {
		if method == "initialize" {
			return preLaunchRecycleInitialize("1.6.4"), "", true, true
		}
		return "", "", false, false
	}
	acp.mu.Unlock()
	fp := h.harnessBinary(BackendAgy)
	if !validProbeFingerprint(fp) {
		t.Fatalf("fixture agy fingerprint %q is not probeable", fp)
	}
	if seen := h.runner.harnessVersion(BackendAgy); seen.Version != "" {
		t.Fatalf("cold fixture has a stored version %+v", seen)
	}
	return h, acp, shardHost, fp
}

// recycleCutoverOf is token's cutover marking ("" when none or gone).
func recycleCutoverOf(r *Runner, token string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpTokens[token]; t != nil {
		return t.cutover
	}
	return ""
}

// Item 8, verified cold launch: the probe's 1.6.4 starts the first worker
// process under the cutover, and the idle-stop recycle restarts it under
// the cutover on the same parked bearer (no rotation, no second probe).
func TestAgyWorkerMCPRecyclePreLaunchVerifiedColdLaunchKeepsCutover(t *testing.T) {
	t.Parallel()
	probe := &preLaunchProbe{answer: answerPreLaunch("1.6.4\n", nil)}
	h, acp, shardHost, fp := newPreLaunchRecycleHarness(t, probe)
	id, holder := recycleSpawnCompletedWorker(t, h, shardHost)
	rec1 := h.record(id)
	if rec1.ExecCutoverHolder != holder {
		t.Fatalf("verified cold launch cutover holder = %q, want %q; log: %s", rec1.ExecCutoverHolder, holder, h.log.String())
	}
	tok1 := rec1.MCPToken
	if got := recycleCutoverOf(h.runner, tok1); got != BackendAgy {
		t.Fatalf("first bearer cutover = %q, want %q", got, BackendAgy)
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("probe calls = %d, want 1", n)
	}
	want := []harnessSeen{{Backend: BackendAgy, Version: "1.6.4", Binary: fp}}
	if got := agyLines(storedPreLaunchVersions(t, h.dir)); !slices.Equal(got, want) {
		t.Fatalf("stored = %+v, want %+v", got, want)
	}

	parked, _, entry := recycleParkViaIdleStop(t, h, id)
	if parked != tok1 {
		t.Fatalf("parked bearer = %q, want %q", parked, tok1)
	}
	holder2 := recycleRestart(t, h, id)
	rec2 := h.record(id)
	if rec2.MCPToken != tok1 {
		t.Fatalf("recycled bearer = %q, want the parked %q (ON -> ON never rotates)", rec2.MCPToken, tok1)
	}
	if rec2.ExecCutoverHolder != holder2 {
		t.Fatalf("recycled cutover holder = %q, want %q; log: %s", rec2.ExecCutoverHolder, holder2, h.log.String())
	}
	if got := recycleEntryOf(h.runner, tok1); got != entry || recycleClosed(entry.void) {
		t.Fatal("the ON -> ON recycle did not reuse the parked entry in place")
	}
	if got := recycleCutoverOf(h.runner, tok1); got != BackendAgy {
		t.Fatalf("reused bearer cutover = %q, want %q", got, BackendAgy)
	}
	if got := recycleFakeTokens(acp); !slices.Equal(got, []string{tok1, tok1}) {
		t.Fatalf("bearers sent to AGY = %v, want the same token twice", got)
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("the recycle probed again: calls = %d", n)
	}
	if log := h.log.String(); strings.Contains(log, "keeps its native process tools") {
		t.Fatalf("a verified worker start kept native tools: %s", log)
	}
	recycleCompleteTurn(t, h, shardHost, id, holder2)
}

// Item 8, failed-probe discovery: the first worker process starts with its
// native tools; its live initialize report keeps 1.6.4 for the binary; the
// idle-stop recycle restarts it under the cutover on one fresh bearer (the
// cutover is part of the reuse key), and a further recycle keeps that
// bearer: exactly one rotation.
func TestAgyWorkerMCPRecyclePreLaunchFailedProbeRotatesOnce(t *testing.T) {
	t.Parallel()
	probe := &preLaunchProbe{answer: answerPreLaunch("", errPreLaunchProbeFailed)}
	h, acp, shardHost, fp := newPreLaunchRecycleHarness(t, probe)
	id, holder := recycleSpawnCompletedWorker(t, h, shardHost)
	rec1 := h.record(id)
	if rec1.ExecCutoverHolder != "" {
		t.Fatalf("a failed probe started worker %s under the cutover (holder %q)", holder, rec1.ExecCutoverHolder)
	}
	tok1 := rec1.MCPToken
	if got := recycleCutoverOf(h.runner, tok1); got != "" {
		t.Fatalf("first bearer cutover = %q, want none", got)
	}
	if log := h.log.String(); !strings.Contains(log, "pre-launch version probe of "+fp+" failed") {
		t.Fatalf("log lacks the probe failure: %s", log)
	}
	wstestutil.Wait(t, "the live initialize version report", func() (bool, string) {
		seen := h.runner.harnessVersion(BackendAgy)
		return seen.Version == "1.6.4" && seen.Binary == fp, fmt.Sprintf("seen=%+v want binary %s", seen, fp)
	})

	parked, _, entry1 := recycleParkViaIdleStop(t, h, id)
	if parked != tok1 {
		t.Fatalf("parked bearer = %q, want %q", parked, tok1)
	}
	holder2 := recycleRestart(t, h, id)
	rec2 := h.record(id)
	tok2 := rec2.MCPToken
	if tok2 == "" || tok2 == tok1 {
		t.Fatalf("OFF -> ON recycle bearer = %q, want a fresh one (parked %q)", tok2, tok1)
	}
	if !recycleClosed(entry1.void) || recycleEntryOf(h.runner, tok1) != nil {
		t.Fatal("the OFF -> ON recycle kept the parked native-tools entry")
	}
	if rec2.ExecCutoverHolder != holder2 {
		t.Fatalf("recycled cutover holder = %q, want %q; log: %s", rec2.ExecCutoverHolder, holder2, h.log.String())
	}
	if got := recycleCutoverOf(h.runner, tok2); got != BackendAgy {
		t.Fatalf("fresh bearer cutover = %q, want %q", got, BackendAgy)
	}
	if got := recycleFakeTokens(acp); !slices.Equal(got, []string{tok1, tok2}) {
		t.Fatalf("bearers sent to AGY = %v, want [%q %q]", got, tok1, tok2)
	}
	recycleCompleteTurn(t, h, shardHost, id, holder2)

	// ON -> ON from here: the next recycle reuses the rotated bearer.
	parked2, _, entry2 := recycleParkViaIdleStop(t, h, id)
	if parked2 != tok2 {
		t.Fatalf("second parked bearer = %q, want %q", parked2, tok2)
	}
	holder3 := recycleRestart(t, h, id)
	rec3 := h.record(id)
	if rec3.MCPToken != tok2 || rec3.ExecCutoverHolder != holder3 {
		t.Fatalf("second recycle = bearer %q holder %q, want bearer %q holder %q", rec3.MCPToken, rec3.ExecCutoverHolder, tok2, holder3)
	}
	if got := recycleEntryOf(h.runner, tok2); got != entry2 {
		t.Fatal("the ON -> ON recycle did not reuse the parked entry in place")
	}
	if got := recycleFakeTokens(acp); !slices.Equal(got, []string{tok1, tok2, tok2}) {
		t.Fatalf("bearers sent to AGY = %v, want exactly one rotation [%q %q %q]", got, tok1, tok2, tok2)
	}
	if n := probe.calls.Load(); n != 1 {
		t.Fatalf("probe calls = %d, want 1 (the recycles read the reported version)", n)
	}
	recycleCompleteTurn(t, h, shardHost, id, holder3)
}
