package mcp

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestFSIgnorePatterns(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, tc := range []struct {
		rules, path string
		dir, want   bool
	}{
		{"*.log\n!keep.log", "keep.log", false, false},
		{"*.log\n!keep.log", "deep/drop.log", false, true},
		{"cache/", "cache", true, true},
		{"cache/", "cache", false, false},
		{"/root.txt", "sub/root.txt", false, false},
		{"/root.txt", "root.txt", false, true},
		{"a/b", "deep/a/b", false, false},
		{"**/x", "x", false, true},
		{"**/x", "a/b/x", false, true},
		{"a/**/z", "a/z", false, true},
		{"a/**/z", "a/x/y/z", false, true},
		{"a/**", "a/x/y", false, true},
		{"a/**", "a", true, false},
		{"file?.[ch]", "file1.c", false, true},
		{"file[!a].c", "fileb.c", false, true},
		{"file[!a].c", "filea.c", false, false},
		{"#comment\n\n\\#literal\n\\!literal", "!literal", false, true},
		{"#comment\n\n\\#literal\n\\!literal", "#literal", false, true},
		{"trailing   ", "trailing", false, true},
		{"space\\ ", "space ", false, true},
		{"{literal}", "{literal}", false, true},
	} {
		t.Run(tc.rules+"/"+tc.path, func(t *testing.T) {
			got := fsIgnored(fsIgnoreParse(root, tc.rules), filepath.Join(root, filepath.FromSlash(tc.path)), tc.dir)
			if got != tc.want {
				t.Fatalf("ignored=%v want %v", got, tc.want)
			}
		})
	}
	rules := fsIgnoreParse(filepath.Join(root, "a"), "*.tmp\n")
	if fsIgnored(rules, filepath.Join(root, "b", "x.tmp"), false) {
		t.Fatal("nested rule leaked into sibling")
	}
}

func TestFSPathGlobPatterns(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		pattern, path string
		want          bool
	}{
		{"**/*.go", "x.go", true}, {"**/*.go", "src/x.go", true},
		{"*.md", "docs/x.md", false}, {"a/**/b", "a/b", true}, {"a/**/b", "a/c/d/b", true},
		{"{a,b}/file[0-9].{go,ts}", "b/file2.ts", true},
		{"{a,b}/file[0-9].{go,ts}", "c/file2.ts", false},
		{"[!x]", "/", false}, {"a[.-0]b", "a/b", false}, {"a?", "a/b", false},
	} {
		re, err := fsPathPattern(tc.pattern, true)
		if err != nil || re.MatchString(tc.path) != tc.want {
			t.Fatalf("%q %q: %v %v", tc.pattern, tc.path, re, err)
		}
	}
	for _, pattern := range []string{"{a,{b,c}}", "[abc", "{one}", "a\\"} {
		if _, err := fsPathPattern(pattern, true); err == nil {
			t.Fatalf("accepted %q", pattern)
		}
	}
}

func TestFSIgnoreRepoAndNestedScopes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite(t, root, ".git/info/exclude", "excluded.txt\n")
	mustWrite(t, root, ".gitignore", "*.tmp\nblocked/\n!blocked/keep.txt\n/root-only.txt\n")
	mustWrite(t, root, "src/.gitignore", "!keep.tmp\nlocal.txt\n")
	for _, name := range []string{"excluded.txt", "root-only.txt", "a.tmp", "src/keep.tmp", "src/drop.tmp", "src/local.txt", "src/root-only.txt", "other/local.txt", "blocked/keep.txt", "blocked/drop.txt"} {
		mustWrite(t, root, name, "x")
	}
	got, err := fsGlob(fsLimits{}, nil, root, "**", true, 0, 200, true)
	if err != nil {
		t.Fatal(err)
	}
	result := decodeGlob(t, got)
	var paths []string
	for _, e := range result.Entries {
		paths = append(paths, e.Path)
	}
	want := []string{".gitignore", "other", "other/local.txt", "src", "src/.gitignore", "src/keep.tmp", "src/root-only.txt"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths=%v want %v", paths, want)
	}
	got, err = fsGlob(fsLimits{}, nil, filepath.Join(root, "src"), "**", true, 0, 200, true)
	if err != nil {
		t.Fatal(err)
	}
	result = decodeGlob(t, got)
	paths = nil
	for _, e := range result.Entries {
		paths = append(paths, e.Path)
	}
	if !reflect.DeepEqual(paths, []string{".gitignore", "keep.tmp", "root-only.txt"}) {
		t.Fatalf("ancestor ignores: %v", paths)
	}

	// No repository: ignores above the base have no scope in this walk.
	outside := t.TempDir()
	mustWrite(t, outside, ".gitignore", "*.txt")
	mustWrite(t, outside, "base/a.txt", "x")
	mustWrite(t, outside, "base/sub/.gitignore", "*.txt")
	mustWrite(t, outside, "base/sub/b.txt", "x")
	got, err = fsGlob(fsLimits{}, nil, filepath.Join(outside, "base"), "**/*.txt", true, 0, 200, true)
	if err != nil {
		t.Fatal(err)
	}
	if entries := decodeGlob(t, got).Entries; len(entries) != 1 || entries[0].Path != "a.txt" {
		t.Fatalf("outside repo: %s", got)
	}
}

