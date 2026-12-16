package mcp

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type researchCaptureHost struct {
	mu       sync.Mutex
	requests []wsagent.WebResearchRequest
}

func (h *researchCaptureHost) RunWebResearch(_ context.Context, _ <-chan struct{}, req wsagent.WebResearchRequest) (wsagent.WebResearchResult, error) {
	h.mu.Lock()
	h.requests = append(h.requests, req)
	h.mu.Unlock()
	return wsagent.WebResearchResult{Outcome: wsagent.WebResearchOutcomeDone, Text: "Supported. [Official source](https://example.org/v3)."}, nil
}

func TestWebResearchVisibilityAndDispatch(t *testing.T) {
	cases := []struct {
		name, backend, provider, mode, search, siwc string
		allowed, worker, unbound, invalid, isolated bool
		companion                                   string
		custom                                      *bool
	}{
		{name: "auto local", backend: "werk", provider: "local/test", allowed: true},
		{name: "auto OpenRouter search", backend: "werk"},
		{name: "auto OpenRouter no search", backend: "werk", search: "false", allowed: true},
		{name: "auto OpenAI without SIWC", backend: "werk", provider: "openai", allowed: true},
		{name: "auto OpenAI SIWC", backend: "werk", provider: "openai", siwc: "true"},
		{name: "auto OpenAI search off", backend: "werk", provider: "openai", siwc: "true", search: "false", allowed: true},
		{name: "auto unknown provider", backend: "werk", provider: "other", allowed: true},
		{name: "off local", backend: "werk", provider: "local/test", mode: "off"},
		{name: "always OpenRouter", backend: "werk", mode: "always", allowed: true},
		{name: "Claude always allowlisted", backend: "claude", mode: "always"},
		{name: "Codex always allowlisted", backend: "codex", mode: "always"},
		{name: "AGY always allowlisted", backend: "agy", mode: "always"},
		{name: "unbound always", backend: "werk", mode: "always", unbound: true},
		{name: "revoked authority", backend: "werk", mode: "always", invalid: true},
		{name: "read-only leaf worker", backend: "werk", provider: "local/test", worker: true, allowed: true},
		{name: "read-only leaf worker off", backend: "werk", provider: "local/test", mode: "off", worker: true},
		{name: "isolated helper", backend: "werk", mode: "always", isolated: true},
		{name: "Rig Studio", backend: "werk", mode: "always", companion: CompanionRoleRigStudio},
		{name: "companion body", backend: "werk", mode: "always", companion: CompanionRoleBody},
		{name: "custom enabled", backend: "custom-research", mode: "always", custom: boolPtr(true), allowed: true},
		{name: "custom disabled", backend: "custom-research", mode: "always", custom: boolPtr(false)},
	}
	for _, tc := range cases {
		for _, codeMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/code=%v", tc.name, codeMode), func(t *testing.T) {
				setupWorkflowManualNoteEnv(t)
				root := t.TempDir()
				initGit(t, root)
				keys := NewAgentKeyStore()
				var key string
				var err error
				if tc.companion != "" {
					key, err = keys.MintCompanionLead(root, tc.companion)
				} else if tc.worker {
					key, err = keys.Mint(root)
				} else {
					key, err = keys.MintLead(root)
				}
				if err != nil {
					t.Fatal(err)
				}
				env := append(os.Environ(), envAllowedTools+"=web.research,doc,do,call")
				if tc.worker {
					env = append(env, envHostedSession+"=", envHostedSessionKey+"=", wsagent.EnvPiToken+"=worker-capability", wsagent.EnvPermissionLevel+"=read-only", wsagent.EnvAgentSessionKey+"="+key)
				} else {
					env = append(env, envHostedSession+"=1", envHostedSessionKey+"="+key)
				}
				rec := wsagent.Record{ReplyID: wsmailbox.ReplyID(key), WSKey: key, Root: root, Cwd: root, Lead: !tc.worker, Backend: tc.backend, Provider: tc.provider, WebResearchOnly: tc.isolated, RootLeadHarness: tc.backend, CompanionRole: tc.companion}
				regs := wsagent.BuiltinBackendRegistrations()
				if tc.custom != nil {
					regs[tc.backend] = wsagent.BackendRegistration{Lifecycle: wsagent.LifecyclePolicy{WebResearchTool: *tc.custom}}
				}
				owner := rec.ReplyID
				if tc.unbound {
					owner = ""
				}
				authority := wsfs.AuthorityReadOnly
				if tc.invalid {
					authority = ""
				}
				host := &researchCaptureHost{}
				s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, Harness: tc.backend, Conversation: owner,
					CallerBinding: stubCallerBinding{backend: tc.backend}, AgentBackends: stubBackendRegistry{regs: regs},
					RecordReader: newTestRecordReader(rec), WebResearch: host,
					FileWrites: &FileWriteSession{Root: root, Authority: authority, CurrentAuthority: func() wsfs.Authority { return authority }},
				})
				t.Cleanup(s.Close)
				r := s.sessionResolver(key, builtinConfigDefaults())
				for k, v := range map[string]string{wsconfig.ItemWerkWebResearch: tc.mode, wsconfig.ItemWerkWebSearch: tc.search, wsconfig.ItemWerkWebSearchSIWC: tc.siwc} {
					if v != "" {
						if err := r.Set(k, v, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
							t.Fatal(err)
						}
					}
				}
				if codeMode {
					enableCatalogMode(t, s, key)
				}
				// Exercise the envelope as well as direct MCP dispatch.
				s.connectionDescriptor()
				s.descriptor.callFallback = true
				advertised := s.connectionDescriptor().aliases.advertised("web.research")
				names := codeModeListedNames(t, s)
				if names[advertised] != tc.allowed {
					t.Fatalf("tools/list research=%v want %v: %v", names[advertised], tc.allowed, names)
				}
				// Companion roles intentionally restrict doc itself. Their direct gate is
				// still checked below; ordinary caller roles exercise exact schema lookup.
				if tc.companion == "" {
					assertDocVisibility(t, s, key, "web.research", tc.allowed)
					_, failed, _ := invokeToolRaw(t, s, "call", map[string]any{"tool": advertised, "session_key": key})
					if failed == tc.allowed {
						t.Fatalf("ws/call schema failed=%v allowed=%v", failed, tc.allowed)
					}
				}
				if tc.worker {
					text, failed, _ := invokeToolRaw(t, s, "do", map[string]any{"session_key": key, "code": "return ws.web.research({prompt: 'Find official version 3 evidence.'});"})
					if failed == tc.allowed {
						t.Fatalf("read-only script research failed=%v allowed=%v: %s", failed, tc.allowed, text)
					}
				}
				text, failed, _ := invokeToolRaw(t, s, advertised, map[string]any{"prompt": "Verify version 3; cite official sources."})
				if failed == tc.allowed {
					t.Fatalf("direct dispatch failed=%v allowed=%v: %s", failed, tc.allowed, text)
				}
				if tc.allowed {
					if !strings.Contains(text, "https://example.org/v3") {
						t.Fatal(text)
					}
					host.mu.Lock()
					req := host.requests[0]
					host.mu.Unlock()
					if req.Owner != owner || req.Caller.Parent.ReplyID != owner || req.Caller.Harness != tc.backend || req.Caller.VerifiedBackend != tc.backend || req.Caller.Root != root || req.Caller.WorkDir != root {
						t.Fatalf("caller: %+v", req.Caller)
					}
					wantKind := wsagent.ParentLead
					if tc.worker {
						wantKind = wsagent.ParentConversation
					}
					if req.Caller.Parent.Kind != wantKind {
						t.Fatalf("parent = %+v", req.Caller.Parent)
					}
					if !strings.Contains(req.SystemPrompt, wsagent.PlaybookWebResearchOnlyMarker) || strings.Contains(req.SystemPrompt, "playbookCredential") {
						t.Fatalf("system prompt: %s", req.SystemPrompt)
					}
					if s.agents != nil {
						t.Fatal("fixture must exercise host without AgentHost")
					}
				} else {
					host.mu.Lock()
					n := len(host.requests)
					host.mu.Unlock()
					if n != 0 {
						t.Fatalf("denied dispatch started %d requests", n)
					}
				}
			})
		}
	}
}

