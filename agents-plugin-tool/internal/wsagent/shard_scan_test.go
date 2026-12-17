package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A pass can end without proving absence. Keep the retry gated separately
// so publication, heartbeat, and shutdown can each run against that state.
type runnerScanHolders struct {
	*fakeHolders
	first, retry, complete chan struct{}
}

func newRunnerScanHolders(f *fakeHolders) *runnerScanHolders {
	return &runnerScanHolders{fakeHolders: f, first: make(chan struct{}), retry: make(chan struct{}), complete: make(chan struct{})}
}

func (f *runnerScanHolders) ScanForRunnerStartup() <-chan struct{} {
	f.fakeHolders.Scan()
	return f.first
}

func (f *runnerScanHolders) ScanShardsForStartup() <-chan struct{} {
	close(f.retry)
	return f.complete
}

func (f *runnerScanHolders) ListForStartup(shards bool) wsholder.Listing {
	list := f.fakeHolders.List()
	list.Holders = slices.DeleteFunc(list.Holders, func(info wsholder.Info) bool {
		return strings.HasPrefix(info.ID, "gs-") != shards
	})
	if shards {
		select {
		case <-f.complete:
		default:
			list.Incomplete = true
			list.Holders = append(list.Holders, wsholder.Info{ID: "unrelated", PID: 6123})
		}
	}
	return list
}

func restartWithShardScan(t *testing.T, h *leadHarness, host *runnerScanHolders) {
	t.Helper()
	h.opts.heartbeat = time.Hour
	h.runner = NewRunner(h.opts)
	h.runner.SetEndpoint("http://127.0.0.1:1")
	serving, published := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(published)
		h.runner.StartForPublication(nil, serving)
	}()
	t.Cleanup(func() {
		// If an assertion failed while discovery was stalled, release
		// both passes before joining the publication goroutine.
		for _, gate := range []chan struct{}{host.complete, host.first} {
			select {
			case <-gate:
			default:
				close(gate)
			}
		}
		wstestutil.WaitSignal(t, "publication joined", published)
		h.runner.Close()
	})
	wstestutil.WaitSignal(t, "publication before first shard pass", published)
	close(serving)
}

