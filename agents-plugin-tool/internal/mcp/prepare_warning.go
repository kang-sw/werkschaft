package mcp

import "strings"

// Preparation warnings travel separately from handler values. Direct JSON
// stays parseable in its original content block; ws/do collects one warning
// only after an inner call succeeded and appends it to the outer MCP reply.
func appendPrepareWarning(resp response, warning string) response {
	if warning == "" || responseIsError(resp) {
		return resp
	}
	result, ok := resp.Result.(map[string]any)
	if !ok {
		return resp
	}
	result["content"] = append(doContentBlocks(result["content"]), contentBlock{Type: "text", Text: warning})
	return resp
}

// Preserve legacy harness observation order once cached configuration proves
// it safe. A missing/active memo merely defers observation until admission.
// This reads no config or identity and never makes an admission decision.
func (s *Server) prepareObserveBeforeGate(args map[string]any, opts dispatchOptions) bool {
	key, _ := args["session_key"].(string)
	keys := []string{strings.TrimSpace(key), s.connectionSessionKey()}
	if opts.callerKey != "" {
		keys = append(keys, strings.TrimSpace(opts.callerKey))
	}
	if opts.doCall != nil {
		keys = append(keys, opts.doCall.callerKey)
	}
	generation := webResearchConfigGeneration.Load()
	s.codeCatalog.mu.RLock()
	defer s.codeCatalog.mu.RUnlock()
	for _, key := range keys {
		memo, found := s.codeCatalog.prepareModes[key]
		if !found || memo.generation != generation || memo.mode == PrepareModeWarn || memo.mode == PrepareModeEnforce {
			return false
		}
	}
	return true
}
