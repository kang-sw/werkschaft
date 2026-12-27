package main

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHostedCallLingerCoversDefaultPrepareBudget(t *testing.T) {
	if hostedCallLinger < 195*time.Second {
		t.Fatalf("hostedCallLinger = %v, want at least 195s", hostedCallLinger)
	}
	// The linger is only a bound: an idle drain returns at once. The wait
	// context expires before it in every environment.
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if !new(wsdashboard.Daemon).WaitProxy(ctx) {
		t.Fatal("WaitProxy did not return for a daemon with no hosted call")
	}
}
