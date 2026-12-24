package wssecret

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const smokeMachineID = "0123456789abcdef0123456789abcdef"

func smokeProtector() Protector {
	return MachineProtector(ProtectorMachineID, func() string { return smokeMachineID })
}

func TestKeyringSmokeMintSealOpen(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	keyringPath := filepath.Join(authDir, KeyringName)

	k, err := OpenWithProtector(authDir, smokeProtector())
	if k == nil || !errors.Is(err, ErrAbsent) {
		t.Fatalf("OpenWithProtector on empty dir = %v, %v; want handle and ErrAbsent", k, err)
	}
	if _, err := k.Sealer(PurposeCredentials); !errors.Is(err, ErrAbsent) {
		t.Fatalf("Sealer before Ensure = %v, want ErrAbsent", err)
	}
	if _, err := os.Lstat(keyringPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reads created the keyring: %v", err)
	}

	if err := k.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got := k.KeyID(); !validKeyID(got) {
		t.Fatalf("KeyID = %q", got)
	}
	if k.Protector() != ProtectorMachineID || k.Degraded() || k.Warning() != "" {
		t.Fatalf("protector = %q degraded = %v warning = %q", k.Protector(), k.Degraded(), k.Warning())
	}
	info, err := os.Stat(keyringPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("keyring mode = %v, want 0600", info.Mode().Perm())
	}
	entries, err := os.ReadDir(authDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("auth dir after mint = %v, %v; want only the keyring", entries, err)
	}

	s, err := k.Sealer(PurposeCredentials)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := k.Sealer(PurposeCredentials); again != s {
		t.Fatal("Sealer is not cached per purpose")
	}
	plain := []byte("smoke-secret")
	aad := []byte("smoke/aad")
	sealed, err := s.Seal(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	if sealed[0] != sealedVersion || bytes.Contains(sealed, plain) {
		t.Fatalf("sealed form is not the v2 binary layout")
	}
	env, err := s.SealEnvelope(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}

	// A second independent handle behaves like another process: it loads the
	// published keyring and opens what the first sealed.
	other, err := OpenWithProtector(authDir, smokeProtector())
	if err != nil {
		t.Fatalf("second handle: %v", err)
	}
	if other.KeyID() != k.KeyID() {
		t.Fatalf("second handle key id %q != %q", other.KeyID(), k.KeyID())
	}
	os2, err := other.Sealer(PurposeCredentials)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os2.Open(sealed, aad); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Open = %q, %v", got, err)
	}
	var decoded Envelope
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if got, err := os2.OpenEnvelope(decoded, aad); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("OpenEnvelope = %q, %v", got, err)
	}

	l1, err := k.Sealer(PurposeBridgeLookup)
	if err != nil {
		t.Fatal(err)
	}
	l2, err := other.Sealer(PurposeBridgeLookup)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(l1.LookupMAC([]byte("code")), l2.LookupMAC([]byte("code"))) {
		t.Fatal("LookupMAC differs between handles on one keyring")
	}
}

func TestKeyringSmokeSaltOnlyWithoutIdentity(t *testing.T) {
	resetWarningForTest()
	t.Cleanup(resetWarningForTest)
	defer SetWarningWriter(&bytes.Buffer{})()
	authDir, _ := fixtureDirs(t)
	k, _ := OpenWithProtector(authDir, MachineProtector(ProtectorMachineID, func() string { return "" }))
	if err := k.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if k.Protector() != ProtectorSaltOnly || !k.Degraded() || k.Warning() == "" {
		t.Fatalf("protector = %q degraded = %v warning = %q", k.Protector(), k.Degraded(), k.Warning())
	}
	// A salt-only keyring keeps opening once an identity appears.
	reopened, err := OpenWithProtector(authDir, smokeProtector())
	if err != nil || reopened.KeyID() != k.KeyID() || !reopened.Degraded() {
		t.Fatalf("reopen salt-only = %v (key %q, degraded %v)", err, reopened.KeyID(), reopened.Degraded())
	}
}

func TestKeyringSmokeEnsureRefusesBesideSealedStore(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	writeFile(t, filepath.Join(authDir, "credentials.json"), `{"schema_version":2,"envelope":{}}`)
	k, _ := OpenWithProtector(authDir, smokeProtector())
	err := k.Ensure()
	if !errors.Is(err, ErrMintRefused) {
		t.Fatalf("Ensure beside sealed credentials = %v, want ErrMintRefused", err)
	}
	if rec := RecoveryError(string(StoreBridge), err); !errors.Is(rec, ErrMintRefused) {
		t.Fatalf("RecoveryError lost the sentinel: %v", rec)
	}
	if _, err := os.Lstat(filepath.Join(authDir, KeyringName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused Ensure created a keyring: %v", err)
	}
	if err := k.EnsureFor(StoreCredentials); err != nil {
		t.Fatalf("EnsureFor(caller) = %v", err)
	}
}
