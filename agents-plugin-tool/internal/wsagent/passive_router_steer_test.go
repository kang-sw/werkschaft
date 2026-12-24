package wsagent

import (
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func stageOtherPassiveInput(c *conv, version string, rev uint64) {
	gen := c.openGen()
	c.passive.put(gen, "job", "exec-"+version)
	c.passive.putBoardNotice(gen, "board", "topic", "board-"+version, rev)
	c.passive.putAdvisory(gen, "advisory-"+version, 0, false)
}

// All four channels are eligible. Returning the full render lets the tests
// compare the pending versions even while a steer owns them for delivery.
func stageRouterSteerInput(t *testing.T, c *conv) string {
	t.Helper()
	card := routerTestCard(1)
	dispatchRouterCard(t, c, card)
	const answer = "found path/to/file.go:31\n  func Lookup()"
	if !c.finishRouter(c.openGen(), card.ID, "done", answer, []string{"source.md:99"}) {
		t.Fatal("completion rejected")
	}
	stageOtherPassiveInput(c, "initial", 1)
	block, takes := c.passive.render(c.openGen())
	t1, t2, ok := strings.Cut(block, "T2 ["+card.ID+"]")
	if !ok || len(takes) != 5 || !strings.Contains(t1, "T1 ["+card.ID+"]") ||
		!strings.Contains(t1, "in progress") || !strings.Contains(t2, answer) || !strings.Contains(t2, "source.md:99") {
		t.Fatalf("incomplete passive stages: %s", block)
	}
	for _, stage := range []string{t1, t2} {
		if strings.Count(stage, card.Query) != 1 || !strings.Contains(stage, "reader") {
			t.Fatalf("missing verbatim query or agent: %s", stage)
		}
	}
	for _, marker := range []string{"exec-initial", "board-initial", "advisory-initial"} {
		if strings.Count(block, marker) != 1 {
			t.Fatalf("missing or duplicate %s: %s", marker, block)
		}
	}
	return block
}

func checkRouterPending(t *testing.T, c *conv, want string) {
	t.Helper()
	if got, _ := c.passive.render(c.openGen()); got != want {
		t.Fatalf("pending context = %q, want %q", got, want)
	}
}

func requireRouterSteer(t *testing.T, p *queuedMailProc, n int, body string) durableSteer {
	t.Helper()
	if len(p.attempts) != n || !strings.Contains(p.attempts[n-1].Text, body) {
		t.Fatalf("expected steer %d containing %q, got %+v", n, body, p.attempts)
	}
	return p.attempts[n-1]
}

func acceptRouterSteer(c *conv, transport string, s durableSteer) {
	switch transport {
	case "Werk":
		c.handle(Event{TurnID: "turn", durableSteerID: s.ID})
	case "confirmed":
		c.handle(Event{UserTaken: s.Text})
	}
}

func TestPassiveRouterUserDirectSteer(t *testing.T) {
	for _, transport := range []string{"Werk", "confirmed", "plain"} {
		t.Run(transport, func(t *testing.T) {
			c, p := newBoardSteerLead(t, transport)
			block := stageRouterSteerInput(t, c)
			if len(p.attempts) != 0 || p.prompt != "" || len(c.inboxC) != 0 {
				t.Fatal("staging alone interrupted the busy lead")
			}
			p.onSteer = func(int) error {
				checkRouterPending(t, c, block)
				return nil
			}
			queueBoardSteer(t, c, "direct follow-up")
			s := requireRouterSteer(t, p, 1, "direct follow-up")
			if !strings.HasPrefix(s.Text, block+"\n\n<ws:user") || strings.Count(s.Text, "<ws-router>") != 1 ||
				!strings.Contains(s.Text, c.boardDirective()) {
				t.Fatalf("expected all context once before user text: %s", s.Text)
			}
			switch transport {
			case "Werk":
				c.handle(Event{TurnID: "turn", durableSteerID: "wrong-id"})
				checkRouterPending(t, c, block)
				acceptRouterSteer(c, transport, s)
			case "confirmed":
				c.handle(Event{SteerAnswer: &SteerAnswer{Text: s.Text}})
				c.handle(Event{UserTaken: "direct follow-up"})
				c.handle(Event{UserTaken: s.Text, userTakenID: codexSteerID(codexshard.PreMaskID("another steer"))})
				tag := codexSteerID(codexshard.PreMaskID(s.Text))
				c.handle(Event{Replay: true, UserTaken: s.Text, userTakenID: tag})
				checkRouterPending(t, c, block)
				c.handle(Event{UserTaken: "masked echo", userTakenID: tag})
			}
			checkRouterPending(t, c, "")
			if next := c.turnInput("next turn", false); strings.Contains(next, "<ws-router>") || strings.Contains(next, "-initial") {
				t.Fatalf("accepted steer repeated on next turn: %s", next)
			}
		})
	}
}

// A classifier-selected steer is committed by the caller through
// StagedMessage.CommitLead(steer=true) after SteerAtCommit agreed. It is a
// user-originated direct steer, so passive context flushes ahead of the
// user text and the steer acknowledgement settles it.
func TestPassiveRouterClassifierSelectedSteer(t *testing.T) {
	for _, transport := range []string{"Werk", "confirmed"} {
		t.Run(transport, func(t *testing.T) {
			c, p := newBoardSteerLead(t, transport)
			stageRouterSteerInput(t, c)
			entry := wsinbox.Entry{User: true, Operator: true, Parts: []string{"use the other parser"}}
			entry.Routing = &wsinbox.RouterInput{Text: "use the other parser"}
			staged, err := wsinbox.StageMessage(entry, c.r.opts.Now(), false)
			if err != nil {
				t.Fatal(err)
			}
			if _, routed, err := staged.CommitLead(c.inbox, true); err != nil || routed {
				t.Fatalf("CommitLead routed=%t err=%v", routed, err)
			}
			c.steer()
			s := requireRouterSteer(t, p, 1, "use the other parser")
			// The board advisory belongs to whiteboard-first sends; every
			// other passive channel rides ahead of the user text exactly once.
			flushed := []string{"<ws-router>", "exec-initial", "board-initial", "found path/to/file.go:31"}
			head, _, ok := strings.Cut(s.Text, "<ws:user")
			for _, marker := range flushed {
				if !ok || strings.Count(head, marker) != 1 || strings.Count(s.Text, marker) != 1 {
					t.Fatalf("expected %q once before user text: %s", marker, s.Text)
				}
			}
			if pending, _ := c.passive.render(c.openGen()); !strings.Contains(pending, "<ws-router>") {
				t.Fatalf("router context settled before the steer was acknowledged: %s", pending)
			}
			acceptRouterSteer(c, transport, s)
			pending, _ := c.passive.render(c.openGen())
			for _, marker := range flushed {
				if strings.Contains(pending, marker) {
					t.Fatalf("acknowledged steer left %q pending: %s", marker, pending)
				}
			}
		})
	}
}

func TestPassiveRouterT1AcceptanceAcrossCompletion(t *testing.T) {
	for _, timing := range []string{"before T2", "after T2"} {
		t.Run(timing, func(t *testing.T) {
			c, p := newBoardSteerLead(t, "confirmed")
			c.rec.BoardSidecarEnabled, c.rec.WhiteboardOnly = false, false
			card := routerTestCard(1)
			dispatchRouterCard(t, c, card)
			if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{
				Parts: []string{"checking status"}, Steer: true, Operator: true,
			}, c.r.opts.Now()); err != nil {
				t.Fatal(err)
			}
			c.steer()
			s := requireRouterSteer(t, p, 1, "checking status")
			if !strings.Contains(s.Text, "T1 ["+card.ID+"]") || strings.Contains(s.Text, "T2 [") {
				t.Fatalf("expected only T1 on the operator steer: %s", s.Text)
			}
			if timing == "before T2" {
				acceptRouterSteer(c, "confirmed", s)
				checkRouterPending(t, c, "")
			}
			if !c.finishRouter(c.openGen(), card.ID, "done", "late answer", nil) {
				t.Fatal("completion rejected")
			}
			if timing == "after T2" {
				acceptRouterSteer(c, "confirmed", s)
			}
			if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{
				Parts: []string{"ordinary input"}, User: true,
			}, c.r.opts.Now()); err != nil {
				t.Fatal(err)
			}
			c.turn = false
			c.kickInput()
			if strings.Contains(p.prompt, "T1 [") || strings.Count(p.prompt, "T2 ["+card.ID+"]") != 1 ||
				!strings.Contains(p.prompt, "late answer") || !strings.Contains(p.prompt, "ordinary input") {
				t.Fatalf("next accepted turn should carry only T2: %s", p.prompt)
			}
			checkRouterPending(t, c, "")
		})
	}
}

