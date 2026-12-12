//go:build linux

package wsdirwatch

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"unsafe"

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

func TestLinuxInotifyParsing(t *testing.T) {
	if unix.SizeofInotifyEvent != int(unsafe.Sizeof(unix.InotifyEvent{})) {
		t.Fatalf("unexpected SizeofInotifyEvent: %d", unix.SizeofInotifyEvent)
	}
	var batch []byte
	batch = append(batch, encodeInotifyEvent(1, unix.IN_MODIFY, "config.json")...)
	batch = append(batch, encodeInotifyEvent(1, unix.IN_CLOSE_WRITE, "config.json")...)
	batch = append(batch, encodeInotifyEvent(1, unix.IN_CREATE, "other.json")...)

	names, failed := parseInotifyEvents(batch)
	if failed {
		t.Fatal("unexpected failure on valid event batch")
	}
	if len(names) != 2 || names[0] != "config.json" || names[1] != "other.json" {
		t.Fatalf("names = %v, want [config.json other.json]", names)
	}

	for _, mask := range []uint32{unix.IN_Q_OVERFLOW, unix.IN_UNMOUNT, unix.IN_DELETE_SELF, unix.IN_MOVE_SELF, unix.IN_IGNORED} {
		ev := encodeInotifyEvent(-1, mask, "")
		if _, fail := parseInotifyEvents(ev); !fail {
			t.Fatalf("mask %#x did not trigger failure", mask)
		}
	}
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
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = w.Close(); _ = r.Close() })

			var (
				changedCount atomic.Int64
				failedCount  atomic.Int64
				failedCh     = make(chan struct{}, 1)
			)
			stop := startLinuxWatcher(r, func(string) {
				changedCount.Add(1)
			}, func() {
				failedCount.Add(1)
				notifySignal(failedCh)
			})
			t.Cleanup(stop)

			if len(tc.write) > 0 {
				if _, err := w.Write(tc.write); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
			}

			wstestutil.WaitSignal(t, tc.name+" triggers failed", failedCh)
			if got := failedCount.Load(); got != 1 {
				t.Fatalf("failedCount = %d, want 1", got)
			}
			if got := changedCount.Load(); got != 0 {
				t.Fatalf("changedCount = %d, want 0", got)
			}
			stop()
			stop()
		})
	}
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
