//go:build timing

package mcp

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The (61)=a gates: on a devenv-scale worktree served by one Manager, the
// code.symbols issued immediately after a same-Manager fs.edit answers in under
// 100 ms at p95, and a warm code.symbols after more than 2 s of idleness answers
// in under 50 ms at p95 with a healthy subtree watcher. Both gate on the
// Office PC (Windows + V3); elsewhere they are advisory and only reported.
//
// TestFSSymbolRefreshLatency reuses the warm benchmark's fixture: a fresh
// --shared clone of HEAD (WS_CODE_INDEX_TIMING_SOURCE or this checkout),
// isolated HOME and caches, local grammars, a no-fetch manager, and the same
// env inputs and query selection. The timed query is the first identifier
// query of that selection (New on devenv): the same broad definition query
// the warm test times, never the text tier.
//
// After the cold seed, one tracked, median-sized, non-test Go file gets a
// probe function through a real fs.write. Each post-edit sample renames the
// probe with a real fs.edit, alternating a name the timed query matches and
// one it does not, and times only the code.symbols issued right after the edit
// returns: no wait and no priming call between them. That call must count
// exactly one more or one fewer definition than the last, so it saw the
// edit itself; a separate, untimed query scoped to the file then confirms
// the new name and the old one's absence. Two cohorts run in turn, each
// under its real write binding: AuthorityFull (in place; the Office gate)
// and AuthorityWorkdirWrite (scoped replacement through a .ws-write-<hex>
// temp that a watcher or git status may see; always advisory, its p95 and
// any miss reported explicitly). After each cohort git status must list
// only the edited file, so no temp or other untracked file is left behind.
// The post-idle cohort then waits until more than fsSymbolRefreshIdle has
// passed since the last code.symbols returned before each timed call.
//
// On Windows the seed must leave a healthy subtree watcher on the root
// (Manager.WatchGeneration), and every cohort must start and end with it
// healthy. The log reports, per cohort, the timed code.symbols p50/p95/max, the
// fs.edit or idle durations, wsstate.FileIOTotal deltas (wrapper-only and
// process-wide) for the timed calls, the edits and the checks, the
// Manager.FallbackCounts delta on every OS, and the watcher generation and
// health before and after. All reports are logged before any gate fails.
//
// Run: go test -tags timing -run '^TestFSSymbolRefreshLatency$' -count=1 -timeout 30m -v ./internal/mcp

const (
	fsSymbolRefreshEditSamples = 40
	fsSymbolRefreshIdleSamples = 24
	// fsSymbolRefreshIdle exceeds the index's 2 s snapshot TTL.
	fsSymbolRefreshIdle    = 2*time.Second + 250*time.Millisecond
	fsSymbolRefreshEditP95 = 100 * time.Millisecond
	fsSymbolRefreshIdleP95 = 50 * time.Millisecond
)

// fsSymbolRefreshGated reports whether a latency miss fails the test: only
// on Windows, where the Office PC runs the acceptance measurement.
var fsSymbolRefreshGated = runtime.GOOS == "windows"

// fsSymbolRefreshOffNames are the probe names the timed query must not
// match, tried in order; their 3-rune substrings are pairwise disjoint.
var fsSymbolRefreshOffNames = []string{"WsRefreshProbeOff", "Xqzjvk", "Kvjzqx"}

var fsSymbolTimingCountsRE = regexp.MustCompile(`(?m)^counts: \{confirmed: (\d+), exact: \d+, candidates: (\d+), text: not_counted\}$`)

// fsSymbolRefreshProbeName is probe seq's function name: on names match re
// (the timed identifier query q, as code.symbols matches a name or qname), off
// names do not.
func fsSymbolRefreshProbeName(re *regexp.Regexp, q string, seq int, on bool) (string, error) {
	if on {
		name := "Ws" + q + "Probe" + strconv.Itoa(seq)
		if !re.MatchString(name) {
			return "", fmt.Errorf("probe %q does not match the timed query %q", name, q)
		}
		return name, nil
	}
	for _, name := range fsSymbolRefreshOffNames {
		if !re.MatchString(name) {
			return name, nil
		}
	}
	return "", fmt.Errorf("every off probe name %q matches the timed query %q", fsSymbolRefreshOffNames, q)
}

