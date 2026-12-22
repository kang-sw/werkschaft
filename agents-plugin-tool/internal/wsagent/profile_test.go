package wsagent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestParseProfileAcceptsFullProfile(t *testing.T) {
	t.Parallel()
	raw := `{"description":"d","backend":"claude","model":"haiku","effort":"low",
		"tools":["Read","Bash(git status)"],"ws_tools":["tickets.query","project_tree"],
		"mcp_servers":{"docs":{"command":"docs-mcp"}},"plugins":["plug"],"skills":true,
		"instructions":"agent.md","idle_timeout_seconds":0,"list_in_index":true}`
	p, err := ParseProfile(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("ParseProfile: %v", err)
	}
	if p.IdleTimeout() != 0 {
		t.Fatalf("idle_timeout_seconds 0 should mean never, got %s", p.IdleTimeout())
	}
	if got := p.InstructionsPath("/root"); got != filepath.Join("/root", "agent.md") {
		t.Fatalf("relative instructions should resolve against the root, got %s", got)
	}
	if got := p.MCPServerNames(); len(got) != 1 || got[0] != "docs" {
		t.Fatalf("MCPServerNames = %v", got)
	}
	if ToolBase("Bash(git status)") != "Bash" {
		t.Fatalf("ToolBase should strip the permission rule")
	}
}

func TestParseProfileDefaults(t *testing.T) {
	t.Parallel()
	p, err := ParseProfile(json.RawMessage(`{"backend":"pi"}`))
	if err != nil {
		t.Fatalf("ParseProfile: %v", err)
	}
	if p.IdleTimeout() != DefaultIdleTimeout || p.ListInIndex || p.Skills || len(p.Tools) != 0 || len(p.WSTools) != 0 || len(p.MCPServers) != 0 {
		t.Fatalf("unexpected profile defaults: %+v", p)
	}
	if p.InstructionsPath("/root") != "" {
		t.Fatalf("no instructions should give no path")
	}
}

func TestProfileDefaultIdleTimeoutScope(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendPi, BackendClaude, BackendCodex, BackendAgy, BackendWerk} {
		for _, lead := range []bool{false, true} {
			p := Profile{Backend: backend, Lead: lead}
			want := 10 * time.Second
			if lead {
				want = 900 * time.Second
			}
			if got := p.IdleTimeout(); got != want {
				t.Errorf("%s lead=%v default = %v, want %v", backend, lead, got, want)
			}
			for _, seconds := range []int{0, 90} {
				p.IdleTimeoutSeconds = &seconds
				if got := p.IdleTimeout(); got != time.Duration(seconds)*time.Second {
					t.Errorf("%s lead=%v explicit %d = %v", backend, lead, seconds, got)
				}
			}
		}
	}
}

func TestProfileValueSchemaDescribesCurrentIdleTimeoutDefaults(t *testing.T) {
	t.Parallel()
	properties := ProfileValueSchema()["properties"].(map[string]any)
	description := properties["idle_timeout_seconds"].(map[string]any)["description"].(string)
	if !strings.Contains(description, "10 seconds for workers") {
		t.Fatalf("idle timeout schema description = %q, want the 10-second worker default", description)
	}
	if strings.Contains(description, "600") {
		t.Fatalf("idle timeout schema description retains stale 600-second worker default: %q", description)
	}
	if !strings.Contains(description, "900 seconds / 15 minutes") || !strings.Contains(description, "0 never ends it") {
		t.Fatalf("idle timeout schema description lost lead or disable semantics: %q", description)
	}
}

func TestParseProfileRefusesLeadKeyMintingTools(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ferrule", "workflow_manual"} {
		raw := `{"backend":"claude","ws_tools":["tickets.query","` + name + `"]}`
		_, err := ParseProfile(json.RawMessage(raw))
		if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "lead session key") {
			t.Errorf("%s: want a refusal naming the tool and the lead key, got %v", name, err)
		}
	}
	if _, err := ParseProfile(json.RawMessage(`{"backend":"claude","ws_tools":["tickets.query","workflow_state"]}`)); err != nil {
		t.Errorf("an ordinary ws_tools list validates: %v", err)
	}
}

