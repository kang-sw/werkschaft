package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Phase 2 step 6 integration matrix: the split-base guard driven through
// the real dispatch (direct MCP tools/call and the ws/call envelope) for
// the three realistic shapes -- a subdirectory inside the session root, an
// external plain folder, and an external Git checkout. The guard-shape
// unit matrix lives in split_base_test.go, malformed effective omissions
// in split_base_direct_test.go, and ws/do preflight in do_split_*_test.go;
// this file pins only what those cannot: actual dispatch effects (no
// process, no mutation, no approval, no registration), absolute retries
// reaching the correct target, ordering against identity/access gates,
// and the excluded surfaces through their real handlers.

type splitBaseWriteRec struct {
	record, approve, approveOutside int
}

func splitBaseCanonDir(t *testing.T, dir string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func splitBaseMint(t *testing.T, s *Server, root, cwd string) string {
	t.Helper()
	key, err := s.sessions.mintCwd(root, roleLead, "", cwd)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// splitBaseIntegrationFixture layers the three shapes onto the
// doSplitBaseFixture server (root A is a Git checkout, cwd sub is inside
// it; the split key is minted for A with cwd below the root). External
// shapes get write grants for their absolute retries; Record/Approve are
// counters so a refused call can prove it never reached admission.
func splitBaseIntegrationFixture(t *testing.T) (s *Server, keySub, root, sub, plain, plainKey, gitDir, gitKey string, rec *splitBaseWriteRec) {
	t.Helper()
	s, keySub, root, sub = doSplitBaseFixture(t)
	mustWrite(t, sub, "edit.txt", "old\n")
	plain = wstestutil.CanonicalTempDir(t)
	mustWrite(t, plain, "file.txt", "external-plain\n")
	mustWrite(t, plain, "edit.txt", "old\n")
	gitDir = wstestutil.CanonicalTempDir(t)
	initGit(t, gitDir)
	mustWrite(t, gitDir, "file.txt", "external-git\n")
	mustWrite(t, gitDir, "edit.txt", "old\n")

	rec = &splitBaseWriteRec{}
	s.fileWrites.Record = func(context.Context, FileWriteCall) error { rec.record++; return nil }
	s.fileWrites.Approve = func(context.Context, FileWriteCall) error { rec.approve++; return nil }
	s.fileWrites.ApproveOutside = func(context.Context, FileWriteCall, string) error { rec.approveOutside++; return nil }
	grants := []string{splitBaseCanonDir(t, plain), splitBaseCanonDir(t, gitDir)}
	s.fileWrites.Grants = func() wsfs.CapabilityGrants {
		return wsfs.CapabilityGrants{ReadRoots: grants, WriteRoots: grants}
	}
	plainKey = splitBaseMint(t, s, root, plain)
	gitKey = splitBaseMint(t, s, root, gitDir)
	return s, keySub, root, sub, plain, plainKey, gitDir, gitKey, rec
}

func splitBaseCallWithKey(t *testing.T, s *Server, key, tool string, args map[string]any) response {
	t.Helper()
	cp := make(map[string]any, len(args)+1)
	for name, value := range args {
		cp[name] = value
	}
	cp["session_key"] = key
	return splitBaseCallTool(t, s, tool, cp)
}

// splitBaseCallEnvelope drives the nested ws/call envelope explicitly: the
// inner tool and its arguments (including its own session_key) travel in
// the outer call's arguments, not as a direct MCP tools/call.
func splitBaseCallEnvelope(t *testing.T, s *Server, key, tool string, args map[string]any) response {
	t.Helper()
	inner := make(map[string]any, len(args)+1)
	for name, value := range args {
		inner[name] = value
	}
	inner["session_key"] = key
	return splitBaseCallTool(t, s, "call", map[string]any{"tool": tool, "arguments": inner})
}

func assertSplitBaseExactRefusal(t *testing.T, s *Server, key string, resp response, tool, retry string) {
	t.Helper()
	want := doSplitBaseExpected(t, s, key, tool, retry)
	if resp.splitBaseRefusal != want {
		t.Fatalf("split marker = %q, want exact %q", resp.splitBaseRefusal, want)
	}
	if got := splitBaseResponseText(t, resp); got != want {
		t.Fatalf("refusal text = %q, want exact %q", got, want)
	}
	if !responseIsError(resp) {
		t.Fatal("split refusal response is not an error")
	}
}

func assertSplitBaseNoRefusal(t *testing.T, resp response, text string) {
	t.Helper()
	if resp.splitBaseRefusal != "" || strings.Contains(text, "refused in a split session") {
		t.Fatalf("unexpected split refusal marker=%q text=%q", resp.splitBaseRefusal, text)
	}
}

func splitBaseTouchAbsCommand(abs string) string {
	if runtime.GOOS == "windows" {
		return "type NUL > \"" + abs + "\""
	}
	return "touch '" + abs + "'"
}

func splitBaseTouchRelCommand(name string) string {
	if runtime.GOOS == "windows" {
		return "type NUL > " + name
	}
	return "touch " + name
}

func splitBaseHelperArgs(marker string) map[string]any {
	return map[string]any{
		"cmd": os.Args[0],
		"args": []string{
			"-test.run=TestSplitBaseCompatHelperProcess", "--", marker,
		},
		"env": map[string]string{"SPLITBASE_COMPAT_HELPER": "1"},
	}
}

// Every guarded tool, every envelope, every shape: the refusal is the
// exact dual-base text (both bases, the remedy) and, for writes, leaves
// no file behind in either base.
func TestSplitBaseIntegrationGuardMatrixDirectAndCall(t *testing.T) {
	s, keySub, root, sub, plain, plainKey, gitDir, gitKey, _ := splitBaseIntegrationFixture(t)
	shapes := []struct {
		name, key, base string
	}{
		{"subdir-inside-root", keySub, sub},
		{"external-plain", plainKey, plain},
		{"external-git", gitKey, gitDir},
	}
	edits := []map[string]string{{"oldText": "old", "newText": "new"}}
	rows := []struct {
		name, tool, retry string
		args              map[string]any
	}{
		{"fs.read relative", "fs.read", "path", map[string]any{"path": "file.txt"}},
		{"fs.list relative", "fs.list", "path", map[string]any{"path": "."}},
		{"fs.grep relative", "fs.grep", "path", map[string]any{"path": ".", "pattern": "fixture"}},
		{"fs.glob omitted", "fs.glob", "path", map[string]any{"pattern": "*.txt"}},
		{"fs.glob relative", "fs.glob", "path", map[string]any{"path": "sub", "pattern": "*.txt"}},
		{"fs.write relative", "fs.write", "path", map[string]any{"path": "escape.txt", "content": "x"}},
		{"fs.edit relative", "fs.edit", "path", map[string]any{"path": "edit.txt", "edits": edits}},
		{"exec.shell omitted cwd", "exec.shell", "cwd", map[string]any{"cmd": "true"}},
		{"exec.shell relative cwd", "exec.shell", "cwd", map[string]any{"cmd": "true", "cwd": "sub"}},
		{"exec.run omitted cwd", "exec.run", "cwd", map[string]any{"exe": "true"}},
		{"exec.run relative cwd", "exec.run", "cwd", map[string]any{"exe": "true", "cwd": "sub"}},
		{"exec.locked omitted cwd", "exec.locked", "cwd", map[string]any{"cmd": "true", "reason": "split-base matrix"}},
		{"exec.locked relative cwd", "exec.locked", "cwd", map[string]any{"cmd": "true", "cwd": "sub", "reason": "split-base matrix"}},
		{"exec.locked hold relative cwd", "exec.locked", "cwd", map[string]any{"cmd": "true", "cwd": "sub", "profile": "lab", "mode": "hold", "reason": "split-base matrix"}},
		{"exec.spawn omitted working_dir", "exec.spawn", "working_dir", map[string]any{"cmd": "true"}},
		{"exec.spawn relative working_dir", "exec.spawn", "working_dir", map[string]any{"cmd": "true", "working_dir": "sub"}},
		{"legacy exec.shell omitted working_dir", "exec.shell", "working_dir", map[string]any{"command": "true"}},
		{"legacy exec.shell relative working_dir", "exec.shell", "working_dir", map[string]any{"command": "true", "working_dir": "sub"}},
	}
	for _, shape := range shapes {
		for _, row := range rows {
			for _, envelope := range []string{"direct", "ws/call"} {
				t.Run(shape.name+"/"+row.name+"/"+envelope, func(t *testing.T) {
					var resp response
					if envelope == "ws/call" {
						resp = splitBaseCallEnvelope(t, s, shape.key, row.tool, row.args)
					} else {
						resp = splitBaseCallWithKey(t, s, shape.key, row.tool, row.args)
					}
					assertSplitBaseExactRefusal(t, s, shape.key, resp, row.tool, row.retry)
					if row.tool == "fs.write" {
						for _, dir := range []string{root, shape.base} {
							if _, err := os.Stat(filepath.Join(dir, "escape.txt")); !os.IsNotExist(err) {
								t.Fatalf("refused write left escape.txt in %s (err=%v)", dir, err)
							}
						}
					}
				})
			}
		}
	}
}

// A refused relative write/edit proves the full zero-effect contract: no
// RecordMutation, no approval callback, no file mutation, and no
// dashboard/mailbox registration. The absolute retry then records exactly
// once and registers normally.
func TestSplitBaseIntegrationRefusedWriteHasNoEffects(t *testing.T) {
	s, key, root, sub, _, _, _, _, rec := splitBaseIntegrationFixture(t)
	editArgs := map[string]any{"path": "edit.txt", "edits": []map[string]string{{"oldText": "old", "newText": "new"}}}

	resp := splitBaseCallTool(t, s, "fs.write", map[string]any{
		"session_key": key, "path": "escape.txt", "content": "x",
	})
	assertSplitBaseExactRefusal(t, s, key, resp, "fs.write", "path")
	resp = splitBaseCallEnvelope(t, s, key, "fs.write", map[string]any{"path": "escape.txt", "content": "x"})
	assertSplitBaseExactRefusal(t, s, key, resp, "fs.write", "path")
	resp = splitBaseCallWithKey(t, s, key, "fs.edit", editArgs)
	assertSplitBaseExactRefusal(t, s, key, resp, "fs.edit", "path")

	if rec.record != 0 || rec.approve != 0 || rec.approveOutside != 0 {
		t.Fatalf("refused writes reached admission: record=%d approve=%d approveOutside=%d", rec.record, rec.approve, rec.approveOutside)
	}
	if doSplitBaseRegistered(s) {
		t.Fatal("mailbox registration landed despite split refusals")
	}
	for _, gone := range []string{filepath.Join(root, "escape.txt"), filepath.Join(sub, "escape.txt")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("refused write created %s", gone)
		}
	}
	if data, err := os.ReadFile(filepath.Join(sub, "edit.txt")); err != nil || string(data) != "old\n" {
		t.Fatalf("refused edit changed target: %q %v", data, err)
	}

	target := filepath.Join(sub, "escape.txt")
	if text, failed := rawCorrelatedToolCall(t, s, "fs.write", "split-abs-write", map[string]any{
		"session_key": key, "path": target, "content": "x",
	}); failed {
		t.Fatalf("absolute write failed: %s", text)
	}
	if rec.record != 1 || rec.approveOutside != 0 {
		t.Fatalf("absolute in-root write record=%d approveOutside=%d, want 1/0", rec.record, rec.approveOutside)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "x" {
		t.Fatalf("absolute write target = %q %v", data, err)
	}
	if !doSplitBaseRegistered(s) {
		t.Fatal("successful absolute write did not register normally")
	}
}

// Absolute retries execute against the intended base for every shape:
// reads see the shape's own file, writes/edits land only there, and the
// grant admits the external shapes without an outside-approval prompt.
func TestSplitBaseIntegrationAbsoluteRetriesReachTarget(t *testing.T) {
	s, keySub, _, sub, plain, plainKey, gitDir, gitKey, rec := splitBaseIntegrationFixture(t)
	shapes := []struct {
		name, key, base, fileText, grepWord string
	}{
		{"subdir", keySub, sub, "split-base-fixture\n", "fixture"},
		{"external-plain", plainKey, plain, "external-plain\n", "external"},
		{"external-git", gitKey, gitDir, "external-git\n", "external"},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			absFile := filepath.Join(shape.base, "file.txt")
			text := splitBaseResponseText(t, splitBaseCallWithKey(t, s, shape.key, "fs.read", map[string]any{"path": absFile}))
			if !strings.Contains(text, strings.TrimSpace(shape.fileText)) {
				t.Fatalf("absolute read = %q, want %q", text, shape.fileText)
			}
			for _, tc := range []struct {
				tool string
				args map[string]any
				want string
			}{
				{"fs.list", map[string]any{"path": shape.base}, "file.txt"},
				{"fs.glob", map[string]any{"path": shape.base, "pattern": "*.txt"}, "file.txt"},
				{"fs.grep", map[string]any{"path": shape.base, "pattern": shape.grepWord}, shape.grepWord},
			} {
				out := splitBaseResponseText(t, splitBaseCallWithKey(t, s, shape.key, tc.tool, tc.args))
				if !strings.Contains(out, tc.want) {
					t.Fatalf("absolute %s = %q, want %q", tc.tool, out, tc.want)
				}
			}
			before := rec.record
			target := filepath.Join(shape.base, "granted-"+shape.name+".txt")
			if out, failed := rawCorrelatedToolCall(t, s, "fs.write", "split-abs-"+shape.name, map[string]any{
				"session_key": shape.key, "path": target, "content": "landed\n",
			}); failed {
				t.Fatalf("absolute write: %s", out)
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != "landed\n" {
				t.Fatalf("absolute write target = %q %v", data, err)
			}
			editTarget := filepath.Join(shape.base, "edit.txt")
			if out, failed := rawCorrelatedToolCall(t, s, "fs.edit", "split-abs-edit-"+shape.name, map[string]any{
				"session_key": shape.key, "path": editTarget,
				"edits": []map[string]string{{"oldText": "old", "newText": "new"}},
			}); failed {
				t.Fatalf("absolute edit: %s", out)
			}
			if data, err := os.ReadFile(editTarget); err != nil || string(data) != "new\n" {
				t.Fatalf("absolute edit target = %q %v", data, err)
			}
			if rec.record != before+2 {
				t.Fatalf("records = %d, want %d (one per absolute mutation)", rec.record, before+2)
			}
		})
	}
	if rec.approveOutside != 0 {
		t.Fatalf("grant-admitted absolute writes prompted approveOutside %d times, want 0", rec.approveOutside)
	}
	// The ws/call envelope carries an absolute retry to the same target.
	resp := splitBaseCallEnvelope(t, s, keySub, "fs.read", map[string]any{"path": filepath.Join(sub, "file.txt")})
	if resp.splitBaseRefusal != "" || !strings.Contains(splitBaseResponseText(t, resp), "split-base-fixture") {
		t.Fatalf("envelope absolute read = %q marker=%q", splitBaseResponseText(t, resp), resp.splitBaseRefusal)
	}
}

// Legacy exec forms run for real in this fixture (no hosted binding):
// refused relative/omitted forms launch no process (the marker only a
// launched process could create stays absent everywhere), and absolute
// retries run in the named directory. An absolute external working_dir
// passes the guard but keeps the legacy handler's unchanged
// inside-the-root confinement.
func TestSplitBaseIntegrationLegacyExecActualEffects(t *testing.T) {
	s, key, root, sub, plain, _, _, _, _ := splitBaseIntegrationFixture(t)
	marker := filepath.Join(sub, "ran-shell.txt")

	resp := splitBaseCallWithKey(t, s, key, "exec.shell", map[string]any{
		"command": splitBaseTouchAbsCommand(marker), "working_dir": "sub",
	})
	assertSplitBaseExactRefusal(t, s, key, resp, "exec.shell", "working_dir")
	resp = splitBaseCallWithKey(t, s, key, "exec.shell", map[string]any{
		"command": splitBaseTouchAbsCommand(marker),
	})
	assertSplitBaseExactRefusal(t, s, key, resp, "exec.shell", "working_dir")
	spawnArgs := splitBaseHelperArgs("ran-spawn.txt")
	resp = splitBaseCallWithKey(t, s, key, "exec.spawn", spawnArgs)
	assertSplitBaseExactRefusal(t, s, key, resp, "exec.spawn", "working_dir")
	for _, gone := range []string{marker, filepath.Join(root, "ran-shell.txt"), filepath.Join(sub, "ran-spawn.txt"), filepath.Join(root, "ran-spawn.txt"), filepath.Join(plain, "ran-spawn.txt")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("refused exec launched a process that created %s", gone)
		}
	}

	resp = splitBaseCallWithKey(t, s, key, "exec.shell", map[string]any{
		"command": splitBaseTouchRelCommand("ran-shell.txt"), "working_dir": sub,
	})
	if responseIsError(resp) {
		t.Fatalf("absolute legacy shell failed: %q", splitBaseResponseText(t, resp))
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("absolute legacy shell did not run in %s: %v", sub, err)
	}
	if _, err := os.Stat(filepath.Join(root, "ran-shell.txt")); !os.IsNotExist(err) {
		t.Fatalf("absolute legacy shell ran in the root instead of cwd (err=%v)", err)
	}

	spawnArgs = splitBaseHelperArgs("ran-spawn.txt")
	spawnArgs["working_dir"] = sub
	resp = splitBaseCallWithKey(t, s, key, "exec.spawn", spawnArgs)
	if responseIsError(resp) {
		t.Fatalf("absolute legacy spawn failed: %q", splitBaseResponseText(t, resp))
	}
	data, err := os.ReadFile(filepath.Join(sub, "ran-spawn.txt"))
	if err != nil || !containsResolvedPath(string(data), sub) {
		t.Fatalf("absolute spawn marker = %q %v, want cwd %s", data, err, sub)
	}

	spawnArgs = splitBaseHelperArgs("ran-spawn.txt")
	spawnArgs["working_dir"] = plain
	resp = splitBaseCallWithKey(t, s, key, "exec.spawn", spawnArgs)
	text := splitBaseResponseText(t, resp)
	assertSplitBaseNoRefusal(t, resp, text)
	if !strings.Contains(text, "must resolve inside") {
		t.Fatalf("external legacy working_dir = %q, want the unchanged inside-root refusal", text)
	}
}

