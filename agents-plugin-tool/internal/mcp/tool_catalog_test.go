package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp/toolgen"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// compactHintDescription is the exact advertised hint description (D5 f1).
const compactHintDescription = "Optional key context hint passed to the compactor."

// assertCompactSchema checks that a compact tool advertises exactly
// session_key (required) plus the optional hint, so ws/compact() stays valid
// without arguments.
func assertCompactSchema(t *testing.T, tool map[string]any, label string) {
	t.Helper()
	schema, _ := tool["inputSchema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	if len(props) != 2 || props["session_key"] == nil || props["hint"] == nil {
		t.Fatalf("%s compact schema properties = %v, want session_key and hint", label, props)
	}
	var hint map[string]any
	if raw, err := json.Marshal(props["hint"]); err != nil || json.Unmarshal(raw, &hint) != nil {
		t.Fatalf("%s compact hint property is not an object: %v", label, props["hint"])
	}
	if hint["type"] != "string" || hint["description"] != compactHintDescription {
		t.Fatalf("%s compact hint property = %v, want string %q", label, hint, compactHintDescription)
	}
	var required []string
	switch req := schema["required"].(type) {
	case []string:
		required = req
	case []any:
		for _, v := range req {
			s, _ := v.(string)
			required = append(required, s)
		}
	}
	if slices.Contains(required, "hint") {
		t.Fatalf("%s compact hint must stay optional; required = %v", label, required)
	}
}

func TestCompactZeroArgSchemaParity(t *testing.T) {
	t.Parallel()

	assertCompactSchema(t, compactTool(), "compactTool")
}

func TestGeneratedToolsMutationIsolation(t *testing.T) {
	t.Parallel()

	baseline, err := json.Marshal(tools())
	if err != nil {
		t.Fatal(err)
	}
	// Change every mutable shape, including nested concrete string maps and
	// shared enum copies, rather than only replacing a top-level pointer.
	var mutate func(any)
	mutate = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			for _, v := range value {
				mutate(v)
			}
			value["mutated"] = true
		case map[string]string:
			value["description"] = "mutated"
		case []map[string]any:
			for _, v := range value {
				mutate(v)
			}
		case []string:
			if len(value) > 0 {
				value[0] = "mutated"
			}
		case []any:
			for _, v := range value {
				mutate(v)
			}
			if len(value) > 0 {
				value[0] = "mutated"
			}
		}
	}
	mutate(tools())
	clean, err := json.Marshal(tools())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(baseline, clean) {
		t.Fatal("tools() shares mutable state between calls")
	}
	for attempt := 0; attempt < 3; attempt++ {
		defs := tools()
		once := withSessionKeyToolSchemas(defs)
		twice := withSessionKeyToolSchemas(once)
		got, _ := json.Marshal(twice)
		if !bytes.Equal(baseline, got) {
			t.Fatal("session key postprocessing is not idempotent")
		}
		for _, tool := range defs {
			name := tool["name"].(string)
			if !isAgentTool(name) {
				continue
			}
			before, _ := json.Marshal(tool)
			worker := agentWorkerTool(tool)
			after, _ := json.Marshal(tool)
			if !bytes.Equal(before, after) {
				t.Fatalf("%s worker rewrite mutated lead schema", name)
			}
			props := worker["inputSchema"].(map[string]any)["properties"].(map[string]any)
			if got := props["session_key"].(map[string]string)["description"]; got != "Your own ws session key, from your instructions." {
				t.Fatal(got)
			}
			if name == "agent.spawn" {
				cwd := props["cwd"].(map[string]string)["description"]
				if !strings.Contains(cwd, "your own working directory") {
					t.Fatalf("worker cwd not rewritten: %s", cwd)
				}
			}
		}
	}
	entries := AllToolCatalogMetadata()
	entries[0].Params[0].Name = "mutated"
	entry, _ := ToolCatalogMetadata(entries[0].Name)
	entry.Params[0].Name = "mutated"
	fresh, _ := ToolCatalogMetadata(entries[0].Name)
	if fresh.Params[0].Name == "mutated" {
		t.Fatal("metadata caller mutated the static registry")
	}
}

func TestToolsGeneratedFreshness(t *testing.T) {
	t.Parallel()

	generated, err := toolgen.GenerateDir("toolsot")
	if err != nil {
		t.Fatal(err)
	}
	checked, err := os.ReadFile("tools_generated.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(generated, checked) {
		t.Fatal("tools_generated.go is stale; run go generate ./internal/mcp")
	}
}

const coreCatalogNames = "fs.pipe git.status git.diff git.log git.commit git.merge git.merge_plan git.merge_base git.resolve_impl_branch git.followups worktree.acquire worktree.release worktree.list worktree.remove tickets.query tickets.move tickets.close tickets.create_empty tickets.template tickets.verify tickets.sage_gate tickets.sage_stamp agent.spawn agent.spawn_playbook agent.interrupt agent.list playbook.read playbook.render mailbox.send mailbox.recv mailbox.history mailbox.read mailbox.recipients whiteboard.execute whiteboard.query whiteboard.read_referenced agenda.set agenda.list agenda.clear todo.list todo.check todo.add note.query note.write workflow_manual workflow_state config.resolve_agent compact review.marker review.stamp code.symbols"

// The two lead variants share one ceiling. Allow roughly 2-3% growth over
// the measured catalogs with all 30 generic core returns projected.
const tierOneLeadByteCap = 13800

