package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// boardHoldBodyLimit bounds the board hold route's request body.
const boardHoldBodyLimit = 4 << 10

type boardHoldRequest struct {
	ID   json.RawMessage `json:"id"`
	Held *bool           `json:"held"`
}

type boardHoldResponse struct {
	Held []string `json:"held"`
}

func parseBoardHoldRequest(raw []byte) (int, bool, error) {
	var req boardHoldRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return 0, false, err
	}
	if req.Held == nil || len(req.ID) == 0 {
		return 0, false, errors.New("missing id or held")
	}
	var s string
	if err := json.Unmarshal(req.ID, &s); err == nil {
		if s == "" {
			return 0, false, errors.New("empty id")
		}
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return 0, false, errors.New("non-numeric id")
			}
		}
		id, err := strconv.Atoi(s)
		if err != nil || id <= 0 {
			return 0, false, errors.New("invalid id")
		}
		return id, *req.Held, nil
	}
	var n int
	if err := json.Unmarshal(req.ID, &n); err == nil && n > 0 {
		return n, *req.Held, nil
	}
	return 0, false, errors.New("invalid id")
}

// handleBoardHold serves POST /s/<reply-id>/board/hold: it sets or clears the
// user-side hold on one open board item and answers {"held": ["<id>", ...]}
// with the board's current held item IDs.
func (d *Daemon) handleBoardHold(w http.ResponseWriter, r *http.Request, replyID string) {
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
	src, ok := d.source.(BoardHoldSource)
	if !ok {
		http.Error(w, "board hold unavailable", http.StatusNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, boardHoldBodyLimit))
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	itemID, held, err := parseBoardHoldRequest(raw)
	if err != nil {
		http.Error(w, "malformed request body", http.StatusBadRequest)
		return
	}
	heldIDs, hasBoard, err := src.SetBoardHold(sess.Registration, itemID, held)
	switch {
	case errors.Is(err, wswhiteboard.ErrHoldItemNotFound):
		http.Error(w, "unknown board item", http.StatusNotFound)
		return
	case errors.Is(err, wswhiteboard.ErrHoldItemNotOpen):
		http.Error(w, "board item is not open", http.StatusConflict)
		return
	case err != nil:
		fmt.Fprintf(d.log, "dashboard: board hold %s: %v\n", replyID, err)
		http.Error(w, "the board hold could not be saved", http.StatusInternalServerError)
		return
	case !hasBoard:
		http.Error(w, "board unavailable", http.StatusNotFound)
		return
	}
	// The re-read picks up the updated held set, raises the session's
	// NonLiveFingerprint, and wakes every board and rail stream without
	// poking agent nudges.
	d.index.Reread(replyID)
	ids := make([]string, len(heldIDs))
	for i, id := range heldIDs {
		ids[i] = strconv.Itoa(id)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, boardHoldResponse{Held: ids})
}

// handleBoardHolds applies one bounded batch and publishes only actual changes.
func (d *Daemon) handleBoardHolds(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", 403)
		return
	}
	if !ValidReplyID(replyID) {
		http.Error(w, "invalid session", 400)
		return
	}
	if d.index == nil {
		http.Error(w, "unknown session", 404)
		return
	}
	sess, ok := d.index.Session(replyID)
	if !ok {
		http.Error(w, "unknown session", 404)
		return
	}
	src, ok := d.source.(BoardHoldSource)
	if !ok {
		http.Error(w, "board hold unavailable", 404)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "request body too large", 413)
		} else {
			http.Error(w, "malformed request body", 400)
		}
		return
	}
	// all_open/topics is an additive mode: the server resolves every open
	// unheld item (in topics, when given) itself, so items the page never
	// mounted (folded, virtualized, collapsed) are held too. It holds only;
	// it never combines with explicit ids, and topics needs all_open.
	// expect_count (with optional max_id) bounds it to the confirmed scope:
	// a mismatch writes nothing and answers 409 {"count","max_id"} with the
	// scope's current unheld open items, so the page can re-confirm.
	var body struct {
		IDs         []json.RawMessage `json:"ids"`
		Held        *bool             `json:"held"`
		AllOpen     bool              `json:"all_open,omitempty"`
		Topics      []string          `json:"topics,omitempty"`
		ExpectCount *int              `json:"expect_count,omitempty"`
		MaxID       *int              `json:"max_id,omitempty"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || body.Held == nil {
		http.Error(w, "malformed request body", 400)
		return
	}
	var changed, held []int
	if body.AllOpen {
		if !*body.Held || len(body.IDs) > 0 || len(body.Topics) > 1000 ||
			body.ExpectCount != nil && *body.ExpectCount < 0 ||
			body.MaxID != nil && (body.ExpectCount == nil || *body.MaxID <= 0) {
			http.Error(w, "malformed request body", 400)
			return
		}
		openSrc, isOpenSrc := d.source.(BoardOpenHoldSource)
		if !isOpenSrc {
			http.Error(w, "board hold unavailable", 404)
			return
		}
		var bound *wswhiteboard.OpenHoldBound
		if body.ExpectCount != nil {
			bound = &wswhiteboard.OpenHoldBound{Count: *body.ExpectCount}
			if body.MaxID != nil {
				bound.MaxID = *body.MaxID
			}
		}
		changed, held, ok, err = openSrc.SetOpenBoardHolds(sess.Registration, body.Topics, bound)
		var mismatch *wswhiteboard.OpenHoldMismatchError
		if errors.As(err, &mismatch) {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusConflict, struct {
				Count int `json:"count"`
				MaxID int `json:"max_id"`
			}{mismatch.Count, mismatch.MaxID})
			return
		}
	} else {
		if len(body.Topics) > 0 || body.ExpectCount != nil || body.MaxID != nil || len(body.IDs) == 0 || len(body.IDs) > 1000 {
			http.Error(w, "malformed request body", 400)
			return
		}
		ids := make([]int, 0, len(body.IDs))
		for _, rawID := range body.IDs {
			// Reuse the single-item route's strict integer/string parser.
			request, _ := json.Marshal(boardHoldRequest{ID: rawID, Held: body.Held})
			id, _, err := parseBoardHoldRequest(request)
			if err != nil {
				http.Error(w, "invalid item id", 400)
				return
			}
			ids = append(ids, id)
		}
		changed, held, ok, err = src.SetBoardHolds(sess.Registration, ids, *body.Held)
	}
	if err != nil {
		http.Error(w, "the board hold could not be saved", 500)
		return
	}
	if !ok {
		http.Error(w, "board unavailable", 404)
		return
	}
	if len(changed) > 0 {
		d.index.Reread(replyID)
	}
	stringsOf := func(ids []int) []string {
		result := make([]string, len(ids))
		for i, id := range ids {
			result[i] = strconv.Itoa(id)
		}
		return result
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(struct {
		Held    []string `json:"held"`
		Changed []string `json:"changed"`
	}{stringsOf(held), stringsOf(changed)})
}
