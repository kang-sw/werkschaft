package wswhiteboard

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

var waitingTicketPattern = regexp.MustCompile(`^\d{6}-[A-Za-z0-9_]+-[A-Za-z0-9_-]+$`)
var waitingExecPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)

type waitingOnRecord struct {
	V       int      `json:"v"`
	Targets []string `json:"targets"`
}

type waitingDeclaration struct {
	Entry   string
	Targets []string
}

// DependencyView is derived from a declaration and current board/ticket state.
// Topic is the board-local key; Anchor is supplied only for a loaded topic.
type DependencyView struct {
	Token, Label, Topic, Anchor, Status string
	Resolved, Derived                   bool
}

type WaitingView struct {
	Declaration string
	Targets     []DependencyView
	Ready       bool
	// HasDropped is true when any ticket target resolved because it was
	// dropped; Ready/Resolved are unaffected.
	HasDropped bool
}

func waitingToken(token string) bool {
	if token == "owner" {
		return true
	}
	kind, name, ok := strings.Cut(token, ":")
	if !ok || name == "" {
		return false
	}
	switch kind {
	case "topic":
		return validStateText(name, len(name)) && len(strings.Fields(name)) == 1
	case "ticket":
		return waitingTicketPattern.MatchString(name)
	case "exec":
		return waitingExecPattern.MatchString(name)
	}
	return false
}

func normalizeWaitingOn(p *problems, work *State, cmd command, topic, raw string) []string {
	var targets []string
	for _, token := range strings.Fields(raw) {
		if !waitingToken(token) {
			p.Add("%s: invalid waiting target %q (topic:<name>, ticket:<stem>, owner, exec:<label>)", cmd.At("on"), token)
			continue
		}
		if name, ok := strings.CutPrefix(token, "topic:"); ok {
			key := work.resolveTopic(name)
			if !work.topicKnown(key) || key == topic {
				p.Add("%s: topic target %q must be known and different from the waiting topic", cmd.At("on"), name)
				continue
			}
			token = "topic:" + key
		}
		if !slices.Contains(targets, token) {
			targets = append(targets, token)
		}
	}
	if len(targets) > 8 {
		p.Add("%s: at most 8 distinct waiting targets", cmd.At("on"))
	}
	return targets
}

func waitingDeclarationsFromEvents(events []stateEvent) map[string]waitingDeclaration {
	// Waiting-only: skip the hourly-epoch transitions.
	return foldTopicStateEventsMode(events, true, false).waiting
}

// foldWaitingEvent applies one already-state-folded event to the waiting
// declarations. states must hold the topic state after this event folded.
func foldWaitingEvent(out map[string]waitingDeclaration, states map[string]TopicStateView, event stateEvent) {
	e := event.entry
	st := states[event.topic].State
	if st == nil || st.Value != StateWaiting {
		delete(out, event.topic)
		return
	}
	if len(e.TopicState) > 0 {
		delete(out, event.topic)
	}
	if len(e.WaitingOn) == 0 {
		return
	}
	delete(out, event.topic) // malformed newest authority must not revive an old list
	var r waitingOnRecord
	if json.Unmarshal(e.WaitingOn, &r) != nil || r.V != 1 || r.Targets == nil || len(r.Targets) > 8 {
		return
	}
	valid := true
	for i, token := range r.Targets {
		if !waitingToken(token) || slices.Contains(r.Targets[:i], token) {
			valid = false
			break
		}
	}
	if valid {
		out[event.topic] = waitingDeclaration{e.ID, r.Targets}
	}
}

// Fold alongside lifecycle authority, not by text or timestamps. Old closes,
// diagnostics and leaving waiting clear the list; dependency-only entries do not
// modify TopicState or its hourly eligibility epoch.
func (s *State) waitingDeclarations() map[string]waitingDeclaration {
	return waitingDeclarationsFromEvents(s.stateEvents())
}

func waitingPayload(targets []string) json.RawMessage {
	if targets == nil {
		targets = []string{}
	}
	data, _ := json.Marshal(waitingOnRecord{1, targets})
	return data
}

func (s *State) openOwnerAsks() map[string]int {
	out := map[string]int{}
	if s == nil {
		return out
	}
	for _, item := range s.Items {
		if item.Status == StatusOpen && (item.Class == ClassPolicy || item.Class == ClassCheck) {
			out[item.Topic]++
		}
	}
	return out
}

