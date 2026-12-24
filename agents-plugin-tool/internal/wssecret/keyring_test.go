package wssecret

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// dirEntries lists dir's entry names, sorted.
func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// snapshotTree maps every regular file under root to its bytes.
func snapshotTree(t *testing.T, root string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		out[path] = raw
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// A missing keyring reads as absent through every accessor and creates no
// file or directory; the absent handle later picks up another handle's mint.
func TestKeyringAbsentReadsCreateNothing(t *testing.T) {
	_, daemonDir := fixtureDirs(t)
	authDir := filepath.Join(daemonDir, "missing", "auth")
	for label, open := range map[string]func() (*Keyring, error){
		"injected": func() (*Keyring, error) { return OpenWithProtector(authDir, smokeProtector()) },
		"cached":   func() (*Keyring, error) { return Open(authDir) },
	} {
		k, err := open()
		mustKind(t, label, err, ErrAbsent)
		if k == nil || k.Path() != filepath.Join(authDir, KeyringName) {
			t.Fatalf("%s: handle %v", label, k)
		}
		if k.KeyID() != "" || k.Protector() != "" || k.Degraded() || k.Warning() != "" {
			t.Fatalf("%s: absent handle reports key %q protector %q", label, k.KeyID(), k.Protector())
		}
		for purpose := range purposes {
			_, err := k.Sealer(purpose)
			mustKind(t, label+" Sealer "+purpose, err, ErrAbsent)
		}
	}
	Forget(authDir)
	if got := dirEntries(t, daemonDir); !reflect.DeepEqual(got, []string{"auth"}) {
		t.Fatalf("absent reads created %q", got)
	}

	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenWithProtector(authDir, smokeProtector())
	mustKind(t, "reader", err, ErrAbsent)
	minter, _ := OpenWithProtector(authDir, smokeProtector())
	if err := minter.Ensure(); err != nil {
		t.Fatal(err)
	}
	s, err := reader.Sealer(PurposeCredentials)
	if err != nil || s.KeyID() != minter.KeyID() || reader.KeyID() != minter.KeyID() {
		t.Fatalf("absent handle after mint: %v (key %q, want %q)", err, reader.KeyID(), minter.KeyID())
	}
}

// Open caches one handle per cleaned directory: later Opens reuse it without
// re-reading the file until Forget drops it.
func TestKeyringOpenCachesSingleRoot(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	resetWarningForTest()
	t.Cleanup(resetWarningForTest)
	var log lockedBuf
	defer SetWarningWriter(&log)()
	Forget(authDir)
	t.Cleanup(func() { Forget(authDir) })
	// A salt-only keyring opens under SystemProtector without reading host
	// identity on any platform.
	seed, _ := OpenWithProtector(authDir, SaltOnlyProtector())
	if err := seed.Ensure(); err != nil {
		t.Fatal(err)
	}

	const workers = 8
	start := make(chan struct{})
	handles := make([]*Keyring, workers)
	errs := make([]error, workers)
	variants := []string{authDir, authDir + string(filepath.Separator), filepath.Join(authDir, "x", "..")}
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			handles[i], errs[i] = Open(variants[i%len(variants)])
		}()
	}
	close(start)
	wg.Wait()
	k := handles[0]
	for i := range workers {
		if errs[i] != nil || handles[i] != k {
			t.Fatalf("Open %d: err %v, shared handle %v", i, errs[i], handles[i] == k)
		}
	}
	if k.KeyID() != seed.KeyID() {
		t.Fatalf("cached key %q, want %q", k.KeyID(), seed.KeyID())
	}
	s := mustSealer(t, k, PurposeCredentials)

	path := filepath.Join(authDir, KeyringName)
	writeFile(t, path, "{not a keyring")
	again, err := Open(authDir)
	if err != nil || again != k || again.KeyID() != seed.KeyID() || mustSealer(t, again, PurposeCredentials) != s {
		t.Fatalf("cached Open re-read the file: %v (same handle %v)", err, again == k)
	}
	otherDir := t.TempDir()
	t.Cleanup(func() { Forget(otherDir) })
	if other, err := Open(otherDir); other == k || !errors.Is(err, ErrAbsent) {
		t.Fatalf("Open of another directory = %v, shared %v", err, other == k)
	}

	Forget(authDir)
	fresh, err := Open(authDir)
	mustKind(t, "after Forget", err, ErrKeyringUnreadable)
	if fresh == k {
		t.Fatal("Forget kept the cached handle")
	}
	if strings.Count(log.String(), "\n") != 1 {
		t.Fatalf("degraded warning lines: %q", log.String())
	}
}

