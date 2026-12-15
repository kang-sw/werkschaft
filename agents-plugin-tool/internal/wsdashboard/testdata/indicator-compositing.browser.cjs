// Per-indicator compositor probe for the infinite stepped indicator animations
// (261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker, (3981)).
// Each case mounts one indicator with the real dashboard/whiteboard CSS in an
// isolated page, records a Chrome trace, and reads Blink's Animation trace
// events: an animation Blink could not start on the compositor emits an
// instant event carrying compositeFailed / unsupportedProperties. Steady-state
// UpdateLayoutTree events after mount are the main-thread cost signal.
// Every case not marked leftover must start on the compositor and leave the
// idle window free of element restyles; leftover cases are the documented
// non-compositable indicators that keep a main-thread tick.
// WS_INDICATOR_PROBE_REPORT=1 prints the per-case table.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE || 'playwright');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const root = path.join(__dirname, '..');
const cssCache = new Map();
const read = name => {
  if (!cssCache.has(name)) cssCache.set(name, fs.readFileSync(path.join(root, name), 'utf8'));
  return cssCache.get(name);
};
const WB = '../wswhiteboard/assets/';
const D = 'assets/';
const BASE = [WB + 'page.css', WB + 'page-panels.css', D + 'dashboard.css', D + 'dashboard-motion.css'];
const icon = cls => `<svg class="i ${cls || ''}" viewBox="0 0 24 24"><path d="M4 12a8 8 0 1 1 8 8"/></svg>`;
const ring = extra => `<span class="ws-ring-svg-host" style="position:relative;display:inline-block;width:24px;height:24px;border-radius:7px">${extra}</span>`;
const ringSweeps = '<svg class="ws-ring-svg" viewBox="0 0 24 24"><rect class="ws-ring-trk" x="0.75" y="0.75" width="22.5" height="22.5" rx="6.25" pathLength="80"/></svg>' +
  '<span class="ws-ring-mask"><span class="ws-ring-tail"></span></span><span class="ws-ring-mask"><span class="ws-ring-head"></span></span>';

