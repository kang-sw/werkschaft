package wsdashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const httpAuthRouteHostPort = "127.0.0.1:47011"

// httpAuthRouteHost is an agent host that records grant-on-save calls.
type httpAuthRouteHost struct {
	mu       sync.Mutex
	grants   map[string][]string
	grantErr error
}

func (h *httpAuthRouteHost) Handler() http.Handler                  { return http.NotFoundHandler() }
func (h *httpAuthRouteHost) Start(func(replyID, project string))    {}
func (h *httpAuthRouteHost) InboxChanged(string)                    {}
func (h *httpAuthRouteHost) Close()                                 {}
func (h *httpAuthRouteHost) SetCurlSlotValidator(func(string) bool) {}
func (h *httpAuthRouteHost) PurgeCurlSlot(string) error             { return nil }

func (h *httpAuthRouteHost) GrantCurlSlot(id, slot string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.grantErr != nil {
		return h.grantErr
	}
	if h.grants == nil {
		h.grants = map[string][]string{}
	}
	h.grants[id] = append(h.grants[id], slot)
	return nil
}

func (h *httpAuthRouteHost) granted(id string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.grants[id])
}

type httpAuthStatusErr int

func (e httpAuthStatusErr) Error() string   { return "grant refused" }
func (e httpAuthStatusErr) HTTPStatus() int { return int(e) }

type httpAuthRouteFixture struct {
	*pageFixture
	host  *httpAuthRouteHost
	store *wshttpauth.Store
	// secrets lists every synthetic secret sent, so each response can be
	// checked for an echo.
	secrets []string
}

func newHTTPAuthRouteFixture(t *testing.T, options ...func(*DaemonOptions)) *httpAuthRouteFixture {
	t.Helper()
	host := &httpAuthRouteHost{}
	f := startPageFixture(t, append(options, func(o *DaemonOptions) { o.Agents = host })...)
	authDir := filepath.Join(wstestutil.CanonicalTempDir(t), "auth")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	k, _ := wssecret.OpenWithProtector(authDir, wssecret.MachineProtector(wssecret.ProtectorMachineID,
		func() string { return "0123456789abcdef0123456789abcdef" }))
	if k == nil {
		t.Fatal("no keyring handle")
	}
	store := wshttpauth.NewWithKeyring(authDir, 1, host.PurgeCurlSlot, k)
	f.d.httpAuth = newHTTPAuth(store, nil, 1, curlTestNetwork(), nil)
	return &httpAuthRouteFixture{pageFixture: f, host: host, store: store}
}

func (f *httpAuthRouteFixture) secret(t *testing.T) string {
	s := httpAuthSecret(t, "")
	f.secrets = append(f.secrets, s)
	return s
}

// call drives the handler as the dashboard's own local page.
func (f *httpAuthRouteFixture) call(t *testing.T, method, sub string, body any) (int, map[string]json.RawMessage) {
	t.Helper()
	var raw string
	switch b := body.(type) {
	case nil:
	case string:
		raw = b
	default:
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(data)
	}
	req := httptest.NewRequest(method, "http://"+httpAuthRouteHostPort+httpAuthRoutePrefix+"/"+sub, strings.NewReader(raw))
	req.RemoteAddr = "127.0.0.1:50123"
	req.Host = httpAuthRouteHostPort
	req.Header.Set("Origin", "http://"+httpAuthRouteHostPort)
	return f.serve(t, req)
}

func (f *httpAuthRouteFixture) serve(t *testing.T, req *http.Request) (int, map[string]json.RawMessage) {
	t.Helper()
	w := httptest.NewRecorder()
	f.d.handleHTTPAuth(w, req)
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	text := w.Body.String()
	for _, s := range f.secrets {
		if strings.Contains(text, s) {
			t.Fatalf("response echoed a secret (status %d)", w.Code)
		}
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("non-JSON response %d: %v", w.Code, err)
	}
	if w.Code != http.StatusOK && len(out) != 1 {
		t.Fatalf("error body must be exactly {error}: %s", text)
	}
	return w.Code, out
}

func httpAuthRouteCode(out map[string]json.RawMessage) string {
	var code string
	_ = json.Unmarshal(out["error"], &code)
	return code
}

func (f *httpAuthRouteFixture) expectError(t *testing.T, sub string, body any, status int, code string) {
	t.Helper()
	gotStatus, out := f.call(t, http.MethodPost, sub, body)
	if gotStatus != status || httpAuthRouteCode(out) != code {
		t.Fatalf("%s: %d %v, want %d %s", sub, gotStatus, httpAuthRouteCode(out), status, code)
	}
}

type httpAuthRegistered struct {
	Nonce    string            `json:"nonce"`
	Existing *wshttpauth.Slot  `json:"existing"`
	Request  *HTTPAuthProposal `json:"request"`
}