// The process-wide cache stays bounded however many directories are opened.
func TestKeyringOpenCacheBounded(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	for i := range maxCachedKeyrings + 4 {
		dir := filepath.Join(root, strconv.Itoa(i))
		t.Cleanup(func() { Forget(dir) })
		if _, err := Open(dir); !errors.Is(err, ErrAbsent) {
			t.Fatalf("Open(%s) = %v", dir, err)
		}
	}
	cache.mu.Lock()
	n := len(cache.m)
	cache.mu.Unlock()
	if n > maxCachedKeyrings {
		t.Fatalf("cache holds %d handles, bound %d", n, maxCachedKeyrings)
	}
	if got := dirEntries(t, root); len(got) != 0 {
		t.Fatalf("absent Opens created %q", got)
	}
}

func runConcurrentEnsure(t *testing.T, handles []*Keyring) {
	t.Helper()
	start := make(chan struct{})
	errs := make([]error, len(handles))
	var wg sync.WaitGroup
	for i, k := range handles {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = k.Ensure()
		}()
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Ensure %d: %v", i, err)
		}
	}
}

func mustSingleKeyring(t *testing.T, authDir string, handles []*Keyring) {
	t.Helper()
	if got := dirEntries(t, authDir); !reflect.DeepEqual(got, []string{KeyringName}) {
		t.Fatalf("auth dir after concurrent mint = %q", got)
	}
	var rec keyringFile
	if err := json.Unmarshal(mustRead(t, filepath.Join(authDir, KeyringName)), &rec); err != nil {
		t.Fatal(err)
	}
	for i, k := range handles {
		if k.KeyID() != rec.KeyID {
			t.Fatalf("handle %d key %q, file key %q", i, k.KeyID(), rec.KeyID)
		}
	}
}

// Concurrent Ensure on one handle mints exactly once.
func TestEnsureConcurrentSameHandle(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	k, _ := OpenWithProtector(authDir, smokeProtector())
	handles := make([]*Keyring, 16)
	for i := range handles {
		handles[i] = k
	}
	runConcurrentEnsure(t, handles)
	mustSingleKeyring(t, authDir, handles[:1])
}

