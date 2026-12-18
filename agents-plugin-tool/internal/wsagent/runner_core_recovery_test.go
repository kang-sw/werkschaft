package wsagent

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestCoreRecoveryCancellationAndPinRaces covers cancellation fencing and
// generation pinning across a tenant reservation replacement: a shutdown or
// cancellation observed before or during Spawn is terminal, while a sign-in
// racing the failed reservation resamples CredGen before re-entering tenant
// admission for a fresh gs- reservation.
func TestCoreRecoveryCancellationAndPinRaces(t *testing.T) {
	t.Parallel()

	t.Run("cancellation_between_retries_fences_next_reservation", func(t *testing.T) {
		base := newShardFakeHolders(t)
		host := &admissionShardHost{strictCredGenShardHost: newStrictCredGenShardHost(base)}
		stopping := false
		host.onSpawn = func(string, int) error {
			stopping = true
			return &wsholdergo.Error{Code: "draining", PreAdmission: true}
		}
		key := wsholder.ShardKey{Harness: BackendAgy, Slot: "cancel-between"}
		child := &holderChild{host: host, table: &holderTable{}, shardKey: &key,
			shardStartErr: func() error {
				if stopping {
					return context.Canceled
				}
				return nil
			},
		}
		err := child.start(&streamProcess{}, exec.Command("agy-test"))
		if !errors.Is(err, context.Canceled) || host.attempts != 1 || len(base.launches()) != 1 {
			t.Fatalf("start=%v attempts=%d launches=%d", err, host.attempts, len(base.launches()))
		}
		child.table.mu.Lock()
		bindings := len(child.table.procs)
		child.table.mu.Unlock()
		if bindings != 0 {
			t.Fatalf("canceled start retained bindings=%d", bindings)
		}
	})

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"canceled_spawn", errors.Join(&wsholdergo.Error{Code: "draining", PreAdmission: true}, context.Canceled)},
		{"deadline_spawn", errors.Join(&wsholdergo.Error{Code: "result_expired", Uncertain: true}, context.DeadlineExceeded)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := newShardFakeHolders(t)
			host := &admissionShardHost{strictCredGenShardHost: newStrictCredGenShardHost(base)}
			host.onSpawn = func(string, int) error { return tc.err }
			key := wsholder.ShardKey{Harness: BackendAgy, Slot: "cancel-spawn"}
			child := &holderChild{host: host, table: &holderTable{}, shardKey: &key}
			err := child.start(&streamProcess{}, exec.Command("agy-test"))
			if !errors.Is(err, tc.err) || host.attempts != 1 || len(base.launches()) != 1 {
				t.Fatalf("start=%v attempts=%d launches=%d", err, host.attempts, len(base.launches()))
			}
		})
	}

	t.Run("pin_resamples_credgen_and_replaces_expired_tenant_reservation", func(t *testing.T) {
		base := newShardFakeHolders(t)
		strict := newStrictCredGenShardHost(base)
		host := &admissionShardHost{strictCredGenShardHost: strict}
		var mu sync.Mutex
		var credGen uint64
		var expiredID string
		host.onSpawn = func(id string, n int) error {
			if n != 1 {
				return nil
			}
			expiredID = id
			mu.Lock()
			credGen = 1
			mu.Unlock()
			strict.DrainShards(BackendAgy, "pin-race", 1)
			return &wsholdergo.Error{Code: "result_expired", Message: "reservation expired", Uncertain: true, ChildID: id}
		}
		table := &holderTable{}
		key := wsholder.ShardKey{Harness: BackendAgy, Slot: "pin-race"}
		child := &holderChild{host: host, table: table, shardKey: &key,
			slotCredGen: func(harness, slot string) uint64 {
				if harness != BackendAgy || slot != "pin-race" {
					return 0
				}
				mu.Lock()
				defer mu.Unlock()
				return credGen
			},
		}
		if err := child.start(&streamProcess{}, exec.Command("agy-test")); err != nil {
			t.Fatalf("start: %v", err)
		}
		if host.attempts != 2 || len(base.launches()) != 2 {
			t.Fatalf("attempts=%d launches=%d want 2", host.attempts, len(base.launches()))
		}
		keys := strict.launchedKeys()
		if len(keys) != 2 || keys[0].CredGen != 0 || keys[1].CredGen != 1 || keys[0].Slot != "pin-race" || keys[1].Slot != "pin-race" {
			t.Fatalf("launched keys=%+v want CredGen 0 then 1", keys)
		}
		if !strings.HasPrefix(expiredID, "gs-") || child.id == "" || child.id == expiredID || !strings.HasPrefix(child.id, "gs-") {
			t.Fatalf("expired=%q replacement=%q want distinct tenant gs- ids", expiredID, child.id)
		}
		if got := base.opCount("launch "); got != 0 {
			t.Fatalf("pin replacement fell back to one-shot launch: %v", base.opList())
		}
		if got := base.opCount("stop " + expiredID); got != 1 {
			t.Fatalf("expired reservation stop count=%d ops=%v", got, base.opList())
		}
		table.mu.Lock()
		oldBinding := table.procs[expiredID]
		newBinding := table.procs[child.id]
		table.mu.Unlock()
		if oldBinding != nil || newBinding != child {
			t.Fatalf("bindings expired=%p replacement=%p want replacement bound", oldBinding, newBinding)
		}
	})
}