func (f *httpAuthRouteFixture) register(t *testing.T, requestID, slotID string) httpAuthRegistered {
	t.Helper()
	status, out := f.call(t, http.MethodPost, "registrations", map[string]string{"request_id": requestID, "slot_id": slotID})
	if status != http.StatusOK {
		t.Fatalf("register(%q,%q): %d %s", requestID, slotID, status, httpAuthRouteCode(out))
	}
	raw, _ := json.Marshal(out)
	var reg httpAuthRegistered
	if err := json.Unmarshal(raw, &reg); err != nil || len(reg.Nonce) != 2*httpAuthNonceLen {
		t.Fatalf("registration = %s %v", raw, err)
	}
	return reg
}

type httpAuthSaved struct {
	Slot       wshttpauth.Slot `json:"slot"`
	Granted    *bool           `json:"granted"`
	GrantError string          `json:"grant_error"`
}

func (f *httpAuthRouteFixture) save(t *testing.T, body map[string]any) httpAuthSaved {
	t.Helper()
	status, out := f.call(t, http.MethodPost, "save", body)
	if status != http.StatusOK {
		t.Fatalf("save: %d %s", status, httpAuthRouteCode(out))
	}
	raw, _ := json.Marshal(out)
	var saved httpAuthSaved
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	return saved
}

func httpAuthRouteProfile(name, target string) wshttpauth.Slot {
	return wshttpauth.Slot{Name: name, TargetURL: target, Method: wshttpauth.Bearer, Visibility: wshttpauth.ExplicitGrant}
}

func TestHTTPAuthRouteAccessAndStrictBodies(t *testing.T) {
	f := newHTTPAuthRouteFixture(t)

	// Not local: the prefix does not exist.
	for _, remote := range []string{"192.0.2.10:5000"} {
		req := httptest.NewRequest(http.MethodGet, "http://"+httpAuthRouteHostPort+httpAuthRoutePrefix+"/slots", nil)
		req.RemoteAddr = remote
		req.Host = httpAuthRouteHostPort
		if status, out := f.serve(t, req); status != http.StatusNotFound || httpAuthRouteCode(out) != "not_found" {
			t.Fatalf("remote GET: %d %v", status, out)
		}
	}
	// A local write without the dashboard Origin is refused.
	req := httptest.NewRequest(http.MethodPost, "http://"+httpAuthRouteHostPort+httpAuthRoutePrefix+"/registrations", strings.NewReader(`{}`))
	req.RemoteAddr, req.Host = "127.0.0.1:5000", httpAuthRouteHostPort
	req.Header.Set("Origin", "http://evil.example")
	if status, out := f.serve(t, req); status != http.StatusForbidden || httpAuthRouteCode(out) != "cross_origin" {
		t.Fatalf("cross-origin write: %d %v", status, out)
	}

	status, out := f.call(t, http.MethodGet, "slots", nil)
	if status != http.StatusOK || string(out["slots"]) != "[]" || string(out["linked_key_configured"]) != "false" {
		t.Fatalf("slots: %d %s", status, out["slots"])
	}
	if status, out := f.call(t, http.MethodGet, "requests", nil); status != http.StatusOK || string(out["requests"]) != "[]" {
		t.Fatalf("requests: %d %s", status, out["requests"])
	}
	if status, _ := f.call(t, http.MethodPost, "slots", `{}`); status != http.StatusMethodNotAllowed {
		t.Fatalf("POST slots: %d", status)
	}
	if status, _ := f.call(t, http.MethodGet, "save", nil); status != http.StatusMethodNotAllowed {
		t.Fatalf("GET save: %d", status)
	}
	if status, _ := f.call(t, http.MethodGet, "oauth/device/start", nil); status != http.StatusMethodNotAllowed {
		t.Fatalf("GET oauth/device/start: %d", status)
	}
	if status, _ := f.call(t, http.MethodGet, "oauth/unknown", nil); status != http.StatusNotFound {
		t.Fatalf("unknown route: %d", status)
	}
	for _, body := range []string{``, `{`, `{"request_id":"x","extra":1}`, `{} {}`, `[]`} {
		f.expectError(t, "registrations", body, http.StatusBadRequest, "invalid_json")
	}
	f.expectError(t, "save", `{"nonce":"`+strings.Repeat("a", httpAuthBodyMax)+`"}`, http.StatusRequestEntityTooLarge, "payload_too_large")
}

