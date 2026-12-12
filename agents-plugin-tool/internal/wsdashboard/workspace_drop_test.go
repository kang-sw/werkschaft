package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const workspaceDropRoute = "/rail/workspaces/drop"

// Use the real stores and route mux without background readers, so process and
// replacement counts measure this gesture alone.
func workspaceDropDaemon(t *testing.T) *Daemon {
	t.Helper()
	file := filepath.Join(t.TempDir(), "workspaces.json")
	b := newBroker(nil)
	b.after = func(time.Duration, func()) {}
	return &Daemon{
		workspaces:  openWorkspaceStore(file),
		wsAdmission: openWorkspaceAdmissionStore(WorkspaceAdmissionFilePath(file)),
		layout:      openRailLayoutStore(t.TempDir()),
		rail:        newRailLister(nil, nil, make(chan struct{})),
		broker:      b,
		log:         io.Discard,
		pathHost:    daemonPathHost(),
	}
}

func workspaceDropRequest(t *testing.T, d *Daemon, paths []string) workspaceDropReply {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"paths": paths})
	if err != nil {
		t.Fatal(err)
	}
	w := workspaceDropRaw(d, string(raw), "en")
	if w.Code != http.StatusOK {
		t.Fatalf("drop = %d %s", w.Code, w.Body.String())
	}
	var reply workspaceDropReply
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func workspaceDropRaw(d *Daemon, body, lang string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	d.workspaceRoutes(mux)
	r := httptest.NewRequest(http.MethodPost, "http://drop.test"+workspaceDropRoute, strings.NewReader(body))
	r.Header.Set("Origin", "http://drop.test")
	r.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func workspaceDropIgnoreCounter(t *testing.T) *int {
	t.Helper()
	prior := workspaceDropCheckIgnore
	calls := new(int)
	workspaceDropCheckIgnore = func(ctx context.Context, base, rel string) (bool, error) {
		*calls++
		if !strings.HasSuffix(rel, "/") || strings.Contains(rel, `\`) {
			t.Errorf("ignore relative path = %q, want slash-separated directory", rel)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 5*time.Second {
			t.Error("ignore check lacks its short timeout")
		}
		return prior(ctx, base, rel)
	}
	t.Cleanup(func() { workspaceDropCheckIgnore = prior })
	return calls
}

func TestWorkspaceDropRootPlainAndLinked(t *testing.T) {
	base, root := worktreeRepo(t)
	linked := filepath.Join(base, "linked")
	gitRun(t, root, "worktree", "add", "-q", "-b", "topic/drop", linked)
	plain := mkDir(t, filepath.Join(base, "plain"))
	calls := workspaceDropIgnoreCounter(t)
	for _, c := range []struct {
		path, root, worktree string
		repo                 bool
	}{
		{root, root, "", true}, {plain, plain, "", false}, {linked, root, linked, true},
	} {
		t.Run(filepath.Base(c.path), func(t *testing.T) {
			d := workspaceDropDaemon(t)
			got := workspaceDropRequest(t, d, []string{c.path})
			item := got.Items[0]
			if !item.OK || item.Root != c.root || item.Repo != c.repo || item.Result != "added" || item.Worktree != c.worktree || item.Admitted != (c.worktree != "") {
				t.Fatalf("item = %+v", item)
			}
			if got.Reveal == nil || got.Reveal.Root != c.root || got.Reveal.Worktree != c.worktree {
				t.Fatalf("reveal = %+v", got.Reveal)
			}
			if c.worktree != "" {
				record := admissionAt(admissionRecords(t, d.layout), root, linked)
				if record.State != "admitted" || record.Origin != "user" || record.Branch != "topic/drop" {
					t.Fatalf("record = %+v", record)
				}
			}
			if d.broker.seq != 1 {
				t.Fatalf("wakes = %d", d.broker.seq)
			}
		})
	}
	if *calls != 0 {
		t.Fatalf("check-ignore calls = %d, want zero", *calls)
	}
}

func TestWorkspaceDropGitInternals(t *testing.T) {
	_, root := worktreeRepo(t)
	paths := []string{filepath.Join(root, ".git"), filepath.Join(root, ".git", "objects"), mkDir(t, filepath.Join(root, ".git", "worktrees", "x"))}
	prior := foldWorkspacePaths
	foldWorkspacePaths = true
	t.Cleanup(func() { foldWorkspacePaths = prior })
	paths = append(paths, mkDir(t, filepath.Join(root, ".GIT", "case-only")))
	calls := workspaceDropIgnoreCounter(t)
	d := workspaceDropDaemon(t)
	got := workspaceDropRequest(t, d, paths)
	for _, item := range got.Items {
		if item.OK || item.Refusal != "gitdir" || item.Message != wsi18n.T("en", "rail.ws.drop.gitdir") {
			t.Errorf("item = %+v", item)
		}
	}
	if len(got.Items) != len(paths) || got.Reveal != nil || len(d.workspaces.workspaces()) != 0 || *calls != 0 || d.broker.seq != 0 {
		t.Fatalf("refusal side effects: %+v, checks=%d wakes=%d", got, *calls, d.broker.seq)
	}
	// On a case-sensitive filesystem only the exact component is special.
	foldWorkspacePaths = false
	if workspaceDropGitDir(filepath.Join(root, ".GIT")) {
		t.Error("case-sensitive .GIT refused")
	}
	if workspaceDropGitDir(filepath.Join(root, "my.git")) {
		t.Error("partial component refused")
	}
}

func TestWorkspaceDropIgnoredAndSubdirectories(t *testing.T) {
	base, root := worktreeRepo(t)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("node_modules/\ndist/\nignored/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := workspaceDropIgnoreCounter(t)
	for _, rel := range []string{"node_modules", "dist", "node_modules/pkg", "src"} {
		t.Run(rel, func(t *testing.T) {
			dir := mkDir(t, filepath.Join(root, filepath.FromSlash(rel)))
			d := workspaceDropDaemon(t)
			before := *calls
			got := workspaceDropRequest(t, d, []string{dir}).Items[0]
			if *calls-before != 1 {
				t.Fatalf("check-ignore calls = %d, want one", *calls-before)
			}
			if rel == "src" {
				if !got.OK || got.Root != root || got.Result != "added" {
					t.Fatalf("non-ignored = %+v", got)
				}
			} else if got.OK || got.Refusal != "ignored" || len(d.workspaces.workspaces()) != 0 || got.Message != wsi18n.T("en", "rail.ws.drop.ignored") {
				t.Fatalf("ignored = %+v", got)
			}
		})
	}
	child := filepath.Join(root, "ignored", "child")
	gitRun(t, base, "init", "-q", child)
	before := *calls
	d := workspaceDropDaemon(t)
	got := workspaceDropRequest(t, d, []string{child}).Items[0]
	if !got.OK || got.Root != child || !got.Repo || *calls != before {
		t.Fatalf("nested repo = %+v; extra checks=%d", got, *calls-before)
	}
}

func TestWorkspaceDropIgnoreFailureOpens(t *testing.T) {
	_, root := worktreeRepo(t)
	dir := mkDir(t, filepath.Join(root, "src"))
	prior := workspaceDropCheckIgnore
	t.Cleanup(func() { workspaceDropCheckIgnore = prior })
	// Exit 128, cancellation, and a missing executable must all fail open,
	// even when a faulty checker also returns ignored=true.
	cmd := exec.Command("git", "-C", t.TempDir(), "check-ignore", "-q", "--", "src/")
	exit128 := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(exit128, &exit) || exit.ExitCode() != 128 {
		t.Fatalf("fixture exit = %v", exit128)
	}
	for _, err := range []error{exit128, context.DeadlineExceeded, exec.ErrNotFound} {
		calls := 0
		workspaceDropCheckIgnore = func(context.Context, string, string) (bool, error) { calls++; return true, err }
		d := workspaceDropDaemon(t)
		got := workspaceDropRequest(t, d, []string{dir}).Items[0]
		if !got.OK || got.Root != root || got.Refusal != "" || calls != 1 || len(d.workspaces.workspaces()) != 1 {
			t.Fatalf("failed check: %+v calls=%d", got, calls)
		}
	}
}

func TestWorkspaceDropWorktreeAdmissionAndRejectionOverride(t *testing.T) {
	base, root := worktreeRepo(t)
	linked := filepath.Join(base, "linked")
	detached := filepath.Join(base, "detached")
	gitRun(t, root, "worktree", "add", "-q", "-b", "topic/approved", linked)
	gitRun(t, root, "worktree", "add", "-q", "--detach", detached)
	sub := mkDir(t, filepath.Join(linked, "src"))
	other := mkDir(t, filepath.Join(linked, "docs"))
	d := workspaceDropDaemon(t)
	if _, err := d.layout.mutateAdmissions(func(r []railAdmissionRecord) ([]railAdmissionRecord, error) {
		return append(r, railAdmissionRecord{Repository: root, Path: linked, Origin: "detected", State: "rejected", Branch: "old"}), nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.wsAdmission.reject([]string{sub, root}); err != nil {
		t.Fatal(err)
	}
	calls := workspaceDropIgnoreCounter(t)
	before := d.layout.gen
	got := workspaceDropRequest(t, d, []string{sub, other, detached})
	if *calls != 2 {
		t.Fatalf("checks = %d, want two", *calls)
	}
	if d.layout.gen-before != 2 {
		t.Fatalf("admission writes = %d, want one per pair", d.layout.gen-before)
	}
	for _, item := range got.Items {
		if !item.OK || !item.Admitted || item.Root != root || item.Message != wsi18n.T("en", "rail.ws.drop.admitted") {
			t.Errorf("admit = %+v", item)
		}
	}
	for _, c := range []struct{ path, branch string }{{linked, "topic/approved"}, {detached, ""}} {
		a := admissionAt(admissionRecords(t, d.layout), root, c.path)
		if a.Origin != "user" || a.State != "admitted" || a.Branch != c.branch {
			t.Errorf("record = %+v", a)
		}
	}
	if d.wsAdmission.isRejected(sub) || d.wsAdmission.isRejected(root) {
		t.Error("workspace rejection not cleared")
	}
	if len(d.workspaces.workspaces()) != 1 {
		t.Error("root not registered")
	}
	if got.Reveal == nil || got.Reveal.Root != root || got.Reveal.Worktree != detached {
		t.Fatalf("reveal = %+v", got.Reveal)
	}
}

func TestWorkspaceDropPools(t *testing.T) {
	base, root := worktreeRepo(t)
	defaultPool := worktreePoolRoots(nil, root)[0]
	customPool := mkDir(t, filepath.Join(base, "custom"))
	defaultWT := filepath.Join(defaultPool, "agent")
	customWT := filepath.Join(customPool, "agent")
	customWT2 := filepath.Join(customPool, "agent2")
	for i, path := range []string{defaultWT, customWT, customWT2} {
		gitRun(t, root, "worktree", "add", "-q", "-b", []string{"pool/default", "pool/custom", "pool/custom2"}[i], path)
	}
	calls := workspaceDropIgnoreCounter(t)
	for _, c := range []struct {
		name, path string
		cached     bool
	}{
		{"default", defaultWT, false}, {"configured", customWT, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := workspaceDropDaemon(t)
			reads := 0
			d.rail.read = func(string, []Registration) (RepoWorktrees, error) { reads++; return RepoWorktrees{}, nil }
			if c.cached {
				d.rail.repos[root] = railRepo{Read: true, Pools: []string{customPool}}
			}
			got := workspaceDropRequest(t, d, []string{c.path})
			item := got.Items[0]
			if !item.OK || !item.Pooled || item.Admitted || item.Root != root || item.Message != wsi18n.T("en", "rail.ws.drop.pooled") {
				t.Fatalf("pooled = %+v", item)
			}
			if reads != 0 || *calls != 0 || len(admissionRecords(t, d.layout)) != 0 || len(d.workspaces.workspaces()) != 1 {
				t.Fatalf("pool side effects: reads=%d checks=%d", reads, *calls)
			}
			if got.Reveal == nil || got.Reveal.Root != root || got.Reveal.Worktree != "" {
				t.Fatalf("reveal = %+v", got.Reveal)
			}
		})
	}
	t.Run("symlinked parent", func(t *testing.T) {
		alias := filepath.Join(base, "alias")
		if err := os.Symlink(customPool, alias); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		d := workspaceDropDaemon(t)
		d.rail.repos[root] = railRepo{Read: true, Pools: []string{customPool}}
		got := workspaceDropRequest(t, d, []string{filepath.Join(alias, "agent")}).Items[0]
		if !got.Pooled || !got.OK || got.Admitted || len(admissionRecords(t, d.layout)) != 0 || *calls != 0 {
			t.Fatalf("aliased pool = %+v, checks=%d", got, *calls)
		}
	})
	for _, c := range []struct {
		name           string
		listed, cached bool
		pools          []string
		readErr        error
		pooled         bool
	}{
		{"listed fallback", true, false, []string{customPool}, nil, true},
		{"unlisted no fallback", false, false, []string{customPool}, nil, false},
		{"listed cached", true, true, []string{customPool}, nil, true},
		{"nil pools", true, false, nil, nil, false},
		{"read failure", true, false, nil, errors.New("pool unavailable"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := workspaceDropDaemon(t)
			d.index = NewIndex(IndexOptions{})
			d.index.sessions["listed"] = &indexEntry{session: Session{
				Registration: Registration{ReplyID: "listed", Project: root, GitCommonDir: filepath.Join(root, ".git"), Unlisted: !c.listed},
			}}
			d.index.publishRowsForTest()
			reads := 0
			d.rail.read = func(got string, regs []Registration) (RepoWorktrees, error) {
				reads++
				if got != root || len(regs) != 1 {
					t.Errorf("pool read = %s %+v", got, regs)
				}
				return RepoWorktrees{Pools: c.pools}, c.readErr
			}
			if c.cached {
				d.rail.repos[root] = railRepo{Read: true, Pools: []string{customPool}}
			}
			got := workspaceDropRequest(t, d, []string{customWT, customWT2})
			wantReads := 0
			if c.listed && !c.cached {
				wantReads = 1
			}
			if reads != wantReads {
				t.Fatalf("pool reads = %d, want %d", reads, wantReads)
			}
			for _, item := range got.Items {
				if !item.OK || item.Pooled != c.pooled || item.Admitted == c.pooled {
					t.Errorf("item = %+v", item)
				}
			}
		})
	}
}

func TestWorkspaceDropCachedPoolsArePassiveClones(t *testing.T) {
	prior := foldWorkspacePaths
	foldWorkspacePaths = true
	t.Cleanup(func() { foldWorkspacePaths = prior })
	root := filepath.Join(t.TempDir(), "Repo")
	d := workspaceDropDaemon(t)
	d.rail.repos[root] = railRepo{Read: true, Pools: []string{"pool"}}
	pools, ok := d.rail.cachedRepoPools(strings.ToUpper(root))
	if !ok || !reflect.DeepEqual(pools, []string{"pool"}) {
		t.Fatalf("cached = %v %v", pools, ok)
	}
	pools[0] = "changed"
	if d.rail.repos[root].Pools[0] != "pool" || len(d.rail.pending) != 0 || d.rail.reads != 0 {
		t.Fatal("cache accessor mutated lister")
	}
	d.rail.repos[root] = railRepo{Pools: []string{"unread"}}
	if p, ok := d.rail.cachedRepoPools(root); ok || p != nil {
		t.Fatalf("unread = %v %v", p, ok)
	}
	if p, ok := (*railLister)(nil).cachedRepoPools(root); ok || p != nil {
		t.Fatalf("nil = %v %v", p, ok)
	}
}

func TestWorkspaceDropMixedBatch(t *testing.T) {
	base, root := worktreeRepo(t)
	d := workspaceDropDaemon(t)
	known := mkDir(t, filepath.Join(base, "known"))
	plain := mkDir(t, filepath.Join(base, "new"))
	if _, err := d.workspaces.add(known, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("dist/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ignored := mkDir(t, filepath.Join(root, "dist"))
	sub := mkDir(t, filepath.Join(root, "src"))
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	prior := foldWorkspacePaths
	foldWorkspacePaths = true
	t.Cleanup(func() { foldWorkspacePaths = prior })
	paths := []string{known, plain, file, filepath.Join(root, ".git"), ignored, root, sub,
		plain + string(filepath.Separator) + ".", strings.ToUpper(plain)}
	calls := workspaceDropIgnoreCounter(t)
	batchCalls := 0
	addBatch := workspaceDropAddBatch
	workspaceDropAddBatch = func(s *workspaceStore, dirs []string, commit func([]workspaceAdd) error) ([]workspaceAdd, error) {
		batchCalls++
		if !reflect.DeepEqual(dirs, []string{known, plain, root, root}) {
			t.Errorf("batch roots = %v", dirs)
		}
		return addBatch(s, dirs, commit)
	}
	t.Cleanup(func() { workspaceDropAddBatch = addBatch })
	before := wsstate.FileIOCounters()["file_io_atomic_replace"]
	got := workspaceDropRequest(t, d, paths)
	if writes := wsstate.FileIOCounters()["file_io_atomic_replace"] - before; writes != 1 {
		t.Fatalf("store replacements = %d, want one", writes)
	}
	if len(got.Items) != 7 || batchCalls != 1 || *calls != 2 || d.broker.seq != 1 {
		t.Fatalf("batch: %+v batches=%d checks=%d wakes=%d", got, batchCalls, *calls, d.broker.seq)
	}
	wantResults := []string{"noop", "added", "", "", "", "added", "noop"}
	wantRefusals := []string{"", "", "notdir", "gitdir", "ignored", "", ""}
	for i, item := range got.Items {
		if item.Path != paths[i] || item.Result != wantResults[i] || item.Refusal != wantRefusals[i] || item.OK != (wantRefusals[i] == "") || item.Message == "" {
			t.Errorf("item %d = %+v", i, item)
		}
	}
	if got.Summary != "Added: 2 · Already present: 2 · Refused: 3" {
		t.Errorf("summary = %q", got.Summary)
	}
	if got.Reveal == nil || got.Reveal.Root != root || got.Reveal.Worktree != "" {
		t.Fatalf("reveal = %+v", got.Reveal)
	}
	if len(d.workspaces.workspaces()) != 3 {
		t.Fatalf("stored = %+v", d.workspaces.workspaces())
	}
}

func TestWorkspaceDropBodyAndOrigin(t *testing.T) {
	d := workspaceDropDaemon(t)
	for _, raw := range []string{`{"paths":[]}`, `{"paths":null}`, `{}`, `{"paths":[1]}`, `{"paths":`, `null`} {
		if w := workspaceDropRaw(d, raw, "en"); w.Code != http.StatusBadRequest {
			t.Errorf("body %s = %d %s", raw, w.Code, w.Body)
		}
	}
	paths := make([]string, 101)
	if raw, err := json.Marshal(map[string]any{"paths": paths}); err != nil {
		t.Fatal(err)
	} else if w := workspaceDropRaw(d, string(raw), "en"); w.Code != http.StatusBadRequest {
		t.Fatalf("101 paths = %d", w.Code)
	}
	// These 100 distinct Windows paths exceed the paste-add 16 KiB limit once
	// their separators are JSON-escaped. They need only be read, not exist.
	paths = paths[:100]
	for i := range paths {
		paths[i] = `C:\` + strings.Repeat(`longfolder\`, 21) + strconv.Itoa(i)
	}
	raw, err := json.Marshal(map[string]any{"paths": paths})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= workspaceBodyLimit || len(raw) >= workspaceAdmissionBodyLimit {
		t.Fatalf("long fixture size = %d", len(raw))
	}
	w := workspaceDropRaw(d, string(raw), "en")
	var reply workspaceDropReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || len(reply.Items) != 100 {
		t.Fatalf("long paths = %d %s", w.Code, w.Body)
	}
	empty := workspaceDropRequest(t, d, []string{"", " ", "."})
	if len(empty.Items) != 2 || empty.Items[0].Refusal != "empty" || empty.Items[1].Refusal != "relative" {
		t.Fatalf("empty and dot collapsed: %+v", empty)
	}

	mux := http.NewServeMux()
	d.workspaceRoutes(mux)
	for _, origin := range []string{"", "null", "http://evil.example"} {
		r := httptest.NewRequest(http.MethodPost, "http://drop.test"+workspaceDropRoute, strings.NewReader(`{"paths":[]}`))
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("origin %q = %d", origin, w.Code)
		}
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://drop.test"+workspaceDropRoute, nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET = %d", w.Code)
	}
}

func TestWorkspaceDropFailures(t *testing.T) {
	t.Run("workspace store", func(t *testing.T) {
		d := workspaceDropDaemon(t)
		// A regular-file parent makes the store unwritable on every OS and
		// under root, without permission-dependent assertions.
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, nil, 0600); err != nil {
			t.Fatal(err)
		}
		d.workspaces.file = filepath.Join(blocker, "workspaces.json")
		path := t.TempDir()
		raw, _ := json.Marshal(map[string]any{"paths": []string{path}})
		w := workspaceDropRaw(d, string(raw), "en")
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), wsi18n.T("en", "rail.ws.storefailed")) || len(d.workspaces.workspaces()) != 0 || d.broker.seq != 0 {
			t.Fatalf("store failure = %d %s", w.Code, w.Body)
		}
	})
	t.Run("failed commit and restore", func(t *testing.T) {
		d := workspaceDropDaemon(t)
		originalFile := d.workspaces.file
		blocker := t.TempDir()
		prior := workspaceDropAddBatch
		workspaceDropAddBatch = func(s *workspaceStore, dirs []string, commit func([]workspaceAdd) error) ([]workspaceAdd, error) {
			return prior(s, dirs, func(adds []workspaceAdd) error {
				if err := commit(adds); err != nil {
					t.Fatal(err)
				}
				s.file = blocker // restoring over a directory must fail
				return errors.New("commit failed")
			})
		}
		t.Cleanup(func() { workspaceDropAddBatch = prior })
		path := t.TempDir()
		raw, _ := json.Marshal(map[string]any{"paths": []string{path}})
		w := workspaceDropRaw(d, string(raw), "en")
		var got struct {
			Error     string `json:"error"`
			Uncertain bool   `json:"uncertain"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusInternalServerError || !got.Uncertain || got.Error != wsi18n.T("en", "rail.ws.storefailed") || d.broker.seq != 1 || d.broker.changed[railListRepoKey] != 1 {
			t.Fatalf("uncertain = %d %+v wakes=%d", w.Code, got, d.broker.seq)
		}
		if stored := openWorkspaceStore(originalFile).workspaces(); len(stored) != 1 || stored[0].Path != path {
			t.Fatalf("persisted uncertain state = %+v", stored)
		}
	})
	t.Run("rejection clear rollback", func(t *testing.T) {
		d := workspaceDropDaemon(t)
		path := t.TempDir()
		if _, err := d.wsAdmission.reject([]string{path}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(d.wsAdmission.file, []byte("invalid JSON"), 0600); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]any{"paths": []string{path}})
		w := workspaceDropRaw(d, string(raw), "en")
		if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "uncertain") || len(openWorkspaceStore(d.workspaces.file).workspaces()) != 0 {
			t.Fatalf("rollback = %d %s", w.Code, w.Body)
		}
	})
	t.Run("worktree admission", func(t *testing.T) {
		base, root := worktreeRepo(t)
		linked := filepath.Join(base, "linked")
		gitRun(t, root, "worktree", "add", "-q", "-b", "topic/failure", linked)
		d := workspaceDropDaemon(t)
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, nil, 0600); err != nil {
			t.Fatal(err)
		}
		d.layout.file = filepath.Join(blocker, "rail-layout.json")
		plain := mkDir(t, filepath.Join(base, "plain"))
		got := workspaceDropRequest(t, d, []string{plain, linked})
		item := got.Items[1]
		if !item.OK || item.Admitted || item.Message != wsi18n.T("en", "rail.ws.drop.admissionfailed") || len(d.workspaces.workspaces()) != 2 {
			t.Fatalf("admission failure = %+v", got)
		}
		if got.Reveal == nil || got.Reveal.Root != root || got.Reveal.Worktree != "" {
			t.Fatalf("failed admission reveal = %+v", got.Reveal)
		}
	})
}

