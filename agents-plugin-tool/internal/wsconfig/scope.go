package wsconfig

import (
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsracegroup"
	"slices"
	"strings"
)

// Scope identifies which config layer holds a value. The resolution order is:
// session > project > repo > global > builtin (highest to lowest precedence).
type Scope string

const (
	// ScopeSession is the ephemeral per-key session store (sessions/<key>/key.json).
	ScopeSession Scope = "session"
	// ScopeProject is the per-clone, machine-local file
	// (<CacheRoot>/proj/<rootID>/config.json).
	ScopeProject Scope = "project"
	// ScopeRepo is the committed, version-tracked project file
	// (<repo-root>/.ws-workflow/config.json). Unlike ScopeProject it is checked
	// into the downstream repository, so it carries a project-wide decision that
	// is shared across every contributor and read deterministically by the tools.
	// It sits below the machine-local project scope so a per-machine override can
	// still win for local experimentation, and above global so a committed
	// project baseline overrides a cross-project user default. config.tune
	// writes it in the caller's worktree (validating the value on the way) and
	// leaves staging to the caller's git.commit, following note.write's repo
	// layer.
	ScopeRepo Scope = "repo"
	// ScopeGlobal is the cross-project global file (~/.ws/config.json).
	ScopeGlobal Scope = "global"
	// ScopeBuiltin is the code-default floor; returned when no file scope holds the key.
	ScopeBuiltin Scope = "builtin"
)

