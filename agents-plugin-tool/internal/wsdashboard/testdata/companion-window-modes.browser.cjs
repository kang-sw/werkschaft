// Real shell, synthetic VRM, real legacy WebGL2 and 3D scenes across the four
// rail window modes. WS_WINDOW_MODES_CAPTURE=<dir> adds screenshots, mockup
// references and a Chromium trace report (companion-window-modes-visual.cjs).
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
const captureDir = process.env.WS_WINDOW_MODES_CAPTURE;
const MODES = ['bottom', 'scene-front', 'menu-slot', 'menu-full'];
const near = (a, b, tolerance, label) => assert.ok(Math.abs(a - b) <= tolerance, `${label}: ${a} vs ${b}`);

function instrument() {
  if (self !== top) return;
  const workers = navigator.serviceWorker;
  if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
  const qa = window.modeQA = { config: false, windows: [], observers: 0, contexts: 0, gl: null, win: null, loaf: [] };
  document.addEventListener('ws-companion-config', () => { qa.config = true; }, { once: true });
  // Keep the production stage window; retain each handle for its debugState.
  const C = window.WsCompanion = {};
  let stageWindow;
  Object.defineProperty(C, 'stageWindow', { configurable: true, get: () => stageWindow,
    set(fn) { stageWindow = (...args) => { const handle = fn(...args); qa.windows.push(handle); return handle; }; } });
  // Count clip observers rooted on the list or the session panel (bind rebuilds).
  const IO = window.IntersectionObserver;
  window.IntersectionObserver = class extends IO {
    constructor(callback, options) {
      super(callback, options);
      const root = options?.root;
      if (root && (root.id === 'rlist' || root.classList?.contains('rail-session-panel'))) qa.observers++;
    }
  };
  const getContext = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function (type, ...args) {
    const gl = getContext.call(this, type, ...args);
    if (gl && /^webgl2?$/.test(type) && this.closest('.rail-companion-window') && !gl.__modeQA) {
      gl.__modeQA = true;
      qa.contexts++;
      qa.gl = gl;
    }
    return gl;
  };
  const proto = WebGL2RenderingContext.prototype, location = proto.getUniformLocation, uniform = proto.uniform4f;
  const wins = new WeakSet();
  proto.getUniformLocation = function (program, name) {
    const found = location.call(this, program, name);
    if (found && name === 'uWin') wins.add(found);
    return found;
  };
  proto.uniform4f = function (found, ...value) {
    if (found && wins.has(found)) qa.win = value;
    return uniform.call(this, found, ...value);
  };
  try {
    new PerformanceObserver(list => {
      for (const e of list.getEntries()) {
        qa.loaf.push({ start: e.startTime, duration: e.duration, blocking: e.blockingDuration,
          scripts: e.scripts.map(s => ({ invoker: s.invoker, url: s.sourceURL, fn: s.sourceFunctionName,
            duration: s.duration, forced: s.forcedStyleAndLayoutDuration })) });
      }
    }).observe({ type: 'long-animation-frame', buffered: true });
  } catch (_) { /* LoAF unsupported */ }
}

function select(page, scene, windowMode) {
  return page.evaluate(({ scene, windowMode }) => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { level: 'avatar', director: 'rules', pack: 'stage-fixture', stageScene: scene, windowMode },
  })), { scene, windowMode });
}

// Applies a scene and mode, then waits for placement, the overlay mirror, the
// layout pass's bay variable and a mounted (3D: built) stage.
async function apply(page, scene, mode) {
  await select(page, scene, mode);
  await page.waitForFunction(({ scene, mode }) => {
    const rail = document.getElementById('rail'), bay = document.querySelector('.rail-companion-window');
    const host = mode === 'bottom' ? document.getElementById('rlist') : document.querySelector('.rail-session-panel');
    const state = modeQA.windows.at(-1)?.debugState?.();
    return rail.dataset.companionWindowMode === mode && bay?.parentElement === host &&
      document.querySelector('.ws-companion')?.dataset.windowMode === mode &&
      rail.style.getPropertyValue('--companion-scene-bay') !== '' &&
      state?.scene === scene && !state.pending && (state.backend === 'legacy' || state.ready);
  }, { scene, mode }, { timeout: 60000 });
}

