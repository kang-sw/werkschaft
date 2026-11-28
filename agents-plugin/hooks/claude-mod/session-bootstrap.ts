import type { AgentInfo, CommandInfo, Register, SessionUsage, ToolCallResult } from 'claude-code'

import { readGit, type Band } from './band'
import { appendOwn, submitOwn, type Captions, type OwnDeliveryEdges } from './captions'
import type { Compaction } from './compaction'
import { INTAKE_TOOL, type Dashboard, type DashboardEvent, type IntakeResult } from './dashboard'
import { HARNESS_PID_ARGV, missingKeyWarning, parseHarnessPid, resolveHostedMode, unconfirmedWarning, type HostedMode } from './hosted'
import { bandMailbox, setupMailbox, STORE_PREFIX, storedKey } from './mailbox-bridge'
import type { Manual } from './manual'
import { reconnectDescription, TOOL_NAME as RECONNECT_TOOL, type Reconnect } from './reconnect'
import { createStartupSettings } from './settings'
import { ADVISORY_KEY, LEVER_DESCRIPTION, TOOL_NAME as LEVER_TOOL } from './timing'
import { mailboxLabel, type BindResult, type DrainLedger, type DrainMode, type Watcher } from './watcher'

export type RegisterOn = Parameters<Register>[0]

/** The keys of the knobs register.ts reads itself; captions and the band read their own. */
export const KNOB = {
  compactionAdvisory: 'claude.compaction_advisory_enabled',
  manual: 'claude.manual_injection_enabled',
  drain: 'claude.mailbox_drain',
  watchdog: 'claude.mcp_watchdog_enabled',
  watchdogInterval: 'claude.mcp_watchdog_interval_minutes',
  dashboard: 'claude.dashboard_enabled',
} as const

/** An intake result's outcome: delivered unless an error result, with its text blocks joined. */
export function intakeResult(res: { isError?: boolean; content?: readonly { type: string; text?: string }[] } | undefined): IntakeResult {
  const text = (res?.content ?? []).flatMap((b) => (b.type === 'text' && typeof b.text === 'string' ? [b.text] : [])).join('\n')
  return { ok: res?.isError !== true, text }
}

/** Whether a value is a positive integer, the only valid watchdog interval. */
export function isPositiveInteger(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value > 0
}

/** The first `mcpServers` key of a plugin.json text, or undefined with none or unparsable text. */
export function serverKeyOf(pluginJson: string): string | undefined {
  try {
    const servers = (JSON.parse(pluginJson) as { mcpServers?: unknown } | null)?.mcpServers
    if (!servers || typeof servers !== 'object' || Array.isArray(servers)) return undefined
    return Object.keys(servers)[0]
  } catch {
    return undefined
  }
}

/** The name the host gives a plugin's MCP server, `plugin:<plugin>:<mcpServers key>`. */
export function derivedServerName(plugin: string, key: string): string {
  return `plugin:${plugin}:${key}`
}

/** A key's `default` in a config-manifest.json text; undefined when absent or the text is unparsable. */
export function manifestDefault(manifestJson: string, key: string): unknown {
  try {
    const keys = (JSON.parse(manifestJson) as { keys?: unknown } | null)?.keys
    if (!Array.isArray(keys)) return undefined
    return (keys.find((k) => (k as { key?: unknown } | null)?.key === key) as { default?: unknown } | undefined)?.default
  } catch {
    return undefined
  }
}

/** The drain mode a claude.mailbox_drain value selects: `direct` drains through recv itself; anything else, a failed read among them, takes the notice path. */
export function drainModeOf(value: unknown): DrainMode {
  return value === 'direct' ? 'direct' : 'notice'
}

/** The model-facing name of an MCP server's tool, as the engine spells it. */
export function mcpToolName(server: string, tool: string): string {
  return `mcp__${server.replace(/[^A-Za-z0-9_-]/g, '_')}__${tool}`
}

/**
 * Shared mutable state bag for one `register` instance, shared across
 * session-bootstrap, mailbox-bridge, and lifecycle-hooks. Module-instance
 * scoped, so a hot reload starts it over and session.start restores bindings.
 */
