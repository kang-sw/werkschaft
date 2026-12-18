package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// preRouterBodyLimit bounds the pre-router toggle route's request body.
const preRouterBodyLimit = 4 << 10

type preRouterResponse struct {
	UserMessagePreRouter    bool  `json:"user_message_pre_router"`
	UserMessagePreRouterRev int64 `json:"user_message_pre_router_rev"`
}

// parsePreRouterRequest accepts exactly one object with one boolean field,
// user_message_pre_router. It rejects duplicate keys, extra fields, null, and
// trailing data in addition to non-boolean values.
func parsePreRouterRequest(raw []byte) (bool, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return false, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return false, errors.New("request body must be an object")
	}
	var (
		found   bool
		enabled bool
	)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return false, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return false, errors.New("malformed request key")
		}
		if key != "user_message_pre_router" {
			return false, errors.New("unknown field")
		}
		if found {
			return false, errors.New("duplicate user_message_pre_router")
		}
		valueTok, err := dec.Token()
		if err != nil {
			return false, err
		}
		value, ok := valueTok.(bool)
		if !ok {
			return false, errors.New("user_message_pre_router must be a boolean")
		}
		found = true
		enabled = value
	}
	endTok, err := dec.Token()
	if err != nil {
		return false, err
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return false, errors.New("malformed request body")
	}
	if !found {
		return false, errors.New("missing user_message_pre_router")
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return false, errors.New("trailing request data")
		}
		return false, err
	}
	return enabled, nil
}

// handlePreRouter serves POST /s/<reply-id>/pre-router: it toggles a hosted
// top-level interactive lead's user-message pre-router mode immediately. The
// setting allows worker dispatch, so unlike whiteboard-only it is restricted
// to a local, same-origin viewer (can_control).
func (d *Daemon) handlePreRouter(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !localViewer(r) {
		http.NotFound(w, r)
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
	host, ok := d.agents.(AgentPreRouterHost)
	if !ok {
		http.Error(w, "pre-router unavailable", http.StatusNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, preRouterBodyLimit))
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	enabled, err := parsePreRouterRequest(raw)
	if err != nil {
		http.Error(w, "malformed request body", http.StatusBadRequest)
		return
	}
	rev, err := host.SetUserMessagePreRouter(replyID, enabled)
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
	writeJSON(w, http.StatusOK, preRouterResponse{
		UserMessagePreRouter:    enabled,
		UserMessagePreRouterRev: rev,
	})
}
