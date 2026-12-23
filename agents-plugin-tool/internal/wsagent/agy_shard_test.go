package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type shardBucket struct {
	gen string
	pid int
}

type shardLaunchRecord struct {
	holderID string
	launch   wsholder.LaunchSpec
	key      wsholder.ShardKey
}

type shardDrainCall struct {
	harness string
	slot    string
	credGen uint64
}

// shardFakeHolders extends fakeHolders with wsholder.ShardHost support, assigning
// deterministic gs- virtual holder IDs and shared host PIDs per ShardKey bucket.
type shardFakeHolders struct {
	*fakeHolders
	shardMu         sync.Mutex
	shardSeq        int
	childSeq        map[string]int
	shardBuckets    map[wsholder.ShardKey]shardBucket
	shardLaunches   []shardLaunchRecord
	drains          []shardDrainCall
	holderShardKey  map[string]wsholder.ShardKey
	launchShardHook func(spec wsholder.LaunchSpec, key wsholder.ShardKey)
}

var _ wsholder.ShardHost = (*shardFakeHolders)(nil)

func newShardFakeHolders(t testing.TB) *shardFakeHolders {
	return &shardFakeHolders{
		fakeHolders:    newFakeHolders(t),
		childSeq:       map[string]int{},
		shardBuckets:   map[wsholder.ShardKey]shardBucket{},
		holderShardKey: map[string]wsholder.ShardKey{},
	}
}

func (f *shardFakeHolders) LaunchShard(spec wsholder.LaunchSpec, key wsholder.ShardKey) (string, error) {
	f.shardMu.Lock()
	hook := f.launchShardHook
	f.shardMu.Unlock()
	if hook != nil {
		hook(spec, key)
	}

	f.fakeHolders.mu.Lock()
	f.shardMu.Lock()
	bucket, ok := f.shardBuckets[key]
	if !ok {
		f.shardSeq++
		bucket = shardBucket{
			gen: fmt.Sprintf("shard%d", f.shardSeq),
			pid: 5000 + f.shardSeq,
		}
		f.shardBuckets[key] = bucket
	}
	f.childSeq[bucket.gen]++
	id := fmt.Sprintf("gs-%s-%d", bucket.gen, f.childSeq[bucket.gen])

	h := &fakeHolder{
		id:       id,
		pid:      bucket.pid,
		session:  slices.Clone(spec.Session),
		attached: true,
		known:    true,
		ringSkip: spec.RingSkip,
		stream:   f.newStreamLocked(),
	}
	h.ringBytes = spec.RingBytes
	f.holders[id] = h
	f.order = append(f.order, id)
	f.ops = append(f.ops, "launch-shard "+id)
	f.shardLaunches = append(f.shardLaunches, shardLaunchRecord{
		holderID: id,
		launch:   spec,
		key:      key,
	})
	f.holderShardKey[id] = key
	f.shardMu.Unlock()
	f.fakeHolders.mu.Unlock()
	return id, nil
}

func (f *shardFakeHolders) DrainShards(harness, slot string, credGen uint64) {
	f.shardMu.Lock()
	defer f.shardMu.Unlock()
	f.drains = append(f.drains, shardDrainCall{
		harness: harness,
		slot:    slot,
		credGen: credGen,
	})
	for k := range f.shardBuckets {
		if k.Harness == harness && k.Slot == slot && (credGen == 0 || k.CredGen < credGen) {
			delete(f.shardBuckets, k)
		}
	}
}

func (f *shardFakeHolders) launches() []shardLaunchRecord {
	f.shardMu.Lock()
	defer f.shardMu.Unlock()
	return slices.Clone(f.shardLaunches)
}

func (f *shardFakeHolders) drainCalls() []shardDrainCall {
	f.shardMu.Lock()
	defer f.shardMu.Unlock()
	return slices.Clone(f.drains)
}

func (f *shardFakeHolders) shardKeyFor(id string) (wsholder.ShardKey, bool) {
	f.shardMu.Lock()
	defer f.shardMu.Unlock()
	k, ok := f.holderShardKey[id]
	return k, ok
}

type agyShardSessionCapture struct {
	method   string
	cwd      string
	mcpNames []string
}

type agyShardACPResponder struct {
	*agyFake
	mu         sync.Mutex
	sessions   []agyShardSessionCapture
	onMethod   func(id, method string, params json.RawMessage) (string, string, bool, bool)
	autoVerify bool
}

func newAgyShardACPResponder(h *leadHarness) *agyShardACPResponder {
	r := &agyShardACPResponder{
		agyFake: &agyFake{h: h},
	}
	return r
}

func (a *agyShardACPResponder) answer(id, method string, params json.RawMessage) (string, string, bool) {
	a.mu.Lock()
	hook := a.onMethod
	a.mu.Unlock()
	if hook != nil {
		if res, errMsg, ok, handled := hook(id, method, params); handled {
			return res, errMsg, ok
		}
	}
	if method == "session/new" || method == "session/resume" {
		var p struct {
			Cwd        string `json:"cwd"`
			MCPServers []struct {
				Name string `json:"name"`
			} `json:"mcpServers"`
		}
		_ = json.Unmarshal(params, &p)
		capture := agyShardSessionCapture{method: method, cwd: p.Cwd}
		for _, s := range p.MCPServers {
			capture.mcpNames = append(capture.mcpNames, s.Name)
		}
		a.mu.Lock()
		a.sessions = append(a.sessions, capture)
		a.mu.Unlock()
	}
	if a.agyFake.h == nil || a.agyFake.h.runner == nil {
		// Direct AgyBackend.Start path without Runner token resolution.
		switch method {
		case "initialize":
			return `{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.10"},"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}`, "", true
		case "session/new", "session/resume":
			return `{"sessionId":"agy-s1","modes":{"currentModeId":"default","availableModes":[{"id":"default"}]},"configOptions":[{"id":"model","currentValue":"gemini-3.8-flash","options":[{"value":"gemini-3.8-flash"}]}]}`, "", true
		case "session/set_config_option":
			return `{"configOptions":[{"id":"model","currentValue":"gemini-3.8-flash","options":[{"value":"gemini-3.8-flash"}]}]}`, "", true
		case "session/set_mode":
			return `{}`, "", true
		default:
			return "", "", false
		}
	}
	return a.agyFake.answer(id, method, params)
}

func (a *agyShardACPResponder) sessionCaptures() []agyShardSessionCapture {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.sessions)
}

