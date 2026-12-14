package wsagent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Hold the runner loop at the exact boundary: the reader has mapped P1's
// completion, but the runner handles an inbox steer before consuming TurnEnd.
func TestAcpSteerRacingTurnEndIsDeliveredOnce(t *testing.T) {
	for _, refused := range []bool{false, true} {
		name := "accepted"
		if refused {
			name = "rejected"
		}
		t.Run(name, func(t *testing.T) {
			h, f := newAgyLeadHarness(t)
			h.startAt("http://127.0.0.1:1")
			id := h.lead(BackendAgy, LeadOptions{}).ID
			f.replyID = id
			h.send(id, "turn one")
			holder := h.holder(id)
			eventually(t, "initial ACP prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
			h.quiesce(id)

			inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))
			text := "steer at the turn-end boundary"
			now := time.Now()
			claim, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{text}, Steer: true, SentAt: now.UnixMilli()}, now)
			if err != nil {
				t.Fatal(err)
			}
			first := agyPromptIDs(h, holder)[0]
			c := h.runner.conv(id)
			var sawEnd, sawSteer bool
			c.do(func() {
				p := c.proc.(*acpProcess)
				end := p.m.mapLine([]byte(`{"jsonrpc":"2.0","id":"`+first+`","result":{"stopReason":"end_turn"}}`), p)
				sawEnd = slices.ContainsFunc(end, func(ev Event) bool { return ev.TurnEnd })
				c.inboxChanged()
				sawSteer = len(c.steered) == 1
				for _, ev := range end {
					c.handle(ev)
				}
			})
			if !sawEnd || !sawSteer {
				t.Fatalf("fixture did not reach turn-end/steer ordering: end=%v steer=%v", sawEnd, sawSteer)
			}
			h.quiesce(id)
			if prompts := agyPromptTexts(h, holder); len(prompts) != 2 || !strings.Contains(prompts[1], text) {
				t.Fatalf("turn end redelivered an outstanding steer: %q", prompts)
			}
			rec := h.record(id)
			if len(rec.Steered) != 1 || len(rec.Queued) != 0 {
				t.Fatalf("outstanding steer was requeued: steered=%+v queued=%+v", rec.Steered, rec.Queued)
			}
			if claims, err := wsinbox.ClaimNames(inbox); err != nil || !slices.Equal(claims, []string{claim}) {
				t.Fatalf("unconfirmed steer claims = %v (%v), want [%s]", claims, err, claim)
			}

			steer := agyPromptIDs(h, holder)[1]
			if refused {
				h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+steer+`","error":{"code":-32603,"message":"waiting for a permission or question answer"}}`)
				eventually(t, "refused boundary steer retried once", func() bool { return len(agyPromptIDs(h, holder)) == 3 })
				h.quiesce(id)
				prompts := agyPromptTexts(h, holder)
				if len(prompts) != 3 || !strings.Contains(prompts[2], text) {
					t.Fatalf("refused steer retry = %q", prompts)
				}
				steer = agyPromptIDs(h, holder)[2]
			}
			// The accepted branch is already idle from the first TurnEnd.
			// Wait for UserTaken to publish the deferred user entry: idle and
			// a runner-loop barrier alone do not order the holder's reader.
			accepted := make(chan struct{}, 1)
			if !refused {
				ringDir := filepath.Clean(wslive.RingDir(wsdashboard.SessionDir(h.dir, id)))
				t.Cleanup(wslive.RegisterRingObserver(func(dir string, added []wslive.RingRecord, _ []string) {
					if filepath.Clean(dir) != ringDir {
						return
					}
					for _, rec := range added {
						if rec.Kind == wslive.RingUser && strings.Contains(rec.Text, text) {
							select {
							case accepted <- struct{}{}:
							default:
							}
						}
					}
				}))
			}
			h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+steer+`","result":{"stopReason":"end_turn"}}`)
			if !refused {
				wstestutil.WaitSignal(t, "boundary steer acceptance", accepted)
			}
			h.idle(id)
			h.quiesce(id)
			wantPrompts := 2
			if refused {
				wantPrompts = 3
			}
			if prompts := agyPromptTexts(h, holder); len(prompts) != wantPrompts {
				t.Fatalf("confirmation duplicated steer: %q", prompts)
			}
			rec = h.record(id)
			if len(rec.Steered) != 0 || len(rec.Queued) != 0 {
				t.Fatalf("unsettled steer after completion: %+v", rec)
			}
			if claims, err := wsinbox.ClaimNames(inbox); err != nil || len(claims) != 0 {
				t.Fatalf("claims after completion = %v (%v)", claims, err)
			}
			if got := ringTexts(h.ring(id), wslive.RingUser); len(got) != 2 || strings.Count(got[1], text) != 1 {
				t.Fatalf("user messages = %q, want one boundary steer", got)
			}
		})
	}
}

