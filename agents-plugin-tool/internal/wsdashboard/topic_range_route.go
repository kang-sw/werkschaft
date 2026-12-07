package wsdashboard

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strconv"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TopicRangeQuery selects raw stored entries using an exclusive durable eN
// cursor. Before distinguishes before=0 (empty) from after=0 (topic start).
// Limit caps renderable entries per page. Hidden raw rows are scanned within
// the bounded per-request rangeScanBudget; first_seq, last_seq and remaining
// still describe raw stored rows over the scanned span.
type TopicRangeQuery struct {
	Before        bool
	Cursor, Limit int
}

// TopicRange is an unthemed chronological row fragment. Remaining counts RAW
// stored entries beyond the slice in the request direction, including hidden
// panel events, stale receipts and internal markers. Gap labels use their own
// renderable data-count; Remaining only tells whether another seek is possible.
// Unknown topics return an empty slice. Empty slices have null bounds.
// Incarnation matches data-board-incarnation. Revision is State.Seq, the #N
// shown by the live dashboard's .sseq; the source cache separately keys the
// stronger DB generation (metadata-only writes need not advance State.Seq).
type TopicRange struct {
	Topic       string        `json:"topic"`
	RowsHTML    template.HTML `json:"rows_html"`
	FirstSeq    *int          `json:"first_seq"`
	LastSeq     *int          `json:"last_seq"`
	Remaining   int           `json:"remaining"`
	Incarnation string        `json:"incarnation"`
	Revision    int           `json:"revision"`
}

// TopicRangeSource is optional and independent of TopicHistorySource, so
// sources can add bounded modes without changing legacy fragment calls.
type TopicRangeSource interface {
	ReadTopicRange(reg Registration, lang, name string, query TopicRangeQuery) (TopicRange, bool)
}

// handleTopicRange dispatches only the additive range parameters. The legacy
// path retains its exact response serialization when none of these is present.
func (d *Daemon) handleTopicRange(w http.ResponseWriter, r *http.Request, replyID string) bool {
	q := r.URL.Query()
	before, hasBefore := q["before"]
	after, hasAfter := q["after"]
	limits, hasLimit := q["limit"]
	if !hasBefore && !hasAfter && !hasLimit {
		return false
	}
	bad := func() bool { http.Error(w, "invalid topic range", http.StatusBadRequest); return true }
	names := q["name"]
	if hasBefore == hasAfter || len(names) != 1 || names[0] == "" || q.Has("target") || q.Has("tail") || q.Has("entry") {
		return bad()
	}
	cursors := after
	if hasBefore {
		cursors = before
	}
	if len(cursors) != 1 {
		return bad()
	}
	cursor, err := strconv.Atoi(cursors[0])
	if err != nil || cursor < 0 {
		return bad()
	}
	limit := wswhiteboard.DisplayTail
	if hasLimit {
		if len(limits) != 1 {
			return bad()
		}
		limit, err = strconv.Atoi(limits[0])
		if err != nil {
			return bad()
		}
		limit = wswhiteboard.ClampDisplayLimit(limit)
	}
	src, ok := d.source.(TopicRangeSource)
	var session Session
	if ok && d.index != nil && ValidReplyID(replyID) {
		session, ok = d.index.Session(replyID)
	} else {
		ok = false
	}
	var out TopicRange
	if ok {
		lang, _ := requestLang(r)
		out, ok = src.ReadTopicRange(session.Registration, lang, names[0], TopicRangeQuery{Before: hasBefore, Cursor: cursor, Limit: limit})
	}
	if !ok {
		http.Error(w, "unknown session", http.StatusNotFound)
		return true
	}
	out.RowsHTML = wswhiteboard.ThemeFrames(out.RowsHTML, requestTheme(r))
	raw, _ := json.Marshal(out)
	serveRevalidatedJSON(w, r, raw)
	return true
}

func (s agentSessions) ReadTopicRange(reg Registration, lang, name string, query TopicRangeQuery) (TopicRange, bool) {
	if src, ok := s.inner.(TopicRangeSource); ok && !reg.Agent {
		return src.ReadTopicRange(reg, lang, name, query)
	}
	return TopicRange{}, false
}
