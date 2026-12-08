//go:build windows

package wsdirwatch

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"unicode/utf16"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func buildWindowsNotifyBuffer(entries []struct {
	action uint32
	name   string
}) []byte {
	var out []byte
	for i, e := range entries {
		u16 := utf16.Encode([]rune(e.name))
		nameBytes := len(u16) * 2
		recordSize := 12 + nameBytes
		if i < len(entries)-1 {
			// DWORD-align next entry offset.
			recordSize = (recordSize + 3) &^ 3
		}
		rec := make([]byte, recordSize)
		nextOff := uint32(0)
		if i < len(entries)-1 {
			nextOff = uint32(recordSize)
		}
		binary.LittleEndian.PutUint32(rec[0:4], nextOff)
		binary.LittleEndian.PutUint32(rec[4:8], e.action)
		binary.LittleEndian.PutUint32(rec[8:12], uint32(nameBytes))
		for j, ch := range u16 {
			binary.LittleEndian.PutUint16(rec[12+j*2:14+j*2], ch)
		}
		out = append(out, rec...)
	}
	return out
}

func TestWindowsNotifyParsingAndRemovalMatch(t *testing.T) {
	buf := buildWindowsNotifyBuffer([]struct {
		action uint32
		name   string
	}{
		{action: windows.FILE_ACTION_MODIFIED, name: "config.json"},
		{action: windows.FILE_ACTION_MODIFIED, name: "config.json"},
		{action: windows.FILE_ACTION_ADDED, name: "other.json"},
	})
	names, ok := parseWindowsNotifyNames(buf)
	if !ok {
		t.Fatal("parseWindowsNotifyNames reported corrupt on valid buffer")
	}
	if len(names) != 2 || names[0] != "config.json" || names[1] != "other.json" {
		t.Fatalf("parsed names = %v, want [config.json other.json]", names)
	}

	removed, ok := windowsNotifyMentionsRemoval(buf, "config.json")
	if !ok || removed {
		t.Fatalf("modified buffer removal = (%v, %v), want (false, true)", removed, ok)
	}

	removedBuf := buildWindowsNotifyBuffer([]struct {
		action uint32
		name   string
	}{
		{action: windows.FILE_ACTION_ADDED, name: "sibling"},
		{action: windows.FILE_ACTION_REMOVED, name: "CFG"},
	})
	removed, ok = windowsNotifyMentionsRemoval(removedBuf, "cfg")
	if !ok || !removed {
		t.Fatalf("case-insensitive removal = (%v, %v), want (true, true)", removed, ok)
	}

	renamedBuf := buildWindowsNotifyBuffer([]struct {
		action uint32
		name   string
	}{
		{action: windows.FILE_ACTION_RENAMED_OLD_NAME, name: "cfg"},
	})
	removed, ok = windowsNotifyMentionsRemoval(renamedBuf, "cfg")
	if !ok || !removed {
		t.Fatalf("rename-old-name removal = (%v, %v), want (true, true)", removed, ok)
	}

	// Corrupt and partial notify buffers must fail closed.
	corruptNameLen := append([]byte(nil), buf...)
	binary.LittleEndian.PutUint32(corruptNameLen[8:12], 3) // odd UTF-16 byte length
	if _, ok := parseWindowsNotifyNames(corruptNameLen); ok {
		t.Fatal("odd FileNameLength should fail parsing")
	}
	if _, ok := windowsNotifyMentionsRemoval(corruptNameLen, "config.json"); ok {
		t.Fatal("odd FileNameLength should fail removal check")
	}

	if _, ok := parseWindowsNotifyNames(buf[:8]); ok {
		t.Fatal("truncated header should fail parsing")
	}
	corruptNext := append([]byte(nil), buf...)
	binary.LittleEndian.PutUint32(corruptNext[0:4], uint32(len(corruptNext))) // points past last record with non-zero offset
	if _, ok := parseWindowsNotifyNames(corruptNext); ok {
		t.Fatal("NextEntryOffset pointing at EOF without header should fail parsing")
	}
}

