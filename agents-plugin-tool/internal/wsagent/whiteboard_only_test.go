package wsagent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestUserOriginEntryExcludesSystemWrites(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		entry wsinbox.Entry
		want  bool
	}{
		{"composer message", wsinbox.Entry{Parts: []string{"hi"}, Operator: true, User: true}, true},
		{"legacy operator composer message", wsinbox.Entry{Parts: []string{"hi"}, Operator: true}, true},
		{"LAN browser message", wsinbox.Entry{Parts: []string{"hi"}, Operator: false, User: true}, true},
		{"LAN browser whiteboard message", wsinbox.Entry{Parts: []string{"hi"}, Operator: false, User: true, WhiteboardFirst: true}, true},
		{"composer whiteboard message", wsinbox.Entry{Parts: []string{"hi"}, Operator: true, WhiteboardFirst: true}, true},
		{"non-operator route (peer mail, ack nudge)", wsinbox.Entry{Parts: []string{"hi"}}, false},
		{"exec notice", wsinbox.Entry{Parts: []string{"exec done"}, Operator: true, User: true, Steer: true, EventID: "exec:a:exit"}, false},
		{"scheduled prompt", wsinbox.Entry{Parts: []string{"tick"}, Operator: true, User: true, Cron: &wsinbox.Cron{}}, false},
		{"slash command", wsinbox.Entry{Operator: true, User: true, Command: &wsinbox.Command{Name: "compact"}}, false},
		{"interrupt", wsinbox.Entry{Operator: true, User: true, Interrupt: true}, false},
		{"manual quota continuation (known reset)", wsinbox.Entry{Parts: []string{quotaContinuationPrompt(true)}, Operator: true}, false},
		{"manual quota continuation (retry interval)", wsinbox.Entry{Parts: []string{quotaContinuationPrompt(false)}, Operator: true}, false},
	}
	for _, tc := range cases {
		if got := userOriginEntry(tc.entry); got != tc.want {
			t.Errorf("%s: userOriginEntry = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBriefAckThreshold(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		reply string
		brief bool
	}{
		{"empty", "", true},
		{"one line", "Done — recorded on the board.", true},
		{"exactly the rune bound", strings.Repeat("가", whiteboardAckMaxRunes), true},
		{"one rune over", strings.Repeat("가", whiteboardAckMaxRunes+1), false},
		{"two newlines", "a\nb\nc", false},
		{"one newline", "a\nb", true},
		{"padding does not count", "\n\n  ok  \n\n", true},
	}
	for _, tc := range cases {
		if got := briefAck(tc.reply); got != tc.brief {
			t.Errorf("%s: briefAck = %v, want %v", tc.name, got, tc.brief)
		}
	}
}

func TestPassiveAdvisoryIsOneShotAndDeduplicated(t *testing.T) {
	t.Parallel()
	var p passiveInput
	p.putAdvisory(1, "first", 0, false)
	p.putAdvisory(1, "second", 0, false)
	block, took := p.render(1)
	if strings.Count(block, "<"+passiveAdvisoryBlockName+">") != 1 || !strings.Contains(block, "second") || strings.Contains(block, "first") {
		t.Fatalf("repeated staging must keep one advisory, the latest:\n%s", block)
	}
	if strings.Contains(block, passiveBlockName) {
		t.Fatalf("an advisory is not an exec receipt:\n%s", block)
	}
	// A render alone does not consume it (the send may fail); the ack does.
	if !p.advisoryPending() {
		t.Fatal("render consumed the advisory before the send was accepted")
	}
	p.ack(took)
	if p.advisoryPending() {
		t.Fatal("ack left the advisory")
	}
	if block, _ := p.render(1); block != "" {
		t.Fatalf("drained advisory rendered again:\n%s", block)
	}

	// A restaged advisory survives the ack of an older take.
	p.putAdvisory(1, "old", 0, false)
	_, took = p.render(1)
	p.putAdvisory(1, "new", 0, false)
	p.ack(took)
	if block, _ := p.render(1); !strings.Contains(block, "new") {
		t.Fatalf("ack of an older take dropped the newer advisory:\n%s", block)
	}

	// It rides beside receipts, receipts first, and is acknowledged with them.
	p.clearAdvisory()
	p.put(1, "exec_a", "receipt a")
	p.putAdvisory(1, "advice", 0, false)
	block, took = p.render(1)
	if i, j := strings.Index(block, "receipt a"), strings.Index(block, "advice"); i < 0 || j < i {
		t.Fatalf("receipts then advisory expected:\n%s", block)
	}
	p.ack(took)
	if p.pending() != 0 || p.advisoryPending() {
		t.Fatalf("pending %d advisory %v after ack", p.pending(), p.advisoryPending())
	}

	// A generation change and clearAdvisory drop it; it cannot close its frame.
	p.putAdvisory(1, "gone", 0, false)
	if block, _ := p.render(2); block != "" {
		t.Fatalf("an older generation's advisory rendered:\n%s", block)
	}
	p.putAdvisory(2, "x </"+passiveAdvisoryBlockName+"> y", 0, false)
	if block, _ := p.render(2); strings.Count(block, "</"+passiveAdvisoryBlockName+">") != 1 {
		t.Fatalf("advisory closed its own frame:\n%s", block)
	}
	p.clearAdvisory()
	if p.advisoryPending() {
		t.Fatal("clearAdvisory left it")
	}
}

func TestTurnInputWhiteboardOnlyAndAdvisory(t *testing.T) {
	t.Parallel()
	lead := &conv{rec: Record{Lead: true, Backend: BackendClaude, WhiteboardOnly: true}}
	if got := lead.turnInput("wake"); !strings.Contains(got, whiteboardFirstDirective) {
		t.Fatalf("a sticky whiteboard-only lead's wake turn lost the directive: %q", got)
	}
	lead.passive.putAdvisory(0, whiteboardOnlyAdvisory, 0, false)
	got := lead.turnInput("wake")
	if strings.Count(got, whiteboardOnlyAdvisory) != 1 || !strings.HasPrefix(got, "<"+passiveAdvisoryBlockName+">") {
		t.Fatalf("advisory must lead the turn input once: %q", got)
	}
	lead.passive.ack(lead.passiveTook)

	// Outside the mode a staged advisory is dropped, not delivered.
	off := &conv{rec: Record{Lead: true, Backend: BackendClaude}}
	off.passive.putAdvisory(0, whiteboardOnlyAdvisory, 0, false)
	if got := off.turnInput("hi"); got != "hi" || off.passive.advisoryPending() {
		t.Fatalf("advisory outside whiteboard-only mode: %q pending=%v", got, off.passive.advisoryPending())
	}
	worker := &conv{rec: Record{Backend: BackendClaude, WhiteboardOnly: true}}
	if got := worker.turnInput("hi"); got != "hi" {
		t.Fatalf("a non-lead must not gain the directive: %q", got)
	}
}

func TestSteerWithDirectiveFollowsRecordWhiteboardOnly(t *testing.T) {
	t.Parallel()
	lead := &conv{rec: Record{Lead: true, WhiteboardOnly: true}}
	if got := lead.steerWithDirective("text"); !strings.Contains(got, whiteboardFirstDirective) {
		t.Fatalf("a steer into a whiteboard-only lead lost the directive: %q", got)
	}
	lead.rec.WhiteboardOnly = false
	if got := lead.steerWithDirective("text"); got != "text" {
		t.Fatalf("a steer into a mode-off lead gained the directive: %q", got)
	}
}

// wbRig drives a Claude lead whose board revision the test controls.
type wbRig struct {
	*leadHarness
	rev    atomic.Uint64
	id     string
	holder string
	inbox  string
	turns  int
}

func newWBRig(t *testing.T) *wbRig {
	t.Helper()
	r := &wbRig{leadHarness: newLeadHarness(t)}
	r.opts.WhiteboardRevision = func(_, _ string) uint64 { return r.rev.Load() }
	r.start()
	on := true
	r.id = r.lead(BackendClaude, LeadOptions{WhiteboardFirst: &on}).ID
	r.inbox = wsinbox.Dir(wsdashboard.SessionDir(r.dir, r.id))
	return r
}

// say writes a composer message as the dashboard does (an inbox entry, then a
// signal) and waits for the turn's input to reach the harness.
func (r *wbRig) say(text string, whiteboard bool) string {
	r.t.Helper()
	if _, _, err := wsinbox.Send(r.inbox, wsinbox.Entry{Parts: []string{text}, Operator: true, WhiteboardFirst: whiteboard}, r.opts.Now()); err != nil {
		r.t.Fatal(err)
	}
	r.runner.InboxChanged(r.id)
	return r.awaitInput()
}

// awaitInput waits for one more input at the harness and returns it.
func (r *wbRig) awaitInput() string {
	r.t.Helper()
	r.turns++
	if r.holder == "" {
		r.holder = r.holder0()
	}
	eventually(r.t, "the turn's input", func() bool { return len(r.userInputs(r.holder)) >= r.turns })
	return r.userInputs(r.holder)[r.turns-1]
}

func (r *wbRig) holder0() string { return r.leadHarness.holder(r.id) }

// finish ends the running turn with reply.
func (r *wbRig) finish(reply string) {
	r.t.Helper()
	r.holders.out(r.holder, turnLines("sess-1", "u"+strings.Repeat("x", r.turns), reply)...)
	r.idle(r.id)
}

// setMode flips the mode through the explicit toggle (POST /whiteboard-only).
func (r *wbRig) setMode(on bool) {
	r.t.Helper()
	if _, err := r.runner.SetWhiteboardOnly(r.id, on); err != nil {
		r.t.Fatal(err)
	}
}

func (r *wbRig) sticky() bool { return r.record(r.id).WhiteboardOnly }

func (r *wbRig) advisoryPending() bool {
	return r.runner.conv(r.id).passive.advisoryPending()
}

func (r *wbRig) inputs() int { return len(r.userInputs(r.holder)) }

var longReply = strings.Repeat("A long plain-text explanation of the work. ", 8)

func TestWhiteboardOnlyStaysStickyAcrossWakeTurns(t *testing.T) {
	t.Parallel()
	r := newWBRig(t)

	in := r.say("record it on the board", true)
	if !strings.Contains(in, whiteboardFirstDirective) || !r.sticky() {
		t.Fatalf("flagged message: sticky=%v input=%q", r.sticky(), in)
	}
	r.rev.Add(1) // the lead used the board
	r.finish("ok")

	// A peer's mail, a child's report and an exec notice wake turns with no
	// user message: the directive and the state both stay.
	wakes := []struct {
		name string
		send func()
	}{
		{"peer delivery", func() {
			if _, err := r.runner.Deliver(r.id, Delivery{Text: "peer says hi", From: "peer"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"exec notice", func() {
			if _, _, err := wsinbox.Send(r.inbox, wsinbox.Entry{Parts: []string{"exec exec_z finished"}, Steer: true, EventID: "exec:exec_z:exit", Operator: true}, r.opts.Now()); err != nil {
				t.Fatal(err)
			}
			r.runner.InboxChanged(r.id)
		}},
	}
	for _, w := range wakes {
		w.send()
		in := r.awaitInput()
		if !strings.Contains(in, whiteboardFirstDirective) {
			t.Fatalf("%s: wake turn lost the directive: %q", w.name, in)
		}
		if !r.sticky() {
			t.Fatalf("%s: wake turn cleared the sticky state", w.name)
		}
		r.rev.Add(1)
		r.finish("ok")
	}

	// A user message sent without the toggle leaves the mode alone.
	in = r.say("just chat here", false)
	if !strings.Contains(in, whiteboardFirstDirective) || !r.sticky() {
		t.Fatalf("plain user message: sticky=%v input=%q", r.sticky(), in)
	}
	r.rev.Add(1)
	r.finish("ok")

	// Only the explicit toggle ends it.
	r.setMode(false)

	// Wakes after that stay plain.
	if _, err := r.runner.Deliver(r.id, Delivery{Text: "more mail", From: "peer"}); err != nil {
		t.Fatal(err)
	}
	if in := r.awaitInput(); strings.Contains(in, whiteboardFirstDirective) || r.sticky() {
		t.Fatalf("wake after leaving the mode: sticky=%v input=%q", r.sticky(), in)
	}
}

func TestWhiteboardOnlyStickyStateSurvivesRestart(t *testing.T) {
	t.Parallel()
	r := newWBRig(t)
	r.say("wb please", true)
	r.rev.Add(1)
	r.finish("ok")
	if !r.sticky() {
		t.Fatal("state not persisted")
	}
	if raw, err := r.readRecord(r.id); err != nil || !raw.WhiteboardOnly {
		t.Fatalf("persisted record = %+v, %v", raw, err)
	}
}

func TestWhiteboardOnlyNudgeStagesOnceAndCostsNoTurn(t *testing.T) {
	t.Parallel()
	r := newWBRig(t)

	r.say("explain the design", true)
	r.finish(longReply) // long plain text, board untouched
	if !r.advisoryPending() {
		t.Fatal("a long plain-text reply with an unchanged board staged no advisory")
	}
	if n := r.inputs(); n != 1 {
		t.Fatalf("staging the advisory started a turn: %d inputs", n)
	}

	// A second missed turn before the advisory is drained keeps just one.
	c := r.runner.conv(r.id)
	c.passive.putAdvisory(c.openGen(), whiteboardOnlyAdvisory, r.rev.Load(), true)
	if strings.Count(renderOnce(&c.passive), "<"+passiveAdvisoryBlockName+">") != 1 {
		t.Fatal("repeated advisories must dedupe")
	}

	// The next turn carries it once; it is then gone.
	in := r.say("and the next step?", true)
	if strings.Count(in, whiteboardOnlyAdvisory) != 1 || !strings.Contains(in, whiteboardFirstDirective) {
		t.Fatalf("next turn input = %q", in)
	}
	// The holder sees the input before the sending loop acknowledges passive takes.
	r.quiesce(r.id)
	if r.advisoryPending() {
		t.Fatal("the advisory was not acknowledged by the accepted send")
	}
	r.rev.Add(1) // this time the lead used the board
	r.finish(longReply)
	if r.advisoryPending() {
		t.Fatal("a long reply with a changed board staged an advisory")
	}
	if in := r.say("thanks", true); strings.Contains(in, whiteboardOnlyAdvisory) {
		t.Fatalf("the advisory repeated: %q", in)
	}
}

// renderOnce renders p without acknowledging, for a count.
func renderOnce(p *passiveInput) string {
	p.mu.Lock()
	gen := p.gen
	p.mu.Unlock()
	block, _ := p.render(gen)
	return block
}

func TestWhiteboardOnlyNudgeSkipsShortAcksAndOtherModes(t *testing.T) {
	t.Parallel()
	r := newWBRig(t)

	r.say("quick one", true)
	r.finish("Done — see the board.")
	if r.advisoryPending() {
		t.Fatal("a short acknowledgement staged an advisory")
	}

	// Outside the mode a long reply is fine.
	r.setMode(false)
	r.say("chat with me", false)
	r.finish(longReply)
	if r.advisoryPending() {
		t.Fatal("a lead outside whiteboard-only mode got an advisory")
	}

	// A wake turn in the sticky mode is judged too.
	r.setMode(true)
	r.say("wb again", true)
	r.rev.Add(1)
	r.finish("ok")
	if _, err := r.runner.Deliver(r.id, Delivery{Text: "mail", From: "peer"}); err != nil {
		t.Fatal(err)
	}
	r.awaitInput()
	r.finish(longReply)
	if !r.advisoryPending() {
		t.Fatal("a sticky wake turn that answered at length in plain text staged no advisory")
	}

	// Leaving the mode through the explicit toggle drops the pending advisory.
	r.setMode(false)
	if in := r.say("back to chat", false); strings.Contains(in, whiteboardOnlyAdvisory) || r.advisoryPending() {
		t.Fatalf("advisory outlived the mode: %q", in)
	}
}

func TestWhiteboardOnlyNudgeNeedsAnObservedTurnStartAndHook(t *testing.T) {
	t.Parallel()
	// No hook: nothing to compare, nothing staged.
	h := newLeadHarness(t).start()
	on := true
	id := h.lead(BackendClaude, LeadOptions{WhiteboardFirst: &on}).ID
	inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))
	if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"go"}, Operator: true, WhiteboardFirst: true}, h.opts.Now()); err != nil {
		t.Fatal(err)
	}
	h.runner.InboxChanged(id)
	holder := h.holder(id)
	eventually(t, "input", func() bool { return len(h.userInputs(holder)) == 1 })
	h.holders.out(holder, turnLines("sess-1", "u1", longReply)...)
	h.idle(id)
	if h.runner.conv(id).passive.advisoryPending() {
		t.Fatal("an advisory was staged without a board revision hook")
	}
}

