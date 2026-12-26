package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// codexSteerProc is a held Codex process with a known request epoch.
type codexSteerProc struct {
	*queuedMailProc
	epoch string
	last  uint64
}

func (p *codexSteerProc) steerRequests() (string, uint64) { return p.epoch, p.last }

// newCodexSteerWorker restores an open worker turn t1 with these pending
// steers. The test owns the conversation loop.
func newCodexSteerWorker(t *testing.T, steered ...steeredReport) (*conv, *codexSteerProc, *logBuffer) {
	t.Helper()
	rec := Record{
		ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: BackendCodex, Parent: &leadParent,
		TurnOpen: true, HolderID: "holder", TurnStartHolderID: "holder", HolderSeq: 10, TurnStartSeq: 5,
		Steered: steered, SteerSeq: len(steered),
	}
	rec.CodexWorkerTurn = rec.bindCodexTurn("t1")
	return restoreCodexSteerWorker(t, rec)
}

func restoreCodexSteerWorker(t *testing.T, rec Record) (*conv, *codexSteerProc, *logBuffer) {
	t.Helper()
	c, p := restoreQueuedMailWorker(t, ProcessExternal, rec)
	c.steerAnswers, c.seq = rec.SteerAnswers, rec.HolderSeq
	log := &logBuffer{}
	c.r.opts.ChildMail, c.r.opts.Log = (&childMailRecorder{}).add, log
	proc := &codexSteerProc{queuedMailProc: p, epoch: "e2"}
	c.proc = proc
	return c, proc, log
}

func pendingSteers(texts ...string) []steeredReport {
	out := make([]steeredReport, len(texts))
	for i, text := range texts {
		out[i] = steeredReport{Seq: i + 1, Text: text}
	}
	return out
}

func userItem(id, text string) codexItem {
	return codexItem{ID: id, Type: "userMessage", Content: []codexshard.UserMessagePart{{Type: "text", Text: text}}}
}

func echoEvent(id, text string, seq uint64) Event {
	return Event{UserTaken: text, userItemID: id, codexTurnID: "t1", Seq: seq}
}

func steerSeqs(steered []steeredReport) []int {
	seqs := []int{}
	for _, s := range steered {
		seqs = append(seqs, s.Seq)
	}
	return seqs
}

// endCodexSteerTurn is the TurnEnd's own requeue of steers no run took.
func endCodexSteerTurn(c *conv) {
	c.turn = false
	c.unsteer(false)
}

