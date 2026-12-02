package wsagent

const CompactionSummaryRole = "compaction-summary"

// CompactionSummaryWiring is installed before Runner.Start. PrimeState is a
// startup read; State must return only the daemon's already-loaded agenda/todos.
type CompactionSummaryWiring struct {
	Pool       SupervisorPool
	Stage      SupervisorStage
	PrimeState func(key string)
	State      func(key string) string
}

func (r *Runner) SetCompactionSummary(w CompactionSummaryWiring) {
	if source, ok := r.opts.Keys.(interface {
		PrimeCompactionSummaryState(string)
		CompactionSummaryState(string) string
	}); ok {
		if w.PrimeState == nil {
			w.PrimeState = source.PrimeCompactionSummaryState
		}
		if w.State == nil {
			w.State = source.CompactionSummaryState
		}
	}
	r.mu.Lock()
	r.compactionSummary = w
	r.mu.Unlock()
}

func (r *Runner) compactionSummaryWiring() CompactionSummaryWiring {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.compactionSummary
}
