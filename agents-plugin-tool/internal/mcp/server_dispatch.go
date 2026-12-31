package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsdoc"
)

// companionPackAuthoringGuideStem is the infra.read stem of the pack authoring
// guide, which the dashboard package embeds instead of the rsrc tree.
const companionPackAuthoringGuideStem = "companion-pack-authoring-guide"

func (s *Server) callTool(ctx context.Context, req request) response {
	if s.callTracker == nil {
		return s.callToolInternal(ctx, req, dispatchOptions{})
	}
	tracked := s.callTracker.begin(len(req.Params))
	defer tracked.end()
	resp := s.callToolInternal(ctx, req, dispatchOptions{tracked: tracked})
	tracked.setResponse(resp)
	return resp
}

type dispatchOptions struct {
	// fsPipeAdmitted carries only this dispatch's uncached config verdict.
	fsPipeAdmitted bool
	// preflight traverses the authoritative gates without execution hooks.
	preflight         bool
	doInner           bool
	curlAuditSeq      uint64
	callInner         bool
	suppressPiggyback bool
	inner             *wsdo.CallRequest
	doCall            *doCallState
	// callerKey preserves ws/do's original identity across transport-only
	// fs.write/fs.edit argument stripping. It never changes handler arguments.
	callerKey string
	// prepareReadExempt is an invocation-local output of prepareGate. Only a
	// read admitted by its path exception needs a fresh handler-time proof.
	prepareReadExempt *bool
	// splitGuardArgs, when non-nil, is the typed guard-only argument view
	// for ws/do static preflight. It may hold doUnknown sentinels for
	// statically named or dynamically-omitted guard keys; it travels
	// in-process only, is never serialized, and is never reconstructed
	// from JSON. Normal preflight auth/schema gates keep seeing
	// params.Arguments (the true partial shape, no injected keys); only
	// the split-base guard and prepare spill-read proof read this view.
	splitGuardArgs map[string]any
	// strictArgSchema, when non-nil, is set only at the ws/do
	// strictDoArguments failure point in callToolInternal. It is an
	// explicit per-call output signal: callers must not infer it by
	// parsing refusal text, and policy refusals never set it.
	strictArgSchema **wsdo.InputSchema
	// tracked, when non-nil, is the outer call's tracker handle.
	tracked *trackedCall
}

// splitGuardArguments returns the typed guard view when one was supplied
// (ws/do static preflight), otherwise the dispatch arguments themselves.
func (opts dispatchOptions) splitGuardArguments(fallback map[string]any) map[string]any {
	if opts.splitGuardArgs != nil {
		return opts.splitGuardArgs
	}
	return fallback
}

// splitGuardView returns the argument view the split-base guard reads. On
// the direct and ws/call boundaries (a callInner re-entry carries no guard
// view and is not doInner) a malformed non-string at an effective-omission
// key is normalized for the guard only (splitBaseDirectGuardArguments); the
// handler still sees the caller's exact arguments. ws/do runtime and
// preflight views are returned untouched, preserving strict ws/do
// validation and doUnknown deferral.
func (opts dispatchOptions) splitGuardView(tool string, fallback map[string]any) map[string]any {
	view := opts.splitGuardArguments(fallback)
	if opts.doInner || opts.splitGuardArgs != nil {
		return view
	}
	return splitBaseDirectGuardArguments(tool, view)
}

// preDispatchCheck never observes/registers a harness, asks for approval,
// consumes burst budget, nudges a dashboard, or invokes a handler. The caller
// supplies a cloned argument map because hosted key resolution may fill it.
func (s *Server) preDispatchCheck(ctx context.Context, req request) response {
	return s.preDispatchCheckWithGuard(ctx, req, nil)
}

// preDispatchCheckWithGuard is preDispatchCheck plus the typed argument
// guard view for ws/do static preflight. The guard view is carried
// in-process through dispatchOptions and never enters req.Params, so a
// doUnknown sentinel survives intact instead of being erased by JSON into
// an empty object the guards would read as a malformed literal.
func (s *Server) preDispatchCheckWithGuard(ctx context.Context, req request, guardArgs map[string]any) response {
	return s.preDispatchCheckForCaller(ctx, req, guardArgs, nil)
}

func (s *Server) preDispatchCheckForCaller(ctx context.Context, req request, guardArgs map[string]any, state *doCallState) response {
	return s.callToolInternal(ctx, req, dispatchOptions{preflight: true, doInner: true, suppressPiggyback: true, splitGuardArgs: guardArgs, doCall: state})
}

// workerMCPAdmissionKey carries an outermost dispatch's admission to
// its nested ws/do and ws/call re-entries through ctx. The marker names
// the exact server, binding pointer, and conversation admitted, so a
// nested delivery riding it never double-admits, while a nested
// delivery arriving without it admits fresh below.
type workerMCPAdmissionKey struct{}

type workerMCPAdmission struct {
	server       *Server
	binding      *wsdashboard.WorkerMCPBinding
	conversation string
}

// workerMCPAdmitted reports whether ctx already carries this server's
// admission for its current binding and conversation.
func (s *Server) workerMCPAdmitted(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	binding := s.workerMCP
	if binding == nil || binding.Admit == nil || s.conversation == "" {
		return false
	}
	adm, ok := ctx.Value(workerMCPAdmissionKey{}).(*workerMCPAdmission)
	return ok && adm.server == s && adm.binding == binding && adm.conversation == s.conversation
}

