package wsdashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
)

// ws/curl end to end over the daemon HTTP auth service: every secret is
// generated at runtime, compared in-process only, and never printed. Each
// failure message is printed only after a leak check passed.

// curlManagedEnv is a session with a live grant list and session gate over
// an in-memory slot store and an account OpenRouter key source. Tests that
// need a linked slot store it themselves (httpAuthTestStore.link).
type curlManagedEnv struct {
	store   *httpAuthTestStore
	grants  *httpAuthGrants
	live    *atomic.Bool
	source  *curlTestSource
	session CurlSession
	root    string
}

func newCurlManagedEnv(t *testing.T) *curlManagedEnv {
	t.Helper()
	session, root := curlFixture(t)
	e := &curlManagedEnv{store: newHTTPAuthTestStore(), grants: &httpAuthGrants{}, live: &atomic.Bool{},
		source: &curlTestSource{secret: httpAuthSecret(t, "")}, root: root}
	e.live.Store(true)
	gate := httpAuthSession(e.grants, e.live)
	session.Granted, session.Authorize = gate.Granted, gate.Authorize
	e.session = session
	return e
}

// run sends req through a fresh service sharing network, as the daemon does.
func (e *curlManagedEnv) run(req CurlRequest, network curlNetwork) (CurlResponse, CurlAudit, error) {
	return runCurlAuth(context.Background(), e.session, req, newHTTPAuth(e.store, e.source, 1, network, nil), 1, network)
}

func (e *curlManagedEnv) slot(s wshttpauth.Slot, m wshttpauth.Material) wshttpauth.Slot {
	if s.Visibility == "" {
		s.Visibility = wshttpauth.DefaultShared
	}
	if s.Method == "" {
		s.Method = wshttpauth.Bearer
	}
	return e.store.put(s, m)
}

func curlManagedValue(secret string) wshttpauth.Material {
	return wshttpauth.Material{Value: wscred.NewSecret(secret)}
}

// curlManagedForms lists the raw, escaped, and core forms of secrets.
func curlManagedForms(secrets ...string) []string {
	var forms []string
	for _, s := range secrets {
		if s == "" {
			continue
		}
		forms = append(forms, s, url.QueryEscape(s), url.PathEscape(s))
		if raw, err := json.Marshal(s); err == nil {
			forms = append(forms, strings.Trim(string(raw), `"`))
		}
		if strings.HasPrefix(s, "syn") && len(s) >= 27 {
			forms = append(forms, s[3:27])
		}
	}
	return forms
}

// curlManagedTexts lists every caller-visible string of one result.
func curlManagedTexts(out CurlResponse, audit CurlAudit, err error) []string {
	texts := []string{out.StatusText, out.Body, out.Hint, out.OutputPath, out.ManagedProvider, audit.Method, audit.Host, audit.Path}
	for key, value := range out.Headers {
		texts = append(texts, key, value)
	}
	if out.Usage != nil {
		raw, _ := json.Marshal(out.Usage)
		texts = append(texts, string(raw))
	}
	if err != nil {
		texts = append(texts, err.Error())
	}
	return texts
}

func curlManagedNoLeak(t *testing.T, out CurlResponse, audit CurlAudit, err error, secrets ...string) {
	t.Helper()
	if httpAuthLeaks(curlManagedForms(secrets...), curlManagedTexts(out, audit, err)...) {
		t.Fatal("a ws/curl result carries managed credential material")
	}
}

// curlManagedRecorder is a fake transport recording every sent request.
type curlManagedRecorder struct {
	mu    sync.Mutex
	reqs  []*http.Request
	reply func(*http.Request) (*http.Response, error)
}

func (r *curlManagedRecorder) network() curlNetwork {
	return curlFakeNetwork(func(req *http.Request) (*http.Response, error) {
		r.mu.Lock()
		r.reqs = append(r.reqs, req)
		reply := r.reply
		r.mu.Unlock()
		if reply != nil {
			return reply(req)
		}
		return curlTestResponse(http.StatusOK, `{"ok":true}`), nil
	})
}

func (r *curlManagedRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reqs)
}

func (r *curlManagedRecorder) last() *http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		return &http.Request{URL: &url.URL{}, Header: http.Header{}}
	}
	return r.reqs[len(r.reqs)-1]
}

func (r *curlManagedRecorder) setReply(reply func(*http.Request) (*http.Response, error)) {
	r.mu.Lock()
	r.reply = reply
	r.mu.Unlock()
}

// curlManagedDialer is a real transport whose DNS answers and dials are
// scripted; every dial is recorded and refused.
type curlManagedDialer struct {
	mu       sync.Mutex
	dials    []string
	lookups  atomic.Int64
	proxied  atomic.Int64
	answer   func(host string) []netip.Addr
	onLookup func(n int64)
}

func (d *curlManagedDialer) network(proxy *url.URL) curlNetwork {
	n := curlTestNetwork()
	n.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		k := d.lookups.Add(1)
		if d.onLookup != nil {
			d.onLookup(k)
		}
		return d.answer(host), nil
	}
	n.dial = func(_ context.Context, _, address string) (net.Conn, error) {
		d.mu.Lock()
		d.dials = append(d.dials, address)
		d.mu.Unlock()
		return nil, errors.New("test dial refused")
	}
	n.proxy = func(*http.Request) (*url.URL, error) {
		d.proxied.Add(1)
		return proxy, nil
	}
	return n
}

func (d *curlManagedDialer) reset() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.dials
	d.dials = nil
	d.lookups.Store(0)
	d.proxied.Store(0)
	d.onLookup = nil
	return out
}

