package wsdashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
)

// curlApprovalBroker stands in for the runner's queue: it answers pending
// until a digest is approved, then grants that digest once.
type curlApprovalBroker struct {
	mu       sync.Mutex
	asks     []CurlApproval
	approved map[string]bool
	onAsk    func()                                         // runs before the answer
	answer   func(CurlApproval) (CurlApprovalResult, error) // replaces it

	live     atomic.Bool
	checks   atomic.Int64 // Granted calls of the current grant
	dieAt    atomic.Int64 // the first check that fails, 0 for none
	released atomic.Int64
}

func (b *curlApprovalBroker) request(a CurlApproval) (CurlApprovalResult, error) {
	b.mu.Lock()
	b.asks = append(b.asks, a)
	ok, onAsk, answer := b.approved[a.Digest], b.onAsk, b.answer
	delete(b.approved, a.Digest)
	b.mu.Unlock()
	if onAsk != nil {
		onAsk()
	}
	if answer != nil {
		return answer(a)
	}
	if !ok {
		return CurlApprovalResult{PendingID: "apr_test"}, nil
	}
	b.live.Store(true)
	b.checks.Store(0)
	b.dieAt.Store(0)
	return CurlApprovalResult{
		Granted: func(slotID string) bool {
			n, die := b.checks.Add(1), b.dieAt.Load()
			return slotID == a.Facts.SlotID && b.live.Load() && (die == 0 || n < die)
		},
		Release: func() { b.released.Add(1) },
	}, nil
}

func (b *curlApprovalBroker) InvalidateCurlApprovals(string) { b.live.Store(false) }

func (b *curlApprovalBroker) asked() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.asks)
}

// curlApprovalSettings is an in-memory delegation store.
type curlApprovalSettings struct {
	mu   sync.Mutex
	rows map[string]bool
	err  error
}

func (s *curlApprovalSettings) HTTPAuthDelegations(context.Context) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.rows), s.err
}

func (s *curlApprovalSettings) SetHTTPAuthDelegable(_ context.Context, id string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows == nil {
		s.rows = map[string]bool{}
	}
	s.rows[id] = on
	return s.err
}

func (s *curlApprovalSettings) DeleteHTTPAuthDelegations(context.Context, []string) error { return nil }

// curlApprovalEnv is a writable child: it holds no slot and may ask.
type curlApprovalEnv struct {
	*curlManagedEnv
	broker   *curlApprovalBroker
	keys     *httpAuthKeySource
	settings *curlApprovalSettings
	rec      *curlManagedRecorder
	lookups  atomic.Int64
	onLookup func()
	d        *Daemon
}

func newCurlApprovalEnv(t *testing.T) *curlApprovalEnv {
	t.Helper()
	e := &curlApprovalEnv{curlManagedEnv: newCurlManagedEnv(t), broker: &curlApprovalBroker{approved: map[string]bool{}},
		settings: &curlApprovalSettings{}, rec: &curlManagedRecorder{}}
	e.keys = &httpAuthKeySource{curlTestSource: e.source}
	e.session.ManagedAllowed = func() bool { return false }
	e.session.RequestApproval = e.broker.request
	n := e.rec.network()
	lookup := n.lookup
	n.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
		e.lookups.Add(1)
		if e.onLookup != nil {
			e.onLookup()
		}
		return lookup(ctx, host)
	}
	e.d = &Daemon{httpAuth: newHTTPAuth(e.store, e.keys, 1, n, nil), endpoint: Endpoint{Port: 1}}
	e.d.httpAuth.bindDelegation(e.settings, e.broker, nil)
	return e
}

// device stores a slot with a rotatable token, the case that differs most.
func (e *curlApprovalEnv) device(t *testing.T) wshttpauth.Slot {
	t.Helper()
	return e.slot(wshttpauth.Slot{ID: "slt_dev", Name: "device", TargetURL: "https://api.example.com/v1", Method: wshttpauth.Device},
		wshttpauth.Material{AccessToken: wscred.NewSecret(httpAuthSecret(t, ""))})
}

func (e *curlApprovalEnv) rotate(t *testing.T, id string) string {
	t.Helper()
	_, _, gen, err := e.store.Lookup(id)
	token := httpAuthSecret(t, "")
	if err == nil {
		err = e.store.Rotate(id, gen, wscred.NewSecret(token), wscred.Secret{}, time.Time{})
	}
	if err != nil {
		t.Error(err)
	}
	return token
}

func (e *curlApprovalEnv) delegate(t *testing.T, id string, on bool) {
	t.Helper()
	a := e.d.httpAuth
	gen, err := a.delegationGeneration(id)
	if err == nil {
		a.delegation.load()
		_, _, change := a.delegation.read(id)
		err = a.setDelegable(id, on, gen, change)
	}
	if err != nil {
		t.Error(err)
	}
}

func (e *curlApprovalEnv) prepare(t *testing.T, req CurlRequest) CurlTransfer {
	t.Helper()
	x, err := e.d.PrepareCurl(e.session, req)
	if err != nil || x.Preflight == nil {
		t.Fatalf("prepare: %v (preflight %v)", err, x.Preflight != nil)
	}
	return x
}

// requireUnsent proves that x sends nothing and that nothing touched the
// network or a linked credential since the environment was made.
func (e *curlApprovalEnv) requireUnsent(t *testing.T, x CurlTransfer) {
	t.Helper()
	if err := x.Check(); err == nil {
		t.Fatal("an unapproved transfer passes its check")
	}
	if _, _, err := x.Run(context.Background()); err == nil {
		t.Fatal("an unapproved transfer ran")
	}
	if e.rec.count() != 0 || e.lookups.Load() != 0 || e.source.calls.Load() != 0 {
		t.Fatalf("unapproved request: sent %d, lookups %d, credential reads %d", e.rec.count(), e.lookups.Load(), e.source.calls.Load())
	}
}

