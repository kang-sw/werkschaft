package wsremote

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func testDevicePublicKey(t *testing.T) []byte {
	t.Helper()
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k.PublicKey().Bytes()
}

func TestBridgeStoreDeviceCapabilitiesPersistenceAndDeletion(t *testing.T) {
	s, path := meshTestStore(t)

	if _, err := s.SetDeviceFeatures("", []string{roomSyncFeature}); err == nil {
		t.Fatal("expected error for empty slot")
	}
	if _, err := s.SetDeviceFeatures(LocalDrawerClientID, []string{roomSyncFeature}); err == nil {
		t.Fatal("expected error for local drawer slot")
	}
	if _, err := s.SetDeviceFeatures("slot-1", []string{"bad-feature"}); err == nil {
		t.Fatal("expected error for invalid feature")
	}
	if _, err := s.SetDeviceFeatures("slot-1", []string{roomSyncFeature, roomSyncFeature}); err == nil {
		t.Fatal("expected error for duplicate feature")
	}

	gained, err := s.SetDeviceFeatures("slot-1", []string{"push_v1"})
	if err != nil || gained {
		t.Fatalf("SetDeviceFeatures(push_v1) = (%v, %v), want (false, nil)", gained, err)
	}
	gained, err = s.SetDeviceFeatures("slot-1", []string{"push_v1", roomSyncFeature})
	if err != nil || !gained {
		t.Fatalf("SetDeviceFeatures(+room_sync) = (%v, %v), want (true, nil)", gained, err)
	}

	before := s.Counters()
	gained, err = s.SetDeviceFeatures("slot-1", []string{"push_v1", roomSyncFeature})
	if err != nil || gained {
		t.Fatalf("repeat SetDeviceFeatures = (%v, %v), want (false, nil)", gained, err)
	}
	got := s.DeviceFeatures("slot-1")
	if !reflect.DeepEqual(got, []string{"push_v1", roomSyncFeature}) {
		t.Fatalf("DeviceFeatures = %v", got)
	}
	if after := s.Counters(); after != before {
		t.Fatalf("repeat/read touched SQLite: %+v != %+v", after, before)
	}
	got[0] = "mutated"
	if !reflect.DeepEqual(s.DeviceFeatures("slot-1"), []string{"push_v1", roomSyncFeature}) {
		t.Fatalf("DeviceFeatures returned shared slice")
	}

	gained, err = s.SetDeviceFeatures("slot-1", []string{roomSyncFeature})
	if err != nil || gained {
		t.Fatalf("SetDeviceFeatures(retain room_sync) = (%v, %v), want (false, nil)", gained, err)
	}
	gained, err = s.SetDeviceFeatures("slot-1", nil)
	if err != nil || gained {
		t.Fatalf("SetDeviceFeatures(nil) = (%v, %v), want (false, nil)", gained, err)
	}
	if got := s.DeviceFeatures("slot-1"); got != nil {
		t.Fatalf("DeviceFeatures after clear = %v, want nil", got)
	}
	gained, err = s.SetDeviceFeatures("slot-1", []string{roomSyncFeature})
	if err != nil || !gained {
		t.Fatalf("SetDeviceFeatures(regain room_sync) = (%v, %v), want (true, nil)", gained, err)
	}

	// Reopen restores from SQLite.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if !reflect.DeepEqual(reopened.DeviceFeatures("slot-1"), []string{roomSyncFeature}) {
		t.Fatalf("reopened DeviceFeatures(slot-1) = %v", reopened.DeviceFeatures("slot-1"))
	}

	// DeleteDeviceFeatures removes RAM + SQLite row.
	if err := reopened.DeleteDeviceFeatures("slot-1"); err != nil {
		t.Fatal(err)
	}
	if got := reopened.DeviceFeatures("slot-1"); got != nil {
		t.Fatalf("after DeleteDeviceFeatures = %v, want nil", got)
	}
	before = reopened.Counters()
	if err := reopened.DeleteDeviceFeatures("slot-1"); err != nil {
		t.Fatal(err)
	}
	if after := reopened.Counters(); after != before {
		t.Fatalf("repeat DeleteDeviceFeatures touched SQLite: %+v != %+v", after, before)
	}

	// DeleteDevice removes device and its capabilities in one transaction.
	dev := PairedDevice{
		DeviceID:  "dev-2",
		SlotID:    "slot-2",
		Label:     "Phone",
		Kind:      "pwa",
		PublicKey: testDevicePublicKey(t),
	}
	if err := reopened.UpsertDevice(dev); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.SetDeviceFeatures("slot-2", []string{roomSyncFeature}); err != nil {
		t.Fatal(err)
	}
	if err := reopened.DeleteDevice("dev-2"); err != nil {
		t.Fatal(err)
	}
	if reopened.DeviceFeatures("slot-2") != nil {
		t.Fatalf("DeviceFeatures(slot-2) survived DeleteDevice")
	}
	var count int
	if err := reopened.conn.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM remote_device_capabilities WHERE slot_id='slot-2'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("remote_device_capabilities count = %d, err = %v", count, err)
	}
}