function geometry(page) {
  return page.evaluate(() => {
    const rail = document.getElementById('rail'), list = document.getElementById('rlist');
    const panel = document.querySelector('.rail-session-panel'), bay = document.querySelector('.rail-companion-window');
    const bayStyle = getComputedStyle(bay), listStyle = getComputedStyle(list);
    const rect = el => { const r = el.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, height: r.height }; };
    const scrim = bay.querySelector('.ws-companion-window-scrim');
    return {
      parent: bay.parentElement === list ? 'rlist' : bay.parentElement === panel ? 'panel' : 'other',
      flagged: 'companionWindow' in list.dataset, bayZ: bayStyle.zIndex, listZ: listStyle.zIndex,
      pointer: bayStyle.pointerEvents, mask: bayStyle.maskImage || bayStyle.webkitMaskImage || 'none',
      bay: rect(bay), panel: rect(panel), pad: parseFloat(listStyle.paddingBottom),
      scrollPad: parseFloat(listStyle.scrollPaddingBottom) || 0,
      sceneBay: parseFloat(rail.style.getPropertyValue('--companion-scene-bay')),
      slot: parseFloat(rail.style.getPropertyValue('--companion-slot')),
      scrim: scrim ? getComputedStyle(scrim).display : 'absent',
      grip: getComputedStyle(document.querySelector('.ws-companion-resize')).display,
      crown: getComputedStyle(document.querySelector('.ws-companion-crown-resize')).display,
      gripRest: getComputedStyle(document.querySelector('.ws-companion-resize')).opacity,
      crownRest: getComputedStyle(document.querySelector('.ws-companion-crown-resize')).opacity,
      header: getComputedStyle(panel.querySelector(':scope > .rhd')).backgroundColor,
    };
  });
}

function checkGeometry(g, mode, label) {
  const tag = `${label} ${mode}`;
  assert.equal(g.pointer, 'none', tag + ' bay pointer-events');
  if (mode === 'bottom') {
    assert.deepEqual([g.parent, g.flagged, g.pad, g.scrollPad, g.grip, g.crown, g.scrim], ['rlist', true, 0, 0, 'block', 'none', 'absent'], tag);
    near(g.bay.height, g.slot, 1, tag + ' inline bay borrows the slot');
    return;
  }
  assert.deepEqual([g.parent, g.flagged, g.crown], ['panel', false, 'block'], tag);
  near(g.bay.bottom, g.panel.bottom, 0.5, tag + ' bay bottom');
  if (mode === 'scene-front') {
    assert.deepEqual([g.bayZ, g.listZ, g.grip, g.scrim], ['20', '10', 'block', 'none'], tag);
    assert.ok(g.mask.includes('32.4px') && g.mask.includes('72px'), tag + ' mask ' + g.mask);
    near(g.bay.height, g.sceneBay, 0.5, tag + ' bay height');
    near(g.pad, Math.max(g.sceneBay - 16, g.slot), 0.5, tag + ' padding');
    near(g.scrollPad, Math.max(g.sceneBay - 16, g.slot), 0.5, tag + ' scroll padding');
  } else {
    assert.deepEqual([g.bayZ, g.listZ, g.scrim], ['0', '20', 'block'], tag);
    if (mode === 'menu-slot') {
      assert.equal(g.grip, 'block', tag);
      assert.ok(g.mask.includes('28.8px') && g.mask.includes('64px'), tag + ' mask ' + g.mask);
      near(g.bay.height, g.sceneBay, 0.5, tag + ' bay height');
      near(g.pad, Math.max(g.sceneBay + 14, g.slot + 16), 0.5, tag + ' padding');
      near(g.scrollPad, Math.max(g.sceneBay + 14, g.slot + 16), 0.5, tag + ' scroll padding');
    } else {
      assert.deepEqual([g.grip, g.mask], ['none', 'none'], tag);
      near(g.bay.top, g.panel.top, 0.5, tag + ' full panel top');
      near(g.pad, g.slot + 16, 0.5, tag + ' padding');
      near(g.scrollPad, g.slot + 16, 0.5, tag + ' scroll padding');
    }
  }
}

