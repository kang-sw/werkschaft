package main

import "context"

// startMailboxReliefAfterRefresh waits asynchronously for the roster.
// Stop cancels the wait and joins any running relief.
func startMailboxReliefAfterRefresh(parent context.Context, refreshed <-chan struct{}, relief func()) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			return
		case <-refreshed:
		}
		if ctx.Err() == nil {
			relief()
		}
	}()
	return func() { cancel(); <-done }
}
