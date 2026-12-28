package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
)

// The fixtures below hold only .go and .txt files: Go's grammar comes from
// a local directory holding the pinned module's blob, and .txt has no
// grammar, so no test ever fetches a grammar over the network.

// Capture the production defaults before init() extends them for the test
// binary, so TestFSSymbolDefaultRefreshWaits still asserts them.
var (
	fsSymbolDefaultPatternRefreshWait = fsSymbolPatternRefreshWait
	fsSymbolDefaultOutlineRefreshWait = fsSymbolOutlineRefreshWait
)

// The production refresh waits are short enough for a loaded or -race run to
// expire on a healthy fixture, so tests wait long enough to see the refreshed
// answer; the bounded-wait tests shorten the wait themselves.
func init() {
	fsSymbolPatternRefreshWait, fsSymbolOutlineRefreshWait = 10*time.Minute, 10*time.Minute
}

func TestFSSymbolDefaultRefreshWaits(t *testing.T) {
	t.Parallel()
	if fsSymbolDefaultPatternRefreshWait != 3*time.Second || fsSymbolDefaultOutlineRefreshWait != 15*time.Second {
		t.Fatalf("default refresh waits = (%v, %v), want (3s, 15s)",
			fsSymbolDefaultPatternRefreshWait, fsSymbolDefaultOutlineRefreshWait)
	}
}

func fsSymbolSetConfig(t *testing.T, fx *fsFixture, key, value string) {
	t.Helper()
	r := wsconfig.NewResolver(fx.s.configOptions(), builtinConfigDefaults(), nil, nil)
	if err := r.Set(key, value, wsconfig.SetOptions{}); err != nil {
		t.Fatalf("set %s: %v", key, err)
	}
}

// fsSymbolGrammarBlobDir returns the pinned gotreesitter module's
// grammar_blobs directory from the module cache, offline. Tests whose fixture
// replaces HOME (newFSFixture) must call it before the fixture so the go
// subprocess sees the real module cache.
func fsSymbolGrammarBlobDir(t *testing.T) string {
	t.Helper()
	cmd := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/odvcencio/gotreesitter")
	cmd.Env = append(os.Environ(), "GOPROXY=off")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list gotreesitter: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		t.Fatal("go list gotreesitter: empty module Dir")
	}
	return filepath.Join(dir, "grammars", "grammar_blobs")
}

// fsSymbolLocalGoGrammar points the fixture's code index at a local
// directory holding the pinned gotreesitter module's verified go.bin.
func fsSymbolLocalGoGrammar(t *testing.T, fx *fsFixture) {
	t.Helper()
	fsSymbolUseGoGrammar(t, fx, fsSymbolGrammarBlobDir(t))
}

// fsSymbolUseGoGrammar is fsSymbolLocalGoGrammar with the blob directory
// already resolved by fsSymbolGrammarBlobDir.
func fsSymbolUseGoGrammar(t *testing.T, fx *fsFixture, blobDir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(blobDir, "go.bin"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexGrammarLocalDir, dir)
}

func fsSymbolCommit(t *testing.T, root string) {
	t.Helper()
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-qm", "fixture")
}

func fsSymbolCall(t *testing.T, fx *fsFixture, args map[string]any) fsSymbolJSONResult {
	t.Helper()
	args["format"] = "json"
	text, failed := fx.call("code.symbols", args)
	if failed {
		t.Fatalf("code.symbols %v failed: %s", args, text)
	}
	var out fsSymbolJSONResult
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
	return out
}

// fsSymbolRowFile and fsSymbolRowTier read one JSON row's columns.
func fsSymbolRowFile(out fsSymbolJSONResult, row []any) string {
	return out.Files[int(row[0].(float64))]
}

func fsSymbolRowTier(row []any) int { return int(row[4].(float64)) }

func fsSymbolManagerCreated(s *Server) bool {
	s.codeIndexMu.Lock()
	defer s.codeIndexMu.Unlock()
	return s.codeIndex != nil
}

