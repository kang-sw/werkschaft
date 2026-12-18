package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// failCollected reports every failure captured from a conversation-loop
// callback on the test goroutine.
func failCollected(t *testing.T, failures []string) {
	t.Helper()
	if len(failures) > 0 {
		t.Fatal(strings.Join(failures, "\n"))
	}
}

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
		var baselineEnabled, baselineTargetOK bool
		var baselineTargets string
		c.do(func() {
			baselineEnabled = c.pooledSummaryEnabled(nil)
			_, baselineTargetOK = c.summaryCache.targets[key]
			if !baselineTargetOK {
				baselineTargets = fmt.Sprintf("%+v", c.summaryCache.targets)
			}
		})
		var failures []string
		if !baselineEnabled {
			failures = append(failures, "baseline pooled summary disabled")
		}
		if !baselineTargetOK {
			failures = append(failures, fmt.Sprintf("baseline cache missing target %+v: %s", key, baselineTargets))
		}
		failCollected(t, failures)
		gen, bgen := compactionConfigGen.Load(), binaryGeneration.Load()
		setDisabledHarnessPolicy(t, cfg, BackendClaude)
		if compactionConfigGen.Load() <= gen || binaryGeneration.Load() <= bgen {
			t.Fatalf("policy hook did not invalidate caches: gen %d->%d binary %d->%d", gen, compactionConfigGen.Load(), bgen, binaryGeneration.Load())
		}
		var (
			cacheGenBefore, configGenBefore uint64
			targetBeforeOK                  bool
			enabledBefore                   bool
			startErrText                    string
			pendingAfterStart               bool
			cacheGenAfter, configGenAfter   uint64
			targetAfterOK                   bool
			enabledAfter                    bool
		)
		c.do(func() {
			cacheGenBefore = c.summaryCache.gen
			configGenBefore = compactionConfigGen.Load()
			_, targetBeforeOK = c.summaryCache.targets[key]
			enabledBefore = c.pooledSummaryEnabled(nil)
			if err := c.startPooledRotation(&compactRequest{}, "manual", externalRotationInput{rec: c.record(), hasDelta: true}); err != nil {
				startErrText = err.Error()
			}
			pendingAfterStart = c.summaryPending != nil
			c.refreshCompaction()
			cacheGenAfter = c.summaryCache.gen
			configGenAfter = compactionConfigGen.Load()
			_, targetAfterOK = c.summaryCache.targets[key]
			enabledAfter = c.pooledSummaryEnabled(nil)
		})
		failures = failures[:0]
		if cacheGenBefore == configGenBefore {
			failures = append(failures, "cache refreshed before refreshCompaction")
		}
		if !targetBeforeOK {
			failures = append(failures, "same-generation cache lost target before refresh")
		}
		if enabledBefore {
			failures = append(failures, "same-generation cached target allowed disabled harness")
		}
		if startErrText != "" {
			failures = append(failures, startErrText)
		}
		if pendingAfterStart {
			failures = append(failures, "disabled pooled rotation started")
		}
		if cacheGenAfter != configGenAfter {
			failures = append(failures, fmt.Sprintf("refresh left cache gen %d, want %d", cacheGenAfter, configGenAfter))
		}
		if targetAfterOK {
			failures = append(failures, fmt.Sprintf("refresh retained disabled target %+v", key))
		}
		if enabledAfter {
			failures = append(failures, "refreshed disabled target enabled pooled summary")
		}
		failCollected(t, failures)
		pool.mu.Lock()
		disabledCalls := len(pool.requests)
		pool.mu.Unlock()
		if disabledCalls != 0 {
			t.Fatalf("disabled pooled summary called pool %d times", disabledCalls)
		}

		clearDisabledHarnessPolicy(t, cfg)
		var restoredEnabled bool
		c.do(func() {
			c.refreshCompaction()
			restoredEnabled = c.pooledSummaryEnabled(nil)
		})
		if !restoredEnabled {
			t.Fatal("re-enable did not restore pooled summary")
		}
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
		var baselineSpec AcquireSpec
		var baselineOK, baselineEnabled bool
		c.do(func() {
			baselineSpec, baselineOK = c.summaryCache.targets[key]
			baselineEnabled = c.pooledSummaryEnabled(nil)
		})
		var failures []string
		if !baselineOK || baselineSpec.Harness != BackendCodex {
			failures = append(failures, fmt.Sprintf("baseline cross-harness target = %+v, ok=%v", baselineSpec, baselineOK))
		}
		if !baselineEnabled {
			failures = append(failures, "baseline routed pooled summary disabled")
		}
		failCollected(t, failures)
		setDisabledHarnessPolicy(t, cfg, BackendCodex)
		var (
			cachedSpec        AcquireSpec
			cachedOK          bool
			cachedEnabled     bool
			startErrText      string
			pendingAfterStart bool
			afterRefreshOK    bool
		)
		c.do(func() {
			cachedSpec, cachedOK = c.summaryCache.targets[key]
			cachedEnabled = c.pooledSummaryEnabled(nil)
			if err := c.startPooledRotation(&compactRequest{}, "manual", externalRotationInput{rec: c.record(), hasDelta: true}); err != nil {
				startErrText = err.Error()
			}
			pendingAfterStart = c.summaryPending != nil
			c.refreshCompaction()
			_, afterRefreshOK = c.summaryCache.targets[key]
		})
		failures = failures[:0]
		if !cachedOK || cachedSpec.Harness != BackendCodex {
			failures = append(failures, fmt.Sprintf("same-generation cached target changed: %+v, ok=%v", cachedSpec, cachedOK))
		}
		if cachedEnabled {
			failures = append(failures, "cached disabled codex target allowed pooled summary")
		}
		if startErrText != "" {
			failures = append(failures, startErrText)
		}
		if pendingAfterStart {
			failures = append(failures, "disabled routed pooled rotation started")
		}
		if afterRefreshOK {
			failures = append(failures, "refresh rerouted disabled codex target instead of dropping it")
		}
		failCollected(t, failures)
		pool.mu.Lock()
		disabledCalls := len(pool.requests)
		pool.mu.Unlock()
		if disabledCalls != 0 {
			t.Fatalf("disabled routed summary called pool %d times", disabledCalls)
		}
		clearDisabledHarnessPolicy(t, cfg)
		var restoredSpec AcquireSpec
		var restoredOK, restoredEnabled bool
		c.do(func() {
			c.refreshCompaction()
			restoredSpec, restoredOK = c.summaryCache.targets[key]
			restoredEnabled = c.pooledSummaryEnabled(nil)
		})
		failures = failures[:0]
		if !restoredOK || restoredSpec.Harness != BackendCodex {
			failures = append(failures, fmt.Sprintf("restored routed target = %+v, ok=%v", restoredSpec, restoredOK))
		}
		if !restoredEnabled {
			failures = append(failures, "restored routed pooled summary disabled")
		}
		failCollected(t, failures)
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