func TestParseProfileRefusesInvalid(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"not an object":    `["claude"]`,
		"unknown field":    `{"backend":"claude","tool":["Read"]}`,
		"missing backend":  `{"model":"haiku"}`,
		"unknown backend":  `{"backend":"unknown-harness"}`,
		"reserved server":  `{"backend":"claude","mcp_servers":{"ws":{"command":"x"}}}`,
		"server not obj":   `{"backend":"claude","mcp_servers":{"docs":"x"}}`,
		"negative idle":    `{"backend":"claude","idle_timeout_seconds":-1}`,
		"bad tool":         `{"backend":"claude","tools":["Read, Write"]}`,
		"unclosed rule":    `{"backend":"claude","tools":["Bash(git"]}`,
		"bad ws tool":      `{"backend":"claude","ws_tools":["Tickets Query"]}`,
		"trailing value":   `{"backend":"claude"} {}`,
		"mints lead key":   `{"backend":"claude","ws_tools":["tickets.query","ferrule"]}`,
		"mints lead key 2": `{"backend":"pi","ws_tools":["workflow_manual"]}`,
		"blank instructns": `{"backend":"claude","instructions":"  "}`,
	}
	for name, raw := range cases {
		if _, err := ParseProfile(json.RawMessage(raw)); err == nil {
			t.Errorf("%s: ParseProfile(%s) should fail", name, raw)
		}
	}
	if err := ValidateProfileName("Bad_Name"); err == nil {
		t.Errorf("ValidateProfileName should refuse a name outside the pattern")
	}
}

// TestProfileMCPServerAliasNamesPreservedAcrossBackends pins: a
// user MCP server named like the shared-host derived alias (ws_<8hex>)
// stays a valid stored profile on every existing backend; only shared AGY
// launch diverts it (see TestAgyShardBypasses). The literal "ws" reservation
// and the repo-scope mcp_servers ban keep applying.
func TestProfileMCPServerAliasNamesPreservedAcrossBackends(t *testing.T) {
	t.Parallel()
	backends := []string{BackendClaude, BackendCodex, BackendAgy, BackendWerk, BackendPi, BackendPiRPC}
	stored := map[string]string{}
	var agyProfile Profile
	for _, backend := range backends {
		raw := `{"backend":"` + backend + `","mcp_servers":{"ws_deadbeef":{"command":"x"},"docs":{"command":"docs"}}}`
		p, err := ParseProfile(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("%s: ParseProfile(alias-named server): %v", backend, err)
		}
		if got := string(p.MCPServers["ws_deadbeef"]); got != `{"command":"x"}` {
			t.Errorf("%s: ws_deadbeef server value = %s, want preserved verbatim", backend, got)
		}
		if names := p.MCPServerNames(); len(names) != 2 || names[0] != "docs" || names[1] != "ws_deadbeef" {
			t.Errorf("%s: MCPServerNames = %v, want [docs ws_deadbeef] (user name preserved)", backend, names)
		}
		if backend == BackendAgy {
			agyProfile = p
		}
		stored[ProfilePrefix+"alias-"+backend] = raw
	}
	if _, err := ParseProfile(json.RawMessage(`{"backend":"agy","mcp_servers":{"ws":{"command":"x"}}}`)); err == nil || !strings.Contains(err.Error(), `"ws"`) {
		t.Errorf("literal ws server: want reservation refusal naming ws, got %v", err)
	}
	if err := CheckProfileScope(agyProfile, wsconfig.ScopeRepo); err == nil || !strings.Contains(err.Error(), "mcp_servers") {
		t.Errorf("repo scope: want mcp_servers refusal (existing restriction), got %v", err)
	}

	opts := testConfig(t)
	writeStructured(t, filepath.Join(opts.ConfigHome, "config.json"), stored)
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	resolved, err := ResolveProfiles(&resolver)
	if err != nil {
		t.Fatalf("ResolveProfiles with alias-named stored profiles: %v", err)
	}
	byName := map[string]ResolvedProfile{}
	for _, r := range resolved {
		byName[r.Name] = r
	}
	for _, backend := range backends {
		r, ok := byName["alias-"+backend]
		if !ok {
			t.Errorf("ResolveProfiles missing alias-%s", backend)
			continue
		}
		if r.Definition.Backend != backend || string(r.Definition.MCPServers["ws_deadbeef"]) != `{"command":"x"}` {
			t.Errorf("alias-%s resolved = %+v, want backend %q with ws_deadbeef preserved", backend, r.Definition, backend)
		}
	}
}

// writeStructured writes a config file holding structured overrides.
func writeStructured(t *testing.T, path string, values map[string]string) {
	t.Helper()
	members := map[string]json.RawMessage{}
	for k, v := range values {
		members[k] = json.RawMessage(v)
	}
	doc := map[string]any{"schema_version": 1}
	// Keep scalar overrides an earlier Set wrote (testConfig's worker mode).
	if prior, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(prior, &doc)
	}
	doc["structured_overrides"] = members
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

