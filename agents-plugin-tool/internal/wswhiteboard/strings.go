package wswhiteboard

import (
	"bytes"
	"encoding/json"
)

// AnyString visits the board's JSON string values without serializing its
// typed state. It stops as soon as match succeeds. Opaque entry metadata and
// retained future fields (including legacy replies) contribute values too;
// object keys have never been board-content citations.
func (s *State) AnyString(match func(string) bool) bool {
	if s == nil {
		return false
	}
	any := func(values ...string) bool {
		for _, value := range values {
			if match(value) {
				return true
			}
		}
		return false
	}
	if any(s.LastNudgeAt, s.StaleNudgeRevision, s.LoadedAt) || any(s.ClosedTopics...) {
		return true
	}
	for _, values := range []map[string]string{s.CloseResults, s.Labels} {
		for _, value := range values {
			if match(value) {
				return true
			}
		}
	}
	for i := range s.Topics {
		topic := &s.Topics[i]
		if any(topic.Name, topic.Body, topic.ChangedAt, topic.Recap, topic.RecapAt) || any(topic.Tickets...) {
			return true
		}
		for _, mark := range topic.Marks {
			if match(mark.Kind) {
				return true
			}
		}
		if proof := topic.BodyTimeProof; proof != nil {
			if proof.raw != nil {
				if rawAnyString(proof.raw, match) {
					return true
				}
			} else if any(proof.At, proof.Digest) {
				return true
			}
		}
		for j := range topic.Entries {
			entry := &topic.Entries[j]
			if any(entry.ID, entry.Kind, entry.PanelID, entry.PanelName, entry.Recap,
				entry.Text, entry.Role, entry.About, entry.ForPanel, entry.ForEntry,
				entry.At, entry.InputsFloor) {
				return true
			}
			if entry.Mockup != nil && any(entry.Mockup.Root, entry.Mockup.SHA256) {
				return true
			}
			for _, raw := range []json.RawMessage{entry.TopicState, entry.TopicRelation,
				entry.AgentEvent, entry.BoardNotice, entry.WaitingOn, entry.UnblockedReceipt, entry.Inputs} {
				if rawAnyString(raw, match) {
					return true
				}
			}
			for _, raw := range entry.unknown {
				if rawAnyString(raw, match) {
					return true
				}
			}
		}
	}
	for i := range s.Items {
		item := &s.Items[i]
		if any(item.Class, item.Topic, item.Title, item.Recommendation, item.Rationale,
			item.Status, item.Answer, item.AnswerQuote, item.AnsweredAt, item.ChangedAt,
			item.ReaskedAt) || any(item.Options...) || any(item.Links...) {
			return true
		}
	}
	return false
}

// Only opaque JSON needs decoding. Stream its leaves and ignore keys, without
// allocating a generic object graph or decoding unrelated fields after a hit.
func rawAnyString(raw json.RawMessage, match func(string) bool) bool {
	if len(raw) == 0 {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var visit func() (bool, error)
	visit = func() (bool, error) {
		token, err := decoder.Token()
		if err != nil {
			return false, err
		}
		switch token {
		case json.Delim('{'):
			for decoder.More() {
				if _, err := decoder.Token(); err != nil { // object key
					return false, err
				}
				if found, err := visit(); found || err != nil {
					return found, err
				}
			}
			_, err = decoder.Token()
		case json.Delim('['):
			for decoder.More() {
				if found, err := visit(); found || err != nil {
					return found, err
				}
			}
			_, err = decoder.Token()
		default:
			if value, ok := token.(string); ok {
				return match(value), nil
			}
		}
		return false, err
	}
	found, _ := visit()
	return found
}
