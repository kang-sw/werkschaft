package wsremote

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type meshDirectionVector struct {
	SrcHost    string `json:"src_host"`
	DstHost    string `json:"dst_host"`
	KeyHex     string `json:"key_hex"`
	AAD        string `json:"aad"`
	SealedWire string `json:"sealed_wire"`
}
type meshCryptoVector struct {
	Format       string                `json:"format"`
	HostASeedHex string                `json:"host_a_seed_hex"`
	HostBSeedHex string                `json:"host_b_seed_hex"`
	HostA        string                `json:"host_a"`
	HostB        string                `json:"host_b"`
	AccountID    string                `json:"account_id"`
	EnvelopeID   string                `json:"envelope_id"`
	NonceHex     string                `json:"nonce_hex"`
	Plaintext    string                `json:"plaintext"`
	Directions   []meshDirectionVector `json:"directions"`
}

func meshHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func generateMeshVector(t *testing.T) meshCryptoVector {
	t.Helper()
	v := meshCryptoVector{
		Format:       "ws-remote-mesh-v1",
		HostASeedHex: "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f",
		HostBSeedHex: "202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f",
		HostA:        "host-alpha", HostB: "host-bravo", AccountID: "00112233445566778899aabbccddeeff",
		EnvelopeID: "ffeeddccbbaa99887766554433221100",
		NonceHex:   "404142434445464748494a4b4c4d4e4f5051525354555657",
		Plaintext:  `{"v":1,"kind":"mail","sent_at":"2026-12-06T00:00:00Z","mail":{"mail_id":"0123456789abcdef0123456789abcdef","from_session":"alpha","from_label":"Café 😀","to_session":"bravo","text":"hello mesh","hops":0}}`,
	}
	a, err := ecdh.X25519().NewPrivateKey(meshHex(t, v.HostASeedHex))
	if err != nil {
		t.Fatal(err)
	}
	b, err := ecdh.X25519().NewPrivateKey(meshHex(t, v.HostBSeedHex))
	if err != nil {
		t.Fatal(err)
	}
	for _, direction := range [][2]string{{v.HostA, v.HostB}, {v.HostB, v.HostA}} {
		key, err := DeriveMeshKey(a.Bytes(), b.PublicKey().Bytes(), v.AccountID, direction[0], direction[1])
		if err != nil {
			t.Fatal(err)
		}
		peerKey, err := DeriveMeshKey(b.Bytes(), a.PublicKey().Bytes(), v.AccountID, direction[0], direction[1])
		if err != nil || !bytes.Equal(key, peerKey) {
			t.Fatal("peer directional derivation disagrees")
		}
		aad, err := MeshAAD(v.AccountID, direction[0], direction[1], v.EnvelopeID)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := sealWire(key, meshHex(t, v.NonceHex), []byte(v.Plaintext), aad)
		if err != nil {
			t.Fatal(err)
		}
		v.Directions = append(v.Directions, meshDirectionVector{direction[0], direction[1], hex.EncodeToString(key), string(aad), wire})
	}
	return v
}
func TestMeshCryptoVectors(t *testing.T) {
	v := generateMeshVector(t)
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	path := "testdata/mesh_vectors.json"
	if os.Getenv("WS_REGENERATE_MESH_VECTORS") == "1" {
		if err = os.WriteFile(path, b, 0644); err != nil {
			t.Fatal(err)
		}
	}
	checked, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, checked) {
		t.Fatal("mesh vectors differ; regenerate with WS_REGENERATE_MESH_VECTORS=1")
	}
	if v.Directions[0].KeyHex == v.Directions[1].KeyHex {
		t.Fatal("directions share a key")
	}
	for i, direction := range v.Directions {
		key := meshHex(t, direction.KeyHex)
		plain, err := OpenMesh(key, v.AccountID, direction.SrcHost, direction.DstHost, v.EnvelopeID, direction.SealedWire)
		if err != nil || string(plain) != v.Plaintext {
			t.Fatal("vector did not open")
		}
		if _, err = OpenMesh(meshHex(t, v.Directions[1-i].KeyHex), v.AccountID, direction.DstHost, direction.SrcHost, v.EnvelopeID, direction.SealedWire); err == nil {
			t.Fatal("reversed direction opened")
		}
		if _, err = OpenMesh(key, v.AccountID, direction.SrcHost, "host-charlie", v.EnvelopeID, direction.SealedWire); err == nil {
			t.Fatal("swapped destination opened")
		}
		if _, err = OpenMesh(key, v.AccountID, direction.DstHost, direction.SrcHost, v.EnvelopeID, direction.SealedWire); err == nil {
			t.Fatal("reversed AAD opened")
		}
		wire, err := SealMesh(key, v.AccountID, direction.SrcHost, direction.DstHost, v.EnvelopeID, []byte(v.Plaintext))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = OpenMesh(key, v.AccountID, direction.SrcHost, direction.DstHost, v.EnvelopeID, wire); err != nil {
			t.Fatal(err)
		}
	}
}
func TestMeshCryptoValidation(t *testing.T) {
	accountID := strings.Repeat("a", 32)
	for _, metadata := range [][4]string{
		{strings.Repeat("A", 32), "host-alpha", "host-bravo", "event"},
		{"short", "host-alpha", "host-bravo", "event"},
		{accountID, "HOST-ALPHA", "host-bravo", "event"},
		{accountID, "short", "host-bravo", "event"},
		{accountID, strings.Repeat("a", 65), "host-bravo", "event"},
		{accountID, "host-alpha", "host-alpha", "event"},
		{accountID, "host-alpha", "host-bravo", ""},
		{accountID, "host-alpha", "host-bravo", "bad.id"},
	} {
		if _, err := MeshAAD(metadata[0], metadata[1], metadata[2], metadata[3]); err == nil {
			t.Fatal("accepted invalid metadata")
		}
		if _, err := SealMesh(make([]byte, 32), metadata[0], metadata[1], metadata[2], metadata[3], nil); err == nil {
			t.Fatal("sealed invalid metadata")
		}
		if _, err := OpenMesh(make([]byte, 32), metadata[0], metadata[1], metadata[2], metadata[3], ""); err == nil {
			t.Fatal("opened invalid metadata")
		}
	}
	for _, keys := range [][2][]byte{{nil, make([]byte, 32)}, {make([]byte, 32), nil}, {make([]byte, 32), make([]byte, 32)}} {
		if _, err := DeriveMeshKey(keys[0], keys[1], accountID, "host-alpha", "host-bravo"); err == nil {
			t.Fatal("accepted invalid X25519 keys")
		}
	}
	if _, err := DeriveMeshKey(make([]byte, 32), make([]byte, 32), accountID, "host-alpha", "host-alpha"); err == nil {
		t.Fatal("accepted same-host derivation")
	}
}
