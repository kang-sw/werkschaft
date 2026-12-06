package wsremoteaccount

import (
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
)

func xpub(name string) string {
	k, e := ecdh.X25519().NewPrivateKey(key(name).Seed())
	if e != nil {
		panic(e)
	}
	return base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes())
}
func revoke(r *Roster, subject, mode, issuer string, since uint64) Record {
	return Record{Revocation: &Revocation{AccountID: r.AccountID(), SubjectEd25519Pub: pub(subject), Mode: mode, SinceLogSeq: since, SinceHash: r.hashAt(since), Issuer: issuer}}
}

type rosterBuilder struct {
	t *testing.T
	v rosterVector
	r *Roster
}

func builder(t *testing.T, name string) *rosterBuilder {
	return &rosterBuilder{t: t, v: rosterVector{Name: name, RootKey: "root"}, r: roster(t)}
}
func (b *rosterBuilder) step(name, signer string, r Record, seq uint64, err string, exists bool) {
	b.t.Helper()
	s := signed(b.t, signer, r)
	before := b.r.Head()
	e, gotExists, gotErr := b.r.Append(s)
	if code(gotErr) != err || gotExists != exists || (gotErr == nil && e.Seq != seq) {
		b.t.Fatalf("building %s/%s: seq=%d existed=%v err=%v (want %d %v %s)", b.v.Name, name, e.Seq, gotExists, gotErr, seq, exists, err)
	}
	if (gotErr != nil || gotExists) && b.r.Head() != before {
		b.t.Fatal("mutated on refusal")
	}
	b.v.Appends = append(b.v.Appends, appendVector{Name: name, SignedRecord: s, Seq: seq, Error: err, Existed: exists})
}

// expected describes semantic states independently of the roster evaluator.
// Each key's metadata certificate is supplied explicitly; certificate lists
// and latest sequence come only from successful, non-idempotent fixture steps.
type expectedSubject struct {
	key                       string
	metadata                  Record
	active, revoked, approver bool
}

