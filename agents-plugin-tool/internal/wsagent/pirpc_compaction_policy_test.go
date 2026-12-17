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

func (f *piHostedFixture) simulateReattach(t *testing.T) {
	t.Helper()
	f.c.doT(t, func(failf func(string, ...any)) {
		s := &f.proc.policy
		s.managed.Store(false)
		s.legacy = false
		s.checked = false
		s.gen, s.target = 0, false
		s.pending, s.probeGen = "", 0
		s.timer = nil
	})
}

func (f *piHostedFixture) gateReattachProbes(t *testing.T) {
	t.Helper()
	prev := f.holders.onInput
	if prev == nil {
		t.Fatal("hosted fixture has no input handler")
	}
	f.holders.onInput = func(holder string, data []byte, eof bool) {
		var req struct{ ID, Type string }
		if json.Unmarshal(data, &req) == nil && req.Type == "get_state" && pirpcIDKind(req.ID) == "reattachState" {
			return
		}
		prev(holder, data, eof)
	}
}

func (f *piHostedFixture) reattachProbeIDs() []string {
	var ids []string
	for _, line := range f.holders.inputs(f.holder, "get_state") {
		var req struct{ ID string }
		if json.Unmarshal([]byte(line), &req) == nil && pirpcIDKind(req.ID) == "reattachState" {
			ids = append(ids, req.ID)
		}
	}
	return ids
}

func (f *piHostedFixture) probeReattachPolicy(t *testing.T) string {
	t.Helper()
	var id string
	f.c.doT(t, func(failf func(string, ...any)) {
		f.proc.probeCompactionPolicy("reattachState")
		id = f.proc.policy.pending
		if pirpcIDKind(id) != "reattachState" || f.proc.policy.timer == nil {
			failf("reattach probe not armed: id=%q timer=%v", id, f.proc.policy.timer != nil)
		}
	})
	wstestutil.Wait(t, "reattach policy probe written", func() (bool, string) {
		for _, got := range f.reattachProbeIDs() {
			if got == id {
				return true, "waiting for " + id
			}
		}
		return false, "probe " + id + " not written"
	})
	return id
}

func (f *piHostedFixture) outPolicyReply(t *testing.T, line string) {
	t.Helper()
	f.holders.out(f.holder, line)
	waitHolderSeqApplied(t, f.leadHarness, f.id, f.holder)
	f.quiesce(f.id)
}

func modernReattachReply(id string, managed, auto bool) string {
	return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":true,"data":{"wsManagedCompaction":%t,"autoCompactionEnabled":%t}}`, id, managed, auto)
}

func legacyReattachReply(id string, auto bool) string {
	return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":true,"data":{"autoCompactionEnabled":%t}}`, id, auto)
}

func TestPiRPCCompactionPolicyReattachTimeoutLateReply(t *testing.T) {
	for _, managed := range []bool{true, false} {
		t.Run(fmt.Sprintf("managed=%v", managed), func(t *testing.T) {
			f := newPiHostedFixture(t, true, managed, false)
			f.finishTurn(t)
			f.simulateReattach(t)
			f.gateReattachProbes(t)
			id := f.probeReattachPolicy(t)
			f.send(f.id, "queued during reattach timeout")
			if n := len(f.holders.inputs(f.holder, "prompt")); n != 1 {
				t.Fatalf("pending reattach probe admitted prompt: %d", n)
			}
			f.c.doT(t, func(failf func(string, ...any)) {
				f.c.piPolicyTimedOut()
				s := &f.proc.policy
				if s.pending != id || s.timer != nil || s.legacy {
					failf("reattach timeout dropped correlation or inferred legacy: pending=%q timer=%v legacy=%v", s.pending, s.timer != nil, s.legacy)
				}
				if f.c.syncPiCompactionPolicy() {
					failf("reattach timeout opened admission")
				}
			})
			if n := len(f.holders.inputs(f.holder, "prompt")); n != 1 {
				t.Fatalf("timed-out reattach probe admitted prompt: %d", n)
			}
			f.outPolicyReply(t, modernReattachReply(id, managed, !managed))
			wstestutil.Wait(t, "held prompt admitted after delayed reattach reply", func() (bool, string) {
				n := len(f.holders.inputs(f.holder, "prompt"))
				return n == 2, fmt.Sprintf("prompts=%d want=2", n)
			})
			f.c.doT(t, func(failf func(string, ...any)) {
				s := &f.proc.policy
				if s.pending != "" || s.timer != nil || s.legacy {
					failf("late reattach reply did not settle policy: pending=%q timer=%v legacy=%v", s.pending, s.timer != nil, s.legacy)
				}
			})
			f.assertOwner(t, managed)
		})
	}
}

