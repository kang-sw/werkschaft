package wsdashboard

import (
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"testing"
	"time"
)

const heatmapTestPath = "/rail/usage/heatmap"

func heatmapFixture() (*planUsageStore, int64) {
	now := time.Date(2026, 12, 15, 17, 23, 45, 0, time.FixedZone("fixture", 9*3600))
	return &planUsageStore{now: func() time.Time { return now }, tokenBuckets: map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}}, now.UnixMilli()
}

func heatmapInsert(s *planUsageStore, now, ago int64, h, model, account string, in, out, read, write, turns int64) {
	b := wsmeta.HarnessTokenUsageBucket{BucketStart: wsmeta.FloorHarnessBucketStart(now) - ago*wsmeta.HarnessUsageBucketMs, Harness: h, Model: model, AccountKey: account, InputTokens: in, OutputTokens: out, CacheReadTokens: read, CacheWriteTokens: write, Turns: turns}
	s.tokenBuckets[b.Key()] = b
}

func heatmapGet(t *testing.T, d *Daemon, q string, status int) heatmapResponse {
	t.Helper()
	r := httptest.NewRequest("GET", heatmapTestPath, nil)
	r.URL.RawQuery = q
	w := httptest.NewRecorder()
	d.handlePlanUsageHeatmap(w, r)
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("query %q: %d %v %s", q, w.Code, w.Header(), w.Body)
	}
	var got heatmapResponse
	if status == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
	}
	return got
}

func TestHeatmapHandlerValidationAndAvailability(t *testing.T) {
	s, now := heatmapFixture()
	d := &Daemon{planUsage: s}
	rawModel := "raw + /?&=模型"
	heatmapInsert(s, now, 0, "claude", rawModel, "private-account", 1, 2, 3, 4, 1)
	heatmapInsert(s, now, 0, "codex", "", "", 2, 0, 0, 0, 1)
	heatmapInsert(s, now, 840, "claude", "expired", "", 9, 0, 0, 0, 1)
	for _, q := range []string{"model", "model=", "model=+", "model=%09%0A", "model=a&model=a", "model=%zz", "model=%", "model=x;y", "harness=claude", "metric=usd", "refresh=1", "unknown=x", "=x", "model=x&harness=claude", "&model=x", "model=x&", "model=x&&model=y", "&", "&&"} {
		t.Run(q, func(t *testing.T) { heatmapGet(t, d, q, 400) })
	}
	for _, model := range []string{rawModel, "(unknown)"} {
		got := heatmapGet(t, d, url.Values{"model": {model}}.Encode(), 200)
		if len(got.Harnesses) != 1 {
			t.Fatalf("encoded %q: %+v", model, got)
		}
	}
	for _, model := range []string{"absent", "expired", "RAW + /?&=模型", " " + rawModel} {
		got := heatmapGet(t, d, url.Values{"model": {model}}.Encode(), 200)
		if len(got.Harnesses) != 0 {
			t.Fatalf("exact model %q: %+v", model, got)
		}
	}
	heatmapGet(t, d, "", 200)
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"} {
		w := httptest.NewRecorder()
		d.handlePlanUsageHeatmap(w, httptest.NewRequest(method, heatmapTestPath, nil))
		if w.Code != 405 || w.Header().Get("Allow") != "GET" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %v", method, w.Code, w.Header())
		}
	}
	heatmapGet(t, &Daemon{}, "", 503)
	s.closed = true
	heatmapGet(t, d, "", 503)
	if _, ok := s.heatmapView("", now); ok {
		t.Fatal("closed view available")
	}
}

func TestHeatmapViewerGuard(t *testing.T) {
	d := authFixture(t)
	s, _ := heatmapFixture()
	d.planUsage = s
	r := authRequest("GET", heatmapTestPath, "")
	if w := authServe(d, r); w.Code != 401 {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
	r = authRequest("GET", heatmapTestPath, "")
	r.AddCookie(authCookie(t, d))
	if w := authServe(d, r); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("viewer: %d %v %s", w.Code, w.Header(), w.Body)
	}
}

