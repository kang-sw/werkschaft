package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// awayFixture is an agent-mode daemon on a fixed, settable clock whose fake
// pool hands each prompt to calls and answers with reply (or fails with err).
type awayFixture struct {
	d     *Daemon
	calls chan string
	mu    sync.Mutex
	now   time.Time
	reply string
	err   error
}

func newAwayFixture(t *testing.T) *awayFixture {
	t.Helper()
	f := &awayFixture{calls: make(chan string, 16), now: time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC), reply: `{"quip":"ok","ttl_ms":2000}`}
	d := authFixture(t)
	d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	d.director.pool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
		f.mu.Lock()
		reply, err := f.reply, f.err
		f.mu.Unlock()
		f.calls <- req.Prompt
		return reply, err
	}}
	d.director.now = func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.now
	}
	d.director.coalesceWindow = time.Millisecond
	setCompanionConfig(d, agentCompanion())
	d.SetCompanionPuppeteerTier(func() (CompanionPuppeteerTier, error) {
		return CompanionPuppeteerTier{Harness: "agy", Model: "agy-small"}, nil
	})
	d.SetCompanionBrainReplyID("brainsess")
	t.Cleanup(func() { d.SetCompanionBrainReplyID("") })
	f.d = d
	return f
}

func (f *awayFixture) advance(by time.Duration) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(by)
	return f.now
}

func (f *awayFixture) state() (away bool, awayAt, activeAt time.Time, steps int, dropped map[string]int, spawns, calls int) {
	c := &f.d.director
	c.mu.Lock()
	defer c.mu.Unlock()
	dropped = map[string]int{}
	for k, v := range c.dropped {
		dropped[k] = v
	}
	return c.userAway, c.userAwayAt, c.lastUserActiveAt, c.backoffSteps, dropped, c.spawns, len(c.calls)
}

// await waits for one spawned call (a channel, not a sleep) and its slot release.
func (f *awayFixture) await(t *testing.T, what string) string {
	t.Helper()
	var prompt string
	select {
	case prompt = <-f.calls:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: no call", what)
	}
	waitFor(t, what+" slot release", func() bool {
		f.d.director.mu.Lock()
		defer f.d.director.mu.Unlock()
		return !f.d.director.running
	})
	return prompt
}

// TestCompanionAwayGateDropsEveryNonDirectTrigger: while the user is away the
// focused triggers, the long idle, brain_idle, and every non-direct Brain
// trigger drop with reason "away" before cooldown, cap, or spawn.
func TestCompanionAwayGateDropsEveryNonDirectTrigger(t *testing.T) {
	f := newAwayFixture(t)
	c := &f.d.director
	token := c.openStream()
	yes := true
	at := f.advance(time.Second)
	if !c.reportFocus(token, "sessionone", "default", &yes) {
		t.Fatal("away report refused")
	}
	away, awayAt, _, _, _, _, _ := f.state()
	if !away || !awayAt.Equal(at) {
		t.Fatalf("away=%v at %v, want true at %v", away, awayAt, at)
	}
	c.mu.Lock()
	focus := c.focusLocked().sessionID
	c.resetWatchLocked("sessionone")
	c.mu.Unlock()
	if focus != "sessionone" {
		t.Fatalf("an away report dropped the focus: %q", focus)
	}

	f.d.directorFire("sessionone", companionTriggerTurnEnd)
	f.d.directorFire("sessionone", companionTriggerAsk)
	f.d.directorIdle("sessionone")
	f.d.directorBrainIdle("brainsess")
	for _, kind := range []string{companionTriggerBrainWorkStart, companionTriggerSubagentEvent, companionTriggerBrainReply, companionTriggerError} {
		f.d.directorEnqueueBrain("brainsess", kind)
	}
	// A coalesced trigger flushing after the user left drops too.
	f.d.directorFireBrain("brainsess", companionTriggerBrainWorkStart)

	_, _, _, _, dropped, spawns, calls := f.state()
	if dropped[companionDropAway] != 9 || len(dropped) != 1 {
		t.Fatalf("drops = %v, want away=9 only", dropped)
	}
	c.mu.Lock()
	idleSpent, brainIdleSpent, pending, running, last := c.watch.idleFired, c.brainWatch.idleFired, c.brainPending, c.running, c.lastCall
	c.mu.Unlock()
	if !idleSpent || !brainIdleSpent || pending != nil {
		t.Fatalf("idle spent=%v brain idle spent=%v pending=%v", idleSpent, brainIdleSpent, pending)
	}
	if spawns != 0 || calls != 0 || running || !last.IsZero() || len(f.calls) != 0 {
		t.Fatalf("away charged the limiter: spawns=%d calls=%d running=%v last=%v", spawns, calls, running, last)
	}
}

