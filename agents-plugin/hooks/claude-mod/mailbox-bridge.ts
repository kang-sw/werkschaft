import type { EngineInterface, HookStream, ProcessSpawnChunk, ProcessSpawnResult, ToolCallResult } from 'claude-code'

import type { Mailbox } from './band'
import { appendOwn, submitOwn, type OwnDeliveryEdges } from './captions'
import { INBOX_DRAIN_TOOL, labelWhiteboard, parseInboxDrain, parseInterruptDrain } from './dashboard'
import type { HostedMode } from './hosted'
import type { ModRuntime } from './session-bootstrap'
import {
  createDrainLedger,
  createWatcher,
  mapWaitExit,
  parseRecvText,
  recvResultMail,
  type DrainLedger,
  type DrainMode,
  type DrainResult,
  type Watcher,
  type WatcherEdges,
  type WaitOutcome,
  type WakeKind,
} from './watcher'

export const TOOL_NAME = 'mailbox_watch'
/** The one-shot fallback's timeout; streaming waits stay attached until stopped. */
export const WAIT_TIMEOUT = '10m'
/**
 * $.store key prefix for the bound key, suffixed with the session id. $.store
 * rather than $.state: a $.state ref must spell its owning plugin as a literal,
 * which a source shared by several packages cannot. Entries are deleted at
 * session.end, so the binding lives as long as the session, like $.state.
 */
export const STORE_PREFIX = 'mailbox-watch:'

export function launcherPath(pluginRoot: string): string {
  return `${pluginRoot.replace(/[\\/]+$/, '')}/bin/ws-mcp-launcher.py`
}

/**
 * The finite `mailbox wait` argv. Without `slug` it watches only the reply-id
 * queue; `slug` (the key's own named-inbox address, see the bind's slug
 * resolution) adds that named inbox. The wait itself owner-checks the slug
 * and falls back to reply-id-only when this key does not own it.
 */
export function waitArgv(launcher: string, key: string, slug?: string, board = false, interrupt = false): string[] {
  const argv = ['python3', launcher, 'mailbox', 'wait', '--session-key', key]
  if (slug) argv.push('--slug', slug)
  // Also wake on a message held in the session's board-answer inbox (peek only).
  if (board) argv.push('--board-inbox')
  // Also wake on an interrupt entry in that inbox (peek only).
  if (interrupt) argv.push('--board-interrupt')
  return [...argv, '--timeout', WAIT_TIMEOUT, '--format', 'json']
}

/**
 * What woke a board-flagged wait that exited with an arrival, from its JSON
 * `kinds`: mail, a held board message, or both, and an interrupt entry as
 * its own outcome with whatever else woke it beside. Output that names
 * nothing reads as both, so nothing that arrived goes unhandled.
 */
export function wakeKinds(stdout: string): WaitOutcome {
  let kinds: unknown
  try {
    kinds = (JSON.parse(stdout.trim()) as { kinds?: unknown } | null)?.kinds
  } catch {
    return 'both'
  }
  const has = (k: string) => Array.isArray(kinds) && kinds.includes(k)
  const rest: WakeKind | undefined = has('mail') ? (has('board') ? 'both' : 'mail') : has('board') ? 'board' : undefined
  if (has('interrupt')) return rest === undefined ? { interrupt: true } : { interrupt: true, also: rest }
  return rest ?? 'both'
}

/** Main-loop-only guard and key validation for the bind tool. */
export function checkWatchCall(agentId: string | undefined, sessionKey: unknown): { key: string } | { deny: string } {
  if (agentId !== undefined) {
    return { deny: `${TOOL_NAME} binds the main session only; called from subagent ${agentId}.` }
  }
  const key = typeof sessionKey === 'string' ? sessionKey.trim() : ''
  if (!key) return { deny: `${TOOL_NAME}: session_key (non-empty string) is required.` }
  return { key }
}

