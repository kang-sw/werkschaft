package wsagent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
)

func collectTokenUsages(evs []Event) []TokenUsageDelta {
	var out []TokenUsageDelta
	for _, ev := range evs {
		out = append(out, ev.TokenUsages...)
	}
	return out
}

func TestTokenUsageClaudeFixtureAndPureTextAndDedup(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "claude-subagent-turn.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	m := newClaudeMapper(StartSpec{Lead: &LeadSpec{}})
	var deltas []TokenUsageDelta
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		deltas = append(deltas, collectTokenUsages(m.mapLine([]byte(line), nopReplies{}))...)
	}
	if len(deltas) != 1 {
		t.Fatalf("claude fixture emitted %d deltas, want 1: %+v", len(deltas), deltas)
	}
	assertTokenUsageIdentity(t, deltas)
	got := deltas[0]
	if got.Model != "claude-haiku-5-5" || got.Input != 6 || got.Output != 341 || got.CacheRead != 6916 || got.CacheWrite != 11212 {
		t.Fatalf("claude fixture delta mismatch: %+v", got)
	}

	// Fallback when result lacks model_usage_since_last_result and modelUsage tokens:
	// split assistant messages with identical msg.ID deduplicate, and pure-text turns count once.
	m2 := newClaudeMapper(StartSpec{})
	m2.mapLine([]byte(`{"type":"system","subtype":"init","session_id":"s1","model":"claude-sonnet-4-6","claude_code_version":"2.1.319"}`), nopReplies{})
	m2.mapLine([]byte(`{"type":"assistant","message":{"id":"msg_1","model":"claude-sonnet-4-6","content":[{"type":"thinking","thinking":"..."}],"usage":{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":20,"output_tokens":5}}}`), nopReplies{})
	m2.mapLine([]byte(`{"type":"assistant","message":{"id":"msg_1","model":"claude-sonnet-4-6","content":[{"type":"text","text":"pure text reply"}],"usage":{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":20,"output_tokens":45}}}`), nopReplies{})
	deltas = collectTokenUsages(m2.mapLine([]byte(`{"type":"result","subtype":"success","modelUsage":{"claude-sonnet-4-6":{"contextWindow":200000}}}`), nopReplies{}))
	if len(deltas) != 1 || deltas[0].Model != "claude-sonnet-4-6" || deltas[0].Input != 10 || deltas[0].Output != 45 || deltas[0].CacheRead != 100 || deltas[0].CacheWrite != 20 {
		t.Fatalf("claude split-assistant dedup fallback mismatch: %+v", deltas)
	}

	// Cumulative modelUsage diffing across multiple turns without model_usage_since_last_result.
	m3 := newClaudeMapper(StartSpec{Lead: &LeadSpec{}})
	d1 := collectTokenUsages(m3.mapLine([]byte(`{"type":"result","subtype":"success","modelUsage":{"claude-opus-4-6":{"inputTokens":5,"outputTokens":50,"cacheReadInputTokens":1000,"cacheCreationInputTokens":200,"contextWindow":1000000}}}`), nopReplies{}))
	d2 := collectTokenUsages(m3.mapLine([]byte(`{"type":"result","subtype":"success","modelUsage":{"claude-opus-4-6":{"inputTokens":8,"outputTokens":120,"cacheReadInputTokens":1800,"cacheCreationInputTokens":200,"contextWindow":1000000}}}`), nopReplies{}))
	if len(d1) != 1 || d1[0].Input != 5 || d1[0].Output != 50 {
		t.Fatalf("turn 1 diff mismatch: %+v", d1)
	}
	if len(d2) != 1 || d2[0].Input != 3 || d2[0].Output != 70 || d2[0].CacheRead != 800 || d2[0].CacheWrite != 0 {
		t.Fatalf("turn 2 diff mismatch: %+v", d2)
	}
}

