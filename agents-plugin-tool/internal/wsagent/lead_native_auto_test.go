package wsagent

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func nativeAutoProofLead(t *testing.T) (*leadHarness, string, string) {
	t.Helper()
	h := nativeAutoLeadHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	id := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"}).ID
	h.send(id, "running")
	holder := h.holder(id)
	h.holders.out(holder, stateLine(HarnessRunning), initLine("proof-session", "auto"))
	h.sync(id, holder)
	nativeAutoAssertPersistedProof(t, h.record(id), holder)
	return h, id, holder
}

func nativeAutoAssertPersistedProof(t *testing.T, rec Record, holder string) {
	t.Helper()
	if rec.HolderID != holder || rec.HolderNativeAutoID != holder || rec.HolderNativeAutoAttestation != leadNativeAutoAttestation(holder, nativeAutoTestRules) {
		t.Fatal("launch did not retain its holder-bound attestation")
	}
	if rec.MCPHolder != holder || rec.MCPToken == "" || rec.MCPEnv == nil || rec.MCPURL == "" {
		t.Fatal("fixture lacks the effective HTTP launch snapshot")
	}
	if _, valid := validatedAppliedWorkflowMode(rec); !valid || rec.WorkflowModeBinding.HolderID != holder {
		t.Fatal("fixture lacks its holder-bound effective workflow stamp")
	}
}

func nativeAutoWaitStrategy(t *testing.T, h *leadHarness, id string, want ApprovalStrategy) {
	t.Helper()
	c := h.runner.conv(id)
	wstestutil.Wait(t, "effective lead approval strategy", func() (bool, string) {
		got := c.effectiveApprovalStrategy()
		return got == want, fmt.Sprintf("strategy=%s want=%s", got, want)
	})
}

func nativeAutoTakeExecResult(t *testing.T, result <-chan execApprovalResult) execApprovalResult {
	t.Helper()
	var got execApprovalResult
	wstestutil.Wait(t, "protected exec result", func() (bool, string) {
		select {
		case got = <-result:
			return true, "completed"
		default:
			return false, "awaiting exec result"
		}
	})
	return got
}

func nativeAutoAssertExecPosture(t *testing.T, h *leadHarness, id string) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	got := nativeAutoTakeExecResult(t, askExec(ctx, h, id, "echo protected"))
	if got.err != nil || got.grant != ExecGrantPosture {
		t.Fatalf("protected exec: grant=%v err=%v", got.grant, got.err)
	}
	h.quiesce(id)
	if len(h.state(id).Approvals) != 0 {
		t.Fatal("verified proof published an exec modal")
	}
}

func nativeAutoWaitDiagnostic(t *testing.T, h *leadHarness, reason string) {
	t.Helper()
	wstestutil.Wait(t, "native-auto rejoin diagnostic", func() (bool, string) {
		return strings.Contains(h.log.String(), "lead native-auto rejoin: "+reason+"\n"), "waiting for " + reason
	})
}

func nativeAutoAssertAttachedManual(t *testing.T, h *leadHarness, id, holder string) {
	t.Helper()
	c := h.runner.conv(id)
	wstestutil.Wait(t, "lead replay completed", func() (bool, string) {
		replaying := true
		c.do(func() { replaying = c.replaying })
		return !replaying, "waiting for replay reconciliation"
	})
	c.do(func() {
		if c.launchedNativeAuto || c.effectiveApprovalStrategy() != ApprovalStrategyManual || c.execImmediate() {
			t.Error("unverified lead acquired native-auto authority")
		}
		if c.proc == nil || !c.turn || !c.dirtyPermission {
			t.Error("active unverified lead lost its deferred relaunch")
		}
	})
	if h.record(id).HolderID != holder || h.holders.opCount("stop "+holder) != 0 {
		t.Fatal("proof mismatch interrupted the active holder")
	}
	nativeAutoAssertExecModal(t, h, id)
}