func TestHeatmapSparseBoundsRollingAndHistory(t *testing.T) {
	s, now := heatmapFixture()
	for _, ago := range []int64{839, 840, 168, 167, 3, 2, 0, -1} {
		heatmapInsert(s, now, ago, "claude", "claude-sonnet-4-6", "a", 1, 2, 3, 4, 1)
	}
	heatmapInsert(s, now, 800, "claude", "turns-only", "", 0, 0, 0, 0, 1)
	heatmapInsert(s, now, 1, "claude", "zero", "", 0, 0, 0, 0, 0)
	got, ok := s.heatmapView("", now)
	if !ok {
		t.Fatal("RAM unavailable")
	}
	history := s.tokenMatrixView(nil, now)
	if got.HourlyStart != history.HourlyStart || got.HourlyCount != 840 || got.BucketMs != wsmeta.HarnessUsageBucketMs || got.HourlyStart%got.BucketMs != 0 {
		t.Fatalf("UTC grid: %+v", got)
	}
	rows := got.Harnesses["claude"].Hourly
	offsets := []int{0, 39, 671, 672, 836, 837, 839}
	if len(rows) != len(offsets) {
		t.Fatalf("sparse: %+v", rows)
	}
	for i, row := range rows {
		if row.Offset != offsets[i] {
			t.Fatalf("sorted: %+v", rows)
		}
		legacy := history.Harnesses["claude"].Hourly[i]
		if legacy != (tokenMatrixHourlyRow{int64(row.Offset), row.Input, row.Output, row.CacheRead, row.CacheWrite, row.Turns}) {
			t.Fatalf("history %v vs %+v", legacy, row)
		}
	}
	for key, hours := range map[string]int64{"3h": 3, "7d": 168} {
		window := got.Harnesses["claude"].Rolling[key]
		if !reflect.DeepEqual(window, history.Harnesses["claude"].Rolling[key]) || window.StartMs != got.HourlyStart+(840-hours)*got.BucketMs || window.EndMs != got.HourlyStart+840*got.BucketMs {
			t.Fatalf("%s: %+v", key, window)
		}
		want := int64(2)
		if key == "7d" {
			want = 4
		}
		if window.Totals.Input != want {
			t.Fatalf("%s input %d", key, window.Totals.Input)
		}
	}
	if len(got.Harnesses["codex"].Hourly) != 0 {
		t.Fatal("missing harness not zero")
	}
	choices := history.Harnesses["claude"].Rolling["35d"].Models
	if len(choices) != 2 {
		t.Fatalf("35d choices: %+v", choices)
	}
	raw, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Harnesses map[string]struct{ Hourly [][]int64 }
	}
	if err = json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	for _, row := range wire.Harnesses["claude"].Hourly {
		if len(row) != 6 {
			t.Fatalf("history row changed: %v", row)
		}
	}
}

