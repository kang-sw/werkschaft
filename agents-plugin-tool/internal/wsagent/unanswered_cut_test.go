package wsagent

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func unansweredHandle(c *conv, events []Event) {
	for _, ev := range events {
		c.handle(ev)
	}
}

// Drive the actual owned interrupt, then hold the idle kick so the store
// exposes settlement before any rotation or new turn can consume it.
func unansweredInterrupt(t *testing.T, c *conv) {
	t.Helper()
	c.compactPending = &compactRequest{selfQueued: true, resume: true, triggerPath: "manual"}
	c.caps = &Capabilities{Items: map[CapabilityItem]Capability{ItemInterrupt: {Grade: GradeNative}}}
	var clock compactBoundaryClock
	emit := cutMappedTools(c.rec.Backend)
	clock.observe(emit(true, "compact"), false)
	boundary := cutMappedBoundary(t, &clock, emit(false, "compact"))
	if c.rec.DurableTurn != nil {
		boundary.boundaryGate = &compactBoundaryGate{done: make(chan struct{})}
	}
	c.handle(boundary)
	if c.compactCut.issued != c.compactPending || c.compactCut.issued == nil || boundary.boundaryGate != nil && !boundary.boundaryGate.cut {
		t.Fatalf("no owned cut: %+v", c.compactCut)
	}
	c.migrationHold.Store(true)
}

func unansweredFrozen(t *testing.T, c *conv, want []unansweredInput) Record {
	t.Helper()
	rec := queuedMailSnapshot(t, c)
	got := unansweredEntries(t, rec, len(want), 0)
	if !rec.matchesUnanswered() || rec.UnansweredInputs.Stage != compactStageQueued ||
		!reflect.DeepEqual(got, want) || c.turn {
		t.Fatalf("frozen journal=%+v, pending=%+v, running=%t, want %+v", rec.UnansweredInputs, rec.PendingCompaction, c.turn, want)
	}
	return rec
}

func TestUnansweredACPSupersession(t *testing.T) {
	c, p := unansweredConv(t, "lead", BackendAgy)
	m := newAgyMapper("sid-1")
	t.Cleanup(m.stopWakeTimer)
	m.promptSentText("ws-p-e-1", "task")
	mapLine := func(line []byte) { unansweredHandle(c, m.mapLine(line, nopReplies{})) }
	mapLine(agyChunkLine("pre-steer output"))
	src := unansweredSend(t, c, "question")
	c.steer()
	user := requireRouterSteer(t, p, 1, "question")
	m.promptSentSteer("ws-p-e-2", user.Text)
	unansweredEntries(t, queuedMailSnapshot(t, c), 0, 1)
	mapLine(acpPromptEnd("ws-p-e-1"))
	unansweredClaims(t, c)
	first := unansweredEntries(t, queuedMailSnapshot(t, c), 1, 0)[0]
	unansweredInbox(t, first, src, true)

	// Two indistinguishable mail payloads. Only the first takeover is
	// acknowledged before the cut. Keep the last inbox claim pending.
	for i := 0; i < 2; i++ {
		if !c.steerMail(ClaimedMail{Text: "same mail"}) {
			t.Fatal("mail submission failed")
		}
		s := requireRouterSteer(t, p, i+2, "same mail")
		m.promptSentSteer(fmt.Sprintf("ws-p-e-%d", i+3), s.Text)
	}
	if p.attempts[1].Text != p.attempts[2].Text {
		t.Fatal("expected identical mail steers")
	}
	staged := unansweredEntries(t, queuedMailSnapshot(t, c), 1, 2)
	mapLine(acpPromptEnd("ws-p-e-2"))
	mapLine(agyThoughtLine("thinking"))
	mapLine(agyChunkLine("no prompt identity"))
	mapLine(agyToolCallLine("read", "in_progress"))
	if c.reply != "pre-steer output\n\nno prompt identity" {
		t.Fatalf("missing mapped final blocks %q", c.reply)
	}
	pending := unansweredSend(t, c, "question")
	c.steer()
	entries := unansweredEntries(t, queuedMailSnapshot(t, c), 2, 2)
	if entries[0].ID != first.ID || entries[1].ID != staged[1].ID || entries[2].ID != staged[2].ID || entries[1].Mail != "same mail" {
		t.Fatalf("wrong accepted mail identity: %+v", entries)
	}
	unansweredInbox(t, entries[3], pending, true)
	unansweredInterrupt(t, c)
	issued := queuedMailSnapshot(t, c).UnansweredInputs
	if issued == nil || issued.IssuedFor == "" || issued.RequestID != "" {
		t.Fatalf("interrupt prematurely froze %+v", issued)
	}
	late := unansweredSend(t, c, "after interrupt")
	c.steer()
	c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
	rec := unansweredFrozen(t, c, entries[:2])
	if len(rec.Steered) != 2 || rec.Steered[0].Seq != entries[2].Seq || rec.Steered[1].Seq != entries[3].Seq {
		t.Fatalf("lost pending suffix: %+v", rec.Steered)
	}
	unansweredClaims(t, c, pending.Name)
	if held, err := wsinbox.Held(c.inbox); err != nil || len(held) != 1 || held[0].Name != late.Name {
		t.Fatalf("later arrival = %+v, %v", held, err)
	}
}

