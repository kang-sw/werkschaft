package wsagent

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
)

// settlementAttempt belongs to one child checkpoint, including its mail
// admission. The loop installs and clears it under mu. Closing done publishes
// err to waiters even if a retry has already started for the same mark.
type settlementAttempt struct {
	mark uint64
	done chan struct{}
	err  error
}

// conv is one open conversation. Its loop goroutine owns the process and
// every conversation write but Send's inbox write; the runner heartbeat
// sweep may refresh only this conversation's registration heartbeat. Other
// goroutines read through state(), act through do(), and tell the loop of an
// inbox change through signalInbox().
type conv struct {
	silent *silentReport // immutable binding, nil for ordinary conversations
	// Process-local credential state, published with proc under mu.
	startCredGen      uint64
	authRefreshQueued bool

	importHandoffCache
	// tokenUsageParentID is immutable after construction; readable under r.mu.
	tokenUsageParentID string

	// turnGen is read by concurrent research admission. turnGenPrepared is
	// guarded by mu and cleared on failed send or turn end.
	turnGen         atomic.Uint64
	turnGenPrepared bool
	// Alarm provenance and activity are loop-owned and never persisted.
	alarmActivityGen     uint64
	alarmCheckPending    bool
	alarmCheckReport     string
	turnAlarmCheckOnly   bool
	turnDaemonInternal   bool
	alarmNudgeSuppressed bool

	// workflowModeTarget is the actor-only explicit-rotation target.
	// The apply path sets it on the conv loop before a start/restart;
	// captureWorkflowMode consumes it on the next non-attach launch and
	// clears it, so it never persists or survives into a reattach.
	workflowModeTarget wsflowmode.ModeID
	// workflowModeStampDeferred holds a rotation start's stamp back
	// from the record until the rotation completes; the staged stamp
	// itself lives in workflowModeStagedStamp. Loop-owned, set and
	// cleared around one start attempt by begin/endWorkflowModeStart.
	workflowModeStampDeferred bool
	workflowModeStagedStamp   *stagedWorkflowModeStamp
	// workflowModeDurableFresh marks that this attempt minted the
	// durable session id it launches with (runner_process preassign),
	// so that preassigned id reads as a first launch, not a resume.
	// Set and consumed on the loop around one start attempt.
	workflowModeDurableFresh bool
	// workflowModeStampEligible is settled by captureWorkflowMode for
	// the in-flight lead start: only a fresh capture, an explicit
	// actor target, or a resume whose prior stamp validated may
	// publish a stamp once that start succeeds. A legacy or untrusted
	// resume leaves the record's stamp state untouched. Loop-owned,
	// consumed inside the start's success update.
	workflowModeStampEligible bool
	// workflowMode is the cached launch-pin projection State and
	// SessionMeta publish (workflow_mode_state.go): refreshed only at
	// cold boundaries on this loop (launch settlement, rejoin,
	// rotation settlement, config-write notification), never resolved
	// while this mu is held or on a streaming hot path.
	workflowMode workflowModeProjection
	// workflowModeRefreshPending coalesces config-write refresh
	// requests into one queued loop run; the pending run resolves
	// fresh when it executes, so a mutation during a blocked launch
	// surfaces after settlement instead of being lost. Cleared at the
	// queued callback's entry (before it resolves) so a mutation
	// arriving during that resolution queues a follow-up run instead
	// of being coalesced away (workflow_mode_state.go).
	workflowModeRefreshPending atomic.Bool
	// workflowModeGenSeen is the runner workflow-mode generation this
	// conversation captured at its last settlement resolution start.
	// Registration compares it against the runner generation after
	// inserting into r.convs to close the pre-insertion window where a
	// RefreshWorkflowModes snapshot could not see this conversation.
	workflowModeGenSeen atomic.Uint64

	// Retain the observed turn holder when exit cleanup clears Record.HolderID.
	lifecycleHolderID string
	r                 *Runner
	id                string // immutable ReplyID set at startConvWith; safe to read without mu
	dir               string
	inbox             string
	live              *liveWriter
	summaryGap        bool
	summaryReason     string
	reqs              chan func()
	// inboxC (one slot) tells the loop the inbox changed (signalInbox).
	inboxC chan struct{}
	// worktreeCloseC holds a missed deletion request until the loop resumes.
	worktreeCloseC chan string
	done           chan struct{}
	// owned is bound on the loop before the corresponding send.
	owned *OwnedTurn
	// Set only when loading an unfinished dispatch without its live owner.
	recoveringBoardSidecar bool
	ephemeralClose         sync.Once

	// These atomics mirror lock-guarded lifecycle and awake state
	// (updated via syncStateLocked under mu) so lock-free readers (OwnsLive,
	// awakeChildrenLocked) never acquire c.mu.
	// deletionReleased is permanent for this incarnation after checkout removal.
	// Rollback paths read it without acquiring conversation or runner locks.
	deletionReleased atomic.Bool
	// deletionCloseConsumed is loop-owned, including exhausted persistence batches.
	deletionCloseConsumed bool
	closedMirror          atomic.Bool // a parked loop ended without closing the binding
	hiddenMirror          atomic.Bool
	closedOrParked        atomic.Bool
	awakeMirror           atomic.Bool
	// leadWoken backs Runner.LeadWoken; leadWake, loop-owned, is the notice
	// of the turn being sent (lead_wake_notice.go).
	leadWoken atomic.Bool
	leadWake  LeadWakeNotice
	// procMirror mirrors c.proc != nil && !c.closed under mu for
	// lock-free tree projections (hasLiveTree) that must not take c.mu
	// under r.mu. Kept by syncStateLocked.
	procMirror atomic.Bool
	// procStarting counts processless process starts admitted at
	// startProcessAttempt entry (incremented before the tree-barrier
	// check, held until the attempt returns, by when a successful start
	// has published proc). hasLiveTree and tree settlement read it so a
	// start that passed the barrier check before a fence installs is
	// visible work, never a procMirror-only blind spot.
	procStarting atomic.Int64
	// treeWakeDeferred records a processless kick/start refused by a
	// transient tree barrier. The barrier release re-signals it only
	// when no wake latch owns the conversation (a latched retirement
	// keeps the work residual, latchTreeWake clears the flag).
	// treeWakeLatched is the reversible tree-stop wake latch: while set
	// and no process runs, automatic kicks (residual inbox, exec
	// notices, child reports) start nothing. A fresh admitted message
	// or post-latch mailbox mail clears it. treeWakeMailSignal is the
	// mailSignal counter at latch time, distinguishing that fresh mail
	// from residual undrained mail.
	treeWakeLatched    atomic.Bool
	treeWakeMailSignal atomic.Uint64
	// treeBarrier mirrors this conversation's count in Runner.treeBarriers
	// for lock-free checks on admission and start paths (which may hold
	// c.mu, never r.mu). While it is positive and no process runs, no
	// processless start is admitted; genuine input admitted meanwhile is
	// kept and marked fresh (below) instead of clearing the latch, and
	// the barrier release that reaches zero wakes it.
	treeBarrier      atomic.Int64
	treeWakeDeferred atomic.Bool
	// treeFreshSeq counts genuine input admissions (Send, PageInput's
	// committed write, a scheduled prompt) while the barrier was held;
	// treeFreshConsumed is the drain's snapshot of it (taken under the
	// same synchronization point as the drain's Send coverage, never
	// re-read after the drain) once such input was actually delivered
	// to a process. The same pair for mailbox mail
	// claimed while barred (treeMailFreshSeq / treeMailConsumedSeq, the
	// seal being a mailSignal value). Automatic work (exec completion
	// notices, system notices, child reports) never advances these.
	treeFreshSeq        atomic.Uint64
	treeFreshConsumed   atomic.Uint64
	treeMailFreshSeq    atomic.Uint64
	treeMailConsumedSeq atomic.Uint64
	// Latch-time snapshots: what fresh work was already owed a wake when
	// this conversation was retired, so the barrier release can tell a
	// delivery that arrived during the cascade from residual held work.
	treeFreshAtLatch     atomic.Uint64
	treeMailFreshAtLatch atomic.Uint64
	treeWakeFreshPending atomic.Bool

	// mu guards what state() reads: rec and the status fields below. Send
	// holds it across its closed check and inbox write; close sets closed
	// under it before it drops the held messages. Even on the loop, read
	// closed and hidden through their mirrors when not holding mu.
	mu  sync.Mutex
	rec Record
	// Accepted selection while a Brain choice switch stages a provisional rec.
	// Guarded by mu; internal launch/admission continues to use rec.
	pendingCompanionChoice *companionChoiceReadback
	// State retains the committed choice while a replacement lead renders
	// its manual and discovers tools from the staged record. Guarded by mu.
	previousBoardMode *bool
	// Process-local unsent inbox identity and drain transitions, guarded by mu.
	queuedInboxIDs map[string]bool
	// treeFreshCronNames / treeFreshCronIDs count cron entries DeliverCron
	// admitted while a tree barrier sealed them fresh (see treeFreshSeq),
	// by inbox name and by schedule ID (a steer rewrite renames the
	// entry but keeps its cron ID). Guarded by mu. A durable drain that
	// claims such an entry drops its marks; an excluded refused cron
	// still marked here is fresh work its seal must stay owed for,
	// while an unmarked (pre-barrier) refused cron is residual work
	// behind the tree-stop latch.
	treeFreshCronNames map[string]bool
	treeFreshCronIDs   map[string]int
	drainingInbox      int
	inboxEpoch         uint64
	// wbOnlyRev is the monotonic in-memory revision of rec.WhiteboardOnly
	// (whiteboard_only.go), seeded at conversation load and bumped on every
	// WhiteboardOnly transition so dashboard tabs ignore stale SSE frames
	// while coalesced multi-tab flips still sync. Guarded by mu.
	wbOnlyRev int64
	// userMessagePreRouterRev is the monotonic in-memory revision of
	// rec.UserMessagePreRouter (user_message_pre_router.go), seeded at
	// conversation load and bumped on every transition. Guarded by mu.
	userMessagePreRouterRev int64
	proc                    Process
	turn                    bool
	lastErr                 string
	closed                  bool
	// abnormalCloseNotified prevents duplicate abnormal-exit close notices;
	// guarded by mu and set only in prepareAbnormalExit's send closure.
	abnormalCloseNotified bool
	// cancelledNoticeMark is the highest voided watermark notified under mu.
	// A cancellation does not consume the independent close notification.
	cancelledNoticeMark uint64
	held                int // inbox messages, maintained at inbox changes/drains under mu
	heldExec            int // exec completion notices in c.inbox, maintained alongside held under mu
	hidden              bool
	// syncSlotOnStart tells loop() to run reconcileAdoptedAccountSlot before
	// entering its select loop (before any kick, inbox, or mail is admitted),
	// closing the unpark pre-publication broadcast window. Loop-owned after
	// startConvWithCursor.
	syncSlotOnStart bool
	// harnessSlotCursor is the highest per-harness (durable rev, memory epoch)
	// cursor this conversation has observed or been explicitly pinned at.
	// Guarded by mu.
	harnessSlotCursor slotCursor
	// parkedOut is set under mu when the conversation left memory for the
	// runner's parked set (runner_park.go); its loop ends right after.
	parkedOut     bool
	parkedGen     uint64 // under mu, the exact parked generation this loop handed off
	noPark        int    // under mu, pins this incarnation across worktree deletion retries
	contextTokens *float64
	// contextWindow and contextCompaction are the context scale of the
	// latest status that knew its window, kept while a later one does not
	// (State.ContextWindow, State.ContextCompaction).
	contextWindow     int64
	contextCompaction *wslive.UsageCompaction
	outputTps         *float64
	observed          *wslive.ModelObservation
	observations      []wslive.ModelObservation
	batches           []wslive.BatchView
	// rejoinKeyPending retries a failed attach's key check on State reads
	// until it succeeds; healthy reads never touch the key store.
	rejoinKeyPending bool
	// approvals are a lead's waiting tool permission prompts, oldest first;
	// activeMode and bgTasks are what its harness last reported.
	approvals []ApprovalRequest
	// Process-local escalation state, guarded by mu, never persisted.
	// procGen is also the process identity of ws-tool-loss recovery, so it
	// advances for leads too.
	procGen               uint64
	foldedApprovals       map[string]ApprovalRequest
	reattachPendingDeny   map[string]ApprovalRequest
	workerApprovalProfile *Profile
	// execAnswers are the daemon-owned exec approvals among approvals
	// (ApproveExec) by request id, each with the channel its waiting call
	// reads; loop-owned.
	execAnswers map[string]chan execAnswer
	// outsideWriteAnswers are loop-owned, one-call file approvals; mode changes never settle them.
	outsideWriteAnswers map[string]chan execAnswer
	// grantAnswers are loop-owned Owner directory grant approvals
	// (approveOwnerGrant). Each waiting call owns its answer across sweeps.
	grantAnswers map[string]chan execAnswer
	// acceptedEvents is the set AdmitCompletion dedupes on, loaded at its
	// first use from Record.AcceptedEvents and the inbox (nil before).
	acceptedEvents map[string]struct{}
	// mcpCalls counts the ws MCP tool calls in flight on the conversation's
	// session token (Runner.MCPCallBegin).
	mcpCalls atomic.Int64
	// execCutover reports whether the current process started under the
	// exec cutover (exec_cutover.go): its native process tools removed in
	// favour of the ws exec tools. Set at each start and rejoin.
	execCutover bool
	// convHistoryAccessEffective is the conv_history_access snapshot bound
	// when the current process attached its MCP token. Set at each start
	// and rejoin under mu.
	convHistoryAccessEffective bool
	computerUseAccessEffective bool
	// computerUseRemoteAccessEffective is the process-start remote bit snapshot.
	computerUseRemoteAccessEffective bool
	extChatAccessEffective           []string // guarded by mu; immutable process-start snapshot
	// unrequestedCmdWarn records a user-visible advisory when a native command
	// ran without a permission request under the exec cutover; cleared when a
	// new process starts.
	unrequestedCmdWarn string
	// launchBinary fingerprints the binary the current process launched
	// from (harnessBinaryOf), "" for one this daemon did not launch or a
	// backend without a cutover mechanism. Set with execCutover.
	launchBinary string
	// cutoverNudge is the current turn's first refused or unrequested
	// native command under the cutover, whose instruction prompt the
	// turn's end sends (sendCutoverInstruction); loop-owned.
	cutoverNudge string
	// cutoverInstructing reports that a turn's instruction prompt is on
	// its way to the inbox, or in it and not yet taken by a turn: a
	// worker's done auto-mail is suppressed while holding (refreshHolding);
	// loop-owned.
	cutoverInstructing bool
	// cutoverQueued: the instruction was admitted to the inbox while
	// cutoverInstructing holds, so its absence from the held entries means
	// it left (cutoverInstructionGone); loop-owned.
	cutoverQueued bool
	// cutoverInstructed counts the instruction prompts the current process
	// was sent (cutoverInstructionCap); loop-owned, reset at each start
	// and rejoin.
	cutoverInstructed int
	activeMode        string
	// reportedModel is the current model an ACP harness last reported
	// (Event.ReportedModel), published as wslive.Host.ReportedModel for the
	// dashboard's display fallback. Display only: usage and pricing never
	// read it, and it never becomes an observed model.
	reportedModel string
	// dashboardControlEffective is the running lead process's attach-time
	// snapshot of Record.DashboardControlAccess; under mu.
	dashboardControlEffective bool
	bgTasks                   int
	background                *int
	monitors                  *int
	// actionNeeded is State.ActionNeeded.
	actionNeeded string
	// Worker permission projection is transient. Explicit selection lives in
	// permission.json; a legacy-derived value is recomputed at each launch.
	scratchWrites          bool // loop-owned, in-memory effective launch surface
	workerForwards         bool
	workerAllowedTools     []string
	workerPermissionLevel  PermissionLevel
	workerPermissionSource string
	// failure and mcpBroken are State.Failure and State.MCPBroken.
	failure   *wslive.Notice
	mcpBroken []string
	// usageLimitSettled: the last turn to settle had a usage-limit alert
	// (turnSettled), for completeTurn's exhaustion check (quota_hop.go);
	// parkedReports counts the Record.Reports a hosted lead keeps for its
	// scheduled continuation (reportsParked). All loop-owned and in-memory.
	usageLimitSettled bool
	parkedReports     int
	// caps is the catalog profile resolved for the process's harness
	// version and demoted by its init shape (harnessReported); nil for a
	// backend without a profile or before the first report. commands is
	// the harness's last command list before allowedCommands took the
	// commands of unsupported items out of it.
	caps            *Capabilities
	commands        []wslive.SlashCommand
	offeredCommands []wslive.SlashCommand // under mu; roster command inheritance never reads the live writer
	// heldKinds memoizes refreshHeld's reads under mu: held entry name ->
	// message and exec-notice classification.
	heldKinds map[string]heldKind

	// Compaction state is loop-owned, never persisted per observation.
	compactPending                                   *compactRequest
	compacting, compactResume, compactCommand        bool
	compactC                                         <-chan time.Time
	compactStop                                      func()
	compactNote                                      string
	compactNoteStatic                                string
	pendingCompactionBytes, deliveredCompactionBytes int64
	pendingNoteDelivered                             func() // loop-owned acknowledgement of the latest render
	// Lead processes can sleep or reload without retiring this open conversation.
	router routerRoster
	// The loop grants an idle board reservation without waiting behind a
	// request that might itself need PageInput's write lock.
	boardAdmission chan func()
	boardRoute     atomic.Pointer[boardRoute]
	// boardReplace guards an idle board sidecar predecessor against new
	// work while its replacement spawns or a route handoff summarizes
	// (board_sidecar_replacement.go).
	// Unlike boardRoute it never blocks act, so retirement and close stay
	// usable while the guard is held.
	boardReplace   atomic.Pointer[boardReplacement]
	routerRecovery bool        // startup only, before the first ordinary kick
	routerRetry    atomic.Bool // retry failed publication only after settlement
	// passive is the pending hand-off of dashboard-run exec results
	// (passive_input.go); passiveTook is what the send being built took,
	// set by turnInput in the loop and acknowledged when that send succeeds.
	passive     passiveInput
	passiveTook []passiveTake
	// staged follows the staged board actions of claimed input
	// (staged_delivery.go); loop-owned.
	staged stagedDelivery
	// restartDenialTook marks that the input being built carries the restart
	// notice (request_approval_recovery.go); loop-owned, settled with
	// passiveTook.
	restartDenialTook bool
	// companionLive is a companion-work Brain's live-context delivery state
	// (companion_live.go); loop-owned, in memory only.
	companionLive companionLiveState
	// wbRev is the lead's board revision when the running turn started, valid
	// when wbRevOK (whiteboard_only.go). Loop-owned.
	wbRev   uint64
	wbRevOK bool
	// The loop publishes delivered IDs and their warning together under mu.
	wbHolderMatched bool // attached holder descriptor matches this recovering lead
	wbInputs        []*BoardSidecarDelivery
	wbWarning       *BoardSidecarWarning

	// compactOrigin is the origin (wslive.CompactOriginAuto or Manual) of the
	// compaction ws itself requested, from its dispatch until its end or
	// failure; empty while none runs or the harness compacts on its own. It is
	// loop-owned.
	compactOrigin string
	// compactRotated is true while rotateExternalSession dispatches CompactEnd
	// for a freshly started process that already received composed instructions.
	compactRotated bool
	// Installed guidance belongs to this process only. Attach after a daemon
	// restart is unknown; successful launch replaces it, including with false.
	installedWhiteboardGuidance bool
	// installedCatalogHash is written by the loop under mu; readers use mu
	// outside the loop. Restore rendering may read it on the loop directly.
	installedCatalogHash string
	// Four bounded hashes of the manual actually installed by this process.
	// A rejoined process starts unconfirmed after daemon restart.
	installedLeadSections map[string][32]byte
	// cmpActive, cmpCount and cmpLast mirror the compaction state State shows
	// (Compacting, Compactions, CompactOrigin) under mu, as the loop-owned
	// fields above are not readable there.
	cmpActive     bool
	cmpWillResume bool   // under mu for parent scans, including requests queued mid-turn
	cmpGeneration uint64 // advances even when a queued compaction fails before completion
	cmpCount      int
	cmpWarn       int
	cmpLast       string

	// A nudge has no parent result. Its continuation opens a normal task.
	compactNudge                               compactionNudge
	compactInternalTurn, compactResumeInternal bool

	compactAdvisory, compactHard wsconfig.Threshold
	// Lead mode is also read by MCP discovery, outside the conversation loop.
	compactModeMu  sync.Mutex
	compactModeGen uint64
	// compactWorkerMode caches compaction.worker_mode under its own generation.
	compactWorkerMode                    string
	compactWorkerModeGen                 uint64
	compactLeadMode                      string
	compactTokens, compactWindow         float64
	compactPrevTokens, compactPrevWindow int64
	compactGen                           uint64
	idleNudge                            idleCompactionNudgeState

	compactLoaded                                                                                                  bool
	compactUsageFresh, compactAdvised, compactM1Issued, compactM2Issued, compactHardIssued, compactAdvisoryEnabled bool
	compactAwaitTurn                                                                                               bool
	compactHardSteered, compactHardHandled, compactHardAtStart                                                     bool
	compactHardSteerID                                                                                             string
	// Bounded zero-tool hard-steer resends; loop-owned RAM only.
	compactHardSteerAt         time.Time
	compactZeroToolStepPending bool
	compactZeroToolSteers      int
	// Pre-hard worker milestone steer state (loop-owned, in-memory only):
	// compactWorkerBand tracks the 1-based index of the highest granular
	// milestone band already steered in this rotation segment; reset on
	// compaction/rotation and disarmed when usage drops or thresholds rise.
	compactWorkerBand      int
	compactWorkerSteerID   string
	compactWorkerSteerBand int
	// compactMilestoneDeferred marks a pre-hard milestone a tool boundary
	// skipped because holdsNotices held it; the MCP call's end re-evaluates
	// it (steerDeferredMilestone). Cleared at turn start/end, on compaction
	// or process reload, and once usage crosses hard.
	compactMilestoneDeferred bool
	// Stage 2 hard-cap overflow: post-steer model-step boundaries seen since
	// the first hard steer, whether a fresh post-steer usage update arrived
	// before the next tool boundary, daemon-initiated interrupt vs cap abort
	// (both distinct from interruptAsked), direct-rotation request, per-turn
	// auto-rotation count, and consecutive compactions that left usage >= hard.
	compactHardBoundaries, compactNoShrink     int
	compactHardStepPending                     bool
	compactHardInterrupt, compactHardAbort     bool
	compactHardForce                           bool
	compactTurnRotations                       int
	compactFloorCheck                          compactionFloorCheck
	compactPostRotationCheck                   bool
	compactPostRotationNoShrink                int
	compactNativeFallbackPercent               int
	compactContinueAtIdle, compactIdleInternal bool
	// Replay can identify the command by a start beyond its dispatch
	// frontier or by a confirming command response after the task cut.
	replayOpenedCompaction                  bool
	replayCompactEnded, replayCompactFailed bool

	// compactFailHold latches a compaction attempt that failed or aborted
	// (native /compact CommandError, CompactFailed, or an abort before start):
	// stageHardCompaction restages nothing until the next TurnStart or genuine
	// external input clears it, so the next turn boundary restages (one attempt
	// per boundary) and a failure cannot loop.
	compactFailHold bool
	// compactPreTurnStaged marks the input batch kickInput re-queued behind a
	// pre-turn hard-cap compaction. The next kickInput delivers that batch on
	// whatever session it finds instead of staging again (one-shot per batch).
	compactPreTurnStaged bool
	// compactCapAborted is a worker's cap-abort fence (compaction rotation
	// cap reached); nil when none is active. See compaction_cap_fence.go.
	compactCapAborted *compactCapAbort

	// Account-slot boundary state (loop-owned, in-memory only).
	accountSlotBoundaryPending bool
	slot2aVerifyPending        bool
	slot2aVerifyGen            uint64
	slot2aFallbackRetried      bool
	// One ACP dead-session continuation per logical turn. A pending recovery
	// handoff carries the latch across daemon restart until acceptance.
	acpRecoveryRetried    bool
	acpRecoveryDeferred   bool
	sessionRecoveryFailed bool
	resumeFallbackRetried bool
	sessionConfirmed      bool
	resumeInputs          []string
	// deferRecordPersist suppresses disk record writes under wmu while an
	// in-place harness switch launches the target process before atomic commit.
	deferRecordPersist bool

	// Agy model-wait watchdog state (loop-owned, in-memory only).
	modelWaitTimeout            time.Duration
	modelWaitMaxRetries         int
	modelWaitArmed              bool
	modelWaitRetries            int
	modelWaitPending            int
	modelWaitCancelling         bool
	modelWaitFailErr            string
	modelWaitDiagnostic         string
	modelWaitExhaustedPublished bool
	modelWaitFailureClasses     []string
	modelWaitFailureExcluded    bool
	modelWaitC                  <-chan time.Time
	modelWaitStop               func()
	modelWaitFallbackC          <-chan time.Time
	modelWaitFallbackStop       func()
	modelWaitExecChanged        atomic.Bool
	modelWaitSilence            time.Duration
	modelWaitFailure            string
	modelWaitDrainC             <-chan time.Time
	modelWaitDrainStop          func()
	modelWaitCancelC            <-chan time.Time
	modelWaitCancelStop         func()
	modelWaitBackoffC           <-chan time.Time
	modelWaitBackoffStop        func()
	modelWaitBackoffFailure     string
	// A hosted agy lead's log-confirmed stall cutoff (agy_watchdog.go):
	// modelWaitLogCheck is agy.stall_log_check, modelWaitBoundary the wall
	// time ws last started a fresh model request, modelWaitContent whether
	// model content arrived since, agyLog the process's worker log, and
	// agyLogNoted whether this session logged its one unknown-log notice.
	// agyFrameTrace is the frame capture file when agy.http2_frame_trace
	// is on.
	modelWaitLogCheck bool
	modelWaitBoundary time.Time
	modelWaitContent  bool
	agyLog            *agyStallLog
	agyLogNoted       bool
	agyFrameTrace     string
	// shardEnabled caches the opt-in ACP multiplexer setting read at process
	// start in loadModelWait.
	shardEnabled bool
	// modelWaitBackoffFence is the only model-wait field shared with Send:
	// pending -> cancelled lets a successful inbox write win before it
	// returns; pending -> firing commits the automatic continue instead.
	modelWaitBackoffFence atomic.Uint32

	// Hosted-lead quota continuation scheduler state (quota_continuation.go).
	quotaC                 <-chan time.Time
	quotaStop              func()
	quotaUsageLimitAlerted bool
	quotaUsageLimitHandled bool
	quotaInjecting         bool
	quotaPendingFire       bool
	quotaCancelFence       atomic.Uint32
	quotaInputGen          atomic.Uint64
	quotaArmedInputGen     uint64
	// Test-only hooks for quotaContinuationTimedOut race windows (nil in production).
	onQuotaAfterFence func()
	onQuotaBeforeSend func()
	// Test-only hook to inject record persistence errors (nil in production).
	onPersistRecord func(Record) error

	// loop-owned, except registration timing below.
	events               <-chan Event
	idle                 *time.Timer
	idleAfter            time.Duration
	bgGraceTimer         *time.Timer
	dirtyModel           bool
	dirtyEffort          bool
	dirtyMode            bool
	dirtyPermission      bool
	launchedNativeAuto   bool // guarded by mu; launch or replay proved native auto
	reattachedNativeAuto bool // guarded by mu; keep protection until the held auto process ends
	dirtyGrantLaunch     bool
	// reconcileMode marks replay-reconstructed intent, not a new user setting.
	// Failed reconciliation is advisory; it must not kill an unenforceable lead.
	reconcileMode bool
	// regMu is leaf-only: it guards the timestamp in memory and is never held
	// across a registration lock or file I/O.
	regMu       sync.Mutex
	lastReg     time.Time
	lastWritten wsdashboard.Registration
	haveWritten bool
	rowStampSet bool
	rowStampV   rowStamp

	// A lead's or spawned child's mail watch. mailC (one slot) tells the loop
	// the mailbox may hold mail (signalMail); stopMail and mailStopped are
	// guarded by c.mu so late Watch installs after loop exit stop immediately.
	mailC       chan struct{}
	stopMail    func()
	mailStopped bool
	// A signal stays visible to resident parents across the loop's receive.
	// signalMail can run under r.mu. Only the generation is lock-free. Under
	// mu, mailChecked covers signals proven empty or drained, mailDraining
	// covers a concurrent claim, and mailClaimed covers known mail through
	// steering or publication in the record.
	mailSignal   atomic.Uint64
	mailChecked  uint64
	mailDraining bool
	mailClaimed  bool
	mailObserved bool // under mu, parent counted mail before the loop published it
	// mailDebounce holds child-only mail back (runner_mail_debounce.go).
	mailDebounce mailDebounceState
	// spawnC coalesces daemon-owned descendant changes for this writer.
	spawnC     chan struct{}
	spawnDirty bool
	spawnNext  time.Time
	spawnTimer *time.Timer

	spawnScratch *spawnSeedScratch // owned only by the conversation loop
	// spawning is set from the row write that precedes a spawn until the
	// spawn settled: the row then names no process and is not stopped, so
	// a terminal login is refused meanwhile (Registration.HostMayRun).
	// foreignRow is set once the session's row was found to be a terminal
	// harness's (lockRow, checkRow); the loop then lets the session go
	// (settle).
	spawning bool
	// foreignRow is monotonic for this conversation generation. rowHeld is an
	// in-memory hint that lets the heartbeat sweep skip a row whose ordinary
	// owner already holds its flock, without touching the lock file.
	foreignRow atomic.Bool
	rowHeld    atomic.Int32
	// migrationHold defers mail draining and turn kicks on a newly created
	// migration destination until ExecuteSessionMigration finishes copying
	// stores (agenda, board, attachments) and committing Move retirement.
	migrationHold atomic.Bool
	companionHold atomic.Bool
	companionFold atomic.Pointer[companionHandoffControl]
	// companionPublished is guarded by r.resumeMu; restart republishes runtime identity.
	companionPublished bool
	// rowReads counts lockRowRead passes (the registration lock and file
	// read); ownerProof is the hosted row identity the last one proved
	// (lockSummaryWriter), which a RAM-only publish relies on
	// (lockSummaryWriterRAM).
	rowReads   atomic.Int64
	ownerProof atomic.Pointer[hostedOwnerProof]
	// replaying is set from a rejoin of the holder's process (reattach)
	// until its replay ends: no turn is submitted meanwhile, since the
	// replay is what tells whether one runs.
	replaying bool
	// agyNativeReplay is what the running replay staged of agy native rows
	// (stageAgyNativeReplay, resolveAgyNativeReplay).
	agyNativeReplay agyNativeReplayRows
	// eventSeq is the holder record sequence of the event being handled (0
	// for the daemon's own child or a synthetic event).
	eventSeq uint64
	// rejoinErr is a worker rejoin's start failure: checkReattach ends that
	// recovery after the scan instead of waiting on a replay with no process.
	rejoinErr        string
	replayAsked      bool
	replayTurnError  string
	replayTurnReason string
	// The preceding task may have been cut to run a separate compaction
	// turn. Keep its reply until the next boundary identifies that turn.
	replayAbort *replayedAbort
	// replayGap is set when records left the holder's ring during the
	// replay, and replayBoundary when the replay showed a turn begin or
	// end after the last such loss. wrapHold is set from a rejoin that lost
	// records with no turn boundary after them (replayDone) until the
	// harness's next turn end: the turn is taken as running, since its
	// start may be among the lost records, and nothing is submitted. A
	// harness that can tell is asked whether a turn runs (probeWrapHold);
	// wrapTurnSeen marks a turn start seen since the ask.
	replayGap      bool
	replayBoundary bool
	// replayTurnGap narrows replayGap to losses that may include records of
	// the open worker turn. replayStartKept and replayStartLost record what
	// the first turn boundary after the last loss shows of that turn's start.
	replayTurnGap   bool
	replayStartKept bool
	replayStartLost bool
	// codexTurn is the last applied Codex turn start whose end has not been
	// applied, with the holder it came from; StartSeq is unused. The mapper
	// may already be on a later turn.
	codexTurn codexWorkerTurn
	// codexReplayTurn is the start a replay showed for the open worker turn,
	// kept until ReplayDone tells whether records before it were lost.
	codexReplayTurn *codexWorkerTurn
	// codexTurnLoss is the holder and boundary of a worker turn that may have
	// lost records: a later start cannot be told apart from that turn's own.
	codexTurnLoss codexWorkerTurn
	// codexRead is the recovery of the open worker turn from Codex's saved
	// history, while wrapHold waits for it.
	codexRead     codexReadState
	wrapHold      bool
	wrapTurnSeen  bool
	wrapGraceC    <-chan time.Time
	wrapGraceStop func()
	// Codex worker steers (codex_worker_steers.go). codexReplaySeen: this
	// replay delivered a record. codexSteerGap: the first one came after
	// records that were never applied. codexSteersHeld: an answer or message
	// was held while steers were pending.
	codexReplaySeen bool
	codexSteerGap   bool
	codexSteersHeld bool
	codexSteerFence codexSteerFence
	// superseded is the superseded-Core turn-boundary recycle
	// (superseded_core.go).
	superseded supersededRecycle
	// A TurnEnd is not a whole holder record until its LineEnd arrives.
	holderIdleLine uint64
	// seq is the last holder record sequence applied whole; seqDirty that
	// the record does not hold it yet. live.ringDirty makes a ring line's
	// end persist it at once.
	seq      uint64
	seqDirty bool
	// lineOpen is the holder record sequence of a line some of whose events
	// are applied and whose LineEnd is not; 0 between lines.
	lineOpen uint64
	// Tests can extend the drain on this loop without affecting parallel runners.
	finishLineTimeout time.Duration
	// harnessState is the state the harness last reported; actionTimer runs
	// while it waits on the user with no prompt to show (checkAction).
	harnessState string
	actionTimer  *time.Timer
	// leverC is the lever hold's cap timer and leverStop its stop: armed
	// at the end of a turn that carried a successful compaction lever call
	// (Event.CompactRequested), it holds kick until that compaction starts
	// (its CompactStart), leverHoldCap passes, the next turn ends, or the
	// process exits. interruptAsked is set when the runner interrupted the
	// running turn, until its end: an interrupted lever turn does not arm.
	leverC            <-chan time.Time
	leverStop         func()
	interruptAsked    bool
	compactCut        compactTurnCut
	compactCutResume  bool
	compactCutRetried bool
	// Do not retire a holder until its cut checkpoint has reached disk.
	unansweredSavePending bool
	// The process's MCP recovery (runner_recovery.go). mcpSeen are the
	// servers it reported connected; mcpBroken (above) are those that broke
	// and did not come back in-stream, and a restart is due at the next
	// idle point (mcpRestartDue). mcpRestarted outlives the process: the
	// servers an automatic
	// restart was for that have not connected since. mcpChecking runs
	// while a check is off the loop. mcpAgain remembers an untargeted
	// check even if live successes clear all queued server names.
	mcpSeen               map[string]bool
	mcpReconnectAttempted map[string]bool
	// Tool-table failure bounds survive transport reconnects and process replacement.
	mcpToolBroken    map[string]bool
	mcpToolRestarted map[string]bool
	// mcpInitToolsMissing are servers this process's live init reported
	// connected without their tools; a connected status cannot clear them.
	mcpInitToolsMissing map[string]bool
	// mcpLiveOK tracks successful calls observed by the loop since the
	// current check started. They supersede that check's failures only.
	mcpLiveOK map[string]bool
	// rejoinMCPCheck asks replayDone for one forced ws tool-table check: the
	// rejoined process missed its MCP startup wait before restoration.
	rejoinMCPCheck  bool
	mcpAgainRefresh []string
	mcpRestarted    map[string]bool
	// mcpStale is a rejoined process whose ws-mcp route (Record.MCPURL)
	// this daemon does not serve; it restarts at the first idle point.
	mcpStale bool
	// Backend-filtered hello environment captured at attach, before token restore.
	workerMCPEnv      []string
	leadRejoin        *leadRejoinAdmission // loop-owned attach classification and hello
	leadRejoinBlocked bool                 // under mu; pending or rejected ownership denies live exec
	// workerRejoined marks that checkReattach already ran the once-per-attached-process
	// worker rejoin setup (restoreToken, restoreWorkerMCP, events wiring, allowHolderReplay)
	// so a Holders.Status retry only re-issues Status without voiding the restored MCP token.
	workerRejoined bool
	workerRetiring bool // validated downgrade retirement retries before replay
	// crossHarnessRejoin is a held worker admitWorkerRecord refuses (a
	// cross-harness worker) that reattach attached for the ownership match only. checkReattach ends a matching
	// holder (retireCrossHarnessWorker) and never stops a mismatched one.
	crossHarnessRejoin bool
	// crossHarnessRetiring is a matched cross-harness holder whose stop failed; each
	// heartbeat's checkReattach retries it until it ends.
	crossHarnessRetiring bool
	// rejoinIncompleteLogged limits checkReattach's incomplete-census wait
	// message to one line per conversation instead of one per heartbeat;
	// rejoinIncompleteSince tracks when the incomplete-census wait began;
	// rejoinIncompleteTimeoutLogged limits the live-process deadline notice.
	rejoinIncompleteLogged        bool
	rejoinIncompleteTimeoutLogged bool
	rejoinIncompleteSince         time.Time
	mcpChecking                   bool
	mcpAgain                      bool
	mcpAgainNames                 []string
	// wsToolLoss is the memory side of Record.WSToolLoss (ws_tool_loss.go).
	wsToolLoss wsToolLossState
	// retry is the API request retry under way; alerted that the running
	// turn brought a typed failure, so its end clears none.
	retry   *wslive.Retry
	alerted bool
	// sendRetried is set when a turn's failed send armed its one automatic
	// retry (kick) and cleared by the next send that succeeds; a send that
	// fails again meanwhile waits for the next inbox or mail signal.
	sendRetried bool
	// durableRetried is the turn already given an automatic recovery attempt
	// after a submission, process or settlement failure in this daemon.
	durableRetried      string
	inboxClaimsAcked    bool
	checkedOrphanClaims bool
	// The loop retries these moves only after the associated record flush.
	pendingSteerClaims []string
	recheckSteerClaims bool
	pendingSteerLive   []wslive.Event
	// Pi output-degeneration circuit breaker state. Loop-owned; the retry
	// budget survives process/mapper replacement within the logical turn.
	degeneration               *convDegeneration
	degenerationMailDiagnostic string
	degenerationFenced         bool
	// piEffort is the pi-rpc effort-fallback retry state. Loop-owned; the
	// budget survives only within one logical turn and resets at its end.
	piEffort *convPiEffort
	// steerLive holds deferred ring events for confirmed steers (keyed by
	// steeredReport.Seq) until the harness confirms acceptance, avoiding
	// premature or duplicate chat bubbles when a steer is rejected and requeued.
	// Loop-owned, in memory only.
	steerLive map[int][]wslive.Event
	// systemPrompt is agent.spawn's system prompt (Record.SystemPrompt),
	// read once from the session directory; loop-owned.
	systemPrompt string
	// ambient is the cached per-turn hosted-lead suffix. It is resolved
	// at conversation creation/restoration and refreshed by config.tune or
	// RefreshAmbient, never by the send path.
	ambient string
	// compactionAmbient tracks epoch directives only in RAM, owned by the loop.
	compactionAmbient compactionAmbientState
	// parallelWorktree mirrors per-worktree parallel worktree mode from
	// resolveAmbient for steerWithDirective without touching disk on turns.
	parallelWorktree bool
	// delegationPosture is the effective workflow.prefer_subagent as of the
	// last ambient refresh or lead launch, "" for a session without a workflow
	// manual. delegationPostureStamp is the posture of the running harness's
	// instructions; "" when unknown (a rejoined process, or a resume that may
	// have kept earlier instructions), until an accepted turn states one.
	// delegationPostureTold is the posture the last accepted posture line
	// stated since the launch or rejoin, "" for none. Loop-owned, in memory
	// only (delegationPostureAmbient).
	delegationPosture, delegationPostureStamp, delegationPostureTold string
	// ambientLang is the workflow.lang value ambient was rendered from,
	// published with it for readers off the loop; nil before the first
	// resolution.
	ambientLang atomic.Pointer[string]
	// expiring is set while a child-agent-waiting expiry is dispatched
	// (expireIfDue) and not yet decided; loop-owned.
	expiring bool
	// wakeRefused is set while the last process start was refused by
	// permission admission (childAdmission): the input stays, and the
	// child counts as asleep. Under mu.
	wakeRefused bool
	// failedStart is the input stamp taken when the last start failed and
	// settled TurnFailed (markFailedStart: kickInput's generic startProcess
	// failure branch, prepareDrainedInput's re-ensured start, or the failure
	// callback of a start a slot rotation held, holdPendingProcessStart), or
	// nil. While the conversation's input still matches it, the startup
	// scan's processless kick skips the conversation (scanSkipsFailedStart):
	// the held input waits for new input instead of a second start of the
	// attempt that already failed and was reported.
	// An installed process (worker or lead) clears it. In-memory only.
	// Under mu.
	failedStart *inputStamp
	// releasedCheckout is the checkout whose completed release ended this
	// spawned conversation's binding, once the runner knows it (from the
	// runner's in-memory releases, a release's notice, or a refused start);
	// it then takes no input there, even while its process lives. It is
	// never cleared. Under mu.
	releasedCheckout string
	// inputMu fences input against a release notice: the loop holds it
	// from its last release check until a turn or steer has been handed to
	// the backend (admitInput), and the notice holds it while it marks the
	// conversation released (noteReleased). The conversation's own lock;
	// only c.mu is ever taken under it.
	inputMu sync.Mutex
	// canonRoot and canonCwd are the record's Root and effective working
	// directory (Record.workDir) with symlinks resolved
	// (canonicalWorktreePath), once, in startConv; both are fixed for a
	// conversation's life. Immutable after startConv.
	canonRoot, canonCwd string
	// canonRootResolved and canonCwdResolved report that EvalSymlinks
	// resolved canonRoot and canonCwd. They only feed maybePark, which
	// retains a parked binding path only when resolved; resident occupancy
	// uses canonRoot and canonCwd either way. Immutable after startConv.
	canonRootResolved, canonCwdResolved bool
	// checkouts are the checkouts this spawned conversation is bound to
	// (resolveCheckouts), resolved once when it is loaded or spawned; nil for
	// a conversation no release can end. Immutable after startConv.
	checkouts []string
	// starting is set from the moment a process start passed the release
	// check until that start finished or failed: occupancy counts the
	// conversation live meanwhile, so no acquisition reuses its checkout
	// under a backend that is still starting. Under mu, which the release
	// check and the occupancy read share.
	starting bool
	// heldSenders are the senders of mail claimed into the record and not yet
	// delivered or told of a refused start, in claim order: a refusal found
	// after the claim (a start deferred past the holder scan, a later kick)
	// still reaches each of them, once. Memory only. Loop-owned.
	heldSenders []string
	// deliverySenders tracks direct Deliver sends that have neither reached a
	// turn nor already been refused. It is keyed by send coverage under mu.
	deliverySenders map[uint64]pendingDelivery
	// spawnPending is true from registration in r.convs until spawned()'s
	// first Send (or close), so awakeLocked counts a newly registered spawn
	// with no gap after pendingSpawns handoff. Under mu.
	spawnPending bool
	// Keep-awake membership (keep_awake.go), loop-owned: awakeMember is what
	// this instance last published, awakeSending is set while a standalone
	// prompt's send is in flight.
	awakeMember  bool
	awakeSending bool
	// loopBusy mirrors loop-owned safe-stop blockers for lock-free reads off the loop.
	loopBusy atomic.Bool
	// replaySignal mirrors the loop-owned replay boundary for release validation.
	// While replaying, it points to an open channel; the loop clears and closes
	// that channel when replay settles. The pointer is never replaced off-loop.
	replaySignal atomic.Pointer[chan struct{}]

	// Turn settles (spawn.go). sends counts Runner.Send's messages and
	// settled retains the covering answer and counts every publication.
	// settleC is closed and replaced at each settle and at close. voided
	// covers cancelled sends and interim checkpoints. All four are under
	// mu. drained is the sends the last drain covered, turnMark the
	// sends the running turn's messages covered, and reply its last reply
	// text; all three loop-owned. quitting is set at the daemon's
	// shutdown, whose cut-off turn the next daemon reports instead.
	// quitting is set at the daemon's shutdown, whose cut-off turn the next
	// daemon reports instead. kickDeferred marks a processless conversation
	// whose start kick was deferred until StartForPublication's serving channel
	// closes.
	sends        uint64
	pageInputs   uint64
	settled      TurnResult
	settleC      chan struct{}
	voided       uint64
	drained      uint64
	turnMark     uint64
	reply        string
	quitting     bool
	kickDeferred atomic.Bool

	// steerDrainMark bounds candidate worker send coverage for this turn.
	// Only a successful plain write or a matching receipt proves consumption.
	// Loop-owned. Pending retries keep their own captured boundary.
	steerDrainMark uint64

	settling *settlementAttempt // under mu, nil between attempts
	reported reportedTurn       // under mu, memory only (reported_turn.go)

	pendingSettlement *settlementRetry // loop-owned, never persisted

	// releasePending marks a foreign-row release (release) whose holder
	// retirement is incomplete: the session is not finalized (no
	// HandedOffAt, not closed) and the loop retries at scan completion
	// and on each heartbeat. Loop-owned, never persisted.
	releasePending bool

	// wmu orders the record writes of update.
	wmu sync.Mutex
	// recordDirty is guarded by wmu. Only Send's coverage/activity stamp waits;
	// consumed input and replay-dedupe mutations still persist immediately.
	recordDirty bool

	// Derived pending-work flags (refreshHolding) and mid-turn steered messages
	// (children.go). holding and holdingShell are under mu and refreshed by the
	// loop. steered are the steers written to the running turn and not yet
	// taken by it, steerSeq the steer commands the process was written and
	// steerAnswers how many it answered.
	holding      bool
	holdingShell bool // protected by mu, refreshed by the loop
	// holdingGenuine mirrors holding/pendingDuringTurn under mu, set only
	// by refreshHolding on the loop: true when that cached holding came
	// from an actual source (a real child/exec/bg wait, steers, cutover,
	// reports, mail) rather than only the pre-bind exec sentinel or the
	// bg grace timer. Parent scans read it under mu instead of the
	// loop-owned sources refreshHolding sampled, and gate it on
	// holding||pendingDuringTurn so a clear elsewhere cannot leave it
	// live; beginTurn's pending bridge therefore keeps the genuineness
	// of the holding it bridges.
	holdingGenuine bool
	// The loop publishes pending work hidden by a running internal turn and
	// bridges a harness start until TurnOpen is published. Under mu.
	pendingDuringTurn bool
	steered           []steeredReport
	steerSeq          int
	steerAnswers      int

	// Summary route/state caches and an in-flight rotation are loop-owned.
	summaryCache       compactionSummaryCache
	summarySnapshot    atomic.Pointer[compactionSummaryCache]
	summaryStatePrimed bool
	summaryPending     *pendingRotation
	summaryTurnEpoch   uint64

	// sup is the worker supervisor's clock-gate and alert bookkeeping
	// (supervisor.go). Under mu; memory only.
	sup supervisorState
}

