package wsdashboard

import (
	"context"
	crand "crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestCurlRedactCallerSecretsAndMetadata(t *testing.T) {
	session, _ := curlFixture(t)
	req := CurlRequest{
		URL: "https://example.test/caller-path-secret?access_token=query-secret",
		Headers: map[string]string{
			"Authorization": "Bearer caller-auth-secret", "X-API-Key": "caller-key-secret",
			"Cookie": "session=caller-cookie-secret; other=other-cookie-secret",
		},
		Body: map[string]any{"password": "caller-path-secret", "nested": map[string]any{"token": "caller-body-secret"}},
	}
	secrets := []string{"caller-auth-secret", "caller-key-secret", "caller-cookie-secret", "other-cookie-secret", "query-secret", "caller-body-secret", "caller-path-secret"}
	reflection := strings.Join(secrets, " ")
	network := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		resp := curlTestResponse(200, reflection)
		resp.Status = "200 " + reflection
		resp.Header.Set(reflection, reflection)
		resp.Header.Set("X-Reflection", reflection)
		resp.Header.Set("Location", "https://evil.test/?private=unknown-location-secret")
		resp.Header.Set("Content-Location", "https://evil.test/?private=unknown-content-location-secret")
		resp.Header.Set("Set-Cookie", "unknown-response-cookie")
		return resp, nil
	})
	out, audit, err := runCurl(context.Background(), session, req, &curlTestSource{}, 1, network)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(struct {
		Out   CurlResponse
		Audit CurlAudit
	}{out, audit})
	for _, secret := range append(secrets, "unknown-location-secret", "unknown-content-location-secret", "unknown-response-cookie") {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("secret leaked: %s", encoded)
		}
	}
	if out.StatusText != "OK" || strings.Contains(audit.Path, "?") {
		t.Fatalf("unsafe metadata: %+v %+v", out, audit)
	}
}

func TestCurlRedactTransportErrors(t *testing.T) {
	session, _ := curlFixture(t)
	const secret = "private-request-key"
	for _, failure := range []string{
		"header name: " + secret,
		"status text " + secret,
		"parse https://example.test/?token=" + secret,
		"Location https://evil.test/?password=" + secret,
	} {
		n := curlFakeNetwork(func(*http.Request) (*http.Response, error) { return nil, errors.New(failure) })
		_, audit, err := runCurl(context.Background(), session, CurlRequest{
			URL: "https://example.test/path?query=" + secret, Headers: map[string]string{"X-API-Key": secret},
		}, &curlTestSource{}, 1, n)
		if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "evil.test") || audit.Path != "/path" {
			t.Fatalf("error reflection: %+v %v", audit, err)
		}
	}
}

func TestCurlRedactEscapesAndPreviewEdge(t *testing.T) {
	req := CurlRequest{
		URL:     "https://example.test/?token=" + url.QueryEscape("query/secret+test"),
		Headers: map[string]string{"Authorization": "Bearer caller-secret-abcdef"},
		Body:    map[string]any{"password": "quote\"secret"},
	}
	redact := curlRedactor(req, "active-managed-secret")
	for _, raw := range []string{
		"query/secret+test", url.QueryEscape("query/secret+test"), url.PathEscape("query/secret+test"),
		"caller-secret-abcdef", "active-managed-secret", "quote\"secret", `quote\"secret`,
	} {
		if clean := redact(raw); strings.Contains(clean, raw) {
			t.Fatalf("redaction missing: %q", raw)
		}
	}
	raw := strings.Repeat("a", curlInlineCap-2) + "caller-secret-"
	if clean := redact(raw); strings.Contains(clean, "caller-secret-") {
		t.Fatal("preview edge secret leaked")
	}
}

func TestCurlHostAuditCountsBeforeExtraction(t *testing.T) {
	session, _ := curlFixture(t)
	raw := `{"data":[{"b64_json":"aGVsbG8="}],"usage":{"total_tokens":2}}`
	n := curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				return nil, err
			}
		}
		return curlTestResponse(200, raw), nil
	})
	out, audit, err := runCurl(context.Background(), session, CurlRequest{
		URL: "https://example.test/api?private=value", Method: "POST", Body: "request-payload", OutputPath: "out.bin", ExtractBase64Path: "data[0].b64_json",
	}, &curlTestSource{}, 1, n)
	if err != nil || out.Bytes != 5 || audit.RespBytes != int64(len(raw)) || audit.ReqBytes != 15 || out.Usage == nil || audit.Path != "/api" {
		t.Fatalf("extraction counts: %+v %+v %v", out, audit, err)
	}
}

