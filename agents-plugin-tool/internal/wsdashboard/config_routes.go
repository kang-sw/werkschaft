package wsdashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsweather"
)

// ConfigBackend connects the dashboard to the daemon-owned catalog and
// session store. Session keys returned internally are never response fields.
type ConfigBackend struct {
	HarnessInstructionHarnesses func() []string
	HarnessInstructionsChanged  func()
	// WorkflowModeChanged re-settles hosted leads' launch-pin
	// projections after a workflow.mode write; the MCP settings
	// backend's Changed callback invokes it (cmd wires the runner).
	WorkflowModeChanged func()
	Catalog             *wsconfigservice.Catalog
	Options             wsconfig.Options
	Structured          map[string]json.RawMessage
	Session             func(Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool)
	OrchestrateWarning  func(string) string
	IsLead              func(Registration) bool
	Changed             func(string)
	LoadCompanion       func() (CompanionConfig, error)
	LoadWeather         func() (wsweather.Config, error)
	// LoadAuditLimits reads the audit store knobs once at daemon start,
	// clamped to a valid set with one warning per change.
	LoadAuditLimits func() (wsauditstore.Limits, []string, error)
	// LoadSessionRetention is read once at daemon start, like the audit knobs.
	LoadSessionRetention func() time.Duration
	// LoadBootstrapAlarmOff reads the global bootstrap_alarm setting ("off" ->
	// true) at daemon start and on global config invalidation.
	LoadBootstrapAlarmOff func() bool
	// TierRouting describes the agent.tier_routing graph of scope (global or
	// project; opts is the request's resolved options) for draft (nil: the
	// scope's stored value; JSON null: cleared) with traces resolved in sim
	// (the simulated caller and root-lead harnesses and optional launch
	// bundles), from the daemon's own graph and resolver. Nil on a backend
	// without the graph.
	TierRouting func(opts wsconfig.Options, scope wsconfig.Scope, draft json.RawMessage, sim wsconfig.TierContext) (any, error)
}

type configContext struct {
	Worktree string `json:"worktree"`
	Session  string `json:"session"`
}

type configSelection struct {
	Scope   wsconfig.Scope `json:"scope"`
	Target  string         `json:"target"`
	Context configContext  `json:"context"`
}

type configSnapshot struct {
	configSelection
	Path                  *string                 `json:"path"`
	LegacyCopy            *wsconfig.LegacyCopy    `json:"legacy_copy,omitempty"`
	SessionHarness        string                  `json:"session_harness,omitempty"`
	Entries               []wsconfigservice.Entry `json:"entries"`
	Companion             CompanionConfig         `json:"companion"`
	GlobalWorkflowMode    globalWorkflowMode      `json:"global_workflow_mode"`
	WorkspaceWorkflowMode workspaceWorkflowMode   `json:"workspace_workflow_mode"`
	Modes                 []workflowModeMeta      `json:"modes"`
	// WorkspaceWorkflowPreferSubagent is the selected workspace's effective
	// non-session workflow.prefer_subagent ("on" or "off"); see
	// workspacePreferSubagent.
	WorkspaceWorkflowPreferSubagent string `json:"workspace_workflow_prefer_subagent"`
}

