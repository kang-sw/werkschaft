package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// dynamicRouterFakeBackend captures ephemeral classifier invocations and serves
// controllable replies, delays, or errors without spawning external processes.
type dynamicRouterFakeBackend struct {
	mu       sync.Mutex
	specs    []wsagent.StartSpec
	prompts  []string
	replyFn  func(prompt string) (string, error)
	startErr error
	delay    time.Duration
}

func (b *dynamicRouterFakeBackend) Start(_ context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	b.mu.Lock()
	b.specs = append(b.specs, spec)
	startErr := b.startErr
	b.mu.Unlock()
	if startErr != nil {
		return nil, startErr
	}
	return &dynamicRouterFakeProc{
		backend: b,
		events:  make(chan wsagent.Event, 8),
	}, nil
}

func (b *dynamicRouterFakeBackend) callCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.prompts)
}

func (b *dynamicRouterFakeBackend) startCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.specs)
}

func (b *dynamicRouterFakeBackend) lastPrompt() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.prompts) == 0 {
		return ""
	}
	return b.prompts[len(b.prompts)-1]
}

type dynamicRouterFakeProc struct {
	backend   *dynamicRouterFakeBackend
	events    chan wsagent.Event
	mu        sync.Mutex
	closed    bool
	closeOnce sync.Once
}

func (p *dynamicRouterFakeProc) Events() <-chan wsagent.Event { return p.events }

func (p *dynamicRouterFakeProc) Send(text string) error {
	p.backend.mu.Lock()
	p.backend.prompts = append(p.backend.prompts, text)
	fn := p.backend.replyFn
	delay := p.backend.delay
	p.backend.mu.Unlock()

	go func() {
		if delay > 0 {
			time.Sleep(delay)
		}
		p.mu.Lock()
		closed := p.closed
		p.mu.Unlock()
		if closed {
			return
		}
		reply := `{"tier":"small"}`
		var err error
		if fn != nil {
			reply, err = fn(text)
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		if err != nil {
			p.events <- wsagent.Event{TurnEnd: true, TurnError: err.Error()}
			p.mu.Unlock()
			return
		}
		p.events <- wsagent.Event{
			Live: &wslive.Event{Kind: wslive.KindReply, Text: reply, Final: true},
		}
		p.events <- wsagent.Event{TurnEnd: true}
		p.mu.Unlock()
	}()
	return nil
}

func (p *dynamicRouterFakeProc) Interrupt() error       { return nil }
func (p *dynamicRouterFakeProc) SetModel(string) error  { return nil }
func (p *dynamicRouterFakeProc) SetEffort(string) error { return nil }
func (p *dynamicRouterFakeProc) Close() error {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		close(p.events)
		p.mu.Unlock()
	})
	return nil
}

// dynamicRouterSpawnFixture builds a real Server + real *wsagent.Runner + real
// *wsagent.EphemeralPool backed by in-memory fake backends so both classifier
// resolution and final Runner.AgentSpawn resolution run end to end.
type dynamicRouterSpawnFixture struct {
	server     *Server
	runner     *wsagent.Runner
	pool       *wsagent.EphemeralPool
	key        string
	root       string
	cfg        wsconfig.Options
	claudeWork *routeBackend
	codexWork  *routeBackend
	claudePool *dynamicRouterFakeBackend
	codexPool  *dynamicRouterFakeBackend
	piRPCPool  *dynamicRouterFakeBackend
}

