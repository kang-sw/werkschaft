package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// leadNudgeFixture is an awayFixture whose fake pool hands each full request
// to reqs, with sessionone focused and the session rings pinned. Its coalesce
// window is an hour, so a test ends the window by hand (flush) unless it opts
// into the real one.
type leadNudgeFixture struct {
	*awayFixture
	reqs  chan CompanionEphemeralRequest
	token string
}

func newLeadNudgeFixture(t *testing.T) *leadNudgeFixture {
	t.Helper()
	f := newAwayFixture(t)
	l := &leadNudgeFixture{awayFixture: f, reqs: make(chan CompanionEphemeralRequest, 16)}
	f.d.director.pool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
		l.reqs <- req
		return `{"quip":"listening","ttl_ms":2000}`, nil
	}}
	f.d.director.lead.window = time.Hour
	for _, s := range []string{"sessionone", "sessiontwo", "brainsess"} {
		unpin := wslive.PinRing(wslive.RingDir(SessionDir(f.d.dir, s)))
		t.Cleanup(func() { _ = unpin() })
	}
	l.token = f.d.director.openStream()
	f.d.director.report(l.token, "sessionone", "default")
	t.Cleanup(func() {
		c := &f.d.director
		c.mu.Lock()
		defer c.mu.Unlock()
		c.clearLeadNudgeLocked()
		c.clearBrainPendingLocked()
		for _, w := range []*companionWatch{&c.watch, &c.brainWatch} {
			if w.idle != nil {
				w.idle.Stop()
			}
		}
	})
	return l
}

// add appends entries to session's ring in one batch and runs the
// ring-append hook, as a hosted slot does; the clock moves a second first.
func (l *leadNudgeFixture) add(t *testing.T, session string, entries ...wslive.RingEntry) {
	t.Helper()
	l.advance(time.Second)
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(l.d.dir, session)), entries); err != nil {
		t.Fatal(err)
	}
	l.d.directorObserveRing(session)
}

// pending is the waiting nudge's text and sequence; ok is false when none waits.
func (l *leadNudgeFixture) pending() (text string, seq uint64, ok bool) {
	c := &l.d.director
	c.mu.Lock()
	defer c.mu.Unlock()
	if p := c.lead.pending; p != nil {
		return p.text, p.seq, true
	}
	return "", 0, false
}

// flush ends the waiting nudge's window now.
func (l *leadNudgeFixture) flush(t *testing.T) {
	t.Helper()
	_, seq, ok := l.pending()
	if !ok {
		t.Fatal("no lead nudge pending")
	}
	l.d.directorFlushLeadNudge(seq)
}

// admitted reports whether a call holds the running slot: admission reserves
// it under the lock before the call's goroutine starts, so right after a
// flush returns it tells an admitted nudge from a dropped one.
func (l *leadNudgeFixture) admitted() bool {
	l.d.director.mu.Lock()
	defer l.d.director.mu.Unlock()
	return l.d.director.running
}

// next waits for one spawned call (a channel, not a sleep) and its slot release.
func (l *leadNudgeFixture) next(t *testing.T, what string) CompanionEphemeralRequest {
	t.Helper()
	var req CompanionEphemeralRequest
	select {
	case req = <-l.reqs:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: no call", what)
	}
	waitFor(t, what+" slot release", func() bool { return !l.admitted() })
	return req
}

// quiet asserts no call ran or holds the slot.
func (l *leadNudgeFixture) quiet(t *testing.T, what string) {
	t.Helper()
	if l.admitted() {
		t.Fatalf("%s: a call holds the running slot", what)
	}
	select {
	case req := <-l.reqs:
		t.Fatalf("%s spawned a call:\n%s", what, req.Prompt)
	default:
	}
}

func (l *leadNudgeFixture) drops() map[string]int {
	_, _, _, _, dropped, _, _ := l.state()
	return dropped
}

func leadTerminal(text string) wslive.RingEntry {
	return wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: text}
}

// leadBoard is a whiteboard user entry of one <ws:user> envelope around body.
func leadBoard(body string) wslive.RingEntry {
	return wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: leadEnvelope(body)}
}

func leadEnvelope(body string) string {
	return `<ws:user at="2026-11-29T18:00+09:00">` + "\n" + body + "\n</ws:user>"
}

