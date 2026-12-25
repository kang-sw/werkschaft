package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsxmlcmd"
)

const (
	StateDiscussing           = "discussing"
	StateWaiting              = "waiting"
	StateResearching          = "researching"
	StateImplementing         = "implementing"
	StateAwaitingConfirmation = "awaiting-confirmation"
	maxETAMinutes             = int64(math.MaxInt64 / int64(time.Minute))
)

var topicStateValues = []string{StateDiscussing, StateWaiting, StateResearching, StateImplementing, StateAwaitingConfirmation}

// TopicRun is a derived execution snapshot, never independently persisted.
// DeadlineAt is computed from StartedAt and the total wall-clock budget.
type TopicRun struct {
	ID                string `json:"id"`
	StartedAt         string `json:"started_at"`
	Owner             string `json:"owner"`
	InitialETAMinutes int64  `json:"initial_eta_minutes"`
	ETAMinutes        int64  `json:"eta_minutes"`
	ExtensionCount    int    `json:"extension_count"`
	DeadlineAt        string `json:"deadline_at,omitempty"`
}

type TopicState struct {
	Value string    `json:"value"`
	Entry string    `json:"entry"`
	Run   *TopicRun `json:"run,omitempty"`
	// Research attributes are informational; only Run establishes a clock.
	Owner      string `json:"owner,omitempty"`
	ETAMinutes int64  `json:"eta_minutes,omitempty"`
}

type StateDiagnostic struct {
	Entry string `json:"entry"`
	Code  string `json:"code"`
}

// TopicStateView separates ordinary absence from unknown current authority.
type TopicStateView struct {
	State      *TopicState
	Diagnostic *StateDiagnostic
}

type topicStateRecord struct {
	V          int       `json:"v"`
	Op         string    `json:"op"`
	Value      string    `json:"value,omitempty"`
	From       string    `json:"from,omitempty"`
	Run        *TopicRun `json:"run,omitempty"`
	Owner      string    `json:"owner,omitempty"`
	ETAMinutes int64     `json:"eta_minutes,omitempty"`
	ElapsedMS  *int64    `json:"elapsed_ms,omitempty"`
	Reason     string    `json:"reason,omitempty"`
}

type stateEvent struct {
	topic  string
	entry  *Entry
	number int
}

// Numeric board-global order is the authority, including closed histories.
// Recap conversion assigns late IDs to imported entries, not historical epochs.
// Events borrow entry pointers only for the immediate fold. Retained results
// must own their parsed data and must not retain events or entry backing.
func (s *State) stateEvents() []stateEvent {
	var events []stateEvent
	if s != nil {
		count := 0
		for i := range s.Topics {
			for j := range s.Topics[i].Entries {
				e := &s.Topics[i].Entries[j]
				if e.Kind == EntrySystem && !e.Imported && e.ItemID == 0 {
					count++
				}
			}
		}
		if count > 0 {
			events = make([]stateEvent, 0, count)
		}
		for i := range s.Topics {
			doc := &s.Topics[i]
			for j := range doc.Entries {
				e := &doc.Entries[j]
				if e.Kind == EntrySystem && !e.Imported && e.ItemID == 0 {
					events = append(events, stateEvent{topic: doc.Name, entry: e, number: folderNumber(e.ID, "e")})
				}
			}
		}
	}
	slices.SortFunc(events, func(a, b stateEvent) int {
		return a.number - b.number
	})
	return events
}

// topicStateFold is the result of one pass over a state's system events:
// topic states, waiting declarations, and the hourly epoch, all derived
// from the same per-event folds (each TopicState record parses once).
type topicStateFold struct {
	states      map[string]TopicStateView
	waiting     map[string]waitingDeclaration
	hourlyEpoch string
	hourlyAt    time.Time
}

// foldTopicStateEvents folds events in numeric order in a single pass.
// The waiting fold and the hourly-epoch eligibility transitions read the
// same intermediate topic states the state fold produces, so sharing one
// pass preserves the results of the three separate folds exactly.
func foldTopicStateEvents(events []stateEvent) topicStateFold {
	return foldTopicStateEventsMode(events, true, true)
}

