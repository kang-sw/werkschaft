package mcp

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// installedCatalogReader is optional daemon-local metadata. Implementations
// must read a synchronized snapshot without waiting for the conversation loop:
// a backend can be awaiting this MCP response from within that same loop.
type installedCatalogReader interface {
	InstalledCatalogHash(replyID string) (string, bool)
}

func (s *Server) workflowStateCatalog(key, block, hash string) string {
	if s.hostedSessionKey() == "" {
		return block
	}
	reader, ok := s.agentRecordReader().(installedCatalogReader)
	if !ok {
		return block
	}
	installed, known := reader.InstalledCatalogHash(wsmailbox.ReplyID(key))
	if known && installed != "" && installed == hash {
		return fmt.Sprintf("<tool-catalog hash=%q status=\"current\"/>", hash)
	}
	return block
}
