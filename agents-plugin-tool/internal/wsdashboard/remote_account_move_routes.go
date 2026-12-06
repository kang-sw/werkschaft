package wsdashboard

import (
	"net/http"

	"github.com/kang-sw/devenv/internal/wsremote"
)

func (d *Daemon) handleRemoteAccountMove(w http.ResponseWriter, r *http.Request, b *wsremote.Bridge, path string) {
	if path == "move" {
		var req struct {
			RelayURL  string `json:"relay_url"`
			HostLabel string `json:"host_label"`
		}
		if !remoteChatBody(w, r, &req, false) {
			return
		}
		if err := b.Account().Move(r.Context(), req.RelayURL, req.HostLabel); err != nil {
			remoteAccountError(w, err)
			return
		}
		writeJSON(w, 200, b.Account().Status())
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if !remoteChatBody(w, r, &req, false) {
		return
	}
	if !req.Confirm {
		remoteChatError(w, 400, "confirmation_required", "legacy relay deletion confirmation required")
		return
	}
	out, err := b.DeleteLegacyRelay(r.Context())
	if err != nil {
		remoteAccountError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
