package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
)

// fsFixture is a server whose connection is bound to conversation "lead",
// launched under the exec cutover of harness.
type fsFixture struct {
	t    *testing.T
	s    *Server
	root string
	key  string
}

// isolateFSProviderEnv keeps native credential identity scans inside test fixtures.
// WS_CACHE_HOME is set separately to retain the caller's daemon-state fixture.
func isolateFSProviderEnv(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{
		"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "APPDATA", "LOCALAPPDATA",
		"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "GH_CONFIG_DIR",
		"KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE",
	} {
		t.Setenv(key, filepath.Join(home, key))
	}
}

func newFSFixture(t *testing.T, harness string) *fsFixture {
	t.Helper()
	isolateFSProviderEnv(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	return newFSFixtureWithEnv(t, harness, nil)
}

// newParallelFSFixture is newFSFixture for t.Parallel tests: a per-test
// WS_CACHE_HOME and WS_CONFIG_HOME (enableCatalogMode writes global scope)
// reach only the Server's connection environment, and the process HOME and
// provider credential variables stay as TestMain left them.
// The native credential deny set (wsdashboard homeDirs, provider env keys)
// still reads the process environment, so tests that plant or probe a
// credential under a fixture HOME or read os.Getenv(WS_CACHE_HOME) must use
// newFSFixture and stay sequential.
func newParallelFSFixture(t *testing.T, harness string) *fsFixture {
	t.Helper()
	return newFSFixtureWithEnv(t, harness, parallelTestEnv(t,
		"WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"),
		"WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config")))
}

func newFSFixtureWithEnv(t *testing.T, harness string, env []string) *fsFixture {
	t.Helper()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 900002, root, nil))
	s.conversation, s.execCutover = "lead", harness
	return &fsFixture{t: t, s: s, root: root, key: key}
}

func (fx *fsFixture) call(name string, args map[string]any) (string, bool) {
	fx.t.Helper()
	return callExecTool(fx.t, fx.s, fx.key, name, args)
}

func listedNames(s *Server) []string {
	var names []string
	for _, tool := range s.filteredTools() {
		names = append(names, tool["name"].(string))
	}
	return names
}

// File reads require a trusted cutover binding with the fs read policy.
func TestFSReadsRequireAnAdmittedCutoverSession(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, conversation, cutover string
		want                        bool
	}{
		{"cutover codex", "lead", "codex", true},
		{"cutover werk", "lead", "werk", true},
		{"werk outside the cutover", "lead", "", false},
		{"cutover claude", "lead", "claude", false},
		{"cutover agy", "lead", "agy", false},
		{"codex outside the cutover", "lead", "", false},
		{"no trusted binding", "", "codex", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newParallelFSFixture(t, "codex")
			mustWrite(t, fx.root, "a.txt", "hello\n")
			fx.s.conversation, fx.s.execCutover = tc.conversation, tc.cutover
			if tc.conversation == "" {
				// NewServerWithOptions drops a cutover without a binding.
				fx.s = NewServerWithOptions(ServerOptions{Root: fx.root, Version: "test", ExecCutover: "codex"})
				t.Cleanup(fx.s.Close)
				fx.key, _ = parseLoginResponse(t, callLogin(t, fx.s, 900003, fx.root, nil))
			}
			names := listedNames(fx.s)
			for _, tool := range fsReadToolNames {
				if got := slices.Contains(names, tool); got != tc.want {
					t.Fatalf("%s listed = %v, want %v", tool, got, tc.want)
				}
			}
			text, isErr := fx.call("fs.read", map[string]any{"path": "a.txt"})
			if tc.want {
				if isErr || !strings.Contains(text, "1\thello") {
					t.Fatalf("fs.read = %v %q", isErr, text)
				}
				return
			}
			if !isErr || !strings.Contains(text, errNoFSReadTools.Error()) {
				t.Fatalf("fs.read outside a cutover Codex session = %v %q", isErr, text)
			}
		})
	}
}

