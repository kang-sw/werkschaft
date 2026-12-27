package wsdashboard

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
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
		for _, miss := range []string{name + ".gz", name + "/", "x/" + name, strings.Replace(name, "v1", "v2", 1)} {
			if got := sceneryClimateGet(t, f.d, http.MethodGet, miss); got.Code != http.StatusNotFound {
				t.Fatalf("GET %s: %d, want 404", miss, got.Code)
			}
		}
	}
}

func TestSceneryClimateResponses(t *testing.T) {
	f := startPageFixture(t)
	read := func(path string) []byte {
		t.Helper()
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	packed, notice := read("earth-climate-v1.bin.gz"), read("NOTICE-earth-climate-v1.txt")
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	table, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	const binary, link = "application/octet-stream", `</s/earth-climate-v1.txt>; rel="license"`
	tags := map[string]string{}
	for _, c := range []struct {
		name, accept, contentType, encoding, link, vary string
		want                                            []byte
	}{
		{sceneryClimateTableName, "gzip, deflate, br", binary, "gzip", link, "Accept-Encoding", packed},
		{sceneryClimateTableName, "*", binary, "gzip", link, "Accept-Encoding", packed},
		{sceneryClimateTableName, "", binary, "", link, "Accept-Encoding", table},
		{sceneryClimateTableName, "br, identity", binary, "", link, "Accept-Encoding", table},
		{sceneryClimateTableName, "gzip;q=0, *", binary, "", link, "Accept-Encoding", table},
		{sceneryClimateNoticeName, "gzip", "text/plain; charset=utf-8", "", "", "", notice},
	} {
		what := c.name + " for " + strconv.Quote(c.accept)
		var tag string
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			// Asking for a part still gets the whole body.
			got := sceneryClimateGet(t, f.d, method, c.name, "Accept-Encoding", c.accept, "Range", "bytes=0-9")
			h := got.Header()
			if got.Code != http.StatusOK || h.Get("Content-Type") != c.contentType ||
				h.Get("Content-Encoding") != c.encoding || h.Get("Link") != c.link || h.Get("Vary") != c.vary ||
				h.Get("Content-Length") != strconv.Itoa(len(c.want)) ||
				h.Get("Cache-Control") != "private, no-cache, no-transform" ||
				h.Get("X-Content-Type-Options") != "nosniff" || h.Get("ETag") == "" {
				t.Fatalf("%s %s: %d %v", method, what, got.Code, h)
			}
			body := c.want
			if method == http.MethodHead {
				body = nil
			}
			if !bytes.Equal(got.Body.Bytes(), body) {
				t.Fatalf("%s %s: body of %d bytes, want %d", method, what, got.Body.Len(), len(body))
			}
			if tag != "" && h.Get("ETag") != tag {
				t.Fatalf("%s %s: ETag %s, GET had %s", method, what, h.Get("ETag"), tag)
			}
			tag = h.Get("ETag")
		}
		if last := tags[c.name+c.encoding]; last != "" && last != tag {
			t.Fatalf("%s: ETag %s, the same form had %s", what, tag, last)
		}
		tags[c.name+c.encoding] = tag
		same := sceneryClimateGet(t, f.d, http.MethodGet, c.name, "Accept-Encoding", c.accept, "If-None-Match", tag)
		if same.Code != http.StatusNotModified || same.Body.Len() != 0 || same.Header().Get("ETag") != tag || same.Header().Get("Vary") != c.vary {
			t.Fatalf("revalidate %s: %d %v", what, same.Code, same.Header())
		}
		stale := sceneryClimateGet(t, f.d, http.MethodGet, c.name, "Accept-Encoding", c.accept, "If-None-Match", `"an-earlier-build"`)
		if stale.Code != http.StatusOK || !bytes.Equal(stale.Body.Bytes(), c.want) {
			t.Fatalf("stale %s: %d, %d bytes", what, stale.Code, stale.Body.Len())
		}
	}
	zipped, plain := tags[sceneryClimateTableName+"gzip"], tags[sceneryClimateTableName]
	if zipped == plain {
		t.Fatalf("both forms have the ETag %s", plain)
	}
	if got := sceneryClimateGet(t, f.d, http.MethodGet, sceneryClimateTableName, "If-None-Match", zipped); got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), table) {
		t.Fatalf("identity with the ETag of gzip: %d, %d bytes", got.Code, got.Body.Len())
	}
}

func TestSceneryClimateKeepsRequest(t *testing.T) {
	r := authRequest(http.MethodGet, "/s/"+sceneryClimateTableName, "")
	r.Header.Set("Range", "bytes=0-9")
	before := r.Header.Clone()
	serveSceneryClimateTable(httptest.NewRecorder(), r)
	if !maps.EqualFunc(r.Header, before, slices.Equal[[]string]) {
		t.Fatalf("request headers are %v, were %v", r.Header, before)
	}
}

func TestSceneryClimateExpandRejectsBadStreams(t *testing.T) {
	var large bytes.Buffer
	zw := gzip.NewWriter(&large)
	if _, err := zw.Write(make([]byte, sceneryClimateExpandedMax+1)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Clone(sceneryClimateTable)
	damaged[len(damaged)-8] ^= 1 // the checksum
	for name, packed := range map[string][]byte{
		"empty": nil, "not gzip": []byte("climate"), "cut": sceneryClimateTable[:len(sceneryClimateTable)/2],
		"damaged": damaged, "too large": large.Bytes(),
	} {
		if body, err := expandSceneryClimate(packed); err == nil || body != nil {
			t.Errorf("%s: %d bytes, error %v", name, len(body), err)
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
