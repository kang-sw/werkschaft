package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
)

type auditSearchEvent struct {
	wsaudit.Envelope
	Origin wsauditstore.EventOrigin
}

// runStream uses the same matcher, line numbering, budget and lookahead as
// RAW search while retaining only the iterator's bounded page of envelopes.
func (s auditSearch) runStream(next func() (auditSearchEvent, bool, error), cursor *searchPos, done func() bool) (auditSearchAnswer, error) {
	ans := auditSearchAnswer{Hits: []auditHit{}}
	field, fromLine := 0, 1
	if cursor != nil {
		field, fromLine = cursor.Field, cursor.Line
	}
	// pending is the cursor after the n-th hit, issued once the lookahead
	// finds another hit.
	var pending *string
	// stopAt ends the scan early (budget, cancellation) at the first
	// unexamined position: the lookahead found no hit between the n-th hit
	// and here, so resuming here repeats no work.
	stopAt := func(ev *auditSearchEvent, field, line int) (auditSearchAnswer, error) {
		next := encodeSearchCursor(searchPos{Seq: ev.Seq, ID: ev.ID, Field: field, Line: line, Query: s.query, Revision: s.revision, Archived: s.includeArchived, Position: ev.Origin.Position})
		ans.Next = &next
		return ans, nil
	}
	scanned := 0
	for {
		event, ok, err := next()
		if err != nil {
			return ans, err
		}
		if !ok {
			break
		}
		ev := &event
		if done() {
			if pending != nil || len(ans.Hits) > 0 {
				return stopAt(ev, field, fromLine)
			}
			return ans, nil
		}
		if len(s.kinds) > 0 && !s.kinds[ev.Kind] {
			field, fromLine = 0, 1
			continue
		}
		for ; field <= 1; field, fromLine = field+1, 1 {
			name, body, trunc := wsaudit.FieldIn, ev.In, storedTrunc(&ev.Envelope, wsaudit.FieldIn)
			if field == 1 {
				name, body, trunc = wsaudit.FieldOut, ev.Out, storedTrunc(&ev.Envelope, wsaudit.FieldOut)
			}
			if body == "" {
				continue // nothing left to search here, whatever the budget
			}
			if scanned >= auditSearchBudget {
				return stopAt(ev, field, fromLine)
			}
			scanned += len(body)
			stop := false
			eachLine(body, trunc, func(no int, line string, seam int) bool {
				if no < fromLine {
					return true
				}
				start, end, ok := s.matchLine(line, seam)
				if !ok {
					return true
				}
				if pending != nil {
					ans.Next, stop = pending, true
					return false
				}
				text, clipped := excerpt(line, start, end)
				ans.Hits = append(ans.Hits, auditHit{
					Archived: ev.Origin.Archived, Generation: ev.Origin.Generation,
					EventID: ev.ID, Kind: ev.Kind, Field: name, LineNo: no, Line: text, Clipped: clipped,
					CallID: ev.CallID, ParentID: ev.ParentID,
				})
				if len(ans.Hits) == s.n {
					next := encodeSearchCursor(searchPos{Seq: ev.Seq, ID: ev.ID, Field: field, Line: no + 1, Query: s.query, Revision: s.revision, Archived: s.includeArchived, Position: ev.Origin.Position})
					pending = &next
				}
				return true
			})
			if stop {
				return ans, nil
			}
		}
		field, fromLine = 0, 1
	}
	return ans, nil
}
