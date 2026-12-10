package wsagent

import (
	"context"
	"encoding/json"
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
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
		rotate:      true,
		triggerPath: "test_compact_idle_fail",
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	slotADir := filepath.Join(t.TempDir(), "claude-a")
	slotBDir := filepath.Join(t.TempDir(), "claude-b")
	_ = os.MkdirAll(slotADir, 0o700)
	_ = os.MkdirAll(slotBDir, 0o700)
	writeTestClaudeAuth(t, slotBDir, "tok-test")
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
	t.Parallel()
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

// TestUnparkPreKickBarrierAdoptsDistinctSwitch uses a deterministic barrier
// right before startConvWithCursor publishes an unparking child into r.convs
// to inject a distinct harness slot switch (slot-c) after unparkWithGen's
// initial snapshot (slot-a). Verifies both:
//   - SessionID == "": direct bind to slot-c before admission, first launch
//     runs with slot-c's AccountConfigDir.
//   - SessionID != "": pending slot-c set before admission so a waiting /clear
//     commits slot-c without launching on the old slot.
func TestUnparkPreKickBarrierAdoptsDistinctSwitch(t *testing.T) {
	t.Parallel()
	t.Run("direct_bind_no_session_launches_on_late_distinct_slot", func(t *testing.T) {
		slotADir := filepath.Join(t.TempDir(), "slot-a")
		slotCDir := filepath.Join(t.TempDir(), "slot-c")
		_ = os.MkdirAll(slotADir, 0o700)
		writeTestClaudeAuth(t, slotADir, "tok-test")
		_ = os.MkdirAll(slotCDir, 0o700)
		writeTestClaudeAuth(t, slotCDir, "tok-test")
		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)

		var targetID atomic.Value
		entered := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseBarrier := func() { releaseOnce.Do(func() { close(release) }) }
		h, _ := agentHarness(t, func(o *Options) {
			o.ParkIdleChildren = true
			o.AccountSlots = reg
			o.beforeUnparkPublish = func(id string) {
				if want, _ := targetID.Load().(string); want != "" && id == want {
					close(entered)
					<-release
				}
			}
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work-1", Tier: "small", Authority: "read-only"})
		backend := h.record(a).Backend
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: backend, Label: "A", ConfigDir: slotADir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-c", Harness: backend, Label: "C", ConfigDir: slotCDir})

		ap.reply("done 1")
		eventually(t, "turn 1 settled", func() bool {
			rec := h.record(a)
			return rec.LastTurn != nil && !rec.TurnOpen
		})
		h.asleep(a)
		eventually(t, "child parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })
		// Confirm the fakeBackend child has SessionID == "" (no native session yet).
		if sid := h.record(a).SessionID; sid != "" {
			t.Fatalf("expected empty SessionID for direct-bind subtest, got %q", sid)
		}

		// Initial harness switch to slot-a before unpark begins.
		revA, _, err := reg.SetActiveWithRevision(backend, "slot-a")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-a", revA); err != nil {
			t.Fatal(err)
		}

		// Arm pre-publication barrier and trigger wake via Send so a message is
		// immediately waiting once c enters r.convs.
		targetID.Store(a)
		sendDone := make(chan error, 1)
		workerDone := make(chan struct{})
		go func() {
			defer close(workerDone)
			_, err := h.runner.Send(a, "second turn on late slot")
			sendDone <- err
		}()
		// Release before joining even when the assertion under the barrier fails.
		// Runner cleanup needs this unpark operation to leave publication.
		t.Cleanup(func() {
			releaseBarrier()
			wstestutil.WaitSignal(t, "unpark worker joined", workerDone)
		})
		wstestutil.WaitSignal(t, "unpark reached pre-publication barrier", entered)
		// Inject a DISTINCT switch to slot-c while unparkWithGen is paused
		// between its initial snapshot (slot-a) and r.convs publication!
		revC, _, err := reg.SetActiveWithRevision(backend, "slot-c")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-c", revC); err != nil {
			t.Fatal(err)
		}
		releaseBarrier()
		wstestutil.WaitSignal(t, "unpark worker completed", workerDone)
		if err := <-sendDone; err != nil {
			t.Fatalf("Send(a): %v", err)
		}

		// First launch after unpark must use slot-c's AccountConfigDir directly!
		eventually(t, "second process started on slot-c", func() bool {
			h.backend.mu.Lock()
			defer h.backend.mu.Unlock()
			return len(h.backend.starts) >= 2
		})
		h.backend.mu.Lock()
		secondSpec := h.backend.starts[1]
		secondProc := h.backend.procs[1]
		h.backend.mu.Unlock()
		if secondSpec.AccountConfigDir != slotCDir {
			t.Fatalf("first launch after unpark AccountConfigDir = %q, want slot-c %q", secondSpec.AccountConfigDir, slotCDir)
		}
		gotMem := h.runner.conv(a).record()
		gotDisk, err := readRecord(wsdashboard.SessionDir(h.dir, a))
		if err != nil {
			t.Fatal(err)
		}
		if gotMem.AccountSlotID != "slot-c" || gotMem.PendingAccountSlotID != "" {
			t.Fatalf("memory binding = (active=%q pending=%q), want (slot-c, empty)", gotMem.AccountSlotID, gotMem.PendingAccountSlotID)
		}
		if gotDisk.AccountSlotID != "slot-c" || gotDisk.PendingAccountSlotID != "" {
			t.Fatalf("disk binding = (active=%q pending=%q), want (slot-c, empty)", gotDisk.AccountSlotID, gotDisk.PendingAccountSlotID)
		}
		secondProc.reply("done 2")
	})

	t.Run("existing_session_sets_pending_before_clear_skips_old_slot", func(t *testing.T) {
		slotADir := filepath.Join(t.TempDir(), "slot-a")
		slotCDir := filepath.Join(t.TempDir(), "slot-c")
		_ = os.MkdirAll(slotADir, 0o700)
		writeTestClaudeAuth(t, slotADir, "tok-test")
		_ = os.MkdirAll(slotCDir, 0o700)
		writeTestClaudeAuth(t, slotCDir, "tok-test")
		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)

		var targetID atomic.Value
		entered := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseBarrier := func() { releaseOnce.Do(func() { close(release) }) }
		h, _ := agentHarness(t, func(o *Options) {
			o.ParkIdleChildren = true
			o.AccountSlots = reg
			o.beforeUnparkPublish = func(id string) {
				if want, _ := targetID.Load().(string); want != "" && id == want {
					close(entered)
					<-release
				}
			}
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work-1", Tier: "small", Authority: "read-only"})
		backend := h.record(a).Backend
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: backend, Label: "A", ConfigDir: slotADir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-c", Harness: backend, Label: "C", ConfigDir: slotCDir})

		// Record a real native SessionID before settling & parking.
		ap.events <- Event{SessionID: "native-sid-1"}
		ap.reply("done 1")
		eventually(t, "turn 1 settled with native session", func() bool {
			rec := h.record(a)
			return rec.LastTurn != nil && !rec.TurnOpen && rec.SessionID == "native-sid-1"
		})
		h.asleep(a)
		eventually(t, "child parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })

		revA, _, err := reg.SetActiveWithRevision(backend, "slot-a")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-a", revA); err != nil {
			t.Fatal(err)
		}
		// Place a waiting /clear command in the parked child's inbox BEFORE
		// unparking so it is already queued as soon as unpark finishes.
		inboxDir := wsinbox.Dir(wsdashboard.SessionDir(h.dir, a))
		if _, _, err := wsinbox.Send(inboxDir, wsinbox.Entry{Command: &wsinbox.Command{Name: "clear"}}, time.Now()); err != nil {
			t.Fatalf("queue /clear while parked: %v", err)
		}
		h.backend.mu.Lock()
		startsBefore := len(h.backend.starts)
		h.backend.mu.Unlock()

		targetID.Store(a)
		unparkDone := make(chan *conv, 1)
		workerDone := make(chan struct{})
		go func() {
			defer close(workerDone)
			unparkDone <- h.runner.unpark(a)
		}()
		// Release before joining even when the assertion under the barrier fails.
		// Runner cleanup needs this unpark operation to leave publication.
		t.Cleanup(func() {
			releaseBarrier()
			wstestutil.WaitSignal(t, "unpark worker joined", workerDone)
		})
		wstestutil.WaitSignal(t, "unpark reached pre-publication barrier", entered)
		// Inject distinct slot-c switch while paused before publication.
		revC, _, err := reg.SetActiveWithRevision(backend, "slot-c")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-c", revC); err != nil {
			t.Fatal(err)
		}
		releaseBarrier()
		wstestutil.WaitSignal(t, "unpark worker completed", workerDone)
		c := <-unparkDone
		if c == nil {
			t.Fatal("unpark returned nil")
		}
		// Pre-kick adoption must reconcile slot-c BEFORE the waiting /clear runs,
		// so /clear commits slot-c directly without ever cold-starting the old slot!
		eventually(t, "waiting /clear commits late slot-c without cold-starting old slot", func() bool {
			rec := c.record()
			return rec.AccountSlotID == "slot-c" && rec.PendingAccountSlotID == "" && rec.SessionID == ""
		})
		// record() sees update's in-memory change before persistRecord returns.
		// Join the loop step so /clear has persisted the binding and completed
		// its respawn before checking disk and the exact launch count.
		clearDone := make(chan struct{})
		go func() {
			c.do(func() {})
			close(clearDone)
		}()
		wstestutil.WaitSignal(t, "/clear persistence and respawn completed", clearDone)
		gotDisk, err := readRecord(wsdashboard.SessionDir(h.dir, a))
		if err != nil {
			t.Fatal(err)
		}
		if gotDisk.AccountSlotID != "slot-c" || gotDisk.PendingAccountSlotID != "" || gotDisk.AccountSlotRev != revC {
			t.Fatalf("disk after waiting /clear = (active=%q pending=%q rev=%d), want (slot-c, \"\", %d)",
				gotDisk.AccountSlotID, gotDisk.PendingAccountSlotID, gotDisk.AccountSlotRev, revC)
		}
		h.backend.mu.Lock()
		startsAfter := len(h.backend.starts)
		var launchedSpec StartSpec
		if startsAfter > startsBefore {
			launchedSpec = h.backend.starts[startsBefore]
		}
		h.backend.mu.Unlock()
		if startsAfter != startsBefore+1 {
			t.Fatalf("waiting /clear start count = %d (before=%d after=%d), want exactly 1 respawn on slot-c", startsAfter-startsBefore, startsBefore, startsAfter)
		}
		if launchedSpec.AccountConfigDir != slotCDir || launchedSpec.SessionID != "" {
			t.Fatalf("waiting /clear launched on (configDir=%q sessionID=%q), want fresh respawn on slot-c (%q, \"\")",
				launchedSpec.AccountConfigDir, launchedSpec.SessionID, slotCDir)
		}
	})
}

// TestColdRestartDurableSlotOrdering verifies durable ordering across daemon
// restarts between global harness switches and per-session explicit choices:
//   - Scenario A: parked child / archived lead with PendingAccountSlotID=slot-b
//     sees a newer global switch back to default/slot-a before restart -> cold
//     wake clears stale slot-b (or adopts slot-a).
//   - Scenario B: explicit per-session choice (including selecting current slot
//     with empty PendingAccountSlotID) survives restart without being silently
//     overwritten by an older global slot, whereas a NEWER global switch after
//     the explicit choice supersedes it.
func TestColdRestartDurableSlotOrdering(t *testing.T) {
	t.Parallel()
	t.Run("scenario_a_newer_global_default_clears_stale_pending_across_restart", func(t *testing.T) {
		slotADir := filepath.Join(t.TempDir(), "slot-a")
		slotBDir := filepath.Join(t.TempDir(), "slot-b")
		_ = os.MkdirAll(slotADir, 0o700)
		_ = os.MkdirAll(slotBDir, 0o700)
		regPath := filepath.Join(t.TempDir(), wscred.AccountSlotsFileName)
		reg := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(reg.Close)

		// 1. Parked child case.
		h, _ := agentHarness(t, func(o *Options) {
			o.ParkIdleChildren = true
			o.AccountSlots = reg
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
		backend := h.record(a).Backend
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: backend, Label: "A", ConfigDir: slotADir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: backend, Label: "B", ConfigDir: slotBDir})
		ap.events <- Event{SessionID: "sid-child-a"}
		ap.reply("done 1")
		eventually(t, "turn 1 settled", func() bool {
			rec := h.record(a)
			return rec.LastTurn != nil && !rec.TurnOpen && rec.SessionID == "sid-child-a"
		})
		// Global switch to slot-b (rev=1) sets PendingAccountSlotID=slot-b on child.
		rev1, _, err := reg.SetActiveWithRevision(backend, "slot-b")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-b", rev1); err != nil {
			t.Fatal(err)
		}
		if got := h.record(a).PendingAccountSlotID; got != "slot-b" {
			t.Fatalf("child pending before park = %q, want slot-b", got)
		}
		h.asleep(a)
		eventually(t, "child parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })

		// While parked, switch harness globally back to default (rev=2): 0 writes to child on disk.
		aPath := recordPath(wsdashboard.SessionDir(h.dir, a))
		rawBefore, _ := os.ReadFile(aPath)
		rev2, _, err := reg.SetActiveWithRevision(backend, wscred.DefaultAccountSlotID)
		if err != nil || rev2 <= rev1 {
			t.Fatalf("SetActiveWithRevision(default) = (%d, %v)", rev2, err)
		}
		if _, _, err := h.runner.QueueHarnessAccountSlotAt(backend, wscred.DefaultAccountSlotID, rev2); err != nil {
			t.Fatal(err)
		}
		rawAfter, _ := os.ReadFile(aPath)
		if string(rawAfter) != string(rawBefore) {
			t.Fatal("fan-out to default rewrote parked child agent.json")
		}

		// Simulate daemon restart with fresh registry loaded from disk.
		h.runner.Close()
		regReload := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(regReload.Close)
		h.config.AccountSlots = regReload
		h.start()
		if !h.runner.isParked(a) {
			t.Fatal("child should reload cold-parked")
		}
		c := h.runner.unpark(a)
		if c == nil {
			t.Fatal("unpark after restart returned nil")
		}
		got := c.record()
		if got.AccountSlotID != "" || got.PendingAccountSlotID != "" || got.AccountSlotRev != rev2 {
			t.Fatalf("cold-woken child after global revert to default = (active=%q pending=%q rev=%d), want (\"\", \"\", %d)",
				got.AccountSlotID, got.PendingAccountSlotID, got.AccountSlotRev, rev2)
		}

		// 2. Archived lead case.
		leadRegPath := filepath.Join(t.TempDir(), wscred.AccountSlotsFileName)
		leadReg := wscred.NewAccountSlotRegistry(leadRegPath)
		t.Cleanup(leadReg.Close)
		_, _ = leadReg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: BackendClaude, Label: "A", ConfigDir: slotADir})
		_, _ = leadReg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendClaude, Label: "B", ConfigDir: slotBDir})
		lh := newLeadHarness(t)
		lh.opts.AccountSlots = leadReg
		lh.start()
		leadID := lh.lead(BackendClaude, LeadOptions{}).ID
		lh.send(leadID, "warm")
		holder := lh.holder(leadID)
		lh.holders.out(holder, turnLines("sess-lead-a", "u1", "done")...)
		lh.idle(leadID)
		lRev1, _, err := leadReg.SetActiveWithRevision(BackendClaude, "slot-b")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := lh.runner.QueueHarnessAccountSlotAt(BackendClaude, "slot-b", lRev1); err != nil {
			t.Fatal(err)
		}
		if _, err := lh.runner.SetHidden(leadID, true); err != nil {
			t.Fatal(err)
		}
		// While archived, switch globally to slot-a (rev=2), then restart daemon before unarchiving.
		lRev2, _, err := leadReg.SetActiveWithRevision(BackendClaude, "slot-a")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := lh.runner.QueueHarnessAccountSlotAt(BackendClaude, "slot-a", lRev2); err != nil {
			t.Fatal(err)
		}
		lh.runner.Close()
		leadRegReload := wscred.NewAccountSlotRegistry(leadRegPath)
		t.Cleanup(leadRegReload.Close)
		lh.opts.AccountSlots = leadRegReload
		lh.start()
		if _, err := lh.runner.SetHidden(leadID, false); err != nil {
			t.Fatal(err)
		}
		lGot := lh.record(leadID)
		if lGot.PendingAccountSlotID != "slot-a" || lGot.AccountSlotRev != lRev2 {
			t.Fatalf("cold-unarchived lead after global switch to slot-a = (active=%q pending=%q rev=%d), want pending=slot-a rev=%d",
				lGot.AccountSlotID, lGot.PendingAccountSlotID, lGot.AccountSlotRev, lRev2)
		}
	})

	t.Run("scenario_b_explicit_choice_survives_restart_until_newer_global_switch", func(t *testing.T) {
		slotADir := filepath.Join(t.TempDir(), "slot-a")
		slotBDir := filepath.Join(t.TempDir(), "slot-b")
		_ = os.MkdirAll(slotADir, 0o700)
		writeTestClaudeAuth(t, slotADir, "tok-a")
		_ = os.MkdirAll(slotBDir, 0o700)
		regPath := filepath.Join(t.TempDir(), wscred.AccountSlotsFileName)
		reg := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(reg.Close)

		h, _ := agentHarness(t, func(o *Options) {
			o.ParkIdleChildren = true
			o.AccountSlots = reg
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

		// Global harness switch to slot-b (rev=1).
		rev1, _, err := reg.SetActiveWithRevision(backend, "slot-b")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-b", rev1); err != nil {
			t.Fatal(err)
		}
		// User explicitly selects the conversation's current slot ("default"):
		// PendingAccountSlotID becomes "" and AccountSlotRev persists as rev1.
		res, err := h.runner.QueueConversationAccountSlot(a, wscred.DefaultAccountSlotID)
		if err != nil || res.Mode != "unchanged" {
			t.Fatalf("explicit QueueConversationAccountSlot(default) = (%+v, %v)", res, err)
		}
		if rec := h.record(a); rec.AccountSlotID != "" || rec.PendingAccountSlotID != "" || rec.AccountSlotRev != rev1 {
			t.Fatalf("after explicit default choice = (active=%q pending=%q rev=%d), want (\"\", \"\", %d)",
				rec.AccountSlotID, rec.PendingAccountSlotID, rec.AccountSlotRev, rev1)
		}

		// Park child and restart daemon while global active is still slot-b (rev1).
		h.asleep(a)
		eventually(t, "child parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })
		aPath := recordPath(wsdashboard.SessionDir(h.dir, a))
		rawBefore, _ := os.ReadFile(aPath)

		h.runner.Close()
		regReload := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(regReload.Close)
		h.config.AccountSlots = regReload
		h.start()

		// Cold wake MUST preserve explicit default choice (not clobbered by older slot-b) with 0 disk writes.
		c := h.runner.unpark(a)
		if c == nil {
			t.Fatal("unpark returned nil")
		}
		if got := c.record(); got.AccountSlotID != "" || got.PendingAccountSlotID != "" {
			t.Fatalf("explicit default choice clobbered on cold wake: active=%q pending=%q",
				got.AccountSlotID, got.PendingAccountSlotID)
		}
		if rawAfter, _ := os.ReadFile(aPath); string(rawAfter) != string(rawBefore) {
			t.Fatal("cold wake with matching revision rewrote agent.json")
		}

		// Now issue a NEWER global switch to slot-a (rev=2) while parked, restart, and wake:
		// newer global choice MUST supersede the earlier explicit choice!
		eventually(t, "child re-parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })
		rev2, _, err := regReload.SetActiveWithRevision(backend, "slot-a")
		if err != nil || rev2 <= rev1 {
			t.Fatalf("SetActiveWithRevision(slot-a) = (%d, %v)", rev2, err)
		}
		h.runner.Close()
		regReload2 := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(regReload2.Close)
		h.config.AccountSlots = regReload2
		h.start()
		c2 := h.runner.unpark(a)
		if c2 == nil {
			t.Fatal("second unpark returned nil")
		}
		got2 := c2.record()
		if got2.AccountSlotID != "slot-a" || got2.PendingAccountSlotID != "" || got2.AccountSlotRev != rev2 {
			t.Fatalf("cold wake after newer global switch = (active=%q pending=%q rev=%d), want (slot-a, \"\", %d)",
				got2.AccountSlotID, got2.PendingAccountSlotID, got2.AccountSlotRev, rev2)
		}
	})

	t.Run("record_account_slot_rev_t0_preserved_across_unknown_field_roundtrip", func(t *testing.T) {
		rec := Record{
			SchemaVersion:  1,
			ReplyID:        "r-t0",
			Profile:        "lead",
			Backend:        BackendCodex,
			Root:           "/tmp/root",
			WSKey:          "key-1",
			CreatedAt:      "2026-11-30T00:00:00Z",
			AccountSlotID:  "slot-a",
			AccountSlotRev: 7,
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		// Simulate an older Record binary decoding known fields + unknown map:
		// strip account_slot_rev from known struct and verify Record.UnmarshalJSON /
		// MarshalJSON preserves arbitrary unknown top-level members verbatim.
		var rawMap map[string]json.RawMessage
		if err := json.Unmarshal(raw, &rawMap); err != nil {
			t.Fatal(err)
		}
		if string(rawMap["account_slot_rev"]) != "7" {
			t.Fatalf("account_slot_rev json = %s, want 7", rawMap["account_slot_rev"])
		}
		rawMap["future_t0_field"] = json.RawMessage(`"kept"`)
		withExtra, err := json.Marshal(rawMap)
		if err != nil {
			t.Fatal(err)
		}
		var decoded Record
		if err := json.Unmarshal(withExtra, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.AccountSlotRev != 7 {
			t.Fatalf("decoded.AccountSlotRev = %d, want 7", decoded.AccountSlotRev)
		}
		reEncoded, err := json.Marshal(decoded)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(reEncoded), `"future_t0_field":"kept"`) || !strings.Contains(string(reEncoded), `"account_slot_rev":7`) {
			t.Fatalf("T0 round-trip dropped field: %s", reEncoded)
		}
	})
}

type stopHookHolders struct {
	*fakeHolders
	onStop func(id string) error
}

func (h *stopHookHolders) Stop(id string) error {
	if h.onStop != nil {
		return h.onStop(id)
	}
	return h.fakeHolders.Stop(id)
}

// TestFailedArchiveAndSwitchHarnessSlotReconciliation verifies Item 3:
//   - Failed archive rollback reconciles a harness broadcast skipped while
//     c.hidden was provisionally true.
//   - Failed SwitchHarness rollback reconciles a source-harness broadcast
//     skipped while c.rec.Backend was provisionally the target backend.
//   - Successful SwitchHarness binds the destination harness's active slot and
//     destination cursor atomically (not the stale source harness cursor).
func TestFailedArchiveAndSwitchHarnessSlotReconciliation(t *testing.T) {
	t.Parallel()
	t.Run("failed_archive_rollback_reconciles_missed_broadcast", func(t *testing.T) {
		slotBDir := filepath.Join(t.TempDir(), "claude-b")
		_ = os.MkdirAll(slotBDir, 0o700)
		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendClaude, Label: "B", ConfigDir: slotBDir})

		h := newLeadHarness(t)
		h.opts.AccountSlots = reg
		hooked := &stopHookHolders{fakeHolders: h.holders}
		h.opts.Holders = hooked
		h.start()

		id := h.lead(BackendClaude, LeadOptions{}).ID
		h.send(id, "warm")
		holder := h.holder(id)
		h.holders.out(holder, turnLines("sess-arch-1", "u1", "done")...)
		h.idle(id)

		hooked.onStop = func(string) error {
			// While c.hidden is provisionally true inside setHidden(true),
			// fire a harness-wide switch to slot-b (skipped by slotFanoutEligible),
			// then fail holder retirement so setHidden rolls back to hidden=false.
			rev, _, err := reg.SetActiveWithRevision(BackendClaude, "slot-b")
			if err != nil {
				return err
			}
			_, _, _ = h.runner.QueueHarnessAccountSlotAt(BackendClaude, "slot-b", rev)
			return errors.New("stop refused")
		}
		if _, err := h.runner.SetHidden(id, true); err == nil {
			t.Fatal("expected archive to fail when holder stop refused")
		}
		rec := h.record(id)
		if h.state(id).Hidden {
			t.Fatal("expected rollback to restore hidden=false")
		}
		if rec.PendingAccountSlotID != "slot-b" {
			t.Fatalf("failed archive rollback dropped missed broadcast: PendingAccountSlotID=%q, want slot-b", rec.PendingAccountSlotID)
		}
	})

	t.Run("switch_harness_rollback_and_success_slot_cursor_semantics", func(t *testing.T) {
		codexBDir := filepath.Join(t.TempDir(), "codex-b")
		claudeWorkDir := filepath.Join(t.TempDir(), "claude-work")
		claudeAltDir := filepath.Join(t.TempDir(), "claude-alt")
		_ = os.MkdirAll(codexBDir, 0o700)
		_ = os.MkdirAll(claudeWorkDir, 0o700)
		_ = os.MkdirAll(claudeAltDir, 0o700)
		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "codex-b", Harness: BackendCodex, Label: "Codex B", ConfigDir: codexBDir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "claude-work", Harness: BackendClaude, Label: "Claude Work", ConfigDir: claudeWorkDir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "claude-alt", Harness: BackendClaude, Label: "Claude Alt", ConfigDir: claudeAltDir})

		// Advance claude to claude-work (rev=1), and advance codex multiple times
		// so source harness revision will be higher than destination revision!
		claudeRev1, _, err := reg.SetActiveWithRevision(BackendClaude, "claude-work")
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			if _, _, err := reg.SetActiveWithRevision(BackendCodex, "codex-b"); err != nil {
				t.Fatal(err)
			}
			if _, _, err := reg.SetActiveWithRevision(BackendCodex, wscred.DefaultAccountSlotID); err != nil {
				t.Fatal(err)
			}
		}

		claudeBackend := &slotTestBackend{}
		env := newSwitchTestEnv(t, func(regs map[string]BackendRegistration) {
			r := regs[BackendClaude]
			r.Backend = claudeBackend
			regs[BackendClaude] = r
		})
		env.runner.opts.AccountSlots = reg
		lead, err := env.runner.CreateLead(BackendCodex, env.root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.runner.Send(lead.ID, "warm"); err != nil {
			t.Fatal(err)
		}
		eventually(t, "warm codex turn", func() bool {
			p := env.codex.latest()
			if p == nil {
				return false
			}
			sends, _ := p.sent()
			return len(sends) == 1
		})
		p1 := env.codex.latest()
		p1.events <- Event{SessionID: "codex-sid-1"}
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{TurnEnd: true}
		eventually(t, "codex idle", func() bool {
			c := env.runner.conv(lead.ID)
			var ok bool
			c.do(func() { ok = !c.turn && c.rec.SessionID == "codex-sid-1" })
			return ok
		})

		// Part 1: SwitchHarness(codex -> claude) fails during claude start AFTER
		// a codex broadcast runs while c.rec.Backend is provisionally claude.
		claudeBackend.mu.Lock()
		claudeBackend.onStart = func(spec StartSpec) (Process, error) {
			rev, _, err := reg.SetActiveWithRevision(BackendCodex, "codex-b")
			if err != nil {
				return nil, err
			}
			_, _, _ = env.runner.QueueHarnessAccountSlotAt(BackendCodex, "codex-b", rev)
			return nil, errors.New("simulated target start failure")
		}
		claudeBackend.mu.Unlock()
		if err := env.runner.SwitchHarness(context.Background(), lead.ID, HarnessSwitchSpec{Backend: BackendClaude}); err == nil {
			t.Fatal("expected SwitchHarness failure")
		}
		afterRollback := env.runner.conv(lead.ID).record()
		if afterRollback.Backend != BackendCodex || afterRollback.PendingAccountSlotID != "codex-b" {
			t.Fatalf("after SwitchHarness rollback = (backend=%q pending=%q), want (codex, codex-b)",
				afterRollback.Backend, afterRollback.PendingAccountSlotID)
		}

		// Part 2: Successful SwitchHarness(codex -> claude) must launch claude on
		// claude-work, bind AccountSlotID=claude-work & AccountSlotRev=claudeRev1,
		// and NOT retain codex's higher revision (so claude rev=2 updates it!).
		var launchedClaudeSpec StartSpec
		claudeBackend.mu.Lock()
		claudeBackend.onStart = func(spec StartSpec) (Process, error) {
			launchedClaudeSpec = spec
			return claudeBackend.wsCompactBackend.Start(context.Background(), spec)
		}
		claudeBackend.mu.Unlock()
		if err := env.runner.SwitchHarness(context.Background(), lead.ID, HarnessSwitchSpec{Backend: BackendClaude}); err != nil {
			t.Fatalf("SwitchHarness(claude) failed: %v", err)
		}
		if launchedClaudeSpec.AccountConfigDir != claudeWorkDir {
			t.Fatalf("switched claude launch AccountConfigDir = %q, want %q", launchedClaudeSpec.AccountConfigDir, claudeWorkDir)
		}
		afterSwitch := env.runner.conv(lead.ID).record()
		if afterSwitch.Backend != BackendClaude || afterSwitch.AccountSlotID != "claude-work" || afterSwitch.PendingAccountSlotID != "" || afterSwitch.AccountSlotRev != claudeRev1 {
			t.Fatalf("after successful SwitchHarness = (backend=%q slot=%q pending=%q rev=%d), want (claude, claude-work, \"\", %d)",
				afterSwitch.Backend, afterSwitch.AccountSlotID, afterSwitch.PendingAccountSlotID, afterSwitch.AccountSlotRev, claudeRev1)
		}
		// Subsequent destination-harness switch (rev=2, still < source codex rev 7!)
		// MUST be accepted and queue claude-alt.
		claudeRev2, _, err := reg.SetActiveWithRevision(BackendClaude, "claude-alt")
		if err != nil {
			t.Fatal(err)
		}
		q, _, err := env.runner.QueueHarnessAccountSlotAt(BackendClaude, "claude-alt", claudeRev2)
		if err != nil || q != 1 {
			t.Fatalf("post-switch QueueHarnessAccountSlotAt(claude-alt, %d) = (queued=%d, err=%v), want (1, nil)", claudeRev2, q, err)
		}
		if got := env.runner.conv(lead.ID).record().PendingAccountSlotID; got != "claude-alt" {
			t.Fatalf("post-switch PendingAccountSlotID = %q, want claude-alt", got)
		}
	})
}