// fsSymbolTimingDefCount is the Tier 1 and 2 count a text-format code.symbols
// kind reply reports, when it skipped the text tier.
func fsSymbolTimingDefCount(text string) (int, bool) {
	m := fsSymbolTimingCountsRE.FindStringSubmatch(text)
	if m == nil {
		return 0, false
	}
	confirmed, _ := strconv.Atoi(m[1])
	candidates, _ := strconv.Atoi(m[2])
	return confirmed + candidates, true
}

// fsSymbolTimingFile is one tracked file's root-relative '/' path and size.
type fsSymbolTimingFile struct {
	path string
	size int64
}

// fsSymbolRefreshPickEditFile returns the median-sized tracked non-test Go
// file outside testdata and vendor directories (ties broken by path), so
// the edit re-parses a typical file rather than the cheapest one.
func fsSymbolRefreshPickEditFile(files []fsSymbolTimingFile) (string, bool) {
	var eligible []fsSymbolTimingFile
	for _, f := range files {
		if path.Ext(f.path) != ".go" || strings.HasSuffix(f.path, "_test.go") {
			continue
		}
		if slices.ContainsFunc(strings.Split(path.Dir(f.path), "/"), func(s string) bool { return s == "testdata" || s == "vendor" }) {
			continue
		}
		eligible = append(eligible, f)
	}
	if len(eligible) == 0 {
		return "", false
	}
	slices.SortFunc(eligible, func(a, b fsSymbolTimingFile) int {
		if a.size != b.size {
			if a.size < b.size {
				return -1
			}
			return 1
		}
		return strings.Compare(a.path, b.path)
	})
	return eligible[len(eligible)/2].path, true
}

// fsSymbolRefreshVerdict classifies a cohort p95 against its gate: a miss
// fails the test only when gated.
func fsSymbolRefreshVerdict(p95, gate time.Duration, gated bool) (string, bool) {
	switch {
	case p95 < gate:
		return "pass", false
	case gated:
		return "MISS", true
	}
	return "MISS (advisory)", false
}

// fsSymbolRefreshRun drives the post-edit and post-idle cohorts against one
// bench: one Server, one Manager, one worktree.
type fsSymbolRefreshRun struct {
	t            *testing.T
	b            *fsSymbolTimingBench
	root, shared string // the Manager's snapshot key
	query        string
	re           *regexp.Regexp
	file         string // tracked root-relative '/' path holding the probe
	size         int64
	probe        string // current probe name
	on           bool   // the current probe matches query
	seq          int
	base         int       // query's definition count with an off probe
	last         time.Time // when the last code.symbols call returned
	seedGen      uint64
	seedWatch    bool
}

