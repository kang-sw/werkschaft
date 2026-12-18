package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// TestDisabledHarnessFallbackQuotaHopAlternates proves quota-hop alternate tier
// guidance skips a disabled harness while retaining enabled alternatives, then
// restores the skipped harness on re-enable.
func TestDisabledHarnessFallbackQuotaHopAlternates(t *testing.T) {
	env := newHopTestEnv(t, true, nil)
	cfg := env.h.config.Config
	env.h.runner.opts.Backends[BackendCodex] = BackendRegistration{
		Backend: env.h.backend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendCodex),
	}
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, "small", "", "codex-small", BackendCodex, "low"); err != nil {
		t.Fatal(err)
	}
	child := Record{Backend: BackendClaude, Root: env.h.root}
	route := exhaustRoute{ref: ParentRef{ReplyID: "ext-lead"}}
	alternates := func() []string { return env.h.runner.alternateTiers(child, route) }
	has := func(alts []string, want string) bool {
		for _, alt := range alts {
			if alt == want {
				return true
			}
		}
		return false
	}

	baseline := alternates()
	if !has(baseline, "werk.small") || !has(baseline, "codex.small") {
		t.Fatalf("baseline alternates = %v, want werk and codex", baseline)
	}
	setDisabledHarnessPolicy(t, cfg, BackendWerk)
	withoutWerk := alternates()
	if has(withoutWerk, "werk.small") || !has(withoutWerk, "codex.small") {
		t.Fatalf("alternates with werk disabled = %v, want codex only", withoutWerk)
	}
	setDisabledHarnessPolicy(t, cfg, "werk,codex")
	if got := alternates(); len(got) != 0 {
		t.Fatalf("alternates with all alternatives disabled = %v, want none", got)
	}
	clearDisabledHarnessPolicy(t, cfg)
	restored := alternates()
	if !reflect.DeepEqual(restored, baseline) {
		t.Fatalf("restored alternates = %v, want %v", restored, baseline)
	}
}

// TestDisabledHarnessFallbackEphemeralPoolExecute covers cold refusal, warm
// slot refusal without relaunch, call-log attribution, and re-enable
// restoration for EphemeralPool.Execute.
func TestDisabledHarnessFallbackEphemeralPoolExecute(t *testing.T) {
	t.Run("warm-slot-refused-and-restored", func(t *testing.T) {
		cfg := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
		backend := &fakeEphemeralBackend{}
		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends:    map[string]Backend{BackendClaude: backend},
			Config:      cfg,
			ScratchRoot: t.TempDir(), SweepInterval: -1,
		})
		t.Cleanup(func() { _ = pool.Close() })
		spec := AcquireSpec{Harness: BackendClaude, Model: "haiku", Effort: "low", Mode: BoundedRotation}

		reply, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "warm"})
		if err != nil || reply != "p1:warm" || backend.startCount() != 1 || pool.SlotCount() != 1 {
			t.Fatalf("warm baseline = (%q, %v), starts=%d slots=%d", reply, err, backend.startCount(), pool.SlotCount())
		}
		setDisabledHarnessPolicy(t, cfg, BackendClaude)
		reply, err = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "blocked"})
		disabledHarnessRefused(t, err, BackendClaude)
		if !errors.Is(err, ErrEphemeralStartFailed) {
			t.Fatalf("disabled pool error %v does not match ErrEphemeralStartFailed", err)
		}
		if reply != "" || backend.startCount() != 1 || pool.SlotCount() != 0 {
			t.Fatalf("disabled warm call reply=%q starts=%d slots=%d, want no launch and eviction", reply, backend.startCount(), pool.SlotCount())
		}
		backend.mu.Lock()
		warmClosed := len(backend.procs) == 1 && func() bool {
			backend.procs[0].mu.Lock()
			defer backend.procs[0].mu.Unlock()
			return backend.procs[0].closed
		}()
		backend.mu.Unlock()
		if !warmClosed {
			t.Fatal("disabled warm slot process was not closed")
		}
		var disabledCalls int
		for _, call := range pool.CallLog().List("").Calls {
			if call.ErrorCode != nil && *call.ErrorCode == EphemeralErrDisabledHarness {
				disabledCalls++
				if call.Status != EphemeralStatusFailed || call.Harness != BackendClaude {
					t.Fatalf("disabled call log = %+v", call)
				}
			}
		}
		if disabledCalls != 1 {
			t.Fatalf("disabled call-log entries = %d, want 1", disabledCalls)
		}

		clearDisabledHarnessPolicy(t, cfg)
		reply, err = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "restored"})
		if err != nil || reply != "p2:restored" || backend.startCount() != 2 || pool.SlotCount() != 1 {
			t.Fatalf("restored call = (%q, %v), starts=%d slots=%d", reply, err, backend.startCount(), pool.SlotCount())
		}
	})

	t.Run("cold-refusal-no-launch", func(t *testing.T) {
		cfg := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
		backend := &fakeEphemeralBackend{}
		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends:    map[string]Backend{BackendCodex: backend},
			Config:      cfg,
			ScratchRoot: t.TempDir(), SweepInterval: -1,
		})
		t.Cleanup(func() { _ = pool.Close() })
		setDisabledHarnessPolicy(t, cfg, BackendCodex)
		spec := AcquireSpec{Harness: BackendCodex, Model: "o3", Effort: "low", Mode: PureOneShot}
		reply, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "blocked"})
		disabledHarnessRefused(t, err, BackendCodex)
		if reply != "" || backend.startCount() != 0 || pool.SlotCount() != 0 {
			t.Fatalf("disabled cold call reply=%q starts=%d slots=%d", reply, backend.startCount(), pool.SlotCount())
		}
		clearDisabledHarnessPolicy(t, cfg)
		reply, err = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "restored"})
		if err != nil || reply != "p1:restored" || backend.startCount() != 1 {
			t.Fatalf("restored cold call = (%q, %v), starts=%d", reply, err, backend.startCount())
		}
	})
}

