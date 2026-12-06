package wsremoterelay

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
)

func (s *Server) postGrant(w http.ResponseWriter, r *http.Request, body []byte, readErr error) {
	host := s.accountHost(r)
	if host == "" {
		accountFailure(w, "unauthorized")
		return
	}
	var g SlotGrant
	var members map[string]json.RawMessage
	_ = json.Unmarshal(body, &members)
	// Host mismatch precedes validation of the remaining body.
	var routing struct {
		HostID string `json:"host_id"`
	}
	if readErr == nil {
		_ = json.Unmarshal(body, &routing)
	}
	if routing.HostID != "" && routing.HostID != host {
		httpError(w, 403, "host_mismatch")
		return
	}
	if readErr != nil || !strictJSON(body, &g) || len(members) != 6 || len(members["sealed"]) == 0 || string(members["sealed"]) == "null" || !idPattern.MatchString(g.GrantID) || !idPattern.MatchString(g.SlotID) || g.HostID == "" || g.DeviceID == "" || !canonical64(g.Nonce, 16, 16) || !canonical64(g.Sealed, 0, 8192) {
		httpError(w, 400, "invalid_body")
		return
	}
	if g.HostID != host {
		httpError(w, 403, "host_mismatch")
		return
	}
	found := false
	for _, sub := range s.account.roster.Subjects() {
		if sub.Kind == "device" && sub.SubjectID == g.DeviceID && sub.Active {
			found = true
			break
		}
	}
	if !found {
		httpError(w, 404, "unknown_device")
		return
	}
	if err := s.commitAccount(DirectoryChange{Grants: []SlotGrant{g}}); err != nil {
		accountFailure(w, "store_error")
		return
	}
	writeJSON(w, 201, map[string]string{"status": "stored"})
}
func canonical64(s string, min, max int) bool {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(b) >= min && len(b) <= max && base64.RawURLEncoding.EncodeToString(b) == s
}
func (s *Server) importSlot(w http.ResponseWriter, r *http.Request, host, slot, hash string) {
	if r.Method != "POST" {
		httpError(w, 405, "method_not_allowed")
		return
	}
	if !idPattern.MatchString(slot) || !hashPattern.MatchString(hash) {
		httpError(w, 400, "invalid_body")
		return
	}
	_, exists, err := s.hasSlot(host, slot)
	if err != nil {
		accountFailure(w, "store_error")
		return
	}
	if exists {
		httpError(w, 409, "slot_exists")
		return
	}
	if err = s.store.SaveSlot(host, Slot{slot, strings.ToLower(hash)}); err != nil {
		accountFailure(w, "store_error")
		return
	}
	writeJSON(w, 201, map[string]string{"status": "imported"})
}