// acpCompactionSteerMapper opens prompt p1 and registers compaction steer c1
// on it, as acpProcess.steerCompaction does.
func acpCompactionSteerMapper(t *testing.T) (*acpMapper, *agyRun) {
	t.Helper()
	m := newAgyMapper("s1")
	m.promptSentText("ws-p-e-1", "task")
	if sid, active := m.beginCompactionSteer("ws-p-e-2"); sid != "s1" || !active {
		t.Fatalf("compaction steer not registered: sid=%q active=%v", sid, active)
	}
	return m, &agyRun{m: m, answers: map[string]controlAnswer{}}
}

// acpCompactionReplies returns the compaction steer replies in evs and fails
// on any event that would publish the steer as user input.
func acpCompactionReplies(t *testing.T, evs []Event) []compactSteerReply {
	t.Helper()
	var out []compactSteerReply
	for _, ev := range evs {
		if ev.SteerAnswer != nil || ev.UserTaken != "" {
			t.Fatalf("compaction steer surfaced as user input: %+v", ev)
		}
		if ev.compactSteerReply != nil {
			out = append(out, *ev.compactSteerReply)
		}
	}
	return out
}

func acpPromptEnd(id string) []byte {
	return []byte(`{"jsonrpc":"2.0","id":"` + id + `","result":{"stopReason":"end_turn"}}`)
}

func TestACPCompactionSteerReplyOnOwnSuccess(t *testing.T) {
	t.Parallel()
	m, r := acpCompactionSteerMapper(t)
	evs := m.mapLine(acpPromptEnd("ws-p-e-2"), r)
	if got := acpCompactionReplies(t, evs); len(got) != 1 || got[0] != (compactSteerReply{id: "ws-p-e-2"}) {
		t.Fatalf("own success replies = %+v", got)
	}
	if slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd }) {
		t.Fatal("steer success ended the turn while p1 is outstanding")
	}
	evs = m.mapLine(acpPromptEnd("ws-p-e-1"), r)
	if got := acpCompactionReplies(t, evs); len(got) != 0 {
		t.Fatalf("superseded prompt answered the settled steer again: %+v", got)
	}
	if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd }) {
		t.Fatal("last prompt response did not end the turn")
	}
	if got := acpCompactionReplies(t, m.mapLine(acpPromptEnd("ws-p-e-2"), r)); len(got) != 0 {
		t.Fatalf("late duplicate response replied again: %+v", got)
	}
}

func TestACPCompactionSteerReplyOnRefusal(t *testing.T) {
	t.Parallel()
	m, r := acpCompactionSteerMapper(t)
	evs := m.mapLine([]byte(acpFailureLine("ws-p-e-2", -32603, "waiting for a permission or question answer")), r)
	want := compactSteerReply{id: "ws-p-e-2", refusal: "waiting for a permission or question answer"}
	if got := acpCompactionReplies(t, evs); len(got) != 1 || got[0] != want {
		t.Fatalf("refusal replies = %+v", got)
	}
	evs = m.mapLine(acpPromptEnd("ws-p-e-1"), r)
	if got := acpCompactionReplies(t, evs); len(got) != 0 {
		t.Fatalf("refused steer was later accepted: %+v", got)
	}
	if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd }) {
		t.Fatal("p1 response did not end the turn after the refused steer")
	}
}

