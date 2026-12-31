package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func doSpillScratchBinding(t *testing.T) wsfs.ScratchBinding {
	t.Helper()
	scratch := wsfs.ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: "sharedspillwriter", ReplyID: "own"}
	wsstate.ForgetScratchOccupancy(scratch.RootReplyID)
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy(scratch.RootReplyID) })
	return scratch
}

func TestDoSpillScratchWriterPublishesAndCountsOnce(t *testing.T) {
	scratch := doSpillScratchBinding(t)
	var total int64
	for _, subdir := range []string{doSpillDirName, "prepare"} {
		content := []byte("# payload\nverbatim\x00bytes\n")
		path, err := writeScratchSpill(scratch, subdir, "payload.md", content)
		if err != nil {
			t.Fatal(err)
		}
		if path != filepath.Join(scratch.SessionDir(), subdir, "payload.md") {
			t.Fatalf("unexpected path %q", path)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, content) {
			t.Fatalf("payload = %q, %v", got, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("file mode = %v", info.Mode())
		}
		for dir := filepath.Dir(path); dir != scratch.CacheRoot; dir = filepath.Dir(dir) {
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
				t.Fatalf("directory mode = %v", info.Mode())
			}
		}
		total += int64(len(content))
		if n, ok := wsstate.ScratchOccupancy(scratch.RootReplyID); !ok || n != total {
			t.Fatalf("occupancy = %d, %v; want %d", n, ok, total)
		}
		// A failed second publication must preserve bytes and accounting and
		// remove the unpublished temporary file.
		if path, err := writeScratchSpill(scratch, subdir, "payload.md", []byte("replacement")); err == nil || path != "" {
			t.Fatalf("collision = %q, %v", path, err)
		}
		got, err = os.ReadFile(filepath.Join(scratch.SessionDir(), subdir, "payload.md"))
		if err != nil || !bytes.Equal(got, content) {
			t.Fatalf("collision changed payload = %q, %v", got, err)
		}
		if n, _ := wsstate.ScratchOccupancy(scratch.RootReplyID); n != total {
			t.Fatalf("collision changed occupancy = %d; want %d", n, total)
		}
		entries, err := os.ReadDir(filepath.Join(scratch.SessionDir(), subdir))
		if err != nil || len(entries) != 1 || entries[0].Name() != "payload.md" {
			t.Fatalf("publication artifacts = %v, %v", entries, err)
		}
	}
}

func TestDoSpillScratchWriterRejectsInvalidPaths(t *testing.T) {
	for _, value := range []string{"", ".", "..", "../escape", "nested/file", "/absolute", `nested\file`, `C:\escape`, "file:stream", "nul\x00"} {
		for _, field := range []string{"subdir", "name"} {
			t.Run(field+"/"+fmt.Sprintf("%q", value), func(t *testing.T) {
				scratch := doSpillScratchBinding(t)
				subdir, name := "prepare", "payload.md"
				if field == "subdir" {
					subdir = value
				} else {
					name = value
				}
				if path, err := writeScratchSpill(scratch, subdir, name, []byte("payload")); err == nil || path != "" {
					t.Fatalf("invalid path accepted = %q, %v", path, err)
				}
				entries, err := os.ReadDir(scratch.CacheRoot)
				if err != nil || len(entries) != 0 {
					t.Fatalf("invalid path created artifacts = %v, %v", entries, err)
				}
				if n, ok := wsstate.ScratchOccupancy(scratch.RootReplyID); ok || n != 0 {
					t.Fatalf("invalid path changed occupancy = %d, %v", n, ok)
				}
			})
		}
	}
	for _, field := range []string{"cache", "root", "reply"} {
		t.Run("binding/"+field, func(t *testing.T) {
			scratch := doSpillScratchBinding(t)
			switch field {
			case "cache":
				scratch.CacheRoot = "relative"
			case "root":
				scratch.RootReplyID = "../escape"
			case "reply":
				scratch.ReplyID = ""
			}
			if path, err := writeScratchSpill(scratch, "prepare", "payload.md", nil); err == nil || path != "" {
				t.Fatalf("invalid binding accepted = %q, %v", path, err)
			}
		})
	}
}

