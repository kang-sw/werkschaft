package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsremote"
)

func TestRemoteBridgeMailboxLifecycle(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	mail := newRemoteMailbox(io.Discard)
	remote := newRemoteBridge(io.Discard)
	wsmailbox.EnablePersistent()
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	var opened bool
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: version, Log: io.Discard,
		OnMetaReady: func(d *wsdashboard.Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
			if err := mail.open(dir, d, nil); err != nil {
				t.Error(err)
				return
			}
			if err := remote.open(dir, d, mail); err != nil {
				t.Error(err)
				return
			}
			opened = true
		},
		BeforeUnlock: func() {
			if err := remote.close(); err != nil {
				t.Error(err)
			}
			if err := mail.close(); err != nil {
				t.Error(err)
			}
		},
	})
	if err != nil {
		_ = remote.close()
		_ = mail.close()
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if !opened {
		t.Fatal("bridge did not open under dashboard lock")
	}
	if err := mail.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := remote.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := remote.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{wsremote.DBName, wsremote.BridgeDBName} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() == 0 {
			t.Fatalf("sidecar %s: %v", name, err)
		}
	}
	// Native bootstrap obtains exactly the same cookie a localhost browser uses.
	req := httptest.NewRequest("POST", "http://127.0.0.1/auth/cookie", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	w := httptest.NewRecorder()
	d.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("cookie bootstrap: %d %s", w.Code, w.Body)
	}
	var cookie struct{ Name, Value string }
	if err := json.Unmarshal(w.Body.Bytes(), &cookie); err != nil {
		t.Fatal(err)
	}
	request := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "http://127.0.0.1/api/remote/"+path, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
		w := httptest.NewRecorder()
		d.Handler().ServeHTTP(w, req)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable remote API")
		}
		return w
	}
	w = request("serve/status")
	var status wsremote.ServeStatusView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || status.HostID == "" || status.TransportKind != wsremote.TransportLocalOnly || status.HasHostToken {
		t.Fatalf("status=%d %s", w.Code, w.Body)
	}
	w = request("sessions")
	var sessions struct {
		Entries []wsremote.SessionDirectoryEntry
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &sessions) != nil || sessions.Entries == nil || len(sessions.Entries) != 0 {
		t.Fatalf("sessions=%d %s", w.Code, w.Body)
	}
	if err := remote.close(); err != nil {
		t.Fatal(err)
	}
	if err := remote.close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"serve/status", "sessions"} {
		w = request(path)
		var response struct{ Error wsremote.APIError }
		if w.Code != 503 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Error.Code != "bridge_unavailable" {
			t.Fatalf("detached=%d %s", w.Code, w.Body)
		}
	}
	// Closing the bridge leaves the mailbox usable and its schema untouched.
	mb, err := mail.available()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mb.ListBindings(); err != nil {
		t.Fatal(err)
	}
	if err = mail.close(); err != nil {
		t.Fatal(err)
	}
	if err = mail.close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, wsremote.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var schema int
	if err = db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil || schema != 1 {
		t.Fatalf("mailbox user_version=%d err=%v", schema, err)
	}
}

func TestRemoteBridgeWithoutMailboxStaysDetached(t *testing.T) {
	remote := newRemoteBridge(nil)
	if err := remote.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := remote.close(); err != nil {
		t.Fatal(err)
	}
	if err := remote.open(t.TempDir(), &wsdashboard.Daemon{}, newRemoteMailbox(io.Discard)); err == nil {
		t.Fatal("opened before mailbox")
	}
}
