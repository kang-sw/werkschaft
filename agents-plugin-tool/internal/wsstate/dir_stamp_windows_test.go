package wsstate

import (
	"os"
	"syscall"
	"testing"
	"time"
)

func TestDirStampMetadataParityWindows(t *testing.T) {
	created := syscall.Filetime{LowDateTime: 123, HighDateTime: 456}
	base := identityTestInfo{
		size: 0,
		mode: os.ModeDir | 0755,
		mod:  time.Unix(100, 0),
		sys:  &syscall.Win32FileAttributeData{CreationTime: created},
	}
	stamp := DirStampOf(base)
	if stamp.Identity == "" {
		t.Fatal("directory stamp lost Windows CreationTime identity")
	}
	for _, tc := range []struct {
		name string
		edit func(*identityTestInfo)
		want bool
	}{
		{"equal", func(*identityTestInfo) {}, true},
		{"creation low", func(i *identityTestInfo) {
			i.sys = &syscall.Win32FileAttributeData{CreationTime: syscall.Filetime{LowDateTime: 124, HighDateTime: 456}}
		}, false},
		{"creation high", func(i *identityTestInfo) {
			i.sys = &syscall.Win32FileAttributeData{CreationTime: syscall.Filetime{LowDateTime: 123, HighDateTime: 457}}
		}, false},
		{"size", func(i *identityTestInfo) { i.size++ }, false},
		{"mtime", func(i *identityTestInfo) { i.mod = i.mod.Add(time.Nanosecond) }, false},
		{"mode", func(i *identityTestInfo) { i.mode = os.ModeDir | 0700 }, false},
		{"regular file", func(i *identityTestInfo) { i.mode = 0600 }, false},
		{"missing sys", func(i *identityTestInfo) { i.sys = nil }, false},
		{"wrong sys", func(i *identityTestInfo) { i.sys = "unexpected" }, false},
		{"nil sys pointer", func(i *identityTestInfo) { i.sys = (*syscall.Win32FileAttributeData)(nil) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := base
			tc.edit(&other)
			got := MatchDirStamp(stamp, other)
			wantParity := SameDirMetadata(base, other)
			if got != tc.want {
				t.Fatalf("MatchDirStamp = %v, want %v", got, tc.want)
			}
			if got != wantParity {
				t.Fatalf("MatchDirStamp = %v, SameDirMetadata = %v", got, wantParity)
			}
			if other.sys == nil || other.sys == "unexpected" {
				if DirStampOf(other) != (DirStamp{}) {
					t.Fatalf("unavailable identity produced non-zero stamp: %+v", DirStampOf(other))
				}
			}
		})
	}
	if DirStampOf(identityTestInfo{mode: os.ModeDir | 0755, sys: (*syscall.Win32FileAttributeData)(nil)}) != (DirStamp{}) {
		t.Fatal("nil Win32FileAttributeData pointer produced non-zero stamp")
	}
	if MatchDirStamp(DirStamp{}, base) || MatchDirStamp(stamp, nil) {
		t.Fatal("zero stamp or nil FileInfo matched")
	}
}