func TestTokenUsageCodexFixtureDeltaAndInputNormalization(t *testing.T) {
	t.Parallel()
	lines := readLeadFixture(t, "codex-0.160.0-subagent-baseline.jsonl")
	m := newCodexMapper("")
	var deltas []TokenUsageDelta
	for _, line := range lines {
		if line.in {
			continue
		}
		raw := line.raw
		var wire codexWire
		if json.Unmarshal(raw, &wire) == nil && wire.Method == "" && len(wire.ID) > 0 && string(wire.ID) == "2" {
			// Rewrite probe request id=2 ("thread/start") to ws's internal open request id.
			raw = []byte(strings.Replace(string(raw), `"id":2`, `"id":"wsc/open/1/0"`, 1))
		}
		evs := m.mapLine(raw, nopReplies{})
		deltas = append(deltas, collectTokenUsages(evs)...)
	}
	if len(deltas) == 0 {
		t.Fatal("expected token deltas from codex fixture")
	}
	assertTokenUsageIdentity(t, deltas)
	var sumInput, sumOutput, sumCacheRead int64
	for _, d := range deltas {
		if d.Model != "gpt-6-sol" {
			t.Fatalf("unexpected codex model %q in %+v", d.Model, d)
		}
		sumInput += d.Input
		sumOutput += d.Output
		sumCacheRead += d.CacheRead
	}
	wantRawInput := int64((69622 - 66688) + 14383)
	wantCacheRead := int64(66688)
	wantOutput := int64(191 + 5)
	if sumInput != wantRawInput || sumCacheRead != wantCacheRead || sumOutput != wantOutput {
		t.Fatalf("codex totals got=(in=%d cached=%d out=%d), want=(in=%d cached=%d out=%d)",
			sumInput, sumCacheRead, sumOutput, wantRawInput, wantCacheRead, wantOutput)
	}

	// Verify repeated total emits zero extra delta and warm thread/start resets cleanly.
	r := newCodexRun("t1")
	r.m.setModel("gpt-5.4")
	r.feed(`{"method":"turn/started","params":{"threadId":"t1","turn":{"id":"u1"}}}`)
	first := collectTokenUsages(r.feed(`{"method":"thread/tokenUsage/updated","params":{"threadId":"t1","turnId":"u1","tokenUsage":{"total":{"inputTokens":100,"cachedInputTokens":150,"cacheWriteInputTokens":5,"outputTokens":10},"last":{"inputTokens":999}}}}`))
	dup := collectTokenUsages(r.feed(`{"method":"thread/tokenUsage/updated","params":{"threadId":"t1","turnId":"u1","tokenUsage":{"total":{"inputTokens":100,"cachedInputTokens":150,"cacheWriteInputTokens":5,"outputTokens":10},"last":{"inputTokens":999}}}}`))
	if len(first) != 1 || first[0].Input != 0 || first[0].CacheRead != 150 || first[0].CacheWrite != 5 || first[0].Output != 10 {
		t.Fatalf("clamped codex delta mismatch: %+v", first)
	}
	if len(dup) != 0 {
		t.Fatalf("duplicate total update emitted delta: %+v", dup)
	}
	r.feed(`{"id":"wsc/open/1/0","result":{"thread":{"id":"t2","cliVersion":"0.170.0","model":"gpt-5.4","status":{"type":"idle"}}}}`)
	r.feed(`{"method":"turn/started","params":{"threadId":"t2","turn":{"id":"u2"}}}`)
	afterSwitch := collectTokenUsages(r.feed(`{"method":"thread/tokenUsage/updated","params":{"threadId":"t2","turnId":"u2","tokenUsage":{"total":{"inputTokens":300,"cachedInputTokens":200,"cacheWriteInputTokens":0,"outputTokens":25}}}}`))
	if len(afterSwitch) != 1 || afterSwitch[0].Input != 100 || afterSwitch[0].CacheRead != 200 || afterSwitch[0].Output != 25 {
		t.Fatalf("post-switch delta mismatch: %+v", afterSwitch)
	}
}