func newDynamicRouterSpawnFixture(t *testing.T, configure ...func(*wsagent.Options)) *dynamicRouterSpawnFixture {
	t.Helper()
	setupMailboxTestEnv(t)
	t.Setenv(envConfigManifests, wsManifests())
	root := t.TempDir()
	initGit(t, root)
	dir := t.TempDir()

	claudeWork := &routeBackend{}
	codexWork := &routeBackend{}
	piRPCWork := &routeBackend{}
	regs := map[string]wsagent.BackendRegistration{}
	builtin := wsagent.BuiltinBackendRegistrations()
	claudeReg := builtin[wsagent.BackendClaude]
	claudeReg.Backend = claudeWork
	claudeReg.WorkerHTTPMCP = false
	claudeReg.ExecCutover = nil
	regs[wsagent.BackendClaude] = claudeReg

	codexReg := builtin[wsagent.BackendCodex]
	codexReg.Backend = codexWork
	codexReg.WorkerHTTPMCP = false
	codexReg.ExecCutover = nil
	regs[wsagent.BackendCodex] = codexReg

	piRPCReg := builtin[wsagent.BackendPiRPC]
	piRPCReg.Backend = piRPCWork
	piRPCReg.WorkerHTTPMCP = false
	piRPCReg.ExecCutover = nil
	regs[wsagent.BackendPiRPC] = piRPCReg

	claudePool := &dynamicRouterFakeBackend{}
	codexPool := &dynamicRouterFakeBackend{}
	piRPCPool := &dynamicRouterFakeBackend{}
	pool := wsagent.NewEphemeralPool(wsagent.EphemeralPoolOptions{
		Backends: map[string]wsagent.Backend{
			wsagent.BackendClaude: claudePool,
			wsagent.BackendCodex:  codexPool,
			wsagent.BackendPiRPC:  piRPCPool,
		},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	t.Cleanup(func() { _ = pool.Close() })

	s := NewServerWithOptions(ServerOptions{
		Root:          root,
		Version:       "test",
		Harness:       wsagent.BackendClaude,
		EphemeralPool: pool,
	})
	t.Cleanup(s.Close)

	key := mailboxLogin(t, s, 1, root)
	cfg := s.sessionConfigOptions(key)
	for size, model := range map[string]string{
		"small":  "claude-haiku-test",
		"medium": "claude-sonnet-test",
		"large":  "claude-opus-test",
		"xlarge": "claude-opus-xl-test",
	} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, size, "", model, wsagent.BackendClaude, "medium"); err != nil {
			t.Fatal(err)
		}
	}
	for size, model := range map[string]string{
		"small":  "codex-mini-test",
		"medium": "codex-med-test",
		"large":  "codex-large-test",
	} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, size, "", model, wsagent.BackendCodex, "low"); err != nil {
			t.Fatal(err)
		}
	}

	rec := wsagent.Record{
		ReplyID:   wsmailbox.ReplyID(key),
		WSKey:     key,
		Root:      root,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Backend:   wsagent.BackendClaude,
		Lead:      true,
	}
	if err := wsagent.WriteRecordForTest(dir, rec); err != nil {
		t.Fatal(err)
	}
	opts := wsagent.Options{
		Dir:               dir,
		ExplicitHome:      t.TempDir(),
		SlotAuthPreflight: func(string, string) error { return nil },
		Backends:          regs,
		Keys:              &routeKeys{},
		Config:            cfg,
		TierRoles:         PackagedTierRoles,
		WSMCP: func(root string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Command: "/bin/ws-mcp", Args: []string{"serve", "--stdio", "--root", root}}, nil
		},
	}
	for _, apply := range configure {
		apply(&opts)
	}
	runner := wsagent.NewRunner(opts)
	daemon := httptest.NewServer(runner.Handler())
	t.Cleanup(daemon.Close)
	runner.SetEndpoint(daemon.URL)
	runner.Start(nil)
	t.Cleanup(runner.Close)

	s.agents = runner
	s.agentBackendSource = runner
	s.recordReader = runner
	s.callerBinding = runner
	s.conversation = rec.ReplyID

	return &dynamicRouterSpawnFixture{
		server:     s,
		runner:     runner,
		pool:       pool,
		key:        key,
		root:       root,
		cfg:        cfg,
		claudeWork: claudeWork,
		codexWork:  codexWork,
		claudePool: claudePool,
		codexPool:  codexPool,
		piRPCPool:  piRPCPool,
	}
}