// do runs fn in the loop and waits for it. A private router child refuses
// ordinary requests just like a conversation whose loop has ended.
func (c *conv) do(fn func()) bool {
	return c.silent == nil && c.doLoop(fn)
}

// doLoop submits an admitted request. The
// wrapper closes ran in a defer, so a fn that exits its goroutine (a test's
// t.Fatal runs runtime.Goexit) still releases the caller instead of leaving it
// parked until the package timeout; the loop goroutine itself is then gone.
// Tests copy values out inside fn and assert on their own goroutine.
func (c *conv) doLoop(fn func()) bool {
	ran := make(chan struct{})
	select {
	case c.reqs <- func() { defer close(ran); defer c.syncLoopBusy(); fn() }:
		<-ran
		return true
	case <-c.done:
		return false
	}
}

func (c *conv) syncLoopBusy() {
	if c.replaying {
		if c.replaySignal.Load() == nil {
			done := make(chan struct{})
			c.replaySignal.Store(&done)
		}
	} else if done := c.replaySignal.Load(); done != nil {
		c.replaySignal.Store(nil)
		close(*done)
	}
	c.loopBusy.Store(c.pendingSettlement != nil || c.replaying || c.bgGraceTimer != nil || c.compacting || c.compactCommand)
}

// waitForReplay waits for the loop-published replay boundary without reading
// replaying off-loop. Initialization publishes the signal before the
// conversation is registered, so an absent signal is the settled state; all
// waits remain cancellable and create no helper goroutine.
func (c *conv) waitForReplay(ctx context.Context) error {
	if c == nil || c.silent != nil {
		return nil
	}
	for {
		done := c.replaySignal.Load()
		if done == nil {
			return nil
		}
		select {
		case <-*done:
			continue
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			if err := ctx.Err(); err != nil {
				return err
			}
			return errDaemonDetached
		}
	}
}

