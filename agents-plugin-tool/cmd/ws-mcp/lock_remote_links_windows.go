//go:build windows

package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"golang.org/x/sys/windows"
)

const remoteMountPointTag = uint32(0xa0000003)
const remoteSymlinkTag = uint32(0xa000000c)
const remoteReparseBufferSize = 16384

func remoteUTF16Bytes(s string) []byte {
	words := utf16.Encode([]rune(s))
	out := make([]byte, len(words)*2)
	for i, word := range words {
		binary.LittleEndian.PutUint16(out[i*2:], word)
	}
	return out
}

func createRemoteLink(linkPath, target string) (err error) {
	absTarget := filepath.Clean(target)
	substitute := absTarget
	if !strings.HasPrefix(substitute, `\??\`) {
		substitute = `\??\` + substitute
	}
	sub, print := remoteUTF16Bytes(substitute), remoteUTF16Bytes(absTarget)
	buf := make([]byte, 16+len(sub)+2+len(print)+2)
	if len(buf) > remoteReparseBufferSize {
		return fmt.Errorf("remote_links junction target exceeds reparse buffer size")
	}
	binary.LittleEndian.PutUint32(buf, remoteMountPointTag)
	binary.LittleEndian.PutUint16(buf[4:], uint16(len(buf)-8))
	binary.LittleEndian.PutUint16(buf[10:], uint16(len(sub)))
	binary.LittleEndian.PutUint16(buf[12:], uint16(len(sub)+2))
	binary.LittleEndian.PutUint16(buf[14:], uint16(len(print)))
	copy(buf[16:], sub)
	copy(buf[16+len(sub)+2:], print)
	if err = os.Mkdir(linkPath, 0755); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(linkPath)
		}
	}()
	ptr, err := windows.UTF16PtrFromString(linkPath)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(ptr, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var returned uint32
	return windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &buf[0], uint32(len(buf)), nil, 0, &returned, nil)
}

func readRemoteLink(linkPath string, info os.FileInfo) (string, bool, error) {
	if !wslockremote.IsReparsePoint(linkPath, info) && info.Mode()&os.ModeSymlink == 0 {
		return "", false, nil
	}
	ptr, err := windows.UTF16PtrFromString(linkPath)
	if err != nil {
		return "", false, err
	}
	h, err := windows.CreateFile(ptr, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", false, err
	}
	defer windows.CloseHandle(h)
	buf := make([]byte, remoteReparseBufferSize)
	var returned uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &buf[0], uint32(len(buf)), &returned, nil); err != nil {
		return "", false, err
	}
	if returned > uint32(len(buf)) {
		return "", false, fmt.Errorf("invalid junction buffer length")
	}
	return decodeRemoteLink(buf[:returned])
}

func decodeRemoteLink(buf []byte) (string, bool, error) {
	invalid := func() (string, bool, error) { return "", false, fmt.Errorf("invalid junction reparse buffer") }
	if len(buf) < 8 {
		return invalid()
	}
	tag := binary.LittleEndian.Uint32(buf)
	header := 16
	switch tag {
	case remoteMountPointTag:
	case remoteSymlinkTag:
		header = 20
	default:
		return "", false, nil
	}
	end := 8 + int(binary.LittleEndian.Uint16(buf[4:]))
	if end > len(buf) || end < header {
		return invalid()
	}
	decode := func(offset, length int) (string, error) {
		if offset%2 != 0 || length%2 != 0 || offset > end-header || length > end-header-offset {
			return "", fmt.Errorf("invalid junction name bounds")
		}
		words := make([]uint16, length/2)
		for i := range words {
			words[i] = binary.LittleEndian.Uint16(buf[header+offset+i*2:])
		}
		return string(utf16.Decode(words)), nil
	}
	sub, err := decode(int(binary.LittleEndian.Uint16(buf[8:])), int(binary.LittleEndian.Uint16(buf[10:])))
	if err != nil {
		return "", false, err
	}
	print, err := decode(int(binary.LittleEndian.Uint16(buf[12:])), int(binary.LittleEndian.Uint16(buf[14:])))
	if err != nil {
		return "", false, err
	}
	if sub == "" {
		sub = print
	}
	return strings.TrimPrefix(sub, `\??\`), true, nil
}

func sameRemoteLinkTarget(existing, want string) bool {
	return strings.EqualFold(filepath.Clean(strings.TrimPrefix(existing, `\??\`)), filepath.Clean(strings.TrimPrefix(want, `\??\`)))
}
