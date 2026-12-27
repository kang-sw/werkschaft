package wsremote

import (
	"context"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func wantConnState(t *testing.T, b *Bridge, when string, want ConnectionState) {
	t.Helper()
	if got := b.ConnectionState(); got != want {
		t.Fatalf("%s: ConnectionState = %q, want %q", when, got, want)
	}
}

func TestBridgeConnectionStateFollowsRelayTransport(t *testing.T) {
	f := newBridgeTestFixture(t, true)
	type change struct{ reported, visible ConnectionState }
	changes := make(chan change, 16)
	var relay *RelayWSTransport
	f.opts.RemoteFactory = func(o RelayWSTransportOptions) (RemoteTransport, error) {
		publish := o.OnStateChange
		o.OnStateChange = func(state ConnectionState) {
			publish(state)
			changes <- change{state, f.bridge.ConnectionState()}
		}
		// The dropped connection must stay down long enough to observe.
		o.InitialBackoff, o.MaxBackoff = time.Hour, time.Hour
		var err error
		relay, err = NewRelayWSTransport(o)
		return relay, err
	}
	next := func(want change) {
		t.Helper()
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		select {
		case got := <-changes:
			if got != want {
				t.Fatalf("state change = %+v, want %+v", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("no state change, want %+v", want)
		}
	}

	var none *Bridge
	wantConnState(t, none, "nil bridge", ConnDisconnected)
	var err error
	if f.bridge, err = NewBridge(f.opts); err != nil {
		t.Fatal(err)
	}
	wantConnState(t, f.bridge, "before Start", ConnDisconnected)
	if err = f.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	next(change{ConnConnecting, ConnConnecting})
	next(change{ConnConnected, ConnConnected})

	relay.mu.Lock()
	socket := relay.ws
	relay.mu.Unlock()
	closeRelaySocket(socket)
	next(change{ConnError, ConnError})
	wantConnState(t, f.bridge, "after the relay dropped", ConnError)

	if err = f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	wantConnState(t, f.bridge, "after Close", ConnDisconnected)
}

func TestBridgeConnectionStateIgnoresSupersededTransport(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	var notify []func(ConnectionState)
	f.opts.RemoteFactory = func(o RelayWSTransportOptions) (RemoteTransport, error) {
		notify = append(notify, o.OnStateChange)
		return newBridgeTestTransport(), nil
	}
	f.start()
	notify[0](ConnConnecting)
	wantConnState(t, f.bridge, "first transport", ConnConnecting)

	f.command(func() {
		if err := f.bridge.resetRemote(f.store.ServeConfig()); err != nil {
			t.Error(err)
		}
	})
	if len(notify) != 2 {
		t.Fatalf("transports opened = %d, want 2", len(notify))
	}
	notify[1](ConnConnected)
	for _, late := range []ConnectionState{ConnConnecting, ConnError, ConnDisconnected} {
		notify[0](late)
		wantConnState(t, f.bridge, "late "+string(late)+" from the old transport", ConnConnected)
	}
	notify[1](ConnError)
	wantConnState(t, f.bridge, "current transport", ConnError)

	if err := f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	notify[1](ConnConnected)
	wantConnState(t, f.bridge, "late callback after Close", ConnDisconnected)
}

// seededBridgeTransport reports a chosen state once connected.
type seededBridgeTransport struct {
	*bridgeTestTransport
	seed ConnectionState
}

func (s seededBridgeTransport) Connect(context.Context) error { s.report(s.seed); return nil }

func (s seededBridgeTransport) report(state ConnectionState) {
	s.mu.Lock()
	s.state = state
	s.mu.Unlock()
}

func TestBridgeConnectionStateWithoutTransportCallback(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.start()
	wantConnState(t, f.bridge, "seeded from a connected transport", ConnConnected)

	seeded := seededBridgeTransport{newBridgeTestTransport(), ConnConnecting}
	f.command(func() {
		f.bridge.opts.RemoteFactory = func(RelayWSTransportOptions) (RemoteTransport, error) { return seeded, nil }
		if err := f.bridge.resetRemote(f.store.ServeConfig()); err != nil {
			t.Error(err)
		}
	})
	wantConnState(t, f.bridge, "seeded from a connecting transport", ConnConnecting)
	f.event(TransportEvent{Kind: TransportEventConnected})
	wantConnState(t, f.bridge, "connected event", ConnConnected)
	for _, state := range []ConnectionState{ConnDisconnected, ConnError} {
		seeded.report(state)
		f.event(TransportEvent{Kind: TransportEventDisconnected})
		wantConnState(t, f.bridge, "disconnected event", state)
	}
	f.event(TransportEvent{Kind: TransportEventConnected})
	seeded.report("")
	f.event(TransportEvent{Kind: TransportEventDisconnected})
	wantConnState(t, f.bridge, "disconnected event without a transport state", ConnError)
}

func TestBridgeConnectionStatePrefersTransportCallback(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	var notify func(ConnectionState)
	f.opts.RemoteFactory = func(o RelayWSTransportOptions) (RemoteTransport, error) {
		notify = o.OnStateChange
		return f.mock, nil
	}
	f.start()
	notify(ConnConnecting)
	// Events are queued behind the callback, so they may be older than it.
	f.event(TransportEvent{Kind: TransportEventConnected})
	wantConnState(t, f.bridge, "queued connected event", ConnConnecting)
	f.event(TransportEvent{Kind: TransportEventDisconnected})
	wantConnState(t, f.bridge, "queued disconnected event", ConnConnecting)
}