// foldTopicStateEventsMode is the single-pass fold with caller-selected
// outputs. State-only callers neither parse WaitingOn declarations nor
// track the hourly epoch; epoch-only callers skip the waiting fold;
// facts callers fold waiting without the epoch. The states map is always
// built (the waiting and epoch folds read its intermediate values); the
// waiting map stays nil when foldWaiting is false.
func foldTopicStateEventsMode(events []stateEvent, foldWaiting, trackHourly bool) topicStateFold {
	fold := topicStateFold{
		states: map[string]TopicStateView{},
	}
	if foldWaiting {
		fold.waiting = map[string]waitingDeclaration{}
	}
	eligible := 0
	for _, event := range events {
		if trackHourly {
			was := eligibleState(fold.states[event.topic])
			foldStateEvent(fold.states, event)
			is := eligibleState(fold.states[event.topic])
			if was && !is {
				eligible--
			}
			if !was && is {
				eligible++
				if eligible == 1 {
					fold.hourlyEpoch = event.entry.ID
					fold.hourlyAt, _ = time.Parse(time.RFC3339Nano, event.entry.At)
				}
			}
			if eligible == 0 {
				fold.hourlyEpoch, fold.hourlyAt = "", time.Time{}
			}
		} else {
			foldStateEvent(fold.states, event)
		}
		if foldWaiting {
			foldWaitingEvent(fold.waiting, fold.states, event)
		}
	}
	return fold
}

func topicStatesFromEvents(events []stateEvent) map[string]TopicStateView {
	return foldTopicStateEventsMode(events, false, false).states
}

// TopicStates folds immutable producer records. Imported is a convention, not
// authentication: an editor of authoritative local files can forge these records
// or the inspected historical producer's close literal.
func (s *State) TopicStates() map[string]TopicStateView {
	return topicStatesFromEvents(s.stateEvents())
}

// Epochs follow numeric global history, including closed topics. Neither topic
// order, equal timestamps nor late imported recaps can establish an epoch.
func hourlyEpochFromEvents(events []stateEvent) (string, time.Time) {
	fold := foldTopicStateEventsMode(events, false, true)
	return fold.hourlyEpoch, fold.hourlyAt
}

func foldStateEvent(out map[string]TopicStateView, event stateEvent) {
	e, topic := event.entry, event.topic
	prior := out[topic]
	if len(e.TopicState) == 0 {
		// Bounded adapter for the schema-2 applyClose producer. Authored
		// log/panel/item/answer text cannot choose this kind/attribution.
		if (prior.State != nil || prior.Diagnostic != nil) && strings.HasPrefix(e.Text, "Topic closed: ") {
			out[topic] = TopicStateView{}
		}
		return
	}
	r, code := parseTopicState(*e)
	if code != "" {
		out[topic] = TopicStateView{Diagnostic: &StateDiagnostic{Entry: e.ID, Code: code}}
		return
	}
	if r.Op == "reset" {
		out[topic] = TopicStateView{}
		return
	}
	if r.Op == "extend" && !validExtension(prior, r) {
		out[topic] = TopicStateView{Diagnostic: &StateDiagnostic{Entry: e.ID, Code: "malformed"}}
		return
	}
	out[topic] = TopicStateView{State: &TopicState{Value: r.Value, Entry: e.ID, Run: r.Run, Owner: r.Owner, ETAMinutes: r.ETAMinutes}}
	// A completed run belongs to history, not to the new work state.
	if r.Value != StateImplementing {
		out[topic].State.Run = nil
	}
}

