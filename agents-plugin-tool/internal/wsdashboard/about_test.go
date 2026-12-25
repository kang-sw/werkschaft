package wsdashboard

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func aboutRootNotices(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func aboutServe(t *testing.T, d *Daemon, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/about", d.handleAbout)
	mux.HandleFunc("/api/about/notices", d.handleAboutNotices)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, authRequest(method, path, ""))
	return w
}

func TestAboutRealHandlerRegistration(t *testing.T) {
	d := authFixture(t)
	cookie := authCookie(t, d)
	for _, tc := range []struct{ path, ctype string }{
		{"/api/about", "application/json; charset=utf-8"},
		{"/api/about/notices", "text/plain; charset=utf-8"},
	} {
		r := authRequest(http.MethodGet, tc.path, "")
		r.AddCookie(cookie)
		w := authServe(d, r)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != tc.ctype || w.Body.Len() == 0 {
			t.Fatalf("%s: %d %v body=%d", tc.path, w.Code, w.Header(), w.Body.Len())
		}
		anon := authServe(d, authRequest(http.MethodGet, tc.path, ""))
		if anon.Code == http.StatusOK {
			t.Fatalf("%s served without owner authentication", tc.path)
		}
	}
}

func TestAboutRoutesGetHeadAndMethods(t *testing.T) {
	d := authFixture(t)
	for _, tc := range []struct{ path, ctype string }{
		{"/api/about", "application/json; charset=utf-8"},
		{"/api/about/notices", "text/plain; charset=utf-8"},
	} {
		get := aboutServe(t, d, "GET", tc.path)
		head := aboutServe(t, d, "HEAD", tc.path)
		for _, w := range []*httptest.ResponseRecorder{get, head} {
			if w.Code != 200 || w.Header().Get("Content-Type") != tc.ctype || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s: %d %v", tc.path, w.Code, w.Header())
			}
		}
		if head.Body.Len() != 0 || get.Body.Len() == 0 {
			t.Fatalf("%s: head body %d get body %d", tc.path, head.Body.Len(), get.Body.Len())
		}
		if head.Header().Get("Content-Length") != get.Header().Get("Content-Length") {
			t.Fatalf("%s: HEAD/GET Content-Length differ", tc.path)
		}
		post := aboutServe(t, d, "POST", tc.path)
		if post.Code != 405 || post.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s POST: %d %v", tc.path, post.Code, post.Header())
		}
	}
}

func TestAboutPayloadFieldsAndSizes(t *testing.T) {
	d := authFixture(t)
	root := aboutRootNotices(t)
	var raw map[string]any
	if err := json.Unmarshal(aboutServe(t, d, "GET", "/api/about").Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"name": "Werkschaft", "version": d.endpoint.Version, "license": "Apache-2.0",
		"repository_url": "https://github.com/" + releaseRepository, "notices_url": "/api/about/notices",
		"notices_bytes": float64(len(root))}
	if len(raw) != len(want) {
		t.Fatalf("fields = %v", raw)
	}
	for k, v := range want {
		if raw[k] != v {
			t.Fatalf("%s = %v, want %v", k, raw[k], v)
		}
	}
	decompressed, err := readAboutNotices(thirdPartyNoticesGz)
	if err != nil || len(decompressed) != len(root) {
		t.Fatalf("decompressed %d err %v, root %d", len(decompressed), err, len(root))
	}
}

func TestAboutNoticesBodyMatchesRootFile(t *testing.T) {
	d := authFixture(t)
	w := aboutServe(t, d, "GET", "/api/about/notices")
	if !bytes.Equal(w.Body.Bytes(), aboutRootNotices(t)) {
		t.Fatal("/api/about/notices differs from THIRD_PARTY_NOTICES.md")
	}
}

func TestAboutRoutesStayBehindAccessGuard(t *testing.T) {
	d := authFixture(t)
	d.lan = true
	for _, path := range []string{"/api/about", "/api/about/notices"} {
		for _, method := range []string{"GET", "HEAD"} {
			r := authRequest(method, path, "")
			r.RemoteAddr, r.Host = "192.168.7.30:50000", "192.168.7.20:43210"
			w := httptest.NewRecorder()
			d.accessGuard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s unauthenticated = %d, want 401", method, path, w.Code)
			}
		}
	}
}

func TestAboutGzipISize(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte("hello notices"))
	_ = zw.Close()
	if got := gzipISize(buf.Bytes()); got != uint32(len("hello notices")) {
		t.Fatalf("ISIZE = %d", got)
	}
	for _, bad := range [][]byte{nil, {}, {0x1f, 0x8b}, make([]byte, 17), bytes.Repeat([]byte{1}, 40)} {
		if got := gzipISize(bad); got != 0 {
			t.Fatalf("malformed %v ISIZE = %d, want 0", bad, got)
		}
	}
	if _, err := readAboutNotices([]byte("not gzip")); err == nil {
		t.Fatal("malformed gzip must error")
	}
}

func TestAboutNoticesNeverInPageOrScriptAssets(t *testing.T) {
	root := aboutRootNotices(t)
	marker, _, _ := strings.Cut(string(root), "\n")
	if !strings.HasPrefix(marker, "# ") {
		t.Fatalf("unexpected notices heading %q", marker)
	}
	a, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range a.files {
		if strings.Contains(string(f.body), marker) {
			t.Fatalf("dashboard asset %s embeds the notices heading", name)
		}
	}
	for _, name := range dashboardSettingsScriptFiles {
		body, err := embeddedDashboardAsset(name)
		if err != nil {
			continue // optional or generated parts are covered by a.files above
		}
		if strings.Contains(string(body), marker) {
			t.Fatalf("settings script %s embeds the notices heading", name)
		}
	}
	// Distinctive license-text sentence from the notices body, if present.
	if i := strings.Index(string(root), "Apache License"); i >= 0 {
		line := string(root[i:])
		line, _, _ = strings.Cut(line, "\n")
		for name, f := range a.files {
			if len(line) > 20 && strings.Contains(string(f.body), line) {
				t.Fatalf("dashboard asset %s embeds notices license text", name)
			}
		}
	}
}
