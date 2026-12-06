package wsremote

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

type slotGrantVector struct {
	Format     string `json:"format"`
	Encoding   string `json:"encoding"`
	HostSeed   string `json:"host_x25519_seed_hex"`
	DeviceSeed string `json:"device_x25519_seed_hex"`
	HostID     string `json:"host_id"`
	HostName   string `json:"host_name"`
	SlotID     string `json:"slot_id"`
	SlotToken  string `json:"slot_token"`
	GrantID    string `json:"grant_id"`
	Nonce      string `json:"nonce"`
	WireNonce  string `json:"wire_nonce_hex"`
	Plaintext  string `json:"plaintext"`
	Sealed     string `json:"sealed"`
}

func TestSlotGrantVector(t *testing.T) {
	const path = "testdata/slot_grant_vectors.json"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v slotGrantVector
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	decode := func(s string) []byte {
		b, e := hex.DecodeString(s)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	host, err := ecdh.X25519().NewPrivateKey(decode(v.HostSeed))
	if err != nil {
		t.Fatal(err)
	}
	device, err := ecdh.X25519().NewPrivateKey(decode(v.DeviceSeed))
	if err != nil {
		t.Fatal(err)
	}
	reply := PairHostReply{v.HostID, v.HostName, v.SlotID, v.SlotToken}
	sealed, err := sealSlotGrant(host.Bytes(), device.PublicKey().Bytes(), v.HostID, v.GrantID, v.Nonce, reply, decode(v.WireNonce))
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("WS_UPDATE_SLOT_GRANT_VECTOR") == "1" {
		v.Sealed = sealed
		b, e := json.MarshalIndent(v, "", "  ")
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, append(b, '\n'), 0644); e != nil {
			t.Fatal(e)
		}
	}
	if sealed != v.Sealed {
		t.Fatal("slot grant vector seal differs")
	}
	got, err := OpenSlotGrant(device.Bytes(), host.PublicKey().Bytes(), v.HostID, v.GrantID, v.Nonce, sealed)
	if err != nil || got != reply {
		t.Fatalf("slot grant open: %v", err)
	}
	salt := v.HostID + ":" + v.GrantID + ":" + v.Nonce
	key, err := sharedKey(device.Bytes(), host.PublicKey().Bytes(), salt, slotGrantInfo)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := openWire(key, sealed, []byte(slotGrantInfo+":"+salt))
	if err != nil || !bytes.Equal(plain, []byte(v.Plaintext)) {
		t.Fatal("slot grant plaintext differs")
	}
	if _, err = OpenHostReplyBlob(device.Bytes(), host.PublicKey().Bytes(), v.HostID, v.GrantID, v.Nonce, sealed); err == nil {
		t.Fatal("grant opened as a pairing reply")
	}
	for _, context := range [][3]string{{"other-host", v.GrantID, v.Nonce}, {v.HostID, "other-grant", v.Nonce}, {v.HostID, v.GrantID, base64.RawURLEncoding.EncodeToString(make([]byte, 16))}} {
		if _, err = OpenSlotGrant(device.Bytes(), host.PublicKey().Bytes(), context[0], context[1], context[2], sealed); err == nil {
			t.Fatal("grant opened under a different context")
		}
	}
	if _, err = SealSlotGrant(host.Bytes(), device.PublicKey().Bytes(), v.HostID, "bad:id", v.Nonce, reply); err == nil {
		t.Fatal("invalid grant id accepted")
	}
	if _, err = SealSlotGrant(host.Bytes(), device.PublicKey().Bytes(), v.HostID, v.GrantID, "short", reply); err == nil {
		t.Fatal("invalid grant nonce accepted")
	}
	random, err := SealSlotGrant(host.Bytes(), device.PublicKey().Bytes(), v.HostID, v.GrantID, v.Nonce, reply)
	if err != nil {
		t.Fatal(err)
	}
	if got, err = OpenSlotGrant(device.Bytes(), host.PublicKey().Bytes(), v.HostID, v.GrantID, v.Nonce, random); err != nil || got != reply {
		t.Fatal("random grant roundtrip failed")
	}
}
func TestSlotGrantMint(t *testing.T) {
	id, nonce, err := NewSlotGrantID()
	if err != nil || !regexp.MustCompile(`^g-[0-9a-f]{24}$`).MatchString(id) {
		t.Fatal("invalid minted grant id")
	}
	if _, err = decodeBase64URL(nonce, 16); err != nil {
		t.Fatal(err)
	}
}
