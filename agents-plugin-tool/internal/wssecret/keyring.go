// Package wssecret seals secrets at rest under one per-install keyring.
//
// The keyring file holds a random 256-bit master key wrapped by an OS
// protector (DPAPI on Windows, a machine-identity HKDF key on macOS and
// Linux, or the reduced-protection salt-only scheme when no identity
// exists). Each store derives its own AES-256-GCM subkey from the master key
// by purpose. The threat model is offline copies (backups, sync folders,
// disk images) read elsewhere, not a hostile process under the same user.
//
// A keyring is minted only by Ensure/EnsureFor, only when no keyring file
// exists and no sibling store is already sealed; reads never mint, and an
// existing keyring is never replaced.
package wssecret

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/kang-sw/devenv/internal/wsprivfile"
)

const (
	keyringSchemaVersion = 1
	keyringMaxBytes      = 64 << 10
	saltSize             = 32
	// maxCachedKeyrings bounds Open's process-wide cache; production uses
	// one directory, so eviction only affects processes that open many.
	maxCachedKeyrings = 16
)

// keyringFile is the on-disk shape of secret-keyring.json. Byte fields
// marshal as standard base64.
type keyringFile struct {
	SchemaVersion int    `json:"schema_version"`
	KeyID         string `json:"key_id"`
	Protector     string `json:"protector"`
	Salt          []byte `json:"salt"`
	Nonce         []byte `json:"nonce,omitempty"`
	WrappedKey    []byte `json:"wrapped_key"`
}

// keyState is an unwrapped keyring.
type keyState struct {
	keyID    [keyIDSize]byte
	keyIDHex string
	scheme   string
	dek      []byte
}

// Keyring is a handle on the keyring file in one auth directory. It is safe
// for concurrent use. Until the file exists the handle is absent and
// re-checks the file on each Ensure, EnsureFor, or Sealer call, so a keyring
// another process minted is picked up; once loaded, it serves every Sealer
// from memory.
type Keyring struct {
	dir       string
	path      string
	protector Protector

	mu      sync.Mutex
	state   *keyState
	sealers map[string]*Sealer
}

var cache struct {
	mu sync.Mutex
	m  map[string]*Keyring
}

// Open returns the process-wide handle for the keyring in the auth directory
// dir (the directory holding credentials.json), using SystemProtector. Once
// a keyring loads, later Opens of the same cleaned dir reuse it without
// touching disk, so it unwraps at most once per process in production's
// single-root use; a process opening more than maxCachedKeyrings distinct
// directories may evict and re-unwrap a handle (the degraded warning stays
// once per process regardless). A salt-only keyring logs its Warning once per
// process on load or mint (see SetWarningWriter). A missing file
// returns the handle together with an error satisfying errors.Is(err,
// ErrAbsent) and creates nothing; an unreadable one returns the handle with
// an ErrKeyringUnreadable error and is retried on the next call.
func Open(dir string) (*Keyring, error) {
	dir = filepath.Clean(dir)
	cache.mu.Lock()
	k := cache.m[dir]
	if k == nil {
		if cache.m == nil {
			cache.m = make(map[string]*Keyring)
		}
		if len(cache.m) >= maxCachedKeyrings {
			for d := range cache.m {
				delete(cache.m, d)
				break
			}
		}
		k = newKeyring(dir, SystemProtector())
		cache.m[dir] = k
	}
	cache.mu.Unlock()
	return k, k.refresh()
}

// OpenWithProtector returns a new, uncached handle for the keyring in dir
// under p, with Open's result semantics. Independent handles on one
// directory behave like separate processes: they agree on one keyring
// through the file alone. Tests use it with MachineProtector or
// SaltOnlyProtector so they never read host identity or share state.
func OpenWithProtector(dir string, p Protector) (*Keyring, error) {
	if p == nil {
		return nil, errors.New("wssecret: nil protector")
	}
	k := newKeyring(filepath.Clean(dir), p)
	return k, k.refresh()
}

// Forget drops Open's cached handle for dir, so the next Open re-reads the
// file. Call it only after an offline reset moved the keyring aside; handles
// already held keep their keys.
func Forget(dir string) {
	cache.mu.Lock()
	delete(cache.m, filepath.Clean(dir))
	cache.mu.Unlock()
}

