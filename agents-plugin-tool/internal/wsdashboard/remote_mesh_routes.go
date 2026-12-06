package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/kang-sw/devenv/internal/wsremote"
	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func remoteMeshError(w http.ResponseWriter, err error) {
	var local *account.Error
	if errors.As(err, &local) {
		status := 0
		switch local.Code {
		case "not_member", "stale_pause":
			status = 409
		case "not_approver":
			status = 403
		case "relay_unavailable":
			status = 502
		}
		if status != 0 {
			remoteChatError(w, status, local.Code, "mesh request failed")
			return
		}
	}
	remoteAccountError(w, err)
}
func remoteMeshBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	var raw json.RawMessage
	if !remoteChatBody(w, r, &raw, false) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		remoteChatError(w, 400, "invalid_request", "invalid JSON request body")
		return false
	}
	return true
}

// The caller applies the shared local viewer, origin and bridge gates.
func (d *Daemon) handleRemoteMesh(w http.ResponseWriter, r *http.Request, b *wsremote.Bridge, path string) {
	method := http.MethodPost
	switch path {
	case "":
		method = http.MethodGet
	case "/enabled", "/pause", "/breakers/reset":
	default:
		remoteChatError(w, 404, "not_found", "unknown mesh route")
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		remoteChatError(w, 405, "method_not_allowed", "method not allowed")
		return
	}
	mesh := b.Mesh()
	if path == "" {
		if mesh == nil {
			writeJSON(w, 200, wsremote.MeshStatus{Peers: []wsremote.MeshStatusPeer{}, Breakers: []wsremote.MeshStatusBreaker{}, RosterWarnings: []wsremote.MeshRosterWarning{}})
		} else {
			writeJSON(w, 200, mesh.Status())
		}
		return
	}
	var enabled, paused *bool
	var pairID string
	switch path {
	case "/enabled":
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if !remoteMeshBody(w, r, &body) {
			return
		}
		enabled = body.Enabled
	case "/pause":
		var body struct {
			Paused *bool `json:"paused"`
		}
		if !remoteMeshBody(w, r, &body) {
			return
		}
		paused = body.Paused
	case "/breakers/reset":
		var body struct {
			PairID string `json:"pair_id"`
		}
		if !remoteMeshBody(w, r, &body) {
			return
		}
		pairID = body.PairID
	}
	if path == "/enabled" && enabled == nil || path == "/pause" && paused == nil {
		remoteChatError(w, 400, "invalid_request", "boolean required")
		return
	}
	if mesh == nil {
		remoteChatError(w, 503, "bridge_unavailable", "remote mesh is unavailable")
		return
	}
	var status wsremote.MeshStatus
	var err error
	switch path {
	case "/enabled":
		status, err = mesh.SetEnabled(*enabled)
	case "/pause":
		status, err = mesh.SetPaused(r.Context(), *paused)
	case "/breakers/reset":
		status = mesh.ResetBreakers(pairID)
	}
	if err != nil {
		remoteMeshError(w, err)
		return
	}
	writeJSON(w, 200, status)
}
