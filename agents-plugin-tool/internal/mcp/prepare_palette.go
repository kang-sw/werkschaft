package mcp

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// preparePlaybook is one workflow playbook whose rendered sections are
// selectable. Lead playbooks belong to sessions that can read the workflow
// manual, worker playbooks to spawned sessions; a writes playbook is left out
// under read-only authority. The playbook's own modes gate it further.
type preparePlaybook struct {
	name         string
	lead, writes bool
}

func preparePlaybooks() []preparePlaybook {
	return []preparePlaybook{
		{name: "lead-ship", lead: true, writes: true},
		{name: "lead-mockup", lead: true, writes: true},
		{name: "lead-tune", lead: true, writes: true},
		{name: delegateImplementerPlaybookName, writes: true},
		{name: "ticket-worker", writes: true},
		{name: "ticket-handler", writes: true},
		{name: "review-handler", writes: true},
		{name: "ship-handler", writes: true},
		{name: "prose-writer", writes: true},
		{name: "ops-runner"},
		{name: "code-review-lite"},
	}
}

// buildPreparePalette renders the rule parts, step bundles, and tools the
// session holding sessionKey may be offered, and indexes the notes it may see.
// It reads the session, its configuration, and the note stores only: it mints
// nothing, prepares no code-mode authority, and leaves the last surface hash
// alone. No part carries the session key.
func (s *Server) buildPreparePalette(sessionKey string) (*PreparePalette, error) {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		key = s.connectionSessionKey()
	}
	entry, found := s.lookupSession(key)
	if !found {
		return nil, fmt.Errorf("prepare: %w", errSessionNotFound)
	}
	p := &PreparePalette{
		Mode:         string(s.workflowMode().ID),
		IsLead:       entry.isTopLevelLead(),
		Authority:    s.prepareAuthority(),
		Parts:        map[string]PreparePart{},
		ParentChunks: map[string][]string{},
		Bundles:      map[string]PrepareStepBundle{},
		Tools:        map[string]PrepareToolEntry{},
	}
	snapshot := s.livePrepareEligibilitySnapshot(key, entry, true)
	// Inspection resolves configuration without retaining a prepare-mode memo.
	mode, _ := s.effectivePrepareModeFor(snapshot, s.resolvePrepareMode(key))
	active := mode != PrepareModeOff
	s.addPrepareTools(p, snapshot, active)
	_, readsManual := p.Tools["workflow_manual"]
	if active {
		// Rule visibility follows E, independently of the baseline subtraction.
		readsManual = s.sessionToolEligibility(snapshot, "workflow_manual").Eligible
	}
	if err := s.addPrepareParts(p, key, entry, readsManual); err != nil {
		return nil, err
	}
	for _, bundle := range prepareStepBundles() {
		bundle.RuleIDs = p.renderedRules(bundle.RuleIDs)
		bundle.UnlockTools = p.listedTools(bundle.UnlockTools)
		if len(bundle.RuleIDs) == 0 && (!active || len(bundle.UnlockTools) == 0) {
			continue
		}
		p.Bundles[bundle.ID] = bundle
		p.BundleOrder = append(p.BundleOrder, bundle.ID)
	}
	p.Notes = s.prepareNotes(key, entry, p.IsLead)
	return p, nil
}

// addPrepareTools projects live E minus the role baseline in active modes.
// The off path retains the legacy inner discovery projection.
func (s *Server) addPrepareTools(p *PreparePalette, snapshot prepareEligibilitySnapshot, active bool) {
	var visible []map[string]any
	if active {
		visible = s.projectEligibleTools(snapshot, false)
	} else {
		visible = s.codeModeVisibleTools(snapshot.key, snapshot.entry, snapshot.found, snapshot.ck, snapshot.sk)
	}
	opts := s.execCatalogOptions()
	opts.Tiers = nil
	aliases := s.connectionDescriptor().aliases
	for _, tool := range visible {
		name := aliases.canonical(tool["name"].(string))
		if name == prepareTool || active && (name == "do" || name == "call" || prepareBaseline(name, snapshot.ck.TopLevelLead, snapshot.ck.ReadOnly)) {
			continue
		}
		if _, ok := ToolCatalogDetailForTool(tool, opts); !ok {
			continue
		}
		dts := RenderBriefCatalog([]map[string]any{tool}, opts)
		if active && s.sessionToolEligibility(snapshot, name).DirectOnly {
			dts = "// [direct] After prepare unlock, call " + tool["name"].(string) + " directly at top level; never inside " + snapshot.ck.Namespace + "/do.\n" + dts
		}
		p.Tools[name] = PrepareToolEntry{Name: name, DTS: dts, Hash: prepareContentHash(dts)}
		p.ToolOrder = append(p.ToolOrder, name)
	}
}

