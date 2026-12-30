// Real daemon pages; the specimen panel adds states/slots, never motion CSS.
// Node samples CSS externally: no test rAF/timer is installed in the renderer.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { setTimeout: delay } = require('node:timers/promises');
const { chromium } = require(process.env.WS_PLAYWRIGHT_REAL_MODULE || process.env.WS_PLAYWRIGHT_MODULE);
const base = process.env.MOTION_BASE;
const shots = process.env.WS_MOTION_SHOTS_DIR;
const discrete = /^(?:steps\(\d+(?:,\s*(?:end|start|jump-end|jump-start))?\)|step-end)$/;
if (shots) fs.mkdirSync(shots, { recursive: true });

async function shot(page, name, selector) {
  if (!shots) return;
  const options = { path: path.join(shots, name), animations: 'allow' };
  if (selector) await page.locator(selector).screenshot(options);
  else await page.screenshot({ ...options, fullPage: true });
  console.log('PNG ' + options.path);
}
async function styles(page, selector, pseudo = null) {
  return page.locator(selector).first().evaluate((el, pseudo) => {
    const s = getComputedStyle(el, pseudo), r = el.getBoundingClientRect();
    return Object.fromEntries([
      ...['transform', 'animationName', 'animationTimingFunction', 'animationDuration', 'animationDelay',
        'animationPlayState', 'animationIterationCount', 'opacity', 'stroke', 'strokeOpacity',
        'strokeWidth', 'strokeDasharray', 'strokeDashoffset', 'filter', 'fontWeight',
        'maskImage', 'webkitMaskImage', 'borderTopWidth', 'borderRightWidth', 'backgroundImage',
        'maskComposite', 'webkitMaskComposite', 'width', 'height', 'display', 'backgroundSize', 'backgroundPosition', 'color', 'rotate'].map(k => [k, s[k]]),
      ['boxWidth', r.width], ['boxHeight', r.height], ['phase', s.getPropertyValue('--ws-phase')],
    ]);
  }, pseudo);
}
async function animation(page, selector, name, duration, pseudo) {
  const s = await styles(page, selector, pseudo);
  assert.equal(s.animationName, name, selector + ' ' + JSON.stringify(s));
  assert.match(s.animationTimingFunction, discrete, selector);
  assert.equal(s.animationDuration, duration, selector);
  assert.equal(s.animationPlayState, 'running', selector);
  return s;
}
async function verifyCompactVoiceGeometry(page) {
  const states = await page.evaluate(() => {
    const foot = document.querySelector('.composer > .cfoot');
    const slot = document.querySelector('#cvox-slot');
    const button = document.querySelector('#cvox.cvox');
    if (!foot || !slot || !button) throw new Error('compact composer voice geometry fixture');
    const root = document.documentElement;
    const originalCompact = root.getAttribute('data-compact');
    root.setAttribute('data-compact', '1');
    const original = {
      footHidden: foot.hidden,
      slotHidden: slot.hidden,
      buttonHidden: button.hidden,
      state: button.getAttribute('data-state'),
    };
    foot.hidden = false;
    slot.hidden = false;
    button.hidden = false;
    const result = ['recording', 'transcribing'].map(state => {
      button.dataset.state = state;
      const br = button.getBoundingClientRect();
      const fr = foot.getBoundingClientRect();
      const s = getComputedStyle(button, '::after');
      const left = br.left + parseFloat(s.left) + parseFloat(s.marginLeft);
      const top = br.top + parseFloat(s.top) + parseFloat(s.marginTop);
      const right = left + parseFloat(s.width);
      const bottom = top + parseFloat(s.height);
      return {
        state,
        button: { left: br.left, top: br.top, right: br.right, bottom: br.bottom, width: br.width, height: br.height },
        foot: { left: fr.left, top: fr.top, right: fr.right, bottom: fr.bottom, height: fr.height },
        pseudo: { left, top, right, bottom, width: parseFloat(s.width), height: parseFloat(s.height), inset: s.inset },
        centerDelta: { x: Math.abs((left + right) / 2 - (br.left + br.right) / 2), y: Math.abs((top + bottom) / 2 - (br.top + br.bottom) / 2) },
        overflow: getComputedStyle(foot).overflow,
      };
    });
    foot.hidden = original.footHidden;
    slot.hidden = original.slotHidden;
    button.hidden = original.buttonHidden;
    if (original.state === null) button.removeAttribute('data-state');
    else button.setAttribute('data-state', original.state);
    if (originalCompact === null) root.removeAttribute('data-compact');
    else root.setAttribute('data-compact', originalCompact);
    return result;
  });
  for (const r of states) {
    assert.equal(r.button.width, 24, r.state + ' compact cvox width');
    assert.equal(r.button.height, 24, r.state + ' compact cvox height');
    assert.equal(r.foot.height, 24, r.state + ' compact cfoot height');
    assert.equal(r.overflow, 'hidden', r.state + ' compact cfoot clipping');
    assert.equal(r.pseudo.inset, '0px', r.state + ' compact cvox pseudo inset');
    assert.ok(r.centerDelta.x <= 0.01 && r.centerDelta.y <= 0.01, r.state + ' compact cvox centered');
    for (const edge of ['left', 'top']) assert.ok(r.pseudo[edge] > r.button[edge] && r.pseudo[edge] > r.foot[edge], r.state + ' pseudo starts inside ' + edge);
    for (const edge of ['right', 'bottom']) assert.ok(r.pseudo[edge] < r.button[edge] && r.pseudo[edge] < r.foot[edge], r.state + ' pseudo ends inside ' + edge);
  }
}
async function staticIndicator(page, selector, pseudo) {
  const s = await styles(page, selector, pseudo);
  assert.equal(s.animationName, 'none', selector);
  return s;
}
function visible(s, label) {
  assert.ok(Number(s.opacity) > 0 && s.display !== 'none', label + ' visible frozen frame');
  if (s.stroke && s.stroke !== 'none') {
    assert.ok(parseFloat(s.strokeWidth) > 0 && Number(s.strokeOpacity) > 0, label + ' visible stroke');
  }
}
async function masked(page, selector, name = 'ws-step-rot', pseudo) {
  const s = await animation(page, selector, name, '0.75s', pseudo);
  const mask = s.maskImage === 'none' ? s.webkitMaskImage : s.maskImage;
  assert.match(mask, /data:image\/svg\+xml/, selector + ' SVG mask');
  const svg = decodeURIComponent(mask);
  assert.equal((svg.match(/<path /g) || []).length, 6, selector + ' six segments');
  const floors = [...svg.matchAll(/opacity="([\d.]+)"/g)].map(m => Number(m[1]));
  assert.equal(floors.length, 6);
  assert.ok(Math.min(...floors) >= .24, selector + ' dim floor');
  assert.equal(s.borderTopWidth, '0px', selector + ' no border arc');
  assert.equal(s.borderRightWidth, '0px', selector + ' no border arc');
  assert.ok(parseFloat(s.width) >= 9 && parseFloat(s.width) <= 24, selector + ' 9–24px');
  return s;
}
const ringActive = '.ws-ring-head, .ws-ring-tail';
const freezeProbes = [
  ['#motion-panel .ws-ring-head'], ['#motion-panel .ws-ring-tail'],
  ['#motion-panel .pulse'], ['#motion-panel .dskel i', '::after'], ['#motion-panel .cvox[data-state="recording"]', '::after'], ['#motion-panel [data-voice-span="listening"]', '::after'],
  ['#motion-panel .spin'], ['#motion-panel .tk-job-spin'], ['#motion-panel .xspinr'],
  ['#motion-panel .wb-history-spin'], ['#motion-panel .d-ov-status-dot', '::after'],
  ['#motion-panel .ws-spin-blocks > i:nth-child(1)'],
  ['#motion-panel .ws-spin-blocks > i:nth-child(2)'],
  ['#motion-panel .ws-spin-blocks > i:nth-child(3)'],
];

