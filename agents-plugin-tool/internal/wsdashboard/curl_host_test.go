package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type curlTestSource struct {
	secret  string
	err     error
	calls   atomic.Int64
	request wscred.Request
}

func (s *curlTestSource) Credential(ctx context.Context, req wscred.Request) (wscred.Credential, error) {
	s.calls.Add(1)
	s.request = req
	return wscred.Credential{Provider: req.Provider, Secret: wscred.NewSecret(s.secret)}, s.err
}
func curlTestNetwork() curlNetwork {
	n := defaultCurlNetwork()
	n.proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	return n
}

type curlTestRoundTrip func(*http.Request) (*http.Response, error)

func (f curlTestRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func curlFakeNetwork(handler func(*http.Request) (*http.Response, error)) curlNetwork {
	n := curlTestNetwork()
	n.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
	}
	n.transport = func(*http.Transport) http.RoundTripper { return curlTestRoundTrip(handler) }
	return n
}
func curlTestResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

// runCurl drives runCurlAuth through an HTTP auth service holding only a
// default-shared linked OpenRouter slot over source (a nil source means no
// service), with the same network for the request and the service.
func runCurl(ctx context.Context, session CurlSession, req CurlRequest, source wscred.Source, port int, network curlNetwork) (CurlResponse, CurlAudit, error) {
	var auth *HTTPAuth
	if source != nil {
		store := newHTTPAuthTestStore()
		store.link(wshttpauth.DefaultShared)
		auth = newHTTPAuth(store, source, port, network, nil)
	}
	return runCurlAuth(ctx, session, req, auth, port, network)
}

func TestCurlHostOrdinaryHTTP(t *testing.T) {
	session, _ := curlFixture(t)
	var mu sync.Mutex
	var gotBody, gotHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotBody = string(raw)
		gotHeader = r.Header.Get("X-Test")
		mu.Unlock()
		w.Header().Set("X-Reply", "ok")
		io.WriteString(w, `{"usage":{"total_tokens":3,"cost":0}}`)
	}))
	defer server.Close()
	source := &curlTestSource{secret: "unused"}
	out, audit, err := runCurl(context.Background(), session, CurlRequest{
		URL: server.URL + "/path?query=hidden", Method: "POST", Headers: map[string]string{"X-Test": "value"}, Body: map[string]any{"hello": "world"},
	}, source, 1, curlTestNetwork())
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if out.Status != 200 || out.StatusText != "OK" || out.Headers["X-Reply"] != "ok" || out.Usage == nil ||
		audit.Method != "POST" || audit.Path != "/path" || strings.Contains(audit.Path, "?") || audit.ReqBytes != int64(len(gotBody)) ||
		audit.RespBytes != out.Bytes || gotBody != `{"hello":"world"}` || gotHeader != "value" || source.calls.Load() != 0 {
		t.Fatalf("result = %+v audit %+v body %q header %q", out, audit, gotBody, gotHeader)
	}
}

func TestCurlHostFailClosed(t *testing.T) {
	session, _ := curlFixture(t)
	source := &curlTestSource{secret: "managed-value"}
	var sent atomic.Int64
	network := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return curlTestResponse(200, "ok"), nil
	})
	for _, test := range []struct {
		name    string
		req     CurlRequest
		port    int
		source  wscred.Source
		session CurlSession
	}{
		{"no-port", CurlRequest{URL: "http://example.test/"}, 0, source, session},
		{"no-store", CurlRequest{URL: "http://example.test/"}, 1, nil, session},
		{"no-boundary", CurlRequest{URL: "http://example.test/"}, 1, source, CurlSession{Authorize: func() error { return nil }}},
		{"no-authorizer", CurlRequest{URL: "http://example.test/"}, 1, source, CurlSession{Files: session.Files}},
		{"timeout", CurlRequest{URL: "http://example.test/", TimeoutSec: 301}, 1, source, session},
		{"nan", CurlRequest{URL: "http://example.test/", TimeoutSec: math.NaN()}, 1, source, session},
		{"infinite", CurlRequest{URL: "http://example.test/", TimeoutSec: math.Inf(1)}, 1, source, session},
		{"negative", CurlRequest{URL: "http://example.test/", TimeoutSec: -1}, 1, source, session},
		{"method", CurlRequest{URL: "http://example.test/", Method: "GET\nsecret"}, 1, source, session},
		{"host", CurlRequest{URL: "http://example.test/", Headers: map[string]string{"hOsT": "evil"}}, 1, source, session},
		{"header-name", CurlRequest{URL: "http://example.test/", Headers: map[string]string{"bad\nprivate": "value"}}, 1, source, session},
		{"header-value", CurlRequest{URL: "http://example.test/", Headers: map[string]string{"X-Test": "private\nvalue"}}, 1, source, session},
		{"header-duplicate", CurlRequest{URL: "http://example.test/", Headers: map[string]string{"X-Test": "a", "x-test": "b"}}, 1, source, session},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, audit, err := runCurl(context.Background(), test.session, test.req, test.source, test.port, network)
			if err == nil || sent.Load() != 0 || audit.ReqBytes != 0 || audit.RespBytes != 0 {
				t.Fatalf("did not fail closed: %+v, %v", audit, err)
			}
			if strings.Contains(err.Error(), "private") {
				t.Fatalf("raw header reflected: %v", err)
			}
		})
	}
}

