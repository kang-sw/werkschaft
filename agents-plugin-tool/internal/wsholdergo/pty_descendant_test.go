package wsholdergo

import (
	"github.com/kang-sw/devenv/internal/wstestutil"
	"strconv"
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
	wstestutil.Wait(t, "complete descendant PID", func() (bool, string) {
		text := ptyText(log.snapshot(v.ChildID))
		start := strings.Index(text, "descendant:")
		if start < 0 {
			return false, text
		}
		tail := text[start+len("descendant:"):]
		end := strings.IndexAny(tail, "\r\n")
		if end < 0 {
			return false, text
		}
		var err error
		descendant, err = strconv.Atoi(tail[:end])
		return err == nil && descendant > 0, text
	})
	if _, err := c.Stdin(nativeContext(t), v.ChildID, v.AttachmentEpoch, ptyLine("exit"), false); err != nil {
		t.Fatal(err)
	}
	reapPTYDescendant(t, descendant)
	log.waitExit(t, v.ChildID)
	status := waitState(t, s, v.ChildID, "exited")
	if status.Exit.Reason == "tree_cleanup_failed" || status.Exit.Reason == "output_drain_cutoff" {
		t.Fatalf("cleanup=%+v", status.Exit)
	}
}
