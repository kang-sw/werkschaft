'use strict';

// Phase 2 live VRM stage recovery pill (Variant A) verification and opt-in
// side-by-side contact sheet capture against the approved mockup.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const [base, packID, mockupPath] = process.argv.slice(2);
const RID = 'alpha01';
const CAPTURE_TARGET = (process.env.WS_COMPANION_RECOVERY_CAPTURE || '').trim();

const KO = {
  stopped: '상태 머신 멈춤',
  short: '멈춤',
  retry: '재시도',
  retrying: '재시도 중…',
  transientTitle: '일시적인 부하로 자동 복구 한도를 넘었습니다.',
  permanentTitle: '스크립트 오류로 멈췄습니다. 재시도해야 다시 실행됩니다.',
};

// Endpoints this fixture does not serve (no Brain/agents, tracker or support
// catalog, no remote bridge); matches companion-state-machine-stage.browser.cjs.
const ABSENT = new Map([
  ['/favicon.ico', 404],
  ['/tracker/stores', 404],
  ['/api/companion/brain', 404],
  ['/api/companion/agents', 404],
  ['/support/choices', 404],
  ['/api/remote/sessions', 503],
]);
const absentConsole = (pathname, text) => ABSENT.has(pathname) && text.includes(String(ABSENT.get(pathname)));

function trackErrors(page, label, errors, isExpectedFault) {
  page.on('pageerror', error => errors.push(`${label} page: ${error.message}`));
  page.on('console', message => {
    if (message.type() !== 'error') return;
    const url = message.location().url || '';
    const pathname = url ? new URL(url).pathname : '';
    if (pathname && absentConsole(pathname, message.text())) return;
    if (isExpectedFault && isExpectedFault(pathname, message.text())) return;
    errors.push(`${label} console: ${url} ${message.text()}`);
  });
  page.on('response', response => {
    const pathname = new URL(response.url()).pathname;
    if (response.status() < 400) return;
    if (ABSENT.get(pathname) === response.status()) return;
    if (isExpectedFault && isExpectedFault(pathname, String(response.status()))) return;
    errors.push(`${label} HTTP ${response.status()} ${pathname}`);
  });
}

async function openAndActivate(page) {
  await page.goto(`${base}/s/${RID}`);
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await page.evaluate(pack => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { enabled: true, director: 'rules', pack, preset: '' },
  })), packID);
  await page.waitForFunction(pack => {
    const st = window.WsCompanion?.debugStage?.();
    return st?.pack === pack && st.renderer === 'vrm' && st.vrm?.loaded && st.vrm.framesRendered >= 2;
  }, packID);
}

async function waitFrames(page, delta) {
  const start = await page.evaluate(() => window.WsCompanion?.debugStage?.()?.vrm?.framesRendered || 0);
  await page.waitForFunction(target => (window.WsCompanion?.debugStage?.()?.vrm?.framesRendered || 0) >= target, start + delta);
}

async function sendScriptBroadcast(page, etag) {
  await page.evaluate(({ packId, nextEtag }) => {
    const ch = new BroadcastChannel(window.WsCompanion.stateMachine.CHANNEL);
    ch.postMessage({ type: 'script', packId, etag: nextEtag });
    ch.close();
  }, { packId: packID, nextEtag: etag });
}

async function readRecoveryDom(page) {
  return page.evaluate(() => {
    const slot = document.querySelector('.ws-companion-recovery-slot');
    const pill = document.querySelector('.ws-companion-recovery');
    const full = document.querySelector('.ws-companion-recovery-label-full');
    const short = document.querySelector('.ws-companion-recovery-label-short');
    const busy = document.querySelector('.ws-companion-recovery-label-busy');
    const retry = document.querySelector('.ws-companion-recovery-retry');
    const dot = document.querySelector('.ws-companion-recovery-dot');
    const railSlot = document.getElementById('rail-companion-slot');
    const gear = document.querySelector('.ws-companion-dock .ws-companion-gear:not(.ws-companion-remote)');
    const remote = document.querySelector('.ws-companion-dock .ws-companion-remote');
    const unread = document.querySelector('.ws-companion-unread-pop');
    const restore = document.querySelector('.ws-companion-restore-btn');
    const box = el => {
      if (!el) return null;
      const r = el.getBoundingClientRect();
      return { left: r.left, top: r.top, right: r.right, bottom: r.bottom, width: r.width, height: r.height };
    };
    const cs = el => (el ? getComputedStyle(el) : null);
    return {
      lang: document.documentElement.lang,
      recoveryState: window.WsCompanion?.stateMachine?.recoveryState?.() || '',
      smStatus: window.WsCompanion?.stateMachine?.status?.() || null,
      updateActive: window.WsCompanion?.stateMachine?.isUpdateActive?.() === true,
      attachment: window.WsCompanion?.stateMachine?.diagnostics?.()?.attachment || null,
      stage: (() => {
        const s = window.WsCompanion?.debugStage?.();
        return s ? {
          size: s.size,
          vrmHeight: s.vrmHeight,
          characterHidden: s.characterHidden,
          vrmRailVisible: s.vrmRailVisible,
          hitBox: s.hitBox,
          unread: s.unread,
          expression: s.vrm?.expression || '',
        } : null;
      })(),
      slot: slot ? {
        hidden: slot.hidden,
        mode: slot.dataset.mode || '',
        pointerEvents: cs(slot).pointerEvents,
        rect: box(slot),
      } : null,
      pill: pill ? {
        hidden: pill.hidden,
        state: pill.dataset.state || '',
        title: pill.title,
        busy: pill.classList.contains('busy'),
        leaving: pill.classList.contains('leaving'),
        pointerEvents: cs(pill).pointerEvents,
        borderRadius: cs(pill).borderRadius,
        backdropFilter: cs(pill).backdropFilter || cs(pill).webkitBackdropFilter || '',
        rect: box(pill),
      } : null,
      dot: dot ? { rect: box(dot) } : null,
      labels: {
        full: full ? { hidden: full.hidden, display: cs(full).display, text: full.textContent } : null,
        short: short ? { hidden: short.hidden, display: cs(short).display, text: short.textContent } : null,
        busy: busy ? { hidden: busy.hidden, display: cs(busy).display, text: busy.textContent } : null,
      },
      retry: retry ? {
        hidden: retry.hidden,
        disabled: retry.disabled,
        text: retry.textContent,
        pointerEvents: cs(retry).pointerEvents,
        backgroundColor: cs(retry).backgroundColor,
        rect: box(retry),
      } : null,
      railSlotRect: box(railSlot),
      gear: gear ? { hidden: gear.hidden, opacity: Number(cs(gear).opacity), rect: box(gear) } : null,
      remote: remote ? { hidden: remote.hidden, opacity: Number(cs(remote).opacity), rect: box(remote) } : null,
      unread: unread ? {
        hidden: unread.hidden,
        text: unread.querySelector('.ws-companion-unread-pop-num')?.textContent || '',
        rect: box(unread),
      } : null,
      restore: restore ? { hidden: restore.hidden } : null,
    };
  });
}

// --- Frontend dump companion contract (Phase 3) ---
// Drives the REAL collector loaded on this shell page (window.WsDumpCollect:
// companionOf + collectAll) against the mounted stage, and captures the live
// sources synchronously right after companionOf so mixerSeq / conductor /
// history / rig values can be compared 1:1 with no await in between.
const DUMP_HISTORY_KINDS = new Set(['fault', 'fallback', 'timer', 'visibility', 'reset', '[redacted]']);
const DUMP_HISTORY_TARGETS = new Set(['primary', 'default', 'fallback', 'static', 'none', '[redacted]']);
const DUMP_HISTORY_REASONS = new Set(['none', 'unknown', 'host-fallback', 'host-strike', 'load-failure', 'fetch-failure', 'execution-failure', 'script-requested-fallback', 'conductor-requested-fallback', 'recovery-window-exhausted', '[redacted]']);
const DUMP_HISTORY_ACTIONS = new Set(['static', 'fallback', 'handoff', 'arm', 'fire', 'cancel', 'retry', 'reset', 'interrupt', 'auto-wake', '[redacted]']);
const DUMP_HISTORY_HOST_REASONS = new Set(['bridge-timeout', 'worker-start-timeout', 'init-timeout', 'hard-stall', 'call-timeout', 'self-budget', 'handler-throw', 'protocol-no-duration', 'protocol-error', 'invalid-intent', 'invalid-mixer-state', 'script-oversize', 'bridge-hello-failed', 'worker-ready-failed', '[redacted]']);

