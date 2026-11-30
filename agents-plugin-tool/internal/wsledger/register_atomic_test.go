package wsledger

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/gitbatch"
	"github.com/kang-sw/devenv/internal/wsgit"
)

type uncertainJoinRunner struct {
	apply  bool
	cancel context.CancelFunc
}

func (r uncertainJoinRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	git := wsgit.ExecRunner{Env: GitEnv, Output: gitbatch.RunOutput}
	if !slices.Contains(args, "push") || !slices.Contains(args, "--atomic") {
		return git.RunGit(ctx, root, args...)
	}
	if r.apply {
		if _, err := git.RunGit(ctx, root, args...); err != nil {
			return nil, err
		}
	}
	if r.cancel != nil {
		r.cancel()
	}
	return nil, errors.New("transport stopped before acknowledgement")
}

func TestRegisterAtomicPushUncertain(t *testing.T) {
	for _, name := range []string{"before-application", "after-application"} {
		t.Run(name, func(t *testing.T) {
			apply := name == "after-application"
			w := newWorld(t)
			remote := w.newRemote("r")
			w.register(w.remoteOpts("ada", "c1"), remote)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			o := w.remoteOpts("bo", "c1")
			fault := uncertainJoinRunner{apply: apply}
			if !apply {
				fault.cancel = cancel
			}
			o.Runner = fault
			if l, err := Register(ctx, o, remote); err == nil {
				l.Close()
				t.Fatal("registration succeeded without an acknowledgement")
			} else if errors.Is(err, context.Canceled) == apply || !strings.Contains(err.Error(), "outcome uncertain") || !strings.Contains(err.Error(), "same key") {
				t.Fatalf("diagnostic = %v", err)
			}
			before := remoteRefs(t, remote)
			for _, ref := range []string{claimRef("bo"), memberRef("bo", "c1")} {
				if (before[ref] != "") != apply {
					t.Fatalf("remote ref %s = %q, apply = %t", ref, before[ref], apply)
				}
			}
			retry := w.register(w.remoteOpts("bo", "c2"), remote)
			after := remoteRefs(t, remote)
			if apply && !maps.Equal(before, after) {
				t.Fatalf("retry changed the published join: before %v, after %v", before, after)
			}
			if !apply && (after[claimRef("bo")] == "" || len(streamEvents(retry, "bo.c2")) != 1) {
				t.Fatal("retry did not publish exactly one join")
			}
		})
	}
}

func TestRegisterRequiresAtomicPush(t *testing.T) {
	w := newWorld(t)
	remote := w.newRemote("r")
	w.register(w.remoteOpts("ada", "c1"), remote)
	remoteGit(t, remote, "config", "receive.advertiseAtomic", "false")
	before := remoteRefs(t, remote)
	if l, err := Register(context.Background(), w.remoteOpts("bo", "c1"), remote); err == nil {
		l.Close()
		t.Fatal("registration succeeded without atomic push support")
	} else if !strings.Contains(err.Error(), "atomic") {
		t.Fatalf("diagnostic = %v", err)
	}
	if after := remoteRefs(t, remote); !maps.Equal(before, after) {
		t.Fatalf("failed push changed remote refs: before %v, after %v", before, after)
	}
}

type registrationLogFailure struct{ stderr string }

func (r registrationLogFailure) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	if slices.Contains(args, "log") && slices.Contains(args, "-p") {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRegistrationLogChild$")
		cmd.Env = append(os.Environ(), "WS_LEDGER_LOG_FAIL=1", "WS_LEDGER_LOG_STDERR="+r.stderr)
		return gitbatch.RunOutput(ctx, cmd, args)
	}
	return (wsgit.ExecRunner{Env: GitEnv, Output: gitbatch.RunOutput}).RunGit(ctx, root, args...)
}

func TestRegistrationLogChild(t *testing.T) {
	if os.Getenv("WS_LEDGER_LOG_FAIL") != "1" {
		return
	}
	fmt.Fprint(os.Stderr, os.Getenv("WS_LEDGER_LOG_STDERR"))
	os.Exit(1)
}

func TestRegisterHistoryReadReportsGitExit(t *testing.T) {
	for _, tc := range []struct{ name, diagnostic string }{
		{"stderr", "cannot read packed object"},
		{"silent", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			remote := w.newRemote("r")
			w.register(w.remoteOpts("ada", "c1"), remote)
			before := remoteRefs(t, remote)
			o := w.remoteOpts("bo", "c1")
			o.Runner = registrationLogFailure{stderr: tc.diagnostic}
			l, err := Register(context.Background(), o, remote)
			if err == nil {
				l.Close()
				t.Fatal("registration succeeded after Git log failed")
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(err.Error(), "read registration history before push") ||
				!strings.Contains(err.Error(), "git log: exit status 1") || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("registration error = %v", err)
			}
			if after := remoteRefs(t, remote); !maps.Equal(before, after) {
				t.Fatal("the failed history read changed the remote")
			}
		})
	}
}
