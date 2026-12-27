package wsdashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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

// httpAuthTokenServer is a local token endpoint on 127.0.0.1. /token runs
// the current handler; /elsewhere counts followed redirects.
type httpAuthTokenServer struct {
	srv       *httptest.Server
	hits      atomic.Int64
	elsewhere atomic.Int64
	bad       atomic.Bool // the handler judged a request malformed

	mu     sync.Mutex
	handle func(n int64, w http.ResponseWriter, r *http.Request)
}

func newHTTPAuthTokenServer(t *testing.T) *httpAuthTokenServer {
	t.Helper()
	s := &httpAuthTokenServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		n := s.hits.Add(1)
		s.mu.Lock()
		h := s.handle
		s.mu.Unlock()
		if h == nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		h(n, w, r)
	})
	mux.HandleFunc("/elsewhere", func(w http.ResponseWriter, r *http.Request) {
		s.elsewhere.Add(1)
		httpAuthWriteToken(w, httpAuthRandomToken(), "", 600)
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *httpAuthTokenServer) set(h func(n int64, w http.ResponseWriter, r *http.Request)) {
	s.mu.Lock()
	s.handle = h
	s.mu.Unlock()
}

func (s *httpAuthTokenServer) url(path string) string { return s.srv.URL + path }

func (s *httpAuthTokenServer) port(t *testing.T) int {
	t.Helper()
	u, _ := url.Parse(s.srv.URL)
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// httpAuthRandomToken issues a runtime-generated token from a server
// handler (no *testing.T there).
func httpAuthRandomToken() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "tok" + hex.EncodeToString(b[:])
}

// httpAuthWriteToken writes an OAuth token response; expires < 0 omits
// expires_in.
func httpAuthWriteToken(w http.ResponseWriter, access, refresh string, expires int) {
	body := map[string]any{"access_token": access, "token_type": "Bearer"}
	if refresh != "" {
		body["refresh_token"] = refresh
	}
	if expires >= 0 {
		body["expires_in"] = expires
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

// httpAuthNoSecret fails when err's text carries any secret, without
// printing either.
func httpAuthNoSecret(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		return
	}
	for _, s := range secrets {
		if s != "" && strings.Contains(err.Error(), s) {
			t.Fatal("an error carries secret material")
		}
	}
}

// httpAuthIssued records tokens a handler issued.
type httpAuthIssued struct {
	mu     sync.Mutex
	tokens []string
}

func (i *httpAuthIssued) issue() string {
	tok := httpAuthRandomToken()
	i.mu.Lock()
	i.tokens = append(i.tokens, tok)
	i.mu.Unlock()
	return tok
}

func (i *httpAuthIssued) last() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	if len(i.tokens) == 0 {
		return ""
	}
	return i.tokens[len(i.tokens)-1]
}

func (i *httpAuthIssued) all() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return append([]string(nil), i.tokens...)
}

// httpAuthMachineSlot stores a client-credentials slot for srv.
func httpAuthMachineSlot(store *httpAuthTestStore, srv *httpAuthTokenServer, clientSecret string) wshttpauth.Slot {
	return store.put(wshttpauth.Slot{ID: "slt_cc", Name: "machine", TargetURL: srv.url("/api/"), AllowHTTPPlaintext: true,
		Visibility: wshttpauth.DefaultShared, Method: wshttpauth.ClientCredentials, TokenEndpoint: srv.url("/token"),
		ClientID: "svc id", Scopes: []string{"read", "write"}}, wshttpauth.Material{ClientSecret: wscred.NewSecret(clientSecret)})
}

func httpAuthPinned(t *testing.T, a *HTTPAuth, raw string, session CurlSession) *httpAuthTarget {
	t.Helper()
	_, target, err := a.resolveSession(httpAuthURL(t, raw), "", session)
	if err != nil || target == nil {
		t.Fatalf("resolve %s: %v", raw, err)
	}
	return target
}