func TestShardScanLateWorkerRejoin(t *testing.T) {
	for _, backend := range []string{BackendAgy, BackendCodex} {
		t.Run(backend, func(t *testing.T) {
			h, reports := workerRecoveryHarness(t, backend, true)
			legacy, legacyHolder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			worker, old := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			h.runner.Close()
			h.holders.restart()
			const shard = "gs-late-1"
			rekeyShardWorkers(t, h, 4103, []struct {
				convID  string
				oldID   string
				shardID string
			}{{worker, old, shard}})
			before := h.record(worker)
			legacyBefore := h.record(legacy)
			launches := h.holders.opCount("launch")
			// Leave the virtual child out of both the listing and replay until
			// the retry finds its generation. Keep its original ring intact.
			h.holders.mu.Lock()
			hidden := h.holders.holders[shard]
			delete(h.holders.holders, shard)
			h.holders.mu.Unlock()
			host := newRunnerScanHolders(h.holders)
			clock := newTestClock()
			h.opts.Now = clock.Now
			h.opts.Alive = func(int) bool { return false }
			h.opts.Holders = host
			restartWithShardScan(t, h, host)
			if hello, _, ok := h.runner.ResolveMCPToken(legacyBefore.MCPToken); !ok || hello.Env[EnvAgentSessionKey] != legacyBefore.WSKey || h.record(legacy).HolderID != legacyHolder {
				t.Fatal("legacy holder or MCP identity changed before publication")
			}
			waitReplaySettled(t, h, legacy)
			completeRecoveryWorker(t, h, backend, legacyHolder)
			wstestutil.Wait(t, "legacy turn completed during stalled shard discovery", func() (bool, string) {
				mail := reports.list()
				return len(mail) == 1 && mail[0].env.ReplyTo == AgentAddress(legacy) && mail[0].env.Content == "held result", fmt.Sprintf("reports=%d", len(mail))
			})

			h.send(legacy, "follow-up before shard discovery")
			if backend == BackendCodex {
				wstestutil.Wait(t, "same Codex holder started another turn", func() (bool, string) {
					n := len(h.holders.acpInputs(legacyHolder, "turn/start"))
					return n == 2, fmt.Sprintf("turns=%d", n)
				})
				// Both workers have started a turn on this fake server.
				h.holders.out(legacyHolder, codexSyntheticEnd("t3", "follow-up", "completed"))
			} else {
				wstestutil.Wait(t, "same AGY holder started another turn", func() (bool, string) {
					n := len(agyPromptIDs(h, legacyHolder))
					return n == 2, fmt.Sprintf("prompts=%d", n)
				})
				h.holders.out(legacyHolder, string(acpMessageChunk("agy-s1", "follow-up")), agyEndTurn(h, legacyHolder, 1))
			}
			wstestutil.Wait(t, "legacy follow-up completed before shard pass", func() (bool, string) {
				mail := reports.list()
				return len(mail) == 2 && mail[1].env.ReplyTo == AgentAddress(legacy) && mail[1].env.Content == "follow-up", fmt.Sprintf("reports=%d", len(mail))
			})

			// Check both the still-running pass and the incomplete result.
			c := h.runner.conv(worker)
			if c == nil || !c.do(c.heartbeat) {
				t.Fatal("missing pending worker")
			}
			close(host.first)
			wstestutil.WaitSignal(t, "shard-only retry after incomplete pass", host.retry)
			clock.advance(workerRejoinIncompleteWait + time.Second)
			if !c.do(c.heartbeat) {
				t.Fatal("worker ended during incomplete scan")
			}
			if rec := c.record(); rec.HolderID != shard || !rec.TurnOpen || rec.HostPID != before.HostPID || h.holders.opCount("launch") != launches || len(reports.list()) != 2 {
				t.Fatalf("incomplete scan settled or replaced a virtual child: holder=%s open=%t ops=%v", rec.HolderID, rec.TurnOpen, h.holders.opList())
			}

			// A canceled request distinguishes a pending bearer from an
			// unknown or already authorized one without a global miss hook.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, _, reason, attempt, transient := h.runner.ResolveMCPTokenContext(ctx, before.MCPToken)
			if reason != "request canceled" || !strings.HasPrefix(attempt, "rec-") || !transient {
				t.Fatalf("late MCP was not pending: reason=%q attempt=%q transient=%t", reason, attempt, transient)
			}
			h.holders.mu.Lock()
			h.holders.holders[shard] = hidden
			h.holders.mu.Unlock()
			h.holders.Scan()
			close(host.complete)
			ctx, stop := wstestutil.WaitContext(t)
			defer stop()
			hello, _, reason, _, transient := h.runner.ResolveMCPTokenContext(ctx, before.MCPToken)
			if reason != "" || transient || hello.Env[EnvAgentSessionKey] != before.WSKey {
				t.Fatalf("late MCP identity not restored: reason=%q transient=%t", reason, transient)
			}
			waitReplaySettled(t, h, worker)
			if backend == BackendCodex {
				// The fake Codex server numbers turns across both workers.
				h.holders.out(shard, codexSyntheticEnd("t2", "held result", "completed"))
			} else {
				completeRecoveryWorker(t, h, backend, shard)
			}
			wstestutil.Wait(t, "late child completed original turn", func() (bool, string) {
				mail := reports.list()
				return len(mail) == 3 && mail[2].env.ReplyTo == AgentAddress(worker) && mail[2].env.Content == "held result", fmt.Sprintf("reports=%d", len(mail))
			})
			if h.holders.opCount("launch") != launches {
				t.Fatalf("duplicate launch: %v", h.holders.opList())
			}
		})
	}
}

