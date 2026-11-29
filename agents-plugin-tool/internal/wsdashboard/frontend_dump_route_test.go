package wsdashboard

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func fdumpPost(t *testing.T, url, origin, fetchSite string, body []byte) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/zip")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if fetchSite != "" {
		req.Header.Set("Sec-Fetch-Site", fetchSite)
	}
	resp, err := testClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func fdumpGet(t *testing.T, url, fetchSite string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fetchSite != "" {
		req.Header.Set("Sec-Fetch-Site", fetchSite)
	}
	resp, err := testClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

func TestFrontendDumpRouteEchoesZipAsAttachment(t *testing.T) {
	f := startPageFixture(t)
	zip := append([]byte("PK\x03\x04"), bytes.Repeat([]byte{7}, 1000)...)
	name := "werkschaft-frontend-dump-20261129-103456.zip"
	code, raw := fdumpPost(t, f.base+frontendDumpRoute+"?name="+name, f.base, "same-origin", zip)
	if code != http.StatusOK {
		t.Fatalf("POST = %d: %s", code, raw)
	}
	m := regexp.MustCompile(`"id":"([0-9a-f]{32})"`).FindStringSubmatch(raw)
	if m == nil || !strings.Contains(raw, `"name":"`+name+`"`) || !strings.Contains(raw, `"bytes":1004`) {
		t.Fatalf("unexpected POST body %s", raw)
	}
	resp, body := fdumpGet(t, f.base+frontendDumpRoute+"?id="+m[1], "same-origin")
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, zip) {
		t.Fatalf("GET = %d, %d bytes", resp.StatusCode, len(body))
	}
	if got := resp.Header.Get("Content-Disposition"); got != `attachment; filename="`+name+`"` {
		t.Errorf("Content-Disposition = %q", got)
	}
	if resp.Header.Get("Content-Type") != "application/zip" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v", resp.Header)
	}
	// A user-started navigation (Sec-Fetch-Site: none) downloads too.
	if resp, _ := fdumpGet(t, f.base+frontendDumpRoute+"?id="+m[1], "none"); resp.StatusCode != http.StatusOK {
		t.Errorf("navigation GET = %d", resp.StatusCode)
	}
	if resp, _ := fdumpGet(t, f.base+frontendDumpRoute+"?id="+m[1], "cross-site"); resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site GET = %d, want 403", resp.StatusCode)
	}
	if resp, _ := fdumpGet(t, f.base+frontendDumpRoute+"?id=deadbeef", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown id = %d, want 404", resp.StatusCode)
	}
	if resp, _ := fdumpGet(t, f.base+frontendDumpRoute, ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("missing id = %d, want 404", resp.StatusCode)
	}

	// Single slot: a second dump replaces the first.
	code, raw2 := fdumpPost(t, f.base+frontendDumpRoute+"?name=evil/../x.zip", f.base, "same-origin", zip)
	if code != http.StatusOK || !regexp.MustCompile(`"name":"werkschaft-frontend-dump-\d{8}-\d{6}\.zip"`).MatchString(raw2) {
		t.Fatalf("invalid name must fall back to a generated one: %d %s", code, raw2)
	}
	if resp, _ := fdumpGet(t, f.base+frontendDumpRoute+"?id="+m[1], ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("replaced dump still served: %d", resp.StatusCode)
	}
}

func TestFrontendDumpRouteGuards(t *testing.T) {
	f := startPageFixture(t)
	zip := []byte("PK\x03\x04data")
	for _, origin := range []string{"", "null", "http://evil.example"} {
		if code, _ := fdumpPost(t, f.base+frontendDumpRoute, origin, "same-origin", zip); code != http.StatusForbidden {
			t.Errorf("Origin %q = %d, want 403", origin, code)
		}
	}
	if code, _ := fdumpPost(t, f.base+frontendDumpRoute, f.base, "cross-site", zip); code != http.StatusForbidden {
		t.Errorf("cross-site POST = %d, want 403", code)
	}
	if code, _ := fdumpPost(t, f.base+frontendDumpRoute, f.base, "same-origin", []byte("not a zip")); code != http.StatusBadRequest {
		t.Errorf("non-zip POST = %d, want 400", code)
	}
	if code, _ := fdumpPost(t, f.base+frontendDumpRoute, f.base, "same-origin", nil); code != http.StatusBadRequest {
		t.Errorf("empty POST = %d, want 400", code)
	}
	req := httptest.NewRequest(http.MethodPut, "http://127.0.0.1"+frontendDumpRoute, nil)
	req.RemoteAddr = "127.0.0.1:4242"
	rec := httptest.NewRecorder()
	f.d.handleFrontendDump(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT = %d, want 405", rec.Code)
	}
	remote := httptest.NewRequest(http.MethodPost, frontendDumpRoute, bytes.NewReader(zip))
	remote.RemoteAddr = "203.0.113.9:54321"
	remote.Header.Set("Origin", f.base)
	rec = httptest.NewRecorder()
	f.d.handleFrontendDump(rec, remote)
	if rec.Code != http.StatusNotFound {
		t.Errorf("non-local caller = %d, want 404", rec.Code)
	}
}

func TestFrontendDumpSlotExpires(t *testing.T) {
	var s frontendDumpSlot
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	id := s.put("a.zip", []byte("PKxx"))
	if _, _, ok := s.get(id); !ok {
		t.Fatal("fresh dump missing")
	}
	now = now.Add(frontendDumpTTL + time.Second)
	if _, _, ok := s.get(id); ok {
		t.Fatal("expired dump still served")
	}
	if s.data != nil {
		t.Error("expired bytes were not released")
	}
}

// The capture script must be the first script of every page head: inline in the
// shell, an immutable external file in session frames (frames carry no inline script).
func TestFrontendCaptureInstalledFirstInEveryHead(t *testing.T) {
	f := startPageFixture(t)
	if code, body := get(t, f.base+"/"); code != http.StatusOK || !strings.Contains(body, "w.WsFrontendLog = {") {
		t.Errorf("index head lacks inline capture (status %d)", code)
	} else if i := strings.Index(body, "<script"); !strings.HasPrefix(body[i:], "<script>/* Frontend capture") {
		t.Errorf("index capture is not the first script: %.80s", body[i:])
	}
	code, body := get(t, f.base+"/s/boardsession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("frame page = %d", code)
	}
	m := regexp.MustCompile(`<script src="(/s/dashboard-[0-9a-f]{24}\.js)"></script>`).FindStringSubmatchIndex(body)
	if m == nil || m[0] != strings.Index(body, "<script") {
		t.Fatalf("frame capture is not the first script of the head: %.300s", body)
	}
	if strings.Contains(body, "w.WsFrontendLog = {") {
		t.Error("frame page inlines the capture script")
	}
	if code, js := get(t, f.base+body[m[2]:m[3]]); code != http.StatusOK || !strings.Contains(js, "w.WsFrontendLog = {") {
		t.Errorf("frame capture file = %d, missing ring (%d bytes)", code, len(js))
	}
}
