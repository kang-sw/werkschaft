package wsholdergo

import (
	"github.com/kang-sw/devenv/internal/wstestutil"
	"io"
	"net"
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
	release, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer release.Close()
	id, err := c.Reserve(nativeContext(t))
	if err != nil {
		t.Fatal(err)
	}
	spec := ptySpec(t, id, "terminal", "descendant")
	spec.Env = append(spec.Env, "PTY_ROOT_RELEASE="+release.Addr().String())
	v, err := c.Spawn(nativeContext(t), spec)
	if err != nil {
		t.Fatal(err)
	}
	// Deadline covers Accept without a goroutine left behind on test failure.
	release.(*net.TCPListener).SetDeadline(wstestutil.Deadline(t, 0))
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
	assertDead := reapPTYDescendant(t, descendant)
	conn, err := release.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(conn, "x"); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if text := ptyText(log.waitExit(t, v.ChildID)); !strings.Contains(text, "root-final") {
		t.Fatalf("lost final output: %q", text)
	}
	assertDead()
	status := waitState(t, s, v.ChildID, "exited")
	if status.Exit.Reason == "tree_cleanup_failed" || status.Exit.Reason == "output_drain_cutoff" {
		t.Fatalf("cleanup=%+v", status.Exit)
	}
}
