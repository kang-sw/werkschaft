// exec_cutover.go decides whether a process starts under the exec cutover:
// its harness's native process tools (shell, background shell, monitor)
// removed, with the ws exec tools as their replacement. The decision is
// made at each new process start and stays with that process: a rejoin
// keeps what its process was started with (Record.ExecCutoverHolder), so a
// process already running when the cutover arrived, or one an older daemon
// started, keeps its native tools.
package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// ExecWSTools are the exec tools a cutover session calls in place of its
// native process tools.
var ExecWSTools = []string{"exec.locked", "exec.run", "exec.shell", "exec.stop", "exec.tail", "exec.list", "exec.write"}

// CodexReadWSTools are the read-only tools a cutover Codex session reads
// with in place of its shell; ws-mcp admits them for Codex only.
var CodexReadWSTools = []string{"fs.read", "fs.grep", "fs.list", "code.symbols", "fs.glob"}

// envNoAgent is ws-mcp's agentless product switch: it hides the exec tools,
// so a session under it has no replacement for its native ones.
const envNoAgent = "WS_MCP_NO_AGENT"

// ExecCutoverSupport is a backend's verified cutover mechanism
// (BackendRegistration.ExecCutover): how its launch removes the native
// process tools, and the oldest harness version that removal was verified
// on. A last reported version older than Since keeps native tools.
type ExecCutoverSupport struct {
	Since string
	// NoNativeTools marks a harness that has no native process tools at all:
	// it always runs commands through the ws exec tools, so rollout off
	// switches (including all=off) never disable its cutover.
	NoNativeTools bool
	// LaunchMode, when set, is the native permission mode a cutover lead
	// runs in whatever mode the user saved: launch, live settings changes,
	// in-stream reports and reconciliation all return to it, and the saved
	// mode stays on record for a start outside the cutover.
	LaunchMode string
	// RejectTools are native tools whose permission requests the daemon
	// refuses for a cutover session, live or replayed, ahead of bypass and
	// worker auto-approval: the harness cannot drop them at launch.
	RejectTools []string
	// SilentRouterAllow authorizes a single prompted operation for a private
	// router worker. Only adapters that can answer these prompts may use
	// this alternative to launch isolation. The role supplies the ws tools.
	SilentRouterAllow func(replyID string, req ApprovalRequest, wsTools []string) bool
	// AutoApprove, when set, reports whether a non-rejected permission prompt
	// in a cutover session is answered allow by the daemon (for example,
	// restoring saved auto or accept-edits behavior for non-exec tools while
	// the process stays in LaunchMode).
	AutoApprove func(rec Record, req ApprovalRequest) bool
	// Instruction is appended to a cutover session's system prompt at
	// session creation, and sent once as a prompt at the end of a turn in
	// which a RejectTools request was refused, or such a tool ran without
	// a request (Event.UnrequestedCommand). Empty sends nothing.
	Instruction string
	// UnrequestedCommandWarning is the user-visible session advisory surfaced
	// when a native process tool runs without a permission request under the
	// exec cutover. Empty falls back to a generic notice.
	UnrequestedCommandWarning string
	// PreLaunchVersion, when set, opts the harness into a bounded pre-launch
	// version probe (prelaunch_version_probe.go): a fresh start whose launch
	// binary has no stored version runs the probe once per unseen binary
	// fingerprint before the version gate (cutoverVersionFor) is read, so a
	// cold daemon or a just-upgraded binary starts under the cutover from its
	// first process instead of switching at its first recycle. Nil keeps the
	// fingerprint-only gate: the version stays unknown until a process of the
	// binary reports it.
	PreLaunchVersion *PreLaunchVersionProbe
}

// PreLaunchVersionProbe is a harness's opt-in pre-launch version probe: the
// launch command (program plus any shim prefix) run with Args appended, and
// Parse reading its stdout. Parse must accept only a version that
// versionInRange reads; anything else reports false and leaves the version
// unknown. Stderr is discarded, never parsed.
type PreLaunchVersionProbe struct {
	Args  []string
	Parse func(stdout string) (string, bool)
}

// execCutoverInputs is what a start's cutover decision reads besides the
// record: whether the process gets the daemon's trusted ws-mcp binding
// (an HTTP session token), and the ws-mcp entry's environment.
type execCutoverInputs struct {
	binding bool
	mcpEnv  map[string]string
	// binary fingerprints the binary the start launches (harnessBinaryOf).
	binary string
}

