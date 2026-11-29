package wsdashboard

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestFSMoveStartupAncestorKinds: a move is refused when the moved entry's
// new name lies above a startup location and the entry is a folder or a link
// to one (a link is moved as itself, yet puts the folder's content under the
// new name); a regular file, a link to a file, and a folder above none move.
func TestFSMoveStartupAncestorKinds(t *testing.T) {
	home := filepath.Join(wstestutil.CanonicalTempDir(t), "home")
	sandboxHome(t, home)
	writeFile(t, filepath.Join(home, "stage", ".config", "autostart", "x.desktop"), "DESKTOP")
	writeFile(t, filepath.Join(home, "file", ".config"), "plain file")
	writeFile(t, filepath.Join(home, "target.txt"), "T")
	writeFile(t, filepath.Join(home, "plain", "keep.txt"), "K")
	for _, d := range []string{"dirlink", "filelink"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(home, "stage", ".config"), filepath.Join(home, "dirlink", ".config")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	if err := os.Symlink(filepath.Join(home, "target.txt"), filepath.Join(home, "filelink", ".config")); err != nil {
		t.Fatal(err)
	}
	w := newWriteRig(t)
	for name, c := range map[string]struct {
		path string
		want int
	}{
		"a real folder above a startup location": {"stage/.config", http.StatusBadRequest},
		"a link to a folder, named for one":      {"dirlink/.config", http.StatusBadRequest},
		"a regular file with that name":          {"file/.config", http.StatusOK},
		"a link to a file with that name":        {"filelink/.config", http.StatusOK},
		"a folder above no startup location":     {"plain", http.StatusOK},
	} {
		dest := ""
		if c.path == "plain" {
			dest = "stage" // a move onto its own folder is no move
		}
		if r := w.post("move", writeBody(home, dest, c.path)); r.Code != c.want {
			t.Errorf("move %s = %d %q, want %d", name, r.Code, strings.TrimSpace(r.Body.String()), c.want)
		}
		_, err := os.Lstat(filepath.Join(home, filepath.FromSlash(c.path)))
		if moved := err != nil; moved != (c.want == http.StatusOK) {
			t.Errorf("move %s: source moved = %v", name, moved)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, ".config", "autostart")); err == nil {
		t.Error("a refused move put a folder above a startup location in home")
	}
}

// TestFSUploadRollbackKeepsForeignFiles: a failed upload removes only the
// folders and files it created; a file another writer put inside a folder it
// made stays, with the folder holding it.
func TestFSUploadRollbackKeepsForeignFiles(t *testing.T) {
	dest := wstestutil.CanonicalTempDir(t)
	u := &uploader{dest: dest, tops: map[string]string{}}
	ctx := context.Background()
	if err := u.file(ctx, []string{"top", "sub", "a.txt"}, 1, strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	if err := u.file(ctx, []string{"top", "b.txt"}, 1, strings.NewReader("b")); err != nil {
		t.Fatal(err)
	}
	if err := u.file(ctx, []string{"solo.txt"}, 1, strings.NewReader("s")); err != nil {
		t.Fatal(err)
	}
	if _, err := u.folder([]string{"empty", "deep"}); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dest, "top", "sub", "foreign.txt")
	writeFile(t, foreign, "FOREIGN")
	u.rollback()
	if raw, err := os.ReadFile(foreign); err != nil || string(raw) != "FOREIGN" {
		t.Fatalf("foreign file after rollback = %q %v", raw, err)
	}
	for _, gone := range []string{"top/sub/a.txt", "top/b.txt", "solo.txt", "empty"} {
		if _, err := os.Lstat(filepath.Join(dest, filepath.FromSlash(gone))); err == nil {
			t.Errorf("%s survived the rollback", gone)
		}
	}

	// Without a foreign file, nothing of the upload is left.
	clean := wstestutil.CanonicalTempDir(t)
	u = &uploader{dest: clean, tops: map[string]string{}}
	if err := u.file(ctx, []string{"top", "sub", "a.txt"}, 1, strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	u.rollback()
	if got := tree(t, clean); len(got) != 0 {
		t.Errorf("rollback left %q", got)
	}
}
