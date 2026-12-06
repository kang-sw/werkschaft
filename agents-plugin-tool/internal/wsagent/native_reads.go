package wsagent

// readOnlyLaunch is also the adapter predicate for disabling all native tools
// at read-only launch. Ephemeral processes have no attached MCP connection.
func readOnlyLaunch(spec StartSpec) bool {
	return spec.Ephemeral || spec.PermissionLevel == PermissionReadOnly
}

// nativeReadsRemovedForStart prepares direct daemon read discovery before the
// backend can publish Started. A held process keeps its actual launch fact,
// regardless of its current selected permission. FS cutover sets the same fact
// without adding another MCP discovery channel.
func (c *conv) nativeReadsRemovedForStart(spec StartSpec) bool {
	rec := c.record()
	on := spec.FSCutover || (c.r.lifecycle(rec.Backend).ReadOnlyRemovesNativeReads && readOnlyLaunch(spec))
	if spec.Holder != nil && spec.Holder.id != "" {
		on = nativeReadsRemovedForRecord(rec)
	}
	c.r.markMCPNativeReadsRemoved(rec.ReplyID, on)
	return on
}

func nativeReadsRemovedForRecord(rec Record) bool {
	return rec.NativeReadsRemovedHolder != "" && rec.NativeReadsRemovedHolder == rec.HolderID
}

func (r *Runner) markMCPNativeReadsRemoved(id string, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpTokens[r.mcpTokenOf[id]]; t != nil {
		t.nativeReadsRemoved = on
	}
}