func TestCurlHostResponseReadErrorIsSafe(t *testing.T) {
	session, _ := curlFixture(t)
	n := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		resp := curlTestResponse(200, "")
		resp.Body = io.NopCloser(curlFailingReader{})
		return resp, nil
	})
	out, _, err := runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/"}, &curlTestSource{}, 1, n)
	if err == nil || out.Status != 200 || strings.Contains(err.Error(), "private-read-error") {
		t.Fatalf("response error leak %+v %v", out, err)
	}
}

type curlFailingReader struct{}

func (curlFailingReader) Read([]byte) (int, error) { return 0, errors.New("private-read-error") }

func TestCurlRedactUnicodeEscapedResponse(t *testing.T) {
	redact := curlRedactor(CurlRequest{Headers: map[string]string{"X-API-Key": "abc-secret"}}, "active-key")
	raw := `{"echo":"\u0061bc-secret","active":"\u0061ctive-key"}`
	clean := redact(raw)
	if strings.Contains(clean, "secret") || strings.Contains(clean, "ctive-key") || !strings.Contains(clean, "[REDACTED]") {
		t.Fatalf("escaped secret leaked: %s", clean)
	}
}

func TestCurlRedactProxyCredentialReflection(t *testing.T) {
	session, _ := curlFixture(t)
	const password = "proxy-private-password"
	proxyURL, _ := url.Parse("http://proxy-user:" + password + "@proxy.test:8080")
	n := curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
		return curlTestResponse(200, password), nil
	})
	n.proxy = func(*http.Request) (*url.URL, error) { return proxyURL, nil }
	// Exercise the real proxy selection while keeping transport traffic isolated.
	n.transport = func(transport *http.Transport) http.RoundTripper {
		return curlTestRoundTrip(func(req *http.Request) (*http.Response, error) {
			if _, err := transport.Proxy(req); err != nil {
				return nil, err
			}
			return curlTestResponse(200, password), nil
		})
	}
	out, _, err := runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/"}, &curlTestSource{}, 1, n)
	if err != nil || strings.Contains(out.Body, password) || !strings.Contains(out.Body, "[REDACTED]") {
		t.Fatalf("proxy secret leaked: %+v %v", out, err)
	}
}

func TestCurlHostPayloadErrorDiagnostics(t *testing.T) {
	session, _ := curlFixture(t)
	for _, test := range []struct{ body, path, want string }{
		{"not JSON", "data[0]", "JSON"},
		{`{"data":[]}`, "data[0]", "missing"},
		{`{"data":["!invalid"]}`, "data[0]", "base64"},
	} {
		n := curlFakeNetwork(func(*http.Request) (*http.Response, error) { return curlTestResponse(200, test.body), nil })
		_, _, err := runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/", OutputPath: "out.bin", ExtractBase64Path: test.path}, &curlTestSource{}, 1, n)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("missing actionable extraction error: %v", err)
		}
	}
	// The authorizer can revoke in payload preflight after the initial check.
	calls := 0
	session.Authorize = func() error {
		calls++
		if calls > 1 {
			return errors.New("unknown-private-authorization-error")
		}
		return nil
	}
	_, _, err := runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/"}, &curlTestSource{}, 1, curlFakeNetwork(nil))
	if err == nil || strings.Contains(err.Error(), "unknown-private") {
		t.Fatalf("raw preflight error: %v", err)
	}
}

