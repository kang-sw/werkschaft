package wsremoterelay

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccountCORSOnFailureClosedAndPreflight(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unauthorized", true: "closed"}[closed], func(t *testing.T) {
			s := newAccountTestServer(t, NewMemoryStore(), &fakeClock{})
			if closed {
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
			for _, route := range []string{"enrollments", "roster", "certs", "revocations", "grants"} {
				for _, method := range []string{"OPTIONS", "GET"} {
					w := httptest.NewRecorder()
					s.ServeHTTP(w, httptest.NewRequest(method, "/v1/account/"+route, nil))
					want := 401
					if route == "certs" || route == "revocations" {
						want = 405
					}
					if closed {
						want = 503
					}
					if method == "OPTIONS" {
						want = 204
					}
					if w.Code != want {
						t.Fatalf("%s %s: %d %s", method, route, w.Code, w.Body.String())
					}
					h := w.Header()
					if h.Get("Access-Control-Allow-Headers") != "Content-Type, Authorization, X-WS-Device, X-WS-Timestamp, X-WS-Nonce, X-WS-Signature" || h.Get("Access-Control-Allow-Origin") != "*" || h.Get("Access-Control-Allow-Methods") != "GET, POST, OPTIONS" || h.Get("Access-Control-Max-Age") != "86400" {
						t.Fatalf("account CORS %v", h)
					}
					if strings.Contains(h.Get("Access-Control-Allow-Credentials"), "true") {
						t.Fatal("unexpected credentials header")
					}
				}
			}
		})
	}
}
