//go:build windows

package wsdashboard

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileAllAccess is FILE_ALL_ACCESS (SDDL "FA"); x/sys/windows has no name for it.
const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF

// assertOwnerOnlyProtectedDACL checks the DACL structurally rather than via
// SDDL text equality so built-in administrator aliases ("LA") and
// SetNamedSecurityInfo auto-inherited flags ("PAI") do not cause false fails.
func assertOwnerOnlyProtectedDACL(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.KeepAlive(sd)
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("%s DACL inherits from its parent: control %#x, DACL %s", path, control, sd.String())
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("%s has no DACL: %v (%s)", path, err, sd.String())
	}
	if dacl.AceCount != 1 {
		t.Fatalf("%s DACL has %d entries, want only the current user: %s", path, dacl.AceCount, sd.String())
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	owner := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !owner.Equals(user.User.Sid) || ace.Mask != fileAllAccess {
		t.Fatalf("%s DACL = %s, want one allow entry with full access for %s", path, sd.String(), user.User.Sid)
	}
}

func applyPermissiveDACL(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sddl := "D:(A;;FA;;;" + user.User.Sid.String() + ")(A;;FR;;;WD)"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatalf("SecurityDescriptorFromString(%q): %v", sddl, err)
	}
	defer runtime.KeepAlive(sd)
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("extract DACL from %q: %v", sddl, err)
	}
	err = windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	)
	if err != nil {
		t.Fatalf("SetNamedSecurityInfo(%s): %v", path, err)
	}
}

func assertNotOwnerOnlyProtectedDACL(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.KeepAlive(sd)
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("%s has no DACL: %v (%s)", path, err, sd.String())
	}
	if control&windows.SE_DACL_PROTECTED != 0 && dacl.AceCount == 1 {
		t.Fatalf("%s unexpectedly already has a protected single-ACE DACL: %s", path, sd.String())
	}
}