// newFSSymbolRefreshRun picks the timed query and the edited file, writes
// the off probe through a real AuthorityFull fs.write, confirms the index
// sees it, and records the timed query's baseline count.
func newFSSymbolRefreshRun(b *fsSymbolTimingBench) *fsSymbolRefreshRun {
	t := b.t
	t.Helper()
	r := &fsSymbolRefreshRun{t: t, b: b}
	r.root, r.shared = fsSymbolIndexKey(t, b.fx)
	r.seedGen, r.seedWatch = b.m.WatchGeneration(r.root, r.shared)
	if !slices.Contains(b.kinds, "fn") && !slices.Contains(b.kinds, "def") {
		t.Fatalf("kinds %v select no Go function definition; the probe cannot be counted", b.kinds)
	}
	for _, q := range b.queries {
		if fsSymbolTimingIdent(q) {
			r.query = q
			break
		}
	}
	if r.query == "" {
		t.Fatalf("no identifier query in %q to time after an edit", b.queries)
	}
	r.re = regexp.MustCompile(r.query)

	var files []fsSymbolTimingFile
	for _, p := range strings.Split(fsSymbolTimingGit(t, b.fx.root, "ls-files", "-z", "--", "*.go"), "\x00") {
		if p == "" {
			continue
		}
		info, err := os.Stat(filepath.Join(b.fx.root, filepath.FromSlash(p)))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, fsSymbolTimingFile{path: p, size: info.Size()})
	}
	var ok bool
	if r.file, ok = fsSymbolRefreshPickEditFile(files); !ok {
		t.Fatalf("no tracked non-test Go file among %d tracked .go files to edit", len(files))
	}
	data, err := os.ReadFile(filepath.Join(b.fx.root, filepath.FromSlash(r.file)))
	if err != nil {
		t.Fatal(err)
	}
	r.size = int64(len(data))

	if r.probe, err = fsSymbolRefreshProbeName(r.re, r.query, r.seq, false); err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	fsSymbolBindWrites(t, b.fx, wsfs.AuthorityFull, wsfs.ScratchBinding{})
	fsSymbolMustCall(t, b.fx, "fs.write", map[string]any{
		"path": filepath.FromSlash(r.file), "content": content + "\nfunc " + r.probe + "() {}\n",
	})
	r.check("")
	text, failed := b.fx.call("code.symbols", b.args(r.query))
	r.last = time.Now()
	if failed || strings.Contains(text, "index_status:") {
		t.Fatalf("baseline %q: %s", r.query, text[:min(len(text), 2000)])
	}
	if r.base, ok = fsSymbolTimingDefCount(text); !ok {
		t.Fatalf("baseline %q did not skip the text tier:\n%s", r.query, text[:min(len(text), 2000)])
	}
	return r
}

func (r *fsSymbolRefreshRun) logSetup() {
	r.t.Logf("refresh: query=%q kinds=%v edited=%s (%d bytes) baseline_defs=%d gated=%v idle=%v | seed watcher gen=%d healthy=%v | fallbacks total=%v",
		r.query, r.b.kinds, r.file, r.size, r.base, fsSymbolRefreshGated, fsSymbolRefreshIdle, r.seedGen, r.seedWatch, r.b.m.FallbackCounts())
	r.t.Logf("refresh: setup phases=%+v", r.b.m.RefreshPhaseStats())
}

// want is the timed query's definition count with the current probe.
func (r *fsSymbolRefreshRun) want() int {
	if r.on {
		return r.base + 1
	}
	return r.base
}

// check confirms, untimed and scoped to the edited file, that the index
// holds the current probe and no longer holds prev.
func (r *fsSymbolRefreshRun) check(prev string) {
	t := r.t
	t.Helper()
	pattern := "^(" + r.probe + ")$"
	if prev != "" {
		pattern = "^(" + prev + "|" + r.probe + ")$"
	}
	out := fsSymbolCall(t, r.b.fx, map[string]any{"path": filepath.FromSlash(r.file), "pattern": pattern, "kind": "fn"})
	var defs []string
	for _, row := range out.Rows {
		if fsSymbolRowTier(row) >= 3 {
			continue
		}
		if file := filepath.ToSlash(fsSymbolRowFile(out, row)); !strings.HasSuffix(file, path.Base(r.file)) {
			t.Fatalf("probe check %q: row in %s, want %s", pattern, file, r.file)
		}
		defs = append(defs, fsSymbolRowQName(row))
	}
	if out.IndexStatus != "" || !slices.Equal(defs, []string{r.probe}) {
		t.Fatalf("probe check %q: defs %q status %q notes %q, want only %q", pattern, defs, out.IndexStatus, out.Notes, r.probe)
	}
	if r.re.MatchString(defs[0]) != r.on {
		t.Fatalf("probe %q (qname %q) matches query %q = %v, want %v", r.probe, defs[0], r.query, !r.on, r.on)
	}
}

