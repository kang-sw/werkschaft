package wssecret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"

	"golang.org/x/crypto/hkdf"
)

// Protector names recorded in a keyring's "protector" member.
const (
	// ProtectorDPAPI wraps the master key with Windows DPAPI under the
	// current user, using the salt as entropy.
	ProtectorDPAPI = "dpapi"
	// ProtectorIOPlatformUUID derives the wrapping key from the macOS
	// hardware IOPlatformUUID and the salt.
	ProtectorIOPlatformUUID = "hkdf-sha256-ioplatformuuid"
	// ProtectorMachineID derives the wrapping key from the Linux machine-id
	// and the salt.
	ProtectorMachineID = "hkdf-sha256-machine-id"
	// ProtectorSaltOnly is the reduced-protection scheme used when no
	// machine identity exists: the wrapping key derives from the salt alone,
	// so it only protects copies that omit the keyring file.
	ProtectorSaltOnly = "salt-only"
)

const (
	kekInfo         = "werkschaft/wssecret/kek/v1"
	kekSaltOnlyInfo = "werkschaft/wssecret/kek/v1/salt-only"
	keyringAADBase  = "werkschaft/wssecret/keyring/v1|"
)

// Protector wraps and unwraps the keyring's master key. Values come from
// SystemProtector, MachineProtector, or SaltOnlyProtector; the method set is
// unexported so every scheme stays one of the recorded protector names.
//
// A keyring is always opened with the protector it records. A salt-only
// keyring opens under any Protector; any other recorded scheme opens only
// under a Protector of that scheme, with no fallback.
type Protector interface {
	// scheme names the protector a new keyring records: the protector's
	// own scheme, or ProtectorSaltOnly when it has no machine identity.
	scheme() (string, error)
	// wrap and unwrap handle the protector's own (non-salt-only) scheme.
	wrap(scheme string, dek, salt, aad []byte) (nonce, wrapped []byte, err error)
	unwrap(scheme string, salt, nonce, wrapped, aad []byte) ([]byte, error)
}

// machineProtector derives the wrapping key from a machine identity.
type machineProtector struct {
	name     string
	identity func() string
}

// MachineProtector returns a protector of the machine-identity scheme name
// (ProtectorIOPlatformUUID or ProtectorMachineID) whose identity comes from
// identity. An empty identity means none is available: minting then records
// ProtectorSaltOnly, and opening a keyring of scheme name fails as
// ErrKeyringUnreadable. Production uses SystemProtector; tests in this and
// other packages inject a fixed identity here so they never read host state.
// Any other name yields a protector that refuses every operation.
func MachineProtector(name string, identity func() string) Protector {
	return &machineProtector{name: name, identity: identity}
}

// SaltOnlyProtector returns the reduced-protection protector used when no
// machine identity exists. It also opens salt-only keyrings, like every
// Protector.
func SaltOnlyProtector() Protector {
	return &machineProtector{name: ProtectorSaltOnly}
}

func (p *machineProtector) valid() bool {
	return p.name == ProtectorIOPlatformUUID || p.name == ProtectorMachineID || p.name == ProtectorSaltOnly
}

func (p *machineProtector) id() string {
	if p.identity == nil || p.name == ProtectorSaltOnly {
		return ""
	}
	return p.identity()
}

func (p *machineProtector) scheme() (string, error) {
	if !p.valid() {
		return "", errUnsupportedProtector
	}
	if p.id() == "" {
		return ProtectorSaltOnly, nil
	}
	return p.name, nil
}

func (p *machineProtector) kek(scheme string, salt []byte) ([]byte, error) {
	if !p.valid() || scheme != p.name || scheme == ProtectorSaltOnly {
		return nil, errForeignProtector
	}
	id := p.id()
	if id == "" {
		return nil, ErrIdentityUnavailable
	}
	return deriveKey([]byte(id), salt, kekInfo)
}

func (p *machineProtector) wrap(scheme string, dek, salt, aad []byte) ([]byte, []byte, error) {
	kek, err := p.kek(scheme, salt)
	if err != nil {
		return nil, nil, err
	}
	return gcmWrap(kek, dek, aad)
}

func (p *machineProtector) unwrap(scheme string, salt, nonce, wrapped, aad []byte) ([]byte, error) {
	kek, err := p.kek(scheme, salt)
	if err != nil {
		return nil, err
	}
	return gcmUnwrap(kek, nonce, wrapped, aad)
}

var (
	errUnsupportedProtector = errors.New("unsupported protector")
	errForeignProtector     = errors.New("recorded protector is not available on this host")
	errUnwrapFailed         = errors.New("master key unwrap failed")
)

// keyringAAD binds a wrapped master key to its key id and protector name.
func keyringAAD(keyID, scheme string) []byte {
	return []byte(keyringAADBase + keyID + "|" + scheme)
}

// wrapKey wraps dek for a new keyring under p (or salt-only when p has no
// identity) and returns the recorded scheme.
func wrapKey(p Protector, keyID string, dek, salt []byte) (scheme string, nonce, wrapped []byte, err error) {
	if scheme, err = p.scheme(); err != nil {
		return "", nil, nil, err
	}
	aad := keyringAAD(keyID, scheme)
	if scheme == ProtectorSaltOnly {
		kek, err := deriveKey(salt, nil, kekSaltOnlyInfo)
		if err != nil {
			return "", nil, nil, err
		}
		nonce, wrapped, err = gcmWrap(kek, dek, aad)
		return scheme, nonce, wrapped, err
	}
	nonce, wrapped, err = p.wrap(scheme, dek, salt, aad)
	return scheme, nonce, wrapped, err
}

// unwrapKey opens a recorded keyring's master key. Salt-only needs no
// protector; every other scheme goes to p, which refuses a foreign scheme.
func unwrapKey(p Protector, keyID, scheme string, salt, nonce, wrapped []byte) ([]byte, error) {
	aad := keyringAAD(keyID, scheme)
	if scheme == ProtectorSaltOnly {
		kek, err := deriveKey(salt, nil, kekSaltOnlyInfo)
		if err != nil {
			return nil, err
		}
		return gcmUnwrap(kek, nonce, wrapped, aad)
	}
	return p.unwrap(scheme, salt, nonce, wrapped, aad)
}

// deriveKey returns 32 bytes of HKDF-SHA256(ikm, salt, info).
func deriveKey(ikm, salt []byte, info string) ([]byte, error) {
	key := make([]byte, keySize)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte(info)), key); err != nil {
		return nil, err
	}
	return key, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func gcmWrap(kek, dek, aad []byte) ([]byte, []byte, error) {
	aead, err := newGCM(kek)
	if err != nil {
		return nil, nil, err
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return nonce, aead.Seal(nil, nonce, dek, aad), nil
}

func gcmUnwrap(kek, nonce, wrapped, aad []byte) ([]byte, error) {
	if len(nonce) != nonceSize || len(wrapped) != keySize+tagSize {
		return nil, errUnwrapFailed
	}
	aead, err := newGCM(kek)
	if err != nil {
		return nil, err
	}
	dek, err := aead.Open(nil, nonce, wrapped, aad)
	if err != nil {
		return nil, errUnwrapFailed
	}
	return dek, nil
}