func TestBridgeStoreCapabilitiesChangedCallback(t *testing.T) {
	s, _ := meshTestStore(t)
	var calls int
	var seenDevices int
	var seenCaps int
	s.capabilitiesChanged = func() {
		calls++
		seenDevices = len(s.devices)
		seenCaps = len(s.deviceFeatures)
	}

	dev := PairedDevice{
		DeviceID:  "slot-cb",
		SlotID:    "slot-cb",
		Label:     "CB",
		Kind:      "pwa",
		PublicKey: testDevicePublicKey(t),
		PairedAt:  time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
	}
	if err := s.UpsertDevice(dev); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || seenDevices != 1 || seenCaps != 0 {
		t.Fatalf("after UpsertDevice: calls=%d devices=%d caps=%d", calls, seenDevices, seenCaps)
	}
	// No-op upsert does not fire callback.
	if err := s.UpsertDevice(dev); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("no-op UpsertDevice fired callback: calls=%d", calls)
	}

	// stageSlotGrant fires callback.
	grantDev := PairedDevice{
		DeviceID:  "slot-grant",
		SlotID:    "slot-grant",
		Label:     "Grant",
		Kind:      "pwa",
		PublicKey: testDevicePublicKey(t),
	}
	if err := s.stageSlotGrant(grantDev, slotGrantRow{SlotID: "slot-grant", DeviceID: "slot-grant", GrantID: "g1", Nonce: "n1"}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || seenDevices != 2 {
		t.Fatalf("after stageSlotGrant: calls=%d devices=%d", calls, seenDevices)
	}

	if _, err := s.SetDeviceFeatures("slot-cb", []string{roomSyncFeature}); err != nil {
		t.Fatal(err)
	}
	if calls != 3 || seenCaps != 1 {
		t.Fatalf("after SetDeviceFeatures: calls=%d caps=%d", calls, seenCaps)
	}
	if _, err := s.SetDeviceFeatures("slot-cb", []string{roomSyncFeature}); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("no-op SetDeviceFeatures fired callback: calls=%d", calls)
	}

	// Peer changes must NOT fire capabilitiesChanged.
	if err := s.SetPeerFeatures("host-alpha", []string{"daemon_room_fanout"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearPeerFeatures("host-alpha"); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("peer capability mutation fired device callback: calls=%d", calls)
	}

	if err := s.DeleteDeviceFeatures("slot-cb"); err != nil {
		t.Fatal(err)
	}
	if calls != 4 || seenCaps != 0 {
		t.Fatalf("after DeleteDeviceFeatures: calls=%d caps=%d", calls, seenCaps)
	}
	if err := s.DeleteDevice("slot-cb"); err != nil {
		t.Fatal(err)
	}
	if calls != 5 || seenDevices != 1 {
		t.Fatalf("after DeleteDevice: calls=%d devices=%d", calls, seenDevices)
	}
}

