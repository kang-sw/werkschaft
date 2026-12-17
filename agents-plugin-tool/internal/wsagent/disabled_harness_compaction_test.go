package wsagent

import (
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// TestDisabledHarnessCompactionPooledSameGenerationAndHook proves pooled
// compaction refuses a disabled target at the same cached generation, the
// scalar-write hook advances generation/cache invalidation, refresh drops the
// disabled target, and re-enable restores the automatic pooled selection.
func TestDisabledHarnessCompactionPooledSameGenerationAndHook(t *testing.T) {
	t.Run("same-generation-refusal-and-restore", func(t *testing.T) {
		pool := newControlledSummaryPool()
		r, b, id, c := pooledTestRunner(t, pool)
		cfg := r.opts.Config
		key := summaryTargetKey{BackendClaude, summaryTierCeiling(c.record().Tier)}
		c.do(func() {
			if !c.pooledSummaryEnabled(nil) {
				t.Fatal("baseline pooled summary disabled")
			}
			if _, ok := c.summaryCache.targets[key]; !ok {
				t.Fatalf("baseline cache missing target %+v: %+v", key, c.summaryCache.targets)
			}
		})
		gen, bgen := compactionConfigGen.Load(), binaryGeneration.Load()
		setDisabledHarnessPolicy(t, cfg, BackendClaude)
		if compactionConfigGen.Load() <= gen || binaryGeneration.Load() <= bgen {
			t.Fatalf("policy hook did not invalidate caches: gen %d->%d binary %d->%d", gen, compactionConfigGen.Load(), bgen, binaryGeneration.Load())
		}
		c.do(func() {
			if c.summaryCache.gen == compactionConfigGen.Load() {
				t.Fatal("cache refreshed before refreshCompaction")
			}
			if _, ok := c.summaryCache.targets[key]; !ok {
				t.Fatal("same-generation cache lost target before refresh")
			}
			if c.pooledSummaryEnabled(nil) {
				t.Fatal("same-generation cached target allowed disabled harness")
			}
			if err := c.startPooledRotation(&compactRequest{}, "manual", externalRotationInput{rec: c.record(), hasDelta: true}); err != nil {
				t.Fatal(err)
			}
			if c.summaryPending != nil {
				t.Fatal("disabled pooled rotation started")
			}
			c.refreshCompaction()
			if c.summaryCache.gen != compactionConfigGen.Load() {
				t.Fatalf("refresh left cache gen %d, want %d", c.summaryCache.gen, compactionConfigGen.Load())
			}
			if _, ok := c.summaryCache.targets[key]; ok {
				t.Fatalf("refresh retained disabled target %+v", key)
			}
			if c.pooledSummaryEnabled(nil) {
				t.Fatal("refreshed disabled target enabled pooled summary")
			}
		})
		pool.mu.Lock()
		disabledCalls := len(pool.requests)
		pool.mu.Unlock()
		if disabledCalls != 0 {
			t.Fatalf("disabled pooled summary called pool %d times", disabledCalls)
		}

		clearDisabledHarnessPolicy(t, cfg)
		c.do(func() {
			c.refreshCompaction()
			if !c.pooledSummaryEnabled(nil) {
				t.Fatal("re-enable did not restore pooled summary")
			}
		})
		if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
			t.Fatal(res)
		}
		req := awaitSummaryRequest(t, pool)
		if req.Acquire.Harness != BackendClaude {
			t.Fatalf("restored summary harness = %q, want claude", req.Acquire.Harness)
		}
		close(pool.release)
		waitWSCompact(t, "restored pooled cut", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2
		})
		_ = id
	})

	t.Run("explicit-routed-target-disabled-no-reroute", func(t *testing.T) {
		pool := newControlledSummaryPool()
		codexBackend := &wsCompactBackend{}
		r, b, id, c := pooledTestRunnerWith(t, pool, func(o *Options) {
			o.Backends[BackendCodex] = BackendRegistration{
				Backend: codexBackend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendCodex),
			}
			for _, size := range []string{"small", "medium"} {
				if _, err := wsconfig.SetGlobalAgentsTierForHarness(o.Config, size, "", "codex-"+size, BackendCodex, "low"); err != nil {
					t.Fatal(err)
				}
			}
			resolver := wsconfig.NewResolver(o.Config, nil, nil, nil)
			if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"compaction-summary":{"*":"codex.large"}}}`), wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
		}, nil)
		cfg := r.opts.Config
		key := summaryTargetKey{BackendClaude, summaryTierCeiling(c.record().Tier)}
		c.do(func() {
			if spec, ok := c.summaryCache.targets[key]; !ok || spec.Harness != BackendCodex {
				t.Fatalf("baseline cross-harness target = %+v, ok=%v", spec, ok)
			}
			if !c.pooledSummaryEnabled(nil) {
				t.Fatal("baseline routed pooled summary disabled")
			}
		})
		setDisabledHarnessPolicy(t, cfg, BackendCodex)
		c.do(func() {
			if spec, ok := c.summaryCache.targets[key]; !ok || spec.Harness != BackendCodex {
				t.Fatalf("same-generation cached target changed: %+v, ok=%v", spec, ok)
			}
			if c.pooledSummaryEnabled(nil) {
				t.Fatal("cached disabled codex target allowed pooled summary")
			}
			if err := c.startPooledRotation(&compactRequest{}, "manual", externalRotationInput{rec: c.record(), hasDelta: true}); err != nil {
				t.Fatal(err)
			}
			if c.summaryPending != nil {
				t.Fatal("disabled routed pooled rotation started")
			}
			c.refreshCompaction()
			if _, ok := c.summaryCache.targets[key]; ok {
				t.Fatal("refresh rerouted disabled codex target instead of dropping it")
			}
		})
		pool.mu.Lock()
		disabledCalls := len(pool.requests)
		pool.mu.Unlock()
		if disabledCalls != 0 {
			t.Fatalf("disabled routed summary called pool %d times", disabledCalls)
		}
		clearDisabledHarnessPolicy(t, cfg)
		c.do(func() {
			c.refreshCompaction()
			if spec, ok := c.summaryCache.targets[key]; !ok || spec.Harness != BackendCodex {
				t.Fatalf("restored routed target = %+v, ok=%v", spec, ok)
			}
			if !c.pooledSummaryEnabled(nil) {
				t.Fatal("restored routed pooled summary disabled")
			}
		})
		if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
			t.Fatal(res)
		}
		req := awaitSummaryRequest(t, pool)
		if req.Acquire.Harness != BackendCodex {
			t.Fatalf("restored routed summary harness = %q, want codex", req.Acquire.Harness)
		}
		close(pool.release)
		waitWSCompact(t, "restored routed pooled cut", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2
		})
		_ = id
	})
}