// Probe the actual layer in each layout, including pseudo-elements.
async function verifyApprovals(page, state) {
  const probes = await page.locator('#motion-panel').evaluate(panel =>
    [...panel.querySelectorAll('.hb.perm, .hud-node[data-state="permission"] .hud-ring, .gal-dot.wait')].map(el => {
      const style = getComputedStyle(el, el.matches('.hud-ring') ? null : '::after');
      return {
        name: style.animationName, play: style.animationPlayState, timing: style.animationTimingFunction,
        duration: style.animationDuration, iterations: style.animationIterationCount,
        transform: style.transform, opacity: style.opacity, width: el.offsetWidth, height: el.offsetHeight,
        radius: style.borderRadius, dot: el.matches('.gal-dot') && [style.width, style.height, style.boxShadow],
      };
    }));
  assert.deepEqual(probes.map(p => [p.width, p.height]), [
    [24, 24], [24, 15], [19, 12], [24, 15], [22, 22], [32, 32], [24, 24], [24, 24],
  ]);
  assert.deepEqual(probes.slice(1, 5).map(p => p.radius), ['7px', '6px', '9.5px', '8.5px']);
  for (const p of probes) {
    assert.equal(p.transform, 'none');
    if (p.dot) {
      assert.equal(p.radius, '50%');
      assert.deepEqual(p.dot.slice(0, 2), ['7px', '7px']);
      assert.match(p.dot[2], /0px 0px 0px 1\.5px/);
    }
    if (state === 'reduced motion') {
      assert.equal(p.name, 'none');
      assert.equal(p.opacity, '1');
    } else {
      assert.equal(p.name, 'ws-perm-blink');
      assert.equal(p.play, state);
      assert.equal(p.duration, '1s');
      assert.equal(p.iterations, 'infinite');
      assert.match(p.timing, /^(step-end|steps\(1(, end)?\))$/);
    }
  }
}

// Seek paused CSS animations so the two plateaus and their boundary are deterministic.
async function verifyApprovalCycle(page, theme) {
  for (const ms of [0, 499, 500, 999, 1000]) {
    const sample = await page.locator('#motion-panel').evaluate((panel, ms) => {
      const blinks = panel.getAnimations({ subtree: true }).filter(a => a.animationName === 'ws-perm-blink');
      for (const a of blinks) a.currentTime = ms;
      const row = panel.querySelector('#motion-unread');
      const wash = getComputedStyle(row, '::before'), badge = getComputedStyle(row.querySelector('.hb'));
      return {
        opacity: blinks.map(a => getComputedStyle(a.effect.target, a.effect.pseudoElement).opacity),
        wash: [wash.animationName, wash.opacity, wash.backgroundColor],
        outline: [badge.animationName, badge.outlineWidth, badge.outlineStyle, badge.outlineColor],
      };
    }, ms);
    assert.deepEqual(sample.opacity, Array(8).fill(ms >= 500 && ms < 1000 ? '0.18' : '1'));
    const amber = theme === 'dark' ? 'rgb(245, 158, 11)' : 'rgb(217, 119, 6)';
    assert.deepEqual(sample.wash, ['none', '0.16', amber]);
    assert.deepEqual(sample.outline, ['none', '2px', 'solid', amber]);
    if (ms === 0 || ms === 500) await shot(page, 'approval-' + theme + '-' + ms + '.png', '#motion-panel');
  }
  const cleared = await page.locator('#motion-unread').evaluate(row => {
    const badge = row.querySelector('.hb');
    row.classList.remove('attn');
    const ring = getComputedStyle(badge, '::after');
    const result = [getComputedStyle(row, '::before').content, getComputedStyle(badge).outlineStyle,
      ring.animationName, ring.top, ring.opacity];
    row.classList.add('attn');
    return result;
  });
  assert.deepEqual(cleared, ['none', 'none', 'ws-perm-blink', '-2.5px', '1']);
}

async function verifyFreeze(page, mode) {
  await verifyApprovals(page, mode === 'reduced motion' ? mode : 'paused');
  for (const [selector, pseudo] of freezeProbes) {
    const s = await styles(page, selector, pseudo);
    assert.equal(s.animationPlayState, 'paused', mode + ' ' + selector);
    assert.notEqual(s.animationName, 'none', mode + ' retains motion geometry');
    visible(s, selector);
  }
}

// Capture callback execution, not just registration. Whitelist only named,
// inspectable app maintenance functions after the fixture has settled.
function installTimerAudit() {
  window.__motionAudit = { active: false, calls: {} };
  for (const name of ['requestAnimationFrame', 'setInterval', 'setTimeout']) {
    const original = window[name].bind(window);
    window[name] = function(fn, ...args) {
      if (typeof fn !== 'function') return original(fn, ...args);
      const source = Function.prototype.toString.call(fn);
      const stack = new Error().stack;
      return original(function(...values) {
        const audit = window.__motionAudit;
        if (audit.active) {
          const key = name + ':' + source;
          const row = audit.calls[key] ||= { api: name, source, stack, count: 0 };
          row.count++;
        }
        return fn.apply(this, values);
      }, ...args);
    };
  }
}

