package wsdashboard

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
)

var _ auditViewer = (*fixtureAudit)(nil)
var _ auditViewer = (*wsauditstore.Store)(nil)

func (f *fixtureAudit) InventoryRevision() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var rev uint64
	for _, v := range f.views {
		rev += v.InventoryRevision
	}
	return rev
}

func (f *fixtureAudit) ReadPage(ctx context.Context, session string, q wsauditstore.EventReadQuery) (wsauditstore.EventPage, error) {
	v, err := f.View(ctx, session)
	if err != nil {
		return wsauditstore.EventPage{}, err
	}
	out := wsauditstore.EventPage{View: wsauditstore.View{Cut: v.Cut, HistoryUnknown: v.HistoryUnknown, InventoryRevision: v.InventoryRevision, ArchivedOmitted: v.ArchivedOmitted}, CursorFound: true, End: true}
	if q.WithContext {
		out.Context = v.Events
	}
	if q.EventID != "" {
		if i := indexOfID(v.Events, q.EventID); i >= 0 {
			out.Events = []wsaudit.Envelope{v.Events[i]}
		}
		return out, nil
	}
	if q.CallID != "" {
		for _, ev := range v.Events {
			if ev.CallID == q.CallID || ev.ParentID == q.CallID {
				out.Events = append(out.Events, ev)
			}
		}
		return out, nil
	}
	kinds := map[wsaudit.Kind]bool{}
	for _, k := range q.Kinds {
		kinds[k] = true
	}
	n := q.MaxRecords
	if n <= 0 {
		n = len(v.Events) + 1
	}
	page, err := pageEvents(v.Events, v.Cut, auditFilter{kinds: kinds, since: q.Since, until: q.Until}, auditCursor{before: q.Before, after: q.After}, n)
	if err == errStaleCursor {
		out.CursorFound = false
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.End = page.End
	for _, summary := range page.Events {
		out.Events = append(out.Events, v.Events[indexOfID(v.Events, summary.ID)])
	}
	return out, nil
}