// TestCompanionLeadUserProse: only the user's own words make a nudge. Bare
// board picks, exec notices, and scheduled prompts are not prose; a ^ note,
// typed parts after the block, a selection memo, terminal text, and unparsed
// text are. A quoted mention stands in only for a message with nothing else,
// so a long quote never crowds the memo out of the cut.
func TestCompanionLeadUserProse(t *testing.T) {
	answers := leadEnvelope("<wb:answers>\n03=a\n04..06=ok\n</wb:answers>")
	exec := `<ws:exec at="2026-11-29T18:00+09:00" id="job1">` + "\nexited 0\n</ws:exec>"
	cron := `<ws:cron id="c1" name="daily" at="2026-11-29T18:00+09:00">` + "\nrun the report\n</ws:cron>"
	mention := `<wb:mention topic="ship-gate" id="03">a &lt; b</wb:mention>`
	// sel is a composer push as the server serializes it (wsinbox.SelectionBlock).
	sel := func(memo string, quotes ...string) string {
		var ms []wsinbox.Mention
		for _, q := range quotes {
			ms = append(ms, wsinbox.Mention{Topic: "ship-gate", ID: "03", Text: q})
		}
		block, err := wsinbox.SelectionBlock(wsinbox.Selection{Mentions: ms, Comment: memo})
		if err != nil {
			t.Fatal(err)
		}
		return block
	}
	longQuote := strings.TrimSpace(strings.Repeat("quoted board text ", 30))
	oneLine := `<wb:selection><wb:mention topic="t">q</wb:mention><wb:comment>c</wb:comment></wb:selection>`
	for _, tc := range []struct{ name, text, want string }{
		{"selection memo", leadEnvelope(sel("is this safe?", "a < b")), "is this safe?"},
		{"selection after answers", leadEnvelope("<wb:answers>\n03=a\n</wb:answers>\n\n" + sel("and this one", "x")), "and this one"},
		{"long quote, short memo", leadEnvelope(sel("why so slow?", longQuote, "second quote")), "why so slow?"},
		{"long quote after answers", leadEnvelope("<wb:answers>\n03=a\n</wb:answers>\n\n" + sel("look here", longQuote)), "look here"},
		{"selection memo, then typed text", leadEnvelope(sel("memo", "q") + "\n\nalso this"), "memo also this"},
		{"selection without a memo", leadEnvelope(sel("", "a < b")), "a < b"},
		{"answer note beside a bare quote", leadEnvelope("<wb:answers>\n03=b^why?\n</wb:answers>\n\n" + sel("", longQuote)), "why?"},
		{"mention, then typed text", leadEnvelope("<wb:answers>\n03=a\n</wb:answers>\n\n" + mention + "\n\nsee this"), "see this"},
		{"unserialized selection stays literal", leadEnvelope(oneLine), oneLine},
		{"empty", "", ""},
		{"blank", " \n\t ", ""},
		{"terminal", "fix the build\nplease", "fix the build please"},
		{"answers only", answers, ""},
		{"answers only, no envelope", "<wb:answers>\n1=a\n</wb:answers>", ""},
		{"answers only, two envelopes", answers + "\n\n" + leadEnvelope("<wb:answers>\n07=b\n</wb:answers>"), ""},
		{"answers and typed text", leadEnvelope("<wb:answers>\n03=a\n</wb:answers>\n\nship it"), "ship it"},
		{"answers then a typed envelope", answers + "\n\n" + leadEnvelope("and this"), "and this"},
		{"answer note", leadEnvelope("<wb:answers>\n03=b^why not a?\\nreally\n</wb:answers>"), "why not a? really"},
		{"topic note", leadEnvelope("<wb:answers>\n03=a\n[ship-gate]^looks risky\n</wb:answers>"), "looks risky"},
		{"answers and a bare mention", leadEnvelope("<wb:answers>\n03=a\n</wb:answers>\n\n" + mention), "a < b"},
		{"typed text only", leadEnvelope("hello lead"), "hello lead"},
		{"voice input prose", leadEnvelope(wsinbox.VoiceInputTag + "\nhello by voice"), "hello by voice"},
		{"voice input bare answers only", leadEnvelope(wsinbox.VoiceInputTag + "\n<wb:answers>\n03=a\n04..06=ok\n</wb:answers>"), ""},
		{"voice input answers and prose", leadEnvelope(wsinbox.VoiceInputTag + "\n<wb:answers>\n03=a\n</wb:answers>\n\nship it by voice"), "ship it by voice"},
		{"voice input answers with note", leadEnvelope(wsinbox.VoiceInputTag + "\n<wb:answers>\n03=b^why not a?\n</wb:answers>"), "why not a?"},
		{"voice input tag only", leadEnvelope(wsinbox.VoiceInputTag), ""},
		{"voice input mid-body literal", leadEnvelope("discussing\n" + wsinbox.VoiceInputTag), "discussing " + wsinbox.VoiceInputTag},
		{"exec notice", exec, ""},
		{"scheduled prompt", cron, ""},
		{"exec notice beside typed text", exec + "\n\n" + leadEnvelope("hi"), "hi"},
		{"malformed envelope", `<ws:user at="never">` + "\nhi\n</ws:user>", `<ws:user at="never"> hi </ws:user>`},
	} {
		if got := companionLeadUserProse(tc.text); got != tc.want {
			t.Errorf("%s: companionLeadUserProse = %q, want %q", tc.name, got, tc.want)
		}
	}
	long := strings.Repeat("word ", 100)
	if got := companionLeadUserProse(long); len([]rune(got)) != companionDigestEntryRunes || !strings.HasSuffix(got, "…") {
		t.Errorf("long prose not cut to %d runes: %d %q", companionDigestEntryRunes, len([]rune(got)), got)
	}
	if got := companionLeadUserProse(leadEnvelope(sel("", longQuote))); len([]rune(got)) != companionDigestEntryRunes || !strings.HasPrefix(got, "quoted board text") {
		t.Errorf("a bare long quote not cut to %d runes: %d %q", companionDigestEntryRunes, len([]rune(got)), got)
	}
}

