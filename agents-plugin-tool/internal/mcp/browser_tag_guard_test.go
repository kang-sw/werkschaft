package mcp

import (
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBrowserTagGuard keeps Playwright/Chromium tests out of the default Go
// suite while allowing fast non-browser tests to stay untagged.
func TestBrowserTagGuard(t *testing.T) {
	t.Parallel()

	paths, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no test sources found")
	}
	playwrightNeedles := []string{
		"WS_" + "PLAYWRIGHT_MODULE",
		"CODE_BLOCK_" + "PLAYWRIGHT_MODULE",
		"WS_VIEWED_PERF_" + "PLAYWRIGHT",
		"WS_VIEWED_PERF_" + "CHROMIUM",
		"chromium." + "launch",
	}
	fset := token.NewFileSet()
	for _, path := range paths {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, path, src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		var build constraint.Expr
		for _, group := range file.Comments {
			if group.Pos() > file.Package {
				break
			}
			for _, comment := range group.List {
				if constraint.IsGoBuild(comment.Text) {
					build, err = constraint.Parse(comment.Text)
					if err != nil {
						t.Fatalf("%s: %v", fset.Position(comment.Pos()), err)
					}
				}
			}
		}
		if strings.HasSuffix(path, "_browser_test.go") && (build == nil || build.Eval(func(tag string) bool { return tag != "browser" })) {
			t.Errorf("%s:1: browser test file must require the browser build tag", path)
		}

		defaultBuildable := build == nil
		for _, goos := range strings.Fields("darwin linux windows") {
			for _, arch := range strings.Fields("amd64 arm64") {
				if build != nil && build.Eval(func(tag string) bool {
					return tag == goos || tag == arch || (tag == "unix" && goos != "windows")
				}) {
					defaultBuildable = true
				}
			}
		}
		if !defaultBuildable || path == "browser_tag_guard_test.go" {
			continue
		}
		for i, line := range strings.Split(string(src), "\n") {
			for _, needle := range playwrightNeedles {
				if strings.Contains(line, needle) {
					t.Errorf("%s:%d: Playwright reference %q requires the browser build tag", path, i+1, needle)
				}
			}
		}
	}
}
