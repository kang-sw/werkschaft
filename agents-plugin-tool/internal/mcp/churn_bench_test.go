package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Matched allocation benchmarks for the fs ignore/regexp churn work. Every
// fixture is built deterministically before the timer starts and every
// entrypoint used here already existed before the change under test, so the
// same file measures before and after via -overlay.

var churnBenchSink any

func churnBenchWriteFile(b *testing.B, root, relSlash, content string) string {
	b.Helper()
	p := filepath.Join(root, filepath.FromSlash(relSlash))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		b.Fatal(err)
	}
	return p
}

// churnBenchIgnoreRules builds rules grouped contiguously by scope in
// ancestor order (root first), the order initialIgnore plus the walk append
// them: five nested scopes, ~48 mixed rules each (basename, anchored path,
// dir-only, negations, character classes, recursive globs).
func churnBenchIgnoreRules(root string) []fsIgnoreRule {
	scopes := []string{
		root,
		filepath.Join(root, "a"),
		filepath.Join(root, "a", "b"),
		filepath.Join(root, "a", "b", "c"),
		filepath.Join(root, "other"),
	}
	var rules []fsIgnoreRule
	for si, scope := range scopes {
		var lines []string
		lines = append(lines,
			"*.log", "*.tmp", "*.swp", "build/", "dist/", "node_modules/",
			".cache/", "!keep.log", "!keep.tmp", "*.min.js",
			"/root-only.txt", "src/**/*.pb.go", "**/coverage-*.out",
			"file[0-9].dat", "vendor-old/", "docs/internal/**",
		)
		for i := 0; i < 32; i++ {
			lines = append(lines, fmt.Sprintf("*.gen%02d.tmp", i))
		}
		for i := 0; i < 8; i++ {
			lines = append(lines, fmt.Sprintf("temp-%d-%d/", si, i))
		}
		rules = append(rules, fsIgnoreParse(scope, strings.Join(lines, "\n"))...)
	}
	return rules
}

func BenchmarkChurnFSIgnored(b *testing.B) {
	b.ReportAllocs()
	root := b.TempDir()
	rules := churnBenchIgnoreRules(root)
	if len(rules) < 200 {
		b.Fatalf("fixture rules = %d, want >= 200", len(rules))
	}
	type candidate struct {
		path  string
		isDir bool
	}
	candidates := []candidate{
		{filepath.Join(root, "src", "generated-3", "x", "y.pb.go"), false},
		{filepath.Join(root, "a", "b", "c", "deep", "file.gen07.tmp"), false},
		{filepath.Join(root, "a", "b", "c", "cache"), true},
		{filepath.Join(root, "a", "b", "c", "keep.log"), false},
		{filepath.Join(root, "other", "x.tmp"), false},
		{filepath.Join(root, "a", "b", "root-only.txt"), false},
		{filepath.Join(root, "a", "src", "x", "file.txt"), false},
		{filepath.Join(filepath.Dir(root), "outside", "x.tmp"), false},
	}
	hits := 0
	for _, c := range candidates {
		if fsIgnored(rules, c.path, c.isDir) {
			hits++
		}
	}
	if hits == 0 {
		b.Fatal("fixture matched nothing")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n := 0
		for _, c := range candidates {
			if fsIgnored(rules, c.path, c.isDir) {
				n++
			}
		}
		churnBenchSink = n
	}
}

func BenchmarkChurnReadIgnoreProtected(b *testing.B) {
	b.ReportAllocs()
	root := b.TempDir()
	var lines []string
	for i := 0; i < 120; i++ {
		switch i % 6 {
		case 0:
			lines = append(lines, fmt.Sprintf("*.tmp%03d", i))
		case 1:
			lines = append(lines, fmt.Sprintf("cache-%03d/", i))
		case 2:
			lines = append(lines, fmt.Sprintf("/anchored-%03d.txt", i))
		case 3:
			lines = append(lines, fmt.Sprintf("!keep-%03d.log", i))
		case 4:
			lines = append(lines, fmt.Sprintf("gen/%03d/**/*.pb.go", i))
		default:
			lines = append(lines, fmt.Sprintf("**/vendor-%03d/**", i))
		}
	}
	lines = append(lines, "# a comment line", "", "*.log", "build/")
	content := strings.Join(lines, "\n") + "\n"
	ignorePaths := []string{
		churnBenchWriteFile(b, root, ".gitignore", content),
		churnBenchWriteFile(b, root, "sub/.gitignore", content),
	}
	protection := &fsProtection{cred: wsdashboard.NewProviderCredentialProtection()}
	// Sanity: a protected read of the fixture yields the generated rules.
	probe := (&fsWalkOptions{protection: protection}).readIgnore(ignorePaths[0])
	if len(probe) == 0 {
		b.Fatal("protected readIgnore returned no rules")
	}
	b.ResetTimer()
	// One fresh fsWalkOptions per read: the per-action options whose
	// deadline/files/bytes/entries counters the protected read charges.
	// A fresh options value per iteration keeps those counters from
	// reaching the action caps during a long measured run.
	for i := 0; i < b.N; i++ {
		n := 0
		for _, p := range ignorePaths {
			o := &fsWalkOptions{protection: protection}
			n += len(o.readIgnore(p))
		}
		churnBenchSink = n
	}
}

