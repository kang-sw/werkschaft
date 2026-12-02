package wsholdergo

import (
	"fmt"
	"strings"
	"testing"
)

func TestPTYNativeDescendantCleanup(t *testing.T) {
	if runPTYGuardian(t) {
		return
	}
	s := testService(t, Options{Endpoint: ptyEndpoint()})
	c := testClient(t, s)
	log := collect(t, c)
	v := ptySpawn(t, c, "terminal", "descendant")
	var descendant int
	// A child readiness socket ensures its handles are open and hangup is ignored
	// before the root exits. Accumulate PTY chunks; a PID can span read boundaries.
	waitPTYText(t, log, v.ChildID, "descendant:")
	text := ptyText(log.snapshot(v.ChildID))
	start := strings.Index(text, "descendant:")
	if start < 0 {
		t.Fatalf("descendant not announced: %q", text)
	}
	if _, err := fmt.Sscanf(text[start:], "descendant:%d", &descendant); err != nil || descendant < 1 {
		t.Fatalf("descendant PID %q %v", text, err)
	}
	reapPTYDescendant(t, descendant)
	log.waitExit(t, v.ChildID)
	status := waitState(t, s, v.ChildID, "exited")
	if status.Exit.Reason == "tree_cleanup_failed" || status.Exit.Reason == "output_drain_cutoff" {
		t.Fatalf("cleanup=%+v", status.Exit)
	}
}
