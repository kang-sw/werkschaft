package wsremoterelay

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func testStore(t *testing.T, sqlite bool) Store {
	t.Helper()
	if !sqlite {
		s := NewMemoryStore()
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	s, err := OpenSQLite(filepath.Join(t.TempDir(), "queue.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
func testServer(t *testing.T, store Store) (*Server, *httptest.Server) {
	t.Helper()
	s, err := NewServer(Config{HostToken: "host-secret", Store: store})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s)
	t.Cleanup(func() { _ = s.Close(); h.Close() })
	return s, h
}
func socketFrame(t *testing.T, p *vectorSocket) map[string]any {
	t.Helper()
	text, code := p.receive(t)
	if code != 0 {
		t.Fatalf("unexpected close %d", code)
	}
	var f map[string]any
	if err := json.Unmarshal([]byte(text), &f); err != nil {
		t.Fatal(err)
	}
	return f
}
func expectType(t *testing.T, p *vectorSocket, kind string) map[string]any {
	t.Helper()
	f := socketFrame(t, p)
	if f["type"] != kind {
		t.Fatalf("want %s got %v", kind, f)
	}
	return f
}
func TestConcurrentStoreDedupeAndSequenceAllocation(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprint(sqlite), func(t *testing.T) {
			store := testStore(t, sqlite)
			if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("device-token")}); err != nil {
				t.Fatal(err)
			}
			const workers = 32
			start := make(chan struct{})
			done := make(chan struct{})
			results := make(chan error, workers)
			var wg sync.WaitGroup
			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					e, _, err := store.Append("hostaaaa", "phone", ToHost, "same", "YQ", time.Now())
					if err == nil && e.Seq != 1 {
						err = fmt.Errorf("duplicate allocated seq %d", e.Seq)
					}
					if err == nil {
						_, _, err = store.Append("hostaaaa", "phone", ToHost, fmt.Sprintf("unique-%d", i), "YQ", time.Now())
					}
					results <- err
				}(i)
			}
			close(start)
			go func() { wg.Wait(); close(done) }()
			wstestutil.WaitSignal(t, "concurrent atomic appends", done)
			close(results)
			for err := range results {
				if err != nil {
					t.Fatal(err)
				}
			}
			rows, head, _, err := store.Queue("hostaaaa", "", ToHost, 0, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if head != workers+1 || len(rows) != workers+1 {
				t.Fatalf("head %d rows %d", head, len(rows))
			}
			for i, e := range rows {
				if e.Seq != uint64(i+1) {
					t.Fatalf("unordered allocation %d: %v", i, e)
				}
			}
		})
	}
}

// A gate Store lets a send durably append while another socket is awaiting
// registration. The test observes that boundary rather than a timed absence.
type gateStore struct {
	Store
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *gateStore) Append(h, s string, d Direction, id, cipher string, now time.Time) (Envelope, bool, error) {
	if id == "live" {
		g.once.Do(func() { close(g.entered); <-g.release })
	}
	return g.Store.Append(h, s, d, id, cipher, now)
}
func TestReconnectFlushCannotRaceLiveDelivery(t *testing.T) {
	store := NewMemoryStore()
	if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("device-token")}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, _, err := store.Append("hostaaaa", "phone", ToHost, "before", "YQ", now); err != nil {
		t.Fatal(err)
	}
	gate := &gateStore{Store: store, entered: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate.release) }) }
	_, httpServer := testServer(t, gate)
	t.Cleanup(release)
	d, _ := dialSocket(t, httpServer.URL+"/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol")
	expectType(t, d, "flush_complete")
	d.send(t, `{"type":"send","envelope_id":"live","ciphertext":"YQ"}`)
	wstestutil.WaitSignal(t, "send entered atomic store boundary", gate.entered)
	// This second goroutine starts connecting while the send owns serialization.
	// Regardless of scheduling it must see before/live once, then flush.
	connected := make(chan struct{})
	var host *vectorSocket
	go func() {
		defer close(connected)
		host, _ = dialSocket(t, httpServer.URL+"/v1/hosts/hostaaaa/ws/host", "host-secret", "bearer")
	}()
	release()
	wstestutil.WaitSignal(t, "host upgrade and registration", connected)
	expectType(t, d, "accepted")
	first := expectType(t, host, "envelope")
	second := expectType(t, host, "envelope")
	if first["seq"] != float64(1) || second["seq"] != float64(2) {
		t.Fatalf("flush order: %v, %v", first, second)
	}
	expectType(t, host, "flush_complete")
	expectType(t, host, "device_online")
	// Same-socket heartbeat is a processing barrier proving no duplicate remains.
	host.send(t, "ping")
	text, code := host.receive(t)
	if text != "pong" || code != 0 {
		t.Fatalf("flush/live duplicated: %s %d", text, code)
	}
}

