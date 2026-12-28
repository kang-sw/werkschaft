package wscodeindex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The text search tests run the real git binary against temp repositories
// with an isolated HOME and git config (gitTestEnv); none reaches the network.

func textOpts(r *gitRepo) Options {
	return Options{Root: r.root, Env: r.env}
}

// textHits renders rows as path:line:text.
func textHits(rows []Row) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%s:%d:%s", r.Path, r.Start, r.Sig))
	}
	return out
}

func searchTextT(t *testing.T, opts Options, q Query, respectIgnore bool) ([]Row, int) {
	t.Helper()
	rows, n, err := SearchText(context.Background(), opts, q, respectIgnore)
	if err != nil {
		t.Fatalf("SearchText(%q): %v", q.Pattern, err)
	}
	return rows, n
}

func TestSearchTextTrackedUntrackedAndExcludes(t *testing.T) {
	repo := newGitRepo(t, map[string]string{
		"a.txt":      "zero\nhello one\nhello two\n",
		".gitignore": "ignored.txt\n",
	})
	repo.write("dir with space/u n.txt", "say hello\n")
	repo.write("-dash.txt", "-e hello\n")
	repo.write("ignored.txt", "hello ignored\n")
	repo.write("bin.dat", "a\x00b hello\n")
	repo.write("nested/.git/HEAD", "hello\n")
	repo.symlink("a.txt", "link.txt") // never listed: git grep skips symlinks

	rows, n := searchTextT(t, textOpts(repo), Query{Pattern: "hello", Limit: 100}, true)
	assertStrings(t, "standard excludes", textHits(rows),
		"-dash.txt:1:-e hello", "a.txt:2:hello one", "a.txt:3:hello two", "dir with space/u n.txt:1:say hello")
	if n != 4 {
		t.Fatalf("count = %d, want 4", n)
	}
	for _, r := range rows {
		if r.Kind != kindText || r.Tier != tierText || r.Start != r.End || r.QName != "" || r.Name != "" {
			t.Fatalf("row shape %+v", r)
		}
	}

	rows, n = searchTextT(t, textOpts(repo), Query{Pattern: "hello", Limit: 100}, false)
	if n != 5 || !strings.Contains(strings.Join(textHits(rows), "\n"), "ignored.txt:1:hello ignored") {
		t.Fatalf("respect_ignore=false: n=%d rows=%v", n, textHits(rows))
	}
}

func TestSearchTextRE2Semantics(t *testing.T) {
	repo := newGitRepo(t, map[string]string{
		"kelvin.txt": "Kelvin\nkelvin\n",
		"ecole.txt":  "école\nÉCOLE\nECOLE\n",
		"meta.txt":   "a.b\naxb\n",
		"crlf.txt":   "foo\r\nfoo bar\r\n",
		"cjk.txt":    "日本語\n日本\n",
		"dash.txt":   "--flag value\n",
	})
	opts := textOpts(repo)
	cases := []struct {
		name string
		q    Query
		want []string
	}{
		{"kelvin fold", Query{Pattern: "kelvin", CaseInsensitive: true},
			[]string{"kelvin.txt:1:Kelvin", "kelvin.txt:2:kelvin"}},
		{"non-ascii fold", Query{Pattern: "ÉCOLE", CaseInsensitive: true},
			[]string{"ecole.txt:1:école", "ecole.txt:2:ÉCOLE"}},
		{"inline fold flag", Query{Pattern: "(?i)école"},
			[]string{"ecole.txt:1:école", "ecole.txt:2:ÉCOLE"}},
		{"literal", Query{Pattern: "a.b", Literal: true}, []string{"meta.txt:1:a.b"}},
		{"regex", Query{Pattern: "a.b"}, []string{"meta.txt:1:a.b", "meta.txt:2:axb"}},
		{"crlf anchor", Query{Pattern: "^foo$"}, []string{"crlf.txt:1:foo"}},
		{"exact bytes", Query{Pattern: "日本語"}, []string{"cjk.txt:1:日本語"}},
		{"leading dashes", Query{Pattern: "--flag", Literal: true}, []string{"dash.txt:1:--flag value"}},
		{"no literal", Query{Pattern: `^\S\S$`}, []string{"cjk.txt:2:日本"}},
		{"spans lines", Query{Pattern: "foo\nbar"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.q.Limit = 100
			rows, n := searchTextT(t, opts, tc.q, true)
			assertStrings(t, tc.name, textHits(rows), tc.want...)
			if n != len(tc.want) {
				t.Fatalf("count = %d, want %d", n, len(tc.want))
			}
		})
	}
	if _, _, err := SearchText(context.Background(), opts, Query{Pattern: "("}, true); err == nil {
		t.Fatal("invalid RE2 pattern accepted")
	}
	if _, _, err := SearchText(context.Background(), opts, Query{}, true); err == nil {
		t.Fatal("empty pattern accepted")
	}
}

