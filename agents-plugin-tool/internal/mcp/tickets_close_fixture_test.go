package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// disableTicketsCloseReviewPhase opts the listed sessions out of the
// code-bearing review-receipt close gate for fixtures whose subject is
// unrelated to review evidence. Production never uses this helper.
func disableTicketsCloseReviewPhase(t *testing.T, server *Server, keys ...string) {
	t.Helper()
	if server == nil || server.sessions == nil {
		t.Fatal("disable review_phase: server session store unavailable")
	}
	for _, key := range keys {
		if strings.TrimSpace(key) == "" {
			continue
		}
		if err := server.sessions.setOverride(key, wsconfig.ItemReviewPhase, "off"); err != nil {
			t.Fatalf("disable review_phase for %s: %v", key, err)
		}
	}
}

func (c *ixCheckout) disableCloseReviewGate() {
	c.env.t.Helper()
	disableTicketsCloseReviewPhase(c.env.t, c.server, c.key)
}
