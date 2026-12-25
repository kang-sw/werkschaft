package wsagent

import "context"

type grantApprovalTimerKey struct{}

type grantApprovalTimer struct{ pause, resume func() }

// WithGrantApprovalTimer carries a caller-owned timer pause/resume pair so an
// owner approval wait inside agent.grant can be excluded from that timer.
func WithGrantApprovalTimer(ctx context.Context, pause, resume func()) context.Context {
	if pause == nil || resume == nil {
		return ctx
	}
	return context.WithValue(ctx, grantApprovalTimerKey{}, grantApprovalTimer{pause: pause, resume: resume})
}

// pauseGrantApprovalTimer pauses the carried timer, if any, and returns the
// matching resume (a no-op when no pair is present). Use as `defer ...()()`.
func pauseGrantApprovalTimer(ctx context.Context) func() {
	t, ok := ctx.Value(grantApprovalTimerKey{}).(grantApprovalTimer)
	if !ok {
		return func() {}
	}
	t.pause()
	return t.resume
}
