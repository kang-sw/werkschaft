package wsrationale

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// gitOutput runs git in root with extra environment and returns stdout.
func gitOutput(t *testing.T, root string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return string(out)
}

// TestParseCommitLogRoundTrip checks that ParseCommitLog reads the same
// per-commit fields as the uncached scan's parser for root, merge, empty,
// and whitespace-heavy commits, plus the cache-specific committer zone.
func TestParseCommitLogRoundTrip(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "1", "dir/b.txt": "2"},
		"root subject  \n\n## AI Context\n- first decision\n\n  trailing spaces  \n")
	runGit(t, root, "checkout", "-q", "-b", "side")
	commitFixture(t, root, "2026-01-02", map[string]string{"side.txt": "s"}, "side\n")
	runGit(t, root, "checkout", "-q", "-")
	commitFixture(t, root, "2026-01-03", map[string]string{"a.txt": "3"}, "main\n\n## Ticket Updates\n- 260101-feat-x: noted\n")
	merge := exec.Command("git", "merge", "--no-ff", "-m", "merge side", "side")
	merge.Dir = root
	merge.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-01-04T10:00:00+05:30", "GIT_COMMITTER_DATE=2026-01-04T11:30:00-07:00")
	if out, err := merge.CombinedOutput(); err != nil {
		t.Fatalf("merge: %v\n%s", err, out)
	}
	empty := exec.Command("git", "commit", "--allow-empty", "-m", "empty")
	empty.Dir = root
	empty.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-01-05T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-05T00:00:00Z")
	if out, err := empty.CombinedOutput(); err != nil {
		t.Fatalf("empty commit: %v\n%s", err, out)
	}

	args := append([]string{"log"}, CommitLogArgs()...)
	var parsed []Commit
	if err := ParseCommitLog(strings.NewReader(gitOutput(t, root, nil, args...)), func(c Commit) error {
		parsed = append(parsed, c)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	legacy, truncated, err := scanCommits(context.Background(), wsgit.ExecRunner{}, root, "", "", nil)
	if err != nil || truncated {
		t.Fatalf("scanCommits: %v truncated=%v", err, truncated)
	}
	if len(parsed) != len(legacy) || len(parsed) != 5 {
		t.Fatalf("parsed %d commits, legacy %d", len(parsed), len(legacy))
	}
	meta := strings.Fields(gitOutput(t, root, nil, "log", "--format=%H %ct %ci"))
	for i, c := range parsed {
		l := legacy[i]
		if c.Hash != l.hash || c.ParentCount != l.parentCount || c.Date != l.date || c.CommitterUnix != l.committerUnix ||
			c.Subject != l.subject || c.Body != l.body || !reflect.DeepEqual(c.Paths, l.paths) {
			t.Fatalf("commit %d differs:\ncache  %+v\nlegacy %+v", i, c, l)
		}
		// %ci is "YYYY-MM-DD HH:MM:SS +ZZZZ": five fields per line with %H %ct.
		hash, ct, tz := meta[i*5], meta[i*5+1], meta[i*5+4]
		if c.Hash != hash || strconv.FormatInt(c.CommitterUnix, 10) != ct || c.CommitterTZ != tz {
			t.Fatalf("commit %d committer fields = %s %d %s, want %s %s %s", i, c.Hash, c.CommitterUnix, c.CommitterTZ, hash, ct, tz)
		}
	}
	// Log order is newest first: empty (1 parent), merge (2), main (1),
	// side (1), root (0).
	for i, want := range []int{1, 2, 1, 1, 0} {
		if parsed[i].ParentCount != want || legacy[i].parentCount != want {
			t.Fatalf("commit %d parent count = cached %d legacy %d, want %d", i, parsed[i].ParentCount, legacy[i].parentCount, want)
		}
	}
	if parsed[1].CommitterTZ != "-0700" || parsed[0].CommitterTZ != "+0000" {
		t.Fatalf("zones = %q %q", parsed[0].CommitterTZ, parsed[1].CommitterTZ)
	}
	if parsed[0].Paths != nil || !reflect.DeepEqual(parsed[1].Paths, []string{"side.txt"}) {
		t.Fatalf("paths: empty=%v merge=%v", parsed[0].Paths, parsed[1].Paths)
	}

	// The callback's error stops parsing and is returned.
	stop := io.ErrUnexpectedEOF
	n := 0
	if err := ParseCommitLog(strings.NewReader(gitOutput(t, root, nil, args...)), func(Commit) error { n++; return stop }); err != stop || n != 1 {
		t.Fatalf("stop: err=%v n=%d", err, n)
	}
}

// TestParseCommitChunkParentCounts pins the widened %P field in both the
// uncached chunk parser and the cached log parser: root (empty %P), regular
// (one parent), merge (two), and octopus (three) commits keep every other
// field at its widened index.
func TestParseCommitChunkParentCounts(t *testing.T) {
	for _, tc := range []struct {
		parents string
		want    int
	}{
		{"", 0},
		{"parent1111", 1},
		{"parent1111 parent2222", 2},
		{"parent1111 parent2222 parent3333", 3},
	} {
		chunk := "hash1234" + fieldSep + tc.parents + fieldSep + "2026-01-02" + fieldSep + "1767312000" + fieldSep + "a subject" + fieldSep + "## AI Context\n- decision\n" + bodyEnd + "a.go\n"
		got, ok := parseCommitChunk(chunk)
		if !ok || got.parentCount != tc.want || got.hash != "hash1234" || got.date != "2026-01-02" ||
			got.committerUnix != 1767312000 || got.subject != "a subject" || !strings.Contains(got.body, "decision") ||
			!reflect.DeepEqual(got.paths, []string{"a.go"}) {
			t.Fatalf("parents %q: got %+v ok=%v, want parentCount %d", tc.parents, got, ok, tc.want)
		}

		cached := "hash1234" + fieldSep + tc.parents + fieldSep + "2026-01-02" + fieldSep + "1767312000" + fieldSep + "2026-01-02T03:04:05+09:00" + fieldSep + "a subject" + fieldSep + "## AI Context\n- decision\n" + bodyEnd + "a.go\n"
		gotCached, ok := parseCommitLogChunk(cached)
		if !ok || gotCached.ParentCount != tc.want || gotCached.Hash != "hash1234" || gotCached.Date != "2026-01-02" ||
			gotCached.CommitterUnix != 1767312000 || gotCached.CommitterTZ != "+0900" || gotCached.Subject != "a subject" ||
			!strings.Contains(gotCached.Body, "decision") || !reflect.DeepEqual(gotCached.Paths, []string{"a.go"}) {
			t.Fatalf("cached parents %q: got %+v ok=%v, want ParentCount %d", tc.parents, gotCached, ok, tc.want)
		}
	}
}

// TestBuildRecordsPropagatesParentCount checks that commit parent counts
// reach the records assemblePage later reads, in commit order.
func TestBuildRecordsPropagatesParentCount(t *testing.T) {
	records := testBuildRecords([]rawCommit{
		{hash: "merge", date: "2026-01-03", parentCount: 2, body: "## AI Context\n- merge decision\n"},
		{hash: "regular", date: "2026-01-02", parentCount: 1, body: "## AI Context\n- regular decision\n"},
		{hash: "root", date: "2026-01-01", parentCount: 0, body: "## AI Context\n- root decision\n"},
	}, nil)
	if len(records) != 3 {
		t.Fatalf("records = %+v, want 3", records)
	}
	for i, want := range []int{2, 1, 0} {
		if records[i].ParentCount != want {
			t.Fatalf("record %d (%s) ParentCount = %d, want %d", i, records[i].Hash, records[i].ParentCount, want)
		}
	}
}

// TestSinceFilterUnixMatchesGit compares SinceFilterUnix with git's own
// approxidate reading of the bare cushion date (rev-parse --since prints the
// resulting --max-age), pinning git's clock with GIT_TEST_DATE_NOW. It covers
// DST zones on both sides of the transition, where git keeps now's UTC offset.
func TestSinceFilterUnixMatchesGit(t *testing.T) {
	root := initRepo(t)
	zones := []string{""}
	if runtime.GOOS != "windows" {
		zones = append(zones, "America/New_York", "Australia/Lord_Howe", "Asia/Seoul", "UTC")
	}
	nows := []int64{
		time.Date(2026, 12, 14, 6, 30, 45, 0, time.UTC).Unix(),
		time.Date(2026, 7, 2, 23, 59, 1, 0, time.UTC).Unix(),
		time.Date(2026, 3, 8, 7, 15, 0, 0, time.UTC).Unix(),
	}
	sinces := []string{"2026-01-08", "2026-03-15", "2026-07-08", "2026-11-08", "2026-12-21", "2027-01-30", "2024-03-07", "1999-03-07"}
	for _, zone := range zones {
		loc := time.Local
		var env []string
		if zone != "" {
			var err error
			if loc, err = time.LoadLocation(zone); err != nil {
				t.Logf("skip zone %s: %v", zone, err)
				continue
			}
			env = append(env, "TZ="+zone)
		}
		for _, nowUnix := range nows {
			for _, since := range sinces {
				date, _ := time.Parse("2006-01-02", since)
				cushion := date.AddDate(0, 0, -7).Format("2006-01-02")
				out := gitOutput(t, root, append(env, "GIT_TEST_DATE_NOW="+strconv.FormatInt(nowUnix, 10)), "rev-parse", "--since="+cushion)
				want, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(out), "--max-age="), 10, 64)
				if err != nil {
					t.Fatalf("rev-parse output %q: %v", out, err)
				}
				got, err := SinceFilterUnix(since, time.Unix(nowUnix, 0).In(loc))
				if err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("zone %q now %d since %s: got %d (%s), git %d (%s)", zone, nowUnix, since,
						got, time.Unix(got, 0).In(loc), want, time.Unix(want, 0).In(loc))
				}
			}
		}
	}
	if _, err := SinceFilterUnix("--all", time.Now()); err == nil {
		t.Fatal("malformed since accepted")
	}
}