// Concurrent Ensure on independent handles (separate processes) publishes one
// keyring; every loser loads the winner and opens its values.
func TestEnsureConcurrentIndependentHandles(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	handles := make([]*Keyring, 16)
	for i := range handles {
		var err error
		if handles[i], err = OpenWithProtector(authDir, smokeProtector()); !errors.Is(err, ErrAbsent) {
			t.Fatal(err)
		}
	}
	runConcurrentEnsure(t, handles)
	mustSingleKeyring(t, authDir, handles)
	sealed, err := mustSealer(t, handles[0], PurposeBridge).Seal([]byte("v"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, k := range handles {
		if got, err := mustSealer(t, k, PurposeBridge).Open(sealed, nil); err != nil || string(got) != "v" {
			t.Fatalf("handle %d Open = %q, %v", i, got, err)
		}
	}
}

// An existing keyring is loaded by Ensure and EnsureFor, never rewritten, and
// sealed sibling stores do not refuse it.
func TestEnsureExistingKeyringNeverReplaced(t *testing.T) {
	k, authDir := mintedKeyring(t, smokeProtector())
	daemonDir := filepath.Dir(authDir)
	path := filepath.Join(authDir, KeyringName)
	before := mustRead(t, path)
	writeFile(t, filepath.Join(authDir, "credentials.json"), `{"schema_version":2,"envelope":{}}`)
	runClean(t, bridgePath(daemonDir), "CREATE TABLE t(v BLOB)", "PRAGMA user_version=2")
	for _, store := range []Store{"", StoreCredentials, StoreBridge} {
		other, err := OpenWithProtector(authDir, smokeProtector())
		if err != nil {
			t.Fatal(err)
		}
		if err := other.EnsureFor(store); err != nil || other.KeyID() != k.KeyID() {
			t.Fatalf("EnsureFor(%q) = %v (key %q, want %q)", store, err, other.KeyID(), k.KeyID())
		}
	}
	if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mustRead(t, path), before) {
		t.Fatal("Ensure rewrote an existing keyring")
	}
}

// Ensure and EnsureFor judge real store generations: SQLite WAL fixtures left
// by clean and unclean exits and every credentials generation. A refusal
// creates no keyring and every probe leaves the stores byte-unchanged.
func TestEnsureAgainstRealStoreFixtures(t *testing.T) {
	const secret = "sk-or-v1-fixture-secret"
	v2Creds := `{"schema_version":2,"envelope":{"alg":"A256GCM","ciphertext":"` + secret + `"}}`
	type fixture func(t *testing.T, authDir, daemonDir string) (sealedPath string)
	bridgeV1Main := func(t *testing.T, db string) {
		runClean(t, db, "CREATE TABLE t(v BLOB)", "PRAGMA user_version=1", "INSERT INTO t VALUES (x'01')")
	}
	cases := []struct {
		name    string
		setup   fixture
		allowed []Store // EnsureFor callers that may mint
	}{
		{"unclean v1 WAL beside v1 credentials", func(t *testing.T, authDir, daemonDir string) string {
			writeFile(t, filepath.Join(authDir, "credentials.json"), `{"schema_version":1,"providers":{"openrouter":{"api_key":"`+secret+`"}}}`)
			runUnclean(t, bridgePath(daemonDir), "CREATE TABLE t(v BLOB)", "PRAGMA user_version=1", "INSERT INTO t VALUES (x'01')")
			return ""
		}, []Store{"", StoreCredentials, StoreBridge}},
		{"unclean v2 WAL over v1 main", func(t *testing.T, _, daemonDir string) string {
			db := bridgePath(daemonDir)
			bridgeV1Main(t, db)
			runUnclean(t, db, "PRAGMA user_version=2", "UPDATE t SET v = x'02'")
			return db + "-wal"
		}, []Store{StoreBridge}},
		{"clean v2 bridge", func(t *testing.T, _, daemonDir string) string {
			db := bridgePath(daemonDir)
			runClean(t, db, "CREATE TABLE t(v BLOB)", "PRAGMA user_version=2")
			return db
		}, []Store{StoreBridge}},
		{"unparseable WAL", func(t *testing.T, _, daemonDir string) string {
			db := bridgePath(daemonDir)
			bridgeV1Main(t, db)
			writeFile(t, db+"-wal", secret+strings.Repeat("\x00", 64))
			return db + "-wal"
		}, []Store{StoreBridge}},
		{"v2 credentials.json", func(t *testing.T, authDir, _ string) string {
			p := filepath.Join(authDir, "credentials.json")
			writeFile(t, p, v2Creds)
			return p
		}, []Store{StoreCredentials}},
		{"v2 credentials.json.retiring", func(t *testing.T, authDir, _ string) string {
			p := filepath.Join(authDir, "credentials.json.retiring")
			writeFile(t, p, v2Creds)
			return p
		}, []Store{StoreCredentials}},
		{"v2 credentials.json.staged beside v1", func(t *testing.T, authDir, _ string) string {
			writeFile(t, filepath.Join(authDir, "credentials.json"), `{"schema_version":1}`)
			p := filepath.Join(authDir, "credentials.json.staged")
			writeFile(t, p, v2Creds)
			return p
		}, []Store{StoreCredentials}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, store := range []Store{"", StoreCredentials, StoreBridge} {
				authDir, daemonDir := fixtureDirs(t)
				sealedPath := tc.setup(t, authDir, daemonDir)
				before := snapshotTree(t, daemonDir)
				k, _ := OpenWithProtector(authDir, smokeProtector())
				err := k.EnsureFor(store)
				keyring := filepath.Join(authDir, KeyringName)
				after := snapshotTree(t, daemonDir)
				minted := after[keyring] != nil
				delete(after, keyring)
				if !reflect.DeepEqual(after, before) {
					t.Fatalf("EnsureFor(%q) changed store files", store)
				}
				if allowed := contains(tc.allowed, store); allowed {
					if err != nil || !minted || !validKeyID(k.KeyID()) {
						t.Fatalf("EnsureFor(%q) = %v, minted %v", store, err, minted)
					}
					continue
				}
				mustKind(t, "EnsureFor("+string(store)+")", err, ErrMintRefused)
				if minted || k.KeyID() != "" {
					t.Fatalf("refused EnsureFor(%q) minted a keyring", store)
				}
				if got := dirEntries(t, authDir); contains(got, KeyringName) || hasStaged(got) {
					t.Fatalf("refused EnsureFor(%q) left %q", store, got)
				}
				if !strings.Contains(err.Error(), sealedPath+" (") {
					t.Fatalf("diagnostic %q does not name %s", err, sealedPath)
				}
				assertSafeDiag(t, "refusal", err, []byte(secret))
				rec := RecoveryError(string(StoreBridge), err)
				if !errors.Is(rec, ErrMintRefused) || !strings.Contains(rec.Error(), "(keyring "+keyring+")") {
					t.Fatalf("RecoveryError = %v", rec)
				}
			}
		})
	}
}

