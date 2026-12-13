package wsagent

import (
	"math"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The existing backend records Send and RunCommand separately, so assertions
// distinguish prose input from native /compact and process replacement.
func newNativeFallbackLead(t *testing.T) (*Runner, *wsCompactBackend, *conv, *wsCompactProc) {
	t.Helper()
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
	resolver := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := resolver.Set("compaction.lead_hard."+BackendClaude, "250k", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set(wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	if _, err := r.Send(id, "한국어 작업을 계속하세요"); err != nil {
		t.Fatal(err)
	}
	c := r.conv(id)
	wstestutil.Wait(t, "initial work accepted", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no process"
		}
		sends, _ := p.sent()
		var running bool
		c.do(func() { running = c.turn })
		return len(sends) == 1 && running, "waiting for work turn"
	})
	return r, b, c, b.latest()
}

func endNativeFallbackTurn(c *conv, tokens int64) {
	c.do(func() {
		c.handle(hardUsage(tokens, 1_000_000))
		c.handle(Event{TurnEnd: true})
	})
}

func TestNativeFallbackThresholdPoint(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		hard    wsconfig.Threshold
		window  float64
		percent int
		want    float64
	}{
		{"zero_initialized_percent", wsconfig.Threshold{Tokens: 250_000}, 1_000_000, 0, 300_000},
		{"invalid_cached_percent", wsconfig.Threshold{Tokens: 250_000}, 1_000_000, 99, 300_000},
		{"custom", wsconfig.Threshold{Tokens: 250_000}, 1_000_000, 135, 337_500},
		{"minimum", wsconfig.Threshold{Tokens: 250_000}, 1_000_000, 100, 250_000},
		{"percent_wins", wsconfig.Threshold{Percent: 20, Tokens: 250_000}, 1_000_000, 120, 240_000},
		{"disabled", wsconfig.Threshold{}, 1_000_000, 120, math.Inf(1)},
		{"missing_window", wsconfig.Threshold{Tokens: 250_000}, 0, 120, 300_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &conv{compactHard: tc.hard, compactNativeFallbackPercent: tc.percent}
			if got := c.nativeFallbackPoint(tc.window); got != tc.want {
				t.Fatalf("nativeFallbackPoint = %v, want %v", got, tc.want)
			}
			c.compactWindow, c.compactTokens = tc.window, tc.want
			if c.aboveNativeFallback() {
				t.Fatal("stale usage crossed fallback")
			}
			if math.IsInf(tc.want, 0) {
				c.compactTokens = 1_000_000
				c.compactUsageFresh = true
				if c.aboveNativeFallback() {
					t.Fatal("disabled hard point crossed fallback")
				}
				return
			}
			c.compactUsageFresh = true
			c.compactTokens--
			if c.aboveNativeFallback() {
				t.Fatal("crossed below native fallback point")
			}
			c.compactTokens++
			if !c.aboveNativeFallback() {
				t.Fatal("equality did not cross native fallback point")
			}
		})
	}
}

// A ws-managed lead crossing hard at a natural turn end rotates through the
// separate summarizer; the old holder receives no self-summary prompt.
func TestLeadHardCapRotatesWithoutSelfSummaryPrompt(t *testing.T) {
	_, b, c, p := newNativeFallbackLead(t)
	endNativeFallbackTurn(c, 260_000)
	wstestutil.Wait(t, "lead rotated to a fresh holder", func() (bool, string) {
		next := b.latest()
		return next != nil && next != p, "waiting for replacement process"
	})
	if sends, cmds := p.sent(); len(sends) != 1 || len(cmds) != 0 {
		t.Fatalf("old holder inputs after hard crossing: sends=%q cmds=%q", sends, cmds)
	}
}

func TestNativeFallbackForcedAtCeilingRotatesDirectly(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	setCompactionTestHardThreshold(t, h, "250k")
	id, holder := h.runLead("work")
	c := h.runner.conv(id)
	c.do(func() {
		// Other parallel fixtures notify this same process-wide generation.
		// Reloading must retain this fixture's configured threshold.
		NotifyCompactionConfigChanged()
		c.handle(hardUsage(300_000, 1_000_000))
	})
	bt := newBatchTracker("t")
	toolBoundary(c, &bt, "at-ceiling", 1)
	c.do(func() {
		if !c.compactHardInterrupt {
			t.Error("fallback ceiling did not interrupt")
		}
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
	})
	eventually(t, "ceiling rotated the lead directly", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder
	})
	if countCompactInputs(h.userInputs(holder)) != 0 {
		t.Fatalf("ceiling unexpectedly dispatched native /compact: %q", h.userInputs(holder))
	}
	next := h.holder(id)
	eventually(t, "rotation resumed lead", func() bool {
		in := h.userInputs(next)
		return len(in) != 0 && strings.Contains(in[0], "Continue the work that was pending.")
	})
}

func TestNativeFallbackWorkerRotatesAtHard(t *testing.T) {
	h, id, holder := wsWorkerHarness(t)
	c := h.runner.conv(id)
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 250_000}
		c.handle(hardUsage(262_500, 1_000_000))
		c.handle(Event{TurnEnd: true})
	})
	eventually(t, "worker rotates directly at 105% of hard", func() bool {
		next := h.holder(id)
		return next != "" && next != holder
	})
	if countCompactInputs(h.userInputs(holder)) != 0 {
		t.Fatalf("worker used native /compact instead of direct rotation: %q", h.userInputs(holder))
	}
}

func TestNativeFallbackInvalidConfigUsesDefault(t *testing.T) {
	r, _, c, _ := newNativeFallbackLead(t)
	resolver := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	// Resolver.Set stores string overrides; parsing belongs to the reader.
	if err := resolver.Set(wsconfig.ItemCompactionNativeFallbackPercent, "99", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	c.do(func() {
		c.refreshCompaction()
		if c.compactNativeFallbackPercent != wsconfig.DefaultCompactionNativeFallbackPercent {
			t.Errorf("invalid fallback = %d", c.compactNativeFallbackPercent)
		}
	})
}