// TestSinceFilterUnixInclusiveSelection checks git log --since-as-filter keeps
// commits whose committer timestamp equals the boundary and drops one second
// earlier, matching CommitQuery.SinceUnix's >= contract.
func TestSinceFilterUnixInclusiveSelection(t *testing.T) {
	root := initRepo(t)
	now := time.Date(2026, 12, 14, 6, 30, 45, 0, time.UTC)
	since := "2026-06-10"
	boundary, err := SinceFilterUnix(since, now.In(time.Local))
	if err != nil {
		t.Fatal(err)
	}
	for _, delta := range []int64{-1, 0, 1} {
		cmd := exec.Command("git", "commit", "--allow-empty", "-m", "c"+strconv.FormatInt(delta, 10))
		cmd.Dir = root
		stamp := "@" + strconv.FormatInt(boundary+delta, 10) + " +0000"
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("commit: %v\n%s", err, out)
		}
	}
	out := gitOutput(t, root, []string{"GIT_TEST_DATE_NOW=" + strconv.FormatInt(now.Unix(), 10)},
		"log", "--since-as-filter=2026-06-03", "--format=%s")
	if got := strings.Fields(out); !reflect.DeepEqual(got, []string{"c1", "c0"}) {
		t.Fatalf("selected %v, want [c1 c0]", got)
	}
}

