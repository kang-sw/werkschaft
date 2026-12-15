package wsagent

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestParkRaceReportDeliver(t *testing.T) {
	for _, point := range []string{"child", "parent"} {
		t.Run(point, func(t *testing.T) {
			mail := newFakeMail()
			var parent *conv
			var target, sender string
			posts := 0
			replace := func(stale *conv) *conv {
				waitParkEligible(t, stale)
				if !tryParkOnLoop(t, stale) {
					t.Fatal("park refused")
				}
				fresh := stale.r.unpark(stale.id)
				if fresh == nil || fresh == stale {
					t.Fatal("loop was not replaced")
				}
				if stale.do(func() { t.Error("stale loop accepted submission") }) {
					t.Fatal("stale loop accepted work")
				}
				return fresh
			}
			h, _ := agentHarness(t, func(o *Options) {
				o.ParkIdleChildren = true
				o.Now = time.Now
				o.heartbeat = time.Hour
				o.Mail = mail
				o.ChildMail = func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
					if recipient != target {
						return nil
					}
					posts++
					if hold != nil || env.ReplyTo != wsmailbox.ReplyIDPrefix+sender || env.From != "" {
						t.Fatalf("unexpected envelope: %+v", env)
					}
					// Park after preparing the envelope, before mailbox handoff.
					if point == "parent" {
						parent = replace(parent)
						parent.do(func() { parent.replaying = true })
					}
					mail.deliverFrom(parent.record().WSKey, sender, env.Content)
					return nil
				}
			})
			settled := func(prompt string) *conv {
				id, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: prompt, Tier: "small", Authority: "read-only"})
				proc.reply("old report")
				wstestutil.Wait(t, "turn settled", func() (bool, string) { r := h.record(id); return r.LastTurn != nil && !r.TurnOpen, "turn open" })
				h.asleep(id)
				c := h.runner.conv(id)
				waitParkEligible(t, c)
				return c
			}
			parent = settled("parent work")
			child := settled("independent child work")
			target, sender = parent.id, child.id
			// Relate independent sessions only in the record: an open-child
			// index would correctly prevent the parent from parking.
			child.do(func() {
				child.update(func(r *Record) { r.Parent = &ParentRef{Kind: ParentConversation, ReplyID: parent.id} })
			})
			if point == "child" {
				child = replace(child)
				parent.do(func() { parent.replaying = true })
			}
			const text = "fresh mail after parking"
			child.do(func() { child.update(func(r *Record) { r.Label = text }) })
			fresh := child.record()
			if err := h.runner.postChildMail(fresh, *fresh.Parent, fresh.Label); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "replacement claimed mail", func() (bool, string) { return len(h.record(parent.id).Mail) == 1, "mail not claimed" })
			// A second claim is a causal barrier against duplicate delivery.
			if !parent.do(func() { parent.mailChanged() }) {
				t.Fatal("replacement unavailable")
			}
			r := h.record(parent.id)
			if posts != 1 || len(r.Mail) != 1 || r.Mail[0] != "(child) "+text || len(mail.waiting(r.WSKey)) != 0 {
				t.Fatalf("posts=%d mail=%q mailbox=%q", posts, r.Mail, mail.waiting(r.WSKey))
			}
		})
	}
}
