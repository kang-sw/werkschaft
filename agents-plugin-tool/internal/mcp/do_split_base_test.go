package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
)

// doSplitBaseFixture builds a server whose top-level lead key is minted
// with a launch cwd below (split from) its root, so the split-base guard
// is active for the key. The mailbox identity is scoped so the deferred
// outer registration (6532) is observable via s.mailbox.registered.
func doSplitBaseFixture(t *testing.T) (s *Server, key, root, sub string) {
	t.Helper()
	setupMailboxTestEnv(t)
	t.Setenv(envMailbox, "splitdo@worktree")
	t.Setenv(envAllowedTools, "")
	root = t.TempDir()
	initGit(t, root)
	sub = filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "file.txt"), []byte("split-base-fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s = newCallTestServerWithEnv(root, nil)
	t.Cleanup(s.Close)
	// Admit inner fs reads/writes on this connection (cutover + file-write
	// binding), mirroring server_fs_test fixtures, so preflight reaches
	// the split-base guard instead of an admission refusal.
	s.conversation, s.execCutover = "lead", "werk"
	s.fileWrites = &FileWriteSession{Root: root, Cwd: sub, Authority: wsfs.AuthorityWorkdirWrite}
	key, err := s.sessions.mintCwd(root, roleLead, "", sub)
	if err != nil {
		t.Fatal(err)
	}
	return s, key, root, sub
}

func doSplitBaseRegistered(s *Server) bool {
	s.mailbox.registeredMu.Lock()
	defer s.mailbox.registeredMu.Unlock()
	return s.mailbox.registered
}

func doSplitBaseExpected(t *testing.T, s *Server, key, tool, retry string) string {
	t.Helper()
	entry, found := s.lookupSession(key)
	if !found {
		t.Fatal("fixture key not found")
	}
	return tool + ": refused in a split session (the session root and cwd differ)\n" +
		"session root: " + entry.root + "\n" +
		"cwd: " + entry.cwd + "\n" +
		"Retry with an explicit absolute " + retry + "."
}

func runDoSplitBase(t *testing.T, s *Server, key, code string, trace bool) response {
	t.Helper()
	args := map[string]any{"code": code, "session_key": key}
	if trace {
		args["trace"] = true
	}
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", args, nil))
}

func assertDoSplitBaseRefusal(t *testing.T, s *Server, key string, resp response, want string) {
	t.Helper()
	if !responseIsError(resp) {
		t.Fatalf("response is not an error: %q", doResponseText(resp))
	}
	if resp.splitBaseRefusal != want {
		t.Fatalf("splitBaseRefusal marker = %q, want exact %q", resp.splitBaseRefusal, want)
	}
	if got := doResponseText(resp); got != want {
		t.Fatalf("response text = %q, want exact refusal %q", got, want)
	}
	resultMap, _ := resp.Result.(map[string]any)
	if blocks := doContentBlocks(resultMap["content"]); len(blocks) != 1 {
		t.Fatalf("response content blocks = %d, want exactly the refusal text block (no images/piggyback)", len(blocks))
	}
}

// A proven literal violation refuses the whole script at static preflight:
// no earlier sibling executes, no outer registration lands, and the exact
// refusal text surfaces alone.
func TestDoSplitBaseStaticLiteralRefusalNoSideEffects(t *testing.T) {
	s, key, root, _ := doSplitBaseFixture(t)
	marker := filepath.Join(root, "marker.txt")
	code := fmt.Sprintf("ws.fs.write({path:%q, content:%q});\nreturn ws.fs.read({path:%q});", marker, "hi", "file.txt")
	resp := runDoSplitBase(t, s, key, code, false)
	assertDoSplitBaseRefusal(t, s, key, resp, doSplitBaseExpected(t, s, key, "fs.read", "path"))
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("earlier sibling executed despite static refusal (marker stat err = %v)", err)
	}
	if doSplitBaseRegistered(s) {
		t.Fatal("outer registration landed despite static split refusal")
	}
}