// cancelingSource cancels the caller's context and fails, as a cache source
// does when the query is canceled mid-read.
type cancelingSource struct{ cancel context.CancelFunc }

func (s cancelingSource) Commits(ctx context.Context, _ string, _ CommitQuery) (CommitSet, bool, error) {
	s.cancel()
	<-ctx.Done()
	return CommitSet{}, false, ctx.Err()
}

func TestQueryScanSkipsGitFallbackAfterSourceCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner := &blockingMockRunner{}
	_, err := Query(ctx, runner, t.TempDir(), Options{CommitSource: cancelingSource{cancel: cancel}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Query after source cancellation: err=%v, want context.Canceled", err)
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.streamCalled || runner.runGitCalled {
		t.Fatalf("git fallback started on a done context (stream=%v run=%v)", runner.streamCalled, runner.runGitCalled)
	}
}

type fakeCommitSource struct {
	set     CommitSet
	queries []CommitQuery
}

func (s *fakeCommitSource) Commits(_ context.Context, _ string, q CommitQuery) (CommitSet, bool, error) {
	s.queries = append(s.queries, q)
	return s.set, true, nil
}

// TestQueryScanReportsCommitSourceTruncatedAt checks that Query propagates
// CommitSet.TruncatedAt into Result.Truncated and Result.Omitted, including
// since-filtered scans whose post-filter commit slice is empty.
func TestQueryScanReportsCommitSourceTruncatedAt(t *testing.T) {
	sampleCommits := []Commit{
		{
			Hash:          "1111111111111111111111111111111111111111",
			Date:          "2026-01-02",
			CommitterUnix: 1767312000,
			CommitterTZ:   "+0000",
			Subject:       "feat: first",
			Body:          "## AI Context\n- first rationale\n",
		},
		{
			Hash:          "2222222222222222222222222222222222222222",
			Date:          "2026-01-01",
			CommitterUnix: 1767225600,
			CommitterTZ:   "+0000",
			Subject:       "feat: second",
			Body:          "## AI Context\n- second rationale\n",
		},
	}

	cases := []struct {
		name          string
		opts          Options
		set           CommitSet
		wantTruncated bool
		wantOmitted   []string
		wantScanned   int
		wantSince     string
		wantSinceUnix bool
	}{
		{
			name:          "unfiltered_capped",
			opts:          Options{},
			set:           CommitSet{Commits: sampleCommits, TruncatedAt: 123},
			wantTruncated: true,
			wantOmitted:   []string{"truncated at 123"},
			wantScanned:   2,
		},
		{
			name:          "since_empty_match_capped",
			opts:          Options{Since: "2026-06-01"},
			set:           CommitSet{Commits: nil, TruncatedAt: 50},
			wantTruncated: true,
			wantOmitted:   []string{"truncated at 50"},
			wantScanned:   0,
			wantSince:     "2026-06-01",
			wantSinceUnix: true,
		},
		{
			name:          "uncapped",
			opts:          Options{},
			set:           CommitSet{Commits: sampleCommits, TruncatedAt: 0},
			wantTruncated: false,
			wantOmitted:   nil,
			wantScanned:   2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()

			src := &fakeCommitSource{set: tc.set}
			runner := &blockingMockRunner{}
			opts := tc.opts
			opts.CommitSource = src

			res, err := Query(ctx, runner, t.TempDir(), opts)
			if err != nil {
				t.Fatalf("Query: %v", err)
			}
			if res.Truncated != tc.wantTruncated {
				t.Fatalf("Truncated = %v, want %v", res.Truncated, tc.wantTruncated)
			}
			if !reflect.DeepEqual(res.Omitted, tc.wantOmitted) {
				t.Fatalf("Omitted = %v, want %v", res.Omitted, tc.wantOmitted)
			}
			if res.ScannedCommits != tc.wantScanned {
				t.Fatalf("ScannedCommits = %d, want %d", res.ScannedCommits, tc.wantScanned)
			}
			if len(src.queries) != 1 {
				t.Fatalf("CommitSource called %d times, want 1", len(src.queries))
			}
			if src.queries[0].Since != tc.wantSince {
				t.Fatalf("CommitQuery.Since = %q, want %q", src.queries[0].Since, tc.wantSince)
			}
			if gotSinceUnix := src.queries[0].SinceUnix > 0; gotSinceUnix != tc.wantSinceUnix {
				t.Fatalf("CommitQuery.SinceUnix = %d (non-zero=%v), want non-zero=%v", src.queries[0].SinceUnix, gotSinceUnix, tc.wantSinceUnix)
			}
			runner.mu.Lock()
			defer runner.mu.Unlock()
			if runner.streamCalled || runner.runGitCalled {
				t.Fatalf("unexpected git fallback (stream=%v run=%v)", runner.streamCalled, runner.runGitCalled)
			}
		})
	}
}

