//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func TestPruneFileIdentityWindowsExclusiveHolder(t *testing.T) {
	for _, kind := range []string{"file", "dir"} {
		t.Run(kind, func(t *testing.T) {
			p := filepath.Join(wstestutil.CanonicalTempDir(t), kind)
			var access, flags uint32
			if kind == "dir" {
				if err := os.Mkdir(p, 0700); err != nil {
					t.Fatal(err)
				}
				access = windows.GENERIC_READ
				flags = windows.FILE_FLAG_BACKUP_SEMANTICS
			} else {
				if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
					t.Fatal(err)
				}
				access = windows.GENERIC_READ | windows.GENERIC_WRITE
			}
			ptr, err := windows.UTF16PtrFromString(p)
			if err != nil {
				t.Fatal(err)
			}
			h, err := windows.CreateFile(ptr, access, 0, nil, windows.OPEN_EXISTING, flags, 0)
			if err != nil {
				t.Fatal(err)
			}
			var closeOnce sync.Once
			var closeErr error
			closeHandle := func() {
				closeOnce.Do(func() {
					closeErr = windows.CloseHandle(h)
				})
			}
			t.Cleanup(closeHandle)

			_, idOpen, err := remotePruneLstatIdentity(p)
			if err != nil {
				t.Fatal(err)
			}
			if idOpen == (remotePruneFileID{}) {
				t.Fatal("captured zero identity while handle held")
			}
			closeHandle()
			if closeErr != nil {
				t.Fatal(closeErr)
			}
			_, idClosed, err := remotePruneLstatIdentity(p)
			if err != nil {
				t.Fatal(err)
			}
			if idOpen != idClosed {
				t.Fatalf("identity changed across handle close: open=%+v closed=%+v", idOpen, idClosed)
			}
		})
	}
}

func TestPruneFileIdentityWindowsJunctionNoFollow(t *testing.T) {
	work, target := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	if err := setupRemoteLinks(work, map[string]string{"cache": target}); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(work, "cache")
	_, targetID, err := remotePruneLstatIdentity(target)
	if err != nil {
		t.Fatal(err)
	}
	_, junctionID, err := remotePruneLstatIdentity(junction)
	if err != nil {
		t.Fatal(err)
	}
	if targetID == (remotePruneFileID{}) || junctionID == (remotePruneFileID{}) {
		t.Fatalf("zero identity: target=%+v junction=%+v", targetID, junctionID)
	}
	if junctionID == targetID {
		t.Fatalf("junction identity %+v matched target identity %+v", junctionID, targetID)
	}
}

func TestPruneFileIdentityWindowsLongPath(t *testing.T) {
	p := wstestutil.CanonicalTempDir(t)
	seg := strings.Repeat("d", 70)
	for len(p) <= 300 {
		p = filepath.Join(p, seg)
	}
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	_, id, err := remotePruneLstatIdentity(p)
	if err != nil {
		t.Fatal(err)
	}
	if id == (remotePruneFileID{}) {
		t.Fatal("captured zero identity for long path")
	}
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !remotePruneSameIdentity(p, info, id) {
		t.Fatalf("long path did not match captured identity %+v", id)
	}
}

func TestPruneLongPathMapping(t *testing.T) {
	longTail := strings.Repeat("a", 250)
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{
			name: "short absolute unchanged",
			in:   `C:\short\path`,
			want: `C:\short\path`,
		},
		{
			name: "long drive absolute gets extended prefix",
			in:   `C:\` + longTail,
			want: `\\?\C:\` + longTail,
		},
		{
			name: "long UNC gets UNC extended prefix",
			in:   `\\server\share\` + longTail,
			want: `\\?\UNC\server\share\` + longTail,
		},
		{
			name: "already extended unchanged",
			in:   `\\?\C:\` + longTail,
			want: `\\?\C:\` + longTail,
		},
		{
			name: "long relative unchanged",
			in:   `rel\` + longTail,
			want: `rel\` + longTail,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := remotePruneLongPath(tc.in); got != tc.want {
				t.Fatalf("remotePruneLongPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
