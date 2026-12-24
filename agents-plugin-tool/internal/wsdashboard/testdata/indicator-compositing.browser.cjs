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
const { readAssetSource } = require('./asset-source.cjs');

const root = path.join(__dirname, '..');
const cssCache = new Map();
const WB = '../wswhiteboard/assets/';
const D = 'assets/';
const DASHBOARD_CORE = ['dashboard.css', 'dashboard-status.css', 'dashboard-user-alert.css'];
const read = name => {
  if (!cssCache.has(name)) {
    const content = name === WB + 'ws-view.css'
      ? readAssetSource('wswhiteboard', 'ws-view.css')
      : name === WB + 'page-stream.css'
        ? readAssetSource('wswhiteboard', 'page-stream.css')
        : name === D + 'dashboard.css'
          ? DASHBOARD_CORE.map(part => fs.readFileSync(path.join(root, D + part), 'utf8')).join('')
          : (name === D + 'dashboard-conversation.css' || name === D + 'dashboard-composer.css' || name === D + 'dashboard-conv-trace.css')
            ? readAssetSource('wsdashboard', name.slice(D.length))
            : fs.readFileSync(path.join(root, name), 'utf8');
    cssCache.set(name, content);
  }
  return cssCache.get(name);
};
const BASE = [WB + 'page.css', WB + 'page-panels.css', D + 'dashboard.css', D + 'dashboard-motion.css'];
const icon = cls => `<svg class="i ${cls || ''}" viewBox="0 0 24 24"><path d="M4 12a8 8 0 1 1 8 8"/></svg>`;
const ring = extra => `<span class="ws-ring-svg-host" style="position:relative;display:inline-block;width:24px;height:24px;border-radius:7px">${extra}</span>`;
const ringTrack = '<svg class="ws-ring-svg" viewBox="0 0 24 24"><rect class="ws-ring-trk" x="0.75" y="0.75" width="22.5" height="22.5" rx="6.25" pathLength="80"/></svg>';
const ringSweep = part => ring(`${ringTrack}<span class="ws-ring-mask"><span class="ws-ring-${part}"></span></span>`);