func (b *rosterBuilder) finish(expected ...expectedSubject) rosterVector {
	for _, want := range expected {
		c := want.metadata.Cert
		s := Subject{Kind: c.Kind, SubjectID: c.SubjectID, Label: c.Label, X25519Pub: c.X25519Pub, Ed25519Pub: pub(want.key), TokenHash: c.TokenHash, Active: want.active, Revoked: want.revoked, Approver: want.approver}
		if want.revoked {
			s.TokenHash = ""
		}
		for _, step := range b.v.Appends {
			if step.Error == "" && !step.Existed && step.SignedRecord.Cert != nil && step.SignedRecord.Cert.Ed25519Pub == pub(want.key) {
				s.Certs = append(s.Certs, rid(b.t, step.SignedRecord.Record))
				s.LatestSeq = step.Seq
			}
		}
		b.v.Subjects = append(b.v.Subjects, s)
	}
	sort.Slice(b.v.Subjects, func(i, j int) bool { return b.v.Subjects[i].Ed25519Pub < b.v.Subjects[j].Ed25519Pub })
	checkRosterVector(b.t, b.v)
	return b.v
}
func generateVectors(t *testing.T) accountVectors {
	v := accountVectors{Format: "ws-remote-account-v1", Description: "UTF-8 canonical strings are exact signing bytes; keys are named 32-byte Ed25519 seeds (also X25519 scalars). Append outcomes and final subject states are normative; errors do not advance the head. Extend failures are atomic. All hashes are lowercase SHA-256 hex.", Keys: map[string]string{}}
	for _, name := range []string{"root", "bootstrap", "a", "b", "h", "safe", "child", "grand", "other", "unpriv", "thief", "good"} {
		v.Keys[name] = seedHex(name)
	}
	root := "root:" + pub("root")
	bootstrap := cert("bootstrap", "host", "host-root", root, true)
	a := cert("a", "device", "", root, true)
	h := cert("h", "host", "host-one", "cert:"+rid(t, a), true)
	unicode := cert("other", "host", "host-unicode", root, false)
	unicode.Cert.Label = "Work <&> \"\\ café 😀"
	for _, item := range []struct {
		name, signer string
		r            Record
	}{
		{"bootstrap-host", "root", bootstrap}, {"approver-device", "root", a}, {"delegated-host", "a", h}, {"unicode-label", "root", unicode},
	} {
		b, e := Canonical(item.r)
		if e != nil {
			t.Fatal(e)
		}
		v.Records = append(v.Records, recordVector{Name: item.name, Record: json.RawMessage(b), Canonical: string(b), RecordID: rid(t, item.r), SigningKey: item.signer, Signature: signed(t, item.signer, item.r).Sig})
	}
	enroll := Enrollment{AccountID: roster(t).AccountID(), HostID: "host-enroll", HostLabel: "New <host>", X25519Pub: xpub("h"), Ed25519Pub: pub("h"), TokenHash: TokenHash("enrollment-token")}

	for i := 0; i < 2; i++ {
		name := "enrollment"
		if i == 1 {
			name = "sas-leading-zeros"
			for n := 0; ; n++ {
				enroll.HostLabel = fmt.Sprintf("Leading zero %d", n)
				sas, _ := SAS(enroll)
				if strings.HasPrefix(sas, "00") {
					break
				}
			}
		}
		b, _ := EnrollmentCanonical(enroll)
		id, _ := EnrollmentID(enroll)
		sas, _ := SAS(enroll)
		v.Enrollments = append(v.Enrollments, enrollmentVector{Name: name, Enrollment: enroll, Canonical: string(b), EnrollmentID: id, SAS: sas})
	}
	prev := ZeroHash
	for i, c := range v.Records {
		seq := uint64(i + 1)
		h := EntryHash(seq, prev, c.RecordID)
		v.EntryHashes = append(v.EntryHashes, entryVector{seq, prev, c.RecordID, h})
		prev = h
	}
	for _, c := range []requestVector{
		{Name: "get-query-verbatim", SigningKey: "a", Method: "GET", Path: "/v1/account/roster?after_seq=2&z=%2f", Body: "", TS: 1796529600, Nonce: "0123456789abcdef"},
		{Name: "post-exact-body", SigningKey: "a", Method: "POST", Path: "/v1/account/example?b=2&a=1", Body: "{\"label\":\"café <&>\"}\n", TS: 1796529601, Nonce: "AbCdEfGhIjKlMnOp_-09"},
	} {
		c.BodySHA256 = TokenHash(c.Body)
		c.Canonical = string(RequestCanonical(c.Method, c.Path, c.BodySHA256, c.TS, c.Nonce))
		c.Headers, _ = SignRequest(key(c.SigningKey), c.Method, c.Path, c.BodySHA256, c.TS, c.Nonce)
		v.Requests = append(v.Requests, c)
	}
	v.Refusals = refusalVectors(t, bootstrap)
	b := builder(t, "bootstrap-delegation-retire-and-errors")
	b.step("root-issued-bootstrap-host", "root", bootstrap, 1, "", false)
	b.step("root-issued-approver-device", "root", a, 2, "", false)
	b.step("device-approves-host", "a", h, 3, "", false)
	unknown := cert("other", "host", "host-unknown", "cert:"+strings.Repeat("f", 64), false)
	b.step("unknown-issuer", "root", unknown, 0, "unknown_issuer", false)
	mismatch := cert("other", "host", "host-other", root, false)
	mismatch.Cert.AccountID = strings.Repeat("0", 32)
	b.step("wrong-account", "root", mismatch, 0, "account_mismatch", false)
	bad := cert("other", "host", "host-other", root, false)
	b.step("bad-signature", "a", bad, 0, "invalid_signature", false)
	unpriv := cert("unpriv", "device", "", root, false)
	b.step("non-approver-device", "root", unpriv, 4, "", false)
	notAuthorized := cert("other", "host", "host-other", "cert:"+rid(t, unpriv), false)
	b.step("issuer-without-approver", "unpriv", notAuthorized, 0, "issuer_invalid", false)
	b.step("idempotent-cert", "root", bootstrap, 1, "", true)
	differentID := bootstrap.clone()
	differentID.Cert.SubjectID = "host-renamed"
	b.step("key-bound-to-other-id", "root", differentID, 0, "subject_conflict", false)
	differentKind := cert("bootstrap", "device", "", root, true)
	b.step("key-bound-to-other-kind", "root", differentKind, 0, "subject_conflict", false)
	sameID := cert("other", "host", "host-root", root, false)
	b.step("id-bound-to-other-key", "root", sameID, 0, "subject_conflict", false)
	tokenConflict := cert("other", "host", "host-other", root, false)
	tokenConflict.Cert.TokenHash = bootstrap.Cert.TokenHash
	b.step("token-held-by-other-host", "root", tokenConflict, 0, "token_conflict", false)
	b.step("unknown-subject", "root", revoke(b.r, "other", "retire", root, 0), 0, "unknown_subject", false)
	future := revoke(b.r, "a", "compromised", root, 99)
	future.Revocation.SinceHash = ZeroHash
	b.step("since-above-head", "root", future, 0, "invalid_record", false)
	wrongHash := revoke(b.r, "a", "compromised", root, 1)
	wrongHash.Revocation.SinceHash = ZeroHash
	b.step("since-hash-mismatch", "root", wrongHash, 0, "head_mismatch", false)
	retire := revoke(b.r, "a", "retire", root, 0)
	b.step("retire-approver", "root", retire, 5, "", false)
	b.step("replay-revoked-subject-cert", "root", a, 0, "revoked_subject", false)
	b.step("retired-issuer-new-cert", "a", cert("other", "host", "host-other", "cert:"+rid(t, a), false), 0, "issuer_invalid", false)
	b.step("retire-keeps-old-child-idempotent", "a", h, 3, "", true)
	child := cert("child", "host", "host-child", "cert:"+rid(t, h), false)
	b.step("per-link-issuance-after-ancestor-retire", "h", child, 6, "", false)
	b.step("idempotent-revocation", "root", retire, 5, "", true)
	v.Rosters = append(v.Rosters, b.finish(
		expectedSubject{"bootstrap", bootstrap, true, false, true}, expectedSubject{"a", a, false, true, false},
		expectedSubject{"h", h, true, false, true}, expectedSubject{"unpriv", unpriv, true, false, false}, expectedSubject{"child", child, true, false, false},
	))
	b = builder(t, "compromise-transitive-and-explicit-recertification")
	b.step("bootstrap", "root", bootstrap, 1, "", false)
	b.step("approver-a", "root", a, 2, "", false)
	safe := cert("safe", "host", "host-safe", "cert:"+rid(t, a), true)
	b.step("at-known-good-boundary", "a", safe, 3, "", false)
	otherApprover := cert("b", "device", "", root, true)
	b.step("independent-approver", "root", otherApprover, 4, "", false)
	b.step("later-host", "a", h, 5, "", false)
	child = cert("child", "host", "host-child", "cert:"+rid(t, h), true)
	b.step("later-child", "h", child, 6, "", false)
	grand := cert("grand", "host", "host-grand", "cert:"+rid(t, child), false)
	b.step("later-grandchild", "child", grand, 7, "", false)
	compromise := revoke(b.r, "a", "compromised", root, 3)
	b.step("compromise-since-known-good", "root", compromise, 8, "", false)
	b.step("replay-invalidated-chain", "a", h, 0, "issuer_invalid", false)
	b.step("compromised-issuer-new-cert", "a", cert("other", "host", "host-other", "cert:"+rid(t, a), false), 0, "issuer_invalid", false)
	b.step("recert-revoked-key-refused", "root", a, 0, "revoked_subject", false)
	heldToken := cert("other", "host", "host-other", root, false)
	heldToken.Cert.TokenHash = h.Cert.TokenHash
	b.step("inactive-host-reserves-token", "root", heldToken, 0, "token_conflict", false)
	b.step("inactive-host-reserves-id", "root", cert("other", "host", "host-one", root, false), 0, "subject_conflict", false)
	h2 := h.clone()
	h2.Cert.Issuer = "cert:" + rid(t, otherApprover)
	b.step("recert-host-same-token", "b", h2, 9, "", false)
	// A checkpoint scenario proves children remain inactive after only their
	// parent's re-certification; later steps restore each issuer edge explicitly.
	checkpoint := *b
	checkpoint.v.Appends = append([]appendVector(nil), b.v.Appends...)
	checkpoint.v.Name = "recert-parent-does-not-restore-old-children"
	v.Rosters = append(v.Rosters, checkpoint.finish(
		expectedSubject{"bootstrap", bootstrap, true, false, true}, expectedSubject{"a", a, false, true, false}, expectedSubject{"safe", safe, true, false, true}, expectedSubject{"b", otherApprover, true, false, true},
		expectedSubject{"h", h2, true, false, true}, expectedSubject{"child", child, false, false, false}, expectedSubject{"grand", grand, false, false, false},
	))
	child2 := child.clone()
	child2.Cert.Issuer = "cert:" + rid(t, h2)
	b.step("recert-child-one-by-one", "h", child2, 10, "", false)
	grand2 := grand.clone()
	grand2.Cert.Issuer = "cert:" + rid(t, child2)
	b.step("recert-grandchild-one-by-one", "child", grand2, 11, "", false)
	v.Rosters = append(v.Rosters, b.finish(
		expectedSubject{"bootstrap", bootstrap, true, false, true}, expectedSubject{"a", a, false, true, false}, expectedSubject{"safe", safe, true, false, true}, expectedSubject{"b", otherApprover, true, false, true},
		expectedSubject{"h", h2, true, false, true}, expectedSubject{"child", child2, true, false, true}, expectedSubject{"grand", grand2, true, false, false},
	))
	for _, c := range []struct {
		name string
		r    Record
	}{
		{"retire", retire}, {"compromised-prefix-bound", compromise},
	} {
		bytes, _ := Canonical(c.r)
		v.Records = append(v.Records, recordVector{Name: c.name, Record: bytes, Canonical: string(bytes), RecordID: rid(t, c.r), SigningKey: "root", Signature: signed(t, "root", c.r).Sig})
	}
	v.Extends = extendVectors(t, bootstrap, a)
	return v
}