async function collectCompanionDump(page) {
  return page.evaluate(async () => {
    if (typeof window.WsDumpCollect?.companionOf !== 'function' || typeof window.WsDumpCollect?.collectAll !== 'function') {
      throw new Error('real WsDumpCollect collector is not loaded on the shell page');
    }
    const sm = window.WsCompanion.stateMachine;
    const companion = window.WsDumpCollect.companionOf(window);
    const stage = window.WsCompanion.debugStage?.() || null;
    const vrm = stage?.vrm || null;
    // Synchronous adjacency with companionOf above: no mixer apply, ack or
    // history append can interleave inside this single task.
    const liveRec = (() => { try { return sm?.recoverySnapshot?.() || null; } catch { return null; } })();
    const live = {
      mixerSeq: stage?.stage?.mixerSeq ?? null,
      framesRendered: vrm?.framesRendered ?? null,
      activeClipSchema: vrm?.activeClip?.schema ?? null,
      activeSentinel: typeof vrm?.activeSentinel === 'string' ? vrm.activeSentinel.length > 0 : null,
      pose: typeof vrm?.pose === 'string' ? vrm.pose : null,
      gesture: typeof vrm?.gesture === 'string' ? vrm.gesture : null,
      expression: typeof vrm?.expression === 'string' ? vrm.expression : null,
      conductor: liveRec?.conductor ?? null,
      history: liveRec?.history ?? null,
    };
    const collected = await window.WsDumpCollect.collectAll(window, { healthMs: 0 });
    const files = {};
    for (const f of collected.files) files[f.name] = f.data;
    return { companion, live, files, summarySchema: collected.summary?.schema ?? null };
  });
}

function assertCompanionDump(collected, label, expect = {}) {
  const { companion, live, files, summarySchema } = collected;
  assert.equal(summarySchema, 'werkschaft.frontend-dump.v1', label + ': dump schema stays v1');
  const frames = JSON.parse(files['frames.json']);
  const keyElements = frames.shell.keyElements;
  assert.equal(keyElements['#companion-stage'], undefined, label + ': stale #companion-stage selector is gone');
  assert.equal(keyElements['.ws-companion']?.found, true, label + ': frames.json shell keyElements resolves .ws-companion on the mounted stage');
  assert.equal(keyElements['#rail-companion-slot']?.found, true, label + ': frames.json shell keyElements resolves #rail-companion-slot');
  const summary = JSON.parse(files['summary.json']);
  assert.equal(summary.schema, 'werkschaft.frontend-dump.v1', label + ': summary.json schema stays v1');
  const embedded = summary.companion;
  assert.ok(companion && typeof companion === 'object' && !companion.error, label + ': companion snapshot is present, not the unavailable marker');
  assert.deepEqual(Object.keys(companion).sort(), ['conductor', 'diagnostics', 'history', 'rig', 'stage', 'status', 'updateActive'], label + ': companion snapshot is the closed whitelist shape');
  assert.ok(embedded && typeof embedded === 'object' && !embedded.error, label + ': summary.json embeds the companion snapshot');
  const embeddedJson = JSON.stringify({ companion: embedded });
  assert.ok(Buffer.byteLength(embeddedJson, 'utf8') < 10000, label + ': companion snapshot stays under the 10 KB budget');
  assert.ok(!embeddedJson.includes(packID), label + ': pack id never leaks into the companion dump');
  assert.ok(!embeddedJson.includes('ws-companion-clip/v2'), label + ': raw v2 schema string is mapped, never dumped verbatim');
  assert.equal(companion.status.packId, '[redacted]', label + ': status pack id is redacted');
  assert.equal(companion.diagnostics.attachment.packId, '[redacted]', label + ': attachment pack id is redacted');
  assert.equal(companion.diagnostics.attachment.recoveryWindowMax, 12, label + ': attachment recoveryWindowMax is the raised rolling cap');
  assert.ok(Number.isSafeInteger(companion.diagnostics.attachment.recoveryWindowUsed) && companion.diagnostics.attachment.recoveryWindowUsed >= 0, label + ': attachment recoveryWindowUsed is a safe count');
  assert.equal(typeof companion.diagnostics.attachment.autoWakePending, 'boolean', label + ': attachment autoWakePending is boolean');

  const stageSection = companion.stage;
  assert.ok(stageSection && typeof stageSection === 'object', label + ': stage section present');
  assert.deepEqual(Object.keys(stageSection).sort(), ['frameActive', 'hasBaseClip', 'hasMixerState', 'idleTimerActive', 'lastVrmRenderAgeMs', 'lastVrmRenderAt', 'leaseActive', 'mixerSeq'], label + ': stage section is the whitelisted shape');
  for (const field of ['frameActive', 'idleTimerActive', 'leaseActive', 'hasMixerState', 'hasBaseClip']) {
    assert.equal(typeof stageSection[field], 'boolean', label + ': stage.' + field + ' is boolean');
  }
  assert.ok(Number.isSafeInteger(stageSection.mixerSeq) && stageSection.mixerSeq >= 0, label + ': stage.mixerSeq is a safe count');
  assert.equal(stageSection.mixerSeq, live.mixerSeq, label + ': stage.mixerSeq matches the live stage mixerSeq');
  assert.ok(stageSection.lastVrmRenderAt === null || Number.isFinite(stageSection.lastVrmRenderAt), label + ': stage.lastVrmRenderAt is finite or null');
  assert.ok(stageSection.lastVrmRenderAgeMs === null || (Number.isFinite(stageSection.lastVrmRenderAgeMs) && stageSection.lastVrmRenderAgeMs >= 0), label + ': stage.lastVrmRenderAgeMs is a bounded age or null');
  if (expect.hasMixerState !== undefined) assert.equal(stageSection.hasMixerState, expect.hasMixerState, label + ': stage.hasMixerState');
  if (expect.hasBaseClip !== undefined) assert.equal(stageSection.hasBaseClip, expect.hasBaseClip, label + ': stage.hasBaseClip');

  const rig = companion.rig;
  assert.ok(rig && typeof rig === 'object', label + ': rig section present');
  assert.deepEqual(Object.keys(rig).sort(), ['activeClip', 'contextLost', 'expression', 'framesRendered', 'gesture', 'layers', 'mixer', 'mixerFault', 'paused', 'pose'], label + ': rig section is the whitelisted shape');
  // authored() yields a string ("[redacted]" or "") for present values and
  // null for absent ones; it never copies the live value through.
  for (const field of ['pose', 'gesture', 'expression']) assert.ok(rig[field] === null || typeof rig[field] === 'string', label + ': rig.' + field + ' is a redacted string or null');
  for (const field of ['pose', 'gesture', 'expression']) {
    const liveValue = live[field];
    if (typeof liveValue === 'string' && liveValue.length > 0) {
      // Exact-field equality only: a whole-blob substring check would
      // false-positive on authored values that coincide with closed codes
      // (e.g. live expression "idle" vs the status enum "idle").
      assert.equal(rig[field], '[redacted]', label + ': live ' + field + ' string is redacted, not dumped');
    }
  }
  assert.ok(rig.activeClip === null || typeof rig.activeClip === 'object', label + ': rig.activeClip is null or an object');
  assert.ok(Array.isArray(rig.layers) && rig.layers.length <= 16, label + ': rig.layers bounded at 16');
  assert.ok(Number.isSafeInteger(rig.framesRendered) && rig.framesRendered >= live.framesRendered, label + ': rig.framesRendered is a safe count at least the live value');
  assert.equal(typeof rig.contextLost, 'boolean', label + ': rig.contextLost is boolean');
  assert.equal(typeof rig.paused, 'boolean', label + ': rig.paused is boolean');
  assert.ok(rig.mixerFault === null || (typeof rig.mixerFault === 'object' && (rig.mixerFault.atMs === null || (Number.isFinite(rig.mixerFault.atMs) && rig.mixerFault.atMs >= 0))), label + ': rig.mixerFault bounded to its timestamp');
  assert.deepEqual(Object.keys(rig.mixer).sort(), ['base', 'isSentinel', 'overlays', 'schema'], label + ': rig.mixer is the whitelisted layered-mixer shape');
  const wantMixerSchema = live.activeClipSchema === 'ws-companion-clip/v2' ? 'clip-v2' : null;
  assert.equal(rig.mixer.schema, wantMixerSchema, label + ': rig.mixer.schema maps live ws-companion-clip/v2 to clip-v2 (live=' + String(live.activeClipSchema) + ')');
  assert.equal(typeof rig.mixer.isSentinel, 'boolean', label + ': rig.mixer.isSentinel is boolean');
  if (live.activeSentinel !== null) assert.equal(rig.mixer.isSentinel, live.activeSentinel, label + ': rig.mixer.isSentinel matches the live sentinel flag');
  assert.ok(rig.mixer.base === null || rig.mixer.base.id === 'base', label + ': rig.mixer.base is the base lane or null');
  assert.ok(Array.isArray(rig.mixer.overlays) && rig.mixer.overlays.length <= 16, label + ': rig.mixer.overlays bounded at 16');

  const conductor = companion.conductor;
  assert.ok(live.conductor && typeof live.conductor === 'object', label + ': live conductor snapshot exists');
  assert.ok(conductor && typeof conductor === 'object' && !conductor.error, label + ': conductor section present');
  assert.deepEqual(Object.keys(conductor).sort(), ['generationId', 'inflight', 'lastAckAgeMs', 'paused', 'pendingAck', 'pendingUpdatesCount', 'startupBudgetMs', 'strikes'], label + ': conductor section is the whitelisted shape');
  assert.equal(conductor.generationId, live.conductor.generationId, label + ': conductor.generationId matches the live conductor generation');
  assert.ok(Number.isSafeInteger(conductor.strikes) && conductor.strikes >= 0, label + ': conductor.strikes is a safe count');
  assert.ok(Number.isSafeInteger(conductor.pendingUpdatesCount) && conductor.pendingUpdatesCount >= 0, label + ': conductor.pendingUpdatesCount is a safe count');
  for (const field of ['paused', 'inflight', 'pendingAck']) assert.equal(typeof conductor[field], 'boolean', label + ': conductor.' + field + ' is boolean');
  assert.ok(conductor.lastAckAgeMs === null || (Number.isFinite(conductor.lastAckAgeMs) && conductor.lastAckAgeMs >= 0), label + ': conductor.lastAckAgeMs bounded or null');
  assert.ok(conductor.startupBudgetMs === null || (Number.isSafeInteger(conductor.startupBudgetMs) && conductor.startupBudgetMs >= 2000 && conductor.startupBudgetMs <= 5000), label + ': conductor.startupBudgetMs within the adaptive 2000..5000ms band');

  assert.ok(Array.isArray(live.history), label + ': live history exists');
  assert.ok(Array.isArray(companion.history) && companion.history.length <= 16, label + ': history bounded at 16 entries');
  assert.equal(companion.history.length, live.history.length, label + ': history length matches the live recovery ring');
  for (const [idx, entry] of companion.history.entries()) {
    const keys = Object.keys(entry).sort();
    const baseKeys = ['action', 'atMs', 'kind', 'reason', 'recoverable', 'recoveryCount', 'target'];
    assert.deepEqual(keys, 'hostReason' in entry ? [...baseKeys, 'hostReason'].sort() : baseKeys, label + ': history entry is the whitelisted shape (hostReason optional, host-origin only)');
    if ('hostReason' in entry) {
      assert.ok(DUMP_HISTORY_HOST_REASONS.has(entry.hostReason), label + ': history.hostReason is a closed code');
      assert.equal(entry.hostReason, live.history[idx]?.hostReason, label + ': history.hostReason matches the live closed code');
    } else {
      assert.equal(live.history[idx]?.hostReason, undefined, label + ': absent hostReason stays absent in the dump');
    }
    assert.ok(entry.atMs === null || (Number.isFinite(entry.atMs) && entry.atMs >= 0), label + ': history.atMs bounded or null');
    assert.ok(DUMP_HISTORY_KINDS.has(entry.kind), label + ': history.kind is a closed code');
    assert.ok(DUMP_HISTORY_TARGETS.has(entry.target), label + ': history.target is a closed code');
    assert.ok(DUMP_HISTORY_REASONS.has(entry.reason), label + ': history.reason is a closed code');
    assert.ok(DUMP_HISTORY_ACTIONS.has(entry.action), label + ': history.action is a closed code');
    assert.equal(typeof entry.recoverable, 'boolean', label + ': history.recoverable is boolean');
    assert.ok(Number.isSafeInteger(entry.recoveryCount) && entry.recoveryCount >= 0, label + ': history.recoveryCount is a safe count');
  }
  console.log(label + ': dump companion verified (mixerSeq=' + stageSection.mixerSeq + ', generationId=' + conductor.generationId + ', history=' + companion.history.length + ', liveClipSchema=' + String(live.activeClipSchema) + ', mixerSchema=' + String(rig.mixer.schema) + ', companionBytes=' + Buffer.byteLength(embeddedJson, 'utf8') + ')');
  return companion;
}