// ask runs a preflight that must stay pending and returns what was asked.
func (e *curlApprovalEnv) ask(t *testing.T, req CurlRequest) CurlApproval {
	t.Helper()
	before := e.broker.asked()
	res, err := e.prepare(t, req).Preflight(context.Background())
	if err != nil || res.PendingID != "apr_test" || res.Granted != nil || res.Release != nil || e.broker.asked() != before+1 {
		t.Fatalf("ask = %+v, %v", res, err)
	}
	return e.broker.asks[before]
}

// approve approves req's digest, then repeats the call up to consumption.
func (e *curlApprovalEnv) approve(t *testing.T, req CurlRequest) (CurlTransfer, CurlApprovalResult) {
	t.Helper()
	e.broker.approved[e.ask(t, req).Digest] = true
	x := e.prepare(t, req)
	res, err := x.Preflight(context.Background())
	if err != nil || res.PendingID != "" || res.Granted == nil || res.Release == nil {
		t.Fatalf("approved preflight = %+v, %v", res, err)
	}
	if err := x.Check(); err != nil {
		t.Fatalf("approved check: %v", err)
	}
	return x, res
}

func TestCurlApprovalPendingSendsNothing(t *testing.T) {
	for name, slot := range map[string]wshttpauth.Slot{
		"shared":   {ID: "slt_s", Name: "shared", TargetURL: "https://api.example.com/v1"},
		"explicit": {ID: "slt_s", Name: "private", TargetURL: "https://api.example.com/v1", Visibility: wshttpauth.ExplicitGrant},
		"linked":   {},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCurlApprovalEnv(t)
			req := CurlRequest{URL: "https://api.example.com/v1/x"}
			if slot.ID != "" {
				e.slot(slot, curlManagedValue(httpAuthSecret(t, "")))
			} else {
				slot = e.store.link(wshttpauth.ExplicitGrant)
				req.URL = "https://openrouter.ai/api/v1/models"
			}
			e.grants.set(slot.ID, true) // a child's own grants never count
			x := e.prepare(t, req)
			if e.broker.asked() != 0 {
				t.Fatal("preparation asked for an approval")
			}
			res, err := x.Preflight(context.Background())
			if err != nil || res.PendingID != "apr_test" || res.Granted != nil {
				t.Fatalf("preflight = %+v, %v", res, err)
			}
			if _, err := x.Preflight(context.Background()); err == nil || e.broker.asked() != 1 {
				t.Fatalf("second preflight: %v", err)
			}
			e.requireUnsent(t, x)
			// Without the preflight there is no other way to send.
			e.requireUnsent(t, e.prepare(t, req))
			if _, _, err := e.d.RunCurl(context.Background(), e.session, req); err == nil || e.rec.count() != 0 {
				t.Fatalf("direct run: %v", err)
			}

			// One approval sends one request.
			sent, _ := e.approve(t, req)
			if _, _, err := sent.Run(context.Background()); err != nil || e.rec.count() != 1 || !strings.HasPrefix(e.rec.last().Header.Get("Authorization"), "Bearer ") {
				t.Fatalf("approved run: %v (sent %d)", err, e.rec.count())
			}
			if _, _, err := sent.Run(context.Background()); err == nil {
				t.Fatal("an approved transfer ran twice")
			}
			e.ask(t, req)
			if e.rec.count() != 1 {
				t.Fatal("a repeated call reused the consumed approval")
			}
		})
	}
}

// Leads and ungoverned targets keep the ordinary path.
func TestCurlApprovalOnlyForStoredSlotsOfAChild(t *testing.T) {
	e := newCurlApprovalEnv(t)
	e.store.link(wshttpauth.DefaultShared)
	lead := e.session
	lead.ManagedAllowed = func() bool { return true }
	for _, tc := range []struct {
		session CurlSession
		url     string
	}{{e.session, "https://plain.example/x"}, {lead, "https://openrouter.ai/api/v1/models"}} {
		x, err := e.d.PrepareCurl(tc.session, CurlRequest{URL: tc.url})
		if err != nil || x.Preflight != nil {
			t.Fatalf("%s: %v (preflight %v)", tc.url, err, x.Preflight != nil)
		}
		before := e.rec.count()
		if _, _, err := x.Run(context.Background()); err != nil || e.rec.count() != before+1 {
			t.Fatalf("%s: %v", tc.url, err)
		}
	}
	if e.broker.asked() != 0 {
		t.Fatal("asked without need")
	}
}

