package wsinbox

// ActionTopicRubberStamp sets a topic's approval mode to the requested state.
const ActionTopicRubberStamp = "topic_rubber_stamp"

// StagedAction travels with a composer message. Only the delivering caller
// can commit it. On distinguishes an explicit OFF from a missing decision.
type StagedAction struct {
	Kind        string `json:"kind"`
	Topic       string `json:"topic,omitempty"`
	On          *bool  `json:"on,omitempty"`
	Incarnation string `json:"incarnation,omitempty"`
}

// StagedDelivery binds actions to the claimed entry, after any steer rename.
// Quote is the bounded user text. An action-only entry uses its request line.
type StagedDelivery struct {
	EntryID string         `json:"entryId"`
	Actions []StagedAction `json:"actions"`
	Quote   string         `json:"quote,omitempty"`
}

// StagedActionFailure carries a reason code for localized page feedback.
// Retrying means an accepted revocation still needs its durable write.
type StagedActionFailure struct {
	EntryID  string `json:"entryId"`
	Topic    string `json:"topic"`
	On       bool   `json:"on"`
	Reason   string `json:"reason"`
	Retrying bool   `json:"retrying,omitempty"`
}
