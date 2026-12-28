package wscodeindex

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// These tests cover which listed files SearchUsage reads, which it only
// counts, and in what order it opens them.

const usageCallFile = "package p\n\nfunc f() { TgCall() }\n"

// usageOversize is usageCallFile padded past the parse bound.
func usageOversize() string {
	const pad = "// pad\n"
	return usageCallFile + strings.Repeat(pad, maxExtractSourceBytes/len(pad)+1)
}

// usageGuard is an OpenDirty that logs every handle it is asked for, apart
// from whether the file's content is read: a file blind selects is handed out
// open for writing only, so on every platform its handle can be inspected but
// a read of it fails, and the search then reports it as unreadable. It has no
// lock because OpenDirty is documented as serial; -race checks that.
type usageGuard struct {
	t      *testing.T
	root   string
	opened []string
	deny   func(rel string) error
	blind  func(rel string) bool
	before func(rel, abs string) // runs after the search's Lstat
}

func (g *usageGuard) open(abs string) (*os.File, error) {
	rel, err := filepath.Rel(g.root, abs)
	if err != nil {
		g.t.Errorf("opened %s outside the root: %v", abs, err)
		return nil, err
	}
	rel = filepath.ToSlash(rel)
	g.opened = append(g.opened, rel)
	if g.deny != nil {
		if err := g.deny(rel); err != nil {
			return nil, err
		}
	}
	if g.before != nil {
		g.before(rel, abs)
	}
	if g.blind != nil && g.blind(rel) {
		return os.OpenFile(abs, os.O_WRONLY, 0)
	}
	return os.Open(abs)
}

// guarded returns the options of repo with g as its OpenDirty.
func (h *managerHarness) guarded(repo *gitRepo, g *usageGuard) Options {
	g.t, g.root = h.t, repo.root
	opts := h.usageOpts(repo)
	opts.OpenDirty = g.open
	return opts
}

// usageUnread is the number of files res reports as not read.
func usageUnread(res UsageResult) int {
	for _, note := range res.Notes {
		var n int
		if got, err := fmt.Sscanf(note, "Files not read for classification (%d)", &n); got == 1 && err == nil {
			return n
		}
	}
	return 0
}

func usageHasNote(res UsageResult, part string) bool {
	return slices.ContainsFunc(res.Notes, func(note string) bool { return strings.Contains(note, part) })
}

func assertNoLowerBound(t *testing.T, res UsageResult) {
	t.Helper()
	if slices.ContainsFunc(res.Notes, LowerBoundNote) {
		t.Fatalf("lower-bound note in %q", res.Notes)
	}
}

func notGo(rel string) bool { return !strings.HasSuffix(rel, ".go") }

func usageCallQuery(limit int) Query {
	return Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall}, Limit: limit}
}

func TestSearchUsageCodeAfterManyTextFiles(t *testing.T) {
	h := newUsageHarness(t, "go")
	files := map[string]string{
		"y.go": usageCallFile,
		"z.go": "package p\n\n// TgCall is named here\nvar s = \"TgCall\"\n",
	}
	want := []string{"y.go", "z.go"}
	const text = UsageFileCap + 10
	for i := 0; i < text; i++ {
		name, body := fmt.Sprintf("a%03d.md", i), "TgCall()\n"
		if i%2 == 1 {
			name, body = fmt.Sprintf("a%03d.json", i), "{\"k\": \"TgCall()\"}\n"
		}
		files[name] = body
		want = append(want, name)
	}
	repo := newGitRepo(t, files)
	guard := &usageGuard{blind: notGo}
	res := h.usage(h.guarded(repo, guard),
		Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall, KindComment, KindString}, Limit: 100})
	assertStrings(t, "rows", usageLines(res),
		"y.go:3 possible_call t1 TgCall syntactic-call", "z.go:3 comment t1", "z.go:4 string t1")
	assertNoLowerBound(t, res)
	if got := usageUnread(res); got != text || !res.Incomplete {
		t.Fatalf("%d files reported unread, want %d; incomplete %v", got, text, res.Incomplete)
	}
	if usageHasNote(res, "unreadable") {
		t.Fatalf("a file without a code grammar was read: %q", res.Notes)
	}
	// Each file is opened once for its guard, code first.
	assertStrings(t, "opened", guard.opened, want...)
}

// Exactly UsageFileCap code files whose rows reach the early-exit threshold
// with the last of them: the text files around them are no further candidate.
func TestSearchUsageFullCapWithTextFiles(t *testing.T) {
	h := newUsageHarness(t, "go")
	files := usageCallFiles(UsageFileCap, "TgCall()")
	for _, p := range []string{"a.md", "f100.json", "zz.json", "zz.md"} {
		files[p] = "TgCall()\n"
	}
	res := h.usage(h.usageOpts(newGitRepo(t, files)), usageCallQuery(UsageFileCap-1))
	if res.Confirmed != UsageFileCap || len(res.Rows) != UsageFileCap-1 {
		t.Fatalf("confirmed %d, %d rows", res.Confirmed, len(res.Rows))
	}
	assertNoLowerBound(t, res)
	if got := usageUnread(res); got != 4 || !res.Incomplete {
		t.Fatalf("%d files reported unread, want 4; incomplete %v", got, res.Incomplete)
	}
}

