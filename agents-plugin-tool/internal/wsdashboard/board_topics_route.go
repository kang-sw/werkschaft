package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// handleBoardTopics serves /s/<reply-id>/board/topics?name=<topic>[&name=...]:
// the named topics exactly as the board region of the session page's shared
// render holds them, as {"topics":[{"name","hash","html"}]} in board order.
// hash is the section's data-th. The framed page fetches it to fill the
// lazy stubs its viewport-first window drew (frame_window.go). A name the
// board does not hold is resolved on demand from history. Warm names use
// the shared render the page's stream keeps current, adding no store reads.
// Cold names append in source order without changing the shared render.
// It is read-only and takes the page's own access rule. The
// answer is revalidated by ETag and gzip-compressed when large.
func (d *Daemon) handleBoardTopics(w http.ResponseWriter, r *http.Request, replyID string) {
	tw, tr, finish := beginServerTiming(w, r, boardTopicsServerTimingNames)
	w, r = tw, tr
	defer finish()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	names := r.URL.Query()["name"]
	if len(names) == 0 || len(names) > topicHistoryMax {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	if !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	timing := requestTiming(r)
	themeStart := timing.Start()
	lang, _ := requestLang(r)
	theme := requestTheme(r)
	timing.End("theme", themeStart, "")
	src := d.sessionPageSourceWith(replyID, lang, theme, false, timing)
	src.onDemand = true
	page := d.cache.acquire(src.key, timing)
	pr, _ := d.cache.get(page, src, false)
	d.cache.release(src.key, page)
	var err error
	pr.board, err = pr.boardTopics(r.Context(), timing)
	if err != nil {
		http.Error(w, "session temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	started := timing.Start()
	pr = d.boardTopicsHistory(pr, replyID, lang, theme, names)
	status, etag := boardTopicsETag(pr, names)
	timing.End("select", started, "")
	switch status {
	case http.StatusOK:
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			serveRevalidatedJSONWithETag(w, r, nil, etag)
			return
		}
		raw := boardTopicResponses.answer(r.Context(), etag, func() []byte {
			_, raw := boardTopicsAnswer(pr, names)
			return raw
		}, time.Now())
		if raw == nil && r.Context().Err() != nil {
			http.Error(w, "request canceled", http.StatusServiceUnavailable)
			return
		}
		serveRevalidatedJSONWithETag(w, r, raw, etag)
	case http.StatusServiceUnavailable:
		http.Error(w, "session temporarily unavailable", status)
	default:
		http.Error(w, "unknown session", status)
	}
}

// boardTopicsAnswer is the answer to a topics request against the shared
// render pr. A failed read keeps the page's last good render (pageCache.get),
// which is what the page's stream still shows: it is served, so a stub fills
// while the store hiccups. Only a failed read with no render behind it is
// unavailable; a session that is gone is not found.
func boardTopicsAnswer(pr pageRender, names []string) (int, []byte) {
	if pr.err != nil && (!pr.ok || pr.regions == nil) {
		return http.StatusServiceUnavailable, nil
	}
	if !pr.ok || pr.regions == nil {
		return http.StatusNotFound, nil
	}
	type topic struct {
		Name string `json:"name"`
		Hash string `json:"hash"`
		HTML string `json:"html"`
	}
	out := struct {
		Topics []topic `json:"topics"`
	}{Topics: []topic{}}
	board, _ := pr.boardTopics(context.Background(), nil)
	if board != nil {
		want := make(map[string]bool, len(names))
		for _, name := range names {
			want[name] = true
		}
		for _, key := range board.order {
			if want[key] {
				t := board.topics[key]
				out.Topics = append(out.Topics, topic{Name: key, Hash: t.Hash, HTML: t.HTML})
			}
		}
	}
	raw, _ := json.Marshal(out)
	return http.StatusOK, raw
}
