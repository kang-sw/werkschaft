package wshttpauth

import (
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

func TestPolicyCanonicalTarget(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Api.Example.COM":            "https://api.example.com/",
		"https://api.example.com:443/v1/":    "https://api.example.com/v1",
		"http://127.0.0.1:8088/api":          "http://127.0.0.1:8088/api",
		"HTTPS://[::1]:8443/x":               "https://[::1]:8443/x",
		"https://[::ffff:10.0.0.1]/":         "https://10.0.0.1/",
		"https://h.example/a%20b/c":          "https://h.example/a%20b/c",
		"http://localhost:80/":               "http://localhost/",
		"https://xn--bcher-kva.example/path": "https://xn--bcher-kva.example/path",
	} {
		got, err := CanonicalTarget(raw)
		if err != nil || got != want {
			t.Fatalf("CanonicalTarget(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"", "ftp://h.example/", "https://h.example/?q=1", "https://h.example/?", "https://h.example/#f",
		"https://user:pw@h.example/", "https://h.example/a/../b", "https://h.example/a/./b", "https://h.example//a",
		"https://h.example/a%2e%2e/b", "https://h.example/a%2Fb", "https://h.example/a%5cb", `https://h.example/a\b`,
		"https://h.example./", "https://-h.example/", "https://h_x.example/", "https://[fe80::1%25en0]/",
		"https://0.0.0.0/", "https://[::]/", "https://h.example:0/", "https://h.example:65536/", "https://h.example:/",
		"https:///path", "mailto:x@h.example", "https://h.example/a b",
	} {
		if got, err := CanonicalTarget(raw); !errors.Is(err, ErrInvalid) {
			t.Fatalf("CanonicalTarget(%q) = %q, %v; want ErrInvalid", raw, got, err)
		}
	}
}

func TestPolicyPlaintextOptInOnlyForLocalLiterals(t *testing.T) {
	for _, tc := range []struct {
		target string
		optIn  bool
		ok     bool
	}{
		{"http://localhost:3000/", true, true},
		{"http://127.0.0.1:3000/", true, true},
		{"http://10.1.2.3/", true, true},
		{"http://172.16.0.1/", true, true},
		{"http://172.31.255.255/", true, true},
		{"http://192.168.10.25:9000/v1", true, true},
		{"http://[::1]:8080/", true, true},
		{"http://[fd00::1]/", true, true},
		{"http://172.32.0.1/", true, false},
		{"http://169.254.1.1/", true, false},
		{"http://[fe80::1]/", true, false},
		{"http://8.8.8.8/", true, false},
		{"http://gitlab.corp.local/", true, false},
		{"http://dev.localhost/", true, false},
		{"http://intranet/", true, false},
		{"http://api.example.com/", true, false},
		{"http://127.0.0.1:3000/", false, false},
		{"https://api.example.com/", true, false},
		{"https://api.example.com/", false, true},
	} {
		slot := Slot{Name: "x", TargetURL: tc.target, AllowHTTPPlaintext: tc.optIn, Method: Bearer}
		err := validateSlot(&slot, testSelfPort)
		if (err == nil) != tc.ok || (err != nil && !errors.Is(err, ErrInvalid)) {
			t.Fatalf("%s opt-in %v: err %v, want ok %v", tc.target, tc.optIn, err, tc.ok)
		}
	}
}

func TestPolicySelfPortRefusedOnSave(t *testing.T) {
	self := strconv.Itoa(testSelfPort)
	for _, target := range []string{
		"http://127.0.0.1:" + self + "/", "http://localhost:" + self + "/", "http://[::1]:" + self + "/",
		"https://127.0.0.2:" + self + "/", "https://localhost:" + self + "/api", "https://app.localhost:" + self + "/",
	} {
		slot := Slot{Name: "x", TargetURL: target, AllowHTTPPlaintext: target[:5] == "http:", Method: Bearer}
		if err := validateSlot(&slot, testSelfPort); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: err %v, want self-port refusal", target, err)
		}
	}
	other := Slot{Name: "x", TargetURL: "http://127.0.0.1:3000/", AllowHTTPPlaintext: true, Method: Bearer}
	if err := validateSlot(&other, testSelfPort); err != nil {
		t.Fatalf("other loopback port refused: %v", err)
	}
	public := Slot{Name: "x", TargetURL: "https://api.example.com:" + self + "/", Method: Bearer}
	if err := validateSlot(&public, testSelfPort); err != nil {
		t.Fatalf("non-local host on the daemon port number refused: %v", err)
	}
	cc := Slot{Name: "x", TargetURL: "https://api.example.com/", Method: ClientCredentials, ClientID: "c",
		TokenEndpoint: "https://localhost:" + self + "/token"}
	if err := validateSlot(&cc, testSelfPort); !errors.Is(err, ErrInvalid) {
		t.Fatalf("token endpoint on the daemon port: %v", err)
	}
	s := New(fixture(t), testSelfPort, noPurge)
	if _, err := s.Save(Slot{Name: "x", TargetURL: "http://127.0.0.1:" + self + "/", AllowHTTPPlaintext: true, Method: Bearer}, Material{Value: synth(t, "v")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Save on the daemon port = %v", err)
	}
}

func TestPolicyTokenEndpointRules(t *testing.T) {
	for _, tc := range []struct {
		endpoint string
		optIn    bool
		ok       bool
	}{
		{"https://idp.example/oauth/token", false, true},
		{"http://10.0.0.5:8080/token", true, true},
		{"http://idp.example/token", true, false},
		{"https://idp.example/token?x=1", false, false},
		{"https://idp.example/a/../token", false, false},
		{"", false, false},
	} {
		target := "https://api.example.com/"
		if tc.optIn {
			target = "http://10.0.0.5:8080/api"
		}
		slot := Slot{Name: "m2m", TargetURL: target, AllowHTTPPlaintext: tc.optIn, Method: ClientCredentials, ClientID: "c", TokenEndpoint: tc.endpoint}
		if err := validateSlot(&slot, testSelfPort); (err == nil) != tc.ok {
			t.Fatalf("token endpoint %q: err %v, want ok %v", tc.endpoint, err, tc.ok)
		}
	}
	noID := Slot{Name: "m2m", TargetURL: "https://a.example/", Method: ClientCredentials, TokenEndpoint: "https://a.example/t"}
	if err := validateSlot(&noID, testSelfPort); !errors.Is(err, ErrInvalid) {
		t.Fatalf("client_credentials without client_id: %v", err)
	}
	expiring := Slot{Name: "m2m", TargetURL: "https://a.example/", Method: ClientCredentials, ClientID: "c", TokenEndpoint: "https://a.example/t", ExpiresAt: time.Unix(1, 0)}
	if err := validateSlot(&expiring, testSelfPort); !errors.Is(err, ErrInvalid) {
		t.Fatalf("client_credentials with persisted expiry: %v", err)
	}
	stray := Slot{Name: "b", TargetURL: "https://a.example/", Method: Bearer, TokenEndpoint: "https://a.example/t"}
	if err := validateSlot(&stray, testSelfPort); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bearer with token endpoint: %v", err)
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestPolicyMatchesScope(t *testing.T) {
	api := Slot{TargetURL: "https://api.example.com/v1"}
	root := Slot{TargetURL: "https://api.example.com/"}
	local3000 := Slot{TargetURL: "http://127.0.0.1:3000/", AllowHTTPPlaintext: true}
	for _, tc := range []struct {
		slot Slot
		raw  string
		want bool
	}{
		{api, "https://api.example.com/v1", true},
		{api, "https://API.example.com:443/v1/users?page=2", true},
		{api, "https://api.example.com/v1/", true},
		{api, "https://api.example.com/v10", false},
		{api, "https://api.example.com/v2/x", false},
		{api, "https://api.example.com/", false},
		{api, "https://api.example.com/v1/../admin", false},
		{api, "https://api.example.com/v1/%2e%2e/admin", false},
		{api, "https://api.example.com/v1%2Fadmin", false},
		{api, "https://api.example.com:8443/v1", false},
		{api, "http://api.example.com/v1", false},
		{api, "https://user@api.example.com/v1", false},
		{api, "https://api.example.com.evil.example/v1", false},
		{root, "https://api.example.com", true},
		{root, "https://api.example.com/anything/deep", true},
		{local3000, "http://127.0.0.1:3000/x", true},
		{local3000, "http://127.0.0.1:8080/x", false},
		{local3000, "http://[::ffff:127.0.0.1]:3000/x", true},
		{local3000, "https://127.0.0.1:3000/x", false},
		{Slot{TargetURL: "http://127.0.0.1:3000/"}, "http://127.0.0.1:3000/x", false},
		{Slot{TargetURL: "not a url"}, "https://api.example.com/", false},
	} {
		if got := Matches(tc.slot, mustURL(t, tc.raw)); got != tc.want {
			t.Fatalf("Matches(%s, %s) = %v, want %v", tc.slot.TargetURL, tc.raw, got, tc.want)
		}
	}
	if Matches(api, nil) {
		t.Fatal("Matches(nil) = true")
	}
}

func TestPolicyInjectionFields(t *testing.T) {
	for _, tc := range []struct {
		slot Slot
		ok   bool
	}{
		{Slot{Method: Header, Field: "X-Api-Key"}, true},
		{Slot{Method: Header, Field: "PRIVATE-TOKEN", Prefix: ""}, true},
		{Slot{Method: Header, Field: "Host"}, false},
		{Slot{Method: Header, Field: "content-length"}, false},
		{Slot{Method: Header, Field: "Proxy-Authorization"}, false},
		{Slot{Method: Header, Field: "X Key"}, false},
		{Slot{Method: Header, Field: ""}, false},
		{Slot{Method: Header, Field: "X-Key", Prefix: "a\r\nb"}, false},
		{Slot{Method: Query, Field: "api_key"}, true},
		{Slot{Method: Query, Field: "a=b"}, false},
		{Slot{Method: Query, Field: "k", Prefix: "x"}, false},
		{Slot{Method: Bearer, Field: "authorization", Prefix: "Bearer "}, true},
		{Slot{Method: Bearer, Field: "X-Other"}, false},
		{Slot{Method: Bearer, Prefix: "Token "}, false},
		{Slot{Method: Basic, Prefix: "Bearer "}, false},
		{Slot{Method: "digest"}, false},
		{Slot{Method: ""}, false},
	} {
		slot := tc.slot
		slot.Name, slot.TargetURL = "x", "https://a.example/"
		if err := validateSlot(&slot, testSelfPort); (err == nil) != tc.ok {
			t.Fatalf("%s field %q prefix %q: err %v, want ok %v", tc.slot.Method, tc.slot.Field, tc.slot.Prefix, err, tc.ok)
		}
	}
	for _, tc := range []struct {
		slot          Slot
		header, query string
	}{
		{Slot{Method: Bearer}, "Authorization", ""},
		{Slot{Method: Basic}, "Authorization", ""},
		{Slot{Method: PKCE}, "Authorization", ""},
		{Slot{Method: Header, Field: "PRIVATE-TOKEN"}, "PRIVATE-TOKEN", ""},
		{Slot{Method: Query, Field: "key"}, "", "key"},
	} {
		if h, q := InjectionPoint(tc.slot); h != tc.header || q != tc.query {
			t.Fatalf("InjectionPoint(%s) = %q %q", tc.slot.Method, h, q)
		}
	}
}

func TestPolicyMaterialPerMethod(t *testing.T) {
	v := func() wscred.Secret { return synth(t, "v") }
	base := Slot{Name: "x", TargetURL: "https://a.example/", TokenEndpoint: "https://a.example/t", ClientID: "c"}
	for _, tc := range []struct {
		method string
		m      Material
		ok     bool
	}{
		{Bearer, Material{Value: v()}, true},
		{Bearer, Material{Value: v(), Password: v()}, false},
		{Basic, Material{Username: v()}, true},
		{Basic, Material{Username: wscred.NewSecret("a:b"), Password: v()}, false},
		{Basic, Material{Password: v()}, false},
		{ClientCredentials, Material{ClientSecret: v()}, true},
		{ClientCredentials, Material{ClientSecret: v(), AccessToken: v()}, false},
		{PKCE, Material{AccessToken: v(), RefreshToken: v()}, true},
		{PKCE, Material{RefreshToken: v()}, false},
		{Device, Material{AccessToken: v()}, true},
		{Query, Material{Value: wscred.NewSecret("a\nb")}, false},
	} {
		slot := base
		slot.Method = tc.method
		if tc.method != ClientCredentials && tc.method != PKCE && tc.method != Device {
			slot.TokenEndpoint, slot.ClientID = "", ""
		}
		if tc.method == Query {
			slot.Field = "k"
		}
		err := validateMaterial(slot, tc.m)
		if (err == nil) != tc.ok {
			t.Fatalf("%s: err %v, want ok %v", tc.method, err, tc.ok)
		}
		if err != nil {
			mustNotLeak(t, tc.method+" error", err.Error(), tc.m.Value, tc.m.Username, tc.m.Password, tc.m.ClientSecret, tc.m.AccessToken, tc.m.RefreshToken)
		}
	}
}

func TestSlotNameAndAliasRules(t *testing.T) {
	for _, tc := range []struct {
		name, alias string
		ok          bool
	}{
		{"default", "", true},
		{"release-bot", "gh-bot", true},
		{"a.b_c-d", "jira", true},
		{"Default", "", false},
		{"-x", "", false},
		{"..", "", false},
		{"a/b", "", false},
		{"", "", false},
		{"x", "github.com", false},
		{"x", "localhost", false},
		{"x", "Upper", false},
		{"x", "a_b", false},
	} {
		slot := Slot{Name: tc.name, Alias: tc.alias, TargetURL: "https://a.example/", Method: Bearer}
		if err := validateSlot(&slot, testSelfPort); (err == nil) != tc.ok {
			t.Fatalf("name %q alias %q: err %v, want ok %v", tc.name, tc.alias, err, tc.ok)
		}
	}
	vis := Slot{Name: "x", TargetURL: "https://a.example/", Method: Bearer, Visibility: "public"}
	if err := validateSlot(&vis, testSelfPort); !errors.Is(err, ErrInvalid) {
		t.Fatalf("visibility public: %v", err)
	}
	def := Slot{Name: "x", TargetURL: "https://a.example/", Method: Bearer}
	if err := validateSlot(&def, testSelfPort); err != nil || def.Visibility != ExplicitGrant {
		t.Fatalf("default visibility = %q, %v", def.Visibility, err)
	}
}

func TestForgeTargetMapping(t *testing.T) {
	for _, tc := range []struct {
		forge, git, target, api string
	}{
		{ForgeGitHub, "github.com", "https://api.github.com/", "api.github.com"},
		{ForgeGitHub, "ghe.corp.example", "https://ghe.corp.example/api/v3", "ghe.corp.example"},
		{ForgeGitHub, "ghe.corp.example:8443", "https://ghe.corp.example:8443/api/v3", "ghe.corp.example:8443"},
		{ForgeGitLab, "gitlab.com", "https://gitlab.com/api/v4", "gitlab.com"},
		{ForgeGitLab, "gitlab.corp.local", "https://gitlab.corp.local/api/v4", "gitlab.corp.local"},
	} {
		target, api, err := ForgeTarget(tc.forge, tc.git)
		if err != nil || target != tc.target || api != tc.api {
			t.Fatalf("ForgeTarget(%s, %s) = %q %q %v", tc.forge, tc.git, target, api, err)
		}
	}
	for _, tc := range [][2]string{
		{ForgeGitHub, "https://github.com"}, {ForgeGitHub, "github.com/org"}, {ForgeGitHub, "GitHub.com"},
		{ForgeGitHub, "user@github.com"}, {ForgeGitLab, "gitlab.com:443"}, {"bitbucket", "bitbucket.org"}, {ForgeGitLab, ""},
	} {
		if _, _, err := ForgeTarget(tc[0], tc[1]); !errors.Is(err, ErrInvalid) {
			t.Fatalf("ForgeTarget(%s, %q) = %v, want ErrInvalid", tc[0], tc[1], err)
		}
	}
}

func TestForgeBindingOnSave(t *testing.T) {
	for _, tc := range []struct {
		slot Slot
		ok   bool
	}{
		{Slot{TargetURL: "https://api.github.com/", GitHost: "github.com", APIHost: "api.github.com"}, true},
		{Slot{TargetURL: "https://ghe.example/api/v3", GitHost: "ghe.example", APIHost: "ghe.example"}, true},
		{Slot{TargetURL: "https://gitlab.example/api/v4/", GitHost: "gitlab.example", APIHost: "gitlab.example"}, true},
		{Slot{TargetURL: "https://api.github.com/", GitHost: "github.com"}, false},
		{Slot{TargetURL: "https://evil.example/", GitHost: "github.com", APIHost: "api.github.com"}, false},
		{Slot{TargetURL: "https://ghe.example/", GitHost: "ghe.example", APIHost: "ghe.example"}, false},
		{Slot{TargetURL: "https://ghe.example/api/v3", GitHost: "ghe.example", APIHost: "other.example"}, false},
	} {
		slot := tc.slot
		slot.Name, slot.Method = "x", Bearer
		if err := validateSlot(&slot, testSelfPort); (err == nil) != tc.ok {
			t.Fatalf("%s git %q api %q: err %v, want ok %v", tc.slot.TargetURL, tc.slot.GitHost, tc.slot.APIHost, err, tc.ok)
		}
	}
}

func TestPolicyTokenEndpointKeepsTrailingSlash(t *testing.T) {
	for _, ep := range []string{"https://idp.example/oauth/token/", "https://idp.example/"} {
		slot := Slot{Name: "m2m", TargetURL: "https://a.example/", Method: ClientCredentials, ClientID: "c", TokenEndpoint: ep}
		if err := validateSlot(&slot, testSelfPort); err != nil || slot.TokenEndpoint != ep {
			t.Fatalf("endpoint %q became %q, %v", ep, slot.TokenEndpoint, err)
		}
	}
	slot := Slot{Name: "m2m", TargetURL: "https://a.example/api/", Method: Bearer}
	if err := validateSlot(&slot, testSelfPort); err != nil || slot.TargetURL != "https://a.example/api" {
		t.Fatalf("target = %q, %v", slot.TargetURL, err)
	}
}

func TestPolicyRejectsNestedEncodedTraversal(t *testing.T) {
	for _, p := range []string{"/a/%252e%252e/b", "/a%252fb", "/a%25252F", "/a%255c", "/a%2500", "/a/%2E%2e"} {
		if _, err := CanonicalTarget("https://a.example" + p); !errors.Is(err, ErrInvalid) {
			t.Fatalf("target path %q: %v", p, err)
		}
		slot := Slot{Name: "m2m", TargetURL: "https://a.example/", Method: ClientCredentials, ClientID: "c", TokenEndpoint: "https://a.example" + p}
		if err := validateSlot(&slot, testSelfPort); !errors.Is(err, ErrInvalid) {
			t.Fatalf("token endpoint path %q: %v", p, err)
		}
		if Matches(Slot{TargetURL: "https://a.example/a"}, mustURL(t, "https://a.example/a"+p)) {
			t.Fatalf("request path %q matched", p)
		}
	}
	if _, err := CanonicalTarget("https://a.example/a%25b"); err != nil {
		t.Fatalf("plain escaped percent refused: %v", err)
	}
}

func TestPolicySafePathMixedAndBoundedDecoding(t *testing.T) {
	// Mixed nesting a lenient server decodes into an encoded dot, separator,
	// backslash, or NUL is refused at every depth.
	for _, p := range []string{
		"/a/%25%32%65%25%32%65/b", "/a/%%32%65%%32%65/b", "/a%25%32%66b", "/a%25%35%63b", "/a%25%30%30",
		"/a/%25%32%45", "/a/%2525%32%65", "/a%0a", "/a%250d",
	} {
		if safePath(p) {
			t.Fatalf("safePath(%q) = true", p)
		}
	}
	// Escaped percent, raw percent, and escaped UTF-8 stay ordinary.
	for _, p := range []string{"/a%25b", "/100%25", "/a%2525", "/a%25bc", "/caf%C3%A9/%E2%82%AC", "/a%20b", "/v1/"} {
		if !safePath(p) {
			t.Fatalf("safePath(%q) = false", p)
		}
	}
	if !Matches(Slot{TargetURL: "https://a.example/caf%C3%A9"}, mustURL(t, "https://a.example/caf%C3%A9/x%25y")) {
		t.Fatal("escaped UTF-8 and percent outside the prefix did not match")
	}
	// Nesting is bounded: maxPathDecodeDepth layers decode to a fixed point,
	// one more is refused.
	nest := func(n int) string {
		p := "%41"
		for range n - 1 {
			p = strings.Replace(p, "%", "%25", 1)
		}
		return "/a" + p
	}
	if !safePath(nest(maxPathDecodeDepth)) {
		t.Fatalf("%d decoding layers refused", maxPathDecodeDepth)
	}
	if safePath(nest(maxPathDecodeDepth + 1)) {
		t.Fatalf("%d decoding layers accepted", maxPathDecodeDepth+1)
	}
	// A long caller path is judged in bounded, linear passes: a deep %25
	// chain fails closed, a long run of literal escaped percents passes.
	deep := "/a%" + strings.Repeat("25", 1<<15) + "2e"
	if safePath(deep) {
		t.Fatal("deep %25 chain accepted")
	}
	if !safePath("/" + strings.Repeat("%25", 1<<16)) {
		t.Fatal("long literal percent run refused")
	}
	u := mustURL(t, "https://a.example/x")
	u.RawPath, u.Path = "/x/%%32%65%%32%65/admin", "/x/%2e%2e/admin"
	if SafeRequestPath(u) || Matches(Slot{TargetURL: "https://a.example/x"}, u) {
		t.Fatal("mixed nested request path accepted")
	}
}

func TestPolicySameHost(t *testing.T) {
	slot := Slot{TargetURL: "https://api.example.com/v1"}
	for raw, want := range map[string]bool{
		"http://API.example.com/v1":       true,
		"https://api.example.com:8443/v2": true,
		"https://api.example.com.evil/v1": false,
		"https://example.com/v1":          false,
	} {
		if got := SameHost(slot, mustURL(t, raw)); got != want {
			t.Fatalf("SameHost(%s) = %v", raw, got)
		}
	}
	if !SameHost(Slot{TargetURL: "http://10.0.0.1:3000/"}, mustURL(t, "https://[::ffff:10.0.0.1]/")) {
		t.Fatal("mapped IPv4 literal is not the same host")
	}
	if SameHost(slot, nil) || SameHost(Slot{TargetURL: "bad"}, mustURL(t, "https://bad/")) || SafeRequestPath(nil) {
		t.Fatal("nil or invalid input judged")
	}
}

func TestPolicyAliasDoesNotShadowManagedHost(t *testing.T) {
	linked := Slot{ID: "slt_l", Name: "openrouter", Alias: "openrouter", TargetURL: "https://openrouter.ai/", Method: Bearer, Linked: true}
	other := Slot{ID: "slt_a", Name: "a", Alias: "jira", TargetURL: "https://intranet/"}
	existing := []Slot{linked, other}
	for _, cand := range []Slot{
		{ID: "slt_n", Name: "n", TargetURL: "https://openrouter/"},
		{ID: "slt_n", Name: "n", TargetURL: "https://jira/"},
		{ID: "slt_n", Name: "n", Alias: "intranet", TargetURL: "https://z.example/"},
	} {
		if err := conflict(cand, existing); !errors.Is(err, ErrConflict) {
			t.Fatalf("%+v: %v, want ErrConflict", cand, err)
		}
	}
	if err := conflict(Slot{ID: "slt_n", Name: "n", Alias: "fresh", TargetURL: "https://z.example/"}, existing); err != nil {
		t.Fatal(err)
	}
}

func TestPolicyValidateProposal(t *testing.T) {
	id := "slt_" + strings.Repeat("0a", 16)
	got, err := ValidateProposal(Slot{ID: id, Name: "ci", TargetURL: "HTTPS://Api.Example.com:443/v1/", Method: Bearer, Field: "authorization", Prefix: "Bearer "}, testSelfPort)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id || got.TargetURL != "https://api.example.com/v1" || got.Visibility != ExplicitGrant || got.Field != "" || got.Prefix != "" || got.AllowHTTPPlaintext {
		t.Fatalf("canonical proposal = %+v", got)
	}
	// The owner supplies the client ID later; the token endpoint stays mandatory.
	cc, err := ValidateProposal(Slot{Name: "m2m", TargetURL: "https://api.example.com/", Method: ClientCredentials, TokenEndpoint: "https://auth.example.com/token/"}, testSelfPort)
	if err != nil || cc.TokenEndpoint != "https://auth.example.com/token/" || cc.ClientID != "" {
		t.Fatalf("client credentials proposal = %+v, %v", cc, err)
	}
	// An http target is judged as though the owner opted in, but the opt-in
	// itself is never carried by the proposal.
	local, err := ValidateProposal(Slot{Name: "dev", TargetURL: "http://127.0.0.1:3000/api", Method: Header, Field: "X-Api-Key"}, testSelfPort)
	if err != nil || local.AllowHTTPPlaintext || local.TargetURL != "http://127.0.0.1:3000/api" {
		t.Fatalf("local http proposal = %+v, %v", local, err)
	}
	self := strconv.Itoa(testSelfPort)
	for name, slot := range map[string]Slot{
		"device":           {Name: "gh", TargetURL: "https://api.github.com/", Method: Device},
		"pkce":             {Name: "gl", TargetURL: "https://gitlab.example/api/v4", Method: PKCE, TokenEndpoint: "https://gitlab.example/oauth/token"},
		"no endpoint":      {Name: "m2m", TargetURL: "https://api.example.com/", Method: ClientCredentials},
		"client id":        {Name: "m2m", TargetURL: "https://api.example.com/", Method: ClientCredentials, TokenEndpoint: "https://auth.example.com/token", ClientID: "abc"},
		"scopes":           {Name: "m2m", TargetURL: "https://api.example.com/", Method: ClientCredentials, TokenEndpoint: "https://auth.example.com/token", Scopes: []string{"read"}},
		"plaintext opt-in": {Name: "dev", TargetURL: "http://127.0.0.1:3000/", Method: Bearer, AllowHTTPPlaintext: true},
		"forge mapping":    {Name: "gh", TargetURL: "https://api.github.com/", Method: Bearer, GitHost: "github.com", APIHost: "api.github.com"},
		"expiry":           {Name: "a", TargetURL: "https://api.example.com/", Method: Bearer, ExpiresAt: time.Unix(1, 0)},
		"linked":           {Name: "a", TargetURL: "https://openrouter.ai/", Method: Bearer, Linked: true},
		"linked edit":      {ID: id, Name: "a", TargetURL: "https://openrouter.ai/", Method: Bearer, Linked: true},
		"linked id":        {ID: LinkedOpenRouterID, Name: "default", TargetURL: "https://openrouter.ai/", Method: Bearer},
		"malformed id":     {ID: "slt_XYZ", Name: "a", TargetURL: "https://api.example.com/", Method: Bearer},
		"public http":      {Name: "a", TargetURL: "http://api.example.com/", Method: Bearer},
		"hostname http":    {Name: "a", TargetURL: "http://build.corp.local/", Method: Bearer},
		"self port":        {Name: "a", TargetURL: "http://127.0.0.1:" + self + "/", Method: Bearer},
		"endpoint self":    {Name: "a", TargetURL: "https://api.example.com/", Method: ClientCredentials, TokenEndpoint: "https://localhost:" + self + "/token"},
		"query in target":  {Name: "a", TargetURL: "https://api.example.com/?k=v", Method: Bearer},
		"userinfo":         {Name: "a", TargetURL: "https://u:p@api.example.com/", Method: Bearer},
		"bad name":         {Name: "Bad Name", TargetURL: "https://api.example.com/", Method: Bearer},
		"unknown method":   {Name: "a", TargetURL: "https://api.example.com/", Method: "cookie"},
		"bad visibility":   {Name: "a", TargetURL: "https://api.example.com/", Method: Bearer, Visibility: "everyone"},
		"framing header":   {Name: "a", TargetURL: "https://api.example.com/", Method: Header, Field: "Host"},
	} {
		if got, err := ValidateProposal(slot, testSelfPort); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: ValidateProposal = %+v, %v; want ErrInvalid", name, got, err)
		}
	}
}

// genericPKCEInput is one ValidateGenericPKCE call.
type genericPKCEInput struct {
	target, token, clientID, secret string
	scopes                          []string
}

func (in genericPKCEInput) validate() (Slot, error) {
	return ValidateGenericPKCE(in.target, in.token, in.clientID, in.scopes, wscred.NewSecret(in.secret), testSelfPort)
}

func genericPKCEValid() genericPKCEInput {
	return genericPKCEInput{target: "https://api.example/v1", token: "https://id.example/token", clientID: "app", scopes: []string{"read"}}
}

func TestPolicyGenericPKCECanonicalAndOwned(t *testing.T) {
	scopes := []string{"https://scope.example/a.b", "x,y", "x,y"}
	got, err := ValidateGenericPKCE("HTTPS://API.Example:443/v1/", "https://ID.Example:8443/oauth/token/", "app+id/1", scopes, wscred.NewSecret("syn secret:%"), testSelfPort)
	want := Slot{TargetURL: "https://api.example/v1", Method: PKCE, TokenEndpoint: "https://id.example:8443/oauth/token/",
		ClientID: "app+id/1", Scopes: []string{"https://scope.example/a.b", "x,y", "x,y"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("preflight = %+v, %v; want %+v", got, err, want)
	}
	// The result shares no scope storage with its caller.
	scopes[0] = "changed"
	if got.Scopes[0] != want.Scopes[0] {
		t.Fatal("the result's scopes alias the caller's")
	}

	// Save accepts the canonical form and changes neither URL again.
	saved := want
	saved.Name = "generic"
	if err := validateSlot(&saved, testSelfPort); err != nil || saved.TargetURL != want.TargetURL || saved.TokenEndpoint != want.TokenEndpoint {
		t.Fatalf("Save form = %+v, %v", saved, err)
	}

	// No scopes and no secret is a complete public client.
	public := genericPKCEValid()
	public.scopes = nil
	if got, err := public.validate(); err != nil || len(got.Scopes) != 0 {
		t.Fatalf("public client without scopes = %+v, %v", got, err)
	}
}

// Every refusal is ErrInvalid, returns no slot, and quotes no input.
func TestPolicyGenericPKCEBoundaries(t *testing.T) {
	const mark = "leakmark"
	self := strconv.Itoa(testSelfPort)
	pad := func(prefix string, n int) string { return prefix + strings.Repeat("a", n-len(prefix)) }
	times := func(s string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = s
		}
		return out
	}
	// Within the raw limit, but each two-byte rune takes six escaped bytes.
	grows := func(prefix string) string { return prefix + mark + strings.Repeat("\u00e9", maxURLBytes/4) }
	type change = func(*genericPKCEInput)
	scope := func(s string) change { return func(in *genericPKCEInput) { in.scopes = []string{"read", s} } }
	target := func(s string) change { return func(in *genericPKCEInput) { in.target = s } }
	token := func(s string) change { return func(in *genericPKCEInput) { in.token = s } }
	client := func(s string) change { return func(in *genericPKCEInput) { in.clientID = s } }
	secret := func(s string) change { return func(in *genericPKCEInput) { in.secret = s } }

	for name, set := range map[string]change{
		"target at the URL limit":  target(pad("https://api.example/", maxURLBytes)),
		"token at the URL limit":   token(pad("https://id.example/", maxURLBytes)),
		"loopback on another port": token("https://127.0.0.1:" + strconv.Itoa(testSelfPort+1) + "/token"),
		"most scopes":              func(in *genericPKCEInput) { in.scopes = times("s", maxScopes) },
		"longest scope":            scope(strings.Repeat("s", maxScopeBytes)),
		"longest client ID":        client(strings.Repeat("c", maxIDBytes)),
		"longest client secret":    secret(strings.Repeat("s", maxSecretBytes)),
		"any printable secret":     secret(" s:%+\u00e9\\\""),
	} {
		in := genericPKCEValid()
		set(&in)
		if _, err := in.validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	for name, set := range map[string]change{
		"no target":               target(""),
		"http target":             target("http://" + mark + ".example/"),
		"http loopback target":    target("http://127.0.0.1:3000/" + mark),
		"http localhost target":   target("http://localhost:3000/" + mark),
		"target userinfo":         target("https://" + mark + "@api.example/"),
		"target query":            target("https://api.example/?" + mark),
		"target empty fragment":   target("https://api.example/" + mark + "#"),
		"target bad escape":       target("https://api.example/" + mark + "%zz"),
		"target traversal":        target("https://api.example/" + mark + "/%2e%2e/x"),
		"target on own port":      target("https://localhost:" + self + "/" + mark),
		"target over the limit":   target(pad("https://api.example/"+mark, maxURLBytes+1)),
		"target grows past limit": target(grows("https://api.example/")),
		"no token endpoint":       token(""),
		"http token":              token("http://" + mark + ".example/token"),
		"http loopback token":     token("http://127.0.0.1:3000/" + mark),
		"token userinfo":          token("https://" + mark + ":x@id.example/token"),
		"token query":             token("https://id.example/token?" + mark),
		"token fragment":          token("https://id.example/token#" + mark),
		"token backslash":         token("https://id.example\\" + mark),
		"token on own port":       token("https://127.0.0.1:" + self + "/" + mark),
		"token over the limit":    token(pad("https://id.example/"+mark, maxURLBytes+1)),
		"token grows past limit":  token(grows("https://id.example/")),
		"no client ID":            client(""),
		"client ID space":         client(mark + " x"),
		"client ID colon":         client(mark + ":x"),
		"client ID control":       client(mark + "\x7f"),
		"client ID invalid utf8":  client(mark + "\xff"),
		"client ID too long":      client(pad(mark, maxIDBytes+1)),
		"too many scopes":         func(in *genericPKCEInput) { in.scopes = times(mark, maxScopes+1) },
		"scope too long":          scope(pad(mark, maxScopeBytes+1)),
		"empty scope":             scope(""),
		"scope space":             scope(mark + " x"),
		"scope quote":             scope(mark + `"`),
		"scope backslash":         scope(mark + `\`),
		"scope control":           scope(mark + "\t"),
		"scope invalid utf8":      scope(mark + "\xff"),
		"secret too long":         secret(pad(mark, maxSecretBytes+1)),
		"secret control":          secret(mark + "\n"),
		"secret invalid utf8":     secret(mark + "\xff"),
	} {
		in := genericPKCEValid()
		set(&in)
		got, err := in.validate()
		if !errors.Is(err, ErrInvalid) || !reflect.DeepEqual(got, Slot{}) {
			t.Errorf("%s: returned a slot %v, err %v; want ErrInvalid alone", name, !reflect.DeepEqual(got, Slot{}), err)
		} else if strings.Contains(err.Error(), mark) {
			t.Errorf("%s: the error quotes the input", name)
		}
	}
}
