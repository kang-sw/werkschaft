package wsagent

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHeldWorkerLaunchFailureHasNoDirectFallback(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, backend)
			// Steady state, after the startup scan's own kicks
			// (holdersScanned). A start failing between markScanned and
			// those kicks is TestHeldWorkerStartFailureInScanWindowStartsOnce.
			wait(t, "initial scan", h.runner.rejoined)
			h.holders.set(func() { h.holders.spawnErr = errors.New("fixture holder launch refused") })
			caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
			if backend == BackendAgy {
				// agy admits workers from an agy session alone.
				caller = verifiedLeadCaller(leadParent.ReplyID, h.root, BackendAgy, h.opts.Config)
			}
			child, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: backend + ".small", Authority: "workdir-write"})
			if err != nil {
				t.Fatal(err)
			}
			id := agentID(child.Address)
			eventually(t, "holder refusal settles", func() bool { return strings.Contains(h.state(id).Error, "fixture holder launch refused") })
			if h.state(id).Process || h.record(id).HolderID != "" || h.holders.opCount("launch") != 1 || h.holders.opCount("spawn") != 1 {
				t.Fatalf("failed launch left a process: %v", h.holders.opList())
			}
		})
	}
}

// spawnScanWindowWorker spawns a held worker of backend from the harness
// lead, with the caller each backend admits.
func spawnScanWindowWorker(t *testing.T, h *leadHarness, backend string) string {
	t.Helper()
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	if backend == BackendAgy {
		// agy admits workers from an agy session alone.
		caller = verifiedLeadCaller(leadParent.ReplyID, h.root, BackendAgy, h.opts.Config)
	}
	child, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: backend + ".small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	return agentID(child.Address)
}

// failStartInScanWindow holds the startup goroutine between markScanned and
// the startup scan's processless kicks, spawns a worker whose holder launch
// fails inside that window, waits for that one failure to settle and be
// reported, then lets the scan run to its end.
func failStartInScanWindow(t *testing.T, backend string) (*leadHarness, *reports, string) {
	t.Helper()
	return failStartInScanWindowWith(t, backend, nil, nil)
}

// failStartInScanWindowWith is failStartInScanWindow with hooks: setup
// runs before the runner starts, and inWindow on the failed worker after
// its failure is reported, before the scan's reconcile pass runs.
func failStartInScanWindowWith(t *testing.T, backend string, setup func(*leadHarness), inWindow func(*leadHarness, string)) (*leadHarness, *reports, string) {
	t.Helper()
	h, got := newWorkerRecoveryHarness(t, backend)
	if setup != nil {
		setup(h)
	}
	entered, release := h.gateScanned()
	t.Cleanup(release)
	h.holders.set(func() { h.holders.spawnErr = errors.New("fixture holder launch refused") })
	h.startAt("http://127.0.0.1:1")
	wait(t, "the window after markScanned", entered)
	id := spawnScanWindowWorker(t, h, backend)
	wstestutil.Wait(t, "the failed start's report", func() (bool, string) {
		st := h.state(id)
		return strings.Contains(st.Error, "fixture holder launch refused") && len(got.list()) == 1,
			fmt.Sprintf("error=%q reports=%d ops=%v", st.Error, len(got.list()), h.holders.opList())
	})
	h.quiesce(id)
	if inWindow != nil {
		inWindow(h, id)
	}
	release()
	wait(t, "the startup scan", h.runner.rejoined)
	h.quiesce(id)
	return h, got, id
}

// failedStartStamp reads, on the conversation's loop, its failedStart (nil
// when unset) and its current input stamp.
func failedStartStamp(t *testing.T, h *leadHarness, id string) (*inputStamp, inputStamp) {
	t.Helper()
	c := h.runner.conv(id)
	var failed *inputStamp
	var current inputStamp
	if c == nil || !c.do(func() {
		c.mu.Lock()
		if c.failedStart != nil {
			stamp := *c.failedStart
			failed = &stamp
		}
		current = c.inputStampLocked()
		c.mu.Unlock()
	}) {
		t.Fatal("the conversation's loop is gone")
	}
	return failed, current
}

// TestHeldWorkerStartFailureInScanWindowStartsOnce: a start that fails
// between markScanned and the startup scan's kick settles one failure, and
// the scan's processless kick does not start it again; its input stays held
// for a later retry.
func TestHeldWorkerStartFailureInScanWindowStartsOnce(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, got, id := failStartInScanWindow(t, backend)
			if h.holders.opCount("launch") != 1 || h.holders.opCount("spawn") != 1 {
				t.Fatalf("the scan started the failed spawn again: %v", h.holders.opList())
			}
			if n := len(got.list()); n != 1 {
				t.Fatalf("parent got %d failure reports for one spawn: %+v", n, got.list())
			}
			if st := h.state(id); st.Process || st.Held == 0 || !strings.Contains(st.Error, "fixture holder launch refused") {
				t.Fatalf("failed start must hold its input visibly: %+v", st)
			}
		})
	}
}

