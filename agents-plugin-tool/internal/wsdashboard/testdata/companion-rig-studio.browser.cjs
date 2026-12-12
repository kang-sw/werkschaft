// Run by TestCompanionRigStudioBrowser against the live Werkschaft dashboard + Studio.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
// View-popover controls live in #studioPopLayer: open 보기 ▾, pick, then dismiss.
const viewPick = async (page, selector) => {
  const anchor = page.locator('#btnViewMenu');
  if (await anchor.getAttribute('aria-expanded') !== 'true') await anchor.click();
  await page.locator(selector).click();
  await page.keyboard.press('Escape');
};

const [base, shots, vrm0ID, vrm1ID, vrmaPath] = process.argv.slice(2);

function countOpaquePngPixels(buf) {
  let pos = 8, width = 0, height = 0, colorType = 6;
  const idat = [];
  while (pos < buf.length) {
    const len = buf.readUInt32BE(pos);
    const type = buf.toString('ascii', pos + 4, pos + 8);
    const data = buf.subarray(pos + 8, pos + 8 + len);
    if (type === 'IHDR') {
      width = data.readUInt32BE(0);
      height = data.readUInt32BE(4);
      colorType = data[9];
    } else if (type === 'IDAT') idat.push(data);
    else if (type === 'IEND') break;
    pos += 12 + len;
  }
  const raw = zlib.inflateSync(Buffer.concat(idat));
  const bpp = colorType === 6 ? 4 : colorType === 2 ? 3 : 4;
  const stride = width * bpp;
  const prev = new Uint8Array(stride);
  const cur = new Uint8Array(stride);
  let lit = 0;
  for (let y = 0; y < height; y++) {
    const filter = raw[y * (stride + 1)];
    const rowOff = y * (stride + 1) + 1;
    for (let i = 0; i < stride; i++) {
      const x = raw[rowOff + i];
      const a = i >= bpp ? cur[i - bpp] : 0;
      const b = prev[i];
      const c = i >= bpp ? prev[i - bpp] : 0;
      let v = x;
      if (filter === 1) v = (x + a) & 255;
      else if (filter === 2) v = (x + b) & 255;
      else if (filter === 3) v = (x + ((a + b) >> 1)) & 255;
      else if (filter === 4) {
        const p = a + b - c;
        const pa = Math.abs(p - a), pb = Math.abs(p - b), pc = Math.abs(p - c);
        const pr = (pa <= pb && pa <= pc) ? a : (pb <= pc ? b : c);
        v = (x + pr) & 255;
      }
      cur[i] = v;
    }
    if (bpp === 4) {
      for (let i = 3; i < stride; i += 4) if (cur[i] > 20) lit++;
    } else {
      for (let i = 0; i < stride; i += 3) if (cur[i] + cur[i + 1] + cur[i + 2] > 24) lit++;
    }
    prev.set(cur);
  }
  return { width, height, lit };
}

async function saveShot(page, name) {
  if (!shots) return;
  fs.mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: path.join(shots, name + '.png') });
}

