package mcp

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func checkSidecarText(t *testing.T, source, text string, citation bool) {
	t.Helper()
	for _, recipe := range []string{"xml recipe", "# View recipes"} {
		if strings.Contains(text, recipe) {
			t.Errorf("%s leaked recipe text %q", source, recipe)
		}
	}
	for _, raw := range []string{"wb:", "whiteboard.update", "whiteboard.query", "whiteboard_update", "whiteboard_query", "<ws:view", "Whiteboard XML Quick-Card", lineDiscussionNoCounter} {
		if at := strings.Index(text, raw); at >= 0 {
			t.Errorf("%s retained %q near %q", source, raw, text[max(0, at-35):min(len(text), at+60)])
		}
	}
	lines := 0
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "ws:wref") {
			continue
		}
		lines++
		if len(line) != 342 || strings.Count(line, "<ws:wref ") != 6 {
			t.Errorf("%s citation line (%d bytes): %s", source, len(line), line)
		}
		for _, form := range []string{`<ws:wref q="12"/>`, `<ws:wref p="3"/>`, `<ws:wref topic="rollout"/>`, `<ws:wref e="12"/>`, `<ws:wref topic="rollout" panel="state"/>`, `<ws:wref p="3">the rollout plan</ws:wref>`} {
			if !strings.Contains(line, form) {
				t.Errorf("%s lacks %s", source, form)
			}
		}
	}
	if lines > 1 || (lines == 1) != citation {
		t.Errorf("%s: got %d citation lines, want citation=%v", source, lines, citation)
	}
}

func checkSidecarCatalog(t *testing.T, text string, on, sanitized bool) {
	t.Helper()
	_, board, ok := strings.Cut(text, "namespace whiteboard {")
	board, _, _ = strings.Cut(board, "\n  }")
	prefix, explore := "", "ws.whiteboard.explore —"
	if sanitized {
		board, prefix, explore, ok = text, "whiteboard_", "ws.whiteboard_explore —", true
	}
	if !ok || !strings.Contains(text, explore) || strings.Contains(board, "function "+prefix+"execute(") != on || strings.Contains(board, "function "+prefix+"query(") == on || on && strings.Contains(board, "function "+prefix+"update(") {
		t.Errorf("board catalog opt-in %v, sanitized %v, explore %v", on, sanitized, strings.Contains(text, explore))
	}
}