func curlManagedAddrs(raw ...string) []netip.Addr {
	out := make([]netip.Addr, 0, len(raw))
	for _, r := range raw {
		out = append(out, netip.MustParseAddr(r))
	}
	return out
}

func TestCurlManagedFormsAndAliases(t *testing.T) {
	e := newCurlManagedEnv(t)
	pass := httpAuthSecret(t, ":+")
	payload := base64.StdEncoding.EncodeToString([]byte("bot:" + pass))
	jira := e.slot(wshttpauth.Slot{ID: "slt_jira", Name: "jira", Alias: "jira", TargetURL: "https://jira.example.com/rest",
		Visibility: wshttpauth.ExplicitGrant, Method: wshttpauth.Basic}, wshttpauth.Material{Username: wscred.NewSecret("bot"), Password: wscred.NewSecret(pass)})
	linked := e.store.link(wshttpauth.ExplicitGrant)
	e.grants.set(linked.ID, true)
	rec := &curlManagedRecorder{}
	n := rec.network()
	secrets := []string{e.source.secret, pass, payload}

	// URL and domain forms, the alias, and an explicit port all reach the
	// linked slot's canonical authority.
	for i, req := range []CurlRequest{
		{Domain: "openrouter", Path: "/api/v1/models"},
		{Domain: "openrouter.ai", Path: "/api/v1/models"},
		{URL: "https://openrouter/api/v1/models"},
		{URL: "https://OPENROUTER.AI:443/api/v1/models"},
		{URL: "https://openrouter.ai/api/v1/models", Slot: linked.ID},
	} {
		before := rec.count()
		out, audit, err := e.run(req, n)
		curlManagedNoLeak(t, out, audit, err, secrets...)
		sent := rec.last()
		if err != nil || rec.count() != before+1 || sent.URL.Host != "openrouter.ai" || sent.Host != "openrouter.ai" || sent.URL.Path != "/api/v1/models" ||
			sent.Header.Get("Authorization") != "Bearer "+e.source.secret || out.ManagedProvider != "openrouter" || audit.Host != "openrouter.ai" {
			t.Fatalf("form %d: %v (provider %q, host %q)", i, err, out.ManagedProvider, audit.Host)
		}
	}

	// A stored alias stays behind its grant, then canonicalizes.
	out, audit, err := e.run(CurlRequest{URL: "https://jira/rest/api/2/issue?x=1"}, n)
	curlManagedNoLeak(t, out, audit, err, secrets...)
	if err == nil || !strings.Contains(err.Error(), "not granted") {
		t.Fatalf("ungranted alias: %v", err)
	}
	e.grants.set(jira.ID, true)
	out, audit, err = e.run(CurlRequest{URL: "https://jira/rest/api/2/issue?x=1"}, n)
	curlManagedNoLeak(t, out, audit, err, secrets...)
	sent := rec.last()
	if err != nil || sent.URL.String() != "https://jira.example.com/rest/api/2/issue?x=1" || sent.Header.Get("Authorization") != "Basic "+payload ||
		out.ManagedProvider != "http_auth:"+jira.ID || audit.Host != "jira.example.com" || audit.Path != "/rest/api/2/issue" {
		t.Fatalf("stored alias: %v (provider %q)", err, out.ManagedProvider)
	}

	// Off-scope forms are refused before any send or credential read.
	calls := e.source.calls.Load()
	for _, tc := range []struct {
		req  CurlRequest
		want string
	}{
		{CurlRequest{URL: "https://openrouter.ai:444/api/v1/models"}, "requires HTTPS on port 443"},
		{CurlRequest{URL: "https://OPENROUTER.ai:444/"}, "[slt_linked]"},
		{CurlRequest{URL: "http://openrouter.ai/api/v1/models"}, "https"},
		{CurlRequest{URL: "https://openrouter:8443/api/v1/models"}, ""},
		{CurlRequest{URL: "http://jira/rest/x"}, ""},
		{CurlRequest{URL: "https://jira/other"}, "outside slot"},
		{CurlRequest{URL: "https://jira/rest/x", Slot: "openrouter"}, ""},
		{CurlRequest{URL: "https://openrouter.ai/api/v1/models", Slot: "jira"}, ""},
		{CurlRequest{URL: "https://openrouter.ai/api/v1/models", Headers: map[string]string{"authorization": "Bearer " + pass}}, ""},
	} {
		before := rec.count()
		out, audit, err := e.run(tc.req, n)
		curlManagedNoLeak(t, out, audit, err, secrets...)
		if err == nil || rec.count() != before || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s %s (slot %q): %v", tc.req.URL, tc.req.Domain, tc.req.Slot, err)
		}
	}
	if e.source.calls.Load() != calls {
		t.Fatal("a refused request read the linked credential")
	}

	// An unavailable linked credential fails closed and names the slot.
	e.source.err = wscred.ErrNotConfigured
	before := rec.count()
	out, audit, err = e.run(CurlRequest{Domain: "openrouter", Path: "/api/v1/models"}, n)
	curlManagedNoLeak(t, out, audit, err, secrets...)
	if err == nil || rec.count() != before || !strings.Contains(err.Error(), `"openrouter" [slt_linked]`) {
		t.Fatalf("unavailable linked credential: %v", err)
	}
}

