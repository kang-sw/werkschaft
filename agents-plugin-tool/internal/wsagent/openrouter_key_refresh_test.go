package wsagent

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
)

type keyGenTestSource struct {
	gen atomic.Uint64
}

func (s *keyGenTestSource) Credential(context.Context, wscred.Request) (wscred.Credential, error) {
	return wscred.Credential{}, wscred.ErrNotConfigured
}

func (s *keyGenTestSource) OpenRouterKeyGeneration() uint64 {
	return s.gen.Load()
}

type lockCheckingShardHost struct {
	*shardFakeHolders
	r        *Runner
	mu       sync.Mutex
	lockFree bool
}

func (h *lockCheckingShardHost) DrainShards(harness, slot string, credGen uint64) {
	// Proves DrainShards runs outside r.mu and r.credMu (would deadlock otherwise).
	h.r.mu.Lock()
	h.r.mu.Unlock()
	h.r.credMu.Lock()
	h.r.credMu.Unlock()
	h.mu.Lock()
	h.lockFree = true
	h.mu.Unlock()
	h.shardFakeHolders.DrainShards(harness, slot, credGen)
}

var _ wsholder.ShardHost = (*lockCheckingShardHost)(nil)

func TestOpenRouterKeyGenerationFallbackSources(t *testing.T) {
	var optGen atomic.Uint64
	src := &keyGenTestSource{}
	src.gen.Store(7)

	// opts.OpenRouterKeyGeneration takes precedence when non-nil.
	optGen.Store(3)
	var r *Runner
	r = &Runner{opts: Options{
		OpenRouterKeyGeneration: optGen.Load,
		Backends:                map[string]BackendRegistration{BackendPiRPC: {Backend: PiRPCBackend{credentials: src}}},
	}}
	if got := r.openRouterKeyGeneration(BackendPiRPC); got != 3 {
		t.Fatalf("explicit opt gen = %d, want 3", got)
	}

	// Falls back to value PiRPCBackend.credentials.
	r.opts.OpenRouterKeyGeneration = nil
	if got := r.openRouterKeyGeneration(BackendPiRPC); got != 7 {
		t.Fatalf("value backend fallback gen = %d, want 7", got)
	}

	// Falls back to pointer *PiRPCBackend.credentials.
	r.opts.Backends[BackendPiRPC] = BackendRegistration{Backend: &PiRPCBackend{credentials: src}}
	if got := r.openRouterKeyGeneration(BackendPiRPC); got != 7 {
		t.Fatalf("pointer backend fallback gen = %d, want 7", got)
	}

	// Non-pi-rpc harnesses ignore openRouterKeyGen.
	if got := r.slotCredGen(BackendClaude, "default"); got != 0 {
		t.Fatalf("claude slotCredGen = %d, want 0", got)
	}
	if got := r.slotCredGen(BackendWerk, "default"); got != 0 {
		t.Fatalf("werk slotCredGen = %d, want 0", got)
	}
	if got := r.slotCredGen(BackendPiRPC, "default"); got != 7 {
		t.Fatalf("pi-rpc slotCredGen = %d, want 7", got)
	}
}

