'use strict';

const assert = require('node:assert/strict');
const zlib = require('node:zlib');

let playwright;
try {
  playwright = require(process.env.WS_PLAYWRIGHT_MODULE || 'playwright');
} catch (error) {
  console.log('SKIP Playwright missing:', error.message);
  process.exit(77);
}
const { chromium } = playwright;

const [base, packId, altPackId] = process.argv.slice(2);
if (!base || !packId || !altPackId) {
  console.error('usage: companion-rig-studio-quad.browser.cjs <base> <packId> <altPackId>');
  process.exit(2);
}

const PANE_IDS = ['perspective', 'front', 'right', 'top'];
const sub = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
const norm = v => {
  const len = Math.hypot(v[0], v[1], v[2]) || 1;
  return [v[0] / len, v[1] / len, v[2] / len];
};
const dist = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);
const closeArr = (a, b, eps = 1e-4) => a.length === b.length && a.every((v, i) => Math.abs(v - b[i]) <= eps);

function decodePng(buf) {
  let pos = 8;
  let width = 0;
  let height = 0;
  let colorType = 6;
  const idat = [];
  while (pos + 8 <= buf.length) {
    const len = buf.readUInt32BE(pos);
    const type = buf.subarray(pos + 4, pos + 8).toString('ascii');
    const data = buf.subarray(pos + 8, pos + 8 + len);
    pos += 12 + len;
    if (type === 'IHDR') {
      width = data.readUInt32BE(0);
      height = data.readUInt32BE(4);
      assert.equal(data[8], 8, 'expected 8-bit PNG depth');
      colorType = data[9];
    } else if (type === 'IDAT') {
      idat.push(data);
    } else if (type === 'IEND') {
      break;
    }
  }
  const bpp = colorType === 6 ? 4 : 3;
  const raw = zlib.inflateSync(Buffer.concat(idat));
  const stride = width * bpp;
  const rgba = Buffer.alloc(width * height * 4);
  const paeth = (a, b, c) => {
    const p = a + b - c;
    const pa = Math.abs(p - a);
    const pb = Math.abs(p - b);
    const pc = Math.abs(p - c);
    return pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
  };
  let prev = Buffer.alloc(stride);
  for (let y = 0; y < height; y++) {
    const rowStart = y * (stride + 1);
    const filter = raw[rowStart];
    const curr = Buffer.alloc(stride);
    for (let i = 0; i < stride; i++) {
      const a = i >= bpp ? curr[i - bpp] : 0;
      const b = prev[i];
      const c = i >= bpp ? prev[i - bpp] : 0;
      const v = raw[rowStart + 1 + i];
      curr[i] = (
        filter === 0 ? v :
        filter === 1 ? v + a :
        filter === 2 ? v + b :
        filter === 3 ? v + ((a + b) >> 1) :
        v + paeth(a, b, c)
      ) & 0xff;
    }
    for (let x = 0; x < width; x++) {
      const s = x * bpp;
      const d = (y * width + x) * 4;
      rgba[d] = curr[s];
      rgba[d + 1] = curr[s + 1];
      rgba[d + 2] = curr[s + 2];
      rgba[d + 3] = bpp === 4 ? curr[s + 3] : 255;
    }
    prev = curr;
  }
  return { width, height, rgba };
}

function panePixelStats(png, canvasBox, paneBox) {
  const sx = png.width / Math.max(1, canvasBox.width);
  const sy = png.height / Math.max(1, canvasBox.height);
  const x0 = Math.max(0, Math.floor((paneBox.x - canvasBox.x + 16) * sx));
  const y0 = Math.max(0, Math.floor((paneBox.y - canvasBox.y + 60) * sy));
  const x1 = Math.min(png.width - 1, Math.floor((paneBox.x + paneBox.width - canvasBox.x - 16) * sx));
  const y1 = Math.min(png.height - 1, Math.floor((paneBox.y + paneBox.height - canvasBox.y - 16) * sy));
  const bgR = png.rgba[(y0 * png.width + x0) * 4];
  const bgG = png.rgba[(y0 * png.width + x0) * 4 + 1];
  const bgB = png.rgba[(y0 * png.width + x0) * 4 + 2];
  let total = 0;
  let diff = 0;
  let sumX = 0;
  let sumY = 0;
  let sumLuma = 0;
  for (let y = y0; y <= y1; y += 2) {
    for (let x = x0; x <= x1; x += 2) {
      const idx = (y * png.width + x) * 4;
      const r = png.rgba[idx];
      const g = png.rgba[idx + 1];
      const b = png.rgba[idx + 2];
      const delta = Math.abs(r - bgR) + Math.abs(g - bgG) + Math.abs(b - bgB);
      total++;
      sumLuma += r + g + b;
      if (delta > 18) {
        diff++;
        sumX += (x - x0) / Math.max(1, x1 - x0);
        sumY += (y - y0) / Math.max(1, y1 - y0);
      }
    }
  }
  return {
    total,
    diff,
    ratio: diff / Math.max(1, total),
    meanLuma: sumLuma / Math.max(1, total * 3),
    cx: diff ? sumX / diff : 0,
    cy: diff ? sumY / diff : 0,
  };
}

