package wsdashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOverlayBrokerSandboxBootstrap(t *testing.T) {
	d := &Daemon{}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := httptest.NewRecorder()
		d.handleOverlaySandbox(rec, httptest.NewRequest(method, "/overlay-sandbox?srcdoc=UNTRUSTED", nil))
		if method == http.MethodPost {
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("POST status %d", rec.Code)
			}
			continue
		}
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("GET status/headers: %d %v", rec.Code, rec.Header())
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox") ||
			strings.Contains(csp, "allow-same-origin") || !strings.Contains(csp, "frame-ancestors 'self'") {
			t.Fatalf("unsafe bootstrap CSP %q", csp)
		}
		body := rec.Body.String()
		if strings.Contains(body, "UNTRUSTED") || !strings.Contains(body, "e.source !== parent") ||
			!strings.Contains(body, "e.origin !== location.origin") {
			t.Fatalf("bootstrap must accept content only from its own parent: %s", body)
		}
	}
}