func TestCurlRedactOrdinaryQueryParamsPreserved(t *testing.T) {
	session, _ := curlFixture(t)
	req := CurlRequest{
		URL: "https://example.test/api/v1/items?page=1&q=E&token=secret-query-tok&login=secret-login-val&X-Amz-Signature=secret-sig-val",
	}
	const body = `{"page":1,"count":"1","label":"E","method":"GET","path":"/api/v1/items","echo":"secret-query-tok secret-login-val secret-sig-val"}`
	n := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		resp := curlTestResponse(200, body)
		resp.Header.Set("Content-Length", "1")
		resp.Header.Set("Content-Type", "application/json")
		resp.Header.Set("X-Page", "1")
		resp.Header.Set("X-Code", "E")
		resp.Header.Set("Set-Cookie", "sid=cookie-val")
		return resp, nil
	})
	out, audit, err := runCurl(context.Background(), session, req, &curlTestSource{}, 1, n)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"page":1`, `"count":"1"`, `"label":"E"`, `"method":"GET"`, `"path":"/api/v1/items"`} {
		if !strings.Contains(out.Body, want) {
			t.Fatalf("ordinary value corrupted (%s missing): %s", want, out.Body)
		}
	}
	for _, secret := range []string{"secret-query-tok", "secret-login-val", "secret-sig-val", "cookie-val"} {
		if strings.Contains(out.Body, secret) {
			t.Fatalf("sensitive query/header secret leaked (%s): %s", secret, out.Body)
		}
	}
	if out.Headers["Content-Length"] != "1" || out.Headers["Content-Type"] != "application/json" ||
		out.Headers["X-Page"] != "1" || out.Headers["X-Code"] != "E" || out.Headers["Set-Cookie"] != "[REDACTED]" {
		t.Fatalf("headers corrupted or leaked: %+v", out.Headers)
	}
	if audit.Host != "example.test" || audit.Path != "/api/v1/items" {
		t.Fatalf("audit metadata corrupted: %+v", audit)
	}
}

func TestCurlRedactSentinelNoExpansion(t *testing.T) {
	session, _ := curlFixture(t)
	for _, tc := range []struct {
		name   string
		secret string
		header map[string]string
		body   string
	}{
		{"literal-sentinel", "[REDACTED]", nil, `{"a":"[REDACTED]","b":"%5BREDACTED%5D"}`},
		{"substring-redacted", "REDACTED", nil, `{"a":"[REDACTED]","b":"REDACTED"}`},
		{"substring-letter", "E", map[string]string{"X-API-Key": "E"}, `{"a":"[REDACTED]","b":"E"}`},
		{"substring-act", "ACT", map[string]string{"X-API-Key": "ACT"}, `{"a":"[REDACTED]","b":"ACT"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := CurlRequest{URL: "https://example.test/api", Headers: tc.header}
			redact := curlRedactor(req, tc.secret)
			once := redact(tc.body)
			twice := redact(once)
			thrice := redact(twice)
			if twice != once || thrice != once {
				t.Fatalf("redactor not idempotent:\n1: %q\n2: %q\n3: %q", once, twice, thrice)
			}
			// End-to-end through runCurl on a near-cap sentinel body must not exceed cap.
			large := strings.Repeat("[REDACTED]", curlInlineCap/len("[REDACTED]"))
			n := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
				resp := curlTestResponse(200, large)
				resp.Header.Set("Content-Type", "text/plain")
				return resp, nil
			})
			out, _, err := runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/api", Headers: tc.header}, &curlTestSource{}, 1, n)
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Body) > curlInlineCap || out.Body != large {
				t.Fatalf("sentinel body expanded or corrupted: len=%d want=%d", len(out.Body), len(large))
			}
		})
	}
	// Trailing sentinel at >= curlInlineCap must not trigger partial-edge amplification.
	redact := curlRedactor(CurlRequest{Headers: map[string]string{"X-API-Key": "REDACTED-LONG"}}, "")
	edge := strings.Repeat("x", curlInlineCap) + "[REDACTED]"
	if got := redact(edge); got != edge {
		t.Fatalf("trailing sentinel expanded: len=%d want=%d", len(got), len(edge))
	}
}

func TestCurlRedactHeaderKeyCollisions(t *testing.T) {
	redact := curlRedactor(CurlRequest{Headers: map[string]string{"X-API-Key": "Alpha", "X-Other-Key": "Beta"}}, "")
	hdr := http.Header{}
	hdr.Set("X-Alpha", "val-a")
	hdr.Set("X-Beta", "val-b")
	hdr.Set("Content-Length", "1")
	hdr.Set("Set-Cookie", "s=1")
	got := curlResponseHeaders(hdr, redact)
	if got["X-[REDACTED]"] != "[REDACTED]" {
		t.Fatalf("colliding header keys did not collapse to [REDACTED]: %+v", got)
	}
	if got["Content-Length"] != "1" || got["Set-Cookie"] != "[REDACTED]" {
		t.Fatalf("nonsecret or sensitive header wrong: %+v", got)
	}
	// Direct redaction helper also resolves colliding keys deterministically.
	colliding := curlRedactHeaders(map[string]string{
		"X-Alpha":        "safe",
		"X-[REDACTED]":   "[REDACTED]",
		"Content-Length": "1",
	}, redact)
	if colliding["X-[REDACTED]"] != "[REDACTED]" || colliding["Content-Length"] != "1" {
		t.Fatalf("curlRedactHeaders collision wrong: %+v", colliding)
	}
}