func TestCurlApprovalFactsAreRedacted(t *testing.T) {
	e := newCurlApprovalEnv(t)
	secret := httpAuthSecret(t, "")
	slot := e.slot(wshttpauth.Slot{ID: "slt_a", Name: "alpha", TargetURL: "https://api.example.com/v1", Visibility: wshttpauth.ExplicitGrant}, curlManagedValue(secret))
	curlPut(t, filepath.Join(e.root, "file-marker.bin"), "hello")
	a := e.ask(t, CurlRequest{URL: "https://API.example.com:443/v1/a%20b?q=query-marker", Method: "POST",
		Headers: map[string]string{"X-Header-Marker": "header-marker"}, Body: "@body", Files: []CurlFile{{Path: "file-marker.bin", As: "base64", Placeholder: "@body"}}})
	want := CurlApprovalFacts{SlotID: slot.ID, SlotName: "alpha", Generation: 1, Method: "POST", Target: "https://api.example.com/v1/a%20b",
		HasQuery: true, HasHeaders: true, BodyBytes: 8, FileBytes: 5}
	if a.Facts != want || a.Shared || a.Delegable || len(a.Digest) != 64 || !a.Current() {
		t.Fatalf("asked %+v (shared %v, delegable %v)", a.Facts, a.Shared, a.Delegable)
	}
	raw, err := json.Marshal(a.Facts)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"query-marker", "Marker", "header-marker", "file-marker", "@body", base64.StdEncoding.EncodeToString([]byte("hello")), secret} {
		if strings.Contains(string(raw), hidden) {
			t.Fatalf("facts carry request content: %s", raw)
		}
	}

	// A slot port shows, an empty path becomes /, and the owner's setting and
	// the shared visibility reach the broker.
	e.slot(wshttpauth.Slot{ID: "slt_p", Name: "port", TargetURL: "https://port.example:8443/"}, curlManagedValue(secret))
	e.delegate(t, "slt_p", true)
	a = e.ask(t, CurlRequest{URL: "https://port.example:8443"})
	if want := (CurlApprovalFacts{SlotID: "slt_p", SlotName: "port", Generation: 1, Method: "GET", Target: "https://port.example:8443/"}); a.Facts != want || !a.Shared || !a.Delegable {
		t.Fatalf("asked %+v (shared %v, delegable %v)", a.Facts, a.Shared, a.Delegable)
	}
}

func TestCurlApprovalUnreadableSettingGoesToTheOwner(t *testing.T) {
	e := newCurlApprovalEnv(t)
	slot := e.device(t)
	e.settings.rows, e.settings.err = map[string]bool{slot.ID: true}, errors.New("synthetic-store-detail")
	req := CurlRequest{URL: "https://api.example.com/v1/x"}
	a := e.ask(t, req)
	if a.Delegable || !a.Facts.MetadataUnavailable || !a.Current() {
		t.Fatalf("asked during the outage: %+v (delegable %v)", a.Facts, a.Delegable)
	}
	e.settings.err = nil
	b := e.ask(t, req)
	if !b.Delegable || b.Facts.MetadataUnavailable || b.Digest == a.Digest || !a.Current() {
		t.Fatalf("asked after recovery: %+v (delegable %v)", b.Facts, b.Delegable)
	}
}

func TestCurlApprovalDigest(t *testing.T) {
	e := newCurlApprovalEnv(t)
	slot := wshttpauth.Slot{ID: "slt_a", Name: "alpha", TargetURL: "https://api.example.com/v1"}
	e.slot(slot, curlManagedValue(httpAuthSecret(t, "")))
	file := func(name, content string) { curlPut(t, filepath.Join(e.root, name), content) }
	file("a.txt", "one")
	file("b.txt", "one")
	encoded := func() CurlRequest {
		return CurlRequest{URL: "https://api.example.com/v1/items?b=2&a=1", Method: "POST", Headers: map[string]string{"X-One": "1", "X-Two": "2"},
			Body: map[string]any{"text": "hi", "data": "@f"}, Files: []CurlFile{{Path: "a.txt", As: "base64", Placeholder: "@f"}}, OutputPath: "out.json", TimeoutSec: 30}
	}
	form := func() CurlRequest {
		return CurlRequest{URL: "https://api.example.com/v1/items", Method: "POST", Body: map[string]any{"k": "v"},
			Files: []CurlFile{{Path: "a.txt", As: "multipart", Field: "one"}, {Path: "b.txt", As: "multipart", Field: "two"}}}
	}
	seen := map[string]string{}
	distinct := func(name string, req CurlRequest) {
		t.Helper()
		digest := e.ask(t, req).Digest
		if other, ok := seen[digest]; ok {
			t.Fatalf("%s has the digest of %s", name, other)
		}
		seen[digest] = name
	}
	same := func(name string, req CurlRequest, want string) {
		t.Helper()
		if got := seen[e.ask(t, req).Digest]; got != want {
			t.Fatalf("%s does not repeat the digest of %s", name, want)
		}
	}

	distinct("encoded", encoded())
	respelled := encoded()
	respelled.URL, respelled.Slot = "https://API.EXAMPLE.com:443/v1/items?b=2&a=1", "alpha"
	respelled.Headers = map[string]string{"x-two": "2", "x-one": "1"}
	for range 4 { // map order varies
		same("an equal spelling", respelled, "encoded")
	}
	distinct("form", form())
	if curlPrepare(t, e.session, form()).contentType == curlPrepare(t, e.session, form()).contentType {
		t.Fatal("the multipart boundary does not vary, so this test proves nothing")
	}
	same("a new boundary", form(), "form")

	for name, change := range map[string]func(*CurlRequest){
		"method":           func(r *CurlRequest) { r.Method = "PUT" },
		"path":             func(r *CurlRequest) { r.URL = "https://api.example.com/v1/other?b=2&a=1" },
		"escaped path":     func(r *CurlRequest) { r.URL = "https://api.example.com/v1/item%73?b=2&a=1" },
		"query value":      func(r *CurlRequest) { r.URL = "https://api.example.com/v1/items?b=2&a=2" },
		"query order":      func(r *CurlRequest) { r.URL = "https://api.example.com/v1/items?a=1&b=2" },
		"no query":         func(r *CurlRequest) { r.URL = "https://api.example.com/v1/items" },
		"header value":     func(r *CurlRequest) { r.Headers["X-One"] = "2" },
		"swapped values":   func(r *CurlRequest) { r.Headers["X-One"], r.Headers["X-Two"] = "2", "1" },
		"header name":      func(r *CurlRequest) { delete(r.Headers, "X-One"); r.Headers["X-On"] = "e1" },
		"new header":       func(r *CurlRequest) { r.Headers["X-Three"] = "" },
		"no header":        func(r *CurlRequest) { delete(r.Headers, "X-One") },
		"body value":       func(r *CurlRequest) { r.Body = map[string]any{"text": "ho", "data": "@f"} },
		"body kind":        func(r *CurlRequest) { r.Body = `{"data":"@f","text":"hi"}` },
		"no body or file":  func(r *CurlRequest) { r.Body, r.Files = nil, nil },
		"empty body":       func(r *CurlRequest) { r.Body, r.Files = "", nil },
		"equal other file": func(r *CurlRequest) { r.Files[0].Path = "b.txt" },
		"file encoding":    func(r *CurlRequest) { r.Files[0].As = "data_url" },
		"file type":        func(r *CurlRequest) { r.Files[0].MIME = "image/png" },
		"output":           func(r *CurlRequest) { r.OutputPath = "other.json" },
		"extraction":       func(r *CurlRequest) { r.ExtractBase64Path = "data" },
		"timeout":          func(r *CurlRequest) { r.TimeoutSec = 31 },
	} {
		req := encoded()
		change(&req)
		distinct(name, req)
	}
	for name, change := range map[string]func(*CurlRequest){
		"form value": func(r *CurlRequest) { r.Body = map[string]any{"k": "w"} },
		"form field": func(r *CurlRequest) { r.Files[0].Field = "three" },
		"file order": func(r *CurlRequest) { r.Files[0], r.Files[1] = r.Files[1], r.Files[0] },
		"file count": func(r *CurlRequest) { r.Files = r.Files[:1] },
	} {
		req := form()
		change(&req)
		distinct(name, req)
	}

	// Same length, different bytes; then the original again.
	file("a.txt", "two")
	distinct("encoded file bytes", encoded())
	distinct("form file bytes", form())
	file("a.txt", "one")
	same("restored bytes", encoded(), "encoded")

	// Only the port differs: a recreated slot starts at the same generation.
	e.store.remove(slot.ID)
	ported := slot
	ported.TargetURL = "https://api.example.com:8443/v1"
	e.slot(ported, curlManagedValue(httpAuthSecret(t, "")))
	req := encoded()
	req.URL = "https://api.example.com:8443/v1/items?b=2&a=1"
	distinct("port", req)
	e.store.remove(slot.ID)
	e.slot(slot, curlManagedValue(httpAuthSecret(t, "")))
	same("restored slot", encoded(), "encoded")

	// The slot's generation and the owner's setting are covered; turning the
	// setting off again does not restore an old approval.
	e.slot(slot, curlManagedValue(httpAuthSecret(t, "")))
	distinct("generation", encoded())
	e.delegate(t, slot.ID, true)
	distinct("delegable", encoded())
	e.delegate(t, slot.ID, false)
	distinct("delegable off again", encoded())

	e.store.link(wshttpauth.ExplicitGrant)
	linked := CurlRequest{Domain: "openrouter", Path: "/api"}
	distinct("linked", linked)
	e.keys.meta.Add(1)
	same("linked after a recheck", linked, "linked")
	e.keys.key.Add(1)
	distinct("linked after a new key", linked)
	if e.rec.count() != 0 || e.source.calls.Load() != 0 {
		t.Fatal("asking sent a request or read a credential")
	}
}

