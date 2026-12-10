// Run by TestCompanionDirectorLayersPopBrowser through the live shell SSE stream.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, packID, control] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'] });
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark' });
    await context.route(base + '/tracker/stores', route => route.fulfill({ json: { rev: 1, stores: [] } }));
    await context.route(base + '/api/locks', route => route.fulfill({ json: { hosts: [], active: [], recent: [] } }));
    await context.route(base + '/favicon.ico', route => route.fulfill({ status: 204 }));
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const page = await context.newPage(), errors = [];
    page.on('pageerror', error => errors.push(error.message));
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text()); });
    page.on('response', response => { if (response.status() >= 400) errors.push(`${response.status()} ${response.url()}`); });
    await page.goto(base + '/s/alpha01');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.evaluate(id => {
      window.directorCommands = [];
      document.addEventListener('ws-companion-command', e => window.directorCommands.push(e.detail));
      const C = window.WsCompanion, create = C.makeVrmRig;
      window.directorSpeech = [];
      C.makeVrmRig = (...args) => {
        const rig = create(...args), start = rig.startSpeech;
        rig.startSpeech = (...values) => { window.directorSpeech.push(values); return start(...values); };
        return rig;
      };
      localStorage.removeItem('ws.companion.stateMachine.builtin.' + id);
      document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: { enabled: true, director: 'rules', pack: id, preset: '' } }));
    }, packID);
    await page.waitForFunction(id => {
      const d = window.WsCompanion?.debugStage?.();
      return d?.pack === id && d.vrm?.loaded && d.vrm.framesRendered >= 6 && d.vrm.activeClip?.key === 'idle' &&
        document.querySelector('.ws-companion')?.dataset.stateMachine === 'active';
    }, packID, { timeout: 35000 });
    assert.equal((await fetch(control)).status, 204);
    await page.waitForFunction(() => {
      const v = window.WsCompanion.debugStage()?.vrm;
      return v?.layers.some(l => l.id === 'base' && l.key === 'director_body' && l.weight > 0) &&
        v.layers.some(l => l.id === 'directed' && l.key === 'director_accent' && l.weight > 0) &&
        v.spawns.instances.some(i => i.key === 'pop:sweat' && i.visible && i.resolved);
    }, null, { timeout: 15000 }).catch(async error => {
      console.error('Director stage on timeout:', await page.evaluate(() => ({
        commands: window.directorCommands, speech: window.directorSpeech, stage: window.WsCompanion.debugStage()
      })), 'errors:', errors);
      throw error;
    });
    const result = await page.evaluate(() => ({ commands: window.directorCommands, speech: window.directorSpeech,
      vrm: window.WsCompanion.debugStage().vrm,
      bubbles: [...document.querySelectorAll('.ws-companion-quip')].filter(el => el.getClientRects().length && getComputedStyle(el).visibility !== 'hidden').length }));
    assert.equal(result.commands.length, 1, 'one daemon SSE command reaches the stage');
    assert.equal(result.commands[0].clip, 'director_body');
    assert.equal(result.commands[0].overlay, 'director_accent');
    assert.deepEqual(result.commands[0].pop, { id: 'sweat' });
    assert.equal(result.commands[0].quip || '', '');
    assert.equal(result.vrm.layers.at(-1).id, 'directed');
    assert.equal(result.vrm.spawns.instances.find(i => i.key === 'pop:sweat').anchor, 'head#side');
    assert.deepEqual(result.speech, [], 'empty quip never starts speech');
    assert.equal(result.vrm.speech.speaking, false);
    assert.equal(result.bubbles, 0, 'empty quip shows no speech bubble');
    assert.deepEqual(errors, []);
    console.log('SSE director base + directed overlay + sweat at head#side verified, no speech');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
