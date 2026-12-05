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

type registrationProbe struct {
	t               *testing.T
	published       *bool
	network, pushes int
	shutdown        context.CancelFunc
}

func (r *registrationProbe) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	if slices.Contains(args, "fetch") || slices.Contains(args, "push") {
		r.network++
		if !slices.Contains(args, "http.lowSpeedLimit=1") || !slices.Contains(args, "http.lowSpeedTime=600") {
			r.t.Fatalf("missing HTTP stall guard: %v", args)
		}
		if slices.Contains(args, "push") {
			r.pushes++
			if !*r.published {
				r.t.Fatal("push preceded publish callback")
			}
			if r.shutdown != nil {
				r.shutdown()
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return (wsgit.ExecRunner{Env: GitEnv, Output: gitbatch.RunOutput}).RunGit(ctx, root, args...)
}

func TestRegistrationPublicationContextAndMetrics(t *testing.T) {
	w := newWorld(t)
	remote := w.newRemote("r")
	user, cancel := context.WithCancel(context.Background())
	defer cancel()
	published := false
	probe := &registrationProbe{t: t, published: &published}
	opts := w.remoteOpts("ada", "c1")
	opts.Runner = probe
	var stages []string
	var metrics []RegistrationMetric
	ctx := WithRegistrationObserver(user, func(m RegistrationMetric) { metrics = append(metrics, m) })
	ctx = WithRegistrationProgress(ctx, func(ctx context.Context, stage string) (context.Context, error) {
		stages = append(stages, stage)
		if stage == "publish" {
			published = true
			detached := context.WithoutCancel(ctx)
			cancel()
			return detached, nil
		}
		return ctx, nil
	})
	l, err := Register(ctx, opts, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	want := []string{"init", "tool_key_prep", "fetch", "ref_absorb", "history_verify", "sig_verify", "publish", "replay"}
	for _, stage := range want {
		if !slices.Contains(stages, stage) {
			t.Errorf("missing stage %s: %v", stage, stages)
		}
	}
	if stages[0] != "init" || stages[len(stages)-1] != "replay" || probe.pushes == 0 || probe.network < 6 {
		t.Fatalf("stages=%v, pushes=%d network=%d", stages, probe.pushes, probe.network)
	}
	git, helpers := 0, 0
	for _, m := range metrics {
		git += m.GitCommands
		helpers += m.HelperCommands
		if m.Stage == "" || m.Duration < 0 {
			t.Fatalf("metric=%+v", m)
		}
	}
	if git <= probe.network || helpers != 1 {
		t.Fatalf("metrics=%+v", metrics)
	}
	if !errors.Is(user.Err(), context.Canceled) {
		t.Fatal("user cancellation did not fire")
	}
}

func TestRegistrationCancelAtEachStageBeforePush(t *testing.T) {
	for _, stage := range []string{"init", "tool_key_prep", "fetch", "ref_absorb", "history_verify", "sig_verify", "publish"} {
		t.Run(stage, func(t *testing.T) {
			w := newWorld(t)
			remote := w.newRemote("r")
			before := remoteRefs(t, remote)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx = WithRegistrationProgress(ctx, func(ctx context.Context, current string) (context.Context, error) {
				if current == stage {
					cancel()
					return ctx, context.Canceled
				}
				return ctx, nil
			})
			l, err := Register(ctx, w.remoteOpts("ada", "c1"), remote)
			if l != nil {
				l.Close()
				t.Fatal("cancelled registration returned a ledger")
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel=%v", err)
			}
			if !maps.Equal(before, remoteRefs(t, remote)) {
				t.Fatal("cancellation published remote refs")
			}
		})
	}
}

func TestRegistrationPublishRetainsShutdownCancellation(t *testing.T) {
	w := newWorld(t)
	remote := w.newRemote("r")
	shutdown, stop := context.WithCancel(context.Background())
	defer stop()
	published := false
	probe := &registrationProbe{t: t, published: &published, shutdown: stop}
	opts := w.remoteOpts("ada", "c1")
	opts.Runner = probe
	ctx := WithRegistrationProgress(context.Background(), func(ctx context.Context, stage string) (context.Context, error) {
		if stage == "publish" {
			published = true
			return shutdown, nil
		}
		return ctx, nil
	})
	_, err := Register(ctx, opts, remote)
	if !errors.Is(err, context.Canceled) || probe.pushes != 1 {
		t.Fatalf("shutdown=%v pushes=%d", err, probe.pushes)
	}
}

func TestRegistrationProgressFailurePreservesCause(t *testing.T) {
	cause := errors.New("registration rejected")
	ctx := WithRegistrationProgress(context.Background(), func(ctx context.Context, _ string) (context.Context, error) { return ctx, cause })
	_, err := Register(ctx, Options{}, "unused")
	if !errors.Is(err, cause) || strings.Contains(err.Error(), "Options.Dir") {
		t.Fatalf("error=%v", err)
	}
}
