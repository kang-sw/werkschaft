package wsremote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBridgeOfflinePushAndReconnectSnapshot(t *testing.T) {
	f := newBridgeTestFixture(t, true)
	f.start()
	one, two := f.pair(false), f.pair(false)
	_ = f.receive(one, "directory_snapshot")
	_ = f.receive(two, "directory_snapshot")
	push, ua, vapid := webPushFixture(t)
	type pushRequest struct {
		body []byte
		auth string
		err  error
	}
	requests := make(chan pushRequest, 4)
	pushServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		requests <- pushRequest{body, r.Header.Get("Authorization"), err}
		w.WriteHeader(http.StatusGone)
	}))
	defer pushServer.Close()
	push.Endpoint = pushServer.URL + "/private-push"
	subscription := PushSubscribeEnvelope{V: 1, Type: "push_subscribe", Push: PushSubscription{Endpoint: push.Endpoint, P256DH: push.P256DH, Auth: push.Auth, VAPIDPublicKey: push.VAPIDPublicKey, VAPIDPrivateJWK: json.RawMessage(push.VAPIDPrivateKey)}}
	for i, dev := range []*bridgeTestDevice{one, two} {
		f.send(dev, fmt.Sprintf("subscribe%d", i), subscription)
		wstestutil.Wait(t, "encrypted push subscription persisted", func() (bool, string) {
			d, ok := f.store.Device(dev.record.DeviceID)
			return ok && d.Push != nil, fmt.Sprintf("device=%v subscribed=%v", ok, d.Push != nil)
		})
	}
	f.send(one, "offline-message", bridgeTestMessage("offline-message", "offline-conversation", "session"))
	delivery := transportValue(t, f.deliveries)
	_ = f.receive(one, "receipt")
	_ = one.ws.Close()
	wstestutil.Wait(t, "device offline presence", func() (bool, string) { on := f.bridge.isOnline(one.record.SlotID); return !on, fmt.Sprint(on) })
	// Before and after a processed directory update, inspect the relay queue.
	before, _, _, err := f.relayStore.Queue(f.store.HostIdentity().HostID, one.record.SlotID, wsremoterelay.ToDevice, 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.directory.label("session", "newest label")
	f.bridge.NotifyTurnState("session", "busy")
	f.syncDirectory()
	f.advance(defaultDirectoryDebounceDelay)
	f.syncDirectory()
	wstestutil.Wait(t, "live online turn status", func() (bool, string) {
		rows, _, _, err := f.relayStore.Queue(f.store.HostIdentity().HostID, two.record.SlotID, wsremoterelay.ToDevice, 0, time.Now())
		found := false
		for _, r := range rows {
			p := f.open(two.record, two.key, TransportEnvelope{EnvelopeID: r.EnvelopeID, Ciphertext: r.Ciphertext})
			if p["type"] == "turn_status" && p["status"] == "turn_busy" {
				found = true
			}
		}
		return err == nil && found, fmt.Sprintf("online rows=%d err=%v", len(rows), err)
	})
	after, _, _, err := f.relayStore.Queue(f.store.HostIdentity().HostID, one.record.SlotID, wsremoterelay.ToDevice, 0, time.Now())
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("ephemeral directory/turn traffic queued for offline device")
	}
	if err = f.mailbox.SendReply("session", delivery.Handle, "reply while offline"); err != nil {
		t.Fatal(err)
	}
	request := transportValue(t, requests)
	if request.err != nil {
		t.Fatal(request.err)
	}
	verifyWebPushJWT(t, request.auth, pushServer.URL, f.now(), vapid)
	assertOfflineRichPush(t, decryptWebPush(t, request.body, ua, push.Auth), WebPushPayload{
		V: 1, Kind: WebPushKindReply, ConvID: "offline-conversation", Preview: "reply while offline",
		HostLabel: f.store.HostIdentity().HostName, SenderLabel: "newest label", TS: f.now().Format(time.RFC3339),
	})
	wstestutil.Wait(t, "410 removes only target subscription", func() (bool, string) {
		d1, _ := f.store.Device(one.record.DeviceID)
		d2, _ := f.store.Device(two.record.DeviceID)
		return d1.Push == nil && d2.Push != nil, fmt.Sprintf("first=%v second=%v", d1.Push != nil, d2.Push != nil)
	})
	f.waitPending(one.record.DeviceID, 0)
	reconnect := f.socket(one.record, one.key)
	snapshot := f.receive(reconnect, "directory_snapshot")
	bridgeTestSnapshot(t, snapshot)
	raw, _ := json.Marshal(snapshot)
	var parsed DirectorySnapshotEnvelope
	_ = json.Unmarshal(raw, &parsed)
	for _, e := range parsed.Entries {
		if e.SessionReplyID == "session" && (e.SessionLabel != "newest label" || e.TurnState != "busy") {
			t.Fatal("reconnect snapshot was stale")
		}
	}
}