func TestToolCatalogCoreReturnCoverage(t *testing.T) {
	t.Parallel()

	// Discovery never exposes every core tool at once (e.g. query vs execute).
	core, projected := 0, 0
	for _, tool := range tools() {
		name := tool["name"].(string)
		entry, ok := ToolCatalogMetadata(name)
		if !ok {
			t.Fatalf("missing metadata for %s", name)
		}
		if entry.Tier != ToolTierCore {
			continue
		}
		core++
		if _, required := returnShapeCoveragePolicy(entry); !required {
			continue
		}
		projected++
		rendered := RenderBriefCatalog([]map[string]any{tool}, BriefCatalogOptions{Tiers: []ToolTier{ToolTierCore}})
		_, sig, found := strings.Cut(rendered, "function ")
		sig, _, _ = strings.Cut(sig, "\n")
		_, ret, hasReturn := strings.Cut(sig, "): ")
		if !found || !hasReturn || entry.CatalogReturn == "" || ret != entry.CatalogReturn+";" {
			t.Errorf("%s missing projected signature: %s", name, rendered)
			continue
		}
		shape, err := parseReturnShape(ret)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		// Only require keys on the outer object of each alternative. Nested
		// records and unknown arrays are intentional in a shallow projection.
		branches := shape.root.branches
		if shape.root.kind != "union" {
			branches = []*returnShapeNode{shape.root}
		}
		for _, branch := range branches {
			if branch.kind == "array" {
				branch = branch.elem
			}
			if branch.kind != "object" || len(branch.fields) == 0 {
				t.Errorf("%s opaque top-level return in %s", name, ret)
			}
		}
	}
	if core != 51 || projected != 30 {
		t.Fatalf("core=%d generic=%d, want 51/30", core, projected)
	}

	// Generation resolves auto to TypeScript, so verify the binding split at source.
	files, err := filepath.Glob("toolsot/*.d.ts")
	if err != nil {
		t.Fatal(err)
	}
	auto, explicit := 0, 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, block := range strings.Split(string(data), "/**") {
			doc, _, _ := strings.Cut(block, "*/")
			if !strings.Contains(doc, "@tier 1") || !strings.Contains(doc, "@catalogReturn ") {
				continue
			}
			switch {
			case strings.Contains(doc, "@catalogReturn auto") && strings.Contains(doc, "@returnsGo "):
				auto++
			case strings.Contains(doc, "@returnShape "):
				explicit++
			default:
				t.Errorf("unexpected catalog return binding in %s: %s", file, doc)
			}
		}
	}
	if auto != 24 || explicit != 6 {
		t.Fatalf("catalog bindings auto=%d explicit=%d, want 24/6", auto, explicit)
	}
}

func TestExtChatConversationKindParity(t *testing.T) {
	t.Parallel()
	props := catalogSchemaMap(toolInputSchema(extChatListTool)["properties"])
	kind := catalogSchemaMap(props["kind"])
	values := strings.Fields("channel_public channel_private dm mpim mail_folder feed")
	if got := schemaStringList(kind["enum"]); !slices.Equal(got, values) {
		t.Fatalf("kind enum=%q, want %q", got, values)
	}
	for _, value := range append(values, "", " dm", "DM", "unknown") {
		want := slices.Contains(values, value)
		args := map[string]any{"kind": value}
		handler := validateExtChatArguments(extChatListTool, args)
		preflight := strictDoArguments(extChatListTool, args, true)
		if (handler == nil) != want || (preflight == "") != want {
			t.Errorf("kind %q: handler=%v preflight=%q want accepted=%v", value, handler, preflight, want)
		}
	}
}