func newShardArchiveFixture(t *testing.T) (*leadHarness, *piFixtureHolders) {
	t.Helper()
	h, pi := newPiRPCFixture(t, nil)
	h.holders.onInput = func(id string, data []byte, eof bool) {
		var req struct{ ID, Type string }
		if eof || json.Unmarshal(data, &req) != nil {
			return
		}
		body := map[string]any{"sessionId": "pi-archive", "models": []any{}, "levels": []string{"low"}}
		if req.Type == "get_state" {
			managed := pi.managedCompaction(id)
			body["wsManagedCompaction"], body["autoCompactionEnabled"] = managed, !managed
		}
		h.holders.out(id, jsonLine(map[string]any{
			"type": "response", "command": req.Type, "id": req.ID, "success": true,
			"data": body,
		}))
		if req.Type == "prompt" {
			h.holders.out(id, `{"type":"agent_start"}`, `{"type":"turn_start"}`, `{"type":"agent_settled","aborted":false}`)
		}
	}
	h.start()
	return h, pi
}

func restartWithMissingShard(t *testing.T, h *leadHarness, pi *piFixtureHolders, original string) (*runnerScanHolders, *fakeHolder) {
	t.Helper()
	h.runner.Close()
	h.holders.restart()
	h.holders.mu.Lock()
	child := h.holders.holders[original]
	delete(h.holders.holders, original)
	h.holders.mu.Unlock()

	scan := newRunnerScanHolders(h.holders)
	h.opts.Holders = struct {
		*piFixtureHolders
		startupHolderHost
	}{pi, scan}
	restartWithShardScan(t, h, scan)
	return scan, child
}

func TestShardScanArchiveDuringIncompleteDiscovery(t *testing.T) {
	h, pi := newShardArchiveFixture(t)
	id := h.lead(BackendPiRPC, LeadOptions{}).ID
	h.send(id, "before restart")
	original := h.holder(id)
	h.idle(id)
	before := h.record(id)
	scan, child := restartWithMissingShard(t, h, pi, original)
	tryArchive := func(phase string) {
		t.Helper()
		if _, err := h.runner.SetHidden(id, true); !isConflict(err) || h.state(id).Hidden {
			t.Fatalf("%s: archive should remain retryable and visible, got %v", phase, err)
		}
		if _, err := h.runner.SetHidden(id, false); err != nil {
			t.Fatal(err)
		}
		h.send(id, phase)
		if rec := h.record(id); rec.HolderID != original || rec.HostPID != before.HostPID ||
			rec.MCPToken != before.MCPToken || h.holders.opCount("launch") != 1 {
			t.Fatalf("%s: lost or replaced original binding, holder=%q ops=%v", phase, rec.HolderID, h.holders.opList())
		}
	}
	tryArchive("stalled")
	close(scan.first)
	wstestutil.WaitSignal(t, "retry after incomplete shard pass", scan.retry)
	tryArchive("incomplete")

	// A start after a failed close can also reach retirement directly.
	c := h.runner.conv(id)
	var retireErr error
	if !c.do(func() { retireErr = c.retireHolder() }) || !errors.Is(retireErr, wsholder.ErrUnknownHolderIncomplete) || h.record(id).HolderID != original {
		t.Fatalf("missing shard retired on incomplete evidence: %v", retireErr)
	}
	h.holders.set(func() { h.holders.holders[original] = child })
	h.holders.Scan()
	close(scan.complete)
	waitReplaySettled(t, h, id)
	h.idle(id)
	if got := strings.Join(h.holders.inputs(original, "prompt"), " "); !strings.Contains(got, "stalled") || !strings.Contains(got, "incomplete") {
		t.Fatal("the original Pi child did not receive both held sends")
	}

	// The inventory can change between the archive check and Stop. Both
	// stream close and the subsequent retirement must retain the binding.
	h.holders.set(func() { h.holders.stopErr = fmt.Errorf("stop: %w", wsholder.ErrUnknownHolderIncomplete) })
	if _, err := h.runner.SetHidden(id, true); !errors.Is(err, wsholder.ErrUnknownHolderIncomplete) || h.record(id).HolderID != original {
		t.Fatalf("archive lost the incomplete stop: %v", err)
	}
	h.holders.set(func() { h.holders.stopErr = nil })
	if st, err := h.runner.SetHidden(id, true); err != nil || !st.Hidden || h.record(id).HolderID != "" || holderListed(h, original) {
		t.Fatalf("archive failed to retire original: %v ops=%v", err, h.holders.opList())
	}
	if _, err := h.runner.SetHidden(id, false); err != nil {
		t.Fatal(err)
	}
	h.send(id, "after archive")
	next := h.holder(id)
	ops := h.holders.opList()
	stop := slices.Index(ops, "stop "+original)
	if next == original || stop < 0 || slices.Index(ops, "launch-shard "+next) <= stop || h.holders.opCount("launch") != 2 {
		t.Fatalf("next launch must follow original stop: %v", ops)
	}
}

