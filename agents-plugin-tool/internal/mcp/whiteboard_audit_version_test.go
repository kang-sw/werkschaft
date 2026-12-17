package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestWhiteboardAuditVersion(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	boards := f.s.sessions.boards
	for _, args := range [][2]string{{f.root, "unheld"}, {"", f.replyID()}, {f.root, ""}} {
		if got := boards.AuditVersion(args[0], args[1]); got != "" {
			t.Fatalf("unheld version = %q", got)
		}
	}
	if _, err := os.Stat(boards.boardDirForReplyID("unheld")); !os.IsNotExist(err) {
		t.Fatalf("peek created an unheld board: %v", err)
	}
	f.update(t, `<wb:topic name="alpha" label="Alpha"><wb:log>One</wb:log></wb:topic>`)
	dir := boards.boardDirForKey(f.key)
	boards.mu.Lock()
	slot := boards.slots[dir]
	due := slot.due
	boards.mu.Unlock()
	slot.mu.Lock()
	want := fmt.Sprintf("%d:%d", slot.board.Instance(), slot.board.Revision())
	slot.mu.Unlock()
	first := boards.AuditVersion(f.root, f.replyID())
	if first != want {
		t.Fatalf("version = %q, want %q", first, want)
	}
	boards.mu.Lock()
	after := slot.due
	boards.mu.Unlock()
	if !after.Equal(due) {
		t.Fatalf("peek renewed lease: %v -> %v", due, after)
	}
	f.update(t, `<wb:topic name="alpha"><wb:log>Two</wb:log></wb:topic>`)
	second := boards.AuditVersion(f.root, f.replyID())
	if second == first || strings.Split(second, ":")[0] != strings.Split(first, ":")[0] {
		t.Fatalf("mutation version = %q, before %q", second, first)
	}
	// Expire synchronously at a known boundary instead of waiting for a timer.
	boards.mu.Lock()
	slot.timer.Stop()
	slot.due = time.Time{}
	boards.mu.Unlock()
	boards.expire(dir, slot)
	if got := boards.AuditVersion(f.root, f.replyID()); got != "" {
		t.Fatalf("expired board version = %q", got)
	}
	// A normal board reader reopens it; the fingerprint must distinguish this
	// instance even if its persisted revision is unchanged.
	if err := boards.use(f.root, f.key, nil, true, func(*whiteboardSlot) error { return nil }); err != nil {
		t.Fatal(err)
	}
	third := boards.AuditVersion(f.root, f.replyID())
	if third == "" || strings.Split(third, ":")[0] == strings.Split(second, ":")[0] {
		t.Fatalf("reopened version = %q, before %q", third, second)
	}
}

type auditAlarmTimer struct {
	f       func()
	stopped bool
}