type spyRevisionKeyStore struct {
	rootCalls atomic.Int32
}

func (s *spyRevisionKeyStore) Mint(string) (string, error) { return "k", nil }
func (s *spyRevisionKeyStore) Ensure(string, string) error { return nil }
func (s *spyRevisionKeyStore) Root(string) (string, bool) {
	s.rootCalls.Add(1)
	return "/should/not/be/called", true
}

func TestBoardRevisionZeroIO(t *testing.T) {
	t.Parallel()
	spy := &spyRevisionKeyStore{}
	var gotRoot, gotKey string
	r := &Runner{opts: Options{
		Keys: spy,
		WhiteboardRevision: func(root, key string) uint64 {
			gotRoot, gotKey = root, key
			return 42
		},
	}}

	rootDir := t.TempDir()
	unclean := rootDir + string(filepath.Separator) + "."
	c := &conv{r: r, rec: Record{Lead: true, Root: unclean, WSKey: "ws-1"}}
	rev, ok := c.boardRevision()
	if !ok || rev != 42 {
		t.Fatalf("boardRevision() = (%d, %v), want (42, true)", rev, ok)
	}
	if spy.rootCalls.Load() != 0 {
		t.Fatalf("Keys.Root called %d times, want 0", spy.rootCalls.Load())
	}
	if gotRoot != filepath.Clean(rootDir) || gotKey != "ws-1" {
		t.Fatalf("WhiteboardRevision args = (%q, %q), want (%q, %q)", gotRoot, gotKey, filepath.Clean(rootDir), "ws-1")
	}

	for _, tc := range []struct {
		name string
		conv *conv
	}{
		{"nil conv", nil},
		{"nil runner", &conv{rec: Record{Lead: true, Root: rootDir, WSKey: "ws-1"}}},
		{"non-lead", &conv{r: r, rec: Record{Lead: false, Root: rootDir, WSKey: "ws-1"}}},
		{"empty root", &conv{r: r, rec: Record{Lead: true, Root: "", WSKey: "ws-1"}}},
		{"empty key", &conv{r: r, rec: Record{Lead: true, Root: rootDir, WSKey: ""}}},
	} {
		if rev, ok := tc.conv.boardRevision(); ok || rev != 0 {
			t.Errorf("%s: boardRevision() = (%d, %v), want (0, false)", tc.name, rev, ok)
		}
	}
	if spy.rootCalls.Load() != 0 {
		t.Fatalf("Keys.Root called %d times on guard checks, want 0", spy.rootCalls.Load())
	}
}

