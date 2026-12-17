package wsrationale

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPathScanPastCap(t *testing.T) {
	oldCap := scanCap
	scanCap = 2
	t.Cleanup(func() { scanCap = oldCap })
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"src/a.go": "a", "docs/extra": "x"},
		"old\n\n## AI Context\n- old decision 260101-feat-foo\n")
	for i := 0; i < 3; i++ {
		commitFixture(t, root, "2026-01-02", map[string]string{"other": strings.Repeat("x", i+1)}, "noise\n\n## AI Context\n- noise\n")
	}
	writeFile(t, root, "ai-docs/tickets/ready/260101-feat-foo.md", "---\ntitle: foo\n---\n\n## Decisions\n\n- inherited decision\n")
	for _, pattern := range []string{"src/a.go", "src", "/src/", "src/*.go", "src/{a,b}.go"} {
		t.Run(pattern, func(t *testing.T) {
			res := query(t, root, Options{Paths: []string{pattern}})
			texts := allRecordTexts(res)
			if res.Truncated || res.ScannedCommits != 1 || !texts["old decision 260101-feat-foo"] || !texts["inherited decision"] {
				t.Fatalf("lost old path or inherited ticket: %+v", res)
			}
			for _, th := range res.Threads {
				for _, r := range th.Records {
					if r.Kind == "commit" && !matchAnyGlob([]string{"docs/extra"}, r.Paths) {
						t.Fatalf("full diff paths lost: %+v", r)
					}
				}
			}
		})
	}
}

func TestPathScanWeirdPaths(t *testing.T) {
	root := initRepo(t)
	paths := []string{"-dash", ":(exclude)file", "space name", "src/a.go"}
	if runtime.GOOS == "windows" {
		// Win32 file names cannot contain ':', so the magic-pathspec-looking
		// file cannot exist there; its pattern is still queried below.
		paths = slices.DeleteFunc(paths, func(p string) bool { return strings.Contains(p, ":") })
	}
	for _, p := range paths {
		commitFixture(t, root, "2026-01-01", map[string]string{p: "content"}, "change\n\n## AI Context\n- decision\n")
	}
	for _, pattern := range []string{"-dash", ":(exclude)file", "space name", "**/*.go", "{src,else}/*.go", "src/[ab].go", "src/../else", "src//a.go"} {
		t.Run(pattern, func(t *testing.T) {
			res := query(t, root, Options{Paths: []string{pattern}})
			if matchAnyGlob([]string{pattern}, paths) && totalRecords(res) == 0 {
				t.Fatalf("missing path: %+v", res)
			}
		})
	}
	if scanPathspecs(Options{Paths: []string{"src"}, Query: "decision"}) != nil {
		t.Fatal("ranking corpus narrowed")
	}
	if scanPathspecs(Options{Paths: []string{"src", "**/*.go"}}) != nil {
		t.Fatal("unsafe union narrowed")
	}
}

func TestPathLimitAfterFiltering(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"src/a": "a"}, "change\n\n## AI Context\n- first 260101-feat-a\n")
	commitFixture(t, root, "2026-01-02", map[string]string{"src/b": "b"}, "change\n\n## AI Context\n- second 260102-feat-b\n")
	commitFixture(t, root, "2026-01-03", map[string]string{"other": "a"}, "noise\n\n## AI Context\n- noise\n")
	res := query(t, root, Options{Paths: []string{"src"}, Limit: 1})
	if !res.Truncated || totalRecords(res) != 1 || res.Threads[0].Stem != "260102-feat-b" || len(res.Omitted) != 1 || res.Omitted[0] != "1 threads past limit" {
		t.Fatalf("wrong limit accounting: %+v", res)
	}
}