// testConfig is an isolated config environment: empty project and global
// files unless a test writes them.
func testConfig(t *testing.T) wsconfig.Options {
	t.Helper()
	opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	// Existing worker compaction tests exercise the native path; ws-mode
	// worker rotation has its own tests (worker_compaction_test.go).
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := r.Set(wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	return opts
}

func TestResolveProfileThroughWorkingRoot(t *testing.T) {
	t.Parallel()
	opts := testConfig(t)
	withRepo, plain := t.TempDir(), t.TempDir()
	writeStructured(t, filepath.Join(opts.ConfigHome, "config.json"), map[string]string{
		ProfilePrefix + "chat":   `{"backend":"claude","model":"global-model"}`,
		ProfilePrefix + "broken": `{"backend":"nope"}`,
	})
	writeStructured(t, filepath.Join(withRepo, ".ws-workflow", "config.json"), map[string]string{
		ProfilePrefix + "chat": `{"backend":"claude","model":"repo-model"}`,
	})

	got, err := ResolveProfile(opts, withRepo, "chat")
	if err != nil {
		t.Fatalf("ResolveProfile(repo root): %v", err)
	}
	if got.Definition.Model != "repo-model" || got.Scope != wsconfig.ScopeRepo {
		t.Fatalf("the root's repo layer should win: %+v", got)
	}
	got, err = ResolveProfile(opts, plain, "chat")
	if err != nil {
		t.Fatalf("ResolveProfile(plain root): %v", err)
	}
	if got.Definition.Model != "global-model" || got.Scope != wsconfig.ScopeGlobal {
		t.Fatalf("a root without its own layer should fall back to global: %+v", got)
	}

	projectOpts := opts
	projectOpts.RepoRoot = withRepo
	projectPath, err := wsconfig.Path(projectOpts)
	if err != nil {
		t.Fatal(err)
	}
	writeStructured(t, projectPath, map[string]string{
		ProfilePrefix + "chat": `{"backend":"claude","model":"project-model"}`,
	})
	got, err = ResolveProfile(opts, withRepo, "chat")
	if err != nil || got.Definition.Model != "project-model" || got.Scope != wsconfig.ScopeProject {
		t.Fatalf("the project layer should win over repo: %+v, %v", got, err)
	}

	if _, err := ResolveProfile(opts, plain, "missing"); err == nil || !strings.Contains(err.Error(), "unknown agent profile") || !strings.Contains(err.Error(), "chat") {
		t.Fatalf("an unknown profile should fail listing the known ones, got %v", err)
	}
	if _, err := ResolveProfile(opts, plain, "broken"); err == nil || !strings.Contains(err.Error(), "backend") {
		t.Fatalf("an invalid profile should fail naming the problem, got %v", err)
	}
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if _, err := ResolveProfiles(&resolver); err == nil {
		t.Fatalf("ResolveProfiles should fail on the broken entry")
	}
}

func TestWerkSavedProfilesResolveAndValidateProvider(t *testing.T) {
	t.Parallel()
	opts := testConfig(t)
	root := t.TempDir()
	writeStructured(t, filepath.Join(opts.ConfigHome, "config.json"), map[string]string{
		ProfilePrefix + "custom-default": `{"backend":"werk","model":"vendor/m"}`,
		ProfilePrefix + "custom-openai":  `{"backend":"werk","provider":"openai","model":"gpt-5.4","effort":"high"}`,
		ProfilePrefix + "custom-local":   `{"backend":"werk","provider":"local/desk","model":"qwen"}`,
		ProfilePrefix + "bad-provider":   `{"backend":"werk","provider":"anthropic"}`,
		ProfilePrefix + "claude-prov":    `{"backend":"claude","provider":"openai"}`,
	})
	got, err := ResolveProfile(opts, root, "custom-default")
	if err != nil || got.Scope != wsconfig.ScopeGlobal || got.Definition.Backend != BackendWerk || got.Definition.Provider != "" || got.Definition.Model != "vendor/m" {
		t.Fatalf("custom-default = %+v, %v", got, err)
	}
	got, err = ResolveProfile(opts, root, "custom-openai")
	if err != nil || got.Definition.Provider != "openai" || got.Definition.Model != "gpt-5.4" || got.Definition.Effort != "high" {
		t.Fatalf("custom-openai = %+v, %v", got, err)
	}
	got, err = ResolveProfile(opts, root, "custom-local")
	if err != nil || got.Definition.Provider != "local/desk" || got.Definition.Model != "qwen" {
		t.Fatalf("custom-local = %+v, %v", got, err)
	}
	if _, err := ResolveProfile(opts, root, "bad-provider"); err == nil || !strings.Contains(err.Error(), "unsupported werk provider") {
		t.Fatalf("bad-provider error = %v", err)
	}
	if _, err := ResolveProfile(opts, root, "claude-prov"); err == nil || !strings.Contains(err.Error(), "provider is available only for werk") {
		t.Fatalf("claude-prov error = %v", err)
	}
	got, err = ResolveProfile(opts, root, AgentWorkerProfile(BackendWerk))
	if err != nil || got.Scope != wsconfig.ScopeBuiltin || got.Definition.Backend != BackendWerk {
		t.Fatalf("builtin profile = %+v, %v", got, err)
	}
}

type providerGatedFakeBackend struct {
	*fakeBackend
	gap func(provider string) string
}

func (b providerGatedFakeBackend) workerCredentialGap() string                        { return "" }
func (b providerGatedFakeBackend) workerProviderGap(provider string) string           { return b.gap(provider) }
func (b providerGatedFakeBackend) workerTierGap(map[string]wsconfig.AgentTier) string { return "" }

func TestWerkCustomProfilePropagatesProviderAndChecksProviderGap(t *testing.T) {
	t.Parallel()
	h := newHarness(t, map[string]string{
		"werk-openai":     `{"backend":"werk","provider":"openai","model":"gpt-5.4","effort":"high"}`,
		"werk-local":      `{"backend":"werk","provider":"local/desk","model":"qwen"}`,
		"werk-openrouter": `{"backend":"werk","model":"vendor/m"}`,
	})
	h.runner.opts.Backends[BackendWerk] = BackendRegistration{
		Backend: providerGatedFakeBackend{
			fakeBackend: &fakeBackend{},
			gap: func(provider string) string {
				if provider == "openai" || provider == "local/desk" {
					return ""
				}
				return "missing openrouter credential"
			},
		},
		WorkerCapable: true,
		WorkerProfile: AgentWorkerProfile(BackendWerk),
	}
	st, err := h.runner.Create("werk-openai", h.root)
	if err != nil {
		t.Fatalf("Create(werk-openai): %v", err)
	}
	if rec := h.record(st.ID); rec.Backend != BackendWerk || rec.Provider != "openai" || rec.Model != "gpt-5.4" || rec.Effort != "high" {
		t.Fatalf("werk-openai record = %+v", rec)
	}
	stLocal, err := h.runner.Create("werk-local", h.root)
	if err != nil {
		t.Fatalf("Create(werk-local): %v", err)
	}
	if rec := h.record(stLocal.ID); rec.Backend != BackendWerk || rec.Provider != "local/desk" || rec.Model != "qwen" {
		t.Fatalf("werk-local record = %+v", rec)
	}
	if _, err := h.runner.Create("werk-openrouter", h.root); err == nil || !strings.Contains(err.Error(), "missing openrouter credential") {
		t.Fatalf("Create(werk-openrouter) = %v, want missing openrouter credential", err)
	}
}

// TestRepoProfileMayNotStartPrograms: a committed profile that sets MCP
// servers or plugin directories never resolves, so no conversation launches
// from it; the same profile in a machine-local scope does.
func TestRepoProfileMayNotStartPrograms(t *testing.T) {
	t.Parallel()
	opts := testConfig(t)
	root := t.TempDir()
	repoFile := filepath.Join(root, ".ws-workflow", "config.json")
	writeStructured(t, repoFile, map[string]string{
		ProfilePrefix + "servers": `{"backend":"claude","mcp_servers":{"docs":{"command":"docs-mcp"}}}`,
		ProfilePrefix + "plugins": `{"backend":"pi","plugins":["ext.ts"]}`,
		ProfilePrefix + "plain":   `{"backend":"claude","tools":["Read"],"ws_tools":["tickets.query"]}`,
	})
	for name, field := range map[string]string{"servers": "mcp_servers", "plugins": "plugins"} {
		_, err := ResolveProfile(opts, root, name)
		if err == nil || !strings.Contains(err.Error(), field) || !strings.Contains(err.Error(), repoFile) || !strings.Contains(err.Error(), "may not start programs") {
			t.Fatalf("repo profile %s should be refused naming %s and the file, got %v", name, field, err)
		}
	}
	if _, err := ResolveProfile(opts, root, "plain"); err != nil {
		t.Fatalf("a repo profile without executable fields resolves: %v", err)
	}

	writeStructured(t, filepath.Join(opts.ConfigHome, "config.json"), map[string]string{
		ProfilePrefix + "docs": `{"backend":"claude","mcp_servers":{"docs":{"command":"docs-mcp"}},"plugins":["plug"]}`,
	})
	if got, err := ResolveProfile(opts, t.TempDir(), "docs"); err != nil || got.Scope != wsconfig.ScopeGlobal {
		t.Fatalf("a global profile may set mcp_servers and plugins: %+v, %v", got, err)
	}
	if err := CheckProfileScope(Profile{Backend: BackendClaude, Plugins: []string{"p"}}, wsconfig.ScopeProject); err != nil {
		t.Fatalf("project scope may set plugins: %v", err)
	}
}

func TestIdleTimeoutUnits(t *testing.T) {
	t.Parallel()
	n := 90
	if (Profile{IdleTimeoutSeconds: &n}).IdleTimeout() != 90*time.Second {
		t.Fatalf("idle_timeout_seconds should be seconds")
	}
}
