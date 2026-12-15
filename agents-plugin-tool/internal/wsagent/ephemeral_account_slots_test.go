package wsagent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

func TestResolveEphemeralAccountSlot(t *testing.T) {
	t.Parallel()
	registry := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(registry.Close)
	dir := t.TempDir()
	if _, err := registry.AddSlot(wscred.AccountSlot{Harness: BackendCodex, ID: "named", ConfigDir: dir}); err != nil {
		t.Fatal(err)
	}
	var calls int
	authErr := errors.New("authentication failed")
	fail := false
	runner := &Runner{opts: Options{AccountSlots: registry, ExplicitHome: t.TempDir(), SlotAuthPreflight: func(harness, configDir string) error {
		calls++
		if configDir == "" {
			t.Error("auth preflight lost credential home")
		}
		if calls == 1 && configDir != dir {
			t.Errorf("named preflight configDir=%q, want %q", configDir, dir)
		}
		if harness != BackendCodex {
			t.Errorf("preflight harness=%q", harness)
		}
		if fail {
			return authErr
		}
		return nil
	}}}
	got, err := runner.ResolveEphemeralAccountSlot(BackendCodex, " named ")
	if err != nil || got != dir || calls != 1 {
		t.Fatalf("named = %q %v calls=%d", got, err, calls)
	}
	for _, slot := range []string{"default", ""} {
		got, err = runner.ResolveEphemeralAccountSlot(BackendCodex, slot)
		if err != nil || got != "" {
			t.Fatalf("default = %q %v", got, err)
		}
	}
	if calls != 3 {
		t.Fatalf("default bypassed auth preflight: %d", calls)
	}
	for _, tc := range []struct{ harness, slot string }{{BackendWerk, "default"}, {BackendCodex, "unknown"}} {
		if _, err := runner.ResolveEphemeralAccountSlot(tc.harness, tc.slot); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	if calls != 3 {
		t.Fatal("invalid slot reached auth preflight")
	}
	fail = true
	for _, slot := range []string{"named", "default"} {
		if _, err := runner.ResolveEphemeralAccountSlot(BackendCodex, slot); !errors.Is(err, authErr) {
			t.Fatalf("auth failure slot=%q err=%v", slot, err)
		}
	}
	runner.opts.AccountSlots = nil
	if _, err := runner.ResolveEphemeralAccountSlot(BackendCodex, "named"); err == nil {
		t.Fatal("named slot fell back without registry")
	}
}

// Explicit ephemeral choices require their own credentials without a Keychain.
func TestClaudeEphemeralDefaultAndNamedAuth(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	home := t.TempDir()
	registry := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(registry.Close)
	named := t.TempDir()
	if _, err := registry.AddSlot(wscred.AccountSlot{Harness: BackendClaude, ID: "claude-abcd", ConfigDir: named}); err != nil {
		t.Fatal(err)
	}
	r := &Runner{opts: Options{ExplicitHome: home, AccountSlots: registry, Backends: BuiltinBackendRegistrations()}}
	if _, err := os.Stat(filepath.Join(home, ".claude", ".credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("expected absent default credentials: %v", err)
	}
	_, err := r.ResolveEphemeralAccountSlot(BackendClaude, "default")
	requireClaudeSlotError(t, err, "claude_slot_unauthenticated")
	writeTestClaudeAuth(t, filepath.Join(home, ".claude"), "valid-default")
	if dir, err := r.ResolveEphemeralAccountSlot(BackendClaude, "default"); err != nil || dir != "" {
		t.Fatalf("authenticated default = %q, %v", dir, err)
	}
	_, err = r.ResolveEphemeralAccountSlot(BackendClaude, "claude-abcd")
	requireClaudeSlotError(t, err, "claude_slot_unauthenticated")
	writeExpiredClaudeAuth(t, named)
	_, err = r.ResolveEphemeralAccountSlot(BackendClaude, "claude-abcd")
	requireClaudeSlotError(t, err, "claude_slot_unauthenticated")
	writeTestClaudeAuth(t, named, "valid-named")
	if dir, err := r.ResolveEphemeralAccountSlot(BackendClaude, "claude-abcd"); err != nil || dir != named {
		t.Fatalf("authenticated named slot = %q, %v", dir, err)
	}
	denied := errors.New("explicit preflight denied")
	r.opts.SlotAuthPreflight = func(string, string) error { return denied }
	for _, id := range []string{"default", "claude-abcd"} {
		if _, err := r.ResolveEphemeralAccountSlot(BackendClaude, id); !errors.Is(err, denied) {
			t.Fatalf("%s bypassed explicit preflight: %v", id, err)
		}
	}
}
