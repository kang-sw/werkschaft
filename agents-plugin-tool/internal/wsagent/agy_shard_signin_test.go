package wsagent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// strictCredGenShardHost wraps shardFakeHolders so LaunchShard refuses any
// ShardKey whose CredGen predates the highest drained floor for that slot,
// ensuring tests fail if a stale generation is passed.
type strictCredGenShardHost struct {
	*shardFakeHolders
	mu          sync.Mutex
	floorBySlot map[[2]string]uint64
	seenKeys    []wsholder.ShardKey
}

var _ wsholder.ShardHost = (*strictCredGenShardHost)(nil)

func newStrictCredGenShardHost(base *shardFakeHolders) *strictCredGenShardHost {
	return &strictCredGenShardHost{
		shardFakeHolders: base,
		floorBySlot:      map[[2]string]uint64{},
	}
}

func (s *strictCredGenShardHost) DrainShards(harness, slot string, credGen uint64) {
	s.mu.Lock()
	k := [2]string{harness, slot}
	if credGen > s.floorBySlot[k] {
		s.floorBySlot[k] = credGen
	}
	s.mu.Unlock()
	s.shardFakeHolders.DrainShards(harness, slot, credGen)
}

func (s *strictCredGenShardHost) LaunchShard(spec wsholder.LaunchSpec, key wsholder.ShardKey) (string, error) {
	s.mu.Lock()
	floor := s.floorBySlot[[2]string{key.Harness, key.Slot}]
	if key.CredGen < floor {
		s.mu.Unlock()
		return "", fmt.Errorf("LaunchShard received stale CredGen %d < floor %d for (%s,%s)", key.CredGen, floor, key.Harness, key.Slot)
	}
	s.seenKeys = append(s.seenKeys, key)
	s.mu.Unlock()
	return s.shardFakeHolders.LaunchShard(spec, key)
}

func (s *strictCredGenShardHost) launchedKeys() []wsholder.ShardKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seenKeys)
}

func setupAgySlotHarness(t *testing.T, slot string, configure ...func(*Options)) (*leadHarness, *shardFakeHolders, *strictCredGenShardHost) {
	t.Helper()

	regDir := wstestutil.CanonicalTempDir(t)
	slotDir := filepath.Join(regDir, slot)
	writeTestAgyAuth(t, slotDir, "ya29."+slot)

	reg := wscred.NewAccountSlotRegistry(filepath.Join(regDir, wscred.AccountSlotsFileName))
	wstestutil.CloseBeforeTempDir(t, func() error { reg.Close(); return nil })
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: slot, Harness: BackendAgy, Label: slot, ConfigDir: slotDir, Managed: true}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetActive(BackendAgy, slot); err != nil {
		t.Fatal(err)
	}

	var strictHost *strictCredGenShardHost
	h, _, shardHost, _ := newAgyShardHarness(t, true, func(opts *Options) {
		opts.AccountSlots = reg
		strictHost = newStrictCredGenShardHost(opts.Holders.(*shardFakeHolders))
		opts.Holders = strictHost
		for _, apply := range configure {
			apply(opts)
		}
	})
	return h, shardHost, strictHost
}

func settleAgyPrompt(t *testing.T, h *leadHarness, shardHost *shardFakeHolders, id, holder string, wantPrompts int) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("prompt #%d on %s", wantPrompts, holder), func() (bool, string) {
		n := len(agyPromptIDs(h, holder))
		return n == wantPrompts, fmt.Sprintf("prompts=%d", n)
	})
	ids := agyPromptIDs(h, holder)
	shardHost.out(holder, jsonLine(map[string]any{"jsonrpc": "2.0", "id": ids[len(ids)-1], "result": map[string]any{"stopReason": "end_turn"}}))
	h.idle(id)
}

