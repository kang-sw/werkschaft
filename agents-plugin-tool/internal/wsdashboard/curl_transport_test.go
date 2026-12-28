package wsdashboard

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCurlNetworkSelfPort(t *testing.T) {
	n := curlTestNetwork()
	n.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "external.test":
			return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
		case "mixed.test":
			return []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("127.0.0.2")}, nil
		default:
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
	}
	for _, host := range []string{"127.0.0.1", "127.255.1.2", "::1", "::ffff:127.0.0.1", "0.0.0.0", "::", "::ffff:0.0.0.0", "::1%lo0", "localhost", "rebound.test", "mixed.test"} {
		if _, _, err := n.resolve(context.Background(), host, "8123", 8123); err == nil {
			t.Fatalf("self destination accepted: %s", host)
		}
		if _, _, err := n.resolve(context.Background(), host, "8124", 8123); err != nil {
			t.Fatalf("other local port denied: %s: %v", host, err)
		}
	}
	for _, host := range []string{"external.test", "192.168.2.1", "10.0.0.1", "172.16.0.1", "fe80::1%en0"} {
		if _, _, err := n.resolve(context.Background(), host, "8123", 8123); err != nil {
			t.Fatalf("nonlocal destination denied: %s: %v", host, err)
		}
	}
}

func TestCurlNetworkDialRebind(t *testing.T) {
	session, _ := curlFixture(t)
	for _, rebind := range []bool{false, true} {
		var lookups, dials atomic.Int64
		n := curlTestNetwork()
		n.lookup = func(context.Context, string) ([]netip.Addr, error) {
			call := lookups.Add(1)
			if rebind && call > 1 {
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
		}
		n.dial = func(_ context.Context, _, address string) (net.Conn, error) {
			dials.Add(1)
			if address != "192.0.2.10:8123" {
				t.Errorf("unvalidated address dialed: %s", address)
			}
			return nil, errors.New("fixture stops the dial")
		}
		var received atomic.Int64
		_, transport := n.client(8123, session, false, &received)
		if _, _, err := n.resolve(context.Background(), "rebound.test", "8123", 8123); err != nil {
			t.Fatal(err)
		}
		_, err := transport.DialContext(context.Background(), "tcp", "rebound.test:8123")
		if err == nil || (rebind && dials.Load() != 0) || (!rebind && dials.Load() != 1) {
			t.Fatalf("dial rebind=%v dials %d err %v", rebind, dials.Load(), err)
		}
		transport.CloseIdleConnections()
	}
}

func TestCurlNetworkProxyPolicy(t *testing.T) {
	session, _ := curlFixture(t)
	n := curlTestNetwork()
	var selections atomic.Int64
	proxyURL, _ := url.Parse("http://proxy.test:8080")
	n.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "local.test":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		case "self-proxy.test":
			return []netip.Addr{netip.MustParseAddr("::ffff:127.0.0.1")}, nil
		default:
			return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
		}
	}
	n.proxy = func(*http.Request) (*url.URL, error) { selections.Add(1); return proxyURL, nil }
	var count atomic.Int64
	_, transport := n.client(8123, session, false, &count)
	defer transport.CloseIdleConnections()
	for _, raw := range []string{"http://127.0.0.1:8124", "http://local.test:8124", "http://external.test:8123"} {
		req, _ := http.NewRequest("GET", raw, nil)
		proxy, err := transport.Proxy(req)
		if err != nil || proxy != nil || selections.Load() != 0 {
			t.Fatalf("proxy not bypassed: %s %v %v selections %d", raw, proxy, err, selections.Load())
		}
	}
	for _, raw := range []string{"http://127.0.0.1:8123", "http://local.test:8123", "http://[::]:8123"} {
		req, _ := http.NewRequest("GET", raw, nil)
		if _, err := transport.Proxy(req); err == nil {
			t.Fatalf("proxy bypassed self protection: %s", raw)
		}
	}
	external, _ := http.NewRequest("GET", "https://external.test/api", nil)
	got, err := transport.Proxy(external)
	if err != nil || got != proxyURL || selections.Load() != 1 {
		t.Fatalf("enterprise proxy lost: %v %v", got, err)
	}
	for _, raw := range []string{"http://self-proxy.test:8123", "http://[::]:8123", "ftp://proxy.test:8080", "http://proxy.test:/"} {
		proxyURL, _ = url.Parse(raw)
		if _, err := transport.Proxy(external); err == nil {
			t.Fatalf("unsafe proxy accepted: %s", raw)
		}
	}
}

func TestCurlNetworkProxyRebind(t *testing.T) {
	session, _ := curlFixture(t)
	n := curlTestNetwork()
	var proxyLookups, dials atomic.Int64
	n.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "proxy.test" && proxyLookups.Add(1) > 1 {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}
	n.proxy = func(*http.Request) (*url.URL, error) { return url.Parse("http://proxy.test:8123") }
	n.dial = func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return nil, errors.New("unexpected dial")
	}
	_, _, err := runCurl(context.Background(), session, CurlRequest{URL: "http://external.test/api"}, &curlTestSource{}, 8123, n)
	if err == nil || dials.Load() != 0 || proxyLookups.Load() < 2 {
		t.Fatalf("proxy rebind escaped: lookups %d dials %d %v", proxyLookups.Load(), dials.Load(), err)
	}
}

