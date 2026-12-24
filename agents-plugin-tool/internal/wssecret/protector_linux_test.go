//go:build linux

package wssecret

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMachineIDParse(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct{ name, in, want string }{
		{"valid", id, id},
		{"trailing newline", id + "\n", id},
		{"surrounding whitespace", " \t" + id + "\r\n", id},
		{"uppercase", strings.ToUpper(id) + "\n", id},
		{"all zero", strings.Repeat("0", 32) + "\n", ""},
		{"short", id[:31], ""},
		{"long", id + "0", ""},
		{"non-hex", "g" + id[1:], ""},
		{"uuid dashes", "01234567-89ab-cdef-0123-456789abcdef", ""},
		{"inner space", id[:16] + " " + id[16:31], ""},
		{"empty", "", ""},
		{"uninitialized", "uninitialized\n", ""},
	} {
		if got := parseMachineID([]byte(tc.in)); got != tc.want {
			t.Fatalf("%s: parseMachineID(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

// readMachineID takes the first valid file in order, skipping missing,
// invalid, and non-regular entries.
func TestMachineIDReadFallbackOrder(t *testing.T) {
	const first, second = "11111111111111111111111111111111", "22222222222222222222222222222222"
	dir := t.TempDir()
	etc, dbus := filepath.Join(dir, "etc-machine-id"), filepath.Join(dir, "dbus-machine-id")
	paths := []string{etc, dbus}
	write := func(path, content string) {
		t.Helper()
		_ = os.RemoveAll(path)
		writeFile(t, path, content)
	}
	if got := readMachineID(paths); got != "" {
		t.Fatalf("both missing = %q", got)
	}
	write(dbus, second+"\n")
	if got := readMachineID(paths); got != second {
		t.Fatalf("etc missing = %q, want dbus copy", got)
	}
	write(etc, strings.Repeat("0", 32)+"\n")
	if got := readMachineID(paths); got != second {
		t.Fatalf("etc all-zero = %q, want dbus copy", got)
	}
	write(etc, "garbage")
	if got := readMachineID(paths); got != second {
		t.Fatalf("etc malformed = %q, want dbus copy", got)
	}
	_ = os.Remove(etc)
	if err := os.Mkdir(etc, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := readMachineID(paths); got != second {
		t.Fatalf("etc directory = %q, want dbus copy", got)
	}
	write(etc, first)
	if got := readMachineID(paths); got != first {
		t.Fatalf("both valid = %q, want etc", got)
	}
	if len(machineIDPaths) != 2 || machineIDPaths[0] != "/etc/machine-id" || machineIDPaths[1] != "/var/lib/dbus/machine-id" {
		t.Fatalf("machineIDPaths = %q", machineIDPaths)
	}
}

// A machine-id protector over fixture files mints salt-only when no valid
// file exists, records the machine-id scheme when one does, and refuses
// without re-minting once that identity disappears.
func TestMachineIDFixtureFallsBackToSaltOnly(t *testing.T) {
	resetWarningForTest()
	t.Cleanup(resetWarningForTest)
	var log lockedBuf
	defer SetWarningWriter(&log)()
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "etc"), filepath.Join(dir, "dbus")}
	p := MachineProtector(ProtectorMachineID, func() string { return readMachineID(paths) })

	writeFile(t, paths[0], strings.Repeat("0", 32))
	salted, _ := mintedKeyring(t, p)
	if salted.Protector() != ProtectorSaltOnly || !salted.Degraded() {
		t.Fatalf("no valid machine-id minted %q", salted.Protector())
	}

	writeFile(t, paths[1], "abcdefabcdefabcdefabcdefabcdefab\n")
	k, authDir := mintedKeyring(t, p)
	if k.Protector() != ProtectorMachineID || k.Degraded() {
		t.Fatalf("dbus machine-id minted %q", k.Protector())
	}
	keyring := filepath.Join(authDir, KeyringName)
	before := mustRead(t, keyring)
	if err := os.Remove(paths[1]); err != nil {
		t.Fatal(err)
	}
	h, err := OpenWithProtector(authDir, p)
	mustKind(t, "identity gone", err, ErrKeyringUnreadable)
	if !errors.Is(err, ErrIdentityUnavailable) {
		t.Fatalf("identity gone = %v, want ErrIdentityUnavailable cause", err)
	}
	if err := h.Ensure(); !errors.Is(err, ErrKeyringUnreadable) || string(mustRead(t, keyring)) != string(before) {
		t.Fatalf("Ensure without identity = %v, or rewrote the keyring", err)
	}
}

// SystemProtector reads the real machine-id paths once and records the
// machine-id scheme exactly when one of them is valid.
func TestMachineIDSystemProtectorScheme(t *testing.T) {
	want := ProtectorSaltOnly
	if readMachineID(machineIDPaths) != "" {
		want = ProtectorMachineID
	}
	if got := systemIdentity(); got != readMachineID(machineIDPaths) {
		t.Fatal("systemIdentity disagrees with the machine-id files")
	}
	scheme, err := SystemProtector().scheme()
	if err != nil || scheme != want {
		t.Fatalf("SystemProtector scheme = %q, %v; want %q", scheme, err, want)
	}
}
