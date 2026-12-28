package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func enableCatalogMode(t *testing.T, s *Server, key string) {
	t.Helper()
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}

func catalogResponseText(t *testing.T, resp response) string {
	t.Helper()
	if responseIsError(resp) {
		t.Fatalf("tool error: %+v", resp)
	}
	return resp.Result.(map[string]any)["content"].([]map[string]string)[0]["text"]
}

func TestCodeModeCatalogManualAndState(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendAgy} {
		for _, on := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%v", backend, on), func(t *testing.T) {
				s, f := hostedBackendConnection(t, backend, descriptorRegistrations())
				if !on {
					ordinaryToolInventory(t, s)
				}
				if on {
					enableCatalogMode(t, s, f.hosted)
				}
				manual := catalogResponseText(t, s.handleWorkflowManual(nil, map[string]any{"session_key": f.hosted}))
				state := catalogResponseText(t, s.handleWorkflowState(nil, map[string]any{"session_key": f.hosted}))
				for _, text := range []string{manual, state} {
					if strings.Contains(text, "<tool-catalog ") != on {
						t.Fatalf("catalog on=%v: %s", on, text)
					}
					if on && (!strings.Contains(text, codeModeJSGuidance) || !strings.Contains(text, "the `ws.*` declarations below are callable inside `ws/do`, not as direct tools") || !strings.Contains(text, "declare namespace ws {") || strings.Contains(text, "## Callable ws tools")) {
						t.Fatal(text)
					}
				}
				if !on && backend == wsagent.BackendAgy && !strings.Contains(manual, "## Callable ws tools") {
					t.Fatal("off mode lost call index")
				}
				if on {
					block, _, surface := s.codeModeCatalog(f.hosted, sessionEntry{scope: roleLead}, true)
					for _, absent := range []string{"namespace conv {", "namespace daemon {", "namespace web {"} {
						if strings.Contains(block, absent) {
							t.Fatal(absent)
						}
					}
					if s.lastSurfaceHash[f.hosted] != surface {
						t.Fatal("manual/state did not synchronize surface")
					}
				}
			})
		}
	}
}

func TestCodeModeCatalogHostedRenderAndRestore(t *testing.T) {
	for _, ns := range []string{"ws", "wsflow"} {
		t.Run(ns, func(t *testing.T) {
			setupWorkflowManualNoteEnv(t)
			t.Setenv(envNamespace, ns)
			root := t.TempDir()
			initGit(t, root)
			key, err := NewAgentKeyStore().MintLead(root)
			if err != nil {
				t.Fatal(err)
			}
			s := newCallTestServer(root)
			defer s.Close()
			render := HostedRender{Harness: "agy", CallFallback: true}
			ordinaryToolInventory(t, s)
			t.Cleanup(func() { drainMCPBackground(t) })
			offManual, err := RenderLeadManual(os.Environ(), root, render, key)
			if err != nil || strings.Contains(offManual, "<tool-catalog ") || !strings.Contains(offManual, "## Callable "+ns+" tools") {
				t.Fatalf("off manual: %v\n%s", err, offManual)
			}
			t.Cleanup(func() { drainMCPBackground(t) })
			off, err := RenderHostedRestoreBundle(os.Environ(), root, render, key, "restart", nil)
			if err != nil || strings.Contains(off, "<tool-catalog ") {
				t.Fatalf("off restore: %v\n%s", err, off)
			}
			enableCatalogMode(t, s, key)
			t.Cleanup(func() { drainMCPBackground(t) })
			manual, err := RenderLeadManual(os.Environ(), root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(manual, codeModeJSGuidance) || !strings.Contains(manual, "declare namespace ws {") || strings.Contains(manual, "declare namespace wsflow {") || strings.Contains(manual, "## Callable ws tools") {
				t.Fatal(manual)
			}
			render.InstalledCatalogHash = wscompact.ExtractToolCatalogHash(manual)
			if len(render.InstalledCatalogHash) != 12 {
				t.Fatal("missing launch hash")
			}
			for _, cause := range []string{"compaction", "restart"} {
				t.Cleanup(func() { drainMCPBackground(t) })
				bundle, err := RenderHostedRestoreBundle(os.Environ(), root, render, key, cause, nil)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(bundle, "status=\"current\"") != (cause == "compaction") {
					t.Fatal(bundle)
				}
				if strings.Contains(bundle, "declare namespace ws {") != (cause == "restart") {
					t.Fatal(bundle)
				}
			}
			changed := render
			changed.ToolNameScheme = wsagent.ToolNameSchemeSanitize
			for i := 0; i < 2; i++ {
				t.Cleanup(func() { drainMCPBackground(t) })
				bundle, err := RenderHostedRestoreBundle(os.Environ(), root, changed, key, "compaction", nil)
				if err != nil || !strings.Contains(bundle, "declare namespace ws {") || strings.Contains(bundle, "status=\"current\"") {
					t.Fatalf("%v\n%s", err, bundle)
				}
			}
		})
	}
}

func TestCodeModeCatalogWorkerRendering(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	root := t.TempDir()
	key, err := NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	render := HostedRender{Harness: "claude"}
	env := append(os.Environ(), envAllowedTools+"=doc,do,git.diff,git.commit,workflow_manual", wsagent.EnvPermissionLevel+"=read-only")
	s := newCallTestServer(root)
	defer s.Close()
	ordinaryToolInventory(t, s)
	t.Cleanup(func() { drainMCPBackground(t) })
	off, err := RenderWorkerToolCatalog(env, root, render, key)
	if err != nil || off != "" {
		t.Fatalf("%q %v", off, err)
	}
	enableCatalogMode(t, s, key)
	t.Cleanup(func() { drainMCPBackground(t) })
	block, err := RenderWorkerToolCatalog(env, root, render, key)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(block, "function diff(") || strings.Contains(block, "function commit(") || strings.Contains(block, "function workflow_manual(") {
		t.Fatal(block)
	}
	if !s.codeModeBypassEntry(sessionEntry{companionRole: CompanionRoleBody}) || s.codeModeBypassEntry(sessionEntry{companionRole: CompanionRoleRigStudio}) {
		t.Fatal("only companion-body bypasses code mode")
	}
}

func TestCodeModeCatalogVisibilityParityAndMemoryCache(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	enableCatalogMode(t, s, f.hosted)
	if !s.codeModeEnabled() {
		t.Fatal("not enabled")
	}
	entry, _ := s.lookupSession(f.hosted)
	s.prepareCodeModeAuthority(f.hosted, entry)
	ck, sk := s.codeModeCapabilityKeys(f.hosted, entry, true)
	want := discoveryToolNames(s.callDiscoveryTools(f.hosted, entry, true))
	// Adapter-only dashboard tools stay in callDiscoveryTools / tools/list per (72)
	// while hidden from agent <tool-catalog> and ws/doc discovery per (69).
	delete(want, dashboardIntakeTool)
	delete(want, dashboardInboxDrainTool)
	// Hosted code-mode connections add inner-only reads to direct discovery.
	for _, name := range fsReadToolNames {
		want[name] = true
	}
	got := discoveryToolNames(s.codeModeVisibleTools(f.hosted, entry, true, ck, sk))
	if got[dashboardIntakeTool] || got[dashboardInboxDrainTool] {
		t.Fatalf("codeModeVisibleTools leaked adapter-only tools: intake=%v drain=%v", got[dashboardIntakeTool], got[dashboardInboxDrainTool])
	}
	if !slices.Equal(sortedCatalogNames(want), sortedCatalogNames(got)) {
		t.Fatalf("want %v\ngot %v", sortedCatalogNames(want), sortedCatalogNames(got))
	}
	block, hash, surface := s.codeModeCatalog(f.hosted, entry, true)
	if len(hash) != 12 || len(surface) != 12 || block == "" {
		t.Fatal(hash, surface)
	}
	count := s.codeCatalog.renderCount
	before := wsstate.FileIOCounters()["file_io_total"]
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				s.codeModeCatalog(f.hosted, entry, true)
			}
		}()
	}
	wg.Wait()
	if operations := wsstate.FileIOCounters()["file_io_total"] - before; operations != 0 {
		t.Fatalf("cached hashes touched %d files", operations)
	}
	if s.codeCatalog.renderCount != count {
		t.Fatal("cache hit re-rendered Tier 1")
	}
}