func boolPtr(b bool) *bool { return &b }

func TestWebResearchCachedCodeModeProjectionAndLiveConfig(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: append(os.Environ(), envHostedSession+"=1", envHostedSessionKey+"="+key), Conversation: wsmailbox.ReplyID(key),
		CallerBinding: stubCallerBinding{backend: "werk"}, RecordReader: newTestRecordReader(wsagent.Record{ReplyID: wsmailbox.ReplyID(key), Lead: true, Provider: "local/test"})})
	t.Cleanup(s.Close)
	enableCatalogMode(t, s, key)
	entry, _ := s.lookupSession(key)
	s.prepareCodeModeAuthority(key, entry)
	ck, sk := s.codeModeCapabilityKeys(key, entry, true)
	if !sk.WebResearch {
		t.Fatal("expected research")
	}
	// Exercise a cold projection as well as repeated cache hits.
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 8 {
		ck, sk = s.codeModeCapabilityKeys(key, entry, true)
		visible := s.codeModeVisibleTools(key, entry, true, ck, sk)
		if !slices.ContainsFunc(visible, func(d map[string]any) bool {
			return s.connectionDescriptor().aliases.canonical(d["name"].(string)) == "web.research"
		}) {
			t.Fatal("research lost")
		}
		s.codeModeCatalog(key, entry, true)
	}
	if n := wsstate.FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("projection file I/O=%d", n)
	}
	r := s.sessionResolver(key, builtinConfigDefaults())
	for _, mode := range []string{"off", "always", "off"} {
		if err := r.Set(wsconfig.ItemWerkWebResearch, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		names := codeModeListedNames(t, s)
		if names[s.connectionDescriptor().aliases.advertised("web.research")] != (mode == "always") {
			t.Fatalf("next tools/list did not apply %s", mode)
		}
	}
	if slices.Contains(wsagent.ChildSafeWSTools, "web.research") {
		t.Fatal("research leaked into native child-safe allowlist")
	}
}

