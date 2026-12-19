package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestCoreRoutingShardAdmissionRetryClassification pins the bounded retry
// classifier: a real wire result_expired (Uncertain by child.go:271) from a
// reserved pre-admission spawn is authoritative expiry and retries; ambiguous
// non-expiry outcomes, shutdown fences and cancellations never retry.
func TestCoreRoutingShardAdmissionRetryClassification(t *testing.T) {
	t.Parallel()
	expiry := &wsholdergo.Error{Code: "result_expired", Message: "reservation expired", Uncertain: true, ChildID: "gs-expiry-1"}
	refusal := &wsholdergo.Error{Code: "draining", PreAdmission: true}
	for _, tc := range []struct {
		name     string
		err      error
		reserved bool
		want     bool
	}{
		{"nil", nil, true, false},
		{"real_wire_result_expired_uncertain_reserved", expiry, true, true},
		{"result_expired_unreserved", expiry, false, false},
		{"result_expired_pre_admission", &wsholdergo.Error{Code: "result_expired", PreAdmission: true}, true, false},
		{"outcome_unknown", &wsholdergo.Error{Code: "outcome_unknown", Uncertain: true}, true, false},
		{"disconnected", &wsholdergo.Error{Code: "disconnected", Uncertain: true}, true, false},
		{"draining_pre_admission", refusal, true, true},
		{"draining_uncertain", &wsholdergo.Error{Code: "draining", PreAdmission: true, Uncertain: true}, true, false},
		{"draining_not_pre_admission", &wsholdergo.Error{Code: "draining"}, true, false},
		{"busy_pre_admission", &wsholdergo.Error{Code: "busy", PreAdmission: true}, true, false},
		{"holder_draining", &wsholdergo.ErrHolderDraining{HolderID: "h"}, true, true},
		{"ordinary", errors.New("spawn failed"), true, false},
		{"stopping_fence", errors.Join(refusal, wsholder.ErrStopping), true, false},
		{"runner_stopping_fence", errors.Join(expiry, errRunnerStopping), true, false},
		{"canceled_fence", errors.Join(expiry, context.Canceled), true, false},
		{"deadline_fence", errors.Join(expiry, context.DeadlineExceeded), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shardAdmissionRetryable(tc.err, tc.reserved); got != tc.want {
				t.Fatalf("shardAdmissionRetryable(%v, reserved=%v) = %v, want %v", tc.err, tc.reserved, got, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"result_expired_uncertain_bounded", expiry, 3},
		{"draining_pre_admission_bounded", refusal, 3},
		{"outcome_unknown_terminal", &wsholdergo.Error{Code: "outcome_unknown", Uncertain: true}, 1},
		{"disconnected_terminal", &wsholdergo.Error{Code: "disconnected", Uncertain: true}, 1},
		{"draining_uncertain_terminal", &wsholdergo.Error{Code: "draining", PreAdmission: true, Uncertain: true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := newShardFakeHolders(t)
			host := &admissionShardHost{strictCredGenShardHost: newStrictCredGenShardHost(base)}
			host.onSpawn = func(string, int) error { return tc.err }
			table := &holderTable{}
			key := wsholder.ShardKey{Harness: BackendAgy, Slot: "classification"}
			child := &holderChild{host: host, table: table, shardKey: &key}
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if !errors.Is(err, tc.err) {
				t.Fatalf("start=%v want %v", err, tc.err)
			}
			if host.attempts != tc.want || len(base.launches()) != tc.want {
				t.Fatalf("attempts=%d launches=%d want=%d", host.attempts, len(base.launches()), tc.want)
			}
			if got := base.opCount("launch "); got != 0 {
				t.Fatalf("replacement fell back to one-shot launch: ops=%v", base.opList())
			}
			table.mu.Lock()
			bindings := len(table.procs)
			table.mu.Unlock()
			if bindings != 0 {
				t.Fatalf("rejected bindings=%d", bindings)
			}
		})
	}
}

// TestCoreRoutingUncertaintyNoReplay proves ambiguous mutation outcomes never
// replay the launch or bind a process: the failed reservation is stopped and
// the start returns the original error after one tenant attempt.
func TestCoreRoutingUncertaintyNoReplay(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"outcome_unknown", &wsholdergo.Error{Code: "outcome_unknown", Message: "reply lost", Uncertain: true, ChildID: "gs-unknown-1"}},
		{"disconnected", &wsholdergo.Error{Code: "disconnected", Message: "connection closed", Uncertain: true, ChildID: "gs-disconnected-1"}},
		{"uncertain_draining", &wsholdergo.Error{Code: "draining", PreAdmission: true, Uncertain: true}},
		{"canceled_mutation", errors.Join(&wsholdergo.Error{Code: "draining", PreAdmission: true}, context.Canceled)},
		{"deadline_mutation", errors.Join(&wsholdergo.Error{Code: "result_expired", Uncertain: true}, context.DeadlineExceeded)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := newShardFakeHolders(t)
			host := &admissionShardHost{strictCredGenShardHost: newStrictCredGenShardHost(base)}
			host.onSpawn = func(string, int) error { return tc.err }
			var expiredID string
			table := &holderTable{}
			key := wsholder.ShardKey{Harness: BackendAgy, Slot: "uncertain"}
			child := &holderChild{host: host, table: table, shardKey: &key}
			// Record the reserved tenant id from the fake launch for stop check.
			origSpawn := host.onSpawn
			host.onSpawn = func(id string, n int) error {
				expiredID = id
				return origSpawn(id, n)
			}
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if !errors.Is(err, tc.err) {
				t.Fatalf("start=%v want %v", err, tc.err)
			}
			if host.attempts != 1 || len(base.launches()) != 1 {
				t.Fatalf("attempts=%d launches=%d want 1", host.attempts, len(base.launches()))
			}
			if got := base.opCount("launch "); got != 0 {
				t.Fatalf("uncertain outcome fell back to one-shot launch: ops=%v", base.opList())
			}
			if !strings.HasPrefix(expiredID, "gs-") {
				t.Fatalf("reserved id=%q want tenant gs- id", expiredID)
			}
			if got := base.opCount("stop " + expiredID); got != 1 {
				t.Fatalf("failed reservation stop count=%d ops=%v", got, base.opList())
			}
			table.mu.Lock()
			bindings := len(table.procs)
			table.mu.Unlock()
			if bindings != 0 {
				t.Fatalf("uncertain outcome retained bindings=%d", bindings)
			}
		})
	}
}

