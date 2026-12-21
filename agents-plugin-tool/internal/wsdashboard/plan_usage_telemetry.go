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

// telemetryWindowDuration is the single duration table driving both reset
// admission (slots) and reset-anchored query ranges, so the five_hour and
// seven_day paths cannot diverge.
func telemetryWindowDuration(window string) (int64, bool) {
	switch window {
	case wslive.LimitFiveHour:
		return telemetryFiveHours, true
	case wslive.LimitSevenDay:
		return tokenMatrixWeekMs, true
	default:
		return 0, false
	}
}

// telemetryResetWindow is one admitted reset clock on a slot. Group is the
// AgY model family (gemini/claude_gpt); it is empty for other harnesses.
// Additive wire field (T0): legacy Resets keeps only five_hour clocks.
type telemetryResetWindow struct {
	Window   string `json:"window"`
	Group    string `json:"group,omitempty"`
	ResetsAt int64  `json:"resetsAt"`
}

// Choices travel with the RAM-only history projection. IDs are opaque to
// viewers. The server resolves the slot again before reading the ledger.
type telemetrySlot struct {
	ID         string           `json:"id"`
	Harness    string           `json:"harness"`
	Label      string           `json:"label"`
	Historical bool             `json:"historical,omitempty"`
	Unified    bool             `json:"unified,omitempty"`
	Resets     map[string]int64 `json:"resets,omitempty"`
	// ResetWindows carries both five_hour and seven_day clocks (AgY: per
	// group). Sorted five_hour before seven_day, then gemini before
	// claude_gpt. Additive (T0); Resets above stays five_hour-only.
	ResetWindows []telemetryResetWindow `json:"resetWindows,omitempty"`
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
	// resetEmpty marks a resolved reset=1 anchor in the bounded future-skew
	// exception (startMs == endMs in (now, now+skew]); every other query
	// keeps strict startMs < endMs && endMs <= now.
	resetEmpty bool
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
		case "slot", "startMs", "endMs", "preset", "reset", "group", "scope", "window":
		default:
			return q, false
		}
	}
	id := values.Get("slot")
	reset := values.Has("reset")
	if values.Has("window") {
		if values.Get("reset") != "1" || values.Has("preset") || values.Has("startMs") || values.Has("endMs") {
			return q, false
		}
		if _, ok := telemetryWindowDuration(values.Get("window")); !ok {
			return q, false
		}
	}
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
	if q.startMs <= 0 || q.startMs < now-wsmeta.HarnessUsageRetentionMs {
		return q, false
	}
	if q.resetEmpty {
		return q, q.startMs == q.endMs && q.startMs >= now && q.startMs <= now+tokenMatrixResetSkewTolerance
	}
	return q, q.startMs < q.endMs && q.endMs <= now
}

func (q *telemetryQuery) applyReset(slot *telemetrySlot, values url.Values, now int64) bool {
	window := values.Get("window")
	if window == "" {
		window = wslive.LimitFiveHour
	}
	duration, ok := telemetryWindowDuration(window)
	if !ok {
		return false
	}
	group := ""
	if isAgySlotHarness(slot.Harness) {
		group = values.Get("group")
		if _, ok := agyGroupByKey[group]; !ok {
			return false
		}
		switch values.Get("scope") {
		case "":
			q.group = group
		case "all":
			// Keep the selected group's clock, include both families.
		default:
			return false
		}
	} else if values.Has("group") || values.Has("scope") {
		return false
	}
	at, ok := slot.resetAt(window, group)
	if !ok {
		return false
	}
	anchorStart := at - duration
	if anchorStart < now {
		q.startMs, q.endMs = anchorStart, min(now, at)
		return true
	}
	// Bounded empty exception: exact +duration and +duration+skew anchors
	// (anchorStart in [now, now+skew]) return an empty [anchorStart,
	// anchorStart) interval; parseTelemetryQuery re-checks the bound.
	q.startMs, q.endMs, q.resetEmpty = anchorStart, anchorStart, true
	return true
}

// resetAt resolves (window, group) from ResetWindows, falling back to the
// legacy five_hour Resets map for slots built without the additive field.
func (slot *telemetrySlot) resetAt(window, group string) (int64, bool) {
	for _, rw := range slot.ResetWindows {
		if rw.Window == window && rw.Group == group {
			return rw.ResetsAt, true
		}
	}
	if window != wslive.LimitFiveHour {
		return 0, false
	}
	key := group
	if key == "" {
		key = wslive.LimitFiveHour
	}
	at, ok := slot.Resets[key]
	return at, ok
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
