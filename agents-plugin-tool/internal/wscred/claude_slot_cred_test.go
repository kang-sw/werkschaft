package wscred

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/text/unicode/norm"
)

type fakeClaudeKeychain struct {
	mu                     sync.Mutex
	items                  map[string][]byte
	readErr                error
	reads                  []string
	writes                 []string
	deletes                []string
	beforeWriteIfMissing   func()
	beforeWriteIfUnchanged func()
}

func newFakeClaudeKeychain() *fakeClaudeKeychain {
	return &fakeClaudeKeychain{items: make(map[string][]byte)}
}

func (f *fakeClaudeKeychain) Read(service string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, service)
	if f.readErr != nil {
		return nil, f.readErr
	}
	v, ok := f.items[service]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), v...), nil
}

func (f *fakeClaudeKeychain) Write(service string, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, service)
	f.items[service] = append([]byte(nil), payload...)
	return nil
}

func (f *fakeClaudeKeychain) WriteIfMissing(service string, payload []byte) error {
	if f.beforeWriteIfMissing != nil {
		f.beforeWriteIfMissing()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.items[service]; ok {
		return fs.ErrExist
	}
	f.writes = append(f.writes, service)
	f.items[service] = append([]byte(nil), payload...)
	return nil
}

func (f *fakeClaudeKeychain) WriteIfUnchanged(service string, expected, payload []byte) error {
	if f.beforeWriteIfUnchanged != nil {
		f.beforeWriteIfUnchanged()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	current, ok := f.items[service]
	if !ok || !bytes.Equal(current, expected) {
		return errClaudeKeychainChanged
	}
	f.writes = append(f.writes, service)
	f.items[service] = append([]byte(nil), payload...)
	return nil
}

func (f *fakeClaudeKeychain) Delete(service string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, service)
	if _, ok := f.items[service]; !ok {
		return fs.ErrNotExist
	}
	delete(f.items, service)
	return nil
}

func TestClaudeKeychainServiceNameDerivationAndSlotIsolation(t *testing.T) {
	// Empty / blank configDir must never return the default "Claude Code-credentials" service.
	if got := ClaudeKeychainServiceName(""); got != "" {
		t.Fatalf("ClaudeKeychainServiceName(\"\") = %q, want empty", got)
	}
	if got := ClaudeKeychainServiceName("   "); got != "" {
		t.Fatalf("ClaudeKeychainServiceName(\"   \") = %q, want empty", got)
	}
	if got := ClaudeKeychainServiceNames(""); len(got) != 0 {
		t.Fatalf("ClaudeKeychainServiceNames(\"\") = %v, want empty", got)
	}

	dirA := "/Users/alice/.ws/slots/claude/work"
	dirB := "/Users/alice/.ws/slots/claude/personal"
	svcA := ClaudeKeychainServiceName(dirA)
	svcB := ClaudeKeychainServiceName(dirB)

	sumA := sha256.Sum256([]byte(norm.NFC.String(dirA)))
	wantA := "Claude Code-credentials-" + hex.EncodeToString(sumA[:])[:8]
	if svcA != wantA {
		t.Fatalf("svcA = %q, want %q", svcA, wantA)
	}
	if svcA == ClaudeKeychainServicePrefix || svcB == ClaudeKeychainServicePrefix {
		t.Fatalf("slot service name must never equal default %q", ClaudeKeychainServicePrefix)
	}
	if svcA == svcB {
		t.Fatalf("distinct slots collided on service name %q", svcA)
	}

	// NFD vs NFC paths must hash identically, matching JS .normalize("NFC").
	nfcDir := "/Users/alice/\uac00\ub098/claude"
	nfdDir := "/Users/alice/\u1100\u1161\u1102\u1161/claude"
	if norm.NFC.String(nfdDir) != nfcDir {
		t.Fatalf("fixture sanity: NFC(%q) != %q", nfdDir, nfcDir)
	}
	if gotNFC, gotNFD := ClaudeKeychainServiceName(nfcDir), ClaudeKeychainServiceName(nfdDir); gotNFC != gotNFD {
		t.Fatalf("NFC %q != NFD %q", gotNFC, gotNFD)
	}

	// Default Keychain entry ("Claude Code-credentials") must NEVER satisfy a named slot!
	fk := newFakeClaudeKeychain()
	fk.items[ClaudeKeychainServicePrefix] = []byte(`{"claudeAiOauth":{"accessToken":"default-tok"}}`)
	fk.items[svcA] = []byte(`{"claudeAiOauth":{"accessToken":"slot-a-tok","subscriptionType":"max"}}`)
	t.Cleanup(SetClaudeKeychainForTest(fk))

	slotA := filepath.Join(t.TempDir(), "slot-a")
	slotB := filepath.Join(t.TempDir(), "slot-b")
	if err := os.MkdirAll(slotA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(slotB, 0o700); err != nil {
		t.Fatal(err)
	}
	svcSlotA := ClaudeKeychainServiceName(slotA)
	fk.items[svcSlotA] = []byte(`{"claudeAiOauth":{"accessToken":"fixture-a","subscriptionType":"max"}}`)

	if !SlotAuthReady("claude", slotA) {
		t.Fatal("slotA should be auth-ready from its scoped Keychain item")
	}
	if SlotAuthReady("claude", slotB) {
		t.Fatal("slotB with no item must NOT match default Claude Code-credentials or slotA")
	}
	for _, readSvc := range fk.reads {
		if readSvc == ClaudeKeychainServicePrefix {
			t.Fatalf("named slot lookup queried unsuffixed default service %q", readSvc)
		}
	}
	if err := CleanupSlotCredentials("claude", slotB); err != nil {
		t.Fatalf("CleanupSlotCredentials(slotB): %v", err)
	}
	if _, ok := fk.items[ClaudeKeychainServicePrefix]; !ok {
		t.Fatal("CleanupSlotCredentials deleted default Claude Code-credentials entry")
	}
	if _, ok := fk.items[svcSlotA]; !ok {
		t.Fatal("CleanupSlotCredentials(slotB) deleted slotA entry")
	}
}

func TestClaudeKeychainServiceNamePreservesLiteralWhitespace(t *testing.T) {
	const configDir = "/tmp/claude-work "
	const want = "Claude Code-credentials-b2221adb"
	if got := ClaudeKeychainServiceName(configDir); got != want {
		t.Fatalf("ClaudeKeychainServiceName(%q) = %q, want %q", configDir, got, want)
	}
}

func TestClaudeTrailingWhitespaceConfigDirLookupBackupAndCleanup(t *testing.T) {
	fk := newFakeClaudeKeychain()
	t.Cleanup(SetClaudeKeychainForTest(fk))

	slotDir := filepath.Join(t.TempDir(), "claude-work") + " "
	if err := os.MkdirAll(slotDir, 0o700); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"claudeAiOauth":{"accessToken":"trailing-space-token","subscriptionType":"max"}}`)
	service := ClaudeKeychainServiceName(slotDir)
	fk.items[service] = payload

	if !SlotAuthReady("claude", slotDir) {
		t.Fatal("trailing-whitespace configDir should be Keychain-authenticated")
	}
	info := InspectClaudeSlotCredentials(slotDir)
	if info.Status != ClaudeSlotAuthReady || info.Source != ClaudeSlotSourceKeychain || info.KeychainService != service {
		t.Fatalf("Inspect(%q) = %+v, want Keychain/Ready/%q", slotDir, info, service)
	}
	backup := CaptureSlotCredentialBackup("claude", slotDir)
	if !backup.Ready || backup.KeychainService != service || !bytes.Equal(backup.keychainBytes, payload) {
		t.Fatalf("CaptureSlotCredentialBackup(%q) = %+v, want ready backup for %q", slotDir, backup, service)
	}
	backup.Clear()

	if err := CleanupSlotCredentials("claude", slotDir); err != nil {
		t.Fatalf("CleanupSlotCredentials(%q): %v", slotDir, err)
	}
	if _, ok := fk.items[service]; ok {
		t.Fatalf("CleanupSlotCredentials(%q) left service %q", slotDir, service)
	}
}

func TestClaudeKeychainWriteCommandUsesPrivateStdin(t *testing.T) {
	payload := []byte(`{"claudeAiOauth":{"accessToken":"raw-secret-access","refreshToken":"raw-secret-refresh"}}`)
	args, stdin, err := buildClaudeKeychainWriteCommand("test-user", "Claude Code-credentials-b2221adb", payload)
	if err != nil {
		t.Fatalf("buildClaudeKeychainWriteCommand() error = %v", err)
	}
	if got, want := args, []string{"-i"}; !equalStrings(got, want) {
		t.Fatalf("command args = %q, want %q", got, want)
	}
	if !bytes.Contains(stdin, []byte(hex.EncodeToString(payload))) {
		t.Fatal("stdin does not contain the hex-encoded credential payload")
	}
	argBytes := []byte(strings.Join(args, "\x00"))
	if bytes.Contains(argBytes, payload) || bytes.Contains(argBytes, []byte(hex.EncodeToString(payload))) {
		t.Fatal("credential payload appeared in command arguments")
	}
}

func TestClaudeKeychainWriteCommandRejectsOversizeWithoutSecretExposure(t *testing.T) {
	payload := append([]byte("raw-secret-over-limit-"), bytes.Repeat([]byte("x"), claudeKeychainStdinLimit)...)
	args, stdin, err := buildClaudeKeychainWriteCommand("test-user", "Claude Code-credentials-b2221adb", payload)
	if !errors.Is(err, errClaudeKeychainPayloadTooLarge) {
		t.Fatalf("buildClaudeKeychainWriteCommand() error = %v, want %v", err, errClaudeKeychainPayloadTooLarge)
	}
	if len(args) != 0 || len(stdin) != 0 {
		t.Fatalf("oversize command = args %q, stdin %d bytes; want no command data", args, len(stdin))
	}
	if strings.Contains(err.Error(), string(payload)) || strings.Contains(err.Error(), hex.EncodeToString(payload)) {
		t.Fatal("oversize error exposed credential payload")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestClaudeKeychainReadinessFileFallbackAndPathAliases(t *testing.T) {
	fk := newFakeClaudeKeychain()
	t.Cleanup(SetClaudeKeychainForTest(fk))

	// 1. Keychain-only slot (no .credentials.json), refreshToken only.
	slotDir := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(slotDir, 0o700); err != nil {
		t.Fatal(err)
	}
	svc := ClaudeKeychainServiceName(slotDir)
	fk.items[svc] = []byte(`{"claudeAiOauth":{"refreshToken":"fixture-refresh-only","subscriptionType":"pro"}}`)

	if !SlotAuthReady("claude", slotDir) {
		t.Fatal("Keychain-only slot with refreshToken should be ready")
	}
	info := InspectClaudeSlotCredentials(slotDir)
	if info.Status != ClaudeSlotAuthReady || info.Source != ClaudeSlotSourceKeychain || info.KeychainService != svc || info.SubscriptionType != "pro" {
		t.Fatalf("Inspect = %+v, want Keychain/Ready/pro/%q", info, svc)
	}
	if plan, err := ClaudeSlotPlan(slotDir); err != nil || plan != "pro" {
		t.Fatalf("ClaudeSlotPlan = (%q, %v), want (pro, nil)", plan, err)
	}

	// 2. Trailing slash variant in raw configDir resolves cleanly.
	withSlash := slotDir + string(filepath.Separator)
	if !SlotAuthReady("claude", withSlash) {
		t.Fatal("slotDir with trailing slash failed to resolve clean Keychain item")
	}
	slashOnlyDir := filepath.Join(t.TempDir(), "slash-only") + string(filepath.Separator)
	fk.items[ClaudeKeychainServiceName(slashOnlyDir)] = []byte(`{"claudeAiOauth":{"accessToken":"fixture-slash"}}`)
	if !SlotAuthReady("claude", slashOnlyDir) {
		t.Fatal("slashOnlyDir failed when Keychain held uncleaned trailing-slash hash")
	}

	// 3. Symlink alias resolution: Keychain stored under real dir, queried via symlink (and vice versa).
	base := wstestutil.CanonicalTempDir(t)
	realTarget := filepath.Join(base, "real-claude")
	linkPath := filepath.Join(base, "link-claude")
	if err := os.MkdirAll(realTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realTarget, linkPath); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	fk.items[ClaudeKeychainServiceName(realTarget)] = []byte(`{"claudeAiOauth":{"accessToken":"fixture-real"}}`)
	if !SlotAuthReady("claude", linkPath) {
		t.Fatal("symlink path failed to match canonical target Keychain entry")
	}

	// 4. .credentials.json file fallback still works and short-circuits before Keychain.
	fileDir := filepath.Join(t.TempDir(), "file-slot")
	if err := os.MkdirAll(fileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fileDir, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"fixture-file","subscriptionType":"max"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	readsBefore := len(fk.reads)
	infoFile := InspectClaudeSlotCredentials(fileDir)
	if infoFile.Status != ClaudeSlotAuthReady || infoFile.Source != ClaudeSlotSourceFile || infoFile.SubscriptionType != "max" {
		t.Fatalf("file fallback Inspect = %+v", infoFile)
	}
	if len(fk.reads) != readsBefore {
		t.Fatalf("valid .credentials.json unnecessarily queried Keychain (%d extra reads)", len(fk.reads)-readsBefore)
	}

	// 5. Corrupt & unreadable Keychain states propagate accurately.
	badDir := filepath.Join(t.TempDir(), "bad-kc")
	if err := os.MkdirAll(badDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fk.items[ClaudeKeychainServiceName(badDir)] = []byte(`{corrupt`)
	if infoBad := InspectClaudeSlotCredentials(badDir); infoBad.Status != ClaudeSlotAuthCorrupt {
		t.Fatalf("corrupt Keychain status = %v, want ClaudeSlotAuthCorrupt", infoBad.Status)
	}
	if SlotAuthReady("claude", badDir) {
		t.Fatal("corrupt Keychain payload must not be auth-ready")
	}

	fkErr := newFakeClaudeKeychain()
	fkErr.readErr = errors.New("keychain locked")
	t.Cleanup(SetClaudeKeychainForTest(fkErr))
	if infoUnreadable := InspectClaudeSlotCredentials(slotDir); infoUnreadable.Status != ClaudeSlotAuthUnreadable {
		t.Fatalf("locked Keychain status = %v, want ClaudeSlotAuthUnreadable", infoUnreadable.Status)
	}
	if _, err := ClaudeSlotPlan(slotDir); err == nil {
		t.Fatal("ClaudeSlotPlan should return read error when Keychain is unreadable")
	}
}

func TestClaudeKeychainSnapshotFingerprintRestoreAndCleanup(t *testing.T) {
	fk := newFakeClaudeKeychain()
	t.Cleanup(SetClaudeKeychainForTest(fk))

	slotDir := filepath.Join(t.TempDir(), "reauth-kc")
	if err := os.MkdirAll(slotDir, 0o700); err != nil {
		t.Fatal(err)
	}
	svc := ClaudeKeychainServiceName(slotDir)
	v1 := []byte(`{"claudeAiOauth":{"accessToken":"fixture-v1"}}`)
	v2 := []byte(`{"claudeAiOauth":{"accessToken":"fixture-v2"}}`)
	fk.items[svc] = append([]byte(nil), v1...)

	backup := CaptureSlotCredentialBackup("claude", slotDir)
	if !backup.Existed || !backup.Ready || backup.KeychainService != svc || len(backup.FileBytes) != 0 {
		t.Fatalf("CaptureSlotCredentialBackup = %+v", backup)
	}

	// Unchanged Keychain entry keeps identical hash.
	fp1, ok := SlotCredentialFingerprint("claude", slotDir)
	if !ok || fp1 != backup.Hash {
		t.Fatalf("fingerprint unchanged mismatch: ok=%v fp1==hash:%v", ok, fp1 == backup.Hash)
	}

	// Changed Keychain entry updates hash.
	fk.items[svc] = append([]byte(nil), v2...)
	fp2, ok := SlotCredentialFingerprint("claude", slotDir)
	if !ok || fp2 == backup.Hash {
		t.Fatalf("fingerprint did not change after Keychain rotation: ok=%v", ok)
	}

	// Damaged/deleted Keychain entry restores original payload via backup.RestoreKeychain().
	delete(fk.items, svc)
	if SlotAuthReady("claude", slotDir) {
		t.Fatal("slot should not be ready after Keychain delete")
	}
	if err := backup.RestoreKeychain(); err != nil {
		t.Fatalf("RestoreKeychain: %v", err)
	}
	if !SlotAuthReady("claude", slotDir) {
		t.Fatal("slot should be ready after RestoreKeychain")
	}
	fpRestored, ok := SlotCredentialFingerprint("claude", slotDir)
	if !ok || fpRestored != backup.Hash {
		t.Fatalf("restored fingerprint mismatch: ok=%v", ok)
	}

	// CleanupSlotCredentials removes only this slot's Keychain entry.
	if err := CleanupSlotCredentials("claude", slotDir); err != nil {
		t.Fatalf("CleanupSlotCredentials: %v", err)
	}
	if SlotAuthReady("claude", slotDir) {
		t.Fatal("slot should not be ready after CleanupSlotCredentials")
	}
	backup.Clear()
}

func TestClaudeKeychainRestorePreservesConcurrentRotation(t *testing.T) {
	fk := newFakeClaudeKeychain()
	t.Cleanup(SetClaudeKeychainForTest(fk))

	slotDir := filepath.Join(t.TempDir(), "reauth-kc-race")
	if err := os.MkdirAll(slotDir, 0o700); err != nil {
		t.Fatal(err)
	}
	service := ClaudeKeychainServiceName(slotDir)
	v1 := []byte(`{"claudeAiOauth":{"accessToken":"fixture-v1","refreshToken":"fixture-refresh-v1"}}`)
	v2 := []byte(`{"claudeAiOauth":{"accessToken":"rotated-v2","refreshToken":"rotated-refresh-v2","subscriptionType":"team"}}`)
	fk.items[service] = append([]byte(nil), v1...)
	backup := CaptureSlotCredentialBackup("claude", slotDir)
	delete(fk.items, service)

	rotationReached := make(chan struct{})
	allowInsertAttempt := make(chan struct{})
	rotationDone := make(chan struct{})
	stopRotation := make(chan struct{})
	var rotationReachedOnce, allowInsertOnce, rotationDoneOnce sync.Once
	var stopRotationOnce sync.Once
	reachRotation := func() { rotationReachedOnce.Do(func() { close(rotationReached) }) }
	allowInsert := func() { allowInsertOnce.Do(func() { close(allowInsertAttempt) }) }
	finishRotation := func() { rotationDoneOnce.Do(func() { close(rotationDone) }) }
	stop := func() { stopRotationOnce.Do(func() { close(stopRotation) }) }
	go func() {
		select {
		case <-rotationReached:
		case <-stopRotation:
			finishRotation()
			return
		}
		if err := fk.Write(service, v2); err != nil {
			t.Errorf("concurrent rotation: %v", err)
		}
		allowInsert()
		finishRotation()
	}()
	t.Cleanup(func() {
		reachRotation()
		allowInsert()
		stop()
		wstestutil.WaitSignal(t, "concurrent credential rotation joined", rotationDone)
		fk.beforeWriteIfMissing = nil
	})
	fk.beforeWriteIfMissing = func() {
		reachRotation()
		select {
		case <-allowInsertAttempt:
		case <-stopRotation:
		}
	}
	if err := backup.RestoreKeychain(); err != nil {
		t.Fatalf("RestoreKeychain: %v", err)
	}
	wstestutil.WaitSignal(t, "concurrent credential rotation joined", rotationDone)
	if raw, err := fk.Read(service); err != nil || !bytes.Equal(raw, v2) {
		t.Fatalf("concurrent rotated credential was overwritten: got=%q err=%v", raw, err)
	}
	fk.beforeWriteIfMissing = nil
	fk.items[service] = append([]byte(nil), v1...)
	backup = CaptureSlotCredentialBackup("claude", slotDir)
	fk.items[service] = []byte("{")
	fk.beforeWriteIfUnchanged = func() {
		fk.mu.Lock()
		fk.items[service] = append([]byte(nil), v2...)
		fk.mu.Unlock()
	}
	if err := backup.RestoreKeychain(); err != nil {
		t.Fatalf("RestoreKeychain lost late rotation: %v", err)
	}
	if raw, err := fk.Read(service); err != nil || !bytes.Equal(raw, v2) {
		t.Fatalf("late rotation was overwritten: got=%q err=%v", raw, err)
	}
	fk.beforeWriteIfUnchanged = nil
	fk.items[service] = []byte("{")
	if err := backup.RestoreKeychain(); err != nil {
		t.Fatalf("RestoreKeychain did not repair corrupt item: %v", err)
	}
	if raw, err := fk.Read(service); err != nil || !bytes.Equal(raw, v1) {
		t.Fatalf("corrupt Keychain item was not repaired: got=%q err=%v", raw, err)
	}
	backup.Clear()
}

func TestClaudeCredentialExpiry(t *testing.T) {
	now := time.UnixMilli(1700000000000)
	for _, tc := range []struct {
		name, expiry string
		want         int64
	}{
		{"missing", "", 0}, {"null", "null", 0}, {"zero", "0", 0}, {"negative", "-1", 0},
		{"seconds", "1700000000", now.UnixMilli()}, {"milliseconds", "1700000000000", now.UnixMilli()},
		{"quoted-seconds", `"1700000000"`, now.UnixMilli()}, {"quoted-ms", `"1700000000000"`, now.UnixMilli()},
		{"fraction", "1700000000.001", now.UnixMilli() + 1},
		{"rfc3339", `"2023-11-14T22:13:20Z"`, now.UnixMilli()},
		{"rfc3339nano", `"2023-11-14T22:13:20.001Z"`, now.UnixMilli() + 1},
		{"past", "1699999999999", now.UnixMilli() - 1}, {"future", "1700000000001", now.UnixMilli() + 1},
		{"unknown", `"tomorrow"`, 0}, {"bool", "true", 0}, {"object", "{}", 0}, {"array", "[]", 0},
		{"nan", `"NaN"`, 0}, {"infinity", `"Inf"`, 0}, {"overflow", "1e100", 0},
		{"int64-boundary", "9223372036854775808", 0}, {"float-overflow", "1e999", 0},
		{"pre-epoch", `"1969-12-31T23:59:59Z"`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := claudeCredentialExpiry([]byte(tc.expiry)); got != tc.want {
				t.Fatalf("expiry = %d, want %d", got, tc.want)
			}
			field := ""
			if tc.expiry != "" {
				field = `,"expiresAt":` + tc.expiry
			}
			for _, tokens := range []struct{ access, refresh string }{{"secret-access", ""}, {"secret-access", "secret-refresh"}, {"", "secret-refresh"}, {" ", " "}} {
				raw := []byte(fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"refreshToken":%q,"subscriptionType":" pro "%s}}`, tokens.access, tokens.refresh, field))
				want := ClaudeSlotAuthUnauthenticated
				if strings.TrimSpace(tokens.refresh) != "" || (strings.TrimSpace(tokens.access) != "" && (tc.want == 0 || now.UnixMilli() < tc.want)) {
					want = ClaudeSlotAuthReady
				}
				status, sub, hash := parseClaudeCredentialPayloadAt(raw, now)
				if status != want || sub != "pro" || hash != sha256.Sum256(raw) {
					t.Fatalf("status=%v sub=%q hash matches=%v, want status=%v", status, sub, hash == sha256.Sum256(raw), want)
				}
			}
		})
	}
	raw := []byte(`{"claudeAiOauth":{"accessToken":"secret","expiresAt":1700000000000}}`)
	for _, tc := range []struct {
		offset int64
		want   ClaudeSlotAuthStatus
	}{{-1, ClaudeSlotAuthReady}, {0, ClaudeSlotAuthUnauthenticated}, {1, ClaudeSlotAuthUnauthenticated}} {
		status, _, _ := parseClaudeCredentialPayloadAt(raw, time.UnixMilli(now.UnixMilli()+tc.offset))
		if status != tc.want {
			t.Fatalf("clock offset %d: status=%v want=%v", tc.offset, status, tc.want)
		}
	}
	if status, _, _ := parseClaudeCredentialPayloadAt([]byte(`{"claudeAiOauth":`), now); status != ClaudeSlotAuthCorrupt {
		t.Fatal("malformed JSON must be corrupt")
	}
}