func sortedCatalogNames(names map[string]bool) []string {
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func TestCodeModeCatalogLiveConvSurface(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	enableCatalogMode(t, s, f.hosted)
	host := &fakeConvHost{}
	s.conv = host
	s.convHistoryListed = false
	entry, _ := s.lookupSession(f.hosted)
	_ = s.codeModeEnabled()
	full, launchHash, original := s.codeModeCatalog(f.hosted, entry, true)
	reply := func(jsonFormat bool) string {
		return catalogResponseText(t, s.applyCodeModeSurfacePiggyback(toolTextResponse(nil, "ok", nil), "runtime.read", f.hosted, entry, true, jsonFormat))
	}
	if got := reply(false); got != "ok" {
		t.Fatal("fresh seed: " + got)
	}
	for _, grant := range []bool{true, false} {
		host.setAccess(s.conversation, grant)
		before := wsstate.FileIOCounters()["file_io_total"]
		_, hash, surface := s.codeModeCatalog(f.hosted, entry, true)
		if hash != launchHash || (surface == original) != !grant {
			t.Fatalf("grant=%v hashes %s %s", grant, hash, surface)
		}
		if got := reply(true); got != "ok" {
			t.Fatal(got)
		}
		if got := reply(false); strings.Count(got, "tool surface ") != 1 {
			t.Fatal(got)
		}
		if got := reply(false); got != "ok" {
			t.Fatal(got)
		}
		if operations := wsstate.FileIOCounters()["file_io_total"] - before; operations != 0 {
			t.Fatalf("live refresh touched %d files", operations)
		}
		if grant {
			marker := wscompact.DedupToolCatalog(full, launchHash)
			if strings.Contains(marker, "declare namespace") || !strings.Contains(marker, "status=\"current\"") {
				t.Fatal(marker)
			}
			if discoveryToolNames(s.callDiscoveryTools(f.hosted, entry, true))[convSessionsTool] {
				t.Fatal("enable-before-restart changed callDiscoveryTools")
			}
		}
	}
	if s.codeCatalog.renderCount != 1 {
		t.Fatal("Tier 2 grant re-rendered Tier 1")
	}
}

func TestCodeModeCatalogDaemonSurfaceAndSuppression(t *testing.T) {
	for _, effective := range []bool{false, true} {
		t.Run(fmt.Sprint(effective), func(t *testing.T) {
			s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
			enableCatalogMode(t, s, f.hosted)
			s.dashboardControlEffective = effective
			rec, _ := f.records.RecordByReplyID(s.conversation)
			rec.DashboardControlAccess = effective
			f.records.Set(rec)
			entry, _ := s.lookupSession(f.hosted)
			_ = s.codeModeEnabled()
			reply := func() string {
				return catalogResponseText(t, s.applyCodeModeSurfacePiggyback(toolTextResponse(nil, "ok", nil), "runtime.read", f.hosted, entry, true, false))
			}
			if reply() != "ok" {
				t.Fatal("first call notified")
			}
			rec.DashboardControlAccess = !effective
			f.records.Set(rec)
			got := reply()
			if strings.Contains(got, "tool surface ") != effective {
				t.Fatal(got)
			}
			if reply() != "ok" {
				t.Fatal("duplicate notice")
			}
		})
	}
	s, key := newParallelDoTestServer(t)
	ordinaryToolInventory(t, s)
	entry, _ := s.lookupSession(key)
	s.setLastSurfaceHash(key, "stale")
	off := s.applyCodeModeSurfacePiggyback(toolTextResponse(nil, "ok", nil), "runtime.read", key, entry, true, false)
	if catalogResponseText(t, off) != "ok" {
		t.Fatal(off)
	}
}

func TestCodeModeCatalogOuterDoNoticeOnly(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	enableCatalogMode(t, s, key)
	_ = s.codeModeEnabled()
	entry, _ := s.lookupSession(key)
	_, _, hash := s.codeModeCatalog(key, entry, true)
	s.setLastSurfaceHash(key, "000000000000")
	raw := callToolOnce(t, s, 1, "do", map[string]any{"session_key": key, "code": "return ws.runtime.read({});"})
	if strings.Count(raw, "tool surface ") != 1 {
		t.Fatal(raw)
	}
	if s.lastSurfaceHash[key] != hash {
		t.Fatal("outer call did not advance hash")
	}
	// A JSON envelope and failed calls leave the pending notice untouched.
	s.setLastSurfaceHash(key, "000000000000")
	for _, resp := range []response{errorResponse(nil, -1, "failure"), toolErrorTextResponse(nil, "failure")} {
		_ = s.applyCodeModeSurfacePiggyback(resp, "runtime.read", key, entry, true, false)
		if s.lastSurfaceHash[key] != "000000000000" {
			t.Fatal("error consumed notice")
		}
	}
}

func TestCodeModeCatalogAuthorityParity(t *testing.T) {
	for _, permission := range []string{"full", "read-only"} {
		for _, role := range []toolRole{roleLead, roleDelegate, roleLeaf} {
			t.Run(permission+"/"+string(role), func(t *testing.T) {
				s, lead := doTestServer(t)
				t.Setenv(wsagent.EnvPermissionLevel, permission)
				key, err := s.sessions.mint(s.root, role, lead)
				if err != nil {
					t.Fatal(err)
				}
				entry, _ := s.lookupSession(key)
				s.prepareCodeModeAuthority(key, entry)
				ck, sk := s.codeModeCapabilityKeys(key, entry, true)
				want := sortedCatalogNames(discoveryToolNames(s.codeModeDiscoveryTools(key, entry, true)))
				got := sortedCatalogNames(discoveryToolNames(s.codeModeVisibleTools(key, entry, true, ck, sk)))
				if !slices.Equal(want, got) {
					t.Fatalf("want %v\ngot %v", want, got)
				}
			})
		}
	}
}

func TestCodeModeCatalogWhiteboardVisibilityParity(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	s, top := doTestServer(t)
	enableCatalogMode(t, s, top)
	marked := mintSublead(t, s, s.root, top, "ticket-runner")
	unmarkedLead, err := s.sessions.mint(s.root, roleLead, top)
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.sessions.mint(s.root, roleLeaf, top)
	if err != nil {
		t.Fatal(err)
	}

	type sessionCase struct {
		name     string
		key      string
		expected bool
	}
	cases := []sessionCase{
		{name: "top-level lead", key: top, expected: true},
		{name: "marked sublead", key: marked, expected: true},
		{name: "unmarked lead child", key: unmarkedLead, expected: false},
		{name: "ordinary child", key: child, expected: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entry, found := s.lookupSession(tc.key)
			if !found {
				t.Fatal("session record not found")
			}
			s.prepareCodeModeAuthority(tc.key, entry)
			ck, sk := s.codeModeCapabilityKeys(tc.key, entry, true)
			docVisible := discoveryToolNames(s.codeModeDiscoveryTools(tc.key, entry, true))["whiteboard.query"]
			catalogVisible := discoveryToolNames(s.codeModeVisibleTools(tc.key, entry, true, ck, sk))["whiteboard.query"]
			if docVisible != tc.expected || catalogVisible != tc.expected {
				t.Fatalf("expected=%v, ws/doc=%v, catalog=%v", tc.expected, docVisible, catalogVisible)
			}
			block, _, _ := s.codeModeCatalog(tc.key, entry, found)
			catalogBlockVisible := strings.Contains(block, "namespace whiteboard {") && strings.Contains(block, "function query(")
			if catalogBlockVisible != tc.expected {
				t.Fatalf("expected=%v, rendered catalog=%v", tc.expected, catalogBlockVisible)
			}
			assertDocVisibility(t, s, tc.key, "whiteboard.query", tc.expected)
		})
	}
	for _, order := range [][]sessionCase{
		{cases[1], cases[2]},
		{cases[2], cases[1]},
	} {
		s.codeCatalog.mu.Lock()
		s.codeCatalog.catalogs = map[codeCatalogKey]codeCatalogValue{}
		s.codeCatalog.surfaces = map[codeSurfaceKey]string{}
		s.codeCatalog.mu.Unlock()
		for _, tc := range order {
			entry, found := s.lookupSession(tc.key)
			if !found {
				t.Fatal("session record not found")
			}
			s.prepareCodeModeAuthority(tc.key, entry)
			block, _, _ := s.codeModeCatalog(tc.key, entry, found)
			if got := renderedWhiteboardQueryVisible(block); got != tc.expected {
				t.Fatalf("cache order %s then %s: %s expected=%v got=%v", order[0].name, order[1].name, tc.name, tc.expected, got)
			}
		}
	}

	render := HostedRender{Harness: "claude"}
	for _, key := range []string{top, marked} {
		t.Cleanup(func() { drainMCPBackground(t) })
		manual, err := RenderLeadManual(os.Environ(), s.root, render, key)
		if err != nil {
			t.Fatal(err)
		}
		if renderedWhiteboardQueryVisible(manual) {
			continue
		}
		t.Fatalf("hosted lead manual omitted whiteboard.query for %s", key)
	}
	for _, key := range []string{top, marked} {
		t.Cleanup(func() { drainMCPBackground(t) })
		restore, err := RenderHostedRestoreBundle(os.Environ(), s.root, render, key, "restart", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !renderedWhiteboardQueryVisible(restore) {
			t.Fatalf("hosted lead restore omitted whiteboard.query for %s", key)
		}
	}
	workerEnv := append(os.Environ(),
		wsagent.EnvAgentSessionKey+"="+child,
		wsagent.EnvPermissionLevel+"="+string(wsagent.PermissionReadOnly),
		envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","),
	)
	t.Cleanup(func() { drainMCPBackground(t) })
	workerBlock, err := RenderWorkerToolCatalog(workerEnv, s.root, render, child)
	if err != nil {
		t.Fatal(err)
	}
	if renderedWhiteboardQueryVisible(workerBlock) {
		t.Fatal("ordinary child catalog advertised whiteboard.query")
	}
}

