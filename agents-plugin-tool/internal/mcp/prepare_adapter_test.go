package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestPrepareAdapterAndBootstrapExternalLead(t *testing.T) {
	r := prepareGateRig(t, PrepareModeEnforce, true)
	decodeValue := func(resp response, dst any) {
		t.Helper()
		blocks := prepareIntegrationBlocks(t, resp)
		if len(blocks) == 0 || blocks[0].Type != "text" {
			t.Fatalf("missing ws/do value block: %+v", blocks)
		}
		// Surface-refresh notices may follow the returned JSON value. Decode
		// that value independently from the outer MCP presentation text.
		if err := json.NewDecoder(strings.NewReader(blocks[0].Text)).Decode(dst); err != nil {
			t.Fatalf("decode ws/do value: %v: %s", err, blocks[0].Text)
		}
	}
	manual := runDo(t, r.s, "", fmt.Sprintf(`const body=ws.workflow_manual({session_key:%q,root:%q}); const start=body.indexOf("## Session Key"); if(start<0) throw new Error("missing minted key section"); return body.slice(start,start+96);`, freshBootstrapKey, r.s.root))
	var manualValue string
	decodeValue(manual, &manualValue)
	key := extractMintedSessionKey(t, manualValue)
	if key == r.key {
		t.Fatal("fresh bootstrap reused an unrelated identity")
	}
	assertPrepareConfirmed(t, r.s.sessions, key, true, true)
	requirePrepareRefusal(t, prepareGateCall(r.s, key, "todo.add", map[string]any{"key": "first", "title": "not yet"}), "prepare_locked: todo.add")
	r.selector(prepareReplies(`{"intent_status":"ALLOW","rule_ids":[],"step_bundle_ids":[],"unlock_tools":["todo.add"],"situational_note":""}`))
	// prepare has no format argument: invokeDoTool leaves its JSON text as
	// a JS string, so parse it before selecting the small response fields.
	var prepared map[string]any
	decodeValue(runDo(t, r.s, key, `const p=JSON.parse(ws.prepare({intent:"add a todo"})); return {intent_status:p.intent_status,unlocked_tools:p.unlocked_tools};`), &prepared)
	if prepared["intent_status"] != PrepareIntentAllow || fmt.Sprint(prepared["unlocked_tools"]) != "[todo.add]" {
		t.Fatalf("bootstrap unlocks: %+v", prepared)
	}
	resp := runDo(t, r.s, key, `return ws.todo.add({key:"first",title:"prepared"});`)
	if responseIsError(resp) || strings.Contains(doResponseText(resp), "prepare_warning:") {
		t.Fatal(doResponseText(resp))
	}
	rec, err := r.s.sessions.readStateWithError(key, partTodos)
	if err != nil || len(rec.Todos) != 1 || rec.Todos[0].Key != "first" {
		t.Fatalf("post-bootstrap mutation=%+v, %v", rec.Todos, err)
	}
}