// TestCoreRoutingAuthoritativeExpiryReplacementTenantPath covers a reserved
// tenant spawn that returns the real wire result_expired (Uncertain=true,
// PreAdmission=false). Replacement must re-enter LaunchShard tenant admission
// for a fresh gs- id at the resampled credential generation, never one-shot
// launch, and must not disturb a sibling on the previous generation.
func TestCoreRoutingAuthoritativeExpiryReplacementTenantPath(t *testing.T) {
	t.Parallel()
	slot := "core-routing-expiry"
	expired, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var host *admissionShardHost
	var expiredID string
	h, base, strict := setupAgySlotHarness(t, slot, func(opts *Options) {
		host = &admissionShardHost{strictCredGenShardHost: opts.Holders.(*strictCredGenShardHost)}
		host.onSpawn = func(id string, n int) error {
			if n != 2 {
				return nil
			}
			expiredID = id
			close(expired)
			wstestutil.WaitSignal(t, "release expired reserved spawn", release)
			return &wsholdergo.Error{Code: "result_expired", Message: "reservation expired", Uncertain: true, ChildID: id}
		}
		opts.Holders = host
	})
	t.Cleanup(unblock)

	sibling := h.lead(BackendAgy, LeadOptions{AccountSlotID: slot})
	h.send(sibling.ID, "keep sibling live")
	siblingHolder := h.holder(sibling.ID)
	settleAgyPrompt(t, h, base, sibling.ID, siblingHolder, 1)
	siblingRec := h.record(sibling.ID)

	queued := h.lead(BackendAgy, LeadOptions{AccountSlotID: slot})
	if _, err := h.runner.Send(queued.ID, "replace expired reservation"); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "reserved tenant id before expiry", expired)
	if !strings.HasPrefix(expiredID, "gs-") {
		t.Fatalf("expired reservation id=%q want tenant gs- id", expiredID)
	}
	if len(base.launches()) != 2 || base.launches()[0].key != base.launches()[1].key {
		t.Fatalf("expired reservation did not share initial generation: %+v", base.launches())
	}

	h.runner.AccountSignedIn(BackendAgy, slot)
	if gen := h.runner.slotCredGen(BackendAgy, slot); gen != 1 {
		t.Fatalf("generation=%d want 1", gen)
	}
	strict.mu.Lock()
	floor := strict.floorBySlot[[2]string{BackendAgy, slot}]
	strict.mu.Unlock()
	if floor != 1 {
		t.Fatalf("drained floor=%d want 1", floor)
	}
	unblock()

	replacement := h.holder(queued.ID)
	wstestutil.Wait(t, "replacement prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, replacement))
		return n == 1, fmt.Sprint(n)
	})
	keys := strict.launchedKeys()
	if len(keys) != 3 || keys[2].CredGen != 1 || keys[2].Slot != slot {
		t.Fatalf("replacement keys=%+v want third launch at CredGen=1 Slot=%q", keys, slot)
	}
	if len(base.launches()) != 3 || base.launches()[2].holderID != replacement {
		t.Fatalf("replacement launches=%+v replacement=%q", base.launches(), replacement)
	}
	if replacement == expiredID || replacement == siblingHolder {
		t.Fatalf("replacement=%s expired=%s sibling=%s", replacement, expiredID, siblingHolder)
	}
	if got := base.opCount("launch "); got != 0 {
		t.Fatalf("expiry replacement fell back to one-shot launch: ops=%v", base.opList())
	}
	if got := base.opCount("stop " + expiredID); got != 1 {
		t.Fatalf("expired reservation stop count=%d ops=%v", got, base.opList())
	}
	if rec := h.record(queued.ID); rec.HolderID != replacement || rec.HostPID == 0 || rec.HostPID == siblingRec.HostPID {
		t.Fatalf("replacement record=%+v sibling pid=%d", rec, siblingRec.HostPID)
	}
	h.runner.holders.mu.Lock()
	oldBinding := h.runner.holders.procs[expiredID]
	newBinding := h.runner.holders.procs[replacement]
	siblingBinding := h.runner.holders.procs[siblingHolder]
	h.runner.holders.mu.Unlock()
	if oldBinding != nil || newBinding == nil || siblingBinding == nil || newBinding == siblingBinding {
		t.Fatalf("bindings: expired=%p replacement=%p sibling=%p", oldBinding, newBinding, siblingBinding)
	}
	if rec := h.record(sibling.ID); rec.HolderID != siblingHolder || rec.HostPID != siblingRec.HostPID {
		t.Fatalf("sibling changed: %+v", rec)
	}
	if got := base.opCount("stop " + siblingHolder); got != 0 {
		t.Fatalf("sibling stopped %d times", got)
	}
	h.send(sibling.ID, "sibling continues on old generation")
	settleAgyPrompt(t, h, base, sibling.ID, siblingHolder, 2)
}

