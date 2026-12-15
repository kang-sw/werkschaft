package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// toolSchemaByteCap is the most a model-visible tool may cost as tools/list
// serves it: name, description, and input schema, marshaled with Go's
// encoding/json defaults (so <, >, and & cost six bytes each). agy adds a
// 39 B description prefix and drops definitions over 1,500 B; 1,450 leaves
// about 10 B of margin. This test limit is unrelated to CallFallback admission.
const toolSchemaByteCap = 1450

type listedToolSize struct {
	name           string
	size           int
	hasLeadSummary bool
}

type fakePiAgentsLeadModeWS struct {
	*fakePiAgents
}

func (fakePiAgentsLeadModeWS) LeadCompactionMode(string) string {
	return wsconfig.CompactionModeWS
}

// marshalToolDefinitionSize measures a tool definition with the same
// encoding/json defaults as listedToolSizes.
func marshalToolDefinitionSize(name, description string, inputSchema any) (int, error) {
	encoded, err := json.Marshal(struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		InputSchema any    `json:"inputSchema"`
	}{name, description, inputSchema})
	if err != nil {
		return 0, err
	}
	return len(encoded), nil
}

// listedToolSizes measures every tool a server's tools/list answer shows.
func listedToolSizes(t *testing.T, s *Server) []listedToolSize {
	t.Helper()
	var resp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	raw := callToolsList(t, s)
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("tools/list: %v: %.200s", err, raw)
	}
	if len(resp.Result.Tools) == 0 {
		t.Fatalf("tools/list listed no tools: %.200s", raw)
	}
	sizes := make([]listedToolSize, 0, len(resp.Result.Tools))
	for _, tool := range resp.Result.Tools {
		encodedLen, err := marshalToolDefinitionSize(tool.Name, tool.Description, tool.InputSchema)
		if err != nil {
			t.Fatalf("%s: %v", tool.Name, err)
		}
		props, _ := tool.InputSchema["properties"].(map[string]any)
		if tool.Name == "playbook.read" {
			if _, advertised := props["context"]; advertised {
				t.Fatalf("%s advertises legacy context", tool.Name)
			}
		}
		if tool.Name == "playbook.render" {
			context, _ := props["context"].(map[string]any)
			additional, _ := context["additionalProperties"].(map[string]any)
			if context["type"] != "object" || additional["type"] != "string" {
				t.Fatal("playbook.render context must be a string map")
			}
			required, _ := tool.InputSchema["required"].([]any)
			for _, name := range required {
				if name == "context" {
					t.Fatal("context must be optional")
				}
			}
			if _, advertised := props["tier_override"]; advertised {
				t.Fatal("playbook.render advertises legacy tier_override")
			}
			t.Logf("playbook.render: %d B", encodedLen)
		}
		if tool.Name == "compact" {
			if _, hasLegacy := props["lead_summary"]; hasLegacy {
				t.Fatalf("compact schema must not advertise legacy lead_summary")
			}
		}
		_, hasSummary := props["summary"]
		sizes = append(sizes, listedToolSize{tool.Name, encodedLen, hasSummary})
	}
	sort.Slice(sizes, func(i, j int) bool {
		if sizes[i].size != sizes[j].size {
			return sizes[i].size > sizes[j].size
		}
		return sizes[i].name < sizes[j].name
	})
	return sizes
}

