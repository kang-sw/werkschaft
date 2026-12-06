package wsremoteaccount

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
)

func TestCanonicalBoundariesAndStrictDecoding(t *testing.T) {
	r := cert("h", "host", "host-one", "root:"+pub("root"), true)
	r.Cert.Label = strings.Repeat("é", 64)
	if _, e := Canonical(r); e != nil {
		t.Fatal("128 UTF-8 bytes refused", e)
	}
	r.Cert.Label = "<&> \"\\ café 😀"
	b, e := Canonical(r)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(b, []byte("\\u003c")) || bytes.Contains(b, []byte("\\u0026")) {
		t.Fatalf("HTML escaped: %s", b)
	}
	// These explicit bytes pin the member order and Go/JS escaping agreement.
	want := `{"v":1,"type":"cert","account_id":"` + r.Cert.AccountID + `","kind":"host","subject_id":"host-one","label":"<&> \"\\ café 😀","x25519_pub":"` + r.Cert.X25519Pub + `","ed25519_pub":"` + pub("h") + `","approver":true,"token_hash":"` + r.Cert.TokenHash + `","issuer":"root:` + pub("root") + `"}`
	if string(b) != want {
		t.Fatalf("got %s\nwant %s", b, want)
	}
	for _, input := range []string{
		strings.Replace(string(b), "\"v\":1", "\"v\":1.0", 1),
		strings.Replace(string(b), "\"v\":1", "\"v\":-0", 1),
		strings.Replace(string(b), "\"v\":1", "\"v\":01", 1),
		strings.Replace(string(b), "\"account_id\"", "\"Account_ID\"", 1),
		strings.Replace(string(b), "\"subject_id\":\"host-one\"", "\"subject_id\":\"\\udc00\"", 1),
		strings.Replace(string(b), "\"subject_id\":\"host-one\"", "\"subject_id\":\"\\ud800x\"", 1),
		string(b) + " {}",
		string(append([]byte{'{'}, 255, '}')),
	} {
		var got Record
		if json.Unmarshal([]byte(input), &got) == nil {
			t.Fatalf("accepted %q", input)
		}
	}
	var got Record
	// A correctly paired surrogate escape decodes to a valid scalar.
	ascii := cert("h", "host", "host-one", "root:"+pub("root"), false)
	ascii.Cert.Label = "emoji"
	ab, _ := Canonical(ascii)
	ab = bytes.Replace(ab, []byte("\"emoji\""), []byte("\"\\ud83d\\ude00\""), 1)
	if e = json.Unmarshal(ab, &got); e != nil || got.Cert.Label != "😀" {
		t.Fatalf("valid surrogate pair: %v", e)
	}
	rev := Record{Revocation: &Revocation{AccountID: r.Cert.AccountID, SubjectEd25519Pub: pub("a"), Mode: "compromised", SinceLogSeq: maxInteger, SinceHash: ZeroHash, Issuer: r.Cert.Issuer}}
	if _, e := Canonical(rev); e != nil {
		t.Fatal("max integer refused", e)
	}
	rev.Revocation.SinceLogSeq++
	if _, e := Canonical(rev); code(e) != "invalid_record" {
		t.Fatal("overflow accepted", e)
	}
	if _, e := Canonical(Record{Cert: r.Cert, Revocation: rev.Revocation}); code(e) != "invalid_record" {
		t.Fatal("multiple union arms")
	}
}

