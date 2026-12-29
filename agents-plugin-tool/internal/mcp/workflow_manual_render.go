package mcp

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// manualRender keeps notice-free instructions separate from delivery-time context.
// Computing it never spends either one-shot notice; delivered acknowledges the text.
type manualRender struct {
	static, volatile string
	delivered        func()
	trackerStart     bool
}

func (r manualRender) text() string {
	if r.static == "" {
		return r.volatile + "\n"
	}
	text := workflowManualReadFullNotice + "\n\n" + r.static
	if r.volatile != "" {
		text += "\n\n" + r.volatile
	}
	return text + "\n"
}

func onceDelivered(effects ...func()) func() {
	return sync.OnceFunc(func() {
		for _, effect := range effects {
			if effect != nil {
				effect()
			}
		}
	})
}

func (s *Server) renderWorkflowManualParts(args map[string]any, includeSessionState bool) (manualRender, error) {
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	root, _ := args["root"].(string)
	root = strings.TrimSpace(root)

	// 1. Key absent — reject with a required-key error. Do not name the sentinel
	//    or ferrule in the error so no bootstrap hint leaks to keyless callers.
	if key == "" {
		return manualRender{}, fmt.Errorf("workflow_manual: a valid session_key is required")
	}

	// 1b. A hosted session is held to its daemon-minted key and its
	//     descendant sessions' keys (hostedDescendant): any other key - the
	//     FRESH sentinel, an unknown key, another lead's, a key a ferrule
	//     call minted under the hosted key - is refused before anything
	//     renders or mints.
	if _, err := s.resolveSession(sessionAccess{mode: sessionAccessManual, key: key}); err != nil {
		return manualRender{}, err
	}

	// 2. FAIL-LOUD up front, BEFORE rendering: a syntactically valid but
	//    unresolvable, non-sentinel key must NOT receive the manual body at all.
	//    Any unregistered key bypasses the lead-only keyed gate via lookup-miss,
	//    so a non-lead caller reaching this path must not read the manual (or
	//    anything in it that names the lead bootstrap surface). Return only a
	//    no-restore notice naming lead-revive (a skill, not the ferrule/sentinel
	//    surface). NEVER mint.
	parts := partKey
	if includeSessionState {
		parts = partAgenda | partTodos | partWhiteboard
	}
	rec, err := s.readStateForRestore(key, parts)
	if key != freshBootstrapKey && err != nil {
		if !errors.Is(err, errSessionNotFound) || errors.Is(err, errSessionUnreadable) {
			return manualRender{}, fmt.Errorf("workflow_manual: %w", err)
		}
		notice := fmt.Sprintf("## Session State\n(no restorable state for session key %q; this key resolves to no stored session record — do not assume prior agenda/todo. If you are the lead recovering after compaction, re-run lead-revive to restore your session.)", key)
		return manualRender{volatile: notice}, nil
	}

	// Render the manual body (FRESH + CONTINUE only) through the same pipeline as
	// playbook.read.
	rsrcRoot, err := s.resolveRsrcRoot("")
	if err != nil {
		return manualRender{}, fmt.Errorf("workflow_manual: resolve rsrc root: %w", err)
	}

	// FRESH with root canonicalizes before rendering so the whiteboard knob
	// below reads the committed repo scope at that root, as the keyed renders
	// do; a FRESH render has no session, and the sentinel resolves no root.
	var canonical string
	if key == freshBootstrapKey && root != "" {
		canonical, err = canonicalSetupRoot(s.gitRunner(), root)
		if err != nil {
			return manualRender{}, fmt.Errorf("workflow_manual: canonicalize root: %w", err)
		}
	}

	knobOpts := s.sessionConfigOptions(key)
	knobResolver := s.sessionResolver(key, builtinConfigDefaults())
	if canonical != "" {
		knobAdapter := sessionConfigAdapter{s: s.sessions}
		knobOpts.RepoRoot = canonical
		knobResolver = wsconfig.NewResolver(knobOpts, builtinConfigDefaults(), knobAdapter, knobAdapter)
	}
	// FRESH mints a parent-less lead; any other key is a top-level lead only
	// by its own record.
	topLevelLead := key == freshBootstrapKey || (sessionEntry{scope: toolRole(rec.Scope), parent: rec.Parent}).isTopLevelLead()
	manualRoot := rec.Root
	if canonical != "" {
		manualRoot = canonical
	}
	// The wsflow core parts do not replace vanilla or plain-folder manuals.
	coreManual := !s.vanillaManual() && !s.rootIsPlain(manualRoot) && s.effectivePrepareMode(key) == PrepareModeEnforce
	var body string
	var skepticalPosture bool
	if coreManual {
		body, skepticalPosture, err = s.renderLeadCoreBody(rsrcRoot, key, topLevelLead, knobOpts, &knobResolver)
	} else {
		body, skepticalPosture, err = s.renderManualBody(nil, rsrcRoot, key, topLevelLead, knobOpts, &knobResolver)
	}
	if err != nil {
		return manualRender{}, err
	}

	minted := false
	if key == freshBootstrapKey {
		if root == "" {
			// The rootless FRESH sentinel remains a bare, unkeyed manual.
			body = stripModeGatedRegion(body, true)
			if skepticalPosture {
				body = injectSkepticalPosture(body, s.vanillaManual())
			}
			return manualRender{static: body}, nil
		}
		// Validate committed profiles before minting, just as CONTINUE does.
		// The SW profiles are not gated or validated in vanilla.
		if s.workflowMode().IncludeSWBanners {
			if _, err := worktreeProfilesForManual(knobOpts); err != nil {
				return manualRender{}, err
			}
		}
		resolved, err := s.resolveSession(sessionAccess{mode: sessionAccessMint, scope: roleLead, root: canonical})
		if err != nil {
			return manualRender{}, err
		}
		key, minted = resolved.key, true
		rec = sessionRecord{sessionKeyRecord: sessionKeyRecord{Root: canonical, Scope: string(roleLead)}}
		s.rebindMailboxOwnerAtFerrule(key, "", roleLead, canonical)
	}

	plain := s.rootIsPlain(rec.Root)
	body, err = s.finishManualBody(body, key, rec.Root, plain, skepticalPosture, func(body string) string {
		body = injectSessionKeyLine(body, key)
		body += "\n\n## Session Key\n" + key
		if !includeSessionState && plain {
			if s.vanillaManual() {
				body += "\n\n" + projectModePlainShortLine
			} else {
				body += "\n\n" + projectModePlainLine
			}
		}
		return body
	}, coreManual)
	if err != nil {
		return manualRender{}, err
	}
	// FRESH-with-root historically returns no callable index. CONTINUE and
	// hosted launches retain their authority-filtered static catalog.
	if !minted {
		entry := sessionEntry{root: rec.Root, scope: toolRole(rec.Scope), parent: rec.Parent, cwd: rec.HarnessCwd}
		enabled := s.codeModeEnabledForKey(key)
		if enabled {
			if resolved, found := s.lookupSession(key); found {
				entry = resolved
			}
		}
		if enabled && !s.codeModeBypassEntry(entry) {
			s.prepareCodeModeAuthority(key, entry)
			block, _, surface := s.codeModeCatalog(key, entry, true)
			body += "\n\n" + block
			s.setLastSurfaceHash(key, surface)
		} else if s.connectionDescriptor().callFallback {
			body += "\n\n" + s.renderCallToolIndex(key, entry)
		}
	}
	context := s.renderManualContext(key, rec, true)
	state := ""
	if includeSessionState {
		state = s.withCollectionState(s.withProjectModeForMode(s.renderSessionStateFor(rec, key), plain), key)
	}
	return manualRender{
		static:       body,
		volatile:     context.withState(state),
		delivered:    context.delivered,
		trackerStart: rec.Root != "" && (sessionEntry{scope: toolRole(rec.Scope), parent: rec.Parent}).isTopLevelLead(),
	}, nil
}

