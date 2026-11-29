package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// writeRig is one session's explorer writes against the page fixture, as a
// browser on this machine sends them.
type writeRig struct {
	t              *testing.T
	f              *pageFixture
	local, lanHost string
	outside        string
	symlinks       bool
	realProject    string
	token          string
}

func newWriteRig(t *testing.T) *writeRig {
	t.Helper()
	f := startPageFixture(t, lanMode)
	port := strconv.Itoa(f.d.Endpoint().Port)
	outside, symlinks := escapeTree(t, f)
	real, err := filepath.EvalSymlinks(f.project)
	if err != nil {
		t.Fatal(err)
	}
	return &writeRig{t: t, f: f, local: "127.0.0.1:" + port, lanHost: "192.168.7.20:" + port, outside: outside, symlinks: symlinks, realProject: real, token: readLANToken(t, f.dir)}
}

func writeBody(root, dest string, paths ...string) string {
	raw, _ := json.Marshal(fsWriteRequest{Paths: paths, Dest: dest, Root: root})
	return string(raw)
}

// post sends a copy or move ("copy" / "move") from this machine.
func (w *writeRig) post(op, body string) *httptest.ResponseRecorder {
	return dragRequestAs(w.f.d, "livesession/fs/"+op, "127.0.0.1:50000", w.local, "http://"+w.local, "", "", body)
}

func (w *writeRig) ok(op, body string) fsWriteResult {
	w.t.Helper()
	r := w.post(op, body)
	var res fsWriteResult
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &res) != nil {
		w.t.Fatalf("%s %s = %d %q, want 200", op, body, r.Code, r.Body.String())
	}
	assertNoCORS(w.t, r.Header())
	return res
}

func (w *writeRig) path(rel string) string {
	return filepath.Join(w.f.project, filepath.FromSlash(rel))
}

