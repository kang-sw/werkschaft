package wsremoteaccount

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
)

func pauseFixture(t *testing.T) (*Roster, string) {
	t.Helper()
	r := roster(t)
	c := cert("a", "device", "", "root:"+pub("root"), true)
	appendOK(t, r, signed(t, "root", c))
	return r, "cert:" + rid(t, c)
}
func pauseSigned(t *testing.T, p MeshPause, signer string) SignedMeshPause {
	t.Helper()
	s, e := SignMeshPause(key(signer), p)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func TestMeshPauseWire(t *testing.T) {
	r, issuer := pauseFixture(t)
	p := MeshPause{r.AccountID(), 1, true, issuer}
	s := pauseSigned(t, p, "a")
	b, e := json.Marshal(s)
	if e != nil {
		t.Fatal(e)
	}
	var got SignedMeshPause
	if e = json.Unmarshal(b, &got); e != nil || got != s {
		t.Fatalf("round trip: %v", e)
	}
	var rosterRecord SignedRecord
	if json.Unmarshal(b, &rosterRecord) == nil {
		t.Fatal("pause accepted by roster wire")
	}
	canonical, _ := MeshPauseCanonical(p)
	want := "{\"v\":1,\"type\":\"mesh_pause\",\"account_id\":\"" + r.AccountID() + "\",\"pause_seq\":1,\"paused\":true,\"issuer\":\"" + issuer + "\"}"
	if string(canonical) != want {
		t.Fatalf("canonical %s", canonical)
	}
	for _, bad := range []string{
		strings.Replace(string(canonical), "\"v\":1", "\"v\":1,\"v\":1", 1),
		strings.Replace(string(canonical), "\"v\":1", "\"v\":2", 1),
		strings.Replace(string(canonical), "\"pause_seq\":1", "\"pause_seq\":1.0", 1),
		strings.Replace(string(canonical), "\"pause_seq\":1", "\"pause_seq\":9007199254740992", 1),
		strings.Replace(string(canonical), "\"pause_seq\":1", "\"pause_seq\":0", 1),
		strings.Replace(string(canonical), "\"paused\":true", "\"paused\":null", 1),
		strings.Replace(string(canonical), "\"issuer\":\""+issuer+"\"", "\"issuer\":\"root:"+pub("root")+"\"", 1),
		strings.Replace(string(canonical), "\"type\":\"mesh_pause\"", "\"type\":\"cert\"", 1),
		strings.Replace(string(canonical), "\"v\":1", "\"extra\":1,\"v\":1", 1),
	} {
		before := got.Record
		if json.Unmarshal([]byte(bad), &got.Record) == nil {
			t.Fatalf("accepted %s", bad)
		}
		if got.Record != before {
			t.Fatal("mutated on refusal")
		}
	}
	for _, bad := range []string{strings.Replace(string(b), "\"sig\":", "\"sig\":null,\"sig\":", 1), strings.Replace(string(b), "\"sig\":", "\"extra\":0,\"sig\":", 1)} {
		if json.Unmarshal([]byte(bad), &got) == nil {
			t.Fatalf("accepted envelope %s", bad)
		}
	}
	if VerifyMeshPauseSignature(nil, s) == nil {
		t.Fatal("nil key")
	}
	if _, e = SignMeshPause(nil, p); e == nil {
		t.Fatal("nil private key")
	}
	if VerifyMeshPauseSignature(key("b").Public().(ed25519.PublicKey), s) == nil {
		t.Fatal("wrong signer")
	}
	p.PauseSeq = maxInteger
	if _, e = MeshPauseCanonical(p); e != nil {
		t.Fatal(e)
	}
}
func TestMeshPauseAuthority(t *testing.T) {
	r, issuer := pauseFixture(t)
	p := MeshPause{r.AccountID(), 4, true, issuer}
	check := func(s SignedMeshPause, relay, client string, held uint64) {
		t.Helper()
		head := r.Head()
		if got := code(r.ValidateMeshPause(s)); got != relay {
			t.Fatalf("relay got %s want %s", got, relay)
		}
		if got := code(r.AcceptMeshPause(s, held)); got != client {
			t.Fatalf("client got %s want %s", got, client)
		}
		if r.Head() != head {
			t.Fatal("changed roster")
		}
	}
	check(pauseSigned(t, p, "a"), "", "", 0)
	check(pauseSigned(t, p, "a"), "", "stale_pause", 4)
	wrong := p
	wrong.AccountID = strings.Repeat("f", 32)
	wrong.Issuer = "cert:" + ZeroHash
	check(pauseSigned(t, wrong, "a"), "account_mismatch", "account_mismatch", 0)
	wrong = p
	wrong.Issuer = "cert:" + ZeroHash
	check(pauseSigned(t, wrong, "a"), "unknown_issuer", "unknown_issuer", 0)
	check(pauseSigned(t, p, "b"), "invalid_signature", "invalid_signature", 0)
	member := cert("h", "host", "host-one", "root:"+pub("root"), false)
	appendOK(t, r, signed(t, "root", member))
	p.Issuer = "cert:" + rid(t, member)
	check(pauseSigned(t, p, "h"), "", "", 0)
	p.Paused = false
	check(pauseSigned(t, p, "h"), "not_approver", "not_approver", 0)
	p.Issuer = issuer
	check(pauseSigned(t, p, "a"), "", "", 0)
	appendOK(t, r, signed(t, "root", revoke(r, "a", "retire", "root:"+pub("root"), 0)))
	check(pauseSigned(t, p, "a"), "issuer_invalid", "issuer_invalid", 0)
	p.Paused = true
	check(pauseSigned(t, p, "a"), "issuer_invalid", "", 0)
	// A compromised ancestor invalidates the issuing certificate's chain.
	r, issuer = pauseFixture(t)
	child := cert("h", "host", "host-one", issuer, false)
	appendOK(t, r, signed(t, "a", child))
	p = MeshPause{r.AccountID(), 5, true, "cert:" + rid(t, child)}
	appendOK(t, r, signed(t, "root", revoke(r, "a", "compromised", "root:"+pub("root"), 1)))
	check(pauseSigned(t, p, "h"), "issuer_invalid", "issuer_invalid", 0)
}
