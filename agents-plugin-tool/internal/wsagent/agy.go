package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// agy.go is the Antigravity backend: `agy acp`, the Agent Client Protocol
// (v1: JSON-RPC 2.0 over stdio, one message per line). Hosted leads run
// under a holder, as do workers using the default
// agent with their instructions appended to its system prompt. The protocol
// itself runs in the shared ACP core (acp_process.go, acp_mapper*.go,
// acp_wire.go); agy's differences are its acpDialect (agy_dialect.go).
//
// The wire facts it relies on are pinned by agy_fixture_test.go against
// the recorded agy-<version>-*.jsonl fixtures:
//
//   - A lead's process runs under a session holder, which keeps agy's output
//     (never ws's input) in its ring. Every request ws writes therefore
//     carries an id that names its kind (acpIDKind), so a later daemon
//     replaying the ring tells a prompt's response from a control's.
//   - A turn is a session/prompt. A prompt sent while one runs steers it:
//     agy answers the earlier one at once and the run belongs to the later
//     one, so the turn ends with the last outstanding prompt's response.
//   - Permission requests are agent requests whose JSON-RPC id is echoed
//     raw in the answer; the option is picked by kind, never by a fixed id.
//     Nothing withdraws a request on cancel, so the turn's end settles every
//     one still pending.
//   - ws tools arrive over the daemon's HTTP MCP route (mcp_session.go) with
//     the token in the session request, never in argv or the environment. A
//     refused token only drops the tools, with no error, so a start waits for
//     the token to reach the route and fails loudly when it does not.

// AgyBackend runs Antigravity's CLI as an ACP agent, one process per
// conversation (--process-per-session, which agy documents as required for
// HTTP MCP servers a client configures).
type AgyBackend struct {
	// Command is the agy executable; empty looks up "agy" on PATH.
	Command string
	// ResolveSlotHome returns the active named slot home for model discovery.
	ResolveSlotHome func() string
}

