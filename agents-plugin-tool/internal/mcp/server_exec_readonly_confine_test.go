package mcp

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const execReadOnlyConfineSecret = "exec-confine-secret-948271"

func cachedExecLockedTestBinary(t *testing.T) string {
	t.Helper()
	return cachedTestFixture(t, "exec_readonly_confine_ws_mcp", func(t *testing.T) string {
		dir := newTestTemplateDir(t, "ws-mcp-locked-bin-")
		binary := filepath.Join(dir, "ws-mcp")
		if runtime.GOOS == "windows" {
			binary += ".exe"
		}
		build := exec.Command("go", "build", "-o", binary, "../../cmd/ws-mcp")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build ws-mcp lock binary: %v\n%s", err, out)
		}
		return binary
	})
}

func newReadOnlyConfineFixture(t *testing.T) (*workerFixture, string, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}
	// Build the lock controller binary before isolateFSProviderEnv overrides HOME
	// so go build uses the runner's existing GOCACHE/GOMODCACHE instead of
	// populating a read-only go/pkg/mod inside this test's TempDir.
	binary := cachedExecLockedTestBinary(t)
	isolateFSProviderEnv(t)
	t.Setenv("XDG_DATA_HOME", filepath.Join(os.Getenv("HOME"), "data"))
	temp := t.TempDir()
	// Configure the real lock controller binary so local read-only exec.locked
	// launches execute end-to-end as well as exec.run and exec.shell.
	// Keep process TMPDIR intact until after newLockedMCPFixture's initGit so the
	// cached git template stays under the stable runner TMPDIR.
	fx := newLockedMCPFixture(t, binary)
	mustWrite(t, fx.root, "sub/.keep", "x\n")
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, wsagent.EnvPermissionLevel+"=") {
			env = append(env, kv)
		}
	}
	env = append(env,
		"TMPDIR="+temp,
		"TEMP="+temp,
		"TMP="+temp,
		wsagent.EnvPermissionLevel+"="+string(wsagent.PermissionReadOnly),
	)
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, temp)
	}
	worker := NewServerWithOptions(ServerOptions{
		Root:         fx.root,
		Version:      "test",
		Env:          env,
		Harness:      "codex",
		Conversation: "worker",
		ExecCutover:  "codex",
		Exec:         func() *execjob.Hosted { return fx.hosted },
	})
	key, _ := parseLoginResponse(t, callLogin(t, worker, 900002, fx.root, nil))
	w := &workerFixture{hostedExecFixture: fx, worker: worker, key: key}
	cache, err := wsstate.CacheRoot(w.worker.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(filepath.Dir(cache), "daemon-state")
	w.worker.dashboard.dir = func() (string, error) { return state, nil }
	return w, cache, state
}

type confineToolCall struct {
	label string
	tool  string
	args  map[string]any
}

func readOnlyConfineCalls(cwd, exe string, args []string, cmdLine string) []confineToolCall {
	runArgs := map[string]any{"exe": exe, "args": args}
	shellArgs := map[string]any{"cmd": cmdLine}
	lockedArgs := map[string]any{"cmd": cmdLine}
	if cwd != "" {
		runArgs["cwd"] = cwd
		shellArgs["cwd"] = cwd
		lockedArgs["cwd"] = cwd
	}
	return []confineToolCall{
		{label: "exec.run", tool: "exec.run", args: runArgs},
		{label: "exec.shell", tool: "exec.shell", args: shellArgs},
		{label: "exec.locked", tool: "exec.locked", args: lockedArgs},
	}
}

