package wsdashboard

import (
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Read credential files and call external stores before taking the usage lock.
type planUsageCredentials struct {
	plan                     string
	codex                    bool
	codexMatch               string
	werkID                   wscred.OpenAIUsageIdentity
	orConfigured, orRejected bool
	orMasked                 string
	orGen                    uint64
}

func (s *planUsageStore) entryCredentials() planUsageCredentials {
	var c planUsageCredentials
	m := s.projectedDetection()
	c.plan, c.codex, c.codexMatch = m.plan, m.codex, m.codexMatchToken
	c.werkID, _ = s.openAIUsageIdentity()
	if s != nil && s.credentials != nil {
		if orStore, ok := s.credentials.(openRouterMetaStore); ok {
			c.orConfigured, c.orMasked, c.orRejected, c.orGen = orStore.OpenRouterUsageMeta()
		}
	}
	return c
}

func (s *planUsageStore) entries() []planUsageEntry {
	creds := s.entryCredentials()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entriesLocked(creds, s.nowTime().UnixMilli())
}

func clonePlanUsageEntry(e planUsageEntry) planUsageEntry {
	if len(e.Windows) > 0 {
		e.Windows = append([]planUsageWindow(nil), e.Windows...)
	}
	return e
}

func clonePlanUsageEntries(src []planUsageEntry) []planUsageEntry {
	if len(src) == 0 {
		return nil
	}
	out := make([]planUsageEntry, len(src))
	for i, e := range src {
		out[i] = clonePlanUsageEntry(e)
	}
	return out
}

func currentUsage(e planUsageEntry, now int64) planUsageEntry {
	return currentUsageCutoff(e, now, now)
}

// currentUsageCutoff keeps windows resetting after cutoff instead of now.
// Live quota views use cutoff == now so an already-reset window disappears;
// telemetry slot choices use cutoff == now-skew so a reset that passed
// within the shared skew tolerance still reaches addReset admission.
func currentUsageCutoff(e planUsageEntry, now, cutoff int64) planUsageEntry {
	e.Windows = append([]planUsageWindow{}, e.Windows...)
	live := e.Windows[:0]
	for _, w := range e.Windows {
		if validUsage(w.Percent) && (w.ResetsAt == 0 || w.ResetsAt > cutoff) {
			live = append(live, w)
		}
	}
	e.Windows = live
	if len(live) == 0 && e.Status == "" && !e.Pending {
		e.Status = "usage unavailable"
	}
	return e
}

// Project transient state on a copy. Both cache formats and slot snapshots
// serialize s.gpt directly, including when another provider saves mid-probe.
func (s *planUsageStore) currentCodexUsageLocked(now int64) planUsageEntry {
	return s.currentCodexUsageLockedCutoff(now, now)
}

func (s *planUsageStore) currentCodexUsageLockedCutoff(now, cutoff int64) planUsageEntry {
	x := s.gpt
	// Forced detection also runs during the debounce. Only a due probe
	// without a usable cached window needs a pending placeholder.
	x.Pending = s.probing && !s.closed && time.Since(s.lastQuery) >= usageQueryInterval(s.probeForced)
	x = currentUsageCutoff(x, now, cutoff)
	if len(x.Windows) > 0 {
		x.Pending = false
	} else if x.Pending {
		x.Status = ""
	}
	return x
}

func maxPlanReset(windows []planUsageWindow, now int64, minPercent float64) int64 {
	var best int64
	for _, w := range windows {
		if w.ResetsAt <= now {
			continue
		}
		if w.Disabled || w.Percent >= minPercent {
			if w.ResetsAt > best {
				best = w.ResetsAt
			}
		}
	}
	return best
}

// strictAdmissionDiagnostics derives the strict pre-dispatch snapshot for
// one window set: confirmed exhaustion is a live >=100% or disabled window,
// independent of whether its reset time is known. Out-of-range persisted
// values fail safe as exhausted but are excluded from PercentKnown. Expired
// windows (a past ResetsAt) are stale and never block. Percent reports the
// highest live valid reading; ResetsAt reports the latest future reset among
// exhausted windows (0 when none is known). Zero I/O.
func strictAdmissionDiagnostics(windows []planUsageWindow, now int64) wslive.QuotaAdmission {
	var adm wslive.QuotaAdmission
	for _, w := range windows {
		if w.ResetsAt != 0 && w.ResetsAt <= now {
			continue
		}
		if validUsage(w.Percent) && (!adm.PercentKnown || w.Percent > adm.Percent) {
			adm.Percent = w.Percent
			adm.PercentKnown = true
		}
		if w.Disabled || w.Percent >= 100 {
			adm.Exhausted = true
			if w.ResetsAt > adm.ResetsAt {
				adm.ResetsAt = w.ResetsAt
			}
		}
	}
	return adm
}

// quotaAdmissionForSlot returns the strict cached-exhaustion snapshot for
// (backend, slotID, model) from daemon memory, with usage/reset diagnostics
// and producer-owned healthy live-probe evidence where available. Unlike
// quotaResetAtForSlot it never applies the post-429 >=90% backfill: a 94%
// bucket is allowed here while the reset-time lookup still reports its
// reset. An empty slotID queries the active slot. Zero disk/network I/O.
func (s *planUsageStore) quotaAdmissionForSlot(backend, slotID, model string) wslive.QuotaAdmission {
	if s == nil || backend == "" {
		return wslive.QuotaAdmission{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowTime().UnixMilli()
	slot := strings.TrimSpace(slotID)
	if slot != "" {
		slot = wscred.NormalizeAccountSlotID(slot)
	}
	if adm, ok := s.agyQuotaAdmissionForSlotLocked(backend, slot, model, now); ok {
		return adm
	}
	if slot != "" {
		active := s.activeSlotForHarnessLocked(backend)
		if active == "" {
			active = wscred.DefaultAccountSlotID
		}
		if slot != active {
			if snap, ok := s.slotSnapshots[slotKey{harness: backend, slotID: slot}]; ok {
				return strictAdmissionDiagnostics(snap.Windows, now)
			}
			return wslive.QuotaAdmission{}
		}
	}
	for _, entry := range []planUsageEntry{s.claude, s.gpt} {
		if entry.Harness == backend {
			return strictAdmissionDiagnostics(entry.Windows, now)
		}
	}
	return wslive.QuotaAdmission{}
}

// quotaResetAt returns a cached future quota reset timestamp (epoch ms) from
// daemon memory for (backend, model), or 0 when unavailable. Zero disk/network I/O.
func (s *planUsageStore) quotaResetAt(backend, model string) int64 {
	return s.quotaResetAtForSlot(backend, "", model)
}

// quotaResetAtForSlot returns a cached future quota reset timestamp (epoch ms)
// from daemon memory scoped to (backend, slotID, model), or 0 when unavailable
// or healthy. An empty slotID queries the active slot. Zero disk/network I/O.
func (s *planUsageStore) quotaResetAtForSlot(backend, slotID, model string) int64 {
	if s == nil || backend == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowTime().UnixMilli()
	slot := strings.TrimSpace(slotID)
	if slot != "" {
		slot = wscred.NormalizeAccountSlotID(slot)
	}
	if at, ok := s.agyQuotaResetAtForSlotLocked(backend, slot, model, now); ok {
		return at
	}
	if slot != "" {
		active := s.activeSlotForHarnessLocked(backend)
		if active == "" {
			active = wscred.DefaultAccountSlotID
		}
		if slot != active {
			if snap, ok := s.slotSnapshots[slotKey{harness: backend, slotID: slot}]; ok {
				return maxPlanReset(snap.Windows, now, 100)
			}
			return 0
		}
	}
	for _, entry := range []planUsageEntry{s.claude, s.gpt} {
		if entry.Harness == backend {
			return maxPlanReset(entry.Windows, now, 100)
		}
	}
	return 0
}