func TestCurlNetworkProxyLocalAndEnterpriseFixtures(t *testing.T) {
	session, _ := curlFixture(t)
	var targetCalls, proxyCalls atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetCalls.Add(1)
		io.WriteString(w, "local")
	}))
	defer target.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyCalls.Add(1)
		if r.URL.Host != "external.test" {
			t.Errorf("proxy target = %s", r.URL)
		}
		io.WriteString(w, "proxied")
	}))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	n := curlTestNetwork()
	n.proxy = func(*http.Request) (*url.URL, error) { return proxyURL, nil }
	n.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "external.test" {
			return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	out, _, err := runCurl(context.Background(), session, CurlRequest{URL: target.URL}, &curlTestSource{}, 1, n)
	if err != nil || out.Body != "local" || targetCalls.Load() != 1 || proxyCalls.Load() != 0 {
		t.Fatalf("local fixture: %+v %v", out, err)
	}
	out, _, err = runCurl(context.Background(), session, CurlRequest{URL: "http://external.test/api"}, &curlTestSource{}, 1, n)
	if err != nil || out.Body != "proxied" || proxyCalls.Load() != 1 {
		t.Fatalf("proxy fixture: %+v %v", out, err)
	}
}

func TestCurlNetworkRedirectPolicy(t *testing.T) {
	session, _ := curlFixture(t)
	for _, destination := range []string{
		"http://127.0.0.1:8123/secret?token=private", "http://[::]:8123/",
		"http://rebound.test:8123/", "http://[::ffff:127.0.0.1]:8123/", "https://openrouter.ai/",
		"http://OPENROUTER.AI/", "https://openrouter/", "file:///tmp/private", "https://user:private@example.test/", "http://[bad]/",
	} {
		t.Run(destination, func(t *testing.T) {
			var calls int
			n := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
				calls++
				resp := curlTestResponse(302, "redirect")
				resp.Header.Set("Location", destination)
				return resp, nil
			})
			n.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
				if host == "rebound.test" {
					return []netip.Addr{netip.MustParseAddr("0.0.0.0")}, nil
				}
				return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
			}
			_, _, err := runCurl(context.Background(), session, CurlRequest{URL: "http://example.test/"}, &curlTestSource{}, 8123, n)
			if err == nil || calls != 1 || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "token=") {
				t.Fatalf("redirect escaped: calls %d %v", calls, err)
			}
		})
	}
	var revoked atomic.Bool
	old := session.Authorize
	session.Authorize = func() error {
		if revoked.Load() {
			return errors.New("revoked")
		}
		return old()
	}
	var calls int
	n := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		calls++
		revoked.Store(true)
		resp := curlTestResponse(302, "redirect")
		resp.Header.Set("Location", "http://allowed.test/")
		return resp, nil
	})
	_, _, err := runCurl(context.Background(), session, CurlRequest{URL: "http://example.test/"}, &curlTestSource{}, 1, n)
	if err == nil || calls != 1 {
		t.Fatalf("redirect authorization missed: %d %v", calls, err)
	}
}

// Without a slot, an unmanaged redirect to the former built-in alias stops
// before its name is looked up; the real host is an ordinary destination.
func TestCurlNetworkRedirectWithoutAnOpenRouterSlot(t *testing.T) {
	session, _ := curlFixture(t)
	for destination, want := range map[string]string{
		"https://openrouter/api": "example.test", "http://OpenRouter:8080/": "example.test",
		"https://openrouter.ai/api": "example.test openrouter.ai",
	} {
		t.Run(destination, func(t *testing.T) {
			var sent, lookups []string
			n := curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
				sent = append(sent, r.URL.Hostname())
				if len(sent) > 1 {
					if r.Header.Get("Authorization") != "" {
						t.Error("the redirect carried a credential")
					}
					return curlTestResponse(http.StatusOK, "{}"), nil
				}
				resp := curlTestResponse(http.StatusFound, "redirect")
				resp.Header.Set("Location", destination)
				return resp, nil
			})
			lookup := n.lookup
			n.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
				if !slices.Contains(lookups, host) {
					lookups = append(lookups, host)
				}
				return lookup(ctx, host)
			}
			source := &curlTestSource{secret: httpAuthSecret(t, "")}
			auth := newHTTPAuth(newHTTPAuthTestStore(), source, 1, n, nil)
			req := CurlRequest{URL: "https://example.test/", Headers: map[string]string{"Authorization": "Bearer caller"}}
			out, _, err := runCurlAuth(context.Background(), session, req, auth, 1, n)
			if followed := strings.Contains(want, " "); (err == nil) != followed || out.ManagedProvider != "" {
				t.Fatalf("redirect: %v (provider %q)", err, out.ManagedProvider)
			}
			if strings.Join(sent, " ") != want || strings.Join(lookups, " ") != want || source.calls.Load() != 0 {
				t.Fatalf("sent %v, looked up %v, account key reads %d", sent, lookups, source.calls.Load())
			}
		})
	}
}

