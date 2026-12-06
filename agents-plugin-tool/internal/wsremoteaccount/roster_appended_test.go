package wsremoteaccount

import "testing"

func TestRosterLastAppendedSeqTracksSignerNotSubject(t *testing.T) {
	r := roster(t)
	a := cert("a", "device", "", "root:"+pub("root"), true)
	appendOK(t, r, signed(t, "root", a))
	if r.LastAppendedSeq(pub("root")) != 1 || r.LastAppendedSeq(pub("a")) != 0 {
		t.Fatal("certificate subject confused with signer")
	}
	b := cert("b", "host", "host-beta", "cert:"+rid(t, a), true)
	appendOK(t, r, signed(t, "a", b))
	c := cert("c", "host", "host-charlie", "cert:"+rid(t, b), false)
	appendOK(t, r, signed(t, "b", c))
	rev := Record{Revocation: &Revocation{AccountID: r.AccountID(), SubjectEd25519Pub: pub("a"), Mode: "compromised", SinceHash: ZeroHash, Issuer: "root:" + pub("root")}}
	appendOK(t, r, signed(t, "root", rev))
	if r.LastAppendedSeq(pub("a")) != 2 || r.LastAppendedSeq(pub("b")) != 3 || r.LastAppendedSeq(pub("c")) != 0 || r.LastAppendedSeq(pub("root")) != 4 || r.LastAppendedSeq(pub("unknown")) != 0 {
		t.Fatal("last appended sequence lost historical signer after compromise")
	}
	restored := roster(t)
	if err := restored.Extend(r.Entries(0)); err != nil {
		t.Fatal(err)
	}
	if restored.LastAppendedSeq(pub("a")) != 2 {
		t.Fatal("replay changed sequence")
	}
}