// TestCompanionLeadNudgeProseWakesAndFiresOnBodyTier: a focused lead prose
// message wakes the away gate and resets the backoff at once, waits in the
// window without holding the running slot, then fires lead_user_message on
// the body tier at high priority, past a cooldown a regular trigger would hit.
func TestCompanionLeadNudgeProseWakesAndFiresOnBodyTier(t *testing.T) {
	l := newLeadNudgeFixture(t)
	c := &l.d.director
	yes := true
	c.reportFocus(l.token, "sessionone", "default", &yes)
	last := l.advance(0)
	c.mu.Lock()
	c.backoffSteps = 3
	c.lastCall, c.calls = last, []time.Time{last}
	c.mu.Unlock()

	l.add(t, "sessionone", leadTerminal("please fix the flaky\ntest"))
	at := l.advance(0)
	text, _, ok := l.pending()
	if !ok || text != "please fix the flaky test" {
		t.Fatalf("pending %v %q", ok, text)
	}
	away, _, activeAt, steps, _, spawns, _ := l.state()
	c.mu.Lock()
	streamAway := c.streams[l.token].away
	c.mu.Unlock()
	if away || streamAway || !activeAt.Equal(at) || steps != 0 {
		t.Fatalf("no wake: away=%v stream away=%v active=%v steps=%d", away, streamAway, activeAt, steps)
	}
	if l.admitted() || spawns != 0 {
		t.Fatalf("the window held the slot or spawned: running=%v spawns=%d", l.admitted(), spawns)
	}
	// A regular trigger here is inside the 30s cooldown.
	c.mu.Lock()
	regular := c.admitLocked(at, 30*time.Second, 20)
	c.mu.Unlock()
	if regular != "cooldown" {
		t.Fatalf("regular admission %q, want cooldown", regular)
	}

	seq, _, _ := l.d.companionCommands.current()
	l.flush(t)
	req := l.next(t, "lead_user_message")
	if req.Harness != "agy" || req.Model != "agy-small" {
		t.Fatalf("call on %q/%q, want the body tier agy/agy-small", req.Harness, req.Model)
	}
	if !strings.Contains(req.Prompt, "Trigger: "+companionLeadUserMessageText) || strings.Contains(req.Prompt, companionTriggerText[companionTriggerUserMessage]) {
		t.Fatalf("prompt trigger:\n%s", req.Prompt)
	}
	session := between(t, req.Prompt, "<<<SESSION\n", "SESSION>>>")
	for _, want := range []string{"turn: active", "lead: thinking", "newest_user_message: please fix the flaky test"} {
		if !strings.Contains(session, want) {
			t.Fatalf("digest lacks %q:\n%s", want, session)
		}
	}
	next, payload, _ := l.d.companionCommands.current()
	var cmd CompanionCommand
	if next == seq || json.Unmarshal(payload, &cmd) != nil {
		t.Fatalf("nothing published: %s", payload)
	}
	if cmd.Priority != companionPriorityHigh || cmd.SessionID != "sessionone" || cmd.Source != "puppeteer" || cmd.Quip != "listening" {
		t.Fatalf("published %+v", cmd)
	}
	c.mu.Lock()
	lastCall, lastAt, calls := c.lastCall, c.lead.lastAt, len(c.calls)
	c.mu.Unlock()
	if !lastCall.Equal(at) || !lastAt.Equal(at) || calls != 2 {
		t.Fatalf("charged lastCall=%v lastAt=%v calls=%d, want %v %v 2", lastCall, lastAt, calls, at, at)
	}
}

