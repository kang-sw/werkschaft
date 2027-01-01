package wswhiteboard

import "sort"

// orderTopics shares canonical topic order across full and selected views.
// state is the board metadata in stored order, even for a history selection.
// Item IDs and durable entry IDs belong to independent counters: item order
// participates only in the entry-less tier.
func orderTopics(names []string, state *State, facts map[string]topicFacts) (live, closed []string) {
	firstItem, stored, closedAt := map[string]int{}, map[string]int{}, map[string]int{}
	open := map[string]bool{}
	for _, item := range state.Items {
		if item.ID > 0 && (firstItem[item.Topic] == 0 || item.ID < firstItem[item.Topic]) {
			firstItem[item.Topic] = item.ID
		}
		open[item.Topic] = open[item.Topic] || item.Status == StatusOpen
	}
	for i, doc := range state.Topics {
		stored[doc.Name] = i + 1
	}
	for i, name := range state.ClosedTopics {
		closedAt[name] = i + 1
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := names[i], names[j]
		if facts[a].OrderSeq != facts[b].OrderSeq {
			return facts[a].OrderSeq > facts[b].OrderSeq
		}
		if facts[a].OrderSeq == 0 && firstItem[a] != firstItem[b] {
			if firstItem[a] == 0 || firstItem[b] == 0 {
				return firstItem[a] > 0
			}
			return firstItem[a] < firstItem[b]
		}
		if stored[a] != stored[b] {
			if stored[a] == 0 || stored[b] == 0 {
				return stored[a] > 0
			}
			return stored[a] < stored[b]
		}
		return a < b
	})
	for _, name := range names {
		if closedAt[name] > 0 && !open[name] {
			closed = append(closed, name)
		} else {
			live = append(live, name)
		}
	}
	sort.Slice(closed, func(i, j int) bool { return closedAt[closed[i]] > closedAt[closed[j]] })
	return live, closed
}
