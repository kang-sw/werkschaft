package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func prepareGateRig(t *testing.T, mode string, confirmed bool) *prepareRig {
	t.Helper()
	r := newPrepareRig(t)
	enableCatalogMode(t, r.s, r.key)
	setPrepareMode(t, r.s, r.key, mode, wsconfig.ScopeGlobal)
	r.s.prepareMode(r.key)
	r.s.prepareMode("")
	r.s.descriptor.callFallback = true
	if _, _, err := r.s.sessions.resetPrepareLedger(r.key, "", confirmed); err != nil {
		t.Fatal(err)
	}
	return r
}

func prepareGateCall(s *Server, key, name string, args map[string]any) response {
	if args == nil {
		args = map[string]any{}
	}
	if key != "" {
		args["session_key"] = key
	}
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), name, args, nil))
}

func assertPrepareNoTodos(t *testing.T, r *prepareRig) {
	t.Helper()
	rec, err := r.s.sessions.readStateWithError(r.key, partTodos)
	if err != nil || len(rec.Todos) != 0 {
		t.Fatalf("blocked call mutated todos: %+v, %v", rec.Todos, err)
	}
	if r.s.live.existing(r.key) != nil {
		t.Fatal("blocked call registered dashboard state")
	}
}

func TestPrepareProgressiveUnlock(t *testing.T) {
	t.Run("direct-call-preflight-and-dynamic", func(t *testing.T) {
		r := prepareGateRig(t, PrepareModeEnforce, true)
		args := map[string]any{"key": "blocked", "title": "must not run"}
		direct := prepareGateCall(r.s, r.key, "todo.add", args)
		if !responseIsError(direct) || !strings.Contains(doResponseText(direct), "prepare_locked: todo.add") {
			t.Fatal(doResponseText(direct))
		}
		assertPrepareNoTodos(t, r)
		call := prepareGateCall(r.s, r.key, "call", map[string]any{"tool": "todo.add", "arguments": map[string]any{"key": "call", "title": "must not run"}})
		if !responseIsError(call) || !strings.Contains(doResponseText(call), "prepare_locked: todo.add") {
			t.Fatal(doResponseText(call))
		}
		assertPrepareNoTodos(t, r)
		literal := runDo(t, r.s, r.key, `ws.todo.add({key:"first",title:"must not run"}); ws.todo.list();`)
		if !responseIsError(literal) || !literal.prepareRefusal || !strings.Contains(doResponseText(literal), "trace (0 calls,") {
			t.Fatal(doResponseText(literal))
		}
		assertPrepareNoTodos(t, r)
		r.selector(prepareReplies(`{"intent_status":"ALLOW","rule_ids":[],"step_bundle_ids":[],"unlock_tools":["todo.add"],"situational_note":""}`))
		got := r.call(t, map[string]any{"intent": "add a todo"})
		expectPrepareIDs(t, "unlock", got.UnlockedTools, "todo.add")
		other, err := r.s.sessions.mint(r.s.root, roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.s.sessions.resetPrepareLedger(other, "", true); err != nil {
			t.Fatal(err)
		}
		dynamic := runDo(t, r.s, r.key, fmt.Sprintf(`const args={session_key:%q,key:"dynamic",title:"must not run"}; ws.todo.add(args);`, other))
		if !responseIsError(dynamic) || !dynamic.prepareRefusal || !strings.Contains(doResponseText(dynamic), "prepare_locked") ||
			!strings.Contains(doResponseText(dynamic), "trace (1 calls,") {
			t.Fatal(doResponseText(dynamic))
		}
		rec, err := r.s.sessions.readStateWithError(other, partTodos)
		if err != nil || len(rec.Todos) != 0 {
			t.Fatalf("runtime refusal mutated target: %+v %v", rec.Todos, err)
		}
		assertPrepareNoTodos(t, r)
		allowed := prepareGateCall(r.s, r.key, "todo.add", map[string]any{"key": "allowed", "title": "now allowed"})
		if responseIsError(allowed) {
			t.Fatal(doResponseText(allowed))
		}
		rec, err = r.s.sessions.readStateWithError(r.key, partTodos)
		if err != nil || len(rec.Todos) != 1 || rec.Todos[0].Key != "allowed" {
			t.Fatalf("unlocked handler did not run: %+v %v", rec.Todos, err)
		}
	})

	for _, mode := range []string{PrepareModeWarn, PrepareModeEnforce} {
		t.Run(mode+"-json-warning-and-grace", func(t *testing.T) {
			r := prepareGateRig(t, mode, false)
			resp := prepareGateCall(r.s, r.key, "config.get", map[string]any{"key": "prepare.mode", "format": "json"})
			if responseIsError(resp) {
				t.Fatal(doResponseText(resp))
			}
			blocks := doContentBlocks(resp.Result.(map[string]any)["content"])
			if len(blocks) != 2 || !json.Valid([]byte(blocks[0].Text)) || !strings.Contains(blocks[1].Text, "prepare_warning:") {
				t.Fatalf("JSON warning blocks: %+v", blocks)
			}
			preflight := r.s.preDispatchCheck(context.Background(), doRequest(json.RawMessage("2"), "config.get", map[string]any{"session_key": r.key, "key": "prepare.mode"}, nil))
			if responseIsError(preflight) || preflight.prepareWarning != "" || strings.Contains(doResponseText(preflight), "prepare_warning:") {
				t.Fatalf("preflight warned: %+v", preflight)
			}
			resp = runDo(t, r.s, r.key, `const a = ws.config.get({key:"prepare.mode"}); const b = ws.config.get({key:"prepare.mode"}); return [a.value,b.value];`)
			if responseIsError(resp) {
				t.Fatal(doResponseText(resp))
			}
			blocks = doContentBlocks(resp.Result.(map[string]any)["content"])
			if len(blocks) != 2 || strings.Count(blocks[1].Text, "prepare_warning:") != 1 || !strings.HasPrefix(blocks[0].Text, fmt.Sprintf("[%q,%q]", mode, mode)) {
				t.Fatalf("inner values or outer warning changed: %+v", blocks)
			}
		})
	}

	t.Run("unknown-key-and-bootstrap", func(t *testing.T) {
		r := prepareGateRig(t, PrepareModeEnforce, true)
		for _, key := range []string{"", "missing-session-key"} {
			resp := prepareGateCall(r.s, key, "todo.list", nil)
			if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "prepare_identity_required:") || strings.Contains(doResponseText(resp), "prepare_locked:") {
				t.Fatalf("key %q: %s", key, doResponseText(resp))
			}
		}
		reserved := prepareGateCall(r.s, "router_untrusted-key", "todo.list", nil)
		if !responseIsError(reserved) || !strings.Contains(doResponseText(reserved), "exploration keys are private") {
			t.Fatalf("reserved key bypassed native privacy rule: %s", doResponseText(reserved))
		}
		resp := runDo(t, r.s, "", `return ws.runtime.read({format:"json"});`)
		if responseIsError(resp) || strings.Contains(doResponseText(resp), "prepare_warning:") {
			t.Fatal(doResponseText(resp))
		}
		for _, name := range []string{bootstrapToolName, "workflow_manual", "workflow_state", prepareTool, "do", "call"} {
			entry, _ := r.s.lookupSession(r.key)
			refusal, _ := r.s.prepareGate(name, map[string]any{}, "", entry, false, dispatchOptions{})
			if refusal != "" {
				t.Fatalf("bootstrap %s: %s", name, refusal)
			}
		}
	})

	t.Run("corrupt-ledger-and-live-eligibility", func(t *testing.T) {
		r := prepareGateRig(t, PrepareModeEnforce, true)
		sessionTestExec(t, r.s.sessions, r.key, `UPDATE sessions SET prepare_state = ? WHERE key = ?`, []byte("{bad"), r.key)
		resp := prepareGateCall(r.s, r.key, "todo.add", map[string]any{"key": "blocked", "title": "never"})
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "prepare_ledger_unavailable:") || strings.Contains(doResponseText(resp), "prepare_locked:") {
			t.Fatal(doResponseText(resp))
		}
		assertPrepareNoTodos(t, r)
		entry, found := r.s.lookupSession(r.key)
		for _, name := range []string{prepareTool, "workflow_manual"} {
			if refusal, _ := r.s.prepareGate(name, nil, r.key, entry, found, dispatchOptions{}); refusal != "" {
				t.Fatal(refusal)
			}
		}
		refusal, _ := r.s.prepareGate(computerUseTool, nil, r.key, entry, found, dispatchOptions{})
		if !strings.Contains(refusal, "prepare_ineligible:") || strings.Contains(refusal, "prepare_locked:") {
			t.Fatal(refusal)
		}
	})
}

