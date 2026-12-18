package wsdashboard

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
)

const telemetryFiveHours = 5 * wsmeta.HarnessUsageBucketMs

// Choices travel with the RAM-only history projection. IDs are opaque to
// viewers. The server resolves the slot again before reading the ledger.
type telemetrySlot struct {
	ID         string           `json:"id"`
	Harness    string           `json:"harness"`
	Label      string           `json:"label"`
	Historical bool             `json:"historical,omitempty"`
	Unified    bool             `json:"unified,omitempty"`
	Resets     map[string]int64 `json:"resets,omitempty"`
}

// GET /rail/usage/telemetry accepts startMs and endMs, a slot with preset,
// or a slot with reset=1 (AgY also supplies group and optionally scope=all).
// Bounds are half-open epoch milliseconds. A missing harness has zero usage.
type telemetryResponse struct {
	StartMs   int64                               `json:"startMs"`
	EndMs     int64                               `json:"endMs"`
	Pricing   wspricing.Metadata                  `json:"pricing"`
	Harnesses map[string]tokenMatrixRollingWindow `json:"harnesses"`
}

type telemetryQuery struct {
	startMs, endMs int64
	slot, linked   slotKey
	group          string
}

func (s *planUsageStore) parseTelemetryQuery(raw string, now int64) (telemetryQuery, bool) {
	var q telemetryQuery
	values, err := url.ParseQuery(raw)
	if err != nil || strings.HasPrefix(raw, "&") || strings.HasSuffix(raw, "&") || strings.Contains(raw, "&&") {
		return q, false
	}
	for name, v := range values {
		if len(v) != 1 || v[0] == "" {
			return q, false
		}
		switch name {
		case "slot", "startMs", "endMs", "preset", "reset", "group", "scope":
		default:
			return q, false
		}
	}
	id := values.Get("slot")
	reset := values.Has("reset")
	if !reset && (values.Has("group") || values.Has("scope")) {
		return q, false
	}
	switch {
	case values.Has("startMs") || values.Has("endMs"):
		start, startErr := strconv.ParseUint(values.Get("startMs"), 10, 63)
		end, endErr := strconv.ParseUint(values.Get("endMs"), 10, 63)
		if startErr != nil || endErr != nil || reset || values.Has("preset") {
			return q, false
		}
		q.startMs, q.endMs = int64(start), int64(end)
	case id == "":
		return q, false
	case values.Has("preset"):
		if reset {
			return q, false
		}
		for _, window := range tokenMatrixRollingWindows {
			if window.key == values.Get("preset") {
				q.startMs, q.endMs = now-window.hours*wsmeta.HarnessUsageBucketMs, now
				break
			}
		}
		if q.endMs == 0 {
			return q, false
		}
	case values.Get("reset") != "1":
		return q, false
	}

	if id != "" {
		var slot *telemetrySlot
		q.slot, q.linked, slot = s.resolveTelemetrySlot(id, now)
		if slot == nil {
			return q, false
		}
		if reset && !q.applyReset(slot, values, now) {
			return q, false
		}
	}
	return q, q.startMs > 0 && q.startMs >= now-wsmeta.HarnessUsageRetentionMs && q.startMs < q.endMs && q.endMs <= now
}

func (q *telemetryQuery) applyReset(slot *telemetrySlot, values url.Values, now int64) bool {
	key := wslive.LimitFiveHour
	if isAgySlotHarness(slot.Harness) {
		key = values.Get("group")
		if _, ok := agyGroupByKey[key]; !ok {
			return false
		}
		switch values.Get("scope") {
		case "":
			q.group = key
		case "all":
			// Keep the selected group's clock, include both families.
		default:
			return false
		}
	} else if values.Has("group") || values.Has("scope") {
		return false
	}
	at, ok := slot.Resets[key]
	if !ok {
		return false
	}
	q.startMs, q.endMs = at-telemetryFiveHours, min(now, at)
	return true
}

func (q telemetryQuery) project(rows []wsmeta.HarnessTokenUsageBucket, catalog wspricing.Catalog) telemetryResponse {
	aggs := make(map[string]*tokenMatrixModelAgg)
	for _, row := range rows {
		if q.slot.harness != "" {
			key := telemetryKey(row.Harness, row.AccountKey)
			if key != q.slot && key != q.linked {
				continue
			}
		}
		if q.group != "" && agyModelGroupKey(row.Model) != q.group {
			continue
		}
		agg := aggs[row.Harness]
		if agg == nil {
			agg = newTokenMatrixModelAgg(catalog)
			aggs[row.Harness] = agg
		}
		agg.add(row)
	}
	out := telemetryResponse{
		StartMs: q.startMs, EndMs: q.endMs, Pricing: catalog.Metadata(),
		Harnesses: make(map[string]tokenMatrixRollingWindow, len(aggs)),
	}
	for h, agg := range aggs {
		out.Harnesses[h] = tokenMatrixRollingWindow{
			StartMs: q.startMs, EndMs: q.endMs, Totals: agg.totals(), Models: agg.sortedModels(),
		}
	}
	return out
}

func (d *Daemon) handlePlanUsageTelemetry(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s := d.planUsage
	unavailable := func() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "telemetry unavailable"})
	}
	if s == nil {
		unavailable()
		return
	}
	s.mu.Lock()
	available := !s.closed && s.meta != nil
	s.mu.Unlock()
	if !available {
		unavailable()
		return
	}
	q, ok := s.parseTelemetryQuery(r.URL.RawQuery, s.nowTime().UnixMilli())
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid telemetry query"})
		return
	}
	rows, err := s.telemetryRange(r.Context(), q.startMs, q.endMs)
	if err != nil {
		unavailable()
		return
	}
	writeJSON(w, http.StatusOK, q.project(rows, s.pricingCatalog()))
}
