package wsremote

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func TestPairAccountWireIsAdditive(t *testing.T) {
	v := readE2EVectors(t)
	p := v.Pairing
	hostPriv, hostPub := vectorBytes(t, v.HostPrivateKey), vectorBytes(t, v.HostPublicKey)
	devicePriv, devicePub := vectorBytes(t, v.DevicePrivateKey), vectorBytes(t, v.DevicePublicKey)
	client := PairClientPayload{devicePub, p["device_label"], p["device_kind"], p["client_nonce"]}
	eph, wireNonce := vectorBytes(t, p["ephemeral_private_key"]), vectorBytes(t, p["client_blob_nonce"])
	legacy, err := sealClientBlobAccount(hostPub, v.HostID, p["pairing_code"], client, nil, eph, wireNonce)
	if err != nil || legacy != p["client_blob"] {
		t.Fatal("legacy client bytes changed")
	}
	ed := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x58}, 32)).Public().(ed25519.PublicKey)
	extra := PairClientAccount{ed}
	blob, err := SealClientBlobAccount(hostPub, v.HostID, p["pairing_code"], client, &extra)
	if err != nil {
		t.Fatal(err)
	}
	got, acct, err := OpenClientBlobAccount(hostPriv, v.HostID, p["pairing_code"], blob)
	if err != nil || !reflect.DeepEqual(got, client) || !bytes.Equal(acct.DeviceEd25519Pub, ed) {
		t.Fatal("account client roundtrip failed")
	}
	if _, err = OpenClientBlob(hostPriv, v.HostID, p["pairing_code"], blob); err != nil {
		t.Fatal(err)
	}
	reply := PairHostReply{v.HostID, p["host_name"], v.SlotID, p["slot_token"]}
	replyNonce := vectorBytes(t, p["reply_blob_nonce"])
	legacy, err = sealHostReplyBlobAccount(hostPriv, devicePub, v.HostID, p["pairing_code"], client.Nonce, reply, nil, replyNonce)
	if err != nil || legacy != p["host_reply_blob"] {
		t.Fatal("legacy reply bytes changed")
	}
	root := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x61}, 32))
	rootPub := root.Public().(ed25519.PublicKey)
	cert, err := account.Sign(root, account.Record{Cert: &account.Cert{AccountID: account.AccountID(rootPub), Kind: "device", SubjectID: account.DeviceID(ed), Label: "phone", X25519Pub: base64.RawURLEncoding.EncodeToString(devicePub), Ed25519Pub: base64.RawURLEncoding.EncodeToString(ed), Approver: true, Issuer: "root:" + base64.RawURLEncoding.EncodeToString(rootPub)}})
	if err != nil {
		t.Fatal(err)
	}
	replyAccount := &PairReplyAccount{account.AccountID(rootPub), base64.RawURLEncoding.EncodeToString(rootPub), "https://relay.example", cert}
	sealed, err := sealHostReplyBlobAccount(hostPriv, devicePub, v.HostID, p["pairing_code"], client.Nonce, reply, replyAccount, replyNonce)
	if err != nil {
		t.Fatal(err)
	}
	opened, member, err := OpenHostReplyBlobAccount(devicePriv, hostPub, v.HostID, p["pairing_code"], client.Nonce, sealed)
	if err != nil || opened != reply || !reflect.DeepEqual(member, replyAccount) {
		t.Fatal("account reply roundtrip failed")
	}
	key, err := sharedKey(devicePriv, hostPub, v.HostID+":"+p["pairing_code"]+":"+client.Nonce, pairReplyInfo)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := openWire(key, legacy, []byte(p["reply_aad"]))
	if err != nil || string(plain) != p["reply_plaintext"] {
		t.Fatal("legacy plaintext changed")
	}
	if got, err := OpenHostReplyBlob(devicePriv, hostPub, v.HostID, p["pairing_code"], client.Nonce, sealed); err != nil || got != reply {
		t.Fatal("legacy reply reader rejected additive member")
	}
}

func TestPairAccountClientRejectsMalformedEd25519(t *testing.T) {
	v := readE2EVectors(t)
	p := v.Pairing
	hostPriv, hostPub := vectorBytes(t, v.HostPrivateKey), vectorBytes(t, v.HostPublicKey)
	eph := vectorBytes(t, p["ephemeral_private_key"])
	key, err := sharedKey(eph, hostPub, v.HostID+":"+p["pairing_code"], pairClientInfo)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`""`, `null`, `123`, `[]`, `"bad="`, `"short"`, `"` + base64.RawURLEncoding.EncodeToString(make([]byte, 31)) + `"`} {
		t.Run(raw, func(t *testing.T) {
			var wire map[string]json.RawMessage
			if err := json.Unmarshal([]byte(p["client_plaintext"]), &wire); err != nil {
				t.Fatal(err)
			}
			wire["device_ed25519_pub"] = json.RawMessage(raw)
			plain, _ := json.Marshal(wire)
			ct, err := sealWire(key, vectorBytes(t, p["client_blob_nonce"]), plain, []byte(p["client_aad"]))
			if err != nil {
				t.Fatal(err)
			}
			wrapper, _ := json.Marshal(pairClientWrapper{1, p["ephemeral_public_key"], ct})
			if _, _, err = OpenClientBlobAccount(hostPriv, v.HostID, p["pairing_code"], base64.RawURLEncoding.EncodeToString(wrapper)); err == nil {
				t.Fatal("malformed device key accepted")
			}
		})
	}
	client := PairClientPayload{vectorBytes(t, v.DevicePublicKey), "phone", "pwa", p["client_nonce"]}
	if _, err = SealClientBlobAccount(hostPub, v.HostID, p["pairing_code"], client, &PairClientAccount{make([]byte, 31)}); err == nil {
		t.Fatal("malformed key sealed")
	}
}
func TestPairingDeviceLabel(t *testing.T) {
	for _, label := range []string{"", "  ", "\x00bad", "\xff", "\u2028", "\n  "} {
		if pairingDeviceLabel(label) != "device" {
			t.Fatal("invalid label did not fall back")
		}
	}
	got := pairingDeviceLabel("  " + strings.Repeat("界", 50) + "  ")
	if len(got) > 128 || got != strings.Repeat("界", 42) {
		t.Fatal("UTF-8 label was not byte bounded")
	}
}