func TestCodexWorkerSteerPlan(t *testing.T) {
	t.Parallel()
	const secret = "use Authorization: Bearer abc now"
	digest := codexshard.PreMaskID
	applied := func(ids ...string) (out []codexEcho) {
		for _, id := range ids {
			out = append(out, codexEcho{ID: id})
		}
		return out
	}
	prompt := userItem("p", "prompt")
	type row struct {
		pending    []string
		echoes     codexEchoes
		incomplete bool
		items      []codexItem
		// taken pairs each taken sequence with its item.
		taken              string
		untaken, undecided []int
	}
	for name, tc := range map[string]row{
		"taken":                    {pending: []string{"a"}, items: []codexItem{prompt, userItem("i", "a")}, taken: "1=i"},
		"not taken":                {pending: []string{"a"}, items: []codexItem{prompt, {ID: "m", Type: "agentMessage", Text: "a"}}, untaken: []int{1}},
		"one of two identical":     {pending: []string{"a", "a"}, items: []codexItem{prompt, userItem("i", "a")}, taken: "1=i", untaken: []int{2}},
		"both identical":           {pending: []string{"a", "a"}, items: []codexItem{prompt, userItem("i", "a"), userItem("j", "a")}, taken: "1=i 2=j"},
		"earlier copy applied":     {pending: []string{"a"}, echoes: codexEchoes{Items: applied("i")}, items: []codexItem{prompt, userItem("i", "a")}, untaken: []int{1}},
		"applied, then taken":      {pending: []string{"a"}, echoes: codexEchoes{Items: applied("i")}, items: []codexItem{prompt, userItem("i", "a"), userItem("j", "a")}, taken: "1=j"},
		"gap before an applied":    {pending: []string{"a"}, echoes: codexEchoes{Items: applied("j")}, items: []codexItem{prompt, userItem("i", "a"), userItem("j", "a")}, taken: "1=i"},
		"prompt with its text":     {pending: []string{"prompt"}, items: []codexItem{prompt}, untaken: []int{1}},
		"steer repeats the prompt": {pending: []string{"prompt"}, echoes: codexEchoes{Items: applied("p")}, items: []codexItem{prompt, userItem("i", "prompt")}, taken: "1=i"},
		"other input":              {pending: []string{"a"}, items: []codexItem{prompt, userItem("g", "guidance")}, untaken: []int{1}},
		"guidance, none shown":     {pending: []string{"a"}, echoes: codexEchoes{Guidance: []string{digest("a")}}, items: []codexItem{prompt}, untaken: []int{1}},
		"guidance or steer":        {pending: []string{"a", "b"}, echoes: codexEchoes{Guidance: []string{digest("a")}}, items: []codexItem{prompt, userItem("i", "a"), userItem("j", "b")}, taken: "2=j", undecided: []int{1}},
		"guidance and both":        {pending: []string{"a", "a"}, echoes: codexEchoes{Guidance: []string{digest("a")}}, items: []codexItem{prompt, userItem("i", "a"), userItem("j", "a"), userItem("k", "a")}, taken: "1=i 2=j"},
		"masked with digest":       {pending: []string{secret}, echoes: codexEchoes{Items: []codexEcho{{ID: "i", Key: digest(secret)}}}, items: []codexItem{prompt, userItem("i", "use [redacted] now")}, taken: "1=i"},
		"masked, other digest":     {pending: []string{secret}, echoes: codexEchoes{Items: []codexEcho{{ID: "i", Key: digest("else")}}}, items: []codexItem{prompt, userItem("i", "use [redacted] now")}, untaken: []int{1}},
		"masked without digest":    {pending: []string{secret, "plain"}, items: []codexItem{prompt, userItem("i", "use [redacted] now")}, untaken: []int{2}, undecided: []int{1}},
		"masked, already applied":  {pending: []string{secret}, echoes: codexEchoes{Items: applied("i")}, items: []codexItem{prompt, userItem("i", "use [redacted] now")}, untaken: []int{1}},
		"literal mask":             {pending: []string{"use [redacted] now"}, items: []codexItem{prompt, userItem("i", "use [redacted] now")}, taken: "1=i"},
		"literal or masked":        {pending: []string{"use [redacted] now", secret}, items: []codexItem{prompt, userItem("i", "use [redacted] now")}, undecided: []int{1, 2}},
		"older writer, a match":    {pending: []string{"a", "b"}, incomplete: true, items: []codexItem{prompt, userItem("i", "a")}, untaken: []int{2}, undecided: []int{1}},
		"dropped ids, before":      {pending: []string{"a"}, echoes: codexEchoes{Items: applied("k"), Truncated: true}, items: []codexItem{prompt, userItem("i", "a"), userItem("k", "x")}, undecided: []int{1}},
		"dropped ids, after":       {pending: []string{"a"}, echoes: codexEchoes{Items: applied("k"), Truncated: true}, items: []codexItem{prompt, userItem("k", "x"), userItem("i", "a")}, taken: "1=i"},
		"empty history":            {pending: []string{"a", "b"}, undecided: []int{1, 2}},
		"missing id":               {pending: []string{"a"}, items: []codexItem{prompt, userItem("", "a")}, undecided: []int{1}},
		"repeated id":              {pending: []string{"a"}, items: []codexItem{prompt, userItem("i", "a"), userItem("i", "a")}, undecided: []int{1}},
		"applied id absent":        {pending: []string{"a"}, echoes: codexEchoes{Items: applied("x")}, items: []codexItem{prompt, userItem("i", "a")}, undecided: []int{1}},
	} {
		t.Run(name, func(t *testing.T) {
			plan := planCodexSteers(pendingSteers(tc.pending...), tc.echoes, !tc.incomplete, tc.items)
			var taken []string
			for _, s := range plan.taken {
				taken = append(taken, fmt.Sprintf("%d=%s", s.seq, s.item))
			}
			if got := strings.Join(taken, " "); got != tc.taken || !slices.Equal(plan.untaken, tc.untaken) || !slices.Equal(plan.undecided, tc.undecided) {
				t.Fatalf("taken=%q untaken=%v undecided=%v, want %q %v %v", got, plan.untaken, plan.undecided, tc.taken, tc.untaken, tc.undecided)
			}
			if (plan.reason != "") != (len(tc.undecided) > 0) {
				t.Fatalf("reason = %q for %d undecided", plan.reason, len(tc.undecided))
			}
		})
	}
}

