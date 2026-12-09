//go:build windows

package wsdirwatch

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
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
		dirH := windows.Handle(0x1001)
		parentH := windows.Handle(0x1002)
		w := &windowsWatcher{
			dir: windowsWatchSlot{
				h:          dirH,
				event:      dirEvent,
				buf:        make([]byte, 64),
				overlap:    &windows.Overlapped{HEvent: dirEvent},
				pending:    true,
				notifyMask: windowsNotifyFilter,
			},
			parent: windowsWatchSlot{
				h:          parentH,
				event:      parentEvent,
				buf:        make([]byte, 64),
				overlap:    &windows.Overlapped{HEvent: parentEvent},
				pending:    true,
				notifyMask: windowsParentNotifyFilter,
			},
			base:      "cfg",
			stopEvent: stopEvent,
			done:      make(chan struct{}),
			changed:   func(string) { changedCount.Add(1) },
			failed: func() {
				failedCount.Add(1)
				notifySignal(failedCh)
			},
		}
		w.io = windowsIOHooks{
			readChanges: func(windows.Handle, *byte, uint32, bool, uint32, *uint32, *windows.Overlapped, uintptr) error {
				return nil
			},
			getOverlapped: func(h windows.Handle, _ *windows.Overlapped, n *uint32, wait bool) error {
				if !wait {
					t.Errorf("%s: expected blocking drain wait=true", name)
				}
				if (triggerParent && h == parentH) || (!triggerParent && h == dirH) {
					if len(writeDirBuf) > 0 {
						copy(w.dir.buf, writeDirBuf)
					}
					*n = qty
					return retErr
				}
				*n = 0
				return windows.ERROR_OPERATION_ABORTED
			},
			cancelIO: func(windows.Handle, *windows.Overlapped) error { return nil },
			closeHandle: func(h windows.Handle) error {
				if h == dirEvent || h == parentEvent || h == stopEvent {
					return windows.CloseHandle(h)
				}
				return nil
			},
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
	hooks := defaultWindowsIOHooks()
	hooks.openParent = func(*uint16) (windows.Handle, error) {
		return windows.InvalidHandle, injected
	}

	stop, err := startWindowsWithHooks(dir, func(string) {}, func() {}, hooks)
	if !errors.Is(err, injected) {
		if stop != nil {
			stop()
		}
		t.Fatalf("Start error = %v, want %v", err, injected)
	}
	// Verify Start drained and closed dir's handle on parent setup failure.
	if err := os.Remove(dir); err != nil {
		t.Fatalf("remove dir after failed Start: %v", err)
	}
}

func TestWindowsStartupFailureAfterArmDirDrainsDirBeforeClosing(t *testing.T) {
	parent := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(parent, "cfg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	var (
		mu     sync.Mutex
		events []string
	)
	record := func(ev string) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

	var (
		armedDirH   windows.Handle
		armedEvent  windows.Handle
		ownerThread uint32
	)
	injected := errors.New("injected parent open failure")
	hooks := defaultWindowsIOHooks()
	hooks.openParent = func(*uint16) (windows.Handle, error) {
		record("openParent:fail")
		return windows.InvalidHandle, injected
	}
	hooks.readChanges = func(h windows.Handle, buf *byte, bufLen uint32, watchSubtree bool, notifyFilter uint32, bytesReturned *uint32, overlapped *windows.Overlapped, completionRoutine uintptr) error {
		armedDirH = h
		armedEvent = overlapped.HEvent
		ownerThread = windows.GetCurrentThreadId()
		record("armDir")
		return windows.ReadDirectoryChanges(h, buf, bufLen, watchSubtree, notifyFilter, bytesReturned, overlapped, completionRoutine)
	}
	cancelIO := hooks.cancelIO
	hooks.cancelIO = func(h windows.Handle, overlap *windows.Overlapped) error {
		if tid := windows.GetCurrentThreadId(); tid != ownerThread {
			t.Errorf("startup cancellation thread=%d; want submitting thread=%d", tid, ownerThread)
		}
		if h == armedDirH {
			record("cancelDir")
		}
		return cancelIO(h, overlap)
	}
	hooks.getOverlapped = func(h windows.Handle, overlap *windows.Overlapped, qty *uint32, wait bool) error {
		err := windows.GetOverlappedResult(h, overlap, qty, wait)
		if h == armedDirH && wait {
			record("drainDir")
		}
		return err
	}
	hooks.closeHandle = func(h windows.Handle) error {
		switch h {
		case armedDirH:
			record("closeDirH")
		case armedEvent:
			record("closeDirEvent")
		}
		return windows.CloseHandle(h)
	}

	stop, err := startWindowsWithHooks(dir, func(string) {}, func() {}, hooks)
	if !errors.Is(err, injected) {
		if stop != nil {
			stop()
		}
		t.Fatalf("Start error = %v, want %v", err, injected)
	}

	idxArm := slices.Index(events, "armDir")
	idxFail := slices.Index(events, "openParent:fail")
	idxCancel := slices.Index(events, "cancelDir")
	idxDrain := slices.Index(events, "drainDir")
	idxCloseH := slices.Index(events, "closeDirH")
	idxCloseEv := slices.Index(events, "closeDirEvent")
	if idxArm < 0 || idxFail < 0 || idxCancel < 0 || idxDrain < 0 || idxCloseH < 0 || idxCloseEv < 0 {
		t.Fatalf("missing lifecycle events in %v", events)
	}
	if !(idxArm < idxFail && idxFail < idxCancel && idxCancel < idxDrain && idxDrain < idxCloseH && idxDrain < idxCloseEv) {
		t.Fatalf("unexpected cancellation/drain order: %v", events)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatalf("remove dir after failed Start: %v", err)
	}
}

