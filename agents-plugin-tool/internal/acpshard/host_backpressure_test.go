package acpshard

import (
	"bytes"
	"io"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestMuxHostQueueSpaceReleaseDeliversPendingFrame(t *testing.T) {
	starter := newFakeNativeStarter(6850)
	host := New(starter, t.TempDir(), io.Discard).(*Host)
	t.Cleanup(func() { _ = host.CloseHost() })
	vp, _ := openHostVirtualSession(t, host, starter, "c1", t.TempDir(), "i1", "n1", "s1", true)
	hp := starter.proc(0)
	hp.stdin.setBlocked(true)
	t.Cleanup(func() { hp.stdin.setBlocked(false) })
	notif := []byte(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}` + "\n")
	if _, err := vp.Stdin().Write(notif); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "physical stdin blocked", func() (bool, string) {
		return hp.stdin.waitingInBlock(), "waiting for physical write"
	})
	for i := 0; i < defaultMaxHostStdinLines; i++ {
		if _, err := vp.Stdin().Write(notif); err != nil {
			t.Fatalf("fill queue #%d: %v", i, err)
		}
	}
	waitEntered := make(chan struct{})
	var once sync.Once
	host.mu.Lock()
	host.onStdinWait = func() { once.Do(func() { close(waitEntered) }) }
	host.mu.Unlock()
	pending := []byte(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1","marker":"pending-release"}}` + "\n")
	done := make(chan struct{})
	var writeErr error
	go func() {
		_, writeErr = vp.Stdin().Write(pending)
		close(done)
	}()
	wstestutil.WaitSignal(t, "pending frame waiting for queue space", waitEntered)
	hp.stdin.setBlocked(false)
	wstestutil.WaitSignal(t, "pending frame accepted after space release", done)
	if writeErr != nil {
		t.Fatalf("pending write: %v", writeErr)
	}
	// Check the physical pipe, not merely successful enqueue. Count every frame
	// without assuming where the marked frame falls among the filler frames.
	marked := 0
	for i := 0; i < defaultMaxHostStdinLines+2; i++ {
		if bytes.Contains(hp.stdin.readLine(t), []byte(`"marker":"pending-release"`)) {
			marked++
		}
	}
	if marked != 1 {
		t.Fatalf("physical pending frames = %d, want 1", marked)
	}
}
