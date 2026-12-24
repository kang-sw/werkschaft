//go:build windows

package wssecret

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileAllAccess is FILE_ALL_ACCESS (SDDL "FA").
const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF

// assertOwnerOnlyProtectedDACL checks path carries a protected DACL with one
// full-access ACE for the current user.
func assertOwnerOnlyProtectedDACL(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("%s DACL inherits: %s", path, sd.String())
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 {
		t.Fatalf("%s DACL = %v, %v (%s)", path, dacl, err, sd.String())
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != fileAllAccess {
		t.Fatalf("%s ACE type %d mask %#x (%s)", path, ace.Header.AceType, ace.Mask, sd.String())
	}
	if !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
		t.Fatalf("%s ACE is not the current user: %s", path, sd.String())
	}
}

// DPAPI round-trips under the current user and binds the entropy (salt).
func TestDPAPIRoundTripBindsEntropy(t *testing.T) {
	secret := bytes.Repeat([]byte{0x5a}, keySize)
	entropy := bytes.Repeat([]byte{0x11}, saltSize)
	blob, err := dpapiCall(true, secret, entropy)
	if err != nil {
		t.Fatal(err)
	}
	if len(blob) == 0 || bytes.Contains(blob, secret) {
		t.Fatal("DPAPI blob is empty or carries the plaintext")
	}
	if got, err := dpapiCall(false, blob, entropy); err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("unprotect = %x, %v", got, err)
	}
	other := bytes.Repeat([]byte{0x22}, saltSize)
	for label, e := range map[string][]byte{"other entropy": other, "no entropy": nil} {
		if _, err := dpapiCall(false, blob, e); err == nil {
			t.Fatalf("unprotect with %s succeeded", label)
		}
	}
	tampered := append([]byte(nil), blob...)
	tampered[len(tampered)-1] ^= 1
	if _, err := dpapiCall(false, tampered, entropy); err == nil {
		t.Fatal("unprotect of a tampered blob succeeded")
	}
}

// The DPAPI protector handles only its own scheme and rejects malformed input.
func TestDPAPIProtectorRefusesForeignInput(t *testing.T) {
	p := dpapiProtector{}
	if scheme, err := p.scheme(); err != nil || scheme != ProtectorDPAPI {
		t.Fatalf("scheme = %q, %v", scheme, err)
	}
	if _, _, err := p.wrap(ProtectorMachineID, make([]byte, keySize), make([]byte, saltSize), nil); !errors.Is(err, errForeignProtector) {
		t.Fatalf("wrap foreign = %v", err)
	}
	if _, err := p.unwrap(ProtectorSaltOnly, nil, nil, []byte{1}, nil); !errors.Is(err, errForeignProtector) {
		t.Fatalf("unwrap foreign = %v", err)
	}
	if _, err := p.unwrap(ProtectorDPAPI, nil, []byte{1}, []byte{1}, nil); !errors.Is(err, errUnwrapFailed) {
		t.Fatalf("unwrap with nonce = %v", err)
	}
	if _, err := p.unwrap(ProtectorDPAPI, nil, nil, nil, nil); !errors.Is(err, errUnwrapFailed) {
		t.Fatalf("unwrap empty = %v", err)
	}
	short, err := dpapiCall(true, []byte("short"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.unwrap(ProtectorDPAPI, nil, nil, short, nil); !errors.Is(err, errUnwrapFailed) {
		t.Fatalf("unwrap of a non-key blob = %v", err)
	}
}

// SystemProtector mints a DPAPI keyring with an owner-only protected DACL and
// no nonce; it reopens, and a changed salt or a foreign protector refuses
// without re-minting.
func TestDPAPIKeyringOwnerOnlyAndBound(t *testing.T) {
	k, authDir := mintedKeyring(t, SystemProtector())
	if k.Protector() != ProtectorDPAPI || k.Degraded() {
		t.Fatalf("protector = %q degraded %v", k.Protector(), k.Degraded())
	}
	path := filepath.Join(authDir, KeyringName)
	assertOwnerOnlyProtectedDACL(t, path)
	raw := mustRead(t, path)
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatal(err)
	}
	if _, ok := members["nonce"]; ok {
		t.Fatalf("DPAPI keyring records a nonce: %s", raw)
	}
	if f := leakedForm(string(raw), k.loaded().dek); f != "" {
		t.Fatalf("keyring carries the master key (%q)", f)
	}
	sealed, err := mustSealer(t, k, PurposeCredentials).Seal([]byte("dpapi"), nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := OpenWithProtector(authDir, SystemProtector())
	if err != nil || h.KeyID() != k.KeyID() {
		t.Fatalf("reopen = %v", err)
	}
	if got, err := mustSealer(t, h, PurposeCredentials).Open(sealed, nil); err != nil || string(got) != "dpapi" {
		t.Fatalf("reopened Open = %q, %v", got, err)
	}

	_, err = OpenWithProtector(authDir, smokeProtector())
	if !errors.Is(err, ErrKeyringUnreadable) || !errors.Is(err, errForeignProtector) {
		t.Fatalf("machine-id protector on DPAPI keyring = %v", err)
	}
	var rec keyringFile
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Salt[0] ^= 1
	tampered, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(tampered))
	bad, err := OpenWithProtector(authDir, SystemProtector())
	mustKind(t, "changed salt", err, ErrKeyringUnreadable)
	if err := bad.Ensure(); !errors.Is(err, ErrKeyringUnreadable) || !bytes.Equal(mustRead(t, path), tampered) {
		t.Fatalf("Ensure on unreadable DPAPI keyring = %v, or rewrote it", err)
	}
}