// The recorded 0.180.0 history settles its own steer and requeues another.
func TestCodexWorkerSteerReconcileFixture(t *testing.T) {
	var r struct {
		Thread codexThread `json:"thread"`
	}
	msgs := readCodexFixture(t, "codex-0.180.0-worker-steer.jsonl")
	if err := json.Unmarshal(responseTo(t, msgs, `"wsc/recover/probe/1"`).Result, &r); err != nil {
		t.Fatal(err)
	}
	items := r.Thread.Turns[0].Items
	steer := codexshard.UserMessageText(items[1].Content)
	c, _, _ := newCodexSteerWorker(t,
		steeredReport{Seq: 1, Text: "[mail] " + steer, Mail: steer},
		steeredReport{Seq: 2, Text: steer},
	)
	c.wrapHold = true
	if err := c.reconcileCodexWorkerSteers(items); err != nil {
		t.Fatal(err)
	}
	if got := steerSeqs(c.steered); !slices.Equal(got, []int{1}) {
		t.Fatalf("pending = %v, want only the mail", got)
	}
	endCodexSteerTurn(c)
	rec := queuedMailSnapshot(t, c)
	if len(rec.Steered) != 0 || !slices.Equal(rec.Reports, []string{steer}) || rec.SteerAnswers != 2 {
		t.Fatalf("steered=%+v reports=%q answers=%d, want the mail requeued once", rec.Steered, rec.Reports, rec.SteerAnswers)
	}
}

// Every certain outcome survives a batch that also has an undecidable steer.
func TestCodexWorkerSteerReconcileMixed(t *testing.T) {
	const secret = unconfirmedSecret + " Authorization: Bearer abc"
	c, _, log := newCodexSteerWorker(t)
	sendSteerEntry(t, c.r.opts.Dir, c.id, wsinbox.Entry{Parts: []string{"taken"}}, c.r.opts.Now())
	c.refreshHeld()
	recs, _, _ := c.claimSteerInputs(nil)
	claims := steerClaimNames(recs)
	if len(claims) != 1 {
		t.Fatalf("claims = %v, want one", claims)
	}
	c.steered = []steeredReport{
		{Seq: 1, Text: "taken", Mark: 1, InboxClaims: claims},
		{Seq: 2, Text: "legend untaken", Mail: "untaken", Mark: 2},
		{Seq: 3, Text: secret, Mark: 3, Senders: []string{"alice"}},
	}
	c.steerSeq, c.wrapHold = 3, true
	c.saveSteered()
	mail := &childMailRecorder{}
	c.r.opts.ChildMail = mail.add
	addTestPeer(t, c.r, "alice", false)

	err := c.reconcileCodexWorkerSteers([]codexItem{
		userItem("p", "prompt"), userItem("i", "taken"), userItem("j", unconfirmedSecret+" [redacted]"),
	})
	if err == nil || strings.Contains(err.Error(), unconfirmedSecret) || strings.Contains(err.Error(), "lost") {
		t.Fatalf("error = %v, want one without message text", err)
	}
	if got := steerSeqs(c.steered); !slices.Equal(got, []int{3}) || c.steered[0].Mark != 0 || c.turnMark != 1 {
		t.Fatalf("pending=%+v mark=%d, want only 3, uncovered, at mark 1", c.steered, c.turnMark)
	}
	if orphans, err := wsinbox.PendingClaims(c.inbox, nil); err != nil || len(orphans) != 0 {
		t.Fatalf("claims of the taken steer still pending: %+v, %v", orphans, err)
	}
	c.failCodexWorkerRecovery(err.Error())
	rec := queuedMailSnapshot(t, c)
	if len(rec.Steered) != 0 || !slices.Equal(rec.Reports, []string{"untaken"}) {
		t.Fatalf("steered=%+v reports=%q, want the untaken mail once", rec.Steered, rec.Reports)
	}
	notices, reports := unconfirmedMail(t, mail)
	if len(notices["alice"]) != 1 || len(notices) != 1 || len(reports) != 1 {
		t.Fatalf("notices=%q reports=%q, want one each", notices, reports)
	}
	if all := log.String() + fmt.Sprint(notices, reports); strings.Contains(all, unconfirmedSecret) {
		t.Fatalf("message text left the record: %s", all)
	}
}

