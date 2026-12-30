package mcp

import (
	"os"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// prepareMintIdentity is a private read-only view of a not-yet-published key.
// It lets the ordinary mode resolver inspect its root and inherited overrides
// before claimSession takes the key lock. Never attach it to a shared store.
type prepareMintIdentity struct {
	source       *sessionStore
	key          string
	entry        sessionEntry
	configParent string
	exempt       bool
}

func (s *Server) mintConfirmedSessionCwd(root string, scope toolRole, parent, cwd, profile string) (string, error) {
	return s.sessions.mintSessionCwdWithPrepare(root, scope, parent, "", "", "", cwd, s, profile, true)
}

// confirmPrepareClaim resolves confirmation before the claim's key/DB locks.
// The scalar is consumed only if INSERT wins, in that same transaction.
func (store *sessionStore) confirmPrepareClaim(key string, payload []byte, policyParent, sidecarOwner string, source *Server, profile string) (bool, error) {
	record, err := parseSessionIdentity(payload)
	if err != nil {
		return false, err
	}
	parent := record.Parent
	if parent == "" {
		parent = policyParent
	}
	pending := &prepareMintIdentity{
		source: store, key: key, configParent: parent,
		entry:  sessionEntry{root: record.Root, scope: toolRole(record.Scope), parent: record.Parent, companionRole: record.CompanionRole, cwd: record.HarnessCwd},
		exempt: sidecarOwner != "" || record.CompanionRole != "" || wsagent.PrepareExemptProfile(profile),
	}
	view := &sessionStore{cacheHome: store.cacheHome, records: store.records, boards: store.boards, now: store.now, pendingPrepare: pending}
	// Build only the read-only evaluator, without Server startup or copying
	// any mutex/atomic-bearing state. Standalone AgentKeyStore has no future
	// backend/harness binding; it uses the available process configuration.
	env := os.Environ()
	evaluator := &Server{root: record.Root, sessions: view, descriptorResolved: true}
	if source != nil {
		env = source.environ()
		evaluator.version = source.version
		evaluator.routerExplore = source.routerExplore
		pending.exempt = pending.exempt || source.routerExplore
		evaluator.renderWorkerForwards = source.renderWorkerForwards
	}
	// A parent's connection identity must not replace the pending child's
	// scope, lineage, helper classification, or repo configuration root.
	filtered := make([]string, 0, len(env)+1)
	for _, item := range env {
		name, _, _ := strings.Cut(item, "=")
		switch name {
		case envHostedSession, envHostedSessionKey, envHostedSessionRow, envHarnessPID, wsagent.EnvAgentSessionKey:
			continue
		}
		filtered = append(filtered, item)
	}
	filtered = append(filtered, wsagent.EnvAgentSessionKey+"="+key)
	evaluator.env = newProcEnv(filtered)
	// A fresh key can inherit a session override, so ordinary mints must
	// resolve the mode once before consulting any connection metadata.
	configured := evaluator.prepareMode(key)
	if configured != PrepareModeEnforce {
		return false, nil
	}
	if source != nil {
		evaluator.sessionHarness = source.playbookHarness()
		evaluator.descriptor = source.connectionDescriptor()
		evaluator.workflowModeSpec = source.workflowMode()
	}
	snapshot := evaluator.livePrepareEligibilitySnapshot(key, pending.entry, true)
	mode, _ := evaluator.effectivePrepareModeFor(snapshot, configured)
	return mode == PrepareModeEnforce, nil
}