// Current exec forms on the real hosted fixture: refused shapes allocate
// no holder and launch no job; absolute retries run in the named
// directory, including an external directory admitted by a read grant.
func TestSplitBaseIntegrationHostedExecActualEffects(t *testing.T) {
	fx := newHostedExecFixture(t, 10*time.Second)
	absSub := filepath.Join(fx.root, "sub")
	splitKey := splitBaseMint(t, fx.s, fx.root, absSub)

	refused := []struct {
		name, tool, retry string
		args              map[string]any
	}{
		{"shell relative", "exec.shell", "cwd", map[string]any{"cmd": "true", "cwd": "sub"}},
		{"shell omitted", "exec.shell", "cwd", map[string]any{"cmd": "true"}},
		{"run relative", "exec.run", "cwd", map[string]any{"exe": "true", "cwd": "sub"}},
		{"locked relative", "exec.locked", "cwd", map[string]any{"cmd": "true", "cwd": "sub", "reason": "split-base integration"}},
		{"locked hold relative", "exec.locked", "cwd", map[string]any{"cmd": "true", "cwd": "sub", "profile": "lab", "mode": "hold", "reason": "split-base integration"}},
	}
	for _, tc := range refused {
		t.Run("refused/"+tc.name, func(t *testing.T) {
			resp := splitBaseCallWithKey(t, fx.s, splitKey, tc.tool, tc.args)
			assertSplitBaseExactRefusal(t, fx.s, splitKey, resp, tc.tool, tc.retry)
		})
	}
	if holders := fx.manager.List().Holders; len(holders) != 0 {
		t.Fatalf("refused hosted exec allocated %d holders, want 0", len(holders))
	}
	if views, _ := fx.hosted.List("lead"); len(views) != 0 {
		t.Fatalf("refused hosted exec launched %d jobs, want 0", len(views))
	}

	helperArgs := func(marker, cwd string) map[string]any {
		return map[string]any{
			"exe": os.Args[0],
			"args": []string{
				"-test.run=TestSplitBaseCompatHelperProcess", "--", marker,
			},
			"env": map[string]string{"SPLITBASE_COMPAT_HELPER": "1"},
			"cwd": cwd,
		}
	}
	runArgs := helperArgs("ran-run.txt", absSub)
	runArgs["session_key"] = splitKey
	if text, failed := fx.call("exec.run", runArgs); failed {
		t.Fatalf("absolute hosted exec.run failed: %s", text)
	}
	if _, err := os.Stat(filepath.Join(absSub, "ran-run.txt")); err != nil {
		t.Fatalf("absolute exec.run marker missing in %s: %v", absSub, err)
	}
	if _, err := os.Stat(filepath.Join(fx.root, "ran-run.txt")); !os.IsNotExist(err) {
		t.Fatalf("absolute exec.run ran in the root (err=%v)", err)
	}

	shellCmd := "pwd"
	if runtime.GOOS == "windows" {
		shellCmd = "cd"
	}
	if text, failed := fx.call("exec.shell", map[string]any{"cmd": shellCmd, "cwd": absSub, "session_key": splitKey}); failed || !containsResolvedPath(text, absSub) {
		t.Fatalf("absolute hosted exec.shell = %v %q, want cwd %s", failed, text, absSub)
	}

	plain := wstestutil.CanonicalTempDir(t)
	fx.s.fileWrites = &FileWriteSession{
		Root: fx.root, Authority: wsfs.AuthorityWorkdirWrite,
		Grants: func() wsfs.CapabilityGrants {
			return wsfs.CapabilityGrants{ReadRoots: []string{plain}}
		},
	}
	extArgs := helperArgs("ran-ext.txt", plain)
	extArgs["session_key"] = splitKey
	if text, failed := fx.call("exec.run", extArgs); failed {
		t.Fatalf("absolute external exec.run failed: %s", text)
	}
	if _, err := os.Stat(filepath.Join(plain, "ran-ext.txt")); err != nil {
		t.Fatalf("absolute external exec.run marker missing in %s: %v", plain, err)
	}
}

