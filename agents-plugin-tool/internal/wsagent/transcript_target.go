package wsagent

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

var _ wsdashboard.AgentWSKeyLookupHost = (*Runner)(nil)

// LookupReplyIDByWSKey resolves a ws session key to its conversation ReplyID
// across parked, resident and closed records. Unlike replyIDByWSKey it is a
// pure read: it never unparks or rehydrates a conversation, so a refused
// transcript target leaves no trace (wsdashboard.AgentWSKeyLookupHost).
func (r *Runner) LookupReplyIDByWSKey(wsKey string) (string, bool) {
	wsKey = strings.TrimSpace(wsKey)
	if wsKey == "" {
		return "", false
	}
	for _, rec := range r.parkedRecords() {
		if rec.WSKey == wsKey {
			return rec.ReplyID, true
		}
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	var closedID string
	for id, summary := range r.closedIndex {
		if summary.record().WSKey == wsKey {
			closedID = id
			break
		}
	}
	r.mu.Unlock()
	for _, c := range convs {
		if c.record().WSKey == wsKey {
			return c.id, true
		}
	}
	return closedID, closedID != ""
}