// execCutoverFor decides whether rec's next process starts under the exec
// cutover, and when not, why. Every condition must hold:
//   - the backend has a verified removal mechanism (registration metadata);
//   - a harness version a process last reported (to this daemon or a
//     predecessor) is known, was reported by a process of the binary this
//     start launches (harness_versions.go), and is not older than the one
//     that mechanism was verified on; anything else keeps native tools;
//   - the process gets the trusted binding that hosted exec jobs require
//     (a Pi bridge or Claude stdio fallback has none), and the daemon's
//     hosted exec jobs are open and bound (BindExecJobs);
//   - its ws tools include the replacement (cutoverReplacement): a lead
//     lists every ws tool, a worker only its profile's allowlist, and
//     agentless ws-mcp lists no exec tool;
//   - the harness's rollout switch is on, and Claude has not opted out
//     (claude.exec_cutover_enabled defaults to on).
func (c *conv) execCutoverFor(rec Record, def Profile, in execCutoverInputs) (bool, string) {
	reg := c.r.opts.Backends[rec.Backend]
	if reg.ExecCutover == nil {
		return false, "the harness has no verified native tool removal"
	}
	if ok, why := c.cutoverVersionFor(rec, reg.ExecCutover.Since, in.binary); !ok {
		return false, why
	}
	if !in.binding {
		return false, "the process has no trusted ws-mcp binding (stdio or bridge fallback)"
	}
	if c.r.execJobs() == nil {
		// ws-mcp lists the exec tools only over open hosted jobs: a store
		// that failed to open, or one the daemon has not bound yet, would
		// leave the process with neither its shell nor exec.shell.
		if c.r.execUnbound() {
			return false, "the daemon's hosted exec jobs are not bound yet"
		}
		return false, "the daemon's hosted exec jobs are not open"
	}
	if !rec.Lead {
		for _, name := range cutoverReplacement(reg.Lifecycle) {
			if !slices.Contains(def.WSTools, name) {
				return false, "the profile's ws tools have no " + name + " to replace the native tools with"
			}
		}
	}
	if envFlagOn(in.mcpEnv[envNoAgent]) || (in.mcpEnv[envNoAgent] == "" && envFlagOn(envValue(c.r.environ(), envNoAgent))) {
		return false, "agentless ws-mcp has no exec tools"
	}
	if !reg.ExecCutover.NoNativeTools {
		if on, why := c.execRolloutOn(rec); !on {
			return false, why
		}
	}
	return true, ""
}

// cutoverVersionFor shares the last-reported version and launch-binary gate
// between process and file tool removal. It performs no version subprocess
// itself: a harness that opts into ExecCutoverSupport.PreLaunchVersion has
// its version probed once per cold or changed launch binary before this
// gate runs (decideExecCutover -> ensurePreLaunchVersion); every other
// harness, and every start whose binary already has a stored version, reads
// only the store.
func (c *conv) cutoverVersionFor(rec Record, since, binary string) (bool, string) {
	if since != "" {
		switch seen := c.r.harnessVersion(rec.Backend); {
		case strings.HasPrefix(binary, harnessUnresolved):
			return false, "the harness command does not resolve to a file (" + strings.TrimPrefix(binary, harnessUnresolved) + "), so no reported version can verify the removal for it"
		case seen.Version == "":
			return false, "no process of the harness has reported its version yet, so the removal is unverified for it"
		case seen.Binary != binary:
			return false, fmt.Sprintf("the harness binary changed since a process of it reported version %s, so the removal is unverified for it", seen.Version)
		case !versionInRange(seen.Version, since, ""):
			return false, fmt.Sprintf("harness version %s is older than %s, where the removal was verified", seen.Version, since)
		}
	}
	return true, ""
}

// cutoverReplacement are the ws tools a worker profile's allowlist must
// name for its native tools to be removed: exec.shell, and for Codex,
// whose shell is also its read surface (LifecyclePolicy.ExecReadTools), the
// fs.* read tools.
func cutoverReplacement(life LifecyclePolicy) []string {
	if life.ExecReadTools {
		// code.symbols and fs.glob are listed when admitted but replace no
		// native tool, so allowlists without them keep the cutover.
		return append([]string{"exec.shell"}, slices.DeleteFunc(slices.Clone(CodexReadWSTools), func(name string) bool { return name == "code.symbols" || name == "fs.glob" })...)
	}
	return []string{"exec.shell"}
}