// TestDisabledHarnessFallbackWebResearch covers automatic skip to enabled
// fallback candidates and explicit-route refusal, with re-enable restoration.
func TestDisabledHarnessFallbackWebResearch(t *testing.T) {
	h, caller := webResearchRoutingHarness(t)
	cfg := h.config.Config
	caller.RootLeadHarness = BackendClaude
	ref := AgentPlaybookRef{Stem: WebResearchPlaybookStem}

	got, err := h.runner.ResolveWebResearchTarget(caller, "", ref)
	if err != nil || got.Harness != BackendClaude {
		t.Fatalf("baseline automatic web research = %+v, %v", got, err)
	}
	setDisabledHarnessPolicy(t, cfg, BackendClaude)
	got, err = h.runner.ResolveWebResearchTarget(caller, "", ref)
	if err != nil || got.Harness != BackendCodex {
		t.Fatalf("automatic web research with claude disabled = %+v, %v, want codex", got, err)
	}
	setDisabledHarnessPolicy(t, cfg, "claude,codex")
	got, err = h.runner.ResolveWebResearchTarget(caller, "", ref)
	if err != nil || got.Harness != BackendAgy {
		t.Fatalf("automatic web research with claude,codex disabled = %+v, %v, want agy", got, err)
	}
	clearDisabledHarnessPolicy(t, cfg)
	got, err = h.runner.ResolveWebResearchTarget(caller, "", ref)
	if err != nil || got.Harness != BackendClaude {
		t.Fatalf("restored automatic web research = %+v, %v, want claude", got, err)
	}

	setTierRouting(t, cfg, `{"nodes":{"playbook-web-research":{"small":"claude.small"}}}`)
	setDisabledHarnessPolicy(t, cfg, BackendClaude)
	_, err = h.runner.ResolveWebResearchTarget(caller, WebResearchTierRole+":small", ref)
	disabledHarnessRefused(t, err, BackendClaude)
	clearDisabledHarnessPolicy(t, cfg)
	got, err = h.runner.ResolveWebResearchTarget(caller, WebResearchTierRole+":small", ref)
	if err != nil || got.Harness != BackendClaude {
		t.Fatalf("restored explicit web research route = %+v, %v, want claude", got, err)
	}
}