func TestAlarmBoardSnapshotNoActivityIO(t *testing.T) {
	// FileIOCounters is process-global; unrelated fixtures can retain background
	// writers after returning. Run this regression in a fresh process instead of
	// weakening its zero-I/O assertion or serializing only cooperating tests.
	const isolated = "WS_TEST_ALARM_IO_ISOLATED"
	if os.Getenv(isolated) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe, "-test.run=^TestAlarmBoardSnapshotNoActivityIO$", "-test.v")
		cmd.Env = append(os.Environ(), isolated+"=1")
		out, err := cmd.CombinedOutput()
		t.Logf("isolated alarm I/O test:\n%s", out)
		if err != nil {
			t.Fatalf("isolated alarm I/O test: %v", err)
		}
		return
	}

	f := newWhiteboardFixture(t)
	boards := f.s.sessions.boards
	var boardOps int
	boards.options.Observe = func(string) { boardOps++ }
	f.update(t, `<wb:topic name="alpha"><wb:log>Initial</wb:log></wb:topic>`)

	dir := t.TempDir()
	releaseRing := wslive.PinRing(dir)
	t.Cleanup(func() { _ = releaseRing() })
	if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingUser, Text: "initial"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := wslive.ReadRing(dir); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	lead := f.replyID()
	store, err := wsalarm.Open(filepath.Join(t.TempDir(), wsalarm.StoreName), wsalarm.WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	var alarm wsalarm.Alarm

	var timers []*auditAlarmTimer
	var snapshots int
	var stage1Calls int
	var stage1Prompt string
	var deliveries int
	watcher := wsalarm.NewWatcher(wsalarm.WatcherOptions{
		Store:        store,
		ReadRingTail: wslive.ReadPinnedRingTail,
		BoardVersion: boards.AuditVersion,
		BoardSnapshot: func(root, replyID string) ([]byte, error) {
			snapshots++
			payload, _, err := boards.AuditSnapshotNoActivity(root, replyID, "")
			return payload, err
		},
		AfterFunc: func(d time.Duration, fn func()) func() {
			if d != wsalarm.DefaultDebounceDelay {
				t.Fatalf("debounce delay = %v", d)
			}
			timer := &auditAlarmTimer{f: fn}
			timers = append(timers, timer)
			return func() { timer.stopped = true }
		},
		RunStage1: func(_ context.Context, _, _, _, prompt, _ string, _ json.RawMessage) (string, error) {
			stage1Calls++
			stage1Prompt = prompt
			return fmt.Sprintf(`{"suspected":[{"alarm_id":%q,"urgency":"alarm","reason":"reason","evidence":"evidence"}]}`, alarm.ID), nil
		},
		DeliverCheck: func(_ string, _ uint64, message string) error {
			deliveries++
			if message == "" {
				t.Fatal("empty alarm-check delivery")
			}
			return nil
		},
	})
	t.Cleanup(watcher.Close)

	dirBoard := boards.boardDirForKey(f.key)
	readDue := func() time.Time {
		boards.mu.Lock()
		defer boards.mu.Unlock()
		return boards.slots[dirBoard].due
	}
	due := readDue()
	fileOps := wsstate.FileIOCounters()["file_io_total"]
	storeOps := store.Ops()
	boardSQLiteOps := boardOps
	watcher.OnLeadIdle(lead, wsalarm.IdleSnapshot{Root: f.root, RingDir: dir})
	if len(timers) != 0 {
		t.Errorf("no-alarm timers: before=0 after=%d", len(timers))
	}
	if snapshots != 0 {
		t.Errorf("no-alarm snapshots: before=0 after=%d", snapshots)
	}
	if got := store.Ops(); got != storeOps {
		t.Errorf("no-alarm store operations: before=%d after=%d", storeOps, got)
	}
	if got := wsstate.FileIOCounters()["file_io_total"]; got != fileOps {
		t.Errorf("no-alarm file I/O: before=%d after=%d", fileOps, got)
	}
	if boardOps != boardSQLiteOps {
		t.Errorf("no-alarm board operations: before=%d after=%d", boardSQLiteOps, boardOps)
	}
	if got := readDue(); !got.Equal(due) {
		t.Fatalf("no-alarm idle renewed lease: %v -> %v", due, got)
	}

	tail, ok := wslive.ReadPinnedRingTail(dir, 1)
	if !ok || len(tail) != 1 {
		t.Fatalf("pinned ring tail = %+v, %v", tail, ok)
	}
	fp := wsalarm.ActivityFingerprint{RingTailName: tail[0].Name, BoardVersion: boards.AuditVersion(f.root, f.replyID())}
	alarm, _, _, err = store.Add(lead, "workers finished", fp)
	if err != nil {
		t.Fatal(err)
	}
	storeOps = store.Ops()
	fileOps = wsstate.FileIOCounters()["file_io_total"]
	boardSQLiteOps = boardOps
	due = readDue()
	version := boards.AuditVersion(f.root, f.replyID())
	if version == "" || boards.AuditVersion(f.root, f.replyID()) != version {
		t.Fatalf("unchanged board fingerprint = %q", version)
	}
	watcher.OnLeadIdle(lead, wsalarm.IdleSnapshot{Root: f.root, RingDir: dir})
	if len(timers) != 0 || snapshots != 0 || store.Ops() != storeOps || wsstate.FileIOCounters()["file_io_total"] != fileOps || boardOps != boardSQLiteOps {
		t.Fatal("unchanged-fingerprint idle path touched storage")
	}
	if got := readDue(); !got.Equal(due) {
		t.Fatalf("unchanged-fingerprint idle renewed lease: %v -> %v", due, got)
	}

	f.update(t, `<wb:topic name="alpha"><wb:log>Changed</wb:log></wb:topic>`)
	due = readDue()
	fileOps = wsstate.FileIOCounters()["file_io_total"]
	boardSQLiteOps = boardOps
	watcher.OnLeadIdle(lead, wsalarm.IdleSnapshot{Root: f.root, RingDir: dir})
	if len(timers) != 1 || snapshots != 0 || store.Ops() != storeOps || wsstate.FileIOCounters()["file_io_total"] != fileOps || boardOps != boardSQLiteOps {
		t.Fatal("debounce path touched storage")
	}
	if got := readDue(); !got.Equal(due) {
		t.Fatalf("debounce renewed lease: %v -> %v", due, got)
	}

	timers[0].f()
	if stage1Calls != 1 || snapshots != 1 || deliveries != 1 || !strings.Contains(stage1Prompt, "Changed") {
		t.Fatalf("stage1 snapshot: calls=%d snapshots=%d deliveries=%d prompt=%q", stage1Calls, snapshots, deliveries, stage1Prompt)
	}
	if store.Ops() != storeOps || wsstate.FileIOCounters()["file_io_total"] != fileOps || boardOps != boardSQLiteOps {
		t.Fatal("stage1 snapshot touched storage")
	}
	if got := readDue(); !got.Equal(due) {
		t.Fatalf("stage1 snapshot renewed lease: %v -> %v", due, got)
	}

	watcher.OnLeadTurnSettled(lead, wsalarm.TurnSnapshot{AlarmCheckOnly: true, Root: f.root, RingDir: dir, TurnReply: "check"})
	if _, ok := store.Rejection(lead, alarm.ID); !ok {
		t.Fatal("alarm check did not record rejection")
	}
	if store.Ops() != storeOps || wsstate.FileIOCounters()["file_io_total"] != fileOps || boardOps != boardSQLiteOps {
		t.Fatal("rejection touched storage")
	}
	if got := readDue(); !got.Equal(due) {
		t.Fatalf("rejection renewed lease: %v -> %v", due, got)
	}

	boards.mu.Lock()
	slot := boards.slots[dirBoard]
	slot.timer.Stop()
	slot.due = time.Unix(1, 0)
	boards.mu.Unlock()
	if _, _, err := boards.AuditSnapshot(f.root, f.replyID(), ""); err != nil {
		t.Fatal(err)
	}
	if got := readDue(); !got.After(time.Unix(1, 0)) {
		t.Fatalf("user audit did not renew lease: %v", got)
	}
}