func TestTextPrefilter(t *testing.T) {
	cases := []struct {
		q          Query
		prefilter  []string
		fold       bool
		impossible bool
	}{
		{Query{Pattern: "CompactRange"}, []string{"CompactRange"}, false, false},
		{Query{Pattern: "kelvin", CaseInsensitive: true}, []string{"ELVIN"}, true, false},
		{Query{Pattern: "ab"}, []string{"ab"}, false, false},
		{Query{Pattern: "foo|bar"}, []string{"foo", "bar"}, false, false},
		{Query{Pattern: "(?i)ésk"}, nil, false, false},
		{Query{Pattern: "(?i)écoles"}, []string{"COLE"}, true, false},
		{Query{Pattern: "(?i)ÉCOLE"}, []string{"COLE"}, true, false},
		{Query{Pattern: "日本語x"}, []string{"日本語x"}, false, false},
		{Query{Pattern: "a\nbcd"}, nil, false, true},
	}
	for _, tc := range cases {
		tp, err := compileText(tc.q)
		if err != nil {
			t.Fatalf("%q: %v", tc.q.Pattern, err)
		}
		if !slices.Equal(tp.prefilter, tc.prefilter) || tp.fold != tc.fold || tp.impossible != tc.impossible {
			t.Errorf("%q: prefilter=%q fold=%v impossible=%v, want %q %v %v",
				tc.q.Pattern, tp.prefilter, tp.fold, tp.impossible, tc.prefilter, tc.fold, tc.impossible)
		}
	}
}

func TestSearchTextPagingAndCount(t *testing.T) {
	var big strings.Builder
	for i := 0; i < 1500; i++ {
		big.WriteString("match\n")
	}
	repo := newGitRepo(t, map[string]string{
		"a.txt": "match 1\nnope\nmatch 3\n",
		"b.txt": "match 1\nmatch 2\n",
		"c.txt": big.String(),
	})
	opts := textOpts(repo)
	rows, n := searchTextT(t, opts, Query{Pattern: "match", Offset: 1, Limit: 3}, true)
	assertStrings(t, "page", textHits(rows), "a.txt:3:match 3", "b.txt:1:match 1", "b.txt:2:match 2")
	if n != 1504 {
		t.Fatalf("count = %d, want 1504", n)
	}
	rows, n = searchTextT(t, opts, Query{Pattern: "match", Offset: 4, Limit: 2}, true)
	assertStrings(t, "next page", textHits(rows), "c.txt:1:match", "c.txt:2:match")
	rows, n = searchTextT(t, opts, Query{Pattern: "match"}, true)
	if len(rows) != 0 || n != 1504 {
		t.Fatalf("count only: rows=%d n=%d", len(rows), n)
	}
	rows, n = searchTextT(t, opts, Query{Pattern: "match", Limit: 5000}, true)
	if len(rows) != maxTextLimit || n != 1504 {
		t.Fatalf("clamped page: rows=%d n=%d", len(rows), n)
	}
	rows, _ = searchTextT(t, opts, Query{Pattern: "match", Offset: 1503, Limit: 10}, true)
	assertStrings(t, "last", textHits(rows), "c.txt:1500:match")
	if _, _, err := SearchText(context.Background(), opts, Query{Pattern: "x", Offset: -1}, true); err == nil {
		t.Fatal("negative offset accepted")
	}
}

func TestSearchTextIncludeAndGuard(t *testing.T) {
	repo := newGitRepo(t, map[string]string{
		"keep/a.txt":    "hit\n",
		"keep/deny.txt": "hit\n",
		"skip/b.txt":    "hit\n",
	})
	opener := &countingOpener{}
	opts := textOpts(repo)
	opts.OpenDirty = func(p string) (*os.File, error) {
		if filepath.Base(p) == "deny.txt" {
			return nil, errors.New("denied by guard: " + p)
		}
		return opener.open(p)
	}
	q := Query{Pattern: "hit", Limit: 10, Include: func(p string) bool { return strings.HasPrefix(p, "keep/") }}
	rows, n, err := SearchText(context.Background(), opts, q, true)
	if !errors.Is(err, ErrTextIncomplete) {
		t.Fatalf("err = %v, want ErrTextIncomplete", err)
	}
	if strings.Contains(err.Error(), repo.root) || strings.Contains(err.Error(), "deny.txt") {
		t.Fatalf("incomplete error leaks a path: %v", err)
	}
	assertStrings(t, "scoped", textHits(rows), "keep/a.txt:1:hit")
	if n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
	assertStrings(t, "opened", opener.take(repo.root), "keep/a.txt")
}

func TestTextLocalPath(t *testing.T) {
	for _, p := range []string{"a.txt", "a b/c d.txt", "-x", "dir/.gitignore", "a/.github/x"} {
		if !textLocalPath(p) {
			t.Errorf("textLocalPath(%q) = false", p)
		}
	}
	for _, p := range []string{"", "../x", "a/../b", "/abs", "./a", "a//b", "a/", ".git/config", "x/.GIT/HEAD", "a\x00b"} {
		if textLocalPath(p) {
			t.Errorf("textLocalPath(%q) = true", p)
		}
	}
}