func nativeAutoFinishAndRelaunch(t *testing.T, h *leadHarness, id, holder string) string {
	t.Helper()
	h.holders.out(holder, resultLine(), stateLine(HarnessIdle))
	wstestutil.Wait(t, "old holder retired at turn boundary", func() (bool, string) {
		return h.holders.opCount("stop "+holder) == 1, "waiting for boundary stop"
	})
	h.quiesce(id)
	h.send(id, "next turn")
	next := h.holder(id)
	if next == holder {
		t.Fatal("next turn reused unverified launch rules")
	}
	nativeAutoAssertPersistedProof(t, h.record(id), next)
	nativeAutoWaitStrategy(t, h, id, ApprovalStrategyNativeAuto)
	nativeAutoAssertExecPosture(t, h, id)
	return next
}

func TestNativeAutoRejoinWaitsForHostReadiness(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoProofLead(t)
	ready := make(chan struct{})
	h.opts.LeadNativeAutoHostsReady = ready
	var calls atomic.Int32
	resolve := h.opts.LeadNativeAutoAllowedTools
	h.opts.LeadNativeAutoAllowedTools = func(b, root, key string, rec Record) ([]string, error) {
		calls.Add(1)
		return resolve(b, root, key, rec)
	}
	h.restart()
	wait(t, "ownership classification before hosts bind", h.runner.rejoined)
	c := h.runner.conv(id)
	c.do(func() {
		if !c.leadNativeAutoRejoinPending() || c.launchedNativeAuto || c.dirtyPermission {
			t.Error("proof did not remain pending")
		}
	})
	if calls.Load() != 0 {
		t.Fatal("reattach resolved allowlist before hosts were ready")
	}
	// A real protected exec completes the manual answer while readiness is closed.
	nativeAutoAssertExecModal(t, h, id)
	if h.holders.opCount("stop "+holder) != 0 {
		t.Fatal("pending verification stopped the active lead")
	}
	close(ready)
	nativeAutoWaitStrategy(t, h, id, ApprovalStrategyNativeAuto)
	nativeAutoAssertExecPosture(t, h, id)
	if calls.Load() != 1 {
		t.Fatalf("verification resolver calls=%d want=1", calls.Load())
	}
	h.sync(id, holder)
	if calls.Load() != 1 {
		t.Fatal("verification repeated after completion")
	}
	// Leads must never acquire the worker classifier's generation side effects.
	h.runner.escalations.mu.Lock()
	generations := len(h.runner.escalations.latestGen)
	h.runner.escalations.mu.Unlock()
	if generations != 0 {
		t.Fatal("lead restoration populated worker generations")
	}
}

func TestNativeAutoRejoinReplayAndRepeatedReload(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"active", "idle", "evicted-init"} {
		t.Run(phase, func(t *testing.T) {
			h, id, holder := nativeAutoProofLead(t)
			switch phase {
			case "idle":
				h.holders.out(holder, resultLine(), stateLine(HarnessIdle))
				h.sync(id, holder)
			case "evicted-init":
				// Retain the active boundary but discard the init/mode evidence from replay.
				h.holders.trim(holder, h.holders.records(holder))
				h.holders.out(holder, stateLine(HarnessRunning), replyLine("kept", "still working"))
				h.sync(id, holder)
			}
			for n := 0; n < 3; n++ {
				h.restart()
				wait(t, "lead ownership classified", h.runner.rejoined)
				nativeAutoWaitStrategy(t, h, id, ApprovalStrategyNativeAuto)
				nativeAutoAssertExecPosture(t, h, id)
				nativeAutoAssertPersistedProof(t, h.record(id), holder)
				if h.holders.opCount("stop "+holder) != 0 || h.holders.opCount("spawn "+holder) != 1 {
					t.Fatal("valid replay replaced its surviving holder")
				}
			}
		})
	}
}