// TestFailedSwitchNowDoesNotSuppressInFlightBroadcast verifies Item 4:
// if an earlier harness broadcast already updated the harness revision/cursor
// (in flight before reaching c.do) and SwitchConversationAccountSlotNow enters
// first and fails (Path 2a + 2b fail), the failed switch must not have advanced
// c.harnessSlotCursor, so the earlier in-flight broadcast callback is still
// applied instead of silently dropped.
func TestFailedSwitchNowDoesNotSuppressInFlightBroadcast(t *testing.T) {
	t.Parallel()
	runner, b, id, _, _ := setupSlotRegressionLead(t)
	slotADir := filepath.Join(t.TempDir(), "codex-slot-a")
	_ = os.MkdirAll(slotADir, 0o700)
	if _, err := runner.opts.AccountSlots.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: BackendCodex, Label: "A", ConfigDir: slotADir}); err != nil {
		t.Fatal(err)
	}

	// Simulate an earlier harness switch to slot-a that has already committed
	// rev=1 in AccountSlots & Runner.harnessSlotCursor, while its per-conv
	// applyQueuedAccountSlot callback has not yet executed on c.loop().
	revA, _, err := runner.opts.AccountSlots.SetActiveWithRevision(BackendCodex, "slot-a")
	if err != nil {
		t.Fatal(err)
	}
	inFlightCur := slotCursor{rev: revA}
	runner.mu.Lock()
	if runner.harnessSlotCursor == nil {
		runner.harnessSlotCursor = map[string]slotCursor{}
	}
	if runner.harnessSlotTarget == nil {
		runner.harnessSlotTarget = map[string]string{}
	}
	runner.harnessSlotCursor[BackendCodex] = inFlightCur
	runner.harnessSlotTarget[BackendCodex] = "slot-a"
	runner.mu.Unlock()

	// Make Path 2b fail when SwitchConversationAccountSlotNow runs.
	b.mu.Lock()
	b.onStart = func(spec StartSpec) (Process, error) {
		return nil, errors.New("simulated 2b failure")
	}
	b.mu.Unlock()

	if _, err := runner.SwitchConversationAccountSlotNow(id, "slot-b"); err == nil {
		t.Fatal("expected SwitchConversationAccountSlotNow(slot-b) to fail")
	}

	// Now the earlier in-flight broadcast callback (cur == admitCur == {rev: 1})
	// reaches c.loop(): it must NOT be rejected by the failed SwitchNow.
	c := runner.conv(id)
	var queued, skipped bool
	if !c.do(func() {
		queued, skipped = c.applyQueuedAccountSlot(BackendCodex, "slot-a", inFlightCur)
	}) {
		t.Fatal("conv loop ended unexpectedly")
	}
	if !queued || skipped {
		t.Fatalf("earlier in-flight broadcast was suppressed: queued=%v skipped=%v, want (true, false)", queued, skipped)
	}
	got := c.record()
	if got.PendingAccountSlotID != "slot-a" || got.AccountSlotRev != revA {
		t.Fatalf("after earlier in-flight broadcast = (pending=%q rev=%d), want (slot-a, %d)",
			got.PendingAccountSlotID, got.AccountSlotRev, revA)
	}
}

