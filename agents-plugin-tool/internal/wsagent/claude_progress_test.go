package wsagent

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
)

// The runner applies TurnStart only when it opens a turn. Keep that ordering
// here: generation emitted before a self-start would be erased by TurnStart.
type claudeProgressHarness struct {
	t    *testing.T
	m    *claudeMapper
	st   *wslive.State
	now  int64
	turn bool
	ring []wslive.RingEntry
}

func newClaudeProgressHarness(t *testing.T) *claudeProgressHarness {
	t.Helper()
	h := &claudeProgressHarness{t: t, m: newClaudeMapper(StartSpec{Lead: &LeadSpec{}}), st: wslive.NewState("progress"), now: 1_000_000}
	h.m.now = func() time.Time { return time.UnixMilli(h.now) }
	return h
}

func (h *claudeProgressHarness) apply(ev wslive.Event) {
	h.t.Helper()
	r, err := h.st.Apply(ev, h.now)
	if err != nil {
		h.t.Fatal(err)
	}
	h.ring = append(h.ring, r.Ring...)
}

func (h *claudeProgressHarness) line(raw string) []Event {
	h.t.Helper()
	events := h.m.mapLine([]byte(raw), nopReplies{})
	for _, ev := range events {
		if ev.TurnStart && !h.turn {
			h.turn = true
			h.apply(wslive.Event{Kind: wslive.KindTurnStart})
		}
		if ev.Live != nil {
			h.apply(*ev.Live)
		}
		if ev.TurnEnd {
			h.turn = false
			h.apply(wslive.Event{Kind: wslive.KindTurnEnd})
		}
	}
	return events
}

func (h *claudeProgressHarness) generating() *wslive.GeneratingView {
	h.t.Helper()
	for _, b := range h.st.Snapshot(h.now).Lead.Batches {
		if b.Generating != nil {
			return b.Generating
		}
	}
	return nil
}

func claudeProgressStart(index int, typ, id, name string) string {
	return fmt.Sprintf(`{"type":"stream_event","event":{"type":"content_block_start","index":%d,"content_block":{"type":%q,"id":%q,"name":%q}}}`, index, typ, id, name)
}

func claudeProgressTokens(n int64) string {
	return fmt.Sprintf(`{"type":"system","subtype":"thinking_tokens","estimated_tokens":%d}`, n)
}

func TestClaudeProgressBlockKindsAndSelfStart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ typ, kind, tool string }{
		{"thinking", "thinking", ""}, {"redacted_thinking", "thinking", ""},
		{"tool_use", "tool", "Read"}, {"server_tool_use", "tool", "WebSearch"}, {"mcp_tool_use", "tool", "mcp__ws__fs_read"},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			h := newClaudeProgressHarness(t)
			events := h.line(claudeProgressStart(0, tc.typ, "tool-1", tc.tool))
			g := h.generating()
			if g == nil || g.Kind != tc.kind || g.ToolName != tc.tool || g.PhaseStartedAt != h.now || g.Tokens != 0 || !h.turn {
				t.Fatalf("self-started generation = %+v, turn=%v, events=%+v", g, h.turn, events)
			}
			for _, ev := range events {
				if ev.Live != nil && (ev.Live.Kind != wslive.KindAgent || ev.Live.AgentID != "" || ev.Live.Batches != nil) {
					t.Fatalf("generation changed another projection: %+v", ev)
				}
			}
			h.line(claudeProgressStart(1, "text", "", ""))
			if h.generating() != nil || h.st.Snapshot(h.now).Lead.Phase == wslive.PhaseReplying {
				t.Fatalf("text start must clear without replying: %+v", h.st.Snapshot(h.now).Lead)
			}
		})
	}
}