func TestNativeAutoRejoinUnverifiedProofStaysManual(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, reason string
		change       func(*Record)
	}{
		{"absent-proof", "launch proof absent", func(r *Record) { r.HolderNativeAutoID = "" }},
		{"stale-proof", "launch proof holder stale", func(r *Record) { r.HolderNativeAutoID = "previous-holder" }},
		{"absent-attestation", "attestation absent", func(r *Record) { r.HolderNativeAutoAttestation = "" }},
		{"bad-version", "attestation version unsupported", func(r *Record) { r.HolderNativeAutoAttestation = "v2:" + strings.Repeat("0", 64) }},
		{"bad-fingerprint", "attestation fingerprint invalid", func(r *Record) { r.HolderNativeAutoAttestation = "v1:bad" }},
		{"missing-snapshot", "MCP launch snapshot missing", func(r *Record) { r.MCPHolder = "" }},
		{"missing-env", "MCP launch snapshot missing", func(r *Record) { r.MCPEnv = nil }},
		{"missing-token", "MCP launch snapshot missing", func(r *Record) { r.MCPToken = "" }},
		{"missing-url", "MCP launch snapshot missing", func(r *Record) { r.MCPURL = "" }},
		{"stale-route", "MCP launch route or toolset stale", func(r *Record) { r.MCPURL = "http://127.0.0.1:2/mcp" }},
		{"stale-snapshot", "MCP launch snapshot holder stale", func(r *Record) { r.MCPHolder = "previous-holder" }},
		{"missing-workflow", "workflow launch stamp missing", func(r *Record) { r.WorkflowModeApplied = ""; r.WorkflowModeBinding = nil }},
		{"missing-workflow-binding", "workflow launch stamp missing", func(r *Record) { r.WorkflowModeBinding = nil }},
		{"stale-workflow", "workflow launch stamp holder stale", func(r *Record) { r.WorkflowModeBinding.HolderID = "previous-holder" }},
		{"invalid-workflow", "workflow launch stamp invalid", func(r *Record) { r.WorkflowModeApplied = "unknown-mode" }},
		{"invalid-workflow-identity", "workflow launch stamp invalid", func(r *Record) { r.WorkflowModeBinding.ReplyID = "another-session" }},
		{"wrong-holder-digest", "attestation fingerprint mismatch", func(r *Record) {
			r.HolderNativeAutoAttestation = leadNativeAutoAttestation("previous-holder", nativeAutoTestRules)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, id, holder := nativeAutoProofLead(t)
			c := h.runner.conv(id)
			c.do(func() { c.update(tc.change) })
			h.restart()
			wait(t, "lead ownership classified", h.runner.rejoined)
			nativeAutoWaitDiagnostic(t, h, tc.reason)
			nativeAutoAssertAttachedManual(t, h, id, holder)
			// Invalid workflow stamps remain untrusted on resume; rotation owns repair.
			if strings.Contains(tc.name, "workflow") {
				return
			}
			nativeAutoFinishAndRelaunch(t, h, id, holder)
		})
	}
}

func TestNativeAutoStdioRejoinStaysManual(t *testing.T) {
	t.Parallel()
	h := nativeAutoLeadHarness(t).start()
	id := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"}).ID
	h.send(id, "running")
	holder := h.holder(id)
	h.holders.out(holder, stateLine(HarnessRunning), initLine("stdio-session", "auto"))
	h.sync(id, holder)
	if h.record(id).MCPHolder != "" {
		t.Fatal("stdio fixture unexpectedly persisted HTTP snapshot")
	}
	h.restart()
	wait(t, "lead ownership classified", h.runner.rejoined)
	nativeAutoWaitDiagnostic(t, h, "MCP launch snapshot missing")
	nativeAutoAssertAttachedManual(t, h, id, holder)
}

// This backend observes the actual persisted Spawned write before the successful
// Start write can overwrite it. The real Claude backend still performs launch.
type nativeAutoCaptureBackend struct {
	Backend
	capture func(Record)
	after   func(Record)
	h       *leadHarness
}

func (b nativeAutoCaptureBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if spec.Lead != nil && spec.Lead.Spawned != nil {
		original := spec.Lead.Spawned
		lead := *spec.Lead
		lead.Spawned = func(id string, pid int) {
			original(id, pid)
			rec, err := b.h.readRecord(spec.Holder.session.ReplyID)
			if err != nil {
				b.h.t.Errorf("read Spawned record: %v", err)
				return
			}
			b.capture(rec)
		}
		spec.Lead = &lead
	}
	proc, err := b.Backend.Start(ctx, spec)
	if err == nil && b.after != nil {
		rec, readErr := b.h.readRecord(spec.Holder.session.ReplyID)
		if readErr != nil {
			b.h.t.Errorf("read pre-install record: %v", readErr)
		} else {
			b.after(rec)
		}
	}
	return proc, err
}