// TestListedToolSchemasFitByteCap: every tool tools/list shows fits
// toolSchemaByteCap, on each surface that lists a different set or text:
// ws and wsflow (whose namespace rewrite lengthens text), with the daemon's
// runner (agent.* listed), and as a forwarding worker (agent.* rewritten).
// The agy alias spelling only swaps "." for "_" in the name, so it costs
// what the canonical list costs. A failure lists every tool over the cap,
// largest first.
func TestListedToolSchemasFitByteCap(t *testing.T) {

	wsflow := dashboardPackages[1]
	for _, tc := range []struct {
		name       string
		manifests  string
		namespace  string
		forward    bool
		cutover    string
		leadModeWS bool
	}{
		{name: "ws lead", manifests: wsManifests()},
		{name: "wsflow lead", manifests: wsflow.own + ";" + wsflow.dashboard, namespace: "wsflow"},
		{name: "ws lead compaction.lead_mode=ws", manifests: wsManifests(), leadModeWS: true},
		{name: "wsflow lead compaction.lead_mode=ws", manifests: wsflow.own + ";" + wsflow.dashboard, namespace: "wsflow", leadModeWS: true},
		{name: "ws forwarding worker", manifests: wsManifests(), forward: true},
		{name: "ws cutover lead", manifests: wsManifests(), cutover: wsagent.BackendAgy},
		{name: "wsflow cutover lead", manifests: wsflow.own + ";" + wsflow.dashboard, namespace: "wsflow", cutover: wsagent.BackendAgy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envNamespace, tc.namespace)
			var agents AgentHost
			if tc.forward {
				t.Setenv(wsagent.EnvPiToken, "token")
				t.Setenv(wsagent.EnvPiEndpoint, "http://127.0.0.1:1")
			} else if tc.leadModeWS {
				agents = fakePiAgentsLeadModeWS{fakePiAgents: newFakePiAgents()}
			} else {
				agents = newFakePiAgents()
			}
			f := agentLeadFixture(t, tc.manifests, agents)
			if tc.leadModeWS {
				f.server.conversation = "lead"
			}
			if tc.cutover != "" {
				hosted := &execjob.Hosted{}
				f.server.conversation = "lead"
				f.server.execCutover = tc.cutover
				f.server.exec = func() *execjob.Hosted { return hosted }
			}
			ordinaryToolInventory(t, f.server)
			sizes := listedToolSizes(t, f.server)
			var over []string
			seenExec := map[string]int{}
			var seenCompact *listedToolSize
			agentSizes := map[string]int{}
			for i := range sizes {
				tool := sizes[i]
				if isAgentTool(tool.name) {
					agentSizes[tool.name] = tool.size
				}
				if tool.name == "doc" {
					t.Logf("doc: %d B", tool.size)
				}
				if tool.name == "compact" {
					seenCompact = &tool
				}
				if slices.Contains(cutoverExecTools, tool.name) {
					seenExec[tool.name] = tool.size
				}
				if tool.size > toolSchemaByteCap {
					over = append(over, fmt.Sprintf("%s: %d B", tool.name, tool.size))
				}
			}
			if size := agentSizes[spawnPlaybookTool]; size == 0 {
				t.Errorf("authorized surface missing %s", spawnPlaybookTool)
			} else {
				t.Logf("%s: %d B", spawnPlaybookTool, size)
			}
			for _, name := range []string{spawnBatchTool, collectionReleaseTool} {
				if size := agentSizes[name]; size != 0 {
					t.Errorf("authorized surface leaked deprecated %s (%d B)", name, size)
				}
			}
			if seenCompact == nil {
				t.Errorf("surface missing compact")
			} else {
				t.Logf("compact (lead_summary=%v): %d B", seenCompact.hasLeadSummary, seenCompact.size)
				if seenCompact.hasLeadSummary {
					t.Errorf("compact hasLeadSummary = true, want false")
				}
			}
			if tc.cutover != "" {
				for _, name := range cutoverExecTools {
					if !f.server.toolSchemaVisible(name) {
						continue
					}
					sz, ok := seenExec[name]
					if !ok {
						t.Errorf("cutover surface missing %s", name)
					} else {
						t.Logf("%s: %d B", name, sz)
					}
				}
			}
			if len(over) > 0 {
				t.Errorf("%d listed tool(s) over the %d B cap, largest first:\n%s", len(over), toolSchemaByteCap, strings.Join(over, "\n"))
			}
		})
	}
}

// Children 2-7 of epic 261214-epic-mcp-schema-diet-and-gap-audit shrink this
// allowlist to zero. Entries may only be lowered or removed.
var allToolSchemaByteCapAllowlist = map[string]int{
	"daemon.curl":      1466,
	"daemon.highlight": 5437,
	"daemon.ui":        2604,
	"fs.glob":          2087,
	"fs.grep":          2511,
	"fs.read":          2570,
	"git.search":       1816,
	"studio.capture":   1850,
	"tracker.ui":       1896,
}

func maxToolSchemaDefinitionSize(tool map[string]any) (int, string, error) {
	name, _ := tool["name"].(string)
	variants := []struct {
		label string
		def   map[string]any
	}{
		{label: "ws", def: tool},
		{label: "wsflow", def: publicToolDefinition(tool, "", "wsflow")},
	}
	if isAgentTool(name) {
		worker := agentWorkerTool(tool)
		variants = append(variants,
			struct {
				label string
				def   map[string]any
			}{label: "ws-worker", def: worker},
			struct {
				label string
				def   map[string]any
			}{label: "wsflow-worker", def: publicToolDefinition(worker, "", "wsflow")},
		)
	}
	maxSize := -1
	maxLabel := ""
	for _, v := range variants {
		vName, _ := v.def["name"].(string)
		vDesc, _ := v.def["description"].(string)
		sz, err := marshalToolDefinitionSize(vName, vDesc, v.def["inputSchema"])
		if err != nil {
			return 0, "", err
		}
		if sz > maxSize {
			maxSize = sz
			maxLabel = v.label
		}
	}
	return maxSize, maxLabel, nil
}

// TestAllToolSchemasFitByteCapRatchet checks every generated tool in tools()
// (including gated/direct tools not in ordinary tools/list) across ws and
// wsflow namespace rewrites (plus agentWorkerTool rewrites for agent.* tools)
// against toolSchemaByteCap, using a strictly shrinking allowlist for existing
// offenders.
func TestAllToolSchemasFitByteCapRatchet(t *testing.T) {
	t.Parallel()

	defs := tools()
	measured := make(map[string]ratchetMeasurement, len(defs))
	var violations []string

	for _, tool := range defs {
		name, _ := tool["name"].(string)
		if _, dup := measured[name]; dup {
			violations = append(violations, fmt.Sprintf("%s: duplicate tool in tools()", name))
			continue
		}
		actual, surface, err := maxToolSchemaDefinitionSize(tool)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		measured[name] = ratchetMeasurement{
			actual:    actual,
			targetCap: toolSchemaByteCap,
			surface:   surface,
		}
	}

	violations = append(violations, evaluateShrinkingCeilingRatchet(measured, allToolSchemaByteCapAllowlist, "schema")...)
	sort.Strings(violations)
	if len(violations) > 0 {
		t.Fatalf("%d schema byte cap ratchet violation(s):\n%s", len(violations), strings.Join(violations, "\n"))
	}
}
