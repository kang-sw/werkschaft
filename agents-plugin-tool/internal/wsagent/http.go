package wsagent

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// RoutePrefix is where the daemon mounts the runner's routes:
//
//	GET  /agents                  every conversation's state
//	POST /agents                  {profile, root} opens a conversation
//	GET  /agents/<id>             one conversation's state
//	POST /agents/<id>/send        {text} holds a message for the next turn
//	POST /agents/<id>/interrupt   stops the running turn; returns held text
//	POST /agents/<id>/stop        ends the process (resumes on next send)
//	GET  /agents/idle             the lead sessions a sleep would stop
//	POST /agents/sleep-idle       {ids} stops each of those still idle
//	POST /agents/<id>/close       ends the conversation for good
//	POST /agents/<id>/settings    {model?, effort?} for the next turn
//
// and, for a hosted lead session:
//
//	POST /agents/leads            {root, harness, model?, effort?,
//	                              permission_mode?, whiteboard_sidecar?} spawns one
//	POST /agents/<id>/settings    also takes permission_mode
//	POST /agents/<id>/settings    {whiteboard_sidecar: bool} alone, while idle
//	POST /agents/leads/permission {root, harness, permission_level,
//	                              permission_full_ack?, model?, effort?, whiteboard_sidecar?}
//	POST /agents/<id>/settings/permission
//	                              {permission_level, permission_full_ack?,
//	                              model?, effort?} (leads only)
//	POST /agents/<id>/approvals/<request-id>
//	                              {behavior: "allow"|"deny", message?}
//	                              answers a waiting tool permission prompt
//	POST /agents/<id>/grants/revoke {grant_id}
//	                              revokes an Owner-approved directory grant
//	                              of a top-level lead and cascades it
//	POST /agents/<id>/handoff     (Deprecated: see 261124-refactor-remove-terminal-handoff)
//	                              hands the session to the terminal: its
//	                              process ends and the answer carries the
//	                              command that resumes it there
//	POST /agents/<id>/takeover    makes the terminal lead session <id> a
//	                              hosted one, once its harness has exited
//	POST /agents/<id>/reopen      opens a closed hosted session again
//	POST /agents/<id>/harness     {harness, model?, effort?, provider?}
//	                              switches a hosted lead to another external
//	                              harness in place (clear + checkpoint handoff)
//
// and, for a spawned Pi worker's attached ws-mcp (children.go):
//
//	POST /agents/by-token/<op>    a pi.* call (spawn, list, send, stop,
//	                              transcript, wait) or an agent.* call
//	                              (agent.spawn, agent.interrupt,
//	                              agent.list, agent.tiers) on the worker's
//	                              capability token (Authorization: Bearer),
//	                              from this machine only
//
// The routes sit behind the daemon's credential guard: non-token routes
// require the localhost cookie (or the separate LAN credential for a remote
// viewer). The by-token machine route keeps its capability check instead.
// A POST must also carry a JSON body (Content-Type application/json) and
// either no Origin or the daemon's own origin. A browser sends Origin on a
// cross-origin POST, and JSON forces a CORS preflight the daemon never answers.
//
// A lead session runs with the user's own tools and permissions, so the
// writes that decide what it may do take the stricter trusted gate
// (Options.Trusted) on top: its spawn, a settings change, stop, close, an
// approval answer, and a move between the daemon and a terminal (handoff,
// takeover, reopen) are answered 404 to anyone but a browser on this
// machine, and 403 without the daemon's own Origin. A takeover names a
// session that is no conversation of the runner yet, so the three moves
// take the gate for every id. A LAN viewer with the token reads a lead
// session and may send and interrupt, as in any session; State.CanControl
// tells a page which viewer it serves.
const RoutePrefix = "/agents"

// leadsRoute is the id segment the lead spawn route takes; no conversation
// has it (an id is a reply-id).
const leadsRoute = "leads"

// idleRoute and sleepIdleRoute are the id segments of the power-save routes
// (the idle list, and the stop of the listed sessions); no conversation has
// them.
const (
	idleRoute      = "idle"
	sleepIdleRoute = "sleep-idle"
)

// requestBodyLimit bounds a route's request body.
const requestBodyLimit = 256 << 10

// Distinguish an omitted opt-in from a malformed or null setting on
// legacy routes, which otherwise accept unknown fields.
type whiteboardSidecarRequest struct {
	WhiteboardSidecar json.RawMessage `json:"whiteboard_sidecar,omitempty"`
}

func (p whiteboardSidecarRequest) sidecarEnabled() (bool, error) {
	var enabled bool
	if len(p.WhiteboardSidecar) != 0 && (string(p.WhiteboardSidecar) == "null" || json.Unmarshal(p.WhiteboardSidecar, &enabled) != nil) {
		return false, badRequest("whiteboard_sidecar must be a boolean")
	}
	return enabled, nil
}

type userMessagePreRouterRequest struct {
	UserMessagePreRouter json.RawMessage `json:"user_message_pre_router,omitempty"`
}

func (p userMessagePreRouterRequest) preRouterEnabled() (bool, error) {
	var enabled bool
	if len(p.UserMessagePreRouter) != 0 && (strings.TrimSpace(string(p.UserMessagePreRouter)) == "null" || json.Unmarshal(p.UserMessagePreRouter, &enabled) != nil) {
		return false, badRequest("user_message_pre_router must be a boolean")
	}
	return enabled, nil
}

