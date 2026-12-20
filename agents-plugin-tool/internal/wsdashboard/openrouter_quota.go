package wsdashboard

import (
	"math"
	"regexp"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Weekly OpenRouter quota admission bounds (source-time, never viewer time).
const (
	openRouterQuotaMaxAgeMs     = int64((30 * time.Minute) / time.Millisecond)
	openRouterQuotaWindowMs     = int64((7 * 24 * time.Hour) / time.Millisecond)
	openRouterQuotaHarness      = "openrouter"
	openRouterQuotaKind         = "seven_day"
	openRouterQuotaResetWord    = "weekly"
	openRouterQuotaMarkerSource = "openrouter"
)

// acceptOpenRouterQuotaLocked folds one successful per-fingerprint probe
// into the slot's weekly window and, when eligible, its history. The
// caller holds s.mu and has rechecked credential/generation identity;
// this does no network or viewer work.
//
// Admission uses source AsOf only: fresh (age 0..30m), never future/stale.
// The latest accepted AsOf per slot (persisted samples unioned with any
// ineligible marker) guards ordering: older is ignored, an equal
// conflicting tie is rejected, an equal identical window is a no-op. A
// newer observation first runs retention expiry, then sets its window;
// eligible appends a sample, ineligible records a marker. History samples
// are retained. A nil state or empty fingerprint is ignored.
func (s *planUsageStore) acceptOpenRouterQuotaLocked(fp string, st *openRouterKeyState, snap wscred.OpenRouterUsageSnapshot, nowMs int64) {
	if s == nil || st == nil || fp == "" {
		return
	}
	slotID := openRouterSlotID(fp)
	s.ensureOpenRouterQuotaLoadedLocked()
	if s.openRouterQuotaFailed[slotID] {
		return // this slot's stored rows failed lazy validation; fail safe, neighbors unaffected
	}

	asOf := snap.AsOf
	if asOf <= 0 || nowMs <= 0 {
		return
	}
	if age := nowMs - asOf; age < 0 || age > openRouterQuotaMaxAgeMs {
		return
	}

	latest, haveLatest := s.openRouterQuotaLatest[slotID]
	if st.quota.AsOf != 0 && (!haveLatest || st.quota.AsOf >= latest.AsOf) {
		latest, haveLatest = st.quota, true
	}
	window, eligible := openRouterQuotaWindow(snap, nowMs)
	if haveLatest {
		if asOf < latest.AsOf {
			return
		}
		if asOf == latest.AsOf {
			if window != latest {
				return // conflicting tie: replaces nothing, clears nothing
			}
			// Identical accepted observation: expire aged slots, write nothing.
			s.openRouterQuotaPendingSeqs = append(s.openRouterQuotaPendingSeqs, s.expireOpenRouterQuotaLocked(nowMs)...)
			st.quota = window
			s.setOpenRouterQuotaLatestLocked(slotID, window)
			return
		}
	}

	// Newer accepted observation: expire aged samples/markers first, on
	// both the eligible and the marker-only paths.
	s.openRouterQuotaPendingSeqs = append(s.openRouterQuotaPendingSeqs, s.expireOpenRouterQuotaLocked(nowMs)...)

	if !eligible {
		st.quota = window // empty Kind carrying only AsOf
		s.setOpenRouterQuotaLatestLocked(slotID, window)
		s.flushOpenRouterQuotaPendingLocked()
		s.noteOpenRouterQuotaMarkerLocked(slotID, asOf)
		return
	}
	sample := planUsageSample{
		Harness:  openRouterQuotaHarness,
		Group:    slotID,
		Kind:     openRouterQuotaKind,
		Source:   openRouterUsageSource,
		SlotID:   slotID,
		ResetsAt: window.ResetsAt,
		AsOf:     asOf,
		Percent:  window.Percent,
	}
	_, superseded := s.openRouterQuotaMarkers[slotID]
	// Persist first; on failure the in-memory window/latest still advance
	// for this session, but the marker (memory and durable) is kept.
	s.appendOpenRouterQuotaSampleLocked(sample, superseded)
	st.quota = window
	s.setOpenRouterQuotaLatestLocked(slotID, window)
}

func (s *planUsageStore) setOpenRouterQuotaLatestLocked(slotID string, window planUsageWindow) {
	if s.openRouterQuotaLatest == nil {
		s.openRouterQuotaLatest = map[string]planUsageWindow{}
	}
	s.openRouterQuotaLatest[slotID] = window
}

// openRouterQuotaWindow converts a snapshot into its seven_day window.
// False for every ineligible observation (window is then the empty-Kind
// marker carrying only AsOf): requires limit_reset=="weekly", finite
// positive limit, finite nonnegative usage_weekly, and a strict RFC3339
// reset with AsOf < resetsAt <= AsOf+7d and nowMs < resetsAt. Percent is
// the provider weekly ratio only (spend >= limit clamps to 100).
func openRouterQuotaWindow(snap wscred.OpenRouterUsageSnapshot, nowMs int64) (planUsageWindow, bool) {
	empty := planUsageWindow{AsOf: snap.AsOf}
	key := snap.Key
	if key == nil || key.LimitReset != openRouterQuotaResetWord {
		return empty, false
	}
	if key.Limit == nil || key.UsageWeekly == nil {
		return empty, false
	}
	limit, spend := *key.Limit, *key.UsageWeekly
	if math.IsNaN(limit) || math.IsInf(limit, 0) || math.IsNaN(spend) || math.IsInf(spend, 0) {
		return empty, false
	}
	if limit <= 0 || spend < 0 {
		return empty, false
	}
	resetsAt, ok := parseOpenRouterQuotaResetsAt(key.ResetsAt)
	if !ok {
		return empty, false
	}
	if resetsAt <= snap.AsOf || resetsAt-snap.AsOf > openRouterQuotaWindowMs {
		return empty, false
	}
	if nowMs >= resetsAt {
		return empty, false
	}
	percent := 100.0
	if spend < limit {
		percent = spend / limit * 100
	}
	if !validUsage(percent) {
		return empty, false
	}
	return planUsageWindow{
		Kind:     openRouterQuotaKind,
		Percent:  percent,
		ResetsAt: resetsAt,
		AsOf:     snap.AsOf,
	}, true
}

// Strict RFC3339 shape (4-digit year, optional fraction, Z or +/-HH:MM
// with hour <= 23, minute <= 59), then a full parse for calendar bounds.
var openRouterQuotaResetPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func parseOpenRouterQuotaResetsAt(value string) (int64, bool) {
	if !openRouterQuotaResetPattern.MatchString(value) {
		return 0, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return 0, false
	}
	ms := parsed.UnixMilli()
	if ms <= 0 {
		return 0, false
	}
	return ms, true
}
