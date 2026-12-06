package wsremote

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

// The simulator owns both identity keys and its verified log. Account reads
// never borrow a host's bearer or cached roster, including while A is offline.
type twoHostDevice struct {
	t      *testing.T
	server *httptest.Server
	now    func() time.Time
	client PairClientPayload
	extra  PairClientAccount
	xkey   *ecdh.PrivateKey
	edkey  ed25519.PrivateKey
	pin    *PairReplyAccount
	roster *account.Roster
	nonce  uint64
}

func newTwoHostDevice(t *testing.T, server *httptest.Server, now func() time.Time, seed byte) *twoHostDevice {
	t.Helper()
	client, extra, private := accountPairClient(t, seed)
	xkey, err := ecdh.X25519().NewPrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return &twoHostDevice{t: t, server: server, now: now, client: client, extra: extra, xkey: xkey,
		edkey: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed + 1}, 32))}
}

func (d *twoHostDevice) request(method, path string, body, out any, want int) {
	d.t.Helper()
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			d.t.Fatal(err)
		}
	}
	d.nonce++
	hash := sha256.Sum256(raw)
	headers, err := account.SignRequest(d.edkey, method, path, hex.EncodeToString(hash[:]), d.now().Unix(), fmt.Sprintf("two_host_nonce_%016d", d.nonce))
	if err != nil {
		d.t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(d.t, 0))
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, d.server.URL+path, bytes.NewReader(raw))
	if err != nil {
		d.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WS-Device", headers.Device)
	req.Header.Set("X-WS-Timestamp", headers.Timestamp)
	req.Header.Set("X-WS-Nonce", headers.Nonce)
	req.Header.Set("X-WS-Signature", headers.Signature)
	resp, err := d.server.Client().Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		d.t.Fatalf("device %s %s: HTTP %d, want %d", method, path, resp.StatusCode, want)
	}
	if out != nil {
		if err = json.NewDecoder(resp.Body).Decode(out); err != nil {
			d.t.Fatal(err)
		}
	}
}

func (d *twoHostDevice) syncRoster() {
	d.t.Helper()
	if d.pin == nil || d.roster == nil {
		d.t.Fatal("device has no authenticated account pin")
	}
	var out AccountRosterResponse
	d.request("GET", "/v1/account/roster?after_seq="+strconv.FormatUint(d.roster.Head().Seq, 10), nil, &out, 200)
	if out.AccountID != d.pin.AccountID || out.RootPub != d.pin.RootPub {
		d.t.Fatal("roster changed the pairing root pin")
	}
	if err := d.roster.Extend(out.Entries); err != nil {
		d.t.Fatal("device roster verification:", err)
	}
	if d.roster.Head() != out.Head {
		d.t.Fatal("device roster did not extend the pinned head")
	}
}

