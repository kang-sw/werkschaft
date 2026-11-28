package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// whiteboardOnlyBodyLimit bounds the whiteboard-only toggle route's request body.
const whiteboardOnlyBodyLimit = 4 << 10

type whiteboardOnlyRequest struct {
	WhiteboardOnly *bool `json:"whiteboard_only"`
}

type whiteboardOnlyResponse struct {
	WhiteboardOnly    bool  `json:"whiteboard_only"`
	WhiteboardOnlyRev int64 `json:"whiteboard_only_rev,omitempty"`
}

func parseWhiteboardOnlyRequest(raw []byte) (bool, error) {
	var req whiteboardOnlyRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return false, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return false, errors.New("trailing request data")
	}
	if req.WhiteboardOnly == nil {
		return false, errors.New("missing whiteboard_only")
	}
	return *req.WhiteboardOnly, nil
}

// handleWhiteboardOnly serves POST /s/<reply-id>/whiteboard-only: it toggles
// a hosted lead conversation's sticky whiteboard-only mode immediately without
// waiting for a chat send.
func (d *Daemon) handleWhiteboardOnly(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if d.index == nil || !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	if _, ok := d.index.Session(replyID); !ok {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	host, ok := d.agents.(AgentWhiteboardHost)
	if !ok {
		http.Error(w, "whiteboard-only unavailable", http.StatusNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, whiteboardOnlyBodyLimit))
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	enabled, err := parseWhiteboardOnlyRequest(raw)
	if err != nil {
		http.Error(w, "malformed request body", http.StatusBadRequest)
		return
	}
	rev, err := host.SetWhiteboardOnlyState(replyID, enabled)
	if err != nil {
		var statusErr interface{ HTTPStatus() int }
		if errors.As(err, &statusErr) {
			http.Error(w, err.Error(), statusErr.HTTPStatus())
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, whiteboardOnlyResponse{
		WhiteboardOnly:    enabled,
		WhiteboardOnlyRev: rev,
	})
}
