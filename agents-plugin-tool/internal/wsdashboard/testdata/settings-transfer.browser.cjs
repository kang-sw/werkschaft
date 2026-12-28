// Run by TestSettingsTransferUIBrowser. Every config response is production;
// only the harmless harness-choice lookup is stubbed to avoid a runner.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login, shots, fixtures, globalPath, projectPath, relativeJSON, wsID, wtID] = process.argv.slice(2);

async function until(predicate, label, ms = 8000) {
  const end = Date.now() + ms;
  do {
    if (await predicate()) return;
    await new Promise(resolve => setTimeout(resolve, 25));
  } while (Date.now() < end);
  throw new Error('timeout: ' + label);
}

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  const failures = [];
  try {
    const context = await browser.newContext({
      viewport: { width: 1280, height: 1100 }, locale: 'en-US',
      serviceWorkers: 'block', acceptDownloads: true,
    });
    const page = await context.newPage();
    page.setDefaultTimeout(8000);
    const errors = [], network = [], modules = [];
    page.on('pageerror', error => errors.push(error.stack || error.message));
    page.on('request', request => {
      const url = new URL(request.url());
      if (url.pathname.startsWith('/api/config/')) network.push({
        path: url.pathname, scope: url.searchParams.get('scope'), method: request.method(),
        body: request.method() === 'POST' ? request.postDataJSON() : null,
      });
    });
    page.on('response', response => {
      if (/\/s\/settings-transfer-[a-f0-9]+\.mjs$/.test(new URL(response.url()).pathname)) {
        modules.push({ url: response.url(), status: response.status(), type: response.headers()['content-type'] });
      }
    });
    await page.route('**/support/choices', route => route.fulfill({ json: { harnesses: [
      { harness: 'claude', available: true, models: [{ id: 'haiku' }], efforts: ['low', 'high'] },
      { harness: 'codex', available: true, models: [{ id: 'portable-model' }], efforts: ['high'] },
    ] } }));
    await page.goto(login);
    await page.waitForURL(url => url.pathname === '/settings' && !url.searchParams.has('login'));
    // The gear menu picks the theme (dark by default); the OS media never does.
    const theme = v => page.locator(`#gmenu [data-theme-set="${v}"]`).dispatchEvent('click');
    await theme('light');
    const origin = new URL(page.url()).origin;
    const frame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const dialog = frame.locator('dialog.settings-transfer');
    const card = frame.locator('[data-tier-routing]');
    const header = mode => frame.locator('[data-settings-transfer=' + mode + ']');
    const primary = () => dialog.locator('.settings-transfer-primary');
    const selects = () => dialog.locator('.settings-transfer-controls select');
    const status = () => dialog.locator('.settings-transfer-status');
    const tree = () => dialog.locator('.settings-transfer-tree');
    const readConfig = scope => JSON.parse(fs.readFileSync(scope === 'global' ? globalPath : projectPath, 'utf8'));
    const configBytes = () => [fs.readFileSync(globalPath, 'utf8'), fs.readFileSync(projectPath, 'utf8')];
    const leaf = (key, scope = 'global') => dialog.locator('.settings-transfer-leaf').filter({
      has: frame.locator('code').filter({ hasText: new RegExp('^' + key.replaceAll('.', '\\.') + '(?: \\[|$)') }),
    }).filter({ has: frame.locator('.settings-transfer-scope', { hasText: scope === 'global' ? 'Global' : 'Project' }) });
    const check = (key, scope) => leaf(key, scope).locator('input');
    const reply = action => page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/transfer/' + action);
    async function settled() {
      await dialog.waitFor();
      await frame.locator('dialog.settings-transfer[aria-busy=false]').waitFor();
    }
    async function open(mode = 'export', sugar = false) {
      const result = mode === 'export' ? reply('catalog') : null;
      await (sugar ? card.locator('[data-tier-transfer]') : header(mode)).click();
      await settled();
      if (result) assert.equal((await result).status(), 200);
      assert.equal(await selects().nth(0).inputValue(), mode);
    }
    async function close(keyboard = true) {
      if (!await dialog.count()) return;
      if (keyboard) {
        console.log('Escape focus=' + await dialog.evaluate(() => document.activeElement.tagName + '.' + document.activeElement.className));
        await page.keyboard.press('Escape');
      } else await dialog.locator('header button').click();
      await dialog.waitFor({ state: 'detached' });
    }
    async function upload(name) {
      const result = reply('preview');
      await dialog.locator('input[type=file]').setInputFiles(path.join(fixtures, name + '.zip'));
      const response = await result;
      assert.equal(response.status(), 200, await response.text());
      const snapshot = await response.json();
      await settled();
      assert.equal(await dialog.locator('.settings-transfer-leaf').count(), snapshot.rows.length);
      return snapshot;
    }
    async function preview() {
      const result = reply('preview');
      await dialog.getByRole('button', { name: 'Preview again', exact: true }).click();
      const response = await result;
      assert.equal(response.status(), 200, await response.text());
      await settled();
      return response.json();
    }
    async function target(scope) {
      const action = await selects().nth(0).inputValue() === 'export' ? 'catalog' : 'preview';
      const result = reply(action);
      await selects().nth(1).selectOption(scope);
      const response = await result;
      assert.equal(response.status(), 200, await response.text());
      await settled();
      return response.json();
    }
    async function chooseOnly(keys, scope = 'global') {
      // Source is a display filter, so explicitly clear *all* checked leaves.
      for (const input of await dialog.locator('.settings-transfer-leaf input').all()) {
        if (await input.isChecked()) await input.uncheck();
      }
      for (const key of keys) await check(key, scope).check();
    }
    async function download(name) {
      const result = reply('export');
      const event = page.waitForEvent('download');
      await primary().click();
      const response = await result;
      assert.equal(response.status(), 200, await response.text());
      assert.match(response.headers()['content-type'], /application\/zip/);
      const artifact = await event;
      assert.equal(artifact.suggestedFilename(), 'ws-settings.zip');
      await artifact.saveAs(path.join(fixtures, name + '.zip'));
      await settled();
      return network.filter(r => r.path.endsWith('/transfer/export')).at(-1).body.selection;
    }
    async function apply({ conflict = false, expected = 200 } = {}) {
      const start = network.length;
      assert.equal(await primary().isEnabled(), true, await status().textContent());
      const [response] = await Promise.all([reply('apply'), primary().click()]);
      if (response.status() !== expected) assert.fail('apply HTTP ' + response.status() + ': ' + await response.text());
      console.log('apply HTTP ' + response.status());
      await settled();
      if (expected === 200) {
        assert.match(await status().textContent(), conflict ? /unsaved editor draft was preserved/i : /Both scopes refreshed/);
        const reads = network.slice(start).filter(r => r.method === 'GET');
        for (const scope of ['global', 'project']) {
          assert.ok(reads.some(r => r.path === '/api/config/snapshot' && r.scope === scope),
            '/api/config/snapshot must refresh ' + scope + ': ' + JSON.stringify(reads));
        }
        if (await card.locator('[data-tier-scope-ident]').count()) {
          const activeScope = await card.locator('[data-tier-scope-ident]').getAttribute('data-tier-scope-ident');
          const tierScopes = activeScope === 'project' ? ['global', 'project'] : ['global'];
          for (const scope of tierScopes) {
            assert.ok(reads.some(r => r.path === '/api/config/tier-routing' && r.scope === scope),
              '/api/config/tier-routing must refresh ' + scope + ': ' + JSON.stringify(reads));
          }
        }
        assert.equal(network.slice(start).filter(r => r.path.endsWith('/transfer/apply')).length, 1);
        assert.equal(await primary().isDisabled(), true, 'successful apply cannot be repeated without preview');
      }
      return network.slice(start).find(r => r.path.endsWith('/transfer/apply')).body;
    }
    async function graph(scope = 'global') {
      await frame.locator('[data-settings-section=tier_routing]').click();
      await card.locator('.node').first().waitFor();
      const currentScope = await card.locator('[data-tier-scope-ident]').getAttribute('data-tier-scope-ident');
      if (scope !== currentScope) {
        await frame.locator('[data-settings-precedence] [data-settings-scope=' + scope + ']').click();
        await card.locator('[data-tier-scope-ident=' + scope + ']').waitFor();
      }
      await card.locator('.node').first().waitFor();
      await page.waitForTimeout(250);
    }
    async function capture(name, locator = dialog) {
      if (shots) await locator.screenshot({ path: path.join(shots, name + '.png') });
    }
    async function bounded(locator) {
      const size = await locator.evaluate(el => {
        const box = el.getBoundingClientRect();
        return { left: box.left, right: box.right, top: box.top, bottom: box.bottom,
          vw: innerWidth, vh: innerHeight, scroll: el.scrollWidth, client: el.clientWidth };
      });
      assert.ok(size.left >= -1 && size.right <= size.vw + 1 && size.top >= -1 && size.bottom <= size.vh + 1, JSON.stringify(size));
      assert.ok(size.scroll <= size.client + 1, 'horizontal overflow: ' + JSON.stringify(size));
    }
    async function run(name, fn) {
      console.log('CASE ' + name);
      try { await fn(); console.log('PASS ' + name); }
      catch (error) { failures.push(name + ': ' + (error.stack || error)); console.error('FAIL ' + failures.at(-1)); }
      finally { await close().catch(() => {}); }
    }

    await graph();
    await run('header modes, source records, keyboard, patch costs, idle and themes', async () => {
      await open();
      assert.ok(await check('workflow.lang', 'global').count());
      assert.ok(await check('workflow.lang', 'project').count());
      assert.equal(await leaf('agent.tier_routing', 'project').count(), 1);
      assert.doesNotMatch(await dialog.textContent(), /NEVER_EXPORT_SECRET/);
      const moduleURL = await frame.locator('[data-settings-view]').getAttribute('data-settings-transfer-module');
      assert.match(moduleURL, /^\/s\/settings-transfer-[a-f0-9]+\.mjs$/);
      assert.ok(modules.some(m => new URL(m.url).pathname === moduleURL && m.status === 200 && /javascript/.test(m.type)), JSON.stringify(modules));
      console.log('module=' + moduleURL + ' production network=200 javascript');

      await selects().nth(2).selectOption('project');
      assert.equal(await leaf('workflow.lang', 'global').isVisible(), false);
      assert.equal(await leaf('workflow.lang', 'project').isVisible(), true);
      await selects().nth(2).selectOption('all');
      const group = leaf('workflow.lang').locator('xpath=..').locator('xpath=..');
      const parent = group.locator('.settings-transfer-category-bar input');
      await parent.focus();
      await page.keyboard.press('ArrowLeft');
      assert.equal(await group.getAttribute('aria-expanded'), 'false');
      await page.keyboard.press('ArrowRight');
      assert.equal(await group.getAttribute('aria-expanded'), 'true');
      assert.equal(await group.locator('ul input').first().evaluate(el => el === document.activeElement), true);
      await page.keyboard.press('ArrowDown');
      await page.keyboard.press('ArrowLeft');
      assert.equal(await parent.evaluate(el => el === document.activeElement), true);
      await page.keyboard.press('End');
      assert.equal(await tree().locator('input:enabled').last().evaluate(el => el === document.activeElement), true);
      await page.keyboard.press('Home');
      assert.equal(await tree().locator('input:enabled').first().evaluate(el => el === document.activeElement), true);
      await check('workflow.lang').focus();
      await page.keyboard.press('Space');
      assert.equal(await check('workflow.lang').isChecked(), false);
      assert.equal(await group.getAttribute('aria-checked'), 'mixed');
      assert.equal(await parent.evaluate(el => el.indeterminate), true);
      await page.keyboard.press('Space');

      // Probe this frame only after startup work settles. The action calls the
      // native checkbox click without Playwright's geometry/actionability reads.
      await page.waitForTimeout(1200);
      const metrics = await dialog.evaluate(async el => {
        const tree = el.querySelector('.settings-transfer-tree');
        const before = [...tree.querySelectorAll('*')];
        const counts = { mutations: 0, added: 0, removed: 0, treeMutations: 0, treeAdded: 0, treeRemoved: 0, layoutReads: 0, frames: 0, transferFrames: 0 };
        let active = false;
        const originals = [];
        for (const [object, name] of [[Element.prototype, 'getBoundingClientRect'], [Element.prototype, 'getClientRects'], [window, 'getComputedStyle']]) {
          const original = object[name];
          object[name] = function (...args) { if (active) counts.layoutReads++; return original.apply(this, args); };
          originals.push(() => { object[name] = original; });
        }
        for (const name of ['offsetWidth', 'offsetHeight', 'clientWidth', 'clientHeight', 'scrollWidth', 'scrollHeight']) {
          const object = name.startsWith('offset') ? HTMLElement.prototype : Element.prototype;
          const descriptor = Object.getOwnPropertyDescriptor(object, name);
          if (!descriptor?.get) continue;
          Object.defineProperty(object, name, { ...descriptor, get() { if (active) counts.layoutReads++; return descriptor.get.call(this); } });
          originals.push(() => Object.defineProperty(object, name, descriptor));
        }
        const observer = new MutationObserver(records => {
          for (const r of records) {
            counts.mutations++;
            counts.added += r.addedNodes.length; counts.removed += r.removedNodes.length;
            if (tree.contains(r.target)) {
              counts.treeMutations++;
              counts.treeAdded += r.addedNodes.length; counts.treeRemoved += r.removedNodes.length;
            }
          }
        });
        try {
          observer.observe(el, { subtree: true, attributes: true, childList: true, characterData: true });
          active = true;
          tree.querySelector('.settings-transfer-leaf input:not(:disabled)').click();
          await new Promise(resolve => setTimeout(resolve, 0));
          active = false;
          observer.disconnect();
          const assertSame = before.every((node, index) => node === tree.querySelectorAll('*')[index]);
          counts.identicalTree = assertSame;
          const originalFrame = window.requestAnimationFrame;
          window.requestAnimationFrame = function (fn) {
            counts.frames++;
            if (/settings-transfer/.test(new Error().stack)) counts.transferFrames++;
            return originalFrame.call(this, fn);
          };
          try { await new Promise(resolve => setTimeout(resolve, 650)); }
          finally { window.requestAnimationFrame = originalFrame; }
        } finally { active = false; observer.disconnect(); originals.reverse().forEach(restore => restore()); }
        return counts;
      });
      console.log('PERFORMANCE ' + JSON.stringify({ platform: os.platform() + '/' + os.arch(), node: process.version, chromium: browser.version(), ...metrics }));
      assert.equal(metrics.treeAdded, 0);
      assert.equal(metrics.treeRemoved, 0);
      assert.equal(metrics.identicalTree, true);
      assert.ok(metrics.treeMutations <= 3, JSON.stringify(metrics));
      assert.equal(metrics.layoutReads, 0);
      assert.equal(metrics.transferFrames, 0);
      assert.equal(metrics.frames, 0, 'settled settings frame must not schedule recurring frames');
      await bounded(dialog);
      await capture('dialog-light');
      const light = await dialog.evaluate(el => getComputedStyle(el).backgroundColor);
      await theme('dark');
      await until(async () => await dialog.evaluate(el => getComputedStyle(el).backgroundColor) !== light, 'production dark tokens');
      const dark = await dialog.evaluate(el => getComputedStyle(el).backgroundColor);
      assert.notEqual(light, dark, 'actual production dark tokens');
      await capture('dialog-dark');
      await theme('light');
      await page.setViewportSize({ width: 420, height: 900 });
      await bounded(dialog);
      await capture('dialog-narrow');
      await close();
      assert.equal(await header('export').evaluate(el => el === document.activeElement), true);
      await bounded(frame.locator('.shd-top'));
      await open('import');
      assert.equal(await primary().isDisabled(), true);
      await close(false);
      assert.equal(await header('import').evaluate(el => el === document.activeElement), true);
      await page.setViewportSize({ width: 1280, height: 1100 });
    });

    await run('selective ZIP download/upload, stale scalar conflict and both-scope refresh', async () => {
      await page.setViewportSize({ width: 1280, height: 1100 });
      await graph();
      await open();
      const keys = ['workflow.lang', 'workflow.profile', 'agent.tier_routing', 'agents.tier', 'agents.model_aliases'];
      await chooseOnly(keys);
      const ids = await download('roundtrip');
      assert.equal(ids.length, 5);
      await close();
      await open('import');
      let snapshot = await upload('roundtrip');
      assert.equal(snapshot.rows.length, 5);
      assert.ok(snapshot.rows.every(r => r.status === 'unchanged'), JSON.stringify(snapshot.rows));
      assert.match(await leaf('workflow.lang').locator('.settings-transfer-row-status').textContent(), /Already matches/);
      snapshot = await target('project');
      assert.equal(snapshot.rows.find(r => r.key === 'workflow.lang').status, 'changed');
      await leaf('workflow.lang').locator('summary').click();
      assert.deepEqual(await leaf('workflow.lang').locator('pre').allTextContents(), ['Korean', 'English']);
      for (const key of ['agents.tier', 'agents.model_aliases']) {
        assert.match(await leaf(key).locator('.settings-transfer-warning').textContent(), /local provider is missing/);
      }
      await check('workflow.profile').uncheck();
      assert.equal(await primary().isDisabled(), true, 'changed selection invalidates preview');
      await preview();
      const before = configBytes();
      const scalar = await page.request.post(origin + '/api/config/set', {
        headers: { Origin: origin }, data: { scope: 'project', target: wsID, context: { worktree: wtID }, key: 'workflow.lang', selectors: {}, value: 'Japanese' },
      });
      assert.equal(scalar.status(), 200, await scalar.text());
      const body = await apply({ expected: 409 });
      assert.match(await status().textContent(), /ZIP and selection are retained/);
      assert.equal(await dialog.locator('.settings-transfer-filename').textContent(), 'roundtrip.zip');
      assert.equal(await check('workflow.profile').isChecked(), false);
      assert.equal(await check('workflow.lang').isChecked(), true);
      assert.equal(await primary().isDisabled(), true);
      assert.equal(fs.readFileSync(globalPath, 'utf8'), before[0]);
      assert.equal(readConfig('project').overrides['workflow.lang'], 'Japanese');
      await preview();
      const fresh = await apply();
      assert.equal(fresh.bundle, body.bundle, 'retry reuses exact uploaded ZIP');
      assert.deepEqual(fresh.selection, body.selection);
      assert.notEqual(fresh.revision, body.revision);
      assert.equal(readConfig('project').overrides['workflow.lang'], 'English');
      assert.equal(readConfig('project').overrides['workflow.profile.codex'], 'direct', 'unchecked preserved');
      assert.equal(readConfig('project').overrides['preference.keep'], 'unchanged', 'absent record preserved');
      assert.deepEqual(readConfig('project').structured_overrides['agent.tier_routing'], readConfig('global').structured_overrides['agent.tier_routing']);
      assert.equal(readConfig('project').structured_overrides['agent.tier_routing'].nodes.review.large, 'portable:large', 'raw relative target preserved');
      assert.equal(readConfig('project').agents.tiers.small.provider, 'local/missing');
      assert.equal(readConfig('project').agents.model_aliases.large.werk.model, 'raw-alias');
      await close();
      await graph('global');
      assert.equal(await card.locator('[data-tier-shadowed]').count(), 1);
      await graph('project');
      assert.equal(await card.locator('.scope-badge').first().getAttribute('data-state'), 'override');
      assert.ok(await card.locator('[data-node=global-only]').count());
    });

    await run('policy skips, fixed provider warnings, text-only values, empty/deselected imports', async () => {
      await open('import');
      let snapshot = await upload('policy');
      snapshot = await target('project');
      const expected = { 'unknown.key': 'unknown_key', 'agent.werk_endpoints': 'excluded',
        'workflow.profile': 'unsafe_value', 'agent.tier_aliases': 'global_only', 'agent.tier_routing': 'project_bundle' };
      for (const [key, statusCode] of Object.entries(expected)) {
        const row = snapshot.rows.find(r => r.key === key);
        assert.equal(row.status, statusCode, key);
        assert.equal(row.applicable, false);
        assert.equal(await check(key).isDisabled(), true);
        assert.equal(await check(key).isChecked(), false);
      }
      assert.match(await leaf('agent.tier_routing').textContent(), /Define named and multi-slot bundles in Global/);
      assert.match(await leaf('agent.tier_aliases').textContent(), /requires a Global target/);
      assert.doesNotMatch(JSON.stringify(snapshot), /NEVER_(UNKNOWN|ENDPOINT|UNSAFE)_SECRET/);
      assert.doesNotMatch(await dialog.textContent(), /NEVER_(UNKNOWN|ENDPOINT|UNSAFE)_SECRET/);
      for (const key of ['agents.tier', 'agents.model_aliases']) {
        assert.equal(snapshot.rows.find(r => r.key === key).warnings.includes('missing_provider'), true);
        assert.match(await leaf(key).textContent(), /local provider is missing/);
      }
      assert.equal(snapshot.rows.find(r => r.key === 'preference.keep').status, 'unchanged');
      await leaf('workflow.lang').locator('summary').click();
      assert.match(await leaf('workflow.lang').locator('pre').last().textContent(), /^<img src=x onerror=/);
      assert.equal(await dialog.locator('img').count(), 0);
      assert.equal(await dialog.evaluate(() => window.transferInjected), undefined);
      const before = configBytes();
      const mutationCount = () => network.filter(r => r.method === 'POST' && /\/(set|reset|apply)$/.test(r.path)).length;
      const writes = mutationCount();
      await chooseOnly([]);
      await preview();
      assert.equal(await primary().isDisabled(), true);
      await primary().evaluate(el => el.click());
      await page.waitForTimeout(150);
      assert.equal(mutationCount(), writes);
      assert.deepEqual(configBytes(), before);
      await upload('empty');
      assert.equal(await primary().isDisabled(), true);
      assert.equal(await dialog.locator('.settings-transfer-leaf').count(), 0);
      await primary().evaluate(el => el.click());
      assert.equal(mutationCount(), writes);
      snapshot = await upload('missing-reference');
      assert.equal(snapshot.rows[0].status, 'project_bundle');
      assert.equal(await check('agent.tier_routing').isDisabled(), true);
    });

    await run('toolbar same dialog, category defaults retained on mode switch, Project bare strip', async () => {
      // The prior roundtrip deliberately replaced Project routing; restore a
      // supported Project-only bare map through the real authenticated writer.
      const view = await (await page.request.get(`${origin}/api/config/tier-routing?scope=project&target=${encodeURIComponent(wsID)}&worktree=${encodeURIComponent(wtID)}&harness=claude`)).json();
      const routing = { ...view.stored, bare: { large: 'codex.large' } };
      const set = await page.request.post(origin + '/api/config/set', { headers: { Origin: origin },
        data: { scope: 'project', target: wsID, context: { worktree: wtID }, key: 'agent.tier_routing', selectors: {}, revision: view.revision, value: routing } });
      assert.equal(set.status(), 200, await set.text());
      await graph('project');
      await capture('header-toolbar', frame.locator('[data-settings-view]'));
      await open('export', true);
      const categories = await dialog.locator('.settings-transfer-category').evaluateAll(groups => groups.map(g => ({
        name: g.querySelector('.settings-transfer-category-bar label').textContent.trim(),
        keys: [...g.querySelectorAll('code')].map(n => n.textContent),
        checks: [...g.querySelectorAll('.settings-transfer-leaf input')].map(n => n.checked),
      })));
      for (const category of categories) {
        const selected = category.keys.some(key => key.startsWith('agent.tier_') || key.startsWith('agents.tier') || key.startsWith('agents.model_aliases'));
        assert.ok(category.checks.every(value => value === selected), JSON.stringify(category));
      }
      await chooseOnly(['agent.tier_routing'], 'project');
      await download('project');
      await selects().nth(0).selectOption('import');
      await settled();
      const snapshot = await upload('roundtrip');
      for (const row of snapshot.rows) {
        assert.equal(await check(row.key).isChecked(), ['agent.tier_routing', 'agents.tier', 'agents.model_aliases'].includes(row.key),
          'toolbar filter retained for ' + row.key);
      }
      await upload('project');
      const global = await target('global');
      assert.deepEqual(global.rows[0].warnings, ['bare_stripped']);
      assert.match(await leaf('agent.tier_routing', 'project').textContent(), /Other routing content is retained/);
      assert.equal(global.rows[0].value.bare, undefined);
      await apply();
      assert.equal(readConfig('global').structured_overrides['agent.tier_routing'].bare, undefined);
      assert.deepEqual(readConfig('global').structured_overrides['agent.tier_routing'].nodes, routing.nodes);
      assert.deepEqual(readConfig('project').structured_overrides['agent.tier_routing'].bare, { large: 'codex.large' });
      await close();
      await card.locator('.gscroll').waitFor(); // init has rendered the loaded graph and toolbar.
      assert.equal(await card.locator('[data-tier-transfer]').evaluate(el => el === document.activeElement), true, 'focus replacement toolbar after remount');
    });

    await run('Global import refreshes inherited Project graph without creating a Project record', async () => {
      const project = await (await page.request.get(`${origin}/api/config/tier-routing?scope=project&target=${encodeURIComponent(wsID)}&worktree=${encodeURIComponent(wtID)}&harness=claude`)).json();
      const reset = await page.request.post(origin + '/api/config/reset', { headers: { Origin: origin },
        data: { scope: 'project', target: wsID, context: { worktree: wtID }, key: 'agent.tier_routing', selectors: {}, revision: project.revision } });
      assert.equal(reset.status(), 200, await reset.text());
      await graph('project');
      await open('export', true);
      await selects().nth(0).selectOption('import');
      await settled();
      await upload('relative');
      await target('global');
      await apply();
      await close();
      await card.locator('.gscroll').waitFor(); // init has rendered the loaded graph and toolbar.
      assert.equal(await card.locator('[data-tier-transfer]').evaluate(el => el === document.activeElement), true);
      await graph('project');
      assert.equal(await card.locator('[data-tier-scope-ident=project]').count(), 1);
      assert.equal(await card.locator('.scope-badge').count(), 0);
      assert.equal(readConfig('project').structured_overrides?.['agent.tier_routing'], undefined);
      const inherited = await (await page.request.get(`${origin}/api/config/tier-routing?scope=project&target=${encodeURIComponent(wsID)}&worktree=${encodeURIComponent(wtID)}&harness=claude`)).json();
      assert.equal(inherited.inherits, true);
      await graph('global');
      assert.equal(await card.locator('[data-tier-shadowed]').count(), 0);
    });

    await run('rejected replacement ZIP clears the previous preview tree', async () => {
      await open('import');
      await upload('relative');
      assert.ok(await dialog.locator('.settings-transfer-leaf').count());
      const writes = network.filter(r => r.path.endsWith('/transfer/apply')).length;
      const response = reply('preview');
      await dialog.locator('input[type=file]').setInputFiles({
        name: 'corrupt.zip', mimeType: 'application/zip', buffer: Buffer.from('invalid ZIP bytes'),
      });
      assert.equal((await response).status(), 400);
      await settled();
      assert.equal(await dialog.locator('.settings-transfer-leaf').count(), 0, 'old rows cannot represent a rejected ZIP');
      assert.equal(await primary().isDisabled(), true);
      assert.match(await dialog.locator('footer').textContent(), /0 selected/);
      assert.equal(network.filter(r => r.path.endsWith('/transfer/apply')).length, writes);
    });

    for (const kind of ['toggle', 'choice']) {
      await run('unsaved general ' + kind + ' survives transfer refresh', async () => {
        let control, active, attribute;
        if (kind === 'toggle') {
          await graph('global');
          control = frame.locator('[data-config-key="agent.tier_routing_expose"] .tg');
          active = control;
          attribute = 'aria-checked';
          await active.click();
        } else {
          await frame.locator('[data-settings-section=workflow]').click();
          control = frame.locator('[data-config-key="workflow.whiteboard_log_emoji"] .settings-choice').first();
          active = control.locator('button[aria-pressed=false]').first();
          attribute = 'aria-pressed';
          await active.click();
          active = control.locator('button[aria-pressed=true]');
        }
        const expected = await active.getAttribute(attribute);
        const row = control.locator('xpath=ancestor::article');
        assert.equal(await row.locator('.save-btn').isEnabled(), true);
        const node = await control.elementHandle();
        await open('import');
        await upload('relative');
        await target('global');
        const start = network.length;
        const [response] = await Promise.all([reply('apply'), primary().click()]);
        assert.equal(response.status(), 200);
        await settled();
        assert.match(await status().textContent(), /unsaved editor draft was preserved/);
        assert.equal(await node.evaluate(el => el.isConnected), true);
        assert.equal(await active.getAttribute(attribute), expected);
        assert.equal(await row.locator('.save-btn').isEnabled(), true);
        assert.equal(network.slice(start).filter(r => r.path.endsWith('/transfer/apply')).length, 1);
        for (const scope of ['global', 'project']) assert.ok(network.slice(start).some(r =>
          r.path === '/api/config/snapshot' && r.scope === scope && r.method === 'GET'));
        await close();
      });
    }

    await run('dirty graph draft survives successful import with visible conflict', async () => {
      await graph('global');
      await card.locator('[data-node=review]').click();
      const route = card.locator('[data-tier-inspector] .prow select').first();
      await route.selectOption('harness:claude');
      await card.locator('.dock .dirty.on').waitFor();
      await card.locator('[data-tier-inspector] .close').click();
      await open('import');
      await upload('relative');
      await target('global');
      await apply({ conflict: true });
      assert.equal(await card.locator('.dock .dirty.on').count(), 1);
      assert.match(await frame.locator('[data-settings-transfer-notice]').textContent(), /unsaved editor draft was preserved/);
      assert.deepEqual(readConfig('global').structured_overrides['agent.tier_routing'], JSON.parse(relativeJSON));
      await close();
      await card.locator('.tr-discard').click();
      await card.locator('.dock .dirty.on').waitFor({ state: 'hidden' });
    });

    await run('unfinished graph inspector survives successful import with visible conflict', async () => {
      await graph('global');
      await card.locator('.tr-add-group').click();
      const input = card.locator('.grp-form input');
      await input.fill('unfinished-transfer-draft');
      await open('export', true);
      assert.equal(await input.count(), 1, 'opening transfer keeps the unfinished inspector');
      assert.equal(await input.inputValue(), 'unfinished-transfer-draft');
      await selects().nth(0).selectOption('import');
      await settled();
      await upload('relative');
      await target('global');
      assert.equal(await input.inputValue(), 'unfinished-transfer-draft', 'dialog controls keep the inspector draft');
      await apply({ conflict: true });
      assert.equal(await input.inputValue(), 'unfinished-transfer-draft');
      assert.match(await frame.locator('[data-settings-transfer-notice]').textContent(), /unsaved editor draft was preserved/);
      assert.deepEqual(readConfig('global').structured_overrides['agent.tier_routing'], JSON.parse(relativeJSON));
      assert.deepEqual(readConfig('global').future, { preserved: true });
      await close();
      assert.equal(await input.inputValue(), 'unfinished-transfer-draft', 'native Escape closes only transfer');
      await card.locator('.gscroll').waitFor(); // init has rendered the loaded graph and toolbar.
      assert.equal(await card.locator('[data-tier-transfer]').evaluate(el => el === document.activeElement), true);
    });
    assert.deepEqual(errors, [], 'browser page errors');
    assert.deepEqual(failures, []);
    console.log('settings transfer UI cases passed');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exit(1); });
