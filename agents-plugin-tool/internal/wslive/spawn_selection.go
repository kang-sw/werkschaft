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
	identities := make([]Agent, 0, len(st.agents))
	for _, a := range st.agents {
		identities = append(identities, Agent{ID: a.id, ReplyID: a.replyID, AgentKind: a.kind})
		if a.kind == AgentKindPi && a.replyID != "" {
			if st.spawnReplies == nil {
				st.spawnReplies = map[string]string{}
			}
			st.spawnReplies[a.replyID] = a.id
		}
	}
	for i, j := range spawnAgentTargets(identities, st.spawnAliases) {
		if !drop[identities[j].ID] {
			continue
		}
		if st.spawnAliases == nil {
			st.spawnAliases = map[string]string{}
		}
		st.spawnAliases[identities[i].ID] = identities[j].ID
		delete(st.agents, identities[i].ID)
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
