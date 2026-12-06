package wsremoteaccount

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"unicode/utf8"
)

func invalid() error { return refusal("invalid_record") }

// jsonUnicodeOK closes encoding/json's replacement-character recovery:
// invalid UTF-8 and lone UTF-16 surrogate escapes must never become signed text.
func jsonUnicodeOK(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for i := 0; i < len(b); i++ {
		if b[i] != '"' {
			continue
		}
		i++
		for i < len(b) && b[i] != '"' {
			if b[i] == '\\' {
				i++
				if i >= len(b) {
					return false
				}
				if b[i] == 'u' {
					if i+4 >= len(b) {
						return false
					}
					n, e := strconv.ParseUint(string(b[i+1:i+5]), 16, 16)
					if e != nil {
						return false
					}
					i += 4
					if n >= 0xd800 && n <= 0xdbff {
						if i+6 >= len(b) || b[i+1] != '\\' || b[i+2] != 'u' {
							return false
						}
						low, e := strconv.ParseUint(string(b[i+3:i+7]), 16, 16)
						if e != nil || low < 0xdc00 || low > 0xdfff {
							return false
						}
						i += 6
					} else if n >= 0xdc00 && n <= 0xdfff {
						return false
					}
				}
			}
			i++
		}
	}
	return true
}
func object(b []byte) (map[string]json.RawMessage, error) {
	if !jsonUnicodeOK(b) {
		return nil, invalid()
	}
	d := json.NewDecoder(bytes.NewReader(b))
	token, e := d.Token()
	if e != nil || token != json.Delim('{') {
		return nil, invalid()
	}
	m := map[string]json.RawMessage{}
	for d.More() {
		token, e = d.Token()
		if e != nil {
			return nil, invalid()
		}
		k, ok := token.(string)
		if !ok {
			return nil, invalid()
		}
		if _, exists := m[k]; exists {
			return nil, invalid()
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, invalid()
		}
		m[k] = bytes.TrimSpace(v)
	}
	if token, e = d.Token(); e != nil || token != json.Delim('}') {
		return nil, invalid()
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, invalid()
	}
	return m, nil
}
func fields(m map[string]json.RawMessage, schema map[string]byte) bool {
	if len(m) != len(schema) {
		return false
	}
	for k, t := range schema {
		v, ok := m[k]
		if !ok || len(v) == 0 {
			return false
		}
		switch t {
		case 's':
			if v[0] != '"' {
				return false
			}
		case 'b':
			if string(v) != "true" && string(v) != "false" {
				return false
			}
		case 'n':
			if _, ok := unsigned(v); !ok {
				return false
			}
		case 'o':
			if v[0] != '{' {
				return false
			}
		}
	}
	return true
}
func unsigned(b []byte) (uint64, bool) {
	if len(b) == 0 || (len(b) > 1 && b[0] == '0') {
		return 0, false
	}
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, e := strconv.ParseUint(string(b), 10, 64)
	return n, e == nil && n <= maxInteger
}
func (r *Record) UnmarshalJSON(b []byte) error {
	m, e := object(b)
	if e != nil {
		return e
	}
	var typ string
	if json.Unmarshal(m["type"], &typ) != nil || string(m["v"]) != "1" {
		return invalid()
	}
	var next Record
	switch typ {
	case "cert":
		if !fields(m, map[string]byte{"v": 'n', "type": 's', "account_id": 's', "kind": 's', "subject_id": 's', "label": 's', "x25519_pub": 's', "ed25519_pub": 's', "approver": 'b', "token_hash": 's', "issuer": 's'}) {
			return invalid()
		}
		next.Cert = &Cert{}
		if json.Unmarshal(b, next.Cert) != nil {
			return invalid()
		}
	case "revoke":
		if !fields(m, map[string]byte{"v": 'n', "type": 's', "account_id": 's', "subject_ed25519_pub": 's', "mode": 's', "since_log_seq": 'n', "since_hash": 's', "issuer": 's'}) {
			return invalid()
		}
		next.Revocation = &Revocation{}
		if json.Unmarshal(b, next.Revocation) != nil {
			return invalid()
		}
	default:
		return invalid()
	}
	if _, e := Canonical(next); e != nil {
		return e
	}
	*r = next
	return nil
}
func signedMembers(m map[string]json.RawMessage) (SignedRecord, error) {
	var s SignedRecord
	if json.Unmarshal(m["record"], &s.Record) != nil || json.Unmarshal(m["sig"], &s.Sig) != nil {
		return s, invalid()
	}
	if _, ok := decode64(s.Sig, 64); !ok {
		return s, invalid()
	}
	return s, nil
}
func (s *SignedRecord) UnmarshalJSON(b []byte) error {
	m, e := object(b)
	if e != nil {
		return e
	}
	if !fields(m, map[string]byte{"record": 'o', "sig": 's'}) {
		return invalid()
	}
	next, e := signedMembers(m)
	if e != nil {
		return e
	}
	*s = next
	return nil
}
func (e *Entry) UnmarshalJSON(b []byte) error {
	m, err := object(b)
	if err != nil {
		return err
	}
	if !fields(m, map[string]byte{"seq": 'n', "prev_hash": 's', "record": 'o', "sig": 's'}) {
		return invalid()
	}
	seq, _ := unsigned(m["seq"])
	var prev string
	if seq == 0 || json.Unmarshal(m["prev_hash"], &prev) != nil || !hexSize(prev, 64) {
		return invalid()
	}
	s, err := signedMembers(m)
	if err != nil {
		return err
	}
	*e = Entry{Seq: seq, PrevHash: prev, SignedRecord: s}
	return nil
}