func TestClaudeProgressCapturedThinking(t *testing.T) {
	t.Parallel()
	h := newClaudeProgressHarness(t)
	skip := regexp.MustCompile(claudeRingSkip)
	var estimates []int64
	var start int64
	for _, raw := range claudeFixtureLines(t, "claude-lead-partial-thinking-live.jsonl") {
		if skip.Match(raw) {
			continue
		}
		h.now += 1000
		for _, ev := range h.line(string(raw)) {
			if ev.Live == nil || !ev.Live.LeadGeneratingSet || ev.Live.LeadGenerating == nil {
				continue
			}
			g := ev.Live.LeadGenerating
			if g.Kind == "thinking" && g.Tokens == 0 {
				start = g.PhaseStartedAt
			}
			if g.Tokens > 0 {
				if g.Kind != "thinking" || g.PhaseStartedAt != start || h.generating() == nil {
					t.Fatalf("estimate lost active block: %+v", g)
				}
				estimates = append(estimates, g.Tokens)
			}
		}
	}
	if !slices.Equal(estimates, []int64{50, 350, 550}) || start == 0 {
		t.Fatalf("captured estimates = %v, block start=%d", estimates, start)
	}
	if h.generating() != nil || h.turn || h.m.generating != nil {
		t.Fatalf("capture left generation running: %+v", h.st.Snapshot(h.now).Lead)
	}
}

func TestClaudeProgressTokenThrottleAndResets(t *testing.T) {
	t.Parallel()
	h := newClaudeProgressHarness(t)
	if got := h.line(claudeProgressTokens(50)); len(got) != 0 {
		t.Fatalf("tokens outside thinking emitted %+v", got)
	}
	h.line(claudeProgressStart(0, "thinking", "", ""))
	start := h.now
	first := h.line(claudeProgressTokens(50))[0].Live.LeadGenerating
	updates := 1
	for i := int64(1); i < 1000; i++ {
		h.now = start + i
		updates += len(h.line(claudeProgressTokens(50 + i)))
	}
	if updates != 1 || h.generating().Tokens != 50 || first.Tokens != 50 {
		t.Fatalf("burst produced %d updates; generation=%+v, original=%+v", updates, h.generating(), first)
	}
	h.now = start + 1000
	if got := h.line(claudeProgressTokens(1200)); len(got) != 1 || h.generating().Tokens != 1200 || h.generating().PhaseStartedAt != start || first.Tokens != 50 {
		t.Fatalf("one-second latest estimate = %+v, first=%+v, events=%+v", h.generating(), first, got)
	}
	// New blocks and requests can publish immediately, even at the same time.
	for _, boundary := range []string{
		claudeProgressStart(1, "thinking", "", ""),
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"next"}}}`,
	} {
		h.line(boundary)
		if h.generating() == nil {
			h.line(claudeProgressStart(0, "thinking", "", ""))
		}
		if h.generating().Tokens != 0 {
			t.Fatal("new block retained estimate")
		}
		if got := h.line(claudeProgressTokens(50)); len(got) != 1 || h.generating().Tokens != 50 {
			t.Fatalf("new block/request did not reset count/throttle: %+v", got)
		}
	}
	h.line(claudeProgressStart(2, "tool_use", "t", "Read"))
	if got := h.line(claudeProgressTokens(999)); len(got) != 0 || h.generating().Tokens != 0 {
		t.Fatalf("tool received thinking tokens: %+v", got)
	}
}

// The older fixture series has no partial-message block starts. Supply only
// that established boundary; replay the actual per-request estimates intact.
func TestClaudeProgressRecordedRequestEstimates(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"claude-lead-background-task.jsonl", "claude-lead-approval-deny.jsonl"} {
		t.Run(fixture, func(t *testing.T) {
			h := newClaudeProgressHarness(t)
			var previous int64
			requests, estimates := 0, 0
			for _, raw := range claudeFixtureLines(t, fixture) {
				var l claudeLine
				if json.Unmarshal(raw, &l) != nil {
					continue // The recordings also contain input/answer annotations.
				}
				if l.Type != "system" || l.Subtype != "thinking_tokens" {
					continue
				}
				if l.EstimatedTokens == 50 {
					requests++
					h.line(`{"type":"stream_event","event":{"type":"message_start"}}`)
					h.line(claudeProgressStart(0, "thinking", "", ""))
				} else if l.EstimatedTokens < previous {
					t.Fatalf("unexpected request boundary %d -> %d", previous, l.EstimatedTokens)
				}
				h.now += 1000
				h.line(string(raw))
				if g := h.generating(); g == nil || g.Tokens != l.EstimatedTokens {
					t.Fatalf("latest estimate %d became %+v", l.EstimatedTokens, g)
				}
				previous = l.EstimatedTokens
				estimates++
			}
			if requests < 2 || estimates <= requests {
				t.Fatalf("fixture did not exercise repeated requests: requests=%d estimates=%d", requests, estimates)
			}
		})
	}
}

func TestClaudeProgressOrderIndependentClears(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{"thinking", "tool_use", "server_tool_use", "mcp_tool_use"} {
		for _, assistantFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/assistantFirst=%v", typ, assistantFirst), func(t *testing.T) {
				h := newClaudeProgressHarness(t)
				h.line(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m"}}}`)
				h.line(claudeProgressStart(1, typ, "t1", "Read"))
				stop := `{"type":"stream_event","event":{"type":"content_block_stop","index":1}}`
				assistant := fmt.Sprintf(`{"type":"assistant","message":{"id":"m","content":[{"type":%q,"id":"t1","name":"Read","input":{}}]}}`, typ)
				lines := []string{stop, assistant}
				if assistantFirst {
					slices.Reverse(lines)
				}
				for _, line := range lines {
					h.line(line)
					if h.generating() != nil || h.m.generating != nil {
						t.Fatalf("boundary left generation after %s", line)
					}
					h.now += 1000
					h.line(claudeRingPulse)
					h.line(claudeProgressTokens(999))
					if h.generating() != nil {
						t.Fatal("trailing activity resurrected generation")
					}
				}
			})
		}
	}
}

