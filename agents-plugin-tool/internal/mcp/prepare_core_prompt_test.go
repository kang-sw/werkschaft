package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestPrepareCorePromptWordBudgetAndAnchors(t *testing.T) {
	for _, variant := range []struct {
		name         string
		all, sidecar bool
	}{
		{name: "default"},
		{name: "all-raw", all: true},
		{name: "all-sidecar", all: true, sidecar: true},
	} {
		t.Run(variant.name, func(t *testing.T) {
			s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
			key := f.hosted
			bindPrepareTestCapabilities(t, s, key)
			enableCatalogMode(t, s, key)
			setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
			if variant.all {
				for _, item := range []string{wsconfig.ItemWorkflowWhiteboardEnabled, wsconfig.ItemWorkflowTrackerEnabled} {
					setPrepareConfig(t, s, key, item, "on")
				}
				if err := wsstate.NewManager(s.stateOptions()).SetParallelWorktreeMode(s.root, true); err != nil {
					t.Fatal(err)
				}
			}
			rec, _ := f.records.RecordByReplyID(s.conversation)
			rec.BoardSidecarEnabled = variant.sidecar
			f.records.Set(rec)
			if s.effectivePrepareMode(key) != PrepareModeEnforce {
				t.Fatal("fixture did not activate enforce")
			}
			root, err := s.resolveRsrcRoot("")
			if err != nil {
				t.Fatal(err)
			}
			resolver := s.sessionResolver(key, builtinConfigDefaults())
			body, skeptical, err := s.renderLeadCoreBody(root, key, true, s.sessionConfigOptions(key), &resolver)
			if err != nil {
				t.Fatal(err)
			}
			if words := len(strings.Fields(body)); words < 500 || words > 800 {
				t.Fatalf("rendered body has %d words, want 500–800:\n%s", words, body)
			} else {
				t.Logf("rendered body: %d words", words)
			}
			for _, token := range []string{"ws.fs_read", "payload_path", `format:"json"`, "max_bytes:4096", "next_offset", "next_byte_offset", "byte_offset"} {
				if !strings.Contains(body, token) {
					t.Errorf("manifest read contract missing %q", token)
				}
			}
			body, err = s.finishManualBody(body, key, s.root, false, skeptical, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			for _, anchor := range []string{"**Session invariant:**", "### User preferences"} {
				if count := strings.Count(body, anchor); count != 1 {
					t.Errorf("%s count=%d, want 1", anchor, count)
				}
			}
			if !strings.Contains(body, "lead-revive") {
				t.Error("missing standalone recovery target")
			}
			if variant.all {
				if strings.Count(body, "### Whiteboard") != 1 {
					t.Error("whiteboard trigger missing or duplicated")
				}
				if strings.Contains(body, "whiteboard.execute") != variant.sidecar {
					t.Error("whiteboard trigger selected the wrong execution surface")
				}
				if !strings.Contains(body, wsagent.ParallelWorktreeDirective) || !strings.Contains(body, "review_watermark_sweep") {
					t.Error("parallel-mode trigger missing")
				}
				for _, absent := range []string{"### Immediate sweep", "<wb:topic", "<wb:panel", "command-syntax"} {
					if strings.Contains(body, absent) {
						t.Errorf("core retained full-procedure token %q", absent)
					}
				}
			}
			assertNoMarkerSyntax(t, "core", body)
			if strings.Contains(body, "{{.") {
				t.Error("unexpanded template variable")
			}
			manual, err := s.renderWorkflowManualParts(map[string]any{"session_key": key}, true)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(manual.static, "**Session invariant:**") != 1 || !strings.Contains(manual.static, "# Workflow Core") {
				t.Error("workflow_manual did not select the core exactly once")
			}
			// Hosted workflow_state has its own catalog/notes delivery shape.
			// The core must preserve the same volatile state/notes suffix as
			// the canonical manual on this connection.
			setPrepareMode(t, s, key, PrepareModeShadow, wsconfig.ScopeGlobal)
			canonical, err := s.renderWorkflowManualParts(map[string]any{"session_key": key}, true)
			if err != nil {
				t.Fatal(err)
			}
			if manual.volatile != canonical.volatile {
				t.Errorf("core changed volatile suffix:\ncore=%s\ncanonical=%s", manual.volatile, canonical.volatile)
			}
		})
	}
}

func TestPrepareCorePromptPeersTrigger(t *testing.T) {
	const trigger = "**Hosted peers and command cards:**"
	for _, variant := range []struct {
		name, allowed string
		want          bool
	}{
		{name: "neither-family", allowed: "prepare,do,workflow_manual"},
		{name: "hiring", allowed: "prepare,do,workflow_manual,session.request_hire", want: true},
		{name: "roster", allowed: "prepare,do,workflow_manual,session.roster", want: true},
	} {
		t.Run(variant.name, func(t *testing.T) {
			s, key := doTestServer(t)
			bindPrepareTestCapabilities(t, s, key)
			// doTestServer demands an empty allowlist; narrow it afterwards.
			t.Setenv(envAllowedTools, variant.allowed+",fs.read")
			enableCatalogMode(t, s, key)
			setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
			for _, args := range []map[string]any{
				{"session_key": key},
				{"session_key": freshBootstrapKey, "root": s.root},
			} {
				sessionKey := args["session_key"].(string)
				if s.effectivePrepareMode(sessionKey) != PrepareModeEnforce {
					t.Fatalf("%s: fixture did not activate enforce", sessionKey)
				}
				manual, err := s.renderWorkflowManualParts(args, false)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(manual.static, "# Workflow Core") {
					t.Fatalf("%s: core not selected", sessionKey)
				}
				if got := strings.Contains(manual.static, trigger); got != variant.want {
					t.Errorf("%s: peers trigger=%t, want %t", sessionKey, got, variant.want)
				}
			}
		})
	}
}

func TestPrepareCorePromptLanguageAndPersistedOverride(t *testing.T) {
	s, key := doTestServer(t)
	bindPrepareTestCapabilities(t, s, key)
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	setPrepareConfig(t, s, key, wsconfig.ItemWorkflowLang, "Korean")
	const preference = "fixture-preference-unique"
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	if err := resolver.Set("prompt.UserPreferenceSection.all", preference, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: key}); err != nil {
		t.Fatal(err)
	}
	manual, err := s.renderWorkflowManualParts(map[string]any{"session_key": key}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, expanded := range []string{preference, resolveWorkflowLangVar("Korean"), key} {
		if !strings.Contains(manual.static, expanded) {
			t.Errorf("missing expanded value %q", expanded)
		}
	}
	assertNoMarkerSyntax(t, "core override", manual.static)
}

func TestPrepareCorePromptCanonicalReadAndPalette(t *testing.T) {
	s, key := doTestServer(t)
	bindPrepareTestCapabilities(t, s, key)
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	root, err := s.resolveRsrcRoot("")
	if err != nil {
		t.Fatal(err)
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	body, _, err := s.renderManualBody(nil, root, key, true, s.sessionConfigOptions(key), &resolver)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "# Workflow Core") {
		t.Fatal("canonical renderer selected the core")
	}
	palette := mustPreparePalette(t, s, key)
	for _, id := range []string{"run-section", "review-section", "ticket-section", "delegate-section"} {
		if !palette.hasRule(id) {
			t.Errorf("canonical palette lost %s", id)
		}
	}
	read := toolText(t, callToolOnce(t, s, 10, "playbook.read", map[string]any{"session_key": key, "name": workflowManualPlaybookName}))
	if strings.Contains(read, "# Workflow Core") || !strings.Contains(read, "# Workflow Manual") {
		t.Fatal("explicit playbook.read did not remain canonical")
	}
}

func TestPrepareCorePromptLegacyModes(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, "degraded"} {
		t.Run(mode, func(t *testing.T) {
			s, key := doTestServer(t)
			bindPrepareTestCapabilities(t, s, key)
			enableCatalogMode(t, s, key)
			configured := mode
			if mode == "degraded" {
				configured = PrepareModeEnforce
				setPrepareConfig(t, s, key, wsconfig.ItemMCPCodeMode+".all", "off")
			}
			setPrepareMode(t, s, key, configured, wsconfig.ScopeGlobal)
			manual, err := s.renderWorkflowManualParts(map[string]any{"session_key": key}, false)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(manual.static, "# Workflow Core") || !strings.Contains(manual.static, "# Workflow Manual") {
				t.Fatalf("%s selected core", mode)
			}
		})
	}
}

