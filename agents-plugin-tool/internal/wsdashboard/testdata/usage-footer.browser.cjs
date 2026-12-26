// Source-only, fake-data LOOK check of the bottom-right global status bar plan
// usage handle (#shell-bottom #slot-bot-right .usage-toggle). No daemon, build,
// credentials or network.
// WS_PLAYWRIGHT_MODULE=/absolute/path/to/playwright node <this-file> <mockup.html> <shots-dir>
// The mockup is the approved single-bar meter (rev2, separate burn row); extract
// its three files into one directory and pass that index.html:
//   git show 61659f2b6c:ai-docs/assets/mockups/261226/quota-footer-single-bar-meter/{index.html,styles.css,app.js}
// Its bottom-bar handle is captured beside each implementation shot.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [mockup, output] = process.argv.slice(2);
assert.ok(mockup && output, 'pass the approved mockup HTML and output directory');
const { readAssetSource } = require('./asset-source.cjs');
const css = [
  readAssetSource('wswhiteboard', 'page.css'),
  readAssetSource('wsdashboard', 'dashboard.css'),
  readAssetSource('wsdashboard', 'dashboard-ide-shell.css'),
  readAssetSource('wsdashboard', 'usage.css'),
].join('\n');
const scripts = ['ws-input.js', 'rail.js', 'usage.js', 'dashboard.js'].map(p => readAssetSource('wsdashboard', p));
const enTable = JSON.parse(fs.readFileSync(path.join(__dirname, '..', '..', 'wsi18n', 'tables', 'en.json'), 'utf8'));
const at = Date.UTC(2026, 10, 15);
// Mockup scenario shown beside each variant.
const SCENARIO = { normal: 'calm', over: 'over', stale: 'edge', weekly: 'shot' };
function entries(variant) {
  const observed = variant === 'stale' ? at - 42 * 60000 : at;
  const w = (kind, percent, elapsed, asOf) => ({
    kind, percent, asOf, resetsAt: asOf + (1 - elapsed) * (kind === 'five_hour' ? 5 * 3600000 : 7 * 86400000),
    ...(kind === 'five_hour' ? { hourlyBurnPct: 24, hourlyBurnWindowMs: 3600000 } : { dailyBurnPct: 8, dailyBurnWindowMs: 6 * 3600000 }),
  });
  const gpt = { harness: 'codex', source: 'via Pi', windows: [w('seven_day', 38, .45, at)] };
  if (variant === 'weekly') return [gpt];
  return [{ harness: 'claude', source: 'Claude push', windows: [w('five_hour', variant === 'over' ? 64 : 20, 1 / 3, observed), w('seven_day', 53, .66, observed)] }, gpt];
}
(async () => {
  fs.mkdirSync(output, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['dark', 'light']) for (const width of [1280, 360]) {
      const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: theme, serviceWorkers: 'block' });
      const requests = [];
      await context.route(/^https?:/, route => { requests.push(route.request().url()); return route.abort(); });
      const reference = await context.newPage();
      await reference.goto(pathToFileURL(path.resolve(mockup)).href);
      await reference.locator(`.seg[data-key="theme"] button[data-v="${theme}"]`).click();
      for (const variant of ['normal', 'over', 'stale', 'weekly']) {
        const page = await context.newPage(), errors = [];
        page.on('pageerror', e => errors.push(e.message));
        await page.setContent(`<!doctype html><html data-theme="${theme}" data-mode="index" data-shell><head><style>${css}</style><style>
          body { margin: 0; padding: 10px; }
          .rail { position: static !important; transform: none !important; visibility: visible !important; width: 280px !important; max-width: 100%; height: auto !important; }
        </style></head><body><div class="dwrap"><div class="top"></div></div><aside class="rail" id="rail"><div id="r-rail"></div></aside><footer class="shell-bottom" id="shell-bottom" role="contentinfo"><div class="bot-left" id="slot-bot-left"></div><div class="bot-center" id="slot-bot-center"><span class="talert" id="talert" hidden></span></div><div class="bot-right" id="slot-bot-right"><button class="usage-toggle" type="button" aria-label="Plan usage" aria-expanded="false"></button></div></footer><button id="outside" style="position:fixed;top:10px;left:10px">Outside</button></body></html>`);
        await page.evaluate(({ at, entries, enTable }) => {
          Date.now = () => at;
          window.WsTextFile = Object.fromEntries([
          'isValidTextAttachmentName', 'textAttachmentBaseName', 'cleanTextFileName',
          'countTextFileLines', 'decodeUtf8PrefixTrimmed', 'decodeUtf8Fatal',
          'parseTextBlocks', 'stripTextBlocks', 'planSendTextBudget', 'skipTextFile'
        ].map(name => [name, () => { throw new Error('Unexpected textfile call: ' + name); }]));
        window.wsI18n = { lang: 'en', t: enTable }; window.wsTn = key => key;
          window.wsT = (key, ...args) => (enTable[key] || key).replace(/\{(\d+)\}/g, (m, i) => i < args.length ? String(args[i]) : m);
          // Disable the stream transport; only usage fetches may occur, and
          // these resolve locally. Load the real dashboard event handlers.
          window.WebSocket = undefined;
          window.fetch = url => {
            // The dashboard also reads its settings snapshot at start; this fixture has none.
            if (String(url).startsWith('/api/config/snapshot')) return Promise.resolve(new Response('{}', { status: 404 }));
            if (!String(url).startsWith('/rail/usage')) throw new Error('Unexpected fixture fetch: ' + url);
            return Promise.resolve({ ok: true, json: () => Promise.resolve({ entries, warnPercent: 80, critPercent: 95 }) });
          };
        }, { at, entries: entries(variant), enTable });
        for (const content of scripts) await page.addScriptTag({ content });
        assert.deepEqual(errors, [], `${theme}/${width}/${variant}: initialization`);
        const meters = page.locator('.usage-toggle .usage-meter');
        await meters.first().waitFor({ state: 'attached' });
        const kinds = variant === 'weekly' ? ['seven_day'] : ['five_hour', 'seven_day', 'seven_day'];
        const states = await meters.evaluateAll(els => els.map(e => ({
          kind: e.dataset.kind, tag: e.querySelector('.usage-wtag').textContent, title: e.title, aria: e.getAttribute('aria-label'),
          stale: e.classList.contains('usage-stale'), fill: e.querySelector('.qm-fill').style.getPropertyValue('--w'),
          hatch: !!e.querySelector('.qm-hatch'), pace: !!e.querySelector('.qm-tri'), safe: !!e.querySelector('.qm-up'),
          burn: e.querySelector('.qm-burn') ? e.querySelector('.qm-burn').className : null,
        })));
        assert.deepEqual(states.map(s => s.kind), kinds);
        assert.equal(await page.locator('.usage-toggle .usage-number').count(), 0, 'quota windows show no inline numbers');
        assert.equal(await page.locator('.usage-clock').count(), variant === 'stale' ? 1 : 0);
        for (const s of states) {
          assert.equal(s.title, s.aria);
          assert.equal(s.tag, enTable[s.kind === 'five_hour' ? 'js.usage.key5h' : 'js.usage.keyweekly']);
          assert.ok(s.pace && s.safe, `${theme}/${width}/${variant}: both cursors drawn ${JSON.stringify(s)}`);
        }
        const first = states[0], codex = states.at(-1);
        assert.equal(codex.fill, '21px'); // 38% of 56px
        assert.ok(codex.title.includes(': 38%; ') && codex.title.includes('\u22127%') && codex.title.includes('8.0%/d'), codex.title);
        assert.deepEqual([codex.stale, codex.hatch, codex.burn], [false, false, 'qm-burn under']);
        if (variant === 'stale') {
          assert.deepEqual(states.map(s => s.stale), [true, true, false]);
          assert.deepEqual(states.map(s => s.fill), ['11px', '30px', '21px'], 'stale meters keep their last usage');
          assert.deepEqual(states.slice(0, 2).map(s => s.burn), [null, null], 'stale meters drop the burn strip');
          assert.ok(first.title.includes('20%') && states[1].title.includes('53%'), first.title);
        } else if (variant !== 'weekly') {
          const over = variant === 'over';
          assert.equal(first.fill, over ? '36px' : '11px');
          assert.ok(first.title.includes(over ? '+31%' : '\u221213%') && first.title.includes('24.0%/h'), first.title);
          assert.deepEqual([first.hatch, first.burn], [over, over ? 'qm-burn over' : 'qm-burn under']);
        }
        // Single-line pill inside the 26px bottom status bar; at 360px compact mode (.bu) shows .usage-mini.
        const handle = await page.locator('.usage-toggle').boundingBox();
        assert.ok(handle.height <= 26 && handle.height >= 18, `${theme}/${width}/${variant}: compact bottom-bar handle (${handle.height}px)`);
        const isCompact = await page.locator('#shell-bottom').evaluate(el => el.classList.contains('bu'));
        if (isCompact) {
          assert.equal(await page.locator('.usage-mini').isVisible(), true, `${theme}/${width}/${variant}: compact .usage-mini visible`);
          assert.ok(handle.width <= 26, `${theme}/${width}/${variant}: compact width (${handle.width}px)`);
        } else {
          const clear = await page.evaluate(() => [...document.querySelectorAll('.usage-harness')].every(h => {
            const left = h.querySelector('.usage-meter').getBoundingClientRect().left, c = h.querySelector('.usage-clock');
            return h.querySelector('.usage-mark').getBoundingClientRect().right <= left && (!c || c.getBoundingClientRect().right <= left);
          }));
          assert.ok(clear, `${theme}/${width}/${variant}: marks clear of the meters`);
          // The approved integer-px stack, measured from the 26px bar's top edge.
          const stack = await page.evaluate(() => {
            const top = document.getElementById('shell-bottom').getBoundingClientRect().top;
            const y = (m, sel) => { const e = m.querySelector(sel); if (!e) return null; const r = e.getBoundingClientRect(); return [r.top - top, r.bottom - top]; };
            return [...document.querySelectorAll('.usage-toggle .usage-meter')].map(m => ({ pace: y(m, '.qm-tri'), bar: y(m, '.qm-track'), burn: y(m, '.qm-burn'), safe: y(m, '.qm-up') }));
          });
          for (const [i, m] of stack.entries()) {
            assert.deepEqual(m, { pace: [4, 8], bar: [8, 15], burn: states[i].burn ? [16, 19] : null, safe: [19, 23] }, `${theme}/${width}/${variant}: meter ${i} stack`);
          }
        }
        const prefix = `${theme}-${width}-${variant}`;
        await reference.locator(`#presets button[data-v="${SCENARIO[variant]}"]`).click();
        const expected = await reference.locator('#sim-after .usage-toggle').screenshot({ path: path.join(output, `${prefix}-mockup.png`) });
        const actual = await page.locator('.usage-toggle').screenshot({ path: path.join(output, `${prefix}-actual.png`) });
        const comparison = await context.newPage();
        await comparison.setViewportSize({ width: 720, height: 130 });
        await comparison.setContent(`<body style="margin:0;background:${theme === 'dark' ? '#141518' : '#fff'};color:${theme === 'dark' ? '#e7e7e4' : '#222'};font:12px system-ui"><div style="display:grid;gap:12px;padding:10px"><div>Approved (rev2, ${SCENARIO[variant]})<br><img src="data:image/png;base64,${expected.toString('base64')}"></div><div>Implementation<br><img src="data:image/png;base64,${actual.toString('base64')}"></div></div></body>`);
        await comparison.screenshot({ path: path.join(output, `${prefix}-comparison.png`) });
        await comparison.close();
        // These are the production dashboard.js open, Escape, outside-click,
        // close-button, aria-expanded and focus-restoration paths, not mocks.
        const button = page.locator('.usage-toggle'), dialog = page.locator('.usage-pop');
        await button.focus(); await page.keyboard.press('Enter');
        await dialog.waitFor({ state: 'visible' });
        const popBox = await dialog.boundingBox();
        const barBox = await page.locator('#shell-bottom').boundingBox();
        assert.ok(Math.abs(popBox.width - Math.min(1000, width - 16)) <= 1);
        assert.ok(Math.abs(popBox.height - 620) <= 1);
        assert.ok(popBox && barBox && popBox.y >= 0 && popBox.y + popBox.height <= barBox.y + 1, `${theme}/${width}/${variant}: usage popover opens upward above bottom bar`);
        assert.equal(await button.getAttribute('aria-expanded'), 'true');
        assert.ok((await dialog.textContent()).includes(variant === 'weekly' ? 'Codex' : 'Claude')); // harness names, never the source
        if (variant === 'stale') {
          const staleCells = dialog.locator('.up-nc.is-stale');
          assert.equal(await staleCells.count(), 2);
          assert.equal(await dialog.locator('.up-nc-clk').count(), 2);
          assert.equal(await dialog.locator('.up-sync').getAttribute('data-tone'), 'warn');
        }
        await page.keyboard.press('Escape'); await dialog.waitFor({ state: 'hidden' });
        assert.equal(await button.getAttribute('aria-expanded'), 'false');
        assert.equal(await button.evaluate(e => e === document.activeElement), true);
        await button.click(); await dialog.waitFor({ state: 'visible' });
        await page.locator('#outside').click(); await dialog.waitFor({ state: 'hidden' });
        assert.equal(await button.getAttribute('aria-expanded'), 'false');
        await button.click(); await dialog.waitFor({ state: 'visible' });
        await page.locator('.usage-pop .usage-close').click();
        await dialog.waitFor({ state: 'hidden' });
        assert.equal(await button.evaluate(e => e === document.activeElement), true);
        assert.deepEqual(errors, []);
        console.log(`${prefix}: geometry, state, keyboard, Escape and outside-click passed`);
        await page.close();
      }
      assert.deepEqual(requests, [], 'no network requests');
      await context.close();
    }
    console.log('Usage handle checks passed; inspect comparison PNGs in ' + path.resolve(output));
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
