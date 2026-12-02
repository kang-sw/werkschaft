package wsholdergo

import (
	"bytes"
	"fmt"
	"io"
	"runtime"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPTYSmallRingRetainsBurstTail(t *testing.T) {
	s := testService(t, Options{Endpoint: ptyEndpoint()})
	c := &child{id: "small-ring", pty: true, ring: outputRing{limit: 1024, next: 1}}
	data := append(bytes.Repeat([]byte("x"), 4096), []byte("prompt>")...)
	s.readOutput(c, io.NopCloser(bytes.NewReader(data)), "stdout")
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.totals.Stdout != uint64(len(data)) || c.ring.bytes > c.ring.limit || len(c.ring.records) == 0 {
		t.Fatalf("total=%d ring=%+v", c.totals.Stdout, c.ring)
	}
	last := c.ring.records[len(c.ring.records)-1].event.Data
	if !bytes.HasSuffix(last, []byte("prompt>")) {
		t.Fatalf("lost burst tail: %q", last)
	}
}

func TestPTYGoroutinesReturnAfterCleanup(t *testing.T) {
	// Prime the runtime's process watcher before taking the baseline. Each
	// subtest joins client collectors and service shutdown in its cleanup.
	cycle := func(t *testing.T) {
		s := testService(t, Options{Endpoint: ptyEndpoint()})
		c := testClient(t, s)
		log := collect(t, c)
		v := ptySpawn(t, c, "terminal", "emit")
		if text := ptyText(log.waitExit(t, v.ChildID)); !bytes.Contains([]byte(text), []byte("final-without-newline")) {
			t.Fatalf("final output=%q", text)
		}
	}
	t.Run("prime", cycle)
	before := runtime.NumGoroutine()
	for i := 0; i < 12; i++ {
		t.Run(fmt.Sprint(i), cycle)
	}
	wstestutil.Wait(t, "PTY goroutine census returned", func() (bool, string) {
		after := runtime.NumGoroutine()
		return after <= before, fmt.Sprintf("before=%d after=%d", before, after)
	})
	t.Logf("goroutines before=%d after=%d after 12 complete PTY lifecycles", before, runtime.NumGoroutine())
}