func TestPrepareAdapterAndBootstrapDirectAudit(t *testing.T) {
	// Audited Claude preload/status-band shapes; aliases go through the same
	// canonical dispatch path. Codex and Pi have no additional self-call shapes.
	for _, tc := range []struct {
		name, backend string
		args          map[string]any
	}{
		{"todo.list", wsagent.BackendClaude, map[string]any{"mode": "full"}},
		{"agenda.list", wsagent.BackendClaude, map[string]any{}},
		{"config.get", wsagent.BackendClaude, map[string]any{"key": "claude.status_band_enabled", "format": "json"}},
		{"playbook.read", wsagent.BackendClaude, map[string]any{"name": "lead-workflow-manual"}},
		{"todo.list", wsagent.BackendAgy, map[string]any{"mode": "full"}},
	} {
		t.Run(tc.backend+"/"+tc.name, func(t *testing.T) {
			s, f := hostedBackendConnection(t, tc.backend, descriptorRegistrations())
			bindPrepareTestCapabilities(t, s, f.hosted)
			enableCatalogMode(t, s, f.hosted)
			setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeGlobal)
			if _, _, err := s.sessions.resetPrepareLedger(f.hosted, "", true); err != nil {
				t.Fatal(err)
			}
			args := func() map[string]any {
				out := map[string]any{}
				for k, v := range tc.args {
					out[k] = v
				}
				return out
			}
			// Try inner calls first: a direct deterministic read must not be
			// required to initialize the exemption or accidentally unlock it.
			requirePrepareRefusal(t, runDo(t, s, f.hosted, fmt.Sprintf("return ws.%s(%s);", tc.name, mustMarshalJSON(t, args()))), "prepare_locked: "+tc.name)
			s.descriptor.callFallback = true
			requirePrepareRefusal(t, prepareGateCall(s, f.hosted, "call", map[string]any{"tool": tc.name, "arguments": args()}), "prepare_locked: "+tc.name)
			name := s.connectionDescriptor().aliases.advertised(tc.name)
			blocks := prepareIntegrationBlocks(t, prepareGateCall(s, f.hosted, name, args()))
			for _, block := range blocks {
				if strings.Contains(block.Text, "prepare_warning:") {
					t.Fatalf("adapter read warned: %+v", blocks)
				}
			}
			ledger := mustPrepareLedger(t, s.sessions, f.hosted)
			if len(ledger.UnlockedTools) != 0 {
				t.Fatalf("adapter call unlocked tools: %q", ledger.UnlockedTools)
			}
		})
	}
}

func TestPrepareAdapterAndBootstrapNarrowShapes(t *testing.T) {
	r := prepareGateRig(t, PrepareModeEnforce, true)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"todo.list", map[string]any{}},
		{"todo.list", map[string]any{"mode": "summary"}},
		{"todo.list", map[string]any{"mode": "full", "key": "filter"}},
		{"agenda.list", map[string]any{"key": "filter"}},
		{"config.get", map[string]any{"key": "workflow.lang", "format": "json"}},
		{"config.get", map[string]any{"key": "claude.status_band_enabled", "format": "text"}},
		{"config.get", map[string]any{"key": "claude.status_band_enabled", "format": "json", "keys": []string{"workflow.lang"}}},
		{"playbook.read", map[string]any{"name": "lead-workflow-manual", "harness": "claude"}},
	} {
		t.Run(tc.name+"/"+mustMarshalJSON(t, tc.args), func(t *testing.T) {
			requirePrepareRefusal(t, prepareGateCall(r.s, r.key, tc.name, tc.args), "prepare_locked: "+tc.name)
		})
	}
	// Native config preloads omit a key. They remain deterministic reads.
	if resp := prepareGateCall(r.s, "", "config.get", map[string]any{"key": "workflow.lang", "format": "json"}); responseIsError(resp) || strings.Contains(doResponseText(resp), "prepare_warning:") {
		t.Fatal(doResponseText(resp))
	}
	// Preparation refusal precedes hidden-tool hints and handler schema help.
	for _, name := range []string{"doc", "todo.add"} {
		resp := prepareGateCall(r.s, r.key, name, nil)
		requirePrepareRefusal(t, resp, "prepare_locked: "+name)
		if strings.Contains(doResponseText(resp), "input_schema") || strings.Contains(doResponseText(resp), "required argument") {
			t.Fatal(doResponseText(resp))
		}
	}
	assertPrepareNoTodos(t, r)
}