// The account key never stands in for a stricter openrouter.ai slot, granted
// or not, and the host's other paths stay ordinary without a linked slot.
func TestCurlManagedStricterOpenRouterSlotNeverUsesTheAccountKey(t *testing.T) {
	e := newCurlManagedEnv(t)
	secret := httpAuthSecret(t, "")
	own := e.slot(wshttpauth.Slot{ID: "slt_own", Name: "own", TargetURL: "https://openrouter.ai/api", Visibility: wshttpauth.ExplicitGrant}, curlManagedValue(secret))
	rec := &curlManagedRecorder{}
	n := rec.network()
	forms := []CurlRequest{
		{URL: "https://openrouter.ai/api/v1/models"},
		{Domain: "openrouter.ai", Path: "/api/v1/models"},
		{URL: "https://openrouter.ai/api/v1/models", Slot: own.ID},
	}
	for i, req := range forms {
		out, audit, err := e.run(req, n)
		curlManagedNoLeak(t, out, audit, err, secret, e.source.secret)
		if err == nil || rec.count() != 0 || !strings.Contains(err.Error(), "not granted") || !strings.Contains(err.Error(), "[slt_own]") {
			t.Fatalf("ungranted form %d: %v (sent %d)", i, err, rec.count())
		}
	}
	e.grants.set(own.ID, true)
	for i, req := range forms {
		out, audit, err := e.run(req, n)
		curlManagedNoLeak(t, out, audit, err, secret, e.source.secret)
		if err != nil || rec.count() != i+1 || rec.last().Header.Get("Authorization") != "Bearer "+secret || out.ManagedProvider != "http_auth:"+own.ID {
			t.Fatalf("granted form %d: %v (provider %q)", i, err, out.ManagedProvider)
		}
	}
	out, audit, err := e.run(CurlRequest{URL: "https://openrouter.ai/docs"}, n)
	curlManagedNoLeak(t, out, audit, err, secret, e.source.secret)
	if err != nil || rec.last().Header.Get("Authorization") != "" || out.ManagedProvider != "" {
		t.Fatalf("path without a slot: %v (provider %q)", err, out.ManagedProvider)
	}
	if e.source.calls.Load() != 0 {
		t.Fatal("the account key was read without a linked slot")
	}
}

func TestCurlManagedAmbiguityAndSelection(t *testing.T) {
	e := newCurlManagedEnv(t)
	sa, sb := httpAuthSecret(t, ""), httpAuthSecret(t, "")
	alpha := e.slot(wshttpauth.Slot{ID: "slt_a", Name: "alpha", TargetURL: "https://api.example.com/v1"}, curlManagedValue(sa))
	beta := e.slot(wshttpauth.Slot{ID: "slt_b", Name: "beta", TargetURL: "https://api.example.com/v1", Visibility: wshttpauth.ExplicitGrant,
		Method: wshttpauth.Header, Field: "X-Api-Key"}, curlManagedValue(sb))
	rec := &curlManagedRecorder{}
	n := rec.network()
	run := func(req CurlRequest) error {
		t.Helper()
		out, audit, err := e.run(req, n)
		curlManagedNoLeak(t, out, audit, err, sa, sb)
		return err
	}

	// Only the default-shared slot applies until the other is granted.
	if err := run(CurlRequest{URL: "https://api.example.com/v1/users"}); err != nil || rec.last().Header.Get("Authorization") != "Bearer "+sa {
		t.Fatalf("single usable slot: %v", err)
	}
	e.grants.set(beta.ID, true)
	before := rec.count()
	if err := run(CurlRequest{URL: "https://api.example.com/v1/users"}); err == nil || rec.count() != before ||
		!strings.Contains(err.Error(), "several HTTP auth slots") {
		t.Fatalf("ambiguous: %v", err)
	}
	for _, sel := range []string{beta.Name, beta.ID} {
		if err := run(CurlRequest{URL: "https://api.example.com/v1/users", Slot: sel}); err != nil ||
			rec.last().Header.Get("X-Api-Key") != sb || rec.last().Header.Get("Authorization") != "" {
			t.Fatalf("select %s: %v", sel, err)
		}
	}
	if err := run(CurlRequest{URL: "https://api.example.com/v1/users", Slot: alpha.ID}); err != nil ||
		rec.last().Header.Get("Authorization") != "Bearer "+sa || rec.last().Header.Get("X-Api-Key") != "" {
		t.Fatalf("select alpha: %v", err)
	}
	before = rec.count()
	for _, req := range []CurlRequest{
		{URL: "https://api.example.com/v1/users", Slot: "gamma"},
		{URL: "https://other.example/v1", Slot: alpha.Name},
	} {
		if err := run(req); err == nil || rec.count() != before {
			t.Fatalf("selector %q on %s: %v", req.Slot, req.URL, err)
		}
	}
}

func TestCurlManagedScopeAndEncodedTraversal(t *testing.T) {
	e := newCurlManagedEnv(t)
	secret := httpAuthSecret(t, "")
	e.slot(wshttpauth.Slot{ID: "slt_s", Name: "scoped", TargetURL: "https://api.example.com/v1"}, curlManagedValue(secret))
	rec := &curlManagedRecorder{}
	n := rec.network()

	// A managed host refuses unsafe paths outright rather than sending them,
	// in either request form.
	for _, path := range []string{"/v1/%2e%2e/admin", "/v1/%2E%2E/admin", "/v1/%252e%252e/admin", "/v1/../admin", "/v1/./x",
		"/v1//x", "/v1/a%2fb", "/v1/a%2Fb", "/v2/%2e%2e/v1/x"} {
		for _, req := range []CurlRequest{{URL: "https://api.example.com" + path}, {Domain: "api.example.com", Path: path}} {
			before := rec.count()
			out, audit, err := e.run(req, n)
			curlManagedNoLeak(t, out, audit, err, secret)
			if err == nil || rec.count() != before {
				t.Fatalf("unsafe path %s: %v", path, err)
			}
		}
	}

	// Outside the prefix or on another port the request is unmanaged and
	// carries no credential; inside it carries the slot's.
	for raw, managed := range map[string]bool{
		"https://api.example.com/v2/x": false, "https://api.example.com/v1x/y": false, "https://api.example.com:8443/v1/x": false,
		"https://api.example.com/v1": true, "https://api.example.com/v1/x?q=1": true, "https://api.example.com:443/v1/x": true,
	} {
		out, audit, err := e.run(CurlRequest{URL: raw}, n)
		curlManagedNoLeak(t, out, audit, err, secret)
		auth := rec.last().Header.Get("Authorization")
		if err != nil || (auth == "Bearer "+secret) != managed || (!managed && auth != "") || (out.ManagedProvider != "") != managed {
			t.Fatalf("%s: %v (managed %v)", raw, err, managed)
		}
	}
}

