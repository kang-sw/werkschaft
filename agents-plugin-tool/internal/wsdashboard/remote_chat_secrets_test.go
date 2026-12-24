package wsdashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wssecret"
)

func remoteMessage(t *testing.T, d *Daemon, method, path string) string {
	t.Helper()
	w := remoteRequest(t, d, method, path, "{}")
	remoteError(t, w, 503, "bridge_unavailable")
	var resp struct{ Error wsremote.APIError }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Error.Message
}

func TestRemoteChatStatusSecretsDiagnosticOnlyWhenBlocked(t *testing.T) {
	d := authFixture(t)
	if m := remoteMessage(t, d, "GET", "serve/status"); m != "remote bridge is unavailable" {
		t.Fatalf("unblocked status must be generic: %s", m)
	}
	d.SetRemoteBridgeSecretsBlocked(true)
	m := remoteMessage(t, d, "GET", "serve/status")
	for _, want := range []string{wssecret.KeyringName, wsremote.BridgeDBName, "-wal", "ws-mcp credential reset-keyring", "--confirm"} {
		if !strings.Contains(m, want) {
			t.Fatalf("diagnostic lacks %q: %s", want, m)
		}
	}
	if strings.Contains(m, d.dir) {
		t.Fatalf("diagnostic leaks a path: %s", m)
	}
	for _, c := range [][2]string{{"GET", "sessions"}, {"GET", "devices"}, {"POST", "serve/health"}, {"PUT", "serve/config"}} {
		if g := remoteMessage(t, d, c[0], c[1]); g != "remote bridge is unavailable" {
			t.Fatalf("%s %s must stay generic: %s", c[0], c[1], g)
		}
	}
	// An unauthenticated caller never sees the diagnostic.
	r := authRequest("GET", "/api/remote/serve/status", "")
	w := authServe(d, r)
	if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "reset-keyring") {
		t.Fatalf("unauthenticated: %d %s", w.Code, w.Body)
	}
}

func TestRemoteChatStatusSecretsNoticeClearsWhenAttached(t *testing.T) {
	f := remoteFixture(t, nil, nil)
	d := f.d
	d.SetRemoteBridge(nil)
	d.SetRemoteBridgeSecretsBlocked(true)
	d.SetRemoteBridge(f.bridge)
	w := remoteRequest(t, f.d, "GET", "serve/status", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "reset-keyring") {
		t.Fatalf("attached status: %d %s", w.Code, w.Body)
	}
	// Detaching afterwards is a plain shutdown, not a secrets failure.
	d.SetRemoteBridge(nil)
	if m := remoteMessage(t, d, "GET", "serve/status"); m != "remote bridge is unavailable" {
		t.Fatalf("stale notice after attach: %s", m)
	}
}

func TestRemoteChatStatusSaltOnlyKeyringWarning(t *testing.T) {
	saltDir := filepath.Join(t.TempDir(), "salt")
	k, err := wssecret.OpenWithProtector(filepath.Join(saltDir, "auth"), wssecret.SaltOnlyProtector())
	if err != nil && !errors.Is(err, wssecret.ErrAbsent) {
		t.Fatal(err)
	}
	if err = k.Ensure(); err != nil {
		t.Fatal(err)
	}
	store, err := wsremote.OpenBridgeStore(filepath.Join(saltDir, wsremote.BridgeDBName), wsremote.BridgeStoreOptions{Secrets: k})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) { o.Store = store })
	w := remoteRequest(t, f.d, "GET", "serve/status", "")
	var view map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil {
		t.Fatalf("status=%d %s", w.Code, w.Body)
	}
	warn, _ := view["protection_warning"].(string)
	if warn != wsremote.BridgeProtectionWarning || !strings.Contains(warn, "salt-only") || strings.Contains(warn, saltDir) {
		t.Fatalf("warning=%q", warn)
	}
}