function rectsOverlap(a, b, margin = 0) {
  if (!a || !b || a.width <= 0 || a.height <= 0 || b.width <= 0 || b.height <= 0) return false;
  return a.left < b.right + margin && a.right + margin > b.left
    && a.top < b.bottom + margin && a.bottom + margin > b.top;
}

// Drive a page into real transient rolling-cap exhaustion (locked state) using
// HTTP 503 on both script endpoints. Under the single-charge policy a script
// broadcast alone never charges the rolling window: only a scheduled recovery
// timer fire does (once per actual restart attempt), and the primary->default
// safety handoff charges nothing. So this walks 12 real timer fires: after
// each completed charge (observed causally via recoveryWindowUsed) a fresh
// script revision resets only the backoff index (scriptChanged sets
// recoveryCount = 0), which keeps every following backoff at the first 1s
// step instead of waiting out the 1s/4s/15s/60s ladder. The 12th charge fills
// the 12-per-10m window; the restart then cannot schedule, locks, and arms
// the dedicated auto-wake timer.
// Returns the snapshot observed during the first silent auto-recovery window.
async function driveToExhaustedTransient(page, prefix, allowState) {
  const RECOVERY_WINDOW_MAX = 12;
  const packUrlPattern = `**/api/companion/packs/${packID}/state-machine*`;
  const defaultUrlPattern = '**/api/companion/default-pack/state-machine*';
  allowState.allow503 = true;
  await page.route(packUrlPattern, route => route.fulfill({ status: 503, contentType: 'text/plain', body: 'transient pack fetch failure' }));
  await page.route(defaultUrlPattern, route => route.fulfill({ status: 503, contentType: 'text/plain', body: 'transient default fetch failure' }));

  // Step 1: enter silent auto-recovery (static fallback with pending retry timer).
  // No charge has been spent yet: the timer fire is what charges.
  await sendScriptBroadcast(page, `${prefix}-1`);
  await page.waitForFunction(() => {
    const att = window.WsCompanion?.stateMachine?.diagnostics?.()?.attachment;
    return !!(att && att.mode === 'static' && att.defaultFailed && att.recoveryPending && att.autoWakePending !== true);
  });
  const silentSnap = await readRecoveryDom(page);

  // Steps 2..12: wait for each real 1s-backoff timer fire to complete its
  // charge, then reset the backoff index with a script revision (never the
  // rolling window) so the next backoff is again the first 1s step.
  for (let charge = 1; charge < RECOVERY_WINDOW_MAX; charge++) {
    await page.waitForFunction(want => {
      const att = window.WsCompanion?.stateMachine?.diagnostics?.()?.attachment;
      return !!att && att.recoveryWindowUsed >= want;
    }, charge);
    await sendScriptBroadcast(page, `${prefix}-reset-${charge}`);
  }
  await page.waitForFunction(max => {
    const sm = window.WsCompanion?.stateMachine;
    const att = sm?.diagnostics?.()?.attachment;
    return sm?.recoveryState?.() === 'locked'
      && !!att && att.recoveryWindowUsed >= max && att.autoWakePending === true;
  }, RECOVERY_WINDOW_MAX);
  return { packUrlPattern, defaultUrlPattern, silentSnap };
}