async function buildPanel(page, railHTML) {
  await page.evaluate(railHTML => {
    document.documentElement.classList.add('rail-open');
    const panel = document.createElement('main');
    panel.id = 'motion-panel';
    // Layout only; every indicator's geometry/color/motion is production CSS.
    panel.style.cssText = 'position:fixed;inset:40px 24px auto;z-index:9999;padding:28px;background:var(--wb-card);color:var(--wb-fg);border-radius:12px;box-shadow:var(--wb-shadow-hi);font:14px system-ui;max-width:1180px';
    panel.innerHTML = '<h2 style="margin:0 0 24px">1A · 2C · 3D @ 8 fps — production surfaces</h2>';
    function row(label) {
      const r = document.createElement('section');
      r.style.cssText = 'display:flex;align-items:center;gap:22px;min-height:68px;position:relative';
      const title = document.createElement('b');
      title.textContent = label; title.style.cssText = 'width:160px;flex:none;font-size:12px';
      r.append(title); panel.append(r); return r;
    }
    const hud = row('1A · Agent tree');
    const island = document.getElementById('agisland');
    const clone = island.cloneNode(true);
    clone.removeAttribute('hidden');
    clone.querySelectorAll('[hidden]').forEach(e => { if (!e.closest('#agpop')) e.hidden = false; });
    // The focused collage preserves the six production-built HUD buttons.
    const stateStrip = document.createElement('div');
    stateStrip.style.cssText = 'display:flex;gap:22px;align-items:center';
    stateStrip.id = 'motion-agisland';
    clone.querySelectorAll('.hud-node').forEach(e => {
      const cell = document.createElement('span');
      cell.style.cssText = 'display:inline-flex;align-items:center;gap:6px;font-size:11px';
      cell.append(e, document.createTextNode(e.dataset.state)); stateStrip.append(cell);
    });
    hud.append(stateStrip);
    const exec = row('1A · Exec HUD');
    document.querySelectorAll('.xgroup .xslot .xnode[data-xid]').forEach(e => exec.append(e.cloneNode(true)));
    const stopping = exec.querySelector('.xnode[data-st="running"]').cloneNode(true);
    stopping.dataset.st = 'stopping';
    stopping.querySelectorAll('.ws-ring-head,.ws-ring-tail').forEach(e => e.remove());
    exec.append(stopping);
    // Successful jobs leave the live strip immediately. Use the same terminal
    // node geometry for the static success specimen.
    const ok = exec.querySelector('.xnode[data-st="failed"]').cloneNode(true);
    ok.dataset.st = 'ok';
    ok.dataset.xid = 'motion-ok';
    const check = ok.querySelector('.xbadge');
    check.className = 'xbadge ok'; check.textContent = '✓';
    exec.append(ok);
    const rail = row('1A / 2C · Session rail');
    rail.className = 'rail';
    rail.style.cssText += ';flex-direction:row;width:auto;max-width:none;inset:auto';
    const source = document.createElement('div'); source.innerHTML = railHTML;
    const lead = source.querySelector('.hb:has(.hbr)');
    if (!lead) throw new Error('production rail did not render a working hbr');
    lead.removeAttribute('hidden');
    rail.append(lead);
    const small = lead.cloneNode(true); small.classList.add('sm');
    small.querySelector('.hbr').classList.add('kidorb');
    rail.append(small);
    const perm = lead.cloneNode(true); perm.classList.add('perm');
    perm.querySelector('.hbr').remove(); rail.append(perm);
    const mini = perm.cloneNode(true); mini.classList.add('sm'); rail.append(mini);
    const unread = document.createElement('span');
    unread.className = 'rs attn'; unread.id = 'motion-unread';
    unread.style.padding = '10px'; unread.append(perm.cloneNode(true)); rail.append(unread);
    const crowned = document.createElement('span');
    crowned.className = 'hiw';
    const square = perm.cloneNode(true);
    square.style.cssText = 'width:22px;height:22px;--hb-r:6px;border-radius:var(--hb-r)';
    const crown = 'M1.6 9.1 1.1 3.3 4.3 5.9 7 1.7 9.7 5.9 12.9 3.3 12.4 9.1Z';
    crowned.innerHTML = '<span class="sq-ov"><svg viewBox="0 0 14 12"><path class="halo" d="' + crown + ' M2.1 10.6h9.8"/><path class="glyph" d="' + crown + '"/><rect class="glyph" x="2" y="9.9" width="10" height="1.3" rx=".65"/></svg></span>';
    crowned.prepend(square); rail.append(crowned);
    const approval = row('B1 · Permission');
    const large = stateStrip.querySelector('.hud-node[data-state="permission"]').cloneNode(true);
    large.style.cssText = 'width:32px;height:32px;border-radius:9px';
    large.querySelector('.hud-emblem').style.cssText = 'width:24px;height:24px;border-radius:6px';
    approval.append(large);
    const slot = document.querySelector('#bgal .gal-dot.sys[data-sys="workpanel"]');
    for (const id of ['bgal', 'conv-right-group']) {
      const host = document.createElement('div');
      host.id = id;
      if (id === 'conv-right-group') host.className = 'conv-strip';
      const dot = slot.cloneNode(true);
      dot.classList.add('wait'); host.append(dot); approval.append(host);
    }
    rail.insertAdjacentHTML('beforeend', '<span class="sbn"><i class="i">♟</i><sub class="d-sbn-sub">×4</sub></span><span class="ebn"><i class="i">&gt;_</i><sub class="d-ebn-sub">×1</sub></span><span class="rs attn"><span class="qbn"></span>needs attention</span>');
    row('3D · Digital rings').innerHTML += '<span class="spin"></span><span class="sess"><span class="spin"></span></span><span class="agp-act"><span class="spin"></span></span><span class="tk"><i class="tk-job-spin"></i></span><span class="xbtn"><i class="xspinr"></i></span><span class="wb-history-placeholder"><i class="wb-history-spin"></i></span><span class="d-ov-status-dot" data-spinning="true"></span><span class="ws-spin-blocks"><i></i><i></i><i></i></span>';
    row('4 · Active states').innerHTML += '<i class="pulse"></i><i class="caret"></i><span class="xout live">stream</span><button class="cvox" data-state="recording">●</button><button class="cvox" data-state="transcribing">T</button><span data-voice-span="listening" data-label="listening">voice</span><button class="cvox" data-state="idle">idle</button><button class="cvox" data-state="saturated">full</button><span data-voice-span="idle">idle</span>';
    row('4 · Scan / skeleton').innerHTML += '<div class="gp-scan" data-scan="busy" style="width:100px"><i class="gp-scan-prog"></i></div><div class="dskel" style="width:100px"><i></i></div><span class="entry-body" data-lazy data-loading style="width:80px;height:15px"></span><div class="oq-pill"><button class="oq-unread">3 new</button></div>';
    row('4 · Ambient static').innerHTML += '<i class="dc-grant-dot"></i><span class="ep-trigger" data-state="on"><i class="ep-dot"></i></span><span class="ep-st ep-st-on"></span><i class="b-dot"></i>';
    document.body.append(panel);
    // Keep the original served page intact behind the focused review panel.
  }, railHTML);
}

