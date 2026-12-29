//go:build darwin

package wsdirwatch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func TestDarwinFileLargeDirectory(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for i := range 140 {
		writeFileFixture(t, filepath.Join(dir, fmt.Sprintf("sibling-%d", i)), "sibling")
	}
	path := filepath.Join(dir, "target")
	writeFileFixture(t, path, "initial")
	if maxDarwinFileHandles != defaultMaxDarwinFileHandles {
		t.Fatalf("directory handle cap changed: %d", maxDarwinFileHandles)
	}
	stop, err := Start(dir, nil, nil)
	if stop != nil {
		stop()
	}
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Start error=%v, want unsupported", err)
	}
	before := wsstate.FileIOCounters()
	f := startFileFixture(t, path)
	after := wsstate.FileIOCounters()
	if n := after["file_io_open"] - before["file_io_open"]; n != int64(namespaceAncestorCount(dir)+3) {
		t.Fatalf("setup opens=%d, want one per ancestor plus parent, target, shared kqueue", n)
	}
	if after["file_io_read_dir"] != before["file_io_read_dir"] {
		t.Fatal("StartFile enumerated siblings")
	}
	f.stop()
	exerciseFileReplacement(t, path)
}

func TestDarwinFileFiltersSiblingEvents(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(dir, "target")
	writeFileFixture(t, path, "initial")
	var count atomic.Int64
	signal := make(chan struct{}, 1)
	stop, err := StartFile(path, func() {
		count.Add(1)
		notifySignal(signal)
	}, func() { count.Add(1000) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	before := wsstate.FileIOCounters()["file_io_stat"]
	sibling := filepath.Join(dir, "sibling")
	writeFileFixture(t, sibling, "created")
	// The parent event's identity comparison performs two stats. Observing
	// both establishes that sibling activity reached the watcher before the
	// negative assertion, without a scheduler-dependent quiet period.
	wstestutil.Wait(t, "sibling event identity comparison", func() (bool, string) {
		n := wsstate.FileIOCounters()["file_io_stat"] - before
		return n >= 2, fmt.Sprintf("stats=%d", n)
	})
	writeFileFixture(t, sibling, "sibling write")
	if n := count.Load(); n != 0 {
		t.Fatalf("sibling activity emitted %d callbacks", n)
	}
	// A single append syscall produces one EV_CLEAR vnode notification.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("target write"); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "target write after sibling activity", signal)
	stop()
	if n := count.Load(); n != 1 {
		t.Fatalf("changed callbacks=%d, want exactly 1", n)
	}
}

// Exercise identity transitions directly as well as through real events, so
// the re-arm assertion cannot be satisfied by a delayed old-vnode callback.
func TestDarwinFileSyncIdentityAndSymlink(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(dir, "target")
	writeFileFixture(t, path, "initial")
	s, err := sharedDarwinSubscribe(dir, darwinNamespaceFlags, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stop)
	// Keep the fixture's direct identity transitions on the descriptor owner.
	// No event handler is installed: only explicit syncFile calls rearm it.
	run := func(fn func() error) {
		t.Helper()
		if err := s.q.call(fn); err != nil {
			t.Fatal(err)
		}
	}
	w := &darwinFileWatcher{base: "target", sub: s}
	run(func() error { s.cleanup = w.dropFile; return w.armFile() })
	check := func(wantChanged bool) {
		t.Helper()
		run(func() error {
			changed, err := w.syncFile()
			if err != nil || changed != wantChanged {
				return fmt.Errorf("syncFile()=(%v, %v), want changed=%v", changed, err, wantChanged)
			}
			if w.file != nil {
				var armed, named unix.Stat_t
				if err := unix.Fstat(w.file.fd, &armed); err != nil {
					return err
				}
				if err := unix.Fstatat(s.dir.handle.fd, "target", &named, unix.AT_SYMLINK_NOFOLLOW); err != nil {
					return err
				}
				if armed.Dev != named.Dev || armed.Ino != named.Ino {
					return errors.New("watch still armed on replaced inode")
				}
			}
			return nil
		})
	}
	writeFileFixture(t, filepath.Join(dir, "sibling"), "unrelated")
	check(false)
	temp := filepath.Join(dir, "temp")
	writeFileFixture(t, temp, "replacement")
	if err := os.Rename(temp, path); err != nil {
		t.Fatal(err)
	}
	check(true)
	check(false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(true)
	run(func() error {
		if w.file != nil {
			return errors.New("absent target retained vnode")
		}
		return nil
	})
	writeFileFixture(t, path, "recreated")
	check(true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "sibling"), path); err != nil {
		t.Fatal(err)
	}
	check(true)
	run(func() error {
		if w.file != nil {
			return errors.New("followed replacement symlink")
		}
		if err := w.armFile(); err != nil || w.file != nil {
			return fmt.Errorf("initial symlink arm: file=%v err=%v", w.file, err)
		}
		return nil
	})
}