func TestCodeModeCatalogTrackerSupportVisibilityParity(t *testing.T) {
	f := newTrackerSupportFixture(t)
	t.Setenv(envAllowedTools, supportAllowlist)
	ordinary, err := f.s.sessions.mint(f.meDir, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	type sessionCase struct {
		name    string
		key     string
		support bool
	}
	cases := []sessionCase{
		{name: "tracker support", key: f.support, support: true},
		{name: "ordinary delegate", key: ordinary, support: false},
	}

	entries := map[string]sessionEntry{}
	for _, tc := range cases {
		entry, found := f.s.lookupSession(tc.key)
		if !found {
			t.Fatal("session record not found")
		}
		f.s.prepareCodeModeAuthority(tc.key, entry)
		entries[tc.name] = entry
	}
	supportCK, supportSK := f.s.codeModeCapabilityKeys(cases[0].key, entries[cases[0].name], true)
	ordinaryCK, ordinarySK := f.s.codeModeCapabilityKeys(cases[1].key, entries[cases[1].name], true)
	if supportCK.TrackerSupportKey == "" || ordinaryCK.TrackerSupportKey != "" {
		t.Fatalf("tracker support keys: support=%q ordinary=%q", supportCK.TrackerSupportKey, ordinaryCK.TrackerSupportKey)
	}
	withoutTrackerSupport := supportCK
	withoutTrackerSupport.TrackerSupportKey = ""
	if withoutTrackerSupport != ordinaryCK {
		t.Fatalf("catalog keys differ beyond tracker support: support=%+v ordinary=%+v", supportCK, ordinaryCK)
	}
	if supportSK.AuthorityKey != stableCodeModeKey(supportCK) || ordinarySK.AuthorityKey != stableCodeModeKey(ordinaryCK) {
		t.Fatal("surface authority key did not include the catalog tracker support key")
	}

	for _, order := range [][]sessionCase{
		{cases[0], cases[1]},
		{cases[1], cases[0]},
	} {
		f.s.codeCatalog.mu.Lock()
		f.s.codeCatalog.catalogs = map[codeCatalogKey]codeCatalogValue{}
		f.s.codeCatalog.surfaces = map[codeSurfaceKey]string{}
		f.s.codeCatalog.mu.Unlock()
		hashes := map[string]string{}
		for _, tc := range order {
			block, hash, _ := f.s.codeModeCatalog(tc.key, entries[tc.name], true)
			hashes[tc.name] = hash
			if !renderedTrackerSupportCatalogVisible(block, tc.support) {
				t.Fatalf("cache order %s then %s: %s support-visible=%v", order[0].name, order[1].name, tc.name, tc.support)
			}
		}
		if hashes[cases[0].name] == hashes[cases[1].name] {
			t.Fatalf("cache order %s then %s: support and ordinary delegate catalogs collided at hash %s", order[0].name, order[1].name, hashes[cases[0].name])
		}
	}
}

func renderedTrackerSupportCatalogVisible(text string, expected bool) bool {
	for _, name := range []string{"tracker.query", "tracker.update", "tracker.show", "tracker.ui", "wiki.query", "wiki.update"} {
		if strings.Contains(text, "ws."+name+" — @brief") != expected {
			return false
		}
	}
	return true
}

func TestCodeModeCatalogHostedRenderDropsWorkerRestrictions(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	s, key := doTestServer(t)
	enableCatalogMode(t, s, key)
	restrictedEnv := append(os.Environ(),
		envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","),
		wsagent.EnvPermissionLevel+"="+string(wsagent.PermissionReadOnly),
		envNoDashboard+"=1",
	)

	for _, tc := range []struct {
		name   string
		scheme string
	}{
		{name: "dot", scheme: ""},
		{name: "underscore", scheme: wsagent.ToolNameSchemeSanitize},
	} {
		t.Run(tc.name, func(t *testing.T) {
			render := HostedRender{Harness: "agy", ToolNameScheme: tc.scheme}
			for _, renderName := range []string{"manual", "restore"} {
				var text string
				var err error
				if renderName == "manual" {
					t.Cleanup(func() { drainMCPBackground(t) })
					text, err = RenderLeadManual(restrictedEnv, s.root, render, key)
				} else {
					t.Cleanup(func() { drainMCPBackground(t) })
					text, err = RenderHostedRestoreBundle(restrictedEnv, s.root, render, key, "restart", nil)
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, tool := range []string{"whiteboard.query", "git.merge", "note.write", "agenda.list", "worktree.list"} {
					parts := strings.Split(tool, ".")
					if tc.scheme == wsagent.ToolNameSchemeSanitize {
						if !strings.Contains(text, "function "+strings.ReplaceAll(tool, ".", "_")+"(") {
							t.Fatalf("%s omitted %s: %s", renderName, strings.ReplaceAll(tool, ".", "_"), text)
						}
					} else if !strings.Contains(text, "namespace "+parts[0]+" {") || !strings.Contains(text, "function "+parts[1]+"(") {
						t.Fatalf("%s omitted %s: %s", renderName, tool, text)
					}
				}
			}
		})
	}

	// Use a worker identity: whiteboard.query is ChildSafe for board explorers,
	// so a top-level lead key still authorizes it even with a worker loadout.
	child, err := s.sessions.mint(s.root, roleLeaf, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	worker, err := RenderWorkerToolCatalog(restrictedEnv, s.root, HostedRender{Harness: "claude"}, child)
	if err != nil {
		t.Fatal(err)
	}
	for _, omitted := range []string{"whiteboard.query", "git.merge", "note.write"} {
		parts := strings.Split(omitted, ".")
		if strings.Contains(worker, "namespace "+parts[0]+" {") && strings.Contains(worker, "function "+parts[1]+"(") {
			t.Fatalf("worker catalog advertised restricted tool %q: %s", omitted, worker)
		}
	}
}

func renderedWhiteboardQueryVisible(text string) bool {
	return strings.Contains(text, "namespace whiteboard {") && strings.Contains(text, "function query(")
}

// projectionFileIO is the file I/O total without the config directory watchers,
// whose goroutines rescan after earlier writes at a time of their own.
func projectionFileIO() int64 {
	counters := wsstate.FileIOCounters()
	total := counters["file_io_total"]
	for name, n := range counters {
		if strings.HasPrefix(name, "file_io_site:wsdirwatch/") {
			total -= n
		}
	}
	return total
}

func TestCodeModeCatalogWhiteboardPreparationAvoidsParentReads(t *testing.T) {
	s, top := doTestServer(t)
	enableCatalogMode(t, s, top)
	intermediate, err := s.sessions.mint(s.root, roleLead, top)
	if err != nil {
		t.Fatal(err)
	}
	marked := mintSublead(t, s, s.root, intermediate, "ticket-runner")
	entry, found := s.lookupSession(marked)
	if !found {
		t.Fatal("marked sublead record not found")
	}
	s.prepareCodeModeAuthority(marked, entry)
	block, _, previousSurface := s.codeModeCatalog(marked, entry, found)
	if !renderedWhiteboardQueryVisible(block) {
		t.Fatal("prepared marked sublead catalog omitted whiteboard.query")
	}

	before := projectionFileIO()
	for _, effective := range []bool{true, false, true} {
		s.dashboardControlEffective = effective
		_, _, surface := s.codeModeCatalog(marked, entry, found)
		if surface == "" {
			t.Fatal("empty surface hash")
		}
		previousSurface = surface
	}
	if operations := projectionFileIO() - before; operations != 0 {
		t.Fatalf("prepared catalog surface transitions touched %d files (last surface %s)", operations, previousSurface)
	}
}

func TestCodeModeCatalogTier1ChangesRemainFull(t *testing.T) {
	s, key := doTestServer(t)
	enableCatalogMode(t, s, key)
	_ = s.codeModeEnabled()
	entry, _ := s.lookupSession(key)
	_, installed, _ := s.codeModeCatalog(key, entry, true)
	// A live authority downgrade changes Tier 1 text. The restored copy is
	// transient and never becomes the system-prompt installation baseline.
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	for i := 0; i < 2; i++ {
		block, hash, surface := s.codeModeCatalog(key, entry, true)
		if hash == installed {
			t.Fatal("authority change did not change Tier 1")
		}
		s.setLastSurfaceHash(key, surface)
		got := wscompact.DedupToolCatalog(block, installed)
		if got != block || !strings.Contains(got, "declare namespace ws {") {
			t.Fatal(got)
		}
	}
}

func TestCodeModeCatalogPiggybackExclusions(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	enableCatalogMode(t, s, key)
	_ = s.codeModeEnabled()
	entry, _ := s.lookupSession(key)
	for _, name := range []string{"workflow_manual", "workflow_state"} {
		s.setLastSurfaceHash(key, "000000000000")
		got := s.applyCodeModeSurfacePiggyback(toolTextResponse(nil, "ok", nil), name, key, entry, true, false)
		if catalogResponseText(t, got) != "ok" || s.lastSurfaceHash[key] != "000000000000" {
			t.Fatal(name)
		}
	}
	for _, role := range []string{CompanionRoleBody} {
		entry.companionRole = role
		got := s.applyCodeModeSurfacePiggyback(toolTextResponse(nil, "ok", nil), "runtime.read", key, entry, true, false)
		if catalogResponseText(t, got) != "ok" {
			t.Fatal(role)
		}
	}
}

func TestCodeModeCatalogReadOnlyWorkerDiscoveryAndRuntime(t *testing.T) {
	for _, forwarding := range []bool{false, true} {
		t.Run(fmt.Sprint(forwarding), func(t *testing.T) {
			base, parent := doTestServer(t)
			enableCatalogMode(t, base, parent)
			key, err := NewAgentKeyStore().MintChild(base.root, parent)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv(envHostedSession, "")
			t.Setenv(envHostedSessionKey, "")
			t.Setenv(wsagent.EnvAgentSessionKey, key)
			t.Setenv(envAllowedTools, strings.Join(wsagent.AgentWSTools, ","))
			t.Setenv(wsagent.EnvPermissionLevel, string(wsagent.PermissionReadOnly))
			t.Setenv(wsagent.EnvPiToken, "")
			t.Setenv(wsagent.EnvPiEndpoint, "")
			if forwarding {
				t.Setenv(wsagent.EnvPiToken, "ambient-worker-token")
				t.Setenv(wsagent.EnvPiEndpoint, "http://127.0.0.1:1")
			}
			render := HostedRender{Harness: "claude"}
			t.Cleanup(func() { drainMCPBackground(t) })
			block, err := RenderWorkerToolCatalog(os.Environ(), base.root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			for _, absent := range []string{"namespace agent {", "function set(", "function render("} {
				if strings.Contains(block, absent) {
					t.Fatalf("prompt advertises %q: %s", absent, block)
				}
			}
			if !strings.Contains(block, "function diff(") || !strings.Contains(block, "namespace todo {") {
				t.Fatal(block)
			}
			t.Cleanup(func() { drainMCPBackground(t) })
			rendered, release, err := hostedRenderServer(os.Environ(), base.root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if rendered.workerForwards() || rendered.connectionSessionKey() != "" {
				t.Fatal("throwaway render adopted ambient worker credentials")
			}

			live := NewServerWithOptions(ServerOptions{Root: base.root, Env: os.Environ(), Harness: "claude"})
			defer live.Close()
			entry, found := live.lookupSession(key)
			live.prepareCodeModeAuthority(key, entry)
			ck, sk := live.codeModeCapabilityKeys(key, entry, found)
			visible := discoveryToolNames(live.codeModeVisibleTools(key, entry, found, ck, sk))
			docVisible := discoveryToolNames(live.codeModeDiscoveryTools(key, entry, found))
			if !slices.Equal(sortedCatalogNames(visible), sortedCatalogNames(docVisible)) {
				t.Fatalf("live catalog/doc mismatch: %v / %v", visible, docVisible)
			}
			for _, name := range []string{"agent.spawn", "agent.spawn_batch", "agent.interrupt", "agent.list", "agent.collection_release", "agent.tiers", "agenda.set", "playbook.render"} {
				if visible[name] {
					t.Fatalf("live read-only catalog advertises %s", name)
				}
				assertDocVisibility(t, live, key, name, false)
				resp := runDo(t, live, key, "return ws."+name+"({});")
				// Without forwarding, the session key alone marks this server as a
				// nested worker command, so agent.* is refused ahead of the
				// read-only gate. Other tools still reach that gate.
				want := name + ": permission denied: read-only ws/do calls require ChildSafeWSTools"
				if !forwarding && strings.HasPrefix(name, "agent.") {
					want = name + ": not available to a ws-mcp command started from a worker's shell or exec job"
				}
				// An empty trace shows the refusal preceded every call.
				if text := doResponseText(resp); !responseIsError(resp) || !strings.Contains(text, want) || !strings.Contains(text, "trace (0 calls,") {
					t.Fatalf("%s runtime enforcement: %s", name, text)
				}
			}
			// Mailbox is child-safe; advertised canonical and flattened paths must
			// both pass static validation without sending any message.
			if !visible["mailbox.send"] {
				t.Fatal("read-only worker lost child-safe mailbox.send")
			}
			for _, name := range []string{"mailbox.send", "mailbox_send"} {
				resp := live.preDispatchCheck(context.Background(), doRequest(nil, name,
					doArguments("mailbox.send", map[string]any{"to": "id:test", "content": "test"}, key), nil))
				if responseIsError(resp) {
					t.Fatalf("%s preflight: %s", name, doResponseText(resp))
				}
			}
			// The safe spawn wrapper remains usable on forwarding connections;
			// authority capping is enforced by its existing runtime contract.
			if visible[wsagent.AgentSpawnPlaybookTool] != forwarding {
				t.Fatal("safe spawn wrapper visibility changed")
			}
			for _, name := range []string{"todo.add", "git.diff"} {
				if !visible[name] {
					t.Fatalf("safe tool hidden: %s", name)
				}
				assertDocVisibility(t, live, key, name, true)
			}
			// Non-code-mode call discovery retains its existing runtime surface.
			callVisible := discoveryToolNames(live.callDiscoveryTools(key, entry, found))
			for _, name := range []string{"agenda.set", "playbook.render"} {
				if !callVisible[name] {
					t.Fatalf("ws/call discovery lost %s", name)
				}
			}
		})
	}
}

func TestCodeModeCatalogStatePreamble(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	entry, found := s.lookupSession(key)
	block, hash, _ := s.codeModeCatalog(key, entry, found)
	preamble, _, ok := strings.Cut(block, "```ts")
	if !ok || !strings.Contains(preamble, codeModeStateGuidance) ||
		!strings.Contains(preamble, "ws.local") || !strings.Contains(preamble, "ws.global") {
		t.Fatalf("state guidance missing: %s", block)
	}
	if strings.Contains(preamble, "function set(") || !strings.Contains(block, hash) {
		t.Fatal("invalid preamble or hash")
	}
}

func TestCodeModeCatalogWorkerRestoreProfileParity(t *testing.T) {
	for _, role := range []string{"delegate", "implementer"} {
		t.Run(role, func(t *testing.T) {
			base, parent := doTestServer(t)
			enableCatalogMode(t, base, parent)
			keys := NewAgentKeyStore()
			var key string
			var err error
			if role == "delegate" {
				key, err = keys.MintChild(base.root, parent)
			} else {
				key, _, err = keys.MintPlaybookChild(base.root, parent, role)
			}
			if err != nil {
				t.Fatal(err)
			}
			env := append(os.Environ(), envAllowedTools+"=doc,do,git.diff,git.commit", wsagent.EnvPermissionLevel+"="+string(wsagent.PermissionReadOnly))
			render := HostedRender{Harness: "claude", Worker: true}
			t.Cleanup(func() { drainMCPBackground(t) })
			launch, err := RenderWorkerToolCatalog(env, base.root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(launch, "function diff(") {
				t.Fatal(launch)
			}
			for _, cause := range []string{"compaction", "restart"} {
				t.Cleanup(func() { drainMCPBackground(t) })
				restore, err := RenderHostedRestoreBundle(env, base.root, render, key, cause, nil)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(restore, launch) {
					t.Fatalf("%s catalog mismatch: %s", cause, restore)
				}
				for _, absent := range []string{"function merge(", "function tune(", "function list(", "function remove(", "function index_init(", "function clear(", "function agenda_clear(", "function commit("} {
					if strings.Contains(restore, absent) {
						t.Fatalf("%s advertises %s: %s", cause, absent, restore)
					}
				}
			}
		})
	}
}

func TestCodeModeCatalogWorkerForwardsRendering(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	base, parent := doTestServer(t)
	enableCatalogMode(t, base, parent)
	key, err := NewAgentKeyStore().MintChild(base.root, parent)
	if err != nil {
		t.Fatal(err)
	}
	entry, found := base.lookupSession(key)
	if !found || entry.scope != roleDelegate {
		t.Fatalf("expected roleDelegate child key, got found=%v scope=%q", found, entry.scope)
	}

	makeEnv := func(tools []string, level wsagent.PermissionLevel) []string {
		return append(os.Environ(),
			envHostedSession+"=",
			envHostedSessionKey+"=",
			wsagent.EnvAgentSessionKey+"="+key,
			wsagent.EnvPiToken+"=",
			wsagent.EnvPiEndpoint+"=",
			envAllowedTools+"="+strings.Join(tools, ","),
			wsagent.EnvPermissionLevel+"="+string(level),
		)
	}

	t.Run("read-only reviewer with delegates true sees agent_spawn_playbook adapted for worker", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			harness string
			scheme  string
			wantFn  string
		}{
			{
				name:    "agy-sanitized",
				harness: wsagent.BackendAgy,
				scheme:  wsagent.ToolNameSchemeSanitize,
				wantFn:  "function agent_spawn_playbook(",
			},
			{
				name:    "claude-dotted",
				harness: wsagent.BackendClaude,
				scheme:  "",
				wantFn:  "function spawn_playbook(",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				env := makeEnv(wsagent.AgentWSTools, wsagent.PermissionReadOnly)
				render := HostedRender{Harness: tc.harness, ToolNameScheme: tc.scheme, WorkerForwards: true}
				t.Cleanup(func() { drainMCPBackground(t) })
				block, err := RenderWorkerToolCatalog(env, base.root, render, key)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(block, tc.wantFn) {
					t.Fatalf("missing %q in catalog:\n%s", tc.wantFn, block)
				}
				// Throwaway render server carries no bearer token yet projects worker-adapted tool wording.
				t.Cleanup(func() { drainMCPBackground(t) })
				rendered, release, err := hostedRenderServer(env, base.root, render, key)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
				if rendered.workerForwards() {
					t.Fatal("throwaway render server must never hold forwarding credentials")
				}
				rendered.prepareCodeModeAuthority(key, entry)
				ck, sk := rendered.codeModeCapabilityKeys(key, entry, true)
				if !ck.WorkerForwards {
					t.Fatal("codeCatalogKey.WorkerForwards was false")
				}
				visible := rendered.codeModeVisibleTools(key, entry, true, ck, sk)
				var spawnPB map[string]any
				for _, tool := range visible {
					name := rendered.connectionDescriptor().aliases.canonical(tool["name"].(string))
					if strings.HasPrefix(name, "agent.") && name != wsagent.AgentSpawnPlaybookTool {
						t.Fatalf("read-only reviewer leaked agent tool %s", name)
					}
					if name == wsagent.AgentSpawnPlaybookTool {
						spawnPB = tool
					}
				}
				if spawnPB == nil {
					t.Fatal("agent.spawn_playbook missing from rendered codeModeVisibleTools")
				}
				detail, ok := ToolCatalogDetailForTool(spawnPB, BriefCatalogOptions{Aliases: rendered.connectionDescriptor().aliases.catalogAliases()})
				if !ok {
					t.Fatal("ToolCatalogDetailForTool failed for agent.spawn_playbook")
				}
				var sessionKeyDesc, cwdDesc string
				for _, p := range detail.Parameters {
					switch p.Name {
					case "session_key":
						sessionKeyDesc = p.Description
					case "cwd":
						cwdDesc = p.Description
					}
				}
				if !strings.Contains(sessionKeyDesc, "Your own ws session key, from your instructions.") {
					t.Fatalf("agentWorkerTool did not adapt session_key description: %q", sessionKeyDesc)
				}
				if !strings.Contains(cwdDesc, "relative to your own working directory") {
					t.Fatalf("agentWorkerTool did not adapt cwd description: %q", cwdDesc)
				}

				// Parity with a live token-forwarding worker connection.
				liveEnv := append(slices.Clone(env), wsagent.EnvPiToken+"=live-token", wsagent.EnvPiEndpoint+"=http://127.0.0.1:1")
				live := NewServerWithOptions(ServerOptions{
					Root: base.root, Env: liveEnv, Harness: tc.harness,
					RecordReader: newTestRecordReader(wsagent.Record{
						ReplyID: base.mailboxReplyID(key), WSKey: key, Root: base.root, Backend: tc.harness,
						Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: base.mailboxReplyID(parent)},
					}),
					AgentBackends: wsagent.NewRunner(wsagent.Options{Backends: map[string]wsagent.BackendRegistration{
						tc.harness: {ManualHarness: tc.harness, ToolNameScheme: tc.scheme},
					}}),
				})
				defer live.Close()
				live.prepareCodeModeAuthority(key, entry)
				liveBlock, _, _ := live.codeModeCatalog(key, entry, true)
				if block != liveBlock {
					t.Fatalf("rendered catalog != live forwarding catalog:\nrendered:\n%s\nlive:\n%s", block, liveBlock)
				}
			})
		}
	})

	t.Run("delegates false worker sees no agent tools", func(t *testing.T) {
		noDelegates := slices.DeleteFunc(slices.Clone(wsagent.AgentWSTools), func(name string) bool {
			return name == "agent.spawn" || name == wsagent.AgentSpawnPlaybookTool || name == "agent.spawn_batch"
		})
		env := makeEnv(noDelegates, wsagent.PermissionReadOnly)
		for _, scheme := range []string{"", wsagent.ToolNameSchemeSanitize} {
			render := HostedRender{Harness: wsagent.BackendAgy, ToolNameScheme: scheme, WorkerForwards: true}
			t.Cleanup(func() { drainMCPBackground(t) })
			block, err := RenderWorkerToolCatalog(env, base.root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			// Inspect declarations and the Tier 2 inventory, excluding generic prelude examples.
			_, declarations, ok := strings.Cut(block, "```ts\n")
			if !ok {
				t.Fatal("catalog has no TypeScript declarations")
			}
			for _, absent := range []string{"namespace agent {", "function agent_", "ws.agent_", "ws.agent."} {
				if strings.Contains(declarations, absent) {
					t.Fatalf("delegates:false worker (scheme=%q) leaked %q:\n%s", scheme, absent, block)
				}
			}
		}
	})

	t.Run("explicit-render roleDelegate review-handler sees allowed agent tools adapted for worker", func(t *testing.T) {
		env := makeEnv(wsagent.AgentWSTools, wsagent.PermissionWorkdirWrite)
		render := HostedRender{Harness: wsagent.BackendClaude, WorkerForwards: true}
		t.Cleanup(func() { drainMCPBackground(t) })
		block, err := RenderWorkerToolCatalog(env, base.root, render, key)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"namespace agent {",
			"function spawn(",
			"function spawn_playbook(",
			"function interrupt(",
			"function list(",
			"ws.agent.grant",
			"ws.agent.revoke",
			"ws.agent.tiers",
		} {
			if !strings.Contains(block, want) {
				t.Fatalf("review-handler catalog missing %q:\n%s", want, block)
			}
		}
		for _, absent := range []string{"ws.agent.spawn_batch", "ws.agent.collection_release", "function spawn_batch(", "function collection_release("} {
			if strings.Contains(block, absent) {
				t.Fatalf("review-handler catalog leaked deprecated %q:\n%s", absent, block)
			}
		}
		t.Cleanup(func() { drainMCPBackground(t) })
		rendered, release, err := hostedRenderServer(env, base.root, render, key)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		rendered.prepareCodeModeAuthority(key, entry)
		ck, sk := rendered.codeModeCapabilityKeys(key, entry, true)
		var agentSpawn map[string]any
		for _, tool := range rendered.codeModeVisibleTools(key, entry, true, ck, sk) {
			if tool["name"] == "agent.spawn" {
				agentSpawn = tool
				break
			}
		}
		if agentSpawn == nil {
			t.Fatal("agent.spawn missing from review-handler codeModeVisibleTools")
		}
		if desc, _ := agentSpawn["description"].(string); !strings.Contains(desc, "Completion mail steers running turns or wakes idle parents when clear or failed.") {
			t.Fatalf("agentWorkerTool did not adapt agent.spawn description: %q", desc)
		}
	})

	t.Run("lead render strips WorkerForwards", func(t *testing.T) {
		env := makeEnv(wsagent.AgentWSTools, wsagent.PermissionReadOnly)
		t.Cleanup(func() { drainMCPBackground(t) })
		s, release, err := hostedRenderServer(env, base.root, HostedRender{Harness: wsagent.BackendClaude, WorkerForwards: true}, parent, true)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if s.renderWorkerForwards {
			t.Fatal("stripWorker render must not enable renderWorkerForwards")
		}
	})
}

func TestCodeModeCatalogStateAuthority(t *testing.T) {
	const (
		localRO  = "(session-scoped, read-only): `get(key)`, `keys(prefix?)`"
		localRW  = "(session-scoped): `get(key)`, `set(key, value)`, `del(key)`, `keys(prefix?)`, `clear()`"
		globalRO = "(project-scoped, read-only): `get(key)`, `getWithRev(key)`, `keys(prefix?)`"
		globalRW = "(project-scoped, CAS via `expectedRev` or `update`): `get(key)`, `getWithRev(key)`, `set(key, value, {expectedRev}?)`, `del(key, {expectedRev}?)`, `update(key, fn, {maxRetries}?)`, `keys(prefix?)`"
	)
	for _, tc := range []struct {
		name, permission string
		caller           sessionEntry
		local, global    string
	}{
		{"readonly_worker", "read-only", sessionEntry{scope: roleDelegate}, localRW, globalRO},
		{"write_worker", "workdir-write", sessionEntry{scope: roleDelegate}, localRW, globalRW},
		{"write_lead", "workdir-write", sessionEntry{scope: roleLead}, localRW, globalRW},
		{"leaf", "workdir-write", sessionEntry{scope: roleLeaf}, localRW, globalRO},
		{"studio", "workdir-write", sessionEntry{scope: roleDelegate, companionRole: CompanionRoleRigStudio}, localRO, globalRO},
		{"mini", "workdir-write", sessionEntry{scope: roleDelegate, companionRole: CompanionRoleMiniAssistant}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, key := doTestServer(t)
			t.Setenv(wsagent.EnvPermissionLevel, tc.permission)
			block, _, _ := s.codeModeCatalog(key, tc.caller, true)
			preamble, _, _ := strings.Cut(block, "```ts")
			if tc.local == "" {
				if !strings.Contains(preamble, "Persistent JSON state is unavailable") || strings.Contains(preamble, "ws.global") {
					t.Fatal(preamble)
				}
				return
			}
			if !strings.Contains(preamble, "positional args") {
				t.Fatalf("missing positional args guidance: %s", preamble)
			}
			if !strings.Contains(preamble, "`ws.local` "+tc.local) || !strings.Contains(preamble, "`ws.global` "+tc.global) {
				t.Fatal(preamble)
			}
			if tc.global == globalRO && (strings.Contains(preamble, "expectedRev") || strings.Contains(preamble, "update(")) {
				t.Fatal(preamble)
			}
			if tc.local == localRO && (strings.Contains(preamble, "clear()") || strings.Contains(preamble, "del(key)")) {
				t.Fatal(preamble)
			}
		})
	}
}