func TestLiteralPathScanCap(t *testing.T) {
	oldCap := scanCap
	scanCap = 2
	t.Cleanup(func() { scanCap = oldCap })
	root := initRepo(t)
	for i, path := range []string{"src/a.go", "src/b.go", "src/note.txt", "src-old/c.go", "other"} {
		commitFixture(t, root, "2026-01-0"+strconv.Itoa(i+1), map[string]string{path: "x"},
			path+"\n\n## AI Context\n- decision "+path+"\n")
	}
	log := gitOutput(t, root, nil, append([]string{"log"}, CommitLogArgs()...)...)
	src := &fakeCommitSource{}
	if err := ParseCommitLog(strings.NewReader(log), func(c Commit) error {
		src.set.Commits = append(src.set.Commits, c)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Force different source and selection orders to catch accidental reuse.
	slices.Reverse(src.set.Commits)
	for _, tc := range []struct {
		name      string
		paths     []string
		scanned   int
		truncated bool
	}{
		{"below", []string{"src/a.go"}, 1, false},
		{"at", []string{"src/a.go", "src/b.go"}, 2, false},
		{"above", []string{"src"}, 2, true},
		{"before_glob", []string{"src/*.go"}, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{Paths: tc.paths, Detail: DetailFull}
			want := query(t, root, opts)
			if want.ScannedCommits != tc.scanned || want.Truncated != tc.truncated {
				t.Fatalf("bad raw scan: %+v", want)
			}
			opts.CommitSource = src
			got := query(t, root, opts)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("cached %+v, want %+v", got, want)
			}
			specs := scanPathspecs(opts)
			raw, _, err := scanCommits(context.Background(), wsgit.ExecRunner{}, root, "", "", specs)
			if err != nil {
				t.Fatal(err)
			}
			selected, window, served := sourceCommits(context.Background(), src, wsgit.ExecRunner{}, root, "", specs)
			if !served || !reflect.DeepEqual(selected, raw) || (window != 0) != tc.truncated {
				t.Fatalf("selected %+v window=%d served=%v, want %+v", selected, window, served, raw)
			}
		})
	}
}