func TestDoSplitBaseStaticLiteralMatrix(t *testing.T) {
	cases := []struct {
		name     string
		code     func(root, sub string) string
		tool     string
		retry    string
		absentOK string // file relative to root that must not exist; "" to skip
	}{
		{"fs.glob omitted", func(_, _ string) string {
			return `return ws.fs.glob({pattern: "*.txt"});`
		}, "fs.glob", "path", ""},
		{"fs.write relative", func(_, _ string) string {
			return `ws.fs.write({path: "x.txt", content: "y"}); return 1;`
		}, "fs.write", "path", "x.txt"},
		{"exec.run cwd omitted", func(_, _ string) string {
			return `return ws.exec.run({exe: "true"});`
		}, "exec.run", "cwd", ""},
		{"exec.run cwd relative", func(_, _ string) string {
			return `return ws.exec.run({exe: "true", cwd: "sub"});`
		}, "exec.run", "cwd", ""},
		{"exec.shell cwd relative", func(_, _ string) string {
			return `return ws.exec.shell({cmd: "true", cwd: "sub"});`
		}, "exec.shell", "cwd", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, key, root, sub := doSplitBaseFixture(t)
			resp := runDoSplitBase(t, s, key, tc.code(root, sub), false)
			assertDoSplitBaseRefusal(t, s, key, resp, doSplitBaseExpected(t, s, key, tc.tool, tc.retry))
			if tc.absentOK != "" {
				if _, err := os.Stat(filepath.Join(root, tc.absentOK)); !os.IsNotExist(err) {
					t.Fatalf("guarded literal executed (%s exists, err = %v)", tc.absentOK, err)
				}
			}
			if doSplitBaseRegistered(s) {
				t.Fatal("outer registration landed despite static split refusal")
			}
		})
	}
}

// A dynamic relative value passes preflight and is refused by the same
// guard at runtime, with the exact text as the catchable JS error message.
func TestDoSplitBaseRuntimeDynamicRefusalExact(t *testing.T) {
	s, key, _, _ := doSplitBaseFixture(t)
	want := doSplitBaseExpected(t, s, key, "fs.read", "path")

	resp := runDoSplitBase(t, s, key, `const p = "rel" + "/file.txt"; return ws.fs.read({path: p});`, true)
	assertDoSplitBaseRefusal(t, s, key, resp, want)
	if strings.Contains(doResponseText(resp), "--- trace") {
		t.Fatalf("trace leaked into exact refusal: %q", doResponseText(resp))
	}
	if doSplitBaseRegistered(s) {
		t.Fatal("outer registration landed despite runtime split refusal")
	}

	caught := runDoSplitBase(t, s, key, `try { const p = "rel/file.txt"; ws.fs.read({path: p}); return "not-refused"; } catch (e) { return e.message; }`, false)
	if got := doValue(t, caught); got != want {
		t.Fatalf("caught refusal message = %q, want exact %q", got, want)
	}
}

