import type { Register } from 'claude-code'

import { createBand } from './band'
import { createCaptions } from './captions'
import { createCompaction } from './compaction'
import { createDashboard } from './dashboard'
import { feedCommands, feedStatus, registerLifecycleHooks } from './lifecycle-hooks'
import { createManual } from './manual'
import { createReconnect } from './reconnect'
import { mcpToolName, registerSessionStart, type ModRuntime } from './session-bootstrap'
import type { BindResult, Watcher } from './watcher'

// The Claude Code mod: the one hooks module a package's hooks.json names,
// carrying eight features.
//
// - Mailbox push: the mod keeps a streaming `mailbox wait` as a peek-only
//   signal for one bound session key (one-shot on older daemons), and mail starts a turn through
//   $.prompt.submit, or, while a main-thread turn runs, joins it through
//   $.session.append at its next tool boundary (see watcher.ts for the loop).
//   The drain mode is the claude.mailbox_drain knob's. Where the manual
//   feature owns the conversation's key (its knob on, in a ws project) the
//   mod binds every key the conversation gets itself; elsewhere the agent
//   binds its key through the mod-registered mailbox watch tool.
// - Lead compaction timing: the compaction request tool, always registered,
//   whose opt-in resume prompt yields to any turn already started after the
//   compaction, and (behind claude.compaction_advisory_enabled) advisory and
//   milestone wake turns before native auto compaction (see compaction.ts).
// - MCP reconnect lever: a tool the model calls when the plugin's MCP server
//   has gone, and `/mcp reconnect` at the next main-thread turn end, with the
//   same opt-in resume prompt; and (behind claude.mcp_watchdog_enabled) a
//   watchdog that runs the same reconnect from a timer when the server's
//   tools have left the tool list, so an idle session recovers with no model
//   call (see reconnect.ts).
// - Workflow manual delivery (behind claude.manual_injection_enabled, in a
//   ws project): a lead session key minted per conversation, the keyed
//   workflow manual appended as one model-only row per conversation epoch
//   when a lead skill is expanded and no copy is visible, repeat
//   playbook_read results collapsed to a pointer, and a revive's key adopted
//   as the conversation's (see manual.ts).
// - Playbook preload (rides on the manual feature's key): a lead skill shim's
//   `<ws-preload>` block replaced, when the skill is expanded for the model,
//   with its playbook body read with the conversation's key, so the skill
//   arrives with its procedure in it, or with a pointer line ahead of the
//   block's fallback prose while that body is still visible in the
//   conversation; the expansion is the manual row's delivery point (see
//   preload.ts).
// - Tool-call captions (off until claude.display_summary_enabled is set): a
//   finished, collapsed tool row, or a run the engine folds into one group,
//   drawn as a short caption a second model call wrote, the raw row still the
//   one the model reads and the expanded view draws (see captions.tsx). The
//   mod's own prompts are delivered split under the same switch: the model
//   reads the full text from a hidden row, the person sees a one-liner, and
//   a mailbox batch's recap draws as a transcript line.
// - Dashboard feed (behind claude.dashboard_enabled): the lead's and its
//   subagents' live activity, its replies, the user's messages and turn
//   summaries handed to the session's own MCP server under the
//   conversation's lead key, which keeps the session's live dashboard view,
//   with the session's usage figures for its status band and the main
//   conversation's compactions as they start and land (the figures read
//   again after a landing); it never changes an event it observes (see
//   dashboard.ts). Under the same knob the mailbox
//   push's wait also wakes on a message the user sent from the dashboard
//   page, which the mod drains through the session's adapter-only inbox
//   drain tool and submits as the user's own message under the whiteboard
//   label: at once while idle; while a main-thread turn runs, held until it
//   ends, unless the user promoted it to steering, which is appended into
//   the running turn at the next main-thread tool call's result; while the
//   main conversation compacts, held until it settles and any compaction
//   continuation the lever queued has gone first. The feed also reports the
//   session's slash commands ($.command.list(), read at the feed's start and
//   at each main-thread turn end, sent when the list changed), so the page
//   offers its command picker; a command entry the page sent drains in its
//   place among the messages and is run through $.command.run as if typed,
//   never joined with text or labelled: the messages before it are submitted
//   first, it runs once the session is idle, and the messages after it wait
//   in the mod until its run settles; its output (or the refusal) goes to the
//   page as a command event. The same
//   wait wakes on the page's interrupt, which aborts the running
//   main-thread turn through $.turn.abort when that turn started before the
//   click, and holds what the cut turn leaves behind as rows rather than
//   submitting it (see watcher.ts).
// - Status band (off until claude.status_band_enabled is set): a framed band
//   above the prompt with the model, folder, git, context, rate-limit and
//   cost figures, and the held key's todos, agenda and mailbox address (its
//   reply id when it owns no named inbox), each refreshed by events (see
//   band.tsx).
//
// Hosted-session mode (WS_HOSTED_SESSION with WS_HOSTED_SESSION_KEY and
// WS_HOSTED_SESSION_ROW, set by the dashboard daemon on a session it spawns
// and feeds, see hosted.ts) turns off input delivery and the feed: no mailbox
// wait at any arm (so no board drain and no interrupt handling) and no
// mailbox_watch tool, and no dashboard feed, whatever the knobs read; the
// manual feature re-logs in with the daemon's key instead of minting.
// Everything else runs as usual. It holds only in the harness process the
// session's registration names, never in one that inherited the variables;
// the flag without a key, or with a registration that never names a process,
// gates nothing and only warns in the transcript.
//
// Claude Code accepts one hooks module per plugin and one unmatched hook per
// event in it, so the lifecycle events (session.start, session.end,
// turn.start, turn.step, turn.complete, session.compact, prompt.submit,
// tool.check, agent.spawn) are registered once here and
// drive each feature in isolation: a throw in one is logged and leaves the
// others running. The one cross-feature wait is the shared ws-project gate: the
// mailbox setup awaits it to decide whether its bind tool registers, and the
// manual row awaits the mailbox's host-command probe for its mailbox line.
//
// One source serves every package that ships it (this directory is mirrored
// byte-identically), so package identity is read from the engine at runtime:
// $.plugin.name names the server and the transcript lines, $.plugin.root
// locates the launcher, and $.mcp.connect(<plugin name>) resolves the MCP
// server, at session.start for every feature (a dead server cannot be
// resolved later). No package or server name is spelled: what differs per
// package is only each knob's default, in the package's config manifest. A
// server that never resolved (it was not up at start) gets a name for the
// reconnect alone, derived from the package's own plugin.json under
// $.plugin.root as `plugin:<plugin name>:<its mcpServers key>`.
//
// The advisory, manual and drain knobs (KNOB) are read keyless, once at
// session start (the manual's once per module instance, inside the ws-project
// gate), so only their project, global and built-in values apply: the manual
// knob decides whether a key is minted at all, so no key exists to read it
// with, and switching key minting or the mailbox binding mid-session is
// unsafe. A failed or refused read leaves its feature inert (the drain reads
// as notice); only a failed first manual read is read once more, at the next
// successful server resolution (a later start, a reconnect). The watchdog
// knobs are the deliberate exception: a failed, refused or invalid read takes
// the knob's default from the package's own config-manifest.json under
// $.plugin.root, so a session whose server never came up still runs the
// watchdog that can bring it back; reading the package's own file needs no
// per-package code default. The features those reads gate come up when the read settles,
// outside session.start's awaited path, so a slow server start never delays
// the first prompt: a tool registered after session.start is listed to the
// model from its next request on. The compaction lever reads no knob: it is
// registered in session.start's awaited path, so no start leaves a listed
// lever without the handler that answers it.

