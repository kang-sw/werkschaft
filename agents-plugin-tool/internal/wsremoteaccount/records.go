package wsremoteaccount

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
)

const (
	RecordDomain  = "ws-remote-account-v1/record\n"
	RequestDomain = "ws-remote-account-v1/request\n"
	ZeroHash      = "0000000000000000000000000000000000000000000000000000000000000000"
	maxInteger    = uint64(1<<53 - 1)
)

// Error is a protocol refusal. Code is the account endpoint error code.
type Error struct{ Code string }

func (e *Error) Error() string  { return e.Code }
func refusal(code string) error { return &Error{Code: code} }

// Status maps protocol refusals to their HTTP response status.
func Status(code string) int {
	switch code {
	case "invalid_record":
		return 400
	case "unauthorized", "stale_request", "replayed_request":
		return 401
	case "unknown_issuer", "invalid_signature", "issuer_invalid":
		return 403
	case "unknown_subject":
		return 404
	case "account_mismatch", "revoked_subject", "subject_conflict", "token_conflict", "head_mismatch", "unclaimed", "already_claimed":
		return 409
	case "rate_limited":
		return 429
	case "unconfigured":
		return 503
	default:
		return 500
	}
}
func hash(b []byte) string              { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func AccountID(rootPub []byte) string   { return hash(rootPub)[:32] }
func DeviceID(edPub []byte) string      { return "dev-" + hash(edPub)[:16] }
func AccountSlotID(edPub []byte) string { return "acct-" + hash(edPub)[:16] }
func TokenHash(token string) string     { return hash([]byte(token)) }

type Cert struct {
	AccountID  string `json:"account_id"`
	Kind       string `json:"kind"`
	SubjectID  string `json:"subject_id"`
	Label      string `json:"label"`
	X25519Pub  string `json:"x25519_pub"`
	Ed25519Pub string `json:"ed25519_pub"`
	Approver   bool   `json:"approver"`
	TokenHash  string `json:"token_hash"`
	Issuer     string `json:"issuer"`
}
type Revocation struct {
	AccountID         string `json:"account_id"`
	SubjectEd25519Pub string `json:"subject_ed25519_pub"`
	Mode              string `json:"mode"`
	SinceLogSeq       uint64 `json:"since_log_seq"`
	SinceHash         string `json:"since_hash"`
	Issuer            string `json:"issuer"`
}
type Enrollment struct {
	AccountID  string `json:"account_id"`
	HostID     string `json:"host_id"`
	HostLabel  string `json:"host_label"`
	X25519Pub  string `json:"x25519_pub"`
	Ed25519Pub string `json:"ed25519_pub"`
	TokenHash  string `json:"token_hash"`
}

// Record is a tagged union. Exactly one member must be non-nil.
// New record kinds belong in Canonical and UnmarshalJSON's type switches.
type Record struct {
	*Cert
	*Revocation
}

func (r Record) MarshalJSON() ([]byte, error) { return Canonical(r) }
func (r Record) account() string {
	if r.Cert != nil {
		return r.Cert.AccountID
	}
	return r.Revocation.AccountID
}
func (r Record) issuer() string {
	if r.Cert != nil {
		return r.Cert.Issuer
	}
	return r.Revocation.Issuer
}
func (r Record) clone() Record {
	if r.Cert != nil {
		c := *r.Cert
		r.Cert = &c
	}
	if r.Revocation != nil {
		v := *r.Revocation
		r.Revocation = &v
	}
	return r
}
func RecordID(r Record) (string, error) {
	b, e := Canonical(r)
	if e != nil {
		return "", e
	}
	return hash(b), nil
}

type SignedRecord struct {
	Record
	Sig string
}

func (s SignedRecord) MarshalJSON() ([]byte, error) {
	b, e := Canonical(s.Record)
	if e != nil {
		return nil, e
	}
	if _, ok := decode64(s.Sig, ed25519.SignatureSize); !ok {
		return nil, refusal("invalid_record")
	}
	return encode(struct {
		Record json.RawMessage `json:"record"`
		Sig    string          `json:"sig"`
	}{b, s.Sig}), nil
}
func Sign(priv ed25519.PrivateKey, r Record) (SignedRecord, error) {
	b, e := Canonical(r)
	if e != nil {
		return SignedRecord{}, e
	}
	if len(priv) != ed25519.PrivateKeySize {
		return SignedRecord{}, refusal("invalid_signature")
	}
	sig := ed25519.Sign(priv, append([]byte(RecordDomain), b...))
	return SignedRecord{Record: r.clone(), Sig: base64.RawURLEncoding.EncodeToString(sig)}, nil
}
func VerifySignature(pub ed25519.PublicKey, s SignedRecord) error {
	b, e := Canonical(s.Record)
	if e != nil {
		return e
	}
	sig, ok := decode64(s.Sig, ed25519.SignatureSize)
	if !ok || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, append([]byte(RecordDomain), b...), sig) {
		return refusal("invalid_signature")
	}
	return nil
}