func (b AgyBackend) registration() (string, BackendRegistration) {
	// No OneShot, probed 2026-11-22 with agy 1.5.14: `agy -p` (stdin or
	// argument, --output-format text, --disable-slash-commands) has no flag
	// that removes its tools or MCP servers; --mode and --sandbox restrict or
	// gate them without disabling them, so no one-shot mode is verifiable.
	return BackendAgy, BackendRegistration{
		EscalationAdapter:    agyEscalationAdapter,
		ApprovalCapabilities: ApprovalCapabilities{PendingApproval: true},
		Binary:               &HarnessBinaryRegistration{ConfigKey: "dashboard.harness_binary_agy", Directories: []string{"%LOCALAPPDATA%/Programs/Antigravity/bin", "%LOCALAPPDATA%/Antigravity/bin", "%LOCALAPPDATA%/Antigravity", "%LOCALAPPDATA%/agy/bin", "/Applications/Antigravity.app/Contents/Resources/app/bin", "~/Applications/Antigravity.app/Contents/Resources/app/bin", "~/.antigravity/antigravity/bin"}},
		WebResearch:          WebResearchPolicy{Priority: 3},
		Backend:              b,
		LeadProfile:          LeadProfileAgy,
		PermissionModes:      AgyPermissionModes,
		Permission:           agyPermissionPolicy(),
		Catalog:              AgyCatalog(),
		ToolNameScheme:       ToolNameSchemeSanitize,
		CallFallback:         true,
		DirectTools: []string{
			"doc",
			"workflow_manual", "workflow_state", "agenda.set", "agenda.list", "agenda.clear",
			"whiteboard.update", "whiteboard.query", "mailbox.send", "mailbox.recv", "mailbox.history", "mailbox.read", "mailbox.recipients",
			"agent.spawn", AgentSpawnPlaybookTool, AgentSpawnBatchTool, AgentCollectionReleaseTool, "agent.interrupt", "agent.grant", "agent.revoke", "agent.list", "playbook.read", "playbook.render",
			"tickets.query", "tickets.move", "git.status", "git.log", "git.commit", "git.merge",
			"worktree.acquire", "worktree.release", "note.query", "note.write",
			"config.resolve_agent", "todo.list", "todo.check", "compact",
		},
		ToolsAlwaysLoad:  true,
		ManualHarness:    BackendAgy,
		Dashboard:        agyDashboardTraits(),
		PlaybookCommands: true,
		// An agy lead explores with its own subagents and delegates through
		// agent.spawn, preferring another harness when one fits, unless
		// overridden via agy.prefer_native_subagent / agy.avoid_agy_subagent.
		PreferNativeSubagent: true,
		ResolveLeadSubagent:  agyLeadSubagentPolicy,
		// Supported ACP wrapping admits workers from any harness. Automatic
		// companion selection remains explicit-only by owner policy.
		WorkerCapable:       true,
		ManualCompanionOnly: true,
		WorkerProfile:       AgentWorkerProfile(BackendAgy),
		WorkerHTTPMCP:       true,
		WorkerAutoApprove:   true,
		Lifecycle: LifecyclePolicy{
			FileWriteTools:              true,
			ResumeReappliesInstructions: false, // ACP session/resume _meta instruction replacement is unproven.
			ComposedLeadInstructions:    true,
			// No stdio fallback: an agy lead has no ws-mcp without the route.
			LeadHTTPMCP:               true,
			TurnActivity:              true,
			InternalTurns:             true,
			WorkerLog:                 true,
			SingleHardCompactionSteer: true,
			EphemeralIsolatedStateDir: true,
			DefaultSlotUsesKeychain:   true,
			RetainIdleShardMCP:        true,
			// The ACP multiplexer suffixes ws tool names with a hash of
			// the server's name, URL and Bearer token.
			TokenBoundMCPNamespace: true,
			// A hard cap, not configurable: AGY 1.6.4's ACP FromConfig zeroes
			// TimeoutSeconds=0, so mcpcore.callToolMCP hardcodes a 180s
			// context.WithTimeout. Accepted known limit (decision (9731)=a).
			MaxMCPToolTimeout: 180 * time.Second,
		},
		// Native default mode asks before each run_command, and the daemon
		// refuses it (agy 1.5.14 live probe: native auto and
		// --dangerously-skip-permissions run commands without asking, and
		// top-level --settings rules do not reach ACP sessions).
		ExecCutover: &ExecCutoverSupport{
			Since:                     "1.5.14",
			LaunchMode:                agyCutoverMode,
			RejectTools:               []string{agyCommandTool},
			SilentRouterAllow:         agySilentRouterAllow,
			AutoApprove:               agyCutoverAutoApprove,
			Instruction:               agyExecCutoverInstruction,
			UnrequestedCommandWarning: agyUnrequestedCommandWarning,
			// agy has no version file beside its native executable; its
			// --version prints the bare version (1.6.4: "1.6.4\n").
			PreLaunchVersion: &PreLaunchVersionProbe{Args: []string{"--version"}, Parse: parseAgyProbeVersion},
		},
		Profiles: []BuiltinProfileRegistration{
			agentWorkerBuiltinProfile(BackendAgy, nil),
			leadBuiltinProfile(LeadProfileAgy, BackendAgy, "bypass"),
		},
	}
}

// AgyPermissionModes are the hosted lead choices. bypass is ws-side intent;
// the process still runs in agy's native default mode.
var AgyPermissionModes = []string{"default", "accept-edits", "auto", "plan", "bypass"}

// agyEfforts are the available effort values; Choices falls back to them
// before any session reported its own.
var agyEfforts = []string{"low", "medium", "high", "xhigh"}

// Timeouts of the requests a start and a control wait on. A session request
// may connect MCP servers before it answers.
var (
	agyInitTimeout    = 30 * time.Second
	agySessionTimeout = 2 * time.Minute
	agyControlTimeout = 30 * time.Second
	// agyMCPConnectWait bounds how long a start waits, after its session
	// opened, for agy to reach the ws MCP route with the session's token.
	// agy connects its MCP servers before it answers the session request
	// (1.5.10), so a live token has resolved by then; the wait only covers
	// the route's own lag.
	agyMCPConnectWait = 10 * time.Second
	// agyWakeUsageQuiet closes an unsolicited background-wakeup turn once
	// usage_update arrives and no tool_call follows (agy emits tool_call in
	// the same burst as usage_update, whereas a final reply ends right after
	// usage_update). agyWakeIdleQuiet is the fallback when no usage_update
	// arrives.
	agyWakeUsageQuiet = 1500 * time.Millisecond
	agyWakeIdleQuiet  = 30 * time.Second
)

