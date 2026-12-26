package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
)

func auditReadError(err error) error {
	if err == nil {
		return nil
	}
	return errors.Join(wsauditstore.ErrUnavailable, err)
}

// errAuditScanIncomplete is a scan budget running out under a reader that takes
// an empty page as proof of absence.
var errAuditScanIncomplete = errors.New("audit scan incomplete")

// readWholeHistory is ReadPage for such readers: it reads every archive the
// query needs and never hands back an incomplete page.
func readWholeHistory(ctx context.Context, v auditViewer, session string, q wsauditstore.EventReadQuery) (wsauditstore.EventPage, error) {
	q.Scan = wsauditstore.ScanWholeHistory
	p, err := v.ReadPage(ctx, session, q)
	if err != nil {
		return p, err
	}
	if p.Incomplete {
		return wsauditstore.EventPage{}, auditReadError(errAuditScanIncomplete)
	}
	return p, nil
}

func auditArchiveFlag(r *http.Request) (bool, error) {
	q, err := auditQuery(r)
	if err != nil {
		return false, err
	}
	switch q.Get("include_archived") {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	}
	return false, auditBadRequest("include_archived must be 0 or 1")
}

// auditEventsArchiveFlag preserves archive inclusion for existing event callers.
func auditEventsArchiveFlag(r *http.Request) (bool, error) {
	q, err := auditQuery(r)
	if err != nil {
		return false, err
	}
	if _, present := q["include_archived"]; !present {
		return true, nil
	}
	switch q.Get("include_archived") {
	case "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	}
	return false, auditBadRequest("include_archived must be 0, false, 1 or true")
}

func auditSearchRequest(r *http.Request, revision uint64) (auditSearch, *searchPos, bool, error) {
	var s auditSearch
	q, err := auditQuery(r)
	if err != nil {
		return s, nil, false, err
	}
	include, err := auditArchiveFlag(r)
	if err != nil {
		return s, nil, false, err
	}
	text, regex, sensitive, err := auditPattern(q)
	if err != nil {
		return s, nil, include, err
	}
	kinds, raw, err := auditKinds(q)
	if err != nil {
		return s, nil, include, err
	}
	n, err := auditCount(q, "n", auditSearchDefault, auditSearchMax)
	if err != nil {
		return s, nil, include, err
	}
	s, err = newAuditSearch(text, regex, sensitive, kinds, raw, n)
	if err != nil {
		return s, nil, include, auditBadRequest("q is not a valid regular expression: " + err.Error())
	}
	s.revision = revision
	s.includeArchived = include
	var cursor *searchPos
	if raw, ok := q["cursor"]; ok {
		p, err := decodeSearchCursor(raw[0], s.query)
		if err != nil {
			return s, nil, include, auditBadRequest(err.Error())
		}
		if p.Archived != include {
			return s, nil, include, auditBadRequest(errBadCursor.Error())
		}
		if p.Revision != revision {
			return s, nil, include, errStaleCursor
		}
		cursor = &p
	}
	return s, cursor, include, nil
}

func serveAuditEventsRead(w http.ResponseWriter, r *http.Request, reader auditViewer, session string) error {
	q, err := auditQuery(r)
	if err != nil {
		return err
	}
	include, err := auditEventsArchiveFlag(r)
	if err != nil {
		return err
	}
	if call, ok := q["call"]; ok {
		for _, key := range []string{"before", "after", "cursor_position", "n", "kinds", "since", "until"} {
			if _, set := q[key]; set {
				return auditBadRequest("call cannot be combined with " + key)
			}
		}
		if call[0] == "" {
			return auditBadRequest("call must name a call ID")
		}
		if err := auditID("call", call[0]); err != nil {
			return err
		}
		page, err := reader.ReadPage(r.Context(), session, wsauditstore.EventReadQuery{IncludeArchived: include, CallID: call[0], WithContext: true})
		if err != nil {
			return auditReadError(err)
		}
		summaries := pageSummaries(page)
		ans := auditCallAnswer{Events: []auditSummary{}, Incomplete: page.Incomplete || page.Truncated, Truncated: page.Truncated && !page.Incomplete}
		for i, ev := range page.Events {
			if ans.Call == nil && ev.CallID == call[0] && isAuditCall(&ev) {
				s := summaries[i]
				ans.Call = &s
			} else {
				ans.Events = append(ans.Events, summaries[i])
			}
		}
		writeAuditJSON(w, ans)
		return nil
	}
	query := wsauditstore.EventReadQuery{IncludeArchived: include, WithContext: true, Before: q.Get("before"), After: q.Get("after")}
	if query.Before != "" && query.After != "" {
		return auditBadRequest("before and after cannot be combined")
	}
	if err := auditID("before", query.Before); err != nil {
		return err
	}
	if err := auditID("after", query.After); err != nil {
		return err
	}
	query.CursorPosition = q.Get("cursor_position")
	if query.CursorPosition != "" && query.Before == "" && query.After == "" {
		return auditBadRequest("cursor_position needs before or after")
	}
	if err := auditID("cursor_position", query.CursorPosition); err != nil {
		return err
	}
	query.MaxRecords, err = auditCount(q, "n", auditPageDefault, auditPageMax)
	if err != nil {
		return err
	}
	kinds, _, err := auditKinds(q)
	if err != nil {
		return err
	}
	for kind := range kinds {
		query.Kinds = append(query.Kinds, kind)
	}
	slices.Sort(query.Kinds)
	query.Since, err = auditTime(q, "since")
	if err != nil {
		return err
	}
	query.Until, err = auditTime(q, "until")
	if err != nil {
		return err
	}
	if query.Since != nil && query.Until != nil && query.Since.After(*query.Until) {
		return auditBadRequest("since is after until")
	}
	page, err := readCursorPage(query, func(q wsauditstore.EventReadQuery) (wsauditstore.EventPage, error) {
		return reader.ReadPage(r.Context(), session, q)
	})
	if err != nil {
		return auditReadError(err)
	}
	if !page.CursorFound {
		return errStaleCursor
	}
	ans := auditPage{HistoryUnknown: page.HistoryUnknown, Events: pageSummaries(page), End: page.End, Cut: page.End && page.Cut}
	if len(page.Events) > 0 {
		ans.Before = page.Events[0].ID
		ans.After = page.Events[len(page.Events)-1].ID
	}
	if page.Incomplete {
		// The walk continues from where the scan stopped, which may lie past
		// every returned event.
		ans.Incomplete, ans.CursorPosition = true, page.ResumePosition
		if query.After != "" {
			ans.After = page.Resume
		} else {
			ans.Before = page.Resume
		}
	}
	writeAuditJSON(w, ans)
	return nil
}

func auditOriginScope(o wsauditstore.EventOrigin) string {
	if o.Generation != "" {
		return "g:" + o.Generation
	}
	if o.Archived {
		return o.Position[:max(0, strings.LastIndex(o.Position, ":"))]
	}
	return "r"
}

func pageSummaries(page wsauditstore.EventPage) []auditSummary {
	type item struct {
		ev       wsaudit.Envelope
		selected int
	}
	groups := map[string][]item{}
	originAt := func(origins []wsauditstore.EventOrigin, i int) wsauditstore.EventOrigin {
		if i < len(origins) {
			return origins[i]
		}
		return wsauditstore.EventOrigin{}
	}
	// Selected records supersede their metadata-only projections. Generation
	// scopes keep reused event/call/request identities independent.
	selected := map[string]bool{}
	for i, ev := range page.Events {
		scope := auditOriginScope(originAt(page.Origins, i))
		selected[fmt.Sprintf("%s/%d/%s", scope, ev.Seq, ev.ID)] = true
		groups[scope] = append(groups[scope], item{ev, i})
	}
	for i, ev := range page.Context {
		scope := auditOriginScope(originAt(page.ContextOrigins, i))
		if !selected[fmt.Sprintf("%s/%d/%s", scope, ev.Seq, ev.ID)] {
			groups[scope] = append(groups[scope], item{ev, -1})
		}
	}
	out := make([]auditSummary, len(page.Events))
	for _, group := range groups {
		sort.SliceStable(group, func(i, j int) bool { return group[i].ev.Seq < group[j].ev.Seq })
		evs := make([]wsaudit.Envelope, len(group))
		var idx, dest []int
		for i, it := range group {
			evs[i] = it.ev
			if it.selected >= 0 {
				idx = append(idx, i)
				dest = append(dest, it.selected)
			}
		}
		for i, summary := range summarize(evs, idx) {
			out[dest[i]] = summary
		}
	}
	for i := range out {
		origin := originAt(page.Origins, i)
		out[i].Archived = origin.Archived
		out[i].Generation = origin.Generation
	}
	return out
}

// auditPageStream retains one bounded page; search consumes it newest first.
// It checks inventory identity between pages rather than mixing a frozen or
// evicted cursor into a later representation revision.
type auditPageStream struct {
	reader         auditViewer
	session        string
	revision       uint64
	historyUnknown bool
	before         string
	beforePosition string
	events         []wsaudit.Envelope
	origins        []wsauditstore.EventOrigin
	end            bool
	cursor         *searchPos
}

func (s *auditPageStream) next(r *http.Request) (auditSearchEvent, bool, error) {
	if s.reader.InventoryRevision() != s.revision {
		return auditSearchEvent{}, false, errStaleCursor
	}
	if s.cursor != nil {
		cursor := s.cursor
		s.cursor = nil
		p, err := readWholeHistory(r.Context(), s.reader, s.session, wsauditstore.EventReadQuery{IncludeArchived: true, EventID: cursor.ID, EventPosition: cursor.Position, MaxRecords: 1})
		if err != nil {
			return auditSearchEvent{}, false, auditReadError(err)
		}
		if len(p.Events) == 0 {
			p, err = readWholeHistory(r.Context(), s.reader, s.session, wsauditstore.EventReadQuery{IncludeArchived: true, MaxRecords: 1})
			if err != nil {
				return auditSearchEvent{}, false, auditReadError(err)
			}
			if len(p.Events) == 0 {
				s.end = true
				return auditSearchEvent{}, false, nil
			}
			return auditSearchEvent{}, false, errStaleCursor
		}
		ev := p.Events[len(p.Events)-1]
		if ev.Seq != cursor.Seq {
			return auditSearchEvent{}, false, errStaleCursor
		}
		s.before = ev.ID
		origin := wsauditstore.EventOrigin{}
		if len(p.Origins) > 0 {
			origin = p.Origins[len(p.Origins)-1]
		}
		s.beforePosition = origin.Position
		return auditSearchEvent{Envelope: ev, Origin: origin}, true, nil
	}
	if len(s.events) == 0 && !s.end {
		p, err := readWholeHistory(r.Context(), s.reader, s.session, wsauditstore.EventReadQuery{IncludeArchived: true, Before: s.before, CursorPosition: s.beforePosition, MaxRecords: 64, MaxBytes: int64(auditSearchBudget)})
		if err != nil {
			return auditSearchEvent{}, false, auditReadError(err)
		}
		if !p.CursorFound {
			return auditSearchEvent{}, false, errStaleCursor
		}
		s.historyUnknown = s.historyUnknown || p.HistoryUnknown
		s.events = p.Events
		s.origins = p.Origins
		s.end = p.End
		if len(s.events) > 0 {
			s.before = s.events[0].ID
			if len(p.Origins) > 0 {
				s.beforePosition = p.Origins[0].Position
			}
		} else if !s.end {
			return auditSearchEvent{}, false, fmt.Errorf("%w: search page made no progress", wsauditstore.ErrUnavailable)
		}
	}
	if len(s.events) == 0 {
		return auditSearchEvent{}, false, nil
	}
	i := len(s.events) - 1
	ev := s.events[i]
	s.events[i] = wsaudit.Envelope{}
	s.events = s.events[:i]
	origin := wsauditstore.EventOrigin{}
	if i < len(s.origins) {
		origin = s.origins[i]
		s.origins = s.origins[:i]
	}
	return auditSearchEvent{Envelope: ev, Origin: origin}, true, nil
}

func serveAuditArchivedSearch(w http.ResponseWriter, r *http.Request, reader auditViewer, session string) error {
	rev := reader.InventoryRevision()
	s, cursor, _, err := auditSearchRequest(r, rev)
	if err != nil {
		return err
	}
	stream := auditPageStream{reader: reader, session: session, revision: rev, cursor: cursor}
	ans, err := s.runStream(func() (auditSearchEvent, bool, error) { return stream.next(r) }, cursor, func() bool { return r.Context().Err() != nil })
	if err != nil {
		return err
	}
	if reader.InventoryRevision() != rev {
		return errStaleCursor
	}
	ans.HistoryUnknown = stream.historyUnknown
	ans.IncludeArchived = true
	ans.InventoryRevision = rev
	writeAuditJSON(w, ans)
	return nil
}