func TestDynamicTierRouterConfigRegistrationAndTune(t *testing.T) {
	f := agentLeadFixture(t, wsManifests(), newFakePiAgents())

	// Default: agent.tier_routing_dynamic is false, classifier is unset, and
	// the hidden dynamic keys plus the deprecated tiny/classifier keys are
	// omitted from config.list discovery. A visible sentinel proves the
	// listing rendered before the absence assertions.
	listOut := callToolWithKey(t, f.server, 2, f.key, "config.list", map[string]any{"format": "json"})
	if !strings.Contains(listOut, "workflow.lang") {
		t.Fatalf("config.list sentinel workflow.lang missing; listing did not render:\n%s", listOut)
	}
	if strings.Contains(listOut, wsconfig.ItemAgentTierRoutingDynamic) || strings.Contains(listOut, wsconfig.ItemAgentTierRoutingDynamicClassifier) || strings.Contains(listOut, wsconfig.ItemAgentTiny) {
		t.Fatalf("config.list exposed hidden/deprecated dynamic tier routing keys:\n%s", listOut)
	}
	res := f.server.sessionResolver(f.key, builtinConfigDefaults())
	if v, err := res.Get(f.key, wsconfig.ItemAgentTierRoutingDynamic); err != nil || v.Value != "false" {
		t.Fatalf("default %s = (%+v, %v), want false", wsconfig.ItemAgentTierRoutingDynamic, v, err)
	}

	// Tune dynamic toggle to true and classifier to codex.small.
	if out := callToolWithKey(t, f.server, 3, f.key, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTierRoutingDynamic, "value": "true",
	}); strings.Contains(out, "error") || !strings.Contains(out, "true") {
		t.Fatalf("tune dynamic on = %q", out)
	}
	if out := callToolWithKey(t, f.server, 4, f.key, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTierRoutingDynamicClassifier, "value": "codex.small",
	}); strings.Contains(out, "error") || !strings.Contains(out, "codex.small") {
		t.Fatalf("tune classifier = %q", out)
	}

	// Whitespace in classifier token is rejected.
	if out := callToolWithKey(t, f.server, 5, f.key, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTierRoutingDynamicClassifier, "value": "claude small",
	}); !strings.Contains(out, "whitespace") {
		t.Fatalf("expected whitespace rejection, got %q", out)
	}

	// The tuned classifier value stays directly readable but hidden from
	// config.list discovery (6187).
	if v, err := res.Get(f.key, wsconfig.ItemAgentTierRoutingDynamicClassifier); err != nil || v.Value != "codex.small" {
		t.Fatalf("legacy classifier direct read = (%+v, %v), want codex.small", v, err)
	}
	storedListOut := callToolWithKey(t, f.server, 7, f.key, "config.list", map[string]any{"format": "json"})
	if !strings.Contains(storedListOut, "workflow.lang") {
		t.Fatalf("config.list sentinel workflow.lang missing; listing did not render:\n%s", storedListOut)
	}
	if strings.Contains(storedListOut, wsconfig.ItemAgentTierRoutingDynamicClassifier) || strings.Contains(storedListOut, wsconfig.ItemAgentTiny) {
		t.Fatalf("config.list exposed stored deprecated classifier/tiny keys:\n%s", storedListOut)
	}

	// Reset restores defaults.
	if out := callToolWithKey(t, f.server, 6, f.key, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTierRoutingDynamic, "reset": true,
	}); strings.Contains(out, "error") {
		t.Fatalf("reset dynamic = %q", out)
	}
	if v, err := res.Get(f.key, wsconfig.ItemAgentTierRoutingDynamic); err != nil || v.Value != "false" {
		t.Fatalf("after reset %s = (%+v, %v), want false", wsconfig.ItemAgentTierRoutingDynamic, v, err)
	}
}

func routeBackendStarts(b *routeBackend) []wsagent.StartSpec {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]wsagent.StartSpec(nil), b.starts...)
}

func setGlobalConfigForTest(t *testing.T, s *Server, sessionKey, key, value string) {
	t.Helper()
	res := s.sessionResolver(sessionKey, builtinConfigDefaults())
	if err := res.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("set %s=%q: %v", key, value, err)
	}
}