// TestQueueHarnessAccountSlotAtIgnoresStaleRevision verifies Item 5:
// out-of-order QueueHarnessAccountSlotAt calls (e.g. delayed HTTP request A
// arriving after newer HTTP request B) ignore the stale lower revision so
// neither resident conversations nor deferred parked targets regress.
func TestQueueHarnessAccountSlotAtIgnoresStaleRevision(t *testing.T) {
	t.Parallel()
	slotADir := filepath.Join(t.TempDir(), "slot-a")
	slotBDir := filepath.Join(t.TempDir(), "slot-b")
	_ = os.MkdirAll(slotADir, 0o700)
	_ = os.MkdirAll(slotBDir, 0o700)
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)

	h, _ := agentHarness(t, func(o *Options) {
		o.ParkIdleChildren = true
		o.AccountSlots = reg
	})
	liveID, liveProc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "live", Tier: "small", Authority: "read-only"})
	parkedID, parkedProc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parked", Tier: "small", Authority: "read-only"})
	backend := h.record(liveID).Backend
	_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: backend, Label: "A", ConfigDir: slotADir})
	_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: backend, Label: "B", ConfigDir: slotBDir})

	parkedProc.reply("done")
	eventually(t, "parked child settled", func() bool {
		rec := h.record(parkedID)
		return rec.LastTurn != nil && !rec.TurnOpen
	})
	h.asleep(parkedID)
	eventually(t, "child parked", func() bool { return h.runner.isParked(parkedID) && !h.runner.residentConv(parkedID) })

	// Request A commits rev=1 (slot-a) and pauses; Request B commits rev=2 (slot-b)
	// and ALSO pauses before running QueueHarnessAccountSlotAt (runner prev.rev is still 0!).
	revA, _, err := reg.SetActiveWithRevision(backend, "slot-a")
	if err != nil {
		t.Fatal(err)
	}
	revB, _, err := reg.SetActiveWithRevision(backend, "slot-b")
	if err != nil || revB <= revA {
		t.Fatalf("revs = (%d, %d)", revA, revB)
	}
	// Delayed Request A resumes FIRST while runner's prev.rev is still 0:
	// authoritative registry revision (regRev=2) MUST reject revA=1 immediately!
	qEarlyA, sEarlyA, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-a", revA)
	if err != nil || qEarlyA != 0 || sEarlyA != 0 {
		t.Fatalf("stale-before-B QueueHarnessAccountSlotAt(slot-a, %d) = (%d, %d, %v), want (0, 0, nil)", revA, qEarlyA, sEarlyA, err)
	}
	if got := h.runner.conv(liveID).record().PendingAccountSlotID; got != "" {
		t.Fatalf("delayed Request A leaked pending slot %q before Request B ran", got)
	}

	// Now Request B fans out revB=2: accepted cleanly.
	qB, _, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-b", revB)
	if err != nil || qB != 1 {
		t.Fatalf("QueueHarnessAccountSlotAt(slot-b, %d) = (queued=%d, err=%v), want (1, nil)", revB, qB, err)
	}
	// Delayed Request A resumes again after B: still ignored completely!
	qA, sA, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-a", revA)
	if err != nil || qA != 0 || sA != 0 {
		t.Fatalf("stale QueueHarnessAccountSlotAt(slot-a, %d) = (%d, %d, %v), want (0, 0, nil)", revA, qA, sA, err)
	}
	if got := h.runner.conv(liveID).record().PendingAccountSlotID; got != "slot-b" {
		t.Fatalf("live resident regressed to %q, want slot-b", got)
	}
	c := h.runner.unpark(parkedID)
	if c == nil {
		t.Fatal("unpark returned nil")
	}
	if got := c.record(); got.AccountSlotID != "slot-b" && got.PendingAccountSlotID != "slot-b" {
		t.Fatalf("unparked child regressed to (active=%q pending=%q), want slot-b", got.AccountSlotID, got.PendingAccountSlotID)
	}
	liveProc.reply("done")
}

