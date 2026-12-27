package wsagent

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

const routerRosterLimit = 4

type routerAgent struct {
	ID       string `json:"agent_id"`
	Topic    string `json:"topic_summary"`
	Query    string `json:"last_query"`
	ActiveAt int64  `json:"last_active_at"`
	State    string `json:"state"`
	serial   uint64 // reject an idle -> busy -> idle change during classification
}

type routerSlot struct {
	routerAgent
	child   *conv
	expires time.Time
	claimed chan struct{}
}

// One open Lead owns at most four slots, including reservations that have
// not spawned yet. Idle slots are ordered by completion, oldest first.
// Never take mu under conv.mu or hold it across worker operations.
type routerRoster struct {
	mu     sync.Mutex
	serial uint64
	slots  []*routerSlot
}

func (s *routerSlot) reusable() bool {
	return s.State == "idle" && time.Now().Before(s.expires) && !s.child.silent.revoked.Load() && !s.child.closedOrParked.Load()
}

func (rr *routerRoster) snapshot() []routerAgent {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	out := make([]routerAgent, 0, len(rr.slots))
	for _, s := range rr.slots {
		if s.State == "busy" || s.reusable() {
			out = append(out, s.routerAgent)
		}
	}
	return out
}

func (u *userRouter) exploreTargets(c *conv, gen uint64, targets routerTargets, roster []routerAgent) {
	add := func(name, description string, reuse routerAgent) {
		targets[name] = routerTarget{
			description: description,
			admit: func(record wsinbox.Record, reason string) func() {
				query, eligible := routerInput(record.Entry, false)
				if !eligible {
					u.skipf(c.id, routerStageAdmission, routerSkipAdmissionInputChanged)
					return nil
				}
				live, specErr := c.r.routerExploreEligibility(c.id)
				if specErr != nil {
					u.skipPreCardFailure(nil, c, gen, routerStageExplore, routerSkipExploreSpecFailed, specErr)
					return nil
				}
				if !live {
					u.skipf(c.id, routerStageExplore, routerSkipExploreUnavailable)
					return nil
				}
				card := wsdashboard.RouterCard{ID: record.ID(), SentAt: record.Entry.SentAt, Query: query, Route: name, RouteReason: reason,
					Attachments: routerEntryAttachments(record.Entry)}
				if !c.reserveRouter(gen, card) {
					u.skipf(c.id, routerStageAdmission, routerSkipCardUnavailable)
					return nil
				}
				// The history owns its bounded copy; the worker needs none.
				card.Attachments = nil
				in := routerExploreRequest(query, record.Entry)
				run := u.claimExplore(c, gen, card, reuse, &in)
				if run == nil {
					c.cancelRouter(gen, card.ID)
				}
				return run
			},
		}
	}
	room := len(roster) < routerRosterLimit
	for _, agent := range roster {
		if agent.State == "idle" {
			room = true
			add("explore_reuse("+agent.ID+")", "Read-only follow-up on this explorer's topic.", agent)
		}
	}
	if room {
		add("explore_new", "New read-only lookup or progress question.", routerAgent{})
	}
}

// Stage T1 before releasing PageInput so a subsequent user steer observes
// the reservation, even if Start callbacks run in reverse order.
func (u *userRouter) claimExplore(c *conv, gen uint64, card wsdashboard.RouterCard, reuse routerAgent, in *routerExploreInput) func() {
	rr := &c.router
	rr.mu.Lock()
	defer rr.mu.Unlock()
	var previous *routerSlot
	if reuse.ID != "" || len(rr.slots) == routerRosterLimit {
		for _, s := range rr.slots {
			if s.State == "idle" && (reuse.ID == "" || s.serial == reuse.serial && s.ID == reuse.ID && s.reusable()) {
				previous = s
				break
			}
		}
		if previous == nil {
			u.skipf(c.id, routerStageExplore, routerSkipExploreBusy)
			return nil
		}
	}
	agent := reuse
	if reuse.ID == "" {
		agent.ID = "explore-" + newReportID()
		agent.Topic = strings.Clone(routerPrefix(card.Query, 160))
		if strings.TrimSpace(agent.Topic) == "" && len(in.Attachments) != 0 {
			a := in.Attachments[0]
			agent.Topic = "attachment: " + strings.Clone(routerPrefix(cmp.Or(a.Name, a.URL, a.Kind), 140))
		}
	}
	if !c.startRouter(gen, card.ID, agent.ID) {
		u.skipf(c.id, routerStageAdmission, routerSkipCardUnavailable)
		return nil
	}
	if previous != nil {
		rr.remove(previous)
		close(previous.claimed)
	}
	rr.serial++
	agent.serial, agent.State = rr.serial, "busy"
	agent.Query, agent.ActiveAt = strings.Clone(routerPrefix(card.Query, 512)), c.r.now().UnixMilli()
	slot := &routerSlot{routerAgent: agent, claimed: make(chan struct{})}
	rr.slots = append(rr.slots, slot)
	return func() {
		u.notify(c.id)
		var childID string
		if previous != nil {
			if reuse.ID != "" {
				childID = previous.child.id
			} else {
				c.r.closeRouterExplore(previous.child.id)
			}
		}
		u.runExplore(c, gen, card, slot, childID, in)
	}
}