func TestDynamicTierRouterDefaultOffIsNoOp(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	f.claudePool.replyFn = func(string) (string, error) {
		return `{"tier":"large"}`, nil
	}

	raw := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
		"prompt":    "inspect repo",
		"tier":      "medium",
		"authority": "read-only",
		"format":    "json",
	})
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
		t.Fatalf("agent.spawn default-off = %q (%v)", raw, err)
	}
	if f.claudePool.startCount() != 0 || f.codexPool.startCount() != 0 {
		t.Fatalf("default-off invoked ephemeral pool: claude=%d codex=%d", f.claudePool.startCount(), f.codexPool.startCount())
	}
	spec, _ := f.claudeWork.waitStart(t, 0)
	if spec.Model != "claude-sonnet-test" {
		t.Fatalf("spawned spec = %+v, want static medium model claude-sonnet-test", spec)
	}
}

func TestDynamicTierRouterSelectsAllowedTierAndUsesConfiguredClassifier(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	setRouting(t, f.server, `{"nodes":{"decision":{"*":"codex.small"}}}`)
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingGuidance, "Prefer large for architecture refactors.")
	f.codexPool.replyFn = func(string) (string, error) {
		return `{"tier":"large"}`, nil
	}

	raw := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
		"prompt":    "Design the cross-module state machine refactor.",
		"tier":      "medium",
		"label":     "Arch Refactor",
		"authority": "read-only",
		"format":    "json",
	})
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
		t.Fatalf("agent.spawn dynamic = %q (%v)", raw, err)
	}
	if f.codexPool.callCount() != 1 || f.claudePool.callCount() != 0 {
		t.Fatalf("classifier calls: codex=%d claude=%d, want 1, 0", f.codexPool.callCount(), f.claudePool.callCount())
	}
	if len(f.codexPool.specs) != 1 || !f.codexPool.specs[0].Ephemeral || f.codexPool.specs[0].Model != "codex-mini-test" {
		t.Fatalf("classifier StartSpec = %+v, want Ephemeral codex-mini-test", f.codexPool.specs)
	}
	logged := f.pool.CallLog().List("")
	if len(logged.Calls) != 1 {
		t.Fatalf("call log entries = %d, want 1", len(logged.Calls))
	}
	wantSession := wsmailbox.ReplyID(f.key)
	if c := logged.Calls[0]; c.Role != "tier-router" || c.Tier != "classifier" || c.Session != wantSession {
		t.Fatalf("classifier attribution = (role=%q tier=%q session=%q), want (tier-router, classifier, %q)", c.Role, c.Tier, c.Session, wantSession)
	}
	prompt := f.codexPool.lastPrompt()
	for _, want := range []string{
		"Requested tier/role: medium",
		"Label: Arch Refactor",
		"Prefer large for architecture refactors.",
		"- large",
		"Design the cross-module state machine refactor.",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("classifier prompt missing %q:\n%s", want, prompt)
		}
	}
	spec, _ := f.claudeWork.waitStart(t, 0)
	if spec.Model != "claude-opus-test" {
		t.Fatalf("spawned worker spec = %+v, want dynamically chosen large model claude-opus-test", spec)
	}
}

func TestDynamicTierRouterClassifierHonorsSpawnableAndCallerRefusal(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	// Configure the decision role to agy.small: agy is not registered/spawnable in this
	// runner (and refuses cross-harness callers), so the static resolver must
	// reject it and fall back cleanly to static tier resolution without invoking
	// the pool.
	setRouting(t, f.server, `{"nodes":{"decision":{"*":"agy.small"}}}`)

	raw := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
		"prompt":    "summarize diff",
		"tier":      "medium",
		"authority": "read-only",
		"format":    "json",
	})
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
		t.Fatalf("agent.spawn with unspawnable classifier = %q (%v)", raw, err)
	}
	if f.claudePool.startCount() != 0 || f.codexPool.startCount() != 0 {
		t.Fatalf("unspawnable classifier should not run pool: claude=%d codex=%d", f.claudePool.startCount(), f.codexPool.startCount())
	}
	spec, _ := f.claudeWork.waitStart(t, 0)
	if spec.Model != "claude-sonnet-test" {
		t.Fatalf("spawned spec = %+v, want static fallback medium model claude-sonnet-test", spec)
	}
}

