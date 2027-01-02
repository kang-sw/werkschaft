package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// The shipped dashboard metadata graph is mode-independent: the full listed
// graph (36 packaged playbook roles minus the tier-hidden implementer redirect,
// + the synthetic decision and prepare roles + 8 groups) stays listed under either workflow
// mode, file-editor carries both modes,
// a SW role carries wsflow only, and modes never serialize into the
// persisted agent.tier_routing schema (strict decode rejects the field).
func TestFileEditorShippedDashboardModesFullGraph(t *testing.T) {
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	view, err := dashboardTierRoutingView(os.DirFS(shippedRsrcRootForTest()), opts, nil, "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("view error = %q", view.Error)
	}
	roles, groups := 0, 0
	for _, node := range view.Nodes {
		switch node.Kind {
		case wsconfig.TierNodeRole:
			roles++
		case wsconfig.TierNodeGroup:
			groups++
			if node.Modes != nil {
				t.Errorf("group %s Modes = %v, want unrestricted (nil)", node.Name, node.Modes)
			}
		}
	}
	// 36 shipped playbook roles - 1 tier-hidden (implementer) + 2 synthetic
	// roles (decision, prepare) = 37 role nodes.
	if roles != 37 || groups != 8 || len(view.Nodes) != 45 {
		t.Fatalf("view nodes = %d total (%d roles, %d groups), want 45 (37 roles, 8 groups)", len(view.Nodes), roles, groups)
	}
	for _, node := range view.Nodes {
		if node.Name == "implementer" {
			t.Fatalf("shipped view lists the tier-hidden implementer card: %+v", node)
		}
	}
	tierViewNode(t, view, "delegate-implementer")
	fileEditor := tierViewNode(t, view, "file-editor")
	if fileEditor.Kind != wsconfig.TierNodeRole || fileEditor.Size != "small" ||
		!reflect.DeepEqual(fileEditor.Modes, []string{"vanilla", "wsflow"}) {
		t.Fatalf("file-editor node = %+v, want small role with both modes", fileEditor)
	}
	if encoded, err := json.Marshal(fileEditor); err != nil || !strings.Contains(string(encoded), `"modes":["vanilla","wsflow"]`) {
		t.Fatalf("file-editor JSON = %s, %v, want additive modes", encoded, err)
	}
	sw := tierViewNode(t, view, "ticket-worker")
	if !reflect.DeepEqual(sw.Modes, []string{"wsflow"}) {
		t.Fatalf("ticket-worker Modes = %v, want [wsflow]", sw.Modes)
	}
	decision := tierViewNode(t, view, wsconfig.DecisionTierRole)
	if !reflect.DeepEqual(decision.Modes, []string{"wsflow", "vanilla"}) {
		t.Fatalf("decision Modes = %v, want both modes", decision.Modes)
	}
	prepare := tierViewNode(t, view, wsconfig.PrepareTierRole)
	if prepare.Kind != wsconfig.TierNodeRole || !reflect.DeepEqual(prepare.Modes, []string{"wsflow", "vanilla"}) {
		t.Fatalf("prepare node = %+v, want role with both modes", prepare)
	}

	// Modes are in-memory discovery metadata: the persisted routing value
	// carries no modes field, and a routing value smuggling one is rejected
	// by the strict decoder older binaries share.
	encoded, err := json.Marshal(wsconfig.TierRouting{Nodes: map[string]map[string]string{"mine": {"*": "file-editor:*"}}})
	if err != nil || strings.Contains(string(encoded), "modes") {
		t.Fatalf("TierRouting JSON = %s, %v, want no modes member", encoded, err)
	}
	if _, err := wsconfig.ParseTierRouting(json.RawMessage(`{"nodes":{"mine":{"*":"file-editor:*"}},"modes":["vanilla"]}`)); err == nil {
		t.Fatal("ParseTierRouting accepted a top-level modes field")
	}
}