async function captureDockedLive(page, widthPx) {
  const box = await page.evaluate(w => {
    const slot = document.getElementById('rail-companion-slot').getBoundingClientRect();
    const pill = document.querySelector('.ws-companion-recovery').getBoundingClientRect();
    const top = Math.max(0, Math.round(slot.top - 56));
    const right = Math.max(Math.round(slot.left + w), Math.ceil(pill.right) + 8);
    return {
      x: Math.max(0, Math.round(slot.left)),
      y: top,
      width: Math.min(window.innerWidth - Math.max(0, Math.round(slot.left)), right - Math.max(0, Math.round(slot.left))),
      height: Math.min(window.innerHeight - top, Math.round(slot.bottom) - top + 6),
    };
  }, widthPx);
  return page.screenshot({ clip: box });
}

async function captureFloatingLive(page) {
  const box = await page.evaluate(() => {
    const st = window.WsCompanion.debugStage();
    const hb = st.hitBox;
    const pill = document.querySelector('.ws-companion-recovery').getBoundingClientRect();
    const left = Math.max(0, Math.floor(Math.min(hb.x, pill.left) - 36));
    const top = Math.max(0, Math.floor(hb.y - 28));
    const right = Math.min(window.innerWidth, Math.ceil(Math.max(hb.x + hb.width, pill.right) + 36));
    const bottom = Math.min(window.innerHeight, Math.ceil(Math.max(hb.y + hb.height, pill.bottom) + 28));
    return { x: left, y: top, width: right - left, height: bottom - top };
  });
  return page.screenshot({ clip: box });
}

async function captureMockupScenes(browser) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 960 }, colorScheme: 'dark', locale: 'ko-KR' });
  applyDefaultTimeouts(ctx);
  try {
    const page = await ctx.newPage();
    applyDefaultTimeouts(page);
    await page.goto(pathToFileURL(mockupPath).href);
    await page.locator('.seg[data-key="variant"] button[data-v="a"]').click();
    await page.locator('#ctl').check();
    await page.locator('#unread').check();
    await page.locator('.variant .rail').waitFor({ state: 'visible' });

    const out = new Map();
    for (const w of [220, 230, 231, 240]) {
      if (w === 220 || w === 240) {
        await page.locator(`.seg[data-key="width"] button[data-v="${w}"]`).click();
      } else {
        await page.evaluate(nextW => {
          const rail = document.querySelector('.variant .rail');
          if (rail) rail.style.setProperty('--rail-w', `${nextW}px`);
        }, w);
      }
      await page.waitForFunction(wantW => {
        const slot = document.querySelector('.variant .slot');
        const pill = document.querySelector('.variant .slot .pill');
        if (!slot || !pill) return false;
        const expectedPillW = wantW <= 230 ? 140 : 178;
        return Math.round(slot.getBoundingClientRect().width) === wantW
          && Math.round(pill.getBoundingClientRect().width) === expectedPillW;
      }, w);
      const clip = await page.evaluate(() => {
        const rail = document.querySelector('.variant .rail').getBoundingClientRect();
        const slot = document.querySelector('.variant .slot').getBoundingClientRect();
        const pill = document.querySelector('.variant .slot .pill').getBoundingClientRect();
        const top = Math.max(Math.round(rail.top), Math.round(slot.top - 56));
        const right = Math.max(Math.round(rail.right), Math.ceil(pill.right) + 8);
        return {
          x: Math.round(rail.left),
          y: top,
          width: right - Math.round(rail.left),
          height: Math.round(rail.bottom) - top + 4,
        };
      });
      out.set(`docked-${w}`, await page.screenshot({ clip }));
    }

    const floatClip = await page.evaluate(() => {
      const cv = document.querySelector('.variant .float-scene .canvas').getBoundingClientRect();
      const fl = document.querySelector('.variant .float-scene .floater').getBoundingClientRect();
      const left = Math.max(Math.round(cv.left), Math.floor(fl.left - 36));
      const top = Math.max(Math.round(cv.top), Math.floor(fl.top - 28));
      const right = Math.min(Math.round(cv.right), Math.ceil(fl.right + 36));
      const bottom = Math.min(Math.round(cv.bottom), Math.ceil(fl.bottom + 32));
      return { x: left, y: top, width: right - left, height: bottom - top };
    });
    out.set('floating', await page.screenshot({ clip: floatClip }));
    return out;
  } finally {
    await ctx.close();
  }
}

