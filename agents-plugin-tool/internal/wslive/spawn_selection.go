package wslive

// EvictSpawnRows reconciles explicit daemon row IDs omitted by their owning
// producer's bounded selection. Native aliases share that lifecycle's eviction
// fence; unrelated native rows are never removed. The caller selects only
// inactive rows and keeps protected ancestry and known closed settlement rows.
// It must serialize this with Apply, just like other State mutations.
func (st *State) EvictSpawnRows(ids []string) bool {
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		if a := st.agents[id]; a != nil && a.kind == AgentKindPi {
			drop[id] = true
		}
	}
	if len(drop) == 0 {
		return false
	}
	st.refreshSpawnAliases()
	for alias, target := range st.spawnAliases {
		if drop[target] {
			delete(st.agents, alias)
		}
	}
	for id := range drop {
		delete(st.agents, id)
		if !st.isEvicted(id) {
			st.pushEvicted(id)
		}
	}
	st.trimEvicted()
	return true
}

// RestoreSpawnRows clears stale-event fences only for rows selected from the
// daemon's current records. Native replay events cannot authorize re-entry.
func (st *State) RestoreSpawnRows(ids []string) {
	for _, id := range ids {
		st.unmarkEvicted(id)
	}
}