// TestHeldWorkerInputAfterScanWindowFailureStartsOnce: new input after a
// start failure the scan skipped retries the start, once.
func TestHeldWorkerInputAfterScanWindowFailureStartsOnce(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, _, id := failStartInScanWindow(t, backend)
			if failed, current := failedStartStamp(t, h, id); failed == nil || *failed != current {
				t.Fatalf("after the settled failure failedStart = %+v, want the input stamp %+v", failed, current)
			}
			h.holders.set(func() { h.holders.spawnErr = nil })
			if _, err := h.runner.Deliver(id, Delivery{From: "senderreplyid", Text: "retry"}); err != nil {
				t.Fatal(err)
			}
			h.holder(id)
			h.quiesce(id)
			if h.holders.opCount("launch") != 2 || h.holders.opCount("spawn") != 2 {
				t.Fatalf("new input must retry the start once: %v", h.holders.opList())
			}
			if failed, _ := failedStartStamp(t, h, id); failed != nil {
				t.Fatalf("the installed retry left failedStart = %+v", failed)
			}
		})
	}
}

// TestHeldWorkerInputDivergedInScanWindowRetriesOnce: input counted after a
// start failure in the scan window, before the scan's kick, makes the
// conversation's stamp differ from failedStart, so the scan's processless
// kick retries the start, once.
func TestHeldWorkerInputDivergedInScanWindowRetriesOnce(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, got, id := failStartInScanWindowWith(t, backend, nil, func(h *leadHarness, id string) {
				c := h.runner.conv(id)
				var skip bool
				// A Send's count, on the loop and without its wake: only the
				// scan's kick can start the retry.
				if !c.do(func() {
					stampInput(c)
					skip = c.scanSkipsFailedStart()
				}) {
					t.Fatal("the conversation's loop is gone")
				}
				if failed, current := failedStartStamp(t, h, id); skip || failed == nil || *failed == current {
					t.Fatalf("diverged input: skip=%v failedStart=%+v stamp=%+v", skip, failed, current)
				}
				h.holders.set(func() { h.holders.spawnErr = nil })
			})
			h.holder(id)
			h.quiesce(id)
			if h.holders.opCount("launch") != 2 || h.holders.opCount("spawn") != 2 {
				t.Fatalf("the scan must retry the diverged start once: %v", h.holders.opList())
			}
			if n := len(got.list()); n != 1 {
				t.Fatalf("parent got %d failure reports for one failed start: %+v", n, got.list())
			}
		})
	}
}

// TestHeldWorkerStartFailureBeforeShardPassStartsOnce: on a split holder
// host the shard pass (startupScope shardStartup) asks only conversations
// whose record names a gs- holder; its processless kick honors failedStart
// as the non-shard pass does. The failed worker's record is bound to a gs-
// holder ID in the window so the shard pass, not the non-shard pass, is the
// one that reaches it.
func TestHeldWorkerStartFailureBeforeShardPassStartsOnce(t *testing.T) {
	t.Parallel()
	var host *runnerScanHolders
	h, got, id := failStartInScanWindowWith(t, BackendClaude, func(h *leadHarness) {
		host = newRunnerScanHolders(h.holders)
		h.opts.Holders = host
		t.Cleanup(func() {
			for _, gate := range []chan struct{}{host.complete, host.first} {
				select {
				case <-gate:
				default:
					close(gate)
				}
			}
		})
	}, func(h *leadHarness, id string) {
		c := h.runner.conv(id)
		if !c.do(func() { c.update(func(rec *Record) { rec.HolderID = "gs-shard1-1" }) }) {
			t.Fatal("the conversation's loop is gone")
		}
	})
	if h.holders.opCount("spawn") != 1 {
		t.Fatalf("the non-shard pass started the shard conversation: %v", h.holders.opList())
	}
	// The guard's log line counts the scan visits that honored failedStart,
	// so the shard pass is shown to have reached this conversation rather
	// than having skipped it by scope.
	const skipped = "startup scan: not restarting a failed start"
	before := strings.Count(h.log.String(), skipped)
	h.runner.startupMu.Lock()
	shardDone := h.runner.shardStartupDone
	h.runner.startupMu.Unlock()
	// A complete shard listing: an incomplete one returns before the kick.
	close(host.complete)
	close(host.first)
	wait(t, "the shard pass", shardDone)
	h.quiesce(id)
	if h.holders.opCount("launch") != 1 || h.holders.opCount("spawn") != 1 {
		t.Fatalf("the shard pass started the failed spawn again: %v", h.holders.opList())
	}
	if n := strings.Count(h.log.String(), skipped) - before; n != 1 {
		t.Fatalf("the shard pass honored failedStart %d times, want 1", n)
	}
	if n := len(got.list()); n != 1 {
		t.Fatalf("parent got %d failure reports for one spawn: %+v", n, got.list())
	}
	if failed, current := failedStartStamp(t, h, id); failed == nil || *failed != current {
		t.Fatalf("after the shard pass failedStart = %+v, want the input stamp %+v", failed, current)
	}
}

