// Run by TestCompanionRigStudioBrowser against the live Werkschaft dashboard + Studio.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const zlib = require('node:zlib');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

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

(async () => {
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
    await dashPage.locator('.ws-companion-gear').click({ force: true });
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
    await errPage.waitForFunction(() => window.WsRigStudio?.getState()?.errorVisible === true, null, { timeout: 10000 });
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
    await studioPage.evaluate(() => {
      document.documentElement.setAttribute('data-desktop-titlebar', 'linux');
      window.titlebarCmds = [];
      window.__wsDesktopTitlebar = {
        minimize: () => window.titlebarCmds.push('minimize'),
        toggleMaximize: () => window.titlebarCmds.push('toggleMaximize'),
        close: () => window.titlebarCmds.push('close'),
      };
      window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset: 138, height: 36, maximized: true}}));
    });
    assert.equal(await studioPage.locator('#desktop-caps').isVisible(), true);
    assert.equal(await studioPage.locator('#desktop-caps .desktop-cap.max').getAttribute('aria-label'), 'Restore');
    assert.equal(await studioPage.locator('#desktop-caps .desktop-cap.max .restore').isVisible(), true);
    assert.equal(await studioPage.locator('#desktop-caps .desktop-cap.max .maximize').isVisible(), false);
    await studioPage.evaluate(() => window.dispatchEvent(new CustomEvent('ws-titlebar-change', {detail: {inset: 138, height: 36, maximized: false}})));
    assert.equal(await studioPage.locator('#desktop-caps .desktop-cap.max').getAttribute('aria-label'), 'Maximize');
    assert.equal(await studioPage.locator('#desktop-caps .desktop-cap.max .maximize').isVisible(), true);
    assert.equal(await studioPage.locator('#desktop-caps .desktop-cap.max .restore').isVisible(), false);
    await studioPage.locator('#desktop-caps .desktop-cap.min').click();
    await studioPage.locator('#desktop-caps .desktop-cap.max').click();
    await studioPage.locator('#desktop-caps .desktop-cap.close').click();
    assert.deepEqual(await studioPage.evaluate(() => window.titlebarCmds), ['minimize', 'toggleMaximize', 'close']);
    await studioPage.evaluate(() => {
      document.documentElement.removeAttribute('data-desktop-titlebar');
      document.documentElement.removeAttribute('data-desktop-maximized');
      document.documentElement.style.removeProperty('--desktop-caption-inset');
      delete window.__wsDesktopTitlebar;
      delete window.titlebarCmds;
    });

    try {
      await studioPage.waitForFunction(() => {
        const s = window.WsRigStudio?.getState();
        return s && s.stage && s.stage.ready && s.stage.renderCount >= 3;
      }, null, { timeout: 30000 });
    } catch (e) {
      const diag = await studioPage.evaluate(() => ({
        state: window.WsRigStudio?.getState?.() || null,
        banner: document.getElementById('studioBannerMsg')?.textContent || '',
        loading: document.getElementById('vpLoading')?.textContent || '',
        errTitle: document.getElementById('studioErrorTitle')?.textContent || '',
        errBody: document.getElementById('studioErrorBody')?.textContent || ''
      })).catch(err => ({ evalErr: err.message }));
      console.error('STUDIO_DIAG:', JSON.stringify({ diag, studioErrors, dashErrors, studioRuntimeReqs, studioMainVrmReqs }, null, 2));
      throw e;
    }

    assert.equal(studioRuntimeReqs.length, 1, 'studio must fetch companion-rig-studio runtime once');
    assert.equal(studioMainVrmReqs.length, 0, 'studio must NOT load main dashboard companion-vrm runtime');
    const stVrm1 = await studioPage.evaluate(() => window.WsRigStudio.getState());
    assert.equal(stVrm1.stage.isVrm0, false, 'VRM 1.0 fixture must report isVrm0=false');
    assert.equal(stVrm1.errorVisible, false);

    // Built-in sentinel on initial boot: IK gizmo must be hidden/detached & 1-click override button visible.
    assert.equal(stVrm1.stage.clipEditable, false, 'initial builtin sentinel must set clipEditable=false');
    assert.equal(stVrm1.stage.attachedGizmo, null, 'builtin sentinel must detach TransformControls in IK mode');
    assert.equal(await studioPage.locator('#btnVpCreateOverride').isVisible(), true, '1-click override button must be visible on builtin');

    // Prop mode must still keep prop gizmo attached even on builtin sentinel.
    await studioPage.locator('#segProp button[data-prop="smartphone"]').click();
    await studioPage.locator('#segModes button[data-mode="prop"]').click();
    await studioPage.waitForFunction(() => window.WsRigStudio?.getState()?.stage?.attachedGizmo === 'prop');
    await studioPage.locator('#segModes button[data-mode="ik"]').click();
    await studioPage.locator('#segProp button[data-prop="none"]').click();
    await studioPage.waitForFunction(() => window.WsRigStudio?.getState()?.stage?.attachedGizmo === null);

    // Verify bottom-left PiP card sits cleanly above the prop bar without overlapping, toggles collapse/expand, and updates on slot width.
    const vpBox = await studioPage.locator('#vp').boundingBox();
    const pipCardBox = await studioPage.locator('#pipCard').boundingBox();
    const propBarBox = await studioPage.locator('#segProp').boundingBox();
    assert.ok(pipCardBox && propBarBox && vpBox, 'viewport, pipCard, and segProp bounding boxes must exist');
    assert.ok(pipCardBox.x >= vpBox.x && pipCardBox.x < vpBox.x + 40, `pipCard must sit at bottom-left: ${JSON.stringify(pipCardBox)}`);
    assert.ok(pipCardBox.y + pipCardBox.height <= propBarBox.y + 1, `pipCard must sit cleanly above segProp without overlap: pip=${JSON.stringify(pipCardBox)} prop=${JSON.stringify(propBarBox)}`);
    assert.ok(stVrm1.stage.pip && stVrm1.stage.pip.enabled && stVrm1.stage.pip.passCount >= 1, `PiP pass must render: ${JSON.stringify(stVrm1.stage.pip)}`);

    await studioPage.locator('#btnPipToggle').click();
    await studioPage.waitForFunction(() => window.WsRigStudio?.getState()?.pipCollapsed === true);
    assert.equal(await studioPage.locator('#pipView').isVisible(), false, 'pipView must hide when collapsed');
    await studioPage.locator('#btnPipToggle').click();
    await studioPage.waitForFunction(() => {
      const s = window.WsRigStudio?.getState();
      return s && s.pipCollapsed === false && s.stage?.pip?.enabled === true;
    });
    assert.equal(await studioPage.locator('#pipView').isVisible(), true, 'pipView must show when expanded');

    // Check rendered WebGL pixels on Studio canvas (must not be blank).
    const studioCanvasPng = await studioPage.locator('#studioCanvas').screenshot({ omitBackground: true });
    const studioPx = countOpaquePngPixels(studioCanvasPng);
    assert.ok(studioPx.lit > 2500, `Studio VRM 1.0 canvas appears blank: ${JSON.stringify(studioPx)}`);

    // =========================================================================
    // 4. Author a custom clip with IK + Target Attach + prop, Save -> live dashboard playback
    // =========================================================================
    await studioPage.locator('#btnNewClip').click();
    await studioPage.waitForFunction(() => window.WsRigStudio?.getState()?.selectedKey === 'custom_action_1');

    // Rename draft clip to wave_qa and expose it on Agent tab, verify live <<<ACTIONS>>> preview.
    await studioPage.locator('.rs-tab[data-tab="agent"]').click();
    await studioPage.locator('#agentKeyInp').fill('wave_qa');
    await studioPage.locator('#agentKeyInp').press('Enter');
    await studioPage.locator('#agentKeyInp').dispatchEvent('change');
    await studioPage.waitForFunction(() => window.WsRigStudio?.getState()?.selectedKey === 'wave_qa');
    await studioPage.locator('#agentExposeChk').click({ force: true });
    await studioPage.locator('#agentDescTa').fill('Cheerful wave to the user while holding phone');
    const actionsPreviewText = await studioPage.locator('#agentPreviewCode').textContent();
    assert.match(actionsPreviewText, /- wave_qa: Cheerful wave to the user while holding phone/, 'Agent preview must render wave_qa');

    // Capture Agent Expose tab QA shot before switching back to Rig tab.
    await studioPage.waitForTimeout(250);
    await saveShot(studioPage, 'vrm1-studio-agent-tab');

    // Switch back to Rig tab, enable smartphone prop, set Target Attach (Right Hand -> phone grip, Gaze -> camera).
    await studioPage.locator('.rs-tab[data-tab="rig"]').click();
    await studioPage.locator('#segProp button[data-prop="smartphone"]').click();
    await studioPage.locator('[data-attach-select="hand_r"]').selectOption('prop:smartphone#grip');
    await studioPage.locator('[data-attach-select="gaze"]').selectOption('camera');

    // Scrub playhead to 78% (~1.09s) and add a snapshot keyframe on the timeline (2 -> 3 keyframes).
    const trackBox = await studioPage.locator('#track').boundingBox();
    await studioPage.mouse.click(trackBox.x + trackBox.width * 0.78, trackBox.y + trackBox.height * 0.5);
    await studioPage.locator('#btnSnap').click();
    const kfCount = await studioPage.locator('#lane .rs-kfc').count();
    assert.equal(kfCount, 3, 'expected 3 keyframes after + Snapshot');

    // Select keyframe 0 (which carries hand_r -> prop:smartphone#grip and gaze -> camera)
    // so Target Attach tethers render visibly in the overlay SVG and QA screenshots.
    await studioPage.locator('#lane .rs-kfc').first().click();
    await studioPage.waitForFunction(() => (window.WsRigStudio?.getState()?.stage?.tetherCount || 0) >= 1);

    // Capture full 220/280/360px x Dark/Light matrix for VRM 1.0, verifying PiP slot aspect & rect updates.
    const pipWidths = {};
    for (const th of ['dark', 'light']) {
      await studioPage.locator(`#segTheme button[data-theme="${th}"]`).click();
      for (const sl of ['280', '220', '360']) {
        await studioPage.locator(`#segSlot button[data-slot="${sl}"]`).click();
        await studioPage.waitForFunction(expectedPx => {
          const s = window.WsRigStudio?.getState()?.stage?.pip;
          return s && s.slotPx === Number(expectedPx) && !s.rectDirty && s.rect && s.rect.w > 0;
        }, sl);
        const pipInfo = await studioPage.evaluate(() => window.WsRigStudio.getState().stage.pip);
        pipWidths[sl] = pipInfo.rect.w;
        assert.ok(Math.abs(pipInfo.camera.aspect - Number(sl) / 240) < 0.01, `PiP camera aspect mismatch for ${sl}px: ${pipInfo.camera.aspect}`);
        await studioPage.waitForTimeout(300);
        await saveShot(studioPage, `vrm1-studio-${th}-${sl}`);
      }
    }
    assert.ok(pipWidths['220'] < pipWidths['280'] && pipWidths['280'] < pipWidths['360'], `PiP rect width must scale with slotPx: ${JSON.stringify(pipWidths)}`);
    await studioPage.locator('#segSlot button[data-slot="280"]').click();

    // Restore Dark theme and Save to Pack -> verify dirtyCount drops to 0.
    await studioPage.locator('#segTheme button[data-theme="dark"]').click();
    const revBefore = await studioPage.evaluate(() => window.WsRigStudio.getState().rev);
    supersededRevs.add(revBefore);
    await studioPage.locator('#btnSave').click();
    await studioPage.waitForFunction(prev => {
      const s = window.WsRigStudio?.getState();
      return s && s.dirtyCount === 0 && s.rev !== prev;
    }, revBefore, { timeout: 15000 });

    // Verify open Dashboard page picked up the new pack revision via BroadcastChannel WITHOUT reload
    // and plays `wave_qa` when commanded!
    await dashPage.waitForTimeout(500);
    await dashPage.evaluate(() => {
      document.dispatchEvent(new CustomEvent('ws-companion-command', {
        detail: { sessionId: 'livesession', gesture: 'wave_qa', ttl_ms: 4000 }
      }));
    });
    await dashPage.waitForFunction(() => {
      const st = window.WsCompanion?.debugStage?.();
      return st && st.vrm && st.vrm.activeClip && st.vrm.activeClip.key === 'wave_qa';
    }, null, { timeout: 10000 });
    await dashPage.waitForTimeout(250);
    await saveShot(dashPage, 'vrm1-dashboard-live-clip');

    // =========================================================================
    // 5. 1-click viewport override + Sentinel override (idle)
    // =========================================================================
    await studioPage.locator('.rs-clip-row[data-clip-key="laptop_work"]').click();
    await studioPage.waitForFunction(() => window.WsRigStudio?.getState()?.selectedKey === 'laptop_work');
    const revBeforeSeed = await studioPage.evaluate(() => window.WsRigStudio.getState().rev);
    supersededRevs.add(revBeforeSeed);
    await studioPage.locator('#btnVpCreateOverride').click();
    // laptop_work has a std clip: the override is seeded by the daemon as a saved
    // v2 clip bound under clips_v2.sentinels (the v2 workspace, not the legacy v1 IK gizmo).
    await studioPage.waitForFunction(prev => {
      const s = window.WsRigStudio?.getState();
      return s && s.rev && s.rev !== prev && s.selectedKey === 'laptop_work' && s.dirtyCount === 0 && s.stage?.attachedGizmo !== 'ik';
    }, revBeforeSeed, { timeout: 15000 });
    assert.equal(await studioPage.evaluate(() => document.getElementById('studioBannerMsg')?.textContent || ''), '', 'v2 seed must not raise a banner');
    await studioPage.waitForFunction(() => !document.getElementById('btnVpCreateOverride') || document.getElementById('btnVpCreateOverride').hidden);
    const seeded = await studioPage.evaluate(async () => {
      const s = window.WsRigStudio.getState();
      const r = await fetch('/api/companion/packs/' + encodeURIComponent(s.packId) + '/pack.json?rev=' + encodeURIComponent(s.rev), { credentials: 'same-origin' });
      return (await r.json()).clips_v2?.sentinels?.laptop_work || null;
    });
    assert.ok(seeded, 'seeding laptop_work must bind clips_v2.sentinels.laptop_work');
    assert.equal(await studioPage.locator('#btnVpCreateOverride').isVisible(), false, '1-click override button must hide after override creation');

    // Procedural sentinel (no std mapping): 1-click override seeds a v1 clip with the IK gizmo.
    await studioPage.locator('.rs-clip-row[data-clip-key="phone_hold"]').click();
    await studioPage.waitForFunction(() => window.WsRigStudio?.getState()?.selectedKey === 'phone_hold');
    await studioPage.locator('#btnVpCreateOverride').click();
    await studioPage.waitForFunction(() => {
      const s = window.WsRigStudio?.getState();
      return s && s.selectedKey === 'phone_hold' && s.stage?.clipEditable === true && s.stage?.attachedGizmo === 'ik';
    });
    assert.equal(await studioPage.locator('#btnVpCreateOverride').isVisible(), false, 'v1 override button must hide after override creation');

    // Save the v1 phone_hold override first so the idle seed starts from a clean workspace.
    const revBeforePhoneSave = await studioPage.evaluate(() => window.WsRigStudio.getState().rev);
    supersededRevs.add(revBeforePhoneSave);
    await studioPage.locator('#btnSave').click();
    await studioPage.waitForFunction(prev => {
      const s = window.WsRigStudio?.getState();
      return s && s.dirtyCount === 0 && s.rev !== prev;
    }, revBeforePhoneSave, { timeout: 15000 });

    // idle also has a std clip: the override is a daemon-seeded saved v2 clip (rev moves, nothing dirty).
    await studioPage.locator('.rs-clip-row[data-clip-key="idle"]').click();
    await studioPage.waitForFunction(() => window.WsRigStudio?.getState()?.selectedKey === 'idle');
    const revBeforeSentinel = await studioPage.evaluate(() => window.WsRigStudio.getState().rev);
    supersededRevs.add(revBeforeSentinel);
    await studioPage.locator('#btnCreateOverride').click();
    await studioPage.waitForFunction(prev => {
      const s = window.WsRigStudio?.getState();
      return s && s.rev !== prev && s.selectedKey === 'idle' && s.dirtyCount === 0;
    }, revBeforeSentinel, { timeout: 15000 });

    // Wait for wave_qa TTL to clear on dashboard and confirm idle sentinel runs with loop=true, isSentinel=true.
    await dashPage.evaluate(() => {
      document.dispatchEvent(new CustomEvent('ws-companion-command', {
        detail: { sessionId: 'livesession', expression: 'idle', ttl_ms: 200 }
      }));
    });
    await dashPage.waitForFunction(() => {
      const st = window.WsCompanion?.debugStage?.();
      return st && st.vrm && st.vrm.activeClip && st.vrm.activeClip.key === 'idle' && st.vrm.activeClip.isSentinel === true && st.vrm.activeClip.loop === true;
    }, null, { timeout: 10000 });

    // =========================================================================
    // 6. Import .vrma file and verify playback in Studio
    // =========================================================================
    await studioPage.locator('#btnImport').click();
    await studioPage.locator('#importScrim:not([hidden])').waitFor();
    await studioPage.locator('#vrmaFileInput').setInputFiles(vrmaPath);
    await studioPage.locator('#impKeyInp').fill('dance_demo');
    await studioPage.locator('#impSubmit').click();
    await studioPage.waitForFunction(() => {
      const s = window.WsRigStudio?.getState();
      return s && s.selectedKey === 'dance_demo' && s.stage && s.stage.vrmaLoaded;
    }, null, { timeout: 15000 });
    const vrmaState = await studioPage.evaluate(() => window.WsRigStudio.getState());
    assert.equal(vrmaState.stage.clipEditable, false, 'VRMA clip must be read-only (clipEditable=false)');
    assert.equal(vrmaState.stage.attachedGizmo, null, 'VRMA clip must detach IK gizmos');
    assert.equal(await studioPage.locator('#btnVpCreateOverride').isVisible(), false, 'VRMA clip must not show sentinel override button');

    // Toggle play/pause on imported VRMA clip and verify frames advance cleanly.
    const framesBeforePlay = await studioPage.evaluate(() => window.WsRigStudio.getState().stage.renderCount);
    await studioPage.locator('#btnPlay').click();
    await studioPage.waitForTimeout(350);
    await studioPage.locator('#btnPlay').click();
    const framesAfterPlay = await studioPage.evaluate(() => window.WsRigStudio.getState().stage.renderCount);
    assert.ok(framesAfterPlay > framesBeforePlay + 2, 'VRMA playback must render animation frames');

    // Verify idle rAF auto-pauses after >2.2s of inactivity when not playing.
    await studioPage.waitForTimeout(2800);
    const idleState = await studioPage.evaluate(() => window.WsRigStudio.getState().stage);
    assert.equal(idleState.rafActive, false, 'Studio rAF must pause after 2s of idle');

    // =========================================================================
    // 7. Switch to VRM 0.x pack via pack pill, verify VRM 0.x renders in Dark & Light
    // =========================================================================
    await studioPage.locator('#packPill').click();
    await Promise.all([
      studioPage.waitForURL(u => u.searchParams.get('pack') === vrm0ID, { timeout: 15000 }),
      studioPage.locator(`.rs-pack-menu button[data-pack-id="${vrm0ID}"]`).click()
    ]);
    try {
      await studioPage.waitForFunction(id => {
        const s = window.WsRigStudio?.getState();
        return s && s.packId === id && s.stage && s.stage.ready && s.stage.isVrm0 === true && s.stage.renderCount >= 3;
      }, vrm0ID, { timeout: 30000 });
    } catch (e) {
      const diag = await studioPage.evaluate(() => ({
        url: location.href,
        state: window.WsRigStudio?.getState?.() || null,
        banner: document.getElementById('studioBannerMsg')?.textContent || '',
        errTitle: document.getElementById('studioErrorTitle')?.textContent || ''
      })).catch(err => ({ evalErr: err.message }));
      console.error('STEP7_DIAG:', JSON.stringify({ diag, studioErrors }, null, 2));
      throw e;
    }

    const vrm0CanvasPng = await studioPage.locator('#studioCanvas').screenshot({ omitBackground: true });
    const vrm0Px = countOpaquePngPixels(vrm0CanvasPng);
    assert.ok(vrm0Px.lit > 2500, `Studio VRM 0.x canvas appears blank: ${JSON.stringify(vrm0Px)}`);

    // Capture full 220/280/360px x Dark/Light matrix for VRM 0.x.
    for (const th of ['dark', 'light']) {
      await studioPage.locator(`#segTheme button[data-theme="${th}"]`).click();
      for (const sl of ['280', '220', '360']) {
        await studioPage.locator(`#segSlot button[data-slot="${sl}"]`).click();
        await studioPage.waitForTimeout(300);
        await saveShot(studioPage, `vrm0-studio-${th}-${sl}`);
      }
    }

    assert.deepEqual(stale409Revs.filter(r => !supersededRevs.has(r)), [], 'a 409 on a pack asset must be pinned to a superseded rev');
    assert.deepEqual(dashErrors, [], `Dashboard console/page errors: ${JSON.stringify(dashErrors)}`);
    assert.deepEqual(studioErrors, [], `Studio console/page errors: ${JSON.stringify(studioErrors)}`);
    console.log(JSON.stringify({
      ok: true,
      vrm1Pixels: studioPx.lit,
      vrm0Pixels: vrm0Px.lit,
      studioRuntime: studioRuntimeReqs[0],
      shotsDir: shots || null
    }));
  } finally {
    await browser.close();
  }
})();