// exec.locked's absolute retry needs a lock controller binary, so it
// runs on the locked fixture (sharedExecLockedTestBin) instead of the
// plain hosted fixture above; its refused shapes are already pinned
// there and in the guard matrix.
func TestSplitBaseIntegrationHostedLockedAbsoluteRetry(t *testing.T) {
	fx := newLockedMCPFixture(t, sharedExecLockedTestBin(t))
	absSub := filepath.Join(fx.root, "sub")
	if err := os.MkdirAll(absSub, 0o755); err != nil {
		t.Fatal(err)
	}
	splitKey := splitBaseMint(t, fx.s, fx.root, absSub)
	resp := splitBaseCallWithKey(t, fx.s, splitKey, "exec.locked", map[string]any{
		"exe": "true", "cwd": "sub", "profile": "lab", "mode": "hold", "reason": "split-base integration",
	})
	assertSplitBaseExactRefusal(t, fx.s, splitKey, resp, "exec.locked", "cwd")

	lockedArgs := map[string]any{
		"exe": os.Args[0],
		"args": []string{
			"-test.run=TestSplitBaseCompatHelperProcess", "--", "ran-locked.txt",
		},
		"env":         map[string]string{"SPLITBASE_COMPAT_HELPER": "1"},
		"cwd":         absSub,
		"session_key": splitKey,
		"reason":      "split-base integration",
	}
	if text, failed := fx.call("exec.locked", lockedArgs); failed {
		t.Fatalf("absolute hosted exec.locked failed: %s", text)
	}
	if _, err := os.Stat(filepath.Join(absSub, "ran-locked.txt")); err != nil {
		t.Fatalf("absolute exec.locked marker missing in %s: %v", absSub, err)
	}
	if _, err := os.Stat(filepath.Join(fx.root, "ran-locked.txt")); !os.IsNotExist(err) {
		t.Fatalf("absolute exec.locked ran in the root (err=%v)", err)
	}
}