// agyDropEnv are the parent harness variable prefixes an agy session starts
// without. wsharnessenv.Drop removes ws's own session identity.
var agyDropEnv = []string{"CLAUDE", "CODEX_", "PI_", "ORCA_"}

// agyCutoverMode is the native mode a cutover agy session runs in: the one
// that asks before each run_command, so the daemon can refuse it.
const agyCutoverMode = "default"

// parseAgyProbeVersion reads agy --version's stdout: one line holding a
// dotted version, optionally after the literal "agy" ("1.6.4",
// "agy 1.6.4"). Anything else (an empty or multi-line answer, a flag, an
// extra token, a version cutoverVersionFor cannot read) is refused.
func parseAgyProbeVersion(stdout string) (string, bool) {
	out := strings.TrimSpace(stdout)
	if out == "" || strings.ContainsAny(out, "\r\n") {
		return "", false
	}
	fields := strings.Fields(out)
	if len(fields) == 2 && fields[0] == "agy" {
		fields = fields[1:]
	}
	if len(fields) != 1 {
		return "", false
	}
	ver := fields[0]
	if !strings.Contains(ver, ".") {
		return "", false
	}
	if _, ok := parseHarnessVersion(ver); !ok {
		return "", false
	}
	return ver, true
}

// agyExecCutoverInstruction is appended to a cutover agy session's system
// prompt at session creation, and sent once as a prompt at the end of a
// turn whose run_command call the daemon refused (or that ran one without
// a permission request): agy shows the model no refusal text of its own.
const agyExecCutoverInstruction = "Shell commands do not run through `run_command` in this session: every `run_command` call is refused. Run commands with the ws exec tools instead: `exec_shell` (cmd: one shell line) or `exec_run` (exe and args, no shell), including thin clients waiting on another host (ssh, curl). When listed, `exec_locked` also supports optional remote offload via configured `exec.lock_profiles` profiles. Do not delegate shell commands to `invoke_subagent` to bypass this rule. Each waits up to its execution window, then answers with an exec id it keeps running under (async answers with the id at once); follow a running job with `exec_tail`, `exec_stop` and `exec_list`. Set `stdin_open: true` at launch to send input later with `exec_write`. A job that outlives its call reports its completion to you as a message, so you need not wait in the turn for it."

// agyUnrequestedCommandWarning is surfaced to the user when ~/.gemini
// always-allow rules let run_command execute without a permission request
// under the exec cutover.
const agyUnrequestedCommandWarning = "A native run_command ran without a permission request under the exec cutover (check ~/.gemini always-allow rules so shell commands route through ws exec tools)."

// agyRingSkip matches agy's thought chunks, which the mapper drops: a
// lead's holder keeps them out of its ring. A line whose shape this no
// longer matches is kept.
const agyRingSkip = `^\{"jsonrpc":"2\.0","method":"session/update","params":\{"sessionId":"[^"]*","update":\{"sessionUpdate":"agent_thought_chunk"`

// agyRingPulse replaces dropped thought lines at a bounded rate. It is a
// content-free session update, so old and new mappers both turn it into the
// existing in-memory ModelActivity signal without exposing thought text.
const agyRingPulse = `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"ws_activity"}}}`

// Executable is the agy command availability is checked against.
func (b AgyBackend) Executable() string {
	if b.Command != "" {
		return b.Command
	}
	return "agy"
}

// ResolveCommand resolves the agy executable and any leading arguments the same
// way hosted launches do (honouring Command overrides and unwrapping Windows
// cmd-shims) without spawning a process.
func (b AgyBackend) ResolveCommand() (string, []string, error) {
	prog, pre, _, err := registeredHarnessCommand(b.Command, "agy")
	return prog, pre, err
}

// agyChoices holds the last session's model and thought-level report,
// which wins over the session-less `agy models` listing.
var agyChoices struct {
	mu      sync.Mutex
	models  []ModelChoice
	efforts []string
	byHome  map[string]agyChoiceEntry
}

