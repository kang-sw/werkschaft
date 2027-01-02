package wslive

import "sort"

// Compaction keeps each agent's first record, every model change point and
// latest eight. The resulting Current and History match the full static fold;
// legacy winners remain in their original files and are never pruned.
//
// Limitation: a different-model record arriving late inside a discarded span
// can re-date the return transition to the next surviving record once rotation
// replaces the previous segment that still held the original evidence. Neither
// reopening nor another reader can recover that discarded evidence. Keeping
// the latest eight records per agent bounds the span, not the risk.
const observedPruneRecent = 8

// observedKeepIndex reports whether element i of one agent's fold-sorted
// record slice is retained: the first record, every model change point, and
// the latest observedPruneRecent records.
func observedKeepIndex(list []ObservedRecord, i int) bool {
	return i == 0 || list[i].Model != list[i-1].Model || i >= len(list)-observedPruneRecent
}

// observedKeep retains each agent's first, model change points and latest eight.
// Input contains cleaned, deduplicated winners. Output is in fold order.
func observedKeep(records []ObservedRecord) []ObservedRecord {
	grouped := map[string][]ObservedRecord{}
	for _, r := range records {
		grouped[r.AgentID] = append(grouped[r.AgentID], r)
	}
	var out []ObservedRecord
	for _, list := range grouped {
		sort.Slice(list, func(i, j int) bool { return observedBefore(list[i], list[j]) })
		for i, r := range list {
			if observedKeepIndex(list, i) {
				out = append(out, r)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return observedBefore(out[i], out[j]) })
	return out
}