/**
 * Classify a recv $.tool.call result: a deny is a refusal (notice path); an error result is a retryable failure.
 *
 * With the plugin's MCP server dead (probed live in an interactive session by
 * killing its stdio process; Claude Code 2.1.314) the call does not deny: it
 * rejects with `HooksError: $.tool.call: no tool named "<recv tool>" in this
 * session`, and `$.mcp.connect` answers `isConnected: false`. The drain edge
 * lets that rejection through, so the watcher's drain catch reads it as a
 * failure and backs off, staying on the drain path. A live server answers a
 * failing recv with `isError: true` and text, never a deny. A deny is only a
 * policy or hook refusal, which is why it takes the notice path.
 */
export function classifyRecv(res: ToolCallResult): DrainResult {
  if (res.deny !== undefined) return { kind: 'refused', reason: res.deny }
  if (res.isError) return { kind: 'failed', reason: res.text ?? 'recv reported an error' }
  if (typeof res.text === 'string') return { kind: 'mail', mail: parseRecvText(res.text) }
  const content = (res.result as { content?: { type: string; text?: string }[] } | undefined)?.content
  return { kind: 'mail', mail: parseRecvText(content?.find((b) => b.type === 'text')?.text) }
}

/**
 * Whether a recv tool.call is the model's own successful receive for the bound
 * key, the one completion a notice-suspended loop re-arms on. The mod's own
 * drain carries this plugin as origin; a dialog refusal may surface as either
 * a deny or an error result.
 */
export function isModelRecvCompletion(
  call: { tool: string; originPlugin: string; sessionKey: unknown },
  res: ToolCallResult,
  recvTool: string | undefined,
  boundKey: string | undefined,
): boolean {
  return (
    recvTool !== undefined &&
    call.tool === recvTool &&
    call.originPlugin === 'engine' &&
    boundKey !== undefined &&
    call.sessionKey === boundKey &&
    res.deny === undefined &&
    !res.isError
  )
}

/** The `self` object of a `lookup_peers` `format: "json"` result; undefined for a refusal, an error, or unparsable text. */
function lookupSelf(res: ToolCallResult): Record<string, unknown> | undefined {
  if (res.deny !== undefined || res.isError) return undefined
  const text =
    typeof res.text === 'string'
      ? res.text
      : (res.result as { content?: { type: string; text?: string }[] } | undefined)?.content?.find((b) => b.type === 'text')?.text
  if (!text) return undefined
  try {
    const self = (JSON.parse(text) as { self?: unknown } | null)?.self
    return self && typeof self === 'object' ? (self as Record<string, unknown>) : undefined
  } catch {
    return undefined
  }
}

const trimmed = (v: unknown) => (typeof v === 'string' && v.trim() ? v.trim() : undefined)

/**
 * The caller's own named-inbox address from a `lookup_peers` `format: "json"`
 * result (`self.address`, present only when the key owns that inbox), or
 * undefined for a refusal, an error, or no address. Never the reply id: this
 * is the watcher's slug, and a reply id names no inbox to wait on.
 */
export function selfAddress(res: ToolCallResult): string | undefined {
  return trimmed(lookupSelf(res)?.address)
}

/**
 * What the band's mailbox capsule shows from the same result: the named-inbox
 * address when the key owns one, else its reply id (`self.reply_id`, flagged
 * `reply` so the band draws it dimmer); undefined with neither or a failed read.
 */
export function bandMailbox(res: ToolCallResult): Mailbox | undefined {
  const self = lookupSelf(res)
  const address = trimmed(self?.address)
  if (address) return { id: address, reply: false }
  const replyId = trimmed(self?.reply_id)
  return replyId ? { id: replyId, reply: true } : undefined
}

/**
 * The recv observer's work after the model's recv returned: re-arm a loop
 * suspended on that key. Never throws, so a fault here cannot fail the recv
 * whose mail the model already holds.
 */