func TestCurlHostManagedAuthAndRedirect(t *testing.T) {
	session, _ := curlFixture(t)
	const secret = "active-managed-key-123"
	for _, location := range []string{"http://evil.test/stolen?token=" + secret, "://malformed", string([]byte{0x7f}), "https://openrouter.ai/other"} {
		for _, status := range []int{301, 302, 303, 307, 308} {
			t.Run(strconv.Itoa(status)+"/"+strconv.Itoa(len(location)), func(t *testing.T) {
				source := &curlTestSource{secret: secret}
				var calls int
				network := curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.URL.Host != "openrouter.ai" || r.Header.Get("Authorization") != "Bearer "+secret || r.URL.Scheme != "https" {
						t.Fatalf("bad managed request: %v", r.URL)
					}
					resp := curlTestResponse(status, `{"echo":"`+secret+`","usage":{"total_tokens":7}}`)
					resp.Status = "302 " + secret
					resp.Header.Set("Location", location)
					resp.Header.Set(secret, secret)
					resp.Header.Set("Set-Cookie", "session="+secret)
					return resp, nil
				})
				out, audit, err := runCurl(context.Background(), session, CurlRequest{Domain: "openrouter", Path: "/api/v1/models", OutputPath: "out.json"}, source, 1, network)
				if err != nil || calls != 1 || out.Status != status || out.ManagedProvider != "openrouter" || out.Usage == nil ||
					out.OutputPath != "" || audit.Host != "openrouter.ai" || audit.RespBytes == 0 || source.request.Provider != wscred.ProviderOpenRouter {
					t.Fatalf("managed redirect %+v %+v %v calls %d", out, audit, err, calls)
				}
				encoded, _ := json.Marshal(out)
				if strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), "evil.test") {
					t.Fatalf("managed reflection: %s", encoded)
				}
				if _, err := os.Stat(filepath.Join(session.Files.Root, "out.json")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("redirect published output: %v", err)
				}
			})
		}
	}
	for _, header := range []string{"Authorization", "authorization", "aUtHoRiZaTiOn"} {
		source := &curlTestSource{secret: secret}
		_, _, err := runCurl(context.Background(), session, CurlRequest{Domain: "openrouter", Path: "/", Headers: map[string]string{header: "private"}}, source, 1, curlTestNetwork())
		if err == nil || source.calls.Load() != 0 {
			t.Fatal("managed caller authorization accepted")
		}
	}
	for _, source := range []*curlTestSource{{}, {err: errors.New("raw-provider-private")}} {
		_, _, err := runCurl(context.Background(), session, CurlRequest{Domain: "openrouter", Path: "/"}, source, 1, curlTestNetwork())
		if err == nil || strings.Contains(err.Error(), "raw-provider-private") || !strings.Contains(err.Error(), "configure") {
			t.Fatalf("unconfigured credential: %v", err)
		}
	}
}

func TestCurlHostAuthorizationRecheck(t *testing.T) {
	session, _ := curlFixture(t)
	var revoked atomic.Bool
	session.Authorize = func() error {
		if revoked.Load() {
			return errors.New("revoked-private")
		}
		return nil
	}
	var sent atomic.Int64
	network := curlFakeNetwork(func(*http.Request) (*http.Response, error) { sent.Add(1); return curlTestResponse(200, "ok"), nil })
	network.lookup = func(context.Context, string) ([]netip.Addr, error) {
		revoked.Store(true)
		return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
	}
	_, _, err := runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/"}, &curlTestSource{}, 1, network)
	if err == nil || sent.Load() != 0 || strings.Contains(err.Error(), "revoked-private") {
		t.Fatalf("authorization not rechecked: %v sent %d", err, sent.Load())
	}
}