func TestFSSymbolArgumentValidationBeforeSideEffects(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "a.txt", "Hello\n")
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"bad kind", map[string]any{"kind": "bogus"}, "kind must be"},
		{"empty kinds", map[string]any{"kind": []any{}}, "kind must be"},
		{"bad match_in", map[string]any{"kind": "fn", "match_in": "body"}, "match_in must be"},
		{"match_in without kind", map[string]any{"match_in": "body"}, "match_in must be"},
		// fs.grep's raw-only arguments are not in the code.symbols schema.
		{"raw mode", map[string]any{"kind": "fn", "mode": "content"}, "unknown arguments: mode"},
		{"raw context", map[string]any{"kind": "fn", "context_lines": 0}, "unknown arguments: context_lines"},
		{"raw before", map[string]any{"before": 1}, "unknown arguments: before"},
		{"bad regex", map[string]any{"kind": "fn", "pattern": "("}, "bad pattern"},
		{"bad bool", map[string]any{"kind": "fn", "literal": "yes"}, "literal must be a boolean"},
		{"negative offset", map[string]any{"kind": "fn", "offset": -1}, "offset must not be negative"},
		{"offset overflow", map[string]any{"kind": "fn", "offset": float64(fsSymbolMaxOffset) + 1}, "offset must be at most"},
		{"bad format", map[string]any{"kind": "fn", "format": "yaml"}, `format must be`},
	} {
		args := map[string]any{"path": ".", "pattern": "Hello"}
		for k, v := range tc.args {
			args[k] = v
		}
		text, failed := fx.call("code.symbols", args)
		if !failed || !strings.Contains(text, tc.want) {
			t.Errorf("%s: want error %q, got %v %s", tc.name, tc.want, failed, text)
		}
	}
	if fsSymbolManagerCreated(fx.s) {
		t.Fatal("argument errors reached the code index manager")
	}
	// fs.grep is a pure text grep: a non-null kind or match_in (even valid)
	// is refused with a pointer to code.symbols, and plain calls answer.
	for _, extra := range []map[string]any{{"kind": "fn"}, {"match_in": "all"}, {"kind": "def", "mode": "files"}} {
		args := map[string]any{"path": ".", "pattern": "Hello"}
		for k, v := range extra {
			args[k] = v
		}
		text, failed := fx.call("fs.grep", args)
		if !failed || !strings.HasPrefix(text, "fs.grep: ") || !strings.Contains(text, "code.symbols") || strings.Contains(text, "a.txt") {
			t.Errorf("fs.grep %v: want a refusal naming code.symbols, got %v %s", extra, failed, text)
		}
	}
	text, failed := fx.call("fs.grep", map[string]any{"path": ".", "pattern": "Hello"})
	if failed || !strings.Contains(text, "a.txt") {
		t.Fatalf("raw grep: %v %s", failed, text)
	}
	if fsSymbolManagerCreated(fx.s) {
		t.Fatal("raw fs.grep touched the code index")
	}
}

func TestFSSymbolDefinitionsThenTextFallback(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	fsSymbolLocalGoGrammar(t, fx)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello() {}\n")
	mustWrite(t, fx.root, "notes.txt", "say Hello there\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": "Hello", "kind": "fn"})
	if out.IndexStatus != "" || out.Counts.Confirmed != 1 || !out.TextCounted || out.Counts.Text == nil || *out.Counts.Text < 1 {
		t.Fatalf("counts: %+v", out)
	}
	if len(out.Rows) < 2 || fsSymbolRowTier(out.Rows[0]) != 1 || fsSymbolRowFile(out, out.Rows[0]) != "a.go" || out.Rows[0][3] != "fn" {
		t.Fatalf("first row is not the definition: %+v", out)
	}
	sawNotes := false
	for _, row := range out.Rows[1:] {
		if fsSymbolRowTier(row) != 3 {
			t.Fatalf("definition after text: %+v", out)
		}
		sawNotes = sawNotes || fsSymbolRowFile(out, row) == "notes.txt"
	}
	if !sawNotes || out.NextOffset != 0 {
		t.Fatalf("text fallback: %+v", out)
	}

	text, failed := fx.call("code.symbols", map[string]any{"path": ".", "pattern": "Hello", "kind": []any{"fn", "type"}})
	if failed || !strings.Contains(text, "a.go") || !strings.Contains(text, "notes.txt") {
		t.Fatalf("text format: %v %s", failed, text)
	}
}

