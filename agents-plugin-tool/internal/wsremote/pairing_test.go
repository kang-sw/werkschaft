package wsremote

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPairingSealedVectors(t *testing.T) {
	v := readE2EVectors(t)
	p := v.Pairing
	hostPriv, hostPub := vectorBytes(t, v.HostPrivateKey), vectorBytes(t, v.HostPublicKey)
	devicePriv, devicePub := vectorBytes(t, v.DevicePrivateKey), vectorBytes(t, v.DevicePublicKey)
	client := PairClientPayload{devicePub, p["device_label"], p["device_kind"], p["client_nonce"]}
	got, err := sealClientBlob(hostPub, v.HostID, p["pairing_code"], client, vectorBytes(t, p["ephemeral_private_key"]), vectorBytes(t, p["client_blob_nonce"]))
	if err != nil || got != p["client_blob"] {
		t.Fatalf("client blob vector mismatch: %v", err)
	}
	opened, err := OpenClientBlob(hostPriv, v.HostID, p["pairing_code"], got)
	if err != nil || !reflect.DeepEqual(opened, client) {
		t.Fatalf("client payload mismatch: %v", err)
	}
	key, err := sharedKey(vectorBytes(t, p["ephemeral_private_key"]), hostPub, v.HostID+":"+p["pairing_code"], pairClientInfo)
	if err != nil || !bytes.Equal(key, vectorBytes(t, p["client_key"])) {
		t.Fatalf("client key mismatch: %v", err)
	}
	var wrapper pairClientWrapper
	if err = json.Unmarshal(vectorBytes(t, got), &wrapper); err != nil {
		t.Fatal(err)
	}
	if wrapper.EphPub != p["ephemeral_public_key"] {
		t.Fatal("ephemeral public key mismatch")
	}
	plain, err := openWire(key, wrapper.CT, []byte(p["client_aad"]))
	if err != nil || string(plain) != p["client_plaintext"] {
		t.Fatalf("client wire schema/AAD mismatch: %v", err)
	}
	reply := PairHostReply{v.HostID, p["host_name"], v.SlotID, p["slot_token"]}
	got, err = sealHostReplyBlob(hostPriv, devicePub, v.HostID, p["pairing_code"], client.Nonce, reply, vectorBytes(t, p["reply_blob_nonce"]))
	if err != nil || got != p["host_reply_blob"] {
		t.Fatalf("host reply vector mismatch: %v", err)
	}
	openedReply, err := OpenHostReplyBlob(devicePriv, hostPub, v.HostID, p["pairing_code"], client.Nonce, got)
	if err != nil || !reflect.DeepEqual(openedReply, reply) {
		t.Fatalf("host reply open mismatch: %v", err)
	}
	key, err = sharedKey(devicePriv, hostPub, v.HostID+":"+p["pairing_code"]+":"+client.Nonce, pairReplyInfo)
	if err != nil || !bytes.Equal(key, vectorBytes(t, p["reply_key"])) {
		t.Fatalf("reply key mismatch: %v", err)
	}
	plain, err = openWire(key, got, []byte(p["reply_aad"]))
	if err != nil || string(plain) != p["reply_plaintext"] {
		t.Fatalf("reply wire schema/AAD mismatch: %v", err)
	}
	if SlotTokenHash(reply.SlotToken) != p["slot_token_hash"] {
		t.Fatal("slot bearer token hash mismatch")
	}
	for _, kind := range []string{"pwa", "desktop"} {
		client.DeviceKind = kind
		blob, err := SealClientBlob(hostPub, v.HostID, p["pairing_code"], client)
		if err != nil {
			t.Fatal(err)
		}
		got, err := OpenClientBlob(hostPriv, v.HostID, p["pairing_code"], blob)
		if err != nil || !reflect.DeepEqual(got, client) {
			t.Fatalf("client random nonce round trip: %v", err)
		}
	}
	blob, err := SealHostReplyBlob(hostPriv, devicePub, v.HostID, p["pairing_code"], client.Nonce, reply)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenHostReplyBlob(devicePriv, hostPub, v.HostID, p["pairing_code"], client.Nonce, blob); err != nil || got != reply {
		t.Fatalf("reply random nonce round trip: %v", err)
	}
}