// The files are read once, before the ask: what was approved is what is sent.
func TestCurlApprovalSendsThePreparedBytes(t *testing.T) {
	for name, files := range map[string][]CurlFile{
		"encoded":   {{Path: "in.txt", As: "base64", Placeholder: "@f"}},
		"multipart": {{Path: "in.txt", As: "multipart", Field: "f"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCurlApprovalEnv(t)
			e.device(t)
			var body, value string
			e.rec.setReply(func(r *http.Request) (*http.Response, error) {
				if name == "multipart" {
					f, _, err := r.FormFile("f")
					if err != nil {
						return nil, err
					}
					raw, err := io.ReadAll(f)
					body, value = string(raw), r.FormValue("data")
					return curlTestResponse(http.StatusOK, "{}"), err
				}
				raw, err := io.ReadAll(r.Body)
				body = string(raw)
				return curlTestResponse(http.StatusOK, "{}"), err
			})
			path := filepath.Join(e.root, "in.txt")
			req := CurlRequest{URL: "https://api.example.com/v1/x", Method: "POST", Body: map[string]any{"data": "@f"}, Files: files}
			want := "approved"
			if name == "encoded" {
				want = `{"data":"` + base64.StdEncoding.EncodeToString([]byte("approved")) + `"}`
			}
			for step, swap := range map[string]func() error{
				"rewritten": func() error { return os.WriteFile(path, []byte("swapped!"), 0o600) },
				"removed":   func() error { return os.Remove(path) },
			} {
				curlPut(t, path, "approved")
				x, _ := e.approve(t, req)
				if err := swap(); err != nil {
					t.Fatal(err)
				}
				before := e.rec.count()
				body = ""
				if _, _, err := x.Run(context.Background()); err != nil || e.rec.count() != before+1 || body != want {
					t.Fatalf("%s after approval: %v, sent body matches %v", step, err, body == want)
				}
				if name == "multipart" && value != "@f" {
					t.Fatalf("form value = %q", value)
				}
			}

			// A file changed before the repeated call is another request.
			curlPut(t, path, "approved")
			e.broker.approved[e.ask(t, req).Digest] = true
			curlPut(t, path, "swapped!")
			before := e.rec.count()
			e.ask(t, req)
			if e.rec.count() != before {
				t.Fatal("changed bytes used the approval")
			}
		})
	}
}