func TestHeatmapPricingModelsAliasesAndWire(t *testing.T) {
	s, now := heatmapFixture()
	heatmapInsert(s, now, 0, "claude", "claude-sonnet-4-6", "a", 1000000, 2000000, 3000000, 4000000, 1)
	heatmapInsert(s, now, 0, "claude", "gpt-5.4", "a", 1000000, 0, 0, 1000000, 2)
	for _, acct := range []string{"a", "b"} {
		heatmapInsert(s, now, 0, "claude", "unmatched", acct, 1000000, 0, 0, 0, 1)
	}
	heatmapInsert(s, now, 1, "claude", "unmatched", "a", 1000000, 0, 0, 0, 1)
	heatmapInsert(s, now, 0, "claude", "", "a", 100, 0, 0, 0, 1)
	for _, h := range []string{"codex", "agy", "werk", "pi-rpc"} {
		heatmapInsert(s, now, 0, h, "claude-sonnet-4-6", "a", 1000000, 0, 0, 0, 1)
	}
	heatmapInsert(s, now, 0, " PI ", "claude-sonnet-4-6", "b", 1000000, 0, 0, 0, 1)
	heatmapInsert(s, now, 0, codexOpenAIUnifiedHarness, "claude-sonnet-4-6", "b", 1000000, 0, 0, 0, 1)
	got, ok := s.heatmapView("", now)
	if !ok {
		t.Fatal("unavailable")
	}
	cl := got.Harnesses["claude"]
	current := cl.Hourly[len(cl.Hourly)-1]
	if math.Abs(current.PricedUSD-51.4) > 1e-9 || current.PricedTokens != 11000000 || current.UnpricedTokens != 3000100 || current.UnmatchedModelRows != 2 {
		t.Fatalf("all model hour: %+v", current)
	}
	for _, key := range []string{"3h", "7d"} {
		tot := cl.Rolling[key].Totals
		if tot.UnmatchedModelRows != 2 || tot.UnpricedTokens != 4000100 {
			t.Fatalf("dedup %s: %+v", key, tot)
		}
	}
	selected, _ := s.heatmapView("claude-sonnet-4-6", now)
	if len(selected.Harnesses) != 5 {
		t.Fatalf("five model cards: %+v", selected.Harnesses)
	}
	for h, hv := range selected.Harnesses {
		usd := 3.0
		input := int64(1000000)
		if h == "claude" {
			usd = 48.9
		} else if h == "codex" || h == "pi-rpc" {
			usd = 6
			input = 2000000
		}
		row := hv.Hourly[0]
		if math.Abs(row.PricedUSD-usd) > 1e-9 || row.Input != input || row.UnpricedTokens != 0 {
			t.Fatalf("%s selected: %+v", h, row)
		}
		for _, key := range []string{"3h", "7d"} {
			if len(hv.Rolling[key].Models) != 1 || hv.Rolling[key].Models[0].Model != "claude-sonnet-4-6" {
				t.Fatalf("%s %s models: %+v", h, key, hv.Rolling[key])
			}
		}
	}
	partial, _ := s.heatmapView("gpt-5.4", now)
	partialHour := partial.Harnesses["claude"].Hourly[0]
	if math.Abs(partialHour.PricedUSD-2.5) > 1e-9 || partialHour.PricedTokens != 1000000 || partialHour.UnpricedTokens != 1000000 || partialHour.UnmatchedModelRows != 0 {
		t.Fatalf("selected partial coverage: %+v", partialHour)
	}
	unknown, _ := s.heatmapView("(unknown)", now)
	if unknown.Harnesses["claude"].Hourly[0].UnpricedTokens != 100 {
		t.Fatal("unknown normalization")
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err = json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"hourlyStart", "bucketMs", "hourlyCount", "pricing", "harnesses"} {
		if wire[key] == nil {
			t.Fatalf("missing %s", key)
		}
	}
	var harnesses map[string]struct{ Hourly []map[string]json.RawMessage }
	if err = json.Unmarshal(wire["harnesses"], &harnesses); err != nil {
		t.Fatal(err)
	}
	for _, hv := range harnesses {
		for _, row := range hv.Hourly {
			if len(row) != 11 {
				t.Fatalf("hour must contain only offset and ten totals: %v", row)
			}
			for _, key := range []string{"offset", "input", "output", "cacheRead", "cacheWrite", "turns", "costSources", "pricedUSD", "pricedTokens", "unpricedTokens", "unmatchedModelRows"} {
				if row[key] == nil {
					t.Fatalf("missing hour %s", key)
				}
			}
			var sources map[string]struct {
				USD    float64 `json:"usd"`
				Tokens int64   `json:"tokens"`
			}
			if err = json.Unmarshal(row["costSources"], &sources); err != nil {
				t.Fatalf("cost sources: %v", err)
			}
			for _, key := range []string{"provider_actual", "pi_estimate", "pricing_catalog_estimate"} {
				if _, ok := sources[key]; !ok {
					t.Fatalf("missing hour cost source %s: %v", key, sources)
				}
			}
			var pricedUSD float64
			var pricedTokens int64
			if err = json.Unmarshal(row["pricedUSD"], &pricedUSD); err != nil {
				t.Fatalf("priced USD: %v", err)
			}
			if err = json.Unmarshal(row["pricedTokens"], &pricedTokens); err != nil {
				t.Fatalf("priced tokens: %v", err)
			}
			catalog := sources["pricing_catalog_estimate"]
			if math.Abs(catalog.USD-pricedUSD) > 1e-9 || catalog.Tokens != pricedTokens {
				t.Fatalf("catalog-only share = %+v, priced = %g/%d", catalog, pricedUSD, pricedTokens)
			}
			for _, key := range []string{"provider_actual", "pi_estimate"} {
				if sources[key].USD != 0 || sources[key].Tokens != 0 {
					t.Fatalf("unexpected reported share %s: %+v", key, sources[key])
				}
			}
		}
	}
}