func (w *writeRig) read(rel string) string {
	w.t.Helper()
	raw, err := os.ReadFile(w.path(rel))
	if err != nil {
		w.t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

func (w *writeRig) exists(rel string) bool {
	_, err := os.Lstat(w.path(rel))
	return err == nil
}

// tree is every path below dir, "/"-separated and sorted, for a before and
// after comparison.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != dir {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// TestFSWriteHelpers pins the name rules every write keeps: a ".git" element
// in any spelling Windows resolves to it, the " (n)" suffix, and the atomic
// claim of a free name that never overwrites.
func TestFSWriteHelpers(t *testing.T) {
	for p, want := range map[string]bool{
		".git": true, "a/.git/config": true, `a\.GIT\x`: true, ".Git": true, "x/.git.": true, ".git ": true,
		".git::$INDEX_ALLOCATION": true, `a\.git:stream`: true, "a/.git../b": true,
		".gitignore": false, ".github/x": false, "git": false, "a.git": false, "": false, "x/.gitkeep": false,
	} {
		if got := gitSegment(p); got != want {
			t.Errorf("gitSegment(%q) = %v, want %v", p, got, want)
		}
	}
	for _, c := range []struct {
		name string
		n    int
		dir  bool
		want string
	}{
		{"a.txt", 0, false, "a.txt"}, {"a.txt", 1, false, "a (1).txt"}, {"a", 2, false, "a (2)"},
		{".env", 1, false, ".env (1)"}, {"dir.v2", 1, true, "dir.v2 (1)"}, {"x.tar.gz", 3, false, "x.tar (3).gz"},
	} {
		if got := suffixedName(c.name, c.n, c.dir); got != c.want {
			t.Errorf("suffixedName(%q, %d, %v) = %q, want %q", c.name, c.n, c.dir, got, c.want)
		}
	}

	dir := wstestutil.CanonicalTempDir(t)
	writeFile(t, filepath.Join(dir, "a.txt"), "ORIGINAL")
	writeFile(t, filepath.Join(dir, "a (1).txt"), "FIRST")
	f, p, err := createUnique(dir, "a.txt", 0o644)
	if err != nil || filepath.Base(p) != "a (2).txt" {
		t.Fatalf("createUnique = %q %v, want a (2).txt", p, err)
	}
	f.Close()
	if raw, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(raw) != "ORIGINAL" {
		t.Errorf("a.txt = %q: overwritten", raw)
	}
	os.Mkdir(filepath.Join(dir, "d"), 0o755)
	if p, err := mkdirUnique(dir, "d", 0o755); err != nil || filepath.Base(p) != "d (1)" {
		t.Errorf("mkdirUnique = %q %v, want d (1)", p, err)
	}
	// A file named like the folder takes a folder's suffix too.
	if p, err := mkdirUnique(dir, "a.txt", 0o755); err != nil || filepath.Base(p) != "a.txt (1)" {
		t.Errorf("mkdirUnique over a file = %q %v, want a.txt (1)", p, err)
	}
	// Both renames refuse an existing target and leave both files whole.
	writeFile(t, filepath.Join(dir, "from.txt"), "FROM")
	for name, rename := range map[string]func(string, string) error{"renameNoReplace": renameNoReplace, "renameChecked": renameChecked} {
		if err := rename(filepath.Join(dir, "from.txt"), filepath.Join(dir, "a.txt")); !errors.Is(err, fs.ErrExist) {
			t.Errorf("%s onto a taken name = %v, want fs.ErrExist", name, err)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(raw) != "ORIGINAL" {
		t.Errorf("a.txt = %q after a refused rename", raw)
	}
	if err := renameNoReplace(filepath.Join(dir, "from.txt"), filepath.Join(dir, "to.txt")); err != nil {
		t.Errorf("renameNoReplace to a free name = %v", err)
	}
	for i := 3; i < fsWriteNameTries+2; i++ {
		os.WriteFile(filepath.Join(dir, suffixedName("full.txt", i-2, false)), nil, 0o644)
	}
	os.WriteFile(filepath.Join(dir, "full.txt"), nil, 0o644)
	if _, _, err := createUnique(dir, "full.txt", 0o644); !errors.Is(err, errWriteNoName) {
		t.Errorf("createUnique with every name taken = %v, want errWriteNoName", err)
	}
}

// TestFSCopyRoute pins fs/copy: a file and a folder tree copied into a folder
// under their names or " (n)" names, nested collisions included, the source
// left as it was, a folder never copied into itself, links below a copied
// folder skipped, and every refused path refusing the whole request.
func TestFSCopyRoute(t *testing.T) {
	w := newWriteRig(t)
	res := w.ok("copy", writeBody("", "docs", "notes.txt"))
	if res.Done != 1 || res.Renamed != 0 || !reflect.DeepEqual(res.Names, []string{"notes.txt"}) || w.read("docs/notes.txt") != "TEXT-INSIDE" {
		t.Errorf("copy = %+v, want notes.txt in docs", res)
	}
	res = w.ok("copy", writeBody("", "docs", "notes.txt"))
	if res.Done != 1 || res.Renamed != 1 || res.Names[0] != "notes (1).txt" || w.read("docs/notes (1).txt") != "TEXT-INSIDE" {
		t.Errorf("second copy = %+v, want notes (1).txt", res)
	}
	if w.read("notes.txt") != "TEXT-INSIDE" || w.read("docs/notes.txt") != "TEXT-INSIDE" {
		t.Error("a copy changed its source or the taken name")
	}
	// A folder copied beside itself: "docs (1)", the whole tree, as planned
	// before the copy began.
	res = w.ok("copy", writeBody("", ".", "docs"))
	if res.Names[0] != "docs (1)" || w.read("docs (1)/deep/c.go") != "package c // GO-INSIDE" || w.read("docs (1)/page.html") != "<h1>HTML-INSIDE</h1>" {
		t.Errorf("folder copy = %+v", res)
	}
	if got, want := tree(t, w.path("docs (1)")), tree(t, w.path("docs")); !reflect.DeepEqual(got, want) {
		t.Errorf("copied tree = %q, want %q", got, want)
	}
	// A nested collision: deep into a folder that already holds a deep.
	res = w.ok("copy", writeBody("", "docs (1)", "docs/deep"))
	if res.Names[0] != "deep (1)" || w.read("docs (1)/deep (1)/c.go") != "package c // GO-INSIDE" {
		t.Errorf("nested copy = %+v", res)
	}
	// Two sources of one name in one request.
	writeFile(t, w.path("other/notes.txt"), "OTHER")
	res = w.ok("copy", writeBody("", "other", "notes.txt", "docs/notes.txt"))
	if !reflect.DeepEqual(res.Names, []string{"notes (1).txt", "notes (2).txt"}) || w.read("other/notes.txt") != "OTHER" {
		t.Errorf("same-name copy = %+v", res)
	}

	for name, body := range map[string]string{
		"into itself":       writeBody("", "docs", "docs"),
		"below itself":      writeBody("", "docs/deep", "docs"),
		"missing":           writeBody("", "docs", "missing.txt"),
		"traversal":         writeBody("", "docs", "../x"),
		"root itself":       writeBody("", "docs", "."),
		"empty path":        writeBody("", "docs", ""),
		"dest a file":       writeBody("", "notes.txt", "shot.png"),
		"dest missing":      writeBody("", "nowhere", "shot.png"),
		"dest outside":      writeBody("", "../", "shot.png"),
		"dest absolute out": writeBody("", w.outside, "shot.png"),
		"absolute out":      writeBody("", "docs", filepath.Join(w.outside, "secret.txt")),
		"one bad of many":   writeBody("", "docs", "shot.png", "missing.txt"),
		"no paths":          writeBody("", "docs"),
		"malformed":         `{`,
		"relative root":     writeBody("not/absolute", "", "x"),
	} {
		before := tree(t, w.f.project)
		if r := w.post("copy", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s: copy = %d %q, want 400", name, r.Code, r.Body.String())
		}
		if got := tree(t, w.f.project); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: a refused copy wrote %q", name, got)
		}
	}
	if !w.symlinks {
		return
	}
	for name, body := range map[string]string{
		"symlink file out":   writeBody("", "docs", "escape.txt"),
		"symlink folder out": writeBody("", "docs", "outlink"),
		"through symlink":    writeBody("", "docs", "outlink/secret.txt"),
		"dest symlink out":   writeBody("", "outlink", "shot.png"),
		"dest through link":  writeBody("", "outlink/sub", "shot.png"),
	} {
		if r := w.post("copy", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s: copy = %d, want 400", name, r.Code)
		}
	}
	if got := tree(t, w.outside); !reflect.DeepEqual(got, []string{"secret.png", "secret.txt", "sub", "sub/page.html"}) {
		t.Errorf("outside the root = %q: written", got)
	}
	// A link inside the root copies its target's bytes under its own name.
	if res := w.ok("copy", writeBody("", "other", "alias.txt")); res.Names[0] != "alias.txt" || w.read("other/alias.txt") != "TEXT-INSIDE" {
		t.Errorf("inside link copy = %+v", res)
	}
	if info, err := os.Lstat(w.path("other/alias.txt")); err != nil || info.Mode()&fs.ModeSymlink != 0 {
		t.Error("the copy of a link is a link")
	}
	// Links below a copied folder are skipped, never followed out.
	writeFile(t, w.path("linked/inner.txt"), "INNER")
	os.Symlink(w.outside, w.path("linked/out"))
	os.Symlink(filepath.Join(w.outside, "secret.txt"), w.path("linked/secret.txt"))
	res = w.ok("copy", writeBody("", "other", "linked"))
	if res.Skipped != 2 || !reflect.DeepEqual(tree(t, w.path("other/linked")), []string{"inner.txt"}) {
		t.Errorf("copy of a folder with links = %+v, tree %q", res, tree(t, w.path("other/linked")))
	}
	// A dest named through a link that stays inside: still not into itself.
	os.Symlink(w.path("docs/deep"), w.path("deeplink"))
	if r := w.post("copy", writeBody("", "deeplink", "docs")); r.Code != http.StatusBadRequest {
		t.Errorf("copy into itself through a link = %d, want 400", r.Code)
	}
}

// TestFSWriteRefusesGit pins the .git rule on both ends: a source or a
// destination with a .git element, in any case, named or reached through a
// link, a copied folder holding a .git, and a moved folder with its own.
func TestFSWriteRefusesGit(t *testing.T) {
	w := newWriteRig(t)
	writeFile(t, w.path(".git/config"), "[core]")
	writeFile(t, w.path("repo/.git/HEAD"), "ref: refs/heads/main")
	writeFile(t, w.path("repo/main.go"), "package main")
	writeFile(t, w.path("deeper/repo/.GIT/HEAD"), "ref")
	cases := map[string][2]string{
		"source .git":           {"copy", writeBody("", "docs", ".git")},
		"source in .git":        {"copy", writeBody("", "docs", ".git/config")},
		"source .GIT":           {"copy", writeBody("", "docs", ".GIT/config")},
		"source .git.":          {"copy", writeBody("", "docs", ".git./config")},
		"dest .git":             {"copy", writeBody("", ".git", "notes.txt")},
		"dest .GIT":             {"copy", writeBody("", ".GIT", "notes.txt")},
		"dest below .git":       {"copy", writeBody("", "repo/.git", "notes.txt")},
		"copy a repo":           {"copy", writeBody("", "docs", "repo")},
		"copy a repo deep":      {"copy", writeBody("", "docs", "deeper")},
		"move a repo":           {"move", writeBody("", "docs", "repo")},
		"move .git":             {"move", writeBody("", "docs", "repo/.git")},
		"move into .git":        {"move", writeBody("", ".git", "notes.txt")},
		"move into .Git folder": {"move", writeBody("", "repo/.Git", "notes.txt")},
	}
	if w.symlinks {
		os.Symlink(w.path(".git"), w.path("gitlink"))
		cases["source link to .git"] = [2]string{"copy", writeBody("", "docs", "gitlink")}
		cases["dest link to .git"] = [2]string{"copy", writeBody("", "gitlink", "notes.txt")}
	}
	for name, c := range cases {
		before := tree(t, w.f.project)
		if r := w.post(c[0], c[1]); r.Code != http.StatusBadRequest {
			t.Errorf("%s: %s = %d %q, want 400", name, c[0], r.Code, r.Body.String())
		}
		if got := tree(t, w.f.project); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: a refused write changed the tree", name)
		}
	}
	// The repo's other files still copy one by one.
	if res := w.ok("copy", writeBody("", "docs", "repo/main.go")); res.Done != 1 {
		t.Errorf("copy repo/main.go = %+v", res)
	}
}

// TestFSMoveRoute pins fs/move: a rename into the folder under its name or a
// " (n)" name, never over an entry, a move into the folder it is in left
// alone, a folder never moved into itself by any spelling, and a link moved
// as itself.
func TestFSMoveRoute(t *testing.T) {
	w := newWriteRig(t)
	res := w.ok("move", writeBody("", "docs", "notes.txt"))
	if res.Done != 1 || w.exists("notes.txt") || w.read("docs/notes.txt") != "TEXT-INSIDE" {
		t.Errorf("move = %+v, want notes.txt in docs only", res)
	}
	// Back beside a new notes.txt: the moved one takes notes (1).txt.
	writeFile(t, w.path("notes.txt"), "NEW")
	res = w.ok("move", writeBody("", "", "docs/notes.txt"))
	if res.Renamed != 1 || res.Names[0] != "notes (1).txt" || w.read("notes.txt") != "NEW" || w.read("notes (1).txt") != "TEXT-INSIDE" || w.exists("docs/notes.txt") {
		t.Errorf("move onto a taken name = %+v", res)
	}
	// Into the folder it already is in: nothing happens.
	res = w.ok("move", writeBody("", ".", "shot.png"))
	if res.Done != 0 || res.Unchanged != 1 || w.read("shot.png") != "PNG-INSIDE" {
		t.Errorf("move in place = %+v", res)
	}
	// A folder with its tree.
	writeFile(t, w.path("box/keep.txt"), "KEEP")
	res = w.ok("move", writeBody("", "docs/deep", "box"))
	if res.Done != 1 || w.exists("box") || w.read("docs/deep/box/keep.txt") != "KEEP" {
		t.Errorf("folder move = %+v", res)
	}
	for name, body := range map[string]string{
		"into itself":     writeBody("", "docs", "docs"),
		"below itself":    writeBody("", "docs/deep/box", "docs"),
		"one bad of many": writeBody("", "docs/deep", "shot.png", "docs"),
		"missing":         writeBody("", "docs", "missing.txt"),
		"absolute out":    writeBody("", "docs", filepath.Join(w.outside, "secret.txt")),
		"root":            writeBody("", "docs", "."),
	} {
		before := tree(t, w.f.project)
		if r := w.post("move", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s: move = %d %q, want 400", name, r.Code, r.Body.String())
		}
		if got := tree(t, w.f.project); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: a refused move changed the tree", name)
		}
	}
	if !w.symlinks {
		return
	}
	// A link spelling of a folder below the moved one: refused by identity.
	os.Symlink(w.path("docs/deep"), w.path("deeplink"))
	if r := w.post("move", writeBody("", "deeplink", "docs")); r.Code != http.StatusBadRequest || !w.exists("docs/deep/c.go") {
		t.Errorf("move into itself through a link = %d, want 400", r.Code)
	}
	// A link moves as itself; its target stays.
	res = w.ok("move", writeBody("", "docs", "alias.txt"))
	if info, err := os.Lstat(w.path("docs/alias.txt")); res.Done != 1 || err != nil || info.Mode()&fs.ModeSymlink == 0 || w.exists("alias.txt") || !w.exists("notes.txt") {
		t.Errorf("link move = %+v", res)
	}
	// A link to a folder may go below that folder: the link moves, not it.
	os.Symlink(w.path("docs/deep"), w.path("deep2"))
	if res := w.ok("move", writeBody("", "docs/deep", "deep2")); res.Done != 1 || !w.exists("docs/deep/deep2") {
		t.Errorf("folder link into its target = %+v", res)
	}
	// An outside source is never moved, through any link.
	for _, p := range []string{"escape.txt", "outlink", "outlink/secret.txt"} {
		if r := w.post("move", writeBody("", "docs", p)); r.Code != http.StatusBadRequest {
			t.Errorf("move %s = %d, want 400", p, r.Code)
		}
	}
	if got := tree(t, w.outside); !reflect.DeepEqual(got, []string{"secret.png", "secret.txt", "sub", "sub/page.html"}) {
		t.Errorf("outside the root = %q after moves", got)
	}
}

// TestFSWriteRefusesSensitivePaths pins the denylist on the write routes: a
// local browser that names home as its root still neither reads ~/.ssh for a
// copy nor writes into it.
func TestFSWriteRefusesSensitivePaths(t *testing.T) {
	home := filepath.Join(wstestutil.CanonicalTempDir(t), "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"GH_CONFIG_DIR", "XDG_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "APPDATA"} {
		t.Setenv(key, "")
	}
	writeFile(t, filepath.Join(home, ".ssh", "id_rsa"), "PRIVATE-KEY")
	writeFile(t, filepath.Join(home, "plain.txt"), "PLAIN")
	writeFile(t, filepath.Join(home, "box", "x.txt"), "X")
	w := newWriteRig(t)
	if r := w.post("copy", writeBody(home, "box", "plain.txt")); r.Code != http.StatusOK {
		t.Fatalf("plain copy under home = %d %q", r.Code, r.Body.String())
	}
	for name, c := range map[string][2]string{
		"copy the key":     {"copy", writeBody(home, "box", ".ssh/id_rsa")},
		"copy .ssh":        {"copy", writeBody(home, "box", ".ssh")},
		"copy into .ssh":   {"copy", writeBody(home, ".ssh", "plain.txt")},
		"move into .ssh":   {"move", writeBody(home, ".ssh", "plain.txt")},
		"move the key out": {"move", writeBody(home, "box", ".ssh/id_rsa")},
	} {
		if r := w.post(c[0], c[1]); r.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, r.Code)
		}
	}
	if got := tree(t, filepath.Join(home, ".ssh")); !reflect.DeepEqual(got, []string{"id_rsa"}) {
		t.Errorf(".ssh = %q", got)
	}
}