// Real shipped file-editor through native playbook.render in both mutable
// workflow modes: role=delegate mints a bounded parented delegate child key
// (the reason empty role was rejected for this playbook), the meta marker
// stays the exact 2-field form with no modes member, delegates=false rides
// its own marker line, and a wsflow-only SW playbook still renders under
// vanilla (discovery filtering never gates explicit renders). Internal
// resources stay refused as public playbooks in both modes.
func TestFileEditorShippedRenderModesMintAndInternalRefusal(t *testing.T) {
	useResourceFixture(t, shippedRsrcRootForTest())
	f := daemonRenderFixture(t)
	resolver := f.s.sessionResolver(f.leadKey, builtinConfigDefaults())

	renderBody := func(name string) string {
		t.Helper()
		lines := renderResponse(t, f.s, f.leadKey, name, codexInitNative, nil)
		body, err := os.ReadFile(lines[0])
		if err != nil {
			t.Fatalf("render %s: %v", name, err)
		}
		return string(body)
	}

	var mintedKey string
	for _, mode := range []string{"vanilla", "wsflow"} {
		if err := resolver.Set(wsconfig.ItemWorkflowMode, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		body := renderBody("file-editor")
		if !strings.Contains(body, "# File Editor") {
			t.Fatalf("file-editor render under %s lost its body:\n%s", mode, body)
		}
		marker := wsagent.PlaybookMetaMarker("file-editor", "delegate")
		if !strings.HasPrefix(body, marker+"\n") {
			t.Fatalf("file-editor render under %s lacks the exact 2-field meta marker %q:\n%.200s", mode, marker, body)
		}
		if strings.Contains(marker, "modes") || strings.Count(marker, "=") != 2 {
			t.Fatalf("meta marker %q is not the unchanged 2-field form", marker)
		}
		if stem, role, ok := wsagent.ParsePlaybookMeta(body); !ok || stem != "file-editor" || role != "delegate" {
			t.Fatalf("ParsePlaybookMeta = (%q, %q, %v)", stem, role, ok)
		}
		if !strings.Contains(body, "\n"+wsagent.PlaybookNoDelegatesMarker+"\n") && !strings.HasSuffix(body, wsagent.PlaybookNoDelegatesMarker+"\n") {
			t.Fatalf("file-editor render under %s lacks the delegates=false marker line:\n%.300s", mode, body)
		}
		if mode == "vanilla" {
			// The bounded parented delegate credential spliced into the
			// native render: a fresh delegate-scoped key whose parent is
			// the lead caller, never the lead key itself.
			_, after, found := strings.Cut(body, "**Your ws session_key: `")
			if !found {
				t.Fatalf("native file-editor render minted no child key:\n%.300s", body)
			}
			mintedKey, _, _ = strings.Cut(after, "`")
			entry, ok := f.s.sessions.lookup(mintedKey)
			if !ok || mintedKey == f.leadKey || entry.scope != roleDelegate || entry.parent != f.leadKey || entry.isTopLevelLead() {
				t.Fatalf("minted identity = %+v (ok=%v), want delegate child of the lead key", entry, ok)
			}
			canon := func(p string) string {
				resolved, err := filepath.EvalSymlinks(p)
				if err != nil {
					return p
				}
				return resolved
			}
			if canon(entry.root) != canon(f.root) {
				t.Fatalf("minted key root = %q, want the session root %q", entry.root, f.root)
			}
		}

		// A wsflow-only SW playbook renders identically under vanilla:
		// mode visibility gates discovery only (T0 for stored refs).
		swBody := renderBody("ticket-worker")
		if !strings.Contains(swBody, "# Ticket Worker") {
			t.Fatalf("ticket-worker render under %s lost its body", mode)
		}
		if stem, role, ok := wsagent.ParsePlaybookMeta(swBody); !ok || stem != "ticket-worker" || role != "worker" {
			t.Fatalf("ticket-worker meta under %s = (%q, %q, %v)", mode, stem, role, ok)
		}

		// Internal resources are not public playbooks in either mode.
		for _, tool := range []string{"playbook.read", "playbook.render"} {
			raw := callToolOnce(t, f.s, 41, tool, map[string]any{"name": "worker-supervisor-triage", "session_key": f.leadKey})
			if !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "no such rsrc playbook") {
				t.Fatalf("internal resource served by %s under %s: %s", tool, mode, raw)
			}
		}
	}
}