func TestPrepareAdapterAndBootstrapReporting(t *testing.T) {
	for _, kind := range []string{"session-parent", "runner-parent", "parentless", "missing-parent", "mailbox-disabled", "runner-mailbox-disabled"} {
		t.Run(kind, func(t *testing.T) {
			r := prepareGateRig(t, PrepareModeEnforce, true)
			tree := buildTestRsrcTree(t, map[string]string{
				"enabled/enabled.md":   "---\nrole: worker\n---\nreport",
				"disabled/disabled.md": "---\nrole: worker\nmailbox: false\n---\nno report",
			})
			parent := r.key
			if kind == "parentless" || kind == "runner-parent" || kind == "runner-mailbox-disabled" {
				parent = ""
			}
			if kind == "missing-parent" {
				parent = "not-a-session"
			}
			key, err := r.s.sessions.mint(r.s.root, roleLeaf, parent)
			if err != nil {
				t.Fatal(err)
			}
			stem := "enabled"
			if kind == "mailbox-disabled" || kind == "runner-mailbox-disabled" {
				stem = "disabled"
			}
			if err := r.s.sessions.writePlaybookMarker(key, stem); err != nil {
				t.Fatal(err)
			}
			if _, _, err := r.s.sessions.resetPrepareLedger(key, "", true); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(kind, "runner-") || kind == "parentless" {
				profileName := wsagent.AgentWorkerProfile(wsagent.BackendClaude)
				resolved, err := wsagent.ResolveProfile(r.s.configOptions(), r.s.root, profileName)
				if err != nil {
					t.Fatal(err)
				}
				rec := wsagent.Record{WSKey: key, ReplyID: wsmailbox.ReplyID(key), Root: r.s.root, Playbook: stem, Profile: profileName,
					Backend: wsagent.BackendClaude, ResolvedDefinition: &resolved.Definition}
				if kind != "parentless" {
					rec.Parent = &wsagent.ParentRef{ReplyID: wsmailbox.ReplyID(r.key)}
				}
				r.records.Set(rec)
			}
			// Keep mailbox.send in P even when lineage permits the report.
			p := mustPreparePalette(t, r.s, key)
			if _, ok := p.Tools["mailbox.send"]; !ok {
				t.Fatal("reporting exception removed mailbox.send from P")
			}
			// Palette construction uses the complete shipped tree; the small
			// metadata fixture below controls only reporting admission.
			useResourceFixture(t, tree)
			code := fmt.Sprintf(`return ws.mailbox.send({to:%q,content:"report"});`, "id:"+wsmailbox.ReplyID(r.key))
			resp := runDo(t, r.s, key, code)
			allowed := kind == "session-parent" || kind == "runner-parent"
			if allowed {
				if responseIsError(resp) || strings.Contains(doResponseText(resp), "prepare_warning:") {
					t.Fatal(doResponseText(resp))
				}
			} else {
				requirePrepareRefusal(t, resp, "prepare_locked: mailbox.send")
				if r.s.live.existing(key) != nil {
					t.Fatal("blocked reporting call registered dashboard state")
				}
			}
			ledger := mustPrepareLedger(t, r.s.sessions, key)
			if len(ledger.UnlockedTools) != 0 {
				t.Fatalf("reporting changed U: %q", ledger.UnlockedTools)
			}
		})
	}
}

func TestPrepareAdapterAndBootstrapProvenHelper(t *testing.T) {
	r := prepareGateRig(t, PrepareModeEnforce, true)
	key, err := r.s.sessions.mint(r.s.root, roleDelegate, r.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.s.sessions.writePlaybookMarker(key, "prepare-selector"); err != nil {
		t.Fatal(err)
	}
	resp := runDo(t, r.s, key, `return ws.config.get({key:"workflow.lang",format:"json"});`)
	if responseIsError(resp) || strings.Contains(doResponseText(resp), "prepare_warning:") {
		t.Fatal(doResponseText(resp))
	}
	assertPrepareConfirmed(t, r.s.sessions, key, false, false)
	// A client-supplied profile-looking key is not a proven helper identity.
	requirePrepareRefusal(t, prepareGateCall(r.s, "prepare-selector", "config.get", map[string]any{"key": "workflow.lang"}), "prepare_identity_required:")
}