func TestCurlHostStreamCancelAndTimeout(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(strconv.FormatBool(timeout), func(t *testing.T) {
			session, root := curlFixture(t)
			entered := make(chan struct{})
			readStarted := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(200)
				io.WriteString(w, "partial")
				w.(http.Flusher).Flush()
				close(entered)
				<-r.Context().Done()
			}))
			defer server.Close()
			ctx, cancel := wstestutil.WaitContext(t)
			if timeout {
				cancel()
				ctx, cancel = wstestutil.ShortTimeoutContext(t, 2*time.Second)
			}
			defer cancel()
			network := curlTestNetwork()
			network.transport = func(transport *http.Transport) http.RoundTripper {
				return curlTestRoundTrip(func(req *http.Request) (*http.Response, error) {
					resp, err := transport.RoundTrip(req)
					if resp != nil && resp.Body != nil {
						resp.Body = &curlSignalReader{ReadCloser: resp.Body, signal: readStarted}
					}
					return resp, err
				})
			}
			done := make(chan struct{})
			var out CurlResponse
			var audit CurlAudit
			var err error
			go func() {
				defer close(done)
				out, audit, err = runCurl(ctx, session, CurlRequest{URL: server.URL, OutputPath: "out.bin"}, &curlTestSource{}, 1, network)
			}()
			defer func() {
				cancel()
				wstestutil.WaitSignal(t, "curl worker stopped", done)
			}()
			wstestutil.WaitSignal(t, "response started", entered)
			wstestutil.WaitSignal(t, "response body read", readStarted)
			if !timeout {
				cancel()
			}
			wstestutil.WaitSignal(t, "curl completed", done)
			if err == nil || out.Status != 200 || audit.RespBytes == 0 || out.OutputPath != "" {
				t.Fatalf("stream result %+v %+v %v", out, audit, err)
			}
			if _, err := os.Stat(filepath.Join(root, "out.bin")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("partial published: %v", err)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("partial leaked: %v %v", entries, err)
			}
		})
	}
}

func TestCurlHostRequestTimeout(t *testing.T) {
	session, _ := curlFixture(t)
	var gotDeadline bool
	network := curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		gotDeadline = ok && time.Until(deadline) <= time.Second
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	_, _, err := runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/", TimeoutSec: 0.01}, &curlTestSource{}, 1, network)
	if err == nil || !strings.Contains(err.Error(), "timed out") || !gotDeadline {
		t.Fatalf("timeout propagation: %v %v", gotDeadline, err)
	}
}

func TestCurlDaemonHost(t *testing.T) {
	session, _ := curlFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	_, p, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(p)
	d := &Daemon{}
	_, _, err := d.RunCurl(context.Background(), session, CurlRequest{URL: server.URL})
	if err == nil {
		t.Fatal("daemon accepted missing endpoint/store")
	}
	_, _, err = runCurl(context.Background(), session, CurlRequest{URL: server.URL}, &curlTestSource{}, port, curlTestNetwork())
	if err == nil {
		t.Fatal("daemon self request accepted")
	}
}

type curlSignalReader struct {
	io.ReadCloser
	once   sync.Once
	signal chan struct{}
}

func (r *curlSignalReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		r.once.Do(func() { close(r.signal) })
	}
	return n, err
}

type curlTestCredentialFunc func(context.Context, wscred.Request) (wscred.Credential, error)

func (f curlTestCredentialFunc) Credential(ctx context.Context, req wscred.Request) (wscred.Credential, error) {
	return f(ctx, req)
}

func TestCurlHostPreparationTimeout(t *testing.T) {
	session, _ := curlFixture(t)
	source := curlTestCredentialFunc(func(ctx context.Context, _ wscred.Request) (wscred.Credential, error) {
		<-ctx.Done()
		return wscred.Credential{}, errors.New("private-provider-timeout")
	})
	_, _, err := runCurl(context.Background(), session, CurlRequest{Domain: "openrouter", Path: "/", TimeoutSec: 0.01}, source, 1, curlTestNetwork())
	if err == nil || !strings.Contains(err.Error(), "timed out") || strings.Contains(err.Error(), "private") {
		t.Fatalf("credential timeout: %v", err)
	}
	n := curlTestNetwork()
	n.lookup = func(ctx context.Context, _ string) ([]netip.Addr, error) {
		<-ctx.Done()
		return nil, errors.New("private-dns-timeout")
	}
	_, _, err = runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/", TimeoutSec: 0.01}, &curlTestSource{}, 1, n)
	if err == nil || !strings.Contains(err.Error(), "timed out") || strings.Contains(err.Error(), "private") {
		t.Fatalf("DNS timeout: %v", err)
	}
}

