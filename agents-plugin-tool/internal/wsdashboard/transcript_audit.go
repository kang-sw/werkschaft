package wsdashboard

import (
	"context"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
)

// transcriptAuditPageBytes caps one decoded audit page (independent of the
// per-request scan budget, which tests shrink).
const transcriptAuditPageBytes = 8 << 20

// transcriptAuditPage is the record count of one transcript audit page.
const transcriptAuditPage = 64

// auditRef is one audit envelope with its revision-bound store position.
type auditRef struct {
	ev  wsaudit.Envelope
	pos string
}

// id is the identifier transcript hits, records and cursors carry for the
// envelope: its ID, or for a legacy ID-less record the store's sequence
// address, which ReadPage resolves as EventID and as a Before/After cursor.
func (r *auditRef) id() string { return auditEventID(&r.ev) }

func auditEventID(ev *wsaudit.Envelope) string {
	return wsauditstore.EventAddress(ev.ID, ev.Seq)
}

func transcriptAuditQuery(n int) wsauditstore.EventReadQuery {
	return wsauditstore.EventReadQuery{IncludeArchived: true, MaxRecords: n, MaxBytes: transcriptAuditPageBytes}
}

func pageRefs(p wsauditstore.EventPage) []auditRef {
	out := make([]auditRef, len(p.Events))
	for i, ev := range p.Events {
		out[i].ev = ev
		if i < len(p.Origins) {
			out[i].pos = p.Origins[i].Position
		}
	}
	return out
}

// readCursorPage reads q's page. A CursorPosition minted under another inventory
// revision is retried by ID alone before the cursor is declared stale. A forward
// walk whose archive was deleted is not: the ID may only survive in RAW, and the
// archives before it would be skipped silently.
func readCursorPage(q wsauditstore.EventReadQuery, read func(wsauditstore.EventReadQuery) (wsauditstore.EventPage, error)) (wsauditstore.EventPage, error) {
	p, err := read(q)
	if err == nil && !p.CursorFound && q.CursorPosition != "" && (q.After == "" || !wsauditstore.ArchivedPosition(q.CursorPosition)) {
		q.CursorPosition = ""
		p, err = read(q)
	}
	return p, err
}

// readAuditCursor pages from an exclusive event cursor.
func readAuditCursor(ctx context.Context, v auditViewer, session string, q wsauditstore.EventReadQuery, id, pos string, ascending bool) (wsauditstore.EventPage, bool, error) {
	// An empty cursor would select the cursorless newest suffix and restart
	// the walk; report it as not found instead.
	if id == "" {
		return wsauditstore.EventPage{}, false, nil
	}
	if ascending {
		q.After = id
	} else {
		q.Before = id
	}
	q.CursorPosition = pos
	p, err := readCursorPage(q, func(q wsauditstore.EventReadQuery) (wsauditstore.EventPage, error) {
		return readWholeHistory(ctx, v, session, q)
	})
	return p, err == nil && p.CursorFound, err
}

// auditOldest finds the oldest retained event matching base's filters
// without walking every page: it bisects time windows with one-record
// metadata-selected probes (each decodes at most one body), so a forward
// walk can start at the true beginning (ReadPage's cursorless page is the
// newest suffix).
func auditOldest(ctx context.Context, v auditViewer, session string, base wsauditstore.EventReadQuery) (auditRef, bool, bool, error) {
	probe := func(since, until *time.Time, n int) (wsauditstore.EventPage, error) {
		q := base
		q.Before, q.After, q.CursorPosition, q.EventID, q.EventPosition = "", "", "", "", ""
		q.MaxRecords = n
		q.Since, q.Until = since, until
		return readWholeHistory(ctx, v, session, q)
	}
	p, err := probe(base.Since, base.Until, 1)
	if err != nil || len(p.Events) == 0 {
		return auditRef{}, false, p.Cut, err
	}
	cut := p.Cut
	if p.End {
		return pageRefs(p)[0], true, cut, nil
	}
	lo := time.Unix(0, 0).UTC()
	if base.Since != nil {
		lo = *base.Since
	}
	hi := p.Events[0].At.Add(time.Nanosecond)
	for range 160 {
		if hi.Sub(lo) <= time.Nanosecond {
			all, err := probe(&lo, &hi, 4096)
			if err != nil || len(all.Events) == 0 {
				return auditRef{}, false, cut, err
			}
			return pageRefs(all)[0], true, cut, nil
		}
		mid := lo.Add(hi.Sub(lo) / 2)
		pm, err := probe(&lo, &mid, 1)
		if err != nil {
			return auditRef{}, false, cut, err
		}
		switch {
		case len(pm.Events) == 0:
			lo = mid
		case pm.End:
			return pageRefs(pm)[0], true, cut, nil
		default:
			// At least two matches lie in [lo, mid); the probe's newest is
			// before mid, so the window strictly shrinks.
			hi = pm.Events[0].At.Add(time.Nanosecond)
		}
	}
	// Unreachable for real clocks; fall back to the last window's oldest.
	all, err := probe(&lo, &hi, 4096)
	if err != nil || len(all.Events) == 0 {
		return auditRef{}, false, cut, err
	}
	return pageRefs(all)[0], true, cut, nil
}

// auditFind locates event id (newest occurrence across generations).
func auditFind(ctx context.Context, v auditViewer, session, id string) (auditRef, bool, error) {
	q := transcriptAuditQuery(0)
	q.EventID = id
	p, err := readWholeHistory(ctx, v, session, q)
	if err != nil || len(p.Events) == 0 {
		return auditRef{}, false, err
	}
	refs := pageRefs(p)
	return refs[len(refs)-1], true, nil
}
