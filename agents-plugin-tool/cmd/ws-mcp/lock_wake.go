package main

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
)

type lockWakes struct {
	body    wsdashboard.LockWakeBody
	queue   chan wsdashboard.LockWakeBody
	done    chan struct{}
	cancel  context.CancelFunc
	waiting sync.Once
}

func newLockWakes(opts lockControllerOptions, notice string) *lockWakes {
	ctx, cancel := context.WithCancel(context.Background())
	w := &lockWakes{
		body:  wsdashboard.LockWakeBody{Domain: opts.Domain, Lane: opts.Lane, ETA: opts.ETA, Notice: notice},
		queue: make(chan wsdashboard.LockWakeBody, 4), done: make(chan struct{}), cancel: cancel,
	}
	go func() {
		defer close(w.done)
		// Discover once per attempt, outside all lock-protocol callbacks. No daemon
		// launch, health check, environment override, or endpoint writes are needed.
		dir, err := wsdashboard.Dir("")
		if err != nil {
			return
		}
		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil {
			return
		}
		transport := &http.Transport{Proxy: nil}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		for body := range w.queue {
			wakeCtx, done := context.WithTimeout(ctx, 250*time.Millisecond)
			_ = wsdashboard.SendLockWake(wakeCtx, client, ep, body)
			done()
		}
	}()
	return w
}

func (w *lockWakes) event(e wslock.Event) {
	if e.Kind == "Published:waiting" {
		w.waiting.Do(func() {
			w.body.PID = e.Identity.PID
			w.send("waiting")
		})
	}
}
func (w *lockWakes) send(event string) {
	body := w.body
	body.Event = event
	// At most three messages: first publication, acquisition, and final state.
	// The callback never waits for network I/O or queue space.
	select {
	case w.queue <- body:
	default:
	}
}
func (w *lockWakes) close() {
	close(w.queue)
	timer := time.NewTimer(800 * time.Millisecond)
	defer timer.Stop()
	defer w.cancel()
	select {
	case <-w.done:
	case <-timer.C:
	}
}
