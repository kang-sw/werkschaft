// Entry and retention decoder immediately before reply pairing (9783f7742).
package pre_pairing

import "encoding/json"

type Entry struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	PanelID string `json:"panel_id,omitempty"`
	// PanelName binds a topic-local name in retained immutable history. Legacy
	// id-only versions may omit it; the binding survives those reposts.
	PanelName string `json:"panel_name,omitempty"`
	// LegacyContent binds the fixed body/edit panel across old writer saves.
	LegacyContent bool   `json:"legacy_content,omitempty"`
	ItemID        int    `json:"item_id,omitempty"`
	Recap         string `json:"recap,omitempty"`
	Text          string `json:"text,omitempty"`
	Role          string `json:"role,omitempty"`
	About         string `json:"about,omitempty"`
	At            string `json:"at"`
	Imported      bool   `json:"imported,omitempty"`
	// TopicState is immutable machine metadata, parsed separately from Text.
	TopicState       json.RawMessage `json:"topic_state,omitempty"`
	TopicRelation    json.RawMessage `json:"topic_relation,omitempty"`
	AgentEvent       json.RawMessage `json:"agent_event,omitempty"`
	BoardNotice      json.RawMessage `json:"board_notice,omitempty"`
	WaitingOn        json.RawMessage `json:"waiting_on,omitempty"`
	UnblockedReceipt json.RawMessage `json:"unblocked_receipt,omitempty"`
	// Display-only batch provenance. Raw inputs distinguishes activation []
	// from an unstamped batch; none of these fields is model authority.
	Inputs       json.RawMessage `json:"inputs,omitempty"`
	InputsFloor  string          `json:"inputs_floor,omitempty"`
	Seq          int             `json:"seq,omitempty"`
	AnswerSentAt int64           `json:"answer_sent_at,omitempty"`
	Mockup       *MockupMeta     `json:"mockup,omitempty"`
	unknown      map[string]json.RawMessage
}

type MockupMeta struct {
	Root   string `json:"root"`
	SHA256 string `json:"sha256"`
}

type entryJSON Entry

func (e *Entry) UnmarshalJSON(data []byte) error {
	var known entryJSON
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, key := range []string{"id", "kind", "panel_id", "panel_name", "legacy_content", "item_id", "recap", "text", "role", "about", "at", "imported", "topic_state", "board_notice", "agent_event", "topic_relation", "waiting_on", "unblocked_receipt", "inputs", "inputs_floor", "seq", "answer_sent_at", "mockup"} {
		delete(fields, key)
	}
	*e = Entry(known)
	if len(fields) != 0 {
		e.unknown = fields
	}
	return nil
}

func (e Entry) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal(entryJSON(e))
	if err != nil || len(e.unknown) == 0 {
		return data, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for key, value := range e.unknown {
		if _, known := fields[key]; !known {
			fields[key] = value
		}
	}
	return json.Marshal(fields)
}
