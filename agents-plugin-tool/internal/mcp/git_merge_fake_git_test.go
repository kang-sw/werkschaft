package mcp

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

// fakeMergeExitOne creates the concrete *exec.ExitError production inspects.
// os.ProcessState has no portable public constructor; obtain it once per binary
// using a repository-independent command, never by falling through from RunGit.
var fakeMergeExitOne = sync.OnceValues(func() (*exec.ExitError, error) {
	err := exec.Command("git", "check-ref-format", "invalid..ref").Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return nil, errors.New("git check-ref-format must produce exit code 1")
	}
	return exit, nil
})

// fakeMergeGit scripts exact argv, with mutable state and per-command occurrence
// hooks. Unknown commands fail the test: there is no real-Git fallback. Counts
// are explicit answers for exact revision arguments, not a fake graph algorithm.
// The real-Git integration subset in git_merge_test.go owns graph semantics.
type fakeMergeGit struct {
	t                              *testing.T
	root, branch, head, originHead string
	refs                           map[string]string
	commits                        map[string]bool
	status, mergeHead, worktrees   string
	scripts                        map[string]func() ([]byte, error)
	hooks                          map[string]func(int)
	occurrences                    map[string]int
	calls                          [][]string
	exitOne                        *exec.ExitError
	allowSwitch                    bool
}

func fakeMergeKey(args ...string) string { return strings.Join(args, "\x00") }

func newFakeMergeGit(t *testing.T, target string) (string, string, *fakeMergeGit) {
	t.Helper()
	exitOne, err := fakeMergeExitOne()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir() // Policy and ledger readers still inspect a real directory.
	branch := "impl/" + target + "/test-merge-unit"
	g := &fakeMergeGit{t: t, root: root, branch: branch, head: branch,
		refs: map[string]string{}, commits: map[string]bool{},
		scripts: map[string]func() ([]byte, error){}, hooks: map[string]func(int){},
		occurrences: map[string]int{}, exitOne: exitOne}
	g.setRef(target, strings.Repeat("1", 40))
	g.setRef(branch, strings.Repeat("2", 40))
	// Track fallback must inspect both candidates, including an absent one.
	for _, name := range []string{"main", "master"} {
		g.script(func() ([]byte, error) { return g.refOutput(name) }, "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	}
	g.script(func() ([]byte, error) {
		if g.head == "" {
			return nil, g.exitOne
		}
		return []byte("refs/heads/" + g.head + "\n"), nil
	}, "symbolic-ref", "--quiet", "HEAD")
	g.script(func() ([]byte, error) {
		if g.head == "" {
			return nil, g.exitOne
		}
		return []byte(g.head + "\n"), nil
	}, "symbolic-ref", "--quiet", "--short", "HEAD")
	g.script(func() ([]byte, error) {
		if g.originHead == "" {
			return nil, g.exitOne
		}
		return []byte("origin/" + g.originHead + "\n"), nil
	}, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	g.script(func() ([]byte, error) { return []byte(g.status), nil }, "--no-optional-locks", "status", "--porcelain=v1", "--untracked-files=all")
	g.script(func() ([]byte, error) {
		if g.mergeHead == "" {
			return nil, g.exitOne
		}
		return []byte(g.mergeHead + "\n"), nil
	}, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	g.script(func() ([]byte, error) { return []byte(g.worktrees), nil }, "worktree", "list", "--porcelain")
	g.reply(root+"\n", nil, "rev-parse", "--show-toplevel")
	g.reply("", g.exitOne, "config", "--get-regexp", `^(extensions\.partialclone|remote\..*\.promisor)$`)
	g.script(func() ([]byte, error) {
		g.head = target
		return nil, nil
	}, "switch", "--no-guess", "--", target)
	g.candidateCounts(target, "1")
	t.Cleanup(func() {
		for _, args := range g.calls {
			if isGitMergeArgs(args) || (!g.allowSwitch && args[0] == "switch") {
				t.Errorf("refusal attempted mutation: git %q", args)
			}
		}
	})
	return root, branch, g
}

func (g *fakeMergeGit) script(fn func() ([]byte, error), args ...string) {
	g.scripts[fakeMergeKey(args...)] = fn
}

func (g *fakeMergeGit) reply(out string, err error, args ...string) {
	g.script(func() ([]byte, error) { return []byte(out), err }, args...)
}

func (g *fakeMergeGit) refOutput(name string) ([]byte, error) {
	if oid := g.refs[name]; oid != "" {
		return []byte(oid + "\n"), nil
	}
	return []byte("fatal: missing exact local ref refs/heads/" + name), g.exitOne
}

func (g *fakeMergeGit) setRef(name, oid string) {
	g.refs[name] = oid
	g.reply("", nil, "check-ref-format", "refs/heads/"+name)
	g.script(func() ([]byte, error) { return g.refOutput(name) }, "show-ref", "--verify", "--hash", "refs/heads/"+name)
	if oid != "" {
		g.commits[oid] = true
		g.script(func() ([]byte, error) {
			if !g.commits[oid] {
				return nil, g.exitOne
			}
			return []byte(oid + "\n"), nil
		}, "rev-parse", "--verify", oid+"^{commit}")
		// These fixtures have no ledger committed at the target. This is the
		// real fixture's CheckpointMissing path, not an inspection bypass.
		g.reply("fatal: ledger absent", g.exitOne, "show", oid+":ai-docs/.review-ledger.md")
	}
}

func (g *fakeMergeGit) candidateCounts(target, count string) {
	sourceOID, targetOID := g.refs[g.branch], g.refs[target]
	g.reply(count+"\n", nil, "rev-list", "--count", targetOID+".."+sourceOID)
	g.reply(count+"\n", nil, "rev-list", "--count", sourceOID, "^"+targetOID)
}

func (g *fakeMergeGit) RunGit(_ context.Context, root string, args ...string) ([]byte, error) {
	g.t.Helper()
	if root != g.root {
		g.t.Fatalf("fake merge git root=%q, want %q; argv=%q", root, g.root, args)
	}
	g.calls = append(g.calls, append([]string(nil), args...))
	key := fakeMergeKey(args...)
	g.occurrences[key]++
	if hook := g.hooks[key]; hook != nil {
		hook(g.occurrences[key])
	}
	fn, ok := g.scripts[key]
	if !ok {
		g.t.Fatalf("unexpected fake merge git argv: %q (call %d)", args, g.occurrences[key])
	}
	return fn()
}