func TestTokenUsageAgyFixtureAndModelTracking(t *testing.T) {
	t.Parallel()
	lines := readLeadFixture(t, "agy-1.5.9-http-mcp.jsonl")
	m := newACPMapper("", agyDialect{})
	var deltas []TokenUsageDelta
	for _, line := range lines {
		if line.in {
			continue
		}
		raw := line.raw
		var wire codexMsg
		if json.Unmarshal(raw, &wire) == nil && wire.Method == "" && len(wire.ID) > 0 {
			id := strings.Trim(string(wire.ID), `"`)
			if id == "2" {
				raw = []byte(strings.Replace(string(raw), `"id":2`, `"id":"ws-new-0-1"`, 1))
			} else if id == "3" {
				m.promptSent("ws-p-0-1")
				raw = []byte(strings.Replace(string(raw), `"id":3`, `"id":"ws-p-0-1"`, 1))
			}
		}
		deltas = append(deltas, collectTokenUsages(m.mapLine(raw, nopReplies{}))...)
	}
	if len(deltas) != 1 {
		t.Fatalf("agy fixture emitted %d deltas, want 1: %+v", len(deltas), deltas)
	}
	assertTokenUsageIdentity(t, deltas)
	got := deltas[0]
	if got.Model == "" || got.Input != 11575 || got.Output != 439 || got.CacheRead != 7159 || got.CacheWrite != 0 {
		t.Fatalf("agy fixture delta mismatch: %+v", got)
	}
}

func TestTokenUsagePiRPCAndWerkAndRunnerHook(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "pi-abort-resume.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	pm := newPiRPCMapper("pi-s1", "", false)
	var piDeltas []TokenUsageDelta
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		piDeltas = append(piDeltas, collectTokenUsages(pm.mapLine([]byte(line), nopReplies{}))...)
	}
	if len(piDeltas) != 3 {
		t.Fatalf("pirpc fixture emitted %d deltas, want 3 (line 6 + explicit zero line 12 + line 21): %+v", len(piDeltas), piDeltas)
	}
	if piDeltas[0].Model != "gpt-6.1-sol" || piDeltas[0].Input != 1039 || piDeltas[0].Output != 27 {
		t.Fatalf("pirpc first delta mismatch: %+v", piDeltas[0])
	}
	if piDeltas[1].Model != "gpt-6.1-sol" || piDeltas[1].Input != 0 || piDeltas[1].Output != 0 || piDeltas[1].CacheRead != 0 || piDeltas[1].CacheWrite != 0 ||
		piDeltas[1].Cost.Total == nil || *piDeltas[1].Cost.Total != 0 {
		t.Fatalf("pirpc explicit-zero delta mismatch: %+v", piDeltas[1])
	}
	if piDeltas[2].Model != "gpt-6.1-sol" || piDeltas[2].Input != 1102 || piDeltas[2].Output != 5 {
		t.Fatalf("pirpc third delta mismatch: %+v", piDeltas[2])
	}
	for i, d := range piDeltas {
		if d.EventID != "" {
			t.Fatalf("unstamped pirpc fixture delta %d minted event id = %q", i, d.EventID)
		}
	}

	wm := newWerkMapper("sess")
	cw := int64(75)
	wEvs := wm.mapEvent(werk.Line{
		T:                werk.LineUsage,
		Turn:             1,
		Model:            "anthropic/claude-sonnet-4",
		InputTokens:      1200,
		CachedTokens:     900,
		CacheWriteTokens: &cw,
		OutputTokens:     60,
		Context:          1260,
		Window:           200000,
		At:               1794922600000,
	})
	wDeltas := collectTokenUsages(wEvs)
	if len(wDeltas) != 1 || wDeltas[0].Model != "anthropic/claude-sonnet-4" || wDeltas[0].Input != 300 || wDeltas[0].CacheRead != 900 || wDeltas[0].CacheWrite != 75 || wDeltas[0].Output != 60 {
		t.Fatalf("werk delta mismatch: %+v", wDeltas)
	}

	assertTokenUsageIdentity(t, piDeltas)
	assertTokenUsageIdentity(t, wDeltas)
	fixedNow := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	var recorded []TokenUsageDelta
	r := &Runner{opts: Options{
		Now:          func() time.Time { return fixedNow },
		OnTokenUsage: func(d TokenUsageDelta) { recorded = append(recorded, d) },
	}}
	c := &conv{
		r:   r,
		rec: Record{Root: "/session/root", ReplyID: "w1", Backend: "claude", AccountSlotID: "slot-work", Model: "claude-sonnet-4-6"},
	}
	c.handle(Event{Replay: true, TokenUsages: []TokenUsageDelta{{Model: "claude-sonnet-4-6", Input: 50}}})
	if len(recorded) != 0 {
		t.Fatalf("replay event should not emit OnTokenUsage, got %+v", recorded)
	}
	c.handle(Event{TokenUsages: []TokenUsageDelta{{Input: 100, Output: 25, CacheRead: 400, CacheWrite: 10}}})
	if len(recorded) != 1 {
		t.Fatalf("expected 1 recorded delta, got %d", len(recorded))
	}
	if recorded[0].ProjectRoot != c.rec.Root || recorded[0].Harness != "claude" || recorded[0].AccountKey != "slot-work" || recorded[0].Model != "claude-sonnet-4-6" || !recorded[0].At.Equal(fixedNow) {
		t.Fatalf("runner enriched delta mismatch: %+v", recorded[0])
	}
}

