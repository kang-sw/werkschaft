package wsdashboard

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
)

// httpAuthTestStore is an in-memory httpAuthStore with the sealed store's
// generation, pending-deletion, and Rotate compare-and-swap semantics, so
// no test touches a keyring or host identity.
type httpAuthTestStore struct {
	mu       sync.Mutex
	slots    map[string]*httpAuthTestEntry
	deleting string
	listErr  error
	rotates  atomic.Int64
}

type httpAuthTestEntry struct {
	slot wshttpauth.Slot
	m    wshttpauth.Material
	gen  uint64
}

func newHTTPAuthTestStore() *httpAuthTestStore {
	return &httpAuthTestStore{slots: map[string]*httpAuthTestEntry{}}
}

// httpAuthTestLinkedID is the ordinary ID of the slot link stores.
const httpAuthTestLinkedID = "slt_linked"

// link stores the slot an owner's opt-in link creates: it covers all of
// openrouter.ai, has the openrouter alias and holds no secret. Change the
// returned slot and put it to store another one or an edit.
func (s *httpAuthTestStore) link(visibility string) wshttpauth.Slot {
	return s.put(wshttpauth.Slot{ID: httpAuthTestLinkedID, Name: "openrouter", Alias: "openrouter", TargetURL: "https://openrouter.ai/",
		Visibility: visibility, Method: wshttpauth.Bearer, Linked: true}, wshttpauth.Material{})
}

// put stores slot (a fresh generation each call) and returns it.
func (s *httpAuthTestStore) put(slot wshttpauth.Slot, m wshttpauth.Material) wshttpauth.Slot {
	s.mu.Lock()
	defer s.mu.Unlock()
	gen := uint64(1)
	if old := s.slots[slot.ID]; old != nil {
		gen = old.gen + 1
	}
	s.slots[slot.ID] = &httpAuthTestEntry{slot: slot, m: m, gen: gen}
	return slot
}

// remove deletes a slot the way a completed Store.Delete does (the session
// grant purge is the caller's concern).
func (s *httpAuthTestStore) remove(id string) {
	s.mu.Lock()
	delete(s.slots, id)
	s.mu.Unlock()
}

func (s *httpAuthTestStore) setDeleting(id string) {
	s.mu.Lock()
	s.deleting = id
	s.mu.Unlock()
}

func (s *httpAuthTestStore) List() ([]wshttpauth.Slot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	var stored []wshttpauth.Slot
	for _, e := range s.slots {
		stored = append(stored, e.slot)
	}
	sort.Slice(stored, func(i, j int) bool { return stored[i].ID < stored[j].ID })
	return stored, nil
}

func (s *httpAuthTestStore) Lookup(id string) (wshttpauth.Slot, wshttpauth.Material, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.slots[id]
	if e == nil {
		return wshttpauth.Slot{}, wshttpauth.Material{}, 0, wshttpauth.ErrNotFound
	}
	if e.slot.Method == wshttpauth.Bearer && !e.slot.Linked && e.m.Value.IsZero() {
		return e.slot, wshttpauth.Material{}, e.gen, wshttpauth.ErrNoSecret
	}
	return e.slot, e.m, e.gen, nil
}

func (s *httpAuthTestStore) Grantable(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slots[id] != nil && s.deleting != id
}

func (s *httpAuthTestStore) Rotate(id string, generation uint64, access, refresh wscred.Secret, expires time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.slots[id]
	if e == nil {
		return wshttpauth.ErrNotFound
	}
	if e.gen != generation {
		return wshttpauth.ErrStale
	}
	s.rotates.Add(1)
	m := e.m
	m.AccessToken = access
	if !refresh.IsZero() {
		m.RefreshToken = refresh
	}
	slot := e.slot
	slot.ExpiresAt = expires.UTC()
	s.slots[id] = &httpAuthTestEntry{slot: slot, m: m, gen: e.gen + 1}
	return nil
}

// httpAuthSecret returns a fresh runtime-generated secret; extra appends
// characters that need escaping. No fixture secret value exists.
func httpAuthSecret(t *testing.T, extra string) string {
	t.Helper()
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return "syn" + hex.EncodeToString(b[:]) + extra
}

// httpAuthClock is a settable fake clock.
type httpAuthClock struct{ ns atomic.Int64 }

func newHTTPAuthClock() *httpAuthClock {
	c := &httpAuthClock{}
	c.ns.Store(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC).UnixNano())
	return c
}
func (c *httpAuthClock) now() time.Time          { return time.Unix(0, c.ns.Load()).UTC() }
func (c *httpAuthClock) advance(d time.Duration) { c.ns.Add(int64(d)) }

// httpAuthGrants is a live, mutable session grant list.
type httpAuthGrants struct {
	mu  sync.Mutex
	ids map[string]bool
}

func (g *httpAuthGrants) set(id string, on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ids == nil {
		g.ids = map[string]bool{}
	}
	g.ids[id] = on
}

func (g *httpAuthGrants) granted(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.ids[id]
}

func httpAuthSession(g *httpAuthGrants, live *atomic.Bool) CurlSession {
	return CurlSession{Granted: g.granted, ManagedAllowed: func() bool { return true }, Authorize: func() error {
		if live != nil && !live.Load() {
			return errors.New("revoked")
		}
		return nil
	}}
}

func httpAuthURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func httpAuthFixtureSlots(store *httpAuthTestStore, t *testing.T) (shared, explicit, local, aliased wshttpauth.Slot) {
	shared = store.put(wshttpauth.Slot{ID: "slt_a", Name: "shared", TargetURL: "https://api.example.com/v1", Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Bearer},
		wshttpauth.Material{Value: wscred.NewSecret(httpAuthSecret(t, ""))})
	explicit = store.put(wshttpauth.Slot{ID: "slt_b", Name: "private", TargetURL: "https://api.example.com/v1", Visibility: wshttpauth.ExplicitGrant, Method: wshttpauth.Header, Field: "X-Api-Key"},
		wshttpauth.Material{Value: wscred.NewSecret(httpAuthSecret(t, ""))})
	local = store.put(wshttpauth.Slot{ID: "slt_c", Name: "local", TargetURL: "http://127.0.0.1:3000/", AllowHTTPPlaintext: true, Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Query, Field: "api_key"},
		wshttpauth.Material{Value: wscred.NewSecret(httpAuthSecret(t, ""))})
	aliased = store.put(wshttpauth.Slot{ID: "slt_d", Name: "jira", Alias: "jira", TargetURL: "https://jira.example.com/rest", Visibility: wshttpauth.ExplicitGrant, Method: wshttpauth.Basic},
		wshttpauth.Material{Username: wscred.NewSecret("bot"), Password: wscred.NewSecret(httpAuthSecret(t, ""))})
	return
}

