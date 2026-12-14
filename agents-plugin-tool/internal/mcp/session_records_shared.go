package mcp

// ShareSessionRecords binds the daemon's cache before the source starts.
func (src *DashboardSessionSource) ShareSessionRecords(c *SessionRecordCaches) {
	src.store.records = c
}

// ShareSessionRecords binds the daemon's cache before the runner starts.
func (a *AgentKeyStore) ShareSessionRecords(c *SessionRecordCaches) {
	a.store.records = c
}

// ShareSessionRecords binds the daemon's cache before mailbox watches start.
func (m *LeadMailbox) ShareSessionRecords(c *SessionRecordCaches) {
	m.server.sessions.records = c
}