func TestPrepareGateAdapterShapes(t *testing.T) {
	r := prepareGateRig(t, PrepareModeEnforce, true)
	entry, found := r.s.lookupSession(r.key)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"todo.list", map[string]any{"mode": "full"}},
		{"agenda.list", map[string]any{}},
		{"config.get", map[string]any{"key": "claude.status_band_enabled", "format": "json", "session_key": r.key}},
		{"playbook.read", map[string]any{"name": "lead-workflow-manual"}},
		{dashboardIntakeTool, map[string]any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refusal, _ := r.s.prepareGate(tc.name, tc.args, r.key, entry, found, dispatchOptions{})
			if refusal != "" {
				t.Fatalf("direct adapter read refused: %s", refusal)
			}
			for _, opts := range []dispatchOptions{{doInner: true}, {callInner: true}} {
				refusal, _ := r.s.prepareGate(tc.name, tc.args, r.key, entry, found, opts)
				if refusal == "" {
					t.Fatalf("model inner read bypassed lock: %+v", opts)
				}
			}
		})
	}
	if prepareAdapterExempt("todo.list", map[string]any{"mode": "full", "key": "filtered"}, dispatchOptions{}) ||
		prepareAdapterExempt("config.get", map[string]any{"session_key": r.key, "key": "workflow.lang", "format": "json"}, dispatchOptions{}) {
		t.Fatal("adapter exemption broadened")
	}
}

