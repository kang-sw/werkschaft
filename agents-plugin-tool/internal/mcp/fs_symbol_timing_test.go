//go:build timing

package mcp

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The (41)b gate: on a devenv-scale worktree, a warm code.symbols query whose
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
// Optional inputs (the timing-tagged init below exempts them from the shared
// TestMain's WS_* scrub):
//
//	WS_CODE_INDEX_TIMING_SOURCE       repository whose HEAD is cloned (default: this checkout)
//	WS_CODE_INDEX_TIMING_GRAMMAR_DIR  local Core98 grammar blob directory
//	WS_CODE_INDEX_TIMING_QUERIES      comma-separated code.symbols patterns (RE2) timed instead of the default selection
//	WS_CODE_INDEX_TIMING_KINDS        comma-separated code.symbols kinds (default fn,method)
//	WS_CODE_INDEX_TIMING_P95          p95 gate as a Go duration (default 50ms)
//
// Default query selection: after the cold seed, the isolated index DB is read
// (read-only SQL) for the 3-rune name prefixes with at least
// fsSymbolDefaultLimit definitions of the selected kinds in this worktree.
// Ordered by hit count, then prefix, the picks sit at fsSymbolTimingQuantiles
// (the heaviest prefix down to the median), so the cohort is neither one
// outlier nor a rare best case. The legacy Go patterns are kept ahead of the
// discovered prefixes only when Go contributes the most selected-kind
// definitions and the pattern itself fills a page, so devenv runs stay
// comparable with earlier measurements while other repos time discovered
// prefixes only. Without a kinds override and no eligible prefix, the kinds
// fall back to def. Every timed query must skip the text tier.
//
// The log reports the exact inputs (source, HEAD, grammar dir, kinds,
// queries with their origin), p50/p95, the Manager.FallbackCounts() delta and
// the wsstate.FileIOTotal() delta. That counter is wrapper-only and
// process-wide: it counts wsstate-wrapped file operations (such as the warm
// HEAD stats), never SQLite or git I/O.
//
// Run: go test -tags timing -run '^TestFSSymbolWarmDefinitionLatency$' -count=1 -timeout 30m -v ./internal/mcp
// e.g. WS_CODE_INDEX_TIMING_KINDS=fn,method,type WS_CODE_INDEX_TIMING_P95=80ms go test ...

const (
	fsSymbolTimingSamples    = 100
	fsSymbolTimingDefaultP95 = 50 * time.Millisecond
	// fsSymbolTimingWindow keeps every timed call well inside the index's
	// 2 s snapshot TTL after the refresh the round's priming call forced.
	fsSymbolTimingWindow   = 1500 * time.Millisecond
	fsSymbolTimingPerRound = 10
	// fsSymbolTimingPrefixRunes is the discovered prefix length: the
	// trigram index's shortest indexed substring.
	fsSymbolTimingPrefixRunes = 3

	fsSymbolTimingSourceEnv  = "WS_CODE_INDEX_TIMING_SOURCE"
	fsSymbolTimingGrammarEnv = "WS_CODE_INDEX_TIMING_GRAMMAR_DIR"
	fsSymbolTimingQueriesEnv = "WS_CODE_INDEX_TIMING_QUERIES"
	fsSymbolTimingKindsEnv   = "WS_CODE_INDEX_TIMING_KINDS"
	fsSymbolTimingP95Env     = "WS_CODE_INDEX_TIMING_P95"
)

// fsSymbolTimingLegacyQueries are the broad Go patterns earlier devenv
// measurements used; they are retained only on Go-dominant indexes.
var fsSymbolTimingLegacyQueries = []string{"New", "Close", "Search", "Handle", "Parse", "Run", "Load", "Write"}

var fsSymbolTimingDefaultKinds = []string{"fn", "method"}

// fsSymbolTimingQuantiles place the discovered picks in the eligible
// prefixes ordered by hit count descending.
var fsSymbolTimingQuantiles = []float64{0, 0.125, 0.25, 0.5}

func init() {
	// The timing overrides select inputs, not session state, so the shared
	// TestMain must not scrub them.
	inheritedWSEnvExemptions = append(inheritedWSEnvExemptions, fsSymbolTimingSourceEnv, fsSymbolTimingGrammarEnv,
		fsSymbolTimingQueriesEnv, fsSymbolTimingKindsEnv, fsSymbolTimingP95Env)
}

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
	if dir := os.Getenv(fsSymbolTimingGrammarEnv); dir != "" {
		return dir
	}
	return fsSymbolGrammarBlobDir(t)
}

// fsSymbolTimingInputs are the env-selected measurement inputs.
type fsSymbolTimingInputs struct {
	queries []string // nil selects legacy + discovered queries
	kinds   []string // nil selects fsSymbolTimingDefaultKinds
	p95     time.Duration
}

func fsSymbolTimingInputsFromEnv(getenv func(string) string) (fsSymbolTimingInputs, error) {
	in := fsSymbolTimingInputs{p95: fsSymbolTimingDefaultP95}
	var err error
	if in.queries, err = fsSymbolTimingList(getenv, fsSymbolTimingQueriesEnv); err != nil {
		return in, err
	}
	if in.kinds, err = fsSymbolTimingList(getenv, fsSymbolTimingKindsEnv); err != nil {
		return in, err
	}
	if raw := getenv(fsSymbolTimingP95Env); raw != "" {
		d, err := time.ParseDuration(strings.TrimSpace(raw))
		if err != nil {
			return in, fmt.Errorf("%s=%q: %v", fsSymbolTimingP95Env, raw, err)
		}
		if d <= 0 {
			return in, fmt.Errorf("%s=%q: must be positive", fsSymbolTimingP95Env, raw)
		}
		in.p95 = d
	}
	return in, nil
}

