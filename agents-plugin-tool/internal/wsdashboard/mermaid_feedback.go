package wsdashboard

import (
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var mermaidPanelID = regexp.MustCompile(`^p[1-9][0-9]{0,15}$`)
var mermaidEntryID = regexp.MustCompile(`^e[1-9][0-9]{0,15}$`)

// This browser feedback route touches only the session index and bounded RAM.
func (d *Daemon) handleMermaidError(w http.ResponseWriter, r *http.Request, replyID string) {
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
	if _, ok := d.index.Session(replyID); !ok {
		http.NotFound(w, r)
		return
	}
	var body struct {
		Panel string `json:"panel"`
		Entry string `json:"entry"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&body); err != nil || !mermaidPanelID.MatchString(body.Panel) || !mermaidEntryID.MatchString(body.Entry) || body.Error == "" {
		http.Error(w, "invalid Mermaid diagnostic", 400)
		return
	}
	wswhiteboard.RecordMermaidError(replyID, body.Panel, body.Entry, body.Error)
	w.WriteHeader(http.StatusNoContent)
}