// renderManualBody renders the manual through the playbook.read pipeline and
// its knob variants, without any key, mint, or session state. It also reports
// whether the caller's skeptical posture is on. parts, when non-nil, marks
// the manual's parts in the returned body (see preparePartCollector).
func (s *Server) renderManualBody(parts *preparePartCollector, rsrcRoot fs.FS, key string, topLevelLead bool, knobOpts wsconfig.Options, knobResolver *wsconfig.Resolver) (string, bool, error) {
	fail := func(err error) (string, bool, error) {
		return "", false, fmt.Errorf("workflow_manual: %w", err)
	}
	overrideLookup, err := buildOverrideLookupForOptions(s, key, knobOpts)
	if err != nil {
		return fail(err)
	}
	// Resolve workflow.lang and workflow.skeptical_posture for rendering.
	workflowLang, err := knobResolver.Get(key, wsconfig.ItemWorkflowLang)
	if err != nil {
		return fail(err)
	}
	skeptical, _ := knobResolver.Get(key, wsconfig.ItemWorkflowSkepticalPosture)

	// Only a top-level lead selects a profile (callerPlaybookProfile).
	profile := ""
	if topLevelLead {
		if profile, err = s.resolvedPlaybookProfile(knobResolver, key); err != nil {
			return fail(err)
		}
	}
	body, _, err := printPlaybookCollected(s, parts, key, profile, rsrcRoot, workflowManualPlaybookName, nil, knobOpts, workflowLang.Value, overrideLookup)
	if err != nil {
		return "", false, fmt.Errorf("workflow_manual: render playbook: %w", err)
	}
	whiteboardOn, err := s.whiteboardEnabled(knobResolver, key)
	if err != nil {
		return fail(err)
	}
	trackerOn, err := s.trackerEnabled(knobResolver, key)
	if err != nil {
		return fail(err)
	}
	// The whiteboard and the tracker are top-level-lead channels: callTool
	// refuses their tools for any other key, so a spawned key (lead scope
	// with a parent, or a leaf) reads the knob-off manual.
	if !topLevelLead {
		whiteboardOn, trackerOn = false, false
	}
	body, err = applyKnobVariantsCollected(s, parts, rsrcRoot, workflowManualPlaybookName, body, whiteboardOn, trackerOn, key, knobOpts)
	if err != nil {
		return fail(err)
	}
	return body, skeptical.Value != "off", nil // builtin default is "on"
}

