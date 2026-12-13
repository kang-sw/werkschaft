package mcp

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsgit"
)

type mergePlanGit struct {
	ctx  context.Context
	bin  string
	root string
	env  []string
}

func newMergePlanGit(ctx context.Context, root string, env []string) (mergePlanGit, error) {
	bin, err := wsgit.LookPathEnv("git", env)
	if err != nil {
		return mergePlanGit{}, err
	}
	// The session key binds the checkout even when the caller's shell
	// inherited overrides from another repository or an in-progress hook.
	blocked := strings.Fields("GIT_DIR GIT_COMMON_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_IMPLICIT_WORK_TREE GIT_GRAFT_FILE GIT_REPLACE_REF_BASE GIT_SHALLOW_FILE GIT_PREFIX GIT_ATTR_SOURCE GIT_EXTERNAL_DIFF GIT_CONFIG")
	safe := make([]string, 0, len(env))
	for _, item := range env {
		key, _, _ := strings.Cut(item, "=")
		key = strings.ToUpper(key)
		if strings.HasPrefix(key, "GIT_TRACE") {
			continue
		}
		keep := true
		for _, name := range blocked {
			if key == name {
				keep = false
				break
			}
		}
		if keep {
			safe = append(safe, item)
		}
	}
	safe = append(safe, "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0",
		"GIT_TRACE2=0", "GIT_TRACE2_EVENT=0", "GIT_TRACE2_PERF=0")
	return mergePlanGit{ctx: ctx, bin: bin, root: root, env: safe}, nil
}

func (g mergePlanGit) command(input io.Reader, args ...string) ([]byte, int, error) {
	cmd := wsexec.HideWindow(exec.CommandContext(g.ctx, g.bin, append([]string{"-C", g.root, "-c", "core.fsmonitor=false"}, args...)...))
	cmd.Env, cmd.Stdin = g.env, input
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, 0, nil
	}
	var exit *exec.ExitError
	code := -1
	if errors.As(err, &exit) && g.ctx.Err() == nil {
		code = exit.ExitCode()
	}
	if canceled := g.ctx.Err(); canceled != nil {
		err = canceled
	}
	return out, code, fmt.Errorf("git %s: %w%s", strings.Join(args, " "), err, diagnosticSuffix(stderr.String()))
}

func diagnosticSuffix(stderr string) string {
	if stderr = strings.TrimSpace(stderr); stderr != "" {
		return ": " + stderr
	}
	return ""
}

func (g mergePlanGit) run(args ...string) ([]byte, error) {
	out, _, err := g.command(nil, args...)
	return out, err
}

func (g mergePlanGit) snapshot(req mergePlanRequest) (string, map[string]string, error) {
	target := req.target
	if target == "" {
		out, code, err := g.command(nil, "symbolic-ref", "--quiet", "HEAD")
		if code == 1 {
			return "", nil, fmt.Errorf("HEAD is detached; pass an explicit local target branch")
		}
		if err != nil {
			return "", nil, err
		}
		var ok bool
		target, ok = strings.CutPrefix(strings.TrimSuffix(string(out), "\n"), "refs/heads/")
		if !ok {
			return "", nil, fmt.Errorf("HEAD does not name a local branch; pass an explicit target")
		}
	}
	names := append([]string{target}, req.branches...)
	args := []string{"for-each-ref", "--format=%(refname)%09%(objectname)%09%(objecttype)"}
	requested := map[string]bool{}
	for _, name := range names {
		ref := "refs/heads/" + name
		if requested[ref] {
			continue
		}
		if _, err := g.run("check-ref-format", ref); err != nil {
			return "", nil, fmt.Errorf("invalid local branch %q: %w", name, err)
		}
		requested[ref] = true
		args = append(args, ref)
	}
	out, err := g.run(args...)
	if err != nil {
		return "", nil, err
	}
	refs := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 || !requested[fields[0]] {
			continue
		}
		if !validPlanOID(fields[1]) || fields[2] != "commit" {
			return "", nil, fmt.Errorf("%q does not point to an available commit", fields[0])
		}
		refs[strings.TrimPrefix(fields[0], "refs/heads/")] = fields[1]
	}
	if refs[target] == "" {
		return "", nil, fmt.Errorf("local target branch %q does not exist", target)
	}
	return target, refs, nil
}

func (g mergePlanGit) missingBranchReason(name string) string {
	const localBranchHint = "git.merge_plan requires local branch names (refs/heads/*)"
	if out, code, err := g.command(nil, "rev-parse", "--verify", "--quiet", name+"^{commit}"); err == nil && code == 0 {
		if oid := strings.TrimSpace(string(out)); validPlanOID(oid) {
			if strings.HasPrefix(name, "origin/") {
				return fmt.Sprintf("missing: %s; %q resolves to a remote-tracking ref, not a local branch; create or fetch a local branch for it, then pass that branch name", localBranchHint, name)
			}
			return fmt.Sprintf("missing: %s; %q resolves to a commit, not a local branch; create or fetch a local branch for it, then pass that branch name", localBranchHint, name)
		}
	}
	if strings.HasPrefix(name, "origin/") {
		return fmt.Sprintf("missing: %s; %q looks like a remote-tracking ref; create or fetch a local branch for it, then pass that branch name", localBranchHint, name)
	}
	if looksLikePlanOID(name) {
		return fmt.Sprintf("missing: %s; %q looks like a commit SHA; create or fetch a local branch for it, then pass that branch name", localBranchHint, name)
	}
	return "missing"
}