// Dynamic shapes (whole-arg variable, spread, computed keys, partial
// overrides) must not be treated as proven omissions at preflight: valid
// runtime absolutes execute, and runtime violations meet the same gate.
func TestDoSplitBaseDynamicShapesDeferred(t *testing.T) {
	cases := []struct {
		name string
		code func(root, sub, absFile, marker string) string
		want func(t *testing.T, s *Server, key string, resp response, tcase string, root string)
	}{
		{
			name: "whole-arg absolute executes",
			code: func(_, _, absFile, _ string) string {
				return fmt.Sprintf("const o = {path: %q}; return ws.fs.read(o);", absFile)
			},
			want: func(t *testing.T, _ *Server, _ string, resp response, _ string, _ string) {
				if got, _ := doValue(t, resp).(string); !strings.Contains(got, "split-base-fixture") {
					t.Fatalf("read = %q, want fixture content", got)
				}
			},
		},
		{
			name: "whole-arg empty glob refused at runtime",
			code: func(_, _, _, _ string) string {
				return `const o = {}; try { ws.fs.glob(o); return "not-refused"; } catch (e) { return e.message; }`
			},
			want: func(t *testing.T, s *Server, key string, resp response, _, _ string) {
				want := doSplitBaseExpected(t, s, key, "fs.glob", "path")
				if got := doValue(t, resp); got != want {
					t.Fatalf("caught message = %q, want exact %q", got, want)
				}
			},
		},
		{
			name: "spread absolute executes",
			code: func(_, _, absFile, _ string) string {
				return fmt.Sprintf("const o = {path: %q}; return ws.fs.read({...o});", absFile)
			},
			want: func(t *testing.T, _ *Server, _ string, resp response, _ string, _ string) {
				if got, _ := doValue(t, resp).(string); !strings.Contains(got, "split-base-fixture") {
					t.Fatalf("read = %q, want fixture content", got)
				}
			},
		},
		{
			name: "literal after spread is proven and refuses statically",
			code: func(root, _, absFile, marker string) string {
				return fmt.Sprintf("ws.fs.write({path:%q, content:%q}); const o = {path: %q}; return ws.fs.read({...o, path: %q});", marker, "hi", absFile, "rel")
			},
			want: func(t *testing.T, s *Server, key string, resp response, _, root string) {
				assertDoSplitBaseRefusal(t, s, key, resp, doSplitBaseExpected(t, s, key, "fs.read", "path"))
				if _, err := os.Stat(filepath.Join(root, "marker.txt")); !os.IsNotExist(err) {
					t.Fatalf("earlier sibling executed: literal-after-spread must refuse at preflight (err = %v)", err)
				}
				if doSplitBaseRegistered(s) {
					t.Fatal("outer registration landed despite static split refusal")
				}
			},
		},
		{
			name: "computed key absolute executes",
			code: func(_, _, absFile, _ string) string {
				return fmt.Sprintf("const k = \"path\"; const o = {[k]: %q}; return ws.fs.read(o);", absFile)
			},
			want: func(t *testing.T, _ *Server, _ string, resp response, _ string, _ string) {
				if got, _ := doValue(t, resp).(string); !strings.Contains(got, "split-base-fixture") {
					t.Fatalf("read = %q, want fixture content", got)
				}
			},
		},
		{
			name: "dynamic exec cwd absolute executes",
			code: func(_, sub, _, _ string) string {
				return fmt.Sprintf("const c = %q; return ws.exec.shell({command: \"true\", working_dir: c});", sub)
			},
			want: func(t *testing.T, _ *Server, _ string, resp response, _ string, _ string) {
				if responseIsError(resp) {
					t.Fatalf("exec.shell refused a runtime-absolute working_dir: %q", doResponseText(resp))
				}
			},
		},
		{
			name: "dynamic exec cwd relative refused at runtime",
			code: func(_, _, _, _ string) string {
				return `const c = "rel"; try { ws.exec.shell({command: "true", working_dir: c}); return "not-refused"; } catch (e) { return e.message; }`
			},
			want: func(t *testing.T, s *Server, key string, resp response, _, _ string) {
				want := doSplitBaseExpected(t, s, key, "exec.shell", "working_dir")
				if got := doValue(t, resp); got != want {
					t.Fatalf("caught message = %q, want exact %q", got, want)
				}
			},
		},
		{
			name: "spread-supplied exec cwd relative refused at runtime",
			code: func(_, _, _, _ string) string {
				return `const o = {working_dir: "rel"}; try { ws.exec.shell({command: "true", ...o}); return "not-refused"; } catch (e) { return e.message; }`
			},
			want: func(t *testing.T, s *Server, key string, resp response, _, _ string) {
				want := doSplitBaseExpected(t, s, key, "exec.shell", "working_dir")
				if got := doValue(t, resp); got != want {
					t.Fatalf("caught message = %q, want exact %q", got, want)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, key, root, sub := doSplitBaseFixture(t)
			absFile := filepath.Join(sub, "file.txt")
			marker := filepath.Join(root, "marker.txt")
			resp := runDoSplitBase(t, s, key, tc.code(root, sub, absFile, marker), false)
			tc.want(t, s, key, resp, tc.name, root)
		})
	}
}

// Outer registration is deferred (6532): refusals leave it untouched, and
// the next successful run on the same server still registers.
func TestDoSplitBaseRegistrationDeferredUntilSuccess(t *testing.T) {
	s, key, _, _ := doSplitBaseFixture(t)
	resp := runDoSplitBase(t, s, key, `return ws.fs.read({path: "file.txt"});`, false)
	if !responseIsError(resp) {
		t.Fatalf("literal relative read was not refused: %q", doResponseText(resp))
	}
	if doSplitBaseRegistered(s) {
		t.Fatal("outer registration landed before the refused literal executed")
	}

	ok := runDoSplitBase(t, s, key, `return 1;`, false)
	if responseIsError(ok) {
		t.Fatalf("pure-JS success refused: %q", doResponseText(ok))
	}
	if !doSplitBaseRegistered(s) {
		t.Fatal("outer registration missing after successful run")
	}

	// A fresh server: a runtime dynamic refusal likewise leaves
	// registration untouched until a later success.
	s2, key2, _, _ := doSplitBaseFixture(t)
	resp2 := runDoSplitBase(t, s2, key2, `const p = "rel"; return ws.fs.read({path: p});`, false)
	if !responseIsError(resp2) {
		t.Fatalf("dynamic relative read was not refused: %q", doResponseText(resp2))
	}
	if doSplitBaseRegistered(s2) {
		t.Fatal("outer registration landed despite runtime split refusal")
	}
	if ok2 := runDoSplitBase(t, s2, key2, `return 2;`, false); responseIsError(ok2) {
		t.Fatalf("pure-JS success refused: %q", doResponseText(ok2))
	}
	if !doSplitBaseRegistered(s2) {
		t.Fatal("outer registration missing after successful run")
	}
}

// The refusal text is byte-exact even when a base path contains double
// whitespace (ordinary formatting would collapse it) and trace is on.
func TestDoSplitBaseExactRefusalWithTraceAndDoubleSpace(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envMailbox, "splitdo@worktree")
	t.Setenv(envAllowedTools, "")
	base := t.TempDir()
	root := filepath.Join(base, "root  x")
	sub := filepath.Join(root, "sub  y")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	initGit(t, root)
	s := newCallTestServerWithEnv(root, nil)
	t.Cleanup(s.Close)
	s.conversation, s.execCutover = "lead", "werk"
	s.fileWrites = &FileWriteSession{Root: root, Cwd: sub, Authority: wsfs.AuthorityWorkdirWrite}
	key, err := s.sessions.mintCwd(root, roleLead, "", sub)
	if err != nil {
		t.Fatal(err)
	}
	want := doSplitBaseExpected(t, s, key, "fs.read", "path")
	if !strings.Contains(want, "root  x") || !strings.Contains(want, "sub  y") {
		t.Fatalf("fixture bases lost their double spaces: %q", want)
	}
	resp := runDoSplitBase(t, s, key, `return ws.fs.read({path: "file.txt"});`, true)
	assertDoSplitBaseRefusal(t, s, key, resp, want)
}