// fakeOIDSource serves commits by OID and fails the test on a full read.
type fakeOIDSource struct {
	t      *testing.T
	byOID  map[string]Commit
	mutate func(commits []Commit) ([]Commit, bool, error)
	calls  int
}

func (s *fakeOIDSource) Commits(context.Context, string, CommitQuery) (CommitSet, bool, error) {
	s.t.Error("path scan loaded the whole history")
	return CommitSet{}, false, nil
}

func (s *fakeOIDSource) CommitsByOIDs(_ context.Context, _ string, oids []string) ([]Commit, bool, error) {
	s.calls++
	out := make([]Commit, len(oids))
	for i, oid := range oids {
		out[i] = s.byOID[oid]
	}
	if s.mutate != nil {
		return s.mutate(out)
	}
	return out, true, nil
}

// TestLiteralPathOIDSource checks that a source with CommitsByOIDs reads only
// the commits Git selects, with the results of a raw scan, and that an answer
// that does not match the selection is not served.
func TestLiteralPathOIDSource(t *testing.T) {
	oldCap := scanCap
	scanCap = 2
	t.Cleanup(func() { scanCap = oldCap })
	root := initRepo(t)
	for i, path := range []string{"src/a.go", "src/b.go", "src/note.txt", "other"} {
		commitFixture(t, root, "2026-01-0"+strconv.Itoa(i+1), map[string]string{path: "x"},
			path+"\n\n## AI Context\n- decision "+path+"\n")
	}
	byOID := map[string]Commit{}
	log := gitOutput(t, root, nil, append([]string{"log"}, CommitLogArgs()...)...)
	if err := ParseCommitLog(strings.NewReader(log), func(c Commit) error {
		byOID[c.Hash] = c
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path          string
		calls, window int
	}{{"src/a.go", 1, 0}, {"src", 1, 2}, {"absent", 0, 0}} {
		t.Run(tc.path, func(t *testing.T) {
			src := &fakeOIDSource{t: t, byOID: byOID}
			opts := Options{Paths: []string{tc.path}, Detail: DetailFull}
			specs := scanPathspecs(opts)
			raw, _, err := scanCommits(context.Background(), wsgit.ExecRunner{}, root, "", "", specs)
			if err != nil {
				t.Fatal(err)
			}
			selected, window, served := sourceCommits(context.Background(), src, wsgit.ExecRunner{}, root, "", specs)
			if !served || window != tc.window || src.calls != tc.calls || len(selected) != len(raw) || (len(raw) > 0 && !reflect.DeepEqual(selected, raw)) {
				t.Fatalf("selected %+v window=%d served=%v calls=%d, want %+v", selected, window, served, src.calls, raw)
			}
			want := query(t, root, opts)
			opts.CommitSource = src
			if got := query(t, root, opts); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
	for name, mutate := range map[string]func([]Commit) ([]Commit, bool, error){
		"error":      func(c []Commit) ([]Commit, bool, error) { return c, true, errors.New("db") },
		"not_served": func(c []Commit) ([]Commit, bool, error) { return c, false, nil },
		"short":      func(c []Commit) ([]Commit, bool, error) { return c[1:], true, nil },
		"order":      func(c []Commit) ([]Commit, bool, error) { slices.Reverse(c); return c, true, nil },
		"no_date":    func(c []Commit) ([]Commit, bool, error) { c[1].Date = ""; return c, true, nil },
	} {
		t.Run(name, func(t *testing.T) {
			src := &fakeOIDSource{t: t, byOID: byOID, mutate: mutate}
			specs := scanPathspecs(Options{Paths: []string{"src"}})
			if got, _, served := sourceCommits(context.Background(), src, wsgit.ExecRunner{}, root, "", specs); served || got != nil || src.calls != 1 {
				t.Fatalf("got %+v served=%v calls=%d, want an unserved answer", got, served, src.calls)
			}
		})
	}
}

func TestLiteralPathSourceContextDone(t *testing.T) {
	// Let the source end the caller's fake context at a known checkpoint.
	prev := scanTimeout
	scanTimeout = 0
	t.Cleanup(func() { scanTimeout = prev })
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			ctx := newCountdownContext(1, cause)
			defer ctx.cancel()
			src := postLoadCancelingSource{cancel: func() {
				ctx.remaining = 0
				ctx.cancel()
			}}
			runner := &blockingMockRunner{}
			_, err := Query(ctx, runner, t.TempDir(), Options{Paths: []string{"src"}, CommitSource: src})
			if !errors.Is(err, cause) || runner.streamCalled || runner.runGitCalled {
				t.Fatalf("err=%v stream=%v run=%v, want %v without Git", err, runner.streamCalled, runner.runGitCalled, cause)
			}
		})
	}
}

func TestPathScanTimeoutAdvice(t *testing.T) {
	for _, tc := range []struct {
		name      string
		opts      Options
		wantSince string
	}{
		{"default", Options{}, ""},
		{"commit", Options{Kinds: []string{"commit"}}, "2026-02-01"},
		{"text", Options{Kinds: []string{"commit"}, Query: "ranking"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			opts.Paths = []string{"src"}
			opts.Since = "2026-02-01"
			if got := scanSince(opts, opts.Since, true); got != tc.wantSince {
				t.Fatalf("scanSince=%q, want %q", got, tc.wantSince)
			}
			_, err := Query(context.Background(), plainLogRunner{err: context.DeadlineExceeded}, t.TempDir(), opts)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected deadline, got %v", err)
			}
			for _, part := range []string{"narrow paths", "since", "without a tokenized text query", "exclude ticket", `kinds: ["commit"]`} {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("missing %q in %v", part, err)
				}
			}
		})
	}
}
