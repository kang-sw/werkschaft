'use strict';
// Run by TestCompanionRigStudioMarkupBrowser: E2E coverage for Rig Studio
// 4-View snapshot pencil/eraser markup, smooth ctrlKey wheel zoom, Space pan,
// zoomed coordinate mapping, PNG upload + removable composer thumbnail,
// collapsed chat expansion, cancel, pack-change guard, upload-failure
// retention, keyboard isolation, and Dark/Light 1280x800 captures.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const {
  verifyLiveBackdropCycle,
  verifyMarkupLayersAndBackdrop,
  verifyZoom1PanBounds,
  verifyCaptureSrgbParity,
} = require('./companion-rig-studio-markup-backdrop.cjs');

const [base, vrm0, vrm1, envShots] = process.argv.slice(2);
const defaultShotsDir = process.platform === 'win32'
  ? path.join(os.tmpdir(), 'rig-studio-markup-shots')
  : '/tmp/rig-studio-markup-shots';
const shots = envShots || process.env.WS_STUDIO_CAPTURE_DIR || defaultShotsDir;

const key = 'markup_probe';
const clip = {
  schema: 'ws-companion-clip/v2',
  key,
  dur: 2,
  steps: [
    ['at', 0], ['blend', 'std:pose/idle-relaxed', { dur: 0.5 }],
    ['at', 1], ['blend', 'std:pose/idle-relaxed', { dur: 0.5 }],
  ],
};

const problems = [];
let phase = 'load';
let allowUploadFailure = false;
let sawExpectedUpload500 = 0;

function requestFailureCounts(errorText, answered, during) {
  if (errorText !== 'net::ERR_ABORTED') return true;
  return !answered && during !== 'reload';
}

function observe(page) {
  const answered = new WeakSet();
  page.on('pageerror', e => problems.push('pageerror: ' + e.message + ' @' + phase));
  page.on('console', m => {
    if (m.type() !== 'error') return;
    if (allowUploadFailure && m.text().includes('500')) return;
    problems.push('console.error: ' + m.text() + ' @' + phase);
  });
  page.on('response', r => {
    answered.add(r.request());
    if (allowUploadFailure && r.status() === 500 && new URL(r.url()).pathname.endsWith('/studio/capture')) {
      sawExpectedUpload500++;
      return;
    }
    if (r.status() >= 400) {
      problems.push('http ' + r.status() + ': ' + r.request().method() + ' ' + r.url() + ' @' + phase);
    }
  });
  page.on('requestfailed', r => {
    if (requestFailureCounts(r.failure()?.errorText || '', answered.has(r), phase)) {
      problems.push('requestfailed: ' + r.method() + ' ' + r.url() + ' ' + (r.failure()?.errorText || '') + ' @' + phase);
    }
  });
}

async function ready(page, id) {
  await page.waitForFunction(packId => window.WsRigStudio?.getState().packId === packId &&
    window.WsRigStudio.getStageDebug()?.ready &&
    window.WsRigStudio.getStageDebug().renderCount >= 3 &&
    document.querySelector('#vpLoading').hidden &&
    document.querySelector('#studioChat').getAttribute('src'), id, { timeout: 60000 });
}

async function settle(page) {
  await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
}

async function shot(page, name) {
  if (!shots) return;
  await settle(page);
  fs.mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: path.join(shots, name + '.png'), animations: 'disabled' });
}

async function setTheme(page, value) {
  if (await page.evaluate(() => document.documentElement.dataset.theme) !== value) {
    await page.locator('#btnThemeToggle').click();
  }
  await page.waitForFunction(v => document.documentElement.dataset.theme === v, value);
}

async function initChatIdle(page) {
  const childFrame = await (await page.locator('#studioChat').elementHandle()).contentFrame();
  await childFrame.locator('#ctext').waitFor({ state: 'attached', timeout: 30000 });
  await childFrame.evaluate(() => parent.postMessage({
    wsCompanionCompact: 'agent-state',
    rid: location.pathname.split('/').pop(),
    status: 'idle',
    process: true,
    running: false,
    canControl: true,
  }, location.origin));
  await page.waitForFunction(() => document.querySelector('#studioAgentStatus').dataset.state === 'idle' &&
    !document.querySelector('#btnQuadCapture').disabled);
}

