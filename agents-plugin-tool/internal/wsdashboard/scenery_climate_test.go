package wsdashboard

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// The shipped table, with height and land mask, is at most 0.6 MB.
const sceneryClimateTableCap = 600_000

func sceneryClimateGet(t *testing.T, d *Daemon, method, name string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := authRequest(method, "/s/"+name, "")
	r.AddCookie(authCookie(t, d))
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	return authServe(d, r)
}

func TestSceneryClimateAccess(t *testing.T) {
	f := startPageFixture(t)
	for _, name := range []string{sceneryClimateTableName, sceneryClimateNoticeName} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			local := authRequest(method, "/s/"+name, "")
			local.Header.Set("Sec-Fetch-Mode", "cors")
			remote := authRequest(method, "/s/"+name, "")
			remote.RemoteAddr = "192.0.2.10:12345"
			for _, r := range []*http.Request{local, remote} {
				got := authServe(f.d, r)
				if got.Code != http.StatusUnauthorized || got.Header().Get("ETag") != "" {
					t.Fatalf("%s %s from %s without a login: %d %v", method, name, r.RemoteAddr, got.Code, got.Header())
				}
			}
		}
		if got := sceneryClimateGet(t, f.d, http.MethodPost, name); got.Code == http.StatusOK || got.Header().Get("ETag") != "" {
			t.Fatalf("POST %s: %d %v", name, got.Code, got.Header())
		}
		for _, miss := range []string{name + ".br", name + "/", "x/" + name, strings.Replace(name, "v1", "v2", 1)} {
			if got := sceneryClimateGet(t, f.d, http.MethodGet, miss); got.Code != http.StatusNotFound {
				t.Fatalf("GET %s: %d, want 404", miss, got.Code)
			}
		}
	}
}

func TestSceneryClimateResponses(t *testing.T) {
	f := startPageFixture(t)
	for _, file := range []struct{ name, source, contentType, encoding, link string }{
		{sceneryClimateTableName, "earth-climate-v1.bin.br", "application/octet-stream", "br", `</s/earth-climate-v1.txt>; rel="license"`},
		{sceneryClimateNoticeName, "earth-climate-v1.txt", "text/plain; charset=utf-8", "", ""},
	} {
		want, err := os.ReadFile(file.source)
		if err != nil {
			t.Fatal(err)
		}
		var tag string
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			// A browser offering other codings, or asking for a part, still
			// gets the whole stored body.
			got := sceneryClimateGet(t, f.d, method, file.name, "Accept-Encoding", "gzip, deflate, br", "Range", "bytes=0-9")
			h := got.Header()
			if got.Code != http.StatusOK || h.Get("Content-Type") != file.contentType ||
				h.Get("Content-Encoding") != file.encoding || h.Get("Link") != file.link ||
				h.Get("Content-Length") != strconv.Itoa(len(want)) ||
				h.Get("Cache-Control") != "private, no-cache, no-transform" ||
				h.Get("X-Content-Type-Options") != "nosniff" || h.Get("ETag") == "" {
				t.Fatalf("%s %s: %d %v", method, file.name, got.Code, h)
			}
			body := want
			if method == http.MethodHead {
				body = nil
			}
			if !bytes.Equal(got.Body.Bytes(), body) {
				t.Fatalf("%s %s: body of %d bytes, want %d", method, file.name, got.Body.Len(), len(body))
			}
			tag = h.Get("ETag")
		}
		same := sceneryClimateGet(t, f.d, http.MethodGet, file.name, "If-None-Match", tag)
		if same.Code != http.StatusNotModified || same.Body.Len() != 0 || same.Header().Get("ETag") != tag {
			t.Fatalf("revalidate %s: %d %v", file.name, same.Code, same.Header())
		}
		stale := sceneryClimateGet(t, f.d, http.MethodGet, file.name, "If-None-Match", `"an-earlier-build"`)
		if stale.Code != http.StatusOK || !bytes.Equal(stale.Body.Bytes(), want) {
			t.Fatalf("stale %s: %d, %d bytes", file.name, stale.Code, stale.Body.Len())
		}
	}
}

func TestSceneryClimateSizeAndNotice(t *testing.T) {
	if n := len(sceneryClimateTable); n == 0 || n > sceneryClimateTableCap {
		t.Fatalf("table is %d bytes, want 1..%d", n, sceneryClimateTableCap)
	}
	if len(sceneryClimateNotice) == 0 || !utf8.Valid(sceneryClimateNotice) {
		t.Fatal("notice is empty or not UTF-8")
	}
}

func TestSceneryClimateStaysOffPage(t *testing.T) {
	f := startPageFixture(t)
	for _, path := range []string{"", "livesession", "livesession?frame=1"} {
		r := authRequest(http.MethodGet, "/s/"+path, "")
		if path == "" {
			r = authRequest(http.MethodGet, "/", "")
		}
		r.AddCookie(authCookie(t, f.d))
		got := authServe(f.d, r)
		if got.Code != http.StatusOK || got.Body.Len() == 0 {
			t.Fatalf("page %q: %d", path, got.Code)
		}
		if strings.Contains(got.Body.String(), "earth-climate") || got.Header().Get("Link") != "" {
			t.Fatalf("page %q refers to the climate table", path)
		}
	}
	// The page's asset set does not carry the files either.
	err := fs.WalkDir(dashboardFS, ".", func(path string, _ fs.DirEntry, err error) error {
		if strings.Contains(path, "earth-climate") {
			t.Errorf("dashboard assets hold %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