// httpAuthConcurrent reads every target's credential at once; done closes
// when all have returned.
func httpAuthConcurrent(targets []*httpAuthTarget) ([]string, []error, <-chan struct{}) {
	values, errs := make([]string, len(targets)), make([]error, len(targets))
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cred, err := target.Credential(context.Background())
			values[i], errs[i] = cred.value, err
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	return values, errs, done
}

func TestHTTPAuthClientCredentialsCacheAndSingleFlight(t *testing.T) {
	srv := newHTTPAuthTokenServer(t)
	clock := newHTTPAuthClock()
	store := newHTTPAuthTestStore()
	clientSecret := httpAuthSecret(t, "+&:")
	slot := httpAuthMachineSlot(store, srv, clientSecret)
	a := newHTTPAuth(store, nil, 1, curlTestNetwork(), clock.now)
	session := httpAuthSession(&httpAuthGrants{}, nil)

	issued := &httpAuthIssued{}
	var expires atomic.Int64
	expires.Store(600)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	srv.set(func(n int64, w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		id, _ := url.QueryUnescape(user)
		secret, _ := url.QueryUnescape(pass)
		if r.Method != http.MethodPost || !ok || id != "svc id" || secret != clientSecret ||
			r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" ||
			r.PostFormValue("grant_type") != "client_credentials" || r.PostFormValue("scope") != "read write" {
			srv.bad.Store(true)
		}
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		httpAuthWriteToken(w, issued.issue(), "", int(expires.Load()))
	})

	// Concurrent first use fetches once.
	targets := make([]*httpAuthTarget, 8)
	for i := range targets {
		targets[i] = httpAuthPinned(t, a, srv.url("/api/x"), session)
	}
	values, errs, fetched := httpAuthConcurrent(targets)
	wstestutil.WaitSignal(t, "token request reached the server", entered)
	close(release)
	wstestutil.WaitSignal(t, "concurrent fetch finished", fetched)
	for i := range targets {
		if errs[i] != nil || values[i] != "Bearer "+issued.last() {
			httpAuthNoSecret(t, errs[i], clientSecret)
			t.Fatalf("target %d: %v", i, errs[i])
		}
	}
	if srv.hits.Load() != 1 || srv.bad.Load() {
		t.Fatalf("token requests %d, malformed %v; want one well-formed fetch", srv.hits.Load(), srv.bad.Load())
	}

	// The cache serves until the skew before expiry (600s - 60s).
	cred := func() string {
		t.Helper()
		c, err := httpAuthPinned(t, a, srv.url("/api/x"), session).Credential(context.Background())
		if err != nil {
			httpAuthNoSecret(t, err, clientSecret)
			t.Fatalf("credential: %v", err)
		}
		return c.value
	}
	clock.advance(539 * time.Second)
	if cred() != "Bearer "+issued.all()[0] || srv.hits.Load() != 1 {
		t.Fatal("cached machine token not reused before its refresh time")
	}
	clock.advance(2 * time.Second)
	if cred() != "Bearer "+issued.last() || srv.hits.Load() != 2 || len(issued.all()) != 2 {
		t.Fatal("machine token not refetched near expiry")
	}

	// Without expires_in a machine token lives five minutes (refresh at 4m).
	expires.Store(-1)
	clock.advance(541 * time.Second)
	cred()
	if srv.hits.Load() != 3 {
		t.Fatalf("token requests %d, want 3", srv.hits.Load())
	}
	clock.advance(239 * time.Second)
	cred()
	if srv.hits.Load() != 3 {
		t.Fatal("default-life token refetched early")
	}
	clock.advance(2 * time.Second)
	cred()
	if srv.hits.Load() != 4 {
		t.Fatal("default-life token not refetched")
	}

	// An edit (new generation) misses the cache; the old pin is refused.
	old := httpAuthPinned(t, a, srv.url("/api/x"), session)
	store.put(slot, wshttpauth.Material{ClientSecret: wscred.NewSecret(clientSecret)})
	if _, err := old.Credential(context.Background()); !errors.Is(err, errHTTPAuthChanged) {
		t.Fatalf("old pin: %v", err)
	}
	cred()
	if srv.hits.Load() != 5 || srv.bad.Load() {
		t.Fatal("new generation did not fetch its own token")
	}
}

