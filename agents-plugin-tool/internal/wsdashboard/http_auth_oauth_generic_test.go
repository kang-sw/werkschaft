package wsdashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wssecret"
)

const (
	httpAuthGenericTarget = "https://api.example.test/v1"
	httpAuthGenericToken  = "https://id.example.test/oauth/token/"
	// httpAuthGenericClient changes when it is form-encoded.
	httpAuthGenericClient = "app+id/1"
	// httpAuthGenericRAM marks the authorize inputs, which live only in the
	// flow: no JSON response and no stored document may hold it.
	httpAuthGenericRAM       = "ramonly"
	httpAuthGenericAuthorize = "https://id.example.test/" + httpAuthGenericRAM
)

// newHTTPAuthGenericFixture is the OAuth fixture with token expiry on the fake
// clock too.
func newHTTPAuthGenericFixture(t *testing.T) *httpAuthOAuthFixture {
	t.Helper()
	f := newHTTPAuthOAuthFixture(t, "")
	f.d.httpAuth.now = f.clock.now
	f.secrets = append(f.secrets, httpAuthGenericRAM)
	return f
}

// httpAuthGenericBody is a valid generic start body with the kv pairs set.
func httpAuthGenericBody(kv ...any) map[string]any {
	b := map[string]any{"provider": "generic", "target_url": httpAuthGenericTarget, "token_endpoint": httpAuthGenericToken,
		"client_id": httpAuthGenericClient, "authorize_endpoint": httpAuthGenericAuthorize}
	for i := 0; i < len(kv); i += 2 {
		b[kv[i].(string)] = kv[i+1]
	}
	return b
}

// httpAuthGenericLong pads prefix to n bytes.
func httpAuthGenericLong(prefix string, n int) string {
	return prefix + strings.Repeat("a", n-len(prefix))
}

// genericRedirect follows a pending flow's authorize redirect.
func (f *httpAuthOAuthFixture) genericRedirect(t *testing.T, v httpAuthOAuthView) *url.URL {
	t.Helper()
	w := f.local(http.MethodGet, v.AuthorizePath)
	loc, err := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusSeeOther || w.Header().Get("Referrer-Policy") != "no-referrer" || err != nil {
		t.Fatalf("authorize: %d %v %v", w.Code, w.Header(), err)
	}
	return loc
}

// genericSignIn starts body's flow and delivers a code to the callback.
func (f *httpAuthOAuthFixture) genericSignIn(t *testing.T, body map[string]any) (httpAuthOAuthView, string) {
	t.Helper()
	v := f.start(t, "pkce", body)
	state, code := f.genericRedirect(t, v).Query().Get("state"), f.secret(t)
	f.secrets = append(f.secrets, state)
	if w := f.local(http.MethodGet, httpAuthOAuthCallbackQuery(state, code)); w.Code != http.StatusOK {
		t.Fatalf("callback = %d", w.Code)
	}
	return v, code
}

func (f *httpAuthOAuthFixture) genericSaveBody(t *testing.T, flowID, slotID string, prof wshttpauth.Slot) map[string]any {
	t.Helper()
	return map[string]any{"nonce": f.register(t, "", slotID).Nonce, "slot_id": slotID, "oauth_flow_id": flowID, "profile": prof}
}

// genericFlows returns the daemon's live flows.
func (f *httpAuthOAuthFixture) genericFlows() []*httpAuthOAuthFlow {
	m := &f.d.httpAuthOAuth
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.flows)
}

func (f *httpAuthOAuthFixture) genericFlow(t *testing.T, id string) *httpAuthOAuthFlow {
	t.Helper()
	for _, fl := range f.genericFlows() {
		if fl.id == id {
			return fl
		}
	}
	t.Fatalf("no flow %s", id)
	return nil
}

func (f *httpAuthOAuthFixture) genericRequireWiped(t *testing.T, fl *httpAuthOAuthFlow) {
	t.Helper()
	m := &f.d.httpAuthOAuth
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, s := range map[string]wscred.Secret{"device code": fl.deviceCode, "state": fl.state, "verifier": fl.verifier, "code": fl.code,
		"access token": fl.access, "refresh token": fl.refresh, "client secret": fl.clientSecret} {
		if !s.IsZero() {
			t.Errorf("a %s flow still holds its %s", fl.status, name)
		}
	}
	if fl.authorizeURL != "" || fl.authorizeEndpoint != "" || fl.authorizeParams != nil {
		t.Errorf("a %s flow still holds its authorize inputs", fl.status)
	}
}

// genericCalls returns the requests the provider and API received.
func (f *httpAuthOAuthFixture) genericCalls() []httpAuthOAuthForgeCall {
	calls, _ := f.forge.snapshot()
	return calls
}

