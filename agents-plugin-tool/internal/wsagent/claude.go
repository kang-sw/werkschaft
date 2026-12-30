package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/claudeagents"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The adapter's status band performs this keyed read outside model calls.
const prepareAdapterStatusSetting = "claude.status_band_enabled"

// ClaudeBackend runs Claude Code headless: print mode with stream-json in
// and out and stdin held open, one process per conversation. It keeps
// Claude Code's own system prompt and appends the composed instruction file
// (--append-system-prompt-file); it never passes --bare (which drops the
// subscription login) or --system-prompt.
type ClaudeBackend struct {
	// Command is the claude executable; empty looks up "claude" on PATH.
	Command string
}

func (b ClaudeBackend) registration() (string, BackendRegistration) {
	return BackendClaude, BackendRegistration{
		EscalationAdapter:    claudeEscalationAdapter,
		ApprovalCapabilities: ApprovalCapabilities{NativeClassification: true, PendingApproval: true},
		Binary:               &HarnessBinaryRegistration{ConfigKey: "dashboard.harness_binary_claude", Directories: []string{"%USERPROFILE%/.claude/local", "~/.claude/local"}},
		WebResearch:          WebResearchPolicy{Priority: 1},
		Backend:              b,
		LeadProfile:          LeadProfileClaude,
		PermissionModes:      LeadPermissionModes,
		PermissionLevels:     LeadPermissionLevels(),
		Catalog:              ClaudeCatalog(),
		ManualHarness:        BackendClaude,
		PlaybookCommands:     true,
		WorkerCapable:        true,
		WorkerProfile:        AgentWorkerProfile(BackendClaude),
		WorkerHTTPMCP:        true,
		Permission:           claudePermissionPolicy(),
		Lifecycle: LifecyclePolicy{
			FileWriteTools:              true,
			AsyncResumeErrors:           true,
			ResumeReappliesInstructions: true, // --append-system-prompt-file is read on every launch.
			ComposedLeadInstructions:    true,
			LeadHTTPMCP:                 true,
			// Without a route a Claude lead runs the same server over stdio
			// (its --mcp-config entry).
			LeadStdioFallback: true,
			RestoreUsage:      true,
			// A Claude worker delivers fire-and-forget mid-turn compaction
			// nudges via claudeProcess.steerCompaction and user/mail steers
			// via unconfirmed stdin, reports session state, and its exec
			// cutover is opt-in.
			WorkerSessionState: true,
			WSToolLossRecovery: true,
			ExecOptIn:          ExecOptIn{Key: wsconfig.ItemClaudeExecCutoverEnabled, Label: "Claude"},
			// MCP_TOOL_TIMEOUT guarantees a 600s floor; when unset, the child
			// gets Claude Code's 100000000ms built-in default so hosted leads
			// do not shorten user stdio MCP server limits.
			MaxMCPToolTimeout: claudeMCPToolTimeoutMinMS * time.Millisecond,
		},
		// --disallowedTools claudeNativeProcessTools, verified on 2.1.330
		// (testdata/claude-2.1.330-native-process-tools.jsonl).
		ExecCutover: &ExecCutoverSupport{Since: "2.1.330"},
		// Live system/init probe: testdata/claude-2.1.337-native-fs-tools.jsonl.
		FSCutover: &FSCutoverSupport{Since: "2.1.337", Tools: claudeNativeFSTools},
		// One-shot probe, 2026-11-22, claude 2.1.330: `claude -p
		// --output-format text --setting-sources "" --strict-mcp-config
		// --tools "" --permission-mode dontAsk --no-session-persistence
		// --disable-slash-commands --model haiku --effort low`, prompt on
		// stdin, answered on stdout (exit 0). --no-session-persistence
		// writes no transcript under ~/.claude/projects (the same call
		// without it writes one); it still creates an empty auto-memory
		// directory there. Every flag is listed by `claude --help`.
		OneShot: &OneShotSupport{Args: claudeOneShotArgs, Env: claudeEnv},
		PlaybookTerminology: PlaybookTerminology{
			ExploreAgent:  "the Explore agent",
			ContinueIdiom: "SendMessage(to: <agentId>)",
			SpawnIdiomFor: claudeSpawnIdiom,
		},
		Connection: claudeConnectionPolicy(),
		Dashboard:  claudeDashboardTraits(),
		Profiles: []BuiltinProfileRegistration{
			supportBuiltinProfile(SupportProfileClaude, BackendClaude, SupportClaudeTools),
			agentWorkerBuiltinProfile(BackendClaude, AgentClaudeTools),
			searchAnswerBuiltinProfile(SearchAnswerProfileClaude, BackendClaude, []string{"Read", "Grep", "Glob"}),
			leadBuiltinProfile(LeadProfileClaude, BackendClaude, DefaultLeadPermissionMode),
		},
	}
}

// claudeModelAliases are the models the claude backend offers: the CLI's
// version-less aliases, passed verbatim to --model so each always loads the
// latest model of its family. The CLI has no model-list command, and a
// versioned name would go stale.
var claudeModelAliases = []string{"opus", "sonnet", "haiku", "fable"}

// Executable is the claude command availability is checked against.
func (b ClaudeBackend) Executable() string {
	if b.Command != "" {
		return b.Command
	}
	return "claude"
}

