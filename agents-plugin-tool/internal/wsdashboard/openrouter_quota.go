package wsdashboard

import (
	"math"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Weekly OpenRouter quota admission bounds (source-time, never viewer time).
const (
	openRouterQuotaMaxAgeMs  = int64((30 * time.Minute) / time.Millisecond)
	openRouterQuotaWindowMs  = int64((7 * 24 * time.Hour) / time.Millisecond)
	openRouterQuotaHarness   = "openrouter"
	openRouterQuotaKind      = "seven_day"
	openRouterQuotaResetWord = "weekly"
)

// acceptOpenRouterQuotaLocked folds one already-revalidated successful
// per-fingerprint probe publication into the key's weekly quota window and,
// for an eligible observation, its dedicated percent history. The caller
// holds s.mu and has already rechecked credential/generation identity
// (probe-completion hookup is a later leaf); this adapter deliberately does
// no network, credential, or viewer work.
//
// Admission (source AsOf only):
//   - AsOf must be positive and fresh: 0 <= nowMs-AsOf <= 30m. Future or
//     staler snapshots are ignored wholesale: they neither replace nor
//     clear a newer window and never advance the high-water mark (no
//     clock poisoning).
//   - The latest accepted AsOf per opaque slot (in-memory latest seeded
//     from persisted samples, unioned with st.quota) guards ordering:
//     older observations are ignored, equal observations are no-ops when
//     the computed window is identical, and conflicting ties are rejected
//     (nothing is replaced or cleared).
//   - A newer eligible observation sets st.quota to the seven_day window
//     and appends one incremental history sample.
//   - A newer ineligible/invalid observation (unlimited, non-weekly,
//     missing/non-finite money, unparseable or out-of-bounds reset)
//     clears the current window to an empty Kind carrying only AsOf, and
//     retains all historical samples.
//
// A nil st or an empty fingerprint (legacy unattributed probe) cannot
// create a quota identity and is ignored.
func (s *planUsageStore) acceptOpenRouterQuotaLocked(fp string, st *openRouterKeyState, snap wscred.OpenRouterUsageSnapshot, nowMs int64) {
	if s == nil || st == nil || fp == "" {
		return
	}
	slotID := openRouterSlotID(fp)
	s.ensureOpenRouterQuotaLoadedLocked()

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
			// Identical observation: no duplicate write. Align a fresh
			// (reactivated) state with the already-accepted window.
			st.quota = window
			s.setOpenRouterQuotaLatestLocked(slotID, window)
			return
		}
	}

	if !eligible {
		st.quota = window // empty Kind carrying only AsOf
		s.setOpenRouterQuotaLatestLocked(slotID, window)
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
	// Persist first; on failure the in-memory window/latest still advance
	// for this session (mirroring appendHistoryLocked), but the sample is
	// not half-recorded in the retained series.
	s.appendOpenRouterQuotaSampleLocked(sample, nowMs)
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
// The second result is false for every ineligible or invalid observation,
// in which case the window is the empty-Kind marker carrying only AsOf.
// Eligibility requires limit_reset=="weekly", a finite positive limit, a
// finite nonnegative usage_weekly (missing pointer omits), and a strict
// RFC3339 reset with AsOf < resetsAt <= AsOf+7d and nowMs < resetsAt.
// Percent is the provider weekly ratio only: spend >= limit clamps to 100
// before any division; never limit_remaining, lifetime, or local sums.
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
	// resetsAt is bounded by the strict 4-digit-year parse, so the
	// positive difference below cannot overflow once resetsAt > AsOf > 0.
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

// parseOpenRouterQuotaResetsAt converts a strict RFC3339 timestamp to
// positive milliseconds. Strictness mirrors wscred's reset-timestamp
// validation exactly (layout, optional fraction, Z or ±HH:MM suffix,
// then a full RFC3339Nano parse); wscred's helpers are unexported.
func parseOpenRouterQuotaResetsAt(value string) (int64, bool) {
	if !strictOpenRouterQuotaRFC3339(value) {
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

func strictOpenRouterQuotaRFC3339(value string) bool {
	if len(value) < len("2006-01-02T15:04:05Z") ||
		value[4] != '-' || value[7] != '-' || value[10] != 'T' ||
		value[13] != ':' || value[16] != ':' {
		return false
	}
	for _, index := range []int{0, 1, 2, 3, 5, 6, 8, 9, 11, 12, 14, 15, 17, 18} {
		if !isOpenRouterQuotaASCIIDigit(value[index]) {
			return false
		}
	}
	suffix := 19
	if value[suffix] == '.' {
		suffix++
		fractionStart := suffix
		for suffix < len(value) && isOpenRouterQuotaASCIIDigit(value[suffix]) {
			suffix++
		}
		if suffix == fractionStart {
			return false
		}
	}
	if suffix >= len(value) {
		return false
	}
	if value[suffix] == 'Z' {
		return suffix == len(value)-1
	}
	if value[suffix] != '+' && value[suffix] != '-' {
		return false
	}
	if len(value)-suffix != len("+00:00") || value[suffix+3] != ':' ||
		!isOpenRouterQuotaASCIIDigit(value[suffix+1]) || !isOpenRouterQuotaASCIIDigit(value[suffix+2]) ||
		!isOpenRouterQuotaASCIIDigit(value[suffix+4]) || !isOpenRouterQuotaASCIIDigit(value[suffix+5]) {
		return false
	}
	hour := int(value[suffix+1]-'0')*10 + int(value[suffix+2]-'0')
	minute := int(value[suffix+4]-'0')*10 + int(value[suffix+5]-'0')
	return hour <= 23 && minute <= 59
}

func isOpenRouterQuotaASCIIDigit(value byte) bool {
	return value >= '0' && value <= '9'
}
