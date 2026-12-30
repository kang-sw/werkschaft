//go:build darwin

package wsdirwatch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func darwinMuxCall(t *testing.T, q *darwinEventQueue, fn func() error) {
	t.Helper()
	if err := q.call(fn); err != nil {
		t.Fatal(err)
	}
}

func darwinMuxSubscribe(t *testing.T, path string, flags uint32, failed func(), setup func(*darwinSubscription) error) *darwinSubscription {
	t.Helper()
	s, err := sharedDarwinSubscribe(path, flags, nil, failed, setup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stop)
	return s
}

func darwinMuxFDCount(t *testing.T) int {
	t.Helper()
	// Names suffice: DirEntry metadata collection can fstat a descriptor that
	// disappears during /dev/fd enumeration on Darwin.
	dir, err := os.Open("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	entries, err := dir.Readdirnames(-1)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestDarwinMuxFDScaling(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	dirs := make(map[string]bool)
	var targets []string
	for i := range 3 {
		dir := filepath.Join(root, "shared", fmt.Sprint(i))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "target")
		writeFileFixture(t, path, "existing")
		targets = append(targets, path)
		for p := dir; ; p = filepath.Dir(p) {
			dirs[p] = true
			if filepath.Dir(p) == p {
				break
			}
		}
	}
	darwinMux.Lock()
	active := darwinMux.active
	darwinMux.Unlock()
	if active != nil {
		t.Fatal("fixture requires the preceding watcher to have joined")
	}
	before := darwinMuxFDCount(t)
	var stops []func()
	var failures atomic.Int64
	// Two subscribers per existing target: directory FDs share, file FDs do not.
	for range 2 {
		for _, path := range targets {
			stop, err := StartFile(path, nil, func() { failures.Add(1) })
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(stop)
			stops = append(stops, stop)
		}
	}
	darwinMux.Lock()
	q := darwinMux.active
	darwinMux.Unlock()
	if q == nil {
		t.Fatal("no shared queue")
	}
	check := func(files int) {
		t.Helper()
		darwinMuxCall(t, q, func() error {
			if len(q.paths) != len(dirs) || len(q.handles) != len(dirs)+files {
				return fmt.Errorf("paths=%d handles=%d, want %d dirs + %d files", len(q.paths), len(q.handles), len(dirs), files)
			}
			for path := range dirs {
				if p := q.paths[path]; p == nil || !p.handle.live || p.retired {
					return fmt.Errorf("missing live shared path %s", path)
				}
			}
			return nil
		})
		if delta := darwinMuxFDCount(t) - before; delta != 1+len(dirs)+files {
			t.Fatalf("FD delta=%d, want 1 kqueue + %d unique dirs + %d private files", delta, len(dirs), files)
		}
	}
	check(6)
	for _, stop := range stops[:3] {
		stop()
	}
	check(3)
	for _, stop := range stops[3:] {
		stop()
	}
	wstestutil.WaitSignal(t, "last stop joined shared queue", q.done)
	if got := darwinMuxFDCount(t); got != before {
		t.Fatalf("final FDs=%d, baseline=%d", got, before)
	}
	if n := failures.Load(); n != 0 {
		t.Fatalf("unexpected invalidations=%d", n)
	}
	t.Logf("FDs: baseline=%d, active=%d (1 kqueue + %d directories + 6 files), final=%d", before, before+1+len(dirs)+6, len(dirs), before)
}

func TestDarwinMuxMaskUnion(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	var writes, attributes int // event-loop-owned
	a := darwinMuxSubscribe(t, dir, darwinNamespaceFlags|unix.NOTE_WRITE, nil, func(s *darwinSubscription) error {
		s.event = func(*darwinHandle, unix.Kevent_t) error { writes++; return nil }
		return nil
	})
	b := darwinMuxSubscribe(t, dir, darwinNamespaceFlags|unix.NOTE_ATTRIB, nil, func(s *darwinSubscription) error {
		s.event = func(*darwinHandle, unix.Kevent_t) error { attributes++; return nil }
		return nil
	})
	darwinMuxCall(t, a.q, func() error {
		if a.dir != b.dir || a.dir.mask != darwinNamespaceFlags|unix.NOTE_WRITE|unix.NOTE_ATTRIB {
			return errors.New("subscriptions did not share the union mask")
		}
		return unix.Chmod(dir, 0701) // Real kernel interest must upgrade too.
	})
	darwinMuxCall(t, a.q, func() error {
		if writes != 0 || attributes != 1 {
			return fmt.Errorf("mask filtering: write=%d attrib=%d", writes, attributes)
		}
		return nil
	})
	b.stop()
	darwinMuxCall(t, a.q, func() error {
		if a.dir.mask != a.flags || len(a.dir.subscribers) != 1 {
			return errors.New("stopping subscriber did not downgrade the shared mask")
		}
		if err := unix.Chmod(dir, 0700); err != nil {
			return err
		}
		var events [8]unix.Kevent_t
		zero := unix.Timespec{}
		n, err := unix.Kevent(a.q.kq, nil, events[:], &zero)
		if err != nil {
			return err
		}
		for _, ev := range events[:n] {
			if ev.Filter == unix.EVFILT_VNODE && ev.Ident == uint64(a.dir.handle.fd) && ev.Fflags&unix.NOTE_ATTRIB != 0 {
				return errors.New("kernel retained ATTRIB interest after downgrade")
			}
		}
		a.q.dispatchBatch(events[:n])
		a.q.dispatchBatch([]unix.Kevent_t{{Ident: uint64(a.dir.handle.fd), Filter: unix.EVFILT_VNODE, Fflags: unix.NOTE_WRITE | unix.NOTE_ATTRIB}})
		if writes != 1 || attributes != 1 {
			return fmt.Errorf("downgraded delivery: write=%d attrib=%d", writes, attributes)
		}
		return nil
	})
}