func TestPairingRejectsMalformedAndUnboundBlobs(t *testing.T) {
	v := readE2EVectors(t)
	p := v.Pairing
	hostPriv, hostPub := vectorBytes(t, v.HostPrivateKey), vectorBytes(t, v.HostPublicKey)
	devicePriv, devicePub := vectorBytes(t, v.DevicePrivateKey), vectorBytes(t, v.DevicePublicKey)
	for _, blob := range []string{p["client_blob"] + "=", p["client_blob"] + "\n", "e30", "A", base64.RawURLEncoding.EncodeToString([]byte(`{"v":2}`))} {
		if _, err := OpenClientBlob(hostPriv, v.HostID, p["pairing_code"], blob); err == nil {
			t.Fatal("accepted invalid client wrapper")
		}
	}
	if _, err := OpenClientBlob(hostPriv, v.HostID, "other-code", p["client_blob"]); err == nil {
		t.Fatal("accepted client blob bound to another pairing code")
	}
	if _, err := OpenClientBlob(hostPriv, "host-other", p["pairing_code"], p["client_blob"]); err == nil {
		t.Fatal("accepted client blob bound to another host")
	}
	for _, values := range [][3]string{
		{v.HostID, "other-code", p["client_nonce"]}, {"host-other", p["pairing_code"], p["client_nonce"]},
		{v.HostID, p["pairing_code"], base64.RawURLEncoding.EncodeToString(make([]byte, 16))},
		{v.HostID, p["pairing_code"], "bad"},
	} {
		if _, err := OpenHostReplyBlob(devicePriv, hostPub, values[0], values[1], values[2], p["host_reply_blob"]); err == nil {
			t.Fatal("accepted reply with mismatched context")
		}
	}
	client := PairClientPayload{devicePub, "phone", "pwa", p["client_nonce"]}
	for _, mutate := range []func(*PairClientPayload){
		func(p *PairClientPayload) { p.DeviceKind = "other" }, func(p *PairClientPayload) { p.Nonce = "bad" },
		func(p *PairClientPayload) { p.DevicePublicKey = make([]byte, 32) },
	} {
		bad := client
		mutate(&bad)
		if _, err := SealClientBlob(hostPub, v.HostID, p["pairing_code"], bad); err == nil {
			t.Fatal("accepted malformed client payload")
		}
	}
	// Seal malformed plaintext directly to ensure validation is also applied on
	// receive, rather than relying on a cooperating sender's helper.
	key := vectorBytes(t, p["client_key"])
	for _, bad := range []string{
		strings.Replace(p["client_plaintext"], `"pwa"`, `"phone"`, 1),
		strings.Replace(p["client_plaintext"], `"v":1`, `"v":2`, 1),
		strings.Replace(p["client_plaintext"], v.DevicePublicKey, base64.RawURLEncoding.EncodeToString(make([]byte, 32)), 1),
	} {
		ct, err := sealWire(key, vectorBytes(t, p["client_blob_nonce"]), []byte(bad), []byte(p["client_aad"]))
		if err != nil {
			t.Fatal(err)
		}
		w, _ := json.Marshal(pairClientWrapper{1, p["ephemeral_public_key"], ct})
		if _, err = OpenClientBlob(hostPriv, v.HostID, p["pairing_code"], base64.RawURLEncoding.EncodeToString(w)); err == nil {
			t.Fatal("accepted malformed decrypted client payload")
		}
	}
	for _, bad := range []PairHostReply{
		{v.HostID, "PC", LocalDrawerClientID, p["slot_token"]}, {"wrong-host", "PC", v.SlotID, p["slot_token"]},
		{v.HostID, "PC", v.SlotID, "bad-token"},
	} {
		if _, err := SealHostReplyBlob(hostPriv, devicePub, v.HostID, p["pairing_code"], p["client_nonce"], bad); err == nil {
			t.Fatal("accepted malformed reply payload")
		}
	}
	wire := vectorBytes(t, p["host_reply_blob"])
	wire[len(wire)-1] ^= 1
	if _, err := OpenHostReplyBlob(devicePriv, hostPub, v.HostID, p["pairing_code"], p["client_nonce"], base64.RawURLEncoding.EncodeToString(wire)); err == nil {
		t.Fatal("accepted tampered host reply")
	}
}