// Scrolls #rlist so `distance` px remain below, dispatching the scroll event,
// then waits for the coalesced draw (scroll draws land in a later animation
// frame, never synchronously) and reports the elevation the stage consumed.
function scrollTo(page, distance) {
  return page.evaluate(async distance => {
    const list = document.getElementById('rlist');
    const max = list.scrollHeight - list.clientHeight;
    const key = () => JSON.stringify([modeQA.win && [...modeQA.win], modeQA.windows.at(-1).debugState().scroll]);
    const before = key(), top = list.scrollTop;
    list.scrollTop = Math.max(0, max - distance);
    list.dispatchEvent(new Event('scroll'));
    for (let i = 0; i < 4; i++) await new Promise(requestAnimationFrame);
    // A loaded machine can delay the coalesced frame: wait until the stage
    // consumed the new offset (bounded), then let it settle.
    for (let i = 0; i < 80 && list.scrollTop !== top && key() === before; i++) await new Promise(resolve => setTimeout(resolve, 25));
    await new Promise(resolve => setTimeout(resolve, 60));
    const state = modeQA.windows.at(-1).debugState();
    return { max, distance: max - list.scrollTop, win: modeQA.win && [...modeQA.win], scroll: state.scroll,
      bayHeight: document.querySelector('.rail-companion-window').getBoundingClientRect().height };
  }, distance);
}

async function checkElevation(page, mode, legacy, label) {
  const read = s => legacy ? s.win[3] : s.scroll;
  if (mode === 'bottom') {
    const floor = await scrollTo(page, 0);
    near(read(floor), 0, 0.001, label + ' bottom floor');
    if (legacy) near(floor.win[2], 0, 0.05, label + ' bottom floor offset');
    const lifted = await scrollTo(page, floor.bayHeight / 2);
    near(read(lifted), lifted.distance / lifted.bayHeight, 0.004, label + ' bottom aperture curve');
    if (legacy) near(lifted.win[2], lifted.distance, 0.05, label + ' bottom horizon offset');
    return;
  }
  const { max } = await scrollTo(page, 0);
  assert.ok(max > 200, label + ' list must overflow: ' + max);
  for (const fraction of [1, 0.5, 0]) {
    const s = await scrollTo(page, max * fraction);
    near(read(s), s.distance / s.max, 0.004, `${label} ${mode} elevation at ${fraction}`);
    if (legacy) assert.equal(s.win[2], 0, `${label} ${mode} uWin.z`);
  }
}

// Returns the hit test results for the last rows once #rlist sits at its bottom.
function bottomRows(page) {
  return page.evaluate(() => {
    const list = document.getElementById('rlist');
    list.scrollTop = list.scrollHeight;
    const workspaces = [...list.querySelectorAll(':scope > .rws')];
    const row = [...workspaces.at(-1).querySelectorAll('.rs')].filter(el => el.offsetHeight > 0).at(-1);
    const unreg = list.querySelector('details.rws-unreg > summary');
    const hit = el => {
      const r = el.getBoundingClientRect(), target = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return target === el || el.contains(target) ? 'row' : (target?.className || target?.tagName || 'none');
    };
    return { row: hit(row), unreg: hit(unreg) };
  });
}

