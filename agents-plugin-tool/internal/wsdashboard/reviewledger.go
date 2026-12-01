package wsdashboard

import (
	"context"
	"net/http"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsreview"
)

// reviewLedgerRunner runs the review-ledger read's git commands; wsreview adds
// the local-only environment (no lazy fetch, no optional locks, no prompts). A
// test replaces it to count or fail the commands.
var reviewLedgerRunner wsgit.Runner = wsgit.ExecRunner{}

// handleReviewLedger serves GET /s/<reply-id>/review-ledger: the session
// project's review-watermark standing as wsreview.CheckpointStatus JSON. It
// only reads (the ledger and ai-docs/_review.local.md, plus local git) and is
// called on a page's open, refresh, and after an action, never per stream tick.
// A project with no ledger, no review track, or no repository answers 200 with
// state missing or norepo, never an error.
func (d *Daemon) handleReviewLedger(w http.ResponseWriter, r *http.Request, replyID string) {
	root, ok := d.sessionRoot(w, replyID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), gitReadTimeout)
	defer cancel()
	policy := wsreview.ResolveCheckpointPolicy(root, d.reviewPolicyLookup(root, replyID))
	writeGitJSON(w, wsreview.CheckpointStatusWithPolicy(ctx, reviewLedgerRunner, root, policy))
}

// reviewPolicyOverrides is the daemon's already-resolved session layer;
// wsconfig owns all file-scope precedence for both dashboard and MCP.
type reviewPolicyOverrides map[string]string

func (o reviewPolicyOverrides) GetOverride(_, key string) (string, bool) {
	value, ok := o[key]
	return value, ok
}

func (d *Daemon) reviewPolicyLookup(root, replyID string) wsreview.PolicyLookup {
	if d.config == nil {
		return nil
	}
	opts := d.config.Options
	opts.RepoRoot = root
	var overrides reviewPolicyOverrides
	var sessionKey string
	if d.config.Session != nil {
		if session, ok := d.settingsSession(replyID); ok {
			if layer, _, key, available := d.config.Session(session); available {
				overrides, sessionKey = layer.Effective, key
			}
		}
	}
	resolver := wsconfig.NewResolver(opts, nil, overrides, nil)
	return wsreview.ConfigPolicyLookup(&resolver, sessionKey)
}