// WaitingTopics is shared by rendering and daemon reconciliation so readiness
// cannot depend on whether a page is open. Ticket reads happen only for declared
// ticket targets, once per distinct stem per evaluation.
func (s *State) WaitingTopics(tickets TicketResolver) map[string]WaitingView {
	fold := foldTopicStateEventsMode(s.stateEvents(), true, false)
	return s.waitingTopicsFrom(tickets, fold.states, fold.waiting)
}

func (s *State) waitingTopicsFrom(tickets TicketResolver, states map[string]TopicStateView, declarations map[string]waitingDeclaration) map[string]WaitingView {
	return s.waitingTopicsFromAsks(tickets, states, declarations, s.openOwnerAsks())
}

func (s *State) waitingTopicsFromAsks(tickets TicketResolver, states map[string]TopicStateView, declarations map[string]waitingDeclaration, asks map[string]int) map[string]WaitingView {
	out := map[string]WaitingView{}
	seen := map[string]string{}
	for topic, v := range states {
		if s.topicClosed(topic) || v.State == nil || v.State.Value != StateWaiting {
			continue
		}
		d := declarations[topic]
		w := WaitingView{Declaration: d.Entry, Ready: len(d.Targets) > 0}
		owner := false
		for _, token := range d.Targets {
			dep := DependencyView{Token: token, Label: token}
			switch {
			case strings.HasPrefix(token, "topic:"):
				dep.Topic = s.resolveTopic(strings.TrimPrefix(token, "topic:"))
				dep.Label = "topic:" + s.TopicLabel(dep.Topic)
				dep.Resolved = s.topicKnown(dep.Topic) && s.topicClosed(dep.Topic)
			case strings.HasPrefix(token, "ticket:"):
				badge := ticketBadges([]string{strings.TrimPrefix(token, "ticket:")}, tickets, seen)[0]
				dep.Status = badge.Status
				dep.Resolved = badge.Status == TicketDone || badge.Status == TicketDropped
			case token == "owner":
				owner = true
				dep.Resolved = asks[topic] == 0
			}
			if dep.Status == TicketDropped {
				w.HasDropped = true
			}
			w.Ready = w.Ready && dep.Resolved
			w.Targets = append(w.Targets, dep)
		}
		if asks[topic] > 0 {
			w.Ready = false
			if !owner {
				w.Targets = append(w.Targets, DependencyView{Token: "owner", Label: "owner", Derived: true})
			}
		}
		out[topic] = w
	}
	return out
}

// Hex encodes arbitrary legacy topic names without CSS/fragment ambiguity or
// collisions with item-N, pN and eN renderer IDs.
func topicAnchor(topic string) string { return "topic-" + hex.EncodeToString([]byte(topic)) }

type unblockedReceipt struct {
	V           int    `json:"v"`
	ReplyID     string `json:"reply_id"`
	Topic       string `json:"topic"`
	Declaration string `json:"declaration"`
}

type unblockedPlan struct {
	topic, message string
	receipt        unblockedReceipt
}

func parseUnblockedReceipt(e Entry) (unblockedReceipt, bool) {
	if len(e.UnblockedReceipt) == 0 {
		return unblockedReceipt{}, false
	}
	var r unblockedReceipt
	if json.Unmarshal(e.UnblockedReceipt, &r) != nil || r.V != 1 || !folderDirID(r.Topic) || folderNumber(r.Declaration, "e") <= 0 {
		return unblockedReceipt{}, false
	}
	return r, true
}

