package wsremoterelay

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func accountCORS(path string) bool {
	switch path {
	case "/v1/account/enrollments", "/v1/account/roster", "/v1/account/certs", "/v1/account/revocations", "/v1/account/grants":
		return true
	}
	return false
}
func strictJSON(body []byte, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	return dec.Decode(v) == nil && dec.Decode(new(any)) == io.EOF
}
func accountFailure(w http.ResponseWriter, code string) { httpError(w, account.Status(code), code) }

func (s *Server) accountHTTP(w http.ResponseWriter, r *http.Request) {
	// Bound reads before the directory serialization lock, as for v1 pairing.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxFrameBytes))
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		httpError(w, 503, "closed")
		return
	}
	route := strings.TrimPrefix(r.URL.Path, "/v1/account/")
	method := "POST"
	switch route {
	case "enrollments", "roster":
		method = "GET"
	case "bootstrap", "enroll", "certs", "revocations":
	case "grants":
		if r.Method == "GET" {
			method = "GET"
		}
	default:
		httpError(w, 404, "not_found")
		return
	}
	if r.Method != method {
		httpError(w, 405, "method_not_allowed")
		return
	}
	switch route {
	case "bootstrap":
		s.bootstrap(w, r, body, err)
	case "enroll":
		s.enroll(w, body, err)
	case "certs", "revocations":
		s.postRecord(w, route, body, err)
	case "grants":
		if method == "POST" {
			s.postGrant(w, r, body, err)
			return
		}
		if err != nil {
			httpError(w, 400, "invalid_body")
			return
		}
		device, code := s.deviceRequest(r, body)
		if code != "" {
			accountFailure(w, code)
			return
		}
		grants := []SlotGrant{}
		for _, g := range s.account.grants {
			if g.DeviceID == device {
				grants = append(grants, g)
			}
		}
		sort.Slice(grants, func(i, j int) bool { return grants[i].HostID < grants[j].HostID })
		writeJSON(w, 200, map[string]any{"grants": grants})
	case "enrollments", "roster":
		after := uint64(0)
		if route == "roster" {
			if raw := r.URL.Query().Get("after_seq"); raw != "" {
				n, e := strconv.ParseUint(raw, 10, 64)
				if e != nil || n > 1<<53-1 {
					httpError(w, 400, "invalid_body")
					return
				}
				after = n
			}
		}
		if err != nil {
			httpError(w, 400, "invalid_body")
			return
		}
		if s.accountHost(r) == "" {
			_, code := s.deviceRequest(r, body)
			if code != "" {
				accountFailure(w, code)
				return
			}
		}
		if route == "roster" {
			a := s.account.roster
			writeJSON(w, 200, map[string]any{"account_id": a.AccountID(), "root_pub": base64.RawURLEncoding.EncodeToString(a.RootPub()), "head": a.Head(), "entries": a.Entries(after)})
			return
		}
		pending := []PendingEnrollment{}
		for _, e := range s.account.enrollments {
			if e.ExpiresAt.After(s.now()) {
				pending = append(pending, e)
			}
		}
		sort.Slice(pending, func(i, j int) bool { return pending[i].EnrollmentID < pending[j].EnrollmentID })
		writeJSON(w, 200, map[string]any{"enrollments": pending})
	}
}
func (s *Server) bootstrap(w http.ResponseWriter, r *http.Request, body []byte, readErr error) {
	if !s.allow("account/bootstrap", 10, 10.0/60) {
		accountFailure(w, "rate_limited")
		return
	}
	if s.bootstrapToken == "" {
		accountFailure(w, "unconfigured")
		return
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || !equal(bearer(r), s.bootstrapToken) {
		accountFailure(w, "unauthorized")
		return
	}
	if s.account.claimed() {
		accountFailure(w, "already_claimed")
		return
	}
	var b struct {
		RootPub  string               `json:"root_pub"`
		HostCert account.SignedRecord `json:"host_cert"`
	}
	if readErr != nil || !strictJSON(body, &b) || b.HostCert.Cert == nil || b.HostCert.Cert.Kind != "host" || b.HostCert.Cert.Issuer != "root:"+b.RootPub {
		accountFailure(w, "invalid_record")
		return
	}
	pub, e := base64.RawURLEncoding.Strict().DecodeString(b.RootPub)
	if e != nil || len(pub) != 32 || base64.RawURLEncoding.EncodeToString(pub) != b.RootPub || b.HostCert.Cert.Ed25519Pub == b.RootPub {
		accountFailure(w, "invalid_record")
		return
	}
	roster, e := account.NewRoster(pub)
	if e != nil {
		accountFailure(w, "invalid_record")
		return
	}
	entry, _, e := roster.Append(b.HostCert)
	if e != nil {
		accountFailure(w, accountErrorCode(e))
		return
	}
	if e = s.commitAccount(DirectoryChange{RootPub: b.RootPub, Entry: &entry}); e != nil {
		accountFailure(w, "store_error")
		return
	}
	s.account.roster = roster
	id, _ := account.RecordID(entry.Record)
	writeJSON(w, 201, map[string]any{"account_id": roster.AccountID(), "record_id": id, "seq": entry.Seq, "head": roster.Head()})
}
func (s *Server) postRecord(w http.ResponseWriter, route string, body []byte, readErr error) {
	if !s.account.claimed() {
		accountFailure(w, "unclaimed")
		return
	}
	var signed account.SignedRecord
	if readErr != nil || json.Unmarshal(body, &signed) != nil || (route == "certs" && signed.Cert == nil) || (route == "revocations" && signed.Revocation == nil) {
		accountFailure(w, "invalid_record")
		return
	}
	old := s.account.roster
	// A shallow copy is insufficient: Append owns mutable log slices and caches.
	next, err := account.NewRoster(old.RootPub())
	if err == nil {
		err = next.Extend(old.Entries(0))
	}
	if err != nil {
		accountFailure(w, "store_error")
		return
	}
	entry, exists, err := next.Append(signed)
	if err != nil {
		accountFailure(w, accountErrorCode(err))
		return
	}
	status := 200
	if !exists {
		delta := s.accountEffects(old.Subjects(), next.Subjects())
		delta.Entry = &entry
		if c := signed.Cert; c != nil && c.Kind == "host" {
			for id, e := range s.account.enrollments {
				if e.HostID == c.SubjectID && e.Ed25519Pub == c.Ed25519Pub {
					delta.DeleteEnrollments = append(delta.DeleteEnrollments, id)
				}
			}
		}
		if err = s.commitAccount(delta); err != nil {
			accountFailure(w, "store_error")
			return
		}
		s.account.roster = next
		s.closeAccountSockets(delta)
		status = 201
	}
	id, _ := account.RecordID(entry.Record)
	writeJSON(w, status, map[string]any{"record_id": id, "seq": entry.Seq, "head": s.account.roster.Head()})
}
func (s *Server) enroll(w http.ResponseWriter, body []byte, readErr error) {
	if !s.allow("account/enroll", 10, 10.0/60) {
		accountFailure(w, "rate_limited")
		return
	}
	if !s.account.claimed() {
		accountFailure(w, "unclaimed")
		return
	}
	var e account.Enrollment
	if readErr != nil || !strictJSON(body, &e) {
		accountFailure(w, "invalid_record")
		return
	}
	id, err := account.EnrollmentID(e)
	if err != nil {
		accountFailure(w, "invalid_record")
		return
	}
	roster := s.account.roster
	if e.AccountID != roster.AccountID() {
		accountFailure(w, "account_mismatch")
		return
	}
	if sub, ok := roster.Subject(e.Ed25519Pub); ok && sub.Revoked {
		accountFailure(w, "revoked_subject")
		return
	}
	for _, sub := range roster.Subjects() {
		if sub.Kind == "host" && !sub.Revoked && sub.Ed25519Pub != e.Ed25519Pub {
			if sub.SubjectID == e.HostID {
				accountFailure(w, "subject_conflict")
				return
			}
		}
	}
	// Conflicts include hashes on historical certificates of an unrevoked host.
	for _, entry := range roster.Entries(0) {
		if c := entry.Cert; c != nil && c.Kind == "host" && c.Ed25519Pub != e.Ed25519Pub && c.TokenHash == e.TokenHash {
			sub, _ := roster.Subject(c.Ed25519Pub)
			if !sub.Revoked {
				accountFailure(w, "token_conflict")
				return
			}
		}
	}
	if old, ok := s.account.enrollments[id]; ok && old.ExpiresAt.After(s.now()) {
		writeJSON(w, 202, map[string]any{"enrollment_id": id, "expires_at": old.ExpiresAt})
		return
	}
	d := DirectoryChange{}
	count := 0
	for id, p := range s.account.enrollments {
		if p.ExpiresAt.After(s.now()) {
			count++
		} else {
			d.DeleteEnrollments = append(d.DeleteEnrollments, id)
		}
	}
	if count >= 128 {
		accountFailure(w, "rate_limited")
		return
	}
	p := PendingEnrollment{EnrollmentID: id, ExpiresAt: s.now().UTC().Add(10 * time.Minute), HostID: e.HostID, HostLabel: e.HostLabel, X25519Pub: e.X25519Pub, Ed25519Pub: e.Ed25519Pub, TokenHash: e.TokenHash}
	// Replacing an expired enrollment must not delete the fresh record.
	for i, k := range d.DeleteEnrollments {
		if k == id {
			d.DeleteEnrollments = append(d.DeleteEnrollments[:i], d.DeleteEnrollments[i+1:]...)
			break
		}
	}
	d.Enrollments = []PendingEnrollment{p}
	if err = s.commitAccount(d); err != nil {
		accountFailure(w, "store_error")
		return
	}
	writeJSON(w, 202, map[string]any{"enrollment_id": id, "expires_at": p.ExpiresAt})
}
