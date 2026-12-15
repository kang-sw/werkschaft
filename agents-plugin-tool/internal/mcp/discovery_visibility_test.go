package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestAdapterOnlyDashboardToolsHiddenFromAgentDiscoveryOnly(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	s := NewServer(root, "test")
	defer s.Close()
	s.descriptor = connectionDescriptor{callFallback: true}
	s.descriptorResolved = true

	leadKey := mintCompanionTestKey(t, s, root, "")
	entry, found := s.lookupSession(leadKey)
	if !found {
		t.Fatal("missing lead session entry")
	}

	// 1. tools(), filteredToolsFor(), ordinary tools/list, and callDiscoveryTools keep returning both adapter-only tools per (72).
	filteredNames := discoveryToolNames(s.filteredToolsFor(entry, true))
	callDisc := discoveryToolNames(s.callDiscoveryTools(leadKey, entry, true))
	ordinarySrv := NewServer(root, "test")
	defer ordinarySrv.Close()
	ordinaryToolInventory(t, ordinarySrv)
	listedRaw := callToolsList(t, ordinarySrv)
	for _, name := range []string{dashboardIntakeTool, dashboardInboxDrainTool} {
		if _, ok := generatedToolDefByName(name); !ok {
			t.Fatalf("%s missing from tools()", name)
		}
		if !filteredNames[name] {
			t.Fatalf("filteredToolsFor missing adapter-only %s", name)
		}
		if !strings.Contains(listedRaw, `"`+name+`"`) {
			t.Fatalf("ordinary tools/list missing adapter-only %s", name)
		}
		if !callDisc[name] {
			t.Fatalf("callDiscoveryTools missing adapter-only %s", name)
		}
	}

	// 2. Hidden from codeModeVisibleTools, ws/do <tool-catalog> (including Tier 2 brief index),
	// codeModeDiscoveryTools, and ws/doc (overview + lookup).
	s.prepareCodeModeAuthority(leadKey, entry)
	ck, sk := s.codeModeCapabilityKeys(leadKey, entry, true)
	visible := discoveryToolNames(s.codeModeVisibleTools(leadKey, entry, true, ck, sk))
	docDisc := discoveryToolNames(s.codeModeDiscoveryTools(leadKey, entry, true))
	block, _, _ := s.codeModeCatalog(leadKey, entry, true)
	overview := docList(t, s, leadKey, nil)
	dashOverview := docList(t, s, leadKey, map[string]any{"namespace": "dashboard"})

	for _, name := range []string{dashboardIntakeTool, dashboardInboxDrainTool} {
		if visible[name] {
			t.Fatalf("codeModeVisibleTools leaked adapter-only %s", name)
		}
		if docDisc[name] {
			t.Fatalf("codeModeDiscoveryTools leaked adapter-only %s", name)
		}
		if strings.Contains(block, name) {
			t.Fatalf("<tool-catalog> leaked adapter-only %s:\n%s", name, block)
		}
		assertDocVisibility(t, s, leadKey, name, false)
		resp := s.callTool(context.Background(), doRequest(json.RawMessage("10"), "doc", map[string]any{"session_key": leadKey, "tool": name}, nil))
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "tool not found or not available in this session") {
			t.Fatalf("ws/doc(%s) = %q, want not-found", name, doResponseText(resp))
		}
	}
	for _, row := range append(overview.Tools, dashOverview.Tools...) {
		if isAdapterOnlyTool(row.CanonicalName) {
			t.Fatalf("ws/doc overview leaked adapter-only %+v", row)
		}
	}
}