func TestCurlNetworkRedirectReplayAndCredentialRemoval(t *testing.T) {
	session, _ := curlFixture(t)
	var mu sync.Mutex
	var bodies []string
	var credentials []string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		credentials = append(credentials, r.Header.Get("Authorization")+r.Header.Get("X-API-Key")+r.Header.Get("Cookie")+r.Header.Get("Referer"))
		mu.Unlock()
		if r.URL.Path == "/start" {
			w.Header().Set("Location", "/end")
			w.WriteHeader(307)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer target.Close()
	out, audit, err := runCurl(context.Background(), session, CurlRequest{
		URL: target.URL + "/start?token=private-query", Method: "POST", Body: "replay", Headers: map[string]string{"Authorization": "Bearer private", "X-API-Key": "key-private", "Cookie": "session=cookie-private"},
	}, &curlTestSource{}, 1, curlTestNetwork())
	mu.Lock()
	defer mu.Unlock()
	if err != nil || out.Status != 200 || len(bodies) != 2 || bodies[0] != "replay" || bodies[1] != "replay" || credentials[0] == "" || credentials[1] != "" || audit.ReqBytes != 12 {
		t.Fatalf("replay %+v %+v bodies %v credentials %v %v", out, audit, bodies, credentials, err)
	}
}

func TestCurlNetworkManagedTLSFixture(t *testing.T) {
	session, _ := curlFixture(t)
	const secret = "managed-fixture-secret"
	var calls atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Host != "openrouter.ai" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("credential not injected on exact host")
		}
		w.Header().Set("Location", "://malformed")
		w.WriteHeader(302)
		io.WriteString(w, secret)
	}))
	defer server.Close()
	n := curlTestNetwork()
	n.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}
	dialer := &net.Dialer{}
	n.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "192.0.2.10:443" {
			t.Errorf("managed dial address = %s", address)
		}
		return dialer.DialContext(ctx, network, server.Listener.Addr().String())
	}
	n.transport = func(transport *http.Transport) http.RoundTripper {
		transport.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		transport.TLSClientConfig.ServerName = "127.0.0.1"
		return transport
	}
	out, _, err := runCurl(context.Background(), session, CurlRequest{Domain: "openrouter", Path: "/api"}, &curlTestSource{secret: secret}, 1, n)
	if err != nil || out.Status != 302 || calls.Load() != 1 || strings.Contains(out.Body, secret) {
		t.Fatalf("TLS managed fixture %+v %v calls %d", out, err, calls.Load())
	}
}

func TestCurlNetworkRedirectOtherLocalPort(t *testing.T) {
	session, _ := curlFixture(t)
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "allowed-local") }))
	defer destination.Close()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, 302) }))
	defer target.Close()
	out, _, err := runCurl(context.Background(), session, CurlRequest{URL: target.URL}, &curlTestSource{}, 1, curlTestNetwork())
	if err != nil || out.Body != "allowed-local" {
		t.Fatalf("local redirect denied %+v %v", out, err)
	}
	// The destination itself can be designated the daemon port and is then blocked.
	u, _ := url.Parse(destination.URL)
	port, _ := strconv.Atoi(u.Port())
	_, _, err = runCurl(context.Background(), session, CurlRequest{URL: target.URL}, &curlTestSource{}, port, curlTestNetwork())
	if err == nil {
		t.Fatal("redirect reached daemon port")
	}
}

func TestCurlNetworkManagedLocationPreservation(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		for _, tc := range []struct {
			location string
			valid    bool
		}{
			{"https://api.example.test/jobs/123?page=1", true},
			{"/jobs/123?page=1", true},
			{"://malformed", false},
			{"https://example.test/%zz", false},
			{"https://example.test:bad/jobs", false},
		} {
			t.Run(strconv.Itoa(status)+"/"+tc.location, func(t *testing.T) {
				session, _ := curlFixture(t)
				calls := 0
				n := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
					calls++
					resp := curlTestResponse(status, "redirect body")
					resp.Header.Set("Location", tc.location)
					return resp, nil
				})
				var received atomic.Int64
				client, transport := n.client(1, session, true, &received)
				defer transport.CloseIdleConnections()
				req, err := http.NewRequest(http.MethodGet, "https://openrouter.ai/start", nil)
				if err != nil {
					t.Fatal(err)
				}
				want := curlRedactedSentinel
				if tc.valid {
					want = tc.location
				}
				checked := false
				checkRedirect := client.CheckRedirect
				client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
					checked = true
					if err := checkRedirect(next, via); err != http.ErrUseLastResponse {
						t.Fatalf("managed redirect refusal = %v", err)
					}
					return http.ErrUseLastResponse
				}
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil || calls != 1 || !checked || resp.StatusCode != status ||
					resp.Header.Get("Location") != want || string(body) != "redirect body" {
					t.Fatalf("calls=%d checked=%v status=%d location=%q body=%q err=%v",
						calls, checked, resp.StatusCode, resp.Header.Get("Location"), body, err)
				}
			})
		}
	}
}