// Well-known item key constants for registered config items. Use these instead of
// raw string literals to ensure consistent naming across packages.
const (
	// HostedPluginPackageKey selects the plugin package for daemon-launched
	// processes. Values: ws or wsflow (builtin default). Global-only.
	HostedPluginPackageKey = "hosted.plugin_package"

	// ItemHostedLeadIdleTimeoutSeconds controls lead auto-parking; 0 disables it.
	ItemHostedLeadIdleTimeoutSeconds = "hosted.lead_idle_timeout_seconds"

	// ItemWorkflowPreferSubagent is the delegation-posture preference (on|off)
	// for default delegation of eligible general work through lead-delegate.
	// It resolves through every scope (session > project > repo > global >
	// builtin); a write naming no scope lands in global. Builtin default: on.
	ItemWorkflowPreferSubagent = "workflow.prefer_subagent"

	// ItemWorkflowPreferDiagram controls whiteboard explanation style across harnesses.
	ItemWorkflowPreferDiagram = "workflow.prefer_diagram"

	// ItemWorkflowWhiteboardLogEmoji enables status prefixes only on wb:log lines.
	ItemWorkflowWhiteboardLogEmoji = "workflow.whiteboard_log_emoji"

	// ItemWorkflowWhiteboardEnabled gates the workflow manual's whiteboard
	// section, which makes the session whiteboard the lead's primary channel
	// to the user. It gates only that text: the whiteboard tools work in
	// every lead session. It is harness-bucketed: values are stored under
	// ItemWorkflowWhiteboardEnabled+"."+<claude|codex|pi|agy|werk|all>, and a value
	// under this bare key is a legacy value read in the all position.
	// Builtin default: off, held on the bare key only.
	ItemWorkflowWhiteboardEnabled = "workflow.whiteboard_enabled"

	// ItemWorkflowTrackerEnabled gates the workflow manual's tracker
	// section, which tells the lead to record work in the user's registered
	// tracker stores. It gates only that text: the tracker tools work in
	// every top-level lead session, and the background poll and the
	// lead-session-start check ignore it. It is harness-bucketed like
	// ItemWorkflowWhiteboardEnabled: values are stored under
	// ItemWorkflowTrackerEnabled+"."+<claude|codex|pi|agy|werk|all>, and a value
	// under this bare key is a legacy value read in the all position.
	// Builtin default: off, held on the bare key only.
	ItemWorkflowTrackerEnabled = "workflow.tracker_enabled"

	// ItemWorkflowProfile selects the lead playbook profile: direct reads the
	// base playbooks, orchestrate selects the <name>.orchestrate.md profile
	// variants where present, for top-level lead keys only. It is
	// harness-bucketed like ItemWorkflowWhiteboardEnabled: values are stored
	// under ItemWorkflowProfile+"."+<claude|codex|pi|agy|werk|all>, and a value under
	// this bare key is a legacy value read in the all position.
	// Builtin default: direct, held on the bare key only.
	ItemWorkflowProfile = "workflow.profile"

	// ItemWorkflowMode selects the workflow mode (wsflow or vanilla) as a
	// plain, non-bucketed string in overrides. It resolves through every
	// scope (session > project > repo > global > builtin) and defaults to
	// a global write. Builtin default: wsflow.
	ItemWorkflowMode = "workflow.mode"

	// ItemSageReview is the layered config key for the completeness stage of the
	// sage review gate at actionable ready/ promotion. Value "auto" requires the
	// completeness reviewer; "ask" recommends it; absent/empty/"off" skips it.
	// The design stage has its own key (ItemSageReviewDesign); this key no longer
	// governs it. Builtin default: auto.
	ItemSageReview = "sage_review"

	// ItemSageReviewDesign is the layered config key for the design stage of the
	// sage review gate at actionable ready/ promotion, with the same off|ask|auto
	// domain as ItemSageReview. Epics are exempt: an epic's explicitly invoked
	// design review runs regardless of this key. Builtin default: off — design
	// review is an opt-in for users who hand most work to agents.
	ItemSageReviewDesign = "sage_review_design"

	// ItemTicketReviewAutoAck gates whether the ticket-handler playbook can
	// auto-confirm, without a caller round, an announced or
	// technical Open Decision Queue item raised by a fact-populator decision
	// gap or by a reviewer issue marked autonomous. Values: "on" (builtin
	// default) or "off", which restores the acknowledgement rule for those
	// items. Read by shared playbook rendering through the session resolver,
	// so session, project, and repo scopes apply.
	ItemTicketReviewAutoAck = "ticket_review_auto_ack"

	// ItemReviewPhase selects the worker's per-phase independent code review that
	// route.resolve_implement allocates. Values: "lite" (one fresh medium-tier
	// reviewer covering correctness and test integrity, one pass, whatever the
	// risk facts say), "full" (the risk-keyed allocation and two-round
	// protocol), or "off" (no per-phase review; the pre-merge range review
	// remains the integration net). An explicit policy.review.override of
	// single/partitioned wins over every value. Builtin default: lite.
	ItemReviewPhase = "review_phase"

	// ItemSageReviewDesignTier is the model capability tier for the design reviewer
	// delegate. Accepted values mirror the ws tier vocabulary (small/medium/large/xlarge).
	// Builtin default: "large".
	ItemSageReviewDesignTier = "sage_review_design_tier"

	// ItemSageReviewCompletenessTier is the model capability tier for the
	// completeness reviewer delegate. Builtin default: "medium".
	ItemSageReviewCompletenessTier = "sage_review_completeness_tier"

	// ItemWorkflowLang is the layered config key for the user's preferred
	// conversation language. When set, playbook.read injects a language-binding
	// instruction into the UserPreferenceSection seed of lead-workflow-manual.
	// Empty string means no binding (no injection). Declared default scope:
	// ScopeGlobal (language is a cross-project user preference).
	ItemWorkflowLang = "workflow.lang"

	// ItemWorkflowSkepticalPosture controls whether the workflow manual renders
	// a skeptical-posture block reminding the AI to treat user claims as
	// hypotheses requiring evidence rather than ground truth. This exists because
	// LLMs tend to accept user statements (e.g. casual examples, remembered names)
	// at face value and propagate them without verification.
	// Values: "on" (default) or "off".
	ItemWorkflowSkepticalPosture = "workflow.skeptical_posture"

	// ItemBootstrapAlarm gates the session-bootstrap staleness warning that
	// fires when a downstream project's root AGENTS.md Template Version tag is
	// behind the shipped lead-bootstrap template's tag. Values: "on" (builtin
	// default) or "off". Global-only: this is a cross-project user preference
	// about warning noise, not a per-project opt-in.
	ItemBootstrapAlarm = "bootstrap_alarm"

	// ItemAgentGitSearchRoots lists extra directories, beyond the project
	// roots of recent sessions, that the read-only git.search tool may read:
	// absolute paths joined with the platform path-list separator (":" POSIX,
	// ";" Windows). Global-only: it widens what a hosted agent may read on
	// this machine, so a project or committed repo file must not set it.
	// Builtin default: empty. It is not an agent.profile.<name> key: that
	// family is matched by its own longer prefix.
	ItemAgentGitSearchRoots = "agent.git_search_roots"

	// ItemAgentTierAliases maps user-chosen names to agent.spawn tiers:
	// whitespace-separated name=<harness>.<tier> pairs, for example
	// "mockup=werk.large quick=claude.small". Global-only: an alias is the
	// user's own vocabulary across projects. Builtin default: empty.
	//
	// Deprecated: agent.tier_routing user nodes and bundles replace it. It
	// still resolves (exact-name precedence in TierGraph.Resolve) and stays
	// declared for config.tune, so an older binary's alias keeps working; the
	// settings page offers only a clear banner for a stored value.
	ItemAgentTierAliases = "agent.tier_aliases"

	// ItemAgentRejectBareSpawnTier controls opt-in bare spawn tier rejection.
	ItemAgentRejectBareSpawnTier = "agent.reject_bare_spawn_tier"

	// ItemAgentTierRoutingExpose lists the user's own agent.tier_routing
	// nodes and bundles, with their targets, in the lead workflow manual's
	// "Choosing a tier" section. Values: "on" or "off" (builtin default:
	// off, which adds nothing). A sibling of agent.tier_routing rather than a
	// field in it: that value is strictly decoded, so a new field would make
	// an older binary refuse the whole graph.
	ItemAgentTierRoutingExpose = "agent.tier_routing_expose"

	// ItemAgentTierRoutingGuidance is the user's free-form routing
	// preference text (which tier to pick for which work), rendered in the
	// lead workflow manual's "Choosing a tier" section when non-empty.
	// Builtin default: empty, which adds nothing.
	ItemAgentTierRoutingGuidance = "agent.tier_routing_guidance"

	// ItemAgentTierRoutingDynamic enables opt-in dynamic tier selection on
	// agent.spawn using an ephemeral classifier call. Values: "true" or
	// "false" (builtin default: false, which uses static tier resolution with
	// no extra model call).
	ItemAgentTierRoutingDynamic = "agent.tier_routing_dynamic"

	// ItemAgentTierRoutingDynamicClassifier names the tier token (for example
	// "small" or "claude.small") resolved through the static tier resolver to
	// run the dynamic tier classifier call when agent.tier_routing_dynamic is
	// true. Deprecated: retained only so legacy configuration reads, writes
	// and retired-spelling canonicalization keep working at configuration
	// surfaces; runtime classifier selection no longer reads it and uses the
	// shared decision role instead.
	ItemAgentTierRoutingDynamicClassifier = "agent.tier_routing_dynamic_classifier"

	// ItemAgentTiny pins the decision model independently of spawn tiers.
	// Deprecated: retained only so legacy configuration reads, writes and
	// parsing keep working at configuration surfaces; runtime decision
	// selection no longer reads it and uses the shared decision role (with
	// harness lightweight defaults when unset) instead.
	ItemAgentTiny = "agent.tiny"

	// ItemAgentUserMessagePreRouter is a retained legacy global-only scalar.
	// Per-session pre-router mode in Session Controls supersedes it, and this
	// key has no runtime effect; stored values remain T0-compatible.
	ItemAgentUserMessagePreRouter = "agent.user_message_pre_router"

	// ItemAgentChildWaitingDays is how many days a spawned child agent may
	// sit in the child-agent-waiting state (asleep, no turn) after its last
	// activity before the daemon deletes it and its descendants. A positive
	// integer; global-only. Builtin default: 15.
	ItemAgentChildWaitingDays = "agent.child_waiting_days"

	// ItemAgentDisabledHarnesses lists machine-wide exclusions from new work.
	ItemAgentDisabledHarnesses = "agent.disabled_harnesses"

	// ItemAgentKeepAwakeDuringTurns makes the dashboard daemon hold one
	// idle-system-sleep assertion while any hosted lead or spawned agent turn
	// runs. Values: "true" or "false" (builtin default: false). Global-only:
	// one daemon serves every project and harness, so the value must not
	// depend on which project or package started it.
	ItemAgentKeepAwakeDuringTurns = "agent.keep_awake_during_turns"

	// ItemTicketAssigneeAware is the opt-in project gate for ticket assignee
	// awareness. Values: "on" or "off" (builtin default: off). It is meant to be
	// a shared, deterministic team decision, so a downstream project sets it in
	// the committed repo scope (.ws-workflow/config.json); it still resolves
	// through the normal chain, so a per-machine project override can win locally
	// (the feature is opt-in coordination, not adversarial enforcement — see
	// 260917-feat-ws-committed-project-config-scope's settled overridability
	// decision). Off means the entire assignee feature is inert. The key is
	// hyphenated (not the underscore form other items use) because it is the
	// literal key a downstream author hand-writes into .ws-workflow/config.json,
	// documented as `ticket-assignee-aware`; config.json keys are the item key
	// verbatim.
	ItemTicketAssigneeAware = "ticket-assignee-aware"

	// ItemWorktreePool is the pool location where worktree.acquire provisions
	// and recycles per-worker Git worktrees. The value is either an absolute
	// path or a template containing the $(GitRoot) and/or $(GitRootDirName)
	// tokens ($(GitRoot) binds to the primary (main) worktree root so a call
	// from any linked worktree resolves to the one shared pool;
	// $(GitRootDirName) is filepath.Base($(GitRoot))). The builtin default is
	// a filesystem sibling of the repo, outside the working tree, so IDEs do
	// not index the pooled worktrees — see
	// agents-plugin-tool/internal/mcp/worktree_tools.go's
	// defaultWorktreePoolTemplate for the exact template string.
	// provisionWorktree (not resolvePoolRoot, which stays a pure string
	// function) falls back to the in-tree legacyInTreePoolTemplate when the
	// sibling parent is not writable. Resolved through the layered config
	// (project/global/session files + builtin) rather than a dedicated
	// config.tune writer.
	ItemWorktreePool = "worktree_pool"

	// ItemWorktreeNudgeStaleDays and ItemWorktreeNudgePreservedGB are the
	// thresholds of worktree.acquire's once-a-day stale-pool nudge (whole
	// days without activity; whole GB of preserved ignored artifacts).
	// ItemWorktreeNudgeStaleDays also bounds worktree.remove's lease-recency
	// refusal.
	ItemWorktreeNudgeStaleDays   = "worktree.nudge_stale_days"
	ItemWorktreeNudgePreservedGB = "worktree.nudge_preserved_gb"

	// Review watermark policy and unreviewed debt thresholds.
	ItemReviewWatermarkMode   = "review.watermark_mode"
	ItemReviewWatermarkMerges = "review.watermark_merges"
	ItemReviewWatermarkLines  = "review.watermark_lines"

	// ItemGitCommitProvenance controls commit-message trailers only.
	ItemGitCommitProvenance = "git.commit_provenance"

	// ItemGitMergeSizeSoftBytes, ItemGitMergeSizeHardBytes, and
	// ItemGitMergeSizeExtensions drive git.merge's advisory source-file size
	// warnings: the soft byte limit a merge must not push a file past, the
	// hard byte limit at which any edit warns (0 disables either), and the
	// space-separated file extensions (without dots) the check covers.
	// ItemGitMergeSizeSoftLines and ItemGitMergeSizeHardLines are the
	// deprecated line-count predecessors: still declared so older
	// config.tune calls and stored values stay valid, but no longer read.
	ItemGitMergeSizeSoftBytes  = "git.merge_size_soft_bytes"
	ItemGitMergeSizeHardBytes  = "git.merge_size_hard_bytes"
	ItemGitMergeSizeSoftLines  = "git.merge_size_soft_lines"
	ItemGitMergeSizeHardLines  = "git.merge_size_hard_lines"
	ItemGitMergeSizeExtensions = "git.merge_size_extensions"

	// ItemAgyModelWaitTimeoutSeconds and ItemAgyModelWaitRetries configure the
	// model-stream silence watchdog for hosted Antigravity (agy) leads and
	// workers: seconds until recovery starts and automatic continue attempts.
	// Both are integers >= 0; zero disables the corresponding behavior.
	// Package manifests supply the defaults.
	ItemAgyModelWaitTimeoutSeconds = "agy.model_wait_timeout_seconds"
	ItemAgyModelWaitRetries        = "agy.model_wait_retries"
	// ItemAgyStallLogCheck gates a hosted agy lead's silence cutoff on agy's
	// own worker log showing no response headers for the current request;
	// ItemAgyHTTP2FrameTrace starts agy with an HTTP/2 frame trace kept as a
	// filtered capture file. Both are booleans read at process start.
	ItemAgyStallLogCheck   = "agy.stall_log_check"
	ItemAgyHTTP2FrameTrace = "agy.http2_frame_trace"
	// ItemAgyPreferNativeSubagent and ItemAgyAvoidAgySubagent control how a
	// hosted agy lead's delegation prompt and self-executed workflow text
	// handle its native subagent tool vs ws agent.spawn. Both are booleans
	// read from repo/project/global/builtin layers (no session scope).
	ItemAgyPreferNativeSubagent = "agy.prefer_native_subagent"
	ItemAgyAvoidAgySubagent     = "agy.avoid_agy_subagent"
	// ItemAgyACPMultiplexer enables opt-in sharing of one agy acp process
	// across eligible hosted Antigravity (agy) sessions on the same account
	// slot (default false, dedicated process per session). Read at launch;
	// package manifests supply the default.
	ItemAgyACPMultiplexer = "agy.acp_multiplexer"

	// ItemCodexAppServerMultiplexer opts hosted Codex launches into shared app-server processes.
	// Read at launch from project > repo > global > builtin layers; enabled by default.
	// Session overrides are intentionally unsupported.
	ItemCodexAppServerMultiplexer = "codex.app_server_multiplexer"

	// ItemExecNativeToolRemoval is the per-harness rollout switch of the
	// exec cutover: on (the default) launches a dashboard-hosted session
	// with its native process tools removed in favour of the ws exec tools,
	// off keeps them. Stored per harness bucket as
	// ItemExecNativeToolRemoval+"."+<claude|codex|pi|agy|werk|all>; a process
	// reads it at its start.
	ItemExecNativeToolRemoval = "exec.native_tool_removal"

	// ItemFSNativeToolRemoval is the default-on native file tool rollout switch with opt-out.
	// Stored as fs.native_tool_removal.<claude|codex|pi|pi-rpc|agy|werk|all>,
	// it is read at process start, looking up rec.Backend then all, default on.
	// Only claude and pi-rpc honor it.
	ItemFSNativeToolRemoval = "fs.native_tool_removal"

	// ItemFSReadConfinement selects hosted child fs.* read confinement:
	// off (builtin default), warn, or enforce. All four scopes are allowed;
	// a scope-less write lands in project.
	ItemFSReadConfinement = "fs.read_confinement"

	// ItemFSPipeEnabled opts into read-only text pipelines (builtin false).
	// Session, project, and global scopes are allowed; writes default to project.
	ItemFSPipeEnabled = "fs.pipe.enabled"

	// ItemMCPCodeMode selects compact tool discovery at connection start.
	ItemMCPCodeMode = "mcp.code_mode"

	// ItemAgentQuotaContinuation controls whether a hosted lead session
	// automatically schedules a continuation turn after hitting a usage limit:
	// off (builtin default) keeps continuation manual per session, auto
	// schedules continuation automatically. Stored per harness bucket as
	// ItemAgentQuotaContinuation+"."+<claude|codex|pi|agy|werk|all>.
	ItemAgentQuotaContinuation = "agent.quota_continuation"

	// ItemClaudeExecCutoverEnabled controls the Claude exec cutover for hosted
	// leads and spawned workers. Both packages default it to true in 0.52;
	// unset means on, explicit false/off/0/no opts out, and config read errors
	// keep native tools. Every other cutover condition still applies.
	ItemClaudeExecCutoverEnabled = "claude.exec_cutover_enabled"

	// ItemPrepareMode selects how the prepare step runs: "off" (builtin
	// default), "shadow", "warn", or "enforce". Allowed at session, project, and
	// global scope; a scope-less write lands in project. The committed repo
	// scope is forbidden, so a checked-in file cannot switch it on for every
	// contributor.
	ItemPrepareMode = "prepare.mode"

	// ItemPrepareTimeoutSec is the total budget of one prepare call in
	// seconds, fallback attempts included: an integer from 30 to 600 (builtin
	// default: 180). Allowed at project and global scope only; a scope-less
	// write lands in global.
	ItemPrepareTimeoutSec = "prepare.timeout_sec"
)

