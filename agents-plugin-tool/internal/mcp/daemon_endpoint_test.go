package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestWorkerForwardAndMetaClientDaemonEndpoint(t *testing.T) {
	setupMailboxTestEnv(t)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			io.WriteString(w, `{"service":"ws-dashboard","pid":42}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer capability" {
			t.Error("forward lost capability")
		}
		if r.URL.Path == wsdashboard.SessionPeersPath {
			io.WriteString(w, `[]`)
			return
		}
		io.WriteString(w, `{}`)
	}))
	defer host.Close()
	_, portText, err := net.SplitHostPort(host.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	ep := wsdashboard.Endpoint{Port: port, PID: 42, Token: "capability"}
	provider := func() (wsdashboard.Endpoint, bool) { return ep, true }
	for _, tc := range []struct {
		name      string
		provider  wsdashboard.EndpointProvider
		wantStats int64
	}{
		{"daemon", provider, 0}, {"standalone", nil, 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Endpoint: tc.provider, Env: []string{
				"WS_CACHE_HOME=" + t.TempDir(), "WS_CONFIG_HOME=" + t.TempDir(), wsagent.EnvPiToken + "=capability", wsagent.EnvPiEndpoint + "=http://127.0.0.1:1",
			}})
			defer s.Close()
			dir, err := s.dashboard.stateDir()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(ep)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "endpoint.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			before := wsstate.FileIOCounters()
			for range 8 {
				if _, err := s.readWorkspacePeers("reply001"); err != nil {
					t.Fatal(err)
				}
				var answer map[string]any
				if err := s.workerCall(context.Background(), "agent.list", map[string]any{}, time.Second, &answer); err != nil {
					t.Fatal(err)
				}
				if _, err := s.lookupHasAgentRecord(dir, "reply001"); err != nil {
					t.Fatal(err)
				}
			}
			after := wsstate.FileIOCounters()
			if n := registrationSiteIO(before, after, "", "stat"); n != tc.wantStats {
				t.Fatalf("all-site endpoint stats=%d, want %d", n, tc.wantStats)
			}
			if tc.wantStats == 0 && registrationSiteIO(before, after, "", "") != 0 {
				t.Fatal("daemon forwards performed file I/O")
			}
			token, url, ok := s.workerForward()
			if !ok || token != "capability" || url != fmt.Sprintf("http://127.0.0.1:%d", port) {
				t.Fatalf("endpoint=%s token=%s ok=%v", url, token, ok)
			}
		})
	}
}