func TestDynamicTierRouterRejectsRetiredDirectTierHarness(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	setRouting(t, f.server, `{"nodes":{"decision":{"*":"pi.small"}}}`)

	raw := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
		"prompt":    "inspect repo",
		"tier":      "medium",
		"authority": "read-only",
		"format":    "json",
	})
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
		t.Fatalf("agent.spawn with retired pi.small classifier = %q (%v)", raw, err)
	}
	if f.claudePool.startCount() != 0 || f.codexPool.startCount() != 0 {
		t.Fatalf("retired pi.small classifier should not invoke pool: claude=%d codex=%d", f.claudePool.startCount(), f.codexPool.startCount())
	}
	spec, _ := f.claudeWork.waitStart(t, 0)
	if spec.Model != "claude-sonnet-test" {
		t.Fatalf("spawned spec = %+v, want static fallback medium model claude-sonnet-test", spec)
	}
	if f.server.validateDynamicTierChoice("pi.small", wsagent.BackendClaude, f.cfg) {
		t.Fatal("validateDynamicTierChoice accepted retired direct tier token pi.small")
	}
}

func TestDirectPiAliasClassifierCanonicalResolutionAndNoncanonicalOutput(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	piModel := func(size string) string {
		if size == "small" {
			return "pi-rpc-mini-test"
		}
		return "pi-rpc-" + size + "-test"
	}
	for _, size := range wsconfig.TierSizes {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(f.cfg, size, "", piModel(size), wsagent.BackendPiRPC, "high"); err != nil {
			t.Fatal(err)
		}
	}
	// Every fresh selector write through config.tune canonicalizes before
	// storage. The deprecated classifier key is retained at the configuration
	// surface only; runtime selection goes through the decision role, authored
	// here with the canonical stored spelling. Small stays last so the
	// existing pool exercise below selects pi-rpc.small.
	for i := len(wsconfig.TierSizes) - 1; i >= 0; i-- {
		size := wsconfig.TierSizes[i]
		if out := callToolWithKey(t, f.server, 2, f.key, "config.tune", map[string]any{
			"key": wsconfig.ItemAgentTierRoutingDynamicClassifier, "value": "pi." + size,
		}); strings.Contains(out, "error") {
			t.Fatalf("tune classifier pi.%s = %q", size, out)
		}
		res := f.server.sessionResolver(f.key, builtinConfigDefaults())
		got, err := res.Get(f.key, wsconfig.ItemAgentTierRoutingDynamicClassifier)
		if err != nil || got.Value != "pi-rpc."+size {
			t.Fatalf("stored classifier = %+v, %v; want canonical pi-rpc.%s", got, err, size)
		}
		setRouting(t, f.server, `{"nodes":{"decision":{"*":"`+got.Value+`"}}}`)
		acquire, ok := f.server.resolveDynamicClassifier(wsagent.BackendClaude, f.cfg)
		if !ok || acquire.Harness != wsagent.BackendPiRPC || acquire.Model != piModel(size) || acquire.Effort != "high" {
			t.Fatalf("resolveDynamicClassifier pi.%s = %+v ok=%v, want %s/%s/high", size, acquire, ok, wsagent.BackendPiRPC, piModel(size))
		}
		if !f.server.validateDynamicTierChoice("pi-rpc."+size, wsagent.BackendClaude, f.cfg) {
			t.Fatalf("validateDynamicTierChoice rejected canonical pi-rpc.%s", size)
		}
		if f.server.validateDynamicTierChoice("pi."+size, wsagent.BackendClaude, f.cfg) {
			t.Fatalf("validateDynamicTierChoice accepted noncanonical classifier output pi.%s", size)
		}
	}
	res := f.server.sessionResolver(f.key, builtinConfigDefaults())
	if got, err := res.Get(f.key, wsconfig.ItemAgentTierRoutingDynamicClassifier); err != nil || got.Value != "pi-rpc.small" {
		t.Fatalf("stored classifier = %+v, %v; want canonical pi-rpc.small", got, err)
	}
	setRouting(t, f.server, `{"nodes":{"decision":{"*":"pi-rpc.small"}}}`)
	f.piRPCPool.replyFn = func(string) (string, error) { return `{"tier":"claude.small"}`, nil }
	raw := callToolWithKey(t, f.server, 3, f.key, "agent.spawn", map[string]any{
		"prompt": "classify canonical pi", "tier": "medium", "authority": "read-only", "format": "json",
	})
	var spawned wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &spawned); err != nil || spawned.Address == "" {
		t.Fatalf("agent.spawn with canonical pi-rpc classifier = %q (%v)", raw, err)
	}
	if f.piRPCPool.callCount() != 1 || f.piRPCPool.startCount() != 1 {
		t.Fatalf("pi-rpc pool calls=%d starts=%d, want 1/1", f.piRPCPool.callCount(), f.piRPCPool.startCount())
	}
	if spec := f.piRPCPool.specs[0]; !spec.Ephemeral || spec.Model != "pi-rpc-mini-test" {
		t.Fatalf("classifier StartSpec = %+v, want Ephemeral pi-rpc-mini-test", spec)
	}
	if f.claudePool.callCount() != 0 || f.codexPool.callCount() != 0 {
		t.Fatalf("unexpected classifier pool calls: claude=%d codex=%d", f.claudePool.callCount(), f.codexPool.callCount())
	}
	spec, _ := f.claudeWork.waitStart(t, 0)
	if spec.Model != "claude-haiku-test" {
		t.Fatalf("spawned spec = %+v, want classifier-selected small model", spec)
	}
	if !f.server.validateDynamicTierChoice("pi-rpc.small", wsagent.BackendClaude, f.cfg) {
		t.Fatal("validateDynamicTierChoice rejected canonical pi-rpc.small")
	}
	if f.server.validateDynamicTierChoice("pi.small", wsagent.BackendClaude, f.cfg) {
		t.Fatal("validateDynamicTierChoice accepted noncanonical classifier output pi.small")
	}

	// A classifier reply naming noncanonical pi.small is not accepted; static
	// medium resolution remains the authority.
	n := newDynamicRouterSpawnFixture(t)
	setGlobalConfigForTest(t, n.server, n.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	setRouting(t, n.server, `{"nodes":{"decision":{"*":"pi-rpc.small"}}}`)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(n.cfg, "small", "", "pi-rpc-mini-test", wsagent.BackendPiRPC, "high"); err != nil {
		t.Fatal(err)
	}
	n.piRPCPool.replyFn = func(string) (string, error) { return `{"tier":"pi.small"}`, nil }
	raw = callToolWithKey(t, n.server, 2, n.key, "agent.spawn", map[string]any{
		"prompt": "noncanonical classifier output", "tier": "medium", "authority": "read-only", "format": "json",
	})
	if err := json.Unmarshal([]byte(raw), &spawned); err != nil || spawned.Address == "" {
		t.Fatalf("agent.spawn with noncanonical classifier reply = %q (%v)", raw, err)
	}
	if n.piRPCPool.callCount() != 1 {
		t.Fatalf("canonical classifier selector was not invoked: calls=%d", n.piRPCPool.callCount())
	}
	spec, _ = n.claudeWork.waitStart(t, 0)
	if spec.Model != "claude-sonnet-test" {
		t.Fatalf("noncanonical classifier output spawned %+v, want static medium fallback", spec)
	}

	// Raw stored pi.small in the deprecated classifier key is never rewritten
	// on read and is not read at runtime; an explicit decision route authored
	// with the retired spelling is likewise refused, so pi-rpc is not
	// activated (the spawn keeps its static fallback and the stored legacy
	// value is unchanged at the configuration surface).
	g := newDynamicRouterSpawnFixture(t)
	setGlobalConfigForTest(t, g.server, g.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
	setGlobalConfigForTest(t, g.server, g.key, wsconfig.ItemAgentTierRoutingDynamicClassifier, "pi.small")
	setRouting(t, g.server, `{"nodes":{"decision":{"*":"pi.small"}}}`)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(g.cfg, "small", "", "pi-rpc-mini-test", wsagent.BackendPiRPC, "high"); err != nil {
		t.Fatal(err)
	}
	raw = callToolWithKey(t, g.server, 2, g.key, "agent.spawn", map[string]any{
		"prompt": "stored legacy selector", "tier": "medium", "authority": "read-only", "format": "json",
	})
	if err := json.Unmarshal([]byte(raw), &spawned); err != nil || spawned.Address == "" {
		t.Fatalf("agent.spawn with stored pi.small classifier = %q (%v)", raw, err)
	}
	if g.piRPCPool.startCount() != 0 {
		t.Fatalf("stored pi.small activated pi-rpc pool: %d starts", g.piRPCPool.startCount())
	}
	spec, _ = g.claudeWork.waitStart(t, 0)
	if spec.Model != "claude-sonnet-test" {
		t.Fatalf("stored selector spawned %+v, want static medium fallback", spec)
	}
	gres := g.server.sessionResolver(g.key, builtinConfigDefaults())
	if got, err := gres.Get(g.key, wsconfig.ItemAgentTierRoutingDynamicClassifier); err != nil || got.Value != "pi.small" {
		t.Fatalf("stored selector rewritten: %+v, %v", got, err)
	}
}

// TestDynamicTierRouterFallbackParityWithStaticResolution verifies measurable
// pass condition (c): forced timeout, classifier error, invalid JSON, and
// out-of-set tier replies each yield the exact same spawned backend, model, and
// effort as an unrouted static agent.spawn call.
func TestDynamicTierRouterFallbackParityWithStaticResolution(t *testing.T) {
	oldTimeout := dynamicTierRouterTimeout
	dynamicTierRouterTimeout = 80 * time.Millisecond
	t.Cleanup(func() { dynamicTierRouterTimeout = oldTimeout })

	spawnOnce := func(t *testing.T, dynamic bool, configure func(*dynamicRouterSpawnFixture)) (backend string, spec wsagent.StartSpec) {
		t.Helper()
		f := newDynamicRouterSpawnFixture(t)
		if dynamic {
			setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")
		}
		if configure != nil {
			configure(f)
		}
		raw := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", map[string]any{
			"prompt":    "check static fallback parity",
			"tier":      "medium",
			"authority": "read-only",
			"format":    "json",
		})
		var res wsagent.AgentSpawnResult
		if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
			t.Fatalf("agent.spawn = %q (%v)", raw, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			claudeStarts := routeBackendStarts(f.claudeWork)
			codexStarts := routeBackendStarts(f.codexWork)
			if len(claudeStarts) == 1 && len(codexStarts) == 0 {
				return wsagent.BackendClaude, claudeStarts[0]
			}
			if len(codexStarts) == 1 && len(claudeStarts) == 0 {
				return wsagent.BackendCodex, codexStarts[0]
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for spawned worker: claude=%d codex=%d", len(routeBackendStarts(f.claudeWork)), len(routeBackendStarts(f.codexWork)))
		return "", wsagent.StartSpec{}
	}

	wantBackend, wantSpec := spawnOnce(t, false, nil)

	cases := []struct {
		name string
		cfg  func(*dynamicRouterSpawnFixture)
	}{
		{
			name: "forced timeout",
			cfg: func(f *dynamicRouterSpawnFixture) {
				f.claudePool.delay = 400 * time.Millisecond
				f.claudePool.replyFn = func(string) (string, error) {
					return `{"tier":"large"}`, nil
				}
			},
		},
		{
			name: "classifier start error",
			cfg: func(f *dynamicRouterSpawnFixture) {
				f.claudePool.startErr = errors.New("classifier process boom")
			},
		},
		{
			name: "classifier turn error",
			cfg: func(f *dynamicRouterSpawnFixture) {
				f.claudePool.replyFn = func(string) (string, error) {
					return "", errors.New("classifier stream failure")
				}
			},
		},
		{
			name: "invalid JSON reply",
			cfg: func(f *dynamicRouterSpawnFixture) {
				f.claudePool.replyFn = func(string) (string, error) {
					return "Use large tier please", nil
				}
			},
		},
		{
			name: "out-of-set tier value",
			cfg: func(f *dynamicRouterSpawnFixture) {
				f.claudePool.replyFn = func(string) (string, error) {
					return `{"tier":"nonexistent.xlarge"}`, nil
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotBackend, gotSpec := spawnOnce(t, true, tc.cfg)
			if gotBackend != wantBackend || gotSpec.Model != wantSpec.Model || gotSpec.Effort != wantSpec.Effort {
				t.Fatalf("%s resolved to (%s, model=%q, effort=%q), want static parity (%s, model=%q, effort=%q)",
					tc.name, gotBackend, gotSpec.Model, gotSpec.Effort, wantBackend, wantSpec.Model, wantSpec.Effort)
			}
		})
	}
}

func TestDynamicTierRouterForwardingWorkerPath(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envConfigManifests, wsManifests())
	root := t.TempDir()
	initGit(t, root)

	var mu sync.Mutex
	var gotSpawnTier string
	var tiersCalled int
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/agent.tiers"):
			mu.Lock()
			tiersCalled++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(wsagent.AgentTiers{
				Harness: wsagent.BackendClaude,
				Native: []wsagent.AgentTierEntry{
					{Tier: "small", Model: "claude-haiku-test", Effort: "low"},
					{Tier: "medium", Model: "claude-sonnet-test", Effort: "medium"},
					{Tier: "large", Model: "claude-opus-test", Effort: "high"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/agent.spawn"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotSpawnTier, _ = body["tier"].(string)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(wsagent.AgentSpawnResult{Address: "id:sub1", Status: wsagent.AgentStarting})
		default:
			http.NotFound(w, r)
		}
	}))
	defer daemon.Close()

	claudePool := &dynamicRouterFakeBackend{
		replyFn: func(string) (string, error) {
			return `{"tier":"small"}`, nil
		},
	}
	pool := wsagent.NewEphemeralPool(wsagent.EphemeralPoolOptions{
		Backends:      map[string]wsagent.Backend{wsagent.BackendClaude: claudePool},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	s := NewServerWithOptions(ServerOptions{
		Root:          root,
		Version:       "test",
		Harness:       wsagent.BackendClaude,
		EphemeralPool: pool,
		Env: []string{
			"PATH=" + os.Getenv("PATH"),
			"SystemRoot=" + os.Getenv("SystemRoot"),
			wsagent.EnvPiToken + "=tok-worker",
			wsagent.EnvPiEndpoint + "=" + daemon.URL,
		},
	})
	defer s.Close()

	key, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	cfg := s.sessionConfigOptions(key)
	for size, model := range map[string]string{
		"small":  "claude-haiku-test",
		"medium": "claude-sonnet-test",
		"large":  "claude-opus-test",
	} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, size, "", model, wsagent.BackendClaude, "low"); err != nil {
			t.Fatal(err)
		}
	}
	setGlobalConfigForTest(t, s, key, wsconfig.ItemAgentTierRoutingDynamic, "true")

	raw := callToolWithKey(t, s, 2, key, "agent.spawn", map[string]any{
		"prompt":    "tiny grep lookup",
		"tier":      "large",
		"authority": "read-only",
		"format":    "json",
	})
	if !strings.Contains(raw, `"id:sub1"`) {
		t.Fatalf("forwarded agent.spawn = %q", raw)
	}
	mu.Lock()
	defer mu.Unlock()
	if tiersCalled != 1 || gotSpawnTier != "small" {
		t.Fatalf("forwarded tiersCalled=%d gotSpawnTier=%q, want 1 and small (pool calls=%d)", tiersCalled, gotSpawnTier, claudePool.callCount())
	}
	if fmt.Sprint(claudePool.callCount()) != "1" {
		t.Fatalf("pool calls = %d, want 1", claudePool.callCount())
	}
}

func TestDynamicTierCandidatesAdmitPinnedBundle(t *testing.T) {
	t.Parallel()

	tiers := wsagent.AgentTiers{Routing: &wsagent.AgentRouting{Bundles: []wsagent.AgentRouteEntry{
		{Tier: "budget:small", Model: "fast", Effort: "low"},
		{Tier: "budget:large", Error: "unavailable"},
	}}}
	got := allowedDynamicTierCandidates(tiers)
	if len(got) != 1 || got[0].Tier != "budget:small" || got[0].Label != "fast effort=low" {
		t.Fatalf("dynamic candidates = %+v", got)
	}
}