async function verifyActive(page, theme) {
  assert.equal(await page.getAttribute('html', 'data-theme'), theme);
  for (const state of ['thinking', 'tool', 'holding', 'permission', 'idle', 'failed']) {
    const sel = '#motion-agisland .hud-node[data-state="' + state + '"]';
    assert.equal(await page.locator(sel).count(), 1, 'real HUD ' + state);
    assert.equal(await page.locator(sel + ' .ws-ring-svg .ws-ring-trk').count(), 1);
    const track = await styles(page, sel + ' .ws-ring-trk');
    visible(track, state);
    if (['thinking', 'tool'].includes(state)) {
      assert.equal(await page.locator(sel + ' .ws-ring-svg rect').count(), 1);
      const head = await animation(page, sel + ' .ws-ring-head', 'ws-ring-chase', '1s');
      const tail = await animation(page, sel + ' .ws-ring-tail', 'ws-ring-chase', '1s');
      assert.ok(head.phase.trim().endsWith('ms'), 'real phase stamp');
      assert.ok(Math.abs(parseFloat(tail.animationDelay) - parseFloat(head.animationDelay) + .75) < .001, 'tail -6/8 offset');
      assert.equal(head.stroke, await page.locator(sel).evaluate((e, state) => {
        const probe = document.createElementNS('http://www.w3.org/2000/svg', 'rect');
        probe.style.stroke = 'var(--ring-' + (state === 'thinking' ? 'think' : 'tool') + ')';
        e.append(probe); const color = getComputedStyle(probe).stroke; probe.remove(); return color;
      }, state));
    } else if (state === 'permission') {
      assert.equal(track.strokeDasharray, 'none');
      assert.equal(track.opacity, '1');
      assert.equal((await styles(page, sel + ' .ws-ring-permission-mask')).display, 'none');
      await staticIndicator(page, sel + ' .ws-ring-permission');
    } else {
      assert.equal(track.animationName, 'none', state);
      assert.equal(await page.locator(sel + ' .ws-ring-head,' + sel + ' .ws-ring-tail').count(), 0);
      if (state === 'idle') assert.equal(track.strokeDasharray, '2.5px, 2.5px');
      if (state === 'holding') assert.notEqual((await styles(page, sel + ' .hud-ring')).filter, undefined);
      const token = state === 'holding' ? 'hold' : state === 'failed' ? 'fail' : 'idle';
      const color = await page.locator(sel).evaluate((e, token) => {
        const p = document.createElement('i'); p.style.color = 'var(--ring-' + token + ')';
        e.append(p); const c = getComputedStyle(p).color; p.remove(); return c;
      }, token);
      assert.equal(track.stroke, color, state + ' semantic stroke');
      if (state === 'holding') {
        assert.notEqual(await page.locator(sel + ' .hud-ring').evaluate(e => getComputedStyle(e).boxShadow), 'none', 'static hold glow');
      }
    }
  }
  for (const state of ['running', 'stopping', 'ok', 'failed']) {
    const sel = '#motion-panel .xnode[data-st="' + state + '"]';
    assert.equal(await page.locator(sel).count(), 1, sel);
    if (state === 'running') await animation(page, sel + ' .ws-ring-head', 'ws-ring-chase', '1s');
    else if (state === 'stopping') await animation(page, sel + ' .xring .ws-ring-permission', 'ws-ring-chase', '1s');
    else await staticIndicator(page, sel + ' .ws-ring-trk');
  }
  for (const sel of ['.hb:not(.sm):not(.perm) .hbr', '.hb.sm .hbr.kidorb']) {
    await animation(page, '#motion-panel ' + sel + ' .ws-ring-head', 'ws-ring-chase', '1s');
    await animation(page, '#motion-panel ' + sel + ' .ws-ring-tail', 'ws-ring-chase', '1s');
  }
  await verifyApprovals(page, 'running');
  for (const sel of ['.sbn', '.ebn', '.rs.attn', '.qbn', '.oq-pill .oq-unread']) {
    await staticIndicator(page, '#motion-panel ' + sel);
    for (const p of ['::before', '::after']) await staticIndicator(page, '#motion-panel ' + sel, p);
  }
  for (const sel of ['.sbn .i', '.ebn .i']) assert.equal((await styles(page, '#motion-panel ' + sel)).filter, 'none');
  for (const sel of ['.d-sbn-sub', '.d-ebn-sub']) assert.ok(Number((await styles(page, '#motion-panel ' + sel)).fontWeight) >= 800);
  for (const sel of ['.spin', '.xspinr', '.wb-history-spin']) await masked(page, '#motion-panel ' + sel);
  // Tracker jobs use eight conic segments rather than the shared six-path mask.
  const job = await animation(page, '#motion-panel .tk-job-spin', 'ws-step-rot', '1s');
  assert.equal(job.animationTimingFunction, 'steps(8)');
  assert.match(job.maskImage, /radial-gradient/);
  assert.match(job.backgroundImage, /conic-gradient/);
  assert.equal(job.width, '14px');
  assert.equal(job.borderTopWidth, '0px');
  await masked(page, '#motion-panel .d-ov-status-dot', 'ws-step-rot', '::after');
  for (let i = 1; i <= 3; i++) {
    const s = await animation(page, '#motion-panel .ws-spin-blocks > i:nth-child(' + i + ')', 'ws-block-' + (i - 1), '0.5s');
    assert.ok(Number(s.opacity) >= .24);
  }
  for (const [sel, pseudo, name, duration] of [
    ['.pulse', null, 'ws-step-rot', '1s'], ['.caret', null, 'ws-caret-blink', '0.5s'],
    ['.xout.live', '::after', 'ws-caret-blink', '0.5s'],
    ['.cvox[data-state="recording"]', '::after', 'ws-eq8', '1s'],
    ['.cvox[data-state="transcribing"]', '::after', 'ws-step-rot', '1s'],
    ['[data-voice-span="listening"]', '::after', 'ws-eq8', '1s'],
    ['.gp-scan-prog', '::after', 'ws-scan-sweep', '0.75s'],
    ['.dskel i', '::after', 'ws-shimmer8-slide', '1s'],
    ['.entry-body[data-lazy]', '::before', 'ws-shimmer8', '1s'],
  ]) await animation(page, '#motion-panel ' + sel, name, duration, pseudo);
  for (const [sel, pseudo] of [
    ['.cvox[data-state="idle"]', '::after'], ['.cvox[data-state="saturated"]', '::after'],
    ['[data-voice-span="idle"]', '::before'], ['.dc-grant-dot'],
    ['.ep-trigger .ep-dot'], ['.ep-st.ep-st-on', '::before'], ['.b-dot'],
  ]) await staticIndicator(page, '#motion-panel ' + sel, pseudo);
  for (const state of ['recording', 'transcribing']) {
    const geometry = await page.locator('#motion-panel .cvox[data-state="' + state + '"]').evaluate(el => {
      const s = getComputedStyle(el, '::after');
      return {
        x: parseFloat(s.left) + parseFloat(s.marginLeft) + parseFloat(s.width) / 2,
        y: parseFloat(s.top) + parseFloat(s.marginTop) + parseFloat(s.height) / 2,
        cx: el.clientWidth / 2, cy: el.clientHeight / 2,
      };
    });
    assert.ok(Math.abs(geometry.x - geometry.cx) < .5 && Math.abs(geometry.y - geometry.cy) < .5,
      theme + ' centered ' + state + ' voice glyph: ' + JSON.stringify(geometry));
  }
  await staticIndicator(page, '#motion-panel [data-voice-span="listening"]', '::before');
  const contrast = await page.evaluate(() => {
    function rgb(token) {
      const e = document.createElement('i'); e.style.color = 'var(' + token + ')'; document.body.append(e);
      const v = getComputedStyle(e).color.match(/[\d.]+/g).slice(0, 3).map(Number); e.remove();
      return v.map(c => { c /= 255; return c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4; }).reduce((n, c, i) => n + c * [.2126, .7152, .0722][i], 0);
    }
    return ['--wb-primary', '--wb-fail'].map(token => {
      const a = rgb(token), b = rgb('--wb-muted'); return (Math.max(a, b) + .05) / (Math.min(a, b) + .05);
    });
  });
  contrast.forEach(value => assert.ok(value >= 3, theme + ' motion head contrast: ' + value));
  console.log('MOTION_CONTRAST ' + theme + ' ' + JSON.stringify(contrast));
  // External sampling observes the eight authored frames, including background
  // equalizer levels and shimmer positions, without renderer animation timers.
  const probes = [['.pulse'], ['.dskel i', '::after'], ['.cvox[data-state="recording"]', '::after'], ['[data-voice-span="listening"]', '::after']];
  const counts = probes.map(() => 0);
  let previous;
  const started = performance.now();
  await waitUntil('sample two full indicator cycles', async () => {
    const values = await Promise.all(probes.map(async ([sel, pseudo]) => {
      const v = await styles(page, '#motion-panel ' + sel, pseudo);
      return [v.transform, v.backgroundSize, v.backgroundPosition].join('|');
    }));
    if (previous) values.forEach((v, i) => { if (v !== previous[i]) counts[i]++; });
    previous = values;
    return performance.now() - started >= 2100;
  }, { intervalMs: 15 });
  const seconds = (performance.now() - started) / 1000;
  counts.forEach((n, i) => assert.ok(n / seconds >= 6 && n / seconds <= 9, theme + ' 8fps ' + probes[i] + ': ' + n / seconds));
  console.log('NEW_MOTION_CADENCE ' + theme + ' ' + JSON.stringify(counts.map(n => n / seconds)));
  // Catch an infinite continuous animation anywhere on the actual served page,
  // including elements outside the focused collage.
  const bad = await page.evaluate(() => document.getAnimations().filter(a => {
    const e = a.effect, t = e.getTiming();
    if (t.iterations !== Infinity || a.playState !== 'running') return false;
    const timing = getComputedStyle(e.target, e.pseudoElement || null).animationTimingFunction;
    return !/^(steps\(\d+(,\s*(end|start|jump-end|jump-start))?\)|step-end)$/.test(timing);
  }).map(a => a.animationName));
  assert.deepEqual(bad, [], 'all running infinite animations are discrete');
}

