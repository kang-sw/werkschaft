package wsremoteaccount

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

type meshPauseVector struct {
	Name        string          `json:"name"`
	Roster      []Entry         `json:"roster"`
	Signed      SignedMeshPause `json:"signed"`
	Canonical   string          `json:"canonical"`
	ID          string          `json:"record_id"`
	Highest     uint64          `json:"highest_seq"`
	RelayError  string          `json:"relay_error"`
	ClientError string          `json:"client_error"`
}
type meshPauseVectors struct {
	Format  string            `json:"format"`
	RootPub string            `json:"root_pub"`
	Seeds   map[string]string `json:"ed25519_seeds_hex"`
	Cases   []meshPauseVector `json:"cases"`
}

func generateMeshPauseVectors(t *testing.T) meshPauseVectors {
	v := meshPauseVectors{Format: "ws-remote-account-v1/mesh-pause", RootPub: pub("root"), Seeds: map[string]string{}}
	for _, name := range []string{"root", "a", "h", "b"} {
		v.Seeds[name] = hex.EncodeToString(key(name).Seed())
	}
	r, issuer := pauseFixture(t)
	p := MeshPause{r.AccountID(), 1, true, issuer}
	add := func(name, signer, relay, client string, highest uint64) {
		s := pauseSigned(t, p, signer)
		b, _ := MeshPauseCanonical(p)
		id, _ := MeshPauseID(p)
		v.Cases = append(v.Cases, meshPauseVector{name, r.Entries(0), s, string(b), id, highest, relay, client})
	}
	add("approver-pause", "a", "", "", 0)
	add("equal-sequence", "a", "", "stale_pause", 1)
	add("older-sequence", "a", "", "stale_pause", 2)
	p.Paused = false
	add("approver-resume", "a", "", "", 0)
	p.Paused = true
	add("bad-signature", "b", "invalid_signature", "invalid_signature", 0)
	p.Issuer = "cert:" + ZeroHash
	add("unknown-issuer-sync-retry", "a", "unknown_issuer", "unknown_issuer", 0)
	p.Issuer = issuer
	member := cert("h", "host", "host-one", "root:"+pub("root"), false)
	appendOK(t, r, signed(t, "root", member))
	p.Issuer = "cert:" + rid(t, member)
	add("member-pause", "h", "", "", 0)
	p.Paused = false
	add("member-resume", "h", "not_approver", "not_approver", 0)
	p.Issuer = issuer
	appendOK(t, r, signed(t, "root", revoke(r, "a", "retire", "root:"+pub("root"), 0)))
	add("revoked-resume", "a", "issuer_invalid", "issuer_invalid", 0)
	p.Paused = true
	add("revoked-pause", "a", "issuer_invalid", "", 0)
	r, issuer = pauseFixture(t)
	child := cert("h", "host", "host-one", issuer, false)
	appendOK(t, r, signed(t, "a", child))
	p.Issuer = "cert:" + rid(t, child)
	appendOK(t, r, signed(t, "root", revoke(r, "a", "compromised", "root:"+pub("root"), 1)))
	add("invalidated-chain", "h", "issuer_invalid", "issuer_invalid", 0)
	return v
}
func TestMeshPauseVectors(t *testing.T) {
	generated := generateMeshPauseVectors(t)
	b, e := json.MarshalIndent(generated, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	b = append(b, '\n')
	path := "testdata/mesh_pause_vectors.json"
	if *updateVectors {
		if e = os.WriteFile(path, b, 0644); e != nil {
			t.Fatal(e)
		}
	}
	stored, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(stored, b) {
		t.Fatal("mesh pause vectors differ; inspect then run TestMeshPauseVectors -update")
	}
	var v meshPauseVectors
	if e = json.Unmarshal(stored, &v); e != nil {
		t.Fatal(e)
	}
	root, ok := decode64(v.RootPub, 32)
	if !ok {
		t.Fatal("root")
	}
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			r, e := NewRoster(ed25519.PublicKey(root))
			if e != nil {
				t.Fatal(e)
			}
			if e = r.Extend(c.Roster); e != nil {
				t.Fatal(e)
			}
			b, e := MeshPauseCanonical(c.Signed.Record)
			if e != nil || string(b) != c.Canonical {
				t.Fatalf("canonical %s %v", b, e)
			}
			id, e := MeshPauseID(c.Signed.Record)
			if e != nil || id != c.ID {
				t.Fatalf("id %s %v", id, e)
			}
			if got := code(r.ValidateMeshPause(c.Signed)); got != c.RelayError {
				t.Fatalf("relay %s want %s", got, c.RelayError)
			}
			if got := code(r.AcceptMeshPause(c.Signed, c.Highest)); got != c.ClientError {
				t.Fatalf("client %s want %s", got, c.ClientError)
			}
		})
	}
}