func TestClaudeDefaultSlotAuthStatus(t *testing.T) {
	for _, withKeychain := range []bool{false, true} {
		t.Run(fmt.Sprint(withKeychain), func(t *testing.T) {
			fk := newFakeClaudeKeychain()
			var kc ClaudeKeychain
			if withKeychain {
				kc = fk
			}
			t.Cleanup(SetClaudeKeychainForTest(kc))
			dir := t.TempDir()
			path := filepath.Join(dir, ".credentials.json")
			fk.items[ClaudeKeychainServiceName(dir)] = []byte(`{"claudeAiOauth":{"accessToken":"named-secret"}}`)
			missing := ClaudeSlotAuthUnauthenticated
			if withKeychain {
				missing = ClaudeSlotAuthReady
			}
			if got := ClaudeDefaultSlotAuthStatus(dir); got != missing {
				t.Fatalf("missing = %v want %v", got, missing)
			}
			if got := ClaudeDefaultSlotAuthStatus(""); got != ClaudeSlotAuthUnauthenticated {
				t.Fatal("empty directory accepted")
			}
			for _, tc := range []struct {
				raw  string
				want ClaudeSlotAuthStatus
			}{
				{`{"claudeAiOauth":{"accessToken":"secret"}}`, ClaudeSlotAuthReady},
				{`{"claudeAiOauth":{"accessToken":"secret","expiresAt":1}}`, ClaudeSlotAuthUnauthenticated},
				{`{"claudeAiOauth":{"accessToken":"secret","refreshToken":"refresh","expiresAt":1}}`, ClaudeSlotAuthReady},
				{`{}`, ClaudeSlotAuthUnauthenticated}, {`{`, ClaudeSlotAuthCorrupt},
			} {
				if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
					t.Fatal(err)
				}
				if got := ClaudeDefaultSlotAuthStatus(dir); got != tc.want {
					t.Fatalf("file status=%v want=%v", got, tc.want)
				}
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			// A directory produces a read error even for privileged test runners.
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			if got := ClaudeDefaultSlotAuthStatus(dir); got != ClaudeSlotAuthUnreadable {
				t.Fatalf("unreadable=%v", got)
			}
			if len(fk.reads) != 0 {
				t.Fatalf("default queried named Keychain: %v", fk.reads)
			}
		})
	}
}

