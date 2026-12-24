package mcp

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestResolveAgentDirectLeadTierAndStrictInspection(t *testing.T) {
	f := roleRenderFixture(t)
	f.s.callerBinding = tierRootBinding{replyID: f.s.mailboxReplyID(f.leadKey)}
	opts := f.s.sessionConfigOptions(f.leadKey)
	for _, harness := range []string{"codex", "claude"} {
		for _, size := range wsconfig.TierSizes {
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, size, "", harness+"-"+size, harness, "low"); err != nil {
				t.Fatal(err)
			}
		}
	}
	setGlobalConfigForTest(t, f.s, f.leadKey, wsconfig.ItemAgentRejectBareSpawnTier, "true")
	for _, size := range wsconfig.TierSizes {
		for _, tc := range []struct {
			harness, lead, key, want string
		}{
			{"codex", "claude", "", "claude"},
			{"codex", "codex", f.leadKey, "codex"},
			{"codex", "", f.leadKey, "claude"},
			{"codex", "", "", "codex"},
		} {
			args := map[string]any{"tier": " @LEAD." + strings.ToUpper(size) + " ", "harness": tc.harness, "format": "json"}
			if tc.key != "" {
				args["session_key"] = tc.key
			}
			if tc.lead != "" {
				args["lead_harness"] = tc.lead
			}
			resp := callToolOnce(t, f.s, 2, "config.resolve_agent", args)
			var got resolveAgentTierResult
			if toolIsError(t, resp) || json.Unmarshal([]byte(toolText(t, resp)), &got) != nil || got.Backend != tc.want || got.Model != tc.want+"-"+size || !strings.Contains(got.Trace, "[@lead]") {
				t.Fatalf("%s %+v: %s", size, tc, resp)
			}
		}
		got, err := f.s.resolveAgentTier("@lead."+size, "", "", "<caller>")
		backend, model, effort, from, wantErr := wsconfig.ResolveAgentTierForHarness(opts, size, "")
		if wantErr != nil || err != nil || got.Backend != backend || got.Model != model || got.Effort != effort || got.ResolvedFrom != from || !strings.Contains(got.Trace, "[@lead]") {
			t.Fatalf("symbolic %s: %+v %v (want %s %s %s %s, %v)", size, got, err, backend, model, effort, from, wantErr)
		}
		resp := callToolOnce(t, f.s, 3, "config.resolve_agent", map[string]any{"tier": "@lead." + size, "harness": "", "format": "json"})
		var preview resolveAgentTierResult
		if toolIsError(t, resp) || json.Unmarshal([]byte(toolText(t, resp)), &preview) != nil || preview.Model != model || !strings.Contains(preview.Trace, "[@lead]") {
			t.Fatalf("empty-harness preview %s: %s", size, resp)
		}
		if got, err := f.s.resolveAgentTier(size, "codex", f.leadKey); err != nil || got.Model != "codex-"+size {
			t.Fatalf("strict inspection %s: %+v %v", size, got, err)
		}
		resolver := wsagent.NewTierBindingResolver(opts, f.s.agentBackends()...)
		model, _, compat, ok := f.s.renderTierBindingCompat("codex", "codex", "@lead."+size, opts, resolver, f.leadKey, "claude")
		if !ok || model != "claude-"+size || compat != "claude."+size {
			t.Fatalf("direct render %s: %s %s %v", size, model, compat, ok)
		}
		// An explicit lead harness is simulation context: harness-only on both sides.
		text := f.s.withRecommendedRenderBindingIn("path", "codex", "@lead."+size, opts, f.leadKey, wsconfig.TierContext{CallerHarness: f.s.playbookHarness(), LeadHarness: "claude"})
		if !strings.Contains(text, "recommended-model: claude-"+size) || !strings.Contains(text, "recommended-tier: claude."+size) {
			t.Fatalf("direct render recommendation: %s", text)
		}
	}
}