// Every change before consumption ends the request: the preflight refuses,
// whether the change lands before the ask or while it is answered.
func TestCurlApprovalChangeBeforeConsumption(t *testing.T) {
	linked := httpAuthTestLinkedID
	toggle := func(id string, values ...bool) func(*testing.T, *curlApprovalEnv) {
		return func(t *testing.T, e *curlApprovalEnv) {
			for _, on := range values {
				e.delegate(t, id, on)
			}
		}
	}
	for name, tc := range map[string]struct {
		url     string
		change  func(*testing.T, *curlApprovalEnv)
		session bool // the change is the session's, which Current leaves alone
	}{
		"edited": {"https://api.example.com/v1/x", func(t *testing.T, e *curlApprovalEnv) { e.device(t) }, false},
		// The generation the approver saw is strict until consumption.
		"token refreshed": {"https://api.example.com/v1/x", func(t *testing.T, e *curlApprovalEnv) { e.rotate(t, "slt_dev") }, false},
		"deleted":         {"https://api.example.com/v1/x", func(_ *testing.T, e *curlApprovalEnv) { e.store.remove("slt_dev") }, false},
		"deleting":        {"https://api.example.com/v1/x", func(_ *testing.T, e *curlApprovalEnv) { e.store.setDeleting("slt_dev") }, false},
		"off":             {"https://api.example.com/v1/x", toggle("slt_dev", false), false},
		"off and on":      {"https://api.example.com/v1/x", toggle("slt_dev", false, true), false},
		"session":         {"https://api.example.com/v1/x", func(_ *testing.T, e *curlApprovalEnv) { e.live.Store(false) }, true},
		"linked off":      {"https://openrouter.ai/api", toggle(linked, false), false},
		"linked off, on":  {"https://openrouter.ai/api", toggle(linked, false, true), false},
		"linked key":      {"https://openrouter.ai/api", func(_ *testing.T, e *curlApprovalEnv) { e.keys.key.Add(1) }, false},
		"linked edited":   {"https://openrouter.ai/api", func(_ *testing.T, e *curlApprovalEnv) { e.store.link(wshttpauth.ExplicitGrant) }, false},
		"linked deleted":  {"https://openrouter.ai/api", func(_ *testing.T, e *curlApprovalEnv) { e.store.remove(linked) }, false},
		"linked notice":   {"https://openrouter.ai/api", func(_ *testing.T, e *curlApprovalEnv) { e.d.notifyOpenRouterKeyChanged() }, false},
	} {
		for _, during := range []bool{false, true} {
			stage := "/before the ask"
			if during {
				stage = "/during the ask"
			}
			t.Run(name+stage, func(t *testing.T) {
				e := newCurlApprovalEnv(t)
				e.device(t)
				e.store.link(wshttpauth.ExplicitGrant)
				e.delegate(t, "slt_dev", true)
				e.delegate(t, linked, true)
				req := CurlRequest{URL: tc.url}
				first := e.ask(t, req)
				if !first.Delegable || !first.Current() {
					t.Fatalf("asked %+v (delegable %v)", first.Facts, first.Delegable)
				}
				e.broker.approved[first.Digest] = true
				x := e.prepare(t, req)
				change := func() { tc.change(t, e) }
				wantAsked, wantReleased := 1, int64(0)
				if during {
					e.broker.onAsk = change
					wantAsked, wantReleased = 2, 1
				} else {
					change()
				}
				res, err := x.Preflight(context.Background())
				if err == nil || res.PendingID != "" || res.Granted != nil || res.Release != nil {
					t.Fatalf("preflight = %+v, %v", res, err)
				}
				if e.broker.asked() != wantAsked || e.broker.released.Load() != wantReleased || first.Current() != tc.session {
					t.Fatalf("asked %d, released %d, current %v", e.broker.asked(), e.broker.released.Load(), first.Current())
				}
				e.requireUnsent(t, x)
			})
		}
	}
}

// Ending a consumed approval stops the request at every later step: each
// check up to the send is made to fail in turn, then the dial and the output.
func TestCurlApprovalRevokedAfterConsumption(t *testing.T) {
	for name, req := range map[string]CurlRequest{
		"stored": {URL: "https://api.example.com/v1/x", OutputPath: "out.bin"},
		"linked": {URL: "https://openrouter.ai/api", OutputPath: "out.bin"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCurlApprovalEnv(t)
			slot := e.device(t)
			id := slot.ID
			if name == "linked" {
				id = e.store.link(wshttpauth.ExplicitGrant).ID
			}
			published := func() bool {
				_, err := os.Stat(filepath.Join(e.root, "out.bin"))
				return !errors.Is(err, os.ErrNotExist)
			}
			var atSend int64
			e.rec.setReply(func(*http.Request) (*http.Response, error) {
				atSend = e.broker.checks.Load()
				resp := curlTestResponse(http.StatusOK, "")
				resp.Body = io.NopCloser(&curlManagedRevokingReader{revoke: func() { e.d.httpAuth.delegation.changed(id, nil) }, data: "body"})
				return resp, nil
			})
			x, _ := e.approve(t, req)
			consumed := e.broker.checks.Load()
			out, _, err := x.Run(context.Background())
			if err == nil || e.rec.count() != 1 || out.OutputPath != "" || published() || x.Check() == nil {
				t.Fatalf("revoked while streaming: %v (sent %d)", err, e.rec.count())
			}
			// Before the run, around the credential, and at the round trip.
			if atSend < consumed+4 {
				t.Fatalf("only %d checks between consumption and the send", atSend-consumed)
			}
			for n := consumed + 1; n <= atSend; n++ {
				x, _ := e.approve(t, req)
				reads := e.source.calls.Load()
				e.broker.dieAt.Store(n)
				if _, _, err := x.Run(context.Background()); err == nil || e.rec.count() != 1 || published() {
					t.Fatalf("revoked at check %d: %v (sent %d)", n, err, e.rec.count())
				}
				if n == consumed+1 && e.source.calls.Load() != reads {
					t.Fatal("a revoked request read the credential")
				}
			}

			// A released approval sends nothing, and its release runs once.
			x, res := e.approve(t, req)
			released := e.broker.released.Load()
			res.Release()
			res.Release()
			if _, _, err := x.Run(context.Background()); err == nil || e.rec.count() != 1 || e.broker.released.Load() != released+1 {
				t.Fatalf("released approval: %v", err)
			}

			// The owner's change between the address check and the dial.
			dialer := &curlManagedDialer{answer: func(string) []netip.Addr { return curlManagedAddrs("192.0.2.10") }}
			e.d.httpAuth.network = dialer.network(nil)
			for _, revoke := range []bool{false, true} {
				x, _ := e.approve(t, req)
				dialer.onLookup = func(k int64) {
					if k == 2 && revoke {
						e.delegate(t, id, true)
					}
				}
				_, _, err := x.Run(context.Background())
				dials := dialer.reset()
				if want := map[bool]int{false: 1, true: 0}[revoke]; err == nil || len(dials) != want {
					t.Fatalf("revoked %v: %v, dials %v", revoke, err, dials)
				}
			}
		})
	}
}