func TestNativeAutoProofPersistsAtBothLeadResetWrites(t *testing.T) {
	t.Parallel()
	h := nativeAutoLeadHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	captured := make(chan Record, 1)
	reg := h.opts.Backends[BackendClaude]
	reg.Backend = nativeAutoCaptureBackend{Backend: reg.Backend, h: h, capture: func(rec Record) { captured <- rec }}
	h.opts.Backends[BackendClaude] = reg
	h.start()
	id := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"}).ID
	h.send(id, "running")
	holder := h.holder(id)
	var spawned Record
	// holder() quiesces the conversation after successful Start, so an absent
	// callback here is a production lifecycle failure rather than a timing race.
	select {
	case spawned = <-captured:
	default:
		t.Fatal("Claude successful Start never invoked the early Spawned persistence callback")
	}

	if spawned.HolderNativeAutoID != holder || spawned.HolderNativeAutoAttestation != leadNativeAutoAttestation(holder, nativeAutoTestRules) {
		t.Fatal("Spawned reset failed to persist actual planned native-auto proof")
	}
	if spawned.WorkflowModeApplied != "" || spawned.WorkflowModeBinding != nil {
		t.Fatal("spawn callback prematurely stamped successful workflow")
	}
	nativeAutoAssertPersistedProof(t, h.record(id), holder)
}

func TestNativeAutoRejoinResolverFailuresAndPolicyDrift(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"unavailable", "error", "empty", "unsafe", "allowlist-drift", "protected-policy-drift", "indirect-policy-drift"} {
		t.Run(kind, func(t *testing.T) {
			h, id, holder := nativeAutoProofLead(t)
			token := h.record(id).MCPToken
			secret := "resolver-private-detail-" + token
			reason := ""
			switch kind {
			case "unavailable":
				h.opts.LeadNativeAutoAllowedTools = nil
				reason = "allowlist resolver unavailable"
			case "error":
				h.opts.LeadNativeAutoAllowedTools = func(string, string, string, Record) ([]string, error) { return nil, errors.New(secret) }
				reason = "allowlist resolver error"
			case "empty":
				h.opts.LeadNativeAutoAllowedTools = func(string, string, string, Record) ([]string, error) { return nil, nil }
				reason = "allowlist resolver returned no tools"
			case "unsafe":
				h.opts.LeadNativeAutoAllowedTools = func(string, string, string, Record) ([]string, error) { return []string{"mcp__ws__exec_spawn"}, nil }
				reason = "allowlist resolver returned unsafe rules"
			case "allowlist-drift":
				h.opts.LeadNativeAutoAllowedTools = func(string, string, string, Record) ([]string, error) {
					return append(slices.Clone(nativeAutoTestRules), "mcp__ws__fs_read"), nil
				}
				reason = "attestation fingerprint mismatch"
			default:
				protected := []string{"exec.shell", "exec.run", "exec.locked", "exec.write"}
				indirect := append(slices.Clone(protected), "exec.spawn")
				if kind == "protected-policy-drift" {
					protected = protected[1:]
				} else {
					indirect = indirect[:len(indirect)-1]
				}
				oldDigest := nativeAutoPolicyDigest(holder, nativeAutoTestRules, protected, indirect)
				c := h.runner.conv(id)
				c.do(func() { c.update(func(r *Record) { r.HolderNativeAutoAttestation = oldDigest }) })
				reason = "attestation fingerprint mismatch"
			}
			h.restart()
			wait(t, "lead ownership classified", h.runner.rejoined)
			nativeAutoWaitDiagnostic(t, h, reason)
			nativeAutoAssertAttachedManual(t, h, id, holder)
			log := h.log.String()
			if strings.Contains(log, token) || strings.Contains(log, secret) {
				t.Error("verification logged a bearer or resolver error detail")
			}
		})
	}
}