// Choices lists the model aliases and the effort levels.
func (ClaudeBackend) Choices(context.Context) ([]ModelChoice, []string, error) {
	models := make([]ModelChoice, 0, len(claudeModelAliases))
	for _, id := range claudeModelAliases {
		models = append(models, ModelChoice{ID: id})
	}
	return models, append([]string(nil), claudeagents.Levels...), nil
}

// claudeDisabledPlugins are Claude Code's built-in plugins that settings can
// turn off; the remaining built-ins (telemetry, privacy) cannot be.
var claudeDisabledPlugins = []string{"cc-plugin-agents-md@builtin", "cc-plugin-plugin-authoring@builtin"}

// claudeKeptEnv are CLAUDE* variables a child keeps: the user's config
// directory and credentials. Every other CLAUDE* variable belongs to the
// parent harness session that started the daemon.
var claudeKeptEnv = map[string]bool{
	"CLAUDE_CONFIG_DIR":       true,
	"CLAUDE_CODE_OAUTH_TOKEN": true,
	"CLAUDE_CODE_USE_BEDROCK": true,
	"CLAUDE_CODE_USE_VERTEX":  true,
}

// claudeEnv is the child's environment: env without the parent harness
// session's CLAUDE* variables (claudeKeptEnv aside) and inherited ws harness
// identity, which the child's ws-mcp would otherwise claim.
func claudeEnv(env []string) []string {
	return harnessEnv(wsharnessenv.Drop(env), []string{"CLAUDE"}, claudeKeptEnv, nil)
}

const (
	claudeMCPToolTimeoutEnv       = "MCP_TOOL_TIMEOUT"
	claudeMCPToolTimeoutMinMS     = 600000
	claudeMCPToolTimeoutDefaultMS = 100000000
)

// claudeMCPToolTimeoutValue is the child's MCP_TOOL_TIMEOUT. Explicit values
// below the ws floor are raised to that floor; an unset, empty, or invalid
// value keeps Claude Code's built-in default so user stdio MCP limits are not
// shortened.
func claudeMCPToolTimeoutValue(env []string, overrides map[string]string) string {
	value, ok := overrides[claudeMCPToolTimeoutEnv]
	if !ok {
		for _, kv := range env {
			if name, v, found := strings.Cut(kv, "="); found && name == claudeMCPToolTimeoutEnv {
				value = v
			}
		}
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return strconv.Itoa(claudeMCPToolTimeoutDefaultMS)
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return strconv.Itoa(claudeMCPToolTimeoutDefaultMS)
	}
	if n >= claudeMCPToolTimeoutMinMS {
		return strconv.Itoa(n)
	}
	return strconv.Itoa(claudeMCPToolTimeoutMinMS)
}

// claudeLeadEnv is a lead conversation's environment: env without the
// parent harness session's CLAUDE* and ws variables, plus the hosted-session
// variables. When spec.AccountConfigDir is set, it binds CLAUDE_CONFIG_DIR to
// that isolated slot directory (and claudeLeadEnabledPlugins reads the same).
func claudeLeadEnv(spec StartSpec) []string {
	// The session-state lines are what tell a turn nobody sent from an idle
	// harness (session_state_changed in mapLine).
	set := map[string]string{"CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS": "1"}
	for name, value := range spec.Lead.Env {
		set[name] = value
	}
	if dir := strings.TrimSpace(spec.AccountConfigDir); dir != "" {
		set["CLAUDE_CONFIG_DIR"] = filepath.Clean(dir)
	}
	set[claudeMCPToolTimeoutEnv] = claudeMCPToolTimeoutValue(spec.Env, spec.Lead.Env)
	return harnessEnv(wsharnessenv.Drop(spec.Env), []string{"CLAUDE"}, claudeKeptEnv, set)
}

// claudeApplyAccountConfigDir binds CLAUDE_CONFIG_DIR when an explicit
// isolated slot config directory is selected, leaving the default home
// untouched when empty.
func claudeApplyAccountConfigDir(env []string, accountConfigDir string) []string {
	dir := strings.TrimSpace(accountConfigDir)
	if dir == "" {
		return env
	}
	return harnessEnv(env, nil, nil, map[string]string{"CLAUDE_CONFIG_DIR": filepath.Clean(dir)})
}

// claudeWorkerEnv is an agent.spawn worker's environment: claudeEnv plus the
// session-state lines, which tell a turn the harness began on its own (a
// finished background task's wake-up) from an idle harness.
func claudeWorkerEnv(env []string) []string {
	return harnessEnv(wsharnessenv.Drop(env), []string{"CLAUDE"}, claudeKeptEnv, map[string]string{
		"CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS": "1",
		claudeMCPToolTimeoutEnv:                 claudeMCPToolTimeoutValue(env, nil),
	})
}

// claudeLeadArgs is the command line of a lead conversation: print mode
// with stream-json both ways, user/project settings, hooks, memory, and MCP
// servers. No ws plugin loads (claudeLeadPluginArgs): the daemon's ws-mcp is
// the MCP server ReservedMCPServer (claudeLeadMCPArgs), whose tools run
// without a prompt, and the instruction file carries the key and the
// workflow manual, appended to the default system prompt. Other tool
// permission prompts come to the daemon (--permission-prompt-tool stdio).
// The user's tools stay, less the native subagent tool (claudeRemovedTools).
func claudeLeadArgs(spec StartSpec) ([]string, error) {
	return claudeLeadArgsForCarrier(spec, "")
}