func init() {
	RegisterGlobalOnly(wslockremote.ProfilesConfigKey)
	RegisterGlobalOnly(wslockremote.DiskGuardsConfigKey)
	// The exec.locked race_group sibling cap is a machine-wide fan-out policy.
	RegisterGlobalOnly(wsracegroup.ConfigKey)
	RegisterDefaultScope(wslockremote.SyncExcludesConfigKey, ScopeProject)
	RegisterGlobalOnly(HostedPluginPackageKey)
	RegisterDefaultScope(ItemHostedLeadIdleTimeoutSeconds, ScopeGlobal)
	// workflow.prefer_subagent is a cross-project delegation habit, so a write
	// naming no scope lands in global; it still resolves through every scope
	// so a lead session, project, or repo can choose its own posture.
	RegisterDefaultScope(ItemWorkflowPreferSubagent, ScopeGlobal)
	// workflow.whiteboard_enabled is a cross-project viewing habit, so a write
	// naming no scope lands in global; it still resolves through every scope.
	// Its harness bucket keys carry the same default, or a scope-less bucket
	// write would land in the unregistered-key default (project).
	RegisterDefaultScope(ItemWorkflowWhiteboardEnabled, ScopeGlobal)
	for _, bucket := range []string{"claude", "codex", "pi", "pi-rpc", "agy", "werk", "all"} {
		RegisterDefaultScope(ItemWorkflowWhiteboardEnabled+"."+bucket, ScopeGlobal)
	}
	// workflow.tracker_enabled is the same cross-project habit, so it takes
	// the same global default on the bare key and every bucket key.
	RegisterDefaultScope(ItemWorkflowTrackerEnabled, ScopeGlobal)
	for _, bucket := range []string{"claude", "codex", "pi", "pi-rpc", "agy", "werk", "all"} {
		RegisterDefaultScope(ItemWorkflowTrackerEnabled+"."+bucket, ScopeGlobal)
	}
	RegisterDefaultScope(ItemCodexAppServerMultiplexer, ScopeGlobal)
	// Code mode defaults to global on the bare key and every harness bucket.
	RegisterDefaultScope(ItemMCPCodeMode, ScopeGlobal)
	for _, bucket := range []string{"claude", "codex", "pi", "pi-rpc", "agy", "werk", "all"} {
		RegisterDefaultScope(ItemMCPCodeMode+"."+bucket, ScopeGlobal)
	}
	// exec.native_tool_removal is a machine-wide rollout switch, global on
	// the bare key and every bucket key.
	RegisterDefaultScope(ItemExecNativeToolRemoval, ScopeGlobal)
	RegisterDefaultScope(ItemFSNativeToolRemoval, ScopeGlobal)
	for _, bucket := range []string{"claude", "codex", "pi", "pi-rpc", "agy", "werk", "all"} {
		RegisterDefaultScope(ItemExecNativeToolRemoval+"."+bucket, ScopeGlobal)
		RegisterDefaultScope(ItemFSNativeToolRemoval+"."+bucket, ScopeGlobal)
	}
	// agent.quota_continuation is a cross-project hosted-lead preference,
	// global on the bare key and every bucket key.
	RegisterDefaultScope(ItemAgentQuotaContinuation, ScopeGlobal)
	for _, bucket := range []string{"claude", "codex", "pi", "pi-rpc", "agy", "werk", "all"} {
		RegisterDefaultScope(ItemAgentQuotaContinuation+"."+bucket, ScopeGlobal)
	}
	RegisterSetCheck([]string{ItemExecNativeToolRemoval + ".werk"}, func(overrides map[string]string) error {
		switch strings.ToLower(strings.TrimSpace(overrides[ItemExecNativeToolRemoval+".werk"])) {
		case "off", "false", "0", "no":
			return errors.New("exec.native_tool_removal.werk cannot be set to off: werk has no native shell tools and always runs commands through ws exec tools")
		}
		return nil
	})
	// workflow.profile is the same cross-project habit, so it takes the same
	// global default on the bare key and every bucket key.
	RegisterDefaultScope(ItemWorkflowProfile, ScopeGlobal)
	for _, bucket := range []string{"claude", "codex", "pi", "pi-rpc", "agy", "werk", "all"} {
		RegisterDefaultScope(ItemWorkflowProfile+"."+bucket, ScopeGlobal)
	}
	RegisterGlobalOnly(ItemWorkflowSkepticalPosture)
	RegisterGlobalOnly(ItemBootstrapAlarm)
	RegisterGlobalOnly(ItemAgentGitSearchRoots)
	RegisterGlobalOnly(ItemAgentTierAliases)
	RegisterGlobalOnly(ItemWerkEndpoints)
	RegisterGlobalOnly(ItemAgentChildWaitingDays)
	RegisterGlobalOnly(ItemAgentTiny)
	RegisterGlobalOnly(ItemAgentUserMessagePreRouter)
	RegisterGlobalOnly(ItemAgentDisabledHarnesses)
	RegisterGlobalOnly(ItemAgentKeepAwakeDuringTurns)
	// The tier routing manual knobs are a cross-project habit like
	// workflow.lang, so a write naming no scope lands in global; they still
	// resolve through session > project > repo > global > builtin so a
	// project can carry its own routing guidance.
	RegisterDefaultScope(ItemAgentRejectBareSpawnTier, ScopeGlobal)
	RegisterDefaultScope(ItemAgentTierRoutingExpose, ScopeGlobal)
	RegisterDefaultScope(ItemAgentTierRoutingGuidance, ScopeGlobal)
	RegisterDefaultScope(ItemAgentTierRoutingDynamic, ScopeGlobal)
	RegisterDefaultScope(ItemAgentTierRoutingDynamicClassifier, ScopeGlobal)
	// agent.werk_web_search* keys default to global scope (cross-project user
	// preference for the builtin harness's search behavior) while resolving
	// through session > project > repo > global > builtin so a project or
	// session can tighten or turn off search spend.
	RegisterDefaultScope(ItemWerkWebResearch, ScopeGlobal)
	RegisterDefaultScope(ItemWerkWebResearchMaxUses, ScopeGlobal)
	RegisterDefaultScope(ItemWerkWebResearchSyncWindowSeconds, ScopeGlobal)
	RegisterDefaultScope(ItemWerkWebSearch, ScopeGlobal)
	RegisterDefaultScope(ItemWerkWebSearchMaxUses, ScopeGlobal)
	RegisterDefaultScope(ItemWerkWebSearchMaxResults, ScopeGlobal)
	RegisterDefaultScope(ItemWerkWebSearchEngine, ScopeGlobal)
	RegisterDefaultScope(ItemWerkWebSearchSIWC, ScopeGlobal)
	// The worker supervisor guardrails are a cross-project habit, global by
	// default; its toggle (agent.worker_supervisor and its harness buckets)
	// stays unregistered so a scope-less opt-in lands in the project.
	RegisterDefaultScope(ItemAgentWorkerSupervisorCooldownMinutes, ScopeGlobal)
	RegisterDefaultScope(ItemAgentWorkerSupervisorAlertCap, ScopeGlobal)
	// sage_review* keys default to project scope: they are project-level opt-ins
	// that should persist across sessions for the same project.
	RegisterDefaultScope(ItemSageReview, ScopeProject)
	RegisterDefaultScope(ItemSageReviewDesign, ScopeProject)
	// ticket_review_auto_ack is review posture like sage_review*: a
	// project-level choice that persists across sessions.
	RegisterDefaultScope(ItemTicketReviewAutoAck, ScopeProject)
	// review_phase defaults to project scope like the sage_review* keys: a
	// project-level choice that persists across sessions. A lead's session-scope
	// value reaches the workers it spawns through the session parent walk.
	RegisterDefaultScope(ItemReviewPhase, ScopeProject)
	RegisterDefaultScope(ItemSageReviewDesignTier, ScopeProject)
	RegisterDefaultScope(ItemSageReviewCompletenessTier, ScopeProject)
	// workflow.lang defaults to global scope: language is a cross-project user preference.
	RegisterDefaultScope(ItemWorkflowLang, ScopeGlobal)
	// workflow.mode is a cross-project workflow preference held on the bare
	// (non-bucketed) key: a scope-less write lands in global, while every
	// scope still resolves.
	RegisterDefaultScope(ItemWorkflowMode, ScopeGlobal)
	RegisterDefaultScope(ItemWorkflowPreferDiagram, ScopeGlobal)
	RegisterDefaultScope(ItemWorkflowWhiteboardLogEmoji, ScopeGlobal)
	// worktree_pool defaults to project scope: the pool location is a per-project
	// choice (declared explicitly even though ScopeProject is the fallback, to
	// keep every item's scope declaration visible in one place).
	RegisterDefaultScope(ItemWorktreePool, ScopeProject)
	RegisterDefaultScope(ItemWorktreeNudgeStaleDays, ScopeProject)
	RegisterDefaultScope(ItemWorktreeNudgePreservedGB, ScopeProject)
	RegisterDefaultScope(ItemReviewWatermarkMode, ScopeProject)
	RegisterDefaultScope(ItemReviewWatermarkMerges, ScopeProject)
	RegisterDefaultScope(ItemReviewWatermarkLines, ScopeProject)
	RegisterDefaultScope(ItemGitCommitProvenance, ScopeProject)
	RegisterDefaultScope(ItemGitMergeSizeSoftBytes, ScopeProject)
	RegisterDefaultScope(ItemGitMergeSizeHardBytes, ScopeProject)
	RegisterDefaultScope(ItemGitMergeSizeSoftLines, ScopeProject)
	RegisterDefaultScope(ItemGitMergeSizeHardLines, ScopeProject)
	RegisterDefaultScope(ItemGitMergeSizeExtensions, ScopeProject)
	// ticket-assignee-aware is a committed team decision with no config.tune
	// writer; declaring it makes config.list's scoped view always list it with
	// its repo-scope flag, so a team sees the key before it commits one.
	RegisterDefaultScope(ItemTicketAssigneeAware, ScopeProject)
	RegisterAllowedScopes(ItemFSReadConfinement, ScopeProject, ScopeGlobal, ScopeRepo, ScopeProject, ScopeSession)
	RegisterAllowedScopes(ItemFSPipeEnabled, ScopeProject, ScopeGlobal, ScopeProject, ScopeSession)
	RegisterAllowedScopes(ItemPrepareMode, ScopeProject, ScopeGlobal, ScopeProject, ScopeSession)
	RegisterAllowedScopes(ItemPrepareTimeoutSec, ScopeGlobal, ScopeGlobal, ScopeProject)
}