func TestSignedAndEntryWireBoundaries(t *testing.T) {
	rec := cert("h", "host", "host-one", "root:"+pub("root"), true)
	s := signed(t, "root", rec)
	b, e := s.MarshalJSON()
	if e != nil {
		t.Fatal(e)
	}
	canonical, _ := Canonical(rec)
	if !bytes.HasPrefix(b, append([]byte(`{"record":`), canonical...)) {
		t.Fatal("signed member order")
	}
	for _, input := range []string{
		`{}`, `null`, `[]`,
		`{"record":` + string(canonical) + `,"sig":null}`,
		`{"record":` + string(canonical) + `,"sig":3}`,
		`{"record":` + string(canonical) + `,"sig":"` + s.Sig + `="}`,
		`{"record":` + string(canonical) + `,"sig":"` + s.Sig[:85] + `B"}`,
		strings.Replace(string(b), "\"sig\"", "\"Sig\"", 1),
		strings.TrimSuffix(string(b), "}") + `,"record":` + string(canonical) + `}`,
	} {
		var got SignedRecord
		if json.Unmarshal([]byte(input), &got) == nil {
			t.Fatalf("accepted signed wire: %s", input)
		}
	}
	entry := Entry{Seq: 1, PrevHash: ZeroHash, SignedRecord: s}
	eb, e := entry.MarshalJSON()
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.HasPrefix(eb, []byte(`{"seq":1,"prev_hash":"`+ZeroHash+`","record":`)) {
		t.Fatal("entry member order")
	}
	var decoded Entry
	if e = json.Unmarshal(eb, &decoded); e != nil {
		t.Fatal(e)
	}
	if decoded.Seq != 1 || decoded.PrevHash != ZeroHash || rid(t, decoded.Record) != rid(t, rec) {
		t.Fatal("entry round trip")
	}
	for _, bad := range []string{
		strings.Replace(string(eb), "\"seq\":1", "\"seq\":1e0", 1),
		strings.Replace(string(eb), "\"seq\":1", "\"seq\":0", 1),
		strings.Replace(string(eb), ZeroHash, "UPPERCASE", 1),
		strings.TrimSuffix(string(eb), "}") + `,"seq":2}`,
		strings.TrimSuffix(string(eb), "}") + `,"extra":null}`,
	} {
		if json.Unmarshal([]byte(bad), &decoded) == nil {
			t.Fatalf("accepted entry %s", bad)
		}
	}
}

func TestRequestBindingAndMalformedHeaders(t *testing.T) {
	body := TokenHash("")
	headers, e := SignRequest(key("a"), "GET", "/v1/account/roster?after_seq=0", body, 100, "0123456789abcdef")
	if e != nil {
		t.Fatal(e)
	}
	public := key("a").Public().(ed25519.PublicKey)
	valid := func(method, path, hash string, h RequestHeaders) bool {
		return VerifyRequest(public, method, path, hash, h) == nil
	}
	if !valid("GET", "/v1/account/roster?after_seq=0", body, headers) {
		t.Fatal("valid request")
	}
	if valid("get", "/v1/account/roster?after_seq=0", body, headers) || valid("GET", "/v1/account/roster", body, headers) || valid("GET", "/v1/account/roster?after_seq=0", TokenHash(" "), headers) {
		t.Fatal("unbound request")
	}
	for _, mutate := range []func(*RequestHeaders){
		func(h *RequestHeaders) { h.Device = DeviceID(key("b").Public().(ed25519.PublicKey)) },
		func(h *RequestHeaders) { h.Timestamp = "0100" },
		func(h *RequestHeaders) { h.Timestamp = "-1" },
		func(h *RequestHeaders) { h.Timestamp = "1e2" },
		func(h *RequestHeaders) { h.Timestamp = "9007199254740992" },
		func(h *RequestHeaders) { h.Timestamp = "101" },
		func(h *RequestHeaders) { h.Nonce = "short" },
		func(h *RequestHeaders) { h.Nonce = "0123456789abcdef=" },
		func(h *RequestHeaders) { h.Signature += "=" },
	} {
		h := headers
		mutate(&h)
		if valid("GET", "/v1/account/roster?after_seq=0", body, h) {
			t.Fatalf("accepted headers %+v", h)
		}
	}
	if RequestCanonical("GET", "/x", body, -1, "0123456789abcdef") != nil {
		t.Fatal("negative timestamp")
	}
	if _, e = SignRequest(nil, "GET", "/x", body, 100, "0123456789abcdef"); code(e) != "unauthorized" {
		t.Fatal("bad private key")
	}
	if e = VerifyRequest(nil, "GET", "/x", body, headers); code(e) != "unauthorized" {
		t.Fatal("bad public key")
	}
}