// TestCompanionLeadNudgeAnswersOnlyStampsActivityOnly: a bare board click
// resets the activity and backoff without a nudge or a wake; the same click
// with typed words fires.
func TestCompanionLeadNudgeAnswersOnlyStampsActivityOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	l := newLeadNudgeFixture(t)
	c := &l.d.director
	yes := true
	c.reportFocus(l.token, "sessionone", "default", &yes)
	c.mu.Lock()
	c.backoffSteps = 3
	c.mu.Unlock()

	l.add(t, "sessionone", leadBoard("<wb:answers>\n03=a\n04..06=ok\n</wb:answers>"))
	at := l.advance(0)
	away, _, activeAt, steps, _, _, _ := l.state()
	if !activeAt.Equal(at) || steps != 0 {
		t.Fatalf("answers-only click: active=%v steps=%d", activeAt, steps)
	}
	if _, _, ok := l.pending(); ok || !away {
		t.Fatalf("answers-only click scheduled a nudge (%v) or woke the gate (away=%v)", ok, away)
	}
	l.quiet(t, "answers-only click")

	l.add(t, "sessionone", leadBoard("<wb:answers>\n03=a\n</wb:answers>\n\nship it once the tests pass"))
	text, _, ok := l.pending()
	if away, _, _, _, _, _, _ := l.state(); !ok || text != "ship it once the tests pass" || away {
		t.Fatalf("answers with typed text: pending %v %q away=%v", ok, text, away)
	}
	l.flush(t)
	if req := l.next(t, "answers with typed text"); !strings.Contains(req.Prompt, "newest_user_message: ship it once the tests pass") {
		t.Fatalf("prompt:\n%s", req.Prompt)
	}
}

// TestCompanionLeadNudgeSkips: an exec wake, empty text, a Puppeteer
// self-record, an unfocused session's message, and Brain's own chat make no
// lead_user_message.
func TestCompanionLeadNudgeSkips(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	l := newLeadNudgeFixture(t)
	before := l.advance(0)
	l.add(t, "sessionone", wslive.RingEntry{Kind: wslive.RingWake, Cause: "background_exit", Source: "job1", Text: "exited 0"})
	l.add(t, "sessionone", leadTerminal(" \n "))
	if _, _, ok := l.pending(); ok {
		t.Fatal("an exec wake or empty text scheduled a nudge")
	}
	if _, _, activeAt, _, _, _, _ := l.state(); !activeAt.After(before) {
		t.Fatal("an empty user entry is still the user's: no activity stamped")
	}
	stamped := l.advance(0)
	l.add(t, "sessionone", wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Source: "puppeteer", Text: "hi from me"})
	if _, _, activeAt, _, _, _, _ := l.state(); !activeAt.Equal(stamped) {
		t.Fatalf("a Puppeteer self-record stamped activity at %v", activeAt)
	}
	if got := l.drops()["self-loop"]; got != 1 {
		t.Fatalf("self-loop drops %d, want 1", got)
	}
	l.add(t, "sessiontwo", leadTerminal("not the focused tab"))
	if _, _, ok := l.pending(); ok {
		t.Fatal("a self-record or an unfocused message scheduled a nudge")
	}
	l.quiet(t, "skipped records")

	// Brain's own chat is Brain's user_message, never the lead's nudge.
	l.add(t, "brainsess", leadTerminal("hey brain"))
	if _, _, ok := l.pending(); ok {
		t.Fatal("Brain chat scheduled a lead nudge")
	}
	req := l.next(t, "brain user_message")
	if !strings.Contains(req.Prompt, companionTriggerText[companionTriggerUserMessage]) || strings.Contains(req.Prompt, companionLeadUserMessageText) {
		t.Fatalf("Brain chat prompt:\n%s", req.Prompt)
	}
}