// The mapper owns token normalization; session attribution is shared by every harness.
func assertTokenUsageIdentity(t *testing.T, deltas []TokenUsageDelta) {
	t.Helper()
	var got []TokenUsageDelta
	r := NewRunner(Options{OnTokenUsage: func(d TokenUsageDelta) { got = append(got, d) }})
	c := &conv{r: r, rec: Record{ReplyID: "child", HolderID: "holder", Backend: "fixture", Model: "model", Parent: &ParentRef{ReplyID: "root"}}}
	c.emitTokenUsages(7, deltas)
	if len(got) != len(deltas) {
		t.Fatalf("emitted %d of %d deltas", len(got), len(deltas))
	}
	for i, d := range got {
		wantEventID := deltas[i].EventID
		if wantEventID == "" {
			wantEventID = fmt.Sprintf("child:holder:7:%d", i)
		}
		if d.ReplyID != "child" || d.AgentID != "child" || d.ParentID != "root" || d.RootReplyID != "root" || d.EventID != wantEventID {
			t.Fatalf("identity: got %+v, want event id %q", d, wantEventID)
		}
	}
}

func TestTokenUsageSessionIdentity(t *testing.T) {
	for _, tc := range []struct{ name, parent, want string }{
		{"top", "", "self"}, {"chain", "middle", "root"}, {"missing", "external", "external"}, {"cycle", "self", "self"}, {"resident", "resident", "root"}, {"cold", "cold", "root"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []TokenUsageDelta
			r := NewRunner(Options{Now: func() time.Time { return time.UnixMilli(1234) }, OnTokenUsage: func(d TokenUsageDelta) { got = append(got, d) }})
			r.closed["middle"] = Record{ReplyID: "middle", Parent: &ParentRef{ReplyID: "root"}}
			r.closed["root"] = Record{ReplyID: "root"}
			ancestor := &conv{tokenUsageParentID: "root"}
			r.convs["resident"] = ancestor
			r.closedIndex = map[string]closedSummary{"cold": {state: State{Parent: &ParentRef{ReplyID: "root"}}}}
			// Emission must complete while an ancestor lock is held. This also
			// catches child -> parent lock acquisition without timing assertions.
			ancestor.mu.Lock()
			defer ancestor.mu.Unlock()
			c := &conv{r: r, rec: Record{ReplyID: "self", HolderID: "holder", Backend: "fixture", Model: "model"}}
			if tc.parent != "" {
				c.rec.Parent = &ParentRef{ReplyID: tc.parent}
			}
			// Match production locking, with self resident to expose accidental self lookup.
			r.convs["self"] = c
			c.mu.Lock()
			defer c.mu.Unlock()
			deltas := []TokenUsageDelta{{}, {Input: 1}}
			c.emitTokenUsages(12, deltas)
			c.emitTokenUsages(12, deltas)
			c.emitTokenUsages(0, deltas)
			c.emitTokenUsages(0, deltas)
			if len(got) != 4 {
				t.Fatalf("got %d deltas", len(got))
			}
			for _, d := range got {
				if d.ReplyID != "self" || d.AgentID != "self" || d.ParentID != tc.parent || d.RootReplyID != tc.want {
					t.Fatalf("identity: %+v", d)
				}
			}
			if got[0].EventID != "self:holder:12:1" || got[1].EventID != got[0].EventID {
				t.Fatalf("stable IDs: %+v", got)
			}
			if !strings.HasPrefix(got[2].EventID, "self:d:1234:") || got[2].EventID == got[3].EventID {
				t.Fatalf("delivery IDs: %+v", got)
			}
		})
	}
}