// Idle means the on-demand loop stopped and stayed stopped for two frames.
// Layout changes (resize, pack switch) may deliver ResizeObserver callbacks
// over several frames, each requesting one render; a loop that never settles
// still fails at the shared deadline.
async function waitIdle(page, label = 'idle') {
  const deadline = Date.now() + 15000;
  for (let late = 0; ; late++) {
    await page.waitForFunction(() => {
      const stage = window.WsCompanion?._rigStudio?.stage;
      return stage && stage.getDebugState().rafActive === false;
    }, { timeout: Math.max(1, deadline - Date.now()) });
    const stable = await page.evaluate(() => new Promise(resolve => {
      const stage = window.WsCompanion._rigStudio.stage;
      const c0 = stage.getDebugState().renderCount;
      requestAnimationFrame(() => requestAnimationFrame(() => {
        const s = stage.getDebugState();
        resolve({ c0, c1: s.renderCount, rafActive: s.rafActive });
      }));
    }));
    if (stable.rafActive === false && stable.c1 === stable.c0) {
      if (late) console.log(`${label}: idle after ${late} late render request(s)`);
      return stable.c1;
    }
    assert.ok(Date.now() < deadline, `${label}: render loop never settled: ${JSON.stringify(stable)}`);
  }
}

async function safePointInPane(page, id, fracX = 0.72, fracY = 0.62) {
  return page.evaluate(({ id: paneId, fx, fy }) => {
    const el = document.querySelector(`.rs-quad-pane[data-quad-pane="${paneId}"]`);
    if (!el) return null;
    const r = el.getBoundingClientRect();
    const vpBar = document.querySelector('.rs-vp-bar')?.getBoundingClientRect();
    const strip = document.querySelector('.rsa-strip')?.getBoundingClientRect();
    const xCandidate = r.left + r.width * fx;
    const stripOverlapsX = strip && xCandidate >= strip.left - 8 && xCandidate <= strip.right + 8;
    const topGuard = Math.max(r.top + 8, vpBar ? vpBar.bottom + 8 : 0, stripOverlapsX && strip.height > 0 ? strip.bottom + 8 : 0);
    const pip = document.querySelector('#pipCard')?.getBoundingClientRect();
    const pipVisible = pip && pip.width > 0 && pip.height > 0;
    let x = r.left + r.width * fx;
    let y = Math.max(topGuard, r.top + r.height * fy);
    if (pipVisible && x >= pip.left - 8 && x <= pip.right + 8 && y >= pip.top - 8 && y <= pip.bottom + 8) {
      x = Math.max(r.left + 24, pip.left - 24);
      y = Math.max(topGuard, Math.min(r.bottom - 24, r.top + r.height * 0.45));
    }
    const hit = document.elementFromPoint(x, y);
    const occluder = hit && hit !== el && !el.contains(hit)
      ? `${hit.tagName.toLowerCase()}${hit.id ? '#' + hit.id : ''} in ${hit.closest('[id]')?.id || '?'}`
      : null;
    return { x, y, occluder, rect: { left: r.left, top: r.top, right: r.right, bottom: r.bottom, width: r.width, height: r.height } };
  }, { id, fx: fracX, fy: fracY });
}

// Hover and picking must start on the pane itself, never on an overlay above it.
async function visiblePointInPane(page, id, fracX, fracY) {
  const pt = await safePointInPane(page, id, fracX, fracY);
  assert.ok(pt, `pane ${id} is missing`);
  assert.equal(pt.occluder, null, `pane ${id} point ${pt.x},${pt.y} is covered by ${pt.occluder}`);
  return pt;
}

// Waits for the hovered pane to become active; on timeout the error names the
// pane, the hit-tested element chain, and the controller state at that point.
async function waitActivePane(page, id, pt) {
  try {
    await page.waitForFunction(want => window.WsCompanion._rigStudio.stage.getDebugState().quad.active === want, id, { timeout: 5000 });
  } catch (error) {
    const probe = await page.evaluate(({ x, y }) => {
      const chain = [];
      for (let n = document.elementFromPoint(x, y); n && chain.length < 8; n = n.parentElement) {
        chain.push(`${n.tagName.toLowerCase()}${n.id ? '#' + n.id : ''}${n.className && typeof n.className === 'string' ? '.' + n.className.trim().split(/\s+/).join('.') : ''}`);
      }
      const q = window.WsCompanion._rigStudio.stage.getDebugState().quad;
      return { chain, active: q?.active, locked: q?.locked, enabled: q?.enabled };
    }, pt);
    throw new Error(`pane ${id} did not activate at ${JSON.stringify(pt)}: ${JSON.stringify(probe)}; ${error.message}`);
  }
}