// Choices uses the last session's report, else a session-less listing.
func (b AgyBackend) Choices(ctx context.Context) ([]ModelChoice, []string, error) {
	return b.hostedChoices(ctx)
}

// agyEnv is a lead's environment: the daemon's without the parent harness
// sessions' variables and ws's own launcher state (including the HTTP MCP
// credentials: agy takes them in its session request), plus the hosted-session
// variables.
func agyEnv(spec StartSpec) []string {
	set := map[string]string{}
	if spec.Lead != nil {
		for name, value := range spec.Lead.Env {
			set[name] = value
		}
	}
	env := harnessEnv(wsharnessenv.Drop(spec.Env), agyDropEnv, nil, set)
	if spec.Lead != nil && spec.Lead.FrameTrace != "" {
		env = withGODEBUG(env, agyFrameTraceGODEBUG)
	}
	return agyApplySlotEnv(env, agySlotHome(spec), runtime.GOOS == "windows")
}

// agyFrameTraceGODEBUG turns on Go's verbose HTTP/2 frame logging: level 2
// adds the framer read and write lines, whose framer pointer tells
// connections apart and whose stream id tells requests apart.
const agyFrameTraceGODEBUG = "http2debug=2"

// withGODEBUG adds setting to env's GODEBUG, after any settings already
// there (a later setting of the same name wins).
func withGODEBUG(env []string, setting string) []string {
	for i, kv := range env {
		if value, ok := strings.CutPrefix(kv, "GODEBUG="); ok {
			if value != "" {
				setting = value + "," + setting
			}
			out := slices.Clone(env)
			out[i] = "GODEBUG=" + setting
			return out
		}
	}
	return append(slices.Clone(env), "GODEBUG="+setting)
}

