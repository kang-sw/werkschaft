package main

import "github.com/kang-sw/devenv/internal/execjob"

// CancelLock implements the dashboard's optional queued-job user-stop service.
func (l *hostedExecLink) CancelLock(domain string) error {
	if h := l.hosted.Load(); h != nil {
		return h.CancelLock(domain)
	}
	return execjob.ErrExecNotFound
}
