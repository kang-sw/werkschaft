package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestCodeModeTier2BriefIndex(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			s, f := hostedBackendConnection(t, backend, descriptorRegistrations())
			entry, found := s.lookupSession(f.hosted)
			block, _, _ := s.codeModeCatalog(f.hosted, entry, found)
			ck, sk := s.codeModeCapabilityKeys(f.hosted, entry, found)
			visible := s.codeModeVisibleTools(f.hosted, entry, found, ck, sk)
			index := s.renderTier2BriefIndex(visible, "")
			if index == "" || !strings.Contains(block, "```"+index+"\n</tool-catalog>") {
				t.Fatal("missing index after TypeScript")
			}
			for _, canonical := range []string{"session.call_user", "path.generate", "api.list", "whiteboard.load", "rationale.query"} {
				name := s.connectionDescriptor().aliases.advertised(canonical)
				meta, _ := ToolCatalogMetadata(canonical)
				if !strings.Contains(index, "ws."+name+" — @brief "+meta.Brief) {
					t.Errorf("missing %s brief", name)
				}
			}
			if strings.Contains(index, "whiteboard_update") || strings.Contains(index, "function ") || strings.Contains(index, "args:") {
				t.Fatal("duplicate or signature in index")
			}
			reversed := slices.Clone(visible)
			slices.Reverse(reversed)
			reversed = append(reversed, visible...)
			if s.renderTier2BriefIndex(reversed, "") != index {
				t.Fatal("order or duplicate definitions changed index")
			}
			if s.renderTier2BriefIndex(nil, "") != "" {
				t.Fatal("empty index not omitted")
			}
			var core []map[string]any
			for _, tool := range visible {
				canonical := s.connectionDescriptor().aliases.canonical(tool["name"].(string))
				meta, _ := ToolCatalogMetadata(canonical)
				if meta.Tier == ToolTierCore {
					core = append(core, tool)
				}
			}
			if s.renderTier2BriefIndex(core, "") != "" {
				t.Fatal("core-only index not omitted")
			}
			t.Logf("lead %s: before=%d after=%d delta=%d entries=%d", backend, len(block)-len(index), len(block), len(index), strings.Count(index, " — @brief "))
		})
	}
}

func TestCodeModeTier2RestrictedWorker(t *testing.T) {
	t.Parallel()
	s, parent := newParallelDoTestServer(t)
	key, err := s.sessions.mint(s.root, roleLeaf, parent)
	if err != nil {
		t.Fatal(err)
	}
	// Explicit authority restricts the visible surface before rendering.
	s.env = newProcEnv(append(s.environ(), wsagent.EnvPermissionLevel+"=read-only"))
	entry := sessionEntry{scope: roleLeaf}
	block, _, _ := s.codeModeCatalog(key, entry, true)
	ck, sk := s.codeModeCapabilityKeys(key, entry, true)
	visible := s.codeModeVisibleTools(key, entry, true, ck, sk)
	index := s.renderTier2BriefIndex(visible, "")
	for _, canonical := range []string{"session.call_user", "whiteboard.load", "config.tune", "agent.spawn"} {
		name := s.connectionDescriptor().aliases.advertised(canonical)
		if strings.Contains(index, "ws."+name+" —") {
			t.Errorf("restricted index leaked %s", name)
		}
	}
	for _, tool := range visible {
		name := tool["name"].(string)
		canonical := s.connectionDescriptor().aliases.canonical(name)
		meta, ok := ToolCatalogMetadata(canonical)
		if ok && meta.Tier == ToolTierOnDemand && canonical != "whiteboard.update" && !strings.Contains(index, "ws."+name+" — @brief ") {
			t.Errorf("missing visible %s", name)
		}
	}
	t.Logf("worker: before=%d after=%d delta=%d entries=%d", len(block)-len(index), len(block), len(index), strings.Count(index, " — @brief "))
}

func TestCodeModeTier2StudioPromotions(t *testing.T) {
	t.Parallel()
	s, _ := newParallelDoTestServer(t)
	index := s.renderTier2BriefIndex(tools(), CompanionRoleRigStudio)
	for _, tool := range tools() {
		name := tool["name"].(string)
		if (isStudioTool(name) || isFSReadTool(name) || isFSWriteTool(name) || name == "whiteboard.update") && strings.Contains(index, "ws."+name+" —") {
			t.Errorf("promoted tool duplicated: %s", name)
		}
	}
}
