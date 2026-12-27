package wscodeindex

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The snapshot tests run the real git binary against temp repositories with
// an isolated HOME and git config. Grammars come from the pinned module
// through LocalDir, and the loader's transport refuses every request, so no
// test reaches the network.

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func useFakeClock(t *testing.T) *fakeClock {
	t.Helper()
	c := &fakeClock{now: time.Unix(1_700_000_000, 0)}
	old := snapshotNow
	snapshotNow = c.Now
	t.Cleanup(func() { snapshotNow = old })
	return c
}

// gitTestEnv is the process environment without GIT_*, HOME and XDG_*
// variables, plus an isolated HOME and an empty global config.
func gitTestEnv(t *testing.T) []string {
	t.Helper()
	home := t.TempDir()
	cfg := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(cfg, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		if strings.HasPrefix(name, "GIT_") || name == "HOME" || strings.HasPrefix(name, "XDG_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "HOME="+home, "XDG_CONFIG_HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+cfg)
}

type gitRepo struct {
	t    *testing.T
	root string
	env  []string
}

func newGitRepo(t *testing.T, files map[string]string) *gitRepo {
	t.Helper()
	r := &gitRepo{t: t, root: filepath.Join(wstestutil.CanonicalTempDir(t), "repo"), env: gitTestEnv(t)}
	if err := os.MkdirAll(r.root, 0o755); err != nil {
		t.Fatal(err)
	}
	r.git("init", "-q", "-b", "main")
	for p, body := range files {
		r.write(p, body)
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "init")
	return r
}

func (r *gitRepo) git(args ...string) string {
	r.t.Helper()
	argv := append([]string{"-C", r.root, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)
	cmd := exec.Command("git", argv...)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *gitRepo) write(p, body string) {
	r.t.Helper()
	abs := filepath.Join(r.root, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *gitRepo) remove(p string) {
	r.t.Helper()
	if err := os.Remove(filepath.Join(r.root, filepath.FromSlash(p))); err != nil {
		r.t.Fatal(err)
	}
}

// symlink creates a link where the platform allows it and reports success.
func (r *gitRepo) symlink(target, p string) bool {
	return os.Symlink(target, filepath.Join(r.root, filepath.FromSlash(p))) == nil
}

type countingOpener struct {
	mu    sync.Mutex
	paths []string
}

func (o *countingOpener) open(p string) (*os.File, error) {
	o.mu.Lock()
	o.paths = append(o.paths, filepath.ToSlash(p))
	o.mu.Unlock()
	return os.Open(p)
}

func (o *countingOpener) take(root string) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]string, 0, len(o.paths))
	for _, p := range o.paths {
		out = append(out, strings.TrimPrefix(p, filepath.ToSlash(root)+"/"))
	}
	o.paths = nil
	sort.Strings(out)
	return out
}