// safeStopSelfLocked reports whether this conversation's own process is safe to
// stop manually right now. Daemon children and hosted exec jobs survive sleep.
// Caller holds c.mu.
func (c *conv) safeStopSelfLocked() bool {
	return c.safeStopSelfHoldingLocked(c.holding)
}

// safeStopSelfHoldingLocked is safeStopSelfLocked with the holding reading
// supplied by the caller: the superseded-Core recycle passes its
// holder-scoped view (supersededHolding) instead of cached c.holding.
// Caller holds c.mu.
func (c *conv) safeStopSelfHoldingLocked(holding bool) bool {
	if c.boardRoute.Load() != nil || c.closed || c.proc == nil || !isHolderBacked(c.proc) {
		return false
	}
	if len(c.approvals) != 0 || c.turn || holding || c.bgTasks > 0 || c.cmpActive {
		return false
	}
	if c.loopBusy.Load() || c.live.hasRunningNativeAgents() {
		return false
	}
	return true
}

// signalInbox tells the loop the inbox changed, without waiting; signals
// sent before the loop takes one fold into it.
func (c *conv) signalInbox() {
	select {
	case c.inboxC <- struct{}{}:
	default:
	}
}

// signalMail tells the loop the session's mailbox may hold mail, without
// waiting.
func (c *conv) signalMail() {
	c.mailSignal.Add(1) // Even a coalesced send invalidates an earlier empty peek.
	select {
	case c.mailC <- struct{}{}:
	default:
	}
}

