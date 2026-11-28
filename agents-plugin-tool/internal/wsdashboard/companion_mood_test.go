package wsdashboard

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCompanionMoodBaselineTransitionsAndClamping(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	tracker := NewCompanionMoodTracker(func() time.Time { return now }, 30*time.Minute)

	base := CompanionMoodBaseline()
	got := tracker.Snapshot()
	if got.Energy != base.Energy || got.Focus != base.Focus || got.Rapport != base.Rapport || got.Stress != base.Stress || got.Empathy != base.Empathy {
		t.Fatalf("initial mood = %+v, want baseline %+v", got, base)
	}
	if got.Label() != "calm" {
		t.Fatalf("baseline label = %q, want calm", got.Label())
	}

	// Tool error spikes stress & empathy and slightly boosts focus.
	afterErr := tracker.Observe(CompanionMoodEventToolError)
	if afterErr.Stress <= base.Stress || afterErr.Empathy <= base.Empathy || afterErr.Focus <= base.Focus {
		t.Fatalf("tool_error did not shift stress/empathy/focus: %+v", afterErr)
	}
	if afterErr.LastEvent != CompanionMoodEventToolError {
		t.Fatalf("LastEvent = %q, want tool_error", afterErr.LastEvent)
	}

	// Repeated errors saturate cleanly at 1.0 (never NaN or > 1.0) and trigger concerned-supportive label.
	var stressed CompanionMoodState
	for range 10 {
		stressed = tracker.Observe(CompanionMoodEventToolError)
	}
	if stressed.Stress != 1.0 || stressed.Empathy != 1.0 || stressed.Energy < 0 || stressed.Energy > 1 {
		t.Fatalf("clamping failed after repeated errors: %+v", stressed)
	}
	if stressed.Label() != "concerned-supportive" {
		t.Fatalf("high stress+empathy label = %q, want concerned-supportive", stressed.Label())
	}

	// Reset restores baseline deterministically (simulating restart per D11).
	tracker.Reset()
	reset := tracker.Snapshot()
	if reset.Stress != base.Stress || reset.Energy != base.Energy || reset.LastEvent != "" {
		t.Fatalf("reset state = %+v, want baseline %+v", reset, base)
	}

	// User message raises rapport & energy; knock jolts energy & eases focus; commit relieves stress.
	afterMsg := tracker.Observe(CompanionMoodEventUserMessage)
	if afterMsg.Rapport <= base.Rapport || afterMsg.Energy <= base.Energy {
		t.Fatalf("user_message did not raise rapport/energy: %+v", afterMsg)
	}
	afterKnock := tracker.Observe(CompanionMoodEventKnock)
	if afterKnock.Energy <= afterMsg.Energy || afterKnock.Focus >= afterMsg.Focus {
		t.Fatalf("knock did not jolt energy / break focus: before=%+v after=%+v", afterMsg, afterKnock)
	}
	afterDelStart := tracker.Observe(CompanionMoodEventDelegationStart)
	if afterDelStart.Focus <= afterKnock.Focus {
		t.Fatalf("delegation_start did not boost focus: %+v", afterDelStart)
	}
	afterDelDone := tracker.Observe(CompanionMoodEventDelegationDone)
	if afterDelDone.Stress >= afterDelStart.Stress || afterDelDone.Rapport <= afterDelStart.Rapport {
		t.Fatalf("delegation_done did not ease stress / raise rapport: %+v", afterDelDone)
	}

	// Repeated idle ticks drop energy into "sleepy".
	tracker.Reset()
	var sleepy CompanionMoodState
	for range 4 {
		sleepy = tracker.Observe(CompanionMoodEventIdle)
	}
	if sleepy.Label() != "sleepy" {
		t.Fatalf("idle label = %q, want sleepy (energy=%.2f)", sleepy.Label(), sleepy.Energy)
	}
	compact := sleepy.FormatCompact()
	for _, want := range []string{"mood: sleepy", "energy:", "focus:", "rapport:", "stress:", "empathy:", "last_signal: idle"} {
		if !strings.Contains(compact, want) {
			t.Fatalf("FormatCompact missing %q:\n%s", want, compact)
		}
	}
}

