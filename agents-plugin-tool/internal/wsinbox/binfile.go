package wsinbox

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const binFileOpenPrefix = `<file id="#`

var binAttachmentNamePattern = regexp.MustCompile(`^[0-9a-f]{16}-[1-9][0-9]?\.bin$`)

// BinFile describes a bodyless binary attachment tag in Entry.Parts.
// The tag alone does not establish that Path belongs to this session.
type BinFile struct {
	Num, Bytes int
	Name, Path string
}

// ValidBinaryAttachmentName reports whether name is a binary upload basename.
func ValidBinaryAttachmentName(name string) bool {
	return binAttachmentNamePattern.MatchString(name)
}

// BinAttachmentName accepts only a canonical absolute path directly inside
// attachDir. Never clean a supplied traversal into a valid attachment.
func BinAttachmentName(attachDir, path string) (string, bool) {
	name := filepath.Base(path)
	if !ValidBinaryAttachmentName(name) || !filepath.IsAbs(path) || path != filepath.Join(attachDir, name) {
		return "", false
	}
	return name, true
}

// BinFileBlock serializes a binary attachment using the same byte reserve
// as a text file, including the two-byte separator added by the caller.
func BinFileBlock(num int, name, path string, size int) (string, error) {
	if num < 1 || num > maxImageNum || size < 0 {
		return "", fmt.Errorf("%w: file number %d, size %d", ErrInvalid, num, size)
	}
	if !filepath.IsAbs(path) || !utf8.ValidString(path) || strings.ContainsAny(path, "\"<>\x00\r\n") {
		return "", fmt.Errorf("%w: file path %q", ErrInvalid, path)
	}
	var nameAttr string
	if clean := CleanTextFileName(name); clean != "" {
		nameAttr = ` name="` + clean + `"`
	}
	block := fmt.Sprintf(`<file id="#%d" bytes="%d"%s path="%s"/>`, num, size, nameAttr, path)
	if len(block) > textFileMaxBlockBytes {
		return "", fmt.Errorf("%w: file tag exceeds %d-byte reserve", ErrInvalid, TextFileBlockReserve)
	}
	return block, nil
}

// ParseBinFileAt returns the tag at text[0] and the byte count consumed.
// Parsing checks syntax only. Call BinAttachmentName before using the path.
func ParseBinFileAt(text string) (BinFile, int, bool) {
	text = text[:min(len(text), textFileMaxBlockBytes)]
	num, size, pos, ok := parseAttachmentHeader(text, binFileOpenPrefix)
	if !ok {
		return BinFile{}, 0, false
	}
	name, path, pos, ok := parseFileAttrs(text, pos)
	const closeTag = `"/>`
	if !ok || !strings.HasPrefix(text[pos:], closeTag) || !utf8.ValidString(path) {
		return BinFile{}, 0, false
	}
	return BinFile{Num: num, Bytes: size, Name: name, Path: path}, pos + len(closeTag), true
}
