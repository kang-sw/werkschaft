package wswhiteboard

// Active includes a held, live conversation that can resume from idle.
func (a AgentBadge) Active() bool {
	return a.Status == "running" || (a.Status == "done" && a.Holding && a.Alive)
}

func (t TopicView) ActiveAgents() []AgentBadge {
	var out []AgentBadge
	for _, a := range t.Agents {
		if a.Active() {
			out = append(out, a)
		}
	}
	return out
}

func (t TopicView) AgentHistory() []AgentBadge {
	var out []AgentBadge
	for _, a := range t.Agents {
		if !a.Active() {
			out = append(out, a)
		}
	}
	return out
}

func (t TopicView) HasFailedAgent() bool {
	for _, a := range t.Agents {
		if a.Status == "failed" {
			return true
		}
	}
	return false
}

func (t TopicView) HasLiveAgent() bool {
	for _, a := range t.Agents {
		if a.Status == "running" || a.Status == "failed" {
			return true
		}
	}
	return false
}