func newAgyShardHarness(t *testing.T, enableShard bool, extra func(*Options)) (*leadHarness, *agyShardACPResponder, *shardFakeHolders, *reports) {
	t.Helper()
	h, _ := newAgyLeadHarness(t)
	shardHost := newShardFakeHolders(t)
	h.holders = shardHost.fakeHolders
	h.opts.Holders = shardHost

	acp := newAgyShardACPResponder(h)
	shardHost.acp = acp.answer

	got := &reports{}
	h.opts.ChildMail = got.add
	h.opts.WSMCP = func(root string) (MCPCommand, error) {
		return MCPCommand{Command: "python3", Env: map[string]string{"WS_MCP_PROJECT_ROOT": root}}, nil
	}

	reg := h.opts.Backends[BackendAgy]
	reg.WorkerCapable = true
	reg.WorkerProfile = AgentWorkerProfile(BackendAgy)
	reg.WorkerHTTPMCP = true
	reg.WorkerAutoApprove = true
	h.opts.Backends[BackendAgy] = reg

	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "gemini-3.8-flash", BackendAgy, "medium"); err != nil {
		t.Fatal(err)
	}
	if enableShard {
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemAgyACPMultiplexer, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	if extra != nil {
		extra(&h.opts)
	}
	h.startAt("http://127.0.0.1:1")
	return h, acp, shardHost, got
}

func spawnAgyShardWorker(t *testing.T, h *leadHarness, replyParent string) (string, string) {
	t.Helper()
	caller := verifiedLeadCaller(replyParent, h.root, BackendAgy, h.opts.Config)
	res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{
		Prompt:    "work",
		Tier:      BackendAgy + ".small",
		Authority: "workdir-write",
	})
	if err != nil {
		t.Fatalf("AgentSpawn: %v", err)
	}
	id := agentID(res.Address)
	holder := h.holder(id)
	eventually(t, "the agy worker prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
	eventually(t, "the agy worker open turn", func() bool {
		rec := h.record(id)
		return rec.TurnOpen && rec.HolderSeq > 0
	})
	return id, holder
}

func newDirectAgyShardFixture(t *testing.T) (AgyBackend, *shardFakeHolders, *holderTable, *agyShardACPResponder) {
	t.Helper()
	shardHost := newShardFakeHolders(t)
	table := &holderTable{}
	shardHost.AddSink(table)
	t.Cleanup(shardHost.drain)
	acp := newAgyShardACPResponder(nil)
	shardHost.acp = acp.answer
	backend := AgyBackend{Command: fakeHarness("agy")}
	return backend, shardHost, table, acp
}

func directAgyStartSpec(t *testing.T, host HolderHost, table *holderTable, workDir string, shardEnabled bool) StartSpec {
	t.Helper()
	identity := func(file string) (string, error) { return file, nil }
	return StartSpec{
		lookPath:        identity,
		binaryResolver:  stubHarnessResolver(identity),
		Root:            workDir,
		Dir:             wstestutil.CanonicalTempDir(t),
		Profile:         agentWorkerBuiltinProfile(BackendAgy, nil).Definition,
		PermissionLevel: PermissionWorkdirWrite,
		MCPSession:      &MCPSession{URL: "http://127.0.0.1:1/mcp", Token: "tok-direct"},
		Holder:          &holderChild{host: host, table: table, shardEnabled: shardEnabled, session: holderSession{Kind: holderKindAgentWorker, Backend: BackendAgy, ReplyID: "direct-w", Cwd: workDir}},
		AccountSlotID:   wscred.DefaultAccountSlotID,
		Env:             []string{"PATH=/usr/bin", "HOME=" + wstestutil.CanonicalTempDir(t)},
	}
}