export function observeRecv(
  watcher: Pick<Watcher, 'current' | 'recvCompleted'> | undefined,
  call: { tool: string; originPlugin: string; sessionKey: unknown },
  res: ToolCallResult,
  recvTool: string | undefined,
  log: (text: string) => void,
  ledger?: Pick<DrainLedger, 'record'>,
): void {
  try {
    const boundKey = watcher?.current()
    if (isModelRecvCompletion(call, res, recvTool, boundKey)) {
      // What the model received, before the re-arm reads a buffered arrival line.
      ledger?.record(recvResultMail(resultText(res)))
      watcher?.recvCompleted(boundKey as string)
    }
  } catch (err) {
    log(`recv observer failed: ${String(err)}`)
  }
}

export function storedKey(value: unknown): string | undefined {
  const key = (value as { sessionKey?: unknown } | undefined)?.sessionKey
  return typeof key === 'string' && key.trim() ? key.trim() : undefined
}

/** A tool result's text as the model reads it: core's `text`, else its text blocks joined. */
export function resultText(res: ToolCallResult): string | undefined {
  if (typeof res.text === 'string') return res.text
  const r = res.result as unknown
  if (typeof r === 'string') return r
  const blocks = Array.isArray(r) ? r : (r as { content?: unknown } | undefined)?.content
  if (!Array.isArray(blocks)) return undefined
  const texts = blocks.flatMap((b) => (b?.type === 'text' && typeof b.text === 'string' ? [b.text as string] : []))
  return texts.length > 0 ? texts.join('\n') : undefined
}

/**
 * Consume one spawned `mailbox wait` stream; abort ends it (returning the
 * stream kills the child). Every abort listener it adds is removed when it
 * settles: the loop's signal lives as long as the binding. The arrival of a
 * wait armed with any board flag (`board`) says from its output which kind
 * woke it.
 */
export async function consumeWait(
  stream: Pick<HookStream<ProcessSpawnChunk, ProcessSpawnResult>, 'next' | 'return'>,
  signal: AbortSignal,
  debug: (text: string) => void,
  board = false,
): Promise<WaitOutcome> {
  let aborted = false
  let resolveStopped!: (v: 'stopped') => void
  const stopped = new Promise<'stopped'>((resolve) => (resolveStopped = resolve))
  const onAbort = () => {
    aborted = true
    resolveStopped('stopped')
    void stream.return(undefined as never).catch(() => {})
  }
  if (signal.aborted) {
    void stream.return(undefined as never).catch(() => {})
    return 'stopped'
  }
  signal.addEventListener('abort', onAbort, { once: true })
  try {
    const consumed = (async () => {
      let stderr = ''
      let stdout = ''
      for (;;) {
        const step = await stream.next()
        if (step.done) return { end: step.value, stderr, stdout }
        if (step.value.stream === 'stderr') stderr += step.value.text
        else if (board) stdout += step.value.text
      }
    })()
    const raced = await Promise.race([consumed, stopped])
    if (raced === 'stopped') {
      consumed.catch(() => {})
      return 'stopped'
    }
    const outcome = mapWaitExit(raced.end?.code ?? null, aborted)
    if (outcome === 'error') {
      debug(`mailbox wait exited code=${raced.end?.code} signal=${raced.end?.signal} ${raced.stderr.trim().slice(0, 300)}`)
    }
    return outcome === 'mail' && board ? wakeKinds(raced.stdout) : outcome
  } finally {
    signal.removeEventListener('abort', onAbort)
  }
}

/**
 * Keep one streaming child across wakes. The per-arm signal restarts changed
 * board flags; the binding signal also closes it while a drain or notice is
 * pending. An older CLI/daemon rejection selects one-shot for this session.
 * An arrival line buffered across a drain is checked against `ledger`, which
 * the drains record into, so it never wakes the session for mail already
 * received.
 */