// claudeLeadArgsForCarrier is claudeLeadArgs with the MCP config read from
// the file at mcpConfigPath; empty keeps it inline.
func claudeLeadArgsForCarrier(spec StartSpec, mcpConfigPath string) ([]string, error) {
	plugins, err := claudeLeadPluginArgs(spec)
	if err != nil {
		return nil, err
	}
	servers := []string{"--mcp-config", mcpConfigPath}
	if mcpConfigPath == "" {
		servers, err = claudeLeadMCPArgs(spec)
		if err != nil {
			return nil, err
		}
	}
	mode := spec.Lead.PermissionMode
	if mode == "" {
		mode = DefaultLeadPermissionMode
	}
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		// The reply streams into the conversation view as it is written
		// (stream_event lines; the mapper's partial).
		"--include-partial-messages",
		"--permission-mode", mode,
		"--permission-prompt-tool", "stdio",
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--effort", spec.Effort)
	}
	if spec.SessionID != "" {
		args = append(args, "--resume", spec.SessionID)
	}
	if spec.Instructions != "" {
		args = append(args, "--append-system-prompt-file", spec.Instructions)
	}
	if removed := claudeRemovedTools(spec); len(removed) > 0 {
		args = append(args, "--disallowedTools", strings.Join(removed, ","))
	}
	if spec.Lead.RigStudio {
		plugins, err = rigStudioClaudePluginArgs(plugins)
		if err != nil {
			return nil, err
		}
	}
	args = append(append(args, plugins...), servers...)
	// The allowlist goes last: the option takes every following argument.
	if spec.ApprovalStrategy == ApprovalStrategyNativeAuto {
		allowed := spec.Lead.NativeAutoAllowedTools
		if len(allowed) == 0 {
			return nil, fmt.Errorf("native auto requires an explicit MCP tool allowlist")
		}
		if err := claudeValidateNativeAutoWSRules(allowed); err != nil {
			return nil, err
		}
		return append(args, append([]string{"--allowedTools"}, allowed...)...), nil
	}
	if spec.Lead.RigStudio {
		// ask rules precede allow rules; exclude user/project settings and native
		// process/delegation tools so an inherited grant cannot bypass path checks.
		args = append(args, "--restricted", "--strict-mcp-config", "--setting-sources", "", "--disable-slash-commands",
			"--tools", "Read,Grep,Glob,Edit,Write,MultiEdit")
		prefix := "mcp__" + claudeNamePart(ReservedMCPServer) + "__"
		var allowed []string
		for _, tool := range RigStudioPreapprovedTools {
			allowed = append(allowed, prefix+strings.ReplaceAll(tool, ".", "_"))
		}
		return append(args, "--allowedTools", strings.Join(allowed, ",")), nil
	}
	return append(args, "--allowedTools", "mcp__"+claudeNamePart(ReservedMCPServer)), nil
}

// claudeNativeProcessTools are the built-in process tools the exec cutover
// removes: the shell (Bash, and PowerShell where Claude offers it), the
// background-shell monitor and task stop, and the older background-shell
// names (BashOutput, KillShell). Claude 2.1.330 accepts the names it does
// not have and, without Bash, lists native Glob and Grep instead
// (testdata/claude-2.1.330-native-process-tools.jsonl).
var claudeNativeProcessTools = []string{"Bash", "PowerShell", "Monitor", "TaskStop", "BashOutput", "KillShell"}

// claudeNativeWorktreeTools are Claude Code's own git worktree tools, which
// a hosted lead's launch removes (claudeRemovedTools).
var claudeNativeWorktreeTools = []string{"EnterWorktree", "ExitWorktree"}

// claudeNativeCoordinationTools are Claude Code's built-in cross-agent
// coordination tools: the session agent roster (ListAgents), direct
// agent-to-agent messaging (SendMessage), and team creation and teardown
// (TeamCreate, TeamDelete - the team trio the CHANGELOG records the
// ws:implement rewrite retired). A hosted Claude session that can list the
// roster finds other leads' pooled-worktree workers and messages them
// directly, bypassing ws mailbox routing, recording, and authority, so
// every launch that removes the native subagent tool (claudeRemovedTools)
// removes these with it. The probed CLI tolerates disallowed names it does
// not have (claudeNativeProcessTools).
var claudeNativeCoordinationTools = []string{"ListAgents", "SendMessage", "TeamCreate", "TeamDelete"}

// claudeNativeRedundantTools are Claude Code's built-in tools that overlap
// ws tooling: workflow runs (Workflow), scheduled wake-ups and cron jobs
// (ScheduleWakeup, CronCreate, CronDelete, CronList), the ask-user question
// (AskUserQuestion), findings reports (ReportFindings), and push
// notifications and remote triggers (PushNotification, RemoteTrigger). A
// hosted Claude session reaches these routes through the ws servers
// (agent.spawn, ws/cron, the mailbox, and the dashboard), whose routing,
// recording, and authority the native tools bypass, so every launch that
// removes the native subagent tool (claudeRemovedTools) removes these with
// it. AskUserQuestion keeps its runtime denial as defense-in-depth for
// older CLI builds (claude_control_events.go). The probed CLI tolerates
// disallowed names it does not have (claudeNativeProcessTools).
// NotebookEdit also goes through ws filesystem tooling. WebSearch and
// WebFetch remain available for web research.
var claudeNativeRedundantTools = []string{"Workflow", "ScheduleWakeup", "AskUserQuestion", "ReportFindings", "CronCreate", "CronDelete", "CronList", "PushNotification", "RemoteTrigger", "NotebookEdit"}