// Ordering: identity/access denials precede the guard; the guard precedes
// handler validation. A companion-body key whose marker excludes fs.*
// (server_inventory companionBodyBaseAllows) is denied at the access gate
// even in a split session, so the later posture gate for fs.* is
// unreachable -- the access denial is the observable precedence.
func TestSplitBaseIntegrationOrderingIdentityAccessAndHandler(t *testing.T) {
	t.Run("hosted identity denial precedes split", func(t *testing.T) {
		s, key, _, _, _, _, _, _, _ := splitBaseIntegrationFixture(t)
		connKey := splitBaseMint(t, s, s.root, s.root)
		s.hostedOnce.Do(func() {})
		s.hostedKey = connKey
		resp := splitBaseCallWithKey(t, s, key, "fs.read", map[string]any{"path": "file.txt"})
		text := splitBaseResponseText(t, resp)
		// The parent-chain walk ends at the unrelated key, so lineage
		// resolution reaches the daemon lookup, whose unavailability is
		// itself the identity-gate refusal -- either way it precedes the
		// split guard (no marker, no split text).
		if resp.splitBaseRefusal != "" || strings.Contains(text, "refused in a split session") ||
			(!strings.Contains(text, "session key is fixed") && !strings.Contains(text, "dashboard daemon is unavailable")) {
			t.Fatalf("identity denial = %q marker=%q, want hosted-key refusal before split", text, resp.splitBaseRefusal)
		}
	})

	t.Run("split precedes handler validation", func(t *testing.T) {
		s, key, _, _, _, _, _, _, _ := splitBaseIntegrationFixture(t)
		resp := splitBaseCallWithKey(t, s, key, "fs.read", map[string]any{"path": "file.txt", "offset": "not-a-number"})
		assertSplitBaseExactRefusal(t, s, key, resp, "fs.read", "path")
	})

	t.Run("companion marker denial precedes split", func(t *testing.T) {
		s, _, root, sub, _, _, _, _, _ := splitBaseIntegrationFixture(t)
		bodyKey, err := s.sessions.mintWithCompanionRoleCwd(root, roleLead, "", "", CompanionRoleBody, sub)
		if err != nil {
			t.Fatal(err)
		}
		resp := splitBaseCallWithKey(t, s, bodyKey, "fs.read", map[string]any{"path": "file.txt"})
		text := ""
		if resp.Error != nil {
			text = resp.Error.Message
		} else {
			text = splitBaseResponseText(t, resp)
		}
		if resp.splitBaseRefusal != "" || strings.Contains(text, "refused in a split session") || !strings.Contains(text, "companion-body") {
			t.Fatalf("marker denial = %q marker=%q, want companion-body profile refusal before split", text, resp.splitBaseRefusal)
		}
	})
}

