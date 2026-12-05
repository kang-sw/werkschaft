package wsdashboard

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"net/http/httptest"
	"testing"
)

func TestRemotePWAOriginRoute(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	for _, raw := range []string{"https://example.com/app", ""} {
		body, _ := json.Marshal(map[string]string{"pwa_origin": raw})
		w := remoteRequest(t, f.d, "PUT", "serve/pwa-origin", string(body))
		obj := remoteObject(t, w, 200, "pwa_origin", "pwa_origin_override")
		var view wsremote.ServeStatusView
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		want := raw
		if want == "" {
			want = wsremote.DefaultPWAOrigin
		} else {
			want += "/"
		}
		if view.PWAOrigin != want {
			t.Fatal("wrong origin")
		}
		if raw == "" && string(obj["pwa_origin_override"]) != `""` {
			t.Fatal("reset missing")
		}
	}
	for _, body := range []string{`{"pwa_origin":"http://localhost"}`, `{"pwa_origin":1}`, `{`, `null`} {
		remoteError(t, remoteRequest(t, f.d, "PUT", "serve/pwa-origin", body), 400, "invalid_request")
	}
	remoteError(t, remoteRequest(t, f.d, "GET", "serve/pwa-origin", ""), 405, "method_not_allowed")
	f.bridge.Close()
	remoteError(t, remoteRequest(t, f.d, "PUT", "serve/pwa-origin", `{"pwa_origin":""}`), 503, "bridge_unavailable")
	f.d.SetRemoteBridge(nil)
	remoteError(t, remoteRequest(t, f.d, "PUT", "serve/pwa-origin", `{"pwa_origin":""}`), 503, "bridge_unavailable")
}

func TestRemotePWAOriginPreservesActiveRelay(t *testing.T) {
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{HostToken: "secret", Store: wsremoterelay.NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(relay)
	defer server.Close()
	defer relay.Close()
	f := remoteFixture(t, nil, nil)
	_, err = f.bridge.UpdateServeConfig(context.Background(), wsremote.ServeConfigUpdate{TransportKind: wsremote.TransportDirectRelayWS, RelayURL: server.URL, HostToken: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	before := f.store.ServeConfig()
	remoteObject(t, remoteRequest(t, f.d, "PUT", "serve/pwa-origin", `{"pwa_origin":"https://example.com"}`), 200)
	if f.store.ServeConfig() != before {
		t.Fatal("relay config changed")
	}
	w := remoteRequest(t, f.d, "POST", "pair/create", "")
	remoteObject(t, w, 200, "pair_uri", "pwa_pair_url", "pwa_origin")
	var result wsremote.PairingCreateResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.PWAOrigin != "https://example.com/" {
		t.Fatal("pairing ignored custom origin")
	}
	svg, err := wsremote.RenderQRSVG(result.PWAPairURL)
	if err != nil || svg != result.QRSVG {
		t.Fatal("HTTP QR payload mismatch")
	}
}
