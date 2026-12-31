package mcp

import (
	"fmt"
	"io"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// HostedRender is what a hosted lead's backend registration
// (wsagent.BackendRegistration) says about text the daemon renders for it:
// Harness, the harness its workflow manual renders under ("" for none), and
// PlaybookCommands, whether its sessions run without ws's plugin skills and
// reach ws only as the daemon's own server. ToolNameScheme and CallFallback
// keep its generated tool index identical to the connection's discovery.
// PreferNativeSubagent selects the native-first wording of the text the lead
// executes itself (nativeFirstTerminology).
type HostedRender struct {
	SessionRecords     *SessionRecordCaches
	Endpoint           wsdashboard.EndpointProvider
	RegistrationLookup func(string, string) (wsdashboard.Registration, bool)
	Version            string
	// InstalledCatalogHash is the catalog in the permanent launch prompt.
	InstalledCatalogHash string
	// CompactionRestoreToken names the compaction handoff a restore bundle is
	// rendered for, so that a retried send resets the prepare ledger once.
	// Empty resets it on every compaction render.
	CompactionRestoreToken string
	// Log receives render problems that do not fail the render; nil drops them.
	Log io.Writer
	// Worker retains the explicitly supplied worker profile during restore.
	Worker               bool
	Harness              string
	PlaybookCommands     bool
	PreferNativeSubagent bool
	// WorkflowMode is the rendered connection's trusted workflow-mode pin.
	// Empty (unpinned) renders always use the wsflow default: a synthetic
	// render never resolves the workspace's configured mode itself.
	WorkflowMode        wsflowmode.ModeID
	ResolveLeadSubagent func(cfg wsconfig.Options, reader wsconfig.SessionReader, wsKey string) wsagent.LeadSubagentPolicy
	ToolNameScheme      string
	CallFallback        bool
	DirectTools         []string
	Conversation        string
	// Transcript is the daemon's transcript host. With Conversation it lists
	// transcript.* in rendered catalogs as the hosted connection lists them.
	Transcript         TranscriptHost
	NativeReadsRemoved bool
	FileWrites         *wsfs.FileWriteSession
	ExecCutover        string
	// ApprovalStrategy is the trusted strategy derived for this launch.
	ApprovalStrategy wsagent.ApprovalStrategy
	// PrepareExposure supplies current launch or bound restore facts. Apply
	// only under effective enforce so legacy render bytes remain unchanged.
	PrepareExposure  *wsagent.WorkerToolExposure
	DashboardControl bool
	// WorkerForwards reports whether a worker launch will receive a forwarding
	// capability token (wsagent's mayHoldToken), so RenderWorkerToolCatalog
	// projects the worker's forwarding agent.* surface without receiving any
	// bearer secret.
	WorkerForwards bool
	Boards         *WhiteboardStores
	Records        AgentRecordReader
}

type emptyRecordReader struct{}

func (emptyRecordReader) RecordByReplyID(string) (wsagent.Record, bool) {
	return wsagent.Record{}, false
}

// hostedRenderServer is a throwaway server that renders for the hosted lead
// whose key is key as that lead's own connection would: env is the
// environment its ws-mcp serves under (the selected package's resource tree
// and policy) and root its project root. It serves no harness process, so
// it never adopts or validates a hosted session itself; release returns it.
func hostedRenderServer(env []string, root string, render HostedRender, key string, stripWorkerRestrictions ...bool) (*Server, func(), error) {
	stripWorker := len(stripWorkerRestrictions) > 0 && stripWorkerRestrictions[0]
	kept := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case envHostedSession, envHostedSessionKey, envHostedSessionRow, envHarnessPID, wsagent.EnvPiToken, wsagent.EnvPiEndpoint, wsagent.EnvAgentSessionKey, wsharnessenv.WorkerMarker, wsagent.EnvWorkflowMode:
			continue
		case envAllowedTools, wsagent.EnvPermissionLevel, envNoDashboard:
			if stripWorker {
				continue
			}
		}
		kept = append(kept, kv)
	}
	records := render.Records
	if records == nil {
		records = emptyRecordReader{}
	}
	// Match the caller connection's registry without granting the render server
	// the runner's spawning interface. Plain record readers keep builtin policy.
	backends, _ := records.(AgentBackendRegistry)
	callerBinding, _ := records.(CallerBindingReader)
	workflowMode := render.WorkflowMode
	if _, ok := wsflowmode.Get(workflowMode); !ok {
		// No explicit render pin: bind to the rendered session's
		// validated launch stamp when the record reader knows it, so
		// restore/start-state/catalog renders follow the mode the
		// launch actually installed. An unstamped or untrusted record
		// reads as the wsflow baseline (AppliedWorkflowMode), exactly
		// the legacy default this replaces. A launch-time manual
		// render passes its captured target explicitly instead.
		workflowMode = wsflowmode.ModeWSFlow
		replyID := render.Conversation
		if replyID == "" {
			replyID = wsmailbox.ReplyID(key)
		}
		if rec, found := records.RecordByReplyID(replyID); found {
			workflowMode = wsagent.AppliedWorkflowMode(rec)
		}
	}
	s := NewServerWithOptions(ServerOptions{WorkflowMode: workflowMode, Endpoint: render.Endpoint, RegistrationLookup: render.RegistrationLookup, SessionRecords: render.SessionRecords, Version: render.Version, Root: root, Env: kept, Harness: render.Harness, Conversation: render.Conversation, Transcript: render.Transcript, NativeReadsRemoved: render.NativeReadsRemoved, FileWrites: render.FileWrites, ExecCutover: render.ExecCutover, Diag: io.Discard, BoardOwner: render.Boards != nil, Boards: render.Boards, RecordReader: records, AgentBackends: backends, CallerBinding: callerBinding})
	// The harness is declared here, not detected: a name the detection list
	// does not know (agy) still selects the manual's overlay. leadRender
	// renders as the daemon-hosted connection, which lists the agent tools.
	var names []string
	for _, tool := range readOnlyTools() {
		names = append(names, tool["name"].(string))
	}
	aliases, err := buildToolAliasTable(render.ToolNameScheme, names)
	if err != nil {
		s.Close()
		return nil, nil, err
	}
	s.descriptor = connectionDescriptor{manualHarness: render.Harness, playbookCommands: render.PlaybookCommands, preferNativeSubagent: render.PreferNativeSubagent, resolveLeadSubagent: render.ResolveLeadSubagent, aliases: aliases, callFallback: render.CallFallback, directTools: render.DirectTools, leadRender: true}
	s.descriptorResolved = true
	if render.ExecCutover != "" {
		s.execCutover = render.ExecCutover
	}
	if render.WorkerForwards && !stripWorker {
		s.renderWorkerForwards = true
	}
	if render.DashboardControl {
		s.dashboardControlEffective = true
	} else if render.Records != nil {
		if rec, ok := render.Records.RecordByReplyID(wsmailbox.ReplyID(key)); ok && rec.Lead && rec.Parent == nil && rec.ClosedAt == "" {
			if isCompanionBodyRecord(rec) {
				// Tier-1 body: the guide subset only (tabs/dom/highlight/monitor).
				s.dashboardGuideEffective = true
			} else if rec.DashboardControlAccess || isCompanionWorkRecord(rec) {
				s.dashboardControlEffective = true
			}
		}
	}
	// Effective-mode evaluation primes the connection's forwarding latch.
	// Install all legacy facts first, including worker forwarding, before
	// either launch strategy or optional exposure evaluates effective mode.
	if exposure := render.PrepareExposure; exposure != nil {
		// Scratch is trusted launch/restore capability in every mode. Keep
		// legacy read/write/approval rendering until enforce is established.
		binding := wsfs.FileWriteSession{}
		if s.fileWrites != nil {
			binding = *s.fileWrites
		}
		binding.Scratch = wsfs.ScratchBinding{}
		if exposure.FileWrites != nil {
			binding.Scratch = exposure.FileWrites.Scratch
		}
		s.fileWrites = &binding
	}
	if (render.ApprovalStrategy != "" || render.PrepareExposure != nil) && s.effectivePrepareMode(key) == PrepareModeEnforce {
		s.approvalStrategy = func() string { return string(render.ApprovalStrategy) }
		if exposure := render.PrepareExposure; exposure != nil {
			s.fileWrites = exposure.FileWrites
			s.nativeReadsRemoved = exposure.NativeReadsRemoved
			s.execCutover = exposure.ExecCutover
			s.approvalStrategy = func() string { return string(exposure.ApprovalStrategy) }
		}
	}
	// A render may start the session-start tracker check (a background
	// fetch); the server is released once that settles, without holding up
	// the caller. The release is tracked so shutdown and test cleanup can
	// drain it (DrainBackground).
	release := func() {
		hostedRenderReleases.add()
		go func() {
			defer hostedRenderReleases.done()
			s.tracker.checks.Wait()
			s.Close()
		}()
	}
	if _, ok := s.sessions.lookup(key); !ok {
		release()
		return nil, nil, fmt.Errorf("session key %q has no record", key)
	}
	return s, release, nil
}