// fsSymbolRefreshCohort is one measured refresh cohort.
type fsSymbolRefreshCohort struct {
	name                    string
	gate                    time.Duration
	gated                   bool
	greps                   []time.Duration // timed code.symbols calls, sorted
	edits                   []time.Duration // the fs.edit before each (post-edit), sorted
	idles                   []time.Duration // the idle gap before each (post-idle), sorted
	grepIO, editIO, checkIO int64           // wsstate.FileIOTotal deltas
	fallbacks               map[string]uint64
	genBefore, genAfter     uint64
	watchBefore, watchAfter bool
	before                  map[string]uint64
	phases                  wscodeindex.RefreshPhaseStats // manager totals at end
}

func (r *fsSymbolRefreshRun) begin(name string, gate time.Duration, gated bool) *fsSymbolRefreshCohort {
	c := &fsSymbolRefreshCohort{name: name, gate: gate, gated: gated, before: r.b.m.FallbackCounts()}
	c.genBefore, c.watchBefore = r.b.m.WatchGeneration(r.root, r.shared)
	return c
}

func (r *fsSymbolRefreshRun) end(c *fsSymbolRefreshCohort) *fsSymbolRefreshCohort {
	c.genAfter, c.watchAfter = r.b.m.WatchGeneration(r.root, r.shared)
	c.phases = r.b.m.RefreshPhaseStats()
	c.fallbacks = fsSymbolTimingCountsDelta(c.before, r.b.m.FallbackCounts())
	slices.Sort(c.greps)
	slices.Sort(c.edits)
	slices.Sort(c.idles)
	return c
}

// timedGrep times one code.symbols of the query and requires it to skip the
// text tier on a healthy index and to count want definitions.
func (r *fsSymbolRefreshRun) timedGrep(c *fsSymbolRefreshCohort, want int, sample string) {
	t := r.t
	t.Helper()
	args := r.b.args(r.query)
	io := wsstate.FileIOTotal()
	start := time.Now()
	text, failed := r.b.fx.call("code.symbols", args)
	took := time.Since(start)
	c.grepIO += wsstate.FileIOTotal() - io
	r.last = time.Now()
	if failed || !strings.Contains(text, "text: not_counted}") || !strings.Contains(text, "/ text not counted\n") ||
		strings.Contains(text, "index_status:") {
		t.Fatalf("%s: %v did not skip the text tier on a healthy index:\n%s", sample, args, text[:min(len(text), 2000)])
	}
	if got, _ := fsSymbolTimingDefCount(text); got != want {
		t.Fatalf("%s: %q counted %d definitions, want %d with probe %q: the edit is not visible to the immediate code.symbols call",
			sample, r.query, got, want, r.probe)
	}
	c.greps = append(c.greps, took)
}

// postEdit binds level, then n times renames the probe through a real
// fs.edit and times the code.symbols issued as soon as it returns.
func (r *fsSymbolRefreshRun) postEdit(name string, level wsfs.Authority, gate time.Duration, gated bool, n int) *fsSymbolRefreshCohort {
	t := r.t
	t.Helper()
	fsSymbolBindWrites(t, r.b.fx, level, wsfs.ScratchBinding{})
	c := r.begin(name, gate, gated)
	for i := 0; i < n; i++ {
		prev := r.probe
		r.seq++
		next, err := fsSymbolRefreshProbeName(r.re, r.query, r.seq, !r.on)
		if err != nil {
			t.Fatal(err)
		}
		io := wsstate.FileIOTotal()
		start := time.Now()
		fsSymbolMustCall(t, r.b.fx, "fs.edit", map[string]any{"path": filepath.FromSlash(r.file), "edits": []any{
			map[string]any{"oldText": "func " + prev + "() {}", "newText": "func " + next + "() {}"},
		}})
		c.edits = append(c.edits, time.Since(start))
		c.editIO += wsstate.FileIOTotal() - io
		r.probe, r.on = next, !r.on

		r.timedGrep(c, r.want(), fmt.Sprintf("%s sample %d", name, i))

		io = wsstate.FileIOTotal()
		r.check(prev)
		c.checkIO += wsstate.FileIOTotal() - io
	}
	// Only the edited file differs from HEAD: no write temp or other
	// untracked file is left in the worktree.
	status := fsSymbolTimingGit(t, r.b.fx.root, "status", "--porcelain=v1", "-uall")
	if status != "M "+r.file {
		t.Fatalf("%s: git status %q, want only %q modified", name, status, r.file)
	}
	return r.end(c)
}