func TestCompanionMoodIdleDecayAndZeroDiskTouches(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	tracker := NewCompanionMoodTracker(func() time.Time { return now }, 20*time.Minute)

	// Perturb stress and energy upward.
	tracker.Observe(CompanionMoodEventDelegationFailed)
	tracker.Observe(CompanionMoodEventDelegationFailed)
	peaked := tracker.Snapshot()
	base := CompanionMoodBaseline()
	if peaked.Stress <= base.Stress+0.25 {
		t.Fatalf("expected elevated stress before decay: %+v", peaked)
	}

	// Clock moving backwards must not corrupt or reverse-decay mood.
	now = now.Add(-5 * time.Minute)
	if skewed := tracker.Snapshot(); skewed.Stress != peaked.Stress {
		t.Fatalf("backward clock skew mutated stress: got %.4f want %.4f", skewed.Stress, peaked.Stress)
	}

	// Advance by exactly 1*tau -> delta from baseline shrinks by 1/e.
	now = time.Date(2026, 11, 28, 12, 20, 0, 0, time.UTC)
	decayed := tracker.Snapshot()
	wantStress := base.Stress + (peaked.Stress-base.Stress)*math.Exp(-1)
	if math.Abs(decayed.Stress-wantStress) > 0.002 {
		t.Fatalf("stress after 1*tau = %.4f, want %.4f", decayed.Stress, wantStress)
	}

	// Advance far into idle -> converges and snaps cleanly to baseline.
	now = now.Add(6 * time.Hour)
	settled := tracker.Snapshot()
	if settled.Energy != base.Energy || settled.Focus != base.Focus || settled.Rapport != base.Rapport || settled.Stress != base.Stress || settled.Empathy != base.Empathy {
		t.Fatalf("long idle did not settle to baseline: got %+v want %+v", settled, base)
	}
	if settled.LastEvent != "" {
		t.Fatalf("settled baseline retained stale LastEvent %q", settled.LastEvent)
	}

	// Verify daemon mood ticks touch ZERO files on disk (performance.md).
	stateDir := t.TempDir()
	d := &Daemon{dir: stateDir, home: t.TempDir()}
	d.SetCompanionMoodClock(func() time.Time { return now })
	for _, ev := range []CompanionMoodEvent{
		CompanionMoodEventUserMessage,
		CompanionMoodEventKnock,
		CompanionMoodEventToolError,
		CompanionMoodEventCommit,
		CompanionMoodEventDelegationStart,
		CompanionMoodEventDelegationDone,
		CompanionMoodEventIdle,
	} {
		d.ObserveCompanionMood(ev)
		now = now.Add(time.Minute)
		_ = d.CompanionMoodSnapshot()
	}
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatalf("ReadDir(stateDir): %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("mood ticks created unexpected files in stateDir: %v", entries)
	}
	if d.companionMood.TickCount() != 7 {
		t.Fatalf("TickCount = %d, want 7", d.companionMood.TickCount())
	}
}

func TestCompanionMoodConcurrentRaceSafety(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	tracker := NewCompanionMoodTracker(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		now = now.Add(time.Second)
		return now
	}, 10*time.Minute)

	events := []CompanionMoodEvent{
		CompanionMoodEventUserMessage,
		CompanionMoodEventKnock,
		CompanionMoodEventToolError,
		CompanionMoodEventCommit,
		CompanionMoodEventIdle,
		CompanionMoodEventDelegationStart,
		CompanionMoodEventDelegationDone,
	}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				s := tracker.Observe(events[(id+i)%len(events)])
				if s.Energy < 0 || s.Energy > 1 || s.Stress < 0 || s.Stress > 1 {
					t.Errorf("out-of-range mood state: %+v", s)
				}
				_ = tracker.Snapshot().FormatCompact()
			}
		}(g)
	}
	wg.Wait()
	if tracker.TickCount() != 400 {
		t.Fatalf("TickCount = %d, want 400", tracker.TickCount())
	}
}