func TestACPCompactionSteerReplyOnTakeover(t *testing.T) {
	t.Parallel()
	m, r := acpCompactionSteerMapper(t)
	evs := m.mapLine(acpPromptEnd("ws-p-e-1"), r)
	if got := acpCompactionReplies(t, evs); len(got) != 1 || got[0] != (compactSteerReply{id: "ws-p-e-2"}) {
		t.Fatalf("takeover replies = %+v", got)
	}
	if slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd }) {
		t.Fatal("superseded prompt ended the turn the steer took over")
	}
	evs = m.mapLine(acpPromptEnd("ws-p-e-2"), r)
	if got := acpCompactionReplies(t, evs); len(got) != 0 {
		t.Fatalf("steer's own end_turn replied again: %+v", got)
	}
	if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd }) {
		t.Fatal("steer's end_turn did not end the turn")
	}
}

func TestACPCompactionSteerUnansweredAtTurnEndRepliesOnce(t *testing.T) {
	t.Parallel()
	m, r := acpCompactionSteerMapper(t)
	// A dead session ends the turn with the steer still unanswered.
	evs := m.mapLine([]byte(acpFailureLine("ws-p-e-1", -32602, "Session not found: s1")), r)
	got := acpCompactionReplies(t, evs)
	if len(got) != 1 || got[0].id != "ws-p-e-2" || got[0].refusal == "" {
		t.Fatalf("turn-end replies = %+v", got)
	}
	if i := slices.IndexFunc(evs, func(ev Event) bool { return ev.compactSteerReply != nil }); i != len(evs)-2 || evs[len(evs)-1].Fatal == nil {
		t.Fatalf("reply not ahead of the turn's terminal event: %+v", evs)
	}
	if got := acpCompactionReplies(t, m.mapLine(acpPromptEnd("ws-p-e-2"), r)); len(got) != 0 {
		t.Fatalf("late response after turn end replied again: %+v", got)
	}
}

func TestACPCompactionSteerUnansweredAtSessionResetRepliesOnce(t *testing.T) {
	t.Parallel()
	m, r := acpCompactionSteerMapper(t)
	evs := m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-new-e-3","result":{"sessionId":"s2"}}`), r)
	got := acpCompactionReplies(t, evs)
	if len(got) != 1 || got[0].id != "ws-p-e-2" || got[0].refusal == "" {
		t.Fatalf("session reset replies = %+v", got)
	}
	if got := acpCompactionReplies(t, m.mapLine(acpPromptEnd("ws-p-e-2"), r)); len(got) != 0 {
		t.Fatalf("late response after session reset replied again: %+v", got)
	}
}

func TestACPCompactionSteerWriteFailureHasNoReply(t *testing.T) {
	t.Parallel()
	m, r := acpCompactionSteerMapper(t)
	m.promptDropped("ws-p-e-2")
	evs := m.mapLine(acpPromptEnd("ws-p-e-1"), r)
	if got := acpCompactionReplies(t, evs); len(got) != 0 {
		t.Fatalf("dropped steer replied: %+v", got)
	}
	if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd }) {
		t.Fatal("p1 response did not end the turn after the dropped steer")
	}
}