func TestPassiveRouterSteerOverlapAndNewerVersions(t *testing.T) {
	for _, transport := range []string{"Werk", "confirmed", "plain"} {
		t.Run(transport, func(t *testing.T) {
			c, p := newBoardSteerLead(t, transport)
			card := routerTestCard(1)
			dispatchRouterCard(t, c, card)
			stageOtherPassiveInput(c, "first", 1)
			p.onSteer = func(n int) error {
				if n == 1 {
					if !c.finishRouter(c.openGen(), card.ID, "failed", "partial result", nil) {
						t.Fatal("T2 during write rejected")
					}
					stageOtherPassiveInput(c, "second", 2)
				}
				return nil
			}
			queueBoardSteer(t, c, "follow-up one")
			first := requireRouterSteer(t, p, 1, "follow-up one")
			queueBoardSteer(t, c, "follow-up two")
			second := requireRouterSteer(t, p, 2, "follow-up two")
			if !strings.Contains(first.Text, "T1 [") || strings.Contains(first.Text, "T2 [") ||
				strings.Contains(second.Text, "T1 [") || !strings.Contains(second.Text, "T2 [") ||
				!strings.Contains(second.Text, "partial result") {
				t.Fatalf("overlapping steer stages: %q then %q", first.Text, second.Text)
			}
			for _, channel := range []string{"exec-", "board-", "advisory-"} {
				if !strings.Contains(first.Text, channel+"first") || !strings.Contains(second.Text, channel+"second") ||
					strings.Contains(second.Text, channel+"first") {
					t.Fatalf("wrong %s versions: %q then %q", channel, first.Text, second.Text)
				}
			}
			if transport == "plain" {
				checkRouterPending(t, c, "")
				return
			}
			if got := c.turnInput("overlapping turn", false); strings.Contains(got, "<ws-router>") || strings.Contains(got, "-second") {
				t.Fatalf("turn borrowed versions owned by pending steers: %s", got)
			}
			stageOtherPassiveInput(c, "latest", 3)
			acceptRouterSteer(c, transport, second)
			acceptRouterSteer(c, transport, second)
			left, takes := c.passive.render(c.openGen())
			if len(takes) != 4 || !strings.Contains(left, "T1 [") || strings.Contains(left, "T2 [") {
				t.Fatalf("out-of-order receipt affected unrelated versions: %s", left)
			}
			acceptRouterSteer(c, transport, first)
			if next := c.turnInput("later", false); strings.Contains(next, "<ws-router>") || strings.Count(next, "-latest") != 3 {
				t.Fatalf("late receipt consumed newer versions or repeated a stage: %s", next)
			}
		})
	}
}

