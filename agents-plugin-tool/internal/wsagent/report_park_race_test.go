package wsagent

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestParkRaceReportDeliver(t *testing.T) {
	for _, point := range []string{"reportChild", "reportParent"} {
		t.Run(point, func(t *testing.T) {
			var calls atomic.Int32
			var parent *conv
			text := "fresh report after parking"
			report := PendingReport{ID: "park-race-ready", Result: TurnResult{Status: TurnDone, Message: text}}
			h, first := siblingParkFixture(t, func(p string, c *conv) {
				if p != point {
					return
				}
				n := calls.Add(1)
				if n != 1 {
					if point == "reportParent" {
						c.do(func() { c.replaying = true })
					}
					return
				}
				if point == "reportChild" {
					// A concurrent claim drains the old pending report before parking.
					// The retry must read the replacement's fresh pending report.
					c.do(func() { c.update(func(r *Record) { r.PendingReports = nil }) })
				}
				waitParkEligible(t, c)
				if !tryParkOnLoop(t, c) {
					t.Fatal("report boundary did not park")
				}
				if point == "reportChild" {
					replacement := c.r.unpark(c.id)
					if replacement == nil {
						t.Fatal("child did not rehydrate")
					}
					replacement.do(func() { replacement.update(func(r *Record) { r.PendingReports = []PendingReport{report} }) })
				}
			})
			parent = first
			id, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "independent work", Tier: "small", Authority: "read-only"})
			proc.reply("done")
			wstestutil.Wait(t, "independent turn settled", func() (bool, string) { r := h.record(id); return r.LastTurn != nil && !r.TurnOpen, "turn open" })
			h.asleep(id)
			child := h.runner.conv(id)
			waitParkEligible(t, child)
			if point == "reportChild" {
				parent.do(func() { parent.replaying = true })
			}
			// Use independent waiting sessions and relate only the record. A normal
			// resident open-child index would correctly prevent parent parking, hiding
			// the lookup-to-do seam this focused fixture needs to exercise.
			child.do(func() {
				child.update(func(r *Record) {
					r.Parent = &ParentRef{Kind: ParentConversation, ReplyID: parent.id}
					r.PendingReports = []PendingReport{{ID: "old-ready", Result: TurnResult{Status: TurnDone, Message: "old report"}}}
					if point == "reportParent" {
						r.PendingReports = []PendingReport{report}
					}
				})
			})
			h.runner.deliver(id)
			if calls.Load() != 2 {
				t.Fatalf("attempts=%d, want 2", calls.Load())
			}
			if r := h.record(id); len(r.PendingReports) != 0 {
				t.Fatalf("pending reports=%+v", r.PendingReports)
			}
			r := h.record(parent.id)
			if strings.Count(strings.Join(r.Reports, "\n"), text) != 1 {
				t.Fatalf("parent reports=%q", r.Reports)
			}
		})
	}
}