// claudeNativeFSTools are removed together, including the search tools Claude
// lists once Bash is removed. Unknown MultiEdit is accepted by the probed CLI.
var claudeNativeFSTools = []string{"Read", "Write", "Edit", "Grep", "Glob", "MultiEdit"}

// claudeRemovedTools are the built-in tools spec's launch removes with
// --disallowedTools, over a worker's --tools and a lead's own settings.
// The variadic option receives the list as one comma-separated value.
func claudeRemovedTools(spec StartSpec) []string {
	var removed []string
	if spec.RemoveSubagents {
		removed = append(removed, claudeSubagentTool, claudeInitToolNames[claudeSubagentTool])
		// The native coordination tools go with the subagent tool: a hosted
		// session delegates through agent.spawn and the ws mailbox, never
		// through Claude's own roster, messaging, or teams.
		removed = append(removed, claudeNativeCoordinationTools...)
		// The redundant native tools go with them: the ws servers own the
		// routing, recording, and authority their workflow, cron, question,
		// report, and notification routes carry.
		removed = append(removed, claudeNativeRedundantTools...)
	}
	if spec.ExecCutover {
		removed = append(removed, claudeNativeProcessTools...)
	}
	if spec.FSCutover && (spec.Lead == nil || !spec.Lead.RigStudio) {
		removed = append(removed, claudeNativeFSTools...)
	}
	if spec.Lead != nil {
		// A hosted lead takes a separate checkout from the ws worktree pool
		// (worktree.acquire), which tracks and releases it; Claude's own
		// worktree tools would create one outside the pool. A worker's
		// --tools never lists them.
		removed = append(removed, claudeNativeWorktreeTools...)
	}
	if spec.Lead == nil && !spec.Profile.Skills {
		// The slash-command switch disables native /compact. Deny model
		// invocation through Skill while preserving typed local commands.
		removed = append(removed, "Skill")
	}
	return removed
}

// claudeOneShotArgs is the isolated one-shot command line: the worker launch
// pattern (claudeArgs) without MCP servers, plugins, or tools, plus no
// session file and no skills or slash commands.
func claudeOneShotArgs(model, effort string) []string {
	args := []string{
		"-p",
		"--output-format", "text",
		"--setting-sources", "",
		"--strict-mcp-config",
		"--tools", "",
		"--permission-mode", "dontAsk",
		"--no-session-persistence",
		"--disable-slash-commands",
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	return args
}

// claudeEphemeralArgs is the command line of a warm ephemeral stream-json
// Claude process: no session persistence, no tools, strict empty MCP config,
// Skill disallowed, while keeping slash commands active so in-stream /clear
// resets conversation context without respawning.
func claudeEphemeralArgs(spec StartSpec) []string {
	disabled := map[string]bool{}
	for _, id := range claudeDisabledPlugins {
		disabled[id] = false
	}
	settings, _ := json.Marshal(map[string]any{"enabledPlugins": disabled})
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--setting-sources", "",
		"--settings", string(settings),
		"--strict-mcp-config",
		"--tools", "",
		"--permission-mode", "dontAsk",
		"--no-session-persistence",
		"--disallowedTools", "Skill",
	}
	if spec.Instructions != "" {
		args = append(args, "--append-system-prompt-file", spec.Instructions)
	}
	if sp := strings.TrimSpace(spec.SystemPrompt); sp != "" {
		args = append(args, "--append-system-prompt", sp)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--effort", spec.Effort)
	}
	return args
}

// claudeWebResearchArgs keeps the isolated settings of lightweight helpers,
// but enables only the two native web tools for persistent and ephemeral use.
func claudeWebResearchArgs(spec StartSpec) []string {
	args := claudeEphemeralArgs(spec)
	args[slices.Index(args, "--tools")+1] = "WebSearch,WebFetch"
	if !spec.Ephemeral {
		for _, flag := range []string{"--no-session-persistence", "--include-partial-messages"} {
			i := slices.Index(args, flag)
			args = slices.Delete(args, i, i+1)
		}
		if spec.SessionID != "" {
			args = append(args, "--resume", spec.SessionID)
		}
	}
	// Variadic: keep this last.
	return append(args, "--allowedTools", "WebSearch", "WebFetch")
}

// claudeProfileToolsAllUnscoped admits only exact native tool tokens. An
// empty set is safe because claudeArgs always emits --tools, including "".
func claudeProfileToolsAllUnscoped(tools []string) bool {
	for _, tool := range tools {
		if !toolBasePattern.MatchString(tool) || tool == "default" {
			return false
		}
	}
	return true
}

func claudeValidateNativeAutoWSRules(rules []string) error {
	prefix := "mcp__" + claudeNamePart(ReservedMCPServer) + "__"
	for _, rule := range rules {
		if !strings.HasPrefix(rule, prefix) || rule == prefix || claudeNamePart(rule) != rule {
			return fmt.Errorf("native auto requires exact MCP tool rules: %q", rule)
		}
		canonical := strings.ReplaceAll(strings.TrimPrefix(rule, prefix), "_", ".")
		if IsNativeAutoIndirectBlockedExec(canonical) {
			return fmt.Errorf("native auto cannot pre-allow %s", canonical)
		}
	}
	return nil
}