func TestCodexWorkerSteerUnprovenTurn(t *testing.T) {
	c, _, _ := newCodexSteerWorker(t, pendingSteers("a")...)
	c.rec.CodexWorkerTurn = nil
	if err := c.reconcileCodexWorkerSteers([]codexItem{userItem("p", "x"), userItem("i", "a")}); err == nil || len(c.steered) != 1 {
		t.Fatalf("err=%v pending=%d, want the steer undecided", err, len(c.steered))
	}
}

// One write removes the steer and stores its item, so neither a replay of the
// same message nor the history settles a later steer with the same text.
func TestCodexWorkerSteerReceiptIsAtomic(t *testing.T) {
	c, _, _ := newCodexSteerWorker(t, pendingSteers("same", "same")...)
	writes := 0
	c.onPersistRecord = func(rec Record) error {
		if len(rec.Steered) < 2 {
			writes++
			if !rec.CodexWorkerTurn.echoes().has("i") {
				t.Error("a write dropped the steer without its item")
			}
		}
		return nil
	}
	c.handle(echoEvent("p", "prompt", 11))
	c.handle(echoEvent("i", "same", 12))
	if got := steerSeqs(c.steered); !slices.Equal(got, []int{2}) || writes == 0 {
		t.Fatalf("pending=%v after %d writes, want 2", got, writes)
	}

	// Crash: the restored daemon sees the message again, new or replayed.
	next, _, _ := restoreCodexSteerWorker(t, queuedMailSnapshot(t, c))
	next.replaying = true
	replayed := echoEvent("i", "same", 9)
	replayed.Replay = true
	next.handle(replayed)
	next.handle(echoEvent("i", "same", 12))
	unseen := echoEvent("unrecorded", "same", 10)
	unseen.Replay = true
	next.handle(unseen)
	if got := steerSeqs(next.steered); !slices.Equal(got, []int{2}) {
		t.Fatalf("pending after replay = %v, want 2", got)
	}
	next.replaying = false
	items := []codexItem{userItem("p", "prompt"), userItem("i", "same")}
	if err := next.reconcileCodexWorkerSteers(items); err != nil || !slices.Equal(steerSeqs(next.steered), []int{2}) {
		t.Fatalf("err=%v pending=%v, want 2 untaken", err, steerSeqs(next.steered))
	}
	// This daemon's own receipts leave the evidence complete.
	if err := next.reconcileCodexWorkerSteers(append(items, userItem("j", "same"))); err != nil || len(next.steered) != 0 {
		t.Fatalf("err=%v pending=%v, want 2 taken", err, steerSeqs(next.steered))
	}
}

// A receipt that extends a published result is written from a private copy of
// the record. The evidence must follow it back.
func TestCodexWorkerSteerCoverageReceipt(t *testing.T) {
	c, _, _ := newCodexSteerWorker(t, pendingSteers("same", "same")...)
	c.sends, c.rec.Sends = 1, 1
	c.steered[0].Mark = 1
	c.steered[0].origin = &steerOrigin{result: TurnResult{Status: TurnDone}}
	c.handle(echoEvent("i", "same", 11))
	if !slices.Equal(steerSeqs(c.steered), []int{2}) || c.settled.mark != 1 {
		t.Fatalf("pending=%v settled mark=%d, want 2 and 1", steerSeqs(c.steered), c.settled.mark)
	}
	items := []codexItem{userItem("p", "prompt"), userItem("i", "same"), userItem("j", "same")}
	if err := c.reconcileCodexWorkerSteers(items); err != nil || len(c.steered) != 0 {
		t.Fatalf("err=%v pending=%v, want 2 taken", err, steerSeqs(c.steered))
	}
}