func TestShardScanArchiveAttachedDuringIncompleteDiscovery(t *testing.T) {
	for _, phase := range []string{"fresh", "replaying"} {
		t.Run(phase, func(t *testing.T) {
			h, pi := newShardArchiveFixture(t)
			launch := func() (string, string) {
				t.Helper()
				id := h.lead(BackendPiRPC, LeadOptions{}).ID
				h.send(id, "start")
				holder := h.holder(id)
				h.idle(id)
				return id, holder
			}
			missing, original := launch()
			before := h.record(missing)
			var id, target string
			if phase == "replaying" {
				id, target = launch()
				// Keep the stream attached without completing its replay.
				h.holders.set(func() { h.holders.holders[target].holdFrom = 1 })
			}
			scan, _ := restartWithMissingShard(t, h, pi, original)
			close(scan.first)
			wstestutil.WaitSignal(t, "shard retry gated", scan.retry)
			if phase == "fresh" {
				id, target = launch()
			} else {
				c := h.runner.conv(id)
				var replaying bool
				if !c.do(func() { replaying = c.replaying }) || !replaying {
					t.Fatal("expected the attached child to be replaying")
				}
			}
			if _, err := h.runner.SetHidden(missing, true); !isConflict(err) {
				t.Fatalf("missing holder archive = %v, want conflict", err)
			}
			// A known ID without a current attachment is still unresolved.
			h.holders.set(func() { h.holders.holders[target].attached = false })
			if _, err := h.runner.SetHidden(id, true); !isConflict(err) || h.state(id).Hidden ||
				h.record(id).HolderID != target || h.holders.opCount("stop "+target) != 0 {
				t.Fatalf("detached target must stay bound: %v ops=%v", err, h.holders.opList())
			}
			h.holders.set(func() { h.holders.holders[target].attached = true })
			if st, err := h.runner.SetHidden(id, true); err != nil || !st.Hidden || h.record(id).HolderID != "" || holderListed(h, target) {
				t.Fatalf("attached holder archive failed: %v ops=%v", err, h.holders.opList())
			}
			if st, err := h.runner.SetHidden(id, false); err != nil || st.Hidden || h.holders.opCount("launch") != 2 {
				t.Fatalf("restore must stay lazy: %v ops=%v", err, h.holders.opList())
			}
			h.send(id, "replacement")
			next := h.holder(id)
			h.idle(id)
			ops := h.holders.opList()
			stop := slices.Index(ops, "stop "+target)
			if next == target || stop < 0 || slices.Index(ops, "launch-shard "+next) <= stop || h.holders.opCount("launch") != 3 {
				t.Fatalf("replacement must follow confirmed stop: %v", ops)
			}

			// A listed target can lose contact between admission and Stop.
			h.holders.set(func() { h.holders.stopErr = fmt.Errorf("stop: %w", wsholder.ErrUnknownHolderIncomplete) })
			if _, err := h.runner.SetHidden(id, true); !errors.Is(err, wsholder.ErrUnknownHolderIncomplete) ||
				h.state(id).Hidden || h.record(id).HolderID != next || !holderListed(h, next) {
				t.Fatalf("ambiguous stop lost visibility or binding: %v ops=%v", err, h.holders.opList())
			}
			h.holders.set(func() { h.holders.stopErr = nil })
			if st, err := h.runner.SetHidden(id, true); err != nil || !st.Hidden || h.record(id).HolderID != "" || holderListed(h, next) {
				t.Fatalf("retirement retry failed: %v ops=%v", err, h.holders.opList())
			}
			if rec := h.record(missing); h.state(missing).Hidden || rec.HolderID != original || rec.HostPID != before.HostPID ||
				rec.MCPToken != before.MCPToken || h.holders.opCount("launch") != 3 {
				t.Fatalf("missing lead lost visibility or binding: holder=%q ops=%v", rec.HolderID, h.holders.opList())
			}
		})
	}
}

