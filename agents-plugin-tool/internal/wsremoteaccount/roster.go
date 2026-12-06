package wsremoteaccount

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"strings"
)

// Roster is an in-memory verified log pinned to one account root.
type Roster struct {
	root       ed25519.PublicKey
	rootRef    string
	accountID  string
	entries    []Entry
	hashes     []string
	evaluation *evaluation
}

func NewRoster(rootPub []byte) (*Roster, error) {
	if len(rootPub) != ed25519.PublicKeySize {
		return nil, invalid()
	}
	root := append(ed25519.PublicKey(nil), rootPub...)
	return &Roster{root: root, rootRef: "root:" + base64.RawURLEncoding.EncodeToString(root), accountID: AccountID(root)}, nil
}
func (r *Roster) RootPub() []byte   { return append([]byte(nil), r.root...) }
func (r *Roster) AccountID() string { return r.accountID }
func (r *Roster) Head() Head        { return Head{uint64(len(r.entries)), r.hashAt(uint64(len(r.entries)))} }
func (r *Roster) hashAt(seq uint64) string {
	if seq == 0 {
		return ZeroHash
	}
	if seq > uint64(len(r.hashes)) {
		return ""
	}
	return r.hashes[seq-1]
}
func (r *Roster) Entries(afterSeq uint64) []Entry {
	result := make([]Entry, 0)
	for _, e := range r.entries {
		if e.Seq > afterSeq {
			result = append(result, e.clone())
		}
	}
	return result
}
func (r *Roster) eval() *evaluation {
	if r.evaluation == nil {
		r.evaluation = r.evaluate()
	}
	return r.evaluation
}

// Append applies the account post acceptance checks, in protocol order.
// An accepted retry returns its original entry. Returned records are copies.
func (r *Roster) Append(s SignedRecord) (entry Entry, existed bool, err error) {
	fail := func(c string) (Entry, bool, error) { return Entry{}, false, refusal(c) }
	if _, err = Canonical(s.Record); err != nil {
		return Entry{}, false, err
	}
	if _, ok := decode64(s.Sig, ed25519.SignatureSize); !ok {
		return fail("invalid_record")
	}
	if s.Cert != nil {
		b, _ := decode64(s.Cert.Ed25519Pub, 32)
		if bytes.Equal(b, r.root) {
			return fail("invalid_record")
		}
	}
	if s.account() != r.accountID {
		return fail("account_mismatch")
	}
	ev := r.eval()
	issuer := s.issuer()
	var signer ed25519.PublicKey
	if strings.HasPrefix(issuer, "root:") {
		b, _ := decode64(issuer[5:], 32)
		signer = ed25519.PublicKey(b)
	} else {
		e, ok := ev.certs[issuer[5:]]
		if !ok {
			return fail("unknown_issuer")
		}
		b, _ := decode64(e.Cert.Ed25519Pub, 32)
		signer = ed25519.PublicKey(b)
	}
	if err = VerifySignature(signer, s); err != nil {
		return Entry{}, false, err
	}
	if s.Cert != nil && ev.revoked(s.Cert.Ed25519Pub) {
		return fail("revoked_subject")
	}
	id, _ := RecordID(s.Record)
	for _, e := range r.entries {
		eid, _ := RecordID(e.Record)
		if id == eid {
			if e.Cert != nil && !ev.chain[id] {
				return fail("issuer_invalid")
			}
			return e.clone(), true, nil
		}
	}
	seq := uint64(len(r.entries)) + 1
	if seq > maxInteger {
		return fail("invalid_record")
	}
	if !ev.issuerOK(issuer, seq, r.rootRef) {
		return fail("issuer_invalid")
	}
	if s.Cert != nil {
		c := s.Cert
		for _, e := range r.entries {
			if e.Cert == nil {
				continue
			}
			old := e.Cert
			if old.Ed25519Pub == c.Ed25519Pub && (old.Kind != c.Kind || old.SubjectID != c.SubjectID) {
				return fail("subject_conflict")
			}
			if old.Ed25519Pub != c.Ed25519Pub && old.SubjectID == c.SubjectID && !ev.revoked(old.Ed25519Pub) {
				return fail("subject_conflict")
			}
		}
		if c.Kind == "host" {
			for _, e := range r.entries {
				if e.Cert != nil && e.Cert.Kind == "host" && e.Cert.Ed25519Pub != c.Ed25519Pub && e.Cert.TokenHash == c.TokenHash && !ev.revoked(e.Cert.Ed25519Pub) {
					return fail("token_conflict")
				}
			}
		}
	} else {
		v := s.Revocation
		if _, ok := ev.subjects[v.SubjectEd25519Pub]; !ok {
			return fail("unknown_subject")
		}
		if v.SinceLogSeq > r.Head().Seq {
			return fail("invalid_record")
		}
		if v.SinceHash != r.hashAt(v.SinceLogSeq) {
			return fail("head_mismatch")
		}
	}
	entry = Entry{Seq: seq, PrevHash: r.Head().Hash, SignedRecord: SignedRecord{Record: s.Record.clone(), Sig: s.Sig}}
	r.entries = append(r.entries, entry)
	r.hashes = append(r.hashes, EntryHash(seq, entry.PrevHash, id))
	r.evaluation = nil
	return entry.clone(), false, nil
}

// Extend atomically verifies a contiguous suffix against the pinned head and
// the same acceptance checks as Append. Any rejected entry leaves r unchanged.
func (r *Roster) Extend(entries []Entry) error {
	next := *r
	next.entries = append([]Entry(nil), r.entries...)
	next.hashes = append([]string(nil), r.hashes...)
	for _, e := range entries {
		h := next.Head()
		if e.Seq != h.Seq+1 || e.PrevHash != h.Hash {
			return refusal("head_mismatch")
		}
		_, exists, err := next.Append(e.SignedRecord)
		if err != nil {
			return err
		}
		if exists {
			return invalid()
		}
	}
	*r = next
	return nil
}
