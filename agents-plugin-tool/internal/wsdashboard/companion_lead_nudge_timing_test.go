//go:build timing

package wsdashboard

import (
	"strings"
	"testing"
	"time"
)

// TestCompanionLeadNudgeRealWindow: with the default window the nudge fires
// on its own, never before 350ms.
func TestCompanionLeadNudgeRealWindow(t *testing.T) {
	l := newLeadNudgeFixture(t)
	l.d.director.mu.Lock()
	l.d.director.lead.window = 0
	l.d.director.mu.Unlock()
	start := time.Now()
	l.add(t, "sessionone", leadTerminal("are we there yet"))
	req := l.next(t, "lead_user_message")
	if waited := time.Since(start); waited < companionLeadUserCoalesceWindow {
		t.Fatalf("fired after %v, inside the %v window", waited, companionLeadUserCoalesceWindow)
	}
	if !strings.Contains(req.Prompt, companionLeadUserMessageText) {
		t.Fatalf("prompt:\n%s", req.Prompt)
	}
	if _, _, ok := l.pending(); ok {
		t.Fatal("the flushed nudge still waits")
	}
}
