package wsholder

import (
	"encoding/json"
	"sort"
)

// SetDomainSurvivors installs the hosted layer's full-stop emptiness census.
// The callback runs once after holder stops, outside mu, while admission is
// fenced. It must retain unknown/non-empty domains and omit absent/empty ones.
// An outer holder hub installs its own callback rather than this legacy hook.
func (m *Manager) SetDomainSurvivors(probe func() []StopFailure) {
	m.mu.Lock()
	m.domainSurvivors = probe
	m.mu.Unlock()
}

// AddDomainSurvivors extends the existing remaining report with domain failures.
// A holder whose domain survives cannot also be reported as completely stopped.
func (r *StopAllResult) AddDomainSurvivors(failures []StopFailure) {
	r.Remaining = append(r.Remaining, failures...)
	left := make(map[string]bool, len(r.Remaining))
	for _, f := range r.Remaining {
		left[f.ID] = true
	}
	stopped := r.Stopped[:0]
	for _, id := range r.Stopped {
		if !left[id] {
			stopped = append(stopped, id)
		}
	}
	r.Stopped = stopped
	sort.Slice(r.Remaining, func(i, j int) bool {
		if r.Remaining[i].ID != r.Remaining[j].ID {
			return r.Remaining[i].ID < r.Remaining[j].ID
		}
		return r.Remaining[i].LockDomain < r.Remaining[j].LockDomain
	})
}

func lockedSession(raw json.RawMessage) bool {
	var session struct {
		Kind   string `json:"kind"`
		Domain string `json:"lock_domain"`
	}
	return json.Unmarshal(raw, &session) == nil && session.Kind == "exec" && session.Domain != ""
}