// Use the actual lead instruction file, including runner addenda. The in-memory
// holder substitutes for each transport, including Werk's private durable loop.
func TestWhiteboardSidecarLeadPrompts(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendAgy, wsagent.BackendWerk, wsagent.BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			f := newExecuteRecovery(t)
			reg := wsagent.BuiltinBackendRegistrations()[backend]
			reg.Backend = executeLeadBackend{f.backend}
			reg.ProcessKind = wsagent.ProcessExternal
			f.opts.Backends = map[string]wsagent.BackendRegistration{backend: reg}
			if backend != wsagent.BackendClaude {
				f.opts.Backends[wsagent.BackendClaude] = f.host.BackendRegistrations()[wsagent.BackendClaude]
			}
			f.opts.Holders = lifecycleHolders{}
			render := func(key string) HostedRender {
				return HostedRender{Harness: reg.ManualHarness, PlaybookCommands: reg.PlaybookCommands, PreferNativeSubagent: reg.PreferNativeSubagent, ResolveLeadSubagent: reg.ResolveLeadSubagent, ToolNameScheme: reg.ToolNameScheme, CallFallback: reg.CallFallback, DirectTools: reg.DirectTools, Boards: f.boards, Records: f.host.Runner, Conversation: wsmailbox.ReplyID(key)}
			}
			f.opts.LeadManual = func(_, dir, key string) (string, error) { return RenderLeadManual(os.Environ(), dir, render(key), key) }
			f.opts.RestoreBundle = func(_, dir, key string, cause wsagent.RestoreCause, children []wsagent.AgentChild) (string, error) {
				return RenderHostedRestoreBundle(os.Environ(), dir, render(key), key, string(cause), children)
			}
			f.opts.ReserveWhiteboardSidecarChange = func(key string) (func(), error) { return f.boards.ReserveWhiteboardSidecarChange(key) }
			f.restart(t)
			lead, err := f.host.CreateLead(backend, f.root, wsagent.LeadOptions{})
			if err != nil || lead.WhiteboardSidecar {
				t.Fatalf("create: %v", err)
			}
			key := f.row(t, lead.ID).WSKey
			s := NewServerWithOptions(ServerOptions{
				Root: f.root, Version: "test", Harness: backend, BoardOwner: true, Boards: f.boards,
				Conversation: lead.ID, Agents: f.host, RecordReader: f.host, CallerBinding: f.host.Runner,
				Env: append(os.Environ(), envHostedSession+"=1", envHostedSessionKey+"="+key),
			})
			t.Cleanup(func() { s.Close(); joinDashboardNudges(t, s) })
			enableCatalogMode(t, s, key)
			setGlobalConfigForTest(t, s, key, whiteboardKnobKey+".all", "on")
			graph, err := s.tierGraph(s.sessionConfigOptions(key))
			if err != nil {
				t.Fatal(err)
			}
			route, err := graph.Resolve(whiteboardExecutorPlaybook+":medium", backend, backend)
			if err != nil || wsagent.TierRuntimeHarness(route.Harness) != backend || route.Size != "medium" {
				t.Errorf("executor route: %s %v", route.Trace(), err)
			}
			if _, err := f.host.Send(lead.ID, "start"); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "lead launch", func() (bool, string) {
				st, err := f.host.Get(lead.ID)
				return len(f.backend.snapshot()) > 0 || st.Error != "", fmt.Sprint(st.Status, err)
			})
			if len(f.backend.snapshot()) == 0 {
				st, _ := f.host.Get(lead.ID)
				t.Fatalf("launch: %s", st.Error)
			}
			first := receiveMCPResearch(t, "lead", f.backend.started)
			wstestutil.WaitSignal(t, "first input", first.proc.inputSent)
			read := func(start mcpResearchStart) string {
				t.Helper()
				b, err := os.ReadFile(start.spec.Instructions)
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			before := read(first)
			sanitized := reg.ToolNameScheme == wsagent.ToolNameSchemeSanitize
			live := func(on bool) {
				t.Helper()
				entry, found := s.lookupSession(key)
				block, _, _ := s.codeModeCatalog(key, entry, found)
				checkSidecarCatalog(t, block, on, sanitized)
				names := discoveryToolNames(s.codeModeDiscoveryTools(key, entry, found))
				for name, want := range map[string]bool{whiteboardExecuteTool: on, whiteboardExploreTool: true, "whiteboard.query": !on, "whiteboard.update": !on} {
					_, denial := s.sessionToolAccess(name, key, entry)
					if names[s.connectionDescriptor().aliases.advertised(name)] != want || (denial == "") != want {
						t.Errorf("mode %v: %s discovery/access mismatch (denial %q)", on, name, denial)
					}
				}
			}
			checkSidecarCatalog(t, before, false, sanitized)
			live(false)
			_, full, ok := strings.Cut(before, "\n### Whiteboard\n")
			full, _, _ = strings.Cut(full, "\n## Session Key\n")
			if !ok || !strings.Contains(full, "<wb:topic") || !strings.Contains(before, "<ws:view") || !strings.Contains(before, "<wb:floor") || strings.Contains(before, "/whiteboard.execute") {
				t.Fatal("legacy prompt lost board authoring or acquired executor")
			}
			first.proc.reply("ready")
			wstestutil.Wait(t, "idle before activation", func() (bool, string) {
				st, err := f.host.Get(lead.ID)
				return err == nil && st.Status == wsagent.StatusIdle, st.Status
			})
			// Send is a plain composer message. Restore the initial whiteboard-first
			// preference so both prompts include the same unrelated settings.
			if _, err := f.host.SetWhiteboardOnly(lead.ID, true); err != nil {
				t.Fatal(err)
			}
			change := func(on bool) string {
				t.Helper()
				st, err := f.host.SetWhiteboardSidecar(lead.ID, on)
				if err != nil || st.WhiteboardSidecar != on {
					t.Fatalf("set %v: %v", on, err)
				}
				return read(receiveMCPResearch(t, "rotated lead", f.backend.started))
			}
			after := change(true)
			checkSidecarText(t, "instructions", after, true)
			checkSidecarCatalog(t, after, true, sanitized)
			live(true)
			_, guide, ok := strings.Cut(after, "\n## Whiteboard\n")
			guide, _, _ = strings.Cut(guide, "\n## Session Key\n")
			if !ok || strings.Count(guide, "\n- ") != 12 || !strings.Contains(guide, "/whiteboard.execute") || !strings.Contains(guide, "/whiteboard.explore") || !strings.Contains(after, "Use the board's returned discussion IDs") {
				t.Errorf("incorrect guide (%d rules)", strings.Count(guide, "\n- "))
			}
			count := func(body string) int {
				n := 0
				for _, line := range strings.Split(body, "\n") {
					if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "#") {
						n++
					}
				}
				return n
			}
			t.Logf("%s prompt bytes %d -> %d (key %d B), board body nonblank nonheading lines %d -> %d, route %s", backend, len(before), len(after), len(key), count(full), count(guide), route.Trace())
			if len(after) >= len(before) {
				t.Error("prompt did not shrink")
			}
			ticket, err := RenderLeadPlaybook(os.Environ(), f.root, render(key), key, "lead-ticket")
			if err != nil {
				t.Fatal(err)
			}
			if wsrsrc.LeadSectionHashes(after)["lead-ticket"] != sha256.Sum256([]byte(ticket)) || !f.host.InstalledLeadSection(key, "lead-ticket", ticket) {
				t.Error("rendered ticket differs from installed section")
			}
			for _, cause := range []string{"compaction", "restart"} {
				bundle, err := RenderHostedRestoreBundle(os.Environ(), f.root, render(key), key, cause, nil)
				if err != nil {
					t.Fatal(err)
				}
				checkSidecarText(t, cause, bundle, false)
			}
			if reverted := change(false); reverted != before {
				t.Errorf("legacy prompt changed after disable (%d vs %d bytes)", len(reverted), len(before))
			}
			live(false)
		})
	}
}