func TestNativeAutoRejoinUsesEffectiveLaunchProjection(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoProofLead(t)
	launch := h.record(id)
	c := h.runner.conv(id)
	c.do(func() {
		c.update(func(r *Record) {
			r.DashboardControlAccess = !launch.MCPDashboardControl
			r.ConvHistoryAccess = !launch.MCPConvHistoryAccess
			r.ExtChatAccess = []string{"desired-chat"}
			r.ComputerUseAccess = !launch.MCPComputerUseAccess
			r.ComputerUseRemoteAccess = !launch.MCPComputerUseRemoteAccess
		})
	})
	desiredMode := wsflowmode.ModeWSFlow
	if appliedWorkflowMode(launch) == desiredMode {
		desiredMode = wsflowmode.ModeVanilla
	}
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, string(desiredMode))
	type observed struct {
		rec     Record
		mode    wsflowmode.ModeID
		scratch wsfs.ScratchBinding
	}
	seen := make(chan observed, 1)
	h.opts.LeadNativeAutoAllowedToolsWithMode = func(b, root, key string, rec Record, mode wsflowmode.ModeID, scratch wsfs.ScratchBinding) ([]string, error) {
		if b != launch.Backend || root != launch.workDir() || key != launch.WSKey {
			return nil, errors.New("incorrect resolver identity")
		}
		seen <- observed{rec, mode, scratch}
		return slices.Clone(nativeAutoTestRules), nil
	}
	h.restart()
	wait(t, "lead ownership classified", h.runner.rejoined)
	nativeAutoWaitStrategy(t, h, id, ApprovalStrategyNativeAuto)
	var got observed
	wstestutil.Wait(t, "effective projection observed", func() (bool, string) {
		select {
		case got = <-seen:
			return true, "captured"
		default:
			return false, "waiting"
		}
	})
	if got.rec.DashboardControlAccess != launch.MCPDashboardControl || got.rec.ConvHistoryAccess != launch.MCPConvHistoryAccess ||
		!slices.Equal(got.rec.ExtChatAccess, launch.MCPExtChatAccess) || got.rec.ComputerUseAccess != launch.MCPComputerUseAccess ||
		got.rec.ComputerUseRemoteAccess != launch.MCPComputerUseRemoteAccess || got.mode != appliedWorkflowMode(launch) {
		t.Error("desired capability or workflow intent replaced effective launch facts")
	}
	if got.rec.HolderID != holder || got.rec.HostPID != launch.HostPID || got.rec.ReplyID != id || got.rec.WSKey != launch.WSKey {
		t.Error("projection lost holder/session identity")
	}
	if !got.scratch.Enabled() || got.scratch != h.runner.scratchBinding(launch) {
		t.Fatalf("rejoin projection lost daemon scratch binding: %+v", got.scratch)
	}
	nativeAutoAssertExecPosture(t, h, id)
}