func runSignInWhileQueuedOnSlotGate(t *testing.T, h *leadHarness, shardHost *shardFakeHolders, strictHost *strictCredGenShardHost, slot string, startQueued func() string) (queuedID, queuedHolder string) {
	t.Helper()

	releaseGate, err := agyAcquireShardSlot(context.Background(), slot)
	if err != nil {
		t.Fatalf("agyAcquireShardSlot(%s): %v", slot, err)
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(releaseGate) }
	t.Cleanup(release)

	queuedID = startQueued()

	wstestutil.Wait(t, "queued runner launch waiting on agyShardGates", func() (bool, string) {
		agyShardGates.mu.Lock()
		entry := agyShardGates.slots[slot]
		refs := 0
		if entry != nil {
			refs = entry.refs
		}
		agyShardGates.mu.Unlock()
		return refs == 2, fmt.Sprintf("refs=%d", refs)
	})

	if got := len(shardHost.launches()); got != 1 {
		t.Fatalf("LaunchShard count while slot gate held = %d, want 1", got)
	}

	signedInDone := make(chan struct{})
	go func() {
		defer close(signedInDone)
		h.runner.AccountSignedIn(BackendAgy, slot)
	}()
	t.Cleanup(func() {
		release()
		wstestutil.WaitSignal(t, "AccountSignedIn cleanup join", signedInDone)
	})

	wstestutil.Wait(t, "AccountSignedIn advanced credGen and drained slot", func() (bool, string) {
		gen := h.runner.slotCredGen(BackendAgy, slot)
		drains := shardHost.drainCalls()
		return gen == 1 && len(drains) == 1, fmt.Sprintf("gen=%d drains=%d", gen, len(drains))
	})

	release()
	wstestutil.WaitSignal(t, "AccountSignedIn completed", signedInDone)

	queuedHolder = h.holder(queuedID)
	keys := strictHost.launchedKeys()
	if len(keys) != 2 || keys[1].CredGen != 1 || keys[1].Slot != slot {
		t.Fatalf("LaunchShard keys = %+v, want second launch at CredGen=1 Slot=%q", keys, slot)
	}
	return queuedID, queuedHolder
}

func TestAgyShardSignInResamplesCredGenWhileQueued(t *testing.T) {
	t.Parallel()

	t.Run("queued_lead_resamples_credgen_and_preserves_conservative_authRefreshDue", func(t *testing.T) {
		slot := "signin-queue-lead"
		h, shardHost, strictHost := setupAgySlotHarness(t, slot)

		leadOld := h.lead(BackendAgy, LeadOptions{AccountSlotID: slot})
		h.send(leadOld.ID, "warm old lead")
		oldHolder := h.holder(leadOld.ID)
		settleAgyPrompt(t, h, shardHost, leadOld.ID, oldHolder, 1)

		oldRec := h.record(leadOld.ID)
		oldKey, ok := shardHost.shardKeyFor(oldHolder)
		if !ok || !strings.HasPrefix(oldHolder, "gs-") || oldRec.HostPID == 0 || oldKey.CredGen != 0 {
			t.Fatalf("unexpected initial shard state: holder=%q pid=%d key=%+v", oldHolder, oldRec.HostPID, oldKey)
		}

		leadQueued := h.lead(BackendAgy, LeadOptions{AccountSlotID: slot})
		queuedID, queuedHolder := runSignInWhileQueuedOnSlotGate(t, h, shardHost, strictHost, slot, func() string {
			if _, err := h.runner.Send(leadQueued.ID, "queued lead launch"); err != nil {
				t.Fatalf("Runner.Send(queued lead): %v", err)
			}
			return leadQueued.ID
		})

		if !strings.HasPrefix(queuedHolder, "gs-") || queuedHolder == oldHolder {
			t.Fatalf("queued lead holder = %q (old=%q), want fresh gs- holder", queuedHolder, oldHolder)
		}
		queuedRec := h.record(queuedID)
		if queuedRec.HostPID == 0 || queuedRec.HostPID == oldRec.HostPID {
			t.Fatalf("queued lead reused old HostPID %d (got %d)", oldRec.HostPID, queuedRec.HostPID)
		}
		queuedKey, ok := shardHost.shardKeyFor(queuedHolder)
		if !ok || queuedKey.CredGen != 1 || queuedKey.Slot != slot {
			t.Fatalf("queued lead ShardKey = %+v (ok=%v), want CredGen=1 Slot=%q", queuedKey, ok, slot)
		}

		c := h.runner.conv(queuedID)
		var authDue bool
		if !c.do(func() { authDue = c.authRefreshDue() }) {
			t.Fatal("queued lead loop ended before authRefreshDue check")
		}
		if !authDue {
			t.Fatal("expected conservative authRefreshDue()=true when AccountSignedIn raced slot-gate wait")
		}

		settleAgyPrompt(t, h, shardHost, queuedID, queuedHolder, 1)
	})

	t.Run("queued_worker_resamples_credgen_without_reusing_old_host", func(t *testing.T) {
		slot := "signin-queue-worker"
		h, shardHost, strictHost := setupAgySlotHarness(t, slot)

		oldID, oldHolder := spawnAgyShardWorker(t, h, leadParent.ReplyID)
		oldRec := h.record(oldID)
		oldKey, ok := shardHost.shardKeyFor(oldHolder)
		if !ok || !strings.HasPrefix(oldHolder, "gs-") || oldRec.HostPID == 0 || oldKey.CredGen != 0 {
			t.Fatalf("unexpected initial worker shard state: holder=%q pid=%d key=%+v", oldHolder, oldRec.HostPID, oldKey)
		}

		caller := verifiedLeadCaller(leadParent.ReplyID, h.root, BackendAgy, h.opts.Config)
		queuedID, queuedHolder := runSignInWhileQueuedOnSlotGate(t, h, shardHost, strictHost, slot, func() string {
			res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{
				Prompt:    "queued worker launch",
				Tier:      BackendAgy + ".small",
				Authority: "workdir-write",
			})
			if err != nil {
				t.Fatalf("AgentSpawn(queued worker): %v", err)
			}
			return agentID(res.Address)
		})

		if !strings.HasPrefix(queuedHolder, "gs-") || queuedHolder == oldHolder {
			t.Fatalf("queued worker holder = %q (old=%q), want fresh gs- holder", queuedHolder, oldHolder)
		}
		queuedRec := h.record(queuedID)
		if queuedRec.HostPID == 0 || queuedRec.HostPID == oldRec.HostPID {
			t.Fatalf("queued worker reused old HostPID %d (got %d)", oldRec.HostPID, queuedRec.HostPID)
		}
		queuedKey, ok := shardHost.shardKeyFor(queuedHolder)
		if !ok || queuedKey.CredGen != 1 || queuedKey.Slot != slot {
			t.Fatalf("queued worker ShardKey = %+v (ok=%v), want CredGen=1 Slot=%q", queuedKey, ok, slot)
		}

		wstestutil.Wait(t, "queued worker prompt delivered", func() (bool, string) {
			n := len(agyPromptIDs(h, queuedHolder))
			return n == 1, fmt.Sprintf("prompts=%d", n)
		})
	})
}