func TestClaudeProgressMatchingBoundaries(t *testing.T) {
	t.Parallel()
	h := newClaudeProgressHarness(t)
	h.line(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m"}}}`)
	h.line(claudeProgressStart(2, "tool_use", "t2", "Read"))
	for _, raw := range []string{
		`{"type":"stream_event","event":{"type":"content_block_stop","index":1}}`,
		`{"type":"stream_event","parent_tool_use_id":"sub","event":{"type":"message_stop"}}`,
		`{"type":"assistant","message":{"id":"m","content":[{"type":"thinking"}]}}`,
		`{"type":"assistant","message":{"id":"old","content":[{"type":"tool_use","id":"t2","name":"Read","input":{}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"done"}]}}`,
		`{"type":"user","parent_tool_use_id":"sub","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"done"}]}}`,
	} {
		h.line(raw)
		if h.generating() == nil || h.m.generating == nil {
			t.Fatalf("unrelated boundary cleared generation: %s", raw)
		}
	}
	h.line(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"done"}]}}`)
	if h.generating() != nil || h.m.generating != nil {
		t.Fatal("matching tool result did not clear")
	}
}

func TestClaudeProgressLifecycleClears(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"type":"stream_event","event":{"type":"message_stop"}}`,
		`{"type":"stream_event","event":{"type":"message_start"}}`,
		`{"type":"system","subtype":"api_retry","attempt":1}`,
		`{"type":"system","subtype":"status","status":"compacting"}`,
		`{"type":"system","subtype":"compact_boundary"}`,
		`{"type":"system","subtype":"status","compact_result":"failed"}`,
		`{"type":"system","subtype":"session_state_changed","state":"idle"}`,
		`{"type":"system","subtype":"init","model":"sonnet"}`,
		`{"type":"result","subtype":"success"}`,
		`{"type":"result","subtype":"error_during_execution","terminal_reason":"aborted_streaming"}`,
		`{"type":"result","subtype":"success","local_command":"clear"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"done"}]}}`,
	} {
		t.Run(raw, func(t *testing.T) {
			h := newClaudeProgressHarness(t)
			h.line(claudeProgressStart(0, "thinking", "", ""))
			h.line(claudeProgressTokens(350))
			h.line(raw)
			if h.generating() != nil || h.m.generating != nil {
				t.Fatalf("lifecycle boundary retained generation: %+v", h.generating())
			}
			h.now += 1000
			h.line(claudeRingPulse)
			if got := h.line(claudeProgressTokens(550)); len(got) != 0 || h.generating() != nil {
				t.Fatalf("activity after boundary reopened generation: %+v", got)
			}
		})
	}
}