func TestHTTPAuthTokenCacheAndFlightBounds(t *testing.T) {
	var c httpAuthTokens
	at := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	for i := 0; i < httpAuthMaxTokenEntries+40; i++ {
		c.store(fmt.Sprintf("slt_%d", i), 1, wscred.NewSecret("x"), at.Add(time.Hour))
	}
	if len(c.cache) != httpAuthMaxTokenEntries {
		t.Fatalf("cache holds %d entries, want the %d bound", len(c.cache), httpAuthMaxTokenEntries)
	}
	if _, ok := c.cached("slt_none", 1, at); ok {
		t.Fatal("missing entry served")
	}
	c.store("slt_g", 2, wscred.NewSecret("x"), at.Add(time.Hour))
	if _, ok := c.cached("slt_g", 1, at); ok {
		t.Fatal("token served for another generation")
	}
	if _, ok := c.cached("slt_g", 2, at.Add(time.Hour)); ok {
		t.Fatal("token served at its refresh time")
	}

	// A waiter outlives a leader whose own context ended the exchange.
	key := httpAuthFlightKey{id: "slt_f", gen: 1}
	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	entered := make(chan struct{})
	leaderDone := make(chan struct{})
	var leaderErr error
	go func() {
		_, _, leaderErr = c.do(leaderCtx, key, func(ctx context.Context) (wscred.Secret, uint64, error) {
			close(entered)
			<-ctx.Done()
			return wscred.Secret{}, 0, ctx.Err()
		})
		close(leaderDone)
	}()
	wstestutil.WaitSignal(t, "leader started its exchange", entered)
	waiterDone := make(chan struct{})
	var got wscred.Secret
	var gen uint64
	var waitErr error
	go func() {
		got, gen, waitErr = c.do(context.Background(), key, func(context.Context) (wscred.Secret, uint64, error) {
			return wscred.NewSecret("ok"), 1, nil
		})
		close(waiterDone)
	}()
	cancelLeader()
	wstestutil.WaitSignal(t, "leader returned", leaderDone)
	if leaderErr == nil {
		t.Fatal("canceled leader succeeded")
	}
	wstestutil.WaitSignal(t, "waiter returned", waiterDone)
	if waitErr != nil || got.Reveal() != "ok" || gen != 1 {
		t.Fatalf("waiter after leader cancel: %v", waitErr)
	}
}

