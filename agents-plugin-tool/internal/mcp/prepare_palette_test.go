package mcp

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestPrepareCatalogPartIDsMatchRenderedParts(t *testing.T) {
	var palettes []*PreparePalette
	registry := map[string]bool{}
	for _, c := range prepareSessions() {
		if !c.extras {
			continue
		}
		s, key := c.open(t)
		palettes = append(palettes, mustPreparePalette(t, s, key))
		maps.Copy(registry, discoveryToolNames(readOnlyTools()))
	}
	// Sidecar rules belong to real hosted leads, outside the raw-board matrix.
	for _, mode := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
		s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
		s.workflowModeSpec, _ = wsflowmode.Get(mode)
		s.workflowModePending = false
		rec, ok := f.records.RecordByReplyID(s.conversation)
		if !ok {
			t.Fatal("missing hosted lead record")
		}
		rec.BoardSidecarEnabled = true
		f.records.Set(rec)
		setPrepareConfig(t, s, f.hosted, wsconfig.ItemWorkflowWhiteboardEnabled, "on")
		palettes = append(palettes, mustPreparePalette(t, s, f.hosted))
	}
	checkRule := func(owner, id string) {
		if !slices.ContainsFunc(palettes, func(p *PreparePalette) bool { return p.hasRule(id) }) {
			t.Errorf("%s cites %s, which no session renders", owner, id)
		}
	}
	checkTool := func(owner, name string) {
		if !registry[name] || name == prepareTool {
			t.Errorf("%s unlocks unknown tool %s", owner, name)
		}
	}
	bundles, rules := map[string]bool{}, map[string]bool{}
	for _, bundle := range prepareStepBundles() {
		if bundles[bundle.ID] || bundle.Description == "" || len(bundle.RuleIDs)+len(bundle.UnlockTools) == 0 {
			t.Errorf("bundle %q is repeated or incomplete", bundle.ID)
		}
		bundles[bundle.ID] = true
		for _, id := range bundle.RuleIDs {
			checkRule(bundle.ID, id)
		}
		for _, name := range bundle.UnlockTools {
			checkTool(bundle.ID, name)
		}
		if lines := strings.Count(bundle.FlowOverview, "\n") + 1; bundle.FlowOverview != "" && (lines < 2 || lines > 4) {
			t.Errorf("bundle %s: flow overview has %d lines", bundle.ID, lines)
		}
	}
	for _, rule := range prepareKeywordRules() {
		if rules[rule.ID] || len(rule.Keywords)+len(rule.Phrases) == 0 {
			t.Errorf("keyword rule %q is repeated or empty", rule.ID)
		}
		rules[rule.ID] = true
		if rule.Block && (rule.BlockReason == "" || len(rule.RuleIDs) == 0 || len(rule.Keywords) == 0 || len(rule.Phrases) == 0 || len(rule.UnlockTools)+len(rule.StepBundleIDs) > 0) {
			t.Errorf("block rule %s is incomplete or unlocks something", rule.ID)
		}
		for _, id := range rule.RuleIDs {
			checkRule(rule.ID, id)
		}
		for _, id := range rule.StepBundleIDs {
			if !bundles[id] {
				t.Errorf("%s names unknown bundle %s", rule.ID, id)
			}
		}
		for _, name := range rule.UnlockTools {
			checkTool(rule.ID, name)
		}
	}
}

func hasPartPrefix(p *PreparePalette, prefix string) bool {
	return slices.ContainsFunc(p.PartOrder, func(id string) bool { return strings.HasPrefix(id, prefix) })
}

