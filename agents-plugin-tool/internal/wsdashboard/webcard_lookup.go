package wsdashboard

import (
	"encoding/json"
	"io"
	"net/http"
)

// webCardLookupPath is a T0 machine-only endpoint. Its bearer is the pinned
// daemon's endpoint token, never a browser cookie or a session credential.
const webCardLookupPath = "/internal/webcard/lookup"

func (d *Daemon) handleWebCardLookup(w http.ResponseWriter, r *http.Request) {
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if len(r.Header.Values("Origin")) != 0 {
		http.Error(w, "browser origin refused", http.StatusForbidden)
		return
	}
	if !d.endpointBearer(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		ID     string `json:"id"`
		Origin string `json:"origin"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, webRequestLimit))
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "the body names id and origin", http.StatusBadRequest)
		return
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]bool{"active": d.web.activeRegistration(req.ID, req.Origin)})
}

// activeRegistration consults only recorded registrations, never a requested
// hostname's syntactic loopback shape. The currently bound listener must still
// have that exact origin; an old port is invalid immediately after a rebind.
func (g *webRegistry) activeRegistration(id, origin string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.byID[id]
	if g.closed || e == nil || e.ln == nil {
		return false
	}
	now := g.now()
	g.pruneLeases(e, now)
	if e.origins[origin] > 0 {
		// Extract no authority from origin: compare to the exact origins
		// constructed from the three permitted registration viewer hosts.
		for _, host := range []string{"127.0.0.1", "localhost", "::1"} {
			if origin == webEntryOrigin(e, host, e.ln.port) {
				return true
			}
		}
	}
	_, registered := e.legacyOrigins[origin]
	return registered
}