// Guard-level sentinel semantics (6534): doUnknown proves neither a
// literal shape nor an omission, for path/cwd/working_dir/profile/mode.
func TestDoSplitBaseGuardUnknownSentinels(t *testing.T) {
	s, key, _, _ := doSplitBaseFixture(t)
	entry, found := s.lookupSession(key)
	if !found {
		t.Fatal("fixture key not found")
	}
	cases := []struct {
		name   string
		tool   string
		args   map[string]any
		refuse bool
	}{
		{"fs.read dynamic path defers", "fs.read", map[string]any{"path": doUnknown{}}, false},
		{"fs.glob dynamic path is not omitted", "fs.glob", map[string]any{"path": doUnknown{}}, false},
		{"fs.glob proven omitted refuses", "fs.glob", map[string]any{}, true},
		{"exec.run dynamic profile defers", "exec.run", map[string]any{"exe": "true", "cwd": "rel", "profile": doUnknown{}}, false},
		{"exec.run empty literal profile refuses", "exec.run", map[string]any{"exe": "true", "cwd": "rel", "profile": ""}, true},
		{"exec.locked dynamic mode defers", "exec.locked", map[string]any{"cmd": "true", "cwd": "rel", "profile": "lab", "mode": doUnknown{}}, false},
		{"exec.locked proven hold refuses despite dynamic profile", "exec.locked", map[string]any{"cmd": "true", "cwd": "rel", "profile": doUnknown{}, "mode": "hold"}, true},
		{"exec.locked dynamic profile and run mode defers", "exec.locked", map[string]any{"cmd": "true", "cwd": "rel", "profile": doUnknown{}, "mode": "run"}, false},
		{"exec.spawn dynamic working_dir defers", "exec.spawn", map[string]any{"cmd": "true", "working_dir": doUnknown{}}, false},
		{"exec.shell dynamic cwd defers", "exec.shell", map[string]any{"cmd": "true", "cwd": doUnknown{}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := s.splitBaseRefusalText(tc.tool, tc.args, key, entry, found)
			if tc.refuse && got == "" {
				t.Fatalf("refusal = \"\", want a split-base refusal for %+v", tc.args)
			}
			if !tc.refuse && got != "" {
				t.Fatalf("refusal = %q, want deferral (no refusal)", got)
			}
		})
	}
}