type configRequest struct {
	configSelection
	Key       string            `json:"key"`
	Selectors map[string]string `json:"selectors"`
	Value     json.RawMessage   `json:"value"`
	// Badges is a complete replacement accompanying a Global graph save.
	Badges json.RawMessage `json:"badges,omitempty"`
	// TierBadges is a complete per-tier override replacement accompanying a Global graph save.
	TierBadges json.RawMessage `json:"tier_badges,omitempty"`
	// Revision is required for graph edits; badge-only edits may also supply
	// it. Both compare the graph view's revision inside the Global file lock.
	Revision     *string `json:"revision,omitempty"`
	BundleRename *struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"bundle_rename,omitempty"`
}

type configWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type configResult struct {
	Entry                 wsconfigservice.Entry          `json:"entry"`
	Affected              []wsconfigservice.Entry        `json:"affected_entries"`
	ProjectReferencesLeft []wsconfig.TierBundleReference `json:"project_references_left,omitempty"`
	Warnings              []configWarning                `json:"warnings"`
}

type configError struct {
	status  int
	code    string
	message string
}

var (
	badConfigRequest    = configError{400, "invalid_request", "Invalid setting, value, scope or selector."}
	badConfigContext    = configError{400, "invalid_context", "The selected inspection context is unavailable or does not match."}
	configTargetMissing = configError{404, "target_not_found", "The selected settings target is unavailable."}
	configForbidden     = configError{403, "forbidden", "Settings require local dashboard access."}
	configUnsupported   = configError{409, "scope_unsupported", "This setting cannot be changed in the selected scope."}
	configUnavailable   = configError{500, "config_error", "The configuration could not be loaded or saved."}
	// The graph editor saves a whole graph built from the copy it loaded;
	// these refuse a save that does not name that copy's revision or whose
	// copy is no longer the stored one, so a concurrent edit is never lost.
	tierRoutingNoRevision = configError{400, "invalid_request", "Saving agent.tier_routing needs the revision of the graph it edits. Reload the graph and apply the edit again."}
	tierRoutingStale      = configError{409, "stale_revision", "The tier routing graph changed since it was loaded. Nothing was saved; the graph has been reloaded, so apply the edit again."}
)

func writeConfigError(w http.ResponseWriter, failure configError) {
	writeJSON(w, failure.status, map[string]configWarning{"error": {Code: failure.code, Message: failure.message}})
}

func configRouteMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == method || (method == http.MethodGet && r.Method == http.MethodHead) {
		return true
	}
	w.Header().Set("Allow", method)
	writeConfigError(w, configError{405, "method_not_allowed", "HTTP method not allowed."})
	return false
}

func queryConfigSelection(r *http.Request) (configSelection, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return configSelection{}, false
	}
	for _, key := range []string{"scope", "target", "worktree", "session"} {
		if len(query[key]) > 1 {
			return configSelection{}, false
		}
	}
	scope := wsconfig.Scope(query.Get("scope"))
	if scope == "" {
		scope = wsconfig.ScopeGlobal
	}
	return configSelection{Scope: scope, Target: query.Get("target"), Context: configContext{
		Worktree: query.Get("worktree"), Session: query.Get("session"),
	}}, true
}

type configResolved struct {
	opts          wsconfig.Options
	path          *string
	session       Registration
	targetSession Registration
	targetRoot    string
	// plainCandidate is a verified plain-folder candidate from the rail
	// inventory (never a client-supplied path); "" means no probe.
	plainCandidate string
}

type configWorktree struct {
	path, workspace string
	// repo is the rail workspace's trusted classification: the worktree
	// belongs to a Git repository (true) or is a plain folder (false).
	repo bool
}

func settingsID(kind, root string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + filepath.Clean(root)))
	return hex.EncodeToString(sum[:])
}

func (w RailWorkspace) SettingsID() string { return settingsID("workspace", w.Path) }
func (w RailWorktree) SettingsID() string  { return settingsID("worktree", w.Path) }

// SettingsWorktree is the settings ID of the worktree or plain folder the
// rail placed the session under, the bound worktree its gear opens with.
func (r RailRow) SettingsWorktree() string {
	if r.settingsWorktree != "" {
		return r.settingsWorktree
	}
	return settingsID("worktree", r.Project)
}

// settingsTargets indexes the rail inventory: workspaces and worktrees by
// settings ID, and each listed session's bound worktree ID by reply ID, from
// the same membership the rail's gears are rendered from.
func (d *Daemon) settingsTargets() (map[string]string, map[string]configWorktree, map[string]string) {
	workspaces := make(map[string]string)
	worktrees := make(map[string]configWorktree)
	sessions := make(map[string]string)
	// Use the rail's daemon-maintained inventory. No browser input is
	// interpreted as a path or used to enumerate the filesystem.
	view := d.railBaseView(d.pagesIn("en"))
	for _, workspace := range view.Workspaces {
		id := workspace.SettingsID()
		workspaces[id] = workspace.Path
		for _, worktree := range workspace.Worktrees {
			worktrees[worktree.SettingsID()] = configWorktree{path: worktree.Path, workspace: id, repo: workspace.Repo}
		}
		if !workspace.Repo {
			worktrees[settingsID("worktree", workspace.Path)] = configWorktree{path: workspace.Path, workspace: id, repo: workspace.Repo}
		}
		for _, row := range workspace.AllSessions() {
			sessions[row.ReplyID] = row.SettingsWorktree()
		}
	}
	return workspaces, worktrees, sessions
}

func (d *Daemon) settingsSession(id string) (Registration, bool) {
	if d.index == nil || !ValidReplyID(id) {
		return Registration{}, false
	}
	session, ok := d.index.Session(id)
	return session.Registration, ok && session.Live && !session.Unlisted
}

func (d *Daemon) resolveConfig(selection configSelection) (configResolved, configError) {
	var result configResolved
	if d.config == nil || d.config.Catalog == nil {
		return result, configUnavailable
	}
	result.opts = d.config.Options
	// Request selection alone anchors the inspected clone and repo layers.
	result.opts.ProjectRoot, result.opts.RepoRoot = "", ""
	var workspaces map[string]string
	var worktrees map[string]configWorktree
	var sessionWorktrees map[string]string
	if selection.Context.Worktree != "" || (selection.Scope == wsconfig.ScopeProject && selection.Target != "") || selection.Scope == wsconfig.ScopeRepo {
		workspaces, worktrees, sessionWorktrees = d.settingsTargets()
	}
	var path string
	var err error
	switch selection.Scope {
	case wsconfig.ScopeBuiltin:
		if selection.Target != "" {
			return result, badConfigRequest
		}
	case wsconfig.ScopeGlobal:
		if selection.Target != "" {
			return result, badConfigRequest
		}
		path, err = wsconfig.GlobalPath(result.opts)
	case wsconfig.ScopeProject:
		if selection.Target != "" {
			root, ok := workspaces[selection.Target]
			if !ok {
				return result, configTargetMissing
			}
			result.opts.ProjectRoot = root
		} else if selection.Context.Worktree == "" {
			return result, configTargetMissing
		}
	case wsconfig.ScopeRepo:
		worktree, ok := worktrees[selection.Target]
		if !ok {
			return result, configTargetMissing
		}
		result.targetRoot = worktree.path
		target := result.opts
		target.RepoRoot = worktree.path
		path, _ = wsconfig.RepoPath(target)
	case wsconfig.ScopeSession:
		var ok bool
		result.targetSession, ok = d.settingsSession(selection.Target)
		if !ok {
			return result, configTargetMissing
		}
	default:
		return result, badConfigRequest
	}
	ctx := selection.Context
	if ctx.Worktree != "" {
		worktree, ok := worktrees[ctx.Worktree]
		if !ok ||
			(selection.Scope == wsconfig.ScopeProject && selection.Target != "" && worktree.workspace != selection.Target) ||
			(selection.Scope == wsconfig.ScopeRepo && ctx.Worktree != selection.Target) {
			return result, badConfigContext
		}
		result.opts.RepoRoot = worktree.path
		if !worktree.repo {
			result.plainCandidate = worktree.path
		}
	} else if selection.Scope == wsconfig.ScopeProject && selection.Target != "" {
		if worktree, ok := worktrees[settingsID("worktree", result.opts.ProjectRoot)]; ok && worktree.workspace == selection.Target && !worktree.repo {
			result.plainCandidate = result.opts.ProjectRoot
		}
	}
	if ctx.Session != "" {
		session, ok := d.settingsSession(ctx.Session)
		if !ok || ctx.Worktree == "" || sessionWorktrees[ctx.Session] != ctx.Worktree {
			return result, badConfigContext
		}
		result.session = session
	}
	if selection.Scope == wsconfig.ScopeSession && (ctx.Session != selection.Target || ctx.Worktree == "") {
		return result, badConfigContext
	}
	if selection.Scope == wsconfig.ScopeProject {
		if result.opts.ProjectRoot == "" {
			result.opts.ProjectRoot = result.opts.RepoRoot
		}
		path, err = wsconfig.Path(result.opts)
	}
	if err != nil {
		return result, configUnavailable
	}
	if path != "" {
		result.path = &path
	}
	return result, configError{}
}

func (d *Daemon) configLayers(resolved configResolved) (wsconfigservice.Layers, wsconfig.SessionWriter, string, configError) {
	files, err := wsconfig.FileLayers(resolved.opts)
	if err != nil {
		return wsconfigservice.Layers{}, nil, "", configUnavailable
	}
	agents, err := wsconfig.LoadAgentTierConfig(resolved.opts)
	if err != nil {
		return wsconfigservice.Layers{}, nil, "", configUnavailable
	}
	layers := wsconfigservice.Layers{Files: files, Structured: d.config.Structured, Agents: &agents}
	var writer wsconfig.SessionWriter
	var key string
	if resolved.session.ReplyID != "" {
		if d.config.Session != nil {
			layers.Session, writer, key, layers.SessionAvailable = d.config.Session(resolved.session)
		}
		if !layers.SessionAvailable {
			failure := badConfigContext
			if resolved.targetSession.ReplyID != "" {
				failure = configTargetMissing
			}
			return layers, nil, "", failure
		}
	}
	return layers, writer, key, configError{}
}

func (d *Daemon) handleSettings(w http.ResponseWriter, r *http.Request) {
	if !configRouteMethod(w, r, http.MethodGet) {
		return
	}
	if !localBrowseViewer(r) {
		writeConfigError(w, configForbidden)
		return
	}
	sel, ok := queryConfigSelection(r)
	failure := badConfigRequest
	if ok {
		_, failure = d.resolveConfig(sel)
	}
	if failure.status != 0 && !loginNavigationRequest(r) {
		writeConfigError(w, failure)
		return
	}
	if framedRequest(r) {
		snap := wsdevassets.Current()
		lang, _ := requestLang(r)
		_, isBrowserCred := d.credentials.(browserCredentialStore)
		hasAccount := isBrowserCred || d.accountSlots != nil || d.piRuntime != nil
		xtermFile := ""
		if localViewer(r) && d.holders != nil {
			xtermFile, _ = XtermAsset()
		}
		html, err := renderSettingsPageFor(snap, lang, requestTheme(r), hasAccount, xtermFile)
		if err != nil {
			if writeLiveAssetError(w, r, snap, err, true) {
				return
			}
			writeConfigError(w, configUnavailable)
			return
		}
		admitShellFrame(w, sessionPageCSP(true))
		status := http.StatusOK
		if failure.status != 0 {
			status = failure.status
		}
		writeHTMLStatus(w, status, html)
		return
	}
	status := http.StatusOK
	if failure.status != 0 {
		status = failure.status
	}
	d.serveShellStatus(w, r, nil, "/?frame=1", status)
}

func (d *Daemon) handleConfigSnapshot(w http.ResponseWriter, r *http.Request) {
	if !configRouteMethod(w, r, http.MethodGet) {
		return
	}
	if !localBrowseViewer(r) {
		writeConfigError(w, configForbidden)
		return
	}
	sel, ok := queryConfigSelection(r)
	if !ok {
		writeConfigError(w, badConfigRequest)
		return
	}
	resolved, failure := d.resolveConfig(sel)
	if failure.status != 0 {
		writeConfigError(w, failure)
		return
	}
	layers, _, _, failure := d.configLayers(resolved)
	if failure.status != 0 {
		writeConfigError(w, failure)
		return
	}
	var legacyCopy *wsconfig.LegacyCopy
	if sel.Scope == wsconfig.ScopeProject {
		legacyCopy = layers.Files[wsconfig.ScopeProject].LegacyCopy
	}
	globalMode, workspaceMode, modes := workflowModeSnapshot(resolved, layers)
	writeJSON(w, http.StatusOK, configSnapshot{
		configSelection:       sel,
		LegacyCopy:            legacyCopy,
		Path:                  resolved.path,
		SessionHarness:        strings.ToLower(strings.TrimSpace(resolved.session.Harness)),
		Entries:               d.config.Catalog.Entries(sel.Scope, layers),
		Companion:             d.companion.current().config,
		GlobalWorkflowMode:    globalMode,
		WorkspaceWorkflowMode: workspaceMode,
		Modes:                 modes,

		WorkspaceWorkflowPreferSubagent: workspacePreferSubagent(layers),
	})
}

func decodeConfigRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	return decoder.Decode(target) == nil && decoder.Decode(new(any)) == io.EOF
}

func (d *Daemon) handleConfigMutation(w http.ResponseWriter, r *http.Request) {
	if !configRouteMethod(w, r, http.MethodPost) {
		return
	}
	if local, own := TrustedWrite(r); !local || !own {
		writeConfigError(w, configForbidden)
		return
	}
	var request configRequest
	if !decodeConfigRequest(w, r, &request) {
		writeConfigError(w, badConfigRequest)
		return
	}
	action := strings.TrimPrefix(r.URL.Path, "/api/config/")
	globalEdit := request.Key == wsconfig.ItemAgentTierRouting && request.Scope == wsconfig.ScopeGlobal
	if (request.Badges != nil || request.TierBadges != nil) && (!globalEdit || action != "set") {
		writeConfigError(w, badConfigRequest)
		return
	}
	resolved, failure := d.resolveConfig(request.configSelection)
	if failure.status != 0 {
		writeConfigError(w, failure)
		return
	}
	if request.Scope == wsconfig.ScopeRepo || request.Scope == wsconfig.ScopeBuiltin {
		writeConfigError(w, configUnsupported)
		return
	}
	var projectReferencesLeft []wsconfig.TierBundleReference
	var globalDraft wsconfig.TierRouting
	if request.BundleRename != nil && (!globalEdit || action != "set") {
		writeConfigError(w, badConfigRequest)
		return
	}
	if globalEdit && action == "set" {
		var err error
		globalDraft, err = wsconfig.ParseTierRouting(request.Value)
		if err != nil {
			writeConfigError(w, configError{400, "invalid_request", err.Error()})
			return
		}
		if rename := request.BundleRename; rename != nil {
			err = wsconfig.RenameGlobalTierBundle(&globalDraft, rename.From, rename.To)
			if err != nil {
				writeConfigError(w, configError{400, "invalid_request", err.Error()})
				return
			}
			request.Value, err = json.Marshal(globalDraft)
			if err != nil {
				writeConfigError(w, configUnavailable)
				return
			}
		}
	}
	if request.Badges != nil {
		if _, err := wsconfig.ValidateTierRoutingBadgesForRouting(request.Badges, request.Value); err != nil {
			writeConfigError(w, configError{400, "invalid_request", err.Error()})
			return
		}
	}
	if request.TierBadges != nil {
		if _, err := wsconfig.ValidateTierRoutingTierBadgesForRouting(request.TierBadges, request.Value); err != nil {
			writeConfigError(w, configError{400, "invalid_request", err.Error()})
			return
		}
	}
	var value any
	if request.Value != nil {
		dec := json.NewDecoder(strings.NewReader(string(request.Value)))
		dec.UseNumber()
		if action == "reset" || dec.Decode(&value) != nil {
			writeConfigError(w, badConfigRequest)
			return
		}
	}
	mutation, err := d.config.Catalog.Validate(request.Scope, wsconfigservice.Operation{Key: request.Key, Selectors: request.Selectors, Action: action, Value: value})
	if err != nil {
		var invalid wsconfigservice.InvalidValue
		switch {
		case errors.Is(err, wsconfigservice.ErrScope):
			writeConfigError(w, configUnsupported)
		case request.Key == wsconfig.ItemAgentTierRouting && errors.As(err, &invalid):
			// The graph editor shows why a save was refused (a cycle, the
			// hop limit, an unknown target) beside the draft.
			writeConfigError(w, configError{400, "invalid_request", invalid.Reason.Error()})
		default:
			writeConfigError(w, badConfigRequest)
		}
		return
	}
	if mutation.Action == "set" && !mutation.IsStructured {
		mutation.Scalar = wsconfig.DirectTierSelectorValue(mutation.Key, mutation.Scalar)
	}
	mutation.TierRoutingBadges = request.Badges
	mutation.TierRoutingTierBadges = request.TierBadges
	if request.BundleRename != nil {
		mutation.TierBundleRename = &wsconfig.TierBundleRename{From: request.BundleRename.From, To: request.BundleRename.To}
	}
	if mutation.Key == wsconfig.ItemAgentTierRouting || ((mutation.Key == wsconfig.ItemAgentTierRoutingBadges || mutation.Key == wsconfig.ItemAgentTierRoutingTierBadges) && request.Revision != nil) {
		if request.Revision == nil {
			writeConfigError(w, tierRoutingNoRevision)
			return
		}
		// The shared structured writer compares the revision with the file it
		// read under the config file lock, so no other writer (another save,
		// config.tune in any process) can land between compare and write.
		atRevision := wsconfig.TierRoutingAt(*request.Revision)
		mutation.Precondition = atRevision
		if globalEdit {
			mutation.Precondition = func(current wsconfig.Config) error {
				if err := atRevision(current); err != nil {
					return err
				}
				prior, _ := wsconfig.ParseTierRouting(current.StructuredOverrides[request.Key])
				if request.BundleRename == nil && !tierBundleRemoved(prior.Bundles, globalDraft.Bundles) {
					return nil
				}
				project, err := wsconfig.LoadTierRoutingStored(resolved.opts, wsconfig.ScopeProject)
				if err != nil && request.BundleRename != nil {
					return err
				}
				if rename := request.BundleRename; rename != nil {
					if _, exists := prior.Bundles[rename.From]; !exists {
						return fmt.Errorf("%w: bundle %q is absent from the saved Global graph", wsconfig.ErrTierRoutingWrite, rename.From)
					}
					if project.Routing.ShadowsBundle(rename.To) {
						return fmt.Errorf("%w: the loaded Project shadows %q", wsconfig.ErrTierRoutingWrite, rename.To)
					}
					projectReferencesLeft = nil
					if !project.Routing.ShadowsBundle(rename.From) {
						projectReferencesLeft = project.Routing.BundleReferences(wsconfig.ScopeProject, rename.From)
					}
				}
				for name := range prior.Bundles {
					if _, exists := globalDraft.Bundles[name]; exists || (request.BundleRename != nil && name == request.BundleRename.From) {
						continue
					}
					if !project.Routing.ShadowsBundle(name) && len(project.Routing.BundleReferences(wsconfig.ScopeProject, name)) != 0 {
						return fmt.Errorf("%w: the loaded Project still references bundle %q", wsconfig.ErrTierRoutingWrite, name)
					}
				}
				return nil
			}
		}
	}
	layers, writer, key, failure := d.configLayers(resolved)
	if failure.status != 0 {
		writeConfigError(w, failure)
		return
	}
	if d.beforeConfigWrite != nil {
		d.beforeConfigWrite(mutation.Key)
	}
	if err := mutation.Apply(request.Scope, resolved.opts, key, writer); err != nil {
		var invalid wsconfigservice.InvalidValue
		if errors.Is(err, wsconfig.ErrTierRoutingStale) {
			writeConfigError(w, tierRoutingStale)
		} else if errors.As(err, &invalid) || errors.Is(err, wsconfig.ErrTierRoutingWrite) {
			writeConfigError(w, configError{400, "invalid_request", err.Error()})
		} else {
			writeConfigError(w, configUnavailable)
		}
		return
	}
	if d.config.Changed != nil {
		d.config.Changed(mutation.Key)
	}
	if isAgentGlobalConfigKey(mutation.Key) {
		d.reloadAgentGlobalConfig()
	}
	if mutation.Key == wsconfig.ItemBootstrapAlarm {
		d.loadBootstrapAlarm()
	}
	if IsWeatherConfigKey(mutation.Key) {
		if err := d.refreshWeather(); err != nil {
			fmt.Fprintf(d.log, "dashboard: refresh weather settings: %v\n", err)
		}
	}
	if IsCompanionConfigKey(mutation.Key) || mutation.Key == wsconfig.ItemWorkflowLang {
		if err := d.refreshCompanion(); err != nil {
			fmt.Fprintf(d.log, "dashboard: refresh companion settings: %v\n", err)
		}
		if mutation.Key == wsconfig.ItemWorkflowLang && request.Scope != wsconfig.ScopeGlobal {
			// Global workflow.lang edits already notify via refreshCompanion;
			// project/session-scoped edits may still change Brain's voice_by_lang.
			// The fingerprint guard makes unrelated scopes a no-op.
			d.notifyCompanionPersonaChanged()
		}
	}
	warnings := []configWarning{}
	if refreshed, _, _, failure := d.configLayers(resolved); failure.status == 0 {
		layers = refreshed
	} else {
		layers = mutation.AfterWrite(request.Scope, layers)
		warnings = append(warnings, configWarning{"refresh_failed", "Saved. Reload settings to refresh the resolved layers."})
	}
	if mutation.Key == wsconfig.ItemWorkflowProfile && mutation.Scalar == "orchestrate" && d.config.OrchestrateWarning != nil {
		if message := d.config.OrchestrateWarning(mutation.Selectors["harness"]); message != "" {
			warnings = append(warnings, configWarning{"unverified_harness", strings.TrimSpace(message)})
		}
	}
	entry := d.config.Catalog.Entry(mutation.Key, mutation.Selectors, request.Scope, layers)
	affected := d.config.Catalog.AffectedEntries(mutation, request.Scope, layers)
	writeJSON(w, http.StatusOK, configResult{Entry: entry, Affected: affected, Warnings: warnings, ProjectReferencesLeft: projectReferencesLeft})
}

func tierBundleRemoved(prior, next map[string]wsconfig.TierBundle) bool {
	for name := range prior {
		if _, ok := next[name]; !ok {
			return true
		}
	}
	return false
}

// tierRoutingRequest is a draft preview: the candidate agent.tier_routing
// value (JSON null: the scope's stored value cleared, a project then
// inheriting the global graph) and the caller harness its traces resolve for,
// with optional simulation context: a root harness and the caller and lead
// launch bundles explicit @caller/@lead targets try first. The dashboard UI
// sends none of them; they serve API callers.
// The embedded selection names the scope the draft belongs to; it defaults to
// global, so a preview without one is the earlier global preview.
type tierRoutingRequest struct {
	configSelection
	Harness      string          `json:"harness"`
	LeadHarness  string          `json:"lead_harness,omitempty"`
	CallerBundle string          `json:"caller_bundle,omitempty"`
	LeadBundle   string          `json:"lead_bundle,omitempty"`
	Value        json.RawMessage `json:"value"`
}

var configNoTierRouting = configError{404, "upgrade_required", "This daemon has no tier routing graph."}

// handleTierRouting serves the stored agent.tier_routing graph (GET
// ?harness=) and a draft's preview (POST .../preview), both described by the
// daemon's validation and resolver, so the editor's layout, inline errors,
// and traces are what agent.spawn would do. A preview never writes; saving
// goes through /api/config/set, which validates again.
func (d *Daemon) handleTierRouting(w http.ResponseWriter, r *http.Request) {
	preview := strings.HasSuffix(r.URL.Path, "/preview")
	method := http.MethodGet
	if preview {
		method = http.MethodPost
	}
	if !configRouteMethod(w, r, method) {
		return
	}
	if preview {
		if local, own := TrustedWrite(r); !local || !own {
			writeConfigError(w, configForbidden)
			return
		}
	} else if !localBrowseViewer(r) {
		writeConfigError(w, configForbidden)
		return
	}
	if d.config == nil || d.config.TierRouting == nil {
		writeConfigError(w, configNoTierRouting)
		return
	}
	var request tierRoutingRequest
	if preview {
		if !decodeConfigRequest(w, r, &request) || len(request.Value) == 0 {
			writeConfigError(w, badConfigRequest)
			return
		}
	} else {
		request.Harness = r.URL.Query().Get("harness")
		request.LeadHarness = r.URL.Query().Get("lead_harness")
		request.CallerBundle = r.URL.Query().Get("caller_bundle")
		request.LeadBundle = r.URL.Query().Get("lead_bundle")
		sel, ok := queryConfigSelection(r)
		if !ok {
			writeConfigError(w, badConfigRequest)
			return
		}
		request.configSelection = sel
	}
	// A request naming no scope edits the global graph, as before the editor
	// had a project scope; only these two layers store the value.
	if request.Scope == "" {
		request.Scope = wsconfig.ScopeGlobal
	}
	if !wsconfig.TierRoutingScope(request.Scope) {
		writeConfigError(w, configUnsupported)
		return
	}
	resolved, failure := d.resolveConfig(request.configSelection)
	if failure.status != 0 {
		writeConfigError(w, failure)
		return
	}
	view, err := d.config.TierRouting(resolved.opts, request.Scope, request.Value, wsconfig.TierContext{
		CallerHarness: request.Harness, LeadHarness: request.LeadHarness, CallerBundle: request.CallerBundle, LeadBundle: request.LeadBundle,
	})
	if err != nil {
		if errors.Is(err, wsconfigservice.ErrScope) {
			writeConfigError(w, configUnsupported)
			return
		}
		writeConfigError(w, configUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