func TestWebResearchValidationAndUnavailableHost(t *testing.T) {
	t.Parallel()

	s := NewServer(t.TempDir(), "test")
	t.Cleanup(s.Close)
	for _, args := range []map[string]any{nil, {"prompt": " \n\t "}} {
		if resp := s.callWebResearch(context.Background(), nil, args); !responseIsError(resp) {
			t.Fatal(resp)
		}
	}
	resp := s.callWebResearch(context.Background(), nil, map[string]any{"prompt": "Versioned evidence"})
	if !responseIsError(resp) || !strings.Contains(resp.Result.(map[string]any)["content"].([]map[string]string)[0]["text"], "unavailable") {
		t.Fatal(resp)
	}
}

func TestWebResearchWorkerInheritsSessionPolicy(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	root := t.TempDir()
	initGit(t, root)
	keys := NewAgentKeyStore()
	parent, err := keys.MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	child, err := keys.MintChild(root, parent)
	if err != nil {
		t.Fatal(err)
	}
	rec := wsagent.Record{ReplyID: wsmailbox.ReplyID(child), WSKey: child, Root: root, Cwd: root, Backend: "werk"}
	host := &researchCaptureHost{}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test",
		Env:          append(os.Environ(), envHostedSession+"=", envHostedSessionKey+"=", wsagent.EnvAgentSessionKey+"="+child, wsagent.EnvPiToken+"=worker", wsagent.EnvPermissionLevel+"=read-only", envAllowedTools+"=web.research,doc,do"),
		Conversation: rec.ReplyID, CallerBinding: stubCallerBinding{backend: "werk"}, RecordReader: newTestRecordReader(rec), WebResearch: host})
	t.Cleanup(s.Close)
	r := s.sessionResolver(parent, builtinConfigDefaults())
	set := func(k, v string) {
		t.Helper()
		if err := r.Set(k, v, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: parent}); err != nil {
			t.Fatal(err)
		}
	}
	if s.hostedSessionKey() != "" {
		t.Fatal("worker must not gain hosted authority")
	}
	set(wsconfig.ItemWerkWebResearch, "always")
	set(wsconfig.ItemWerkWebResearchMaxUses, "3")
	set(wsconfig.ItemWerkWebResearchSyncWindowSeconds, "17")
	for _, codeMode := range []bool{false, true} {
		if codeMode {
			enableCatalogMode(t, s, child)
			s.codeModeMu.Lock()
			s.codeModeResolved = false
			s.codeModeMu.Unlock()
		}
		if !codeModeListedNames(t, s)[s.connectionDescriptor().aliases.advertised("web.research")] {
			t.Fatal("worker did not inherit always")
		}
		text, failed, _ := invokeToolRaw(t, s, "web.research", map[string]any{"prompt": "Find cited evidence"})
		if failed {
			t.Fatal(text)
		}
		host.mu.Lock()
		req := host.requests[len(host.requests)-1]
		host.mu.Unlock()
		if req.Caller.PolicyKey != child || req.MaxUses != 3 || req.SyncWindow != 17*time.Second {
			t.Fatalf("inherited request: %+v", req)
		}
	}
	set(wsconfig.ItemWerkWebResearch, "off")
	if s.webResearchTools() {
		t.Fatal("worker ignored inherited off")
	}
	set(wsconfig.ItemWerkWebResearch, "auto")
	set(wsconfig.ItemWerkWebSearch, "false")
	if !s.webResearchTools() {
		t.Fatal("worker ignored inherited search off")
	}
	// A daemon record also supplies config identity when a worker omits its env key.
	s.env = newProcEnv(append(os.Environ(), envHostedSession+"=", envHostedSessionKey+"=", wsagent.EnvAgentSessionKey+"="))
	if s.webResearchSessionKey() != child || !s.webResearchTools() {
		t.Fatal("record key fallback lost session policy")
	}
}