// Throttle geometry mirrors the CSS: the knob rides an 80px track 8px below the pod top.
async function knobPoint(page, selector) {
  const box = await page.locator(selector).boundingBox();
  assert.ok(box && box.height > 0, selector + ' is not laid out');
  const v = await page.evaluate(s => parseFloat(document.querySelector(s).style.getPropertyValue('--v')) || 0, selector);
  return { x: box.x + box.width / 2, top: box.y + 8, knob: box.y + 8 + (1 - v) * 80 };
}

// The pod only has a hit area once the stage flags the pointer as near it.
function throttleRevealed(page) {
  return page.waitForFunction(() => !!document.querySelector('[data-throttle-near="1"]'), null, { timeout: 5000 });
}

async function drag(page, selector, dy) {
  const p = await knobPoint(page, selector);
  await page.mouse.move(p.x, p.knob);
  await throttleRevealed(page);
  await page.mouse.down();
  await page.mouse.move(p.x, p.knob + dy, { steps: 8 });
  await page.mouse.up();
}

async function clickTrack(page, selector, fraction) {
  const p = await knobPoint(page, selector);
  await page.mouse.move(p.x, p.top + 80 * (1 - fraction));
  await throttleRevealed(page);
  await page.mouse.down();
  await page.mouse.up();
}

function sizes(page) {
  return page.evaluate(() => {
    const rail = document.getElementById('rail');
    return { bay: rail.style.getPropertyValue('--companion-scene-bay'), slot: rail.style.getPropertyValue('--companion-slot'),
      bayKey: localStorage.getItem('ws.companion.sceneBayHeight'), vrmKey: localStorage.getItem('ws.companion.vrmHeight') };
  });
}

async function resized(page, expected) {
  await page.waitForFunction(e => {
    const rail = document.getElementById('rail');
    const vars = { bay: rail.style.getPropertyValue('--companion-scene-bay'), slot: rail.style.getPropertyValue('--companion-slot'),
      bayKey: localStorage.getItem('ws.companion.sceneBayHeight'), vrmKey: localStorage.getItem('ws.companion.vrmHeight') };
    return Object.entries(e).every(([k, v]) => vars[k] === v);
  }, expected).catch(async cause => {
    throw new Error('resize ' + JSON.stringify(expected) + ' got ' + JSON.stringify(await sizes(page)), { cause });
  });
}

// Live context reuse: 2<->3<->4 keep the canvas, its context and the clip
// observer; crossing 1<->2 keeps the canvas but rebinds the observer.
async function cycle(page, scene, label) {
  const mark = () => page.evaluate(() => {
    const canvas = document.querySelector('.rail-companion-window > canvas');
    return { same: canvas?.__modeMark === true, swaps: modeQA.windows.at(-1).debugState().canvasSwaps,
      contexts: modeQA.contexts, observers: modeQA.observers, lost: !!modeQA.gl?.isContextLost() };
  });
  await apply(page, scene, 'bottom');
  await scrollTo(page, 0);
  await page.waitForFunction(() => modeQA.contexts > 0 && !modeQA.gl.isContextLost());
  await page.evaluate(() => { document.querySelector('.rail-companion-window > canvas').__modeMark = true; });
  const start = await mark();
  for (const [mode, rebinds] of [['scene-front', 1], ['menu-slot', 0], ['menu-full', 0], ['scene-front', 0], ['bottom', 1]]) {
    const before = await mark();
    await apply(page, scene, mode);
    const after = await mark();
    assert.deepEqual([after.same, after.swaps, after.contexts, after.lost], [true, start.swaps, start.contexts, false],
      `${label} -> ${mode} keeps the live canvas and context`);
    assert.equal(after.observers - before.observers, rebinds, `${label} -> ${mode} observer rebinds`);
  }
}