// addPrepareParts renders the manual for a session that can load it, then the
// workflow playbooks of its role, mode, and authority.
func (s *Server) addPrepareParts(p *PreparePalette, key string, entry sessionEntry, readsManual bool) error {
	root, err := s.resolveRsrcRoot("")
	if err != nil {
		return fmt.Errorf("prepare: resolve rsrc root: %w", err)
	}
	if readsManual {
		opts, resolver := s.sessionConfigOptions(key), s.sessionResolver(key, builtinConfigDefaults())
		body, skeptical, err := s.renderManualBody(&preparePartCollector{}, root, key, entry.isTopLevelLead(), opts, &resolver)
		if err != nil {
			return fmt.Errorf("prepare: %w", err)
		}
		body, err = s.finishManualBody(body, key, entry.root, s.rootIsPlain(entry.root), skeptical, nil)
		if err != nil {
			return fmt.Errorf("prepare: %w", err)
		}
		for _, part := range splitCollectedParts(workflowManualPlaybookName, body) {
			p.addPart(part.id, part.text)
		}
	}
	readOnly := p.Authority == string(wsagent.PermissionReadOnly)
	for _, playbook := range preparePlaybooks() {
		if playbook.lead && !readsManual || !playbook.lead && p.IsLead || playbook.writes && readOnly {
			continue
		}
		body, ok, err := s.renderPreparePlaybook(root, key, playbook.name)
		if err != nil {
			return fmt.Errorf("prepare: render %s: %w", playbook.name, err)
		}
		if !ok {
			continue
		}
		for _, part := range splitPlaybookSections(playbook.name, body) {
			p.addPart(part.id, part.text)
		}
	}
	return nil
}

// renderPreparePlaybook renders name as its caller reads it. ok is false when
// the playbook does not serve the captured workflow mode.
func (s *Server) renderPreparePlaybook(root fs.FS, key, name string) (body string, ok bool, err error) {
	profile, err := s.callerPlaybookProfile(key)
	if err != nil {
		return "", false, err
	}
	loaded, err := wsrsrc.LoadFS(root, name, s.playbookHarness(), profile, nil)
	if err != nil {
		return "", false, err
	}
	if !slices.Contains(loaded.Meta.EffectiveModes(), string(s.workflowMode().ID)) {
		return "", false, nil
	}
	lookup, err := buildOverrideLookup(s, key)
	if err != nil {
		return "", false, err
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	lang, err := resolver.Get(key, wsconfig.ItemWorkflowLang)
	if err != nil {
		return "", false, err
	}
	body, _, err = printPlaybookForCaller(s, key, profile, root, name, nil, s.sessionConfigOptions(key), lang.Value, lookup)
	return body, err == nil, err
}

// prepareAuthority names the caller's effective write authority. A session
// that declares no level, such as a standalone lead, is unrestricted.
func (s *Server) prepareAuthority() string {
	if s.readOnlyAuthority() {
		return string(wsagent.PermissionReadOnly)
	}
	level := strings.TrimSpace(s.getenv(wsagent.EnvPermissionLevel))
	if s.fileWrites != nil {
		level = string(s.fileWrites.Authority)
		if s.fileWrites.CurrentAuthority != nil {
			level = string(s.fileWrites.CurrentAuthority())
		}
	}
	if level == "" {
		return string(wsagent.PermissionFull)
	}
	return level
}

// renderedRules keeps the ids this palette rendered, in order.
func (p *PreparePalette) renderedRules(ids []string) []string {
	return filterPrepareIDs(ids, p.hasRule)
}

// listedTools keeps the tools this palette lists, in order.
func (p *PreparePalette) listedTools(names []string) []string {
	return filterPrepareIDs(names, func(name string) bool {
		if p == nil {
			return false
		}
		_, ok := p.Tools[name]
		return ok
	})
}

// filterPrepareIDs returns a new slice of the distinct ids that keep admits.
func filterPrepareIDs(ids []string, keep func(string) bool) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if keep(id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