func (d *twoHostDevice) pair(f *bridgeTestFixture, data *wsremoterelay.MemoryStore, approver bool) *bridgeTestDevice {
	d.t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(d.t, 0))
	defer cancel()
	// PairingManager has its own clock hook, separate from BridgeOptions.Now.
	if err := f.bridge.call(ctx, func() error { f.bridge.pairing.now = f.now; return nil }); err != nil {
		d.t.Fatal(err)
	}
	p, err := f.bridge.CreatePairing(ctx, PairingCreateOptions{Scope: "account", Approver: &approver})
	if err != nil {
		d.t.Fatal(err)
	}
	if p.AccountPairing == nil || *p.AccountPairing != (PairingScope{Scope: "account", Approver: approver}) {
		d.t.Fatal("bridge lost the account pairing choice")
	}
	uri, err := ParsePairURI(p.PairURI)
	if err != nil || uri.HostID != f.store.HostIdentity().HostID || uri.RelayURL != d.server.URL || !bytes.Equal(uri.HostPublicKey, f.store.HostIdentity().PublicKey) {
		d.t.Fatal("pair URI did not bind the host and shared relay")
	}
	// Reuse the real-relay pairing helpers; redemption still seals the account
	// identity, and approval runs through the bridge's pair_redeemed ingress.
	pf := &accountPairFixture{store: f.store, server: d.server, data: data}
	pf.redeem(d.t, p, d.client, &d.extra)
	wstestutil.Wait(d.t, "bridge approved account pairing", func() (bool, string) {
		pair, ok, err := data.Pair(uri.HostID, p.PairingCode)
		return err == nil && ok && pair.Status == "approved", fmt.Sprintf("pair=%s err=%v", pair.Status, err)
	})
	reply, pin := pf.reply(d.t, p, d.xkey.Bytes(), d.client)
	if pin == nil || pin.DeviceCert.Cert == nil {
		d.t.Fatal("pair reply omitted the account certificate")
	}
	root, err := base64.RawURLEncoding.Strict().DecodeString(pin.RootPub)
	if err != nil || account.AccountID(root) != pin.AccountID || pin.RelayURL != d.server.URL {
		d.t.Fatal("pair reply account pin is invalid")
	}
	cert := pin.DeviceCert.Cert
	if cert.Ed25519Pub != accountPublic(d.edkey) || cert.X25519Pub != base64.RawURLEncoding.EncodeToString(d.xkey.PublicKey().Bytes()) ||
		cert.SubjectID != account.DeviceID(d.extra.DeviceEd25519Pub) || cert.Kind != "device" || cert.Approver != approver {
		d.t.Fatal("pair reply certificate does not certify this device")
	}
	d.pin = pin
	d.roster, err = account.NewRoster(root)
	if err != nil {
		d.t.Fatal(err)
	}
	d.syncRoster()
	id, err := account.RecordID(pin.DeviceCert.Record)
	if err != nil {
		d.t.Fatal(err)
	}
	found := false
	for _, entry := range d.roster.Entries(0) {
		entryID, err := account.RecordID(entry.Record)
		if err != nil {
			d.t.Fatal(err)
		}
		found = found || (entryID == id && reflect.DeepEqual(entry.SignedRecord, pin.DeviceCert))
	}
	if !found {
		d.t.Fatal("device certificate absent from device-verified roster")
	}
	sub, ok := d.roster.Subject(accountPublic(d.edkey))
	if !ok || !sub.Active || sub.Approver != approver {
		d.t.Fatal("device is not an active member with the selected authority")
	}
	slot := account.AccountSlotID(d.extra.DeviceEd25519Pub)
	if reply.HostID != uri.HostID || reply.SlotID != slot {
		d.t.Fatal("pair reply slot does not match account identity")
	}
	dev := f.socket(PairedDevice{DeviceID: slot, SlotID: slot, SlotToken: reply.SlotToken, PublicKey: d.xkey.PublicKey().Bytes(), Kind: "pwa"}, d.xkey)
	bridgeTestSnapshot(d.t, f.receive(dev, "directory_snapshot"))
	return dev
}

func (d *twoHostDevice) approve(b *bridgeTestFixture) uint64 {
	d.t.Helper()
	var pending struct {
		Enrollments []AccountPendingEnrollment `json:"enrollments"`
	}
	d.request("GET", "/v1/account/enrollments", nil, &pending, 200)
	if len(pending.Enrollments) != 1 {
		d.t.Fatalf("pending enrollments=%d", len(pending.Enrollments))
	}
	p := pending.Enrollments[0]
	if p.AccountID == "" {
		p.AccountID = d.pin.AccountID // v2 list rows omit the account ID.
	}
	id, err := account.EnrollmentID(p.Enrollment)
	if err != nil || id != p.EnrollmentID || p.AccountID != d.pin.AccountID {
		d.t.Fatal("device rejected enrollment identity")
	}
	sas, err := account.SAS(p.Enrollment)
	status := b.bridge.Account().Status()
	if err != nil || len(sas) != 6 || sas != status.SAS || id != status.EnrollmentID || p.SAS != "" {
		d.t.Fatal("device's locally computed SAS differs from enrolling host")
	}
	issuer, err := account.RecordID(d.pin.DeviceCert.Record)
	if err != nil {
		d.t.Fatal(err)
	}
	cert := &account.Cert{AccountID: p.AccountID, Kind: "host", SubjectID: p.HostID, Label: p.HostLabel,
		X25519Pub: p.X25519Pub, Ed25519Pub: p.Ed25519Pub, TokenHash: p.TokenHash, Approver: true, Issuer: "cert:" + issuer}
	signed, err := account.Sign(d.edkey, account.Record{Cert: cert})
	if err != nil {
		d.t.Fatal(err)
	}
	var appended AccountAppendResult
	d.request("POST", "/v1/account/certs", signed, &appended, 201)
	recordID, err := account.RecordID(signed.Record)
	if err != nil || appended.RecordID != recordID {
		d.t.Fatal("relay accepted a different certificate")
	}
	d.syncRoster()
	if d.roster.Head() != appended.Head {
		d.t.Fatal("approval did not reach the device's verified log")
	}
	return appended.Seq
}

