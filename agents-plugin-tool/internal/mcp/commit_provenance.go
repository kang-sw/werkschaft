package mcp

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsprovenance"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// commitProvenanceDeadline bounds waiting on an in-flight store open and
	// writing after initialization. Statement lock waits also use
	// wsdostate.CommitProvenanceBusyTimeout.
	commitProvenanceDeadline = 300 * time.Millisecond

	// commitProvenanceOpenDeadline bounds self-owned cold store initialization on
	// slow hosts such as Windows security scanners.
	commitProvenanceOpenDeadline = 30 * time.Second
)

func (s *Server) assembleCommitProvenance(key, root string) wsprovenance.Provenance {
	rec, found, _ := s.lookupAgentRecord(key)
	p := wsprovenance.Provenance{}
	if found {
		p.Harness = rec.Backend
		p.Model = rec.Model
		p.Provider = rec.Provider
		p.Effort = rec.Effort
		p.Tier = rec.Tier
		p.ReplyID = rec.ReplyID
	}
	if p.ReplyID == "" {
		if reply := wsmailbox.ReplyID(key); wsdashboard.ValidReplyID(reply) {
			p.ReplyID = reply
		}
	}
	// readState can revalidate files and touch activity marks, so do not
	// read key.json just to fill a missing harness on this hot path.
	p.Playbook = s.callerPlaybookStem(key, rec, found)
	p.WT, _ = wsstate.WorktreeHash(s.stateOptions(), root)
	return p
}

// recordCommitProvenance runs only after Git has succeeded and supplied a SHA.
// A failed single attempt never changes the Git tool's result.
func (s *Server) recordCommitProvenance(root, sha string, p wsprovenance.Provenance) {
	p.CreatedAt = s.sessions.clock().UTC().Format(time.RFC3339)
	dir, err := wsstate.CloneProjectDir(s.stateOptions(), root)
	if err == nil {
		// Waiting behind another caller's open stays short; self-owned cold init
		// gets headroom for Windows scanners while SQLite lock waits remain bounded.
		waitCtx, waitCancel := context.WithTimeout(context.Background(), commitProvenanceDeadline)
		defer waitCancel()
		openCtx, openCancel := context.WithTimeout(context.Background(), commitProvenanceOpenDeadline)
		defer openCancel()
		store, openErr := s.doStateStores().GetOrOpenBoundedWait(waitCtx, openCtx, dir)
		err = openErr
		if err == nil {
			writeCtx, writeCancel := context.WithTimeout(context.Background(), commitProvenanceDeadline)
			defer writeCancel()
			err = store.RecordCommitProvenance(writeCtx, sha, p)
		}
	}
	if err != nil {
		s.debugEvent("git.commit_provenance.warning", map[string]any{
			"commit_sha": sha, "kind": p.Kind, "error": err.Error(),
		})
		diag := s.diag
		if diag == nil {
			diag = os.Stderr
		}
		fmt.Fprintf(diag, "ws-mcp: git.commit_provenance warning: %v\n", err)
	}
}
