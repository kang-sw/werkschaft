package wsagent

import (
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeHoldersExpiredDeadline struct{ testing.TB }

func (fakeHoldersExpiredDeadline) Deadline() (time.Time, bool) {
	return time.Now(), true
}

func TestFakeHoldersCallExpiredDeadlineReturnsError(t *testing.T) {
	t.Parallel()
	f := newFakeHolders(fakeHoldersExpiredDeadline{t})
	// Preserve the caller override even when the test deadline is exhausted.
	f.callTimeout = time.Second
	id, err := f.LaunchWith(wsholder.LaunchSpec{})
	if err != nil {
		t.Fatal(err)
	}
	stream := f.holders[id].stream
	// Keep the connection alive but unable to answer, so the expired
	// deadline tests timeout handling independently of disconnection.
	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release); stream.kill(); <-stream.done })
	stream.push(func() { close(entered); <-release })
	wstestutil.WaitSignal(t, "fake stream blocked before acknowledgement", entered)
	result := make(chan error, 1)
	go func() { result <- f.call(id, "status") }()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "status was not answered") {
			t.Fatalf("call error = %v", err)
		}
	case <-timer.C:
		t.Fatal("background call did not return its timeout error")
	}
	if f.timeouts != 1 {
		t.Fatalf("timeouts = %d, want 1", f.timeouts)
	}
}