func validStateText(value string, maxBytes int) bool {
	return value == strings.TrimSpace(value) && len(value) > 0 && len(value) <= maxBytes && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

func stateTimestamp(at time.Time) (string, bool) {
	at = at.UTC()
	text := at.Format(time.RFC3339Nano)
	parsed, err := time.Parse(time.RFC3339Nano, text)
	return text, err == nil && parsed.Equal(at)
}

func stateDeadline(start time.Time, minutes int64) (string, bool) {
	if minutes < 1 || minutes > maxETAMinutes {
		return "", false
	}
	if _, ok := stateTimestamp(start); !ok {
		return "", false
	}
	deadline := start.Add(time.Duration(minutes) * time.Minute)
	text, ok := stateTimestamp(deadline)
	return text, ok && deadline.After(start)
}

func validRun(run *TopicRun, entry Entry) bool {
	if run == nil || folderNumber(run.ID, "e") == 0 || folderNumber(run.ID, "e") > folderNumber(entry.ID, "e") || !validStateText(run.Owner, 256) || run.InitialETAMinutes < 1 || run.InitialETAMinutes > run.ETAMinutes || run.ExtensionCount < 0 {
		return false
	}
	if run.ExtensionCount == 0 && run.InitialETAMinutes != run.ETAMinutes || run.ExtensionCount > 0 && run.InitialETAMinutes >= run.ETAMinutes {
		return false
	}
	start, err := time.Parse(time.RFC3339Nano, run.StartedAt)
	if err != nil {
		return false
	}
	canonical, ok := stateTimestamp(start)
	if !ok || canonical != run.StartedAt {
		return false
	}
	deadline, ok := stateDeadline(start, run.ETAMinutes)
	if !ok {
		return false
	}
	run.DeadlineAt = deadline
	return true
}

func parseTopicState(e Entry) (topicStateRecord, string) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(e.TopicState, &fields) != nil || fields == nil {
		return topicStateRecord{}, "malformed"
	}
	var version int
	if json.Unmarshal(fields["v"], &version) != nil || version == 0 {
		return topicStateRecord{}, "malformed"
	}
	if version != 1 {
		return topicStateRecord{}, "unsupported"
	}
	var op string
	if json.Unmarshal(fields["op"], &op) != nil || op == "" {
		return topicStateRecord{}, "malformed"
	}
	if op != "set" && op != "reset" && op != "extend" {
		return topicStateRecord{}, "unsupported"
	}
	var r topicStateRecord
	if json.Unmarshal(e.TopicState, &r) != nil || folderNumber(e.ID, "e") == 0 {
		return r, "malformed"
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return r, "malformed"
	}
	if _, ok := stateTimestamp(at); !ok {
		return r, "malformed"
	}
	if r.From != "" && !slices.Contains(topicStateValues, r.From) || r.ElapsedMS != nil && *r.ElapsedMS < 0 {
		return r, "malformed"
	}
	// Presence matters: null/empty research attributes are not valid optional
	// values, and no other state or operation owns these top-level fields.
	for _, key := range []string{"owner", "eta_minutes"} {
		if raw, present := fields[key]; present {
			if r.Op != "set" || r.Value != StateResearching || string(raw) == "null" ||
				key == "owner" && !validStateText(r.Owner, 256) ||
				key == "eta_minutes" && (r.ETAMinutes < 1 || r.ETAMinutes > maxETAMinutes) {
				return r, "malformed"
			}
		}
	}
	if r.Run != nil {
		var snapshot map[string]json.RawMessage
		if json.Unmarshal(fields["run"], &snapshot) != nil {
			return r, "malformed"
		}
		for _, key := range []string{"id", "started_at", "owner", "initial_eta_minutes", "eta_minutes", "extension_count"} {
			if raw, present := snapshot[key]; !present || string(raw) == "null" {
				return r, "malformed"
			}
		}
		if !validRun(r.Run, e) {
			return r, "malformed"
		}
	}
	if r.Op == "extend" {
		if r.Value != "" && r.Value != StateImplementing || r.From != "" || r.Run == nil || r.Run.ID == e.ID || r.ElapsedMS != nil || !validStateText(r.Reason, 2048) {
			return r, "malformed"
		}
		r.Value = StateImplementing // extend carries the run, not another state set
		return r, ""
	}
	if r.Reason != "" {
		return r, "malformed"
	}
	if r.Op == "reset" {
		if r.Value != "" || r.Run != nil && (r.From != StateImplementing || r.ElapsedMS == nil) || r.ElapsedMS != nil && r.Run == nil || r.From == StateImplementing && r.Run == nil {
			return r, "malformed"
		}
		return r, ""
	}
	if !slices.Contains(topicStateValues, r.Value) || r.From == r.Value && r.Value != StateResearching {
		return r, "malformed"
	}
	if r.Value == StateImplementing {
		if r.Run == nil || r.Run.ID != e.ID || r.Run.StartedAt != e.At || r.Run.ExtensionCount != 0 || r.ElapsedMS != nil {
			return r, "malformed"
		}
	} else if r.Run != nil && (r.From != StateImplementing || r.ElapsedMS == nil) || r.ElapsedMS != nil && r.Run == nil || r.From == StateImplementing && r.Run == nil {
		return r, "malformed"
	}
	return r, ""
}