func TestCurlRedactConditionalJSONScrubbing(t *testing.T) {
	redact := curlRedactor(CurlRequest{Headers: map[string]string{"X-API-Key": "abc-secret"}}, "active-key")
	// Escaped secret inside JSON string value is scrubbed without HTML-escaping unrelated chars.
	raw := `{"echo":"\u0061bc-secret","link":"https://example.test/?a=1&b=2","tag":"<ok>","nested":{"k":"\u0061ctive-key"}}`
	clean := redact(raw)
	if strings.Contains(clean, "abc-secret") || strings.Contains(clean, "active-key") {
		t.Fatalf("escaped JSON secret leaked: %s", clean)
	}
	if !strings.Contains(clean, "a=1&b=2") || !strings.Contains(clean, "<ok>") {
		t.Fatalf("unrelated HTML/query chars were escaped: %s", clean)
	}
	// Non-secret JSON with backslashes preserves its formatting untouched.
	noSecret := `{"note":"line1\nline2", "num": 1}`
	if got := redact(noSecret); got != noSecret {
		t.Fatalf("non-secret JSON modified: got=%q want=%q", got, noSecret)
	}
	// JSON object key collisions after scrubbing are deterministic and masked.
	keyRedactor := curlRedactor(CurlRequest{Headers: map[string]string{"X-API-Key": "k1", "X-Other-Key": "k2"}}, "")
	collided := keyRedactor(`{"k1":"v1\u0020a","k2":"v2"}`)
	if strings.Contains(collided, "v1") || strings.Contains(collided, "v2") || !strings.Contains(collided, `"[REDACTED]":"[REDACTED]"`) {
		t.Fatalf("collided JSON keys leaked: %s", collided)
	}
	// Query secret appearing as JSON numeric value is scrubbed.
	numRedactor := curlRedactor(CurlRequest{URL: "https://example.test/?token=987654"}, "")
	numClean := numRedactor(`{"tok":987654,"note":"a\nb"}`)
	if strings.Contains(numClean, "987654") {
		t.Fatalf("numeric token leaked: %s", numClean)
	}
}

func TestCurlRedactResponseLocations(t *testing.T) {
	redact := curlRedactor(CurlRequest{
		Headers: map[string]string{"Authorization": "Bearer caller-link-secret", "X-API-Key": "caller +/secret"},
		Body:    map[string]any{"password": "body-link-secret"},
	}, "active-link-secret")
	for _, tc := range []struct {
		name, value string
		safe        bool
	}{
		{"absolute", "https://api.example.test/jobs/123?page=1", true},
		{"http", "http://api.example.test/jobs/123?page=1", true},
		{"root-relative", "/jobs/123?page=1", true},
		{"path-relative", "../jobs/123?page=1", true},
		{"query-relative", "?page=1", true},
		{"network-relative", "//api.example.test/jobs/123?page=1", true},
		{"escaped-path", "/jobs/a%20b?page=1&sort=asc", true},
		{"escaped-percent-path", "/jobs/100%25?page=1", true},
		{"escaped-percent-query", "/jobs?q=100%25", true},
		{"escaped-hash", "/jobs/a%23b?page=1", true},
		{"userinfo", "https://user:pass@example.test/jobs", false},
		{"scheme", "javascript:alert(1)", false},
		{"opaque", "https:jobs/123", false},
		{"malformed", "://malformed", false},
		{"bad-path-escape", "/jobs/%zz", false},
		{"bad-query-escape", "/jobs?page=%zz", false},
		{"control", "/jobs/\x7f", false},
		{"unicode-control", "/jobs/\u0085", false},
		{"escaped-control", "/jobs/%0a", false},
		{"nested-control", "/jobs/%250d", false},
		{"backslash", "https://example.test\\@evil.test/jobs", false},
		{"private", "https://evil.test/?private=unknown-location-secret", false},
		{"token", "https://evil.test/?token=unknown-token", false},
		{"signature", "/jobs?X-Amz-Signature=unknown-signature", false},
		{"login", "/jobs?login=unknown-login", false},
		{"login-param", "/jobs?login_hint=unknown-login", false},
		{"encoded-name", "/jobs?%74oken=unknown-token", false},
		{"nested-name", "/jobs?%2574oken=unknown-token", false},
		{"active", "/jobs/active-link-secret", false},
		{"caller", "/jobs?q=caller-link-secret", false},
		{"body-secret", "/jobs/body-link-secret", false},
		{"encoded-active", "/jobs/%61ctive-link-secret", false},
		{"nested-active", "/jobs/%2561ctive-link-secret", false},
		{"literal-percent-before-active", "/jobs/100%25/%2561ctive-link-secret", false},
		{"literal-percent-before-query-active", "/jobs?q=100%25%2561ctive-link-secret", false},
		{"encoded-caller", "/jobs/%63aller-link-secret", false},
		{"query-encoded-caller", "/jobs?q=caller+%2b%2fsecret", false},
		{"path-encoded-caller", "/jobs/caller%20%2b%2fsecret", false},
		{"fragment", "/jobs#token=fragment-secret", false},
		{"fragment-active", "/jobs#%61ctive-link-secret", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			headers.Set("Location", tc.value)
			headers.Set("Content-Location", tc.value)
			got := curlResponseHeaders(headers, redact)
			want := curlRedactedSentinel
			if tc.safe {
				want = tc.value
			}
			for _, name := range []string{"Location", "Content-Location"} {
				if got[name] != want {
					t.Fatalf("%s = %q, want %q", name, got[name], want)
				}
			}
		})
	}
}