// Excluded surfaces keep their root-bound behavior through real dispatch
// under the same split session: git, tickets and worktrees resolve
// against the session root A; a remote-profile exec form passes the guard
// and reaches the hosted gate (no live remote is contacted); agent.spawn*
// reach the runner with the caller's relative cwd unchanged; Rig Studio
// pack reads exclude the guard at dispatch and at preflight.
func TestSplitBaseIntegrationExemptionsActualDispatch(t *testing.T) {
	s, key, root, _, _, _, _, _, _ := splitBaseIntegrationFixture(t)
	writeAssigneeTicket(t, root, "260101-feat-splitbase")

	t.Run("git.status root-bound", func(t *testing.T) {
		resp := splitBaseCallWithKey(t, s, key, "git.status", map[string]any{})
		text := splitBaseResponseText(t, resp)
		assertSplitBaseNoRefusal(t, resp, text)
		if responseIsError(resp) || !strings.Contains(text, "dirty") {
			t.Fatalf("git.status = %q, want root status", text)
		}
	})
	t.Run("tickets.query root-bound", func(t *testing.T) {
		resp := splitBaseCallWithKey(t, s, key, "tickets.query", map[string]any{"ticket_stem": "260101-feat-splitbase"})
		text := splitBaseResponseText(t, resp)
		assertSplitBaseNoRefusal(t, resp, text)
		if responseIsError(resp) || !strings.Contains(text, "260101-feat-splitbase") {
			t.Fatalf("tickets.query = %q, want the root ticket", text)
		}
	})
	t.Run("worktree.list root-bound", func(t *testing.T) {
		resp := splitBaseCallWithKey(t, s, key, "worktree.list", map[string]any{})
		text := splitBaseResponseText(t, resp)
		assertSplitBaseNoRefusal(t, resp, text)
		if responseIsError(resp) {
			t.Fatalf("worktree.list = %q, want success", text)
		}
	})
	for _, tc := range []struct {
		name, tool string
		args       map[string]any
	}{
		{"exec.shell remote profile", "exec.shell", map[string]any{"cmd": "true", "cwd": "sub", "profile": "lab"}},
		{"exec.run remote profile", "exec.run", map[string]any{"exe": "true", "cwd": "sub", "profile": "lab"}},
		{"exec.locked remote run", "exec.locked", map[string]any{"cmd": "true", "cwd": "sub", "profile": "lab", "mode": "run", "reason": "split-base exemption"}},
	} {
		t.Run(tc.name+" reaches hosted gate", func(t *testing.T) {
			resp := splitBaseCallEnvelope(t, s, key, tc.tool, tc.args)
			text := splitBaseResponseText(t, resp)
			assertSplitBaseNoRefusal(t, resp, text)
			if !strings.Contains(text, "runs only in a session the dashboard hosts") {
				t.Fatalf("remote-profile %s = %q, want the hosted gate (guard passed, handler reached)", tc.tool, text)
			}
		})
	}
}

