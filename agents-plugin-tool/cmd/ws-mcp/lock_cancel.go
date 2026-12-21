package main

import "github.com/kang-sw/devenv/internal/execjob"

// CancelQueuedLock implements the dashboard's optional queued-only stop service.
func (l *hostedExecLink) CancelQueuedLock(domain string) error {
	if h := l.hosted.Load(); h != nil {
		return h.CancelQueuedLock(domain)
	}
	return execjob.ErrExecNotFound
}

// CommitLockFence reconciles Hosted rows after a successful operator action.
func (l *hostedExecLink) CommitLockFence(domain string) (*execjob.LockFinish, error) {
	if h := l.hosted.Load(); h != nil {
		return h.CommitLockFence(domain)
	}
	return nil, nil
}

// CommitRemoteLockFence binds a proven remote fence to the exact
// (profile, lane, domain) hosted row, committing the fenced outcome and
// the acked cleanup proof together.
func (l *hostedExecLink) CommitRemoteLockFence(profile, lane, domain string) (*execjob.LockFinish, error) {
	if h := l.hosted.Load(); h != nil {
		return h.CommitRemoteLockFence(profile, lane, domain)
	}
	if l.hostedNotReady() {
		return nil, errHostedExecNotReady
	}
	return nil, nil
}