// execRolloutOn reads the harness's rollout switch: its bucket, then all,
// then the bare key; on unless one says off. A backend with an ExecOptIn
// (Claude's claude.exec_cutover_enabled) also needs it: on unless explicitly
// off. Config read errors keep native tools so command execution remains
// available. One resolution reads every scope's file once for all keys.
// When off, the second result says why.
func (c *conv) execRolloutOn(rec Record) (bool, string) {
	optIn := c.r.opts.Backends[rec.Backend].Lifecycle.ExecOptIn
	gated := optIn.Key != ""
	prefix := wsconfig.ItemExecNativeToolRemoval
	if gated {
		// The common prefix of both families is empty: every scope's file
		// is still read once, and the keys are picked below.
		prefix = ""
	}
	resolver := c.rolloutResolver(rec)
	values, err := resolver.ListScalars(rec.WSKey, prefix)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %s: %v\n", rec.ReplyID, wsconfig.ItemExecNativeToolRemoval, err)
		if gated {
			return false, optIn.Key + " could not be read: " + err.Error()
		}
		return true, ""
	}
	byKey := make(map[string]string, 4)
	for _, v := range values {
		if v.Key == optIn.Key || strings.HasPrefix(v.Key, wsconfig.ItemExecNativeToolRemoval) {
			byKey[v.Key] = v.Value
		}
	}
	for _, key := range []string{
		wsconfig.ItemExecNativeToolRemoval + "." + rec.Backend,
		wsconfig.ItemExecNativeToolRemoval + ".all",
		wsconfig.ItemExecNativeToolRemoval,
	} {
		value := strings.ToLower(strings.TrimSpace(byKey[key]))
		if value == "" {
			continue
		}
		if switchOff(value) {
			return false, wsconfig.ItemExecNativeToolRemoval + " is off for " + rec.Backend
		}
		break
	}
	if gated {
		if switchOff(strings.ToLower(strings.TrimSpace(byKey[optIn.Key]))) {
			return false, optIn.Key + " is off (the " + optIn.Label + " cutover is disabled)"
		}
	}
	return true, ""
}

// switchOff reports whether a lowered, trimmed switch value says off.
func switchOff(value string) bool {
	switch value {
	case "off", "false", "0", "no":
		return true
	}
	return false
}

// rolloutResolver is the config resolver rec's start reads its rollout
// switch with.
func (c *conv) rolloutResolver(rec Record) wsconfig.Resolver {
	cfg := c.r.opts.Config
	cfg.RepoRoot = rec.Root
	if roots, ok := c.r.opts.Keys.(interface{ Root(string) (string, bool) }); ok {
		if root, found := roots.Root(rec.WSKey); found {
			cfg.RepoRoot = root
		}
	}
	reader, _ := c.r.opts.Keys.(wsconfig.SessionReader)
	// Single-key additive builtin: only the Codex multiplexer switch
	// defaults on here; every other rollout key keeps its unset value.
	return wsconfig.NewResolver(cfg, map[string]string{wsconfig.ItemCodexAppServerMultiplexer: "true"}, reader, nil)
}

// errExecNotBound refuses a fresh process start before the daemon bound its
// hosted exec jobs (BindExecJobs): the start would decide its cutover with
// no jobs known and record "no cutover", which every later rejoin restores,
// so the session would keep its native tools for good (a process that
// rejoined the daemon's start and restarted in that window). Retryable:
// BindExecJobs has every conversation reconsider its restart.
var errExecNotBound = errors.New("the daemon's hosted exec jobs are not bound yet; retry once it has started")

// execUnbound reports whether a runner that expects hosted exec jobs
// (ExpectExecJobs) has not bound them yet.
func (r *Runner) execUnbound() bool {
	return r.exec.deferred.Load() && !r.exec.bound.Load()
}

