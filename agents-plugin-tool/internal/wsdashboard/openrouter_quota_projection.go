package wsdashboard

import "time"

// openRouterQuotaWindowsLocked projects only an admitted source observation
// belonging to a currently eligible credential. Summary/model timestamps never
// supply quota freshness. The caller holds s.mu.
func (s *planUsageStore) openRouterQuotaWindowsLocked(fp string, nowMs int64) []planUsageWindow {
	return s.openRouterQuotaWindowsLockedCutoff(fp, nowMs, nowMs)
}

// openRouterQuotaWindowsLockedCutoff admits observations resetting after
// cutoff; telemetry slot choices pass now-skew, live views pass nowMs.
func (s *planUsageStore) openRouterQuotaWindowsLockedCutoff(fp string, nowMs, cutoff int64) []planUsageWindow {
	empty := []planUsageWindow{}
	k := s.openRouterKeyed
	if fp == "" || k == nil || nowMs <= 0 {
		return empty
	}
	eligible := k.sharedFP == fp && k.sharedConfig && !k.sharedRejected && k.sharedGen == s.openRouterGen
	epoch := piSlotProviders.currentEpoch()
	for _, info := range k.slots {
		if info.fingerprint == fp && info.epoch == epoch && info.eligibleAt(time.UnixMilli(nowMs)) {
			eligible = true
			break
		}
	}
	if !eligible {
		return empty
	}
	st := k.keys[fp]
	if st != nil && st.rejected {
		return empty
	}
	var window planUsageWindow
	if st != nil {
		window = st.quota
	}
	if window.AsOf == 0 {
		// Reconnect retained observations when a key returns or the store
		// reopens, without sampling or requiring another provider call.
		s.ensureOpenRouterQuotaLoadedLocked()
		window = s.openRouterQuotaLatest[openRouterSlotID(fp)]
	}
	if window.Kind != openRouterQuotaKind || window.Disabled || !validUsage(window.Percent) ||
		window.AsOf <= 0 || window.AsOf > nowMs || nowMs-window.AsOf > openRouterQuotaMaxAgeMs ||
		window.ResetsAt <= cutoff || window.ResetsAt <= window.AsOf ||
		window.ResetsAt-window.AsOf > openRouterQuotaWindowMs {
		return empty
	}
	return []planUsageWindow{window}
}

// mirrorOpenRouterQuota keeps the single legacy shared entry aligned with the
// same rail projection used by opaque key slots. It never creates an entry,
// copies Pi-only windows, or lets local/model activity change the source clock.
func mirrorOpenRouterQuota(entries []planUsageEntry, slots []openRouterKeySlot) {
	for i := range entries {
		if entries[i].Harness != openRouterQuotaHarness {
			continue
		}
		group := entries[i].Group
		entries[i].Group = ""
		entries[i].Windows = []planUsageWindow{}
		for _, slot := range slots {
			// The singleton was captured before the slot collection. A key
			// rotation between those reads cannot relabel its old summary.
			if slot.Shared && slot.ID != "" && group == slot.ID && slot.Entry.Group == slot.ID {
				entries[i].Group = slot.ID
				entries[i].Windows = append(entries[i].Windows, slot.Entry.Windows...)
				break
			}
		}
	}
}
