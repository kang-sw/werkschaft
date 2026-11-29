package wslive

// Batch applies a run of events exactly as State.Apply applies them one by
// one, leaving the same state and returning the same results after every
// event, but skips each retention pass it can prove changes nothing. A caller
// reapplying many daemon (pi) subagent rows, most of them unchanged, would
// otherwise pay one whole retention pass (State.retain: identities, groups,
// protected parent chains) per event.
//
// Retention cannot simply run once at the end: a pass that evicts a row makes
// a later event for that row stale (State.staleEvent), so its evidence is
// dropped, and the eviction order is part of the state. Batch keeps every
// pass whose outcome it cannot prove, and nothing else may change the state
// between its Apply calls.
type Batch struct {
	st *State
	// fixpoint holds when the last retention pass Batch ran dropped no row
	// and no retention input changed since: another pass would then change
	// nothing. A pass that drops none computes its groups after recording
	// the aliases, so a second one finds the same groups, protected set and
	// counts, and drops none either.
	fixpoint bool
	// skipped counts the passes proven no-ops (tests and benchmarks).
	skipped int
}

// Batch starts a batch over st; see Batch.
func (st *State) Batch() *Batch { return &Batch{st: st} }

// retainKey is everything retention reads from one row besides its id and the
// clocks (touched, endedAt) that only order rows when a cap overflows.
type retainKey struct {
	replyID, kind, status, parentID string
	busy, holding, alive            bool
}

func retainKeyOf(a *agentState) retainKey {
	return retainKey{replyID: a.replyID, kind: a.kind, status: a.status, parentID: a.parentID,
		busy: a.bgTasks > 0, holding: a.holding, alive: a.alive}
}

// Apply is State.Apply. Only a pi agent event can skip retention: it changes
// one row and, for an existing row, neither the row set nor the evicted list,
// and it never records a native alias (staleEvent). When the state was a
// retention fixpoint and the event left its row's retainKey as it was, the
// pass would find the same groups, the same protected set, and the same
// counts within both caps, so it drops nothing and rewrites the alias and
// reply maps with their present values.
//
// Two pi rows sharing one reply-id make retention itself nondeterministic
// (map order picks the spawnReplies winner); a skipped pass keeps the
// present winner, one of the outcomes sequential passes could leave.
func (b *Batch) Apply(ev Event, now int64) (Result, error) {
	st := b.st
	if st.retentionHeld || ev.Kind != KindAgent || ev.AgentID == "" || ev.AgentKind != AgentKindPi {
		// Apply runs its own pass, or none while retention is held: whether
		// the state is a fixpoint is unknown afterwards.
		b.fixpoint = false
		return st.Apply(ev, now)
	}
	before, existed := st.agents[ev.AgentID]
	var key retainKey
	if existed {
		key = retainKeyOf(before)
	}
	st.retentionHeld = true
	res, err := st.Apply(ev, now)
	st.retentionHeld = false
	if err != nil || !res.Changed {
		// A refused agent event fails before touching a row, and a stale or
		// settled one returns early: Apply runs no pass for either, and no
		// retention input moved.
		return res, err
	}
	if after := st.agents[ev.AgentID]; b.fixpoint && existed && after == before && retainKeyOf(after) == key {
		b.skipped++
		return res, nil
	}
	n := len(st.agents)
	st.retain()
	// Only a drop removes rows; a pass that dropped none leaves a fixpoint.
	b.fixpoint = len(st.agents) == n
	return res, nil
}