func TestBridgeDurableNoReplyTurnStatusOfflineWebPush(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("dev-turn-push")
	push, ua, vapid := webPushFixture(t)
	type pushRequest struct {
		body []byte
		auth string
		err  error
	}
	requests := make(chan pushRequest, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		requests <- pushRequest{body, r.Header.Get("Authorization"), err}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	f.opts.PushSender = &WebPushSender{HTTPClient: server.Client(), Now: f.now}
	push.Endpoint = server.URL + "/turn-notification"
	d.Push = &push
	if err := f.store.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.inbound(d, key, 1, "turn-message", bridgeTestMessage("turn-message", "turn-conv", "session"))
	delivery := transportValue(t, f.deliveries)
	if err := f.mailbox.SubmittedHandles("session", []string{delivery.Handle}); err != nil {
		t.Fatal(err)
	}
	if err := f.mailbox.EndTurn("session"); err != nil {
		t.Fatal(err)
	}
	request := transportValue(t, requests)
	if request.err != nil {
		t.Fatal(request.err)
	}
	verifyWebPushJWT(t, request.auth, server.URL, f.now(), vapid)
	assertOfflineRichPush(t, decryptWebPush(t, request.body, ua, push.Auth), WebPushPayload{
		V: 1, Kind: WebPushKindTurnEndedNoReply, ConvID: "turn-conv",
		HostLabel: f.store.HostIdentity().HostName, SenderLabel: "private session", TS: f.now().Format(time.RFC3339),
	})
	f.command(func() {})
	var statusRow OutboxRow
	for _, row := range pending(t, f.mailbox, d.DeviceID) {
		if row.Kind == "turn_status" {
			statusRow = row
		}
	}
	if statusRow.Seq == 0 {
		t.Fatal("durable turn status missing")
	}
	found := false
	for _, env := range f.mock.take() {
		if env.EnvelopeID == NormalizeWireEnvelopeID(statusRow.EventID) {
			got := f.open(d, key, env)
			if got["type"] != "turn_status" || got["status"] != "turn_ended_no_reply" || got["session_reply_id"] != "session" {
				t.Fatalf("wire status=%v", got)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("durable turn status not encoded and sent")
	}
	f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: d.SlotID, EnvelopeID: NormalizeWireEnvelopeID(statusRow.EventID)})
	f.command(func() {})
	select {
	case extra := <-requests:
		t.Fatalf("duplicate push after ACK: %v", extra)
	default:
	}
}

func assertOfflineRichPush(t *testing.T, raw []byte, want WebPushPayload) {
	t.Helper()
	var got WebPushPayload
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("decrypted push=%+v want=%+v", got, want)
	}
	for _, field := range []string{got.RoomTitle, got.SenderLabel, got.HostLabel, got.Preview} {
		if strings.Contains(field, "ws:attach") {
			t.Fatalf("attachment markup in push: %q", field)
		}
	}
}