func TestPassiveRouterSteerRequeue(t *testing.T) {
	for _, tc := range []struct {
		transport, outcome string
	}{
		{"Werk", "turn ended without receipt"},
		{"confirmed", "refusal"},
		{"confirmed", "write failed"},
		{"plain", "write failed"},
	} {
		t.Run(tc.transport+"/"+tc.outcome, func(t *testing.T) {
			c, p := newBoardSteerLead(t, tc.transport)
			block := stageRouterSteerInput(t, c)
			if tc.outcome == "write failed" {
				p.onSteer = func(int) error { return errors.New("write failed") }
			}
			queueBoardSteer(t, c, "retry me")
			s := requireRouterSteer(t, p, 1, "retry me")
			if !strings.HasPrefix(s.Text, block) {
				t.Fatal("missing passive context on attempted steer")
			}
			switch tc.outcome {
			case "turn ended without receipt":
				if err := c.commitDurableTurn(TurnResult{Status: TurnDone}, nil); err != nil {
					t.Fatal(err)
				}
			case "refusal":
				c.handle(Event{SteerAnswer: &SteerAnswer{Text: s.Text, Refusal: "busy"}})
			}
			checkRouterPending(t, c, block)
			q := c.rec.Queued
			if len(q) != 1 || !strings.HasPrefix(q[0].Text, "<ws:user") || !strings.Contains(q[0].Text, "retry me") ||
				strings.Contains(q[0].Text, "<ws-router>") || strings.Contains(q[0].Text, "-initial") {
				t.Fatalf("expected only clean user input on requeue: %+v", q)
			}
			if retry := c.turnInput(q[0].Text, false); !strings.HasPrefix(retry, block+"\n\n"+q[0].Text) {
				t.Fatalf("refused steer kept a reservation: %s", retry)
			}
		})
	}
}

