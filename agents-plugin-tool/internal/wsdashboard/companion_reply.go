package wsdashboard

import (
	"net/http"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const companionReplyRoute = "/api/companion/phone/render"

// Render from the in-memory thread: derived HTML never enters the message ring.
func (d *Daemon) handleCompanionReply(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !companionReadMethod(w, r) {
		return
	}
	id := r.URL.Query().Get("message")
	for _, msg := range d.companionPhone.Snapshot().Messages {
		if msg.ID != id {
			continue
		}
		if msg.Sender != "companion" {
			http.NotFound(w, r)
			return
		}
		rendered := wswhiteboard.RenderText(msg.Text, wswhiteboard.TextTargets{HTML: true, Mermaid: true, ViewKey: "companion:" + id})
		writeJSON(w, http.StatusOK, map[string]string{"html": string(rendered)})
		return
	}
	http.NotFound(w, r)
}