// TestCompanionLeadNudgeCoalesceBurstGuardCapBusy: a burst folds into one
// nudge with the newest text; a second nudge inside 10s drops to the burst
// guard, one at 10s passes the 30s cooldown, and busy and the cap still hold.
func TestCompanionLeadNudgeCoalesceBurstGuardCapBusy(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	l := newLeadNudgeFixture(t)
	c := &l.d.director
	l.add(t, "sessionone", leadTerminal("one"))
	_, first, _ := l.pending()
	l.add(t, "sessionone", leadTerminal("two"))
	l.add(t, "sessionone", leadTerminal("three"))
	text, seq, ok := l.pending()
	if !ok || text != "three" || seq != first || l.drops()["coalesced"] != 2 {
		t.Fatalf("burst: pending %v %q seq %d (first %d) drops %v", ok, text, seq, first, l.drops())
	}
	l.flush(t)
	l.next(t, "coalesced nudge")
	admittedAt := l.advance(0)
	if _, _, _, _, _, spawns, _ := l.state(); spawns != 1 {
		t.Fatalf("burst spawned %d calls, want 1", spawns)
	}

	l.advance(4 * time.Second)
	l.add(t, "sessionone", leadTerminal("four")) // 5s after the last nudge
	l.flush(t)
	l.quiet(t, "inside the burst guard")
	if got := l.drops()[companionDropBurstGuard]; got != 1 {
		t.Fatalf("burst-guard drops %d, want 1", got)
	}

	l.advance(admittedAt.Add(companionLeadUserBurstGuard - time.Second).Sub(l.advance(0)))
	l.add(t, "sessionone", leadTerminal("five")) // exactly 10s, inside the 30s cooldown
	l.flush(t)
	l.next(t, "nudge after the burst guard")

	l.advance(companionLeadUserBurstGuard)
	c.mu.Lock()
	c.running = true
	c.mu.Unlock()
	l.add(t, "sessionone", leadTerminal("six"))
	l.flush(t)
	c.mu.Lock()
	c.running = false
	c.mu.Unlock()
	l.quiet(t, "busy")

	l.advance(companionLeadUserBurstGuard)
	c.mu.Lock()
	c.calls = nil
	for range agentCompanion().AgentHourlyCap {
		c.calls = append(c.calls, l.advance(0))
	}
	c.mu.Unlock()
	l.add(t, "sessionone", leadTerminal("seven"))
	l.flush(t)
	l.quiet(t, "over the cap")
	// The spawned "five" call logged and reset the earlier drops.
	if d := l.drops(); d["busy"] != 1 || d["cap"] != 1 || len(d) != 2 {
		t.Fatalf("drops %v, want busy=1 cap=1", d)
	}
	if _, _, _, _, _, spawns, _ := l.state(); spawns != 2 {
		t.Fatalf("spawns %d, want 2", spawns)
	}
}

// TestCompanionLeadNudgeReplacedByOtherSessionRecordsDrop: a message on
// another session replaces the waiting nudge and records the "unfocused"
// drop; the first message on an idle director records none.
func TestCompanionLeadNudgeReplacedByOtherSessionRecordsDrop(t *testing.T) {
	l := newLeadNudgeFixture(t)
	c := &l.d.director
	schedule := func(session, text string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		l.d.scheduleLeadNudgeLocked(session, text, l.advance(0))
	}
	schedule("sessionone", "one")
	if got := l.drops()["unfocused"]; got != 0 {
		t.Fatalf("first nudge recorded unfocused drops %d, want 0", got)
	}
	_, first, _ := l.pending()
	schedule("sessiontwo", "two")
	text, seq, ok := l.pending()
	if !ok || text != "two" || seq == first || l.drops()["unfocused"] != 1 {
		t.Fatalf("replaced: pending %v %q seq %d (first %d) drops %v", ok, text, seq, first, l.drops())
	}
}

// TestCompanionLeadNudgeDropsWhenStale: a turn end after the message (in ring
// order or on the snapshot), a focus change, or a watermark moved before the
// flush drops the waiting nudge; a snapshot turn that only rolled over to a
// new running turn keeps it.
func TestCompanionLeadNudgeDropsWhenStale(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	l := newLeadNudgeFixture(t)
	c := &l.d.director
	turn := wslive.RingEntry{Kind: wslive.RingTurn, Done: 2}

	l.add(t, "sessionone", leadTerminal("first"))
	_, seq, _ := l.pending()
	l.add(t, "sessionone", turn)
	if _, _, ok := l.pending(); ok || l.drops()[companionDropTurnEnded] != 1 {
		t.Fatalf("ring turn end: pending %v drops %v", ok, l.drops())
	}
	l.d.directorFlushLeadNudge(seq) // the cancelled timer's late flush
	l.quiet(t, "ring turn end")

	// The message and its turn end in one batch: nothing waits.
	l.add(t, "sessionone", leadTerminal("quick"), turn)
	if _, _, ok := l.pending(); ok {
		t.Fatal("a message answered in the same batch scheduled a nudge")
	}

	// Snapshot turn end: the lead went idle after the message.
	l.d.directorObserveSnapshot("sessionone", &wslive.Snapshot{Lead: wslive.Lead{TurnStartedAt: 5}}, true)
	l.add(t, "sessionone", leadTerminal("second"))
	l.d.directorObserveSnapshot("sessionone", &wslive.Snapshot{Lead: wslive.Lead{TurnStartedAt: 9}}, true)
	if _, _, ok := l.pending(); !ok {
		t.Fatal("a turn rolled over to a new running turn dropped the nudge")
	}
	l.d.directorObserveSnapshot("sessionone", &wslive.Snapshot{}, true)
	if _, _, ok := l.pending(); ok || l.drops()[companionDropTurnEnded] != 2 {
		t.Fatalf("snapshot turn end: pending %v drops %v", ok, l.drops())
	}

	// A watermark moved without the eager cancel still drops at the flush.
	l.add(t, "sessionone", leadTerminal("third"))
	c.mu.Lock()
	c.lead.turnEnds++
	c.mu.Unlock()
	l.flush(t)
	l.quiet(t, "watermark")
	if got := l.drops()[companionDropTurnEnded]; got != 3 {
		t.Fatalf("turn-ended drops %d, want 3", got)
	}

	// Focus moves during the window.
	l.add(t, "sessionone", leadTerminal("fourth"))
	c.reportFocus(l.token, "sessiontwo", "default", nil)
	if _, _, ok := l.pending(); ok || l.drops()["unfocused"] != 1 {
		t.Fatalf("focus change: pending %v drops %v", ok, l.drops())
	}

	// The away gate is re-checked at the flush (the embodiment lease and the
	// other memory gates: TestCompanionLeadNudgeMemoryGatesSkipTier).
	c.reportFocus(l.token, "sessionone", "default", nil)
	l.add(t, "sessionone", leadTerminal("fifth"))
	yes := true
	c.reportFocus(l.token, "sessionone", "default", &yes)
	l.flush(t)
	l.quiet(t, "away at the flush")
	if got := l.drops()[companionDropAway]; got != 1 {
		t.Fatalf("away drops %d, want 1", got)
	}
}

