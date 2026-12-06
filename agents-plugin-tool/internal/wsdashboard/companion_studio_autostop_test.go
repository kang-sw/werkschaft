package wsdashboard

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type studioConnectedWriter struct {
	*httptest.ResponseRecorder
	once      sync.Once
	connected chan struct{}
}

func (w *studioConnectedWriter) Flush() {
	w.ResponseRecorder.Flush()
	w.once.Do(func() { close(w.connected) })
}

// openStudioStream returns only after the real SSE handler has counted this
// client and flushed its connected frame. Closing joins its deferred cleanup.
func openStudioStream(t *testing.T, f companionClipFixture, pack string) (func(), <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := authRequest(http.MethodGet, companionStudioRoute+"/events?pack_id="+pack, "").WithContext(ctx)
	r.AddCookie(f.cookie)
	w := &studioConnectedWriter{ResponseRecorder: httptest.NewRecorder(), connected: make(chan struct{})}
	done := make(chan struct{})
	go func() { defer close(done); f.d.Handler().ServeHTTP(w, r) }()
	closeStream := func() { cancel(); wstestutil.WaitSignal(t, "Studio stream disconnect completes", done) }
	t.Cleanup(closeStream)
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case <-w.connected:
	case <-done:
		t.Fatalf("Studio stream refused: %d %s", w.Code, w.Body.String())
	case <-timer.C:
		t.Fatal("Studio stream did not connect")
	}
	return closeStream, done
}

func studioStopFixture(t *testing.T, grace time.Duration) (companionClipFixture, chan string) {
	t.Helper()
	f := newCompanionClipFixture(t, "")
	f.d.stop = make(chan struct{})
	f.d.studioStopGrace = grace
	companionStudioBind(t, f)
	stops := make(chan string, 8)
	f.d.SetCompanionStudioStop(func(id string) { stops <- id })
	t.Cleanup(func() {
		close(f.d.stop)
		f.d.cancelCompanionStudioStops()
	})
	return f, stops
}

func expectStudioStop(t *testing.T, stops <-chan string, want string) {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case got := <-stops:
		if got != want {
			t.Fatalf("stopped %q, want %q", got, want)
		}
	case <-timer.C:
		t.Fatalf("no stop for %s", want)
	}
}

func studioHubState(h *companionStudioEventHub) (int, uint64, *time.Timer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.clients, h.disconnectGen, h.stopTimer
}

func noStudioStop(t *testing.T, stops <-chan string) {
	t.Helper()
	select {
	case id := <-stops:
		t.Fatalf("unexpected stop: %s", id)
	default:
	}
}

func TestCompanionStudioDisconnectStopsAfterGrace(t *testing.T) {
	f, stops := studioStopFixture(t, 20*time.Millisecond)
	closeStream, _ := openStudioStream(t, f, "studio")
	closeStream()
	expectStudioStop(t, stops, "studio-reply")
	clients, _, timer := studioHubState(f.d.companionStudioHub("studio"))
	if clients != 0 || timer != nil {
		t.Fatalf("completed grace left clients=%d timer=%v", clients, timer)
	}
}

func TestCompanionStudioReconnectCancelsGrace(t *testing.T) {
	// A long injected grace keeps expiry under test control; invoke the callback
	// directly below to prove a stale generation cannot stop the new connection.
	f, stops := studioStopFixture(t, time.Hour)
	closeFirst, _ := openStudioStream(t, f, "studio")
	closeFirst()
	h := f.d.companionStudioHub("studio")
	_, gen, pending := studioHubState(h)
	if pending == nil {
		t.Fatal("disconnect did not schedule grace")
	}
	closeSecond, _ := openStudioStream(t, f, "studio")
	clients, nextGen, timer := studioHubState(h)
	if clients != 1 || nextGen <= gen || timer != nil || pending.Stop() {
		t.Fatalf("reconnect failed cancellation: clients=%d gen=%d->%d timer=%v", clients, gen, nextGen, timer)
	}
	f.d.stopDisconnectedCompanionStudio("studio", h, gen)
	noStudioStop(t, stops)
	closeSecond()
	// With zero clients again, only the generation protects the old callback.
	f.d.stopDisconnectedCompanionStudio("studio", h, gen)
	noStudioStop(t, stops)
}