async function pauseCoverage(page, theme) {
  await page.evaluate(() => document.documentElement.setAttribute('data-animation-paused', ''));
  await verifyFreeze(page, 'root paused');
  await verifyApprovalCycle(page, theme);
  await shot(page, 'live-' + theme + '-paused.png', '#motion-panel');
  await page.evaluate(() => {
    document.documentElement.removeAttribute('data-animation-paused');
    document.documentElement.classList.add('rpop-open');
  });
  await verifyFreeze(page, 'popover open');
  await page.evaluate(() => {
    document.documentElement.classList.remove('rpop-open');
    document.querySelectorAll('#motion-panel .pulse,#motion-panel .dskel i,#motion-panel .cvox,#motion-panel [data-voice-span],#motion-panel .hud-ring,#motion-panel .hb.perm,#motion-panel .gal-dot.wait,#motion-panel .xring,#motion-panel .hbr,#motion-panel .ws-spin-blocks,#motion-panel .spin,#motion-panel .tk-job-spin,#motion-panel .xspinr,#motion-panel .wb-history-spin,#motion-panel .d-ov-status-dot').forEach(e => e.classList.add('rpop-motion-paused'));
  });
  await verifyFreeze(page, 'popover host descendants');
  await page.evaluate(() => document.querySelectorAll('.rpop-motion-paused').forEach(e => e.classList.remove('rpop-motion-paused')));
  await (page.emulateMedia ? page : page.page()).emulateMedia({ reducedMotion: 'reduce' });
  await verifyFreeze(page, 'reduced motion');
  await shot(page, 'approval-' + theme + '-reduced.png', '#motion-panel');
  for (const [sel, pseudo] of [['.pulse'], ['.caret'], ['.cvox[data-state="recording"]', '::after']]) {
    const s = await styles(page, '#motion-panel ' + sel, pseudo);
    assert.ok(s.animationName === 'none' || s.animationPlayState === 'paused', 'reduced ' + sel);
    visible(s, sel);
  }
  // Reduced-motion-first regression: revealing real composer controls or mounting
  // a gitpage toast under reduced motion must disable finite entrance animations
  // (never freeze at opacity:0) while keeping indicator descendants paused.
  const entranceRestore = await page.evaluate(() => {
    const ib = document.getElementById('ibadge');
    const sb = document.getElementById('sbadge');
    const saved = {
      ibHidden: ib ? ib.hidden : true, ibBusy: ib ? ib.classList.contains('busy') : false,
      sbHidden: sb ? sb.hidden : true, sbIdle: sb ? sb.classList.contains('idle') : false,
    };
    if (ib) { ib.hidden = true; ib.classList.add('busy'); void ib.offsetWidth; ib.hidden = false; void ib.offsetWidth; }
    if (sb) { sb.hidden = true; sb.classList.remove('idle'); void sb.offsetWidth; sb.hidden = false; void sb.offsetWidth; }
    const toast = document.createElement('div');
    toast.id = 'motion-gp-toast-probe';
    toast.className = 'gp-toast';
    toast.textContent = 'toast';
    document.getElementById('motion-panel').append(toast);
    void toast.offsetWidth;
    return saved;
  });
  for (const sel of ['#ibadge', '#sbadge', '#motion-gp-toast-probe']) {
    const s = await styles(page, sel);
    assert.equal(s.animationName, 'none', 'reduced entrance disabled ' + sel);
    assert.equal(Number(s.opacity), 1, 'reduced entrance visible ' + sel);
    assert.ok(s.boxWidth > 0 && s.boxHeight > 0, 'reduced entrance non-zero box ' + sel);
  }
  const sbIndicator = (await page.locator('#sbadge .ws-spin-blocks > i').count()) ? '#sbadge .ws-spin-blocks > i' : '#sbadge .spin';
  for (const sel of ['#ibadge .istop', sbIndicator]) {
    const s = await styles(page, sel);
    assert.equal(s.animationPlayState, 'paused', 'reduced descendant paused ' + sel);
    assert.notEqual(s.animationName, 'none', 'reduced descendant retains geometry ' + sel);
    visible(s, sel);
  }
  await page.evaluate(saved => {
    const ib = document.getElementById('ibadge');
    const sb = document.getElementById('sbadge');
    if (ib) { ib.hidden = saved.ibHidden; ib.classList.toggle('busy', saved.ibBusy); }
    if (sb) { sb.hidden = saved.sbHidden; sb.classList.toggle('idle', saved.sbIdle); }
    document.getElementById('motion-gp-toast-probe')?.remove();
  }, entranceRestore);
  await (page.emulateMedia ? page : page.page()).emulateMedia({ reducedMotion: 'no-preference' });
  await page.evaluate(() => { document.getElementById('motion-panel').hidden = true; });
  for (const [sel, pseudo] of freezeProbes) await staticIndicator(page, sel, pseudo);
  await page.evaluate(() => { document.getElementById('motion-panel').hidden = false; });
  await verifyApprovals(page, 'running');
}

