package mcp

import (
	"bytes"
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
	assertCompactSchema(t, compactTool(), "compactTool")
}

func TestGeneratedToolsMutationIsolation(t *testing.T) {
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

const coreCatalogNames = "git.status git.diff git.log git.commit git.merge git.merge_plan git.merge_base git.resolve_impl_branch git.followups worktree.acquire worktree.release worktree.list worktree.remove tickets.query tickets.move tickets.close tickets.create_empty tickets.template tickets.verify tickets.sage_gate tickets.sage_stamp agent.spawn agent.spawn_playbook agent.interrupt agent.list playbook.read playbook.render mailbox.send mailbox.recv mailbox.history mailbox.read mailbox.recipients whiteboard.query whiteboard.read_referenced agenda.set agenda.list agenda.clear todo.list todo.check todo.add note.query note.write workflow_manual workflow_state config.resolve_agent compact review.marker review.stamp"

func TestToolCatalogTiersAndBudget(t *testing.T) {
	defs := tools()
	entries := AllToolCatalogMetadata()
	if len(defs) != 175 || len(entries) != len(defs) {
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
	if len(core) != 48 || !slices.Equal(gotCore, core) {
		t.Fatalf("core whitelist:\ngot %v\nwant %v", gotCore, core)
	}
	wantDirect := append(slices.Clone(cutoverExecTools), "doc", "do", "fs.edit", "fs.write", "whiteboard.update", "web.research")
	slices.Sort(wantDirect)
	slices.Sort(direct)
	if len(direct) != 13 || !slices.Equal(direct, wantDirect) {
		t.Fatalf("direct: got %v want %v", direct, wantDirect)
	}
	for _, name := range append(slices.Clone(fsReadToolNames), "web.fetch", extChatListTool, extChatGetTool, extChatSearchTool, extChatMessageTool, extChatReactionTool) {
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
		if !strings.Contains(rendered, "function compact(args?: { hint?: string }): Record<string, unknown>;") {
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
		fullLead := f.server.callDiscoveryTools(f.key, sessionEntry{scope: roleLead, root: f.root}, true)

		for _, tc := range []struct {
			name    string
			visible []map[string]any
			tiers   []ToolTier
			max     int
		}{
			{"standard lead", lead, nil, 28000},
			// On-demand grant tools and the command-card listing add full-catalog signatures;
			// core catalog budgets stay unchanged.
			{"full lead", fullLead, nil, 30000},
			{"Tier 1 lead", lead, []ToolTier{ToolTierCore}, 12000},
			{"worker Tier 1", worker, []ToolTier{ToolTierCore}, 7000},
		} {
			catalog := f.server.renderBriefCatalogForTools(tc.visible, tc.tiers...)
			count := strings.Count(catalog, "function ")
			t.Logf("%s: %d bytes, %d tools", tc.name, len(catalog), count)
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
	})
}

func TestToolCatalogVisibleDetailsAreLossless(t *testing.T) {
	for _, tool := range tools() {
		detail, ok := ToolCatalogDetailForTool(tool, BriefCatalogOptions{})
		if !ok {
			t.Fatal(tool["name"])
		}
		if !reflect.DeepEqual(detail.InputSchema, namespaceValue(tool["inputSchema"], "ws")) {
			t.Fatalf("%s lost schema metadata", detail.Name)
		}
		if detail.Description != tool["description"] {
			t.Fatalf("%s lost description", detail.Name)
		}
		props := catalogSchemaMap(detail.InputSchema["properties"])
		if len(detail.Parameters) != len(props) {
			t.Fatalf("%s lost parameters", detail.Name)
		}
		for _, param := range detail.Parameters {
			if !reflect.DeepEqual(param.Schema, catalogSchemaMap(props[param.Name])) {
				t.Fatalf("%s.%s lost rules", detail.Name, param.Name)
			}
		}
	}
	unknown := map[string]any{"name": "not.registered"}
	if _, ok := ToolCatalogDetailForTool(unknown, BriefCatalogOptions{}); ok {
		t.Fatal("unknown details")
	}
}

func TestToolCatalogJSONReturnContracts(t *testing.T) {
	structured := strings.Fields("compact git.status git.diff git.log git.commit git.merge git.merge_plan git.merge_base git.resolve_impl_branch git.followups worktree.acquire worktree.release worktree.remove worktree.list tickets.query tickets.verify agent.spawn agent.spawn_playbook agent.interrupt agent.list agent.tiers agent.spawn_batch agent.collection_release mailbox.send mailbox.recv mailbox.history mailbox.read mailbox.recipients mailbox.lookup_peers mailbox.workspace_peers note.query note.write config.resolve_agent config.get config.list config.tune review.marker todo.read tickets.acquire tickets.release rationale.query api.list runtime.read session.children session.request_hire session.roster session.list_user_commands session.register_user_command session.unregister_user_command tracker.query wiki.query wiki.update cron studio.std_list studio.unpack studio.materialize studio.inspect studio.preview studio.capture daemon.curl daemon.tabs daemon.dom daemon.ui daemon.screenshot daemon.request_permission daemon.highlight daemon.monitor conv.sessions conv.search conv.history conv.read conv.reveal conv.board conv.workspace ext.chat.propose_message ext.chat.propose_reaction")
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
	if err := os.WriteFile(caller, []byte("ws.memo.delete({id:\"example\"});\nws.memo.add({text:\"example\"});\nws.ext.chat.search({query:\"example\"});\nws.route.resolve_implement({target:{kind:\"ticket\",ticket_path:\"ai-docs/tickets/ready/example.md\"},policy:{}});\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(tsc, "--noEmit", "--strict", "--target", "ES2022", catalogPath, caller)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("rendered TypeScript: %v\n%s", err, output)
	}
}

func TestToolCatalogPreservesRootAdditionalProperties(t *testing.T) {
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
	data, err := os.ReadFile("../../../agents-plugin-wsflow/runtime.json")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"studio.capture"`)) || bytes.Contains(data, []byte(`"studio.view_attachment"`)) {
		t.Fatal("role-gated studio.capture must stay out of the shipped runtime inventory")
	}
}

func TestTicketsQueryCatalogSignature(t *testing.T) {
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
	if !strings.Contains(rendered, "function tickets_query(") || !strings.Contains(rendered, "): Record<string, unknown>[] | Record<string, unknown>;") {
		t.Fatal(rendered)
	}
}

func TestCompactDescriptorHasNoAgendaPreSave(t *testing.T) {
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
		if !strings.Contains(field.text, "compaction") {
			t.Fatalf("compact %s missing compaction text: %q", field.label, field.text)
		}
		if strings.Contains(field.text, "agenda.set") || strings.Contains(field.text, "agenda.clear") || strings.Contains(field.text, "agenda") {
			t.Fatalf("compact %s unexpectedly mentions agenda pre-save: %q", field.label, field.text)
		}
	}
}
