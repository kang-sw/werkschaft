package mcp

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// prepareGateLedger retains only U, grace and a fail-closed read verdict, never
// delivered rules, schemas or notes. Its lifetime is one serialized ws/do pass.
type prepareGateLedger struct {
	unlocked  []string
	confirmed bool
	err       error
}

func (s *Server) prepareLedgerForGate(key string, opts dispatchOptions) prepareGateLedger {
	static := opts.preflight && opts.doInner && opts.doCall != nil
	if static {
		if ledger, ok := opts.doCall.preparePreflight[key]; ok {
			return ledger
		}
	}
	ledger, _, err := s.sessions.loadPrepareLedger(key)
	state := prepareGateLedger{unlocked: ledger.UnlockedTools, confirmed: ledger.EnforceConfirmed, err: err}
	if static {
		// Overflow reads fresh rather than evicting an earlier key's first read.
		// The script byte limit bounds sites too; keep the retained key set small.
		const maxPreparePreflightKeys = 64
		if opts.doCall.preparePreflight == nil {
			opts.doCall.preparePreflight = make(map[string]prepareGateLedger)
		}
		if len(opts.doCall.preparePreflight) < maxPreparePreflightKeys {
			opts.doCall.preparePreflight[key] = state
		}
	}
	return state
}

// prepareGate checks E before B/U. Its inputs are the original caller, before
// sublead rewriting or fs.write/fs.edit's transport-only key is stripped.
func (s *Server) prepareGate(name string, args map[string]any, key string, entry sessionEntry, found bool, opts dispatchOptions) (refusal, warning string) {
	if strings.TrimSpace(key) == "" && opts.callerKey != "" {
		key = strings.TrimSpace(opts.callerKey)
		if opts.doCall != nil && key == opts.doCall.callerKey {
			entry, found = opts.doCall.caller, opts.doCall.callerFound
		} else {
			entry, found = s.lookupSession(key)
		}
	}
	if strings.TrimSpace(key) == "" && opts.doCall != nil {
		key, entry, found = opts.doCall.callerKey, opts.doCall.caller, opts.doCall.callerFound
	}
	// An unknown supplied key must never select the mode: a fabricated reserved
	// prefix can otherwise look like an exempt helper or a leaf without do.
	modeKey, modeEntry, modeFound := key, entry, found
	if !found {
		modeKey = s.connectionSessionKey()
		modeEntry, modeFound = sessionEntry{}, false
	}
	// Reuse prepareConfiguredListed's generation-aware memo. The off path adds no config,
	// profile, ledger or daemon read after the connection's first resolution.
	s.codeCatalog.mu.RLock()
	memo, cached := s.codeCatalog.prepareModes[strings.TrimSpace(modeKey)]
	s.codeCatalog.mu.RUnlock()
	configured := memo.mode
	if !cached || memo.generation != webResearchConfigGeneration.Load() {
		configured = s.prepareMode(modeKey)
	}
	if configured != PrepareModeWarn && configured != PrepareModeEnforce {
		return "", ""
	}
	if !found && modeKey != "" {
		modeEntry, modeFound = s.lookupSession(modeKey)
	}
	snapshot := s.livePrepareEligibilitySnapshot(modeKey, modeEntry, modeFound)
	// Display memoization must never veto a pipe that this dispatch just
	// admitted through the uncached gate. All role/profile checks still use E;
	// the adapter independently rechecks configuration before OS access.
	if name == wsagent.FSPipeTool && opts.fsPipeAdmitted {
		snapshot.ck.FSPipe = true
	}
	mode, _ := s.effectivePrepareModeFor(snapshot, configured)
	if mode != PrepareModeWarn && mode != PrepareModeEnforce {
		return "", ""
	}
	eligibility := s.sessionToolEligibilityForDispatch(snapshot, name, !opts.doInner && !opts.callInner)
	if !eligibility.Eligible {
		return fmt.Sprintf("prepare_ineligible: %s is unavailable: %s.", name, eligibility.Reason), ""
	}
	// Bootstrap and adapter exemptions do not broaden E, nor do they enter B.
	if name == "do" || name == "call" || name == prepareTool ||
		prepareBootstrapExempt(name) || prepareAdapterExempt(name, args, opts) {
		return "", ""
	}
	if modeFound && (!found || strings.TrimSpace(key) == "") {
		// Connection-bound identity supplies the gate only, never handler args.
		key, entry, found = modeKey, modeEntry, modeFound
	}
	if !found && mode == PrepareModeWarn {
		return "", fmt.Sprintf("prepare_warning: %s requires preparation; obtain a session_key with workflow_manual or ferrule, then call %s/prepare.", name, s.runtimeNamespace())
	}
	if !found {
		return fmt.Sprintf("prepare_identity_required: %s requires a known session_key; call workflow_manual or ferrule to obtain one, or supply your session_key.", name), ""
	}
	baseline := prepareBaseline(name, snapshot.ck.TopLevelLead, snapshot.ck.ReadOnly) ||
		name == "mailbox.send" && opts.doInner && s.prepareReportingExempt(snapshot)
	var ledger prepareGateLedger
	ledgerLoaded := false
	if name == "fs.read" && !opts.callInner && !baseline {
		// Read U only to avoid filesystem probes for already admitted reads.
		// Neither U nor a ledger error decides admission before the narrow
		// exception; E and caller identity have already been checked above.
		ledger = s.prepareLedgerForGate(key, opts)
		ledgerLoaded = true
		if (ledger.err != nil || !slices.Contains(ledger.unlocked, name)) &&
			s.prepareSpillReadPath(opts.splitGuardArguments(args)["path"]) {
			if opts.prepareReadExempt != nil {
				*opts.prepareReadExempt = true
			}
			return "", ""
		}
	}
	if baseline {
		return "", ""
	}
	if !ledgerLoaded {
		ledger = s.prepareLedgerForGate(key, opts)
	}
	if ledger.err != nil {
		// Do not include the underlying decoder error: it can contain a key or
		// raw stored data, and cannot be repaired by unlocking this tool.
		return fmt.Sprintf("prepare_ledger_unavailable: cannot read preparation state for %s; restore session storage or revive the session.", name), ""
	}
	if slices.Contains(ledger.unlocked, name) {
		return "", ""
	}
	if mode == PrepareModeWarn || !ledger.confirmed {
		return "", fmt.Sprintf("prepare_warning: %s has not been prepared; call %s/prepare with an intent before using this tool.", name, s.runtimeNamespace())
	}
	if name == "fs.read" && !opts.callInner {
		return "prepare_locked: " + s.prepareSpillReadAdvice(), ""
	}
	return fmt.Sprintf("prepare_locked: %s is locked; call %s/prepare with an intent to unlock it first.", name, s.runtimeNamespace()), ""
}