func TestToolCatalogTiersAndBudget(t *testing.T) {
	defs := tools()
	entries := AllToolCatalogMetadata()
	if len(defs) != 191 || len(entries) != len(defs) {
		t.Fatalf("coverage tools=%d metadata=%d", len(defs), len(entries))
	}
	core := strings.Fields(coreCatalogNames)
	slices.Sort(core)
	var gotCore, direct []string
	names := map[string]bool{}
	for i, entry := range entries {
		if entry.Name != defs[i]["name"] || names[entry.Name] {
			t.Fatalf("order or duplicate at %d: %s", i, entry.Name)
		}
		names[entry.Name] = true
		if entry.Tier < ToolTierDirect || entry.Tier > ToolTierOnDemand || entry.Brief == "" || entry.ReturnType == "" {
			t.Fatalf("incomplete metadata: %+v", entry)
		}
		if entry.Tier == ToolTierCore {
			gotCore = append(gotCore, entry.Name)
		}
		if entry.Tier == ToolTierDirect {
			direct = append(direct, entry.Name)
		}
		if strings.Contains(entry.Brief, "agents-plugin-") || strings.Contains(entry.Brief, "261203-") {
			t.Fatalf("downstream brief leak: %s", entry.Brief)
		}
	}
	slices.Sort(gotCore)
	if len(core) != 51 || !slices.Equal(gotCore, core) {
		t.Fatalf("core whitelist:\ngot %v\nwant %v", gotCore, core)
	}
	wantDirect := append(slices.Clone(cutoverExecTools), "doc", "do", "fs.edit", "fs.write", "prepare", "whiteboard.update", "web.research")
	slices.Sort(wantDirect)
	slices.Sort(direct)
	if len(direct) != 14 || !slices.Equal(direct, wantDirect) {
		t.Fatalf("direct: got %v want %v", direct, wantDirect)
	}
	for _, name := range append(slices.Clone(fsReadToolNames), "web.fetch", extChatListTool, extChatGetTool, extChatSearchTool, extChatMessageTool, extChatReactionTool) {
		if name == "code.symbols" {
			continue // Tier 1: listed in coreCatalogNames.
		}
		entry, ok := ToolCatalogMetadata(name)
		if !ok || entry.Tier != ToolTierOnDemand {
			t.Fatalf("%s must remain on-demand", name)
		}
	}
	ferrule, _ := ToolCatalogMetadata(bootstrapToolName)
	if ferrule.Brief != "Reserved workflow primitive. See ws:workflow-manual before use." {
		t.Fatal("ferrule obscurity")
	}
	if _, ok := ToolCatalogMetadata("missing"); ok {
		t.Fatal("unknown metadata")
	}
	t.Run("visible transformed schemas", func(t *testing.T) {
		compact := compactTool()
		rendered := RenderBriefCatalog([]map[string]any{compact}, BriefCatalogOptions{})
		for _, hidden := range []string{"summary:", "summary?:", "session_key:", "format:"} {
			if strings.Contains(rendered, hidden) {
				t.Fatalf("unexpected parameter %s:\n%s", hidden, rendered)
			}
		}
		if !strings.Contains(rendered, "function compact(args?: { hint?: string }): { status: string; reason: string; warnings?: string[] };") {
			t.Fatalf("expected optional-args compact signature in catalog:\n%s", rendered)
		}
		detail, ok := ToolCatalogDetailForTool(compact, BriefCatalogOptions{})
		if !ok || strings.Contains(detail.Signature, "summary") || !strings.Contains(detail.Signature, "session_key:") {
			t.Fatalf("detail: %+v", detail)
		}
		hasParam := func(name string) bool {
			return slices.ContainsFunc(detail.Parameters, func(p ToolCatalogParameterDetail) bool { return p.Name == name })
		}
		if len(detail.Parameters) != 2 || !hasParam("session_key") || !hasParam("hint") {
			t.Fatalf("unexpected compact parameters: %+v", detail.Parameters)
		}
		visible := generatedToolDefsByNames("ext.chat.search", "git.status")
		output := RenderBriefCatalog(visible, BriefCatalogOptions{})
		if !strings.Contains(output, "namespace ext {") || !strings.Contains(output, "namespace chat {") || !strings.Contains(output, "function search(") {
			t.Fatal(output)
		}
		detail, _ = ToolCatalogDetailForTool(visible[0], BriefCatalogOptions{})
		if !strings.HasPrefix(detail.Signature, "ws.ext.chat.search(") {
			t.Fatal(detail.Signature)
		}
		aliases := map[string]string{"git.status": "git_status"}
		aliased := publicToolDefinition(visible[1], "git_status", "wsflow")
		output = RenderBriefCatalog([]map[string]any{aliased}, BriefCatalogOptions{Aliases: aliases, RootIdent: "bridge"})
		if !strings.Contains(output, "declare namespace bridge") || !strings.Contains(output, "function git_status(") || strings.Contains(output, "search(") {
			t.Fatal(output)
		}
		if output != RenderBriefCatalog([]map[string]any{visible[1]}, BriefCatalogOptions{Aliases: aliases, RootIdent: "bridge"}) {
			t.Fatal("canonical and already-aliased visibility differ")
		}
		rewritten := RenderBriefCatalog(generatedToolDefsByNames("workflow_manual"), BriefCatalogOptions{Namespace: "wsflow"})
		if strings.Contains(rewritten, "ws/") || !strings.Contains(rewritten, "wsflow/workflow_state") || !strings.Contains(rewritten, "declare namespace ws") {
			t.Fatal(rewritten)
		}
		if got := RenderBriefCatalog(visible, BriefCatalogOptions{Tiers: []ToolTier{ToolTierDirect}}); strings.Contains(got, "function ") {
			t.Fatal("tier filtering", got)
		}
		detail, _ = ToolCatalogDetailForTool(agentWorkerTool(generatedToolDefsByNames("agent.spawn")[0]), BriefCatalogOptions{})
		if !slices.ContainsFunc(detail.Parameters, func(p ToolCatalogParameterDetail) bool {
			return p.Name == "authority" && strings.Contains(p.Description, "Lead or forwarding worker")
		}) {
			t.Fatal("worker adaptation hid the agent.spawn access requirement")
		}
		for _, param := range detail.Parameters {
			if param.Name == "cwd" && !strings.Contains(param.Description, "your own working directory") {
				t.Fatal("static wording leaked", param)
			}
		}
	})
	t.Run("realistic lead and worker budgets", func(t *testing.T) {
		f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
		lead := f.server.callDiscoveryTools(f.key, sessionEntry{scope: roleLead, root: f.root}, true)
		worker := f.server.callDiscoveryTools("", sessionEntry{scope: roleLeaf, root: f.root}, false)
		// A fully opted-in hosted lead: normal domain opt-ins, authenticated
		// command cards and the host's call fallback. Rig Studio/companion
		// profiles stay separate surfaces.
		f.server.conversation = "lead"
		f.server.recordReader = newTestRecordReader(wsagent.Record{ReplyID: "lead", Lead: true, DashboardControlAccess: true})
		f.server.dashboardControlEffective = true
		f.server.daemonControl = newFakeGuideHost()
		f.server.convHistoryListed = true
		f.server.conv = &fakeConvHost{access: map[string]bool{"lead": true}}
		f.server.extChat = extChatTestHost(t)
		f.server.extChatListed = []string{"chat-test"}
		f.server.transcript = newFakeTranscriptHost()
		commands := &userCommandTestHost{leads: map[string]bool{"lead": true}}
		f.server.userCommands = func() UserCommandHost { return commands }
		f.server.descriptorResolved = true
		f.server.descriptor = connectionDescriptor{callFallback: true}
		enableCatalogMode(t, f.server, f.key)
		bindPrepareTestScratch(t, f.server, f.key)
		if entry, found := f.server.lookupSession(f.key); !found || f.server.fsReadDirectForRole(entry) || !f.server.fsReadInnerForRole(entry) {
			t.Fatal("hosted lead must admit fs.read through ws/do only")
		}
		fullLead := f.server.callDiscoveryTools(f.key, sessionEntry{scope: roleLead, root: f.root}, true)

		for _, tc := range []struct {
			name    string
			visible []map[string]any
			tiers   []ToolTier
			max     int
		}{
			{"standard lead", lead, nil, 24000},
			{"full lead", fullLead, nil, 32000},
			{"Tier 1 lead", lead, []ToolTier{ToolTierCore}, tierOneLeadByteCap},
			{"worker Tier 1", worker, []ToolTier{ToolTierCore}, 8100},
		} {
			catalog := f.server.renderBriefCatalogForTools(tc.visible, tc.tiers...)
			count := strings.Count(catalog, "function ")
			t.Logf("%s: %d bytes, %d tools, %d bytes spare", tc.name, len(catalog), count, tc.max-len(catalog))
			if count == 0 || len(catalog) > tc.max {
				t.Errorf("%s catalog %d bytes exceeds %d", tc.name, len(catalog), tc.max)
			}
			if strings.Contains(catalog, "session_key:") || strings.Contains(catalog, "format:") {
				t.Errorf("%s repeats injected parameters", tc.name)
			}
			if again := f.server.renderBriefCatalogForTools(tc.visible, tc.tiers...); again != catalog {
				t.Fatal("nondeterministic render")
			}
		}

		// Prepare costs nothing while off, never enters Tier 1, and the full
		// catalogs stay in budget once it is on.
		if discoveryToolNames(lead)[prepareTool] || discoveryToolNames(fullLead)[prepareTool] {
			t.Fatal("prepare is listed while off")
		}
		setPrepareMode(t, f.server, f.key, PrepareModeShadow, wsconfig.ScopeGlobal)
		shadowFull := f.server.callDiscoveryTools(f.key, sessionEntry{scope: roleLead, root: f.root}, true)
		shadowWorker := f.server.callDiscoveryTools("", sessionEntry{scope: roleLeaf, root: f.root}, false)
		prepareDef := generatedToolDefsByNames(prepareTool)[0]
		shadowStandard := append(slices.Clone(lead), prepareDef)
		if !discoveryToolNames(shadowFull)[prepareTool] || !discoveryToolNames(shadowWorker)[prepareTool] {
			t.Fatal("prepare is not listed in shadow mode")
		}
		for _, tc := range []struct {
			name    string
			visible []map[string]any
			max     int
		}{{"standard lead in shadow", shadowStandard, 24000}, {"full lead in shadow", shadowFull, 32000}} {
			catalog := f.server.renderBriefCatalogForTools(tc.visible)
			t.Logf("%s: %d bytes, %d bytes spare", tc.name, len(catalog), tc.max-len(catalog))
			if !strings.Contains(catalog, "function prepare(") || len(catalog) > tc.max {
				t.Errorf("%s catalog is %d bytes, cap %d", tc.name, len(catalog), tc.max)
			}
		}
		if off, on := f.server.renderBriefCatalogForTools(fullLead, ToolTierCore), f.server.renderBriefCatalogForTools(shadowFull, ToolTierCore); off != on {
			t.Error("shadow mode changes the lead Tier 1 catalog")
		}
		if off, on := f.server.renderBriefCatalogForTools(worker, ToolTierCore), f.server.renderBriefCatalogForTools(shadowWorker, ToolTierCore); off != on {
			t.Error("shadow mode changes the worker Tier 1 catalog")
		}
	})
	t.Run("opted-in hosted Tier 1 lead", func(t *testing.T) {
		f := newExecuteFixture(t)
		enableCatalogMode(t, f.server, f.key)
		entry, found := f.server.lookupSession(f.key)
		visible := f.server.codeModeDiscoveryTools(f.key, entry, found)
		names := discoveryToolNames(visible)
		if !found || !names[whiteboardExecuteTool] || names["whiteboard.query"] {
			t.Fatalf("unexpected hosted discovery: %v", sortedCatalogNames(names))
		}
		catalog := f.server.renderBriefCatalogForTools(visible, ToolTierCore)
		_, board, ok := strings.Cut(catalog, "namespace whiteboard {")
		board, _, _ = strings.Cut(board, "\n  }")
		const signature = "function execute(args: { intents: Record<string, string>; async?: boolean; replace_executor?: boolean }): { status: string; request_id: string; agent_id?: string; results?: Record<string, unknown>; error?: string; retryable?: boolean; failure_reason?: string; info?: string[]; report?: string; board_index?: Record<string, unknown> };"
		if !ok || !strings.Contains(board, signature) || strings.Contains(board, "function query(") {
			t.Fatalf("unexpected opted-in whiteboard signatures: %s", board)
		}
		t.Logf("opted-in Tier 1 lead: %d bytes, %d bytes spare", len(catalog), tierOneLeadByteCap-len(catalog))
		if len(catalog) > tierOneLeadByteCap {
			t.Errorf("opted-in Tier 1 lead catalog %d bytes exceeds %d", len(catalog), tierOneLeadByteCap)
		}
	})
}