export interface ModRuntime {
  watcher: Watcher | undefined
  /** The watcher's drain ledger: its own direct drains and the model's recv record into it. */
  drainLedger: DrainLedger | undefined
  toolName: string | undefined
  recvTool: string | undefined
  lookupTool: string | undefined
  /** The key's own named-inbox slug for the wait; set per session.start, never throws. */
  resolveSlug: (key: string) => Promise<string | undefined>
  // Bumped by every bind attempt and every stop. The slug lookup is async, so
  // a bind applies only while it is still the newest: overlapping binds
  // resolve latest-wins, and a stop cancels a bind still resolving.
  armSeq: number
  /**
   * The conversation's latest key from the manual feature, not yet bound:
   * recorded by the synchronous key listener and bound once a watcher
   * exists. Cleared at session.end, so a key never bound there stays unbound.
   */
  autoKey: string | undefined
  /**
   * Whether a main-thread turn runs, from turn.start to turn.complete: mail
   * ready then joins that turn instead of starting one. A hot reload starts
   * it over as false, so mail during that turn is submitted as when idle.
   */
  mainTurn: boolean
  /**
   * The running main-thread turn's id from its turn.start, which
   * $.turn.abort takes, and when that turn started (epoch ms on this host's
   * wall clock, the one the dashboard stamps an interrupt with); the id is
   * cleared with mainTurn.
   */
  mainTurnId: string | undefined
  mainTurnAt: number
  /** The reason of the main-thread turn.complete being handled; the push's leverPending edge reads it. */
  mainTurnEndReason: string
  /** Whether the latest session.start's mailbox probe passed; the manual row says the push is bound only then. */
  pushAvailable: Promise<boolean>
  /**
   * Whether the session runs in a ws project with the manual knob on:
   * evaluated once per module instance and shared by the manual feature (it
   * mints keys only then) and the mailbox feature (its bind tool registers
   * only otherwise), so a session never holds both the lever and the
   * automatic bind. A failed check or knob read reads as closed for both.
   * The one exception is a failed first knob read (manualRetry): it is read
   * again once the server resolves again, and a true read then opens the
   * gate late, after the mailbox already registered its bind tool, which
   * stays. A key the model already bound through it is handed to the manual
   * feature, which re-logs in with that key instead of minting, so the late
   * open never moves the push off a key the model holds; both binds then go
   * through arm, the latest key winning. With the watcher unbound (a hot
   * reload whose restore found the server down), that key is the bind's
   * reload entry.
   */
  wsGate: Promise<boolean> | undefined
  /**
   * Hosted-session mode, resolved at the first session.start and kept for
   * this module instance: a process that resolved as an ordinary session
   * never becomes a hosted one at a later start.
   */
  hostedGate: Promise<HostedMode> | undefined
  /**
   * Set when the first manual knob read failed (server unresolved, or the
   * read errored or was refused): the next successful server resolution
   * (a later start, a reconnect) reads it once more. A read that returned a
   * value, whatever it was, is never read again in this module instance.
   */
  manualRetry: boolean
  /**
   * `playbook_read`'s text for the preload, set at session.start once the
   * mod's MCP call edge exists; undefined before, which reads as a failure.
   */
  readPlaybook: ((name: string, key: string) => Promise<string>) | undefined
  /** Bumped by every session.start: a setup still waiting on its knob read yields to a newer start. */
  starts: number
  /** The conversation's key from the manual feature, the dashboard feed's first choice; cleared at session.end. */
  manualKey: string | undefined
  /** The intake call for the latest session.start; undefined before, which reads as a failed call. */
  dashCall: ((args: { session_key: string; adapter: string; events: DashboardEvent[] }) => Promise<IntakeResult>) | undefined
  /** The usage read for the feed's status, set at session.start; undefined before. */
  dashUsage: (() => Promise<SessionUsage>) | undefined
  /** The session's agent list for the feed's subagent tree, set at session.start; undefined before, which reads as a failed read. */
  dashAgents: (() => Promise<AgentInfo[]>) | undefined
  /** The session's slash command list for the feed, set at session.start; undefined before. */
  dashCommands: (() => Promise<CommandInfo[]>) | undefined
  /** Bumped by every command list read: only the newest read's answer reaches the feed. */
  dashCommandReads: number
  /** The feed's usage read: one at a time, a request during it leaving one trailing read. */
  dashUsageBusy: boolean
  dashUsageAgain: boolean
  dashLog: (text: string) => void
  dashAfter: ((ms: number, fn: () => void) => { cancel: () => void }) | undefined
  /** Whether the latest session.start's dashboard knob read on: the push's wait then wakes on board messages too. */
  boardOn: boolean
  // The plugin's MCP server name, shared by every feature: resolved at
  // session.start, again by a bind and after a reconnect, and kept while the
  // server is down, when $.mcp.connect can no longer resolve it.
  server: string | undefined
  /**
   * The server name derived from the plugin's own plugin.json, for a server
   * that never resolved. It feeds only the reconnect's server edge, never the
   * shared cache above: the band, the knob reads and the recv tool would
   * otherwise target a server that never connected.
   */
  derivedServer: string | undefined
  /** The latest session.start's resolution, settled; a feature that needs the name at start awaits it. */
  serverResolved: Promise<unknown>
  leverTool: string | undefined
  advisoryOn: boolean
  reconnectTool: string | undefined
  readonly compaction: Compaction
  readonly reconnect: Reconnect
  readonly manual: Manual
  readonly captions: Captions
  readonly band: Band
  readonly dashboard: Dashboard
  stopWatcher: (reason: string) => void
  useServer: (resolved: string) => void
  arm: (target: Watcher, key: string) => Promise<BindResult | 'superseded'>
  bindAuto: (target: Watcher, log: (text: string) => void) => void
  feedStatus: () => void
  feedCommands: () => void
}

