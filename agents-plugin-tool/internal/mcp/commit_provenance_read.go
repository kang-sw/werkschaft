package mcp

import (
	"context"
	"time"

	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsprovenance"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const commitProvenanceReadDeadline = 300 * time.Millisecond

var readCommitProvenance = wsdostate.ReadCommitProvenance

// lookupCommitProvenance performs one batch read without creating or migrating state.
func (s *Server) lookupCommitProvenance(ctx context.Context, root string, shas []string) map[string]wsprovenance.Provenance {
	ctx, cancel := context.WithTimeout(ctx, commitProvenanceReadDeadline)
	defer cancel()
	dir, err := wsstate.CloneProjectDir(s.stateOptions(), root)
	if err == nil {
		var rows map[string]wsprovenance.Provenance
		rows, err = readCommitProvenance(ctx, s.existingDoStateStores(), dir, shas)
		if err == nil {
			return rows
		}
	}
	s.debugEvent("git.commit_provenance.read", map[string]any{"error": err.Error()})
	return nil
}
