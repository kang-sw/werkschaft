// Run by TestCompanionVrmLaptopVariantsBrowser against the live dashboard shell.
// For VRM 0.x and VRM 1.0, pins each laptop work side (left / center / right)
// and captures the forced pull-out dive (swap-out), the heave (swap-in), and
// the settled working posture. Asserts the laptop lands on its own side, the
// center stays on the midline, left/right mirror, and the working laptop stays
// inside the rail slot. Every wait polls rendered frames or co-lead state.
// When a shots dir is passed, writes per-pose PNGs and one contact sheet per VRM.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, shots, vrm0ID, vrm1ID] = process.argv.slice(2);
const SIDES = [['left', -1], ['center', 0], ['right', 1]];

async function composeGrid(browser, outPath, title, panels, cols) {
  const page = await browser.newPage({ viewport: { width: 2400, height: 1600 }, deviceScaleFactor: 1 });
  const items = panels.map(p => ({ label: p.label, src: 'data:image/png;base64,' + p.buf.toString('base64') }));
  await page.setContent(`<!doctype html><html><head><style>
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body { background: #0f1116; color: #e8ecf4; font-family: sans-serif; padding: 16px; display: inline-block; }
    h1 { font-size: 15px; margin-bottom: 10px; color: #c7d2fe; }
    .grid { display: grid; grid-template-columns: repeat(${cols}, auto); gap: 12px; }
    .card { background: #171a22; border: 1px solid #2b3140; border-radius: 8px; overflow: hidden; }
    .cap { padding: 6px 10px; font-size: 12px; font-weight: 600; background: #1b1f29; }
    .card img { display: block; width: 360px; height: auto; }
  </style></head><body><h1></h1><div class="grid" id="g"></div></body></html>`);
  await page.evaluate(async ({ title, items }) => {
    document.querySelector('h1').textContent = title;
    const g = document.getElementById('g');
    for (const it of items) {
      const card = document.createElement('div');
      card.className = 'card';
      const cap = document.createElement('div');
      cap.className = 'cap';
      cap.textContent = it.label;
      const img = document.createElement('img');
      await new Promise((res, rej) => { img.onload = res; img.onerror = rej; img.src = it.src; });
      card.append(cap, img);
      g.append(card);
    }
  }, { title, items });
  const box = await page.locator('body').boundingBox();
  await page.setViewportSize({ width: Math.ceil(box.width), height: Math.ceil(box.height) });
  await page.screenshot({ path: outPath, fullPage: true });
  await page.close();
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist']
  });
  const summary = {};
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, deviceScaleFactor: 2, colorScheme: 'dark' });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const pageErrors = [];
    const consoleErrors = [];
    const page = await context.newPage();
    page.on('pageerror', e => pageErrors.push(e.message));
    page.on('console', msg => {
      if (msg.type() === 'error' && !msg.text().includes('404 (Not Found)')) consoleErrors.push(msg.text());
    });
    await page.goto(base + '/s/alpha01');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();

    const frames = () => page.evaluate(() => window.WsCompanion?.debugStage?.()?.vrm?.framesRendered || 0);
    const slotRect = () => page.evaluate(() => {
      const r = document.getElementById('rail-companion-slot').getBoundingClientRect();
      return { left: r.left, top: r.top, right: r.right, bottom: r.bottom, width: r.width, height: r.height };
    });
    // Keep the stage in its active frame rate with the pointer straight above
    // the slot (neutral horizontal gaze), then wait for n rendered frames.
    let nudge = 0;
    const waitFrames = async n => {
      const slot = await slotRect();
      nudge = 1 - nudge;
      await page.mouse.move(Math.round(slot.left + slot.width / 2), 24 + nudge * 6);
      const target = (await frames()) + n;
      await page.waitForFunction(t => (window.WsCompanion?.debugStage?.()?.vrm?.framesRendered || 0) >= t, target, { timeout: 30000, polling: 'raf' });
    };
    const applyPack = async packId => {
      await page.evaluate(id => {
        document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: { enabled: true, director: 'rules', pack: id, preset: '' } }));
      }, packId);
      await page.waitForFunction(id => {
        const st = window.WsCompanion?.debugStage?.();
        return st && st.renderer === 'vrm' && st.pack === id && st.vrm?.loaded && st.vrm.framesRendered >= 6;
      }, packId, { timeout: 30000 });
      await waitFrames(12);
    };
    const closeup = async () => {
      const s = await slotRect();
      const y = Math.max(0, Math.floor(s.top - 26));
      return { x: Math.max(0, Math.floor(s.left - 8)), y, width: Math.ceil(s.width + 16), height: Math.min(960 - y, Math.ceil(s.height + 42)) };
    };
    const pose = async (side, beat) => {
      await page.evaluate(([s, b]) => {
        window.WsCompanion.setVrmHover(null);
        window.WsCompanion.setWorkingDirOverride(s);
        window.WsCompanion.setCoLeadBeat(b);
      }, [side, beat]);
      // Bones lerp at 8.5/s. Swap beats render at the active 30 fps (~80 frames
      // = 2.6 s); the forced working beat is not co-active, so the stage drops to
      // its 6 fps idle rate where each frame steps ~166 ms (24 frames = 4 s).
      await waitFrames(beat === 'working' ? 24 : 80);
      if (beat === 'working') {
        await page.waitForFunction(() => {
          const st = window.WsCompanion.getCoLeadState();
          return st && Math.abs(st.liveLaptopOffsetX) < 1e-4 && st.dirWeight === 0;
        }, null, { timeout: 15000, polling: 'raf' });
      }
      return page.evaluate(() => {
        const d = window.WsCompanion.debugStage().vrm;
        return { st: d.coLead, laptopBounds: d.laptopBounds };
      });
    };

    for (const [tag, packId] of [['vrm0', vrm0ID], ['vrm1', vrm1ID]]) {
      await applyPack(packId);
      const init = await page.evaluate(() => window.WsCompanion.getCoLeadState());
      assert.equal(init.workingDir, 'center', `${tag}: hero session starts centered`);
      const panels = [];
      const rec = summary[tag] = {};
      const slot = await slotRect();
      for (const beat of ['swap-out', 'swap-in', 'working']) {
        for (const [side, dir] of SIDES) {
          const { st, laptopBounds } = await pose(side, beat);
          assert.equal(st.workingDir, side, `${tag} ${beat} ${side}: override pins the work side`);
          assert.equal(st.swapDir, dir, `${tag} ${beat} ${side}: pull-out direction follows the work side`);
          const x = st.liveLaptopOffsetX;
          if (beat === 'working') assert.ok(Math.abs(x) < 1e-4 && st.dirWeight === 0, `${tag} working ${side}: steady working stays centered (dx ${x})`);
          else if (dir === 0) assert.ok(Math.abs(x) < 0.004, `${tag} ${beat} center: laptop on the midline (dx ${x})`);
          else assert.equal(Math.sign(x), dir, `${tag} ${beat} ${side}: laptop pulled out on its side (dx ${x})`);
          const entry = { dx: x, dy: st.liveLaptopOffsetY, duck: st.duckWeight, dirWeight: st.dirWeight, laptopDirDx: st.laptopDirDx, dirDxMax: st.dirDxMax, laptopHidden: st.laptopHidden };
          if (beat === 'working') {
            assert.ok(Math.abs(st.laptopDirDx) <= st.dirDxMax + 1e-4, `${tag} working ${side}: slide clamped to dirDxMax`);
            assert.ok(laptopBounds, `${tag} working ${side}: laptop projected in view`);
            entry.marginL = Math.round(laptopBounds.viewportX - slot.left);
            entry.marginR = Math.round(slot.right - (laptopBounds.viewportX + laptopBounds.width));
            assert.ok(entry.marginL >= 2 && entry.marginR >= 2, `${tag} working ${side}: laptop inside the slot (margins ${entry.marginL}/${entry.marginR})`);
          }
          rec[`${beat}-${side}`] = entry;
          if (shots) {
            const buf = await page.screenshot({ clip: await closeup() });
            const name = `${tag}-${beat === 'swap-out' ? 'dive' : beat === 'swap-in' ? 'heave' : 'working'}-${side}.png`;
            fs.mkdirSync(shots, { recursive: true });
            fs.writeFileSync(path.join(shots, name), buf);
            panels.push({ label: `${tag} · ${beat} · ${side}`, buf });
          }
        }
      }
      const sl = rec['swap-out-left'].dx, sr = rec['swap-out-right'].dx;
      assert.ok(Math.abs(sl + sr) < 2e-3, `${tag}: swap troughs mirror (${sl} vs ${sr})`);
      await page.evaluate(() => { window.WsCompanion.setWorkingDirOverride(null); window.WsCompanion.setCoLeadBeat('auto'); });
      if (shots && panels.length) await composeGrid(browser, path.join(shots, `contact-${tag}.png`), `${tag.toUpperCase()} laptop direction variants — rows: dive / heave / working · cols: left / center / right`, panels, 3);
    }
    assert.deepEqual(pageErrors, [], 'no page errors');
    assert.deepEqual(consoleErrors, [], 'no console errors');
    console.log(JSON.stringify(summary, null, 1));
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err && err.stack || err);
  process.exit(1);
});
