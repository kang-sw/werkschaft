package wssecret

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestResetPathsListKeyringAndEveryGeneration(t *testing.T) {
	daemonDir := filepath.Join(t.TempDir(), "dashboard")
	authDir := filepath.Join(daemonDir, "auth")
	want := []string{
		filepath.Join(authDir, "secret-keyring.json"),
		filepath.Join(authDir, "credentials.json"),
		filepath.Join(authDir, "credentials.json.retiring"),
		filepath.Join(authDir, "credentials.json.staged"),
		filepath.Join(daemonDir, "remote-bridge.sqlite"),
		filepath.Join(daemonDir, "remote-bridge.sqlite-wal"),
		filepath.Join(daemonDir, "remote-bridge.sqlite-shm"),
		filepath.Join(authDir, "http-auth.json"),
		filepath.Join(authDir, "http-auth.json.staged"),
	}
	if got := ResetPaths(authDir); !reflect.DeepEqual(got, want) {
		t.Fatalf("ResetPaths = %q, want %q", got, want)
	}
	if got := ResetPaths(authDir + string(filepath.Separator)); !reflect.DeepEqual(got, want) {
		t.Fatalf("ResetPaths(trailing separator) = %q, want %q", got, want)
	}
	if KeyringName != "secret-keyring.json" {
		t.Fatalf("KeyringName = %q", KeyringName)
	}
}