func TestToolCatalogVisibleDetailsAreLossless(t *testing.T) {
	t.Parallel()

	for _, tool := range tools() {
		detail, ok := ToolCatalogDetailForTool(tool, BriefCatalogOptions{})
		if !ok {
			t.Fatal(tool["name"])
		}
		entry, ok := ToolCatalogMetadata(detail.CanonicalName)
		if !ok {
			t.Fatalf("missing catalog metadata for %s", detail.CanonicalName)
		}
		if !reflect.DeepEqual(detail.InputSchema, namespaceValue(tool["inputSchema"], "ws")) {
			t.Fatalf("%s lost schema metadata", detail.Name)
		}
		wireDesc, _ := tool["description"].(string)
		wantDesc := wireDesc
		if entry.WireDesc != "" && wireDesc == entry.WireDesc {
			wantDesc = entry.DocDescription
		}
		if detail.Description != wantDesc {
			t.Fatalf("%s description = %q, want %q", detail.Name, detail.Description, wantDesc)
		}
		props := catalogSchemaMap(detail.InputSchema["properties"])
		if len(detail.Parameters) != len(props) {
			t.Fatalf("%s lost parameters", detail.Name)
		}
		for _, param := range detail.Parameters {
			wireProp := catalogSchemaMap(props[param.Name])
			if !reflect.DeepEqual(param.Schema, wireProp) {
				t.Fatalf("%s.%s lost rules", detail.Name, param.Name)
			}
			wantParamDesc, hasWireDesc := wireProp["description"].(string)
			staticParam, isStatic := catalogStaticParam(entry.Params, param.Name)
			if isStatic && staticParam.WireDesc != "" && wantParamDesc == staticParam.WireDesc {
				wantParamDesc = staticParam.Description
			}
			if isStatic && staticParam.WireOmit {
				if _, keyPresent := wireProp["description"]; !keyPresent {
					wantParamDesc = staticParam.Description
				} else if !hasWireDesc {
					wantParamDesc = ""
				}
			}
			if param.Description != wantParamDesc {
				t.Fatalf("%s.%s description = %q, want %q", detail.Name, param.Name, param.Description, wantParamDesc)
			}
		}
	}
	unknown := map[string]any{"name": "not.registered"}
	if _, ok := ToolCatalogDetailForTool(unknown, BriefCatalogOptions{}); ok {
		t.Fatal("unknown details")
	}

	t.Run("param wireDesc restoration and runtime rewrite precedence", func(t *testing.T) {
		entry := ToolCatalogEntry{
			Name: "fixture.param", TSPath: "ws.fixture.param", Tier: ToolTierCore,
			Brief: "Param wire fixture.", ReturnType: "string",
			Params: []ToolCatalogParam{{Name: "kind", TSType: "string", Optional: true, Description: "Full ws/param prose.", WireDesc: "Short ws/param."}},
		}
		lookup := func(string) (ToolCatalogEntry, bool) { return entry, true }
		for _, tc := range []struct{ namespace, visible, want string }{
			{"ws", "Short ws/param.", "Full ws/param prose."},
			{"wsflow", "Short ws/param.", "Full wsflow/param prose."},
			{"wsflow", "Short wsflow/param.", "Full wsflow/param prose."},
			{"ws", "Runtime rewrite.", "Runtime rewrite."},
			{"ws", "", ""},
		} {
			visible := map[string]any{"name": entry.Name, "inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"kind": map[string]any{"type": "string", "description": tc.visible}},
			}}
			detail, ok := toolCatalogDetailWith(visible, BriefCatalogOptions{Namespace: tc.namespace}, lookup)
			if !ok || len(detail.Parameters) != 1 {
				t.Fatalf("detail = %+v ok=%v", detail, ok)
			}
			if got := detail.Parameters[0]; got.Description != tc.want || got.WireDesc != "Short ws/param." || got.WireOmit {
				t.Errorf("%s visible %q: param = %+v, want description %q", tc.namespace, tc.visible, got.ToolCatalogParam, tc.want)
			}
		}
	})

	t.Run("wireDesc and wireOmit enrichment with runtime override precedence", func(t *testing.T) {
		entry := ToolCatalogEntry{
			Name:           "fixture.slim",
			TSPath:         "ws.fixture.slim",
			Tier:           ToolTierCore,
			Brief:          "Slim wire fixture.",
			ReturnType:     "Record<string, unknown>",
			WireDesc:       "Compact ws/tool wire desc.",
			DocDescription: "Full ws/tool prose for ws/doc.",
			Params: []ToolCatalogParam{
				{Name: "omitted", TSType: "int", Optional: true, Description: "Detailed ws/param docs.", WireOmit: true},
				{Name: "kept", TSType: "string", Optional: false, Description: "Static wire param."},
			},
		}
		lookup := func(name string) (ToolCatalogEntry, bool) {
			if name == entry.Name {
				return entry, true
			}
			return ToolCatalogEntry{}, false
		}
		makeVisible := func(desc string, omittedProp map[string]any) map[string]any {
			return map[string]any{
				"name":        "fixture.slim",
				"description": desc,
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"omitted": omittedProp,
						"kept":    map[string]any{"type": "string", "description": "Static wire param."},
					},
					"required": []string{"kept"},
				},
			}
		}

		// Default namespace: matching WireDesc restores DocDescription; missing
		// description key on @wireOmit param restores static prose while Schema
		// stays identical to the visible wire prop.
		visible := makeVisible("Compact ws/tool wire desc.", map[string]any{"type": "integer", "minimum": 1})
		detail, ok := toolCatalogDetailWith(visible, BriefCatalogOptions{}, lookup)
		if !ok {
			t.Fatal("fixture lookup failed")
		}
		if detail.Description != "Full ws/tool prose for ws/doc." {
			t.Fatalf("enriched description = %q", detail.Description)
		}
		if !reflect.DeepEqual(detail.InputSchema, visible["inputSchema"]) {
			t.Fatalf("inputSchema mutated: %#v", detail.InputSchema)
		}
		if len(detail.Parameters) != 2 {
			t.Fatalf("params = %#v", detail.Parameters)
		}
		omittedParam := detail.Parameters[0]
		if omittedParam.Name != "omitted" || !omittedParam.WireOmit || omittedParam.Description != "Detailed ws/param docs." {
			t.Fatalf("omitted param enrichment = %#v", omittedParam)
		}
		if !reflect.DeepEqual(omittedParam.Schema, map[string]any{"type": "integer", "minimum": 1}) {
			t.Fatalf("omitted param schema leaked description: %#v", omittedParam.Schema)
		}
		if detail.Parameters[1].Description != "Static wire param." {
			t.Fatalf("kept param = %#v", detail.Parameters[1])
		}

		// Non-ws namespace: both un-namespaced and pre-namespaced wire descriptions enrich and namespace prose.
		for _, wireDesc := range []string{"Compact ws/tool wire desc.", "Compact wsflow/tool wire desc."} {
			nsVisible := makeVisible(wireDesc, map[string]any{"type": "integer", "minimum": 1})
			nsDetail, ok := toolCatalogDetailWith(nsVisible, BriefCatalogOptions{Namespace: "wsflow"}, lookup)
			if !ok {
				t.Fatal("namespaced lookup failed")
			}
			if nsDetail.Description != "Full wsflow/tool prose for wsflow/doc." {
				t.Fatalf("wireDesc=%q enriched ns description = %q", wireDesc, nsDetail.Description)
			}
			if nsDetail.Parameters[0].Description != "Detailed wsflow/param docs." {
				t.Fatalf("wireDesc=%q enriched ns param = %q", wireDesc, nsDetail.Parameters[0].Description)
			}
		}

		// Runtime-rewritten visible tool and param descriptions take precedence over static enrichment.
		rewritten := makeVisible("Runtime worker tool desc.", map[string]any{"type": "integer", "minimum": 1, "description": "Runtime worker param desc."})
		rewrittenDetail, ok := toolCatalogDetailWith(rewritten, BriefCatalogOptions{}, lookup)
		if !ok {
			t.Fatal("rewritten lookup failed")
		}
		if rewrittenDetail.Description != "Runtime worker tool desc." {
			t.Fatalf("runtime tool desc lost precedence: %q", rewrittenDetail.Description)
		}
		if rewrittenDetail.Parameters[0].Description != "Runtime worker param desc." {
			t.Fatalf("runtime param desc lost precedence: %q", rewrittenDetail.Parameters[0].Description)
		}
		if !reflect.DeepEqual(rewrittenDetail.Parameters[0].Schema, map[string]any{"type": "integer", "minimum": 1, "description": "Runtime worker param desc."}) {
			t.Fatalf("rewritten param schema changed: %#v", rewrittenDetail.Parameters[0].Schema)
		}
	})
}