func TestWebResearchIneligibleBackendDoesNoConfigIO(t *testing.T) {
	for _, backend := range []string{"claude", "codex", "agy", ""} {
		t.Run(backend, func(t *testing.T) {
			s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Conversation: "bound", CallerBinding: stubCallerBinding{backend: backend}})
			t.Cleanup(s.Close)
			// A nil store makes an accidental session/config lookup fail immediately.
			s.sessions = nil
			before := wsstate.FileIOCounters()["file_io_total"]
			if s.webResearchTools() || s.webResearchToolsForRole(sessionEntry{scope: roleLead}) {
				t.Fatal("non-research backend admitted")
			}
			if n := wsstate.FileIOCounters()["file_io_total"] - before; n != 0 {
				t.Fatalf("ineligible backend file I/O=%d", n)
			}
		})
	}
}

func TestWebResearchPlaybookLanguageAndResourceOverrides(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(fmt.Sprint(custom), func(t *testing.T) {
			setupWorkflowManualNoteEnv(t)
			if custom {
				useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
					"web-research/web-research.md": `---
kind: render
tier: small
variables:
  - WorkflowLang
---
Custom research instructions.
{{.WorkflowLang}}
`,
				}))
			}
			root := t.TempDir()
			initGit(t, root)
			key, err := NewAgentKeyStore().MintLead(root)
			if err != nil {
				t.Fatal(err)
			}
			owner := wsmailbox.ReplyID(key)
			host := &researchCaptureHost{}
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test",
				Env: append(os.Environ(), envHostedSession+"=1", envHostedSessionKey+"="+key), Conversation: owner,
				CallerBinding: stubCallerBinding{backend: "werk"}, WebResearch: host})
			t.Cleanup(s.Close)
			r := s.sessionResolver(key, builtinConfigDefaults())
			if err := r.Set(wsconfig.ItemWorkflowLang, "Korean", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: key}); err != nil {
				t.Fatal(err)
			}
			resp := s.callWebResearch(context.Background(), nil, map[string]any{"prompt": "Find current evidence."})
			if responseIsError(resp) {
				t.Fatal(resp)
			}
			host.mu.Lock()
			req := host.requests[0]
			host.mu.Unlock()
			instruction := wsagent.WorkflowLanguageInstruction("Korean")
			if strings.Count(req.SystemPrompt, instruction) != 1 {
				t.Fatalf("language instruction missing or repeated: %s", req.SystemPrompt)
			}
			if strings.Contains(req.SystemPrompt, key) || strings.Contains(req.SystemPrompt, "Your ws session_key") {
				t.Fatal("research received credentials")
			}
			if !strings.Contains(req.SystemPrompt, wsagent.PlaybookWebResearchOnlyMarker) {
				t.Fatal("missing isolated marker")
			}
			if custom && !strings.Contains(req.SystemPrompt, "Custom research instructions.") {
				t.Fatal("resource override ignored")
			}
		})
	}
}