func TestHTTPAuthRouteSettingsCreateEditDelete(t *testing.T) {
	f := newHTTPAuthRouteFixture(t)
	profile := httpAuthRouteProfile("api", "https://api.example.test/v1")

	reg := f.register(t, "", "")
	if reg.Existing != nil || reg.Request != nil {
		t.Fatalf("create registration carried context: %+v", reg)
	}
	f.expectError(t, "save", map[string]any{"nonce": reg.Nonce, "profile": profile}, http.StatusBadRequest, "secret_required")
	// The refused attempt spent the nonce: a retry needs a fresh one.
	first := f.secret(t)
	f.expectError(t, "save", map[string]any{"nonce": reg.Nonce, "profile": profile, "secret": map[string]string{"value": first}}, http.StatusForbidden, "invalid_nonce")
	device := profile
	device.Method = wshttpauth.Device
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", "").Nonce, "profile": device, "secret": map[string]string{"value": first}},
		http.StatusBadRequest, "interactive_oauth_unsupported")
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", "").Nonce, "profile": profile, "secret": map[string]string{"value": first}, "grant_session": true},
		http.StatusBadRequest, "grant_requires_request")
	saved := f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce, "profile": profile, "secret": map[string]string{"value": first}})
	if !strings.HasPrefix(saved.Slot.ID, "slt_") || saved.Granted != nil {
		t.Fatalf("created = %+v", saved)
	}
	if _, m, _, err := f.store.Lookup(saved.Slot.ID); err != nil || m.Value.Reveal() != first {
		t.Fatalf("stored material mismatch: %v", err)
	}

	// A create nonce cannot edit, and an edit nonce binds the slot ID.
	edit := saved.Slot
	edit.Alias = "apiedit"
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", "").Nonce, "slot_id": edit.ID, "profile": edit, "keep_secret": true},
		http.StatusForbidden, "invalid_nonce")
	reg = f.register(t, "", edit.ID)
	if reg.Existing == nil || reg.Existing.ID != edit.ID {
		t.Fatalf("edit registration = %+v", reg)
	}
	staleNonce := f.register(t, "", edit.ID).Nonce
	staleDelete := f.register(t, "", edit.ID).Nonce
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", edit.ID).Nonce, "slot_id": edit.ID, "profile": edit},
		http.StatusBadRequest, "secret_required")
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", edit.ID).Nonce, "slot_id": edit.ID, "profile": edit, "keep_secret": true, "secret": map[string]string{"value": first}},
		http.StatusBadRequest, "secret_conflict")
	if got := f.save(t, map[string]any{"nonce": reg.Nonce, "slot_id": edit.ID, "profile": edit, "keep_secret": true}); got.Slot.Alias != "apiedit" {
		t.Fatalf("metadata edit = %+v", got)
	}
	f.expectError(t, "save", map[string]any{"nonce": staleNonce, "slot_id": edit.ID, "profile": edit, "keep_secret": true}, http.StatusConflict, "stale")
	moved := edit
	moved.TargetURL = "https://other.example.test/v1"
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", edit.ID).Nonce, "slot_id": edit.ID, "profile": moved, "keep_secret": true},
		http.StatusBadRequest, "secret_required")

	// The former built-in slot is an unknown ID.
	f.expectError(t, "registrations", map[string]string{"slot_id": wshttpauth.LinkedOpenRouterID}, http.StatusNotFound, "slot_not_found")
	f.expectError(t, "registrations", map[string]string{"slot_id": "slt_" + strings.Repeat("0", 32)}, http.StatusNotFound, "slot_not_found")

	f.expectError(t, "delete", map[string]string{"slot_id": edit.ID, "nonce": staleDelete}, http.StatusConflict, "stale")
	status, out := f.call(t, http.MethodPost, "delete", map[string]string{"slot_id": edit.ID, "nonce": f.register(t, "", edit.ID).Nonce})
	if status != http.StatusOK || string(out["deleted"]) != `"`+edit.ID+`"` {
		t.Fatalf("delete: %d %v", status, out)
	}
	if _, _, _, err := f.store.Lookup(edit.ID); !errors.Is(err, wshttpauth.ErrNotFound) {
		t.Fatalf("slot survived delete: %v", err)
	}
}

