package mcp

import (
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type fsGlobTestResult struct {
	Root       string        `json:"root"`
	Entries    []fsGlobEntry `json:"entries"`
	Truncated  bool          `json:"truncated"`
	NextOffset *int          `json:"next_offset"`
}

func decodeGlob(t *testing.T, text string) fsGlobTestResult {
	t.Helper()
	var result fsGlobTestResult
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("glob JSON: %v: %s", err, text)
	}
	return result
}
func decodeGrep(t *testing.T, text string) fsGrepResult {
	t.Helper()
	var result fsGrepResult
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("grep JSON: %v: %s", err, text)
	}
	return result
}

func TestFSGlobTraversalPagingAndTypes(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, ".gitignore", "ignored/\n*.tmp\n")
	for _, name := range []string{"a.go", "z.go", "src/b.go", "src/c.ts", "src/a.tmp", "ignored/hide.go", ".git/never.go"} {
		mustWrite(t, fx.root, name, "x")
	}
	text, failed := fx.call("fs.glob", map[string]any{"pattern": "**/*.go", "format": "json", "limit": 2})
	if failed {
		t.Fatal(text)
	}
	result := decodeGlob(t, text)
	if result.Root != fsSearchFixtureRoot(t, fx.root) || !result.Truncated || result.NextOffset == nil || *result.NextOffset != 2 {
		t.Fatalf("page: %s", text)
	}
	if got := []string{result.Entries[0].Path, result.Entries[1].Path}; !reflect.DeepEqual(got, []string{"a.go", "src/b.go"}) {
		t.Fatalf("paths=%v", got)
	}
	for _, entry := range result.Entries {
		info, err := os.Lstat(filepath.Join(fx.root, filepath.FromSlash(entry.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if entry.Size == nil || *entry.Size != info.Size() || entry.Mtime != info.ModTime().UTC().Format(time.RFC3339) {
			t.Fatalf("entry metadata %s: %+v (want size=%d mtime=%s)", entry.Path, entry, info.Size(), info.ModTime().UTC().Format(time.RFC3339))
		}
	}
	text, failed = fx.call("fs.glob", map[string]any{"pattern": "**/*.go", "format": "json", "offset": 2, "limit": 2})
	result = decodeGlob(t, text)
	if failed || result.Truncated || result.NextOffset != nil || len(result.Entries) != 1 || result.Entries[0].Path != "z.go" {
		t.Fatalf("last page: %v %s", failed, text)
	}
	text, failed = fx.call("fs.glob", map[string]any{"pattern": "**/*.go", "respect_gitignore": false})
	if failed || text != "a.go\nignored/hide.go\nsrc/b.go\nz.go\n" {
		t.Fatalf("ignore opt-out: %v %q", failed, text)
	}
	text, failed = fx.call("fs.glob", map[string]any{"pattern": "src/{b,c}.[gt][os]"})
	if failed || text != "src/b.go\nsrc/c.ts\n" {
		t.Fatalf("brace/class: %v %q", failed, text)
	}
	text, failed = fx.call("fs.glob", map[string]any{"path": "src", "pattern": "*.go"})
	if failed || text != "b.go\n" {
		t.Fatalf("base: %v %q", failed, text)
	}
	text, failed = fx.call("fs.glob", map[string]any{"pattern": "absent", "format": "json", "offset": 999})
	result = decodeGlob(t, text)
	if failed || result.Entries == nil || len(result.Entries) != 0 || result.Truncated {
		t.Fatalf("empty: %v %s", failed, text)
	}
	text, failed = fx.call("fs.glob", map[string]any{"pattern": "absent"})
	if failed || text != "no matches.\n" {
		t.Fatalf("empty text: %v %q", failed, text)
	}
	if err := os.Symlink(filepath.Join(fx.root, "src"), filepath.Join(fx.root, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	text, failed = fx.call("fs.glob", map[string]any{"pattern": "**", "format": "json"})
	if failed {
		t.Fatal(text)
	}
	result = decodeGlob(t, text)
	sawDir, sawLink := false, false
	for _, e := range result.Entries {
		if e.Path == "src" {
			sawDir = e.IsDir && !e.IsSymlink && e.Size == nil && e.Mtime == ""
		}
		if e.Path == "link" {
			linkInfo, err := os.Lstat(filepath.Join(fx.root, "link"))
			if err != nil {
				t.Fatal(err)
			}
			sawLink = !e.IsDir && e.IsSymlink && e.Size != nil && e.Mtime == linkInfo.ModTime().UTC().Format(time.RFC3339)
		}
		if strings.HasPrefix(e.Path, "link/") {
			t.Fatalf("descended symlink: %s", text)
		}
	}
	if !sawDir || !sawLink {
		t.Fatalf("types: %s", text)
	}
}

func TestFSGlobCapsAndTextContinuation(t *testing.T) {
	fx := newFSFixture(t, "codex")
	for i := range 90 {
		mustWrite(t, fx.root, fmt.Sprintf("g/%03d-%s.txt", i, strings.Repeat("x", 90)), "x")
	}
	text, failed := fx.call("fs.glob", map[string]any{"path": "g", "pattern": "*"})
	if failed || len(text) > fsResultBudget || !strings.Contains(text, "continue with offset=") {
		t.Fatalf("text budget %d: %v %s", len(text), failed, text)
	}
	setCap(t, &fsGrepScanEntries, 2)
	text, failed = fx.call("fs.glob", map[string]any{"path": "g", "pattern": "*", "respect_gitignore": false, "format": "json"})
	result := decodeGlob(t, text)
	if failed || len(result.Entries) != 2 || !result.Truncated || result.NextOffset != nil {
		t.Fatalf("scan cap: %v %s", failed, text)
	}
}

func TestFSGlobRigStudioConfinementAndOmittedKey(t *testing.T) {
	s, _, _ := newRigStudioCodeModeFixture(t, "codex")
	entry, ok := s.hostedSessionEntry()
	if !ok {
		t.Fatal("missing hosted binding")
	}
	mustWrite(t, entry.root, "inside.txt", "x")
	text, failed := rigStudioCallTool(t, s, "fs.glob", map[string]any{"pattern": "*.txt"})
	if failed || text != "inside.txt\n" {
		t.Fatalf("omitted path/key: %v %s", failed, text)
	}
	for _, path := range []string{"..", filepath.Join(t.TempDir(), "outside")} {
		text, failed = rigStudioCallTool(t, s, "fs.glob", map[string]any{"pattern": "**", "path": path})
		if !failed || !strings.Contains(text, "escapes pack root") {
			t.Fatalf("escape: %v %s", failed, text)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(entry.root, "escape")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	text, failed = rigStudioCallTool(t, s, "fs.glob", map[string]any{"pattern": "**", "path": "escape"})
	if !failed || !strings.Contains(text, "escapes pack root") {
		t.Fatalf("symlink escape: %v %s", failed, text)
	}
}

func TestFSGrepLegacyIgnoreDefaultAndOptIn(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "g/.gitignore", "hidden.txt\n")
	mustWrite(t, fx.root, "g/hidden.txt", "needle\n")
	mustWrite(t, fx.root, "g/visible.txt", "needle\n")
	want := "g/hidden.txt:1:needle\ng/visible.txt:1:needle\n"
	text, failed := fx.call("fs.grep", map[string]any{"path": "g", "pattern": "needle"})
	if failed || text != "g/visible.txt:1:needle\n" {
		t.Fatalf("legacy default: %v %q", failed, text)
	}
	text, failed = fx.call("fs.grep", map[string]any{"path": "g", "pattern": "needle", "respect_gitignore": false})
	if failed || text != want {
		t.Fatalf("explicit false: %v %q", failed, text)
	}
	text, failed = fx.call("fs.grep", map[string]any{"path": "g", "pattern": "needle", "respect_gitignore": true})
	if failed || text != "g/visible.txt:1:needle\n" {
		t.Fatalf("opt-in: %v %q", failed, text)
	}
}

func TestFSGrepContextModesPagingAndJSON(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "a.txt", "zero\nHit.one\ntwo\nthree\nfour\nfive\nHIT.ONE\nseven\n")
	mustWrite(t, fx.root, "b.txt", "Hit.one\nHit.one\n")
	text, failed := fx.call("fs.grep", map[string]any{"path": "a.txt", "pattern": "hit.one", "literal": true, "case_insensitive": true, "before": 1, "after": 1})
	want := "a.txt-1-zero\na.txt:2:Hit.one\na.txt-3-two\n--\na.txt-6-five\na.txt:7:HIT.ONE\na.txt-8-seven\n"
	if failed || text != want {
		t.Fatalf("context: %v %q want %q", failed, text, want)
	}
	text, failed = fx.call("fs.grep", map[string]any{"path": "b.txt", "pattern": "Hit", "before": 1, "after": 1})
	if failed || text != "b.txt:1:Hit.one\nb.txt:2:Hit.one\n" {
		t.Fatalf("adjacent contexts: %v %q", failed, text)
	}
	for _, mode := range []string{"files", "count"} {
		text, failed = fx.call("fs.grep", map[string]any{"path": ".", "pattern": "Hit", "mode": mode, "offset": 1, "limit": 1, "format": "json"})
		result := decodeGrep(t, text)
		if failed || result.Mode != mode || result.Matches != nil || result.Files == nil || len(*result.Files) != 1 || (*result.Files)[0].Path != "b.txt" || result.Truncated {
			t.Fatalf("%s JSON: %v %s", mode, failed, text)
		}
		if mode == "count" && ((*result.Files)[0].Count == nil || *(*result.Files)[0].Count != 2) {
			t.Fatalf("count: %s", text)
		}
		text, failed = fx.call("fs.grep", map[string]any{"path": ".", "pattern": "Hit", "mode": mode, "limit": 1})
		first := "a.txt"
		if mode == "count" {
			first += ":1"
		}
		if failed || text != first+"\n[truncated: continue with offset=1]\n" {
			t.Fatalf("%s text: %v %q", mode, failed, text)
		}
	}
	text, failed = fx.call("fs.grep", map[string]any{"path": "a.txt", "pattern": "hit.one", "literal": true, "case_insensitive": true, "before": 1, "after": 1, "limit": 1, "format": "json"})
	result := decodeGrep(t, text)
	if failed || result.Root != fsSearchFixtureRoot(t, fx.root) || result.Mode != "content" || result.Matches == nil || len(*result.Matches) != 1 || !result.Truncated || result.NextOffset == nil || *result.NextOffset != 1 {
		t.Fatalf("content JSON: %v %s", failed, text)
	}
	m := (*result.Matches)[0]
	if m.Line != 2 || m.Before[0].Text != "zero" || m.After[0].Text != "two" {
		t.Fatalf("context JSON: %s", text)
	}
	text, failed = fx.call("fs.grep", map[string]any{"path": "a.txt", "pattern": "hit.one", "literal": true, "case_insensitive": true, "offset": 1, "limit": 1})
	if failed || text != "a.txt:7:HIT.ONE\n" {
		t.Fatalf("resume: %v %q", failed, text)
	}
	mustWrite(t, fx.root, "literal.txt", "a+b\naaab\n")
	text, failed = fx.call("fs.grep", map[string]any{"path": "literal.txt", "pattern": "a+b", "literal": true})
	if failed || text != "literal.txt:1:a+b\n" {
		t.Fatalf("literal: %v %q", failed, text)
	}
}

func TestFSGrepJSONBoundsAndNotes(t *testing.T) {
	fx := newFSFixture(t, "codex")
	mustWrite(t, fx.root, "wide.txt", "a"+strings.Repeat("é", 2500)+"\n")
	text, failed := fx.call("fs.grep", map[string]any{"path": "wide.txt", "pattern": "a", "format": "json"})
	result := decodeGrep(t, text)
	if failed || !utf8.ValidString(text) || len((*result.Matches)[0].Text) > 4200 || len(result.Notes) == 0 || !strings.Contains((*result.Matches)[0].Text, "line cut at 4095") {
		t.Fatalf("wide JSON: %v %s", failed, text)
	}
	mustWrite(t, fx.root, "many.txt", strings.Repeat("a\n", 1100))
	text, failed = fx.call("fs.grep", map[string]any{"path": "many.txt", "pattern": "a", "format": "json", "limit": 2000})
	result = decodeGrep(t, text)
	if failed || len(*result.Matches) != 1000 || !result.Truncated || *result.NextOffset != 1000 {
		t.Fatalf("JSON record bound: %v %d", failed, len(*result.Matches))
	}
	mustWrite(t, fx.root, "notes/a.bin", "a\x00b")
	mustWrite(t, fx.root, "notes/b.txt", strings.Repeat("a", 100))
	setCap(t, &fsGrepFileBytes, 50)
	text, failed = fx.call("fs.grep", map[string]any{"path": "notes", "pattern": "a", "format": "json"})
	result = decodeGrep(t, text)
	if failed || len(*result.Matches) != 0 || len(result.Notes) != 2 {
		t.Fatalf("notes: %v %s", failed, text)
	}
	setCap(t, &fsGrepScanEntries, 1)
	text, failed = fx.call("fs.grep", map[string]any{"path": "notes", "pattern": "a", "format": "json"})
	result = decodeGrep(t, text)
	if failed || !result.Truncated || result.NextOffset != nil {
		t.Fatalf("scan cap: %v %s", failed, text)
	}
}

func fsSearchFixtureRoot(t *testing.T, path string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestFSGrepWideContextMakesProgress(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "context.txt", strings.Repeat(strings.Repeat("x", 500)+"\n", 20)+"hit\n"+strings.Repeat(strings.Repeat("x", 500)+"\n", 20))
	text, failed := fx.call("fs.grep", map[string]any{"path": "context.txt", "pattern": "hit", "before": 20, "after": 20})
	if failed || len(text) > fsResultBudget || !strings.Contains(text, "context.txt:21:hit") || !strings.Contains(text, "context cut") {
		t.Fatalf("context budget %d: %v %s", len(text), failed, text)
	}
}

// fsGrepContextWant renders the text reply for c.txt (lines l1..l9, hit on
// line 5) with the given resolved before/after context.
func fsGrepContextWant(before, after int) string {
	var b strings.Builder
	for i := 5 - before; i <= 5+after; i++ {
		if i == 5 {
			b.WriteString("c.txt:5:hit\n")
			continue
		}
		fmt.Fprintf(&b, "c.txt-%d-l%d\n", i, i)
	}
	return b.String()
}

func TestFSGrepContextLinesFollowsRgDashC(t *testing.T) {
	fx := newFSFixture(t, "codex")
	mustWrite(t, fx.root, "c.txt", "l1\nl2\nl3\nl4\nhit\nl6\nl7\nl8\nl9\n")
	cases := []struct {
		name          string
		args          map[string]any
		before, after int
	}{
		{"context only", map[string]any{"context_lines": 1}, 1, 1},
		{"explicit before 0", map[string]any{"context_lines": 2, "before": 0}, 0, 2},
		{"explicit after wins", map[string]any{"context_lines": 1, "after": 2}, 1, 2},
		{"explicit after 0", map[string]any{"context_lines": 3, "after": 0}, 3, 0},
		{"zero", map[string]any{"context_lines": 0}, 0, 0},
		{"zero with before", map[string]any{"context_lines": 0, "before": 1}, 1, 0},
		{"negative clamps before fallback", map[string]any{"context_lines": -1, "before": 2}, 2, 0},
		{"float integer", map[string]any{"context_lines": 2.0}, 2, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{"path": "c.txt", "pattern": "hit"}
			for k, v := range tc.args {
				args[k] = v
			}
			text, failed := fx.call("fs.grep", args)
			if want := fsGrepContextWant(tc.before, tc.after); failed || text != want {
				t.Fatalf("%v: %v %q want %q", tc.args, failed, text, want)
			}
		})
	}

	// context_lines alone passes the advanced gate: separators and JSON slices.
	mustWrite(t, fx.root, "a.txt", "zero\nHit.one\ntwo\nthree\nfour\nfive\nHIT.ONE\nseven\n")
	text, failed := fx.call("fs.grep", map[string]any{"path": "a.txt", "pattern": `(?i)hit\.one`, "context_lines": 1})
	if want := "a.txt-1-zero\na.txt:2:Hit.one\na.txt-3-two\n--\na.txt-6-five\na.txt:7:HIT.ONE\na.txt-8-seven\n"; failed || text != want {
		t.Fatalf("context-only separator: %v %q want %q", failed, text, want)
	}
	text, failed = fx.call("fs.grep", map[string]any{"path": "c.txt", "pattern": "hit", "context_lines": 2, "after": 0, "format": "json"})
	result := decodeGrep(t, text)
	if failed || result.Matches == nil || len(*result.Matches) != 1 {
		t.Fatalf("context JSON: %v %s", failed, text)
	}
	if m := (*result.Matches)[0]; len(m.Before) != 2 || m.Before[0].Text != "l3" || m.Before[1].Text != "l4" || len(m.After) != 0 {
		t.Fatalf("context JSON slices: %s", text)
	}

	// Out-of-range values clamp to 20 per side, like before/after.
	var wide strings.Builder
	for i := 1; i <= 45; i++ {
		if i == 23 {
			wide.WriteString("hit\n")
		} else {
			fmt.Fprintf(&wide, "w%d\n", i)
		}
	}
	mustWrite(t, fx.root, "wide.txt", wide.String())
	text, failed = fx.call("fs.grep", map[string]any{"path": "wide.txt", "pattern": "hit", "context_lines": 25, "format": "json"})
	result = decodeGrep(t, text)
	if failed || result.Matches == nil || len(*result.Matches) != 1 {
		t.Fatalf("clamped JSON: %v %s", failed, text)
	}
	if m := (*result.Matches)[0]; len(m.Before) != 20 || len(m.After) != 20 || m.Before[0].Line != 3 || m.After[19].Line != 43 {
		t.Fatalf("context_lines 25 not clamped to 20: %s", text)
	}

	// Non-integers reach the handler on direct MCP and are refused there.
	for _, bad := range []any{"1", 1.5, nil, true} {
		text, failed = fx.call("fs.grep", map[string]any{"path": "c.txt", "pattern": "hit", "context_lines": bad})
		if !failed || !strings.Contains(text, "context_lines must be an integer") {
			t.Fatalf("context_lines %#v: %v %q", bad, failed, text)
		}
	}
}

func TestFSGlobAndJSONGrepProtectCredentialAliases(t *testing.T) {
	fx := newFSFixture(t, "codex")
	credential, err := wscred.DefaultPath(os.Getenv("WS_CACHE_HOME"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Dir(credential), filepath.Base(credential), "private-hit")
	if err := os.Link(credential, filepath.Join(fx.root, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, fx.root, "public.txt", "public-hit")
	text, failed := fx.call("fs.glob", map[string]any{"pattern": "*.txt", "format": "json"})
	result := decodeGlob(t, text)
	if failed || len(result.Entries) != 1 || result.Entries[0].Path != "public.txt" {
		t.Fatalf("glob leaked credential alias: %v %s", failed, text)
	}
	text, failed = fx.call("fs.glob", map[string]any{"path": filepath.Dir(credential), "pattern": "**"})
	if !failed || !strings.Contains(text, "provider credential store is protected") {
		t.Fatalf("glob protected root: %v %s", failed, text)
	}
	text, failed = fx.call("fs.grep", map[string]any{"path": ".", "pattern": "hit", "format": "json"})
	grep := decodeGrep(t, text)
	if failed || len(*grep.Matches) != 1 || (*grep.Matches)[0].Path != "public.txt" || strings.Contains(text, "private-hit") {
		t.Fatalf("grep leaked credential alias: %v %s", failed, text)
	}
}

func TestFSGrepExplicitOptionsPreserveGitfileReads(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite(t, root, ".git", "gitdir: elsewhere\n")
	legacy, err := fsGrep(root, root, "gitdir", "")
	if err != nil || legacy != ".git:1:gitdir: elsewhere\n" {
		t.Fatalf("legacy gitfile %q %v", legacy, err)
	}
	text, err := fsGrepWithOptions(root, root, "gitdir", "", fsGrepOptions{jsonFormat: true})
	result := decodeGrep(t, text)
	if err != nil || len(*result.Matches) != 1 || (*result.Matches)[0].Path != ".git" {
		t.Fatalf("options changed read set: %s %v", text, err)
	}
}

func TestFSGrepPathGlobs(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	names := []string{"other.go", "internal/mcp/a.go", "internal/mcp/a_test.go", "internal/mcp/sub/keep.go"}
	for _, name := range names {
		mustWrite(t, fx.root, name, "needle\n")
	}
	cases := []struct {
		glob  string
		want  []string
		prune bool
	}{
		{"!internal/mcp/**", names[:1], true},
		{"!**/mcp/**", names[:1], true},
		{"!/internal/mcp/**", names[:1], true},
		{"!./internal/mcp/**", names[:1], true},
		{"!internal/mcp/", names[:1], true},
		{"internal/mcp/*.go", names[1:3], false},
		{"./internal/mcp/*.go", names[1:3], false},
		{"internal/**/*.go", names[1:], false},
		{"internal/mcp/*.{go,ts}", names[1:3], false},
		{"*.go,!internal/mcp/**,!*_test.go", names[:1], true},
		{"!internal/mcp/*", []string{names[0], names[3]}, false},
		{"!internal/mcp/*.go", []string{names[0], names[3]}, false},
	}
	for _, tc := range cases {
		t.Run(tc.glob, func(t *testing.T) {
			matcher, err := compileFSGrepGlobMatcher(tc.glob)
			if err != nil {
				t.Fatal(err)
			}
			if got := matcher.pruneDir("internal/mcp"); got != tc.prune {
				t.Fatalf("prune=%v want %v", got, tc.prune)
			}
			for _, mode := range []string{"legacy", "content", "files"} {
				args := map[string]any{"path": ".", "pattern": "needle", "glob": tc.glob}
				if mode != "legacy" {
					args["format"] = "json"
					args["mode"] = mode
				}
				text, failed := fx.call("fs.grep", args)
				if failed {
					t.Fatal(text)
				}
				var got []string
				if mode == "legacy" {
					for _, name := range names {
						if strings.Contains(text, name+":1:needle") {
							got = append(got, name)
						}
					}
				} else {
					result := decodeGrep(t, text)
					if mode == "content" {
						for _, m := range *result.Matches {
							got = append(got, m.Path)
						}
					} else {
						for _, f := range *result.Files {
							got = append(got, f.Path)
						}
					}
				}
				sort.Strings(got)
				want := append([]string(nil), tc.want...)
				sort.Strings(want)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%s got %v want %v: %s", mode, got, want, text)
				}
			}
			// Count actual traversal entries: recursive exclusions must avoid reading children.
			protection := &fsProtection{cred: wsdashboard.NewProviderCredentialProtection()}
			walk := &fsWalkOptions{pruneDir: matcher.pruneDir, protection: protection}
			err = fsWalk(fx.root, protection, func(_ string, _ fs.DirEntry) error { return nil }, func() {}, walk)
			if err != nil {
				t.Fatal(err)
			}
			// Root .git, other.go, internal, and internal/mcp are visited.
			if tc.prune && walk.entries != 4 {
				t.Fatalf("visited %d entries, want 4", walk.entries)
			}
		})
	}
	text, failed := fx.call("fs.list", map[string]any{"path": ".", "glob": "internal/*", "format": "json"})
	if failed || strings.Contains(text, `"name":"internal"`) {
		t.Fatalf("list basename contract: %s", text)
	}
	// Explicit files historically bypass the glob in both implementations.
	for _, mode := range []string{"legacy", "content"} {
		args := map[string]any{"path": "other.go", "pattern": "needle", "glob": "!*.go"}
		if mode != "legacy" {
			args["format"] = "json"
		}
		text, failed := fx.call("fs.grep", args)
		if failed || !strings.Contains(text, "needle") {
			t.Fatalf("single file: %s", text)
		}
	}
}

func TestFSGlobDepthPruning(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, ".hidden", "x")
	mustWrite(t, root, "a/x/b", "x")
	for i := 0; i < 40; i++ {
		mustWrite(t, root, fmt.Sprintf("a/x/deep/sub/file%02d", i), "x")
	}
	// Scoped ignore files below the bound must never be loaded.
	mustWrite(t, root, "a/x/deep/.gitignore", "*.tmp\n")
	guard := newFSProtection(nil)
	for _, tc := range []struct {
		pattern string
		entries int
		paths   []string
	}{
		{"*", 2, []string{".hidden", "a"}},
		{"a/*/b", 5, []string{"a/x/b"}},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			re, err := fsPathPattern(tc.pattern, true)
			if err != nil {
				t.Fatal(err)
			}
			scan := func(depth int) int {
				o := &fsWalkOptions{protection: guard, directories: true, maxDepth: depth}
				if err := fsWalk(root, guard, func(string, fs.DirEntry) error { return nil }, func() {}, o); err != nil {
					t.Fatal(err)
				}
				return o.entries
			}
			before, after := scan(0), scan(fsPathPatternMaxDepth(re))
			if after != tc.entries || before <= after {
				t.Fatalf("before=%d after=%d want=%d", before, after, tc.entries)
			}
			t.Logf("pattern %q scanned entries: before=%d after=%d", tc.pattern, before, after)
			setCap(t, &fsGrepScanEntries, 10)
			text, err := fsGlob(fsLimits{}, nil, root, tc.pattern, true, 0, 200, true)
			if err != nil {
				t.Fatal(err)
			}
			result := decodeGlob(t, text)
			var paths []string
			for _, e := range result.Entries {
				paths = append(paths, e.Path)
			}
			if result.Truncated || !reflect.DeepEqual(paths, tc.paths) {
				t.Fatalf("result: %s", text)
			}
			text, err = fsGlob(fsLimits{}, nil, root, "**", true, 0, 200, true)
			if err != nil || !decodeGlob(t, text).Truncated {
				t.Fatalf("recursive cap: %v %s", err, text)
			}
		})
	}
}

// Raw fs.grep is unchanged by the kind surface: an absent or null kind and
// an ignored match_in give byte-identical text and JSON with the 100-match
// default page, and never reach the code index.
func TestFSGrepRawModeUnchangedWithoutKind(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	var b strings.Builder
	for i := 1; i <= 150; i++ {
		fmt.Fprintf(&b, "func needle%d() {}\n", i)
	}
	mustWrite(t, fx.root, "a.go", b.String())
	runGit(t, fx.root, "add", "-A")
	runGit(t, fx.root, "commit", "-qm", "fixture")

	for _, format := range []string{"text", "json"} {
		var replies []string
		for _, extra := range []map[string]any{{}, {"kind": nil}, {"match_in": "all"}, {"kind": nil, "match_in": "signature"}} {
			args := map[string]any{"path": ".", "pattern": "needle", "format": format}
			for k, v := range extra {
				args[k] = v
			}
			text, failed := fx.call("fs.grep", args)
			if failed {
				t.Fatalf("%s %v: %s", format, extra, text)
			}
			replies = append(replies, text)
		}
		for i, r := range replies[1:] {
			if r != replies[0] {
				t.Fatalf("%s reply %d differs:\n%s\nwant:\n%s", format, i+1, r, replies[0])
			}
		}
		if format == "text" {
			if strings.HasPrefix(replies[0], "---\n") || strings.Count(replies[0], "a.go:") != 100 ||
				!strings.HasSuffix(replies[0], "[truncated: continue with offset=100]\n") {
				t.Fatalf("raw text changed:\n%s", replies[0])
			}
			continue
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(replies[0]), &raw); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"counts", "cols", "rows", "text_counted"} {
			if _, ok := raw[key]; ok {
				t.Fatalf("raw JSON grew symbol key %q: %s", key, replies[0][:min(len(replies[0]), 300)])
			}
		}
		if got := decodeGrep(t, replies[0]); got.Matches == nil || len(*got.Matches) != 100 {
			t.Fatalf("raw JSON page = %v", got.Matches)
		}
	}
	if fsSymbolManagerCreated(fx.s) {
		t.Fatal("raw mode created the code index manager")
	}
}
