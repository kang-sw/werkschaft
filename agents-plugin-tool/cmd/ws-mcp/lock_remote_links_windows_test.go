//go:build windows

package main

import (
	"encoding/binary"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestRemoteLinksWindowsJunction(t *testing.T) {
	work, target := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	if err := setupRemoteLinks(work, map[string]string{"cache": target}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(work, "cache")
	info, err := os.Lstat(link)
	if err != nil || !wslockremote.IsReparsePoint(link, info) {
		t.Fatalf("junction is not a name-surrogate reparse point: %v", err)
	}
	exerciseRemoteLinks(t)
	exerciseRemoteLinksPrune(t)
}

func TestRemoteLinksWindowsReparseBounds(t *testing.T) {
	for _, size := range []int{0, 7, 8, 15, 16, 20} {
		buf := make([]byte, size)
		if size >= 8 {
			binary.LittleEndian.PutUint32(buf, remoteMountPointTag)
			binary.LittleEndian.PutUint16(buf[4:], 65535)
		}
		if _, _, err := decodeRemoteLink(buf); err == nil {
			t.Fatalf("accepted truncated buffer of size %d", size)
		}
	}
	buf := make([]byte, 18)
	binary.LittleEndian.PutUint32(buf, remoteMountPointTag)
	binary.LittleEndian.PutUint16(buf[4:], 10)
	binary.LittleEndian.PutUint16(buf[8:], 1)
	binary.LittleEndian.PutUint16(buf[10:], 2)
	if _, _, err := decodeRemoteLink(buf); err == nil {
		t.Fatal("accepted misaligned offset")
	}
}