// Exec tools are listed only to a cutover session with hosted exec jobs,
// and only the new surface: the legacy names stay callable but unlisted.
func TestExecToolsListedOnlyUnderTheCutover(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "claude")
	fx.s.version = "dev"
	hosted := &execjob.Hosted{}
	fx.s.exec = func() *execjob.Hosted { return hosted }
	names := listedNames(fx.s)
	for _, tool := range cutoverExecTools {
		if !slices.Contains(names, tool) {
			t.Fatalf("cutover session misses %s in %v", tool, names)
		}
	}
	for _, tool := range []string{"exec.spawn", "exec.status", "exec.result", "exec.abort", "exec.raw.tail", "exec.raw.read", "exec.raw.grep", "fs.read"} {
		if slices.Contains(names, tool) {
			t.Fatalf("cutover claude session lists %s", tool)
		}
	}
	fx.s.execCutover = ""
	for _, name := range listedNames(fx.s) {
		if strings.HasPrefix(name, "exec.") || strings.HasPrefix(name, "fs.") {
			t.Fatalf("session outside the cutover lists %s", name)
		}
	}
	fx.s.execCutover, fx.s.exec = "claude", nil
	for _, name := range listedNames(fx.s) {
		if strings.HasPrefix(name, "exec.") {
			t.Fatalf("daemon without hosted exec lists %s", name)
		}
	}
	for _, name := range LeadToolNames("dev") {
		if strings.HasPrefix(name, "exec.") || strings.HasPrefix(name, "fs.") {
			t.Fatalf("runtime inventory lists %s", name)
		}
	}
}