// httpRedactionCase is one case of the shared wsredact credential fixture,
// with placeholders filled by fresh runtime values.
type httpRedactionCase struct {
	name, input, want string
	active            []string
	values            map[string]string
}

var httpRedactionPlaceholder = regexp.MustCompile(`\{\{([a-z_]+)\}\}`)

func loadHTTPRedactionFixture(t *testing.T) []httpRedactionCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "wsredact", "testdata", "http_redaction.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Mask       string `json:"mask"`
		Charset    string `json:"charset"`
		Generators map[string]struct {
			Prefix string `json:"prefix"`
			Length int    `json:"length"`
		} `json:"generators"`
		Cases []struct {
			Name   string   `json:"name"`
			Input  string   `json:"input"`
			Want   string   `json:"want"`
			Active []string `json:"active"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if f.Mask != curlRedactedSentinel || f.Charset == "" || len(f.Cases) == 0 {
		t.Fatalf("fixture header: mask %q, charset %d bytes, %d cases", f.Mask, len(f.Charset), len(f.Cases))
	}
	var out []httpRedactionCase
	for _, c := range f.Cases {
		hc := httpRedactionCase{name: c.Name, want: c.Want, values: map[string]string{}}
		hc.input = httpRedactionPlaceholder.ReplaceAllStringFunc(c.Input, func(m string) string {
			name := m[2 : len(m)-2]
			if v, ok := hc.values[name]; ok {
				return v
			}
			gen, ok := f.Generators[name]
			if !ok || gen.Length <= 0 {
				t.Fatalf("%s: unknown generator %q", c.Name, name)
			}
			v := gen.Prefix + httpRedactionChars(t, f.Charset, gen.Length)
			hc.values[name] = v
			return v
		})
		for _, name := range c.Active {
			v, ok := hc.values[name]
			if !ok {
				t.Fatalf("%s: active %q names no placeholder", c.Name, name)
			}
			hc.active = append(hc.active, v)
		}
		out = append(out, hc)
	}
	return out
}

// httpRedactionChars draws n characters from charset at runtime.
func httpRedactionChars(t *testing.T, charset string, n int) string {
	t.Helper()
	buf := make([]byte, n)
	if _, err := crand.Read(buf); err != nil {
		t.Fatal(err)
	}
	for i, b := range buf {
		buf[i] = charset[int(b)%len(charset)]
	}
	return string(buf)
}

// conceal puts generated values back as placeholders and hides any partial
// run of one, so a failure message never prints synthetic secret material.
func (c httpRedactionCase) conceal(s string) string {
	for name, v := range c.values {
		s = strings.ReplaceAll(s, v, "{{"+name+"}}")
	}
	return regexp.MustCompile(`[A-Za-z0-9_-]{6,}`).ReplaceAllStringFunc(s, func(run string) string {
		for _, v := range c.values {
			if strings.Contains(v, run) {
				return "<partial>"
			}
		}
		return run
	})
}

func (c httpRedactionCase) leaked(s string) []string {
	var names []string
	for name, v := range c.values {
		if strings.Contains(s, v) {
			names = append(names, name)
		}
	}
	return names
}

// TestRedactCredentialsSharedFixture pins the dashboard redaction entry points
// to the shared wsredact fixture.
func TestRedactCredentialsSharedFixture(t *testing.T) {
	for _, c := range loadHTTPRedactionFixture(t) {
		var additional []string
		if len(c.active) > 1 {
			additional = c.active[1:]
		}
		first := ""
		if len(c.active) > 0 {
			first = c.active[0]
		}
		for label, got := range map[string]string{
			"RedactCredentials": RedactCredentials(c.input, c.active...),
			"curlRedactor":      curlRedactor(CurlRequest{}, first, additional...)(c.input),
		} {
			if got != c.want {
				t.Errorf("%s: %s = %q, want %q", c.name, label, c.conceal(got), c.want)
			}
			if names := c.leaked(got); len(names) != 0 {
				t.Errorf("%s: %s leaked %v", c.name, label, names)
			}
		}
	}
}

// TestCurlRedactActiveSecretsRequestLocal proves active secrets belong to one
// redactor: no shared mutable state carries them into another request.
func TestCurlRedactActiveSecretsRequestLocal(t *testing.T) {
	const charset = "abcdefghijklmnopqrstuvwxyz0123456789"
	first := "opaque-" + httpRedactionChars(t, charset, 24)
	second := "opaque-" + httpRedactionChars(t, charset, 24)
	escaped := "opaque/" + httpRedactionChars(t, charset, 12) + "+\"" + httpRedactionChars(t, charset, 12)
	c := httpRedactionCase{values: map[string]string{"first": first, "second": second, "escaped": escaped}}

	redactFirst := curlRedactor(CurlRequest{}, first)
	redactSecond := curlRedactor(CurlRequest{}, "", second, escaped)
	text := "a " + first + " b " + second
	if got := redactFirst(text); got != "a [REDACTED] b "+second {
		t.Fatalf("first redactor = %q", c.conceal(got))
	}
	if got := redactSecond(text); got != "a "+first+" b [REDACTED]" {
		t.Fatalf("second redactor = %q", c.conceal(got))
	}
	if got := RedactCredentials(text); got != text {
		t.Fatalf("RedactCredentials without active values = %q", c.conceal(got))
	}
	encoded, _ := json.Marshal(escaped)
	for _, variant := range []string{url.QueryEscape(escaped), url.PathEscape(escaped), string(encoded[1 : len(encoded)-1])} {
		got := redactSecond("v=" + variant)
		if got != "v=[REDACTED]" || strings.Contains(got, variant) {
			t.Fatalf("additional secret variant = %q", c.conceal(got))
		}
	}
}

// curlBoundValues returns n distinct runtime-synthetic values of size bytes.
func curlBoundValues(t *testing.T, n, size int) []string {
	t.Helper()
	values := make([]string, n)
	for i := range values {
		prefix := "v" + strconv.Itoa(i) + "-"
		values[i] = prefix + httpRedactionChars(t, "abcdefghijklmnopqrstuvwxyz0123456789", size-len(prefix))
	}
	return values
}

// curlAssertWithholds pins an over set: nothing derived, every non-empty text
// withheld whole, every text reported as holding a form, any stream refused.
func curlAssertWithholds(t *testing.T, name string, set *curlSecretSet) {
	t.Helper()
	if !set.over || len(set.forms) != 0 || set.maxLen != 0 || set.empty() {
		t.Fatalf("%s: over=%v forms=%d empty=%v, want an over set with nothing derived", name, set.over, len(set.forms), set.empty())
	}
	if set.mask("plain text") != curlRedactedSentinel || set.scrub(`{"a":"x\u0041"}`) != curlRedactedSentinel || set.mask("") != "" {
		t.Fatalf("%s: an over set must withhold each non-empty text whole", name)
	}
	if !set.contains("plain") || set.partialEdge("plain text") != 0 {
		t.Fatalf("%s: an over set must report every text as affected", name)
	}
	sc := set.scanner()
	if sc == nil || !sc.feed([]byte("x")) {
		t.Fatalf("%s: an over set must refuse every streamed file", name)
	}
	if curlUsageMasked(&CurlUsage{TotalTokens: new(int64)}, set) != nil {
		t.Fatalf("%s: an over set must drop usage", name)
	}
}

// TestCurlSecretSetBoundsBeforeDerivation pins the value bounds, checked
// before any form or KMP table is derived, and the derived-form bounds.
func TestCurlSecretSetBoundsBeforeDerivation(t *testing.T) {
	curlAssertWithholds(t, "count", newCurlSecretSet(curlBoundValues(t, curlSecretMaxValues+1, 16)...))
	curlAssertWithholds(t, "value-bytes", newCurlSecretSet(curlBoundValues(t, 1, curlSecretMaxValueBytes+1)...))
	curlAssertWithholds(t, "total-bytes", newCurlSecretSet(curlBoundValues(t, curlSecretMaxValuesBytes/curlSecretMaxValueBytes+1, curlSecretMaxValueBytes)...))
	// Within the value bounds, but control bytes expand every escape form
	// (\u0001 is six bytes) past the derived-form byte bound.
	var expanding []string
	for i := 0; i < 4; i++ {
		expanding = append(expanding, strconv.Itoa(i)+strings.Repeat("\x01", curlSecretMaxValueBytes-1))
	}
	curlAssertWithholds(t, "form-bytes", newCurlSecretSet(expanding...))

	// Duplicates and blanks do not count; at the bounds the set is precise.
	values := curlBoundValues(t, curlSecretMaxValues, 16)
	set := newCurlSecretSet(append(append(values, values...), "", "")...)
	if set.over || set.empty() {
		t.Fatal("a set at the value bound must stay precise")
	}
	if got := set.mask("< " + values[7] + " >"); got != "< "+curlRedactedSentinel+" >" {
		t.Fatalf("precise mask changed: %d bytes", len(got))
	}
	if set := newCurlSecretSet(curlBoundValues(t, 1, curlSecretMaxValueBytes)...); set.over || len(set.forms) == 0 {
		t.Fatal("a value at the byte bound must stay precise")
	}
}

// TestCurlSecretSetScrubBudget pins the per-text bounds: a short value with
// dense matches past the span bound, or a text past the work budget, is
// withheld whole; texts within the bounds stay precise.
func TestCurlSecretSetScrubBudget(t *testing.T) {
	one := httpRedactionChars(t, "abcdefghijklmnopqrstuvwxyz", 1)
	set := newCurlSecretSet(one)
	if got := set.mask(strings.Repeat(one+"-", 1000)); got != strings.Repeat(curlRedactedSentinel+"-", 1000) {
		t.Fatalf("dense matches within the span bound changed: %d bytes", len(got))
	}
	if got := set.mask(strings.Repeat(one+"-", curlScrubMaxSpans+1)); got != curlRedactedSentinel {
		t.Fatalf("dense matches past the span bound must be withheld, got %d bytes", len(got))
	}
	// Adjacent occurrences each need a sentinel: past the span bound the
	// text is withheld instead of growing tenfold.
	if got := set.mask("<" + strings.Repeat(one, curlScrubMaxSpans+1) + ">"); got != curlRedactedSentinel {
		t.Fatalf("adjacent dense matches past the span bound must be withheld, got %d bytes", len(got))
	}
	// Overlapping occurrences of a longer value merge into one span, so a
	// long dense run stays precise.
	run := newCurlSecretSet(one + one)
	if got := run.mask("<" + strings.Repeat(one, 4*curlScrubMaxSpans) + ">"); got != "<"+curlRedactedSentinel+">" {
		t.Fatalf("overlapping dense matches changed: %d bytes", len(got))
	}

	secret := "s" + httpRedactionChars(t, "abcdefghijklmnopqrstuvwxyz0123456789", 15)
	set = newCurlSecretSet(secret)
	forms := int64(len(set.forms))
	text := "a " + secret + strings.Repeat(".", 22) // 40 bytes
	set.budget.Store(forms * 64)
	if got := set.mask(text); got != "a "+curlRedactedSentinel+strings.Repeat(".", 22) {
		t.Fatalf("text within the work budget changed: %d bytes", len(got))
	}
	if got := set.mask(text); got != curlRedactedSentinel {
		t.Fatalf("text past the work budget must be withheld, got %d bytes", len(got))
	}
	if !set.contains(strings.Repeat(".", 40)) {
		t.Fatal("contains past the work budget must report a form")
	}
	if got := set.mask("ok"); got != "ok" {
		t.Fatal("a small text within the remaining budget must stay precise")
	}

	sc := newCurlSecretSet(secret).scanner()
	sc.budget = forms * 8
	if sc.feed([]byte("12345678")) {
		t.Fatal("clean bytes within the stream budget refused")
	}
	if !sc.feed([]byte("9")) {
		t.Fatal("a stream past its work budget must be refused")
	}
}

// TestCurlRedactBoundsWithholdCallerOverflow pins the redactor over caller
// values past the bounds (a huge body field, too many fields): every text,
// JSON-escaped or not, is withheld whole and nothing reaches the response.
func TestCurlRedactBoundsWithholdCallerOverflow(t *testing.T) {
	huge := curlBoundValues(t, 1, curlSecretMaxValueBytes+1)[0]
	many := map[string]any{}
	for i, v := range curlBoundValues(t, curlSecretMaxValues+1, 16) {
		many["token_"+strconv.Itoa(i)] = v
	}
	for name, body := range map[string]any{"huge": map[string]any{"password": huge}, "many": many} {
		redact := curlRedactor(CurlRequest{Body: body}, "")
		for _, text := range []string{"plain", `{"a":"x\u0041\/"}`, "ghp_" + httpRedactionChars(t, "abcdefghijklmnopqrstuvwxyz", 20)} {
			if got := redact(text); got != curlRedactedSentinel {
				t.Fatalf("%s: redactor past its bounds must withhold, got %d bytes", name, len(got))
			}
		}
		if redact("") != "" {
			t.Fatalf("%s: empty text changed", name)
		}
	}

	session, _ := curlFixture(t)
	network := curlFakeNetwork(func(*http.Request) (*http.Response, error) {
		resp := curlTestResponse(200, `{"echo":"`+huge+`"}`)
		resp.Header.Set("X-Echo", huge[:64])
		return resp, nil
	})
	out, audit, err := runCurl(context.Background(), session, CurlRequest{URL: "https://example.test/api", Body: map[string]any{"password": huge}}, &curlTestSource{}, 1, network)
	if err != nil {
		t.Fatal("request failed")
	}
	encoded, _ := json.Marshal(struct {
		Out   CurlResponse
		Audit CurlAudit
	}{out, audit})
	if strings.Contains(string(encoded), huge[:32]) || out.Body != curlRedactedSentinel {
		t.Fatalf("caller overflow leaked or was not withheld: body %d bytes", len(out.Body))
	}
}

// TestCurlRedactBoundsMediaAndDownloads pins a short caller value against a
// dense media document (withheld string, saved file, bounded body) and an
// over managed set refusing a download and withholding an inline preview.
func TestCurlRedactBoundsMediaAndDownloads(t *testing.T) {
	session, root := curlFixture(t)
	one := httpRedactionChars(t, "abcdefghijklmnopqrstuvwxyz", 1)
	dense, _ := json.Marshal(strings.Repeat(one+"-", curlScrubMaxSpans+1))
	media := `{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString([]byte("\x89PNG-clean")) + `"}],"meta":` + string(dense) + `}`
	path := filepath.Join(root, "image.png")
	p := curlPrepare(t, session, CurlRequest{OutputPath: path, ExtractBase64Path: "data[0].b64_json"})
	redact := curlRedactor(CurlRequest{Headers: map[string]string{"X-API-Key": one}}, "")
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(media))}
	out := CurlResponse{Status: 200, Headers: map[string]string{}}
	// The published path is scrubbed too (it may spell the one-byte value).
	if err := p.receive(context.Background(), resp, &out, redact); err != nil || out.OutputPath == "" {
		t.Fatal("clean media under a dense caller value was not saved")
	}
	if len(out.Body) > 1024 || strings.Contains(out.Body, one) {
		t.Fatalf("dense metadata not withheld: body %d bytes", len(out.Body))
	}
	if saved, _ := os.ReadFile(path); string(saved) != "\x89PNG-clean" {
		t.Fatal("media bytes changed")
	}

	active := curlBoundValues(t, curlSecretMaxValues+1, 16)
	download := filepath.Join(root, "download.bin")
	p = curlPrepare(t, session, CurlRequest{OutputPath: download})
	out, err := curlReceiveAll(p, "application/octet-stream", strings.NewReader("clean bytes"), active...)
	if err == nil || out.OutputPath != "" {
		t.Fatal("an over managed set allowed a download")
	}
	if _, statErr := os.Stat(download); !os.IsNotExist(statErr) {
		t.Fatal("refused download was published")
	}
	p = curlPrepare(t, session, CurlRequest{})
	out, err = curlReceiveAll(p, "text/plain", strings.NewReader("inline text "+active[3]), active...)
	if err != nil || out.Body != curlRedactedSentinel {
		t.Fatalf("an over managed set must withhold the inline body, got %d bytes", len(out.Body))
	}
}