// Ordinary ws/do errors keep their existing formatting and carry no split
// marker (6533 narrows passthrough to the typed refusal only).
func TestDoSplitBaseOrdinaryErrorsUnchanged(t *testing.T) {
	s, key, _, _ := doSplitBaseFixture(t)

	resp := runDoSplitBase(t, s, key, `throw new Error("boom");`, true)
	if resp.splitBaseRefusal != "" {
		t.Fatalf("ordinary error stamped with split marker: %q", resp.splitBaseRefusal)
	}
	text := doResponseText(resp)
	if !strings.Contains(text, "boom") || !strings.Contains(text, "--- trace") {
		t.Fatalf("ordinary error formatting changed: %q", text)
	}

	resp = runDoSplitBase(t, s, key, `return ws.nope({});`, false)
	if resp.splitBaseRefusal != "" {
		t.Fatalf("static ordinary error stamped with split marker: %q", resp.splitBaseRefusal)
	}
	if text := doResponseText(resp); strings.Contains(text, "refused in a split session") || !strings.Contains(text, "unknown tool") {
		t.Fatalf("ordinary static error changed: %q", text)
	}
}

// Matrix items 15-16: a relative fs.write under a foreign key (root ==
// cwd, != write base) is refused before line 1 for a literal session_key
// and by the runtime guard for a non-literal one, with zero writes.
func TestDoSplitBaseForeignKeyRelativeWriteRefused(t *testing.T) {
	cases := []struct {
		name string
		code func(foreignKey string) string
	}{
		{"static literal", func(fk string) string {
			return fmt.Sprintf("ws.fs.write({path: \"marker.txt\", content: \"hi\", session_key: %q});\nreturn 1;", fk)
		}},
		{"dynamic variable", func(fk string) string {
			return fmt.Sprintf("const k = %q + %q;\nws.fs.write({path: \"marker.txt\", content: \"hi\", session_key: k});\nreturn 1;", fk[:4], fk[4:])
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, root, sub := doSplitBaseFixture(t)
			// Make the connection binding itself non-split (Root == Cwd) and
			// the outer ws/do caller a same-root key, so only the inner
			// foreign session_key can trigger the refusal.
			s.fileWrites.Root = sub
			key, err := s.sessions.mintCwd(root, roleLead, "", root)
			if err != nil {
				t.Fatal(err)
			}
			foreign := t.TempDir()
			foreignKey, err := s.sessions.mintCwd(foreign, roleLead, "", foreign)
			if err != nil {
				t.Fatal(err)
			}
			want := splitBaseForeignWant("fs.write", foreign, sub)
			resp := runDoSplitBase(t, s, key, tc.code(foreignKey), false)
			assertDoSplitBaseRefusal(t, s, key, resp, want)
			for _, dir := range []string{root, sub, foreign} {
				if _, err := os.Stat(filepath.Join(dir, "marker.txt")); !os.IsNotExist(err) {
					t.Fatalf("refused script wrote %s (stat err %v)", dir, err)
				}
			}
			if doSplitBaseRegistered(s) {
				t.Fatal("outer registration landed despite foreign-key refusal")
			}
		})
	}
}