export function createMailboxWait(
  spawn: (argv: string[]) => Pick<HookStream<ProcessSpawnChunk, ProcessSpawnResult>, 'next' | 'return'>,
  launcher: string,
  debug: (text: string) => void,
  ledger: DrainLedger = createDrainLedger(),
): WatcherEdges['wait'] {
  type Running = {
    argv: string
    stream: ReturnType<typeof spawn>
    text: string
    stderr: string
    seen: boolean
    rejected: boolean
    close: () => void
  }
  let running: Running | undefined
  let oneShot = false
  return async (key, slug, flags, signal, bindingSignal) => {
    if (signal.aborted || bindingSignal.aborted) return 'stopped'
    const argv = waitArgv(launcher, key, slug, flags.board, flags.interrupt)
    if (oneShot) return consumeWait(spawn(argv), signal, debug, flags.board || flags.interrupt)
    const identity = JSON.stringify(argv)
    if (running && running.argv !== identity) running.close()
    if (!running) {
      // A new child reports only mail still queued, never what a drain took.
      ledger.clear()
      const stream = spawn([...argv, '--stream'])
      const mine: Running = {
        argv: identity, stream, text: '', stderr: '', seen: false, rejected: false,
        close: () => {
          if (running === mine) running = undefined
          bindingSignal.removeEventListener('abort', mine.close)
          void stream.return(undefined as never).catch(() => {})
        },
      }
      running = mine
      bindingSignal.addEventListener('abort', mine.close, { once: true })
    }
    const mine = running
    let stop!: (value: WaitOutcome) => void
    const stopped = new Promise<WaitOutcome>((resolve) => (stop = resolve))
    const abort = () => { mine.close(); stop('stopped') }
    signal.addEventListener('abort', abort, { once: true })
    const read = async (): Promise<WaitOutcome | 'fallback'> => {
      for (;;) {
        const newline = mine.text.indexOf('\n')
        if (newline !== -1) {
          const line = mine.text.slice(0, newline)
          mine.text = mine.text.slice(newline + 1)
          try {
            const parsed = JSON.parse(line) as { kinds?: unknown }
            if (Array.isArray(parsed?.kinds) && parsed.kinds.some((k) => ['mail', 'board', 'interrupt'].includes(k))) {
              mine.seen = true
              const fresh = ledger.filter(line)
              if (fresh === undefined) {
                debug('mailbox stream: skipped an arrival a drain already received')
                continue
              }
              return wakeKinds(fresh)
            }
          } catch { /* Non-JSON usage diagnostics are not arrivals. */ }
          mine.rejected ||= /unknown (?:flag|option)|flag provided but not defined|unrecognized (?:arguments?|option)|usage:/i.test(line)
          continue
        }
        const step = await mine.stream.next()
        if (signal.aborted || bindingSignal.aborted) return 'stopped'
        if (step.done) {
          mine.close()
          const code = step.value?.code ?? null
          debug(`mailbox stream exited code=${code} ${mine.stderr.trim().slice(0, 300)}`)
          if ((!mine.seen && code !== null && code !== 0) || mine.rejected || /unknown (?:flag|option)|flag provided but not defined|unrecognized (?:arguments?|option)|usage:/i.test(mine.stderr + mine.text)) {
            oneShot = true
            return 'fallback'
          }
          return 'error'
        }
        if (step.value.stream === 'stderr') mine.stderr = (mine.stderr + step.value.text).slice(-2000)
        else mine.text += step.value.text
      }
    }
    try {
      const outcome = await Promise.race([read(), stopped])
      if (signal.aborted || bindingSignal.aborted) return 'stopped'
      return outcome === 'fallback' ? consumeWait(spawn(argv), signal, debug, flags.board || flags.interrupt) : outcome
    } catch (err) {
      mine.close()
      throw err
    } finally {
      signal.removeEventListener('abort', abort)
    }
  }
}

/** Resolve after `ms`, or early when `signal` aborts; its abort listener is removed either way. */
export function abortableSleep(
  after: (ms: number, fn: () => void) => { cancel: () => void },
  ms: number,
  signal: AbortSignal,
): Promise<void> {
  return new Promise<void>((resolve) => {
    if (signal.aborted) return resolve()
    let timer: { cancel: () => void } | undefined
    const onAbort = () => {
      timer?.cancel()
      resolve()
    }
    signal.addEventListener('abort', onAbort, { once: true })
    timer = after(ms, () => {
      signal.removeEventListener('abort', onAbort)
      resolve()
    })
  })
}