async function checkCharacterHide(page) {
  for (const mode of MODES) {
    await apply(page, 'meadow', mode);
    await page.waitForFunction(() => !document.querySelector('.ws-companion-stage-overlay').hidden);
    // Click in one task: no actionability auto-scroll or later layout can mask
    // a stale overlay. Capture scroll events across both hide and restore.
    const immediate = await page.evaluate(() => {
      let scrolls = 0;
      const onScroll = () => { scrolls++; };
      document.addEventListener('scroll', onScroll, true);
      try {
        document.querySelector('.ws-companion-character').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true }));
        const hide = [...document.querySelectorAll('.ws-companion-menu button')]
          .find(button => /^(Hide|숨기기)$/.test(button.textContent.trim()));
        hide.click();
        const overlay = document.querySelector('.ws-companion-stage-overlay');
        const hidden = overlay.hidden;
        const characterHidden = WsCompanion.debugStage().characterHidden;
        document.querySelector('.ws-companion-restore-btn').click();
        return { hidden, characterHidden, shown: !overlay.hidden,
          restored: !WsCompanion.debugStage().characterHidden, scrolls };
      } finally {
        document.removeEventListener('scroll', onScroll, true);
      }
    });
    assert.deepEqual(immediate, { hidden: true, characterHidden: true, shown: true, restored: true, scrolls: 0 },
      mode + ' hide and restore update the overlay synchronously without scrolling');
    await page.locator('.ws-companion-character').dispatchEvent('contextmenu');
    await page.locator('.ws-companion-menu button').filter({hasText: /^(Hide|숨기기)$/}).click();
    await page.waitForFunction(() => WsCompanion.debugStage().characterHidden);
    const hidden = await page.evaluate(() => {
      const state = WsCompanion.debugStage();
      const restore = document.querySelector('.ws-companion-restore-btn');
      const r = restore.getBoundingClientRect();
      const overlap = el => {
        if (!el || !el.getClientRects().length) return false;
        const b = el.getBoundingClientRect();
        return r.left < b.right && r.right > b.left && r.top < b.bottom && r.bottom > b.top;
      };
      return {paused: state.vrm.paused, pack: state.pack, overlay: document.querySelector('.ws-companion-stage-overlay').hidden,
        bay: !!document.querySelector('.rail-companion-window')?.getClientRects().length,
        restore: !restore.hidden, pointer: getComputedStyle(restore).pointerEvents,
        overlap: overlap(document.querySelector('.ws-companion-gear:not(.ws-companion-remote)')) || overlap(document.querySelector('#companion-narrow-entry'))};
    });
    assert.equal(hidden.paused, true);
    assert.ok(hidden.pack && hidden.overlay && hidden.bay && hidden.restore);
    assert.equal(hidden.pointer, 'auto');
    assert.equal(hidden.overlap, false);
    await page.evaluate(() => document.documentElement.setAttribute('data-rail-collapsed', 'true'));
    await page.waitForFunction(() => WsCompanion.debugStage().entry !== 'hidden');
    assert.equal(await page.locator('.ws-companion-restore-btn').isVisible(), true);
    await page.setViewportSize({width: 1280, height: 960});
    assert.equal(await page.locator('.ws-companion-restore-btn').isVisible(), true);
    await page.setViewportSize({width: 1680, height: 960});
    await page.evaluate(() => document.documentElement.removeAttribute('data-rail-collapsed'));
    await page.waitForFunction(() => WsCompanion.debugStage().vrmRailVisible);
    await page.locator('.ws-companion-gear:not(.ws-companion-remote)').dispatchEvent('contextmenu');
    assert.ok(await page.locator('.ws-companion-menu button').filter({hasText: /Show avatar|아바타 다시 표시/}).count());
    await page.locator('.ws-companion-restore-btn').click();
    await page.waitForFunction(() => !WsCompanion.debugStage().characterHidden && !document.querySelector('.ws-companion-stage-overlay').hidden);
    assert.equal(await page.locator('.ws-companion-restore-btn').isVisible(), false);
    assert.equal(await page.evaluate(() => WsCompanion.debugStage().vrm.paused), false);

    await page.locator('.ws-companion-character').dispatchEvent('contextmenu');
    await page.locator('.ws-companion-menu button').filter({hasText: /^(Hide|숨기기)$/}).click();
    await page.reload();
    await ready(page);
    await page.waitForFunction(() => WsCompanion.debugStage().characterHidden && WsCompanion.debugStage().vrm.paused);
    await page.locator('.ws-companion-gear:not(.ws-companion-remote)').click();
    const sf = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    await sf.locator('[data-companion-level-choice="avatar"]').click();
    await page.waitForFunction(() => !WsCompanion.debugStage().characterHidden && !WsCompanion.debugStage().vrm.paused);
    await sf.locator('[data-settings-close]').click();
    console.log('character hide/restore, reload and selected-avatar settings: ' + mode);
  }
}