// postIdle n times waits until more than fsSymbolRefreshIdle has passed
// since the last code.symbols returned, then times one code.symbols.
func (r *fsSymbolRefreshRun) postIdle(gate time.Duration, gated bool, n int) *fsSymbolRefreshCohort {
	t := r.t
	t.Helper()
	c := r.begin("post-idle", gate, gated)
	for i := 0; i < n; i++ {
		wstestutil.Wait(t, "more than the idle window since the last code.symbols call", func() (bool, string) {
			idle := time.Since(r.last)
			return idle > fsSymbolRefreshIdle, "idle " + idle.String()
		})
		c.idles = append(c.idles, time.Since(r.last))
		r.timedGrep(c, r.want(), fmt.Sprintf("post-idle sample %d", i))
	}
	return r.end(c)
}

func (c *fsSymbolRefreshCohort) p95() time.Duration { return fsSymbolTimingPct(c.greps, 0.95) }

// log reports the cohort and returns its gate failures: a gated p95 miss,
// and on Windows a watcher that was not healthy before or after it.
func (c *fsSymbolRefreshCohort) log(t *testing.T) []string {
	t.Helper()
	t.Logf("%s: refresh phases total=%+v", c.name, c.phases)
	verdict, failed := fsSymbolRefreshVerdict(c.p95(), c.gate, c.gated)
	n := float64(len(c.greps))
	t.Logf("%s: n=%d grep p50=%v p95=%v max=%v gate=<%v gated=%v verdict=%s | file_io(wrapper-only, process-wide) grep=%d (%.2f/call) edit=%d check=%d | fallbacks delta=%v | watcher before gen=%d healthy=%v after gen=%d healthy=%v",
		c.name, len(c.greps), fsSymbolTimingPct(c.greps, 0.5), c.p95(), c.greps[len(c.greps)-1], c.gate, c.gated, verdict,
		c.grepIO, float64(c.grepIO)/n, c.editIO, c.checkIO, c.fallbacks, c.genBefore, c.watchBefore, c.genAfter, c.watchAfter)
	if len(c.edits) > 0 {
		t.Logf("%s: fs.edit n=%d p50=%v p95=%v max=%v", c.name, len(c.edits),
			fsSymbolTimingPct(c.edits, 0.5), fsSymbolTimingPct(c.edits, 0.95), c.edits[len(c.edits)-1])
	}
	if len(c.idles) > 0 {
		t.Logf("%s: idle before each code.symbols call min=%v max=%v", c.name, c.idles[0], c.idles[len(c.idles)-1])
	}
	var failures []string
	if strings.HasPrefix(verdict, "MISS") {
		t.Logf("%s: p95 %v >= %v: %s", c.name, c.p95(), c.gate, verdict)
	}
	if failed {
		failures = append(failures, fmt.Sprintf("%s p95 %v, want < %v", c.name, c.p95(), c.gate))
	}
	if runtime.GOOS == "windows" && (!c.watchBefore || !c.watchAfter) {
		failures = append(failures, fmt.Sprintf("%s: subtree watcher healthy before=%v after=%v, want both", c.name, c.watchBefore, c.watchAfter))
	}
	return failures
}