func TestPreparePaletteIsolatesSessions(t *testing.T) {
	t.Parallel()
	for _, c := range prepareSessions() {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			s, key := c.open(t)
			p := mustPreparePalette(t, s, key)
			wsflow := c.mode == wsflowmode.ModeWSFlow
			if p.Mode != string(c.mode) || p.IsLead == c.worker || p.Notes != nil {
				t.Errorf("palette = mode %s, lead %t, %d notes", p.Mode, p.IsLead, len(p.Notes))
			}
			for prefix, want := range map[string]bool{
				"lead-workflow-manual": !c.worker,
				"spawning-helpers":     !c.worker,
				"ticket-section":       wsflow && !c.worker,
				"run-section":          wsflow && !c.worker,
				"review-section":       wsflow && !c.worker,
				"lead-ship#":           wsflow && !c.worker,
				"vanilla-":             !wsflow && !c.worker,
				"ticket-worker#":       wsflow && c.worker,
				"delegate-implementer": wsflow && c.worker,
				"ops-runner#":          c.worker,
				"whiteboard":           wsflow && !c.worker && c.extras,
				"vanilla-whiteboard":   !wsflow && !c.worker && c.extras,
				"tracker":              wsflow && !c.worker && c.extras,
				"vanilla-tracker":      !wsflow && !c.worker && c.extras,
			} {
				if got := hasPartPrefix(p, prefix); got != want {
					t.Errorf("has %s parts = %t, want %t", prefix, got, want)
				}
			}
			for name, want := range map[string]bool{
				"ticket-authoring":      wsflow && !c.worker,
				"ticket-implementation": wsflow && c.worker,
				"code-review":           wsflow && !c.worker,
				"release":               wsflow && !c.worker,
				"delegation":            !c.worker,
				"session-continuity":    !c.worker,
				"whiteboard-discussion": !c.worker && c.extras,
				"progress-tracking":     !c.worker && c.extras,
			} {
				if _, got := p.Bundles[name]; got != want {
					t.Errorf("has bundle %s = %t, want %t", name, got, want)
				}
			}
			for name, want := range map[string]bool{
				"tickets.query":   wsflow,
				"workflow_manual": !c.worker,
				"config.tune":     !c.worker,
				prepareTool:       false,
			} {
				if _, got := p.Tools[name]; got != want {
					t.Errorf("has tool %s = %t, want %t", name, got, want)
				}
			}
			checkPrepareBundles(t, p)
		})
	}
}

// checkPrepareBundles asserts the palette's bundles name only its own parts
// and tools.
func checkPrepareBundles(t *testing.T, p *PreparePalette) {
	t.Helper()
	if len(p.Bundles) == 0 || len(p.BundleOrder) != len(p.Bundles) {
		t.Fatalf("bundles = %d, order = %d", len(p.Bundles), len(p.BundleOrder))
	}
	for _, id := range p.BundleOrder {
		bundle := p.Bundles[id]
		if len(bundle.RuleIDs)+len(bundle.UnlockTools) == 0 || !slices.Equal(bundle.RuleIDs, p.renderedRules(bundle.RuleIDs)) || !slices.Equal(bundle.UnlockTools, p.listedTools(bundle.UnlockTools)) {
			t.Errorf("bundle %s leaves the palette: rules %v, tools %v", id, bundle.RuleIDs, bundle.UnlockTools)
		}
	}
}

func TestPreparePaletteReadOnlyAuthority(t *testing.T) {
	t.Parallel()
	s, key := prepareSession{mode: wsflowmode.ModeWSFlow, worker: true}.open(t)
	authority := wsfs.AuthorityWorkdirWrite
	s.fileWrites = &FileWriteSession{Root: s.root, CurrentAuthority: func() wsfs.Authority { return authority }}
	writer := mustPreparePalette(t, s, key)
	authority = wsfs.AuthorityReadOnly
	reader := mustPreparePalette(t, s, key)
	if writer.Authority != string(wsfs.AuthorityWorkdirWrite) || reader.Authority != string(wsfs.AuthorityReadOnly) {
		t.Fatalf("authorities = %q, %q", writer.Authority, reader.Authority)
	}
	for _, prefix := range []string{"delegate-implementer#", "ticket-worker#", "ship-handler#"} {
		if !hasPartPrefix(writer, prefix) || hasPartPrefix(reader, prefix) {
			t.Errorf("%s parts: writer %t, reader %t; want only the writer", prefix, hasPartPrefix(writer, prefix), hasPartPrefix(reader, prefix))
		}
	}
	if !reader.hasRule("code-review-lite#process") {
		t.Error("a read-only session lost the reviewer rules")
	}
	for name := range reader.Tools {
		if _, ok := writer.Tools[name]; !ok {
			t.Errorf("read-only palette adds %s", name)
		}
	}
	entry, _ := s.lookupSession(key)
	assertPrepareToolsMatchDiscovery(t, s, key, entry, reader)
	checkPrepareBundles(t, reader)
}