// Each case: id, css files beyond BASE, optional inlineCss, markup, keyframes
// (animation names it must start and run), control ('idle' | 'main-thread'),
// and leftover: true for a documented main-thread indicator.
const CASES = [
  { id: 'control (no animation)', css: [], html: '<span>idle</span>', names: null, control: 'idle' },
  {
    id: 'control (main-thread layout/restyle)',
    css: [],
    inlineCss: '@keyframes ws-probe-main-restyle { 0% { width: 12px; } 50% { width: 24px; } 100% { width: 12px; } } .ws-probe-main-restyle { display: inline-block; height: 8px; width: 12px; background: currentColor; animation: ws-probe-main-restyle 1s steps(8, end) infinite; }',
    html: '<span class="ws-probe-main-restyle"></span>',
    names: ['ws-probe-main-restyle'],
    control: 'main-thread',
  },
  { id: 'ws-spin-blocks', css: [], html: '<span class="ws-spin-blocks"><i></i><i></i><i></i></span>', names: ['ws-block-0', 'ws-block-1', 'ws-block-2'] },
  { id: 'ws-ring-head/tail', css: [], html: ring(ringSweeps), names: ['ws-ring-chase'] },
  { id: 'ws-ring-permission', css: [], html: `<div class="hud-node" data-state="permission">${ring('<svg class="ws-ring-svg" viewBox="0 0 24 24"><rect class="ws-ring-trk" x="0.75" y="0.75" width="22.5" height="22.5" rx="6.25" pathLength="80"/></svg><span class="ws-ring-mask ws-ring-permission-mask"><span class="ws-ring-permission"></span></span>')}</div>`, names: ['ws-ring-chase'] },
  { id: '.spin', css: [], html: '<span class="spin"></span>', names: ['ws-step-rot'] },
  { id: '.pulse', css: [], html: '<span class="pulse"></span>', names: ['ws-step-rot'] },
  { id: '.caret', css: [D + 'dashboard-conversation.css'], html: '<div>text<span class="caret"></span></div>', names: ['ws-caret-blink'] },
  { id: 'rail .hb.perm::after', css: [D + 'dashboard-rail.css'], rootClass: 'rail-open', html: '<div class="rail"><span class="hb perm" style="position:relative;display:inline-block;width:20px;height:20px"></span></div>', names: ['ws-ring-chase'] },
  { id: 'workpanel .wp-ic', css: [D + 'dashboard-workpanel.css'], html: '<button class="wp-act-btn" disabled><svg class="wp-ic" viewBox="0 0 24 24"><path d="M4 12a8 8 0 1 1 8 8"/></svg>Go</button>', names: ['ws-step-rot'] },
  { id: 'workpanel gal-dot.wait::after', css: [D + 'dashboard-convo-gallery.css', D + 'dashboard-workpanel.css'], html: '<div id="bgal"><span class="gal-dot sys wait" data-sys="workpanel" style="display:inline-block;width:24px;height:24px"></span></div>', names: ['ws-ring-chase'] },
  { id: 'composer .ibadge.busy .istop', css: [D + 'dashboard-composer.css'], html: '<button class="ibadge busy"><span class="istop"></span>Stop</button>', names: ['ws-step-rot'] },
  { id: 'composer .d-now::before', css: [D + 'dashboard-composer.css'], html: '<div class="tt-cmp" style="display:flex"><span class="d-now">NOW</span></div>', names: ['ws-wave8'] },
  { id: 'composer .xk-cur', css: [D + 'dashboard-composer.css'], html: '<div class="hud-node xk" data-state="running"><svg class="xk-glyph" viewBox="0 0 14 14" style="width:14px;height:14px"><path d="M2.2 4.3 5.6 7 2.2 9.7" fill="none" stroke="currentColor"/><rect class="xk-cur" x="7.2" y="9.1" width="4.4" height="1.5" rx="0.4" fill="currentColor"/></svg></div>', names: ['xk-cursor-blink'] },
  { id: 'composer .bg-cursor', css: [D + 'dashboard-composer.css'], html: '<button class="bgbadge active"><svg viewBox="0 0 16 16" style="width:16px;height:16px"><rect x="1.25" y="2.25" width="13.5" height="11.5" rx="2.5" fill="none" stroke="currentColor"/><rect class="bg-cursor" x="8.25" y="9.25" width="3.5" height="1.5" rx=".5" fill="currentColor"/></svg></button>', names: ['bg-term-cursor'] },
  { id: 'exec-hud .xp-dot', css: [D + 'dashboard-exec-hud.css'], html: '<div style="display:flex"><span class="xp-dot" data-st="running"></span></div>', names: ['ws-step-rot'] },
  { id: 'exec-hud .xspinr', css: [D + 'dashboard-exec-hud.css'], html: '<button class="xbtn" style="display:inline-flex"><span class="xspinr"></span></button>', names: ['ws-step-rot'] },
  { id: 'exec-hud .xout.live::after', css: [D + 'dashboard-exec-hud.css'], html: '<pre class="xout live"><span class="l">$ make</span></pre>', names: ['ws-caret-blink'] },
  { id: 'exec-hud .xlive::before', css: [D + 'dashboard-exec-hud.css'], html: '<div class="xp-foot"><span class="xlive">live</span></div>', names: ['ws-wave8'] },
  { id: 'messenger .ws-cm-status-dot', css: [D + 'dashboard-companion-messenger.css'], html: '<div style="display:flex"><span class="ws-cm-status-dot" data-state="buzz" style="width:8px;height:8px"></span></div>', names: ['ws-wave8'] },
  { id: 'holders .hd-tdot', css: [D + 'dashboard-holders.css'], html: '<div class="hd-pop"><span class="hd-trace" data-on="true"><span class="hd-tdot"></span>trace</span></div>', names: ['ws-wave8'] },
  { id: 'holders .hd-spin .i', css: [D + 'dashboard-holders.css'], html: `<div class="hd-pop"><button class="hd-ibtn hd-spin">${icon()}</button></div>`, names: ['ws-step-rot'] },
  { id: 'preview .pv-refresh-dot', css: [D + 'dashboard-preview-track.css'], html: '<button class="pv-refresh-btn" data-tracking="true" style="display:inline-flex"><span class="pv-refresh-dot"></span>r</button>', names: ['ws-wave8'] },
  { id: 'rail-overlays .rhc-dot', css: [D + 'dashboard-rail-overlays.css'], html: '<div style="display:flex"><span class="rhc-dot"></span><span class="rhc-live"><i></i>live</span></div>', names: ['ws-wave8'] },
  { id: 'git .ia.busy .i', css: [D + 'dashboard-git.css'], html: `<div class="gwin"><button class="ia busy">${icon()}</button></div>`, names: ['ws-step-rot'] },
  { id: 'git .dskel i', css: [D + 'dashboard-git.css'], html: '<div class="dskel" style="width:200px"><i></i></div>', names: ['ws-shimmer8-slide'] },
  { id: 'gitpage .gact.busy .i', css: [D + 'dashboard-gitpage.css'], html: `<div class="gp-page"><button class="gact busy">${icon()}</button></div>`, names: ['ws-step-rot'] },
  { id: 'gitpage .gp-mode-dot', css: [D + 'dashboard-gitpage.css'], html: '<span class="gp-mode" data-mode="scanning" style="display:inline-flex"><span class="gp-mode-dot"></span>scan</span>', names: ['ws-step-rot'] },
  { id: 'gitpage .gp-scan-prog', css: [D + 'dashboard-gitpage.css'], html: `<button class="gp-scan" data-scan="busy"><span class="gp-scan-prog"></span><span class="gp-scan-ic">${icon()}</span></button>`, names: ['ws-scan-sweep', 'ws-step-rot'] },
  { id: 'gitpage .gp-wt-scan::before', css: [D + 'dashboard-gitpage.css'], html: '<div class="gp-page"><span class="wtsize gp-wt-scan">12 MB</span></div>', names: ['ws-step-rot'] },
  { id: 'account .acc-pi-prog-bar', css: [D + 'dashboard-settings-account.css'], html: '<div class="acc-pi-prog" style="width:200px;height:6px;position:relative"><span class="acc-pi-prog-bar is-indeterminate"></span></div>', names: ['ws-scan-sweep'] },
  { id: 'tiers .skel i', css: [D + 'dashboard-settings-tiers.css'], html: '<div class="tr-card"><div class="skel"><i style="display:block;width:200px"></i></div></div>', names: ['ws-shimmer8-slide'] },
  { id: 'tiers .pulse', css: [D + 'dashboard-settings-tiers.css'], html: '<div class="tr-card" style="display:flex"><span class="pulse"></span></div>', names: ['ws-step-rot'] },
  { id: 'tiers-graph .wire.lit', css: [D + 'dashboard-settings-tiers.css', D + 'dashboard-settings-tiers-graph.css'], html: '<div class="tr-card"><svg class="wires" width="200" height="40"><path class="wire lit dash" d="M0 20H200"/></svg></div>', names: ['tr-flow'], leftover: true },
  { id: 'tiers-graph .dz-ok', css: [D + 'dashboard-settings-tiers.css', D + 'dashboard-settings-tiers-graph.css'], html: '<div class="tr-card dragging"><span class="dz-ok" style="display:block;width:120px;height:20px"></span></div>', names: ['ws-shimmer8'], leftover: true },
  { id: 'tiers-graph .rubber-path', css: [D + 'dashboard-settings-tiers.css', D + 'dashboard-settings-tiers-graph.css'], html: '<div class="tr-card"><svg width="200" height="40"><path class="rubber-path" d="M0 20H200"/></svg></div>', names: ['ws-edge-march'], leftover: true },
  { id: 'voice .cvox::after eq8', css: [D + 'dashboard-voice.css'], html: '<button class="cvox" data-state="recording" style="position:relative;width:28px;height:28px"></button>', names: ['ws-eq8'], leftover: true },
  { id: 'voice .cvox::after rot', css: [D + 'dashboard-voice.css'], html: '<button class="cvox" data-state="transcribing" style="position:relative;width:28px;height:28px"></button>', names: ['ws-step-rot'] },
  { id: 'voice .cvox-dot eq8', css: [D + 'dashboard-voice.css'], html: '<div class="cvox-cap" data-state="recording" style="display:flex"><span class="cvox-dot"></span></div>', names: ['ws-eq8'], leftover: true },
  { id: 'voice .cvox-dot rot', css: [D + 'dashboard-voice.css'], html: '<div class="cvox-cap" data-state="transcribing" style="display:flex"><span class="cvox-dot"></span></div>', names: ['ws-step-rot'] },
  { id: 'voice span listening::after', css: [D + 'dashboard-voice.css'], html: '<div style="position:relative"><span data-voice-span="listening" data-label="rec">hello</span></div>', names: ['ws-eq8'], leftover: true },
  { id: 'voice span refining::after', css: [D + 'dashboard-voice.css'], html: '<div style="position:relative"><span data-voice-span="refining" data-label="ref">hello</span></div>', names: ['ws-step-rot'] },
  { id: 'bpc mic eq8', css: [WB + 'page-bpc.css'], html: '<button class="bpc-mic" data-state="recording" style="position:relative;width:28px;height:28px"></button>', names: ['ws-eq8'], leftover: true },
  { id: 'bpc .bpc-vdot eq8', css: [WB + 'page-bpc.css'], html: '<div class="bpc-voice-pill" data-state="recording" style="display:flex"><span class="bpc-vdot"></span>rec</div>', names: ['ws-eq8'], leftover: true },
  { id: 'bpc mic rot', css: [WB + 'page-bpc.css'], html: '<button class="bpc-mic" data-state="transcribing" style="position:relative;width:28px;height:28px"></button>', names: ['ws-step-rot'] },
  { id: 'stream .wb-history-spin', css: [WB + 'page-stream.css'], html: '<div class="wb-history-placeholder"><span class="wb-history-spin"></span></div>', names: ['ws-step-rot'] },
  { id: 'stream .gap-gutter::after', css: [WB + 'page-stream.css'], html: '<div class="history-gap" data-loading><span class="gap-gutter"></span></div>', names: ['ws-step-rot'] },
  { id: 'stream .entry-body lazy::before', css: [WB + 'page-stream.css'], html: '<div class="entry-body" data-lazy data-loading style="width:300px"></div>', names: ['ws-shimmer8'], leftover: true },
  { id: 'ws-view .wsv-edge-active', css: [WB + 'ws-view.css'], html: '<div class="wsv-mmd-svg"><svg width="200" height="40"><path class="wsv-edge-active" d="M0 20H200"/></svg></div>', names: ['ws-edge-march'], leftover: true },
  { id: 'locks .lk-m-pulse', css: [D + 'dashboard-locks.css'], html: '<div style="display:flex"><span class="lk-m-pulse"></span></div>', names: ['lk-m-pulse'] },
  { id: 'dashboard .d-ualert-badge::before', css: [], html: '<div class="d-ualert-alarm"><span class="d-ualert-badge">alarm</span></div>', names: ['d-ualert-pulse'] },
  { id: 'ephemeral .ep-spin .i', css: [D + 'dashboard-ephemeral.css'], html: `<button class="ep-ibtn ep-spin">${icon()}</button>`, names: ['ws-step-rot'] },
  { id: 'onboarding .wob-loading::before', css: [D + 'dashboard-onboarding.css'], html: '<p class="wob-loading">loading</p>', names: ['ws-step-rot'] },
  { id: 'onboarding .wob-attempt-text::before', css: [D + 'dashboard-onboarding.css'], html: '<p class="wob-attempt-text">trying</p>', names: ['ws-step-rot'] },
  { id: 'onboarding .wob-pulse', css: [D + 'dashboard-onboarding.css'], html: '<div style="display:flex"><span class="wob-pulse"></span></div>', names: ['ws-step-rot'] },
  { id: 'overview .d-ov-status-dot::after', css: [D + 'dashboard-overview-agents.css'], html: '<div style="display:flex"><span class="d-ov-status-dot" data-spinning="true"></span></div>', names: ['ws-step-rot'] },
  { id: 'tracker .tk-job-spin', css: [D + 'tracker.css'], html: '<div class="tk"><div data-job-id="j1" style="display:flex"><span class="tk-job-spin"></span></div></div>', names: ['ws-step-rot'] },
  { id: 'board-audit .li', css: [D + 'dashboard-board-audit.css'], html: `<div class="board-acts"><span class="board-audit" data-state="running">${icon('li')}</span></div>`, names: ['ws-step-rot'] },
  { id: 'claude-import .ci-step-dot', css: [D + 'dashboard-claude-import.css'], html: '<div class="ci-step-active" style="display:flex"><span class="ci-step-dot" style="display:inline-block;width:10px;height:10px;border-radius:50%"></span></div>', names: ['ci-spin'] },
  { id: 'rig-studio .rs-save-pulse', css: [D + 'dashboard-companion-rig-studio.css'], html: '<div style="display:flex"><span class="rs-save-pulse"></span></div>', names: ['rs-spin'] },
  { id: 'rig-studio .rs-spinner', css: [D + 'dashboard-companion-rig-studio.css'], html: '<div style="display:flex"><span class="rs-spinner"></span></div>', names: ['rs-spin'] },
  { id: 'login-gate .lg-spin', css: [D + 'login-gate.css'], html: '<div style="display:flex"><span class="lg-spin"></span></div>', names: ['lg-spin'] },
];

