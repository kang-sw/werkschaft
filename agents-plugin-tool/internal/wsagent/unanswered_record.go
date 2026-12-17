package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const unansweredBodyPrefix = "unanswered_body_"

// Record deltas replace whole top-level members. Keep a body stable across
// acceptance, reordering and cut checkpoints, independent of the header.
type unansweredBody struct {
	InboxIDs  []string      `json:"inbox_ids,omitempty"`
	Queued    []QueuedInput `json:"queued,omitempty"`
	Mail      string        `json:"mail,omitempty"`
	Legend    string        `json:"legend,omitempty"`
	AfterHead bool          `json:"after_head,omitempty"`
	Text      *string       `json:"text,omitempty"`
}

func (in *unansweredInput) body() unansweredBody {
	b := unansweredBody{InboxIDs: in.InboxIDs, Queued: in.Queued, Mail: in.Mail}
	if in.Text == in.Mail {
		return b
	}
	// The standard legend precedes the mail or follows its batch head.
	// Save only the insertion. Custom renderers may need the exact text.
	if in.Mail != "" && len(in.Text) > len(in.Mail) {
		extra := len(in.Text) - len(in.Mail)
		if strings.HasSuffix(in.Text, in.Mail) {
			b.Legend = in.Text[:extra]
			return b
		}
		if i := strings.Index(in.Mail, "\n\n"); i >= 0 &&
			in.Text[:i] == in.Mail[:i] && in.Text[i+extra:] == in.Mail[i:] {
			b.Legend, b.AfterHead = in.Text[i:i+extra], true
			return b
		}
	}
	text := in.Text
	b.Text = &text
	return b
}

// Build the wire header on a private copy. The input ID stays stable even
// when receipt order differs from submission order.
func (j *unansweredJournal) marshalRecord(members map[string]json.RawMessage) ([]byte, error) {
	out := make(map[string]any, len(members)+1+len(j.Entries))
	for key, raw := range members {
		out[key] = raw
	}
	header := *j
	header.Entries = slices.Clone(j.Entries)
	for i := range header.Entries {
		in := &header.Entries[i]
		key := unansweredBodyPrefix + in.ID
		if _, exists := out[key]; exists {
			return nil, fmt.Errorf("duplicate unanswered input body %q", key)
		}
		out[key] = in.body()
		in.BodyKey = key
		in.InboxIDs, in.Queued, in.Mail, in.Text = nil, nil, "", ""
	}
	out["unanswered_inputs"] = &header
	return json.Marshal(out)
}

// Called only on freshly decoded values. Consume each reference once before
// Record.UnmarshalJSON discards any unreferenced bodies.
func (j *unansweredJournal) restoreBodies(members map[string]json.RawMessage) error {
	for i := range j.Entries {
		in := &j.Entries[i]
		key := in.BodyKey
		if key == "" {
			continue // Previous records stored the payload inline.
		}
		if key != unansweredBodyPrefix+in.ID {
			return fmt.Errorf("invalid unanswered input body key %q", key)
		}
		var b *unansweredBody
		if err := json.Unmarshal(members[key], &b); err != nil {
			return fmt.Errorf("decode unanswered input body %q: %w", key, err)
		}
		if b == nil {
			return fmt.Errorf("missing unanswered input body %q", key)
		}
		in.BodyKey, in.InboxIDs, in.Queued, in.Mail = "", b.InboxIDs, b.Queued, b.Mail
		if b.Text != nil {
			in.Text = *b.Text
		} else if b.AfterHead {
			at := strings.Index(b.Mail, "\n\n")
			if at < 0 {
				return fmt.Errorf("missing mail head in unanswered input body %q", key)
			}
			in.Text = b.Mail[:at] + b.Legend + b.Mail[at:]
		} else {
			in.Text = b.Legend + b.Mail
		}
		delete(members, key)
	}
	return nil
}