// Only consumption admits a newer token of the same binding, and the pin is
// strict again once a token was read.
func TestCurlApprovalTokenRefresh(t *testing.T) {
	req := CurlRequest{URL: "https://api.example.com/v1/x"}
	t.Run("another request's refresh", func(t *testing.T) {
		e := newCurlApprovalEnv(t)
		slot := e.device(t)
		x, _ := e.approve(t, req)
		token := e.rotate(t, slot.ID)
		if err := x.Check(); err != nil {
			t.Fatalf("check after a refresh: %v", err)
		}
		if _, _, err := x.Run(context.Background()); err != nil || e.rec.count() != 1 || e.rec.last().Header.Get("Authorization") != "Bearer "+token {
			t.Fatalf("run after a refresh: %v", err)
		}

		x, _ = e.approve(t, req)
		e.rotate(t, slot.ID)
		e.onLookup = func() { e.onLookup = nil; e.rotate(t, slot.ID) }
		if _, _, err := x.Run(context.Background()); err == nil || e.rec.count() != 1 {
			t.Fatalf("refresh after the token was read: %v (sent %d)", err, e.rec.count())
		}

		x, _ = e.approve(t, req)
		moved := slot
		moved.Visibility = wshttpauth.ExplicitGrant
		e.slot(moved, wshttpauth.Material{AccessToken: wscred.NewSecret(token)})
		if _, _, err := x.Run(context.Background()); err == nil || e.rec.count() != 1 {
			t.Fatalf("a changed binding passed as a refresh: %v", err)
		}
	})
	t.Run("own refresh", func(t *testing.T) {
		e := newCurlApprovalEnv(t)
		put := func() {
			e.slot(wshttpauth.Slot{ID: "slt_user", Name: "user", TargetURL: "https://api.example.com/v1", Method: wshttpauth.PKCE,
				TokenEndpoint: "https://auth.example.com/token", ClientID: "cli", ExpiresAt: time.Unix(1, 0)},
				wshttpauth.Material{AccessToken: wscred.NewSecret(httpAuthSecret(t, "")), RefreshToken: wscred.NewSecret(httpAuthSecret(t, ""))})
		}
		put()
		fresh := httpAuthSecret(t, "")
		revoke, exchanges := false, 0
		e.rec.setReply(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "auth.example.com" {
				return curlTestResponse(http.StatusOK, "{}"), nil
			}
			exchanges++
			if revoke {
				e.broker.InvalidateCurlApprovals("slt_user")
			}
			return curlTestResponse(http.StatusOK, `{"access_token":"`+fresh+`","token_type":"Bearer","expires_in":3600}`), nil
		})
		x, _ := e.approve(t, req)
		if exchanges != 0 {
			t.Fatal("the token was refreshed before the approved run")
		}
		if _, _, err := x.Run(context.Background()); err != nil || exchanges != 1 || e.rec.count() != 2 || e.rec.last().Header.Get("Authorization") != "Bearer "+fresh {
			t.Fatalf("own refresh: %v (exchanges %d, sent %d)", err, exchanges, e.rec.count())
		}
		put()
		revoke = true
		x, _ = e.approve(t, req)
		if _, _, err := x.Run(context.Background()); err == nil || exchanges != 2 || e.rec.count() != 3 {
			t.Fatalf("revoked during the refresh: %v (exchanges %d, sent %d)", err, exchanges, e.rec.count())
		}
	})
}

// A child that names no single slot learns nothing about the stored ones.
func TestCurlApprovalAmbiguousSlotFailsClosed(t *testing.T) {
	e := newCurlApprovalEnv(t)
	shared, explicit, _, aliased := httpAuthFixtureSlots(e.store, t)
	linked := e.store.link(wshttpauth.ExplicitGrant)
	linked.TargetURL = "https://openrouter.ai/api"
	e.slot(linked, wshttpauth.Material{})
	for _, req := range []CurlRequest{
		{URL: "https://api.example.com/v1/x"},
		{URL: "https://api.example.com/v1/x", Slot: "missing"},
		{URL: "https://api.example.com/v1/x", Slot: aliased.ID},
		{URL: "https://other.example/", Slot: shared.Name},
		{URL: "https://jira/outside"},
		{URL: "https://openrouter.ai:444/api"},
		{URL: "https://openrouter.ai/outside"},
		{URL: "https://openrouter/outside"},
	} {
		x, err := e.d.PrepareCurl(e.session, req)
		if err == nil || x.Preflight != nil || err.Error() != errHTTPAuthNoSingleSlot.Error() {
			t.Fatalf("%s (slot %q): %v", req.URL, req.Slot, err)
		}
	}
	if e.broker.asked() != 0 {
		t.Fatal("an ambiguous request reached the broker")
	}
	for _, slot := range []string{explicit.ID, explicit.Name} {
		if a := e.ask(t, CurlRequest{URL: "https://api.example.com/v1/x", Slot: slot}); a.Facts.SlotID != explicit.ID || a.Shared {
			t.Fatalf("slot %q asked for %+v", slot, a.Facts)
		}
	}
}