func TestRenderBriefCatalogCatalogReturn(t *testing.T) {
	t.Parallel()

	entries := map[string]ToolCatalogEntry{
		"fixture.tagged": {
			Name:          "fixture.tagged",
			TSPath:        "ws.fixture.tagged",
			Tier:          ToolTierCore,
			Brief:         "Tagged fixture tool.",
			ReturnType:    "Record<string, unknown>",
			CatalogReturn: "{ id: string; count?: number }",
			Params: []ToolCatalogParam{
				{Name: "id", TSType: "string", Optional: false},
				{Name: "session_key", TSType: "string", Optional: false},
			},
		},
		"fixture.untagged": {
			Name:       "fixture.untagged",
			TSPath:     "ws.fixture.untagged",
			Tier:       ToolTierCore,
			Brief:      "Untagged fixture tool.",
			ReturnType: "Record<string, unknown>",
		},
		"fixture.delete": {
			Name:          "fixture.delete",
			TSPath:        "ws.fixture.delete",
			Tier:          ToolTierCore,
			Brief:         "Keyword tagged fixture tool.",
			ReturnType:    "Record<string, unknown>",
			CatalogReturn: "{ deleted: boolean }",
		},
	}
	lookup := func(name string) (ToolCatalogEntry, bool) {
		e, ok := entries[name]
		return e, ok
	}
	visible := []map[string]any{
		{
			"name":        "fixture.tagged",
			"description": "Tagged.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":          map[string]any{"type": "string"},
					"session_key": map[string]any{"type": "string"},
				},
				"required": []string{"id", "session_key"},
			},
		},
		{
			"name":        "fixture.untagged",
			"description": "Untagged.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "fixture.delete",
			"description": "Delete.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}

	rendered := renderBriefCatalogWith(visible, BriefCatalogOptions{}, lookup)
	for _, want := range []string{
		"export function tagged(args: { id: string }): { id: string; count?: number };",
		"export function untagged(): Record<string, unknown>;",
		"function __tool_delete(): { deleted: boolean };",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("missing %q in brief catalog:\n%s", want, rendered)
		}
	}

	detail, ok := toolCatalogDetailWith(visible[0], BriefCatalogOptions{}, lookup)
	if !ok {
		t.Fatal("missing tagged detail")
	}
	if detail.CatalogReturn != "{ id: string; count?: number }" {
		t.Fatalf("detail.CatalogReturn = %q", detail.CatalogReturn)
	}
	if detail.ReturnType != "Record<string, unknown>" {
		t.Fatalf("detail.ReturnType = %q", detail.ReturnType)
	}
	wantSig := "ws.fixture.tagged(args: { id: string; session_key: string }): Record<string, unknown>;"
	if detail.Signature != wantSig {
		t.Fatalf("detail.Signature = %q, want %q", detail.Signature, wantSig)
	}
	payload := docDetailPayload(detail)
	if payload["signature"] != wantSig || payload["return_type"] != "Record<string, unknown>" {
		t.Fatalf("docDetailPayload leaked CatalogReturn: %#v", payload)
	}
}