(async () => {
  let browser;
  try {
    browser = await chromium.launch({
      headless: true,
      args: [
        '--use-gl=angle',
        '--use-angle=swiftshader',
        '--enable-unsafe-swiftshader',
        '--ignore-gpu-blocklist',
      ],
    });
  } catch (error) {
    console.log('SKIP Chromium missing:', error.message);
    process.exit(77);
  }

  const errors = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
    const page = await context.newPage();
    page.on('pageerror', err => errors.push(`pageerror: ${err.message}`));
    page.on('console', msg => {
      if (msg.type() === 'error') errors.push(`console.error: ${msg.text()} @ ${msg.location()?.url || '?'}`);
    });
    await page.addInitScript(() => {
      const tracked = [];
      window.__wsWebglContexts = tracked;
      const orig = HTMLCanvasElement.prototype.getContext;
      HTMLCanvasElement.prototype.getContext = function (kind, opts) {
        const res = orig.call(this, kind, opts);
        if (res && (kind === 'webgl' || kind === 'webgl2' || kind === 'experimental-webgl')) {
          if (!tracked.some(entry => entry.ctx === res)) {
            tracked.push({ id: this.id || '', kind, ctx: res });
          }
        }
        return res;
      };
    });

    const stage = () => page.evaluate(() => window.WsCompanion._rigStudio.stage.getDebugState());
    const camState = () => page.evaluate(() => window.WsCompanion._rigStudio.stage.getCameraState());
    const selection = () => page.evaluate(() => window.WsCompanion._rigStudio.author.getSelection());
    const draft = () => page.evaluate(() => window.WsCompanion._rigStudio.author.getDraftPoseState());

    await page.goto(`${base}/companion/studio?pack=${encodeURIComponent(packId)}`, { waitUntil: 'domcontentloaded' });
    await page.waitForFunction(() => {
      const st = window.WsCompanion?._rigStudio?.stage;
      return st && st.getDebugState().ready === true && window.WsRigStudio?.getState?.().selectedKey === 'quad';
    }, { timeout: 30000 });
    await waitIdle(page, 'boot');

    // Verify exactly one WebGL canvas and one WebGL context.
    const glMeta = await page.evaluate(() => ({
      canvasCount: document.querySelectorAll('#vp canvas').length,
      studioCanvasCount: document.querySelectorAll('#studioCanvas').length,
      contexts: (window.__wsWebglContexts || []).map(c => ({ id: c.id, kind: c.kind })),
      quadInitial: window.WsCompanion._rigStudio.stage.isQuadView(),
    }));
    assert.equal(glMeta.studioCanvasCount, 1, 'exactly one #studioCanvas');
    assert.equal(glMeta.canvasCount, 1, 'viewport owns one WebGL canvas');
    assert.equal(glMeta.contexts.length, 1, `expected 1 WebGL context, got ${JSON.stringify(glMeta.contexts)}`);
    assert.equal(glMeta.contexts[0].id, 'studioCanvas');
    assert.equal(glMeta.quadInitial, false, 'single-view is default');

    // Select cue + adjust single-pane orbit pose before entering quad mode.
    await page.locator('#btnInspectorToggle').click();
    const ikTitle = page.locator('#studioInspectorProperties .rsa-cue[data-op="ik"] .rsa-cue-title').first();
    await ikTitle.click();
    await page.waitForFunction(() => window.WsRigStudio.getStageDebug().poleHandle?.visible === true);
    const selBefore = await selection();
    assert.equal(selBefore.kind, 'cue');
    assert.equal((await stage()).attachedGizmo, 'target');

    const canvasBox = await page.locator('#studioCanvas').boundingBox();
    await page.mouse.move(canvasBox.x + 80, canvasBox.y + 90);
    await page.mouse.down();
    await page.mouse.move(canvasBox.x + 150, canvasBox.y + 135, { steps: 6 });
    await page.mouse.up();
    await waitIdle(page, 'single orbit before quad');
    const singleBefore = await camState();

    // Toggle Quad View ON via toolbar button.
    await page.locator('#btnQuadView').click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.stage.isQuadView() === true);
    assert.equal(await page.locator('#btnQuadView').getAttribute('aria-pressed'), 'true');

    const qStart = (await stage()).quad;
    assert.ok(qStart && qStart.enabled === true && qStart.locked === false, JSON.stringify(qStart));
    assert.equal(qStart.active, 'perspective', 'initial active pane defaults to perspective');
    assert.deepEqual(qStart.panes.map(p => p.id), PANE_IDS);
    assert.deepEqual(qStart.panes.map(p => p.orthographic), [false, true, true, true]);
    assert.deepEqual(qStart.panes.map(p => p.rotate), [true, false, false, false]);

    // Check DOM overlay panes, labels, and active aria-current.
    const paneDom = await page.evaluate(() => [...document.querySelectorAll('.rs-quad-pane')].map(n => ({
      id: n.dataset.quadPane,
      current: n.getAttribute('aria-current'),
      ariaLabel: n.getAttribute('aria-label'),
      labelText: n.querySelector('.rs-quad-label')?.textContent?.trim() || '',
    })));
    assert.deepEqual(paneDom.map(p => p.id), PANE_IDS);
    for (const p of paneDom) {
      assert.ok(p.labelText.length > 0, `pane ${p.id} missing label text`);
      assert.equal(p.current, p.id === 'perspective' ? 'true' : 'false');
    }
    assert.ok(paneDom[0].ariaLabel.length > paneDom[0].labelText.length, 'active pane aria-label announces active suffix');

    // Check non-overlapping 2x2 rects & Blender camera conventions.
    const [pPersp, pFront, pRight, pTop] = qStart.panes;
    assert.ok(pPersp.rect.x < pFront.rect.x && pPersp.rect.y === pFront.rect.y);
    assert.ok(pRight.rect.y > pPersp.rect.y && pTop.rect.x > pRight.rect.x);
    assert.ok(Math.abs(pPersp.rect.w + pFront.rect.w - canvasBox.width) <= 2);
    assert.ok(Math.abs(pPersp.rect.h + pRight.rect.h - canvasBox.height) <= 2);
    assert.ok(norm(sub(pTop.position, pTop.target))[1] > 0.99, 'Top pane looks along +Y -> origin');
    assert.ok(dot(norm(pTop.up), [0, 0, -1]) > 0.99, 'Top pane screen-up is -Z');
    assert.ok(norm(sub(pFront.position, pFront.target))[2] > 0.99, 'Front pane looks along +Z -> origin');
    assert.ok(dot(norm(pFront.up), [0, 1, 0]) > 0.99, 'Front pane screen-up is +Y');
    assert.ok(norm(sub(pRight.position, pRight.target))[0] > 0.99, 'Right pane looks along +X -> origin');
    assert.ok(dot(norm(pRight.up), [0, 1, 0]) > 0.99, 'Right pane screen-up is +Y');

    const stripLayout = await page.evaluate(() => {
      const rect = sel => document.querySelector(sel).getBoundingClientRect();
      const strip = rect('.rsa-strip'), viewport = document.querySelector('.rsa-strip').parentElement.getBoundingClientRect();
      const overlaps = other => strip.left < other.right && strip.right > other.left &&
        strip.top < other.bottom && strip.bottom > other.top;
      return { rightInset: viewport.right - strip.right, topInset: strip.top - viewport.top,
        clearLabels: [...document.querySelectorAll('.rs-quad-label')].every(n => !overlaps(n.getBoundingClientRect())),
        clearToolbar: !overlaps(rect('.rs-vp-bar')), clearPip: !overlaps(rect('#pipCard')) };
    });
    assert.ok(Math.abs(stripLayout.rightInset - 8) <= 1, JSON.stringify(stripLayout));
    assert.ok(Math.abs(stripLayout.topInset - 48) <= 1, JSON.stringify(stripLayout));
    assert.ok(stripLayout.clearLabels && stripLayout.clearToolbar && stripLayout.clearPip, JSON.stringify(stripLayout));

    // Selection & gizmo attachment survive quad entry.
    assert.deepEqual(await selection(), selBefore, 'selection preserved across quad toggle');
    assert.equal((await stage()).attachedGizmo, 'target');

    // Verify actual 4-pane WebGL rendering pixels from compositor screenshot.
    await waitIdle(page, 'quad entered');
    const quadPng = decodePng(await page.locator('#studioCanvas').screenshot());
    const paneBoxes = await page.evaluate(() => Object.fromEntries(
      [...document.querySelectorAll('.rs-quad-pane')].map(n => {
        const b = n.getBoundingClientRect();
        return [n.dataset.quadPane, { x: b.x, y: b.y, width: b.width, height: b.height }];
      })
    ));
    const stats = Object.fromEntries(PANE_IDS.map(id => [id, panePixelStats(quadPng, canvasBox, paneBoxes[id])]));
    for (const id of PANE_IDS) {
      assert.ok(stats[id].ratio > 0.004, `pane ${id} appears blank: ${JSON.stringify(stats[id])}`);
    }
    assert.ok(
      Math.hypot(stats.top.cx - stats.front.cx, stats.top.cy - stats.front.cy) > 0.01 ||
      Math.abs(stats.top.ratio - stats.front.ratio) > 0.004 ||
      Math.abs(stats.front.ratio - stats.right.ratio) > 0.004,
      `panes must render distinct projections: ${JSON.stringify(stats)}`
    );

    // Below 700px the viewport row turns the Inspector into an overlay sheet
    // over the right side of the viewport, covering most of the Right pane.
    // Close it (visibility only) so every pane is reachable by pointer.
    await page.locator('#btnInspectorToggle').click();
    assert.equal(await page.locator('#studioInspectorPane').isVisible(), false);
    assert.deepEqual(await selection(), selBefore, 'closing the Inspector keeps the selection');

    // Hover switches active pane & targetScreen tracks the hovered pane.
    for (const id of ['top', 'front', 'right']) {
      const pt = await visiblePointInPane(page, id);
      await page.mouse.move(pt.x, pt.y);
      await waitActivePane(page, id, pt);
      const dbg = await stage();
      assert.equal(await page.locator(`.rs-quad-pane[data-quad-pane="${id}"]`).getAttribute('aria-current'), 'true');
      assert.ok(dbg.targetScreen, `targetScreen present in ${id}`);
      assert.ok(
        dbg.targetScreen.x >= pt.rect.left - 1 && dbg.targetScreen.x <= pt.rect.right + 1 &&
        dbg.targetScreen.y >= pt.rect.top - 1 && dbg.targetScreen.y <= pt.rect.bottom + 1,
        `${id} targetScreen ${JSON.stringify(dbg.targetScreen)} must fall inside ${JSON.stringify(pt.rect)}`
      );
    }

    // Per-pane NDC picking in Right pane (pole -> target pick via projected handle).
    await page.locator('[data-strip-slot="pole"]').click();
    assert.equal((await selection()).slot, 'pole');
    const rightHover = await visiblePointInPane(page, 'right');
    await page.mouse.move(rightHover.x, rightHover.y);
    await waitActivePane(page, 'right', rightHover);
    const rightTarget = (await stage()).targetScreen;
    await page.mouse.click(rightTarget.x, rightTarget.y);
    await page.waitForFunction(() => window.WsCompanion._rigStudio.author.getSelection().slot === 'target');
    assert.equal((await stage()).attachedGizmo, 'target');

    // Drag transform gizmo in Front pane and cross into Right pane: pane stays locked and gesture-rejected toggle stays synced.
    const frontHover = await visiblePointInPane(page, 'front');
    await page.mouse.move(frontHover.x, frontHover.y);
    await waitActivePane(page, 'front', frontHover);
    await page.locator('[data-strip-mode="translate"]').click();
    const rightDrop = await visiblePointInPane(page, 'right', 0.55, 0.65);
    let dragSucceeded = false;
    for (const [dx, dy] of [[0, 0], [0, -14], [14, 0], [0, -24], [24, 0], [-14, 0], [0, 14]]) {
      const origin = (await stage()).targetScreen;
      await page.mouse.move(origin.x + dx, origin.y + dy);
      await page.mouse.down();
      const lockedState = (await stage()).quad;
      assert.equal(lockedState.locked, true, 'pointerdown locks active pane');
      assert.equal(lockedState.active, 'front');
      await page.mouse.move(rightDrop.x, rightDrop.y, { steps: 10 });
      const midDrag = await stage();
      assert.equal(midDrag.quad.locked, true, 'crossing into right pane keeps drag locked');
      assert.equal(midDrag.quad.active, 'front', 'crossing boundary must not switch active pane during drag');
      // Gesture-rejected toggle leaves stage & toolbar pressed state synchronized.
      const rejected = await page.evaluate(() => {
        document.getElementById('btnQuadView').click();
        return {
          isQuad: window.WsCompanion._rigStudio.stage.isQuadView(),
          pressed: document.getElementById('btnQuadView').getAttribute('aria-pressed'),
        };
      });
      assert.deepEqual(rejected, { isQuad: true, pressed: 'true' }, 'rejected toggle keeps aria-pressed synced');
      await page.mouse.up();
      assert.equal((await stage()).quad.locked, false, 'pointerup clears lock');
      if ((await draft()).dirty) {
        dragSucceeded = true;
        break;
      }
    }
    assert.ok(dragSucceeded, 'per-pane gizmo drag dirtied draft');

    // Wheel zoom on Top ortho pane + orbit on Perspective + pan on Front ortho pane.
    const beforeNav = (await stage()).quad.panes;
    const topZoomBefore = beforeNav.find(p => p.id === 'top').span;
    const topDirBefore = norm(sub(beforeNav.find(p => p.id === 'top').position, beforeNav.find(p => p.id === 'top').target));
    const topSafe = await visiblePointInPane(page, 'top');
    await page.mouse.move(topSafe.x, topSafe.y);
    await page.mouse.wheel(0, -240);
    await waitIdle(page, 'ortho wheel zoom');
    const topAfterZoom = (await stage()).quad.panes.find(p => p.id === 'top');
    assert.ok(topAfterZoom.span < topZoomBefore, 'wheel reduces shared span');
    const assertSync = async () => {
      const ps = (await stage()).quad.panes, perspective = ps[0];
      for (const p of ps.filter(p => p.orthographic)) {
        assert.ok(closeArr(p.target, perspective.target, 1e-6), p.id + ' shared target');
        assert.ok(Math.abs(p.span - ps[1].span) < 1e-6, p.id + ' shared span');
        assert.equal(p.zoom, 1);
      }
      return ps;
    };
    const zoomed = await assertSync();
    assert.ok(dist(zoomed[1].position, zoomed[1].target) < dist(beforeNav[1].position, beforeNav[1].target), 'Top zoom moves Perspective closer');
    assert.ok(dot(norm(sub(topAfterZoom.position, topAfterZoom.target)), topDirBefore) > 0.999, 'ortho wheel does not rotate');

    const perspBefore = (await stage()).quad.panes.find(p => p.id === 'perspective');
    const perspDirBefore = norm(sub(perspBefore.position, perspBefore.target));
    const perspSafe = await visiblePointInPane(page, 'perspective', 0.78, 0.6);
    await page.mouse.move(perspSafe.x, perspSafe.y);
    await page.mouse.down();
    await page.mouse.move(perspSafe.x - 55, perspSafe.y + 35, { steps: 6 });
    await page.mouse.up();
    await waitIdle(page, 'perspective orbit');
    await assertSync();
    const perspAfter = (await stage()).quad.panes.find(p => p.id === 'perspective');
    assert.ok(dot(norm(sub(perspAfter.position, perspAfter.target)), perspDirBefore) < 0.99, 'perspective drag orbits');

    const frontBeforePan = (await stage()).quad.panes.find(p => p.id === 'front');
    const frontSafeBg = await visiblePointInPane(page, 'front', 0.85, 0.85);
    await page.mouse.move(frontSafeBg.x, frontSafeBg.y);
    await page.mouse.down({ button: 'right' });
    await page.mouse.move(frontSafeBg.x - 40, frontSafeBg.y - 25, { steps: 5 });
    await page.mouse.up({ button: 'right' });
    await waitIdle(page, 'front ortho pan');
    const frontAfterPan = (await stage()).quad.panes.find(p => p.id === 'front');
    assert.ok(dist(frontAfterPan.target, frontBeforePan.target) > 0.01, 'ortho drag pans target');
    assert.ok(norm(sub(frontAfterPan.position, frontAfterPan.target))[2] > 0.99, 'ortho pan keeps +Z direction');

    await assertSync();
    const perspectivePoint = await visiblePointInPane(page, 'perspective', .8, .8);
    await page.mouse.move(perspectivePoint.x, perspectivePoint.y);
    await page.mouse.wheel(0, 180);
    await waitIdle(page, 'perspective zoom'); await assertSync();
    await page.mouse.down({ button: 'right' });
    await page.mouse.move(perspectivePoint.x - 30, perspectivePoint.y - 20, { steps: 5 });
    await page.mouse.up({ button: 'right' });
    await waitIdle(page, 'perspective pan'); await assertSync();

    // Switch drivers immediately after a damped right-drag, before waiting idle.
    for (const [from, to] of [['perspective', 'top'], ['front', 'perspective']]) {
      const start = await visiblePointInPane(page, from, .85, .85);
      await page.mouse.move(start.x, start.y);
      await page.mouse.down({ button: 'right' });
      await page.mouse.move(start.x - 35, start.y - 20, { steps: 3 });
      await page.mouse.up({ button: 'right' });
      const next = await visiblePointInPane(page, to, .85, .85);
      await page.mouse.move(next.x, next.y);
      await page.mouse.down({ button: 'right' });
      const handed = await assertSync();
      // A stationary new gesture drains the prior driver's residual velocity
      // without applying it to the shared pose.
      await page.evaluate(() => new Promise(resolve => {
        let n = 8;
        const frame = () => --n ? requestAnimationFrame(frame) : resolve();
        requestAnimationFrame(frame);
      }));
      const held = await assertSync();
      assert.ok(closeArr(held[1].target, handed[1].target, 1e-6), 'handoff stops prior damping');
      assert.ok(closeArr(held[1].position, handed[1].position, 1e-6), 'handoff keeps camera pose');
      await page.mouse.move(next.x - 25, next.y - 15, { steps: 3 });
      await page.mouse.up({ button: 'right' });
      await waitIdle(page, 'driver handoff'); await assertSync();
    }

    // Presets, Reset, and F key focus frame all panes while leaving saved single pose untouched.
    await page.locator('#btnCamMenu').click();
    await page.locator('#popCamera [data-cam-preset="face"]').click();
    await waitIdle(page, 'preset face');
    const facePanes = (await stage()).quad.panes;
    assert.ok(dist(facePanes[0].target, topAfterZoom.target) > 0.01, 'preset reframes panes');
    await page.locator('#btnCamMenu').click();
    await page.locator('#btnCamReset').click();
    await waitIdle(page, 'camera reset');
    const resetPanes = (await stage()).quad.panes;
    assert.ok(dist(resetPanes[0].target, facePanes[0].target) > 0.01 || dist(resetPanes[1].position, facePanes[1].position) > 0.01, 'reset reframes panes');
    // Reset closes the Camera menu itself; a stray Escape would clear the selection.
    assert.equal(await page.locator('#popCamera').isVisible(), false, 'Reset closes the Camera menu');

    // F with active cue focuses all panes on selection target.
    assert.equal((await selection()).slot, 'target', 'F-with-selection step keeps the picked target');
    await page.evaluate(() => document.activeElement?.blur?.());
    await page.keyboard.press('KeyF');
    await waitIdle(page, 'F with selection');
    const focusWithSel = (await stage()).quad.panes;
    assert.ok(dist(focusWithSel[2].target, resetPanes[2].target) > 0.01, 'F moves pane targets onto selection');
    for (const [i, p] of focusWithSel.entries()) {
      assert.ok(closeArr(p.target, focusWithSel[2].target, 1e-6), `F focuses ${p.id} on the shared selection target`);
      const before = norm(sub(resetPanes[i].position, resetPanes[i].target));
      assert.ok(dot(norm(sub(p.position, p.target)), before) > 0.9999, `F keeps ${p.id} view direction`);
    }

    // F with cleared selection falls back to full framing.
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => window.WsCompanion._rigStudio.author.getSelection().kind === 'none');
    await page.evaluate(() => document.activeElement?.blur?.());
    await page.keyboard.press('KeyF');
    await waitIdle(page, 'F fallback full');
    const focusFull = (await stage()).quad.panes;
    assert.ok(dist(focusFull[2].target, focusWithSel[2].target) > 0.01, 'F without selection fits full model');

    // Exact single-pane camera restoration on toggle off.
    await page.locator('#btnQuadView').click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.stage.isQuadView() === false);
    await waitIdle(page, 'restore single');
    const singleAfter = await camState();
    assert.ok(closeArr(singleAfter.position, singleBefore.position, 1e-4), `single pos mismatch: ${JSON.stringify({ singleBefore, singleAfter })}`);
    assert.ok(closeArr(singleAfter.target, singleBefore.target, 1e-4), `single target mismatch: ${JSON.stringify({ singleBefore, singleAfter })}`);
    assert.equal(await page.locator('.rs-quad-pane').count(), 4);
    assert.equal(await page.locator('.rs-quad-layer').isVisible(), false);

    // Toggle back on: slot framing updates all panes AND replaces saved single pose.
    await page.locator('#btnQuadView').click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.stage.isQuadView() === true);
    await page.locator('#btnViewMenu').click();
    await page.locator('#segSlot [data-slot="360"]').click();
    await page.keyboard.press('Escape');
    await waitIdle(page, 'slot 360 in quad');
    assert.equal((await stage()).slotPx, 360);
    await page.locator('#btnQuadView').click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.stage.isQuadView() === false);
    const singleSlot360 = await camState();
    assert.ok(dist(singleSlot360.position, singleBefore.position) > 0.01 || dist(singleSlot360.target, singleBefore.target) > 0.01, 'slot change replaces saved pose');

    // Re-enter Quad for PiP, capture coexistence, model switch, resize, reload, idle.
    const pipPassesSingle = (await stage()).pip?.passCount ?? 0;
    await page.locator('#btnQuadView').click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.stage.isQuadView() === true);
    await waitIdle(page, 're-enter quad');

    // PiP and toolbar stay stacked above quad hit overlay.
    const stacking = await page.evaluate(() => {
      const pip = document.getElementById('pipCard')?.getBoundingClientRect();
      const btn = document.getElementById('btnQuadView')?.getBoundingClientRect();
      const pipHit = pip ? document.elementFromPoint(pip.left + pip.width / 2, pip.top + pip.height / 2) : null;
      const btnHit = btn ? document.elementFromPoint(btn.left + btn.width / 2, btn.top + btn.height / 2) : null;
      return {
        pipVisible: !!pip && pip.width > 0 && pip.height > 0,
        pipAbove: !!pipHit && !!pipHit.closest('#pipCard'),
        btnAbove: !!btnHit && (btnHit.id === 'btnQuadView' || !!btnHit.closest('#btnQuadView')),
        pipCount: window.WsCompanion._rigStudio.stage.getDebugState().pip?.passCount ?? 0,
      };
    });
    assert.equal(stacking.pipVisible, true);
    assert.equal(stacking.pipAbove, true, 'PiP card sits above quad hit overlay');
    assert.equal(stacking.btnAbove, true, 'toolbar toggle sits above quad hit overlay');
    assert.ok(stacking.pipCount > pipPassesSingle, `PiP passes advance in quad view: ${pipPassesSingle} -> ${stacking.pipCount}`);

    // Capture coexistence: trigger composer 4-View capture, then verify interactive quad remains alive.
    const chatFrame = await (await page.locator('#studioChat').elementHandle()).contentFrame();
    await chatFrame.locator('#ctext').waitFor({ state: 'attached', timeout: 30000 });
    await chatFrame.evaluate(() => parent.postMessage({
      wsCompanionCompact: 'agent-state',
      rid: location.pathname.split('/').pop(),
      status: 'idle', process: true, running: false, canControl: true,
    }, location.origin));
    await page.waitForFunction(() => document.querySelector('#studioAgentStatus').dataset.state === 'idle' && !document.querySelector('#btnQuadCapture').disabled);
    const capRes = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/studio/capture') && r.request().method() === 'POST');
    await page.locator('#btnQuadCapture').click();
    assert.equal((await capRes).status(), 200);
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.stage.isQuadView()), true, 'capture leaves quad active');
    const rendersBeforeFollowup = (await stage()).renderCount;
    const postCapSafe = await visiblePointInPane(page, 'top');
    await page.mouse.move(postCapSafe.x, postCapSafe.y);
    await page.mouse.wheel(0, 120);
    await waitIdle(page, 'interactive after capture');
    assert.ok((await stage()).renderCount > rendersBeforeFollowup, 'quad keeps rendering interactively after capture');

    // Switch pack / model in place while quad view is active.
    await page.locator('#packPill').click();
    await page.locator(`#packMenuList [data-pack-id="${altPackId}"]`).click();
    await page.waitForFunction(want => {
      const s = window.WsCompanion?._rigStudio?.stage?.getDebugState?.();
      return s && s.ready === true && s.isVrm0 === true && window.WsRigStudio?.getState?.().packId === want;
    }, altPackId, { timeout: 30000 });
    await waitIdle(page, 'model switch in quad');
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.stage.isQuadView()), true, 'model switch preserves quad mode');

    // Resize updates pane rects to cover full canvas cleanly.
    await page.setViewportSize({ width: 960, height: 720 });
    await waitIdle(page, 'resize 960');
    const box960 = await page.locator('#studioCanvas').boundingBox();
    const panes960 = (await stage()).quad.panes;
    assert.ok(Math.abs(panes960[0].rect.w + panes960[1].rect.w - box960.width) <= 2);
    assert.ok(Math.abs(panes960[0].rect.h + panes960[2].rect.h - box960.height) <= 2);

    // Persisted quadView reloads directly into quad mode with one WebGL context & stops when idle.
    const savedLayout = await page.evaluate(() => JSON.parse(localStorage.getItem('ws.rig-studio.layout.v1') || '{}'));
    assert.equal(savedLayout.quadView, true, 'layout persistence records quadView: true');
    await page.reload({ waitUntil: 'domcontentloaded' });
    await page.waitForFunction(() => window.WsCompanion?._rigStudio?.stage?.getDebugState?.().ready === true, { timeout: 30000 });
    await waitIdle(page, 'reload persisted quad');
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.stage.isQuadView()), true, 'reload restores quad mode');
    assert.equal(await page.locator('#btnQuadView').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('.rs-quad-pane').count(), 4);
    assert.equal(await page.evaluate(() => (window.__wsWebglContexts || []).length), 1, 'reload uses one WebGL context');

    assert.deepEqual(errors, [], `unexpected browser console/page errors: ${errors.join('\n')}`);
    console.log('PASS quad viewport mode browser acceptance');
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