// RenderLeadManual renders a hosted lead's workflow manual for its system
// prompt. The daemon delivers the mutable session state in turn input.
func RenderLeadManual(env []string, root string, render HostedRender, key string) (string, error) {
	parts, err := RenderLeadManualParts(env, root, render, key)
	return parts.Static, err
}

// LeadManualParts separates permanent instructions from mutable lead context.
// Neither rendering nor discarding these parts consumes one-shot notices.
type LeadManualParts struct {
	Static, Volatile string
}

func RenderLeadManualParts(env []string, root string, render HostedRender, key string) (LeadManualParts, error) {
	s, release, err := hostedRenderServer(env, root, render, key, true)
	if err != nil {
		return LeadManualParts{}, fmt.Errorf("workflow manual: %w", err)
	}
	defer release()
	parts, err := s.renderWorkflowManualParts(map[string]any{"session_key": key}, false)
	if err != nil {
		return LeadManualParts{}, fmt.Errorf("workflow manual: %w", err)
	}
	// The launch-manual path runs once per top-level lead process launch.
	// Preserve its throttled tracker check even though notices commit later.
	if parts.trackerStart {
		s.startTrackerSessionCheck()
	}
	return LeadManualParts{Static: strings.TrimSpace(parts.static), Volatile: parts.volatile}, nil
}

