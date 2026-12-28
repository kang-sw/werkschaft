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
//
// Stubs opts in to fold stubs: a fold run then counts as one entry toward
// Limit and arrives without its members. A positive FoldFirst instead asks for
// the members of the stub FoldFirst..FoldLast; the source answers false when
// the pair does not name one bounded fold run of the topic.
type TopicRangeQuery struct {
	Before              bool
	Cursor, Limit       int
	Stubs               bool
	FoldFirst, FoldLast int
}

// TopicRangeFold marks an expansion answer with the bounds it holds. A client
// mounts members only when both match its request, because an older server
// ignores the fold parameters and answers with an ordinary page.
type TopicRangeFold struct {
	First string `json:"first"`
	Last  string `json:"last"`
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
	// Fold is present only on an expansion answer.
	Fold *TopicRangeFold `json:"fold,omitempty"`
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
	stubs, hasStubs := q["stubs"]
	hasFold := q.Has("fold") || q.Has("through")
	if !hasBefore && !hasAfter && !hasLimit && !hasStubs && !hasFold {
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
	query := TopicRangeQuery{Before: hasBefore, Cursor: cursor, Limit: limit, Stubs: hasStubs}
	if hasStubs && (hasFold || len(stubs) != 1 || stubs[0] != "1") {
		return bad()
	}
	if hasFold {
		var valid bool
		query.FoldFirst, query.FoldLast, valid = foldBounds(q["fold"], q["through"])
		if !valid || !hasBefore || before[0] != strconv.Itoa(query.FoldLast+1) ||
			!hasLimit || limits[0] != strconv.Itoa(wswhiteboard.RangeLimitMax) {
			return bad()
		}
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
		out, ok = src.ReadTopicRange(session.Registration, lang, names[0], query)
	}
	if !ok {
		reason := "unknown session"
		if hasFold {
			reason = "unknown topic fold"
		}
		http.Error(w, reason, http.StatusNotFound)
		return true
	}
	out.RowsHTML = wswhiteboard.ThemeFrames(out.RowsHTML, requestTheme(r))
	raw, _ := json.Marshal(out)
	serveRevalidatedJSON(w, r, raw)
	return true
}

// foldBounds parses one expansion pair of eN entry IDs.
func foldBounds(fold, through []string) (first, last int, ok bool) {
	if len(fold) != 1 || len(through) != 1 || !topicEntryID.MatchString(fold[0]) || !topicEntryID.MatchString(through[0]) {
		return 0, 0, false
	}
	first, errFirst := strconv.Atoi(fold[0][1:])
	last, errLast := strconv.Atoi(through[0][1:])
	return first, last, errFirst == nil && errLast == nil && first <= last
}

func (s agentSessions) ReadTopicRange(reg Registration, lang, name string, query TopicRangeQuery) (TopicRange, bool) {
	if src, ok := s.inner.(TopicRangeSource); ok && !reg.Agent {
		return src.ReadTopicRange(reg, lang, name, query)
	}
	return TopicRange{}, false
}
