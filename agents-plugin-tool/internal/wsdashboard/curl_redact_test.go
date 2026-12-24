package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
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