// remove only retires the exact claim. A timer racing a reuse must never
// close its successor's worker. Caller holds rr.mu.
func (rr *routerRoster) remove(slot *routerSlot) bool {
	i := slices.Index(rr.slots, slot)
	if i < 0 {
		return false
	}
	rr.slots = slices.Delete(rr.slots, i, i+1)
	return true
}

// runExplore clears in once the prompt is built: the goroutine outlives the
// turn through the idle TTL and must not keep picked text or console lines.
func (u *userRouter) runExplore(c *conv, gen uint64, card wsdashboard.RouterCard, slot *routerSlot, reuseID string, in *routerExploreInput) {
	r := c.r
	childID, receipt, err := r.launchRouterExplore(c.id, gen, reuseID, card.ID, *in)
	*in = routerExploreInput{}
	var child *conv
	var res TurnResult
	if err != nil {
		childID = reuseID
		res = TurnResult{Status: TurnFailed, Error: err.Error()}
	} else {
		child = r.resident(childID)
		select {
		case res = <-receipt:
			if res.ID != childID {
				res = TurnResult{Status: TurnInterrupted, Error: "Explorer stopped without a matching result."}
			}
		case <-c.done:
			res.Status = TurnInterrupted
		case <-r.quit:
			res.Status = TurnInterrupted
		}
	}
	if res.Status == TurnDone && strings.TrimSpace(res.Message) == "" {
		res.Status, res.Error = TurnFailed, "Explorer returned no answer."
	}
	answer := res.Message
	if res.Error != "" {
		if answer != "" {
			answer += "\n\n"
		}
		answer += wscompact.Scrub(res.Error)
	}
	refs := routerCitations(answer)
	answer, html := c.renderRouterAnswer(card.ID, answer)
	rr := &c.router
	rr.mu.Lock()
	rr.remove(slot)
	published := c.settleRouter(gen, card.ID, res.Status, answer, html, refs)
	keep := published && res.Status == TurnDone && child != nil && child.silent != nil && !child.silent.revoked.Load()
	if keep {
		slot.State, slot.ActiveAt = "idle", r.now().UnixMilli()
		slot.child, slot.expires = child, time.Now().Add(u.idleTTL)
		rr.slots = append(rr.slots, slot)
	}
	rr.mu.Unlock()
	if published {
		u.notify(c.id)
	}
	if keep {
		timer := time.NewTimer(time.Until(slot.expires))
		defer timer.Stop()
		select {
		case <-slot.claimed:
			return
		case <-timer.C:
		case <-c.done:
		case <-child.done:
		case <-r.quit:
		}
		rr.mu.Lock()
		owned := rr.remove(slot)
		rr.mu.Unlock()
		if !owned {
			return
		}
	}
	if childID != "" {
		r.closeRouterExplore(childID)
	}
}

// routerEntryAttachments names the staged uploads and references a card
// keeps for handoff; reserveRouter copies them within the card bounds.
func routerEntryAttachments(e wsinbox.Entry) []wsinbox.RouterAttachment {
	if e.Routing == nil {
		return nil
	}
	return e.Routing.Attachments
}