func TestTokenUsageRegistrationControlsSourceEventPolicy(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	var got []TokenUsageDelta
	r := NewRunner(Options{
		Now: func() time.Time { return fixed },
		Backends: map[string]BackendRegistration{
			"source-key":    {Lifecycle: LifecyclePolicy{SourceEventTokenUsage: true}},
			"aggregate-key": {},
		},
		OnTokenUsage: func(d TokenUsageDelta) { got = append(got, d) },
	})
	c := &conv{r: r, rec: Record{ReplyID: "child", HolderID: "holder", Backend: "source-key", Model: "model"}}
	c.emitTokenUsages(12, []TokenUsageDelta{
		{Harness: "source-key", Model: "m", Input: 1},
		{Harness: "aggregate-key", Model: "m", Input: 1, SourceEventTokenUsage: true},
	})
	c.emitTokenUsages(0, []TokenUsageDelta{
		{Harness: "source-key", Model: "m", Input: 1},
		{Harness: "aggregate-key", Model: "m", Input: 1, SourceEventTokenUsage: true},
		{Harness: "source-key", Model: "m", Input: 1, EventID: "sha256:already", SourceEventTokenUsage: false},
	})
	c.emitTokenUsages(0, []TokenUsageDelta{
		{Model: "m", Input: 1},
		{Harness: BackendPiRPC, Model: "m", Input: 1},
		{Harness: "unregistered-key", Model: "m", Input: 1, SourceEventTokenUsage: true},
	})
	if len(got) != 8 {
		t.Fatalf("emitted %d deltas, want 8: %+v", len(got), got)
	}
	if !got[0].SourceEventTokenUsage || got[0].EventID != "child:holder:12:0" {
		t.Fatalf("registered source event seq12 = %+v", got[0])
	}
	if got[1].SourceEventTokenUsage || got[1].EventID != "child:holder:12:1" {
		t.Fatalf("aggregate registration overwritten by mapper bit = %+v", got[1])
	}
	if !got[2].SourceEventTokenUsage || got[2].EventID != "" {
		t.Fatalf("registered source event seq0 = %+v", got[2])
	}
	if got[3].SourceEventTokenUsage || !strings.HasPrefix(got[3].EventID, "child:d:") {
		t.Fatalf("aggregate registration seq0 = %+v", got[3])
	}
	if !got[4].SourceEventTokenUsage || got[4].EventID != "sha256:already" {
		t.Fatalf("registered source event explicit id = %+v", got[4])
	}
	if !got[5].SourceEventTokenUsage || got[5].Harness != "source-key" || got[5].EventID != "" {
		t.Fatalf("backend fallback source event = %+v", got[5])
	}
	if !got[6].SourceEventTokenUsage || got[6].EventID != "" {
		t.Fatalf("builtin source registration = %+v", got[6])
	}
	if got[7].SourceEventTokenUsage || !strings.HasPrefix(got[7].EventID, "child:d:") {
		t.Fatalf("unregistered aggregate delivery = %+v", got[7])
	}
}

func TestTokenUsageIdentityNormalization(t *testing.T) {
	d, ok := normalizeTokenUsageDelta(TokenUsageDelta{Input: 1, EventID: " e ", ReplyID: " r ", RootReplyID: " root ", AgentID: " a ", ParentID: " p "})
	if !ok || d.EventID != "e" || d.ReplyID != "r" || d.RootReplyID != "root" || d.AgentID != "a" || d.ParentID != "p" {
		t.Fatalf("normalized: %+v, %v", d, ok)
	}
	if _, ok := normalizeTokenUsageDelta(TokenUsageDelta{Input: 1}); !ok {
		t.Fatal("identity-less usage dropped")
	}
}
