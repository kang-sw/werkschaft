package wsremoteaccount

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// MeshPause is an account control record kept outside the roster log.
type MeshPause struct {
	AccountID string `json:"account_id"`
	PauseSeq  uint64 `json:"pause_seq"`
	Paused    bool   `json:"paused"`
	Issuer    string `json:"issuer"`
}
type SignedMeshPause struct {
	Record MeshPause `json:"record"`
	Sig    string    `json:"sig"`
}

func MeshPauseCanonical(p MeshPause) ([]byte, error) {
	if !hexSize(p.AccountID, 32) || p.PauseSeq == 0 || p.PauseSeq > maxInteger || !strings.HasPrefix(p.Issuer, "cert:") || !issuerOK(p.Issuer) {
		return nil, invalid()
	}
	type plain MeshPause
	return encode(struct {
		V    int    `json:"v"`
		Type string `json:"type"`
		plain
	}{1, "mesh_pause", plain(p)}), nil
}
func MeshPauseID(p MeshPause) (string, error) {
	b, e := MeshPauseCanonical(p)
	if e != nil {
		return "", e
	}
	return hash(b), nil
}
func (p MeshPause) MarshalJSON() ([]byte, error) { return MeshPauseCanonical(p) }
func (p *MeshPause) UnmarshalJSON(b []byte) error {
	m, e := object(b)
	if e != nil {
		return e
	}
	if !fields(m, map[string]byte{"v": 'n', "type": 's', "account_id": 's', "pause_seq": 'n', "paused": 'b', "issuer": 's'}) || string(m["v"]) != "1" {
		return invalid()
	}
	var typ string
	if json.Unmarshal(m["type"], &typ) != nil || typ != "mesh_pause" {
		return invalid()
	}
	type plain MeshPause
	var next plain
	if json.Unmarshal(b, &next) != nil {
		return invalid()
	}
	if _, e = MeshPauseCanonical(MeshPause(next)); e != nil {
		return e
	}
	*p = MeshPause(next)
	return nil
}
func (s SignedMeshPause) MarshalJSON() ([]byte, error) {
	b, e := MeshPauseCanonical(s.Record)
	if e != nil {
		return nil, e
	}
	if _, ok := decode64(s.Sig, 64); !ok {
		return nil, invalid()
	}
	return encode(struct {
		Record json.RawMessage `json:"record"`
		Sig    string          `json:"sig"`
	}{b, s.Sig}), nil
}
func (s *SignedMeshPause) UnmarshalJSON(b []byte) error {
	m, e := object(b)
	if e != nil {
		return e
	}
	if !fields(m, map[string]byte{"record": 'o', "sig": 's'}) {
		return invalid()
	}
	var next SignedMeshPause
	if json.Unmarshal(m["record"], &next.Record) != nil || json.Unmarshal(m["sig"], &next.Sig) != nil {
		return invalid()
	}
	if _, ok := decode64(next.Sig, 64); !ok {
		return invalid()
	}
	*s = next
	return nil
}
func SignMeshPause(priv ed25519.PrivateKey, p MeshPause) (SignedMeshPause, error) {
	b, e := MeshPauseCanonical(p)
	if e != nil {
		return SignedMeshPause{}, e
	}
	if len(priv) != ed25519.PrivateKeySize {
		return SignedMeshPause{}, refusal("invalid_signature")
	}
	return SignedMeshPause{p, base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, append([]byte(RecordDomain), b...)))}, nil
}
func VerifyMeshPauseSignature(pub ed25519.PublicKey, s SignedMeshPause) error {
	b, e := MeshPauseCanonical(s.Record)
	if e != nil {
		return e
	}
	sig, ok := decode64(s.Sig, 64)
	if !ok || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, append([]byte(RecordDomain), b...), sig) {
		return refusal("invalid_signature")
	}
	return nil
}

// ValidateMeshPause performs relay checks 2–7; storage handles retry and sequence.
func (r *Roster) ValidateMeshPause(s SignedMeshPause) error { return r.verifyMeshPause(s, false) }

// AcceptMeshPause verifies client authority and freshness without changing held state.
// An Error with Code "unknown_issuer" asks the caller to sync its verified
// roster and retry once; any refusal leaves the caller's held state unchanged.
func (r *Roster) AcceptMeshPause(s SignedMeshPause, highestSeq uint64) error {
	if e := r.verifyMeshPause(s, true); e != nil {
		return e
	}
	if s.Record.PauseSeq <= highestSeq {
		return refusal("stale_pause")
	}
	return nil
}
func (r *Roster) verifyMeshPause(s SignedMeshPause, client bool) error {
	if _, e := MeshPauseCanonical(s.Record); e != nil {
		return e
	}
	if _, ok := decode64(s.Sig, 64); !ok {
		return invalid()
	}
	if s.Record.AccountID != r.accountID {
		return refusal("account_mismatch")
	}
	ev := r.eval()
	id := s.Record.Issuer[5:]
	c, ok := ev.certs[id]
	if !ok {
		return refusal("unknown_issuer")
	}
	pub, _ := decode64(c.Cert.Ed25519Pub, 32)
	if e := VerifyMeshPauseSignature(ed25519.PublicKey(pub), s); e != nil {
		return e
	}
	if !ev.chain[id] || ((!client || !s.Record.Paused) && ev.revoked(c.Cert.Ed25519Pub)) {
		return refusal("issuer_invalid")
	}
	if !s.Record.Paused && !c.Cert.Approver {
		return refusal("not_approver")
	}
	return nil
}
