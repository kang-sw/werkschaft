package wsagent

// ContextOverflow reads app-server enum evidence, never its numeric RPC code.
func (e *CodexRPCError) ContextOverflow() bool {
	return overflowCode(e.Info) || overflowWireCode(e.RawInfo)
}
