package wsdashboard

import (
	"encoding/binary"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// The byte formats the file clipboard writers put on the host clipboard. They
// are plain functions of the path list, outside the per-OS build tags, so a
// test on any host pins their exact layout.

// dropFilesHeaderSize is the size of the Win32 DROPFILES header: pFiles
// (DWORD), pt (two LONGs), fNC (BOOL), and fWide (BOOL).
const dropFilesHeaderSize = 20

// buildDropFilesUTF16 is the payload of a CF_HDROP clipboard format for the
// absolute paths: a DROPFILES header with pFiles = 20 (the list follows the
// header at once), a zero point, fNC = 0, and fWide = 1, then each path in
// UTF-16LE with its own NUL terminator, then one more NUL ending the list.
// An empty path, or one holding a NUL (which would end the list early), is
// left out.
func buildDropFilesUTF16(paths []string) []byte {
	out := make([]byte, dropFilesHeaderSize, dropFilesHeaderSize+2)
	binary.LittleEndian.PutUint32(out[0:4], dropFilesHeaderSize) // pFiles
	binary.LittleEndian.PutUint32(out[16:20], 1)                 // fWide
	unit := make([]byte, 2)
	for _, p := range paths {
		if p == "" || strings.ContainsRune(p, 0) {
			continue
		}
		for _, u := range utf16.Encode([]rune(p)) {
			binary.LittleEndian.PutUint16(unit, u)
			out = append(out, unit...)
		}
		out = append(out, 0, 0)
	}
	return append(out, 0, 0)
}

// buildURIList is the text/uri-list body for the absolute paths: one
// percent-encoded file:// URI per line, each line ended by CRLF (RFC 2483).
// An empty path, or one holding a NUL, is left out.
func buildURIList(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		if p == "" || strings.ContainsRune(p, 0) {
			continue
		}
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(p)}
		b.WriteString(u.String())
		b.WriteString("\r\n")
	}
	return b.String()
}

// linuxClipboardTool picks the command that writes a text/uri-list body read
// from stdin to the clipboard: wl-copy first under a Wayland session
// (waylandDisplay set), else xclip first, and the other as the fallback. It
// answers a clear error when neither is installed. lookPath is exec.LookPath.
func linuxClipboardTool(waylandDisplay string, lookPath func(string) (string, error)) ([]string, error) {
	wl := []string{"wl-copy", "--type", "text/uri-list"}
	xc := []string{"xclip", "-selection", "clipboard", "-t", "text/uri-list", "-i"}
	order := [][]string{xc, wl}
	if waylandDisplay != "" {
		order = [][]string{wl, xc}
	}
	for _, argv := range order {
		if path, err := lookPath(argv[0]); err == nil {
			return append([]string{path}, argv[1:]...), nil
		}
	}
	return nil, errors.New("no clipboard tool found: install wl-clipboard (wl-copy) or xclip")
}