// uploadFile is one file of an upload: its manifest path and size, and the
// bytes its part carries.
type uploadFile struct {
	path string
	size int64
	body string
}

func uploadBody(t *testing.T, files []uploadFile, dirs []string) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	m := map[string]any{"files": []map[string]any{}, "dirs": dirs}
	for _, f := range files {
		m["files"] = append(m["files"].([]map[string]any), map[string]any{"path": f.path, "size": f.size})
	}
	raw, _ := json.Marshal(m)
	mw.WriteField("manifest", string(raw))
	for _, f := range files {
		p, _ := mw.CreateFormFile("file", "blob")
		io.WriteString(p, f.body)
	}
	mw.Close()
	return mw.FormDataContentType(), &buf
}

func (w *writeRig) upload(query string, files []uploadFile, dirs []string) *httptest.ResponseRecorder {
	ct, body := uploadBody(w.t, files, dirs)
	req := httptest.NewRequest(http.MethodPost, "/s/livesession/fs/upload?"+query, body)
	req.RemoteAddr, req.Host = "127.0.0.1:50000", w.local
	req.Header.Set("Origin", "http://"+w.local)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	localhostTestHandler(nil, w.f.d).ServeHTTP(rec, req)
	return rec
}

// TestFSUploadRoute pins fs/upload: files and folders from outside the root
// created in dest from their bytes, top-level names claimed with " (n)", the
// whole manifest checked first, and a body that breaks part way leaving
// nothing behind.
func TestFSUploadRoute(t *testing.T) {
	w := newWriteRig(t)
	files := []uploadFile{{"pics/a.png", 3, "PNG"}, {"pics/deep/b.txt", 2, "BB"}, {"top.txt", 4, "TOPS"}}
	r := w.upload("dest=docs", files, []string{"pics/empty"})
	var res fsWriteResult
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &res) != nil || res.Done != 2 || res.Renamed != 0 {
		t.Fatalf("upload = %d %q", r.Code, r.Body.String())
	}
	if w.read("docs/pics/a.png") != "PNG" || w.read("docs/pics/deep/b.txt") != "BB" || w.read("docs/top.txt") != "TOPS" || !w.exists("docs/pics/empty") {
		t.Errorf("uploaded tree = %q", tree(t, w.path("docs")))
	}
	r = w.upload("dest=docs", files, nil)
	res = fsWriteResult{}
	json.Unmarshal(r.Body.Bytes(), &res)
	if r.Code != http.StatusOK || res.Renamed != 2 || !reflect.DeepEqual(res.Names, []string{"pics (1)", "top (1).txt"}) || w.read("docs/top.txt") != "TOPS" {
		t.Errorf("second upload = %d %+v", r.Code, res)
	}
	if w.read("docs/pics (1)/deep/b.txt") != "BB" {
		t.Error("the second upload's tree is not under its own folder")
	}
	// The project root by default.
	if r := w.upload("", []uploadFile{{"root.txt", 1, "R"}}, nil); r.Code != http.StatusOK || w.read("root.txt") != "R" {
		t.Errorf("upload to the root = %d", r.Code)
	}

	refused := map[string]struct {
		query string
		files []uploadFile
		dirs  []string
		want  int
	}{
		"traversal":       {"dest=docs", []uploadFile{{"../x.txt", 1, "x"}}, nil, 400},
		"inner traversal": {"dest=docs", []uploadFile{{"a/../../x.txt", 1, "x"}}, nil, 400},
		"absolute":        {"dest=docs", []uploadFile{{"/etc/x", 1, "x"}}, nil, 400},
		"backslash":       {"dest=docs", []uploadFile{{`a\b.txt`, 1, "x"}}, nil, 400},
		"colon":           {"dest=docs", []uploadFile{{"a:b.txt", 1, "x"}}, nil, 400},
		"trailing dot":    {"dest=docs", []uploadFile{{"x.", 1, "x"}}, nil, 400},
		"control":         {"dest=docs", []uploadFile{{"a\x01.txt", 1, "x"}}, nil, 400},
		"empty name":      {"dest=docs", []uploadFile{{"a//b", 1, "x"}}, nil, 400},
		".git file":       {"dest=docs", []uploadFile{{"r/.git/config", 1, "x"}}, nil, 400},
		".GIT dir":        {"dest=docs", nil, []string{"r/.GIT"}, 400},
		".git. dir":       {"dest=docs", nil, []string{".git."}, 400},
		"dest .git":       {"dest=.git", []uploadFile{{"x.txt", 1, "x"}}, nil, 400},
		"dest outside":    {"dest=..", []uploadFile{{"x.txt", 1, "x"}}, nil, 400},
		"dest a file":     {"dest=notes.txt", []uploadFile{{"x.txt", 1, "x"}}, nil, 400},
		"nothing":         {"dest=docs", nil, nil, 400},
		"short part":      {"dest=docs", []uploadFile{{"ok/a.txt", 1, "a"}, {"ok/b.txt", 5, "bbb"}}, []string{"made"}, 400},
		"long part":       {"dest=docs", []uploadFile{{"long.txt", 2, "LONGER"}}, nil, 400},
		"negative size":   {"dest=docs", []uploadFile{{"neg.txt", -1, ""}}, nil, 400},
		"too many bytes":  {"dest=docs", []uploadFile{{"big.bin", fsUploadMaxBytes + 1, ""}}, nil, 413},
	}
	if runtime.GOOS == "windows" {
		refused["reserved"] = struct {
			query string
			files []uploadFile
			dirs  []string
			want  int
		}{"dest=docs", []uploadFile{{"NUL.txt", 1, "x"}}, nil, 400}
	}
	many := make([]uploadFile, fsUploadMaxFiles+1)
	for i := range many {
		many[i] = uploadFile{"f" + strconv.Itoa(i), 0, ""}
	}
	refused["too many files"] = struct {
		query string
		files []uploadFile
		dirs  []string
		want  int
	}{"dest=docs", many, nil, 413}
	for name, c := range refused {
		before := tree(t, w.f.project)
		if r := w.upload(c.query, c.files, c.dirs); r.Code != c.want {
			t.Errorf("%s: upload = %d %q, want %d", name, r.Code, strings.TrimSpace(r.Body.String()), c.want)
		}
		if got := tree(t, w.f.project); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: a refused upload left %q", name, got)
		}
	}
	// A manifest naming more files than the body carries: rolled back.
	ct, body := uploadBody(t, []uploadFile{{"one.txt", 1, "1"}}, nil)
	raw := strings.Replace(body.String(), `"files":[{"path":"one.txt","size":1}]`, `"files":[{"path":"one.txt","size":1},{"path":"two.txt","size":1}]`, 1)
	req := httptest.NewRequest(http.MethodPost, "/s/livesession/fs/upload?dest=docs", strings.NewReader(raw))
	req.RemoteAddr, req.Host = "127.0.0.1:50000", w.local
	req.Header.Set("Origin", "http://"+w.local)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	localhostTestHandler(nil, w.f.d).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || w.exists("docs/one.txt") {
		t.Errorf("missing part = %d, one.txt left: %v", rec.Code, w.exists("docs/one.txt"))
	}
	// A declared body past the bound is refused before it is read.
	req = httptest.NewRequest(http.MethodPost, "/s/livesession/fs/upload?dest=docs", strings.NewReader(""))
	req.RemoteAddr, req.Host = "127.0.0.1:50000", w.local
	req.Header.Set("Origin", "http://"+w.local)
	req.ContentLength = fsUploadBodyLimit + 1
	rec = httptest.NewRecorder()
	localhostTestHandler(nil, w.f.d).ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body = %d, want 413", rec.Code)
	}
	if w.symlinks {
		if r := w.upload("dest=outlink", []uploadFile{{"x.txt", 1, "x"}}, nil); r.Code != http.StatusBadRequest {
			t.Errorf("upload through a link out = %d, want 400", r.Code)
		}
		if got := tree(t, w.outside); !reflect.DeepEqual(got, []string{"secret.png", "secret.txt", "sub", "sub/page.html"}) {
			t.Errorf("outside the root = %q after uploads", got)
		}
	}
}