func TestPassiveRouterDurableFailedWriteRetry(t *testing.T) {
	c, p := newBoardSteerLead(t, "Werk")
	block := stageRouterSteerInput(t, c)
	p.onSteer = func(int) error { return errors.New("submit failed") }
	queueBoardSteer(t, c, "durable retry")
	s := requireRouterSteer(t, p, 1, "durable retry")
	checkRouterPending(t, c, block)
	if got := c.turnInput("another send", false); strings.Contains(got, "<ws-router>") || strings.Contains(got, "-initial") {
		t.Fatal("another send took versions still owned by the durable journal")
	}
	c.turn = false
	c.resumeDurableTurn()
	if len(p.replayed) != 1 || p.replayed[0].ID != s.ID || p.replayed[0].Text != s.Text || !strings.HasPrefix(s.Text, block) {
		t.Fatalf("durable retry changed the submission: %+v", p.replayed)
	}
	checkRouterPending(t, c, block)
	// The model receipt cannot retire these versions until the record commits.
	observeQueuedMailWrites(c, func(Record) error { return errors.New("receipt write failed") })
	acceptRouterSteer(c, "Werk", s)
	observeQueuedMailWrites(c, nil)
	checkRouterPending(t, c, block)
	if len(c.rec.DurableSteers) != 1 {
		t.Fatal("failed receipt commit dropped the steer")
	}
	c.acceptDurableSteer(s.ID)
	checkRouterPending(t, c, "")
}

func TestPassiveRouterNonUserSteers(t *testing.T) {
	for _, transport := range []string{"Werk", "confirmed", "plain"} {
		t.Run(transport, func(t *testing.T) {
			c, p := newBoardSteerLead(t, transport)
			block := stageRouterSteerInput(t, c)
			check := func(n int, body string) {
				t.Helper()
				s := requireRouterSteer(t, p, n, body)
				if strings.Contains(s.Text, "<ws-router>") || strings.Contains(s.Text, "-initial") {
					t.Fatalf("non-user steer carried pending context: %s", s.Text)
				}
				acceptRouterSteer(c, transport, s)
				checkRouterPending(t, c, block)
			}
			if !c.steerMail(ClaimedMail{Sender: "child", Text: "child report"}) {
				t.Fatal("mail was not submitted")
			}
			check(1, "child report")
			for i, entry := range []wsinbox.Entry{
				{Steer: true, Parts: []string{"internal nudge"}},
				{Steer: true, Parts: []string{"capability granted"}, SystemNotice: true},
				{Steer: true, Parts: []string{quotaContinuationPrompt(true)}, Operator: true},
			} {
				if _, _, err := wsinbox.Send(c.inbox, entry, c.r.opts.Now()); err != nil {
					t.Fatal(err)
				}
				c.steer()
				check(i+2, entry.Parts[0])
			}
			queueBoardSteer(t, c, "actual user")
			if s := requireRouterSteer(t, p, 5, "actual user"); !strings.HasPrefix(s.Text, block) {
				t.Fatal("non-user steer reserved context needed by the following direct steer")
			}
		})
	}
}