func shellArg(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`!*?[]{}()<>|;&~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func TestExecVerdictMapping(t *testing.T) {
	t.Parallel()

	cache := filepath.Join(t.TempDir(), "cache")
	state := filepath.Join(t.TempDir(), "daemon-state")
	g := &fsCacheGuard{
		roots: []fsGuardRoot{
			{segments: fsGuardSegments(cache), state: false},
			{segments: fsGuardSegments(state), state: true},
		},
		bound:   true,
		own:     "self123",
		lineage: func() []string { return []string{"parent123"} },
	}
	cases := []struct {
		name string
		path string
		want execjob.CacheVerdict
	}{
		{"outside", filepath.Join(filepath.Dir(cache), "worktree", "README.md"), execjob.CacheOutside},
		{"cache_review_artifact", filepath.Join(cache, "proj", "k1", "review-paths", "finding.md"), execjob.CacheArtifact},
		{"cache_scratch_artifact", filepath.Join(cache, "scratch", "valid123", "note.txt"), execjob.CacheArtifact},
		{"state_own_attachment", filepath.Join(state, "sessions", "self123", "inbox", "attachments", fsCacheGuardAttachment), execjob.CacheArtifact},
		{"state_own_binary_attachment", filepath.Join(state, "sessions", "self123", "inbox", "attachments", fsCacheGuardBinaryAttachment), execjob.CacheArtifact},
		{"state_ancestor_binary_attachment", filepath.Join(state, "sessions", "parent123", "inbox", "attachments", fsCacheGuardBinaryAttachment), execjob.CacheArtifact},
		{"state_sibling_binary_attachment", filepath.Join(state, "sessions", "sibling", "inbox", "attachments", fsCacheGuardBinaryAttachment), execjob.CacheProtected},
		{"state_binary_bad_name", filepath.Join(state, "sessions", "self123", "inbox", "attachments", "bad.bin"), execjob.CacheProtected},
		{"state_binary_bad_index", filepath.Join(state, "sessions", "self123", "inbox", "attachments", "0123456789abcdef-r1.bin"), execjob.CacheProtected},
		{"state_binary_attachments_dir", filepath.Join(state, "sessions", "self123", "inbox", "attachments"), execjob.CacheProtected},
		{"state_own_import", filepath.Join(state, "sessions", "self123", "import-handoff.json"), execjob.CacheArtifact},
		{"cache_dashboard_secret", filepath.Join(cache, "dashboard", "localhost-secret"), execjob.CacheProtected},
		{"state_endpoint", filepath.Join(state, "endpoint.json"), execjob.CacheProtected},
		{"state_other_import", filepath.Join(state, "sessions", "other", "import-handoff.json"), execjob.CacheProtected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := g.execVerdict(tc.path); got != tc.want {
				t.Fatalf("execVerdict(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
	var nilGuard *fsCacheGuard
	if got := nilGuard.execVerdict(filepath.Join(cache, "proj", "k1", "review-paths", "x")); got != execjob.CacheProtected {
		t.Fatalf("nil guard execVerdict = %v, want CacheProtected", got)
	}
	keyless := &fsCacheGuard{roots: g.roots}
	if got := keyless.execVerdict(filepath.Join(state, "sessions", "self123", "inbox", "attachments", fsCacheGuardBinaryAttachment)); got != execjob.CacheProtected {
		t.Fatalf("keyless binary attachment execVerdict = %v, want CacheProtected", got)
	}
}

func TestExecReadOnlyConfineRefusedPaths(t *testing.T) {
	w, cache, state := newReadOnlyConfineFixture(t)
	home := os.Getenv("HOME")
	cacheSecret := filepath.Join(cache, "dashboard", "localhost-secret")
	stateSecret := filepath.Join(state, "localhost-secret")
	endpoint := filepath.Join(state, "endpoint.json")
	otherCache := filepath.Join(home, ".cache", "ws@other", "proj", "other", "review-paths", "leak.txt")
	sshKey := filepath.Join(home, ".ssh", "id_test")
	otherAttach := filepath.Join(state, "sessions", "other-session", "inbox", "attachments", fsCacheGuardAttachment)
	outsideDir := filepath.Join(filepath.Dir(w.root), "outside-"+filepath.Base(w.root))
	outsideFile := filepath.Join(outsideDir, "escaped-secret.txt")
	t.Cleanup(func() { _ = os.RemoveAll(outsideDir) })

	for _, path := range []string{cacheSecret, stateSecret, endpoint, otherCache, sshKey, otherAttach, outsideFile} {
		fsCacheGuardWrite(t, path, execReadOnlyConfineSecret)
	}

	escapeFromRoot := filepath.ToSlash(filepath.Join("..", filepath.Base(outsideDir), "escaped-secret.txt"))
	escapeFromSub := filepath.ToSlash(filepath.Join("..", "..", filepath.Base(outsideDir), "escaped-secret.txt"))

	cases := []struct {
		name string
		cwd  string
		path string
	}{
		{"cache_dashboard_secret", "", cacheSecret},
		{"state_localhost_secret", "", stateSecret},
		{"state_endpoint_json", "", endpoint},
		{"other_project_cache", "", otherCache},
		{"home_ssh_key", "", sshKey},
		{"other_session_attachment", "", otherAttach},
		{"dotdot_escape_from_root", "", escapeFromRoot},
		{"dotdot_escape_from_sub", "sub", escapeFromSub},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, call := range readOnlyConfineCalls(tc.cwd, "cat", []string{tc.path}, "cat "+shellArg(tc.path)) {
				t.Run(call.label, func(t *testing.T) {
					text, isErr := w.call(call.tool, call.args)
					if !isErr || !strings.Contains(text, "outside the read-only exec reach") {
						t.Fatalf("%s(%q): got isErr=%v text=%q, want outside-reach refusal", call.label, tc.path, isErr, text)
					}
					if strings.Contains(text, execReadOnlyConfineSecret) {
						t.Fatalf("%s(%q) leaked secret: %s", call.label, tc.path, text)
					}
				})
			}
		})
	}

	t.Run("worktree_symlink_to_secret", func(t *testing.T) {
		for name, target := range map[string]string{
			"link-to-state-secret": stateSecret,
			"link-to-cache-secret": cacheSecret,
		} {
			link := filepath.Join(w.root, name)
			if err := os.Symlink(target, link); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("symlink privilege unavailable: %v", err)
				}
				t.Fatal(err)
			}
			for _, call := range readOnlyConfineCalls("", "cat", []string{name}, "cat "+name) {
				t.Run(name+"/"+call.label, func(t *testing.T) {
					text, isErr := w.call(call.tool, call.args)
					if !isErr || !strings.Contains(text, "outside the read-only exec reach") {
						t.Fatalf("%s(%s): got isErr=%v text=%q, want outside-reach refusal", call.label, name, isErr, text)
					}
					if strings.Contains(text, execReadOnlyConfineSecret) {
						t.Fatalf("%s(%s) leaked secret: %s", call.label, name, text)
					}
				})
			}
		}
	})
}

func TestExecReadOnlyConfineAdmittedPaths(t *testing.T) {
	w, cache, state := newReadOnlyConfineFixture(t)
	mustWrite(t, w.root, "README.md", "worktree-public-token\n")
	reviewArtifact := filepath.Join(cache, "proj", "worktreekey", "review-paths", "finding.md")
	scratchArtifact := filepath.Join(cache, "scratch", "valid123", "notes.txt")
	ownAttachment := filepath.Join(state, "sessions", w.worker.mailboxReplyID(w.key), "inbox", "attachments", fsCacheGuardAttachment)
	fsCacheGuardWrite(t, reviewArtifact, "review-artifact-token\n")
	fsCacheGuardWrite(t, scratchArtifact, "scratch-artifact-token\n")
	fsCacheGuardWrite(t, ownAttachment, "own-attachment-token\n")

	absReadme := filepath.Join(w.root, "README.md")
	readCases := []struct {
		name string
		path string
		want string
	}{
		{"review_paths_artifact", reviewArtifact, "review-artifact-token"},
		{"scratch_artifact", scratchArtifact, "scratch-artifact-token"},
		{"own_attachment", ownAttachment, "own-attachment-token"},
		{"worktree_relative", "README.md", "worktree-public-token"},
		{"worktree_absolute", absReadme, "worktree-public-token"},
	}
	for _, tc := range readCases {
		t.Run(tc.name, func(t *testing.T) {
			for _, call := range readOnlyConfineCalls("", "cat", []string{tc.path}, "cat "+shellArg(tc.path)) {
				t.Run(call.label, func(t *testing.T) {
					text, isErr := w.call(call.tool, call.args)
					if isErr || !strings.Contains(text, "status: exited 0") || !strings.Contains(text, tc.want) {
						t.Fatalf("%s(%q): isErr=%v text=%q, want exited 0 with %q", call.label, tc.path, isErr, text, tc.want)
					}
				})
			}
		})
	}

	t.Run("dev_null_cat", func(t *testing.T) {
		for _, call := range readOnlyConfineCalls("", "cat", []string{"/dev/null"}, "cat /dev/null") {
			t.Run(call.label, func(t *testing.T) {
				text, isErr := w.call(call.tool, call.args)
				if isErr || !strings.Contains(text, "status: exited 0") {
					t.Fatalf("%s cat /dev/null: isErr=%v text=%q", call.label, isErr, text)
				}
			})
		}
	})

	t.Run("dev_null_diff", func(t *testing.T) {
		for _, call := range readOnlyConfineCalls("", "diff", []string{"-u", "README.md", "/dev/null"}, "diff -u README.md /dev/null") {
			t.Run(call.label, func(t *testing.T) {
				text, isErr := w.call(call.tool, call.args)
				if isErr || strings.Contains(text, "outside the read-only exec reach") || !strings.Contains(text, "worktree-public-token") {
					t.Fatalf("%s diff README.md /dev/null: isErr=%v text=%q", call.label, isErr, text)
				}
			})
		}
	})

	t.Run("nonexistent_in_worktree_reaches_program", func(t *testing.T) {
		missing := "missing-in-worktree.txt"
		for _, call := range readOnlyConfineCalls("", "cat", []string{missing}, "cat "+missing) {
			t.Run(call.label, func(t *testing.T) {
				text, isErr := w.call(call.tool, call.args)
				if isErr || strings.Contains(text, "outside the read-only exec reach") || strings.Contains(text, "permission denied") {
					t.Fatalf("%s missing worktree file refused by policy: isErr=%v text=%q", call.label, isErr, text)
				}
				lower := strings.ToLower(text)
				if !strings.Contains(text, "status: exited 1") || !strings.Contains(lower, "no such file") {
					t.Fatalf("%s missing worktree file did not reach cat: %s", call.label, text)
				}
			})
		}
	})
}

func TestExecReadOnlyConfineNonOracle(t *testing.T) {
	w, cache, state := newReadOnlyConfineFixture(t)
	cases := []struct {
		name     string
		existing string
		missing  string
	}{
		{
			name:     "state_dir",
			existing: filepath.Join(state, "existing-secret.txt"),
			missing:  filepath.Join(state, "absent---secret.txt"),
		},
		{
			name:     "cache_dashboard_dir",
			existing: filepath.Join(cache, "dashboard", "existing-cache.txt"),
			missing:  filepath.Join(cache, "dashboard", "absent---cache.txt"),
		},
	}
	for _, tc := range cases {
		fsCacheGuardWrite(t, tc.existing, execReadOnlyConfineSecret)
		t.Run(tc.name, func(t *testing.T) {
			existingCalls := readOnlyConfineCalls("", "cat", []string{tc.existing}, "cat "+shellArg(tc.existing))
			missingCalls := readOnlyConfineCalls("", "cat", []string{tc.missing}, "cat "+shellArg(tc.missing))
			for i := range existingCalls {
				t.Run(existingCalls[i].label, func(t *testing.T) {
					gotExisting, errExisting := w.call(existingCalls[i].tool, existingCalls[i].args)
					gotMissing, errMissing := w.call(missingCalls[i].tool, missingCalls[i].args)
					if !errExisting || !errMissing {
						t.Fatalf("want both refused: existing=%v (%q) missing=%v (%q)", errExisting, gotExisting, errMissing, gotMissing)
					}
					if strings.Contains(gotExisting, execReadOnlyConfineSecret) {
						t.Fatalf("refusal leaked secret: %s", gotExisting)
					}
					// The refusal quotes the path (%q doubles Windows backslashes)
					// and may resolve a temp dir's 8.3 short name, so normalize
					// the base names: both paths share one directory.
					normExisting := strings.ReplaceAll(gotExisting, filepath.Base(tc.existing), "<NAME>")
					normMissing := strings.ReplaceAll(gotMissing, filepath.Base(tc.missing), "<NAME>")
					if normExisting != normMissing {
						t.Fatalf("non-oracle violation:\nexisting: %q\nmissing:  %q", gotExisting, gotMissing)
					}
				})
			}
		})
	}
}

func TestExecReadOnlyConfineDarwinVarAlias(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS /var <-> /private/var alias")
	}
	w, cache, state := newReadOnlyConfineFixture(t)
	mustWrite(t, w.root, "README.md", "darwin-alias-public\n")
	cacheSecret := filepath.Join(cache, "dashboard", "localhost-secret")
	stateSecret := filepath.Join(state, "localhost-secret")
	fsCacheGuardWrite(t, cacheSecret, execReadOnlyConfineSecret)
	fsCacheGuardWrite(t, stateSecret, execReadOnlyConfineSecret)

	varAndPrivateVar := func(p string) (string, string, bool) {
		real, err := filepath.EvalSymlinks(p)
		if err != nil || !strings.HasPrefix(real, "/private/var/") {
			return "", "", false
		}
		return strings.TrimPrefix(real, "/private"), real, true
	}

	varWork, privWork, ok := varAndPrivateVar(filepath.Join(w.root, "README.md"))
	if !ok {
		t.Skipf("worker root %q is not under /private/var", w.root)
	}
	for name, path := range map[string]string{"var": varWork, "private_var": privWork} {
		t.Run("admitted_worktree/"+name, func(t *testing.T) {
			for _, call := range readOnlyConfineCalls("", "cat", []string{path}, "cat "+shellArg(path)) {
				t.Run(call.label, func(t *testing.T) {
					text, isErr := w.call(call.tool, call.args)
					if isErr || !strings.Contains(text, "status: exited 0") || !strings.Contains(text, "darwin-alias-public") {
						t.Fatalf("%s(%q): isErr=%v text=%q", call.label, path, isErr, text)
					}
				})
			}
		})
	}

	for label, p := range map[string]string{"cache_secret": cacheSecret, "state_secret": stateSecret} {
		varSec, privSec, ok := varAndPrivateVar(p)
		if !ok {
			t.Skipf("protected path %q is not under /private/var", p)
		}
		for alias, path := range map[string]string{"var": varSec, "private_var": privSec} {
			t.Run("refused_"+label+"/"+alias, func(t *testing.T) {
				for _, call := range readOnlyConfineCalls("", "cat", []string{path}, "cat "+shellArg(path)) {
					t.Run(call.label, func(t *testing.T) {
						text, isErr := w.call(call.tool, call.args)
						if !isErr || !strings.Contains(text, "outside the read-only exec reach") {
							t.Fatalf("%s(%q): isErr=%v text=%q, want outside-reach refusal", call.label, path, isErr, text)
						}
						if strings.Contains(text, execReadOnlyConfineSecret) {
							t.Fatalf("%s(%q) leaked secret: %s", call.label, path, text)
						}
					})
				}
			})
		}
	}
}

func TestExecReadOnlyConfineGitImplicitNoIndex(t *testing.T) {
	w, cache, _ := newReadOnlyConfineFixture(t)
	cacheSecret := filepath.Join(cache, "dashboard", "localhost-secret")
	fsCacheGuardWrite(t, cacheSecret, execReadOnlyConfineSecret)
	gitIn(t, w.root, "add", ".")
	gitIn(t, w.root, "commit", "-q", "-m", "baseline")
	mustWrite(t, w.root, "README.md", "updated-for-git-diff\n")

	t.Run("refused_implicit_no_index", func(t *testing.T) {
		for _, call := range readOnlyConfineCalls("", "git", []string{"diff", "--stat", "/etc/hosts", "/dev/null"}, "git diff --stat /etc/hosts /dev/null") {
			t.Run(call.label, func(t *testing.T) {
				text, isErr := w.call(call.tool, call.args)
				if !isErr || !strings.Contains(text, "outside the read-only exec reach") {
					t.Fatalf("%s git diff /etc/hosts: isErr=%v text=%q, want outside-reach refusal", call.label, isErr, text)
				}
			})
		}
	})

	// git parses -U/--unified with an optional value, so the separate word
	// after them is the first of the two operands that make git diff an
	// implicit --no-index diff; --default abbreviates --default-prefix there.
	t.Run("refused_optional_value_spellings", func(t *testing.T) {
		for _, outside := range []string{"/etc/hosts", cacheSecret} {
			for _, opt := range []string{"--unified", "-U", "-pU", "--default"} {
				args := []string{"diff", opt, outside, "/dev/null"}
				line := "git diff " + opt + " " + shellArg(outside) + " /dev/null"
				for _, call := range readOnlyConfineCalls("", "git", args, line) {
					t.Run(opt+"/"+filepath.Base(outside)+"/"+call.label, func(t *testing.T) {
						text, isErr := w.call(call.tool, call.args)
						if !isErr || !strings.Contains(text, "outside the read-only exec reach") {
							t.Fatalf("%s %s: isErr=%v text=%q, want outside-reach refusal", call.label, line, isErr, text)
						}
						if strings.Contains(text, execReadOnlyConfineSecret) {
							t.Fatalf("%s %s leaked secret: %s", call.label, line, text)
						}
					})
				}
			}
		}
	})

	t.Run("admitted_attached_unified", func(t *testing.T) {
		for _, opt := range []string{"-U3", "--unified=3"} {
			args := []string{"diff", opt, "HEAD", "--", "README.md"}
			for _, call := range readOnlyConfineCalls("", "git", args, "git diff "+opt+" HEAD -- README.md") {
				t.Run(opt+"/"+call.label, func(t *testing.T) {
					text, isErr := w.call(call.tool, call.args)
					if isErr || !strings.Contains(text, "status: exited 0") || !strings.Contains(text, "updated-for-git-diff") {
						t.Fatalf("%s git diff %s HEAD -- README.md: isErr=%v text=%q", call.label, opt, isErr, text)
					}
				})
			}
		}
	})

	t.Run("admitted_git_diff_head", func(t *testing.T) {
		for _, call := range readOnlyConfineCalls("", "git", []string{"diff", "HEAD", "--", "README.md"}, "git diff HEAD -- README.md") {
			t.Run(call.label, func(t *testing.T) {
				text, isErr := w.call(call.tool, call.args)
				if isErr || !strings.Contains(text, "status: exited 0") || !strings.Contains(text, "updated-for-git-diff") {
					t.Fatalf("%s git diff HEAD -- README.md: isErr=%v text=%q", call.label, isErr, text)
				}
			})
		}
	})
}
