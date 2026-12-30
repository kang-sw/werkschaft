package wsinbox

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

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
// Quote is the bounded text the user typed, on one line. It is empty when the
// user typed none: each action then stands on its own RequestLine.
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

const (
	maxIncarnationBytes = 200
	maxStagedQuoteRunes = 500
)

// RequestLine is the one line that tells the agent what the user did. An
// explicit rubber-stamp ON or OFF is worded as the user's activation, but the
// line is rendered before anyone knows whether the action applied, so it is no
// proof: the Lead still verifies committed ON before acting on its own. Any
// other action reads as a request. A kind this binary does not know still gets
// a line, so its message is never taken for an empty one.
func (a StagedAction) RequestLine() string {
	// Quote escapes line breaks and control characters, the escaper markup.
	topic := " for whiteboard topic " + strconv.Quote(a.Topic)
	var text string
	switch {
	case a.Kind == ActionTopicRubberStamp && a.On != nil && *a.On:
		text = "User activated rubber-stamp ON" + topic + " — autonomously proceed with low-risk decisions until turned OFF"
	case a.Kind == ActionTopicRubberStamp && a.On != nil:
		text = "User deactivated rubber-stamp OFF" + topic + " — return to manual approval"
	default:
		what := "staged action " + strconv.Quote(a.Kind)
		if a.Kind == ActionTopicRubberStamp {
			what = "rubber-stamp"
		}
		if a.On != nil && *a.On {
			what += " ON"
		} else if a.On != nil {
			what += " OFF"
		}
		text = "User requested " + what + topic
	}
	return "[" + mentionTextEscaper.Replace(text) + "]"
}

func stagedActionBlock(actions []StagedAction) string {
	lines := make([]string, len(actions))
	for i, a := range actions {
		lines[i] = a.RequestLine()
	}
	return strings.Join(lines, "\n")
}

// StagedDelivery is what the caller that delivers this entry under id commits.
func (e Entry) StagedDelivery(id string) StagedDelivery {
	return StagedDelivery{EntryID: id, Actions: cloneStagedActions(e.StagedActions), Quote: e.typedQuote()}
}

// typedQuote is the user's own words from the first Part. A composer send
// stores its text there; any later Part is context the server added
// (SendRouterHandoff). Attachment blocks, board selections, page captures,
// command output and image markers are not the user's words.
func (e Entry) typedQuote() string {
	if len(e.Parts) == 0 || (len(e.Parts) > 1 && e.Parts[0] == RouterHandoffDefaultText) {
		return ""
	}
	text, _, _ := StripTextBlocks(e.Parts[0])
	var b strings.Builder
	for _, s := range ParseSelections(text) {
		if s.Selection != nil {
			b.WriteString(" " + s.Selection.Comment + " ")
			continue
		}
		for _, c := range ParseCaptures(s.Text) {
			if c.Capture != nil {
				continue
			}
			for _, u := range ParseUserCommands(c.Text) {
				if u.Command == nil {
					b.WriteString(u.Text)
				}
			}
		}
	}
	quote := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, imageMarkerPattern.ReplaceAllString(b.String(), ""))
	quote = strings.Join(strings.Fields(quote), " ")
	if runes := []rune(quote); len(runes) > maxStagedQuoteRunes {
		quote = string(runes[:maxStagedQuoteRunes-1]) + "…"
	}
	return quote
}

// cloneStagedActions detaches the desired states too, so no caller can flip
// an action after it was checked.
func cloneStagedActions(actions []StagedAction) []StagedAction {
	out := slices.Clone(actions)
	for i, a := range out {
		if a.On != nil {
			on := *a.On
			out[i].On = &on
		}
	}
	return out
}

// normalizeStagedActions checks each action and keeps one per kind and topic:
// a later one replaces an earlier one, since each states a desired state.
func normalizeStagedActions(actions []StagedAction) ([]StagedAction, error) {
	if len(actions) > maxTopics {
		return nil, fmt.Errorf("%w: more than %d staged actions", ErrInvalid, maxTopics)
	}
	var out []StagedAction
	for _, a := range cloneStagedActions(actions) {
		a.Topic = strings.TrimSpace(a.Topic)
		if a.Kind != ActionTopicRubberStamp {
			return nil, fmt.Errorf("%w: staged action kind %.64q", ErrInvalid, a.Kind)
		}
		if a.Topic == "" || len(a.Topic) > maxTopicLen || strings.ContainsFunc(a.Topic, unicode.IsControl) {
			return nil, fmt.Errorf("%w: staged action topic %.200q", ErrInvalid, a.Topic)
		}
		if a.On == nil {
			return nil, fmt.Errorf("%w: staged action for topic %q names no state", ErrInvalid, a.Topic)
		}
		if len(a.Incarnation) > maxIncarnationBytes || strings.ContainsFunc(a.Incarnation, unicode.IsControl) {
			return nil, fmt.Errorf("%w: staged action board incarnation", ErrInvalid)
		}
		same := func(b StagedAction) bool { return b.Kind == a.Kind && b.Topic == a.Topic }
		if i := slices.IndexFunc(out, same); i >= 0 {
			out[i] = a
			continue
		}
		out = append(out, a)
	}
	return out, nil
}