func TestRegistryRowsAreWellFormed(t *testing.T) {
	seen := map[Store]bool{}
	files := map[string]bool{KeyringName: true}
	for _, row := range sealedStores {
		if row.store == "" || seen[row.store] {
			t.Fatalf("store %q empty or repeated", row.store)
		}
		seen[row.store] = true
		if row.probe == nil || len(row.files) == 0 || row.sealedFrom == 0 {
			t.Fatalf("store %q: incomplete row", row.store)
		}
		for _, rel := range row.files {
			clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
			if clean != rel || filepath.IsAbs(rel) || strings.HasPrefix(rel, "../") || strings.Contains(rel, `\`) {
				t.Fatalf("store %q: file %q is not a clean daemon-relative slash path", row.store, rel)
			}
			if files[rel] {
				t.Fatalf("file %q registered twice", rel)
			}
			files[rel] = true
		}
	}
	for _, s := range []Store{StoreCredentials, StoreBridge, StoreHTTPAuth} {
		if !seen[s] {
			t.Fatalf("store %q missing from the registry", s)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSealedCredentialMarkers(t *testing.T) {
	const secret = "sk-or-v1-do-not-print"
	for _, tc := range []struct {
		name, file, content string
		reason              string // "" = unsealed
	}{
		{"blank", "credentials.json", " \n", ""},
		{"empty object", "credentials.json", "{}", ""},
		{"v1", "credentials.json", `{"providers":{"openrouter":{"api_key":"` + secret + `"}},"schema_version":1}`, ""},
		{"v1 map order with nested marker", "credentials.json", `{"extensions":{"schema_version":9,"x":[{"schema_version":9}]},"providers":{},"schema_version":1}`, ""},
		{"negative", "credentials.json", `{"schema_version":-3}`, ""},
		{"v2 envelope first", "credentials.json", `{"envelope":{"alg":"A256GCM","ciphertext":"` + secret + `"},"schema_version":2}`, "schema_version 2"},
		{"v2 staged", "credentials.json.staged", `{"schema_version":2,"envelope":{}}`, "schema_version 2"},
		{"v2 retiring", "credentials.json.retiring", `{"schema_version":2,"envelope":{}}`, "schema_version 2"},
		{"newer", "credentials.json", `{"schema_version":3}`, "schema_version 3"},
		{"duplicate keeps last", "credentials.json", `{"schema_version":1,"schema_version":2}`, "schema_version 2"},
		{"torn", "credentials.json.staged", `{"providers":{"openrouter":{"api_key":"` + secret, "invalid JSON; treated as sealed"},
		{"garbage", "credentials.json", secret, "not a JSON object; treated as sealed"},
		{"array", "credentials.json", `[{"schema_version":1}]`, "not a JSON object; treated as sealed"},
		{"string version", "credentials.json", `{"schema_version":"2"}`, "schema_version is not an integer; treated as sealed"},
		{"fractional version", "credentials.json", `{"schema_version":2.5}`, "schema_version is not an integer; treated as sealed"},
		{"trailing data", "credentials.json", `{"schema_version":1} {"schema_version":2}`, "trailing data after JSON object; treated as sealed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authDir, _ := fixtureDirs(t)
			path := filepath.Join(authDir, tc.file)
			writeFile(t, path, tc.content)
			err := checkSealedStores(authDir, "")
			if tc.reason == "" {
				if err != nil {
					t.Fatalf("checkSealedStores = %v, want nil", err)
				}
				return
			}
			sealed := mustSealedAt(t, authDir, path, tc.reason)
			if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "A256GCM") {
				t.Fatalf("diagnostic quotes file content: %q", err)
			}
			if got := sealed.stores(); !reflect.DeepEqual(got, []Store{StoreCredentials}) {
				t.Fatalf("stores = %v", got)
			}
			if err := checkSealedStores(authDir, StoreCredentials); err != nil {
				t.Fatalf("caller exclusion: %v", err)
			}
		})
	}
}

// The HTTP auth store is sealed from schema_version 1, in either generation,
// and judges itself: its own exclusion clears only its findings.
func TestSealedHTTPAuthMarkers(t *testing.T) {
	for _, tc := range []struct {
		name, file, content string
		reason              string // "" = unsealed
	}{
		{"blank", "http-auth.json", "\n", ""},
		{"no version", "http-auth.json", `{"slots":[]}`, ""},
		{"v1", "http-auth.json", `{"schema_version":1,"envelope":{}}`, "schema_version 1"},
		{"v1 staged", "http-auth.json.staged", `{"schema_version":1,"envelope":{}}`, "schema_version 1"},
		{"newer", "http-auth.json", `{"schema_version":4}`, "schema_version 4"},
		{"torn", "http-auth.json.staged", `{"schema_version":1,"envelope":{"ciphertext":"`, "invalid JSON; treated as sealed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authDir, _ := fixtureDirs(t)
			path := filepath.Join(authDir, tc.file)
			writeFile(t, path, tc.content)
			if tc.reason == "" {
				mustNotSealed(t, authDir)
				return
			}
			sealed := mustSealedAt(t, authDir, path, tc.reason)
			if got := sealed.stores(); !reflect.DeepEqual(got, []Store{StoreHTTPAuth}) {
				t.Fatalf("stores = %v", got)
			}
			if err := checkSealedStores(authDir, StoreHTTPAuth); err != nil {
				t.Fatalf("caller exclusion: %v", err)
			}
			if err := checkSealedStores(authDir, StoreCredentials); err == nil {
				t.Fatal("credentials mint ignored a sealed HTTP auth store")
			}
		})
	}
}

// A sealed HTTP auth file alone blocks minting a keyring for any other store.
func TestSealedHTTPAuthBlocksSiblingMint(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	writeFile(t, filepath.Join(authDir, "http-auth.json"), `{"schema_version":1,"envelope":{}}`)
	k, err := OpenWithProtector(authDir, smokeProtector())
	if !errors.Is(err, ErrAbsent) {
		t.Fatalf("open = %v, want ErrAbsent", err)
	}
	mustKind(t, "EnsureFor(credentials)", k.EnsureFor(StoreCredentials), ErrMintRefused)
	if _, err := os.Stat(filepath.Join(authDir, KeyringName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("keyring minted despite a sealed HTTP auth store: %v", err)
	}
}

func TestSealedCredentialDirectoryFailsClosed(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	path := filepath.Join(authDir, "credentials.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	mustSealedAt(t, authDir, path, "not a regular file; treated as sealed")
}

// Every sibling is probed, each caller excludes only itself, and the zero
// Store excludes none.
func TestSealedStoresExcludeOnlyTheCaller(t *testing.T) {
	authDir, daemonDir := fixtureDirs(t)
	creds := filepath.Join(authDir, "credentials.json")
	db := bridgePath(daemonDir)
	writeFile(t, creds, `{"schema_version":2,"envelope":{}}`)
	runClean(t, db, "CREATE TABLE t(v BLOB)", "PRAGMA user_version=2")

	sealed := mustSealedAt(t, authDir, creds, "schema_version 2")
	if !strings.Contains(sealed.Error(), db+" (user_version 2)") {
		t.Fatalf("diagnostic %q omits the bridge", sealed)
	}
	if got := sealed.stores(); !reflect.DeepEqual(got, []Store{StoreCredentials, StoreBridge}) {
		t.Fatalf("stores = %v", got)
	}
	for exclude, want := range map[Store][]Store{
		StoreCredentials: {StoreBridge},
		StoreBridge:      {StoreCredentials},
		"unregistered":   {StoreCredentials, StoreBridge},
	} {
		var got *sealedStoreError
		if !errors.As(checkSealedStores(authDir, exclude), &got) || !reflect.DeepEqual(got.stores(), want) {
			t.Fatalf("exclude %q: stores = %v, want %v", exclude, got, want)
		}
	}
}

// With nothing on disk the probe finds nothing and creates nothing.
func TestSealedProbeOfEmptyDirsTouchesNothing(t *testing.T) {
	authDir, daemonDir := fixtureDirs(t)
	mustNotSealed(t, authDir)
	mustNotSealed(t, filepath.Join(t.TempDir(), "missing", "auth"))
	var names []string
	err := filepath.WalkDir(daemonDir, func(path string, _ fs.DirEntry, err error) error {
		names = append(names, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	if want := []string{daemonDir, authDir}; !reflect.DeepEqual(names, want) {
		t.Fatalf("probe created files: %q", names)
	}
}

func TestSealedStoreErrorUnwrapsIOCauses(t *testing.T) {
	err := error(&sealedStoreError{findings: []markerFinding{
		{store: StoreCredentials, path: "a", reason: "unreadable", err: &fs.PathError{Op: "open", Path: "a", Err: fs.ErrPermission}},
		{store: StoreBridge, path: "b", reason: "user_version 2"},
	}})
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("errors.Is(ErrPermission) = false for %v", err)
	}
	want := "wssecret: keyring missing while sealed stores exist: a (unreadable: open a: permission denied); b (user_version 2)"
	if err.Error() != want {
		t.Fatalf("Error() = %q, want %q", err, want)
	}
}