func looksLikePlanOID(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func validPlanOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (g mergePlanGit) copyObjects(scratch mergePlanGit, tips []string) error {
	// Git refreshes timestamps on matching loose or packed objects in
	// alternates. Import the pinned histories instead of exposing writable
	// repository inodes to the object writer.
	ctx, cancel := context.WithCancel(g.ctx)
	defer cancel()
	pack := wsexec.HideWindow(exec.CommandContext(ctx, g.bin, "-C", g.root, "pack-objects", "--revs", "--stdout", "--quiet"))
	pack.Env = g.env
	pack.Stdin = strings.NewReader(strings.Join(tips, "\n") + "\n")
	var packErr bytes.Buffer
	pack.Stderr = &packErr
	stream, err := pack.StdoutPipe()
	if err != nil {
		return err
	}
	if err := pack.Start(); err != nil {
		return err
	}
	scratch.ctx = ctx
	_, _, indexErr := scratch.command(stream, "index-pack", "--stdin")
	if indexErr != nil {
		cancel()
	}
	if err := pack.Wait(); err != nil && indexErr == nil {
		return fmt.Errorf("pack pinned Git objects: %w%s", err, diagnosticSuffix(packErr.String()))
	}
	if indexErr != nil {
		return fmt.Errorf("import pinned Git objects into scratch: %w%s", indexErr, diagnosticSuffix(packErr.String()))
	}
	return nil
}

func (w *mergePlanWork) mergeBases(left, right string) ([]string, error) {
	key := [2]string{left, right}
	if bases, ok := w.bases[key]; ok {
		return bases, nil
	}
	out, code, err := w.git.command(nil, "merge-base", "--all", left, right)
	if code == 1 && len(out) == 0 {
		return nil, fmt.Errorf("unrelated histories (%s and %s)", left, right)
	}
	if err != nil {
		return nil, err
	}
	bases := strings.Fields(string(out))
	if len(bases) == 0 {
		return nil, fmt.Errorf("Git returned no merge base for %s and %s", left, right)
	}
	for _, oid := range bases {
		if !validPlanOID(oid) {
			return nil, fmt.Errorf("invalid Git merge-base output")
		}
	}
	w.bases[key] = bases
	return bases, nil
}

func (w *mergePlanWork) changedPaths(base, tip string) ([]string, error) {
	key := [2]string{base, tip}
	if paths, ok := w.diffs[key]; ok {
		return paths, nil
	}
	out, err := w.git.run("diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", base, tip, "--")
	if err != nil {
		return nil, err
	}
	paths := nulPlanFields(out)
	sort.Strings(paths)
	w.diffs[key] = paths
	return paths, nil
}

func nulPlanFields(out []byte) []string {
	if len(out) == 0 {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

func (w *mergePlanWork) probe(attr, left, right string) (mergePlanProbe, error) {
	key := mergePlanComparison{left: left, right: right, attr: attr}
	if result, ok := w.probes[key]; ok {
		return result, nil
	}
	if w.drivers.external() {
		if err := w.collectAttributePaths(left, right); err != nil {
			return mergePlanProbe{}, err
		}
		if err := w.checkAttributes(attr); err != nil {
			return mergePlanProbe{}, err
		}
	}
	w.calls++
	out, code, err := w.git.command(nil, "--attr-source="+attr, "-c", "merge.directoryRenames=false", "merge-tree", "--write-tree", "--messages", "--name-only", "-z", left, right)
	if code != 0 && code != 1 {
		return mergePlanProbe{}, fmt.Errorf("merge preview requires Git merge-tree --write-tree with structured output: %w", err)
	}
	result, parseErr := decodeMergePlanProbe(out, code)
	if parseErr != nil {
		return result, fmt.Errorf("%w (Git exit %d: %v)", parseErr, code, err)
	}
	w.probes[key] = result
	return result, nil
}

func decodeMergePlanProbe(out []byte, code int) (mergePlanProbe, error) {
	bad := fmt.Errorf("invalid structured Git merge-tree output")
	fields := nulPlanFields(out)
	if !bytes.HasSuffix(out, []byte{0}) || len(fields) < 2 || !validPlanOID(fields[0]) {
		return mergePlanProbe{}, bad
	}
	result := mergePlanProbe{tree: fields[0]}
	conflicts := map[string]struct{}{}
	fields = fields[1:]
	for len(fields) > 0 && fields[0] != "" {
		conflicts[fields[0]] = struct{}{}
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return result, bad
	}
	fields = fields[1:]
	for len(fields) > 0 {
		n, err := strconv.Atoi(fields[0])
		if err != nil || n < 0 || n > len(fields)-3 {
			return result, bad
		}
		if strings.HasPrefix(fields[n+1], "CONFLICT") {
			for _, path := range fields[1 : n+1] {
				conflicts[path] = struct{}{}
			}
		}
		fields = fields[n+3:]
	}
	if (code == 1) != (len(conflicts) > 0) {
		return result, bad
	}
	result.conflicts = sortedPlanPaths(conflicts)
	return result, nil
}

func (w *mergePlanWork) simulate(left, right, tree string) (string, error) {
	out, err := w.git.run("-c", "user.name=Merge Plan", "-c", "user.email=merge-plan@localhost", "-c", "commit.gpgSign=false",
		"commit-tree", tree, "-p", left, "-p", right, "-m", "Simulated integration")
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(out))
	if !validPlanOID(oid) {
		return "", fmt.Errorf("Git did not return a simulated commit OID")
	}
	return oid, nil
}

func sortedPlanPaths(set map[string]struct{}) []string {
	paths := make([]string, 0, len(set))
	for path := range set {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}