// TestCompanionLeadNudgeThenTurnEndInsideCooldown runs a hosted focused lead
// end to end with no body-tier callback: the nudge falls back to the session
// harness's small tier, charges the cooldown, and the turn end that follows
// within 30s drops there, so one exchange shows one bubble.
func TestCompanionLeadNudgeThenTurnEndInsideCooldown(t *testing.T) {
	calls := make(chan CompanionEphemeralRequest, 4)
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.CompanionPool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
			calls <- req
			return `{"quip":"on it"}`, nil
		}}
	})
	f.d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	setCompanionConfig(f.d, agentCompanion())
	c := &f.d.director
	c.mu.Lock()
	c.lead.window = time.Millisecond
	c.mu.Unlock()
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, "livesession"))
	if !ok {
		t.Fatal("no hosted slot")
	}
	// The slot's Close schedules an index re-read whose drain can reach the
	// conversation index; settle it before the fixture's Daemon.Close waits
	// on that index's backfill group.
	defer func() {
		slot.Close()
		f.d.index.Settle()
	}()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.clearLeadNudgeLocked()
		if c.watch.idle != nil {
			c.watch.idle.Stop()
		}
	}()
	token := c.openStream()
	c.report(token, "livesession", "default")
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 1, Lead: wslive.Lead{TurnStartedAt: 5}})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{leadTerminal("why is CI red?")}); err != nil {
		t.Fatal(err)
	}
	slot.RingAppended()
	var got CompanionEphemeralRequest
	select {
	case got = <-calls:
	case <-time.After(10 * time.Second):
		t.Fatal("the user message spawned no nudge")
	}
	if got.Harness != "claude" || got.Model == "" || !strings.Contains(got.Prompt, companionLeadUserMessageText) {
		t.Fatalf("nudge on %q/%q:\n%s", got.Harness, got.Model, got.Prompt)
	}
	waitFor(t, "nudge slot release", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return !c.running
	})
	slot.Publish(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 2})
	select {
	case extra := <-calls:
		t.Fatalf("the turn end inside the cooldown spawned a call:\n%s", extra.Prompt)
	case <-time.After(300 * time.Millisecond):
	}
	c.mu.Lock()
	cooldown, spawns := c.dropped["cooldown"], c.spawns
	c.mu.Unlock()
	if cooldown != 1 || spawns != 1 {
		t.Fatalf("cooldown drops %d spawns %d, want 1/1", cooldown, spawns)
	}
}

