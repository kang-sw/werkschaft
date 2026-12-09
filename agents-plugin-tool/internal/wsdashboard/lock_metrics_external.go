package wsdashboard

import (
	"fmt"
	"maps"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
)

// The remote wake's Domain becomes lockTimelineItem.AttemptID in locksView;
// wslock.Snapshot uses that same UUID as Attempt.ID. Dedup is host-scoped,
// never by exec_id (which an external snapshot cannot provide).
func (m *lockMetricsManager) externalActiveLocked(profile string, host *lockMetricsHost, active []lockTimelineItem, now time.Time) {
	entry := m.hosts[profile]
	if entry == nil || !lockMetricsFresh(entry.lanesAt, now) {
		return
	}
	known := make(map[string]bool)
	for _, item := range active {
		if item.HostID == profile {
			known[item.AttemptID] = true
		}
	}
	lanes := make([]string, 0, len(entry.parsedLanes))
	for lane := range entry.parsedLanes {
		lanes = append(lanes, lane)
	}
	sort.Strings(lanes)
	for _, lane := range lanes {
		if wslock.ValidateLane(lane) != nil {
			continue
		}
		snap := entry.parsedLanes[lane]
		for _, raw := range snap.Attempts {
			// wslock's admitted holder phase is "held"; waiting/fencing/done
			// records must not appear as new running work.
			if raw.Phase != "held" || raw.Liveness == wslock.Dead || raw.ID == "" || known[raw.ID] {
				continue
			}
			capacity := min(wslock.MaxLaneSlots, max(1, raw.Capacity, snap.Capacity))
			item := lockTimelineItem{AttemptID: raw.ID, HostID: profile, Profile: profile, Lane: lane,
				Slot: lane, State: "running", PID: raw.Identity.PID, Liveness: "unknown",
				Suspected: raw.Suspected, External: true, Capacity: capacity,
				Exclusive: raw.Exclusive, Priority: raw.Priority, Slots: append([]int(nil), raw.Slots...)}
			if raw.Liveness == wslock.Alive {
				item.Liveness = "alive"
			}
			if capacity > 1 {
				idx := raw.Slot
				if idx == 0 && len(item.Slots) > 0 {
					idx = item.Slots[0]
				}
				if raw.Exclusive {
					idx = 0
					if len(item.Slots) == 0 {
						for slot := 0; slot < capacity; slot++ {
							item.Slots = append(item.Slots, slot)
						}
					}
				}
				if idx < 0 || idx >= capacity {
					idx = 0
				}
				if len(item.Slots) == 0 {
					item.Slots = []int{idx}
				}
				item.SlotIndex = &idx
				item.Slot = fmt.Sprintf("%s#%d", lane, idx)
			}
			host.ExternalActive = append(host.ExternalActive, item)
			known[raw.ID] = true
		}
	}
	// Each answer owns its overlay: waking a formerly external attempt must
	// not mutate an earlier answer or mark the entry's raw usage permanently.
	if len(host.ExternalActive) > 0 {
		host.Slots = maps.Clone(host.Slots)
		external := make(map[string]bool, len(host.ExternalActive))
		for _, item := range host.ExternalActive {
			external[item.AttemptID] = true
		}
		for key, slot := range host.Slots {
			slot.External = external[slot.AttemptID]
			host.Slots[key] = slot
		}
	}
}