func contains[T comparable](list []T, v T) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func hasStaged(names []string) bool {
	for _, n := range names {
		if strings.Contains(n, ".staged-") {
			return true
		}
	}
	return false
}

// The keyring file records exactly the documented members, never the master
// key or machine identity, and mint creates a missing auth directory
// owner-only.
func TestKeyringFileShapeOwnerOnly(t *testing.T) {
	resetWarningForTest()
	t.Cleanup(resetWarningForTest)
	var log lockedBuf
	defer SetWarningWriter(&log)()
	for _, p := range []Protector{smokeProtector(), SaltOnlyProtector()} {
		_, daemonDir := fixtureDirs(t)
		authDir := filepath.Join(daemonDir, "fresh", "auth")
		k, _ := OpenWithProtector(authDir, p)
		if err := k.Ensure(); err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(authDir)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o700 {
				t.Fatalf("auth dir mode = %v, want 0700", info.Mode().Perm())
			}
		}
		raw := mustRead(t, filepath.Join(authDir, KeyringName))
		if !bytes.HasSuffix(raw, []byte("}\n")) || !bytes.Contains(raw, []byte("\n  \"key_id\": ")) {
			t.Fatalf("keyring is not two-space indented with a trailing newline: %s", raw)
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(raw, &members); err != nil {
			t.Fatal(err)
		}
		var keys []string
		for key := range members {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		if want := []string{"key_id", "nonce", "protector", "salt", "schema_version", "wrapped_key"}; !reflect.DeepEqual(keys, want) {
			t.Fatalf("keyring members = %q, want %q", keys, want)
		}
		var rec keyringFile
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		if rec.SchemaVersion != 1 || rec.KeyID != k.KeyID() || rec.Protector != k.Protector() ||
			len(rec.Salt) != 32 || len(rec.Nonce) != 12 || len(rec.WrappedKey) != 48 {
			t.Fatalf("keyring record = %+v", rec)
		}
		if f := leakedForm(string(raw), k.loaded().dek, []byte(smokeMachineID)); f != "" {
			t.Fatalf("keyring file carries secret material %q", f)
		}
	}
}

// Every unreadable keyring variant fails as ErrKeyringUnreadable through
// Open, Ensure, EnsureFor, and Sealer, is never replaced, and is retried once
// the file is restored.
func TestKeyringUnreadableNeverReplaced(t *testing.T) {
	k, authDir := mintedKeyring(t, smokeProtector())
	path := filepath.Join(authDir, KeyringName)
	valid := mustRead(t, path)
	var rec map[string]any
	if err := json.Unmarshal(valid, &rec); err != nil {
		t.Fatal(err)
	}
	edit := func(key string, v any) string {
		m := map[string]any{}
		for mk, mv := range rec {
			m[mk] = mv
		}
		if v == nil {
			delete(m, key)
		} else {
			m[key] = v
		}
		out, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	flipB64 := func(key string) string {
		b, err := base64.StdEncoding.DecodeString(rec[key].(string))
		if err != nil {
			t.Fatal(err)
		}
		b[0] ^= 1
		return edit(key, b)
	}
	other := "0123456789abcdef"
	if other == k.KeyID() {
		other = "fedcba9876543210"
	}
	cases := []struct{ name, content, reason string }{
		{"empty", "", "invalid keyring JSON"},
		{"truncated", string(valid[:len(valid)/2]), "invalid keyring JSON"},
		{"newer schema", edit("schema_version", 2), "newer than this version supports"},
		{"schema 0", edit("schema_version", 0), "unsupported schema_version 0"},
		{"key id upper", edit("key_id", strings.ToUpper("a"+k.KeyID()[1:])), "key_id is malformed"},
		{"key id short", edit("key_id", k.KeyID()[:8]), "key_id is malformed"},
		{"salt short", edit("salt", []byte{1, 2, 3}), "salt has the wrong length"},
		{"wrapped missing", edit("wrapped_key", nil), "wrapped_key is missing"},
		{"unknown protector", edit("protector", "rot13"), "unknown protector"},
		{"dpapi with nonce", edit("protector", ProtectorDPAPI), "carries a nonce"},
		{"nonce short", edit("nonce", []byte{1}), "wrong length"},
		{"wrapped bit", flipB64("wrapped_key"), "protector " + ProtectorMachineID},
		{"salt bit", flipB64("salt"), "protector " + ProtectorMachineID},
		{"key id swapped", edit("key_id", other), "protector " + ProtectorMachineID},
		{"downgraded to salt-only", edit("protector", ProtectorSaltOnly), "protector " + ProtectorSaltOnly},
		{"too large", string(valid) + strings.Repeat(" ", keyringMaxBytes), "too large"},
		{"directory", "", "not a regular file"},
	}
	var h *Keyring
	for _, tc := range cases {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if tc.name == "directory" {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		} else {
			writeFile(t, path, tc.content)
		}
		before := snapshotTree(t, authDir)
		var err error
		h, err = OpenWithProtector(authDir, smokeProtector())
		mustKind(t, tc.name+" Open", err, ErrKeyringUnreadable)
		if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), tc.reason) {
			t.Fatalf("%s: diagnostic %q lacks %q", tc.name, err, tc.reason)
		}
		assertSafeDiag(t, tc.name, err, k.loaded().dek, []byte(smokeMachineID), []byte(tc.content))
		mustKind(t, tc.name+" Ensure", h.Ensure(), ErrKeyringUnreadable)
		mustKind(t, tc.name+" EnsureFor", h.EnsureFor(StoreCredentials), ErrKeyringUnreadable)
		_, err = h.Sealer(PurposeCredentials)
		mustKind(t, tc.name+" Sealer", err, ErrKeyringUnreadable)
		if h.KeyID() != "" || !reflect.DeepEqual(snapshotTree(t, authDir), before) || len(dirEntries(t, authDir)) != 1 {
			t.Fatalf("%s: unreadable keyring was replaced or loaded", tc.name)
		}
		if tc.name == "directory" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, "")
		}
	}
	writeFile(t, path, string(valid))
	if s, err := h.Sealer(PurposeCredentials); err != nil || s.KeyID() != k.KeyID() {
		t.Fatalf("handle after restore: %v", err)
	}
}