// fsSymbolTimingList parses a comma-separated env list: entries are trimmed,
// an empty entry is an error, and repeats are dropped in order.
func fsSymbolTimingList(getenv func(string) string, name string) ([]string, error) {
	raw := getenv(name)
	if raw == "" {
		return nil, nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("%s=%q: empty entry", name, raw)
		}
		if !slices.Contains(out, part) {
			out = append(out, part)
		}
	}
	return out, nil
}

// fsSymbolTimingPrefix is one name prefix and its definition count.
type fsSymbolTimingPrefix struct {
	prefix string
	hits   int
}

// fsSymbolTimingPickPrefixes keeps the fsSymbolTimingPrefixRunes-rune
// identifier prefixes (letters, digits, '_': never RE2 metacharacters) with at
// least minHits definitions, orders them by hits descending then prefix, and
// returns the distinct entries at fsSymbolTimingQuantiles.
func fsSymbolTimingPickPrefixes(counts []fsSymbolTimingPrefix, minHits int) []fsSymbolTimingPrefix {
	var eligible []fsSymbolTimingPrefix
	for _, c := range counts {
		if c.hits >= minHits && utf8.RuneCountInString(c.prefix) == fsSymbolTimingPrefixRunes && fsSymbolTimingIdent(c.prefix) {
			eligible = append(eligible, c)
		}
	}
	slices.SortFunc(eligible, func(a, b fsSymbolTimingPrefix) int {
		if a.hits != b.hits {
			return b.hits - a.hits
		}
		return strings.Compare(a.prefix, b.prefix)
	})
	var picks []fsSymbolTimingPrefix
	for _, q := range fsSymbolTimingQuantiles {
		i := int(q * float64(len(eligible)))
		if i >= len(eligible) || (len(picks) > 0 && picks[len(picks)-1].prefix == eligible[i].prefix) {
			continue
		}
		picks = append(picks, eligible[i])
	}
	return picks
}