func newTestLoader(t *testing.T, grammars ...string) (*grammarLoader, string) {
	t.Helper()
	moduleDir, _ := pinnedGrammarModule(t)
	local := t.TempDir()
	for _, name := range grammars {
		if err := os.WriteFile(filepath.Join(local, name+".bin"), pinnedGrammarBlob(t, moduleDir, name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l := newGrammarLoader()
	l.client = httpsOnlyClient(&http.Client{Transport: &refusingTransport{}})
	t.Cleanup(l.close)
	return l, local
}

type snapshotHarness struct {
	t      *testing.T
	db     *sql.DB
	loader *grammarLoader
	slots  chan struct{}
	opener *countingOpener
	local  string
	cache  string
}

func newSnapshotHarness(t *testing.T, grammars ...string) *snapshotHarness {
	t.Helper()
	l, local := newTestLoader(t, grammars...)
	return &snapshotHarness{t: t, db: openTestStore(t), loader: l, slots: make(chan struct{}, 2),
		opener: &countingOpener{}, local: local, cache: t.TempDir()}
}

func (h *snapshotHarness) opts(r *gitRepo) Options {
	return Options{Root: r.root, LocalDir: h.local, CacheRoot: h.cache, Env: r.env, OpenDirty: h.opener.open}
}

func (h *snapshotHarness) refresh(r *gitRepo, prev *snapshot) *snapshot {
	h.t.Helper()
	s, err := refresh(context.Background(), h.db, h.loader, h.slots, h.opts(r), prev)
	if err != nil {
		h.t.Fatalf("refresh %s: %v", r.root, err)
	}
	return s
}

// mapping returns path -> "oid" or "oid dirty" for root's snapshot.
func (h *snapshotHarness) mapping(root string) map[string]string {
	h.t.Helper()
	rows, err := h.db.Query(`SELECT wf.path, wf.blob_oid, wf.dirty FROM worktree_files wf
JOIN worktrees w ON w.id = wf.worktree_id WHERE w.root = ?`, root)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, oid string
		var dirty bool
		if err := rows.Scan(&p, &oid, &dirty); err != nil {
			h.t.Fatal(err)
		}
		if dirty {
			oid += " dirty"
		}
		out[p] = oid
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func (h *snapshotHarness) names(root, pattern string) []string {
	h.t.Helper()
	res := mustSearch(h.t, h.db, root, Query{Pattern: pattern, Limit: 100})
	out := make([]string, 0, len(res.Rows))
	for _, row := range res.Rows {
		out = append(out, row.Path+":"+row.QName)
	}
	sort.Strings(out)
	return out
}

// warmReused reports whether got is a warm hit on prev: prev itself, or the
// copy a warm hit returns when only its HEAD metadata changed (a static
// revalidation, or racy ref stamps re-read after they aged). A warm hit keeps
// prev's checkedAt, mapping state, and overlay map; every other refresh
// builds a new overlay map. Prefer it to pointer equality wherever a ref
// stamp may cross the wall-clock racy window between two refreshes.
func warmReused(prev, got *snapshot) bool {
	if prev == nil || got == nil {
		return false
	}
	if got == prev {
		return true
	}
	return got.checkedAt.Equal(prev.checkedAt) && !got.invalid && !prev.invalid && got.root == prev.root &&
		got.worktreeID == prev.worktreeID && got.revision == prev.revision && got.head == prev.head &&
		got.index == prev.index && got.config == prev.config && got.status == prev.status &&
		reflect.ValueOf(got.overlay).Pointer() == reflect.ValueOf(prev.overlay).Pointer()
}

func assertStrings(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s = %q, want %q", what, got, want)
	}
}

func TestSnapshotCleanAndDirtyOverlay(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go", "python", "javascript")
	repo := newGitRepo(t, map[string]string{
		"a.go":           "package a\n\nfunc Alpha() {}\n",
		"b.py":           "def beta():\n    pass\n",
		"gone.go":        "package a\n\nfunc Gone() {}\n",
		"ren.go":         "package a\n\nfunc Renamed() {}\n",
		"vendor/v.go":    "package v\n\nfunc Vendored() {}\n",
		"web/app.js":     "function app() {}\n",
		"web/app.min.js": "function minified(){}\n",
		"README.md":      "# readme\n",
	})
	hasLink := repo.symlink("a.go", "link.go")
	if hasLink {
		repo.git("add", "link.go")
		repo.git("commit", "-q", "-m", "link")
	}

	s1 := h.refresh(repo, nil)
	if s1.status != "" || len(s1.notes) != 0 || s1.head == "" {
		t.Fatalf("clean snapshot: status=%q notes=%q head=%q", s1.status, s1.notes, s1.head)
	}
	clean := h.mapping(repo.root)
	assertStrings(t, "clean paths", sortedKeys(clean), "a.go", "b.py", "gone.go", "ren.go", "web/app.js")
	for p, oid := range clean {
		if want := repo.git("rev-parse", "HEAD:"+p); oid != want {
			t.Fatalf("%s mapped to %s, want HEAD blob %s", p, oid, want)
		}
	}
	assertStrings(t, "clean opens", h.opener.take(repo.root))
	assertStrings(t, "Alpha", h.names(repo.root, "Alpha"), "a.go:Alpha")

	// Unstaged edit, unstaged delete, staged rename, untracked files, and an
	// untracked copy of a committed blob.
	repo.write("a.go", "package a\n\nfunc Alpha2() {}\n")
	repo.remove("gone.go")
	repo.git("mv", "ren.go", "moved.go")
	repo.write("new.py", "def fresh():\n    pass\n")
	repo.write("copy.go", "package a\n\nfunc Renamed() {}\n")
	link2 := repo.symlink("b.py", "link2.py")
	clock.advance(snapshotTTL)
	s2 := h.refresh(repo, s1)
	if s2 == s1 || s2.status != "" {
		t.Fatalf("dirty refresh: reused=%v status=%q notes=%q", s2 == s1, s2.status, s2.notes)
	}
	dirty := h.mapping(repo.root)
	renOID := clean["ren.go"]
	want := map[string]string{
		"a.go":       repo.git("hash-object", "a.go") + " dirty",
		"b.py":       clean["b.py"],
		"moved.go":   renOID + " dirty",
		"copy.go":    renOID + " dirty",
		"new.py":     repo.git("hash-object", "new.py") + " dirty",
		"web/app.js": clean["web/app.js"],
	}
	if !reflect.DeepEqual(dirty, want) {
		t.Fatalf("dirty mapping = %v, want %v", dirty, want)
	}
	assertStrings(t, "dirty opens", h.opener.take(repo.root), "a.go", "copy.go", "moved.go", "new.py")
	assertStrings(t, "Alpha", h.names(repo.root, "Alpha"), "a.go:Alpha2")
	assertStrings(t, "Gone", h.names(repo.root, "Gone"))
	assertStrings(t, "Renamed", h.names(repo.root, "Renamed"), "copy.go:Renamed", "moved.go:Renamed")
	assertStrings(t, "fresh", h.names(repo.root, "fresh"), "new.py:fresh")

	// Undo everything: the same-HEAD refresh restores clean mappings from
	// the previous overlay without opening clean files.
	repo.git("checkout", "--", "a.go", "gone.go")
	repo.git("reset", "-q", "HEAD", "--", "moved.go", "ren.go")
	repo.git("checkout", "--", "ren.go")
	for _, p := range []string{"moved.go", "new.py", "copy.go"} {
		repo.remove(p)
	}
	if link2 {
		repo.remove("link2.py")
	}
	// A row outside both overlays proves the same-HEAD refresh never
	// revisits it; the full refresh afterwards drops it.
	if _, err := h.db.Exec(mapFileSQL, s2.worktreeID, "zz_sentinel.go", clean["a.go"], parserVersion("go"), 0); err != nil {
		t.Fatal(err)
	}
	clock.advance(snapshotTTL)
	s3 := h.refresh(repo, s2)
	got := h.mapping(repo.root)
	if got["zz_sentinel.go"] != clean["a.go"] {
		t.Fatal("the same-HEAD refresh listed the whole tree")
	}
	delete(got, "zz_sentinel.go")
	if !reflect.DeepEqual(got, clean) {
		t.Fatalf("restored mapping = %v, want %v", got, clean)
	}
	h.refresh(repo, nil)
	if got := h.mapping(repo.root); !reflect.DeepEqual(got, clean) {
		t.Fatalf("full refresh mapping = %v, want %v", got, clean)
	}
	assertStrings(t, "restore opens", h.opener.take(repo.root))
	if s3.overlay == nil || len(s3.overlay) != 0 {
		t.Fatalf("overlay after restore = %v", s3.overlay)
	}
	var marker sql.NullString
	if err := h.db.QueryRow(`SELECT head_oid FROM worktrees WHERE root = ?`, repo.root).Scan(&marker); err != nil || marker.String != headMarker(s3.head) {
		t.Fatalf("head marker = %v (%v), want %q", marker, err, headMarker(s3.head))
	}
}

func TestSnapshotWarmReuseAndInvalidation(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	s1 := h.refresh(repo, nil)
	if s2 := h.refresh(repo, s1); !warmReused(s1, s2) {
		t.Fatal("unchanged worktree within the TTL was not reused")
	}

	// An unstaged edit changes neither HEAD nor the index; it shows once
	// the TTL passes, and an unchanged dirty file is not read again.
	repo.write("a.go", "package a\n\nfunc B() {}\n")
	if s := h.refresh(repo, s1); !warmReused(s1, s) {
		t.Fatal("snapshot within the TTL was not reused")
	}
	clock.advance(snapshotTTL)
	s3 := h.refresh(repo, s1)
	if warmReused(s1, s3) || !reflect.DeepEqual(h.names(repo.root, "B"), []string{"a.go:B"}) {
		t.Fatalf("TTL expiry did not refresh: names=%q", h.names(repo.root, "B"))
	}
	assertStrings(t, "first dirty read", h.opener.take(repo.root), "a.go")

	repo.git("add", "a.go") // rewrites the index file
	s4 := h.refresh(repo, s3)
	if warmReused(s3, s4) {
		t.Fatal("index change within the TTL was not detected")
	}

	repo.git("commit", "-q", "-m", "b")
	s5 := h.refresh(repo, s4)
	if warmReused(s4, s5) || s5.head == s4.head {
		t.Fatal("HEAD change within the TTL was not detected")
	}
	if got := h.mapping(repo.root)["a.go"]; got != repo.git("rev-parse", "HEAD:a.go") {
		t.Fatalf("a.go after commit maps to %q", got)
	}

	clock.advance(-time.Second)
	if s := h.refresh(repo, s5); warmReused(s5, s) {
		t.Fatal("a clock that moved backwards reused the snapshot")
	}
	other := h.opts(repo)
	other.LocalDir = t.TempDir()
	s6, err := refresh(context.Background(), h.db, h.loader, h.slots, other, s5)
	if err != nil || warmReused(s5, s6) {
		t.Fatalf("config change reused the snapshot: err=%v", err)
	}
	if s6.config.localDir != other.LocalDir {
		t.Fatal("snapshot config does not reflect the request")
	}
}

func TestSnapshotSecondWorktreeReusesBlobs(t *testing.T) {
	useFakeClock(t)
	h := newSnapshotHarness(t, "go", "python")
	repo := newGitRepo(t, map[string]string{
		"a.go":     "package a\n\nfunc Shared() {}\n",
		"pkg/b.py": "class Model:\n    def run(self):\n        pass\n",
	})
	h.refresh(repo, nil)
	blobs := countRows(t, h.db, `SELECT count(*) FROM blobs`)
	symbols := countRows(t, h.db, `SELECT count(*) FROM symbols`)

	second := &gitRepo{t: t, root: filepath.Join(filepath.Dir(repo.root), "second"), env: repo.env}
	repo.git("worktree", "add", "-q", "-b", "side", second.root)
	s := h.refresh(second, nil)
	if s.status != "" || s.commonDir == "" {
		t.Fatalf("second worktree: status=%q commonDir=%q", s.status, s.commonDir)
	}
	assertStrings(t, "second worktree opens", h.opener.take(second.root))
	if b, n := countRows(t, h.db, `SELECT count(*) FROM blobs`), countRows(t, h.db, `SELECT count(*) FROM symbols`); b != blobs || n != symbols {
		t.Fatalf("second worktree parsed again: blobs %d->%d symbols %d->%d", blobs, b, symbols, n)
	}
	if a, b := h.mapping(repo.root), h.mapping(second.root); !reflect.DeepEqual(a, b) {
		t.Fatalf("worktree mappings differ: %v vs %v", a, b)
	}
	assertStrings(t, "scoped run", h.names(second.root, "run"), "pkg/b.py:Model::run")

	live, err := liveWorktrees(context.Background(), repo.root)
	if err != nil || len(live) != 2 || !sameDir(live[0], repo.root) || !sameDir(live[1], second.root) {
		t.Fatalf("liveWorktrees = %q, %v", live, err)
	}
}

func TestSnapshotPendingGrammarRecovers(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"a.go": "package a\n\nfunc A() {}\n",
		"b.py": "def later():\n    pass\n",
	})
	s1 := h.refresh(repo, nil)
	if s1.status != grammarDownloading && s1.status != grammarOffline {
		t.Fatalf("status without python = %q", s1.status)
	}
	if s1.pending["python"] != 1 || len(s1.notes) != 1 || !strings.Contains(s1.notes[0], "python") {
		t.Fatalf("pending=%v notes=%q", s1.pending, s1.notes)
	}
	assertStrings(t, "mapped without python", sortedKeys(h.mapping(repo.root)), "a.go")

	moduleDir, _ := pinnedGrammarModule(t)
	if err := os.WriteFile(filepath.Join(h.local, "python.bin"), pinnedGrammarBlob(t, moduleDir, "python"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := h.refresh(repo, s1); !warmReused(s1, s) {
		t.Fatal("snapshot within the TTL was not reused")
	}
	clock.advance(snapshotTTL)
	s2 := h.refresh(repo, s1)
	if s2.status != "" || len(s2.pending) != 0 || len(s2.notes) != 0 {
		t.Fatalf("after python arrived: status=%q pending=%v notes=%q", s2.status, s2.pending, s2.notes)
	}
	assertStrings(t, "later", h.names(repo.root, "later"), "b.py:later")
}

func TestSnapshotMirrorNoteDisabledAndRoots(t *testing.T) {
	useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	opts := h.opts(repo)
	opts.MirrorURL = "http://mirror.invalid/grammars"
	ctx := context.Background()
	s1, err := refresh(ctx, h.db, h.loader, h.slots, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := refresh(ctx, h.db, h.loader, h.slots, opts, s1)
	if err != nil || !warmReused(s1, s2) || len(s2.notes) != 1 || !strings.Contains(s2.notes[0], "mirror") || s2.status != "" {
		t.Fatalf("warm hit with an invalid mirror: reused=%v notes=%q status=%q err=%v", warmReused(s1, s2), s2.notes, s2.status, err)
	}

	disabled := Options{Root: filepath.Join(t.TempDir(), "not-a-repo"), Disabled: true}
	s, err := refresh(ctx, h.db, h.loader, h.slots, disabled, nil)
	if err != nil || s.status != snapshotDisabled {
		t.Fatalf("disabled: %v %v", s, err)
	}

	sub := opts
	sub.Root = filepath.Join(repo.root, "sub")
	if err := os.MkdirAll(sub.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := refresh(ctx, h.db, h.loader, h.slots, sub, nil); err == nil {
		t.Fatal("a subdirectory was accepted as a worktree root")
	}
	rel := opts
	rel.Root = "repo"
	if _, err := refresh(ctx, h.db, h.loader, h.slots, rel, nil); err == nil {
		t.Fatal("a relative root was accepted")
	}

	// A hostile environment cannot redirect git to another repository.
	other := newGitRepo(t, map[string]string{"z.go": "package z\n\nfunc Z() {}\n"})
	redirect := opts
	redirect.Env = append(append([]string(nil), repo.env...), "GIT_DIR="+filepath.Join(other.root, ".git"),
		"GIT_WORK_TREE="+other.root, "GIT_INDEX_FILE="+filepath.Join(other.root, ".git", "index"))
	if _, err := refresh(ctx, h.db, h.loader, h.slots, redirect, nil); err != nil {
		t.Fatal(err)
	}
	assertStrings(t, "redirected paths", sortedKeys(h.mapping(repo.root)), "a.go")
}

func TestSnapshotCancellationRecovers(t *testing.T) {
	useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	files := map[string]string{}
	for i := 0; i < 8; i++ {
		files["f"+string(rune('a'+i))+".go"] = "package f\n\nfunc F" + string(rune('A'+i)) + "() {}\n"
	}
	repo := newGitRepo(t, files)
	repo.write("dirty.go", "package f\n\nfunc Dirty() {}\n")
	ctx, cancel := context.WithCancel(context.Background())
	opts := h.opts(repo)
	opts.OpenDirty = func(p string) (*os.File, error) {
		cancel()
		return nil, errors.New("canceled by test")
	}
	if _, err := refresh(ctx, h.db, h.loader, h.slots, opts, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled refresh: %v", err)
	}
	s := h.refresh(repo, nil)
	if s.status != "" {
		t.Fatalf("recovery: status=%q notes=%q", s.status, s.notes)
	}
	if got := len(h.mapping(repo.root)); got != 9 {
		t.Fatalf("recovered mapping has %d paths, want 9", got)
	}
}

func TestSnapshotParseWorktreeList(t *testing.T) {
	in := "worktree /a\x00HEAD 1\x00branch refs/heads/main\x00\x00" +
		"worktree /b\x00HEAD 2\x00detached\x00prunable gitdir file points to non-existent location\x00\x00" +
		"worktree /bare\x00bare\x00\x00" +
		"worktree /c\x00HEAD 3\x00locked\x00\x00"
	got := parseWorktreeList(bytes.NewBufferString(in), nil)
	want := []string{filepath.Clean(filepath.FromSlash("/a")), filepath.Clean(filepath.FromSlash("/c"))}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseWorktreeList = %q, want %q", got, want)
	}
}

func TestSnapshotIndexablePath(t *testing.T) {
	for p, want := range map[string]bool{
		"a.go": true, "x/y.py": true, "web/app.js": true, "web/app.min.js": false,
		"vendor/a.go": false, "x/node_modules/a.js": false, "notes.md": false,
		"data.json": false, "Makefile.unknownext": false, "vendor.go": true,
	} {
		if _, ok := indexablePath(p); ok != want {
			t.Errorf("indexablePath(%q) = %v, want %v", p, ok, want)
		}
	}
}