// Records missing before the retained tail make its answers and messages
// ambiguous: a refusal must not requeue the wrong steer.
func TestCodexWorkerSteerHeldAfterGap(t *testing.T) {
	const secret = "use Authorization: Bearer abc now"
	for name, hold := range map[string]func(*conv) uint64{
		"unapplied records gone": func(c *conv) uint64 { c.replaying = true; return 20 },
		"gap in the turn": func(c *conv) uint64 {
			c.replaying = true
			c.handle(Event{ReplayGap: true})
			return 11
		},
		"recovery pending": func(c *conv) uint64 { c.wrapHold = true; return 11 },
	} {
		t.Run(name, func(t *testing.T) {
			c, _, _ := newCodexSteerWorker(t, pendingSteers("refused", "same", secret)...)
			seq := hold(c)
			masked := echoEvent("k", "use [redacted] now", seq+2)
			masked.userTakenID = codexSteerID(codexshard.PreMaskID(secret))
			c.handle(Event{SteerAnswer: &SteerAnswer{Refusal: "no", request: "wsc/control/e1/2"}, Seq: seq})
			c.handle(echoEvent("i", "same", seq+1))
			c.handle(masked)
			if len(c.steered) != 3 || c.steerAnswers != 0 || len(c.rec.Reports) != 0 || !c.codexSteersUnread() {
				t.Fatalf("held records were applied: pending=%v answers=%d reports=%q", steerSeqs(c.steered), c.steerAnswers, c.rec.Reports)
			}
			if err := c.update(func(*Record) {}); err != nil {
				t.Fatal(err)
			}
			// The cursor can pass them. A restart still needs the history.
			rec := queuedMailSnapshot(t, c)
			rec.HolderSeq = seq + 2
			next, _, _ := restoreCodexSteerWorker(t, rec)
			next.replaying = true
			if !next.codexSteersUnread() || !next.holdsCodexSteers() {
				t.Fatal("a restart forgot the held records")
			}
			next.replaying, next.wrapHold = false, true
			items := []codexItem{userItem("p", "prompt"), userItem("i", "same"), userItem("k", "use [redacted] now")}
			if err := next.reconcileCodexWorkerSteers(items); err != nil {
				t.Fatal(err)
			}
			if got := steerSeqs(next.steered); !slices.Equal(got, []int{1}) || next.codexSteersUnread() {
				t.Fatalf("pending = %v, want only the refused steer", got)
			}
			next.wrapHold = false
			endCodexSteerTurn(next)
			if rec := queuedMailSnapshot(t, next); !slices.Equal(rec.Reports, []string{"refused"}) || len(rec.Steered) != 0 {
				t.Fatalf("reports=%q steered=%+v, want the refused steer once", rec.Reports, rec.Steered)
			}
		})
	}
}

// A replay that misses nothing still recovers steers an earlier daemon held.
// Continuing the turn would leave them pending with their answers used up.
func TestCodexWorkerSteerHeldForcesRecovery(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprint(held), func(t *testing.T) {
			c, _, _ := newCodexSteerWorker(t, pendingSteers("a")...)
			c.replaying = true
			if held {
				c.holdCodexSteers()
			}
			c.handle(Event{ReplayDone: true})
			if running := c.turn && c.rec.TurnOpen && !c.wrapHold; running == held {
				t.Fatalf("turn continues = %v with held=%v", running, held)
			}
		})
	}
}

// Without a gap the replay's unseen answers and messages count as usual.
func TestCodexWorkerSteerCompleteReplay(t *testing.T) {
	c, _, _ := newCodexSteerWorker(t, pendingSteers("a", "b")...)
	c.replaying = true
	c.handle(Event{SteerAnswer: &SteerAnswer{request: "wsc/control/e1/1"}, Seq: 11})
	c.handle(echoEvent("i", "a", 12))
	c.handle(Event{SteerAnswer: &SteerAnswer{Refusal: "no", request: "wsc/control/e1/2"}, Seq: 13})
	if len(c.steered) != 0 || !slices.Equal(c.rec.Reports, []string{"b"}) || c.steerAnswers != 2 || c.codexSteersUnread() {
		t.Fatalf("pending=%v reports=%q answers=%d", steerSeqs(c.steered), c.rec.Reports, c.steerAnswers)
	}
}

// A resync counts every request written before it, whatever the cursor was,
// and a late answer to one of them is not the next steer's.
func TestCodexWorkerSteerResync(t *testing.T) {
	c, p, _ := newCodexSteerWorker(t)
	c.steerSeq, c.steerAnswers, p.last = 2, 3, 7
	c.handle(Event{ReplayGap: true})
	if c.steerAnswers != 2 || queuedMailSnapshot(t, c).SteerAnswers != 2 {
		t.Fatalf("answers = %d, want 2", c.steerAnswers)
	}
	c.steered, c.steerSeq = []steeredReport{{Seq: 3, Text: "next"}}, 3
	answer := func(request string, seq uint64) {
		c.handle(Event{SteerAnswer: &SteerAnswer{Refusal: "no", request: request}, Seq: seq})
	}
	answer("wsc/control/e1/9", 21)
	answer("wsc/control/e2/7", 22)
	if len(c.steered) != 1 || c.steerAnswers != 2 {
		t.Fatalf("a stale answer moved the cursor to %d", c.steerAnswers)
	}
	answer("wsc/control/e2/8", 23)
	if len(c.steered) != 0 || !slices.Equal(c.rec.Reports, []string{"next"}) {
		t.Fatalf("pending=%v reports=%q, want the refusal applied", steerSeqs(c.steered), c.rec.Reports)
	}
	p.epoch, p.last = "e3", 0
	c.steered, c.steerSeq = []steeredReport{{Seq: 4, Text: "later"}}, 4
	answer("wsc/control/e3/1", 24)
	if len(c.steered) != 0 {
		t.Fatal("an answer of the running attach was dropped")
	}
}

