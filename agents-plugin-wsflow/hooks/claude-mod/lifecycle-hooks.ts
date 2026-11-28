import type { ToolCallResult } from 'claude-code'

import { drawBand } from './band'
import { drawCall, drawEmpty, drawRun, groupUnit, toolUseUnit } from './captions'
import { callArgs, commandList, statusFigures, userPrompt } from './dashboard'
import { checkWatchCall, observeRecv, resultText, STORE_PREFIX, TOOL_NAME } from './mailbox-bridge'
import type { ReadFamily } from './manual'
import { expandPreload } from './preload'
import { TOOL_NAME as RECONNECT_TOOL } from './reconnect'
import { mcpToolName, type ModRuntime, type RegisterOn } from './session-bootstrap'
import { TOOL_NAME as LEVER_TOOL } from './timing'

/**
 * Forwards a `turn.step` stream unchanged while `observe` sees each chunk and
 * the result; an observer's throw never reaches the stream, and a stream the
 * consumer closes early closes the one beneath.
 */
export async function* tapStep<C, R>(
  inner: AsyncGenerator<C, R>,
  observe: { chunk: (c: C) => void; end: (r: R) => void },
): AsyncGenerator<C, R> {
  let finished = false
  try {
    for (;;) {
      const step = await inner.next()
      if (step.done) {
        finished = true
        try {
          observe.end(step.value)
        } catch {
          // observe-only
        }
        return step.value
      }
      try {
        observe.chunk(step.value)
      } catch {
        // observe-only
      }
      yield step.value
    }
  } finally {
    if (!finished) await inner.return(undefined as never)
  }
}

/** Reads the usage and hands its figures to the feed, while the feed runs. */
export function feedStatus(rt: ModRuntime): void {
  const read = rt.dashUsage
  if (!read || !rt.dashboard.active()) return
  if (rt.dashUsageBusy) {
    rt.dashUsageAgain = true
    return
  }
  rt.dashUsageBusy = true
  void (async () => {
    try {
      do {
        rt.dashUsageAgain = false
        const figures = statusFigures(await read())
        if (rt.dashboard.active()) rt.dashboard.status(figures)
      } while (rt.dashUsageAgain && rt.dashboard.active())
    } catch (err) {
      rt.dashLog(`usage read failed: ${String(err)}`)
    } finally {
      rt.dashUsageBusy = false
    }
  })()
}

/** Reads the slash command list and hands it to the feed, while the feed runs; the feed sends it only when it changed. */
export function feedCommands(rt: ModRuntime): void {
  const read = rt.dashCommands
  if (!read || !rt.dashboard.active()) return
  const seq = ++rt.dashCommandReads
  void Promise.resolve()
    .then(read)
    .then(
      (list) => {
        if (seq === rt.dashCommandReads && rt.dashboard.active()) rt.dashboard.commands(commandList(list))
      },
      (err) => rt.dashLog(`command list read failed: ${String(err)}`),
    )
}

/**
 * A main-thread ws read's result as the model should see it: the repeat
 * `playbook_read` pointer, and a `workflow_manual` result unchanged but for
 * the adoption notice. A subagent's call, another server's tool, a refusal,
 * and an error result pass through as they are.
 */
export async function rewriteRead(
  rt: ModRuntime,
  family: ReadFamily,
  call: { tool: string; agentId?: string },
  res: ToolCallResult,
): Promise<ToolCallResult> {
  if (call.agentId !== undefined || !rt.server || call.tool !== mcpToolName(rt.server, family)) return res
  if (res.deny !== undefined || res.isError) return res
  const text = resultText(res)
  if (text === undefined) return res
  const out = await rt.manual.read(family, call.tool, call as unknown as Record<string, unknown>, text)
  return out === undefined ? res : { result: out }
}