type failingStore struct{ Store }

func (f failingStore) Append(string, string, Direction, string, string, time.Time) (Envelope, bool, error) {
	return Envelope{}, false, errors.New("fixture durable write failure")
}
func TestFailedDurabilityCannotEmitAcceptedOrDelivery(t *testing.T) {
	store := NewMemoryStore()
	if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("device-token")}); err != nil {
		t.Fatal(err)
	}
	_, httpServer := testServer(t, failingStore{store})
	h, _ := dialSocket(t, httpServer.URL+"/v1/hosts/hostaaaa/ws/host", "host-secret", "bearer")
	expectType(t, h, "flush_complete")
	d, _ := dialSocket(t, httpServer.URL+"/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol")
	expectType(t, d, "flush_complete")
	expectType(t, h, "device_online")
	h.send(t, `{"type":"send","slot_id":"phone","envelope_id":"failure","ciphertext":"YQ"}`)
	f := expectType(t, h, "error")
	if f["code"] != "store_error" {
		t.Fatalf("durability failure %v", f)
	}
	d.send(t, "ping")
	text, code := d.receive(t)
	if text != "pong" || code != 0 {
		t.Fatalf("delivered an uncommitted envelope: %q/%d", text, code)
	}
	rows, head, _, err := store.Queue("hostaaaa", "phone", ToDevice, 0, time.Now())
	if err != nil || len(rows) != 0 || head != 0 {
		t.Fatalf("failed commit modified store %v %d %v", rows, head, err)
	}
}
func TestCloseJoinsSocketsRejectsRequestsAndIsIdempotent(t *testing.T) {
	store := NewMemoryStore()
	if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("device-token")}); err != nil {
		t.Fatal(err)
	}
	server, httpServer := testServer(t, store)
	d, _ := dialSocket(t, httpServer.URL+"/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol")
	expectType(t, d, "flush_complete")
	done := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- server.Close() }()
	}
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "all Close callers joined socket workers", done)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	_, code := d.receive(t)
	if code != 1001 {
		t.Fatalf("shutdown close %d", code)
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest("GET", "/v1/health", nil))
	if response.Code != 503 {
		t.Fatalf("health after close %d", response.Code)
	}
	if _, err := store.Slots("hostaaaa"); !errors.Is(err, ErrClosed) {
		t.Fatalf("store after close: %v", err)
	}
	server.mu.Lock()
	peers := len(server.peers)
	server.mu.Unlock()
	if peers != 0 {
		t.Fatalf("Close left %d workers", peers)
	}
}

func TestSQLiteDurabilityFailureDoesNotPublishCache(t *testing.T) {
	store := testStore(t, true).(*SQLiteStore)
	if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("device-token")}); err != nil {
		t.Fatal(err)
	}
	// Force writes to fail on the held connection, without replacing the Store's
	// methods: a real SQL commit failure must not update its cache or watermark.
	if _, err := store.db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Append("hostaaaa", "phone", ToHost, "failed", "YQ", time.Now()); err == nil {
		t.Fatal("expected SQLite write failure")
	}
	rows, head, _, err := store.Queue("hostaaaa", "", ToHost, 0, time.Now())
	if err != nil || len(rows) != 0 || head != 0 {
		t.Fatalf("published failed mutation rows=%v head=%d err=%v", rows, head, err)
	}
	if _, err := store.db.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	e, _, err := store.Append("hostaaaa", "phone", ToHost, "retry", "YQ", time.Now())
	if err != nil || e.Seq != 1 {
		t.Fatalf("retry seq=%d err=%v", e.Seq, err)
	}
}