func TestPairingURI(t *testing.T) {
	v := readE2EVectors(t)
	p := PairURI{"https://relay.example/base", v.HostID, vectorBytes(t, v.HostPublicKey), v.Pairing["pairing_code"], "PC & 세계 + ?"}
	uri, err := FormatPairURI(p)
	if err != nil {
		t.Fatal(err)
	}
	expected := "ws-pair://v1?relay=https%3A%2F%2Frelay.example%2Fbase&host=" + p.HostID + "&pk=" + v.HostPublicKey + "&code=" + p.PairingCode + "&name=" + url.QueryEscape(p.HostName)
	if uri != expected {
		t.Fatalf("URI layout mismatch: %s", uri)
	}
	got, err := ParsePairURI(uri)
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatalf("URI round trip: %v", err)
	}
	for _, bad := range []string{
		strings.Replace(uri, "ws-pair://v1", "https://v1", 1), uri + "#secret", uri + "&code=other",
		strings.Replace(uri, "v1?", "v1/path?", 1), strings.Replace(uri, "v1?", "user@v1?", 1),
		strings.Replace(uri, "&name=", "&unknown=", 1), strings.Replace(uri, v.HostPublicKey, v.HostPublicKey+"%3D", 1),
		strings.Replace(uri, "https%3A%2F%2Frelay.example%2Fbase", "ws%3A%2F%2F192.168.1.2", 1),
	} {
		if _, err := ParsePairURI(bad); err == nil {
			t.Errorf("accepted malformed URI: %s", bad)
		}
	}
	for _, relay := range []string{"http://127.0.0.1:8080", "ws://[::1]:8080", "wss://relay.example"} {
		p.RelayURL = relay
		uri, err := FormatPairURI(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ParsePairURI(uri); err != nil {
			t.Fatal(err)
		}
	}
}

type pairingFixture struct {
	store   *BridgeStore
	relay   *wsremoterelay.Server
	data    *wsremoterelay.MemoryStore
	server  *httptest.Server
	manager *PairingManager
	client  *RelayHTTPClient
}

func newPairingFixture(t *testing.T, store *BridgeStore, wrap func(http.Handler) http.Handler) pairingFixture {
	t.Helper()
	data := wsremoterelay.NewMemoryStore()
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{HostToken: "host-secret", Store: data})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	var handler http.Handler = relay
	if wrap != nil {
		handler = wrap(handler)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewRelayHTTPClient(server.URL, store.HostIdentity().HostID, "host-secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return pairingFixture{store, relay, data, server, NewPairingManager(store, client), client}
}

func (f pairingFixture) redeem(t *testing.T) (PairingCreateResult, string, []byte, PairClientPayload) {
	t.Helper()
	ctx := context.Background()
	result, err := f.manager.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.ExpiresAt.IsZero() || !result.ExpiresAt.After(time.Now()) || !strings.HasPrefix(result.QRSVG, "<svg") {
		t.Fatal("incomplete pair creation response")
	}
	parsed, err := ParsePairURI(result.PairURI)
	if err != nil || parsed.HostID != f.store.HostIdentity().HostID {
		t.Fatalf("invalid created pair URI: %v", err)
	}
	device, err := ecdh.X25519().GenerateKey(bytes.NewReader(bytes.Repeat([]byte{0x37}, 64)))
	if err != nil {
		t.Fatal(err)
	}
	payload := PairClientPayload{device.PublicKey().Bytes(), "phone 세계", "pwa", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 16))}
	blob, err := SealClientBlob(parsed.HostPublicKey, parsed.HostID, parsed.PairingCode, payload)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"pairing_code": result.PairingCode, "client_blob": blob})
	resp, err := f.server.Client().Post(f.server.URL+"/v1/hosts/"+parsed.HostID+"/pair/redeem", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("redeem status %d", resp.StatusCode)
	}
	return result, blob, device.Bytes(), payload
}