func TestSearchUsagePagesAmongTextFiles(t *testing.T) {
	h := newUsageHarness(t, "go")
	const code, limit = 12, 3
	files := usageCallFiles(code, "TgCall()\n\tTgCall()")
	for i := 0; i < code; i++ {
		files[fmt.Sprintf("f%03d.md", i)] = "TgCall()\n"
	}
	files["a.json"] = "\"TgCall\"\n"
	opts := h.usageOpts(newGitRepo(t, files))
	all := h.usage(opts, usageCallQuery(100))
	assertNoLowerBound(t, all)
	if len(all.Rows) != 2*code || usageUnread(all) != code+1 {
		t.Fatalf("%d rows, %d files unread", len(all.Rows), usageUnread(all))
	}
	var paged []Row
	for offset := 0; offset < 2*code; offset += limit {
		q := usageCallQuery(limit)
		q.Offset = offset
		res := h.usage(opts, q)
		// Rows holds the first offset+limit rows; the caller cuts the page.
		paged = append(paged, res.Rows[offset:]...)
		if last := offset+limit == 2*code; slices.Contains(res.Notes, usageEarlyExitNote) == last {
			t.Fatalf("offset %d: notes %q", offset, res.Notes)
		}
		for i := 0; i < 3; i++ {
			if again := h.usage(opts, q); !reflect.DeepEqual(again, res) {
				t.Fatalf("offset %d: repeated search gave %+v, first %+v", offset, again, res)
			}
		}
	}
	assertStrings(t, "pages", usageLines(UsageResult{Rows: paged}), usageLines(all)...)
}

// A filled page leaves the text files and the rest of the code files alone:
// Include, which runs before any file system call on a path, never sees them.
func TestSearchUsageEarlyExitIsLazy(t *testing.T) {
	h := newUsageHarness(t, "go")
	h.m.slots = make(chan struct{}, 1)
	files := usageCallFiles(40, "TgCall()")
	for i := 0; i < 20; i++ {
		files[fmt.Sprintf("a%03d.md", i)] = "TgCall()\n"
	}
	repo := newGitRepo(t, files)
	guard, log := &usageGuard{}, &scopeIncludeLog{}
	q := usageCallQuery(1)
	q.Include = log.include
	res := h.usage(h.guarded(repo, guard), q)
	if !slices.Contains(res.Notes, usageEarlyExitNote) || usageUnread(res) != 0 {
		t.Fatalf("notes %q", res.Notes)
	}
	// The merger stops at the candidate after the threshold-th. By then the
	// reader can be ahead by the pipeline window and the one file it holds.
	threshold, window := q.Limit+1, 2*cap(h.m.slots)
	most := threshold + 1 + window + 1
	for what, paths := range map[string][]string{"included": log.paths(), "opened": guard.opened} {
		if len(paths) <= threshold || len(paths) > most || slices.ContainsFunc(paths, notGo) {
			t.Errorf("%s %q, want %d to %d code files", what, paths, threshold+1, most)
		}
	}
}

// With no literal to prefilter by, git lists every text file, so the unread
// count includes files that hold no match.
func TestSearchUsageUnreadWithoutPrefilter(t *testing.T) {
	const pattern = `[0-9]{9}`
	tp, err := compileText(Query{Pattern: pattern})
	if err != nil || len(tp.prefilter) != 0 {
		t.Fatalf("prefilter %q, %v; the test needs a pattern without one", tp.prefilter, err)
	}
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"hit.go": "package p\n\nvar n = 123456789\n", "miss.go": "package p\n",
		"hit.md": "123456789\n", "miss.md": "nothing\n", "miss.json": "{}\n",
	})
	res := h.usage(h.usageOpts(repo), Query{Pattern: pattern, Kinds: []string{KindCode}, Limit: 10})
	assertStrings(t, "rows", usageLines(res), "hit.go:3 code t1")
	if got := usageUnread(res); got != 3 || !res.Incomplete {
		t.Fatalf("%d files reported unread, want 3; incomplete %v", got, res.Incomplete)
	}
}

