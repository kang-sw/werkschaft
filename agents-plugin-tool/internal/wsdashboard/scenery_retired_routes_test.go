package wsdashboard

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The retired scenery routes must answer like a name that never existed, so
// each path is compared with such a control of the same route family.
var retiredSceneryRoutes = []struct{ path, control string }{
	{"/api/scenery/place", "/api/scenery/no-such-route"},
	{"/api/scenery/place/0123456789abcdef", "/api/scenery/no-such-route"},
	{"/s/earth-climate-v1.bin", "/s/no-such-name.bin"},
	{"/s/earth-climate-v1.txt", "/s/no-such-name.txt"},
}

func TestSceneryRetiredRoutesAreNotFound(t *testing.T) {
	d := authFixture(t)
	cookie := authCookie(t, d)
	for _, route := range retiredSceneryRoutes {
		methods := []string{http.MethodGet, http.MethodHead}
		if route.path == "/api/scenery/place" || route.path == "/api/scenery/place/0123456789abcdef" {
			methods = append(methods, http.MethodPost)
		}
		for _, method := range methods {
			serve := func(path string) (int, string) {
				r := authRequest(method, path, "")
				r.AddCookie(cookie)
				w := authServe(d, r)
				return w.Code, w.Body.String()
			}
			status, body := serve(route.path)
			wantStatus, wantBody := serve(route.control)
			if status != http.StatusNotFound || status != wantStatus || body != wantBody {
				t.Errorf("%s %s gave %d %q, want the ordinary 404 %d %q", method, route.path, status, body, wantStatus, wantBody)
			}
		}
	}
}

func TestSceneryRetiredRoutesKeepAccessGuard(t *testing.T) {
	for _, viewer := range []struct {
		name, host, remote string
		lan                bool
	}{
		{"local", "127.0.0.1:43210", "127.0.0.1:12345", false},
		{"remote", "192.0.2.1:43210", "192.0.2.2:12345", true},
	} {
		t.Run(viewer.name, func(t *testing.T) {
			d := authFixture(t)
			d.lan = viewer.lan
			for _, route := range retiredSceneryRoutes {
				for _, method := range []string{http.MethodGet, http.MethodHead} {
					r := authRequest(method, route.path, "")
					r.Host, r.RemoteAddr = viewer.host, viewer.remote
					w := authServe(d, r)
					if w.Code != http.StatusUnauthorized || w.Header().Get("Cache-Control") != "no-store" {
						t.Errorf("%s %s gave %d %v, want the access guard denial", method, route.path, w.Code, w.Header())
					}
				}
			}
		})
	}
}

// A place cache that an earlier release left on disk is neither used, removed
// nor changed, and a new daemon directory gets none.
func TestSceneryRetiredRoutesLeavePlaceCache(t *testing.T) {
	if testing.Short() {
		t.Skip("starts disk-backed dashboard daemons with real listeners")
	}
	startAndClose := func(dir string) {
		d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Version: "1.0.0", Harnesses: testHarnessTraits()})
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
	}

	fresh := wstestutil.CanonicalTempDir(t)
	startAndClose(fresh)
	if _, err := os.Lstat(filepath.Join(fresh, "scenery-place")); !os.IsNotExist(err) {
		t.Errorf("a new daemon directory has a place cache (%v)", err)
	}

	used := wstestutil.CanonicalTempDir(t)
	cache := filepath.Join(used, "scenery-place")
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	// The retired cache removed unfinished files when it opened, so a matching
	// unfinished filename is a sentinel for any reuse of it.
	sentinel := filepath.Join(cache, "0123456789abcdef0123456789abcdef.v1.part")
	if err := os.WriteFile(sentinel, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	startAndClose(used)
	entries, err := os.ReadDir(cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "0123456789abcdef0123456789abcdef.v1.part" {
		t.Errorf("the place cache holds %v, want only the sentinel", entries)
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "kept" {
		t.Errorf("the sentinel reads %q (%v)", data, err)
	}
}