func TestPairingConcurrentApprovalDeduplicatesLiveAndPending(t *testing.T) {
	store := testBridgeStore(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var releases sync.Once
	t.Cleanup(func() { releases.Do(func() { close(release) }) })
	var approvals atomic.Int64
	f := newPairingFixture(t, store, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/pair/approve") {
				if approvals.Add(1) == 1 {
					close(entered)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				var req map[string]string
				if err = json.Unmarshal(body, &req); err != nil {
					t.Error(err)
				}
				d, ok := store.Device(req["slot_id"])
				if !ok || SlotTokenHash(d.SlotToken) != req["slot_token_hash"] {
					t.Error("device not durably available before relay approval")
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				<-release
			}
			next.ServeHTTP(w, r)
		})
	})
	result, blob, private, client := f.redeem(t)
	type outcome struct {
		device PairedDevice
		err    error
	}
	results := make(chan outcome, 16)
	for i := 0; i < 16; i++ {
		go func() {
			d, err := f.manager.Approve(context.Background(), result.PairingCode, blob)
			results <- outcome{d, err}
		}()
	}
	wstestutil.WaitSignal(t, "first pairing approval reaches relay", entered)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.manager.Approve(cancelled, result.PairingCode, blob); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled coalesced call: %v", err)
	}
	recovered := make(chan struct{})
	var recoverErr error
	go func() { recoverErr = f.manager.RecoverPending(context.Background()); close(recovered) }()
	releases.Do(func() { close(release) })
	var first PairedDevice
	for i := 0; i < 16; i++ {
		var got outcome
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		select {
		case got = <-results:
		case <-timer.C:
			timer.Stop()
			t.Fatal("approval did not finish")
		}
		timer.Stop()
		if got.err != nil {
			t.Fatal(got.err)
		}
		if i == 0 {
			first = got.device
		} else if !reflect.DeepEqual(first, got.device) {
			t.Fatal("approval minted duplicate device")
		}
	}
	wstestutil.WaitSignal(t, "pending pairing recovery completed", recovered)
	if recoverErr != nil || approvals.Load() != 1 || len(store.ListDevices()) != 1 {
		t.Fatalf("dedup/recovery: approvals=%d, err=%v", approvals.Load(), recoverErr)
	}
	if !regexp.MustCompile(`^dev-[a-f0-9]{24}$`).MatchString(first.SlotID) || first.DeviceID != first.SlotID {
		t.Fatal("invalid minted slot identity")
	}
	if b, err := decodeBase64URL(first.SlotToken, 32); err != nil || len(b) != 32 {
		t.Fatal("invalid minted slot token")
	}
	pair, ok, err := f.data.Pair(store.HostIdentity().HostID, result.PairingCode)
	if err != nil || !ok || pair.Status != "approved" {
		t.Fatalf("relay did not approve: %v", err)
	}
	reply, err := OpenHostReplyBlob(private, store.HostIdentity().PublicKey, store.HostIdentity().HostID, result.PairingCode, client.Nonce, pair.HostReplyBlob)
	if err != nil || reply.SlotID != first.SlotID || reply.SlotToken != first.SlotToken {
		t.Fatalf("relay host reply is not decryptable by paired device: %v", err)
	}
	if _, err := f.manager.Approve(context.Background(), result.PairingCode, blob+"A"); err == nil {
		t.Fatal("accepted changed redemption under completed code")
	}
	if _, err := f.manager.Approve(context.Background(), result.PairingCode, blob); err != nil || approvals.Load() != 1 {
		t.Fatalf("completed dedup entry lost: %v", err)
	}
}

