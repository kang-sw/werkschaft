package wsremoterelay

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func httpError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}
func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, MaxFrameBytes)
	d := json.NewDecoder(r.Body)
	if err := d.Decode(v); err != nil {
		httpError(w, 400, "invalid_body")
		return false
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		httpError(w, 400, "invalid_body")
		return false
	}
	return true
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	cors := accountCORS(r.URL.Path) || r.URL.Path == "/v1/health" || (len(parts) == 5 && parts[0] == "v1" && parts[1] == "hosts" && hostPattern.MatchString(parts[2]) && parts[3] == "pair" && (parts[4] == "redeem" || parts[4] == "status"))
	if cors {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if accountCORS(r.URL.Path) {
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-WS-Device, X-WS-Timestamp, X-WS-Nonce, X-WS-Signature")
		}
		w.Header().Set("Access-Control-Max-Age", "86400")
		if r.Method == "OPTIONS" {
			w.WriteHeader(204)
			return
		}
	}
	if r.URL.Path == "/v1/health" {
		if r.Method != "GET" {
			httpError(w, 405, "method_not_allowed")
			return
		}
		s.mu.Lock()
		closed := s.closed
		claimed := s.account.claimed()
		accountID := ""
		if claimed {
			accountID = s.account.roster.AccountID()
		}
		s.mu.Unlock()
		if closed {
			httpError(w, 503, "closed")
			return
		}
		writeJSON(w, 200, map[string]any{"status": "ok", "protocol": "ws-remote-relay/v1", "protocols": []string{"ws-remote-relay/v1", "ws-remote-relay/v2"}, "relay_version": 2, "account_claimed": claimed, "account_id": accountID})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v1/account/") {
		s.accountHTTP(w, r)
		return
	}
	if r.URL.Path == "/v1/mesh/ws" {
		s.meshSocket(w, r)
		return
	}
	if len(parts) < 4 || parts[0] != "v1" || parts[1] != "hosts" || !hostPattern.MatchString(parts[2]) {
		httpError(w, 404, "not_found")
		return
	}
	host := parts[2]
	route := strings.Join(parts[3:], "/")
	if route == "ws/host" || route == "ws/device" {
		s.socket(w, r, host, parts[4])
		return
	}

	if route != "pair/redeem" && route != "pair/status" {
		s.mu.Lock()
		authorized := s.hostAuth(r, host)
		status, code := s.hostAuthError(host)
		s.mu.Unlock()
		if !authorized {
			httpError(w, status, code)
			return
		}
	}
	// Body reads must never hold the shared tenant serialization lock.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Second))
	defer func() { _ = http.NewResponseController(w).SetReadDeadline(time.Time{}) }()
	var body struct {
		PairingCode   string `json:"pairing_code"`
		ClientBlob    string `json:"client_blob"`
		SlotID        string `json:"slot_id"`
		SlotTokenHash string `json:"slot_token_hash"`
		HostReplyBlob string `json:"host_reply_blob"`
	}
	if r.Method == "POST" && (route == "pair/redeem" || route == "pair/approve" || route == "pair/reject" || route == "slots/import") && !readBody(w, r, &body) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		httpError(w, 503, "closed")
		return
	}
	if route != "pair/redeem" && route != "pair/status" && !s.hostAuth(r, host) {
		status, code := s.hostAuthError(host)
		httpError(w, status, code)
		return
	}
	if route == "slots/import" {
		s.importSlot(w, r, host, body.SlotID, body.SlotTokenHash)
		return
	}
	if route == "pair/status" {
		if r.Method != "GET" {
			httpError(w, 405, "method_not_allowed")
			return
		}
		p, ok, err := s.findPair(host, r.URL.Query().Get("code"))
		if err != nil {
			httpError(w, 500, "store_error")
			return
		}
		if !ok {
			httpError(w, 404, "not_found")
			return
		}
		if p.RedeemHash == "" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || !equal(p.RedeemHash, tokenHash(bearer(r))) {
			httpError(w, 401, "unauthorized")
			return
		}
		if !p.ExpiresAt.After(s.now()) {
			httpError(w, 410, "expired")
			return
		}
		out := map[string]string{"status": "pending"}
		if p.Status == "approved" || p.Status == "rejected" {
			out["status"] = p.Status
			if p.Status == "approved" {
				out["slot_id"] = p.SlotID
				out["host_reply_blob"] = p.HostReplyBlob
			}
			if err := s.store.DeletePair(host, p.PairingCode); err != nil {
				httpError(w, 500, "store_error")
				return
			}
		}
		writeJSON(w, 200, out)
		return
	}
	if route == "pair/pending" {
		if r.Method != "GET" {
			httpError(w, 405, "method_not_allowed")
			return
		}
		pairs, err := s.store.Pairs(host)
		if err != nil {
			httpError(w, 500, "store_error")
			return
		}
		pending := []Pair{}
		for _, p := range pairs {
			if p.Status == "redeemed" && p.ExpiresAt.After(s.now()) {
				p.Status = "pending"
				pending = append(pending, p)
			}
		}
		writeJSON(w, 200, map[string]any{"pending": pending})
		return
	}
	if route == "slots" {
		if r.Method != "GET" {
			httpError(w, 405, "method_not_allowed")
			return
		}
		slots, err := s.store.Slots(host)
		if err != nil {
			httpError(w, 500, "store_error")
			return
		}
		writeJSON(w, 200, map[string]any{"slots": slots})
		return
	}
	if strings.HasPrefix(route, "slots/") && len(parts) == 5 {
		if r.Method != "DELETE" {
			httpError(w, 405, "method_not_allowed")
			return
		}
		slot := parts[4]
		if err := s.store.Revoke(host, slot); err != nil {
			httpError(w, 500, "store_error")
			return
		}
		key := deviceKey{host, slot}
		if p := s.devices[key]; p != nil {
			delete(s.devices, key)
			s.wakeSweep()
			s.presence(host, slot, "device_offline")
			p.shutdown(4001)
		}
		// A new registration of the same slot starts fresh rate buckets, never seqs.
		delete(s.buckets, "send/"+host+"/"+slot+"/"+string(ToHost))
		delete(s.buckets, "send/"+host+"/"+slot+"/"+string(ToDevice))
		w.WriteHeader(204)
		return
	}
	if route != "pair/create" && route != "pair/redeem" && route != "pair/approve" && route != "pair/reject" {
		httpError(w, 404, "not_found")
		return
	}
	if r.Method != "POST" {
		httpError(w, 405, "method_not_allowed")
		return
	}
	if route == "pair/create" {
		code, err := randomToken()
		if err != nil {
			httpError(w, 500, "entropy_error")
			return
		}
		p := Pair{PairingCode: code, ExpiresAt: s.now().UTC().Add(PairTTL), Status: "created"}
		if err := s.store.SavePair(host, p); err != nil {
			httpError(w, 500, "store_error")
			return
		}
		if p.ExpiresAt.Add(pairTombstoneGrace).After(s.pairExpiry) {
			s.pairExpiry = p.ExpiresAt.Add(pairTombstoneGrace)
		}
		s.wakeSweep()
		writeJSON(w, 201, map[string]any{"pairing_code": code, "expires_at": p.ExpiresAt})
		return
	}
	if route == "pair/redeem" && !s.allow("redeem/"+host, 10, 10.0/60) {
		httpError(w, 429, "rate_limited")
		return
	}
	p, ok, err := s.findPair(host, body.PairingCode)
	if err != nil {
		httpError(w, 500, "store_error")
		return
	}
	if !ok {
		httpError(w, 404, "not_found")
		return
	}
	if !p.ExpiresAt.After(s.now()) {
		httpError(w, 410, "expired")
		return
	}
	switch route {
	case "pair/redeem":
		if p.Status != "created" {
			httpError(w, 409, "already_redeemed")
			return
		}
		if body.ClientBlob == "" {
			httpError(w, 400, "invalid_body")
			return
		}
		ticket, err := randomToken()
		if err != nil {
			httpError(w, 500, "entropy_error")
			return
		}
		p.Status = "redeemed"
		p.ClientBlob = body.ClientBlob
		p.RedeemHash = tokenHash(ticket)
		if err := s.store.SavePair(host, p); err != nil {
			httpError(w, 500, "store_error")
			return
		}
		s.emit(s.hosts[host], Frame{Type: "pair_redeemed", PairingCode: p.PairingCode, ClientBlob: p.ClientBlob})
		writeJSON(w, 202, map[string]string{"status": "pending", "redeem_ticket": ticket})
	case "pair/approve", "pair/reject":
		if p.Status != "redeemed" {
			httpError(w, 409, "not_pending")
			return
		}
		p.Status = "rejected"
		if route == "pair/approve" {
			if !idPattern.MatchString(body.SlotID) || !hashPattern.MatchString(body.SlotTokenHash) || body.HostReplyBlob == "" {
				httpError(w, 400, "invalid_body")
				return
			}
			_, exists, err := s.hasSlot(host, body.SlotID)
			if err != nil {
				httpError(w, 500, "store_error")
				return
			}
			if exists {
				httpError(w, 409, "slot_exists")
				return
			}
			p.Status = "approved"
			p.SlotID = body.SlotID
			p.HostReplyBlob = body.HostReplyBlob
			err = s.store.Approve(host, p, Slot{body.SlotID, strings.ToLower(body.SlotTokenHash)})
			if err != nil {
				httpError(w, 500, "store_error")
				return
			}
		} else if err := s.store.SavePair(host, p); err != nil {
			httpError(w, 500, "store_error")
			return
		}
		writeJSON(w, 200, map[string]string{"status": p.Status})
	}
}
func (s *Server) findPair(host, code string) (Pair, bool, error) {
	return s.store.Pair(host, code)
}