func applyTopicState(p *problems, work *State, cmd command, topicOf topicResolver, now time.Time) {
	before := len(p.List)
	topic, topicOK := topicOf(cmd)
	value, valueOK := wsxmlcmd.EnumAttr(p, cmd, "value", topicStateValues)
	owner, hasOwner := cmd.Attr("owner")
	etaText, hasETA := cmd.Attr("eta_minutes")
	var eta int64
	if valueOK && (value == StateImplementing || value == StateResearching) {
		owner = strings.TrimSpace(owner)
		if (value == StateImplementing || hasOwner) && (!hasOwner || !validStateText(owner, 256)) {
			p.Add("%s: required, 1-256 UTF-8 bytes after trimming, without control characters", cmd.At("owner"))
		}
		var err error
		eta, err = strconv.ParseInt(etaText, 10, 64)
		if (value == StateImplementing || hasETA) && (!hasETA || etaText == "" || strings.ContainsFunc(etaText, func(r rune) bool { return r < '0' || r > '9' }) || err != nil || eta < 1 || eta > maxETAMinutes) {
			p.Add("%s: required positive decimal integer, at most %d", cmd.At("eta_minutes"), maxETAMinutes)
		}
	} else if hasOwner || hasETA {
		p.Add("%s: owner and eta_minutes apply only to implementing or researching", cmd.Label())
	}
	on, hasOn := cmd.Attr("on")
	var targets []string
	if hasOn {
		if value != StateWaiting {
			p.Add("%s: on applies only to waiting", cmd.At("on"))
		} else if topicOK {
			targets = normalizeWaitingOn(p, work, cmd, topic, on)
		}
	}
	if !topicOK || !valueOK {
		return
	}
	if !work.topicKnown(topic) || work.topicClosed(topic) {
		p.Add("%s: state requires a known open topic %q; accepted content or item activity must create/reopen it first", cmd.Label(), topic)
		return
	}
	prior := work.TopicStates()[topic]
	if prior.Diagnostic != nil && prior.Diagnostic.Code == "unsupported" {
		p.Add("%s: topic %q has unsupported state metadata at %s; state mutation requires supported code", cmd.Label(), topic, prior.Diagnostic.Entry)
		return
	}
	if len(p.List) != before {
		return
	}
	if prior.State != nil && prior.State.Value == value {
		if value == StateImplementing && (prior.State.Run.Owner != owner || prior.State.Run.ETAMinutes != eta) {
			p.Add("%s: implementing owner/ETA differs; change ETA with wb:eta, or explicitly exit/re-enter to replace the executor", cmd.Label())
		}
		if value == StateWaiting && !slices.Equal(work.waitingDeclarations()[topic].Targets, targets) {
			if _, ok := stateTimestamp(now); !ok {
				p.Add("%s: server time is outside UTC RFC3339Nano bounds", cmd.Label())
				return
			}
			work.appendEntry(topic, Entry{Kind: EntrySystem, Text: "waiting on changed: " + strings.Join(targets, " "), WaitingOn: waitingPayload(targets)}, now)
		}
		if value != StateResearching || prior.State.Owner == owner && prior.State.ETAMinutes == eta {
			return
		}
	}
	if _, ok := stateTimestamp(now); !ok {
		p.Add("%s: server time is outside UTC RFC3339Nano bounds", cmd.Label())
		return
	}
	r := topicStateRecord{V: 1, Op: "set", Value: value}
	if value == StateResearching {
		r.Owner, r.ETAMinutes = owner, eta
	}
	if prior.State != nil {
		r.From = prior.State.Value
		if prior.State.Run != nil {
			r.Run = prior.State.Run
			elapsed := runElapsed(r.Run, now)
			r.ElapsedMS = &elapsed
		}
	}
	if value == StateImplementing {
		if _, ok := stateDeadline(now, eta); !ok {
			p.Add("%s: implementing start/deadline is outside UTC RFC3339Nano bounds", cmd.Label())
			return
		}
		start, _ := stateTimestamp(now)
		r.Run = &TopicRun{ID: fmt.Sprintf("e%d", work.EntrySeq+1), StartedAt: start, Owner: owner, InitialETAMinutes: eta, ETAMinutes: eta}
	}
	var waitingOn json.RawMessage
	if value == StateWaiting && len(targets) > 0 {
		waitingOn = waitingPayload(targets)
	}
	work.appendStateEventWaiting(topic, r, "Topic state: "+stateTransitionText(r), now, waitingOn)
}