// admitWorkerMCP joins one outermost tools/call dispatch to the
// token-resolved worker binding before any gate or handler can produce
// a side effect. A nested ws/do or ws/call re-entry rides the outer
// call's admission only when ctx carries its marker (see
// workerMCPAdmitted); without one it admits here, so no side-effecting
// delivery bypasses the gate merely by arriving nested. Preflight
// checks never execute handlers, so they never admit. The release is
// deferred through the whole dispatch, so a call whose client
// disconnected mid-flight stays admitted (or stays refused) until its
// handler completes. A nil binding admits freely (ordinary behavior);
// a binding without Admit, an empty bound conversation, or a nil
// release refuses.
func (s *Server) admitWorkerMCP() (release func(), admitted bool) {
	binding := s.workerMCP
	if binding == nil {
		return func() {}, true
	}
	if binding.Admit == nil || s.conversation == "" {
		return nil, false
	}
	if release = binding.Admit(s.conversation); release == nil {
		return nil, false
	}
	return release, true
}

// callToolInternal is the single gate sequence for direct calls and ws/do's
// static and dynamic checks. Execution hooks are explicitly excluded in
// preflight mode; do not add policy gates in a second script-only dispatcher.
// Retained name check: old MCP tool names remain callable through 0.52 (TestRetiredPiExecutionToolsAreHiddenAndRefuse).
func (s *Server) callToolInternal(ctx context.Context, req request, opts dispatchOptions) (resp response) {
	prepareReadExempt := false
	opts.prepareReadExempt = &prepareReadExempt
	if !opts.preflight && !s.workerMCPAdmitted(ctx) {
		release, admitted := s.admitWorkerMCP()
		if !admitted {
			return toolErrorTextResponse(req.ID, "session parked: tool calls are unavailable")
		}
		defer release()
		if s.workerMCP != nil && ctx != nil {
			ctx = context.WithValue(ctx, workerMCPAdmissionKey{}, &workerMCPAdmission{
				server: s, binding: s.workerMCP, conversation: s.conversation,
			})
		}
	}
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
		Meta      map[string]any `json:"_meta"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResponse(req.ID, -32602, "invalid params")
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}
	// A host that cannot take dotted tool names calls the alias its tool
	// list showed; everything below sees the canonical name. It maps before
	// the key rule, which reads the tool's schema by canonical name.
	descriptor, err := s.connectionDescriptorWithError()
	if err != nil {
		return toolTextResponse(req.ID, "", err)
	}
	params.Name = descriptor.aliases.canonical(params.Name)
	if opts.doInner || opts.callInner {
		params.Name = s.canonicalInnerToolName(params.Name)
	}
	opts.tracked.setToolName(params.Name)
	if isCurlTool(params.Name) && !opts.preflight {
		name, finish := params.Name, func() {}
		if name == curlTool {
			ctx, finish = s.beginCurlAudit(ctx, req.ID, params.Meta, opts)
		}
		defer func() {
			finish()
			if (resp.Error != nil || responseIsError(resp)) && !json.Valid([]byte(doResponseText(resp))) {
				resp = curlErrorResponse(req.ID, name, doResponseText(resp))
			}
		}()
	}
	// Workflow-mode gate: the name is canonical by now (direct alias,
	// ws/do path, or ws/call inner spelling), so one check covers direct
	// dispatch, ws/do static preflight and runtime, and ws/call. It runs
	// before every other policy so a hidden tool always gets the
	// mode-specific refusal, and before any handler can mutate.
	if refusal := s.workflowModeRefusal(params.Name); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if refusal := s.routerExploreRefusal(params.Name, params.Arguments); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	// The canonical name covers direct calls, ws/do (static and runtime) and
	// ws/call; refuse before any forwarding or handler side effect. A ws/call
	// schema lookup never re-enters with the inner name, so it stays open.
	if refusal := s.nestedWorkerRefusal(params.Name); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if s.routerExplore {
		opts.suppressPiggyback = true
	}
	webResearchAllowed := s.webResearchTools()
	if opts.doInner {
		if toolInputSchema(params.Name) == nil {
			return errorResponse(req.ID, -32602, "unknown tool: "+params.Name)
		}
		if params.Name == "do" || params.Name == "call" {
			return toolErrorTextResponse(req.ID, "recursive ws.do/ws.call is forbidden")
		}
	}
	// call is only an envelope. Dispatch re-enters here with the inner name,
	// arguments and metadata; an omitted, null, or blank inner session_key
	// forwards a non-blank outer session_key when the target tool declares one,
	// and no other outer key or authority is inherited. Schema inspection uses
	// the same gates below, but stops before argument checking.
	schemaOnly := false
	if params.Name == "call" {
		if !s.toolAllowed("call") {
			return errorResponse(req.ID, -32601, fmt.Sprintf("tool not available in current %s MCP profile: call", s.runtimeNamespace()))
		}
		if refusal, ok := s.precheckToolArguments(params.Name, params.Arguments); !ok {
			return toolErrorTextResponse(req.ID, refusal)
		}
		name, isString := params.Arguments["tool"].(string)
		if raw := params.Arguments["tool"]; raw != nil && !isString {
			return toolErrorTextResponse(req.ID, "call: tool must be a string")
		}
		if name != "" {
			canonicalName := s.canonicalInnerToolName(name)
			if canonicalName == "call" {
				return toolErrorTextResponse(req.ID, "call cannot target itself")
			}
			// The envelope's own name is never hidden, but its target is:
			// refuse here so both the executing recursion and the
			// schema-only inspection below stay inside the mode.
			if refusal := s.workflowModeRefusal(canonicalName); refusal != "" {
				return toolErrorTextResponse(req.ID, refusal)
			}
			if raw, present := params.Arguments["arguments"]; present {
				arguments, ok := raw.(map[string]any)
				if !ok {
					return toolErrorTextResponse(req.ID, "call: arguments must be an object")
				}
				if canonicalName == whiteboardExecuteTool && !uniqueBoardIntents(req.Params, true) {
					return toolErrorTextResponse(req.ID, "whiteboard.execute requires an object of up to 32 unique intents")
				}
				outerRaw, _ := params.Arguments["session_key"].(string)
				outerKey := strings.TrimSpace(outerRaw)
				innerRaw, innerPresent := arguments["session_key"]
				innerStr, innerIsString := innerRaw.(string)
				innerBlank := !innerPresent || innerRaw == nil || (innerIsString && strings.TrimSpace(innerStr) == "")
				if innerBlank && outerKey != "" && toolDeclaresSessionKey(canonicalName) {
					cloned := make(map[string]any, len(arguments)+1)
					for k, v := range arguments {
						cloned[k] = v
					}
					cloned["session_key"] = outerKey
					arguments = cloned
				}
				inner, err := json.Marshal(map[string]any{"name": name, "arguments": arguments, "_meta": params.Meta})
				if err != nil {
					return toolTextResponse(req.ID, "", err)
				}
				opts.callInner = true
				if innerBlank {
					opts.callerKey = outerKey
				}
				// The guard view describes the outer envelope's arguments, not
				// the inner call it re-enters with; never carry it across.
				opts.splitGuardArgs = nil
				return s.callToolInternal(ctx, request{ID: req.ID, Method: req.Method, Params: inner}, opts)
			}
			schemaOnly = true
		}
		// Discovery uses the envelope's key (or the hosted connection's),
		// even when the inspected tool does not declare session_key.
		if refusal := s.hostedSessionKeyRule("call", params.Arguments); refusal != "" {
			return toolErrorTextResponse(req.ID, refusal)
		}
		if schemaOnly {
			params.Name = s.canonicalInnerToolName(name)
			params.Arguments = map[string]any{"session_key": params.Arguments["session_key"]}
		}
	}
	if !schemaOnly && (opts.doInner || opts.callInner) {
		if refusal := s.nativeAutoIndirectRefusal(params.Name); refusal != "" {
			return toolErrorTextResponse(req.ID, refusal)
		}
	}
	if !schemaOnly && isRawBoardTool(params.Name) && (!s.boardOwner || s.sessions.boards == nil) {
		return toolTextResponse(req.ID, "", errWhiteboardOwner)
	}
	// A hosted lead connection's session_key: omitted is the connection's
	// own, and any key but its own or a descendant's is refused. It runs
	// first, so everything below reads the key the call resolves to.
	if refusal := s.hostedSessionKeyRule(params.Name, params.Arguments); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if refusal := s.rigStudioKeyRefusal(params.Name, params.Arguments); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	// Runs before the piggyback wrapper, harness observation and dashboard or
	// mailbox registration, so a disabled call has no side effect.
	if params.Name == prepareTool {
		if refusal := s.prepareDisabledRefusal(params.Arguments); refusal != "" {
			return toolErrorTextResponse(req.ID, refusal)
		}
	}
	var sublead *subleadBoard
	var caller sessionEntry
	var callerFound bool
	var callerKey string
	// Central mailbox piggyback wrapper (Decision: one interception point):
	// every reply this call produces gets a chance at an unread-mail badge,
	// regardless of which case below built it. See mailbox_tools.go.
	// The adapter-only intake and inbox drain are no model-facing replies, so
	// they carry no badge and cost no mailbox read on their call rate.
	if !opts.suppressPiggyback && params.Name != dashboardIntakeTool && params.Name != dashboardInboxDrainTool {
		// Discovery output must stay compact JSON or one name per line.
		jsonFormat := schemaOnly || params.Name == "call" || params.Name == prepareTool || params.Name == wsagent.FSPipeTool || isCurlTool(params.Name) || params.Name == httpAuthRequestSecretTool || wantsJSON(params.Arguments)
		keyStr, _ := params.Arguments["session_key"].(string)
		defer func() {
			// A split-base refusal is surfaced verbatim: no piggyback
			// badge or surface decoration may be appended to it.
			if resp.splitBaseRefusal != "" || resp.prepareRefusal {
				return
			}
			if keyStr != "" {
				resp = s.applyMailboxPiggyback(resp, keyStr, jsonFormat)
			}
			resp = s.applyCompanionPhonePiggyback(resp, params.Name, caller, callerFound, jsonFormat)
			resp = s.applyCodeModeSurfacePiggyback(resp, params.Name, callerKey, caller, callerFound, jsonFormat)
		}()
	}
	observeAfterGate := !opts.preflight
	if observeAfterGate && s.prepareObserveBeforeGate(params.Arguments, opts) {
		s.observeHarness("tools.call.meta", detectHarnessFromMeta(params.Meta))
		observeAfterGate = false
	}
	if s.noAgentMode() && noAgentHiddenTool(params.Name) {
		return errorResponse(req.ID, -32601, fmt.Sprintf("%s agentless mode disables agent-backed tool: %s", s.runtimeNamespace(), params.Name))
	}
	if !s.toolAllowed(params.Name) {
		return errorResponse(req.ID, -32601, fmt.Sprintf("tool not available in current %s MCP profile: %s", s.runtimeNamespace(), params.Name))
	}
	if params.Name == wsagent.FSPipeTool {
		if refusal := s.fsPipeSurfaceRefusal(req.ID, opts.doCall); refusal != nil {
			return *refusal
		}
		opts.fsPipeAdmitted = true
	}
	if opts.doInner {
		if refusal := s.readOnlyChildSafeRefusal(params.Name); refusal != "" {
			return toolErrorTextResponse(req.ID, refusal)
		}
	}
	if refusal := s.permissionRefusal(params.Name, params.Arguments); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if isFSWriteTool(params.Name) && !s.fileWriteToolsForArgs(params.Arguments) {
		return toolTextResponse(req.ID, "", fmt.Errorf("%s: this session has no daemon file write authority", params.Name))
	}
	if isFSReadTool(params.Name) {
		entry := s.sessionEntryForArgs(params.Arguments)
		admitted := s.fsReadDirectForRole(entry)
		if opts.doInner {
			admitted = s.fsReadInnerForRole(entry)
		}
		if !admitted {
			return toolTextResponse(req.ID, "", fmt.Errorf("%s: %w", params.Name, errNoFSReadTools))
		}
	}
	if isWebResearchTool(params.Name) && !webResearchAllowed {
		return toolTextResponse(req.ID, "", fmt.Errorf("%s: this session does not allow isolated web research", params.Name))
	}
	if isWebFetchTool(params.Name) && !s.webFetchTools() {
		return toolTextResponse(req.ID, "", fmt.Errorf("%s: this session does not allow daemon web fetch", params.Name))
	}
	// Keyed capability gate: when a session_key is present and maps to a known
	// non-lead scope, enforce roleAllowsTool for this call. Unknown session keys
	// are not rejected here; root-aware tools surface the unknown_session error
	// via resolveToolRoot. Tools that do not call resolveToolRoot (e.g.
	// runtime.read) silently ignore an unrecognised session_key.
	//
	// Lead-only tools (see isLeadOnlyTool) are additionally blocked for any
	// non-lead scoped key to prevent self-bootstrap escalation: a delegate or
	// leaf key must not be able to call the bootstrap tool and receive a
	// lead-scoped key, bypassing all capability restrictions. A KEYLESS caller
	// (no session_key) is unaffected — the normal lead bootstrap path remains
	// open.
	//
	// Note mutation sits beside the role gate, not inside roleAllowsTool,
	// because it also denies lead-scoped keys that carry a parent (a ticket
	// worker, a spawned fork): every key but a top-level lead is note
	// read-only, and its denial names the report hand-off instead of the
	// generic profile text. The whiteboard tools sit beside it for the same
	// reason: the board is the top-level lead's channel to its user, so a
	// spawned key requires an explicit board capability. Rewrite only
	// admitted board operations, preserving the actual caller for all
	// authority checks, exploration and piggyback responses.
	//
	// dashboard.intake alone resolves its key from the intake cache
	// (intakeSession), so its call rate reads no key.json; a removed key
	// still passes here for up to intakeRecheck, for that tool only.
	callerKey, _ = params.Arguments["session_key"].(string)
	boardCall := isRawBoardTool(params.Name) || params.Name == whiteboardExecuteTool || params.Name == whiteboardExploreTool
	if boardCall {
		// Match sessionStateKey's normalization before the authority lookup.
		callerKey = strings.TrimSpace(callerKey)
	}
	if strings.TrimSpace(callerKey) == "" {
		callerKey = s.hostedSessionKey()
	}
	if boardCall && schemaOnly && callerKey == "" {
		callerKey = s.connectionSessionKey()
	}
	if boardCall && s.hostedSessionKey() == "" {
		// A worker can also have a rendered status key. Keep that path for
		// ordinary workers, but never let an isolated board child switch keys.
		if bound := s.connectionSessionKey(); bound != "" && bound != callerKey {
			_, executor := s.sessions.boardSidecarBoardKey(bound)
			_, explorer := s.sessions.boardExplorerBoardKey(bound)
			if executor || explorer {
				return toolErrorTextResponse(req.ID, "board workers must use their own session key")
			}
		}
	}
	if keyStr := callerKey; strings.TrimSpace(keyStr) != "" {
		lookup := s.lookupSession
		if params.Name == dashboardIntakeTool {
			lookup = s.intakeSession
		}
		caller, callerFound = lookup(keyStr)
		if entry := caller; callerFound {
			var refusal string
			sublead, refusal = s.sessionToolAccess(params.Name, keyStr, entry)
			if refusal != "" {
				return errorResponse(req.ID, -32601, refusal)
			}
			// Split-base guard (6488 ordering): after the caller
			// identity/access checks above, on the pre-rewrite
			// caller/entry, before the sublead rewrite, dashboard/mailbox
			// registration, companion approval, and the schemaOnly
			// discovery return below. Unknown cwd fails open inside.
			if !schemaOnly {
				if text := s.splitBaseRefusalText(params.Name, opts.splitGuardView(params.Name, params.Arguments), callerKey, entry, true); text != "" {
					return splitBaseRefusalResponse(req.ID, text)
				}
			}
			if !schemaOnly {
				refusal, warning := s.prepareGate(params.Name, params.Arguments, callerKey, caller, callerFound, opts)
				if refusal != "" {
					resp = toolErrorTextResponse(req.ID, refusal)
					resp.prepareRefusal = true
					return resp
				}
				if warning != "" && !opts.preflight {
					defer func() {
						if !responseIsError(resp) {
							resp.prepareWarning = warning
							if !opts.doInner {
								resp = appendPrepareWarning(resp, warning)
							}
						}
					}()
				}
			}
			// The same gate runs in ws/do preflight and runtime dispatch. Direct
			// deletes keep their native per-call approval boundary.
			if opts.doInner && entry.companionRole == CompanionRoleRigStudio && params.Name == studioFileDeleteTool {
				return toolErrorTextResponse(req.ID, "studio.file_delete is destructive; invoke studio.file_delete as a direct MCP tool call, outside ws/do.")
			}
			if params.Name == whiteboardExploreTool && entry.parent != "" {
				// Nested exploration keeps the worker identity (no rewrite).
				defer func() {
					redactBoardKey(&resp, keyStr)
					redactBoardKey(&resp, entry.parent)
				}()
			}
			if sublead != nil {
				onBoard := make(map[string]any, len(params.Arguments))
				for name, value := range params.Arguments {
					onBoard[name] = value
				}
				defer func() {
					redactBoardKey(&resp, sublead.boardKey)
					if sublead.sidecar {
						redactBoardKey(&resp, sublead.callerKey)
					}
				}()
				onBoard["session_key"] = sublead.boardKey
				params.Arguments = onBoard
			}
			if !opts.preflight && entry.isTopLevelLead() && entry.companionRole == "" && params.Name != "do" {
				// Registers the session on the dashboard, or keeps it off.
				// The outer ws/do call is excluded here: its registration
				// is deferred to handleDo after a successful run, so a
				// split-base refusal (static or runtime) leaves dashboard
				// and mailbox registration untouched (6532).
				s.dashboardTouch(keyStr, entry.root, false)
				// A worktree/clone mailbox identity registers at the first
				// call that carries a root: the ferrule login, or, for a
				// server hosted again for a session already logged in, this
				// keyed call.
				s.ensureMailboxRegistered(entry.root)
				if params.Name == "config.tune" {
					defer func() {
						s.dashboardTouch(keyStr, entry.root, true)
						s.live.forgetEnabled(keyStr)
					}()
				}
			}
		}
	}
	if !callerFound {
		if boardCall {
			return toolErrorTextResponse(req.ID, params.Name+": a known session_key is required")
		}
		if refusal := s.companionMarkerAllowsTool(sessionEntry{}, params.Name); refusal != "" {
			return errorResponse(req.ID, -32601, refusal)
		}
		// Keyless split-base guard: only an authenticated/bound
		// connection (FileWriteSession binding or hello cwd) can name
		// the caller's bases here; an explicit unknown key fails open
		// inside splitBaseRefusalText with no connection fallback.
		if !schemaOnly {
			if text := s.splitBaseRefusalText(params.Name, opts.splitGuardView(params.Name, params.Arguments), callerKey, caller, false); text != "" {
				return splitBaseRefusalResponse(req.ID, text)
			}
		}
	}

	if !callerFound && !schemaOnly {
		refusal, warning := s.prepareGate(params.Name, params.Arguments, callerKey, caller, false, opts)
		if refusal != "" {
			resp = toolErrorTextResponse(req.ID, refusal)
			resp.prepareRefusal = true
			return resp
		}
		if warning != "" && !opts.preflight {
			defer func() {
				if !responseIsError(resp) {
					resp.prepareWarning = warning
					if !opts.doInner {
						resp = appendPrepareWarning(resp, warning)
					}
				}
			}()
		}
	}
	if observeAfterGate {
		s.observeHarness("tools.call.meta", detectHarnessFromMeta(params.Meta))
	}
	if !opts.preflight && testPanicHook != nil {
		testPanicHook(params.Name)
	}

	if schemaOnly {
		// Resolve the connection identity only for discovery, never execution.
		key, entry, found := callerKey, caller, callerFound
		if strings.TrimSpace(key) == "" {
			key = s.connectionSessionKey()
			entry, found = s.lookupSession(key)
		}
		for _, tool := range s.callDiscoveryTools(key, entry, found) {
			if s.connectionDescriptor().aliases.canonical(tool["name"].(string)) != params.Name {
				continue
			}
			raw, err := json.Marshal(map[string]any{"description": tool["description"], "inputSchema": tool["inputSchema"]})
			return toolTextResponse(req.ID, string(raw), err)
		}
		if toolInputSchema(params.Name) == nil {
			return errorResponse(req.ID, -32602, fmt.Sprintf("unknown tool: %s", params.Name))
		}
		return errorResponse(req.ID, -32601, fmt.Sprintf("tool not available in current %s MCP profile: %s", s.runtimeNamespace(), params.Name))
	}

	// Companion posture lock for companion-body ((1740)).
	if refusal := s.companionPostureRefusal(params.Name, callerKey, caller, callerFound); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if refusal := s.curlAccessRefusal(params.Name); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if refusal := s.openCardAccessRefusal(params.Name); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if refusal := s.computerUseAccessRefusal(params.Name); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if refusal := s.extChatAccessRefusal(params.Name); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if refusal := s.convAccessRefusal(params.Name); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	ctx = withToolCallContext(ctx, params.Name, params.Arguments)
	if !opts.preflight {
		// Scripts enforce the complete schema; direct calls retain handler-guided
		// validation and metadata harvesting for backward compatibility.
		if opts.doInner {
			schema := toolInputSchema(params.Name)
			harvestToolSummary(params.Arguments, catalogSchemaMap(schema["properties"]))
			if refusal := strictDoArguments(params.Name, params.Arguments, true); refusal != "" {
				if opts.strictArgSchema != nil {
					*opts.strictArgSchema = toolInputSchemaGuidance(params.Name, s.runtimeNamespace())
				}
				return toolErrorTextResponse(req.ID, refusal)
			}
		} else if refusal, ok := s.precheckToolArguments(params.Name, params.Arguments); !ok {
			return toolErrorTextResponse(req.ID, refusal)
		}
		// Only the interactive companion approval wait is excluded from script
		// wall budgets. CPU and host-call deadlines otherwise retain their bounds.
		approval := func() string {
			if opts.inner != nil {
				opts.inner.PauseTimer()
				defer opts.inner.ResumeTimer()
			}
			return s.companionWorkApprovalGate(ctx, caller, callerFound, params.Name, params.Arguments)
		}
		if refusal := approval(); refusal != "" {
			return toolErrorTextResponse(req.ID, refusal)
		}
		if refusal := s.companionBurstRefusal(params.Name, callerKey, caller, callerFound); refusal != "" {
			return toolErrorTextResponse(req.ID, refusal)
		}
	}
	if refusal := s.plainGitOnlyRefusal(params.Name, params.Arguments, params.Meta); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}

	if opts.preflight {
		return toolTextResponse(req.ID, "", nil)
	}
	if refusal := s.leadDelegationRefusal(params.Name, params.Arguments, params.Meta); refusal != "" {
		return toolErrorTextResponse(req.ID, refusal)
	}
	if s.routerExplore && s.routerBoard == nil && wsagent.IsRouterLeadReadTool(params.Name) {
		return s.handleRouterLeadRead(ctx, req.ID, params.Name, params.Arguments)
	}

	// Successful board and panel writes wake the served page.
	if dashboardNudgingTool(params.Name) {
		defer func() {
			if key, _ := params.Arguments["session_key"].(string); key != "" && !responseIsError(resp) {
				s.dashboardNudge(key)
			}
		}()
	}

	if isExtChatTool(params.Name) {
		return s.handleExtChatTool(ctx, req.ID, params.Name, params.Arguments)
	}
	switch params.Name {
	case wsagent.FSPipeTool:
		return s.callFSPipe(ctx, req.ID, params.Arguments, params.Meta, opts.doCall)
	case curlTool:
		return s.handleCurl(ctx, req.ID, params.Arguments, opts.inner)
	case curlResultTool, curlListTool, curlStopTool:
		return s.handleCurlJob(req.ID, params.Name, params.Arguments)
	case computerUseTool:
		if opts.doInner && opts.inner != nil && opts.inner.HasBudget {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, opts.inner.RemainingBudget)
			defer cancel()
		}
		return s.handleComputerUse(ctx, req.ID, params.Arguments, opts.doInner)
	case "do":
		return s.handleDo(ctx, req.ID, params.Arguments, params.Meta, callerKey, caller, callerFound)
	case "doc":
		return s.handleDoc(req.ID, params.Arguments, callerKey, caller, callerFound)
	case prepareTool:
		return s.handlePrepare(ctx, req.ID, params.Arguments)
	case "call":
		var names []string
		// Resolve the connection identity only for discovery, never execution.
		key, entry, found := callerKey, caller, callerFound
		if strings.TrimSpace(key) == "" {
			key = s.connectionSessionKey()
			entry, found = s.lookupSession(key)
		}
		for _, tool := range s.callDiscoveryTools(key, entry, found) {
			names = append(names, tool["name"].(string))
		}
		sort.Strings(names)
		return toolTextResponse(req.ID, strings.Join(names, "\n"), nil)
	case "runtime.read":
		info, err := runtimeInfo(s.version, s.sourceCommit)
		if err != nil {
			return toolTextResponse(req.ID, "", err)
		}
		if wantsJSON(params.Arguments) {
			return toolJSONResponse(req.ID, info, nil)
		}
		return toolTextResponse(req.ID, formatRuntimeInfo(info), nil)
	case "runtime.debug_events":
		text, err := s.debug.jsonl(intFromArgument(params.Arguments["limit"], 80))
		return toolTextResponse(req.ID, text, err)
	case "session.set_default_root":
		return toolTextResponse(req.ID, "", fmt.Errorf("session default roots were removed; if you are the lead, obtain a session_key per ws:workflow-manual and pass it"))
	case "session.get_default_root":
		return toolTextResponse(req.ID, "", fmt.Errorf("session default roots were removed; if you are the lead, obtain a session_key per ws:workflow-manual and pass it"))
	case "session.children":
		return s.handleSessionChildren(req.ID, params.Arguments)
	case listUserCommandsTool, registerUserCommandTool, unregisterUserCommandTool:
		return s.handleUserCommandTool(ctx, req.ID, params.Name, params.Arguments)
	case "session.request_hire", "session.roster":
		return s.handleSessionHire(req.ID, params.Name, params.Arguments)
	case httpAuthRequestSecretTool:
		return s.handleHTTPAuthRequestSecret(req.ID, params.Arguments)
	case sessionCallUserTool:
		return s.handleSessionCallUser(ctx, req.ID, params.Arguments)
	case sessionOpenCardTool:
		return s.handleSessionOpenCard(ctx, req.ID, params.Arguments)
	case "agenda.set":
		return s.handleAgendaSet(req.ID, params.Arguments)
	case "agenda.clear":
		return s.handleAgendaClear(req.ID, params.Arguments)
	case "agenda.list":
		return s.handleAgendaList(req.ID, params.Arguments)
	case "git.resolve_impl_branch":
		return s.handleResolveImplBranch(req.ID, params.Arguments)
	case "tickets.acquire":
		return s.handleTicketsAcquire(req.ID, params.Arguments, params.Meta)
	case "tickets.release":
		return s.handleTicketsRelease(req.ID, params.Arguments, params.Meta)
	case "tickets.index_init":
		return s.handleTicketsIndexInit(req.ID, params.Arguments, params.Meta)
	case "route.resolve_implement":
		return s.handleEnterImplement(req.ID, params.Arguments)
	case "todo.add":
		return s.handleTodoAdd(req.ID, params.Arguments)
	case "todo.check":
		return s.handleTodoCheck(req.ID, params.Arguments)
	case "todo.erase":
		return s.handleTodoErase(req.ID, params.Arguments)
	case "todo.clear":
		return s.handleTodoClear(req.ID, params.Arguments)
	case "todo.list":
		return s.handleTodoList(req.ID, params.Arguments)
	case "todo.read":
		return s.handleTodoRead(req.ID, params.Arguments)
	case "todo.reorder":
		return s.handleTodoReorder(req.ID, params.Arguments)
	case "workflow_manual":
		return s.handleWorkflowManual(req.ID, params.Arguments)
	case "workflow_state":
		return s.handleWorkflowState(req.ID, params.Arguments)
	case bootstrapToolName:
		return s.handleLeadLogin(req.ID, params.Arguments)
	case "api.list":
		root, err := s.resolveToolRoot(params.Arguments, params.Meta)
		if err != nil {
			return toolTextResponse(req.ID, "", err)
		}
		domains, err := apiListDomains(root)
		if wantsJSON(params.Arguments) {
			return toolJSONResponse(req.ID, domains, err)
		}
		return toolTextResponse(req.ID, formatStringLines(domains), err)

	case "exec.spawn", "exec.shell", "exec.status", "exec.result", "exec.abort", "exec.raw.tail", "exec.raw.read", "exec.raw.grep",
		"exec.run", "exec.locked", "exec.stop", "exec.tail", "exec.list", "exec.write":
		return s.callExec(ctx, req.ID, params.Name, params.Arguments, params.Meta)
	case "fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols":
		return s.callFS(ctx, req.ID, params.Name, params.Arguments, params.Meta, opts)
	case "fs.edit", "fs.write":
		return s.callFSWrite(ctx, req.ID, params.Name, params.Arguments, params.Meta, opts)
	case studioFileDeleteTool, studioFileRenameTool, studioStdListTool, studioStdReadTool, studioUnpackTool, studioMaterializeTool, studioInspectTool, studioPreviewTool, studioCaptureTool, studioViewAttachmentTool:
		return s.callStudio(ctx, req.ID, params.Name, params.Arguments)
	case "web.fetch":
		return s.callWebFetch(ctx, req.ID, params.Arguments)
	case "web.research":
		return s.callWebResearch(ctx, req.ID, params.Arguments)
	case "config.list":
		return s.handleConfigList(req.ID, params.Arguments)
	case "config.tune":
		resp := s.handleConfigTune(req.ID, params.Arguments)
		s.webResearchTools()
		return resp
	case "config.get":
		return s.handleConfigGet(req.ID, params.Arguments)
	case "config.resolve_agent":
		return s.handleConfigResolveAgent(req.ID, params.Arguments)
	case "git.status":
		return s.handleGitStatus(req.ID, params.Arguments, params.Meta)
	case "git.diff":
		return s.handleGitDiff(ctx, req.ID, params.Arguments, params.Meta)
	case "git.log":
		return s.handleGitLog(ctx, req.ID, params.Arguments, params.Meta)
	case "git.followups":
		return s.handleGitFollowups(req.ID, params.Arguments, params.Meta)
	case "rationale.query":
		if opts.doInner && opts.inner != nil && opts.inner.HasBudget {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, opts.inner.RemainingBudget)
			defer cancel()
		}
		return s.handleRationaleQuery(ctx, req.ID, params.Arguments, params.Meta)
	case "git.merge_plan":
		return s.handleGitMergePlan(ctx, req.ID, params.Arguments, params.Meta)
	case "git.merge_base":
		return s.handleGitMergeBase(req.ID, params.Arguments, params.Meta)
	case "git.merge":
		return s.handleGitMerge(ctx, req.ID, params.Arguments, params.Meta)
	case "worktree.acquire":
		return s.handleWorktreeAcquire(ctx, req.ID, params.Arguments)
	case "worktree.release":
		return s.handleWorktreeRelease(ctx, req.ID, params.Arguments)
	case "worktree.remove":
		return s.handleWorktreeRemove(req.ID, params.Arguments)
	case "worktree.list":
		return s.handleWorktreeList(ctx, req.ID, params.Arguments)
	case "git.commit":
		return s.handleGitCommit(ctx, req.ID, params.Arguments, params.Meta)
	case "project_tree":
		root, err := s.resolveToolRoot(params.Arguments, params.Meta)
		if err != nil {
			return toolTextResponse(req.ID, "", err)
		}
		text, err := wsdoc.ProjectTreeEnv(root, s.environ())
		if err == nil {
			// Appended here rather than threaded into ProjectTree: the
			// parent-nested ticket tree is filesystem-only and project_tree has
			// no JSON mode, so the sparse-checkout-hidden-ticket count stays an
			// out-of-band annotation on the tool case rather than a tree node.
			text += ticketScopeAnnotation(root, []string{"ready", "todo", "idea"})
		}
		return toolTextResponse(req.ID, text, err)
	case "infra.read":
		name, _ := params.Arguments["name"].(string)
		if strings.TrimSuffix(strings.TrimSpace(name), ".md") == companionPackAuthoringGuideStem {
			text, err := wsdashboard.CompanionPackAuthoringGuide()
			return toolTextResponse(req.ID, text, err)
		}
		text, err := wsdoc.ReadInfraForPackage(name, s.getenv("WS_MCP_NAMESPACE"))
		return toolTextResponse(req.ID, text, err)
	case "convention.read":
		name, _ := params.Arguments["name"].(string)
		text, err := wsdoc.ReadConvention(name)
		return toolTextResponse(req.ID, text, err)
	case "note.write":
		return s.handleNoteWrite(req.ID, params.Arguments, params.Meta)
	case "note.erase":
		return s.handleNoteErase(req.ID, params.Arguments, params.Meta)
	case "note.mute":
		return s.handleNoteMute(req.ID, params.Arguments, params.Meta)
	case "note.unmute":
		return s.handleNoteUnmute(req.ID, params.Arguments, params.Meta)
	case "note.query":
		return s.handleNoteSearch(req.ID, params.Arguments, params.Meta)
	case "whiteboard.update":
		return s.handleWhiteboardUpdate(req.ID, params.Arguments, sublead)
	case "whiteboard.query":
		return s.handleWhiteboardQuery(ctx, req.ID, params.Arguments, sublead)
	case whiteboardReadReferencedTool:
		return s.handleWhiteboardReadReferenced(ctx, req.ID, params.Arguments, sublead)
	case whiteboardLoadTool:
		return s.handleWhiteboardLoad(req.ID, params.Arguments)
	case "tracker.update":
		return s.handleTrackerUpdate(ctx, req.ID, params.Arguments)
	case trackerShowTool:
		return s.handleTrackerShow(ctx, req.ID, params.Arguments)
	case trackerUITool:
		return s.handleTrackerUI(ctx, req.ID, params.Arguments)
	case gitSearchTool:
		return s.handleGitSearch(ctx, req.ID, params.Arguments)
	case "tracker.query":
		return s.handleTrackerQuery(ctx, req.ID, params.Arguments)
	case wikiQueryTool:
		return s.handleWikiQuery(ctx, req.ID, params.Arguments)
	case wikiUpdateTool:
		return s.handleWikiUpdate(ctx, req.ID, params.Arguments)
	case "tickets.query":
		return s.handleTicketsQuery(ctx, req.ID, params.Arguments, params.Meta)
	case "tickets.close":
		return s.handleTicketsClose(ctx, req.ID, params.Arguments, params.Meta, callerKey)
	case "review.marker":
		return s.handleReviewMarker(req.ID, params.Arguments, params.Meta)
	case "review.stamp":
		return s.handleReviewStamp(req.ID, params.Arguments, params.Meta)
	case "review.receipt":
		return s.handleReviewReceipt(ctx, req.ID, params.Arguments, params.Meta, callerKey)
	case "tickets.move":
		return s.handleTicketsMove(ctx, req.ID, params.Arguments, params.Meta)
	case "tickets.create_empty":
		return s.handleTicketsCreateEmpty(ctx, req.ID, params.Arguments, params.Meta)
	case "tickets.template":
		return s.handleTicketsTemplate(req.ID, params.Arguments)
	case "tickets.checklist":
		return s.handleTicketsChecklist(req.ID, params.Arguments)
	case "tickets.sage_gate":
		return s.handleTicketsSageGate(req.ID, params.Arguments, params.Meta)
	case "tickets.sage_stamp":
		return s.handleTicketsSageStamp(ctx, req.ID, params.Arguments, params.Meta)
	case "tickets.verify":
		return s.handleTicketsVerify(req.ID, params.Arguments, params.Meta)
	case "path.generate":
		return s.handlePathGenerate(req.ID, params.Arguments, params.Meta)
	case "path.write":
		return s.handlePathWrite(req.ID, params.Arguments, params.Meta)
	case "playbook.read":
		return s.handlePlaybookRead(req.ID, params.Arguments)
	case "playbook.render":
		return s.handlePlaybookRender(req.ID, params.Arguments, params.Meta)

	// Hidden legacy Pi history reads remain callable (absent from tools/list).
	case "pi.list", "pi.transcript":
		return s.handlePiTool(ctx, req.ID, params.Name, params.Arguments)
	case "compact":
		return s.handleCompact(ctx, req.ID, params.Arguments)
	case whiteboardExecuteTool:
		if !opts.callInner && !uniqueBoardIntents(req.Params, false) {
			return toolErrorTextResponse(req.ID, "whiteboard.execute requires an object of up to 32 unique intents")
		}
		return s.handleWhiteboardExecute(ctx, req.ID, params.Arguments)
	case whiteboardExploreTool:
		return s.handleWhiteboardExplore(ctx, req.ID, params.Arguments)
	case "agent.grant":
		if opts.inner != nil {
			ctx = wsagent.WithGrantApprovalTimer(ctx, opts.inner.PauseTimer, opts.inner.ResumeTimer)
		}
		return s.handleAgentTool(ctx, req.ID, params.Name, params.Arguments)
	case agentDecideApprovalTool:
		return s.handleAgentDecideApproval(req.ID, params.Arguments)
	case "agent.revoke", "agent.spawn", spawnPlaybookTool, spawnBatchTool, collectionReleaseTool, "agent.interrupt", "agent.list", "agent.tiers":
		return s.handleAgentTool(ctx, req.ID, params.Name, params.Arguments)
	case companionSpeakTool, companionFaceTool, companionMotionTool,
		companionPhonePickupTool, companionPhoneReadTool, companionPhoneSendTool, companionPhonePutdownTool,
		companionDelegateWorkTool,
		companionActTool, companionRememberSoulTool, companionRememberEpisodeTool, companionRecallMemoryTool:
		return s.handleCompanionTool(ctx, req.ID, params.Name, params.Arguments, callerKey, caller, callerFound)
	case memoListTool, memoAddTool, memoEditTool, memoDeleteTool:
		return s.handleMemoTool(ctx, req.ID, params.Name, params.Arguments, caller, callerFound)
	case delegationReportTool:
		return s.handleDelegationReport(req.ID, params.Arguments, callerKey, caller, callerFound)
	case daemonCurlTool, daemonTabsTool, daemonDOMTool, daemonUITool, daemonScreenshotTool, daemonRequestPermissionTool, daemonHighlightTool, daemonMonitorTool:
		return s.handleDaemonTool(ctx, req.ID, params.Name, params.Arguments, callerFound && caller.companionRole == CompanionRoleWork)
	case convSessionsTool, convSearchTool, convHistoryTool, convReadTool, convRevealTool, convBoardTool, convWorkspaceTool:
		return s.handleConvTool(ctx, req.ID, params.Name, params.Arguments, params.Meta)
	case transcriptSearchTool, transcriptReadTool:
		return s.handleTranscriptTool(ctx, req.ID, params.Name, params.Arguments)
	case routerEscalateTool:
		return s.handleRouterEscalate(req.ID, params.Arguments)
	case "mailbox.send":
		return s.handleMailboxSend(req.ID, params.Arguments)
	case "mailbox.recv":
		return s.handleMailboxRecv(req.ID, params.Arguments)
	case "mailbox.workspace_peers":
		return s.handleMailboxWorkspacePeers(req.ID, params.Arguments)
	case "mailbox.lookup_peers":
		return s.handleMailboxLookupPeers(req.ID, params.Arguments)
	case "mailbox.history":
		return s.handleMailboxHistory(req.ID, params.Arguments)
	case "mailbox.read":
		return s.handleMailboxRead(req.ID, params.Arguments)
	case "mailbox.recipients":
		return s.handleMailboxRecipients(req.ID, params.Arguments)
	case "cron":
		return s.handleCron(req.ID, params.Arguments)
	case dashboardIntakeTool:
		return s.handleDashboardIntake(req.ID, params.Arguments)
	case dashboardInboxDrainTool:
		return s.handleDashboardInboxDrain(req.ID, params.Arguments)

	default:
		return errorResponse(req.ID, -32602, fmt.Sprintf("unknown tool: %s", params.Name))
	}
}
