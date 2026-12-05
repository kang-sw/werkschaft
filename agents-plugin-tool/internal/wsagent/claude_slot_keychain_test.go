package wsagent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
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
