package wsdashboard

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var serverTimingEntryPattern = regexp.MustCompile(`^([a-z][a-z_]*);dur=([0-9]+\.[0-9]{2})(?:;desc="((?:[^"\\\r\n]|\\["\\])*)")?$`)

type parsedTimingMetric struct {
	name string
	dur  float64
	desc string
}

func parseServerTimingHeader(t *testing.T, raw string) ([]parsedTimingMetric, map[string]parsedTimingMetric) {
	t.Helper()
	if raw == "" {
		t.Fatal("empty Server-Timing header")
	}
	parts := strings.Split(raw, ", ")
	ordered := make([]parsedTimingMetric, 0, len(parts))
	byName := make(map[string]parsedTimingMetric, len(parts))
	for _, part := range parts {
		m := serverTimingEntryPattern.FindStringSubmatch(part)
		if m == nil {
			t.Fatalf("invalid Server-Timing entry %q in %q", part, raw)
		}
		dur, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			t.Fatalf("parse dur %q: %v", m[2], err)
		}
		if _, dup := byName[m[1]]; dup {
			t.Fatalf("duplicate metric %q in %q", m[1], raw)
		}
		pm := parsedTimingMetric{name: m[1], dur: dur, desc: m[3]}
		ordered = append(ordered, pm)
		byName[m[1]] = pm
	}
	return ordered, byName
}

func assertServerTiming(t *testing.T, h http.Header, names string) map[string]parsedTimingMetric {
	t.Helper()
	raw := h.Get("Server-Timing")
	ordered, byName := parseServerTimingHeader(t, raw)
	want := strings.Fields(names)
	if len(ordered) != len(want) {
		t.Fatalf("metric count %d != want %d in %q (want %q)", len(ordered), len(want), raw, names)
	}
	for i, name := range want {
		if ordered[i].name != name {
			t.Fatalf("metric[%d]=%q want %q in %q", i, ordered[i].name, name, raw)
		}
	}
	return byName
}

func timingMetricDuration(t *ServerTiming, name string) time.Duration {
	if t == nil {
		return 0
	}
	for _, m := range t.metrics {
		if m.name == name {
			return m.duration
		}
	}
	return 0
}

// timingMetricClosed reports whether name accumulated at least one span. A
// coarse clock (about 15.6ms per tick on Windows) can measure a closed
// sub-tick span as zero, so closure is asserted by span count, not duration.
func timingMetricClosed(t *ServerTiming, name string) bool {
	if t == nil {
		return false
	}
	for _, m := range t.metrics {
		if m.name == name {
			return m.spans > 0
		}
	}
	return false
}

func timingMetricSum(t *ServerTiming, exclude ...string) time.Duration {
	if t == nil {
		return 0
	}
	skip := make(map[string]bool, len(exclude))
	for _, name := range exclude {
		skip[name] = true
	}
	var sum time.Duration
	for _, m := range t.metrics {
		if !skip[m.name] {
			sum += m.duration
		}
	}
	return sum
}

// burnTimingWork performs deterministic CPU work (no sleeps) so nested spans
// have real work to account for. It does not make durations non-zero on a
// coarse clock; closure assertions use timingMetricClosed.
func burnTimingWork(rounds int) [32]byte {
	var sum [32]byte
	for i := 0; i < rounds; i++ {
		sum = sha256.Sum256(sum[:])
	}
	return sum
}