// TestFSWriteRouteGates pins the write routes' gate: a browser on this
// machine only (a LAN token holder, even with the endpoint bearer, gets
// 404), the daemon's own Origin and no cross-site fetch (403), POST only,
// and a served session, never the host anchor (404). No refused request
// writes anything.
func TestFSWriteRouteGates(t *testing.T) {
	w := newWriteRig(t)
	const peer, lanPeer = "127.0.0.1:50000", "192.168.7.30:50000"
	bearer := w.f.d.endpoint.Token
	for _, op := range []string{"copy", "move", "upload"} {
		body, ct := writeBody("", "docs", "notes.txt"), "application/json"
		if op == "upload" {
			var buf *bytes.Buffer
			ct, buf = uploadBody(t, []uploadFile{{"up.txt", 1, "u"}}, nil)
			body = buf.String()
		}
		gates := []struct {
			name, sess, method, peer, host, origin, cookie, bearer, site string
			want                                                         int
		}{
			{"LAN token holder", "livesession", http.MethodPost, lanPeer, w.lanHost, "http://" + w.lanHost, w.token, "", "", 404},
			{"LAN with bearer", "livesession", http.MethodPost, lanPeer, w.lanHost, "http://" + w.lanHost, w.token, bearer, "", 404},
			{"no Origin", "livesession", http.MethodPost, peer, w.local, "", "", "", "", 403},
			{"foreign Origin", "livesession", http.MethodPost, peer, w.local, "http://evil.example", "", "", "", 403},
			{"cross-site fetch", "livesession", http.MethodPost, peer, w.local, "http://" + w.local, "", "", "cross-site", 403},
			{"GET", "livesession", http.MethodGet, peer, w.local, "http://" + w.local, "", "", "", 405},
			{"unknown session", "nosuchsession", http.MethodPost, peer, w.local, "http://" + w.local, "", "", "", 404},
			{"host anchor", LocalBrowseAnchor, http.MethodPost, peer, w.local, "http://" + w.local, "", "", "", 404},
		}
		for _, g := range gates {
			before := tree(t, w.f.project)
			q := ""
			if op == "upload" {
				q = "?dest=docs"
			}
			req := httptest.NewRequest(g.method, "/s/"+g.sess+"/fs/"+op+q, strings.NewReader(body))
			req.RemoteAddr, req.Host = g.peer, g.host
			req.Header.Set("Content-Type", ct)
			if g.origin != "" {
				req.Header.Set("Origin", g.origin)
			}
			if g.cookie != "" {
				req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: g.cookie})
			}
			if g.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+g.bearer)
			}
			if g.site != "" {
				req.Header.Set("Sec-Fetch-Site", g.site)
			}
			rec := httptest.NewRecorder()
			localhostTestHandler(nil, w.f.d).ServeHTTP(rec, req)
			if rec.Code != g.want {
				t.Errorf("%s %s = %d %q, want %d", op, g.name, rec.Code, strings.TrimSpace(rec.Body.String()), g.want)
			}
			if got := tree(t, w.f.project); !reflect.DeepEqual(got, before) {
				t.Errorf("%s %s: a refused request wrote", op, g.name)
			}
		}
	}
}