func TestWindowsStopDrainsPendingCompletionsBeforeClosingResources(t *testing.T) {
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

	dirH := windows.Handle(0x2001)
	parentH := windows.Handle(0x2002)

	var (
		mu     sync.Mutex
		events []string
	)
	record := func(ev string) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

	enteredDirDrain := make(chan struct{})
	enteredParentDrain := make(chan struct{})
	releaseDirDrain := make(chan struct{})
	releaseParentDrain := make(chan struct{})
	var dirEnteredOnce, parentEnteredOnce sync.Once

	w := &windowsWatcher{
		dir: windowsWatchSlot{
			h:          dirH,
			event:      dirEvent,
			buf:        make([]byte, 64),
			overlap:    &windows.Overlapped{HEvent: dirEvent},
			pending:    true,
			notifyMask: windowsNotifyFilter,
		},
		parent: windowsWatchSlot{
			h:          parentH,
			event:      parentEvent,
			buf:        make([]byte, 64),
			overlap:    &windows.Overlapped{HEvent: parentEvent},
			pending:    true,
			notifyMask: windowsParentNotifyFilter,
		},
		base:      "cfg",
		stopEvent: stopEvent,
		done:      make(chan struct{}),
	}
	w.io = windowsIOHooks{
		readChanges: func(windows.Handle, *byte, uint32, bool, uint32, *uint32, *windows.Overlapped, uintptr) error {
			return windows.ERROR_IO_PENDING
		},
		cancelIO: func(h windows.Handle, _ *windows.Overlapped) error {
			switch h {
			case dirH:
				record("cancelDir")
			case parentH:
				record("cancelParent")
			}
			return nil
		},
		getOverlapped: func(h windows.Handle, _ *windows.Overlapped, n *uint32, wait bool) error {
			if !wait {
				t.Errorf("expected drain wait=true on handle %v", h)
			}
			switch h {
			case dirH:
				dirEnteredOnce.Do(func() { close(enteredDirDrain) })
				<-releaseDirDrain
				record("drainDirDone")
			case parentH:
				parentEnteredOnce.Do(func() { close(enteredParentDrain) })
				<-releaseParentDrain
				record("drainParentDone")
			}
			*n = 0
			return windows.ERROR_OPERATION_ABORTED
		},
		closeHandle: func(h windows.Handle) error {
			switch h {
			case dirH:
				record("closeDirH")
				return nil
			case parentH:
				record("closeParentH")
				return nil
			case dirEvent:
				record("closeDirEvent")
				return windows.CloseHandle(h)
			case parentEvent:
				record("closeParentEvent")
				return windows.CloseHandle(h)
			case stopEvent:
				record("closeStopEvent")
				return windows.CloseHandle(h)
			default:
				return windows.CloseHandle(h)
			}
		},
	}

	go w.run()
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			w.signalStop()
			<-w.done
		})
	}
	t.Cleanup(func() {
		select {
		case <-releaseDirDrain:
		default:
			close(releaseDirDrain)
		}
		select {
		case <-releaseParentDrain:
		default:
			close(releaseParentDrain)
		}
		stop()
	})

	stopDone := make(chan struct{})
	go func() {
		stop()
		close(stopDone)
	}()

	wstestutil.WaitSignal(t, "dir drain entered", enteredDirDrain)
	close(releaseDirDrain)
	wstestutil.WaitSignal(t, "parent drain entered", enteredParentDrain)

	// With parent completion still blocked inside GetOverlappedResult(wait=true),
	// no handle or event may be closed and stop() must still be waiting.
	mu.Lock()
	for _, ev := range events {
		if len(ev) >= 5 && ev[:5] == "close" {
			mu.Unlock()
			t.Fatalf("closed resource %s while completion was still pending: %v", ev, events)
		}
	}
	mu.Unlock()
	select {
	case <-stopDone:
		t.Fatal("stop() returned while parent overlapped completion was still pending")
	default:
	}

	close(releaseParentDrain)
	wstestutil.WaitSignal(t, "stop() joins after all completions drain", stopDone)

	idxCancelDir := slices.Index(events, "cancelDir")
	idxCancelParent := slices.Index(events, "cancelParent")
	idxDrainDir := slices.Index(events, "drainDirDone")
	idxDrainParent := slices.Index(events, "drainParentDone")
	if idxCancelDir < 0 || idxCancelParent < 0 || idxDrainDir < 0 || idxDrainParent < 0 {
		t.Fatalf("missing cancel/drain events: %v", events)
	}
	for _, closeName := range []string{"closeDirH", "closeParentH", "closeDirEvent", "closeParentEvent", "closeStopEvent"} {
		idxClose := slices.Index(events, closeName)
		if idxClose < 0 {
			t.Fatalf("missing %s in %v", closeName, events)
		}
		if idxClose < idxDrainDir || idxClose < idxDrainParent {
			t.Fatalf("%s occurred before completions drained: %v", closeName, events)
		}
	}
}