func TestRosterCopiesLatestMetadataAndRepeatedCompromise(t *testing.T) {
	r := roster(t)
	root := "root:" + pub("root")
	c := cert("a", "device", "", root, true)
	appendOK(t, r, signed(t, "root", c))
	h := cert("h", "host", "host-one", "cert:"+rid(t, c), true)
	appendOK(t, r, signed(t, "a", h))
	h2 := h.clone()
	h2.Cert.Label = "new label"
	h2.Cert.X25519Pub = xpub("b")
	h2.Cert.TokenHash = TokenHash("rotated")
	h2.Cert.Approver = false
	appendOK(t, r, signed(t, "a", h2))
	s, ok := r.HostByID("host-one")
	if !ok || !s.Active || !s.Approver || s.Label != "new label" || s.X25519Pub != xpub("b") || s.TokenHash != TokenHash("rotated") || s.LatestSeq != 3 {
		t.Fatalf("latest/any approver: %+v", s)
	}
	s.Certs[0] = "mutated"
	rootCopy := r.RootPub()
	rootCopy[0] ^= 255
	got, _ := r.Subject(pub("h"))
	if got.Certs[0] == "mutated" || bytes.Equal(rootCopy, r.RootPub()) {
		t.Fatal("leaked storage")
	}
	// Retire first, then compromise retroactively; minimum since wins forever.
	appendOK(t, r, signed(t, "root", revoke(r, "a", "retire", root, 0)))
	appendOK(t, r, signed(t, "root", revoke(r, "a", "compromised", root, 2)))
	s, _ = r.Subject(pub("h"))
	if !s.Active || !s.Approver || s.Label != h.Cert.Label || s.TokenHash != h.Cert.TokenHash {
		t.Fatalf("older valid certificate selection: %+v", s)
	}
	appendOK(t, r, signed(t, "root", revoke(r, "a", "compromised", root, 1)))
	s, _ = r.Subject(pub("h"))
	if s.Active || s.Revoked || s.Approver || s.TokenHash != h2.Cert.TokenHash {
		t.Fatalf("inactive metadata: %+v", s)
	}
	appendOK(t, r, signed(t, "root", revoke(r, "a", "compromised", root, 3)))
	s, _ = r.Subject(pub("h"))
	if s.Active {
		t.Fatal("later boundary undid earlier compromise")
	}
	appendOK(t, r, signed(t, "root", revoke(r, "h", "retire", root, 0)))
	replacement := cert("other", "host", "host-one", root, false)
	replacement.Cert.TokenHash = h.Cert.TokenHash
	appendOK(t, r, signed(t, "root", replacement))
	s, _ = r.HostByID("host-one")
	if s.Ed25519Pub != pub("other") || !s.Active {
		t.Fatal("ID/token reuse after key revocation")
	}
	if len(r.Affected(pub("other"), "retire", 0)) != 1 {
		t.Fatal("retire preview")
	}
	if len(r.Affected(pub("other"), "lost", 0)) != 0 || len(r.Affected(pub("other"), "compromised", 1000)) != 0 || len(r.Affected(pub("unknown"), "retire", 0)) != 0 {
		t.Fatal("invalid preview")
	}
}

func TestAcceptancePrecedenceAndPermanentRevocations(t *testing.T) {
	r := roster(t)
	root := "root:" + pub("root")
	a := cert("a", "device", "", root, true)
	appendOK(t, r, signed(t, "root", a))
	host := cert("h", "host", "host-one", root, true)
	appendOK(t, r, signed(t, "root", host))
	// A delegated revocation remains permanent when its issuer later loses
	// chain validity. It is not reinterpreted as an invalid certificate.
	rev := revoke(r, "h", "retire", "cert:"+rid(t, a), 0)
	appendOK(t, r, signed(t, "a", rev))
	appendOK(t, r, signed(t, "root", revoke(r, "a", "compromised", root, 0)))
	_, exists, e := r.Append(signed(t, "a", rev))
	if e != nil || !exists {
		t.Fatalf("permanent revoke retry: %v", e)
	}
	if s, _ := r.Subject(pub("h")); !s.Revoked {
		t.Fatal("revocation lost")
	}
	bad := signed(t, "root", host)
	bad.Sig = signed(t, "b", host).Sig
	if _, _, e = r.Append(bad); code(e) != "invalid_signature" {
		t.Fatal("signature before revoked-subject", e)
	}
	for _, n := range []int{0, 31, 33} {
		if _, e = NewRoster(make([]byte, n)); code(e) != "invalid_record" {
			t.Fatal("root length", n)
		}
	}
	rootSubject := cert("root", "host", "host-root", root, true)
	if _, _, e = r.Append(signed(t, "root", rootSubject)); code(e) != "invalid_record" {
		t.Fatal("root certified itself", e)
	}
	foreign := cert("other", "host", "host-foreign", "root:"+pub("b"), false)
	if _, _, e = r.Append(signed(t, "b", foreign)); code(e) != "issuer_invalid" {
		t.Fatal("foreign root", e)
	}
}