async function narrowRail(page) {
  await (page.setViewportSize ? page : page.page()).setViewportSize({ width: 1280, height: 900 });
  await page.evaluate(() => {
    document.documentElement.setAttribute('data-shell', '');
    document.documentElement.setAttribute('data-home-rail', '');
  });
  assert.equal((await styles(page, '#motion-panel .hb .hbr .ws-ring-head')).animationPlayState, 'running', 'home narrow starts active');
  await page.evaluate(() => document.querySelectorAll('#motion-panel .hbr').forEach(e => e.classList.add('rpop-motion-paused')));
  for (const sel of ['.ws-ring-head', '.ws-ring-tail']) {
    const s = await styles(page, '#motion-panel .hb .hbr ' + sel);
    assert.equal(s.animationPlayState, 'paused', 'home narrow host ' + sel); visible(s, sel);
  }
  await page.evaluate(() => document.querySelectorAll('.rpop-motion-paused').forEach(e => e.classList.remove('rpop-motion-paused')));
  await (page.emulateMedia ? page : page.page()).emulateMedia({ reducedMotion: 'reduce' });
  for (const sel of ['.ws-ring-head', '.ws-ring-tail']) {
    assert.equal((await styles(page, '#motion-panel .hb .hbr ' + sel)).animationPlayState, 'paused', 'home narrow reduced ' + sel);
  }
  await (page.emulateMedia ? page : page.page()).emulateMedia({ reducedMotion: 'no-preference' });
  await page.evaluate(() => {
    document.documentElement.removeAttribute('data-shell');
    document.documentElement.removeAttribute('data-home-rail');
  });
  await (page.setViewportSize ? page : page.page()).setViewportSize({ width: 1440, height: 1000 });
}