func buildWaitingCandidates(s *State, states map[string]TopicStateView, declarations map[string]waitingDeclaration, asks map[string]int) ([]waitingCandidate, map[string]struct{}) {
	var candidates []waitingCandidate
	var activeDecls map[string]struct{}
	for topic, v := range states {
		if s.topicClosed(topic) || v.State == nil || v.State.Value != StateWaiting {
			continue
		}
		d := declarations[topic]
		if len(d.Targets) == 0 || d.Entry == "" || asks[topic] > 0 {
			continue
		}
		var ticketStems []string
		possible := true
		for _, token := range d.Targets {
			switch {
			case strings.HasPrefix(token, "topic:"):
				depTopic := s.resolveTopic(strings.TrimPrefix(token, "topic:"))
				if !s.topicKnown(depTopic) || !s.topicClosed(depTopic) {
					possible = false
				}
			case strings.HasPrefix(token, "ticket:"):
				ticketStems = append(ticketStems, strings.TrimPrefix(token, "ticket:"))
			case token == "owner":
				// asks[topic] == 0 already verified above
			default:
				// Unresolved target classes (such as exec:<label>) stay blocked for this generation.
				possible = false
			}
			if !possible {
				break
			}
		}
		if !possible {
			continue
		}
		if activeDecls == nil {
			activeDecls = map[string]struct{}{}
		}
		activeDecls[d.Entry] = struct{}{}
		candidates = append(candidates, waitingCandidate{
			topic:       topic,
			label:       s.TopicLabel(topic),
			decl:        d,
			ticketStems: ticketStems,
			targetsText: strings.Join(d.Targets, ", "),
		})
	}
	slices.SortFunc(candidates, func(a, b waitingCandidate) int { return strings.Compare(a.topic, b.topic) })
	return candidates, activeDecls
}

func (s *State) planUnblocked(reply string, dirs map[string]string, tickets TicketResolver) []unblockedPlan {
	return s.planUnblockedFromParsed(reply, dirs, tickets, buildParsedStateEvents(s))
}

func (s *State) planUnblockedFromParsed(reply string, dirs map[string]string, tickets TicketResolver, parsed *parsedStateEvents) []unblockedPlan {
	if parsed == nil {
		parsed = buildParsedStateEvents(s)
	}
	if len(parsed.waitingCandidates) == 0 {
		return nil
	}
	rs := parsed.replyState(s, reply)
	var firstStem string
	var firstResolved, hasFirst bool
	var seen map[string]bool
	dropped := map[string]bool{}
	var out []unblockedPlan
	for _, c := range parsed.waitingCandidates {
		dir := dirs[c.topic]
		if !folderDirID(dir) {
			continue
		}
		if _, alreadySent := rs.unblockedSent[unblockedReceiptKey{topic: dir, declaration: c.decl.Entry}]; alreadySent {
			continue
		}
		if len(c.ticketStems) > 0 {
			if tickets == nil {
				continue
			}
			ready := true
			for _, stem := range c.ticketStems {
				var resolved, ok bool
				if hasFirst && stem == firstStem {
					resolved, ok = firstResolved, true
				} else if seen != nil {
					resolved, ok = seen[stem]
				}
				if !ok {
					if st, found := tickets.TicketStatus(stem); found && (st == TicketDone || st == TicketDropped) {
						resolved = true
						if st == TicketDropped {
							dropped[stem] = true
						}
					}
					if !hasFirst {
						firstStem, firstResolved, hasFirst = stem, resolved, true
					} else {
						if seen == nil {
							seen = map[string]bool{firstStem: firstResolved}
						}
						seen[stem] = resolved
					}
				}
				if !resolved {
					ready = false
					break
				}
			}
			if !ready {
				continue
			}
		}
		r := unblockedReceipt{1, reply, dir, c.decl.Entry}
		var droppedTokens []string
		for _, stem := range c.ticketStems {
			if dropped[stem] {
				droppedTokens = append(droppedTokens, "ticket:"+stem)
			}
		}
		detail := c.targetsText
		if len(droppedTokens) > 0 {
			detail += "; blocker dropped: " + strings.Join(droppedTokens, ", ") + " (the prerequisite will never land — confirm the waiting work is still valid, then repoint or re-scope)"
		}
		out = append(out, unblockedPlan{
			topic: c.topic,
			message: fmt.Sprintf(
				"Whiteboard lead nudge (unblocked).\n- %s: ready to proceed; resolved targets: %s\nReconcile the waiting declaration with actual progress; the topic remains waiting until you declare its next state.",
				c.label,
				detail,
			),
			receipt: r,
		})
	}
	slices.SortFunc(out, func(a, b unblockedPlan) int { return strings.Compare(a.receipt.Topic, b.receipt.Topic) })
	return out
}

func (s *State) appendUnblocked(p unblockedPlan, now time.Time) {
	data, _ := json.Marshal(p.receipt)
	s.appendEntry(p.topic, Entry{Kind: EntrySystem, Text: "Unblocked nudge sent", UnblockedReceipt: data}, now)
}