func TestPairingApprovalRetainedAndRetry(t *testing.T) {
	store := testBridgeStore(t)
	var fail atomic.Bool
	fail.Store(true)
	f := newPairingFixture(t, store, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/pair/approve") && fail.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"error":"store_error"}`)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	result, blob, _, _ := f.redeem(t)
	if _, err := f.manager.Approve(context.Background(), result.PairingCode, blob); err == nil || strings.Contains(err.Error(), result.PairingCode) || strings.Contains(err.Error(), blob) {
		t.Fatalf("expected redacted approval failure, got %v", err)
	}
	if len(store.ListDevices()) != 1 || len(f.manager.codes) != 0 {
		t.Fatal("failed approval must retain the device and release dedup entry")
	}
	fail.Store(false)
	if _, err := f.manager.Approve(context.Background(), result.PairingCode, blob); err != nil || len(store.ListDevices()) != 1 {
		t.Fatalf("approval retry failed: %v", err)
	}
}

func TestPairingPendingRecoveryAcrossBridgeStoreReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), BridgeDBName)
	store, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{DefaultHostName: "reopened PC"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f := newPairingFixture(t, store, nil)
	result, _, private, client := f.redeem(t)
	host := store.HostIdentity()
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.manager = NewPairingManager(store, f.client)
	if err = f.manager.RecoverPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	devices := store.ListDevices()
	if len(devices) != 1 || devices[0].Kind != client.DeviceKind || !bytes.Equal(devices[0].PublicKey, client.DevicePublicKey) {
		t.Fatal("pending pair not recovered")
	}
	pair, ok, err := f.data.Pair(host.HostID, result.PairingCode)
	if err != nil || !ok {
		t.Fatalf("missing recovered pair: %v", err)
	}
	reply, err := OpenHostReplyBlob(private, host.PublicKey, host.HostID, result.PairingCode, client.Nonce, pair.HostReplyBlob)
	if err != nil || reply.SlotToken != devices[0].SlotToken {
		t.Fatalf("recovered reply: %v", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// SQLite retains the instant in UTC; a process-local monotonic reading
	// from time.Now is deliberately absent after recovery.
	devices[0].PairedAt = devices[0].PairedAt.UTC()
	if got := store.ListDevices(); !reflect.DeepEqual(got, devices) {
		t.Fatal("approved keys/tokens did not survive reopen")
	}
	before := store.Counters()
	if err = NewPairingManager(store, f.client).RecoverPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := store.Counters(); after != before {
		t.Fatalf("empty recovery touched bridge disk: before=%+v after=%+v", before, after)
	}
}

func TestPairingApprovalCacheBoundAndExpiry(t *testing.T) {
	f := newPairingFixture(t, testBridgeStore(t), nil)
	now := time.Now()
	f.manager.now = func() time.Time { return now }
	for i := 0; i < 256; i++ {
		f.manager.codes["code-"+string(rune(i))] = &pairApproval{expires: now.Add(5 * time.Minute)}
	}
	if _, err := f.manager.Approve(context.Background(), "new-code", "bad"); err == nil || !strings.Contains(err.Error(), "capacity") {
		t.Fatalf("approval cache unbounded: %v", err)
	}
	now = now.Add(5 * time.Minute)
	if _, err := f.manager.Approve(context.Background(), "new-code", "bad"); err == nil || strings.Contains(err.Error(), "capacity") {
		t.Fatalf("expired cache not released: %v", err)
	}
	if len(f.manager.codes) != 0 {
		t.Fatal("expired/failed cache entries retained")
	}
}

func TestPairingLostApprovalResponseRetainsCommittedDevice(t *testing.T) {
	store := testBridgeStore(t)
	f := newPairingFixture(t, store, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/pair/approve") {
				committed := httptest.NewRecorder()
				next.ServeHTTP(committed, r)
				if committed.Code == http.StatusOK {
					w.WriteHeader(http.StatusGatewayTimeout)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	result, blob, private, client := f.redeem(t)
	if _, err := f.manager.Approve(context.Background(), result.PairingCode, blob); err == nil {
		t.Fatal("lost response reported success")
	}
	devices := store.ListDevices()
	if len(devices) != 1 {
		t.Fatalf("committed device dropped: %d", len(devices))
	}
	pair, ok, err := f.data.Pair(store.HostIdentity().HostID, result.PairingCode)
	if err != nil || !ok {
		t.Fatalf("pair: %v", err)
	}
	reply, err := OpenHostReplyBlob(private, store.HostIdentity().PublicKey, store.HostIdentity().HostID, result.PairingCode, client.Nonce, pair.HostReplyBlob)
	if err != nil || reply.SlotID != devices[0].SlotID || reply.SlotToken != devices[0].SlotToken {
		t.Fatalf("host lost phone credentials: %v", err)
	}
	if err := NewPairingManager(store, f.client).RecoverPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := store.ListDevices(); !reflect.DeepEqual(got, devices) {
		t.Fatal("recovery changed committed authorization")
	}
}

func TestPairingExistingRelaySlotRotatesCredentials(t *testing.T) {
	store := testBridgeStore(t)
	f := newPairingFixture(t, store, nil)
	first, blob, _, _ := f.redeem(t)
	old, err := f.manager.Approve(context.Background(), first.PairingCode, blob)
	if err != nil {
		t.Fatal(err)
	}
	// The fixture redeems each new pair with the same device public key.
	next, blob, private, client := f.redeem(t)
	device, err := f.manager.Approve(context.Background(), next.PairingCode, blob)
	if err != nil {
		t.Fatal(err)
	}
	if device.DeviceID != old.DeviceID || device.SlotID == old.SlotID || device.SlotToken == old.SlotToken {
		t.Fatal("re-pair did not retain device identity and rotate slot credentials")
	}
	if devices := store.ListDevices(); len(devices) != 1 || !reflect.DeepEqual(devices[0], device) {
		t.Fatalf("updated credentials not persisted: %v", devices)
	}
	host := store.HostIdentity()
	pair, ok, err := f.data.Pair(host.HostID, next.PairingCode)
	if err != nil || !ok || pair.Status != "approved" {
		t.Fatalf("new pair not approved: %+v %v", pair, err)
	}
	reply, err := OpenHostReplyBlob(private, host.PublicKey, host.HostID, next.PairingCode, client.Nonce, pair.HostReplyBlob)
	if err != nil || reply.SlotID != device.SlotID || reply.SlotToken != device.SlotToken {
		t.Fatalf("phone did not receive rotated credentials: %v", err)
	}
	slots, err := f.data.Slots(host.HostID)
	if err != nil || len(slots) != 1 || slots[0].SlotID != device.SlotID {
		t.Fatalf("superseded slot not revoked: %+v %v", slots, err)
	}
}

func TestPairingRejectsUndecryptableRedeemedBlob(t *testing.T) {
	store := testBridgeStore(t)
	f := newPairingFixture(t, store, nil)
	result, _, _, _ := f.redeem(t)
	if _, err := f.manager.Approve(context.Background(), result.PairingCode, "undecryptable"); err == nil {
		t.Fatal("invalid blob accepted")
	}
	pending, err := f.client.PairPending(context.Background())
	if err != nil || len(pending) != 0 {
		t.Fatalf("terminal pair still pending: %v %v", pending, err)
	}
	if err := f.manager.RecoverPending(context.Background()); err != nil {
		t.Fatalf("terminal pair kept recovery alive: %v", err)
	}
	if len(store.ListDevices()) != 0 {
		t.Fatal("invalid blob authorized a device")
	}
}

func TestPairingRotationCleanupAfterRetry(t *testing.T) {
	for _, loseResponse := range []bool{false, true} {
		for _, failRevoke := range []bool{false, true} {
			t.Run(fmt.Sprintf("lost=%t/revokeFailure=%t", loseResponse, failRevoke), func(t *testing.T) {
				store := testBridgeStore(t)
				var approvals, revocations atomic.Int64
				f := newPairingFixture(t, store, func(next http.Handler) http.Handler {
					return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/slots/") {
							revocations.Add(1)
							if failRevoke {
								w.WriteHeader(http.StatusBadGateway)
								return
							}
						}
						if strings.HasSuffix(r.URL.Path, "/pair/approve") && approvals.Add(1) == 3 && loseResponse {
							committed := httptest.NewRecorder()
							next.ServeHTTP(committed, r)
							if committed.Code != http.StatusOK {
								t.Errorf("retry did not commit: %d", committed.Code)
							}
							w.WriteHeader(http.StatusGatewayTimeout)
							return
						}
						next.ServeHTTP(w, r)
					})
				})
				var warnings []string
				f.manager.warn = func(message string) { warnings = append(warnings, message) }
				first, blob, _, _ := f.redeem(t)
				old, err := f.manager.Approve(context.Background(), first.PairingCode, blob)
				if err != nil {
					t.Fatal(err)
				}
				next, blob, private, client := f.redeem(t)
				device, err := f.manager.Approve(context.Background(), next.PairingCode, blob)
				if (err != nil) != loseResponse {
					t.Fatalf("approval error = %v", err)
				}
				if revocations.Load() != 1 {
					t.Fatalf("revocations = %d", revocations.Load())
				}
				if device.DeviceID != old.DeviceID || device.SlotID == old.SlotID {
					t.Fatal("credentials not rotated")
				}
				if devices := store.ListDevices(); len(devices) != 1 || !reflect.DeepEqual(devices[0], device) {
					t.Fatal("replacement not retained")
				}
				host := store.HostIdentity()
				pair, ok, err := f.data.Pair(host.HostID, next.PairingCode)
				if err != nil || !ok {
					t.Fatalf("pair: %v", err)
				}
				reply, err := OpenHostReplyBlob(private, host.PublicKey, host.HostID, next.PairingCode, client.Nonce, pair.HostReplyBlob)
				if err != nil || reply.SlotID != device.SlotID || reply.SlotToken != device.SlotToken {
					t.Fatalf("committed credentials: %v", err)
				}
				slots, err := f.data.Slots(host.HostID)
				if err != nil {
					t.Fatal(err)
				}
				wantSlots := 1
				if failRevoke {
					wantSlots = 2
				}
				if len(slots) != wantSlots {
					t.Fatalf("slots = %d, want %d", len(slots), wantSlots)
				}
				if failRevoke {
					if !reflect.DeepEqual(warnings, []string{"remote superseded pairing slot cleanup failed"}) {
						t.Fatalf("warnings = %v", warnings)
					}
				} else if len(warnings) != 0 {
					t.Fatalf("unexpected warnings: %v", warnings)
				}
			})
		}
	}
}