// RenderWorkerToolCatalog renders the worker's allowlisted, authority-filtered
// catalog using the same package and backend environment as its connection.
func RenderWorkerToolCatalog(env []string, root string, render HostedRender, key string) (string, error) {
	s, release, err := hostedRenderServer(env, root, render, key)
	if err != nil {
		return "", fmt.Errorf("worker tool catalog: %w", err)
	}
	defer release()
	if !s.codeModeEnabledForKey(key) {
		return "", nil
	}
	entry, found := s.lookupSession(key)
	if s.suppressRenderedToolCatalog(key, entry) {
		return "", nil
	}
	s.prepareCodeModeAuthority(key, entry)
	block, _, _ := s.codeModeCatalog(key, entry, found)
	return block, nil
}

// Launch and restore must agree about whether executor guidance is callable.
func (s *Server) suppressRenderedToolCatalog(key string, entry sessionEntry) bool {
	_, explorer := s.boardExplorerFor(key, entry)
	_, sidecar := s.boardSidecarFor(key, entry)
	return s.codeModeBypassConnection() || s.codeModeBypassEntry(entry) || explorer || sidecar
}

// RenderHostedRestoreBundle reads the current split session state and renders
// the transient bundle used after native compaction and daemon restart.
func RenderHostedRestoreBundle(env []string, root string, render HostedRender, key, cause string, children []wsagent.AgentChild) (string, error) {
	s, release, err := hostedRenderServer(env, root, render, key, !render.Worker)
	if err != nil {
		return "", fmt.Errorf("restore bundle: %w", err)
	}
	defer release()
	rec, err := s.readStateForRestore(key, partAll)
	if err != nil {
		return "", fmt.Errorf("restore bundle: session key %q has no state", key)
	}
	if cause == string(wsagent.RestoreCompaction) {
		// The compacted context no longer holds the delivered rules. A restart
		// keeps the native context, so it keeps the ledger too.
		if render.Log != nil {
			s.diag = render.Log
		}
		s.resetPrepareLedgerOrWarn(key, render.CompactionRestoreToken)
	}
	opts := s.sessionStateOptions(key)
	if opts.boardReadTool == "" && (sessionEntry{scope: toolRole(rec.Scope), parent: rec.Parent}).isTopLevelLead() {
		knobResolver := s.sessionResolver(key, builtinConfigDefaults())
		if on, err := s.whiteboardEnabled(&knobResolver, key); err == nil {
			opts.whiteboardQuickCard = on
		}
	}
	var recentRecv []mailboxHistoryRecord
	totalRecv := 0
	if cause != "compaction" {
		recentRecv, totalRecv = recentRecvMailForRestore(s.getenv(wsstate.EnvCacheHome), key)
	}
	catalog := ""
	if s.codeModeEnabledForKey(key) {
		entry, found := s.lookupSession(key)
		if !found {
			entry = sessionEntry{root: rec.Root, scope: toolRole(rec.Scope), parent: rec.Parent, cwd: rec.HarnessCwd}
		}
		if !s.suppressRenderedToolCatalog(key, entry) {
			s.prepareCodeModeAuthority(key, entry)
			block, hash, surface := s.codeModeCatalog(key, entry, true)
			catalog = block
			if cause == "compaction" && render.InstalledCatalogHash != "" && render.InstalledCatalogHash == hash {
				catalog = fmt.Sprintf("<tool-catalog hash=%q status=\"current\"/>", hash)
			}
			s.setLastSurfaceHash(key, surface)
		}
	}
	standing := ""
	if (sessionEntry{scope: toolRole(rec.Scope), parent: rec.Parent}).isTopLevelLead() {
		standing = wscompact.EscapeFramingCloseTags(s.renderManualContext(key, rec, false).standingText())
	}
	recovery := ""
	if cause == string(wsagent.RestoreRestart) && s.effectivePrepareMode(key) == PrepareModeEnforce {
		recovery = s.namespaced("If preparation rules were lost during compaction before this restart, call {{ns}}/prepare with force_redeliver: true before continuing.")
	}
	return renderHostedRestore(key, cause, rec, children, opts, recentRecv, totalRecv, catalog, standing, recovery), nil
}