func TestPrepareCorePromptWorkspaceModes(t *testing.T) {
	t.Run("vanilla", func(t *testing.T) {
		s, key, _ := matrixRole(t, "Lead", wsflowmode.ModeVanilla, PrepareModeEnforce, false)
		if s.effectivePrepareMode(key) != PrepareModeEnforce {
			t.Fatal("fixture did not activate enforce")
		}
		manual, err := s.renderWorkflowManualParts(map[string]any{"session_key": key}, false)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(manual.static, "# Workflow Core") || !strings.Contains(manual.static, "# Workflow Manual") {
			t.Fatal("vanilla manual did not remain canonical")
		}
	})
	t.Run("plain", func(t *testing.T) {
		s, lead := doTestServer(t)
		enableCatalogMode(t, s, lead)
		setPrepareMode(t, s, lead, PrepareModeEnforce, wsconfig.ScopeGlobal)
		plain := t.TempDir()
		key, err := s.sessions.mint(plain, roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		bindPrepareTestCapabilities(t, s, key)
		if s.effectivePrepareMode(key) != PrepareModeEnforce {
			t.Fatal("fixture did not activate enforce")
		}
		for _, args := range []map[string]any{
			{"session_key": key},
			{"session_key": freshBootstrapKey, "root": plain},
		} {
			manual, err := s.renderWorkflowManualParts(args, false)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(manual.static, "# Workflow Core") || !strings.Contains(manual.static, "# Workflow Manual") {
				t.Fatal("plain-folder manual did not remain canonical")
			}
		}
	})
	t.Run("fresh-git", func(t *testing.T) {
		s, key := doTestServer(t)
		bindPrepareTestCapabilities(t, s, key)
		enableCatalogMode(t, s, key)
		setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
		if s.effectivePrepareMode(freshBootstrapKey) != PrepareModeEnforce {
			t.Fatal("fixture did not activate fresh enforce")
		}
		manual, err := s.renderWorkflowManualParts(map[string]any{"session_key": freshBootstrapKey, "root": s.root}, false)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(manual.static, "# Workflow Core") || strings.Count(manual.static, "**Session invariant:**") != 1 {
			t.Fatal("fresh Git render did not select the core exactly once")
		}
	})
}

func TestPrepareCorePromptHybridToolContract(t *testing.T) {
	tool, ok := generatedToolDefByName("prepare")
	if !ok {
		t.Fatal("prepare tool missing")
	}
	for _, token := range []string{"ws/do", "ws.fs_read", "ws/fs.read", "payload_path", `format:"json"`, "max_bytes:4096", "next_offset", "next_byte_offset", "byte_offset"} {
		if !strings.Contains(tool["description"].(string), token) {
			t.Errorf("prepare tool read contract missing %q", token)
		}
	}
	schema := toolInputSchema("prepare")
	properties := schema["properties"].(map[string]any)
	if step, ok := properties["step"].(map[string]string); !ok || step["type"] != "string" {
		t.Fatal("optional step input missing")
	}
	for _, required := range schema["required"].([]string) {
		if required == "step" {
			t.Fatal("step must remain optional")
		}
	}
}