func TestHeatmapRAMOnlyNoRefreshOrPending(t *testing.T) {
	s, now := heatmapFixture()
	heatmapInsert(s, now, 0, "claude", "model", "", 7, 0, 0, 0, 1)
	s.tokenPending = map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{{Harness: "claude", Model: "pending"}: {Harness: "claude", Model: "pending", BucketStart: wsmeta.FloorHarnessBucketStart(now), InputTokens: 999}}
	calls := 0
	s.statFile = func(string) (os.FileInfo, error) { calls++; return nil, errors.New("unexpected stat") }
	s.readFile = func(string) ([]byte, error) { calls++; return nil, errors.New("unexpected read") }
	s.writeFile = func(string, string, []byte) error { calls++; return errors.New("unexpected write") }
	s.resolveAgy = func() (string, []string, error) { calls++; return "", nil, errors.New("unexpected quota probe") }
	s.client = &http.Client{Transport: usageRoundTrip(func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("unexpected HTTP") })}
	d := &Daemon{planUsage: s}
	for i := 0; i < 3; i++ {
		got := heatmapGet(t, d, "", 200)
		if got.Harnesses["claude"].Hourly[0].Input != 7 {
			t.Fatalf("pending counted: %+v", got)
		}
	}
	heatmapGet(t, d, "refresh=1", 400)
	if calls != 0 || s.probing || s.agyProbing || !s.lastQuery.IsZero() || s.tokenFlushTimer != nil || len(s.tokenPending) != 1 || s.meta != nil {
		t.Fatalf("read mutated/probed store: calls=%d", calls)
	}
}

// Independent dimension cases catch pricing one token column with another's rate.
func TestHeatmapPricingDimensions(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		input, output, read, write int64
		usd                        float64
	}{
		{"input", 1000000, 0, 0, 0, 3},
		{"output", 0, 1000000, 0, 0, 15},
		{"cache-read", 0, 0, 1000000, 0, 0.3},
		{"cache-write", 0, 0, 0, 1000000, 3.75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, now := heatmapFixture()
			heatmapInsert(s, now, 0, "claude", "claude-sonnet-4-6", "", tc.input, tc.output, tc.read, tc.write, 1)
			for _, model := range []string{"", "claude-sonnet-4-6"} {
				got, ok := s.heatmapView(model, now)
				if !ok {
					t.Fatal("unavailable")
				}
				hour := got.Harnesses["claude"].Hourly[0]
				if math.Abs(hour.PricedUSD-tc.usd) > 1e-9 || hour.PricedTokens != 1000000 || hour.UnpricedTokens != 0 ||
					hour.Input != tc.input || hour.Output != tc.output || hour.CacheRead != tc.read || hour.CacheWrite != tc.write {
					t.Fatalf("model %q dimension %s: %+v", model, tc.name, hour)
				}
			}
		})
	}
}