func fsSymbolTimingIdent(s string) bool {
	for _, r := range s {
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// fsSymbolTimingDiscover reads the fixture's isolated code index read-only:
// the per-prefix definition counts of kinds in its single worktree (at least
// fsSymbolDefaultLimit, so a pick fills a page) and the language contributing
// the most such definitions. A kinds list containing def selects every kind.
func fsSymbolTimingDiscover(t *testing.T, fx *fsFixture, kinds []string) ([]fsSymbolTimingPrefix, string) {
	t.Helper()
	db, worktree := fsSymbolTimingOpenIndex(t, fx)
	defer db.Close()
	filter, args := "", []any{worktree}
	if !slices.Contains(kinds, "def") {
		filter = " AND s.kind IN (" + strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + ")"
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	const scoped = ` FROM worktree_files wf
JOIN symbols s ON s.blob_oid = wf.blob_oid AND s.parser_version = wf.parser_version
WHERE wf.worktree_id = ?`

	var counts []fsSymbolTimingPrefix
	rows, err := db.Query(fmt.Sprintf(`SELECT substr(s.name, 1, %d), COUNT(*)`, fsSymbolTimingPrefixRunes)+scoped+filter+
		` GROUP BY 1 HAVING COUNT(*) >= ?`, append(slices.Clone(args), fsSymbolDefaultLimit)...)
	if err != nil {
		t.Fatalf("read prefix counts: %v", err)
	}
	for rows.Next() {
		var c fsSymbolTimingPrefix
		if err := rows.Scan(&c.prefix, &c.hits); err != nil {
			t.Fatal(err)
		}
		counts = append(counts, c)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	var lang string
	err = db.QueryRow(`SELECT b.lang FROM worktree_files wf
JOIN symbols s ON s.blob_oid = wf.blob_oid AND s.parser_version = wf.parser_version
JOIN blobs b ON b.blob_oid = s.blob_oid AND b.parser_version = s.parser_version
WHERE wf.worktree_id = ?`+filter+` GROUP BY b.lang ORDER BY COUNT(*) DESC, b.lang LIMIT 1`, args...).Scan(&lang)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("read dominant language: %v", err)
	}
	return counts, lang
}

// fsSymbolTimingOpenIndex opens the fixture's isolated code index store
// read-only and returns it with the id of its single worktree.
func fsSymbolTimingOpenIndex(t *testing.T, fx *fsFixture) (*sql.DB, int64) {
	t.Helper()
	state := fx.s.stateOptions()
	state.Env = fsSymbolGitEnv(fx.s.environ(), "")
	layout, _, _, err := wsstate.NewManager(state).Resolve(fx.root)
	if err != nil {
		t.Fatalf("resolve layout of %s: %v", fx.root, err)
	}
	// The isolated cache holds only the store this binary wrote, whatever
	// its versioned file name.
	paths, err := filepath.Glob(filepath.Join(layout.SharedDir, "code-index*.sqlite"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("code index store under %s: %v %v", layout.SharedDir, paths, err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(paths[0])+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)")
	if err != nil {
		t.Fatal(err)
	}

	var ids []int64
	rows, err := db.Query(`SELECT id FROM worktrees`)
	if err != nil {
		db.Close()
		t.Fatalf("read worktrees: %v", err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			db.Close()
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil || len(ids) != 1 {
		db.Close()
		t.Fatalf("isolated index worktrees: %v %v", ids, err)
	}
	return db, ids[0]
}

// fsSymbolTimingBench is a seeded, isolated code.symbols fixture over
// one worktree with its timed query selection. Cohorts (warm today; later
// post-edit and post-idle) measure against it.
type fsSymbolTimingBench struct {
	t         *testing.T
	fx        *fsFixture
	m         *wscodeindex.Manager
	indexPath string
	files     int

	seed            string
	seedTook        time.Duration
	seedIO          int64
	seedTextCounted bool

	kinds         []string
	kindsFallback bool
	lang          string
	override      bool
	legacy        []string // retained legacy queries
	dropped       []string // legacy queries considered but not filling a page
	discovered    []fsSymbolTimingPrefix
	queries       []string // timed, in rotation order
	// outline makes queries root-relative file paths timed as outlines
	// (no pattern, default kind and limit) instead of patterns.
	outline bool
}

func fsSymbolTimingIsolate(t *testing.T) {
	t.Helper()
	isolateFSProviderEnv(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
}

// newFSSymbolTimingBench serves code.symbols for the committed worktree root
// through a no-fetch manager, seeds the index cold, and selects the timed
// kinds and queries. The caller isolates the environment first.
func newFSSymbolTimingBench(t *testing.T, root, grammars string, in fsSymbolTimingInputs) *fsSymbolTimingBench {
	t.Helper()
	b := &fsSymbolTimingBench{t: t}
	b.files = strings.Count(fsSymbolTimingGit(t, root, "ls-files", "-z"), "\x00")
	b.indexPath = fsSymbolTimingGit(t, root, "rev-parse", "--path-format=absolute", "--git-path", "index")

	b.serve(root, grammars)

	b.kinds = in.kinds
	if b.kinds == nil {
		b.kinds = fsSymbolTimingDefaultKinds
	}
	b.seed = fsSymbolTimingLegacyQueries[0]
	if in.queries != nil {
		b.seed = in.queries[0]
	}
	io := wsstate.FileIOTotal()
	start := time.Now()
	cold := fsSymbolCall(t, b.fx, b.args(b.seed))
	b.seedTook, b.seedIO, b.seedTextCounted = time.Since(start), wsstate.FileIOTotal()-io, cold.TextCounted
	if cold.IndexStatus != "" {
		t.Fatalf("cold index of %d files is not healthy: status %q notes %q", b.files, cold.IndexStatus, cold.Notes)
	}

	counts, lang := fsSymbolTimingDiscover(t, b.fx, b.kinds)
	b.discovered = fsSymbolTimingPickPrefixes(counts, fsSymbolDefaultLimit)
	if len(b.discovered) == 0 && in.kinds == nil {
		b.kinds, b.kindsFallback = []string{"def"}, true
		counts, lang = fsSymbolTimingDiscover(t, b.fx, b.kinds)
		b.discovered = fsSymbolTimingPickPrefixes(counts, fsSymbolDefaultLimit)
	}
	b.lang = lang

	if in.queries != nil {
		b.override = true
		b.queries = in.queries
	} else {
		if len(b.discovered) == 0 {
			t.Fatalf("no %d-rune name prefix has >= %d definitions of kinds %v; set %s or %s",
				fsSymbolTimingPrefixRunes, fsSymbolDefaultLimit, b.kinds, fsSymbolTimingQueriesEnv, fsSymbolTimingKindsEnv)
		}
		if lang == "go" {
			for _, q := range fsSymbolTimingLegacyQueries {
				if b.fillsPage(q) {
					b.legacy = append(b.legacy, q)
				} else {
					b.dropped = append(b.dropped, q)
				}
			}
		}
		b.queries = slices.Clone(b.legacy)
		for _, p := range b.discovered {
			if !slices.Contains(b.queries, p.prefix) {
				b.queries = append(b.queries, p.prefix)
			}
		}
	}
	for _, q := range b.queries {
		if !slices.Contains(b.legacy, q) && !b.fillsPage(q) {
			t.Fatalf("query %q with kinds %v does not fill a page from definitions alone", q, b.kinds)
		}
	}
	return b
}

// serve starts the bench's server for root with a no-fetch manager reading
// grammars from the local directory.
func (b *fsSymbolTimingBench) serve(root, grammars string) {
	t := b.t
	useLeadProfile(t)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test"})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 900003, root, nil))
	s.conversation, s.execCutover = "lead", "codex"
	b.fx = &fsFixture{t: t, s: s, root: root, key: key}
	fsSymbolInjectManager(t, b.fx, nil)
	fsSymbolSetConfig(t, b.fx, wsconfig.ItemCodeIndexGrammarLocalDir, grammars)
	s.codeIndexMu.Lock()
	b.m = s.codeIndex
	s.codeIndexMu.Unlock()
}

func (b *fsSymbolTimingBench) args(pattern string) map[string]any {
	if b.outline {
		return map[string]any{"path": pattern}
	}
	kinds := make([]any, len(b.kinds))
	for i, k := range b.kinds {
		kinds[i] = k
	}
	return map[string]any{"path": ".", "pattern": pattern, "kind": kinds}
}

// fillsPage reports whether pattern answers a healthy page from definitions
// alone, skipping the text tier.
func (b *fsSymbolTimingBench) fillsPage(pattern string) bool {
	out := fsSymbolCall(b.t, b.fx, b.args(pattern))
	if out.IndexStatus != "" {
		b.t.Fatalf("probe %q: index status %q notes %q", pattern, out.IndexStatus, out.Notes)
	}
	return !out.TextCounted && len(out.Rows) > 0
}

// logSelection reports the exact kinds and queries and where they came from.
func (b *fsSymbolTimingBench) logSelection() {
	disc := make([]string, len(b.discovered))
	for i, p := range b.discovered {
		disc[i] = fmt.Sprintf("%s(%d)", p.prefix, p.hits)
	}
	b.t.Logf("files=%d seed=%q cold=%v seed_text_counted=%v seed_file_io(wrapper-only)=%d",
		b.files, b.seed, b.seedTook, b.seedTextCounted, b.seedIO)
	b.t.Logf("kinds=%v kinds_fallback_to_def=%v dominant_lang=%q override=%v queries=%q legacy_retained=%q legacy_dropped=%q discovered(hits)=%v",
		b.kinds, b.kindsFallback, b.lang, b.override, b.queries, b.legacy, b.dropped, disc)
	b.t.Logf("refresh phases=%+v", b.m.RefreshPhaseStats())
}

// fsSymbolTimingCohort is one measured set of warm calls.
type fsSymbolTimingCohort struct {
	name           string
	samples        []time.Duration // sorted
	primes         []time.Duration // sorted
	fileIO, primIO int64           // wsstate.FileIOTotal deltas over timed / priming calls
	fallbacks      map[string]uint64
}

// measureWarm times n warm hits. Each round moves the git index mtime, so
// the round's priming call refreshes the snapshot and the calls starting
// within fsSymbolTimingWindow of it are warm hits inside the TTL.
func (b *fsSymbolTimingBench) measureWarm(n int) fsSymbolTimingCohort {
	t := b.t
	c := fsSymbolTimingCohort{name: "warm"}
	before := b.m.FallbackCounts()
	for round := 0; len(c.samples) < n; round++ {
		if round > 4*n {
			t.Fatalf("only %d warm samples after %d rounds", len(c.samples), round)
		}
		stamp := time.Now().Add(time.Duration(round+1) * time.Second)
		if err := os.Chtimes(b.indexPath, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		io := wsstate.FileIOTotal()
		primeStart := time.Now()
		prime := fsSymbolCall(t, b.fx, b.args(b.queries[round%len(b.queries)]))
		c.primes = append(c.primes, time.Since(primeStart))
		c.primIO += wsstate.FileIOTotal() - io
		if prime.IndexStatus != "" || prime.TextCounted {
			t.Fatalf("priming round %d: status %q text_counted %v", round, prime.IndexStatus, prime.TextCounted)
		}
		for i := 0; i < fsSymbolTimingPerRound && len(c.samples) < n; i++ {
			args := b.args(b.queries[(round+i)%len(b.queries)])
			io := wsstate.FileIOTotal()
			start := time.Now()
			if start.Sub(primeStart) > fsSymbolTimingWindow {
				break
			}
			text, failed := b.fx.call("code.symbols", args)
			took := time.Since(start)
			c.fileIO += wsstate.FileIOTotal() - io
			if failed || !strings.Contains(text, "text: not_counted}") || !strings.Contains(text, "/ text not counted\n") ||
				strings.Contains(text, "index_status:") {
				t.Fatalf("warm hit %v did not skip the text tier on a healthy index:\n%s", args, text[:min(len(text), 2000)])
			}
			c.samples = append(c.samples, took)
		}
	}
	c.fallbacks = fsSymbolTimingCountsDelta(before, b.m.FallbackCounts())
	slices.Sort(c.samples)
	slices.Sort(c.primes)
	return c
}

func fsSymbolTimingCountsDelta(before, after map[string]uint64) map[string]uint64 {
	out := map[string]uint64{}
	for k, v := range after {
		if d := v - before[k]; d > 0 {
			out[k] = d
		}
	}
	return out
}

func fsSymbolTimingPct(d []time.Duration, p float64) time.Duration {
	return d[max(0, int(math.Ceil(p*float64(len(d))))-1)]
}

func (c fsSymbolTimingCohort) p95() time.Duration { return fsSymbolTimingPct(c.samples, 0.95) }

func (c fsSymbolTimingCohort) log(t *testing.T, m *wscodeindex.Manager) {
	t.Helper()
	t.Logf("%s: n=%d p50=%v p95=%v max=%v | prime n=%d p50=%v | file_io(wrapper-only, process-wide) timed=%d (%.2f/call) primes=%d | fallbacks delta=%v total=%v",
		c.name, len(c.samples), fsSymbolTimingPct(c.samples, 0.5), c.p95(), c.samples[len(c.samples)-1],
		len(c.primes), fsSymbolTimingPct(c.primes, 0.5), c.fileIO, float64(c.fileIO)/float64(len(c.samples)), c.primIO,
		c.fallbacks, m.FallbackCounts())
	t.Logf("%s: refresh phases total=%+v", c.name, m.RefreshPhaseStats())
}

// fsSymbolTimingSourceClone reads the env inputs, resolves the source
// repository (WS_CODE_INDEX_TIMING_SOURCE or this checkout), its HEAD and the
// grammar directory, isolates the environment, and clones that HEAD with
// --shared into a fresh temp worktree, so the source is only read.
func fsSymbolTimingSourceClone(t *testing.T) (in fsSymbolTimingInputs, src, head, clone, grammars string) {
	t.Helper()
	in, err := fsSymbolTimingInputsFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	src = os.Getenv(fsSymbolTimingSourceEnv)
	if src == "" {
		src = fsSymbolTimingGit(t, cwd, "rev-parse", "--show-toplevel")
	}
	common := fsSymbolTimingGit(t, src, "rev-parse", "--path-format=absolute", "--git-common-dir")
	head = fsSymbolTimingGit(t, src, "rev-parse", "HEAD")
	grammars = fsSymbolTimingGrammarDir(t)

	fsSymbolTimingIsolate(t)
	clone = filepath.Join(t.TempDir(), "worktree")
	fsSymbolTimingGit(t, filepath.Dir(clone), "clone", "-q", "--no-checkout", "--shared", common, clone)
	fsSymbolTimingGit(t, clone, "-c", "advice.detachedHead=false", "checkout", "-q", "--detach", head)
	return in, src, head, clone, grammars
}

// The outline gate: a warm single-file outline (no pattern; kind def and
// limit 100 by default; no text tier) of a devenv-scale worktree answers end
// to end within the warm definition gate (WS_CODE_INDEX_TIMING_P95, default
// 50 ms at p95). The warm definition reference is p95 24.52 ms on the Home
// Mac (261225-feat-code-index-warm-refresh-and-win-v3-verify Result, at
// becdac93e9), so the default gate leaves about 2x headroom for an outline
// that hydrates up to 100 rows instead of 20. Benchmark 7683 measured the
// pre-split outline at 215 ms (limit 10) and 1,725 ms (limit 50).
//
// The timed files are the worktree's files with the most indexed
// definitions, taken at fsSymbolTimingQuantiles of that order, so the
// cohort spans a full 100-row page down to a median file.
//
// Run: go test -tags timing -run '^TestFSSymbolWarmOutlineLatency$' -count=1 -timeout 30m -v ./internal/mcp
func TestFSSymbolWarmOutlineLatency(t *testing.T) {
	in, src, head, clone, grammars := fsSymbolTimingSourceClone(t)
	b := &fsSymbolTimingBench{t: t, outline: true}
	b.files = strings.Count(fsSymbolTimingGit(t, clone, "ls-files", "-z"), "\x00")
	b.indexPath = fsSymbolTimingGit(t, clone, "rev-parse", "--path-format=absolute", "--git-path", "index")
	b.serve(clone, grammars)

	// The cold seed indexes the whole worktree through a root outline.
	b.seed = "."
	start := time.Now()
	cold := fsSymbolCall(t, b.fx, map[string]any{"path": b.seed, "limit": 1})
	b.seedTook = time.Since(start)
	if cold.IndexStatus != "" || cold.TextCounted {
		t.Fatalf("cold outline of %d files: status %q text_counted %v notes %q", b.files, cold.IndexStatus, cold.TextCounted, cold.Notes)
	}

	db, worktree := fsSymbolTimingOpenIndex(t, b.fx)
	rows, err := db.Query(`SELECT wf.path, COUNT(*) FROM worktree_files wf
JOIN symbols s ON s.blob_oid = wf.blob_oid AND s.parser_version = wf.parser_version
WHERE wf.worktree_id = ? GROUP BY wf.path ORDER BY COUNT(*) DESC, wf.path`, worktree)
	if err != nil {
		db.Close()
		t.Fatalf("read per-file definition counts: %v", err)
	}
	var files []fsSymbolTimingPrefix
	for rows.Next() {
		var f fsSymbolTimingPrefix
		if err := rows.Scan(&f.prefix, &f.hits); err != nil {
			db.Close()
			t.Fatal(err)
		}
		files = append(files, f)
	}
	if err := errors.Join(rows.Close(), db.Close()); err != nil || len(files) == 0 {
		t.Fatalf("per-file definition counts: %d files, %v", len(files), err)
	}
	var picks []string
	for _, q := range fsSymbolTimingQuantiles {
		if f := files[int(q*float64(len(files)))]; !slices.Contains(picks, f.prefix) {
			picks = append(picks, f.prefix)
			b.discovered = append(b.discovered, f)
		}
	}
	b.queries = picks
	for _, p := range picks {
		out := fsSymbolCall(t, b.fx, b.args(p))
		if out.IndexStatus != "" || out.TextCounted || len(out.Rows) == 0 || !slices.Equal(out.Files, []string{p}) {
			t.Fatalf("outline %s: status %q text_counted %v rows %d files %q", p, out.IndexStatus, out.TextCounted, len(out.Rows), out.Files)
		}
	}

	t.Logf("inputs: source=%s head=%s grammars=%s p95_gate=%v samples=%d", src, head, grammars, in.p95, fsSymbolTimingSamples)
	disc := make([]string, len(b.discovered))
	for i, f := range b.discovered {
		disc[i] = fmt.Sprintf("%s(%d defs)", f.prefix, f.hits)
	}
	t.Logf("files=%d cold_seed=%v outline files=%v", b.files, b.seedTook, disc)
	t.Logf("refresh phases=%+v", b.m.RefreshPhaseStats())
	warm := b.measureWarm(fsSymbolTimingSamples)
	warm.name = "warm outline"
	warm.log(t, b.m)
	if p95 := warm.p95(); p95 >= in.p95 {
		t.Fatalf("warm single-file outline p95 %v, want < %v", p95, in.p95)
	}
}

func TestFSSymbolWarmDefinitionLatency(t *testing.T) {
	in, src, head, clone, grammars := fsSymbolTimingSourceClone(t)
	b := newFSSymbolTimingBench(t, clone, grammars, in)
	t.Logf("inputs: source=%s head=%s grammars=%s p95_gate=%v samples=%d", src, head, grammars, in.p95, fsSymbolTimingSamples)
	b.logSelection()
	warm := b.measureWarm(fsSymbolTimingSamples)
	warm.log(t, b.m)
	if p95 := warm.p95(); p95 >= in.p95 {
		t.Fatalf("warm definition query p95 %v, want < %v", p95, in.p95)
	}
}

// The short-page cohort: a warm code.symbols whose definitions do not fill the
// page also runs the text tier, which must finish inside
// wscodeindex.TextTimeLimit. Every call must be healthy, count text, and carry
// neither the row cap note nor the time limit note; over this repository it
// must be narrowed too. Latencies are reported, never gated: the whole call has
// no limit of its own, and the p95 gate above is for pages that skip text.
//
// A small Go file declaring every queried name is committed to the clone, so
// any WS_CODE_INDEX_TIMING_SOURCE answers the same queries.
//
// Run: go test -tags timing -run '^TestFSSymbolWarmShortPageLatency$' -count=1 -timeout 30m -v ./internal/mcp

const (
	fsSymbolTimingShortSamples = 20 // per query
	fsSymbolTimingShortFile    = "ws_short_page_probe/probe.go"
)

var fsSymbolTimingShortNames = []string{"ServedAll", "LowerBoundNote", "WithUsageFailures", "parseFailureNote", "trigramSafe"}

// fsSymbolTimingShortQueries are the two-way and the five-way alternation.
func fsSymbolTimingShortQueries() []string {
	return []string{strings.Join(fsSymbolTimingShortNames[:2], "|"), strings.Join(fsSymbolTimingShortNames, "|")}
}

// fsSymbolTimingAddShortFile commits the file declaring every queried name.
func fsSymbolTimingAddShortFile(t *testing.T, root string) {
	t.Helper()
	src := "package probe\n\ntype T struct{}\n"
	for i, name := range fsSymbolTimingShortNames {
		src += fmt.Sprintf("\nfunc %s%s() {}\n", []string{"", "(T) "}[i%2], name)
	}
	mustWrite(t, root, fsSymbolTimingShortFile, src)
	fsSymbolTimingGit(t, root, "add", "-f", "--", fsSymbolTimingShortFile)
	fsSymbolTimingGit(t, root, "-c", "user.name=ws", "-c", "user.email=ws@example.invalid", "-c", "commit.gpgsign=false",
		"commit", "-q", "--no-verify", "-m", "short page probe")
}

// newFSSymbolTimingShortBench serves root, whose probe file is committed, and
// warms the index with an outline, which has no text tier.
func newFSSymbolTimingShortBench(t *testing.T, root, grammars string) *fsSymbolTimingBench {
	t.Helper()
	b := &fsSymbolTimingBench{t: t, kinds: fsSymbolTimingDefaultKinds, seed: fsSymbolTimingShortFile}
	b.files = strings.Count(fsSymbolTimingGit(t, root, "ls-files", "-z"), "\x00")
	b.indexPath = fsSymbolTimingGit(t, root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	b.serve(root, grammars)
	start := time.Now()
	cold := fsSymbolCall(t, b.fx, map[string]any{"path": b.seed})
	b.seedTook = time.Since(start)
	if cold.IndexStatus != "" || len(cold.Rows) < len(fsSymbolTimingShortNames) {
		t.Fatalf("cold index of %d files: status %q rows %d notes %q", b.files, cold.IndexStatus, len(cold.Rows), cold.Notes)
	}
	return b
}

// measureShort times n warm short pages of pattern. Each round's priming call
// is an outline of the probe file: it refreshes the snapshot without spending
// the TTL window on a text search.
func (b *fsSymbolTimingBench) measureShort(pattern string, n int, wantNarrowed bool) fsSymbolTimingCohort {
	t := b.t
	c := fsSymbolTimingCohort{name: fmt.Sprintf("warm short page %q", pattern)}
	before := b.m.FallbackCounts()
	var last fsSymbolJSONResult
	for round := 0; len(c.samples) < n; round++ {
		if round > 4*n {
			t.Fatalf("%s: only %d samples after %d rounds", c.name, len(c.samples), round)
		}
		stamp := time.Now().Add(time.Duration(round+1) * time.Second)
		if err := os.Chtimes(b.indexPath, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		io := wsstate.FileIOTotal()
		primeStart := time.Now()
		prime := fsSymbolCall(t, b.fx, map[string]any{"path": b.seed})
		c.primes = append(c.primes, time.Since(primeStart))
		c.primIO += wsstate.FileIOTotal() - io
		if prime.IndexStatus != "" {
			t.Fatalf("%s: priming round %d: status %q notes %q", c.name, round, prime.IndexStatus, prime.Notes)
		}
		for i := 0; i < fsSymbolTimingPerRound && len(c.samples) < n; i++ {
			args := b.args(pattern)
			args["format"] = "json"
			io := wsstate.FileIOTotal()
			start := time.Now()
			if start.Sub(primeStart) > fsSymbolTimingWindow {
				break
			}
			text, failed := b.fx.call("code.symbols", args)
			took := time.Since(start)
			c.fileIO += wsstate.FileIOTotal() - io
			if failed {
				t.Fatalf("%s: %s", c.name, text)
			}
			out, _ := fsSymbolJSONReply(t, text)
			defs := out.Counts.Confirmed + out.Counts.Candidates
			if out.IndexStatus != "" || !out.TextCounted || defs == 0 || defs >= fsSymbolDefaultLimit {
				t.Fatalf("%s: not a healthy short page: status %q text_counted %v counts %+v notes %q", c.name, out.IndexStatus, out.TextCounted, out.Counts, out.Notes)
			}
			if fsSymbolHasNote(out, fsSymbolNoteTextTimeLimit) || slices.ContainsFunc(out.Notes, wscodeindex.LowerBoundNote) {
				t.Fatalf("%s: took %v and was cut short: %q", c.name, took, out.Notes)
			}
			if wantNarrowed && !fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) {
				t.Fatalf("%s: the text tier read indexed files: %q", c.name, out.Notes)
			}
			c.samples, last = append(c.samples, took), out
		}
	}
	c.fallbacks = fsSymbolTimingCountsDelta(before, b.m.FallbackCounts())
	slices.Sort(c.samples)
	slices.Sort(c.primes)
	t.Logf("%s: confirmed=%d candidates=%d text=%d notes=%q", c.name, last.Counts.Confirmed, last.Counts.Candidates, *last.Counts.Text, last.Notes)
	return c
}

func TestFSSymbolWarmShortPageLatency(t *testing.T) {
	_, src, head, clone, grammars := fsSymbolTimingSourceClone(t)
	fsSymbolTimingAddShortFile(t, clone)
	b := newFSSymbolTimingShortBench(t, clone, grammars)
	t.Logf("inputs: source=%s head=%s grammars=%s kinds=%v samples=%d per query, text limit %v, no latency gate",
		src, head, grammars, b.kinds, fsSymbolTimingShortSamples, wscodeindex.TextTimeLimit)
	t.Logf("files=%d cold_seed=%v refresh phases=%+v", b.files, b.seedTook, b.m.RefreshPhaseStats())
	// Another repository may hold more unparsable files than the index
	// tracks, which rightly keeps the full text scan.
	wantNarrowed := os.Getenv(fsSymbolTimingSourceEnv) == ""
	for _, q := range fsSymbolTimingShortQueries() {
		b.measureShort(q, fsSymbolTimingShortSamples, wantNarrowed).log(t, b.m)
	}
}

// TestFSSymbolTimingShortPageCohort runs the short-page cohort on a small
// repository without Go files of its own, as another timing source may be.
func TestFSSymbolTimingShortPageCohort(t *testing.T) {
	grammars := fsSymbolGrammarBlobDir(t)
	fsSymbolTimingIsolate(t)
	root := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitDirect(t, root)
	mustWrite(t, root, "notes.txt", "ServedAll\ntrigramSafe\n")
	fsSymbolCommit(t, root)
	fsSymbolTimingAddShortFile(t, root)
	b := newFSSymbolTimingShortBench(t, root, grammars)
	for _, q := range fsSymbolTimingShortQueries() {
		if c := b.measureShort(q, 3, true); len(c.samples) != 3 || len(c.primes) == 0 {
			t.Fatalf("%q: %d samples, %d primes", q, len(c.samples), len(c.primes))
		}
	}
}

func TestFSSymbolTimingInputsFromEnv(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		want    fsSymbolTimingInputs
		wantErr string
	}{
		{"defaults", nil, fsSymbolTimingInputs{p95: fsSymbolTimingDefaultP95}, ""},
		{"overrides", map[string]string{
			fsSymbolTimingQueriesEnv: " Foo, Bar ,Foo",
			fsSymbolTimingKindsEnv:   "fn,type",
			fsSymbolTimingP95Env:     "80ms",
		}, fsSymbolTimingInputs{queries: []string{"Foo", "Bar"}, kinds: []string{"fn", "type"}, p95: 80 * time.Millisecond}, ""},
		{"empty query entry", map[string]string{fsSymbolTimingQueriesEnv: "Foo,,Bar"}, fsSymbolTimingInputs{}, "empty entry"},
		{"blank kinds", map[string]string{fsSymbolTimingKindsEnv: " "}, fsSymbolTimingInputs{}, "empty entry"},
		{"bad duration", map[string]string{fsSymbolTimingP95Env: "50"}, fsSymbolTimingInputs{}, fsSymbolTimingP95Env},
		{"non-positive duration", map[string]string{fsSymbolTimingP95Env: "0s"}, fsSymbolTimingInputs{}, "must be positive"},
	} {
		got, err := fsSymbolTimingInputsFromEnv(func(k string) string { return tc.env[k] })
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: err %v, want %q", tc.name, err, tc.wantErr)
			}
			continue
		}
		if err != nil || !slices.Equal(got.queries, tc.want.queries) || !slices.Equal(got.kinds, tc.want.kinds) || got.p95 != tc.want.p95 {
			t.Errorf("%s: got %+v %v, want %+v", tc.name, got, err, tc.want)
		}
	}

	// The shared TestMain scrub keeps every timing input.
	names := []string{fsSymbolTimingSourceEnv, fsSymbolTimingGrammarEnv, fsSymbolTimingQueriesEnv, fsSymbolTimingKindsEnv, fsSymbolTimingP95Env}
	env := []string{"WS_SESSION_KEY=x"}
	for _, n := range names {
		env = append(env, n+"=v")
	}
	var unset []string
	scrubWSEnv(env, func(k string) error { unset = append(unset, k); return nil }, inheritedWSEnvExemptions...)
	if !slices.Equal(unset, []string{"WS_SESSION_KEY"}) {
		t.Fatalf("scrub unset %v, want only WS_SESSION_KEY", unset)
	}
}

func TestFSSymbolTimingPickPrefixes(t *testing.T) {
	counts := []fsSymbolTimingPrefix{
		{"Get", 40}, {"Set", 40}, {"New", 90}, {"a.b", 500}, {"Ru", 300}, {"Lon", 19},
		{"Han", 25}, {"Par", 30}, {"Wri", 20}, {"ŝta", 21}, {"_in", 22},
	}
	// Eligible (hits desc, prefix): New90 Get40 Set40 Par30 Han25 _in22 ŝta21 Wri20.
	got := fsSymbolTimingPickPrefixes(counts, 20)
	want := []fsSymbolTimingPrefix{{"New", 90}, {"Get", 40}, {"Set", 40}, {"Han", 25}}
	if !slices.Equal(got, want) {
		t.Fatalf("picks %v, want %v", got, want)
	}
	if got := fsSymbolTimingPickPrefixes(counts[:1], 20); !slices.Equal(got, []fsSymbolTimingPrefix{{"Get", 40}}) {
		t.Fatalf("single eligible: %v", got)
	}
	if got := fsSymbolTimingPickPrefixes(counts[3:6], 20); len(got) != 0 {
		t.Fatalf("no eligible: %v", got)
	}
}

// TestFSSymbolTimingDiscoveryNonGo runs the benchmark fixture end to end on a
// Python-only repository: discovery picks its prefixes from the index, the
// legacy Go patterns are not considered even where one ("Close") would fill a
// page, overrides reach discovery and code.symbols, and every timed call skips the
// text tier.
func TestFSSymbolTimingDiscoveryNonGo(t *testing.T) {
	grammars := fsSymbolGrammarBlobDir(t)
	fsSymbolTimingIsolate(t)
	root := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitDirect(t, root)
	var src strings.Builder
	for i := 0; i < 24; i++ {
		fmt.Fprintf(&src, "def load_item_%02d():\n    return %d\n\n\n", i, i)
	}
	for i := 0; i < 21; i++ {
		fmt.Fprintf(&src, "def Close_%02d():\n    return %d\n\n\n", i, i)
	}
	for i := 0; i < 5; i++ {
		fmt.Fprintf(&src, "def run_%02d():\n    return %d\n\n\n", i, i)
	}
	src.WriteString("class Store:\n")
	for i := 0; i < 22; i++ {
		fmt.Fprintf(&src, "    def save_%02d(self):\n        return %d\n\n", i, i)
	}
	mustWrite(t, root, "pkg/mod.py", src.String())
	fsSymbolCommit(t, root)

	b := newFSSymbolTimingBench(t, root, grammars, fsSymbolTimingInputs{p95: fsSymbolTimingDefaultP95})
	b.logSelection()
	// Eligible: loa 24, sav 22, Clo 21; the quantile picks are loa and sav.
	if b.lang != "python" || b.override || b.kindsFallback || len(b.legacy)+len(b.dropped) != 0 ||
		!slices.Equal(b.queries, []string{"loa", "sav"}) || !slices.Equal(b.kinds, fsSymbolTimingDefaultKinds) {
		t.Fatalf("default selection: lang %q override %v fallback %v legacy %q dropped %q kinds %v queries %q",
			b.lang, b.override, b.kindsFallback, b.legacy, b.dropped, b.kinds, b.queries)
	}
	b.measureWarm(6).log(t, b.m)

	o := newFSSymbolTimingBench(t, root, grammars, fsSymbolTimingInputs{queries: []string{"save_"}, kinds: []string{"method"}, p95: time.Second})
	o.logSelection()
	if !o.override || !slices.Equal(o.queries, []string{"save_"}) || !slices.Equal(o.kinds, []string{"method"}) ||
		len(o.discovered) != 1 || o.discovered[0].prefix != "sav" {
		t.Fatalf("override selection: override %v kinds %v queries %q discovered %v", o.override, o.kinds, o.queries, o.discovered)
	}
	o.measureWarm(3).log(t, o.m)
}
