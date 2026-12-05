package wsledger

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/gitbatch"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// inputRunner is optional: legacy injected runners retain individual writes.
type inputRunner interface {
	RunGitInput(context.Context, string, []byte, ...string) ([]byte, error)
}
type ledgerRunner struct{ wsgit.ExecRunner }

func (r ledgerRunner) RunGitInput(ctx context.Context, root string, input []byte, args ...string) ([]byte, error) {
	inner := r.ExecRunner
	output := inner.Output
	inner.Output = func(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
		cmd.Stdin = bytes.NewReader(input)
		if output != nil {
			return output(ctx, cmd, args)
		}
		return gitbatch.RunOutput(ctx, cmd, args)
	}
	return inner.RunGit(ctx, root, args...)
}

type refUpdate struct {
	ref, oid, old string
	// check distinguishes an expected absent ref (old empty) from no CAS.
	check bool
}

func (g *gitRepo) updateRefs(ctx context.Context, updates []refUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	runner, ok := g.runner.(inputRunner)
	if !ok {
		for _, u := range updates {
			args := []string{"update-ref", "-m", "ledger", u.ref, u.oid}
			if u.check {
				args = append(args, u.old)
			}
			if _, err := g.run(ctx, args...); err != nil {
				return err
			}
		}
		return nil
	}
	var data strings.Builder
	data.WriteString("start\n")
	for _, u := range updates {
		if strings.ContainsAny(u.ref, " \t\r\n\x00") || !strings.HasPrefix(u.ref, "refs/") || !oidRe.MatchString(u.oid) || (u.old != "" && !oidRe.MatchString(u.old)) {
			return fmt.Errorf("ledger: invalid ref transaction")
		}
		if u.check && u.old == "" {
			fmt.Fprintf(&data, "create %s %s\n", u.ref, u.oid)
		} else if u.check {
			fmt.Fprintf(&data, "update %s %s %s\n", u.ref, u.oid, u.old)
		} else {
			fmt.Fprintf(&data, "update %s %s\n", u.ref, u.oid)
		}
	}
	data.WriteString("prepare\ncommit\n")
	if _, err := runner.RunGitInput(ctx, g.dir, []byte(data.String()), "update-ref", "-m", "ledger", "--stdin"); err != nil {
		return err
	}
	if refs, ok := ctx.Value(refSnapshotKey{}).(map[string]string); ok {
		for _, u := range updates {
			refs[u.ref] = u.oid
		}
	}
	return nil
}
func (l *Ledger) setKnownBatch(ctx context.Context, values map[string]string) error {
	updates := make([]refUpdate, 0, len(values))
	for _, ref := range sortedKeys(values) {
		updates = append(updates, refUpdate{ref: knownRef(ref), oid: values[ref]})
	}
	if err := l.git.updateRefs(ctx, updates); err != nil {
		return err
	}
	if oid, ok := values[l.ownRef()]; ok {
		l.knownOwn = oid
	}
	return nil
}
func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