// TestCompanionAwayWakesOnUserMessageAndActiveReport: a Brain user_message and
// an away=false report both clear away, stamp the activity, and reset the
// backoff; several shells are away only when every live one is.
func TestCompanionAwayWakesOnUserMessageAndActiveReport(t *testing.T) {
	f := newAwayFixture(t)
	c := &f.d.director
	token := c.openStream()
	yes, no := true, false
	c.reportFocus(token, "sessionone", "default", &yes)
	c.mu.Lock()
	c.backoffSteps = 3
	c.mu.Unlock()

	at := f.advance(time.Minute)
	f.d.directorEnqueueBrain("brainsess", companionTriggerUserMessage)
	if prompt := f.await(t, "user_message"); !strings.Contains(prompt, companionTriggerText[companionTriggerUserMessage]) {
		t.Fatalf("user_message prompt:\n%s", prompt)
	}
	away, _, activeAt, steps, dropped, spawns, _ := f.state()
	if away || !activeAt.Equal(at) || steps != 0 || dropped[companionDropAway] != 0 || spawns != 1 {
		t.Fatalf("after user_message: away=%v active=%v steps=%d drops=%v spawns=%d", away, activeAt, steps, dropped, spawns)
	}
	c.mu.Lock()
	streamAway := c.streams[token].away
	c.mu.Unlock()
	if streamAway {
		t.Fatal("user_message left the stream away")
	}

	c.reportFocus(token, "sessionone", "default", &yes)
	c.mu.Lock()
	c.backoffSteps = 4
	c.mu.Unlock()
	at = f.advance(time.Minute)
	c.reportFocus(token, "sessionone", "default", &no)
	if away, _, activeAt, steps, _, _, _ := f.state(); away || !activeAt.Equal(at) || steps != 0 {
		t.Fatalf("after away=false: away=%v active=%v steps=%d", away, activeAt, steps)
	}

	// Two shells: one that never reported counts as active.
	other := c.openStream()
	c.reportFocus(token, "sessionone", "default", &yes)
	if away, _, _, _, _, _, _ := f.state(); away {
		t.Fatal("away while another shell never reported")
	}
	c.reportFocus(other, "", "", &yes)
	if away, _, _, _, _, _, _ := f.state(); !away {
		t.Fatal("not away with every shell away")
	}
	c.closeStream(other)
	if away, _, _, _, _, _, _ := f.state(); !away {
		t.Fatal("closing one away shell woke the other")
	}
	c.closeStream(token)
	if away, _, _, _, _, _, _ := f.state(); away {
		t.Fatal("away with no shell left")
	}
}

// TestCompanionBackoffQuietSchedule: every call spawned with no user
// interaction since the previous call doubles the cooldown, 30s up to the
// 30-minute cap, and real activity resets it.
func TestCompanionBackoffQuietSchedule(t *testing.T) {
	var c companionDirector
	base := 30 * time.Second
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	if r := c.admitLocked(at, base, 120); r != "" {
		t.Fatalf("first call: %q", r)
	}
	c.recordLocked(at)
	c.running = false
	if c.backoffSteps != 0 {
		t.Fatalf("the first call backed off: %d", c.backoffSteps)
	}
	for i, gap := range []time.Duration{30, 60, 120, 240, 480, 960, 1800, 1800} {
		gap *= time.Second
		if got := c.effectiveCooldownLocked(base); got != gap {
			t.Fatalf("step %d: cooldown %v, want %v", i, got, gap)
		}
		if r := c.admitLocked(at.Add(gap-time.Nanosecond), base, 120); r != "cooldown" {
			t.Fatalf("step %d: inside %v: %q", i, gap, r)
		}
		at = at.Add(gap)
		if r := c.admitLocked(at, base, 120); r != "" {
			t.Fatalf("step %d: at %v: %q", i, gap, r)
		}
		c.recordLocked(at)
		c.running = false
	}
	if c.backoffSteps != companionMaxBackoffSteps {
		t.Fatalf("steps = %d, want the cap %d", c.backoffSteps, companionMaxBackoffSteps)
	}
	// A cooldown already past the cap is never shortened.
	if got := c.effectiveCooldownLocked(time.Hour); got != time.Hour {
		t.Fatalf("hour base backed off to %v", got)
	}
	// High priority keeps bypassing the cooldown floor, backoff included.
	if r := c.admitLockedWithPriority(at.Add(time.Second), base, 120, true); r != "" {
		t.Fatalf("high priority under backoff: %q", r)
	}
	c.running = false
	at = at.Add(time.Second)
	c.userActiveLocked(at)
	if c.backoffSteps != 0 || c.effectiveCooldownLocked(base) != base {
		t.Fatalf("activity kept the backoff: %d", c.backoffSteps)
	}
	at = at.Add(base)
	if r := c.admitLocked(at, base, 120); r != "" {
		t.Fatalf("after activity: %q", r)
	}
	c.recordLocked(at)
	if c.backoffSteps != 0 {
		t.Fatalf("a call after activity backed off: %d", c.backoffSteps)
	}
}