func (d *twoHostDevice) discover(b *bridgeTestFixture) *bridgeTestDevice {
	d.t.Helper()
	d.syncRoster()
	hostID := b.store.HostIdentity().HostID
	host, ok := d.roster.HostByID(hostID)
	if !ok || !host.Active || host.Revoked {
		d.t.Fatal("discovered host is not certified")
	}
	hostKey, err := base64.RawURLEncoding.Strict().DecodeString(host.X25519Pub)
	if err != nil {
		d.t.Fatal(err)
	}
	var out struct {
		Grants []AccountSlotGrant `json:"grants"`
	}
	d.request("GET", "/v1/account/grants", nil, &out, 200)
	var grant *AccountSlotGrant
	for i := range out.Grants {
		g := &out.Grants[i]
		if g.DeviceID != account.DeviceID(d.extra.DeviceEd25519Pub) {
			d.t.Fatal("device received another device's grant")
		}
		if g.HostID == hostID {
			if grant != nil {
				d.t.Fatal("discovery duplicated a host grant")
			}
			grant = g
		}
	}
	if grant == nil {
		d.t.Fatal("new host did not issue a device grant")
	}
	reply, err := OpenSlotGrant(d.xkey.Bytes(), hostKey, hostID, grant.GrantID, grant.Nonce, grant.Sealed)
	if err != nil {
		d.t.Fatal(err)
	}
	if reply.HostID != hostID || reply.SlotID != grant.SlotID || reply.SlotID != account.AccountSlotID(d.extra.DeviceEd25519Pub) || !bytes.Equal(hostKey, b.store.HostIdentity().PublicKey) {
		d.t.Fatal("grant context differs from the verified host certificate")
	}
	dev := b.socket(PairedDevice{DeviceID: reply.SlotID, SlotID: reply.SlotID, SlotToken: reply.SlotToken, PublicKey: d.xkey.PublicKey().Bytes(), Kind: "pwa"}, d.xkey)
	bridgeTestSnapshot(d.t, b.receive(dev, "directory_snapshot"))
	return dev
}

