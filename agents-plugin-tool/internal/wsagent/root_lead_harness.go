package wsagent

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
