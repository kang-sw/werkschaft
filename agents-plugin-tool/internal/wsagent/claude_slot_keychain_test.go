package wsagent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

type fakeAgentClaudeKeychain struct {
	mu      sync.Mutex
	items   map[string][]byte
	readErr error
}

func (f *fakeAgentClaudeKeychain) Read(service string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return nil, f.readErr
	}
	v, ok := f.items[service]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), v...), nil
}

func (f *fakeAgentClaudeKeychain) Write(service string, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[service] = append([]byte(nil), payload...)
	return nil
}

func (f *fakeAgentClaudeKeychain) WriteIfMissing(service string, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.items[service]; ok {
		return fs.ErrExist
	}
	f.items[service] = append([]byte(nil), payload...)
	return nil
}

func (f *fakeAgentClaudeKeychain) Delete(service string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.items, service)
	return nil
}

func TestClaudeSlotAuthPreflightSupportsMacOSKeychainAndIsolatesSlots(t *testing.T) {
	fk := &fakeAgentClaudeKeychain{items: map[string][]byte{
		// Default Keychain entry must never satisfy an isolated slot preflight.
		wscred.ClaudeKeychainServicePrefix: []byte(`{"claudeAiOauth":{"accessToken":"default-should-never-match"}}`),
	}}
	t.Cleanup(wscred.SetClaudeKeychainForTest(fk))

	slotsFile := filepath.Join(t.TempDir(), "auth", wscred.AccountSlotsFileName)
	slots := wscred.NewAccountSlotRegistry(slotsFile)
	t.Cleanup(slots.Close)

	workDir := filepath.Join(t.TempDir(), "slots", "claude", "work")
	otherDir := filepath.Join(t.TempDir(), "slots", "claude", "other")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(otherDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := slots.AddSlot(wscred.AccountSlot{ID: "work", Harness: "claude", Label: "Work", ConfigDir: workDir, Managed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := slots.AddSlot(wscred.AccountSlot{ID: "other", Harness: "claude", Label: "Other", ConfigDir: otherDir, Managed: true}); err != nil {
		t.Fatal(err)
	}

	fk.items[wscred.ClaudeKeychainServiceName(workDir)] = []byte(`{"claudeAiOauth":{"accessToken":"fixture-work-tok"}}`)

	// Keychain-only slot passes both direct preflight and Runner target-slot preflight.
	if err := claudeSlotAuthPreflight(workDir); err != nil {
		t.Fatalf("claudeSlotAuthPreflight(workDir) = %v, want nil", err)
	}
	r := &Runner{opts: Options{
		AccountSlots: slots,
		ExplicitHome: t.TempDir(),
		Backends:     BuiltinBackendRegistrations(),
	}}
	if err := r.slotTargetAuthPreflight(Record{Backend: BackendClaude}, "work"); err != nil {
		t.Fatalf("slotTargetAuthPreflight(work) = %v, want nil", err)
	}

	// Unauthenticated slot with no Keychain item fails closed even though default Keychain exists.
	if err := claudeSlotAuthPreflight(otherDir); err == nil || err.Error() != "claude_slot_unauthenticated" {
		t.Fatalf("claudeSlotAuthPreflight(otherDir) = %v, want claude_slot_unauthenticated", err)
	}
	if err := r.slotTargetAuthPreflight(Record{Backend: BackendClaude}, "other"); err == nil || err.Error() != "claude_slot_unauthenticated" {
		t.Fatalf("slotTargetAuthPreflight(other) = %v, want claude_slot_unauthenticated", err)
	}

	// Corrupt and unreadable Keychain states map to expected preflight errors.
	fk.items[wscred.ClaudeKeychainServiceName(otherDir)] = []byte(`{corrupt`)
	if err := claudeSlotAuthPreflight(otherDir); err == nil || err.Error() != "claude_slot_auth_corrupt" {
		t.Fatalf("corrupt Keychain preflight = %v, want claude_slot_auth_corrupt", err)
	}

	fk.readErr = errors.New("keychain locked")
	if err := claudeSlotAuthPreflight(workDir); err == nil || err.Error() != "claude_slot_auth_unreadable" {
		t.Fatalf("locked Keychain preflight = %v, want claude_slot_auth_unreadable", err)
	}
}

const expiredClaudeToken = "expired-fixture-must-stay-private"

func writeExpiredClaudeAuth(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"claudeAiOauth":{"accessToken":"` + expiredClaudeToken + `","expiresAt":1}}`
	if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func requireClaudeSlotError(t *testing.T, err error, want string) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), expiredClaudeToken) {
		t.Fatal("slot admission disclosed credential contents")
	}
	if err == nil || err.Error() != want {
		t.Fatalf("slot admission error = %v, want only %q", err, want)
	}
}

func TestClaudeSlotDefaultPreflight(t *testing.T) {
	for _, tc := range []struct {
		name       string
		keychain   bool
		file, want string
	}{
		{"missing", false, "", "claude_slot_unauthenticated"},
		{"expired", false, "expired", "claude_slot_unauthenticated"},
		{"valid", false, "valid", ""},
		{"keychain_without_file", true, "", ""},
		{"keychain_with_expired_file", true, "expired", "claude_slot_unauthenticated"},
		{"keychain_with_corrupt_file", true, "corrupt", "claude_slot_auth_corrupt"},
		{"keychain_with_unreadable_file", true, "unreadable", "claude_slot_auth_unreadable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, ".claude")
			path := filepath.Join(dir, ".credentials.json")
			var kc wscred.ClaudeKeychain
			if tc.keychain {
				// A hashed item may satisfy a named slot, never a broken default file.
				kc = &fakeAgentClaudeKeychain{items: map[string][]byte{
					wscred.ClaudeKeychainServiceName(dir): []byte(`{"claudeAiOauth":{"accessToken":"hashed-only"}}`),
				}}
			}
			t.Cleanup(wscred.SetClaudeKeychainForTest(kc))
			switch tc.file {
			case "expired":
				writeExpiredClaudeAuth(t, dir)
			case "valid":
				writeTestClaudeAuth(t, dir, "valid-default")
			case "corrupt":
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("{"+expiredClaudeToken), 0o600); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				// A directory reliably fails ReadFile across platforms and privileges.
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, backend := range []Backend{BuiltinBackendRegistrations()[BackendClaude].Backend, &claudeSlotTestBackend{}} {
				regs := BuiltinBackendRegistrations()
				reg := regs[BackendClaude]
				reg.Backend = backend
				regs[BackendClaude] = reg
				r := &Runner{opts: Options{ExplicitHome: home, Backends: regs}}
				rec := Record{Backend: BackendClaude}
				err := r.slotTargetAuthPreflight(rec, wscred.DefaultAccountSlotID)
				if tc.want != "" {
					requireClaudeSlotError(t, err, tc.want)
				} else if err != nil {
					t.Fatalf("%T default preflight: %v", backend, err)
				}
				denied := errors.New("override denied")
				r.opts.SlotAuthPreflight = func(harness, configDir string) error {
					if harness != BackendClaude || configDir != dir {
						t.Fatalf("override got %q, %q", harness, configDir)
					}
					return denied
				}
				if err := r.slotTargetAuthPreflight(rec, "default"); !errors.Is(err, denied) {
					t.Fatalf("%T bypassed override: %v", backend, err)
				}
			}
		})
	}
	err := ClaudeBackend{}.slotTargetAuthPreflight(Record{}, "default", " ")
	requireClaudeSlotError(t, err, "claude_slot_home_unresolved")
}

func TestClaudeSlot2aOAuthRejections(t *testing.T) {
	for _, message := range []string{"authentication_failed", "Failed to authenticate", "OAuth session expired", "invalid_grant"} {
		if !isClaude2aTurnRejection(errors.New(message)) {
			t.Errorf("missed post-resume rejection %q", message)
		}
	}
}
