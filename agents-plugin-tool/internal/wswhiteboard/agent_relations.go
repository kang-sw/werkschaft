package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// AgentEvent is immutable relation or lifecycle evidence on a system entry.
// Turn identity includes the holder because its sequence restarts on revive.
type AgentEvent struct {
	V            int    `json:"v"`
	ReplyID      string `json:"reply_id"`
	Kind         string `json:"kind"`
	Role         string `json:"role,omitempty"`
	HolderID     string `json:"holder_id,omitempty"`
	TurnStartSeq uint64 `json:"turn_start_seq,omitempty"`
	OpenGen      uint64 `json:"open_gen,omitempty"`
}

var relatedAgentID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

func validAgentRole(role string) bool {
	return utf8.ValidString(role) && utf8.RuneCountInString(role) <= 64 &&
		!strings.ContainsFunc(role, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' })
}

func parseAgentEvent(e Entry) (AgentEvent, bool) {
	var a AgentEvent
	if e.Kind != EntrySystem || json.Unmarshal(e.AgentEvent, &a) != nil || a.V != 1 ||
		!relatedAgentID.MatchString(a.ReplyID) || !validAgentRole(a.Role) {
		return a, false
	}
	return a, slices.Contains([]string{"add", "remove", "started", "completed", "failed", "closed"}, a.Kind)
}

func orderedAgentEntries(doc TopicDoc) []Entry {
	count := 0
	sorted := true
	prevSeq := 0
	for i := range doc.Entries {
		e := &doc.Entries[i]
		if e.Kind != EntrySystem || (len(e.AgentEvent) == 0 && len(e.TopicRelation) == 0) {
			continue
		}
		seq := folderNumber(e.ID, "e")
		if count > 0 && seq < prevSeq {
			sorted = false
		}
		prevSeq = seq
		count++
	}
	if count == 0 {
		return nil
	}
	entries := make([]Entry, 0, count)
	for i := range doc.Entries {
		e := &doc.Entries[i]
		if e.Kind == EntrySystem && (len(e.AgentEvent) > 0 || len(e.TopicRelation) > 0) {
			entries = append(entries, *e)
		}
	}
	if !sorted {
		slices.SortStableFunc(entries, func(a, b Entry) int { return folderNumber(a.ID, "e") - folderNumber(b.ID, "e") })
	}
	return entries
}

func topicAgentRelations(doc TopicDoc) map[string]string {
	out := map[string]string{}
	for _, e := range orderedAgentEntries(doc) {
		if a, ok := parseAgentEvent(e); ok {
			switch a.Kind {
			case "add":
				out[a.ReplyID] = a.Role
			case "remove":
				delete(out, a.ReplyID)
			}
		}
	}
	return out
}

func (s *State) appendAgentEvent(topic string, a AgentEvent, text string, now time.Time) {
	a.V = 1
	raw, _ := json.Marshal(a)
	s.appendEntry(topic, Entry{Kind: EntrySystem, Text: text, AgentEvent: raw}, now)
}

// applyRelate returns a topic only when it appends an agent link event.
func applyRelate(p *problems, work *State, cmd command, topicOf topicResolver, env Env) (linkedTopic string) {
	topic, ok := topicOf(cmd)
	if !ok {
		return
	}
	if applyReference(p, work, cmd, topic, env) {
		return
	}
	agent, _ := cmd.Attr("agent")
	reply, prefixed := strings.CutPrefix(agent, "id:")
	role, _ := cmd.Attr("role")
	action, _ := cmd.Attr("action")
	if cmd.Tag == "wb:unrelate" {
		action = "remove"
	}
	if action == "" {
		action = "add"
	}
	if !prefixed || !relatedAgentID.MatchString(reply) {
		p.Add("%s: agent must be id:<reply-id>; got %q", cmd.Label(), agent)
		return
	}
	if !validAgentRole(role) {
		p.Add("%s: role must be a single-line label of at most 64 characters", cmd.Label())
		return
	}
	if action != "add" && action != "remove" {
		p.Add("%s: action must be add or remove", cmd.Label())
		return
	}
	if action == "add" && (env.RelatableAgent == nil || !env.RelatableAgent(reply)) {
		p.Add("%s: agent %s is not a descendant of this board's lead", cmd.Label(), agent)
		return
	}
	relations := map[string]string{}
	if i := work.topicDocIndex(topic); i >= 0 {
		relations = topicAgentRelations(work.Topics[i])
	}
	old, exists := relations[reply]
	if action == "remove" && !exists {
		p.Add("%s: agent %s is not related to this topic", cmd.Label(), agent)
		return
	}
	if action == "add" && exists && old == role {
		return
	}
	if action == "remove" {
		role = old
	}
	label := agent
	if role != "" {
		label += " (" + role + ")"
	}
	work.appendAgentEvent(topic, AgentEvent{ReplyID: reply, Kind: action, Role: role}, "Related agent "+label+": "+action+".", env.Now)
	return topic
}

// AgentResolver reads live agent state supplied by the host, without store I/O.
type AgentResolver interface {
	AgentStatus(replyID string) (AgentBadge, bool)
}

// AgentBadge is a related hosted conversation's render-time state.
type AgentBadge struct {
	ReplyID, Role, Status, Label, Model, Tier string
	Holding, Alive                            bool
}

func agentBadges(doc TopicDoc, resolver AgentResolver) []AgentBadge {
	return agentBadgesFor(topicAgentRelations(doc), resolver)
}

func agentBadgesFor(relations map[string]string, resolver AgentResolver) []AgentBadge {
	ids := make([]string, 0, len(relations))
	for id := range relations {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []AgentBadge
	for _, id := range ids {
		badge := AgentBadge{Status: "unknown"}
		if resolver != nil {
			if found, ok := resolver.AgentStatus(id); ok {
				badge = found
			}
		}
		if !slices.Contains([]string{"running", "done", "failed", "closed"}, badge.Status) {
			badge.Status = "unknown"
		}
		badge.ReplyID, badge.Role = id, relations[id]
		out = append(out, badge)
	}
	return out
}

func (a AgentBadge) StateLabel() string {
	if a.Status == "done" {
		if a.Holding && a.Alive {
			return "idle"
		}
		if a.Alive {
			return "done · alive"
		}
	}
	if a.Status == "unknown" {
		return "unavailable"
	}
	return a.Status
}

// TopicAgentLink is one explicit <wb:relate> link attached to a topic.
type TopicAgentLink struct {
	ReplyID string
	Role    string
}

// TopicAgentRelations projects the board's resident <wb:relate> links as
// topic -> sorted []TopicAgentLink without reading SQLite. Returns nil when
// the board is closed or has no links.
func (b *BoardDB) TopicAgentRelations() map[string][]TopicAgentLink {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	var out map[string][]TopicAgentLink
	for id, topics := range b.agentRelationsLocked().topics {
		for topic, role := range topics {
			if out == nil {
				out = map[string][]TopicAgentLink{}
			}
			out[topic] = append(out[topic], TopicAgentLink{ReplyID: id, Role: role})
		}
	}
	for topic := range out {
		slices.SortFunc(out[topic], func(a, b TopicAgentLink) int { return strings.Compare(a.ReplyID, b.ReplyID) })
	}
	return out
}

type agentRelationIndex struct {
	full   bool
	topics map[string]map[string]string // reply -> topic -> role
	seen   map[string]map[string]bool   // topic -> transition key
}

func agentEventKey(a AgentEvent) string {
	if a.Kind == "closed" {
		return fmt.Sprintf("%s/close/%d", a.ReplyID, a.OpenGen)
	}
	return fmt.Sprintf("%s/%s/%d/%s", a.ReplyID, a.HolderID, a.TurnStartSeq, a.Kind)
}

func (b *BoardDB) agentRelationsLocked() *agentRelationIndex {
	if b.agentIndex != nil && b.agentIndexRevision == b.generation {
		return b.agentIndex
	}
	index := &agentRelationIndex{full: b.full, topics: map[string]map[string]string{}, seen: map[string]map[string]bool{}}
	for _, doc := range b.state.Topics {
		relations := topicAgentRelations(doc)
		if !b.full && b.display != nil {
			relations = b.display.Topics[doc.Name].Facts.Agents
		}
		for id, role := range relations {
			if index.topics[id] == nil {
				index.topics[id] = map[string]string{}
			}
			index.topics[id][doc.Name] = role
		}
		index.seen[doc.Name] = map[string]bool{}
		for _, e := range doc.Entries {
			if a, ok := parseAgentEvent(e); ok && a.Kind != "add" && a.Kind != "remove" {
				index.seen[doc.Name][agentEventKey(a)] = true
			}
		}
	}
	b.agentIndex, b.agentIndexRevision = index, b.generation
	return index
}

// HasRelatedAgent checks only resident state, including after import/reload.
func (b *BoardDB) HasRelatedAgent(reply string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.closed && len(b.agentRelationsLocked().topics[reply]) > 0
}

// RecordAgentLifecycle appends once per related open topic. No relation,
// duplicate, and closed-topic paths perform zero filesystem operations.
func (b *BoardDB) RecordAgentLifecycle(a AgentEvent, now time.Time) error {
	if !slices.Contains([]string{"started", "completed", "failed", "closed"}, a.Kind) {
		return fmt.Errorf("unknown agent lifecycle %q", a.Kind)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return fmt.Errorf("whiteboard board DB is closed")
	}
	// Check resident relations before forcing a full SQLite hydration:
	// unrelated agents and agents linked only to closed topics touch zero I/O.
	if len(b.agentRelationsLocked().topics[a.ReplyID]) == 0 {
		return nil
	}
	if !b.full {
		hasOpen := false
		for topic := range b.agentRelationsLocked().topics[a.ReplyID] {
			if !b.state.topicClosed(topic) {
				hasOpen = true
				break
			}
		}
		if !hasOpen {
			return nil
		}
	}
	if err := b.ensureFullLocked(); err != nil {
		return err
	}
	// A partial index contains links only, not lifecycle dedup evidence.
	if b.agentIndex != nil && !b.agentIndex.full {
		b.agentIndex = nil
	}
	index := b.agentRelationsLocked()
	key := agentEventKey(a)
	var topics []string
	for topic := range index.topics[a.ReplyID] {
		if !b.state.topicClosed(topic) && !index.seen[topic][key] {
			topics = append(topics, topic)
		}
	}
	if len(topics) == 0 {
		return nil
	}
	slices.Sort(topics)
	return b.updateLockedCoW(func(work *State) error {
		for _, topic := range topics {
			event := a
			event.Role = index.topics[a.ReplyID][topic]
			label := "id:" + a.ReplyID
			if event.Role != "" {
				label += " (" + event.Role + ")"
			}
			text := map[string]string{"started": "run started", "completed": "turn completed", "failed": "turn failed", "closed": "session closed"}[a.Kind]
			work.appendAgentEvent(topic, event, "Related agent "+label+": "+text+".", now)
		}
		work.Seq++
		return nil
	})
}

// RelatedAgents returns the resident relation index's IDs without copying board history.
func (b *BoardDB) RelatedAgents() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	var ids []string
	for id := range b.agentRelationsLocked().topics {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