func prepareBootstrapExempt(name string) bool {
	switch name {
	case bootstrapToolName, "workflow_manual", "workflow_state", "runtime.read":
		return true
	}
	return false
}

// These direct shapes are deterministic adapter reads. Model ws/do/ws/call
// calls never inherit the extra preload/status-band exemptions.
func prepareAdapterExempt(name string, args map[string]any, opts dispatchOptions) bool {
	if opts.doInner || opts.callInner {
		return false
	}
	only := func(keys ...string) bool {
		for key := range args {
			if !slices.Contains(keys, key) {
				return false
			}
		}
		return true
	}
	switch name {
	case dashboardIntakeTool, dashboardInboxDrainTool, "mailbox.recv", "mailbox.lookup_peers":
		return true
	case "config.get":
		if blankDoArgument(args["session_key"]) {
			return true
		}
		key, _ := args["key"].(string)
		return wsagent.PrepareAdapterConfigRead(key) && args["format"] == "json" &&
			only("session_key", "key", "format")
	case "playbook.read":
		name, ok := args["name"].(string)
		return ok && strings.TrimSpace(name) != "" && only("session_key", "name")
	case "todo.list":
		return args["mode"] == "full" && only("session_key", "mode")
	case "agenda.list":
		return only("session_key")
	}
	return false
}
