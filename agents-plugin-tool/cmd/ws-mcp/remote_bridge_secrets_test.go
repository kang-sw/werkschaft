package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wssecret"
)

const bridgeSecretCanary = "CANARY-not-a-key-0123456789"

// startBlockedBridge starts a daemon whose bridge open runs setup first and
// must fail. It returns the daemon-side GET helper and the open error.
func startBlockedBridge(t *testing.T, setup func(dir, authDir string)) (func(method, path string) *httptest.ResponseRecorder, error, string) {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "LOCALAPPDATA", "APPDATA"} {
		t.Setenv(name, home)
	}
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	credPath, err := wscred.DefaultPath("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	setup(dir, filepath.Dir(credPath))
	mail := newRemoteMailbox(io.Discard)
	remote := newRemoteBridge(io.Discard)
	wsmailbox.EnablePersistent()
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	var openErr error
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: version, Log: io.Discard,
		OnMetaReady: func(d *wsdashboard.Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
			if err := mail.open(dir, d, nil); err != nil {
				t.Error(err)
				return
			}
			openErr = remote.open(dir, d, mail)
		},
		BeforeUnlock: func() { _ = remote.close(); _ = mail.close() },
	})
	if err != nil {
		_ = remote.close()
		_ = mail.close()
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	req := httptest.NewRequest("POST", "http://127.0.0.1/auth/cookie", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	w := httptest.NewRecorder()
	d.Handler().ServeHTTP(w, req)
	var cookie struct{ Name, Value string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cookie) != nil {
		t.Fatalf("cookie bootstrap: %d %s", w.Code, w.Body)
	}
	do := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1/api/remote/"+path, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Origin", "http://"+r.Host)
		r.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
		w := httptest.NewRecorder()
		d.Handler().ServeHTTP(w, r)
		return w
	}
	return do, openErr, dir
}

func bridgeUnavailableMessage(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct{ Error wsremote.APIError }
	if w.Code != 503 || json.Unmarshal(w.Body.Bytes(), &resp) != nil || resp.Error.Code != "bridge_unavailable" {
		t.Fatalf("want 503 bridge_unavailable: %d %s", w.Code, w.Body)
	}
	return resp.Error.Message
}

func TestRemoteBridgeSecretsUnopenableKeyringDiagnostic(t *testing.T) {
	do, openErr, dir := startBlockedBridge(t, func(_, authDir string) {
		if err := os.MkdirAll(authDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(authDir, wssecret.KeyringName), []byte(bridgeSecretCanary), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	if openErr == nil || !strings.Contains(openErr.Error(), wsremote.BridgeDBName) || !strings.Contains(openErr.Error(), "credential reset-keyring") {
		t.Fatalf("open error must name %s and the reset command: %v", wsremote.BridgeDBName, openErr)
	}
	msg := bridgeUnavailableMessage(t, do("GET", "serve/status"))
	for _, want := range []string{wssecret.KeyringName, wsremote.BridgeDBName, "ws-mcp credential reset-keyring", "reset-keyring --confirm"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("diagnostic lacks %q: %s", want, msg)
		}
	}
	for _, leak := range []string{dir, filepath.Dir(dir), bridgeSecretCanary, "unreadable"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("diagnostic leaks %q: %s", leak, msg)
		}
	}
	// Only the authenticated status read carries the diagnostic.
	for _, c := range [][2]string{{"GET", "sessions"}, {"POST", "serve/health"}, {"GET", "devices"}} {
		if m := bridgeUnavailableMessage(t, do(c[0], c[1])); m != "remote bridge is unavailable" {
			t.Fatalf("%s %s must stay generic: %s", c[0], c[1], m)
		}
	}
}

func TestRemoteBridgeSecretsOtherOpenFailureStaysGeneric(t *testing.T) {
	do, openErr, _ := startBlockedBridge(t, func(dir, _ string) {
		if err := os.Mkdir(filepath.Join(dir, wsremote.BridgeDBName), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if openErr == nil {
		t.Fatal("bridge opened over a directory")
	}
	if m := bridgeUnavailableMessage(t, do("GET", "serve/status")); m != "remote bridge is unavailable" {
		t.Fatalf("unrelated failure must stay generic: %s", m)
	}
}

func TestRemoteBridgeSecretsHealthyOpenHasNoNotice(t *testing.T) {
	do, openErr, _ := startBlockedBridge(t, func(_, _ string) {})
	if openErr != nil {
		t.Fatal(openErr)
	}
	w := do("GET", "serve/status")
	var status wsremote.ServeStatusView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || status.HostID == "" {
		t.Fatalf("status=%d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "protection_warning") && status.ProtectionWarning == "" {
		t.Fatalf("empty warning serialized: %s", w.Body)
	}
}
