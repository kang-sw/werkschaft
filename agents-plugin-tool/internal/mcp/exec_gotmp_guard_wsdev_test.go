//go:build wsdev

package mcp

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/pythonresolve"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// goTmpGuardHelperCacheEnv marks the helper run and names the guarded cache
// root. It avoids the WS_ prefix: this package's TestMain overrides
// WS_CACHE_HOME in every test binary, the helper included.
const goTmpGuardHelperCacheEnv = "MCP_TEST_GOTMP_GUARD_CACHE"

// goTmpGuardSeenPrefix prefixes the helper's report of the GOTMPDIR it got.
const goTmpGuardSeenPrefix = "GOTMPDIR_SEEN="

// TestExecGoTmpDirGuardedFS ((8146)): a go test binary launched through ws
// exec with the env a real Hosted launch produces (devPrepareLaunch's per-job
// GOTMPDIR, ExitDir laid out as in production under the guarded cache root)
// roots its t.TempDir() fs fixtures somewhere the fs cache guard accepts. The
// pre-relocation <cache>/dashboard/exec-exits/gotmp/<id> layout fails it.
func TestExecGoTmpDirGuardedFS(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}
	fx, cache := newGoTmpGuardExecFixture(t)

	text, isErr := fx.call("exec.run", map[string]any{
		"exe":   os.Args[0],
		"args":  []string{"-test.run=^TestExecGoTmpDirGuardedFSHelper$", "-test.count=1"},
		"env":   map[string]any{goTmpGuardHelperCacheEnv: cache},
		"async": true,
	})
	if isErr {
		t.Fatalf("launch helper: %s", text)
	}
	id := lineValue(t, execIDLine, text)
	wstestutil.Wait(t, "the helper job exits", func() (bool, string) {
		text, isErr = fx.call("exec.tail", map[string]any{"exec_id": id, "bytes": 65536})
		return !isErr && strings.Contains(text, "status: exited"), text
	})
	if !strings.Contains(text, "status: exited 0") {
		t.Fatalf("helper failed:\n%s", text)
	}
	seen := ""
	for sc := bufio.NewScanner(strings.NewReader(text)); sc.Scan(); {
		if v, ok := strings.CutPrefix(strings.TrimRight(sc.Text(), "\r"), goTmpGuardSeenPrefix); ok {
			seen = v
		}
	}
	if seen == "" || !filepath.IsAbs(seen) || filepath.Base(seen) != id {
		t.Fatalf("helper GOTMPDIR %q is not the Hosted per-job directory for %s:\n%s", seen, id, text)
	}
	if rel, err := filepath.Rel(wstestutil.CanonicalPath(cache), wstestutil.CanonicalPath(seen)); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("per-job GOTMPDIR %s lies beneath the guarded cache root %s", seen, cache)
	}
	wstestutil.Wait(t, "the per-job GOTMPDIR is removed after the job exits", func() (bool, string) {
		_, err := os.Lstat(seen)
		return os.IsNotExist(err), fmt.Sprintf("lstat: %v", err)
	})
}

// TestExecGoTmpDirGuardedFSHelper is TestExecGoTmpDirGuardedFS's child: it
// runs only inside that test's Hosted job.
func TestExecGoTmpDirGuardedFSHelper(t *testing.T) {
	cache := os.Getenv(goTmpGuardHelperCacheEnv)
	if cache == "" {
		t.Skip("helper for TestExecGoTmpDirGuardedFS")
	}
	gotmp := os.Getenv("GOTMPDIR")
	if gotmp == "" {
		t.Fatal("the Hosted launch set no GOTMPDIR")
	}
	// Go 1.23's testing package ignores GOTMPDIR for t.TempDir; point its
	// platform temp variables at the received directory for compatibility.
	t.Setenv("TMPDIR", gotmp)
	t.Setenv("TMP", gotmp)
	t.Setenv("TEMP", gotmp)
	// The parent parses stdout, which a passing helper prints too.
	fmt.Println(goTmpGuardSeenPrefix + gotmp)
	fx := newFSFixtureWithEnv(t, "codex", parallelTestEnv(t, "WS_CACHE_HOME="+cache))
	if rel, err := filepath.Rel(gotmp, fx.root); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("t.TempDir() %s is not under GOTMPDIR %s", fx.root, gotmp)
	}
	fx.s.fileWrites = &FileWriteSession{Root: fx.root, Authority: wsfs.AuthorityFull}
	if text, failed := rawCorrelatedToolCall(t, fx.s, "fs.write", "gotmp-probe", map[string]any{"path": "probe.txt", "content": "needle\n", "session_key": fx.key}); failed || strings.Contains(text, "protected") {
		t.Fatalf("fs.write: %v %s", failed, text)
	}
	if text, failed := fx.call("fs.read", map[string]any{"path": "probe.txt"}); failed || !strings.Contains(text, "needle") {
		t.Fatalf("fs.read: %v %s", failed, text)
	}
	if text, failed := fx.call("fs.grep", map[string]any{"pattern": "needle", "path": "."}); failed || !strings.Contains(text, "probe.txt") {
		t.Fatalf("fs.grep: %v %s", failed, text)
	}
}

