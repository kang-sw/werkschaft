package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestEnsureHotSession(t *testing.T) {
	t.Parallel()

	for _, status := range []int{200, 404, 503, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			dir := t.TempDir()
			cold := filepath.Join(dir, "sessions-archive", "20261211", "cold")
			if status == 200 {
				if err := os.MkdirAll(cold, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cold, "promoted"), []byte("retained"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var calls atomic.Int64
			debug := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/health" {
					_ = json.NewEncoder(w).Encode(wsdashboard.HealthInfo{Service: "ws-dashboard", PID: os.Getpid()})
					return
				}
				if r.URL.Path != wsdashboard.MetaSessionPromotePath {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				calls.Add(1)
				if status == 200 && calls.Load() == 1 {
					if err := os.MkdirAll(filepath.Dir(wsdashboard.SessionDir(dir, "cold")), 0700); err != nil {
						t.Error(err)
					}
					if err := os.Rename(cold, wsdashboard.SessionDir(dir, "cold")); err != nil {
						t.Error(err)
					}
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			ep := wsdashboard.Endpoint{PID: os.Getpid(), Token: "test"}
			if _, err := fmt.Sscanf(server.URL, "http://127.0.0.1:%d", &ep.Port); err != nil {
				t.Fatal(err)
			}
			opts := sessionHotOptions{endpoint: func() (wsdashboard.Endpoint, bool) { return ep, true }, debug: func(string, map[string]any) { debug++ }}
			err := ensureHotSession(context.Background(), dir, "cold", opts)
			if status == 500 {
				if written, writeErr := dashboardWriteRow(dir, &dashboardSession{}, wsdashboard.Registration{ReplyID: "cold"}, opts); writeErr == nil || written {
					t.Fatal("write accepted live promotion error", written, writeErr)
				}
				if err == nil {
					t.Fatal("live promotion failure accepted")
				}
				if _, err := os.Stat(wsdashboard.SessionDir(dir, "cold")); !os.IsNotExist(err) {
					t.Fatal("failure created hot", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			sess := &dashboardSession{}
			if written, err := dashboardWriteRow(dir, sess, wsdashboard.Registration{ReplyID: "cold"}, opts); err != nil || !written {
				t.Fatal(written, err)
			}
			if calls.Load() != 2 {
				t.Fatalf("create/reopen must both request admission: %d", calls.Load())
			}
			// Routine writes on the live attachment reuse admission without HTTP.
			if written, err := dashboardWriteRow(dir, sess, wsdashboard.Registration{ReplyID: "cold"}, opts); err != nil || !written {
				t.Fatal(written, err)
			}
			if calls.Load() != 2 {
				t.Fatalf("routine write re-admitted: %d", calls.Load())
			}
			sess.idle = true
			if written, err := dashboardWriteRow(dir, sess, wsdashboard.Registration{ReplyID: "cold"}, opts); err != nil || !written {
				t.Fatal(written, err)
			}
			if calls.Load() != 3 {
				t.Fatalf("resume skipped admission: %d", calls.Load())
			}
			if status == 200 {
				raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(dir, "cold"), "promoted"))
				if err != nil || string(raw) != "retained" {
					t.Fatal(string(raw), err)
				}
			}
			if status != 200 && debug == 0 {
				t.Fatal("fallback not logged")
			}
		})
	}
}
func TestEnsureHotSessionExistingRequiresAdmission(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.MkdirAll(wsdashboard.SessionDir(dir, "hot"), 0700); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if err := ensureHotSession(context.Background(), dir, "hot", sessionHotOptions{endpoint: func() (wsdashboard.Endpoint, bool) { calls++; return wsdashboard.Endpoint{}, false }}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("hot admission daemon lookups=%d", calls)
	}
}
