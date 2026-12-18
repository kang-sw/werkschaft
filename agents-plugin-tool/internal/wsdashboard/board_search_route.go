package wsdashboard

import (
	"context"
	"errors"
	"net/http"
	"os"
)

// BoardSearchSource returns a complete JSON response from a cancellable,
// revision-checked scan of the session's board.
type BoardSearchSource interface {
	ReadBoardSearch(ctx context.Context, reg Registration, mode, query string) ([]byte, error)
}

func ValidBoardSearchMode(mode string) bool {
	return mode == "quick" || mode == "board" || mode == "jump"
}

var emptyBoardSearch = []byte("{\"revision\":0,\"complete\":true,\"results\":[]}")

// Agent conversations have no board and must never reach a lead's source.
func (s agentSessions) ReadBoardSearch(ctx context.Context, reg Registration, mode, query string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !reg.Agent {
		if src, ok := s.inner.(BoardSearchSource); ok {
			return src.ReadBoardSearch(ctx, reg, mode, query)
		}
	}
	return emptyBoardSearch, nil
}

func (d *Daemon) handleBoardSearch(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	modes := q["mode"]
	if len(modes) != 1 || !ValidBoardSearchMode(modes[0]) || len(q["q"]) > 1 || q.Has("limit") {
		http.Error(w, "invalid board search", http.StatusBadRequest)
		return
	}
	if d.index == nil || !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	session, ok := d.index.Session(replyID)
	if !ok {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	raw := emptyBoardSearch
	var err error
	if !session.Registration.Agent {
		if src, ok := d.source.(BoardSearchSource); ok {
			raw, err = src.ReadBoardSearch(r.Context(), session.Registration, modes[0], q.Get("q"))
		}
	}
	if r.Context().Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "unknown session", http.StatusNotFound)
		} else {
			http.Error(w, "board search failed", http.StatusInternalServerError)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// Do not hash or copy a large response for an ETag; delivery also stops as
	// soon as the client goes away.
	for len(raw) > 0 {
		if r.Context().Err() != nil {
			return
		}
		n, err := w.Write(raw[:min(len(raw), 32<<10)])
		if err != nil || n == 0 {
			return
		}
		raw = raw[n:]
	}
}