func TestToolCatalogCatalogReturnTypeScriptSyntax(t *testing.T) {
	t.Parallel()

	tsc, err := exec.LookPath("tsc")
	if err != nil {
		t.Skip("local tsc is unavailable")
	}
	entries := map[string]ToolCatalogEntry{
		"fixture.auto_list": {
			Name:          "fixture.auto_list",
			TSPath:        "ws.fixture.auto_list",
			Tier:          ToolTierCore,
			Brief:         "Auto shallow list.",
			ReturnType:    "Record<string, unknown>[]",
			CatalogReturn: "{ a: string; b?: number[] | null; c: Record<string, unknown> | null; d: unknown[] }[]",
			Params:        []ToolCatalogParam{{Name: "limit", TSType: "number", Optional: true}},
		},
		"fixture.explicit_union": {
			Name:          "fixture.explicit_union",
			TSPath:        "ws.fixture.explicit_union",
			Tier:          ToolTierCore,
			Brief:         "Explicit union shape.",
			ReturnType:    "Record<string, unknown>[] | Record<string, unknown>",
			CatalogReturn: `{ kind: "single"; id: string; tags?: string[] } | { kind: "batch"; items: unknown[]; count: number }`,
			Params:        []ToolCatalogParam{{Name: "id", TSType: "string", Optional: true}},
		},
	}
	lookup := func(name string) (ToolCatalogEntry, bool) {
		e, ok := entries[name]
		return e, ok
	}
	visible := []map[string]any{
		{
			"name":        "fixture.auto_list",
			"description": "Auto shallow list.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"limit": map[string]any{"type": "integer"}},
			},
		},
		{
			"name":        "fixture.explicit_union",
			"description": "Explicit union shape.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": map[string]any{"type": "string"}},
			},
		},
	}
	dir := t.TempDir()
	catalog := renderBriefCatalogWith(visible, BriefCatalogOptions{}, lookup)
	catalogPath := filepath.Join(dir, "catalog.d.ts")
	if err := os.WriteFile(catalogPath, []byte(catalog), 0600); err != nil {
		t.Fatal(err)
	}
	caller := filepath.Join(dir, "caller.ts")
	callerSrc := `const list = ws.fixture.auto_list({ limit: 5 });
const item = list[0];
const a: string = item.a;
const b: number[] | null | undefined = item.b;
const c: Record<string, unknown> | null = item.c;
const d: unknown[] = item.d;
const res = ws.fixture.explicit_union({});
const picked: string | number = res.kind === "single" ? res.id : res.count;
void a;
void b;
void c;
void d;
void picked;
`
	if err := os.WriteFile(caller, []byte(callerSrc), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(tsc, "--noEmit", "--strict", "--target", "ES2022", catalogPath, caller)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("CatalogReturn fixture TypeScript: %v\n%s\ncatalog:\n%s", err, output, catalog)
	}
}

func TestToolCatalogJSONReturnContracts(t *testing.T) {
	t.Parallel()

	structured := strings.Fields("compact git.status git.diff git.log git.commit git.merge git.merge_plan git.merge_base git.resolve_impl_branch git.followups worktree.acquire worktree.release worktree.remove worktree.list tickets.query tickets.verify agent.spawn agent.spawn_playbook agent.interrupt agent.list agent.tiers agent.decide_approval agent.spawn_batch agent.collection_release mailbox.send mailbox.recv mailbox.history mailbox.read mailbox.recipients mailbox.lookup_peers mailbox.workspace_peers note.query note.write config.resolve_agent config.get config.list config.tune review.marker review.receipt todo.read tickets.acquire tickets.release rationale.query api.list runtime.read session.children session.request_hire session.open_card session.roster http_auth.request_secret session.list_user_commands session.register_user_command session.unregister_user_command tracker.query wiki.query wiki.update cron studio.std_list studio.unpack studio.materialize studio.inspect studio.preview studio.capture curl curl.result curl.list curl.stop daemon.curl daemon.tabs daemon.dom daemon.ui daemon.screenshot daemon.request_permission daemon.highlight daemon.monitor conv.sessions conv.search conv.history conv.read conv.reveal conv.board conv.workspace ext.chat.propose_message ext.chat.propose_reaction ext.chat.list_linked_mail_drafts ext.chat.get_linked_mail_draft ext.chat.propose_mail_draft_edit")
	for _, name := range structured {
		entry, ok := ToolCatalogMetadata(name)
		if !ok || entry.ReturnType == "string" {
			t.Errorf("%s JSON payload must have a structured return type", name)
		}
	}
	for _, name := range []string{"ext.chat.list_conversations", "ext.chat.get_messages", "ext.chat.search", "studio.std_read", "tracker.update", "tracker.show", "tracker.ui", "review.stamp", "companion.speak", "companion.face", "companion.motion"} {
		entry, ok := ToolCatalogMetadata(name)
		if !ok || entry.ReturnType != "string" {
			t.Errorf("%s returns text, got %q", name, entry.ReturnType)
		}
	}
}