func TestCurlManagedCallerCollision(t *testing.T) {
	e := newCurlManagedEnv(t)
	secret, caller := httpAuthSecret(t, ""), httpAuthSecret(t, "")
	e.slot(wshttpauth.Slot{ID: "slt_bearer", Name: "bearer", TargetURL: "https://b.example/"}, curlManagedValue(secret))
	e.slot(wshttpauth.Slot{ID: "slt_query", Name: "query", TargetURL: "https://q.example/", Method: wshttpauth.Query, Field: "api_key"}, curlManagedValue(secret))
	e.slot(wshttpauth.Slot{ID: "slt_ctype", Name: "ctype", TargetURL: "https://h.example/", Method: wshttpauth.Header, Field: "Content-Type"}, curlManagedValue(secret))
	e.slot(wshttpauth.Slot{ID: "slt_cc", Name: "machine", TargetURL: "https://cc.example/", Method: wshttpauth.ClientCredentials,
		TokenEndpoint: "https://cc.example/token", ClientID: "svc"}, wshttpauth.Material{ClientSecret: wscred.NewSecret(secret)})
	rec := &curlManagedRecorder{}
	n := rec.network()
	e.store.link(wshttpauth.DefaultShared)
	calls := e.source.calls.Load()

	// A caller value at the injection point (any casing or query spelling,
	// or a generated header) is refused before any credential read or send.
	for i, req := range []CurlRequest{
		{URL: "https://b.example/x", Headers: map[string]string{"authorization": caller}},
		{URL: "https://b.example/x", Headers: map[string]string{"AUTHORIZATION": caller}},
		{URL: "https://q.example/x?API_KEY=" + caller},
		{URL: "https://q.example/x?api%5Fkey=" + caller},
		{URL: "https://q.example/x?a=1;api_key=" + caller},
		{URL: "https://h.example/x", Method: http.MethodPost, Body: map[string]any{"a": 1}},
		{URL: "https://h.example/x", Headers: map[string]string{"content-type": caller}},
		{URL: "https://cc.example/x", Headers: map[string]string{"Authorization": caller}},
		{URL: "https://openrouter.ai/api/v1/models", Headers: map[string]string{"Authorization": caller}},
	} {
		before := rec.count()
		out, audit, err := e.run(req, n)
		curlManagedNoLeak(t, out, audit, err, secret, caller)
		if err == nil || rec.count() != before {
			t.Fatalf("collision %d: %v", i, err)
		}
	}
	if e.source.calls.Load() != calls {
		t.Fatal("a refused collision read the linked credential")
	}

	// Other headers and query parameters pass through beside the credential.
	out, audit, err := e.run(CurlRequest{URL: "https://q.example/x?page=2", Headers: map[string]string{"Authorization": "Bearer " + caller}}, n)
	curlManagedNoLeak(t, out, audit, err, secret)
	sent := rec.last()
	if err != nil || sent.URL.Query().Get("api_key") != secret || sent.URL.Query().Get("page") != "2" || sent.Header.Get("Authorization") != "Bearer "+caller {
		t.Fatalf("query slot pass-through: %v", err)
	}
	out, audit, err = e.run(CurlRequest{URL: "https://b.example/x?api_key=1", Headers: map[string]string{"X-Other": "1"}}, n)
	curlManagedNoLeak(t, out, audit, err, secret)
	sent = rec.last()
	if err != nil || sent.Header.Get("Authorization") != "Bearer "+secret || sent.Header.Get("X-Other") != "1" || sent.URL.Query().Get("api_key") != "1" {
		t.Fatalf("bearer slot pass-through: %v", err)
	}
}