func newKeyring(dir string, p Protector) *Keyring {
	return &Keyring{dir: dir, path: filepath.Join(dir, KeyringName), protector: p}
}

func (k *Keyring) refresh() error {
	defer k.logDegraded() // runs after the unlock below
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.state != nil {
		return nil
	}
	return k.loadLocked()
}

// Path returns the keyring file path.
func (k *Keyring) Path() string { return k.path }

// Ensure makes the keyring exist, minting it if no keyring file exists and no
// registered store is sealed. It probes every registered store; a store that
// judges its own state authoritatively calls EnsureFor instead.
func (k *Keyring) Ensure() error { return k.EnsureFor("") }

// EnsureFor is Ensure for the calling store, which is excluded from the
// sealed-store probe because it has already judged its own on-disk state.
// An existing keyring is loaded, never replaced; one that cannot be read
// fails as ErrKeyringUnreadable. With no keyring but a sealed sibling store,
// it fails as ErrMintRefused. Concurrent mints from any number of handles or
// processes publish exactly one keyring; losers load the winner.
func (k *Keyring) EnsureFor(store Store) error {
	defer k.logDegraded() // runs after the unlock below
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.state != nil {
		return nil
	}
	err := k.loadLocked()
	if !errors.Is(err, ErrAbsent) {
		return err
	}
	if err := checkSealedStores(k.dir, store); err != nil {
		return &refusedError{path: k.path, cause: err}
	}
	return k.mintLocked()
}

// Sealer returns the cached sealer for purpose, deriving its subkey once. It
// never mints: with no keyring file it fails with ErrAbsent.
func (k *Keyring) Sealer(purpose string) (*Sealer, error) {
	if _, ok := purposes[purpose]; !ok {
		return nil, fmt.Errorf("wssecret: unknown purpose %q", purpose)
	}
	defer k.logDegraded() // runs after the unlock below
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.state == nil {
		if err := k.loadLocked(); err != nil {
			return nil, err
		}
	}
	if s := k.sealers[purpose]; s != nil {
		return s, nil
	}
	s, err := newSealer(k.state, k.path, purpose)
	if err != nil {
		return nil, err
	}
	k.sealers[purpose] = s
	return s, nil
}

func (k *Keyring) loaded() *keyState {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.state
}

// KeyID returns the loaded keyring's 16-hex-digit id, or "" while absent.
func (k *Keyring) KeyID() string {
	if st := k.loaded(); st != nil {
		return st.keyIDHex
	}
	return ""
}

// Protector returns the loaded keyring's recorded protector name, or "".
func (k *Keyring) Protector() string {
	if st := k.loaded(); st != nil {
		return st.scheme
	}
	return ""
}

// Degraded reports whether the loaded keyring uses ProtectorSaltOnly.
func (k *Keyring) Degraded() bool { return k.Protector() == ProtectorSaltOnly }

// Warning returns the reduced-protection warning for a salt-only keyring,
// and "" otherwise (including while absent). Callers surface it in the
// daemon log and their status output.
func (k *Keyring) Warning() string {
	if !k.Degraded() {
		return ""
	}
	return "wssecret: keyring " + k.path + " uses the reduced-protection " + ProtectorSaltOnly +
		" protector because no machine identity was available when it was created; sealed stores are protected only against copies that omit the keyring file"
}

func (k *Keyring) unreadable(reason string, cause error) error {
	return newError(ErrKeyringUnreadable, k.path, reason, cause)
}

// loadLocked reads and unwraps the keyring file. It never writes.
func (k *Keyring) loadLocked() error {
	f, err := openRegular(k.path)
	if errors.Is(err, errUnparseable) {
		return k.unreadable("not a regular file", nil)
	}
	if err != nil {
		return k.unreadable("", err)
	}
	if f == nil {
		return newError(ErrAbsent, k.path, "", nil)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, keyringMaxBytes+1))
	if err != nil {
		return k.unreadable("", err)
	}
	if len(data) > keyringMaxBytes {
		return k.unreadable("file is too large", nil)
	}
	var rec keyringFile
	if json.Unmarshal(data, &rec) != nil {
		return k.unreadable("invalid keyring JSON", nil)
	}
	if err := k.validate(&rec); err != nil {
		return err
	}
	dek, err := unwrapKey(k.protector, rec.KeyID, rec.Protector, rec.Salt, rec.Nonce, rec.WrappedKey)
	if err != nil {
		return k.unreadable("protector "+rec.Protector, err)
	}
	if len(dek) != keySize {
		return k.unreadable("protector "+rec.Protector, errUnwrapFailed)
	}
	st := &keyState{keyIDHex: rec.KeyID, scheme: rec.Protector, dek: dek}
	hex.Decode(st.keyID[:], []byte(rec.KeyID))
	k.setLocked(st)
	return nil
}