func TestCompanionStudioSecondTabKeepsProcess(t *testing.T) {
	f, stops := studioStopFixture(t, time.Hour)
	closeFirst, _ := openStudioStream(t, f, "studio")
	_, _ = openStudioStream(t, f, "studio")
	closeFirst()
	h := f.d.companionStudioHub("studio")
	clients, gen, timer := studioHubState(h)
	if clients != 1 || timer != nil {
		t.Fatalf("remaining tab: clients=%d timer=%v", clients, timer)
	}
	f.d.stopDisconnectedCompanionStudio("studio", h, gen)
	noStudioStop(t, stops)
}

func TestCompanionStudioPackSwitchStopsAbandonedPack(t *testing.T) {
	f, stops := studioStopFixture(t, 20*time.Millisecond)
	manifest := companionTestVRMManifest("other", "model.vrm", "")
	companionTestVRMPack(t, f.home, "other", manifest, syntheticVRM1GLB(), nil)
	f.d.companionPacks.reload(f.opts())
	f.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		return CompanionStudioSession{ReplyID: id + "-reply", SessionKey: id + "-key"}, nil
	})
	if w := f.author("POST", companionStudioRoute+"/session", "", []byte(`{"pack_id":"other"}`)); w.Code != 200 {
		t.Fatalf("bind other: %d %s", w.Code, w.Body.String())
	}
	closeFirst, _ := openStudioStream(t, f, "studio")
	closeFirst()
	_, _ = openStudioStream(t, f, "other")
	expectStudioStop(t, stops, "studio-reply")
	clients, gen, timer := studioHubState(f.d.companionStudioHub("other"))
	if clients != 1 || timer != nil {
		t.Fatalf("new pack clients=%d timer=%v", clients, timer)
	}
	f.d.stopDisconnectedCompanionStudio("other", f.d.companionStudioHub("other"), gen)
	noStudioStop(t, stops)
}

func TestCompanionStudioDaemonCloseCancelsGraceAndStreams(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Port: 0, Log: io.Discard, Config: f.d.config})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	f.d, f.cookie = d, authCookie(t, d)
	d.studioStopGrace = time.Hour
	companionStudioBind(t, f)
	stops := make(chan string, 8)
	d.SetCompanionStudioStop(func(id string) { stops <- id })
	closeFirst, _ := openStudioStream(t, f, "studio")
	closeFirst()
	h := d.companionStudioHub("studio")
	_, gen, pending := studioHubState(h)
	if pending == nil {
		t.Fatal("no pending grace")
	}
	// A second pack's live SSE must also unwind when the daemon stops.
	manifest := companionTestVRMManifest("other", "model.vrm", "")
	companionTestVRMPack(t, f.home, "other", manifest, syntheticVRM1GLB(), nil)
	d.companionPacks.reload(f.opts())
	_, done := openStudioStream(t, f, "other")
	d.Close()
	wstestutil.WaitSignal(t, "daemon Close unwinds Studio stream", done)
	clients, nextGen, timer := studioHubState(h)
	if clients != 0 || nextGen <= gen || timer != nil || pending.Stop() {
		t.Fatalf("Close left clients=%d gen=%d->%d timer=%v", clients, gen, nextGen, timer)
	}
	d.stopDisconnectedCompanionStudio("studio", h, gen)
	noStudioStop(t, stops)
}

// Execute the dispatched job only after reconnect, reproducing the gap between
// the timer's initial check and the runtime's asynchronous Stop.
func TestCompanionStudioReconnectInvalidatesDispatchedStop(t *testing.T) {
	f, _ := studioStopFixture(t, time.Hour)
	closeFirst, _ := openStudioStream(t, f, "studio")
	closeFirst()
	h := f.d.companionStudioHub("studio")
	_, gen, _ := studioHubState(h)
	var queued func(func())
	f.d.SetCompanionStudioGuardedStop(func(_ string, guard func(func())) { queued = guard })
	f.d.stopDisconnectedCompanionStudio("studio", h, gen)
	if queued == nil {
		t.Fatal("stop not dispatched")
	}
	closeSecond, _ := openStudioStream(t, f, "studio")
	defer closeSecond()
	stopped := false
	queued(func() { stopped = true })
	if stopped {
		t.Fatal("reconnect failed to invalidate dispatched stop")
	}
}