// releaseMigrationHold clears the destination hold installed while
// ExecuteSessionMigration copies stores and commits Move retirement, then
// wakes mail and inbox delivery for any waiting work.
func (c *conv) releaseMigrationHold() {
	if c == nil {
		return
	}
	if c.migrationHold.Swap(false) {
		c.signalMail()
		c.signalInbox()
	}
}

func (c *conv) loop() {
	defer c.r.wg.Done()
	defer close(c.done)
	if c.silent != nil {
		defer os.RemoveAll(c.silent.dir)
	}
	defer c.finishPersistentOwner()
	defer c.live.closeSlot()
	// Whatever way the loop ends (close, hand-off, shutdown), this
	// instance's membership goes with it.
	defer c.publishAwake(false)
	if c.silent != nil {
		c.routerLoop()
		return
	}
	defer func() {
		c.cancelSummaryRotation()
		c.stopCompactWatchdog()
		c.stopModelWaitTimer()
		c.stopModelWaitBackoff()
		c.stopQuotaTimer()
		c.stopIdleCompactionNudgeTimer()
		if c.spawnTimer != nil {
			c.spawnTimer.Stop()
		}
		c.stopBgGrace()
		c.stopMailWatch()
		c.stopMailDebounce()
		c.resetPiEffortForNewTurn()
	}()
	// Before the first scan, Stop can report an existing holder unknown.
	// Keep its rejoined transport and persisted identity until holdersScanned
	// can establish absence or stop it; otherwise releaseHolder could forget
	// a still-running process and a later unhide could launch a second one.
	if c.hiddenMirror.Load() && c.r.scanDone() {
		c.requestStop("")
		if err := c.retireHolder(); err != nil {
			c.setStatus(func() { c.lastErr = "archive process: " + err.Error() })
		}
	}
	beat := time.NewTicker(c.r.opts.heartbeat)
	defer beat.Stop()
	c.recoverStaged()
	// Settle the predecessor before inbox signals (including nested reports)
	// can start a genuinely new turn.
	c.recoverBoardSidecar()
	if c.r.durableProcess(c.rec.Backend) {
		if c.rec.DurableTurn == nil && c.requeueSteered() {
			c.signalInbox()
		}
	} else if c.rec.HolderID == "" && !c.hasSessionRecoveryResume() {
		if c.rec.Parent != nil {
			if c.canResumeRetiredPiCut() || c.canRecoverFrozenCut() {
				// The summarizer retired the holder intentionally. Its
				// replacement takes over the original open task.
				c.compactCutResume = true
			} else {
				c.interrupted()
			}
		}
		if c.requeueSteered() {
			c.signalInbox()
		}
	}
	if c.rec.CloseAfterReport && !c.rec.TurnOpen && c.rec.LastTurn != nil && (!c.r.durableProcess(c.rec.Backend) || c.rec.DurableTurn == nil) {
		c.closeAfterReportLater()
	}
	if c.settle() {
		return
	}
	if c.syncSlotOnStart {
		c.syncSlotOnStart = false
		c.reconcileAdoptedAccountSlot()
	}
	// A rejoined child whose record shows its turn open runs it under a
	// trusted holder: publish that before the replay settles it.
	c.publishAwake(c.wantAwake() && !c.releasePending)
	c.leadWakeRejoined()
	c.restoreQuotaContinuation()
	if c.refreshHolding() {
		c.watched()
	}
	// With no process to rejoin, no event would lead back to a held turn.
	c.resolveWSToolLoss()
	// Arm the first scan once. It can complete between a deferred release
	// and this loop's select, so even an already closed channel must wake us.
	releaseScan := c.r.scanned
	for {
		if err := c.applyGrantLaunch(); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: %v\n", c.rec.ReplyID, err)
		}
		c.syncLoopBusy()
		var policyWake <-chan struct{}
		var policyTimer <-chan time.Time
		if !c.degenerationTeardownActive() {
			c.syncModelWaitFallback()
			policyWake, policyTimer = c.piPolicySignals()
		}
		var idleC, actionC, leverC, compactC, modelWaitC, modelWaitDrainC, modelWaitCancelC, modelWaitBackoffC, quotaC, spawnC, bgGraceC, streamC <-chan time.Time
		idleNudgeC := c.idleNudge.timerC
		mailDebounceC := c.mailDebounce.timerC
		leverC = c.leverC
		compactC = c.compactC
		modelWaitC = c.modelWaitC
		modelWaitDrainC = c.modelWaitDrainC
		modelWaitCancelC = c.modelWaitCancelC
		wrapGraceC := c.wrapGraceC
		supersededC := c.superseded.timerC
		modelWaitBackoffC = c.modelWaitBackoffC
		quotaC = c.quotaC
		if c.spawnTimer != nil {
			spawnC = c.spawnTimer.C
		}
		if c.idle != nil {
			idleC = c.idle.C
		}
		if c.actionTimer != nil {
			actionC = c.actionTimer.C
		}
		if c.bgGraceTimer != nil {
			bgGraceC = c.bgGraceTimer.C
		}
		if c.live != nil {
			streamC = c.live.streamTimerC()
		}
		// Keep successor input queued, including harness-initiated turns.
		// Requests, cancellation, mail and the retry heartbeat stay live.
		inboxC, mailC, events := c.inboxC, c.mailC, c.events
		degTimerC, degResultC := c.degenerationTimerChan(), c.degenerationResultChan()
		effResultC := c.piEffortResultChan()
		// During an effort teardown the inbox signal stays live so an
		// interrupt can cancel a write queued behind the stream lock;
		// inboxChanged/kick guard input dispatch until the logical
		// turn settles (see runner_conv_input.go).
		if c.degenerationTeardownActive() {
			compactC, modelWaitC, modelWaitDrainC, modelWaitCancelC, modelWaitBackoffC = nil, nil, nil, nil, nil
			leverC, idleC, idleNudgeC = nil, nil, nil
		}
		var boardDone <-chan struct{}
		if route := c.boardRoute.Load(); route != nil {
			// Preserve coalesced wakes and harness-initiated turns until
			// T2. Control requests and shutdown must remain responsive.
			boardDone = route.done
			inboxC, mailC, events = nil, nil, nil
			idleC, idleNudgeC = nil, nil
		}
		var replaceDone <-chan struct{}
		if g := c.boardReplace.Load(); g != nil {
			// Guarded predecessor: keep signals queued until done.
			replaceDone = g.done
			inboxC, mailC = nil, nil
			if !g.handoff {
				events = nil
			}
			idleC, idleNudgeC = nil, nil
		}
		if c.pendingSettlement != nil {
			inboxC, events = nil, nil
		}
		// A deferred foreign release takes no new work while it waits:
		// inbox, mail and holder events stay queued (mail claiming is
		// also row-lock-fenced, but the loop does not resume the
		// session here). Requests, heartbeat and quit stay live, so
		// c.do barriers and a prompt stop keep working.
		var scannedC <-chan struct{}
		if c.releasePending {
			inboxC, mailC, events, mailDebounceC = nil, nil, nil, nil
			scannedC = releaseScan
		}
		proofReady := c.leadNativeAutoRejoinReady()
		select {
		case <-proofReady:
			c.verifyLeadNativeAutoRejoin()
		case <-scannedC:
			// Settle retries below. An incomplete inventory then waits for
			// heartbeat instead of spinning on the closed scan channel.
			releaseScan = nil
		case <-policyWake:
			// Recheck the generation before the next select.
		case <-policyTimer:
			c.piPolicyTimedOut()
		case admit := <-c.boardAdmission:
			admit()
		case <-boardDone:
			// Select again with queued signals enabled.
		case <-replaceDone:
			// Select again with queued signals enabled.
		case fn := <-c.reqs:
			// An inbox change signaled before the request is handled
			// first, so a request sees what a send that returned before
			// it was made did, as when sends ran in the loop.
			select {
			case <-inboxC:
				c.retryStaged()
				c.inboxChanged()
			default:
			}
			fn()
		case target := <-c.worktreeCloseC:
			c.closeDeletedWorktree(target)
		case <-inboxC:
			c.retryStaged()
			c.inboxChanged()
		case <-mailC:
			c.mailChanged()
		case <-mailDebounceC:
			c.mailDebounceFired()
		case <-c.spawnC:
			if c.refreshHolding() {
				c.watched()
			}
			if c.compactResume && c.r.durableProcess(c.rec.Backend) {
				c.kick()
			}
			c.syncHost(true)
			c.spawnDirty = true
			c.live.writeSnapshot()
			if c.live.currentSlot() == nil {
				c.changed(false)
			}
			if c.idleNow() {
				c.armIdle()
				c.restartIfDue()
				c.maybeArmIdleCompactionNudge()
			} else if c.idleNudge.timerC != nil {
				c.stopIdleCompactionNudgeTimer()
			}
			if !c.turn {
				c.armSupersededRecycle(supersededTurnGrace)
			}
			if pending := c.pendingSettlement; pending != nil && pending.awaitExec && !c.r.execUnbound() {
				c.retryPendingSettlement()
			}
		case <-spawnC:
			c.spawnTimer, c.spawnNext = nil, time.Time{}
			c.live.writeSnapshot()
			if c.live.currentSlot() == nil {
				c.changed(false)
			}
		case ev, ok := <-events:
			if !ok {
				c.processExited()
			} else {
				c.handle(ev)
			}
		case <-degTimerC:
			c.degenerationTimerFired()
		case res := <-degResultC:
			c.degenerationResult(res)
		case res := <-effResultC:
			c.piEffortResult(res)
		case <-idleNudgeC:
			c.idleCompactionNudgeTimedOut()
		case <-idleC:
			c.idle = nil
			if wsToolLossHolds(c.rec.WSToolLoss) {
				c.armIdle()
			} else if c.idleNow() {
				c.stopProcess("idle_timeout")
			}
		case <-actionC:
			c.actionTimer = nil
			c.actionDue()
		case <-leverC:
			// No compaction started within the cap: what waited goes now.
			c.leverC, c.leverStop = nil, nil
			c.kick()
		case <-bgGraceC:
			c.bgGraceTimer = nil
			if c.refreshHolding() {
				c.watched()
			}
			if !c.turn {
				c.armIdle()
				c.restartIfDue()
				c.kickCompactionNudge()
				c.maybeArmIdleCompactionNudge()
				c.armSupersededRecycle(supersededTurnGrace)
			}
		case <-streamC:
			c.live.flushPendingStream()
		case <-compactC:
			c.compactTimedOut()
		case <-modelWaitC:
			c.modelWaitTimedOut()
		case <-c.modelWaitFallbackC:
			c.modelWaitFallbackTimedOut()
		case <-modelWaitDrainC:
			c.modelFailureDrainTimedOut()
		case <-supersededC:
			c.supersededRecycleFired()
		case <-wrapGraceC:
			c.wrapHoldCancelTimedOut()
		case <-modelWaitCancelC:
			c.modelWaitCancelTimedOut()
		case <-modelWaitBackoffC:
			c.modelWaitBackoffTimedOut()
		case <-quotaC:
			c.quotaContinuationTimedOut()
		case <-beat.C:
			c.heartbeat()
		case <-c.r.quit:
			c.letGo()
			return
		}
		// Every idle point is reached inside a loop step, so the end of the
		// step is the one place that decides a held turn.
		c.resolveWSToolLoss()
		c.syncAwake()
		if c.proc == nil {
			c.leadWoken.Store(false)
		}
		if c.settle() {
			return
		}
	}
}