// claudeArgs is the claude command line for spec, without the executable.
func claudeArgs(spec StartSpec) ([]string, error) {
	return claudeArgsForCarrier(spec, "")
}

// claudeArgsForCarrier is claudeArgs with the MCP config read from the file
// at mcpConfigPath; empty keeps it inline.
func claudeArgsForCarrier(spec StartSpec, mcpConfigPath string) ([]string, error) {
	if spec.Lead == nil && spec.ApprovalStrategy == ApprovalStrategyNativeAuto {
		if spec.WebResearchOnly || spec.Ephemeral || !claudeProfileToolsAllUnscoped(spec.Profile.Tools) {
			return nil, fmt.Errorf("native auto requires a persistent worker with unscoped profile tools")
		}
		if spec.WSMCP != nil && len(spec.NativeAutoAllowedTools) == 0 {
			return nil, fmt.Errorf("native auto requires an explicit MCP tool allowlist")
		}
		if err := claudeValidateNativeAutoWSRules(spec.NativeAutoAllowedTools); err != nil {
			return nil, err
		}
		for _, rule := range claudeAllowedRules(spec) {
			if strings.HasPrefix(rule, "mcp__ws") {
				if err := claudeValidateNativeAutoWSRules([]string{rule}); err != nil {
					return nil, err
				}
			}
		}
	}
	if spec.WebResearchOnly {
		return claudeWebResearchArgs(spec), nil
	}
	if spec.Ephemeral {
		return claudeEphemeralArgs(spec), nil
	}
	if spec.Lead != nil {
		return claudeLeadArgsForCarrier(spec, mcpConfigPath)
	}
	p := spec.Profile
	mcpConfig := mcpConfigPath
	if mcpConfig == "" {
		var err error
		mcpConfig, err = claudeMCPConfig(spec)
		if err != nil {
			return nil, err
		}
	}
	disabled := map[string]bool{}
	for _, id := range claudeDisabledPlugins {
		disabled[id] = false
	}
	settings, _ := json.Marshal(map[string]any{"enabledPlugins": disabled})
	var bases []string
	seen := map[string]bool{}
	removed := claudeRemovedTools(spec)
	for _, entry := range p.Tools {
		if base := ToolBase(entry); !seen[base] && !(spec.FSCutover && slices.Contains(removed, base)) {
			seen[base] = true
			bases = append(bases, base)
		}
	}
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		// No settings file: user, project, and local settings (their
		// permission rules, hooks, plugins, and memory files) stay out.
		"--setting-sources", "",
		"--settings", string(settings),
		"--strict-mcp-config", "--mcp-config", mcpConfig,
		"--tools", strings.Join(bases, ","),
		"--permission-mode", "dontAsk",
	}
	if spec.ApprovalStrategy == ApprovalStrategyNativeAuto {
		args[slices.Index(args, "--permission-mode")+1] = "auto"
		args = append(args, "--permission-prompt-tool", "stdio")
	}
	if spec.silentReport {
		args = append(args, "--no-session-persistence")
	}
	for _, dir := range p.PluginPaths(spec.Root) {
		args = append(args, "--plugin-dir", dir)
	}
	if spec.Instructions != "" {
		args = append(args, "--append-system-prompt-file", spec.Instructions)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--effort", spec.Effort)
	}
	if spec.SessionID != "" {
		args = append(args, "--resume", spec.SessionID)
	}
	if removed := claudeRemovedTools(spec); len(removed) > 0 {
		args = append(args, "--disallowedTools", strings.Join(removed, ","))
	}
	// The allowlist goes last: the option takes every following argument.
	if allowed := claudeAllowedRules(spec); len(allowed) > 0 {
		args = append(args, "--allowedTools")
		args = append(args, allowed...)
	}
	return args, nil
}

// claudeAllowedRules are the permission rules the child runs without a
// prompt: the profile's tool entries, its ws tools (restricted to
// ChildSafeWSTools when launched at PermissionReadOnly), and every tool of its
// own MCP servers. Manual workers use dontAsk; native-auto workers use
// the explicit ws catalog so protected exec calls reach the classifier.
func claudeAllowedRules(spec StartSpec) []string {
	rules := append([]string{}, spec.Profile.Tools...)
	if spec.FSCutover {
		removed := claudeRemovedTools(spec)
		rules = slices.DeleteFunc(rules, func(entry string) bool {
			return slices.Contains(removed, ToolBase(entry))
		})
	}
	if spec.WSMCP != nil && spec.ApprovalStrategy == ApprovalStrategyNativeAuto {
		rules = append(rules, spec.NativeAutoAllowedTools...)
	} else if spec.WSMCP != nil {
		wsTools := spec.Profile.WSTools
		if spec.PermissionLevel == PermissionReadOnly {
			wsTools = childSafeWSToolsForMode(spec.Profile, spec.parentWorkflowMode)
			if spec.ScratchWrites {
				wsTools = append(wsTools, cutoverToolsFor(spec.Profile, []string{"fs.write", "fs.edit"})...)
			}
			if spec.ExecCutover {
				// The exec tools replace the removed shell at every authority.
				wsTools = append(wsTools, cutoverToolsFor(spec.Profile, ExecWSTools)...)
			}
		}
		for _, name := range wsTools {
			if !workerDirectToolAllowed(spec, name) {
				continue
			}
			rules = append(rules, claudeMCPToolName(ReservedMCPServer, name))
		}
	}
	for _, name := range spec.Profile.MCPServerNames() {
		rules = append(rules, "mcp__"+claudeNamePart(name))
	}
	return rules
}

