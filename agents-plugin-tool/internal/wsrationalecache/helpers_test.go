package wsrationalecache

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// newTestManager returns a Manager whose cache lives under a fresh temp
// CacheHome. Close is registered after the TempDir so it runs first and no
// handle is open when Windows removes the directory.
func newTestManager(t *testing.T, cacheHome string, opts Options) *Manager {
	t.Helper()
	if cacheHome == "" {
		cacheHome = t.TempDir()
	}
	opts.State.CacheHome = cacheHome
	m := NewManager(opts)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func initRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	runGit(t, root, nil, "-c", "init.defaultBranch=main", "init", "-q", "--template=")
	for _, kv := range [][2]string{{"core.autocrlf", "false"}, {"user.email", "test@example.com"}, {"user.name", "Test User"}} {
		runGit(t, root, nil, "config", kv[0], kv[1])
	}
	return root
}

func runGit(t *testing.T, root string, env []string, args ...string) string {
	t.Helper()
	return runGitInput(t, root, env, nil, args...)
}

func runGitInput(t *testing.T, root string, env []string, stdin io.Reader, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Stdin = stdin
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

func dateEnv(author, committer string) []string {
	return []string{"GIT_AUTHOR_DATE=" + author, "GIT_COMMITTER_DATE=" + committer}
}

// commitAt writes files and commits with the given author and committer
// dates (ISO 8601), returning the new HEAD.
func commitAt(t *testing.T, root, author, committer string, files map[string]string, message string) string {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, root, nil, "add", "-A")
	// Large size-valve fixtures exceed both Windows and Linux argv limits.
	runGitInput(t, root, dateEnv(author, committer), strings.NewReader(message), "commit", "-q", "--allow-empty", "--cleanup=verbatim", "-F", "-")
	return runGit(t, root, nil, "rev-parse", "HEAD")
}

func commitOn(t *testing.T, root, date string, files map[string]string, message string) string {
	t.Helper()
	iso := date + "T12:00:00"
	return commitAt(t, root, iso, iso, files, message)
}

// expectedCommits is the uncached truth: git log with CommitLogArgs from
// root's HEAD, in git log order.
func expectedCommits(t *testing.T, root string) []wsrationale.Commit {
	t.Helper()
	out := runGit(t, root, nil, append([]string{"log"}, wsrationale.CommitLogArgs()...)...)
	var commits []wsrationale.Commit
	if err := wsrationale.ParseCommitLog(strings.NewReader(out), func(c wsrationale.Commit) error {
		commits = append(commits, c)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return commits
}

func filterSince(commits []wsrationale.Commit, since int64) []wsrationale.Commit {
	var out []wsrationale.Commit
	for _, c := range commits {
		if c.CommitterUnix >= since {
			out = append(out, c)
		}
	}
	return out
}

func hashes(commits []wsrationale.Commit) []string {
	out := make([]string, len(commits))
	for i, c := range commits {
		out[i] = c.Hash
	}
	return out
}

// mustServe asks the source for q and requires a served, untruncated, exact result.
func mustServe(t *testing.T, src wsrationale.CommitSource, root string, q wsrationale.CommitQuery, want []wsrationale.Commit) {
	t.Helper()
	got, ok, err := src.Commits(context.Background(), root, q)
	if err != nil || !ok {
		t.Fatalf("Commits(%+v): ok=%v err=%v", q, ok, err)
	}
	if got.TruncatedAt != 0 {
		t.Fatalf("Commits(%+v): TruncatedAt=%d, want 0", q, got.TruncatedAt)
	}
	if len(got.Commits) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got.Commits, want) {
		t.Fatalf("Commits(%+v) mismatch:\n got  %v\n want %v\nfirst got  %+v\nfirst want %+v", q, hashes(got.Commits), hashes(want), first(got.Commits), first(want))
	}
}

func first(c []wsrationale.Commit) any {
	if len(c) == 0 {
		return nil
	}
	return c[0]
}

// countingRunner records each git invocation (and stdin) before delegating
// to real git.
type countingRunner struct {
	wsgit.ExecRunner
	mu     sync.Mutex
	calls  [][]string
	stdins []string
}

func (r *countingRunner) record(args []string, stdin string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, append([]string(nil), args...))
	r.stdins = append(r.stdins, stdin)
}

