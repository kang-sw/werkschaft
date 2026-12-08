package wsdashboard

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

type endpointMetaTransport func(*http.Request) (*http.Response, error)

func (f endpointMetaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func endpointSiteCount(op string) int64 {
	var n int64
	for site, count := range wsstate.FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:") && strings.HasSuffix(site, ":"+op) {
			n += count
		}
	}
	return n
}

func TestMetaClientEndpointProviderAvoidsFileIO(t *testing.T) {
	dir := t.TempDir()
	ep := Endpoint{Port: 1234, PID: 42, Token: "daemon-token"}
	if err := writeEndpoint(dir, ep); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: endpointMetaTransport(func(r *http.Request) (*http.Response, error) {
		body := `{}`
		if r.URL.Path == "/health" {
			body = `{"service":"ws-dashboard","pid":42}`
		} else if r.URL.Path == SessionPeersPath {
			body = `[]`
		} else if r.Header.Get("Authorization") != "Bearer "+ep.Token {
			t.Error("metadata request lost daemon token")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	provider := func() (Endpoint, bool) { return ep, true }
	for _, tc := range []struct {
		name      string
		provider  EndpointProvider
		wantStats int64
	}{
		{"daemon", provider, 0}, {"standalone", nil, 30}, {"unbound", func() (Endpoint, bool) { return Endpoint{}, false }, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := wsstate.FileIOCounters()
			stats := endpointSiteCount("stat")
			for range 6 {
				ctx := context.Background()
				if _, err := FetchSessionPeers(ctx, client, dir, "reply001", tc.provider); err != nil {
					t.Fatal(err)
				}
				if _, _, err := FetchAgentRecord(ctx, client, dir, "reply001", "key", tc.provider); err != nil {
					t.Fatal(err)
				}
				if _, err := CheckHostedDescendant(ctx, client, dir, "lead0001", "reply001", "key", 16, tc.provider); err != nil {
					t.Fatal(err)
				}
				if _, err := HasAgentRecord(ctx, client, dir, "reply001", tc.provider); err != nil {
					t.Fatal(err)
				}
				if _, err := RequestPruneRegistrations(ctx, client, dir, time.Hour, tc.provider); err != nil {
					t.Fatal(err)
				}
			}
			if n := endpointSiteCount("stat") - stats; n != tc.wantStats {
				t.Fatalf("all-site stats=%d, want %d", n, tc.wantStats)
			}
			if tc.wantStats == 0 && wsstate.FileIOCounters()["file_io_total"] != before["file_io_total"] {
				t.Fatal("daemon metadata performed file I/O")
			}
		})
	}
	// Even an injected endpoint must pass health identity verification.
	ep.PID++
	if _, err := HasAgentRecord(context.Background(), client, dir, "reply001", provider); err == nil {
		t.Fatal("provider bypassed health identity check")
	}
}