func TestNativeAutoRejoinSnapshotPolicyInputs(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"dashboard", "history", "chat", "computer", "remote", "current-exec", "stale-exec", "current-reads", "stale-reads", "workflow"} {
		t.Run(field, func(t *testing.T) {
			h, id, holder := nativeAutoProofLead(t)
			launch := h.record(id)
			wantMatch := strings.HasPrefix(field, "stale-")
			c := h.runner.conv(id)
			c.do(func() {
				c.update(func(r *Record) {
					switch field {
					case "dashboard":
						r.MCPDashboardControl = !r.MCPDashboardControl
					case "history":
						r.MCPConvHistoryAccess = !r.MCPConvHistoryAccess
					case "chat":
						r.MCPExtChatAccess = append(slices.Clone(r.MCPExtChatAccess), "new-chat")
					case "computer":
						r.MCPComputerUseAccess = !r.MCPComputerUseAccess
					case "remote":
						r.MCPComputerUseRemoteAccess = !r.MCPComputerUseRemoteAccess
					case "current-exec":
						r.ExecCutoverHolder = holder
					case "stale-exec":
						r.ExecCutoverHolder = "previous-holder"
					case "current-reads":
						r.NativeReadsRemovedHolder = holder
					case "stale-reads":
						r.NativeReadsRemovedHolder = "previous-holder"
					case "workflow":
						changedMode := wsflowmode.ModeWSFlow
						if appliedWorkflowMode(launch) == changedMode {
							changedMode = wsflowmode.ModeVanilla
						}
						stampWorkflowMode(r, changedMode, holder, r.SessionID, r.SessionFile)
					}
				})
			})
			// Every effective input influences this fixture's actual launch allowlist.
			// A stale cutover binding must instead normalize to false.
			h.opts.LeadNativeAutoAllowedToolsWithMode = func(_, _, _ string, r Record, mode wsflowmode.ModeID, _ wsfs.ScratchBinding) ([]string, error) {
				same := r.DashboardControlAccess == launch.MCPDashboardControl && r.ConvHistoryAccess == launch.MCPConvHistoryAccess &&
					slices.Equal(r.ExtChatAccess, launch.MCPExtChatAccess) && r.ComputerUseAccess == launch.MCPComputerUseAccess &&
					r.ComputerUseRemoteAccess == launch.MCPComputerUseRemoteAccess && mode == appliedWorkflowMode(launch) &&
					(r.ExecCutoverHolder != "") == (launch.ExecCutoverHolder == holder) &&
					(r.NativeReadsRemovedHolder != "") == (launch.NativeReadsRemovedHolder == holder)
				if same {
					return slices.Clone(nativeAutoTestRules), nil
				}
				return append(slices.Clone(nativeAutoTestRules), "mcp__ws__policy_changed"), nil
			}
			h.restart()
			wait(t, "lead ownership classified", h.runner.rejoined)
			if wantMatch {
				nativeAutoWaitStrategy(t, h, id, ApprovalStrategyNativeAuto)
				nativeAutoAssertExecPosture(t, h, id)
			} else {
				nativeAutoWaitDiagnostic(t, h, "attestation fingerprint mismatch")
				nativeAutoAssertAttachedManual(t, h, id, holder)
			}
		})
	}
}

// An independent policy envelope lets the tests model an older daemon's
// exclusions without mutating the current process's global policy arrays.
func nativeAutoPolicyDigest(holder string, allowed, protected, indirect []string) string {
	hash := sha256.New()
	count := func(n int) { _ = binary.Write(hash, binary.BigEndian, uint64(n)) }
	text := func(s string) { count(len(s)); _, _ = hash.Write([]byte(s)) }
	text("lead-native-auto:v1")
	text(holder)
	for _, rules := range [][]string{allowed, protected, indirect} {
		normalized := slices.Clone(rules)
		slices.Sort(normalized)
		normalized = slices.Compact(normalized)
		count(len(normalized))
		for _, rule := range normalized {
			text(rule)
		}
	}
	return "v1:" + hex.EncodeToString(hash.Sum(nil))
}

func TestNativeAutoAttestationNormalizationHolderAndPolicy(t *testing.T) {
	t.Parallel()
	protected := []string{"exec.shell", "exec.run", "exec.locked", "exec.write"}
	indirect := append(slices.Clone(protected), "exec.spawn")
	for _, tool := range protected {
		if !IsNativeAutoExcludedExec(tool) || !IsNativeAutoIndirectBlockedExec(tool) {
			t.Errorf("missing protected tool %s", tool)
		}
	}
	if IsNativeAutoExcludedExec("exec.spawn") || !IsNativeAutoIndirectBlockedExec("exec.spawn") {
		t.Fatal("indirect-only policy changed")
	}
	for _, tool := range []string{"exec.list", "exec.tail", "exec.stop", "fs.read"} {
		if IsNativeAutoExcludedExec(tool) || IsNativeAutoIndirectBlockedExec(tool) {
			t.Errorf("reader or unrelated tool protected: %s", tool)
		}
	}
	rules := append(slices.Clone(nativeAutoTestRules), nativeAutoTestRules[0])
	slices.Reverse(rules)
	before := slices.Clone(rules)
	got := leadNativeAutoAttestation("holder", rules)
	if !strings.HasPrefix(got, "v1:") || len(got) != 67 || got != nativeAutoPolicyDigest("holder", nativeAutoTestRules, protected, indirect) {
		t.Fatal("versioned attestation does not bind normalized rules and current exclusion policy")
	}
	if !reflect.DeepEqual(rules, before) {
		t.Fatal("attestation mutated the launch allowlist")
	}
	if got != leadNativeAutoAttestation("holder", nativeAutoTestRules) {
		t.Fatal("order/duplicate normalization changed digest")
	}
	if got == leadNativeAutoAttestation("other-holder", rules) || got == leadNativeAutoAttestation("holder", nativeAutoTestRules[1:]) {
		t.Fatal("attestation did not bind exact holder/rules")
	}
	if leadNativeAutoAttestation("", rules) != "" || leadNativeAutoAttestation("holder", nil) != "" {
		t.Fatal("empty binding produced proof")
	}
}