func TestPiRPCCompactionPolicyReattachAmbiguousHolds(t *testing.T) {
	for _, tc := range []struct {
		name string
		line func(string) string
	}{
		{"failed", func(id string) string {
			return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":false,"error":"failed","data":{"autoCompactionEnabled":true}}`, id)
		}},
		{"wrong-command", func(id string) string {
			return fmt.Sprintf(`{"id":%q,"type":"response","command":"other","success":true,"data":{"autoCompactionEnabled":true}}`, id)
		}},
		{"malformed-data", func(id string) string {
			return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":true,"data":"not-an-object"}`, id)
		}},
		{"invalid-both-enabled", func(id string) string {
			return modernReattachReply(id, true, true)
		}},
		{"explicit-null-managed", func(id string) string {
			return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":true,"data":{"wsManagedCompaction":null,"autoCompactionEnabled":true}}`, id)
		}},
		{"explicit-null-auto", func(id string) string {
			return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":true,"data":{"wsManagedCompaction":false,"autoCompactionEnabled":null}}`, id)
		}},
		{"explicit-null-legacy-auto", func(id string) string {
			return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":true,"data":{"autoCompactionEnabled":null}}`, id)
		}},
		{"missing-auto", func(id string) string {
			return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":true,"data":{"wsManagedCompaction":false}}`, id)
		}},
		{"missing-both", func(id string) string {
			return fmt.Sprintf(`{"id":%q,"type":"response","command":"get_state","success":true,"data":{}}`, id)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPiHostedFixture(t, true, true, false)
			f.finishTurn(t)
			f.simulateReattach(t)
			f.gateReattachProbes(t)
			id := f.probeReattachPolicy(t)
			f.send(f.id, "held during ambiguous reattach reply")
			f.outPolicyReply(t, tc.line(id))
			f.c.doT(t, func(failf func(string, ...any)) {
				s := &f.proc.policy
				if s.legacy {
					failf("ambiguous reattach reply inferred legacy")
				}
				if s.pending != id || s.timer != nil {
					failf("ambiguous reattach reply dropped correlation: pending=%q timer=%v", s.pending, s.timer != nil)
				}
				if f.c.syncPiCompactionPolicy() {
					failf("ambiguous reattach reply opened admission")
				}
				if ids := f.reattachProbeIDs(); len(ids) != 1 || ids[0] != id {
					failf("ambiguous reattach reply retried without a config change: %v", ids)
				}
			})
			if n := len(f.holders.inputs(f.holder, "prompt")); n != 1 {
				t.Fatalf("ambiguous reattach reply admitted prompt: %d", n)
			}
			if !strings.Contains(f.state(f.id).Error, "policy") {
				t.Fatalf("ambiguous reattach failure not surfaced: %q", f.state(f.id).Error)
			}
			f.outPolicyReply(t, modernReattachReply(id, true, false))
			wstestutil.Wait(t, "delayed reattach success admitted held prompt", func() (bool, string) {
				n := len(f.holders.inputs(f.holder, "prompt"))
				return n == 2, fmt.Sprintf("prompts=%d want=2", n)
			})
			f.assertOwner(t, true)
		})
	}
}

func TestPiRPCCompactionPolicyLegacyReattachConfirmation(t *testing.T) {
	t.Run("direct", func(t *testing.T) {
		f := newPiHostedFixture(t, true, false, false)
		f.finishTurn(t)
		f.simulateReattach(t)
		f.gateReattachProbes(t)
		id := f.probeReattachPolicy(t)
		f.send(f.id, "queued for legacy reattach")
		f.outPolicyReply(t, legacyReattachReply(id, true))
		wstestutil.Wait(t, "legacy reattach admitted held prompt", func() (bool, string) {
			n := len(f.holders.inputs(f.holder, "prompt"))
			return n == 2, fmt.Sprintf("prompts=%d want=2", n)
		})
		f.c.doT(t, func(failf func(string, ...any)) {
			s := &f.proc.policy
			if !s.legacy || s.pending != "" || s.timer != nil || !f.c.syncPiCompactionPolicy() {
				failf("legacy confirmation did not settle native ownership: legacy=%v pending=%q timer=%v", s.legacy, s.pending, s.timer != nil)
			}
		})
		if n := len(f.holders.inputs(f.holder, "ws_compaction_policy")); n != 0 {
			t.Fatalf("legacy host received policy mutation: %d", n)
		}
		f.assertOwner(t, false)
	})
	t.Run("retry-preserves-kind", func(t *testing.T) {
		f := newPiHostedFixture(t, true, false, false)
		f.finishTurn(t)
		f.simulateReattach(t)
		f.gateReattachProbes(t)
		id := f.probeReattachPolicy(t)
		f.send(f.id, "queued across legacy retry")
		f.c.doT(t, func(failf func(string, ...any)) {
			f.c.piPolicyTimedOut()
			s := &f.proc.policy
			if s.pending != id || s.legacy || f.c.syncPiCompactionPolicy() {
				failf("reattach timeout did not hold for retry: pending=%q legacy=%v", s.pending, s.legacy)
			}
		})
		NotifyCompactionConfigChanged()
		var fresh string
		f.c.doT(t, func(failf func(string, ...any)) {
			if f.c.syncPiCompactionPolicy() {
				failf("config-change retry opened admission")
			}
			fresh = f.proc.policy.pending
			if fresh == id || pirpcIDKind(fresh) != "reattachState" || f.proc.policy.timer == nil {
				failf("config-change retry did not preserve reattach probe kind: id=%q kind=%q", fresh, pirpcIDKind(fresh))
			}
		})
		wstestutil.Wait(t, "legacy retry reattach probe written", func() (bool, string) {
			ids := f.reattachProbeIDs()
			return len(ids) == 2 && ids[0] == id && ids[1] == fresh, fmt.Sprintf("probes=%v want %s,%s", ids, id, fresh)
		})
		f.outPolicyReply(t, legacyReattachReply(fresh, true))
		wstestutil.Wait(t, "legacy retry admitted held prompt", func() (bool, string) {
			n := len(f.holders.inputs(f.holder, "prompt"))
			return n == 2, fmt.Sprintf("prompts=%d want=2", n)
		})
		f.c.doT(t, func(failf func(string, ...any)) {
			s := &f.proc.policy
			if !s.legacy || s.pending != "" || s.timer != nil || !f.c.syncPiCompactionPolicy() {
				failf("legacy retry confirmation did not settle native ownership: legacy=%v pending=%q timer=%v", s.legacy, s.pending, s.timer != nil)
			}
		})
		if n := len(f.holders.inputs(f.holder, "ws_compaction_policy")); n != 0 {
			t.Fatalf("retried legacy host received policy mutation: %d", n)
		}
		f.assertOwner(t, false)
	})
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