func TestUnansweredRPCReceipt(t *testing.T) {
	for _, backend := range []string{BackendCodex, BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			c, p := unansweredConv(t, "worker", backend)
			src := unansweredSend(t, c, "question")
			c.steer()
			user := requireRouterSteer(t, p, 1, "question")
			if n := c.steerMailBatch([]ClaimedMail{{Text: "same"}, {Text: "same"}}, nil); n != 2 {
				t.Fatalf("sent %d mails", n)
			}
			staged := unansweredEntries(t, queuedMailSnapshot(t, c), 0, 3)
			var ack, echo, second, delta, final []Event
			switch backend {
			case BackendCodex:
				m := newCodexMapper("s")
				m.worker = true
				startCodexSteerIdentityTurn(t, m, "s", "turn")
				ack = m.mapLine([]byte(`{"id":"wsc/control/e/1","result":{}}`), nopReplies{})
				echo = m.mapLine([]byte(codexSteerIdentityItemLine("s", "turn", "u", user.Text, nil)), nopReplies{})
				second = m.mapLine([]byte(`{"id":"wsc/control/e/2","result":{}}`), nopReplies{})
				delta = m.mapLine([]byte(`{"method":"item/agentMessage/delta","params":{"threadId":"s","turnId":"turn","itemId":"a","delta":"stream"}}`), nopReplies{})
				final = m.mapLine([]byte(`{"method":"item/completed","params":{"threadId":"s","turnId":"turn","item":{"type":"agentMessage","id":"a","text":"streamed"}}}`), nopReplies{})
			case BackendPiRPC:
				m := newPiRPCMapper("s", "", true)
				ack = m.mapLine([]byte(`{"type":"response","command":"steer","id":"wspi/workerSteer/e/1","success":true}`), nopReplies{})
				echo = m.mapLine([]byte(fmt.Sprintf(`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":%q}]}}`, user.Text)), nopReplies{})
				second = m.mapLine([]byte(`{"type":"response","command":"steer","id":"wspi/workerSteer/e/2","success":true}`), nopReplies{})
				delta = m.mapLine([]byte(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"stream"}}`), nopReplies{})
				final = m.mapLine([]byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"streamed"}]}}`), nopReplies{})
			}
			unansweredHandle(c, ack)
			rec := queuedMailSnapshot(t, c)
			unansweredEntries(t, rec, 1, 2)
			if len(rec.Steered) != 3 || rec.TurnMark != 6 {
				t.Fatalf("RPC ack retired ordinary queue %+v, mark %d", rec.Steered, rec.TurnMark)
			}
			unansweredClaims(t, c, src.Name)
			unansweredHandle(c, echo)
			unansweredClaims(t, c)
			unansweredHandle(c, second)
			unansweredHandle(c, delta)
			unansweredHandle(c, final)
			if !slices.ContainsFunc(delta, func(ev Event) bool { return ev.Live != nil && ev.Live.Kind == wslive.KindReply && !ev.Live.Final }) || c.reply != "streamed" {
				t.Fatalf("missing mapped responses: %+v, reply %q", delta, c.reply)
			}
			rec = queuedMailSnapshot(t, c)
			entries := unansweredEntries(t, rec, 2, 1)
			if len(rec.Steered) != 2 || rec.TurnMark != 7 || entries[0].ID != staged[0].ID || entries[1].ID != staged[1].ID || entries[2].ID != staged[2].ID {
				t.Fatalf("echo or reply consumed wrong input: %+v, steered=%+v mark=%d", entries, rec.Steered, rec.TurnMark)
			}
			unansweredInterrupt(t, c)
			end := Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
			if backend == BackendPiRPC {
				end.TurnError = "Request aborted"
			}
			c.handle(end)
			rec = unansweredFrozen(t, c, entries[:2])
			if len(rec.Steered) != 1 || rec.Steered[0].Seq != staged[2].Seq || rec.LastTurn != nil {
				t.Fatalf("wrong remaining steer or terminal checkpoint: %+v, %+v", rec.Steered, rec.LastTurn)
			}
		})
	}
}

