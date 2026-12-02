package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestPooledSummaryCeiling(t *testing.T) {
	for _, tc := range []struct{ tier, want string }{
		{"", ""}, {"  ", ""}, {"medium", "medium"}, {"invalid", "small"}, {"large", "large"},
	} {
		if got := summaryTierCeiling(tc.tier); got != tc.want {
			t.Errorf("%q: %q want %q", tc.tier, got, tc.want)
		}
	}
	for _, tc := range []struct {
		route                wsconfig.TierResolution
		ceiling, size, model string
	}{
		{wsconfig.TierResolution{Harness: "codex", Bundle: "premium", Model: "uncapped-model"}, "small", "small", ""},
		{wsconfig.TierResolution{Harness: "codex", Size: "large"}, "small", "small", ""},
		{wsconfig.TierResolution{Harness: "codex", Size: "small"}, "large", "small", ""},
		{wsconfig.TierResolution{Harness: "codex", Size: "medium"}, "", "medium", ""},
	} {
		got := capSummaryRoute(tc.route, tc.ceiling)
		if got.Harness != "codex" || got.Size != tc.size {
			t.Errorf("cap %+v/%s = %+v", tc.route, tc.ceiling, got)
		}
	}
}

func TestPooledSummaryParseBoundedPaths(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"current_work": strings.Repeat("작업", 2000), "reread": []string{"known.md", "new.md", "known.md"}})
	got := parsePooledSummary(string(raw), []string{"known.md"})
	if got == nil || !reflect.DeepEqual(got.Paths, []string{"known.md"}) || len(got.Prose[3]) > wscompact.ProseFieldBytes {
		t.Fatalf("summary=%+v", got)
	}
	for _, raw := range []string{"{", "null", "{}", strings.Repeat("x", wscompact.MaxSummaryBytes+1), `{"reread":["new.md"]}`} {
		if got := parsePooledSummary(raw, nil); got != nil {
			t.Fatalf("%q unexpectedly accepted: %+v", raw[:min(30, len(raw))], got)
		}
	}
}

func TestPooledSummaryFutureChain(t *testing.T) {
	first := &pendingRotation{done: make(chan struct{}), cancel: func() {}}
	second := &pendingRotation{done: make(chan struct{}), cancel: func() {}}
	called := 0
	afterRotation(first, func(err error) error { called++; return second })
	afterRotation(first, func(err error) error { called++; return err })
	first.finish(nil, true)
	if called != 1 {
		t.Fatalf("called=%d", called)
	}
	second.finish(nil, true)
	if err := awaitRotation(first); err != nil || called != 2 {
		t.Fatalf("err=%v called=%d", err, called)
	}
	p := &pendingRotation{done: make(chan struct{}), cancel: func() {}, after: []func(error) error{func(error) error { t.Error("aborted delivery"); return nil }}}
	p.abortRotation()
	if err := awaitRotation(p); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPooledSummaryFormattingReadsNoFiles(t *testing.T) {
	r := NewRunner(Options{})
	r.SetCompactionSummary(CompactionSummaryWiring{State: func(string) string { return `{"agenda":{"work":"loaded"},"todos":[]}` }})
	c := &conv{r: r}
	in := externalRotationInput{summary: emptyWorkerSummary()}
	before := wsstate.FileIOCounters()
	for range 100 {
		prompt := c.summaryPrompt(in)
		if !strings.Contains(prompt, "loaded") {
			t.Fatal(prompt)
		}
		parsePooledSummary(`{"current_work":"ready"}`, nil)
	}
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("format/parse added operations: before=%+v after=%+v", before, after)
	}
	t.Log("100 loaded prompt/response projections: zero incremental counted file operations")
	if compactionSummaryTimeout != 60*time.Second {
		t.Fatal(compactionSummaryTimeout)
	}
}

func TestPooledSummaryCachedRoutes(t *testing.T) {
	for _, tc := range []struct{ name, route, tier, model string }{
		{"tierless-default", "", "", "summary-medium"},
		{"invalid-ceiling", "", "invalid", "summary-small"},
		{"cross-harness", `{"nodes":{"compaction-summary":{"*":"codex.large"}}}`, "small", "summary-small"},
		{"alias-ceiling", `{"nodes":{"compaction-summary":{"*":"summary-hop:*"},"summary-hop":{"*":"codex.large"}}}`, "small", "summary-small"},
		{"bundle-ceiling", `{"nodes":{"compaction-summary":{"*":"premium"}},"bundles":{"premium":{"harness":"codex","model":"bundle-model","effort":"high"}}}`, "small", "summary-small"},
		{"tierless-bundle", `{"nodes":{"compaction-summary":{"*":"premium"}},"bundles":{"premium":{"harness":"codex","model":"bundle-model","effort":"high"}}}`, "", "bundle-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			pool := newControlledSummaryPool()
			installPooledSummary(t, env.runner, pool)
			for _, h := range []string{BackendClaude, BackendCodex} {
				for _, size := range []string{"small", "medium", "large"} {
					if _, err := wsconfig.SetGlobalAgentsTierForHarness(env.runner.opts.Config, size, "", "summary-"+size, h, "low"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.route != "" {
				setTierRouting(t, env.runner.opts.Config, tc.route)
			}
			st := env.createLead(BackendClaude, LeadOptions{})
			env.sendAndSettle(st.ID, "load route cache", env.claude, "route-session")
			c := env.runner.conv(st.ID)
			var spec AcquireSpec
			var found bool
			c.do(func() {
				spec, found = c.summaryCache.targets[summaryTargetKey{BackendClaude, summaryTierCeiling(tc.tier)}]
			})
			if !found || spec.Model != tc.model {
				t.Fatalf("cached spec=%+v found=%v", spec, found)
			}
			if tc.route != "" && spec.Harness != BackendCodex {
				t.Fatal(spec)
			}
		})
	}
}

// Existing ring/state loading and holder lifecycle are outside this delta.
// Hold the loop until the fake pool responds, so no replacement can add I/O.
func TestPooledSummaryActionIODelta(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprintf("timeout=%v", timeout), func(t *testing.T) {
			pool := newControlledSummaryPool()
			if timeout {
				pool.err = context.DeadlineExceeded
			}
			_, _, _, c := pooledTestRunner(t, pool)
			var before, after map[string]int64
			c.do(func() {
				in := externalRotationInput{rec: c.record(), summary: emptyWorkerSummary()}
				before = wsstate.FileIOCounters()
				err := c.startPooledRotation(&compactRequest{lead: emptyWorkerSummary()}, "manual", in)
				if rotationPending(err) == nil {
					t.Errorf("did not start: %v", err)
					return
				}
				awaitSummaryRequest(t, pool)
				close(pool.release)
				after = wsstate.FileIOCounters()
				c.cancelSummaryRotation()
				c.compactCommand = false
			})
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("summary setup/pool handoff added operations: before=%+v after=%+v", before, after)
			}
			t.Log("summary action setup and pool handoff: zero additional counted file operations; existing rotation and pool lifecycle excluded")
		})
	}
}