func TestFSSymbolDefinitionsFillingPageSkipText(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	fsSymbolLocalGoGrammar(t, fx)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello1() {}\n\nfunc Hello2() {}\n")
	mustWrite(t, fx.root, "notes.txt", "Hello\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": "Hello", "kind": "fn", "limit": 1})
	if len(out.Rows) != 1 || out.TextCounted || out.Counts.Text != nil || out.NextOffset != 1 || fsSymbolRowTier(out.Rows[0]) != 1 {
		t.Fatalf("filled page: %+v", out)
	}
	// Past the definitions, the text tier pages with the adjusted offset.
	out = fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": "Hello", "kind": "fn", "offset": 2, "limit": 1})
	if len(out.Rows) != 1 || !out.TextCounted || out.Counts.Text == nil || fsSymbolRowTier(out.Rows[0]) != 3 {
		t.Fatalf("text page: %+v", out)
	}
	if text := *out.Counts.Text; text > 1 && out.NextOffset != 3 {
		t.Fatalf("text next_offset with %d text hits: %+v", text, out)
	}
}

func TestFSSymbolDisabledIndexDegradesToText(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexEnabled, "false")
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello() {}\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": "Hello", "kind": "fn"})
	if out.IndexStatus != "disabled" || out.Counts.Confirmed != 0 || !out.TextCounted || len(out.Rows) != 1 || fsSymbolRowTier(out.Rows[0]) != 3 {
		t.Fatalf("disabled: %+v", out)
	}
	if len(out.Notes) == 0 || !strings.Contains(out.Notes[0], "disabled") {
		t.Fatalf("disabled without a visible note: %+v", out)
	}
}

func TestFSSymbolCorruptLocalGrammarIsPartial(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	dir := t.TempDir()
	mustWrite(t, dir, "go.bin", "not a grammar")
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexGrammarLocalDir, dir)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello() {}\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": "Hello", "kind": "fn"})
	if out.IndexStatus != "partial" || !out.TextCounted || len(out.Rows) == 0 {
		t.Fatalf("corrupt grammar: %+v", out)
	}
}

func TestFSSymbolHostedWithoutManagerIsOffline(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	fx.s.codeIndexMu.Lock()
	fx.s.codeIndexHosted = true
	fx.s.codeIndexMu.Unlock()
	mustWrite(t, fx.root, "a.txt", "Hello\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": "Hello", "kind": "def"})
	if out.IndexStatus != "offline" || !out.TextCounted || len(out.Rows) != 1 || !strings.Contains(strings.Join(out.Notes, "\n"), fsSymbolNoteNoManager) {
		t.Fatalf("offline: %+v", out)
	}
}

func TestFSSymbolScopeRefusals(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "a.txt", "Hello\n")
	nested := filepath.Join(fx.root, "vendored")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitDirect(t, nested)
	mustWrite(t, nested, "b.txt", "Hello\n")
	outside := t.TempDir()
	mustWrite(t, outside, "c.txt", "Hello\n")
	for _, tc := range []struct{ path, want string }{
		{outside, "outside"},
		{"vendored", "nested git repository"},
		{".git", ".git"},
	} {
		text, failed := fx.call("code.symbols", map[string]any{"path": tc.path, "pattern": "Hello", "kind": "fn"})
		// Each refusal points to fs.grep for raw text.
		if !failed || !strings.Contains(text, tc.want) || !strings.HasPrefix(text, "code.symbols: ") || !strings.Contains(text, "fs.grep") {
			t.Errorf("%s: want error %q, got %v %s", tc.path, tc.want, failed, text)
		}
	}
}

