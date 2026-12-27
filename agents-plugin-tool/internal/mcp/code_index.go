package mcp

import "github.com/kang-sw/devenv/internal/wscodeindex"

// codeIndexManager resolves the code index manager, following the
// rationaleCacheManager ownership rule: the daemon-injected manager when one
// was given (ServerOptions.CodeIndex, never closed here); none for a
// daemon-hosted server without one, so hosted sessions never multiply store
// handles or parse caps; otherwise, for a standalone server, a manager
// created on the first call and owned by this server (Server.Close closes
// it). NewManager performs no I/O, and nothing is created before the first
// code index query, so startup stays free of index work. nil after Close.
func (s *Server) codeIndexManager() *wscodeindex.Manager {
	s.codeIndexMu.Lock()
	defer s.codeIndexMu.Unlock()
	if s.codeIndex != nil || s.codeIndexHosted || s.codeIndexClosed {
		return s.codeIndex
	}
	s.codeIndex = wscodeindex.NewManager()
	s.codeIndexOwned = true
	return s.codeIndex
}

// existingCodeIndexManager is the manager codeIndexManager would return,
// without creating one: nil before the first code index query of a
// standalone server, for a hosted server without an injected manager, and
// after Close. A write hint uses it so a write never starts index work.
func (s *Server) existingCodeIndexManager() *wscodeindex.Manager {
	s.codeIndexMu.Lock()
	defer s.codeIndexMu.Unlock()
	if s.codeIndexClosed {
		return nil
	}
	return s.codeIndex
}

// closeCodeIndex closes an owned manager (canceling and joining its
// searches and GC) and stops later calls from creating another. An injected
// manager stays open for its daemon owner and for sibling servers.
func (s *Server) closeCodeIndex() {
	s.codeIndexMu.Lock()
	s.codeIndexClosed = true
	var owned *wscodeindex.Manager
	if s.codeIndexOwned {
		owned, s.codeIndex = s.codeIndex, nil
		s.codeIndexOwned = false
	}
	s.codeIndexMu.Unlock()
	if owned != nil {
		_ = owned.Close()
	}
}
