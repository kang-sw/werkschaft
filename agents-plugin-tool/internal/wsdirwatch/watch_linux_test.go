//go:build linux

package wsdirwatch

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func encodeInotifyEvent(wd int32, mask uint32, name string) []byte {
	nameBytes := []byte(name)
	if name != "" {
		nameBytes = append(nameBytes, 0)
		for len(nameBytes)%4 != 0 {
			nameBytes = append(nameBytes, 0)
		}
	}
	buf := make([]byte, unix.SizeofInotifyEvent+len(nameBytes))
	binary.LittleEndian.PutUint32(buf[0:4], uint32(wd))
	binary.LittleEndian.PutUint32(buf[4:8], mask)
	// cookie [8:12] = 0
	binary.LittleEndian.PutUint32(buf[12:16], uint32(len(nameBytes)))
	copy(buf[16:], nameBytes)
	return buf
}

func TestLinuxWatchReportsOverflowAndReadFailure(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write []byte
	}{
		{name: "overflow", write: encodeInotifyEvent(-1, unix.IN_Q_OVERFLOW, "")},
		{name: "unmount", write: encodeInotifyEvent(1, unix.IN_UNMOUNT, "")},
		{name: "ignored", write: encodeInotifyEvent(1, unix.IN_IGNORED, "")},
		{name: "delete_self", write: encodeInotifyEvent(1, unix.IN_DELETE_SELF, "")},
		{name: "move_self", write: encodeInotifyEvent(1, unix.IN_MOVE_SELF, "")},
		{name: "read_eof", write: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {

			var changedCount, failedCount atomic.Int64
			failedCh := make(chan struct{}, 2)
			q, w := newLinuxQueueFixture(t, func(string) { changedCount.Add(1) }, func() { failedCount.Add(1); notifySignal(failedCh) })

			if len(tc.write) > 0 {
				if _, err := w.Write(tc.write); err != nil {
					t.Fatal(err)
				}
			}
			if len(tc.write) == 0 {
				// Read failure is independently proven by EOF, without any event bytes.
				_ = w.Close()
			}
			// Event failure must arrive with the writer OPEN. Otherwise EOF could
			// hide missing overflow/lifecycle handling in the production decoder.
			wstestutil.WaitSignal(t, tc.name+" invalidates first subscriber", failedCh)
			wstestutil.WaitSignal(t, tc.name+" invalidates second subscriber", failedCh)
			_ = w.Close()
			wstestutil.WaitSignal(t, "shared reader finishes invalidation", q.done)

			if got := failedCount.Load(); got != 2 {
				t.Fatalf("failedCount = %d, want 2", got)
			}
			if got := changedCount.Load(); got != 0 {
				t.Fatalf("changedCount = %d, want 0", got)
			}
		})
	}
}

// newLinuxQueueFixture drives the production shared reader with two independent
// cached consumers of one descriptor. Cleanup always unblocks and joins it.
func newLinuxQueueFixture(t *testing.T, changed func(string), failed func()) (*linuxEventQueue, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	q := &linuxEventQueue{fd: -1, file: r, refs: 2, done: make(chan struct{}), paths: map[string]*linuxWatchPath{}, descriptors: map[int32]*linuxWatchPath{}}
	p := &linuxWatchPath{path: "/fixture", wd: 1, subscribers: map[*linuxSubscription]struct{}{}}
	for range 2 {
		p.subscribers[&linuxSubscription{leaf: true, changed: changed, failed: failed}] = struct{}{}
	}
	q.paths[p.path] = p
	q.descriptors[p.wd] = p
	go q.run()
	t.Cleanup(func() { _ = w.Close(); _ = r.Close(); wstestutil.WaitSignal(t, "shared reader exits", q.done) })
	return q, w
}

// Count this process's instances, rather than assuming an idle host or changing
// per-user limits shared by concurrent suite jobs.
func linuxInstanceCount(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if err == nil && strings.Contains(target, "inotify") {
			count++
		}
	}
	return count
}