// code.symbols defaults path to the session root and kind to def.
func TestCodeSymbolsDefaultsPathAndKind(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	fsSymbolLocalGoGrammar(t, fx)
	mustWrite(t, fx.root, "pkg/a.go", "package pkg\n\ntype Hello struct{}\n\nfunc HelloFn() {}\n")
	fsSymbolCommit(t, fx.root)

	defaulted := fsSymbolCall(t, fx, map[string]any{"pattern": "^Hello"})
	explicit := fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": "^Hello", "kind": "def"})
	if got, want := fsSymbolDefNames(defaulted), fsSymbolDefNames(explicit); !slices.Equal(got, want) || len(got) != 2 {
		t.Fatalf("defaults = %v, explicit path . kind def = %v", got, want)
	}
	if defaulted.Counts.Confirmed != explicit.Counts.Confirmed || len(defaulted.Rows) != len(explicit.Rows) {
		t.Fatalf("defaults %+v, explicit %+v", defaulted, explicit)
	}
}

func TestFSSymbolPathAndGlobScope(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexEnabled, "false")
	mustWrite(t, fx.root, "pkg/a.go", "package pkg\n\nfunc Hello() {}\n")
	mustWrite(t, fx.root, "pkg/n.txt", "Hello\n")
	mustWrite(t, fx.root, "other/b.go", "package other\n\nfunc Hello() {}\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, map[string]any{"path": "pkg", "pattern": "Hello", "kind": "fn"})
	if len(out.Rows) != 2 || *out.Counts.Text != 2 {
		t.Fatalf("path scope: %+v", out)
	}
	for _, f := range out.Files {
		if !strings.HasPrefix(f, "pkg/") {
			t.Fatalf("path scope leaked %s: %+v", f, out)
		}
	}
	out = fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": "Hello", "kind": "fn", "glob": "*.txt"})
	if len(out.Files) != 1 || out.Files[0] != "pkg/n.txt" || *out.Counts.Text != 1 {
		t.Fatalf("glob scope: %+v", out)
	}
	out = fsSymbolCall(t, fx, map[string]any{"path": "other/b.go", "pattern": "Hello", "kind": "fn"})
	if len(out.Files) != 1 || out.Files[0] != "other/b.go" {
		t.Fatalf("file scope: %+v", out)
	}
}

