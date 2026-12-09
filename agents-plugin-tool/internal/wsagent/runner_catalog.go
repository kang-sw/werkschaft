package wsagent

// InstalledCatalogHash returns the catalog installed in a resident conversation's
// permanent launch prompt. Attach after a daemon restart leaves it unknown.
// This is memory-only: do not unpark a child or wait for its loop, which may
// itself be waiting on the MCP handler requesting this snapshot.
func (r *Runner) InstalledCatalogHash(replyID string) (string, bool) {
	if r == nil || replyID == "" {
		return "", false
	}
	c := r.resident(replyID)
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.installedCatalogHash, c.installedCatalogHash != ""
}