func TestCodexWorkerSteerInterruptIsNoAnswer(t *testing.T) {
	t.Parallel()
	m := newCodexMapper("thread")
	m.worker = true
	if evs := m.mapLine([]byte(`{"id":"wsc/interrupt/e/1","result":{}}`), nopReplies{}); len(evs) != 0 {
		t.Fatalf("interrupt answer = %+v", evs)
	}
	var sent string
	p := newCodexProbeProcess(t, func(msg codexWire) (string, string) {
		sent = codexRequestKind(msg.ID)
		return `{}`, ""
	})
	p.m.sessionID, p.m.turnID = "thread", "t1"
	if err := p.Interrupt(); err != nil {
		t.Fatal(err)
	}
	if sent != "interrupt" {
		t.Fatalf("interrupt request kind = %q", sent)
	}
}

func TestCodexWorkerSteerGuidance(t *testing.T) {
	c, _, _ := newCodexSteerWorker(t, pendingSteers("wrap up")...)
	items := []codexItem{userItem("p", "prompt"), userItem("g", "wrap up")}
	c.noteCodexGuidance("wrap up")
	if err := c.reconcileCodexWorkerSteers(items); err == nil || len(c.steered) != 1 {
		t.Fatalf("err=%v pending=%d, want the shared text undecided", err, len(c.steered))
	}
	// Once echoed, guidance is explained by its item.
	c.steered = nil
	c.handle(echoEvent("g", "wrap up", 11))
	c.steered = pendingSteers("wrap up")
	if e := c.rec.CodexWorkerTurn.echoes(); len(e.Guidance) != 0 || !e.has("g") {
		t.Fatalf("evidence after the echo = %+v", e)
	}
	for range maxCodexGuidance + 3 {
		c.noteCodexGuidance("x")
	}
	if n := len(c.rec.CodexWorkerTurn.echoes().Guidance); n != maxCodexGuidance {
		t.Fatalf("guidance digests = %d, want %d", n, maxCodexGuidance)
	}
}

// Stored evidence is shared by record copies, bounded, and kept by a repeated
// stamp of the same turn.
func TestCodexWorkerSteerEvidenceIsImmutable(t *testing.T) {
	c, _, _ := newCodexSteerWorker(t)
	c.handle(echoEvent("i0", "x", 11))
	before := c.record()
	for i := 1; i <= maxCodexEchoes; i++ {
		c.handle(echoEvent(fmt.Sprintf("i%d", i), "x", uint64(11+i)))
	}
	if e := before.CodexWorkerTurn.echoes(); len(e.Items) != 1 || e.Truncated {
		t.Fatalf("an earlier copy changed: %+v", e)
	}
	c.stampCodexTurn("t1")
	after := c.record()
	if e := after.CodexWorkerTurn.echoes(); len(e.Items) != maxCodexEchoes || !e.Truncated || e.has("i0") || !e.has("i1") {
		t.Fatalf("evidence = %d items, truncated=%v", len(e.Items), e.Truncated)
	}
}