func TestBridgeStorePeerCapabilitiesPersistenceAndClears(t *testing.T) {
	s, path := meshTestStore(t)
	binding := s.meshBinding()
	wrongBinding := meshBinding{Epoch: binding.Epoch + 1, AccountID: "other", RelayURL: "https://other.example"}

	if err := s.setPeerFeatures("bad host", []string{"daemon_room_fanout"}, &binding); err == nil {
		t.Fatal("expected error for invalid host")
	}
	if err := s.setPeerFeatures("host-alpha", []string{"bad-feat"}, &binding); err == nil {
		t.Fatal("expected error for invalid feature")
	}
	var acctErr *account.Error
	if err := s.setPeerFeatures("host-alpha", []string{"daemon_room_fanout"}, &wrongBinding); !errors.As(err, &acctErr) || acctErr.Code != "not_member" {
		t.Fatalf("wrong binding err = %v, want not_member", err)
	}

	if err := s.setPeerFeatures("host-alpha", []string{"daemon_room_fanout"}, &binding); err != nil {
		t.Fatal(err)
	}
	if err := s.setPeerFeatures("host-bravo", []string{"daemon_room_fanout", "extra_cap"}, &binding); err != nil {
		t.Fatal(err)
	}

	before := s.Counters()
	if err := s.setPeerFeatures("host-alpha", []string{"daemon_room_fanout"}, &binding); err != nil {
		t.Fatal(err)
	}
	peers := s.PeerFeatures()
	if !reflect.DeepEqual(peers, map[string][]string{
		"host-alpha": {"daemon_room_fanout"},
		"host-bravo": {"daemon_room_fanout", "extra_cap"},
	}) {
		t.Fatalf("PeerFeatures = %v", peers)
	}
	if after := s.Counters(); after != before {
		t.Fatalf("repeat/read touched SQLite: %+v != %+v", after, before)
	}
	peers["host-alpha"][0] = "mutated"
	if !reflect.DeepEqual(s.PeerHostFeatures("host-alpha"), []string{"daemon_room_fanout"}) {
		t.Fatalf("PeerFeatures returned shared slice")
	}

	// Reopen restores peer capabilities.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if !reflect.DeepEqual(reopened.PeerHostFeatures("host-bravo"), []string{"daemon_room_fanout", "extra_cap"}) {
		t.Fatalf("reopened PeerHostFeatures(host-bravo) = %v", reopened.PeerHostFeatures("host-bravo"))
	}

	// deleteMeshPeerDirectory clears peer capabilities even without a directory row.
	if err := reopened.deleteMeshPeerDirectory("host-bravo", &binding); err != nil {
		t.Fatal(err)
	}
	if reopened.PeerHostFeatures("host-bravo") != nil {
		t.Fatalf("host-bravo peer capabilities survived deleteMeshPeerDirectory")
	}

	// ClearMeshAccountState clears remaining peer capabilities.
	if err := reopened.ClearMeshAccountState(); err != nil {
		t.Fatal(err)
	}
	if len(reopened.PeerFeatures()) != 0 {
		t.Fatalf("PeerFeatures after ClearMeshAccountState = %v", reopened.PeerFeatures())
	}

	// Mesh binding change (e.g. account leave/join) clears peer capabilities.
	if err := reopened.SetPeerFeatures("host-charlie", []string{"daemon_room_fanout"}); err != nil {
		t.Fatal(err)
	}
	if err := reopened.saveAccount(accountStored{
		State:     "member",
		AccountID: meshTestAccountID,
		RelayURL:  "https://relay.example",
		HostToken: "tok",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if len(reopened.PeerFeatures()) != 0 {
		t.Fatalf("PeerFeatures after mesh binding change = %v", reopened.PeerFeatures())
	}
	var count int
	if err := reopened.conn.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM mesh_peer_capabilities").Scan(&count); err != nil || count != 0 {
		t.Fatalf("mesh_peer_capabilities count = %d, err = %v", count, err)
	}
	_ = filepath.Clean(path)
}