var restoreMailboxHistory = readMailboxHistory

func recentRecvMailForRestore(cacheHome, key string) ([]mailboxHistoryRecord, int) {
	records, err := restoreMailboxHistory(cacheHome, key)
	if err != nil {
		return nil, 0
	}
	var recent []mailboxHistoryRecord
	total := 0
	for _, r := range records {
		if r.Direction != mailboxHistoryRecv {
			continue
		}
		total++
		if len(recent) < restoreRecentMailMax {
			recent = append(recent, r)
		}
	}
	return recent, total
}

// RenderLeadPlaybook renders playbook name for the hosted lead whose key is
// key, as playbook.read returns it on that session's own connection
// (hostedRenderServer). The daemon sends it as the turn of the dashboard
// command that runs the playbook, so the session needs no read of its own.
func RenderLeadPlaybook(env []string, root string, render HostedRender, key, name string) (string, error) {
	s, release, err := hostedRenderServer(env, root, render, key)
	if err != nil {
		return "", fmt.Errorf("playbook %s: %w", name, err)
	}
	defer release()
	text, err := s.readPlaybook(name, key, nil)
	if err != nil {
		return "", fmt.Errorf("playbook %s: %w", name, err)
	}
	return strings.TrimSpace(text), nil
}

// HostedPlaybookCommands is the dashboard command list of a hosted lead
// without ws's plugin skills: one command per user-invocable lead skill of
// the package env selects (a skill shim whose preload block reads its own
// playbook, wsrsrc.PreloadCommands), described as the skill is. The
// workflow manual's own skill is left out: the lead's prompt already
// carries the manual.
func HostedPlaybookCommands(env []string) ([]wslive.SlashCommand, error) {
	namespace := ""
	for _, kv := range env {
		if name, value, ok := strings.Cut(kv, "="); ok && strings.EqualFold(name, envNamespace) {
			namespace = strings.TrimSpace(value)
		}
	}
	skills, err := wsrsrc.PackageSkills(namespace)
	if err != nil {
		return nil, err
	}
	found, err := wsrsrc.PreloadCommands(skills)
	if err != nil {
		return nil, err
	}
	out := make([]wslive.SlashCommand, 0, len(found))
	for _, cmd := range found {
		if cmd.Name == workflowManualPlaybookName {
			continue
		}
		out = append(out, wslive.SlashCommand{Name: cmd.Name, Description: cmd.Description})
	}
	return out, nil
}

