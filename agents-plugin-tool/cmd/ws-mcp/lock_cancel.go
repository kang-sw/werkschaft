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