func TestCurlManagedAllMethods(t *testing.T) {
	e := newCurlManagedEnv(t)
	value := httpAuthSecret(t, "+/=&")
	user, pass := "svc", httpAuthSecret(t, ":+")
	payload := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
	device, pkce, clientSecret := httpAuthSecret(t, ""), httpAuthSecret(t, ""), httpAuthSecret(t, "")
	var issued httpAuthIssued
	var tokenAuth atomic.Bool
	type seen struct{ auth, key, query, method string }
	var mu sync.Mutex
	got := map[string]seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, secret, ok := r.BasicAuth()
			tokenAuth.Store(ok && secret == url.QueryEscape(clientSecret))
			httpAuthWriteToken(w, issued.issue(), "", 3600)
			return
		}
		name := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")[0]
		mu.Lock()
		got[name] = seen{r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), r.URL.Query().Get("api_key"), r.Method}
		mu.Unlock()
		// Reflect every credential-bearing part in headers, Location, and body.
		w.Header().Set("X-Echo-Auth", r.Header.Get("Authorization"))
		w.Header().Set("X-Echo-Key", r.Header.Get("X-Api-Key"))
		w.Header().Set("Content-Location", r.URL.String())
		w.Header().Set("Content-Type", "application/json")
		body, _ := json.Marshal(map[string]any{"url": r.URL.String(), "auth": r.Header.Get("Authorization"), "key": r.Header.Get("X-Api-Key"),
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 2, "total_tokens": 3}})
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	plain := func(name, method string) wshttpauth.Slot {
		return wshttpauth.Slot{ID: "slt_" + name, Name: name, TargetURL: srv.URL + "/" + name + "/", AllowHTTPPlaintext: true, Method: method}
	}
	withField := func(s wshttpauth.Slot, field, prefix string) wshttpauth.Slot {
		s.Field, s.Prefix = field, prefix
		return s
	}
	machine := plain("cc", wshttpauth.ClientCredentials)
	machine.TokenEndpoint, machine.ClientID = srv.URL+"/token", user
	for _, tc := range []struct {
		slot wshttpauth.Slot
		m    wshttpauth.Material
		ok   func(seen) bool
	}{
		{plain("bearer", wshttpauth.Bearer), curlManagedValue(value), func(s seen) bool { return s.auth == "Bearer "+value }},
		{withField(plain("header", wshttpauth.Header), "X-Api-Key", ""), curlManagedValue(value), func(s seen) bool { return s.key == value }},
		{withField(plain("prefix", wshttpauth.Header), "X-Api-Key", "Token "), curlManagedValue(value), func(s seen) bool { return s.key == "Token "+value }},
		{plain("basic", wshttpauth.Basic), wshttpauth.Material{Username: wscred.NewSecret(user), Password: wscred.NewSecret(pass)},
			func(s seen) bool { return s.auth == "Basic "+payload }},
		{withField(plain("query", wshttpauth.Query), "api_key", ""), curlManagedValue(value), func(s seen) bool { return s.query == value && s.auth == "" }},
		{plain("device", wshttpauth.Device), wshttpauth.Material{AccessToken: wscred.NewSecret(device)}, func(s seen) bool { return s.auth == "Bearer "+device }},
		{plain("pkce", wshttpauth.PKCE), wshttpauth.Material{AccessToken: wscred.NewSecret(pkce)}, func(s seen) bool { return s.auth == "Bearer "+pkce }},
		{machine, wshttpauth.Material{ClientSecret: wscred.NewSecret(clientSecret)}, func(s seen) bool { return s.auth == "Bearer "+issued.last() && issued.last() != "" }},
	} {
		e.slot(tc.slot, tc.m)
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			req := CurlRequest{URL: srv.URL + "/" + tc.slot.Name + "/x?keep=1", Method: method}
			if method != http.MethodGet && method != http.MethodDelete {
				req.Body = map[string]any{"n": 1}
			}
			out, audit, err := e.run(req, curlTestNetwork())
			curlManagedNoLeak(t, out, audit, err, append([]string{value, pass, payload, device, pkce, clientSecret}, issued.all()...)...)
			mu.Lock()
			s := got[tc.slot.Name]
			mu.Unlock()
			if err != nil || out.Status != http.StatusOK || !tc.ok(s) || s.method != method || out.ManagedProvider != "http_auth:"+tc.slot.ID ||
				out.Usage == nil || out.Usage.TotalTokens == nil || *out.Usage.TotalTokens != 3 ||
				audit.Path != "/"+tc.slot.Name+"/x" || audit.Method != method || out.Headers["X-Echo-Auth"] == "" && s.auth != "" {
				t.Fatalf("%s %s: %v (status %d, provider %q, path %q)", tc.slot.Name, method, err, out.Status, out.ManagedProvider, audit.Path)
			}
		}
	}
	if !tokenAuth.Load() {
		t.Fatal("the client-credentials token request lacked the client secret")
	}
}

func TestCurlManagedRedirectsAndLocations(t *testing.T) {
	e := newCurlManagedEnv(t)
	secret := httpAuthSecret(t, "")
	e.slot(wshttpauth.Slot{ID: "slt_api", Name: "api", Alias: "apix", TargetURL: "https://api.example.com/v1"}, curlManagedValue(secret))
	rec := &curlManagedRecorder{}
	n := rec.network()
	redirect := func(location string) func(*http.Request) (*http.Response, error) {
		return func(*http.Request) (*http.Response, error) {
			resp := curlTestResponse(http.StatusFound, `{}`)
			resp.Header.Set("Location", location)
			return resp, nil
		}
	}

	// A managed 3xx is returned, not followed; ordinary links survive and a
	// secret-bearing one is masked.
	for location, keep := range map[string]bool{
		"https://elsewhere.example/next": true, "/v1/next": true,
		"https://elsewhere.example/cb?token=" + secret: false, "/v1/cb/" + secret: false,
	} {
		rec.setReply(redirect(location))
		before := rec.count()
		out, audit, err := e.run(CurlRequest{URL: "https://api.example.com/v1/x"}, n)
		curlManagedNoLeak(t, out, audit, err, secret)
		if err != nil || rec.count() != before+1 || out.Status != http.StatusFound || out.Headers["Location"] == "" ||
			(out.Headers["Location"] == location) != keep {
			t.Fatalf("managed redirect (keep %v): %v", keep, err)
		}
	}

	// An unmanaged redirect into any slot host or alias, including a slot
	// created mid-request, is refused; an ordinary one is followed bare.
	late := wshttpauth.Slot{ID: "slt_late", Name: "late", TargetURL: "https://late.example/"}
	for _, location := range []string{"https://api.example.com/v1/x", "https://API.EXAMPLE.COM/other", "https://apix/v1/x", "https://late.example/x"} {
		rec.setReply(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "plain.example" {
				if strings.Contains(location, "late.example") {
					e.slot(late, curlManagedValue(secret))
				}
				return redirect(location)(r)
			}
			return curlTestResponse(http.StatusOK, `{}`), nil
		})
		before := rec.count()
		out, audit, err := e.run(CurlRequest{URL: "https://plain.example/start"}, n)
		curlManagedNoLeak(t, out, audit, err, secret)
		if err == nil || rec.count() != before+1 || rec.last().Header.Get("Authorization") != "" {
			t.Fatalf("unmanaged redirect into a slot host: %v", err)
		}
		e.store.remove(late.ID)
	}
	rec.setReply(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "plain.example" {
			return redirect("https://other.example/next")(r)
		}
		return curlTestResponse(http.StatusOK, `{}`), nil
	})
	before := rec.count()
	out, audit, err := e.run(CurlRequest{URL: "https://plain.example/start", Headers: map[string]string{"Authorization": "Bearer caller"}}, n)
	curlManagedNoLeak(t, out, audit, err, secret)
	if err != nil || rec.count() != before+2 || out.Status != http.StatusOK || rec.last().Header.Get("Authorization") != "" {
		t.Fatalf("ordinary redirect: %v", err)
	}
}

