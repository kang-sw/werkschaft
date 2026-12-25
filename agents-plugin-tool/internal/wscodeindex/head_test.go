package wscodeindex

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The HEAD tests pin the warm in-process HEAD contract on real git
// fixtures: supported files-backend layouts resolve without any git process
// after the cold rev-parse, unsupported ones fall back to rev-parse on every
// query and count it, and a stable warm observation costs a fixed number of
// counted path stats and opens nothing. Ref stamps are made deterministic by
// setting mtimes explicitly instead of waiting out the racy window.

var (
	// staleMtime is far older than racyWindow before any run, so a stamp
	// carrying it is never racy.
	staleMtime = time.Unix(1_600_000_000, 0)
	// futureMtime lies after every read, so a stamp carrying it stays racy
	// however slow the host is.
	futureMtime = time.Unix(4_000_000_000, 0)
)

// gitProbeLog records what a refresh reports through refreshProbe, the
// seams the Manager wires to managerHooks.gitSpawn and FallbackCounts.
type gitProbeLog struct {
	mu        sync.Mutex
	spawns    []string
	fallbacks map[string]int
}

func (l *gitProbeLog) probe() refreshProbe {
	return refreshProbe{
		spawn: func(sub string) {
			l.mu.Lock()
			l.spawns = append(l.spawns, sub)
			l.mu.Unlock()
		},
		fallback: func(reason string) {
			l.mu.Lock()
			if l.fallbacks == nil {
				l.fallbacks = map[string]int{}
			}
			l.fallbacks[reason]++
			l.mu.Unlock()
		},
	}
}

// takeSpawns returns and clears the git subcommands started so far.
func (l *gitProbeLog) takeSpawns() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.spawns
	l.spawns = nil
	return out
}

func (l *gitProbeLog) counts() map[string]int {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]int{}
	for k, v := range l.fallbacks {
		out[k] = v
	}
	return out
}

func countSub(spawns []string, sub string) int {
	n := 0
	for _, s := range spawns {
		if s == sub {
			n++
		}
	}
	return n
}

func (h *snapshotHarness) refreshProbed(r *gitRepo, prev *snapshot, l *gitProbeLog) *snapshot {
	h.t.Helper()
	s, err := refreshWith(context.Background(), h.db, h.loader, h.slots, h.opts(r), prev, l.probe())
	if err != nil {
		h.t.Fatalf("refresh %s: %v", r.root, err)
	}
	return s
}

// gitDirs returns r's own git dir and the clone's common dir as git
// reports them.
func (r *gitRepo) gitDirs() (gitDir, commonDir string) {
	r.t.Helper()
	lines := strings.Split(r.git("rev-parse", "--path-format=absolute", "--absolute-git-dir", "--git-common-dir"), "\n")
	if len(lines) != 2 {
		r.t.Fatalf("rev-parse dirs: %q", lines)
	}
	return filepath.Clean(filepath.FromSlash(lines[0])), filepath.Clean(filepath.FromSlash(lines[1]))
}