// genericFile reads the sealed store file; every slot write changes it.
func (f *httpAuthOAuthFixture) genericFile(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(f.store.Path())
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// genericStored writes slot and its secrets directly, without a sign-in.
func (f *httpAuthOAuthFixture) genericStored(t *testing.T, slot wshttpauth.Slot, m wshttpauth.Material) wshttpauth.Slot {
	t.Helper()
	saved, err := f.store.Save(slot, m)
	if err != nil {
		t.Fatalf("store %s: %v", slot.Name, err)
	}
	return saved
}

func httpAuthGenericSlotProfile() wshttpauth.Slot {
	return wshttpauth.Slot{Name: "generic", TargetURL: httpAuthGenericTarget, Method: wshttpauth.PKCE, TokenEndpoint: httpAuthGenericToken,
		ClientID: httpAuthGenericClient, Scopes: []string{"old"}}
}

func (f *httpAuthOAuthFixture) genericMaterial(t *testing.T) wshttpauth.Material {
	t.Helper()
	return wshttpauth.Material{AccessToken: wscred.NewSecret(f.secret(t)), RefreshToken: wscred.NewSecret(f.secret(t)), ClientSecret: wscred.NewSecret(f.secret(t))}
}

func httpAuthGenericReply(access, refresh string) string {
	return fmt.Sprintf(`{"access_token":%q,"refresh_token":%q,"token_type":"Bearer","expires_in":3600}`, access, refresh)
}

// httpAuthGenericReopen opens store's directory as a new process would.
func httpAuthGenericReopen(t *testing.T, store *wshttpauth.Store) (*wshttpauth.Store, *wssecret.Keyring) {
	t.Helper()
	dir := filepath.Dir(store.Path())
	k, _ := wssecret.OpenWithProtector(dir, wssecret.MachineProtector(wssecret.ProtectorMachineID,
		func() string { return "0123456789abcdef0123456789abcdef" }))
	if k == nil {
		t.Fatal("no keyring handle")
	}
	return wshttpauth.NewWithKeyring(dir, 1, nil, k), k
}

// httpAuthGenericDocV0571 decodes the sealed file as v0.57.1 does: the frozen
// v0.57.0 shape without provider_ref, refusing any other member. The plaintext
// must hold none of absent.
func httpAuthGenericDocV0571(t *testing.T, raw []byte, k *wssecret.Keyring, absent ...string) httpAuthDocV0570 {
	t.Helper()
	strict := func(data []byte, v any) {
		t.Helper()
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if dec.Decode(v) != nil {
			t.Fatal("v0.57.1 cannot decode the sealed store")
		}
	}
	var outer struct {
		SchemaVersion int                `json:"schema_version"`
		Envelope      *wssecret.Envelope `json:"envelope"`
	}
	strict(raw, &outer)
	sealer, err := k.Sealer(wssecret.PurposeHTTPAuth)
	if err != nil || outer.SchemaVersion != 1 || outer.Envelope == nil {
		t.Fatalf("sealed file: schema %d, %v", outer.SchemaVersion, err)
	}
	plain, err := sealer.OpenEnvelope(*outer.Envelope, []byte("werkschaft/http-auth.json/v1"))
	if err != nil {
		t.Fatal(err)
	}
	var doc httpAuthDocV0570
	strict(plain, &doc)
	for _, s := range append(absent, `"provider_ref"`) {
		if bytes.Contains(plain, []byte(s)) {
			t.Fatal("the sealed document holds a member or value v0.57.1 never stored")
		}
	}
	return doc
}

// A generic sign-in runs from the start request to a stored credential that
// refreshes itself, also after the store is reopened.
func TestHTTPAuthGenericSignInSaveAndRefresh(t *testing.T) {
	for _, kind := range []string{"public", "confidential"} {
		t.Run(kind, func(t *testing.T) {
			f := newHTTPAuthGenericFixture(t)
			var clientSecret, basic string
			if kind == "confidential" {
				// f.secrets holds the part JSON never escapes.
				clientSecret = f.secret(t) + " :/+%&=\u00e9"
				basic = "Basic " + base64.StdEncoding.EncodeToString([]byte(url.QueryEscape(httpAuthGenericClient)+":"+url.QueryEscape(clientSecret)))
			}
			// clientForm is form as this kind of client sends it.
			clientForm := func(form url.Values) url.Values {
				if clientSecret == "" {
					form.Set("client_id", httpAuthGenericClient)
				}
				return form
			}
			scopes := []string{"https://scope.example.test/upload", "a,b"}

			v := f.start(t, "pkce", httpAuthGenericBody("target_url", "https://API.example.test:443/v1/", "client_secret", clientSecret, "scopes", scopes,
				"authorize_endpoint", httpAuthGenericAuthorize+"?tenant=x%20y&aud=2&aud=1&flag",
				"extra_authorize_params", "access_type=offline&prompt=a+b&prompt=%2B&State=kept&note=a%3Bb%26c"))
			if v.Provider != "generic" || v.Method != wshttpauth.PKCE || v.TargetURL != httpAuthGenericTarget || v.GitHost != "" || v.APIHost != "" ||
				v.Status != httpAuthOAuthPending || !slices.Equal(v.Scopes, scopes) || !v.ExpiresAt.Equal(f.clock.now().Add(httpAuthOAuthPKCELife)) {
				t.Fatalf("view = %+v", v)
			}

			loc := f.genericRedirect(t, v)
			q := loc.Query()
			state, challenge := q.Get("state"), q.Get("code_challenge")
			callback := "http://127.0.0.1:1" + httpAuthOAuthCallbackPath
			if want := (url.Values{
				"tenant": {"x y"}, "aud": {"2", "1"}, "flag": {""},
				"access_type": {"offline"}, "prompt": {"a b", "+"}, "State": {"kept"}, "note": {"a;b&c"},
				"client_id": {httpAuthGenericClient}, "redirect_uri": {callback}, "response_type": {"code"}, "scope": {strings.Join(scopes, " ")},
				"state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
			}); !reflect.DeepEqual(q, want) || len(state) != 64 {
				t.Fatalf("authorize query = %v, want %v", q, want)
			}
			if loc.RawQuery = ""; loc.String() != httpAuthGenericAuthorize {
				t.Fatalf("authorize URL = %s", loc)
			}

			// Only the flow's own state is taken, and only once.
			code := f.secret(t)
			f.secrets = append(f.secrets, state)
			for _, step := range []struct {
				state  string
				status int
				flow   string
			}{
				{strings.Repeat("0", 64), http.StatusNotFound, httpAuthOAuthPending},
				{state, http.StatusOK, httpAuthOAuthAuthorized},
				{state, http.StatusNotFound, httpAuthOAuthAuthorized},
			} {
				if w := f.local(http.MethodGet, httpAuthOAuthCallbackQuery(step.state, code)); w.Code != step.status || f.flow(t, v.FlowID).Status != step.flow {
					t.Fatalf("callback = %d, flow %s; want %d %s", w.Code, f.flow(t, v.FlowID).Status, step.status, step.flow)
				}
			}
			if calls := f.genericCalls(); len(calls) != 0 {
				t.Fatalf("%d requests before Save", len(calls))
			}

			access, refresh := f.secret(t), f.secret(t)
			f.forge.setReply(func(httpAuthOAuthForgeCall, int) (int, string) {
				return http.StatusOK, httpAuthGenericReply(access, refresh)
			})
			s := f.save(t, f.genericSaveBody(t, v.FlowID, "", wshttpauth.Slot{Name: "generic", Alias: "gen", Visibility: wshttpauth.DefaultShared})).Slot
			calls := f.genericCalls()
			if len(calls) != 1 {
				t.Fatalf("%d exchange requests", len(calls))
			}
			c, verifier := calls[0], calls[0].form.Get("code_verifier")
			sum := sha256.Sum256([]byte(verifier))
			if c.method != http.MethodPost || "https://"+c.host+c.path != httpAuthGenericToken || c.contentType != "application/x-www-form-urlencoded" ||
				c.authorization != basic || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge ||
				!reflect.DeepEqual(c.form, clientForm(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {callback}, "code_verifier": {verifier}})) {
				t.Fatalf("exchange = %+v", c)
			}
			want := wshttpauth.Slot{ID: s.ID, Name: "generic", Alias: "gen", TargetURL: httpAuthGenericTarget, Visibility: wshttpauth.DefaultShared,
				Method: wshttpauth.PKCE, TokenEndpoint: httpAuthGenericToken, ClientID: httpAuthGenericClient, Scopes: scopes, ExpiresAt: f.clock.now().Add(time.Hour)}
			if !reflect.DeepEqual(s, want) {
				t.Fatalf("saved slot = %+v, want %+v", s, want)
			}
			if f.flow(t, v.FlowID).Status != httpAuthOAuthSaved {
				t.Fatal("the flow is not saved")
			}
			f.genericRequireWiped(t, f.genericFlow(t, v.FlowID))

			// stored checks the credential a freshly opened store holds.
			stored := func(generation uint64) *wshttpauth.Store {
				t.Helper()
				store, k := httpAuthGenericReopen(t, f.store)
				slot, m, gen, err := store.Lookup(s.ID)
				want.ExpiresAt = f.clock.now().Add(time.Hour)
				if err != nil || gen != generation || !reflect.DeepEqual(slot, want) || m.AccessToken.Reveal() != access ||
					m.RefreshToken.Reveal() != refresh || m.ClientSecret.Reveal() != clientSecret {
					t.Fatalf("stored = %+v generation %d %v, or its secrets differ", slot, gen, err)
				}
				doc := httpAuthGenericDocV0571(t, f.genericFile(t), k, httpAuthGenericRAM, "tenant", "access_type", "authorize", state, code, verifier)
				if len(doc.Slots) != 1 {
					t.Fatalf("sealed slots = %d", len(doc.Slots))
				}
				old := doc.Slots[0]
				if old.ID != s.ID || old.Method != wshttpauth.PKCE || old.GitHost != "" || old.APIHost != "" || old.TokenEndpoint != httpAuthGenericToken ||
					old.Generation != generation || old.Secrets.AccessToken != access || old.Secrets.RefreshToken != refresh || old.Secrets.ClientSecret != clientSecret {
					t.Fatal("v0.57.1 reads another credential")
				}
				return store
			}
			_, _, generation, err := f.store.Lookup(s.ID)
			if err != nil {
				t.Fatal(err)
			}
			stored(generation)

			// An expired token is refreshed and rotated, twice: the second time
			// from the reopened store.
			for i := range uint64(2) {
				used := refresh
				access, refresh = f.secret(t), f.secret(t)
				f.clock.advance(time.Hour)
				f.forge.setReply(func(c httpAuthOAuthForgeCall, _ int) (int, string) {
					if c.host == "api.example.test" {
						return http.StatusOK, `{}`
					}
					return http.StatusOK, httpAuthGenericReply(access, refresh)
				})
				before := len(f.genericCalls())
				resp, err := f.d.httpAuth.Client(s.ID).Get(httpAuthGenericTarget + "/videos")
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				calls := f.genericCalls()[before:]
				if len(calls) != 2 || "https://"+calls[0].host+calls[0].path != httpAuthGenericToken || calls[0].authorization != basic ||
					!reflect.DeepEqual(calls[0].form, clientForm(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {used}})) ||
					calls[1].path != "/v1/videos" || calls[1].authorization != "Bearer "+access {
					t.Fatalf("refresh %d = %+v", i, calls)
				}
				f.d.httpAuth.store = stored(generation + i + 1)
			}
		})
	}
}