func TestCurlManagedRevocation(t *testing.T) {
	e := newCurlManagedEnv(t)
	secret := httpAuthSecret(t, "")
	slot := wshttpauth.Slot{ID: "slt_p", Name: "private", TargetURL: "https://api.example.com/v1", Visibility: wshttpauth.ExplicitGrant,
		Method: wshttpauth.Header, Field: "X-Api-Key"}
	reset := func() {
		e.store.setDeleting("")
		e.slot(slot, curlManagedValue(secret))
		e.grants.set(slot.ID, true)
		e.live.Store(true)
	}
	reset()
	d := &curlManagedDialer{answer: func(string) []netip.Addr { return curlManagedAddrs("192.0.2.10") }}
	n := d.network(nil)

	// Control: the checked address and effective port are dialed.
	for _, raw := range []string{"https://api.example.com/v1/x", "https://api.example.com:443/v1/x"} {
		out, audit, err := e.run(CurlRequest{URL: raw}, n)
		curlManagedNoLeak(t, out, audit, err, secret)
		dials := d.reset()
		if err == nil || !strings.Contains(err.Error(), "[slt_p]") || len(dials) != 1 || dials[0] != "192.0.2.10:443" {
			t.Fatalf("control %s: %v %v", raw, err, dials)
		}
	}

	// A grant revoked, the slot deleted or edited, or the session gate
	// closed after the first check stops the dial, and the error says why.
	for name, revoke := range map[string]func(){
		"grant":    func() { e.grants.set(slot.ID, false) },
		"deleted":  func() { e.store.remove(slot.ID) },
		"deleting": func() { e.store.setDeleting(slot.ID) },
		"edited":   func() { e.slot(slot, curlManagedValue(httpAuthSecret(t, ""))) },
		"session":  func() { e.live.Store(false) },
	} {
		reset()
		d.onLookup = func(k int64) {
			if k == 2 {
				revoke()
			}
		}
		out, audit, err := e.run(CurlRequest{URL: "https://api.example.com/v1/x"}, n)
		curlManagedNoLeak(t, out, audit, err, secret)
		dials := d.reset()
		if err == nil || !strings.Contains(err.Error(), "[slt_p]") || len(dials) != 0 {
			t.Fatalf("%s: %v %v", name, err, dials)
		}
	}

	// A grant revoked while the body streams leaves no published output.
	reset()
	rec := &curlManagedRecorder{}
	rec.setReply(func(*http.Request) (*http.Response, error) {
		resp := curlTestResponse(http.StatusOK, "")
		resp.Body = io.NopCloser(&curlManagedRevokingReader{revoke: func() { e.grants.set(slot.ID, false) }, data: strings.Repeat("x", 4096)})
		return resp, nil
	})
	out, audit, err := e.run(CurlRequest{URL: "https://api.example.com/v1/file", OutputPath: "out.bin"}, rec.network())
	curlManagedNoLeak(t, out, audit, err, secret)
	if _, statErr := os.Stat(filepath.Join(e.root, "out.bin")); err == nil || !strings.Contains(err.Error(), "[slt_p]") || out.OutputPath != "" || !os.IsNotExist(statErr) {
		t.Fatalf("output after revocation: %v (stat %v)", err, statErr)
	}
}

// curlManagedRevokingReader runs revoke once on its first read.
type curlManagedRevokingReader struct {
	once   sync.Once
	revoke func()
	data   string
	off    int
}

func (r *curlManagedRevokingReader) Read(p []byte) (int, error) {
	r.once.Do(r.revoke)
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.off:])
	r.off += n
	return n, nil
}

