package wsdashboard

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
)

// httpAuthAPIServer is a local API on 127.0.0.1 recording what it received.
type httpAuthAPIServer struct {
	*httpAuthTokenServer
	api    atomic.Int64 // /api/, /q/, /cc/ requests
	second atomic.Int64 // followed redirect hops

	mu       sync.Mutex
	auth     string
	apiKey   string
	queryKey string
	page     string
}

func newHTTPAuthAPIServer(t *testing.T) *httpAuthAPIServer {
	t.Helper()
	s := &httpAuthAPIServer{httpAuthTokenServer: &httpAuthTokenServer{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		httpAuthWriteToken(w, httpAuthRandomToken(), "", 600)
	})
	record := func(w http.ResponseWriter, r *http.Request) {
		s.api.Add(1)
		s.mu.Lock()
		s.auth, s.apiKey = r.Header.Get("Authorization"), r.Header.Get("X-Api-Key")
		s.queryKey, s.page = r.URL.Query().Get("api_key"), r.URL.Query().Get("page")
		s.mu.Unlock()
		// Echo the credential back, as a misbehaving upstream might.
		w.Header().Set("X-Echo", r.Header.Get("Authorization")+r.Header.Get("X-Api-Key"))
		_, _ = io.WriteString(w, "ok")
	}
	mux.HandleFunc("/api/echo", record)
	mux.HandleFunc("/q/echo", record)
	mux.HandleFunc("/cc/echo", record)
	mux.HandleFunc("/api/redirect/", func(w http.ResponseWriter, r *http.Request) {
		s.api.Add(1)
		code, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/redirect/"))
		w.Header().Set("Location", "/api/second?h="+url.QueryEscape(r.Header.Get("Authorization")))
		w.WriteHeader(code)
	})
	mux.HandleFunc("/api/second", func(w http.ResponseWriter, r *http.Request) {
		s.second.Add(1)
		_, _ = io.WriteString(w, "followed")
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *httpAuthAPIServer) seen() (auth, apiKey, queryKey, page string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auth, s.apiKey, s.queryKey, s.page
}

type httpAuthConsumerFixture struct {
	srv          *httpAuthAPIServer
	store        *httpAuthTestStore
	a            *HTTPAuth
	value, other string
}

func newHTTPAuthConsumerFixture(t *testing.T) *httpAuthConsumerFixture {
	t.Helper()
	f := &httpAuthConsumerFixture{srv: newHTTPAuthAPIServer(t), store: newHTTPAuthTestStore(), value: httpAuthSecret(t, ""), other: httpAuthSecret(t, "")}
	srv := f.srv
	f.store.put(wshttpauth.Slot{ID: "slt_api", Name: "api", TargetURL: srv.url("/api/"), AllowHTTPPlaintext: true,
		Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Bearer}, wshttpauth.Material{Value: wscred.NewSecret(f.value)})
	f.store.put(wshttpauth.Slot{ID: "slt_api2", Name: "api-alt", TargetURL: srv.url("/api/"), AllowHTTPPlaintext: true,
		Visibility: wshttpauth.ExplicitGrant, Method: wshttpauth.Header, Field: "X-Api-Key"}, wshttpauth.Material{Value: wscred.NewSecret(f.other)})
	f.store.put(wshttpauth.Slot{ID: "slt_q", Name: "query", TargetURL: srv.url("/q/"), AllowHTTPPlaintext: true,
		Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Query, Field: "api_key"}, wshttpauth.Material{Value: wscred.NewSecret(f.value)})
	f.store.put(wshttpauth.Slot{ID: "slt_cc", Name: "machine", TargetURL: srv.url("/cc/"), AllowHTTPPlaintext: true,
		Visibility: wshttpauth.DefaultShared, Method: wshttpauth.ClientCredentials, TokenEndpoint: srv.url("/token"), ClientID: "c"},
		wshttpauth.Material{ClientSecret: wscred.NewSecret(f.other)})
	f.store.put(wshttpauth.Slot{ID: "slt_jira", Name: "jira", Alias: "jira", TargetURL: "https://jira.example.com/rest",
		Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Bearer}, wshttpauth.Material{Value: wscred.NewSecret(f.other)})
	f.a = newHTTPAuth(f.store, nil, 1, curlTestNetwork(), nil)
	return f
}

func (f *httpAuthConsumerFixture) request(t *testing.T, method, path string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.url(path), nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func (f *httpAuthConsumerFixture) noSecret(t *testing.T, err error) {
	t.Helper()
	httpAuthNoSecret(t, err, f.value, f.other, url.QueryEscape(f.value))
}

func TestHTTPAuthConsumerRoundTripper(t *testing.T) {
	f := newHTTPAuthConsumerFixture(t)
	client := &http.Client{Transport: f.a.RoundTripper("api")}
	req := f.request(t, http.MethodGet, "/api/echo")
	req.Header.Set("X-Trace", "1")
	resp, err := client.Do(req)
	f.noSecret(t, err)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	auth, _, _, _ := f.srv.seen()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" || auth != "Bearer "+f.value {
		t.Fatal("bearer credential not injected")
	}
	if resp.Request != req || req.Header.Get("Authorization") != "" || len(req.Header) != 1 {
		t.Fatal("the caller's request was exposed or mutated")
	}
	if echo := resp.Header.Get("X-Echo"); strings.Contains(echo, f.value) || !strings.Contains(echo, "[REDACTED]") {
		t.Fatal("echoed credential not masked in response headers")
	}

	// Trusted consumers may use explicit-grant slots without a session grant.
	resp, err = (&http.Client{Transport: f.a.RoundTripper("slt_api2")}).Do(f.request(t, http.MethodGet, "/api/echo"))
	f.noSecret(t, err)
	if err != nil {
		t.Fatalf("explicit slot: %v", err)
	}
	resp.Body.Close()
	if _, apiKey, _, _ := f.srv.seen(); apiKey != f.other {
		t.Fatal("header credential not injected")
	}

	// Query injection leaves the caller's URL untouched.
	req = f.request(t, http.MethodGet, "/q/echo?page=2")
	resp, err = (&http.Client{Transport: f.a.RoundTripper("")}).Do(req)
	f.noSecret(t, err)
	if err != nil {
		t.Fatalf("query slot: %v", err)
	}
	resp.Body.Close()
	if _, _, key, page := f.srv.seen(); key != f.value || page != "2" || req.URL.RawQuery != "page=2" {
		t.Fatal("query credential not injected on a private copy")
	}

	// Two slots govern /api/: the blank selector is ambiguous.
	before := f.srv.api.Load()
	_, err = (&http.Client{Transport: f.a.RoundTripper("")}).Do(f.request(t, http.MethodGet, "/api/echo"))
	if err == nil || !strings.Contains(err.Error(), "several HTTP auth slots") || f.srv.api.Load() != before {
		t.Fatalf("ambiguous slots: %v", err)
	}

	// Resolve returns metadata only.
	slot, err := f.a.Resolve(httpAuthURL(t, f.srv.url("/api/echo")), "api")
	if err != nil || slot.ID != "slt_api" || slot.Method != wshttpauth.Bearer {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := f.a.Resolve(httpAuthURL(t, f.srv.url("/api/echo")), ""); err == nil || !strings.Contains(err.Error(), "several") {
		t.Fatalf("ambiguous resolve: %v", err)
	}
	if _, err := f.a.Resolve(httpAuthURL(t, f.srv.url("/other")), ""); !errors.Is(err, ErrHTTPAuthNoSlot) {
		t.Fatalf("unmatched resolve: %v", err)
	}
}

func TestHTTPAuthConsumerRedirects(t *testing.T) {
	f := newHTTPAuthConsumerFixture(t)
	for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		path := "/api/redirect/" + strconv.Itoa(code)
		// A default client would follow: the transport refuses the hop.
		_, err := (&http.Client{Transport: f.a.RoundTripper("api")}).Do(f.request(t, http.MethodGet, path))
		f.noSecret(t, err)
		if !errors.Is(err, ErrHTTPAuthRedirect) {
			t.Fatalf("%d with a following client: %v", code, err)
		}
		// Client returns the 3xx with the echoed credential masked.
		resp, err := f.a.Client("api").Do(f.request(t, http.MethodGet, path))
		f.noSecret(t, err)
		if err != nil {
			t.Fatalf("%d with Client: %v", code, err)
		}
		resp.Body.Close()
		if loc := resp.Header.Get("Location"); resp.StatusCode != code || loc == "" || strings.Contains(loc, f.value) {
			t.Fatalf("%d: status %d or Location not masked", code, resp.StatusCode)
		}
	}
	if f.srv.second.Load() != 0 {
		t.Fatal("a redirect hop was sent")
	}
	req := f.request(t, http.MethodGet, "/api/echo")
	req.Response = &http.Response{StatusCode: http.StatusFound}
	if _, err := f.a.RoundTripper("api").RoundTrip(req); !errors.Is(err, ErrHTTPAuthRedirect) {
		t.Fatalf("redirect hop: %v", err)
	}
}

func TestHTTPAuthConsumerRefusals(t *testing.T) {
	f := newHTTPAuthConsumerFixture(t)
	refused := func(slot string, req *http.Request, want error, contains string) {
		t.Helper()
		before, tokens := f.srv.api.Load(), f.srv.hits.Load()
		_, err := f.a.RoundTripper(slot).RoundTrip(req)
		f.noSecret(t, err)
		if err == nil || (want != nil && !errors.Is(err, want)) || (contains != "" && !strings.Contains(err.Error(), contains)) {
			t.Fatalf("%s: %v", req.URL.Path, err)
		}
		if f.srv.api.Load() != before || f.srv.hits.Load() != tokens {
			t.Fatal("a refused request reached the server or the token endpoint")
		}
	}

	req := f.request(t, http.MethodGet, "/api/echo")
	req.Host = "evil.example"
	refused("api", req, errHTTPAuthRequest, "")
	req = f.request(t, http.MethodGet, "/api/echo")
	req.Header["x-a"], req.Header["X-A"] = []string{"1"}, []string{"2"}
	refused("api", req, errHTTPAuthRequest, "")
	for _, name := range []string{"Proxy-Authorization", "Host", "Transfer-Encoding"} {
		req = f.request(t, http.MethodGet, "/api/echo")
		req.Header[name] = []string{"x"}
		refused("api", req, errHTTPAuthRequest, "")
	}
	req = f.request(t, http.MethodGet, "/api/echo")
	req.URL.User = url.UserPassword("u", "p")
	refused("api", req, errHTTPAuthRequest, "")

	// Outside every slot, unsafe managed paths, and aliases.
	refused("", f.request(t, http.MethodGet, "/other"), ErrHTTPAuthNoSlot, "")
	refused("api", f.request(t, http.MethodGet, "/api/%252e%252e/admin"), errHTTPAuthUnsafePath, "")
	alias, _ := http.NewRequest(http.MethodGet, "https://jira/rest/x", nil)
	refused("", alias, errHTTPAuthRequest, "")

	// A caller credential at the injection point is refused before any
	// stored secret or token endpoint is touched.
	req = f.request(t, http.MethodGet, "/api/echo")
	req.Header["authorization"] = []string{"x"}
	refused("api", req, nil, "forbidden")
	req = f.request(t, http.MethodGet, "/cc/echo")
	req.Header["AUTHORIZATION"] = []string{"x"}
	refused("machine", req, nil, "forbidden")
	refused("query", f.request(t, http.MethodGet, "/q/echo?API_KEY=x"), nil, "forbidden")

	// Pending deletion, and the daemon's own port.
	f.store.setDeleting("slt_api")
	refused("api", f.request(t, http.MethodGet, "/api/echo"), errHTTPAuthChanged, "")
	f.store.setDeleting("")
	self := newHTTPAuth(f.store, nil, f.srv.port(t), curlTestNetwork(), nil)
	before := f.srv.api.Load()
	if _, err := self.RoundTripper("api").RoundTrip(f.request(t, http.MethodGet, "/api/echo")); err == nil || f.srv.api.Load() != before {
		t.Fatalf("daemon port: %v", err)
	}

	// Transport errors that quote the credential are withheld; others kept.
	store := newHTTPAuthTestStore()
	store.put(wshttpauth.Slot{ID: "slt_fake", Name: "fake", TargetURL: "https://fake.example/", Visibility: wshttpauth.DefaultShared,
		Method: wshttpauth.Bearer}, wshttpauth.Material{Value: wscred.NewSecret(f.value)})
	for quote, want := range map[bool]string{true: errHTTPAuthWithheld.Error(), false: "upstream reset"} {
		fake := curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
			if quote {
				return nil, errors.New("upstream reset after " + r.Header.Get("Authorization"))
			}
			return nil, errors.New("upstream reset")
		})
		req, _ := http.NewRequest(http.MethodGet, "https://fake.example/x", nil)
		_, err := newHTTPAuth(store, nil, 1, fake, nil).RoundTripper("").RoundTrip(req)
		f.noSecret(t, err)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("transport error (quoted %v): %v", quote, err)
		}
	}
}
