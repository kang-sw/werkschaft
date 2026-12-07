package wswhiteboard

import (
	"encoding/json"
	"sort"
)

// AuditDetailRequest names one record a board-audit pass needs verbatim:
// entry eN, panel pN (latest) or eN (exact version), or topic_logs for a topic
// name or label. Before is set by the daemon, never by the model: topic_logs
// then returns only logs older than that eN (the snapshot's history window).
type AuditDetailRequest struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Before string `json:"-"`
}

const (
	AuditDetailMaxRequests = 8
	auditDetailBudget      = 32 << 10
	auditDetailText        = 8192
	auditDetailLogText     = 4096
	auditDetailTopicLogs   = 40
	auditDetailMinText     = 256
)

type auditDetail struct {
	Kind        string       `json:"kind"`
	ID          string       `json:"id"`
	Topic       string       `json:"topic,omitempty"`
	Entries     []auditEntry `json:"entries,omitempty"`
	OmittedLogs int          `json:"omitted_logs,omitempty"`
	Error       string       `json:"error,omitempty"`
}

type auditDetailDocument struct {
	Trust     string        `json:"trust"`
	Revision  uint64        `json:"revision"`
	Details   []auditDetail `json:"details"`
	Truncated bool          `json:"truncated,omitempty"`
}

// AuditDetails answers a board audit's bounded second-pass drill-down from the
// held memory authority: zero file or SQL operations and zero writes. Topic
// limits lookups to that open topic; empty admits any open topic. Requests past
// AuditDetailMaxRequests or the byte budget are reported, never fetched; an
// unknown, closed or out-of-scope record answers an error entry.
func (b *BoardDB) AuditDetails(topic string, reqs []AuditDetailRequest) ([]byte, uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	revision := uint64(b.generation)
	if b.closed {
		return nil, revision, ErrAuditBoardClosed
	}
	if err := b.ensureFullLocked(); err != nil {
		return nil, revision, err
	}
	s := b.state
	if s != nil && topic != "" {
		topic = s.resolveTopic(topic)
	}
	doc := auditDetailDocument{Trust: auditTrust, Revision: revision, Details: []auditDetail{}}
	c := &auditClipper{}
	used := 0
	for i, r := range reqs {
		d := auditDetail{Kind: r.Kind, ID: r.ID}
		switch {
		case i >= AuditDetailMaxRequests:
			d.Error = "request limit reached"
		case auditDetailBudget-used < auditDetailMinText:
			d.Error = "detail budget exhausted"
		default:
			used += s.auditDetail(&d, r, topic, c, auditDetailBudget-used)
		}
		doc.Details = append(doc.Details, d)
	}
	doc.Truncated = c.truncated
	data, err := json.Marshal(doc)
	return data, revision, err
}

// auditDetail fills d and returns the bytes it consumed of the remaining budget.
func (s *State) auditDetail(d *auditDetail, r AuditDetailRequest, scope string, c *auditClipper, remaining int) int {
	var found Entry
	ok := false
	switch r.Kind {
	case "entry":
		if queryLocator(r.ID, "e") == 0 {
			d.Error = "invalid entry id"
			return 0
		}
		var q QueryEntry
		q, ok = findQueryEntry(s, r.ID)
		found, d.Topic = q.Entry, q.Topic
	case "panel":
		if queryLocator(r.ID, "p") != 0 && s != nil {
			for _, doc := range s.Topics {
				for _, e := range doc.Entries {
					if e.Kind == EntryPanel && e.PanelID == r.ID && (!ok || queryLocator(e.ID, "e") > queryLocator(found.ID, "e")) {
						found, d.Topic, ok = e, doc.Name, true
					}
				}
			}
		} else if queryLocator(r.ID, "e") != 0 {
			var q QueryEntry
			q, ok = findQueryEntry(s, r.ID)
			found, d.Topic = q.Entry, q.Topic
			ok = ok && found.Kind == EntryPanel
		} else {
			d.Error = "invalid panel id"
			return 0
		}
	case "topic_logs":
		if s != nil {
			d.Topic = s.resolveTopic(r.ID)
			ok = s.topicKnown(d.Topic)
		}
	default:
		d.Error = "unknown kind"
		return 0
	}
	if !ok {
		d.Topic, d.Error = "", "not found"
		return 0
	}
	// Scope first: an out-of-scope topic's name or state is never revealed.
	if scope != "" && d.Topic != scope {
		d.Topic, d.Error = "", "outside the audited topic"
		return 0
	}
	if s.topicClosed(d.Topic) {
		d.Entries, d.Error = nil, "topic is closed"
		return 0
	}
	if r.Kind != "topic_logs" {
		// The whole marshaled entry, structural fields included, is charged to
		// the budget: text shrinks until it fits, else the entry is refused.
		limit := min(auditDetailText, remaining-auditDetailMinText)
		for {
			probe := &auditClipper{}
			e := probe.entry(found, found.Text, limit, 512)
			raw, _ := json.Marshal(e)
			if len(raw) <= remaining {
				c.truncated = c.truncated || probe.truncated
				d.Entries = []auditEntry{e}
				return len(raw)
			}
			if limit <= 0 {
				c.truncated = true
				d.Error = "detail budget exhausted"
				return 0
			}
			limit = max(0, limit-(len(raw)-remaining)-32)
		}
	}
	var logs []Entry
	if idx := s.topicDocIndex(d.Topic); idx >= 0 {
		before := queryLocator(r.Before, "e")
		for _, e := range s.Topics[idx].Entries {
			if e.Kind != EntryPanel && (before == 0 || queryLocator(e.ID, "e") < before) {
				logs = append(logs, e)
			}
		}
	}
	sort.Slice(logs, func(i, j int) bool { return queryLocator(logs[i].ID, "e") > queryLocator(logs[j].ID, "e") })
	used := 0
	for n, e := range logs {
		v := c.entry(e, e.Text, auditDetailLogText, 1024)
		raw, _ := json.Marshal(v)
		if n >= auditDetailTopicLogs || used+len(raw) > remaining {
			d.OmittedLogs = len(logs) - n
			c.truncated = true
			break
		}
		used += len(raw)
		d.Entries = append(d.Entries, v)
	}
	// Newest-first selection, chronological presentation.
	for i, j := 0, len(d.Entries)-1; i < j; i, j = i+1, j-1 {
		d.Entries[i], d.Entries[j] = d.Entries[j], d.Entries[i]
	}
	return used
}