async function snapshotStage(page) {
  return page.evaluate(() => {
    const S = window.WsCompanion._rigStudio;
    return {
      camera: S.stage.getCameraState(),
      props: window.WsRigStudio.getStageDebug().propsVisible,
      bone: S.stage.getSelectedAuthorBone(),
      playhead: S.state.playTime,
      draft: S.author.getDraftPoseState(),
      clip: JSON.stringify(S.getSelectedItem().clip),
      xformMode: document.querySelector('[data-xform-mode="translate"]')?.getAttribute('aria-pressed') ?? null,
      inspectorOpen: document.querySelector('#btnInspectorToggle')?.getAttribute('aria-expanded') ?? null,
      dirtyCount: window.WsRigStudio.getState().dirtyCount,
      history: S.history?.getDebugState?.() ?? null,
    };
  });
}

async function waitZoomSettle(page, targetScale) {
  await page.waitForFunction(target => {
    const sheet = document.querySelector('#studioMarkupSheet');
    if (!sheet) return false;
    const t = getComputedStyle(sheet).transform;
    const m = t && t !== 'none' ? new DOMMatrix(t) : new DOMMatrix();
    return Math.abs(m.a - target) < 0.005 && Math.abs(m.d - target) < 0.005;
  }, targetScale, { timeout: 10000 });
  await settle(page);
}

async function enterMarkup(page) {
  await page.locator('#btnStudioMarkup').click();
  await page.locator('#studioMarkup').waitFor({ state: 'visible', timeout: 15000 });
  await page.waitForFunction(() => {
    const bg = document.querySelector('#studioMarkupBackground');
    const snap = document.querySelector('#studioMarkupSnapshot');
    const ink = document.querySelector('#studioMarkupInk');
    return bg && snap && ink &&
      bg.width === 1024 && bg.height === 1024 &&
      snap.width === 1024 && snap.height === 1024 &&
      ink.width === 1024 && ink.height === 1024;
  });
}

async function drawLine(page, x0, y0, x1, y1, steps = 10) {
  await page.mouse.move(x0, y0);
  await page.mouse.down();
  await page.mouse.move(x1, y1, { steps });
  await page.mouse.up();
}

async function inkStats(page) {
  return page.evaluate(() => {
    const ink = document.querySelector('#studioMarkupInk');
    const data = ink.getContext('2d').getImageData(0, 0, 1024, 1024).data;
    let nonZeroAlpha = 0;
    let hash = 2166136261;
    for (let i = 0; i < data.length; i += 4) {
      const a = data[i + 3];
      if (a > 0) {
        nonZeroAlpha++;
        hash = Math.imul(hash ^ i ^ data[i] ^ (data[i + 1] << 8) ^ (data[i + 2] << 16) ^ (a << 24), 16777619) >>> 0;
      }
    }
    return { nonZeroAlpha, hash };
  });
}

async function sampleCanvasRegion(page, selector, cx, cy, radius) {
  return page.evaluate(({ selector, cx, cy, radius }) => {
    const canvas = document.querySelector(selector);
    const x0 = Math.max(0, Math.floor(cx - radius));
    const y0 = Math.max(0, Math.floor(cy - radius));
    const x1 = Math.min(1023, Math.ceil(cx + radius));
    const y1 = Math.min(1023, Math.ceil(cy + radius));
    const w = x1 - x0 + 1;
    const h = y1 - y0 + 1;
    const data = canvas.getContext('2d').getImageData(x0, y0, w, h).data;
    let nonZeroAlpha = 0, red = 0, green = 0, blue = 0;
    let sample = null;
    for (let i = 0; i < data.length; i += 4) {
      const r = data[i], g = data[i + 1], b = data[i + 2], a = data[i + 3];
      if (a > 0) nonZeroAlpha++;
      if (a > 180 && r > 190 && g < 110 && b < 110) red++;
      if (a > 180 && g > 150 && r < 90 && b < 140) green++;
      if (a > 180 && b > 190 && r < 110) blue++;
      if (!sample && a > 180) sample = [r, g, b, a];
    }
    return { nonZeroAlpha, red, green, blue, sample, total: w * h };
  }, { selector, cx, cy, radius });
}

async function snapshotDistinctColors(page) {
  return page.evaluate(() => {
    const data = document.querySelector('#studioMarkupSnapshot').getContext('2d').getImageData(0, 0, 1024, 1024).data;
    const seen = new Set();
    for (let i = 0; i < data.length; i += 64) {
      seen.add((data[i] << 16) | (data[i + 1] << 8) | data[i + 2]);
      if (seen.size >= 32) break;
    }
    return seen.size;
  });
}

