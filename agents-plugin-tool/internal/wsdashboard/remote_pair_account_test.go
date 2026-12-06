package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

func TestRemotePairAccountRouteBodyAndResponse(t *testing.T) {
	server, _ := remoteRelay(t)
	guest := remoteFixture(t, nil, nil)
	if w := remoteRequest(t, guest.d, "POST", "pair/create", `{"scope":"account"}`); w.Code != 409 || !strings.Contains(w.Body.String(), "account_pairing_unavailable") {
		t.Fatal("unconfigured non-member did not refuse account pairing")
	}
	if w := remoteRequest(t, guest.d, "POST", "pair/create", ""); w.Code != 409 || !strings.Contains(w.Body.String(), "relay_not_configured") {
		t.Fatal("unconfigured legacy pairing error changed")
	}
	body, _ := json.Marshal(wsremote.ServeConfigUpdate{TransportKind: wsremote.TransportDirectRelayWS, RelayURL: server.URL, HostToken: "relay-host-token"})
	if w := remoteRequest(t, guest.d, "PUT", "serve/config", string(body)); w.Code != 200 {
		t.Fatalf("serve setup: %d", w.Code)
	}
	w := remoteRequest(t, guest.d, "POST", "pair/create", `{"scope":"account"}`)
	if w.Code != 409 {
		t.Fatalf("non-member account pairing: %d", w.Code)
	}
	var refusal struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &refusal); err != nil || refusal.Error.Code != "account_pairing_unavailable" {
		t.Fatal("incorrect account refusal")
	}
	w = remoteRequest(t, guest.d, "POST", "pair/create", "")
	if w.Code != 200 {
		t.Fatalf("legacy empty request: %d", w.Code)
	}
	var legacy map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &legacy); err != nil {
		t.Fatal(err)
	}
	if _, ok := legacy["account_pairing"]; ok {
		t.Fatal("non-member response gained account member")
	}

	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{AccountBootstrapToken: "bootstrap-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	accountServer := httptest.NewServer(relay)
	t.Cleanup(accountServer.Close)
	member := remoteFixture(t, nil, nil)
	if err = member.bridge.Account().Bootstrap(context.Background(), accountServer.URL, "bootstrap-secret", "A"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body, scope string
		approver          bool
	}{
		{"empty", "", "account", true},
		{"empty-object", `{}`, "account", true},
		{"future-member", `{"future_option":true}`, "account", true},
		{"explicit-account", `{"scope":"account","approver":false}`, "account", false},
		{"explicit-approver", `{"approver":true}`, "account", true},
		{"host", `{"scope":"host","approver":true}`, "host", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := remoteRequest(t, member.d, "POST", "pair/create", tc.body)
			if w.Code != 200 {
				t.Fatalf("create status %d", w.Code)
			}
			var result wsremote.PairingCreateResult
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.AccountPairing == nil || result.AccountPairing.Scope != tc.scope || result.AccountPairing.Approver != tc.approver {
				t.Fatal("route lost effective pairing options")
			}
			if result.PairingCode == "" || result.PairURI == "" || result.QRSVG == "" || result.ExpiresAt.IsZero() {
				t.Fatal("route lost legacy result")
			}
		})
	}
	for _, body := range []string{`{"scope":"unknown"}`, `{"approver":"true"}`, `{"scope":123}`} {
		w := remoteRequest(t, member.d, "POST", "pair/create", body)
		if w.Code != 400 {
			t.Fatalf("malformed pairing options: status=%d", w.Code)
		}
	}
}