async function checkScene(page, scene, legacy) {
  for (const mode of MODES) {
    await apply(page, scene, mode);
    const g = await geometry(page);
    checkGeometry(g, mode, scene);
    // Grip handles are hidden at rest and reveal on pointer proximity; the
    // full-panel scene never paints through the session header.
    const opac = sel => page.evaluate(s => getComputedStyle(document.querySelector(s)).opacity, sel);
    // The grips fade on a CSS transition that SwiftShader frame load can stretch,
    // so wait for the settled computed opacity instead of sleeping a fixed time.
    const settle = (sel, shown) => page.waitForFunction(([s, shown]) => {
      const o = parseFloat(getComputedStyle(document.querySelector(s)).opacity);
      return shown ? o > 0 : o === 0;
    }, [sel, shown], { timeout: 10000 }).catch(() => {});
    await page.mouse.move(150, 120);
    for (const sel of ['.ws-companion-resize', '.ws-companion-crown-resize']) {
      if (await page.evaluate(s => getComputedStyle(document.querySelector(s)).display === 'none', sel)) continue;
      await settle(sel, false);
      assert.equal(await opac(sel), '0', `${scene} ${mode} ${sel} hidden at rest`);
      assert.equal(await page.evaluate(s => getComputedStyle(document.querySelector(s)).pointerEvents, sel), 'none', 'click-through at rest');
      const box = await page.evaluate(s => { const r = document.querySelector(s).getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; }, sel);
      if (captureDir && sel === '.ws-companion-crown-resize' || captureDir && mode === 'bottom') await page.screenshot({ path: path.join(captureDir, `throttle-rest-${scene}-${mode}.png`) });
      await page.mouse.move(box.x, box.y - 24); await settle(sel, true);
      if (captureDir && sel === '.ws-companion-crown-resize' || captureDir && mode === 'bottom') await page.screenshot({ path: path.join(captureDir, `throttle-near-${scene}-${mode}.png`) });
      assert.ok(parseFloat(await opac(sel)) > 0, `${scene} ${mode} ${sel} revealed by proximity`);
      await page.mouse.move(box.x, box.y - 200); await settle(sel, false);
      assert.equal(await opac(sel), '0', `${scene} ${mode} ${sel} hidden after leaving`);
    }
    if (mode === 'menu-full') assert.ok(!/rgba\(0, 0, 0, 0\)|transparent/.test(g.header), `${scene} menu-full header surface ${g.header}`);
    await checkElevation(page, mode, legacy, scene);
    assert.deepEqual(await bottomRows(page), { row: 'row', unreg: 'row' }, `${scene} ${mode}: last rows clickable at bottom`);
  }
  await cycle(page, scene, scene);
}

