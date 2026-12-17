package wsdashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var feedbackPanelID = regexp.MustCompile(`^p[1-9][0-9]{0,15}$`)
var feedbackEntryID = regexp.MustCompile(`^e[1-9][0-9]{0,15}$`)

// This browser feedback route touches only the session index and bounded RAM.
func (d *Daemon) handleBoardFeedback(w http.ResponseWriter, r *http.Request, replyID string, mermaid bool) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", 405)
		return
	}
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if !own {
		http.Error(w, "same-origin request required", 403)
		return
	}
	if d.index == nil {
		http.NotFound(w, r)
		return
	}
	if _, ok := d.index.PeekSession(replyID); !ok {
		http.NotFound(w, r)
		return
	}
	var body struct {
		Panel string          `json:"panel"`
		Entry string          `json:"entry"`
		Error string          `json:"error"`
		Kind  string          `json:"kind"`
		View  int             `json:"view"`
		Chart json.RawMessage `json:"chart"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	invalid := "invalid Mermaid diagnostic"
	if !mermaid {
		decoder.DisallowUnknownFields()
		invalid = "invalid render diagnostic"
	}
	// Require EOF as well, so padding or additional JSON cannot evade the cap.
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF ||
		!feedbackPanelID.MatchString(body.Panel) || !feedbackEntryID.MatchString(body.Entry) || body.Error == "" {
		http.Error(w, invalid, http.StatusBadRequest)
		return
	}
	if mermaid {
		wswhiteboard.RecordMermaidError(replyID, body.Panel, body.Entry, body.Error)
	} else {
		var chart int
		// A view must omit chart entirely, even when its value is null or zero.
		if (body.Chart != nil && (body.Kind != "chart" || json.Unmarshal(body.Chart, &chart) != nil)) ||
			!wswhiteboard.ValidRenderLocation(body.Kind, body.View, chart) || strings.TrimSpace(body.Error) == "" {
			http.Error(w, invalid, http.StatusBadRequest)
			return
		}
		wswhiteboard.RecordRenderError(replyID, body.Panel, body.Entry, body.Kind, body.View, chart, body.Error)
	}
	w.WriteHeader(http.StatusNoContent)
}