// TestUnparkPostPublicationFanOutDirectBindsSessionlessChild verifies that when
// a parked child without a native SessionID (SessionID == "" && proc == nil)
// enters r.convs and finishes startup reconciliation on slot-a, and a regular
// harness fan-out to slot-b arrives before unpark returns (e.g. while Mail.Watch
// runs), applyQueuedAccountSlot direct-binds slot-b (rather than leaving only
// PendingAccountSlotID=slot-b) so the first ordinary turn launches on slot-b.
func TestUnparkPostPublicationFanOutDirectBindsSessionlessChild(t *testing.T) {
	t.Parallel()
	slotADir := filepath.Join(t.TempDir(), "slot-a")
	slotBDir := filepath.Join(t.TempDir(), "slot-b")
	_ = os.MkdirAll(slotADir, 0o700)
	writeTestClaudeAuth(t, slotADir, "tok-test")
	_ = os.MkdirAll(slotBDir, 0o700)
	writeTestClaudeAuth(t, slotBDir, "tok-test")
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)

	var targetID atomic.Value
	entered := make(chan struct{})
	release := make(chan struct{})
	h, _ := agentHarness(t, func(o *Options) {
		o.ParkIdleChildren = true
		o.AccountSlots = reg
		o.afterUnparkStartupReconcile = func(id string) {
			if want, _ := targetID.Load().(string); want != "" && id == want {
				close(entered)
				<-release
			}
		}
	})
	a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work-1", Tier: "small", Authority: "read-only"})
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
	if sid := h.record(a).SessionID; sid != "" {
		t.Fatalf("expected empty SessionID, got %q", sid)
	}

	// Switch harness to slot-a before unpark starts so startup reconcile adopts slot-a.
	revA, _, err := reg.SetActiveWithRevision(backend, "slot-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-a", revA); err != nil {
		t.Fatal(err)
	}

	// Begin unpark; pause AFTER r.convs publication and startup reconcile, right
	// before Mail.Watch / unpark return.
	targetID.Store(a)
	unparkDone := make(chan *conv, 1)
	go func() {
		unparkDone <- h.runner.unpark(a)
	}()
	<-entered
	// Regular fan-out delivers slot-b to the newly published, processless,
	// sessionless conversation while unpark is still completing.
	revB, _, err := reg.SetActiveWithRevision(backend, "slot-b")
	if err != nil {
		t.Fatal(err)
	}
	q, s, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-b", revB)
	if err != nil || q != 1 || s != 0 {
		t.Fatalf("post-publication QueueHarnessAccountSlotAt(slot-b, %d) = (%d, %d, %v), want (1, 0, nil)", revB, q, s, err)
	}
	close(release)
	c := <-unparkDone
	if c == nil {
		t.Fatal("unpark returned nil")
	}
	if rec := c.record(); rec.AccountSlotID != "slot-b" || rec.PendingAccountSlotID != "" {
		t.Fatalf("post-publication fan-out record = (active=%q pending=%q), want direct-bound (slot-b, empty)",
			rec.AccountSlotID, rec.PendingAccountSlotID)
	}

	// First ordinary turn must launch directly on slot-b (NOT slot-a!).
	if _, err := h.runner.Send(a, "ordinary turn after unpark"); err != nil {
		t.Fatalf("Send(a): %v", err)
	}
	eventually(t, "second process started on slot-b", func() bool {
		h.backend.mu.Lock()
		defer h.backend.mu.Unlock()
		return len(h.backend.starts) >= 2
	})
	h.backend.mu.Lock()
	secondSpec := h.backend.starts[1]
	secondProc := h.backend.procs[1]
	h.backend.mu.Unlock()
	if secondSpec.AccountConfigDir != slotBDir {
		t.Fatalf("first ordinary turn AccountConfigDir = %q, want slot-b %q", secondSpec.AccountConfigDir, slotBDir)
	}
	secondProc.reply("done 2")
}