func TestAgyShardShutdownSkipsAuthRefreshDrain(t *testing.T) {
	t.Parallel()

	slot := "shutdown-drain-slot"
	h, shardHost, _ := setupAgySlotHarness(t, slot)

	lead := h.lead(BackendAgy, LeadOptions{AccountSlotID: slot})
	h.send(lead.ID, "warm lead before shutdown")
	holder := h.holder(lead.ID)
	if !strings.HasPrefix(holder, "gs-") {
		t.Fatalf("expected gs- shard holder, got %q", holder)
	}
	settleAgyPrompt(t, h, shardHost, lead.ID, holder, 1)

	c := h.runner.conv(lead.ID)
	if !c.do(func() {
		c.handle(Event{Alert: &wslive.Notice{Kind: wslive.NoticeLogin, Text: "login required"}})
	}) {
		t.Fatal("lead loop ended before NoticeLogin injection")
	}
	if st := h.state(lead.ID); st.Failure == nil || st.Failure.Kind != wslive.NoticeLogin {
		t.Fatalf("expected NoticeLogin failure before BeginShutdown, got %+v", st)
	}
	if drains := shardHost.drainCalls(); len(drains) != 0 {
		t.Fatalf("unexpected DrainShards before AuthRefresh: %+v", drains)
	}

	h.runner.BeginShutdown()

	if _, err := h.runner.AuthRefresh(lead.ID, authRefreshNow, 0); !errors.Is(err, errRunnerStopping) {
		t.Fatalf("AuthRefresh(now) after BeginShutdown = %v, want errRunnerStopping", err)
	}
	if drains := shardHost.drainCalls(); len(drains) != 0 {
		t.Fatalf("authRefreshRestart drained shards after BeginShutdown: %+v", drains)
	}

	if st, err := h.runner.AuthRefresh(lead.ID, authRefreshQueue, 0); err != nil {
		t.Fatalf("AuthRefresh(queue) after BeginShutdown = %v", err)
	} else if !st.AuthRefreshQueued {
		t.Fatalf("expected AuthRefreshQueued=true, got %+v", st)
	}
	if drains := shardHost.drainCalls(); len(drains) != 0 {
		t.Fatalf("restartIfDue drained shards after BeginShutdown: %+v", drains)
	}

	if n := shardHost.opCount("stop " + holder); n != 0 {
		t.Fatalf("shutdown auth refresh stopped live holder %s %d times", holder, n)
	}
	if rec := h.record(lead.ID); rec.HolderID != holder {
		t.Fatalf("record HolderID = %q, want %q", rec.HolderID, holder)
	}
}
