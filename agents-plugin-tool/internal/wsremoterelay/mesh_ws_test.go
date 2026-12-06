package wsremoterelay

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func meshTestServer(t *testing.T, store Store) (*Server, *httptest.Server, account.SignedMeshPause) {
	t.Helper()
	s := newAccountTestServer(t, store, &fakeClock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
	root, host := accountKey(1), accountKey(2)
	cert := bootstrapTestAccount(t, s, root, host)
	id, err := account.RecordID(cert.Record)
	if err != nil {
		t.Fatal(err)
	}
	for i, hostID := range []string{"hostbbbb", "hostcccc"} {
		c := accountCert(t, root, accountKey(byte(i+3)), root, "host", hostID, "token-"+hostID, "root:"+accountPub(root))
		accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/certs", "", c, account.RequestHeaders{}), 201)
	}
	p, err := account.SignMeshPause(host, account.MeshPause{AccountID: s.account.roster.AccountID(), PauseSeq: 1, Paused: true, Issuer: "cert:" + id})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s)
	t.Cleanup(h.Close)
	return s, h, p
}

func TestMeshReplayFitsAllSourcesAndPrecedesLive(t *testing.T) {
	store := NewMemoryStore()
	s, h, _ := meshTestServer(t, store)
	for _, src := range []string{"hostcccc", "hostaaaa"} {
		for seq := 1; seq <= QueueCapacity; seq++ {
			if _, _, err := store.MeshAppend("hostbbbb", src, fmt.Sprintf("%s-%d", src, seq), "", s.now()); err != nil {
				t.Fatal(err)
			}
		}
	}
	a, _ := dialSocket(t, h.URL+"/v1/mesh/ws", "token-a", "bearer")
	expectType(t, a, "flush_complete")
	b, _ := dialSocket(t, h.URL+"/v1/mesh/ws", "token-hostbbbb", "protocol")
	// The accepted frame proves a live send reached the serialization boundary.
	// Its destination delivery must remain behind both retained source queues.
	a.send(t, `{"type":"send","dst_host":"hostbbbb","envelope_id":"live","ciphertext":""}`)
	if f := expectType(t, a, "accepted"); f["seq"] != float64(QueueCapacity+1) {
		t.Fatal(f)
	}
	for _, src := range []string{"hostaaaa", "hostcccc"} {
		for seq := 1; seq <= QueueCapacity; seq++ {
			f := expectType(t, b, "envelope")
			if f["src_host"] != src || f["seq"] != float64(seq) || f["ciphertext"] != "" {
				t.Fatalf("replay %s/%d: %v", src, seq, f)
			}
		}
	}
	f := expectType(t, b, "flush_complete")
	heads := f["heads"].(map[string]any)
	if heads["hostaaaa"] != float64(QueueCapacity) || heads["hostcccc"] != float64(QueueCapacity) {
		t.Fatal(f)
	}
	if f := expectType(t, b, "envelope"); f["envelope_id"] != "live" {
		t.Fatal(f)
	}
}