async function traceWindow(page, cdp, label) {
  // A screenshot commits paint but a resize or hide can queue another layout
  // frame. Drain both documents before measuring unperturbed idle callbacks.
  const docs = page.page ? [page.page(), page] : [page];
  await waitUntil(label + ' layout queues drained', async () => {
    const idle = await Promise.all(docs.map(doc => doc.evaluate(() => {
      const scheduler = window.wsLayoutScheduler;
      scheduler.flush();
      return !Object.values(scheduler.pending()).some(Boolean);
    })));
    return idle.every(Boolean);
  });
  const chunks = [];
  const listener = e => chunks.push(...e.value);
  cdp.on('Tracing.dataCollected', listener);
  await cdp.send('Tracing.start', { categories: 'devtools.timeline,blink.animations,cc', transferMode: 'ReportEvents' });
  await page.evaluate(() => { window.__motionAudit.calls = {}; window.__motionAudit.active = true; });
  const traceStart = performance.now();
  // Measure main-thread Paint over an unperturbed 10s window (zero getComputedStyle
  // polling during Tracing so observer IPC/style-recalcs cannot skew Paint time).
  const traceWindowMs = 10000;
  // testwait:allow-negative observe the entire paint budget without polling or triggering renderer work
  await delay(traceWindowMs);
  const traceSeconds = (performance.now() - traceStart) / 1000;
  const callbacks = await page.evaluate(() => { window.__motionAudit.active = false; return Object.values(window.__motionAudit.calls); });
  const completed = new Promise(resolve => cdp.once('Tracing.tracingComplete', resolve));
  await cdp.send('Tracing.end'); await completed;
  cdp.off('Tracing.dataCollected', listener);
  // Separately sample computed values from Node over 3s to confirm real stepped
  // cadence (<=10 updates/s active, 0 paused/hidden) with zero renderer timers.
  const sampleStart = performance.now();
  let previous, changes, samples = 0;
  await waitUntil(label + ' stepped cadence sample', async () => {
    const values = await page.evaluate(() => [...document.querySelectorAll('#agisland .ws-ring-head,#agisland .ws-ring-tail,#motion-inline-3d .xnode[data-st="running"] .ws-ring-head,.xgroup .xslot:not([hidden]) .xnode[data-st="running"] .ws-ring-head,#motion-inline-3d .spin,#motion-inline-3d .ws-spin-blocks > i')].map(e => {
      const s = getComputedStyle(e);
      return [s.strokeDashoffset, s.transform, s.opacity].join('|');
    }));
    if (!previous) {
      assert.ok(values.length >= 6, label + ': real workload indicators present (' + values.length + ')');
      changes = values.map(() => 0);
    } else values.forEach((v, i) => { if (v !== previous[i]) changes[i]++; });
    previous = values; samples++;
    return performance.now() - sampleStart >= 3000;
  }, { intervalMs: 12 });
  const sampleSeconds = (performance.now() - sampleStart) / 1000;
  // DevTools X spans may contain nested Paint spans. Subtract the union of
  // nested same-thread spans so this is self-time rather than inclusive time.
  const paints = chunks.filter(e => e.name === 'Paint' && e.ph === 'X' && e.dur > 0);
  let paintUS = 0;
  for (const p of paints) {
    const nested = chunks.filter(e => e !== p && e.ph === 'X' && e.pid === p.pid && e.tid === p.tid && e.ts >= p.ts && e.ts + (e.dur || 0) <= p.ts + p.dur && e.dur > 0)
      .map(e => [e.ts, e.ts + e.dur]).sort((a, b) => a[0] - b[0]);
    let covered = 0, end = p.ts;
    for (const [a, b] of nested) { covered += Math.max(0, b - Math.max(a, end)); end = Math.max(end, b); }
    paintUS += p.dur - covered;
  }
  // These callbacks update wall-clock labels, poll/read data, or reconcile
  // geometry. None advances opacity, transform, stroke, or --ws-phase.
  const unrelated = /tickDurations|xhTickElapsed|xhUpdateElapsed|xhSchedule|tickClock|shTick|updateDurations|relativeTime|refreshRelative|status-clock|WebSocket|ping|heartbeat|xhRender|tickTimes|syncTimer|dcTickGrants|wbAgo|wsLayoutFlush|scrollSnap|scrollRestore|hudDrawConnectors/;
  const indicator = [];
  for (const cb of callbacks) {
    const writesMotion = /(?:style\.(?:opacity|transform|animation|stroke)|setProperty\(["']--ws-phase|animationPhaseDelay|syncSpinnerPhases)/.test(cb.source);
    if (writesMotion || !unrelated.test(cb.source)) indicator.push(cb);
  }
  const metrics = { label, seconds: traceSeconds, sampleSeconds, samples, paintCount: paints.length, paintMS: paintUS / 1000, updatesPerSecond: Math.max(0, ...changes) / sampleSeconds,
    updates: changes.reduce((a, b) => a + b, 0), indicatorCallbacks: indicator.reduce((n, c) => n + c.count, 0),
    callbacks: callbacks.map(c => ({ ...c, stack: undefined })) };
  console.log('CDP ' + JSON.stringify(metrics));
  assert.deepEqual(indicator, [], 'unclassified/indicator JS callbacks: ' + JSON.stringify(indicator));
  assert.ok(metrics.updatesPerSecond <= 10, label + ': <=10 actual stepped value updates/s per indicator');
  if (label === 'active') {
    assert.ok(metrics.updatesPerSecond >= 7, 'observer sees real 8fps motion, not an accidentally paused fixture');
    assert.ok(metrics.paintMS <= 150, 'active Paint <=150ms/10s; baseline 604ms/5.6s');
  } else {
    assert.equal(metrics.updates, 0, 'paused/hidden zero value updates');
    assert.equal(metrics.paintMS, 0, 'paused/hidden zero animation paint');
  }
  return metrics;
}
async function traceMotion(page) {
  const hostPage = page.page ? page.page() : page;
  const cdp = await hostPage.context().newCDPSession(hostPage);
  await cdp.send('LayerTree.enable');
  let layers = [];
  cdp.on('LayerTree.layerTreeDidChange', e => { layers = e.layers || []; });
  // Check the computed pseudo layers, rather than counting unrelated 64px UI.
  const legacy = await page.evaluate(() => [...document.querySelectorAll('.hud-ring,.xring,.hbr')].filter(e => {
    const s = getComputedStyle(e, '::before');
    return /conic-gradient/.test(s.backgroundImage) && (s.width === '64px' || s.height === '64px') ||
      /xor|exclude/.test(s.maskComposite + ' ' + s.webkitMaskComposite);
  }).length);
  assert.equal(legacy, 0, '64x64 conic/XOR pseudo layers');
  const active = await traceWindow(page, cdp, 'active');
  await page.evaluate(() => {
    document.documentElement.setAttribute('data-animation-paused', '');
    document.body.hidden = true;
  });
  if (page.page) await page.page().evaluate(() => {
    document.documentElement.setAttribute('data-animation-paused', '');
    document.body.hidden = true;
  });
  // Force pending hide/style/paint work to complete before the quiescent trace.
  await (page.screenshot ? page : page.page()).screenshot();
  const paused = await traceWindow(page, cdp, 'paused-hidden');
  console.log('MOTION_METRICS ' + JSON.stringify({ activePaintMS: active.paintMS, pausedPaintMS: paused.paintMS,
    steppedUpdatesPerSecond: active.updatesPerSecond, pausedUpdates: paused.updates,
    indicatorJSCallbacks: active.indicatorCallbacks + paused.indicatorCallbacks, legacy64Layers: legacy, compositorLayersObserved: layers.length,
    baseline: '604 ms / 5.6 s' }));
  await page.evaluate(() => { document.body.hidden = false; document.documentElement.removeAttribute('data-animation-paused'); });
  if (page.page) await page.page().evaluate(() => { document.body.hidden = false; document.documentElement.removeAttribute('data-animation-paused'); });
  await cdp.detach();
}

async function standalone(context, theme) {
  // A cookieless context exercises the real /login template and stylesheet.
  const loginContext = await context.browser().newContext({ viewport: { width: 1280, height: 900 }, colorScheme: theme });
  await loginContext.addInitScript(() => {
    window.__cspViolations = [];
    document.addEventListener('securitypolicyviolation', e => {
      window.__cspViolations.push({ directive: e.violatedDirective, blockedURI: e.blockedURI });
    });
  });
  await loginContext.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
  const login = await loginContext.newPage();
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await login.route('**/auth/exchange', async route => { await gate; await route.abort(); });
  try {
    await login.goto(base + '/login');
    assert.equal(await login.locator('html[data-login-gate]').count(), 1);
    await login.locator('#lg-input').fill('motion-fixture-pending');
    await login.locator('#lg-go').click();
    await login.locator('.lg-spin').waitFor();
    await masked(login, '.lg-spin', 'lg-spin');
    await verifyStandalone(login, ['.lg-spin']);
    await shot(login, 'standalone-login-' + theme + '.png');
    assert.deepEqual(await login.evaluate(() => window.__cspViolations), [], 'login page has zero CSP violations for mask data URI');
  } finally { release(); await loginContext.close(); }
  const rig = await context.newPage();
  await rig.goto(base + '/companion/studio');
  await rig.locator('html[data-mode="rig-studio"]').waitFor();
  await rig.evaluate(theme => {
    document.documentElement.dataset.theme = theme;
    document.getElementById('studioApp').dataset.theme = theme;
    const spinner = document.querySelector('.rs-spinner');
    // Reveal the actual template's waiting and saving slots without loading a
    // VRM: avatar render loops are outside this CSS indicator measurement.
    for (let e = spinner; e && e !== document.body; e = e.parentElement) e.hidden = false;
    spinner.parentElement.style.cssText = 'display:flex;gap:12px;position:fixed;top:160px;left:160px;padding:30px;z-index:9999;background:var(--rs-card)';
    document.getElementById('savePulse').hidden = false;
  }, theme);
  await masked(rig, '.rs-spinner', 'rs-spin');
  await animation(rig, '.rs-save-pulse', 'rs-spin', '1s');
  // A named animation can still have no effect if its keyframes are absent
  // from this standalone page. Observe actual computed rotations over a cycle.
  const rotations = new Set();
  const rotationStart = performance.now();
  await waitUntil('sample one full saving rotation', async () => {
    rotations.add((await styles(rig, '.rs-save-pulse')).transform);
    return performance.now() - rotationStart >= 1100;
  }, { intervalMs: 20 });
  assert.ok(rotations.size >= 7 && rotations.size <= 8, theme + ' standalone saving has eight rendered rotation frames: ' + [...rotations]);
  assert.ok(!rotations.has('none'), 'standalone saving keyframes produce a transform');
  console.log('STUDIO_SAVE_FRAMES ' + theme + ' ' + rotations.size);
  await verifyStandalone(rig, ['.rs-spinner', '.rs-save-pulse']);
  await shot(rig, 'standalone-rig-' + theme + '.png');
  await rig.close();
}
async function verifyStandalone(page, selectors) {
  assert.equal(await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--T6').trim()), '', 'no shared page.css tokens');
  for (const mode of ['root', 'reduce', 'hidden']) {
    if (mode === 'root') await page.evaluate(() => document.documentElement.setAttribute('data-animation-paused', ''));
    if (mode === 'reduce') await (page.emulateMedia ? page : page.page()).emulateMedia({ reducedMotion: 'reduce' });
    if (mode === 'hidden') await page.evaluate(selectors => selectors.forEach(sel => document.querySelector(sel).parentElement.hidden = true), selectors);
    for (const sel of selectors) {
      const s = await styles(page, sel);
      if (mode === 'hidden') assert.equal(s.animationName, 'none', sel + ' hidden subtree');
      else { assert.equal(s.animationPlayState, 'paused', sel + ' ' + mode); visible(s, sel); }
    }
    await page.evaluate(selectors => {
      document.documentElement.removeAttribute('data-animation-paused');
      selectors.forEach(sel => document.querySelector(sel).parentElement.hidden = false);
    }, selectors);
    await (page.emulateMedia ? page : page.page()).emulateMedia({ reducedMotion: 'no-preference' });
  }
}
async function verifyWhiteboard(page, theme) {
  const host = page.locator('[data-doc-key="entry:motion-graph"]').first();
  assert.equal(await host.count(), 1, 'real ws:view panel rendered');
  const doc = await host.getAttribute('data-srcdoc') || await host.getAttribute('srcdoc');
  assert.ok(doc && /wb-ws-view-.*\.css/.test(doc), 'real whiteboard document loads production ws-view stylesheet');
  await page.evaluate(doc => {
    const f = document.createElement('iframe');
    f.id = 'motion-whiteboard';
    f.setAttribute('sandbox', 'allow-scripts');
    f.srcdoc = doc;
    f.style.cssText = 'position:fixed;left:10px;bottom:10px;width:200px;height:80px;z-index:99999;border:0';
    document.body.append(f);
  }, doc);
  const frame = await (await page.locator('#motion-whiteboard').elementHandle()).contentFrame();
  await frame.waitForLoadState('load');
  await frame.evaluate(theme => {
    document.documentElement.dataset.theme = theme;
    document.body.insertAdjacentHTML('beforeend', '<svg class="wsv-mmd-svg" width="100" height="20"><path class="wsv-edge-active" d="M0 10H100"/></svg>');
  }, theme);
  await animation(frame, '.wsv-edge-active', 'ws-edge-march', '0.8s');
  await frame.evaluate(() => document.documentElement.setAttribute('data-animation-paused', ''));
  const frozen = await styles(frame, '.wsv-edge-active');
  assert.equal(frozen.animationPlayState, 'paused'); visible(frozen, 'whiteboard paused edge');
  await frame.evaluate(() => document.documentElement.removeAttribute('data-animation-paused'));
  await page.page().emulateMedia({ reducedMotion: 'reduce' });
  const reduced = await styles(frame, '.wsv-edge-active');
  assert.ok(reduced.animationName === 'none' || reduced.animationPlayState === 'paused');
  visible(reduced, 'whiteboard reduced edge');
  await page.page().emulateMedia({ reducedMotion: 'no-preference' });
  await frame.evaluate(() => document.querySelector('.wsv-edge-active').parentElement.setAttribute('hidden', ''));
  await staticIndicator(frame, '.wsv-edge-active');
  await page.locator('#motion-whiteboard').evaluate(e => e.remove());
}

async function references(context, theme) {
  if (!shots) return;
  const page = await context.newPage();
  await page.goto(process.env.MOTION_REFERENCE + '/index.html');
  await page.locator('#seg-theme [data-theme="' + theme + '"]').click();
  for (const [group, key] of [['ring', 'A'], ['rail', 'C'], ['spin', 'D']]) {
    await page.locator('.pick[data-grp="' + group + '"][data-k="' + key + '"]').click();
  }
  await page.locator('#seg-fps [data-fps="8"]').click();
  assert.match(await page.locator('#sum').innerText(), /1A\s*·\s*2C\s*·\s*3D.*8 fps/s);
  await shot(page, 'mockup-' + theme + '-active.png');
  await page.locator('#seg-fps [data-fps="0"]').click();
  assert.equal(await page.locator('html.still').count(), 1);
  await shot(page, 'mockup-' + theme + '-paused.png');
  await page.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['dark', 'light']) {
      console.log('MOTION_STAGE ' + theme + ' production pages');
      const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, colorScheme: theme });
      applyDefaultTimeouts(context);
      await context.addInitScript(installTimerAudit);
      // Optional canvas conversation effects are outside the CSS indicator
      // budget. Use the product's stored setting rather than stubbing timers.
      await context.addInitScript(() => { try { localStorage.setItem('ws.dashboard.extraMotion', 'off'); } catch (_) {} });
      await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
      await context.addCookies(JSON.parse(process.env.WS_DASHBOARD_TEST_COOKIES || '[]'));
      const tab = await context.newPage();
      tab.on('pageerror', e => console.log('PAGE_ERROR ' + e.message));
      await tab.goto(base + '/s/livesession');
      await tab.locator('iframe.sframe.on').waitFor();
      const page = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
      assert.ok(page, 'active production session frame');
      await page.locator('#agisland .hud-node[data-state="thinking"]').waitFor({ state: 'attached' });
      await page.locator('.xnode[data-st="running"]').waitFor({ state: 'attached' });
      await page.waitForFunction(() => !document.querySelector('#r-tree [data-lazy-tree]'));
      await verifyCompactVoiceGeometry(page);
      console.log('HUD states ' + JSON.stringify(await page.locator('#agisland .hud-node').evaluateAll(es => es.map(e => e.dataset.state))));
      await tab.locator('.rail .hb .hbr').first().waitFor({ state: 'attached' });
      const railHTML = await tab.locator('.rail').first().innerHTML();
      await page.locator('#bgal .gal-dot.sys[data-sys="workpanel"]').first().waitFor({ state: 'attached' });
      await buildPanel(page, railHTML);
      await verifyActive(page, theme);
      await verifyWhiteboard(page, theme);
      await shot(page, 'live-' + theme + '-active.png', '#motion-panel');
      await pauseCoverage(page, theme);
      await narrowRail(page);
      if (theme === 'dark') {
        // Verify full showcase is active again, then remove the showcase overlay
        // so the 10s CDP trace measures the exact production workload: real
        // #agisland 6-node tree, 1 running Exec HUD .xnode, real shell .rail
        // active .hb .hbr + .sbn/.ebn, and inline 3D spinners (no showcase dupes).
        await verifyActive(page, theme);
        await page.evaluate(() => {
          document.getElementById('motion-panel')?.remove();
          const inline = document.createElement('div');
          inline.id = 'motion-inline-3d';
          inline.style.cssText = 'position:fixed;right:16px;top:16px;display:flex;align-items:center;gap:10px;z-index:5';
          const liveRun = document.querySelector('.xgroup .xnode[data-st="running"]');
          if (liveRun && (!liveRun.offsetParent || liveRun.closest('[hidden]'))) {
            const clone = liveRun.cloneNode(true);
            clone.querySelectorAll('.xring').forEach(r => r.style.removeProperty('--ws-phase'));
            inline.append(clone);
          }
          inline.insertAdjacentHTML('beforeend', '<span class="spin"></span><span class="ws-spin-blocks"><i></i><i></i><i></i></span>');
          document.body.append(inline);
        });
        // Dock the real shell rail (>=1600px) so the production sidebar .hb .hbr
        // runs natively alongside the live session without a drawer unpause skew.
        await tab.setViewportSize({ width: 1640, height: 1000 });
        await page.evaluate(() => {
          const runRing = document.querySelector('#motion-inline-3d .xring');
          if (runRing) {
            const now = performance.timeOrigin + (document.timeline ? document.timeline.currentTime : performance.now());
            runRing.style.setProperty('--ws-phase', (-((now % 1000 + 1000) % 1000)).toFixed(1) + 'ms');
          }
        });
        assert.ok(await page.locator('#agisland .hud-node[data-state="thinking"] .ws-ring-head').isVisible(), 'real #agisland thinking ring visible');
        assert.ok(await page.locator('#motion-inline-3d .xnode[data-st="running"] .ws-ring-head, .xgroup .xslot:not([hidden]) .xnode[data-st="running"] .ws-ring-head').first().isVisible(), 'running Exec HUD ring visible');
        assert.ok(await tab.locator('.rail .hb .hbr .ws-ring-head').first().isVisible(), 'real shell rail working ring visible');
        await tab.waitForFunction(() => !document.getAnimations().some(a => a instanceof CSSTransition && a.playState === 'running'));
        await tab.screenshot();
        await traceMotion(page);
        await tab.setViewportSize({ width: 1440, height: 1000 });
      }
      await standalone(context, theme);
      await references(context, theme);
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(error => { console.error(error.stack); process.exitCode = 1; });