func TestWindowsAsyncErrorDrainsOtherPendingReadBeforeClosing(t *testing.T) {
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

	dirH := windows.Handle(0x3001)
	parentH := windows.Handle(0x3002)

	var (
		mu     sync.Mutex
		events []string
	)
	record := func(ev string) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

	enteredParentDrain := make(chan struct{})
	releaseParentDrain := make(chan struct{})
	failedCh := make(chan struct{}, 1)
	var parentEnteredOnce sync.Once

	w := &windowsWatcher{
		dir: windowsWatchSlot{
			h:          dirH,
			event:      dirEvent,
			buf:        make([]byte, 64),
			overlap:    &windows.Overlapped{HEvent: dirEvent},
			pending:    true,
			notifyMask: windowsNotifyFilter,
		},
		parent: windowsWatchSlot{
			h:          parentH,
			event:      parentEvent,
			buf:        make([]byte, 64),
			overlap:    &windows.Overlapped{HEvent: parentEvent},
			pending:    true,
			notifyMask: windowsParentNotifyFilter,
		},
		base:      "cfg",
		stopEvent: stopEvent,
		done:      make(chan struct{}),
		failed: func() {
			record("failedCallback")
			notifySignal(failedCh)
		},
	}
	w.io = windowsIOHooks{
		readChanges: func(windows.Handle, *byte, uint32, bool, uint32, *uint32, *windows.Overlapped, uintptr) error {
			return windows.ERROR_IO_PENDING
		},
		cancelIO: func(h windows.Handle, _ *windows.Overlapped) error {
			if h == parentH {
				record("cancelParent")
			}
			return nil
		},
		getOverlapped: func(h windows.Handle, _ *windows.Overlapped, n *uint32, wait bool) error {
			*n = 0
			if h == dirH {
				record("dirReadError")
				return windows.ERROR_ACCESS_DENIED
			}
			if !wait {
				t.Errorf("expected parent drain wait=true")
			}
			parentEnteredOnce.Do(func() { close(enteredParentDrain) })
			<-releaseParentDrain
			record("drainParentDone")
			return windows.ERROR_OPERATION_ABORTED
		},
		closeHandle: func(h windows.Handle) error {
			switch h {
			case dirH:
				record("closeDirH")
				return nil
			case parentH:
				record("closeParentH")
				return nil
			case dirEvent:
				record("closeDirEvent")
				return windows.CloseHandle(h)
			case parentEvent:
				record("closeParentEvent")
				return windows.CloseHandle(h)
			case stopEvent:
				record("closeStopEvent")
				return windows.CloseHandle(h)
			default:
				return windows.CloseHandle(h)
			}
		},
	}

	go w.run()
	t.Cleanup(func() {
		select {
		case <-releaseParentDrain:
		default:
			close(releaseParentDrain)
		}
		w.signalStop()
		<-w.done
	})

	if err := windows.SetEvent(dirEvent); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "parent drain entered after dir read error", enteredParentDrain)

	// While parent completion is pending, parentH/events must stay open and failed must not have fired.
	mu.Lock()
	for _, ev := range events {
		if len(ev) >= 5 && ev[:5] == "close" || ev == "failedCallback" {
			mu.Unlock()
			t.Fatalf("premature %s while parent completion still pending: %v", ev, events)
		}
	}
	mu.Unlock()

	close(releaseParentDrain)
	wstestutil.WaitSignal(t, "failed callback after parent drain", failedCh)
	<-w.done

	idxCancelParent := slices.Index(events, "cancelParent")
	idxDrainParent := slices.Index(events, "drainParentDone")
	idxCloseDirH := slices.Index(events, "closeDirH")
	idxCloseParentH := slices.Index(events, "closeParentH")
	idxFailed := slices.Index(events, "failedCallback")
	idxCloseParentEv := slices.Index(events, "closeParentEvent")
	idxCloseDirEv := slices.Index(events, "closeDirEvent")
	if idxCancelParent < 0 || idxDrainParent < 0 || idxCloseDirH < 0 || idxCloseParentH < 0 || idxFailed < 0 || idxCloseParentEv < 0 || idxCloseDirEv < 0 {
		t.Fatalf("missing expected events: %v", events)
	}
	if !(idxCancelParent < idxDrainParent && idxDrainParent < idxCloseParentH && idxCloseParentH < idxFailed && idxFailed < idxCloseParentEv && idxFailed < idxCloseDirEv) {
		t.Fatalf("unexpected async error drain/close order: %v", events)
	}
}

