//go:build darwin || linux

package wslock

import (
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Consult registrations only for unknown formats. A registration for a different
// payload must not turn the gate's ENOEXEC shell fallback into successful exec.
func anchorBinfmtMatches(dir, path string, payload io.ReaderAt) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	status, err := os.ReadFile(filepath.Join(dir, "status"))
	if err != nil || strings.TrimSpace(string(status)) != "enabled" {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Name() == "status" || entry.Name() == "register" || entry.IsDir() {
			continue
		}
		rule, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err == nil && anchorBinfmtRuleMatches(string(rule), path, payload) {
			return true
		}
	}
	return false
}

func anchorBinfmtRuleMatches(rule, path string, payload io.ReaderAt) bool {
	lines := strings.Split(strings.TrimSpace(rule), "\n")
	if len(lines) == 0 || lines[0] != "enabled" {
		return false
	}
	var extension, magicText, maskText string
	offset := int64(0)
	for _, line := range lines[1:] {
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "extension":
			extension = strings.TrimSpace(value)
		case "magic":
			magicText = strings.TrimSpace(value)
		case "mask":
			maskText = strings.TrimSpace(value)
		case "offset":
			var err error
			offset, err = strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil || offset < 0 {
				return false
			}
		}
	}
	if extension != "" {
		return filepath.Ext(path) == extension
	}
	magic, err := hex.DecodeString(magicText)
	// Linux limits magic/offset to its 256-byte binary header.
	if err != nil || len(magic) == 0 || offset > 256-int64(len(magic)) {
		return false
	}
	mask := []byte(nil)
	if maskText != "" {
		mask, err = hex.DecodeString(maskText)
		if err != nil || len(mask) != len(magic) {
			return false
		}
	}
	actual := make([]byte, len(magic))
	// The kernel zero-pads its binary header past EOF.
	if _, err := payload.ReadAt(actual, offset); err != nil && err != io.EOF {
		return false
	}
	for i, b := range actual {
		m := byte(0xff)
		if mask != nil {
			m = mask[i]
		}
		if b&m != magic[i]&m {
			return false
		}
	}
	return true
}
