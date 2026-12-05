package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// writeLines writes n lines tagged with the file name, so rename detection
// never pairs two fixture files with identical content.
func writeLines(t *testing.T, root, name string, n int) {
	t.Helper()
	writeTaggedLines(t, root, name, name, n)
}

func writeTaggedLines(t *testing.T, root, name, tag string, n int) {
	t.Helper()
	writeFixtureFile(t, root, name, strings.Repeat(tag+" line\n", n))
}

// writeBytes writes exactly n bytes of tagged lines (line-based, so two
// differently named fixtures never look like a rename of each other).
func writeBytes(t *testing.T, root, name string, n int) {
	t.Helper()
	writeTaggedBytes(t, root, name, name, n)
}

func writeTaggedBytes(t *testing.T, root, name, tag string, n int) {
	t.Helper()
	unit := tag + " line\n"
	writeFixtureFile(t, root, name, strings.Repeat(unit, n/len(unit)+1)[:n])
}

func writeFixtureFile(t *testing.T, root, name, content string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// sizeFixture commits base (path -> bytes) and an optional .gitattributes on
// develop, then commits branch (path -> bytes; -1 deletes) on
// impl/develop/size-unit. It returns the repo root and the branch name.
func sizeFixture(t *testing.T, attributes string, base, branch map[string]int) (string, string) {
	return sizeFixtureWith(t, attributes, base, branch, writeBytes)
}

// lineSizeFixture is sizeFixture with sizes counted in lines.
func lineSizeFixture(t *testing.T, attributes string, base, branch map[string]int) (string, string) {
	return sizeFixtureWith(t, attributes, base, branch, writeLines)
}

func sizeFixtureWith(t *testing.T, attributes string, base, branch map[string]int, write func(*testing.T, string, string, int)) (string, string) {
	t.Helper()
	root := initGitRepo(t)
	runGit(t, root, "switch", "-C", "develop")
	writeLines(t, root, "keep.txt", 1)
	for name, n := range base {
		write(t, root, name, n)
	}
	if attributes != "" {
		if err := os.WriteFile(filepath.Join(root, ".gitattributes"), []byte(attributes), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	unit := "impl/develop/size-unit"
	runGit(t, root, "switch", "-c", unit)
	for name, n := range branch {
		if n < 0 {
			runGit(t, root, "rm", "-q", "--", name)
			continue
		}
		write(t, root, name, n)
	}
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-m", "unit change")
	return root, unit
}

var sizeDiagnosticFile = regexp.MustCompile(`^(?:This change pushed|Edited) (.+?) (?:past|at) `)

// sizeDiagnostics keys each size diagnostic by the file its reason names.
func sizeDiagnostics(r implMergeResult) map[string]implMergeDiagnostic {
	out := map[string]implMergeDiagnostic{}
	for _, d := range r.Diagnostics {
		if !strings.HasPrefix(d.Code, "size_") {
			continue
		}
		m := sizeDiagnosticFile.FindStringSubmatch(d.Reason)
		if m == nil {
			panic("unparsable size diagnostic: " + d.Reason)
		}
		if _, dup := out[m[1]]; dup {
			panic("two size diagnostics for " + m[1])
		}
		out[m[1]] = d
	}
	return out
}

func mergeWithGuard(t *testing.T, root, branch string, guard mergeSizeGuard) implMergeResult {
	t.Helper()
	r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, branch, "", mergeMessage(), implMergeAcknowledgement{}, nil, guard)
	if err != nil || r.Status != "merged" {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	return r
}

// The small thresholds below are bytes: soft 100, hard 200.
func smallGuard() mergeSizeGuard { return newMergeSizeGuard(100, 200, "go") }

func TestMergeSizeWarningRules(t *testing.T) {
	t.Parallel()
	attributes := strings.Join([]string{
		"off.go -ws-size-guard",
		"off2.go -ws-size-guard-bytes",
		"gen.go linguist-generated",
		"vendor/** linguist-vendored",
	}, "\n") + "\n"
	base := map[string]int{
		"cross.go": 50, "above.go": 120, "big.go": 250, "notes.txt": 50, "off.go": 50, "off2.go": 50,
		"gen.go": 50, "vendor/lib.go": 50, "old.go": 150,
	}
	branch := map[string]int{
		"cross.go": 150, "above.go": 150, "big.go": 260, "notes.txt": 150, "off.go": 500, "off2.go": 500,
		"gen.go": 500, "vendor/lib.go": 500, "added.go": 150,
	}
	root, unit := sizeFixture(t, attributes, base, branch)
	// A rename keeps its merge-base size: 150 -> 160 bytes is already past the soft limit.
	runGit(t, root, "mv", "old.go", "moved.go")
	writeTaggedBytes(t, root, "moved.go", "old.go", 160)
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-m", "rename")

	r := mergeWithGuard(t, root, unit, smallGuard())
	got := sizeDiagnostics(r)
	want := map[string]string{
		"cross.go": "size_soft_limit", // 50 -> 150 crosses the 100 B soft limit
		"big.go":   "size_hard_limit", // edited at 260 >= 200 B
		"added.go": "size_soft_limit", // a new file counts as 0 at the merge base
	}
	for file, code := range want {
		d, ok := got[file]
		if !ok || d.Code != code || d.Classification != "advisory" {
			t.Fatalf("%s: want %s advisory, got %+v (all %+v)", file, code, d, r.Diagnostics)
		}
		if !strings.Contains(d.Resolution, "For authored source files") || !strings.Contains(d.Resolution, "ask the user to choose") {
			t.Fatalf("%s: resolution lacks the authored-source guidance: %q", file, d.Resolution)
		}
		if !strings.Contains(d.Resolution, "refactor/split now") || !strings.Contains(d.Resolution, "ignore this warning for now") || !strings.Contains(d.Resolution, "make no .gitattributes change") {
			t.Fatalf("%s: resolution lacks refactor or ignore-without-gitattributes options: %q", file, d.Resolution)
		}
		if !strings.Contains(d.Resolution, "/"+file+" ws-size-guard-bytes=1K") || !strings.Contains(d.Resolution, "/"+file+" -ws-size-guard-bytes") {
			t.Fatalf("%s: resolution lacks the .gitattributes lines: %q", file, d.Resolution)
		}
		if !strings.Contains(d.Resolution, "auto-generated artifact or frozen test snapshot") || !strings.Contains(d.Resolution, "without repeatedly asking the user") {
			t.Fatalf("%s: resolution lacks generated-artifact guidance: %q", file, d.Resolution)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected size diagnostics: %+v", got)
	}
	if d := got["cross.go"]; d.Reason != "This change pushed cross.go past the 0.1 KiB (100 B) soft limit (now 0.1 KiB (150 B)); splitting it is recommended." {
		t.Fatalf("soft text = %q", d.Reason)
	}
	if d := got["big.go"]; d.Reason != "Edited big.go at 0.3 KiB (260 B), at or over the 0.2 KiB (200 B) hard limit; splitting it is recommended." {
		t.Fatalf("hard text = %q", d.Reason)
	}
	// The diagnostics reach the text rendering, and the merge still landed.
	if text := r.text(); !strings.Contains(text, "diagnostic: size_hard_limit [advisory]") || !r.BranchDeleted {
		t.Fatalf("text=%s deleted=%v", text, r.BranchDeleted)
	}
}

func TestMergeSizeGeneratedBanners(t *testing.T) {
	t.Parallel()
	attributes := "explicit.js ws-size-guard-bytes=100\n"
	files := []string{"generated.go", "generated.js", "generated.css", "prose.go", "explicit.js"}
	base, branch := map[string]int{}, map[string]int{}
	for _, file := range files {
		base[file], branch[file] = 50, 150
	}
	root, unit := sizeFixture(t, attributes, base, branch)
	contents := map[string]string{
		"generated.go":  paddedGenerated("// Code generated by tool; DO NOT EDIT.\n", 150),
		"generated.js":  paddedGenerated("// Generated from TypeScript sources. DO NOT EDIT.\n", 150),
		"generated.css": paddedGenerated("/* Generated by cssgen. DO NOT EDIT */\n", 150),
		"prose.go":      paddedGenerated("// This source describes generated output but is authored.\n", 150),
		"explicit.js":   paddedGenerated("// Generated from TypeScript sources. DO NOT EDIT.\n", 150),
	}
	for file, content := range contents {
		writeFixtureFile(t, root, file, content)
	}
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "--amend", "--no-edit")

	got := sizeDiagnostics(mergeWithGuard(t, root, unit, newMergeSizeGuard(100, 200, "go js css")))
	if len(got) != 2 {
		t.Fatalf("generated banners should be skipped, got %+v", got)
	}
	if got["prose.go"].Code != "size_soft_limit" || got["explicit.js"].Code != "size_soft_limit" {
		t.Fatalf("prose and explicit byte override must still warn: %+v", got)
	}
}

func paddedGenerated(banner string, size int) string {
	return banner + strings.Repeat("x", size-len(banner))
}

func TestMergeSizeWarningZeroDisables(t *testing.T) {
	t.Parallel()
	base := map[string]int{"cross.go": 50, "big.go": 250}
	branch := map[string]int{"cross.go": 150, "big.go": 260}
	for _, tc := range []struct {
		name  string
		guard mergeSizeGuard
		want  []string
	}{
		{"soft-off", newMergeSizeGuard(0, 200, "go"), []string{"big.go"}},
		{"hard-off", newMergeSizeGuard(100, 0, "go"), []string{"cross.go"}},
		{"both-off", newMergeSizeGuard(0, 0, "go"), nil},
		{"no-extensions", newMergeSizeGuard(100, 200, ""), nil},
		{"dotted-upper-extension", newMergeSizeGuard(100, 200, ".GO"), []string{"cross.go", "big.go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, unit := sizeFixture(t, "", base, branch)
			got := sizeDiagnostics(mergeWithGuard(t, root, unit, tc.guard))
			if len(got) != len(tc.want) {
				t.Fatalf("got %+v, want %v", got, tc.want)
			}
			for _, f := range tc.want {
				if _, ok := got[f]; !ok {
					t.Fatalf("missing %s in %+v", f, got)
				}
			}
		})
	}
}

func TestMergeSizeWarningScope(t *testing.T) {
	t.Parallel()
	cross, crossBranch := map[string]int{"cross.go": 50}, map[string]int{"cross.go": 150}
	t.Run("generic-promotion-silent", func(t *testing.T) {
		t.Parallel()
		root, unit := sizeFixture(t, "", cross, crossBranch)
		runGit(t, root, "branch", "-m", unit, "feature/size")
		r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, "feature/size", "develop", mergeMessage(), implMergeAcknowledgement{}, nil, smallGuard())
		if err != nil || r.Status != "merged" || len(r.Diagnostics) != 0 {
			t.Fatalf("result=%+v err=%v", r, err)
		}
	})
	t.Run("goal-source-warns", func(t *testing.T) {
		t.Parallel()
		root, unit := sizeFixture(t, "", cross, crossBranch)
		runGit(t, root, "branch", "-m", unit, "goal/develop/size")
		r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, "goal/develop/size", "develop", mergeMessage(), implMergeAcknowledgement{}, nil, smallGuard())
		if err != nil || r.Status != "merged" {
			t.Fatalf("result=%+v err=%v", r, err)
		}
		requireMergeDiagnostic(t, r, "size_soft_limit", "advisory")
	})
	t.Run("conflict-silent", func(t *testing.T) {
		t.Parallel()
		root, unit := sizeFixture(t, "", cross, crossBranch)
		runGit(t, root, "switch", "develop")
		if err := os.WriteFile(filepath.Join(root, "cross.go"), []byte(strings.Repeat("target\n", 20)), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, root, "commit", "-am", "target change")
		r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, unit, "", mergeMessage(), implMergeAcknowledgement{}, nil, smallGuard())
		if err != nil || r.Status != "conflict" || len(r.Diagnostics) != 0 {
			t.Fatalf("result=%+v err=%v", r, err)
		}
	})
	t.Run("quoted-pattern", func(t *testing.T) {
		t.Parallel()
		root, unit := sizeFixture(t, "", nil, map[string]int{"dir name/odd[1].go": 150})
		got := sizeDiagnostics(mergeWithGuard(t, root, unit, smallGuard()))
		d, ok := got["dir name/odd[1].go"]
		if !ok || !strings.Contains(d.Resolution, `"/dir name/odd\\[1].go" ws-size-guard-bytes=1K`) {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestMergeSizeWarningEdgeCases(t *testing.T) {
	t.Parallel()
	t.Run("pure-rename-silent", func(t *testing.T) {
		t.Parallel()
		root, unit := sizeFixture(t, "", map[string]int{"big.go": 250}, map[string]int{"other.txt": 1})
		runGit(t, root, "mv", "big.go", "moved.go")
		runGit(t, root, "commit", "-m", "move only")
		if got := sizeDiagnostics(mergeWithGuard(t, root, unit, smallGuard())); len(got) != 0 {
			t.Fatalf("a move with no content change warned: %+v", got)
		}
	})
	t.Run("boundaries-and-attribute-values", func(t *testing.T) {
		t.Parallel()
		attributes := "above.go ws-size-guard\ngen.go ws-size-guard=abc\nbytes.go ws-size-guard-bytes=abc\n"
		root, unit := sizeFixture(t, attributes,
			map[string]int{"below.go": 50, "edge.go": 50, "big.go": 50, "above.go": 50, "gen.go": 50, "bytes.go": 50},
			map[string]int{"below.go": 99, "edge.go": 100, "big.go": 200, "above.go": 110, "gen.go": 500, "bytes.go": 500})
		got := sizeDiagnostics(mergeWithGuard(t, root, unit, smallGuard()))
		// A file one byte under the soft limit stays silent; at exactly the soft
		// limit it is over (limits are strict upper bounds); at exactly the hard
		// limit it is hard; a bare ws-size-guard applies the configured limits;
		// a malformed per-path value skips the path.
		if len(got) != 3 || got["edge.go"].Code != "size_soft_limit" || got["big.go"].Code != "size_hard_limit" || got["above.go"].Code != "size_soft_limit" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("check-failure-keeps-merged", func(t *testing.T) {
		t.Parallel()
		root, unit := sizeFixture(t, "", map[string]int{"cross.go": 50}, map[string]int{"cross.go": 150})
		runner := mergeInterceptRunner{intercept: func(_ context.Context, _ string, args []string) ([]byte, error, bool) {
			if len(args) > 1 && args[0] == "--literal-pathspecs" && args[1] == "ls-tree" {
				return nil, errors.New("injected ls-tree failure"), true
			}
			return nil, nil, false
		}}
		r, err := mergeImplBranch(context.Background(), root, runner, unit, "", mergeMessage(), implMergeAcknowledgement{}, nil, smallGuard())
		if err != nil || r.Status != "merged" || !r.BranchDeleted {
			t.Fatalf("result=%+v err=%v", r, err)
		}
		d := requireMergeDiagnostic(t, r, "size_check_failed", "advisory")
		if !strings.Contains(d.Reason, "injected ls-tree failure") || len(r.Diagnostics) != 1 {
			t.Fatalf("diagnostics = %+v", r.Diagnostics)
		}
	})
	t.Run("symlink-and-binary-sizes", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("fixture needs a symlink and raw bytes")
		}
		root, unit := sizeFixture(t, "", nil, map[string]int{"keep2.txt": 1})
		blob := make([]byte, 300)
		for i := range blob {
			blob[i] = byte(i % 7) // NUL bytes: binary, still counted in bytes
		}
		if err := os.WriteFile(filepath.Join(root, "blob.go"), blob, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(strings.Repeat("t", 400), filepath.Join(root, "link.go")); err != nil {
			t.Fatal(err)
		}
		runGit(t, root, "add", "-A")
		runGit(t, root, "commit", "-m", "binary and link")
		got := sizeDiagnostics(mergeWithGuard(t, root, unit, smallGuard()))
		if len(got) != 1 || got["blob.go"].Code != "size_hard_limit" {
			t.Fatalf("a binary blob counts by bytes and a symlink is skipped: %+v", got)
		}
	})
}

func TestGitattributesPattern(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"main.go":       "/main.go",
		"a/b.go":        "/a/b.go",
		"#x.go":         "/#x.go",
		"a*b?.go":       `/a\*b\?.go`,
		"dir name/x.go": `"/dir name/x.go"`,
		`q"uote\[1].go`: `"/q\"uote\\\\\\[1].go"`,
		"tab\tname.go":  `"/tab\tname.go"`,
	} {
		if got := gitattributesPattern(in); got != want {
			t.Errorf("gitattributesPattern(%q) = %s, want %s", in, got, want)
		}
	}
	// The rendered pattern must match exactly its own path through git.
	root := initGitRepo(t)
	for _, name := range []string{"dir name/odd[1].go", "a*b.go", "plain.go"} {
		// check-attr reads only the path, so the file is optional: Windows
		// cannot create a name with '*', and its check still runs there.
		if runtime.GOOS != "windows" || !strings.ContainsAny(name, `*?`) {
			writeLines(t, root, name, 1)
		}
		if err := os.WriteFile(filepath.Join(root, ".gitattributes"), []byte(gitattributesPattern(name)+" -ws-size-guard-bytes\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out := string(runGitOutput(t, root, "check-attr", "ws-size-guard-bytes", "--", name))
		if !strings.HasSuffix(strings.TrimSpace(out), ": unset") {
			t.Fatalf("pattern for %q does not match it: %s", name, out)
		}
	}
	for size, want := range map[int64]int64{1: 1, 1024: 2, 44236: 52, 100000: 118} {
		if got := mergeSizeMarginKiB(size); got != want {
			t.Fatalf("margin(%d) = %d KiB, want %d", size, got, want)
		}
	}
}