// ResolvedValue carries a config item value together with the scope it was
// resolved from, enabling get/show to report which layer provided the value.
type ResolvedValue struct {
	Value string
	Scope Scope
}

// scopeRegistry maps item keys to their declared default write scope. Items
// absent from the registry default to ScopeProject (see DefaultScope).
var scopeRegistry = map[string]Scope{}
var globalOnlyRegistry = map[string]struct{}{}

// allowedScopesRegistry holds the keys restricted to a subset of the storage
// scopes, in precedence order. Absent keys accept every scope (or global
// alone, see GlobalOnly).
var allowedScopesRegistry = map[string][]Scope{}

// storageScopes lists every writable scope from highest to lowest precedence.
var storageScopes = []Scope{ScopeSession, ScopeProject, ScopeRepo, ScopeGlobal}

// RegisterDefaultScope declares the default write scope for an item key. Call
// this at package init time for items that should write to a non-project scope
// by default. Items not registered default to ScopeProject.
func RegisterDefaultScope(key string, scope Scope) {
	scopeRegistry[key] = scope
}

// RegisterGlobalOnly declares a config item that always resolves and writes
// through global/builtin scopes, skipping session and project overlays.
func RegisterGlobalOnly(key string) {
	RegisterDefaultScope(key, ScopeGlobal)
	globalOnlyRegistry[key] = struct{}{}
}