func TestFSReadOffsetsLimitsAndRefusals(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	mustWrite(t, fx.root, "many.txt", b.String())
	text, isErr := fx.call("fs.read", map[string]any{"path": "many.txt", "offset": 10, "limit": 3})
	if isErr || text != "11\tline 11\n12\tline 12\n13\tline 13\n[more lines follow line 13; continue with offset=13]\n" {
		t.Fatalf("fs.read offset/limit = %v %q", isErr, text)
	}
	text, _ = fx.call("fs.read", map[string]any{"path": "many.txt"})
	if !strings.HasSuffix(text, "200\tline 200\n[more lines follow line 200; continue with offset=200]\n") {
		t.Fatalf("fs.read default limit: %q", text[max(0, len(text)-120):])
	}
	// The 4 KiB budget cuts before the limit on wide lines.
	mustWrite(t, fx.root, "wide.txt", strings.Repeat(strings.Repeat("x", 100)+"\n", 100))
	text, _ = fx.call("fs.read", map[string]any{"path": "wide.txt"})
	if len(text) > fsResultBudget || !strings.Contains(text, "[truncated at the 4096-byte reply budget after line") {
		t.Fatalf("fs.read budget: %d bytes, %q", len(text), text[max(0, len(text)-120):])
	}
	text, _ = fx.call("fs.read", map[string]any{"path": "many.txt", "offset": 298})
	if text != "299\tline 299\n300\tline 300\n" {
		t.Fatalf("fs.read end = %q", text)
	}
	text, _ = fx.call("fs.read", map[string]any{"path": "many.txt", "offset": 400})
	if !strings.Contains(text, "no lines after offset 400; the file has 300 lines") {
		t.Fatalf("fs.read past the end = %q", text)
	}
	mustWrite(t, fx.root, "long.txt", strings.Repeat("é", 400)+"\n")
	text, _ = fx.call("fs.read", map[string]any{"path": "long.txt"})
	if !strings.Contains(text, "[line cut at 512 of 800 bytes]") {
		t.Fatalf("fs.read long line = %q", text)
	}
	if err := os.WriteFile(filepath.Join(fx.root, "bin.dat"), []byte("ab\x00cd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, isErr := fx.call("fs.read", map[string]any{"path": "bin.dat"}); !isErr || !strings.Contains(text, "binary file") {
		t.Fatalf("fs.read binary = %v %q", isErr, text)
	}
	if text, isErr := fx.call("fs.read", map[string]any{"path": "."}); !isErr || !strings.Contains(text, "is a directory; use fs.list") {
		t.Fatalf("fs.read directory = %v %q", isErr, text)
	}
	// Codex's read-only sandbox reads the whole filesystem: so does fs.read.
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("far away\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, isErr := fx.call("fs.read", map[string]any{"path": outside}); isErr || text != "1\tfar away\n" {
		t.Fatalf("fs.read absolute = %v %q", isErr, text)
	}
	if fsReadMaxLines != 2000 || fsReadScanBytes != 64<<20 {
		t.Fatalf("fs.read caps changed: %d lines, %d bytes", fsReadMaxLines, fsReadScanBytes)
	}
}

func TestFSGrepLineNumbersGlobAndBinarySkip(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "src/a.go", "package a\n// needle one\nfunc A() {}\n")
	mustWrite(t, fx.root, "src/b.md", "needle in markdown\n")
	mustWrite(t, fx.root, "src/deep/c.go", "x\ny\nneedle two\n")
	if err := os.WriteFile(filepath.Join(fx.root, "src", "blob.go"), []byte("needle\x00binary\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	text, isErr := fx.call("fs.grep", map[string]any{"pattern": "needle", "path": "src", "glob": "*.go"})
	if isErr {
		t.Fatalf("fs.grep = %q", text)
	}
	want := "src/a.go:2:// needle one\nsrc/deep/c.go:3:needle two\n[1 binary files skipped]\n"
	if text != want {
		t.Fatalf("fs.grep = %q, want %q", text, want)
	}
	text, _ = fx.call("fs.grep", map[string]any{"pattern": "^needle", "path": "src/b.md"})
	if text != "src/b.md:1:needle in markdown\n" {
		t.Fatalf("fs.grep one file = %q", text)
	}
	if text, isErr := fx.call("fs.grep", map[string]any{"pattern": "needle", "path": "src/blob.go"}); !isErr || !strings.Contains(text, "binary file") {
		t.Fatalf("fs.grep binary file = %v %q", isErr, text)
	}
	text, _ = fx.call("fs.grep", map[string]any{"pattern": "absent", "path": "."})
	if text != "no matches.\n[1 binary files skipped]\n" {
		t.Fatalf("fs.grep no match = %q", text)
	}
	if text, isErr := fx.call("fs.grep", map[string]any{"pattern": "(", "path": "."}); !isErr || !strings.Contains(text, "bad pattern") {
		t.Fatalf("fs.grep bad pattern = %v %q", isErr, text)
	}
	// .git is never searched.
	text, _ = fx.call("fs.grep", map[string]any{"pattern": "repositoryformatversion", "path": ".", "glob": "config"})
	if text != "no matches.\n" {
		t.Fatalf("fs.grep searched .git: %q", text)
	}
}

func TestFSGrepCapsMatchesAndBudget(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	var b strings.Builder
	for i := 0; i < 150; i++ {
		b.WriteString("m\n")
	}
	mustWrite(t, fx.root, "m.txt", b.String())
	text, _ := fx.call("fs.grep", map[string]any{"pattern": "m", "path": "m.txt"})
	if strings.Count(text, "\n") != fsGrepMaxMatches+1 || !strings.Contains(text, "[truncated: stopped at 100 matches]") {
		t.Fatalf("fs.grep match cap: %q", text[max(0, len(text)-80):])
	}
	b.Reset()
	for i := 0; i < 90; i++ {
		b.WriteString(strings.Repeat("w", 100) + "\n")
	}
	mustWrite(t, fx.root, "w.txt", b.String())
	text, _ = fx.call("fs.grep", map[string]any{"pattern": "w", "path": "w.txt"})
	if len(text) > fsResultBudget || !strings.Contains(text, "-byte reply budget after") {
		t.Fatalf("fs.grep budget: %d bytes, %q", len(text), text[max(0, len(text)-80):])
	}
	if fsGrepMaxFiles != 10000 || fsGrepScanBytes != 256<<20 || fsGrepFileBytes != 8<<20 {
		t.Fatalf("fs.grep scan caps changed")
	}
}

func TestFSListGlobDirsAndEntryCap(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "docs/b.md", "x")
	mustWrite(t, fx.root, "docs/a.md", "x")
	mustWrite(t, fx.root, "docs/c.txt", "x")
	mustWrite(t, fx.root, "docs/sub/d.md", "x")
	text, isErr := fx.call("fs.list", map[string]any{"path": "docs"})
	if isErr || text != "a.md\nb.md\nc.txt\nsub/\n" {
		t.Fatalf("fs.list = %v %q", isErr, text)
	}
	text, _ = fx.call("fs.list", map[string]any{"path": "docs", "glob": "*.md"})
	if text != "a.md\nb.md\n" {
		t.Fatalf("fs.list glob = %q", text)
	}
	if text, isErr := fx.call("fs.list", map[string]any{"path": "docs/a.md"}); !isErr || !strings.Contains(text, "not a directory") {
		t.Fatalf("fs.list file = %v %q", isErr, text)
	}
	dir := filepath.Join(fx.root, "many")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	text, _ = fx.call("fs.list", map[string]any{"path": "many"})
	if strings.Count(text, "\n") != fsListMaxEntries+1 || !strings.Contains(text, "[truncated: showing 500 of 600 entries; narrow with glob]") {
		t.Fatalf("fs.list entry cap: %d lines, tail %q", strings.Count(text, "\n"), text[max(0, len(text)-80):])
	}
	if len(text) > fsResultBudget {
		t.Fatalf("fs.list over budget: %d", len(text))
	}
	if fsListScanEntries != 10000 {
		t.Fatalf("fs.list scan cap changed")
	}
}

// setCap lowers a scan cap for one test.
func setCap[T int | int64](t *testing.T, cap *T, v T) {
	t.Helper()
	old := *cap
	*cap = v
	t.Cleanup(func() { *cap = old })
}

// Every scan cap stops the work behind a reply and says so: fs.read's
// bytes read, fs.grep's entries visited, files opened, bytes read and
// largest file searched, and fs.list's entries read.
func TestFSScanCapsStopTheWork(t *testing.T) {
	fx := newFSFixture(t, "codex")
	var b strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	mustWrite(t, fx.root, "many.txt", b.String())
	setCap(t, &fsReadScanBytes, 64)
	text, _ := fx.call("fs.read", map[string]any{"path": "many.txt", "offset": 40})
	if text != "[stopped after reading 64 bytes of the file; lines beyond it are not reachable with fs.read]\n" {
		t.Fatalf("fs.read scan cap = %q", text)
	}

	mustWrite(t, fx.root, "g/a.txt", "hit a\n")
	mustWrite(t, fx.root, "g/b.txt", "hit b\n")
	mustWrite(t, fx.root, "g/c.txt", "hit c\n")
	t.Run("files", func(t *testing.T) {
		setCap(t, &fsGrepMaxFiles, 2)
		text, _ := fx.call("fs.grep", map[string]any{"pattern": "hit", "path": "g"})
		// The repository info/exclude read consumes one file of the budget.
		if !strings.HasPrefix(text, "g/a.txt:1:hit a\n") || !strings.Contains(text, "partial search: stopped after 2 files; stopped at b.txt") {
			t.Fatalf("fs.grep file cap = %q", text)
		}
	})
	t.Run("bytes", func(t *testing.T) {
		setCap(t, &fsGrepScanBytes, 10)
		text, _ := fx.call("fs.grep", map[string]any{"pattern": "hit", "path": "g"})
		// The tiny byte budget stops while reading repository ignore rules.
		if !strings.HasPrefix(text, "no matches before the scan stopped.\n") || !strings.Contains(text, "partial search: stopped after reading 10 bytes; stopped at ../.git/info/exclude") {
			t.Fatalf("fs.grep byte cap = %q", text)
		}
	})
	t.Run("bytes read", func(t *testing.T) {
		// The budget counts bytes read: a file larger than what is left is
		// searched up to it, and its cut last line is not.
		mustWrite(t, fx.root, "big/m.txt", "hit a\nhit b\nhit c\n")
		setCap(t, &fsGrepScanBytes, 10)
		text, _ := fx.call("fs.grep", map[string]any{"pattern": "hit", "path": "big/m.txt"})
		if !strings.HasPrefix(text, "big/m.txt:1:hit a\n") || !strings.Contains(text, "partial search: stopped after reading 10 bytes; stopped at .") {
			t.Fatalf("fs.grep bytes read = %q", text)
		}
	})
	t.Run("binary read-ahead", func(t *testing.T) {
		// A binary file's sniff reads a whole buffer ahead; the budget is
		// charged what was read, not the sniffed head.
		for i := range 6 {
			mustWrite(t, fx.root, fmt.Sprintf("bin/%d.dat", i), "\x00"+strings.Repeat("b", 100<<10))
		}
		mustWrite(t, fx.root, "bin/z.txt", "hit\n")
		setCap(t, &fsGrepScanBytes, 3*(64<<10))
		text, _ := fx.call("fs.grep", map[string]any{"pattern": "hit", "path": "bin"})
		if strings.Contains(text, "z.txt:1:hit") || !strings.Contains(text, "stopped after reading") {
			t.Fatalf("fs.grep over binary files = %q", text)
		}
	})
	t.Run("file size", func(t *testing.T) {
		setCap(t, &fsGrepFileBytes, 4)
		text, _ := fx.call("fs.grep", map[string]any{"pattern": "hit", "path": "g"})
		if text != "no matches.\n[3 files over 4 bytes skipped]\n" {
			t.Fatalf("fs.grep file size cap = %q", text)
		}
	})
	t.Run("entries", func(t *testing.T) {
		// A glob nothing passes still spends a visit on every entry.
		// Isolate traversal from repository ignore-input accounting.
		setCap(t, &fsGrepScanEntries, 2)
		text, _ := fx.call("fs.grep", map[string]any{"pattern": "hit", "path": "g", "glob": "*.none", "respect_gitignore": false})
		if !strings.Contains(text, "no matches before the scan stopped.") || !strings.Contains(text, "partial search: stopped after visiting 2 directory entries; stopped at c.txt") {
			t.Fatalf("fs.grep entry cap = %q", text)
		}
	})
	t.Run("list entries", func(t *testing.T) {
		setCap(t, &fsListScanEntries, 2)
		text, _ := fx.call("fs.list", map[string]any{"path": "g"})
		if strings.Count(text, ".txt\n") != 2 || !strings.HasSuffix(text, "[read only the first 2 directory entries]\n") {
			t.Fatalf("fs.list scan cap = %q", text)
		}
	})
	if fsGrepScanEntries != 100000 {
		t.Fatal("fs.grep entry cap changed")
	}
}

func TestFSBraceBasenameGlobs(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	for _, name := range []string{"a.go", "b.go", "c.txt"} {
		mustWrite(t, fx.root, name, "needle\n")
	}
	for _, tool := range []string{"fs.grep", "fs.list"} {
		for _, advanced := range []bool{false, true} {
			args := map[string]any{"path": ".", "glob": "{a.go,b.go}"}
			if tool == "fs.grep" {
				args["pattern"] = "needle"
				if advanced {
					args["mode"] = "files"
				}
			} else if advanced {
				args["format"] = "json"
			}
			text, failed := fx.call(tool, args)
			if failed || !strings.Contains(text, "a.go") || !strings.Contains(text, "b.go") || strings.Contains(text, "c.txt") {
				t.Fatalf("%s: %v %s", tool, failed, text)
			}
			for _, glob := range []string{"{one}", "{a,{b,c}}", "{a,b", "["} {
				args["glob"] = glob
				text, failed = fx.call(tool, args)
				if !failed || !strings.Contains(text, "bad glob") {
					t.Fatalf("%s %s: %v %s", tool, glob, failed, text)
				}
			}
		}
	}
}

func TestFSReadCutRemedy(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	for _, size := range []int{512, 513} {
		mustWrite(t, fx.root, "line.txt", strings.Repeat("x", size)+"\n")
		text, failed := fx.call("fs.read", map[string]any{"path": "line.txt"})
		if failed || strings.Contains(text, `format: "json"`) != (size > 512) {
			t.Fatalf("size %d: %v %s", size, failed, text)
		}
	}
}

func TestFSBasenameClassCompatibility(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	for _, name := range []string{"a.go", "b.go", "!.go"} {
		mustWrite(t, fx.root, name, "needle\n")
	}
	for _, tool := range []string{"fs.grep", "fs.list"} {
		for _, advanced := range []bool{false, true} {
			for _, glob := range []string{"[!a].go", "[^a].go"} {
				args := map[string]any{"path": ".", "glob": glob}
				if tool == "fs.grep" {
					args["pattern"] = "needle"
					if advanced {
						args["mode"] = "files"
					}
				} else if advanced {
					args["format"] = "json"
				}
				text, failed := fx.call(tool, args)
				if failed || !strings.Contains(text, "!.go") || strings.Contains(text, "a.go") != (glob == "[!a].go") || strings.Contains(text, "b.go") != (glob == "[^a].go") {
					t.Fatalf("%s %s: %v %s", tool, glob, failed, text)
				}
			}
		}
	}
}

func TestFSReadCutRemedyReplyBudget(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	// This reaches 4099 reply bytes without reserving the remedy alongside
	// the truncation note: eight displayed lines alone occupy 3936 bytes.
	var content strings.Builder
	content.WriteString(strings.Repeat(string(rune(10)), 10000))
	for _, size := range []int{513, 500, 500, 500, 500, 500, 500, 334, 512} {
		content.WriteString(strings.Repeat("x", size))
		content.WriteByte(10)
	}
	mustWrite(t, fx.root, "budget.txt", content.String())
	text, failed := fx.call("fs.read", map[string]any{"path": "budget.txt", "offset": 10000})
	if failed || len(text) > fsResultBudget || !strings.Contains(text, `format: "json"`) || !strings.Contains(text, "continue with offset=") {
		t.Fatalf("reply bytes %d: %v %s", len(text), failed, text)
	}
}

func TestFSBasenameEscapedClasses(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	names := []string{"server_fs.go", " space.go", "].go"}
	for _, name := range names {
		mustWrite(t, fx.root, name, "needle\n")
	}
	globs := []string{"[\\s]*.go", "{[\\s]*.go,missing}"}
	if filepath.Separator != '\\' {
		globs = append(globs, "[\\]].go")
	}
	for _, glob := range globs {
		matcher, err := fsBasenamePattern(glob)
		if err != nil {
			t.Fatalf("%q preflight: %v", glob, err)
		}
		want := "server_fs.go"
		if glob == "[\\]].go" {
			want = "].go"
		}
		for _, name := range names {
			if got := matcher.MatchString(name); got != (name == want) {
				t.Fatalf("%q matching %q: %v", glob, name, got)
			}
		}
		for _, tool := range []string{"fs.list", "fs.grep"} {
			for _, advanced := range []bool{false, true} {
				args := map[string]any{"path": ".", "glob": glob}
				if tool == "fs.grep" {
					args["pattern"] = "needle"
					if advanced {
						args["mode"] = "files"
					}
				} else if advanced {
					args["format"] = "json"
				}
				text, failed := fx.call(tool, args)
				if failed || !strings.Contains(text, want) || strings.Contains(text, " space.go") {
					t.Fatalf("%s %q: %v %s", tool, glob, failed, text)
				}
			}
		}
	}
}

func TestFSBasenameClauses(t *testing.T) {
	t.Parallel()
	names := []string{"a.go", "b.go", "main_test.go", "app.ts", "README.md", "notes.txt", "!.go", "a,b.go", "my file.txt"}
	cases := []struct{ glob, want string }{
		{"", "a.go b.go main_test.go app.ts README.md notes.txt !.go a,b.go my file.txt"},
		{"!*_test.go", "a.go b.go app.ts README.md notes.txt !.go a,b.go my file.txt"},
		{"*.go,!*_test.go", "a.go b.go !.go a,b.go"},
		{"!*_test.go,*.go", "a.go b.go !.go a,b.go"},
		{"*.go, !*_test.go", "a.go b.go !.go a,b.go"},
		{"*.go,*.ts", "a.go b.go main_test.go app.ts !.go a,b.go"},
		{"{a.go,b.go},!b.go", "a.go"},
		{"!*.md,!*.txt", "a.go b.go main_test.go app.ts !.go a,b.go"},
		{`\!.go`, "!.go"}, {`a\,b.go`, "a,b.go"}, {"[,a].go", "a.go"}, {"my file.txt", "my file.txt"},
	}
	fx := newParallelFSFixture(t, "codex")
	for _, name := range names {
		mustWrite(t, fx.root, name, "needle\n")
	}
	for _, tc := range cases {
		t.Run(tc.glob, func(t *testing.T) {
			matcher, err := compileFSBasenameMatcher(tc.glob)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range names {
				want := strings.Contains(" "+tc.want+" ", " "+name+" ")
				if got := matcher.MatchString(name); got != want {
					t.Fatalf("%q matching %q = %v, want %v", tc.glob, name, got, want)
				}
			}
			for _, tool := range []string{"fs.grep", "fs.list"} {
				for _, advanced := range []bool{false, true} {
					args := map[string]any{"path": ".", "glob": tc.glob}
					if tool == "fs.grep" {
						args["pattern"] = "needle"
						if advanced {
							args["mode"] = "files"
							args["format"] = "json"
						}
					} else if advanced {
						args["format"] = "json"
					}
					text, failed := fx.call(tool, args)
					if failed {
						t.Fatalf("%s: %s", tool, text)
					}
					for _, name := range names {
						want := strings.Contains(" "+tc.want+" ", " "+name+" ")
						needle := "\n" + name + "\n"
						if advanced {
							needle = `"` + name + `"`
						} else if tool == "fs.grep" {
							needle = "\n" + name + ":1:"
						}
						if got := strings.Contains("\n"+text, needle); got != want {
							t.Fatalf("%s advanced=%v glob=%q name=%q want=%v: %s", tool, advanced, tc.glob, name, want, text)
						}
					}
				}
			}
		})
	}
	for _, glob := range []string{"!", "! ", ",*.go", "*.go,", "*.go,,*.ts", "*.go,   ,*.md", "*.go,   ", "   ,*.go", "*.go, ,*.md", "*.go,[bad", "{one}", "{a,{b,c}}", "{a,b", "["} {
		if _, err := compileFSBasenameMatcher(glob); err == nil || !strings.Contains(err.Error(), "bad glob") {
			t.Fatalf("%q: %v", glob, err)
		}
		for _, tool := range []string{"fs.grep", "fs.list"} {
			args := map[string]any{"path": ".", "glob": glob}
			if tool == "fs.grep" {
				args["pattern"] = "needle"
			}
			text, failed := fx.call(tool, args)
			if !failed || !strings.Contains(text, "bad glob") {
				t.Fatalf("%s %q: %v %s", tool, glob, failed, text)
			}
		}
	}
}

func TestFSBasenameClauseSpaces(t *testing.T) {
	t.Parallel()
	names := []string{" space.go", "space.go", "main.go", "main_test.go", "other.tmp"}
	cases := []struct {
		glob string
		want []string
	}{
		{" space.go", []string{" space.go"}},
		{" space.go, !*.tmp", []string{" space.go"}},
		{"*.go, !*_test.go", []string{" space.go", "main.go", "space.go"}},
		{"*.go , !*_test.go", []string{" space.go", "main.go", "space.go"}},
	}
	if filepath.Separator != 92 {
		names = append(names, "name ", "name", "last ")
		cases = append(cases,
			struct {
				glob string
				want []string
			}{`name\ `, []string{"name "}},
			struct {
				glob string
				want []string
			}{`name\ , !*.tmp`, []string{"name "}},
			struct {
				glob string
				want []string
			}{`name\  , !*.tmp`, []string{"name "}},
			struct {
				glob string
				want []string
			}{"name ", []string{"name "}},
			struct {
				glob string
				want []string
			}{"missing, last ", []string{"last "}},
		)
	}
	fx := newParallelFSFixture(t, "codex")
	for _, name := range names {
		mustWrite(t, fx.root, name, "needle\n")
	}
	for _, tc := range cases {
		t.Run(tc.glob, func(t *testing.T) {
			matcher, err := compileFSBasenameMatcher(tc.glob)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range names {
				if got, want := matcher.MatchString(name), slices.Contains(tc.want, name); got != want {
					t.Fatalf("match %q = %v, want %v", name, got, want)
				}
			}
			for _, tool := range []string{"fs.list", "fs.grep"} {
				for _, format := range []string{"text", "json"} {
					args := map[string]any{"path": ".", "glob": tc.glob}
					if tool == "fs.grep" {
						args["pattern"] = "needle"
					}
					if format == "json" {
						args["format"] = format
						if tool == "fs.grep" {
							args["mode"] = "files"
						}
					}
					text, failed := fx.call(tool, args)
					if failed {
						t.Fatalf("%s %s: %s", tool, format, text)
					}
					if format == "text" {
						var want strings.Builder
						for _, name := range tc.want {
							want.WriteString(name)
							if tool == "fs.grep" {
								want.WriteString(":1:needle")
							}
							want.WriteByte(10)
						}
						if text != want.String() {
							t.Fatalf("%s: got %q, want %q", tool, text, want.String())
						}
					} else {
						var result struct {
							Entries []struct{ Name string }
							Files   []struct{ Path string }
						}
						if err := json.Unmarshal([]byte(text), &result); err != nil {
							t.Fatal(err)
						}
						got := []string{}
						for _, entry := range result.Entries {
							got = append(got, entry.Name)
						}
						for _, file := range result.Files {
							got = append(got, file.Path)
						}
						if !slices.Equal(got, tc.want) {
							t.Fatalf("%s: got %q, want %q", tool, got, tc.want)
						}
					}
				}
			}
		})
	}
}

func TestFSBasenameLiteralSpaces(t *testing.T) {
	t.Parallel()

	for _, glob := range []string{" ", "   "} {
		matcher, err := compileFSBasenameMatcher(glob)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{" ", "   ", "main.go"} {
			if got := matcher.MatchString(name); got != (name == glob) {
				t.Fatalf("glob %q matching %q = %v", glob, name, got)
			}
		}
	}
	// A negation with no non-space pattern remains invalid; literal excluded
	// spaces can be expressed with escapes rather than an ambiguous bare !.
	for _, glob := range []string{"!", "! ", "!   ", "*.go,   ", "   ,*.go", "*.go, ,*.md"} {
		if _, err := compileFSBasenameMatcher(glob); err == nil || !strings.Contains(err.Error(), "bad glob") {
			t.Fatalf("glob %q: %v", glob, err)
		}
	}
}

func TestFSBasenameLiteralSpacesPOSIX(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot create a filename consisting of spaces")
	}
	fx := newParallelFSFixture(t, "codex")
	for _, name := range []string{" ", "   ", "main.go"} {
		mustWrite(t, fx.root, name, "needle\n")
	}
	for _, glob := range []string{" ", "   "} {
		for _, tool := range []string{"fs.list", "fs.grep"} {
			for _, format := range []string{"text", "json"} {
				t.Run(fmt.Sprintf("%q/%s/%s", glob, tool, format), func(t *testing.T) {
					args := map[string]any{"path": ".", "glob": glob}
					if tool == "fs.grep" {
						args["pattern"] = "needle"
					}
					if format == "json" {
						args["format"] = format
						if tool == "fs.grep" {
							args["mode"] = "files"
						}
					}
					text, failed := fx.call(tool, args)
					if failed {
						t.Fatalf("%s", text)
					}
					if format == "text" {
						want := glob + "\n"
						if tool == "fs.grep" {
							want = glob + ":1:needle\n"
						}
						if text != want {
							t.Fatalf("got %q, want %q", text, want)
						}
					} else {
						var result struct {
							Entries []struct{ Name string }
							Files   []struct{ Path string }
						}
						if err := json.Unmarshal([]byte(text), &result); err != nil {
							t.Fatal(err)
						}
						got := []string{}
						for _, entry := range result.Entries {
							got = append(got, entry.Name)
						}
						for _, file := range result.Files {
							got = append(got, file.Path)
						}
						if !slices.Equal(got, []string{glob}) {
							t.Fatalf("got %q, want %q", got, []string{glob})
						}
					}
				})
			}
		}
	}
}
