package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func (f *piHostedFixture) configure(t *testing.T, managed bool) {
	t.Helper()
	key := wsconfig.ItemCompactionWorkerMode
	if f.lead {
		key = wsconfig.ItemCompactionLeadMode
	}
	value := wsconfig.CompactionModeNative
	if managed {
		value = wsconfig.CompactionModeWS
	}
	resolver := wsconfig.NewResolver(f.opts.Config, nil, nil, nil)
	if err := resolver.Set(key+"."+BackendPiRPC, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
}

func (f *piHostedFixture) assertOwner(t *testing.T, managed bool) {
	t.Helper()
	mode := f.runner.WorkerCompactionMode(f.id)
	if f.lead {
		mode = f.runner.LeadCompactionMode(f.id)
	}
	want := wsconfig.CompactionModeNative
	if managed {
		want = wsconfig.CompactionModeWS
	}
	var active bool
	f.c.do(func() { active = f.c.wsManagedCompaction() })
	if mode != want || f.proc.policy.managed.Load() != managed || active != managed {
		t.Fatalf("discovery=%s process managed=%v want %s", mode, f.proc.policy.managed.Load(), want)
	}
}

func (f *piHostedFixture) control(t *testing.T, n int, managed bool) string {
	t.Helper()
	var lines []string
	wstestutil.Wait(t, "Pi compaction control", func() (bool, string) {
		lines = f.holders.inputs(f.holder, "ws_compaction_policy")
		return len(lines) >= n, fmt.Sprintf("sent=%d want=%d", len(lines), n)
	})
	var req struct {
		ID                  string
		WSManagedCompaction *bool
	}
	if len(lines) != n || json.Unmarshal([]byte(lines[n-1]), &req) != nil || req.ID == "" || req.WSManagedCompaction == nil || *req.WSManagedCompaction != managed {
		t.Fatalf("unexpected control requests: %v", lines)
	}
	f.c.doT(t, func(failf func(string, ...any)) {
		if f.c.syncPiCompactionPolicy() || f.proc.policy.pending != req.ID || f.proc.policy.timer == nil {
			failf("input gate open before ack: %q", f.proc.policy.pending)
		}
	})
	return req.ID
}

func (f *piHostedFixture) replyPolicy(t *testing.T, id string, managed, auto bool, reason string) {
	t.Helper()
	command := "ws_compaction_policy"
	if pirpcIDKind(id) == "policyState" {
		command = "get_state"
	}
	f.holders.out(f.holder, fmt.Sprintf(`{"id":%q,"type":"response","command":%q,"success":%t,"error":%q,"data":{"wsManagedCompaction":%t,"autoCompactionEnabled":%t}}`, id, command, reason == "", reason, managed, auto))
	waitHolderSeqApplied(t, f.leadHarness, f.id, f.holder)
}

func TestPiRPCCompactionPolicyLaunchAck(t *testing.T) {
	for _, tc := range []struct {
		managed, ok bool
		raw         string
	}{
		{true, true, `{"wsManagedCompaction":true,"autoCompactionEnabled":false}`},
		{false, true, `{"wsManagedCompaction":false,"autoCompactionEnabled":false}`},
		{false, true, `{"wsManagedCompaction":false,"autoCompactionEnabled":true}`},
		{true, false, `{"wsManagedCompaction":true,"autoCompactionEnabled":true}`},
		{true, false, `{"wsManagedCompaction":false,"autoCompactionEnabled":false}`},
		{false, false, `{"wsManagedCompaction":false}`},
		{false, false, `{"autoCompactionEnabled":true}`},
	} {
		var policy piCompactionPolicy
		if err := policy.open(json.RawMessage(tc.raw), tc.managed); (err == nil) != tc.ok || policy.managed.Load() != (tc.ok && tc.managed) {
			t.Errorf("managed=%v raw=%s err=%v", tc.managed, tc.raw, err)
		}
	}
}

func TestPiRPCCompactionPolicyLiveRoles(t *testing.T) {
	for _, role := range []string{"lead", "worker"} {
		for _, initial := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/managed=%v", role, initial), func(t *testing.T) {
				f := newPiHostedFixture(t, role == "lead", initial, false)
				f.assertOwner(t, initial)
				f.configure(t, !initial)
				f.c.doT(t, func(failf func(string, ...any)) {
					f.c.syncPiCompactionPolicy()
					if !f.c.turn || f.proc.policy.pending != "" {
						failf("ownership changed before the initial turn drained")
					}
				})
				f.finishTurn(t)
				id := f.control(t, 1, !initial)
				f.assertOwner(t, initial)
				if got := f.runner.Compact(f.record(f.id).WSKey, "", nil); got.Status != "error" || !strings.Contains(got.Reason, "policy") {
					t.Fatalf("compaction passed a pending ownership change: %+v", got)
				}
				f.send(f.id, "wait for acknowledgement")
				if n := len(f.holders.inputs(f.holder, "prompt")); n != 1 {
					t.Fatalf("admitted prompt while policy pending: %d", n)
				}
				f.replyPolicy(t, id, !initial, initial, "")
				f.assertOwner(t, !initial)
				if n := len(f.holders.inputs(f.holder, "prompt")); n != 2 {
					t.Fatalf("held prompt count after ack=%d", n)
				}
				f.finishTurn(t)
				f.configure(t, initial)
				id = f.control(t, 2, initial)
				f.assertOwner(t, !initial)
				// A disk preference may disable compaction in native mode as well.
				f.replyPolicy(t, id, initial, false, "")
				f.assertOwner(t, initial)
				if st := f.state(f.id); st.Compactions != 0 || st.Error != "" || st.Compacting {
					t.Fatalf("spurious compaction=%d error=%q", st.Compactions, st.Error)
				}
			})
		}
	}
}

