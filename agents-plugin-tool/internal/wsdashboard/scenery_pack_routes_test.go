package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func sceneryTestCatalog(t *testing.T, w *httptest.ResponseRecorder) sceneryPackCatalog {
	t.Helper()
	var cat sceneryPackCatalog
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &cat) != nil {
		t.Fatalf("catalog: %d %s", w.Code, w.Body)
	}
	return cat
}

func sceneryTestJSONError(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	var body map[string]string
	if w.Code != status || json.Unmarshal(w.Body.Bytes(), &body) != nil || body["error"] == "" {
		t.Fatalf("error: %d %s", w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cached error: %v", w.Header())
	}
}

func TestSceneryPackHTTP(t *testing.T) {
	home := t.TempDir()
	files := sceneryTestFiles(t, "sample", "installed")
	files["data.json"] = &fstest.MapFile{Data: []byte(`{"future":true}`), Mode: 0600}
	// Unreferenced allowed data and textures are included in revisions and served.
	dir := filepath.Join(home, "scenery-packs", "sample")
	sceneryTestWrite(t, dir, files)
	for _, name := range []string{"pixel.png", "pixel.webp"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("raster"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d := authFixture(t)
	d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: home}}
	d.sceneryPacks.officialFS = fstest.MapFS{}
	d.lan = true
	cookie := authCookie(t, d)
	request := func(method, target, origin string) *httptest.ResponseRecorder {
		return companionTestRequest(d, cookie, method, target, origin)
	}
	base := sceneryPacksRoute
	if w := companionTestRequest(d, nil, "GET", base, ""); w.Code != 401 {
		t.Fatalf("unguarded scenery catalog: %d", w.Code)
	}
	if w := companionTestRequest(d, nil, "POST", base+"/reload", companionTestOrigin); w.Code != 401 {
		t.Fatalf("unguarded scenery reload: %d", w.Code)
	}
	sceneryTestJSONError(t, request("POST", base+"/reload", "http://evil.test"), 403)
	sceneryTestJSONError(t, request("POST", base+"/reload", ""), 403)
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lan := authRequest("POST", base+"/reload", "")
	lan.Host, lan.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:1234"
	lan.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
	lan.Header.Set("Origin", "http://"+lan.Host)
	sceneryTestJSONError(t, authServe(d, lan), 404)
	if d.sceneryPacks.active.Load() != nil {
		t.Fatal("refused reload touched the store")
	}
	ops := map[string]int{}
	d.sceneryPacks.trace = func(op string) { ops[op]++ }
	initial := sceneryTestCatalog(t, request("GET", base, ""))
	if len(initial.Packs) != 1 {
		t.Fatalf("catalog: %+v", initial)
	}
	rev := initial.Packs[0].Rev
	total := 0
	for _, n := range ops {
		total += n
	}
	if ops["open"] != 7 || ops["stat"] != 7 || ops["read"] == 0 || ops["readdir"] != 2 {
		t.Fatalf("counter missing operations: %v", ops)
	}
	warm := 0
	d.sceneryPacks.trace = func(string) { warm++ }
	for _, tc := range []struct{ file, typ string }{
		{"shader-pack.json", "application/json"},
		{"files/main.glsl", "text/plain; charset=utf-8"},
		{"files/data.json", "application/json"},
		{"files/pixel.png", "image/png"},
		{"files/pixel.webp", "image/webp"},
	} {
		target := base + "/sample/" + tc.file
		for _, query := range []string{"", "?rev=" + rev} {
			w := request("GET", target+query, "")
			cache := "private, no-cache"
			if query != "" {
				cache = "private, max-age=31536000, immutable"
			}
			if w.Code != 200 || w.Header().Get("Content-Type") != tc.typ || w.Header().Get("ETag") != `"`+rev+`"` ||
				w.Header().Get("Cache-Control") != cache || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
				w.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
				t.Fatalf("%s: %d %v %s", target, w.Code, w.Header(), w.Body)
			}
			get := authRequest("GET", target+query, "")
			get.AddCookie(cookie)
			get.Header.Set("If-None-Match", `W/"`+rev+`"`)
			if w = authServe(d, get); w.Code != 304 || w.Body.Len() != 0 {
				t.Fatalf("etag: %d %s", w.Code, w.Body)
			}
			if w = request("HEAD", target+query, ""); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") == "" {
				t.Fatalf("HEAD: %d %v", w.Code, w.Header())
			}
		}
		for _, query := range []string{"?rev=old", "?rev=", "?rev=" + rev + "&rev=" + rev} {
			w := request("GET", target+query, "")
			sceneryTestJSONError(t, w, 409)
			if w.Header().Get("X-Scenery-Pack-Rev") != rev {
				t.Fatal("conflict missing current rev")
			}
		}
		sceneryTestJSONError(t, request("GET", target+"?rev=%zz", ""), 400)
	}
	for _, target := range []string{base + "/missing/shader-pack.json", base + "/sample/files/unknown.glsl", base + "/sample/files/%2e%2e%2fmain.glsl"} {
		sceneryTestJSONError(t, request("GET", target+"?rev=old", ""), 404)
	}
	sceneryTestJSONError(t, request("PUT", base, ""), 405)
	sceneryTestJSONError(t, request("GET", base+"/reload", ""), 405)
	if w := request("HEAD", base, ""); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatalf("catalog HEAD: %d", w.Code)
	}
	for i := 0; i < 10; i++ {
		sceneryTestCatalog(t, request("GET", base, ""))
	}
	if warm != 0 {
		t.Fatalf("warm requests performed %d file operations", warm)
	}
	t.Logf("cold installed scan=%d operations (%v); warm catalog/file/HEAD/ETag/error requests=0", total, ops)
	// Bytes remain pinned in memory until explicit reload, even if disk changes.
	if err := os.WriteFile(filepath.Join(dir, "main.glsl"), []byte("// changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request("GET", base+"/sample/files/main.glsl?rev="+rev, ""); w.Code != 200 || strings.Contains(w.Body.String(), "changed") {
		t.Fatal("disk edit bypassed explicit reload")
	}
	updated := sceneryTestCatalog(t, request("POST", base+"/reload", companionTestOrigin))
	if updated.Rev == initial.Rev || updated.Packs[0].Rev == rev || warm == 0 {
		t.Fatal("reload did not scan and change revision")
	}
	conflict := authRequest("GET", base+"/sample/files/main.glsl?rev="+rev, "")
	conflict.AddCookie(cookie)
	conflict.Header.Set("If-None-Match", `"`+rev+`"`)
	sceneryTestJSONError(t, authServe(d, conflict), 409)
	unchanged := sceneryTestCatalog(t, request("POST", base+"/reload", companionTestOrigin))
	if unchanged.Rev != updated.Rev {
		t.Fatal("unchanged reload changed catalog revision")
	}
}
