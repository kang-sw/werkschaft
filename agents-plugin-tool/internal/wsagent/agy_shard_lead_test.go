package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/acpshard"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAgyShardLeadDefaultAndFrameTraceBypassViaRunner(t *testing.T) {
	t.Parallel()

	t.Run("runner_default_disabled_uses_1to1", func(t *testing.T) {
		h, _, shardHost, _ := newAgyShardHarness(t, false, nil)
		lead := h.lead(BackendAgy, LeadOptions{})
		h.send(lead.ID, "hello default lead")
		holder := h.holder(lead.ID)
		if strings.HasPrefix(holder, "gs-") || len(shardHost.launches()) != 0 {
			t.Fatalf("default lead launched shard %q (launches=%d)", holder, len(shardHost.launches()))
		}
		sp := shardHost.spawned(holder)
		if !slices.Contains(sp.Argv, "--process-per-session") || sp.Cwd != h.root {
			t.Fatalf("default 1:1 lead SpawnSpec mismatch: argv=%v cwd=%q root=%q", sp.Argv, sp.Cwd, h.root)
		}
	})

	t.Run("runner_frame_trace_config_bypasses", func(t *testing.T) {
		h, _, shardHost, _ := newAgyShardHarness(t, true, nil)
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemAgyHTTP2FrameTrace, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		lead := h.lead(BackendAgy, LeadOptions{})
		h.send(lead.ID, "hello traced lead")
		holder := h.holder(lead.ID)
		if strings.HasPrefix(holder, "gs-") || len(shardHost.launches()) != 0 {
			t.Fatalf("frame-traced lead used shard %q (launches=%d)", holder, len(shardHost.launches()))
		}
		sp := shardHost.spawned(holder)
		if !slices.Contains(sp.Argv, "--process-per-session") || sp.Cwd != h.root {
			t.Fatalf("frame-traced 1:1 lead SpawnSpec mismatch: argv=%v cwd=%q root=%q", sp.Argv, sp.Cwd, h.root)
		}
		if !strings.Contains(sp.Env["GODEBUG"], "http2debug=2") {
			t.Fatalf("frame-traced lead missing http2debug=2 in GODEBUG: %v", sp.Env)
		}
	})

	t.Run("direct_standard_lead_env_eligible", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			leadEnv map[string]string
		}{
			{name: "nil_env", leadEnv: nil},
			{
				name: "standard_hosted_session_env",
				leadEnv: map[string]string{
					EnvHostedSession:    "1",
					EnvHostedSessionKey: "lead-std-key",
					EnvHostedSessionRow: "/tmp/lead-std-row.json",
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				backend, shardHost, table, _ := newDirectAgyShardFixture(t)
				workDir := wstestutil.CanonicalTempDir(t)
				spec := directAgyStartSpec(t, shardHost, table, workDir, true)
				spec.Holder.session.Kind = holderKindLead
				spec.Lead = &LeadSpec{Env: tc.leadEnv}

				proc, err := backend.Start(context.Background(), spec)
				if err != nil {
					t.Fatalf("AgyBackend.Start: %v", err)
				}
				t.Cleanup(func() { _ = proc.Close() })

				if got := len(shardHost.launches()); got != 1 {
					t.Fatalf("LaunchShard count = %d, want 1", got)
				}
				holderID, _, held := proc.(holderProcess).HolderInfo()
				if !held || !strings.HasPrefix(holderID, "gs-") {
					t.Fatalf("holderID = %q (held=%v), want gs- shard holder", holderID, held)
				}
				sp := shardHost.spawned(holderID)
				if slices.Contains(sp.Argv, "--process-per-session") || sp.Cwd != agyShardNeutralDir() {
					t.Fatalf("sharded lead SpawnSpec mismatch: argv=%v cwd=%q neutral=%q", sp.Argv, sp.Cwd, agyShardNeutralDir())
				}
				for k := range sp.Env {
					if agyIsScrubbedShardEnvKey(k) {
						t.Fatalf("scrubbed key %q leaked into sharded SpawnSpec.Env", k)
					}
				}
			})
		}
	})
}

