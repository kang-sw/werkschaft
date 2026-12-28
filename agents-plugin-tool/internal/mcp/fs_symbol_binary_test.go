package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A path that names one binary file: code.symbols says so and never calls the
// answer complete.

func TestFSSymbolExplicitBinaryFile(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello() {}\n")
	mustWrite(t, fx.root, "pic.png", "\x89PNG\r\n\x00\x00Hello\n")
	mustWrite(t, fx.root, "data.dat", "Hello\n\x00\n")
	mustWrite(t, fx.root, "blob.BIN", "Hello\n")
	fsSymbolCommit(t, fx.root)
	mustWrite(t, fx.root, "new.dll", "MZ\x00Hello\n")

	mixed := []any{"def", "possible_call"}
	for _, file := range []string{"pic.png", "data.dat", "new.dll"} {
		for name, args := range map[string]map[string]any{
			"definitions": fsSymbolQ("Hello", "path", file),
			"usages":      fsSymbolQ("Hello", "path", file, "kind", "possible_call"),
			"mixed":       fsSymbolQ("Hello", "path", file, "kind", mixed),
			"outline":     {"path": file},
		} {
			out := fsSymbolCall(t, fx, args)
			if len(out.Rows) != 0 || !fsSymbolHasNote(out, fsSymbolNoteBinaryFile) {
				t.Errorf("%s, %s: rows %v notes %q", file, name, out.Rows, out.Notes)
			}
			fsSymbolWantComplete(t, file+", "+name, out, "")
		}
	}
	text, failed := fx.call("code.symbols", fsSymbolQ("Hello", "path", "pic.png"))
	if failed || !strings.Contains(text, fsSymbolNoteBinaryFile) {
		t.Errorf("direct text: %v\n%s", failed, text)
	}

	// Text under a binary extension is searched, and a directory is not
	// sniffed.
	for _, tc := range []struct {
		name     string
		args     map[string]any
		rows     int
		complete string
	}{
		{"text file", fsSymbolQ("Hello", "path", "blob.BIN"), 1, fsSymbolNoteCompleteDefs},
		{"text file, no match", fsSymbolQ("Absent", "path", "blob.BIN"), 0, fsSymbolNoteCompleteDefs},
		{"text file, no usage", fsSymbolQ("Absent", "path", "blob.BIN", "kind", "possible_call"), 0, fsSymbolNoteCompleteUsage},
		{"indexed file", fsSymbolQ("Hello", "path", "a.go"), 1, fsSymbolNoteCompleteDefs},
		{"directory", fsSymbolQ("Hello"), 1, fsSymbolNoteCompleteDefs},
	} {
		out := fsSymbolCall(t, fx, tc.args)
		if len(out.Rows) != tc.rows || fsSymbolHasNote(out, fsSymbolNoteBinaryFile) {
			t.Errorf("%s: rows %v notes %q", tc.name, out.Rows, out.Notes)
		}
		fsSymbolWantComplete(t, tc.name, out, tc.complete)
	}
}

// A file that cannot be read is not called binary, nor the answer complete.
func TestFSSymbolExplicitUnreadableFile(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "data.dat", "Hello\x00\n")
	fsSymbolCommit(t, fx.root)
	abs := filepath.Join(fx.root, "data.dat")
	if err := os.Chmod(abs, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(abs); err == nil {
		f.Close()
		t.Skip("file modes do not stop this user from reading")
	}
	for _, kind := range []any{"def", "possible_call"} {
		out := fsSymbolCall(t, fx, fsSymbolQ("Hello", "path", "data.dat", "kind", kind))
		if len(out.Rows) != 0 || fsSymbolHasNote(out, fsSymbolNoteBinaryFile) {
			t.Errorf("%v: rows %v notes %q", kind, out.Rows, out.Notes)
		}
		fsSymbolWantComplete(t, "unreadable", out, "")
	}
}

// A binary file the guard denies by its opened handle reads as missing: the
// sniff neither calls it binary nor changes the answer.
func TestFSSymbolBinarySniffHidesDeniedFile(t *testing.T) {
	// Not parallel: the credential deny set reads the process environment.
	fx := newFSFixture(t, "codex")
	mustWrite(t, fx.root, "a.txt", "Hello\n")
	fsSymbolCommit(t, fx.root)
	ssh := filepath.Join(os.Getenv("HOME"), ".ssh")
	mustWrite(t, ssh, "id_test", "Hello\x00private\n")
	plain := t.TempDir()
	mustWrite(t, plain, "plain.dat", "Hello\x00plain\n")
	alias := filepath.Join(fx.root, "alias.dat")
	for _, tc := range []struct {
		name, target string
		binary       bool
	}{
		{"ordinary link", filepath.Join(plain, "plain.dat"), true},
		{"credential link", filepath.Join(ssh, "id_test"), false},
	} {
		if err := os.Link(tc.target, alias); err != nil {
			t.Skipf("hard links unavailable: %v", err)
		}
		sc, err := fx.s.newFSSymbolScope(fx.root, alias, false, "", newFSProtection(nil))
		if err != nil {
			t.Fatal(err)
		}
		binary, withhold, err := fsSymbolSniffBinary(sc)
		if err != nil || binary != tc.binary || withhold != tc.binary {
			t.Errorf("%s: binary %v, withhold %v, err %v", tc.name, binary, withhold, err)
		}
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
	}
}
