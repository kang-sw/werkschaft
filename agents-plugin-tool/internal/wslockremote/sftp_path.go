package wslockremote

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

func checkSftpControlChars(p string) error {
	for _, r := range p {
		if unicode.IsControl(r) {
			return fmt.Errorf("sftp path contains a control character")
		}
	}
	return nil
}

// NormalizeSFTPRemotePath converts rooted Windows drive-letter paths (E:\foo\bar
// or E:/foo/bar) and already-prefixed Windows drive paths (/E:\foo\bar or
// /E:/foo/bar) to the /E:/foo/bar form expected by OpenSSH sftp-server.exe,
// leaving non-drive POSIX and relative paths untouched while rejecting empty
// paths and control characters.
func NormalizeSFTPRemotePath(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("sftp remote path must not be empty")
	}
	if err := checkSftpControlChars(p); err != nil {
		return "", err
	}
	if len(p) >= 3 && asciiLetter(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		return "/" + strings.ReplaceAll(p, `\`, `/`), nil
	}
	if len(p) >= 4 && p[0] == '/' && asciiLetter(p[1]) && p[2] == ':' && (p[3] == '\\' || p[3] == '/') {
		return strings.ReplaceAll(p, `\`, `/`), nil
	}
	return p, nil
}

// Batch input has its own tokenizer and local glob expansion. Quote all paths
// and escape glob metacharacters, backslashes and quotes; never embed a control character.
func sftpQuote(p string) (string, error) {
	if err := checkSftpControlChars(p); err != nil {
		return "", err
	}
	p = filepath.ToSlash(p)
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`).Replace(p) + `"`, nil
}

func sftpQuoteRemote(p string) (string, error) {
	norm, err := NormalizeSFTPRemotePath(p)
	if err != nil {
		return "", err
	}
	return sftpQuote(norm)
}

func sftpJoinRemote(stage, leaf string) (string, error) {
	norm, err := NormalizeSFTPRemotePath(stage)
	if err != nil {
		return "", err
	}
	if err := checkSftpControlChars(leaf); err != nil {
		return "", err
	}
	return path.Join(norm, leaf), nil
}
