package wsremoteaccount

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
)

func key(name string) ed25519.PrivateKey {
	h := sha256.Sum256([]byte(name))
	return ed25519.NewKeyFromSeed(h[:])
}
func pub(name string) string {
	return base64.RawURLEncoding.EncodeToString(key(name).Public().(ed25519.PublicKey))
}
func cert(name, kind, id, issuer string, approver bool) Record {
	if kind == "device" {
		id = DeviceID(key(name).Public().(ed25519.PublicKey))
	}
	token := ""
	if kind == "host" {
		token = TokenHash("token-" + name)
	}
	return Record{Cert: &Cert{AccountID: AccountID(key("root").Public().(ed25519.PublicKey)), Kind: kind, SubjectID: id, Label: name, X25519Pub: xpub(name), Ed25519Pub: pub(name), Approver: approver, TokenHash: token, Issuer: issuer}}
}
func signed(t *testing.T, name string, r Record) SignedRecord {
	t.Helper()
	s, e := Sign(key(name), r)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func rid(t *testing.T, r Record) string {
	t.Helper()
	id, e := RecordID(r)
	if e != nil {
		t.Fatal(e)
	}
	return id
}
func roster(t *testing.T) *Roster {
	t.Helper()
	r, e := NewRoster(key("root").Public().(ed25519.PublicKey))
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func appendOK(t *testing.T, r *Roster, s SignedRecord) Entry {
	t.Helper()
	e, exists, err := r.Append(s)
	if err != nil || exists {
		t.Fatalf("append: exists=%v err=%v", exists, err)
	}
	return e
}
func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestStrictWireAndCanonical(t *testing.T) {
	r := cert("host", "host", "host-one", "root:"+pub("root"), true)
	b, e := Canonical(r)
	if e != nil {
		t.Fatal(e)
	}
	if string(b[:20]) != "{\"v\":1,\"type\":\"cert\"" {
		t.Fatalf("canonical: %s", b)
	}
	s := signed(t, "root", r)
	wire, e := s.MarshalJSON()
	if e != nil {
		t.Fatal(e)
	}
	var got SignedRecord
	if e = json.Unmarshal(wire, &got); e != nil {
		t.Fatal(e)
	}
	if e = VerifySignature(key("root").Public().(ed25519.PublicKey), got); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{
		`{"record":null,"sig":""}`, `{"record":{},"sig":""}`,
		string(wire[:len(wire)-1]) + `,"extra":1}`,
		string(wire[:len(wire)-1]) + `,"sig":"x"}`,
	} {
		if json.Unmarshal([]byte(bad), &got) == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	r.Cert.Label = "<host>&😀"
	b, e = Canonical(r)
	if e != nil {
		t.Fatal(e)
	}
	if string(b) == "" {
		t.Fatal("empty")
	}
	for _, label := range []string{"", "\n", "\u007f", "\u2028", "\u2029", string([]byte{255})} {
		r.Cert.Label = label
		if _, e = Canonical(r); code(e) != "invalid_record" {
			t.Fatalf("label %q: %v", label, e)
		}
	}
}

func TestRosterPerLinkAndAtomicExtend(t *testing.T) {
	r := roster(t)
	root := "root:" + pub("root")
	a := cert("a", "device", "", root, true)
	ae := appendOK(t, r, signed(t, "root", a))
	b := cert("b", "host", "host-two", "cert:"+rid(t, a), true)
	appendOK(t, r, signed(t, "a", b))
	rev := Record{Revocation: &Revocation{AccountID: r.AccountID(), SubjectEd25519Pub: pub("a"), Mode: "retire", SinceHash: ZeroHash, Issuer: root}}
	appendOK(t, r, signed(t, "root", rev))
	c := cert("c", "host", "host-three", "cert:"+rid(t, b), false)
	appendOK(t, r, signed(t, "b", c))
	if s, ok := r.Subject(pub("c")); !ok || !s.Active {
		t.Fatal("per-link certificate lost")
	}
	if _, _, err := r.Append(ae.SignedRecord); code(err) != "revoked_subject" {
		t.Fatalf("repost: %v", err)
	}
	before := r.Head()
	d := cert("d", "host", "host-four", root, false)
	s := signed(t, "root", d)
	if err := r.Extend([]Entry{{Seq: before.Seq + 1, PrevHash: before.Hash, SignedRecord: s}, {Seq: before.Seq + 3, PrevHash: ZeroHash, SignedRecord: s}}); err == nil {
		t.Fatal("accepted gap")
	}
	if r.Head() != before {
		t.Fatal("Extend mutated on failure")
	}
	entries := r.Entries(0)
	entries[0].SignedRecord.Cert.Label = "mutation"
	if r.Entries(0)[0].Cert.Label == "mutation" {
		t.Fatal("alias")
	}
}

func TestCompromisePreviewAndRecertification(t *testing.T) {
	r := roster(t)
	root := "root:" + pub("root")
	a := cert("a", "device", "", root, true)
	appendOK(t, r, signed(t, "root", a))
	h := cert("h", "host", "host-one", "cert:"+rid(t, a), true)
	appendOK(t, r, signed(t, "a", h))
	child := cert("child", "host", "host-child", "cert:"+rid(t, h), false)
	appendOK(t, r, signed(t, "h", child))
	before := r.Subjects()
	affected := r.Affected(pub("a"), "compromised", 1)
	if len(affected) != 3 || r.Head().Seq != 3 {
		t.Fatalf("preview: %v", affected)
	}
	rev := Record{Revocation: &Revocation{AccountID: r.AccountID(), SubjectEd25519Pub: pub("a"), Mode: "compromised", SinceLogSeq: 1, SinceHash: r.hashAt(1), Issuer: root}}
	appendOK(t, r, signed(t, "root", rev))
	if len(ActiveDiff(before, r.Subjects())) != 3 {
		t.Fatal("diff")
	}
	h.Cert.Issuer = root
	appendOK(t, r, signed(t, "root", h))
	hs, _ := r.Subject(pub("h"))
	cs, _ := r.Subject(pub("child"))
	if !hs.Active || cs.Active || hs.TokenHash != TokenHash("token-h") {
		t.Fatalf("reactivation: %+v %+v", hs, cs)
	}
}