func TestCompanionMoodWirePayloadBreakoutAndZeroDiskIO(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Date(2026, 11, 29, 2, 0, 0, 0, time.UTC)
	d := &Daemon{dir: stateDir, home: t.TempDir()}
	d.SetCompanionMoodClock(func() time.Time { return now })

	// 1. CompanionMoodState.Payload() clamps and mirrors Label() across labels.
	d.ObserveCompanionMood(CompanionMoodEventIdle)
	d.ObserveCompanionMood(CompanionMoodEventIdle)
	d.ObserveCompanionMood(CompanionMoodEventIdle)
	d.ObserveCompanionMood(CompanionMoodEventIdle)
	sleepyPayload := d.CompanionMoodSnapshot().Payload()
	if sleepyPayload.Label != "sleepy" || sleepyPayload.Energy > 0.35 {
		t.Fatalf("sleepy payload = %+v, want label=sleepy energy<=0.35", sleepyPayload)
	}

	// 2. PublishCompanionCommand auto-stamps Mood when omitted and preserves T0 breakout fields.
	if ok := d.PublishCompanionCommand(CompanionCommand{
		SessionID:      "alpha01",
		Expression:     "happy",
		Breakout:       "ROAM",
		BreakoutTarget: "prop-fetch",
		TTLms:          4000,
	}); !ok {
		t.Fatal("PublishCompanionCommand returned false")
	}
	_, rawCmd, _ := d.companionCommands.current()
	var decodedCmd CompanionCommand
	if err := json.Unmarshal(rawCmd, &decodedCmd); err != nil {
		t.Fatalf("unmarshal published command: %v", err)
	}
	if decodedCmd.Breakout != "roam" || decodedCmd.BreakoutTarget != "prop-fetch" {
		t.Fatalf("breakout fields = (%q, %q), want (roam, prop-fetch)", decodedCmd.Breakout, decodedCmd.BreakoutTarget)
	}
	if decodedCmd.Mood == nil || decodedCmd.Mood.Label != "sleepy" {
		t.Fatalf("auto-stamped mood = %+v, want sleepy", decodedCmd.Mood)
	}

	// Unknown breakout values drop both Breakout and BreakoutTarget safely (T0 additive).
	if ok := d.PublishCompanionCommand(CompanionCommand{
		SessionID:      "alpha01",
		Breakout:       "teleport",
		BreakoutTarget: "mars",
		TTLms:          2000,
	}); !ok {
		t.Fatal("PublishCompanionCommand(unknown breakout) returned false")
	}
	_, rawUnknown, _ := d.companionCommands.current()
	var decodedUnknown CompanionCommand
	if err := json.Unmarshal(rawUnknown, &decodedUnknown); err != nil {
		t.Fatalf("unmarshal unknown breakout command: %v", err)
	}
	if decodedUnknown.Breakout != "" || decodedUnknown.BreakoutTarget != "" {
		t.Fatalf("invalid breakout was not dropped: (%q, %q)", decodedUnknown.Breakout, decodedUnknown.BreakoutTarget)
	}

	// 3. PublishCompanionBrainState includes additive mood payload.
	d.ObserveCompanionMood(CompanionMoodEventToolError)
	d.ObserveCompanionMood(CompanionMoodEventToolError)
	if seq := d.PublishCompanionBrainState("brain_work_start", "alpha01"); seq <= 0 {
		t.Fatalf("PublishCompanionBrainState seq = %d, want > 0", seq)
	}
	_, rawBrains, _ := d.companionBrainStates.since(0)
	if len(rawBrains) == 0 {
		t.Fatal("companionBrainStates.since(0) returned empty")
	}
	var decodedBrain CompanionBrainStateEvent
	if err := json.Unmarshal(rawBrains[len(rawBrains)-1], &decodedBrain); err != nil {
		t.Fatalf("unmarshal brain state: %v", err)
	}
	if decodedBrain.Mood == nil || decodedBrain.Mood.Stress <= 0.25 {
		t.Fatalf("brain state mood missing or unshifted: %+v", decodedBrain.Mood)
	}

	// 4. Phone snapshot & cached SSE Current() payload track live mood transitions.
	d.companionPhone.SetMoodProviderIfNil(d.companionMoodPayload)
	snap := d.companionPhone.Snapshot()
	if snap.Mood == nil || snap.Mood.Label == "" {
		t.Fatalf("phone snapshot missing mood: %+v", snap)
	}
	// Prime cached s.payload via Current(), then shift mood and verify Current() reflects the new mood.
	_, rawPhoneBefore, _ := d.companionPhone.Current()
	var phoneBefore CompanionPhoneSnapshot
	if err := json.Unmarshal(rawPhoneBefore, &phoneBefore); err != nil {
		t.Fatalf("unmarshal phone Current() before mood shift: %v", err)
	}
	if phoneBefore.Mood == nil {
		t.Fatalf("phone Current() missing mood before shift: %+v", phoneBefore)
	}
	d.ObserveCompanionMood(CompanionMoodEventCommit)
	d.ObserveCompanionMood(CompanionMoodEventCommit)
	_, rawPhoneAfter, _ := d.companionPhone.Current()
	var phoneAfter CompanionPhoneSnapshot
	if err := json.Unmarshal(rawPhoneAfter, &phoneAfter); err != nil {
		t.Fatalf("unmarshal phone Current() after mood shift: %v", err)
	}
	if phoneAfter.Mood == nil || phoneAfter.Mood.Energy <= phoneBefore.Mood.Energy {
		t.Fatalf("phone Current() served stale cached mood: before=%+v after=%+v", phoneBefore.Mood, phoneAfter.Mood)
	}

	// 4b. handleCompanionPhoneSend rejects empty text without mutating mood, and on valid text
	// publishes post-event mood to BOTH the HTTP response and cached SSE Current() payload.
	moodBeforeSend := d.CompanionMoodSnapshot()
	emptyReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/companion/phone/send", strings.NewReader(`{"text":"   "}`))
	emptyReq.RemoteAddr = "127.0.0.1:12345"
	emptyReq.Host = "127.0.0.1"
	emptyReq.Header.Set("Origin", "http://127.0.0.1")
	emptyRec := httptest.NewRecorder()
	d.handleCompanionPhoneSend(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusBadRequest {
		t.Fatalf("empty phone send status = %d, want 400", emptyRec.Code)
	}
	if got := d.CompanionMoodSnapshot(); got.Rapport != moodBeforeSend.Rapport || got.Energy != moodBeforeSend.Energy {
		t.Fatalf("empty phone send mutated mood: before=%+v after=%+v", moodBeforeSend, got)
	}
	sendReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/companion/phone/send", strings.NewReader(`{"text":"hello companion"}`))
	sendReq.RemoteAddr = "127.0.0.1:12345"
	sendReq.Host = "127.0.0.1"
	sendReq.Header.Set("Origin", "http://127.0.0.1")
	sendRec := httptest.NewRecorder()
	d.handleCompanionPhoneSend(sendRec, sendReq)
	if sendRec.Code != http.StatusOK {
		t.Fatalf("phone send status = %d, body = %s", sendRec.Code, sendRec.Body.String())
	}
	var sendResp struct {
		Thread CompanionPhoneSnapshot `json:"thread"`
	}
	if err := json.Unmarshal(sendRec.Body.Bytes(), &sendResp); err != nil {
		t.Fatalf("unmarshal phone send response: %v", err)
	}
	_, rawPhoneSent, _ := d.companionPhone.Current()
	var phoneSent CompanionPhoneSnapshot
	if err := json.Unmarshal(rawPhoneSent, &phoneSent); err != nil {
		t.Fatalf("unmarshal phone Current() after send: %v", err)
	}
	if sendResp.Thread.Mood == nil || phoneSent.Mood == nil {
		t.Fatalf("missing mood after phone send: http=%+v sse=%+v", sendResp.Thread.Mood, phoneSent.Mood)
	}
	if phoneSent.Mood.Rapport <= moodBeforeSend.Rapport {
		t.Fatalf("SSE Current() mood did not include user_message boost: before=%.3f sse=%.3f", moodBeforeSend.Rapport, phoneSent.Mood.Rapport)
	}
	if math.Abs(phoneSent.Mood.Rapport-sendResp.Thread.Mood.Rapport) > 1e-6 || math.Abs(phoneSent.Mood.Energy-sendResp.Thread.Mood.Energy) > 1e-6 {
		t.Fatalf("SSE Current() mood (%+v) diverges from HTTP send response (%+v)", phoneSent.Mood, sendResp.Thread.Mood)
	}

	// 5. parseCompanionReply parses valid breakout/breakout_target and drops invalid ones.
	catalog := map[string][]string{"expression": {"happy", "idle"}}
	parsed, ok := parseCompanionReply(`{"expression":"happy","breakout":"bleed","breakout_target":"rail-alert","ttl_ms":3000}`, catalog)
	if !ok {
		t.Fatal("parseCompanionReply valid breakout returned false")
	}
	if parsed.Breakout != "bleed" || parsed.BreakoutTarget != "rail-alert" {
		t.Fatalf("parsed breakout = (%q, %q), want (bleed, rail-alert)", parsed.Breakout, parsed.BreakoutTarget)
	}
	parsedBad, ok := parseCompanionReply(`{"expression":"idle","breakout":"fly","breakout_target":"moon","ttl_ms":3000}`, catalog)
	if !ok {
		t.Fatal("parseCompanionReply invalid breakout returned false")
	}
	if parsedBad.Breakout != "" || parsedBad.BreakoutTarget != "" {
		t.Fatalf("invalid breakout not sanitized: (%q, %q)", parsedBad.Breakout, parsedBad.BreakoutTarget)
	}

	// 6. CompanionAct passes additive breakout + auto-stamped mood through cosmetic broadcast.
	res, err := d.CompanionAct(context.Background(), "owner-phase3", CompanionActRequest{
		SessionID:      "alpha01",
		Expression:     "happy",
		Breakout:       "bleed",
		BreakoutTarget: "rail-alert",
		CosmeticOnly:   true,
	})
	if err != nil {
		t.Fatalf("CompanionAct cosmetic bleed: %v", err)
	}
	if res.WakeReason != CompanionActWakeCosmetic {
		t.Fatalf("CompanionAct wake_reason = %q, want %q", res.WakeReason, CompanionActWakeCosmetic)
	}
	_, rawAct, _ := d.companionCommands.current()
	var decodedAct CompanionCommand
	if err := json.Unmarshal(rawAct, &decodedAct); err != nil {
		t.Fatalf("unmarshal act command: %v", err)
	}
	if decodedAct.Breakout != "bleed" || decodedAct.BreakoutTarget != "rail-alert" || decodedAct.Mood == nil {
		t.Fatalf("CompanionAct command = %+v, want bleed + rail-alert + mood", decodedAct)
	}

	// Zero files created on disk across all mood/breakout wire operations.
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatalf("ReadDir(stateDir): %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("mood/breakout wire paths created files in stateDir: %v", entries)
	}
}