// An older daemon keeps the evidence unread. If it settled a steer meanwhile,
// a matching message can be that steer's, so the pending one is undecided.
func TestCodexWorkerSteerOlderWriter(t *testing.T) {
	items := []codexItem{userItem("p", "prompt"), userItem("i", "same")}
	for _, tc := range []struct {
		name    string
		settles bool
	}{{"unrelated write", false}, {"settles a steer", true}} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := newCodexSteerWorker(t, pendingSteers("same", "same")...)
			c.handle(echoEvent("p", "prompt", 11))
			var old preSidecarRecord
			if err := json.Unmarshal(mustJSON(t, c.record()), &old); err != nil {
				t.Fatal(err)
			}
			old.Label = "edited"
			if tc.settles {
				old.Steered = old.Steered[1:]
			}
			var rec Record
			if err := json.Unmarshal(mustJSON(t, old), &rec); err != nil {
				t.Fatal(err)
			}
			if !rec.CodexWorkerTurn.echoes().has("p") {
				t.Fatalf("older rewrite dropped the evidence: %+v", rec.CodexWorkerTurn)
			}
			next, _, _ := restoreCodexSteerWorker(t, rec)
			next.saveSteered()
			err := next.reconcileCodexWorkerSteers(items)
			if got := steerSeqs(next.steered); (err != nil) != tc.settles || !slices.Equal(got, []int{2}) {
				t.Fatalf("err=%v pending=%v", err, got)
			}
		})
	}
	t.Run("absent evidence", func(t *testing.T) {
		c, _, _ := newCodexSteerWorker(t, pendingSteers("same")...)
		if raw := string(mustJSON(t, c.record())); strings.Contains(raw, "echoes") {
			t.Fatalf("empty evidence was written: %s", raw)
		}
		if err := c.reconcileCodexWorkerSteers(items); err != nil || len(c.steered) != 0 {
			t.Fatalf("err=%v pending=%d, want the steer taken", err, len(c.steered))
		}
	})
	// The start was passed by a daemon that stored no identity.
	t.Run("start already replayed", func(t *testing.T) {
		c, _, _ := newCodexSteerWorker(t, pendingSteers("same")...)
		c.rec.CodexWorkerTurn, c.rec.CodexPromptSeq, c.replaying = nil, c.rec.TurnStartSeq, true
		c.noteCodexTurn(Event{TurnStart: true, codexTurnID: "t1", Seq: 6, Replay: true}, false)
		c.noteCodexTurn(Event{ReplayDone: true}, false)
		c.replaying = false
		if err := c.reconcileCodexWorkerSteers(items); err == nil || len(c.steered) != 1 {
			t.Fatalf("err=%v pending=%d, want the match undecided", err, len(c.steered))
		}
	})
	t.Run("start first seen in the replay", func(t *testing.T) {
		c, _, _ := newCodexSteerWorker(t, pendingSteers("same", "same")...)
		c.rec.CodexWorkerTurn, c.rec.CodexPromptSeq, c.replaying = nil, c.rec.TurnStartSeq, true
		c.noteCodexTurn(Event{TurnStart: true, codexTurnID: "t1", Seq: 11}, false)
		c.handle(echoEvent("i", "same", 12))
		c.noteCodexTurn(Event{ReplayDone: true}, false)
		c.replaying = false
		if err := c.reconcileCodexWorkerSteers(items); err != nil || !slices.Equal(steerSeqs(c.steered), []int{2}) {
			t.Fatalf("err=%v pending=%v, want 2 untaken", err, steerSeqs(c.steered))
		}
	})
}

// A mail batch cut short by a failed write keeps its unwritten suffix as mail.
// Of the written ones, the untaken mail goes back once.
func TestCodexWorkerSteerQueuedMail(t *testing.T) {
	c, p, _ := newCodexSteerWorker(t)
	c.rec.Mail = []string{"first", "second", "third"}
	p.onSteer = func(n int) error {
		if n == 3 {
			return errors.New("closed")
		}
		return nil
	}
	c.steerQueuedMail()
	if got := steerSeqs(c.steered); !slices.Equal(got, []int{1, 2}) || !slices.Equal(c.rec.Mail, []string{"third"}) {
		t.Fatalf("pending=%v mail=%q, want the unwritten suffix back", got, c.rec.Mail)
	}
	c.handle(echoEvent("p", "prompt", 11))
	c.handle(echoEvent("i", c.steered[0].Text, 12))
	c.wrapHold = true
	items := []codexItem{userItem("p", "prompt"), userItem("i", p.attempts[0].Text)}
	if err := c.reconcileCodexWorkerSteers(items); err != nil {
		t.Fatal(err)
	}
	c.wrapHold = false
	endCodexSteerTurn(c)
	if rec := queuedMailSnapshot(t, c); !slices.Equal(rec.Reports, []string{"second"}) || len(rec.Steered) != 0 {
		t.Fatalf("reports=%q steered=%+v, want the untaken mail once", rec.Reports, rec.Steered)
	}
}