// An ACP lead's hard compaction steer is audited and logged as sent, then
// exactly once as accepted or refused, and never published as user input.
func TestACPCompactionSteerAuditsSentAndOneReply(t *testing.T) {
	for _, refused := range []bool{false, true} {
		name := "accepted"
		if refused {
			name = "refused"
		}
		t.Run(name, func(t *testing.T) {
			h, f := newAgyLeadHarness(t)
			var mu sync.Mutex
			var audits []string
			h.opts.AuditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
				if ev.Kind == wsaudit.KindSystem && strings.HasPrefix(ev.Subkind, "compaction_steer_") || ev.Subkind == "test_barrier" {
					mu.Lock()
					audits = append(audits, ev.Subkind)
					mu.Unlock()
				}
				return nil
			})
			h.startAt("http://127.0.0.1:1")
			id := h.lead(BackendAgy, LeadOptions{}).ID
			f.replyID = id
			h.send(id, "turn one")
			holder := h.holder(id)
			eventually(t, "initial ACP prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
			h.quiesce(id)
			c := h.runner.conv(id)
			c.do(func() {
				c.compactHard = wsconfig.Threshold{Tokens: 250_000}
				used := int64(265_000)
				c.handle(Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &used, Window: 1_000_000}}})
			})
			eventually(t, "compaction steer prompt", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
			prompts := agyPromptIDs(h, holder)
			first, steer := prompts[0], prompts[1]
			// Only the steer's audit trail is under test: lift the hard point
			// and the advisory so the turn end stages neither a rotation nor a
			// settle-time nudge turn that would keep the lead from idling.
			c.do(func() {
				c.compactHard, c.compactAdvisory, c.compactAdvisoryEnabled = wsconfig.Threshold{}, wsconfig.Threshold{}, false
			})
			if refused {
				h.holders.out(holder, acpFailureLine(steer, -32603, "waiting for a permission or question answer"))
				h.holders.out(holder, string(acpPromptEnd(first)))
			} else {
				h.holders.out(holder, string(acpPromptEnd(first)))
				h.holders.out(holder, string(acpPromptEnd(steer)))
			}
			h.idle(id)
			h.quiesce(id)
			// Capture is ordered: a later synthetic event proves every
			// earlier one reached the sink.
			c.do(func() { c.recordSystemAudit("test_barrier", nil) })
			wstestutil.Wait(t, "audit barrier", func() (bool, string) {
				mu.Lock()
				defer mu.Unlock()
				return slices.Contains(audits, "test_barrier"), strings.Join(audits, ",")
			})
			want := []string{"compaction_steer_sent", "compaction_steer_accepted", "test_barrier"}
			wantLog := "the harness accepted compaction guidance"
			if refused {
				want[1] = "compaction_steer_refused"
				wantLog = "the harness refused compaction guidance: waiting for a permission"
			}
			mu.Lock()
			got := slices.Clone(audits)
			mu.Unlock()
			if !slices.Equal(got, want) {
				t.Fatalf("compaction steer audits = %q, want %q", got, want)
			}
			log := h.log.String()
			if strings.Count(log, "compaction guidance steer sent") != 1 || strings.Count(log, wantLog) != 1 ||
				strings.Count(log, "the harness accepted compaction guidance")+strings.Count(log, "the harness refused compaction guidance") != 1 {
				t.Fatalf("compaction steer log lines:\n%s", log)
			}
			if users := ringTexts(h.ring(id), wslive.RingUser); len(users) != 1 || !strings.Contains(users[0], "turn one") {
				t.Fatalf("compaction steer published user messages: %q", users)
			}
			if rec := h.record(id); rec.SteerAnswers != 0 {
				t.Fatalf("compaction steer recorded steer answers: %+v", rec.SteerAnswers)
			}
		})
	}
}

func acpMessageChunk(sessionID, text string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/update",
		"params": map[string]any{
			"sessionId": sessionID,
			"update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content": map[string]any{
					"type": "text",
					"text": text,
				},
			},
		},
	})
	return raw
}