// legacyMutateAgentJSON simulates a pre-revision (53ce28f95) daemon reading
// agent.json, mutating known fields (backend, account_slot_id,
// pending_account_slot) while preserving unknown top-level members
// (account_slot_rev, account_slot_stamp) verbatim in rec.unknown.
func legacyMutateAgentJSON(t *testing.T, dir string, mutate func(m map[string]json.RawMessage)) {
	t.Helper()
	path := recordPath(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read agent.json: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal agent.json: %v", err)
	}
	mutate(m)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal agent.json: %v", err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatalf("write agent.json: %v", err)
	}
}

// legacyMutateAccountSlotsJSON simulates a pre-revision (53ce28f95) daemon
// mutating account-slots.json active/slots while preserving unknown top-level
// keys (active_revisions, active_rev_slots) verbatim in doc.extra.
func legacyMutateAccountSlotsJSON(t *testing.T, path string, mutate func(active map[string]string, slots *[]wscred.AccountSlot)) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read account-slots.json: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("unmarshal account-slots.json: %v", err)
	}
	var active map[string]string
	if err := json.Unmarshal(top["active"], &active); err != nil {
		t.Fatalf("unmarshal active: %v", err)
	}
	if active == nil {
		active = map[string]string{}
	}
	var slots []wscred.AccountSlot
	if err := json.Unmarshal(top["slots"], &slots); err != nil {
		t.Fatalf("unmarshal slots: %v", err)
	}
	mutate(active, &slots)
	top["active"], _ = json.Marshal(active)
	top["slots"], _ = json.Marshal(slots)
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		t.Fatalf("marshal account-slots.json: %v", err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
		t.Fatalf("write account-slots.json: %v", err)
	}
}