func TestWindowsWatchReportsOverflowAndReadFailure(t *testing.T) {
	runCase := func(t *testing.T, name string, triggerParent bool, writeDirBuf []byte, qty uint32, retErr error) {
		t.Helper()
		dirEvent, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		parentEvent, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			_ = windows.CloseHandle(dirEvent)
			t.Fatal(err)
		}
		stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			_ = windows.CloseHandle(dirEvent)
			_ = windows.CloseHandle(parentEvent)
			t.Fatal(err)
		}

		var (
			changedCount atomic.Int64
			failedCount  atomic.Int64
			failedCh     = make(chan struct{}, 1)
		)
		w := &windowsWatcher{
			h:             windows.InvalidHandle,
			dirEvent:      dirEvent,
			dirBuf:        make([]byte, 64),
			dirOverlap:    &windows.Overlapped{HEvent: dirEvent},
			parentH:       windows.InvalidHandle,
			parentEvent:   parentEvent,
			parentBuf:     make([]byte, 64),
			parentOverlap: &windows.Overlapped{HEvent: parentEvent},
			base:          "cfg",
			stopEvent:     stopEvent,
			done:          make(chan struct{}),
			changed:       func(string) { changedCount.Add(1) },
			failed: func() {
				failedCount.Add(1)
				notifySignal(failedCh)
			},
			readChanges: func(windows.Handle, *byte, uint32, bool, uint32, *uint32, *windows.Overlapped, uintptr) error {
				return nil
			},
		}
		w.getOverlapped = func(_ windows.Handle, _ *windows.Overlapped, n *uint32, _ bool) error {
			if len(writeDirBuf) > 0 {
				copy(w.dirBuf, writeDirBuf)
			}
			*n = qty
			return retErr
		}
		go w.run()
		stop := func() {
			w.signalStop()
			<-w.done
		}
		t.Cleanup(stop)

		targetEvent := dirEvent
		if triggerParent {
			targetEvent = parentEvent
		}
		if err := windows.SetEvent(targetEvent); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, name+" triggers failed", failedCh)
		if got := failedCount.Load(); got != 1 {
			t.Fatalf("%s: failedCount = %d, want 1", name, got)
		}
		if got := changedCount.Load(); got != 0 {
			t.Fatalf("%s: changedCount = %d, want 0", name, got)
		}
		stop()
	}

	t.Run("overflow_zero_bytes", func(t *testing.T) {
		runCase(t, "overflow", false, nil, 0, nil)
	})
	t.Run("parent_overflow_zero_bytes", func(t *testing.T) {
		runCase(t, "parent_overflow", true, nil, 0, nil)
	})
	t.Run("read_error", func(t *testing.T) {
		runCase(t, "read_error", false, nil, 0, errors.New("injected GetOverlappedResult failure"))
	})
	t.Run("n_exceeds_buffer", func(t *testing.T) {
		runCase(t, "n_exceeds_buffer", false, nil, 128, nil)
	})
	t.Run("corrupt_notify_chain", func(t *testing.T) {
		corrupt := make([]byte, 16)
		binary.LittleEndian.PutUint32(corrupt[8:12], 99) // FileNameLength past end of record
		runCase(t, "corrupt_notify_chain", false, corrupt, uint32(len(corrupt)), nil)
	})
}

func TestWindowsStartFailsWhenParentUnwatchable(t *testing.T) {
	parent := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(parent, "cfg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	injected := errors.New("injected parent open failure")
	prev := openParentHandle
	openParentHandle = func(*uint16) (windows.Handle, error) {
		return windows.InvalidHandle, injected
	}
	t.Cleanup(func() { openParentHandle = prev })

	stop, err := Start(dir, func(string) {}, func() {})
	if !errors.Is(err, injected) {
		if stop != nil {
			stop()
		}
		t.Fatalf("Start error = %v, want %v", err, injected)
	}
	// Verify Start closed dir's handle on parent setup failure so dir can be removed cleanly.
	if err := os.Remove(dir); err != nil {
		t.Fatalf("remove dir after failed Start: %v", err)
	}
}
