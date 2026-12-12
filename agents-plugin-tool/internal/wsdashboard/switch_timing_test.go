package wsdashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSwitchCompositionTiming(t *testing.T) {
	f := frameWindowFixture(t)
	w := httptest.NewRecorder()
	f.d.handleSessionFragment(w, httptest.NewRequest("GET", "/s/livesession/fragment", nil), "livesession")
	if w.Code != 200 {
		t.Fatalf("fragment: %d %s", w.Code, w.Body)
	}
	h := w.Header().Get("Server-Timing")
	for _, name := range []string{"rbytes", "jbytes", "rcount"} {
		if !strings.Contains(h, name+";") {
			t.Errorf("missing %s: %s", name, h)
		}
	}
	if !strings.Contains(h, "board=") || !strings.Contains(h, "stubs=") || len(h) > 4096 {
		t.Fatalf("composition header: %s", h)
	}
}

func TestSwitchAuxTiming(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	for _, tc := range []struct{ path, names string }{
		{"/fs/list", fsListServerTimingNames},
		{"/closed?from=1", closedServerTimingNames},
	} {
		w := serve(f.d, local, http.MethodGet, "/s/livesession"+tc.path, "")
		for _, name := range strings.Fields(tc.names) {
			if !strings.Contains(w.Header().Get("Server-Timing"), name+";") {
				t.Errorf("%s missing %s: %s", tc.path, name, w.Header())
			}
		}
	}
}
