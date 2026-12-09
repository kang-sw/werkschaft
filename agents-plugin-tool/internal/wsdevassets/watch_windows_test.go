//go:build windows

package wsdevassets

import (
	"encoding/binary"
	"os"
	"path/filepath"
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