// TestCompanionLeadNudgeMemoryGatesSkipTier: every memory gate drops the
// waiting nudge at its flush without calling the body-tier callback (it reads
// config); a failing callback drops as tier-error after one call.
func TestCompanionLeadNudgeMemoryGatesSkipTier(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	l := newLeadNudgeFixture(t)
	c := &l.d.director
	var tierCalls atomic.Int32
	var tierFails atomic.Bool
	l.d.SetCompanionPuppeteerTier(func() (CompanionPuppeteerTier, error) {
		tierCalls.Add(1)
		if tierFails.Load() {
			return CompanionPuppeteerTier{}, errors.New("no body tier")
		}
		return CompanionPuppeteerTier{Harness: "agy", Model: "agy-small"}, nil
	})
	locked := func(fn func()) func() {
		return func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			fn()
		}
	}
	yes := true
	for _, tc := range []struct {
		reason      string
		set, undo   func()
		wantTierRun int32
	}{
		{reason: companionDropTurnEnded, set: locked(func() { c.lead.turnEnds++ })},
		{reason: companionDropAway,
			set:  func() { c.reportFocus(l.token, "sessionone", "default", &yes) },
			undo: func() { c.reportFocus(l.token, "sessionone", "default", nil) }},
		{reason: companionDropBurstGuard,
			set:  locked(func() { c.lead.lastAt = c.clock().Add(-companionLeadUserBurstGuard + time.Second) }),
			undo: locked(func() { c.lead.lastAt = time.Time{} })},
		{reason: "busy", set: locked(func() { c.running = true }), undo: locked(func() { c.running = false })},
		{reason: "cap",
			set: locked(func() {
				for range agentCompanion().AgentHourlyCap {
					c.calls = append(c.calls, c.clock())
				}
			}),
			undo: locked(func() { c.calls = nil })},
		{reason: "tier-error", set: func() { tierFails.Store(true) }, undo: func() { tierFails.Store(false) }, wantTierRun: 1},
		// Last: the test holds the lease to its end.
		{reason: "embodiment-lease", set: func() {
			if _, err := l.d.CompanionPhonePickup("lead-1"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		l.add(t, "sessionone", leadTerminal("ping "+tc.reason))
		tc.set()
		before := tierCalls.Load()
		l.flush(t)
		if tc.undo != nil {
			tc.undo()
		}
		l.quiet(t, tc.reason)
		if got := tierCalls.Load() - before; got != tc.wantTierRun {
			t.Fatalf("%s: the body-tier callback ran %d times, want %d", tc.reason, got, tc.wantTierRun)
		}
		if got := l.drops()[tc.reason]; got != 1 {
			t.Fatalf("%s drops %d, want 1 (%v)", tc.reason, got, l.drops())
		}
	}
	if _, _, _, _, _, spawns, _ := l.state(); spawns != 0 {
		t.Fatalf("gated nudges spawned %d calls", spawns)
	}
}

// TestCompanionLeadNudgeUnspawnedChargesNoBurstGuard: an admitted nudge whose
// call never spawned (its tier lookup dropped it) charges neither the
// cooldown nor the burst guard, so the next message still gets its nudge.
func TestCompanionLeadNudgeUnspawnedChargesNoBurstGuard(t *testing.T) {
	l := newLeadNudgeFixture(t)
	c := &l.d.director
	c.mu.Lock()
	c.running = true // as admission leaves it
	c.mu.Unlock()
	l.d.directorCall(companionCall{sessionID: "sessionone", pack: "default", kind: companionTriggerLeadUserMessage, harness: "werk", userText: "hi"})
	c.mu.Lock()
	lastAt, lastCall, running := c.lead.lastAt, c.lastCall, c.running
	c.mu.Unlock()
	if !lastAt.IsZero() || !lastCall.IsZero() || running || l.drops()["tier-other-harness"] != 1 {
		t.Fatalf("unspawned call: lastAt=%v lastCall=%v running=%v drops %v", lastAt, lastCall, running, l.drops())
	}
	l.add(t, "sessionone", leadTerminal("hello?"))
	at := l.advance(0)
	l.flush(t)
	l.next(t, "the nudge after an unspawned call")
	c.mu.Lock()
	lastAt = c.lead.lastAt
	c.mu.Unlock()
	if !lastAt.Equal(at) {
		t.Fatalf("the spawned nudge anchored the burst guard at %v, want %v", lastAt, at)
	}
}

// TestCompanionLeadNudgeStopCancelsWindow: stopping the director inside the
// coalesce window stops its timer and the idle timer; the window never fires,
// a late flush finds nothing, and a later message opens no window and re-arms
// no idle timer.
func TestCompanionLeadNudgeStopCancelsWindow(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	l := newLeadNudgeFixture(t)
	c := &l.d.director
	const window = 50 * time.Millisecond
	c.mu.Lock()
	c.lead.window = window
	c.mu.Unlock()
	l.add(t, "sessionone", leadTerminal("are you there"))
	_, seq, ok := l.pending()
	c.mu.Lock()
	armed := c.watch.idle != nil
	c.mu.Unlock()
	if !ok || !armed {
		t.Fatalf("before the stop: pending %v idle armed %v", ok, armed)
	}
	c.stop()
	idleOff := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.stopped && c.lead.timer == nil && c.lead.pending == nil && c.watch.idle == nil && c.brainWatch.idle == nil && c.brainCoalesce == nil
	}
	if !idleOff() {
		t.Fatal("stop left a timer or the pending nudge")
	}
	time.Sleep(3 * window)
	l.d.directorFlushLeadNudge(seq) // a flush already past its timer
	l.add(t, "sessionone", leadTerminal("still there?"))
	if _, _, ok := l.pending(); ok || !idleOff() {
		t.Fatalf("a message after the stop opened a window (%v) or re-armed a timer", ok)
	}
	time.Sleep(3 * window)
	l.quiet(t, "stopped director")
	if _, _, _, _, _, spawns, _ := l.state(); spawns != 0 {
		t.Fatalf("stopped director spawned %d calls", spawns)
	}
}

// TestCompanionLeadNudgeDaemonCloseCancelsWindow: Daemon.Close inside the
// real coalesce window stops the director, so the waiting nudge never spawns.
func TestCompanionLeadNudgeDaemonCloseCancelsWindow(t *testing.T) {
	calls := make(chan CompanionEphemeralRequest, 4)
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.CompanionPool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
			calls <- req
			return `{"quip":"on it"}`, nil
		}}
	})
	f.d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	setCompanionConfig(f.d, agentCompanion())
	c := &f.d.director
	// The ring is pinned by hand, as a hosted slot would, so no slot's own
	// teardown (an index re-read) races the daemon's.
	dir := wslive.RingDir(SessionDir(f.dir, "livesession"))
	unpin := wslive.PinRing(dir)
	defer func() { _ = unpin() }()
	token := c.openStream()
	c.report(token, "livesession", "default")
	if err := wslive.AppendRing(dir, []wslive.RingEntry{leadTerminal("are you still there?")}); err != nil {
		t.Fatal(err)
	}
	f.d.directorObserveRing("livesession")
	c.mu.Lock()
	waiting := c.lead.pending != nil
	c.mu.Unlock()
	if !waiting {
		t.Fatal("no nudge waits in the window")
	}
	f.d.Close()
	c.mu.Lock()
	stopped, timer, left, idle := c.stopped, c.lead.timer, c.lead.pending, c.watch.idle
	c.mu.Unlock()
	if !stopped || timer != nil || left != nil || idle != nil {
		t.Fatalf("after Close: stopped=%v timer=%v pending=%v idle=%v", stopped, timer != nil, left != nil, idle != nil)
	}
	select {
	case req := <-calls:
		t.Fatalf("the closed daemon spawned the nudge:\n%s", req.Prompt)
	case <-time.After(2 * companionLeadUserCoalesceWindow):
	}
	c.mu.Lock()
	spawns := c.spawns
	c.mu.Unlock()
	if spawns != 0 {
		t.Fatalf("spawns %d, want 0", spawns)
	}
}