func TestFSSymbolRefusesCredentialHardLink(t *testing.T) {
	// Not parallel: the native credential deny set reads the process
	// environment. Only .txt files, so no grammar is ever needed.
	fx := newFSFixture(t, "codex")
	mustWrite(t, fx.root, "public.txt", "public-hit\n")
	fsSymbolCommit(t, fx.root)
	// Warm first, so the refusal does not depend on a cold call.
	if out := fsSymbolCall(t, fx, map[string]any{"path": ".", "pattern": "hit", "kind": "fn"}); len(out.Rows) != 1 {
		t.Fatalf("warm call: %+v", out)
	}
	credential, err := wscred.DefaultPath(os.Getenv("WS_CACHE_HOME"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Dir(credential), filepath.Base(credential), "private-hit")
	if err := os.Link(credential, filepath.Join(fx.root, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	text, failed := fx.call("code.symbols", map[string]any{"path": ".", "pattern": "hit", "kind": "fn", "format": "json"})
	if !failed || !strings.Contains(text, "extra hard link") || strings.Contains(text, "private-hit") {
		t.Fatalf("credential alias: %v %s", failed, text)
	}
}

// A corrupt stored path (absolute, escaping, unclean, or not slash-canonical)
// is rejected before the ancestor walk, which never reaches "." from an
// absolute path.
func TestFSSymbolScopeRejectsMalformedPaths(t *testing.T) {
	t.Parallel()
	matcher, err := compileFSGrepGlobMatcher("")
	if err != nil {
		t.Fatal(err)
	}
	sc := &fsSymbolScope{root: t.TempDir(), glob: matcher, protection: newFSProtection(nil), memo: map[string]bool{}}
	bad := []string{"", ".", "/", "/abs/a.go", "//a.go", "../a.go", "a/../../b.go", "a/../b.go", "./a.go",
		"a//b.go", "a/", "a/.git/x.go", ".GIT/x.go", "a\x00b.go"}
	if runtime.GOOS == "windows" {
		bad = append(bad, `a\b.go`, "C:/a.go", "C:a.go")
	}
	for _, rel := range bad {
		if sc.include(rel) {
			t.Errorf("include(%q) accepted a malformed path", rel)
		}
	}
	if !sc.include("a/b.go") || !sc.include("a.go") {
		t.Fatal("include rejected a canonical path")
	}
}

// Both openers deny a protected file as not found, so the index skips it
// without a note and the text tier without a skip count.
func TestFSSymbolOpenersDenyAsNotFound(t *testing.T) {
	// Not parallel: the native credential deny set reads the process
	// environment.
	fx := newFSFixture(t, "codex")
	credential, err := wscred.DefaultPath(os.Getenv("WS_CACHE_HOME"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Dir(credential), filepath.Base(credential), "private")
	mustWrite(t, fx.root, "public.go", "package p\n")
	matcher, err := compileFSGrepGlobMatcher("")
	if err != nil {
		t.Fatal(err)
	}
	sc := &fsSymbolScope{root: fx.root, glob: matcher, protection: newFSProtection(nil), memo: map[string]bool{}}
	if !sc.protection.DeniesName(credential) {
		t.Fatalf("fixture credential %s is not denied by name", credential)
	}
	for name, open := range map[string]func(string) (*os.File, error){"openIndexed": sc.openIndexed, "openText": sc.openText} {
		if f, err := open(credential); f != nil || !errors.Is(err, fs.ErrNotExist) {
			if f != nil {
				f.Close()
			}
			t.Fatalf("%s(denied) = %v, %v; want nil, fs.ErrNotExist", name, f, err)
		}
		f, err := open(filepath.Join(fx.root, "public.go"))
		if err != nil {
			t.Fatalf("%s(public): %v", name, err)
		}
		f.Close()
	}
}

// The index's lower-bound note leads, then the text tier's completeness
// notice, ahead of settings and grammar notes, so bounded direct text keeps
// both while dropping later notes.
func TestFSSymbolOrderNotesKeepsLowerBoundsVisible(t *testing.T) {
	t.Parallel()
	capNote := fmt.Sprintf("scoped row cap %d reached: counts and pages are lower bounds; narrow pattern, path, or glob", wscodeindex.RowCap)
	if !wscodeindex.LowerBoundNote(capNote) {
		t.Fatalf("%q is not a lower-bound note", capNote)
	}
	var index []string
	for i := 0; i < 15; i++ {
		index = append(index, fmt.Sprintf("lang%02d grammar offline (3 files use text search): %s", i, strings.Repeat("x", 120)))
	}
	index = append(index[:8], append([]string{capNote}, index[8:]...)...)
	incidental := []string{fsSymbolNoteSettings, "code_index.mirror_url ignored: " + strings.Repeat("y", 150)}
	got := fsSymbolOrderNotes(index, []string{fsSymbolNoteTextPartial}, incidental)
	if len(got) != len(index)+3 || got[0] != capNote || got[1] != fsSymbolNoteTextPartial ||
		got[2] != fsSymbolNoteSettings || got[4] != index[0] || got[len(got)-1] != index[len(index)-1] {
		t.Fatalf("ordered notes = %q", got)
	}
	page := fsSymbolDegradedPage()
	page.Result.Notes = got
	text := mustFormatFSSymbol(t, page, false, fsSymbolDirect())
	for _, want := range []string{capNote, fsSymbolNoteTextPartial, "more notes; use format"} {
		if !strings.Contains(text, want) {
			t.Fatalf("direct text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, index[len(index)-1]) {
		t.Fatalf("direct text kept every note; the bound was not exercised:\n%s", text)
	}
}

// fsSymbolCompleteNotes is out's completeness notes.
func fsSymbolCompleteNotes(out fsSymbolJSONResult) []string {
	var notes []string
	for _, n := range out.Notes {
		if strings.HasPrefix(n, "complete: ") {
			notes = append(notes, n)
		}
	}
	return notes
}

// fsSymbolWantComplete requires exactly the completeness note want, or none
// when want is empty.
func fsSymbolWantComplete(t *testing.T, label string, out fsSymbolJSONResult, want string) {
	t.Helper()
	var wanted []string
	if want != "" {
		wanted = []string{want}
	}
	if got := fsSymbolCompleteNotes(out); !slices.Equal(got, wanted) {
		t.Fatalf("%s: completeness notes %q, want %q (status %q notes %q)", label, got, wanted, out.IndexStatus, out.Notes)
	}
}

func TestFSSymbolCompletenessNotes(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "a.go", "package a\n\n// Hello greets.\nfunc Hello() { HelloTwo() }\n\nfunc HelloTwo() {}\n")
	mustWrite(t, fx.root, "notes.txt", "other words\n")
	fsSymbolCommit(t, fx.root)

	defs := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn"))
	fsSymbolWantComplete(t, "definitions", defs, fsSymbolNoteCompleteDefs)
	if !fsSymbolHasNote(defs, fsSymbolNoteTextNarrowed) {
		t.Fatalf("narrowed note missing beside completeness: %q", defs.Notes)
	}
	paged := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn", "limit", 1))
	fsSymbolWantComplete(t, "paged definitions", paged, fsSymbolNoteCompleteDefs)
	if paged.Counts.Confirmed != 2 || paged.NextOffset != 1 {
		t.Fatalf("paged: %+v", paged)
	}
	outline := fsSymbolCall(t, fx, map[string]any{"path": "."})
	fsSymbolWantComplete(t, "outline", outline, fsSymbolNoteCompleteDefs)
	if !fsSymbolHasNote(outline, fsSymbolNoteOutline) || fsSymbolHasNote(outline, fsSymbolNoteOutlineRefreshing) {
		t.Fatalf("healthy outline notes %q", outline.Notes)
	}
	fsSymbolWantComplete(t, "usage", fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "possible_call")), fsSymbolNoteCompleteUsage)
	mixed := []any{"fn", "possible_call"}
	fsSymbolWantComplete(t, "mixed", fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", mixed)), fsSymbolNoteCompleteMixed)

	mustWrite(t, fx.root, "rec.go", "package a\n\nfunc HelloKept() {}\n\nfunc (((\n")
	fsSymbolCommit(t, fx.root)
	// A commit moves HEAD, so the next search refreshes.
	fsSymbolWantComplete(t, "recoverable definitions", fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn")), fsSymbolNoteCompleteDefsRecoverable)
	fsSymbolWantComplete(t, "recoverable mixed", fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", mixed)), fsSymbolNoteCompleteMixedRecoverable)
}

// A file the index serves nothing for withholds completeness from the refresh
// that parsed it and from every warm search after it.
func TestFSSymbolCompletenessAbsentOnPersistentParseFailure(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello() {}\n")
	mustWrite(t, fx.root, "bad.go", "}}}} ((((\n")
	fsSymbolCommit(t, fx.root)
	for _, call := range []string{"first", "second"} {
		for label, args := range map[string]map[string]any{
			"definitions": fsSymbolQ("Hello", "kind", "fn"),
			"outline":     {"path": "."},
			"mixed":       fsSymbolQ("Hello", "kind", []any{"fn", "possible_call"}),
		} {
			out := fsSymbolCall(t, fx, args)
			if out.IndexStatus != "" || len(out.Rows) == 0 {
				t.Fatalf("%s %s: %+v", call, label, out)
			}
			fsSymbolWantComplete(t, call+" "+label, out, "")
		}
	}
}

func TestFSSymbolCompletenessAbsentWhenDegraded(t *testing.T) {
	t.Parallel()
	disabled := newParallelFSFixture(t, "codex")
	fsSymbolSetConfig(t, disabled, wsconfig.ItemCodeIndexEnabled, "false")
	offline := newParallelFSFixture(t, "codex")
	offline.s.codeIndexMu.Lock()
	offline.s.codeIndexHosted = true
	offline.s.codeIndexMu.Unlock()
	for status, fx := range map[string]*fsFixture{"disabled": disabled, "offline": offline} {
		mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello() {}\n")
		fsSymbolCommit(t, fx.root)
		for _, kind := range []any{"fn", "possible_call", []any{"fn", "possible_call"}} {
			out := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", kind))
			if out.IndexStatus != status {
				t.Fatalf("%s %v: %+v", status, kind, out)
			}
			fsSymbolWantComplete(t, status, out, "")
		}
	}

	// A usage search that left a candidate unclassified, while the index
	// itself is healthy.
	textOnly := fsSymbolGoFixture(t)
	mustWrite(t, textOnly.root, "a.go", "package a\n\nfunc Hello() {}\n")
	mustWrite(t, textOnly.root, "notes.txt", "Hello\n")
	fsSymbolCommit(t, textOnly.root)

	capped := fsSymbolGoFixture(t)
	for i := range wscodeindex.UsageFileCap + 1 {
		mustWrite(t, capped.root, fmt.Sprintf("f%03d.go", i), fmt.Sprintf("package a\n\nfunc f%d() { run(Hello) }\n", i))
	}
	fsSymbolCommit(t, capped.root)
	// Exactly the cap in code files is no lower bound, whatever text follows.
	atCap := fsSymbolGoFixture(t)
	for i := range wscodeindex.UsageFileCap {
		mustWrite(t, atCap.root, fmt.Sprintf("f%03d.go", i), fmt.Sprintf("package a\n\nfunc f%d() { run(Hello) }\n", i))
	}
	mustWrite(t, atCap.root, "a.md", "Hello\n")
	mustWrite(t, atCap.root, "z.md", "Hello\n")
	fsSymbolCommit(t, atCap.root)

	early := fsSymbolGoFixture(t)
	for i := range 4 {
		mustWrite(t, early.root, fmt.Sprintf("f%d.go", i), fmt.Sprintf("package a\n\nfunc f%d() { Hello() }\n", i))
	}
	fsSymbolCommit(t, early.root)

	for label, tc := range map[string]struct {
		fx   *fsFixture
		args map[string]any
	}{
		"text only":  {textOnly, fsSymbolQ("Hello", "kind", "ref")},
		"mixed":      {textOnly, fsSymbolQ("Hello", "kind", []any{"fn", "ref"})},
		"file cap":   {capped, fsSymbolQ("Hello", "kind", "possible_call")},
		"early exit": {early, fsSymbolQ("Hello", "kind", "possible_call", "limit", 1)},
	} {
		out := fsSymbolCall(t, tc.fx, tc.args)
		if out.IndexStatus != "" {
			t.Fatalf("%s: %+v", label, out)
		}
		fsSymbolWantComplete(t, label, out, "")
	}

	// The file past the cap was never classified, so the text tier reads the
	// whole scope and shows its line, the last after every classified row and
	// the text line of every other file.
	last := fmt.Sprintf("f%03d.go", wscodeindex.UsageFileCap)
	out := fsSymbolCall(t, capped, fsSymbolQ("Hello", "kind", "possible_call", "offset", 2*wscodeindex.UsageFileCap))
	if len(out.Notes) == 0 || !strings.HasPrefix(out.Notes[0], "candidate file cap ") || fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) {
		t.Fatalf("file cap notes: %q", out.Notes)
	}
	classified := out.Counts.Confirmed + out.Counts.Candidates
	if files := fsSymbolTextFiles(out); classified != wscodeindex.UsageFileCap || !out.TextCounted ||
		*out.Counts.Text != wscodeindex.UsageFileCap+1 || len(out.Rows) != 1 || !slices.Equal(files, []string{last}) {
		t.Fatalf("file cap: %d classified, text %d in %q, want %s", classified, *out.Counts.Text, files, last)
	}
	out = fsSymbolCall(t, atCap, fsSymbolQ("Hello", "kind", "possible_call", "offset", wscodeindex.UsageFileCap))
	if slices.ContainsFunc(out.Notes, wscodeindex.LowerBoundNote) || !fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) ||
		!slices.Equal(fsSymbolTextFiles(out), []string{"a.md", "z.md"}) {
		t.Fatalf("exactly the file cap: text files %q notes %q", fsSymbolTextFiles(out), out.Notes)
	}
	fsSymbolWantComplete(t, "exactly the file cap", out, "")
}