// execNotBound refuses a fresh start of the session rec describes while the
// jobs are unbound, when that session runs, or ran, under the cutover
// (Record.ExecCutoverHolder): only its start would lose it. A session that
// never had the cutover starts as before, with its native tools, and a
// rejoin (attach) keeps its recorded cutover and never asks.
func (c *conv) execNotBound(rec Record) error {
	if rec.ExecCutoverHolder != "" && c.r.execUnbound() {
		return errExecNotBound
	}
	return nil
}

// decideExecCutover settles a new process start's cutover into spec and
// marks the start's ws-mcp token, so the connection lists the exec tools
// (and Codex's read tools) from its first request.
func (c *conv) decideExecCutover(rec Record, def Profile, spec *StartSpec, mcpEnv map[string]string) {
	in := execCutoverInputs{binding: spec.MCPSession != nil && spec.MCPSession.Token != "", mcpEnv: mcpEnv}
	if reg := c.r.opts.Backends[rec.Backend]; reg.ExecCutover != nil {
		launch := harnessLaunchFor(reg, c.r.lookPathFn(), c.r.harnessResolver())
		in.binary = launch.binary
		if reg.ExecCutover.PreLaunchVersion != nil {
			// Fresh starts only: rejoins and the forced explorer/silent and
			// web-research paths never reach here. Bounded and synchronous,
			// so a verified cold start enters the cutover from its first
			// process; any failure leaves the version unknown.
			c.r.ensurePreLaunchVersion(rec.Backend, reg.ExecCutover.PreLaunchVersion, launch)
		}
	}
	on, why := c.execCutoverFor(rec, def, in)
	spec.ExecCutover = on
	c.setStatus(func() { c.execCutover, c.launchBinary, c.unrequestedCmdWarn = on, in.binary, "" })
	c.cutoverInstructed = 0
	if on {
		c.r.markMCPCutover(rec.ReplyID, rec.Backend)
	} else if c.r.opts.Backends[rec.Backend].ExecCutover != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: keeps its native process tools: %s\n", rec.ReplyID, why)
	}
}

// rejoinExecCutover restores a rejoined process's cutover from its record:
// on only when the holder it runs under is the one started under it.
func (c *conv) rejoinExecCutover(rec Record) bool {
	on := rec.ExecCutoverHolder != "" && rec.ExecCutoverHolder == rec.HolderID
	// The binary a process this daemon did not launch ran from is unknown:
	// its version report is not kept.
	c.setStatus(func() { c.execCutover, c.launchBinary, c.unrequestedCmdWarn = on, "", "" })
	c.cutoverInstructed = 0
	if on {
		c.r.markMCPCutover(rec.ReplyID, rec.Backend)
	}
	return on
}

// legacyExecCutoverRouteMark is a fragment unreleased development builds
// appended to a cutover process's recorded ws-mcp route (Record.MCPURL) so
// that an older daemon would not recognise the route. It is no longer
// written: v0.51.0 compares the recorded route literally, and a marked one
// makes its lead and worker rejoin skip the token's reattachment, so the
// running process loses every ws tool until an idle restart. The record
// keeps the plain route a v0.51.0 daemon reattaches; the cutover itself
// lives in Record.ExecCutoverHolder (exec_cutover_holder_id), a top-level
// member v0.51.0's record serializer carries across its rewrites unread
// (wsagent/record.go UnmarshalJSON/MarshalJSON, unknown). A record written
// with the fragment is still read as this daemon's route.
const legacyExecCutoverRouteMark = "#exec-cutover"

// servesMCPURL reports whether a recorded route is this daemon's.
func (r *Runner) servesMCPURL(recorded string) bool {
	return strings.TrimSuffix(recorded, legacyExecCutoverRouteMark) == r.mcpURL()
}

// cutoverStoreGone reports whether c's process runs under the cutover while
// this daemon's hosted exec jobs are bound without a store (BindExecJobs(nil):
// the store failed to open). ws-mcp lists the exec tools only over open
// hosted jobs, so a process rejoined from a predecessor's record has had
// its native tools removed with nothing to replace them: it restarts at its
// first idle point, which decides the cutover afresh (execCutoverFor keeps
// native tools without hosted jobs). Before the daemon binds, nothing is
// known: BindExecJobs signals every conversation (execReconsider) and this
// is read then.
func (c *conv) cutoverStoreGone() bool {
	// Explorers deliberately have no replacement exec tools or job store.
	return c.execCutover && !boardExplorerPrompt(c.systemPrompt) && c.r.exec.bound.Load() && c.r.execJobs() == nil
}

