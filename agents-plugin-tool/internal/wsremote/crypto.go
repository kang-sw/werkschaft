package wsremote

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
)

const (
	DirectionH2D = "h2d"
	DirectionD2H = "d2h"
)

type DirectionalKeys struct {
	H2D []byte `json:"-"`
	D2H []byte `json:"-"`
}

func (DirectionalKeys) String() string     { return "DirectionalKeys{redacted}" }
func (k DirectionalKeys) GoString() string { return k.String() }

func (PairedDevice) String() string         { return "PairedDevice{credentials redacted}" }
func (d PairedDevice) GoString() string     { return d.String() }
func (h HostIdentity) GoString() string     { return h.String() }
func (c ServeConfig) GoString() string      { return c.String() }
func (p DevicePushRecord) GoString() string { return p.String() }

func sharedKey(privateKey, peerPublic []byte, salt, info string) ([]byte, error) {
	priv, err := ecdh.X25519().NewPrivateKey(privateKey)
	if err != nil {
		return nil, errors.New("wsremote: invalid X25519 private key")
	}
	pub, err := ecdh.X25519().NewPublicKey(peerPublic)
	if err != nil {
		return nil, errors.New("wsremote: invalid X25519 public key")
	}
	// crypto/ecdh rejects low-order points producing an all-zero shared secret.
	ss, err := priv.ECDH(pub)
	if err != nil {
		return nil, errors.New("wsremote: invalid X25519 shared secret")
	}
	key := make([]byte, chacha20poly1305.KeySize)
	_, err = io.ReadFull(hkdf.New(sha256.New, ss, []byte(salt), []byte(info)), key)
	return key, err
}

func DeriveDirectionalKeys(privateKey, peerPublic []byte, hostID, slotID string) (DirectionalKeys, error) {
	var keys DirectionalKeys
	if !bridgeIDPattern.MatchString(hostID) || !bridgeIDPattern.MatchString(slotID) || slotID == LocalDrawerClientID {
		return keys, errors.New("wsremote: invalid crypto identity")
	}
	var err error
	keys.H2D, err = sharedKey(privateKey, peerPublic, hostID+":"+slotID, "ws-remote-e2e-v1/host-to-device")
	if err != nil {
		return DirectionalKeys{}, err
	}
	keys.D2H, err = sharedKey(privateKey, peerPublic, hostID+":"+slotID, "ws-remote-e2e-v1/device-to-host")
	if err != nil {
		return DirectionalKeys{}, err
	}
	return keys, nil
}

func NormalizeWireEnvelopeID(eventID string) string {
	if bridgeIDPattern.MatchString(eventID) {
		return eventID
	}
	sum := sha256.Sum256([]byte(eventID))
	return hex.EncodeToString(sum[:])
}

func RandomEnvelopeID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func EnvelopeAAD(hostID, slotID, direction, envelopeID string) ([]byte, error) {
	if !bridgeIDPattern.MatchString(hostID) || !bridgeIDPattern.MatchString(slotID) || slotID == LocalDrawerClientID || !bridgeIDPattern.MatchString(envelopeID) || (direction != DirectionH2D && direction != DirectionD2H) {
		return nil, errors.New("wsremote: invalid envelope metadata")
	}
	// Field declaration order is the wire order, shared with browser clients.
	return json.Marshal(struct {
		V          int    `json:"v"`
		HostID     string `json:"host_id"`
		SlotID     string `json:"slot_id"`
		Direction  string `json:"direction"`
		EnvelopeID string `json:"envelope_id"`
	}{1, hostID, slotID, direction, envelopeID})
}

func SealEnvelope(key []byte, hostID, slotID, direction, envelopeID string, plaintext []byte) (string, error) {
	aad, err := EnvelopeAAD(hostID, slotID, direction, envelopeID)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return sealWire(key, nonce, plaintext, aad)
}

func OpenEnvelope(key []byte, hostID, slotID, direction, envelopeID, ciphertext string) ([]byte, error) {
	aad, err := EnvelopeAAD(hostID, slotID, direction, envelopeID)
	if err != nil {
		return nil, err
	}
	return openWire(key, ciphertext, aad)
}

var errEnvelopeTooLarge = errors.New("wsremote: encrypted payload exceeds wire envelope cap")

func sealWire(key, nonce, plaintext, aad []byte) (string, error) {
	if len(plaintext) > wsremoterelay.DefaultMaxEnvelopeBytes || base64.RawURLEncoding.EncodedLen(len(plaintext)+chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead) > wsremoterelay.DefaultMaxEnvelopeBytes {
		return "", errEnvelopeTooLarge
	}
	if len(nonce) != chacha20poly1305.NonceSizeX {
		return "", errors.New("wsremote: invalid nonce")
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return "", errors.New("wsremote: invalid encryption key")
	}
	wire := append([]byte(nil), nonce...)
	wire = aead.Seal(wire, nonce, plaintext, aad)
	return base64.RawURLEncoding.EncodeToString(wire), nil
}

func decodeBase64URL(s string, size int) ([]byte, error) {
	if len(s) > wsremoterelay.DefaultMaxEnvelopeBytes {
		return nil, errors.New("wsremote: oversized base64url payload")
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || base64.RawURLEncoding.EncodeToString(b) != s || (size >= 0 && len(b) != size) {
		return nil, errors.New("wsremote: invalid base64url payload")
	}
	return b, nil
}

func openWire(key []byte, ciphertext string, aad []byte) ([]byte, error) {
	wire, err := decodeBase64URL(ciphertext, -1)
	if err != nil {
		return nil, err
	}
	if len(wire) < chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
		return nil, errors.New("wsremote: truncated encrypted payload")
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, errors.New("wsremote: invalid encryption key")
	}
	plaintext, err := aead.Open(nil, wire[:chacha20poly1305.NonceSizeX], wire[chacha20poly1305.NonceSizeX:], aad)
	if err != nil {
		return nil, errors.New("wsremote: encrypted payload authentication failed")
	}
	return plaintext, nil
}