func TestFSSymbolRefreshLatency(t *testing.T) {
	in, src, head, clone, grammars := fsSymbolTimingSourceClone(t)
	b := newFSSymbolTimingBench(t, clone, grammars, in)
	t.Logf("inputs: source=%s head=%s grammars=%s edit_samples=%d idle_samples=%d post_edit_gate=<%v post_idle_gate=<%v os=%s",
		src, head, grammars, fsSymbolRefreshEditSamples, fsSymbolRefreshIdleSamples, fsSymbolRefreshEditP95, fsSymbolRefreshIdleP95, runtime.GOOS)
	b.logSelection()
	r := newFSSymbolRefreshRun(b)
	r.logSetup()

	full := r.postEdit("post-edit full", wsfs.AuthorityFull, fsSymbolRefreshEditP95, fsSymbolRefreshGated, fsSymbolRefreshEditSamples)
	// Scoped replacement is advisory everywhere: its write temp can reach
	// the watcher or git status. Its p95 and any miss are still reported.
	workdir := r.postEdit("post-edit workdir-write", wsfs.AuthorityWorkdirWrite, fsSymbolRefreshEditP95, false, fsSymbolRefreshEditSamples)
	idle := r.postIdle(fsSymbolRefreshIdleP95, fsSymbolRefreshGated, fsSymbolRefreshIdleSamples)

	var failures []string
	if runtime.GOOS == "windows" && !r.seedWatch {
		failures = append(failures, "no healthy subtree watcher on the root after the seed")
	}
	for _, c := range []*fsSymbolRefreshCohort{full, workdir, idle} {
		failures = append(failures, c.log(t)...)
	}
	t.Logf("fallbacks total=%v", b.m.FallbackCounts())
	if len(failures) > 0 {
		t.Fatalf("refresh latency gates failed:\n%s", strings.Join(failures, "\n"))
	}
}

func TestFSSymbolTimingRefreshHelpers(t *testing.T) {
	re := regexp.MustCompile("Ref")
	if got, err := fsSymbolRefreshProbeName(re, "Ref", 3, true); err != nil || got != "WsRefProbe3" {
		t.Fatalf("on probe: %q %v", got, err)
	}
	// WsRefreshProbeOff contains Ref, so the next off name is used.
	if got, err := fsSymbolRefreshProbeName(re, "Ref", 4, false); err != nil || got != "Xqzjvk" {
		t.Fatalf("off probe: %q %v", got, err)
	}
	if got, err := fsSymbolRefreshProbeName(regexp.MustCompile("New"), "New", 1, false); err != nil || got != "WsRefreshProbeOff" {
		t.Fatalf("first off probe: %q %v", got, err)
	}
	if _, err := fsSymbolRefreshProbeName(regexp.MustCompile("Probe$"), "Probe$", 1, true); err == nil {
		t.Fatal("an anchored query matched its on probe")
	}
	if _, err := fsSymbolRefreshProbeName(regexp.MustCompile("."), ".", 1, false); err == nil {
		t.Fatal("a query matching every name yielded an off probe")
	}

	text := "pattern: New\nkind: [fn, method]\ncounts: {confirmed: 41, exact: 0, candidates: 2, text: not_counted}\nshowing: \"1..20\"\n"
	if n, ok := fsSymbolTimingDefCount(text); !ok || n != 43 {
		t.Fatalf("def count %d %v", n, ok)
	}
	if _, ok := fsSymbolTimingDefCount(strings.Replace(text, "not_counted", "7", 1)); ok {
		t.Fatal("a counted text tier parsed as a definition-only count")
	}

	files := []fsSymbolTimingFile{
		{"a/big.go", 900}, {"a/small.go", 10}, {"b/mid.go", 300}, {"b/mid2.go", 300},
		{"a/x_test.go", 300}, {"a/testdata/t.go", 300}, {"vendor/v/v.go", 300}, {"c/readme.md", 300},
	}
	// Eligible by size, then path: small 10, mid 300, mid2 300, big 900.
	if got, ok := fsSymbolRefreshPickEditFile(files); !ok || got != "b/mid2.go" {
		t.Fatalf("picked %q %v", got, ok)
	}
	if _, ok := fsSymbolRefreshPickEditFile(files[4:]); ok {
		t.Fatal("picked an ineligible file")
	}

	for _, tc := range []struct {
		p95, gate   time.Duration
		gated       bool
		verdict     string
		failsTheRun bool
	}{
		{99 * time.Millisecond, 100 * time.Millisecond, true, "pass", false},
		{100 * time.Millisecond, 100 * time.Millisecond, true, "MISS", true},
		{150 * time.Millisecond, 100 * time.Millisecond, false, "MISS (advisory)", false},
	} {
		if v, f := fsSymbolRefreshVerdict(tc.p95, tc.gate, tc.gated); v != tc.verdict || f != tc.failsTheRun {
			t.Errorf("verdict(%v, %v, %v) = %q %v, want %q %v", tc.p95, tc.gate, tc.gated, v, f, tc.verdict, tc.failsTheRun)
		}
	}
}