async function buildContactSheet(browser, scenes, mockupShots) {
  const isPng = CAPTURE_TARGET.toLowerCase().endsWith('.png');
  const outDir = isPng ? path.dirname(CAPTURE_TARGET) : CAPTURE_TARGET;
  const sheetPath = isPng ? CAPTURE_TARGET : path.join(outDir, 'contact-sheet-live-vs-mockup.png');
  fs.mkdirSync(outDir, { recursive: true });

  for (const scene of scenes) {
    fs.writeFileSync(path.join(outDir, `live-${scene.id}.png`), scene.liveBuf);
    const mockBuf = mockupShots.get(scene.id);
    if (mockBuf) fs.writeFileSync(path.join(outDir, `mockup-${scene.id}.png`), mockBuf);
  }

  const rowsHtml = scenes.map(scene => {
    const liveSrc = `data:image/png;base64,${scene.liveBuf.toString('base64')}`;
    const mockSrc = `data:image/png;base64,${mockupShots.get(scene.id).toString('base64')}`;
    return `
      <section class="row">
        <header class="row-head">
          <strong>${scene.title}</strong>
          <span>${scene.meta}</span>
        </header>
        <div class="pair">
          <figure>
            <figcaption>Live Mounted VRM Stage (KO)</figcaption>
            <img src="${liveSrc}" alt="Live ${scene.id}">
          </figure>
          <figure>
            <figcaption>Approved Mockup Variant A (KO)</figcaption>
            <img src="${mockSrc}" alt="Mockup ${scene.id}">
          </figure>
        </div>
      </section>
    `;
  }).join('\n');

  const html = `<!DOCTYPE html>
<html lang="ko">
<head>
<meta charset="utf-8">
<style>
  * { box-sizing: border-box; }
  body { margin: 0; padding: 20px; background: #101216; color: #e7e7e4; font: 13px/1.45 system-ui, -apple-system, "Noto Sans KR", sans-serif; }
  h1 { margin: 0 0 4px; font-size: 17px; }
  .sub { margin: 0 0 16px; color: #a2a6ad; font-size: 12px; }
  .rows { display: flex; flex-direction: column; gap: 16px; }
  .row { background: #1a1c21; border-radius: 12px; padding: 12px 14px; box-shadow: 0 2px 10px rgb(0 0 0 / .4); }
  .row-head { display: flex; justify-content: space-between; align-items: baseline; gap: 12px; margin-bottom: 10px; }
  .row-head strong { font-size: 14px; }
  .row-head span { color: #a2a6ad; font-size: 12px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
  .pair { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; align-items: start; }
  figure { margin: 0; padding: 10px; background: #13151a; border-radius: 10px; }
  figcaption { margin: 0 0 8px; font-size: 11.5px; font-weight: 700; color: #c7cbd3; }
  img { display: block; max-width: 100%; height: auto; border-radius: 6px; border: 1px solid rgb(255 255 255 / .08); }
</style>
</head>
<body>
  <h1>Companion Recovery Pill — Live KO vs Approved Variant A Mockup</h1>
  <p class="sub">Five scenes: docked 220 / 230 / 231 / 240 px (hover gear+remote controls &amp; unread bubble visible) + floating roam mode</p>
  <div class="rows">${rowsHtml}</div>
</body>
</html>`;

  const ctx = await browser.newContext({ viewport: { width: 1120, height: 900 }, colorScheme: 'dark', locale: 'ko-KR' });
  applyDefaultTimeouts(ctx);
  try {
    const page = await ctx.newPage();
    applyDefaultTimeouts(page);
    await page.setContent(html, { waitUntil: 'load' });
    await page.screenshot({ path: sheetPath, fullPage: true });
    return path.resolve(sheetPath);
  } finally {
    await ctx.close();
  }
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'],
  });
  const errors = [];
  const allowA = { allow503: false };
  const allowB = { allow503: false };
  const isExpectedFault = allow => (pathname, text) => {
    const isPackScript = pathname === `/api/companion/packs/${packID}/state-machine`;
    const isDefaultScript = pathname === '/api/companion/default-pack/state-machine';
    // fetchScript intentionally follows HTTP 409 X-Companion-Current-Rev after
    // our synthetic script-etag reload broadcasts.
    if (isPackScript && text.includes('409')) return true;
    if (!allow.allow503) return false;
    return (isPackScript || isDefaultScript) && text.includes('503');
  };

  try {
    const context = await browser.newContext({
      viewport: { width: 1680, height: 960 },
      colorScheme: 'dark',
      locale: 'ko-KR',
      extraHTTPHeaders: { 'Accept-Language': 'ko-KR,ko;q=0.9' },
    });
    applyDefaultTimeouts(context);
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });

    const pageA = await context.newPage();
    applyDefaultTimeouts(pageA);
    trackErrors(pageA, 'StageA', errors, isExpectedFault(allowA));

    // --- 1. Healthy state: active update pack, pill completely hidden ---
    await openAndActivate(pageA);
    await pageA.waitForFunction(() => window.WsCompanion?.stateMachine?.status?.()?.status === 'active'
      && window.WsCompanion?.stateMachine?.isUpdateActive?.() === true
      && window.WsCompanion?.debugStage?.()?.vrm?.expression === 'happy');
    const healthy = await readRecoveryDom(pageA);
    assert.equal(healthy.lang, 'ko', 'fixture renders Korean locale');
    assert.equal(healthy.recoveryState, '', 'healthy state has empty recoveryState');
    assert.equal(healthy.slot.hidden, true, 'healthy: recovery slot hidden');
    assert.equal(healthy.pill.hidden, true, 'healthy: recovery pill hidden');
    assert.equal(healthy.labels.full.text, KO.stopped, 'Korean full label');
    assert.equal(healthy.labels.short.text, KO.short, 'Korean short label');
    assert.equal(healthy.labels.busy.text, KO.retrying, 'Korean retrying label');
    assert.equal(healthy.retry.text, KO.retry, 'Korean retry button');
    console.log('1. healthy state & KO strings verified');
    const healthyDump = assertCompanionDump(await collectCompanionDump(pageA), 'healthy mounted dump', { hasMixerState: true, hasBaseClip: true });
    assert.ok(healthyDump.stage.mixerSeq > 0, 'healthy dump carries a live mixerSeq');
    assert.ok(healthyDump.rig.framesRendered > 0, 'healthy dump carries live rig frames');
    assert.equal(healthyDump.updateActive, true, 'healthy dump reports update authority');
    console.log('1b. healthy real-collector dump on the mounted stage verified');

    // --- 2. Silent auto-recovery & 3. Exhausted transient (locked) ---
    const faultA = await driveToExhaustedTransient(pageA, 'transient-a', allowA);
    const silent = faultA.silentSnap;
    assert.equal(silent.attachment.mode, 'static', 'silent recovery is in static fallback');
    assert.equal(silent.attachment.defaultFailed, true, 'silent recovery marks defaultFailed');
    assert.equal(silent.attachment.defaultPermanentFailure, false, 'silent recovery is transient');
    assert.equal(silent.attachment.recoveryPending, true, 'silent recovery has pending timer');
    assert.equal(silent.attachment.recoveryWindowUsed, 0, 'silent recovery has spent no rolling-window charge yet (the pending fire charges)');
    assert.equal(silent.attachment.recoveryWindowMax, 12, 'silent recovery reports the raised rolling cap');
    assert.equal(silent.attachment.autoWakePending, false, 'silent recovery arms no wake while a backoff is pending');
    assert.equal(silent.recoveryState, '', 'silent recovery keeps recoveryState empty');
    assert.equal(silent.slot.hidden, true, 'silent recovery keeps slot hidden');
    assert.equal(silent.pill.hidden, true, 'silent recovery keeps pill hidden');
    console.log('2. silent auto-recovery keeps pill hidden');

    const locked = await readRecoveryDom(pageA);
    assert.equal(locked.recoveryState, 'locked', 'exhausted transient enters locked state');
    assert.equal(locked.attachment.mode, 'static', 'locked is in static fallback');
    assert.equal(locked.attachment.defaultFailed, true, 'locked marks defaultFailed');
    assert.equal(locked.attachment.defaultPermanentFailure, false, 'locked is not permanent');
    assert.equal(locked.attachment.recoveryPending, false, 'locked has no pending timer');
    assert.equal(locked.attachment.recoveryWindowUsed, 12, 'locked has spent the full 12-charge rolling window on real timer fires');
    assert.equal(locked.attachment.recoveryWindowMax, 12, 'locked reports the raised rolling cap');
    assert.equal(locked.attachment.autoWakePending, true, 'locked arms the dedicated auto-wake timer');
    assert.equal(locked.slot.hidden, false, 'locked shows recovery slot');
    assert.equal(locked.pill.hidden, false, 'locked shows recovery pill');
    assert.equal(locked.pill.state, 'locked', 'pill data-state is locked');
    assert.equal(locked.pill.title, KO.transientTitle, 'locked carries transient KO tooltip');
    assert.equal(locked.pill.busy, false, 'locked pill is not busy');
    assert.equal(locked.pill.leaving, false, 'locked pill is not leaving');
    assert.equal(locked.retry.hidden, false, 'locked retry button visible (auto-wake pending never hides manual retry)');
    assert.equal(locked.retry.disabled, false, 'locked retry button enabled');
    console.log('3. exhausted transient locked state verified');
    const lockedDump = assertCompanionDump(await collectCompanionDump(pageA), 'locked transient dump');
    assert.equal(lockedDump.diagnostics.attachment.mode, 'static', 'locked dump diagnostic attachment is static');
    assert.equal(lockedDump.diagnostics.attachment.recoveryWindowUsed, 12, 'locked dump telemetry reports the spent rolling window');
    assert.equal(lockedDump.diagnostics.attachment.recoveryWindowMax, 12, 'locked dump telemetry reports the raised cap');
    assert.equal(lockedDump.diagnostics.attachment.autoWakePending, true, 'locked dump telemetry reports the pending auto-wake');
    assert.ok(lockedDump.history.length > 0, 'locked dump carries fault history');
    assert.ok(lockedDump.history.some(e => e.kind === 'fault' || e.kind === 'fallback'), 'locked dump history records the fault/fallback entries');
    assert.ok(lockedDump.history.some(e => e.recoveryCount >= 1), 'locked dump history records recovery attempts');
    assert.ok(lockedDump.history.some(e => e.kind === 'timer' && e.action === 'fire'), 'locked dump history records real timer-fire charges');
    console.log('3b. locked transient real-collector dump (fault history) verified');

    // --- 4. Literal actual slot widths 220 / 230 / 231 / 240 px ---
    // Seed real unread count through the Brain unread event so the unread pop
    // is rendered alongside hovered gear/remote controls at every width.
    await pageA.evaluate(() => {
      document.dispatchEvent(new CustomEvent('ws-companion-brain-unread', {
        detail: { epoch: 'recovery-fixture', seq: 1, replyId: 'fixture-brain', unread: 2 },
      }));
    });
    await pageA.waitForFunction(() => {
      const pop = document.querySelector('.ws-companion-unread-pop');
      return !!(pop && !pop.hidden && pop.querySelector('.ws-companion-unread-pop-num')?.textContent === '2');
    });

    const capturedScenes = [];
    for (const widthPx of [220, 230, 231, 240]) {
      const narrow = widthPx <= 230;
      const wantPillW = narrow ? 140 : 178;
      await pageA.evaluate(w => window.WsIdeShell.setWidth(w), widthPx);
      await pageA.waitForFunction(({ w, pw }) => {
        const st = window.WsCompanion?.debugStage?.();
        const railSlot = document.getElementById('rail-companion-slot');
        const recSlot = document.querySelector('.ws-companion-recovery-slot');
        const pill = document.querySelector('.ws-companion-recovery');
        if (!st || !railSlot || !recSlot || !pill) return false;
        return st.size === w
          && Math.round(railSlot.getBoundingClientRect().width) === w
          && Math.round(recSlot.getBoundingClientRect().width) === w
          && Math.round(pill.getBoundingClientRect().width) === pw;
      }, { w: widthPx, pw: wantPillW });

      // Hover the real bottom-left dock gear so both gear and remote controls reveal.
      const gearBox = await pageA.locator('.ws-companion-dock .ws-companion-gear:not(.ws-companion-remote)').boundingBox();
      assert.ok(gearBox && gearBox.width > 0, `width ${widthPx}: dock gear boundingBox`);
      await pageA.mouse.move(gearBox.x + gearBox.width / 2, gearBox.y + gearBox.height / 2);
      await pageA.waitForFunction(() => {
        const gear = document.querySelector('.ws-companion-dock .ws-companion-gear:not(.ws-companion-remote)');
        const remote = document.querySelector('.ws-companion-dock .ws-companion-remote');
        return Number(getComputedStyle(gear).opacity) >= 0.9 && Number(getComputedStyle(remote).opacity) >= 0.45;
      });
      await waitFrames(pageA, 2);

      const snap = await readRecoveryDom(pageA);
      assert.equal(Math.round(snap.railSlotRect.width), widthPx, `width ${widthPx}: literal #rail-companion-slot width`);
      assert.equal(Math.round(snap.slot.rect.width), widthPx, `width ${widthPx}: recovery slot matches literal rail width`);
      assert.equal(snap.slot.mode, 'docked', `width ${widthPx}: recovery slot mode docked`);
      assert.equal(Math.round(snap.pill.rect.width), wantPillW, `width ${widthPx}: pill width ${wantPillW}px`);
      assert.equal(Math.round(snap.pill.rect.height), 26, `width ${widthPx}: pill height 26px`);
      assert.equal(Math.round(snap.dot.rect.width), 7, `width ${widthPx}: amber dot 7px`);
      assert.equal(Math.round(snap.retry.rect.height), 20, `width ${widthPx}: retry button 20px`);
      assert.equal(snap.pill.borderRadius, '999px', `width ${widthPx}: pill border-radius`);
      assert.ok(snap.pill.backdropFilter.includes('blur(8px)'), `width ${widthPx}: frosted blur(8px) backdrop`);

      const relLeft = snap.pill.rect.left - snap.railSlotRect.left;
      const wantLeft = Math.max(58, widthPx / 2 - wantPillW / 2);
      assert.ok(Math.abs(relLeft - wantLeft) <= 1,
        `width ${widthPx}: pill left=${relLeft.toFixed(2)} want=${wantLeft} (>=58px clamp)`);
      assert.ok(relLeft >= 57.5, `width ${widthPx}: pill clears 58px left clamp (got ${relLeft.toFixed(2)})`);
      const relBottom = snap.railSlotRect.bottom - snap.pill.rect.bottom;
      assert.ok(Math.abs(relBottom - 4) <= 1, `width ${widthPx}: pill bottom offset=${relBottom.toFixed(2)} want=4px`);

      if (narrow) {
        assert.equal(snap.labels.full.display, 'none', `width ${widthPx}: full label hidden at <=230px`);
        assert.notEqual(snap.labels.short.display, 'none', `width ${widthPx}: short label visible at <=230px`);
      } else {
        assert.notEqual(snap.labels.full.display, 'none', `width ${widthPx}: full label visible at >=231px`);
        assert.equal(snap.labels.short.display, 'none', `width ${widthPx}: short label hidden at >=231px`);
      }
      assert.equal(snap.labels.busy.hidden, true, `width ${widthPx}: busy label hidden`);

      assert.ok(snap.gear && snap.gear.opacity >= 0.9, `width ${widthPx}: hovered gear visible`);
      assert.ok(snap.remote && snap.remote.opacity >= 0.45, `width ${widthPx}: hovered remote visible`);
      assert.equal(rectsOverlap(snap.pill.rect, snap.gear.rect), false, `width ${widthPx}: pill clears gear`);
      assert.equal(rectsOverlap(snap.pill.rect, snap.remote.rect), false, `width ${widthPx}: pill clears remote`);
      assert.ok(snap.pill.rect.left >= snap.remote.rect.right + 1,
        `width ${widthPx}: pill left (${snap.pill.rect.left}) clears remote right (${snap.remote.rect.right})`);

      assert.equal(snap.unread.hidden, false, `width ${widthPx}: unread bubble visible`);
      assert.equal(snap.unread.text, '2', `width ${widthPx}: unread bubble count`);
      assert.equal(rectsOverlap(snap.pill.rect, snap.unread.rect), false,
        `width ${widthPx}: pill (${JSON.stringify(snap.pill.rect)}) clears unread bubble (${JSON.stringify(snap.unread.rect)})`);

      if (CAPTURE_TARGET) {
        capturedScenes.push({
          id: `docked-${widthPx}`,
          title: `Docked ${widthPx} px (${narrow ? 'narrow <=230px short label' : 'full label >=231px'})`,
          meta: `slot=${widthPx}px · pill=${Math.round(snap.pill.rect.width)}x${Math.round(snap.pill.rect.height)} · left=+${Math.round(relLeft)}px · bottom=+${Math.round(relBottom)}px · label="${narrow ? KO.short : KO.stopped}"`,
          liveBuf: await captureDockedLive(pageA, widthPx),
        });
      }
    }
    await pageA.mouse.move(1200, 120);
    console.log('4. literal slot widths 220/230/231/240px, labels, hover dock controls, and unread bubble verified');

    // --- 5. Floating / Roam mode placement ---
    await pageA.evaluate(() => window.WsCompanion.triggerVrmBreakout('roam', { target: 'prop-fetch', duration: 20.0 }));
    await pageA.waitForFunction(() => {
      const m = window.WsCompanion?.getVrmRenderMetrics?.();
      const recSlot = document.querySelector('.ws-companion-recovery-slot');
      return m?.mode === 'roam' && recSlot?.dataset.mode === 'roam';
    });
    await waitFrames(pageA, 6);
    const roamSnap = await readRecoveryDom(pageA);
    assert.equal(roamSnap.slot.mode, 'roam', 'floating: recovery slot tracks roam mode');
    assert.equal(roamSnap.pill.hidden, false, 'floating: pill visible');
    assert.equal(Math.round(roamSnap.pill.rect.width), 178, 'floating: pill uses full 178px width');
    assert.equal(Math.round(roamSnap.pill.rect.height), 26, 'floating: pill height 26px');
    assert.notEqual(roamSnap.labels.full.display, 'none', 'floating: full label visible');
    assert.equal(roamSnap.labels.short.display, 'none', 'floating: short label hidden');
    const hb = roamSnap.stage.hitBox;
    const pillCenterX = roamSnap.pill.rect.left + roamSnap.pill.rect.width / 2;
    const hitCenterX = hb.x + hb.width / 2;
    assert.ok(Math.abs(pillCenterX - hitCenterX) <= 2,
      `floating: pill centered on hitBox (pillCenter=${pillCenterX.toFixed(1)} hitCenter=${hitCenterX.toFixed(1)})`);
    const wantRoamBottom = hb.y + hb.height + 8;
    assert.ok(Math.abs(roamSnap.pill.rect.bottom - wantRoamBottom) <= 2,
      `floating: pill bottom=${roamSnap.pill.rect.bottom.toFixed(1)} want=${wantRoamBottom.toFixed(1)} (bottom: -8px)`);

    if (CAPTURE_TARGET) {
      capturedScenes.push({
        id: 'floating',
        title: 'Floating / Roam Mode (bottom-center)',
        meta: `mode=roam · pill=${Math.round(roamSnap.pill.rect.width)}x${Math.round(roamSnap.pill.rect.height)} · centerDelta=${(pillCenterX - hitCenterX).toFixed(1)}px · bottomOffset=${(roamSnap.pill.rect.bottom - (hb.y + hb.height)).toFixed(1)}px`,
        liveBuf: await captureFloatingLive(pageA),
      });
    }

    await pageA.evaluate(() => window.WsCompanion.abortVrmBreakout('recovery-test-done'));
    await pageA.waitForFunction(() => {
      const m = window.WsCompanion?.getVrmRenderMetrics?.();
      const recSlot = document.querySelector('.ws-companion-recovery-slot');
      return m?.mode === 'docked' && recSlot?.dataset.mode === 'docked';
    });
    console.log('5. floating roam placement verified');

    // --- 6. Hidden character hides pill; restore brings it back immediately ---
    await pageA.locator('.ws-companion-character').dispatchEvent('contextmenu');
    await pageA.locator('.ws-companion-menu button').filter({ hasText: /^(Hide|숨기기)$/ }).click();
    await pageA.waitForFunction(() => window.WsCompanion?.debugStage?.()?.characterHidden === true);
    const hiddenSnap = await readRecoveryDom(pageA);
    assert.equal(hiddenSnap.restore.hidden, false, 'hidden character shows restore button');
    assert.equal(hiddenSnap.slot.hidden, true, 'hidden character hides recovery slot');
    assert.equal(hiddenSnap.pill.hidden, true, 'hidden character hides recovery pill');
    assert.equal(hiddenSnap.recoveryState, 'locked', 'state machine remains locked while hidden');

    await pageA.locator('.ws-companion-restore-btn').click();
    await pageA.waitForFunction(() => window.WsCompanion?.debugStage?.()?.characterHidden === false);
    const restoredSnap = await readRecoveryDom(pageA);
    assert.equal(restoredSnap.restore.hidden, true, 'restore hides restore button');
    assert.equal(restoredSnap.slot.hidden, false, 'restore immediately shows recovery slot');
    assert.equal(restoredSnap.pill.hidden, false, 'restore immediately shows recovery pill');
    assert.equal(restoredSnap.pill.state, 'locked', 'restored pill retains locked state');
    console.log('6. hidden/restore rule verified');

    // --- 7. fdim exclusion blocks pointer events and retry ---
    await pageA.evaluate(() => document.documentElement.setAttribute('data-fdim', ''));
    await pageA.waitForFunction(() => document.documentElement.hasAttribute('data-fdim'));
    const fdimSnap = await readRecoveryDom(pageA);
    assert.equal(fdimSnap.slot.pointerEvents, 'none', 'fdim disables slot pointer events');
    assert.equal(fdimSnap.pill.pointerEvents, 'none', 'fdim disables pill pointer events');
    assert.equal(fdimSnap.retry.pointerEvents, 'none', 'fdim disables retry button pointer events');
    await pageA.evaluate(() => document.querySelector('.ws-companion-recovery-retry').click());
    assert.equal(await pageA.evaluate(() => window.WsCompanion.stateMachine.recoveryState()), 'locked',
      'fdim guard ignores retry click');
    await pageA.evaluate(() => document.documentElement.removeAttribute('data-fdim'));
    await pageA.waitForFunction(() => !document.documentElement.hasAttribute('data-fdim'));
    const postFdim = await readRecoveryDom(pageA);
    assert.equal(postFdim.pill.pointerEvents, 'auto', 'pill regains pointer-events after fdim');
    assert.equal(postFdim.retry.pointerEvents, 'auto', 'retry regains pointer-events after fdim');
    console.log('7. fdim exclusion verified');

    // --- 8. Idle/Hover + Keyboard retry (current tab only) + Busy -> Leaving -> Settled ---
    // Open a sibling tab in the same BrowserContext to prove stage pill retry
    // never broadcasts retry over BroadcastChannel.
    const pageB = await context.newPage();
    applyDefaultTimeouts(pageB);
    trackErrors(pageB, 'StageB', errors, isExpectedFault(allowB));
    await openAndActivate(pageB);
    await pageB.waitForFunction(() => window.WsCompanion?.stateMachine?.status?.()?.status === 'active');
    const faultB = await driveToExhaustedTransient(pageB, 'transient-b', allowB);
    assert.equal(await pageB.evaluate(() => window.WsCompanion.stateMachine.recoveryState()), 'locked',
      'sibling tab starts locked');
    await pageB.evaluate(() => {
      window.__bcMessages = [];
      window.__bcSpy = new BroadcastChannel(window.WsCompanion.stateMachine.CHANNEL);
      window.__bcSpy.addEventListener('message', ev => window.__bcMessages.push(ev.data));
    });

    await pageA.bringToFront();
    await pageA.waitForFunction(() => document.visibilityState === 'visible');

    // Idle vs hover retry button background check.
    const idleRetryBg = await pageA.evaluate(() => getComputedStyle(document.querySelector('.ws-companion-recovery-retry')).backgroundColor);
    const retryBox = await pageA.locator('.ws-companion-recovery-retry').boundingBox();
    assert.ok(retryBox && retryBox.width > 0, 'retry button bounding box');
    await pageA.mouse.move(retryBox.x + retryBox.width / 2, retryBox.y + retryBox.height / 2);
    await pageA.waitForFunction(prev => getComputedStyle(document.querySelector('.ws-companion-recovery-retry')).backgroundColor !== prev, idleRetryBg);
    const hoverRetryBg = await pageA.evaluate(() => getComputedStyle(document.querySelector('.ws-companion-recovery-retry')).backgroundColor);
    assert.notEqual(hoverRetryBg, idleRetryBg, 'hover changes retry button background');

    // Unblock pageA routes and hold the pack script HTTP response on a gate so
    // the real busy/retrying UI and leaving transition are deterministically observed.
    await pageA.unroute(faultA.packUrlPattern);
    await pageA.unroute(faultA.defaultUrlPattern);
    allowA.allow503 = false;

    let releaseFetchGate = null;
    let fetchHits = 0;
    let gateDone = false;
    const fetchGate = new Promise(resolve => { releaseFetchGate = resolve; });
    const gatedPackHandler = async route => {
      fetchHits++;
      if (!gateDone) await fetchGate;
      await route.continue();
    };
    await pageA.route(faultA.packUrlPattern, gatedPackHandler);

    // Record pill class/hidden transitions without relying on timing races.
    await pageA.evaluate(() => {
      const pill = document.querySelector('.ws-companion-recovery');
      window.__pillTrace = [];
      const push = () => window.__pillTrace.push({
        hidden: pill.hidden,
        state: pill.dataset.state || '',
        busy: pill.classList.contains('busy'),
        leaving: pill.classList.contains('leaving'),
      });
      push();
      window.__pillObserver = new MutationObserver(push);
      window.__pillObserver.observe(pill, { attributes: true, attributeFilter: ['class', 'hidden', 'data-state'] });
    });

    // Keyboard retry via focus + Enter.
    await pageA.locator('.ws-companion-recovery-retry').focus();
    assert.equal(await pageA.evaluate(() => document.activeElement?.classList.contains('ws-companion-recovery-retry')), true,
      'retry button receives keyboard focus');
    await pageA.keyboard.press('Enter');

    await pageA.waitForFunction(() => window.WsCompanion?.stateMachine?.recoveryState?.() === 'retrying');
    const busySnap = await readRecoveryDom(pageA);
    assert.equal(busySnap.pill.hidden, false, 'busy pill stays visible');
    assert.equal(busySnap.pill.busy, true, 'busy pill carries .busy class');
    assert.equal(busySnap.pill.state, 'retrying', 'busy pill data-state is retrying');
    assert.equal(busySnap.pill.title, KO.transientTitle, 'busy pill retains prior lock tooltip');
    assert.equal(busySnap.labels.busy.hidden, false, 'busy label visible');
    assert.equal(busySnap.labels.busy.text, KO.retrying, 'busy label shows Korean retrying text');
    assert.equal(busySnap.labels.full.hidden, true, 'full label hidden while busy');
    assert.equal(busySnap.labels.short.hidden, true, 'short label hidden while busy');
    assert.equal(busySnap.retry.hidden, true, 'retry button hidden while busy');
    assert.equal(busySnap.retry.disabled, true, 'retry button disabled while busy');

    // Duplicate keyboard press while busy must be ignored.
    await pageA.keyboard.press('Enter');
    assert.equal(fetchHits, 1, 'busy state suppresses duplicate retry');

    // Release the HTTP response and wait for full settlement through .leaving -> hidden.
    gateDone = true;
    releaseFetchGate();
    await pageA.waitForFunction(() => {
      const sm = window.WsCompanion?.stateMachine;
      const slot = document.querySelector('.ws-companion-recovery-slot');
      const pill = document.querySelector('.ws-companion-recovery');
      return sm?.status?.()?.status === 'active'
        && sm?.isUpdateActive?.() === true
        && sm?.recoveryState?.() === ''
        && slot?.hidden === true
        && pill?.hidden === true
        && !pill.classList.contains('leaving')
        && !pill.classList.contains('busy');
    });
    await pageA.unroute(faultA.packUrlPattern, gatedPackHandler);
    const trace = await pageA.evaluate(() => {
      window.__pillObserver?.disconnect();
      return window.__pillTrace || [];
    });
    const busyIdx = trace.findIndex(t => t.busy && t.state === 'retrying' && !t.hidden);
    const leavingIdx = trace.findIndex((t, idx) => idx > busyIdx && t.leaving && !t.hidden);
    const hiddenIdx = trace.findIndex((t, idx) => idx > leavingIdx && t.hidden && !t.leaving && !t.busy);
    assert.ok(busyIdx >= 0 && leavingIdx > busyIdx && hiddenIdx > leavingIdx,
      `expected busy -> leaving -> hidden trace, got ${JSON.stringify(trace)}`);
    console.log('8a. idle/hover, keyboard Enter retry, busy -> leaving -> settled verified');
    const manualPillDump = assertCompanionDump(await collectCompanionDump(pageA), 'manual pill retry dump', { hasMixerState: true });
    assert.ok(manualPillDump.history.some(e => e.kind === 'reset' && e.action === 'reset'), 'manual pill retry records a reset history entry');
    console.log('8c. manual pill retry history entry verified in the real-collector dump');

    // Prove current-tab-only: sibling tab pageB received zero retry broadcast and stays locked.
    await pageB.bringToFront();
    await pageB.waitForFunction(() => document.visibilityState === 'visible');
    await waitFrames(pageB, 2);
    const siblingCheck = await pageB.evaluate(() => ({
      retryBroadcasts: (window.__bcMessages || []).filter(m => m && m.type === 'retry'),
      recoveryState: window.WsCompanion.stateMachine.recoveryState(),
      pillHidden: document.querySelector('.ws-companion-recovery').hidden,
    }));
    assert.deepEqual(siblingCheck.retryBroadcasts, [], 'stage pill retry must not broadcast retry over BroadcastChannel');
    assert.equal(siblingCheck.recoveryState, 'locked', 'sibling tab remains locked');
    assert.equal(siblingCheck.pillHidden, false, 'sibling tab recovery pill stays visible');
    await pageB.evaluate(() => { window.__bcSpy?.close(); });
    // Close pageA so pageB is the sole stage status responder for Settings below.
    await pageA.close();
    console.log('8b. current-tab-only isolation verified on sibling tab');

    // --- 9. Deterministic fault (permanent) + existing Settings retry channel ---
    await pageB.unroute(faultB.packUrlPattern);
    await pageB.unroute(faultB.defaultUrlPattern);
    allowB.allow503 = false;

    // Serve a primary pack script with invalid mixer output (deterministic protocol fault)
    // and a default conductor requesting fallback (deterministic permanent latch).
    await pageB.route(faultB.packUrlPattern, route => route.fulfill({
      status: 200,
      contentType: 'text/javascript',
      body: 'export function update() { return { base: 123 }; }',
    }));
    await pageB.route(faultB.defaultUrlPattern, route => route.fulfill({
      status: 200,
      contentType: 'text/javascript',
      headers: { 'X-Companion-Script-Digest': 'det-perm-digest-1' },
      body: 'export function update() { return { fallback: true }; }',
    }));

    // Trigger manual retry on pageB so it runs fresh into the deterministic fault.
    await pageB.locator('.ws-companion-recovery-retry').click();
    await pageB.waitForFunction(() => window.WsCompanion?.stateMachine?.recoveryState?.() === 'permanent');
    const permSnap = await readRecoveryDom(pageB);
    assert.equal(permSnap.attachment.mode, 'static', 'deterministic fault lands in static fallback');
    assert.equal(permSnap.attachment.defaultFailed, true, 'deterministic fault sets defaultFailed');
    assert.equal(permSnap.attachment.defaultPermanentFailure, true, 'deterministic fault sets defaultPermanentFailure');
    assert.equal(permSnap.attachment.recoveryPending, false, 'deterministic fault schedules no auto retry');
    assert.equal(permSnap.attachment.autoWakePending, false, 'permanent fault arms no auto-wake');
    assert.equal(permSnap.slot.hidden, false, 'deterministic fault shows recovery slot');
    assert.equal(permSnap.pill.hidden, false, 'deterministic fault shows recovery pill');
    assert.equal(permSnap.pill.state, 'permanent', 'deterministic pill data-state is permanent');
    assert.equal(permSnap.pill.title, KO.permanentTitle, 'deterministic pill carries permanent KO tooltip');
    console.log('9a. deterministic permanent fault verified');
    const permanentDump = assertCompanionDump(await collectCompanionDump(pageB), 'permanent fault dump');
    assert.equal(permanentDump.diagnostics.attachment.defaultPermanentFailure, true, 'permanent dump diagnostic latches the permanent failure');
    assert.equal(permanentDump.diagnostics.attachment.recoveryPending, false, 'permanent dump schedules no auto retry');
    assert.equal(permanentDump.diagnostics.attachment.autoWakePending, false, 'permanent dump arms no auto-wake');
    assert.ok(permanentDump.history.some(e => e.kind === 'fault' || e.kind === 'fallback'), 'permanent dump history records the deterministic fault');
    assert.ok(permanentDump.history.some(e => e.hostReason === 'invalid-mixer-state'), 'permanent dump history carries the closed invalid-mixer-state hostReason');
    console.log('9c. permanent real-collector dump (fault history) verified');

    // Restore valid pack script on pageB and revive via existing Settings Retry
    // channel (opened from the dock gear modal on pageB so no second VRM stage
    // competes on BroadcastChannel).
    await pageB.unroute(faultB.packUrlPattern);
    await pageB.locator('.ws-companion-dock .ws-companion-gear:not(.ws-companion-remote)').click();
    await pageB.locator('#workflow-settings[open]').waitFor();
    const sframe = pageB.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    await sframe.locator('[data-settings-section="companion_avatars"]').click();
    const row = sframe.locator(`[data-companion-pack-row="${packID}"]`);
    await row.locator('[data-companion-pack-script-status="fallback"]').waitFor({ state: 'visible' });
    const settingsRetry = row.locator(`[data-companion-pack-retry="${packID}"]`);
    await settingsRetry.waitFor({ state: 'visible' });
    await settingsRetry.click();

    await pageB.waitForFunction(() => {
      const sm = window.WsCompanion?.stateMachine;
      const att = sm?.diagnostics?.()?.attachment;
      const pill = document.querySelector('.ws-companion-recovery');
      return sm?.status?.()?.status === 'active'
        && sm?.isUpdateActive?.() === true
        && sm?.recoveryState?.() === ''
        && att?.defaultPermanentFailure === false
        && pill?.hidden === true;
    });
    await row.locator('[data-companion-pack-script-status="fallback"]').waitFor({ state: 'hidden' });
    await sframe.locator('[data-settings-close]').click();
    await pageB.waitForFunction(() => !document.querySelector('#workflow-settings[open]'));
    console.log('9b. existing Settings retry channel revived permanently-latched pack');
    const settingsManualDump = assertCompanionDump(await collectCompanionDump(pageB), 'manual settings retry dump', { hasMixerState: true });
    assert.ok(settingsManualDump.history.some(e => e.kind === 'reset' && e.action === 'reset'), 'Settings retry records a reset history entry');
    assert.equal(settingsManualDump.updateActive, true, 'settings-revived dump reports update authority');
    console.log('9d. manual Settings retry history entry verified in the real-collector dump');

    // --- 10. Opt-in contact sheet (live KO vs approved Variant A mockup) ---
    if (CAPTURE_TARGET) {
      assert.equal(capturedScenes.length, 5, 'expected all 5 live KO scenes');
      const mockupShots = await captureMockupScenes(browser);
      const sheetPath = await buildContactSheet(browser, capturedScenes, mockupShots);
      console.log(`COMPANION_RECOVERY_CONTACT_SHEET=${sheetPath}`);
    }

    assert.deepEqual(errors, [], `unexpected browser errors:\n${errors.join('\n')}`);
    console.log('companion recovery browser: ok');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