// Start launches `agy acp` for spec and, unless it rejoins a held process,
// opens the session before it returns: initialize, then session/new or
// session/resume with the ws MCP server, then the conversation's model,
// effort and mode.
func (b AgyBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if spec.Ephemeral {
		spec.Lead = nil
		spec.Holder = nil
		spec.MCPSession = nil
		spec.audit = nil
		spec.ExecCutover = false
	}
	if spec.WebResearchOnly {
		spec.PermissionLevel = PermissionReadOnly
		spec.MCPSession, spec.WSMCP = nil, nil
		spec.Lead = nil
	}
	if spec.Lead != nil && spec.Holder == nil {
		return nil, errors.New("agy backend: a hosted lead requires a session holder")
	}
	attach := spec.Holder != nil && spec.Holder.id != ""
	if !attach && !spec.Ephemeral && !spec.WebResearchOnly && spec.MCPSession == nil {
		return nil, errors.New("agy backend: agy reaches ws tools only over the daemon's HTTP MCP route, and none is available; no process was started without ws tools")
	}
	if err := agySeedEphemeralSlotAuth(spec); err != nil {
		return nil, err
	}
	command, pre, resolvedBinary, err := registeredHarnessCommandFor(b.Command, "agy", spec.lookPath, spec.binaryResolver)
	if err != nil {
		return nil, fmt.Errorf("agy backend: %w", err)
	}
	// Ephemeral slots run one shared `agy acp` process per slot (without
	// --process-per-session, which is only needed for client-configured HTTP
	// MCP servers) under an isolated --gemini-dir so Reset can reuse the
	// resident process via session/new.
	slotHome := agySlotHome(spec)
	rawEnv := harnessBinaryEnvironmentFor(agyEnv(spec), resolvedBinary, spec.binaryResolver)
	var args []string
	var cmdDir string
	var cmdEnv []string
	if agyShardEligible(spec, rawEnv) {
		args = agyShardLaunchArgs(pre, slotHome)
		cmdDir = agyShardNeutralDir()
		cmdEnv = agyShardEnv(rawEnv, shardRole(spec))
		resolvedArgv := append([]string{command}, args...)
		slot := wscred.NormalizeAccountSlotID(spec.AccountSlotID)
		releaseShardGate, err := agyAcquireShardSlot(ctx, slot)
		if err != nil {
			return nil, fmt.Errorf("agy backend: %w", err)
		}
		defer releaseShardGate()
		key := agyBuildShardKey(spec, resolvedArgv, slotHome, cmdEnv)
		spec.Holder.shardKey = &key
		spec.Holder.shardStartErr = ctx.Err
	} else {
		args = agyLaunchArgs(pre, spec)
		cmdDir = spec.workDir()
		cmdEnv = rawEnv
	}
	// Both roles use the user's agy home and default agent. A rejoin
	// attaches to the running process; startChild ignores cmd.
	cmd := exec.Command(command, args...)
	cmd.Dir = cmdDir
	cmd.Env = cmdEnv
	if spec.Holder != nil {
		spec.Holder.ringSkip = agyRingSkip
		spec.Holder.ringPulse = agyRingPulse
		if spec.Lead != nil && spec.Lead.FrameTrace != "" {
			// The holder filters the trace out of stderr before its ring.
			spec.Holder.http2Capture = &wsholder.HTTP2Capture{Path: spec.Lead.FrameTrace, MaxBytes: agyFrameCaptureMaxBytes}
		}
	}
	m := newACPMapper(spec.SessionID, agyDialect{slotHome: slotHome})
	// Set before startChild: a rejoin's holder replay maps through m too.
	m.lead = spec.Lead != nil
	m.ephemeral = spec.Ephemeral
	m.webResearchOnly = spec.WebResearchOnly
	m.cutover = spec.ExecCutover
	m.warnNativeSubagent = spec.ExecCutover && (spec.Lead == nil || !spec.Lead.PreferNativeSubagent)
	m.recoveredSteers = slices.Clone(spec.RecoveredSteers)
	m.reattachedPromptAfter = spec.reattachedPromptAfter
	sp, err := startChild(spec, cmd, m, acpProtocol{})
	if err != nil {
		return nil, err
	}
	// The pool's launch deadline bounds only this initial handshake; the
	// retained spec (used by Reset) must not carry it.
	storedSpec := spec
	storedSpec.ephemeralStartupDeadline = time.Time{}
	p := &acpProcess{
		streamProcess: sp, m: m, worker: spec.Lead == nil,
		ephemeral: spec.Ephemeral, ephemeralSpec: storedSpec,
		epoch: strconv.FormatInt(time.Now().UnixNano(), 36),
	}
	m.setWakeClose(p.closeUnsolicitedTurn)
	holder, pid, _ := sp.HolderInfo()
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	if s := spec.MCPSession; s != nil {
		// A retention launch proves its physical host here, after
		// startChild and before Started/p.open send credentials: a
		// staged launch selects its entry now (revoking the loser),
		// a plain one records the proven tuple on its fresh entry.
		// The early holder record is refreshed with the final token
		// when the session was repointed at a retained candidate.
		if s.finalizeRecycle != nil && s.finalizeRecycle(holder, pid, cmd.Env) && spec.Holder != nil && spec.Holder.spawned != nil {
			spec.Holder.spawned(holder, pid)
		}
		if s.Started != nil {
			s.Started(cmd.Env, pid)
		}
	}
	if attach {
		return p, nil
	}
	// agy connects ws-mcp inside its session request. A lead's row must
	// name this process first; a worker has no hosted-lead registration.
	if spec.Lead != nil && spec.Lead.Spawned != nil {
		spec.Lead.Spawned(holder, pid)
	}
	if err := p.open(ctx, spec); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("agy backend: %w", err)
	}
	if s := spec.MCPSession; s != nil && s.activateRecycle != nil && !s.activateRecycle() {
		// A reused candidate stayed parked fail-closed through open;
		// a terminal void raced it, so nothing may serve on it.
		_ = p.Close()
		return nil, errors.New("agy backend: retained MCP session was voided during start")
	}
	reportInjectedPrompt(spec, p.promptBytes)
	return p, nil
}

// newAgyMapper is the shared ACP mapper under agy's dialect.
func newAgyMapper(sessionID string) *acpMapper {
	return newACPMapper(sessionID, agyDialect{})
}

func agyEscalationAdapter() EscalationAdapterDescriptor {
	return EscalationAdapterDescriptor{Name: "acp", Wired: false, Kinds: []EscalationKind{EscalationPendingOperation}}
}