async function checkPassThrough(page) {
  await apply(page, 'meadow', 'scene-front');
  await scrollTo(page, 1e6);
  const point = await page.evaluate(() => {
    const bay = document.querySelector('.rail-companion-window').getBoundingClientRect();
    const x = bay.left + 24, y = bay.top + 110, target = document.elementFromPoint(x, y);
    return { x, y, inList: !!target?.closest('#rlist'), row: !!target?.closest('.rws, details.rws-unreg'), top: document.getElementById('rlist').scrollTop };
  });
  assert.ok(point.inList && point.row, 'scene-front bay passes hits to #rlist rows: ' + JSON.stringify(point));
  await page.mouse.move(point.x, point.y);
  await page.mouse.wheel(0, 240);
  await page.waitForFunction(top => document.getElementById('rlist').scrollTop > top, point.top);
}

async function checkResize(page) {
  await page.evaluate(() => { localStorage.removeItem('ws.companion.sceneBayHeight'); localStorage.removeItem('ws.companion.vrmHeight'); });
  await apply(page, 'meadow', 'scene-front');
  const { slot } = await sizes(page);
  assert.equal((await sizes(page)).bay, '320px', 'default scene bay');
  await drag(page, '.ws-companion-resize', -20);
  await resized(page, { bay: '394px', slot, bayKey: '394', vrmKey: null });
  await clickTrack(page, '.ws-companion-resize', 1);
  await resized(page, { bay: '480px', slot, bayKey: '480' });
  await drag(page, '.ws-companion-resize', -300);
  await resized(page, { bay: '480px', slot, bayKey: '480' });
  await drag(page, '.ws-companion-resize', 500);
  await resized(page, { bay: '184px', slot, bayKey: '184', vrmKey: null });
  await drag(page, '.ws-companion-crown-resize', -10);
  const grown = parseFloat(slot) + 26 + 'px';
  await resized(page, { bay: '184px', slot: grown, vrmKey: String(parseFloat(grown)) });
  await apply(page, 'meadow', 'menu-slot');
  await drag(page, '.ws-companion-resize', -20);
  await resized(page, { bay: '258px', slot: grown, bayKey: '258' });
  await apply(page, 'meadow', 'menu-full');
  assert.deepEqual([(await geometry(page)).grip, (await geometry(page)).crown], ['none', 'block']);
  await drag(page, '.ws-companion-crown-resize', 20);
  const shrunk = parseFloat(grown) - 52 + 'px';
  await resized(page, { bay: '258px', slot: shrunk, vrmKey: String(parseFloat(shrunk)) });

  await page.reload();
  await ready(page);
  await apply(page, 'meadow', 'scene-front');
  await resized(page, { bay: '258px', slot: shrunk, bayKey: '258', vrmKey: String(parseFloat(shrunk)) });
  checkGeometry(await geometry(page), 'scene-front', 'reloaded');

  // Bottom: the rail grip sizes the character again, down to its 152px floor.
  await apply(page, 'meadow', 'bottom');
  await drag(page, '.ws-companion-resize', 400);
  await resized(page, { bay: '258px', slot: '152px', bayKey: '258', vrmKey: '152' });
  checkGeometry(await geometry(page), 'bottom', 'resized');
}