export interface MailboxSetupContext {
  label: string
  mailboxLog: (text: string) => void
  own: OwnDeliveryEdges
  callText: (name: string, tool: string, args: Record<string, unknown>) => Promise<string>
  readDrainMode: () => Promise<DrainMode>
  hostedRead: Promise<HostedMode>
  gate: Promise<boolean>
  resolved: Promise<Awaited<ReturnType<EngineInterface['mcp']['connect']>> | undefined>
  startSeq: number
  settlePush: (available: boolean) => void
}

/**
 * Session-start setup for mailbox push and board-inbox watching: handles
 * hosted-session bypass, `python3 --version` probe, slug lookup, watcher
 * creation (including board edges), `mailbox_watch` tool registration, and
 * hot-reload `$.store` restore. Never rejects; failures settle push unavailable
 * and log to debug.
 */
export async function setupMailbox($: EngineInterface, rt: ModRuntime, ctx: MailboxSetupContext): Promise<void> {
  const { label, mailboxLog, own, callText, readDrainMode, hostedRead, gate, resolved, startSeq, settlePush } = ctx
  try {
    rt.stopWatcher('session.start again')
    rt.watcher = undefined
    // Hosted: the daemon delivers mail and dashboard messages, so no
    // watcher exists to arm or re-arm (a key change binds nothing), and
    // the bind tool stays unregistered.
    // Push reads available all the same: the daemon's delivery is the push,
    // so the manual row keeps telling the model to launch no mailbox wait
    // (its own wait would race the daemon for the same mail).
    if ((await hostedRead).mode === 'hosted') {
      settlePush(true)
      mailboxLog(`hosted session: the daemon delivers input; no mailbox wait runs and ${TOOL_NAME} is not registered`)
      return
    }
    // $.process is CLI only: without it there is no wait to run, so the tool
    // stays unregistered and the agent falls back to its shell wait.
    try {
      const probe = await $.process.run(['python3', '--version'], { timeoutMs: 10_000 })
      if (probe.exitCode !== 0) throw new Error(`python3 --version exited ${probe.exitCode}`)
    } catch (err) {
      settlePush(false)
      $.ui.log(`${label}: push unavailable here (${String(err)}); ${TOOL_NAME} not registered`, { to: 'debug' })
      return
    }
    settlePush(true)
    const launcher = launcherPath($.plugin.root)
    // The watcher comes up once the drain read settles.
    const mode = await readDrainMode()
    // WS_MAILBOX is the fallback slug: a re-derived auto-minted address would
    // not match the server's, so the direct mode asks the server for the
    // key's own address (lookup_peers self.address) through the same tool
    // path its drain uses. The notice mode makes no tool calls of its own.
    const envSlug = (await $.env.get('WS_MAILBOX'))?.trim() || undefined
    // A newer start since this one began owns the mailbox. Checked after
    // the last await before the assignment: that start stopped the watcher
    // before this one existed, so one assigned now would be overwritten
    // unstopped and its wait loop run on beside the newer one.
    if (startSeq !== rt.starts) return
    rt.resolveSlug = async (key) => {
      if (mode !== 'direct' || !rt.lookupTool) return envSlug
      try {
        const res = await $.tool.call({
          tool: rt.lookupTool as `mcp__${string}__${string}`,
          session_key: key,
          scope: 'worktree',
          format: 'json',
        })
        return selfAddress(res) ?? envSlug
      } catch (err) {
        $.ui.log(`${label}: slug lookup failed: ${String(err)}`, { to: 'debug' })
        return envSlug
      }
    }
    const ledger = createDrainLedger()
    const created = createWatcher({
      mode,
      label,
      wait: createMailboxWait(
        (argv) => $.process.spawn({ argv }),
        launcher,
        (text) => $.ui.log(`${label}: ${text}`, { to: 'debug' }),
        ledger,
      ),
      drain: async (key) => {
        if (!rt.recvTool) return { kind: 'failed', reason: 'MCP server not resolved' }
        const drained = classifyRecv(await $.tool.call({ tool: rt.recvTool as `mcp__${string}__${string}`, session_key: key, format: 'json' }))
        if (drained.kind === 'mail') ledger.record(drained.mail)
        return drained
      },
      submit: async (prompts, live) => {
        rt.dashboard.mailSubmitting()
        let entered = false
        try {
          const res = await submitOwn(own, prompts, live)
          if (res.drop !== undefined) throw new Error(`prompt dropped: ${res.drop}`)
          entered = !res.busy && !res.stale
          if (entered) rt.dashboard.mailDelivered(prompts.map((p) => p.text).join('\n\n'))
          return res.busy ? 'busy' : res.stale ? 'stale' : undefined
        } finally {
          if (!entered) rt.dashboard.mailSubmitFailed()
        }
      },
      turnRunning: () => rt.mainTurn,
      append: async (prompts) => {
        await appendOwn(own, prompts)
        rt.dashboard.mailDelivered(prompts.map((p) => p.text).join('\n\n'))
      },
      recvTool: () => rt.recvTool ?? 'mailbox recv',
      sleep: (ms, signal) => abortableSleep((d, fn) => $.clock.after(d, fn), ms, signal),
      notice: (text) => $.ui.log(text),
      record: (text) => $.ui.log(text),
      log: (text) => $.ui.log(text, { to: 'debug' }),
      // Board messages: through the server's own call, so no tool.call is
      // raised and no permission is asked; submitted bare (asUser), the
      // label telling the model where the user wrote it.
      board: {
        enabled: () => rt.boardOn,
        drain: async (key) => {
          await rt.serverResolved
          if (!rt.server) throw new Error('MCP server not resolved')
          return parseInboxDrain(await callText(rt.server, INBOX_DRAIN_TOOL, { session_key: key, format: 'json' }))
        },
        // The first `shown` texts the feed already holds (an unread steer
        // row submitted again): only the rest is recorded.
        submit: async (texts, shown) => {
          const text = texts.join('\n\n')
          rt.dashboard.whiteboardSubmitting()
          let entered = false
          try {
            const res = await $.prompt.submit({ text: labelWhiteboard($.plugin.name, text), asUser: true })
            if (res.drop !== undefined) throw new Error(`prompt dropped: ${res.drop}`)
            entered = true
          } finally {
            rt.dashboard.whiteboardSubmitted(texts.slice(shown).join('\n\n'), entered)
          }
        },
        // A dropped submit's fallback row: recorded as a steer row is, or
        // the message would leave the page once its held entry clears.
        append: async (texts) => {
          const text = texts.join('\n\n')
          const res = await $.session.append({ message: { type: 'user', content: [{ type: 'text', text: labelWhiteboard($.plugin.name, text) }] } })
          if (res.deny !== undefined) throw new Error(`row refused: ${res.deny}`)
          rt.dashboard.whiteboardSteered(text)
        },
        // Promoted messages: claimed at a main-thread tool boundary and
        // appended into the running turn, as mailbox steer appends mail.
        // A steer-only drain never returns a command entry; one that did is
        // shown to the user rather than steered as text or lost.
        drainSteer: async (key) => {
          await rt.serverResolved
          if (!rt.server) throw new Error('MCP server not resolved')
          const items = parseInboxDrain(await callText(rt.server, INBOX_DRAIN_TOOL, { session_key: key, steer_only: true, format: 'json' }))
          const texts: string[] = []
          for (const item of items) {
            if (typeof item === 'string') texts.push(item)
            else $.ui.log(`${label}: a steered dashboard drain returned the command ${item.text}; it was not run`)
          }
          return texts
        },
        steer: async (texts) => {
          const text = texts.join('\n\n')
          const res = await $.session.append({ message: { type: 'user', content: [{ type: 'text', text: labelWhiteboard($.plugin.name, text) }] } })
          if (res.deny !== undefined) throw new Error(`row refused: ${res.deny}`)
          rt.dashboard.whiteboardSteered(text)
        },
        // A command entry: run as if typed, from outside any hook (the host
        // refuses a command from a hook the turn waits on, and a turn end's
        // flush starts in one), its output or refusal sent to the page.
        run: (item) =>
          new Promise<void>((resolve, reject) => {
            $.clock.after(0, () => {
              Promise.resolve()
                .then(() => $.command.run({ command: item.command.name, args: item.command.args }))
                .then(
                  (res) => {
                    const text = typeof res?.text === 'string' && res.text.trim() !== '' ? res.text : undefined
                    rt.dashboard.commandRan(item.text, text)
                    resolve()
                  },
                  (err) => {
                    rt.dashboard.commandRan(item.text, `The command did not run: ${err instanceof Error ? err.message : String(err)}`)
                    reject(err)
                  },
                )
            })
          }),
        // The page's interrupt: its entries claimed alone, never a message.
        drainInterrupt: async (key) => {
          await rt.serverResolved
          if (!rt.server) throw new Error('MCP server not resolved')
          return parseInterruptDrain(await callText(rt.server, INBOX_DRAIN_TOOL, { session_key: key, interrupt_only: true, format: 'json' }))
        },
        // The id is read now, so the abort names the turn the caller checked.
        mainTurn: () => {
          const turnId = rt.mainTurnId
          if (!rt.mainTurn || turnId === undefined) return undefined
          return { startedAt: rt.mainTurnAt, abort: () => $.turn.abort({ turnId }) }
        },
      },
      // Held board messages follow the compaction lever's resume prompt.
      continuation: () => rt.compaction.continuation(),
      // Read by the turn end below before compaction.turnComplete schedules the step; the reason carries an abort.
      leverPending: () => rt.compaction.leverPending(rt.mainTurnEndReason),
    })
    rt.watcher = created
    rt.drainLedger = ledger
    // A key the manual feature produced before the watcher existed.
    rt.bindAuto(created, mailboxLog)
    // Where the manual feature owns the key, the mod binds it (bindAuto) and
    // the lever stays unregistered: no tool, no store entry, no restore (a
    // hot reload re-binds through the manual feature's re-login).
    if (await gate) {
      mailboxLog(`push binds the conversation's key automatically; ${TOOL_NAME} not registered`)
      return
    }
    const registered = await $.tool.register({
      name: TOOL_NAME,
      description:
        `Bind ${$.plugin.name} cross-session mailbox push to this session: pass your own session_key. ` +
        'While bound, arriving mail starts a new turn even when the session is idle, so no background mailbox wait is needed. ' +
        'The same key again is a no-op; a different key rebinds. Main session only.',
      inputSchema: {
        type: 'object',
        properties: { session_key: { type: 'string', description: 'Your own session key.' } },
        required: ['session_key'],
      },
      isDeferred: false,
    })
    rt.toolName = registered.tool
    // Restore a binding a hot reload dropped, without delaying the first prompt.
    const restoreFrom = STORE_PREFIX + (await $.session.id())
    const current = () => rt.watcher === created
    void (async () => {
      const key = storedKey(await $.store.get(restoreFrom))
      if (!key || !current()) return
      const conn = await resolved
      if (!conn?.isConnected || !current()) return
      $.ui.log(`${label}: ${await rt.arm(created, key)} ${key} (restored)`, { to: 'debug' })
    })().catch((err) => $.ui.log(`${label}: restore failed: ${String(err)}`, { to: 'debug' }))
  } catch (err) {
    settlePush(false)
    $.ui.log(`${label}: setup failed: ${String(err)}`, { to: 'debug' })
  }
}
