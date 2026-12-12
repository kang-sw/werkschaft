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

func TestSwitchCompositionCountsAsks(t *testing.T) {
	tmr := &ServerTiming{}
	board := `<section class="topic" data-open-asks="true"><div class="card policy"></div><div class="ckrow wb-held"></div><div class="arow"></div></section><section class="topic" data-wb-stub="1"></section>`
	regions := regionSet{regionBoard: newRegion(board), regionEntries: newRegion("한글")}
	fragmentCompositionTiming(tmr, regions, pageRender{}, 123)
	h := tmr.String()
	if !strings.Contains(h, "topics=1,stubs=1,asks=3,fallback=false") || !strings.Contains(h, "entries=6") || !strings.Contains(h, `jbytes;dur=0.00;desc="123"`) {
		t.Fatal(h)
	}
}