func TestUnansweredWerkResponse(t *testing.T) {
	for _, role := range []string{"lead", "worker"} {
		t.Run(role, func(t *testing.T) {
			c, p := unansweredConv(t, role, BackendWerk)
			m := newWerkMapper("werk-session")
			feed := func(line werk.Line) { unansweredHandle(c, m.mapEvent(line)) }
			turn := c.rec.DurableTurn.ID
			feed(werk.Line{T: werk.LineTurnStart, Turn: 4, TurnID: turn})
			if n := c.steerMailBatch([]ClaimedMail{{Text: "same"}, {Text: "same"}}, nil); n != 2 {
				t.Fatalf("sent %d mails", n)
			}
			a, b := p.attempts[0], p.attempts[1]
			feed(werk.Line{T: werk.LineUserTaken, TurnID: "other", ID: b.ID})
			unansweredEntries(t, queuedMailSnapshot(t, c), 0, 2)
			// A resumed Werk turn repeats committed IDs, then restores its
			// transcript message as final without a Response or replay flag.
			feed(werk.Line{T: werk.LineUserTaken, TurnID: turn, ID: a.ID})
			feed(werk.Line{T: werk.LineReply, Turn: 4, Item: "old", Text: "restored", Final: true})
			feed(werk.Line{T: werk.LineReply, Turn: 3, Response: "other", Item: "older", Text: "different turn", Final: true})
			feed(werk.Line{T: werk.LineReply, Turn: 4, Response: "fresh", Item: "m", Text: "partial"})
			rec := queuedMailSnapshot(t, c)
			before := unansweredEntries(t, rec, 1, 1)
			if c.reply != "restored\n\ndifferent turn" || before[0].ID != a.ID || before[1].ID != b.ID {
				t.Fatalf("noncausal reply changed ownership: reply=%q entries=%+v", c.reply, before)
			}
			fresh := m.mapEvent(werk.Line{T: werk.LineReply, Turn: 4, Response: "fresh", Item: "m", Text: "answer", Final: true})
			if len(fresh) != 1 || fresh[0].TurnID != turn || !slices.Equal(fresh[0].answeredSteers, []string{a.ID}) {
				t.Fatalf("wrong causal evidence %+v", fresh)
			}
			unansweredHandle(c, fresh)
			if got := unansweredEntries(t, queuedMailSnapshot(t, c), 0, 1)[0]; got.ID != b.ID {
				t.Fatalf("lost later steer %+v", got)
			}
			feed(werk.Line{T: werk.LineUserTaken, TurnID: turn, ID: b.ID, Text: b.Text})
			src := unansweredSend(t, c, "later")
			c.steer()
			entries := unansweredEntries(t, queuedMailSnapshot(t, c), 1, 1)
			unansweredInbox(t, entries[1], src, role == "lead")
			unansweredInterrupt(t, c)
			feed(werk.Line{T: werk.LineTurnEnd, Turn: 4, TurnID: turn, Reason: werk.ReasonAborted})
			rec = unansweredFrozen(t, c, entries[:1])
			if rec.DurableTurn != nil || len(rec.DurableSteers) != 0 || !slices.Equal(rec.Reports, []string{src.Entry.Text()}) ||
				rec.UnansweredInputs.TurnID != turn || rec.UnansweredInputs.Entries[0].ID != b.ID {
				t.Fatalf("wrong durable cut: %+v, fallback=%q", rec.UnansweredInputs, rec.Reports)
			}
		})
	}
}