// RenderWorkerDirectTools projects the worker allowlist through connection discovery.
// Nil preserves legacy exposure when Code Mode is disabled or bypassed.
func RenderWorkerDirectTools(env []string, root string, render HostedRender, key string, allowed []string) ([]string, error) {
	projection, err := RenderWorkerToolProjection(env, root, render, key, allowed)
	if allowed == nil && projection.DirectTools != nil {
		return []string{}, err
	}
	return projection.DirectTools, err
}

// RenderWorkerToolProjection resolves listing and prepare mode together, so
// backends can narrow static approvals without changing legacy exposure.
func RenderWorkerToolProjection(env []string, root string, render HostedRender, key string, allowed []string) (wsagent.WorkerToolProjection, error) {
	s, release, err := hostedRenderServer(env, root, render, key)
	if err != nil {
		return wsagent.WorkerToolProjection{}, err
	}
	defer release()
	result := wsagent.WorkerToolProjection{PrepareMode: s.effectivePrepareMode(key)}
	if !s.codeModeEnabledForKey(key) || s.codeModeBypassConnection() {
		return result, nil
	}
	entry, found := s.lookupSession(key)
	if s.codeModeBypassEntry(entry) {
		return result, nil
	}
	s.prepareCodeModeAuthority(key, entry)
	direct := []string{}
	visible := map[string]bool{}
	var listed []map[string]any
	if projection, enforce := s.prepareListingFor(key, entry, found); enforce {
		listed = projection.direct
		result.Narrowed = true
		if result.PrepareMode == PrepareModeEnforce {
			result.PrepareReporting = projection.ck.PrepareReporting
		}
		if !entry.isTopLevelLead() {
			catalog := ""
			if !s.suppressRenderedToolCatalog(key, entry) {
				catalog, _, _ = s.codeModeCatalog(key, entry, found)
			}
			result.ToolCatalog = &catalog
		}
	} else {
		listed = s.filterCodeModeTier0(s.connectionDescriptor(), s.filteredTools())
	}
	for _, tool := range listed {
		visible[s.connectionDescriptor().aliases.canonical(tool["name"].(string))] = true
	}
	if allowed == nil {
		for _, tool := range listed {
			direct = append(direct, s.connectionDescriptor().aliases.canonical(tool["name"].(string)))
		}
	}
	for _, name := range allowed {
		if visible[name] {
			direct = append(direct, name)
		}
	}
	result.DirectTools = direct
	return result, nil
}