// An acquired-worktree key on the outer ws/do call must reach inner
// fs.write/fs.edit, so a relative path is refused instead of silently
// landing in the connection root checkout.
func TestDoSplitBaseOuterWorkerKeyInheritedByWriteAndEdit(t *testing.T) {
	fixture := func(t *testing.T) (s *Server, workerKey, connRoot, worktree string) {
		t.Helper()
		s, _, connRoot, _ = doSplitBaseFixture(t)
		s.fileWrites.Cwd = connRoot
		worktree = t.TempDir()
		workerKey, err := s.sessions.mintCwd(worktree, roleLead, "", worktree)
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range []string{connRoot, worktree} {
			if err := os.WriteFile(filepath.Join(dir, "edit.txt"), []byte("before\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return s, workerKey, connRoot, worktree
	}
	assertContent := func(t *testing.T, path, want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
	const edits = `edits: [{oldText: "before", newText: "after"}]`

	refused := []struct {
		name, tool, code string
	}{
		{"write literal", "fs.write", `ws.fs_write({path: "new.txt", content: "hi"}); return 1;`},
		{"write dynamic", "fs.write", `const p = "new" + ".txt"; ws.fs_write({path: p, content: "hi"}); return 1;`},
		{"edit literal", "fs.edit", `ws.fs_edit({path: "edit.txt", ` + edits + `}); return 1;`},
		{"edit dynamic", "fs.edit", `const p = "edit" + ".txt"; ws.fs_edit({path: p, ` + edits + `}); return 1;`},
	}
	for _, tc := range refused {
		t.Run(tc.name+" relative refused", func(t *testing.T) {
			s, workerKey, connRoot, worktree := fixture(t)
			resp := runDoSplitBase(t, s, workerKey, tc.code, false)
			assertDoSplitBaseRefusal(t, s, workerKey, resp, splitBaseForeignWant(tc.tool, worktree, connRoot))
			if _, err := os.Stat(filepath.Join(connRoot, "new.txt")); !os.IsNotExist(err) {
				t.Fatalf("refused script wrote into the connection root (stat err %v)", err)
			}
			assertContent(t, filepath.Join(connRoot, "edit.txt"), "before\n")
		})
	}

	t.Run("absolute worktree paths succeed", func(t *testing.T) {
		s, workerKey, connRoot, worktree := fixture(t)
		code := fmt.Sprintf("ws.fs_write({path: %q, content: \"hi\"});\nws.fs_edit({path: %q, %s});\nreturn 1;",
			filepath.Join(worktree, "new.txt"), filepath.Join(worktree, "edit.txt"), edits)
		// The fixture binding only admits writes under the connection root.
		s.fileWrites.Authority = wsfs.AuthorityFull
		resp := runDoSplitBase(t, s, workerKey, code, false)
		if responseIsError(resp) {
			t.Fatalf("absolute retry failed: %q", doResponseText(resp))
		}
		assertContent(t, filepath.Join(worktree, "new.txt"), "hi")
		assertContent(t, filepath.Join(worktree, "edit.txt"), "after\n")
		if _, err := os.Stat(filepath.Join(connRoot, "new.txt")); !os.IsNotExist(err) {
			t.Fatalf("absolute retry touched the connection root (stat err %v)", err)
		}
		assertContent(t, filepath.Join(connRoot, "edit.txt"), "before\n")
	})

	t.Run("same-root relative write succeeds", func(t *testing.T) {
		s, _, connRoot, _ := fixture(t)
		key, err := s.sessions.mintCwd(connRoot, roleLead, "", connRoot)
		if err != nil {
			t.Fatal(err)
		}
		resp := runDoSplitBase(t, s, key, `ws.fs_write({path: "new.txt", content: "hi"}); ws.fs_edit({path: "edit.txt", `+edits+`}); return 1;`, false)
		if responseIsError(resp) {
			t.Fatalf("same-root relative write failed: %q", doResponseText(resp))
		}
		assertContent(t, filepath.Join(connRoot, "new.txt"), "hi")
		assertContent(t, filepath.Join(connRoot, "edit.txt"), "after\n")
	})
}
