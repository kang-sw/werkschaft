package wsremote

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

type e2eVectors struct {
	V                int               `json:"v"`
	HostID           string            `json:"host_id"`
	SlotID           string            `json:"slot_id"`
	EnvelopeID       string            `json:"envelope_id"`
	HostPrivateKey   string            `json:"host_private_key"`
	HostPublicKey    string            `json:"host_public_key"`
	DevicePrivateKey string            `json:"device_private_key"`
	DevicePublicKey  string            `json:"device_public_key"`
	SharedSecretHex  string            `json:"shared_secret_hex"`
	Keys             map[string]string `json:"keys"`
	Envelopes        []struct {
		Direction, Nonce, Plaintext, AAD, Ciphertext string
	} `json:"envelopes"`
	Normalizations []struct {
		EventID    string `json:"event_id"`
		EnvelopeID string `json:"envelope_id"`
	} `json:"normalizations"`
	Pairing map[string]string `json:"pairing"`
}

func readE2EVectors(t *testing.T) e2eVectors {
	t.Helper()
	b, err := os.ReadFile("testdata/e2e_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v e2eVectors
	if err = json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if v.V != 1 || len(v.Envelopes) != 2 || len(v.Normalizations) < 4 {
		t.Fatal("incomplete E2E vector suite")
	}
	return v
}

func vectorBytes(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCryptoE2EVectors(t *testing.T) {
	v := readE2EVectors(t)
	hostPrivate, devicePublic := vectorBytes(t, v.HostPrivateKey), vectorBytes(t, v.DevicePublicKey)
	host, err := ecdh.X25519().NewPrivateKey(hostPrivate)
	if err != nil {
		t.Fatal(err)
	}
	device, err := ecdh.X25519().NewPublicKey(devicePublic)
	if err != nil {
		t.Fatal(err)
	}
	ss, err := host.ECDH(device)
	if err != nil || hex.EncodeToString(ss) != v.SharedSecretHex || v.SharedSecretHex != "4a5d9d5ba4ce2de1728e3bf480350f25e07e21c947d19e3376f09b3c1e161742" {
		t.Fatalf("RFC 7748 shared secret mismatch: %v", err)
	}
	if !bytes.Equal(host.PublicKey().Bytes(), vectorBytes(t, v.HostPublicKey)) {
		t.Fatal("host public key mismatch")
	}
	keys, err := DeriveDirectionalKeys(hostPrivate, devicePublic, v.HostID, v.SlotID)
	if err != nil {
		t.Fatal(err)
	}
	reverse, err := DeriveDirectionalKeys(vectorBytes(t, v.DevicePrivateKey), vectorBytes(t, v.HostPublicKey), v.HostID, v.SlotID)
	if err != nil || !reflect.DeepEqual(keys, reverse) {
		t.Fatalf("device derivation mismatch: %v", err)
	}
	if base64.RawURLEncoding.EncodeToString(keys.H2D) != v.Keys[DirectionH2D] || base64.RawURLEncoding.EncodeToString(keys.D2H) != v.Keys[DirectionD2H] || bytes.Equal(keys.H2D, keys.D2H) {
		t.Fatal("directional HKDF keys mismatch")
	}
	for _, e := range v.Envelopes {
		t.Run(e.Direction, func(t *testing.T) {
			key := vectorBytes(t, v.Keys[e.Direction])
			aad, err := EnvelopeAAD(v.HostID, v.SlotID, e.Direction, v.EnvelopeID)
			if err != nil || string(aad) != e.AAD {
				t.Fatalf("canonical AAD mismatch: %s, %v", aad, err)
			}
			wire, err := sealWire(key, vectorBytes(t, e.Nonce), []byte(e.Plaintext), aad)
			if err != nil || wire != e.Ciphertext {
				t.Fatalf("ciphertext vector mismatch: %v", err)
			}
			plain, err := OpenEnvelope(key, v.HostID, v.SlotID, e.Direction, v.EnvelopeID, e.Ciphertext)
			if err != nil || string(plain) != e.Plaintext {
				t.Fatalf("plaintext vector mismatch: %v", err)
			}
			wire, err = SealEnvelope(key, v.HostID, v.SlotID, e.Direction, v.EnvelopeID, []byte(e.Plaintext))
			if err != nil {
				t.Fatal(err)
			}
			plain, err = OpenEnvelope(key, v.HostID, v.SlotID, e.Direction, v.EnvelopeID, wire)
			if err != nil || string(plain) != e.Plaintext {
				t.Fatalf("random nonce round trip: %v", err)
			}
		})
	}
	for _, n := range v.Normalizations {
		if got := NormalizeWireEnvelopeID(n.EventID); got != n.EnvelopeID || !bridgeIDPattern.MatchString(got) {
			t.Errorf("normalization mismatch for %q: %q", n.EventID, got)
		}
	}
}

func TestCryptoRejectsTamperingReflectionAndMalformedWire(t *testing.T) {
	v := readE2EVectors(t)
	e := v.Envelopes[0]
	key := vectorBytes(t, v.Keys[DirectionH2D])
	wire := vectorBytes(t, e.Ciphertext)
	wire[len(wire)-1] ^= 1
	for name, bad := range map[string]string{
		"tamper": base64.RawURLEncoding.EncodeToString(wire), "padding": e.Ciphertext + "=",
		"whitespace": e.Ciphertext + "\n", "standard-base64": "+/AA", "truncated": "AA",
		"noncanonical-tail": "AB", "oversize": strings.Repeat("A", wsremoterelay.DefaultMaxEnvelopeBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := OpenEnvelope(key, v.HostID, v.SlotID, e.Direction, v.EnvelopeID, bad); err == nil {
				t.Fatal("accepted malformed ciphertext")
			}
		})
	}
	for _, meta := range [][4]string{
		{"host-other", v.SlotID, DirectionH2D, v.EnvelopeID},
		{v.HostID, "dev-other", DirectionH2D, v.EnvelopeID},
		{v.HostID, v.SlotID, DirectionD2H, v.EnvelopeID},
		{v.HostID, v.SlotID, DirectionH2D, "other"},
		{v.HostID, v.SlotID, "invalid", v.EnvelopeID},
		{v.HostID, v.SlotID, DirectionH2D, "gap:device:1"},
		{v.HostID, LocalDrawerClientID, DirectionH2D, v.EnvelopeID},
	} {
		if _, err := OpenEnvelope(key, meta[0], meta[1], meta[2], meta[3], e.Ciphertext); err == nil {
			t.Errorf("accepted mismatched AAD %v", meta)
		}
	}
	if _, err := OpenEnvelope(vectorBytes(t, v.Keys[DirectionD2H]), v.HostID, v.SlotID, DirectionH2D, v.EnvelopeID, e.Ciphertext); err == nil {
		t.Fatal("accepted reflection with other directional key")
	}
	for _, pub := range [][]byte{nil, make([]byte, 31), make([]byte, 32), append([]byte{1}, make([]byte, 31)...)} {
		if _, err := DeriveDirectionalKeys(vectorBytes(t, v.HostPrivateKey), pub, v.HostID, v.SlotID); err == nil {
			t.Fatal("accepted invalid/low-order public key")
		}
	}
	if _, err := DeriveDirectionalKeys(nil, vectorBytes(t, v.DevicePublicKey), v.HostID, v.SlotID); err == nil {
		t.Fatal("accepted invalid private key")
	}
	if _, err := SealEnvelope(nil, v.HostID, v.SlotID, DirectionH2D, v.EnvelopeID, nil); err == nil {
		t.Fatal("accepted invalid AEAD key")
	}
}

func TestCryptoEnvelopeLimitAndRandomIDs(t *testing.T) {
	key := make([]byte, 32)
	// 24-byte nonce + 16-byte tag + 49112 plaintext bytes encode to 65536.
	plain := bytes.Repeat([]byte{'x'}, 49112)
	wire, err := SealEnvelope(key, "host-limit", "dev-limit", DirectionH2D, "limit", plain)
	if err != nil || len(wire) != wsremoterelay.DefaultMaxEnvelopeBytes {
		t.Fatalf("maximum envelope: bytes=%d, %v", len(wire), err)
	}
	if got, err := OpenEnvelope(key, "host-limit", "dev-limit", DirectionH2D, "limit", wire); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("maximum envelope open: %v", err)
	}
	if _, err := SealEnvelope(key, "host-limit", "dev-limit", DirectionH2D, "limit", append(plain, 'x')); err == nil {
		t.Fatal("accepted oversized plaintext")
	}
	seen := make(map[string]bool)
	for i := 0; i < 128; i++ {
		id, err := RandomEnvelopeID()
		if err != nil || !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(id) || seen[id] {
			t.Fatalf("invalid/duplicate random ID: %q, %v", id, err)
		}
		seen[id] = true
	}
	for _, id := range []string{"A_-09", strings.Repeat("a", 64)} {
		if NormalizeWireEnvelopeID(id) != id {
			t.Fatal("changed valid wire ID")
		}
	}
}

