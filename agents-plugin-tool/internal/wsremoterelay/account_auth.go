package wsremoterelay

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// All helpers reading directory state run under Server.mu.
func (s *Server) hostToken(host, token string) bool {
	if token == "" {
		return false
	}
	if s.token != "" && equal(token, s.token) {
		return true
	}
	if !s.account.claimed() {
		return false
	}
	sub, ok := s.account.roster.HostByID(host)
	return ok && sub.Active && equal(tokenHash(token), sub.TokenHash)
}
func (s *Server) hostAuth(r *http.Request, host string) bool {
	return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") && s.hostToken(host, bearer(r))
}
func (s *Server) hostAuthError(host string) (int, string) {
	if s.token != "" {
		return 401, "unauthorized"
	}
	if s.account.claimed() {
		sub, ok := s.account.roster.HostByID(host)
		if ok && !sub.Revoked {
			return 401, "unauthorized"
		}
	}
	return 503, "unconfigured"
}
func (s *Server) accountHost(r *http.Request) string {
	if !s.account.claimed() || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || bearer(r) == "" {
		return ""
	}
	hash := tokenHash(bearer(r))
	for _, sub := range s.account.roster.Subjects() {
		if sub.Kind == "host" && sub.Active && equal(hash, sub.TokenHash) {
			return sub.SubjectID
		}
	}
	return ""
}

// deviceRequest validates before touching the replay cache. The caller has
// already checked route/query validity, so only successful reads consume nonces.
func (s *Server) deviceRequest(r *http.Request, body []byte) (string, string) {
	h := account.RequestHeaders{Device: r.Header.Get("X-WS-Device"), Timestamp: r.Header.Get("X-WS-Timestamp"), Nonce: r.Header.Get("X-WS-Nonce"), Signature: r.Header.Get("X-WS-Signature")}
	var signer ed25519.PublicKey
	if s.account.claimed() {
		for _, sub := range s.account.roster.Subjects() {
			if sub.Active && sub.Kind == "device" && sub.SubjectID == h.Device {
				pub, _ := base64.RawURLEncoding.DecodeString(sub.Ed25519Pub)
				signer = ed25519.PublicKey(pub)
				break
			}
		}
	}
	if signer == nil || account.VerifyRequest(signer, r.Method, r.URL.RequestURI(), tokenHash(string(body)), h) != nil {
		return "", "unauthorized"
	}
	ts, _ := strconv.ParseInt(h.Timestamp, 10, 64)
	now := s.now()
	requestTime := time.Unix(ts, 0)
	if now.Sub(requestTime) > 120*time.Second || requestTime.Sub(now) > 120*time.Second {
		return "", "stale_request"
	}
	key := HostSlot{h.Device, h.Nonce}
	if old, ok := s.account.nonces[key]; ok && now.Sub(old.At) < 300*time.Second {
		return "", "replayed_request"
	}
	d := DirectoryChange{Nonces: []RequestNonce{{DeviceID: h.Device, Nonce: h.Nonce, At: now}}}
	for k, n := range s.account.nonces {
		if now.Sub(n.At) >= 300*time.Second {
			d.DeleteNonces = append(d.DeleteNonces, k)
		}
	}
	// A reused but expired key is replaced, rather than deleted after insertion.
	for i := 0; i < len(d.DeleteNonces); i++ {
		if d.DeleteNonces[i] == key {
			d.DeleteNonces = append(d.DeleteNonces[:i], d.DeleteNonces[i+1:]...)
			break
		}
	}
	if err := s.commitAccount(d); err != nil {
		return "", "store_error"
	}
	return h.Device, ""
}
