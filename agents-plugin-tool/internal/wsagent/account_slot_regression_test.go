package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

func setupSlotRegressionLead(t *testing.T) (*Runner, *slotTestBackend, string, string, string) {
	t.Helper()
	root := t.TempDir()
	home := t.TempDir()
	defaultCodex := filepath.Join(home, ".codex")
	slotBDir := filepath.Join(t.TempDir(), "codex-slot-b")
	if err := os.MkdirAll(defaultCodex, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(slotBDir, 0o700); err != nil {
		t.Fatal(err)
	}
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendCodex, Label: "B", ConfigDir: slotBDir}); err != nil {
		t.Fatal(err)
	}
	b := &slotTestBackend{}
	runner, id := newSlotTestRunner(t, root, wsconfig.CompactionModeWS, reg, home, b)
	if _, err := runner.Send(id, "warm turn"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "warm turn", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p1 := b.latest()
	p1.events <- Event{SessionID: "sid-init"}
	p1.events <- Event{TurnStart: true}
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "idle with sid-init", func() bool {
		c := runner.conv(id)
		var idle bool
		c.do(func() { idle = !c.turn && c.rec.SessionID == "sid-init" })
		return idle
	})
	return runner, b, id, defaultCodex, slotBDir
}

func countRingCompactEntries(t *testing.T, dir string) (succeeded, failed int) {
	t.Helper()
	page, err := wslive.ReadRingPage(filepath.Join(dir, "ring"), "", wslive.RingHistoryCap)
	if err != nil {
		t.Fatalf("read ring: %v", err)
	}
	for _, r := range page.Records {
		if r.Kind != wslive.RingCompact {
			continue
		}
		if r.CompactFailed {
			failed++
		} else {
			succeeded++
		}
	}
	return succeeded, failed
}

// TestAccountSlotPath2bStartFailureUnwindsCompacting verifies Finding 1:
// when Path 2b rotateExternalSession fails after emitting CompactStart,
// c.compacting/c.compactOrigin/c.cmpActive are unwound cleanly via
// CompactFailed so subsequent slot switches and turns are never wedged.
func TestAccountSlotPath2bStartFailureUnwindsCompacting(t *testing.T) {
	runner, b, id, _, slotBDir := setupSlotRegressionLead(t)

	// Fail the first Path 2b start (no auth in slotBDir so 2a preflight fails
	// and falls straight into Path 2b).
	var failOnce atomic.Bool
	failOnce.Store(true)
	b.mu.Lock()
	b.onStart = func(spec StartSpec) (Process, error) {
		if failOnce.CompareAndSwap(true, false) {
			return nil, errors.New("simulated 2b start failure")
		}
		return b.wsCompactBackend.Start(context.Background(), spec)
	}
	b.mu.Unlock()

	_, err := runner.SwitchConversationAccountSlotNow(id, "slot-b")
	if err == nil || !strings.Contains(err.Error(), "simulated 2b start failure") {
		t.Fatalf("expected simulated 2b start failure, got %v", err)
	}

	c := runner.conv(id)
	var compacting, compactCmd, cmpActive bool
	var compactOrigin, pendingSlot string
	c.do(func() {
		compacting = c.compacting
		compactCmd = c.compactCommand
		cmpActive = c.cmpActive
		compactOrigin = c.compactOrigin
		pendingSlot = c.rec.PendingAccountSlotID
	})
	if compacting || compactCmd || cmpActive || compactOrigin != "" {
		t.Fatalf("compaction state stranded after failed 2b switch: compacting=%v compactCmd=%v cmpActive=%v origin=%q",
			compacting, compactCmd, cmpActive, compactOrigin)
	}
	if pendingSlot != "" {
		t.Fatalf("pending slot not restored after failed 2b switch: %q", pendingSlot)
	}
	succeeded, failed := countRingCompactEntries(t, c.dir)
	if succeeded != 0 || failed != 1 {
		t.Fatalf("ring compact entries = (succeeded=%d failed=%d), want (0, 1)", succeeded, failed)
	}

	// Retry the slot switch now that start succeeds: must NOT return 409 conversation_busy.
	res, err := runner.SwitchConversationAccountSlotNow(id, "slot-b")
	if err != nil {
		t.Fatalf("retry SwitchConversationAccountSlotNow failed: %v", err)
	}
	if res.Mode != "rotated_2b" || res.AccountSlotID != "slot-b" {
		t.Fatalf("retry result = %+v, want rotated_2b on slot-b", res)
	}
	allStarts, _, _ := b.snapshot()
	if got := allStarts[len(allStarts)-1].AccountConfigDir; got != slotBDir {
		t.Fatalf("retried 2b start config dir = %q, want %q", got, slotBDir)
	}

	// Subsequent user turn must succeed cleanly.
	pNext := b.latest()
	if _, err := runner.Send(id, "after recovery"); err != nil {
		t.Fatalf("send after recovery: %v", err)
	}
	waitWSCompact(t, "post-recovery prompt delivered", func() bool {
		sends, _ := pNext.sent()
		return len(sends) == 1
	})
	pNext.events <- Event{TurnStart: true}
	pNext.events <- Event{TurnEnd: true}
	waitWSCompact(t, "post-recovery turn settled", func() bool {
		var idle bool
		c.do(func() { idle = !c.turn })
		return idle
	})
}

