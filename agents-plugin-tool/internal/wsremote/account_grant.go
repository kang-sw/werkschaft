package wsremote

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
)

const slotGrantInfo = "ws-remote-account-v1/slot-grant"

// NewSlotGrantID mints the public grant context. The AEAD nonce is separate.
func NewSlotGrantID() (grantID, nonce string, err error) {
	var id [12]byte
	var n [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return "", "", err
	}
	if _, err = rand.Read(n[:]); err != nil {
		return "", "", err
	}
	return "g-" + hex.EncodeToString(id[:]), base64.RawURLEncoding.EncodeToString(n[:]), nil
}

func SealSlotGrant(hostPrivateKey, devicePublicKey []byte, hostID, grantID, nonce string, reply PairHostReply) (string, error) {
	var wireNonce [24]byte
	if _, err := rand.Read(wireNonce[:]); err != nil {
		return "", err
	}
	return sealSlotGrant(hostPrivateKey, devicePublicKey, hostID, grantID, nonce, reply, wireNonce[:])
}

func sealSlotGrant(hostPrivateKey, devicePublicKey []byte, hostID, grantID, nonce string, reply PairHostReply, wireNonce []byte) (string, error) {
	if err := validatePairReply(hostID, grantID, nonce, reply); err != nil {
		return "", err
	}
	salt := hostID + ":" + grantID + ":" + nonce
	key, err := sharedKey(hostPrivateKey, devicePublicKey, salt, slotGrantInfo)
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(pairReplyWire{V: 1, HostID: reply.HostID, HostName: reply.HostName, SlotID: reply.SlotID, SlotToken: reply.SlotToken})
	if err != nil {
		return "", err
	}
	return sealWire(key, wireNonce, plain, []byte(slotGrantInfo+":"+salt))
}

func OpenSlotGrant(devicePrivateKey, hostPublicKey []byte, hostID, grantID, nonce, sealed string) (PairHostReply, error) {
	var reply PairHostReply
	if err := validatePairContext(hostID, grantID); err != nil {
		return reply, err
	}
	if _, err := decodeBase64URL(nonce, 16); err != nil {
		return reply, err
	}
	salt := hostID + ":" + grantID + ":" + nonce
	key, err := sharedKey(devicePrivateKey, hostPublicKey, salt, slotGrantInfo)
	if err != nil {
		return reply, err
	}
	plain, err := openWire(key, sealed, []byte(slotGrantInfo+":"+salt))
	if err != nil {
		return reply, err
	}
	var w pairReplyWire
	if json.Unmarshal(plain, &w) != nil || w.V != 1 {
		return reply, errors.New("wsremote: invalid slot grant payload")
	}
	reply = PairHostReply{w.HostID, w.HostName, w.SlotID, w.SlotToken}
	if err = validatePairReply(hostID, grantID, nonce, reply); err != nil {
		return PairHostReply{}, err
	}
	return reply, nil
}