func TestFSIgnoreWorktreeCommonExclude(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	common := t.TempDir()
	mustWrite(t, common, "info/exclude", "secret.txt")
	mustWrite(t, common, "worktrees/test/commondir", "../..\n")
	mustWrite(t, root, ".git", "gitdir: "+filepath.Join(common, "worktrees", "test")+"\n")
	mustWrite(t, root, "secret.txt", "x")
	mustWrite(t, root, "visible.txt", "x")
	text, err := fsGlob(fsLimits{}, nil, root, "*.txt", true, 0, 200, false)
	if err != nil || text != "visible.txt\n" {
		t.Fatalf("common exclude: %q %v", text, err)
	}
}

func TestFSIgnoreBoundedReads(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, ".gitignore", strings.Repeat("x", 1<<20+1))
	mustWrite(t, root, "a.txt", "hit\n")
	o := &fsWalkOptions{protection: &fsProtection{cred: wsdashboard.NewProviderCredentialProtection()}}
	if rules := o.readIgnore(filepath.Join(root, ".gitignore")); len(rules) != 0 || o.bytes != 0 || o.files != 1 {
		t.Fatalf("oversized: %+v rules=%v", o, rules)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.txt\n"), 0600); err != nil {
		t.Fatal(err)
	}
	o = &fsWalkOptions{protection: &fsProtection{cred: wsdashboard.NewProviderCredentialProtection()}}
	if rules := o.readIgnore(filepath.Join(root, ".gitignore")); len(rules) != 1 || o.bytes != 6 || o.files != 1 || o.entries != 1 {
		t.Fatalf("read counters: %+v", o)
	}
	t.Logf("one ignore input: %d open, %d bytes, %d entry charged; no subprocess", o.files, o.bytes, o.entries)
	t.Run("byte cap", func(t *testing.T) {
		setCap(t, &fsGrepScanBytes, 3)
		text, err := fsGlob(fsLimits{}, nil, root, "**", true, 0, 200, true)
		if err != nil || !decodeGlob(t, text).Truncated {
			t.Fatalf("ignore bytes not capped: %s %v", text, err)
		}
	})
	t.Run("file cap", func(t *testing.T) {
		setCap(t, &fsGrepMaxFiles, 1)
		text, err := fsGrepWithOptions(root, root, "hit", "", fsGrepOptions{respectIgnore: true, jsonFormat: true})
		if err != nil || !strings.Contains(text, "stopped after 1 files") {
			t.Fatalf("ignore file not charged: %s %v", text, err)
		}
	})
}

func TestFSPathPatternMaxDepth(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		pattern string
		want    int
	}{
		{"*", 1}, {"a/*/b", 3}, {"{*.go,a/b/*.go}", 3},
		{"{**,foo}", 0}, {"**/*.go", 0}, {"**", 0},
		{".*", 1}, {"", 1}, {"a/", 2}, {"/", 2},
		{`a\/b`, 2}, {`\*\*/x`, 2}, {`\{x\}/y`, 2},
		{"[{}*,]/[!a-z]", 2}, {"[]a]/x", 2},
		{"{a/b,c}/{d,e/f}", 4}, {"prefix{**,foo}/x", 0},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			re, err := fsPathPattern(tc.pattern, true)
			if err != nil {
				t.Fatal(err)
			}
			if got := fsPathPatternMaxDepth(re); got != tc.want {
				t.Fatalf("depth=%d want %d", got, tc.want)
			}
		})
	}
	// Nested braces remain rejected by the matching compiler.
	if _, err := fsPathPattern("{a,{b,c}}", true); err == nil {
		t.Fatal("nested braces accepted")
	}
}