func TestPrepareGateReportingMailboxDisabled(t *testing.T) {
	r := prepareGateRig(t, PrepareModeEnforce, true)
	tree := buildTestRsrcTree(t, map[string]string{
		"enabled/enabled.md":   "---\nrole: worker\n---\nreport",
		"disabled/disabled.md": "---\nrole: worker\nmailbox: false\n---\nno report",
	})
	useResourceFixture(t, tree)
	for _, marker := range []string{"playbook", "sublead"} {
		for _, enabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%t", marker, enabled), func(t *testing.T) {
				key, err := r.s.sessions.mint(r.s.root, roleLeaf, r.key)
				if err != nil {
					t.Fatal(err)
				}
				stem := "disabled"
				if enabled {
					stem = "enabled"
				}
				write := r.s.sessions.writePlaybookMarker
				if marker == "sublead" {
					write = r.s.sessions.writeSubleadMarker
				}
				if err := write(key, stem); err != nil {
					t.Fatal(err)
				}
				entry, found := r.s.lookupSession(key)
				snapshot := r.s.livePrepareEligibilitySnapshot(key, entry, found)
				if got := r.s.prepareReportingExempt(snapshot); got != enabled {
					t.Fatalf("native reporting=%v want=%v", got, enabled)
				}
				r.records.Set(wsagent.Record{WSKey: key, ReplyID: wsmailbox.ReplyID(key), Playbook: stem,
					Parent:             &wsagent.ParentRef{ReplyID: wsmailbox.ReplyID(r.key)},
					ResolvedDefinition: &wsagent.Profile{WSTools: []string{"mailbox.send"}}})
				if got := r.s.prepareReportingExempt(snapshot); got != enabled {
					t.Fatalf("runner reporting=%v want=%v", got, enabled)
				}
			})
		}
	}
}