func TestStrictRenderRecommendationsRespectSessionAndNativeMode(t *testing.T) {
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"role-pb/role-pb.md": rolePlaybookContent,
		"bare-pb/bare-pb.md": "---\nkind: render\nrole: leaf\ntier: small\n---\nWork.\n",
	}))
	f := daemonRenderFixture(t)
	for _, size := range wsconfig.TierSizes {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(f.s.configOptions(), size, "", "codex-"+size, "codex", "low"); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		global, session, init, role, bare string
	}{
		{"false", "", codexInitDaemon, "medium", "small"},
		{"true", "", codexInitDaemon, "ticket-worker:medium", "codex.small"},
		{"false", "true", codexInitDaemon, "ticket-worker:medium", "codex.small"},
		{"true", "false", codexInitDaemon, "medium", "small"},
		{"true", "true", codexInitNative, "medium", "small"},
	} {
		if tc.init == codexInitNative {
			// This fixture starts with forwarding credentials; remove them
			// to exercise a native caller that does not list agent tools.
			f.s.env = newProcEnv(append(f.s.environ(), wsagent.EnvPiToken+"=", wsagent.EnvPiEndpoint+"="))
		}
		setGlobalConfigForTest(t, f.s, f.leadKey, wsconfig.ItemAgentRejectBareSpawnTier, tc.global)
		if tc.session != "" {
			if err := f.s.sessions.setOverride(f.leadKey, wsconfig.ItemAgentRejectBareSpawnTier, tc.session); err != nil {
				t.Fatal(err)
			}
		} else if err := f.s.sessions.deleteOverride(f.leadKey, wsconfig.ItemAgentRejectBareSpawnTier); err != nil {
			t.Fatal(err)
		}
		for _, pb := range []struct{ name, tier, size string }{{"role-pb", tc.role, "medium"}, {"bare-pb", tc.bare, "small"}} {
			got := metadata(renderResponse(t, f.s, f.leadKey, pb.name, tc.init, nil))
			want := "recommended-tier: " + pb.tier + "\nrecommended-model: codex-" + pb.size + "\nrecommended-reasoning-effort: low"
			if got != want {
				t.Fatalf("%+v %s: got %q want %q", tc, pb.name, got, want)
			}
		}
	}
	// A daemon caller with no detected harness gets a portable direct lead tier.
	f.s.rootMu.Lock()
	f.s.sessionHarness = ""
	f.s.rootMu.Unlock()
	f.s.agents = newFakePiAgents()
	f.s.descriptor = connectionDescriptor{}
	f.s.descriptorResolved = true
	setGlobalConfigForTest(t, f.s, f.leadKey, wsconfig.ItemAgentRejectBareSpawnTier, "true")
	if err := f.s.sessions.deleteOverride(f.leadKey, wsconfig.ItemAgentRejectBareSpawnTier); err != nil {
		t.Fatal(err)
	}
	text := f.s.withRecommendedRenderBindingIn("path", "", "small", f.s.configOptions(), f.leadKey, f.s.tierContext(f.s.playbookHarness(), f.leadKey))
	if !strings.Contains(text, "recommended-tier: @lead.small") {
		t.Fatalf("unknown harness recommendation: %s", text)
	}
}

func TestStrictRenderPreservesResolvedBareRouting(t *testing.T) {
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"bare-pb/bare-pb.md": "---\nkind: render\ntier: small\n---\nWork.\n",
	}))
	f := daemonRenderFixture(t)
	for _, tc := range []struct {
		harness, tier, model, effort string
	}{
		{"codex", "small", "codex-small", "low"},
		{"claude", "large", "claude-large", "high"},
	} {
		resp := callToolOnce(t, f.s, 20, "config.tune", map[string]any{
			"key": "agents.tier", "scope": "global", "harness": tc.harness,
			"value": map[string]any{"tier": tc.tier, "model": tc.model, "effort": tc.effort},
		})
		if toolIsError(t, resp) {
			t.Fatalf("set %s tier: %s", tc.harness, resp)
		}
	}
	setGlobalConfigForTest(t, f.s, f.leadKey, wsconfig.ItemAgentRejectBareSpawnTier, "true")
	for _, tc := range []struct {
		global, project, want string
	}{
		{"", `{"bare":{"small":"claude.large"}}`, "recommended-tier: claude.large\nrecommended-model: claude-large\nrecommended-reasoning-effort: high"},
		{`{"bundles":{"bundle-small":{"harness":"claude","model":"claude-bundle","effort":"low"}}}`, `{"bare":{"small":"bundle-small"}}`, "recommended-tier: bundle-small\nrecommended-model: claude-bundle\nrecommended-reasoning-effort: low"},
	} {
		if tc.global != "" {
			setRouting(t, f.s, tc.global)
		}
		setProjectRouting(t, f, tc.project)
		if routed := resolveAgent(t, f, 19, "small", "codex"); routed.Backend != "claude" {
			t.Fatalf("routing not applied for %s: %+v", tc.project, routed)
		}
		got := metadata(renderResponse(t, f.s, f.leadKey, "bare-pb", codexInitDaemon, nil))
		if got != tc.want {
			t.Fatalf("strict bare routing %s: got %q want %q", tc.project, got, tc.want)
		}
	}
}