// heartbeat runs each interval in the loop. Liveness of an in-daemon session
// is memory (Runner.OwnsLive, read by the index), so it never rewrites
// registration.json: that file is written only when its content changes.
func (c *conv) heartbeat() {
	c.live.heartbeatSnapshot()
	if c.routerRetry.Load() && c.boardRoute.Load() == nil && c.recoverBoardForwards() {
		c.signalInbox()
	}
	if c.pendingSettlement != nil && !c.retryPendingSettlement() {
		return
	}
	c.persistSeq()
	if c.unansweredSavePending || len(c.pendingSteerClaims) != 0 || len(c.pendingSteerLive) != 0 {
		c.flushRecord()
		c.retrySteerClaims()
		if c.unansweredSavePending && c.unansweredSaved() {
			c.unansweredSavePending = false
			c.signalInbox()
		}
	}
	if c.replaying {
		// A holder that attached late (a rescan) is found here.
		c.checkReattach()
	}
	c.checkRow()
	if c.pendingSettlement != nil {
		return // checkReattach can itself have failed to settle a lost turn
	}
	c.wsToolLoss.deliverFailed = false
	c.expireWSToolLossContinuation()
	c.expireIfDue()
	c.maybePark()
}

func (c *conv) retryPendingSettlement() bool {
	pending := c.pendingSettlement
	if pending == nil || pending.awaitExec && c.r.execUnbound() {
		return false
	}
	wasOpen := c.rec.TurnOpen
	if !c.trySettlement(*pending) || c.rec.CloseAfterReport && c.rec.LastTurn != nil {
		return false
	}
	if wasOpen && c.hasPendingKick() {
		c.signalInbox()
	}
	if c.proc != nil && !c.turn && !c.restartIfDue() {
		c.armIdle()
		c.armSupersededRecycle(supersededTurnGrace)
	}
	return true
}

