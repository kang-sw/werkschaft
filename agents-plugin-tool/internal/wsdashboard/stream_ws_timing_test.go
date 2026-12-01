//go:build timing

package wsdashboard

import (
	"testing"
	"time"
)

func TestWebSocketStreamDropsASilentPeer(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	const keepAlive = 300 * time.Millisecond
	f := startPageFixture(t, func(o *DaemonOptions) { o.keepAlive = keepAlive })
	live := openWS(t, f.base, "/s/livesession/events", f.base, true)
	silent := openWS(t, f.base, "/s/livesession/events", f.base, false)
	go func() {
		for range live.events {
		}
	}()
	// A session stream holds two subscriptions: its page's and the shared
	// session rail's.
	const perStream = 2
	waitFor(t, "both streams to subscribe", func() bool { return f.d.broker.subscriptions() == 2*perStream })

	deadline := time.After(wsReadWindow*keepAlive + 3*time.Second)
	for open := true; open; {
		select {
		case _, open = <-silent.events:
		case <-deadline:
			t.Fatal("the silent peer was not dropped")
		}
	}
	waitFor(t, "the silent peer's stream to end", func() bool { return f.d.broker.subscriptions() == perStream })

	time.Sleep(2 * wsReadWindow * keepAlive)
	if n := f.d.broker.subscriptions(); n != perStream {
		t.Fatalf("the answering peer's subscription count = %d, want %d", n, perStream)
	}
	live.conn.Close()
	waitFor(t, "the closed peer's stream to end", func() bool { return f.d.broker.subscriptions() == 0 })
}
