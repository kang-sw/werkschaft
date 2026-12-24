package wsagent

import "github.com/kang-sw/devenv/internal/wsconfig"

// RootLeadHarness returns the caller's stamped root harness, falling back to
// an in-memory ancestor walk for records predating the stamp. No session files
// are read; missing ancestry falls back to the immediate caller.
func (r *Runner) RootLeadHarness(caller AgentCaller) string {
	if caller.RootLeadHarness != "" {
		return caller.RootLeadHarness
	}
	if caller.holder != nil {
		if h := r.rootRecordHarness(*caller.holder); h != "" {
			return h
		}
	} else if rec, ok := r.memoryRecordOf(caller.Parent.ReplyID); ok {
		if h := r.rootRecordHarness(rec); h != "" {
			return h
		}
	} else if r.opts.ParentHarness != nil {
		if h := r.opts.ParentHarness(caller.Parent.ReplyID); h != "" {
			return h
		}
	}
	return caller.Harness
}

func (r *Runner) rootRecordHarness(rec Record) string {
	seen := map[string]bool{}
	for {
		if rec.RootLeadHarness != "" {
			return rec.RootLeadHarness
		}
		if rec.Lead || rec.Parent == nil {
			return rec.Backend
		}
		parent := rec.Parent
		if seen[parent.ReplyID] {
			return ""
		}
		seen[parent.ReplyID] = true
		if next, ok := r.memoryRecordOf(parent.ReplyID); ok {
			rec = next
			continue
		}
		if parent.Kind == ParentLead && r.opts.ParentHarness != nil {
			return r.opts.ParentHarness(parent.ReplyID)
		}
		return ""
	}
}

// RootLeadTierBundle returns the tier bundle the caller's root lead is bound
// to, live-first: while the in-memory ancestry (the holder, else the caller's
// own record) reaches the root (a lead, or a record without a parent), that
// root record's current TierBundle wins and every descendant's stamped copy is
// ignored, so clearing the root's binding reaches the whole tree at once. A
// detached walk (an ancestor not in memory, a cycle, or no record) falls back
// to the last reached record's Record.RootLeadTierBundle, then the caller's
// stamp. Unlike RootLeadHarness, a stamped copy never short-circuits the walk.
// No session files are read.
func (r *Runner) RootLeadTierBundle(caller AgentCaller) string {
	var rec Record
	ok := caller.holder != nil
	if ok {
		rec = *caller.holder
	} else {
		rec, ok = r.memoryRecordOf(caller.Parent.ReplyID)
	}
	if !ok {
		return caller.RootLeadTierBundle
	}
	bundle, reached := r.rootRecordTierBundle(rec)
	if reached || bundle != "" {
		return bundle
	}
	return caller.RootLeadTierBundle
}

// rootRecordTierBundle walks rec's in-memory ancestry. reached reports the
// walk ended on the root record, whose current TierBundle is bundle;
// otherwise bundle is the last reached record's detached-ancestry stamp.
func (r *Runner) rootRecordTierBundle(rec Record) (bundle string, reached bool) {
	seen := map[string]bool{}
	for {
		if rec.Lead || rec.Parent == nil {
			return rec.TierBundle, true
		}
		parent := rec.Parent
		if seen[parent.ReplyID] {
			return rec.RootLeadTierBundle, false
		}
		seen[parent.ReplyID] = true
		next, ok := r.memoryRecordOf(parent.ReplyID)
		if !ok {
			return rec.RootLeadTierBundle, false
		}
		rec = next
	}
}

// CallerTierBundle returns the tier bundle the caller itself was launched
// from: caller.TierBundle when set, else its holder's or its own in-memory
// record's (Parent.ReplyID is the caller's own record for LeadCaller and
// holderCaller). A record bundle pairs only with the harness it launched, so
// a record whose Backend is not caller.Harness resolves harness-only.
func (r *Runner) CallerTierBundle(caller AgentCaller) string {
	if caller.TierBundle != "" {
		return caller.TierBundle
	}
	if caller.holder != nil {
		return pairedTierBundle(*caller.holder, caller.Harness)
	}
	if rec, ok := r.memoryRecordOf(caller.Parent.ReplyID); ok {
		return pairedTierBundle(rec, caller.Harness)
	}
	return ""
}

func pairedTierBundle(rec Record, harness string) string {
	if harness == "" || rec.Backend != harness {
		return ""
	}
	return rec.TierBundle
}

// TierBundles is the caller's own and root-lead tier bundles, memory-only.
func (r *Runner) TierBundles(caller AgentCaller) (callerBundle, leadBundle string) {
	return r.CallerTierBundle(caller), r.RootLeadTierBundle(caller)
}

// TierContext is the bundle-first resolution context for caller: its own
// harness and launch bundle, and the root lead's harness and live bundle.
func (r *Runner) TierContext(caller AgentCaller) wsconfig.TierContext {
	return wsconfig.TierContext{
		CallerHarness: caller.Harness,
		LeadHarness:   r.RootLeadHarness(caller),
		CallerBundle:  r.CallerTierBundle(caller),
		LeadBundle:    r.RootLeadTierBundle(caller),
	}
}
