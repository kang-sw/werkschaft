package wsdashboard

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

func TestRemoteAccountMoveRoutesAndStatus(t *testing.T) {
	ctx := context.Background()
	legacy, err := wsremoterelay.NewServer(wsremoterelay.Config{HostToken: "legacy-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = legacy.Close() })
	legacyServer := httptest.NewServer(legacy)
	t.Cleanup(legacyServer.Close)
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{AccountBootstrapToken: "bootstrap-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	server := httptest.NewServer(relay)
	t.Cleanup(server.Close)
	owner := remoteFixture(t, nil, nil)
	if err = owner.bridge.Account().Bootstrap(ctx, server.URL, "bootstrap-secret", "owner"); err != nil {
		t.Fatal(err)
	}
	f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) {
		c := o.Store.ServeConfig()
		c.TransportKind, c.RelayURL, c.HostToken = wsremote.TransportDirectRelayWS, legacyServer.URL, "legacy-secret"
		if e := o.Store.SetServeConfig(c); e != nil {
			t.Fatal(e)
		}
	})
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.UpsertDevice(wsremote.PairedDevice{DeviceID: "old-phone", SlotID: "old-phone", Label: "old phone", PublicKey: key.PublicKey().Bytes(), SlotToken: "device-secret"}); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"relay_url":%q}`, server.URL)
	obj := remoteObject(t, accountRoute(t, f, "move", body), 200, "state", "migration")
	var state string
	_ = json.Unmarshal(obj["state"], &state)
	if state != "enrolling" {
		t.Fatalf("move state=%s", state)
	}
	remoteError(t, accountRoute(t, f, "move", body), 409, "move_not_available")
	status := f.bridge.Account().Status()
	if err = owner.bridge.Account().Approve(ctx, status.EnrollmentID, nil, status.SAS); err != nil {
		t.Fatal(err)
	}
	remoteObject(t, accountRoute(t, f, "sync", `{}`), 200, "head_seq", "subjects", "migration")
	statusResponse := remoteRequest(t, f.d, http.MethodGet, "serve/account/status", "")
	obj = remoteObject(t, statusResponse, 200, "migration", "head_seq")
	var migration struct {
		LegacyRelayURL string `json:"legacy_relay_url"`
		WindowOpen     bool   `json:"window_open"`
	}
	// Validate wire names directly, independently of backend struct tags.
	var migrationJSON map[string]json.RawMessage
	if err = json.Unmarshal(obj["migration"], &migrationJSON); err != nil {
		t.Fatal(err)
	}
	if migrationJSON["legacy_relay_url"] == nil || migrationJSON["window_open"] == nil || migrationJSON["unmoved"] == nil {
		t.Fatal("migration wire shape changed")
	}
	var unmoved []map[string]json.RawMessage
	if err = json.Unmarshal(migrationJSON["unmoved"], &unmoved); err != nil || len(unmoved) != 1 || string(unmoved[0]["device_id"]) != `"old-phone"` || string(unmoved[0]["label"]) != `"old phone"` || string(unmoved[0]["slot_id"]) != `"old-phone"` {
		t.Fatal("unmoved device wire shape changed")
	}
	_ = json.Unmarshal(obj["migration"], &migration)
	if migration.LegacyRelayURL != legacyServer.URL || !migration.WindowOpen {
		t.Fatal("migration status missing window")
	}
	var subjects []map[string]json.RawMessage
	_ = json.Unmarshal(obj["subjects"], &subjects)
	if len(subjects) != 2 || subjects[0]["last_appended_seq"] == nil {
		t.Fatal("subject append default missing")
	}
	for _, secret := range []string{"legacy-secret", "device-secret", "token_hash", "host_token"} {
		if strings.Contains(statusResponse.Body.String(), secret) {
			t.Fatal("account status leaked credentials")
		}
	}
	remoteError(t, accountRoute(t, f, "move", body), 409, "move_not_available")
	before := f.store.ServeConfig()
	remoteError(t, accountRoute(t, f, "legacy-relay/delete", `{}`), 400, "confirmation_required")
	deleted := remoteObject(t, accountRoute(t, f, "legacy-relay/delete", `{"confirm":true}`), 200, "deleted", "removed_devices")
	var removed []map[string]json.RawMessage
	_ = json.Unmarshal(deleted["removed_devices"], &removed)
	if len(removed) != 1 || removed[0]["device_id"] == nil || removed[0]["label"] == nil || removed[0]["slot_id"] == nil {
		t.Fatal("removed_devices wire shape changed")
	}
	if f.store.ServeConfig() != before || f.bridge.Account().Status().Migration != nil {
		t.Fatal("legacy delete damaged account configuration")
	}
}

func TestRemoteAccountMoveRoutePreconditionsAndGates(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	remoteError(t, accountRoute(t, f, "move", `{"relay_url":"https://account.example"}`), 409, "move_not_available")
	remoteError(t, accountRoute(t, f, "move", `{"relay_url":"bad"}`), 400, "invalid_record")
	remoteError(t, accountRoute(t, f, "legacy-relay/delete", `{"confirm":true}`), 409, "not_member")
	for _, path := range []string{"move", "legacy-relay/delete"} {
		remoteError(t, remoteRequest(t, f.d, http.MethodGet, "serve/account/"+path, ""), 405, "method_not_allowed")
		for _, body := range []string{`[]`, `{} {}`, `{"confirm":"true"}`} {
			if path == "move" && body == `{"confirm":"true"}` {
				continue
			}
			remoteError(t, accountRoute(t, f, path, body), 400, "invalid_request")
		}
		r := authRequest(http.MethodPost, "/api/remote/serve/account/"+path, `{}`)
		r.Header.Set("Origin", "http://"+r.Host)
		remoteError(t, authServe(f.d, r), 401, "unauthorized")
		r = authRequest(http.MethodPost, "/api/remote/serve/account/"+path, `{}`)
		r.AddCookie(authCookie(t, f.d))
		r.Header.Set("Origin", "https://evil.invalid")
		remoteError(t, authServe(f.d, r), 403, "forbidden")
	}
}