// TestFallbackSlot2aTo2bFailureUnwindsCompacting verifies Finding 1 for the
// fallbackSlot2aTo2b path: a start error during 2a->2b fallback unwinds
// c.compacting and allows a subsequent slot switch and turn to succeed.
func TestFallbackSlot2aTo2bFailureUnwindsCompacting(t *testing.T) {
	runner, b, id, defaultCodex, slotBDir := setupSlotRegressionLead(t)

	// Prepare valid auth and rollout so initial SwitchConversationAccountSlotNow
	// takes Path 2a and arms slot2aVerifyPending.
	rolloutDir := filepath.Join(defaultCodex, "sessions", "2026", "11", "28")
	if err := os.MkdirAll(rolloutDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rolloutDir, "rollout-2026-11-28-sid-init.jsonl"), []byte(`{"type":"session_meta"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slotBDir, "auth.json"), []byte(`{"tokens":{"access_token":"tok-slot-b"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := runner.SwitchConversationAccountSlotNow(id, "slot-b")
	if err != nil || res.Mode != "restarted_2a" {
		t.Fatalf("initial 2a switch = (%+v, %v), want restarted_2a", res, err)
	}

	// Fail the first 2b fallback start, then allow subsequent starts.
	var failOnce atomic.Bool
	failOnce.Store(true)
	b.mu.Lock()
	b.onStart = func(spec StartSpec) (Process, error) {
		if failOnce.CompareAndSwap(true, false) {
			return nil, errors.New("simulated 2b fallback start failure")
		}
		return b.wsCompactBackend.Start(context.Background(), spec)
	}
	b.mu.Unlock()

	p2 := b.latest()
	if _, err := runner.Send(id, "trigger 2a rejection"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "post-resume prompt sent", func() bool {
		sends, _ := p2.sent()
		return len(sends) == 1
	})
	p2.events <- Event{TurnStart: true}
	p2.events <- Event{
		TurnEnd:      true,
		TurnError:    "session belongs to another account",
		TurnErrorVal: &CodexRPCError{Code: -32600, HasCode: true, Info: "unauthorized", Message: "session belongs to another account"},
	}

	c := runner.conv(id)
	waitWSCompact(t, "fallback failure unwound", func() bool {
		_, failed := countRingCompactEntries(t, c.dir)
		return failed == 1
	})
	var compacting, compactCmd, cmpActive bool
	var compactOrigin string
	c.do(func() {
		compacting = c.compacting
		compactCmd = c.compactCommand
		cmpActive = c.cmpActive
		compactOrigin = c.compactOrigin
	})
	if compacting || compactCmd || cmpActive || compactOrigin != "" {
		t.Fatalf("compaction state stranded after failed fallbackSlot2aTo2b: compacting=%v compactCmd=%v cmpActive=%v origin=%q",
			compacting, compactCmd, cmpActive, compactOrigin)
	}

	// Subsequent turn must start cleanly on slot-b (not blocked by c.compacting).
	if _, err := runner.Send(id, "recovery turn"); err != nil {
		t.Fatalf("send after fallback failure: %v", err)
	}
	waitWSCompact(t, "recovery process started", func() bool {
		p := b.latest()
		if p == nil || p == p2 {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p3 := b.latest()
	p3.events <- Event{TurnStart: true}
	p3.events <- Event{TurnEnd: true}
	waitWSCompact(t, "recovery turn settled", func() bool {
		var idle bool
		c.do(func() { idle = !c.turn })
		return idle
	})
}

// TestCompactIdleRotateFailureEmitsSingleCompactFailed verifies compactIdle
// preserves its failure semantics without double-emitting CompactFailed when
// rotateExternalSession fails after emitting CompactStart.
func TestCompactIdleRotateFailureEmitsSingleCompactFailed(t *testing.T) {
	runner, b, id, _, _ := setupSlotRegressionLead(t)

	var failOnce atomic.Bool
	failOnce.Store(true)
	b.mu.Lock()
	b.onStart = func(spec StartSpec) (Process, error) {
		if failOnce.CompareAndSwap(true, false) {
			return nil, errors.New("simulated compact start failure")
		}
		return b.wsCompactBackend.Start(context.Background(), spec)
	}
	b.mu.Unlock()

	c := runner.conv(id)
	req := &compactRequest{
		resume:      false,
		triggerPath: "test_compact_idle_fail",
		lead:        emptyWorkerSummary(),
	}
	c.do(func() {
		c.compactPending = req
		c.compactIdle()
	})
	if req.err == nil || !strings.Contains(req.err.Error(), "simulated compact start failure") {
		t.Fatalf("compactIdle req.err = %v, want simulated compact start failure", req.err)
	}
	var compacting, compactCmd, cmpActive bool
	c.do(func() {
		compacting = c.compacting
		compactCmd = c.compactCommand
		cmpActive = c.cmpActive
	})
	if compacting || compactCmd || cmpActive {
		t.Fatalf("compaction state not cleared: compacting=%v compactCmd=%v cmpActive=%v", compacting, compactCmd, cmpActive)
	}
	succeeded, failed := countRingCompactEntries(t, c.dir)
	if succeeded != 0 || failed != 1 {
		t.Fatalf("ring compact entries = (succeeded=%d failed=%d), want (0, 1)", succeeded, failed)
	}
}

// TestAccountSlotParkUnparkRaces verifies parked-child account slot semantics:
//  1. QueueHarnessAccountSlot performs ZERO disk writes to parked children's
//     agent.json files, and unparking lazily adopts the latest switched slot
//     safely under concurrent QueueHarnessAccountSlot calls (-race).
//  2. Explicit per-session overrides (QueueConversationAccountSlot) survive
//     park/unpark when no newer harness switch occurred, while a subsequent
//     harness switch overrides on unpark (last write wins).
//  3. Concurrent park during QueueConversationAccountSlot,
//     SwitchConversationAccountSlotNow, and QueueHarnessAccountSlot never
//     returns spurious errClosed or silently drops the child once woken.
func TestAccountSlotParkUnparkRaces(t *testing.T) {
	t.Run("zero_disk_writes_for_parked_children_and_unpark_adopts_latest", func(t *testing.T) {
		slotADir := filepath.Join(t.TempDir(), "slot-a")
		slotBDir := filepath.Join(t.TempDir(), "slot-b")
		if err := os.MkdirAll(slotADir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(slotBDir, 0o700); err != nil {
			t.Fatal(err)
		}
		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)

		h, _ := agentHarness(t, func(o *Options) {
			o.ParkIdleChildren = true
			o.AccountSlots = reg
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work-a", Tier: "small", Authority: "read-only"})
		bID, bp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work-b", Tier: "small", Authority: "read-only"})
		backend := h.record(a).Backend
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: backend, Label: "A", ConfigDir: slotADir}); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: backend, Label: "B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		ap.reply("done a1")
		bp.reply("done b1")
		eventually(t, "turns settled", func() bool {
			ra, rb := h.record(a), h.record(bID)
			return ra.LastTurn != nil && !ra.TurnOpen && rb.LastTurn != nil && !rb.TurnOpen
		})
		h.asleep(a)
		h.asleep(bID)
		eventually(t, "both children parked", func() bool {
			return h.runner.isParked(a) && !h.runner.residentConv(a) &&
				h.runner.isParked(bID) && !h.runner.residentConv(bID)
		})

		// Snapshot parked agent.json files before harness slot switches.
		aPath := recordPath(wsdashboard.SessionDir(h.dir, a))
		bPath := recordPath(wsdashboard.SessionDir(h.dir, bID))
		aRawBefore, err := os.ReadFile(aPath)
		if err != nil {
			t.Fatalf("read parked a agent.json: %v", err)
		}
		bRawBefore, err := os.ReadFile(bPath)
		if err != nil {
			t.Fatalf("read parked b agent.json: %v", err)
		}
		aStatBefore, err := os.Stat(aPath)
		if err != nil {
			t.Fatalf("stat parked a agent.json: %v", err)
		}
		bStatBefore, err := os.Stat(bPath)
		if err != nil {
			t.Fatalf("stat parked b agent.json: %v", err)
		}

		// Two harness slot switches must perform ZERO disk writes to parked children.
		if _, _, err := h.runner.QueueHarnessAccountSlot(backend, "slot-a"); err != nil {
			t.Fatalf("QueueHarnessAccountSlot(slot-a): %v", err)
		}
		if _, _, err := h.runner.QueueHarnessAccountSlot(backend, "slot-b"); err != nil {
			t.Fatalf("QueueHarnessAccountSlot(slot-b): %v", err)
		}
		aRawAfter, err := os.ReadFile(aPath)
		if err != nil {
			t.Fatalf("read parked a after fan-out: %v", err)
		}
		bRawAfter, err := os.ReadFile(bPath)
		if err != nil {
			t.Fatalf("read parked b after fan-out: %v", err)
		}
		aStatAfter, err := os.Stat(aPath)
		if err != nil {
			t.Fatalf("stat parked a after fan-out: %v", err)
		}
		bStatAfter, err := os.Stat(bPath)
		if err != nil {
			t.Fatalf("stat parked b after fan-out: %v", err)
		}
		if string(aRawAfter) != string(aRawBefore) || !aStatAfter.ModTime().Equal(aStatBefore.ModTime()) {
			t.Fatalf("QueueHarnessAccountSlot wrote parked child a agent.json on disk")
		}
		if string(bRawAfter) != string(bRawBefore) || !bStatAfter.ModTime().Equal(bStatBefore.ModTime()) {
			t.Fatalf("QueueHarnessAccountSlot wrote parked child b agent.json on disk")
		}
		if !h.runner.isParked(a) || !h.runner.isParked(bID) {
			t.Fatalf("QueueHarnessAccountSlot must leave parked children parked")
		}

		// Unpark a concurrently with another fan-out; both memory and disk must
		// converge on the winning slot with zero races.
		var wg sync.WaitGroup
		wg.Add(2)
		var unparked *conv
		var fanErr error
		go func() {
			defer wg.Done()
			unparked = h.runner.unpark(a)
		}()
		go func() {
			defer wg.Done()
			_, _, fanErr = h.runner.QueueHarnessAccountSlot(backend, "slot-b")
		}()
		wg.Wait()
		if fanErr != nil {
			t.Fatalf("concurrent QueueHarnessAccountSlot(slot-b): %v", fanErr)
		}
		if unparked == nil {
			t.Fatal("unpark(a) returned nil")
		}
		memRec := h.runner.conv(a).record()
		if memRec.AccountSlotID != "slot-b" && memRec.PendingAccountSlotID != "slot-b" {
			t.Fatalf("unparked a memory slot = (active=%q pending=%q), want slot-b", memRec.AccountSlotID, memRec.PendingAccountSlotID)
		}
		diskRec, err := readRecord(wsdashboard.SessionDir(h.dir, a))
		if err != nil {
			t.Fatalf("readRecord(a): %v", err)
		}
		if diskRec.AccountSlotID != "slot-b" && diskRec.PendingAccountSlotID != "slot-b" {
			t.Fatalf("unparked a disk slot = (active=%q pending=%q), want slot-b", diskRec.AccountSlotID, diskRec.PendingAccountSlotID)
		}

		// Child b is STILL parked and untouched on disk until woken.
		bRawStill, err := os.ReadFile(bPath)
		if err != nil {
			t.Fatalf("read parked b: %v", err)
		}
		if string(bRawStill) != string(bRawBefore) || !h.runner.isParked(bID) {
			t.Fatalf("child b should remain parked and untouched until woken")
		}
		if c := h.runner.unpark(bID); c == nil {
			t.Fatal("unpark(b) returned nil")
		}
		bRec := h.runner.conv(bID).record()
		if bRec.AccountSlotID != "slot-b" && bRec.PendingAccountSlotID != "slot-b" {
			t.Fatalf("unparked b slot = (active=%q pending=%q), want slot-b", bRec.AccountSlotID, bRec.PendingAccountSlotID)
		}
	})

	t.Run("per_session_override_survives_park_unpark_until_newer_fanout", func(t *testing.T) {
		slotADir := filepath.Join(t.TempDir(), "slot-a")
		slotBDir := filepath.Join(t.TempDir(), "slot-b")
		_ = os.MkdirAll(slotADir, 0o700)
		_ = os.MkdirAll(slotBDir, 0o700)
		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)

		h, _ := agentHarness(t, func(o *Options) {
			o.ParkIdleChildren = true
			o.AccountSlots = reg
			o.heartbeat = 10 * time.Millisecond
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
		backend := h.record(a).Backend
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: backend, Label: "A", ConfigDir: slotADir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: backend, Label: "B", ConfigDir: slotBDir})
		ap.reply("done 1")
		eventually(t, "turn 1 settled", func() bool {
			rec := h.record(a)
			return rec.LastTurn != nil && !rec.TurnOpen
		})
		h.asleep(a)
		eventually(t, "child parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })

		// Harness switch to slot-a while parked, then explicit per-session queue to slot-b.
		if _, _, err := h.runner.QueueHarnessAccountSlot(backend, "slot-a"); err != nil {
			t.Fatalf("QueueHarnessAccountSlot(slot-a): %v", err)
		}
		if _, err := h.runner.QueueConversationAccountSlot(a, "slot-b"); err != nil {
			t.Fatalf("QueueConversationAccountSlot(slot-b): %v", err)
		}
		diskRec, err := readRecord(wsdashboard.SessionDir(h.dir, a))
		if err != nil {
			t.Fatalf("readRecord: %v", err)
		}
		if diskRec.PendingAccountSlotID != "slot-b" {
			t.Fatalf("disk PendingAccountSlotID = %q, want slot-b", diskRec.PendingAccountSlotID)
		}

		// Wait for child to re-park, then unpark with NO new harness switch:
		// explicit per-session slot-b must survive intact (not clobbered by older slot-a).
		eventually(t, "child re-parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })
		if c := h.runner.unpark(a); c == nil {
			t.Fatal("unpark after explicit override returned nil")
		}
		if got := h.runner.conv(a).record().PendingAccountSlotID; got != "slot-b" {
			t.Fatalf("explicit per-session slot clobbered across park/unpark: got %q, want slot-b", got)
		}

		// Re-park, then issue a NEWER harness switch to slot-a -> unpark adopts slot-a.
		eventually(t, "child re-parked again", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })
		if _, _, err := h.runner.QueueHarnessAccountSlot(backend, "slot-a"); err != nil {
			t.Fatalf("newer QueueHarnessAccountSlot(slot-a): %v", err)
		}
		if c := h.runner.unpark(a); c == nil {
			t.Fatal("unpark after newer fan-out returned nil")
		}
		gotRec := h.runner.conv(a).record()
		if gotRec.AccountSlotID != "slot-a" && gotRec.PendingAccountSlotID != "slot-a" {
			t.Fatalf("unparked after newer fan-out = (active=%q pending=%q), want slot-a",
				gotRec.AccountSlotID, gotRec.PendingAccountSlotID)
		}
	})

	t.Run("concurrent_park_during_queue_switch_and_fanout", func(t *testing.T) {
		slotADir := filepath.Join(t.TempDir(), "slot-a")
		slotBDir := filepath.Join(t.TempDir(), "slot-b")
		_ = os.MkdirAll(slotADir, 0o700)
		_ = os.MkdirAll(slotBDir, 0o700)
		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)

		h, _ := agentHarness(t, func(o *Options) {
			o.ParkIdleChildren = true
			o.AccountSlots = reg
			o.heartbeat = 5 * time.Millisecond
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
		backend := h.record(a).Backend
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: backend, Label: "A", ConfigDir: slotADir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: backend, Label: "B", ConfigDir: slotBDir})
		ap.reply("done 1")
		eventually(t, "turn 1 settled", func() bool {
			rec := h.record(a)
			return rec.LastTurn != nil && !rec.TurnOpen
		})
		h.asleep(a)
		eventually(t, "child parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })

		// Hammer QueueConversationAccountSlot, SwitchConversationAccountSlotNow,
		// and QueueHarnessAccountSlot concurrently while the fast 5ms heartbeat
		// continuously parks the idle child between operations.
		var wg sync.WaitGroup
		errCh := make(chan error, 64)
		for i := 0; i < 16; i++ {
			target := "slot-a"
			if i%2 == 1 {
				target = "slot-b"
			}
			// Rehydrate so maybePark races with the account-slot operations.
			_ = h.runner.unpark(a)
			wg.Add(2)
			go func(slot string) {
				defer wg.Done()
				if _, err := h.runner.QueueConversationAccountSlot(a, slot); err != nil {
					errCh <- err
				}
			}(target)
			go func(slot string) {
				defer wg.Done()
				if _, _, err := h.runner.QueueHarnessAccountSlot(backend, slot); err != nil {
					errCh <- err
				}
			}(target)
			wg.Wait()
			// Also test SwitchConversationAccountSlotNow racing with park.
			_ = h.runner.unpark(a)
			if _, err := h.runner.SwitchConversationAccountSlotNow(a, target); err != nil {
				t.Fatalf("iter %d SwitchConversationAccountSlotNow(%s) failed: %v", i, target, err)
			}
		}
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent account-slot op failed: %v", err)
		}

		// Final fan-out must never silently drop the child regardless of park state
		// once woken.
		if _, _, err := h.runner.QueueHarnessAccountSlot(backend, "slot-a"); err != nil {
			t.Fatalf("final QueueHarnessAccountSlot: %v", err)
		}
		_ = h.runner.unpark(a)
		gotRec := h.record(a)
		if gotRec.AccountSlotID != "slot-a" && gotRec.PendingAccountSlotID != "slot-a" {
			t.Fatalf("child silently dropped by fan-out: AccountSlotID=%q PendingAccountSlotID=%q",
				gotRec.AccountSlotID, gotRec.PendingAccountSlotID)
		}
	})
}

// TestAccountSlotConversationsFiltering verifies Runner.AccountSlotConversations
// returns only truly live/active non-archived sessions (running/live lead &
// worker) and excludes asleep leads, archived leads, processless idle resident
// workers, parked children, and closed sessions, while populating Hidden and
// Lifecycle.
func TestAccountSlotConversationsFiltering(t *testing.T) {
	h, _ := agentHarness(t, func(o *Options) {
		o.ParkIdleChildren = true
		o.heartbeat = 10 * time.Millisecond
	})
	leadH := newLeadHarness(t)
	leadH.start()

	// 1. Live lead (process running) -> INCLUDED.
	liveLead := leadH.lead(BackendClaude, LeadOptions{})
	leadH.send(liveLead.ID, "hello")
	liveHolder := leadH.holder(liveLead.ID)
	leadH.holders.out(liveHolder, turnLines("sess-live", "u1", "done")...)
	leadH.idle(liveLead.ID)

	// 2. Asleep lead (never started / no process) -> EXCLUDED.
	asleepLead := leadH.lead(BackendClaude, LeadOptions{})

	// 3. Archived lead (Hidden=true) -> EXCLUDED.
	archivedLead := leadH.lead(BackendClaude, LeadOptions{})
	if _, err := leadH.runner.SetHidden(archivedLead.ID, true); err != nil {
		t.Fatalf("SetHidden(archivedLead, true): %v", err)
	}

	// 4. Closed lead -> EXCLUDED.
	closedLead := leadH.lead(BackendClaude, LeadOptions{})
	if _, err := leadH.runner.CloseConversation(closedLead.ID); err != nil {
		t.Fatalf("CloseConversation(closedLead): %v", err)
	}

	leadConvs := leadH.runner.AccountSlotConversations("")
	if len(leadConvs) != 1 || leadConvs[0].ID != liveLead.ID {
		t.Fatalf("lead AccountSlotConversations = %+v, want only liveLead %q", leadConvs, liveLead.ID)
	}
	if !leadConvs[0].Process || leadConvs[0].Hidden || leadConvs[0].Lifecycle != wsdashboard.SessionActiveOn {
		t.Fatalf("liveLead projection = %+v, want Process=true Hidden=false Lifecycle=active", leadConvs[0])
	}

	// 5. Running worker -> INCLUDED; idle processless worker & parked child -> EXCLUDED.
	liveWorker, liveProc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "live work", Tier: "small", Authority: "read-only"})
	parkedWorker, parkedProc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "park me", Tier: "small", Authority: "read-only"})
	parkedProc.reply("done")
	eventually(t, "parkedWorker settled", func() bool {
		rec := h.record(parkedWorker)
		return rec.LastTurn != nil && !rec.TurnOpen
	})
	h.asleep(parkedWorker)
	eventually(t, "parkedWorker parked", func() bool {
		return h.runner.isParked(parkedWorker) && !h.runner.residentConv(parkedWorker)
	})

	// Also create a resident processless waiting worker (unparked, idle, no process).
	hNoPark, _ := agentHarness(t, func(o *Options) {
		o.ParkIdleChildren = false
	})
	idleWorker, idleProc := hNoPark.agentRunning(hNoPark.leadCaller(), AgentSpawnRequest{Prompt: "idle work", Tier: "small", Authority: "read-only"})
	idleProc.reply("done")
	eventually(t, "idleWorker settled", func() bool {
		rec := hNoPark.record(idleWorker)
		return rec.LastTurn != nil && !rec.TurnOpen
	})
	hNoPark.asleep(idleWorker)
	eventually(t, "idleWorker resident processless", func() bool {
		st := hNoPark.state(idleWorker)
		return hNoPark.runner.residentConv(idleWorker) && !st.Process && st.Lifecycle == wsdashboard.SessionChildWaiting
	})

	workerConvs := h.runner.AccountSlotConversations("")
	if len(workerConvs) != 1 || workerConvs[0].ID != liveWorker {
		t.Fatalf("worker AccountSlotConversations = %+v, want only liveWorker %q (excluding parked %q)",
			workerConvs, liveWorker, parkedWorker)
	}
	if !workerConvs[0].Process || workerConvs[0].Status != StatusRunning || workerConvs[0].Hidden {
		t.Fatalf("liveWorker projection = %+v, want Process=true Status=running Hidden=false", workerConvs[0])
	}

	if got := hNoPark.runner.AccountSlotConversations(""); len(got) != 0 {
		t.Fatalf("resident processless idleWorker should be excluded, got %+v", got)
	}

	// Clean up running worker process before test exits.
	liveProc.reply("done")
	_ = asleepLead
}

// TestArchivedLeadSkippedByFanoutAndSyncsOnUnarchive verifies that
// QueueHarnessAccountSlot skips archived leads with zero disk writes, and
// SetHidden(false) lazily adopts the newer harness slot without launching a
// process while preserving explicit per-session choices when no switch occurred.
func TestArchivedLeadSkippedByFanoutAndSyncsOnUnarchive(t *testing.T) {
	slotADir := filepath.Join(t.TempDir(), "claude-a")
	slotBDir := filepath.Join(t.TempDir(), "claude-b")
	_ = os.MkdirAll(slotADir, 0o700)
	_ = os.MkdirAll(slotBDir, 0o700)
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: BackendClaude, Label: "A", ConfigDir: slotADir})
	_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendClaude, Label: "B", ConfigDir: slotBDir})

	h := newLeadHarness(t)
	h.opts.AccountSlots = reg
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	if _, err := h.runner.SetHidden(id, true); err != nil {
		t.Fatalf("SetHidden(true): %v", err)
	}
	recPath := recordPath(wsdashboard.SessionDir(h.dir, id))
	rawBefore, err := os.ReadFile(recPath)
	if err != nil {
		t.Fatalf("read archived lead agent.json: %v", err)
	}
	statBefore, err := os.Stat(recPath)
	if err != nil {
		t.Fatalf("stat archived lead agent.json: %v", err)
	}

	queued, skipped, err := h.runner.QueueHarnessAccountSlot(BackendClaude, "slot-b")
	if err != nil {
		t.Fatalf("QueueHarnessAccountSlot: %v", err)
	}
	if queued != 0 || skipped != 0 {
		t.Fatalf("archived lead fan-out = (queued=%d skipped=%d), want (0, 0)", queued, skipped)
	}
	rawAfter, err := os.ReadFile(recPath)
	if err != nil {
		t.Fatalf("read archived lead after fan-out: %v", err)
	}
	statAfter, err := os.Stat(recPath)
	if err != nil {
		t.Fatalf("stat archived lead after fan-out: %v", err)
	}
	if string(rawAfter) != string(rawBefore) || !statAfter.ModTime().Equal(statBefore.ModTime()) {
		t.Fatalf("QueueHarnessAccountSlot wrote archived lead agent.json on disk")
	}

	// Unarchiving adopts slot-b (bound directly since SessionID=="") and launches nothing.
	st, err := h.runner.SetHidden(id, false)
	if err != nil {
		t.Fatalf("SetHidden(false): %v", err)
	}
	if st.Process {
		t.Fatalf("SetHidden(false) must not launch a process")
	}
	rec := h.record(id)
	if rec.AccountSlotID != "slot-b" || rec.PendingAccountSlotID != "" {
		t.Fatalf("unarchived lead slot = (active=%q pending=%q), want (slot-b, empty)", rec.AccountSlotID, rec.PendingAccountSlotID)
	}

	// Explicit override archived and unarchived with no harness switch is preserved with zero writes.
	if _, err := h.runner.SwitchConversationAccountSlotNow(id, "slot-a"); err != nil {
		t.Fatalf("SwitchConversationAccountSlotNow(slot-a): %v", err)
	}
	if _, err := h.runner.SetHidden(id, true); err != nil {
		t.Fatalf("re-archive: %v", err)
	}
	rawBefore2, _ := os.ReadFile(recPath)
	statBefore2, _ := os.Stat(recPath)
	if _, err := h.runner.SetHidden(id, false); err != nil {
		t.Fatalf("re-unarchive: %v", err)
	}
	rawAfter2, _ := os.ReadFile(recPath)
	statAfter2, _ := os.Stat(recPath)
	if string(rawAfter2) != string(rawBefore2) || !statAfter2.ModTime().Equal(statBefore2.ModTime()) {
		t.Fatalf("unarchive with no harness switch rewrote agent.json")
	}
	if got := h.record(id).AccountSlotID; got != "slot-a" {
		t.Fatalf("explicit slot after unarchive = %q, want slot-a", got)
	}
}