// cutoverToolsFor returns the tools of want that p's ws tools admit, in
// want's order: all of them when p names no ws tools (a lead, whose ws-mcp
// lists every tool; a worker without an allowlist has no ws-mcp and never
// starts under the cutover).
func cutoverToolsFor(p Profile, want []string) []string {
	out := make([]string, 0, len(want))
	for _, name := range want {
		if len(p.WSTools) == 0 || slices.Contains(p.WSTools, name) {
			out = append(out, name)
		}
	}
	return out
}

// cutoverHolder is the value Record.ExecCutoverHolder takes for a process
// started under holder id.
func cutoverHolder(on bool, id string) string {
	if on {
		return id
	}
	return ""
}

// markMCPCutover marks conversation id's current ws-mcp token as a cutover
// process's, for harness backend (ResolveMCPToken hands it to ws-mcp).
func (r *Runner) markMCPCutover(id, backend string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpMarkTargetLocked(id); t != nil {
		t.cutover = backend
	}
}

// noteHarnessVersion keeps a process's report of backend's version,
// launched from binary (harnessVersions.note). The live report is
// authoritative: it overwrites a pre-launch probe's record of the same
// binary (logging the disagreement without either version: the report is
// unvalidated process output), and becomes the pre-launch cache's result
// for that binary (preLaunchVersionCache.noteLive), so neither a failed
// nor a disagreeing probe of it outlives the report.
func (r *Runner) noteHarnessVersion(backend, version, binary string) {
	prev := r.versions.note(backend, version, binary)
	if version == "" || !validProbeFingerprint(binary) {
		return
	}
	r.preLaunch.noteLive(binary, version)
	if prev.Binary == binary && prev.Version != "" && prev.Version != version && r.opts.Log != nil {
		fmt.Fprintf(r.opts.Log, "agent runner: %s live version report for %s differs from the stored version; the live report wins\n", backend, binary)
	}
}

// harnessVersion is backend's last reported version and binary.
func (r *Runner) harnessVersion(backend string) harnessSeen {
	return r.versions.get(backend)
}

// envValue is name's value in env, "" when absent.
func envValue(env []string, name string) string {
	prefix := name + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return env[i][len(prefix):]
		}
	}
	return ""
}

