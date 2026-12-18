package wsdashboard

import (
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
)

// GET /rail/usage/heatmap returns all harnesses so the grid can switch
// harness locally while its five cards stay scoped to the same model.
// An omitted model selects all models. A missing harness has zero usage.
type heatmapResponse struct {
	HourlyStart int64                     `json:"hourlyStart"`
	BucketMs    int64                     `json:"bucketMs"`
	HourlyCount int                       `json:"hourlyCount"`
	Pricing     wspricing.Metadata        `json:"pricing"`
	Harnesses   map[string]heatmapHarness `json:"harnesses"`
}

type heatmapHarness struct {
	Hourly  []heatmapHour                       `json:"hourly"`
	Rolling map[string]tokenMatrixRollingWindow `json:"rolling"`
}

// Offset uses the history UTC grid. Only this endpoint carries priced
// hours, leaving the history tuple and its six fields unchanged.
type heatmapHour struct {
	Offset int `json:"offset"`
	tokenMatrixTotals
}

// The ordinary daemon viewer wrapper guards this read-only route.
func (d *Daemon) handlePlanUsageHeatmap(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s := d.planUsage
	if s == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "heatmap unavailable"})
		return
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "heatmap unavailable"})
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	model := ""
	valid := err == nil && !strings.HasPrefix(r.URL.RawQuery, "&") && !strings.HasSuffix(r.URL.RawQuery, "&") && !strings.Contains(r.URL.RawQuery, "&&")
	for key, values := range query {
		if key != "model" || len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			valid = false
			break
		}
		model = values[0]
	}
	if !valid {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid heatmap query"})
		return
	}
	out, available := s.heatmapView(model, s.nowTime().UnixMilli())
	if !available {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "heatmap unavailable"})
	} else {
		writeJSON(w, http.StatusOK, out)
	}
}

// Snapshot only active RAM buckets. Pricing, sorting and projection run after
// releasing the ingestion lock; neither the ledger nor pending rows are read.
func (s *planUsageStore) heatmapView(model string, nowMs int64) (heatmapResponse, bool) {
	end := wsmeta.FloorHarnessBucketStart(nowMs) + wsmeta.HarnessUsageBucketMs
	start := end - tokenMatrixHourlyCount*wsmeta.HarnessUsageBucketMs
	out := heatmapResponse{HourlyStart: start, BucketMs: wsmeta.HarnessUsageBucketMs,
		HourlyCount: tokenMatrixHourlyCount, Harnesses: map[string]heatmapHarness{}}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return out, false
	}
	catalog := s.pricingCatalog()
	rows := make([]wsmeta.HarnessTokenUsageBucket, 0)
	for _, b := range s.tokenBuckets {
		h := activeTokenBucketHarness(b, start)
		if h == "" || b.BucketStart >= end {
			continue
		}
		b.Harness = h
		if b.Model == "" {
			b.Model = "(unknown)"
		}
		if model != "" && model != b.Model {
			continue
		}
		rows = append(rows, b)
	}
	s.mu.Unlock()
	out.Pricing = catalog.Metadata()
	// Stable order also keeps floating-point pricing reproducible across reads.
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Harness != b.Harness {
			return a.Harness < b.Harness
		}
		if a.BucketStart != b.BucketStart {
			return a.BucketStart < b.BucketStart
		}
		if a.Model != b.Model {
			return a.Model < b.Model
		}
		return a.AccountKey < b.AccountKey
	})
	type harnessAgg struct {
		hourly  map[int]*tokenMatrixModelAgg
		rolling [2]*tokenMatrixModelAgg
	}
	aggs := map[string]*harnessAgg{}
	windows := [...]struct {
		key   string
		hours int64
	}{{"3h", 3}, {"7d", 168}}
	for _, b := range rows {
		a := aggs[b.Harness]
		if a == nil {
			a = &harnessAgg{hourly: map[int]*tokenMatrixModelAgg{}, rolling: [2]*tokenMatrixModelAgg{newTokenMatrixModelAgg(catalog), newTokenMatrixModelAgg(catalog)}}
			aggs[b.Harness] = a
		}
		offset := int((b.BucketStart - start) / wsmeta.HarnessUsageBucketMs)
		if a.hourly[offset] == nil {
			a.hourly[offset] = newTokenMatrixModelAgg(catalog)
		}
		a.hourly[offset].add(b)
		for i, window := range windows {
			if b.BucketStart >= end-window.hours*wsmeta.HarnessUsageBucketMs {
				a.rolling[i].add(b)
			}
		}
	}
	for h, a := range aggs {
		hv := heatmapHarness{Hourly: []heatmapHour{}, Rolling: map[string]tokenMatrixRollingWindow{}}
		for offset := 0; offset < tokenMatrixHourlyCount; offset++ {
			if agg := a.hourly[offset]; agg != nil {
				if totals := agg.totals(); totals != (tokenMatrixTotals{}) {
					hv.Hourly = append(hv.Hourly, heatmapHour{Offset: offset, tokenMatrixTotals: totals})
				}
			}
		}
		for i, window := range windows {
			agg := a.rolling[i]
			hv.Rolling[window.key] = tokenMatrixRollingWindow{StartMs: end - window.hours*wsmeta.HarnessUsageBucketMs,
				EndMs: end, Totals: agg.totals(), Models: agg.sortedModels()}
		}
		out.Harnesses[h] = hv
	}
	return out, true
}