func TestWindowsPlatformNamespaceStartTriggersInvalidOnMove(t *testing.T) {
	parent := wstestutil.CanonicalTempDir(t)
	ancestor := filepath.Join(parent, "ancestor")
	moved := filepath.Join(parent, "ancestor-moved")
	if err := os.MkdirAll(ancestor, 0o755); err != nil {
		t.Fatal(err)
	}

	var invalidCount atomic.Int64
	invalidCh := make(chan struct{}, 1)
	stop, err := platformNamespaceStart(ancestor, func() {
		invalidCount.Add(1)
		notifySignal(invalidCh)
	})
	if err != nil {
		t.Fatalf("platformNamespaceStart(%s): %v", ancestor, err)
	}
	t.Cleanup(stop)

	if err := os.Rename(ancestor, moved); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "namespace invalid callback on ancestor move", invalidCh)
	if got := invalidCount.Load(); got != 1 {
		t.Fatalf("invalidCount = %d, want 1", got)
	}
	stop()
}

func TestWindowsNamespaceWatchUsesDirNameFilterOnly(t *testing.T) {
	parent := wstestutil.CanonicalTempDir(t)
	ancestor := filepath.Join(parent, "ancestor")
	if err := os.MkdirAll(ancestor, 0o755); err != nil {
		t.Fatal(err)
	}

	var filters []uint32
	hooks := defaultWindowsIOHooks()
	hooks.readChanges = func(h windows.Handle, buf *byte, bufLen uint32, watchSubtree bool, notifyFilter uint32, bytesReturned *uint32, overlapped *windows.Overlapped, completionRoutine uintptr) error {
		filters = append(filters, notifyFilter)
		return windows.ReadDirectoryChanges(h, buf, bufLen, watchSubtree, notifyFilter, bytesReturned, overlapped, completionRoutine)
	}

	stop, err := startWindowsWithHooks(ancestor, nil, func() {}, hooks, true)
	if err != nil {
		t.Fatalf("startWindowsWithHooks namespace: %v", err)
	}
	t.Cleanup(stop)

	if len(filters) != 2 {
		t.Fatalf("expected dir + parent ReadDirectoryChanges calls, got %d (%v)", len(filters), filters)
	}
	for i, f := range filters {
		if f != windowsParentNotifyFilter {
			t.Fatalf("filter[%d] = %#x, want %#x (FILE_NOTIFY_CHANGE_DIR_NAME only)", i, f, windowsParentNotifyFilter)
		}
	}
}