func TestHTTPAuthRouteRequestSaveAndGrant(t *testing.T) {
	f := newHTTPAuthRouteFixture(t)
	id := requestHTTPAuth(t, f.d, httpAuthTestRecipe())

	status, out := f.call(t, http.MethodGet, "requests", nil)
	var pending []HTTPAuthProposal
	if status != http.StatusOK || json.Unmarshal(out["requests"], &pending) != nil || len(pending) != 1 || pending[0].ID != id {
		t.Fatalf("requests: %d %s", status, out["requests"])
	}
	reg := f.register(t, id, "")
	if reg.Request == nil || reg.Request.ID != id || reg.Request.Recipe.Slot != "example" || reg.Existing != nil {
		t.Fatalf("registration = %+v", reg)
	}
	recipe := reg.Request.Recipe
	secret := f.secret(t)

	// Locked fields from the trusted recipe cannot be edited.
	for _, mutate := range []func(*wshttpauth.Slot){
		func(s *wshttpauth.Slot) { s.TargetURL = "https://evil.example.test/v1" },
		func(s *wshttpauth.Slot) { s.Name = "renamed" },
		func(s *wshttpauth.Slot) { s.Alias = "other" },
		func(s *wshttpauth.Slot) { s.ID = "slt_" + strings.Repeat("1", 32) },
		func(s *wshttpauth.Slot) { s.Prefix = "Token" },
	} {
		prof := wshttpauth.Slot{Method: wshttpauth.Bearer}
		mutate(&prof)
		f.expectError(t, "save", map[string]any{"nonce": f.register(t, id, "").Nonce, "request_id": id, "profile": prof, "secret": map[string]string{"value": secret}},
			http.StatusBadRequest, "locked_field")
	}
	shared := wshttpauth.Slot{Visibility: wshttpauth.DefaultShared}
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, id, "").Nonce, "request_id": id, "profile": shared, "secret": map[string]string{"value": secret}, "grant_session": true},
		http.StatusBadRequest, "grant_requires_explicit_grant")
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, id, "").Nonce, "request_id": id, "profile": wshttpauth.Slot{Method: wshttpauth.PKCE}, "secret": map[string]string{"value": secret}},
		http.StatusBadRequest, "interactive_oauth_unsupported")
	// The nonce binds the request it was minted for.
	other := httpAuthTestRecipe()
	other.Slot = "other"
	otherID := requestHTTPAuth(t, f.d, other)
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, otherID, "").Nonce, "request_id": id, "profile": wshttpauth.Slot{}, "secret": map[string]string{"value": secret}},
		http.StatusForbidden, "invalid_nonce")

	// The owner overrides the method: the owner's injection applies, the
	// target, name, and alias stay locked.
	saved := f.save(t, map[string]any{"nonce": reg.Nonce, "request_id": id, "grant_session": true,
		"profile": wshttpauth.Slot{Method: wshttpauth.Header, Field: "X-Api-Key"}, "secret": map[string]string{"value": secret}})
	if saved.Slot.Method != wshttpauth.Header || saved.Slot.Field != "X-Api-Key" || saved.Slot.TargetURL != recipe.TargetURL || saved.Slot.Name != "example" ||
		saved.Granted == nil || !*saved.Granted || saved.GrantError != "" {
		t.Fatalf("saved = %+v", saved)
	}
	if got := f.host.granted(httpAuthTestRequester); !slices.Equal(got, []string{saved.Slot.ID}) {
		t.Fatalf("grants = %v", got)
	}
	outcomes := waitHTTPAuthOutcomes(t, f.d, httpAuthTestRequester, 1)
	if outcomes[0].RequestID != id || outcomes[0].Status != HTTPAuthProposalSaved || outcomes[0].AuthMethod != wshttpauth.Header {
		t.Fatalf("outcome = %+v", outcomes[0])
	}
	f.expectError(t, "registrations", map[string]string{"request_id": id}, http.StatusNotFound, "request_not_found")

	// A failed grant is reported honestly; the save and decision stand.
	f.host.mu.Lock()
	f.host.grantErr = httpAuthStatusErr(http.StatusConflict)
	f.host.mu.Unlock()
	got := f.save(t, map[string]any{"nonce": f.register(t, otherID, "").Nonce, "request_id": otherID, "grant_session": true,
		"profile": wshttpauth.Slot{}, "secret": map[string]string{"value": secret}})
	if got.Granted == nil || *got.Granted || got.GrantError != "session_not_running" || got.Slot.ID == "" {
		t.Fatalf("partial grant = %+v", got)
	}
	if _, _, _, err := f.store.Lookup(got.Slot.ID); err != nil {
		t.Fatalf("slot not saved: %v", err)
	}
	// Without grant_session nothing is granted.
	third := httpAuthTestRecipe()
	third.Slot = "third"
	thirdID := requestHTTPAuth(t, f.d, third)
	f.host.mu.Lock()
	f.host.grantErr = nil
	f.host.mu.Unlock()
	if got := f.save(t, map[string]any{"nonce": f.register(t, thirdID, "").Nonce, "request_id": thirdID, "profile": wshttpauth.Slot{}, "secret": map[string]string{"value": secret}}); got.Granted != nil {
		t.Fatalf("implicit grant: %+v", got)
	}
	if got := f.host.granted(httpAuthTestRequester); len(got) != 1 {
		t.Fatalf("grants changed without a choice: %v", got)
	}
}