func (k *Keyring) validate(rec *keyringFile) error {
	switch {
	case rec.SchemaVersion > keyringSchemaVersion:
		return k.unreadable("schema_version "+strconv.Itoa(rec.SchemaVersion)+" is newer than this version supports", nil)
	case rec.SchemaVersion != keyringSchemaVersion:
		return k.unreadable("unsupported schema_version "+strconv.Itoa(rec.SchemaVersion), nil)
	case !validKeyID(rec.KeyID):
		return k.unreadable("key_id is malformed", nil)
	case len(rec.Salt) != saltSize:
		return k.unreadable("salt has the wrong length", nil)
	case len(rec.WrappedKey) == 0:
		return k.unreadable("wrapped_key is missing", nil)
	}
	switch rec.Protector {
	case ProtectorDPAPI:
		if len(rec.Nonce) != 0 {
			return k.unreadable("dpapi keyring carries a nonce", nil)
		}
	case ProtectorIOPlatformUUID, ProtectorMachineID, ProtectorSaltOnly:
		if len(rec.Nonce) != nonceSize || len(rec.WrappedKey) != keySize+tagSize {
			return k.unreadable("nonce or wrapped_key has the wrong length", nil)
		}
	default:
		return k.unreadable("unknown protector", nil)
	}
	return nil
}

func (k *Keyring) setLocked(st *keyState) {
	k.state = st
	k.sealers = make(map[string]*Sealer, len(purposes))
}

// mintLocked creates a keyring: it writes a staged owner-only file and
// publishes it with os.Link, which fails if any keyring appeared meanwhile;
// the loser discards its staged file and loads the winner.
func (k *Keyring) mintLocked() error {
	var keyID [keyIDSize]byte
	dek := make([]byte, keySize)
	salt := make([]byte, saltSize)
	var tag [8]byte
	for _, b := range [][]byte{keyID[:], dek, salt, tag[:]} {
		if _, err := rand.Read(b); err != nil {
			return k.mintFailed(err)
		}
	}
	keyIDHex := hex.EncodeToString(keyID[:])
	scheme, nonce, wrapped, err := wrapKey(k.protector, keyIDHex, dek, salt)
	if err != nil {
		return k.mintFailed(err)
	}
	data, err := json.MarshalIndent(keyringFile{
		SchemaVersion: keyringSchemaVersion,
		KeyID:         keyIDHex,
		Protector:     scheme,
		Salt:          salt,
		Nonce:         nonce,
		WrappedKey:    wrapped,
	}, "", "  ")
	if err != nil {
		return k.mintFailed(err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(k.dir, 0o700); err != nil {
		return k.mintFailed(err)
	}
	staged := k.path + ".staged-" + hex.EncodeToString(tag[:])
	if err := writeStaged(staged, data); err != nil {
		return k.mintFailed(err)
	}
	linkErr := os.Link(staged, k.path)
	_ = os.Remove(staged)
	if errors.Is(linkErr, fs.ErrExist) {
		return k.loadLocked()
	}
	if linkErr != nil {
		return k.mintFailed(linkErr)
	}
	syncDir(k.dir)
	k.setLocked(&keyState{keyID: keyID, keyIDHex: keyIDHex, scheme: scheme, dek: dek})
	return nil
}

func (k *Keyring) mintFailed(err error) error {
	return fmt.Errorf("wssecret: create keyring %s: %w", k.path, err)
}

// writeStaged writes data to a new owner-only file and syncs it, removing
// the file on any failure.
func writeStaged(path string, data []byte) error {
	f, err := wsprivfile.CreateExclusive(path)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// syncDir makes the published link durable where the platform supports
// directory sync; failure is harmless because the keyring is re-read.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