// TestCompanionBackoffOnFailedCalls: an Execute error and a discarded reply
// each add a step on top of the quiet step, and a user_message resets them.
func TestCompanionBackoffOnFailedCalls(t *testing.T) {
	f := newAwayFixture(t)
	f.mu.Lock()
	f.err = errors.New("boom")
	f.mu.Unlock()
	f.d.directorFireBrain("brainsess", companionTriggerBrainReply)
	f.await(t, "failing call")
	if _, _, _, steps, _, spawns, _ := f.state(); steps != 1 || spawns != 1 {
		t.Fatalf("after an Execute error: steps=%d spawns=%d, want 1/1", steps, spawns)
	}
	f.mu.Lock()
	f.err, f.reply = nil, "not a command"
	f.mu.Unlock()
	f.advance(time.Second)
	f.d.directorFireBrain("brainsess", companionTriggerBrainReply)
	f.await(t, "discarded call")
	if _, _, _, steps, _, spawns, _ := f.state(); steps != 3 || spawns != 2 {
		t.Fatalf("after a quiet discarded call: steps=%d spawns=%d, want 3/2", steps, spawns)
	}
	f.mu.Lock()
	f.reply = `{"quip":"ok","ttl_ms":2000}`
	f.mu.Unlock()
	f.advance(time.Second)
	f.d.directorEnqueueBrain("brainsess", companionTriggerUserMessage)
	f.await(t, "user_message")
	if _, _, _, steps, _, _, _ := f.state(); steps != 0 {
		t.Fatalf("user_message kept the backoff: %d", steps)
	}
}

// TestCompanionFocusRouteAwayFieldT0: a legacy body without away reports an
// active shell; away true/false move the gate; the omitted field stays off
// the wire.
func TestCompanionFocusRouteAwayFieldT0(t *testing.T) {
	d := authFixture(t)
	cookie := authCookie(t, d)
	post := func(body string) int {
		r := authRequest("POST", companionFocusRoute, body)
		r.AddCookie(cookie)
		r.Header.Set("Origin", companionTestOrigin)
		return authServe(d, r).Code
	}
	token := d.director.openStream()
	state := func() (string, bool, int) {
		d.director.mu.Lock()
		defer d.director.mu.Unlock()
		return d.director.focusLocked().sessionID, d.director.userAway, d.director.backoffSteps
	}
	legacy := `{"token":"` + token + `","sessionId":"sessionone","pack":"default"}`
	if code := post(legacy); code != http.StatusNoContent {
		t.Fatalf("legacy report: %d", code)
	}
	if focus, away, _ := state(); focus != "sessionone" || away {
		t.Fatalf("legacy report: focus=%q away=%v", focus, away)
	}
	if code := post(`{"token":"` + token + `","sessionId":"sessionone","pack":"default","away":true}`); code != http.StatusNoContent {
		t.Fatalf("away report: %d", code)
	}
	if focus, away, _ := state(); focus != "sessionone" || !away {
		t.Fatalf("away report: focus=%q away=%v", focus, away)
	}
	d.director.mu.Lock()
	d.director.backoffSteps = 5
	d.director.mu.Unlock()
	if code := post(`{"token":"` + token + `","sessionId":"","pack":"","away":false}`); code != http.StatusNoContent {
		t.Fatalf("wake report: %d", code)
	}
	if focus, away, steps := state(); focus != "" || away || steps != 0 {
		t.Fatalf("wake report: focus=%q away=%v steps=%d", focus, away, steps)
	}
	if code := post(`{"token":"` + token + `","away":"yes"}`); code != http.StatusBadRequest {
		t.Fatalf("mistyped away: %d", code)
	}
	raw, _ := json.Marshal(companionFocusReport{Token: "t", SessionID: "s", Pack: "p"})
	if strings.Contains(string(raw), "away") {
		t.Fatalf("an active report put away on the wire: %s", raw)
	}
}

// TestCompanionClickOnlyGesturesNeverDirected: the glass-knock reactions are
// not in the Puppeteer vocabulary, even through a custom catalog key.
func TestCompanionClickOnlyGesturesNeverDirected(t *testing.T) {
	pack := companionPackData{renderer: companionPackRendererVRM, dicts: map[string][]string{
		"gestures": append(slices.Clone(companionVrmGestures), "knock_startle"),
	}}
	catalog := &CompanionActionCatalog{Actions: []CompanionAction{{Key: "wakeup_jolt"}, {Key: "annoyed_tap"}, {Key: "bow_deep"}}}
	allowed := companionAllowedIDs(pack, catalog)
	for id := range companionClickOnlyGestures {
		if slices.Contains(companionVrmGestures, id) || slices.Contains(allowed["gesture"], id) {
			t.Fatalf("click-only gesture %q is directable: %v", id, allowed["gesture"])
		}
	}
	if !slices.Contains(allowed["gesture"], "bow_deep") || !slices.Contains(allowed["gesture"], "wave") {
		t.Fatalf("allowed gestures lost directable ids: %v", allowed["gesture"])
	}
	if cmd, ok := parseCompanionReply(`{"gesture":"knock_startle","quip":"hi"}`, allowed); ok && cmd.Gesture == "knock_startle" {
		t.Fatal("a reply naming knock_startle kept the gesture")
	}
}