if (process.argv[3] !== '--camera-responder') (async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist']
  });
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark' });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No SW in fixture'); };
    });

    const dashErrors = [];
    const stale409Revs = [];
    const supersededRevs = new Set();
    const studioErrors = [];
    const studioRuntimeReqs = [];
    const studioMainVrmReqs = [];

    // =========================================================================
    // 1. Open Dashboard Page, enable VRM 1.0 pack, verify Settings Open Studio
    // =========================================================================
    const dashPage = await context.newPage();
    dashPage.on('pageerror', e => dashErrors.push('pageerror: ' + e.message));
    dashPage.on('console', msg => {
      const url = msg.location().url || '';
      // The isolated server has no remote bridge: /api/remote/sessions answers 503.
      // Sentinel seeding and Save bump the pack rev; a dashboard asset fetch pinned
      // to a superseded rev answers 409 and then reloads at the new rev. Such 409s are
      // only collected here; the end of the run proves each rev was really superseded.
      const staleRev = msg.text().includes('409') && /\/api\/companion\/packs\/[^/]+\/assets\/[^?]+\?rev=([0-9a-f]+)/.exec(url);
      if (staleRev) { stale409Revs.push(staleRev[1]); return; }
      if (msg.type() === 'error' && !msg.text().includes('404 (Not Found)') && !(url.endsWith('/api/remote/sessions') && msg.text().includes('503'))) dashErrors.push('console: ' + url + ' ' + msg.text());
    });

    await dashPage.goto(base + '/s/livesession');
    await dashPage.frameLocator('.sframe.on').locator('#grid').waitFor();

    // Persist VRM 1.0 pack as active companion pack, then verify Settings Open Studio button.
    await dashPage.evaluate(async packId => {
      for (const [key, value] of [['dashboard.companion_enabled', true], ['dashboard.companion_pack', packId]]) {
        const res = await fetch('/api/config/set', {
          method: 'POST', credentials: 'same-origin',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ scope: 'global', key, value })
        });
        if (!res.ok) throw new Error('set ' + key + ' failed: ' + res.status);
      }
      document.dispatchEvent(new CustomEvent('ws-companion-config', {
        detail: { enabled: true, director: 'rules', pack: packId, preset: '' }
      }));
    }, vrm1ID);

    await dashPage.waitForFunction(id => {
      const st = window.WsCompanion?.debugStage?.();
      return st && st.renderer === 'vrm' && st.pack === id && st.vrm?.loaded && st.vrm.framesRendered >= 3;
    }, vrm1ID, { timeout: 25000 });

    // Check Settings modal has enabled Open Studio button pointing at /companion/studio?pack=<vrm1ID>
    // The remote-chat toggle shares the gear's base class; target the settings gear.
    await dashPage.locator('.ws-companion-gear:not(.ws-companion-remote)').click({ force: true });
    await dashPage.locator('#workflow-settings[open]').waitFor();
    const settingsFrame = dashPage.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    await settingsFrame.locator('[data-settings-section="companion_avatars"]').click();
    const openStudioBtn = settingsFrame.locator('[data-companion-open-studio]');
    await openStudioBtn.waitFor();
    assert.equal(await openStudioBtn.isDisabled(), false, 'Open Studio button must be enabled for local VRM pack');
    await settingsFrame.locator('[data-settings-close]').click();
    await dashPage.locator('#workflow-settings').waitFor({ state: 'hidden' });

    // =========================================================================
    // 2. Verify non-authorable pack (?pack=default) shows in-page error state
    // =========================================================================
    const errPage = await context.newPage();
    const errResp = await errPage.goto(base + '/companion/studio?pack=default');
    assert.equal(errResp.status(), 200, 'non-authorable pack must render HTTP 200 in-page error state');
    await errPage.locator('#studioError').waitFor({ state: 'visible', timeout: 10000 });
    await errPage.close();

    // =========================================================================
    // 3. Open Control-Rig Studio for VRM 1.0 pack, verify isolated runtime
    // =========================================================================
    const studioPage = await context.newPage();
    await studioPage.setViewportSize({ width: 1440, height: 900 });
    studioPage.on('pageerror', e => studioErrors.push('pageerror: ' + e.message));
    studioPage.on('console', msg => {
      if (msg.type() === 'error') studioErrors.push('console: ' + msg.text());
    });
    studioPage.on('request', req => {
      const p = new URL(req.url()).pathname;
      if (/^\/s\/companion-rig-studio-[0-9a-f]+\.mjs$/.test(p)) studioRuntimeReqs.push(p);
      if (/^\/s\/companion-vrm-[0-9a-f]+\.mjs$/.test(p)) studioMainVrmReqs.push(p);
    });

    await studioPage.goto(base + '/companion/studio?pack=' + encodeURIComponent(vrm1ID));
    assert.equal(await studioPage.locator('.desktop-fallback').isVisible(), false);
    assert.equal(await studioPage.locator('#desktop-caps').isVisible(), false);
    await studioPage.evaluate(() => document.documentElement.setAttribute('data-desktop-titlebar', 'win32'));
    assert.equal(await studioPage.locator('.desktop-fallback').isVisible(), true);
    assert.equal(await studioPage.locator('#desktop-caps').isVisible(), false);
    assert.equal(await studioPage.locator('.desktop-fallback').evaluate(el => el.getBoundingClientRect().height), 36);
    await studioPage.evaluate(() => document.documentElement.removeAttribute('data-desktop-titlebar'));
    await studioPage.waitForFunction(() => window.WsRigStudio?.getStageDebug()?.ready, null, { timeout: 45000 });
    assert.equal(studioRuntimeReqs.length, 1);
    assert.equal(studioMainVrmReqs.length, 0);
    assert.equal(await studioPage.evaluate(() => window.WsRigStudio.getStageDebug().isVrm0), false);
    const studioPx = countOpaquePngPixels(await studioPage.locator('#studioCanvas').screenshot({ omitBackground: true }));
    assert.ok(studioPx.lit > 2500, JSON.stringify(studioPx));
    await studioPage.locator('#btnPipToggle').click();
    assert.equal(await studioPage.locator('#pipView').isVisible(), false);
    await studioPage.locator('#btnPipToggle').click();
    assert.equal(await studioPage.locator('#pipView').isVisible(), true);

    await dashPage.evaluate(() => {
      const C = window.WsCompanion, create = C.makeVrmRig;
      C.makeVrmRig = (pack, options) => {
        const rig = create(pack, options);
        if (pack.manifest?.clips_v2?.actions?.some(entry => entry.key === 'wave_qa' && entry.expose)) window.__savedRig = rig;
        return rig;
      };
    });
    // Current authoring surface: create v2, apply source, expose metadata, save.
    await studioPage.locator('#btnNewV2Clip').click();
    await studioPage.locator('#railScroll input.rs-inp').fill('wave_qa');
    await studioPage.locator('#railScroll input.rs-inp').press('Enter');
    await studioPage.waitForFunction(() => window.WsRigStudio.getState().selectedKey === 'wave_qa');
    await studioPage.locator('#btnDrawerMore').click();
    await studioPage.locator('#v2SourceBtn').click();
    await studioPage.locator('#v2SourceArea').fill(JSON.stringify({
      schema: 'ws-companion-clip/v2', key: 'wave_qa', dur: 2,
      steps: [['at', 0], ['expr', 'happy', 0.7], ['at', 1], ['expr', 'happy', 0.2]]
    }));
    await studioPage.locator('#v2SourceApply').click();
    await studioPage.locator('#btnDrawerMore').click();
    await studioPage.locator('#v2MetaBtn').click();
    await studioPage.locator('#v2DescInp').fill('Cheerful wave QA');
    await studioPage.locator('#v2DescInp').dispatchEvent('change');
    await studioPage.locator('#v2ExposeChk').check();
    await studioPage.keyboard.press('Escape');
    await studioPage.evaluate(() => window.WsRigStudio.saveAllDirty());
    assert.equal(await studioPage.evaluate(() => window.WsRigStudio.getState().dirtyCount), 0);
    const saved = await studioPage.evaluate(async () => {
      const s = window.WsRigStudio.getState();
      return (await (await fetch('/api/companion/packs/' + s.packId + '/pack.json?rev=' + s.rev)).json()).clips_v2.actions.find(e => e.key === 'wave_qa');
    });
    assert.equal(saved.expose, true);
    assert.equal(saved.description, 'Cheerful wave QA');
    // Feed the saved action through the same MixerState contract as a v3 update.
    await dashPage.bringToFront();
    await dashPage.waitForFunction(() => window.__savedRig?.debugState?.().loaded, null, { timeout: 45000 });
    await dashPage.evaluate(() => {
      window.WsCompanion.stateMachine.detach();
      window.__savedRig.setMixerState({ base: { clip: 'wave_qa' } });
    });
    await dashPage.waitForFunction(() => window.WsCompanion.debugStage()?.vrm?.activeClip?.key === 'wave_qa', null, { timeout: 15000 }).catch(async error => { console.log('DASH_QA', await dashPage.evaluate(() => window.WsCompanion.debugStage())); throw error; });
    await studioPage.bringToFront();
    for (const theme of ['dark', 'light']) {
      await studioPage.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
      await studioPage.evaluate(() => {
        const frame = document.querySelector('iframe');
        window.dispatchEvent(new MessageEvent('message', { origin: location.origin, source: frame.contentWindow,
          data: { wsImageViewer: 'open', requestId: 1, image: { src: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=' } } }));
      });
      await studioPage.locator('.wbv:not([hidden])').waitFor();
      assert.deepEqual(await studioPage.locator('.wbv').boundingBox(), { x: 0, y: 0, width: 1440, height: 900 });
      await studioPage.keyboard.press('Escape');
      await studioPage.locator('.wbv[hidden]').waitFor({ state: 'attached' });
      const pipStyles = await studioPage.evaluate(() => {
        const styles = id => getComputedStyle(document.getElementById(id));
        const card = styles('pipCard');
        const body = styles('pipBody');
        const view = styles('pipView');
        const header = styles('pipHead');
        const bodyRect = document.getElementById('pipBody').getBoundingClientRect();
        const viewRect = document.getElementById('pipView').getBoundingClientRect();
        return {
          cardBackground: card.backgroundColor,
          bodyBackground: body.backgroundColor,
          viewBackground: view.backgroundColor,
          headerBackground: header.backgroundColor,
          bodyBorderLeft: body.borderLeftColor,
          bodyBorderRight: body.borderRightColor,
          bodyBorderBottom: body.borderBottomColor,
          viewWidth: view.width,
          viewHeight: view.height,
          viewAspectRatio: view.aspectRatio,
          viewRadius: view.borderRadius,
          viewRect: {
            left: viewRect.left,
            top: viewRect.top,
            width: viewRect.width,
            height: viewRect.height,
          },
          bodyRect: {
            left: bodyRect.left,
            top: bodyRect.top,
            clientLeft: document.getElementById('pipBody').clientLeft,
            clientWidth: document.getElementById('pipBody').clientWidth,
            clientHeight: document.getElementById('pipBody').clientHeight,
          },
          bodyBoxSizing: body.boxSizing,
          cardOverflow: card.overflow,
        };
      });
      const chrome = theme === 'dark' ? 'rgba(22, 24, 28, 0.92)' : 'rgba(244, 244, 240, 0.9)';
      assert.equal(pipStyles.cardBackground, 'rgba(0, 0, 0, 0)');
      assert.equal(pipStyles.bodyBackground, 'rgba(0, 0, 0, 0)');
      assert.equal(pipStyles.viewBackground, 'rgba(0, 0, 0, 0)');
      assert.equal(pipStyles.headerBackground, chrome);
      assert.equal(pipStyles.bodyBorderLeft, chrome);
      assert.equal(pipStyles.bodyBorderRight, chrome);
      assert.equal(pipStyles.bodyBorderBottom, chrome);
      // 174px borderless card minus the 6px chrome rails (the 1px card hairline was retired).
      assert.equal(pipStyles.viewWidth, '162px');
      const [aspectW, aspectH] = pipStyles.viewAspectRatio.split('/').map(Number);
      assert.ok(Math.abs(parseFloat(pipStyles.viewHeight) - 162 * aspectH / aspectW) < 1, 'PiP keeps the selected slot aspect ratio');
      assert.equal(pipStyles.viewRadius, '0px');
      assert.equal(pipStyles.viewRect.left, pipStyles.bodyRect.left + pipStyles.bodyRect.clientLeft);
      assert.equal(pipStyles.viewRect.top, pipStyles.bodyRect.top);
      assert.equal(pipStyles.viewRect.width, pipStyles.bodyRect.clientWidth);
      assert.ok(Math.abs(pipStyles.viewRect.height - pipStyles.bodyRect.clientHeight) < 1, 'fractional aspect-ratio height fills the PiP body');
      assert.equal(pipStyles.bodyBoxSizing, 'border-box');
      assert.equal(pipStyles.cardOverflow, 'hidden');
      for (const slot of ['220', '240', '360']) {
        await viewPick(studioPage, '#segSlot button[data-slot="' + slot + '"]');
        await studioPage.waitForFunction(px => {
          const p = window.WsRigStudio.getStageDebug()?.pip;
          return p && p.slotPx === Number(px) && !p.rectDirty && p.rect?.w > 0;
        }, slot);
        const pip = await studioPage.evaluate(() => window.WsRigStudio.getStageDebug().pip);
        assert.ok(Math.abs(pip.camera.aspect - Number(slot) / 280) < 0.01);
        await saveShot(studioPage, 'vrm1-' + theme + '-' + slot);
      }
    }
    await studioPage.goto(base + '/companion/studio?pack=' + vrm0ID);
    await studioPage.waitForFunction(() => {
      const s = window.WsRigStudio?.getStageDebug();
      return s?.ready && s.isVrm0 && s.renderCount >= 3;
    }, null, { timeout: 45000 });
    const vrm0Px = countOpaquePngPixels(await studioPage.locator('#studioCanvas').screenshot({ omitBackground: true }));
    assert.ok(vrm0Px.lit > 2500);
    assert.deepEqual(studioErrors, []);
    console.log(JSON.stringify({ ok: true, vrm1Pixels: studioPx.lit, vrm0Pixels: vrm0Px.lit }));
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });

if (process.argv[3] === '--camera-responder') {
// Secondary capture registration against the real standalone Studio page and
// dashboard bundle, with only the preload's collection half mocked.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];

function host(mode) {
  if (window !== window.top) return;
  window.__captureCalls = 0;
  window.__collect = null;
  if (mode === 'browser') return;
  window.werkschaftSecondary = true;
  if (mode === 'older') { window.wsWindowCamera = {}; return; }
  window.wsWindowCamera = {
    onCollect(fn) {
      window.__captureCalls++;
      window.__collect = fn;
      return () => { if (window.__collect === fn) window.__collect = null; };
    }
  };
  if (mode === 'main') window.wsWindowCamera.list = () => Promise.resolve([]);
}

function stagedDOM() {
  const box = document.createElement('section');
  box.id = 'staged';
  box.style.cssText = 'position:fixed;left:8px;top:100px;width:250px;height:400px;z-index:99999;background:white;color:black;font:14px/20px sans-serif';
  box.innerHTML = '<div id="public-label">Before freeze</div>' +
    '<div hidden>forbidden-hidden</div><div id="transparent-fixture">forbidden-transparent</div>' +
    '<div data-ws-dom-exclude="1">forbidden-private</div><div data-daemon-confirm>forbidden-confirm</div>' +
    '<div data-camera-chrome="">forbidden-chrome</div>' +
    '<div contenteditable>forbidden-edit</div><div role="textbox">forbidden-role</div>' +
    '<input value="forbidden-value"><input type="password" value="forbidden-password">' +
    '<textarea>forbidden-textarea</textarea><select><option>forbidden-option</option></select>' +
    '<div id="access-token">forbidden-sensitive</div><div>Bearer abcdefghijklmnop</div>' +
    '<a href="/?token=forbidden-url">Safe link</a>';
  document.body.prepend(box);
  // Studio disallows inline style attributes under its nonce CSP. Set the
  // opacity through CSSOM so this fixture is actually invisible there too.
  box.querySelector('#transparent-fixture').style.opacity = '0';
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const [name, route, mode, missing] of [
      ['studio', '/companion/studio?pack=missing-camera-fixture', 'secondary', false],
      ['dashboard', '/s/livesession', 'secondary', false],
      ['browser', '/companion/studio?pack=missing-camera-fixture', 'browser', false],
      ['older', '/companion/studio?pack=missing-camera-fixture', 'older', false],
      ['main', '/companion/studio?pack=missing-camera-fixture', 'main', false],
      ['missing', '/companion/studio?pack=missing-camera-fixture', 'secondary', true],
    ]) {
      const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } });
      const page = await ctx.newPage();
      const requests = [], errors = [];
      page.on('request', r => { if (r.frame() === page.mainFrame() && /preview-region-capture-[a-f0-9]+\.mjs/.test(r.url())) requests.push(r.url()); });
      page.on('pageerror', e => errors.push(e.message));
      await page.addInitScript(host, mode);
      if (missing) {
        await page.route('**/companion/studio?*', async r => {
          const response = await r.fetch();
          // Simulate a source-only build without changing baseline files.
          const body = (await response.text()).replace(/ data-preview-region-module="[^"]*"/, '');
          await r.fulfill({ response, body });
        });
      }
      // Dashboard pages retain live streams; registration is the readiness barrier.
      const response = await page.goto(base + route, { waitUntil: 'load' });
      assert.equal(response.status(), 200, name);
      if (name === 'studio' || name === 'dashboard') {
        await page.waitForFunction(() => typeof window.__collect === 'function');
        assert.equal(requests.length, 1, name + ': one shared module');
        await page.evaluate(stagedDOM);
        const snapshot = await page.evaluate(() => window.__collect('secondary-test'));
        assert(snapshot && snapshot.nodes.length > 0 && snapshot.nodes.length <= 1500, name + ': bounded snapshot');
        assert.deepEqual(snapshot.viewport, { width: 1280, height: 800 });
        const json = JSON.stringify(snapshot);
        assert(json.includes('Before freeze'), name + ': staged transient DOM');
        for (const word of ['forbidden-', 'abcdefghijklmnop', 'access-token']) {
          assert(!json.includes(word), name + ': exclusion ' + word + ': ' + JSON.stringify(snapshot.nodes.filter(n => JSON.stringify(n).includes(word))));
        }
        await page.locator('#public-label').evaluate(el => { el.textContent = 'After freeze'; });
        assert(!JSON.stringify(snapshot).includes('After freeze'), name + ': retained generation stays frozen');
        const later = await page.evaluate(() => window.__collect('secondary-next'));
        assert(JSON.stringify(later).includes('After freeze'), name + ': next callback collects fresh DOM');
        assert.deepEqual(await page.evaluate(() => Object.keys(window.wsWindowCamera)), ['onCollect'], name + ': secondary authority');
        assert.equal(await page.locator('#camera:visible,.wcam-layer').count(), 0, name + ': no main camera UI');
        assert.equal(await page.evaluate(() => window.__captureCalls), 1, name + ': one registration');
        // The shared helper also fails closed when collection rejects and
        // returns the bridge unsubscribe, without adding methods to it.
        const failure = await page.evaluate(async () => {
          const mod = await import(document.documentElement.getAttribute('data-preview-region-module'));
          let callback, bounds, removed = false;
          const off = mod.registerCaptureResponder(document, {
            onCollect(fn) { callback = fn; return () => { removed = true; }; }
          }, async (_doc, guards) => {
            bounds = { nodes: guards.maxNodes, remaining: guards.deadline - performance.now() };
            throw new Error('fixture failure');
          });
          const value = await callback('failure');
          off();
          return { value, removed, bounds };
        });
        assert.equal(failure.value, null, name + ': collection failure');
        assert.equal(failure.removed, true, name + ': disposal');
        assert.equal(failure.bounds.nodes, 1500, name + ': node limit');
        assert(failure.bounds.remaining > 0 && failure.bounds.remaining <= 750, name + ': deadline');
      } else if (missing) {
        assert.equal(requests.length, 0, 'missing module: no import');
        assert.equal(await page.evaluate(() => window.__collect('no-module')), null);
      } else {
        assert.equal(requests.length, 0, name + ': no camera module startup');
        assert.equal(await page.evaluate(() => window.__captureCalls), 0, name + ': no registration');
      }
      assert.deepEqual(errors, [], name + ': page errors');
      console.log('PASS secondary responder ' + name);
      await ctx.close();
    }
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });

}