type splitBaseSpawnHost struct {
	*fakePiAgents
	playbooks []wsagent.AgentPlaybookSpawnRequest
	batches   []wsagent.AgentBatchRequest
}

func (h *splitBaseSpawnHost) AgentSpawnPlaybook(_ wsagent.AgentCaller, req wsagent.AgentPlaybookSpawnRequest, _ wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	h.playbooks = append(h.playbooks, req)
	return wsagent.AgentSpawnResult{Address: "id:kid-pb", Status: wsagent.AgentStarting}, nil
}

func (h *splitBaseSpawnHost) AgentSpawnBatch(caller wsagent.AgentCaller, req wsagent.AgentBatchRequest, _ wsagent.AgentPlaybookRenderer) (wsagent.AgentBatchResult, error) {
	h.record(caller)
	h.batches = append(h.batches, req)
	res := wsagent.AgentBatchResult{}
	for range req.Agents {
		res.Results = append(res.Results, wsagent.AgentBatchItemResult{OK: true, ID: "kid1", Address: "id:kid1", Status: string(wsagent.AgentStarting)})
	}
	return res, nil
}

func TestSplitBaseIntegrationSpawnExemptionsActualDispatch(t *testing.T) {
	host := &splitBaseSpawnHost{fakePiAgents: newFakePiAgents()}
	f := agentLeadFixture(t, wsManifests(), host)
	sub := filepath.Join(f.root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	splitKey := splitBaseMint(t, f.server, f.root, sub)

	resp := splitBaseCallWithKey(t, f.server, splitKey, "agent.spawn", map[string]any{
		"prompt": "split spawn", "tier": "small", "authority": "read-only", "cwd": "sub",
	})
	assertSplitBaseNoRefusal(t, resp, splitBaseResponseText(t, resp))
	if responseIsError(resp) {
		t.Fatalf("agent.spawn = %q", splitBaseResponseText(t, resp))
	}
	host.fakePiAgents.mu.Lock()
	requests := append([]wsagent.AgentSpawnRequest(nil), host.fakePiAgents.agent.requests...)
	host.fakePiAgents.mu.Unlock()
	if len(requests) != 1 || requests[0].Cwd != "sub" {
		t.Fatalf("spawn requests = %+v, want one with relative cwd unchanged", requests)
	}

	resp = splitBaseCallWithKey(t, f.server, splitKey, spawnPlaybookTool, map[string]any{
		"playbook": "probe:small", "prompt": "split playbook", "authority": "read-only", "cwd": "sub",
	})
	assertSplitBaseNoRefusal(t, resp, splitBaseResponseText(t, resp))
	if responseIsError(resp) || len(host.playbooks) != 1 || host.playbooks[0].Cwd != "sub" {
		t.Fatalf("spawn_playbook resp=%q playbooks=%+v", splitBaseResponseText(t, resp), host.playbooks)
	}

	resp = splitBaseCallWithKey(t, f.server, splitKey, spawnBatchTool, map[string]any{
		"agents": []any{map[string]any{"prompt": "split batch", "tier": "small", "authority": "read-only", "cwd": "sub"}},
	})
	assertSplitBaseNoRefusal(t, resp, splitBaseResponseText(t, resp))
	if responseIsError(resp) || len(host.batches) != 1 || len(host.batches[0].Agents) != 1 || host.batches[0].Agents[0].Spawn == nil || host.batches[0].Agents[0].Spawn.Cwd != "sub" {
		t.Fatalf("spawn_batch resp=%q batches=%+v", splitBaseResponseText(t, resp), host.batches)
	}
}

func TestSplitBaseIntegrationRigStudioPackExemptionActual(t *testing.T) {
	setupMailboxTestEnv(t)
	pack := t.TempDir()
	mustWrite(t, pack, "clips-v2/file.txt", "rig-pack\n")
	if err := os.MkdirAll(filepath.Join(pack, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	base := NewServer(pack, "test")
	rigKey, err := base.sessions.mintWithCompanionRoleCwd(pack, roleLead, "", "", CompanionRoleRigStudio, filepath.Join(pack, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	s := hostedStudioServer(t, pack, rigKey, wsagent.BackendWerk, &fakeStudioHost{})

	resp := splitBaseCallWithKey(t, s, rigKey, "fs.read", map[string]any{"path": "clips-v2/file.txt"})
	text := splitBaseResponseText(t, resp)
	assertSplitBaseNoRefusal(t, resp, text)
	if responseIsError(resp) || !strings.Contains(text, "rig-pack") {
		t.Fatalf("rig pack read = %q marker=%q, want pack content", text, resp.splitBaseRefusal)
	}
	resp = splitBaseCallWithKey(t, s, rigKey, "fs.list", map[string]any{"path": "."})
	assertSplitBaseNoRefusal(t, resp, splitBaseResponseText(t, resp))

	body, err := json.Marshal(map[string]any{"name": "fs.read", "arguments": map[string]any{"session_key": rigKey, "path": "clips-v2/file.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	pre := s.preDispatchCheck(context.Background(), request{ID: json.RawMessage("1"), Method: "tools/call", Params: body})
	if pre.splitBaseRefusal != "" {
		t.Fatalf("rig preflight refusal = %q, want exclusion", pre.splitBaseRefusal)
	}
}

// Unknown cwd fails open, same-root spellings stay transparent through
// real dispatch, and an advertised alias name canonicalizes onto the
// same guard with the canonical tool named in the refusal.
func TestSplitBaseIntegrationUnknownSameRootAndAliases(t *testing.T) {
	s, _, root, sub, _, _, _, _, _ := splitBaseIntegrationFixture(t)

	t.Run("unknown explicit key fails open", func(t *testing.T) {
		resp := splitBaseCallWithKey(t, s, "never-minted-key", "fs.read", map[string]any{"path": "file.txt"})
		text := splitBaseResponseText(t, resp)
		assertSplitBaseNoRefusal(t, resp, text)
		if !strings.Contains(text, "unknown_session") {
			t.Fatalf("unknown-key read = %q, want unknown_session from the handler", text)
		}
	})

	variants := []struct {
		name string
		cwd  func() (string, bool)
	}{
		{"empty cwd", func() (string, bool) { return "", true }},
		{"same root", func() (string, bool) { return root, true }},
		{"trailing separator", func() (string, bool) { return root + string(filepath.Separator), true }},
		{"dot segment", func() (string, bool) { return filepath.Join(root, "."), true }},
		{"symlink alias", func() (string, bool) {
			link := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-link")
			if err := os.Symlink(root, link); err != nil {
				return "", false
			}
			return link, true
		}},
	}
	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			cwd, ok := tc.cwd()
			if !ok {
				t.Skip("symlink unavailable")
			}
			key := splitBaseMint(t, s, root, cwd)
			resp := splitBaseCallWithKey(t, s, key, "fs.read", map[string]any{"path": filepath.Join("sub", "file.txt")})
			text := splitBaseResponseText(t, resp)
			assertSplitBaseNoRefusal(t, resp, text)
			if responseIsError(resp) || !strings.Contains(text, "split-base-fixture") {
				t.Fatalf("transparent relative read = %q, want fixture content", text)
			}
		})
	}

	t.Run("same-root relative exec resolves under root", func(t *testing.T) {
		sameKey := splitBaseMint(t, s, root, root)
		args := splitBaseHelperArgs("ran-same.txt")
		args["working_dir"] = "sub"
		resp := splitBaseCallWithKey(t, s, sameKey, "exec.spawn", args)
		assertSplitBaseNoRefusal(t, resp, splitBaseResponseText(t, resp))
		if responseIsError(resp) {
			t.Fatalf("same-root legacy spawn = %q", splitBaseResponseText(t, resp))
		}
		if _, err := os.Stat(filepath.Join(sub, "ran-same.txt")); err != nil {
			t.Fatalf("same-root relative working_dir marker missing in sub: %v", err)
		}
	})

	t.Run("advertised alias canonicalizes", func(t *testing.T) {
		table, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, []string{"fs.read", "exec.shell"})
		if err != nil {
			t.Fatal(err)
		}
		s.descriptor.aliases = table
		adv := s.connectionDescriptor().aliases.advertised("fs.read")
		if adv != "fs_read" {
			t.Fatalf("advertised = %q, want fs_read", adv)
		}
		splitKey := splitBaseMint(t, s, root, sub)
		resp := splitBaseCallWithKey(t, s, splitKey, adv, map[string]any{"path": "file.txt"})
		assertSplitBaseExactRefusal(t, s, splitKey, resp, "fs.read", "path")
		resp = splitBaseCallEnvelope(t, s, splitKey, adv, map[string]any{"path": "file.txt"})
		assertSplitBaseExactRefusal(t, s, splitKey, resp, "fs.read", "path")
	})

}
