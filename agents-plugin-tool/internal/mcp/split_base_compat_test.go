package mcp

import (
	"context"
	"encoding/json"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// Phase 2 step 6 compatibility evidence (261221): the corrective absolute
// retry a split session makes after a refusal must work unchanged against
// a 0.56.0-behavior daemon -- no new sentinel, argument, or schema member
// is required, because the old resolution already accepts absolute paths
// (fsResolvePath / wsfs.Files.ResolvePath) and absolute working
// directories (execjob.ResolveWorkingDirRoots / ResolveWorkingDir). The
// stub below is deliberately not a second Server: it wires those exact
// unchanged resolution entry points the way the 0.56 handlers did, so a
// future change to any of them is caught here rather than silently
// breaking the new-client -> old-daemon retry.

// TestSplitBaseCompatHelperProcess is the child-process fixture for the
// exec actual-effect tests. It runs only when a parent test launches this
// test binary with SPLITBASE_COMPAT_HELPER=1; it writes its marker into
// its own working directory (a bare basename, so the file's location
// proves where the process ran) and prints that directory.
func TestSplitBaseCompatHelperProcess(t *testing.T) {
	t.Parallel()
	if os.Getenv("SPLITBASE_COMPAT_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, arg := range args {
		if arg == "--" && i+1 < len(args) {
			name := args[i+1]
			wd, _ := os.Getwd()
			if name != "" && filepath.Base(name) == name {
				_ = os.WriteFile(name, []byte("ran\ncwd="+wd+"\n"), 0o644)
			}
			_, _ = os.Stdout.WriteString(wd + "\n")
			os.Exit(0)
		}
	}
	os.Exit(2)
}

// splitBase056Stub is the 0.56.0-behavior daemon surface for one split
// session (root A, launch cwd B): reads resolve absolute paths as given
// and relative paths under A (fsResolvePath), writes resolve relative
// paths under B (wsfs.Files.ResolvePath) confined to A plus the granted
// extra root, and exec working directories resolve through
// execjob.ResolveWorkingDirRoots with the granted roots as reach.
type splitBase056Stub struct {
	root, cwd string
	extra     []string
}

func (st splitBase056Stub) read(absOrRel string) ([]byte, error) {
	return os.ReadFile(fsResolvePath(st.root, absOrRel))
}

func (st splitBase056Stub) resolveWrite(path string) (*wsfs.Files, string, error) {
	files := &wsfs.Files{Root: st.root, Cwd: st.cwd, Authority: wsfs.AuthorityWorkdirWrite, ExtraWriteRoots: st.extra}
	resolved, err := files.ResolvePath(path)
	return files, resolved, err
}

func (st splitBase056Stub) resolveExecCwd(cwd string) (string, error) {
	return execjob.ResolveWorkingDirRoots(st.root, st.extra, cwd)
}

func splitBaseParseRefusalBases(t *testing.T, text string) (root, cwd string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(line, "session root: "); ok {
			root = rest
		}
		if rest, ok := strings.CutPrefix(line, "cwd: "); ok {
			cwd = rest
		}
	}
	if root == "" || cwd == "" {
		t.Fatalf("refusal %q does not name both bases", text)
	}
	return root, cwd
}