export {
  abortableSleep,
  bandMailbox,
  checkWatchCall,
  classifyRecv,
  consumeWait,
  createMailboxWait,
  isModelRecvCompletion,
  launcherPath,
  observeRecv,
  resultText,
  selfAddress,
  STORE_PREFIX,
  TOOL_NAME,
  WAIT_TIMEOUT,
  waitArgv,
  wakeKinds,
} from './mailbox-bridge'

export {
  derivedServerName,
  drainModeOf,
  intakeResult,
  isPositiveInteger,
  KNOB,
  manifestDefault,
  mcpToolName,
  serverKeyOf,
} from './session-bootstrap'

export { tapStep } from './lifecycle-hooks'

export const register: Register = (on) => {
  // Feature controllers, started at session.start and driven by lifecycle hooks.
  const compaction = createCompaction()
  const reconnect = createReconnect()
  const manual = createManual()
  const captions = createCaptions()
  const band = createBand()

  let rt!: ModRuntime

  // Dashboard feed; started once its knob reads on at a session.start,
  // stopped (recording nothing) otherwise. It reports under the manual
  // feature's key, else the key the mailbox push is bound to.
  const dashboard = createDashboard({
    key: () => rt.manualKey ?? rt.watcher?.current(),
    call: (args) => (rt.dashCall ? rt.dashCall(args) : Promise.reject(new Error('the session has not started'))),
    ownTool: (tool) => rt.server !== undefined && tool.startsWith(mcpToolName(rt.server, '')),
    agents: () => (rt.dashAgents ? rt.dashAgents() : Promise.reject(new Error('the session has not started'))),
    now: () => Date.now(),
    schedule: (ms, fn) => {
      if (!rt.dashAfter) return () => {}
      const timer = rt.dashAfter(ms, fn)
      return () => timer.cancel()
    },
    epoch: () => Math.random().toString(36).slice(2, 10).padEnd(8, '0'),
    log: (text) => rt.dashLog(text),
  })

  rt = {
    watcher: undefined,
    drainLedger: undefined,
    toolName: undefined,
    recvTool: undefined,
    lookupTool: undefined,
    resolveSlug: async () => undefined,
    armSeq: 0,
    autoKey: undefined,
    mainTurn: false,
    mainTurnId: undefined,
    mainTurnAt: 0,
    mainTurnEndReason: '',
    pushAvailable: Promise.resolve(false),
    wsGate: undefined,
    hostedGate: undefined,
    manualRetry: false,
    readPlaybook: undefined,
    starts: 0,
    manualKey: undefined,
    dashCall: undefined,
    dashUsage: undefined,
    dashAgents: undefined,
    dashCommands: undefined,
    dashCommandReads: 0,
    dashUsageBusy: false,
    dashUsageAgain: false,
    dashLog: () => {},
    dashAfter: undefined,
    boardOn: false,
    server: undefined,
    derivedServer: undefined,
    serverResolved: Promise.resolve(),
    leverTool: undefined,
    advisoryOn: false,
    reconnectTool: undefined,
    compaction,
    reconnect,
    manual,
    captions,
    band,
    dashboard,
    stopWatcher(reason: string) {
      rt.armSeq += 1
      rt.watcher?.stop(reason)
    },
    useServer(resolved: string) {
      rt.server = resolved
      rt.recvTool = mcpToolName(resolved, 'mailbox_recv')
      rt.lookupTool = mcpToolName(resolved, 'mailbox_lookup_peers')
    },
    async arm(target: Watcher, key: string): Promise<BindResult | 'superseded'> {
      const seq = ++rt.armSeq
      const slug = await rt.resolveSlug(key)
      if (seq !== rt.armSeq || rt.watcher !== target) return 'superseded'
      return target.bind(key, slug)
    },
    bindAuto(target: Watcher, log: (text: string) => void) {
      const key = rt.autoKey
      if (key === undefined) return
      rt.autoKey = undefined
      void rt.arm(target, key).then(
        (outcome) => log(`${outcome} ${key} (automatic)`),
        (err) => log(`automatic bind of ${key} failed: ${String(err)}`),
      )
    },
    feedStatus: () => feedStatus(rt),
    feedCommands: () => feedCommands(rt),
  }

  registerSessionStart(on, rt)
  registerLifecycleHooks(on, rt)
}