func runElapsed(run *TopicRun, now time.Time) int64 {
	start, _ := time.Parse(time.RFC3339Nano, run.StartedAt)
	return max(int64(0), now.UTC().UnixMilli()-start.UnixMilli())
}

func stateTransitionText(r topicStateRecord) string {
	text := r.Value
	if r.Op == "reset" {
		text = "cleared"
	}
	if r.From != "" {
		text = r.From + " -> " + text
	}
	if r.Owner != "" {
		text += "; research owner " + r.Owner
	}
	if r.ETAMinutes != 0 {
		text += fmt.Sprintf("; research estimate %d minutes (informational)", r.ETAMinutes)
	}
	if r.Run != nil {
		text += fmt.Sprintf("; owner %s; estimate %d minutes (initial %d)", r.Run.Owner, r.Run.ETAMinutes, r.Run.InitialETAMinutes)
		if r.ElapsedMS != nil {
			text += fmt.Sprintf("; actual %d ms", *r.ElapsedMS)
		}
	}
	return text
}

func (s *State) appendStateEvent(topic string, r topicStateRecord, text string, now time.Time) {
	s.appendStateEventWaiting(topic, r, text, now, nil)
}

// appendStateEventWaiting appends a state event carrying its waiting
// declaration, built before the append so no entry is patched afterward.
func (s *State) appendStateEventWaiting(topic string, r topicStateRecord, text string, now time.Time, waitingOn json.RawMessage) {
	if r.Run != nil {
		run := *r.Run
		run.DeadlineAt = "" // derived projection is never persisted as authority
		r.Run = &run
	}
	data, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	s.appendEntry(topic, Entry{Kind: EntrySystem, Text: text, TopicState: data, WaitingOn: waitingOn}, now)
}

func (s *State) closeStateEvent(topic, text string, now time.Time) {
	r := topicStateRecord{V: 1, Op: "reset"}
	prior := s.TopicStates()[topic]
	if prior.State != nil {
		r.From, r.Run = prior.State.Value, prior.State.Run
		if r.Run != nil {
			elapsed := runElapsed(r.Run, now)
			r.ElapsedMS = &elapsed
		}
	}
	if r.Run != nil {
		text += "; " + stateTransitionText(r)
	}
	s.appendStateEvent(topic, r, text, now)
}

// WaitingReadyCandidate is one ticket:<stem> waiting target that may earn a
// waiting_ready_unstarted warning: the topic is waiting, not closed, has no
// open item, and the stem's ticket sits in ready/ by the stat-based
// TicketResolver status. Apply collects candidates under the board lock;
// whether the ticket's work has started is decided afterwards, outside every
// board lock, by WaitingReadyUnstartedWarning.
type WaitingReadyCandidate struct {
	// Topic is the raw topic key; Label is its display label.
	Topic, Label string
	Stem         string
	// BoardStarted is the board's own evidence that work started: an open
	// implementing topic links the stem. It decides when no lease is known.
	BoardStarted bool
}