func TestWriteEndpointWindowsAppliesOwnerOnlyProtectedDACL(t *testing.T) {
	ep := Endpoint{
		SchemaVersion: endpointSchemaVersion,
		Port:          43210,
		PID:           1234,
		Version:       "0.56.2-test",
		Token:         "shutdown-secret-token",
		StartedAt:     "2026-12-24T00:00:00Z",
	}

	t.Run("new_file", func(t *testing.T) {
		dir := t.TempDir()
		if err := writeEndpoint(dir, ep); err != nil {
			t.Fatalf("writeEndpoint: %v", err)
		}
		got, err := ReadEndpoint(dir)
		if err != nil {
			t.Fatalf("ReadEndpoint: %v", err)
		}
		if got != ep {
			t.Fatalf("ReadEndpoint = %+v, want %+v", got, ep)
		}
		assertOwnerOnlyProtectedDACL(t, filepath.Join(dir, endpointFileName))
	})

	t.Run("overwrites_permissive_target", func(t *testing.T) {
		dir := t.TempDir()
		endpointPath := filepath.Join(dir, endpointFileName)
		if err := os.WriteFile(endpointPath, []byte(`{"token":"old"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		applyPermissiveDACL(t, endpointPath)
		assertNotOwnerOnlyProtectedDACL(t, endpointPath)

		if err := writeEndpoint(dir, ep); err != nil {
			t.Fatalf("writeEndpoint overwrite: %v", err)
		}
		got, err := ReadEndpoint(dir)
		if err != nil {
			t.Fatalf("ReadEndpoint: %v", err)
		}
		if got != ep {
			t.Fatalf("ReadEndpoint = %+v, want %+v", got, ep)
		}
		assertOwnerOnlyProtectedDACL(t, endpointPath)
	})
}

func TestPersistedSecretWindowsMintAppliesOwnerOnlyProtectedDACL(t *testing.T) {
	d := authFixture(t)
	for _, name := range []string{LANTokenFileName, localhostSecretFile} {
		secret, minted, err := d.persistedSecret(name)
		if err != nil || !minted || secret == "" {
			t.Fatalf("persistedSecret(%s) = (%q, %v, %v), want non-empty minted secret", name, secret, minted, err)
		}
		assertOwnerOnlyProtectedDACL(t, filepath.Join(d.dir, name))
	}
}

func TestPreExistingSecretFilesWindowsTightenedOnLoad(t *testing.T) {
	t.Run("persistedSecret_tightens_localhost_and_lan", func(t *testing.T) {
		d := authFixture(t)
		cases := []struct {
			name   string
			secret string
		}{
			{name: localhostSecretFile, secret: "legacy-localhost-secret-value"},
			{name: LANTokenFileName, secret: "legacy-lan-token-value"},
		}
		for _, tc := range cases {
			path := filepath.Join(d.dir, tc.name)
			wantRaw := tc.secret + "\n"
			if err := os.WriteFile(path, []byte(wantRaw), 0o600); err != nil {
				t.Fatal(err)
			}
			applyPermissiveDACL(t, path)
			assertNotOwnerOnlyProtectedDACL(t, path)

			got, minted, err := d.persistedSecret(tc.name)
			if err != nil || minted || got != tc.secret {
				t.Fatalf("persistedSecret(%s) = (%q, %v, %v), want (%q, false, nil)", tc.name, got, minted, err, tc.secret)
			}
			onDisk, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(onDisk) != wantRaw {
				t.Fatalf("%s on-disk bytes = %q, want %q", tc.name, string(onDisk), wantRaw)
			}
			assertOwnerOnlyProtectedDACL(t, path)
		}
	})

	t.Run("loopback_readSecret_tightens_lan_token", func(t *testing.T) {
		d := authFixture(t)
		d.lan = false
		const secret = "loopback-legacy-lan-token"
		wantRaw := secret + "\n"
		path := filepath.Join(d.dir, LANTokenFileName)
		if err := os.WriteFile(path, []byte(wantRaw), 0o600); err != nil {
			t.Fatal(err)
		}
		applyPermissiveDACL(t, path)
		assertNotOwnerOnlyProtectedDACL(t, path)

		got, err := d.readSecret(LANTokenFileName)
		if err != nil || got != secret {
			t.Fatalf("readSecret(%s) = (%q, %v), want (%q, nil)", LANTokenFileName, got, err, secret)
		}
		onDisk, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(onDisk) != wantRaw {
			t.Fatalf("%s on-disk bytes = %q, want %q", LANTokenFileName, string(onDisk), wantRaw)
		}
		assertOwnerOnlyProtectedDACL(t, path)
	})

	t.Run("plain_inherited_file_tightened_on_load", func(t *testing.T) {
		d := authFixture(t)
		const secret = "plain-inherited-localhost-secret"
		wantRaw := secret + "\n"
		path := filepath.Join(d.dir, localhostSecretFile)
		if err := os.WriteFile(path, []byte(wantRaw), 0o600); err != nil {
			t.Fatal(err)
		}
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		control, _, err := sd.Control()
		runtime.KeepAlive(sd)
		if err != nil {
			t.Fatal(err)
		}
		if control&windows.SE_DACL_PROTECTED != 0 {
			t.Fatalf("%s unexpectedly started with SE_DACL_PROTECTED set: control %#x", path, control)
		}

		got, minted, err := d.persistedSecret(localhostSecretFile)
		if err != nil || minted || got != secret {
			t.Fatalf("persistedSecret(%s) = (%q, %v, %v), want (%q, false, nil)", localhostSecretFile, got, minted, err, secret)
		}
		onDisk, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if strings.TrimSpace(string(onDisk)) != secret || string(onDisk) != wantRaw {
			t.Fatalf("%s on-disk bytes = %q, want %q", localhostSecretFile, string(onDisk), wantRaw)
		}
		assertOwnerOnlyProtectedDACL(t, path)
	})
}
