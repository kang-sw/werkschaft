// The rotting-topic check: which open topics nobody has touched for
// hygieneInterval, when a reply ID may next be told, and the notice text.
package wswhiteboard

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// hygieneCandidate is an open, unpinned topic one of the two target rules can
// list once it has been idle long enough.
type hygieneCandidate struct {
	name  string
	state string
	// idle: waiting, discussing or researching with no open item that is not
	// held. held reports that such items exist.
	idle, held bool
	// stems are the linked tickets as stored, malformed ones included.
	stems    []string
	activity time.Time
	// due is when the topic may be listed: the idle age, or a later snooze
	// expiry.
	due time.Time
}

// ready reports whether the topic is idle and unsnoozed at now.
func (c hygieneCandidate) ready(now time.Time) bool { return !c.due.After(now) }

// closedTickets reports whether every linked ticket resolves to done or
// dropped. A stem the resolver cannot settle counts as not closed.
func (c hygieneCandidate) closedTickets(tickets TicketResolver) bool {
	if len(c.stems) == 0 || tickets == nil {
		return false
	}
	for _, stem := range c.stems {
		if !ticketStemPattern.MatchString(stem) {
			return false
		}
		if status, ok := tickets.TicketStatus(stem); !ok || status != TicketDone && status != TicketDropped {
			return false
		}
	}
	return true
}

// hygieneCandidatesLocked reads board metadata, holds and persisted display
// facts. Entry history loads only when no display summary exists at all. A
// topic with no readable activity time is left out: nothing shows it is idle.
func (b *BoardDB) hygieneCandidatesLocked() ([]hygieneCandidate, error) {
	if b.display == nil {
		if err := b.ensureFullLocked(); err != nil {
			return nil, err
		}
		b.display = b.buildBoardDisplayLocked()
	}
	type itemFacts struct {
		unheld, held bool
		changed      time.Time
	}
	later := func(at time.Time, raw string) time.Time {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil && parsed.After(at) {
			return parsed
		}
		return at
	}
	heldIDs := b.heldIDsLocked()
	items := make(map[string]itemFacts, len(b.topicDirs))
	for i := range b.state.Items {
		item := &b.state.Items[i]
		f := items[item.Topic]
		if item.Status == StatusOpen {
			if _, held := slices.BinarySearch(heldIDs, item.ID); held {
				f.held = true
			} else {
				f.unheld = true
			}
		}
		f.changed = later(f.changed, item.ChangedAt)
		items[item.Topic] = f
	}
	docs := make(map[string]*TopicDoc, len(b.state.Topics))
	for i := range b.state.Topics {
		docs[b.state.Topics[i].Name] = &b.state.Topics[i]
	}
	closed := make(map[string]bool, len(b.state.ClosedTopics))
	for _, name := range b.state.ClosedTopics {
		closed[name] = true
	}
	var out []hygieneCandidate
	for name, dir := range b.topicDirs {
		summary := b.display.Topics[name]
		row := b.topicHygieneLocked(dir)
		if summary == nil || row.Snooze == hygienePinned || closed[name] {
			continue
		}
		c := hygieneCandidate{name: name, state: "no declared state"}
		if state := summary.Facts.State.State; state != nil {
			c.state = state.Value
			switch state.Value {
			case StateWaiting, StateDiscussing, StateResearching:
				c.idle, c.held = !items[name].unheld, items[name].held
			}
		} else if summary.Facts.State.Diagnostic != nil {
			c.state = "unknown state"
		}
		c.activity = later(later(items[name].changed, summary.Facts.ActivityAt), row.UserAt)
		if doc := docs[name]; doc != nil {
			c.stems = doc.Tickets
			c.activity = later(later(c.activity, doc.ChangedAt), doc.RecapAt)
		}
		if !c.idle && len(c.stems) == 0 || c.activity.IsZero() {
			continue
		}
		c.due = later(c.activity.Add(hygieneInterval), row.Snooze)
		out = append(out, c)
	}
	// Longest idle first; equal ages order by name so a notice is stable.
	slices.SortFunc(out, func(a, b hygieneCandidate) int {
		return cmp.Or(a.activity.Compare(b.activity), cmp.Compare(a.name, b.name))
	})
	return out, nil
}

