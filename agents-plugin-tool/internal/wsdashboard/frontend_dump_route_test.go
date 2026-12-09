package wsdashboard

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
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
	client := testClient()
	client.Timeout = time.Until(wstestutil.Deadline(t, 0))
	resp, err := client.Do(req)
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
	id := s.put("a.zip", []byte("PK\x03\x04xx"))
	if _, _, ok := s.get(id, false); !ok {
		t.Fatal("fresh dump missing")
	}
	now = now.Add(frontendDumpTTL + time.Second)
	if _, _, ok := s.get(id, false); ok {
		t.Fatal("expired dump still served")
	}
	if s.data != nil {
		t.Error("expired bytes were not released")
	}
}

func (s *frontendDumpSlot) held() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data != nil || s.id != "" || s.name != ""
}

func waitReleased(t *testing.T, s *frontendDumpSlot, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for s.held() {
		if time.Now().After(deadline) {
			t.Fatal("slot was not released by its timer")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// An idle daemon must free the dump on its own: after the TTL when nobody
// downloads it, and shortly after a full GET, with no further HTTP call.
func TestFrontendDumpSlotReleasesWithoutRequests(t *testing.T) {
	s := &frontendDumpSlot{ttl: 60 * time.Millisecond, grace: 40 * time.Millisecond}
	s.put("a.zip", []byte("PK\x03\x04xx"))
	if !s.held() {
		t.Fatal("dump not stored")
	}
	waitReleased(t, s, 2*time.Second)

	// A full GET shortens the lifetime to the grace window; HEAD does not.
	s = &frontendDumpSlot{ttl: 10 * time.Second, grace: 40 * time.Millisecond}
	id := s.put("a.zip", []byte("PK\x03\x04xx"))
	if _, _, ok := s.get(id, false); !ok {
		t.Fatal("HEAD-style get failed")
	}
	time.Sleep(120 * time.Millisecond)
	if !s.held() {
		t.Fatal("HEAD must not trigger the post-download release")
	}
	if _, _, ok := s.get(id, true); !ok {
		t.Fatal("full get failed")
	}
	if _, _, ok := s.get(id, false); !ok {
		t.Fatal("retry within the grace window must still work")
	}
	waitReleased(t, s, 2*time.Second)

	// A stale timer never wipes a newer dump.
	s = &frontendDumpSlot{ttl: 80 * time.Millisecond, grace: time.Second}
	s.put("old.zip", []byte("PK\x03\x04a"))
	time.Sleep(50 * time.Millisecond)
	s.ttl = 10 * time.Second
	s.put("new.zip", []byte("PK\x03\x04b"))
	time.Sleep(120 * time.Millisecond)
	if !s.held() {
		t.Fatal("newer dump was released by the older timer")
	}
}

func fdumpPostRaw(t *testing.T, url, contentType string, body io.Reader) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Origin", strings.TrimSuffix(strings.TrimSuffix(url, frontendDumpRoute), "?"))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	// Limit checks transfer up to 48 MiB, including a chunked upload under -race.
	client := testClient()
	client.Timeout = 10 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func TestFrontendDumpRouteRejectsOversizeAndBadInput(t *testing.T) {
	f := startPageFixture(t)
	url := f.base + frontendDumpRoute
	big := append([]byte("PK\x03\x04"), make([]byte, frontendDumpMaxBytes+1-4)...)

	// Known length: refused up front from Content-Length.
	if resp, _ := fdumpPostRaw(t, url, "application/zip", bytes.NewReader(big)); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize with Content-Length = %d, want 413", resp.StatusCode)
	}
	// Unknown length (chunked): refused by the byte limit while reading.
	if resp, _ := fdumpPostRaw(t, url, "application/zip", io.MultiReader(bytes.NewReader(big))); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize chunked = %d, want 413", resp.StatusCode)
	}
	// Exactly the limit is accepted.
	ok := append([]byte("PK\x03\x04"), make([]byte, frontendDumpMaxBytes-4)...)
	if resp, raw := fdumpPostRaw(t, url, "application/zip", bytes.NewReader(ok)); resp.StatusCode != http.StatusOK {
		t.Errorf("limit-sized dump = %d: %s", resp.StatusCode, raw)
	}
	// Wrong content type and wrong magic.
	if resp, _ := fdumpPostRaw(t, url, "text/html", bytes.NewReader([]byte("PK\x03\x04x"))); resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("wrong content type = %d, want 415", resp.StatusCode)
	}
	if resp, _ := fdumpPostRaw(t, url, "", bytes.NewReader([]byte("PK\x03\x04x"))); resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("missing content type = %d, want 415", resp.StatusCode)
	}
	for _, body := range []string{"PKxx", "PK\x05\x06", "<html>"} {
		if resp, _ := fdumpPostRaw(t, url, "application/zip", strings.NewReader(body)); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("magic %q = %d, want 400", body, resp.StatusCode)
		}
	}
}

func TestFrontendDumpRouteSingleUploadAtATime(t *testing.T) {
	f := startPageFixture(t)
	f.d.frontendDump.upload.Lock() // simulate an upload already in flight
	code, _ := fdumpPost(t, f.base+frontendDumpRoute, f.base, "same-origin", []byte("PK\x03\x04x"))
	f.d.frontendDump.upload.Unlock()
	if code != http.StatusTooManyRequests {
		t.Errorf("concurrent upload = %d, want 429", code)
	}
	if code, raw := fdumpPost(t, f.base+frontendDumpRoute, f.base, "same-origin", []byte("PK\x03\x04x")); code != http.StatusOK {
		t.Errorf("upload after release = %d: %s", code, raw)
	}
}

func TestFrontendDumpRouteHeadersAndHTTPExpiry(t *testing.T) {
	f := startPageFixture(t)
	var skew atomic.Int64 // nanoseconds the injected clock is ahead
	base := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	f.d.frontendDump.now = func() time.Time { return base.Add(time.Duration(skew.Load())) }
	name := "werkschaft-frontend-dump-20261129-100000.zip"
	code, raw := fdumpPost(t, f.base+frontendDumpRoute+"?name="+name, f.base, "same-origin", []byte("PK\x03\x04data"))
	m := regexp.MustCompile(`"id":"([0-9a-f]{32})"`).FindStringSubmatch(raw)
	if code != http.StatusOK || m == nil {
		t.Fatalf("POST = %d %s", code, raw)
	}
	url := f.base + frontendDumpRoute + "?id=" + m[1]
	resp, _ := fdumpGet(t, url, "same-origin")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if got := resp.Header.Get("Content-Disposition"); got != `attachment; filename="`+name+`"` {
		t.Errorf("Content-Disposition = %q", got)
	}
	skew.Store(int64(frontendDumpTTL + time.Second))
	if resp, _ := fdumpGet(t, url, "same-origin"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET after TTL = %d, want 404", resp.StatusCode)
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