export function registerSessionStart(on: RegisterOn, rt: ModRuntime): void {
  on('session.start', async ($, e, next) => {
    const label = mailboxLabel($.plugin.name)
    const mailboxLog = (text: string) => $.ui.log(`${label}: ${text}`, { to: 'debug' })
    // How the mod's own prompts reach the conversation: split while captions are on (see submitOwn).
    const own: OwnDeliveryEdges = {
      isOn: () => rt.captions.isOn(),
      append: async (type, text) => {
        const res = await $.session.append({ message: { type, content: [{ type: 'text', text }] } })
        if (res.deny !== undefined) throw new Error(`row refused: ${res.deny}`)
      },
      submit: (text) => $.prompt.submit({ text }),
      line: (text) => $.ui.log(text),
      recap: (mail) => rt.captions.recap(mail),
      turnRunning: () => rt.mainTurn,
      sleep: (ms) => new Promise<void>((resolve) => void $.clock.after(ms, resolve)),
      log: (text) => $.ui.log(`${$.plugin.name} captions: ${text}`, { to: 'debug' }),
    }

    /** One ws MCP tool call's text; an error result rejects with its text. */
    const callText = async (name: string, tool: string, args: Record<string, unknown>) => {
      const res = await $.mcp.call(name, tool, args)
      const text = res.content.flatMap((b) => (b.type === 'text' && typeof b.text === 'string' ? [b.text] : [])).join('\n')
      if (res.isError) throw new Error(text || `${tool} reported an error`)
      return text
    }
    rt.readPlaybook = async (name, key) => {
      await rt.serverResolved
      if (!rt.server) throw new Error('MCP server not resolved')
      return callText(rt.server, 'playbook_read', { name, session_key: key })
    }
    /** A keyless config_get once the shared server resolution settles; rejects on any failure. */
    const readSetting = async (key: string) => {
      await rt.serverResolved
      if (!rt.server) throw new Error('MCP server not resolved')
      return (JSON.parse(await callText(rt.server, 'config_get', { key, format: 'json' })) as { value?: unknown }).value
    }
    const startupSettings = createStartupSettings(async (args) => {
      if (!rt.server) throw new Error('MCP server not resolved')
      return callText(rt.server, 'config_get', args)
    })
    const readStartupSetting = async (key: string) => {
      await rt.serverResolved
      return startupSettings(key)
    }
    /** A knob read for this start: a failure or a refusal is logged and settles undefined, the inert state. */
    const readKnob = (key: string): Promise<unknown> =>
      readStartupSetting(key).catch((err) => {
        $.ui.log(`${$.plugin.name} mod: ${key} not read (${String(err)}); its feature stays off`, { to: 'debug' })
        return undefined
      })
    /** The one retry of a failed first manual knob read: a true read opens the gate and starts the manual feature. */
    const retryManual = () => {
      if (!rt.manualRetry) return
      rt.manualRetry = false
      readSetting(KNOB.manual)
        .then(async (value) => {
          if (value !== true) return
          // The key the model bound: the watcher's, else the bind's reload
          // entry, which a reload restore that found the server down never
          // re-bound. Read before the gate opens, so a failed read leaves
          // it closed rather than minting over that key.
          const reloaded = storedKey(await $.store.get(STORE_PREFIX + (await $.session.id())))
          const held = rt.watcher?.current() ?? reloaded
          rt.wsGate = Promise.resolve(true)
          rt.manual.opened(held)
        })
        .catch((err) => $.ui.log(`${$.plugin.name} mod: ${KNOB.manual} not read again (${String(err)}); its feature stays off`, { to: 'debug' }))
    }
    const resolveServer = async () => {
      const conn = await $.mcp.connect($.plugin.name)
      if (conn.isConnected) {
        rt.useServer(conn.server)
        retryManual()
        try {
          rt.reconnect.resolved()
        } catch (err) {
          $.ui.log(`${$.plugin.name} mcp watchdog: resolution handling failed: ${String(err)}`, { to: 'debug' })
        }
      }
      return conn
    }
    // Not awaited, so a slow server start never delays the first prompt.
    const resolved = resolveServer().catch((err) => {
      $.ui.log(`${$.plugin.name} mod: MCP server not resolved at start: ${String(err)}`, { to: 'debug' })
      return undefined
    })
    rt.serverResolved = resolved

    // Hosted-session mode; a failed read is an ordinary session.
    // The engine wants literal variable names here (hosted.ts HOSTED_FLAG_ENV / HOSTED_KEY_ENV / HOSTED_ROW_ENV).
    rt.hostedGate ??= Promise.all([$.env.get('WS_HOSTED_SESSION'), $.env.get('WS_HOSTED_SESSION_KEY'), $.env.get('WS_HOSTED_SESSION_ROW')])
      .then(([flag, key, row]) =>
        resolveHostedMode(
          { flag, key, row },
          {
            // A host command's parent is this harness process, or on Windows the cmd.exe wrapper between them.
            pid: async () => {
              const ran = await $.process.run(HARNESS_PID_ARGV, { timeoutMs: 10_000 })
              return ran.exitCode === 0 ? parseHarnessPid(ran.stdout) : undefined
            },
            readRow: (path) => $.fs.read(path),
            sleep: (ms) => $.clock.sleep(ms),
          },
        ),
      )
      .then(
        (hosted) => {
          if (hosted.mode === 'missing-key') $.ui.log(missingKeyWarning($.plugin.name))
          if (hosted.mode === 'unconfirmed') $.ui.log(unconfirmedWarning($.plugin.name, hosted.reason))
          return hosted
        },
        (err) => {
          $.ui.log(`${$.plugin.name} mod: hosted-session variables not read (${String(err)}); running as an ordinary session`, { to: 'debug' })
          return { mode: 'off' } as HostedMode
        },
      )
    const hostedRead = rt.hostedGate

    // The project check first: outside a ws project the manual knob is never read.
    rt.wsGate ??= (async () => {
      const repoRoot = await $.session.repo().then(
        (repo) => repo?.root,
        () => undefined,
      )
      const isWsProject = repoRoot
        ? await $.fs.exists(`${repoRoot.replace(/[\\/]+$/, '')}/ai-docs/WORKFLOW.md`)
        : (await $.fs.ancestors({ names: ['ai-docs/WORKFLOW.md'] })).length > 0
      if (!isWsProject) return false
      try {
        return (await readStartupSetting(KNOB.manual)) === true
      } catch (err) {
        rt.manualRetry = true
        $.ui.log(`${$.plugin.name} mod: ${KNOB.manual} not read (${String(err)}); its feature stays off until the server resolves again`, { to: 'debug' })
        return false
      }
    })().catch((err) => {
      $.ui.log(`${$.plugin.name} mod: workflow project check failed (${String(err)}); reading as no workflow project`, { to: 'debug' })
      return false
    })
    const gate = rt.wsGate
    const startSeq = ++rt.starts
    let settlePush!: (available: boolean) => void
    rt.pushAvailable = new Promise<boolean>((resolve) => (settlePush = resolve))
    const mailboxSetup = setupMailbox($, rt, {
      label,
      mailboxLog,
      own,
      callText,
      readDrainMode: async () => drainModeOf(await readKnob(KNOB.drain)),
      hostedRead,
      gate,
      resolved,
      startSeq,
      settlePush,
    })

    // The feed records nothing until its knob reads on; a failed read leaves it off.
    rt.dashLog = (text) => $.ui.log(`${$.plugin.name} dashboard: ${text}`, { to: 'debug' })
    rt.dashAfter = (ms, fn) => $.clock.after(ms, fn)
    rt.dashCall = async (args) => {
      await rt.serverResolved
      if (!rt.server) throw new Error('MCP server not resolved')
      return intakeResult(await $.mcp.call(rt.server, INTAKE_TOOL, args))
    }
    rt.dashUsage = () => $.session.usage({ breakdown: 'summary' })
    rt.dashAgents = () => $.agent.list()
    rt.dashCommands = () => $.command.list()
    rt.boardOn = false
    // Hosted: the daemon reads the session's output itself, so the feed stays off unread.
    void hostedRead
      .then((hosted) => {
        if (hosted.mode !== 'hosted') return readKnob(KNOB.dashboard)
        rt.dashLog('hosted session: the daemon reads the session output; the feed stays off')
        return undefined
      })
      .then((value) => {
        if (startSeq !== rt.starts) return
        rt.boardOn = value === true
        if (value === true) {
          rt.dashboard.start()
          // Figures and the command list from the start, not only after the first measure or turn end.
          rt.feedStatus()
          rt.feedCommands()
        } else rt.dashboard.stop()
        // A wait armed before the read settled takes the board flag now.
        rt.watcher?.boardChanged()
      })
      .catch((err) => $.ui.log(`${$.plugin.name} dashboard: setup failed: ${String(err)}`, { to: 'debug' }))

    // Until this start's advisory knob read settles on, no usage is observed,
    // so no advisory or milestone turn is sent; the lever works regardless.
    // Hosted sessions let the daemon own advisories and milestones so plugin
    // and daemon nudges never both fire.
    rt.advisoryOn = false
    const advisoryRead = hostedRead.then((hosted) => {
      if (hosted.mode === 'hosted') {
        $.ui.log(`${$.plugin.name} compaction: hosted session: the daemon delivers advisories and milestones; plugin advisories stay off`, { to: 'debug' })
        return false
      }
      return readKnob(KNOB.compactionAdvisory).then((value) => value === true)
    })
    void advisoryRead.then((enabled) => {
      if (enabled && startSeq === rt.starts) rt.advisoryOn = true
    })
    const compactionSetup = (async () => {
      rt.compaction.start({
        submit: (prompt, live) => submitOwn(own, [prompt], live),
        // The slash command, not $.session.compact(): that call is refused in a
        // headless (-p / SDK) session, and the command compacts under the REPL
        // and headless alike, passing this mod's own session.compact hook.
        compact: () => $.command.run({ command: 'compact' }),
        after: (fn) => void $.clock.after(0, fn),
        delay: (ms, fn) => void $.clock.after(ms, fn),
        log: (text, to) => $.ui.log(text, { to }),
        plugin: $.plugin.name,
        turnRunning: () => rt.mainTurn,
        readUsage: async () => (await $.session.usage()).context,
        // A conditional startup read, batched with any contemporaneous follow-up keys.
        readAdvisory: async () => {
          if (!(await advisoryRead)) throw new Error(`${KNOB.compactionAdvisory} is off`)
          return readStartupSetting(ADVISORY_KEY)
        },
      })
      const registered = await $.tool.register({
        name: LEVER_TOOL,
        description: LEVER_DESCRIPTION,
        inputSchema: {
          type: 'object',
          properties: { continue: { type: 'boolean' } },
        },
        isDeferred: false,
      })
      rt.leverTool = registered.tool
    })().catch((err) => $.ui.log(`${$.plugin.name} compaction: setup failed (${String(err)}); ${LEVER_TOOL} not registered`, { to: 'debug' }))

    const pluginRoot = $.plugin.root.replace(/[\\/]+$/, '')
    // Not awaited: read once per module instance, for a server that never resolves.
    if (rt.derivedServer === undefined) {
      void $.fs
        .read(`${pluginRoot}/.claude-plugin/plugin.json`)
        .then((text) => {
          const key = serverKeyOf(text)
          if (key === undefined) throw new Error('no mcpServers key')
          rt.derivedServer = derivedServerName($.plugin.name, key)
        })
        .catch((err) => $.ui.log(`${$.plugin.name} mcp reconnect: server name not derived from plugin.json (${String(err)})`, { to: 'debug' }))
    }
    /**
     * A watchdog knob: the keyless read, else (failed, refused, or not
     * `valid`) the package manifest's default, else undefined, the inert state.
     */
    const readWatchdogKnob = async <T,>(key: string, valid: (value: unknown) => value is T): Promise<T | undefined> => {
      let why: string
      try {
        const value = await readStartupSetting(key)
        if (valid(value)) return value
        why = `invalid value ${JSON.stringify(value)}`
      } catch (err) {
        why = String(err)
      }
      try {
        const value = manifestDefault(await $.fs.read(`${pluginRoot}/config-manifest.json`), key)
        if (valid(value)) {
          $.ui.log(`${$.plugin.name} mod: ${key} not read (${why}); the package default ${JSON.stringify(value)} applies`, { to: 'debug' })
          return value
        }
        throw new Error(`invalid package default ${JSON.stringify(value)}`)
      } catch (err) {
        $.ui.log(`${$.plugin.name} mod: ${key} not read (${why}) and no package default (${String(err)}); its feature stays off`, { to: 'debug' })
        return undefined
      }
    }

    const reconnectSetup = (async () => {
      rt.reconnect.start({
        plugin: $.plugin.name,
        server: () => rt.server ?? rt.derivedServer,
        reconnect: (name) => $.command.run({ command: 'mcp', args: `reconnect ${name}` }),
        toolsListed: async (name) => {
          const prefix = mcpToolName(name, '')
          return (await $.tool.list()).some((t) => t.name.startsWith(prefix))
        },
        resolve: async () => void (await resolveServer()),
        submit: (prompt, live) => submitOwn(own, [prompt], live),
        append: (prompt) => appendOwn(own, [prompt]),
        after: (fn) => void $.clock.after(0, fn),
        sleep: (ms) => new Promise<void>((resolve) => void $.clock.after(ms, resolve)),
        log: (text, to) => $.ui.log(text, { to }),
        turnRunning: () => rt.mainTurn,
        every: (ms, fn) => {
          const timer = $.clock.every(ms, fn)
          return () => timer.cancel()
        },
      })
      // The watchdog comes up once its knob reads settle, outside the awaited path.
      void (async () => {
        if ((await readWatchdogKnob(KNOB.watchdog, (v): v is boolean => typeof v === 'boolean')) !== true) return
        const minutes = await readWatchdogKnob(KNOB.watchdogInterval, isPositiveInteger)
        if (minutes === undefined || startSeq !== rt.starts) return
        rt.reconnect.watch(minutes * 60_000)
      })().catch((err) => $.ui.log(`${$.plugin.name} mcp watchdog: setup failed: ${String(err)}`, { to: 'debug' }))
      const registered = await $.tool.register({
        name: RECONNECT_TOOL,
        description: reconnectDescription($.plugin.name),
        inputSchema: {
          type: 'object',
          properties: { continue: { type: 'boolean' } },
        },
        isDeferred: false,
      })
      rt.reconnectTool = registered.tool
    })().catch((err) =>
      $.ui.log(`${$.plugin.name} mcp reconnect: setup failed (${String(err)}); ${RECONNECT_TOOL} not registered`, { to: 'debug' }),
    )

    // Registers nothing; its settings read runs on in the background, and rows
    // draw raw until it settles on.
    try {
      rt.captions.start({
        // Keyless startup batches; captions still gate their follow-up keys.
        readSetting: readStartupSetting,
        messages: () => $.session.messages({ as: 'api' }),
        complete: (request) => $.model.complete(request),
        redraw: () => $.ui.invalidate('ui.render'),
        transcript: (text) => $.ui.log(text),
        // $.clock.every hands back a Timer; the edge promises its stop function.
        every: (ms, fn) => {
          const timer = $.clock.every(ms, fn)
          return () => timer.cancel()
        },
        log: (text) => $.ui.log(text, { to: 'debug' }),
        plugin: $.plugin.name,
        // Headless forces captions off for the session, and with them the
        // split delivery of the mod's own prompts and the mailbox recaps.
        interactive: e.isInteractive,
      })
    } catch (err) {
      $.ui.log(`${$.plugin.name} captions: setup failed: ${String(err)}`, { to: 'debug' })
    }

    // Registers nothing; its knob read runs on in the background, and the band
    // draws nothing until it settles on. Started before the manual feature,
    // whose key listener it follows.
    // Without the manual feature no key arrives, so the band draws its
    // key-less rows only.
    try {
      const wsCall = async (tool: string, args: Record<string, unknown>) => {
        await rt.serverResolved
        if (!rt.server) throw new Error('MCP server not resolved')
        return callText(rt.server, tool, args)
      }
      let startupBandRead = true
      rt.band.start({
        // Only the first keyless read belongs to this start's batch. Adoption
        // and model-origin tuning always issue a fresh read (even keyless).
        readSetting: async (key, sessionKey) => {
          if (startupBandRead && !sessionKey) {
            startupBandRead = false
            return readStartupSetting(key)
          }
          startupBandRead = false
          return (JSON.parse(await wsCall('config_get', { key, format: 'json', ...(sessionKey ? { session_key: sessionKey } : {}) })) as { value?: unknown }).value
        },
        call: wsCall,
        address: async (sessionKey) =>
          bandMailbox({ text: await wsCall('mailbox_lookup_peers', { session_key: sessionKey, scope: 'worktree', format: 'json' }) } as ToolCallResult),
        git: (cwd) => readGit((argv, init) => $.process.run(argv, init), cwd),
        usage: () => $.session.usage({ breakdown: 'summary' }),
        model: () => $.session.model(),
        cwd: () => $.session.cwd(),
        root: () => $.session.root(),
        now: () => $.clock.now(),
        every: (ms, fn) => {
          const timer = $.clock.every(ms, fn)
          return () => timer.cancel()
        },
        redraw: () => $.ui.invalidate('ui.render'),
        log: (text) => $.ui.log(text, { to: 'debug' }),
        plugin: $.plugin.name,
      })
    } catch (err) {
      $.ui.log(`${$.plugin.name} band: setup failed: ${String(err)}`, { to: 'debug' })
    }

    // Registers no tool: its setup runs on in the background, and a lead
    // skill expansion waits a bounded time for it. Inert (no key, no row, no
    // rewrite) unless the ws-project gate opens.
    try {
      rt.manual.start({
        isWsProject: () => gate,
        pushAvailable: () => rt.pushAvailable,
        hostedKey: async () => {
          const hosted = await hostedRead
          return hosted.mode === 'hosted' ? hosted.key : undefined
        },
        // Only records the key; the bind runs through arm once a watcher
        // exists. A key change after session.end binds nothing: the manual
        // generation drops it, and stopWatcher's armSeq bump cancels a bind
        // still resolving.
        keyChanged: (key) => {
          rt.autoKey = key
          rt.manualKey = key
          rt.dashboard.keyChanged()
          const target = rt.watcher
          if (target) rt.bindAuto(target, mailboxLog)
          try {
            rt.band.keyChanged(key)
          } catch (err) {
            $.ui.log(`${$.plugin.name} band: key change handling failed: ${String(err)}`, { to: 'debug' })
          }
        },
        server: async () => {
          await rt.serverResolved
          return rt.server
        },
        call: callText,
        root: () => $.session.root(),
        sessionId: () => $.session.id(),
        cwd: () => $.session.cwd(),
        store: {
          get: (key) => $.store.get(key),
          set: (key, value) => $.store.set(key, value),
          delete: (key) => $.store.delete(key),
          keys: () => $.store.keys(),
        },
        now: () => $.clock.now(),
        timer: (ms, fn) => $.clock.after(ms, fn),
        messages: () => $.session.messages({ as: 'api' }),
        append: async (text) => {
          const res = await $.session.append({ message: { type: 'user', content: [{ type: 'text', text }] } })
          if (res.deny !== undefined) throw new Error(`row refused: ${res.deny}`)
        },
        log: (text, to) => $.ui.log(text, { to }),
        plugin: $.plugin.name,
      })
    } catch (err) {
      $.ui.log(`${$.plugin.name} manual: setup failed: ${String(err)}`, { to: 'debug' })
    }

    // The reconnect and compaction levers' registrations are awaited, so they
    // are listed by turn one. The mailbox setup waits on knob reads, so it
    // runs on and its tool is listed from the model's next request after it
    // registers.
    void mailboxSetup
    await Promise.all([reconnectSetup, compactionSetup])
    return next(e)
  })
}