func TestConfigValidationAndLowerCiphertextLimit(t *testing.T) {
	for _, config := range []Config{{}, {HostToken: "x", MaxEnvelopeBytes: -1}, {HostToken: "x", MaxEnvelopeBytes: 65537}} {
		if s, err := NewServer(config); err == nil {
			_ = s.Close()
			t.Fatalf("accepted bad config %#v", config)
		}
	}
	store := NewMemoryStore()
	if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("device-token")}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(Config{HostToken: "host-secret", Store: store, MaxEnvelopeBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s)
	t.Cleanup(func() { _ = s.Close(); server.Close() })
	h, _ := dialSocket(t, server.URL+"/v1/hosts/hostaaaa/ws/host", "host-secret", "bearer")
	expectType(t, h, "flush_complete")
	h.send(t, `{"type":"send","slot_id":"phone","envelope_id":"too-big","ciphertext":"YWI"}`)
	if f := expectType(t, h, "error"); f["code"] != "payload_too_large" {
		t.Fatalf("lower limit: %v", f)
	}
}

// Keep interface conformance checked next to lifecycle tests.
var _ io.Closer = (*Server)(nil)
var _ Store = (*MemoryStore)(nil)
var _ Store = (*SQLiteStore)(nil)

type replayGateStore struct {
	Store
	entered, release chan struct{}
	once             sync.Once
}

func (g *replayGateStore) Queue(host, slot string, d Direction, after uint64, now time.Time) ([]Envelope, uint64, uint64, error) {
	rows, head, earliest, err := g.Store.Queue(host, slot, d, after, now)
	if d == ToHost {
		g.once.Do(func() { close(g.entered); <-g.release })
	}
	return rows, head, earliest, err
}
func TestLiveDeliveryCannotOvertakeReplayFlush(t *testing.T) {
	store := NewMemoryStore()
	if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("device-token")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Append("hostaaaa", "phone", ToHost, "before", "YQ", time.Now()); err != nil {
		t.Fatal(err)
	}
	gate := &replayGateStore{Store: store, entered: make(chan struct{}), release: make(chan struct{})}
	_, server := testServer(t, gate)
	var once sync.Once
	release := func() { once.Do(func() { close(gate.release) }) }
	t.Cleanup(release)
	d, _ := dialSocket(t, server.URL+"/v1/hosts/hostaaaa/ws/device?slot=phone", "device-token", "protocol")
	expectType(t, d, "flush_complete")
	connected := make(chan struct{})
	var h *vectorSocket
	go func() {
		defer close(connected)
		h, _ = dialSocket(t, server.URL+"/v1/hosts/hostaaaa/ws/host", "host-secret", "bearer")
	}()
	wstestutil.WaitSignal(t, "replay snapshot entered", gate.entered)
	d.send(t, `{"type":"send","envelope_id":"live","ciphertext":"YQ"}`)
	release()
	wstestutil.WaitSignal(t, "replay registration finished", connected)
	first := expectType(t, h, "envelope")
	if first["seq"] != float64(1) {
		t.Fatalf("old envelope: %v", first)
	}
	expectType(t, h, "flush_complete")
	expectType(t, h, "device_online")
	next := expectType(t, h, "envelope")
	if next["seq"] != float64(2) {
		t.Fatalf("live envelope: %v", next)
	}
	expectType(t, d, "accepted")
	h.send(t, "ping")
	text, code := h.receive(t)
	if text != "pong" || code != 0 {
		t.Fatalf("duplicate after flush %q %d", text, code)
	}
}

func TestMissingDeviceCredentialCannotMatchEmptyTokenHash(t *testing.T) {
	store := NewMemoryStore()
	if err := store.SaveSlot("hostaaaa", Slot{"phone", tokenHash("")}); err != nil {
		t.Fatal(err)
	}
	_, server := testServer(t, store)
	_, status := dialSocket(t, server.URL+"/v1/hosts/hostaaaa/ws/device?slot=phone", "", "protocol")
	if status != 401 {
		t.Fatalf("missing credential returned %d", status)
	}
}