func TestCurlManagedDeleteRecreate(t *testing.T) {
	e := newCurlManagedEnv(t)
	oldSecret, newSecret := httpAuthSecret(t, ""), httpAuthSecret(t, "")
	old := e.slot(wshttpauth.Slot{ID: "slt_old", Name: "svc", TargetURL: "https://svc.example/", Visibility: wshttpauth.ExplicitGrant}, curlManagedValue(oldSecret))
	e.grants.set(old.ID, true)
	rec := &curlManagedRecorder{}
	n := rec.network()
	run := func(req CurlRequest) error {
		t.Helper()
		out, audit, err := e.run(req, n)
		curlManagedNoLeak(t, out, audit, err, oldSecret, newSecret)
		return err
	}
	if err := run(CurlRequest{URL: "https://svc.example/x", Slot: "svc"}); err != nil || rec.last().Header.Get("Authorization") != "Bearer "+oldSecret {
		t.Fatalf("original slot: %v", err)
	}
	// The recreated slot (same name, new immutable ID) does not inherit the
	// old grant left in the session's list.
	e.store.remove(old.ID)
	fresh := e.slot(wshttpauth.Slot{ID: "slt_new", Name: "svc", TargetURL: "https://svc.example/", Visibility: wshttpauth.ExplicitGrant}, curlManagedValue(newSecret))
	before := rec.count()
	for _, req := range []CurlRequest{{URL: "https://svc.example/x", Slot: "svc"}, {URL: "https://svc.example/x"}, {URL: "https://svc.example/x", Slot: old.ID}} {
		if err := run(req); err == nil || rec.count() != before {
			t.Fatalf("recreated slot without grant (selector %q): %v", req.Slot, err)
		}
	}
	e.grants.set(fresh.ID, true)
	if err := run(CurlRequest{URL: "https://svc.example/x", Slot: "svc"}); err != nil || rec.last().Header.Get("Authorization") != "Bearer "+newSecret {
		t.Fatalf("recreated slot: %v", err)
	}
}

func TestCurlManagedGuardedTransport(t *testing.T) {
	e := newCurlManagedEnv(t)
	secret, clientSecret := httpAuthSecret(t, ""), httpAuthSecret(t, "")
	e.slot(wshttpauth.Slot{ID: "slt_loc", Name: "loc", TargetURL: "http://localhost:3000/", AllowHTTPPlaintext: true}, curlManagedValue(secret))
	e.slot(wshttpauth.Slot{ID: "slt_cc", Name: "machine", TargetURL: "http://localhost:4000/api/", AllowHTTPPlaintext: true, Method: wshttpauth.ClientCredentials,
		TokenEndpoint: "http://localhost:4000/token", ClientID: "svc"}, wshttpauth.Material{ClientSecret: wscred.NewSecret(clientSecret)})
	e.slot(wshttpauth.Slot{ID: "slt_lan", Name: "lan", TargetURL: "http://192.168.50.10:8080/", AllowHTTPPlaintext: true}, curlManagedValue(secret))
	var localAnswers atomic.Value
	d := &curlManagedDialer{answer: func(host string) []netip.Addr {
		switch host {
		case "localhost":
			return localAnswers.Load().([]netip.Addr)
		case "proxy.example":
			return curlManagedAddrs("192.0.2.20")
		}
		return curlManagedAddrs("192.0.2.30")
	}}
	n := d.network(&url.URL{Scheme: "http", Host: "proxy.example:3128"})
	run := func(raw string) ([]string, error) {
		t.Helper()
		out, audit, err := e.run(CurlRequest{URL: raw}, n)
		curlManagedNoLeak(t, out, audit, err, secret, clientSecret)
		return d.reset(), err
	}
	same := func(a []string, b ...string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

	// Managed localhost (request and OAuth token endpoint) resolves only to
	// loopback answers; unmanaged localhost keeps its baseline.
	localAnswers.Store(curlManagedAddrs("192.0.2.7"))
	for _, raw := range []string{"http://localhost:3000/x", "http://localhost:4000/api/x"} {
		if dials, err := run(raw); err == nil || len(dials) != 0 || !strings.Contains(err.Error(), "[slt_") {
			t.Fatalf("%s with a public answer: %v %v", raw, err, dials)
		}
	}
	if dials, err := run("http://localhost:3001/x"); err == nil || !same(dials, "192.0.2.7:3001") {
		t.Fatalf("unmanaged localhost baseline: %v %v", err, dials)
	}
	localAnswers.Store(curlManagedAddrs("192.0.2.7", "127.0.0.1"))
	if dials, err := run("http://localhost:3000/x"); err == nil || !same(dials, "127.0.0.1:3000") || !strings.Contains(err.Error(), "[slt_loc]") {
		t.Fatalf("mixed answers: %v %v", err, dials)
	}
	if dials, err := run("http://localhost:4000/api/x"); err == nil || !same(dials, "127.0.0.1:4000") || !strings.Contains(err.Error(), "[slt_cc]") {
		t.Fatalf("token endpoint mixed answers: %v %v", err, dials)
	}

	// A plaintext managed request never crosses a proxy; unmanaged traffic
	// still uses it.
	dials, err := run("http://192.168.50.10:8080/x")
	if err == nil || !same(dials, "192.168.50.10:8080") {
		t.Fatalf("plaintext managed: %v %v", err, dials)
	}
	d.proxied.Store(0)
	out, audit, err := e.run(CurlRequest{URL: "http://plain.example/x"}, n)
	curlManagedNoLeak(t, out, audit, err, secret)
	proxied := d.proxied.Load()
	if dials := d.reset(); err == nil || proxied == 0 || !same(dials, "192.0.2.20:3128") {
		t.Fatalf("unmanaged proxy: %v %v", err, dials)
	}
	out, audit, err = e.run(CurlRequest{URL: "http://192.168.50.10:8080/x"}, n)
	curlManagedNoLeak(t, out, audit, err, secret)
	if proxied := d.proxied.Load(); proxied != 0 {
		t.Fatal("a plaintext managed request consulted the proxy")
	}
	d.reset()

	// CONNECT cannot reach a managed destination; unmanaged CONNECT is as before.
	rec := &curlManagedRecorder{}
	before := rec.count()
	out, audit, err = e.run(CurlRequest{URL: "http://localhost:3000/x", Method: http.MethodConnect}, rec.network())
	curlManagedNoLeak(t, out, audit, err, secret)
	if err == nil || rec.count() != before || !strings.Contains(err.Error(), "CONNECT") || !strings.Contains(err.Error(), "[slt_loc]") {
		t.Fatalf("managed CONNECT: %v", err)
	}
	out, audit, err = e.run(CurlRequest{URL: "https://other.example/", Method: http.MethodConnect}, rec.network())
	curlManagedNoLeak(t, out, audit, err, secret)
	if err != nil || rec.count() != before+1 || rec.last().Method != http.MethodConnect {
		t.Fatalf("unmanaged CONNECT: %v", err)
	}
}

func TestCurlManagedFailureRedaction(t *testing.T) {
	e := newCurlManagedEnv(t)
	secret := httpAuthSecret(t, "+/=&")
	e.slot(wshttpauth.Slot{ID: "slt_api", Name: "api", TargetURL: "https://api.example.com/v1"}, curlManagedValue(secret))
	rec := &curlManagedRecorder{}
	n := rec.network()
	run := func(reply func(*http.Request) (*http.Response, error)) (CurlResponse, error) {
		t.Helper()
		rec.setReply(reply)
		out, audit, err := e.run(CurlRequest{URL: "https://api.example.com/v1/x"}, n)
		curlManagedNoLeak(t, out, audit, err, secret, "Bearer "+secret)
		return out, err
	}

	// Transport and body-read failures quoting the credential name the
	// slot without the credential.
	if _, err := run(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("upstream rejected " + r.Header.Get("Authorization"))
	}); err == nil || !strings.Contains(err.Error(), `"api" [slt_api]`) {
		t.Fatalf("transport failure: %v", err)
	}
	if _, err := run(func(r *http.Request) (*http.Response, error) {
		resp := curlTestResponse(http.StatusOK, "")
		resp.Body = httpAuthFailingBody{value: r.Header.Get("Authorization")}
		return resp, nil
	}); err == nil || !strings.Contains(err.Error(), "[slt_api]") {
		t.Fatalf("body read failure: %v", err)
	}

	// An error response reflecting raw, escaped, and token forms in its
	// headers and body keeps its envelope without them.
	out, err := run(func(r *http.Request) (*http.Response, error) {
		raw, _ := json.Marshal(r.Header.Get("Authorization"))
		resp := curlTestResponse(http.StatusUnauthorized, `{"error":"bad key `+secret+`","echo":`+string(raw)+`,"q":"`+url.QueryEscape(secret)+`"}`)
		resp.Header.Set("WWW-Authenticate", `Bearer error="`+secret+`"`)
		resp.Header.Set("X-Debug", r.Header.Get("Authorization"))
		resp.Header.Set("Location", "https://api.example.com/v1/login?next="+url.QueryEscape(secret))
		return resp, nil
	})
	if err != nil || out.Status != http.StatusUnauthorized || out.StatusText != http.StatusText(http.StatusUnauthorized) || !strings.Contains(out.Body, `"error"`) {
		t.Fatalf("error response: %v (status %d)", err, out.Status)
	}
}