func TestAgyShardDefaultAndOptInCallThrough(t *testing.T) {
	t.Parallel()

	t.Run("direct_default_disabled_uses_1to1", func(t *testing.T) {
		backend, shardHost, table, _ := newDirectAgyShardFixture(t)
		workDir := wstestutil.CanonicalTempDir(t)
		spec := directAgyStartSpec(t, shardHost, table, workDir, false)

		proc, err := backend.Start(context.Background(), spec)
		if err != nil {
			t.Fatalf("AgyBackend.Start: %v", err)
		}
		t.Cleanup(func() { _ = proc.Close() })

		if got := len(shardHost.launches()); got != 0 {
			t.Fatalf("LaunchShard called %d times when shardEnabled=false, want 0", got)
		}
		if got := shardHost.opCount("launch "); got != 1 {
			t.Fatalf("LaunchWith ops = %d, want 1 (%v)", got, shardHost.opList())
		}
		hp := proc.(holderProcess)
		holderID, _, held := hp.HolderInfo()
		if !held || strings.HasPrefix(holderID, "gs-") {
			t.Fatalf("holderID = %q (held=%v), want non-sharded 1:1 holder", holderID, held)
		}
		spawnSpec := shardHost.spawned(holderID)
		if !slices.Contains(spawnSpec.Argv, "--process-per-session") {
			t.Fatalf("1:1 launch missing --process-per-session: %v", spawnSpec.Argv)
		}
		if spawnSpec.Cwd != workDir {
			t.Fatalf("1:1 SpawnSpec.Cwd = %q, want %q", spawnSpec.Cwd, workDir)
		}
	})

	t.Run("direct_opt_in_scrubs_inherited_env_and_enables_slot_config", func(t *testing.T) {
		backend, shardHost, table, acp := newDirectAgyShardFixture(t)
		workDir1 := wstestutil.CanonicalTempDir(t)
		workDir2 := wstestutil.CanonicalTempDir(t)
		slotHome := wstestutil.CanonicalTempDir(t)
		sharedHome := wstestutil.CanonicalTempDir(t)

		spec1 := directAgyStartSpec(t, shardHost, table, workDir1, true)
		spec1.AccountSlotID = "slot-a"
		spec1.AccountConfigDir = slotHome
		spec1.Env = []string{
			"PATH=/usr/bin",
			"HOME=" + sharedHome,
			"NORMAL_INHERITED=keep-shared",
			"WS_HOSTED_SESSION=1",
			"WS_HOSTED_SESSION_KEY=secret-1",
			"ws_hosted_session_extra=lower-1",
			"CLAUDECODE=1",
			"CODEX_CI=1",
		}
		p1, err := backend.Start(context.Background(), spec1)
		if err != nil {
			t.Fatalf("AgyBackend.Start #1: %v", err)
		}
		t.Cleanup(func() { _ = p1.Close() })

		spec2 := directAgyStartSpec(t, shardHost, table, workDir2, true)
		spec2.AccountSlotID = "slot-a"
		spec2.AccountConfigDir = slotHome
		spec2.MCPSession = &MCPSession{URL: "http://127.0.0.1:1/mcp", Token: "tok-direct-2"}
		spec2.Env = []string{
			"PATH=/usr/bin",
			"HOME=" + sharedHome,
			"NORMAL_INHERITED=keep-shared",
			"WS_HOSTED_SESSION=2",
			"WS_HOSTED_SESSION_KEY=secret-2",
			"ws_hosted_session_extra=lower-2",
		}
		p2, err := backend.Start(context.Background(), spec2)
		if err != nil {
			t.Fatalf("AgyBackend.Start #2: %v", err)
		}
		t.Cleanup(func() { _ = p2.Close() })

		launches := shardHost.launches()
		if len(launches) != 2 {
			t.Fatalf("LaunchShard count = %d, want 2", len(launches))
		}
		if shardHost.opCount("launch ") != 0 {
			t.Fatalf("unexpected LaunchWith on opt-in sharded launch: %v", shardHost.opList())
		}
		if launches[0].key != launches[1].key {
			t.Fatalf("differing WS_HOSTED_SESSION* produced different ShardKeys: %+v vs %+v", launches[0].key, launches[1].key)
		}
		if launches[0].key.Harness != BackendAgy || launches[0].key.Slot != "slot-a" || launches[0].key.Profile == "" {
			t.Fatalf("unexpected ShardKey: %+v", launches[0].key)
		}

		sp1 := shardHost.spawned(launches[0].holderID)
		if slices.Contains(sp1.Argv, "--process-per-session") {
			t.Fatalf("sharded launch must omit --process-per-session: %v", sp1.Argv)
		}
		if !slices.Contains(sp1.Argv, "--gemini-dir") || !slices.Contains(sp1.Argv, wscred.AgyGeminiDir(slotHome)) {
			t.Fatalf("sharded named-slot launch missing --gemini-dir %q: %v", wscred.AgyGeminiDir(slotHome), sp1.Argv)
		}
		if sp1.Cwd != agyShardNeutralDir() || sp1.Cwd == workDir1 {
			t.Fatalf("sharded SpawnSpec.Cwd = %q, want neutral dir %q (not workDir %q)", sp1.Cwd, agyShardNeutralDir(), workDir1)
		}
		if sp1.Env[agyFileTokenStorageEnv] != "1" {
			t.Fatalf("missing %s=1 in sharded slot env: %v", agyFileTokenStorageEnv, sp1.Env)
		}
		if sp1.Env["NORMAL_INHERITED"] != "keep-shared" {
			t.Fatalf("normal inherited env lost: %v", sp1.Env)
		}
		for k := range sp1.Env {
			if strings.HasPrefix(strings.ToUpper(k), agyHostedSessionEnvPrefix) || strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "CODEX_") {
				t.Fatalf("forbidden env %q leaked into shared shard SpawnSpec.Env", k)
			}
		}

		captures := acp.sessionCaptures()
		if len(captures) != 2 || captures[0].cwd != workDir1 || captures[1].cwd != workDir2 {
			t.Fatalf("ACP session/new cwds = %+v, want [%q, %q]", captures, workDir1, workDir2)
		}
	})

	t.Run("runner_default_vs_opt_in_inherited_env_and_slot_config", func(t *testing.T) {
		// Default (agy.acp_multiplexer unset -> false) routes worker via 1:1 LaunchWith.
		hOff, _, shardOff, _ := newAgyShardHarness(t, false, nil)
		_, holderOff := spawnAgyShardWorker(t, hOff, leadParent.ReplyID)
		if len(shardOff.launches()) != 0 || strings.HasPrefix(holderOff, "gs-") {
			t.Fatalf("default runner launched shard %q (launches=%d)", holderOff, len(shardOff.launches()))
		}
		spOff := shardOff.spawned(holderOff)
		if !slices.Contains(spOff.Argv, "--process-per-session") || spOff.Cwd != hOff.root {
			t.Fatalf("default worker SpawnSpec mismatch: argv=%v cwd=%q root=%q", spOff.Argv, spOff.Cwd, hOff.root)
		}

		// Opt-in (agy.acp_multiplexer=true) + named slot config + c.r.environ() shared base.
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
		sessionNum := 0
		hOn, acpOn, shardOn, _ := newAgyShardHarness(t, true, func(opts *Options) {
			opts.AccountSlots = reg
			opts.environ = func() []string {
				sessionNum++
				return []string{
					"PATH=/usr/bin",
					"HOME=" + sharedHome,
					"SHARED_BASE=inherited-ok",
					fmt.Sprintf("WS_HOSTED_SESSION=sess-%d", sessionNum),
					fmt.Sprintf("WS_HOSTED_SESSION_KEY=key-%d", sessionNum),
					"CLAUDECODE=1",
				}
			}
		})

		id1, holder1 := spawnAgyShardWorker(t, hOn, leadParent.ReplyID)
		id2, holder2 := spawnAgyShardWorker(t, hOn, leadParent.ReplyID)
		if !strings.HasPrefix(holder1, "gs-") || !strings.HasPrefix(holder2, "gs-") {
			t.Fatalf("opt-in workers got non-gs holders: %q, %q", holder1, holder2)
		}

		launches := shardOn.launches()
		if len(launches) != 2 {
			t.Fatalf("LaunchShard count = %d, want 2", len(launches))
		}
		if launches[0].key != launches[1].key {
			t.Fatalf("runner workers on same slot & shared inherited env got different ShardKeys: %+v vs %+v", launches[0].key, launches[1].key)
		}
		if launches[0].key.Slot != "slot-a" {
			t.Fatalf("ShardKey.Slot = %q, want slot-a", launches[0].key.Slot)
		}

		sp1 := shardOn.spawned(holder1)
		if slices.Contains(sp1.Argv, "--process-per-session") {
			t.Fatalf("runner sharded worker kept --process-per-session: %v", sp1.Argv)
		}
		if !slices.Contains(sp1.Argv, wscred.AgyGeminiDir(slotADir)) {
			t.Fatalf("runner sharded worker missing slot --gemini-dir %q: %v", wscred.AgyGeminiDir(slotADir), sp1.Argv)
		}
		if sp1.Cwd != agyShardNeutralDir() {
			t.Fatalf("runner sharded worker Cwd = %q, want %q", sp1.Cwd, agyShardNeutralDir())
		}
		if sp1.Env["SHARED_BASE"] != "inherited-ok" || sp1.Env[agyFileTokenStorageEnv] != "1" {
			t.Fatalf("runner sharded worker env missing expected keys: %v", sp1.Env)
		}
		for k := range sp1.Env {
			if strings.HasPrefix(strings.ToUpper(k), agyHostedSessionEnvPrefix) || strings.HasPrefix(k, "CLAUDE") {
				t.Fatalf("runner sharded worker leaked forbidden env %q", k)
			}
		}

		rec1, rec2 := hOn.record(id1), hOn.record(id2)
		if rec1.HostPID == 0 || rec1.HostPID != rec2.HostPID {
			t.Fatalf("shared workers did not share HostPID: rec1=%d rec2=%d", rec1.HostPID, rec2.HostPID)
		}
		captures := acpOn.sessionCaptures()
		if len(captures) != 2 || captures[0].cwd != hOn.root || captures[1].cwd != hOn.root {
			t.Fatalf("ACP session/new cwds = %+v, want [%q, %q]", captures, hOn.root, hOn.root)
		}
	})
}

