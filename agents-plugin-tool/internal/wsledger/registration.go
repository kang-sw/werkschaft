package wsledger

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

type registrationProgressKey struct{}
type registrationObserverKey struct{}
type registrationKey struct{}

// WithRegistrationProgress reports registration stages. The callback may reject
// a transition or replace its context. In particular, publish runs before the
// first push, so an owner can serialize cancellation and detach user cancellation.
func WithRegistrationProgress(ctx context.Context, progress func(context.Context, string) (context.Context, error)) context.Context {
	return context.WithValue(ctx, registrationProgressKey{}, progress)
}

// RegistrationMetric measures one completed registration stage. GitCommands
// counts runner calls; HelperCommands counts key-generation processes.
type RegistrationMetric struct {
	Stage          string
	Duration       time.Duration
	GitCommands    int
	HelperCommands int
}

// WithRegistrationObserver observes stage costs synchronously. Observers must
// return promptly and must not call back into the ledger.
func WithRegistrationObserver(ctx context.Context, observe func(RegistrationMetric)) context.Context {
	return context.WithValue(ctx, registrationObserverKey{}, observe)
}

type registration struct {
	progress     func(context.Context, string) (context.Context, error)
	observe      func(RegistrationMetric)
	stage        string
	started      time.Time
	git, helpers atomic.Int64
	published    bool
}

func (r *registration) flush() {
	if r.stage != "" && r.observe != nil {
		r.observe(RegistrationMetric{Stage: r.stage, Duration: time.Since(r.started), GitCommands: int(r.git.Swap(0)), HelperCommands: int(r.helpers.Swap(0))})
	}
}
func registrationStage(ctx context.Context, stage string) (context.Context, error) {
	r, _ := ctx.Value(registrationKey{}).(*registration)
	if r == nil || r.stage == stage || (r.published && stage != "replay") {
		return ctx, nil
	}
	if err := ctx.Err(); err != nil {
		return ctx, err
	}
	r.flush()
	r.stage, r.started = stage, time.Now()
	if r.progress != nil {
		next, err := r.progress(ctx, stage)
		if err != nil {
			return ctx, err
		}
		if next != nil {
			if refs := ctx.Value(refSnapshotKey{}); refs != nil {
				next = context.WithValue(next, refSnapshotKey{}, refs)
			}
			ctx = context.WithValue(next, registrationKey{}, r)
		}
	}
	if err := ctx.Err(); err != nil {
		return ctx, err
	}
	if stage == "publish" {
		r.published = true
	}
	return ctx, nil
}

type registrationRunner struct {
	inner wsgit.Runner
	state *registration
}

func (r registrationRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	r.state.git.Add(1)
	return r.inner.RunGit(ctx, root, args...)
}

type registrationInputRunner struct{ registrationRunner }

func (r registrationInputRunner) RunGitInput(ctx context.Context, root string, input []byte, args ...string) ([]byte, error) {
	r.state.git.Add(1)
	return r.inner.(inputRunner).RunGitInput(ctx, root, input, args...)
}