func TestCurlManagedDownloadsAndMedia(t *testing.T) {
	e := newCurlManagedEnv(t)
	secret := httpAuthSecret(t, "")
	e.slot(wshttpauth.Slot{ID: "slt_api", Name: "api", TargetURL: "https://api.example.com/v1"}, curlManagedValue(secret))
	rec := &curlManagedRecorder{}
	n := rec.network()
	absent := func(name string) bool {
		_, err := os.Stat(filepath.Join(e.root, name))
		return os.IsNotExist(err)
	}

	// A download carrying the credential across one-byte chunks is refused
	// and never published.
	rec.setReply(func(*http.Request) (*http.Response, error) {
		resp := curlTestResponse(http.StatusOK, "")
		resp.Header.Set("Content-Type", "application/octet-stream")
		resp.Body = io.NopCloser(curlChunks([]byte("lead-"+secret+"-tail"), 1))
		return resp, nil
	})
	out, audit, err := e.run(CurlRequest{URL: "https://api.example.com/v1/file", OutputPath: "dl.bin"}, n)
	curlManagedNoLeak(t, out, audit, err, secret)
	if err == nil || !strings.Contains(err.Error(), "refusing to save a response containing the managed credential") ||
		!strings.Contains(err.Error(), "[slt_api]") || out.OutputPath != "" || !absent("dl.bin") {
		t.Fatalf("download: %v", err)
	}

	// Decoded media spelling the credential is refused too.
	rec.setReply(func(*http.Request) (*http.Response, error) {
		return curlTestResponse(http.StatusOK, `{"data":"`+base64.StdEncoding.EncodeToString([]byte(secret))+`"}`), nil
	})
	out, audit, err = e.run(CurlRequest{URL: "https://api.example.com/v1/media", OutputPath: "m.bin", ExtractBase64Path: "data"}, n)
	curlManagedNoLeak(t, out, audit, err, secret)
	if err == nil || out.OutputPath != "" || !absent("m.bin") {
		t.Fatalf("decoded media: %v", err)
	}

	// An inline credential straddling the inline cap is masked before the
	// body is truncated, so no prefix of it survives.
	rec.setReply(func(*http.Request) (*http.Response, error) {
		resp := curlTestResponse(http.StatusOK, strings.Repeat("a", curlInlineCap-10)+secret+strings.Repeat("b", 64))
		resp.Header.Set("Content-Type", "text/plain")
		return resp, nil
	})
	out, audit, err = e.run(CurlRequest{URL: "https://api.example.com/v1/text"}, n)
	curlManagedNoLeak(t, out, audit, err, secret)
	if err != nil || !out.Truncated || len(out.Body) > curlInlineCap || httpAuthLeaks([]string{secret[:10]}, out.Body) {
		t.Fatalf("inline straddle: %v (truncated %v)", err, out.Truncated)
	}
}
