package wsledger

import (
	"context"
	"errors"
	"maps"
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
	r.cancel()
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
			o.Runner = uncertainJoinRunner{apply: apply, cancel: cancel}
			if l, err := Register(ctx, o, remote); err == nil {
				l.Close()
				t.Fatal("registration succeeded without an acknowledgement")
			} else if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "outcome uncertain") || !strings.Contains(err.Error(), "same key") {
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