func TestHTTPAuthRouteRequestMutationAndReject(t *testing.T) {
	f := newHTTPAuthRouteFixture(t)
	first := f.secret(t)
	existing := f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce,
		"profile": httpAuthRouteProfile("example", "https://old.example.test/v1"), "secret": map[string]string{"value": first}}).Slot

	recipe := httpAuthTestRecipe()
	recipe.TargetSlotID = existing.ID
	id := requestHTTPAuth(t, f.d, recipe)
	reg := f.register(t, id, existing.ID)
	if reg.Existing == nil || reg.Existing.TargetURL != existing.TargetURL || reg.Request.Recipe.TargetSlotID != existing.ID {
		t.Fatalf("mutation registration = %+v", reg)
	}
	f.expectError(t, "registrations", map[string]string{"request_id": id, "slot_id": "slt_" + strings.Repeat("2", 32)}, http.StatusBadRequest, "slot_mismatch")
	base := func(nonce string) map[string]any {
		return map[string]any{"nonce": nonce, "request_id": id, "profile": wshttpauth.Slot{}}
	}
	with := func(m map[string]any, kv ...any) map[string]any {
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	f.expectError(t, "save", with(base(f.register(t, id, "").Nonce), "keep_secret", true, "confirm_secret_reuse", true), http.StatusBadRequest, "confirm_mutation_required")
	f.expectError(t, "save", with(base(f.register(t, id, "").Nonce), "keep_secret", true, "confirm_mutation", true), http.StatusBadRequest, "confirm_secret_reuse_required")
	f.expectError(t, "save", with(base(f.register(t, id, "").Nonce), "keep_secret", true, "confirm_mutation", true, "confirm_secret_reuse", true,
		"profile", wshttpauth.Slot{Method: wshttpauth.Header, Field: "X-Api-Key"}), http.StatusBadRequest, "secret_reuse_forbidden")
	f.expectError(t, "save", with(base(f.register(t, id, "").Nonce), "confirm_mutation", true), http.StatusBadRequest, "secret_required")

	// A settings edit after the nonce was minted makes it stale.
	stale := f.register(t, id, "").Nonce
	edit := existing
	edit.Alias = "renamed"
	f.save(t, map[string]any{"nonce": f.register(t, "", existing.ID).Nonce, "slot_id": existing.ID, "profile": edit, "keep_secret": true})
	f.expectError(t, "save", with(base(stale), "keep_secret", true, "confirm_mutation", true, "confirm_secret_reuse", true), http.StatusConflict, "stale")

	// With both consents the stored secret moves to the requested target.
	saved := f.save(t, with(base(f.register(t, id, "").Nonce), "keep_secret", true, "confirm_mutation", true, "confirm_secret_reuse", true))
	if saved.Slot.ID != existing.ID || saved.Slot.TargetURL == existing.TargetURL || saved.Slot.Alias != "" {
		t.Fatalf("mutated = %+v", saved.Slot)
	}
	if _, m, _, err := f.store.Lookup(existing.ID); err != nil || m.Value.Reveal() != first {
		t.Fatalf("reused secret lost: %v", err)
	}

	// A missing target still lets the owner reject.
	missing := httpAuthTestRecipe()
	missing.Slot = "gone"
	missing.TargetSlotID = "slt_" + strings.Repeat("3", 32)
	missingID := requestHTTPAuth(t, f.d, missing)
	reg = f.register(t, missingID, "")
	if reg.Existing != nil {
		t.Fatalf("missing target has existing: %+v", reg.Existing)
	}
	f.expectError(t, "save", map[string]any{"nonce": reg.Nonce, "request_id": missingID, "confirm_mutation": true, "profile": wshttpauth.Slot{}, "secret": map[string]string{"value": first}},
		http.StatusNotFound, "slot_not_found")
	f.expectError(t, "reject", map[string]string{"request_id": missingID, "nonce": f.register(t, "", existing.ID).Nonce}, http.StatusForbidden, "invalid_nonce")
	status, out := f.call(t, http.MethodPost, "reject", map[string]string{"request_id": missingID, "nonce": f.register(t, missingID, "").Nonce})
	if status != http.StatusOK || string(out["status"]) != `"`+HTTPAuthProposalCancelled+`"` {
		t.Fatalf("reject: %d %v", status, out)
	}
	waitHTTPAuthOutcomes(t, f.d, httpAuthTestRequester, 2)
	f.expectError(t, "registrations", map[string]string{"request_id": missingID}, http.StatusNotFound, "request_not_found")
}

