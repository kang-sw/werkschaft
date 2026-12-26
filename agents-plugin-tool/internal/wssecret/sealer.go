package wssecret

import (
	"bytes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// Purposes select per-store subkeys derived from the master key. Each store
// uses its own purpose; a new sealed store adds one constant here.
const (
	// PurposeCredentials seals the credentials.json envelope.
	PurposeCredentials = "credentials"
	// PurposeBridge seals remote-bridge.sqlite secret columns.
	PurposeBridge = "remote-bridge"
	// PurposeBridgeLookup keys the HMAC-SHA256 digest of bridge secrets that
	// are looked up by value (LookupMAC only; it cannot seal).
	PurposeBridgeLookup = "remote-bridge-lookup"
	// PurposeHTTPAuth seals the auth/http-auth.json envelope (per-target
	// HTTP credentials for ws/curl and daemon consumers).
	PurposeHTTPAuth = "http-auth"
)

type purposeKind uint8

const (
	kindAEAD purposeKind = iota + 1
	kindMAC
)

// purposes is the closed purpose set; it also bounds each keyring's sealer
// cache.
var purposes = map[string]purposeKind{
	PurposeCredentials:  kindAEAD,
	PurposeBridge:       kindAEAD,
	PurposeBridgeLookup: kindMAC,
	PurposeHTTPAuth:     kindAEAD,
}

const (
	keySize   = 32
	nonceSize = 12
	tagSize   = 16
	keyIDSize = 8

	// sealedVersion leads every binary sealed value:
	// version | key_id (8) | nonce (12) | ciphertext || tag (16).
	sealedVersion    = 0x02
	sealedHeaderSize = 1 + keyIDSize + nonceSize

	subkeyInfoBase = "werkschaft/wssecret/v1/"

	// EnvelopeAlg is the only Envelope algorithm.
	EnvelopeAlg = "A256GCM"
)

// Envelope is the JSON form of one sealed document. Nonce and Ciphertext
// (ciphertext || tag) marshal as standard base64.
type Envelope struct {
	Alg        string `json:"alg"`
	KeyID      string `json:"key_id"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

// Sealer seals and opens values under one purpose's subkey. It is safe for
// concurrent use and holds its key in memory, so sealing touches no file.
type Sealer struct {
	purpose  string
	path     string // keyring path, for diagnostics
	keyID    [keyIDSize]byte
	keyIDHex string
	aead     cipher.AEAD // AEAD purposes
	macKey   []byte      // MAC purposes
}

func newSealer(st *keyState, path, purpose string) (*Sealer, error) {
	kind, ok := purposes[purpose]
	if !ok {
		return nil, fmt.Errorf("wssecret: unknown purpose %q", purpose)
	}
	subkey, err := deriveKey(st.dek, nil, subkeyInfoBase+purpose)
	if err != nil {
		return nil, err
	}
	s := &Sealer{purpose: purpose, path: path, keyID: st.keyID, keyIDHex: st.keyIDHex}
	if kind == kindMAC {
		s.macKey = subkey
		return s, nil
	}
	if s.aead, err = newGCM(subkey); err != nil {
		return nil, err
	}
	return s, nil
}

// Purpose returns the sealer's purpose.
func (s *Sealer) Purpose() string { return s.purpose }

// KeyID returns the 16-hex-digit id of the keyring the sealer derives from.
func (s *Sealer) KeyID() string { return s.keyIDHex }

func (s *Sealer) requireAEAD() error {
	if s.aead == nil {
		return fmt.Errorf("wssecret: purpose %q is a lookup key and cannot seal", s.purpose)
	}
	return nil
}

func (s *Sealer) authFailed(reason string) error {
	return newError(ErrAuthFailed, s.path, reason, nil)
}

func (s *Sealer) mismatch(foreign string) error {
	return newError(ErrKeyMismatch, s.path, "encrypted with a different keyring ("+foreign+"); this keyring is "+s.keyIDHex, nil)
}

// Seal encrypts plaintext bound to aad and returns the binary sealed form.
func (s *Sealer) Seal(plaintext, aad []byte) ([]byte, error) {
	if err := s.requireAEAD(); err != nil {
		return nil, err
	}
	out := make([]byte, sealedHeaderSize, sealedHeaderSize+len(plaintext)+tagSize)
	out[0] = sealedVersion
	copy(out[1:], s.keyID[:])
	nonce := out[1+keyIDSize : sealedHeaderSize]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(out, nonce, plaintext, aad), nil
}

// Open authenticates and decrypts a value produced by Seal under the same
// aad. A different keyring's value fails as ErrKeyMismatch; a malformed,
// truncated, or tampered value fails as ErrAuthFailed.
func (s *Sealer) Open(sealed, aad []byte) ([]byte, error) {
	if err := s.requireAEAD(); err != nil {
		return nil, err
	}
	if len(sealed) < 1 {
		return nil, s.authFailed("sealed value is empty")
	}
	if sealed[0] != sealedVersion {
		return nil, s.authFailed("unsupported sealed value format")
	}
	if len(sealed) < sealedHeaderSize+tagSize {
		return nil, s.authFailed("sealed value is truncated")
	}
	keyID := sealed[1 : 1+keyIDSize]
	if !bytes.Equal(keyID, s.keyID[:]) {
		return nil, s.mismatch(hex.EncodeToString(keyID))
	}
	plain, err := s.aead.Open(nil, sealed[1+keyIDSize:sealedHeaderSize], sealed[sealedHeaderSize:], aad)
	if err != nil {
		return nil, s.authFailed("sealed value is corrupt or was tampered with")
	}
	return plain, nil
}

// SealEnvelope encrypts plaintext bound to aad into an Envelope.
func (s *Sealer) SealEnvelope(plaintext, aad []byte) (Envelope, error) {
	if err := s.requireAEAD(); err != nil {
		return Envelope{}, err
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return Envelope{}, err
	}
	return Envelope{
		Alg:        EnvelopeAlg,
		KeyID:      s.keyIDHex,
		Nonce:      nonce,
		Ciphertext: s.aead.Seal(nil, nonce, plaintext, aad),
	}, nil
}

// OpenEnvelope validates env and decrypts it under aad, with the same typed
// failures as Open.
func (s *Sealer) OpenEnvelope(env Envelope, aad []byte) ([]byte, error) {
	if err := s.requireAEAD(); err != nil {
		return nil, err
	}
	switch {
	case env.Alg != EnvelopeAlg:
		return nil, s.authFailed("unsupported envelope algorithm")
	case !validKeyID(env.KeyID):
		return nil, s.authFailed("envelope key_id is malformed")
	case env.KeyID != s.keyIDHex:
		return nil, s.mismatch(env.KeyID)
	case len(env.Nonce) != nonceSize:
		return nil, s.authFailed("envelope nonce has the wrong length")
	case len(env.Ciphertext) < tagSize:
		return nil, s.authFailed("envelope ciphertext is truncated")
	}
	plain, err := s.aead.Open(nil, env.Nonce, env.Ciphertext, aad)
	if err != nil {
		return nil, s.authFailed("envelope is corrupt or was tampered with")
	}
	return plain, nil
}

// LookupMAC returns HMAC-SHA256(subkey, data): a deterministic digest under
// this keyring, for secrets stored only as lookup keys. It is defined only
// for lookup purposes such as PurposeBridgeLookup and panics on a sealing
// purpose, which is a programming error.
func (s *Sealer) LookupMAC(data []byte) []byte {
	if s.macKey == nil {
		panic("wssecret: LookupMAC on sealing purpose " + s.purpose)
	}
	mac := hmac.New(sha256.New, s.macKey)
	mac.Write(data)
	return mac.Sum(nil)
}

// validKeyID reports whether id is 16 lowercase hex digits.
func validKeyID(id string) bool {
	if len(id) != 2*keyIDSize {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