// TestCoreRoutingOptInCustomEnvAndUnsetACPDispatch covers the agy ACP shard
// dispatch boundary: an unset multiplexer setting keeps 1:1 holders, opt-in
// routes through LaunchShard, and a lead with custom environment bypasses
// shard sharing even when opt-in is enabled.
func TestCoreRoutingOptInCustomEnvAndUnsetACPDispatch(t *testing.T) {
	t.Parallel()

	t.Run("unset_acp_setting_uses_1to1", func(t *testing.T) {
		h, _, shardHost, _ := newAgyShardHarness(t, false, nil)
		lead := h.lead(BackendAgy, LeadOptions{})
		h.send(lead.ID, "unset acp")
		holder := h.holder(lead.ID)
		if strings.HasPrefix(holder, "gs-") || len(shardHost.launches()) != 0 {
			t.Fatalf("unset ACP setting used shard %q (launches=%d)", holder, len(shardHost.launches()))
		}
		if got := shardHost.opCount("launch "); got != 1 {
			t.Fatalf("LaunchWith ops = %d, want 1 (%v)", got, shardHost.opList())
		}
	})

	t.Run("opt_in_acp_setting_uses_shard", func(t *testing.T) {
		h, _, shardHost, _ := newAgyShardHarness(t, true, nil)
		lead := h.lead(BackendAgy, LeadOptions{})
		h.send(lead.ID, "opt in acp")
		holder := h.holder(lead.ID)
		if !strings.HasPrefix(holder, "gs-") || len(shardHost.launches()) != 1 {
			t.Fatalf("opt-in ACP setting holder=%q launches=%d", holder, len(shardHost.launches()))
		}
		if got := shardHost.opCount("launch "); got != 0 {
			t.Fatalf("opt-in ACP setting fell back to one-shot launch: %v", shardHost.opList())
		}
	})

	t.Run("custom_lead_env_bypasses_opt_in", func(t *testing.T) {
		backend, shardHost, table, _ := newDirectAgyShardFixture(t)
		workDir := wstestutil.CanonicalTempDir(t)
		spec := directAgyStartSpec(t, shardHost, table, workDir, true)
		spec.Holder.session.Kind = holderKindLead
		spec.Lead = &LeadSpec{Env: map[string]string{"CUSTOM_SESSION_VAR": "custom-1"}}
		proc, err := backend.Start(context.Background(), spec)
		if err != nil {
			t.Fatalf("AgyBackend.Start: %v", err)
		}
		t.Cleanup(func() { _ = proc.Close() })
		if len(shardHost.launches()) != 0 || shardHost.opCount("launch ") != 1 {
			t.Fatalf("custom env launch shard=%d one-shot=%d ops=%v", len(shardHost.launches()), shardHost.opCount("launch "), shardHost.opList())
		}
		holderID, _, held := proc.(holderProcess).HolderInfo()
		if !held || strings.HasPrefix(holderID, "gs-") {
			t.Fatalf("custom env holder=%q held=%v want 1:1 holder", holderID, held)
		}
		if got := shardHost.spawned(holderID).Env["CUSTOM_SESSION_VAR"]; got != "custom-1" {
			t.Fatalf("custom lead env lost: %q", got)
		}
	})
}