// Translucent cards resolve the theme's own card token at 82%, never a fixed color, with no backdrop blur.
async function checkThemes(page) {
  await apply(page, 'meadow', 'menu-slot');
  const seen = {};
  for (const theme of ['light', 'dark']) {
    const s = await page.evaluate(theme => {
      document.documentElement.dataset.theme = theme;
      const parse = value => {
        const n = value.match(/[\d.]+/g).map(Number);
        const srgb = value.startsWith('color(');
        return { rgb: n.slice(0, 3).map(v => Math.round(srgb ? v * 255 : v)), alpha: n.length > 3 ? n[3] : 1 };
      };
      const probe = document.createElement('div');
      probe.style.background = 'var(--wb-card)';
      document.getElementById('rlist').append(probe);
      const token = parse(getComputedStyle(probe).backgroundColor);
      probe.remove();
      const card = getComputedStyle(document.querySelector('#rlist > .rws'));
      const unreg = getComputedStyle(document.querySelector('#rlist > details.rws-unreg'));
      return { token, card: parse(card.backgroundColor), unreg: parse(unreg.backgroundColor), blur: card.backdropFilter,
        radius: card.borderRadius, contain: card.contain, unregBlur: unreg.backdropFilter };
    }, theme);
    assert.deepEqual(s.card.rgb, s.token.rgb, theme + ' card uses --wb-card');
    assert.deepEqual(s.unreg.rgb, s.token.rgb, theme + ' unregistered card uses --wb-card');
    near(s.card.alpha, 0.82, 0.005, theme + ' card alpha');
    assert.deepEqual([s.blur, s.unregBlur, s.radius], ['none', 'none', '10px'], theme);
    // Computed style serializes `layout style paint` as its `content` shorthand.
    assert.ok(s.contain === 'content' || ['layout', 'style', 'paint'].every(k => s.contain.includes(k)), s.contain);
    seen[theme] = s.card.rgb.join();
  }
  assert.notEqual(seen.light, seen.dark, 'light and dark cards differ');
}

// Both list gutters match: the scrollbar (overlay: 0) plus right padding equals
// the left padding.
async function checkGutters(page) {
  for (const mode of ['menu-slot', 'menu-full']) {
    await apply(page, 'meadow', mode);
    const g = await page.evaluate(() => {
      const list = document.getElementById('rlist'), r = list.getBoundingClientRect();
      const card = list.querySelector(':scope > .rws').getBoundingClientRect();
      return { left: card.left - r.left, right: r.right - card.right };
    });
    near(g.left, 8, 0.5, mode + ' left gutter');
    near(g.right, g.left, 0.5, mode + ' symmetric gutters ' + JSON.stringify(g));
  }
}

function ready(page) {
  return page.waitForFunction(() => modeQA.config && window.WsCompanion?.debugStage?.()?.vrm?.loaded, null, { timeout: 60000 });
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: [
      '--disable-features=LocalNetworkAccessChecks,LocalNetworkAccessChecksWebSocket',
      ...(captureDir ? ['--enable-gpu'] : ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader']),
    ],
  });
  try {
    const page = await browser.newPage({ viewport: { width: 1680, height: 960 } });
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    page.on('console', event => { if (event.type() === 'error') errors.push(event.text() + ' ' + event.location().url); });
    await page.addInitScript(instrument);
    await page.route('**/api/companion/agents', route => route.fulfill({ json: { resolved_agents: {} } }));
    await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [], rev: 0 } }));
    // This companion fixture has no lock service; match the empty locksView.
    await page.route('**/api/locks?*', route => route.fulfill({ json: {
      rev: 0, can_fence: false,
      summary: { active: 0, remote_active: 0, queued: 0, has_suspect: false, has_fencing: false },
      hosts: [], active: [], queued: [], history: [],
    } }));
    await page.goto(base + '/s/alpha01');
    await ready(page);

    if (process.env.WS_COMPANION_HIDE_ONLY) {
      await checkCharacterHide(page);
      assert.deepEqual(errors, []);
      return;
    }
    await checkScene(page, 'meadow', true);
    console.log('meadow: placement, layering, padding, elevation, bottom-row hits and context reuse verified in 4 modes');
    await checkPassThrough(page);
    await checkGutters(page);
    await checkThemes(page);
    console.log('scene-front pass-through, symmetric card gutters and light/dark frosted tokens verified');
    await checkScene(page, 'colosseum', false);
    console.log('colosseum: placement, layering, padding, elevation, bottom-row hits and context reuse verified in 4 modes');
    await checkResize(page);
    console.log('split bay/crown resize, clamps, persistence across reload and bottom 152px floor verified');
    if (captureDir) {
      await require('./companion-window-modes-visual.cjs')({ browser, page, dir: captureDir, apply, scrollTo, drag, ready });
    }
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
