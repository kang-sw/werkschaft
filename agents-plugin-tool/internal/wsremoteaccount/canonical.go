package wsremoteaccount

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var hostPattern = regexp.MustCompile(`^[a-z0-9_-]{8,64}$`)
var hexPattern = regexp.MustCompile(`^[0-9a-f]+$`)

func hexSize(s string, n int) bool { return len(s) == n && hexPattern.MatchString(s) }
func decode64(s string, n int) ([]byte, bool) {
	b, e := base64.RawURLEncoding.Strict().DecodeString(s)
	return b, e == nil && len(b) == n && base64.RawURLEncoding.EncodeToString(b) == s
}
func textOK(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, c := range s {
		if c < 32 || c == 127 || c == 0x2028 || c == 0x2029 {
			return false
		}
	}
	return true
}
func stringsOK(values ...string) bool {
	for _, s := range values {
		if !textOK(s) {
			return false
		}
	}
	return true
}
func labelOK(s string) bool { return len(s) >= 1 && len(s) <= 128 && textOK(s) }
func issuerOK(s string) bool {
	if strings.HasPrefix(s, "root:") {
		_, ok := decode64(s[5:], 32)
		return ok
	}
	return strings.HasPrefix(s, "cert:") && hexSize(s[5:], 64)
}
func keysOK(x, ed string) bool { _, a := decode64(x, 32); _, b := decode64(ed, 32); return a && b }
func encode(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		panic(err)
	} // Only validated, concrete wire structs reach this helper.
	return bytes.TrimSuffix(b.Bytes(), []byte{'\n'})
}
func certOK(c *Cert) bool {
	if !hexSize(c.AccountID, 32) || !labelOK(c.Label) || !keysOK(c.X25519Pub, c.Ed25519Pub) || !issuerOK(c.Issuer) ||
		!stringsOK(c.Kind, c.SubjectID, c.TokenHash) {
		return false
	}
	switch c.Kind {
	case "host":
		return hostPattern.MatchString(c.SubjectID) && hexSize(c.TokenHash, 64)
	case "device":
		b, _ := decode64(c.Ed25519Pub, 32)
		return c.SubjectID == DeviceID(b) && c.TokenHash == ""
	default:
		return false
	}
}

// Canonical validates the record's syntax and emits the exact signing bytes.
// Root-key equality and roster-relative constraints are checked by Append.
func Canonical(r Record) ([]byte, error) {
	if (r.Cert == nil) == (r.Revocation == nil) {
		return nil, refusal("invalid_record")
	}
	switch {
	case r.Cert != nil:
		if !certOK(r.Cert) {
			return nil, refusal("invalid_record")
		}
		return encode(struct {
			V    int    `json:"v"`
			Type string `json:"type"`
			*Cert
		}{1, "cert", r.Cert}), nil
	case r.Revocation != nil:
		v := r.Revocation
		_, keyOK := decode64(v.SubjectEd25519Pub, 32)
		if !hexSize(v.AccountID, 32) || !keyOK || !issuerOK(v.Issuer) || v.SinceLogSeq > maxInteger || !hexSize(v.SinceHash, 64) ||
			(v.Mode != "retire" && v.Mode != "compromised") || (v.Mode == "retire" && (v.SinceLogSeq != 0 || v.SinceHash != ZeroHash)) {
			return nil, refusal("invalid_record")
		}
		return encode(struct {
			V    int    `json:"v"`
			Type string `json:"type"`
			*Revocation
		}{1, "revoke", v}), nil
	default:
		return nil, refusal("invalid_record")
	}
}
func EnrollmentCanonical(e Enrollment) ([]byte, error) {
	if !hexSize(e.AccountID, 32) || !hostPattern.MatchString(e.HostID) || !labelOK(e.HostLabel) || !keysOK(e.X25519Pub, e.Ed25519Pub) || !hexSize(e.TokenHash, 64) {
		return nil, refusal("invalid_record")
	}
	return encode(struct {
		V    int    `json:"v"`
		Type string `json:"type"`
		Enrollment
	}{1, "enroll", e}), nil
}
func EnrollmentID(e Enrollment) (string, error) {
	b, err := EnrollmentCanonical(e)
	if err != nil {
		return "", err
	}
	return hash(b), nil
}
func SAS(e Enrollment) (string, error) {
	b, err := EnrollmentCanonical(e)
	if err != nil {
		return "", err
	}
	// The same SHA-256 bytes drive both the enrollment ID and the SAS.
	h := shaBytes(b)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(h[:4])%1000000), nil
}