func TestDarwinMuxPendingNamespaceMaskUpdate(t *testing.T) {
	for _, operation := range []string{"rename", "delete"} {
		for _, upgrade := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/upgrade=%v", operation, upgrade), func(t *testing.T) {
				root := wstestutil.CanonicalTempDir(t)
				dir := filepath.Join(root, "watched")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				mask, next := uint32(darwinNamespaceFlags), uint32(darwinNamespaceFlags|unix.NOTE_ATTRIB)
				if !upgrade {
					mask, next = next, mask
				}
				var failed atomic.Int64
				a := darwinMuxSubscribe(t, dir, mask, func() { failed.Add(1) }, nil)
				// The setup seam executes after the pre-command drain. Queue a REAL
				// vnode flag, re-EV_ADD before fetching it, and admit a late joiner
				// on that same generation. The post-command drain must fail both.
				b := darwinMuxSubscribe(t, dir, mask, func() { failed.Add(1) }, func(s *darwinSubscription) error {
					// Stage the already-reserved admission after the syscall, so the
					// namespace event is pending before this subscriber joins.
					delete(s.dir.subscribers, s)
					defer func() { s.dir.subscribers[s] = struct{}{} }()
					var err error
					if operation == "rename" {
						err = os.Rename(dir, dir+"-moved")
					} else {
						err = os.Remove(dir)
					}
					if err != nil {
						return err
					}
					return s.q.setMask(s.dir, next)
				})
				darwinMuxCall(t, a.q, func() error {
					if a.dir != b.dir || !a.invalid || !b.invalid || !a.dir.retired || a.dir.handle.live || a.q.paths[dir] != nil {
						return errors.New("re-EV_ADD lost a pending namespace flag or spared the late joiner")
					}
					return nil
				})
				if n := failed.Load(); n != 2 {
					t.Fatalf("invalidations=%d, want both subscriptions exactly once", n)
				}
			})
		}
	}
}