async function zoomTo200ByWheel(page) {
  // Normalization clamps each wheel step to +-0.3 log units; split
  // deltaY = -Math.log(2) / 0.01 across 3 successive events so each step is
  // ~0.231 <= 0.3 and total scale hits exactly 2.00 (200%).
  const stepDeltaY = (-Math.log(2) / 0.01) / 3;
  await page.evaluate(deltaY => {
    const stage = document.querySelector('#studioMarkupStage');
    const r = stage.getBoundingClientRect();
    const clientX = r.left + r.width / 2;
    const clientY = r.top + r.height / 2;
    for (let i = 0; i < 3; i++) {
      stage.dispatchEvent(new WheelEvent('wheel', {
        bubbles: true,
        cancelable: true,
        ctrlKey: true,
        deltaY,
        deltaMode: 0,
        clientX,
        clientY,
      }));
    }
  }, stepDeltaY);
  await page.waitForFunction(() => {
    const badge = document.querySelector('#studioMarkupZoom');
    return badge && !badge.hidden && badge.textContent.trim() === '200% ↺';
  });
  await waitZoomSettle(page, 2);
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'],
  });
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, colorScheme: 'dark' });
  const page = await context.newPage();
  observe(page);
  const capturePosts = [];
  const savePosts = [];
  page.on('request', req => {
    const p = new URL(req.url()).pathname;
    if (req.method() === 'POST' && p.endsWith('/studio/capture')) capturePosts.push(p);
    if ((req.method() === 'PUT' || req.method() === 'POST') && /\/(clips-v2|calibration|save)/.test(p)) savePosts.push(p);
  });

  try {
    await page.goto(base + '/companion/studio?pack=' + encodeURIComponent(vrm1));
    await ready(page, vrm1);

    await page.evaluate(async ({ id, clip }) => {
      const { packs } = await (await fetch('/api/companion/packs')).json();
      const rev = packs.find(p => p.id === id).rev;
      const res = await fetch('/api/companion/packs/' + id + '/clips-v2/' + clip.key, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'If-Match': '"' + rev + '"' },
        body: JSON.stringify({ clip, entry: { key: clip.key, expose: true } }),
      });
      if (!res.ok) throw new Error(res.status + ' ' + await res.text());
    }, { id: vrm1, clip });

    phase = 'reload';
    await page.reload();
    phase = 'ready';
    await ready(page, vrm1);
    await page.locator('[data-deck-key="' + key + '"]').click({ timeout: 30000 });
    await page.waitForFunction(() => window.WsCompanion._rigStudio.getSelectedItem()?.v2Asset &&
      document.querySelector('#w2Lanes .w2-dia[data-at]'));
    await initChatIdle(page);

    // Put transform mode in translate before entering so E (eraser) and W isolation are measurable.
    await page.locator('[data-xform-mode="translate"]').click();
    assert.equal(await page.locator('[data-xform-mode="translate"]').getAttribute('aria-pressed'), 'true');

    // 0. Live #btnStudioBackdrop cycle, theme follow, and shared markup [data-markup=backdrop] sync.
    phase = 'backdrop-live';
    await verifyLiveBackdropCycle(page, { setTheme, enterMarkup, settle });

    // 1. Entry, 1024x1024 bg + snapshot + ink layers, real pixel draw/erase/undo/clear, backdrop pixels, Dark/Light 1280x800 shots.
    phase = 'draw-erase-shots';
    await enterMarkup(page);
    assert.ok(await snapshotDistinctColors(page) >= 10, 'frozen 4-View snapshot must contain rendered scene');
    assert.equal((await inkStats(page)).nonZeroAlpha, 0, 'ink canvas starts empty');
    assert.equal(await page.locator('#studioMarkupZoom').isVisible(), false, 'zoom badge hidden at 100%');
    assert.equal(await page.locator('#btnQuadCapture').isDisabled(), true, '#btnQuadCapture disabled while marking');
    assert.equal(await page.locator('#btnStudioMarkup').isDisabled(), true, '#btnStudioMarkup disabled while marking');
    assert.equal(await page.locator('[data-markup="pencil"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('[data-color="#ef4444"]').getAttribute('aria-pressed'), 'true');

    const inkBox = await page.locator('#studioMarkupInk').boundingBox();
    assert.ok(inkBox && inkBox.width > 100 && Math.abs(inkBox.width - inkBox.height) < 2, 'ink canvas square layout');
    await drawLine(page, inkBox.x + inkBox.width * 0.30, inkBox.y + inkBox.height * 0.35,
      inkBox.x + inkBox.width * 0.50, inkBox.y + inkBox.height * 0.35);

    const redLeft = await sampleCanvasRegion(page, '#studioMarkupInk', 330, 358, 12);
    const redMid = await sampleCanvasRegion(page, '#studioMarkupInk', 410, 358, 12);
    assert.ok(redLeft.red > 0 && redMid.red > 0, 'red pencil pixels drawn onto ink canvas');

    // Switch to Eraser via E shortcut and erase only the midpoint of the red stroke.
    const snapMidBefore = await sampleCanvasRegion(page, '#studioMarkupSnapshot', 410, 358, 6);
    await page.keyboard.press('e');
    assert.equal(await page.locator('[data-markup="eraser"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('[data-xform-mode="translate"]').getAttribute('aria-pressed'), 'true', 'E under markup must not toggle viewport transform mode');
    await drawLine(page, inkBox.x + inkBox.width * 0.39, inkBox.y + inkBox.height * 0.32,
      inkBox.x + inkBox.width * 0.41, inkBox.y + inkBox.height * 0.38, 6);

    const inkAfterEraseMid = await sampleCanvasRegion(page, '#studioMarkupInk', 410, 358, 8);
    const inkAfterEraseLeft = await sampleCanvasRegion(page, '#studioMarkupInk', 330, 358, 12);
    const snapMidAfter = await sampleCanvasRegion(page, '#studioMarkupSnapshot', 410, 358, 6);
    assert.equal(inkAfterEraseMid.nonZeroAlpha, 0, 'eraser clears ink pixels along stroke');
    assert.ok(inkAfterEraseLeft.red > 0, 'eraser preserves untouched ink');
    assert.deepEqual(snapMidAfter, snapMidBefore, 'eraser never modifies snapshot canvas');

    // Undo restores erased ink; Clear clears all; Undo restores again; switch back to pencil.
    await page.locator('[data-markup="undo"]').click();
    assert.ok((await sampleCanvasRegion(page, '#studioMarkupInk', 410, 358, 12)).red > 0, 'undo restores erased ink');
    await page.locator('[data-markup="clear"]').click();
    assert.equal((await inkStats(page)).nonZeroAlpha, 0, 'clear empties ink canvas');
    await page.locator('[data-markup="undo"]').click();
    assert.ok((await inkStats(page)).nonZeroAlpha > 0, 'undo restores cleared ink');
    await page.locator('[data-markup="pencil"]').click();
    assert.equal(await page.locator('[data-markup="pencil"]').getAttribute('aria-pressed'), 'true');

    // Verify 3-layer stack, gradient/solid background pixels, theme-follow, and full ink hash preservation.
    phase = 'backdrop-markup';
    await verifyMarkupLayersAndBackdrop(page, { setTheme, settle, inkStats });

    // Capture Dark & Light 1280x800 live markup screenshots.
    await setTheme(page, 'dark');
    await shot(page, 'markup-1280x800-dark');
    await setTheme(page, 'light');
    await shot(page, 'markup-1280x800-light');
    await setTheme(page, 'dark');

    // 2. Keyboard isolation under active markup overlay (explicit document bubble listener + state).
    phase = 'keyboard-isolation';
    const stageBeforeKeys = await snapshotStage(page);
    const savesBeforeKeys = savePosts.length;
    await page.evaluate(() => {
      window.__markupBubbleKeys = [];
      window.__markupBubbleListener = e => {
        if (/^(Control|Shift|Meta|Alt)$/.test(e.key)) return;
        window.__markupBubbleKeys.push({
          key: e.key,
          code: e.code,
          ctrlKey: e.ctrlKey,
          metaKey: e.metaKey,
          shiftKey: e.shiftKey,
        });
      };
      document.addEventListener('keydown', window.__markupBubbleListener, false);
    });
    try {
      for (const chord of ['e', 'w', 'k', 'i', 'r', 'Control+Shift+z', 'Meta+Shift+z', 'Control+y', 'Control+s', 'Meta+s']) {
        await page.keyboard.press(chord);
      }
      await settle(page);
      const leakedKeys = await page.evaluate(() => window.__markupBubbleKeys);
      assert.deepEqual(leakedKeys, [], 'no E/W/K/I/R/redo/save keydowns may reach document bubble listener');
    } finally {
      await page.evaluate(() => {
        if (window.__markupBubbleListener) {
          document.removeEventListener('keydown', window.__markupBubbleListener, false);
          delete window.__markupBubbleListener;
        }
        delete window.__markupBubbleKeys;
      });
    }
    assert.equal(await page.locator('[data-markup="eraser"]').getAttribute('aria-pressed'), 'true', 'E under isolation switched markup tool to eraser');
    await page.keyboard.press('p');
    assert.equal(await page.locator('[data-markup="pencil"]').getAttribute('aria-pressed'), 'true');
    assert.deepEqual(await snapshotStage(page), stageBeforeKeys, 'E/W/K/I/R/redo/save chords under markup leave editor state untouched');
    assert.equal(savePosts.length, savesBeforeKeys, 'Ctrl/Cmd+S under markup does not trigger save requests');

    // 3. Zoom=1 50% pan bounds, zoom buttons, ctrlKey wheel to 200% (split across successive <=0.3 steps), Space pan, mapped drawing, 0 reset.
    phase = 'zoom-pan-map';
    await verifyZoom1PanBounds(page, { drawLine, settle });
    await page.locator('[data-markup="zoom-in"]').click();
    assert.equal(await page.locator('#studioMarkupZoom').isVisible(), true);
    await waitZoomSettle(page, 1.25);
    await page.locator('[data-markup="zoom-out"]').click();
    assert.equal(await page.locator('#studioMarkupZoom').isVisible(), false);
    await waitZoomSettle(page, 1);

    await zoomTo200ByWheel(page);

    const stageBox = await page.locator('#studioMarkupStage').boundingBox();
    const sheetBeforePan = await page.locator('#studioMarkupSheet').boundingBox();
    const inkBeforePan = await inkStats(page);
    await page.keyboard.down('Space');
    await drawLine(page, stageBox.x + stageBox.width / 2, stageBox.y + stageBox.height / 2,
      stageBox.x + stageBox.width / 2 + 60, stageBox.y + stageBox.height / 2 + 50, 8);
    await page.keyboard.up('Space');
    await settle(page);
    const sheetAfterPan = await page.locator('#studioMarkupSheet').boundingBox();
    assert.ok(sheetAfterPan.x - sheetBeforePan.x > 20 && sheetAfterPan.y - sheetBeforePan.y > 20,
      'Space+drag pans sheet at 200%: before=' + JSON.stringify(sheetBeforePan) + ' after=' + JSON.stringify(sheetAfterPan));
    assert.deepEqual(await inkStats(page), inkBeforePan, 'Space+drag pan does not draw ink');

    // Draw green ink while zoomed & panned; verify pixel lands at the transformed pointer canvas coords.
    await page.locator('[data-color="#22c55e"]').click();
    assert.equal(await page.locator('[data-color="#22c55e"]').getAttribute('aria-pressed'), 'true');
    const zoomedInkBox = await page.locator('#studioMarkupInk').boundingBox();
    const ix0 = Math.max(stageBox.x + 24, zoomedInkBox.x + 24);
    const ix1 = Math.min(stageBox.x + stageBox.width - 24, zoomedInkBox.x + zoomedInkBox.width - 24);
    const iy0 = Math.max(stageBox.y + 24, zoomedInkBox.y + 24);
    const iy1 = Math.min(stageBox.y + stageBox.height - 24, zoomedInkBox.y + zoomedInkBox.height - 24);
    const px = (ix0 + ix1) / 2;
    const py = (iy0 + iy1) / 2;
    const mappedX = (px - zoomedInkBox.x) * 1024 / zoomedInkBox.width;
    const mappedY = (py - zoomedInkBox.y) * 1024 / zoomedInkBox.height;
    assert.ok(Math.hypot(mappedX - 512, mappedY - 512) > 20, 'pan shifted pointer off canvas center: ' + mappedX + ',' + mappedY);
    await drawLine(page, px - 6, py, px + 6, py, 5);
    const greenMapped = await sampleCanvasRegion(page, '#studioMarkupInk', mappedX, mappedY, 8);
    const greenCenter = await sampleCanvasRegion(page, '#studioMarkupInk', 512, 512, 8);
    assert.ok(greenMapped.green > 0, 'zoomed+panned stroke landed at mapped canvas coordinates');
    assert.equal(greenCenter.green, 0, 'zoomed+panned stroke did not draw at untransformed center');

    // Reset with 0 key, then also verify [data-markup="reset"] (#studioMarkupZoom) click.
    await page.keyboard.press('0');
    assert.equal(await page.locator('#studioMarkupZoom').isVisible(), false, '0 key hides zoom badge');
    await waitZoomSettle(page, 1);
    await page.locator('[data-markup="zoom-in"]').click();
    await waitZoomSettle(page, 1.25);
    await page.locator('[data-markup="reset"]').click();
    assert.equal(await page.locator('#studioMarkupZoom').isVisible(), false, 'reset button hides zoom badge');
    await waitZoomSettle(page, 1);

    // 4. Cancel and Escape upload nothing and discard ink.
    phase = 'cancel';
    const uploadsBeforeCancel = capturePosts.length;
    await page.locator('[data-markup="cancel"]').click();
    await page.locator('#studioMarkup').waitFor({ state: 'hidden' });
    assert.equal(capturePosts.length, uploadsBeforeCancel, 'Cancel uploads nothing');
    assert.equal(await page.locator('#btnQuadCapture').isEnabled(), true);
    assert.equal(await page.locator('#btnStudioMarkup').isEnabled(), true);

    await enterMarkup(page);
    assert.equal((await inkStats(page)).nonZeroAlpha, 0, 're-entering after Cancel starts with clean ink');
    await page.keyboard.press('Escape');
    await page.locator('#studioMarkup').waitFor({ state: 'hidden' });
    assert.equal(capturePosts.length, uploadsBeforeCancel, 'Escape uploads nothing');

    // 5. Collapsed chat expands on markup entry.
    phase = 'collapsed-chat';
    await page.locator('#studioChatCollapse').click();
    await page.waitForFunction(() => document.querySelector('#studioApp').classList.contains('rsa-chat-collapsed'));
    assert.equal(await page.locator('#studioChat').isVisible(), false);
    await enterMarkup(page);
    await page.waitForFunction(() => !document.querySelector('#studioApp').classList.contains('rsa-chat-collapsed'));
    assert.equal(await page.locator('#studioChat').isVisible(), true, 'entering markup expands collapsed chat');
    await page.locator('[data-markup="cancel"]').click();
    await page.locator('#studioMarkup').waitFor({ state: 'hidden' });

    // 6. Upload failure retains ink, zoom, and overlay, re-enables Attach, and surfaces error.
    phase = 'upload-failure';
    await enterMarkup(page);
    await zoomTo200ByWheel(page);
    const boxAt200 = await page.locator('#studioMarkupInk').boundingBox();
    const failPx = stageBox.x + stageBox.width / 2;
    const failPy = stageBox.y + stageBox.height / 2;
    const failCx = (failPx - boxAt200.x) * 1024 / boxAt200.width;
    const failCy = (failPy - boxAt200.y) * 1024 / boxAt200.height;
    await page.locator('[data-color="#3b82f6"]').click();
    await drawLine(page, failPx - 12, failPy, failPx + 12, failPy, 6);
    const inkBeforeFail = await inkStats(page);
    assert.ok((await sampleCanvasRegion(page, '#studioMarkupInk', failCx, failCy, 8)).blue > 0);

    allowUploadFailure = true;
    let markFailureRouteEntered;
    const failureRouteEntered = new Promise(resolve => { markFailureRouteEntered = resolve; });
    let releaseFailureRoute;
    const failureRouteGate = new Promise(resolve => { releaseFailureRoute = resolve; });
    await page.route('**/api/companion/studio/capture*', async route => {
      markFailureRouteEntered();
      await failureRouteGate;
      await route.fulfill({
        status: 500,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'simulated markup upload failure' }),
      });
    });
    const failedUpload = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/studio/capture') && r.status() === 500);
    await page.locator('[data-markup="attach"]').click();
    await failureRouteEntered;

    // Busy-attach guard: while the first POST is held at the route gate, controls
    // are disabled and Escape/Enter, pencil/zoom keys, forced clicks, ctrlKey wheel,
    // and pointer drawing cannot change ink/zoom/exit or dispatch a second request.
    const uploadsDuringBusy = capturePosts.length;
    assert.equal(await page.locator('[data-markup="attach"]').isDisabled(), true, 'attach disabled while upload in flight');
    assert.equal(await page.locator('[data-markup="cancel"]').isDisabled(), true, 'cancel disabled while upload in flight');
    for (const key of ['Escape', 'Enter', 'e', 'p', '0', '+', '-']) {
      await page.keyboard.press(key);
    }
    for (const action of ['attach', 'cancel', 'clear', 'eraser']) {
      await page.locator('[data-markup="' + action + '"]').click({ force: true });
    }
    await page.evaluate(deltaY => {
      const stage = document.querySelector('#studioMarkupStage');
      const r = stage.getBoundingClientRect();
      stage.dispatchEvent(new WheelEvent('wheel', {
        bubbles: true,
        cancelable: true,
        ctrlKey: true,
        deltaY,
        deltaMode: 0,
        clientX: r.left + r.width / 2,
        clientY: r.top + r.height / 2,
      }));
    }, -Math.log(2) / 0.01 / 3);
    await drawLine(page, failPx - 20, failPy + 24, failPx + 20, failPy + 24, 6);
    await settle(page);
    assert.equal(capturePosts.length, uploadsDuringBusy, 'busy attach blocks second upload request');
    assert.equal(await page.locator('#studioMarkup').isVisible(), true, 'busy attach blocks Escape/cancel exit');
    assert.equal(await page.locator('#studioMarkupZoom').textContent(), '200% ↺', 'busy attach blocks zoom keys and wheel');
    assert.equal(await page.locator('[data-markup="pencil"]').getAttribute('aria-pressed'), 'true', 'busy attach blocks tool switch');
    assert.deepEqual(await inkStats(page), inkBeforeFail, 'busy attach blocks pointer drawing and clear');

    releaseFailureRoute();
    await failedUpload;
    await page.waitForFunction(() => !document.querySelector('[data-markup="attach"]').disabled);
    await page.locator('#studioBanner').waitFor({ state: 'visible' });
    assert.ok((await page.locator('#studioBannerText').textContent()).length > 0, 'upload failure surfaces error banner');
    assert.equal(await page.locator('#studioMarkup').isVisible(), true, 'upload failure keeps markup overlay open');
    assert.equal(await page.locator('#studioMarkupZoom').textContent(), '200% ↺', 'upload failure keeps zoom');
    assert.deepEqual(await inkStats(page), inkBeforeFail, 'upload failure retains ink');
    await page.unroute('**/api/companion/studio/capture*');
    allowUploadFailure = false;
    assert.equal(sawExpectedUpload500, 1);
    if (await page.locator('#studioBannerDismiss').isVisible()) {
      await page.locator('#studioBannerDismiss').click();
    }

    // 7. Attach via Enter sends 1 actual 1024x1024 PNG upload with chosen backdrop + ink pixels, adds removable thumbnail, stage unchanged.
    phase = 'attach-upload';
    const stageBeforeAttach = await snapshotStage(page);
    const uploadsBeforeAttach = capturePosts.length;
    // Keep the parked child session's composer available while its process is stopped.
    await page.evaluate(() => {
      const status = document.querySelector('#studioAgentStatus');
      status.dataset.state = 'stopped';
    });
    await page.waitForFunction(() => document.querySelector('#studioAgentStatus').dataset.state === 'stopped');
    await page.locator('[data-markup="backdrop"]').click();
    await settle(page);
    assert.equal(await page.locator('#btnStudioBackdrop').getAttribute('data-background-id'), 'mid-gray');
    const uploadDone = page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/studio/capture') && r.request().method() === 'POST');
    await page.keyboard.press('Enter');
    const uploadResp = await uploadDone;
    assert.equal(uploadResp.status(), 200);
    const uploadJson = await uploadResp.json();
    assert.equal(uploadJson.captured, true);
    assert.equal(uploadJson.mode, 'single');
    assert.equal(uploadJson.view, 'quad');
    assert.equal(uploadJson.width, 1024);
    assert.equal(uploadJson.height, 1024);
    await page.locator('#studioMarkup').waitFor({ state: 'hidden' });
    assert.equal(capturePosts.length, uploadsBeforeAttach + 1, 'exactly one capture POST on attach');
    assert.equal(await page.locator('#studioMarkupZoom').isVisible(), false, 'zoom resets on attach exit');
    assert.deepEqual(await snapshotStage(page), stageBeforeAttach, 'attach leaves stage unchanged');
    assert.equal(await page.locator('#studioCapturePreview').count(), 0, 'stopped chat attaches without fallback preview');

    const pngResp = await page.request.get(new URL(uploadJson.attachment_url, page.url()).href);
    assert.equal(pngResp.status(), 200);
    const pngBytes = await pngResp.body();
    assert.equal(pngBytes.subarray(0, 8).toString('hex'), '89504e470d0a1a0a');
    assert.equal(pngBytes.readUInt32BE(16), 1024);
    assert.equal(pngBytes.readUInt32BE(20), 1024);

    // Decode the uploaded PNG in Chromium to confirm composite contains our blue ink at (failCx, failCy) and mid-gray backdrop.
    const uploadedBlue = await page.evaluate(async ({ b64, cx, cy }) => {
      const bin = Uint8Array.from(atob(b64), c => c.charCodeAt(0));
      const bmp = await createImageBitmap(new Blob([bin], { type: 'image/png' }));
      const cv = document.createElement('canvas');
      cv.width = bmp.width;
      cv.height = bmp.height;
      const ctx = cv.getContext('2d');
      ctx.drawImage(bmp, 0, 0);
      bmp.close();
      const x0 = Math.max(0, Math.floor(cx - 10)), y0 = Math.max(0, Math.floor(cy - 10));
      const x1 = Math.min(1023, Math.ceil(cx + 10)), y1 = Math.min(1023, Math.ceil(cy + 10));
      const d = ctx.getImageData(x0, y0, x1 - x0 + 1, y1 - y0 + 1).data;
      let blue = 0;
      for (let i = 0; i < d.length; i += 4) {
        if (d[i + 3] > 180 && d[i + 2] > 190 && d[i] < 110) blue++;
      }
      const corner = Array.from(ctx.getImageData(1012, 16, 1, 1).data);
      return { w: cv.width, h: cv.height, blue, corner };
    }, { b64: pngBytes.toString('base64'), cx: failCx, cy: failCy });
    assert.equal(uploadedBlue.w, 1024);
    assert.equal(uploadedBlue.h, 1024);
    assert.ok(uploadedBlue.blue > 0, 'uploaded PNG pixels contain drawn blue ink: ' + JSON.stringify(uploadedBlue));
    for (const [i, ch] of [71, 76, 88].entries()) {
      assert.ok(Math.abs(uploadedBlue.corner[i] - ch) <= 3,
        'uploaded PNG header corner matches mid-gray radial gradient: ' + JSON.stringify(uploadedBlue.corner));
    }
    for (let i = 0; i < 3; i++) await page.locator('#btnStudioBackdrop').click();
    assert.equal(await page.locator('#btnStudioBackdrop').getAttribute('data-background-id'), 'viewport');

    const chatFrame = page.frameLocator('#studioChat');
    await chatFrame.locator('#cimgs .ichip.iquad').waitFor({ state: 'visible' });
    assert.match(await chatFrame.locator('#ctext').inputValue(), /\[Image #\d+\]/);
    await chatFrame.locator('#cimgs .ichip .unimg').click();
    await page.waitForFunction(() => {
      const doc = document.querySelector('#studioChat').contentDocument;
      return doc.querySelectorAll('#cimgs .ichip').length === 0 && !/\[Image #\d+\]/.test(doc.querySelector('#ctext').value);
    });

    // 8. Controlled opaque + translucent MeshBasicMaterial swatch sRGB brightness parity with live WebGL.
    phase = 'srgb-parity';
    await verifyCaptureSrgbParity(page, { enterMarkup, settle, snapshotStage });

    // 9. Pack change guard exits markup without uploading.
    phase = 'pack-change-guard';
    const uploadsBeforePackSwitch = capturePosts.length;
    await enterMarkup(page);
    const boxPack = await page.locator('#studioMarkupInk').boundingBox();
    await drawLine(page, boxPack.x + boxPack.width * 0.4, boxPack.y + boxPack.height * 0.4,
      boxPack.x + boxPack.width * 0.6, boxPack.y + boxPack.height * 0.4);
    await page.locator('#packPill').click();
    await page.locator('#packMenu button[data-pack-id="' + vrm0 + '"]').click();
    await page.locator('#studioMarkup').waitFor({ state: 'hidden', timeout: 30000 });
    await ready(page, vrm0);
    assert.equal(capturePosts.length, uploadsBeforePackSwitch, 'pack change exits markup without uploading');

    assert.deepEqual(problems, [], 'zero console errors, page errors, or failed HTTP requests');
    console.log('PASS Rig Studio markup E2E: draw/erase/undo/clear, Dark/Light 1280x800, keyboard isolation, wheel 200% zoom, Space pan, mapped zoomed draw, 0 reset, cancel/Esc, collapsed chat expand, upload failure retention, PNG attach + removable thumbnail, pack-change guard');
  } catch (error) {
    console.error('DIAG', JSON.stringify({
      phase,
      state: await page.evaluate(() => window.WsRigStudio?.getState()).catch(() => null),
      problems,
      banner: await page.locator('#studioBannerText').textContent().catch(() => null),
    }));
    await shot(page, 'failure-markup').catch(() => {});
    throw error;
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