func TestCodeModeCatalogStateGuidanceValidateParity(t *testing.T) {
	validCalls := []string{
		`ws.local.get("k");`,
		`ws.local.set("k", { a: 1 });`,
		`ws.local.del("k");`,
		`ws.local.keys();`,
		`ws.local.keys("p");`,
		`ws.local.clear();`,
		`ws.global.get("k");`,
		`ws.global.getWithRev("k");`,
		`ws.global.set("k", 1);`,
		`ws.global.set("k", 1, { expectedRev: 2 });`,
		`ws.global.del("k");`,
		`ws.global.del("k", { expectedRev: 2 });`,
		`ws.global.update("k", (v) => v);`,
		`ws.global.update("k", (v) => v, { maxRetries: 3 });`,
		`ws.global.keys();`,
		`ws.global.keys("p");`,
	}
	for _, script := range validCalls {
		if _, diags, err := wsdo.Validate(script, nil, wsdo.Limits{}); err != nil {
			t.Fatalf("documented call %q failed validation: %v (%+v)", script, err, diags)
		}
	}
	for _, invalid := range []string{
		`ws.local.set({ key: "k", value: 1 });`,
		`ws.global.set("k", 1, 2);`,
		`ws.global.del("k", 2);`,
		`ws.global.update("k", (v) => v, 3);`,
	} {
		if _, _, err := wsdo.Validate(invalid, nil, wsdo.Limits{}); err == nil {
			t.Fatalf("expected validation failure for %q", invalid)
		}
	}
}