func TestACPSteerTakeoverFlushesReply(t *testing.T) {
	t.Parallel()

	t.Run("compaction steer flushes superseded reply before takeover reply", func(t *testing.T) {
		t.Parallel()
		m, r := acpCompactionSteerMapper(t)
		m.now = func() int64 { return 1000 }

		const firstText = "...were not read in full."
		const secondText = "The read-only audit of all 20 listed files is already complete."

		m.mapLine(acpMessageChunk("s1", firstText), r)

		takeoverEvs := m.mapLine(acpPromptEnd("ws-p-e-1"), r)
		if slices.ContainsFunc(takeoverEvs, func(ev Event) bool { return ev.TurnEnd }) {
			t.Fatalf("superseded prompt ended turn on takeover: %+v", takeoverEvs)
		}
		if got := finalReplies(takeoverEvs); !slices.Equal(got, []string{firstText}) {
			t.Fatalf("takeover final replies = %q, want [%q]", got, firstText)
		}
		replyIdx := slices.IndexFunc(takeoverEvs, func(ev Event) bool {
			return ev.Live != nil && ev.Live.Kind == wslive.KindReply && ev.Live.Final
		})
		compactIdx := slices.IndexFunc(takeoverEvs, func(ev Event) bool {
			return ev.compactSteerReply != nil
		})
		if replyIdx < 0 || compactIdx < 0 || replyIdx >= compactIdx {
			t.Fatalf("expected Final KindReply before compactSteerReply, got replyIdx=%d compactIdx=%d in %+v", replyIdx, compactIdx, takeoverEvs)
		}
		if got := acpCompactionReplies(t, takeoverEvs); len(got) != 1 || got[0] != (compactSteerReply{id: "ws-p-e-2"}) {
			t.Fatalf("compaction steer replies = %+v", got)
		}

		// flushReply also resets m.replyAt so the takeover prompt's first chunk
		// streams immediately instead of being throttled by the old prompt.
		streamEvs := m.mapLine(acpMessageChunk("s1", secondText), r)
		if !slices.ContainsFunc(streamEvs, func(ev Event) bool {
			return ev.Live != nil && ev.Live.Kind == wslive.KindReply && !ev.Live.Final && ev.Live.Text == secondText
		}) {
			t.Fatalf("takeover partial reply missing or concatenated: %+v", streamEvs)
		}

		endEvs := m.mapLine(acpPromptEnd("ws-p-e-2"), r)
		if got := finalReplies(endEvs); !slices.Equal(got, []string{secondText}) {
			t.Fatalf("takeover end final replies = %q, want [%q]", got, secondText)
		}
		if !slices.ContainsFunc(endEvs, func(ev Event) bool { return ev.TurnEnd }) {
			t.Fatalf("takeover prompt end did not end turn: %+v", endEvs)
		}

		var c conv
		for _, ev := range append(slices.Clone(takeoverEvs), endEvs...) {
			if ev.Live != nil && ev.Live.Kind == wslive.KindReply && ev.Live.Final {
				c.accumulateFinalReply(ev.Live.Text)
			}
		}
		wantAccumulated := firstText + "\n\n" + secondText
		if c.reply != wantAccumulated {
			t.Fatalf("accumulated reply = %q, want %q", c.reply, wantAccumulated)
		}
	})

	t.Run("prompt steer flushes superseded reply before steer events and takeover reply", func(t *testing.T) {
		t.Parallel()
		m := newAgyMapper("s1")
		m.now = func() int64 { return 1000 }
		r := &agyRun{m: m, answers: map[string]controlAnswer{}}
		m.promptSentText("ws-p-e-1", "initial task")
		m.mapLine(acpMessageChunk("s1", "Part one."), r)
		m.promptSentSteer("ws-p-e-2", "follow up steer")

		takeoverEvs := m.mapLine(acpPromptEnd("ws-p-e-1"), r)
		if slices.ContainsFunc(takeoverEvs, func(ev Event) bool { return ev.TurnEnd }) {
			t.Fatalf("superseded prompt ended turn on prompt steer takeover: %+v", takeoverEvs)
		}
		if got := finalReplies(takeoverEvs); !slices.Equal(got, []string{"Part one."}) {
			t.Fatalf("takeover final replies = %q, want [Part one.]", got)
		}
		replyIdx := slices.IndexFunc(takeoverEvs, func(ev Event) bool {
			return ev.Live != nil && ev.Live.Kind == wslive.KindReply && ev.Live.Final
		})
		answerIdx := slices.IndexFunc(takeoverEvs, func(ev Event) bool {
			return ev.SteerAnswer != nil && ev.SteerAnswer.Text == "follow up steer"
		})
		takenIdx := slices.IndexFunc(takeoverEvs, func(ev Event) bool {
			return ev.UserTaken == "follow up steer"
		})
		if replyIdx < 0 || answerIdx < 0 || takenIdx < 0 || !(replyIdx < answerIdx && answerIdx < takenIdx) {
			t.Fatalf("expected Final KindReply -> SteerAnswer -> UserTaken order, got reply=%d answer=%d taken=%d in %+v", replyIdx, answerIdx, takenIdx, takeoverEvs)
		}

		m.mapLine(acpMessageChunk("s1", "Part two."), r)
		endEvs := m.mapLine(acpPromptEnd("ws-p-e-2"), r)
		if got := finalReplies(endEvs); !slices.Equal(got, []string{"Part two."}) {
			t.Fatalf("takeover end final replies = %q, want [Part two.]", got)
		}

		var c conv
		for _, ev := range append(slices.Clone(takeoverEvs), endEvs...) {
			if ev.Live != nil && ev.Live.Kind == wslive.KindReply && ev.Live.Final {
				c.accumulateFinalReply(ev.Live.Text)
			}
		}
		if c.reply != "Part one.\n\nPart two." {
			t.Fatalf("accumulated reply = %q, want %q", c.reply, "Part one.\n\nPart two.")
		}
	})

	t.Run("empty or whitespace reply on takeover emits no spurious reply event", func(t *testing.T) {
		t.Parallel()

		t.Run("empty compaction steer takeover", func(t *testing.T) {
			t.Parallel()
			m, r := acpCompactionSteerMapper(t)
			evs := m.mapLine(acpPromptEnd("ws-p-e-1"), r)
			if slices.ContainsFunc(evs, func(ev Event) bool {
				return ev.Live != nil && ev.Live.Kind == wslive.KindReply
			}) {
				t.Fatalf("empty reply produced spurious KindReply event: %+v", evs)
			}
			if got := acpCompactionReplies(t, evs); len(got) != 1 || got[0] != (compactSteerReply{id: "ws-p-e-2"}) {
				t.Fatalf("compaction steer replies = %+v", got)
			}
		})

		t.Run("whitespace prompt steer takeover", func(t *testing.T) {
			t.Parallel()
			m := newAgyMapper("s1")
			r := &agyRun{m: m, answers: map[string]controlAnswer{}}
			m.promptSentText("ws-p-e-1", "initial task")
			m.mapLine(acpMessageChunk("s1", "  \n\t "), r)
			m.promptSentSteer("ws-p-e-2", "follow up")

			evs := m.mapLine(acpPromptEnd("ws-p-e-1"), r)
			if slices.ContainsFunc(evs, func(ev Event) bool {
				return ev.Live != nil && ev.Live.Kind == wslive.KindReply
			}) {
				t.Fatalf("whitespace-only reply produced spurious KindReply event: %+v", evs)
			}
			if !slices.ContainsFunc(evs, func(ev Event) bool {
				return ev.SteerAnswer != nil && ev.SteerAnswer.Text == "follow up"
			}) || !slices.ContainsFunc(evs, func(ev Event) bool {
				return ev.UserTaken == "follow up"
			}) {
				t.Fatalf("missing steer acknowledgement on empty reply takeover: %+v", evs)
			}
		})
	})
}