// An optional local compiler validates both the authoring vocabulary and the
// actual injected declarations, including keyword properties such as memo.delete.
func TestToolCatalogTypeScriptSyntax(t *testing.T) {
	t.Parallel()

	tsc, err := exec.LookPath("tsc")
	if err != nil {
		t.Skip("local tsc is unavailable")
	}
	cmd := exec.Command(tsc, "--noEmit", "-p", "toolsot/tsconfig.json")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("SoT TypeScript: %v\n%s", err, output)
	}
	dir := t.TempDir()
	catalog := RenderBriefCatalog(tools(), BriefCatalogOptions{})
	catalogPath := filepath.Join(dir, "catalog.d.ts")
	if err := os.WriteFile(catalogPath, []byte(catalog), 0600); err != nil {
		t.Fatal(err)
	}
	caller := filepath.Join(dir, "caller.ts")
	if err := os.WriteFile(caller, []byte("ws.memo.delete({id:\"example\"});\nws.memo.add({text:\"example\"});\nws.ext.chat.search({query:\"example\"});\nws.curl({url:\"https://example.test/\",wait_sec:0,async:true});\nws.curl.result({curl_job_id:\"example\"});\nws.curl.list();\nws.curl.stop({curl_job_id:\"example\"});\nws.route.resolve_implement({target:{kind:\"ticket\",ticket_path:\"ai-docs/tickets/ready/example.md\"},policy:{}});\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(tsc, "--noEmit", "--strict", "--target", "ES2022", catalogPath, caller)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("rendered TypeScript: %v\n%s", err, output)
	}
}

func TestToolCatalogPreservesRootAdditionalProperties(t *testing.T) {
	t.Parallel()

	routeTool, ok := generatedToolDefByName("route.resolve_implement")
	if !ok {
		t.Fatal("missing route.resolve_implement")
	}
	detail, ok := ToolCatalogDetailForTool(routeTool, BriefCatalogOptions{})
	if !ok {
		t.Fatal("missing catalog detail for route.resolve_implement")
	}
	if !strings.Contains(detail.Signature, "[key: string]: unknown") {
		t.Fatalf("detail signature lost root additionalProperties: %s", detail.Signature)
	}
	brief := RenderBriefCatalog([]map[string]any{routeTool}, BriefCatalogOptions{})
	if !strings.Contains(brief, "function resolve_implement(args?: { params?: Record<string, unknown>; [key: string]: unknown }): string;") {
		t.Fatalf("brief catalog lost root additionalProperties:\n%s", brief)
	}

	docTool, ok := generatedToolDefByName("doc")
	if !ok {
		t.Fatal("missing doc")
	}
	docDetail, ok := ToolCatalogDetailForTool(docTool, BriefCatalogOptions{})
	if !ok {
		t.Fatal("missing catalog detail for doc")
	}
	if strings.Contains(docDetail.Signature, "[key: string]:") {
		t.Fatalf("closed-schema tool unexpectedly emitted index signature: %s", docDetail.Signature)
	}

	// Synthetic schema with zero named parameters and open additionalProperties.
	openTool := map[string]any{
		"name":        "route.resolve_implement",
		"description": "open test",
		"inputSchema": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": true,
		},
	}
	openDetail, ok := ToolCatalogDetailForTool(openTool, BriefCatalogOptions{})
	if !ok || openDetail.Signature != "ws.route.resolve_implement(args?: { [key: string]: unknown }): string;" {
		t.Fatalf("unexpected open-only signature: ok=%v sig=%q", ok, openDetail.Signature)
	}
}

func TestStudioCaptureStaysOutOfRuntimeInventory(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../agents-plugin-wsflow/runtime.json")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"studio.capture"`)) || bytes.Contains(data, []byte(`"studio.view_attachment"`)) {
		t.Fatal("role-gated studio.capture must stay out of the shipped runtime inventory")
	}
}

func TestTicketsQueryCatalogSignature(t *testing.T) {
	t.Parallel()

	meta, ok := ToolCatalogMetadata("tickets.query")
	if !ok || meta.ReturnType != "Record<string, unknown>[] | Record<string, unknown>" {
		t.Fatalf("ticket discovery/point signature: %+v", meta)
	}
	var queryTools []map[string]any
	for _, tool := range tools() {
		if tool["name"] == "tickets.query" {
			queryTools = append(queryTools, tool)
		}
	}
	rendered := RenderBriefCatalog(queryTools, BriefCatalogOptions{Tiers: []ToolTier{ToolTierCore}, Aliases: map[string]string{"tickets.query": "tickets_query"}})
	// fields can omit even the identity keys on either result branch.
	const row = "{ stem?: string; path?: string; status?: string; title?: string }"
	if !strings.Contains(rendered, "function tickets_query(") || !strings.Contains(rendered, "): "+row+"[] | "+row+";") {
		t.Fatal(rendered)
	}
	detail, ok := ToolCatalogDetailForTool(queryTools[0], BriefCatalogOptions{})
	if !ok || !strings.Contains(formatDocDetail(detail), strings.Join(ticketQueryAllowedFields, ", ")) {
		t.Fatal("tickets.query detail must list all selectable fields")
	}
}

func TestCompactDescriptorHasNoAgendaPreSave(t *testing.T) {
	t.Parallel()

	tool := compactTool()
	desc, _ := tool["description"].(string)
	meta, ok := ToolCatalogMetadata("compact")
	if !ok {
		t.Fatal("missing compact catalog metadata")
	}
	for _, field := range []struct {
		label string
		text  string
	}{
		{"description", desc},
		{"brief", meta.Brief},
	} {
		if field.text == "" {
			t.Fatalf("compact %s is empty", field.label)
		}
		if strings.Contains(strings.ToLower(field.text), "agenda") {
			t.Fatalf("compact %s unexpectedly mentions agenda pre-save: %q", field.label, field.text)
		}
	}
}