// TestCoreRecoveryLiveShardUncertaintyPreservesAndReattaches covers a live gs-
// worker during shard startup uncertainty: an incomplete shard census keeps
// the virtual child owned and its bearer pending without stop, replay or
// duplicate launch; once the census completes, the same holder reattaches and
// its original turn settles exactly once.
func TestCoreRecoveryLiveShardUncertaintyPreservesAndReattaches(t *testing.T) {
	h, reports := workerRecoveryHarness(t, BackendAgy, true)
	id, oldHolder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	h.runner.Close()
	h.holders.restart()

	const sharedPID = 4401
	const shardID = "gs-live-uncertain-1"
	rekeyShardWorkers(t, h, sharedPID, []struct {
		convID  string
		oldID   string
		shardID string
	}{{convID: id, oldID: oldHolder, shardID: shardID}})
	before := h.record(id)
	if before.HolderID != shardID || before.HostPID != sharedPID || before.MCPToken == "" || before.WSKey == "" {
		t.Fatalf("pre-restart record=%+v", before)
	}

	// Hide the live virtual child from the incomplete shard listing until the
	// census completes; the holder itself stays alive in the fake host.
	h.holders.mu.Lock()
	hidden := h.holders.holders[shardID]
	delete(h.holders.holders, shardID)
	h.holders.mu.Unlock()
	if hidden == nil {
		t.Fatalf("missing fake holder %s", shardID)
	}
	host := newRunnerScanHolders(h.holders)
	h.opts.Holders = host
	clock := newTestClock()
	h.opts.Now = clock.Now
	h.opts.Alive = func(int) bool { return true }
	launches := h.holders.opCount("launch")
	restartWithShardScan(t, h, host)
	close(host.first)
	wstestutil.WaitSignal(t, "shard-only retry after incomplete pass", host.retry)
	clock.advance(workerRejoinIncompleteWait + time.Second)

	c := h.runner.conv(id)
	if c == nil || !c.do(c.heartbeat) {
		t.Fatal("worker loop unavailable during incomplete shard census")
	}
	if rec := c.record(); rec.HolderID != shardID || rec.HostPID != sharedPID || !rec.TurnOpen {
		t.Fatalf("live gs- worker settled or changed under incomplete census: %+v", rec)
	}
	if n := h.holders.opCount("launch"); n != launches {
		t.Fatalf("incomplete shard census launched duplicate: %v", h.holders.opList())
	}
	if h.holders.opCount("stop "+shardID) != 0 || h.holders.opCount("spawn ") != 1 {
		t.Fatalf("incomplete shard census touched live holder: %v", h.holders.opList())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, reason, attempt, transient := h.runner.ResolveMCPTokenContext(ctx, before.MCPToken); reason != "request canceled" || !transient || !strings.HasPrefix(attempt, "rec-") {
		t.Fatalf("live gs- token not pending during incomplete census: reason=%q attempt=%q transient=%v", reason, attempt, transient)
	}
	if len(reports.list()) != 0 {
		t.Fatalf("incomplete shard census settled work: %+v", reports.list())
	}

	// Complete the census: the same holder reattaches, restores its bearer and
	// settles the original turn exactly once.
	h.holders.mu.Lock()
	h.holders.holders[shardID] = hidden
	h.holders.mu.Unlock()
	h.holders.Scan()
	close(host.complete)
	ctx2, stop := wstestutil.WaitContext(t)
	defer stop()
	hello, _, reason, _, transient := h.runner.ResolveMCPTokenContext(ctx2, before.MCPToken)
	if reason != "" || transient || hello.Env[EnvAgentSessionKey] != before.WSKey {
		t.Fatalf("recovered gs- token mismatch: reason=%q transient=%v key=%q", reason, transient, hello.Env[EnvAgentSessionKey])
	}
	waitReplaySettled(t, h, id)
	completeRecoveryWorker(t, h, BackendAgy, shardID)
	wstestutil.Wait(t, "recovered gs- worker report", func() (bool, string) {
		list := reports.list()
		return len(list) == 1 && list[0].env.ReplyTo == AgentAddress(id) && list[0].env.Content == "held result", "reports=" + itoa(len(list))
	})
	rec := h.record(id)
	if rec.HolderID != shardID || rec.HostPID != sharedPID || rec.MCPToken != before.MCPToken {
		t.Fatalf("recovered gs- worker changed association: %+v", rec)
	}
	if n := h.holders.opCount("launch"); n != launches || h.holders.opCount("spawn ") != 1 || h.holders.opCount("stop "+shardID) != 0 {
		t.Fatalf("recovery duplicated or stopped the live holder: %v", h.holders.opList())
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
