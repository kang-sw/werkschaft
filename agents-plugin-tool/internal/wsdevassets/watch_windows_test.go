//go:build windows

package wsdevassets

import (
	"encoding/binary"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

type assetNotifyRecord struct {
	action uint32
	name   string
}

func assetNotifyBuffer(records ...assetNotifyRecord) []byte {
	var buf []byte
	for i, record := range records {
		name := utf16.Encode([]rune(record.name))
		size := (12 + 2*len(name) + 3) &^ 3
		b := make([]byte, size)
		if i+1 < len(records) {
			binary.LittleEndian.PutUint32(b, uint32(size))
		}
		binary.LittleEndian.PutUint32(b[4:], record.action)
		binary.LittleEndian.PutUint32(b[8:], uint32(2*len(name)))
		for j, c := range name {
			binary.LittleEndian.PutUint16(b[12+2*j:], c)
		}
		buf = append(buf, b...)
	}
	return buf
}

func TestWindowsAssetNotificationsIgnoreOnlyDirectoryTimestampNoise(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "brand"), 0700); err != nil {
		t.Fatal(err)
	}
	putSource(t, filepath.Join(dir, "page.css"), "first")
	directory := assetNotifyRecord{windows.FILE_ACTION_MODIFIED, "brand"}
	file := assetNotifyRecord{windows.FILE_ACTION_MODIFIED, "page.css"}
	cases := []struct {
		name    string
		records []assetNotifyRecord
		want    bool
	}{
		{"directory timestamp", []assetNotifyRecord{directory}, false},
		{"repeated directory timestamps", []assetNotifyRecord{directory, directory}, false},
		{"file write", []assetNotifyRecord{file}, true},
		{"file event after directory timestamp", []assetNotifyRecord{directory, file}, true},
		{"disappeared entry", []assetNotifyRecord{{windows.FILE_ACTION_MODIFIED, "missing"}}, true},
		{"directory added", []assetNotifyRecord{{windows.FILE_ACTION_ADDED, "brand"}}, true},
		{"directory removed", []assetNotifyRecord{{windows.FILE_ACTION_REMOVED, "brand"}}, true},
		{"directory rename old", []assetNotifyRecord{{windows.FILE_ACTION_RENAMED_OLD_NAME, "brand"}}, true},
		{"directory rename new", []assetNotifyRecord{{windows.FILE_ACTION_RENAMED_NEW_NAME, "brand"}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := windowsAssetNotificationChanged(dir, assetNotifyBuffer(tc.records...)); got != tc.want {
				t.Fatalf("changed=%v want %v", got, tc.want)
			}
		})
	}
	good := assetNotifyBuffer(directory)
	odd := append([]byte(nil), good...)
	binary.LittleEndian.PutUint32(odd[8:], 3)
	oversized := append([]byte(nil), good...)
	binary.LittleEndian.PutUint32(oversized[8:], uint32(len(good)))
	badNext := append([]byte(nil), good...)
	binary.LittleEndian.PutUint32(badNext, 1)
	for _, buf := range [][]byte{nil, {0}, odd, oversized, badNext} {
		if !windowsAssetNotificationChanged(dir, buf) {
			t.Fatal("uncertain notification was suppressed")
		}
	}
}

func TestWindowsNativeWatcherStopPendingAndConcurrentChange(t *testing.T) {
	for _, edit := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "concurrent-edit"}[edit], func(t *testing.T) {
			root := openTree(t)
			for i := 0; i < 20; i++ {
				stop, err := platformWatchRoot(root, func() {})
				if err != nil {
					t.Fatal(err)
				}
				start, writeDone := make(chan struct{}), make(chan struct{})
				var writeErr error
				go func() {
					defer close(writeDone)
					<-start
					if edit {
						writeErr = os.WriteFile(filepath.Join(root.Dir(), AssetDirs[0], "edit.css"), []byte("edit"), 0600)
					}
				}()
				done := make(chan struct{})
				go func() {
					close(start)
					var wg sync.WaitGroup
					wg.Add(2)
					terminals := make([]<-chan struct{}, 2)
					for j := 0; j < 2; j++ {
						go func(i int) { defer wg.Done(); terminals[i] = stop() }(j)
					}
					wg.Wait()
					if terminals[0] == nil || terminals[0] != terminals[1] {
						t.Errorf("concurrent stops returned different terminal channels")
					} else {
						<-terminals[0] // Actual cleanup: workers consumed, handles closed.
					}
					close(done)
				}()
				wstestutil.WaitSignal(t, "native stop joins pending I/O", done)
				wstestutil.WaitSignal(t, "concurrent edit completed", writeDone)
				if writeErr != nil {
					t.Fatal(writeErr)
				}
			}
		})
	}
}

func TestWindowsNativeWatcherPartialSetupFailurePropagatesCleanup(t *testing.T) {
	root := openTree(t)
	// The first asset directory arms a worker; removing the second makes
	// setup fail partway, after that worker is already pending.
	if err := os.RemoveAll(filepath.Join(root.Dir(), AssetDirs[1])); err != nil {
		t.Fatal(err)
	}
	stop, err := platformWatchRoot(root, func() {})
	if err == nil {
		if stop != nil {
			wstestutil.WaitSignal(t, "partial setup cleanup completes", stop())
		}
		t.Fatal("partial setup unexpectedly succeeded")
	}
	if stop == nil {
		t.Fatal("partial setup failure lost the cleanup owner")
	}
	terminal := stop()
	if again := stop(); again != terminal {
		t.Fatal("concurrent stops returned different terminal channels")
	}
	wstestutil.WaitSignal(t, "partial setup cleanup completes", terminal)
}
