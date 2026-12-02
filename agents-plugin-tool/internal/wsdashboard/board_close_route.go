package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const boardCloseBodyLimit = 4 << 10

type boardCloseRequest struct {
	Topic       string  `json:"topic"`
	Incarnation *string `json:"incarnation"`
}

// handleBoardClose closes a topic directly. Presentation refresh and a passive
// next-turn notice are separate from the inbox and the agent wake paths.
func (d *Daemon) handleBoardClose(w http.ResponseWriter, r *http.Request, replyID string) {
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
	sess, ok := d.index.Session(replyID)
	if !ok {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	src, ok := d.source.(BoardCloseSource)
	if !ok {
		http.Error(w, "board close unavailable", http.StatusNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, boardCloseBodyLimit))
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req boardCloseRequest
	if json.Unmarshal(raw, &req) != nil || strings.TrimSpace(req.Topic) == "" || req.Incarnation == nil {
		http.Error(w, "malformed request body", http.StatusBadRequest)
		return
	}
	result, hasBoard, err := src.UserCloseBoardTopic(sess.Registration, req.Topic, *req.Incarnation)
	switch {
	case errors.Is(err, wswhiteboard.ErrBoardIncarnation):
		http.Error(w, "the board has been replaced; refresh and try again", http.StatusConflict)
		return
	case errors.Is(err, wswhiteboard.ErrTopicNotFound):
		http.Error(w, "unknown board topic", http.StatusNotFound)
		return
	case err != nil:
		fmt.Fprintf(d.log, "dashboard: board close %s: %v\n", replyID, err)
		http.Error(w, "the topic could not be closed", http.StatusInternalServerError)
		return
	case !hasBoard:
		http.Error(w, "board unavailable", http.StatusNotFound)
		return
	}
	if result.Changed {
		d.InvalidateBoardAudit(replyID)
		if host, ok := d.agents.(AgentBoardNoticeHost); ok {
			host.QueueBoardNotice(replyID, result.Incarnation, result.Topic, result.Label, result.Revision)
		}
		// Index.Reread invalidates the board/rail streams immediately. The
		// source deliberately avoids WhiteboardStores.changed: its daemon
		// callback also pokes nudges, which could wake an otherwise idle agent.
		// The independent nudge scheduler retains its normal reconciliation.
		d.index.Reread(replyID)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}