type workflowModeRequest struct {
	WorkflowMode json.RawMessage `json:"workflow_mode,omitempty"`
}

func (p workflowModeRequest) workflowMode() (string, error) {
	if len(p.WorkflowMode) == 0 {
		return "", nil
	}
	if strings.TrimSpace(string(p.WorkflowMode)) == "null" {
		return "", badRequest("workflow_mode must be a string")
	}
	var mode string
	if json.Unmarshal(p.WorkflowMode, &mode) != nil {
		return "", badRequest("workflow_mode must be a string")
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "" && !wsflowmode.IsValid(wsflowmode.ModeID(mode)) {
		return "", badRequest("invalid workflow_mode %q", mode)
	}
	return mode, nil
}

// workflowPreferSubagentRequest carries the optional per-session
// workflow.prefer_subagent launch override. Unlike workflow_mode it is not
// normalized: only the exact strings "", "on" and "off" are accepted.
type workflowPreferSubagentRequest struct {
	WorkflowPreferSubagent json.RawMessage `json:"workflow_prefer_subagent,omitempty"`
}

func (p workflowPreferSubagentRequest) workflowPreferSubagent() (string, error) {
	if len(p.WorkflowPreferSubagent) == 0 {
		return "", nil
	}
	if strings.TrimSpace(string(p.WorkflowPreferSubagent)) == "null" {
		return "", badRequest("workflow_prefer_subagent must be a string")
	}
	var value string
	if json.Unmarshal(p.WorkflowPreferSubagent, &value) != nil {
		return "", badRequest("workflow_prefer_subagent must be a string")
	}
	if !validWorkflowPreferSubagent(value) {
		return "", badRequest("invalid workflow_prefer_subagent %q; want on or off", value)
	}
	return value, nil
}

// validWorkflowPreferSubagent reports whether value is an exact accepted
// launch value; "" means no session override.
func validWorkflowPreferSubagent(value string) bool {
	return value == "" || value == "on" || value == "off"
}

type createRequest struct {
	whiteboardSidecarRequest
	userMessagePreRouterRequest
	permissionRequest
	Profile string `json:"profile"`
	Root    string `json:"root"`
}

type sendRequest struct {
	Text string `json:"text"`
}

// Raw fields distinguish omission from null, including on legacy URLs.
type permissionRequest struct {
	Level    json.RawMessage `json:"permission_level"`
	Ack      json.RawMessage `json:"permission_full_ack"`
	Strategy json.RawMessage `json:"approval_strategy"`
}

func (p permissionRequest) present() bool {
	return len(p.Level) != 0 || len(p.Ack) != 0 || len(p.Strategy) != 0
}

func (p permissionRequest) approvalStrategy() (ApprovalStrategy, error) {
	if len(p.Strategy) == 0 {
		return "", nil
	}
	var strategy ApprovalStrategy
	if json.Unmarshal(p.Strategy, &strategy) != nil || (strategy != ApprovalStrategyManual && strategy != ApprovalStrategyNativeAuto) {
		return "", badRequest("approval_strategy must be manual or native_auto")
	}
	return strategy, nil
}

func (p permissionRequest) selection() (PermissionLevel, bool, error) {
	var level PermissionLevel
	if len(p.Level) == 0 || string(p.Level) == "null" || json.Unmarshal(p.Level, &level) != nil || level.rank() == 0 {
		return "", false, badRequest("permission_level must be read-only, workdir-write or full")
	}
	var ack bool
	if len(p.Ack) != 0 && (string(p.Ack) == "null" || json.Unmarshal(p.Ack, &ack) != nil) {
		return "", false, badRequest("permission_full_ack must be a boolean")
	}
	if level == PermissionFull && !ack {
		return "", false, badRequest("full permission requires permission_full_ack")
	}
	return level, ack, nil
}

type settingsRequest struct {
	whiteboardSidecarRequest
	permissionRequest
	Model  *string `json:"model"`
	Effort *string `json:"effort"`
	// PermissionMode is a claude lead session's only.
	PermissionMode *string `json:"permission_mode"`
	// ExtChatAccess is the desired external-chat plugin allowlist; nil leaves it unchanged.
	ExtChatAccess *[]string `json:"ext_chat_access"`
	// ComputerUseAccess toggles desktop control independently from permission intent.
	ComputerUseAccess      *bool `json:"computer_use_access"`
	CurlAccess             *bool `json:"curl_access"`
	ConvHistoryAccess      *bool `json:"conv_history_access"`
	DashboardControlAccess *bool `json:"dashboard_control_access"`
	// ComputerUseRemoteAccess and ComputerUseRemoteProfile change the remote
	// desktop-control grant as a pair (ValidateComputerUseRemoteAccess).
	ComputerUseRemoteAccess  *bool   `json:"computer_use_remote_access"`
	ComputerUseRemoteProfile *string `json:"computer_use_remote_profile"`
	// CurlSlotGrants replaces the explicit-grant slot list; nil leaves it
	// unchanged and an empty list clears it.
	CurlSlotGrants *[]string `json:"curl_slot_grants"`
}

type dashboardControlRequest struct {
	DashboardControlAccess *bool `json:"dashboard_control_access"`
}

type leadRequest struct {
	whiteboardSidecarRequest
	userMessagePreRouterRequest
	workflowModeRequest
	workflowPreferSubagentRequest
	Label          string `json:"label,omitempty"`
	TierBundle     string `json:"tier_bundle,omitempty"`
	TierBundleTier string `json:"tier_bundle_tier,omitempty"`
	permissionRequest
	Root                   string   `json:"root"`
	Harness                string   `json:"harness"`
	Provider               string   `json:"provider,omitempty"`
	Model                  string   `json:"model"`
	Effort                 string   `json:"effort"`
	PermissionMode         string   `json:"permission_mode"`
	PluginIsolation        string   `json:"plugin_isolation"`
	ExtChatAccess          []string `json:"ext_chat_access"`
	ComputerUseAccess      bool     `json:"computer_use_access"`
	CurlAccess             bool     `json:"curl_access"`
	CurlSlotGrants         []string `json:"curl_slot_grants"`
	ConvHistoryAccess      bool     `json:"conv_history_access"`
	DashboardControlAccess bool     `json:"dashboard_control_access"`
	WhiteboardFirst        *bool    `json:"whiteboard_first,omitempty"`

	// ComputerUseRemoteAccess/Profile are pointers so a profile sent without
	// the bit is told apart and refused.
	ComputerUseRemoteAccess  *bool   `json:"computer_use_remote_access"`
	ComputerUseRemoteProfile *string `json:"computer_use_remote_profile"`
}

type sleepIdleRequest struct {
	IDs []string `json:"ids"`
}

type approvalRequest struct {
	Nonce    string `json:"nonce,omitempty"`
	Behavior string `json:"behavior"`
	Message  string `json:"message"`
}

type workflowModeApplyRequest struct {
	ExpectedMode *string `json:"expected_mode"`
}

type interruptAnswer struct {
	State
	// Returned is the text of each held message the interrupt took back.
	Returned []string `json:"returned"`
}

// Handler serves RoutePrefix and everything under it.
func (r *Runner) Handler() http.Handler {
	return http.HandlerFunc(r.serve)
}

func (r *Runner) serve(w http.ResponseWriter, req *http.Request) {
	rest := strings.TrimPrefix(req.URL.Path, RoutePrefix)
	rest = strings.Trim(rest, "/")
	var id, action string
	if rest != "" {
		id, action, _ = strings.Cut(rest, "/")
	}
	// Only the additive side-channel routes (and plan-token close) carry
	// no-store on error responses; legacy paths keep their original headers.
	if action == "close-preview" || action == "close-outcome" ||
		(action == "close" && len(req.Header.Values(railClosePlanHeader)) > 0) {
		w.Header().Set("Cache-Control", "no-store")
	}
	if req.Method == http.MethodPost && !writeAllowed(req) {
		http.Error(w, "agent routes take a JSON body from this machine's clients or the dashboard's own pages", http.StatusForbidden)
		return
	}
	if id == tokenRoute {
		r.serveToken(w, req, action)
		return
	}
	local, own := r.opts.Trusted(req)
	// view marks each state with whether this viewer holds the lead
	// controls.
	view := func(st State) State {
		st.CanControl = st.Lead && local
		if !st.CanControl {
			st.ResumeCommand = ""
		}
		return st
	}
	if req.Method == http.MethodPost && (id == leadsRoute || id == sleepIdleRoute || action == "settings" || action == "settings/permission" || action == "settings/dashboard-control" || action == "quota-continuation" || action == "quota-continuation/cancel" || action == "harness" || action == "companion-choice" || action == "auth-refresh" || action == "apply-workflow-mode" || action == "workflow-settings" || action == "grants/revoke" || leadMove(action) || (r.IsLead(id) && leadControl(action))) {
		if !local {
			http.Error(w, "unknown agent route", http.StatusNotFound)
			return
		}
		if !own {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
	}
	switch {
	case id == "" && req.Method == http.MethodGet:
		list := r.List()
		for i := range list {
			list[i] = view(list[i])
		}
		writeAnswer(w, http.StatusOK, map[string]any{"conversations": list}, nil)
	case id == idleRoute && action == "":
		if req.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// A viewer without the lead controls cannot stop any of them: they
		// are counted, not offered.
		idle, kept := r.IdleLeads()
		offered, excluded := idle, 0
		if !local {
			offered, excluded = []IdleLead{}, len(idle)
		}
		writeAnswer(w, http.StatusOK, map[string]any{"sessions": offered, "kept": kept, "uncontrollable": excluded}, nil)
	case id == sleepIdleRoute && action == "":
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body sleepIdleRequest
		if !decode(w, req, &body) {
			return
		}
		slept, skipped := r.SleepIdle(body.IDs)
		writeAnswer(w, http.StatusOK, map[string]any{"slept": slept, "skipped": skipped}, nil)
	case id == leadsRoute:
		if req.Method != http.MethodPost || (action != "" && action != "permission") {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body leadRequest
		if !decodePermissionRequest(w, req, &body, action == "permission", "root", "harness", "provider", "model", "effort", "label", "plugin_isolation", "conv_history_access", "computer_use_access", "computer_use_remote_access", "computer_use_remote_profile", "curl_access", "curl_slot_grants", "ext_chat_access", "dashboard_control_access", "whiteboard_first", "whiteboard_sidecar", "user_message_pre_router", "workflow_mode", "workflow_prefer_subagent", "tier_bundle", "tier_bundle_tier") {
			return
		}
		sidecar, err := body.sidecarEnabled()
		if err != nil {
			writeAnswer(w, 0, nil, err)
			return
		}
		preRouter, err := body.preRouterEnabled()
		if err != nil {
			writeAnswer(w, 0, nil, err)
			return
		}
		workflowMode, err := body.workflowMode()
		if err != nil {
			writeAnswer(w, 0, nil, err)
			return
		}
		preferSubagent, err := body.workflowPreferSubagent()
		if err != nil {
			writeAnswer(w, 0, nil, err)
			return
		}
		if err := r.ValidateComputerUseRemoteAccess(body.ComputerUseRemoteAccess, body.ComputerUseRemoteProfile); err != nil {
			writeAnswer(w, 0, nil, err)
			return
		}
		tierBundle, tierBundleTier := r.validLeadTierSlot(body)
		opts := LeadOptions{TierBundle: tierBundle, TierBundleTier: tierBundleTier, Label: body.Label, Model: body.Model, Provider: body.Provider, Effort: body.Effort, PermissionMode: body.PermissionMode, PluginIsolation: body.PluginIsolation, CurlAccess: body.CurlAccess, CurlSlotGrants: slices.Clone(body.CurlSlotGrants), ComputerUseAccess: body.ComputerUseAccess, ConvHistoryAccess: body.ConvHistoryAccess, ExtChatAccess: slices.Clone(body.ExtChatAccess), DashboardControlAccess: body.DashboardControlAccess, WhiteboardFirst: body.WhiteboardFirst, WhiteboardSidecar: sidecar, UserMessagePreRouter: preRouter, WorkflowMode: workflowMode, WorkflowPreferSubagent: preferSubagent}
		if body.ComputerUseRemoteAccess != nil && *body.ComputerUseRemoteAccess {
			opts.ComputerUseRemoteAccess = true
			opts.ComputerUseRemoteProfile = *body.ComputerUseRemoteProfile
		}
		if action == "permission" {
			level, ack, err := body.selection()
			if err != nil {
				writeAnswer(w, 0, nil, err)
				return
			}
			opts.PermissionLevel, opts.PermissionFullAck, opts.permissionUser = level, ack, true
			opts.ApprovalStrategy, err = body.approvalStrategy()
			if err != nil {
				writeAnswer(w, 0, nil, err)
				return
			}
		} else if body.present() {
			writeAnswer(w, 0, nil, badRequest("permission selection requires /agents/leads/permission"))
			return
		}
		st, err := r.CreateLead(body.Harness, body.Root, opts)
		writeAnswer(w, http.StatusCreated, view(st), err)
	case id == "" && req.Method == http.MethodPost:
		var body createRequest
		if !decode(w, req, &body) {
			return
		}
		if body.WhiteboardSidecar != nil {
			writeAnswer(w, 0, nil, badRequest("whiteboard_sidecar requires a top-level lead"))
			return
		}
		if body.UserMessagePreRouter != nil {
			writeAnswer(w, 0, nil, badRequest("user_message_pre_router requires a top-level lead"))
			return
		}
		if body.present() {
			writeAnswer(w, 0, nil, badRequest("common worker permission selection is deferred"))
			return
		}
		st, err := r.Create(body.Profile, body.Root)
		writeAnswer(w, http.StatusCreated, st, err)
	case action == "" && req.Method == http.MethodGet:
		st, err := r.Get(id)
		if err == nil {
			st = r.withWhiteboardSidecarBusy(st)
		}
		writeAnswer(w, http.StatusOK, view(st), err)
	case req.Method != http.MethodPost || action == "":
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case action == "send":
		if r.IsCompanion(id) {
			http.Error(w, "companion sessions do not accept direct agent sends", http.StatusForbidden)
			return
		}
		var body sendRequest
		if !decode(w, req, &body) {
			return
		}
		st, err := r.sendUser(id, body.Text, local && own)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "interrupt":
		st, returned, err := r.Interrupt(id)
		if returned == nil {
			returned = []string{}
		}
		writeAnswer(w, http.StatusOK, interruptAnswer{State: view(st), Returned: returned}, err)
	case action == "stop":
		var body struct {
			SafeOnly bool `json:"safe_only"`
			Tree     bool `json:"tree"`
		}
		if !decode(w, req, &body) {
			return
		}
		if body.Tree {
			st, res, err := r.StopTree(id, body.SafeOnly)
			writeAnswer(w, http.StatusOK, stopTreeResponse{
				State:          view(st),
				TreeStopped:    err == nil,
				StopTreeResult: res,
			}, err)
			return
		}
		st, err := r.stop(id, body.SafeOnly)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "hide" || action == "unhide":
		st, err := r.SetHidden(id, action == "hide")
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "restart":
		st, err := r.Restart(id)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "auth-refresh":
		var body authRefreshRequest
		if !decodeStrictFields(w, req, &body, "mode", "confirmed_background_tasks") {
			return
		}
		confirmed := 0
		if body.ConfirmedBackgroundTasks != nil {
			confirmed = *body.ConfirmedBackgroundTasks
		}
		st, err := r.AuthRefresh(id, body.Mode, confirmed)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "apply-workflow-mode":
		var body workflowModeApplyRequest
		if !decodeStrictFields(w, req, &body, "expected_mode") {
			return
		}
		expected, hasExpected := "", body.ExpectedMode != nil
		if hasExpected {
			expected = *body.ExpectedMode
		}
		result, err := r.ApplyWorkflowMode(id, expected, hasExpected)
		writeAnswer(w, http.StatusOK, result, err)
	case action == "workflow-settings":
		if r.IsChild(id) {
			http.Error(w, "child session settings are fixed at spawn", http.StatusForbidden)
			return
		}
		var body workflowSettingsRequest
		if !decodeStrictFields(w, req, &body, "workflow_mode", "workflow_prefer_subagent") {
			return
		}
		changes, err := body.changes()
		if err != nil {
			writeAnswer(w, 0, nil, err)
			return
		}
		result, err := r.changeWorkflowSettings(id, changes)
		writeAnswer(w, http.StatusOK, result, err)
	case action == "close-preview":
		var body struct{}
		if !decode(w, req, &body) {
			return
		}
		preview, err := r.railClosePreviewHTTP(req, id, local, own)
		writeAnswer(w, http.StatusOK, preview, err)
	case action == "close-outcome":
		var body struct{}
		if !decode(w, req, &body) {
			return
		}
		token, present, bad := railCloseHeaderToken(req)
		if !present || bad {
			http.Error(w, "invalid close plan header", http.StatusBadRequest)
			return
		}
		outcome, err := r.railCloseOutcomeHTTP(req, id, token, local, own)
		writeAnswer(w, http.StatusOK, outcome, err)
	case action == "close":
		token, present, bad := railCloseHeaderToken(req)
		if present && bad {
			http.Error(w, "invalid close plan header", http.StatusBadRequest)
			return
		}
		if present {
			st, err := r.closeConversationWithRailPlan(req, id, token, local, own)
			writeAnswer(w, http.StatusOK, view(st), err)
			return
		}
		st, err := r.CloseConversation(id)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "settings/dashboard-control":
		if r.IsChild(id) {
			http.Error(w, "child session settings are fixed at spawn", http.StatusForbidden)
			return
		}
		var body dashboardControlRequest
		if !decodeStrictFields(w, req, &body, "dashboard_control_access") {
			return
		}
		if body.DashboardControlAccess == nil {
			writeAnswer(w, 0, nil, badRequest("dashboard_control_access must be a boolean"))
			return
		}
		st, err := r.SetDashboardControlAccess(id, *body.DashboardControlAccess)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "settings/permission":
		var body settingsRequest
		if !decodePermissionRequest(w, req, &body, true, "model", "effort", "conv_history_access", "computer_use_access", "computer_use_remote_access", "computer_use_remote_profile", "curl_access", "curl_slot_grants", "ext_chat_access", "dashboard_control_access") {
			return
		}
		level, ack, err := body.selection()
		strategy, strategyErr := body.approvalStrategy()
		if err == nil {
			err = strategyErr
		}
		if len(body.Strategy) != 0 && r.IsChild(id) {
			err = &requestError{status: http.StatusForbidden, msg: "child session approval strategy is fixed at spawn"}
		}
		if err == nil && body.Model != nil && *body.Model != "" && !modelPattern.MatchString(*body.Model) {
			err = badRequest("invalid model")
		}
		if err == nil && body.Effort != nil && *body.Effort != "" && !effortPattern.MatchString(*body.Effort) {
			err = badRequest("invalid effort")
		}
		if err == nil && r.IsChild(id) && (body.Model != nil || body.Effort != nil || body.DashboardControlAccess != nil) {
			err = &requestError{status: http.StatusForbidden, msg: "child session model and effort are fixed at spawn"}
		}
		if err == nil && body.CurlAccess != nil {
			if rec, ok := r.recordOf(id); ok && !rec.topLevelInteractiveLead() {
				err = &requestError{status: http.StatusForbidden, msg: "curl_access applies to top-level lead sessions only"}
			}
		}
		if err == nil && body.CurlSlotGrants != nil {
			_, err = normalizeCurlSlotGrants(*body.CurlSlotGrants)
			if rec, ok := r.recordOf(id); err == nil && ok && !rec.topLevelInteractiveLead() {
				err = curlSlotGrantsRefusal()
			}
		}
		if err == nil && r.IsChild(id) && body.ComputerUseAccess != nil {
			err = &requestError{status: http.StatusForbidden, msg: "computer_use_access applies to top-level lead sessions only"}
		}
		if err == nil && (body.ComputerUseRemoteAccess != nil || body.ComputerUseRemoteProfile != nil) {
			err = r.computerUseRemoteRequestRefusal(id, body.ComputerUseRemoteAccess, body.ComputerUseRemoteProfile)
		}
		if err == nil && r.IsChild(id) && body.ConvHistoryAccess != nil {
			err = &requestError{status: http.StatusForbidden, msg: "conv_history_access applies to lead sessions only"}
		}
		if err == nil && body.ExtChatAccess != nil {
			_, err = normalizeExtChatAccess(*body.ExtChatAccess)
			if err == nil && r.IsChild(id) {
				err = &requestError{status: http.StatusForbidden, msg: "ext_chat_access applies to lead sessions only"}
			}
		}
		var st State
		if err == nil && body.CurlSlotGrants != nil {
			// Grant writers lock outside the loop; see curl_grants.go.
			release := r.lockCurlSlotGrants()
			defer release()
		}
		if err == nil {
			st, err = r.companionChoiceAct(req.Context(), id, body.Model != nil || body.Effort != nil, func(c *conv, save func(string, *wsconfig.CompanionModelChoice) error) error {
				if body.DashboardControlAccess != nil && !c.rec.Lead {
					return badRequest("dashboard_control_access applies to a lead session only")
				}
				// Refuse an unknown or deleted grant before any setting commits.
				if body.CurlSlotGrants != nil {
					if err := c.precheckCurlSlotGrants(*body.CurlSlotGrants); err != nil {
						return err
					}
				}
				if save != nil && (body.Model != nil || body.Effort != nil) {
					if err := c.checkCompanionPermission(body, level, strategy, ack, true, true); err != nil {
						return err
					}
				}
				commit, err := c.prepareCompanionSettings(body.Model, body.Effort, save)
				if err != nil {
					return err
				}
				if save != nil && (body.Model != nil || body.Effort != nil) {
					if err := commit(); err != nil {
						return err
					}
				}
				if err := c.setPermissionSelection(level, strategy, true, ack); err != nil {
					return err
				}
				if body.Model != nil || body.Effort != nil {
					if save == nil {
						if err := commit(); err != nil {
							return err
						}
					}
				}
				if body.CurlAccess != nil {
					if err := c.setCurlAccess(*body.CurlAccess); err != nil {
						return err
					}
				}
				if body.CurlSlotGrants != nil {
					if err := c.commitCurlSlotGrants(*body.CurlSlotGrants, true); err != nil {
						return err
					}
				}
				if body.ComputerUseAccess != nil {
					if err := c.setComputerUseAccess(*body.ComputerUseAccess); err != nil {
						return err
					}
				}
				if body.ComputerUseRemoteAccess != nil {
					if err := c.setComputerUseRemoteAccess(*body.ComputerUseRemoteAccess, stringValue(body.ComputerUseRemoteProfile)); err != nil {
						return err
					}
				}
				if body.ExtChatAccess != nil {
					if err := c.setExtChatAccess(*body.ExtChatAccess); err != nil {
						return err
					}
				}
				if body.ConvHistoryAccess != nil {
					if err := c.setConvHistoryAccess(*body.ConvHistoryAccess); err != nil {
						return err
					}
				}
				if body.DashboardControlAccess != nil {
					if err := c.setDashboardControlAccess(*body.DashboardControlAccess); err != nil {
						return err
					}
				}
				return nil
			})
		}
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "settings":
		if r.IsChild(id) {
			http.Error(w, "child session settings are fixed at spawn", http.StatusForbidden)
			return
		}
		var body settingsRequest
		if !decodeRejectingNull(w, req, &body, "computer_use_remote_access", "computer_use_remote_profile") {
			return
		}
		if body.CurlAccess != nil {
			if rec, ok := r.recordOf(id); ok && !rec.topLevelInteractiveLead() {
				writeAnswer(w, 0, nil, &requestError{status: http.StatusForbidden, msg: "curl_access applies to top-level lead sessions only"})
				return
			}
		}
		if body.CurlSlotGrants != nil {
			if rec, ok := r.recordOf(id); ok && !rec.topLevelInteractiveLead() {
				writeAnswer(w, 0, nil, curlSlotGrantsRefusal())
				return
			}
			// Reject a malformed list before committing any other setting.
			if _, err := normalizeCurlSlotGrants(*body.CurlSlotGrants); err != nil {
				writeAnswer(w, 0, nil, err)
				return
			}
		}
		if body.present() {
			writeAnswer(w, 0, nil, badRequest("permission selection requires settings/permission"))
			return
		}
		if body.ComputerUseRemoteAccess != nil || body.ComputerUseRemoteProfile != nil {
			if err := r.computerUseRemoteRequestRefusal(id, body.ComputerUseRemoteAccess, body.ComputerUseRemoteProfile); err != nil {
				writeAnswer(w, 0, nil, err)
				return
			}
		}
		if body.WhiteboardSidecar != nil {
			// Rotation owns a single settings transaction. Never commit
			// unrelated changes before finding that the session is busy.
			if body.Model != nil || body.Effort != nil || body.PermissionMode != nil || body.ExtChatAccess != nil ||
				body.CurlAccess != nil || body.CurlSlotGrants != nil || body.ComputerUseAccess != nil || body.ComputerUseRemoteAccess != nil || body.ComputerUseRemoteProfile != nil ||
				body.ConvHistoryAccess != nil || body.DashboardControlAccess != nil {
				writeAnswer(w, 0, nil, badRequest("change whiteboard_sidecar separately"))
				return
			}
			enabled, err := body.sidecarEnabled()
			if err != nil {
				writeAnswer(w, 0, nil, err)
				return
			}
			st, err := r.SetWhiteboardSidecar(id, enabled)
			writeAnswer(w, http.StatusOK, view(st), err)
			return
		}
		var err error
		if body.Model != nil && *body.Model != "" && !modelPattern.MatchString(*body.Model) {
			err = badRequest("model %q must match %s", *body.Model, modelPattern.String())
		}
		if err == nil && body.Effort != nil && *body.Effort != "" && !effortPattern.MatchString(*body.Effort) {
			err = badRequest("effort %q must be a lowercase word", *body.Effort)
		}
		if err == nil && body.PermissionMode != nil {
			modes := LeadPermissionModes
			if rec, ok := r.recordOf(id); ok {
				modes = permissionModes(rec.Backend, []map[string]BackendRegistration{r.opts.Backends})
			}
			if !slices.Contains(modes, *body.PermissionMode) {
				err = categorized(ErrInvalidProfile, badRequest("permission_mode %q must be one of %s", *body.PermissionMode, strings.Join(modes, ", ")))
			}
		}
		if err == nil && body.ExtChatAccess != nil {
			_, err = normalizeExtChatAccess(*body.ExtChatAccess)
			if err == nil && r.IsChild(id) {
				err = &requestError{status: http.StatusForbidden, msg: "ext_chat_access applies to lead sessions only"}
			}
		}
		var st State
		if err == nil && body.CurlSlotGrants != nil {
			// Hold the grant writers' side from the precheck below through
			// publication, so a checked slot cannot be purged in between.
			release := r.lockCurlSlotGrants()
			defer release()
		}
		if err == nil {
			st, err = r.companionChoiceAct(req.Context(), id, body.Model != nil || body.Effort != nil, func(c *conv, save func(string, *wsconfig.CompanionModelChoice) error) error {
				if body.DashboardControlAccess != nil && !c.rec.Lead {
					return badRequest("dashboard_control_access applies to a lead session only")
				}
				// Refuse an unknown or deleted grant before any setting commits.
				if body.CurlSlotGrants != nil {
					if err := c.precheckCurlSlotGrants(*body.CurlSlotGrants); err != nil {
						return err
					}
				}
				if save != nil && (body.Model != nil || body.Effort != nil) {
					if err := c.checkCompanionPermission(body, "", "", false, false, local && own); err != nil {
						return err
					}
				}
				commit, err := c.prepareCompanionSettings(body.Model, body.Effort, save)
				if err != nil {
					return err
				}
				if save != nil && (body.Model != nil || body.Effort != nil) {
					if err := commit(); err != nil {
						return err
					}
				}
				if body.PermissionMode != nil {
					if err := c.setNativePermissionMode(*body.PermissionMode, local && own); err != nil {
						return err
					}
				}
				if body.Model != nil || body.Effort != nil {
					if save == nil {
						if err := commit(); err != nil {
							return err
						}
					}
				}
				if body.DashboardControlAccess != nil {
					if err := c.setDashboardControlAccess(*body.DashboardControlAccess); err != nil {
						return err
					}
				}
				return nil
			})
		}
		if err == nil && body.ExtChatAccess != nil {
			st, err = r.SetExtChatAccess(id, *body.ExtChatAccess)
		}
		if err == nil && body.CurlAccess != nil {
			st, err = r.SetCurlAccess(id, *body.CurlAccess)
		}
		if err == nil && body.CurlSlotGrants != nil {
			// Prechecked above under the grant writers' lock still held here;
			// SetCurlSlotGrants would re-take it.
			st, err = r.act(id, func(c *conv) error { return c.commitCurlSlotGrants(*body.CurlSlotGrants, true) })
		}
		if err == nil && body.ComputerUseAccess != nil {
			st, err = r.SetComputerUseAccess(id, *body.ComputerUseAccess)
		}
		if err == nil && body.ComputerUseRemoteAccess != nil {
			st, err = r.SetComputerUseRemoteAccess(id, *body.ComputerUseRemoteAccess, stringValue(body.ComputerUseRemoteProfile))
		}
		if err == nil && body.ConvHistoryAccess != nil {
			st, err = r.SetConvHistoryAccess(id, *body.ConvHistoryAccess)
		}
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "handoff":
		// Deprecated: Terminal handoff is deprecated and hidden from the UI
		// (261124-refactor-remove-terminal-handoff). Kept working for T0
		// compatibility until Phase 2 removal.
		st, err := r.HandOff(id)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "takeover":
		st, err := r.TakeOver(id)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "reopen":
		var body struct {
			Hidden bool `json:"hidden"`
		}
		if !decode(w, req, &body) {
			return
		}
		st, err := r.ReopenHidden(id, body.Hidden)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "quota-continuation":
		st, err := r.ScheduleQuotaContinuation(id)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "quota-continuation/cancel":
		st, err := r.CancelQuotaContinuation(id)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "companion-choice":
		var body companionChoiceRequest
		if !decodeCompanionChoice(w, req, &body) {
			return
		}
		st, err := r.setCompanionChoice(req.Context(), id, body, local && own)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "harness":
		var body HarnessSwitchSpec
		if !decode(w, req, &body) {
			return
		}
		st, err := r.switchHarness(req.Context(), id, body, true)
		writeAnswer(w, http.StatusOK, view(st), err)
	case action == "grants/revoke":
		var body struct {
			GrantID string `json:"grant_id"`
		}
		if !decodeStrictFields(w, req, &body, "grant_id") {
			return
		}
		st, err := r.RevokeOwnerGrant(id, body.GrantID)
		writeAnswer(w, http.StatusOK, view(st), err)
	case strings.HasPrefix(action, "approvals/"):
		var body approvalRequest
		if !decode(w, req, &body) {
			return
		}
		if body.Behavior != "allow" && body.Behavior != "deny" {
			writeAnswer(w, 0, nil, badRequest("behavior must be \"allow\" or \"deny\"; got %q", body.Behavior))
			return
		}
		st, err := r.AnswerApprovalWithNonce(id, strings.TrimPrefix(action, "approvals/"), body.Behavior == "allow", body.Message, body.Nonce)
		writeAnswer(w, http.StatusOK, view(st), err)
	default:
		http.Error(w, "unknown agent route", http.StatusNotFound)
	}
}

// leadControl reports whether action is one of a lead session's control
// writes, which take the trusted gate; send and interrupt do not.
func leadControl(action string) bool {
	return action == "stop" || action == "restart" || action == "auth-refresh" || action == "apply-workflow-mode" || action == "workflow-settings" || action == "close" || action == "close-preview" || action == "close-outcome" || action == "settings" || action == "quota-continuation" || action == "quota-continuation/cancel" || action == "harness" || action == "grants/revoke" || strings.HasPrefix(action, "approvals/")
}

// leadMove reports whether action moves a lead session between the daemon
// and a terminal. These take the trusted gate whatever id they name.
func leadMove(action string) bool {
	return action == "handoff" || action == "takeover" || action == "reopen" || action == "hide" || action == "unhide"
}

// writeAllowed is the POST rule: a JSON body, and no Origin or the
// daemon's own.
func writeAllowed(req *http.Request) bool {
	mt, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return false
	}
	origin, ok := req.Header["Origin"]
	if !ok {
		return true
	}
	if len(origin) != 1 || origin[0] == "" || origin[0] == "null" {
		return false
	}
	u, err := url.Parse(origin[0])
	if err != nil || u.Scheme != "http" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return false
	}
	return strings.EqualFold(u.Host, req.Host)
}

// decode reads a JSON body into v; an empty body is an empty object.
func decode(w http.ResponseWriter, req *http.Request, v any) bool {
	raw, err := io.ReadAll(io.LimitReader(req.Body, requestBodyLimit+1))
	if err != nil {
		http.Error(w, "request body unreadable", http.StatusBadRequest)
		return false
	}
	if len(raw) > requestBodyLimit {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return false
	}
	if strings.TrimSpace(string(raw)) == "" {
		return true
	}
	if err := json.Unmarshal(raw, v); err != nil {
		http.Error(w, "malformed JSON body: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// decodeStrictFields requires a JSON object containing only fields, with no
// null values, and unmarshals it into v.
func decodeStrictFields(w http.ResponseWriter, req *http.Request, v any, fields ...string) bool {
	var raw json.RawMessage
	if !decode(w, req, &raw) {
		return false
	}
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		http.Error(w, "request requires a JSON object", http.StatusBadRequest)
		return false
	}
	allowed := make(map[string]bool, len(fields))
	for _, field := range fields {
		allowed[field] = true
	}
	for key, value := range obj {
		if !allowed[key] || strings.TrimSpace(string(value)) == "null" {
			http.Error(w, "unknown or null field: "+key, http.StatusBadRequest)
			return false
		}
	}
	if err := json.Unmarshal(raw, v); err != nil {
		http.Error(w, "malformed JSON body: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// Only selection variants reject unknown fields; legacy native decoding stays permissive.
// decodeRejectingNull is decode that also refuses an explicit JSON null for
// the named keys, which the lenient decoder would otherwise read as absent.
func decodeRejectingNull(w http.ResponseWriter, req *http.Request, v any, keys ...string) bool {
	var raw json.RawMessage
	if !decode(w, req, &raw) {
		return false
	}
	if len(raw) == 0 {
		return true
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		for _, key := range keys {
			if value, ok := obj[key]; ok && string(value) == "null" {
				http.Error(w, key+" must not be null", http.StatusBadRequest)
				return false
			}
		}
	}
	if err := json.Unmarshal(raw, v); err != nil {
		http.Error(w, "malformed JSON body: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func decodePermissionRequest(w http.ResponseWriter, req *http.Request, v any, strict bool, fields ...string) bool {
	var raw json.RawMessage
	if !decode(w, req, &raw) {
		return false
	}
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if strict {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil || obj == nil {
			http.Error(w, "selection requires a JSON object", http.StatusBadRequest)
			return false
		}
		allowed := map[string]bool{"permission_level": true, "permission_full_ack": true, "approval_strategy": true}
		for _, field := range fields {
			allowed[field] = true
		}
		for key, value := range obj {
			if !allowed[key] || string(value) == "null" {
				http.Error(w, "unknown or null selection field: "+key, http.StatusBadRequest)
				return false
			}
		}
	}
	if err := json.Unmarshal(raw, v); err != nil {
		http.Error(w, "malformed JSON body: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func writeAnswer(w http.ResponseWriter, status int, value any, err error) {
	if err != nil {
		if errors.Is(err, wsconfig.ErrDisabledHarness) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		var re *requestError
		if errors.As(err, &re) {
			http.Error(w, re.msg, re.status)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
