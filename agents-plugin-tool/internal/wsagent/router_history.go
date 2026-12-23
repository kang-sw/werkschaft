package wsagent

import (
	"container/heap"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

var _ wsdashboard.RouterHistoryHost = (*Runner)(nil)

const (
	routerHistoryMaxCards  = 64
	routerHistoryMaxBytes  = 1 << 20
	routerQueryMaxBytes    = 8 << 10
	routerAnswerMaxBytes   = 64 << 10
	routerCitationMaxBytes = 8 << 10
	routerMaxCitations     = 64
	routerLabelMaxBytes    = 512
)

// The history and its pending T1/T2 references share passiveInput.mu.
// Tentative admissions count against pinned capacity but cannot change a
// snapshot (even by eviction) until dispatch. A running card owns its
// worst-case completion space, so a late answer can always be published.
type routerHistory struct {
	generation            string
	revision              uint64
	entries               map[string]*routerEntry
	runtimeFailure        *wsdashboard.RouterRuntimeFailure
	visible, visibleBytes int
	pinnedBytes           int
	eligible              routerEvictions
	pending               []passiveTake
}

type routerEntry struct {
	card    wsdashboard.RouterCard // empty status until dispatch
	bytes   int
	pending int
}

// Acknowledgements may arrive out of order. Inbox IDs sort by original send.
type routerEvictions []*routerEntry

func (e routerEvictions) Len() int           { return len(e) }
func (e routerEvictions) Less(i, j int) bool { return e[i].card.ID < e[j].card.ID }
func (e routerEvictions) Swap(i, j int)      { e[i], e[j] = e[j], e[i] }
func (e *routerEvictions) Push(x any)        { *e = append(*e, x.(*routerEntry)) }
func (e *routerEvictions) Pop() any {
	i := len(*e) - 1
	x := (*e)[i]
	(*e)[i] = nil
	*e = (*e)[:i]
	return x
}

// Match PassiveHand's lock order. The callback only accesses RAM under
// these locks. Notification belongs to the caller after both are released.
func (c *conv) withRouter(fn func(*passiveInput) bool) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.parkedOut || c.rec.handedOff() || c.isForeign() || !c.rec.topLevelInteractiveLead() {
		return false
	}
	p := &c.passive
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.selectGenLocked(c.rec.OpenGen) && fn(p)
}

func (h *routerHistory) marker() (string, uint64) {
	if h.generation == "" {
		h.generation = newReportID()
	}
	return h.generation, h.revision
}

// RouterRevision lets page streams detect generation resets and changes
// without copying cards, cloning citations or sorting a snapshot.
func (r *Runner) RouterRevision(replyID string) (generation string, revision uint64) {
	r.resident(replyID).withRouter(func(p *passiveInput) bool {
		generation, revision = p.router.marker()
		return true
	})
	return
}