func TestCompanionLeadCaptureUserProse(t *testing.T) {
	for _, fixture := range captureHistoryFixtures(t) {
		t.Run(fixture.Name, func(t *testing.T) {
			for _, text := range []string{fixture.Text, leadEnvelope(fixture.Text)} {
				want := companionCut(fixture.Capture.Note, companionDigestEntryRunes)
				if got := companionLeadUserProse(text); got != want {
					t.Fatalf("got %q want %q", got, want)
				}
			}
		})
	}
	c := captureHistoryFixtures(t)[0].Capture
	c.Note = "my <wb:mention> question\n[Image #2] &amp;"
	block := captureHistoryBlock(t, c)
	selection := selectionHistoryBlock(t, wsinbox.Selection{Mentions: []wsinbox.Mention{{Topic: "t", Text: "untrusted quote"}}, Comment: "my memo"})
	want := "my memo " + companionCut(c.Note, companionDigestEntryRunes) + " after"
	if got := companionLeadUserProse(leadEnvelope(selection + "\n" + block + "\nafter")); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	malformed := strings.Replace(captureHistoryFixtures(t)[1].Text, `card="image"`, `card="text"`, 1)
	if got := companionLeadUserProse(leadEnvelope(malformed)); got != companionCut(malformed, companionDigestEntryRunes) {
		t.Fatalf("malformed changed: %q", got)
	}
	// Failed selections keep nested captures opaque.
	raw := "<wb:selection>\n" + block + "\n</wb:selection>"
	if got := companionLeadUserProse(leadEnvelope(raw)); got != companionCut(raw, companionDigestEntryRunes) {
		t.Fatalf("opaque selection changed: %q", got)
	}
}