// Every bad fixed input is refused before a flow exists, so no authorization
// code is ever spent on it.
func TestHTTPAuthGenericStartRefusesBadInputs(t *testing.T) {
	f := newHTTPAuthGenericFixture(t)
	type refusal struct{ field, value, code string }
	const endpoint, params = "authorize_endpoint", "extra_authorize_params"
	cases := []refusal{
		{"target_url", "", "invalid_profile"},
		{"target_url", "http://api.example.test/v1", "invalid_profile"},
		{"target_url", "http://127.0.0.1:3000/", "invalid_profile"},
		{"target_url", "https://127.0.0.1:1/", "invalid_profile"}, // the daemon's own port
		{"token_endpoint", "", "invalid_profile"},
		{"token_endpoint", "http://id.example.test/token", "invalid_profile"},
		{"token_endpoint", "http://localhost:3000/token", "invalid_profile"},
		{"token_endpoint", "https://localhost:1/token", "invalid_profile"},
		{"token_endpoint", "https://id.example.test/token?x=1", "invalid_profile"},
		{"client_id", "", "invalid_profile"},
		{"client_id", "a:b", "invalid_profile"},
		{"client_secret", "a\nb", "invalid_profile"},
		{endpoint, "", "invalid_authorize_endpoint"},
		{endpoint, "/auth", "invalid_authorize_endpoint"},
		{endpoint, "//id.example.test/auth", "invalid_authorize_endpoint"},
		{endpoint, "https:id.example.test", "invalid_authorize_endpoint"},
		{endpoint, "https:///auth", "invalid_authorize_endpoint"},
		{endpoint, "http://id.example.test/auth", "invalid_authorize_endpoint"},
		{endpoint, "http://localhost:3000/auth", "invalid_authorize_endpoint"},
		{endpoint, "https://user:pw@id.example.test/auth", "invalid_authorize_endpoint"},
		{endpoint, "https://@id.example.test/auth", "invalid_authorize_endpoint"},
		{endpoint, "https://id.example.test/auth#x", "invalid_authorize_endpoint"},
		{endpoint, "https://id.example.test/auth#", "invalid_authorize_endpoint"},
		{endpoint, "https://id.example.test/auth?x=1#", "invalid_authorize_endpoint"},
		{endpoint, "https://id.example.test/a%zz", "invalid_authorize_endpoint"},
		{endpoint, `https://id.example.test\auth`, "invalid_authorize_endpoint"},
		{endpoint, `https://id.example.test/auth?x=\`, "invalid_authorize_endpoint"},
		{endpoint, "https://id.example.test/a b", "invalid_authorize_endpoint"},
		{endpoint, "https://id.example.test/auth?x=a b", "invalid_authorize_endpoint"},
		{endpoint, "https://id.example.test/auth\n", "invalid_authorize_endpoint"},
		{endpoint, "https://id.example.test/auth?x=\x7f", "invalid_authorize_endpoint"},
		{endpoint, httpAuthGenericLong("https://id.example.test/auth?p=", httpAuthOAuthMaxAuthorize+1), "invalid_authorize_endpoint"},
		{params, "?access_type=offline", "invalid_authorize_params"},
		{params, "prompt=a b", "invalid_authorize_params"},
		{params, "prompt=a\tb", "invalid_authorize_params"},
		{params, `prompt=a\b`, "invalid_authorize_params"},
		{params, "prompt=a#", "invalid_authorize_params"},
		{params, httpAuthGenericLong("p=", httpAuthOAuthMaxAuthorize+1), "invalid_authorize_params"},
	}
	// Both sources follow the same query rules, on decoded names.
	for _, query := range []string{"x=%zz", "%zz=x", "x=%2", "a=1;b=2", "x=%ff", "%ff=x"} {
		cases = append(cases, refusal{endpoint, httpAuthGenericAuthorize + "?" + query, "invalid_authorize_params"}, refusal{params, query, "invalid_authorize_params"})
	}
	for _, name := range []string{"client_id", "redirect_uri", "response_type", "scope", "state", "code_challenge", "code_challenge_method"} {
		last := len(name) - 1
		for _, spelled := range []string{name, fmt.Sprintf("%%%02x%s", name[0], name[1:]), fmt.Sprintf("%s%%%02X", name[:last], name[last])} {
			for _, query := range []string{"ok=1&" + spelled + "=x", spelled} {
				cases = append(cases, refusal{endpoint, httpAuthGenericAuthorize + "?" + query, "invalid_authorize_params"}, refusal{params, query, "invalid_authorize_params"})
			}
		}
	}
	for _, c := range cases {
		body := httpAuthGenericBody(c.field, c.value, "nonce", f.register(t, "", "").Nonce)
		if status, out := f.call(t, http.MethodPost, "oauth/pkce/start", body); status != http.StatusBadRequest || httpAuthRouteCode(out) != c.code {
			t.Errorf("%s %.80q: %d %s, want %s", c.field, c.value, status, httpAuthRouteCode(out), c.code)
		}
	}

	// A name in both sources collides however each spells it.
	for _, c := range [][2]string{{"tenant=x", "tenant=x"}, {"tenant=x", "%74enant=y"}, {"a%20b=1", "ok=1&a+b=2"}, {"flag", "flag="}} {
		f.startError(t, "pkce", httpAuthGenericBody(endpoint, httpAuthGenericAuthorize+"?"+c[0], params, c[1]), http.StatusBadRequest, "invalid_authorize_params")
	}

	// Neither form takes the other's members, and scopes are a list.
	for _, body := range []map[string]any{
		httpAuthGenericBody("git_host", "gitlab.com"), httpAuthGenericBody("api_host", ""), httpAuthGenericBody("provider", "gitlab"),
		httpAuthGenericBody("provider", "Generic"), httpAuthGenericBody("scopes", "a b"),
		{"git_host": "gitlab.com", "client_id": "gl-app", "provider": "gitlab"},
		{"git_host": "gitlab.com", "client_id": "gl-app", "client_secret": "x"},
	} {
		f.startError(t, "pkce", body, http.StatusBadRequest, "invalid_json")
	}
	// JSON decoding would replace the bad byte and so change the secret.
	raw, err := json.Marshal(httpAuthGenericBody("client_secret", "SECRET", "nonce", f.register(t, "", "").Nonce))
	if err != nil {
		t.Fatal(err)
	}
	f.expectError(t, "oauth/pkce/start", strings.Replace(string(raw), "SECRET", "a\xffb", 1), http.StatusBadRequest, "invalid_json")

	// A refused start spent its nonce.
	body := httpAuthGenericBody("client_id", "", "nonce", f.register(t, "", "").Nonce)
	f.expectError(t, "oauth/pkce/start", body, http.StatusBadRequest, "invalid_profile")
	body["client_id"] = httpAuthGenericClient
	f.expectError(t, "oauth/pkce/start", body, http.StatusForbidden, "invalid_nonce")

	if flows, calls := f.genericFlows(), f.genericCalls(); len(flows) != 0 || len(calls) != 0 {
		t.Fatalf("refused starts left %d flows and %d requests", len(flows), len(calls))
	}
}

// Only the seven generated names are reserved, and both sources may use their
// whole length.
func TestHTTPAuthGenericAuthorizeParamLimits(t *testing.T) {
	f := newHTTPAuthGenericFixture(t)
	v := f.start(t, "pkce", httpAuthGenericBody("extra_authorize_params", "response_mode=query&nonce=n&resource=r&SCOPE=s"))
	q := f.genericRedirect(t, v).Query()
	if q.Has("scope") || q.Get("response_mode") != "query" || q.Get("nonce") != "n" || q.Get("resource") != "r" || q.Get("SCOPE") != "s" || len(v.Scopes) != 0 {
		t.Fatalf("authorize query = %v", q)
	}
	endpoint := httpAuthGenericLong("https://id.example.test/auth?p=", httpAuthOAuthMaxAuthorize)
	extra := httpAuthGenericLong("q=", httpAuthOAuthMaxAuthorize)
	q = f.genericRedirect(t, f.start(t, "pkce", httpAuthGenericBody("authorize_endpoint", endpoint, "extra_authorize_params", extra))).Query()
	if !strings.HasSuffix(endpoint, "?p="+q.Get("p")) || extra != "q="+q.Get("q") {
		t.Fatal("a parameter at the length limit was changed")
	}
}

// Signing in again is offered only for a stored generic PKCE slot, with its
// fixed fields unchanged.
func TestHTTPAuthGenericSignInAgainStartBindings(t *testing.T) {
	f := newHTTPAuthGenericFixture(t)
	m := f.genericMaterial(t)
	slot := f.genericStored(t, httpAuthGenericSlotProfile(), m)
	kind := func(name, method string, m wshttpauth.Material) string {
		t.Helper()
		s := httpAuthGenericSlotProfile()
		s.Name, s.Method = name, method
		if method == wshttpauth.Bearer {
			s.TokenEndpoint, s.ClientID, s.Scopes = "", "", nil
		}
		return f.genericStored(t, s, m).ID
	}
	bearer := kind("bearer", wshttpauth.Bearer, wshttpauth.Material{Value: wscred.NewSecret(f.secret(t))})
	machine := kind("machine", wshttpauth.ClientCredentials, wshttpauth.Material{ClientSecret: wscred.NewSecret(f.secret(t))})
	device := kind("device", wshttpauth.Device, m)
	forge := httpAuthGenericSlotProfile()
	forge.Name, forge.GitHost = "forge", "gitlab.example.test"
	var err error
	if forge.TargetURL, forge.APIHost, err = wshttpauth.ForgeTarget(wshttpauth.ForgeGitLab, forge.GitHost); err != nil {
		t.Fatal(err)
	}
	forge = f.genericStored(t, forge, m)
	linked := f.genericStored(t, wshttpauth.Slot{Name: "linked", TargetURL: "https://openrouter.ai/api/v1", Method: wshttpauth.Bearer, Linked: true}, wshttpauth.Material{})
	before := f.genericFile(t)

	for name, c := range map[string]struct {
		slotID, field, value string
		status               int
		code                 string
	}{
		"other target":           {slot.ID, "target_url", "https://api.example.test/v2", http.StatusBadRequest, "locked_field"},
		"other token endpoint":   {slot.ID, "token_endpoint", strings.TrimSuffix(httpAuthGenericToken, "/"), http.StatusBadRequest, "locked_field"},
		"other client ID":        {slot.ID, "client_id", "other", http.StatusBadRequest, "locked_field"},
		"no target":              {slot.ID, "target_url", "", http.StatusBadRequest, "invalid_profile"},
		"no token endpoint":      {slot.ID, "token_endpoint", "", http.StatusBadRequest, "invalid_profile"},
		"no client ID":           {slot.ID, "client_id", "", http.StatusBadRequest, "invalid_profile"},
		"bearer slot":            {bearer, "target_url", httpAuthGenericTarget, http.StatusBadRequest, "locked_field"},
		"client credential slot": {machine, "target_url", httpAuthGenericTarget, http.StatusBadRequest, "locked_field"},
		"device slot":            {device, "target_url", httpAuthGenericTarget, http.StatusBadRequest, "locked_field"},
		"forge PKCE slot":        {forge.ID, "target_url", forge.TargetURL, http.StatusBadRequest, "locked_field"},
		"linked slot":            {linked.ID, "target_url", linked.TargetURL, http.StatusForbidden, "read_only"},
	} {
		body := httpAuthGenericBody("slot_id", c.slotID, c.field, c.value, "nonce", f.register(t, "", c.slotID).Nonce)
		if status, out := f.call(t, http.MethodPost, "oauth/pkce/start", body); status != c.status || httpAuthRouteCode(out) != c.code {
			t.Errorf("%s: %d %s, want %d %s", name, status, httpAuthRouteCode(out), c.status, c.code)
		}
	}
	// The nonce names one slot.
	f.expectError(t, "oauth/pkce/start", httpAuthGenericBody("slot_id", slot.ID, "nonce", f.register(t, "", bearer).Nonce), http.StatusForbidden, "invalid_nonce")
	if !bytes.Equal(before, f.genericFile(t)) {
		t.Fatal("a refused start wrote the slot store")
	}

	// The slot changes after its nonce was issued.
	nonce := f.register(t, "", slot.ID).Nonce
	slot.Alias = "moved"
	f.genericStored(t, slot, m)
	f.expectError(t, "oauth/pkce/start", httpAuthGenericBody("slot_id", slot.ID, "nonce", nonce), http.StatusConflict, "stale")
	if flows, calls := f.genericFlows(), f.genericCalls(); len(flows) != 0 || len(calls) != 0 {
		t.Fatalf("refused starts left %d flows and %d requests", len(flows), len(calls))
	}
}

// Save checks the fixed fields and the slot's generation before it spends the
// code, so a refused Save can be corrected.
func TestHTTPAuthGenericSignInAgainSave(t *testing.T) {
	f := newHTTPAuthGenericFixture(t)
	slot := f.genericStored(t, httpAuthGenericSlotProfile(), f.genericMaterial(t))
	_, _, generation, err := f.store.Lookup(slot.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := f.genericFile(t)
	scopes := []string{"custom:new", "x,y"}
	clientSecret := f.secret(t)
	v, _ := f.genericSignIn(t, httpAuthGenericBody("slot_id", slot.ID, "scopes", scopes, "client_secret", clientSecret))
	if v.SlotID != slot.ID {
		t.Fatalf("flow slot = %q", v.SlotID)
	}
	for _, tampered := range []wshttpauth.Slot{
		{ID: "slt_other"}, {TargetURL: "https://evil.example.test/v1"}, {TokenEndpoint: "https://evil.example.test/token"}, {ClientID: "other"},
		{GitHost: "gitlab.com"}, {APIHost: "gitlab.com"}, {Method: wshttpauth.Bearer}, {Scopes: []string{"old"}}, {AllowHTTPPlaintext: true},
	} {
		status, out := f.call(t, http.MethodPost, "save", f.genericSaveBody(t, v.FlowID, slot.ID, tampered))
		if status != http.StatusBadRequest || httpAuthRouteCode(out) != "locked_field" {
			t.Errorf("Save with %+v: %d %s", tampered, status, httpAuthRouteCode(out))
		}
	}
	if got := f.flow(t, v.FlowID); got.Status != httpAuthOAuthAuthorized || len(f.genericCalls()) != 0 || !bytes.Equal(before, f.genericFile(t)) {
		t.Fatalf("after the refused saves: flow %s, %d requests, or the store changed", got.Status, len(f.genericCalls()))
	}

	// The same flow still saves, with the newly chosen scopes and secret.
	access, refresh := f.secret(t), f.secret(t)
	f.forge.setReply(func(httpAuthOAuthForgeCall, int) (int, string) {
		return http.StatusOK, httpAuthGenericReply(access, refresh)
	})
	saved := f.save(t, f.genericSaveBody(t, v.FlowID, slot.ID, wshttpauth.Slot{})).Slot
	got, m, gen, err := f.store.Lookup(slot.ID)
	if err != nil || saved.ID != slot.ID || got.Name != slot.Name || gen <= generation || !slices.Equal(got.Scopes, scopes) || got.TokenEndpoint != slot.TokenEndpoint ||
		m.AccessToken.Reveal() != access || m.RefreshToken.Reveal() != refresh || m.ClientSecret.Reveal() != clientSecret {
		t.Fatalf("signed in again = %+v generation %d %v, or its secrets differ", got, gen, err)
	}

	// The slot changes during the sign-in: neither a nonce from before the
	// change nor a new one saves over it.
	calls := len(f.genericCalls())
	v, _ = f.genericSignIn(t, httpAuthGenericBody("slot_id", slot.ID))
	early := f.genericSaveBody(t, v.FlowID, slot.ID, wshttpauth.Slot{})
	got.Alias = "moved"
	f.genericStored(t, got, m)
	before = f.genericFile(t)
	f.expectError(t, "save", early, http.StatusConflict, "stale")
	f.expectError(t, "save", f.genericSaveBody(t, v.FlowID, slot.ID, wshttpauth.Slot{}), http.StatusConflict, "stale")
	if len(f.genericCalls()) != calls || !bytes.Equal(before, f.genericFile(t)) {
		t.Fatal("a stale Save spent the code or changed the slot")
	}
}

// A confidential slot signed in again without its secret is a public client to
// the provider. Its refusal reaches the owner, and the slot keeps working.
func TestHTTPAuthGenericBlankSecretRefusalKeepsTheSlot(t *testing.T) {
	f := newHTTPAuthGenericFixture(t)
	m := f.genericMaterial(t)
	slot := f.genericStored(t, httpAuthGenericSlotProfile(), m)
	_, _, generation, err := f.store.Lookup(slot.ID)
	if err != nil {
		t.Fatal(err)
	}
	before, detail := f.genericFile(t), f.secret(t)
	for i, status := range []int{http.StatusUnauthorized, http.StatusBadRequest} {
		f.forge.setReply(func(httpAuthOAuthForgeCall, int) (int, string) {
			return status, `{"error":"invalid_client","error_description":"` + detail + `"}`
		})
		v, code := f.genericSignIn(t, httpAuthGenericBody("slot_id", slot.ID, "client_secret", ""))
		f.expectError(t, "save", f.genericSaveBody(t, v.FlowID, slot.ID, wshttpauth.Slot{}), http.StatusBadGateway, "provider_refused")
		calls := f.genericCalls()
		if len(calls) != i+1 {
			t.Fatalf("%d exchange requests", len(calls))
		}
		c := calls[i]
		if c.authorization != "" || c.form.Get("client_id") != httpAuthGenericClient || c.form.Get("code") != code || c.form.Has("client_secret") ||
			strings.Contains(c.form.Encode(), m.ClientSecret.Reveal()) {
			t.Fatal("the exchange was not a public client's")
		}
		if got := f.flow(t, v.FlowID); got.Status != httpAuthOAuthFailed {
			t.Fatalf("flow = %+v", got)
		}
		f.genericRequireWiped(t, f.genericFlow(t, v.FlowID))
	}
	_, now, gen, err := f.store.Lookup(slot.ID)
	if err != nil || gen != generation || !reflect.DeepEqual(now, m) || !bytes.Equal(before, f.genericFile(t)) {
		t.Fatalf("the refused sign-in changed the slot: generation %d %v", gen, err)
	}
}

// The code exchange follows no redirect, reads a bounded reply, never reaches
// the daemon's own port, and reports only fixed codes.
func TestHTTPAuthGenericExchangeGuards(t *testing.T) {
	f := newHTTPAuthGenericFixture(t)
	clientSecret, detail := f.secret(t), f.secret(t)
	token := httpAuthGenericReply(f.secret(t), f.secret(t))
	reply := func(status int, body string) func() (*http.Response, error) {
		return func() (*http.Response, error) { return curlTestResponse(status, body), nil }
	}
	for name, c := range map[string]struct {
		endpoint string
		reply    func() (*http.Response, error)
		code     string
		calls    int
	}{
		"redirect": {httpAuthGenericToken, func() (*http.Response, error) {
			resp := curlTestResponse(http.StatusTemporaryRedirect, token)
			resp.Header.Set("Location", "https://id.example.test/elsewhere")
			return resp, nil
		}, "provider_refused", 1},
		"oversized reply": {httpAuthGenericToken, reply(http.StatusOK, token+strings.Repeat(" ", httpAuthMaxTokenBody)), "provider_unreachable", 1},
		"transport error": {httpAuthGenericToken, func() (*http.Response, error) { return nil, errors.New(detail) }, "provider_unreachable", 1},
		"server error":    {httpAuthGenericToken, reply(http.StatusInternalServerError, detail), "provider_refused", 1},
		"not JSON":        {httpAuthGenericToken, reply(http.StatusOK, detail), "provider_refused", 1},
		"OAuth error":     {httpAuthGenericToken, reply(http.StatusOK, `{"error":"`+detail+`","error_description":"`+detail+`"}`), "provider_refused", 1},
		"not a bearer":    {httpAuthGenericToken, reply(http.StatusOK, strings.Replace(token, "Bearer", "mac", 1)), "provider_response_invalid", 1},
		// The name passes the start check and resolves to loopback here.
		"own port": {"https://id.example.test:1/token", reply(http.StatusOK, token), "provider_unreachable", 0},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			network := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
				calls++
				return c.reply()
			})
			if c.calls == 0 {
				network.lookup = func(context.Context, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
				}
			}
			f.d.httpAuth.network = network
			v, _ := f.genericSignIn(t, httpAuthGenericBody("token_endpoint", c.endpoint, "client_secret", clientSecret))
			prof := wshttpauth.Slot{Name: "generic"}
			f.expectError(t, "save", f.genericSaveBody(t, v.FlowID, "", prof), http.StatusBadGateway, c.code)
			if got := f.flow(t, v.FlowID); got.Status != httpAuthOAuthFailed {
				t.Fatalf("flow = %+v", got)
			}
			f.genericRequireWiped(t, f.genericFlow(t, v.FlowID))
			// The code was spent: another Save sends nothing.
			f.expectError(t, "save", f.genericSaveBody(t, v.FlowID, "", prof), http.StatusConflict, "flow_not_authorized")
			if slots, err := f.store.List(); calls != c.calls || err != nil || len(slots) != 0 {
				t.Fatalf("%d requests, %d slots, %v", calls, len(slots), err)
			}
		})
	}
}

// Every way a sign-in ends without Save drops its secrets and its RAM-only
// authorize inputs.
func TestHTTPAuthGenericEndedFlowsHoldNoSecrets(t *testing.T) {
	type ending func(t *testing.T, f *httpAuthOAuthFixture, id, state string)
	cancel := func(t *testing.T, f *httpAuthOAuthFixture, id, _ string) {
		if status, out := f.call(t, http.MethodPost, "oauth/cancel", map[string]string{"flow_id": id}); status != http.StatusOK {
			t.Fatalf("cancel: %d %s", status, httpAuthRouteCode(out))
		}
	}
	answer := func(query url.Values) ending {
		return func(t *testing.T, f *httpAuthOAuthFixture, _, state string) {
			query.Set("state", state)
			if w := f.local(http.MethodGet, httpAuthOAuthCallbackPath+"?"+query.Encode()); w.Code != http.StatusOK {
				t.Fatalf("callback = %d", w.Code)
			}
		}
	}
	expire := func(d time.Duration) ending {
		return func(_ *testing.T, f *httpAuthOAuthFixture, _, _ string) { f.clock.advance(d) }
	}
	for name, c := range map[string]struct {
		authorized bool
		end        ending
		status     string
	}{
		"cancelled while pending":    {false, cancel, httpAuthOAuthCancelled},
		"cancelled while authorized": {true, cancel, httpAuthOAuthCancelled},
		"expired while pending":      {false, expire(httpAuthOAuthPKCELife), httpAuthOAuthExpired},
		"expired while authorized":   {true, expire(httpAuthOAuthHold), httpAuthOAuthExpired},
		"denied":                     {false, answer(url.Values{"error": {"access_denied"}, "error_description": {"detail"}}), httpAuthOAuthDenied},
		"refused":                    {false, answer(url.Values{"error": {"server_error"}}), httpAuthOAuthFailed},
		"answered without a code":    {false, answer(url.Values{}), httpAuthOAuthFailed},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHTTPAuthGenericFixture(t)
			body := httpAuthGenericBody("client_secret", f.secret(t), "extra_authorize_params", "access_type=offline")
			var v httpAuthOAuthView
			var state string
			if c.authorized {
				v, _ = f.genericSignIn(t, body)
			} else {
				v = f.start(t, "pkce", body)
				state = f.genericRedirect(t, v).Query().Get("state")
				f.secrets = append(f.secrets, state)
			}
			fl := f.genericFlow(t, v.FlowID)
			if fl.clientSecret.IsZero() || fl.verifier.IsZero() {
				t.Fatal("the live flow holds no secret to drop")
			}
			c.end(t, f, v.FlowID, state)
			if got := f.flow(t, v.FlowID); got.Status != c.status || got.AuthorizePath != "" {
				t.Fatalf("flow = %+v, want %s", got, c.status)
			}
			f.genericRequireWiped(t, fl)
			if w := f.local(http.MethodGet, httpAuthRoutePrefix+"/oauth/authorize/"+v.FlowID); w.Code != http.StatusNotFound {
				t.Fatalf("authorize after the end = %d", w.Code)
			}
			f.expectError(t, "save", f.genericSaveBody(t, v.FlowID, "", wshttpauth.Slot{Name: "generic"}), http.StatusConflict, "flow_not_authorized")
			if calls := f.genericCalls(); len(calls) != 0 {
				t.Fatalf("%d provider requests", len(calls))
			}
		})
	}
}

// Tokens that arrive after the daemon closed its sign-ins are dropped, for a
// generic provider and for a forge.
func TestHTTPAuthGenericCloseDuringExchange(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"generic": httpAuthGenericBody("client_secret", "synthetic"),
		"gitlab":  {"git_host": "gitlab.com", "client_id": "gl-app"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHTTPAuthGenericFixture(t)
			token := httpAuthGenericReply(f.secret(t), f.secret(t))
			// The provider answers only once close has returned.
			f.forge.setReply(func(httpAuthOAuthForgeCall, int) (int, string) {
				f.d.httpAuthOAuth.close()
				return http.StatusOK, token
			})
			v, _ := f.genericSignIn(t, body)
			fl := f.genericFlow(t, v.FlowID)
			f.expectError(t, "save", f.genericSaveBody(t, v.FlowID, "", wshttpauth.Slot{Name: "late"}), http.StatusServiceUnavailable, "http_auth_unavailable")
			f.genericRequireWiped(t, fl)
			if slots, err := f.store.List(); err != nil || len(slots) != 0 || len(f.genericCalls()) != 1 || len(f.genericFlows()) != 0 {
				t.Fatalf("after close: %d slots %v, %d requests, %d flows", len(slots), err, len(f.genericCalls()), len(f.genericFlows()))
			}
		})
	}
}