func TestWhiteboardExecutorCatalog(t *testing.T) {
	t.Parallel()

	defs := generatedToolDefsByNames(whiteboardExecuteTool, whiteboardExploreTool)
	if len(defs) != 2 {
		t.Fatalf("executor catalog tools = %d, want 2", len(defs))
	}
	for _, tool := range defs {
		detail, ok := ToolCatalogDetailForTool(tool, BriefCatalogOptions{Namespace: "wsflow"})
		if !ok {
			t.Fatal(tool["name"])
		}
		doc := formatDocDetail(detail)
		if strings.Contains(detail.Brief+doc, "whiteboard.query") {
			t.Errorf("%s directs opted-in leads to a hidden tool", detail.Name)
		}
		if detail.Name != whiteboardExecuteTool {
			continue
		}
		schema := tool["inputSchema"].(map[string]any)
		properties := schema["properties"].(map[string]any)
		intents := properties["intents"].(map[string]any)
		additional := catalogSchemaMap(intents["additionalProperties"])
		if intents["type"] != "object" || additional["type"] != "string" {
			t.Fatalf("execute intents must map keys to strings: %v", intents)
		}
		wire, surface, err := maxToolSchemaDefinitionSize(tool)
		if err != nil || wire > toolSchemaByteCap || detail.Tier != ToolTierCore || len(detail.Brief) > 80 {
			t.Errorf("execute tier %d, brief %d B, wire %d B (%s), %v", detail.Tier, len(detail.Brief), wire, surface, err)
		}
		t.Logf("execute brief %d B, largest wire %d B (%s)", len(detail.Brief), wire, surface)
		assertReturnShapeValue(t, detail.Name, boardExecuteResult{Status: "in_flight", RequestID: "req"})
		assertReturnShapeValue(t, detail.Name, populatedReturnShapeValue(boardExecuteResult{}))
		for _, field := range []string{"[A-Za-z0-9_-]{1,48}", "24 KiB", "60 seconds", "in_flight", "partial", "request_id: string", "ids?: number[]", "panels?: string[]", "entries?: string[]", "report?: string", "board_index?: boardIndexSnapshot", "one topic brief or one item/action per key", "one key per topic", "per item or action when per-ask attribution matters", "You own facts, decisions and topic routing/splitting", "Request-bound inbox inputs", "unavailable for quotation", "Noop means no committed change", "check the optional report", "max 4096 bytes", "max 15 topics and 4096 bytes", "no panel or entry bodies"} {
			if !strings.Contains(doc, field) {
				t.Errorf("execute doc missing %q", field)
			}
		}
		if strings.Contains(doc, "invalid reports") {
			t.Errorf("execute doc still mentions invalid reports:\n%s", doc)
		}
	}
}

// Exercise real dispatch twice. Each transport gets its own repository so a
// previous stamp or staged ticket cannot turn a successful write into a no-op.
func TestTicketReviewAgentSchemaParity(t *testing.T) {
	for _, transport := range []string{"direct", "do"} {
		t.Run(transport, func(t *testing.T) {
			f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
			mustWrite(t, f.root, "AGENTS.md", "# AGENTS.md\n\n## Workflow\n\n### Review Policy\nreview-track: develop\n")
			runGit(t, f.root, "add", "AGENTS.md")
			runGit(t, f.root, "commit", "-m", "seed")
			runGit(t, f.root, "branch", "-M", "develop")
			head := strings.TrimSpace(string(runGitOutput(t, f.root, "rev-parse", "HEAD")))
			call := func(name string, args map[string]any, wantErr string) string {
				t.Helper()
				var resp response
				if transport == "do" {
					resp = runDo(t, f.server, f.key, "return ws."+name+"("+catalogLiteral(args)+");")
					if wantErr != "" {
						wantErr = "expected enum"
					}
				} else {
					if toolDeclaresSessionKey(name) {
						args["session_key"] = f.key
					}
					resp = f.server.callTool(context.Background(), doRequest(json.RawMessage("1"), name, args, nil))
				}
				out := doResponseText(resp)
				if responseIsError(resp) != (wantErr != "") || !strings.Contains(out, wantErr) || out == "" {
					t.Fatalf("%s: want error %q, got %q", name, wantErr, out)
				}
				return out
			}

			for _, name := range []string{"tickets.template", "tickets.checklist"} {
				for _, kind := range []string{"feat", "bug", "refactor", "chore", "research", "epic", " feat "} {
					args := map[string]any{"type": kind}
					if name == "tickets.checklist" {
						args["phase"] = "intent"
					}
					wantErr := ""
					if kind == " feat " {
						wantErr = "unknown ticket type"
					}
					call(name, args, wantErr)
				}
			}
			for _, verdict := range []string{"pass", " pass "} {
				wantErr := ""
				if verdict != "pass" {
					wantErr = "unknown verdict"
				}
				call("review.stamp", map[string]any{"base": head, "head": head, "verdict": verdict}, wantErr)
			}

			call("tickets.create_empty", map[string]any{"stem": "feat-contract", "initial_state": " idea "}, "")
			rows := call("tickets.query", map[string]any{"format": " Json ", "fields": []string{"stem"}, "statuses": []string{"idea", "wip", ".done", ".dropped"}}, "")
			var tickets []struct{ Stem string }
			if err := json.Unmarshal([]byte(rows), &tickets); err != nil || len(tickets) != 1 || !strings.HasSuffix(tickets[0].Stem, "-feat-contract") {
				t.Fatalf("projected tickets: %s (%v)", rows, err)
			}
			stem := tickets[0].Stem
			call("tickets.move", map[string]any{"stem": stem, "to": " todo "}, "")
			call("tickets.close", map[string]any{"stem": stem, "status": " dropped "}, "")

			if transport == "do" {
				summary := call("agent.list", map[string]any{"format": " "}, "")
				if !strings.Contains(summary, `"active"`) {
					t.Fatalf("blank format must inject compact JSON: %s", summary)
				}
			}
			array := call("agent.list", map[string]any{"format": " Json "}, "")
			if !strings.HasPrefix(strings.TrimSpace(array), "[") {
				t.Fatalf("explicit JSON must return the full array: %s", array)
			}
			grant := call("agent.grant", map[string]any{
				"address": "id:kid", "authority": "", "format": " JSON ",
				"extra_paths": []any{map[string]any{"path": f.root, "access": "read"}},
			}, "")
			if !json.Valid([]byte(grant)) || !strings.Contains(grant, "id:kid") {
				t.Fatalf("grant: %s", grant)
			}
		})
	}
}

// ws/doc overview searches tool prose, not parameter names or descriptions.
func TestTicketReviewPathDocSearch(t *testing.T) {
	f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
	for _, tc := range []struct{ namespace, query, tools string }{
		{"tickets", "ownership index", "close move acquire release index_init"},
		{"tickets", "dangerously_override_lease_status", "close move acquire"},
		{"tickets", "set_assignee", "create_empty"},
		{"tickets", "guardrails", "verify"},
		{"tickets", "sage-review", "create_empty move sage_gate sage_stamp verify"},
		{"review", "review-watermark", "marker stamp"},
		{"review", "debt-reset", "stamp"},
		{"path", "review", "generate"},
		{"path", "report", "generate"},
		{"path", "prompt", "generate"},
		{"path", "ai-docs/.plans/", "generate"},
		{"path", "SharedDir/docs", "generate"},
	} {
		list := docList(t, f.server, f.key, map[string]any{"namespace": tc.namespace, "query": tc.query})
		for _, tool := range strings.Fields(tc.tools) {
			name := tc.namespace + "." + tool
			if !slices.ContainsFunc(list.Tools, func(e docEntry) bool { return e.CanonicalName == name }) {
				t.Errorf("doc query %q no longer finds %s", tc.query, name)
			}
		}
	}
}