// TestFSSymbolTimingRefreshCohorts runs the refresh cohorts end to end on a
// small Go repository with few samples and no gates: every edit is seen by
// the immediate code.symbols and bumps the root's hint generation, both write
// bindings leave only the edited file modified, and the idle cohort waits
// past the snapshot TTL.
func TestFSSymbolTimingRefreshCohorts(t *testing.T) {
	grammars := fsSymbolGrammarBlobDir(t)
	fsSymbolTimingIsolate(t)
	root := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitDirect(t, root)
	var src strings.Builder
	src.WriteString("package pkg\n\n")
	for i := 0; i < 24; i++ {
		fmt.Fprintf(&src, "func NewItem%02d() int { return %d }\n\n", i, i)
	}
	mustWrite(t, root, "pkg/items.go", src.String())
	mustWrite(t, root, "pkg/small.go", "package pkg\n\nfunc helper() {}\n")
	mustWrite(t, root, "pkg/items_test.go", "package pkg\n\nfunc NewTestOnly() {}\n")
	fsSymbolCommit(t, root)

	b := newFSSymbolTimingBench(t, root, grammars, fsSymbolTimingInputs{p95: fsSymbolTimingDefaultP95})
	b.logSelection()
	r := newFSSymbolRefreshRun(b)
	r.logSetup()
	// Eligible by size: small.go, items.go; the median is items.go. Its 24
	// New definitions plus the test file's one make the baseline.
	if r.query != "New" || r.file != "pkg/items.go" || r.base != 25 {
		t.Fatalf("setup: query %q file %q base %d", r.query, r.file, r.base)
	}
	if runtime.GOOS == "windows" && !r.seedWatch {
		t.Fatal("no healthy subtree watcher on the root after the seed")
	}
	const n = 3
	for _, c := range []*fsSymbolRefreshCohort{
		r.postEdit("post-edit full", wsfs.AuthorityFull, fsSymbolRefreshEditP95, false, n),
		r.postEdit("post-edit workdir-write", wsfs.AuthorityWorkdirWrite, fsSymbolRefreshEditP95, false, n),
	} {
		if len(c.greps) != n || len(c.edits) != n || c.genAfter < c.genBefore+n {
			t.Fatalf("%s: greps %d edits %d generation %d -> %d", c.name, len(c.greps), len(c.edits), c.genBefore, c.genAfter)
		}
		// Ungated: only an unhealthy Windows watcher fails.
		if failures := c.log(t); len(failures) > 0 {
			t.Fatalf("%s: %q", c.name, failures)
		}
	}
	idle := r.postIdle(fsSymbolRefreshIdleP95, false, 2)
	if len(idle.greps) != 2 || idle.idles[0] <= fsSymbolRefreshIdle {
		t.Fatalf("post-idle: greps %d idles %v", len(idle.greps), idle.idles)
	}
	if failures := idle.log(t); len(failures) > 0 {
		t.Fatalf("post-idle: %q", failures)
	}
}