func TestAgyShardBypasses(t *testing.T) {
	t.Parallel()

	assertBypassedTo1To1 := func(t *testing.T, shardHost *shardFakeHolders, proc Process, workDir string) {
		t.Helper()
		if got := len(shardHost.launches()); got != 0 {
			t.Fatalf("LaunchShard called %d times on bypassed launch, want 0", got)
		}
		if got := shardHost.opCount("launch "); got != 1 {
			t.Fatalf("LaunchWith ops = %d, want 1 (%v)", got, shardHost.opList())
		}
		hp := proc.(holderProcess)
		holderID, _, held := hp.HolderInfo()
		if !held || strings.HasPrefix(holderID, "gs-") {
			t.Fatalf("bypassed holderID = %q (held=%v), want 1:1 holder", holderID, held)
		}
		sp := shardHost.spawned(holderID)
		if !slices.Contains(sp.Argv, "--process-per-session") {
			t.Fatalf("bypassed launch missing --process-per-session: %v", sp.Argv)
		}
		if sp.Cwd != workDir {
			t.Fatalf("bypassed SpawnSpec.Cwd = %q, want %q", sp.Cwd, workDir)
		}
	}

	t.Run("direct_lead_custom_env_and_frame_trace", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			lead       LeadSpec
			wantCustom string
			wantTrace  bool
		}{
			{
				name:       "custom_lead_env",
				lead:       LeadSpec{Env: map[string]string{"CUSTOM_SESSION_VAR": "custom-1"}},
				wantCustom: "custom-1",
			},
			{
				name: "mixed_standard_and_custom_lead_env",
				lead: LeadSpec{Env: map[string]string{
					EnvHostedSession:     "1",
					EnvHostedSessionKey:  "k-std",
					EnvHostedSessionRow:  "/tmp/row.json",
					"CUSTOM_SESSION_VAR": "custom-2",
				}},
				wantCustom: "custom-2",
			},
			{
				name:      "lead_frame_trace",
				lead:      LeadSpec{FrameTrace: filepath.Join(wstestutil.CanonicalTempDir(t), "lead-frames.log")},
				wantTrace: true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				backend, shardHost, table, _ := newDirectAgyShardFixture(t)
				workDir := wstestutil.CanonicalTempDir(t)
				spec := directAgyStartSpec(t, shardHost, table, workDir, true)
				spec.Holder.session.Kind = holderKindLead
				spec.Lead = &tc.lead

				proc, err := backend.Start(context.Background(), spec)
				if err != nil {
					t.Fatalf("AgyBackend.Start: %v", err)
				}
				t.Cleanup(func() { _ = proc.Close() })
				assertBypassedTo1To1(t, shardHost, proc, workDir)

				holderID, _, _ := proc.(holderProcess).HolderInfo()
				sp := shardHost.spawned(holderID)
				if tc.wantCustom != "" && sp.Env["CUSTOM_SESSION_VAR"] != tc.wantCustom {
					t.Fatalf("Lead.Env lost in bypassed launch: %v", sp.Env)
				}
				if tc.wantTrace && !strings.Contains(sp.Env["GODEBUG"], "http2debug=2") {
					t.Fatalf("FrameTrace bypassed launch missing http2debug=2 in GODEBUG: %v", sp.Env)
				}
			})
		}
	})

	t.Run("direct_godebug_http2debug_bypasses", func(t *testing.T) {
		for _, kv := range []string{
			"GODEBUG=http2debug=2",
			"GODEBUG=madvdontneed=1,http2debug=1",
			"godebug=HTTP2DEBUG",
		} {
			t.Run(kv, func(t *testing.T) {
				backend, shardHost, table, _ := newDirectAgyShardFixture(t)
				workDir := wstestutil.CanonicalTempDir(t)
				spec := directAgyStartSpec(t, shardHost, table, workDir, true)
				spec.Env = append(spec.Env, kv)

				proc, err := backend.Start(context.Background(), spec)
				if err != nil {
					t.Fatalf("AgyBackend.Start: %v", err)
				}
				t.Cleanup(func() { _ = proc.Close() })
				assertBypassedTo1To1(t, shardHost, proc, workDir)
			})
		}
	})

	t.Run("direct_frame_trace_bypasses", func(t *testing.T) {
		backend, shardHost, table, _ := newDirectAgyShardFixture(t)
		workDir := wstestutil.CanonicalTempDir(t)
		spec := directAgyStartSpec(t, shardHost, table, workDir, true)
		spec.Holder.http2Capture = &wsholder.HTTP2Capture{Path: filepath.Join(wstestutil.CanonicalTempDir(t), "frames.log")}

		proc, err := backend.Start(context.Background(), spec)
		if err != nil {
			t.Fatalf("AgyBackend.Start: %v", err)
		}
		t.Cleanup(func() { _ = proc.Close() })
		assertBypassedTo1To1(t, shardHost, proc, workDir)
	})

	t.Run("direct_attach_bypasses", func(t *testing.T) {
		backend, shardHost, table, _ := newDirectAgyShardFixture(t)
		workDir := wstestutil.CanonicalTempDir(t)
		existingID := shardHost.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendAgy, ReplyID: "w-attach"})
		spec := directAgyStartSpec(t, shardHost, table, workDir, true)
		spec.Holder.id = existingID

		proc, err := backend.Start(context.Background(), spec)
		if err != nil {
			t.Fatalf("AgyBackend.Start attach: %v", err)
		}
		t.Cleanup(func() { _ = proc.Close() })
		if len(shardHost.launches()) != 0 || shardHost.opCount("launch ") != 0 || shardHost.opCount("spawn ") != 0 {
			t.Fatalf("attach should not launch or spawn: ops=%v launches=%d", shardHost.opList(), len(shardHost.launches()))
		}
	})

	t.Run("direct_non_shard_host_bypasses", func(t *testing.T) {
		plainHost := newFakeHolders(t)
		table := &holderTable{}
		plainHost.AddSink(table)
		t.Cleanup(plainHost.drain)
		acp := newAgyShardACPResponder(nil)
		plainHost.acp = acp.answer
		backend := AgyBackend{Command: fakeHarness("agy")}

		workDir := wstestutil.CanonicalTempDir(t)
		spec := directAgyStartSpec(t, plainHost, table, workDir, true)

		proc, err := backend.Start(context.Background(), spec)
		if err != nil {
			t.Fatalf("AgyBackend.Start non-ShardHost: %v", err)
		}
		t.Cleanup(func() { _ = proc.Close() })
		if got := plainHost.opCount("launch "); got != 1 {
			t.Fatalf("non-ShardHost LaunchWith ops = %d, want 1", got)
		}
		holderID, _, _ := proc.(holderProcess).HolderInfo()
		if !slices.Contains(plainHost.spawned(holderID).Argv, "--process-per-session") {
			t.Fatalf("non-ShardHost launch missing --process-per-session")
		}
	})

	t.Run("direct_ephemeral_bypasses", func(t *testing.T) {
		backend, shardHost, table, _ := newDirectAgyShardFixture(t)
		workDir := wstestutil.CanonicalTempDir(t)
		spec := directAgyStartSpec(t, shardHost, table, workDir, true)
		spec.Ephemeral = true

		if agyShardEligible(spec, spec.Env) {
			t.Fatal("agyShardEligible(Ephemeral=true) = true, want false")
		}
		// Start clears spec.Holder and runs cmd directly (nonexistent fake binary);
		// verify neither LaunchShard nor LaunchWith is invoked.
		proc, err := backend.Start(context.Background(), spec)
		if proc != nil {
			t.Cleanup(func() { _ = proc.Close() })
		}
		if err == nil || !strings.Contains(err.Error(), "start agy:") {
			t.Fatalf("ephemeral Start error = %v, want start agy: wrapper", err)
		}
		if len(shardHost.launches()) != 0 || shardHost.opCount("launch ") != 0 {
			t.Fatalf("ephemeral start touched holder: ops=%v launches=%d", shardHost.opList(), len(shardHost.launches()))
		}
	})

	t.Run("direct_user_mcp_alias_name_bypasses_to_dedicated", func(t *testing.T) {
		// A user MCP server named exactly ^ws_[0-9a-f]{8}$ collides with the
		// shared host's deterministic per-conversation alias namespace, so it
		// takes the dedicated 1:1 launch; similar nonmatches stay shared.
		// acp_process sends only the built-in ws entry today (user servers are
		// not added here), and this mock performs no host wire rewriting: the
		// child-side capture stays canonical "ws" on both paths, while the
		// real acpshard host rewrite is covered in acpshard unit/live tests.
		server := json.RawMessage(`{"command":"x"}`)
		for _, tc := range []struct {
			name      string
			servers   map[string]json.RawMessage
			wantShard bool
		}{
			{"exact_alias_name", map[string]json.RawMessage{"ws_deadbeef": server, "docs": server}, false},
			{"uppercase_hex_not_exact", map[string]json.RawMessage{"ws_DEADBEEF": server}, true},
			{"nine_hex_not_exact", map[string]json.RawMessage{"ws_deadbeef0": server}, true},
			{"seven_hex_not_exact", map[string]json.RawMessage{"ws_deadbee": server}, true},
			{"non_hex_letter_not_exact", map[string]json.RawMessage{"ws_deadbeeg": server}, true},
			{"ordinary_user_name", map[string]json.RawMessage{"docs": server}, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				backend, shardHost, table, acp := newDirectAgyShardFixture(t)
				workDir := wstestutil.CanonicalTempDir(t)
				spec := directAgyStartSpec(t, shardHost, table, workDir, true)

				// Launch from the stored profile, not an in-memory map: persist
				// tc.servers at global scope, resolve it back, and pin that the
				// loaded server names survived intact before Start consumes them.
				serversJSON, err := json.Marshal(tc.servers)
				if err != nil {
					t.Fatalf("marshal stored mcp_servers: %v", err)
				}
				opts := testConfig(t)
				writeStructured(t, filepath.Join(opts.ConfigHome, "config.json"), map[string]string{
					ProfilePrefix + "agy-alias": `{"backend":"` + BackendAgy + `","mcp_servers":` + string(serversJSON) + `}`,
				})
				resolved, err := ResolveProfile(opts, workDir, "agy-alias")
				if err != nil {
					t.Fatalf("ResolveProfile(stored agy-alias): %v", err)
				}
				wantNames := make([]string, 0, len(tc.servers))
				for name := range tc.servers {
					wantNames = append(wantNames, name)
				}
				slices.Sort(wantNames)
				if got := resolved.Definition.MCPServerNames(); !slices.Equal(got, wantNames) {
					t.Fatalf("stored MCP server names = %v, want %v intact", got, wantNames)
				}
				spec.Profile = resolved.Definition

				if got := agyShardEligible(spec, spec.Env); got != tc.wantShard {
					t.Fatalf("agyShardEligible(servers=%v) = %v, want %v", tc.servers, got, tc.wantShard)
				}
				proc, err := backend.Start(context.Background(), spec)
				if err != nil {
					t.Fatalf("AgyBackend.Start: %v", err)
				}
				t.Cleanup(func() { _ = proc.Close() })

				if tc.wantShard {
					if got := len(shardHost.launches()); got != 1 {
						t.Fatalf("LaunchShard calls = %d, want 1 on shared path", got)
					}
					holderID, _, held := proc.(holderProcess).HolderInfo()
					if !held || !strings.HasPrefix(holderID, "gs-") {
						t.Fatalf("shared holderID = %q (held=%v), want gs- shard holder", holderID, held)
					}
					sp := shardHost.spawned(holderID)
					if slices.Contains(sp.Argv, "--process-per-session") {
						t.Fatalf("shared launch kept --process-per-session: %v", sp.Argv)
					}
					if sp.Cwd != agyShardNeutralDir() {
						t.Fatalf("shared SpawnSpec.Cwd = %q, want neutral dir %q", sp.Cwd, agyShardNeutralDir())
					}
				} else {
					assertBypassedTo1To1(t, shardHost, proc, workDir)
				}

				captures := acp.sessionCaptures()
				if len(captures) != 1 || len(captures[0].mcpNames) != 1 || captures[0].mcpNames[0] != ReservedMCPServer {
					t.Fatalf("child-side session/new MCP names = %+v, want exactly [canonical %q]", captures, ReservedMCPServer)
				}
			})
		}
	})

	t.Run("runner_lead_and_worker_godebug_bypass", func(t *testing.T) {
		h, _, shardHost, _ := newAgyShardHarness(t, true, func(opts *Options) {
			opts.environ = func() []string {
				return []string{"PATH=/usr/bin", "HOME=" + opts.Dir, "GODEBUG=http2debug=2"}
			}
		})
		// Inherited GODEBUG=http2debug=2 forces both leads and workers to bypass LaunchShard even when agy.acp_multiplexer=true.
		lead := h.lead(BackendAgy, LeadOptions{})
		h.send(lead.ID, "hello lead")
		leadHolder := h.holder(lead.ID)
		if strings.HasPrefix(leadHolder, "gs-") {
			t.Fatalf("GODEBUG=http2debug=2 lead used shard holder %q", leadHolder)
		}
		spLead := shardHost.spawned(leadHolder)
		if !slices.Contains(spLead.Argv, "--process-per-session") {
			t.Fatalf("lead SpawnSpec missing --process-per-session: argv=%v", spLead.Argv)
		}

		// Worker with inherited GODEBUG=http2debug=2 bypasses LaunchShard.
		_, workerHolder := spawnAgyShardWorker(t, h, lead.ID)
		if strings.HasPrefix(workerHolder, "gs-") {
			t.Fatalf("GODEBUG=http2debug=2 worker used shard holder %q", workerHolder)
		}
		if got := len(shardHost.launches()); got != 0 {
			t.Fatalf("LaunchShard count = %d, want 0 when lead & GODEBUG http2debug worker bypass", got)
		}
	})
}

