package wsdashboard

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremote"
	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteAccountRecertifyRoute(t *testing.T) {
	ctx := context.Background()
	data := wsremoterelay.NewMemoryStore()
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{Store: data, AccountBootstrapToken: "bootstrap-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	server := httptest.NewServer(relay)
	t.Cleanup(server.Close)
	f := remoteFixture(t, nil, nil)
	if err = f.bridge.Account().Bootstrap(ctx, server.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	// Pair an approver through the real bridge actor. Its known private key
	// certifies a child, so compromise can make that child inactive.
	issuerKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{61}, 32))
	issuerPub := issuerKey.Public().(ed25519.PublicKey)
	xkey, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{62}, 32))
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	pair, err := f.bridge.CreatePairing(ctx, wsremote.PairingCreateOptions{Scope: "account", Approver: &yes})
	if err != nil {
		t.Fatal(err)
	}
	host := f.store.HostIdentity()
	client := wsremote.PairClientPayload{DevicePublicKey: xkey.PublicKey().Bytes(), DeviceLabel: "issuer", DeviceKind: "pwa", Nonce: base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{63}, 16))}
	blob, err := wsremote.SealClientBlobAccount(host.PublicKey, host.HostID, pair.PairingCode, client, &wsremote.PairClientAccount{DeviceEd25519Pub: issuerPub})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"pairing_code": pair.PairingCode, "client_blob": blob})
	resp, err := server.Client().Post(server.URL+"/v1/hosts/"+host.HostID+"/pair/redeem", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 202 {
		t.Fatalf("redeem status=%d", resp.StatusCode)
	}
	wstestutil.Wait(t, "account approver paired by bridge actor", func() (bool, string) {
		p, ok, err := data.Pair(host.HostID, pair.PairingCode)
		return err == nil && ok && p.Status == "approved", fmt.Sprintf("status=%s error=%v", p.Status, err)
	})
	if err = f.bridge.Account().Sync(ctx); err != nil {
		t.Fatal(err)
	}
	state, err := data.Directory()
	if err != nil {
		t.Fatal(err)
	}
	issuerWire := base64.RawURLEncoding.EncodeToString(issuerPub)
	var issuerID string
	for _, e := range state.Entries {
		if e.Cert != nil && e.Cert.Ed25519Pub == issuerWire {
			issuerID, _ = account.RecordID(e.Record)
		}
	}
	if issuerID == "" {
		t.Fatal("paired approver has no certificate")
	}
	childKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{64}, 32))
	childPub := childKey.Public().(ed25519.PublicKey)
	childX, _ := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{65}, 32))
	child := &account.Cert{AccountID: f.bridge.Account().Status().AccountID, Kind: "device", SubjectID: account.DeviceID(childPub), Label: "child",
		X25519Pub: base64.RawURLEncoding.EncodeToString(childX.PublicKey().Bytes()), Ed25519Pub: base64.RawURLEncoding.EncodeToString(childPub), Approver: true, Issuer: "cert:" + issuerID}
	signed, err := account.Sign(issuerKey, account.Record{Cert: child})
	if err != nil {
		t.Fatal(err)
	}
	c, err := wsremote.NewAccountClient(server.URL, host.HostID, f.store.ServeConfig().HostToken, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Cert(ctx, signed); err != nil {
		t.Fatal(err)
	}
	if err = f.bridge.Account().Revoke(ctx, issuerWire, "compromised", 1); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"ed25519_pub":%q}`, child.Ed25519Pub)
	obj := remoteObject(t, accountRoute(t, f, "recertify", body), 200, "state", "subjects", "last_error")
	var subjects []wsremote.AccountSubjectView
	if err = json.Unmarshal(obj["subjects"], &subjects); err != nil {
		t.Fatal(err)
	}
	active := false
	for _, sub := range subjects {
		if sub.Ed25519Pub == child.Ed25519Pub {
			active = sub.Status == "active" && sub.Approver
		}
	}
	if !active {
		t.Fatal("route did not restore inactive subject")
	}
	remoteError(t, accountRoute(t, f, "recertify", body), 409, "subject_active")
	remoteError(t, accountRoute(t, f, "recertify", fmt.Sprintf(`{"ed25519_pub":%q}`, issuerWire)), 409, "revoked_subject")
	remoteError(t, accountRoute(t, f, "recertify", `{"ed25519_pub":"unknown"}`), 404, "unknown_subject")
}

func TestRemoteAccountRecertifyErrorMappingAndGates(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
	}{
		{"subject_active", 409}, {"revoked_subject", 409}, {"not_approver", 403}, {"unknown_subject", 404},
	} {
		w := httptest.NewRecorder()
		w.Header().Set("Cache-Control", "no-store")
		remoteAccountError(w, &account.Error{Code: tc.code})
		remoteError(t, w, tc.status, tc.code)
	}
	f := remoteFixture(t, nil, nil)
	path := "serve/account/recertify"
	remoteError(t, remoteRequest(t, f.d, "GET", path, ""), 405, "method_not_allowed")
	for _, body := range []string{`[]`, `{} {}`, `{"ed25519_pub":1}`, `{"x":"` + strings.Repeat("x", 1<<20) + `"}`} {
		remoteError(t, remoteRequest(t, f.d, "POST", path, body), 400, "invalid_request")
	}
	r := authRequest("POST", "/api/remote/"+path, `{}`)
	r.Header.Set("Origin", "http://"+r.Host)
	remoteError(t, authServe(f.d, r), 401, "unauthorized")
	r = authRequest("POST", "/api/remote/"+path, `{}`)
	r.AddCookie(authCookie(t, f.d))
	r.Header.Set("Origin", "https://evil.invalid")
	remoteError(t, authServe(f.d, r), 403, "forbidden")
	f.d.SetRemoteBridge(nil)
	remoteError(t, remoteRequest(t, f.d, "POST", path, `{}`), 503, "bridge_unavailable")
}