// headOID is git's own answer for r's HEAD, "" while it is unborn.
func headOID(r *gitRepo) string {
	r.t.Helper()
	cmd := exec.Command("git", "-C", r.root, "rev-parse", "-q", "--verify", "HEAD")
	cmd.Env = r.env
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return ""
	}
	if err != nil {
		r.t.Fatalf("rev-parse HEAD: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func chtime(t *testing.T, p string, mt time.Time) {
	t.Helper()
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
}

// setRefTimes sets the mtime of r's HEAD and index, the clone's
// packed-refs, and every loose ref to mt.
func setRefTimes(t *testing.T, r *gitRepo, mt time.Time) {
	t.Helper()
	gitDir, commonDir := r.gitDirs()
	paths := []string{filepath.Join(gitDir, "HEAD"), filepath.Join(gitDir, "index")}
	if _, err := os.Lstat(filepath.Join(commonDir, "packed-refs")); err == nil {
		paths = append(paths, filepath.Join(commonDir, "packed-refs"))
	}
	err := filepath.WalkDir(filepath.Join(commonDir, "refs"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			paths = append(paths, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		chtime(t, p, mt)
	}
}

// lstampOf is the lstat stamp of p, computed without the code under test.
func lstampOf(t *testing.T, p string) fileStamp {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fileStamp{modNs: fi.ModTime().UnixNano(), size: fi.Size(), exists: true}
}

// warmIO runs s.observeWarm and returns its state with the counted file
// operations: the wsstate.FileIOTotal delta and the lstat, stat, and open
// deltas. No test in this package runs in parallel, so the deltas are this
// call's own.
func warmIO(t *testing.T, s *snapshot) (worktreeState, int64, map[string]int64) {
	t.Helper()
	before, beforeOps := wsstate.FileIOTotal(), wsstate.FileIOCounters()
	st, err := s.observeWarm()
	total, afterOps := wsstate.FileIOTotal()-before, wsstate.FileIOCounters()
	if err != nil {
		t.Fatalf("observeWarm: %v", err)
	}
	ops := map[string]int64{}
	for _, op := range []string{"lstat", "stat", "open"} {
		ops[op] = afterOps["file_io_"+op] - beforeOps["file_io_"+op]
	}
	return st, total, ops
}

func commitBeta(r *gitRepo) {
	r.write("b.go", "package a\n\nfunc Beta() {}\n")
	r.git("add", "b.go")
	r.git("commit", "-q", "-m", "beta")
}

// TestHeadSupportedLayoutsResolveInProcess covers HEAD cases 1-5 and the
// packed-to-loose half of case 8: after one cold rev-parse, warm queries
// start no git process, a stable observation costs 2 (detached), 3 (loose),
// or 4 (packed or unborn) counted stats including the index and opens
// nothing, and a new commit is found without rev-parse.
func TestHeadSupportedLayoutsResolveInProcess(t *testing.T) {
	cases := []struct {
		name          string
		setup         func(t *testing.T, r *gitRepo) *gitRepo
		ref           string // "" for a detached HEAD
		loose, packed bool
		linked        bool
		stats         int64
	}{
		{name: "loose branch", ref: "refs/heads/main", loose: true, stats: 3},
		{name: "linked worktree", ref: "refs/heads/side", loose: true, linked: true, stats: 3,
			setup: func(t *testing.T, r *gitRepo) *gitRepo {
				second := &gitRepo{t: t, root: filepath.Join(filepath.Dir(r.root), "second"), env: r.env}
				r.git("worktree", "add", "-q", "-b", "side", second.root)
				return second
			}},
		{name: "packed branch", ref: "refs/heads/main", packed: true, stats: 4,
			setup: func(t *testing.T, r *gitRepo) *gitRepo {
				r.git("pack-refs", "--all")
				return r
			}},
		{name: "detached", stats: 2,
			setup: func(t *testing.T, r *gitRepo) *gitRepo {
				r.git("checkout", "-q", "--detach")
				return r
			}},
		{name: "unborn branch", ref: "refs/heads/fresh", stats: 4,
			setup: func(t *testing.T, r *gitRepo) *gitRepo {
				r.git("checkout", "-q", "--orphan", "fresh")
				return r
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useFakeClock(t)
			h := newSnapshotHarness(t, "go")
			wt := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
			if tc.setup != nil {
				wt = tc.setup(t, wt)
			}
			setRefTimes(t, wt, staleMtime)
			log := &gitProbeLog{}

			s1 := h.refreshProbed(wt, nil, log)
			if want := headOID(wt); s1.head != want {
				t.Fatalf("cold head = %q, git says %q", s1.head, want)
			}
			if n := countSub(log.takeSpawns(), "rev-parse"); n != 1 {
				t.Fatalf("cold refresh ran rev-parse %d times, want 1", n)
			}
			hs := s1.heads
			if !hs.valid || hs.racy || hs.ref != tc.ref || hs.loose.exists != tc.loose || hs.packed.exists != tc.packed || !hs.head.exists {
				t.Fatalf("cold stamps = %+v, want ref %q loose %v packed %v", hs, tc.ref, tc.loose, tc.packed)
			}
			if (s1.gitDir != s1.commonDir) != tc.linked {
				t.Fatalf("gitDir %s commonDir %s, linked %v", s1.gitDir, s1.commonDir, tc.linked)
			}
			if tc.linked && s1.gitDir != filepath.Join(s1.commonDir, "worktrees", "second") {
				t.Fatalf("linked gitDir = %s", s1.gitDir)
			}
			assertStrings(t, "Alpha", h.names(wt.root, "Alpha"), "a.go:Alpha")

			for i := 0; i < 3; i++ {
				s := h.refreshProbed(wt, s1, log)
				if spawns := log.takeSpawns(); !warmReused(s1, s) || len(spawns) != 0 {
					t.Fatalf("warm query %d: reused %v, git %q", i, warmReused(s1, s), spawns)
				}
			}
			st, total, ops := warmIO(t, s1)
			t.Logf("%s: stable warm observation counted %d file ops %v", tc.name, total, ops)
			if total != tc.stats || ops["open"] != 0 || ops["lstat"]+ops["stat"] != tc.stats {
				t.Fatalf("stable warm observation: %d ops %v, want %d stats and no open", total, ops, tc.stats)
			}
			if st.info.head != s1.head || st.heads != s1.heads || st.index != s1.index || !st.staticAt.Equal(s1.staticAt) {
				t.Fatalf("stable observation %+v differs from the snapshot", st)
			}

			commitBeta(wt)
			s2 := h.refreshProbed(wt, s1, log)
			want := headOID(wt)
			if want == s1.head || s2.head != want {
				t.Fatalf("after commit head = %q, git says %q (was %q)", s2.head, want, s1.head)
			}
			if spawns := log.takeSpawns(); countSub(spawns, "rev-parse") != 0 {
				t.Fatalf("commit detection ran rev-parse: %q", spawns)
			}
			if !s2.heads.valid || !s2.heads.loose.exists && tc.ref != "" {
				t.Fatalf("after commit stamps = %+v", s2.heads)
			}
			assertStrings(t, "Beta", h.names(wt.root, "Beta"), "b.go:Beta")
			s3 := h.refreshProbed(wt, s2, log)
			if spawns := log.takeSpawns(); !warmReused(s2, s3) || len(spawns) != 0 {
				t.Fatalf("warm query after commit: reused %v, git %q", warmReused(s2, s3), spawns)
			}
			if got := log.counts(); len(got) != 0 {
				t.Fatalf("supported layout fell back: %v", got)
			}
		})
	}
}

// TestHeadUnsupportedLayoutsFallBackPerQuery covers HEAD case 6 and the
// bounded reads: every layout the reader does not fully understand is
// answered by rev-parse and counted on every query, never cached as
// supported.
func TestHeadUnsupportedLayoutsFallBackPerQuery(t *testing.T) {
	looseMain := func(t *testing.T, r *gitRepo) string {
		_, common := r.gitDirs()
		return filepath.Join(common, "refs", "heads", "main")
	}
	write := func(t *testing.T, p, body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name, reason string
		setup        func(t *testing.T, r *gitRepo) bool // false: unsupported on this host
	}{
		{"reftable directory", fallbackHeadReftable, func(t *testing.T, r *gitRepo) bool {
			_, common := r.gitDirs()
			if err := os.Mkdir(filepath.Join(common, "reftable"), 0o755); err != nil {
				t.Fatal(err)
			}
			return true
		}},
		{"symref chain", fallbackHeadSymref, func(t *testing.T, r *gitRepo) bool {
			r.git("branch", "other")
			r.git("symbolic-ref", "refs/heads/main", "refs/heads/other")
			return true
		}},
		{"malformed loose ref", fallbackHeadMalformed, func(t *testing.T, r *gitRepo) bool {
			write(t, looseMain(t, r), headOID(r)+"\ntrailing\n")
			return true
		}},
		{"oversized loose ref", fallbackHeadMalformed, func(t *testing.T, r *gitRepo) bool {
			write(t, looseMain(t, r), headOID(r)+"\n"+strings.Repeat("#", headFileMaxBytes))
			return true
		}},
		{"HEAD outside refs/heads", fallbackHeadRefTarget, func(t *testing.T, r *gitRepo) bool {
			r.git("tag", "v1")
			r.git("symbolic-ref", "HEAD", "refs/tags/v1")
			return true
		}},
		{"oversized packed-refs", fallbackHeadPackedOversize, func(t *testing.T, r *gitRepo) bool {
			r.git("pack-refs", "--all")
			_, common := r.gitDirs()
			p := filepath.Join(common, "packed-refs")
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			b.Write(data)
			oid := headOID(r)
			for i := 0; b.Len() <= packedRefsMaxBytes; i++ {
				fmt.Fprintf(&b, "%s refs/tags/pad%07d\n", oid, i)
			}
			write(t, p, b.String())
			return true
		}},
		{"symlinked loose ref", fallbackHeadNotRegular, func(t *testing.T, r *gitRepo) bool {
			p := looseMain(t, r)
			target := filepath.Join(filepath.Dir(r.root), "main-ref")
			write(t, target, headOID(r)+"\n")
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, p); err != nil {
				t.Logf("symlinks unavailable here: %v", err)
				return false
			}
			return true
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useFakeClock(t)
			h := newSnapshotHarness(t, "go")
			repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
			if !tc.setup(t, repo) {
				t.Skip("layout cannot be built on this host")
			}
			assertFallbackPerQuery(t, h, repo, tc.reason)
		})
	}
}

// TestHeadReftableRepositoryFallsBack is HEAD case 6 on a real reftable
// clone, where HEAD is the refs/heads/.invalid stub.
func TestHeadReftableRepositoryFallsBack(t *testing.T) {
	useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := &gitRepo{t: t, root: filepath.Join(wstestutil.CanonicalTempDir(t), "reftable"), env: gitTestEnv(t)}
	cmd := exec.Command("git", "init", "-q", "-b", "main", "--ref-format=reftable", repo.root)
	cmd.Env = repo.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git cannot create a reftable clone: %v %s", err, out)
	}
	repo.write("a.go", "package a\n\nfunc Alpha() {}\n")
	repo.git("add", "-A")
	repo.git("commit", "-q", "-m", "init")
	assertFallbackPerQuery(t, h, repo, fallbackHeadReftable)
}

// assertFallbackPerQuery checks that three queries on repo each resolve
// HEAD with one rev-parse, count reason once, and stay warm otherwise.
func assertFallbackPerQuery(t *testing.T, h *snapshotHarness, repo *gitRepo, reason string) {
	t.Helper()
	log := &gitProbeLog{}
	want := headOID(repo)
	s1 := h.refreshProbed(repo, nil, log)
	if s1.head != want || want == "" {
		t.Fatalf("head = %q, git says %q", s1.head, want)
	}
	if spawns := log.takeSpawns(); countSub(spawns, "rev-parse") != 1 {
		t.Fatalf("cold refresh git %q, want one rev-parse", spawns)
	}
	if s1.heads.valid {
		t.Fatalf("unsupported layout seeded warm stamps %+v", s1.heads)
	}
	if got := log.counts(); !reflect.DeepEqual(got, map[string]int{reason: 1}) {
		t.Fatalf("fallbacks after cold = %v, want %s once", got, reason)
	}
	assertStrings(t, "Alpha", h.names(repo.root, "Alpha"), "a.go:Alpha")
	prev := s1
	for i := 2; i <= 3; i++ {
		s := h.refreshProbed(repo, prev, log)
		if spawns := log.takeSpawns(); !reflect.DeepEqual(spawns, []string{"rev-parse"}) {
			t.Fatalf("query %d git %q, want exactly one rev-parse", i, spawns)
		}
		if got := log.counts(); !reflect.DeepEqual(got, map[string]int{reason: i}) {
			t.Fatalf("fallbacks after query %d = %v, want %s %d times", i, got, reason, i)
		}
		if !warmReused(s1, s) || s.heads.valid || s.head != want {
			t.Fatalf("query %d: reused %v heads %+v head %q", i, warmReused(s1, s), s.heads, s.head)
		}
		prev = s
	}
}

// TestHeadWarmSupportedToUnsupportedFallsBack covers the warm resolver
// failing: a worktree that was supported (valid warm stamps) becomes
// unsupported between refreshes with the object id unchanged. observeWarm
// errors, that refresh counts the reason once and answers with one
// rev-parse, and the next refresh (now without valid stamps) counts again.
func TestHeadWarmSupportedToUnsupportedFallsBack(t *testing.T) {
	cases := []struct {
		name, reason string
		breakLayout  func(r *gitRepo)
	}{
		{"HEAD to a tag ref", fallbackHeadRefTarget, func(r *gitRepo) {
			r.git("tag", "v1")
			r.git("symbolic-ref", "HEAD", "refs/tags/v1")
		}},
		{"branch symref chain", fallbackHeadSymref, func(r *gitRepo) {
			r.git("branch", "other")
			r.git("symbolic-ref", "refs/heads/main", "refs/heads/other")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useFakeClock(t)
			h := newSnapshotHarness(t, "go")
			repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
			setRefTimes(t, repo, staleMtime)
			log := &gitProbeLog{}
			want := headOID(repo)

			s1 := h.refreshProbed(repo, nil, log)
			log.takeSpawns()
			if !s1.heads.valid || s1.head != want || want == "" {
				t.Fatalf("cold head %q stamps %+v, want valid stamps and %q", s1.head, s1.heads, want)
			}
			if got := log.counts(); len(got) != 0 {
				t.Fatalf("supported cold refresh fell back: %v", got)
			}

			tc.breakLayout(repo)
			if got := headOID(repo); got != want {
				t.Fatalf("layout change moved HEAD to %q, want %q", got, want)
			}

			prev := s1
			for i := 1; i <= 2; i++ {
				if i == 1 && !prev.heads.valid {
					t.Fatal("precondition: previous snapshot must hold valid warm stamps")
				}
				s := h.refreshProbed(repo, prev, log)
				if spawns := log.takeSpawns(); !reflect.DeepEqual(spawns, []string{"rev-parse"}) {
					t.Fatalf("refresh %d git %q, want exactly one rev-parse", i, spawns)
				}
				if got := log.counts(); !reflect.DeepEqual(got, map[string]int{tc.reason: i}) {
					t.Fatalf("fallbacks after refresh %d = %v, want %s %d times", i, got, tc.reason, i)
				}
				if s.head != want || s.heads.valid {
					t.Fatalf("refresh %d: head %q (want %q) stamps %+v", i, s.head, want, s.heads)
				}
				prev = s
			}
		})
	}
}

// TestHeadRacyRefRereadWithoutRevParse covers HEAD case 7: a commit that
// rewrites a racy loose ref at the same size and mtime is still found,
// because racy stamps are always re-read in process; once the stamps age
// out of the racy window the warm snapshot keeps its mapping and checkedAt
// and the stable path opens nothing.
func TestHeadRacyRefRereadWithoutRevParse(t *testing.T) {
	useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	setRefTimes(t, repo, staleMtime)
	gitDir, commonDir := repo.gitDirs()
	headPath, loose := filepath.Join(gitDir, "HEAD"), filepath.Join(commonDir, "refs", "heads", "main")
	chtime(t, loose, futureMtime)
	log := &gitProbeLog{}

	s1 := h.refreshProbed(repo, nil, log)
	log.takeSpawns()
	if !s1.heads.valid || !s1.heads.racy || !s1.heads.loose.exists {
		t.Fatalf("racy cold stamps = %+v", s1.heads)
	}
	s := h.refreshProbed(repo, s1, log)
	if spawns := log.takeSpawns(); !warmReused(s1, s) || len(spawns) != 0 {
		t.Fatalf("racy warm query: reused %v git %q", warmReused(s1, s), spawns)
	}
	_, total, ops := warmIO(t, s1)
	t.Logf("racy warm observation counted %d file ops %v", total, ops)
	if ops["open"] != 2 {
		t.Fatalf("racy warm observation opened %d files, want HEAD and the loose ref", ops["open"])
	}

	// Same size (one object id) and the same mtime: only a re-read sees it.
	commitBeta(repo)
	chtime(t, loose, futureMtime)
	if got := lstampOf(t, loose); got != s1.heads.loose {
		t.Fatalf("fixture: loose stamp %+v differs from %+v", got, s1.heads.loose)
	}
	s2 := h.refreshProbed(repo, s1, log)
	if want := headOID(repo); want == s1.head || s2.head != want {
		t.Fatalf("racy rewrite: head %q, git says %q", s2.head, want)
	}
	if spawns := log.takeSpawns(); countSub(spawns, "rev-parse") != 0 {
		t.Fatalf("racy rewrite ran rev-parse: %q", spawns)
	}
	assertStrings(t, "Beta", h.names(repo.root, "Beta"), "b.go:Beta")

	// Aging the ref stamps stands in for crossing the racy window: the hit
	// carries fresh HEAD metadata (a copy, not s2) with s2's mapping state.
	chtime(t, headPath, staleMtime)
	chtime(t, loose, staleMtime)
	s3 := h.refreshProbed(repo, s2, log)
	if spawns := log.takeSpawns(); !warmReused(s2, s3) || len(spawns) != 0 {
		t.Fatalf("crossing query: reused %v git %q", warmReused(s2, s3), spawns)
	}
	if !s3.heads.valid || s3.heads.racy || s3.head != s2.head || !reflect.DeepEqual(h.names(repo.root, "Beta"), []string{"b.go:Beta"}) {
		t.Fatalf("after crossing: heads %+v head %q", s3.heads, s3.head)
	}
	_, total, ops = warmIO(t, s3)
	t.Logf("aged warm observation counted %d file ops %v", total, ops)
	if total != 3 || ops["open"] != 0 {
		t.Fatalf("aged warm observation: %d ops %v, want 3 stats and no open", total, ops)
	}
	if got := log.counts(); len(got) != 0 {
		t.Fatalf("racy path fell back: %v", got)
	}
}

// TestHeadPackRefsBetweenQueries covers HEAD case 8: pack-refs moving the
// loose ref into packed-refs keeps the warm head without git, and a later
// commit writing a loose ref over the packed one is found without rev-parse.
func TestHeadPackRefsBetweenQueries(t *testing.T) {
	useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	setRefTimes(t, repo, staleMtime)
	_, commonDir := repo.gitDirs()
	log := &gitProbeLog{}
	s1 := h.refreshProbed(repo, nil, log)
	log.takeSpawns()
	if !s1.heads.loose.exists || s1.heads.packed.exists {
		t.Fatalf("cold stamps = %+v", s1.heads)
	}

	repo.git("pack-refs", "--all")
	if _, err := os.Lstat(filepath.Join(commonDir, "refs", "heads", "main")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("fixture: pack-refs left the loose ref: %v", err)
	}
	s2 := h.refreshProbed(repo, s1, log)
	if spawns := log.takeSpawns(); !warmReused(s1, s2) || len(spawns) != 0 {
		t.Fatalf("query after pack-refs: reused %v git %q", warmReused(s1, s2), spawns)
	}
	if s2.head != s1.head || s2.heads.loose.exists || !s2.heads.packed.exists {
		t.Fatalf("after pack-refs: head %q stamps %+v", s2.head, s2.heads)
	}
	chtime(t, filepath.Join(commonDir, "packed-refs"), staleMtime)
	s3 := h.refreshProbed(repo, s2, log)
	if spawns := log.takeSpawns(); !warmReused(s2, s3) || len(spawns) != 0 || s3.heads.racy {
		t.Fatalf("aged packed query: reused %v git %q stamps %+v", warmReused(s2, s3), spawns, s3.heads)
	}
	_, total, ops := warmIO(t, s3)
	t.Logf("packed warm observation counted %d file ops %v", total, ops)
	if total != 4 || ops["open"] != 0 {
		t.Fatalf("packed warm observation: %d ops %v, want 4 stats and no open", total, ops)
	}

	commitBeta(repo)
	s4 := h.refreshProbed(repo, s3, log)
	if want := headOID(repo); want == s1.head || s4.head != want || !s4.heads.loose.exists {
		t.Fatalf("loose over packed: head %q git %q stamps %+v", s4.head, want, s4.heads)
	}
	if spawns := log.takeSpawns(); countSub(spawns, "rev-parse") != 0 {
		t.Fatalf("loose over packed ran rev-parse: %q", spawns)
	}
	if got := log.counts(); len(got) != 0 {
		t.Fatalf("pack-refs path fell back: %v", got)
	}
}

// TestHeadStaticRevalidation pins the slow static-metadata check: queries
// before staticRevalidateInterval run no rev-parse (past the TTL only git
// status), the first query at the interval runs exactly one rev-parse while
// a warm hit keeps its checkedAt and mapping, and the next query runs no git.
func TestHeadStaticRevalidation(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	setRefTimes(t, repo, staleMtime)
	log := &gitProbeLog{}
	t0 := clock.Now()
	s1 := h.refreshProbed(repo, nil, log)
	log.takeSpawns()

	clock.advance(snapshotTTL)
	s2 := h.refreshProbed(repo, s1, log)
	if spawns := log.takeSpawns(); countSub(spawns, "rev-parse") != 0 || countSub(spawns, "status") != 1 {
		t.Fatalf("query past the TTL: git %q, want status and no rev-parse", spawns)
	}
	clock.advance(staticRevalidateInterval - snapshotTTL - time.Nanosecond)
	s3 := h.refreshProbed(repo, s2, log)
	if spawns := log.takeSpawns(); countSub(spawns, "rev-parse") != 0 || !s3.staticAt.Equal(t0) {
		t.Fatalf("query just before revalidation: git %q staticAt %v", spawns, s3.staticAt)
	}

	clock.advance(time.Nanosecond) // inside s3's TTL, at the interval
	s4 := h.refreshProbed(repo, s3, log)
	if spawns := log.takeSpawns(); !reflect.DeepEqual(spawns, []string{"rev-parse"}) {
		t.Fatalf("revalidation git %q, want exactly one rev-parse", spawns)
	}
	if !warmReused(s3, s4) || !s4.staticAt.Equal(clock.Now()) || !s4.heads.valid || s4.head != s3.head {
		t.Fatalf("revalidated hit: reused %v staticAt %v heads %+v", warmReused(s3, s4), s4.staticAt, s4.heads)
	}
	for i := 0; i < 2; i++ {
		s := h.refreshProbed(repo, s4, log)
		if spawns := log.takeSpawns(); !warmReused(s4, s) || len(spawns) != 0 || !s.staticAt.Equal(s4.staticAt) {
			t.Fatalf("query %d after revalidation: reused %v git %q", i, warmReused(s4, s), spawns)
		}
	}
	if got := log.counts(); len(got) != 0 {
		t.Fatalf("revalidation fell back: %v", got)
	}
}