func TestNativeAutoRejoinCurrentRevocationAndPendingReplacement(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"revoke-pending", "revoke-verified", "replace-pending"} {
		t.Run(action, func(t *testing.T) {
			h, id, holder := nativeAutoProofLead(t)
			ready := make(chan struct{})
			h.opts.LeadNativeAutoHostsReady = ready
			h.restart()
			wait(t, "lead ownership classified", h.runner.rejoined)
			c := h.runner.conv(id)
			if action == "revoke-verified" {
				close(ready)
				nativeAutoWaitStrategy(t, h, id, ApprovalStrategyNativeAuto)
				nativeAutoAssertExecPosture(t, h, id)
			}
			if action == "replace-pending" {
				c.do(func() { c.stopProcess("") })
				h.send(id, "replacement turn")
				next := h.holder(id)
				if next == holder {
					t.Fatal("fixture did not replace the process")
				}
				nativeAutoAssertPersistedProof(t, h.record(id), next)
				close(ready)
				h.quiesce(id)
				nativeAutoWaitStrategy(t, h, id, ApprovalStrategyNativeAuto)
				nativeAutoAssertExecPosture(t, h, id)
				c.do(func() {
					if c.leadNativeAutoRejoinPending() {
						t.Error("replacement retained predecessor's verification")
					}
				})
				return
			}
			c.do(func() {
				if err := c.setPermissionSelection(PermissionWorkdirWrite, ApprovalStrategyManual, true, false); err != nil {
					t.Error(err)
				}
			})
			nativeAutoWaitStrategy(t, h, id, ApprovalStrategyManual)
			nativeAutoAssertExecModal(t, h, id)
			if action == "revoke-pending" {
				close(ready)
				h.quiesce(id)
			}
			if c.effectiveApprovalStrategy() != ApprovalStrategyManual || h.holders.opCount("stop "+holder) != 0 {
				t.Fatal("revocation disrupted turn or readiness revived authority")
			}
			// Selecting auto again cannot validate the old launch after cancellation.
			if action == "revoke-pending" {
				c.do(func() {
					if err := c.setPermissionSelection(PermissionWorkdirWrite, ApprovalStrategyNativeAuto, true, false); err != nil {
						t.Error(err)
					}
				})
				nativeAutoAssertAttachedManual(t, h, id, holder)
				nativeAutoFinishAndRelaunch(t, h, id, holder)
			}
		})
	}
}