func TestStrictTierPolicyBooleanAndScopes(t *testing.T) {
	f := roleRenderFixture(t)
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeRepo, wsconfig.ScopeProject, wsconfig.ScopeSession} {
		resolver := f.s.sessionResolver(f.leadKey, nil)
		for _, tc := range []struct {
			value string
			want  bool
		}{{"false", false}, {" TRUE ", true}, {"on", true}, {"1", true}, {"YES", true}, {"invalid", false}, {"", false}} {
			if err := resolver.Set(wsconfig.ItemAgentRejectBareSpawnTier, tc.value, wsconfig.SetOptions{ExplicitScope: scope, SessionKey: f.leadKey}); err != nil {
				t.Fatal(err)
			}
			if got := f.s.rejectBareSpawnTier(f.leadKey); got != tc.want {
				t.Fatalf("%s %q: %v", scope, tc.value, got)
			}
		}
	}
}

func TestStrictDynamicTierRouterLeadAndForwardedSpawnAndBatch(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	// Mint a real worker capability before enabling classification.
	resp := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
		"prompt": "parent", "tier": "@lead.large", "authority": "workdir-write", "format": "json",
	})
	var spawned wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(resp), &spawned); err != nil || spawned.Address == "" {
		t.Fatalf("worker: %s %v", resp, err)
	}
	spec, _ := f.claudeWork.waitStart(t, 0)
	daemon := httptest.NewServer(f.runner.Handler())
	t.Cleanup(daemon.Close)
	forward := NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Harness: "claude", EphemeralPool: f.pool,
		Env: []string{"PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"),
			wsagent.EnvPiToken + "=" + spec.WSMCP.Env[wsagent.EnvPiToken], wsagent.EnvPiEndpoint + "=" + daemon.URL},
	})
	t.Cleanup(forward.Close)
	key, err := forward.sessions.mint(f.root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentRejectBareSpawnTier, "true")
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	f.claudePool.replyFn = func(prompt string) (string, error) {
		for _, size := range wsconfig.TierSizes {
			if strings.Contains(prompt, "\n- "+size+" (") {
				t.Errorf("classifier advertised bare tier %s", size)
			}
		}
		return `{"tier":"codex.small"}`, nil
	}
	for _, tc := range []struct {
		name string
		s    *Server
		key  string
	}{{"lead", f.server, f.key}, {"forwarded", forward, key}} {
		t.Run(tc.name, func(t *testing.T) {
			before := f.claudePool.callCount()
			for _, tier := range []string{"small", "haiku", "core", "sonnet", "deep", "opus", "xlarge"} {
				resp := callToolOnce(t, tc.s, 3, "agent.spawn", map[string]any{
					"session_key": tc.key, "prompt": "bare", "tier": tier, "authority": "read-only", "format": "json",
				})
				if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "agent.reject_bare_spawn_tier") {
					t.Fatalf("bare %s: %s", tier, resp)
				}
			}
			out := batchToolResult(t, tc.s, tc.key, map[string]any{"agents": []any{batchObject("bare")}})
			if len(out.Results) != 1 || out.Results[0].OK || !strings.Contains(out.Results[0].Error, "agent.reject_bare_spawn_tier") {
				t.Fatalf("bare batch: %+v", out)
			}
			if f.claudePool.callCount() != before || f.codexPool.callCount() != 0 {
				t.Fatal("bare request invoked classifier")
			}
			valid := map[string]any{"prompt": "role", "tier": "explore:small", "authority": "read-only", "format": "json"}
			resp := callToolWithKey(t, tc.s, 4, tc.key, "agent.spawn", valid)
			var got wsagent.AgentSpawnResult
			if err := json.Unmarshal([]byte(resp), &got); err != nil || got.Address == "" {
				t.Fatalf("valid role: %s %v", resp, err)
			}
			delete(valid, "format")
			delete(valid, "session_key")
			out = batchToolResult(t, tc.s, tc.key, map[string]any{"agents": []any{valid}})
			if len(out.Results) != 1 || !out.Results[0].OK || f.claudePool.callCount() != before+2 {
				t.Fatalf("valid batch: %+v; classifier calls=%d", out, f.claudePool.callCount())
			}
		})
	}
}