// TestColdParkedChildAdoptsActiveSlotOnUnpark verifies that a parked child
// cold-loaded on daemon restart (loadParked) adopts the harness's active
// account slot on unpark even when no QueueHarnessAccountSlot ran in the new
// daemon process.
func TestColdParkedChildAdoptsActiveSlotOnUnpark(t *testing.T) {
	slotBDir := filepath.Join(t.TempDir(), "slot-b")
	_ = os.MkdirAll(slotBDir, 0o700)
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)

	h, _ := agentHarness(t, func(o *Options) {
		o.ParkIdleChildren = true
		o.AccountSlots = reg
	})
	a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "cold work", Tier: "small", Authority: "read-only"})
	backend := h.record(a).Backend
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: backend, Label: "B", ConfigDir: slotBDir}); err != nil {
		t.Fatal(err)
	}
	ap.reply("done 1")
	eventually(t, "turn 1 settled", func() bool {
		rec := h.record(a)
		return rec.LastTurn != nil && !rec.TurnOpen
	})
	h.asleep(a)
	eventually(t, "child parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })

	// Switch active slot in registry and simulate daemon restart so child a is
	// cold-loaded via loadParked (harnessSlotEpoch == 0, parkedCold[a] == true).
	if err := reg.SetActive(backend, "slot-b"); err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	h.runner.Close()
	h.start()
	if !h.runner.isParked(a) {
		t.Fatalf("expected child %s to be cold-parked after restart", a)
	}

	c := h.runner.unpark(a)
	if c == nil {
		t.Fatal("unpark after restart returned nil")
	}
	got := c.record()
	if got.AccountSlotID != "slot-b" && got.PendingAccountSlotID != "slot-b" {
		t.Fatalf("cold-parked child after unpark = (active=%q pending=%q), want slot-b",
			got.AccountSlotID, got.PendingAccountSlotID)
	}
}
