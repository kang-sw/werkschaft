//go:build windows

package wslockremote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

type testReparseDataHeader struct {
	ReparseTag        uint32
	ReparseDataLength uint16
	Reserved          uint16
}

type testMountPointReparseBuffer struct {
	SubstituteNameOffset uint16
	SubstituteNameLength uint16
	PrintNameOffset      uint16
	PrintNameLength      uint16
	PathBuffer           [1]uint16
}

func makeTestWindowsJunction(t *testing.T, linkPath, targetPath string) {
	t.Helper()
	absTarget, err := filepath.Abs(targetPath)
	mustSync(t, err)
	sub := windows.StringToUTF16(`\??\` + absTarget)
	prt := windows.StringToUTF16(absTarget)
	words := append(append([]uint16{}, sub...), prt...)

	hdrBytes := uint16(unsafe.Offsetof(testMountPointReparseBuffer{}.PathBuffer))
	dataLen := int(hdrBytes) + len(words)*2
	totalHdr := int(unsafe.Sizeof(testReparseDataHeader{}))
	buf := make([]byte, totalHdr+dataLen)
	hdr := (*testReparseDataHeader)(unsafe.Pointer(&buf[0]))
	hdr.ReparseTag = 0xA0000003 // IO_REPARSE_TAG_MOUNT_POINT
	hdr.ReparseDataLength = uint16(dataLen)
	mp := (*testMountPointReparseBuffer)(unsafe.Pointer(&buf[totalHdr]))
	mp.SubstituteNameOffset = 0
	mp.SubstituteNameLength = uint16((len(sub) - 1) * 2)
	mp.PrintNameOffset = uint16(len(sub) * 2)
	mp.PrintNameLength = uint16((len(prt) - 1) * 2)
	copy(unsafe.Slice(&mp.PathBuffer[0], len(words)), words)

	mustSync(t, os.Mkdir(linkPath, 0755))
	ptr, err := windows.UTF16PtrFromString(linkPath)
	mustSync(t, err)
	h, err := windows.CreateFile(ptr, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	mustSync(t, err)
	defer windows.CloseHandle(h)
	var returned uint32
	const fsctlSetReparsePoint = 0x000900A4
	if err := windows.DeviceIoControl(h, fsctlSetReparsePoint, &buf[0], uint32(len(buf)), nil, 0, &returned, nil); err != nil {
		t.Fatalf("DeviceIoControl FSCTL_SET_REPARSE_POINT(%q -> %q): %v", linkPath, absTarget, err)
	}
}

func TestWindowsJunctionReparsePointSafeguards(t *testing.T) {
	root := t.TempDir()
	target := t.TempDir()
	putSync(t, target, "keep.txt", "precious-target-data")
	putSync(t, root, "src.txt", "local-file")

	junction := filepath.Join(root, "deps", "sdk")
	mustSync(t, os.MkdirAll(filepath.Dir(junction), 0755))
	makeTestWindowsJunction(t, junction, target)

	info, err := os.Lstat(junction)
	mustSync(t, err)
	if !IsReparsePoint(junction, info) {
		t.Fatalf("IsReparsePoint returned false for NTFS junction %q (mode=%v)", junction, info.Mode())
	}

	// canonicalRoot, checkedPath, and ensureDir reject junctions.
	if _, err := canonicalRoot(junction); err == nil {
		t.Fatal("canonicalRoot accepted NTFS junction")
	}
	if _, err := checkedPath(root, "deps/sdk/escape.txt", false); err == nil {
		t.Fatal("checkedPath traversed NTFS junction")
	}
	if _, err := ensureDir(root, "deps/sdk"); err == nil {
		t.Fatal("ensureDir accepted NTFS junction")
	}

	// scanTree excludes junction via both root exclude (/deps/sdk) and trailing-slash user exclude (deps/sdk/).
	for _, ex := range [][]string{{"/deps/sdk"}, {"deps/sdk/"}} {
		entries, err := scanTree(context.Background(), root, ex, true, SymlinkPreserve)
		mustSync(t, err)
		for _, e := range entries {
			if strings.HasPrefix(e.Path, "deps/sdk") {
				t.Fatalf("excluded %v failed to skip junction entry %+v", ex, e)
			}
		}
	}

	// scanTree under SymlinkSkip skips unexcluded junctions safely.
	entries, err := scanTree(context.Background(), root, nil, true, SymlinkSkip)
	mustSync(t, err)
	for _, e := range entries {
		if strings.HasPrefix(e.Path, "deps/sdk") {
			t.Fatalf("SymlinkSkip traversed junction entry %+v", e)
		}
	}

	// scanTree under SymlinkError rejects unexcluded junctions.
	if _, err := scanTree(context.Background(), root, nil, true, SymlinkError); err == nil {
		t.Fatal("SymlinkError accepted NTFS junction")
	}

	// removeEntry under SymlinkSkip protects the junction; SymlinkPreserve unlinks only the junction.
	mustSync(t, removeEntry(root, "deps/sdk", nil, SymlinkSkip))
	if _, err := os.Lstat(junction); err != nil {
		t.Fatalf("SymlinkSkip removeEntry deleted junction: %v", err)
	}
	mustSync(t, removeEntry(root, "deps/sdk", nil, SymlinkPreserve))
	if _, err := os.Lstat(junction); !os.IsNotExist(err) {
		t.Fatalf("SymlinkPreserve removeEntry left junction: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "keep.txt")); err != nil || string(got) != "precious-target-data" {
		t.Fatalf("junction target modified on unlink: %q err=%v", got, err)
	}
}
