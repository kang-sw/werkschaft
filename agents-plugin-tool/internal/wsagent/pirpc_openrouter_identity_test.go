package wsagent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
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

// TestPiRPCUsageOpenRouterFingerprintDelayedOAuthAfterRotation proves that a
// usage line stamped with the credential consumed at request time keeps that
// credential's fingerprint when it is replayed late, after the slot's OAuth
// access token has rotated. The wire fingerprint is the wscred SHA-256 of
// the trimmed access token, so this layer never re-derives identity from
// whatever credential is current at replay time; distinct tokens keep
// distinct fingerprints and are never merged. Only fake sentinel tokens are
// used, and no production credential is read.
func TestPiRPCUsageOpenRouterFingerprintDelayedOAuthAfterRotation(t *testing.T) {
	t.Parallel()
	const originalToken = "sk-or-v1-fake-original-oauth-access"
	const rotatedToken = "sk-or-v1-fake-rotated-oauth-access"
	const distinctToken = "sk-or-v1-fake-distinct-oauth-access"

	fpOriginal := wscred.OpenRouterFingerprint(originalToken)
	fpOriginalPadded := wscred.OpenRouterFingerprint(" \t" + originalToken + "\r\n")
	fpRotated := wscred.OpenRouterFingerprint(rotatedToken)
	fpDistinct := wscred.OpenRouterFingerprint(distinctToken)
	if fpOriginal == "" || fpOriginal != fpOriginalPadded {
		t.Fatalf("wscred trimming: trimmed fp=%q padded fp=%q", fpOriginal, fpOriginalPadded)
	}
	if fpRotated == fpOriginal || fpDistinct == fpOriginal || fpDistinct == fpRotated {
		t.Fatalf("distinct tokens merged: original=%q rotated=%q distinct=%q", fpOriginal, fpRotated, fpDistinct)
	}
	// Trimming applies to key material before hashing, never to the wire
	// fingerprint itself: the actual Pi-RPC validator accepts only the
	// canonical fingerprint wscred/SDK produce from the trimmed token.
	if got := piOpenRouterFingerprint(fpOriginal); got != fpOriginal {
		t.Fatalf("validator rejected canonical wscred fingerprint: got %q", got)
	}
	if got := piOpenRouterFingerprint(" " + fpOriginal + " "); got != "" {
		t.Fatalf("validator accepted whitespace-padded fingerprint %q", got)
	}
	if upper := strings.ToUpper(fpOriginal); upper != fpOriginal && piOpenRouterFingerprint(upper) != "" {
		t.Fatalf("validator accepted uppercase fingerprint %q", upper)
	}

	// Lines stamped at consumption time with the original credential.
	msgLine := piIdentityLine(t, "message", "openrouter", "resp-oauth-original-msg", fpOriginalPadded, true, 1700000001000)
	compLine := piIdentityLine(t, "compaction", "openrouter", "resp-oauth-original-comp", fpOriginal, true, 1700000002000)
	liveMsg := piIdentityDelta(t, piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214").mapLine([]byte(msgLine), nopReplies{}))
	liveComp := piIdentityDelta(t, piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214").mapLine([]byte(compLine), nopReplies{}))
	if liveMsg.OpenRouterFingerprint != fpOriginal || liveComp.OpenRouterFingerprint != fpOriginal || liveComp.EventKind != piUsageEventCompaction {
		t.Fatalf("live attribution msg=%q compaction=%q kind=%q", liveMsg.OpenRouterFingerprint, liveComp.OpenRouterFingerprint, liveComp.EventKind)
	}

	// After rotation, newly consumed credentials carry their own
	// fingerprints; neither is merged into the original identity.
	rotatedMsg := piIdentityDelta(t, piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214").mapLine([]byte(piIdentityLine(t, "message", "openrouter", "resp-oauth-rotated-msg", fpRotated, true, 1700000003000)), nopReplies{}))
	if rotatedMsg.OpenRouterFingerprint != fpRotated {
		t.Fatalf("rotated message fingerprint = %q, want %q", rotatedMsg.OpenRouterFingerprint, fpRotated)
	}
	distinctMsg := piIdentityDelta(t, piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214").mapLine([]byte(piIdentityLine(t, "message", "openrouter", "resp-oauth-distinct-msg", fpDistinct, true, 1700000004000)), nopReplies{}))
	if distinctMsg.OpenRouterFingerprint != fpDistinct {
		t.Fatalf("distinct message fingerprint = %q, want %q", distinctMsg.OpenRouterFingerprint, fpDistinct)
	}

	// Delayed replay of the original lines, with the replay clock far past
	// consumption and past the rotation, still attributes to the original
	// consumed credential for both message and compaction events.
	delayedMsgMapper := piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214")
	delayedMsgMapper.now = func() int64 { return 1800000001000 }
	delayedMsg := piIdentityDelta(t, delayedMsgMapper.mapLineSeq([]byte(msgLine), silentReplies{}, 0))
	delayedCompMapper := piIdentityMapper("openrouter", "deepseek/deepseek-v4.1-flash-1214")
	delayedCompMapper.now = func() int64 { return 1800000001000 }
	delayedComp := piIdentityDelta(t, delayedCompMapper.mapLineSeq([]byte(compLine), silentReplies{}, 0))
	if delayedMsg.OpenRouterFingerprint != fpOriginal || delayedMsg.EventID != liveMsg.EventID || !delayedMsg.At.Equal(liveMsg.At) {
		t.Fatalf("delayed message = id:%q fp:%q at:%v, live = id:%q fp:%q at:%v", delayedMsg.EventID, delayedMsg.OpenRouterFingerprint, delayedMsg.At, liveMsg.EventID, liveMsg.OpenRouterFingerprint, liveMsg.At)
	}
	if delayedComp.OpenRouterFingerprint != fpOriginal || delayedComp.EventID != liveComp.EventID || !delayedComp.At.Equal(liveComp.At) || delayedComp.EventKind != piUsageEventCompaction {
		t.Fatalf("delayed compaction = id:%q fp:%q at:%v kind:%q, live = id:%q fp:%q at:%v", delayedComp.EventID, delayedComp.OpenRouterFingerprint, delayedComp.At, delayedComp.EventKind, liveComp.EventID, liveComp.OpenRouterFingerprint, liveComp.At)
	}

	// The runner preserves the delayed original attribution unchanged.
	gotMsg := piUsageEmitThroughRunner(t, []TokenUsageDelta{delayedMsg}, 41)
	if len(gotMsg) != 1 || gotMsg[0].OpenRouterFingerprint != fpOriginal || gotMsg[0].EventID != delayedMsg.EventID || gotMsg[0].AccountKey != "slot-work" {
		t.Fatalf("runner delayed message delta = %+v", gotMsg)
	}
	gotComp := piUsageEmitThroughRunner(t, []TokenUsageDelta{delayedComp}, 42)
	if len(gotComp) != 1 || gotComp[0].OpenRouterFingerprint != fpOriginal || gotComp[0].EventID != delayedComp.EventID || gotComp[0].AccountKey != "slot-work" || gotComp[0].EventKind != piUsageEventCompaction {
		t.Fatalf("runner delayed compaction delta = %+v", gotComp)
	}
}