func TestUnansweredTerminal(t *testing.T) {
	for _, role := range []string{"lead", "worker"} {
		for _, outcome := range []string{"normal", "abort", "failed cut"} {
			t.Run(role+"/"+outcome, func(t *testing.T) {
				c, p := unansweredConv(t, role, BackendClaude)
				src := unansweredSend(t, c, "follow up")
				c.steer()
				user := requireRouterSteer(t, p, 1, "follow up")
				spec := leadSpec()
				if !c.rec.Lead {
					spec = fixtureWorkerSpec(t)
				}
				m := newClaudeMapper(spec)
				unansweredHandle(c, m.mapLine([]byte(jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": user.Text}})), nopReplies{}))
				unansweredHandle(c, m.mapLine([]byte(replyLine("message", "uncorrelated")), nopReplies{}))
				if c.reply != "uncorrelated" {
					t.Fatalf("missing mapped final reply: %q", c.reply)
				}
				unansweredInbox(t, unansweredEntries(t, queuedMailSnapshot(t, c), 1, 0)[0], src, c.rec.Lead)
				end := Event{TurnEnd: true}
				switch outcome {
				case "abort":
					end.TurnReason = wslive.TurnAborted
				case "failed cut":
					unansweredInterrupt(t, c)
					end.TurnReason, end.TurnError = wslive.TurnAborted, "provider disconnected"
				}
				c.handle(end)
				rec := queuedMailSnapshot(t, c)
				unansweredEntries(t, rec, 0, 0)
				if c.turn || len(rec.Queued)+len(rec.Reports)+len(rec.Steered) != 0 {
					t.Fatalf("unexpected replay: queued=%+v reports=%q steers=%+v", rec.Queued, rec.Reports, rec.Steered)
				}
			})
		}
	}
}

func TestUnansweredLeadFIFO(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			c, p := unansweredConv(t, "lead", backend)
			a := unansweredSend(t, c, "repeat")
			c.steer()
			if !c.steerMail(ClaimedMail{Text: "same"}) {
				t.Fatal("first mail refused")
			}
			b := unansweredSend(t, c, "repeat")
			c.steer()
			if !c.steerMail(ClaimedMail{Text: "same"}) {
				t.Fatal("second mail refused")
			}
			if len(p.attempts) != 4 {
				t.Fatalf("submissions=%+v", p.attempts)
			}
			entries := unansweredEntries(t, queuedMailSnapshot(t, c), 4, 0)
			unansweredInbox(t, entries[0], a, true)
			unansweredInbox(t, entries[2], b, true)
			if entries[1].Mail != "same" || entries[3].Mail != "same" || a.ID() == b.ID() {
				t.Fatalf("wrong acceptance order %+v", entries)
			}
			var echo, final []Event
			switch backend {
			case BackendCodex:
				m := newCodexMapper("s")
				startCodexSteerIdentityTurn(t, m, "s", "turn")
				echo = m.mapLine([]byte(codexSteerIdentityItemLine("s", "turn", "u", p.attempts[0].Text, nil)), nopReplies{})
				final = m.mapLine([]byte(`{"method":"item/completed","params":{"threadId":"s","turnId":"turn","item":{"type":"agentMessage","id":"a","text":"reply"}}}`), nopReplies{})
			case BackendPiRPC:
				m := newPiRPCMapper("s", "", false)
				echo = m.mapLine([]byte(fmt.Sprintf(`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":%q}]}}`, p.attempts[0].Text)), nopReplies{})
				final = m.mapLine([]byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"reply"}]}}`), nopReplies{})
			case BackendClaude:
				final = newClaudeMapper(leadSpec()).mapLine([]byte(replyLine("m", "reply")), nopReplies{})
			}
			unansweredHandle(c, echo)
			unansweredHandle(c, final)
			if len(echo) != 0 || c.reply != "reply" {
				t.Fatalf("lead echo=%+v reply=%q", echo, c.reply)
			}
			unansweredInterrupt(t, c)
			c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
			unansweredFrozen(t, c, entries)
			unansweredClaims(t, c)
		})
	}
}
