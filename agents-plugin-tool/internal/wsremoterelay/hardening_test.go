package wsremoterelay

import (
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type stalledBody struct {
	entered, release chan struct{}
	once             sync.Once
}

func (b *stalledBody) Read([]byte) (int, error) {
	b.once.Do(func() { close(b.entered) })
	<-b.release
	return 0, io.EOF
}
func (b *stalledBody) Close() error { return nil }

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineRecorder) SetReadDeadline(at time.Time) error {
	w.deadlines = append(w.deadlines, at)
	return nil
}

func TestStalledBodyDoesNotBlockOtherTenants(t *testing.T) {
	s, h := testServer(t, NewMemoryStore())
	host, _ := dialSocket(t, h.URL+"/v1/hosts/otherhost/ws/host", "host-secret", "bearer")
	expectType(t, host, "flush_complete")
	b := &stalledBody{entered: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	release := func() { once.Do(func() { close(b.release) }) }
	defer release()
	done := make(chan struct{})
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest("POST", "/v1/hosts/hostaaaa/pair/redeem", b)
	go func() { defer close(done); s.ServeHTTP(w, req) }()
	wstestutil.WaitSignal(t, "decoder entered stalled body", b.entered)
	host.send(t, "ping")
	if text, code := host.receive(t); text != "pong" || code != 0 {
		t.Fatalf("ping %q %d", text, code)
	}
	health := httptest.NewRecorder()
	s.ServeHTTP(health, httptest.NewRequest("GET", "/v1/health", nil))
	if health.Code != 200 {
		t.Fatal(health.Code)
	}
	swept := make(chan struct{})
	go func() { s.Sweep(); close(swept) }()
	wstestutil.WaitSignal(t, "sweep while body stalled", swept)
	release()
	wstestutil.WaitSignal(t, "body handler joined", done)
	if len(w.deadlines) != 2 || w.deadlines[0].IsZero() || !w.deadlines[1].IsZero() {
		t.Fatalf("deadlines %v", w.deadlines)
	}
}

func TestSweepDeadlineSurvivesChurnAndPrunesIdleState(t *testing.T) {
	clock := &fakeClock{at: time.Now()}
	store := NewMemoryStore()
	defer store.Close()
	s := &Server{store: store, now: clock.Now, devices: map[deviceKey]*peer{}, buckets: map[string]*bucket{}, hosts: map[string]*peer{}, wake: make(chan struct{}, 1)}
	stale := &peer{host: "hostaaaa", slot: "old", lastSeen: clock.Now(), stop: make(chan struct{})}
	s.devices[deviceKey{"hostaaaa", "old"}] = stale
	if got := s.sweepDelay(); got != time.Minute {
		t.Fatal(got)
	}
	deadline := s.nextSweep
	for i := 0; i < 4; i++ {
		clock.Advance(25)
		key := deviceKey{"otherhost", "churn"}
		s.devices[key] = &peer{lastSeen: clock.Now()}
		s.wakeSweep()
		if got := s.sweepDelay(); s.nextSweep != deadline || got != max(0, deadline.Sub(clock.Now())) {
			t.Fatalf("churn reset deadline: %v", got)
		}
		delete(s.devices, key)
	}
	s.allow("redeem/randomhost", 10, 10.0/60)
	clock.Advance(61)
	if err := store.SavePair("hostaaaa", Pair{PairingCode: "expired", ExpiresAt: clock.Now().Add(-pairTombstoneGrace - time.Second)}); err != nil {
		t.Fatal(err)
	}
	s.Sweep()
	if stale.closeCode != 1001 || len(s.devices) != 0 || len(s.buckets) != 0 {
		t.Fatalf("stale=%d devices=%d buckets=%d", stale.closeCode, len(s.devices), len(s.buckets))
	}
	if _, ok, err := store.Pair("hostaaaa", "expired"); err != nil || ok {
		t.Fatalf("expired pair ok=%v err=%v", ok, err)
	}
}

func TestRelaySocketErrorPathsAndReplacement(t *testing.T) {
	store := NewMemoryStore()
	if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("device-token")}); err != nil {
		t.Fatal(err)
	}
	_, h := testServer(t, store)
	path := h.URL + "/v1/hosts/hostaaaa/ws/"
	old, _ := dialSocket(t, path+"host", "host-secret", "bearer")
	expectType(t, old, "flush_complete")
	host, _ := dialSocket(t, path+"host", "host-secret", "bearer")
	expectType(t, host, "flush_complete")
	if _, code := old.receive(t); code != 1000 {
		t.Fatal(code)
	}
	device, _ := dialSocket(t, path+"device?slot=phone", "device-token", "protocol")
	expectType(t, device, "flush_complete")
	expectType(t, host, "device_online")
	replacement, _ := dialSocket(t, path+"device?slot=phone", "device-token", "protocol")
	expectType(t, replacement, "flush_complete")
	if _, code := device.receive(t); code != 1000 {
		t.Fatal(code)
	}
	replacement.send(t, "ping")
	if text, _ := replacement.receive(t); text != "pong" {
		t.Fatal(text)
	}
	for _, text := range []string{"{", `{"type":"bogus"}`} {
		host.send(t, text)
		if f := expectType(t, host, "error"); f["code"] != "invalid_frame" {
			t.Fatal(f)
		}
	}
	host.send(t, `{"type":"send","slot_id":"phone","envelope_id":"!","ciphertext":"YQ"}`)
	if f := expectType(t, host, "error"); f["code"] != "invalid_envelope_id" {
		t.Fatal(f)
	}
	if _, status := dialSocket(t, path+"host?after_seq=bad", "host-secret", "bearer"); status != 400 {
		t.Fatal(status)
	}
	// Masked empty binary frame follows the existing text-only close behavior.
	if _, err := replacement.conn.Write([]byte{0x82, 0x80, 1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	if _, code := replacement.receive(t); code != 1000 {
		t.Fatal(code)
	}
}

func TestSlowConsumerGets1013(t *testing.T) {
	s := &Server{}
	p := &peer{out: make(chan any, 1), stop: make(chan struct{})}
	s.emit(p, "first")
	s.emit(p, "overflow")
	select {
	case <-p.stop:
	default:
		t.Fatal("consumer not stopped")
	}
	if p.closeCode != 1013 {
		t.Fatal(p.closeCode)
	}
}

func TestRelayHTTPErrorPaths(t *testing.T) {
	store := NewMemoryStore()
	s, _ := testServer(t, store)
	if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("device-token")}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []Pair{{PairingCode: "created", Status: "created", ExpiresAt: time.Now().Add(PairTTL)}, {PairingCode: "redeemed", Status: "redeemed", ExpiresAt: time.Now().Add(PairTTL)}} {
		if err := store.SavePair("hostaaaa", p); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		route, method, body, code string
		status                    int
	}{
		{"pair/create", "GET", "", "method_not_allowed", 405},
		{"pair/reject", "POST", `{"pairing_code":"created"}`, "not_pending", 409},
		{"pair/approve", "POST", `{"pairing_code":"redeemed","slot_id":"phone","slot_token_hash":"` + tokenHash("device-token") + `","host_reply_blob":"reply"}`, "slot_exists", 409},
		{"pair/redeem", "POST", `{} {}`, "invalid_body", 400},
		{"pair/redeem", "POST", strings.Repeat(" ", MaxFrameBytes+1), "invalid_body", 400},
	}
	for _, c := range cases {
		t.Run(c.code+c.route, func(t *testing.T) {
			req := httptest.NewRequest(c.method, "/v1/hosts/hostaaaa/"+c.route, strings.NewReader(c.body))
			req.Header.Set("Authorization", "Bearer host-secret")
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			if w.Code != c.status || !strings.Contains(w.Body.String(), c.code) {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestPairOnlyMaintenancePreservesExpiredBeforeSweep(t *testing.T) {
	clock := &fakeClock{at: time.Now()}
	store := NewMemoryStore()
	s, err := NewServer(Config{Store: store, HostToken: "host-secret", Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/hosts/hostaaaa/pair/create", nil)
	req.Header.Set("Authorization", "Bearer host-secret")
	s.ServeHTTP(w, req)
	if w.Code != 201 {
		t.Fatal(w.Code)
	}
	pairs, err := store.Pairs("hostaaaa")
	if err != nil || len(pairs) != 1 {
		t.Fatalf("pairs %v %v", pairs, err)
	}
	clock.Advance(PairTTL.Seconds() + 1)
	req = httptest.NewRequest("POST", "/v1/hosts/hostaaaa/pair/redeem", strings.NewReader(`{"pairing_code":"`+pairs[0].PairingCode+`","client_blob":"blob"}`))
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 410 {
		t.Fatalf("before sweep %d", w.Code)
	}
	s.mu.Lock()
	delay := s.sweepDelay()
	s.mu.Unlock()
	if delay < 0 {
		t.Fatal("pair-only maintenance stopped")
	}
	s.Sweep()
	w = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/v1/hosts/hostaaaa/pair/redeem", strings.NewReader(`{"pairing_code":"`+pairs[0].PairingCode+`","client_blob":"blob"}`))
	s.ServeHTTP(w, req)
	if w.Code != 410 {
		t.Fatalf("during grace %d", w.Code)
	}
	clock.Advance(pairTombstoneGrace.Seconds())
	s.Sweep()
	req = httptest.NewRequest("GET", "/v1/hosts/hostaaaa/pair/status?code="+pairs[0].PairingCode, nil)
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatalf("after grace %d", w.Code)
	}
	if _, ok, err := store.Pair("hostaaaa", pairs[0].PairingCode); err != nil || ok {
		t.Fatalf("prune ok=%v err=%v", ok, err)
	}
}