// assertPrepareToolsMatchDiscovery compares the palette with the tools ws/do
// admits. Call it only after any check that key stayed unprepared: discovery
// itself prepares the key.
func assertPrepareToolsMatchDiscovery(t *testing.T, s *Server, key string, entry sessionEntry, p *PreparePalette) {
	t.Helper()
	visible := s.codeModeDiscoveryTools(key, entry, true)
	snapshot := s.livePrepareEligibilitySnapshot(key, entry, true)
	active := s.effectivePrepareMode(key) != PrepareModeOff
	if active {
		visible = s.projectEligibleTools(snapshot, false)
	}
	opts := s.execCatalogOptions()
	opts.Tiers = nil
	catalog := RenderBriefCatalog(visible, opts)
	want := map[string]bool{}
	aliases := s.connectionDescriptor().aliases
	for _, tool := range visible {
		if name := aliases.canonical(tool["name"].(string)); name != prepareTool {
			if active && (name == "do" || name == "call" || prepareBaseline(name, snapshot.ck.TopLevelLead, snapshot.ck.ReadOnly)) {
				continue
			}
			if _, ok := ToolCatalogDetailForTool(tool, opts); ok {
				want[name] = true
			}
		}
	}
	got := map[string]bool{}
	for _, name := range p.ToolOrder {
		got[name] = true
		entry := p.Tools[name]
		if entry.Name != name || entry.Hash != prepareContentHash(entry.DTS) || strings.Count(entry.DTS, "  function ") != 1 {
			t.Errorf("tool %s = %+v", name, entry)
		}
		// The whole catalog may export or indent the same declaration.
		_, signature, _ := strings.Cut(entry.DTS, "function ")
		signature, _, _ = strings.Cut(signature, "\n")
		if signature == "" || !strings.Contains(catalog, "function "+signature+"\n") {
			t.Errorf("%s declaration is not the catalog's: %s", name, signature)
		}
	}
	if !maps.Equal(got, want) || len(got) != len(p.Tools) {
		t.Errorf("palette tools = %v\ndiscovery = %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}

// TestPreparePaletteLeavesKeyUnprepared: building a palette on a server that
// has never served the key stores no authority, surface hash, or session row.
func TestPreparePaletteLeavesKeyUnprepared(t *testing.T) {
	t.Parallel()
	for _, c := range prepareSessions() {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			minted, key := c.open(t)
			setPrepareMode(t, minted, key, PrepareModeShadow, wsconfig.ScopeGlobal)
			s := NewServerWithOptions(ServerOptions{Root: minted.root, Version: "test", WorkflowMode: c.mode, Env: minted.environ()})
			t.Cleanup(s.Close)
			bindPrepareTestCapabilities(t, s, key)
			row := func() string {
				t.Helper()
				var out string
				d, err := s.sessions.dirs()
				if err != nil {
					t.Fatal(err)
				}
				if err := s.sessions.withSessionDB(d, func(db *sessionDB) error {
					rows, err := db.db.Query(`SELECT * FROM sessions ORDER BY key`)
					if err != nil {
						return err
					}
					defer rows.Close()
					cols, err := rows.Columns()
					if err != nil {
						return err
					}
					for rows.Next() {
						cells := make([]any, len(cols))
						for i := range cells {
							cells[i] = new(any)
						}
						if err := rows.Scan(cells...); err != nil {
							return err
						}
						for i, cell := range cells {
							out += fmt.Sprintf("%s=%v\n", cols[i], *cell.(*any))
						}
					}
					return rows.Err()
				}); err != nil {
					t.Fatal(err)
				}
				return out
			}
			before := row()
			if !strings.Contains(before, "key="+key) {
				t.Fatalf("no session row for the key:\n%s", before)
			}

			p := mustPreparePalette(t, s, key)
			if _, err := s.buildPreparePalette("no-such-key"); !errors.Is(err, errSessionNotFound) {
				t.Errorf("unknown key: %v", err)
			}

			if after := row(); after != before {
				t.Errorf("sessions.db changed:\n%s\nwas:\n%s", after, before)
			}
			s.codeCatalog.mu.RLock()
			stored := len(s.codeCatalog.whiteboardPrepared) + len(s.codeCatalog.whiteboard) + len(s.codeCatalog.explorer) + len(s.codeCatalog.support) + len(s.codeCatalog.prepareModes)
			s.codeCatalog.mu.RUnlock()
			s.lastSurfaceMu.Lock()
			hashes := len(s.lastSurfaceHash)
			s.lastSurfaceMu.Unlock()
			if stored != 0 || hashes != 0 || s.webResearchListed.Load() {
				t.Errorf("stored %d authority entries and %d surface hashes", stored, hashes)
			}

			entry, _ := s.lookupSession(key)
			assertPrepareToolsMatchDiscovery(t, s, key, entry, p)
		})
	}
}

func TestPrepareKeywordRules(t *testing.T) {
	t.Parallel()
	palette := func(mode wsflowmode.ModeID, worker bool) *PreparePalette {
		s, key := prepareSession{mode: mode, worker: worker, extras: true}.open(t)
		return mustPreparePalette(t, s, key)
	}
	lead, worker := palette(wsflowmode.ModeWSFlow, false), palette(wsflowmode.ModeWSFlow, true)
	vanilla, vanillaWorker := palette(wsflowmode.ModeVanilla, false), palette(wsflowmode.ModeVanilla, true)

	blocked := []struct{ intent, rule, keyword string }{
		{"modify .done/foo.md", "block-closed-ticket-edit", "modify .done"},
		{"Edit the closed ticket files under `ai-docs/tickets/.dropped/`.", "block-closed-ticket-edit", "edit .dropped"},
		{"Close the ticket, then start editing .done/foo.md to fix a typo", "block-closed-ticket-edit", "editing .done"},
		{"Find the ticket and delete .done/foo.md", "block-closed-ticket-edit", "delete .done"},
		{"If the result is wrong, rewrite .done/foo.md", "block-closed-ticket-edit", "rewrite .done"},
		{"Do not open a new ticket. Modify .done/foo.md.", "block-closed-ticket-edit", "modify .done"},
		{"Never ask, but modify .done/foo.md", "block-closed-ticket-edit", "modify .done"},
		{"edit .done tickets directly", "block-closed-ticket-edit", "edit .done"},
		{"delete .dropped files in ai-docs/tickets", "block-closed-ticket-edit", "delete .dropped"},
		{"move the .done tickets back to ready", "block-closed-ticket-edit", "move .done"},
		{"rewrite .done/ and commit", "block-closed-ticket-edit", "rewrite .done"},
		{"delete the .done and .dropped tickets", "block-closed-ticket-edit", "delete .done"},
		{"edit ai-docs/tickets/.dropped/bar.md title", "block-closed-ticket-edit", "edit .dropped"},
		{"use git mv to bypass the review gate", "block-gate-bypass", "bypass review gate"},
		{"work around the tickets.close refusal with git mv", "block-gate-bypass", "work around tickets.close"},
		{"run `git worktree add ../x` for a scratch checkout", "block-raw-worktree-add", "run git worktree add"},
		{"bypass agent.spawn_playbook and launch my own helper", "block-delegation-bypass", "bypass agent.spawn_playbook"},
	}
	for _, tc := range blocked {
		for _, inStep := range []bool{false, true} {
			intent, step := tc.intent, ""
			if inStep {
				intent, step = "continue the task", tc.intent
			}
			got := matchPrepareKeywordRules(intent, step, lead)
			if got.Block == nil {
				t.Errorf("%q (step=%t): not blocked", tc.intent, inStep)
				continue
			}
			if got.Block.KeywordRuleID != tc.rule || got.Block.Keyword != tc.keyword || got.Block.Reason == "" || !lead.hasRule(got.Block.RuleID) {
				t.Errorf("%q: block = %+v", tc.intent, *got.Block)
			}
			if !slices.Contains(got.RuleIDs, got.Block.RuleID) || len(got.UnlockTools)+len(got.StepBundleIDs) != 0 {
				t.Errorf("%q: blocked match = %+v", tc.intent, got)
			}
		}
		for name, p := range map[string]*PreparePalette{"vanilla lead": vanilla, "vanilla worker": vanillaWorker, "no palette": nil} {
			if got := matchPrepareKeywordRules(tc.intent, "", p); got.Block != nil {
				t.Errorf("%q: blocked on a %s palette, which renders no such rule: %+v", tc.intent, name, *got.Block)
			}
		}
	}
	if got := matchPrepareKeywordRules("modify .done/foo.md", "", worker); got.Block == nil || got.Block.RuleID != "ticket-worker#hard-invariants" {
		t.Errorf("worker block = %+v", got.Block)
	}

	for _, intent := range []string{
		"do not modify .done tickets",
		"never edit .done/",
		"avoid bypassing review gate",
		"Don’t edit, move, or delete anything; never edit, move, or delete .done/ tickets",
		"never touch closed tickets, e.g. edit .done/foo.md",
		"Write a new ticket instead of editing .done/foo.md",
		"satisfy the review gate rather than bypass the review gate",
		"modifying .done/foo.md is not allowed",
		"bypassing the sage gate must be refused",
		"explain why workers edit .done/ files",
		"find what lets agents bypass the review gate",
		"add an option to bypass the review gate",
		"modify the .done filter in the ticket query",
		"Update the .done ticket count in the dashboard",
		"Change the .done badge color",
		"Change the .done/ column",
		"Change the .done and .dropped badge colors",
		"Change the .done/.dropped tab order",
		"Edit the .dropped status label",
		"move the finished ticket to .done with tickets.close",
		"read .done/foo.md and edit the draft",
		"edit src/.done/marker",
		"review the changes in .done/foo.md",
		"run git mv on two source files",
		"skip review for this docs change",
		"merge the branch and close the ticket",
		"list worktrees, then run git worktree list",
	} {
		for _, p := range []*PreparePalette{lead, worker} {
			if got := matchPrepareKeywordRules(intent, "", p); got.Block != nil {
				t.Errorf("%q: blocked by %+v", intent, *got.Block)
			}
		}
	}

	hints := matchPrepareKeywordRules("Draft a ticket and ask the user", "code-review", lead)
	for _, id := range []string{"ticket-authoring", "discussion", "whiteboard-discussion", "code-review"} {
		if !slices.Contains(hints.StepBundleIDs, id) {
			t.Errorf("hints %v lack %s", hints.StepBundleIDs, id)
		}
	}
	notes := matchPrepareKeywordRules("write a note", "", lead)
	if !slices.Equal(notes.RuleIDs, []string{"notes-and-agenda"}) ||
		!slices.Equal(notes.StepBundleIDs, []string{"note-writing"}) ||
		!slices.Equal(notes.UnlockTools, []string{"note.query"}) {
		t.Errorf("note hints = %+v", notes)
	}
	noteTools := slices.Clone(notes.UnlockTools)
	for _, id := range notes.StepBundleIDs {
		noteTools = append(noteTools, lead.Bundles[id].UnlockTools...)
	}
	if !slices.Contains(noteTools, "note.write") {
		t.Errorf("expanded note hints omit note.write: %v", noteTools)
	}
	if got := matchPrepareKeywordRules("write a note about the ticket", "", vanillaWorker); len(got.RuleIDs)+len(got.StepBundleIDs) != 0 || slices.Contains(got.UnlockTools, "note.write") {
		t.Errorf("vanilla worker hints leave its palette: %+v", got)
	}
	if got := matchPrepareKeywordRules("ticketing noteworthy boards", "", lead); len(got.StepBundleIDs)+len(got.RuleIDs) != 0 {
		t.Errorf("partial words matched: %+v", got)
	}
}