// structuralWarnings returns the response-only structural warning lines and
// the waiting_ready_unstarted candidates, sorted by topic key then target
// order. tickets may be nil (no candidates); it is consulted only for the
// status of ticket targets of waiting topics with no open item.
func (s *State) structuralWarnings(tickets TicketResolver) ([]string, []WaitingReadyCandidate) {
	fold := foldTopicStateEventsMode(s.stateEvents(), tickets != nil, false)
	states := fold.states
	var discussing, waiting, implementingTopics []string
	implementing := false
	for topic, view := range states {
		if s.topicClosed(topic) || view.State == nil {
			continue
		}
		switch view.State.Value {
		case StateImplementing:
			implementing = true
			implementingTopics = append(implementingTopics, topic)
		case StateWaiting:
			waiting = append(waiting, topic)
		case StateDiscussing:
			if !s.topicHasOpenItem(topic) {
				discussing = append(discussing, topic)
			}
		}
	}
	// names rewrites its argument in place; the ticket check needs raw keys.
	waitingKeys := slices.Clone(waiting)
	names := func(topics []string) string {
		sort.Strings(topics)
		for i, topic := range topics {
			topics[i] = fmt.Sprintf("%q", s.TopicLabel(topic))
		}
		return strings.Join(topics, ", ")
	}
	var warnings []string
	if len(discussing) > 0 {
		warnings = append(warnings, "discussing_without_open_items: "+names(discussing))
	}
	if len(waiting) > 0 && !implementing {
		warnings = append(warnings, "waiting_without_implementing: "+names(waiting))
	}
	var candidates []WaitingReadyCandidate
	if tickets != nil {
		candidates = s.waitingReadyCandidates(tickets, waitingKeys, fold.waiting, implementingTopics)
	}
	return warnings, candidates
}

// waitingReadyCandidates collects the ticket targets of waiting topics with no
// open item whose ticket is ready. Status lookups are bounded to those
// targets and memoized per stem; no lease is consulted here.
func (s *State) waitingReadyCandidates(tickets TicketResolver, waiting []string, decls map[string]waitingDeclaration, implementing []string) []WaitingReadyCandidate {
	ready := map[string]bool{}
	isReady := func(stem string) bool {
		v, ok := ready[stem]
		if !ok {
			status, found := tickets.TicketStatus(stem)
			v = found && status == TicketReady
			ready[stem] = v
		}
		return v
	}
	boardStarted := func(stem string) bool {
		for _, topic := range implementing {
			if i := s.topicDocIndex(topic); i >= 0 && slices.Contains(s.Topics[i].Tickets, stem) {
				return true
			}
		}
		return false
	}
	sort.Strings(waiting)
	var out []WaitingReadyCandidate
	for _, topic := range waiting {
		if s.topicHasOpenItem(topic) {
			continue
		}
		for _, token := range decls[topic].Targets {
			if stem, ok := strings.CutPrefix(token, "ticket:"); ok && isReady(stem) {
				out = append(out, WaitingReadyCandidate{Topic: topic, Label: s.TopicLabel(topic), Stem: stem, BoardStarted: boardStarted(stem)})
			}
		}
	}
	return out
}

// WaitingReadyUnstartedWarning renders the waiting_ready_unstarted structural
// warning line for candidates (as Outcome.WaitingReady orders them), "" when
// no candidate's ticket is unstarted. A stem counts as started when leases
// reports it known and started, else by the candidate's BoardStarted
// evidence; leases may be nil. Each stem is resolved once per call. Hosts
// call it after the board locks are released, so leases may do bounded
// cache reads.
func WaitingReadyUnstartedWarning(candidates []WaitingReadyCandidate, leases TicketLeaseResolver) string {
	memo := map[string]bool{}
	started := func(c WaitingReadyCandidate) bool {
		v, ok := memo[c.Stem]
		if !ok {
			known := false
			if leases != nil {
				v, known = leases.TicketStarted(c.Stem)
			}
			if !known {
				v = c.BoardStarted
			}
			memo[c.Stem] = v
		}
		return v
	}
	var parts []string
	for i := 0; i < len(candidates); {
		j := i
		var stems []string
		for ; j < len(candidates) && candidates[j].Topic == candidates[i].Topic; j++ {
			if !started(candidates[j]) {
				stems = append(stems, "ticket:"+candidates[j].Stem)
			}
		}
		if len(stems) > 0 {
			parts = append(parts, fmt.Sprintf("%q (%s)", candidates[i].Label, strings.Join(stems, ", ")))
		}
		i = j
	}
	if len(parts) == 0 {
		return ""
	}
	return "waiting_ready_unstarted: " + strings.Join(parts, ", ")
}