// finishManualBody applies the root- and session-dependent edits of a keyed
// manual. addKey, when set, places the session key text between the worktree
// profiles and the evidence posture; ws/prepare passes nil so the key never
// enters a rule part.
func (s *Server) finishManualBody(body, key, root string, plain, skepticalPosture bool, addKey func(string) string, coreManual ...bool) (string, error) {
	body = stripModeGatedRegion(body, false)
	if root != "" && s.workflowMode().IncludeSWBanners {
		profilesBlock, err := worktreeProfilesForManual(s.sessionConfigOptions(key))
		if err != nil {
			return "", err
		}
		body = injectWorktreeProfiles(body, profilesBlock)
	}
	if addKey != nil {
		body = addKey(body)
	}
	if skepticalPosture {
		body = injectSkepticalPosture(body, s.vanillaManual())
	}
	if root != "" && !plain && s.workflowMode().IncludeSWBanners && wsstate.NewManager(s.stateOptions()).ParallelWorktreeModeFresh(root) {
		if len(coreManual) > 0 && coreManual[0] {
			body = s.injectParallelCoreDirective(body)
		} else {
			body = s.injectParallelWorktreeDirective(body)
		}
	}
	return body, nil
}

// manualContext preserves the banner injection order while also retaining a
// standing projection for restores. Notes remain the final standalone section,
// so workflow_state equals workflow_manual's Session State suffix.
type manualContext struct {
	banners, standing, notes string
	delivered                func()
}

func (c manualContext) withState(state string) string {
	tail := c.notes
	if state != "" {
		tail = state + "\n\n" + tail
	}
	if c.banners != "" {
		tail = c.banners + "\n\n" + tail
	}
	return tail
}

func (c manualContext) standingText() string {
	if c.standing == "" {
		return c.notes
	}
	return c.standing + "\n\n" + c.notes
}

func (s *Server) renderManualContext(key string, rec sessionRecord, oneShots bool) manualContext {
	notes := computeNotesBlock(rec.Root, s.configOptions(), s.stateOptions())
	context := manualContext{notes: notes.Text}
	if rec.Root == "" {
		return context
	}
	var effects []func()
	prepend := func(text string, standing bool) {
		context.banners = strings.TrimRight(injectBootstrapStalenessWarning(context.banners, text), "\n")
		if standing {
			context.standing = strings.TrimRight(injectBootstrapStalenessWarning(context.standing, text), "\n")
		}
	}
	spec := s.workflowMode()
	plain := s.rootIsPlain(rec.Root)
	topLead := (sessionEntry{scope: toolRole(rec.Scope), parent: rec.Parent}).isTopLevelLead()
	if spec.IncludeSWBanners {
		if skillsRoot, err := s.skillsRoot(); err == nil {
			adapter := sessionConfigAdapter{s: s.sessions}
			resolver := wsconfig.NewResolver(s.configOptions(), builtinConfigDefaults(), adapter, adapter)
			prepend(bootstrapStalenessWarning(rec.Root, skillsRoot, &resolver, key), true)
		}
		if rec.Parent == "" && !plain {
			prepend(occupiedRootAnnouncement(s.gitRunner(), rec.Root), true)
		}
	}
	prepend(mailboxAddressAnnouncement(s, key, rec.Root), true)
	if oneShots && topLead {
		text, commit := notesCleanupWarning(s.gitRunner(), rec.Root, notes, notesCleanupNow())
		prepend(text, false)
		effects = append(effects, commit)
	}
	prepend(computeManualsForVariant(rec.Root, plain, s.vanillaManual()), true)
	if spec.IncludeSWBanners && !plain {
		prepend(s.reviewWatermarkNudge(rec.Root, key), true)
		if oneShots && !rec.ReviewTrackNudgeShown {
			if nudge := reviewTrackNudge(rec.Root); nudge != "" {
				prepend(nudge, false)
				// Capture the store, which outlives the throwaway render server.
				sessions := s.sessions
				effects = append(effects, func() { _ = sessions.setReviewTrackNudgeShown(key) })
			}
		}
	}
	context.delivered = onceDelivered(effects...)
	return context
}
