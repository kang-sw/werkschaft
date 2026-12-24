package wssecret

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/crypto/hkdf"
)

const (
	fixtureUUID      = "6f1c2a3b-4d5e-4f60-8a9b-0c1d2e3f4a5b"
	otherMachineID   = "fedcba9876543210fedcba9876543210"
	fixtureUUIDOther = "11111111-2222-4333-8444-555555555555"
)

func fixedProtector(name, id string) Protector {
	return MachineProtector(name, func() string { return id })
}

// A machine-identity keyring opened without its identity, under a different
// identity, or under a foreign protector fails as ErrKeyringUnreadable through
// every entry point, is never re-minted, and quotes neither identity.
func TestProtectorMissingIdentityNeverRemints(t *testing.T) {
	k, authDir := mintedKeyring(t, smokeProtector())
	path := filepath.Join(authDir, KeyringName)
	before := snapshotTree(t, authDir)
	for _, tc := range []struct {
		name  string
		p     Protector
		cause error
	}{
		{"empty identity", fixedProtector(ProtectorMachineID, ""), ErrIdentityUnavailable},
		{"nil identity func", MachineProtector(ProtectorMachineID, nil), ErrIdentityUnavailable},
		{"other identity", fixedProtector(ProtectorMachineID, otherMachineID), errUnwrapFailed},
		{"foreign ioplatform protector", fixedProtector(ProtectorIOPlatformUUID, smokeMachineID), errForeignProtector},
		{"salt-only protector", SaltOnlyProtector(), errForeignProtector},
		{"invalid protector name", fixedProtector("bogus", smokeMachineID), errForeignProtector},
	} {
		h, err := OpenWithProtector(authDir, tc.p)
		mustKind(t, tc.name+" Open", err, ErrKeyringUnreadable)
		if !errors.Is(err, tc.cause) || !strings.Contains(err.Error(), "protector "+ProtectorMachineID) || !strings.Contains(err.Error(), path) {
			t.Fatalf("%s: err = %v, want cause %v naming the protector and path", tc.name, err, tc.cause)
		}
		if tc.cause != ErrIdentityUnavailable && errors.Is(err, ErrIdentityUnavailable) {
			t.Fatalf("%s: err = %v reports a missing identity", tc.name, err)
		}
		assertSafeDiag(t, tc.name, err, []byte(smokeMachineID), []byte(otherMachineID), k.loaded().dek)
		mustKind(t, tc.name+" Ensure", h.Ensure(), ErrKeyringUnreadable)
		mustKind(t, tc.name+" EnsureFor", h.EnsureFor(StoreBridge), ErrKeyringUnreadable)
		_, err = h.Sealer(PurposeBridge)
		mustKind(t, tc.name+" Sealer", err, ErrKeyringUnreadable)
		if h.KeyID() != "" || h.Protector() != "" || !reflect.DeepEqual(snapshotTree(t, authDir), before) {
			t.Fatalf("%s: keyring was re-minted or loaded", tc.name)
		}
	}
	again, err := OpenWithProtector(authDir, smokeProtector())
	if err != nil || again.KeyID() != k.KeyID() {
		t.Fatalf("original identity after refusals = %v (key %q, want %q)", err, again.KeyID(), k.KeyID())
	}
}

// Both machine-identity schemes record their own name, reopen under the same
// identity, and bind to their scheme: the same identity under the other
// scheme is foreign.
func TestProtectorMachineSchemesBindNameAndIdentity(t *testing.T) {
	for _, tc := range []struct{ name, id, otherID, otherName string }{
		{ProtectorMachineID, smokeMachineID, otherMachineID, ProtectorIOPlatformUUID},
		{ProtectorIOPlatformUUID, fixtureUUID, fixtureUUIDOther, ProtectorMachineID},
	} {
		k, authDir := mintedKeyring(t, fixedProtector(tc.name, tc.id))
		if k.Protector() != tc.name || k.Degraded() {
			t.Fatalf("%s: minted protector %q degraded %v", tc.name, k.Protector(), k.Degraded())
		}
		raw := mustRead(t, filepath.Join(authDir, KeyringName))
		if f := leakedForm(string(raw), []byte(tc.id), k.loaded().dek); f != "" {
			t.Fatalf("%s: keyring file carries %q", tc.name, f)
		}
		sealed, err := mustSealer(t, k, PurposeCredentials).Seal([]byte("scheme"), nil)
		if err != nil {
			t.Fatal(err)
		}
		reopened, err := OpenWithProtector(authDir, fixedProtector(tc.name, tc.id))
		if err != nil || reopened.KeyID() != k.KeyID() || reopened.Protector() != tc.name {
			t.Fatalf("%s: reopen = %v", tc.name, err)
		}
		if got, err := mustSealer(t, reopened, PurposeCredentials).Open(sealed, nil); err != nil || string(got) != "scheme" {
			t.Fatalf("%s: reopened Open = %q, %v", tc.name, got, err)
		}
		_, err = OpenWithProtector(authDir, fixedProtector(tc.name, tc.otherID))
		if !errors.Is(err, ErrKeyringUnreadable) || !errors.Is(err, errUnwrapFailed) {
			t.Fatalf("%s: other identity = %v", tc.name, err)
		}
		_, err = OpenWithProtector(authDir, fixedProtector(tc.otherName, tc.id))
		if !errors.Is(err, ErrKeyringUnreadable) || !errors.Is(err, errForeignProtector) {
			t.Fatalf("%s: foreign scheme = %v", tc.name, err)
		}
	}
}

