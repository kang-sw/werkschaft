package wsdashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestLiveSourceChipInactiveBytes(t *testing.T) {
	const page = "<!doctype html><body>exact original bytes</body>\n"
	r := httptest.NewRequest(http.MethodGet, "http://localhost/", nil)
	if got := withLiveSourceChip(r, wsdevassets.Embedded(), page); got != page {
		t.Fatalf("inactive bytes changed: %q", got)
	}
	w := httptest.NewRecorder()
	writeHTML(w, withLiveSourceChip(r, wsdevassets.Embedded(), page))
	if w.Body.String() != page {
		t.Fatal("inactive writer changed bytes")
	}
}

func TestLiveSourceChipPages(t *testing.T) {
	f := startPageFixture(t, func(o *DaemonOptions) { o.LAN = true })
	local := viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}
	lan := viewer{peer: "192.168.7.30:55000", host: "dev.example:29417", cookie: readLANToken(t, f.dir)}
	devSource(t)
	t.Cleanup(func() { wsdevassets.Revert() })
	for _, path := range []string{"/", "/s/livesession"} {
		for _, tc := range []struct {
			name   string
			v      viewer
			suffix string
			want   bool
		}{
			{"local", local, "", true}, {"frame", local, "?frame=1", false}, {"LAN", lan, "", false},
		} {
			w := serve(f.d, tc.v, http.MethodGet, path+tc.suffix, "")
			if w.Code != 200 {
				t.Fatalf("%s %s: %d %s", tc.name, path, w.Code, w.Body.String())
			}
			if got := strings.Contains(w.Body.String(), "data-live-source-chip"); got != tc.want {
				t.Errorf("%s %s chip=%v", tc.name, path, got)
			}
		}
	}
	wsdevassets.Revert()
	for _, path := range []string{"/", "/s/livesession"} {
		if w := serve(f.d, local, http.MethodGet, path, ""); strings.Contains(w.Body.String(), "data-live-source-chip") {
			t.Errorf("inactive %s has chip", path)
		}
	}
}