// RecoveryError adds the reset guidance to every typed failure, keeps its
// sentinel and keyring path, and leaves other errors alone.
func TestKeyringRecoveryErrorGuidance(t *testing.T) {
	a, authDir := mintedKeyring(t, smokeProtector())
	b, _ := mintedKeyring(t, smokeProtector())
	sealed, err := mustSealer(t, a, PurposeCredentials).Seal([]byte("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, mismatch := mustSealer(t, b, PurposeCredentials).Open(sealed, nil)
	_, authFailed := mustSealer(t, a, PurposeCredentials).Open(sealed[:len(sealed)-1], nil)
	absentDir, _ := fixtureDirs(t)
	absent, _ := OpenWithProtector(absentDir, smokeProtector())
	_, absentErr := absent.Sealer(PurposeCredentials)
	_, unreadable := OpenWithProtector(authDir, MachineProtector(ProtectorMachineID, func() string { return "" }))
	for _, tc := range []struct {
		err, kind error
		path      string
	}{
		{mismatch, ErrKeyMismatch, b.Path()},
		{authFailed, ErrAuthFailed, a.Path()},
		{absentErr, ErrAbsent, absent.Path()},
		{unreadable, ErrKeyringUnreadable, a.Path()},
		{ErrIdentityUnavailable, ErrIdentityUnavailable, ""},
	} {
		rec := RecoveryError("credentials", tc.err)
		msg := rec.Error()
		if !errors.Is(rec, tc.kind) || !strings.HasPrefix(msg, "credentials: ") || !strings.Contains(msg, "left untouched") ||
			!strings.Contains(msg, "ws-mcp credential reset-keyring --confirm") {
			t.Fatalf("RecoveryError(%v) = %q", tc.kind, msg)
		}
		if tc.path != "" && !strings.Contains(msg, "(keyring "+tc.path+")") {
			t.Fatalf("RecoveryError(%v) = %q, want keyring path", tc.kind, msg)
		}
		if again := RecoveryError("other", rec); again != rec {
			t.Fatalf("RecoveryError re-wrapped: %q", again)
		}
	}
	if !errors.Is(unreadable, ErrIdentityUnavailable) {
		t.Fatalf("missing identity cause lost: %v", unreadable)
	}
	plain := errors.New("disk full")
	if RecoveryError("credentials", plain) != plain || RecoveryError("credentials", nil) != nil {
		t.Fatal("RecoveryError changed an untyped or nil error")
	}
}