func TestLinuxNamespaceUsesOneInstanceAndReleases(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(root, "one", "two", "three", "four")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	baseline := linuxInstanceCount(t)
	for _, file := range []bool{false, true} {
		var stop func()
		var err error
		if file {
			stop, err = StartFile(filepath.Join(dir, "config.json"), nil, nil)
		} else {
			stop, err = Start(dir, nil, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(stop)
		if got := linuxInstanceCount(t); got != baseline+1 {
			t.Fatalf("armed instances = %d, want %d", got, baseline+1)
		}
		stop()
		stop()
		if got := linuxInstanceCount(t); got != baseline {
			t.Fatalf("stopped instances = %d, want %d", got, baseline)
		}
	}
	for range 10 {
		if stop, err := Start(filepath.Join(dir, "missing"), nil, nil); err == nil {
			stop()
			t.Fatal("missing leaf admitted")
		}
	}
	if got := linuxInstanceCount(t); got != baseline {
		t.Fatalf("failed admission leaked instances: %d, want %d", got, baseline)
	}
}

func TestLinuxConcurrentSubscriptionsShareQueue(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(root, "shared")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	baseline := linuxInstanceCount(t)
	const count = 40
	stops := make([]func(), count)
	signals := make([]chan struct{}, count)
	var wg sync.WaitGroup
	for i := range count {
		signals[i] = make(chan struct{}, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			stop, err := Start(dir, func(name string) {
				if name == "change" {
					notifySignal(signals[i])
				}
			}, nil)
			if err != nil {
				t.Error(err)
				return
			}
			stops[i] = stop
		}()
	}
	wg.Wait()
	t.Cleanup(func() {
		for _, stop := range stops {
			if stop != nil {
				stop()
			}
		}
	})
	if t.Failed() {
		t.FailNow()
	}
	if got := linuxInstanceCount(t); got != baseline+1 {
		t.Fatalf("instances = %d, want %d", got, baseline+1)
	}
	linuxMux.Lock()
	queue := linuxMux.active
	refs := len(queue.paths[dir].subscribers)
	paths := len(queue.paths)
	descriptors := len(queue.descriptors)
	linuxMux.Unlock()
	if refs != count || paths != descriptors {
		t.Fatalf("subscribers=%d paths=%d descriptors=%d", refs, paths, descriptors)
	}
	if err := os.WriteFile(filepath.Join(dir, "change"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, signal := range signals {
		wstestutil.WaitSignal(t, "shared event fanout", signal)
	}
	for _, stop := range stops[:count-1] {
		stop()
	}
	linuxMux.Lock()
	refs = len(queue.paths[dir].subscribers)
	linuxMux.Unlock()
	if refs != 1 || linuxInstanceCount(t) != baseline+1 {
		t.Fatal("early unsubscribe removed shared watch")
	}
	stops[count-1]()
	wstestutil.WaitSignal(t, "last subscriber joins shared reader", queue.done)
	linuxMux.Lock()
	active := linuxMux.active
	remaining := len(queue.paths)
	linuxMux.Unlock()
	if active != nil || remaining != 0 || linuxInstanceCount(t) != baseline {
		t.Fatal("shared queue leaked after last stop")
	}
}

func TestLinuxRejectedAliasPreservesExistingWatch(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	real, alias := filepath.Join(root, "real"), filepath.Join(root, "alias")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	signal := make(chan struct{}, 1)
	stop, err := Start(real, func(name string) {
		if name == "change" {
			notifySignal(signal)
		}
	}, func() { t.Error("existing watch invalidated by rejected alias") })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	if aliasStop, err := Start(alias, nil, nil); err == nil {
		aliasStop()
		t.Fatal("symlink admitted")
	}
	if err := os.WriteFile(filepath.Join(real, "change"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "original descriptor survives rejected alias", signal)
}

func TestLinuxAncestorRetiresDescendantsBeforeCleanup(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	ancestor := filepath.Join(root, "ancestor")
	leaf := filepath.Join(ancestor, "leaf")
	if err := os.MkdirAll(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	invalid := make(chan struct{}, 1)
	stopAncestor, err := platformNamespaceStart(ancestor, func() { notifySignal(invalid) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stopAncestor)
	// Deliberately retain the old leaf subscription after invalidation. This
	// deterministically exercises admission before the public wrapper cleans up.
	stopLeaf, err := platformStart(leaf, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stopLeaf)
	if err := os.Rename(ancestor, ancestor+"-moved"); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "ancestor invalidation", invalid)
	if err := os.MkdirAll(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	changed := make(chan struct{}, 1)
	stopReplacement, err := platformStart(leaf, func(name string) {
		if name == "new" {
			notifySignal(changed)
		}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stopReplacement)
	// Cleanup of the old subscriptions must not remove the replacement's watch.
	stopLeaf()
	stopAncestor()
	if err := os.WriteFile(filepath.Join(leaf, "new"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "replacement leaf event before old lifecycle cleanup", changed)
}

func TestLinuxAncestorMaskUpgradeDowngrade(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	stopAncestor, err := platformNamespaceStart(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stopAncestor)
	assertMask := func(want uint32) {
		t.Helper()
		linuxMux.Lock()
		defer linuxMux.Unlock()
		q := linuxMux.active
		p := q.paths[dir]
		if p.mask != want {
			t.Fatalf("mask=%#x want=%#x", p.mask, want)
		}
		raw, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", q.fd))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[0] != "inotify" {
				continue
			}
			wd, _ := strconv.ParseInt(strings.TrimPrefix(fields[1], "wd:"), 16, 32)
			if int32(wd) != p.wd {
				continue
			}
			var mask uint64
			maskFound := false
			for _, field := range fields {
				if strings.HasPrefix(field, "mask:") {
					var err error
					mask, err = strconv.ParseUint(strings.TrimPrefix(field, "mask:"), 16, 32)
					if err != nil {
						t.Fatal(err)
					}
					maskFound = true
					break
				}
			}
			if !maskFound {
				t.Fatalf("missing kernel mask: %s", line)
			}
			if want == linuxNamespaceMask {
				// Literal forbidden entry bits make this assertion independent of the
				// production mask constants: broadening them must fail this test.
				const forbidden = unix.IN_MODIFY | unix.IN_CLOSE_WRITE | unix.IN_ATTRIB | unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO
				if mask&forbidden != 0 {
					t.Fatalf("ancestor kernel mask contains entry bits: %#x", mask)
				}
			}
			if uint32(mask)&linuxChangeMask != want&linuxChangeMask {
				t.Fatalf("kernel mask=%#x want change mask=%#x", mask, want&linuxChangeMask)
			}
			found = true
		}
		if !found {
			t.Fatal("kernel watch descriptor missing")
		}
	}
	assertMask(linuxNamespaceMask)
	stopLeaf, err := platformStart(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stopLeaf)
	assertMask(linuxWatchMask)
	stopLeaf()
	assertMask(linuxNamespaceMask)
}