func TestHTTPAuthTokenExchangeGuards(t *testing.T) {
	srv := newHTTPAuthTokenServer(t)
	clientSecret := httpAuthSecret(t, "")
	issued := &httpAuthIssued{}
	setup := func(selfPort int, network curlNetwork) (*HTTPAuth, *httpAuthTestStore, wshttpauth.Slot) {
		store := newHTTPAuthTestStore()
		slot := httpAuthMachineSlot(store, srv, clientSecret)
		return newHTTPAuth(store, nil, selfPort, network, nil), store, slot
	}
	session := httpAuthSession(&httpAuthGrants{}, nil)
	fails := func(a *HTTPAuth, contains string) {
		t.Helper()
		_, err := httpAuthPinned(t, a, srv.url("/api/x"), session).Credential(context.Background())
		httpAuthNoSecret(t, err, append(issued.all(), clientSecret)...)
		if err == nil || !strings.Contains(err.Error(), contains) {
			t.Fatalf("got %v, want an error containing %q", err, contains)
		}
	}

	// Redirects from the token endpoint are never followed (incl. 307/308).
	for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		srv.set(func(n int64, w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/elsewhere", code)
		})
		a, _, _ := setup(1, curlTestNetwork())
		fails(a, "refused with HTTP "+strconv.Itoa(code))
	}
	if srv.elsewhere.Load() != 0 {
		t.Fatal("token request followed a redirect")
	}

	// Refusals and malformed bodies yield fixed text, even when they echo
	// the client secret.
	for body, want := range map[string]string{
		"":                       "refused with HTTP 401",
		"not json":               "not a JSON token",
		`{"access_token":"x y"}`: "no usable token",
		`{"access_token":"abc","token_type":"mac"}`:  "not a bearer token",
		`{"access_token":"abc","expires_in":"soon"}`: "invalid expires_in",
		strings.Repeat("a", httpAuthMaxTokenBody+1):  "too large",
	} {
		srv.set(func(n int64, w http.ResponseWriter, r *http.Request) {
			if body == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte("bad client " + clientSecret))
				return
			}
			_, _ = w.Write([]byte(body))
		})
		a, _, _ := setup(1, curlTestNetwork())
		fails(a, want)
	}

	// Plaintext token endpoints need the slot's opt-in.
	{
		store := newHTTPAuthTestStore()
		store.put(wshttpauth.Slot{ID: "slt_tls", Name: "tls", TargetURL: "https://api.example.org/", Visibility: wshttpauth.DefaultShared,
			Method: wshttpauth.ClientCredentials, TokenEndpoint: srv.url("/token"), ClientID: "c"}, wshttpauth.Material{ClientSecret: wscred.NewSecret(clientSecret)})
		before := srv.hits.Load()
		_, err := httpAuthPinned(t, newHTTPAuth(store, nil, 1, curlTestNetwork(), nil), "https://api.example.org/x", session).Credential(context.Background())
		if err == nil || !strings.Contains(err.Error(), "invalid token endpoint") || srv.hits.Load() != before {
			t.Fatalf("plaintext endpoint without opt-in: %v", err)
		}
	}

	// The daemon's own port is refused before any send, also when a
	// substituted transport would never dial.
	srv.set(func(n int64, w http.ResponseWriter, r *http.Request) { httpAuthWriteToken(w, issued.issue(), "", 600) })
	before := srv.hits.Load()
	a, _, _ := setup(srv.port(t), curlTestNetwork())
	fails(a, "destination validation")
	if srv.hits.Load() != before {
		t.Fatal("token request reached the daemon port")
	}
	var fakeCalls atomic.Int64
	fake := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		fakeCalls.Add(1)
		return curlTestResponse(http.StatusOK, `{"access_token":"abc"}`), nil
	})
	for _, endpoint := range []string{"http://127.0.0.1:4555/token", "http://localhost:4555/token"} {
		store := newHTTPAuthTestStore()
		store.put(wshttpauth.Slot{ID: "slt_self", Name: "self", TargetURL: "http://127.0.0.1:4556/", AllowHTTPPlaintext: true, Visibility: wshttpauth.DefaultShared,
			Method: wshttpauth.ClientCredentials, TokenEndpoint: endpoint, ClientID: "c"}, wshttpauth.Material{ClientSecret: wscred.NewSecret(clientSecret)})
		_, err := httpAuthPinned(t, newHTTPAuth(store, nil, 4555, fake, nil), "http://127.0.0.1:4556/x", session).Credential(context.Background())
		if err == nil || !strings.Contains(err.Error(), "destination validation") {
			t.Fatalf("%s: %v", endpoint, err)
		}
	}
	if fakeCalls.Load() != 0 {
		t.Fatal("substituted transport reached the daemon port")
	}

	// A slot edit during the exchange discards its token.
	a, store, slot := setup(1, curlTestNetwork())
	srv.set(func(n int64, w http.ResponseWriter, r *http.Request) {
		store.put(slot, wshttpauth.Material{ClientSecret: wscred.NewSecret(clientSecret)})
		httpAuthWriteToken(w, issued.issue(), "", 600)
	})
	_, err := httpAuthPinned(t, a, srv.url("/api/x"), session).Credential(context.Background())
	httpAuthNoSecret(t, err, append(issued.all(), clientSecret)...)
	if !errors.Is(err, errHTTPAuthChanged) {
		t.Fatalf("edit during exchange: %v", err)
	}

	// A session revoked during the exchange discards it too, uncached.
	var live atomic.Bool
	live.Store(true)
	a, _, _ = setup(1, curlTestNetwork())
	srv.set(func(n int64, w http.ResponseWriter, r *http.Request) {
		live.Store(false)
		httpAuthWriteToken(w, issued.issue(), "", 600)
	})
	revocable := httpAuthSession(&httpAuthGrants{}, &live)
	if _, err := httpAuthPinned(t, a, srv.url("/api/x"), revocable).Credential(context.Background()); err == nil || !strings.Contains(err.Error(), "no longer authorized") {
		t.Fatalf("revoked during exchange: %v", err)
	}
	live.Store(true)
	before = srv.hits.Load()
	if _, err := httpAuthPinned(t, a, srv.url("/api/x"), revocable).Credential(context.Background()); err == nil {
		// The handler revokes again; what matters is that it fetched anew.
		t.Fatal("second exchange unexpectedly succeeded")
	}
	if srv.hits.Load() != before+1 {
		t.Fatal("a token from a revoked exchange was cached")
	}

	// Plaintext sends never consult the proxy; https still does.
	var proxied atomic.Int64
	base := curlTestNetwork()
	base.proxy = func(*http.Request) (*url.URL, error) { proxied.Add(1); return nil, nil }
	n := (&httpAuthTarget{}).Network(base)
	if p, err := n.proxy(httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3000/x", nil)); p != nil || err != nil || proxied.Load() != 0 {
		t.Fatal("plaintext send consulted the proxy")
	}
	if _, _ = n.proxy(httptest.NewRequest(http.MethodGet, "https://api.example.org/x", nil)); proxied.Load() != 1 {
		t.Fatal("https send skipped the proxy")
	}
}