func (r *countingRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	r.record(args, "")
	return r.ExecRunner.RunGit(ctx, root, args...)
}

func (r *countingRunner) StreamGit(ctx context.Context, root string, consume func(io.Reader) error, args ...string) error {
	r.record(args, "")
	return r.ExecRunner.StreamGit(ctx, root, consume, args...)
}

func (r *countingRunner) StreamGitStdin(ctx context.Context, root string, stdin io.Reader, consume func(io.Reader) error, args ...string) error {
	var raw []byte
	if stdin != nil {
		var err error
		if raw, err = io.ReadAll(stdin); err != nil {
			return err
		}
	}
	r.record(args, string(raw))
	return r.ExecRunner.StreamGitStdin(ctx, root, bytes.NewReader(raw), consume, args...)
}

// logStdins returns the stdin of every `git log` call since the last reset.
func (r *countingRunner) logStdins() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for i, c := range r.calls {
		if len(c) > 0 && c[0] == "log" {
			out = append(out, r.stdins[i])
		}
	}
	return out
}

func (r *countingRunner) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls, r.stdins = nil, nil
}

func lineCount(s string) int {
	return len(strings.Fields(s))
}

// cloneDir resolves the cache directory for root under cacheHome.
func cloneDir(t *testing.T, cacheHome, root string) string {
	t.Helper()
	dir, err := wsstate.CloneProjectDir(wsstate.Options{CacheHome: cacheHome}, root)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// tipCount reads the complete_tips row count through the manager's pool.
func tipCount(t *testing.T, m *Manager, dir string) int {
	t.Helper()
	h, err := m.acquire(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(h)
	var n int
	if err := h.st.db.QueryRow("SELECT COUNT(*) FROM complete_tips").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The foreground resolves HEAD once. Hold lazy prepare at its own resolution,
// before even the complete-tip fast path can inspect or change the cache.
type lazyGateRunner struct {
	countingRunner
	resolves atomic.Int32
	g        *gate
	err      error // injected before releasing g
}

func (r *lazyGateRunner) StreamGit(ctx context.Context, root string, consume func(io.Reader) error, args ...string) error {
	if len(args) > 0 && args[0] == "rev-parse" && r.resolves.Add(1) == 2 {
		if err := r.g.wait(ctx); err != nil {
			return err
		}
		if r.err != nil {
			return r.err
		}
	}
	return r.countingRunner.StreamGit(ctx, root, consume, args...)
}

func waitLazyIdle(t *testing.T, m *Manager) {
	t.Helper()
	wstestutil.Wait(t, "lazy maintenance finished", func() (bool, string) {
		return !m.backfillRunning(), "manager backfill slot occupied"
	})
}

// requireLazyQuery proves the reply is independent of maintenance. A zero
// want means the caller must get an empty set and fall back to Git.
func requireLazyQuery(t *testing.T, ctx context.Context, m *Manager, root string, q wsrationale.CommitQuery, want wsrationale.CommitSet, held func(*lazyGateRunner)) *lazyGateRunner {
	t.Helper()
	r := &lazyGateRunner{g: newGate()}
	var got wsrationale.CommitSet
	var ok bool
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		got, ok, err = m.Source(r).Commits(ctx, root, q)
	}()
	defer func() {
		r.g.release()
		wstestutil.WaitSignal(t, "join foreground query", done)
	}()
	wstestutil.WaitSignal(t, "foreground reply before lazy maintenance release", done)
	if err != nil || ok != (want.Commits != nil) || !reflect.DeepEqual(got, want) {
		t.Fatalf("Commits(%+v) returned OIDs=%v truncatedAt=%d ok=%v err=%v, expected served=%v", q, hashes(got.Commits), got.TruncatedAt, ok, err, want.Commits != nil)
	}
	// Admission is synchronous. A missing trigger should fail immediately.
	if !m.backfillRunning() {
		t.Fatalf("Commits(%+v) returned without scheduling lazy maintenance", q)
	}
	wstestutil.WaitSignal(t, "lazy prepare reached second rev-parse", r.g.entered)
	held(r)
	r.g.release()
	waitLazyIdle(t, m)
	if n := r.resolves.Load(); n != 2 {
		t.Fatalf("HEAD resolutions=%d, want one query and one lazy check", n)
	}
	return r
}