func twoHostBridge(t *testing.T, server *httptest.Server, data *wsremoterelay.MemoryStore, now time.Time) (*bridgeTestFixture, <-chan struct{}) {
	t.Helper()
	f := newBridgeTestFixture(t, false)
	f.clock.Store(now.UnixNano())
	f.server, f.relayStore = server, data
	f.opts.RemoteFactory = nil // Use the production Go relay transport.
	f.opts.HTTPClient = server.Client()
	sleeping := make(chan struct{}, 1)
	f.opts.CFDeploy.Now = f.now
	f.opts.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error {
		select {
		case sleeping <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if err := f.store.SetServeConfig(ServeConfig{TransportKind: TransportLocalOnly, HostID: f.store.HostIdentity().HostID}); err != nil {
		t.Fatal(err)
	}
	var err error
	f.bridge, err = NewBridge(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return f, sleeping
}

func twoHostConnected(t *testing.T, f *bridgeTestFixture) {
	t.Helper()
	wstestutil.Wait(t, "host connected to shared relay", func() (bool, string) {
		state := f.bridge.ServeStatus().ConnectionState
		return state == ConnConnected, string(state)
	})
}

func twoHostClosed(t *testing.T, dev *bridgeTestDevice) {
	t.Helper()
	if err := dev.ws.SetReadDeadline(wstestutil.Deadline(t, 0)); err != nil {
		t.Fatal(err)
	}
	for {
		var frame string
		if err := websocket.Message.Receive(dev.ws, &frame); err != nil {
			break
		}
	}
	dev.wire.mu.Lock()
	code := bridgeTestFirstCloseCode(dev.wire.wire)
	dev.wire.mu.Unlock()
	if code != 4001 {
		t.Fatalf("device close code=%d, want 4001", code)
	}
}

func twoHostSubject(t *testing.T, m *AccountManager, key, want string) {
	t.Helper()
	for _, s := range m.Status().Subjects {
		if s.Ed25519Pub == key {
			if s.Status != want {
				t.Fatalf("subject %s status=%s, want %s", s.Label, s.Status, want)
			}
			return
		}
	}
	t.Fatal("subject missing from host's verified roster")
}

func TestAccountTwoHostMobileApprover(t *testing.T) {
	for _, mode := range []string{"retire", "compromised"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
			defer cancel()
			now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
			data := wsremoterelay.NewMemoryStore()
			relay, err := wsremoterelay.NewServer(wsremoterelay.Config{AccountBootstrapToken: "bootstrap-secret", Store: data, Now: func() time.Time { return now }})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = relay.Close() })
			server := httptest.NewServer(relay)
			t.Cleanup(server.Close)
			a, aSleeping := twoHostBridge(t, server, data, now)
			if err = a.bridge.Account().Bootstrap(ctx, server.URL, "bootstrap-secret", "A"); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "A lifecycle settled after bootstrap", aSleeping)
			twoHostConnected(t, a)
			d := newTwoHostDevice(t, server, a.now, 140)
			aSocket := d.pair(a, data, true)
			var remaining *twoHostDevice
			if mode == "compromised" {
				remaining = newTwoHostDevice(t, server, a.now, 150)
				_ = remaining.pair(a, data, false)
			}
			// Close and join A, including its account worker. B's only available
			// approver below is the device; no host credential is used by it.
			if err = a.bridge.Close(); err != nil {
				t.Fatal(err)
			}
			if err = a.store.Close(); err != nil {
				t.Fatal(err)
			}
			b, bSleeping := twoHostBridge(t, server, data, now)
			if err = b.bridge.Account().Enroll(ctx, server.URL, "B"); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "B awaiting mobile approval", bSleeping)
			approvalSeq := d.approve(b)
			if err = b.bridge.Account().PollActivation(ctx); err != nil {
				t.Fatal(err)
			}
			slotSync(t, b.bridge.Account())
			twoHostConnected(t, b)
			bSocket := d.discover(b)
			moveTestExchange(t, b, bSocket, "mobile-approved-host")
			bKey := accountPublic(b.store.accountState().ApproverPrivate)
			twoHostSubject(t, b.bridge.Account(), bKey, "active")
			// Reopen A's actual SQLite store, retaining its original identity,
			// root pin and pairing while learning the device-issued B certificate.
			a.store, err = OpenBridgeStore(filepath.Join(a.dir, BridgeDBName), BridgeStoreOptions{Now: a.now})
			if err != nil {
				t.Fatal(err)
			}
			a.opts.Store = a.store
			a.start()
			wstestutil.WaitSignal(t, "restarted A synced the device approval", aSleeping)
			slotSync(t, a.bridge.Account())
			bridgeTestSnapshot(t, a.receive(aSocket, "directory_snapshot"))
			twoHostSubject(t, a.bridge.Account(), bKey, "active")
			deviceKey := accountPublic(d.edkey)
			since := uint64(0)
			if mode == "compromised" {
				since = approvalSeq - 1
				remaining.syncRoster()
			}
			// Affected is a preview over the pre-revocation log on all clients.
			// After revocation B cannot fetch that signed suffix with its token.
			for _, host := range []*bridgeTestFixture{a, b} {
				affected := host.bridge.Account().Affected(deviceKey, mode, since)
				want := map[string]bool{deviceKey: true}
				if mode == "compromised" {
					want[bKey] = true
				}
				got := map[string]bool{}
				for _, sub := range affected {
					got[sub.Ed25519Pub] = true
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%s affected=%v, want %v", mode, got, want)
				}
			}
			if remaining != nil {
				affected := remaining.roster.Affected(deviceKey, mode, since)
				got := map[string]bool{}
				for _, sub := range affected {
					got[sub.Ed25519Pub] = true
				}
				if !reflect.DeepEqual(got, map[string]bool{deviceKey: true, bKey: true}) {
					t.Fatal("remaining device's verified affected list differs from both hosts")
				}
			}
			bToken := b.store.ServeConfig().HostToken
			b.bridge.mu.RLock()
			transport := b.bridge.remote.(*RelayWSTransport)
			b.bridge.mu.RUnlock()
			transport.mu.Lock()
			originalSocket := transport.ws
			transport.mu.Unlock()
			if originalSocket == nil {
				t.Fatal("B has no connected host socket before revocation")
			}
			bClient, err := NewRelayHTTPClient(server.URL, b.store.HostIdentity().HostID, bToken, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			if err = a.bridge.Account().Revoke(ctx, deviceKey, mode, since); err != nil {
				t.Fatal(err)
			}
			slotSync(t, a.bridge.Account())
			slotAbsent(t, &accountPairFixture{store: a.store, data: data}, aSocket.record.SlotID)
			twoHostClosed(t, aSocket)
			twoHostClosed(t, bSocket)
			d.request("GET", "/v1/account/grants", nil, nil, 401)
			if mode == "retire" {
				slotSync(t, b.bridge.Account())
				slotAbsent(t, &accountPairFixture{store: b.store, data: data}, bSocket.record.SlotID)
				for _, host := range []*bridgeTestFixture{a, b} {
					twoHostSubject(t, host.bridge.Account(), deviceKey, "revoked")
					twoHostSubject(t, host.bridge.Account(), bKey, "active")
				}
				if _, err = bClient.ListSlots(ctx); err != nil || b.bridge.Account().Status().AuthLost {
					t.Fatal("retire invalidated B's host authorization")
				}
				twoHostConnected(t, b)
				transport.mu.Lock()
				sameSocket := transport.ws == originalSocket
				transport.mu.Unlock()
				if !sameSocket {
					t.Fatal("retire replaced B's connected host socket")
				}
				return
			}
			remaining.syncRoster()
			sub, ok := remaining.roster.Subject(bKey)
			if !ok || sub.Active || sub.Revoked || sub.TokenHash != account.TokenHash(bToken) {
				t.Fatal("remaining device did not verify B inactive with its retained token hash")
			}
			remainingSub, ok := remaining.roster.Subject(accountPublic(remaining.edkey))
			if !ok || !remainingSub.Active || remainingSub.Revoked {
				t.Fatal("unrelated remaining device lost account membership")
			}
			twoHostSubject(t, a.bridge.Account(), bKey, "inactive")
			if err = b.bridge.Account().Sync(ctx); accountErrorCode(err) != "unauthorized" {
				t.Fatalf("inactive B sync=%v", err)
			}
			status := b.bridge.Account().Status()
			if !status.AuthLost || status.State != "member" || status.LastError != "unauthorized" {
				t.Fatal("B did not report account auth_lost")
			}
			var api *APIError
			if _, err = bClient.ListSlots(ctx); !errors.As(err, &api) || api.StatusCode != 401 {
				t.Fatal("inactive B token still authorized a host route")
			}
			if _, err = a.bridge.Account().Recertify(ctx, bKey); err != nil {
				t.Fatal(err)
			}
			// This exact client predates revocation: no re-enrollment or token
			// rotation can account for restored host-route authorization.
			if _, err = bClient.ListSlots(ctx); err != nil {
				t.Fatal("re-certification failed to reactivate B's original token:", err)
			}
			slotSync(t, b.bridge.Account())
			status = b.bridge.Account().Status()
			if status.State != "member" || status.AuthLost || status.LastError != "" || status.EnrollmentID != "" || b.store.ServeConfig().HostToken != bToken {
				t.Fatal("B did not recover membership with its original credentials")
			}
			for _, host := range []*bridgeTestFixture{a, b} {
				twoHostSubject(t, host.bridge.Account(), bKey, "active")
			}
			remaining.syncRoster()
			sub, ok = remaining.roster.Subject(bKey)
			if !ok || !sub.Active || sub.TokenHash != account.TokenHash(bToken) {
				t.Fatal("remaining device did not verify B's re-certification")
			}
			entries := remaining.roster.Entries(0)
			last := entries[len(entries)-1]
			aCertID := a.store.accountState().OwnCertID
			if last.Cert == nil || last.Cert.Ed25519Pub != bKey || last.Cert.Issuer != "cert:"+aCertID {
				t.Fatal("B was not re-certified by A's ApproverKey")
			}
			twoHostConnected(t, b)
		})
	}
}