const CATEGORIES = ['blink.animations', 'devtools.timeline', 'disabled-by-default-devtools.timeline', 'blink'];
// Quiescence window: no page frame loop runs while it elapses, so any
// steady-state style recalc in it comes from a main-thread animation tick.
const IDLE_WINDOW_MS = 1000;
// A main-thread stepped animation restyles on every frame (~40 in the window);
// allow a couple of incidental restyles (font or layer settling) for the rest.
const MAX_COMPOSITED_RECALCS = 2;

async function probe(page, item, theme) {
  const css = BASE.concat(item.css).map(read).concat(item.inlineCss ? [item.inlineCss] : []).join('\n');
  const rootAttrs = `data-theme="${theme}"` + (item.rootClass ? ` class="${item.rootClass}"` : '');
  await page.setContent(`<!doctype html><html ${rootAttrs}><head><style>${css}</style></head><body><div id="host" style="padding:20px"></div></body></html>`);
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  await page.context().browser().startTracing(page, { categories: CATEGORIES });
  await page.evaluate(html => { document.getElementById('host').innerHTML = html; }, item.html);
  // testwait:allow-negative idle window measuring the absence of main-thread animation ticks
  await page.waitForTimeout(IDLE_WINDOW_MS);
  const live = await page.evaluate(() => {
    return {
      animations: document.getAnimations().filter(a => a.effect && a.effect.getComputedTiming().iterations === Infinity).map(a => ({
        name: a.animationName || a.id,
        playState: a.playState,
        pseudo: a.effect.pseudoElement || '',
        target: a.effect.target ? `${a.effect.target.tagName.toLowerCase()}.${String(a.effect.target.getAttribute('class') || '').trim().replace(/\s+/g, '.')}` : '',
        display: a.effect.target ? getComputedStyle(a.effect.target, a.effect.pseudoElement || null).display : '',
      })),
    };
  });
  const trace = JSON.parse((await page.context().browser().stopTracing()).toString('utf8'));
  const events = trace.traceEvents || trace;
  const begins = new Map(), failures = new Map();
  let firstTs = Infinity, lastTs = 0;
  for (const ev of events) {
    if (ev.name !== 'Animation') continue;
    const key = ev.id2 ? JSON.stringify(ev.id2) : String(ev.id);
    const data = (ev.args && ev.args.data) || {};
    if (ev.ph === 'b') begins.set(key, data);
    if (ev.ph === 'n' && data.compositeFailed !== undefined) {
      const prev = failures.get(key) || { compositeFailed: 0, unsupportedProperties: [] };
      prev.compositeFailed |= data.compositeFailed;
      for (const p of data.unsupportedProperties || []) if (!prev.unsupportedProperties.includes(p)) prev.unsupportedProperties.push(p);
      failures.set(key, prev);
    }
  }
  const recalcs = events.filter(ev => ev.name === 'UpdateLayoutTree' && ev.ph === 'X');
  for (const ev of recalcs) { firstTs = Math.min(firstTs, ev.ts); lastTs = Math.max(lastTs, ev.ts); }
  // Steady state: skip the mount recalcs in the first ~250ms after insertion
  // and count only recalcs that restyled at least one element (the probe's
  // own frame loop emits empty UpdateLayoutTree events every frame).
  const elementCount = ev => Number((ev.args && (ev.args.elementCount ?? (ev.args.data && ev.args.data.elementCount))) || 0);
  const inWindow = ev => ev.ts > firstTs + 250000 && ev.ts < firstTs + (IDLE_WINDOW_MS - 50) * 1000;
  const steady = recalcs.filter(ev => inWindow(ev) && elementCount(ev) > 0).length;
  const scheduled = events.filter(ev => ev.name === 'ScheduleStyleRecalculation' && inWindow(ev)).length;
  const layouts = events.filter(ev => ev.name === 'Layout' && ev.ph === 'X' && inWindow(ev)).length;
  const rows = [];
  for (const [key, data] of begins) {
    const fail = failures.get(key);
    rows.push({ name: data.name || data.displayName || '', node: data.nodeName || '', composited: !fail, compositeFailed: fail ? fail.compositeFailed : 0, unsupported: fail ? fail.unsupportedProperties : [] });
  }
  return { id: item.id, theme, live: live.animations, trace: rows, steadyRecalcs: steady, scheduledRecalcs: scheduled, steadyLayouts: layouts };
}