func TestAgyShardStallLogDisabledNormalTimeoutsActive(t *testing.T) {
	t.Parallel()

	closedTurn := func(t *testing.T, h *leadHarness, id string) Record {
		t.Helper()
		var rec Record
		wstestutil.Wait(t, "closed turn snapshot", func() (bool, string) {
			var err error
			rec, err = h.readRecord(id)
			return err == nil && !rec.TurnOpen && rec.LastTurn != nil, fmt.Sprintf("open=%v last=%v err=%v", rec.TurnOpen, rec.LastTurn != nil, err)
		})
		return rec
	}

	writeHeaderlessWorkerLog := func(t *testing.T, logDir string, boundary time.Time) {
		t.Helper()
		lines := []string{
			agyGlogStart(boundary.Add(-time.Minute), 1),
			agyGlogHeader(boundary.Add(-50*time.Second), 5),
			agyGlogRequest(boundary, 2, "session/prompt"),
			agyGlogUserMessage(boundary, 2, "agy-s1"),
			agyGlogMonitor(boundary.Add(time.Second), 7),
			agyGlogHeader(boundary.Add(time.Second), 7),
		}
		path := filepath.Join(logDir, "acp-worker-20261214_120000-1.log")
		if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("sharded_worker_disables_stall_log_keeps_fallback_timeout", func(t *testing.T) {
		clock := &stallClock{now: time.Now().Truncate(time.Second)}
		timers := &stallTimers{clock: clock}
		timeoutSec := 45
		retries := 1
		logDir := wstestutil.CanonicalTempDir(t)

		h, _, shardHost, got := newAgyShardHarness(t, true, func(opts *Options) {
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

		id, holder := spawnAgyShardWorker(t, h, leadParent.ReplyID)
		if !strings.HasPrefix(holder, "gs-") {
			t.Fatalf("expected gs- shard holder, got %q", holder)
		}
		c := h.runner.conv(id)
		var boundary time.Time
		c.do(func() { boundary = c.modelWaitBoundary })
		writeHeaderlessWorkerLog(t, logDir, boundary)

		// Verify shard disables stall-log check without reading c.agyLog, while 11m fallback is armed.
		var (
			isShard        bool
			silenceEnabled bool
			headerless     bool
			agyLogTried    bool
			modelWaitArmed bool
			fallbackArmed  bool
		)
		if !c.do(func() {
			isShard = c.isShardHolder()
			silenceEnabled = c.silenceTimerEnabled()
			headerless = c.headerlessStall()
			agyLogTried = c.agyLog != nil && c.agyLog.tried
			modelWaitArmed = c.modelWaitC != nil
			fallbackArmed = c.modelWaitFallbackC != nil
		}) {
			t.Fatal("sharded worker loop ended before stall state inspection")
		}
		if !isShard {
			t.Fatalf("c.isShardHolder() = false for %q", holder)
		}
		if silenceEnabled {
			t.Fatal("c.silenceTimerEnabled() = true on sharded gs- worker, want false")
		}
		if headerless {
			t.Fatal("c.headerlessStall() = true on sharded gs- worker, want false")
		}
		if agyLogTried {
			t.Fatal("sharded headerlessStall() located/read c.agyLog, want skipped")
		}
		if modelWaitArmed {
			t.Fatal("short 45s silence timer was armed on sharded worker")
		}
		if !fallbackArmed {
			t.Fatal("normal 11m modelWaitFallbackC was NOT armed on sharded worker")
		}

		// Advance past 45s short cutoff window: no short timer exists, no cancel sent.
		clock.advance(2 * time.Minute)
		timers.mu.Lock()
		for _, d := range timers.durs {
			if d == 45*time.Second {
				timers.mu.Unlock()
				t.Fatal("45s short stall timer was started on sharded worker")
			}
		}
		timers.mu.Unlock()

		// Fire normal 11m fallback timer -> interrupts, retries, fires again -> TurnFailed.
		clock.advance(modelNativeIdleRetryFallback)
		timers.fireTaken(t, 0)
		eventually(t, "fallback interrupt session/cancel", func() bool {
			return len(shardHost.acpInputs(holder, "session/cancel")) == 1
		})
		ids := agyPromptIDs(h, holder)
		shardHost.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"`+ids[len(ids)-1]+`"}`)
		eventually(t, "fallback automatic continue", func() bool {
			return len(agyPromptIDs(h, holder)) == 2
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
		eventually(t, "second fallback interrupt session/cancel", func() bool {
			return len(shardHost.acpInputs(holder, "session/cancel")) == 2
		})
		ids = agyPromptIDs(h, holder)
		shardHost.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"`+ids[len(ids)-1]+`"}`)

		eventually(t, "worker fallback exhaustion report", func() bool { return len(got.lead()) == 1 })
		res := closedTurn(t, h, id).LastTurn.Result
		if got.lead()[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+id || res.Status != TurnFailed || !strings.Contains(got.lead()[0].env.Content, "660s after 1 automatic continue attempts") {
			t.Fatalf("unexpected fallback exhaustion result: %+v", res)
		}
	})

	t.Run("sharded_worker_inband_model_failure_drain_active", func(t *testing.T) {
		clock := &stallClock{now: time.Now().Truncate(time.Second)}
		timers := &stallTimers{clock: clock}
		timeoutSec := 45
		retries := 0

		h, _, shardHost, got := newAgyShardHarness(t, true, func(opts *Options) {
			opts.Now = clock.Now
			opts.Timer = timers.start
			opts.AgyModelWaitBackoff = func(int) time.Duration { return 0 }
			opts.AgyModelWaitTimeoutSeconds = &timeoutSec
			opts.AgyModelWaitRetries = &retries
		})

		id, holder := spawnAgyShardWorker(t, h, leadParent.ReplyID)
		shardHost.out(holder, agyUpdateLine(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"`+agyAPIErrorPrefix+` (attempt 1): upstream transient failure\n"}}`))

		c := h.runner.conv(id)
		eventually(t, "in-band modelFailureDrain armed", func() bool {
			armed := false
			c.do(func() { armed = c.modelWaitDrainC != nil })
			return armed
		})

		var drainIdx int
		timers.mu.Lock()
		for i, d := range timers.durs {
			if d == modelFailureDrain {
				drainIdx = i
			}
		}
		timers.mu.Unlock()
		clock.advance(modelFailureDrain)
		timers.fireTaken(t, drainIdx)

		eventually(t, "in-band drain interrupt session/cancel", func() bool {
			return len(shardHost.acpInputs(holder, "session/cancel")) == 1
		})
		ids := agyPromptIDs(h, holder)
		shardHost.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"`+ids[len(ids)-1]+`"}`)
		eventually(t, "in-band drain TurnFailed report", func() bool { return len(got.lead()) == 1 })
		if rep := closedTurn(t, h, id).LastTurn.Result; got.lead()[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.Status != TurnFailed {
			t.Fatalf("unexpected in-band failure report: %+v", rep)
		}
	})

	t.Run("bypassed_1to1_worker_keeps_short_cutoff_active", func(t *testing.T) {
		clock := &stallClock{now: time.Now().Truncate(time.Second)}
		timers := &stallTimers{clock: clock}
		timeoutSec := 45
		retries := 0
		logDir := wstestutil.CanonicalTempDir(t)

		h, _, shardHost, got := newAgyShardHarness(t, true, func(opts *Options) {
			opts.Now = clock.Now
			opts.Timer = timers.start
			opts.AgyModelWaitBackoff = func(int) time.Duration { return 0 }
			opts.AgyModelWaitTimeoutSeconds = &timeoutSec
			opts.AgyModelWaitRetries = &retries
			opts.AgyLogDir = logDir
			opts.environ = func() []string {
				return []string{"PATH=/usr/bin", "HOME=" + opts.Dir, "GODEBUG=http2debug=2"}
			}
		})
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemAgyStallLogCheck, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}

		id, holder := spawnAgyShardWorker(t, h, leadParent.ReplyID)
		if strings.HasPrefix(holder, "gs-") {
			t.Fatalf("bypassed worker got gs- holder %q", holder)
		}
		c := h.runner.conv(id)
		var (
			isShard        bool
			silenceEnabled bool
			boundary       time.Time
		)
		if !c.do(func() {
			isShard = c.isShardHolder()
			silenceEnabled = c.silenceTimerEnabled()
			boundary = c.modelWaitBoundary
		}) {
			t.Fatal("bypassed worker loop ended before stall state inspection")
		}
		if isShard || !silenceEnabled {
			t.Fatalf("bypassed worker state: isShard=%v silenceEnabled=%v", isShard, silenceEnabled)
		}
		writeHeaderlessWorkerLog(t, logDir, boundary)

		var shortIdx int
		timers.mu.Lock()
		for i, d := range timers.durs {
			if d == 45*time.Second {
				shortIdx = i
			}
		}
		timers.mu.Unlock()
		clock.advance(45 * time.Second)
		timers.fireTaken(t, shortIdx)

		eventually(t, "bypassed worker headerless cutoff session/cancel", func() bool {
			return len(shardHost.acpInputs(holder, "session/cancel")) == 1
		})
		ids := agyPromptIDs(h, holder)
		shardHost.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"`+ids[len(ids)-1]+`"}`)
		eventually(t, "bypassed worker headerless failure report", func() bool { return len(got.lead()) == 1 })
		if rep := closedTurn(t, h, id).LastTurn.Result; got.lead()[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.Status != TurnFailed {
			t.Fatalf("unexpected bypassed cutoff report: %+v", rep)
		}
	})
}

func TestAgyShardPerSlotWakeSerialization(t *testing.T) {
	t.Parallel()

	t.Run("same_slot_serializes_unrelated_slot_runs_in_parallel", func(t *testing.T) {
		backend, shardHost, table, acp := newDirectAgyShardFixture(t)
		workDir := wstestutil.CanonicalTempDir(t)

		slotA1Entered := make(chan struct{})
		slotA1Release := make(chan struct{})
		var releaseOnce sync.Once
		t.Cleanup(func() { releaseOnce.Do(func() { close(slotA1Release) }) })

		var enterOnce sync.Once
		acp.mu.Lock()
		acp.onMethod = func(id, method string, params json.RawMessage) (string, string, bool, bool) {
			if method != "session/new" {
				return "", "", false, false
			}
			var p struct {
				Cwd string `json:"cwd"`
			}
			_ = json.Unmarshal(params, &p)
			if strings.HasSuffix(p.Cwd, "slot-a-1") {
				enterOnce.Do(func() {
					close(slotA1Entered)
					<-slotA1Release
				})
			}
			return "", "", false, false
		}
		acp.mu.Unlock()

		dirA1 := filepath.Join(workDir, "slot-a-1")
		dirA2 := filepath.Join(workDir, "slot-a-2")
		dirB1 := filepath.Join(workDir, "slot-b-1")

		specA1 := directAgyStartSpec(t, shardHost, table, dirA1, true)
		specA1.AccountSlotID = "wake-slot-a"
		specA2 := directAgyStartSpec(t, shardHost, table, dirA2, true)
		specA2.AccountSlotID = "wake-slot-a"
		specB1 := directAgyStartSpec(t, shardHost, table, dirB1, true)
		specB1.AccountSlotID = "wake-slot-b"

		type startRes struct {
			proc Process
			err  error
		}
		resA1 := make(chan startRes, 1)
		resA2 := make(chan startRes, 1)
		resB1 := make(chan startRes, 1)

		go func() {
			p, err := backend.Start(context.Background(), specA1)
			resA1 <- startRes{proc: p, err: err}
		}()
		if r, early := wstestutil.WaitSignalOr(t, "slot-a #1 entered session/new", slotA1Entered, resA1); early {
			if r.proc != nil {
				t.Cleanup(func() { _ = r.proc.Close() })
			}
			t.Fatalf("Start completed before slot-a #1 entered session/new: proc=%v err=%v", r.proc, r.err)
		}

		// Launch slot-a #2 (must queue behind slot-a #1 before calling LaunchShard).
		go func() {
			p, err := backend.Start(context.Background(), specA2)
			resA2 <- startRes{proc: p, err: err}
		}()
		wstestutil.Wait(t, "slot-a #2 queued on slot gate", func() (bool, string) {
			agyShardGates.mu.Lock()
			entry := agyShardGates.slots["wake-slot-a"]
			refs := 0
			if entry != nil {
				refs = entry.refs
			}
			agyShardGates.mu.Unlock()
			return refs == 2, fmt.Sprintf("refs=%d", refs)
		})

		// Launch unrelated slot-b while slot-a #1 is blocked: must complete immediately!
		go func() {
			p, err := backend.Start(context.Background(), specB1)
			resB1 <- startRes{proc: p, err: err}
		}()
		wstestutil.Wait(t, "unrelated wake-slot-b completed while wake-slot-a blocked", func() (bool, string) {
			select {
			case r := <-resB1:
				if r.proc != nil {
					t.Cleanup(func() { _ = r.proc.Close() })
				}
				if r.err != nil {
					t.Fatalf("wake-slot-b Start failed: %v", r.err)
				}
				return true, "done"
			default:
				return false, "waiting"
			}
		})

		// Verify wake-slot-a still only launched #1 (slot-a #2 has not entered LaunchShard).
		var slotACount int
		for _, l := range shardHost.launches() {
			if l.key.Slot == "wake-slot-a" {
				slotACount++
			}
		}
		if slotACount != 1 {
			t.Fatalf("wake-slot-a LaunchShard count while #1 blocked = %d, want 1", slotACount)
		}

		// Release #1; both #1 and #2 finish cleanly and clean up gate entries.
		releaseOnce.Do(func() { close(slotA1Release) })
		wstestutil.Wait(t, "slot-a #1 and #2 completed", func() (bool, string) {
			select {
			case r := <-resA1:
				if r.proc != nil {
					t.Cleanup(func() { _ = r.proc.Close() })
				}
				if r.err != nil {
					t.Fatalf("slot-a #1 failed: %v", r.err)
				}
				resA1 = nil
			default:
			}
			select {
			case r := <-resA2:
				if r.proc != nil {
					t.Cleanup(func() { _ = r.proc.Close() })
				}
				if r.err != nil {
					t.Fatalf("slot-a #2 failed: %v", r.err)
				}
				resA2 = nil
			default:
			}
			return resA1 == nil && resA2 == nil, "waiting"
		})

		agyShardGates.mu.Lock()
		_, hasA := agyShardGates.slots["wake-slot-a"]
		_, hasB := agyShardGates.slots["wake-slot-b"]
		agyShardGates.mu.Unlock()
		if hasA || hasB {
			t.Fatalf("gate map entries not cleaned up: hasA=%v hasB=%v", hasA, hasB)
		}
	})

	t.Run("queued_ctx_cancel_cleans_slot_gate", func(t *testing.T) {
		backend, shardHost, table, acp := newDirectAgyShardFixture(t)
		workDir := wstestutil.CanonicalTempDir(t)

		entered := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

		var enterOnce sync.Once
		acp.mu.Lock()
		acp.onMethod = func(id, method string, params json.RawMessage) (string, string, bool, bool) {
			if method == "session/new" {
				enterOnce.Do(func() {
					close(entered)
					<-release
				})
			}
			return "", "", false, false
		}
		acp.mu.Unlock()

		spec1 := directAgyStartSpec(t, shardHost, table, workDir, true)
		spec1.AccountSlotID = "wake-slot-cancel"
		spec2 := directAgyStartSpec(t, shardHost, table, workDir, true)
		spec2.AccountSlotID = "wake-slot-cancel"

		type startRes struct {
			proc Process
			err  error
		}
		res1 := make(chan startRes, 1)
		go func() {
			p, err := backend.Start(context.Background(), spec1)
			res1 <- startRes{proc: p, err: err}
		}()
		if r, early := wstestutil.WaitSignalOr(t, "slot holder entered open", entered, res1); early {
			if r.proc != nil {
				t.Cleanup(func() { _ = r.proc.Close() })
			}
			t.Fatalf("Start completed before slot holder entered open: proc=%v err=%v", r.proc, r.err)
		}

		ctx2, cancel2 := context.WithCancel(context.Background())
		res2 := make(chan error, 1)
		go func() {
			_, err := backend.Start(ctx2, spec2)
			res2 <- err
		}()

		wstestutil.Wait(t, "queued caller incremented slot refs", func() (bool, string) {
			agyShardGates.mu.Lock()
			entry := agyShardGates.slots["wake-slot-cancel"]
			refs := 0
			if entry != nil {
				refs = entry.refs
			}
			agyShardGates.mu.Unlock()
			return refs == 2, fmt.Sprintf("refs=%d", refs)
		})

		cancel2()
		wstestutil.Wait(t, "cancelled caller returned context.Canceled", func() (bool, string) {
			select {
			case err := <-res2:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled Start err = %v, want context.Canceled", err)
				}
				return true, "cancelled"
			default:
				return false, "waiting"
			}
		})

		releaseOnce.Do(func() { close(release) })
		wstestutil.Wait(t, "first caller completed", func() (bool, string) {
			select {
			case r := <-res1:
				if r.proc != nil {
					t.Cleanup(func() { _ = r.proc.Close() })
				}
				if r.err != nil {
					t.Fatalf("first Start err = %v", r.err)
				}
				return true, "done"
			default:
				return false, "waiting"
			}
		})

		agyShardGates.mu.Lock()
		_, exists := agyShardGates.slots["wake-slot-cancel"]
		agyShardGates.mu.Unlock()
		if exists {
			t.Fatal("wake-slot-cancel gate entry remained after release and cancel")
		}
	})
}