// A protector with an unsupported name refuses to mint and writes nothing.
func TestProtectorInvalidNameRefusesMint(t *testing.T) {
	authDir, daemonDir := fixtureDirs(t)
	before := snapshotTree(t, daemonDir)
	k, _ := OpenWithProtector(authDir, fixedProtector("hkdf-sha256-unknown", smokeMachineID))
	err := k.Ensure()
	if err == nil || !errors.Is(err, errUnsupportedProtector) || errors.Is(err, ErrAbsent) {
		t.Fatalf("Ensure = %v, want an unsupported-protector failure", err)
	}
	assertSafeDiag(t, "invalid name", err, []byte(smokeMachineID))
	if k.KeyID() != "" || len(dirEntries(t, authDir)) != 0 || !reflect.DeepEqual(snapshotTree(t, daemonDir), before) {
		t.Fatal("refused mint wrote files or loaded a key")
	}
	if _, err := OpenWithProtector(authDir, nil); err == nil {
		t.Fatal("OpenWithProtector(nil) succeeded")
	}
}

// A salt-only keyring needs no identity, so it opens under every protector,
// including one whose identity vanished and one with an unsupported name.
func TestProtectorSaltOnlyOpensUnderEveryProtector(t *testing.T) {
	resetWarningForTest()
	t.Cleanup(resetWarningForTest)
	var log lockedBuf
	defer SetWarningWriter(&log)()
	k, authDir := mintedKeyring(t, fixedProtector(ProtectorIOPlatformUUID, ""))
	if k.Protector() != ProtectorSaltOnly {
		t.Fatalf("protector = %q, want salt-only", k.Protector())
	}
	for _, p := range []Protector{
		SaltOnlyProtector(), MachineProtector(ProtectorMachineID, nil),
		fixedProtector(ProtectorIOPlatformUUID, fixtureUUID), fixedProtector("bogus", ""), SystemProtector(),
	} {
		h, err := OpenWithProtector(authDir, p)
		if err != nil || h.KeyID() != k.KeyID() || !h.Degraded() || !strings.Contains(h.Warning(), h.Path()) {
			t.Fatalf("salt-only reopen = %v (key %q degraded %v)", err, h.KeyID(), h.Degraded())
		}
	}
}

// The wrapped master key follows the documented scheme: an independent HKDF
// key-encryption key over identity and salt unwraps it under the keyring AAD,
// and the result derives the keyring's sealers.
func TestProtectorKeyringWrapMatchesSpec(t *testing.T) {
	for _, tc := range []struct {
		p    Protector
		ikm  func(salt []byte) ([]byte, []byte, string) // ikm, salt, info
		name string
	}{
		{smokeProtector(), func(salt []byte) ([]byte, []byte, string) {
			return []byte(smokeMachineID), salt, "werkschaft/wssecret/kek/v1"
		}, ProtectorMachineID},
		{SaltOnlyProtector(), func(salt []byte) ([]byte, []byte, string) {
			return salt, nil, "werkschaft/wssecret/kek/v1/salt-only"
		}, ProtectorSaltOnly},
	} {
		resetWarningForTest()
		var log lockedBuf
		restore := SetWarningWriter(&log)
		k, authDir := mintedKeyring(t, tc.p)
		restore()
		var rec keyringFile
		if err := json.Unmarshal(mustRead(t, filepath.Join(authDir, KeyringName)), &rec); err != nil {
			t.Fatal(err)
		}
		if rec.Protector != tc.name {
			t.Fatalf("protector = %q, want %q", rec.Protector, tc.name)
		}
		ikm, salt, info := tc.ikm(rec.Salt)
		kek := make([]byte, 32)
		if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte(info)), kek); err != nil {
			t.Fatal(err)
		}
		aad := []byte("werkschaft/wssecret/keyring/v1|" + rec.KeyID + "|" + rec.Protector)
		dek, err := specGCM(t, kek).Open(nil, rec.Nonce, rec.WrappedKey, aad)
		if err != nil || !bytes.Equal(dek, k.loaded().dek) {
			t.Fatalf("%s: spec unwrap = %v (matches loaded key %v)", tc.name, err, bytes.Equal(dek, k.loaded().dek))
		}
		if _, err := specGCM(t, kek).Open(nil, rec.Nonce, rec.WrappedKey, []byte("werkschaft/wssecret/keyring/v1|"+rec.KeyID+"|other")); err == nil {
			t.Fatalf("%s: wrapped key is not bound to its protector name", tc.name)
		}
	}
	resetWarningForTest()

	p := smokeProtector().(*machineProtector)
	salt1, salt2 := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	k1, err1 := p.kek(ProtectorMachineID, salt1)
	k1b, _ := p.kek(ProtectorMachineID, salt1)
	k2, _ := p.kek(ProtectorMachineID, salt2)
	k3, _ := fixedProtector(ProtectorMachineID, otherMachineID).(*machineProtector).kek(ProtectorMachineID, salt1)
	if err1 != nil || !bytes.Equal(k1, k1b) || bytes.Equal(k1, k2) || bytes.Equal(k1, k3) {
		t.Fatal("key-encryption key is not a deterministic function of identity and salt")
	}
}
