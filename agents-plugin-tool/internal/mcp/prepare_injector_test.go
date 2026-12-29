package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestPrepareFallbackExactCanonicalNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"memo.edit", true}, {"\t(memo.edit),\n", true}, {"Use `memo.edit`.", true},
		{"memo.edit!", true}, {"memo.edit...", true}, {"memo.edit;memo.list", true},
		{"memo.editor", false}, {"xmemo.edit", false}, {"memo.edit_extra", false},
		{"memo.edit-more", false}, {"memo.edit.child", false}, {"x.memo.edit", false},
		{"memo_edit", false}, {"MEMO.EDIT", false}, {"memo. edit", false},
		{"ws/memo.edit", false}, {"/memo.edit/path", false}, {"memo.edit/child", false},
		{"émemo.edit", false}, {"memo.edit한글", false},
	} {
		p := prepareTestPalette(0, 0)
		p.setTool("memo.edit", "signature")
		p.setTool("memo.editor", "other signature")
		for _, inStep := range []bool{false, true} {
			intent, step := tc.text, ""
			if inStep {
				intent, step = "Continue inspection", tc.text
			}
			out := deterministicPrepareSelection(intent, step, p, prepareKeywordMatch{})
			if got := slices.Contains(out.UnlockTools, "memo.edit"); got != tc.want {
				t.Errorf("%q (step=%t): exact canonical match=%t want=%t", tc.text, inStep, got, tc.want)
			}
		}
	}
}

func TestPrepareFallbackSelectorOnlyNamesAcrossFailureModes(t *testing.T) {
	t.Parallel()
	for _, fallback := range []string{PrepareFallbackNoPool, PrepareFallbackExhausted} {
		t.Run(fallback, func(t *testing.T) {
			t.Parallel()
			r := newPrepareRig(t)
			if fallback == PrepareFallbackExhausted {
				r.selector(func(context.Context, int, PrepareAttemptRequest) (string, error) {
					return "", errors.New("selector unavailable")
				})
			}
			p := mustPreparePalette(t, r.s, r.key)
			matched := 0
			for _, name := range prepareSelectorOnlyTools() {
				if _, eligible := p.Tools[name]; !eligible {
					continue
				}
				matched++
				for _, inStep := range []bool{false, true} {
					// The ordinary hint must not hide the exact tool request.
					args := map[string]any{"intent": "Inspect settings with (" + name + ").", "force_redeliver": true}
					if inStep {
						args["intent"], args["step"] = "Inspect settings", "\t`"+name+"`\n"
					}
					resp := r.call(t, args)
					if resp.FallbackMode != fallback || resp.IntentStatus != PrepareIntentAllow || !slices.Contains(resp.UnlockedTools, name) {
						t.Fatalf("%s step=%t: fallback did not unlock exact live tool: %+v", name, inStep, resp)
					}
				}
			}
			if matched == 0 {
				t.Fatal("no eligible Selector-only tools exercised")
			}
			if fallback == PrepareFallbackExhausted && len(r.steps()) == 0 {
				t.Fatal("exhausted-chain fixture never attempted the Selector")
			}
		})
	}
}

func TestPrepareFallbackExplicitNamesRespectBudgetAndStatus(t *testing.T) {
	t.Parallel()
	p := prepareTestPalette(PrepareFallbackMaxTools+2, 20)
	p.setTool("memo.edit", strings.Repeat("d", PrepareResponseByteCap))
	intent := strings.Join(p.ToolOrder, ", ")
	selection := deterministicPrepareSelection(intent, "", p, prepareKeywordMatch{})
	ledger := newPrepareLedger(0, "")
	in := prepareInjection{Palette: p, Selection: selection, Intent: intent, FallbackMode: PrepareFallbackNoPool}
	first := injectPrepare(t, &ledger, in)
	if len(first.UnlockedTools) != PrepareFallbackMaxTools || !first.Truncated || !slices.Contains(first.DeferredTools, "memo.edit") {
		t.Fatalf("explicit requests lost cap or deferral: %+v", first)
	}
	if slices.Contains(ledger.UnlockedTools, "memo.edit") {
		t.Fatal("tool unlocked before its signature fit the byte budget")
	}
	second := injectPrepare(t, &ledger, in)
	expectPrepareIDs(t, "second turn", second.UnlockedTools, "t08", "t09")
	expectPrepareIDs(t, "oversized signature stays deferred", second.DeferredTools, "memo.edit")

	for _, status := range []string{PrepareIntentBlock, PrepareIntentRedirect} {
		blocked := newPrepareLedger(0, "")
		blocked.PendingTools = slices.Clone(p.ToolOrder)
		selection.IntentStatus = status
		resp := injectPrepare(t, &blocked, prepareInjection{Palette: p, Selection: selection, Intent: intent, FallbackMode: PrepareFallbackNoPool})
		if len(resp.UnlockedTools)+len(blocked.UnlockedTools) != 0 {
			t.Fatalf("%s unlocked exact or pending tools", status)
		}
	}
}

func TestPrepareFallbackExactNamesCannotBypassBlock(t *testing.T) {
	t.Parallel()
	r := newPrepareRig(t)
	resp := r.call(t, map[string]any{"intent": "Modify .done/foo.md using memo.edit and git.commit."})
	if resp.IntentStatus != PrepareIntentBlock || len(resp.UnlockedTools) != 0 {
		t.Fatalf("exact tool names bypassed BLOCK: %+v", resp)
	}
}
