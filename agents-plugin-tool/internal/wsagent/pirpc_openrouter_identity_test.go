package wsagent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const piIdentityFingerprint = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func piIdentityLine(t *testing.T, kind, provider, responseID, fingerprint string, include bool, ts int64) string {
	t.Helper()
	usage := map[string]any{"input": 10, "output": 2, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 12}
	var line map[string]any
	if kind == "message" {
		line = map[string]any{
			"type": "message_end", "wsUsageID": "stamp-" + responseID, "wsObservedAt": ts + 1000,
			"message": map[string]any{
				"role": "assistant", "responseId": responseID, "provider": provider,
				"model": "deepseek/deepseek-v4.1-flash-1214", "usage": usage, "timestamp": ts,
			},
		}
	} else {
		line = map[string]any{
			"type": "compaction_end", "reason": "manual", "wsUsageID": "stamp-" + responseID, "wsObservedAt": ts + 1000,
			"result": map[string]any{
				"summary": "brief", "responseId": responseID, "provider": provider,
				"model": "deepseek/deepseek-v4.1-flash-1214", "usage": usage, "timestamp": ts,
			},
		}
	}
	if include {
		line["wsOpenRouterFingerprint"] = fingerprint
	}
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func piIdentityDelta(t *testing.T, evs []Event) TokenUsageDelta {
	t.Helper()
	var out []TokenUsageDelta
	for _, ev := range evs {
		out = append(out, ev.TokenUsages...)
	}
	if len(out) != 1 {
		t.Fatalf("emitted %d deltas, want 1: %+v", len(out), out)
	}
	return out[0]
}

func piIdentityMapper(provider, model string) *pirpcMapper {
	m := newPiRPCMapper("pi-s1", "", false)
	m.provider = provider
	m.model = model
	return m
}

func TestPiRPCUsageOpenRouterFingerprintMessageAndCompaction(t *testing.T) {
	t.Parallel()
	m := piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214")
	msg := piIdentityDelta(t, m.mapLine([]byte(piIdentityLine(t, "message", "openrouter", "resp-fp-1", piIdentityFingerprint, true, 1700000001000)), nopReplies{}))
	if msg.OpenRouterFingerprint != piIdentityFingerprint || msg.Provider != "openrouter" {
		t.Fatalf("message fingerprint = %q provider=%q", msg.OpenRouterFingerprint, msg.Provider)
	}
	other := strings.Repeat("f", 64)
	comp := piIdentityDelta(t, m.mapLine([]byte(piIdentityLine(t, "compaction", "openrouter", "resp-fp-2", other, true, 1700000002000)), nopReplies{}))
	if comp.OpenRouterFingerprint != other || comp.EventKind != piUsageEventCompaction {
		t.Fatalf("compaction fingerprint = %q kind=%q", comp.OpenRouterFingerprint, comp.EventKind)
	}
	if piIdentityDelta(t, m.mapLine([]byte(piIdentityLine(t, "message", "openai", "resp-fp-other", piIdentityFingerprint, true, 1700000003000)), nopReplies{})).OpenRouterFingerprint != "" {
		t.Fatal("non-OpenRouter provider carried an OpenRouter fingerprint")
	}
}

func TestPiRPCUsageOpenRouterFingerprintValidation(t *testing.T) {
	t.Parallel()
	invalid := []struct {
		name        string
		fingerprint string
		include     bool
	}{
		{name: "absent"},
		{name: "empty", include: true},
		{name: "short", fingerprint: strings.Repeat("a", 63), include: true},
		{name: "long", fingerprint: strings.Repeat("a", 65), include: true},
		{name: "uppercase", fingerprint: strings.Repeat("A", 64), include: true},
		{name: "nonhex", fingerprint: strings.Repeat("g", 64), include: true},
		{name: "leading_space", fingerprint: " " + strings.Repeat("a", 64), include: true},
		{name: "trailing_newline", fingerprint: strings.Repeat("a", 64) + "\n", include: true},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			m := piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214")
			line := piIdentityLine(t, "message", "openrouter", "resp-invalid-"+tc.name, tc.fingerprint, tc.include, 1700000001000)
			d := piIdentityDelta(t, m.mapLine([]byte(line), nopReplies{}))
			if d.OpenRouterFingerprint != "" {
				t.Fatalf("invalid fingerprint %q accepted as %q", tc.fingerprint, d.OpenRouterFingerprint)
			}
		})
	}
}

func TestPiRPCUsageOpenRouterFingerprintReplayAndRunner(t *testing.T) {
	t.Parallel()
	line := piIdentityLine(t, "message", "openrouter", "resp-replay-fp", piIdentityFingerprint, true, 1700000001000)
	live := piIdentityDelta(t, piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214").mapLine([]byte(line), nopReplies{}))
	replayMapper := piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214")
	replayMapper.now = func() int64 { return 1800000000000 }
	replay := piIdentityDelta(t, replayMapper.mapLineSeq([]byte(line), silentReplies{}, 0))
	if replay.EventID != live.EventID || replay.OpenRouterFingerprint != live.OpenRouterFingerprint || !replay.At.Equal(live.At) {
		t.Fatalf("replay = id:%q fp:%q at:%v, live = id:%q fp:%q at:%v",
			replay.EventID, replay.OpenRouterFingerprint, replay.At, live.EventID, live.OpenRouterFingerprint, live.At)
	}
	if replay.OpenRouterFingerprint != piIdentityFingerprint {
		t.Fatalf("replay fingerprint = %q", replay.OpenRouterFingerprint)
	}
	compLine := piIdentityLine(t, "compaction", "openrouter", "resp-replay-comp", piIdentityFingerprint, true, 1700000002000)
	compLive := piIdentityDelta(t, piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214").mapLine([]byte(compLine), nopReplies{}))
	compReplay := piIdentityDelta(t, piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214").mapLineSeq([]byte(compLine), silentReplies{}, 0))
	if compReplay.EventID != compLive.EventID || compReplay.OpenRouterFingerprint != piIdentityFingerprint {
		t.Fatalf("compaction replay id=%q fp=%q", compReplay.EventID, compReplay.OpenRouterFingerprint)
	}

	var got []TokenUsageDelta
	r := NewRunner(Options{
		Now:          func() time.Time { return time.UnixMilli(7777) },
		OnTokenUsage: func(d TokenUsageDelta) { got = append(got, d) },
	})
	c := &conv{
		r:   r,
		rec: Record{Root: "/session/root", ReplyID: "child", HolderID: "holder", Backend: BackendPiRPC, AccountSlotID: "slot-work", Model: "fallback-model", Parent: &ParentRef{ReplyID: "root"}},
	}
	c.emitTokenUsages(4, []TokenUsageDelta{live})
	if len(got) != 1 {
		t.Fatalf("runner emitted %d deltas: %+v", len(got), got)
	}
	if got[0].AccountKey != "slot-work" || got[0].OpenRouterFingerprint != piIdentityFingerprint || got[0].EventID != live.EventID {
		t.Fatalf("runner delta = %+v", got[0])
	}
}