func TestAgyShardLeadTwoHostedLeadsShareShardIndependentBearerCwdAndScrubbedEnv(t *testing.T) {
	t.Parallel()

	regDir := wstestutil.CanonicalTempDir(t)
	slotADir := filepath.Join(regDir, "slot-a")
	writeTestAgyAuth(t, slotADir, "ya29.slot-a")
	reg := wscred.NewAccountSlotRegistry(filepath.Join(regDir, wscred.AccountSlotsFileName))
	wstestutil.CloseBeforeTempDir(t, func() error { reg.Close(); return nil })
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: BackendAgy, Label: "Slot A", ConfigDir: slotADir, Managed: true}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetActive(BackendAgy, "slot-a"); err != nil {
		t.Fatal(err)
	}

	sharedHome := wstestutil.CanonicalTempDir(t)
	daemonNum := 0
	h, acp, shardHost, _ := newAgyShardHarness(t, true, func(opts *Options) {
		opts.AccountSlots = reg
		opts.environ = func() []string {
			daemonNum++
			return []string{
				"PATH=/usr/bin",
				"HOME=" + sharedHome,
				"PWD=/tmp/daemon-pwd",
				"SHARED_BASE=ok-shared",
				fmt.Sprintf("WS_HOSTED_SESSION=daemon-%d", daemonNum),
				fmt.Sprintf("WS_HOSTED_SESSION_KEY=daemon-key-%d", daemonNum),
				fmt.Sprintf("WS_HOSTED_SESSION_ROW=/tmp/daemon-row-%d.json", daemonNum),
				"ws_hosted_session_extra=daemon-lower",
				"CLAUDECODE=1",
				"CODEX_CI=1",
			}
		}
	})

	root1 := wstestutil.CanonicalTempDir(t)
	root2 := wstestutil.CanonicalTempDir(t)
	lead1, err := h.runner.CreateLead(BackendAgy, root1, LeadOptions{})
	if err != nil {
		t.Fatalf("CreateLead #1: %v", err)
	}
	lead2, err := h.runner.CreateLead(BackendAgy, root2, LeadOptions{})
	if err != nil {
		t.Fatalf("CreateLead #2: %v", err)
	}

	h.send(lead1.ID, "prompt for lead 1")
	h.send(lead2.ID, "prompt for lead 2")
	holder1 := h.holder(lead1.ID)
	holder2 := h.holder(lead2.ID)
	if !strings.HasPrefix(holder1, "gs-") || !strings.HasPrefix(holder2, "gs-") || holder1 == holder2 {
		t.Fatalf("expected distinct gs- shard holders, got %q and %q", holder1, holder2)
	}

	launches := shardHost.launches()
	if len(launches) != 2 {
		t.Fatalf("LaunchShard count = %d, want 2", len(launches))
	}
	if shardHost.opCount("launch ") != 0 {
		t.Fatalf("unexpected 1:1 LaunchWith ops: %v", shardHost.opList())
	}
	if launches[0].key != launches[1].key {
		t.Fatalf("two hosted leads on same slot got distinct ShardKeys: %+v vs %+v", launches[0].key, launches[1].key)
	}
	if launches[0].key.Harness != BackendAgy || launches[0].key.Slot != "slot-a" {
		t.Fatalf("unexpected ShardKey: %+v", launches[0].key)
	}

	rec1, rec2 := h.record(lead1.ID), h.record(lead2.ID)
	if rec1.HostPID == 0 || rec1.HostPID != rec2.HostPID {
		t.Fatalf("two hosted leads did not share HostPID: rec1=%d rec2=%d", rec1.HostPID, rec2.HostPID)
	}
	if rec1.MCPToken == "" || rec2.MCPToken == "" || rec1.MCPToken == rec2.MCPToken {
		t.Fatalf("expected distinct non-empty MCPTokens, got %q and %q", rec1.MCPToken, rec2.MCPToken)
	}
	if rec1.WSKey == "" || rec2.WSKey == "" || rec1.WSKey == rec2.WSKey {
		t.Fatalf("expected distinct non-empty WSKeys, got %q and %q", rec1.WSKey, rec2.WSKey)
	}

	hello1, _, ok1 := h.runner.ResolveMCPToken(rec1.MCPToken)
	hello2, _, ok2 := h.runner.ResolveMCPToken(rec2.MCPToken)
	if !ok1 || !ok2 {
		t.Fatalf("ResolveMCPToken ok=(%v,%v), want (true,true)", ok1, ok2)
	}
	if hello1.Conversation != lead1.ID || hello1.Env[EnvHostedSessionKey] != rec1.WSKey || hello1.Env["WS_MCP_PROJECT_ROOT"] != root1 {
		t.Fatalf("lead1 ProxyHello mismatch: %+v (want id=%q key=%q root=%q)", hello1, lead1.ID, rec1.WSKey, root1)
	}
	if hello2.Conversation != lead2.ID || hello2.Env[EnvHostedSessionKey] != rec2.WSKey || hello2.Env["WS_MCP_PROJECT_ROOT"] != root2 {
		t.Fatalf("lead2 ProxyHello mismatch: %+v (want id=%q key=%q root=%q)", hello2, lead2.ID, rec2.WSKey, root2)
	}

	sp := shardHost.spawned(holder1)
	if slices.Contains(sp.Argv, "--process-per-session") {
		t.Fatalf("sharded lead LaunchShard kept --process-per-session: %v", sp.Argv)
	}
	if !slices.Contains(sp.Argv, "--gemini-dir") || !slices.Contains(sp.Argv, wscred.AgyGeminiDir(slotADir)) {
		t.Fatalf("sharded lead missing slot --gemini-dir %q: %v", wscred.AgyGeminiDir(slotADir), sp.Argv)
	}
	if sp.Cwd != agyShardNeutralDir() || sp.Cwd == root1 || sp.Cwd == root2 {
		t.Fatalf("sharded SpawnSpec.Cwd = %q, want neutral dir %q (not %q or %q)", sp.Cwd, agyShardNeutralDir(), root1, root2)
	}
	if sp.Env["SHARED_BASE"] != "ok-shared" || sp.Env[agyFileTokenStorageEnv] != "1" {
		t.Fatalf("sharded SpawnSpec.Env missing shared/slot keys: %v", sp.Env)
	}
	for k := range sp.Env {
		if agyIsScrubbedShardEnvKey(k) || strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "CODEX_") {
			t.Fatalf("forbidden env %q leaked into shared shard SpawnSpec.Env", k)
		}
	}

	parseSessionNew := func(t *testing.T, holder string) (cwd, mcpName, bearer string) {
		t.Helper()
		inputs := shardHost.acpInputs(holder, "session/new")
		if len(inputs) != 1 {
			t.Fatalf("holder %s session/new count = %d, want 1", holder, len(inputs))
		}
		var p struct {
			Cwd        string `json:"cwd"`
			MCPServers []struct {
				Name    string `json:"name"`
				Headers []struct {
					Name  string `json:"name"`
					Value string `json:"value"`
				} `json:"headers"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(inputs[0], &p); err != nil {
			t.Fatalf("decode session/new params: %v", err)
		}
		if len(p.MCPServers) != 1 || len(p.MCPServers[0].Headers) != 1 {
			t.Fatalf("holder %s unexpected mcpServers: %s", holder, string(inputs[0]))
		}
		return p.Cwd, p.MCPServers[0].Name, p.MCPServers[0].Headers[0].Value
	}

	cwd1, mcp1, bearer1 := parseSessionNew(t, holder1)
	cwd2, mcp2, bearer2 := parseSessionNew(t, holder2)
	if cwd1 != root1 || mcp1 != ReservedMCPServer || bearer1 != "Bearer "+rec1.MCPToken {
		t.Fatalf("holder1 session/new = (cwd=%q name=%q bearer=%q), want (%q %q %q)", cwd1, mcp1, bearer1, root1, ReservedMCPServer, "Bearer "+rec1.MCPToken)
	}
	if cwd2 != root2 || mcp2 != ReservedMCPServer || bearer2 != "Bearer "+rec2.MCPToken {
		t.Fatalf("holder2 session/new = (cwd=%q name=%q bearer=%q), want (%q %q %q)", cwd2, mcp2, bearer2, root2, ReservedMCPServer, "Bearer "+rec2.MCPToken)
	}
	if captures := acp.sessionCaptures(); len(captures) != 2 {
		t.Fatalf("ACP sessionCaptures len = %d, want 2: %+v", len(captures), captures)
	}

	// Complete both concurrent turns independently on the shared shard.
	p1ID := agyPromptIDs(h, holder1)[0]
	p2ID := agyPromptIDs(h, holder2)[0]
	shardHost.out(holder1,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"lead1 done"}}}}`,
		jsonLine(map[string]any{"jsonrpc": "2.0", "id": p1ID, "result": map[string]any{"stopReason": "end_turn"}}),
	)
	shardHost.out(holder2,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"lead2 done"}}}}`,
		jsonLine(map[string]any{"jsonrpc": "2.0", "id": p2ID, "result": map[string]any{"stopReason": "end_turn"}}),
	)
	h.idle(lead1.ID)
	h.idle(lead2.ID)
}

func TestAgyShardLeadStallLogDisabledNormalTimeoutRetained(t *testing.T) {
	t.Parallel()

	clock := &stallClock{now: time.Now().Truncate(time.Second)}
	timers := &stallTimers{clock: clock}
	timeoutSec := 45
	retries := 1
	logDir := wstestutil.CanonicalTempDir(t)

	h, _, shardHost, _ := newAgyShardHarness(t, true, func(opts *Options) {
		opts.Now = clock.Now
		opts.Timer = timers.start
		opts.AgyModelWaitBackoff = func(int) time.Duration { return 0 }
		opts.AgyModelWaitTimeoutSeconds = &timeoutSec
		opts.AgyModelWaitRetries = &retries
		opts.AgyLogDir = logDir
	})
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyStallLogCheck, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}

	lead := h.lead(BackendAgy, LeadOptions{})
	h.send(lead.ID, "hello sharded lead stall check")
	holder := h.holder(lead.ID)
	if !strings.HasPrefix(holder, "gs-") {
		t.Fatalf("expected gs- shard holder for lead, got %q", holder)
	}
	wstestutil.Wait(t, "sharded lead prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, holder))
		return n == 1, fmt.Sprintf("prompts=%d", n)
	})

	c := h.runner.conv(lead.ID)
	var (
		boundary       time.Time
		isShard        bool
		silenceEnabled bool
		headerless     bool
		agyLogTried    bool
		modelWaitArmed bool
		fallbackArmed  bool
	)
	if !c.do(func() {
		boundary = c.modelWaitBoundary
		isShard = c.isShardHolder()
		silenceEnabled = c.silenceTimerEnabled()
		headerless = c.headerlessStall()
		agyLogTried = c.agyLog != nil && c.agyLog.tried
		modelWaitArmed = c.modelWaitC != nil
		fallbackArmed = c.modelWaitFallbackC != nil
	}) {
		t.Fatal("sharded lead loop ended before stall inspection")
	}
	if !isShard || silenceEnabled || headerless || agyLogTried || modelWaitArmed || !fallbackArmed {
		t.Fatalf("unexpected sharded lead stall state: isShard=%v silenceEnabled=%v headerless=%v agyLogTried=%v modelWaitArmed=%v fallbackArmed=%v",
			isShard, silenceEnabled, headerless, agyLogTried, modelWaitArmed, fallbackArmed)
	}

	// Write a headerless worker log at the prompt boundary and re-verify headerlessStall() ignores it.
	lines := []string{
		agyGlogStart(boundary.Add(-time.Minute), 1),
		agyGlogHeader(boundary.Add(-50*time.Second), 5),
		agyGlogRequest(boundary, 2, "session/prompt"),
		agyGlogUserMessage(boundary, 2, "agy-s1"),
		agyGlogMonitor(boundary.Add(time.Second), 7),
		agyGlogHeader(boundary.Add(time.Second), 7),
	}
	if err := os.WriteFile(filepath.Join(logDir, "acp-worker-20261214_120000-1.log"), []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	if !c.do(func() {
		headerless = c.headerlessStall()
		agyLogTried = c.agyLog != nil && c.agyLog.tried
	}) {
		t.Fatal("sharded lead loop ended before post-log stall inspection")
	}
	if headerless || agyLogTried {
		t.Fatalf("sharded lead inspected stall log: headerless=%v agyLogTried=%v", headerless, agyLogTried)
	}

	// Advancing past the 45s short cutoff window creates no short timer and sends no cancel.
	clock.advance(2 * time.Minute)
	timers.mu.Lock()
	for _, d := range timers.durs {
		if d == 45*time.Second {
			timers.mu.Unlock()
			t.Fatal("45s short stall timer was started on sharded lead")
		}
	}
	timers.mu.Unlock()
	if cancels := len(shardHost.acpInputs(holder, "session/cancel")); cancels != 0 {
		t.Fatalf("unexpected session/cancel before 11m fallback: %d", cancels)
	}

	// Normal 11m modelWaitFallbackC triggers interrupt -> continue -> second interrupt -> exhausted failure.
	clock.advance(modelNativeIdleRetryFallback)
	timers.fireTaken(t, 0)
	wstestutil.Wait(t, "fallback interrupt #1 session/cancel", func() (bool, string) {
		n := len(shardHost.acpInputs(holder, "session/cancel"))
		return n == 1, fmt.Sprintf("cancels=%d", n)
	})
	ids := agyPromptIDs(h, holder)
	shardHost.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"`+ids[len(ids)-1]+`"}`)
	wstestutil.Wait(t, "fallback automatic continue prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, holder))
		return n == 2, fmt.Sprintf("prompts=%d", n)
	})

	clock.advance(modelNativeIdleRetryFallback)
	var fallbackIdx int
	timers.mu.Lock()
	for i, d := range timers.durs {
		if d == modelNativeIdleRetryFallback {
			fallbackIdx = i
		}
	}
	timers.mu.Unlock()
	timers.fireTaken(t, fallbackIdx)
	wstestutil.Wait(t, "fallback interrupt #2 session/cancel", func() (bool, string) {
		n := len(shardHost.acpInputs(holder, "session/cancel"))
		return n == 2, fmt.Sprintf("cancels=%d", n)
	})
	ids = agyPromptIDs(h, holder)
	shardHost.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"`+ids[len(ids)-1]+`"}`)

	h.idle(lead.ID)
	if rec := h.record(lead.ID); rec.TurnOpen {
		t.Fatalf("expected settled lead TurnOpen=false after fallback exhaustion, got %+v", rec)
	}
	if st := h.state(lead.ID); !strings.Contains(st.Error, "660s after 1 automatic continue attempts") {
		t.Fatalf("unexpected lead state error after fallback exhaustion: %+v", st)
	}
}

func TestAgyShardLeadAuthRefreshAcrossSlotsAndLoginQueueRestartIfDue(t *testing.T) {
	t.Parallel()

	regDir := wstestutil.CanonicalTempDir(t)
	slotADir := filepath.Join(regDir, "slot-a")
	slotBDir := filepath.Join(regDir, "slot-b")
	writeTestAgyAuth(t, slotADir, "ya29.slot-a")
	writeTestAgyAuth(t, slotBDir, "ya29.slot-b")
	reg := wscred.NewAccountSlotRegistry(filepath.Join(regDir, wscred.AccountSlotsFileName))
	wstestutil.CloseBeforeTempDir(t, func() error { reg.Close(); return nil })
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: BackendAgy, Label: "Slot A", ConfigDir: slotADir, Managed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "Slot B", ConfigDir: slotBDir, Managed: true}); err != nil {
		t.Fatal(err)
	}

	h, _, shardHost, _ := newAgyShardHarness(t, true, func(opts *Options) {
		opts.AccountSlots = reg
	})

	completeLatestPrompt := func(id, holder string, wantPrompts int) {
		t.Helper()
		wstestutil.Wait(t, fmt.Sprintf("prompt #%d on %s", wantPrompts, holder), func() (bool, string) {
			n := len(agyPromptIDs(h, holder))
			return n == wantPrompts, fmt.Sprintf("prompts=%d", n)
		})
		ids := agyPromptIDs(h, holder)
		shardHost.out(holder, jsonLine(map[string]any{"jsonrpc": "2.0", "id": ids[len(ids)-1], "result": map[string]any{"stopReason": "end_turn"}}))
		h.idle(id)
	}

	// Start leadA on slot-a and leadB on slot-b and settle warm turns.
	leadA := h.lead(BackendAgy, LeadOptions{AccountSlotID: "slot-a"})
	h.send(leadA.ID, "warm leadA")
	holderA0 := h.holder(leadA.ID)
	completeLatestPrompt(leadA.ID, holderA0, 1)

	leadB := h.lead(BackendAgy, LeadOptions{AccountSlotID: "slot-b"})
	h.send(leadB.ID, "warm leadB")
	holderB0 := h.holder(leadB.ID)
	completeLatestPrompt(leadB.ID, holderB0, 1)

	if !strings.HasPrefix(holderA0, "gs-") || !strings.HasPrefix(holderB0, "gs-") {
		t.Fatalf("expected gs- shard holders, got A=%q B=%q", holderA0, holderB0)
	}
	recA0, recB0 := h.record(leadA.ID), h.record(leadB.ID)
	if recA0.HostPID == 0 || recB0.HostPID == 0 || recA0.HostPID == recB0.HostPID {
		t.Fatalf("distinct slots must have distinct HostPIDs: A=%d B=%d", recA0.HostPID, recB0.HostPID)
	}

	// 1. AccountSignedIn on slot-a + authRefreshNow moves leadA to a fresh host while leaving leadB untouched.
	h.runner.AccountSignedIn(BackendAgy, "slot-a")
	if !h.state(leadA.ID).CredentialStale || h.state(leadB.ID).CredentialStale {
		t.Fatalf("unexpected staleness: A=%v B=%v", h.state(leadA.ID).CredentialStale, h.state(leadB.ID).CredentialStale)
	}
	stA, err := h.runner.AuthRefresh(leadA.ID, authRefreshNow, 0)
	if err != nil {
		t.Fatalf("AuthRefresh(now): %v", err)
	}
	if !stA.Process || stA.CredentialStale || stA.AuthRefreshQueued {
		t.Fatalf("after now refresh: %+v", stA)
	}
	holderA1 := h.record(leadA.ID).HolderID
	recA1 := h.record(leadA.ID)
	keyA1, ok := shardHost.shardKeyFor(holderA1)
	if !ok || holderA1 == holderA0 || !strings.HasPrefix(holderA1, "gs-") || keyA1.CredGen != 1 || recA1.HostPID == recA0.HostPID {
		t.Fatalf("now refresh did not move leadA to fresh gen-1 shard: holder=%q key=%+v rec=%+v", holderA1, keyA1, recA1)
	}
	if recB := h.record(leadB.ID); recB.HolderID != holderB0 || recB.HostPID != recB0.HostPID {
		t.Fatalf("slot-a refresh disturbed slot-b leadB: got %+v, want holder=%q pid=%d", recB, holderB0, recB0.HostPID)
	}

	// A new lead on slot-a shares leadA's fresh gen-1 host.
	leadA2 := h.lead(BackendAgy, LeadOptions{AccountSlotID: "slot-a"})
	h.send(leadA2.ID, "join fresh slot-a host")
	holderA2Buddy := h.holder(leadA2.ID)
	if !strings.HasPrefix(holderA2Buddy, "gs-") || h.record(leadA2.ID).HostPID != recA1.HostPID {
		t.Fatalf("new leadA2 did not share refreshed HostPID %d: holder=%q pid=%d", recA1.HostPID, holderA2Buddy, h.record(leadA2.ID).HostPID)
	}
	completeLatestPrompt(leadA2.ID, holderA2Buddy, 1)

	// 2. While a turn runs on leadA, now returns conversation_busy and interrupt restarts immediately onto a fresh host.
	h.send(leadA.ID, "turn before interrupt")
	wstestutil.Wait(t, "leadA turn prompt before interrupt", func() (bool, string) {
		n := len(agyPromptIDs(h, holderA1))
		return n == 1, fmt.Sprintf("prompts=%d", n)
	})
	h.runner.AccountSignedIn(BackendAgy, "slot-a")
	if _, err := h.runner.AuthRefresh(leadA.ID, authRefreshNow, 0); !isConflict(err) || !strings.Contains(err.Error(), "conversation_busy") {
		t.Fatalf("AuthRefresh(now) during turn = %v, want conversation_busy conflict", err)
	}
	stA, err = h.runner.AuthRefresh(leadA.ID, authRefreshInterrupt, 0)
	if err != nil {
		t.Fatalf("AuthRefresh(interrupt): %v", err)
	}
	holderA2 := h.record(leadA.ID).HolderID
	recA2 := h.record(leadA.ID)
	keyA2, _ := shardHost.shardKeyFor(holderA2)
	if !stA.Process || stA.CredentialStale || stA.AuthRefreshQueued || holderA2 == holderA1 || recA2.HostPID == recA1.HostPID || keyA2.CredGen != 2 {
		t.Fatalf("interrupt refresh mismatch: st=%+v holder=%q key=%+v pid=%d (prev=%d)", stA, holderA2, keyA2, recA2.HostPID, recA1.HostPID)
	}

	// 3. queue + cancel during a turn drops the pending refresh without restarting at turn end;
	//    re-queueing during the next turn triggers restartIfDue on idle onto a fresh host.
	h.send(leadA.ID, "turn for cancel")
	wstestutil.Wait(t, "leadA cancel-turn prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, holderA2))
		return n == 1, fmt.Sprintf("prompts=%d", n)
	})
	h.runner.AccountSignedIn(BackendAgy, "slot-a")
	if st, err := h.runner.AuthRefresh(leadA.ID, authRefreshQueue, 0); err != nil || !st.AuthRefreshQueued || !st.CredentialStale {
		t.Fatalf("AuthRefresh(queue) = %+v, %v", st, err)
	}
	if st, err := h.runner.AuthRefresh(leadA.ID, authRefreshCancel, 0); err != nil || st.AuthRefreshQueued || !st.CredentialStale {
		t.Fatalf("AuthRefresh(cancel) = %+v, %v", st, err)
	}
	completeLatestPrompt(leadA.ID, holderA2, 1)
	if rec := h.record(leadA.ID); rec.HolderID != holderA2 || rec.HostPID != recA2.HostPID || !h.state(leadA.ID).CredentialStale {
		t.Fatalf("cancelled queue restarted leadA: rec=%+v st=%+v", rec, h.state(leadA.ID))
	}

	h.send(leadA.ID, "turn for queued restart")
	wstestutil.Wait(t, "leadA queued-turn prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, holderA2))
		return n == 2, fmt.Sprintf("prompts=%d", n)
	})
	if st, err := h.runner.AuthRefresh(leadA.ID, authRefreshQueue, 0); err != nil || !st.AuthRefreshQueued || !st.CredentialStale {
		t.Fatalf("AuthRefresh(queue #2) = %+v, %v", st, err)
	}
	idsA2 := agyPromptIDs(h, holderA2)
	shardHost.out(holderA2, jsonLine(map[string]any{"jsonrpc": "2.0", "id": idsA2[len(idsA2)-1], "result": map[string]any{"stopReason": "end_turn"}}))
	wstestutil.Wait(t, "queued leadA restarted on idle via restartIfDue", func() (bool, string) {
		rec := h.record(leadA.ID)
		st := h.state(leadA.ID)
		return rec.HolderID != "" && rec.HolderID != holderA2 && rec.HostPID != 0 && rec.HostPID != recA2.HostPID &&
			st.Process && !st.AuthRefreshQueued && !st.CredentialStale, fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	holderA3 := h.record(leadA.ID).HolderID
	recA3 := h.record(leadA.ID)
	keyA3, _ := shardHost.shardKeyFor(holderA3)
	if keyA3.CredGen != 3 || !strings.HasPrefix(holderA3, "gs-") {
		t.Fatalf("queued restart on slot-a landed on unexpected shard: holder=%q key=%+v", holderA3, keyA3)
	}
	if recB := h.record(leadB.ID); recB.HolderID != holderB0 || recB.HostPID != recB0.HostPID {
		t.Fatalf("slot-a queue/cancel/restart disturbed slot-b leadB: got %+v", recB)
	}

	// 4. Queued login failure WITHOUT AccountSignedIn on slot-b goes through restartIfDue on idle,
	//    drains slot-b at credGen=0, and moves leadB onto a fresh shard host while leaving slot-a untouched.
	h.send(leadB.ID, "turn hitting login failure")
	wstestutil.Wait(t, "leadB login-failure turn prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, holderB0))
		return n == 2, fmt.Sprintf("prompts=%d", n)
	})
	cB := h.runner.conv(leadB.ID)
	if !cB.do(func() {
		cB.handle(Event{Alert: &wslive.Notice{Kind: wslive.NoticeLogin, Text: "login required"}})
	}) {
		t.Fatal("leadB loop ended before NoticeLogin injection")
	}

	stB, err := h.runner.AuthRefresh(leadB.ID, authRefreshQueue, 0)
	if err != nil {
		t.Fatalf("AuthRefresh(queue) on login failure: %v", err)
	}
	if !stB.AuthRefreshQueued || stB.CredentialStale || stB.Failure == nil || stB.Failure.Kind != wslive.NoticeLogin {
		t.Fatalf("unexpected state after queueing login-failure refresh: %+v", stB)
	}
	if recB := h.record(leadB.ID); recB.HolderID != holderB0 || recB.HostPID != recB0.HostPID {
		t.Fatalf("queued login-failure refresh restarted before turn end: %+v", recB)
	}

	idsB0 := agyPromptIDs(h, holderB0)
	shardHost.out(holderB0, jsonLine(map[string]any{"jsonrpc": "2.0", "id": idsB0[len(idsB0)-1], "result": map[string]any{"stopReason": "end_turn"}}))
	wstestutil.Wait(t, "queued login-failure leadB restarted via restartIfDue onto fresh host", func() (bool, string) {
		rec := h.record(leadB.ID)
		st := h.state(leadB.ID)
		return rec.HolderID != "" && rec.HolderID != holderB0 && rec.HostPID != 0 && rec.HostPID != recB0.HostPID &&
			st.Process && !st.AuthRefreshQueued && !st.CredentialStale && st.Failure == nil, fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})

	holderB1 := h.record(leadB.ID).HolderID
	keyB1, ok := shardHost.shardKeyFor(holderB1)
	if !ok || !strings.HasPrefix(holderB1, "gs-") || keyB1.Slot != "slot-b" || keyB1.CredGen != 0 {
		t.Fatalf("restarted leadB shard mismatch: holder=%q key=%+v", holderB1, keyB1)
	}
	drains := shardHost.drainCalls()
	if !slices.Contains(drains, shardDrainCall{harness: BackendAgy, slot: "slot-b", credGen: 0}) {
		t.Fatalf("expected gen-0 DrainShards for slot-b on login-failure restartIfDue, got %+v", drains)
	}
	if recA := h.record(leadA.ID); recA.HolderID != holderA3 || recA.HostPID != recA3.HostPID {
		t.Fatalf("slot-b login-failure refresh disturbed slot-a leadA: got %+v", recA)
	}

	// Settled leadB runs subsequent turns on its fresh shard host without extra restarts.
	h.send(leadB.ID, "post-refresh leadB turn")
	completeLatestPrompt(leadB.ID, holderB1, 1)
	if h.record(leadB.ID).HolderID != holderB1 {
		t.Fatalf("post-refresh turn unexpectedly restarted leadB from %q to %q", holderB1, h.record(leadB.ID).HolderID)
	}
}

func TestAgyShardRoleSplitPools(t *testing.T) {
	t.Parallel()

	sharedHome := wstestutil.CanonicalTempDir(t)
	h, _, shardHost, _ := newAgyShardHarness(t, true, func(opts *Options) {
		opts.environ = func() []string {
			return []string{
				"PATH=/usr/bin",
				"HOME=" + sharedHome,
				wsharnessenv.WorkerMarker + "=1",
				wsharnessenv.WorkerToken + "=private",
				EnvMCPSessionToken + "=private",
				"WS_HOSTED_SESSION_KEY=private",
			}
		}
	})

	lead := func() (string, string) {
		rec := h.lead(BackendAgy, LeadOptions{})
		h.send(rec.ID, "lead work")
		holder := h.holder(rec.ID)
		wstestutil.Wait(t, "agy lead prompt", func() (bool, string) {
			n := len(agyPromptIDs(h, holder))
			return n == 1, fmt.Sprintf("prompts=%d", n)
		})
		return rec.ID, holder
	}
	lead1, leadHolder1 := lead()
	lead2, leadHolder2 := lead()
	worker1, workerHolder1 := spawnAgyShardWorker(t, h, leadParent.ReplyID)
	worker2, workerHolder2 := spawnAgyShardWorker(t, h, leadParent.ReplyID)

	pid := func(id string) int { return h.record(id).HostPID }
	if pid(lead1) == 0 || pid(lead1) != pid(lead2) || pid(worker1) == 0 || pid(worker1) != pid(worker2) || pid(lead1) == pid(worker1) {
		t.Fatalf("host PIDs: leads %d %d, workers %d %d", pid(lead1), pid(lead2), pid(worker1), pid(worker2))
	}

	for holder, isLead := range map[string]bool{leadHolder1: true, leadHolder2: true, workerHolder1: false, workerHolder2: false} {
		spawn := shardHost.spawned(holder)
		env := make([]string, 0, len(spawn.Env))
		for name, value := range spawn.Env {
			env = append(env, name+"="+value)
		}
		checkShardRoleEnv(t, env, isLead)
		neutral := wstestutil.CanonicalTempDir(t)
		checkShardRoleEnv(t, shardProcessEnv(t, func(native wsholdergo.Starter) wsholdergo.ShardStarter {
			return acpshard.New(native, neutral, io.Discard)
		}, spawn.Argv, env), isLead)
	}
}

// The runner's own filter drops an inherited marker before the shard sees it,
// so the role filter is also checked against one that survived.
func TestAgyShardEnvRoleMarker(t *testing.T) {
	t.Parallel()
	for role, lead := range map[string]bool{shardRoleLead: true, shardRoleWorker: false, "": false} {
		env := agyShardEnv([]string{"Ws_Mcp_Worker=1", wsharnessenv.WorkerMarker + "=0", "KEEP=1"}, role)
		checkShardRoleEnv(t, env, lead)
		if !slices.Contains(env, "KEEP=1") {
			t.Fatalf("role %q lost inherited env: %q", role, env)
		}
	}
}