func TestHTTPAuthResolveScopeAndSelection(t *testing.T) {
	store := newHTTPAuthTestStore()
	shared, explicit, local, aliased := httpAuthFixtureSlots(store, t)
	a := newHTTPAuth(store, nil, 8123, curlTestNetwork(), nil)
	grants := &httpAuthGrants{}
	session := httpAuthSession(grants, nil)
	resolve := func(raw, slot string) (*url.URL, *httpAuthTarget, error) {
		return a.resolveSession(httpAuthURL(t, raw), slot, session)
	}
	want := func(raw, slot, id string) {
		t.Helper()
		_, target, err := resolve(raw, slot)
		if err != nil || target == nil || target.Slot().ID != id {
			t.Fatalf("%s (slot %q): target %v, %v; want %s", raw, slot, target, err, id)
		}
	}
	wantErr := func(raw, slot, contains string) {
		t.Helper()
		_, target, err := resolve(raw, slot)
		if err == nil || target != nil || !strings.Contains(err.Error(), contains) {
			t.Fatalf("%s (slot %q): %v, want error containing %q", raw, slot, err, contains)
		}
	}
	unmanaged := func(raw string) {
		t.Helper()
		u, target, err := resolve(raw, "")
		if err != nil || target != nil || u.String() != raw {
			t.Fatalf("%s: %v %v %v, want unmanaged", raw, u, target, err)
		}
	}

	// Only the default-shared slot is usable until the explicit one is granted.
	want("https://api.example.com/v1/users", "", shared.ID)
	wantErr("https://api.example.com/v1/users", "private", "not granted")
	grants.set(explicit.ID, true)
	wantErr("https://api.example.com/v1/users", "", "several HTTP auth slots")
	want("https://api.example.com/v1/users", "private", explicit.ID)
	want("https://api.example.com/v1/users", explicit.ID, explicit.ID)
	want("https://API.example.com:443/v1", shared.Name, shared.ID)
	wantErr("https://api.example.com/v1/users", "jira", "does not match this target")
	wantErr("https://other.example/", "shared", "no slot does")

	// Exact scheme, host, effective port, and path prefix.
	unmanaged("https://api.example.com/v2/x")
	unmanaged("https://other.example/v1")
	unmanaged("http://127.0.0.1:8080/x")
	want("http://127.0.0.1:3000/x", "", local.ID)
	want("http://[::ffff:127.0.0.1]:3000/x", "", local.ID)
	unmanaged("https://127.0.0.1:3000/x")

	// A managed host refuses unsafe paths and plaintext downgrades instead
	// of sending them unauthenticated.
	for _, raw := range []string{"https://api.example.com/v1/%252e%252e/admin", "https://api.example.com/v1/%25%32%65%25%32%65/x", "https://api.example.com//v1", "https://api.example.com/v2/%2e%2e/v1"} {
		_, _, err := resolve(raw, "")
		if !errors.Is(err, errHTTPAuthUnsafePath) {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	if _, _, err := resolve("http://api.example.com/v1/x", ""); !errors.Is(err, errHTTPAuthDowngrade) {
		t.Fatalf("downgrade: %v", err)
	}

	// Aliases canonicalize to their slot, keep its scheme and port, and
	// stay subject to the grant.
	wantErr("https://jira/rest/api", "", "not granted")
	grants.set(aliased.ID, true)
	u, target, err := resolve("https://jira/rest/api?x=1", "")
	if err != nil || target == nil || target.Slot().ID != aliased.ID || u.String() != "https://jira.example.com/rest/api?x=1" {
		t.Fatalf("alias: %v %v %v", u, target, err)
	}
	wantErr("http://jira/rest/api", "", "requires https")
	wantErr("https://jira:8443/rest/api", "", "requires https")
	wantErr("https://jira/other", "", "outside slot")
	wantErr("https://jira/rest/api", "shared", "does not name the alias")

	// A linked OpenRouter slot and its alias.
	linked := store.link(wshttpauth.DefaultShared)
	want("https://openrouter.ai/api/v1/chat/completions", "", linked.ID)
	u, target, err = resolve("https://openrouter/api/v1/models", "")
	if err != nil || target == nil || target.Slot().ID != linked.ID || u.Host != "openrouter.ai" {
		t.Fatalf("linked alias: %v %v %v", u, target, err)
	}
	if _, _, err := resolve("http://openrouter.ai/api", ""); !errors.Is(err, errHTTPAuthDowngrade) {
		t.Fatalf("linked downgrade: %v", err)
	}

	// An unreadable store or a missing service fails every request closed.
	store.listErr = errors.New("sealed file unreadable")
	if _, _, err := resolve("https://other.example/", ""); !errors.Is(err, errHTTPAuthUnavailable) {
		t.Fatalf("unreadable store: %v", err)
	}
	if !a.managedDestination(httpAuthURL(t, "https://other.example/")) {
		t.Fatal("unreadable store judged unmanaged")
	}
	store.listErr = nil
	var nilAuth *HTTPAuth
	if _, _, err := nilAuth.resolveSession(httpAuthURL(t, "https://other.example/"), "", session); !errors.Is(err, errHTTPAuthUnavailable) {
		t.Fatalf("nil service: %v", err)
	}
	if _, _, err := a.resolveSession(httpAuthURL(t, "https://api.example.com/v1"), "", CurlSession{Granted: grants.granted, ManagedAllowed: session.ManagedAllowed}); err == nil || errors.Is(err, errHTTPAuthLeadOnly) {
		t.Fatal("session without an authorizer resolved")
	}

	// managedDestination covers every stored host and alias, for the
	// unmanaged-redirect refusal.
	for raw, managed := range map[string]bool{
		"https://api.example.com/v9": true, "http://127.0.0.1:3000/": true, "https://jira/x": true,
		"https://openrouter.ai/": true, "https://other.example/": false,
	} {
		if got := a.managedDestination(httpAuthURL(t, raw)); got != managed {
			t.Fatalf("managedDestination(%s) = %v", raw, got)
		}
	}
}

func TestHTTPAuthPinRevalidation(t *testing.T) {
	store := newHTTPAuthTestStore()
	_, explicit, _, _ := httpAuthFixtureSlots(store, t)
	a := newHTTPAuth(store, nil, 8123, curlTestNetwork(), nil)
	grants := &httpAuthGrants{}
	grants.set(explicit.ID, true)
	var live atomic.Bool
	live.Store(true)
	resolve := func() *httpAuthTarget {
		t.Helper()
		_, target, err := a.resolveSession(httpAuthURL(t, "https://api.example.com/v1/x"), explicit.ID, httpAuthSession(grants, &live))
		if err != nil || target == nil || target.authorize() != nil {
			t.Fatalf("resolve: %v %v", target, err)
		}
		return target
	}

	target := resolve()
	grants.set(explicit.ID, false)
	if err := target.authorize(); err == nil || !strings.Contains(err.Error(), "not granted") {
		t.Fatalf("revoked grant: %v", err)
	}
	if _, err := target.Credential(context.Background()); err == nil {
		t.Fatal("credential read after revoked grant")
	}
	grants.set(explicit.ID, true)

	target = resolve()
	live.Store(false)
	if err := target.authorize(); err == nil {
		t.Fatal("session gate closed but pin admitted")
	}
	live.Store(true)

	target = resolve()
	store.setDeleting(explicit.ID)
	if err := target.authorize(); !errors.Is(err, errHTTPAuthChanged) {
		t.Fatalf("pending deletion: %v", err)
	}
	store.setDeleting("")

	// Any edit bumps the generation; a non-rotatable slot never adopts it.
	target = resolve()
	_, m, _, _ := store.Lookup(explicit.ID)
	store.put(explicit, wshttpauth.Material{Value: wscred.NewSecret(httpAuthSecret(t, ""))})
	if err := target.authorize(); !errors.Is(err, errHTTPAuthChanged) {
		t.Fatalf("edited slot: %v", err)
	}
	if _, err := target.Credential(context.Background()); !errors.Is(err, errHTTPAuthChanged) {
		t.Fatalf("edited slot credential: %v", err)
	}

	// A visibility change re-binds the slot.
	target = resolve()
	shared := explicit
	shared.Visibility = wshttpauth.DefaultShared
	store.put(shared, m)
	if err := target.authorize(); !errors.Is(err, errHTTPAuthChanged) {
		t.Fatalf("visibility change: %v", err)
	}
}

func TestHTTPAuthInjectionAllMethods(t *testing.T) {
	store := newHTTPAuthTestStore()
	source := &curlTestSource{secret: httpAuthSecret(t, "")}
	a := newHTTPAuth(store, source, 8123, curlTestNetwork(), nil)
	value := httpAuthSecret(t, "+/=&")
	user, pass := "svc", httpAuthSecret(t, ":+")
	payload := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
	for _, tc := range []struct {
		slot         wshttpauth.Slot
		m            wshttpauth.Material
		header, want string
		query        string
		masks        []string
	}{
		{wshttpauth.Slot{ID: "slt_bearer", Name: "b", Method: wshttpauth.Bearer}, wshttpauth.Material{Value: wscred.NewSecret(value)},
			"Authorization", "Bearer " + value, "", []string{value, "Bearer " + value, url.QueryEscape(value)}},
		{wshttpauth.Slot{ID: "slt_header", Name: "h", Method: wshttpauth.Header, Field: "private-token"}, wshttpauth.Material{Value: wscred.NewSecret(value)},
			"Private-Token", value, "", []string{value, url.PathEscape(value)}},
		{wshttpauth.Slot{ID: "slt_prefix", Name: "p", Method: wshttpauth.Header, Field: "X-Api-Key", Prefix: "Token "}, wshttpauth.Material{Value: wscred.NewSecret(value)},
			"X-Api-Key", "Token " + value, "", []string{value, "Token " + value}},
		{wshttpauth.Slot{ID: "slt_basic", Name: "ba", Method: wshttpauth.Basic}, wshttpauth.Material{Username: wscred.NewSecret(user), Password: wscred.NewSecret(pass)},
			"Authorization", "Basic " + payload, "", []string{payload, pass, user + ":" + pass, "Basic " + payload}},
		{wshttpauth.Slot{ID: "slt_query", Name: "q", Method: wshttpauth.Query, Field: "api_key"}, wshttpauth.Material{Value: wscred.NewSecret(value)},
			"", "", "api_key", []string{value, url.QueryEscape(value)}},
		{wshttpauth.Slot{ID: "slt_device", Name: "d", Method: wshttpauth.Device}, wshttpauth.Material{AccessToken: wscred.NewSecret(value)},
			"Authorization", "Bearer " + value, "", []string{value}},
	} {
		t.Run(tc.slot.Method+tc.slot.Prefix, func(t *testing.T) {
			tc.slot.TargetURL, tc.slot.Visibility = "https://"+tc.slot.Name+".example/", wshttpauth.DefaultShared
			store.put(tc.slot, tc.m)
			_, target, err := a.resolveSession(httpAuthURL(t, tc.slot.TargetURL+"x?keep=1"), "", httpAuthSession(&httpAuthGrants{}, nil))
			if err != nil || target == nil {
				t.Fatalf("resolve: %v", err)
			}
			cred, err := target.Credential(context.Background())
			if err != nil {
				t.Fatalf("credential: %v", err)
			}
			req, _ := http.NewRequest(http.MethodGet, tc.slot.TargetURL+"x?keep=1", nil)
			req.Header["authorization"] = []string{"stale"} // a non-canonical casing variant is replaced
			if tc.header != "" && tc.header != "Authorization" {
				delete(req.Header, "authorization")
				req.Header[strings.ToLower(tc.header)] = []string{"stale"}
			}
			cred.Apply(req)
			if tc.header != "" {
				n := 0
				for key := range req.Header {
					if strings.EqualFold(key, tc.header) {
						n++
					}
				}
				if n != 1 || req.Header.Get(tc.header) != tc.want {
					t.Fatal("header injection mismatch")
				}
			} else if got := req.URL.Query(); got.Get(tc.query) != value || got.Get("keep") != "1" {
				t.Fatal("query injection mismatch")
			}
			masks := cred.Masks()
			for _, m := range tc.masks {
				found := false
				for _, have := range masks {
					found = found || have == m
				}
				if !found {
					t.Fatal("a secret form is missing from the masks")
				}
			}
			for _, have := range masks {
				if have == user {
					t.Fatal("the Basic username is masked as a secret")
				}
			}
		})
	}

	// A linked OpenRouter slot reads the account key as an agent session for
	// ws/curl and fails closed when it is unavailable.
	store.link(wshttpauth.DefaultShared)
	_, target, err := a.resolveSession(httpAuthURL(t, "https://openrouter.ai/api/v1/models"), "", httpAuthSession(&httpAuthGrants{}, nil))
	if err != nil {
		t.Fatal(err)
	}
	cred, err := target.Credential(context.Background())
	if err != nil || cred.header != "Authorization" || cred.value != "Bearer "+source.secret || !source.request.AgentSession || source.request.Provider != wscred.ProviderOpenRouter {
		t.Fatalf("linked credential: %v", err)
	}
	source.err = wscred.ErrNotConfigured
	if _, err := target.Credential(context.Background()); err == nil || !strings.Contains(err.Error(), "Settings Account") {
		t.Fatalf("unconfigured linked slot: %v", err)
	}
	if _, err := newHTTPAuth(store, nil, 8123, curlTestNetwork(), nil).Resolve(httpAuthURL(t, "https://openrouter.ai/"), ""); err != nil {
		t.Fatalf("trusted resolve: %v", err)
	}
}

func TestHTTPAuthCallerCollision(t *testing.T) {
	store := newHTTPAuthTestStore()
	a := newHTTPAuth(store, nil, 8123, curlTestNetwork(), nil)
	for _, tc := range []struct {
		slot   wshttpauth.Slot
		header http.Header
		query  string
		ok     bool
	}{
		{wshttpauth.Slot{Method: wshttpauth.Bearer}, http.Header{"authorization": {"x"}}, "", false},
		{wshttpauth.Slot{Method: wshttpauth.Basic}, http.Header{"AUTHORIZATION": {"x"}}, "", false},
		{wshttpauth.Slot{Method: wshttpauth.ClientCredentials}, http.Header{"Authorization": {"x"}}, "", false},
		{wshttpauth.Slot{Method: wshttpauth.Header, Field: "X-Api-Key"}, http.Header{"x-api-key": {"x"}}, "", false},
		{wshttpauth.Slot{Method: wshttpauth.Header, Field: "X-Api-Key"}, http.Header{"Authorization": {"x"}}, "", true},
		{wshttpauth.Slot{Method: wshttpauth.Query, Field: "api_key"}, nil, "API_KEY=x", false},
		{wshttpauth.Slot{Method: wshttpauth.Query, Field: "api_key"}, nil, "api%5Fkey=x", false},
		{wshttpauth.Slot{Method: wshttpauth.Query, Field: "api_key"}, nil, "a=1;api_key=x", false},
		{wshttpauth.Slot{Method: wshttpauth.Query, Field: "api_key"}, http.Header{"Authorization": {"x"}}, "page=2", true},
		{wshttpauth.Slot{Method: wshttpauth.Bearer}, http.Header{"X-Other": {"x"}}, "api_key=x", true},
	} {
		target := &httpAuthTarget{a: a, slot: tc.slot}
		err := target.CheckCaller(tc.header, tc.query)
		if (err == nil) != tc.ok {
			t.Fatalf("%s %v %q: %v", tc.slot.Method, tc.header, tc.query, err)
		}
		if err != nil && strings.Contains(err.Error(), "=x") {
			t.Fatal("caller value reflected")
		}
	}
}

// httpAuthTestRunner records the optional runner seam.
type httpAuthTestRunner struct {
	validator func(string) bool
	purged    []string
}

func (r *httpAuthTestRunner) SetCurlSlotValidator(v func(string) bool) { r.validator = v }
func (r *httpAuthTestRunner) PurgeCurlSlot(id string) error {
	r.purged = append(r.purged, id)
	return nil
}

func TestHTTPAuthDaemonWiring(t *testing.T) {
	dir := t.TempDir()
	if newDaemonHTTPAuth("", 8123, nil, nil) != nil || newDaemonHTTPAuth(dir, 0, nil, nil) != nil {
		t.Fatal("service built without a state directory or port")
	}
	if (&Daemon{}).HTTPAuth() != nil {
		t.Fatal("bare daemon has an HTTP auth service")
	}
	runner := &httpAuthTestRunner{}
	a := newDaemonHTTPAuth(dir, 8123, nil, runner)
	if a == nil || runner.validator == nil || a.selfPort != 8123 {
		t.Fatal("runner seam not bound")
	}
	store, ok := a.store.(*wshttpauth.Store)
	if !ok || store.Path() != filepath.Join(dir, "auth", wshttpauth.FileName) {
		t.Fatal("store is not the daemon's auth directory file")
	}
	if runner.validator(wshttpauth.LinkedOpenRouterID) || runner.validator("slt_missing") {
		t.Fatal("validator admitted a missing slot")
	}
	// Without a runner, Delete has no purge and refuses.
	if err := newDaemonHTTPAuth(dir, 8123, nil, struct{}{}).store.(*wshttpauth.Store).Delete("slt_x"); err == nil {
		t.Fatal("delete without a grant purge succeeded")
	}

	// The validator admits only present, explicit-grant, not-deleting slots.
	mem := newHTTPAuthTestStore()
	shared, explicit, _, _ := httpAuthFixtureSlots(mem, t)
	linked := mem.link(wshttpauth.ExplicitGrant)
	v := newHTTPAuth(mem, nil, 8123, curlTestNetwork(), nil).explicitGrantable
	if !v(explicit.ID) || !v(linked.ID) || v(shared.ID) || v(wshttpauth.LinkedOpenRouterID) || v("slt_none") {
		t.Fatal("validator tiers")
	}
	mem.setDeleting(explicit.ID)
	if v(explicit.ID) {
		t.Fatal("validator admitted a slot pending deletion")
	}
	var nilAuth *HTTPAuth
	if nilAuth.explicitGrantable(explicit.ID) {
		t.Fatal("nil service admitted a grant")
	}
}

func TestHTTPAuthLinkedProviderScope(t *testing.T) {
	store := newHTTPAuthTestStore()
	linked := store.link(wshttpauth.DefaultShared)
	a := newHTTPAuth(store, nil, 8123, curlTestNetwork(), nil)
	session := httpAuthSession(&httpAuthGrants{}, nil)
	resolve := func(raw string) (*httpAuthTarget, error) {
		_, target, err := a.resolveSession(httpAuthURL(t, raw), "", session)
		return target, err
	}
	// The linked provider host is refused off its own scheme and port, even
	// with no slot on that port, and never passes through unauthenticated.
	for _, raw := range []string{"https://openrouter.ai:444/api", "https://openrouter.ai:8443/", "https://OPENROUTER.AI:444/x"} {
		target, err := resolve(raw)
		if err == nil || target != nil || !strings.Contains(err.Error(), "requires HTTPS on port 443") ||
			!strings.Contains(err.Error(), `"openrouter" [slt_linked] at /`) {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	if _, err := resolve("http://openrouter.ai/api"); !errors.Is(err, errHTTPAuthDowngrade) {
		t.Fatalf("linked downgrade: %v", err)
	}
	if target, err := resolve("https://openrouter.ai:443/api"); err != nil || target == nil || target.Slot().ID != linked.ID {
		t.Fatalf("linked effective port: %v", err)
	}
	// A stored slot governing the other port is used instead.
	other := store.put(wshttpauth.Slot{ID: "slt_or", Name: "mirror", TargetURL: "https://openrouter.ai:444/", Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Bearer},
		wshttpauth.Material{Value: wscred.NewSecret(httpAuthSecret(t, ""))})
	if target, err := resolve("https://openrouter.ai:444/api"); err != nil || target == nil || target.Slot().ID != other.ID {
		t.Fatalf("stored slot on the linked host: %v", err)
	}
	// The linked credential's fail-closed errors name the slot.
	var source curlTestSource
	source.err = wscred.ErrNotConfigured
	b := newHTTPAuth(store, &source, 8123, curlTestNetwork(), nil)
	_, target, err := b.resolveSession(httpAuthURL(t, "https://openrouter.ai/api"), "", session)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := target.Credential(context.Background()); err == nil || !strings.Contains(err.Error(), `"openrouter" [slt_linked]`) ||
		!strings.Contains(err.Error(), "Settings Account") {
		t.Fatalf("unconfigured linked slot: %v", err)
	}
	_, target, _ = newHTTPAuth(store, nil, 8123, curlTestNetwork(), nil).resolveSession(httpAuthURL(t, "https://openrouter.ai/api"), "", session)
	if _, err := target.Credential(context.Background()); err == nil || !strings.Contains(err.Error(), "[slt_linked]") {
		t.Fatalf("missing provider source: %v", err)
	}
}

// A path outside every linked slot is refused with the slots' own paths, and
// follows an edit of the path in both directions.
func TestHTTPAuthLinkedPathScope(t *testing.T) {
	store := newHTTPAuthTestStore()
	a := newHTTPAuth(store, nil, 8123, curlTestNetwork(), nil)
	linked := store.link(wshttpauth.DefaultShared)
	resolve := func(raw string) error {
		_, target, err := a.resolveSession(httpAuthURL(t, raw), "", httpAuthSession(&httpAuthGrants{}, nil))
		if (target == nil) != (err != nil) {
			t.Fatalf("%s passed through unmanaged", raw)
		}
		return err
	}
	linked.TargetURL = "https://openrouter.ai/api/v1/models"
	store.put(linked, wshttpauth.Material{})
	for _, raw := range []string{"https://openrouter.ai/api/v1/chat", "https://openrouter/api/v1/chat"} {
		if err := resolve(raw); err == nil || !strings.Contains(err.Error(), "[slt_linked] at /api/v1/models") {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	if err := resolve("https://openrouter.ai/api/v1/models/x"); err != nil {
		t.Fatal(err)
	}
	linked.TargetURL = "https://openrouter.ai/api"
	store.put(linked, wshttpauth.Material{})
	if err := resolve("https://openrouter.ai/api/v1/chat"); err != nil {
		t.Fatalf("widened path: %v", err)
	}
}

// An ordinary slot the session lacks is never replaced by the account key,
// and a linked slot needs its own grant.
func TestHTTPAuthShadowingNeedsAGrant(t *testing.T) {
	store := newHTTPAuthTestStore()
	source := &curlTestSource{secret: httpAuthSecret(t, "")}
	a := newHTTPAuth(store, source, 8123, curlTestNetwork(), nil)
	own := store.put(wshttpauth.Slot{ID: "slt_own", Name: "own", TargetURL: "https://openrouter.ai/", Visibility: wshttpauth.ExplicitGrant, Method: wshttpauth.Bearer},
		wshttpauth.Material{Value: wscred.NewSecret(httpAuthSecret(t, ""))})
	grants := &httpAuthGrants{}
	resolve := func() (*httpAuthTarget, error) {
		_, target, err := a.resolveSession(httpAuthURL(t, "https://openrouter.ai/api"), "", httpAuthSession(grants, nil))
		return target, err
	}
	if target, err := resolve(); err == nil || target != nil || !strings.Contains(err.Error(), "not granted") || !strings.Contains(err.Error(), own.ID) {
		t.Fatalf("ungranted ordinary slot: %v %v", target, err)
	}
	linked := store.link(wshttpauth.ExplicitGrant)
	if target, err := resolve(); err == nil || target != nil || !strings.Contains(err.Error(), "not granted") {
		t.Fatalf("ungranted linked slot: %v %v", target, err)
	}
	grants.set(own.ID, true)
	if target, err := resolve(); err != nil || target.Slot().ID != own.ID {
		t.Fatalf("granted ordinary slot: %v", err)
	}
	grants.set(own.ID, false)
	grants.set(linked.ID, true)
	if target, err := resolve(); err != nil || target.Slot().ID != linked.ID {
		t.Fatalf("granted linked slot: %v", err)
	}
	if source.calls.Load() != 0 {
		t.Fatal("resolving read the account key")
	}
}

func TestHTTPAuthLinkedPinRevalidation(t *testing.T) {
	store := newHTTPAuthTestStore()
	source := &curlTestSource{secret: httpAuthSecret(t, "")}
	a := newHTTPAuth(store, source, 8123, curlTestNetwork(), nil)
	for name, change := range map[string]func(wshttpauth.Slot, *httpAuthGrants){
		"revoked":  func(s wshttpauth.Slot, g *httpAuthGrants) { g.set(s.ID, false) },
		"edited":   func(s wshttpauth.Slot, _ *httpAuthGrants) { store.put(s, wshttpauth.Material{}) },
		"deleting": func(s wshttpauth.Slot, _ *httpAuthGrants) { store.setDeleting(s.ID) },
		"deleted":  func(s wshttpauth.Slot, _ *httpAuthGrants) { store.remove(s.ID) },
	} {
		store.setDeleting("")
		linked, grants := store.link(wshttpauth.ExplicitGrant), &httpAuthGrants{}
		grants.set(linked.ID, true)
		_, target, err := a.resolveSession(httpAuthURL(t, "https://openrouter/api"), "", httpAuthSession(grants, nil))
		if err != nil || target.authorize() != nil || curlManagedProvider(target.Slot()) != "openrouter" {
			t.Fatalf("%s: resolve: %v", name, err)
		}
		change(linked, grants)
		if target.authorize() == nil {
			t.Fatalf("%s: the pin still holds", name)
		}
		if _, err := target.Credential(context.Background()); err == nil || source.calls.Load() != 0 {
			t.Fatalf("%s: account key read under a dead pin: %v", name, err)
		}
	}
}

// Without a slot for it, the former built-in alias is refused before any DNS
// lookup, in both request forms and for every kind of session. The real host
// stays an ordinary target.
func TestHTTPAuthOpenRouterUnregistered(t *testing.T) {
	store := newHTTPAuthTestStore()
	var lookups, sent atomic.Int64
	network := curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
		sent.Add(1)
		return nil, errors.New("unreachable")
	})
	lookup := network.lookup
	network.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
		lookups.Add(1)
		return lookup(ctx, host)
	}
	a := newHTTPAuth(store, &curlTestSource{}, 1, network, nil)
	lead := httpAuthSession(&httpAuthGrants{}, nil)
	child, asking := lead, lead
	child.ManagedAllowed = func() bool { return false }
	asking.ManagedAllowed = child.ManagedAllowed
	asking.RequestApproval = func(CurlApproval) (CurlApprovalResult, error) {
		t.Error("an approval was asked for")
		return CurlApprovalResult{}, nil
	}
	for name, session := range map[string]CurlSession{"lead": lead, "child": child, "asking child": asking} {
		for _, req := range []CurlRequest{
			{Domain: "openrouter", Path: "/api/v1/models"}, {URL: "https://openrouter/api/v1/models"}, {URL: "http://OpenRouter:8080/x"},
		} {
			_, _, err := runCurlAuth(context.Background(), session, req, a, 1, network)
			if err == nil || !strings.Contains(err.Error(), "Settings HTTP Auth") {
				t.Fatalf("%s %+v: %v", name, req, err)
			}
		}
		u, target, err := a.resolveSession(httpAuthURL(t, "https://openrouter.ai/api"), "", session)
		if err != nil || target != nil || u.Host != "openrouter.ai" {
			t.Fatalf("%s openrouter.ai: %v %v", name, target, err)
		}
	}
	if lookups.Load() != 0 || sent.Load() != 0 {
		t.Fatalf("refused requests made %d lookups and %d sends", lookups.Load(), sent.Load())
	}
	if !a.managedDestination(httpAuthURL(t, "https://OPENROUTER/x")) || a.managedDestination(httpAuthURL(t, "https://openrouter.ai/x")) {
		t.Fatal("redirect refusal does not follow the alias rule")
	}

	// A slot that targets a host of that name makes it an ordinary host.
	lan := store.put(wshttpauth.Slot{ID: "slt_lan", Name: "lan", TargetURL: "https://openrouter:8443/", Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Bearer},
		wshttpauth.Material{Value: wscred.NewSecret(httpAuthSecret(t, ""))})
	if _, target, err := a.resolveSession(httpAuthURL(t, "https://openrouter:8443/x"), "", lead); err != nil || target == nil || target.Slot().ID != lan.ID {
		t.Fatalf("slot on a host named openrouter: %v", err)
	}
}

// A stored Bearer slot without a secret is refused by name to a lead that may
// use it, and never described to any other session.
func TestHTTPAuthResolveSlotWithoutSecret(t *testing.T) {
	store := newHTTPAuthTestStore()
	shared, _, _, _ := httpAuthFixtureSlots(store, t)
	a := newHTTPAuth(store, nil, 8123, curlTestNetwork(), nil)
	empty := store.put(wshttpauth.Slot{ID: "slt_empty", Name: "empty", TargetURL: "https://empty.example/", Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Bearer}, wshttpauth.Material{})
	lead := httpAuthSession(&httpAuthGrants{}, nil)
	child := lead
	child.ManagedAllowed = func() bool { return false }
	asking := child
	asking.RequestApproval = func(CurlApproval) (CurlApprovalResult, error) { return CurlApprovalResult{}, nil }
	resolve := func(raw string, session CurlSession) error {
		_, _, err := a.resolveSession(httpAuthURL(t, raw), "", session)
		return err
	}
	if err := resolve(empty.TargetURL, lead); err == nil || errors.Is(err, errHTTPAuthChanged) || !strings.Contains(err.Error(), `"empty" [slt_empty]`) {
		t.Fatalf("lead: %v", err)
	}
	if err := resolve(empty.TargetURL, child); !errors.Is(err, errHTTPAuthLeadOnly) {
		t.Fatalf("child: %v", err)
	}
	if err := resolve(empty.TargetURL, asking); !errors.Is(err, errHTTPAuthNoSingleSlot) {
		t.Fatalf("asking child: %v", err)
	}
	if err := resolve(shared.TargetURL, lead); err != nil {
		t.Fatalf("another slot: %v", err)
	}
}

// An approval of a linked slot pins the slot and the account key separately.
func TestHTTPAuthLinkedApprovalPinsSlotAndKey(t *testing.T) {
	store := newHTTPAuthTestStore()
	shared, _, _, _ := httpAuthFixtureSlots(store, t)
	linked := store.link(wshttpauth.ExplicitGrant)
	second := linked
	second.ID, second.Name, second.Alias, second.TargetURL = "slt_linked_b", "second", "", "https://openrouter.ai/api/v1"
	store.put(second, wshttpauth.Material{})
	source, owner := &httpAuthKeySource{curlTestSource: &curlTestSource{}}, &httpAuthOwnerHost{}
	a := newHTTPAuth(store, source, 1, curlTestNetwork(), nil)
	// A setting stored for the former built-in slot is nobody's.
	a.bindDelegation(&curlApprovalSettings{rows: map[string]bool{wshttpauth.LinkedOpenRouterID: true}}, owner, nil)
	if p := a.policy(linked.ID); p.Delegable || p.Unavailable || !p.current() {
		t.Fatalf("fresh policy = %+v", p)
	}

	session := httpAuthSession(&httpAuthGrants{}, nil)
	session.ManagedAllowed = func() bool { return false }
	session.RequestApproval = func(CurlApproval) (CurlApprovalResult, error) { return CurlApprovalResult{}, nil }
	prepare := func() (httpAuthApprovalBinding, string) {
		t.Helper()
		x, err := prepareCurlTransfer(session, CurlRequest{Domain: "openrouter", Path: "/api"}, a, 1, a.network)
		if err != nil || !x.needsApproval() {
			t.Fatalf("prepare: %v", err)
		}
		digest := &curlDigest{sha256.New()}
		x.digestRequest(digest)
		return x.target.approval.binding, digest.sum()
	}
	for name, change := range map[string]func(){
		"key":  func() { source.key.Add(1) },
		"slot": func() { store.put(linked, wshttpauth.Material{}) },
	} {
		before, digest := prepare()
		generation, err := a.delegationGeneration(linked.ID)
		if err != nil || !before.current() {
			t.Fatalf("%s: before: %v", name, err)
		}
		if _, same := prepare(); same != digest {
			t.Fatalf("%s: an unchanged request has another digest", name)
		}
		change()
		if _, after := prepare(); before.current() || after == digest {
			t.Fatalf("%s change kept the approval", name)
		}
		if err := a.setDelegable(linked.ID, true, generation, 0); !errors.Is(err, wshttpauth.ErrStale) {
			t.Fatalf("%s change kept the delegation nonce: %v", name, err)
		}
	}
	// Verifying the same key again changes nothing.
	before, _ := prepare()
	source.meta.Add(1)
	if !before.current() {
		t.Fatal("a recheck ended the approval")
	}
	ordinary := a.policy(shared.ID)
	a.linkedKeyChanged()
	if got := owner.ended(); !slices.Equal(got, []string{linked.ID, second.ID}) || before.current() || !ordinary.current() {
		t.Fatalf("a key change ended %v", got)
	}
}

func TestHTTPAuthNetworkLocalhostPin(t *testing.T) {
	target := &httpAuthTarget{slot: wshttpauth.Slot{ID: "slt_l", Name: "l"}}
	answers := map[string][]netip.Addr{
		"localhost":      {netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")},
		"app.localhost":  {netip.MustParseAddr("::ffff:127.0.0.2"), netip.MustParseAddr("198.51.100.4")},
		"LocalHost":      {netip.MustParseAddr("127.0.0.3")},
		"evil.localhost": {netip.MustParseAddr("192.0.2.8")},
		"example.test":   {netip.MustParseAddr("192.0.2.9")},
	}
	base := curlTestNetwork()
	base.lookup = func(_ context.Context, host string) ([]netip.Addr, error) { return answers[host], nil }
	n := target.Network(base)
	for host, want := range map[string]string{
		"localhost": "127.0.0.1 ::1", "app.localhost": "::ffff:127.0.0.2", "LocalHost": "127.0.0.3", "example.test": "192.0.2.9",
	} {
		ips, err := n.lookup(context.Background(), host)
		var got []string
		for _, ip := range ips {
			got = append(got, ip.String())
		}
		if err != nil || strings.Join(got, " ") != want {
			t.Fatalf("%s: %v %v", host, got, err)
		}
	}
	if _, err := n.lookup(context.Background(), "evil.localhost"); err == nil {
		t.Fatal("localhost name pinned to a non-loopback answer")
	}
	// Every resolve and dial goes through the pinned lookup.
	if _, _, err := n.resolve(context.Background(), "evil.localhost", "3000", 1); err == nil {
		t.Fatal("resolve accepted a non-loopback localhost answer")
	}
	if ips, local, err := n.resolve(context.Background(), "localhost", "3000", 1); err != nil || !local || len(ips) != 2 {
		t.Fatalf("pinned resolve: %v %v %v", ips, local, err)
	}
	// The unpinned base keeps its baseline behavior for unmanaged requests.
	if ips, _, err := base.resolve(context.Background(), "evil.localhost", "3000", 1); err != nil || len(ips) != 1 {
		t.Fatalf("baseline changed: %v %v", ips, err)
	}
	base.lookup = nil
	if _, err := target.Network(base).lookup(context.Background(), "localhost"); err == nil {
		t.Fatal("missing lookup resolved")
	}
	// Plaintext http never consults a proxy.
	base = curlTestNetwork()
	var proxied atomic.Int64
	base.proxy = func(*http.Request) (*url.URL, error) { proxied.Add(1); return url.Parse("http://proxy.test:3128") }
	n = target.Network(base)
	plain, _ := http.NewRequest(http.MethodGet, "http://192.168.0.10/x", nil)
	secure, _ := http.NewRequest(http.MethodGet, "https://api.example.test/x", nil)
	if p, err := n.proxy(plain); p != nil || err != nil || proxied.Load() != 0 {
		t.Fatalf("plaintext proxied: %v %v", p, err)
	}
	if p, err := n.proxy(secure); p == nil || err != nil || proxied.Load() != 1 {
		t.Fatalf("https proxy lost: %v %v", p, err)
	}
}