// RegisterAllowedScopes restricts an item to the given scopes and declares its
// default write scope, which must be one of them. The resolver refuses writes
// at any other scope and ignores a value found there. Call it at package init
// time; use RegisterGlobalOnly for a key that is global alone.
func RegisterAllowedScopes(key string, defaultScope Scope, scopes ...Scope) {
	if !slices.Contains(scopes, defaultScope) {
		panic(fmt.Sprintf("wsconfig: default scope %q of %q is not an allowed scope", defaultScope, key))
	}
	RegisterDefaultScope(key, defaultScope)
	allowed := make([]Scope, 0, len(scopes))
	for _, scope := range storageScopes {
		if slices.Contains(scopes, scope) {
			allowed = append(allowed, scope)
		}
	}
	allowedScopesRegistry[key] = allowed
}

// AllowedScopes returns the storage scopes an item accepts, from highest to
// lowest precedence. The caller owns the returned slice.
func AllowedScopes(key string) []Scope {
	if GlobalOnly(key) {
		return []Scope{ScopeGlobal}
	}
	if scopes, ok := allowedScopesRegistry[key]; ok {
		return slices.Clone(scopes)
	}
	return slices.Clone(storageScopes)
}

// ScopeAllowed reports whether an item accepts a value at the storage scope.
// The builtin floor is not a storage scope, so it is never "allowed".
func ScopeAllowed(key string, scope Scope) bool {
	if GlobalOnly(key) {
		return scope == ScopeGlobal
	}
	if scopes, ok := allowedScopesRegistry[key]; ok {
		return slices.Contains(scopes, scope)
	}
	return slices.Contains(storageScopes, scope)
}

