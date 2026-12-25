//go:build windows

package wsdirwatch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

type notifyEntry = struct {
	action uint32
	name   string
}

func TestWatchSubtreeRejectsUnsupportedRootsBeforeOpening(t *testing.T) {
	env := map[string]string{
		"OneDrive":           `C:\Users\u\OneDrive`,
		"OneDriveCommercial": `C:\Users\u\OneDrive - Corp`,
	}
	drives := map[string]uint32{
		`C:\`: windows.DRIVE_FIXED,
		`Z:\`: windows.DRIVE_REMOTE,
		`E:\`: windows.DRIVE_CDROM,
		`Q:\`: windows.DRIVE_NO_ROOT_DIR,
	}
	var opens atomic.Int64
	hooks := defaultSubtreeHooks()
	hooks.openParent = func(*uint16) (windows.Handle, error) {
		opens.Add(1)
		return windows.InvalidHandle, errors.New("unsupported root reached open")
	}
	hooks.driveType = func(root *uint16) uint32 {
		kind, ok := drives[windows.UTF16PtrToString(root)]
		if !ok {
			return windows.DRIVE_UNKNOWN
		}
		return kind
	}
	hooks.getenv = func(key string) string { return env[key] }

	for _, root := range []string{
		`\\server\share\repo`,
		`//server/share/repo`,
		`\\wsl$\Ubuntu\home\u\repo`,
		`\\wsl.localhost\Ubuntu\home\u\repo`,
		`\\?\C:\repo`,
		`\\.\C:\repo`,
		`Z:\mapped\repo`,
		`E:\repo`,
		`Q:\repo`,
		`C:\Users\u\OneDrive`,
		`C:\Users\u\OneDrive\repo`,
		`c:\users\u\onedrive - corp\repo`,
	} {
		s, err := startWindowsSubtree(root, func([]string) { t.Error("unexpected change") }, func(error) { t.Error("unexpected failure") }, hooks)
		if s != nil || !errors.Is(err, ErrSubtreeUnsupported) {
			if s != nil {
				s.Close()
			}
			t.Errorf("startWindowsSubtree(%s) = (%v, %v), want ErrSubtreeUnsupported", root, s, err)
		}
	}
	if got := opens.Load(); got != 0 {
		t.Fatalf("unsupported roots opened %d handles, want 0", got)
	}
	for _, root := range []string{`C:\Users\u\OneDriveX\repo`, `C:\repo`} {
		if got, err := admitWindowsSubtreeRoot(root, hooks); err != nil || got != root {
			t.Errorf("admitWindowsSubtreeRoot(%s) = (%q, %v), want admitted", root, got, err)
		}
	}
}