func TestHTTPAuthRouteRequestKeepsForgeMappingOnlyForSameTarget(t *testing.T) {
	f := newHTTPAuthRouteFixture(t)
	const gitHost = "git.example.test"
	target, apiHost, err := wshttpauth.ForgeTarget(wshttpauth.ForgeGitLab, gitHost)
	if err != nil {
		t.Fatal(err)
	}
	profile := httpAuthRouteProfile("example", target)
	profile.GitHost, profile.APIHost = gitHost, apiHost
	existing := f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce,
		"profile": profile, "secret": map[string]string{"value": f.secret(t)}}).Slot

	mutate := func(targetURL string) wshttpauth.Slot {
		recipe := httpAuthTestRecipe()
		recipe.TargetSlotID, recipe.TargetURL = existing.ID, targetURL
		id := requestHTTPAuth(t, f.d, recipe)
		return f.save(t, map[string]any{"nonce": f.register(t, id, "").Nonce, "request_id": id,
			"profile": wshttpauth.Slot{}, "keep_secret": true, "confirm_mutation": true, "confirm_secret_reuse": true}).Slot
	}
	if got := mutate(target); got.GitHost != gitHost || got.APIHost != apiHost {
		t.Fatalf("same target mapping = %q %q", got.GitHost, got.APIHost)
	}
	if got := mutate("https://other.example.test/v1"); got.TargetURL == target || got.GitHost != "" || got.APIHost != "" {
		t.Fatalf("changed target = %+v", got)
	}
}

// httpAuthRouteKey is an account key source that can be unconfigured.
type httpAuthRouteKey struct {
	curlTestSource
	configured atomic.Bool
	generation atomic.Uint64
}

func (s *httpAuthRouteKey) OpenRouterKeyGeneration() uint64 { return s.generation.Load() }
func (s *httpAuthRouteKey) OpenRouterUsageMeta() (bool, string, bool, uint64) {
	return s.configured.Load(), "", false, s.generation.Load()
}

// requireLinkedProvider checks one slot response's link marker.
func requireLinkedProvider(t *testing.T, raw json.RawMessage, want string) {
	t.Helper()
	var slot map[string]json.RawMessage
	if err := json.Unmarshal(raw, &slot); err != nil {
		t.Fatal(err)
	}
	if string(slot["linked_provider"]) != want || slot["provider_ref"] != nil {
		t.Fatalf("slot response = %s, want linked_provider %q", raw, want)
	}
}

func TestHTTPAuthRouteLinkedSlotLifecycle(t *testing.T) {
	f := newHTTPAuthRouteFixture(t)
	key := &httpAuthRouteKey{}
	f.d.httpAuth.source = key
	f.d.httpAuth.bindDelegation(&curlApprovalSettings{}, nil, nil)
	profile := httpAuthRouteProfile("openrouter", "https://openrouter.ai/api")
	profile.Alias, profile.Visibility = "openrouter", ""
	create := func(kv ...any) map[string]any {
		body := map[string]any{"nonce": f.register(t, "", "").Nonce, "profile": profile, "linked_provider": "openrouter"}
		for i := 0; i < len(kv); i += 2 {
			body[kv[i].(string)] = kv[i+1]
		}
		return body
	}

	// Creating a link needs the account key and carries nothing secret.
	f.expectError(t, "save", create(), http.StatusConflict, "linked_key_missing")
	key.configured.Store(true)
	secret := map[string]string{"value": f.secret(t)}
	f.expectError(t, "save", create("secret", secret), http.StatusBadRequest, "secret_conflict")
	f.expectError(t, "save", create("oauth_flow_id", "flow"), http.StatusBadRequest, "secret_conflict")
	f.expectError(t, "save", create("linked_provider", "openrouter_voice"), http.StatusBadRequest, "invalid_profile")
	f.expectError(t, "save", create("linked_provider", ""), http.StatusBadRequest, "secret_required")
	f.expectError(t, "save", create("profile", httpAuthRouteProfile("other", "https://api.example.test/")), http.StatusBadRequest, "invalid_profile")
	for _, member := range []string{"linked_provider", "provider_ref"} {
		f.expectError(t, "save", create("profile", map[string]string{"slot": "x", member: "openrouter"}), http.StatusBadRequest, "invalid_json")
	}
	id := requestHTTPAuth(t, f.d, httpAuthTestRecipe())
	f.expectError(t, "save", create("nonce", f.register(t, id, "").Nonce, "request_id", id), http.StatusBadRequest, "linked_requires_settings")
	if slots, err := f.store.List(); err != nil || len(slots) != 0 {
		t.Fatalf("a refused link stored %v, %v", slots, err)
	}

	status, out := f.call(t, http.MethodPost, "save", create())
	if status != http.StatusOK {
		t.Fatalf("link: %d %s", status, httpAuthRouteCode(out))
	}
	requireLinkedProvider(t, out["slot"], `"openrouter"`)
	var linked wshttpauth.Slot
	if err := json.Unmarshal(out["slot"], &linked); err != nil || !strings.HasPrefix(linked.ID, "slt_") || linked.Visibility != wshttpauth.ExplicitGrant {
		t.Fatalf("linked slot = %+v, %v", linked, err)
	}
	ordinary := f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce, "profile": httpAuthRouteProfile("api", "https://api.example.test/"), "secret": secret}).Slot

	// The link stays editable and deletable without the account key.
	key.configured.Store(false)
	status, out = f.call(t, http.MethodGet, "slots", nil)
	var views []json.RawMessage
	if status != http.StatusOK || json.Unmarshal(out["slots"], &views) != nil || len(views) != 2 || string(out["linked_key_configured"]) != "false" {
		t.Fatalf("slots: %d %v", status, out)
	}
	for _, view := range views {
		want := ""
		if strings.Contains(string(view), linked.ID) {
			want = `"openrouter"`
		}
		requireLinkedProvider(t, view, want)
	}
	status, out = f.call(t, http.MethodPost, "registrations", map[string]string{"slot_id": linked.ID})
	if status != http.StatusOK {
		t.Fatalf("edit registration: %d %s", status, httpAuthRouteCode(out))
	}
	requireLinkedProvider(t, out["existing"], `"openrouter"`)
	edit := func(slot wshttpauth.Slot, kv ...any) map[string]any {
		return create(append([]any{"nonce", f.register(t, "", slot.ID).Nonce, "slot_id", slot.ID, "profile", slot, "linked_provider", ""}, kv...)...)
	}
	for _, target := range []string{"https://openrouter.ai/api/v1/models", "https://openrouter.ai/"} {
		linked.TargetURL = target
		if got := f.save(t, edit(linked)); got.Slot.TargetURL != target {
			t.Fatalf("path edit = %+v", got.Slot)
		}
	}
	if slot, _, generation, err := f.store.Lookup(linked.ID); err != nil || !slot.Linked || generation != 3 {
		t.Fatalf("edited link: linked %v, generation %d, %v", slot.Linked, generation, err)
	}
	f.expectError(t, "save", edit(linked, "secret", secret), http.StatusForbidden, "read_only")
	for _, change := range []func(*wshttpauth.Slot){
		func(s *wshttpauth.Slot) { s.TargetURL = "https://evil.example.test/" },
		func(s *wshttpauth.Slot) { s.TargetURL = "https://openrouter.ai:8443/" },
		func(s *wshttpauth.Slot) { s.Method, s.Field = wshttpauth.Header, "X-Api-Key" },
	} {
		moved := linked
		change(&moved)
		f.expectError(t, "save", edit(moved, "keep_secret", true), http.StatusForbidden, "read_only")
	}
	f.expectError(t, "save", edit(ordinary, "linked_provider", "openrouter", "keep_secret", true), http.StatusForbidden, "read_only")

	// A delegation nonce ends with the key it was minted for.
	nonce := f.delegationNonce(t, linked.ID)
	key.generation.Add(1)
	f.expectError(t, "delegation", map[string]any{"slot_id": linked.ID, "delegable": true, "nonce": nonce}, http.StatusConflict, "stale")
	f.delegate(t, linked.ID, true)

	if status, out := f.call(t, http.MethodPost, "delete", map[string]string{"slot_id": linked.ID, "nonce": f.register(t, "", linked.ID).Nonce}); status != http.StatusOK {
		t.Fatalf("delete: %d %s", status, httpAuthRouteCode(out))
	}
}

