package mcp

// ShareSessionRecords binds the daemon's cache before nudges start.
func (n *WhiteboardNudges) ShareSessionRecords(c *SessionRecordCaches) { n.records = c }