func TestDeprecatedCompanionAliasesHiddenFromDiscoveryButStillCallable(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	host := &testCompanionHost{}
	s := NewServer(root, "test")
	defer s.Close()
	s.companion = host
	s.descriptor = connectionDescriptor{callFallback: true}
	s.descriptorResolved = true

	leadKey := mintCompanionTestKey(t, s, root, "")
	bodyKey := mintCompanionTestKey(t, s, root, CompanionRoleBody)
	workKey := mintCompanionTestKey(t, s, root, CompanionRoleWork)

	allAliases := []string{
		companionPhonePickupTool,
		companionPhoneReadTool,
		companionPhoneSendTool,
		companionPhonePutdownTool,
		companionDelegateWorkTool,
		delegationReportTool,
	}

	roles := []struct {
		name      string
		key       string
		callable  []string
		forbidden []string
	}{
		{
			name:      "unmarked-lead",
			key:       leadKey,
			callable:  nil,
			forbidden: allAliases,
		},
		{
			name: "companion-body",
			key:  bodyKey,
			callable: []string{
				companionPhonePickupTool,
				companionPhoneReadTool,
				companionPhoneSendTool,
				companionPhonePutdownTool,
				companionDelegateWorkTool,
			},
			forbidden: []string{delegationReportTool},
		},
		{
			name:     "companion-work",
			key:      workKey,
			callable: []string{delegationReportTool},
			forbidden: []string{
				companionPhonePickupTool,
				companionPhoneReadTool,
				companionPhoneSendTool,
				companionPhonePutdownTool,
				companionDelegateWorkTool,
			},
		},
	}

	listedRaw := callToolsList(t, s)
	for _, name := range allAliases {
		if strings.Contains(listedRaw, `"`+name+`"`) {
			t.Fatalf("tools/list leaked deprecated alias %s", name)
		}
	}

	regs := wsagent.BuiltinBackendRegistrations()
	reg := regs[wsagent.BackendClaude]
	opts := ServerOptions{Root: root, Version: "test", Env: os.Environ()}

	staticPaths, _ := doStaticPaths(s.connectionDescriptor())
	for _, name := range allAliases {
		if !slices.Contains(staticPaths, name) {
			t.Fatalf("doStaticPaths missing %s", name)
		}
	}

	for _, role := range roles {
		t.Run(role.name, func(t *testing.T) {
			entry, found := s.lookupSession(role.key)
			if !found {
				t.Fatalf("missing session entry for %s", role.name)
			}

			// 1. ws/call listing and schema inspection hide all 6 aliases.
			callList := callToolWithKey(t, s, 2, role.key, "call", nil)
			for _, name := range allAliases {
				if strings.Contains(callList, name) {
					t.Fatalf("%s ws/call list leaked %s: %s", role.name, name, callList)
				}
				rawSchema := callToolOnce(t, s, 3, "call", map[string]any{"session_key": role.key, "tool": name})
				if !callResponseIsError(t, rawSchema) || !strings.Contains(rawSchema, "tool not available") {
					t.Fatalf("%s ws/call schema inspection exposed %s: %s", role.name, name, rawSchema)
				}
			}

			// 2. ws/doc overview and lookup hide all 6 aliases.
			overview := docList(t, s, role.key, nil)
			for _, row := range overview.Tools {
				if isCompanionDeprecatedAlias(row.CanonicalName) {
					t.Fatalf("%s ws/doc overview leaked %+v", role.name, row)
				}
			}
			for _, name := range allAliases {
				assertDocVisibility(t, s, role.key, name, false)
				resp := s.callTool(context.Background(), doRequest(json.RawMessage("4"), "doc", map[string]any{"session_key": role.key, "tool": name}, nil))
				if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "tool not found or not available in this session") {
					t.Fatalf("%s ws/doc(%s) = %q, want not-found", role.name, name, doResponseText(resp))
				}
			}

			// 3. codeModeVisibleTools and ws/do <tool-catalog> hide all 6 aliases.
			s.prepareCodeModeAuthority(role.key, entry)
			ck, sk := s.codeModeCapabilityKeys(role.key, entry, true)
			visible := discoveryToolNames(s.codeModeVisibleTools(role.key, entry, true, ck, sk))
			block, _, _ := s.codeModeCatalog(role.key, entry, true)
			for _, name := range allAliases {
				if visible[name] {
					t.Fatalf("%s codeModeVisibleTools leaked %s", role.name, name)
				}
				if strings.Contains(block, name) || strings.Contains(block, "ws."+name) {
					t.Fatalf("%s codeModeCatalog leaked %s:\n%s", role.name, name, block)
				}
			}

			// 4. ClaudeNativeAutoAllowedTools hides all 6 aliases.
			allowed, err := ClaudeNativeAutoAllowedTools(opts, reg, role.key)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range allAliases {
				sanitized := "mcp__ws__" + claudeRuleName(name)
				if slices.Contains(allowed, sanitized) {
					t.Fatalf("%s native-auto allowlist leaked %s: %v", role.name, sanitized, allowed)
				}
			}

			// 5. Runtime dispatch remains callable for the role's permitted aliases
			// and returns the deprecation notice (not "tool not available").
			aliasArgs := func(name string) map[string]any {
				args := map[string]any{"session_key": role.key}
				switch name {
				case companionPhoneSendTool:
					args["text"] = "legacy ping"
				case companionPhonePutdownTool:
					args["style"] = "normal"
					args["next"] = "ambient"
				case companionDelegateWorkTool:
					args["brief"] = "legacy task"
				case delegationReportTool:
					args["delegation_id"] = "del-1"
					args["status"] = "done"
					args["result"] = "ok"
				}
				return args
			}
			for _, name := range role.callable {
				txt, isErr := invokeCompanionTestTool(t, s, name, aliasArgs(name))
				if isErr || !strings.Contains(txt, `"deprecated":true`) || strings.Contains(txt, "tool not available") {
					t.Fatalf("%s direct dispatch %s = (%q, isErr=%v), want deprecated notice", role.name, name, txt, isErr)
				}
				callTxt, callErr := invokeCompanionTestTool(t, s, "call", map[string]any{"tool": name, "arguments": aliasArgs(name)})
				if callErr || !strings.Contains(callTxt, `"deprecated":true`) {
					t.Fatalf("%s ws/call dispatch %s = (%q, isErr=%v), want deprecated notice", role.name, name, callTxt, callErr)
				}
			}
			for _, name := range role.forbidden {
				resp := invokeCompanionTestToolRaw(t, s, name, aliasArgs(name))
				if resp.Error == nil || !strings.Contains(resp.Error.Message, "tool not available") {
					t.Fatalf("%s forbidden %s = %+v, want tool-not-available RPC error", role.name, name, resp)
				}
			}
		})
	}

	// Phone posture refusal points callers to companion.act, never the hidden phone_putdown alias.
	bodyEntry, _ := s.lookupSession(bodyKey)
	s.companion = &fakePostureCompanionHost{posture: wsdashboard.CompanionPosturePhone}
	refusal := s.companionPostureRefusal("runtime.read", bodyKey, bodyEntry, true)
	if !strings.Contains(refusal, companionActTool) || strings.Contains(refusal, companionPhonePutdownTool) {
		t.Fatalf("companionPostureRefusal = %q, want %s and no hidden %s", refusal, companionActTool, companionPhonePutdownTool)
	}
}

func TestDeprecatedCompanionAliasesRetainRuntimeContractParity(t *testing.T) {
	t.Parallel()

	allAliases := []string{
		companionPhonePickupTool,
		companionPhoneReadTool,
		companionPhoneSendTool,
		companionPhonePutdownTool,
		companionDelegateWorkTool,
		delegationReportTool,
	}
	for _, env := range [][]string{nil, {"WS_MCP_NO_AGENT=1", "WS_MCP_NAMESPACE=wsflow", "WS_MCP_SETUP_TOOL=setup"}} {
		names := LeadToolNamesFromEnv(env, "test")
		for _, name := range allAliases {
			if !slices.Contains(names, name) {
				t.Fatalf("LeadToolNamesFromEnv(%v) missing %s", env, name)
			}
		}
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "runtime.json"))
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Tools map[string]string `json:"tools"`
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	for _, name := range allAliases {
		if _, ok := contract.Tools[name]; !ok {
			t.Fatalf("runtime.json missing %s", name)
		}
	}
}
