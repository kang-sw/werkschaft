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

func (src *DashboardSessionSource) forgetSharedRecords(d sessionDirs, replyID string, keys []string) {
	if c := src.store.recordCache(d); c != nil {
		c.forgetReply(replyID)
		for _, key := range keys {
			c.forgetKey(key)
		}
	}
}

func (src *DashboardSessionSource) expireSharedRecords(d sessionDirs, replyID string, keys []string) {
	if c := src.store.recordCache(d); c != nil {
		c.expireReply(replyID)
		for _, key := range keys {
			c.expireKey(key)
		}
	}
}
