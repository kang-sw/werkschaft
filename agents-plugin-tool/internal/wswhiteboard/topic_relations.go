package wswhiteboard

import (
	"encoding/json"
	"slices"
	"strings"
)

// TopicRelation is a non-blocking reference replayed from immutable history.
type TopicRelation struct {
	Label  string `json:"-"`
	Topic  string `json:"topic"`
	Role   string `json:"role,omitempty"`
	Remove bool   `json:"remove,omitempty"`
}

func topicRelations(doc TopicDoc) []TopicRelation {
	var out []TopicRelation
	for _, e := range orderedAgentEntries(doc) {
		var r TopicRelation
		if e.Kind != EntrySystem || json.Unmarshal(e.TopicRelation, &r) != nil || !stemPattern.MatchString(r.Topic) {
			continue
		}
		out = slices.DeleteFunc(out, func(old TopicRelation) bool { return old.Topic == r.Topic })
		if !r.Remove {
			out = append(out, r)
		}
	}
	return out
}
func applyReference(p *problems, work *State, cmd command, topic string, env Env) bool {
	target, value, count := "", "", 0
	for _, key := range []string{"agent", "ticket", "topic"} {
		if v, present := cmd.Attr(key); present {
			count++
			target, value = key, v
		}
	}
	if count != 1 || strings.TrimSpace(value) == "" {
		p.Add("%s: exactly one nonempty agent, ticket, or topic target is required", cmd.Label())
		return true
	}
	if target == "agent" {
		return false
	}
	role, hasRole := cmd.Attr("role")
	if (target == "ticket" && hasRole) || !validAgentRole(role) {
		p.Add("%s: role is allowed only for agent or topic references and must be a single-line label of at most 64 characters", cmd.Label())
		return true
	}
	action, _ := cmd.Attr("action")
	if action != "" && action != "add" && action != "remove" {
		p.Add("%s: action must be add or remove", cmd.Label())
		return true
	}
	remove := cmd.Tag == "wb:unrelate" || action == "remove"
	if target == "ticket" {
		if !ticketStemPattern.MatchString(value) {
			p.Add("%s: invalid ticket stem %q", cmd.Label(), value)
			return true
		}
		var tickets []string
		if i := work.topicDocIndex(topic); i >= 0 {
			tickets = slices.Clone(work.Topics[i].Tickets)
		}
		if remove {
			tickets = slices.DeleteFunc(tickets, func(v string) bool { return v == value })
		} else if !slices.Contains(tickets, value) {
			tickets = append(tickets, value)
		}
		work.setTopicTickets(topic, tickets)
		return true
	}
	if !stemPattern.MatchString(value) || value == topic {
		p.Add("%s: topic must be a valid stem other than the current topic", cmd.Label())
		return true
	}
	r := TopicRelation{Topic: value, Role: role, Remove: remove}
	if i := work.topicDocIndex(topic); i >= 0 {
		refs := topicRelations(work.Topics[i])
		index := slices.IndexFunc(refs, func(old TopicRelation) bool { return old.Topic == value })
		if (remove && index < 0) || (!remove && index >= 0 && refs[index].Role == role) {
			return true
		}
	} else if remove {
		return true
	}
	raw, _ := json.Marshal(r)
	work.appendEntry(topic, Entry{Kind: EntrySystem, Text: "Related topic: " + value + ".", TopicRelation: raw}, env.Now)
	return true
}

func (r TopicRelation) Anchor() string { return topicAnchor(r.Topic) }
