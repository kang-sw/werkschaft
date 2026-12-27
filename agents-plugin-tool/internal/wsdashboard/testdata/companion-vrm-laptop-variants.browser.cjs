// Live props contracts on VRM 0.x and 1.0: chassis, palette, epoch commits,
// session recall, and projected laptop geometry.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots, vrm0ID, vrm1ID] = process.argv.slice(2);
const chassis = ['pineapple-pro', 'ultrabook-x', 'field-unit'];

(async () => {
  const browser = await chromium.launch({ headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'] });
  const summary = {};
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, deviceScaleFactor: 2, colorScheme: 'dark' });
    await context.route(base + '/tracker/stores', route => route.fulfill({ json: { rev: 1, stores: [] } }));
    await context.route(base + '/api/remote/sessions', route => route.fulfill({ json: { sessions: [] } }));
    await context.route(base + '/favicon.ico', route => route.fulfill({ status: 204 }));
    await context.addInitScript(() => {
      if (self !== top) return;
      if (navigator.serviceWorker) Object.getPrototypeOf(navigator.serviceWorker).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const errors = [];
    const page = await context.newPage();
    page.on('pageerror', e => errors.push(e.message));
    page.on('response', r => { if (r.status() >= 400) console.log(`HTTP ${r.status()} ${r.url()}`); });
    page.on('console', msg => { if (msg.type() === 'error' && !msg.text().includes('404 (Not Found)')) errors.push(msg.location().url + ' ' + msg.text()); });
    // Install before the stage mounts, including an initially disabled stage.
    await context.addInitScript(() => {
      const C = window.WsCompanion ||= {};
      Object.defineProperty(C, 'stageSignals', {
        configurable: true,
        set(value) {
          Object.defineProperty(C, 'stageSignals', { value, writable: true, configurable: true, enumerable: true });
          const create = value.create;
          value.create = (S, ...args) => { window.laptopVariantStage = S; return create(S, ...args); };
        }
      });
    });
    await page.goto(base + '/s/alpha01');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    for (const [tag, pack] of [['vrm0', vrm0ID], ['vrm1', vrm1ID]]) {
      await page.evaluate(pack => document.dispatchEvent(new CustomEvent('ws-companion-config', {
        detail: { enabled: true, director: 'rules', pack, preset: '' }
      })), pack);
      await page.waitForFunction(pack => {
        const d = window.WsCompanion.debugStage();
        return d.pack === pack && d.vrm?.loaded && d.vrm.framesRendered >= 6 && window.laptopVariantStage?.rig?.getCoLeadState();
      }, pack, { timeout: 45000 });
      const transaction = await page.evaluate(() => {
        const C = window.WsCompanion, rig = window.laptopVariantStage.rig;
        C.stateMachine.detach();
        rig.setMixerState({ base: null });
        const read = () => ({ ...rig.getCoLeadState() });
        const look = s => [s.laptopVariant, s.laptopColorway, s.laptopStickers];
        const original = read();
        const palette = Array.from({ length: 30 }, (_, i) => {
          const key = 'variant-palette-' + i;
          return [C.sessionAccentForKey(key).hex, C.sessionAccentForKey(key).hex];
        });
        rig.onSessionSwitch('variant-session-b');
        const pendingB = read();
        rig.onSessionSwitch('variant-session-c');
        const pendingC = read();
        const staleAccepted = rig.commitLaptopSwap(pendingB.pendingLaptopSwapEpoch);
        const afterStale = read();
        const acceptedC = rig.commitLaptopSwap(pendingC.pendingLaptopSwapEpoch);
        const committedC = read();
        const duplicateAccepted = rig.commitLaptopSwap(pendingC.pendingLaptopSwapEpoch);
        rig.onSessionSwitch('variant-session-b');
        const acceptedB = rig.commitLaptopSwap(read().pendingLaptopSwapEpoch);
        const committedB = read();
        rig.onSessionSwitch('variant-session-c');
        rig.commitLaptopSwap(read().pendingLaptopSwapEpoch);
        const recalledC = read();
        rig.onSessionSwitch(original.activeSessionId);
        rig.commitLaptopSwap(read().pendingLaptopSwapEpoch);
        const recalledOriginal = read();
        return { original, pendingB, pendingC, staleAccepted, afterStale, acceptedC, committedC,
          duplicateAccepted, acceptedB, committedB, recalledC, recalledOriginal, palette,
          expectedB: C.sessionAccentForKey('variant-session-b').hex,
          expectedC: C.sessionAccentForKey('variant-session-c').hex,
          lookC: look(committedC), recalledLookC: look(recalledC),
          originalLook: look(original), recalledOriginalLook: look(recalledOriginal) };
      });
      assert.ok(transaction.palette.every(([a, b]) => a === b), tag + ': deterministic palette');
      assert.equal(new Set(transaction.palette.map(([a]) => a)).size, 6, tag + ': six palette accents');
      assert.equal(transaction.pendingB.pendingLaptopSwap, true);
      assert.equal(transaction.pendingC.pendingLaptopSwap, true);
      assert.ok(transaction.pendingC.pendingLaptopSwapEpoch > transaction.pendingB.pendingLaptopSwapEpoch);
      for (const state of [transaction.pendingB, transaction.pendingC, transaction.afterStale]) {
        assert.equal(state.laptopAccent, transaction.original.laptopAccent, tag + ': appearance held before commit');
        assert.deepEqual([state.laptopVariant, state.laptopColorway, state.laptopStickers], transaction.originalLook);
      }
      assert.equal(transaction.staleAccepted, false);
      assert.equal(transaction.afterStale.pendingLaptopSwap, true);
      assert.equal(transaction.acceptedC, true);
      assert.equal(transaction.committedC.pendingLaptopSwap, false);
      assert.equal(transaction.committedC.laptopAccent, transaction.expectedC);
      assert.equal(transaction.duplicateAccepted, false);
      assert.equal(transaction.acceptedB, true);
      assert.equal(transaction.committedB.laptopAccent, transaction.expectedB);
      assert.deepEqual(transaction.recalledLookC, transaction.lookC, tag + ': session look recalled');
      assert.equal(transaction.recalledC.laptopSeed, transaction.committedC.laptopSeed);
      assert.equal(transaction.recalledC.laptopAccent, transaction.expectedC);
      assert.deepEqual(transaction.recalledOriginalLook, transaction.originalLook, tag + ': hero look recalled');
      assert.equal(transaction.recalledOriginal.laptopAccent, transaction.original.laptopAccent);
      const variants = {};
      for (const variant of chassis) {
        const selected = await page.evaluate(variant => {
          const rig = window.laptopVariantStage.rig;
          for (let seed = 0; seed < 512; seed++) {
            const look = rig.setLaptopSeed(seed);
            if (look.variant === variant) return { seed, variant: look.variant, colorway: look.colorway };
          }
          return null;
        }, variant);
        assert.ok(selected, tag + ': discover seed for ' + variant);
        const start = await page.evaluate(() => window.WsCompanion.debugStage().vrm.framesRendered);
        await page.waitForFunction(start => window.WsCompanion.debugStage().vrm.framesRendered >= start + 4,
          start, { timeout: 15000 });
        const projected = await page.evaluate(() => {
          const rig = window.laptopVariantStage.rig;
          const slot = document.getElementById('rail-companion-slot').getBoundingClientRect();
          return { state: rig.getCoLeadState(), bounds: rig.getLaptopBounds(),
            slot: { left: slot.left, right: slot.right, top: slot.top, bottom: slot.bottom } };
        });
        assert.equal(projected.state.laptopVariant, variant);
        assert.equal(projected.state.laptopSeed, selected.seed);
        const b = projected.bounds;
        assert.ok(b && [b.viewportX, b.viewportY, b.width, b.height].every(Number.isFinite));
        assert.ok(b.width > 0 && b.height > 0, tag + ' ' + variant + ': projected laptop');
        assert.ok(b.viewportX >= projected.slot.left - 1 && b.viewportX + b.width <= projected.slot.right + 1,
          tag + ' ' + variant + ': laptop within horizontal slot bounds');
        variants[variant] = { selected, projected };
        if (shots) {
          fs.mkdirSync(shots, { recursive: true });
          await page.locator('#rail-companion-slot').screenshot({ path: path.join(shots, `${tag}-${variant}.png`) });
        }
      }
      summary[tag] = { transaction, variants };
    }
    assert.deepEqual(errors, [], 'no browser runtime errors');
    if (shots) fs.writeFileSync(path.join(shots, 'laptop-variants.json'), JSON.stringify(summary, null, 2));
    console.log('Chromium laptop chassis, palette, epoch commits and session recall verified', JSON.stringify(summary));
  } finally { await browser.close(); }
})().catch(error => { console.error(error.stack || error); process.exitCode = 1; });