export function registerLifecycleHooks(on: RegisterOn, rt: ModRuntime): void {
  // Playbook preload: only this plugin's skills, and only while the manual
  // feature holds the conversation's key (waited on a bounded time). A body
  // still visible in the main conversation (an earlier expansion or
  // main-thread read) is judged by the manual feature's dedupe, as a
  // main-thread playbook_read would be. An expansion then appends the manual
  // row unless an epoch copy is visible, before the text returns. A failure
  // passes the text through as the hooks beneath computed it.
  //
  // Probed live on Claude Code 2.1.314 (interactive and headless -p): a user
  // row appended here reaches the same model request as the expansion. For a
  // typed /name it lands in the opening user message ahead of the skill's
  // command rows; for the Skill tool it lands after the tool's result and
  // ahead of the skill body, at the request that follows the tool call.
  on('skill.prompt', async ($, e, next) => {
    const res = await next(e)
    const read = rt.readPlaybook
    if (!read) return res
    const repeat = async (playbook: string, body: string) => (rt.server ? rt.manual.preloaded(mcpToolName(rt.server, 'playbook_read'), playbook, body) : false)
    const deliver = async () => (rt.server ? rt.manual.deliver(mcpToolName(rt.server, 'workflow_manual')) : undefined)
    const text = await expandPreload(
      { skill: e.skill, text: res.text, pluginName: e.pluginName },
      { plugin: $.plugin.name, key: () => rt.manual.ensureKey(), read, repeat, deliver },
    )
    return text === undefined ? res : { text }
  }).catch(($, e, next) => next(e))

  // Mailbox steer: mail queued while a main-thread turn runs is appended at
  // the turn's next tool boundary, before the result returns, since a tool
  // result is always followed by a model request in the same turn; dashboard
  // messages the user promoted to steering are claimed and appended there
  // too, ahead of the mail (the watcher's toolCompleted). Only the
  // model's own main-thread calls count: the mod's own drain and slug lookup
  // pass here too, with this plugin as origin, and no request follows them.
  // A row appended at a call the person interrupted reaches the model with
  // their next prompt instead; a steered message's row is also submitted
  // again at that turn end. The steered drain waits a bounded time, so a
  // hung server never holds the tool result.
  // Registered first among the tool.call hooks, so it wraps the tools the mod
  // serves itself. It has no .catch: it fails only when the call beneath
  // does, and a skipped hook keeps what its next settled to, where a .catch
  // replaying next(e) would turn an answer a hook beneath gave into that
  // rejection.
  // The caption capture rides here too (the mod gets one unmatched hook per
  // event): wrapping the rewrite hooks below, it keeps the result the lead
  // reads.
  // The dashboard feed's tool begin and end ride here too, for the model's
  // own calls only: the mod's own calls (its drain, its lookups) are no
  // activity of the agent's.
  on('tool.call', async ($, e, next) => {
    const modelCall = next.origin.plugin === 'engine'
    const callId = (e as { tool_use_id?: string }).tool_use_id
    if (modelCall) rt.dashboard.toolBegan(e.agentId, callId, e.tool, callArgs(e as unknown as Record<string, unknown>))
    let res: Awaited<ReturnType<typeof next>>
    try {
      res = await next(e)
    } catch (err) {
      if (modelCall) rt.dashboard.toolEnded(e.agentId, callId, true)
      throw err
    }
    if (modelCall) rt.dashboard.toolEnded(e.agentId, callId, res.deny !== undefined || res.isError === true, res)
    if (e.agentId === undefined && modelCall) {
      try {
        await rt.watcher?.toolCompleted()
      } catch (err) {
        $.ui.log(`${$.plugin.name} mailbox: tool boundary flush failed: ${String(err)}`, { to: 'debug' })
      }
    }
    // Each feature checks its own knob: captions capture only while on, and
    // the band re-reads its knob after a config tune and refreshes only while on.
    try {
      rt.captions.captured(e as unknown as Record<string, unknown>, res)
    } catch (err) {
      $.ui.log(`${$.plugin.name} captions: capture failed: ${String(err)}`, { to: 'debug' })
    }
    // The band's refresh rides here too: git, and a ws read after the
    // model's todo, agenda, mailbox or config tune call.
    try {
      rt.band.toolCalled(e.tool, rt.server, next.origin.plugin === 'engine')
    } catch (err) {
      $.ui.log(`${$.plugin.name} band: tool call handling failed: ${String(err)}`, { to: 'debug' })
    }
    // The dashboard feed re-reads the usage on the band's cadence, so the
    // page's figures move mid-turn with the band's; the mod's own calls make
    // no model request. Unchanged figures are not sent again.
    if (modelCall) feedStatus(rt)
    return res
  })

  // A failure keeps the result the tool gave: next(e) replays what it settled to.
  on('tool.call', { tool: /__workflow_manual$/ }, async ($, e, next) => {
    const res = await next(e)
    return rewriteRead(rt, 'workflow_manual', e, res)
  }).catch(($, e, next) => next(e))

  on('tool.call', { tool: /__playbook_read$/ }, async ($, e, next) => {
    const res = await next(e)
    return rewriteRead(rt, 'playbook_read', e, res)
  }).catch(($, e, next) => next(e))

  on('tool.call', { tool: /__mailbox_watch$/ }, async ($, e, next) => {
    if (e.tool !== rt.toolName) return next(e)
    const checked = checkWatchCall(e.agentId, (e as { session_key?: unknown }).session_key)
    if ('deny' in checked) return { deny: checked.deny }
    const target = rt.watcher
    if (!target) return { deny: `${TOOL_NAME}: the session has not started yet.` }
    const conn = await $.mcp.connect($.plugin.name)
    if (!conn.isConnected) {
      return { deny: `${TOOL_NAME}: the ${$.plugin.name} MCP server is not connected (${conn.reason}); use the background mailbox wait instead.` }
    }
    rt.useServer(conn.server)
    const outcome = await rt.arm(target, checked.key)
    if (outcome === 'superseded') {
      return { result: `mailbox push not changed: a newer bind or a session end superseded session_key=${checked.key}` }
    }
    await $.store.set(STORE_PREFIX + (await $.session.id()), { sessionKey: checked.key })
    rt.dashboard.keyChanged()
    return { result: `mailbox push ${outcome}: session_key=${checked.key}` }
  }).catch(($, e, next) => (next.called ? next(e) : { deny: `${TOOL_NAME}: the bind hook failed; see the debug log.` }))

  // Re-arm observer for the notice path: the model's own recv (origin engine)
  // for the bound key, completed without deny or error. The mod's own drain
  // passes here too, with this plugin as origin, and is ignored.
  on('tool.call', { tool: /__mailbox_recv$/ }, async ($, e, next) => {
    const res = await next(e)
    observeRecv(
      rt.watcher,
      { tool: e.tool, originPlugin: next.origin.plugin, sessionKey: (e as { session_key?: unknown }).session_key },
      res,
      rt.recvTool,
      (text) => $.ui.log(`${$.plugin.name} mailbox: ${text}`, { to: 'debug' }),
      rt.drainLedger,
    )
    return res
  }).catch(($, e, next) =>
    // Never run recv a second time: a second call would drain (and drop) more mail.
    next.called ? { isError: true, result: undefined, text: 'mailbox recv failed' } : next(e),
  )

  on('tool.call', { tool: /__request_compaction$/ }, async ($, e, next) => {
    if (e.tool !== rt.leverTool) return next(e)
    return rt.compaction.lever(e.agentId, (e as { continue?: unknown }).continue)
  }).catch(($, e, next) => (next.called ? next(e) : { deny: `${LEVER_TOOL}: the compaction request hook failed; see the debug log.` }))

  // Served by the mod, not by the MCP server, so it stays callable after the
  // server has gone.
  on('tool.call', { tool: /__request_mcp_reconnect$/ }, async ($, e, next) => {
    if (e.tool !== rt.reconnectTool) return next(e)
    return rt.reconnect.lever(e.agentId, (e as { continue?: unknown }).continue)
  }).catch(($, e, next) => (next.called ? next(e) : { deny: `${RECONNECT_TOOL}: the reconnect request hook failed; see the debug log.` }))

  // Pushed after each main-thread turn and on rate-limit moves, so also
  // mid-turn: the feature only records a crossing then, and delivers it with a
  // fresh usage read once the main thread is idle. The plain figures cost
  // nothing, and the breakdown is read only when the feature's cache is empty
  // (session start or end, a landed compaction) or the window changed.
  // The band and the dashboard feed each read the usage afresh on every one.
  on('session.measure', async ($, e, next) => {
    const res = await next(e)
    try {
      if (rt.advisoryOn) await rt.compaction.measure(e.context, () => $.session.usage({ breakdown: 'summary' }))
    } catch (err) {
      $.ui.log(`${$.plugin.name} compaction: usage observation failed: ${String(err)}`, { to: 'debug' })
    }
    try {
      rt.band.measured()
    } catch (err) {
      $.ui.log(`${$.plugin.name} band: usage observation failed: ${String(err)}`, { to: 'debug' })
    }
    feedStatus(rt)
    return res
  })

  // The effort is known only from each model request: the band takes the
  // main loop's, with its model.
  // A main-thread request also tells the mailbox push that the steer rows
  // appended so far are read, so a turn end re-submits only unread ones.
  // The dashboard feed observes the stream while it runs, and a subagent's
  // request gives it that subagent's model and effort; off, the stream is
  // forwarded as it was.
  on('turn.step', async function* ($, e, next) {
    if (e.agentId === undefined) {
      try {
        rt.band.stepped(e.model, e.effort)
      } catch (err) {
        $.ui.log(`${$.plugin.name} band: model request handling failed: ${String(err)}`, { to: 'debug' })
      }
      try {
        rt.watcher?.requestStarted()
      } catch (err) {
        $.ui.log(`${$.plugin.name} mailbox: model request handling failed: ${String(err)}`, { to: 'debug' })
      }
    }
    if (!rt.dashboard.active()) return yield* next(e)
    const step = `${e.turnId}/${e.index}`
    rt.dashboard.stepBegan(e.agentId, step, { model: e.model, effort: e.effort })
    return yield* tapStep(next(e), {
      chunk: (c) => rt.dashboard.stepChunk(e.agentId, step, c as Parameters<typeof rt.dashboard.stepChunk>[2]),
      end: (r) => rt.dashboard.stepEnded(e.agentId, step, r),
    })
  })

  // The dashboard feed's user messages and turn origins. Observe-only: it
  // has no .catch, failing only when the prompt beneath does.
  on('prompt.submit', async ($, e, next) => {
    let user: ReturnType<typeof userPrompt>
    try {
      user = userPrompt(e, $.plugin.name)
      rt.dashboard.promptSubmitting(user?.origin, e.turnId === undefined)
    } catch {
      user = undefined
    }
    const res = await next(e)
    if (res.drop === undefined) {
      if (user) rt.dashboard.userMessage(user.text, user.origin)
      else rt.dashboard.wakeSubmitted(e, $.plugin.name)
    }
    return res
  })

  // A person-approved ask, for the dashboard feed's permission marker.
  // Observe-only: the verdict beneath is returned as it settled.
  on('tool.check', async ($, e, next) => {
    const res = await next(e)
    if (next.origin.plugin === 'engine') {
      rt.dashboard.toolChecked({ agentId: e.agentId, id: e.tool_use_id, tool: e.tool, input: e.input, approver: e.approver }, res.decision)
    }
    return res
  })

  // A subagent's label, parent, and model, for the dashboard feed's tree.
  on('agent.spawn', async ($, e, next) => {
    const res = await next(e)
    if (res.agentId !== undefined) {
      rt.dashboard.agentSpawned({ agentId: res.agentId, parentId: e.parentAgentId, description: e.description, subagentType: e.subagentType, model: res.model })
    }
    return res
  })

  // A permission dialog's notification confirms the dashboard feed's pending asks.
  on('classic.Notification', async ($, e, next) => {
    rt.dashboard.notified(e.notification_type)
    return next(e)
  })

  // A main-thread turn start also tells the compaction and reconnect
  // features, whose resume prompts yield to a turn already started, and the
  // manual feature, which sets up after `/clear` (no session.start follows
  // it) or a failed start at the first main-thread turn. Its id and start
  // time are kept for a dashboard interrupt, and the mailbox push hears of
  // it, which ends an earlier interrupt's hold on turn-end submits.
  on('turn.start', async ($, e, next) => {
    if (e.agentId === undefined) {
      rt.mainTurn = true
      rt.mainTurnId = e.turnId
      rt.mainTurnAt = Date.now()
      try {
        rt.watcher?.turnStarted()
      } catch (err) {
        $.ui.log(`${$.plugin.name} mailbox: turn start handling failed: ${String(err)}`, { to: 'debug' })
      }
    }
    rt.dashboard.turnStarted(e.agentId)
    try {
      rt.manual.turnStarted(e.agentId)
    } catch (err) {
      $.ui.log(`${$.plugin.name} manual: turn start handling failed: ${String(err)}`, { to: 'debug' })
    }
    try {
      rt.compaction.turnStarted(e.agentId)
    } catch (err) {
      $.ui.log(`${$.plugin.name} compaction: turn start handling failed: ${String(err)}`, { to: 'debug' })
    }
    try {
      rt.reconnect.turnStarted(e.agentId)
    } catch (err) {
      $.ui.log(`${$.plugin.name} mcp reconnect: turn start handling failed: ${String(err)}`, { to: 'debug' })
    }
    return next(e)
  })

  // Each feature's turn end in isolation; none waits on what it starts.
  on('turn.complete', async ($, e, next) => {
    // The mailbox's turn end runs even when a hook beneath rejects: a turn
    // flag left set would queue mail with no boundary or end to flush it,
    // and a held dashboard message would wait for a turn end that never came.
    let res: Awaited<ReturnType<typeof next>>
    try {
      res = await next(e)
    } finally {
      if (e.agentId === undefined) {
        rt.mainTurn = false
        rt.mainTurnId = undefined
        rt.mainTurnEndReason = e.reason
        try {
          rt.watcher?.turnCompleted()
        } catch (err) {
          $.ui.log(`${$.plugin.name} mailbox: turn end handling failed: ${String(err)}`, { to: 'debug' })
        }
      }
      // The feed's turn end too: a turn left open would ignore every later turn start.
      rt.dashboard.turnCompleted(e.agentId, e.answer, e.reason)
    }
    // A plugin or MCP server may have added or dropped commands during the turn.
    if (e.agentId === undefined) feedCommands(rt)
    try {
      rt.compaction.turnComplete(e.agentId, e.reason)
    } catch (err) {
      $.ui.log(`${$.plugin.name} compaction: turn end handling failed: ${String(err)}`, { to: 'debug' })
    }
    try {
      if (e.agentId === undefined) rt.band.turnCompleted()
    } catch (err) {
      $.ui.log(`${$.plugin.name} band: turn end handling failed: ${String(err)}`, { to: 'debug' })
    }
    try {
      rt.reconnect.turnComplete(e.agentId, e.reason)
    } catch (err) {
      $.ui.log(`${$.plugin.name} mcp reconnect: turn end handling failed: ${String(err)}`, { to: 'debug' })
    }
    return res
  })

  // Observes every compaction without changing it; an observer never vetoes,
  // so a failure replays what settled beneath, or lets it run. The lever's
  // own compaction (a `/compact` command) passes here like any other, so
  // this is the one landing fan-out for it too. The dashboard feed is also
  // told when the main conversation's compaction begins (a subagent's or
  // fork's, and a precompute, which installs nothing, are not shown), and a
  // landing reads the usage again: no measure follows it, and the page would
  // keep the pre-compaction context until the next one. The mailbox push
  // holds dashboard messages while that compaction runs, and releases them
  // once it settled, whichever way, after the compaction feature heard of it.
  on('session.compact', async ($, e, next) => {
    const shown = e.agentId === undefined && e.trigger !== 'precompute'
    const trigger = e.trigger === 'auto' || e.trigger === 'manual' ? e.trigger : undefined
    if (shown) rt.dashboard.compactStarted(trigger)
    const push = shown ? rt.watcher : undefined
    try {
      push?.compactStarted()
    } catch (err) {
      $.ui.log(`${$.plugin.name} mailbox: compaction start handling failed: ${String(err)}`, { to: 'debug' })
    }
    // Released in every case, a throw beneath among them: a mark left up would hold every later message.
    try {
      let res: Awaited<ReturnType<typeof next>>
      try {
        res = await next(e)
      } catch (err) {
        if (shown) rt.dashboard.compactEnded(trigger, false)
        throw err
      }
      if (shown) {
        rt.dashboard.compactEnded(trigger, res.skip === undefined)
        if (res.skip === undefined) feedStatus(rt)
      }
      try {
        rt.compaction.compacted(e.trigger, e.agentId, res)
      } catch (err) {
        $.ui.log(`${$.plugin.name} compaction: compaction observation failed: ${String(err)}`, { to: 'debug' })
      }
      try {
        rt.captions.compacted(e.trigger, e.agentId, res)
      } catch (err) {
        $.ui.log(`${$.plugin.name} captions: compaction observation failed: ${String(err)}`, { to: 'debug' })
      }
      return res
    } finally {
      try {
        push?.compactEnded()
      } catch (err) {
        $.ui.log(`${$.plugin.name} mailbox: compaction end handling failed: ${String(err)}`, { to: 'debug' })
      }
    }
  }).catch(($, e, next) => next(e))

  // Tool-call captions. Fullscreen folds runs of calls into one ToolGroup, so
  // most rows are drawn there; the main screen draws calls one by one, each
  // its own unit. A unit with no caption yet draws raw and is queued; the
  // live group, a running call and the expanded view always draw raw.
  on('ui.render', { component: 'ToolGroup' }, async ($, e, next) => {
    if (!rt.captions.isOn()) return next(e)
    const unit = groupUnit(e.props)
    if (!unit) return next(e)
    const [first] = unit.calls
    if (unit.calls.length === 1 && first) {
      const caption = rt.captions.toolCaption(first.id)
      if (caption) return drawCall($.ui.resolve(e), first, caption, e.viewport?.columns)
    } else {
      const caption = rt.captions.runCaption(unit.key)
      if (caption) return drawRun($.ui.resolve(e), unit.calls, caption, e.viewport?.columns)
    }
    rt.captions.request(unit)
    return next(e)
  })

  on('ui.render', { component: 'ToolUse' }, async ($, e, next) => {
    if (!rt.captions.isOn()) return next(e)
    const unit = toolUseUnit(e.props)
    const [call] = unit?.calls ?? []
    if (!unit || !call) return next(e)
    const caption = rt.captions.toolCaption(call.id)
    if (caption) return drawCall($.ui.resolve(e), call, caption, e.viewport?.columns)
    rt.captions.request(unit)
    return next(e)
  })

  // A captioned call's row already draws its result.
  on('ui.render', { component: 'ToolResult' }, async ($, e, next) => {
    if (!rt.captions.isOn() || e.props.isExpanded || e.props.isErrored) return next(e)
    if (!rt.captions.toolCaption(e.props.tool_use_id)) return next(e)
    return drawEmpty($.ui.resolve(e))
  })

  // The status band, drawn only while its switch reads on; a survey holds the
  // band's place first.
  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    if (e.props.hasSurvey) return next(e)
    const data = rt.band.data()
    if (!data) return next(e)
    return drawBand($.ui.resolve(e), data, e.props.bodyColumns)
  })

  // Each step ends in isolation, so a throw in one never skips another. The
  // synchronous steps run before the one awaited: should the hook's time
  // bound cut the $.store delete short, the loop is already stopped and the
  // compaction, reconnect, and manual state already reset.
  on('session.end', async ($, e, next) => {
    // Mailbox: every end reason stops the loop: after `clear` or `resume` the
    // process goes on under another session id, and a loop still bound to the
    // old key would drain its mail into an unrelated conversation; mail still
    // queued for a turn is recorded, not delivered. Compaction is not a
    // session end, so it keeps the binding.
    try {
      rt.autoKey = undefined
      rt.manualKey = undefined
      rt.mainTurn = false
      rt.mainTurnId = undefined
      rt.stopWatcher(`session.end ${e.reason}`)
    } catch (err) {
      $.ui.log(`${$.plugin.name} mailbox: stop failed: ${String(err)}`, { to: 'debug' })
    }
    // Compaction: every end reason starts the conversation's state over; the
    // next conversation baselines the latch from its first usage.
    try {
      rt.compaction.end(e.reason)
    } catch (err) {
      $.ui.log(`${$.plugin.name} compaction: reset failed: ${String(err)}`, { to: 'debug' })
    }
    // Reconnect: every end reason drops a pending request, so it never acts
    // in the next conversation after `clear` or `resume`.
    try {
      rt.reconnect.end(e.reason)
    } catch (err) {
      $.ui.log(`${$.plugin.name} mcp reconnect: reset failed: ${String(err)}`, { to: 'debug' })
    }
    // Captions: the next conversation's mirror starts empty; the captions,
    // keyed by the session's own tool_use_ids, stay.
    try {
      rt.captions.end()
    } catch (err) {
      $.ui.log(`${$.plugin.name} captions: reset failed: ${String(err)}`, { to: 'debug' })
    }
    // Band: the next conversation gets its own key, so the key's rows and
    // address go until it arrives; the switch and the figures stay.
    try {
      rt.band.end()
    } catch (err) {
      $.ui.log(`${$.plugin.name} band: reset failed: ${String(err)}`, { to: 'debug' })
    }
    // Dashboard: the next conversation starts from an empty view, sent under
    // its own key once one arrives.
    rt.dashboard.restart()
    // Manual: every end reason drops the conversation's key, so the next
    // conversation (no session.start follows `clear`) sets up again with its
    // own key at its first main-thread turn or lead skill expansion. Its
    // stored key stays, for a later resume of the ended session.
    try {
      rt.manual.end(e.reason)
    } catch (err) {
      $.ui.log(`${$.plugin.name} manual: reset failed: ${String(err)}`, { to: 'debug' })
    }
    try {
      await $.store.delete(STORE_PREFIX + e.sessionId)
    } catch {
      // A leftover entry only re-binds a reload of that ended session.
    }
    return next(e)
  })
}
