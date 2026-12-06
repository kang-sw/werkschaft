package wsdashboard

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func assertServerTiming(t *testing.T, h http.Header, names string) {
	t.Helper()
	raw := h.Get("Server-Timing")
	for _, name := range strings.Fields(names) {
		if !regexp.MustCompile(`(?:^|, )` + name + `;dur=[0-9]+\.[0-9]{2}(?:;desc="(?:[^"\\\r\n]|\\["\\])*")?(?:, |$)`).MatchString(raw) {
			t.Fatalf("missing/invalid %s in %q", name, raw)
		}
	}
}

func TestServerTimingHandlers(t *testing.T) {
	f := frameWindowFixture(t)
	// A cold topics request refreshes; retain the page so the next one hits.
	src := f.d.sessionPageSourceWith("livesession", "en", "", false)
	held := f.d.cache.acquire(src.key)
	defer f.d.cache.release(src.key, held)
	cold := httptest.NewRecorder()
	f.d.handleBoardTopics(cold, httptest.NewRequest("GET", "/s/livesession/board/topics?name=topic-000", nil), "livesession")
	if !strings.Contains(cold.Header().Get("Server-Timing"), `desc="refresh"`) {
		t.Fatal(cold.Header())
	}
	for _, encoding := range []string{"", "gzip"} {
		for _, path := range []string{"/fragment", "/board/topics?name=topic-000"} {
			req := httptest.NewRequest("GET", "/s/livesession"+path, nil)
			req.Header.Set("Accept-Encoding", encoding)
			w := httptest.NewRecorder()
			names := "lock cadence render select compress total"
			if path == "/fragment" {
				names = "lock meta board conv theme window envelope compress total"
				f.d.handleSessionFragment(w, req, "livesession")
			} else {
				f.d.handleBoardTopics(w, req, "livesession")
			}
			resp := w.Result()
			if encoding == "gzip" && resp.Header.Get("Content-Encoding") != "gzip" {
				t.Fatalf("%s did not compress", path)
			}

			if resp.StatusCode != 200 {
				t.Fatalf("%s: %d %s", path, resp.StatusCode, w.Body)
			}
			assertServerTiming(t, resp.Header, names)
			if path == "/fragment" && !regexp.MustCompile(`board;dur=[0-9.]+;desc="miss"`).MatchString(resp.Header.Get("Server-Timing")) {
				t.Fatal(resp.Header)
			}
			if strings.Contains(path, "topics") && !strings.Contains(resp.Header.Get("Server-Timing"), `desc="hit"`) {
				t.Fatal(resp.Header)
			}
			if resp.Header.Get("Content-Encoding") == "gzip" {
				z, err := gzip.NewReader(resp.Body)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = io.ReadAll(z); err != nil {
					t.Fatal(err)
				}
				z.Close()
			}
		}
	}
}

func TestServerTimingCacheRefreshAndCadence(t *testing.T) {
	b := newBroker(&streamStats{})
	c := newPageCache(b, &streamStats{})
	now := time.Now()
	c.now = func() time.Time { return now }
	var waited time.Duration
	c.wait = func(d time.Duration) { waited += d; now = now.Add(d) }
	p := &sharedPage{}
	timing := &ServerTiming{}
	src := pageSource{timing: timing, render: func(*liveRender) pageRender { return pageRender{ok: true} }, stamp: func(refreshInputs) (string, bool) { return "", false }}
	c.get(p, src, false)
	if !strings.Contains(timing.String(), `desc="refresh"`) {
		t.Fatal(timing)
	}
	timing = &ServerTiming{}
	src.timing = timing
	c.get(p, src, false)
	if !strings.Contains(timing.String(), `desc="hit"`) {
		t.Fatal(timing)
	}
	b.wake("session")
	timing = &ServerTiming{}
	src.timing = timing
	c.get(p, src, false)
	if waited != sseMinInterval || !strings.Contains(timing.String(), "cadence;dur=") {
		t.Fatalf("wait=%s metrics=%s", waited, timing)
	}
}

func TestServerTimingNilAndNoFileIO(t *testing.T) {
	var timing *ServerTiming
	if got := testing.AllocsPerRun(100, func() { timing.End("board", timing.Start(), "hit") }); got != 0 {
		t.Fatalf("nil allocations=%g", got)
	}
	before := wsstate.FileIOCounters()
	for _, desc := range []string{"hit", "miss", "dev-bypass", "quote\" slash\\\r\n"} {
		w := httptest.NewRecorder()
		out, r, finish := beginServerTiming(w, httptest.NewRequest("GET", "/", nil), "board compress total")
		requestTiming(r).Add("board", time.Millisecond, desc)
		serveNoStoreJSON(out, r, 200, []byte(strings.Repeat("payload", 1000)))
		finish()
		assertServerTiming(t, w.Result().Header, "board compress total")
		if strings.ContainsAny(w.Header().Get("Server-Timing"), "\r\n") {
			t.Fatal(w.Header())
		}
	}
	after := wsstate.FileIOCounters()
	for site, n := range after {
		if n != before[site] {
			t.Fatalf("extra file IO at %s: %d", site, n-before[site])
		}
	}
}

// Capture the request collector at the page-source boundary, then inspect it
// when response assembly first asks for headers, before gzip starts.
type timingCaptureSource struct {
	SessionSource
	capture **ServerTiming
}

func (s timingCaptureSource) ReadPageLangTiming(reg Registration, lang string, timing *ServerTiming) (PageContent, bool, error) {
	*s.capture = timing
	return s.SessionSource.(PageSource).ReadPage(reg)
}

type timingInspectWriter struct {
	*httptest.ResponseRecorder
	inspect func()
}

func (w timingInspectWriter) Header() http.Header {
	w.inspect()
	return w.ResponseRecorder.Header()
}
func TestServerTimingBoardTopicsSelectEndsBeforeCompression(t *testing.T) {
	var timing *ServerTiming
	f := frameWindowFixture(t, func(o *DaemonOptions) {
		o.Sessions = timingCaptureSource{SessionSource: o.Sessions, capture: &timing}
	})
	inspected := false
	w := timingInspectWriter{ResponseRecorder: httptest.NewRecorder(), inspect: func() {
		if inspected {
			return
		}
		inspected = true
		if timing == nil {
			t.Fatal("page source did not capture collector")
		}
		var selected, compressed time.Duration
		for _, metric := range timing.metrics {
			if metric.name == "select" {
				selected = metric.duration
			}
			if metric.name == "compress" {
				compressed = metric.duration
			}
		}
		if selected <= 0 || compressed != 0 {
			t.Fatalf("before response assembly: select=%s compress=%s", selected, compressed)
		}
	}}
	r := httptest.NewRequest("GET", "/s/livesession/board/topics?name=topic-000", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	f.d.handleBoardTopics(w, r, "livesession")
	if !inspected {
		t.Fatal("response assembly did not inspect headers")
	}
	if w.Result().Header.Get("Content-Encoding") != "gzip" {
		t.Fatal("expected gzip response")
	}
	assertServerTiming(t, w.Result().Header, "select compress total")
}
