package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
)

func TestLockControllerAsyncDomainNoticePropagation(t *testing.T) {
	var bodies []wsdashboard.LockWakeBody
	w := newLockWakesSender(lockControllerOptions{Domain: "domain", Lane: "heavy"}, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
		return func(_ context.Context, b wsdashboard.LockWakeBody) {
			bodies = append(bodies, b)
		}
	})
	w.configure(2, true, "initial breakaway notice")

	var diagnostic bytes.Buffer
	var hookSeen []string
	emit := func(text string) {
		emitLockNotice(w, func(n string) { hookSeen = append(hookSeen, n) }, &diagnostic, text)
	}

	notices := make(chan string, 2)
	waited := make(chan error, 1)
	notices <- "wslock: descendant EcoQoS opt-out failed (access denied); continuing fail-open"

	// Drain during Acquire-like phase should forward queued notice immediately.
	drainDomainNotices(notices, emit)
	if len(hookSeen) != 1 || !strings.Contains(hookSeen[0], "descendant EcoQoS") {
		t.Fatalf("hookSeen after acquire drain = %v", hookSeen)
	}

	// Send a second notice during payload wait, then complete payload.
	waitedDone := make(chan struct{})
	go func() {
		notices <- "wslock: late runtime notice"
		waited <- nil
		close(waitedDone)
	}()

	payloadErr, joined, timedOut, _ := waitPayloadWithNotices(context.Background(), waited, nil, notices, emit, nil)
	<-waitedDone
	// Final drain after Fence catches any notice buffered concurrently with waited.
	drainDomainNotices(notices, emit)

	if payloadErr != nil || !joined || timedOut {
		t.Fatalf("waitPayloadWithNotices = (%v, %v, %v), want (nil, true, false)", payloadErr, joined, timedOut)
	}
	if len(hookSeen) != 2 || hookSeen[1] != "wslock: late runtime notice" {
		t.Fatalf("hookSeen = %v, want 2 notices", hookSeen)
	}

	// Duplicate notice must not duplicate inside lockWakes.body.Notice.
	w.notice("wslock: late runtime notice")
	w.finish("released", wslock.OutcomePass, 0, "")
	w.close()

	if len(bodies) == 0 {
		t.Fatal("expected at least one published wake")
	}
	finalNotice := bodies[len(bodies)-1].Notice
	for _, want := range []string{
		"initial breakaway notice",
		"wslock: descendant EcoQoS opt-out failed (access denied); continuing fail-open",
		"wslock: late runtime notice",
	} {
		if !strings.Contains(finalNotice, want) {
			t.Fatalf("final wake Notice %q missing %q", finalNotice, want)
		}
	}
	if strings.Count(finalNotice, "wslock: late runtime notice") != 1 {
		t.Fatalf("duplicate notice retained in %q", finalNotice)
	}
	diag := diagnostic.String()
	if !strings.Contains(diag, "ws-mcp lock: notice: wslock: descendant EcoQoS") || !strings.Contains(diag, "ws-mcp lock: notice: wslock: late runtime notice") {
		t.Fatalf("diagnostic missing async notices: %q", diag)
	}
}

func TestLockDrainDomainNoticesNilChannelIsNoop(t *testing.T) {
	called := false
	drainDomainNotices(nil, func(string) { called = true })
	if called {
		t.Fatal("nil notice channel invoked emit")
	}
}