func claudeMCPConfig(spec StartSpec) (string, error) {
	raw, err := claudeWorkerMCPConfig(spec, false)
	return string(raw), err
}

// claudeWorkerMCPConfig is a worker's --mcp-config document: the profile's
// servers and ws. staticAuth is claudeHTTPServer's.
func claudeWorkerMCPConfig(spec StartSpec, staticAuth bool) ([]byte, error) {
	servers := map[string]any{}
	for name, raw := range spec.Profile.MCPServers {
		servers[name] = raw
	}
	switch {
	case spec.WSMCP != nil && spec.MCPSession != nil:
		servers[ReservedMCPServer] = claudeHTTPServer(spec.MCPSession.URL, spec.MCPSession.Token, staticAuth)
	case spec.WSMCP != nil:
		entry, err := claudeStdioServer(spec.WSMCP)
		if err != nil {
			return nil, fmt.Errorf("claude worker: %w", err)
		}
		servers[ReservedMCPServer] = entry
	}
	return json.Marshal(map[string]any{"mcpServers": servers})
}

// claudeStdioServer validates the optional fallback before a harness is spawned.
func claudeStdioServer(cmd *MCPCommand) (map[string]any, error) {
	if strings.TrimSpace(cmd.Command) == "" {
		return nil, fmt.Errorf("ws-mcp stdio fallback unavailable: Python 3 (python3 or Windows py) is missing, or the WS_MCP_HOLDER_PYTHON override is invalid")
	}
	return map[string]any{"type": "stdio", "command": cmd.Command, "args": cmd.Args, "env": cmd.Env}, nil
}

// claudeHTTPServer is the ws-mcp server entry for the daemon's HTTP route
// at url. When staticAuth is true (private 0600 --mcp-config file carrier),
// it embeds the bearer directly so the child environment carries no session
// token; otherwise (env-carrier fallback), Claude Code expands
// EnvMCPSessionToken from the child environment.
func claudeHTTPServer(url, token string, staticAuth bool) map[string]any {
	bearer := "${" + EnvMCPSessionToken + "}"
	if staticAuth {
		bearer = token
	}
	return map[string]any{
		"type":    "http",
		"url":     url,
		"headers": map[string]any{"Authorization": "Bearer " + bearer},
	}
}

var claudeNameUnsafe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func claudeNamePart(s string) string { return claudeNameUnsafe.ReplaceAllString(s, "_") }

// claudeMCPToolName is Claude Code's name for an MCP server's tool:
// mcp__<server>__<tool>, with characters outside [A-Za-z0-9_-] (a ws tool
// name's dots) as underscores.
func claudeMCPToolName(server, tool string) string {
	return "mcp__" + claudeNamePart(server) + "__" + claudeNamePart(tool)
}

// claudeInit is the part of the system/init message the init check reads.
type claudeInit struct {
	SessionID      string   `json:"session_id"`
	Model          string   `json:"model"`
	Tools          []string `json:"tools"`
	PermissionMode string   `json:"permissionMode"`
	MCPServers     []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
	Plugins []struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		Source string `json:"source"`
	} `json:"plugins"`
	// SlashCommands are the names of the commands a message may run
	// (absent from an older harness's init). The init's
	// terminal_slash_commands are left out: they need a terminal, and a
	// headless session has none.
	SlashCommands *[]string `json:"slash_commands"`
	// Version is the harness's version (claude_code_version).
	Version string `json:"claude_code_version"`
}

// claudeInitShape is the light init check of the capability catalog: the
// items whose init field does not show what their grade relies on, to be
// demoted to unsupported. It never refuses a launch (checkClaudeInit stays
// a worker's fatal check). The mapping:
//
//	tools          -> tool removal, subagent removal: the field is absent,
//	                  a tool of the profile the launch did not remove
//	                  (claudeRemovedTools) is missing under its name and its
//	                  older init name (claudeInitToolNames), or a tool the
//	                  launch removed is still listed
//	permissionMode -> approval: the field is absent
//	slash_commands -> compaction: a list without "compact"; an absent field
//	                  (an older harness) changes nothing. A worker launched
//	                  with today's flags (no --disable-slash-commands; Skill
//	                  denied instead, claudeRemovedTools) lists "compact"
//	                  even under --setting-sources "" (2.1.332 probe,
//	                  2026-11-26). The empty list of the recorded
//	                  2.1.322/2.1.326 worker inits comes from the retired
//	                  --disable-slash-commands, under which a typed /compact
//	                  does not run, so a worker rejoined from such a launch
//	                  is rightly demoted
//	model          -> model/effort: the field is absent
//	mcp_servers    -> none: MCP injection is an admission condition, and a
//	                  worker's init check refuses a missing ws server
//	plugins        -> none
//
// Steer, interrupt, follow-up, resume, usage query and the other items have
// no init field: their grade follows the version alone.
func claudeInitShape(init claudeInit, spec StartSpec) []CapabilityItem {
	var out []CapabilityItem
	tools := init.Tools != nil
	if tools {
		listed := map[string]bool{}
		for _, name := range init.Tools {
			listed[name] = true
		}
		removed := claudeRemovedTools(spec)
		for _, entry := range spec.Profile.Tools {
			base := ToolBase(entry)
			if !slices.Contains(removed, base) && !listed[base] && !listed[claudeInitToolNames[base]] {
				tools = false
			}
		}
		for _, name := range removed {
			// The worktree, coordination, and redundant tools are launch
			// guards, not graded removals: a lead launched before the guards
			// and rejoined after still lists them (the recorded 2.1.326 lead
			// init lists ListAgents, SendMessage, and the cron and
			// notification tools), which must not demote tool or subagent
			// removal.
			if listed[name] && !slices.Contains(claudeNativeWorktreeTools, name) &&
				!slices.Contains(claudeNativeCoordinationTools, name) &&
				!slices.Contains(claudeNativeRedundantTools, name) {
				tools = false
			}
		}
	}
	if !tools {
		out = append(out, ItemToolRemoval, ItemSubagentRemoval)
	}
	if init.PermissionMode == "" {
		out = append(out, ItemApproval)
	}
	if init.SlashCommands != nil && !slices.Contains(*init.SlashCommands, "compact") {
		out = append(out, ItemCompaction)
	}
	if init.Model == "" {
		out = append(out, ItemModelEffort)
	}
	return out
}