func TestCodeModeCatalogExecParity(t *testing.T) {
	for _, mode := range []string{"immutable", "lead", "downgraded", "full", "workdir", "native-auto", "cutover-off"} {
		t.Run(mode, func(t *testing.T) {
			w := werkHelloEnvWorker(t)
			s := w.worker
			if mode == "lead" {
				s.fileWrites.LiveAuthority = true
			}
			if mode == "downgraded" {
				s.fileWrites.Authority = wsfs.AuthorityWorkdirWrite
			}
			if mode == "full" || mode == "workdir" {
				level := wsfs.AuthorityFull
				if mode == "workdir" {
					level = wsfs.AuthorityWorkdirWrite
				}
				s.fileWrites.Authority = level
				s.fileWrites.CurrentAuthority = func() wsfs.Authority { return level }
			}
			if mode == "native-auto" {
				s.approvalStrategy = func() string { return string(wsagent.ApprovalStrategyNativeAuto) }
			}
			if mode == "cutover-off" {
				s.execCutover = ""
			}
			entry, found := s.lookupSession(w.key)
			block, _, _ := s.codeModeCatalog(w.key, entry, found)
			ck, sk := s.codeModeCapabilityKeys(w.key, entry, found)
			visible := discoveryToolNames(s.codeModeVisibleTools(w.key, entry, found, ck, sk))
			for _, name := range cutoverExecTools {
				want := mode == "full" || mode == "workdir" || mode == "immutable" && name != "exec.locked" && name != "exec.write"
				// Native-auto still permits the owner-scoped job readers/control.
				if mode == "native-auto" {
					want = !wsagent.IsNativeAutoIndirectBlockedExec(name) && name != "exec.write" && name != "exec.locked"
				}
				if visible[name] != want {
					t.Fatalf("%s visible=%v want=%v", name, visible[name], want)
				}
				if want && !strings.Contains(block, "namespace exec {") {
					t.Fatal(block)
				}
			}
		})
	}
}