// Each keyframe name identifies one element or pseudo-element in a trace.
// Mount siblings sharing a name separately so a trace row cannot cover both.
// The documented main-thread indicators are marked leftover.
const CASES = [
  { id: 'control (no animation)', css: [], html: '<span>idle</span>', targets: {}, control: 'idle' },
  {
    id: 'control (main-thread layout/restyle)',
    css: [],
    inlineCss: '@keyframes ws-probe-main-restyle { 0% { width: 12px; } 50% { width: 24px; } 100% { width: 12px; } } .ws-probe-main-restyle { display: inline-block; height: 8px; width: 12px; background: currentColor; animation: ws-probe-main-restyle 1s steps(8, end) infinite; }',
    html: '<span class="ws-probe-main-restyle"></span>',
    targets: { 'ws-probe-main-restyle': '.ws-probe-main-restyle' },
    control: 'main-thread',
  },
  { id: 'ws-spin-blocks', css: [], html: '<span class="ws-spin-blocks"><i></i><i></i><i></i></span>', targets: { 'ws-block-0': '.ws-spin-blocks > i:nth-child(1)', 'ws-block-1': '.ws-spin-blocks > i:nth-child(2)', 'ws-block-2': '.ws-spin-blocks > i:nth-child(3)' } },
  { id: 'ws-ring-head', css: [], html: ringSweep('head'), targets: { 'ws-ring-chase': '.ws-ring-head' } },
  { id: 'ws-ring-tail', css: [], html: ringSweep('tail'), targets: { 'ws-ring-chase': '.ws-ring-tail' } },
  { id: 'HUD approval', css: [D + 'dashboard-composer.css'], html: '<button class="hud-node" data-state="permission"><span class="hud-ring">' + ringTrack + '</span></button>', targets: { 'ws-perm-blink': '.hud-ring' } },
  { id: 'Exec stopping', css: [], html: '<div data-st="stopping"><span class="xring">' + ring(ringTrack + '<span class="ws-ring-mask ws-ring-permission-mask"><span class="ws-ring-permission"></span></span>') + '</span></div>', targets: { 'ws-ring-chase': '.ws-ring-permission' } },
  { id: '.spin', css: [], html: '<span class="spin"></span>', targets: { 'ws-step-rot': '.spin' } },
  { id: '.pulse', css: [], html: '<span class="pulse"></span>', targets: { 'ws-step-rot': '.pulse' } },
  { id: '.caret', css: [D + 'dashboard-conversation.css'], html: '<div>text<span class="caret"></span></div>', targets: { 'ws-caret-blink': '.caret' } },
  { id: 'rail .hb.perm::after', css: [D + 'dashboard-rail.css', D + 'dashboard-rail-tree.css'], rootClass: 'rail-open', html: '<div class="rail"><span class="hb perm" data-h="codex"></span></div>', targets: { 'ws-perm-blink': '.hb.perm::after' } },
  { id: 'rail unread approval', css: [D + 'dashboard-rail.css', D + 'dashboard-rail-tree.css'], rootClass: 'rail-open', html: '<div class="rail"><div class="rs attn"><span class="hiw"><span class="hb perm" data-h="codex"></span></span></div></div>', targets: { 'ws-perm-blink': '.rs.attn .hb.perm::after' } },
  { id: 'workpanel .wp-ic', css: [D + 'dashboard-workpanel.css'], html: '<button class="wp-act-btn" disabled><svg class="wp-ic" viewBox="0 0 24 24"><path d="M4 12a8 8 0 1 1 8 8"/></svg>Go</button>', targets: { 'ws-step-rot': '.wp-ic' } },
  { id: 'workpanel gal-dot.wait::after', css: [D + 'dashboard-convo-gallery.css', D + 'dashboard-workpanel.css'], html: '<div id="bgal"><span class="gal-dot sys wait" data-sys="workpanel" style="display:inline-block;width:24px;height:24px"></span></div>', targets: { 'ws-perm-blink': '.gal-dot.wait::after' } },
  { id: 'composer .ibadge.busy .istop', css: [D + 'dashboard-composer.css'], html: '<button class="ibadge busy"><span class="istop"></span>Stop</button>', targets: { 'ws-step-rot': '.ibadge.busy .istop' } },
  { id: 'composer .d-now::before', css: [D + 'dashboard-composer.css'], html: '<div class="tt-cmp" style="display:flex"><span class="d-now">NOW</span></div>', targets: { 'ws-wave8': '.d-now::before' } },
  { id: 'composer .xk-cur', css: [D + 'dashboard-composer.css'], html: '<div class="hud-node xk" data-state="running"><svg class="xk-glyph" viewBox="0 0 14 14" style="width:14px;height:14px"><path d="M2.2 4.3 5.6 7 2.2 9.7" fill="none" stroke="currentColor"/><rect class="xk-cur" x="7.2" y="9.1" width="4.4" height="1.5" rx="0.4" fill="currentColor"/></svg></div>', targets: { 'xk-cursor-blink': '.xk-cur' } },
  { id: 'composer .bg-cursor', css: [D + 'dashboard-composer.css'], html: '<button class="bgbadge active"><svg viewBox="0 0 16 16" style="width:16px;height:16px"><rect x="1.25" y="2.25" width="13.5" height="11.5" rx="2.5" fill="none" stroke="currentColor"/><rect class="bg-cursor" x="8.25" y="9.25" width="3.5" height="1.5" rx=".5" fill="currentColor"/></svg></button>', targets: { 'bg-term-cursor': '.bg-cursor' } },
  { id: 'exec-hud .xp-dot', css: [D + 'dashboard-exec-hud.css'], html: '<div style="display:flex"><span class="xp-dot" data-st="running"></span></div>', targets: { 'ws-step-rot': '.xp-dot' } },
  { id: 'exec-hud .xspinr', css: [D + 'dashboard-exec-hud.css'], html: '<button class="xbtn" style="display:inline-flex"><span class="xspinr"></span></button>', targets: { 'ws-step-rot': '.xspinr' } },
  { id: 'exec-hud .xout.live::after', css: [D + 'dashboard-exec-hud.css'], html: '<pre class="xout live"><span class="l">$ make</span></pre>', targets: { 'ws-caret-blink': '.xout.live::after' } },
  { id: 'exec-hud .xlive::before', css: [D + 'dashboard-exec-hud.css'], html: '<div class="xp-foot"><span class="xlive">live</span></div>', targets: { 'ws-wave8': '.xlive::before' } },
  { id: 'messenger .ws-cm-status-dot', css: [D + 'dashboard-companion-messenger.css'], html: '<div style="display:flex"><span class="ws-cm-status-dot" data-state="buzz" style="width:8px;height:8px"></span></div>', targets: { 'ws-wave8': '.ws-cm-status-dot' } },
  { id: 'holders .hd-tdot', css: [D + 'dashboard-holders.css'], html: '<div class="hd-pop"><span class="hd-trace" data-on="true"><span class="hd-tdot"></span>trace</span></div>', targets: { 'ws-wave8': '.hd-tdot' } },
  { id: 'holders .hd-spin .i', css: [D + 'dashboard-holders.css'], html: `<div class="hd-pop"><button class="hd-ibtn hd-spin">${icon()}</button></div>`, targets: { 'ws-step-rot': '.hd-spin .i' } },
  { id: 'preview .pv-refresh-dot', css: [D + 'dashboard-preview-track.css'], html: '<button class="pv-refresh-btn" data-tracking="true" style="display:inline-flex"><span class="pv-refresh-dot"></span>r</button>', targets: { 'ws-wave8': '.pv-refresh-dot' } },
  { id: 'rail-overlays .rhc-dot', css: [D + 'dashboard-rail-overlays.css'], html: '<div style="display:flex"><span class="rhc-dot"></span></div>', targets: { 'ws-wave8': '.rhc-dot' } },
  { id: 'rail-overlays .rhc-live i', css: [D + 'dashboard-rail-overlays.css'], html: '<div style="display:flex"><span class="rhc-live"><i></i>live</span></div>', targets: { 'ws-wave8': '.rhc-live i' } },
  { id: 'git .ia.busy .i', css: [D + 'dashboard-git.css'], html: `<div class="gwin"><button class="ia busy">${icon()}</button></div>`, targets: { 'ws-step-rot': '.ia.busy .i' } },
  { id: 'git .dskel i', css: [D + 'dashboard-git.css'], html: '<div class="dskel" style="width:200px"><i></i></div>', targets: { 'ws-shimmer8-slide': '.dskel i::after' } },
  { id: 'gitpage .gact.busy .i', css: [D + 'dashboard-gitpage.css'], html: `<div class="gp-page"><button class="gact busy">${icon()}</button></div>`, targets: { 'ws-step-rot': '.gact.busy .i' } },
  { id: 'gitpage .gp-mode-dot', css: [D + 'dashboard-gitpage.css'], html: '<span class="gp-mode" data-mode="scanning" style="display:inline-flex"><span class="gp-mode-dot"></span>scan</span>', targets: { 'ws-step-rot': '.gp-mode-dot' } },
  { id: 'gitpage .gp-scan-prog', css: [D + 'dashboard-gitpage.css'], html: `<button class="gp-scan" data-scan="busy"><span class="gp-scan-prog"></span><span class="gp-scan-ic">${icon()}</span></button>`, targets: { 'ws-scan-sweep': '.gp-scan-prog::after', 'ws-step-rot': '.gp-scan-ic .i' } },
  { id: 'gitpage .gp-wt-scan::before', css: [D + 'dashboard-gitpage.css'], html: '<div class="gp-page"><span class="wtsize gp-wt-scan">12 MB</span></div>', targets: { 'ws-step-rot': '.gp-wt-scan::before' } },
  { id: 'account .acc-pi-prog-bar', css: [D + 'dashboard-settings-account.css'], html: '<div class="acc-pi-prog" style="width:200px;height:6px;position:relative"><span class="acc-pi-prog-bar is-indeterminate"></span></div>', targets: { 'ws-scan-sweep': '.acc-pi-prog-bar::after' } },
  { id: 'tiers .skel i', css: [D + 'dashboard-settings-tiers.css'], html: '<div class="tr-card"><div class="skel"><i style="display:block;width:200px"></i></div></div>', targets: { 'ws-shimmer8-slide': '.skel i::after' } },
  { id: 'tiers .pulse', css: [D + 'dashboard-settings-tiers.css'], html: '<div class="tr-card" style="display:flex"><span class="pulse"></span></div>', targets: { 'ws-step-rot': '.pulse' } },
  { id: 'tiers-graph .wire.lit', css: [D + 'dashboard-settings-tiers.css', D + 'dashboard-settings-tiers-graph.css'], html: '<div class="tr-card"><svg class="wires" width="200" height="40"><path class="wire vivid fixed exc lit" d="M0 10H200"/><path class="wire neutral dash lit" d="M0 30H200"/></svg></div>', targets: {}, control: 'idle' },
  { id: 'tiers-graph .dz-ok', css: [D + 'dashboard-settings-tiers.css', D + 'dashboard-settings-tiers-graph.css'], html: '<div class="tr-card dragging"><span class="dz-ok" style="display:block;width:120px;height:20px"></span></div>', targets: { 'ws-shimmer8': '.dz-ok' }, leftover: true },
  { id: 'tiers-graph .rubber-path', css: [D + 'dashboard-settings-tiers.css', D + 'dashboard-settings-tiers-graph.css'], html: '<div class="tr-card"><svg width="200" height="40"><path class="rubber-path" d="M0 20H200"/></svg></div>', targets: { 'ws-edge-march': '.rubber-path' }, leftover: true },
  { id: 'voice .cvox::after eq8', css: [D + 'dashboard-voice.css'], html: '<button class="cvox" data-state="recording" style="position:relative;width:28px;height:28px"></button>', targets: { 'ws-eq8': '.cvox::after' }, leftover: true },
  { id: 'voice .cvox::after rot', css: [D + 'dashboard-voice.css'], html: '<button class="cvox" data-state="transcribing" style="position:relative;width:28px;height:28px"></button>', targets: { 'ws-step-rot': '.cvox::after' } },
  { id: 'voice .cvox-dot eq8', css: [D + 'dashboard-voice.css'], html: '<div class="cvox-cap" data-state="recording" style="display:flex"><span class="cvox-dot"></span></div>', targets: { 'ws-eq8': '.cvox-dot' }, leftover: true },
  { id: 'voice .cvox-dot rot', css: [D + 'dashboard-voice.css'], html: '<div class="cvox-cap" data-state="transcribing" style="display:flex"><span class="cvox-dot"></span></div>', targets: { 'ws-step-rot': '.cvox-dot' } },
  { id: 'voice span listening::after', css: [D + 'dashboard-voice.css'], html: '<div style="position:relative"><span data-voice-span="listening" data-label="rec">hello</span></div>', targets: { 'ws-eq8': '[data-voice-span="listening"]::after' }, leftover: true },
  { id: 'voice span refining::after', css: [D + 'dashboard-voice.css'], html: '<div style="position:relative"><span data-voice-span="refining" data-label="ref">hello</span></div>', targets: { 'ws-step-rot': '[data-voice-span="refining"]::after' } },
  { id: 'bpc mic eq8', css: [WB + 'page-bpc.css'], html: '<button class="bpc-mic" data-state="recording" style="position:relative;width:28px;height:28px"></button>', targets: { 'ws-eq8': '.bpc-mic::after' }, leftover: true },
  { id: 'bpc .bpc-vdot eq8', css: [WB + 'page-bpc.css'], html: '<div class="bpc-voice-pill" data-state="recording" style="display:flex"><span class="bpc-vdot"></span>rec</div>', targets: { 'ws-eq8': '.bpc-vdot' }, leftover: true },
  { id: 'bpc mic rot', css: [WB + 'page-bpc.css'], html: '<button class="bpc-mic" data-state="transcribing" style="position:relative;width:28px;height:28px"></button>', targets: { 'ws-step-rot': '.bpc-mic::after' } },
  { id: 'stream .wb-history-spin', css: [WB + 'page-stream.css'], html: '<div class="wb-history-placeholder"><span class="wb-history-spin"></span></div>', targets: { 'ws-step-rot': '.wb-history-spin' } },
  { id: 'stream .gap-gutter::after', css: [WB + 'page-stream.css'], html: '<div class="history-gap" data-loading><span class="gap-gutter"></span></div>', targets: { 'ws-step-rot': '.gap-gutter::after' } },
  { id: 'stream .entry-body lazy::before', css: [WB + 'page-stream.css'], html: '<div class="entry-body" data-lazy data-loading style="width:300px"></div>', targets: { 'ws-shimmer8': '.entry-body::before' }, leftover: true },
  { id: 'ws-view .wsv-edge-active', css: [WB + 'ws-view.css'], html: '<div class="wsv-mmd-svg"><svg width="200" height="40"><path class="wsv-edge-active" d="M0 20H200"/></svg></div>', targets: { 'ws-edge-march': '.wsv-edge-active' }, leftover: true },
  { id: 'locks .lk-m-pulse', css: [D + 'dashboard-locks.css'], html: '<div style="display:flex"><span class="lk-m-pulse"></span></div>', targets: { 'lk-m-pulse': '.lk-m-pulse' } },
  { id: 'dashboard .d-ualert-badge::before', css: [], html: '<div class="d-ualert-alarm"><span class="d-ualert-badge">alarm</span></div>', targets: { 'd-ualert-pulse': '.d-ualert-badge::before' } },
  { id: 'ephemeral .ep-spin .i', css: [D + 'dashboard-ephemeral.css'], html: `<button class="ep-ibtn ep-spin">${icon()}</button>`, targets: { 'ws-step-rot': '.ep-spin .i' } },
  { id: 'onboarding .wob-loading::before', css: [D + 'dashboard-onboarding.css'], html: '<p class="wob-loading">loading</p>', targets: { 'ws-step-rot': '.wob-loading::before' } },
  { id: 'onboarding .wob-attempt-text::before', css: [D + 'dashboard-onboarding.css'], html: '<p class="wob-attempt-text">trying</p>', targets: { 'ws-step-rot': '.wob-attempt-text::before' } },
  { id: 'onboarding .wob-pulse', css: [D + 'dashboard-onboarding.css'], html: '<div style="display:flex"><span class="wob-pulse"></span></div>', targets: { 'ws-step-rot': '.wob-pulse' } },
  { id: 'overview .d-ov-status-dot::after', css: [D + 'dashboard-overview-agents.css'], html: '<div style="display:flex"><span class="d-ov-status-dot" data-spinning="true"></span></div>', targets: { 'ws-step-rot': '.d-ov-status-dot::after' } },
  { id: 'tracker .tk-job-spin', css: [D + 'tracker.css'], html: '<div class="tk"><div data-job-id="j1" style="display:flex"><span class="tk-job-spin"></span></div></div>', targets: { 'ws-step-rot': '.tk-job-spin' } },
  { id: 'board-audit .li', css: [D + 'dashboard-board-audit.css'], html: `<div class="board-acts"><span class="board-audit" data-state="running">${icon('li')}</span></div>`, targets: { 'ws-step-rot': '.board-audit .li' } },
  { id: 'claude-import .ci-step-dot', css: [D + 'dashboard-claude-import.css'], html: '<div class="ci-step-active" style="display:flex"><span class="ci-step-dot" style="display:inline-block;width:10px;height:10px;border-radius:50%"></span></div>', targets: { 'ci-spin': '.ci-step-dot' } },
  { id: 'rig-studio .rs-save-pulse', css: [D + 'dashboard-companion-rig-studio.css'], html: '<div style="display:flex"><span class="rs-save-pulse"></span></div>', targets: { 'rs-spin': '.rs-save-pulse' } },
  { id: 'rig-studio .rs-spinner', css: [D + 'dashboard-companion-rig-studio.css'], html: '<div style="display:flex"><span class="rs-spinner"></span></div>', targets: { 'rs-spin': '.rs-spinner' } },
  { id: 'login-gate .lg-spin', css: [D + 'login-gate.css'], html: '<div style="display:flex"><span class="lg-spin"></span></div>', targets: { 'lg-spin': '.lg-spin' } },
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
  const live = await page.evaluate(targets => {
    const expected = new Map();
    for (const [name, selector] of Object.entries(targets)) {
      const [element, pseudo] = selector.split('::');
      const nodes = document.getElementById('host').querySelectorAll(element);
      if (nodes.length !== 1) throw new Error(`Expected one ${selector} for ${name}, found ${nodes.length}`);
      expected.set(name, { node: nodes[0], pseudo: pseudo ? '::' + pseudo : '' });
    }
    return {
      animations: document.getAnimations().filter(a => a.effect && a.effect.getComputedTiming().iterations === Infinity).map(a => ({
        name: a.animationName || a.id,
        playState: a.playState,
        matchesTarget: expected.get(a.animationName || a.id)?.node === a.effect.target &&
          expected.get(a.animationName || a.id)?.pseudo === (a.effect.pseudoElement || ''),
        pseudo: a.effect.pseudoElement || '',
        target: a.effect.target ? `${a.effect.target.tagName.toLowerCase()}.${String(a.effect.target.getAttribute('class') || '').trim().replace(/\s+/g, '.')}` : '',
        display: a.effect.target ? getComputedStyle(a.effect.target, a.effect.pseudoElement || null).display : '',
      })),
    };
  }, item.targets);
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

function assertTargets(item, r) {
  const targets = Object.entries(item.targets);
  assert.ok(targets.length > 0, `${r.id}: expected non-empty targets`);
  for (const [name, selector] of targets) {
    const label = `${r.id}: ${name} on ${selector}`;
    const live = r.live.filter(a => a.name === name);
    assert.ok(live.length > 0, `${label} missing live animation`);
    assert.equal(live.length, 1, `${label} has ${live.length} live instances, isolate same-name targets`);
    assert.ok(live[0].matchesTarget, `${label} found on ${live[0].target}${live[0].pseudo} instead`);
    assert.equal(live[0].playState, 'running', `${label} is ${live[0].playState}`);
    // Names are unique within a fixture, so each requires a distinct Blink row.
    assert.ok(r.trace.some(t => t.name === name), `${label} missing trace row, got ${r.trace.map(t => t.name).join(', ') || 'none'}`);
  }
}

const SUPPRESS = ['.rhc-dot', '.rhc-live i', '.ws-ring-head', '.ws-ring-tail'];

async function checkSuppression(page, selector) {
  const item = CASES.find(c => Object.values(c.targets).includes(selector));
  assert.ok(item, `Missing suppression fixture for ${selector}`);
  const [name] = Object.keys(item.targets);
  assert.deepEqual(item.targets, { [name]: selector }, `Expected isolated fixture for ${selector}`);
  const inlineCss = `${item.inlineCss || ''}\n${selector} { animation: none !important; }`;
  const r = await probe(page, { ...item, inlineCss }, 'dark');
  assert.equal(r.live.length, 0, `${selector} suppression left live animations`);
  assert.equal(r.trace.length, 0, `${selector} suppression left trace rows`);
  assert.throws(() => assertTargets(item, r), {
    name: 'AssertionError',
    code: 'ERR_ASSERTION',
    message: `${item.id}: ${name} on ${selector} missing live animation`,
  });
}

(async () => {
  const browser = await chromium.launch({ headless: true, executablePath: process.env.WS_CHROMIUM_EXECUTABLE || undefined });
  const results = [];
  try {
    const context = await browser.newContext({ viewport: { width: 640, height: 360 }, reducedMotion: 'no-preference' });
    applyDefaultTimeouts(context);
    const page = await context.newPage();
    for (const item of CASES) {
      results.push(await probe(page, item, 'dark'));
    }
    for (const selector of SUPPRESS) await checkSuppression(page, selector);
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
    assertTargets(item, r);
    if (item.control === 'main-thread') {
      assert.ok(r.trace.some(t => Object.hasOwn(item.targets, t.name) && !t.composited && t.compositeFailed !== 0 && t.unsupported.length > 0), `${r.id}: expected non-composited main-thread animation failure in trace`);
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
  const converted = results.filter(r => !byId.get(r.id).control && !byId.get(r.id).leftover);
  const count = converted.reduce((n, r) => n + Object.keys(byId.get(r.id).targets).length, 0);
  console.log(`Checked ${results.length} cases, ${count} running compositor targets across ${converted.length} cases. Suppression rejected for ${SUPPRESS.join(', ')}.`);
})().catch(err => { console.error(err); process.exitCode = 1; });