// settle follows each step of the loop: a session whose row a terminal
// harness took is let go (release), and it reports whether the loop ends
// (the conversation closed, or was let go), having stopped the mail watch.
func (c *conv) settle() bool {
	if c.isForeign() && !c.closedMirror.Load() {
		c.release()
	}
	c.settleStaged()
	c.mu.Lock()
	ended := c.closed || c.parkedOut
	c.mu.Unlock()
	if !ended {
		return false
	}
	return true
}

func (c *conv) isMailStopped() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed || c.parkedOut || c.mailStopped
}

// installMailStop attaches a resident mail watch stop handle under c.mu. If
// the conversation already closed, parked, or exited its loop, stop runs
// immediately outside c.mu so the watch never leaks.
func (c *conv) installMailStop(stop func()) bool {
	if stop == nil {
		return false
	}
	c.mu.Lock()
	if c.closed || c.parkedOut || c.mailStopped {
		c.mu.Unlock()
		stop()
		return false
	}
	prev := c.stopMail
	c.stopMail = stop
	c.mu.Unlock()
	if prev != nil {
		prev()
	}
	return true
}

// stopMailWatch stops any installed resident mail watch and fences late
// Watch installs from startConvWith.
func (c *conv) stopMailWatch() {
	c.mu.Lock()
	c.mailStopped = true
	stop := c.stopMail
	c.stopMail = nil
	c.mu.Unlock()
	if stop != nil {
		stop()
	}
}