// RouterHistory returns a detached snapshot without starting a conversation.
func (r *Runner) RouterHistory(replyID string) wsdashboard.RouterSnapshot {
	out := wsdashboard.RouterSnapshot{Cards: []wsdashboard.RouterCard{}}
	r.resident(replyID).withRouter(func(p *passiveInput) bool {
		h := &p.router
		out.Generation, out.Revision = h.marker()
		if h.runtimeFailure != nil {
			failure := *h.runtimeFailure
			out.RuntimeFailure = &failure
		}
		out.Cards = make([]wsdashboard.RouterCard, 0, h.visible)
		for _, e := range h.entries {
			card := e.card
			if card.Status != "" {
				card.Citations = slices.Clone(card.Citations)
				out.Cards = append(out.Cards, card)
			}
		}
		return true
	})
	slices.SortFunc(out.Cards, func(a, b wsdashboard.RouterCard) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// recordRuntimeFailure publishes the latest genuine pre-card failure for
// the current resident incarnation and open generation. It replaces any
// earlier marker, bumps the revision, and notifies only after every lock
// is released. Stale generations and everyday declines are refused.
func (u *userRouter) recordRuntimeFailure(c *conv, gen uint64, reason string) bool {
	return u.recordRuntimeFailureSub(c, gen, reason, "")
}

func (u *userRouter) recordRuntimeFailureSub(c *conv, gen uint64, reason, subReason string) bool {
	if u == nil || c == nil || c.r == nil || !routerFailureReasons[reason] ||
		c.r.resident(c.id) != c {
		return false
	}
	published := c.withRouter(func(p *passiveInput) bool {
		h := &p.router
		if p.gen != gen {
			return false
		}
		h.runtimeFailure = &wsdashboard.RouterRuntimeFailure{
			ID: newReportID(), Reason: reason,
			SubReason: sanitizeRouterSubReason(subReason),
		}
		h.revision++
		return true
	})
	if published {
		u.notify(c.id)
	}
	return published
}

// SetRouterDismissed changes only stack membership in the named generation.
func (r *Runner) SetRouterDismissed(replyID, generation, id string, dismissed bool) bool {
	return r.resident(replyID).withRouter(func(p *passiveInput) bool {
		h := &p.router
		e := h.entries[id]
		if generation == "" || h.generation != generation || e == nil || e.card.Status == "" {
			return false
		}
		if e.card.Dismissed != dismissed {
			e.card.Dismissed = dismissed
			h.revision++
		}
		return true
	})
}

func (c *conv) reserveRouter(gen uint64, card wsdashboard.RouterCard) bool {
	if card.ID == "" || len(card.ID) > routerLabelMaxBytes || len(card.Route) > routerLabelMaxBytes || len(card.Query) > routerQueryMaxBytes {
		return false
	}
	return c.withRouter(func(p *passiveInput) bool {
		h := &p.router
		size := len(card.ID) + len(card.Route) + len(card.Query) + routerLabelMaxBytes + len("interrupted") + routerAnswerMaxBytes + routerCitationMaxBytes
		if p.gen != gen || h.entries[card.ID] != nil || len(h.entries)-len(h.eligible) >= routerHistoryMaxCards || h.pinnedBytes+size > routerHistoryMaxBytes {
			return false
		}
		if h.entries == nil {
			h.entries = make(map[string]*routerEntry)
		}
		// Keep only bounded, owned input fields, even for substring arguments.
		input := wsdashboard.RouterCard{
			ID: strings.Clone(card.ID), Route: strings.Clone(card.Route),
			Query: strings.Clone(card.Query), SentAt: card.SentAt,
		}
		h.entries[input.ID] = &routerEntry{card: input, bytes: size}
		h.pinnedBytes += size
		return true
	})
}

func (c *conv) cancelRouter(gen uint64, id string) {
	c.withRouter(func(p *passiveInput) bool {
		h := &p.router
		e := h.entries[id]
		if p.gen != gen || e == nil || e.card.Status != "" {
			return false
		}
		h.pinnedBytes -= e.bytes
		delete(h.entries, id)
		return true
	})
}

func (c *conv) startRouter(gen uint64, id, agent string) bool {
	if len(agent) > routerLabelMaxBytes {
		return false
	}
	return c.withRouter(func(p *passiveInput) bool {
		h := &p.router
		e := h.entries[id]
		if p.gen != gen || e == nil || e.card.Status != "" {
			return false
		}
		for h.visible >= routerHistoryMaxCards || h.visibleBytes+e.bytes > routerHistoryMaxBytes {
			old := heap.Pop(&h.eligible).(*routerEntry)
			delete(h.entries, old.card.ID)
			h.visible--
			h.visibleBytes -= old.bytes
		}
		h.visible++
		h.visibleBytes += e.bytes
		e.card.Agent, e.card.Status = strings.Clone(agent), "running"
		p.stageRouterLocked(e)
		return true
	})
}

func routerPrefix(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

func (c *conv) finishRouter(gen uint64, id, status, answer string, citations []string) bool {
	if status != "done" && status != "failed" && status != "interrupted" {
		return false
	}
	return c.withRouter(func(p *passiveInput) bool {
		h := &p.router
		e := h.entries[id]
		if p.gen != gen || e == nil || e.card.Status != "running" {
			return false
		}
		card := &e.card
		const cut = "\n[answer truncated]"
		if len(answer) > routerAnswerMaxBytes {
			answer = routerPrefix(answer, routerAnswerMaxBytes-len(cut)) + cut
		}
		card.Status, card.Answer = strings.Clone(status), strings.Clone(answer)
		size := len(card.ID) + len(card.Route) + len(card.Query) + len(card.Agent) + len(card.Status) + len(card.Answer)
		left := routerCitationMaxBytes
		for _, cite := range citations[:min(len(citations), routerMaxCitations)] {
			if len(cite) > left {
				break
			}
			card.Citations = append(card.Citations, strings.Clone(cite))
			left -= len(cite)
			size += len(cite)
		}
		h.visibleBytes -= e.bytes - size
		h.pinnedBytes -= e.bytes - size
		e.bytes = size
		p.stageRouterLocked(e)
		return true
	})
}