func TestSplitBaseCompatAbsoluteRetryOn056Resolution(t *testing.T) {
	s, key, root, sub, plain, _, gitDir, _, _ := splitBaseIntegrationFixture(t)

	// The remedy is self-contained: the bases named in the new daemon's
	// refusal are everything the old-daemon retry needs.
	resp := splitBaseCallWithKey(t, s, key, "fs.read", map[string]any{"path": "file.txt"})
	refusal := splitBaseResponseText(t, resp)
	wantRoot, wantCwd := splitBaseParseRefusalBases(t, refusal)
	if wantRoot != root || wantCwd != sub {
		t.Fatalf("refusal bases = %q / %q, want %q / %q", wantRoot, wantCwd, root, sub)
	}

	shapes := []struct {
		name, base, fileText string
	}{
		{"subdir", sub, "split-base-fixture\n"},
		{"external-plain", plain, "external-plain\n"},
		{"external-git", gitDir, "external-git\n"},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			canonBase := splitBaseCanonDir(t, shape.base)
			stub := splitBase056Stub{root: root, cwd: shape.base}
			if shape.base != sub {
				stub.extra = []string{canonBase}
			}
			absFile := filepath.Join(shape.base, "file.txt")
			data, err := stub.read(absFile)
			if err != nil || string(data) != shape.fileText {
				t.Fatalf("056 stub absolute read = %q %v, want %q", data, err, shape.fileText)
			}
			// The silent wrong-base fallback the refusal exists to
			// prevent: the same relative name under the root does
			// not read the shape's file.
			if _, relErr := stub.read("file.txt"); relErr == nil && shape.base != root {
				if relData, _ := stub.read("file.txt"); string(relData) == shape.fileText {
					t.Fatalf("056 stub relative read hit the cwd file; want the root base")
				}
			}

			files, resolved, err := stub.resolveWrite(filepath.Join(shape.base, "056-"+shape.name+".txt"))
			if err != nil || resolved != filepath.Join(shape.base, "056-"+shape.name+".txt") {
				t.Fatalf("056 resolveWrite = %q %v", resolved, err)
			}
			raw, err := json.Marshal(map[string]any{"path": resolved, "content": "landed-056\n"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := files.Write(context.Background(), raw); err != nil {
				t.Fatalf("056 stub write: %v", err)
			}
			if data, err := os.ReadFile(resolved); err != nil || string(data) != "landed-056\n" {
				t.Fatalf("056 stub write target = %q %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(root, "056-"+shape.name+".txt")); !os.IsNotExist(err) && shape.base != root {
				t.Fatalf("056 stub write also landed in the root (err=%v)", err)
			}

			editTarget := filepath.Join(shape.base, "edit.txt")
			rawEdit, err := json.Marshal(map[string]any{
				"path":  editTarget,
				"edits": []map[string]string{{"oldText": "old", "newText": "new"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := files.Edit(context.Background(), rawEdit); err != nil {
				t.Fatalf("056 stub edit: %v", err)
			}
			if data, err := os.ReadFile(editTarget); err != nil || string(data) != "new\n" {
				t.Fatalf("056 stub edit target = %q %v", data, err)
			}

			resolvedCwd, err := stub.resolveExecCwd(shape.base)
			if err != nil {
				t.Fatalf("056 resolveExecCwd: %v", err)
			}
			cmd := osexec.Command(os.Args[0], "-test.run=TestSplitBaseCompatHelperProcess", "--", "ran-056.txt")
			cmd.Dir = resolvedCwd
			cmd.Env = append(os.Environ(), "SPLITBASE_COMPAT_HELPER=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("056 exec helper in %s: %v %s", resolvedCwd, err, out)
			}
			if _, err := os.Stat(filepath.Join(shape.base, "ran-056.txt")); err != nil {
				t.Fatalf("056 exec helper marker missing in %s: %v", shape.base, err)
			}
		})
	}

	// Legacy resolution is unchanged too: inside-root absolute working
	// directories resolve, external ones stay refused by the handler (the
	// guard does not widen legacy exec.spawn/legacy shell reach).
	if got, err := execjob.ResolveWorkingDir(root, sub); err != nil || got != splitBaseCanonDir(t, sub) {
		t.Fatalf("legacy ResolveWorkingDir inside = %q %v", got, err)
	}
	if _, err := execjob.ResolveWorkingDir(root, plain); err == nil || !strings.Contains(err.Error(), "must resolve inside") {
		t.Fatalf("legacy ResolveWorkingDir external err = %v, want inside-root refusal", err)
	}
}

// Same-root sessions are the T0 common path in both directions: the
// refusal remedy is never needed, and the unchanged 0.56 resolution of a
// relative path under the (single) base is the file the caller meant.
func TestSplitBaseCompatSameRootRelativeResolutionUnchanged(t *testing.T) {
	s, _, root, _, _, _, _, _, _ := splitBaseIntegrationFixture(t)
	sameKey := splitBaseMint(t, s, root, root)
	resp := splitBaseCallWithKey(t, s, sameKey, "fs.read", map[string]any{"path": filepath.Join("sub", "file.txt")})
	assertSplitBaseNoRefusal(t, resp, splitBaseResponseText(t, resp))
	if data, err := os.ReadFile(fsResolvePath(root, filepath.Join("sub", "file.txt"))); err != nil || string(data) != "split-base-fixture\n" {
		t.Fatalf("056 same-root resolution = %q %v", data, err)
	}
}

// Matrix item 17: an absolute fs.write under a foreign key is accepted
// exactly as before the foreign-key write guard (no new argument needed).
func TestSplitBaseCompatAbsoluteWriteUnderForeignKeyUnchanged(t *testing.T) {
	s, _, _, _, plain, _, _, _, rec := splitBaseIntegrationFixture(t)
	plainKey := splitBaseMint(t, s, plain, plain)
	target := filepath.Join(plain, "compat-foreign.txt")
	if out, failed := rawCorrelatedToolCall(t, s, "fs.write", "compat-foreign-abs", map[string]any{
		"session_key": plainKey, "path": target, "content": "ok\n",
	}); failed || strings.Contains(out, "foreign session_key") {
		t.Fatalf("absolute foreign-key write = %q failed=%v, want accepted", out, failed)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "ok\n" {
		t.Fatalf("absolute foreign-key write target = %q %v", data, err)
	}
	if rec.record != 1 || rec.approveOutside != 0 {
		t.Fatalf("admission record=%d approveOutside=%d, want 1/0", rec.record, rec.approveOutside)
	}
}