func TestHTTPAuthInteractiveRefresh(t *testing.T) {
	srv := newHTTPAuthTokenServer(t)
	clock := newHTTPAuthClock()
	store := newHTTPAuthTestStore()
	access0, refresh0 := httpAuthSecret(t, ""), httpAuthSecret(t, "")
	slot := store.put(wshttpauth.Slot{ID: "slt_pkce", Name: "user", TargetURL: srv.url("/api/"), AllowHTTPPlaintext: true,
		Visibility: wshttpauth.ExplicitGrant, Method: wshttpauth.PKCE, TokenEndpoint: srv.url("/token"), ClientID: "cli",
		ExpiresAt: clock.now().Add(time.Hour)}, wshttpauth.Material{AccessToken: wscred.NewSecret(access0), RefreshToken: wscred.NewSecret(refresh0)})
	a := newHTTPAuth(store, nil, 1, curlTestNetwork(), clock.now)
	grants := &httpAuthGrants{}
	grants.set(slot.ID, true)
	session := httpAuthSession(grants, nil)
	issued := &httpAuthIssued{}
	others := &httpAuthIssued{} // tokens a competing writer rotates in
	secrets := func() []string { return append(append(issued.all(), others.all()...), access0, refresh0) }
	cred := func(target *httpAuthTarget) (string, error) {
		t.Helper()
		c, err := target.Credential(context.Background())
		httpAuthNoSecret(t, err, secrets()...)
		return c.value, err
	}

	// A fresh stored token is used as is.
	if v, err := cred(httpAuthPinned(t, a, srv.url("/api/x"), session)); err != nil || v != "Bearer "+access0 || srv.hits.Load() != 0 {
		t.Fatalf("fresh token: %v", err)
	}

	// Near expiry, concurrent requests refresh once through Rotate (CAS).
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	srv.set(func(n int64, w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("grant_type") != "refresh_token" || r.PostFormValue("refresh_token") != refresh0 ||
			r.PostFormValue("client_id") != "cli" || r.Header.Get("Authorization") != "" {
			srv.bad.Store(true)
		}
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		refresh := issued.issue()
		httpAuthWriteToken(w, issued.issue(), refresh, 3600)
	})
	targets := make([]*httpAuthTarget, 6)
	for i := range targets {
		targets[i] = httpAuthPinned(t, a, srv.url("/api/x"), session)
	}
	clock.advance(time.Hour - 30*time.Second)
	values, errs, fetched := httpAuthConcurrent(targets)
	wstestutil.WaitSignal(t, "refresh reached the server", entered)
	close(release)
	wstestutil.WaitSignal(t, "concurrent refresh finished", fetched)
	access1, refresh1 := issued.last(), issued.all()[0]
	for i, target := range targets {
		httpAuthNoSecret(t, errs[i], secrets()...)
		if errs[i] != nil || values[i] != "Bearer "+access1 || target.authorize() != nil {
			t.Fatalf("target %d after refresh: %v", i, errs[i])
		}
	}
	if srv.hits.Load() != 1 || store.rotates.Load() != 1 || srv.bad.Load() {
		t.Fatalf("refreshes %d, rotates %d, malformed %v; want one", srv.hits.Load(), store.rotates.Load(), srv.bad.Load())
	}
	cur, m, _, _ := store.Lookup(slot.ID)
	if m.AccessToken.Reveal() != access1 || m.RefreshToken.Reveal() != refresh1 || !cur.ExpiresAt.Equal(clock.now().Add(time.Hour)) {
		t.Fatal("refreshed token not written back")
	}

	// Losing the swap to another writer adopts that writer's fresh token.
	srv.set(func(n int64, w http.ResponseWriter, r *http.Request) {
		_, _, gen, _ := store.Lookup(slot.ID)
		_ = store.Rotate(slot.ID, gen, wscred.NewSecret(others.issue()), wscred.Secret{}, clock.now().Add(time.Hour))
		httpAuthWriteToken(w, issued.issue(), "", 3600)
	})
	clock.advance(time.Hour)
	target := httpAuthPinned(t, a, srv.url("/api/x"), session)
	if v, err := cred(target); err != nil || v != "Bearer "+others.last() || target.authorize() != nil {
		t.Fatalf("lost swap: %v", err)
	}

	// A binding edit during the refresh is refused, not adopted.
	srv.set(func(n int64, w http.ResponseWriter, r *http.Request) {
		moved := slot
		moved.TargetURL = srv.url("/moved/")
		_, mm, _, _ := store.Lookup(slot.ID)
		store.put(moved, mm)
		httpAuthWriteToken(w, issued.issue(), "", 3600)
	})
	clock.advance(time.Hour)
	if _, err := cred(httpAuthPinned(t, a, srv.url("/api/x"), session)); !errors.Is(err, errHTTPAuthChanged) {
		t.Fatalf("binding edit during refresh: %v", err)
	}

	// Expired without a refresh token: sign in again. No expiry: use as is.
	device := store.put(wshttpauth.Slot{ID: "slt_dev", Name: "dev", TargetURL: srv.url("/dev/"), AllowHTTPPlaintext: true,
		Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Device, TokenEndpoint: srv.url("/token"), ClientID: "cli",
		ExpiresAt: clock.now().Add(-time.Minute)}, wshttpauth.Material{AccessToken: wscred.NewSecret(access0)})
	before := srv.hits.Load()
	if _, err := cred(httpAuthPinned(t, a, srv.url("/dev/x"), session)); err == nil || !strings.Contains(err.Error(), "sign in again") || srv.hits.Load() != before {
		t.Fatalf("expired without refresh: %v", err)
	}
	device.ExpiresAt = time.Time{}
	store.put(device, wshttpauth.Material{AccessToken: wscred.NewSecret(access0)})
	if v, err := cred(httpAuthPinned(t, a, srv.url("/dev/x"), session)); err != nil || v != "Bearer "+access0 || srv.hits.Load() != before {
		t.Fatalf("non-expiring device token: %v", err)
	}
}
