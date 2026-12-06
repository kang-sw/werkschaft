package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremote"
	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

func TestRemoteMeshRoutes(t *testing.T) {
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{AccountBootstrapToken: "bootstrap-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	server := httptest.NewServer(relay)
	t.Cleanup(server.Close)
	f := remoteFixture(t, nil, nil)
	body, _ := json.Marshal(map[string]string{"relay_url": server.URL, "bootstrap_token": "bootstrap-secret", "host_label": "mesh host"})
	remoteObject(t, accountRoute(t, f, "join", string(body)), 200, "state")
	for _, tc := range []struct{ path, body string }{
		{"", ""}, {"enabled", `{"enabled":true}`}, {"pause", `{"paused":true}`}, {"pause", `{"paused":false}`}, {"breakers/reset", `{}`}, {"breakers/reset", `{"pair_id":"missing"}`}, {"enabled", `{"enabled":false}`},
	} {
		method, path := "POST", "serve/mesh/"+tc.path
		if tc.path == "" {
			method, path = "GET", "serve/mesh"
		}
		w := remoteRequest(t, f.d, method, path, tc.body)
		remoteObject(t, w, 200, "available", "mesh_enabled", "paused", "pause_seq", "peers", "breakers", "roster_warnings")
		var got wsremote.MeshStatus
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if tc.path == "enabled" && got.MeshEnabled != (tc.body == `{"enabled":true}`) {
			t.Fatalf("toggle: %s", w.Body)
		}
		if tc.path == "pause" && got.Paused != (tc.body == `{"paused":true}`) {
			t.Fatalf("pause: %s", w.Body)
		}
	}
}
func TestRemoteMeshErrors(t *testing.T) {
	for code, status := range map[string]int{"not_member": 409, "not_approver": 403, "stale_pause": 409, "relay_unavailable": 502} {
		w := httptest.NewRecorder()
		w.Header().Set("Cache-Control", "no-store")
		remoteMeshError(w, fmt.Errorf("wrapped: %w", &account.Error{Code: code}))
		remoteError(t, w, status, code)
	}
}
func TestRemoteMeshValidation(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	for _, path := range []string{"serve/mesh", "serve/mesh/enabled", "serve/mesh/pause", "serve/mesh/breakers/reset"} {
		remoteError(t, remoteRequest(t, f.d, "DELETE", path, "{}"), 405, "method_not_allowed")
		r := authRequest("POST", "/api/remote/"+path, "{}")
		r.Header.Set("Origin", "http://"+r.Host)
		remoteError(t, authServe(f.d, r), 401, "unauthorized")
		r = authRequest("POST", "/api/remote/"+path, "{}")
		r.AddCookie(authCookie(t, f.d))
		r.Header.Set("Origin", "https://evil.invalid")
		remoteError(t, authServe(f.d, r), 403, "forbidden")
		if path == "serve/mesh" {
			continue
		}
		for _, body := range []string{"", `[]`, `null`, `{} {}`, `{"unknown":true}`, `{"enabled":"yes"}`, `{"paused":42}`, `{"pair_id":true}`} {
			remoteError(t, remoteRequest(t, f.d, "POST", path, body), 400, "invalid_request")
		}
	}
	for _, path := range []string{"enabled", "pause"} {
		for _, body := range []string{`{}`, `{"enabled":null}`, `{"paused":null}`} {
			remoteError(t, remoteRequest(t, f.d, "POST", "serve/mesh/"+path, body), 400, "invalid_request")
		}
	}
	remoteError(t, remoteRequest(t, f.d, "POST", "serve/mesh/pause", `{"paused":true}`), 409, "not_member")
	remoteError(t, remoteRequest(t, f.d, "GET", "serve/mesh/unknown", ""), 404, "not_found")
}
func TestRemoteMeshUnavailable(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	w := remoteRequest(t, f.d, "GET", "serve/mesh", "")
	remoteObject(t, w, 200, "available")
	var status wsremote.MeshStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.Available {
		t.Fatalf("status=%s err=%v", w.Body, err)
	}
	f.d.SetRemoteBridge(nil)
	remoteError(t, remoteRequest(t, f.d, "GET", "serve/mesh", ""), 503, "bridge_unavailable")
}