func TestCurlApprovalRefusals(t *testing.T) {
	e := newCurlApprovalEnv(t)
	e.device(t)
	url := "https://api.example.com/v1/x"
	if _, err := e.d.PrepareCurl(e.session, CurlRequest{URL: url, Headers: map[string]string{"authorization": "x"}}); err == nil {
		t.Fatal("prepared a caller header at the injection point")
	}

	// A request that could not be sent is never asked for.
	for _, req := range []CurlRequest{
		{URL: url, Method: "POST", Body: "@f", Files: []CurlFile{{Path: "missing.txt", As: "base64", Placeholder: "@f"}}},
		{URL: url, Method: "POST", Body: "@f", Files: []CurlFile{{Path: "../outside.txt", As: "base64", Placeholder: "@f"}}},
		{URL: url, ExtractBase64Path: "data"},
	} {
		x := e.prepare(t, req)
		if res, err := x.Preflight(context.Background()); err == nil || res.PendingID != "" {
			t.Fatalf("preflight = %+v, %v", res, err)
		}
		e.requireUnsent(t, x)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	x := e.prepare(t, CurlRequest{URL: url})
	if _, err := x.Preflight(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preflight: %v", err)
	}
	e.requireUnsent(t, x)
	if e.broker.asked() != 0 {
		t.Fatal("asked for an unsendable request")
	}

	// The broker's own refusal, and a grant without both halves, send nothing.
	released := 0
	refusal := errors.New("too many open requests")
	for name, tc := range map[string]struct {
		res CurlApprovalResult
		err error
	}{
		"refused":    {CurlApprovalResult{}, refusal},
		"no release": {CurlApprovalResult{Granted: func(string) bool { return true }}, nil},
		"no grant":   {CurlApprovalResult{Release: func() { released++ }}, nil},
		"nothing":    {CurlApprovalResult{}, nil},
		"wrong slot": {CurlApprovalResult{Granted: func(id string) bool { return id == "slt_other" }, Release: func() { released++ }}, nil},
	} {
		e.broker.answer = func(CurlApproval) (CurlApprovalResult, error) { return tc.res, tc.err }
		x := e.prepare(t, CurlRequest{URL: url})
		res, err := x.Preflight(context.Background())
		if err == nil || res.Granted != nil || res.Release != nil || tc.err != nil && !errors.Is(err, tc.err) {
			t.Fatalf("%s: %+v, %v", name, res, err)
		}
		e.requireUnsent(t, x)
	}
	if released != 2 {
		t.Fatalf("released %d unusable grants, want 2", released)
	}
}

// An approval covers one byte range, even when another holds equal bytes.
func TestCurlApprovalRawRangeBindsTheDigest(t *testing.T) {
	e := newCurlApprovalEnv(t)
	slot := e.device(t)
	curlPut(t, filepath.Join(e.root, "raw-name.bin"), strings.Repeat("raw-marker", 3))
	request := func(offset, length *int64) CurlRequest {
		return CurlRequest{URL: "https://api.example.com/v1/x", Method: http.MethodPut, Files: []CurlFile{{Path: "raw-name.bin", As: "raw", Offset: offset, Length: length}}}
	}
	seen := map[string]string{}
	for name, tc := range map[string]struct {
		bytes int64
		same  []CurlRequest // spellings of one effective range
	}{
		"whole":        {30, []CurlRequest{request(nil, nil), request(curlInt64(0), nil), request(nil, curlInt64(30)), request(curlInt64(0), curlInt64(30))}},
		"first":        {10, []CurlRequest{request(nil, curlInt64(10)), request(curlInt64(0), curlInt64(10))}},
		"second":       {10, []CurlRequest{request(curlInt64(10), curlInt64(10))}},
		"third":        {10, []CurlRequest{request(curlInt64(20), nil), request(curlInt64(20), curlInt64(10))}},
		"shorter":      {9, []CurlRequest{request(curlInt64(10), curlInt64(9))}},
		"empty start":  {0, []CurlRequest{request(nil, curlInt64(0)), request(curlInt64(0), curlInt64(0))}},
		"empty middle": {0, []CurlRequest{request(curlInt64(10), curlInt64(0))}},
		"empty end":    {0, []CurlRequest{request(curlInt64(30), nil), request(curlInt64(30), curlInt64(0))}},
	} {
		digest := ""
		for i, req := range tc.same {
			a := e.ask(t, req)
			// The whole value: no path, content or range reaches the approver.
			want := CurlApprovalFacts{SlotID: slot.ID, SlotName: slot.Name, Generation: 1, Method: http.MethodPut,
				Target: "https://api.example.com/v1/x", BodyBytes: tc.bytes, FileBytes: tc.bytes}
			if a.Facts != want {
				t.Fatalf("%s %d: asked %+v", name, i, a.Facts)
			}
			if i > 0 && a.Digest != digest {
				t.Fatalf("%s %d: an equal range has another digest", name, i)
			}
			digest = a.Digest
		}
		if other, ok := seen[digest]; ok {
			t.Fatalf("%s has the digest of %s", name, other)
		}
		seen[digest] = name
	}

	e.broker.approved[e.ask(t, request(curlInt64(0), curlInt64(10))).Digest] = true
	e.ask(t, request(curlInt64(10), curlInt64(10))) // stays pending
	if e.rec.count() != 0 || e.source.calls.Load() != 0 {
		t.Fatal("asking sent a request or read a credential")
	}
}

// What the preflight read is what is sent, whatever becomes of the file.
func TestCurlApprovalRawSendsThePreparedRange(t *testing.T) {
	for name, tc := range map[string]struct {
		offset, length *int64
		want           string
	}{
		"slice": {curlInt64(2), curlInt64(10), "raw-marker"},
		"rest":  {curlInt64(2), nil, "raw-marker--"},
		"empty": {curlInt64(14), nil, ""},
	} {
		for step, change := range map[string]func(path string) error{
			"rewritten": func(path string) error { return os.WriteFile(path, []byte("swapped swapped"), 0o600) },
			"grown":     func(path string) error { return os.WriteFile(path, []byte("--raw-marker--more"), 0o600) },
			"removed":   os.Remove,
		} {
			t.Run(name+"/"+step, func(t *testing.T) {
				e := newCurlApprovalEnv(t)
				e.device(t)
				path := filepath.Join(e.root, "raw-name.bin")
				curlPut(t, path, "--raw-marker--")
				body := "unset"
				e.rec.setReply(func(r *http.Request) (*http.Response, error) {
					if (r.Body == http.NoBody) != (tc.want == "") {
						t.Errorf("body is %T", r.Body)
					}
					raw, err := io.ReadAll(r.Body)
					body = string(raw)
					return curlTestResponse(http.StatusOK, "{}"), err
				})
				x, _ := e.approve(t, CurlRequest{URL: "https://api.example.com/v1/x", Method: http.MethodPut,
					Files: []CurlFile{{Path: "raw-name.bin", As: "raw", Offset: tc.offset, Length: tc.length}}})
				if err := change(path); err != nil {
					t.Fatal(err)
				}
				out, audit, err := x.Run(context.Background())
				if err != nil || e.rec.count() != 1 || body != tc.want || audit.ReqBytes != int64(len(tc.want)) || e.rec.last().ContentLength != audit.ReqBytes {
					t.Fatalf("sent %q (%d requests, %d bytes), %v", body, e.rec.count(), audit.ReqBytes, err)
				}
				for _, text := range curlManagedTexts(out, audit, err) {
					if strings.Contains(text, "raw-") {
						t.Fatalf("the result carries file content or its name: %q", text)
					}
				}
			})
		}
	}
}

// A raw request that could not be sent is never asked for.
func TestCurlApprovalRawRefusals(t *testing.T) {
	e := newCurlApprovalEnv(t)
	e.device(t)
	e.slot(wshttpauth.Slot{ID: "slt_ctype", Name: "ctype", TargetURL: "https://h.example/", Method: wshttpauth.Header, Field: "Content-Type"}, curlManagedValue(httpAuthSecret(t, "")))
	curlPut(t, filepath.Join(e.root, "input.bin"), "0123456789")
	curlPut(t, filepath.Join(e.root, "http-auth.json"), "{}")
	curlSparse(t, filepath.Join(e.root, "large.bin"), curlFileCap+1, nil)
	const url = "https://api.example.com/v1/x"
	whole := []CurlFile{{Path: "input.bin", As: "raw"}}
	for name, req := range map[string]CurlRequest{
		"negative offset":    {URL: url, Files: []CurlFile{{Path: "input.bin", As: "raw", Offset: curlInt64(-1)}}},
		"offset past end":    {URL: url, Files: []CurlFile{{Path: "input.bin", As: "raw", Offset: curlInt64(11)}}},
		"length past end":    {URL: url, Files: []CurlFile{{Path: "input.bin", As: "raw", Offset: curlInt64(1), Length: curlInt64(10)}}},
		"over the cap":       {URL: url, Files: []CurlFile{{Path: "large.bin", As: "raw"}}},
		"beside a body":      {URL: url, Body: "", Files: whole},
		"range elsewhere":    {URL: url, Files: []CurlFile{{Path: "input.bin", As: "multipart", Field: "f", Offset: curlInt64(0)}}},
		"protected":          {URL: url, Files: []CurlFile{{Path: "http-auth.json", As: "raw", Length: curlInt64(0)}}},
		"generated type":     {URL: "https://h.example/x", Files: whole},
		"generated, by mime": {URL: "https://h.example/x", Files: []CurlFile{{Path: "input.bin", As: "raw", MIME: "video/mp4", Length: curlInt64(0)}}},
	} {
		req.Method = http.MethodPut
		x := e.prepare(t, req)
		if res, err := x.Preflight(context.Background()); err == nil || res.PendingID != "" || res.Granted != nil {
			t.Fatalf("%s: preflight = %+v, %v", name, res, err)
		}
		e.requireUnsent(t, x)
	}
	// A caller value at the slot's injection point is refused before that.
	for target, header := range map[string]string{url: "authorization", "https://h.example/x": "content-type"} {
		if _, err := e.d.PrepareCurl(e.session, CurlRequest{URL: target, Method: http.MethodPut, Files: whole, Headers: map[string]string{header: "video/mp4"}}); err == nil {
			t.Fatalf("prepared a caller %s header at the injection point", header)
		}
	}
	if e.broker.asked() != 0 {
		t.Fatal("asked for an unsendable request")
	}
}