func TestLANBrowserAndComposerMessagesNeverChangeWhiteboardOnly(t *testing.T) {
	t.Parallel()
	r := newWBRig(t)
	sendEntry := func(e wsinbox.Entry) string {
		t.Helper()
		if _, _, err := wsinbox.Send(r.inbox, e, r.opts.Now()); err != nil {
			t.Fatal(err)
		}
		r.runner.InboxChanged(r.id)
		return r.awaitInput()
	}
	// The mode starts on (lead default). Unflagged LAN (User, not Operator),
	// composer (Operator, User) and legacy operator messages never clear it.
	if !r.sticky() {
		t.Fatal("lead did not start in whiteboard-only mode")
	}
	for _, e := range []wsinbox.Entry{
		{Parts: []string{"lan plain"}, User: true},
		{Parts: []string{"composer plain"}, Operator: true, User: true},
		{Parts: []string{"legacy operator plain"}, Operator: true},
	} {
		in := sendEntry(e)
		if !strings.Contains(in, whiteboardFirstDirective) || !r.sticky() {
			t.Fatalf("%q cleared the mode: sticky=%v input=%q", e.Parts[0], r.sticky(), in)
		}
		r.rev.Add(1)
		r.finish("ok")
	}

	// Runner.Send stamps User:true and must not clear it either.
	if _, err := r.runner.Send(r.id, "runner send"); err != nil {
		t.Fatal(err)
	}
	if in := r.awaitInput(); !strings.Contains(in, whiteboardFirstDirective) || !r.sticky() {
		t.Fatalf("Runner.Send cleared the mode: sticky=%v input=%q", r.sticky(), in)
	}
	r.rev.Add(1)
	r.finish("ok")

	// With the mode off, a flagged message (any route) never turns it on.
	r.setMode(false)
	for _, e := range []wsinbox.Entry{
		{Parts: []string{"lan flagged"}, User: true, WhiteboardFirst: true},
		{Parts: []string{"composer flagged"}, Operator: true, User: true, WhiteboardFirst: true},
	} {
		in := sendEntry(e)
		if strings.Contains(in, whiteboardFirstDirective) || r.sticky() {
			t.Fatalf("%q turned the mode on: sticky=%v input=%q", e.Parts[0], r.sticky(), in)
		}
		r.finish("ok")
	}
	if raw, err := r.readRecord(r.id); err != nil || raw.WhiteboardOnly {
		t.Fatalf("persisted record = %+v, %v", raw, err)
	}

	// Explicit ON restores the directive; it persists.
	r.setMode(true)
	if raw, err := r.readRecord(r.id); err != nil || !raw.WhiteboardOnly {
		t.Fatalf("persisted record after ON = %+v, %v", raw, err)
	}
	if _, err := r.runner.Deliver(r.id, Delivery{Text: "mail", From: "peer"}); err != nil {
		t.Fatal(err)
	}
	if in := r.awaitInput(); !strings.Contains(in, whiteboardFirstDirective) {
		t.Fatalf("explicit ON lost the directive: %q", in)
	}
	r.rev.Add(1)
	r.finish("ok")

	// Runner.Send and POST /agents/<id>/send stamp User:true; spawn/Deliver leave User:false.
	if _, err := r.runner.Send(r.id, "runner send"); err != nil {
		t.Fatal(err)
	}
	r.awaitInput()
	r.finish("ok")

	handler := r.runner.Handler()
	req := httptest.NewRequest(http.MethodPost, "/agents/"+r.id+"/send", strings.NewReader(`{"text":"http send"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://example.com")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /agents/%s/send = %d: %s", r.id, rec.Code, rec.Body.String())
	}
	r.awaitInput()
	r.finish("ok")

	// Verify drained entries from Runner.Send and HTTP send have User:true, while Deliver had User:false.
	drained, err := wsinbox.Drained(r.inbox)
	if err != nil {
		t.Fatal(err)
	}
	userByBody := map[string]bool{}
	for _, d := range drained {
		userByBody[d.Entry.Text()] = d.Entry.User
	}
	for _, d := range drained {
		if len(d.Entry.Parts) == 1 && (d.Entry.Parts[0] == "runner send" || d.Entry.Parts[0] == "http send") && !d.Entry.User {
			t.Fatalf("expected User=true for %q: %+v", d.Entry.Parts[0], d.Entry)
		}
	}
	_ = userByBody
}

func TestIdleBoardRevisionChangeDropsStaleAdvisory(t *testing.T) {
	t.Parallel()
	var rev atomic.Uint64
	rev.Store(5)
	r := &Runner{opts: Options{
		WhiteboardRevision: func(_, _ string) uint64 { return rev.Load() },
	}}
	c := &conv{r: r, rec: Record{Lead: true, Backend: BackendClaude, Root: t.TempDir(), WSKey: "k1", WhiteboardOnly: true}}
	c.snapshotBoardRevision()
	c.stageWhiteboardNudge("", longReply)
	if !c.passive.advisoryPending() {
		t.Fatal("expected staged advisory")
	}

	// Same revision delivers the advisory once.
	got := c.turnInput("still stale")
	if !strings.Contains(got, whiteboardOnlyAdvisory) {
		t.Fatalf("expected advisory at unchanged revision: %q", got)
	}
	c.passive.ack(c.passiveTook)
	c.passiveTook = nil

	// Stage again at rev 5, then advance revision while idle before turnInput.
	c.snapshotBoardRevision()
	c.stageWhiteboardNudge("", longReply)
	if !c.passive.advisoryPending() {
		t.Fatal("expected staged advisory")
	}
	rev.Store(6)
	got = c.turnInput("after idle board update")
	if strings.Contains(got, whiteboardOnlyAdvisory) || c.passive.advisoryPending() {
		t.Fatalf("stale advisory was not dropped after idle revision change: %q pending=%v", got, c.passive.advisoryPending())
	}
	if !strings.Contains(got, whiteboardFirstDirective) {
		t.Fatalf("expected sticky directive to remain: %q", got)
	}
}

func TestCompactionResumeAndLazyRestartRestoreCarryDirectiveAndClearAdvisory(t *testing.T) {
	t.Parallel()
	t.Run("non-durable resume and lazy restart restore", func(t *testing.T) {
		backend := &wsCompactBackend{}
		r := NewRunner(Options{
			Config: nativeModeTestConfig(t, wsconfig.ItemCompactionLeadMode, BackendClaude),
			Dir:    t.TempDir(),
			Backends: map[string]BackendRegistration{
				BackendClaude: {
					Backend: backend,
				},
			},
			// Compaction resolves its configured mode through the session root;
			// the revision spy deliberately reports a nonexistent root.
			Keys:     &fakeKeys{},
			LeadKeys: &fakeLeadKeys{},
			Holders:  newFakeHolders(t),
			RestoreBundle: func(_, _, wsKey string, cause RestoreCause, _ []AgentChild) (string, error) {
				return "<ws-restore cause=\"" + string(cause) + "\">" + wsKey + "</ws-restore>", nil
			},
			Now: time.Now,
		})
		r.SetEndpoint("http://127.0.0.1:1")
		r.Start(nil)
		t.Cleanup(r.Close)
		dir := t.TempDir()
		sessionDir := wsdashboard.SessionDir(r.opts.Dir, "lead-1")
		if err := os.MkdirAll(sessionDir, 0o755); err != nil {
			t.Fatal(err)
		}
		proc, err := backend.Start(context.Background(), StartSpec{})
		if err != nil {
			t.Fatal(err)
		}
		wp := proc.(*wsCompactProc)
		c := &conv{
			r:             r,
			dir:           sessionDir,
			inbox:         wsinbox.Dir(sessionDir),
			id:            "lead-1",
			rec:           Record{ReplyID: "lead-1", Lead: true, Backend: BackendClaude, Root: dir, WSKey: "k1", WhiteboardOnly: true},
			proc:          wp,
			live:          newLiveWriter(sessionDir, "k1", BackendClaude, time.Now, io.Discard),
			inboxC:        make(chan struct{}, 1),
			compactResume: true,
			compactNote:   "<ws-restore>resumed</ws-restore>",
			ambient:       ambientBlock(WorkflowLanguageInstruction("Korean")),
		}
		if c.leadCompactionMode(c.record()) != wsconfig.CompactionModeNative || c.wsManagedCompaction() {
			t.Fatal("in-place resume fixture must resolve native compaction mode")
		}
		c.passive.putAdvisory(0, whiteboardOnlyAdvisory, 1, true)
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
		if c.passive.advisoryPending() {
			t.Fatal("CompactEnd must clear staged advisory")
		}
		if !c.compactIdle() {
			t.Fatal("expected standalone compaction resume to run")
		}
		sends, _ := wp.sent()
		if len(sends) != 1 || !strings.Contains(sends[0], whiteboardFirstDirective) || !strings.Contains(sends[0], "Respond to the user in Korean.") {
			t.Fatalf("compaction resume prompt missing directive/ambient:\n%v", sends)
		}

		// Restart restore waits for real input, which carries the directive
		// and the pending receipt through the ordinary turn composer.
		c.turn = false
		c.compactResume = false
		c.compactNote = restartRestoreMarker + "\n<ws-restore>restarted</ws-restore>"
		c.passive.put(0, "exec_keep", "still waiting")
		if c.compactIdle() {
			t.Fatal("restart restore opened a standalone turn")
		}
		sends, _ = wp.sent()
		if len(sends) != 1 || c.passive.pending() != 1 {
			t.Fatalf("idle restore sent input or consumed receipts: sends=%v pending=%d", sends, c.passive.pending())
		}
		text := c.turnInput("next task")
		for _, want := range []string{`<ws-restore cause="restart">`, whiteboardFirstDirective, "Respond to the user in Korean.", "next task", "still waiting"} {
			if !strings.Contains(text, want) {
				t.Fatalf("next input lacks %q: %q", want, text)
			}
		}
	})

	t.Run("durable compaction continue", func(t *testing.T) {
		qp := newQuotaProc()
		r := NewRunner(Options{
			Dir: t.TempDir(),
			Backends: map[string]BackendRegistration{
				BackendCodex: {ProcessKind: ProcessDurable},
			},
			Now: time.Now,
		})
		r.SetEndpoint("http://127.0.0.1:1")
		r.Start(nil)
		t.Cleanup(r.Close)
		rec := Record{ReplyID: "leaddurable", Lead: true, Backend: BackendCodex, Root: t.TempDir(), WSKey: "k2", WhiteboardOnly: true}
		if err := os.MkdirAll(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), 0o755); err != nil {
			t.Fatal(err)
		}
		c := &conv{
			r:             r,
			dir:           wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID),
			inbox:         wsinbox.Dir(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)),
			id:            rec.ReplyID,
			rec:           rec,
			proc:          qp,
			live:          newLiveWriter(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec.WSKey, rec.Backend, time.Now, io.Discard),
			inboxC:        make(chan struct{}, 1),
			compactResume: true,
			compactNote:   "<ws-restore>durable</ws-restore>",
		}
		if !c.compactDurableContinue() {
			t.Fatalf("expected compactDurableContinue to succeed: lastErr=%q", c.lastErr)
		}
		sent := qp.nextSend(t)
		if !strings.Contains(sent.Text, whiteboardFirstDirective) {
			t.Fatalf("durable compaction continue missing directive:\n%s", sent.Text)
		}
	})

	t.Run("reset clears advisory", func(t *testing.T) {
		r := NewRunner(Options{Dir: t.TempDir(), Now: time.Now})
		dir := t.TempDir()
		c := &conv{
			r:    r,
			dir:  dir,
			rec:  Record{Lead: true, WhiteboardOnly: true},
			live: newLiveWriter(dir, "k3", BackendClaude, time.Now, io.Discard),
		}
		c.passive.putAdvisory(0, whiteboardOnlyAdvisory, 1, true)
		c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 1})
		if c.passive.advisoryPending() {
			t.Fatal("KindReset must clear staged advisory")
		}
	})
}

type failingDurableProc struct {
	*quotaProc
	failFirst atomic.Bool
}

func (p *failingDurableProc) submitTurn(id, text string, steers []durableSteer, interactive bool) error {
	if p.failFirst.Swap(false) {
		return errors.New("transient submit error")
	}
	return p.quotaProc.submitTurn(id, text, steers, interactive)
}

func TestDurableTurnRetryDoesNotDoubleDeliverAdvisory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sessionDir := wsdashboard.SessionDir(dir, "leadretry")
	inbox := wsinbox.Dir(sessionDir)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fp := &failingDurableProc{quotaProc: newQuotaProc()}
	fp.failFirst.Store(true)

	var rev atomic.Uint64
	rev.Store(1)
	r := NewRunner(Options{
		Dir: dir,
		Backends: map[string]BackendRegistration{
			BackendCodex: {ProcessKind: ProcessDurable},
		},
		WhiteboardRevision: func(_, _ string) uint64 { return rev.Load() },
		Now:                time.Now,
	})
	r.SetEndpoint("http://127.0.0.1:1")
	r.Start(nil)
	t.Cleanup(r.Close)
	rec := Record{
		ReplyID:        "leadretry",
		Lead:           true,
		Backend:        BackendCodex,
		Root:           t.TempDir(),
		WSKey:          "k-retry",
		WhiteboardOnly: true,
	}
	c := &conv{
		r:      r,
		dir:    sessionDir,
		inbox:  inbox,
		id:     rec.ReplyID,
		rec:    rec,
		proc:   fp,
		live:   newLiveWriter(sessionDir, rec.WSKey, rec.Backend, time.Now, io.Discard),
		inboxC: make(chan struct{}, 1),
	}
	c.snapshotBoardRevision()
	c.stageWhiteboardNudge("", longReply)
	if !c.passive.advisoryPending() {
		t.Fatal("expected advisory staged")
	}

	if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"first user turn"}, Operator: true, User: true, WhiteboardFirst: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.kick()

	// Durable turn committed on disk with the advisory, submit failed, and passiveTook was acked.
	if c.rec.DurableTurn == nil || !strings.Contains(c.rec.DurableTurn.Text, whiteboardOnlyAdvisory) {
		t.Fatalf("expected committed DurableTurn with advisory, got %+v", c.rec.DurableTurn)
	}
	if c.passive.advisoryPending() {
		t.Fatal("passive advisory must be acked once DurableTurn commits so retry does not double-deliver")
	}

	// Retry replays the committed DurableTurn (advisory once).
	c.proc = fp
	c.resumeDurableTurn()
	first := fp.nextSend(t)
	if strings.Count(first.Text, whiteboardOnlyAdvisory) != 1 {
		t.Fatalf("expected advisory once on durable retry: %s", first.Text)
	}

	// Simulate turn completion and send a second message: advisory must not repeat.
	c.update(func(rec *Record) { rec.DurableTurn = nil })
	c.turn = false
	if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"second user turn"}, Operator: true, User: true, WhiteboardFirst: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.kick()
	second := fp.nextSend(t)
	if strings.Contains(second.Text, whiteboardOnlyAdvisory) {
		t.Fatalf("advisory double-delivered on turn after durable retry: %s", second.Text)
	}
}

func TestCreateLeadWhiteboardFirst(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t).start()
	boolPtr := func(v bool) *bool { return &v }

	// Omitted WhiteboardFirst (nil) defaults to WhiteboardOnly=true for
	// non-companion hosted leads.
	stOn, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{})
	if err != nil {
		t.Fatalf("CreateLead(default): %v", err)
	}
	if !stOn.WhiteboardOnly {
		t.Fatal("State.WhiteboardOnly = false, want true by default")
	}
	if rec, err := h.readRecord(stOn.ID); err != nil || !rec.WhiteboardOnly {
		t.Fatalf("Record.WhiteboardOnly = %v (err=%v), want true by default", rec.WhiteboardOnly, err)
	}
	if meta, ok := h.runner.SessionMeta(stOn.ID); !ok || !meta.WhiteboardOnly {
		t.Fatalf("SessionMeta = %+v (ok=%v), want WhiteboardOnly=true", meta, ok)
	}
	if snap, ok := h.runner.AgentRecord(stOn.ID); !ok || !snap.WhiteboardOnly {
		t.Fatalf("AgentRecord = %+v (ok=%v), want WhiteboardOnly=true", snap, ok)
	}

	// Verify turnInput injects the whiteboard-only directive immediately
	// for a non-user wake turn before any user chat message is ever sent.
	cOn, err := h.runner.open(stOn.ID)
	if err != nil {
		t.Fatalf("open(%s): %v", stOn.ID, err)
	}
	var wakeDirective string
	if !cOn.do(func() {
		wakeDirective = cOn.turnInput("wake mail")
	}) {
		t.Fatal("cOn.do failed")
	}
	if !strings.Contains(wakeDirective, whiteboardFirstDirective) {
		t.Fatalf("wake turn turnInput missing whiteboard directive:\n%s", wakeDirective)
	}

	// Explicit false disables WhiteboardOnly on creation.
	stOff, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{WhiteboardFirst: boolPtr(false)})
	if err != nil {
		t.Fatalf("CreateLead(WhiteboardFirst=false): %v", err)
	}
	if stOff.WhiteboardOnly {
		t.Fatal("State.WhiteboardOnly = true, want false when explicitly false")
	}
	if rec, err := h.readRecord(stOff.ID); err != nil || rec.WhiteboardOnly {
		t.Fatalf("Record.WhiteboardOnly = %v (err=%v), want false", rec.WhiteboardOnly, err)
	}
	if meta, ok := h.runner.SessionMeta(stOff.ID); !ok || meta.WhiteboardOnly {
		t.Fatalf("SessionMeta = %+v (ok=%v), want WhiteboardOnly=false", meta, ok)
	}

	// Companion leads ignore WhiteboardFirst (both nil and explicit true) and
	// report IsCompanion/CompanionRole with WhiteboardOnly=false.
	for _, tc := range []struct {
		name string
		wf   *bool
	}{
		{name: "nil", wf: nil},
		{name: "true", wf: boolPtr(true)},
	} {
		stComp, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{
			WhiteboardFirst: tc.wf,
			CompanionRole:   "director",
		})
		if err != nil {
			t.Fatalf("CreateLead(companion %s): %v", tc.name, err)
		}
		if stComp.WhiteboardOnly {
			t.Fatalf("companion lead (%s) must never set WhiteboardOnly=true", tc.name)
		}
		if meta, ok := h.runner.SessionMeta(stComp.ID); !ok || !meta.IsCompanion || meta.WhiteboardOnly || meta.WhiteboardOnlyRev != 0 {
			t.Fatalf("companion (%s) SessionMeta = %+v (ok=%v), want IsCompanion=true WhiteboardOnly=false Rev=0", tc.name, meta, ok)
		}
		if snap, ok := h.runner.AgentRecord(stComp.ID); !ok || snap.CompanionRole != "director" || snap.WhiteboardOnly {
			t.Fatalf("companion (%s) AgentRecord = %+v (ok=%v), want CompanionRole=director WhiteboardOnly=false", tc.name, snap, ok)
		}
	}

	// HTTP /agents/leads and /agents/leads/permission default to true when
	// whiteboard_first is omitted, and respect explicit false/true.
	resDefault := h.route(localBrowser, http.MethodPost, "/agents/leads", map[string]any{
		"root":    h.root,
		"harness": BackendClaude,
	})
	if resDefault.status != http.StatusCreated {
		t.Fatalf("POST /agents/leads (default) = %d %s", resDefault.status, resDefault.body)
	}
	if st := decodeState(t, resDefault); !st.WhiteboardOnly {
		t.Fatalf("POST /agents/leads (default) State.WhiteboardOnly = false: %+v", st)
	}

	resOff := h.route(localBrowser, http.MethodPost, "/agents/leads", map[string]any{
		"root":             h.root,
		"harness":          BackendClaude,
		"whiteboard_first": false,
	})
	if resOff.status != http.StatusCreated {
		t.Fatalf("POST /agents/leads (false) = %d %s", resOff.status, resOff.body)
	}
	if st := decodeState(t, resOff); st.WhiteboardOnly {
		t.Fatalf("POST /agents/leads (false) State.WhiteboardOnly = true: %+v", st)
	}

	res := h.route(localBrowser, http.MethodPost, "/agents/leads", map[string]any{
		"root":             h.root,
		"harness":          BackendClaude,
		"whiteboard_first": true,
	})
	if res.status != http.StatusCreated {
		t.Fatalf("POST /agents/leads = %d %s", res.status, res.body)
	}
	httpLead := decodeState(t, res)
	if !httpLead.WhiteboardOnly {
		t.Fatalf("POST /agents/leads State.WhiteboardOnly = false: %+v", httpLead)
	}

	resPermDefault := h.route(localBrowser, http.MethodPost, "/agents/leads/permission", map[string]any{
		"root":             h.root,
		"harness":          BackendClaude,
		"permission_level": "read-only",
	})
	if resPermDefault.status != http.StatusCreated {
		t.Fatalf("POST /agents/leads/permission (default) = %d %s", resPermDefault.status, resPermDefault.body)
	}
	if st := decodeState(t, resPermDefault); !st.WhiteboardOnly {
		t.Fatalf("POST /agents/leads/permission (default) State.WhiteboardOnly = false: %+v", st)
	}

	resPermOff := h.route(localBrowser, http.MethodPost, "/agents/leads/permission", map[string]any{
		"root":             h.root,
		"harness":          BackendClaude,
		"permission_level": "read-only",
		"whiteboard_first": false,
	})
	if resPermOff.status != http.StatusCreated {
		t.Fatalf("POST /agents/leads/permission (false) = %d %s", resPermOff.status, resPermOff.body)
	}
	if st := decodeState(t, resPermOff); st.WhiteboardOnly {
		t.Fatalf("POST /agents/leads/permission (false) State.WhiteboardOnly = true: %+v", st)
	}

	resPerm := h.route(localBrowser, http.MethodPost, "/agents/leads/permission", map[string]any{
		"root":             h.root,
		"harness":          BackendClaude,
		"permission_level": "read-only",
		"whiteboard_first": true,
	})
	if resPerm.status != http.StatusCreated {
		t.Fatalf("POST /agents/leads/permission = %d %s", resPerm.status, resPerm.body)
	}
	permLead := decodeState(t, resPerm)
	if !permLead.WhiteboardOnly {
		t.Fatalf("POST /agents/leads/permission State.WhiteboardOnly = false: %+v", permLead)
	}

	// Existing persisted agent.json omitting whiteboard_only still loads as false (T0).
	legacyRaw := []byte(`{"reply_id":"lead-legacy","ws_session_key":"ws-legacy","root":"` + filepath.ToSlash(h.root) + `","profile":"lead","backend":"claude","lead":true}`)
	legacyRec, err := decodeRecord("agent.json", "lead-legacy", legacyRaw)
	if err != nil {
		t.Fatalf("decodeRecord(legacy): %v", err)
	}
	if legacyRec.WhiteboardOnly {
		t.Fatal("legacy agent.json omitting whiteboard_only decoded WhiteboardOnly=true, want false")
	}
}

func TestSetWhiteboardOnlyStateAndGuards(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	r := h.runner
	root := h.root
	errStatus := func(err error) int {
		var se interface{ HTTPStatus() int }
		if errors.As(err, &se) {
			return se.HTTPStatus()
		}
		return 0
	}

	lead, err := r.CreateLead(BackendClaude, root, LeadOptions{})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	initMeta, ok := r.SessionMeta(lead.ID)
	if !ok || !initMeta.WhiteboardOnly || initMeta.IsCompanion || initMeta.WhiteboardOnlyRev <= 0 {
		t.Fatalf("initial SessionMeta = %+v, ok=%v", initMeta, ok)
	}
	beforeNotify := h.notes.Load()

	// Idempotent toggle ON returns the current revision without firing extra notify.
	sameRev, err := r.SetWhiteboardOnlyState(lead.ID, true)
	if err != nil {
		t.Fatalf("idempotent SetWhiteboardOnlyState(true): %v", err)
	}
	if sameRev != initMeta.WhiteboardOnlyRev {
		t.Fatalf("idempotent rev = %d, want %d", sameRev, initMeta.WhiteboardOnlyRev)
	}
	if h.notes.Load() != beforeNotify {
		t.Fatalf("idempotent SetWhiteboardOnlyState fired notify (%d -> %d)", beforeNotify, h.notes.Load())
	}

	// Stage an advisory and verify toggling OFF clears it and bumps rev.
	c, err := r.open(lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !c.do(func() { c.passive.putAdvisory(0, whiteboardOnlyAdvisory, 1, true) }) {
		t.Fatal("putAdvisory failed")
	}
	offRev, err := r.SetWhiteboardOnlyState(lead.ID, false)
	if err != nil {
		t.Fatalf("SetWhiteboardOnlyState(false): %v", err)
	}
	if offRev <= initMeta.WhiteboardOnlyRev {
		t.Fatalf("OFF rev = %d, want > %d", offRev, initMeta.WhiteboardOnlyRev)
	}
	if h.notes.Load() <= beforeNotify {
		t.Fatal("expected notify callback on WhiteboardOnly change")
	}
	if meta, ok := r.SessionMeta(lead.ID); !ok || meta.WhiteboardOnly || meta.WhiteboardOnlyRev != offRev {
		t.Fatalf("after OFF SessionMeta = %+v, ok=%v (want rev %d)", meta, ok, offRev)
	}
	var stillPending bool
	c.do(func() { stillPending = c.passive.advisoryPending() })
	if stillPending {
		t.Fatal("toggling WhiteboardOnly OFF must clear pending advisory")
	}

	// Toggle back ON via SetWhiteboardOnly.
	st, err := r.SetWhiteboardOnly(lead.ID, true)
	if err != nil || !st.WhiteboardOnly {
		t.Fatalf("SetWhiteboardOnly(true) = %+v, %v", st, err)
	}
	onMeta, ok := r.SessionMeta(lead.ID)
	if !ok || !onMeta.WhiteboardOnly || onMeta.WhiteboardOnlyRev <= offRev {
		t.Fatalf("SessionMeta = %+v, ok=%v (off rev=%d)", onMeta, ok, offRev)
	}
	if snap, ok := r.AgentRecord(lead.ID); !ok || !snap.WhiteboardOnly {
		t.Fatalf("AgentRecord = %+v, ok=%v", snap, ok)
	}

	// Companion lead -> 403.
	comp, err := r.CreateLead(BackendClaude, root, LeadOptions{CompanionRole: "director"})
	if err != nil {
		t.Fatalf("CreateLead(companion): %v", err)
	}
	if _, err := r.SetWhiteboardOnlyState(comp.ID, true); errStatus(err) != http.StatusForbidden {
		t.Fatalf("companion status = %d (err=%v), want 403", errStatus(err), err)
	}

	// Spawned child -> 403.
	child, err := r.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		PermissionLevel:    PermissionWorkdirWrite,
		delegatedAuthority: true,
		Root:               root,
		Prompt:             "child",
		Tier:               "small",
		Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if _, err := r.SetWhiteboardOnlyState(child.ID, true); errStatus(err) != http.StatusForbidden {
		t.Fatalf("child status = %d (err=%v), want 403", errStatus(err), err)
	}

	// Unknown -> 404.
	if _, err := r.SetWhiteboardOnlyState("missing-id", true); errStatus(err) != http.StatusNotFound {
		t.Fatalf("unknown status = %d (err=%v), want 404", errStatus(err), err)
	}

	// Closed lead -> 409.
	if _, err := r.CloseConversation(lead.ID); err != nil {
		t.Fatalf("CloseConversation: %v", err)
	}
	if _, err := r.SetWhiteboardOnlyState(lead.ID, true); errStatus(err) != http.StatusConflict {
		t.Fatalf("closed status = %d (err=%v), want 409", errStatus(err), err)
	}
}

func TestWhiteboardOnlyLiveToggleKeepsAmbientSingleAndConventionFree(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	r := h.runner
	root := h.root

	lead, err := r.CreateLead(BackendClaude, root, LeadOptions{})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	c, err := r.open(lead.ID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := r.SetWhiteboardOnlyState(lead.ID, false); err != nil {
		t.Fatalf("SetWhiteboardOnlyState(false): %v", err)
	}
	state, err := r.SetWhiteboardOnly(lead.ID, true)
	if err != nil || !state.WhiteboardOnly {
		t.Fatalf("SetWhiteboardOnly(true) = %+v, %v", state, err)
	}

	var got string
	if !c.do(func() {
		c.passive.putAdvisory(0, whiteboardOnlyAdvisory, 1, true)
		got = c.turnInput("ambient advisory")
	}) {
		t.Fatal("turnInput did not complete")
	}
	if count := strings.Count(got, "<"+ambientBlockName+">"); count != 1 {
		t.Fatalf("ambient block count = %d, want 1: %q", count, got)
	}
	if count := strings.Count(got, "</"+ambientBlockName+">"); count != 1 {
		t.Fatalf("ambient closing block count = %d, want 1: %q", count, got)
	}
	for _, forbidden := range []string{"# Interactive views", "presence flags"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("ambient unexpectedly embeds ws-view convention %q: %q", forbidden, got)
		}
	}
}

func TestSetWhiteboardOnlyPersistFailureKeepsMemoryConsistentAndRetrySucceeds(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	r := h.runner

	falseVal := false
	lead, err := r.CreateLead(BackendClaude, h.root, LeadOptions{WhiteboardFirst: &falseVal})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	beforeMeta, ok := r.SessionMeta(lead.ID)
	if !ok || beforeMeta.WhiteboardOnly || beforeMeta.WhiteboardOnlyRev <= 0 {
		t.Fatalf("initial SessionMeta = %+v, ok=%v", beforeMeta, ok)
	}
	c, err := r.open(lead.ID)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	var failPersist atomic.Bool
	failPersist.Store(true)
	if !c.do(func() {
		c.onPersistRecord = func(Record) error {
			if failPersist.Load() {
				return errors.New("injected persist error")
			}
			return nil
		}
	}) {
		t.Fatal("failed to install onPersistRecord hook")
	}

	beforeNotify := h.notes.Load()
	if _, err := r.SetWhiteboardOnly(lead.ID, true); err == nil {
		t.Fatal("expected SetWhiteboardOnly(true) to fail when persistence errors")
	}
	if h.notes.Load() != beforeNotify {
		t.Fatalf("failed toggle must not fire notify (%d -> %d)", beforeNotify, h.notes.Load())
	}
	if meta, ok := r.SessionMeta(lead.ID); !ok || meta.WhiteboardOnly || meta.WhiteboardOnlyRev != beforeMeta.WhiteboardOnlyRev {
		t.Fatalf("after failed toggle SessionMeta = %+v (ok=%v), want WhiteboardOnly=false Rev=%d", meta, ok, beforeMeta.WhiteboardOnlyRev)
	}
	if snap, ok := r.AgentRecord(lead.ID); !ok || snap.WhiteboardOnly {
		t.Fatalf("after failed toggle AgentRecord = %+v (ok=%v), want WhiteboardOnly=false", snap, ok)
	}
	if rec, err := h.readRecord(lead.ID); err != nil || rec.WhiteboardOnly {
		t.Fatalf("after failed toggle disk Record.WhiteboardOnly = %v (err=%v), want false", rec.WhiteboardOnly, err)
	}
	var wakeInput string
	if !c.do(func() { wakeInput = c.turnInput("wake") }) {
		t.Fatal("c.do failed")
	}
	if strings.Contains(wakeInput, whiteboardFirstDirective) {
		t.Fatalf("failed toggle leaked directive into turnInput: %q", wakeInput)
	}

	// Once persistence recovers, retrying the same toggle re-attempts persistence and succeeds.
	failPersist.Store(false)
	rev, err := r.SetWhiteboardOnlyState(lead.ID, true)
	if err != nil {
		t.Fatalf("retry SetWhiteboardOnlyState(true): %v", err)
	}
	if rev <= beforeMeta.WhiteboardOnlyRev {
		t.Fatalf("retry rev = %d, want > %d", rev, beforeMeta.WhiteboardOnlyRev)
	}
	if meta, ok := r.SessionMeta(lead.ID); !ok || !meta.WhiteboardOnly || meta.WhiteboardOnlyRev != rev {
		t.Fatalf("after retry SessionMeta = %+v (ok=%v), want WhiteboardOnly=true Rev=%d", meta, ok, rev)
	}
	if rec, err := h.readRecord(lead.ID); err != nil || !rec.WhiteboardOnly {
		t.Fatalf("after retry disk Record.WhiteboardOnly = %v (err=%v), want true", rec.WhiteboardOnly, err)
	}
	if !c.do(func() { wakeInput = c.turnInput("wake") }) {
		t.Fatal("c.do failed")
	}
	if !strings.Contains(wakeInput, whiteboardFirstDirective) {
		t.Fatalf("retry did not activate whiteboard directive in turnInput: %q", wakeInput)
	}
}

func TestBeginTurnClearsBoardRevisionWhenQuietReplayingOrWrapHold(t *testing.T) {
	t.Parallel()
	newConv := func(t *testing.T) *conv {
		t.Helper()
		var rev atomic.Uint64
		rev.Store(1)
		r := NewRunner(Options{
			Dir:                t.TempDir(),
			WhiteboardRevision: func(_, _ string) uint64 { return rev.Load() },
			Now:                time.Now,
		})
		dir := t.TempDir()
		return &conv{
			r:    r,
			rec:  Record{ReplyID: "lead-bt", Lead: true, Backend: BackendClaude, Root: t.TempDir(), WSKey: "k-bt", WhiteboardOnly: true},
			live: newLiveWriter(dir, "k-bt", BackendClaude, time.Now, io.Discard),
		}
	}

	for _, tc := range []struct {
		name      string
		quiet     bool
		replaying bool
		wrapHold  bool
		wantOK    bool
	}{
		{name: "quiet reattach replay clears wbRev", quiet: true, wantOK: false},
		{name: "replaying clears wbRev", replaying: true, wantOK: false},
		{name: "wrapHold clears wbRev", wrapHold: true, wantOK: false},
		{name: "normal turn snapshots wbRev", wantOK: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newConv(t)
			c.wbRev, c.wbRevOK = 99, true // seed stale value to confirm explicit reset
			c.replaying = tc.replaying
			c.wrapHold = tc.wrapHold

			c.beginTurn(tc.quiet)

			if c.wbRevOK != tc.wantOK {
				t.Fatalf("wbRevOK = %v, want %v (wbRev=%d)", c.wbRevOK, tc.wantOK, c.wbRev)
			}
			if !tc.wantOK && c.wbRev != 0 {
				t.Fatalf("wbRev = %d, want 0 when skipped", c.wbRev)
			}
			c.stageWhiteboardNudge("", longReply)
			if got := c.passive.advisoryPending(); got != tc.wantOK {
				t.Fatalf("advisoryPending = %v, want %v", got, tc.wantOK)
			}
		})
	}
}

func TestSetWhiteboardOnlyBumpsRevisionClearsAdvisoryAndPersists(t *testing.T) {
	t.Parallel()
	r := newWBRig(t)
	c := r.runner.conv(r.id)
	rev := func() int64 {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.wbOnlyRev
	}
	r0 := rev()
	r.setMode(false)
	r1 := rev()
	if r1 <= r0 || r.sticky() {
		t.Fatalf("OFF: rev %d -> %d sticky=%v", r0, r1, r.sticky())
	}
	r.setMode(false) // no-op keeps the revision
	if rev() != r1 {
		t.Fatalf("no-op OFF bumped the revision: %d -> %d", r1, rev())
	}
	r.setMode(true)
	if r2 := rev(); r2 <= r1 || !r.sticky() {
		t.Fatalf("ON: rev %d -> %d sticky=%v", r1, r2, r.sticky())
	}
	if raw, err := r.readRecord(r.id); err != nil || !raw.WhiteboardOnly {
		t.Fatalf("persisted record = %+v, %v", raw, err)
	}
	c.passive.putAdvisory(c.openGen(), whiteboardOnlyAdvisory, 0, false)
	if !r.advisoryPending() {
		t.Fatal("advisory not staged")
	}
	r.setMode(false)
	if r.advisoryPending() {
		t.Fatal("explicit OFF left the advisory pending")
	}
}