// TestDowngradeLegacyWriterSlotProvenance verifies T0 downgrade/re-upgrade
// provenance handling for both Record (account_slot_rev + account_slot_stamp)
// and account-slots.json (active_revisions + active_rev_slots) by simulating
// the 53ce28f95 legacy writer mutating authoritative fields while preserving
// unknown JSON members verbatim.
func TestDowngradeLegacyWriterSlotProvenance(t *testing.T) {
	t.Parallel()
	t.Run("old_SwitchHarness_A_to_B_accepts_B_lower_revisions", func(t *testing.T) {
		codexADir := filepath.Join(t.TempDir(), "codex-a")
		claudeADir := filepath.Join(t.TempDir(), "claude-a")
		claudeBDir := filepath.Join(t.TempDir(), "claude-b")
		_ = os.MkdirAll(codexADir, 0o700)
		_ = os.MkdirAll(claudeADir, 0o700)
		_ = os.MkdirAll(claudeBDir, 0o700)
		regPath := filepath.Join(t.TempDir(), wscred.AccountSlotsFileName)
		reg := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(reg.Close)
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "codex-a", Harness: BackendCodex, Label: "Codex A", ConfigDir: codexADir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "claude-a", Harness: BackendClaude, Label: "Claude A", ConfigDir: claudeADir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "claude-b", Harness: BackendClaude, Label: "Claude B", ConfigDir: claudeBDir})

		// Advance codex to rev=10 and claude to rev=2.
		for i := 0; i < 5; i++ {
			if _, _, err := reg.SetActiveWithRevision(BackendCodex, "codex-a"); err != nil {
				t.Fatal(err)
			}
			if _, _, err := reg.SetActiveWithRevision(BackendCodex, wscred.DefaultAccountSlotID); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := reg.SetActiveWithRevision(BackendClaude, "claude-b"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := reg.SetActiveWithRevision(BackendClaude, "claude-a"); err != nil {
			t.Fatal(err)
		}

		lh := newLeadHarness(t)
		codexReg := BuiltinBackendRegistrations()[BackendCodex]
		codexReg.Backend = &wsCompactBackend{}
		lh.opts.Backends[BackendCodex] = codexReg
		lh.opts.AccountSlots = reg
		lh.start()
		leadID := lh.lead(BackendCodex, LeadOptions{}).ID
		if rec := lh.record(leadID); rec.AccountSlotRev != 10 || rec.AccountSlotStamp == nil || rec.AccountSlotStamp.Harness != BackendCodex {
			t.Fatalf("initial codex lead stamp = (rev=%d stamp=%+v), want (10, codex)", rec.AccountSlotRev, rec.AccountSlotStamp)
		}
		lh.runner.Close()

		// Simulate downgrade to 53ce28f95: old SwitchHarness changes backend
		// codex -> claude and sets claude-a while preserving unknown
		// account_slot_rev=10 and account_slot_stamp={harness:codex,...}.
		legacyMutateAgentJSON(t, wsdashboard.SessionDir(lh.dir, leadID), func(m map[string]json.RawMessage) {
			m["backend"] = json.RawMessage(`"claude"`)
			m["profile"] = json.RawMessage(`"claude-lead"`)
			m["account_slot_id"] = json.RawMessage(`"claude-a"`)
			delete(m, "pending_account_slot")
			m["backend_session_id"] = json.RawMessage(`"claude-sid-1"`)
		})

		// Re-upgrade: reload registry and runner.
		reg2 := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(reg2.Close)
		lh.opts.AccountSlots = reg2
		lh.start()

		// Broadcast claude rev=3 (< stale codex rev=10!): MUST be accepted!
		rev3, _, err := reg2.SetActiveWithRevision(BackendClaude, "claude-b")
		if err != nil || rev3 != 3 {
			t.Fatalf("SetActiveWithRevision(claude, claude-b) = (%d, %v), want 3", rev3, err)
		}
		q, _, err := lh.runner.QueueHarnessAccountSlotAt(BackendClaude, "claude-b", rev3)
		if err != nil || q != 1 {
			t.Fatalf("QueueHarnessAccountSlotAt(claude-b, 3) after legacy SwitchHarness = (queued=%d, err=%v), want (1, nil)", q, err)
		}
		got := lh.record(leadID)
		if got.PendingAccountSlotID != "claude-b" || got.AccountSlotRev != 3 {
			t.Fatalf("lead after claude rev=3 = (pending=%q rev=%d), want (claude-b, 3)", got.PendingAccountSlotID, got.AccountSlotRev)
		}
		if got.AccountSlotStamp == nil || got.AccountSlotStamp.Harness != BackendClaude || got.AccountSlotStamp.Pending != "claude-b" {
			t.Fatalf("lead stamp after claude rev=3 = %+v, want claude/pending=claude-b", got.AccountSlotStamp)
		}
	})

	t.Run("old_explicit_per_session_choice_preserved_on_reupgrade", func(t *testing.T) {
		slotADir := filepath.Join(t.TempDir(), "slot-a")
		slotBDir := filepath.Join(t.TempDir(), "slot-b")
		slotCDir := filepath.Join(t.TempDir(), "slot-c")
		_ = os.MkdirAll(slotADir, 0o700)
		_ = os.MkdirAll(slotBDir, 0o700)
		_ = os.MkdirAll(slotCDir, 0o700)
		regPath := filepath.Join(t.TempDir(), wscred.AccountSlotsFileName)
		reg := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(reg.Close)

		h, _ := agentHarness(t, func(o *Options) {
			o.ParkIdleChildren = true
			o.AccountSlots = reg
		})
		a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
		backend := h.record(a).Backend
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: backend, Label: "A", ConfigDir: slotADir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: backend, Label: "B", ConfigDir: slotBDir})
		_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-c", Harness: backend, Label: "C", ConfigDir: slotCDir})

		ap.events <- Event{SessionID: "sid-explicit-1"}
		ap.reply("done 1")
		eventually(t, "turn 1 settled", func() bool {
			rec := h.record(a)
			return rec.LastTurn != nil && !rec.TurnOpen && rec.SessionID == "sid-explicit-1"
		})
		// Set global active to slot-a (rev=1), park child with stamped rev=1.
		rev1, _, err := reg.SetActiveWithRevision(backend, "slot-a")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := h.runner.QueueHarnessAccountSlotAt(backend, "slot-a", rev1); err != nil {
			t.Fatal(err)
		}
		h.asleep(a)
		eventually(t, "child parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })
		h.runner.Close()

		// Simulate downgrade to 53ce28f95: legacy daemon performs an explicit
		// per-session switch on child (account_slot_id="slot-b", pending="")
		// while preserving unknown account_slot_rev=1 and account_slot_stamp
		// (which still recorded slot_id="default", pending="slot-a").
		legacyMutateAgentJSON(t, wsdashboard.SessionDir(h.dir, a), func(m map[string]json.RawMessage) {
			m["account_slot_id"] = json.RawMessage(`"slot-b"`)
			delete(m, "pending_account_slot")
		})

		// Re-upgrade: unpark child -> explicit slot-b MUST NOT be silently
		// overwritten back to older global slot-a!
		reg2 := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(reg2.Close)
		h.config.AccountSlots = reg2
		h.start()
		c := h.runner.unpark(a)
		if c == nil {
			t.Fatal("unpark returned nil")
		}
		if got := c.record(); got.AccountSlotID != "slot-b" || got.PendingAccountSlotID != "" {
			t.Fatalf("legacy explicit per-session choice overwritten on re-upgrade: active=%q pending=%q, want (slot-b, empty)",
				got.AccountSlotID, got.PendingAccountSlotID)
		}

		// A NEWER global switch (rev=2 -> slot-c) after re-upgrade MUST still
		// reconcile cleanly even across another restart while parked!
		eventually(t, "child re-parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })
		rev2, _, err := reg2.SetActiveWithRevision(backend, "slot-c")
		if err != nil || rev2 <= rev1 {
			t.Fatalf("SetActiveWithRevision(slot-c) = (%d, %v)", rev2, err)
		}
		h.runner.Close()
		reg3 := wscred.NewAccountSlotRegistry(regPath)
		t.Cleanup(reg3.Close)
		h.config.AccountSlots = reg3
		h.start()
		c2 := h.runner.unpark(a)
		if c2 == nil {
			t.Fatal("second unpark returned nil")
		}
		if got := c2.record(); got.PendingAccountSlotID != "slot-c" || got.AccountSlotRev != rev2 {
			t.Fatalf("post-upgrade newer global switch = (active=%q pending=%q rev=%d), want pending=slot-c rev=%d",
				got.AccountSlotID, got.PendingAccountSlotID, got.AccountSlotRev, rev2)
		}
	})

	t.Run("old_active_mutation_and_removal_reconcile_cleanly", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			mutate     func(backend string, active map[string]string, slots *[]wscred.AccountSlot)
			wantTarget string
		}{
			{
				name: "legacy_SetActive_to_slot_b",
				mutate: func(backend string, active map[string]string, _ *[]wscred.AccountSlot) {
					active[backend] = "slot-b"
				},
				wantTarget: "slot-b",
			},
			{
				name: "legacy_RemoveSlot_active_fallback_to_default",
				mutate: func(backend string, active map[string]string, slots *[]wscred.AccountSlot) {
					delete(active, backend)
					var kept []wscred.AccountSlot
					for _, s := range *slots {
						if !(s.Harness == backend && s.ID == "slot-a") {
							kept = append(kept, s)
						}
					}
					*slots = kept
				},
				wantTarget: wscred.DefaultAccountSlotID,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				slotADir := filepath.Join(t.TempDir(), "slot-a")
				slotBDir := filepath.Join(t.TempDir(), "slot-b")
				_ = os.MkdirAll(slotADir, 0o700)
				_ = os.MkdirAll(slotBDir, 0o700)
				writeTestClaudeAuth(t, slotADir, "tok-a")
				writeTestClaudeAuth(t, slotBDir, "tok-b")
				fixtureHome := t.TempDir()
				writeTestClaudeAuth(t, filepath.Join(fixtureHome, ".claude"), "tok-default")
				regPath := filepath.Join(t.TempDir(), wscred.AccountSlotsFileName)
				reg := wscred.NewAccountSlotRegistry(regPath)
				t.Cleanup(reg.Close)

				h, _ := agentHarness(t, func(o *Options) {
					o.ParkIdleChildren = true
					o.AccountSlots = reg
					o.ExplicitHome = fixtureHome
				})
				// Spawn a child after slot-a is active at rev=1 so child starts on slot-a (rev=1).
				backend := BackendClaude
				_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: backend, Label: "A", ConfigDir: slotADir})
				_, _ = reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: backend, Label: "B", ConfigDir: slotBDir})
				if _, _, err := reg.SetActiveWithRevision(backend, "slot-a"); err != nil {
					t.Fatal(err)
				}
				a, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
				ap.reply("done 1")
				eventually(t, "turn 1 settled", func() bool {
					rec := h.record(a)
					return rec.LastTurn != nil && !rec.TurnOpen
				})
				h.asleep(a)
				eventually(t, "child parked", func() bool { return h.runner.isParked(a) && !h.runner.residentConv(a) })
				if rec := h.record(a); rec.AccountSlotID != "slot-a" || rec.AccountSlotRev != 1 {
					t.Fatalf("parked child initial binding = (slot=%q rev=%d), want (slot-a, 1)", rec.AccountSlotID, rec.AccountSlotRev)
				}
				h.runner.Close()

				// Legacy 53ce28f95 daemon mutates account-slots.json active (or removes active slot-a)
				// while preserving unknown active_revisions={"...":1} and active_rev_slots={"...":"slot-a"}.
				legacyMutateAccountSlotsJSON(t, regPath, func(active map[string]string, slots *[]wscred.AccountSlot) {
					tc.mutate(backend, active, slots)
				})

				// Re-upgrade: registry detects active != active_rev_slots, bumps
				// active_revisions to 2, and unparking child reconciles cleanly!
				reg2 := wscred.NewAccountSlotRegistry(regPath)
				t.Cleanup(reg2.Close)
				if err := reg2.Load(); err != nil {
					t.Fatal(err)
				}
				h.config.AccountSlots = reg2
				h.start()
				c := h.runner.unpark(a)
				if c == nil {
					t.Fatal("unpark returned nil")
				}
				got := c.record()
				if wscred.NormalizeAccountSlotID(got.AccountSlotID) != tc.wantTarget || got.PendingAccountSlotID != "" || got.AccountSlotRev != 2 {
					t.Fatalf("re-upgraded child after %s = (active=%q pending=%q rev=%d), want (%q, \"\", 2)",
						tc.name, got.AccountSlotID, got.PendingAccountSlotID, got.AccountSlotRev, tc.wantTarget)
				}
			})
		}
	})
}
