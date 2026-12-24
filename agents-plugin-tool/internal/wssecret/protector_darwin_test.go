//go:build darwin

package wssecret

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func ioregPlist(body string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><array><dict>` + body + `</dict></array></plist>`)
}

func TestIOPlatformUUIDParse(t *testing.T) {
	const upper = "6F1C2A3B-4D5E-4F60-8A9B-0C1D2E3F4A5B"
	for _, tc := range []struct {
		name, plist, want string
	}{
		{"canonical lowercase", string(ioregPlist(`<key>IOPlatformSerialNumber</key><string>C02X</string><key>IOPlatformUUID</key><string>` + upper + `</string>`)), strings.ToLower(upper)},
		{"after nested dict", string(ioregPlist(`<key>IOServiceBusyState</key><dict><key>x</key><integer>0</integer></dict><key>IOPlatformUUID</key><string>` + strings.ToLower(upper) + `</string>`)), strings.ToLower(upper)},
		{"missing key", string(ioregPlist(`<key>IOPlatformSerialNumber</key><string>` + upper + `</string>`)), ""},
		{"non-string value", string(ioregPlist(`<key>IOPlatformUUID</key><data>AAAA</data>`)), ""},
		{"malformed uuid", string(ioregPlist(`<key>IOPlatformUUID</key><string>not-a-uuid</string>`)), ""},
		{"all zero", string(ioregPlist(`<key>IOPlatformUUID</key><string>00000000-0000-0000-0000-000000000000</string>`)), ""},
		{"truncated", string(ioregPlist(`<key>IOPlatformUUID</key><string>` + upper))[:120], ""},
		{"empty", "", ""},
		{"not xml", "IOPlatformUUID = " + upper, ""},
	} {
		if got := parseIOPlatformUUID([]byte(tc.plist)); got != tc.want {
			t.Fatalf("%s: parseIOPlatformUUID = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The real ioreg identity drives SystemProtector: a keyring minted under it
// records the IOPlatformUUID scheme, reopens in another handle, stores no
// UUID, and refuses a different UUID without re-minting.
func TestIOPlatformRealIoregRoundTrip(t *testing.T) {
	out, err := exec.Command("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice", "-a").Output()
	if err != nil {
		t.Fatalf("ioreg: %v", err)
	}
	id := parseIOPlatformUUID(out)
	if parsed, err := uuid.Parse(id); err != nil || parsed == uuid.Nil || id != strings.ToLower(id) {
		t.Fatalf("ioreg IOPlatformUUID = %q, %v", id, err)
	}
	if got := systemIdentity(); got != id {
		t.Fatalf("systemIdentity = %q, want %q", got, id)
	}
	if SystemProtector() != SystemProtector() {
		t.Fatal("SystemProtector is not a single process-wide value")
	}

	k, authDir := mintedKeyring(t, SystemProtector())
	if k.Protector() != ProtectorIOPlatformUUID || k.Degraded() || k.Warning() != "" {
		t.Fatalf("protector = %q degraded %v", k.Protector(), k.Degraded())
	}
	path := filepath.Join(authDir, KeyringName)
	if f := leakedForm(string(mustRead(t, path)), []byte(id), []byte(strings.ToUpper(id)), []byte(strings.ReplaceAll(id, "-", ""))); f != "" {
		t.Fatalf("keyring file carries the hardware UUID (%q)", f)
	}
	sealed, err := mustSealer(t, k, PurposeCredentials).Seal([]byte("ioreg"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for label, p := range map[string]Protector{
		"system":   SystemProtector(),
		"injected": fixedProtector(ProtectorIOPlatformUUID, id),
	} {
		h, err := OpenWithProtector(authDir, p)
		if err != nil || h.KeyID() != k.KeyID() {
			t.Fatalf("%s reopen = %v", label, err)
		}
		if got, err := mustSealer(t, h, PurposeCredentials).Open(sealed, nil); err != nil || string(got) != "ioreg" {
			t.Fatalf("%s Open = %q, %v", label, got, err)
		}
	}

	before := mustRead(t, path)
	other := fixtureUUIDOther
	if other == id {
		other = fixtureUUID
	}
	h, err := OpenWithProtector(authDir, fixedProtector(ProtectorIOPlatformUUID, other))
	mustKind(t, "other UUID", err, ErrKeyringUnreadable)
	assertSafeDiag(t, "other UUID", err, []byte(id), []byte(other))
	if err := h.Ensure(); !errors.Is(err, ErrKeyringUnreadable) || string(mustRead(t, path)) != string(before) {
		t.Fatalf("Ensure under another UUID = %v, or rewrote the keyring", err)
	}
}