func TestMeshSocketWireFailuresAreIsolated(t *testing.T) {
	_, h, _ := meshTestServer(t, NewMemoryStore())
	a, _ := dialSocket(t, h.URL+"/v1/mesh/ws", "token-a", "bearer")
	expectType(t, a, "flush_complete")
	for _, text := range []string{"{", "null", "[]", `{"type":"unknown"}`, `{"type":"send","dst_host":"hostbbbb","envelope_id":3,"ciphertext":""}`, `{"type":"ack","src_host":"hostcccc","up_to_seq":null}`} {
		a.send(t, text)
		if f := expectType(t, a, "error"); f["code"] != "invalid_frame" {
			t.Fatal(f)
		}
	}
	// Unknown-source ACK is a no-op and the next ping proves it completed.
	a.send(t, `{"type":"ack","src_host":"host-missing","up_to_seq":999}`)
	a.send(t, "ping")
	if text, _ := a.receive(t); text != "pong" {
		t.Fatal(text)
	}
	if _, err := a.conn.Write([]byte{0x82, 0x80, 1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	if _, code := a.receive(t); code != 1000 {
		t.Fatalf("binary close %d", code)
	}
	a, _ = dialSocket(t, h.URL+"/v1/mesh/ws", "token-a", "bearer")
	expectType(t, a, "flush_complete")
	a.send(t, strings.Repeat("x", MaxFrameBytes+1))
	if _, code := a.receive(t); code != 1009 {
		t.Fatalf("oversized close %d", code)
	}
}

type meshFaultStore struct {
	*MemoryStore
	fail atomic.Bool
}

func (s *meshFaultStore) MeshAppend(dst, src, id, cipher string, now time.Time) (Envelope, bool, error) {
	if s.fail.Load() {
		return Envelope{}, false, errors.New("injected mesh append failure")
	}
	return s.MemoryStore.MeshAppend(dst, src, id, cipher, now)
}
func (s *meshFaultStore) CommitMeshPause(p account.SignedMeshPause) error {
	if s.fail.Load() {
		return errors.New("injected pause failure")
	}
	return s.MemoryStore.CommitMeshPause(p)
}

func TestMeshStoreFailuresPublishNeitherAcceptanceNorPause(t *testing.T) {
	store := &meshFaultStore{MemoryStore: NewMemoryStore()}
	s, h, pause := meshTestServer(t, store)
	a, _ := dialSocket(t, h.URL+"/v1/mesh/ws", "token-a", "bearer")
	expectType(t, a, "flush_complete")
	store.fail.Store(true)
	a.send(t, `{"type":"send","dst_host":"hostbbbb","envelope_id":"retry","ciphertext":"AQ"}`)
	if f := expectType(t, a, "error"); f["code"] != "store_error" || f["envelope_id"] != "retry" || f["dst_host"] != "hostbbbb" {
		t.Fatal(f)
	}
	accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/mesh-pause", "", pause, account.RequestHeaders{}), 500)
	// A ping on the same socket follows every possible broadcast; no pause frame
	// can hide behind the HTTP response or a scheduling-dependent negative wait.
	a.send(t, "ping")
	if text, _ := a.receive(t); text != "pong" {
		t.Fatal(text)
	}
	w := accountHTTPTest(t, s, "GET", "/v1/account/mesh-pause", "token-a", nil, account.RequestHeaders{})
	accountStatus(t, w, 200)
	var state map[string]any
	if json.Unmarshal(w.Body.Bytes(), &state) != nil || state["pause"] != nil {
		t.Fatal(w.Body.String())
	}
	store.fail.Store(false)
	a.send(t, `{"type":"send","dst_host":"hostbbbb","envelope_id":"retry","ciphertext":"AQ"}`)
	if f := expectType(t, a, "accepted"); f["seq"] != float64(1) {
		t.Fatal(f)
	}
	accountStatus(t, accountHTTPTest(t, s, "POST", "/v1/account/mesh-pause", "", pause, account.RequestHeaders{}), 201)
	expectType(t, a, "mesh_paused")
	inboxes, err := store.MeshReplay("hostbbbb", nil, s.now())
	if err != nil || len(inboxes) != 1 || len(inboxes[0].Envelopes) != 0 || inboxes[0].Head != 1 {
		t.Fatalf("pause purge: %+v %v", inboxes, err)
	}
}

func TestMeshPauseCORSOnMalformedClosedAndPreflight(t *testing.T) {
	s, _, _ := meshTestServer(t, NewMemoryStore())
	for _, closed := range []bool{false, true} {
		if closed {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		}
		for _, method := range []string{"POST", "GET", "OPTIONS"} {
			w := accountHTTPTest(t, s, method, "/v1/account/mesh-pause", "", map[string]any{}, account.RequestHeaders{})
			want := 400
			if method == "GET" {
				want = 401
			}
			if closed {
				want = 503
			}
			if method == "OPTIONS" {
				want = 204
			}
			accountStatus(t, w, want)
			if w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Headers") != "Content-Type, Authorization, X-WS-Device, X-WS-Timestamp, X-WS-Nonce, X-WS-Signature" {
				t.Fatal(w.Header())
			}
		}
	}
}