func BenchmarkChurnFSPathPatternCompile(b *testing.B) {
	b.ReportAllocs()
	patterns := []struct {
		pattern, match string
	}{
		{"**/*.go", "src/main.go"},
		{"agents-plugin-tool/internal/{mcp,wsdashboard,wsrationale}/**/*.go", "agents-plugin-tool/internal/mcp/x.go"},
		{"src/**/*_test.go", "src/a/b/x_test.go"},
		{"docs/**/*.md", "docs/a/b.md"},
		{"**/node_modules/**", "a/node_modules/b/c.js"},
	}
	for _, tc := range patterns {
		re, err := fsPathPattern(tc.pattern, true)
		if err != nil || !re.MatchString(tc.match) {
			b.Fatalf("fixture %q: re=%v err=%v", tc.pattern, re, err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, tc := range patterns {
			re, err := fsPathPattern(tc.pattern, true)
			if err != nil {
				b.Fatal(err)
			}
			churnBenchSink = re
		}
	}
}

func BenchmarkChurnFSBasenamePatternCompile(b *testing.B) {
	b.ReportAllocs()
	patterns := []struct {
		pattern, match string
	}{
		{"*.go", "main.go"},
		{"*_test.go", "main_test.go"},
		{"file[0-9].?.txt", "file3.a.txt"},
		{"lib*.min.js", "libx.min.js"},
	}
	for _, tc := range patterns {
		re, err := fsBasenamePattern(tc.pattern)
		if err != nil || !re.MatchString(tc.match) {
			b.Fatalf("fixture %q: re=%v err=%v", tc.pattern, re, err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, tc := range patterns {
			re, err := fsBasenamePattern(tc.pattern)
			if err != nil {
				b.Fatal(err)
			}
			churnBenchSink = re
		}
	}
}

func BenchmarkChurnFSGrepGlobMatcherCompile(b *testing.B) {
	b.ReportAllocs()
	const glob = "src/**/*.go,*.md,!**/*_test.go,!vendor/**,docs/**/*.txt"
	m, err := compileFSGrepGlobMatcher(glob)
	if err != nil || m == nil {
		b.Fatalf("fixture glob: m=%v err=%v", m, err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := compileFSGrepGlobMatcher(glob)
		if err != nil {
			b.Fatal(err)
		}
		churnBenchSink = m
	}
}

// BenchmarkChurnFSGrepCompileTransforms exercises the fsGrepWithOptions
// compile path end to end: the literal QuoteMeta transform, the (?i)
// fold-case prefix, the compiled-pattern step, and the per-call glob
// matcher, over a small stable tree.
func BenchmarkChurnFSGrepCompileTransforms(b *testing.B) {
	b.ReportAllocs()
	root := b.TempDir()
	for d := 0; d < 4; d++ {
		for f := 0; f < 3; f++ {
			var sb strings.Builder
			for ln := 0; ln < 30; ln++ {
				if ln%7 == 3 {
					fmt.Fprintf(&sb, "// Caching (Alpha+B)? marker pkg%d file%d line%d\n", d, f, ln)
				} else {
					fmt.Fprintf(&sb, "// ordinary filler pkg%d file%d line%d with plain source text\n", d, f, ln)
				}
			}
			churnBenchWriteFile(b, root, fmt.Sprintf("pkg%d/file%d.go", d, f), sb.String())
		}
	}
	opts := fsGrepOptions{mode: "content", literal: true, insensitive: true, respectIgnore: false, limit: 50}
	out, err := fsGrepWithOptions(root, root, "caching (alpha+b)?", "*.go", opts)
	if err != nil || !strings.Contains(out, "Caching (Alpha+B)?") {
		b.Fatalf("fixture grep: err=%v out=%q", err, out)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := fsGrepWithOptions(root, root, "caching (alpha+b)?", "*.go", opts)
		if err != nil {
			b.Fatal(err)
		}
		churnBenchSink = out
	}
}