func TestDarwinMuxSubtreeRename(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	parent := filepath.Join(root, "tree")
	child := filepath.Join(parent, "child")
	grandchild := filepath.Join(child, "leaf")
	sibling := parent + "-sibling"
	for _, dir := range []string{grandchild, sibling} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var subs []*darwinSubscription
	var callbackErr error // event-loop-owned
	var failures, descendantEvents int
	for _, dir := range []string{parent, child, grandchild} {
		subs = append(subs, darwinMuxSubscribe(t, dir, darwinNamespaceFlags|unix.NOTE_WRITE, func() {
			failures++
			// Every callback must observe the whole subtree already retired.
			for path := range subs[0].q.paths {
				if path == parent || strings.HasPrefix(path, parent+string(filepath.Separator)) {
					callbackErr = fmt.Errorf("invalidation callback saw admitted descendant %s", path)
				}
			}
		}, func(s *darwinSubscription) error {
			s.event = func(*darwinHandle, unix.Kevent_t) error { descendantEvents++; return nil }
			return nil
		}))
	}
	other := darwinMuxSubscribe(t, sibling, darwinNamespaceFlags, nil, nil)
	q := other.q
	darwinMuxCall(t, q, func() error {
		if err := os.Rename(parent, parent+"-moved"); err != nil {
			return err
		}
		// Put a child event ahead of the REAL fetched rename. Namespace
		// invalidation must precede child delivery/rearm and new admissions.
		var events [8]unix.Kevent_t
		zero := unix.Timespec{}
		n, err := unix.Kevent(q.kq, nil, events[:], &zero)
		if err != nil {
			return err
		}
		batch := []unix.Kevent_t{{Ident: uint64(subs[2].dir.handle.fd), Filter: unix.EVFILT_VNODE, Fflags: unix.NOTE_WRITE}}
		q.dispatchBatch(append(batch, events[:n]...))
		return nil
	})
	darwinMuxCall(t, q, func() error {
		if callbackErr != nil {
			return callbackErr
		}
		if failures != 3 || descendantEvents != 0 || other.invalid || q.paths[sibling] != other.dir {
			return fmt.Errorf("subtree failures=%d child events=%d, sibling invalid=%v", failures, descendantEvents, other.invalid)
		}
		for _, s := range subs {
			if !s.invalid || !s.dir.retired || s.dir.handle.live {
				return errors.New("descendant retained its old generation")
			}
		}
		return nil
	})
	if err := os.MkdirAll(grandchild, 0700); err != nil {
		t.Fatal(err)
	}
	changed := make(chan struct{}, 1)
	fresh := darwinMuxSubscribe(t, grandchild, darwinNamespaceFlags|unix.NOTE_WRITE, nil, func(s *darwinSubscription) error {
		s.event = func(*darwinHandle, unix.Kevent_t) error { notifySignal(changed); return nil }
		return nil
	})
	for _, s := range subs {
		s.stop()
	}
	darwinMuxCall(t, q, func() error {
		if fresh.invalid || fresh.dir == subs[2].dir || q.paths[grandchild] != fresh.dir || !fresh.dir.handle.live {
			return errors.New("old stops retired the replacement generation")
		}
		return nil
	})
	writeFileFixture(t, filepath.Join(grandchild, "new"), "fresh generation")
	wstestutil.WaitSignal(t, "replacement subtree remains armed", changed)
}

func TestDarwinMuxRelativeIOVsRetirementAndStop(t *testing.T) {
	for _, operation := range []string{"openat", "fstatat"} {
		t.Run(operation, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			dir := filepath.Join(root, "leaf")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			writeFileFixture(t, filepath.Join(dir, "target"), "existing")
			keeper := darwinMuxSubscribe(t, root, darwinNamespaceFlags, nil, nil)
			var w *darwinFileWatcher
			s := darwinMuxSubscribe(t, dir, darwinNamespaceFlags, nil, func(s *darwinSubscription) error {
				w = &darwinFileWatcher{base: "target", sub: s}
				s.cleanup = w.dropFile
				return w.armFile()
			})
			q := keeper.q
			entered, release := make(chan struct{}), make(chan struct{})
			retireStart, stopStart := make(chan struct{}), make(chan struct{})
			ioDone, retired, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var unblock, beginRetire, beginStop sync.Once
			var ioErr, retireErr error
			// Cleanup releases the seam and joins every launched command before
			// subscription cleanup can release the queue or remove the directory.
			t.Cleanup(func() {
				beginRetire.Do(func() { close(retireStart) })
				beginStop.Do(func() { close(stopStart) })
				unblock.Do(func() { close(release) })
				wstestutil.WaitSignal(t, "relative I/O joined", ioDone)
				wstestutil.WaitSignal(t, "retirement joined", retired)
				wstestutil.WaitSignal(t, "concurrent stop joined", stopped)
			})
			go func() {
				defer close(ioDone)
				ioErr = q.call(func() error {
					close(entered)
					<-release
					if operation == "openat" {
						return w.armFile()
					}
					changed, err := w.syncFile()
					if changed && err == nil {
						return errors.New("unchanged inode reported replacement")
					}
					return err
				})
			}()
			go func() {
				defer close(retired)
				<-retireStart
				retireErr = q.call(func() error { q.invalidateTree(dir); return nil })
			}()
			go func() { defer close(stopped); <-stopStart; s.stop() }()
			wstestutil.WaitSignal(t, "relative I/O holds directory on event loop", entered)
			beginRetire.Do(func() { close(retireStart) })
			wstestutil.Wait(t, "retirement queued behind relative I/O", func() (bool, string) {
				darwinMux.Lock()
				n := len(q.commands)
				darwinMux.Unlock()
				return n == 1, fmt.Sprintf("queued=%d", n)
			})
			beginStop.Do(func() { close(stopStart) })
			wstestutil.Wait(t, "stop queued behind retirement", func() (bool, string) {
				darwinMux.Lock()
				n := len(q.commands)
				darwinMux.Unlock()
				return n == 2, fmt.Sprintf("queued=%d", n)
			})
			unblock.Do(func() { close(release) })
			wstestutil.WaitSignal(t, "relative syscall completed before close", ioDone)
			wstestutil.WaitSignal(t, "retirement completed", retired)
			wstestutil.WaitSignal(t, "stop completed", stopped)
			if ioErr != nil || retireErr != nil {
				t.Fatalf("relative I/O=%v retirement=%v", ioErr, retireErr)
			}
			darwinMuxCall(t, q, func() error {
				if q.paths[dir] != nil || !s.invalid || s.dir.handle.live || w.file != nil || len(s.dir.subscribers) != 0 {
					return errors.New("retirement/stop retained relative I/O handles")
				}
				return nil
			})
		})
	}
}