// newGoTmpGuardExecFixture is newHostedExecFixture with ExitDir at
// <cache>/dashboard/exec-exits as the daemon lays it out, where <cache> is
// the WS_CACHE_HOME the fs cache guard protects. It returns that cache root.
func newGoTmpGuardExecFixture(t *testing.T) (*hostedExecFixture, string) {
	t.Helper()
	python, _, err := pythonresolve.ResolveWithDeadline(runtime.GOOS, os.Getenv, nil, wstestutil.WaitDeadline(t))
	if err != nil {
		t.Fatalf("the hosted exec tests need python3 for the session holder: %v", err)
	}
	useLeadProfile(t)
	t.Setenv(wsagent.EnvPermissionLevel, "")
	// An inherited GOTMPDIR (a ws exec job running this test) is a caller-set
	// value the Hosted launch would keep; clear it so the launch injects its
	// own per-job directory.
	t.Setenv("GOTMPDIR", "")
	root := t.TempDir()
	mustWrite(t, root, "README.md", "x\n")
	initGit(t, root)
	raw := filepath.Join(t.TempDir(), "cache")
	if err := os.MkdirAll(raw, 0o755); err != nil {
		t.Fatal(err)
	}
	cache, err := wsstate.CacheRoot(wsstate.Options{CacheHome: raw})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WS_CACHE_HOME", cache)
	dash, err := wsdashboard.Dir(cache)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	m := wsholdertest.New(wsholder.Options{Dir: filepath.Join(state, wsholder.DirName), Python: python})
	store, err := execjob.OpenHostedStore(filepath.Join(state, "exec-jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	sessions := &execTestSessions{seen: map[string]bool{}}
	exits := filepath.Join(dash, "exec-exits")
	cleanupGoTmpRoot(t, exits)
	hosted, err := execjob.NewHosted(execjob.HostedOptions{Holders: m, Store: store, Sessions: sessions, ExitDir: exits})
	if err != nil {
		t.Fatal(err)
	}
	m.AddSink(hosted)
	hosted.Start()
	t.Cleanup(func() {
		for _, h := range m.List().Holders {
			_ = m.Stop(h.ID)
		}
		_ = hosted.Close()
		m.Close()
	})
	s := NewServer(root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, s, 900001, root, nil))
	s.exec, s.conversation = func() *execjob.Hosted { return hosted }, "lead"
	return &hostedExecFixture{t: t, s: s, root: root, key: key, hosted: hosted, manager: m, sessions: sessions}, cache
}

// cleanupGoTmpRoot removes, after the Hosted registered later has closed, the
// <os.TempDir()>/ws-gotmp-<hash of exits> root that NewHosted creates (the
// derivation of execjob devGoTmpRoots). The name hashes this test's unique
// ExitDir, so a root absent now is this test's own; a pre-existing one, or a
// non-directory, is left alone.
func cleanupGoTmpRoot(t *testing.T, exits string) {
	t.Helper()
	key := filepath.Clean(exits)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(key))
	root := filepath.Join(filepath.Clean(os.TempDir()), "ws-gotmp-"+hex.EncodeToString(sum[:])[:12])
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		return
	}
	t.Cleanup(func() {
		if info, err := os.Lstat(root); err == nil && info.IsDir() {
			_ = os.RemoveAll(root)
		}
	})
}