// harnessReport is the catalog report of a process's init.
func (m *claudeMapper) harnessReport(init claudeInit) Event {
	return Event{Harness: &HarnessReport{Version: init.Version, Demoted: claudeInitShape(init, m.spec)}}
}

// claudeInitToolNames maps a built-in tool name to the older name Claude's
// system/init may report for it: Claude 2.1.319 launched with --tools Agent
// lists the tool as "Task" in init while its calls are named "Agent".
var claudeInitToolNames = map[string]string{"Agent": "Task"}

// checkClaudeInit verifies that the child sees only what spec permits: its
// tools are the profile's built-in tools less the ones the launch removed
// (claudeRemovedTools), ws tools, and own servers' tools; its MCP servers
// are ws (when attached) and the profile's; every plugin is a built-in or
// one of the profile's plugin directories; and permissions run in dontAsk
// mode.
func checkClaudeInit(init claudeInit, spec StartSpec) error {
	allowed := map[string]bool{}
	for _, entry := range spec.Profile.Tools {
		base := ToolBase(entry)
		allowed[base] = true
		if legacy, ok := claudeInitToolNames[base]; ok {
			allowed[legacy] = true
		}
	}
	for _, name := range claudeRemovedTools(spec) {
		delete(allowed, name)
	}
	servers := map[string]bool{}
	var prefixes []string
	if spec.WSMCP != nil {
		servers[ReservedMCPServer] = true
		for _, name := range spec.Profile.WSTools {
			allowed[claudeMCPToolName(ReservedMCPServer, name)] = true
		}
	}
	for _, name := range spec.Profile.MCPServerNames() {
		servers[name] = true
		prefixes = append(prefixes, "mcp__"+claudeNamePart(name)+"__")
	}
	var extra []string
	for _, tool := range init.Tools {
		ok := allowed[tool]
		for _, prefix := range prefixes {
			ok = ok || strings.HasPrefix(tool, prefix)
		}
		if !ok {
			extra = append(extra, tool)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		return fmt.Errorf("launch refused: claude reports tools outside the profile: %s", strings.Join(extra, ", "))
	}
	for _, s := range init.MCPServers {
		if !servers[s.Name] {
			return fmt.Errorf("launch refused: claude reports MCP server %q outside the profile", s.Name)
		}
	}
	dirs := map[string]bool{}
	for _, dir := range spec.Profile.PluginPaths(spec.Root) {
		dirs[filepath.Clean(dir)] = true
	}
	for _, pl := range init.Plugins {
		if strings.HasSuffix(pl.Source, "@builtin") || dirs[filepath.Clean(pl.Path)] {
			continue
		}
		return fmt.Errorf("launch refused: claude loaded plugin %q (%s) outside the profile", pl.Name, pl.Path)
	}
	mode := "dontAsk"
	if spec.ApprovalStrategy == ApprovalStrategyNativeAuto {
		mode = "auto"
	}
	if init.PermissionMode != mode {
		return fmt.Errorf("launch refused: claude runs in permission mode %q, not %s", init.PermissionMode, mode)
	}
	return nil
}

// Start launches the claude process for spec.
func (b ClaudeBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if spec.WebResearchOnly {
		spec.PermissionLevel = PermissionReadOnly
		spec.Lead, spec.MCPSession, spec.WSMCP = nil, nil, nil
	}
	if spec.Ephemeral {
		spec.Lead = nil
		spec.Holder = nil
		spec.MCPSession = nil
		spec.WSMCP = nil
		spec.SessionState = false
		spec.audit = nil
		spec.Profile = Profile{}
	}
	command, pre, resolvedBinary, err := registeredHarnessCommandFor(b.Command, "claude", spec.lookPath, spec.binaryResolver)
	if err != nil {
		return nil, fmt.Errorf("claude backend: %w", err)
	}
	// Read before the start, which fills the holder id for a spawn too.
	attach := spec.Holder != nil && spec.Holder.id != ""
	baseEnv := claudeEnv(spec.Env)
	if spec.SessionState && spec.Lead == nil {
		baseEnv = claudeWorkerEnv(spec.Env)
	}
	if spec.Lead == nil {
		// claudeEnv dropped any inherited CLAUDE_* value, so these are ws's
		// own: the worker compacts mid-turn by compaction.worker_hard.
		if set := claudeAutoCompactEnv(spec.compactAdvisory, spec.compactHard); set != nil {
			baseEnv = harnessEnv(baseEnv, nil, nil, set)
		}
		baseEnv = claudeApplyAccountConfigDir(baseEnv, spec.AccountConfigDir)
		// A worker without session state takes claudeEnv, which sets nothing.
		if !spec.Ephemeral {
			baseEnv = harnessEnv(baseEnv, nil, nil, map[string]string{claudeMCPToolTimeoutEnv: claudeMCPToolTimeoutValue(baseEnv, nil)})
		}
	}
	if spec.Lead != nil {
		baseEnv = claudeLeadEnv(spec)
		if spec.Holder != nil {
			spec.Holder.ringSkip = claudeRingSkip
			spec.Holder.ringPulse = claudeRingPulse
		}
	}
	fileCarrier := false
	if !attach && claudeNeedsHTTPMCP(spec) {
		fileCarrier, err = claudeSupportsMCPConfigFile(ctx, spec, command, pre, resolvedBinary, baseEnv)
		if err != nil {
			return nil, fmt.Errorf("claude backend: %w", err)
		}
	}
	started := false
	var cfgHandle *mcpConfigFileHandle
	cfgPath := ""
	if fileCarrier {
		var raw []byte
		if spec.Lead != nil {
			raw, err = claudeLeadMCPConfig(spec, true)
		} else {
			raw, err = claudeWorkerMCPConfig(spec, true)
		}
		if err != nil {
			return nil, err
		}
		cfgDir := spec.mcpConfigDir
		if cfgDir == "" && spec.Dir != "" {
			cfgDir = mcpConfigTempDir(spec.Dir)
		}
		// Fail closed: a CLI that takes the file never falls back to the env
		// carrier when the file cannot be made private.
		cfgHandle, err = writePrivateMCPConfigFile(cfgDir, spec.mcpConfigInstance, raw, claudeVersionLogFor(spec))
		if err != nil {
			return nil, fmt.Errorf("claude backend: %w", err)
		}
		cfgPath = cfgHandle.path
		defer func() {
			if !started {
				cfgHandle.Cleanup("start_error")
			}
		}()
	}
	var args []string
	// A live holder has no fresh launch measurement. Preserve the record on controls.
	promptBytes := -1
	if !attach {
		args, err = claudeArgsForCarrier(spec, cfgPath)
		if err != nil {
			return nil, err
		}
		promptBytes = claudeInjectedPromptBytes(spec)
	}
	// A rejoin attaches to an already-running process; startChild
	// ignores this command. Its launch-time settings and bundle may have
	// changed since launch and must not block recovery of that process.
	cmd := exec.Command(command, append(pre, args...)...)
	cmd.Dir = spec.workDir()
	if fileCarrier {
		cmd.Env = stripMCPSessionEnv(baseEnv)
	} else {
		cmd.Env = mcpSessionEnv(baseEnv, spec.MCPSession)
	}
	cmd.Env = harnessBinaryEnvironmentFor(cmd.Env, resolvedBinary, spec.binaryResolver)
	mapper := newClaudeMapper(spec)
	mapper.mcpConfig = cfgHandle
	if !attach && spec.Holder != nil && spec.Lead != nil && spec.ApprovalStrategy == ApprovalStrategyNativeAuto {
		// Persist the new holder's proof before MCP startup and initialization.
		spec.Holder.spawned = spec.Lead.Spawned
	}
	p, err := startChild(spec, cmd, mapper, claudeProtocol{})
	if err != nil {
		return nil, err
	}
	started = true
	if s := spec.MCPSession; s != nil && s.Started != nil {
		pid := 0
		if cmd.Process != nil {
			pid = cmd.Process.Pid
		} else if _, held, ok := p.HolderInfo(); ok {
			pid = held
		}
		s.Started(cmd.Env, pid)
	}
	if spec.Lead != nil && !attach {
		// The command list the dashboard's composer offers: an init, which
		// brings it, comes only with a turn, so a session nobody has
		// written to would offer no commands. A rejoin's replay rebuilds
		// the list it had.
		p.send(claudeProtocol{}.requestLine(claudeCommandsAsk, map[string]any{"subtype": "initialize"}))
	}
	if !attach {
		reportInjectedPrompt(spec, promptBytes)
	}
	return claudeProcess{streamProcess: p, lead: spec.Lead != nil, ephemeral: spec.Ephemeral, promptBytes: promptBytes}, nil
}

func claudeInjectedPromptBytes(spec StartSpec) int {
	n := 0
	if spec.Instructions != "" {
		if spec.instructionsBytes > 0 {
			n += spec.instructionsBytes
		} else if info, err := os.Stat(spec.Instructions); err == nil && !info.IsDir() {
			n += int(info.Size())
		}
	}
	if spec.Ephemeral || spec.WebResearchOnly {
		if sp := strings.TrimSpace(spec.SystemPrompt); sp != "" {
			n += len(sp)
		}
	}
	return n
}

func claudeEscalationAdapter() EscalationAdapterDescriptor {
	return EscalationAdapterDescriptor{Name: "claude_child", Wired: true, Kinds: []EscalationKind{EscalationPendingOperation, EscalationNoticeOnly}}
}
