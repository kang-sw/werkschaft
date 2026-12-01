package wsagent

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

func TestResolveEphemeralAccountSlot(t *testing.T) {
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