// planHygieneLocked evaluates the board for reply at now. Inside the reply's
// window nothing is due and no ticket is resolved.
func (b *BoardDB) planHygieneLocked(reply string, now time.Time, tickets TicketResolver) (HygienePlan, error) {
	var plan HygienePlan
	candidates, err := b.hygieneCandidatesLocked()
	if err != nil {
		return plan, err
	}
	if end := b.hygieneWindowEndLocked(reply, now); !end.IsZero() {
		for _, c := range candidates {
			plan.Next = sooner(plan.Next, c.due)
		}
		if !plan.Next.IsZero() && plan.Next.Before(end) {
			plan.Next = end
		}
		return plan, nil
	}
	var stale []hygieneCandidate
	var reasons []string
	for _, c := range candidates {
		if !c.ready(now) {
			plan.Next = sooner(plan.Next, c.due)
			continue
		}
		var why []string
		if c.idle && c.held {
			why = append(why, "only held items")
		} else if c.idle {
			why = append(why, "no open items")
		}
		if c.closedTickets(tickets) {
			why = append(why, "all linked tickets closed: "+strings.Join(c.stems, ", "))
		}
		if len(why) == 0 {
			plan.Tickets = true
			continue
		}
		stale = append(stale, c)
		reasons = append(reasons, strings.Join(why, "; "))
	}
	if len(stale) > 0 {
		plan.Message = b.state.hygieneNotice(stale, reasons, now)
	}
	return plan, nil
}

func (s *State) hygieneNotice(stale []hygieneCandidate, reasons []string, now time.Time) string {
	var b strings.Builder
	subject := "open topics look"
	if len(stale) == 1 {
		subject = "open topic looks"
	}
	fmt.Fprintf(&b, "Whiteboard hygiene check: %d %s stale (checked every %d hours).\n", len(stale), subject, int(hygieneInterval.Hours()))
	for i, c := range stale {
		if i == hygieneMaxTopics {
			fmt.Fprintf(&b, "- and %d more\n", len(stale)-i)
			break
		}
		label := strings.Join(strings.Fields(s.TopicLabel(c.name)), " ")
		fmt.Fprintf(&b, "- %s (%s): idle %dh; %s\n", label, c.state, int(now.Sub(c.activity).Hours()), reasons[i])
	}
	b.WriteString(`Audit before you tidy. Do not close a topic only because it is listed.
1. Dispatch whiteboard.explore for the listed topics: claims, linked tickets, open and held item IDs.
2. Dispatch a small read-only explore agent to check those claims against code, git and tickets.
3. Cross-check the findings against your agenda, running agents and user holds.
4. Apply updates with whiteboard.execute (whiteboard.update if you write the board directly). Finished work the user has not confirmed goes to awaiting-confirmation with a check item. Close only what the user confirmed, or what was cancelled or folded elsewhere. A topic already waiting on an open check needs no change.
To keep a topic open on purpose, set <wb:snooze for="72h"/> or <wb:snooze for="pinned"/> inside its <wb:topic>.`)
	return b.String()
}

// HygieneTicketStems returns the sorted, distinct linked stems PeekHygiene
// would resolve for reply at now, so a caller can resolve them outside the
// board lock. It is empty while the reply's window runs.
func (b *BoardDB) HygieneTicketStems(reply string, now time.Time) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, fmt.Errorf("whiteboard board DB is closed")
	}
	if b.state == nil || !b.hygieneWindowEndLocked(reply, now).IsZero() {
		return nil, nil
	}
	candidates, err := b.hygieneCandidatesLocked()
	if err != nil {
		return nil, err
	}
	var stems []string
	for _, c := range candidates {
		if !c.ready(now) {
			continue
		}
		for _, stem := range c.stems {
			if ticketStemPattern.MatchString(stem) {
				stems = append(stems, stem)
			}
		}
	}
	slices.Sort(stems)
	return slices.Compact(stems), nil
}

// PeekHygiene evaluates the board for reply without writing or calling back,
// except for bounded reads through tickets, which runs under the board lock. A
// nil tickets settles no ticket.
func (b *BoardDB) PeekHygiene(reply string, now time.Time, tickets TicketResolver) (HygienePlan, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return HygienePlan{}, fmt.Errorf("whiteboard board DB is closed")
	}
	if b.state == nil {
		return HygienePlan{}, nil
	}
	return b.planHygieneLocked(reply, now, tickets)
}

// NotifyHygiene re-evaluates under the board lock and, when a notice is due,
// calls eligible, enqueue and wake, then records the receipt that starts the
// next window. A refusal or failed enqueue records nothing, so the notice
// stays due. The returned plan describes the state after the call. A failed
// receipt write returns its error with the still-due plan, although the notice
// was enqueued. Callbacks and tickets follow Notify's restrictions.
func (b *BoardDB) NotifyHygiene(reply string, now time.Time, eligible func() bool, enqueue func(string) error, wake func(), tickets TicketResolver) (HygienePlan, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return HygienePlan{}, fmt.Errorf("whiteboard board DB is closed")
	}
	if b.state == nil {
		return HygienePlan{}, nil
	}
	plan, err := b.planHygieneLocked(reply, now, tickets)
	if err != nil || !plan.Due() || !eligible() {
		return plan, err
	}
	if err := enqueue(plan.Message); err != nil {
		return plan, err
	}
	wake()
	if err := b.recordHygieneReceiptLocked(reply, now); err != nil {
		return plan, err
	}
	return b.planHygieneLocked(reply, now, tickets)
}