// A request that names a linked slot cannot retarget it, and the owner is not
// shown the slot but can still reject the request.
func TestHTTPAuthRouteRequestCannotChangeALinkedSlot(t *testing.T) {
	f := newHTTPAuthRouteFixture(t)
	key := &httpAuthRouteKey{}
	key.configured.Store(true)
	f.d.httpAuth.source = key
	linked := f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce, "linked_provider": "openrouter",
		"profile": httpAuthRouteProfile("openrouter", "https://openrouter.ai/")}).Slot
	recipe := httpAuthTestRecipe()
	recipe.Slot, recipe.TargetSlotID = linked.Name, linked.ID
	id := requestHTTPAuth(t, f.d, recipe)
	if reg := f.register(t, id, ""); reg.Existing != nil || reg.Request == nil {
		t.Fatalf("registration = %+v", reg)
	}
	for _, consent := range []map[string]any{
		{"secret": map[string]string{"value": f.secret(t)}},
		{"keep_secret": true, "confirm_secret_reuse": true},
	} {
		consent["nonce"], consent["request_id"], consent["confirm_mutation"], consent["profile"] = f.register(t, id, "").Nonce, id, true, wshttpauth.Slot{}
		f.expectError(t, "save", consent, http.StatusForbidden, "read_only")
	}
	if slot, _, generation, err := f.store.Lookup(linked.ID); err != nil || !slot.Linked || generation != 1 || slot.TargetURL != linked.TargetURL {
		t.Fatalf("linked slot after the refusal = %+v, %d, %v", slot, generation, err)
	}
	if status, out := f.call(t, http.MethodPost, "reject", map[string]string{"request_id": id, "nonce": f.register(t, id, "").Nonce}); status != http.StatusOK {
		t.Fatalf("reject: %d %s", status, httpAuthRouteCode(out))
	}
}

// httpAuthNoSecretStore reports one slot as stored without its secret.
type httpAuthNoSecretStore struct {
	*wshttpauth.Store
	id string
}