func TestPiRPCCompactionPolicyActiveNativeDrain(t *testing.T) {
	f := newPiHostedFixture(t, true, false, false)
	f.finishTurn(t)
	f.holders.out(f.holder, `{"type":"compaction_start","reason":"threshold"}`)
	waitHolderSeqApplied(t, f.leadHarness, f.id, f.holder)
	f.configure(t, true)
	f.c.doT(t, func(failf func(string, ...any)) {
		f.c.syncPiCompactionPolicy()
		if !f.c.compacting || f.proc.policy.pending != "" {
			failf("control crossed active native compaction")
		}
	})
	f.assertOwner(t, false)
	f.holders.out(f.holder, `{"type":"compaction_end","reason":"threshold","aborted":false}`)
	id := f.control(t, 1, true)
	f.assertOwner(t, false)
	f.replyPolicy(t, id, true, false, "")
	f.assertOwner(t, true)
	if st := f.state(f.id); st.Compactions != 1 || st.Compacting || f.record(f.id).HolderID != f.holder || f.record(f.id).PendingCompaction != nil {
		t.Fatalf("native drain caused another rotation, compactions=%d", st.Compactions)
	}
}

func TestPiRPCCompactionPolicyFailures(t *testing.T) {
	f := newPiHostedFixture(t, true, true, false)
	f.finishTurn(t)
	f.configure(t, false)
	id := f.control(t, 1, false)
	f.replyPolicy(t, id, true, false, "Cannot reload Pi settings")
	f.assertOwner(t, true)
	if !strings.Contains(f.state(f.id).Error, "Cannot reload Pi settings") {
		t.Fatal("host refusal was not surfaced")
	}
	f.c.doT(t, func(failf func(string, ...any)) {
		if !f.c.syncPiCompactionPolicy() || f.proc.policy.pending != "" {
			failf("refused control retried without a config change")
		}
	})
	NotifyCompactionConfigChanged()
	id = f.control(t, 2, false)
	f.replyPolicy(t, id, true, false, "Pi session is busy")
	f.assertOwner(t, true)
	f.c.doT(t, func(failf func(string, ...any)) {
		// Expire the scheduled retry on the loop. It may already have fired
		// on a loaded runner, in which case the next control is pending.
		if f.proc.policy.pending == "" {
			if f.proc.policy.timer == nil || f.c.syncPiCompactionPolicy() {
				failf("busy reply released input")
				return
			}
			f.c.piPolicyTimedOut()
		}
	})
	retry := f.control(t, 3, false)
	if retry == id {
		t.Fatal("retried with stale correlation ID")
	}
	f.replyPolicy(t, retry, false, true, "")
	f.assertOwner(t, false)
}

func TestPiRPCCompactionPolicyTimeoutReadback(t *testing.T) {
	f := newPiHostedFixture(t, true, false, false)
	f.finishTurn(t)
	f.configure(t, true)
	id := f.control(t, 1, true)
	var verify string
	f.c.doT(t, func(failf func(string, ...any)) {
		f.c.piPolicyTimedOut()
		verify = f.proc.policy.pending
		if pirpcIDKind(verify) != "policyState" || f.c.syncPiCompactionPolicy() {
			failf("unconfirmed control did not hold input for readback")
		}
	})
	f.replyPolicy(t, id, true, false, "")
	f.assertOwner(t, false)
	f.c.doT(t, func(failf func(string, ...any)) {
		f.c.piPolicyTimedOut()
		if f.proc.policy.pending != verify || f.proc.policy.timer != nil || f.c.syncPiCompactionPolicy() {
			failf("verification timeout released admission")
		}
	})
	f.send(f.id, "held during readback")
	if len(f.holders.inputs(f.holder, "prompt")) != 1 {
		t.Fatal("prompt admitted under unknown policy")
	}
	NotifyCompactionConfigChanged()
	var fresh string
	f.c.doT(t, func(failf func(string, ...any)) {
		if f.c.syncPiCompactionPolicy() {
			failf("config change skipped readback")
		}
		fresh = f.proc.policy.pending
	})
	if fresh == verify || pirpcIDKind(fresh) != "policyState" || len(f.holders.inputs(f.holder, "ws_compaction_policy")) != 1 {
		t.Fatal("expected a fresh observation without repeating the mutation")
	}
	f.replyPolicy(t, fresh, true, false, "")
	f.assertOwner(t, true)
	if len(f.holders.inputs(f.holder, "prompt")) != 2 {
		t.Fatal("confirmed policy did not release prompt")
	}
}

func TestPiRPCManagedCompactionSingleRotation(t *testing.T) {
	f := newPiCompactCut(t, "synchronous")
	if !f.pi.managedCompaction(f.old) || len(f.holders.inputs(f.old, "compact")) != 0 {
		t.Fatal("initial worker did not use managed rotation")
	}
	f.settle(f.old, "This operation was aborted")
	wstestutil.Wait(t, "managed worker successor", func() (bool, string) { n := f.prompts.Load(); return n >= 2, fmt.Sprintf("prompts=%d", n) })
	f.checkContinuation(t, "worker task")
	f.pi.mu.Lock()
	launches := len(f.pi.opened)
	f.pi.mu.Unlock()
	if launches != 2 || !f.pi.managedCompaction(f.record(f.id).HolderID) || f.state(f.id).Compactions != 1 {
		t.Fatalf("launches=%d compactions=%d", launches, f.state(f.id).Compactions)
	}
}
