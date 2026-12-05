package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricingcache"
)

type pricingHTTPFunc func(*http.Request) (*http.Response, error)

func (f pricingHTTPFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestTokenPricingCoverageAggregationAndLegacyReader(t *testing.T) {
	now := time.Date(2026, 12, 1, 14, 30, 0, 0, time.UTC)
	s := newPlanUsageStoreBase("", "", func(string) string { return "" })
	defer s.close(context.Background())
	insert := func(h, model, account string, hoursAgo int, input, output, read, write int64) {
		s.recordTokenUsage(HarnessTokenUsageDelta{AtMs: now.Add(-time.Duration(hoursAgo) * time.Hour).UnixMilli(), Harness: h, Model: model, AccountKey: account, Input: input, Output: output, CacheRead: read, CacheWrite: write})
	}
	insert("claude", "claude-sonnet-4-6", "a", 0, 1000000, 2000000, 3000000, 4000000)
	insert("claude", "gpt-5.4", "a", 0, 1000000, 0, 0, 1000000)
	insert("claude", "unknown", "a", 0, 2000000, 0, 0, 0)
	insert("claude", "unknown", "b", 1, 1000000, 0, 0, 0)
	insert("codex", "unknown", "a", 0, 1000000, 0, 0, 0)
	insert("claude", "claude-sonnet-4-6", "old", 30*24, 1000000, 0, 0, 0)
	view := s.tokenMatrixView(nil, now.UnixMilli())
	cl := view.Harnesses["claude"]
	for _, key := range []string{"3h", "24h", "7d"} {
		totals := cl.Rolling[key].Totals
		if math.Abs(totals.PricedUSD-51.4) > 1e-9 || totals.PricedTokens != 11000000 || totals.UnpricedTokens != 4000000 || totals.UnmatchedModelRows != 1 {
			t.Fatalf("%s: %+v", key, totals)
		}
		var usd float64
		var priced, unpriced, unmatched int64
		for _, row := range cl.Rolling[key].Models {
			usd += row.PricedUSD
			priced += row.PricedTokens
			unpriced += row.UnpricedTokens
			unmatched += row.UnmatchedModelRows
		}
		if math.Abs(usd-totals.PricedUSD) > 1e-9 || priced != totals.PricedTokens || unpriced != totals.UnpricedTokens || unmatched != totals.UnmatchedModelRows {
			t.Fatal("model totals do not sum")
		}
	}
	// The prior 35-day history immediately receives estimates without re-ingestion.
	if math.Abs(cl.Totals35d.PricedUSD-54.4) > 1e-9 || cl.Totals35d.Input != 6000000 {
		t.Fatalf("history: %+v", cl.Totals35d)
	}
	if view.Harnesses["codex"].Rolling["7d"].Totals.UnmatchedModelRows+cl.Rolling["7d"].Totals.UnmatchedModelRows != 2 {
		t.Fatal("count must be harness/model rows")
	}
	if view.Pricing.Source != "builtin" || view.Pricing.AsOf != "2026-12-01" {
		t.Fatal(view.Pricing)
	}
	for _, bucket := range cl.Buckets3h {
		if bucket.Totals.UnpricedTokens != 4000000 || math.Abs(bucket.Totals.PricedUSD-51.4) > 1e-9 {
			t.Fatal(bucket)
		}
	}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	// Prior JSON reader ignores additive fields and consumes unchanged token columns
	// and the same six-int hourly tuple. No schemaVersion bump is required.
	var legacy struct {
		SchemaVersion int `json:"schemaVersion"`
		Harnesses     map[string]struct {
			Rolling map[string]struct {
				Totals struct{ Input, Output, CacheRead, CacheWrite, Turns int64 }
				Models []struct {
					Model                                       string
					Input, Output, CacheRead, CacheWrite, Turns int64
				}
			}
			Hourly [][6]int64
		}
	}
	if err = json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.SchemaVersion != 1 || legacy.Harnesses["claude"].Rolling["7d"].Totals.Input != 5000000 || len(legacy.Harnesses["claude"].Hourly) != 3 {
		t.Fatalf("legacy reader: %+v", legacy)
	}
}

type observedPricingStore struct {
	*wsmeta.Store
	reads *atomic.Int64
}

func (s observedPricingStore) LoadPricingCatalog(ctx context.Context) (wsmeta.PricingCatalogCache, bool, error) {
	s.reads.Add(1)
	return s.Store.LoadPricingCatalog(ctx)
}

func TestTokenPricingProjectionDuringBlockedRefreshHasZeroIO(t *testing.T) {
	var dbReads, dbWrites, network, fileOps atomic.Int64
	meta, err := wsmeta.Open(t.TempDir(), wsmeta.Options{CheckpointIdle: -1, Observe: func(stage string) {
		if stage == "before-commit" {
			dbWrites.Add(1)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()
	if _, err := meta.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	snap, err := meta.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s, err := newPlanUsageStoreFromMeta(meta.Dir(), t.TempDir(), func(string) string { return "" }, meta, snap)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	s.tokenFlushDebounce = time.Hour
	defer s.close(context.Background())
	entered := make(chan struct{})
	s.startPricing(wspricingcache.Options{Store: observedPricingStore{Store: meta, reads: &dbReads}, HTTP: pricingHTTPFunc(func(r *http.Request) (*http.Response, error) {
		network.Add(1)
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})})
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("refresh not started")
	}
	s.recordTokenUsage(HarnessTokenUsageDelta{AtMs: now.UnixMilli(), Harness: "codex", Model: "gpt-5.4", Input: 1000000})
	s.readFile = func(string) ([]byte, error) { fileOps.Add(1); return nil, errors.New("unexpected read") }
	s.statFile = func(string) (os.FileInfo, error) { fileOps.Add(1); return nil, errors.New("unexpected stat") }
	s.writeFile = func(string, string, []byte) error { fileOps.Add(1); return errors.New("unexpected write") }
	dbReads.Store(0)
	dbWrites.Store(0)
	before := network.Load()
	d := &Daemon{planUsage: s}
	start := time.Now()
	for i := 0; i < 10; i++ {
		rec := httptest.NewRecorder()
		d.handlePlanUsage(rec, httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil))
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body.String())
		}
		var out struct {
			TokenMatrix *tokenMatrixPayload `json:"tokenMatrix"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.TokenMatrix == nil || out.TokenMatrix.Harnesses["codex"].Rolling["7d"].Totals.PricedUSD != 2.5 {
			t.Fatal("missing estimate")
		}
	}
	if fileOps.Load() != 0 || dbReads.Load() != 0 || dbWrites.Load() != 0 || network.Load() != before {
		t.Fatalf("request I/O: file=%d read=%d WAL=%d HTTP=%d", fileOps.Load(), dbReads.Load(), dbWrites.Load(), network.Load()-before)
	}
	t.Logf("10 /rail/usage calls: %s; file seams=0 WAL commits=0 new HTTP requests=0; refresh still blocked", time.Since(start))
	// Existing probe completion semantics must not include the daily refresh loop.
	probesDone := make(chan struct{})
	go func() { s.probes.Wait(); close(probesDone) }()
	select {
	case <-probesDone:
	case <-time.After(time.Second):
		t.Fatal("pricing service joined transient probes")
	}
	s.beginClose()
	select {
	case <-s.pricingDone:
	case <-time.After(time.Second):
		t.Fatal("pricing service did not stop")
	}
}