// Real shipped file-editor through hosted inline agent.spawn_playbook,
// parameterized over BOTH starting workflow modes (each subtest builds its
// own fixture, so either runs independently): the authority matrix
// (default read-only preserved, explicit read-only, workdir-write confined
// to the worktree, full refused when the parent does not hold it, full
// admitted from a full-authorized parent lead), delegates=false removing
// every spawn tool from the child's listed profile and dispatch surface,
// and a delegate-scoped key gaining no lead config/ticket/notes mutation
// rights. Refused attempts mint no key and start no process. Explicit
// spawns of file-editor and of a wsflow-only SW role stay accepted under
// vanilla (discovery-only filtering).
func TestFileEditorHostedAuthorityMatrix(t *testing.T) {
	for _, startingMode := range []string{"wsflow", "vanilla"} {
		t.Run(startingMode, func(t *testing.T) {
			var f *dynamicRouterSpawnFixture
			var keys *AgentKeyStore
			f = newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) {
				keys = NewAgentKeyStore()
				opts.Keys = keys
				// CreateLead (full-authority parent below) requires a holder
				// host; the no-op lifecycle stub keeps lead creation
				// transport-only, as in the hosted-ring/compaction fixtures.
				opts.Holders = lifecycleHolders{}
				opts.LeadKeys = keys
				opts.RenderAgentPlaybook = func(c wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
					return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: c.Harness, Records: f.runner}, c, ref, resolve)
				}
			})
			useResourceFixture(t, shippedRsrcRootForTest())
			setRouting(t, f.server, `{"nodes":{"implement":{"*":"claude.*"}}}`)

			// Establish the starting mode before any spawn so the delegate
			// config.tune probe below compares against this baseline instead of
			// assuming wsflow.
			resolver := f.server.sessionResolver(f.key, builtinConfigDefaults())
			if err := resolver.Set(wsconfig.ItemWorkflowMode, startingMode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			baselineMode, err := resolver.Get(f.key, wsconfig.ItemWorkflowMode)
			if err != nil || baselineMode.Value != startingMode {
				t.Fatalf("starting workflow.mode = %+v, %v; want %s", baselineMode, err, startingMode)
			}
			otherMode := "vanilla"
			if startingMode == "vanilla" {
				otherMode = "wsflow"
			}

			keyCount := func() int {
				t.Helper()
				dirs, err := keys.store.dirs()
				if err != nil {
					t.Fatal(err)
				}
				all, err := keys.store.listKeys(dirs)
				if err != nil {
					t.Fatal(err)
				}
				return len(all)
			}
			startCount := func() int {
				f.claudeWork.mu.Lock()
				defer f.claudeWork.mu.Unlock()
				return len(f.claudeWork.starts)
			}

			nextID := 10
			refuseSpawn := func(server *Server, key, playbook, authority, want string) {
				t.Helper()
				args := map[string]any{"playbook": playbook, "prompt": "work", "format": "json"}
				if authority != "" {
					args["authority"] = authority
				}
				nextID++
				raw := callToolOnce(t, server, nextID, spawnPlaybookTool, mergeSessionKey(args, key))
				// A dispatch boundary may answer with a tool error or with a
				// JSON-RPC "tool not available" error (unlisted in the profile).
				isErr := toolIsError(t, raw)
				if !isErr && !strings.Contains(raw, "tool not available") {
					t.Fatalf("spawn %s authority %q = %s, want refusal containing %q", playbook, authority, raw, want)
				}
				if want != "" && (!isErr || !strings.Contains(toolText(t, raw), want)) {
					t.Fatalf("spawn %s authority %q = %s, want refusal containing %q", playbook, authority, raw, want)
				}
			}

			// A ticket the delegate key must never terminally stamp.
			const stem = "260101-feat-fe"
			ticketRel := filepath.Join("ai-docs", "tickets", "todo", stem+".md")
			if err := os.MkdirAll(filepath.Join(f.root, filepath.Dir(ticketRel)), 0o755); err != nil {
				t.Fatal(err)
			}
			ticketBody := "---\ntitle: FE\nsage-review-design: required\n---\n\n## Route Facts\n\n| fact | value |\n|---|---|| scope.span | single-file |\n\nBody.\n"
			if err := os.WriteFile(filepath.Join(f.root, ticketRel), []byte(ticketBody), 0o644); err != nil {
				t.Fatal(err)
			}

			baselineKeys, baselineStarts := keyCount(), startCount()
			refuseSpawn(f.server, f.key, "file-editor", "full", "full")
			refuseSpawn(f.server, f.key, "worker-supervisor-triage", "read-only", "no such rsrc playbook")
			if keyCount() != baselineKeys || startCount() != baselineStarts {
				t.Fatalf("refused spawns changed state: keys %d->%d starts %d->%d", baselineKeys, keyCount(), baselineStarts, startCount())
			}

			spawn := func(playbook, authority string, number int) (wsagent.StartSpec, wsagent.Record, string) {
				t.Helper()
				args := map[string]any{"playbook": playbook, "prompt": "edit the named file", "format": "json"}
				if authority != "" {
					args["authority"] = authority
				}
				nextID++
				raw := callToolWithKey(t, f.server, nextID, f.key, spawnPlaybookTool, args)
				var res wsagent.AgentSpawnResult
				if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
					t.Fatalf("spawn %s/%q: %s (%v)", playbook, authority, raw, err)
				}
				spec, _ := f.claudeWork.waitStart(t, number)
				rec, ok := f.runner.RecordByReplyID(strings.TrimPrefix(res.Address, "id:"))
				if !ok {
					t.Fatalf("no record for %s", res.Address)
				}
				body, err := os.ReadFile(spec.Instructions)
				if err != nil {
					t.Fatal(err)
				}
				return spec, rec, string(body)
			}

			workerServer := func(spec wsagent.StartSpec) *Server {
				t.Helper()
				worker := NewServerWithOptions(ServerOptions{Root: f.root, Harness: wsagent.BackendClaude,
					Env: append(os.Environ(), EnvFromMap(spec.WSMCP.Env)...), RecordReader: f.runner, AgentBackends: f.runner})
				t.Cleanup(worker.Close)
				return worker
			}

			// writeConfinementServer is the env-permission worker-server fixture:
			// a manually built hosted worker has no daemon file-write authority
			// binding, so the on-disk confinement oracle runs on the same
			// permission-fixture shape the permission tests use, at the level the
			// spawned spec actually carried.
			writeConfinementServer := func(level wsagent.PermissionLevel) (*Server, string) {
				t.Helper()
				s := NewServerWithOptions(ServerOptions{Root: f.root, Version: "test", Env: append(os.Environ(),
					envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","),
					wsagent.EnvPermissionLevel+"="+string(level),
				)})
				t.Cleanup(s.Close)
				s.conversation, s.execCutover = "file-editor-strict", wsagent.BackendWerk
				s.fileWrites = &FileWriteSession{Root: f.root, Cwd: f.root, Authority: wsfs.Authority(level)}
				key, err := s.sessions.mint(f.root, roleDelegate, "")
				if err != nil {
					t.Fatal(err)
				}
				return s, key
			}

			assertChild := func(spec wsagent.StartSpec, rec wsagent.Record, body string, wantLevel wsagent.PermissionLevel) {
				t.Helper()
				if spec.PermissionLevel != wantLevel {
					t.Fatalf("spec authority = %s, want %s", spec.PermissionLevel, wantLevel)
				}
				if rec.Playbook != "file-editor" || rec.Role != "delegate" {
					t.Fatalf("record identity = playbook %q role %q, want file-editor/delegate", rec.Playbook, rec.Role)
				}
				if rec.PlaybookCredential == nil || rec.PlaybookCredential.Scope != string(roleDelegate) ||
					rec.PlaybookCredential.SpawnerKey != f.key || !rec.PlaybookCredential.Parented {
					t.Fatalf("credential = %+v, want parented delegate credential from the lead key", rec.PlaybookCredential)
				}
				if stem2, role2, ok := wsagent.ParsePlaybookMeta(body); !ok || stem2 != "file-editor" || role2 != "delegate" {
					t.Fatalf("body meta = (%q, %q, %v), want file-editor/delegate", stem2, role2, ok)
				}
				if !strings.Contains(body, wsagent.PlaybookNoDelegatesMarker) {
					t.Fatal("hosted body lacks the delegates=false marker")
				}
				for _, tool := range []string{"agent.spawn", spawnPlaybookTool, "agent.spawn_batch"} {
					if slicesContainsTool(spec.Profile.WSTools, tool) {
						t.Errorf("delegates=false child profile still lists %s", tool)
					}
				}
				if !slicesContainsTool(spec.Profile.WSTools, "fs.write") {
					t.Errorf("child profile lost fs.write: %v", spec.Profile.WSTools)
				}
				if entry, ok := keys.store.lookup(rec.WSKey); !ok || entry.scope != roleDelegate || entry.isTopLevelLead() {
					t.Fatalf("child key identity = %+v (ok=%v), want bounded delegate", entry, ok)
				}
			}

			// Default authority: omitted stays read-only.
			spec0, rec0, body0 := spawn("file-editor", "", 0)
			assertChild(spec0, rec0, body0, wsagent.PermissionReadOnly)

			// The read-only child's actual dispatch surface: spawn tools unlisted,
			// writes refused with zero side effects, and no lead mutation rights
			// through its delegate-scoped key.
			worker0 := workerServer(spec0)
			listed0 := map[string]bool{}
			for _, tool := range worker0.filteredTools() {
				listed0[tool["name"].(string)] = true
			}
			for _, tool := range []string{"agent.spawn", spawnPlaybookTool, "agent.spawn_batch"} {
				if listed0[tool] {
					t.Errorf("read-only file-editor tools/list still lists %s", tool)
				}
			}
			// The read-only child's backend profile still carries fs.write (the
			// authority gate refuses the call below); its WS tools/list may hide
			// it as a non-child-safe tool, which is fine — dispatch is the gate.
			nextID++
			raw := callToolOnce(t, worker0, nextID, "fs.write", map[string]any{
				"path": "ro-attempt.txt", "content": "nope", "session_key": rec0.WSKey,
			})
			if !toolIsError(t, raw) {
				t.Fatalf("read-only fs.write = %s, want refusal", raw)
			}
			if _, err := os.Stat(filepath.Join(f.root, "ro-attempt.txt")); !os.IsNotExist(err) {
				t.Fatalf("refused read-only write landed on disk: %v", err)
			}
			assertNoDelegateEscalation := func(worker *Server, rec wsagent.Record) {
				t.Helper()
				nextID++
				raw := callToolOnce(t, worker, nextID, "tickets.sage_stamp", map[string]any{
					"session_key": rec.WSKey, "stem": stem, "stage": "design",
					"verdicts": []any{map[string]any{"reviewer": "design", "verdict": "pass"}},
				})
				// The authority gate (read-only) fires before the key-scope gate;
				// either refusal is a refusal, and the caller asserts the ticket
				// file is byte-identical afterwards.
				if !(toolIsError(t, raw) || strings.Contains(raw, "tool not available")) || !(strings.Contains(raw, "delegate-scoped") || strings.Contains(raw, "runs at authority read-only")) {
					t.Fatalf("delegate sage_stamp = %s, want a scope/authority refusal", raw)
				}
				nextID++
				// Probe flips AWAY from the starting baseline: an unchanged read
				// afterwards proves the delegate key gained no config mutation.
				raw = callToolOnce(t, worker, nextID, "config.tune", map[string]any{
					"session_key": rec.WSKey, "key": wsconfig.ItemWorkflowMode, "value": otherMode, "scope": "global",
				})
				if !toolIsError(t, raw) && !strings.Contains(raw, "tool not available") {
					t.Fatalf("delegate config.tune = %s, want refusal", raw)
				}
				if got, err := resolver.Get(f.key, wsconfig.ItemWorkflowMode); err != nil || got.Value != baselineMode.Value {
					t.Fatalf("delegate config.tune changed workflow.mode from baseline %q: %+v, %v", baselineMode.Value, got, err)
				}
				nextID++
				raw = callToolOnce(t, worker, nextID, "note.write", map[string]any{
					"session_key": rec.WSKey, "key": "file-editor-strict-probe", "value": "probe",
				})
				if !toolIsError(t, raw) && !strings.Contains(raw, "tool not available") {
					t.Fatalf("delegate note.write = %s, want refusal", raw)
				}
			}
			assertNoDelegateEscalation(worker0, rec0)
			if body, err := os.ReadFile(filepath.Join(f.root, ticketRel)); err != nil || string(body) != ticketBody {
				t.Fatalf("refused delegate stamp mutated the ticket: %v\n%s", err, body)
			}

			// Explicit read-only stays read-only.
			spec1, rec1, body1 := spawn("file-editor", "read-only", 1)
			assertChild(spec1, rec1, body1, wsagent.PermissionReadOnly)

			// Workdir-write: writes inside the worktree land, writes outside are
			// refused, nested delegation stays blocked at both default and full
			// authority, and the delegate key still gains no ticket rights.
			spec2, rec2, body2 := spawn("file-editor", "workdir-write", 2)
			assertChild(spec2, rec2, body2, wsagent.PermissionWorkdirWrite)
			worker2 := workerServer(spec2)
			writeServer, writeKey := writeConfinementServer(spec2.PermissionLevel)
			nextID++
			raw = callToolWithKey(t, writeServer, nextID, writeKey, "fs.write", map[string]any{"path": "wd-ok.txt", "content": "landed"})
			if got, err := os.ReadFile(filepath.Join(f.root, "wd-ok.txt")); err != nil || string(got) != "landed" {
				t.Fatalf("workdir-write landing = %q, %v (response %s)", got, err, raw)
			}
			outside := filepath.Join(t.TempDir(), "outside.txt")
			nextID++
			raw = callToolOnce(t, writeServer, nextID, "fs.write", map[string]any{"path": outside, "content": "escape", "session_key": writeKey})
			if !toolIsError(t, raw) && !strings.Contains(raw, "tool not available") {
				t.Fatalf("workdir-write fs.write outside worktree = %s, want refusal", raw)
			}
			if _, err := os.Stat(outside); !os.IsNotExist(err) {
				t.Fatalf("refused outside write landed on disk: %v", err)
			}
			keysBefore, startsBefore := keyCount(), startCount()
			refuseSpawn(worker2, rec2.WSKey, "file-editor", "", "")
			refuseSpawn(worker2, rec2.WSKey, "file-editor", "full", "")
			if keyCount() != keysBefore || startCount() != startsBefore {
				t.Fatalf("nested delegation attempts changed state: keys %d->%d starts %d->%d", keysBefore, keyCount(), startsBefore, startCount())
			}
			assertNoDelegateEscalation(worker2, rec2)
			if body, err := os.ReadFile(filepath.Join(f.root, ticketRel)); err != nil || string(body) != ticketBody {
				t.Fatalf("workdir-write delegate stamp mutated the ticket: %v", err)
			}

			// Full authority inherited from a full-authorized parent: the mcp
			// equivalent of wsagent's hosted-lead fixture
			// (TestAgentSpawnCapsAtAHostedLeadsLevel) — a lead created through the
			// production runner in the bypassPermissions native mode, whose
			// legacy-derived level is full, spawns the real shipped file-editor.
			// Admission is the production runner ceiling, so this is no fake
			// bypass: the same spawn from the workdir-write fixture lead was
			// refused above with zero side effects. The direct runner call is
			// used because the fixture lead key is bound to that workdir-write
			// lead; the renderer is the same shipped RenderAgentPlaybook the
			// server path uses, with the fixture lead key as spawner policy key.
			fullLead, err := f.runner.CreateLead(wsagent.BackendClaude, f.root, wsagent.LeadOptions{PermissionMode: "bypassPermissions"})
			if err != nil {
				t.Fatalf("create full-authority lead: %v", err)
			}
			fullCaller := wsagent.LeadCaller(fullLead.ID, f.root, wsagent.BackendClaude, f.cfg)
			fullCaller.PolicyKey = f.key
			fullRes, err := f.runner.AgentSpawnPlaybook(fullCaller, wsagent.AgentPlaybookSpawnRequest{
				Playbook: "file-editor", Prompt: "edit the named file", Authority: string(wsagent.PermissionFull),
			}, func(c wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
				return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: c.Harness, Records: f.runner}, c, ref, resolve)
			})
			if err != nil || fullRes.Address == "" {
				t.Fatalf("full-authority file-editor spawn = %+v, %v", fullRes, err)
			}
			specF, _ := f.claudeWork.waitStart(t, 3)
			recF, okF := f.runner.RecordByReplyID(strings.TrimPrefix(fullRes.Address, "id:"))
			if !okF {
				t.Fatalf("no record for full file-editor spawn %s", fullRes.Address)
			}
			bodyF, err := os.ReadFile(specF.Instructions)
			if err != nil {
				t.Fatal(err)
			}
			// Still delegates=false and delegate-scoped (assertChild), nested
			// delegation stays denied at full authority, and the delegate key
			// still gains no lead mutation rights.
			assertChild(specF, recF, string(bodyF), wsagent.PermissionFull)
			workerF := workerServer(specF)
			keysBeforeF, startsBeforeF := keyCount(), startCount()
			refuseSpawn(workerF, recF.WSKey, "file-editor", "full", "")
			if keyCount() != keysBeforeF || startCount() != startsBeforeF {
				t.Fatalf("full-authority nested delegation changed state: keys %d->%d starts %d->%d", keysBeforeF, keyCount(), startsBeforeF, startCount())
			}
			assertNoDelegateEscalation(workerF, recF)
			// The spawned spec's permission wired into an actual FileWriteSession
			// lands inside the worktree. Known fixture limit: a manually built
			// hosted worker has no daemon conversation binding, so this
			// permission-fixture shape (not a live full-authority write outside
			// the worktree) is the on-disk oracle; generic filesystem suites
			// cover full-level confinement semantics.
			fullWriteServer, fullWriteKey := writeConfinementServer(specF.PermissionLevel)
			nextID++
			raw = callToolWithKey(t, fullWriteServer, nextID, fullWriteKey, "fs.write", map[string]any{"path": "full-ok.txt", "content": "landed"})
			if got, err := os.ReadFile(filepath.Join(f.root, "full-ok.txt")); err != nil || string(got) != "landed" {
				t.Fatalf("full-authority landing = %q, %v (response %s)", got, err, raw)
			}
			if body, err := os.ReadFile(filepath.Join(f.root, ticketRel)); err != nil || string(body) != ticketBody {
				t.Fatalf("full-authority delegate stamp mutated the ticket: %v", err)
			}

			// Under vanilla, explicit spawns still work for a shared role and for
			// a wsflow-only SW role alike (discovery-only filtering). In the
			// vanilla subtest this needs no switch; the wsflow subtest switches
			// here, after the full matrix above already ran under wsflow.
			if startingMode != "vanilla" {
				if err := resolver.Set(wsconfig.ItemWorkflowMode, "vanilla", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
			}
			spec3, rec3, body3 := spawn("file-editor", "read-only", 4)
			assertChild(spec3, rec3, body3, wsagent.PermissionReadOnly)
			spec4, rec4, _ := spawn("ticket-worker", "workdir-write", 5)
			if spec4.PermissionLevel != wsagent.PermissionWorkdirWrite || rec4.Playbook != "ticket-worker" {
				t.Fatalf("vanilla SW spawn = level %s playbook %q, want workdir-write ticket-worker", spec4.PermissionLevel, rec4.Playbook)
			}
			refuseSpawn(f.server, f.key, "worker-supervisor-alert", "read-only", "no such rsrc playbook")
			if startCount() != 6 {
				t.Fatalf("backend starts = %d, want 6 successful spawns", startCount())
			}
		})
	}
}

func mergeSessionKey(args map[string]any, key string) map[string]any {
	out := make(map[string]any, len(args)+1)
	for k, v := range args {
		out[k] = v
	}
	out["session_key"] = key
	return out
}

func slicesContainsTool(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
