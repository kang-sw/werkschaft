package wsagent

import (
	"strings"
	"testing"
)

// TestAgyLeadRejoinRecyclesStaleMCPBinding: an agy process has no stdio
// ws-mcp fallback, so a rejoin that cannot restore its token (one drawn for
// an earlier holder) or that would keep an outdated Rig Studio tool list
// restarts the process with a fresh token instead of leaving it with no tools.
func TestAgyLeadRejoinRecyclesStaleMCPBinding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		opts LeadOptions
		edit func(map[string]any)
	}{
		{"foreign-holder", LeadOptions{}, func(m map[string]any) { m["mcp_holder_id"] = "an-earlier-holder" }},
		{"studio-toolset", LeadOptions{CompanionRole: companionRoleRigStudio}, func(m map[string]any) { delete(m, "mcp_toolset") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newAgyLeadHarness(t)
			const endpoint = "http://127.0.0.1:1"
			h.startAt(endpoint)
			id := h.lead(BackendAgy, tc.opts).ID
			f.replyID = id
			h.send(id, "hello")
			holder := h.holder(id)
			eventually(t, "the first prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
			h.holders.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"`+agyPromptIDs(h, holder)[0]+`"}`)
			h.idle(id)
			rec := h.record(id)
			token := rec.MCPToken
			if want := companionMCPToolset(tc.opts.CompanionRole); rec.MCPToolset != want {
				t.Fatalf("drawn toolset = %q, want %q", rec.MCPToolset, want)
			}
			if tc.opts.CompanionRole != "" && !strings.Contains(rec.MCPToolset, "studio.preview") {
				t.Fatalf("studio toolset missing studio tools: %q", rec.MCPToolset)
			}

			h.runner.Close()
			h.holders.restart()
			h.editRecord(id, tc.edit)
			h.startAt(endpoint)
			eventually(t, "the restart", func() bool { return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("spawn") == 2 })
			eventually(t, "the new process", func() bool { st := h.state(id); return st.Process && h.holder(id) != holder })
			fresh := h.holder(id)
			eventually(t, "the resumed session", func() bool { return len(h.holders.acpInputs(fresh, "session/resume")) == 1 })
			after := h.record(id)
			if after.MCPToken == "" || after.MCPToken == token || after.MCPToolset != companionMCPToolset(tc.opts.CompanionRole) {
				t.Fatalf("fresh binding: token=%q toolset=%q", after.MCPToken, after.MCPToolset)
			}
			if _, _, ok := h.runner.ResolveMCPToken(token); ok {
				t.Fatal("the stale token is not restored")
			}
		})
	}
}