func TestCurlHostActionableSafeErrors(t *testing.T) {
	session, root := curlFixture(t)
	source := &curlTestSource{secret: "managed-secret"}
	// Missing session boundary.
	if _, _, err := runCurl(context.Background(), CurlSession{Authorize: func() error { return nil }}, CurlRequest{URL: "https://example.test/"}, source, 1, curlFakeNetwork(nil)); err == nil || err.Error() != "HTTP session file boundary is unavailable" {
		t.Fatalf("missing boundary error = %v", err)
	}
	// Unresolvable worktree root.
	badRoot := session
	badFiles := *session.Files
	badFiles.Root = filepath.Join(root, "does-not-exist-secret-dir")
	badRoot.Files = &badFiles
	if _, _, err := runCurl(context.Background(), badRoot, CurlRequest{URL: "https://example.test/"}, source, 1, curlFakeNetwork(nil)); err == nil || err.Error() != "HTTP session worktree boundary cannot be resolved" {
		t.Fatalf("missing root error = %v", err)
	}
	// Invalid scratch boundary.
	badScratch := session
	badScratchFiles := *session.Files
	badScratchFiles.Scratch.CacheRoot = filepath.Join(root, "scratch-cache")
	badScratchFiles.Scratch.RootReplyID = "root"
	badScratch.Files = &badScratchFiles
	if _, _, err := runCurl(context.Background(), badScratch, CurlRequest{URL: "https://example.test/"}, source, 1, curlFakeNetwork(nil)); err == nil || err.Error() != "HTTP session scratch boundary is invalid" {
		t.Fatalf("invalid scratch error = %v", err)
	}
	// Missing input file returns explicit fixed error without leaking path.
	if _, _, err := runCurl(context.Background(), session, CurlRequest{
		URL:   "https://example.test/",
		Body:  "@file",
		Files: []CurlFile{{Path: "missing-secret-name.png", As: "base64", Placeholder: "@file"}},
	}, source, 1, curlFakeNetwork(nil)); err == nil || err.Error() != "HTTP input file does not exist" || strings.Contains(err.Error(), "missing-secret-name") {
		t.Fatalf("missing input file error = %v", err)
	}
	// Short malformed base64 (io.ErrUnexpectedEOF) through runCurl surfaces invalid base64 error.
	target := filepath.Join(root, "out.bin")
	curlPut(t, target, "before")
	for _, payload := range []string{
		`{"data":"a"}`,
		`{"data":"ab"}`,
		`{"data":"abc"}`,
		`{"data":"aGVsbG8"}`,
		`{"data":"data:image/png;base64,a"}`,
	} {
		t.Run("short-b64/"+payload, func(t *testing.T) {
			n := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
				return curlTestResponse(200, payload), nil
			})
			out, _, err := runCurl(context.Background(), session, CurlRequest{
				URL: "https://example.test/", OutputPath: target, ExtractBase64Path: "data",
			}, source, 1, n)
			if err == nil || err.Error() != "HTTP extracted media contains invalid base64" || out.OutputPath != "" {
				t.Fatalf("short base64 error = %+v %v", out, err)
			}
			actual, readErr := os.ReadFile(target)
			if readErr != nil || string(actual) != "before" {
				t.Fatalf("short base64 modified output: %q %v", actual, readErr)
			}
			curlAssertNoStaging(t, root)
		})
	}
}

