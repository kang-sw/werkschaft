package wsagent

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

func TestAgyListingFollowsActiveManagedSlot(t *testing.T) {
	setupIsolatedBinaryResolver(t, t.TempDir(), nil)
	emptyHostedChoices(t)
	stubLookPath(t)
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	home := t.TempDir()
	if _, err := reg.AddSlot(wscred.AccountSlot{
		ID: "work", Harness: BackendAgy, ConfigDir: home, Managed: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetActive(BackendAgy, "work"); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: t.TempDir(), AccountSlots: reg,
		Backends: map[string]BackendRegistration{
			BackendAgy: {Backend: AgyBackend{Command: "fixture-agy"}},
		}})
	b := r.opts.Backends[BackendAgy].Backend.(AgyBackend)
	oldListing, oldEnv := runListing, environ
	t.Cleanup(func() { runListing, environ = oldListing, oldEnv })
	environ = func() []string { return []string{"HOME=/real-home", "USERPROFILE=/real-home"} }
	calls := 0
	runListing = func(_ context.Context, _ string, args, env []string) ([]byte, error) {
		calls++
		want := []string{"models"}
		if !slices.Equal(args, want) {
			t.Fatalf("listing args = %v, want %v", args, want)
		}
		if !slices.Contains(env, agyFileTokenStorageEnv+"=1") ||
			!slices.Contains(env, "HOME="+home) || !slices.Contains(env, "USERPROFILE="+home) ||
			slices.Contains(env, "HOME=/real-home") || slices.Contains(env, "USERPROFILE=/real-home") {
			t.Fatalf("listing environment = %v", env)
		}
		return []byte("slot-model-high\tSlot Model\n"), nil
	}
	// A report from the default account must not suppress the managed listing.
	(agyDialect{}).publishChoices([]ModelChoice{{ID: "default-model"}}, nil)
	models, _, err := b.Choices(context.Background())
	if err != nil || len(models) != 1 || models[0].ID != "slot-model" || calls != 1 {
		t.Fatalf("managed listing = %v, %v, calls=%d", models, err, calls)
	}
	(agyDialect{slotHome: home}).publishChoices([]ModelChoice{{ID: "slot-report"}}, []string{"high"})
	models, efforts, err := b.Choices(context.Background())
	if err != nil || len(models) != 1 || models[0].ID != "slot-report" || calls != 1 || !slices.Equal(efforts, []string{"high"}) {
		t.Fatalf("slot report = %v %v %v, calls=%d", models, efforts, err, calls)
	}
	if err := reg.SetActive(BackendAgy, wscred.DefaultAccountSlotID); err != nil {
		t.Fatal(err)
	}
	if models, _ := b.sessionChoices(); len(models) != 1 || models[0].ID != "default-model" {
		t.Fatalf("default account report was replaced by managed report: %v", models)
	}
	// An older open session updating a different account cannot erase this slot.
	(agyDialect{slotHome: t.TempDir()}).publishChoices([]ModelChoice{{ID: "other-slot"}}, nil)
	if models, _ := agySessionChoicesForHome(home + string(filepath.Separator)); len(models) != 1 || models[0].ID != "slot-report" {
		t.Fatalf("concurrent slot report clobbered this slot: %v", models)
	}
}

func TestAgyManagedSlotEmptyListingShowsSignInHint(t *testing.T) {
	setupIsolatedBinaryResolver(t, t.TempDir(), nil)
	emptyHostedChoices(t)
	stubLookPath(t)
	stubListing(t, "", nil)
	home := t.TempDir()
	b := AgyBackend{Command: "fixture-agy", ResolveSlotHome: func() string { return home }}
	models, efforts, err := b.Choices(context.Background())
	if len(models) != 0 || !slices.Equal(efforts, agyEfforts) || err == nil || !strings.Contains(err.Error(), "signed in") {
		t.Fatalf("signed-out listing = %v %v %v", models, efforts, err)
	}
}