func TestWorkspaceDropRequestLanguage(t *testing.T) {
	for _, lang := range wsi18n.Languages() {
		t.Run(lang.Code, func(t *testing.T) {
			d := workspaceDropDaemon(t)
			path := t.TempDir()
			raw, _ := json.Marshal(map[string]any{"paths": []string{path}})
			w := workspaceDropRaw(d, string(raw), lang.Code)
			var reply workspaceDropReply
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
				t.Fatalf("localized drop = %d %s", w.Code, w.Body)
			}
			if reply.Summary != wsi18n.T(lang.Code, "rail.ws.drop.summary", 1, 0, 0) || reply.Items[0].Message != wsi18n.T(lang.Code, "rail.ws.added", path) {
				t.Fatalf("language %s: %+v", lang.Code, reply)
			}
			raw, _ = json.Marshal(map[string]any{"paths": []string{path, "", mkDir(t, filepath.Join(path, ".git"))}})
			w = workspaceDropRaw(d, string(raw), lang.Code)
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
				t.Fatalf("localized mixed drop = %d %s", w.Code, w.Body)
			}
			if reply.Summary != wsi18n.T(lang.Code, "rail.ws.drop.summary", 0, 1, 2) || reply.Items[1].Message != pathRefusalText(lang.Code, pathEmpty, "") || reply.Items[2].Message != wsi18n.T(lang.Code, "rail.ws.drop.gitdir") {
				t.Fatalf("language %s: %+v", lang.Code, reply)
			}
		})
	}
}
