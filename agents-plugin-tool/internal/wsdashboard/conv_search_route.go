package wsdashboard

import (
	"net/http"
	"strconv"
	"strings"
)

// The HTTP adapter preserves the index's entry_id/kind/ts vocabulary. These
// stable IDs are the navigation keys used by conv.read and conv.reveal.
func (d *Daemon) handleConvSearchHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"query": "", "hits": []ConvSearchHit{}, "truncated": false})
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "limit must be a positive integer"})
			return
		}
		limit = min(value, 50)
	}
	res, err := d.ConvSearch(r.Context(), ConvSearchRequest{
		Query: q, SessionID: strings.TrimSpace(r.URL.Query().Get("session")),
		Workspace: "all", Limit: limit + 1,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	truncated := len(res.Hits) > limit
	if truncated {
		res.Hits = res.Hits[:limit]
	}
	if res.Hits == nil {
		res.Hits = []ConvSearchHit{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q, "hits": res.Hits, "truncated": truncated})
}