func TestCryptoSecretRecordsRedactDebugAndJSON(t *testing.T) {
	secret := "DO_NOT_EXPOSE_SECRET"
	for _, v := range []any{
		DirectionalKeys{[]byte(secret), []byte(secret)}, PairURI{PairingCode: secret},
		PairClientPayload{Nonce: secret}, PairHostReply{SlotToken: secret},
		PairingCreateResult{PairingCode: secret},
		HostIdentity{PrivateKey: []byte(secret)}, ServeConfig{HostToken: secret, PendingHostToken: secret},
		PairedDevice{SlotToken: secret}, DevicePushRecord{Auth: secret, VAPIDPrivateKey: secret},
	} {
		for _, format := range []string{"%v", "%+v", "%#v"} {
			got := fmt.Sprintf(format, v)
			if strings.Contains(got, secret) || strings.Contains(got, "68, 79, 95") || !strings.Contains(got, "redacted") {
				t.Errorf("secret-bearing %T has unsafe debug output: %s", v, got)
			}
		}
		if _, explicitAPI := v.(PairingCreateResult); explicitAPI {
			continue
		}
		b, err := json.Marshal(v)
		if err != nil || strings.Contains(string(b), secret) || strings.Contains(string(b), base64.StdEncoding.EncodeToString([]byte(secret))) {
			t.Errorf("secret-bearing %T has unsafe JSON: %s, %v", v, b, err)
		}
	}
}