func TestShardScanRunnerShutdown(t *testing.T) {
	for _, pass := range []string{"initial", "retry"} {
		t.Run(pass, func(t *testing.T) {
			h := newLeadHarness(t)
			host := newRunnerScanHolders(h.holders)
			h.opts.Holders = host
			restartWithShardScan(t, h, host)
			if pass == "retry" {
				close(host.first)
				wstestutil.WaitSignal(t, "second shard pass entered", host.retry)
			}
			done := make(chan struct{})
			go func() { defer close(done); h.runner.Close() }()
			wstestutil.WaitSignal(t, "runner joined without shard result", done)
		})
	}
}

// The two unowned reservations bracket the launch in List order. Stopping
// the first proves the sweep has already sampled the conversation records,
// and stopping the second proves it has made the ownership decision.
func TestShardScanOrphanSweepDuringLaunch(t *testing.T) {
	var scan *runnerScanHolders
	h, _, shards, _ := newAgyShardHarness(t, true, func(opts *Options) {
		host := opts.Holders.(*shardFakeHolders)
		scan = newRunnerScanHolders(host.fakeHolders)
		opts.Holders = struct {
			*runnerScanHolders
			wsholder.ShardHost
		}{scan, host}
	})
	wstestutil.WaitSignal(t, "initial publication", h.runner.rejoined)
	orphan := func() string {
		t.Helper()
		id, err := shards.LaunchShard(wsholder.LaunchSpec{Session: []byte(`{"kind":"agent-worker","reply_id":"orphan"}`)}, wsholder.ShardKey{Harness: BackendAgy})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := orphan()
	entered, release := make(chan struct{}), make(chan struct{}, 1)
	defer close(release)
	shards.set(func() {
		shards.onSpawn = func(string, wsholder.SpawnSpec) {
			close(entered)
			<-release
		}
	})
	caller := verifiedLeadCaller(leadParent.ReplyID, h.root, BackendAgy, h.opts.Config)
	res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: BackendAgy + ".small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(res.Address)
	wstestutil.WaitSignal(t, "new shard reserved before spawn reply", entered)
	launches := shards.launches()
	if len(launches) != 2 || h.runner.conv(id).record().HolderID != "" {
		t.Fatal("expected an unrecorded shard reservation")
	}
	child := launches[1].holderID
	last := orphan()
	close(scan.complete)
	close(scan.first)
	waitStop := func(holder string) {
		t.Helper()
		wstestutil.Wait(t, "orphan sweep stopped "+holder, func() (bool, string) {
			return shards.opCount("stop "+holder) == 1, fmt.Sprint(shards.opList())
		})
	}
	waitStop(first)
	release <- struct{}{}
	waitStop(last)
	if shards.opCount("stop "+child) != 0 || h.record(id).HolderID != child {
		t.Fatalf("sweep took the new reservation: %v", shards.opList())
	}
	wstestutil.Wait(t, "fresh child processed prompt", func() (bool, string) {
		return len(agyPromptIDs(h, child)) == 1, fmt.Sprint(shards.opList())
	})
}