// checkRestrictedScope refuses a write or unset at a scope outside a
// registered allowlist. Unrestricted keys keep the resolver's own
// global-only and unsupported-scope errors.
func checkRestrictedScope(key string, scope Scope) error {
	if _, restricted := allowedScopesRegistry[key]; !restricted || ScopeAllowed(key, scope) {
		return nil
	}
	allowed := AllowedScopes(key)
	names := make([]string, len(allowed))
	for i, s := range allowed {
		names[i] = string(s)
	}
	return fmt.Errorf("resolver: item %q does not support %s scope; allowed scopes: %s", key, scope, strings.Join(names, ", "))
}

// GlobalOnly reports whether an item is constrained to global/builtin scopes.
func GlobalOnly(key string) bool {
	if strings.HasPrefix(key, HarnessInstructionsPrefix) {
		return true
	}
	_, ok := globalOnlyRegistry[key]
	return ok
}

// RepoScoped reports whether the committed repo scope can supply an item key:
// a resolver-backed key whose allowed scopes include repo (see
// AllowedScopes), so never a global-only key. A key outside the resolver
// (agents.tier, whose repo file contributes only its overrides map) never
// reads the flat repo overlay, and a global-only key's resolution skips the
// session/project/repo overlays (see Resolver.Get). This is the single
// implementation of the repo-flag rule; config.list's scoped view and the MCP
// tuning catalog both call it.
func RepoScoped(key string, resolverBacked bool) bool {
	return resolverBacked && ScopeAllowed(key, ScopeRepo)
}

// DefaultScope returns the declared default write scope for the given item key,
// falling back to ScopeProject when the item has no declaration.
func DefaultScope(key string) Scope {
	if strings.HasPrefix(key, HarnessInstructionsPrefix) {
		return ScopeGlobal
	}
	if ValidPreferenceKey(key) {
		return ScopeGlobal
	}
	if s, ok := scopeRegistry[key]; ok {
		return s
	}
	return ScopeProject
}

// ScopeSchemaEnum returns the allowed scope values as a string slice for use in
// MCP tool inputSchema enum properties. This is the shared schema fragment that
// every scope-aware config tool can consume.
func ScopeSchemaEnum() []string {
	return []string{"session", "project", "repo", "global"}
}

// RegisteredItemKeys returns every item key that declares a default scope or
// global-only status. Callers that must keep their own keys disjoint from the
// registered items (an adapter key manifest's namespace check) read it.
func RegisteredItemKeys() []string {
	keys := make([]string, 0, len(scopeRegistry))
	for key := range scopeRegistry {
		keys = append(keys, key)
	}
	return keys
}