// envFlagOn reports a boolean environment switch that is on.
func envFlagOn(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// cutoverSupport is c's backend's cutover support while its current
// process runs under the cutover, nil otherwise.
func (c *conv) cutoverSupport() *ExecCutoverSupport {
	if !c.execCutover {
		return nil
	}
	return c.r.opts.Backends[c.rec.Backend].ExecCutover
}

// cutoverLaunchMode is the native mode a cutover lead must run in, "" when
// none is imposed.
func (c *conv) cutoverLaunchMode() string {
	if s := c.cutoverSupport(); s != nil && c.rec.Lead {
		return s.LaunchMode
	}
	return ""
}

// holdWorkerCutoverMode returns a cutover worker's process to its launch
// mode when it runs in another (reported is the mode it reports). A
// lead's mode goes through its settings reconciliation instead.
func (c *conv) holdWorkerCutoverMode(reported string) {
	s := c.cutoverSupport()
	if s == nil || s.LaunchMode == "" || c.rec.Lead || reported == "" || reported == s.LaunchMode || c.proc == nil {
		return
	}
	if err := controlsFor(c.proc).setPermissionMode(s.LaunchMode); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: return to native %s under the exec cutover: %v\n", c.rec.ReplyID, s.LaunchMode, err)
		return
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: returned from native %s to %s under the exec cutover\n", c.rec.ReplyID, reported, s.LaunchMode)
}

// cutoverRejects reports whether the daemon refuses a permission request
// for tool in c's current process.
func (c *conv) cutoverRejects(tool string) bool {
	s := c.cutoverSupport()
	return s != nil && slices.Contains(s.RejectTools, tool)
}

// cutoverAutoApproves reports whether a non-rejected permission request is
// auto-approved by the backend's cutover policy for rec.
func (c *conv) cutoverAutoApproves(rec Record, a ApprovalRequest) bool {
	s := c.cutoverSupport()
	return s != nil && s.AutoApprove != nil && !c.cutoverRejects(a.Tool) && s.AutoApprove(rec, a)
}

// rejectCutoverRequest refuses a's permission request (reject_once) and
// owes the turn its instruction prompt. It reports whether a was such a
// request; one the process cannot be told about stays pending for the
// caller's ordinary path to refuse later.
func (c *conv) rejectCutoverRequest(a ApprovalRequest) bool {
	if !c.cutoverRejects(a.Tool) {
		return false
	}
	answerer := controlsFor(c.proc).approval
	if answerer == nil {
		return false
	}
	if err := c.sendApproval(answerer, a, false, ""); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: refuse %s: %v\n", c.rec.ReplyID, a.Tool, err)
		return false
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: refused %s %s under the exec cutover\n", c.rec.ReplyID, a.Tool, a.ID)
	c.oweCutoverInstruction(a.ID)
	return true
}

// rejectCutoverPending refuses every waiting request the cutover refuses:
// a replayed one at a rejoin's end, or one that was waiting when the mode
// changed. It runs before bypass or worker auto-approval may answer them.
func (c *conv) rejectCutoverPending() {
	if c.replaying || c.cutoverSupport() == nil {
		return
	}
	for _, a := range slices.Clone(c.approvals) {
		if c.daemonOwnedApproval(a.ID) {
			continue
		}
		if c.rejectCutoverRequest(a) {
			c.dropApproval(a.ID, false)
		}
	}
}

// oweCutoverInstruction notes that this turn owes its instruction prompt,
// keyed by the turn's first trigger (a refused request's or an unrequested
// run's tool call id), so a replay of the same turn owes the same one. When no
// instruction can be sent (empty instruction or cap reached), no hold is set
// so the turn reports normally when it ends.
func (c *conv) oweCutoverInstruction(trigger string) {
	if c.cutoverNudge != "" {
		return
	}
	s := c.cutoverSupport()
	if s == nil || s.Instruction == "" {
		return
	}
	if c.cutoverInstructed >= cutoverInstructionCap {
		if !c.replaying && c.r != nil && c.r.opts.Log != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: exec cutover instruction not sent again: this process had %d already\n", c.rec.ReplyID, c.cutoverInstructed)
		}
		return
	}
	c.cutoverNudge = trigger
}

// unrequestedCommand handles a native process tool that ran with no
// permission request (a rule the user's own harness settings allow, say):
// a log warning, a user-visible session advisory, and the same single
// instruction at the turn's end.
func (c *conv) unrequestedCommand(toolCallID string, quiet bool) {
	s := c.cutoverSupport()
	if s == nil {
		return
	}
	if !quiet {
		fmt.Fprintf(c.r.opts.Log, "agent %s: warning: a native command ran without a permission request (%s) under the exec cutover\n", c.rec.ReplyID, toolCallID)
		warn := s.UnrequestedCommandWarning
		if warn == "" {
			warn = "A native command ran without a permission request under the exec cutover."
		}
		c.setStatus(func() { c.unrequestedCmdWarn = warn })
		c.changed(false)
	}
	c.oweCutoverInstruction(toolCallID)
}

// unrequestedSubagent handles a native subagent tool call observed in a
// cutover session whose policy does not prefer native subagents: a log
// warning and the same single turn-end instruction redirect.
func (c *conv) unrequestedSubagent(toolCallID string, quiet bool) {
	if c.cutoverSupport() == nil {
		return
	}
	if !quiet {
		fmt.Fprintf(c.r.opts.Log, "agent %s: warning: a native subagent tool ran (%s) under the exec cutover\n", c.rec.ReplyID, toolCallID)
	}
	c.oweCutoverInstruction(toolCallID)
}

// cutoverInstructionCap bounds the instruction prompts one process is
// sent: a model that keeps calling the refused tool after them is not
// prompted again, and its turns report as they end.
const cutoverInstructionCap = 3

// cutoverEventPrefix starts the completion event id of a cutover
// instruction prompt.
const cutoverEventPrefix = "exec-cutover:"

// The turn-end redirect must carry the interrupted task forward: agy can
// end a refused run_command turn with no reply or model-visible reason.
const execCutoverContinuation = "Continue and complete the previous turn's task immediately, using the listed ws exec tools (`exec_shell`, `exec_run`, or `exec_locked`) for commands, following the session's execution guidance. If `run_command` was refused, that refusal interrupted your previous turn; it did not cancel the task. Do not merely acknowledge these rules or wait for new instructions."