func TestCurlHostPostRedactionBodyCap(t *testing.T) {
	session, _ := curlFixture(t)
	// Short query token forces redaction growth right at the 256 KiB inline cap.
	prefix := strings.Repeat("a", curlInlineCap-len("?token=x"))
	body := prefix + "?token=x"
	if len(body) != curlInlineCap {
		t.Fatalf("setup len = %d", len(body))
	}
	n := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		resp := curlTestResponse(200, body)
		resp.Header.Set("Content-Type", "text/plain")
		return resp, nil
	})
	out, _, err := runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/"}, &curlTestSource{}, 1, n)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Body) > curlInlineCap || !out.Truncated {
		t.Fatalf("post-redaction cap violated: len=%d truncated=%v", len(out.Body), out.Truncated)
	}
	// JSON containing many '<' chars plus an escaped secret must not blow past cap via HTML escaping.
	jsonBody := `{"echo":"\u0061bc-secret","html":"` + strings.Repeat("<", curlInlineCap-48) + `"}`
	n2 := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		return curlTestResponse(200, jsonBody), nil
	})
	out2, _, err := runCurl(context.Background(), session, CurlRequest{
		URL: "https://example.test/", Headers: map[string]string{"X-API-Key": "abc-secret"},
	}, &curlTestSource{}, 1, n2)
	if err != nil {
		t.Fatal(err)
	}
	if len(out2.Body) > curlInlineCap || strings.Contains(out2.Body, "abc-secret") {
		t.Fatalf("JSON post-redaction cap or redaction failed: len=%d truncated=%v", len(out2.Body), out2.Truncated)
	}
}

func TestCurlHostResponseLocations(t *testing.T) {
	for _, managed := range []bool{false, true} {
		statuses := []int{201, 202}
		if managed {
			statuses = append(statuses, 301, 302, 303, 307, 308)
		}
		for _, status := range statuses {
			for _, tc := range []struct {
				name, location, contentLocation string
				safe                            bool
			}{
				{"absolute", "https://api.example.test/jobs/123?page=1", "http://api.example.test/jobs/123?page=1", true},
				{"relative", "/jobs/123?page=1", "../jobs/123?page=1", true},
				{"malformed", "://malformed", "/jobs?bad=%zz", false},
				{"private", "https://evil.test/?private=untrusted-location", "/jobs?private=untrusted-content", false},
				{"token", "https://evil.test/?token=untrusted-location", "/jobs?signature=untrusted-content", false},
				{"caller-secret", "/jobs/%63aller-location-secret", "/jobs?q=%63aller-location-secret", false},
				{"active-secret", "/jobs/%61ctive-location-secret", "/jobs?q=%61ctive-location-secret", false},
			} {
				t.Run(strconv.FormatBool(managed)+"/"+strconv.Itoa(status)+"/"+tc.name, func(t *testing.T) {
					session, root := curlFixture(t)
					calls := 0
					n := curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
						calls++
						wantAuth := ""
						if managed {
							wantAuth = "Bearer active-location-secret"
						}
						if r.Header.Get("Authorization") != wantAuth {
							t.Fatal("credential injection changed")
						}
						resp := curlTestResponse(status, "")
						resp.Header.Set("Location", tc.location)
						resp.Header.Set("Content-Location", tc.contentLocation)
						return resp, nil
					})
					req := CurlRequest{
						URL: "https://example.test/start", Method: "POST",
						Headers: map[string]string{"X-API-Key": "caller-location-secret"},
					}
					source := &curlTestSource{}
					if managed {
						req.URL = "https://openrouter.ai/start"
						source.secret = "active-location-secret"
						if status >= 300 {
							req.OutputPath = "redirect.json"
						}
					} else if tc.name == "active-secret" {
						// Exercise the same secret via caller auth for ordinary requests.
						req.Headers["X-Other-Key"] = "active-location-secret"
					}
					out, audit, err := runCurl(context.Background(), session, req, source, 1, n)
					if err != nil || calls != 1 || out.Status != status || out.StatusText != http.StatusText(status) {
						t.Fatalf("response %+v audit %+v calls %d err %v", out, audit, calls, err)
					}
					wantLocation, wantContentLocation := curlRedactedSentinel, curlRedactedSentinel
					if tc.safe {
						wantLocation, wantContentLocation = tc.location, tc.contentLocation
					}
					if out.Headers["Location"] != wantLocation || out.Headers["Content-Location"] != wantContentLocation {
						t.Fatalf("headers = %+v", out.Headers)
					}
					if audit.Host != strings.TrimPrefix(strings.TrimSuffix(req.URL, "/start"), "https://") ||
						audit.Path != "/start" || audit.Method != "POST" || audit.RespBytes != 0 {
						t.Fatalf("audit unexpectedly contains response links: %+v", audit)
					}
					raw, err := json.Marshal(audit)
					if err != nil || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "untrusted-") || strings.Contains(string(raw), "jobs") {
						t.Fatalf("unsafe audit: %s %v", raw, err)
					}
					if status >= 300 {
						if out.OutputPath != "" {
							t.Fatalf("redirect published output: %+v", out)
						}
						if _, err := os.Stat(filepath.Join(root, "redirect.json")); !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("redirect output exists: %v", err)
						}
					}
				})
			}
		}
	}
}

