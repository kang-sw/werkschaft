package main

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockview"
)

// TestHostedExecLinkDurableCommitsFailClosedWhileHostedNotReady pins the
// startup window: the lock projector is published (locks.Store) before the
// hosted exec pointer, so while that projector is live but hosted is still
// nil the durable wake and the remote fence commit must fail instead of
// answering success for proof no durable row recorded. Before the projector
// is published both keep their previous no-op answers.
func TestHostedExecLinkDurableCommitsFailClosedWhileHostedNotReady(t *testing.T) {
	link := &hostedExecLink{}
	raw := json.RawMessage(`{"cleanup_acknowledged":true}`)
	if err := link.RecordRemoteCleanupDurable("builder", "build", "domain", raw); err != nil {
		t.Fatalf("before projector publication, durable wake err=%v, want nil", err)
	}
	if finish, err := link.CommitRemoteLockFence("builder", "build", "domain"); err != nil || finish != nil {
		t.Fatalf("before projector publication, remote commit finish=%+v err=%v, want nil,nil", finish, err)
	}

	link.locks.Store(&wslockview.Projector{})
	if err := link.RecordRemoteCleanupDurable("builder", "build", "domain", raw); !errors.Is(err, errHostedExecNotReady) {
		t.Fatalf("published projector with nil hosted, durable wake err=%v, want errHostedExecNotReady", err)
	}
	if finish, err := link.CommitRemoteLockFence("builder", "build", "domain"); !errors.Is(err, errHostedExecNotReady) || finish != nil {
		t.Fatalf("published projector with nil hosted, remote commit finish=%+v err=%v, want nil,errHostedExecNotReady", finish, err)
	}
}