func TestNativeAutoReloadFromActualIncompleteStartRecord(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"spawn-before-initialize", "start-before-workflow-stamp"} {
		t.Run(point, func(t *testing.T) {
			h := nativeAutoLeadHarness(t)
			h.endpoint = "http://127.0.0.1:1"
			captured := make(chan Record, 1)
			capture := func(rec Record) { captured <- rec }
			reg := h.opts.Backends[BackendClaude]
			wrapper := nativeAutoCaptureBackend{Backend: reg.Backend, h: h, capture: func(Record) {}}
			if point == "spawn-before-initialize" {
				wrapper.capture = capture
			} else {
				wrapper.after = capture
			}
			reg.Backend = wrapper
			h.opts.Backends[BackendClaude] = reg
			h.start()
			id := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"}).ID
			h.send(id, "interrupted start")
			holder := h.holder(id)
			var interrupted Record
			select {
			case interrupted = <-captured:
			default:
				t.Fatal("successful Start did not capture the requested persistence boundary")
			}
			if interrupted.HolderNativeAutoID != holder || interrupted.HolderNativeAutoAttestation != leadNativeAutoAttestation(holder, nativeAutoTestRules) {
				t.Fatal("interrupted launch did not persist its planned proof")
			}
			if interrupted.WorkflowModeApplied != "" || interrupted.WorkflowModeBinding != nil {
				t.Fatal("pre-install record already claimed a successful workflow stamp")
			}
			// Model replacement of the daemon at this exact durable write. Use the
			// captured production record rather than synthesizing an early-launch shape.
			c := h.runner.conv(id)
			c.do(func() { c.update(func(r *Record) { *r = interrupted }) })
			// Attach itself must neither call the launch probe nor synthesize a stamp.
			reg.Backend = wrapper.Backend
			h.opts.Backends[BackendClaude] = reg
			h.runner.Close()
			h.holders.restart()
			// The surviving process opens its turn while no daemon is attached.
			h.holders.out(holder, stateLine(HarnessRunning))
			h.start()
			wait(t, "incomplete start holder ownership classified", h.runner.rejoined)
			reason := "MCP launch snapshot missing"
			if interrupted.MCPHolder == holder && interrupted.MCPEnv != nil && interrupted.MCPURL != "" && interrupted.MCPToken != "" {
				reason = "workflow launch stamp missing"
			}
			nativeAutoWaitDiagnostic(t, h, reason)
			nativeAutoAssertAttachedManual(t, h, id, holder)
			if h.record(id).WorkflowModeBinding != nil {
				t.Fatal("reattach fabricated a successful workflow stamp")
			}
		})
	}
}

func TestNativeAutoIdleMismatchRelaunchesAfterReplay(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoProofLead(t)
	h.holders.out(holder, resultLine(), stateLine(HarnessIdle))
	h.sync(id, holder)
	h.opts.LeadNativeAutoAllowedTools = func(string, string, string, Record) ([]string, error) {
		return append(slices.Clone(nativeAutoTestRules), "mcp__ws__new_tool"), nil
	}
	h.restart()
	wait(t, "idle holder ownership classified", h.runner.rejoined)
	nativeAutoWaitDiagnostic(t, h, "attestation fingerprint mismatch")
	wstestutil.Wait(t, "idle mismatch retired after replay", func() (bool, string) { return h.holders.opCount("stop "+holder) == 1, "waiting for idle retirement" })
	h.quiesce(id)
	if h.runner.conv(id).effectiveApprovalStrategy() != ApprovalStrategyManual {
		t.Fatal("retired holder retained native-auto authority")
	}
	h.send(id, "new launch")
	next := h.holder(id)
	rec := h.record(id)
	if next == holder || rec.HolderNativeAutoID != next || rec.HolderNativeAutoAttestation != leadNativeAutoAttestation(next, append(slices.Clone(nativeAutoTestRules), "mcp__ws__new_tool")) {
		t.Fatal("idle replacement did not bind its new actual allowlist")
	}
	nativeAutoWaitStrategy(t, h, id, ApprovalStrategyNativeAuto)
	nativeAutoAssertExecPosture(t, h, id)
}

func TestNativeAutoManualLaunchDoesNotPersistConfiguredAutoProof(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"default", "acceptEdits", "bypassPermissions"} {
		t.Run(mode, func(t *testing.T) {
			h := nativeAutoLeadHarness(t)
			h.endpoint = "http://127.0.0.1:1"
			var calls atomic.Int32
			h.opts.LeadNativeAutoAllowedTools = func(string, string, string, Record) ([]string, error) {
				calls.Add(1)
				return slices.Clone(nativeAutoTestRules), nil
			}
			h.start()
			id := h.lead(BackendClaude, LeadOptions{PermissionMode: mode}).ID
			h.send(id, "manual launch")
			h.holder(id)
			rec := h.record(id)
			if calls.Load() != 0 || rec.HolderNativeAutoID != "" || rec.HolderNativeAutoAttestation != "" {
				t.Fatal("non-native-auto launch persisted classifier proof")
			}
		})
	}
}