// signalSpawn wakes the conversation's loop via a nonblocking coalesced signal
// on c.spawnC. Safe off-loop and when spawnC is nil.
func (c *conv) signalSpawn() {
	if c.spawnC == nil {
		return
	}
	select {
	case c.spawnC <- struct{}{}:
	default:
	}
}

// clearCutoverHold clears the cutover instruction hold on the loop, refreshes
// derived holding (notifying watchers and spawn parents on change), and wakes
// the loop so snapshots and idle/restart checks re-evaluate.
func (c *conv) clearCutoverHold() {
	c.cutoverInstructing, c.cutoverQueued = false, false
	if c.refreshHolding() {
		c.watched()
	}
	c.signalSpawn()
}

// sendCutoverInstruction delivers the turn's owed instruction once it has
// ended, through once-only completion admission: its event id names the
// process holder and the trigger, so a replay of the turn, or a daemon
// restart in between, finds it admitted. A worker's holding state stays on
// until the turn the instruction starts (cutoverInstructing), so its refused
// turn's empty reply is not auto-mailed as a completed turn; an instruction
// not admitted clears the hold and refreshes holding.
func (c *conv) sendCutoverInstruction() {
	trigger := c.cutoverNudge
	c.cutoverNudge = ""
	s := c.cutoverSupport()
	if trigger != "" && s != nil && s.Instruction != "" && c.cutoverInstructed >= cutoverInstructionCap {
		fmt.Fprintf(c.r.opts.Log, "agent %s: exec cutover instruction not sent again: this process had %d already\n", c.rec.ReplyID, c.cutoverInstructed)
		s = nil
	}
	if trigger == "" || s == nil || s.Instruction == "" {
		if trigger != "" {
			c.clearCutoverHold()
		}
		return
	}
	c.cutoverInstructed++
	rec := c.record()
	event := cutoverEventPrefix + rec.HolderID + ":" + trigger
	instruction := s.Instruction + "\n\n" + execCutoverContinuation
	c.cutoverInstructing, c.cutoverQueued = true, false
	c.r.wg.Add(1)
	go func() {
		defer c.r.wg.Done()
		outcome, err := c.r.AdmitCompletion(rec.ReplyID, rec.OpenGen, event, instruction)
		if err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: exec cutover instruction: %v\n", rec.ReplyID, err)
		}
		if err == nil && outcome == CompletionAccepted {
			// The turn that takes it from the inbox clears the hold; a
			// removal outside the runner is noticed once it is queued.
			c.do(func() {
				if c.cutoverInstructing {
					c.cutoverQueued = true
					c.cutoverInstructionGone()
				}
			})
			return
		}
		c.do(func() {
			c.clearCutoverHold()
		})
	}()
}

// cutoverInstructionLeft clears the instruction hold (cutoverInstructing)
// when recs, entries that just left c's inbox, hold the instruction,
// whichever way they left: a turn's drain, a steer into the running turn,
// an interrupt's take-back, or a drop. Derived holding is refreshed; a
// running turn settles when it ends. It runs in the loop.
func (c *conv) cutoverInstructionLeft(recs []wsinbox.Record) {
	if !c.cutoverInstructing {
		return
	}
	for _, rec := range recs {
		if strings.HasPrefix(rec.Entry.EventID, cutoverEventPrefix) {
			c.clearCutoverHold()
			return
		}
	}
}

// cutoverInstructionGone clears the instruction hold once the queued
// instruction is no longer held in c's inbox although no path of the
// runner took it: the dashboard's cancel and interrupt routes remove inbox
// entries themselves and only signal the inbox (Runner.InboxChanged). It
// reads the inbox only while the hold is on, and runs in the loop.
func (c *conv) cutoverInstructionGone() {
	if !c.cutoverInstructing || !c.cutoverQueued {
		return
	}
	held, err := wsinbox.Held(c.inbox)
	if err != nil {
		return
	}
	for _, rec := range held {
		if strings.HasPrefix(rec.Entry.EventID, cutoverEventPrefix) {
			return
		}
	}
	c.clearCutoverHold()
}