func TestSearchTextSymlinkedParent(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)
	if err := os.MkdirAll(filepath.Join(root, "real", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "real", "link")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	s := &textScan{root: root, dirs: map[string]bool{}}
	if !s.parentsReal("real/sub/a.txt") || !s.parentsReal("top.txt") {
		t.Fatal("real directories rejected")
	}
	if s.parentsReal("real/link/a.txt") || s.parentsReal("real/link/deep/a.txt") || s.parentsReal("gone/a.txt") {
		t.Fatal("symlinked or missing parent accepted")
	}
}

func TestSearchTextEmptyAndUnbornRepo(t *testing.T) {
	r := &gitRepo{t: t, root: filepath.Join(wstestutil.CanonicalTempDir(t), "repo"), env: gitTestEnv(t)}
	if err := os.MkdirAll(r.root, 0o755); err != nil {
		t.Fatal(err)
	}
	r.git("init", "-q", "-b", "main")
	rows, n := searchTextT(t, textOpts(r), Query{Pattern: "x", Limit: 10}, true)
	if len(rows) != 0 || n != 0 {
		t.Fatalf("empty repo: rows=%v n=%d", textHits(rows), n)
	}
	r.write("new.txt", "fresh line\n")
	rows, n = searchTextT(t, textOpts(r), Query{Pattern: "fresh", Limit: 10}, true)
	assertStrings(t, "unborn untracked", textHits(rows), "new.txt:1:fresh line")
	if n != 1 {
		t.Fatalf("count = %d", n)
	}
}

func TestSearchTextGitFailureAndRedirects(t *testing.T) {
	plain := wstestutil.CanonicalTempDir(t)
	env := gitTestEnv(t)
	_, _, err := SearchText(context.Background(), Options{Root: plain, Env: env}, Query{Pattern: "x"}, true)
	var gerr *textGitError
	if !errors.As(err, &gerr) {
		t.Fatalf("non-repo err = %v, want textGitError", err)
	}
	if strings.Contains(err.Error(), plain) {
		t.Fatalf("git error leaks the root: %v", err)
	}
	if _, _, err := SearchText(context.Background(), Options{Root: "rel"}, Query{Pattern: "x"}, true); err == nil {
		t.Fatal("relative root accepted")
	}
	// Redirect variables in the caller's env never move git elsewhere.
	repo := newGitRepo(t, map[string]string{"a.txt": "target\n"})
	opts := textOpts(repo)
	opts.Env = append(append([]string(nil), repo.env...), "GIT_DIR="+plain, "GIT_WORK_TREE="+plain)
	rows, _ := searchTextT(t, opts, Query{Pattern: "target", Limit: 10}, true)
	assertStrings(t, "redirect", textHits(rows), "a.txt:1:target")
}

func TestSearchTextCancellation(t *testing.T) {
	repo := newGitRepo(t, map[string]string{"a.txt": "x\n", "b.txt": "x\n", "c.txt": "x\n"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	q := Query{Pattern: "x", Limit: 10, Include: func(string) bool {
		calls++
		cancel()
		return true
	}}
	rows, n, err := SearchText(ctx, textOpts(repo), q, true)
	if !errors.Is(err, context.Canceled) || rows != nil || n != 0 {
		t.Fatalf("canceled: rows=%v n=%d err=%v", rows, n, err)
	}
	if calls != 1 {
		t.Fatalf("Include called %d times after cancellation", calls)
	}
	if _, _, err := SearchText(ctx, textOpts(repo), Query{Pattern: "x"}, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled err = %v", err)
	}
}

func TestSearchTextBoundsAndClipping(t *testing.T) {
	long := strings.Repeat("é", 2000) + " needle"
	repo := newGitRepo(t, map[string]string{
		"a.txt":    "needle\n",
		"big.txt":  strings.Repeat("filler\n", 40) + "needle\n",
		"long.txt": long + "\n",
	})
	opts := textOpts(repo)
	rows, n := searchTextT(t, opts, Query{Pattern: "needle$", Limit: 10}, true)
	if n != 3 {
		t.Fatalf("count = %d", n)
	}
	for _, r := range rows {
		if len(r.Sig) > maxTextSigBytes+len("…") || !utf8Valid(r.Sig) {
			t.Fatalf("unbounded or broken sig for %s: %d bytes", r.Path, len(r.Sig))
		}
	}

	rows, n, err := searchText(context.Background(), opts, Query{Pattern: "needle", Limit: 10}, true,
		textLimits{fileBytes: 100, scanBytes: 1 << 20})
	if !errors.Is(err, ErrTextIncomplete) || n != 1 {
		t.Fatalf("file bound: n=%d err=%v", n, err)
	}
	assertStrings(t, "file bound", textHits(rows), "a.txt:1:needle")

	_, n, err = searchText(context.Background(), opts, Query{Pattern: "needle", Limit: 10}, true,
		textLimits{fileBytes: 1 << 20, scanBytes: 10})
	if !errors.Is(err, ErrTextIncomplete) || !strings.Contains(err.Error(), "budget") || n != 1 {
		t.Fatalf("scan budget: n=%d err=%v", n, err)
	}
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "�") == s }
