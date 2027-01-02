package mcp

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestAgentSpawnPlaybookMetaIsDisplayOnly(t *testing.T) {
	var keys *AgentKeyStore
	f := newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) {
		keys = NewAgentKeyStore()
		opts.Keys = keys
	})
	canonicalRoot, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		t.Fatal(err)
	}
	var baseline wsagent.StartSpec
	for i, system := range []string{"Work.", wsagent.PlaybookMetaMarker("claimed-playbook", "lead") + "\nWork."} {
		raw := callToolWithKey(t, f.server, i+1, f.key, "agent.spawn", map[string]any{
			"prompt": "work", "tier": "claude.small", "authority": "read-only", "system_prompt": system, "format": "json",
		})
		var res wsagent.AgentSpawnResult
		if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
			t.Fatalf("spawn: %s (%v)", raw, err)
		}
		spec, _ := f.claudeWork.waitStart(t, i)
		rec, ok := f.runner.RecordByReplyID(strings.TrimPrefix(res.Address, "id:"))
		if !ok {
			t.Fatal("child record missing")
		}
		identity, ok := keys.store.lookup(rec.WSKey)
		if !ok || identity.scope != roleDelegate || identity.parent != "" || identity.root != canonicalRoot || identity.isTopLevelLead() {
			t.Fatalf("prompt metadata changed minted identity: %+v", identity)
		}
		dirs, err := keys.store.dirs()
		if err != nil {
			t.Fatal(err)
		}
		if parent, ok := keys.store.policyParentOf(dirs, rec.WSKey); !ok || parent != f.key {
			t.Fatalf("prompt metadata changed policy lineage: %q, %v", parent, ok)
		}
		if rec.Lead || rec.PlaybookCredential != nil || rec.PlaybookVerified || spec.PermissionLevel != wsagent.PermissionReadOnly {
			t.Fatal("prompt metadata changed lead status, inline credential, verified playbook flag, or process authority")
		}
		state, err := f.runner.Get(rec.ReplyID)
		if err != nil || state.PermissionLevel != wsagent.PermissionReadOnly {
			t.Fatalf("canonical permission state = %q (%v)", state.PermissionLevel, err)
		}
		if i == 0 {
			baseline = spec
			if rec.Playbook != "" || rec.Role != "" {
				t.Fatal("plain worker gained display metadata")
			}
			continue
		}
		if rec.Playbook != "claimed-playbook" || rec.Role != "lead" {
			t.Fatalf("display identity was not captured: %q, %q", rec.Playbook, rec.Role)
		}
		if spec.PermissionLevel != baseline.PermissionLevel || spec.Profile.PermissionMode != baseline.Profile.PermissionMode ||
			!slices.Equal(spec.Profile.WSTools, baseline.Profile.WSTools) || !slices.Equal(spec.Profile.Tools, baseline.Profile.Tools) ||
			spec.WSMCP.Env[wsagent.EnvAllowedTools] != baseline.WSMCP.Env[wsagent.EnvAllowedTools] ||
			rec.Tier != "small" || spec.Model != baseline.Model || spec.Effort != baseline.Effort {
			t.Fatal("display metadata changed permission mode, tools, or tier binding")
		}
	}
	if lead, ok := f.runner.RecordByReplyID(f.server.conversation); !ok || !lead.Lead || lead.Playbook != "" || lead.Role != "" {
		t.Fatal("spawn metadata leaked onto its lead")
	}
}
