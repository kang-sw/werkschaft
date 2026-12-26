const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const key = 'ws_dashboard_fonts';
const areas = ['ui','chat','code','term','messenger'];
const shared = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/page.css'), 'utf8');
const stack = name => shared.match(new RegExp(name + ':\\s*([^;]+);'))[1].trim();
(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    const context = await browser.newContext({viewport:{width:1680,height:1000},locale:'en-US',reducedMotion:'reduce'});
    // Capture real xterm instances without changing its implementation.
    await context.addInitScript(() => {
      let ctor;
      Object.defineProperty(window, 'Terminal', {
        configurable:true, get:() => ctor,
        set(value) {
          ctor = class extends value {
            constructor(opts) { super(opts); (window.__appearanceTerms ||= []).push(this); this.__atlasClears = 0; }
            clearTextureAtlas() { this.__atlasClears++; return super.clearTextureAtlas(); }
          };
        }
      });
      window.__appearanceMessages = [];
      window.__fontStorageEvents = 0;
      window.addEventListener('message', e => {
        if (e.data?.wsShell === 'appearance') window.__appearanceMessages.push(e.data);
      });
      window.addEventListener('storage', e => { if (e.key === 'ws_dashboard_fonts' && e.isTrusted) window.__fontStorageEvents++; });
    });
    await context.route('**/appearance-writer', route => route.fulfill({contentType:'text/html',body:'<!doctype html><title>Font writer</title>'}));
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.goto(base + '/s/livesession');
    const session = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await session.locator('#ctext').waitFor({state:'attached'});
    // The conversation gallery's + launcher opens the terminal on its own page.
    await session.locator('#conv-tab-add').click();
    await session.locator('#conv-plus .gl-card[data-launch="term"]').click();
    await session.waitForFunction(() => window.__appearanceTerms?.length > 0);
    await session.locator('#conv-sys-group [data-tab-id="main"]').click();
    await page.waitForFunction(() => window.WsCompanionMessenger?.isMounted());
    await page.evaluate(() => window.WsCompanionMessenger.open());
    await page.locator('iframe.ws-cm-frame').waitFor();
    const brain = await (await page.locator('iframe.ws-cm-frame').elementHandle()).contentFrame();
    await brain.locator('.bub').first().waitFor();
    await brain.locator('#ctext').waitFor({state:'attached'});

    const docEl = session.locator('iframe.doc-frame').first();
    await docEl.waitFor({state:'attached'});
    const view = await (await docEl.elementHandle()).contentFrame();
    await view.waitForFunction(() => document.body?.textContent.includes('View document sample'));
    // A real tool typography selector probes the same cascade even with no active tool.
    await session.evaluate(() => {
      const row = document.createElement('div');
      row.className = 'au-tools';
      const tool = document.createElement('span');
      tool.className = 'au-tool'; tool.textContent = 'Read fixture';
      row.append(tool); document.querySelector('.convo').append(row);
    });
    await page.locator('a.settings-page-link').first().evaluate(a => a.click());
    await page.locator('#workflow-settings-card > iframe').waitFor();
    const settings = await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame();
    // Settings opens on the row-less account section by default.
    await settings.locator('[data-settings-section=workflow]').click();
    await settings.locator('.krow').first().waitFor();
    const writer = await context.newPage();
    await writer.goto(base + '/appearance-writer');
    const write = async value => writer.evaluate(({key,value}) => {
      if (value === null) localStorage.removeItem(key);
      else localStorage.setItem(key,value);
    }, {key,value: typeof value === 'object' && value !== null ? JSON.stringify(value) : value});
    const font = (frame, selector) => frame.locator(selector).first().evaluate(e => getComputedStyle(e).fontFamily);
    const normalized = async text => page.evaluate(text => { const s = document.createElement('span'); s.style.fontFamily = text; return s.style.fontFamily; }, text);
    const sans = await normalized(stack('--wb-sans')), mono = await normalized(stack('--wb-mono'));
    const samples = [
      [page,'body','ui'], [page,'.rail .rs','ui'], [session,'#ctext','ui'],
      [settings,'.krow','ui'], [session,'.au-tools .au-tool','code'],
      [session,'.convo','chat'], [session,'.convo code','code'],
      // Brain mode owns its composer in the iframe; #ctext below covers it.
      [page,'.ws-cm-popup','messenger'],
      [brain,'.bub','messenger'], [brain,'#ctext','messenger']
    ];
    // The shared compact composer may upgrade its textarea to a contenteditable editor; sample it too.
    if (await page.locator('.ws-cm-popup .ws-cm-cc .cc-well .wsc-editor').count()) samples.push([page,'.ws-cm-popup .ws-cm-cc .cc-well .wsc-editor','messenger']);
    const hostMessenger = samples.filter(([frame,,area]) => frame === page && area === 'messenger').map(([,selector]) => selector);
    for (const [frame, selector, area] of samples) assert.equal(await font(frame,selector), area === 'code' ? mono : sans, 'default '+selector);
    assert.equal(await session.evaluate(() => window.__appearanceTerms[0].options.fontFamily), mono + ', "WsNerdSymbols"');
    const viewFonts = () => view.evaluate(areas => ({
      body:getComputedStyle(document.body).fontFamily,
      props:areas.map(a => getComputedStyle(document.documentElement).getPropertyValue('--ws-font-'+a))
    }),areas);
    const isolated = await viewFonts();
    assert.deepEqual(isolated.props, areas.map(() => ''));
    const prefs = {};
    for (const [area,value] of [['ui','serif'],['chat','cursive'],['code','fantasy'],['term','monospace'],['messenger','Arial']]) {
      prefs[area] = value;
      await write(prefs);
      for (const [frame,selector,kind] of samples) {
        const expected = prefs[kind] || (kind === 'code' ? mono : prefs.ui || sans);
        try {
          await frame.waitForFunction(({selector,expected}) => getComputedStyle(document.querySelector(selector)).fontFamily === expected,{selector,expected});
        } catch (error) {
          const actual = await frame.evaluate(({selector,areas}) => ({url:location.href, family:getComputedStyle(document.querySelector(selector)).fontFamily, inline:document.documentElement.getAttribute('style'), tokens:areas.map(a => [a,getComputedStyle(document.documentElement).getPropertyValue('--ws-font-'+a)])}),{selector,areas});
          throw new Error(JSON.stringify({prefs,selector,expected,actual}),{cause:error});
        }
      }
      const expectedTerm = (prefs.term || prefs.code || mono) + ', "WsNerdSymbols"';
      await session.waitForFunction(expected => window.__appearanceTerms[0].options.fontFamily === expected, expectedTerm);
      assert.deepEqual(await viewFonts(),isolated);
    }
    assert(await session.evaluate(() => window.__appearanceTerms[0].__atlasClears > 0));
    assert(await page.evaluate(() => window.__fontStorageEvents > 0));
    assert(await brain.evaluate(() => window.__appearanceMessages.some(m => m.fontMessenger === 'Arial')));
    // Prove the additional Brain message path independently of localStorage.
    await page.evaluate(() => document.querySelector('iframe.ws-cm-frame').contentWindow.postMessage({wsShell:'appearance',fontMessenger:'Georgia'},location.origin));
    await brain.waitForFunction(() => getComputedStyle(document.querySelector('.bub')).fontFamily === 'Georgia');
    for (const value of ['bad;value','url(font)','x'.repeat(257)]) {
      await page.evaluate(value => document.querySelector('iframe.ws-cm-frame').contentWindow.postMessage({wsShell:'appearance',fontMessenger:value},location.origin),value);
      await brain.waitForFunction(() => !document.documentElement.style.getPropertyValue('--ws-font-messenger'));
    }
    await write({...prefs,messenger:'Verdana'});
    await brain.waitForFunction(() => getComputedStyle(document.querySelector('.bub')).fontFamily === 'Verdana');
    // Host popup root and composer input/editor follow messenger (not UI 'serif') under a non-default and the default preset.
    for (const preset of ['forest','default']) {
      await page.evaluate(p => window.WsCompanionMessenger.syncMessengerTheme(p), preset);
      await page.waitForFunction(({selectors,preset}) => document.querySelector('.ws-cm-popup')?.getAttribute('data-cm-theme') === preset
        && selectors.every(s => getComputedStyle(document.querySelector(s)).fontFamily === 'Verdana'), {selectors:hostMessenger,preset});
    }
    await settings.evaluate(() => window.WsAppearanceTheme.set('light'));
    for (const frame of [page,session,settings,brain]) await frame.waitForFunction(() => document.documentElement.dataset.theme === 'light');
    await page.locator('[data-theme-set=dark]').first().evaluate(b => b.click());
    for (const frame of [page,session,settings,brain]) await frame.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
    await page.reload();
    await page.waitForFunction(() => getComputedStyle(document.body).fontFamily === 'serif');
    const restored = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await restored.waitForFunction(() => getComputedStyle(document.querySelector('.convo')).fontFamily === 'cursive');
    for (const raw of ['{',...['bad;value','URL(font)','x'.repeat(257)].map(value => JSON.stringify(Object.fromEntries(areas.map(a => [a,value]))))]) {
      await write(raw);
      await page.waitForFunction(areas => areas.every(a => !document.documentElement.style.getPropertyValue('--ws-font-'+a)),areas);
      assert.equal(await font(page,'body'),sans);
      await page.reload();
      assert.equal(await font(page,'body'),sans);
    }
    assert.deepEqual(errors,[]);
    console.log('appearance defaults, five live areas, real storage, terminal atlas, Brain message, persistence, invalid values, view isolation and theme bridge: PASS');
    await context.close();
  } finally { await browser.close(); }
})().catch(e => {console.error(e);process.exit(1);});
