package wsdashboard

import (
	"context"
	"slices"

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
	// The cursor is any retained event; the filter selects around it.
	pos := -1
	if cursor := q.Before + q.After; cursor != "" {
		if pos = indexOfID(v.Events, cursor); pos < 0 {
			out.CursorFound = len(v.Events) == 0
			return out, nil
		}
	}
	older := false
	for i, ev := range v.Events {
		if (len(q.Kinds) > 0 && !slices.Contains(q.Kinds, ev.Kind)) ||
			(q.Since != nil && ev.At.Before(*q.Since)) || (q.Until != nil && !ev.At.Before(*q.Until)) {
			continue
		}
		switch {
		case q.After != "" && i <= pos:
			older = true
		case q.Before == "" || i < pos:
			out.Events = append(out.Events, ev)
		}
	}
	if n := q.MaxRecords; n > 0 && len(out.Events) > n {
		if q.After != "" {
			out.Events = out.Events[:n]
		} else {
			older = true
			out.Events = out.Events[len(out.Events)-n:]
		}
	}
	out.End = !older
	return out, nil
}