func TestClaudeProgressPulsePreservesProjection(t *testing.T) {
	t.Parallel()
	h := newClaudeProgressHarness(t)
	tokens := int64(123)
	h.apply(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 1000}})
	h.line(claudeProgressStart(0, "thinking", "", ""))
	h.line(claudeProgressTokens(50))
	before := h.st.Snapshot(h.now)
	h.now += 5000
	evs := h.line(claudeRingPulse)
	after := h.st.Snapshot(h.now)
	if len(evs) != 1 || evs[0].TurnStart || evs[0].ModelContent || evs[0].Live == nil || evs[0].Live.LeadGeneratingSet || evs[0].Live.Batches != nil {
		t.Fatalf("pulse is not liveness only: %+v", evs)
	}
	if after.Lead.LiveAt != h.now || !reflect.DeepEqual(before.Usage, after.Usage) || !reflect.DeepEqual(before.Lead.Batches, after.Lead.Batches) || len(h.ring) != 0 {
		t.Fatalf("pulse changed projection: before=%+v after=%+v ring=%+v", before, after, h.ring)
	}
	h.line(`{"type":"result","subtype":"success"}`)
	h.line(claudeRingPulse)
	if h.turn || h.generating() != nil {
		t.Fatal("pulse after turn end started activity")
	}
}

type claudePulseHolders struct {
	*fakeHolders
	launches chan wsholder.LaunchSpec
}

func (f *claudePulseHolders) LaunchWith(spec wsholder.LaunchSpec) (string, error) {
	f.launches <- spec
	return f.fakeHolders.LaunchWith(spec)
}

func TestClaudeProgressLeadHolderPulse(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	launches := make(chan wsholder.LaunchSpec, 1)
	h.opts.Holders = &claudePulseHolders{fakeHolders: h.holders, launches: launches}
	h.start()
	h.runLead("one")
	// runLead observed the spawned child, causally after LaunchWith completed.
	launch := <-launches
	if launch.RingPulse != claudeRingPulse || launch.RingSkip != claudeRingSkip {
		t.Fatalf("Claude holder pulse=%q skip=%q", launch.RingPulse, launch.RingSkip)
	}
}

func TestClaudeProgressWorkerHolderHasNoPulse(t *testing.T) {
	t.Parallel()
	h, _ := newWorkerRecoveryHarness(t, BackendClaude)
	launches := make(chan wsholder.LaunchSpec, 1)
	h.opts.Holders = &claudePulseHolders{fakeHolders: h.holders, launches: launches}
	h.startAt("http://127.0.0.1:1")
	spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	// The helper observed the spawned worker's open turn after its launch.
	launch := <-launches
	if launch.RingPulse != "" || launch.RingSkip != "" {
		t.Fatalf("worker enabled lead ring filtering/pulse: %+v", launch)
	}
}

func TestClaudeProgressWorkerIgnoresPartialProgress(t *testing.T) {
	t.Parallel()
	m := newClaudeMapper(StartSpec{})
	for _, raw := range []string{claudeProgressStart(0, "thinking", "", ""), claudeProgressTokens(50), claudeRingPulse} {
		for _, ev := range m.mapLine([]byte(raw), nopReplies{}) {
			if ev.Live != nil || ev.TurnStart {
				t.Fatalf("worker mapped lead progress: %+v", ev)
			}
		}
	}
	args, err := claudeArgs(claudeSpec(t, `{"backend":"claude","tools":["Read"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(args, " "), "--include-partial-messages") || m.generating != nil {
		t.Fatalf("worker enabled partial progress: %v", args)
	}
}