func TestWorkerCutoverDirectToolsParity(t *testing.T) {
	t.Parallel()
	for _, permission := range []wsagent.PermissionLevel{wsagent.PermissionReadOnly, wsagent.PermissionWorkdirWrite} {
		t.Run(string(permission), func(t *testing.T) {
			fx := newParallelFSFixture(t, wsagent.BackendClaude)
			enableCatalogMode(t, fx.s, fx.key)
			env := parallelTestEnv(t, wsstate.EnvCacheHome+"="+fx.s.getenv(wsstate.EnvCacheHome), wsconfig.EnvConfigHome+"="+fx.s.getenv(wsconfig.EnvConfigHome),
				envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","), wsagent.EnvPermissionLevel+"="+string(permission))
			files := &wsfs.FileWriteSession{Root: fx.root, Cwd: fx.root, Authority: wsfs.Authority(permission)}
			render := HostedRender{Harness: wsagent.BackendClaude, Conversation: "child", ExecCutover: wsagent.BackendClaude, NativeReadsRemoved: true, FileWrites: files}
			got, err := RenderWorkerDirectTools(env, fx.root, render, fx.key, wsagent.AgentWSTools)
			if err != nil {
				t.Fatal(err)
			}
			live := NewServerWithOptions(ServerOptions{Root: fx.root, Env: env, Harness: wsagent.BackendClaude, Conversation: "child", ExecCutover: wsagent.BackendClaude, NativeReadsRemoved: true, FileWrites: files, Exec: func() *execjob.Hosted { return &execjob.Hosted{} }})
			defer live.Close()
			// Discovery only needs the presence of the hosted exec service.
			resp := live.handle(context.Background(), request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/list"})
			if resp.Error != nil {
				t.Fatal(resp.Error)
			}
			var want []string
			for _, tool := range resp.Result.(map[string]any)["tools"].([]map[string]any) {
				want = append(want, tool["name"].(string))
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("projection=%v discovery=%v", got, want)
			}
			for _, name := range []string{"fs.read", "fs.grep", "fs.list", "fs.glob", "exec.shell", "exec.run"} {
				if !slices.Contains(got, name) {
					t.Errorf("missing %s: %v", name, got)
				}
			}
			for _, name := range []string{"fs.write", "fs.edit"} {
				if slices.Contains(got, name) != (permission == wsagent.PermissionWorkdirWrite) {
					t.Errorf("authority mismatch %s: %v", name, got)
				}
			}
			if slices.Contains(got, "mailbox.send") {
				t.Fatal("Tier 1 mailbox.send leaked")
			}
		})
	}
}
