package mcp

import (
	"slices"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// The connection latches only its narrowing decision. Display copies never
// grant call authority. The bounded auxiliary cache separates role and authority shapes.
type prepareListingState struct {
	mu            sync.Mutex
	resolved      bool
	harness       string
	enforce       bool
	connection    *prepareListingProjection
	connectionKey string
	projections   map[string]prepareListingProjection
	order         []string
}

type prepareListingProjection struct {
	ck                      codeCatalogKey
	sk                      codeSurfaceKey
	direct, catalog         []map[string]any
	directNames, directOnly map[string]bool
}

func (s *Server) prepareListingFor(key string, entry sessionEntry, found bool) (prepareListingProjection, bool) {
	state := &s.prepareListing
	state.mu.Lock()
	defer state.mu.Unlock()
	harness := s.playbookHarness()
	if !state.resolved || state.harness == "" && harness != "" {
		// The daemon supplies its descriptor after NewServer returns.
		// Never resolve this inside initCodeModeConnection (it would recurse).
		state.enforce = s.effectivePrepareMode(key) == PrepareModeEnforce
		state.resolved, state.harness = true, harness
		state.connection = nil
		state.projections, state.order = nil, nil
	}
	if !state.enforce {
		return prepareListingProjection{}, false
	}
	// A latched display projection cannot restore missing live capabilities.
	snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
	if s.prepareCapabilityDiagnostic(snapshot) != "" {
		return prepareListingProjection{}, false
	}
	own := key == s.connectionSessionKey()
	if own && state.connection != nil && state.connectionKey == key {
		return *state.connection, true
	}
	// Shared keyed renders may inspect an isolated helper after a lead. Its
	// proven profile preserves the helper's preexisting narrow workflow.
	if s.prepareExemptConnection(snapshot) || s.codeModeBypassConnection() || s.codeModeBypassEntry(snapshot.entry) {
		return prepareListingProjection{}, false
	}
	// This connection already latched enforce. Auxiliary renders have no
	// pinned identity, so project their static surface with prepare present
	// even after the live mode turns off. Never change the live snapshot path.
	snapshot.ck.PrepareEnabled, snapshot.sk.PrepareEnabled = true, true
	directSnapshot := s.directPrepareEligibilitySnapshot(snapshot)
	projection := prepareListingProjection{
		ck: snapshot.ck, sk: snapshot.sk,
		directNames: map[string]bool{}, directOnly: map[string]bool{},
	}
	projection.ck.PrepareListing = true
	reporting := s.prepareReportingExempt(snapshot)
	projection.ck.PrepareReporting = reporting
	catalogNames := map[string]bool{}
	for _, tool := range s.projectEligibleTools(snapshot, false) {
		name := s.connectionDescriptor().aliases.canonical(tool["name"].(string))
		eligibility := s.sessionToolEligibility(snapshot, name)
		listed := prepareBaseline(name, snapshot.ck.TopLevelLead, snapshot.ck.ReadOnly) || eligibility.DirectOnly
		if listed && s.sessionToolEligibility(directSnapshot, name).Eligible {
			projection.direct = append(projection.direct, tool)
			projection.directNames[name] = true
			projection.directOnly[name] = eligibility.DirectOnly
		}
		if listed && name != "do" || name == "mailbox.send" && reporting {
			projection.catalog = append(projection.catalog, tool)
			catalogNames[name] = true
		}
	}
	// Auxiliary renders share only identical B/D/reporting/authority shapes.
	// Identity strings are not retained; E was evaluated for this caller first.
	shape := stableCodeModeKey(map[string]any{
		"role": snapshot.ck.Role, "lead": snapshot.ck.TopLevelLead,
		"read_only": snapshot.ck.ReadOnly, "immutable": snapshot.ck.ImmutableReadOnly,
		"namespace": snapshot.ck.Namespace, "aliases": snapshot.ck.AliasKey,
		"allowed": snapshot.ck.ExplicitAllowedKey, "workflow": snapshot.ck.WorkflowMode,
		"direct": projection.directNames, "direct_only": projection.directOnly,
		"catalog": catalogNames, "reporting": reporting,
	})
	// Inner-only reads and their direct counterparts can have identical
	// capability keys. Keep the catalog cache separated by projected shape too.
	projection.ck.PrepareListingShape = shape
	projection.sk.AuthorityKey = stableCodeModeKey(projection.ck)
	if own {
		// The live connection's emitted surface cannot be evicted by an
		// arbitrary number of unrelated keyed renders.
		state.connection, state.connectionKey = &projection, key
		return projection, true
	}
	if previous, ok := state.projections[shape]; ok {
		return previous, true
	}
	if state.projections == nil {
		state.projections = map[string]prepareListingProjection{}
	}
	// Static renders normally use one identity. Bound retained display copies
	// on shared render servers, without retaining session/ledger authority.
	const maxPrepareListingProjections = 64
	if len(state.order) == maxPrepareListingProjections {
		delete(state.projections, state.order[0])
		state.order = state.order[1:]
	}
	state.projections[shape] = projection
	state.order = append(state.order, shape)
	return projection, true
}

func (s *Server) connectionPrepareListing() (prepareListingProjection, bool) {
	// Legacy per-tool classifiers do not need an identity read after the bit
	// resolved false. Active listing consumers resolve their snapshot once.
	s.prepareListing.mu.Lock()
	legacy := s.prepareListing.resolved && !s.prepareListing.enforce &&
		(s.prepareListing.harness != "" || s.playbookHarness() == "")
	s.prepareListing.mu.Unlock()
	if legacy {
		return prepareListingProjection{}, false
	}
	key, entry, found := s.connectionSessionEntry()
	return s.prepareListingFor(key, entry, found)
}

// prepareReportingExempt is shared by catalog inclusion and the unlock gate.
// snapshot.key/entry/found must be the caller's already resolved identity.
// A runner parent or authoritative session parent establishes lineage; a tool
// allowlist or a supplied key alone never creates a reporting relationship.
func (s *Server) prepareReportingExempt(snapshot prepareEligibilitySnapshot) bool {
	if !snapshot.found || !s.sessionToolEligibility(snapshot, "mailbox.send").Eligible {
		return false
	}
	nativeReporting := func() bool {
		if snapshot.entry.parent == "" || s.hostedSessionKey() != "" {
			return false
		}
		_, found := s.lookupSession(snapshot.entry.parent)
		stem := s.callerPlaybookStem(snapshot.key, wsagent.Record{}, false)
		return found && s.preparePlaybookMailbox(stem, s.playbookHarness())
	}
	// Ordinary native renders have no runner record. Avoid starting a daemon
	// lookup to establish lineage already proven by the session store.
	if s.agentRecordReader() == nil && s.hostedSessionKey() == "" {
		return nativeReporting()
	}
	rec, ok, err := s.callerRecord(snapshot.key)
	if err != nil {
		return false
	}
	if !ok {
		return nativeReporting()
	}
	if snapshot.ck.TopLevelLead || rec.Parent == nil || strings.TrimSpace(rec.Parent.ReplyID) == "" {
		return false
	}
	profile := rec.ResolvedDefinition
	if profile == nil {
		resolved, err := wsagent.ResolveProfile(s.configOptions(), rec.Root, rec.Profile, s.agentBackends()...)
		if err != nil {
			return false
		}
		profile = &resolved.Definition
	}
	if !slices.Contains(profile.WSTools, "mailbox.send") {
		return false
	}
	return s.preparePlaybookMailbox(s.callerPlaybookStem(snapshot.key, rec, true), rec.Backend)
}

// Only reporting requests consult resource metadata. Neither a profile name
// nor a valid parent can override a playbook's explicit mailbox opt-out.
// Load no includes: this decision needs verified metadata and the base body.
// rec.Backend selects the harness, while rec.Profile selects the runner
// definition. Worker playbook resources always use the base resource profile.
func (s *Server) preparePlaybookMailbox(stem, harness string) bool {
	if stem == "" {
		return true
	}
	root, err := s.resolveRsrcRoot("")
	if err != nil {
		return false
	}
	playbook, err := wsrsrc.LoadPartsFS(root, stem, harness, "", nil, []string{}, nil)
	return err == nil && playbook.Meta.Mailbox &&
		!slices.Contains(strings.Split(playbook.Body, "\n"), wsagent.PlaybookNoMailboxMarker)
}

const prepareDocLockMarker = "[locked — call ws/prepare]"

// Read U once per request, outside tool iteration and catalog locks. Ledger
// errors reveal no schemas; dispatch owns their call refusal.
func (s *Server) prepareDocLocks(snapshot prepareEligibilitySnapshot) map[string]bool {
	ledger, _, err := s.sessions.loadPrepareLedger(snapshot.key)
	unlocked := map[string]bool{}
	if err == nil {
		for _, name := range ledger.UnlockedTools {
			unlocked[s.canonicalInnerToolName(name)] = true
		}
	}
	reporting := s.prepareReportingExempt(snapshot)
	locked := map[string]bool{}
	for _, tool := range readOnlyTools() {
		name := tool["name"].(string)
		if s.sessionToolEligibility(snapshot, name).Eligible &&
			!prepareBaseline(name, snapshot.ck.TopLevelLead, snapshot.ck.ReadOnly) &&
			!(name == "mailbox.send" && reporting) && !unlocked[name] {
			locked[name] = true
		}
	}
	return locked
}

func (s *Server) renderPrepareListingCatalog(projection prepareListingProjection) string {
	var inner []map[string]any
	opts := s.execCatalogOptions()
	opts.Include = map[string]bool{}
	for _, tool := range projection.catalog {
		name := s.connectionDescriptor().aliases.canonical(tool["name"].(string))
		if projection.directOnly[name] {
			// D is a direct route, never a ws/do declaration.
			continue
		}
		opts.Include[name] = true
		inner = append(inner, tool)
	}
	return RenderBriefCatalog(inner, opts)
}

func (s *Server) renderPrepareDirectIndex(projection prepareListingProjection) string {
	var b strings.Builder
	for _, tool := range projection.catalog {
		name := s.connectionDescriptor().aliases.canonical(tool["name"].(string))
		if projection.directOnly[name] {
			meta, _ := ToolCatalogMetadata(name)
			b.WriteString("\n" + tool["name"].(string) + " [direct] — " +
				catalogText(meta.Brief, s.execCatalogOptions()))
		}
	}
	return b.String()
}