func TestWhiteboardSidecarPlaybooks(t *testing.T) {
	for _, ns := range []string{"ws", "wsflow"} {
		t.Run(ns, func(t *testing.T) {
			f := newExecuteRecovery(t)
			t.Setenv(envNamespace, ns)
			s, key := f.server, f.key
			ordinaryToolInventory(t, s)
			setGlobalConfigForTest(t, s, key, trackerKnobKey+".all", "on")
			setGlobalConfigForTest(t, s, key, whiteboardKnobKey+".all", "on")
			mcpResearchText(t, executeRPC(context.Background(), s, "config.tune", map[string]any{"key": "prompt.TicketQueueWhiteboard", "harness": "*", "scope": "session", "value": "OLD wb:add whiteboard.query", "session_key": key}), false)
			var xml strings.Builder
			for i := 0; i < 17; i++ {
				fmt.Fprintf(&xml, `<wb:topic name="topic-%02d"><wb:log>summary %d</wb:log></wb:topic>`, i, i)
			}
			seedLeadBoard(t, s, key, xml.String())
			render := HostedRender{Harness: wsagent.BackendAgy, ToolNameScheme: wsagent.ToolNameSchemeSanitize, CallFallback: true, PlaybookCommands: true, Records: f.host, Boards: f.boards, Conversation: wsmailbox.ReplyID(key)}
			// Dashboard commands always use reserved ws. A Codex plugin can use
			// the package namespace in both references and state links.
			if ns == "wsflow" {
				render.Harness = wsagent.BackendCodex
				render.PlaybookCommands = false
				render.CallFallback = false
				render.ToolNameScheme = ""
			}
			checkTracker := func(source, text string) {
				t.Helper()
				if strings.Count(text, "## Command syntax") != 1 || !strings.Contains(text, "tk:") || !strings.Contains(text, "standard XML") {
					t.Errorf("%s missing tracker syntax", source)
				}
			}
			for _, name := range []string{workflowManualPlaybookName, "lead-ticket", "lead-mockup", "lead-coauthor-paged-document", whiteboardPlaybookName, whiteboardExecutorPlaybook, whiteboardExplorePlaybook, trackerPlaybookName} {
				body, err := RenderLeadPlaybook(os.Environ(), f.root, render, key, name)
				if err != nil {
					t.Fatal(err)
				}
				checkSidecarText(t, name, body, name == workflowManualPlaybookName || strings.HasPrefix(name, "whiteboard"))
				if name == trackerPlaybookName || name == workflowManualPlaybookName {
					checkTracker(name, body)
				}
				if name == workflowManualPlaybookName && (!strings.Contains(body, "board_index") || !strings.Contains(body, "executor owns within-topic presentation")) {
					t.Errorf("rendered manual lost board_index routing or presentation ownership")
				}
				if name != trackerPlaybookName && !strings.Contains(body, ns+"/whiteboard.execute") {
					t.Errorf("%s missing %s execute guidance", name, ns)
				}
				if (name == "lead-ticket" || name == workflowManualPlaybookName) && !strings.Contains(body, "reconcile the queue") {
					t.Errorf("%s missing queue replacement", name)
				}
			}
			checkState := func(source, text, namespace string) {
				t.Helper()
				checkSidecarText(t, source, text, source == "workflow_manual")
				if strings.Count(text, "- topic-") != 15 || !strings.Contains(text, "+2 more open topics — call "+namespace+"/whiteboard.explore") {
					t.Errorf("%s missing bounded explore link", source)
				}
			}
			start, err := RenderHostedLeadStartState(os.Environ(), f.root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			checkState("start", start.Text, ns)
			manual, err := RenderLeadManual(os.Environ(), f.root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			checkSidecarText(t, "fallback manual", manual, true)
			checkTracker("fallback manual", manual)
			if render.CallFallback && (!strings.Contains(manual, "whiteboard_execute - ") || !strings.Contains(manual, "whiteboard_explore - ")) {
				t.Error("fallback callable index lacks execute/explore")
			}
			for _, cause := range []string{"compaction", "restart"} {
				if cause == "restart" {
					f.restart(t)
					s = f.server
					render.Boards = f.boards
					render.Records = f.host
				}
				bundle, err := RenderHostedRestoreBundle(os.Environ(), f.root, render, key, cause, nil)
				if err != nil {
					t.Fatal(err)
				}
				checkState(cause, bundle, ns)
			}
			for _, name := range []string{"workflow_state", "workflow_manual"} {
				body := mcpResearchText(t, executeRPC(context.Background(), s, name, map[string]any{"session_key": key}), false)
				if name == "workflow_manual" {
					checkTracker(name, body)
				}
				checkState(name, body, wsagent.ReservedMCPServer)
			}
			// The opt-in restore is metadata-only: the topic appears in the
			// board index, but a user's own summary text never does, even
			// when it mentions removed commands.
			const quote = "User quoted whiteboard.update and wb:add"
			seedLeadBoard(t, s, key, `<wb:topic name="a-quote"><wb:log>`+quote+`</wb:log></wb:topic>`)
			state := mcpResearchText(t, executeRPC(context.Background(), s, "workflow_state", map[string]any{"session_key": key}), false)
			if strings.Contains(state, quote) || !strings.Contains(state, "- a-quote [discussing]") {
				at := strings.Index(state, "a-quote")
				t.Errorf("opt-in state leaked summary text or lost the topic near %q", state[max(0, at-80):min(len(state), at+160)])
			}
		})
	}
}

func TestWhiteboardSidecarDetachedToggle(t *testing.T) {
	f := newExecuteRecovery(t)
	f.opts.ReserveWhiteboardSidecarChange = func(key string) (func(), error) { return f.boards.ReserveWhiteboardSidecarChange(key) }
	f.restart(t)
	s, key := f.server, f.key
	id := wsmailbox.ReplyID(key)
	ordinaryToolInventory(t, s)
	check := func(on bool) {
		t.Helper()
		rec, ok := f.host.RecordByReplyID(id)
		st, err := f.host.Get(id)
		if !ok || err != nil || st.WhiteboardSidecar != on || rec.BoardSidecarEnabled != on || f.row(t, id).BoardSidecarEnabled != on {
			t.Fatalf("mode diverged, want %v: %v", on, err)
		}
		names := sidecarListed(t, s)
		if !names[whiteboardExploreTool] || names[whiteboardExecuteTool] != on || names["whiteboard.update"] == on || names["whiteboard.query"] == on || names[whiteboardLoadTool] == on {
			t.Errorf("wire visibility diverged, mode %v", on)
		}
		entry, found := s.lookupSession(key)
		live, _, _ := s.codeModeCatalog(key, entry, found)
		checkSidecarCatalog(t, live, on, false)
		if on {
			for name, args := range map[string]map[string]any{"whiteboard.update": {"commands": executeCommands}, "whiteboard.query": {}, whiteboardLoadTool: {"path": "absent.zip"}} {
				args["session_key"] = key
				if _, denial := s.sessionToolAccess(name, key, entry); denial == "" || !responseIsError(executeRPC(context.Background(), s, name, args)) {
					t.Fatalf("admitted %s", name)
				}
			}
		} else {
			if !responseIsError(executeRPC(context.Background(), s, whiteboardExecuteTool, executeArgs())) {
				t.Fatal("disabled lead executed")
			}
			mcpResearchText(t, executeRPC(context.Background(), s, "whiteboard.query", map[string]any{"session_key": key}), false)
		}
	}
	set := func(on bool) {
		t.Helper()
		if _, err := f.host.SetWhiteboardSidecar(id, on); err != nil {
			t.Fatal(err)
		}
		check(on)
	}
	check(true)
	set(false)
	if _, err := f.host.SetWhiteboardSidecar(id, true); err == nil || !strings.Contains(err.Error(), "whiteboard_only") {
		t.Fatalf("sidecar enable without whiteboard_only: %v", err)
	}
	check(false)
	if _, err := f.host.SetWhiteboardOnly(id, true); err != nil {
		t.Fatalf("enable whiteboard_only: %v", err)
	}
	set(true)
	release, err := f.boards.ReserveWhiteboardSidecarChange(key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	result := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if !strings.Contains(result.Error, "busy") || len(f.backend.snapshot()) != 0 {
		t.Fatal("execution crossed mode reservation")
	}
	release()
	args := executeArgs()
	args["async"] = true
	call := f.execute(t, context.Background(), args)
	worker := f.worker(t, call)
	f.detach(t, call, worker, false)
	if _, err := f.host.SetWhiteboardSidecar(id, false); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("detached disable: %v", err)
	}
	check(true)
	mcpResearchText(t, worker.update("plan", executeCommands), false)
	worker.proc.reply(`{"plan":"done"}`)
	f.awaitSettlement(t, worker)
	f.bound(t, worker)
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	if on, err := s.bucketedKnobOn(&resolver, key, whiteboardKnobKey); err != nil || on {
		t.Fatalf("executor re-enabled raw board knob: %v", err)
	}
	set(false)
	if f.row(t, id).BoardSidecarKey != worker.key || len(sidecarListed(t, worker.Server)) != 0 || !responseIsError(worker.update("plan", executeCommands)) {
		t.Error("inactive executor lost binding or retained write authority")
	}
	mcpResearchText(t, executeRPC(context.Background(), s, "whiteboard.update", map[string]any{"session_key": key, "commands": `<wb:topic name="legacy"><wb:log>ok</wb:log></wb:topic>`}), false)
	if on, err := s.bucketedKnobOn(&resolver, key, whiteboardKnobKey); err != nil || !on {
		t.Fatalf("legacy update did not activate knob: %v", err)
	}
	set(true)
	if f.row(t, id).BoardSidecarKey != worker.key {
		t.Fatal("activation replaced binding")
	}
}

// Anti-drift contract for the two shipped sidecar prompts. The executor
// prompt's Dispatch/End headings and remembered-context sentence are load-
// bearing for the private router's slicing (whiteboard_router.go); the lead
// guide's raw citation line is asserted byte-exact by checkSidecarText on
// every rendered surface above. Wording changes here must be deliberate.
func TestWhiteboardSidecarExecutorPromptContract(t *testing.T) {
	resources, err := wsrsrc.PackageResources("ws")
	if err != nil {
		t.Fatal(err)
	}
	executor, err := fs.ReadFile(resources, "whiteboard-executor/whiteboard-executor.md")
	if err != nil {
		t.Fatal(err)
	}
	lead, err := (&Server{}).executeGuide(resources)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## Dispatch and updates",
		"## End of dispatch",
		`{{.McpNamespace}}/playbook.read(name: "whiteboard"`,
		`{{.McpNamespace}}/playbook.read(name: "whiteboard-views"`,
		"Reuse remembered board context across dispatches, and confirm",
		"Use only your own `session_key` and only these `{{.McpNamespace}}/` tools:",
		"`playbook.read`, `compact`, plus owning lead `transcript.search`/`transcript.read` only when exposed",
		"On a standalone compaction reminder between dispatches, call `{{.McpNamespace}}/compact` immediately.",
		"make it the final tool call after all `whiteboard.update` writes for that dispatch have committed",
		"Never compact mid-intent, as you could lose verbatim quotes.",
		"you own presentation",
		"When a dispatch advances to a new sub-step or milestone, default to a fresh named panel rather than appending beats to an older panel",
		"reserve same-panel updates for revising the same artifact or an explicit single live state board",
		"more detail inside the current checkpoint is not a new sub-step",
		"keep `<wb:reply>` to 1–2 short sentences (~1 short paragraph; no bullet lists/multi-part breakdowns)",
		"longer/structured/multi-part → `<wb:panel>` (`title`) + brief `<wb:reply>` citing `<ws:wref p=\"...\"/>`, even if a lead intent loosely writes `\"reply\"`",
		"Accepted immutable `wb:reply` length/structure warning: never resend/rewrite/duplicate to clear.",
		"Author unsent content panel-first.",
		"Report unresolved warnings under `## Issues`.",
		"Retry only correctable refusals",
		"never alter facts, numbers, causal edges, decisions, or quotes",
		"never move a request across topics",
		"suspected routing/split mismatches under `## Editorial Notes`",
		"follow `whiteboard` diagram preferences",
		"begin_user_inputs",
		"end_user_inputs",
		"request the quote under `## Issues`",
		"self-heal `<ws:view>` render errors",
		"`## Changes`",
		"`## Editorial Notes`",
		"`## Issues`",
		"max 4096 bytes",
		"no machine-status JSON",
		"Visual-first mapping, real data only:",
		"`v:chart` (Vega-Lite, inline `data.values`) paired with `v:metric`",
		"-> `v:mermaid`",
		"fold hashes, line citations, and deep provenance into `<v:deep>`",
		"Live state panel = compact current snapshot",
		"prune completed/superseded items",
		"Never fabricate numbers or placeholder metrics",
		"with sparse data, compact prose or a short Markdown table is the honest fallback",
		"Before ending a dispatch with no committed change, confirm current board state with at least one `{{.McpNamespace}}/whiteboard.query` in that dispatch",
		"a dispatch with no board tool call, or with failed tool calls and no commit, is reported as `failed`",
		"Open items marked `held: true` (`[held]` in query output) are deferred by the user: leave them unchanged (no patch, tidy, or supersede) unless the intent names them",
		"An intent targeting only held items is a no-change dispatch: confirm them via `{{.McpNamespace}}/whiteboard.query` and note the skip under `## Issues`.",
	} {
		if !strings.Contains(string(executor), want) {
			t.Errorf("shipped executor prompt lost %q", want)
		}
	}
	for _, stale := range []string{"only a plain JSON object", `{"k":"done"`, `"failed: <concise reason>"`, "Use fast `wb:reply` for simple confirmations", "Sparse data: brief prose/table, no invented values/forced diagrams"} {
		if strings.Contains(string(executor), stale) {
			t.Errorf("shipped executor prompt retained strict-report wording %q", stale)
		}
	}
	for _, want := range []string{
		"bounded `board_index` (restore/execute)",
		"You own facts, decisions, topic routing/splitting, and presentation hints; the executor owns within-topic presentation.",
		"Send keyed English `intents` (per topic brief or item/action)",
		"For structured or multi-point briefs, request a panel paired with a brief reply pointing to the panel without repeating its text; keep confirmations and pointers to 1–2 sentences.",
		"Let or hint the executor to open a fresh panel for each new sub-step or milestone instead of pinning later steps to an earlier panel",
		"reserve in-place updates for revising the same artifact or a single live state board",
		"unless the step is only more detail inside the current checkpoint",
		"board inbox inputs attach automatically",
		`<ws:wref topic="rollout" panel="state"/>`,
		`<ws:wref p="3">the rollout plan</ws:wref>`,
	} {
		if !strings.Contains(string(lead), want) {
			t.Errorf("shipped lead whiteboard guide lost %q", want)
		}
	}
	for _, stale := range []string{"ai-docs/", "261219", "(6133)", "(6134)"} {
		if strings.Contains(string(lead), stale) || strings.Contains(string(executor), stale) {
			t.Errorf("shipped sidecar prompt leaked repo-local reference %q", stale)
		}
	}
}

// Topic-splitting rules must survive the compressed sidecar lead fragments,
// and the executor's post-hoc routing warning must stay mandatory without
// becoming a pre-write refusal.
func TestWhiteboardTopicSplittingRules(t *testing.T) {
	resources, err := wsrsrc.PackageResources("ws")
	if err != nil {
		t.Fatal(err)
	}
	read := func(p string) string {
		if p == "lead-workflow-manual/whiteboard-execute.md" {
			guide, err := (&Server{}).executeGuide(resources)
			if err != nil {
				t.Fatal(err)
			}
			return guide
		}
		b, err := fs.ReadFile(resources, p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, p := range []string{
		"lead-workflow-manual/whiteboard-execute.md",
		"lead-workflow-manual/vanilla-whiteboard-execute.md",
	} {
		text := read(p)
		for _, want := range []string{
			"new stem",
			"never onto an ongoing status/tracking topic by default",
			"when unsure, open a new stem",
			"one-sentence",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lost topic-splitting clause %q", p, want)
			}
		}
	}
	executor := read("whiteboard-executor/whiteboard-executor.md")
	for _, want := range []string{
		"Required when a dispatch piles a distinct bug, feature, proposal, or root-cause analysis onto an ongoing status/tracking or unrelated topic",
		"suggest a dedicated topic stem for future turns",
		"commit it where dispatched",
	} {
		if !strings.Contains(executor, want) {
			t.Errorf("executor prompt lost routing warning %q", want)
		}
	}
}

// TestWhiteboardStateTicketHygieneRules pins the restored topic-state and
// ready/ parking rules and the executor's structural-warning relay, which a
// prompt split once dropped silently.
func TestWhiteboardStateTicketHygieneRules(t *testing.T) {
	resources, err := wsrsrc.PackageResources("ws")
	if err != nil {
		t.Fatal(err)
	}
	read := func(p string) string {
		if p == "lead-workflow-manual/whiteboard-execute.md" {
			guide, err := (&Server{}).executeGuide(resources)
			if err != nil {
				t.Fatal(err)
			}
			return guide
		}
		b, err := fs.ReadFile(resources, p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for p, wants := range map[string][]string{
		"lead-workflow-manual/whiteboard-execute.md": {
			"Keep ticketed topics open through discussion, ticketing, and `ready/` promotion",
			"never park an unstarted `ready/` ticket in state `waiting` without an open ask",
			"move the topic to `awaiting-confirmation` with a final `check`",
		},
		"lead-workflow-manual/vanilla-whiteboard-execute.md": {
			"never park an unstarted `ready/` ticket in state `waiting` without an open ask",
		},
		"whiteboard-executor/whiteboard-executor.md": {
			"`warning:` and `info:` lines",
			"`waiting_ready_unstarted`): relay verbatim under `## Issues`",
			"a topic tied to an unstarted `ready/` ticket set to `waiting` without an open ask",
			"relayed structural warnings, state/ticket mismatches",
		},
	} {
		text := read(p)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s lost state/ticket hygiene clause %q", p, want)
			}
		}
	}
}