func (s httpAuthNoSecretStore) Lookup(id string) (wshttpauth.Slot, wshttpauth.Material, uint64, error) {
	slot, m, generation, err := s.Store.Lookup(id)
	if err == nil && id == s.id {
		return slot, wshttpauth.Material{}, generation, wshttpauth.ErrNoSecret
	}
	return slot, m, generation, err
}

func TestHTTPAuthRouteRepairsSlotWithoutSecret(t *testing.T) {
	f := newHTTPAuthRouteFixture(t)
	slot := f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce,
		"profile": httpAuthRouteProfile("api", "https://api.example.test/"), "secret": map[string]string{"value": f.secret(t)}}).Slot
	f.d.httpAuth.store = httpAuthNoSecretStore{Store: f.store, id: slot.ID}
	reg := f.register(t, "", slot.ID)
	if reg.Existing == nil || reg.Existing.ID != slot.ID {
		t.Fatalf("registration = %+v", reg)
	}
	f.save(t, map[string]any{"nonce": reg.Nonce, "slot_id": slot.ID, "profile": slot, "secret": map[string]string{"value": f.secret(t)}})
	if status, out := f.call(t, http.MethodPost, "delete", map[string]string{"slot_id": slot.ID, "nonce": f.register(t, "", slot.ID).Nonce}); status != http.StatusOK {
		t.Fatalf("delete: %d %s", status, httpAuthRouteCode(out))
	}
}

// httpAuthFailingStore makes every save fail with an unrecognized error.
type httpAuthFailingStore struct {
	*wshttpauth.Store
	err error
}

func (s httpAuthFailingStore) SaveIfGeneration(wshttpauth.Slot, wshttpauth.Material, uint64) (wshttpauth.Slot, error) {
	return wshttpauth.Slot{}, s.err
}

func TestHTTPAuthRouteUnexpectedErrorLogsClassOnly(t *testing.T) {
	log := &syncLogBuf{}
	f := newHTTPAuthRouteFixture(t, func(o *DaemonOptions) { o.Log = log })
	const marker = "synthetic-error-detail"
	f.d.httpAuth.store = httpAuthFailingStore{Store: f.store, err: errors.New(marker)}
	secret := f.secret(t)
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", "").Nonce,
		"profile": httpAuthRouteProfile("example", "https://api.example.test/v1"), "secret": map[string]string{"value": secret}},
		http.StatusInternalServerError, "internal")

	text := log.String()
	if !strings.Contains(text, "dashboard: HTTP auth route save: unexpected error class *errors.errorString\n") {
		t.Fatal("missing fixed diagnostic line")
	}
	for _, v := range []string{marker, secret, "api.example.test"} {
		if strings.Contains(text, v) {
			t.Fatal("diagnostic log echoed a request or error value")
		}
	}
}

func TestHTTPAuthNonceSingleUseExpiryAndBound(t *testing.T) {
	clock := newHTTPAuthClock()
	s := &httpAuthNonceStore{now: clock.now}
	intent := httpAuthNonceIntent{RequestID: "har_x", Requester: "lead", Target: "slt_a", Generation: 3}
	n := s.mint(intent)
	if len(n) != 2*httpAuthNonceLen {
		t.Fatalf("nonce length %d", len(n))
	}
	if got, ok := s.consume(n); !ok || got != intent {
		t.Fatalf("consume = %+v %v", got, ok)
	}
	if _, ok := s.consume(n); ok {
		t.Fatal("nonce reused")
	}
	for _, bad := range []string{"", "short", strings.Repeat("g", 2*httpAuthNonceLen)} {
		if _, ok := s.consume(bad); ok {
			t.Fatalf("bad nonce %q accepted", bad)
		}
	}

	expiring := s.mint(intent)
	clock.advance(httpAuthNonceTTL)
	if _, ok := s.consume(expiring); ok {
		t.Fatal("expired nonce accepted")
	}

	oldest := s.mint(httpAuthNonceIntent{SlotID: "first"})
	var last string
	for i := 0; i < httpAuthNonceMax; i++ {
		last = s.mint(httpAuthNonceIntent{SlotID: "later"})
	}
	if len(s.entries) != httpAuthNonceMax {
		t.Fatalf("entries = %d, want bound %d", len(s.entries), httpAuthNonceMax)
	}
	if _, ok := s.consume(oldest); ok {
		t.Fatal("oldest nonce survived the bound")
	}
	if got, ok := s.consume(last); !ok || got.SlotID != "later" {
		t.Fatalf("newest nonce lost: %+v %v", got, ok)
	}

	failing := &httpAuthNonceStore{read: func([]byte) (int, error) { return 0, errors.New("no entropy") }}
	if got := failing.mint(intent); got != "" {
		t.Fatal("minted without randomness")
	}
}