func TestWatchSubtreeRejectsReparseCloudAndFileRootsAfterOpen(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	file := filepath.Join(root, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := WatchSubtree(filepath.Join(root, "missing"), nil, nil); err == nil || s != nil {
		t.Fatalf("missing root = (%v, %v), want error", s, err)
	}
	if s, err := WatchSubtree(file, nil, nil); err == nil || s != nil || errors.Is(err, ErrSubtreeUnsupported) {
		t.Fatalf("file root = (%v, %v), want non-sentinel error", s, err)
	}
	for _, attrs := range []uint32{
		windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT,
		windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS,
		windows.FILE_ATTRIBUTE_DIRECTORY | fileAttributePinned,
	} {
		var opened windows.Handle
		var closes atomic.Int64
		hooks := defaultSubtreeHooks()
		openDir, closeHandle := hooks.openParent, hooks.closeHandle
		hooks.openParent = func(p *uint16) (windows.Handle, error) {
			h, err := openDir(p)
			opened = h
			return h, err
		}
		hooks.fileInfo = func(_ windows.Handle, fi *windows.ByHandleFileInformation) error {
			fi.FileAttributes = attrs
			return nil
		}
		hooks.readChanges = func(windows.Handle, *byte, uint32, bool, uint32, *uint32, *windows.Overlapped, uintptr) error {
			t.Errorf("attrs %#x armed a read", attrs)
			return windows.ERROR_ACCESS_DENIED
		}
		hooks.closeHandle = func(h windows.Handle) error {
			if h == opened {
				closes.Add(1)
			}
			return closeHandle(h)
		}
		s, err := startWindowsSubtree(root, nil, nil, hooks)
		if s != nil || !errors.Is(err, ErrSubtreeUnsupported) {
			if s != nil {
				s.Close()
			}
			t.Fatalf("attrs %#x = (%v, %v), want ErrSubtreeUnsupported", attrs, s, err)
		}
		if got := closes.Load(); got != 1 {
			t.Fatalf("attrs %#x closed root handle %d times, want 1", attrs, got)
		}
	}
}

func TestWatchSubtreeRejectsUnsupportedFinalTargetsAfterOpen(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	drives := map[string]uint32{`C:\`: windows.DRIVE_FIXED, `Z:\`: windows.DRIVE_REMOTE}
	for _, tc := range []struct {
		name  string
		final string
		err   error
	}{
		{name: "unc", final: `\\?\UNC\server\share\repo`},
		{name: "volume_guid", final: `\\?\Volume{1234}\repo`},
		{name: "remote_drive", final: `\\?\Z:\repo`},
		{name: "onedrive", final: `\\?\C:\Users\u\OneDrive\repo`},
		{name: "no_prefix", final: `C:\repo`},
		{name: "lookup_failure", err: windows.ERROR_ACCESS_DENIED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hooks := defaultSubtreeHooks()
			hooks.finalPath = func(windows.Handle) (string, error) { return tc.final, tc.err }
			hooks.driveType = func(p *uint16) uint32 { return drives[windows.UTF16PtrToString(p)] }
			hooks.getenv = func(key string) string {
				if key == "OneDrive" {
					return `C:\Users\u\OneDrive`
				}
				return ""
			}
			hooks.readChanges = func(windows.Handle, *byte, uint32, bool, uint32, *uint32, *windows.Overlapped, uintptr) error {
				t.Error("unsupported target armed a read")
				return windows.ERROR_ACCESS_DENIED
			}
			s, err := startWindowsSubtree(root, nil, nil, hooks)
			if s != nil || !errors.Is(err, ErrSubtreeUnsupported) {
				if s != nil {
					s.Close()
				}
				t.Fatalf("final %q = (%v, %v), want ErrSubtreeUnsupported", tc.final, s, err)
			}
		})
	}
}

func TestWatchSubtreeNativeDeliversNestedChangesDrainsAndCloses(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	var (
		rootH  windows.Handle
		opens  atomic.Int64
		closes atomic.Int64
	)
	hooks := defaultSubtreeHooks()
	openDir, readChanges, closeHandle := hooks.openParent, hooks.readChanges, hooks.closeHandle
	hooks.openParent = func(p *uint16) (windows.Handle, error) {
		opens.Add(1)
		h, err := openDir(p)
		rootH = h
		return h, err
	}
	hooks.readChanges = func(h windows.Handle, buf *byte, size uint32, subtree bool, mask uint32, n *uint32, ov *windows.Overlapped, routine uintptr) error {
		if h != rootH || !subtree || mask != subtreeNotifyFilter {
			t.Errorf("read on h=%v subtree=%v mask=%#x; want root handle, subtree, %#x", h, subtree, mask, subtreeNotifyFilter)
		}
		return readChanges(h, buf, size, subtree, mask, n, ov, routine)
	}
	hooks.closeHandle = func(h windows.Handle) error {
		if h == rootH {
			closes.Add(1)
		}
		return closeHandle(h)
	}

	var mu sync.Mutex
	seen := map[string]bool{}
	s, err := startWindowsSubtree(root, func(names []string) {
		mu.Lock()
		defer mu.Unlock()
		for _, name := range names {
			seen[name] = true
		}
	}, func(err error) { t.Errorf("unexpected subtree failure: %v", err) }, hooks)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	expect := func(step string, edit func() error, want ...string) {
		t.Helper()
		mu.Lock()
		clear(seen)
		mu.Unlock()
		if err := edit(); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		wstestutil.Wait(t, step+" delivered after Drain", func() (bool, string) {
			s.Drain()
			mu.Lock()
			defer mu.Unlock()
			var missing []string
			for _, name := range want {
				if !seen[name] {
					missing = append(missing, name)
				}
			}
			return len(missing) == 0, fmt.Sprintf("missing=%v", missing)
		})
	}
	expect("nested write", func() error {
		return os.WriteFile(filepath.Join(root, "a", "b", "c.txt"), []byte("one"), 0o600)
	}, "a/b/c.txt")
	expect("file rename", func() error {
		return os.Rename(filepath.Join(root, "a", "b", "c.txt"), filepath.Join(root, "a", "b", "d.txt"))
	}, "a/b/c.txt", "a/b/d.txt")
	expect("unfiltered .git write", func() error {
		if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(root, ".git", "index"), []byte("i"), 0o600)
	}, ".git", ".git/index")
	expect("directory rename", func() error {
		return os.Rename(filepath.Join(root, "a"), filepath.Join(root, "z"))
	}, "a", "z")
	expect("nested delete", func() error {
		return os.Remove(filepath.Join(root, "z", "b", "d.txt"))
	}, "z/b/d.txt")

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); s.Close() }()
	}
	closed := make(chan struct{})
	go func() { wg.Wait(); close(closed) }()
	wstestutil.WaitSignal(t, "concurrent Close calls return", closed)
	s.Close()
	s.Drain()
	if got := opens.Load(); got != 1 {
		t.Fatalf("opened %d directory handles, want exactly 1", got)
	}
	if got := closes.Load(); got != 1 {
		t.Fatalf("closed root handle %d times, want 1", got)
	}
}

type fakeSubtreeCompletion struct {
	data []byte
	n    uint32
	err  error
}

// fakeSubtreeIO simulates one overlapped recursive read. A rearm with queued
// completions signals immediately, as the kernel does for buffered changes.
type fakeSubtreeIO struct {
	t        *testing.T
	dirH     windows.Handle
	dirEvent windows.Handle

	mu        sync.Mutex
	queue     []fakeSubtreeCompletion
	buf       []byte
	cancelled bool
	armErr    error
	log       []string
}

func (f *fakeSubtreeIO) hooks() windowsIOHooks {
	return windowsIOHooks{
		readChanges: func(h windows.Handle, buf *byte, size uint32, subtree bool, mask uint32, _ *uint32, ov *windows.Overlapped, _ uintptr) error {
			if h != f.dirH || !subtree || mask != subtreeNotifyFilter {
				f.t.Errorf("rearm h=%v subtree=%v mask=%#x", h, subtree, mask)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.log = append(f.log, "arm")
			f.buf = unsafe.Slice(buf, size)
			if err := f.armErr; err != nil {
				f.armErr = nil
				return err
			}
			if len(f.queue) > 0 {
				_ = windows.SetEvent(ov.HEvent)
			}
			return windows.ERROR_IO_PENDING
		},
		getOverlapped: func(_ windows.Handle, _ *windows.Overlapped, n *uint32, wait bool) error {
			if !wait {
				f.t.Error("GetOverlappedResult must wait for completion")
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.cancelled || len(f.queue) == 0 {
				f.log = append(f.log, "drain")
				*n = 0
				return windows.ERROR_OPERATION_ABORTED
			}
			c := f.queue[0]
			f.queue = f.queue[1:]
			copy(f.buf, c.data)
			*n = c.n
			return c.err
		},
		cancelIO: func(windows.Handle, *windows.Overlapped) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.cancelled = true
			f.log = append(f.log, "cancel")
			return nil
		},
		closeHandle: func(h windows.Handle) error {
			if h == f.dirH {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.log = append(f.log, "closeDir")
				return nil
			}
			return windows.CloseHandle(h)
		},
	}
}

func (f *fakeSubtreeIO) complete(t *testing.T, completions ...fakeSubtreeCompletion) {
	t.Helper()
	f.mu.Lock()
	f.queue = append(f.queue, completions...)
	f.mu.Unlock()
	if err := windows.SetEvent(f.dirEvent); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeSubtreeIO) logSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.log)
}

func notifyCompletion(entries ...notifyEntry) fakeSubtreeCompletion {
	data := buildWindowsNotifyBuffer(entries)
	return fakeSubtreeCompletion{data: data, n: uint32(len(data))}
}

func startFakeSubtree(t *testing.T, changed func([]string), failed func(error)) (*windowsSubtree, *fakeSubtreeIO) {
	t.Helper()
	var events [3]windows.Handle
	for i := range events {
		event, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			for _, created := range events[:i] {
				_ = windows.CloseHandle(created)
			}
			t.Fatal(err)
		}
		events[i] = event
	}
	f := &fakeSubtreeIO{t: t, dirH: windows.Handle(0x2001), dirEvent: events[0]}
	s := &windowsSubtree{
		root:       `C:\fake-root`,
		io:         subtreeHooks{windowsIOHooks: f.hooks()},
		h:          f.dirH,
		dirEvent:   events[0],
		stopEvent:  events[1],
		drainEvent: events[2],
		buf:        make([]byte, 256),
		overlap:    &windows.Overlapped{HEvent: events[0]},
		pending:    true,
		changed:    changed,
		failed:     failed,
		done:       make(chan struct{}),
	}
	f.buf = s.buf
	go s.run()
	t.Cleanup(s.Close)
	return s, f
}

func TestSubtreeFakeOverflowAndReadFailuresReportOnce(t *testing.T) {
	injected := errors.New("injected GetOverlappedResult failure")
	oddName := notifyCompletion(notifyEntry{windows.FILE_ACTION_MODIFIED, `a\b.go`})
	binary.LittleEndian.PutUint32(oddName.data[8:12], 3)
	for _, tc := range []struct {
		name       string
		completion fakeSubtreeCompletion
		armErr     error
		overflow   bool
		wrapped    error
	}{
		{name: "zero_bytes", completion: fakeSubtreeCompletion{}, overflow: true},
		{name: "notify_enum_dir", completion: fakeSubtreeCompletion{err: windows.ERROR_NOTIFY_ENUM_DIR}, overflow: true},
		{name: "n_exceeds_buffer", completion: fakeSubtreeCompletion{n: 257}, overflow: true},
		{name: "odd_name_length", completion: oddName, overflow: true},
		{name: "empty_name", completion: notifyCompletion(notifyEntry{windows.FILE_ACTION_MODIFIED, ""}), overflow: true},
		{name: "read_error", completion: fakeSubtreeCompletion{err: injected}, wrapped: injected},
		{name: "rearm_error", completion: notifyCompletion(notifyEntry{windows.FILE_ACTION_ADDED, "x"}), armErr: windows.ERROR_ACCESS_DENIED, wrapped: windows.ERROR_ACCESS_DENIED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var changes, failures atomic.Int64
			var gotErr atomic.Value
			failedCh := make(chan struct{}, 1)
			s, f := startFakeSubtree(t, func([]string) { changes.Add(1) }, func(err error) {
				failures.Add(1)
				gotErr.Store(err)
				notifySignal(failedCh)
			})
			f.mu.Lock()
			f.armErr = tc.armErr
			f.mu.Unlock()
			f.complete(t, tc.completion)
			wstestutil.WaitSignal(t, tc.name+" reports failure", failedCh)
			s.Drain()
			s.Close()
			s.Close()
			err, _ := gotErr.Load().(error)
			if got := failures.Load(); got != 1 {
				t.Fatalf("failed calls = %d, want 1", got)
			}
			if got := changes.Load(); got != 0 {
				t.Fatalf("changed calls = %d, want 0", got)
			}
			if errors.Is(err, ErrSubtreeOverflow) != tc.overflow {
				t.Fatalf("error %v: overflow=%v, want %v", err, !tc.overflow, tc.overflow)
			}
			if tc.wrapped != nil && !errors.Is(err, tc.wrapped) {
				t.Fatalf("error %v does not wrap %v", err, tc.wrapped)
			}
			if log := f.logSnapshot(); strings.Count(strings.Join(log, ","), "closeDir") != 1 {
				t.Fatalf("lifecycle log %v, want exactly one closeDir", log)
			}
		})
	}
}

// Continuous ready batches must not starve Drain: it is served after the
// in-flight callback, delivers at most maxDrainBatches more, then returns even
// though completions keep arriving.
func TestSubtreeDrainIsNotStarvedByContinuousReadyBatches(t *testing.T) {
	gate := make(chan struct{})
	stall := make(chan struct{})
	gateEntered := make(chan struct{}, 1)
	stallEntered := make(chan struct{}, 1)
	var (
		mu  sync.Mutex
		got []string
	)
	s, f := startFakeSubtree(t, func(names []string) {
		mu.Lock()
		got = append(got, names...)
		mu.Unlock()
		switch names[0] {
		case "gate":
			notifySignal(gateEntered)
			<-gate
		case "stall":
			notifySignal(stallEntered)
			<-stall
		}
	}, func(err error) { t.Errorf("unexpected failure: %v", err) })
	t.Cleanup(func() {
		select {
		case <-stall:
		default:
			close(stall)
		}
	})

	completions := []fakeSubtreeCompletion{notifyCompletion(notifyEntry{windows.FILE_ACTION_MODIFIED, "gate"})}
	for i := range maxDrainBatches {
		completions = append(completions, notifyCompletion(notifyEntry{windows.FILE_ACTION_MODIFIED, fmt.Sprintf("n%d", i)}))
	}
	completions = append(completions, notifyCompletion(notifyEntry{windows.FILE_ACTION_MODIFIED, "stall"}))
	for i := range 50 {
		completions = append(completions, notifyCompletion(notifyEntry{windows.FILE_ACTION_MODIFIED, fmt.Sprintf("tail%d", i)}))
	}
	f.complete(t, completions...)
	wstestutil.WaitSignal(t, "gate callback entered", gateEntered)

	drained := make(chan struct{})
	go func() { s.Drain(); close(drained) }()
	wstestutil.Wait(t, "Drain registered while the gate callback is in flight", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.drainCh != nil, "drain request not registered"
	})
	close(gate)
	// The next completion ("stall") blocks its callback, so this only returns
	// if the owner serves Drain before dispatching it.
	wstestutil.WaitSignal(t, "Drain returns despite continuous ready batches", drained)

	mu.Lock()
	delivered := slices.Clone(got)
	mu.Unlock()
	want := []string{"gate"}
	for i := range maxDrainBatches {
		want = append(want, fmt.Sprintf("n%d", i))
	}
	if len(delivered) < len(want) || !slices.Equal(delivered[:len(want)], want) {
		t.Fatalf("Drain returned with delivered %v, want prefix %v", delivered, want)
	}
	wstestutil.WaitSignal(t, "owner continues with the next batch after Drain", stallEntered)
	close(stall)
}

func TestSubtreeDrainDispatchesCompletedBatchesAndJoinsCallbacks(t *testing.T) {
	var (
		mu    sync.Mutex
		got   []string
		order []string
	)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	s, f := startFakeSubtree(t, func(names []string) {
		mu.Lock()
		got = append(got, names...)
		mu.Unlock()
		if slices.Contains(names, "slow") {
			notifySignal(entered)
			<-release
			mu.Lock()
			order = append(order, "callback-exit")
			mu.Unlock()
		}
	}, func(err error) { t.Errorf("unexpected failure: %v", err) })
	snapshot := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}

	// Nothing completed: Drain must not wait for future I/O.
	s.Drain()
	if names := snapshot(); len(names) != 0 {
		t.Fatalf("idle Drain delivered %v", names)
	}

	// The second batch completes only on rearm, like kernel-buffered changes.
	f.complete(t,
		notifyCompletion(
			notifyEntry{windows.FILE_ACTION_MODIFIED, `a\x.go`},
			notifyEntry{windows.FILE_ACTION_MODIFIED, `a\x.go`},
			notifyEntry{windows.FILE_ACTION_RENAMED_OLD_NAME, `old.go`},
			notifyEntry{windows.FILE_ACTION_RENAMED_NEW_NAME, `new.go`},
		),
		notifyCompletion(
			notifyEntry{windows.FILE_ACTION_ADDED, `b`},
			notifyEntry{windows.FILE_ACTION_ADDED, `b\y.go`},
		),
	)
	s.Drain()
	if names, want := snapshot(), []string{"a/x.go", "old.go", "new.go", "b", "b/y.go"}; !slices.Equal(names, want) {
		t.Fatalf("after Drain delivered %v, want %v", names, want)
	}

	f.complete(t, notifyCompletion(notifyEntry{windows.FILE_ACTION_MODIFIED, "slow"}))
	wstestutil.WaitSignal(t, "slow callback entered", entered)
	drained := make(chan struct{})
	go func() {
		s.Drain()
		mu.Lock()
		order = append(order, "drain-return")
		mu.Unlock()
		close(drained)
	}()
	wstestutil.Wait(t, "Drain registered while callback is in flight", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.drainCh != nil, "drain request not registered"
	})
	close(release)
	wstestutil.WaitSignal(t, "Drain returns after the callback", drained)
	mu.Lock()
	gotOrder := slices.Clone(order)
	mu.Unlock()
	if want := []string{"callback-exit", "drain-return"}; !slices.Equal(gotOrder, want) {
		t.Fatalf("order = %v, want %v", gotOrder, want)
	}

	s.Close()
	s.Close()
	s.Drain()
	log := f.logSnapshot()
	idxCancel, idxDrain, idxClose := slices.Index(log, "cancel"), slices.Index(log, "drain"), slices.Index(log, "closeDir")
	if idxCancel < 0 || !(idxCancel < idxDrain && idxDrain < idxClose) {
		t.Fatalf("lifecycle log %v, want cancel < drain < closeDir", log)
	}
	if n := strings.Count(strings.Join(log, ","), "closeDir"); n != 1 {
		t.Fatalf("closeDir count = %d in %v, want 1", n, log)
	}
}