func TestDarwinMuxFetchedBatchFDReuse(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	writeFileFixture(t, filepath.Join(dir, "target"), "existing")
	var w *darwinFileWatcher
	s := darwinMuxSubscribe(t, dir, darwinNamespaceFlags|unix.NOTE_WRITE, nil, func(s *darwinSubscription) error {
		w = &darwinFileWatcher{base: "target", sub: s}
		s.cleanup = w.dropFile
		return w.armFile()
	})
	darwinMuxCall(t, s.q, func() error {
		q := s.q
		var reused *darwinHandle
		defer func() { q.closeHandle(reused) }()
		var rearmed, delivered int
		s.event = func(h *darwinHandle, ev unix.Kevent_t) error {
			if h == s.dir.handle {
				oldFD := w.file.fd
				// Rearm first, then immediately reuse the closed old FD for a
				// distinct private registration in the same fetched batch.
				if err := w.armFile(); err != nil {
					return err
				}
				fd, err := unix.FcntlInt(uintptr(w.file.fd), unix.F_DUPFD_CLOEXEC, oldFD)
				if err != nil {
					return err
				}
				if fd != oldFD {
					_ = unix.Close(fd)
					return fmt.Errorf("reused fd=%d, want fetched fd=%d", fd, oldFD)
				}
				reused, err = q.armPrivate(fd, darwinFileFlags, s, "reused")
				rearmed++
				return err
			}
			if h == reused {
				delivered++
				return nil
			}
			return errors.New("fetched event reached the closed generation")
		}
		old := w.file
		q.dispatchBatch([]unix.Kevent_t{
			{Ident: uint64(s.dir.handle.fd), Filter: unix.EVFILT_VNODE, Fflags: unix.NOTE_WRITE},
			{Ident: uint64(old.fd), Filter: unix.EVFILT_VNODE, Fflags: unix.NOTE_WRITE},
		})
		if s.invalid || old.live || rearmed != 1 || delivered != 0 || reused == nil {
			return fmt.Errorf("stale batch: invalid=%v oldLive=%v rearmed=%d delivered=%d", s.invalid, old.live, rearmed, delivered)
		}
		q.dispatchBatch([]unix.Kevent_t{{Ident: uint64(reused.fd), Filter: unix.EVFILT_VNODE, Fflags: unix.NOTE_WRITE}})
		if delivered != 1 || s.invalid {
			return errors.New("fresh registration did not receive its own batch")
		}
		return nil
	})
}

func TestDarwinMuxConcurrentResubscribe(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(dir, "target")
	writeFileFixture(t, path, "existing")
	keeper := darwinMuxSubscribe(t, dir, darwinNamespaceFlags, nil, nil)
	const workers, iterations = 4, 16
	var wg sync.WaitGroup
	var failures, afterStop atomic.Int64
	errs := make(chan error, workers)
	done := make(chan struct{})
	t.Cleanup(func() { wstestutil.WaitSignal(t, "all resubscribe workers joined", done) })
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				var stopped atomic.Bool
				stop, err := StartFile(path, func() {
					if stopped.Load() {
						afterStop.Add(1)
					}
				}, func() { failures.Add(1) })
				if err != nil {
					errs <- err
					return
				}
				err = os.WriteFile(path, []byte("write during rearm/close/resubscribe"), 0600)
				if err == nil {
					err = keeper.q.call(func() error { return nil })
				}
				stop()
				stopped.Store(true)
				stop() // Idempotence while other subscribers continue reusing FDs.
				if err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	go func() { wg.Wait(); close(errs); close(done) }()
	wstestutil.WaitSignal(t, "concurrent resubscribe and writes completed", done)
	for err := range errs {
		t.Error(err)
	}
	darwinMuxCall(t, keeper.q, func() error {
		if len(keeper.q.paths) != 1 || len(keeper.q.handles) != 1 || len(keeper.dir.subscribers) != 1 || keeper.dir.mask != keeper.flags {
			return fmt.Errorf("resubscribe leaked state: paths=%d handles=%d subscribers=%d mask=%#x", len(keeper.q.paths), len(keeper.q.handles), len(keeper.dir.subscribers), keeper.dir.mask)
		}
		return nil
	})
	if failures.Load() != 0 || afterStop.Load() != 0 {
		t.Fatalf("unexpected failures=%d callbacks after stop=%d", failures.Load(), afterStop.Load())
	}
}