func TestDoSpillScratchWriterRejectsOccupiedLeaf(t *testing.T) {
	for _, kind := range []string{"directory", "link", "dangling-link"} {
		t.Run(kind, func(t *testing.T) {
			scratch := doSpillScratchBinding(t)
			dir := filepath.Join(scratch.SessionDir(), "prepare")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(dir, "payload.md")
			if kind == "directory" {
				if err := os.Mkdir(target, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				outside := filepath.Join(scratch.CacheRoot, "outside")
				if kind == "link" {
					if err := os.WriteFile(outside, []byte("untouched"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(outside, target); err != nil {
					t.Skip("symlink unavailable:", err)
				}
			}
			before, err := os.Lstat(target)
			if err != nil {
				t.Fatal(err)
			}
			if path, err := writeScratchSpill(scratch, "prepare", "payload.md", []byte("payload")); err == nil || path != "" {
				t.Fatalf("occupied leaf accepted = %q, %v", path, err)
			}
			after, err := os.Lstat(target)
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("occupied leaf replaced: %v", err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("collision leaked temporary file: %v, %v", entries, err)
			}
			if n, ok := wsstate.ScratchOccupancy(scratch.RootReplyID); ok || n != 0 {
				t.Fatalf("collision changed occupancy = %d, %v", n, ok)
			}
		})
	}
}

func TestDoSpillScratchWriterRejectsBoundaryComponents(t *testing.T) {
	for _, depth := range []int{0, 1, 2} {
		for _, kind := range []string{"file", "link"} {
			t.Run(fmt.Sprintf("%d/%s", depth, kind), func(t *testing.T) {
				scratch := doSpillScratchBinding(t)
				components := []string{wsstate.ScratchRootDir(scratch.CacheRoot), scratch.SessionDir(), filepath.Join(scratch.SessionDir(), "prepare")}
				boundary := components[depth]
				if err := os.MkdirAll(filepath.Dir(boundary), 0o700); err != nil {
					t.Fatal(err)
				}
				outside := wstestutil.CanonicalTempDir(t)
				if kind == "file" {
					if err := os.WriteFile(boundary, []byte("blocked"), 0o600); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Symlink(outside, boundary); err != nil {
					t.Skip("symlink unavailable:", err)
				}
				if path, err := writeScratchSpill(scratch, "prepare", "payload.md", []byte("payload")); err == nil || path != "" {
					t.Fatalf("unsafe boundary accepted = %q, %v", path, err)
				}
				if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
					t.Fatalf("write escaped boundary: %v, %v", entries, err)
				}
				if n, ok := wsstate.ScratchOccupancy(scratch.RootReplyID); ok || n != 0 {
					t.Fatalf("boundary failure changed occupancy = %d, %v", n, ok)
				}
			})
		}
	}
}

var doSpillNudge = regexp.MustCompile(`^return value \((\d+) bytes, (\d+) lines\) written to (\S+); filter or slice in JS before returning, delegate the path to a subagent, or inspect selectively with fs\.grep/paged fs\.read \(avoid full-reading large raw dumps\)$`)

// doSpillServer binds a scratchpad under the server's own cache root, so reads
// of spilled files pass through the production fs cache guard.
func doSpillServer(t *testing.T, rootReplyID string) (*Server, string, string) {
	t.Helper()
	s, key := newParallelDoTestServer(t)
	// A hosted connection, like doFileServer, also admits direct fs.* reads.
	s.conversation, s.execCutover = "bound", wsagent.BackendWerk
	cache, err := wsstate.CacheRoot(s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if cache, err = filepath.EvalSymlinks(cache); err != nil {
		t.Fatal(err)
	}
	scratch := wsfs.ScratchBinding{CacheRoot: cache, RootReplyID: rootReplyID, ReplyID: "own"}
	s.fileWrites = &FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite, Scratch: scratch}
	wsstate.ForgetScratchOccupancy(rootReplyID)
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy(rootReplyID) })
	return s, key, filepath.Join(scratch.SessionDir(), doSpillDirName)
}

func TestDoSpillLargeReturnToScratch(t *testing.T) {
	t.Parallel()
	s, key, dir := doSpillServer(t, "spilltest")
	const code = `const parts = []; for (let i = 0; i < 2000; i++) parts.push("row " + i + " " + "z".repeat(40)); return parts.join("\n");`
	var want strings.Builder
	for i := range 2000 {
		if i > 0 {
			want.WriteByte('\n')
		}
		fmt.Fprintf(&want, "row %d %s", i, strings.Repeat("z", 40))
	}
	paths := map[string]bool{}
	for range 2 {
		resp := runDo(t, s, key, code)
		text := doResponseText(resp)
		m := doSpillNudge.FindStringSubmatch(text)
		if responseIsError(resp) || m == nil {
			t.Fatalf("response = %.300q", text)
		}
		path := m[3]
		if !filepath.IsAbs(path) || filepath.Dir(path) != dir || !strings.HasSuffix(path, ".txt") {
			t.Fatalf("path %s not under %s", path, dir)
		}
		if !regexp.MustCompile(`^do-\d{8}T\d{6}-\d+-[0-9a-f]{8}\.txt$`).MatchString(filepath.Base(path)) {
			t.Fatalf("call-id shape: %s", filepath.Base(path))
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want.String() {
			t.Fatalf("file content mismatch: %d bytes, %v", len(data), err)
		}
		if m[1] != fmt.Sprint(len(data)) || m[2] != "2000" {
			t.Fatalf("nudge counts %s/%s for %d bytes", m[1], m[2], len(data))
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat = %v", err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v", info.Mode().Perm())
		}
		paths[path] = true
	}
	if len(paths) != 2 {
		t.Fatalf("two calls share a spill path: %v", paths)
	}
	if n, ok := wsstate.ScratchOccupancy("spilltest"); !ok || n < int64(2*len(want.String())) {
		t.Fatalf("occupancy = %d, %v", n, ok)
	}
	var path string
	for p := range paths {
		path = p
	}
	direct := s.callTool(context.Background(), doRequest(json.RawMessage("7"), "fs.read",
		map[string]any{"session_key": key, "path": path, "offset": 1999, "limit": 1}, nil))
	if text := doResponseText(direct); responseIsError(direct) || !strings.Contains(text, "row 1999 zzz") {
		t.Fatalf("direct fs.read = %.300q", text)
	}
	inner := runDo(t, s, key, fmt.Sprintf(`const r = ws.fs.read({path: %q, format: "json"});
const g = ws.fs.grep({path: %q, pattern: "^row 1234 ", format: "json"});
return {len: r.content.length, lines: r.total_lines, hit: g.matches.map(m => m.line)};`, path, path))
	if text := doResponseText(inner); responseIsError(inner) || text != `{"hit":[1235],"len":`+fmt.Sprint(want.Len())+`,"lines":2000}` {
		t.Fatalf("inner fs.read/fs.grep = %.300q", text)
	}
}

func TestDoSpillObjectAndTraceOnlyWhenRequested(t *testing.T) {
	t.Parallel()
	s, key, dir := doSpillServer(t, "spillobject")
	resp := s.callTool(context.Background(), doRequest(json.RawMessage("3"), "do", map[string]any{"session_key": key, "trace": true,
		"code": `ws.git.status(); const rows = []; for (let i = 0; i < 1500; i++) rows.push({i, v: "x".repeat(20)}); return rows;`}, nil))
	text := doResponseText(resp)
	nudge, footer, ok := strings.Cut(text, "\n\n--- trace (1 calls, ")
	m := doSpillNudge.FindStringSubmatch(nudge)
	if responseIsError(resp) || !ok || m == nil || !strings.Contains(footer, "git.status ok") || filepath.Dir(m[3]) != dir || !strings.HasSuffix(m[3], ".json") {
		t.Fatalf("response = %.400q", text)
	}
	data, err := os.ReadFile(m[3])
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(data, &rows); err != nil || len(rows) != 1500 || rows[1499]["v"] != strings.Repeat("x", 20) {
		t.Fatalf("spilled JSON: %d rows, %v", len(rows), err)
	}
	if !bytes.HasPrefix(data, []byte("[\n  {\n    \"i\": 0,")) {
		t.Fatalf("not pretty JSON: %.60q", data)
	}
	// Small returns stay inline and write nothing more.
	before, _ := os.ReadDir(dir)
	if text := doResponseText(runDo(t, s, key, `return "x".repeat(16000);`)); !strings.HasPrefix(text, `"xxx`) || strings.Contains(text, "written to") {
		t.Fatalf("inline small return = %.100q", text)
	}
	if after, _ := os.ReadDir(dir); len(after) != len(before) {
		t.Fatalf("small return wrote a file: %d -> %d", len(before), len(after))
	}
}

func TestDoSpillUnhostedFallsBackWithHint(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	cache, err := wsstate.CacheRoot(s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	resp := runDo(t, s, key, `return "y".repeat(100000);`)
	text := doResponseText(resp)
	if responseIsError(resp) || len(text) > 49152 || !strings.HasSuffix(text, "; filter or slice the value in JS before returning]") || strings.Contains(text, "written to") {
		t.Fatalf("fallback len=%d tail=%q", len(text), text[max(0, len(text)-120):])
	}
	scratchRoot := wsstate.ScratchRootDir(cache)
	if _, err := os.Lstat(scratchRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unhosted run created scratch root: %v", err)
	}
	// No temp or spill file anywhere under the worktree either.
	_ = filepath.WalkDir(s.root, func(path string, d os.DirEntry, err error) error {
		if err == nil && (d.Name() == doSpillDirName || strings.HasPrefix(d.Name(), ".do-out-")) {
			t.Errorf("unexpected spill artifact %s", path)
		}
		return nil
	})
}

func TestDoSpillRefusesLinkedBoundary(t *testing.T) {
	t.Parallel()
	s, key, dir := doSpillServer(t, "spilllink")
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Skip("symlink unavailable:", err)
	}
	text := doResponseText(runDo(t, s, key, `return "y".repeat(100000);`))
	if !strings.HasSuffix(text, "; filter or slice the value in JS before returning]") {
		t.Fatalf("linked do-out did not fall back: %.200q", text)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("spill escaped through link: %v", entries)
	}
}
