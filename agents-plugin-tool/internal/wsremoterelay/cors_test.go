package wsremoterelay

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type corsFailStore struct{ Store }

func (corsFailStore) Pair(string, string) (Pair, bool, error) {
	return Pair{}, false, errors.New("fixture read failure")
}
func assertCORS(t *testing.T, h http.Header) {
	t.Helper()
	for key, want := range map[string]string{
		"Access-Control-Allow-Origin": "*", "Access-Control-Allow-Methods": "GET, POST, OPTIONS",
		"Access-Control-Allow-Headers": "Content-Type, Authorization", "Access-Control-Max-Age": "86400",
	} {
		if h.Get(key) != want {
			t.Errorf("%s = %q; want %q", key, h.Get(key), want)
		}
	}
	if _, ok := h["Access-Control-Allow-Credentials"]; ok {
		t.Error("unexpected credentials header")
	}
}
func TestCORSAvailabilityAndStoreErrors(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(map[bool]string{false: "store_error", true: "closed"}[closed], func(t *testing.T) {
			s, err := NewServer(Config{HostToken: "host-secret", Store: corsFailStore{NewMemoryStore()}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			if closed {
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
			paths := []string{"/v1/hosts/hostaaaa/pair/redeem", "/v1/hosts/hostaaaa/pair/status"}
			if closed {
				paths = append(paths, "/v1/health")
			}
			for _, path := range paths {
				method := "GET"
				if strings.HasSuffix(path, "redeem") {
					method = "POST"
				}
				r := httptest.NewRecorder()
				s.ServeHTTP(r, httptest.NewRequest(method, path, strings.NewReader(`{"pairing_code":"unknown","client_blob":"sealed"}`)))
				want := 500
				if closed {
					want = 503
				}
				if r.Code != want {
					t.Fatalf("%s: %d %s", path, r.Code, r.Body.String())
				}
				assertCORS(t, r.Header())
				preflight := httptest.NewRecorder()
				s.ServeHTTP(preflight, httptest.NewRequest("OPTIONS", path, nil))
				if preflight.Code != 204 || preflight.Body.Len() != 0 {
					t.Fatalf("preflight: %d %s", preflight.Code, preflight.Body.String())
				}
				assertCORS(t, preflight.Header())
			}
		})
	}
}
