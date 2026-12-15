//go:build windows

package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// A generated artifact under a path longer than MAX_PATH must still open:
// the raw CreateFile call gets the extended-length prefix os.OpenFile adds.
func TestOpenGeneratedPathGrantAcceptsLongPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for len(dir) < 270 {
		dir = filepath.Join(dir, strings.Repeat("d", 40))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "artifact.md")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	file, err := openGeneratedPathGrant(path)
	if err != nil {
		t.Fatalf("open long generated path: %v", err)
	}
	defer file.Close()
	before, err := lstatGeneratedPath(path)
	if err != nil {
		t.Fatal(err)
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("long-path handle identity mismatch: %v", err)
	}
}

func TestExtendedLengthPathForms(t *testing.T) {
	t.Parallel()

	short := `C:\short\path.md`
	if got := extendedLengthPath(short); got != short {
		t.Fatalf("short path = %q", got)
	}
	long := `C:\` + strings.Repeat(`segment\`, 40) + `file.md`
	if got := extendedLengthPath(long); got != `\\?\`+long {
		t.Fatalf("long drive path = %q", got)
	}
	unc := `\\server\share\` + strings.Repeat(`segment\`, 40) + `file.md`
	if got := extendedLengthPath(unc); got != `\\?\UNC\server\share\`+strings.Repeat(`segment\`, 40)+`file.md` {
		t.Fatalf("long UNC path = %q", got)
	}
	extended := `\\?\` + long
	if got := extendedLengthPath(extended); got != extended {
		t.Fatalf("extended path = %q", got)
	}
}

// The whole grant/write path, identity probes included, must work for an
// artifact whose path needs the extended-length prefix.
func TestGeneratedPathGrantAndWriteOnLongPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for len(dir) < 270 {
		dir = filepath.Join(dir, strings.Repeat("g", 40))
	}
	dir = filepath.Join(dir, "review-paths")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "artifact.md")
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	created, err := file.Stat()
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	const key = "long-path-grant-key"
	if err := processGeneratedWrites.grant(key, []wsstate.GeneratedPath{{Kind: "review", Path: path, Created: created}}); err != nil {
		t.Fatalf("grant on a long path: %v", err)
	}
	if err := processGeneratedWrites.write(key, path, "long path content"); err != nil {
		t.Fatalf("write on a long path: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "long path content" {
		t.Fatalf("long path content = %q, %v", got, err)
	}
}

func TestPathWriteWindowsSlashVariants(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	key, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}

	generate := func(id int, stem string) string {
		t.Helper()
		resp := callToolOnce(t, s, id, "path.generate", map[string]any{
			"session_key": key, "kind": "report", "stems": []any{stem},
		})
		if toolIsError(t, resp) {
			t.Fatalf("path.generate: %s", resp)
		}
		return strings.TrimSpace(toolText(t, resp))
	}

	slashPath := filepath.ToSlash(generate(1, "forward"))
	if resp := callToolOnce(t, s, 2, "path.write", map[string]any{
		"session_key": key, "path": slashPath, "content": "forward slash write\n",
	}); toolIsError(t, resp) {
		t.Fatalf("path.write with forward slashes: %s", resp)
	}
	if got, err := os.ReadFile(slashPath); err != nil || string(got) != "forward slash write\n" {
		t.Fatalf("forward slash content = %q, %v", got, err)
	}

	mintedMixed := generate(3, "mixed")
	mixedPath := strings.Replace(filepath.ToSlash(mintedMixed), "/", `\`, 2)
	if resp := callToolOnce(t, s, 4, "path.write", map[string]any{
		"session_key": key, "path": mixedPath, "content": "mixed slash write\n",
	}); toolIsError(t, resp) {
		t.Fatalf("path.write with mixed slashes: %s", resp)
	}
	if got, err := os.ReadFile(mintedMixed); err != nil || string(got) != "mixed slash write\n" {
		t.Fatalf("mixed slash content = %q, %v", got, err)
	}

	// Traversal aliases using forward slashes must still be refused.
	traversalSource := generate(5, "traversal")
	traversalForward := filepath.ToSlash(filepath.Dir(traversalSource)) + "/../" + filepath.Base(filepath.Dir(traversalSource)) + "/" + filepath.Base(traversalSource)
	if resp := callToolOnce(t, s, 6, "path.write", map[string]any{
		"session_key": key, "path": traversalForward, "content": "must not land",
	}); !toolIsError(t, resp) || !strings.Contains(resp, "not generated for this session key") {
		t.Fatalf("forward-slash traversal refusal = %s", resp)
	}
}

func TestGeneratedPathFileIDWindows(t *testing.T) {
	if _, err := generatedPathFileID(nil, nil, nil); err == nil {
		t.Fatal("generatedPathFileID(nil, nil, nil) succeeded, want error")
	}

	path := filepath.Join(t.TempDir(), "artifact.md")
	if err := os.WriteFile(path, []byte("probe"), 0o644); err != nil {
		t.Fatal(err)
	}
	opened, err := openGeneratedPathGrant(path)
	if err != nil {
		t.Fatalf("openGeneratedPathGrant: %v", err)
	}
	defer opened.Close()

	want, err := wsstate.StatHandle(opened)
	if err != nil {
		t.Fatalf("wsstate.StatHandle: %v", err)
	}
	got, err := generatedPathFileID(opened, nil, nil)
	if err != nil {
		t.Fatalf("generatedPathFileID(opened, nil, nil): %v", err)
	}
	if got != want.ID || got.Index == 0 {
		t.Fatalf("generatedPathFileID = %+v, want %+v with non-zero Index", got, want.ID)
	}

	t.Run("zero serial nonzero index", func(t *testing.T) {
		wantID := wsstate.FileID{Volume: 0, Index: 7}
		gotID, err := validateWindowsGeneratedPathFileID(wantID)
		if err != nil || gotID != wantID {
			t.Fatalf("validateWindowsGeneratedPathFileID(%+v) = %+v, %v; want %+v, nil", wantID, gotID, err, wantID)
		}
	})

	t.Run("nonzero serial zero index", func(t *testing.T) {
		if gotID, err := validateWindowsGeneratedPathFileID(wsstate.FileID{Volume: 1, Index: 0}); err == nil {
			t.Fatalf("validateWindowsGeneratedPathFileID(Volume:1 Index:0) = %+v, nil; want error", gotID)
		}
	})
}
