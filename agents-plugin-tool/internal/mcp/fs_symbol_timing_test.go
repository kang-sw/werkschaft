//go:build timing

package mcp

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// The (41)b gate: on a devenv-scale worktree, a warm fs.grep kind query whose
// definitions fill the page answers end to end in under 50 ms at p95.
//
// The fixture clones HEAD of this checkout (or WS_CODE_INDEX_TIMING_SOURCE)
// with --shared into a temp dir, so the source repository is only read. HOME,
// WS_CACHE_HOME and WS_CONFIG_HOME are temp dirs, so the code index DB and
// settings never touch the user's. Grammars come from a local verified Core98
// blob directory: WS_CODE_INDEX_TIMING_GRAMMAR_DIR, else the pinned
// gotreesitter module's grammar_blobs in the module cache. The injected
// manager's grammar source is a local TLS server that fails the test on any
// fetch, so nothing reaches the network.
//
// Run: go test -tags timing -run '^TestFSSymbolWarmDefinitionLatency$' -count=1 -timeout 30m -v ./internal/mcp

const (
	fsSymbolTimingSamples = 100
	fsSymbolTimingP95     = 50 * time.Millisecond
	// fsSymbolTimingWindow keeps every timed call well inside the index's
	// 2 s snapshot TTL after the refresh the round's priming call forced.
	fsSymbolTimingWindow   = 1500 * time.Millisecond
	fsSymbolTimingPerRound = 10
)

func fsSymbolTimingGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(fsSymbolGitEnv(os.Environ(), ""), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func fsSymbolTimingGrammarDir(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("WS_CODE_INDEX_TIMING_GRAMMAR_DIR"); dir != "" {
		return dir
	}
	return fsSymbolGrammarBlobDir(t)
}

func init() {
	// The timing overrides select inputs, not session state, so the shared
	// TestMain must not scrub them.
	inheritedWSEnvExemptions = append(inheritedWSEnvExemptions, "WS_CODE_INDEX_TIMING_SOURCE", "WS_CODE_INDEX_TIMING_GRAMMAR_DIR")
}

func TestFSSymbolWarmDefinitionLatency(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	src := os.Getenv("WS_CODE_INDEX_TIMING_SOURCE")
	if src == "" {
		src = fsSymbolTimingGit(t, cwd, "rev-parse", "--show-toplevel")
	}
	common := fsSymbolTimingGit(t, src, "rev-parse", "--path-format=absolute", "--git-common-dir")
	head := fsSymbolTimingGit(t, src, "rev-parse", "HEAD")
	grammars := fsSymbolTimingGrammarDir(t)

	isolateFSProviderEnv(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	clone := filepath.Join(t.TempDir(), "worktree")
	fsSymbolTimingGit(t, filepath.Dir(clone), "clone", "-q", "--no-checkout", "--shared", common, clone)
	fsSymbolTimingGit(t, clone, "-c", "advice.detachedHead=false", "checkout", "-q", "--detach", head)
	files := strings.Count(fsSymbolTimingGit(t, clone, "ls-files", "-z"), "\x00")
	indexPath := fsSymbolTimingGit(t, clone, "rev-parse", "--path-format=absolute", "--git-path", "index")

	useLeadProfile(t)
	s := NewServerWithOptions(ServerOptions{Root: clone, Version: "test"})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 900003, clone, nil))
	s.conversation, s.execCutover = "lead", "codex"
	fx := &fsFixture{t: t, s: s, root: clone, key: key}
	fsSymbolInjectManager(t, fx, nil)
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexGrammarLocalDir, grammars)

	queries := []string{"New", "Close", "Search", "Handle", "Parse", "Run", "Load", "Write"}
	kinds := []any{"fn", "method"}
	coldStart := time.Now()
	cold := fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": queries[0], "kind": kinds})
	coldTook := time.Since(coldStart)
	if cold.IndexStatus != "" || cold.TextCounted || len(cold.Rows) != fsSymbolDefaultLimit {
		t.Fatalf("cold index of %d files is not a healthy full page: status %q text_counted %v rows %d notes %q",
			files, cold.IndexStatus, cold.TextCounted, len(cold.Rows), cold.Notes)
	}

	var samples, primes []time.Duration
	for round := 0; len(samples) < fsSymbolTimingSamples; round++ {
		if round > 4*fsSymbolTimingSamples {
			t.Fatalf("only %d warm samples after %d rounds", len(samples), round)
		}
		// A new index mtime invalidates the snapshot, so the priming call
		// refreshes it and the calls below are warm hits within the TTL.
		stamp := time.Now().Add(time.Duration(round+1) * time.Second)
		if err := os.Chtimes(indexPath, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		primeStart := time.Now()
		prime := fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": queries[round%len(queries)], "kind": kinds})
		primes = append(primes, time.Since(primeStart))
		if prime.IndexStatus != "" || prime.TextCounted {
			t.Fatalf("priming round %d: status %q text_counted %v", round, prime.IndexStatus, prime.TextCounted)
		}
		for i := 0; i < fsSymbolTimingPerRound && len(samples) < fsSymbolTimingSamples; i++ {
			args := map[string]any{"path": ".", "pattern": queries[(round+i)%len(queries)], "kind": kinds}
			start := time.Now()
			if start.Sub(primeStart) > fsSymbolTimingWindow {
				break
			}
			text, failed := fx.call("fs.grep", args)
			took := time.Since(start)
			if failed || !strings.Contains(text, "text: not_counted}") || !strings.Contains(text, "/ text not counted\n") ||
				strings.Contains(text, "index_status:") {
				t.Fatalf("warm hit %v did not skip the text tier on a healthy index:\n%s", args, text[:min(len(text), 2000)])
			}
			samples = append(samples, took)
		}
	}
	slices.Sort(samples)
	slices.Sort(primes)
	pct := func(d []time.Duration, p float64) time.Duration {
		return d[max(0, int(math.Ceil(p*float64(len(d))))-1)]
	}
	p95 := pct(samples, 0.95)
	t.Logf("files=%d cold=%v prime p50=%v | warm n=%d p50=%v p95=%v max=%v", files, coldTook,
		pct(primes, 0.5), len(samples), pct(samples, 0.5), p95, samples[len(samples)-1])
	if p95 >= fsSymbolTimingP95 {
		t.Fatalf("warm definition query p95 %v, want < %v", p95, fsSymbolTimingP95)
	}
}