// TestDisabledHarnessFallbackWhiteboardAndSidecar covers whiteboard audit
// refusal, hosted audit delivery refusal, and sidecar route refusal while the
// stored binding/route remains intact and restores on re-enable.
func TestDisabledHarnessFallbackWhiteboardAndSidecar(t *testing.T) {
	t.Run("whiteboard-audit-refusal-and-restore", func(t *testing.T) {
		env := newHopTestEnv(t, false, nil)
		pool := newFakeSupervisorPool()
		pool.script("claude-small", supervisorPoolReply{text: `{"summary":"ready"}`})
		pool.script("claude-small", supervisorPoolReply{text: `{"summary":"again"}`})
		schema := json.RawMessage(`{"type":"object"}`)
		got, err := env.h.runner.RunWhiteboardAudit(context.Background(), pool, env.h.root,
			"audit-session", BackendClaude, "snapshot", "system", schema)
		if err != nil || got != `{"summary":"ready"}` || len(pool.requests()) != 1 {
			t.Fatalf("baseline audit = (%q, %v), calls=%d", got, err, len(pool.requests()))
		}
		setDisabledHarnessPolicy(t, env.h.config.Config, BackendClaude)
		_, err = env.h.runner.RunWhiteboardAudit(context.Background(), pool, env.h.root,
			"audit-session", BackendClaude, "snapshot", "system", schema)
		disabledHarnessRefused(t, err, BackendClaude)
		if len(pool.requests()) != 1 {
			t.Fatalf("disabled audit launched pool: calls=%d", len(pool.requests()))
		}
		clearDisabledHarnessPolicy(t, env.h.config.Config)
		got, err = env.h.runner.RunWhiteboardAudit(context.Background(), pool, env.h.root,
			"audit-session", BackendClaude, "snapshot", "system", schema)
		if err != nil || got != `{"summary":"again"}` || len(pool.requests()) != 2 {
			t.Fatalf("restored audit = (%q, %v), calls=%d", got, err, len(pool.requests()))
		}
	})

	t.Run("deliver-hosted-audit-refusal-and-restore", func(t *testing.T) {
		env := newHopTestEnv(t, false, nil)
		parent, proc, token := env.spawnDirectWorker(t, extLead, BackendClaude, "audit-parent", "medium")
		env.spawnNestedChild(t, token, "claude.small", "audit-child", "work")
		env.endTurn(proc)
		const text = "Whiteboard audit: refresh the stale decision."
		setDisabledHarnessPolicy(t, env.h.config.Config, BackendClaude)
		startsBefore := env.h.backend.startCount()
		err := env.h.runner.DeliverWhiteboardAudit(parent.ID, text)
		disabledHarnessRefused(t, err, BackendClaude)
		if startsAfter := env.h.backend.startCount(); startsAfter != startsBefore {
			t.Fatalf("disabled audit delivery started a process: %d -> %d", startsBefore, startsAfter)
		}
		clearDisabledHarnessPolicy(t, env.h.config.Config)
		if err := env.h.runner.DeliverWhiteboardAudit(parent.ID, text); err != nil {
			t.Fatal(err)
		}
		if got := proc.nextSent(t); !strings.Contains(got, text) {
			t.Fatalf("restored hosted delivery = %q", got)
		}
	})

	t.Run("sidecar-route-refusal-retains-binding", func(t *testing.T) {
		h := routingHarness(t)
		cfg := h.config.Config
		caller := h.leadCaller()
		caller.VerifiedBackend = BackendClaude
		workerProfile := h.runner.opts.Backends[BackendClaude].WorkerProfile
		rec := Record{
			Backend: BackendClaude, Profile: workerProfile, Root: h.root,
			Tier: "small", Model: "claude-small", Effort: "high",
			RootLeadHarness: BackendClaude, SpawnerBackend: BackendClaude,
		}
		resolveSmall := func(fn func(string) (string, error)) error { _, err := fn("small"); return err }

		target, err := h.runner.boardSidecarTarget(caller, rec, resolveSmall)
		if err != nil || target != nil {
			t.Fatalf("baseline unchanged sidecar route = %+v, %v", target, err)
		}
		setDisabledHarnessPolicy(t, cfg, BackendClaude)
		target, err = h.runner.boardSidecarTarget(caller, rec, resolveSmall)
		disabledHarnessRefused(t, err, BackendClaude)
		if target != nil || !reflect.DeepEqual(rec, Record{
			Backend: BackendClaude, Profile: workerProfile, Root: h.root,
			Tier: "small", Model: "claude-small", Effort: "high",
			RootLeadHarness: BackendClaude, SpawnerBackend: BackendClaude,
		}) {
			t.Fatalf("disabled sidecar route mutated binding: target=%+v rec=%+v", target, rec)
		}
		clearDisabledHarnessPolicy(t, cfg)
		target, err = h.runner.boardSidecarTarget(caller, rec, resolveSmall)
		if err != nil || target != nil {
			t.Fatalf("restored unchanged sidecar route = %+v, %v, want retained binding", target, err)
		}

		resolveCodex := func(fn func(string) (string, error)) error { _, err := fn("codex.small"); return err }
		target, err = h.runner.boardSidecarTarget(caller, rec, resolveCodex)
		if err != nil || target == nil || target.backend != BackendCodex {
			t.Fatalf("baseline codex sidecar route = %+v, %v", target, err)
		}
		setDisabledHarnessPolicy(t, cfg, BackendCodex)
		target, err = h.runner.boardSidecarTarget(caller, rec, resolveCodex)
		disabledHarnessRefused(t, err, BackendCodex)
		if target != nil {
			t.Fatalf("disabled codex sidecar returned target %+v", target)
		}
		clearDisabledHarnessPolicy(t, cfg)
		target, err = h.runner.boardSidecarTarget(caller, rec, resolveCodex)
		if err != nil || target == nil || target.backend != BackendCodex {
			t.Fatalf("restored codex sidecar route = %+v, %v", target, err)
		}
	})
}