// TestHeldWorkerStartDeferredToScanLaunchesOnce: a start the scan gate put
// off (no failure) is launched by the startup scan's kick, once.
func TestHeldWorkerStartDeferredToScanLaunchesOnce(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, got := newWorkerRecoveryHarness(t, backend)
			entered, release := h.gateScan()
			defer release()
			h.startAt("http://127.0.0.1:1")
			wait(t, "blocked holder scan", entered)
			id := spawnScanWindowWorker(t, h, backend)
			h.quiesce(id)
			if h.holders.opCount("spawn") != 0 {
				t.Fatalf("started before the scan: %v", h.holders.opList())
			}
			release()
			wait(t, "the startup scan", h.runner.rejoined)
			h.holder(id)
			h.quiesce(id)
			if h.holders.opCount("launch") != 1 || h.holders.opCount("spawn") != 1 {
				t.Fatalf("the scan must launch the deferred start once: %v", h.holders.opList())
			}
			if n := len(got.list()); n != 0 {
				t.Fatalf("deferred start reported %d results: %+v", n, got.list())
			}
		})
	}
}

func TestHeldWorkerInterruptKeepsHolderAndCloseRevokesIt(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, backend)
			id, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			before := h.record(id)
			if _, _, err := h.runner.Interrupt(id); err != nil {
				t.Fatal(err)
			}
			h.quiesce(id)
			if h.record(id).HolderID != holder || h.holders.opCount("stop") != 0 {
				t.Fatal("turn interrupt ended the holder")
			}
			if _, err := h.runner.CloseConversation(id); err != nil {
				t.Fatal(err)
			}
			eventually(t, "worker close ends holder", func() bool { return h.holders.opCount("stop "+holder) == 1 })
			if rec := h.record(id); rec.HolderID != "" || rec.HandedOffAt != "" || rec.Capability != "" || rec.MCPToken != "" {
				t.Fatal("close retained holder fence or tokens")
			}
			if before.MCPToken != "" {
				if _, _, ok := h.runner.ResolveMCPToken(before.MCPToken); ok {
					t.Fatal("closed token still resolves")
				}
			}
		})
	}
}

func TestPrunedWorkerHolderIsSwept(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	holder := h.holders.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendCodex, ReplyID: "pruned-child"})
	h.start()
	wait(t, "orphan sweep", h.runner.rejoined)
	if h.holders.opCount("stop "+holder) != 1 {
		t.Fatalf("unowned worker holder remains: %v", h.holders.opList())
	}
}

func TestHeldWorkerMailWaitsForReplacementReconciliation(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, got := workerRecoveryHarness(t, backend)
			id, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			first := h.record(id).TurnMark
			h.runner.Close()
			h.holders.restart()
			completeRecoveryWorker(t, h, backend, holder)
			entered, release := h.gateScan()
			defer release()
			h.startAt("http://127.0.0.1:1")
			wait(t, "blocked holder scan", entered)
			if _, err := h.runner.Deliver(id, Delivery{From: "senderreplyid", Text: "queued follow-up"}); err != nil {
				t.Fatal(err)
			}
			h.quiesce(id)
			if rec := h.record(id); rec.TurnMark != first || h.holders.opCount("spawn") != 1 {
				t.Fatal("queued mail ran before reconciliation")
			}
			release()
			wstestutil.Wait(t, "queued mail wakes same holder", func() (bool, string) {
				rec := h.record(id)
				return rec.TurnOpen && rec.TurnMark > first, fmt.Sprintf("rec=%+v", rec)
			})
			rec := h.record(id)
			if rec.HolderID != holder || h.holders.opCount("spawn") != 1 {
				t.Fatal("queued mail replaced the surviving worker")
			}
			if rec.LastTurn == nil || rec.LastTurn.Mark != first || rec.LastTurn.Result.Status != TurnDone {
				t.Fatalf("Turn 1 durable status = %+v, want mark %d status %q", rec.LastTurn, first, TurnDone)
			}
			if st := h.state(id); st.Holding {
				t.Fatalf("restarted worker holding = %+v", st)
			}
			all := got.list()
			mails := got.lead()
			if len(all) != 1 || len(mails) != 1 {
				t.Fatalf("replacement child mail = %+v (lead=%+v)", all, mails)
			}
			if mail := mails[0]; mail.recipient != leadParent.ReplyID || mail.env.From != "" || mail.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || mail.env.Content != "held result" || mail.hold != nil {
				t.Fatalf("replacement child mail = %+v", mail)
			}
		})
	}
}