func TestServerTimingHandlers(t *testing.T) {
	f := frameWindowFixture(t)
	// A cold topics request refreshes; retain the page so the next one hits.
	src := f.d.sessionPageSourceWith("livesession", "en", "", false)
	held := f.d.cache.acquire(src.key)
	defer f.d.cache.release(src.key, held)
	cold := httptest.NewRecorder()
	f.d.handleBoardTopics(cold, httptest.NewRequest("GET", "/s/livesession/board/topics?name=topic-000", nil), "livesession")
	coldMetrics := assertServerTiming(t, cold.Result().Header, boardTopicsServerTimingNames)
	if coldMetrics["render"].desc != "refresh" {
		t.Fatalf("cold topics render desc=%q header=%q", coldMetrics["render"].desc, cold.Header().Get("Server-Timing"))
	}
	for _, encoding := range []string{"", "gzip"} {
		for _, path := range []string{"/fragment", "/fragment?regions=tree", "/board/topics?name=topic-000"} {
			req := httptest.NewRequest("GET", "/s/livesession"+path, nil)
			req.Header.Set("Accept-Encoding", encoding)
			w := httptest.NewRecorder()
			names := boardTopicsServerTimingNames
			if strings.HasPrefix(path, "/fragment") {
				names = fragmentServerTimingNames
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
			metrics := assertServerTiming(t, resp.Header, names)
			if path == "/fragment" {
				if metrics["board"].desc != "miss" || metrics["render"].desc != "fresh" {
					t.Fatalf("fragment descs board=%q render=%q header=%q", metrics["board"].desc, metrics["render"].desc, resp.Header.Get("Server-Timing"))
				}
			}
			if path == "/fragment?regions=tree" && metrics["render"].desc != "hit" {
				t.Fatalf("warm tree render desc=%q header=%q", metrics["render"].desc, resp.Header.Get("Server-Timing"))
			}
			if strings.Contains(path, "topics") && metrics["render"].desc != "hit" {
				t.Fatalf("warm topics render desc=%q header=%q", metrics["render"].desc, resp.Header.Get("Server-Timing"))
			}
			bodyBytes, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.Header.Get("Content-Encoding") == "gzip" {
				z, err := gzip.NewReader(strings.NewReader(string(bodyBytes)))
				if err != nil {
					t.Fatal(err)
				}
				bodyBytes, err = io.ReadAll(z)
				if err != nil {
					t.Fatal(err)
				}
				z.Close()
			}
			if strings.HasPrefix(path, "/fragment") {
				canonicalTree := sharedRender(t, f, "livesession").regions[regionTree]
				var fr fragmentAnswer
				if err := json.Unmarshal(bodyBytes, &fr); err != nil {
					t.Fatalf("%s json: %v", path, err)
				}
				gotTree, ok := fr.Regions[regionTree]
				if !ok || gotTree.H != canonicalTree.Hash {
					t.Fatalf("%s tree hash=%q want %q", path, gotTree.H, canonicalTree.Hash)
				}
				if path == "/fragment" && !strings.Contains(gotTree.HTML, `data-lazy-tree="1"`) {
					t.Fatalf("fragment tree is not lazy stub")
				}
				if path == "/fragment?regions=tree" && gotTree.HTML != string(canonicalTree.HTML) {
					t.Fatalf("tree fragment HTML differs from canonical tree")
				}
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
	// A zero start time must never inject bogus durations into a live collector.
	live := &ServerTiming{}
	live.End("meta", time.Time{}, "")
	if timingMetricDuration(live, "meta") != 0 {
		t.Fatalf("zero start added duration: %s", live)
	}
	wsconfig.CloseWatchers()
	before := wsstate.FileIOCounters()
	for _, desc := range []string{"hit", "miss", "dev-bypass", "quote\" slash\\\r\n"} {
		w := httptest.NewRecorder()
		out, r, finish := beginServerTiming(w, httptest.NewRequest("GET", "/", nil), "board envelope compress total")
		requestTiming(r).Add("board", time.Millisecond, desc)
		serveNoStoreJSON(out, r, 200, []byte(strings.Repeat("payload", 1000)))
		finish()
		assertServerTiming(t, w.Result().Header, "board envelope compress total")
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
	work    func(*ServerTiming)
}

func (s timingCaptureSource) ReadPageLangTiming(reg Registration, lang string, timing *ServerTiming) (PageContent, bool, error) {
	*s.capture = timing
	if s.work != nil {
		s.work(timing)
	}
	started := timing.Start()
	page, ok, err := s.SessionSource.(PageSource).ReadPage(reg)
	timing.End("board", started, "hit")
	return page, ok, err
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
		if !timingMetricClosed(timing, "select") || timingMetricClosed(timing, "compress") {
			t.Fatalf("before response assembly: select closed=%v compress closed=%v: %s",
				timingMetricClosed(timing, "select"), timingMetricClosed(timing, "compress"), timing)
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
	assertServerTiming(t, w.Result().Header, boardTopicsServerTimingNames)
}

type representativeFragmentTimingSample struct {
	encoding      string
	header        string
	totalDur      time.Duration
	renderDur     time.Duration
	leafSumDur    time.Duration
	unaccounted   time.Duration
	headerTotalMs float64
	headerLeafMs  float64
}

func runRepresentativeFragmentTiming(t *testing.T) []representativeFragmentTimingSample {
	t.Helper()
	var captured *ServerTiming
	f := frameWindowFixture(t, func(o *DaemonOptions) {
		o.Sessions = timingCaptureSource{
			SessionSource: o.Sessions,
			capture:       &captured,
			work: func(timing *ServerTiming) {
				s := timing.Start()
				_ = burnTimingWork(200)
				timing.End("contacts", s, "")
				s = timing.Start()
				_ = burnTimingWork(200)
				timing.End("mailbox", s, "")
			},
		}
	})
	// Prime the shared render once so renderFresh exercises stamp + render +
	// window + envelope + compress on a live page with an existing render.
	_ = sharedRender(t, f, "livesession")

	samples := make([]representativeFragmentTimingSample, 0, 2)
	for _, encoding := range []string{"gzip", ""} {
		captured = nil
		req := httptest.NewRequest("GET", "/s/livesession/fragment", nil)
		if encoding != "" {
			req.Header.Set("Accept-Encoding", encoding)
		}
		w := httptest.NewRecorder()
		f.d.handleSessionFragment(w, req, "livesession")
		resp := w.Result()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("encoding=%q status=%d body=%s", encoding, resp.StatusCode, w.Body.String())
		}
		if captured == nil {
			t.Fatalf("encoding=%q did not capture collector", encoding)
		}
		headerMetrics := assertServerTiming(t, resp.Header, fragmentServerTimingNames)

		totalDur := timingMetricDuration(captured, "total")
		renderDur := timingMetricDuration(captured, "render")
		leafSumDur := timingMetricSum(captured, "render", "total")
		if !timingMetricClosed(captured, "total") || !timingMetricClosed(captured, "render") {
			t.Fatalf("encoding=%q unclosed aggregates in %s", encoding, captured.String())
		}
		if leafSumDur > totalDur {
			t.Fatalf("encoding=%q exclusive leaves (%s) exceeded total (%s): overlapping/double-counted span in %s",
				encoding, leafSumDur, totalDur, captured.String())
		}
		if renderDur > totalDur {
			t.Fatalf("encoding=%q render (%s) exceeded total (%s)", encoding, renderDur, totalDur)
		}
		unaccounted := totalDur - leafSumDur
		var headerLeafSum float64
		for name, m := range headerMetrics {
			if name == "render" || name == "total" {
				continue
			}
			headerLeafSum += m.dur
		}
		headerTotal := headerMetrics["total"].dur
		if headerLeafSum > headerTotal+0.5 {
			t.Fatalf("encoding=%q header leaf sum %.2fms > total %.2fms: %s", encoding, headerLeafSum, headerTotal, resp.Header.Get("Server-Timing"))
		}
		t.Logf("encoding=%q total=%s render=%s leaves=%s unaccounted=%s header=%s",
			encoding, totalDur, renderDur, leafSumDur, unaccounted, resp.Header.Get("Server-Timing"))

		// Every active representative leaf must be closed.
		requiredPositive := []string{"meta", "contacts", "mailbox", "board", "conv", "regions", "tree", "split", "theme", "window", "envelope", "body_write"}
		if encoding == "gzip" {
			requiredPositive = append(requiredPositive, "compress")
		}
		for _, name := range requiredPositive {
			if !timingMetricClosed(captured, name) {
				t.Fatalf("encoding=%q expected closed %s in %s", encoding, name, captured.String())
			}
		}

		// Verify canonical lazy tree hash matches the published shared render.
		canonicalTreeHash := sharedRender(t, f, "livesession").regions[regionTree].Hash
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if encoding == "gzip" {
			zr, err := gzip.NewReader(strings.NewReader(string(body)))
			if err != nil {
				t.Fatal(err)
			}
			body, err = io.ReadAll(zr)
			if err != nil {
				t.Fatal(err)
			}
			zr.Close()
		}
		var fr fragmentAnswer
		if err := json.Unmarshal(body, &fr); err != nil {
			t.Fatal(err)
		}
		if fr.Regions[regionTree].H != canonicalTreeHash || !strings.Contains(fr.Regions[regionTree].HTML, `data-lazy-tree="1"`) {
			t.Fatalf("encoding=%q lazy tree hash=%q want %q", encoding, fr.Regions[regionTree].H, canonicalTreeHash)
		}
		samples = append(samples, representativeFragmentTimingSample{
			encoding:      encoding,
			header:        resp.Header.Get("Server-Timing"),
			totalDur:      totalDur,
			renderDur:     renderDur,
			leafSumDur:    leafSumDur,
			unaccounted:   unaccounted,
			headerTotalMs: headerTotal,
			headerLeafMs:  headerLeafSum,
		})
	}
	return samples
}

func TestServerTimingExclusiveLeafAccountingRepresentativeFragment(t *testing.T) {
	_ = runRepresentativeFragmentTiming(t)
}

func TestServerTimingRegionTimersClosedOnSuccessAndError(t *testing.T) {
	st := windowBoardState(t, 4, 1)
	page := windowBoardPage(t, st, "livesession")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	snap := &wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now.UnixMilli(), HeartbeatMs: 60000}
	view := buildSessionView(pageInputs{
		Session:  liveSession("livesession", "/p", now),
		Page:     page,
		Snapshot: snap,
		Now:      now,
	})
	view.Lang = "en"
	view.Theme = "dark"

	// Success with BoardUnits: single lookup returns both region and topics,
	// and accounts for regions, tree, conv, theme without leaving unclosed timers.
	timing := &ServerTiming{}
	regions, board, err := renderSessionRegionsWithBoard(view, nil, timing)
	if err != nil {
		t.Fatal(err)
	}
	if board == nil || board != page.BoardUnits.rendered("dark").topics {
		t.Fatalf("expected board topics from single BoardUnits.rendered lookup")
	}
	for _, name := range []string{"regions", "tree", "conv", "theme"} {
		if !timingMetricClosed(timing, name) {
			t.Fatalf("success with BoardUnits missing %s in %s", name, timing.String())
		}
	}
	legacyRegions, err := renderSessionRegions(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	if legacyRegions[regionTree] != regions[regionTree] || legacyRegions[regionBoard] != regions[regionBoard] {
		t.Fatalf("legacy wrapper diverged from renderSessionRegionsWithBoard")
	}

	// Success without BoardUnits: returns nil boardTopics and still times theme.
	noUnits := view
	noUnits.BoardUnits = nil
	timingNoUnits := &ServerTiming{}
	_, boardNil, err := renderSessionRegionsWithBoard(noUnits, nil, timingNoUnits)
	if err != nil {
		t.Fatal(err)
	}
	if boardNil != nil {
		t.Fatalf("expected nil boardTopics when BoardUnits is nil")
	}
	for _, name := range []string{"regions", "tree", "conv", "theme"} {
		if !timingMetricClosed(timingNoUnits, name) {
			t.Fatalf("success without BoardUnits missing %s in %s", name, timingNoUnits.String())
		}
	}

	// Error paths: every failing template closes its corresponding leaf timer.
	failErr := errors.New("boom")
	errFuncs := template.FuncMap{"fail": func() (string, error) {
		_ = burnTimingWork(50)
		return "", failErr
	}}
	baseDefs := func(bad string) *dashboardAssets {
		var b strings.Builder
		defs := append([]string{"entry"}, sessionRegions(modeLive)...)
		for _, d := range defs {
			name := d
			if d != "entry" {
				name = "r-" + d
			}
			body := "ok"
			if name == bad {
				body = "{{fail}}"
			}
			b.WriteString(`{{define "` + name + `"}}` + body + `{{end}}`)
		}
		tmpl := template.Must(template.New("test").Funcs(errFuncs).Parse(b.String()))
		return &dashboardAssets{tmpl: tmpl, tmpls: map[string]*template.Template{"en": tmpl}}
	}

	errView := view
	errView.BoardUnits = nil
	errView.Conversation.Entries = []ConvEntry{{Key: "k1", RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "hi"}}}
	for _, tc := range []struct {
		badTemplate string
		wantMetric  string
	}{
		{"entry", "conv"},
		{"r-" + regionHead, "regions"},
		{"r-" + regionTree, "tree"},
		{"r-" + regionEntries, "conv"},
		{"r-" + regionBoard, "theme"},
	} {
		errTiming := &ServerTiming{}
		_, _, err := renderSessionRegionsWithAssets(baseDefs(tc.badTemplate), errView, nil, errTiming)
		if err == nil {
			t.Fatalf("%s: expected error", tc.badTemplate)
		}
		if !timingMetricClosed(errTiming, tc.wantMetric) {
			t.Fatalf("%s error left %s timer unclosed: %s", tc.badTemplate, tc.wantMetric, errTiming.String())
		}
	}
}

type noNestedMetaSource struct {
	SessionSource
	metaBeforePage bool
	calls          int
	agentStamp     string
}

func (s *noNestedMetaSource) ReadPageLangTiming(reg Registration, lang string, timing *ServerTiming) (PageContent, bool, error) {
	s.calls++
	s.metaBeforePage = timingMetricClosed(timing, "meta")
	metaStart := timing.Start()
	_ = burnTimingWork(150)
	timing.End("meta", metaStart, "")
	contactsStart := timing.Start()
	_ = burnTimingWork(200)
	timing.End("contacts", contactsStart, "")
	mailboxStart := timing.Start()
	_ = burnTimingWork(200)
	timing.End("mailbox", mailboxStart, "")
	boardStart := timing.Start()
	_ = burnTimingWork(800)
	page, ok, err := s.SessionSource.(PageSource).ReadPage(reg)
	timing.End("board", boardStart, "hit")
	page.BoardAgents = []string{"child1"}
	page.BoardAgentStamp = s.agentStamp
	return page, ok, err
}

func (s *noNestedMetaSource) SetBoardAgentSources(any, func(string) *wslive.Snapshot) {}
func (s *noNestedMetaSource) BoardAgentStamp(string, []string) string                 { return s.agentStamp }

func TestServerTimingNoNestedMetaDoubleCount(t *testing.T) {
	f := frameWindowFixture(t)
	inner := &noNestedMetaSource{SessionSource: f.src, agentStamp: "v1"}
	reader := f.d.pagesIn("en")
	reader.source = inner

	// Error paths in servedWithError must close meta timer cleanly.
	for _, tc := range []struct {
		name  string
		index *Index
		id    string
	}{
		{"nil-index", nil, "livesession"},
		{"invalid-id", reader.index, "bad id"},
		{"unknown-id", reader.index, "nosuchsession"},
	} {
		r := reader
		r.index = tc.index
		r.timing = &ServerTiming{}
		_, _, ok, _ := r.servedWithError(tc.id)
		if ok {
			t.Fatalf("%s: expected !ok", tc.name)
		}
		if !timingMetricClosed(r.timing, "meta") {
			t.Fatalf("%s: meta timer not closed: %s", tc.name, r.timing.String())
		}
	}

	// Cold readSessionWith (prev == nil): meta must close before ReadPageLangTiming
	// and never overlap board/contacts/mailbox/conv.
	coldTiming := &ServerTiming{}
	reader.timing = coldTiming
	wallStart := time.Now()
	_, _, reads, ok, err := reader.readSessionWith("livesession", nil, true, true)
	elapsed := time.Since(wallStart)
	if err != nil || !ok || reads == nil {
		t.Fatalf("cold readSessionWith: ok=%v err=%v", ok, err)
	}
	if !inner.metaBeforePage {
		t.Fatalf("meta was not closed before ReadPageLangTiming entered")
	}
	leafSum := timingMetricSum(coldTiming)
	if leafSum > elapsed {
		t.Fatalf("cold readSessionWith leafSum=%s > elapsed=%s (nested double count): %s", leafSum, elapsed, coldTiming.String())
	}
	if timingMetricDuration(coldTiming, "meta") > elapsed-timingMetricDuration(coldTiming, "board") {
		t.Fatalf("cold meta=%s overlapped board=%s within elapsed=%s",
			timingMetricDuration(coldTiming, "meta"), timingMetricDuration(coldTiming, "board"), elapsed)
	}

	// Live readSessionWith (prev != nil) without board-agent change: meta + conv only, no double-count.
	liveTiming := &ServerTiming{}
	reader.timing = liveTiming
	wallStart = time.Now()
	_, _, _, ok, err = reader.readSessionWith("livesession", reads, false, false)
	elapsed = time.Since(wallStart)
	if err != nil || !ok {
		t.Fatalf("live readSessionWith: ok=%v err=%v", ok, err)
	}
	if !timingMetricClosed(liveTiming, "meta") || !timingMetricClosed(liveTiming, "conv") {
		t.Fatalf("live readSessionWith missing meta/conv: %s", liveTiming.String())
	}
	if timingMetricSum(liveTiming) > elapsed {
		t.Fatalf("live readSessionWith leafSum=%s > elapsed=%s: %s", timingMetricSum(liveTiming), elapsed, liveTiming.String())
	}

	// Live readSessionWith (prev != nil) WITH board-agent change: re-reads page without nesting meta.
	inner.agentStamp = "v2"
	reReadTiming := &ServerTiming{}
	reader.timing = reReadTiming
	wallStart = time.Now()
	_, _, _, ok, err = reader.readSessionWith("livesession", reads, false, false)
	elapsed = time.Since(wallStart)
	if err != nil || !ok || inner.calls != 2 {
		t.Fatalf("reread readSessionWith: ok=%v err=%v calls=%d", ok, err, inner.calls)
	}
	if timingMetricSum(reReadTiming) > elapsed {
		t.Fatalf("reread readSessionWith leafSum=%s > elapsed=%s (nested double count): %s",
			timingMetricSum(reReadTiming), elapsed, reReadTiming.String())
	}
}

func TestRenderSessionRegionsDoesNotMutateSharedViewSlices(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	snap := &wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now.UnixMilli(), HeartbeatMs: 60000}
	view := buildSessionView(pageInputs{
		Session:  liveSession("livesession", "/p", now),
		Snapshot: snap,
		Now:      now,
	})
	view.Lang = "en"
	view.Conversation.Held = []HeldView{{ID: "h1", Parts: []string{"pending"}}}
	view.Conversation.Entries = []ConvEntry{{Key: "e1", RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "hello"}}}
	origHeld := view.Conversation.Held
	origEntries := view.Conversation.Entries

	cache := newEntryCache()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(lang string) {
			defer wg.Done()
			v := view
			v.Lang = lang
			if _, _, err := renderSessionRegionsWithBoard(v, cache, &ServerTiming{}); err != nil {
				t.Errorf("renderSessionRegionsWithBoard(%s): %v", lang, err)
			}
		}([]string{"en", "ko", "en", "ko"}[i])
	}
	wg.Wait()

	if origHeld[0].Lang != "" || origHeld[0].MailboxCtx != (mailboxContext{}) {
		t.Fatalf("shared Held slice mutated: %+v", origHeld[0])
	}
	if origEntries[0].Rendered != "" {
		t.Fatalf("shared Entries slice mutated: rendered=%q", origEntries[0].Rendered)
	}
}

// Both route writers must time every buffered body write, with gzip writes
// attributed to body_write rather than also remaining inside compress.
func TestServerTimingBufferedBodyWrites(t *testing.T) {
	for _, route := range []string{"fragment", "topics"} {
		for _, encoding := range []string{"", "gzip"} {
			t.Run(route+"/"+encoding, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.Header.Set("Accept-Encoding", encoding)
				names := fragmentServerTimingNames
				if route == "topics" {
					names = boardTopicsServerTimingNames
				}
				out, req, finish := beginServerTiming(recorder, req, names)
				timing := requestTiming(req)
				raw := []byte(strings.Repeat("buffered JSON body ", 8192))
				if route == "fragment" {
					serveNoStoreJSON(out, req, http.StatusOK, raw)
				} else {
					serveRevalidatedJSON(out, req, raw)
				}
				if !timingMetricClosed(timing, "body_write") {
					t.Fatalf("missing buffered write span: %s", timing)
				}
				if encoding == "gzip" {
					if !timingMetricClosed(timing, "compress") {
						t.Fatal("gzip work was not measured")
					}
				} else if timingMetricClosed(timing, "compress") || timingMetricDuration(timing, "compress") != 0 {
					t.Fatal("plain response counted gzip work")
				}
				finish()
				assertServerTiming(t, recorder.Header(), names)
				if leaves, total := timingMetricSum(timing, "render", "total"), timingMetricDuration(timing, "total"); leaves > total {
					t.Fatalf("body write overlapped compression: leaves=%s total=%s", leaves, total)
				}
				got := recorder.Body.Bytes()
				if encoding == "gzip" {
					zr, err := gzip.NewReader(strings.NewReader(string(got)))
					if err != nil {
						t.Fatal(err)
					}
					got, err = io.ReadAll(zr)
					_ = zr.Close()
					if err != nil {
						t.Fatal(err)
					}
				}
				if string(got) != string(raw) {
					t.Fatal("body changed while timing buffered writes")
				}
			})
		}
	}
}