(async () => {
  const browser = await chromium.launch({ headless: true, executablePath: process.env.WS_CHROMIUM_EXECUTABLE || undefined });
  const results = [];
  try {
    const context = await browser.newContext({ viewport: { width: 640, height: 360 }, reducedMotion: 'no-preference' });
    applyDefaultTimeouts(context);
    const page = await context.newPage();
    for (const item of CASES) {
      if (!item.html) continue;
      results.push(await probe(page, item, 'dark'));
    }
  } finally {
    await browser.close();
  }
  const byId = new Map(CASES.map(c => [c.id, c]));
  if (process.env.WS_INDICATOR_PROBE_REPORT === '1') {
    for (const r of results) {
      const item = byId.get(r.id);
      const tag = item.control === 'idle' ? 'IDLE_CTRL ' : item.control === 'main-thread' ? 'MAIN_CTRL ' : item.leftover ? 'LEFTOVER ' : '';
      const trace = r.trace.map(t => `${t.name}@${t.node}:${t.composited ? 'cc' : `MAIN(0x${t.compositeFailed.toString(16)}${t.unsupported.length ? ' ' + t.unsupported.join('/') : ''})`}`).join(', ');
      const live = r.live.map(a => `${a.name}${a.pseudo}[${a.display},${a.playState}]`).join(', ');
      console.log(`${tag}${r.id} | recalcs=${r.steadyRecalcs} sched=${r.scheduledRecalcs} layouts=${r.steadyLayouts} | ${trace || '(no trace animation)'} | ${live || '(no live animation)'}`);
    }
  }
  for (const r of results) {
    const item = byId.get(r.id);
    if (item.control === 'idle') {
      assert.equal(r.live.length, 0, `${r.id}: expected 0 live animations, got ${r.live.length}`);
      assert.equal(r.trace.length, 0, `${r.id}: expected 0 trace animations, got ${r.trace.length}`);
      assert.ok(r.steadyRecalcs <= MAX_COMPOSITED_RECALCS, `${r.id}: ${r.steadyRecalcs} idle element restyles`);
      assert.equal(r.steadyLayouts, 0, `${r.id}: expected 0 idle layouts, got ${r.steadyLayouts}`);
      continue;
    }
    assert.ok(Array.isArray(item.names) && item.names.length > 0, `${r.id}: expected non-empty names list`);
    assert.ok(r.trace.length > 0, `${r.id}: expected non-empty trace rows`);
    for (const name of item.names) {
      const liveForName = r.live.filter(a => a.name === name);
      const runningForName = liveForName.filter(a => a.playState === 'running');
      assert.ok(runningForName.length > 0, `${r.id}: expected running ${name}, got ${r.live.map(a => `${a.name}:${a.playState}`).join(', ') || 'none'}`);
      assert.equal(runningForName.length, liveForName.length, `${r.id}: expected all ${name} animations running, got ${liveForName.map(a => a.playState).join(', ')}`);
      const traceForName = r.trace.filter(t => t.name === name);
      assert.ok(traceForName.length >= runningForName.length, `${r.id}: expected >= ${runningForName.length} trace row(s) for ${name}, got ${traceForName.length} (${r.trace.map(t => t.name).join(', ') || 'none'})`);
    }
    if (item.control === 'main-thread') {
      assert.ok(r.trace.some(t => item.names.includes(t.name) && !t.composited && t.compositeFailed !== 0 && t.unsupported.length > 0), `${r.id}: expected non-composited main-thread animation failure in trace`);
      assert.ok(r.steadyRecalcs > MAX_COMPOSITED_RECALCS, `${r.id}: expected > ${MAX_COMPOSITED_RECALCS} steady restyles from main-thread control, got ${r.steadyRecalcs}`);
      assert.ok(r.scheduledRecalcs > 0, `${r.id}: expected scheduled restyles from main-thread control, got ${r.scheduledRecalcs}`);
      assert.ok(r.steadyLayouts > 0, `${r.id}: expected steady Layout events from main-thread control, got ${r.steadyLayouts}`);
      continue;
    }
    if (item.leftover) continue;
    for (const t of r.trace) assert.ok(t.composited, `${r.id}: ${t.name} failed compositing 0x${t.compositeFailed.toString(16)} ${t.unsupported.join('/')}`);
    assert.ok(r.steadyRecalcs <= MAX_COMPOSITED_RECALCS, `${r.id}: ${r.steadyRecalcs} idle element restyles`);
    assert.equal(r.steadyLayouts, 0, `${r.id}: expected 0 idle layouts, got ${r.steadyLayouts}`);
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