func TestSearchUsageUnreadGuards(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"a.go": usageCallFile, "big.go": usageOversize(), "note.md": "TgCall()\n", "secret.md": "TgCall()\n",
	})
	// Only the opened handle shows that alias.txt is secret.md.
	secret := filepath.Join(repo.root, "secret.md")
	if err := os.Link(secret, filepath.Join(repo.root, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	protect := func(rel string) error {
		want, err := os.Stat(secret)
		if err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(repo.root, rel))
		if err != nil {
			return err
		}
		defer f.Close()
		if got, err := f.Stat(); err != nil || os.SameFile(want, got) {
			return fs.ErrNotExist
		}
		return nil
	}
	denyAll := func(err error) func(string) error {
		return func(rel string) error {
			if rel == "a.go" {
				return nil
			}
			return err
		}
	}
	every := []string{"a.go", "big.go", "alias.txt", "note.md", "secret.md"}
	for _, tc := range []struct {
		name       string
		include    func(string) bool
		deny       func(string) error
		opened     []string
		unread     int
		skipped    bool
		incomplete bool
	}{
		{"unguarded", nil, nil, every, 4, false, true},
		{"Include rejects", func(rel string) bool { return rel == "a.go" }, nil, []string{"a.go"}, 0, false, false},
		{"protected file and its alias", nil, protect, every, 2, false, true},
		{"all denied as not found", nil, denyAll(fs.ErrNotExist), every, 0, false, false},
		{"all unreadable", nil, denyAll(fs.ErrPermission), every, 0, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guard := &usageGuard{deny: tc.deny}
			q := usageCallQuery(10)
			q.Include = tc.include
			res := h.usage(h.guarded(repo, guard), q)
			assertStrings(t, "rows", usageLines(res), "a.go:3 possible_call t1 TgCall syntactic-call")
			assertStrings(t, "opened", guard.opened, tc.opened...)
			if got := usageUnread(res); got != tc.unread || usageHasNote(res, "4 files unreadable") != tc.skipped || res.Incomplete != tc.incomplete {
				t.Fatalf("%d files reported unread, want %d; incomplete %v, want %v; notes %q",
					got, tc.unread, res.Incomplete, tc.incomplete, res.Notes)
			}
			if !tc.incomplete {
				assertStrings(t, "notes", res.Notes, UsageNotePossibleCall)
			}
		})
	}
}

// Files that are only counted are opened for the guards but never read, and
// neither the file bound nor the scan budget applies to them.
func TestSearchUsageUnreadContent(t *testing.T) {
	h := newUsageHarness(t, "go")
	big := strings.Repeat("TgCall()\n", 8<<10)
	repo := newGitRepo(t, map[string]string{
		"a.go": usageCallFile, "m.go": usageOversize(), "z.go": usageCallFile,
		"b.json": big, "b.md": big,
	})
	search := func(t *testing.T, scanBytes int, blind ...string) (UsageResult, []string) {
		t.Helper()
		guard := &usageGuard{blind: func(rel string) bool { return slices.Contains(blind, rel) }}
		lim := defaultTextLimits
		lim.fileBytes, lim.scanBytes = 1<<10, int64(scanBytes)
		res, err := h.m.searchUsage(context.Background(), h.guarded(repo, guard), usageCallQuery(10), true, lim)
		if err != nil {
			t.Fatal(err)
		}
		return res, guard.opened
	}
	const budget = 2 * len(usageCallFile) // exactly the code files in bounds
	unread := []string{"m.go", "b.json", "b.md"}

	res, opened := search(t, budget, unread...)
	assertStrings(t, "rows", usageLines(res),
		"a.go:3 possible_call t1 TgCall syntactic-call", "z.go:3 possible_call t1 TgCall syntactic-call")
	// The oversize code file is guarded in its place among the code files,
	// the files without a grammar after all of them.
	assertStrings(t, "opened", opened, "a.go", "m.go", "z.go", "b.json", "b.md")
	if usageUnread(res) != len(unread) || usageHasNote(res, "usage search incomplete") {
		t.Fatalf("notes %q", res.Notes)
	}

	// Controls: a read of a blind handle and a spent budget both show.
	if res, _ := search(t, budget, append(unread, "z.go")...); !usageHasNote(res, "1 files unreadable") || res.Confirmed != 1 {
		t.Fatalf("read of a write-only handle not reported: confirmed %d, notes %q", res.Confirmed, res.Notes)
	}
	if res, _ := search(t, budget-1, unread...); !usageHasNote(res, "read budget") || res.Confirmed != 1 {
		t.Fatalf("spent budget not reported: confirmed %d, notes %q", res.Confirmed, res.Notes)
	}
}

// The size of the opened file decides, not the one checked before the open.
func TestSearchUsageSizeChangesOnOpen(t *testing.T) {
	h := newUsageHarness(t, "go")
	resize := func(body string) func(*testing.T, string) {
		return func(t *testing.T, abs string) {
			// WriteFile keeps the file's identity, so only its size changes.
			if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
				t.Error(err)
			}
		}
	}
	for _, tc := range []struct {
		name, body string
		change     func(*testing.T, string)
		blind      bool
		rows       []string
		unread     int
	}{
		{"grows past the parse bound", usageCallFile, resize(usageOversize()), true, nil, 1},
		{"shrinks below it", usageOversize(), resize(usageCallFile), false, []string{"a.go:3 possible_call t1 TgCall syntactic-call"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newGitRepo(t, map[string]string{"a.go": tc.body})
			guard := &usageGuard{
				before: func(_, abs string) { tc.change(t, abs) },
				blind:  func(string) bool { return tc.blind },
			}
			res := h.usage(h.guarded(repo, guard), usageCallQuery(10))
			assertStrings(t, "rows", usageLines(res), tc.rows...)
			assertStrings(t, "opened", guard.opened, "a.go")
			if usageUnread(res) != tc.unread || res.Incomplete != (tc.unread > 0) || usageHasNote(res, "unreadable") {
				t.Fatalf("incomplete %v, notes %q", res.Incomplete, res.Notes)
			}
		})
	}
}
