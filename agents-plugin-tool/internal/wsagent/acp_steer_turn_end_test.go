package wsagent

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