func TestClaudeReauthPreservesRefreshableExpiredRotation(t *testing.T) {
	fk := newFakeClaudeKeychain()
	t.Cleanup(SetClaudeKeychainForTest(fk))
	dir := t.TempDir()
	service := ClaudeKeychainServiceName(dir)
	original := []byte(`{"claudeAiOauth":{"accessToken":"original"}}`)
	rotated := []byte(`{"claudeAiOauth":{"accessToken":"rotated","refreshToken":"refresh","expiresAt":1}}`)
	fk.items[service] = original
	backup := CaptureSlotCredentialBackup("claude", dir)
	defer backup.Clear()
	if !backup.Ready {
		t.Fatal("backup not ready")
	}
	fk.items[service] = []byte(`{"claudeAiOauth":{"accessToken":"expired","expiresAt":1}}`)
	if SlotAuthReady("claude", dir) {
		t.Fatal("expired access-only credential accepted")
	}
	fk.beforeWriteIfUnchanged = func() { fk.mu.Lock(); fk.items[service] = bytes.Clone(rotated); fk.mu.Unlock() }
	if err := backup.RestoreKeychain(); err != nil {
		t.Fatal(err)
	}
	if raw, err := fk.Read(service); err != nil || !bytes.Equal(raw, rotated) {
		t.Fatal("valid concurrent rotation overwritten")
	}
	if !SlotAuthReady("claude", dir) {
		t.Fatal("refreshable rotation rejected")
	}
	info := InspectClaudeSlotCredentials(dir)
	if info.Status != ClaudeSlotAuthReady || info.Source != ClaudeSlotSourceKeychain || info.Hash != sha256.Sum256(rotated) {
		t.Fatal("nonsecret rotation metadata mismatch")
	}
}