func refusalVectors(t *testing.T, valid Record) []refusalVector {
	t.Helper()
	base, _ := Canonical(valid)
	var result []refusalVector
	add := func(name string, input []byte) {
		result = append(result, refusalVector{Name: name, Input: input, Error: "invalid_record"})
	}
	mutate := func(name, field string, value any) {
		var m map[string]any
		if err := json.Unmarshal(base, &m); err != nil {
			t.Fatal(err)
		}
		m[field] = value
		b, _ := json.Marshal(m)
		add(name, b)
	}
	var fields map[string]any
	_ = json.Unmarshal(base, &fields)
	names := make([]string, 0, len(fields))
	for k := range fields {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, field := range names {
		var m map[string]any
		_ = json.Unmarshal(base, &m)
		delete(m, field)
		b, _ := json.Marshal(m)
		add("missing-"+field, b)
		mutate("null-"+field, field, nil)
		wrong := any(7)
		if field == "v" {
			wrong = "1"
		}
		if field == "approver" {
			wrong = "true"
		}
		mutate("wrong-type-"+field, field, wrong)
	}
	mutate("unknown-member", "extra", true)
	mutate("unsupported-version", "v", 2)
	mutate("unsupported-record-type", "type", "mesh_pause")
	mutate("bad-account-id", "account_id", strings.Repeat("a", 31))
	mutate("upper-account-id", "account_id", strings.Repeat("A", 32))
	mutate("bad-host-id", "subject_id", "UPPERCASE")
	mutate("short-host-id", "subject_id", "short")
	mutate("long-host-id", "subject_id", strings.Repeat("x", 65))
	mutate("empty-label", "label", "")
	mutate("long-label", "label", strings.Repeat("é", 65))
	for _, s := range []struct{ name, text string }{{"control", "a\nb"}, {"delete", "a\x7fb"}, {"line-separator", "a\u2028b"}, {"paragraph-separator", "a\u2029b"}} {
		mutate(s.name, "label", s.text)
	}
	mutate("padded-ed-key", "ed25519_pub", pub("h")+"=")
	mutate("short-ed-key", "ed25519_pub", "AA")
	mutate("short-x-key", "x25519_pub", "AA")
	mutate("noncanonical-key-tail", "ed25519_pub", pub("h")[:42]+"B")
	mutate("bad-kind", "kind", "server")
	mutate("host-empty-token", "token_hash", "")
	mutate("uppercase-token", "token_hash", strings.Repeat("A", 64))
	mutate("root-issuer-short", "issuer", "root:AA")
	mutate("cert-issuer-uppercase", "issuer", "cert:"+strings.Repeat("A", 64))
	mutate("unknown-issuer-kind", "issuer", "key:"+strings.Repeat("a", 64))
	device := cert("a", "device", "", "root:"+pub("root"), true)
	db, _ := Canonical(device)
	var dm map[string]any
	_ = json.Unmarshal(db, &dm)
	dm["subject_id"] = "dev-0000000000000000"
	b, _ := json.Marshal(dm)
	add("wrong-device-id", b)
	dm["subject_id"] = device.Cert.SubjectID
	dm["token_hash"] = TokenHash("bad")
	b, _ = json.Marshal(dm)
	add("device-token-not-empty", b)
	rv := revoke(roster(t), "a", "compromised", "root:"+pub("root"), 0)
	rb, _ := Canonical(rv)
	for _, c := range []struct {
		name, field string
		value       any
	}{
		{"retire-nonzero", "mode", "retire"}, {"bad-mode", "mode", "lost"}, {"bad-since-hash", "since_hash", "ABC"}, {"overflow-since", "since_log_seq", uint64(1 << 53)},
	} {
		var m map[string]any
		_ = json.Unmarshal(rb, &m)
		m[c.field] = c.value
		if c.name == "retire-nonzero" {
			m["since_log_seq"] = 1
		}
		b, _ := json.Marshal(m)
		add(c.name, b)
	}
	add("exponent-version", []byte(strings.Replace(string(base), "\"v\":1", "\"v\":1e0", 1)))
	add("duplicate-member", []byte(strings.TrimSuffix(string(base), "}")+",\"label\":\"duplicate\"}"))
	add("lone-surrogate", []byte(strings.Replace(string(base), "\"label\":\"bootstrap\"", "\"label\":\"\\ud800\"", 1)))
	return result
}

func extendVectors(t *testing.T, bootstrap, a Record) []extendVector {
	t.Helper()
	r := roster(t)
	appendOK(t, r, signed(t, "root", bootstrap))
	appendOK(t, r, signed(t, "root", a))
	base := r.Entries(0)
	good := cert("good", "host", "host-good", "cert:"+rid(t, a), false)
	appendOK(t, r, signed(t, "a", good))
	thief := cert("thief", "host", "host-thief", "cert:"+rid(t, a), false)
	appendOK(t, r, signed(t, "a", thief))
	rev := revoke(r, "a", "compromised", "root:"+pub("root"), 3)
	appendOK(t, r, signed(t, "root", rev))
	all := r.Entries(0)
	head := Head{2, EntryHash(2, base[1].PrevHash, rid(t, base[1].Record))}
	badPrev := all[2].clone()
	badPrev.PrevHash = ZeroHash
	gap := all[2].clone()
	gap.Seq++
	result := []extendVector{
		{Name: "valid-extension", RootKey: "root", Base: base, Entries: all[2:], Head: r.Head()},
		{Name: "broken-prev-hash", RootKey: "root", Base: base, Entries: []Entry{badPrev}, Error: "head_mismatch", Head: head},
		{Name: "seq-gap", RootKey: "root", Base: base, Entries: []Entry{gap}, Error: "head_mismatch", Head: head},
		{Name: "non-extending-head", RootKey: "root", Base: base, Entries: all, Error: "head_mismatch", Head: head},
		{Name: "atomic-late-failure", RootKey: "root", Base: base, Entries: []Entry{all[2], gap}, Error: "head_mismatch", Head: head},
	}
	// The attacker can recompute entry hashes, but cannot change the revoker's
	// signed since_hash. Moving the thief into the known-good prefix is refused.
	reordered := []SignedRecord{base[0].SignedRecord, base[1].SignedRecord, all[3].SignedRecord, all[2].SignedRecord, all[4].SignedRecord}
	prev := ZeroHash
	entries := make([]Entry, 0, len(reordered))
	for i, s := range reordered {
		seq := uint64(i + 1)
		entries = append(entries, Entry{Seq: seq, PrevHash: prev, SignedRecord: s})
		prev = EntryHash(seq, prev, rid(t, s.Record))
	}
	result = append(result, extendVector{Name: "reordered-thief-into-known-good-prefix", RootKey: "root", Base: []Entry{}, Entries: entries, Error: "head_mismatch", Head: Head{0, ZeroHash}})
	return result
}