func TestOpenRouterKeyChangedCompositeCredGenDrainsAllSlotsAndWakesLeads(t *testing.T) {
	t.Cleanup(func() { ClearPiRPCChoices("") })

	store := wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))
	slots := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), "auth", wscred.AccountSlotsFileName))
	if _, err := slots.AddSlot(wscred.AccountSlot{
		ID:        "slot-reg",
		Harness:   BackendPiRPC,
		Label:     "Registered Pi",
		ConfigDir: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}

	baseHolders := newShardFakeHolders(t)
	holders := &lockCheckingShardHost{shardFakeHolders: baseHolders}
	var notifyMu sync.Mutex
	var notified []string

	var r *Runner
	r = &Runner{
		opts: Options{
			Backends:                map[string]BackendRegistration{},
			AccountSlots:            slots,
			Holders:                 holders,
			OpenRouterKeyGeneration: store.OpenRouterKeyGeneration,
		},
		credGen: map[[2]string]uint64{
			{BackendPiRPC, "slot-cred"}:   2,
			{BackendClaude, "slot-other"}: 5,
		},
		convs: map[string]*conv{},
		notify: func(id, _ string) {
			// Verify notify runs outside r.mu and conv.mu.
			r.mu.Lock()
			r.mu.Unlock()
			notifyMu.Lock()
			notified = append(notified, id)
			notifyMu.Unlock()
		},
	}
	holders.r = r

	piDefault := &conv{r: r, proc: &wsCompactProc{}, rec: Record{ReplyID: "pi-default", Root: "/r", Backend: BackendPiRPC, Lead: true}}
	piConvSlot := &conv{r: r, proc: &wsCompactProc{}, rec: Record{ReplyID: "pi-conv", Root: "/r", Backend: BackendPiRPC, AccountSlotID: "slot-conv", Lead: true}}
	piClosed := &conv{r: r, proc: &wsCompactProc{}, closed: true, rec: Record{ReplyID: "pi-closed", Root: "/r", Backend: BackendPiRPC, Lead: true}}
	piClosed.syncStateLocked()
	claudeLead := &conv{r: r, proc: &wsCompactProc{}, rec: Record{ReplyID: "claude-lead", Root: "/r", Backend: BackendClaude, Lead: true}}
	r.convs["pi-default"] = piDefault
	r.convs["pi-conv"] = piConvSlot
	r.convs["pi-closed"] = piClosed
	r.convs["claude-lead"] = claudeLead

	// 1. AccountSignedIn on pi-rpc passes composite generation to DrainShards.
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouter, APIKey: wscred.NewSecret("sk-or-test-key-1")}); err != nil {
		t.Fatal(err)
	}
	// openRouterKeyGen is now 1. Seed startCredGen at 1 (fresh after initial key set).
	piDefault.startCredGen = 1
	piConvSlot.startCredGen = 1
	claudeLead.startCredGen = 0

	r.AccountSignedIn(BackendPiRPC, "slot-cred") // r.credGen[slot-cred]: 2 -> 3; composite: 3 + 1 = 4
	drains := baseHolders.drainCalls()
	if len(drains) != 1 || drains[0] != (shardDrainCall{harness: BackendPiRPC, slot: "slot-cred", credGen: 4}) {
		t.Fatalf("AccountSignedIn drains = %+v, want [{pi-rpc slot-cred 4}]", drains)
	}
	if !holders.lockFree {
		t.Fatal("DrainShards lock-free check did not run")
	}

	// 2. Seed Pi RPC choices cache and mutate OpenRouter key material -> gen 2.
	pirpcChoices.Lock()
	if pirpcChoices.byHome == nil {
		pirpcChoices.byHome = map[string]pirpcChoiceEntry{}
	}
	pirpcChoices.byHome["/tmp/fake-pi-home"] = pirpcChoiceEntry{models: []ModelChoice{{ID: "openrouter/test"}}}
	pirpcChoices.Unlock()

	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouter, APIKey: wscred.NewSecret("sk-or-test-key-2")}); err != nil {
		t.Fatal(err)
	}
	baseHolders.shardMu.Lock()
	baseHolders.drains = nil
	baseHolders.shardMu.Unlock()
	notifyMu.Lock()
	notified = nil
	notifyMu.Unlock()

	r.OpenRouterKeyChanged()

	pirpcChoices.Lock()
	remaining := len(pirpcChoices.byHome)
	pirpcChoices.Unlock()
	if remaining != 0 {
		t.Fatalf("ClearPiRPCChoices('') left %d entries", remaining)
	}

	wantDrains := []shardDrainCall{
		{harness: BackendPiRPC, slot: wscred.DefaultAccountSlotID, credGen: 2},
		{harness: BackendPiRPC, slot: "slot-conv", credGen: 2},
		{harness: BackendPiRPC, slot: "slot-cred", credGen: 5},
		{harness: BackendPiRPC, slot: "slot-reg", credGen: 2},
	}
	if got := baseHolders.drainCalls(); !slices.Equal(got, wantDrains) {
		t.Fatalf("OpenRouterKeyChanged drains = %+v, want %+v", got, wantDrains)
	}

	if !piDefault.credentialStaleLocked() || !piConvSlot.credentialStaleLocked() {
		t.Fatal("live pi-rpc leads should be marked credential-stale")
	}
	if claudeLead.credentialStaleLocked() {
		t.Fatal("non-pi-rpc lead should not be marked stale by OpenRouter key change")
	}
	if piClosed.credentialStaleLocked() {
		t.Fatal("closed pi-rpc lead should not be marked stale")
	}

	notifyMu.Lock()
	gotNotified := slices.Clone(notified)
	notifyMu.Unlock()
	slices.Sort(gotNotified)
	if !slices.Equal(gotNotified, []string{"pi-conv", "pi-default"}) {
		t.Fatalf("notified = %v, want [pi-conv pi-default]", gotNotified)
	}

	// 3. Re-sync startCredGen with no OpenRouterKeyGeneration change (e.g. recheck): convs stay fresh.
	piDefault.startCredGen = r.slotCredGen(BackendPiRPC, piDefault.rec.AccountSlotID)
	piConvSlot.startCredGen = r.slotCredGen(BackendPiRPC, piConvSlot.rec.AccountSlotID)
	if _, err := store.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouter, APIKey: wscred.NewSecret("sk-or-test-key-2")}); err != nil {
		t.Fatal(err)
	}
	if piDefault.credentialStaleLocked() || piConvSlot.credentialStaleLocked() {
		t.Fatal("unchanged openRouterKeyGen must not mark pi-rpc leads stale")
	}
}