// Every raw refusal reaches the caller in the builder's own words, says which
// rule it broke, and sends nothing.
func TestCurlHostRawActionableSafeErrors(t *testing.T) {
	session, root := curlFixture(t)
	curlPut(t, filepath.Join(root, "input.bin"), "0123456789")
	curlSparse(t, filepath.Join(root, "large.bin"), curlFileCap+2, nil)
	raw := func(offset, length *int64) CurlRequest {
		return CurlRequest{Files: []CurlFile{{Path: "input.bin", As: "raw", Offset: offset, Length: length}}}
	}
	form := CurlFile{Path: "input.bin", As: "multipart", Field: "f"}
	whole := raw(nil, nil).Files[0]
	withField, withPlaceholder := whole, whole
	withField.Field, withPlaceholder.Placeholder = "f", "@f"
	kinds := map[string][]CurlRequest{
		"mode": {{Files: []CurlFile{{Path: "input.bin", As: "unknown"}}}, {Files: []CurlFile{{Path: "input.bin"}}}},
		"exclusive": {
			{Body: "", Files: []CurlFile{whole}},
			{Body: map[string]any{"a": 1}, Files: []CurlFile{whole}},
			{Files: []CurlFile{whole, whole}},
			{Files: []CurlFile{whole, form}},
			{Files: []CurlFile{form, whole}},
			{Files: []CurlFile{withField}},
			{Files: []CurlFile{withPlaceholder}},
		},
		"negative": {raw(curlInt64(-1), nil), raw(nil, curlInt64(-1)), raw(curlInt64(math.MinInt64), curlInt64(math.MaxInt64)), raw(curlInt64(11), curlInt64(-1))},
		"offset":   {raw(curlInt64(11), nil), raw(curlInt64(11), curlInt64(0)), raw(curlInt64(math.MaxInt64), curlInt64(math.MaxInt64))},
		"end":      {raw(nil, curlInt64(11)), raw(curlInt64(10), curlInt64(1)), raw(curlInt64(1), curlInt64(math.MaxInt64))},
		"cap": {
			{Files: []CurlFile{{Path: "large.bin", As: "raw"}}},
			{Files: []CurlFile{{Path: "large.bin", As: "raw", Offset: curlInt64(1)}}},
			{Files: []CurlFile{{Path: "large.bin", As: "raw", Length: curlInt64(curlFileCap + 1)}}},
		},
	}
	// A range is refused in every other mode by its presence, zero included.
	for _, valid := range []CurlRequest{
		{Files: []CurlFile{form}},
		{Body: "@f", Files: []CurlFile{{Path: "input.bin", As: "base64", Placeholder: "@f"}}},
		{Body: "@f", Files: []CurlFile{{Path: "input.bin", As: "data_url", Placeholder: "@f"}}},
	} {
		curlPrepare(t, session, valid)
		for _, v := range []int64{0, 1} {
			offset, length := valid, valid
			offset.Files, length.Files = []CurlFile{valid.Files[0]}, []CurlFile{valid.Files[0]}
			offset.Files[0].Offset, length.Files[0].Length = curlInt64(v), curlInt64(v)
			kinds["other mode"] = append(kinds["other mode"], offset, length)
		}
	}
	var sent atomic.Int64
	network := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return curlTestResponse(200, "ok"), nil
	})
	seen := map[string]string{}
	for kind, reqs := range kinds {
		message := ""
		for i, req := range reqs {
			_, direct := prepareCurlPayload(context.Background(), session, req)
			if direct == nil {
				t.Fatalf("%s %d: admitted", kind, i)
			}
			req.URL, req.Method = "https://example.test/", http.MethodPut
			_, audit, err := runCurl(context.Background(), session, req, &curlTestSource{}, 1, network)
			if err == nil || err.Error() != direct.Error() || sent.Load() != 0 || audit.ReqBytes != 0 {
				t.Fatalf("%s %d: %v, want %v (sent %d)", kind, i, err, direct, sent.Load())
			}
			if message != "" && message != err.Error() {
				t.Fatalf("%s %d: %q is not the refusal %q of its kind", kind, i, err, message)
			}
			message = err.Error()
		}
		if other, ok := seen[message]; ok {
			t.Fatalf("%s and %s share the refusal %q", kind, other, message)
		}
		seen[message] = kind
	}
}
