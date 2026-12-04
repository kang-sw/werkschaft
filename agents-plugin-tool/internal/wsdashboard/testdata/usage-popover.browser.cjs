// End-to-end headless Chromium verification + side-by-side visual comparison of
// the unified 2-chart usage popover (Mode A + Mode B), the Group 1 multi-account
// tree (one row per account, AgY account blocks, Pi rows), 0.75s hold-to-switch,
// sessions drawer, Track 1 bottom-bar upward placement, and inactive-account
// hover preview across Dark & Light themes at desktop and viewport-clamped widths.
//
// Usage:
//   WS_PLAYWRIGHT_MODULE=/path/to/playwright node testdata/usage-popover.browser.cjs <mockup.html> <shots-dir>
// <mockup.html> is ai-docs/assets/mockups/261204/usage-popover-multi-account-rows/index.html.
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');
const { createScenarioFixture } = require('./usage-popover-fixture.cjs');

const [mockupHtml, outDir] = process.argv.slice(2);
assert.ok(mockupHtml && outDir, 'pass mockup index.html and output directory');

const css = [
  readAssetSource('wswhiteboard', 'page.css'),
  readAssetSource('wsdashboard', 'dashboard.css'),
  readAssetSource('wsdashboard', 'dashboard-ide-shell.css'),
  readAssetSource('wsdashboard', 'usage.css'),
].join('\n');
const scripts = ['ws-input.js', 'rail.js', 'usage.js', 'dashboard.js'].map(p => readAssetSource('wsdashboard', p));
const koTable = JSON.parse(fs.readFileSync(path.join(__dirname, '..', '..', 'wsi18n', 'tables', 'ko.json'), 'utf8'));
const SWITCH = '/api/account/slots/switch';

function buildHtml(theme) {
  return `<!doctype html><html data-theme="${theme}" data-mode="index" data-shell data-sysopen><head><style>${css}</style><style>
    body { margin: 0; background: var(--wb-bg); color: var(--wb-fg); min-height: 100vh; }
    .rail { position: fixed; top: 0; left: -300px; width: 260px; }
  </style></head><body>
    <div class="dwrap"><div class="top"></div></div>
    <aside class="rail" id="rail"><div id="r-rail"></div></aside>
    <footer class="shell-bottom" id="shell-bottom" role="contentinfo">
      <div class="bot-left" id="slot-bot-left"></div>
      <div class="bot-center" id="slot-bot-center"><span class="talert" id="talert" hidden></span></div>
      <div class="bot-right" id="slot-bot-right">
        <button class="usage-toggle" type="button" aria-label="플랜 사용량" aria-expanded="false"></button>
      </div>
    </footer>
    <button id="outside" style="position:fixed;top:8px;left:8px;z-index:1">Outside</button>
  </body></html>`;
}

async function mountScenarioPage(context, theme, viewportWidth, scenario, cache) {
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.setViewportSize({ width: viewportWidth, height: 900 });
  const fx = createScenarioFixture(scenario, { cache });

  await page.exposeFunction('__fixtureFetch', (url, method, rawBody) => {
    const m = (method || 'GET').toUpperCase();
    const u = String(url);
    if (m === 'GET' && u.startsWith('/rail/usage')) return { ok: true, status: 200, body: fx.usagePayload() };
    if (m === 'GET' && u === '/api/account/status') return { ok: true, status: 200, body: fx.accountStatusPayload() };
    if (m === 'POST' && u === SWITCH) return fx.switchSlot(JSON.parse(rawBody || '{}'));
    return { ok: false, status: 404, body: { error: 'unexpected ' + m + ' ' + u } };
  });

  await page.setContent(buildHtml(theme));
  await page.evaluate(({ now, koTable }) => {
    Date.now = () => now;
    window.WsTextFile = Object.fromEntries([
          'isValidTextAttachmentName', 'textAttachmentBaseName', 'cleanTextFileName',
          'countTextFileLines', 'decodeUtf8PrefixTrimmed', 'decodeUtf8Fatal',
          'parseTextBlocks', 'stripTextBlocks', 'planSendTextBudget', 'skipTextFile'
        ].map(name => [name, () => { throw new Error('Unexpected textfile call: ' + name); }]));
        window.wsI18n = { lang: 'ko', t: koTable };
    window.wsT = (key, ...args) => (koTable[key] || key).replace(/\{(\d+)\}/g, (m, i) => (i < args.length ? String(args[i]) : m));
    window.wsTn = key => key;
    window.WebSocket = undefined;
    window.__fetchLog = [];
    window.fetch = async (url, options = {}) => {
      window.__fetchLog.push({ url: String(url), method: (options.method || 'GET').toUpperCase(), body: options.body || null });
      const res = await window.__fixtureFetch(String(url), options.method || 'GET', options.body || null);
      return { ok: res.ok, status: res.status, json: async () => res.body };
    };
  }, { now: fx.now, koTable });
  for (const content of scripts) await page.addScriptTag({ content });
  assert.deepEqual(errors, [], 'fixture initialization');
  await page.locator('.usage-toggle .usage-harness').first().waitFor({ state: 'attached' });
  return { page, errors };
}

async function openPopover(page) {
  await page.locator('.usage-toggle').click();
  const pop = page.locator('.usage-pop');
  await pop.waitFor({ state: 'visible' });
  await pop.locator('.up-csvg').first().waitFor({ state: 'visible' });
  await pop.locator('.up-grp1 .up-rows').waitFor({ state: 'visible' });
  return pop;
}

const switchPosts = page => page.evaluate(url => window.__fetchLog.filter(x => x.url === url).map(x => JSON.parse(x.body)), SWITCH);

// Press the primary button on a hold target and wait until the controller reports holding.
async function pressOn(page, target) {
  await target.scrollIntoViewIfNeeded();
  const box = await target.boundingBox();
  assert.ok(box, 'hold target has a box');
  await page.mouse.move(box.x + box.width * 0.6, box.y + Math.min(11, box.height / 2));
  await page.mouse.down();
  await page.waitForFunction(() => !!document.querySelector('.usage-pop [data-hold-state="holding"]'));
}

// Force the single-column (col2 hidden) layout the popover takes when Group 1 is alone.
const forceSplit = (pop, n) => pop.evaluate((el, n) => {
  const col2 = el.querySelector('.up-col2');
  if (col2) col2.hidden = n === 1;
  el.querySelector('.up-bottom-split').setAttribute('data-split', String(n));
}, n);

// Zero clipping: every account name and every 5H/7D reset label in Group 1 fits its box.
const measureClipping = pop => pop.evaluate(el => {
  const g = el.querySelector('.up-grp1');
  const bad = [];
  const names = [...g.querySelectorAll('.up-acct-name')].map(n => {
    if (n.scrollWidth > n.clientWidth) bad.push(`name ${n.textContent} ${n.scrollWidth}>${n.clientWidth}`);
    return n.textContent;
  });
  const resets = [...g.querySelectorAll('.up-nc .up-nc-r')];
  for (const r of resets) {
    if (r.scrollWidth > r.clientWidth) {
      const row = r.closest('[data-slot-id], [data-k], [data-preview-group]');
      bad.push(`reset ${row && (row.dataset.slotId || row.dataset.k || row.dataset.previewGroup)} "${r.textContent}" ${r.scrollWidth}>${r.clientWidth}`);
    }
  }
  return { bad, names, resets: resets.length, split: el.querySelector('.up-bottom-split').getAttribute('data-split') };
});

async function sideBySide(context, theme, file, leftLabel, leftPng, rightLabel, rightPng) {
  const cmp = await context.newPage();
  await cmp.setViewportSize({ width: 2080, height: 720 });
  await cmp.setContent(`<body style="margin:0;padding:12px;background:${theme === 'dark' ? '#121316' : '#f4f5f7'};color:${theme === 'dark' ? '#e7e7e4' : '#1e1f22'};font:12px system-ui"><div style="display:flex;gap:16px;align-items:flex-start"><div><b>${leftLabel}</b><br><img src="data:image/png;base64,${leftPng.toString('base64')}"></div><div><b>${rightLabel}</b><br><img src="data:image/png;base64,${rightPng.toString('base64')}"></div></div></body>`);
  await cmp.screenshot({ path: path.join(outDir, file), fullPage: true });
  await cmp.close();
  console.log(`captured ${path.join(outDir, file)}`);
}

async function setMock(mockPage, ctrl, val) {
  await mockPage.locator(`.mock-seg-btn[data-ctrl="${ctrl}"][data-val="${val}"]`).click();
  await mockPage.waitForTimeout(150);
}

// Scroll Group 1 to the top of the scroll body so both shots frame the account tree.
const showGroup1 = (target, sel) => target.evaluate((el, sel) => {
  const g = el.querySelector(sel);
  const sc = g.closest('.up-scroll');
  sc.scrollTop += g.getBoundingClientRect().top - sc.getBoundingClientRect().top - 4;
}, sel);

(async () => {
  fs.mkdirSync(outDir, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const widths = [
      { label: '1000', viewport: 1280, minW: 999, maxW: 1001 },
      { label: '480', viewport: 496, minW: 460, maxW: 482 },
      { label: '360', viewport: 376, minW: 340, maxW: 362 },
    ];
    for (const theme of ['dark', 'light']) {
      const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, colorScheme: theme, serviceWorkers: 'block' });
      const netRequests = [];
      await context.route(/^https?:/, route => { netRequests.push(route.request().url()); return route.abort(); });

      const mockPage = await context.newPage();
      await mockPage.setViewportSize({ width: 1280, height: 960 });
      await mockPage.goto(pathToFileURL(path.resolve(mockupHtml)).href);
      const mockPop = mockPage.locator('#usage-popover');
      await mockPop.locator('#up-grp1 .up-hg').first().waitFor({ state: 'visible' });
      await setMock(mockPage, 'theme', theme);

      // 1. Side-by-side captures: account scenarios x cache modes, natural split + forced split 1.
      const states = [['single', 'full'], ['mixed', 'full'], ['expanded', 'full'], ['expanded', 'partial']];
      for (const [scenario, cache] of states) {
        await setMock(mockPage, 'scenario', scenario);
        await setMock(mockPage, 'cache', cache);
        await mockPop.locator('#up-grp1 .up-hg').first().waitFor({ state: 'visible' });
        await showGroup1(mockPop, '#up-grp1');
        const mockShot = await mockPop.screenshot();
        const { page, errors } = await mountScenarioPage(context, theme, 1280, scenario, cache);
        const pop = await openPopover(page);
        const tag = `${theme}-${scenario}-${cache}`;
        const splits = scenario === 'single' ? [null] : [null, 1];
        for (const forced of splits) {
          if (forced) await forceSplit(pop, forced);
          await showGroup1(pop, '.up-grp1');
          const split = await pop.locator('.up-bottom-split').getAttribute('data-split');
          const implShot = await pop.screenshot({ path: path.join(outDir, `impl-${tag}-split${split}.png`) });
          await sideBySide(context, theme, `cmp-${tag}-split${split}.png`,
            `Approved mockup (${theme} ${scenario} ${cache}, split 1)`, mockShot,
            `Implementation (${theme} ${scenario} ${cache}, split ${split})`, implShot);
        }
        assert.deepEqual(errors, [], `${tag}: zero page errors`);
        await page.close();
      }
      await setMock(mockPage, 'scenario', 'expanded');
      await setMock(mockPage, 'cache', 'full');

      // 2. Geometry, hover preview and full interaction suite on the expanded account tree.
      for (const w of widths) {
        const { page, errors } = await mountScenarioPage(context, theme, w.viewport, 'expanded', 'full');
        if (w.label === '360') {
          const isCompact = await page.locator('#shell-bottom').evaluate(el => el.classList.contains('bu'));
          assert.equal(isCompact, true, `${theme}/360: bottom bar enters compact .bu mode`);
          assert.equal(await page.locator('.usage-mini').isVisible(), true, `${theme}/360: .usage-mini visible`);
        }
        const pop = await openPopover(page);

        const checkAboveBar = async tag => {
          const popBox = await pop.boundingBox();
          const barBox = await page.locator('#shell-bottom').boundingBox();
          assert.ok(popBox && barBox, `${tag}: boxes exist`);
          assert.ok(popBox.y >= 0 && popBox.y + popBox.height <= barBox.y + 2, `${tag}: popover (${popBox.y}+${popBox.height}) stays above bottom bar (${barBox.y})`);
          assert.ok(Math.abs(popBox.height - 620) <= 1, `${tag}: unified frame height`);
          assert.ok(popBox.width >= w.minW && popBox.width <= w.maxW, `${tag}: width ${popBox.width} within [${w.minW}, ${w.maxW}]`);
        };
        await checkAboveBar(`${theme}/${w.label}/modeA`);

        // Tree shape: one row per Claude/Codex/Pi account, one block per AgY account; no slot pills in Group 1.
        const shape = await pop.evaluate(el => {
          const g = el.querySelector('.up-grp1');
          const rows = h => [...g.querySelectorAll(`.up-hg[data-slot-harness="${h}"] .up-acct-row`)].map(r => r.dataset.slotId + ':' + r.dataset.active);
          return {
            claude: rows('claude'), codex: rows('codex'), pi: rows('pi-rpc'),
            agy: [...g.querySelectorAll('.up-ag-acct-block')].map(b => b.dataset.slotId + ':' + b.dataset.active),
            pills: g.querySelectorAll('.up-sp').length,
            holdTargets: [...g.querySelectorAll('[data-hold-target="true"]')].every(n => n.dataset.active === 'false' && !n.hasAttribute('data-k') && n.firstElementChild.classList.contains('up-hold-wash')),
            idKids: [...g.querySelectorAll('.up-acct-id, .up-ag-acct-hd')].every(n => [...n.children].every(c => /^up-acct-(dot|name|badge)/.test(c.className))),
            piDataK: g.querySelectorAll('.up-hg[data-slot-harness="pi-rpc"] .up-acct-row[data-k]').length,
          };
        });
        assert.deepEqual(shape.claude, ['default:true', 'work:false', 'alt:false']);
        assert.deepEqual(shape.codex, ['default:true', 'team-a:false']);
        assert.deepEqual(shape.pi, ['default:true', 'work-or:false']);
        assert.deepEqual(shape.agy, ['default:true', 'work:false']);
        assert.equal(shape.pills, 0, `${theme}/${w.label}: Group 1 has no slot pills`);
        assert.equal(shape.holdTargets, true, `${theme}/${w.label}: only inactive accounts are hold targets`);
        assert.equal(shape.idKids, true, `${theme}/${w.label}: label column holds only dot + name + badge`);
        assert.equal(shape.piDataK, 0, `${theme}/${w.label}: Pi rows carry no data-k`);

        if (w.label === '1000') {
          // Zero clipping of account names and reset labels in both split layouts at 1000x620.
          for (const n of [2, 1]) {
            if (n === 1) await forceSplit(pop, 1);
            const clip = await measureClipping(pop);
            assert.equal(clip.split, String(n), `${theme}: split ${n} layout`);
            assert.ok(clip.names.includes('work@company.com') && clip.names.includes('alt-dev@gmail.com'), clip.names.join(','));
            assert.ok(clip.resets >= 12, `${theme}/split${n}: reset labels rendered (${clip.resets})`);
            assert.deepEqual(clip.bad, [], `${theme}/split${n}: zero clipping`);
          }
          await forceSplit(pop, 2);
          if (theme === 'light') {
            const cxColors = await pop.locator('.up-hb[data-k="codex"]').first().evaluate(el => ({
              bg: getComputedStyle(el).backgroundColor,
              fg: getComputedStyle(el).color,
            }));
            assert.equal(cxColors.fg, 'rgb(255, 255, 255)', 'Light-theme Codex badge uses white foreground');
            assert.notEqual(cxColors.bg, 'rgb(242, 242, 242)', 'Light-theme Codex badge uses dark charcoal bg, not pale gray');
          }
          await setMock(mockPage, 'theme', theme);
          await mockPage.locator('.up-as-opt[data-mode="progress"]').click();
          await mockPop.locator('#up-scroll').evaluate(el => { el.scrollTop = 0; });
          const mockShotA = await mockPop.screenshot();
          await pop.locator('.up-scroll').evaluate(el => { el.scrollTop = 0; });
          const implShotA = await pop.screenshot({ path: path.join(outDir, `impl-${theme}-1000-modeA.png`) });
          await sideBySide(context, theme, `cmp-${theme}-1000-modeA.png`, `Approved mockup (${theme} Mode A)`, mockShotA, `Implementation (${theme} Mode A)`, implShotA);
        }

        // Mode B (Timeline · Gantt): date labels, Gantt lanes, upward placement.
        await pop.locator('.up-as-opt[data-v="timeline"]').click();
        await checkAboveBar(`${theme}/${w.label}/modeB`);
        assert.equal(await pop.locator('.up-cpanel[data-kind="five_hour"] .up-gl').count(), 4);
        assert.ok((await pop.locator('.up-cpanel[data-kind="seven_day"] .usage-day-label').count()) >= 2);
        assert.equal(await pop.locator('.up-cpanel[data-kind="five_hour"] .up-bound-label').count(), 2);
        if (w.label === '1000') {
          await mockPage.locator('.up-as-opt[data-mode="timeline"]').click();
          await mockPage.waitForTimeout(100);
          const mockShotB = await mockPop.screenshot();
          const implShotB = await pop.screenshot({ path: path.join(outDir, `impl-${theme}-1000-modeB.png`) });
          await sideBySide(context, theme, `cmp-${theme}-1000-modeB.png`, `Approved mockup (${theme} Mode B)`, mockShotB, `Implementation (${theme} Mode B)`, implShotB);
        }

        // Inactive cached account hover preview (zero fetch, zero SVG re-render).
        await pop.locator('.up-as-opt[data-v="progress"]').click();
        const beforeSnap = await page.evaluate(() => {
          window.__svgRefs = [...document.querySelectorAll('.usage-pop .up-csvg')];
          return window.__fetchLog.length;
        });
        const previewSnap = () => page.evaluate(beforeCount => {
          const curSvgs = [...document.querySelectorAll('.usage-pop .up-csvg')];
          return {
            fetchDelta: window.__fetchLog.length - beforeCount,
            sameSvgs: curSvgs.length === window.__svgRefs.length && curSvgs.every((s, i) => s === window.__svgRefs[i]),
            previewCurves: document.querySelectorAll('.usage-pop .up-pser.is-preview-on').length,
            pinTexts: [...document.querySelectorAll('.usage-pop .up-ppin.is-preview-on')].map(n => n.textContent),
            noCacheCallouts: [...document.querySelectorAll('.usage-pop .up-nocache-callout')].filter(n => !n.hidden).map(n => n.textContent),
            dimSeries: document.querySelectorAll('.usage-pop .up-ser.is-dim').length,
            dimRows: document.querySelectorAll('.usage-pop .up-grp1 .is-dim').length,
            previewing: [...document.querySelectorAll('.usage-pop .up-grp1 .is-previewing')].map(n => (n.dataset.slotHarness || 'agy') + ':' + (n.dataset.slotId || n.dataset.previewGroup)),
          };
        }, beforeSnap);
        const workRow = pop.locator('.up-hg[data-slot-harness="claude"] .up-acct-row[data-slot-id="work"]');
        await workRow.locator('.up-acct-name').hover();
        const workCheck = await previewSnap();
        assert.equal(workCheck.fetchDelta, 0, `${theme}/${w.label}: zero fetch on Work hover`);
        assert.equal(workCheck.sameSvgs, true, `${theme}/${w.label}: zero SVG re-render on Work hover`);
        assert.equal(workCheck.previewCurves, 2);
        assert.ok(workCheck.pinTexts[0].includes('12분 전'), workCheck.pinTexts[0]);
        assert.deepEqual(workCheck.previewing, ['claude:work']);
        assert.equal(await workRow.locator('.up-nc-cached').count(), 2, 'inactive cached account shows cached 5H/7D at rest');

        // AgY inactive cached account: block hover previews both buckets, a bucket sub-row previews its own.
        const agyBlock = pop.locator('.up-ag-acct-block[data-slot-id="work"]');
        await agyBlock.locator('.up-ag-acct-hd .up-acct-name').hover();
        const agyBlockCheck = await previewSnap();
        assert.equal(agyBlockCheck.fetchDelta, 0, `${theme}/${w.label}: zero fetch on AgY hover`);
        assert.equal(agyBlockCheck.sameSvgs, true, `${theme}/${w.label}: zero SVG re-render on AgY hover`);
        assert.equal(agyBlockCheck.previewCurves, 4, `${theme}/${w.label}: AgY block previews both bucket curves`);
        assert.ok(agyBlockCheck.previewing.includes('agy:work'), agyBlockCheck.previewing.join(','));
        await agyBlock.locator('.up-ag-subrow[data-preview-group="gemini"] .up-hr-name').hover();
        const agySubCheck = await previewSnap();
        assert.equal(agySubCheck.previewCurves, 2, `${theme}/${w.label}: AgY bucket sub-row previews its group only`);
        assert.equal(agySubCheck.sameSvgs, true);
        if (w.label === '1000') await pop.screenshot({ path: path.join(outDir, `preview-agy-cached-${theme}-1000.png`) });

        // Pi rows never dim quota charts nor rows, and never preview.
        await page.mouse.move(10, 10);
        for (const id of ['default', 'work-or']) {
          await pop.locator(`.up-hg[data-slot-harness="pi-rpc"] .up-acct-row[data-slot-id="${id}"] .up-acct-name`).hover();
          const piCheck = await previewSnap();
          assert.equal(piCheck.dimSeries, 0, `${theme}/${w.label}: Pi ${id} hover leaves charts undimmed`);
          assert.equal(piCheck.dimRows, 0, `${theme}/${w.label}: Pi ${id} hover leaves rows undimmed`);
          assert.equal(piCheck.previewCurves, 0, `${theme}/${w.label}: Pi ${id} hover never previews`);
        }

        await page.mouse.move(10, 10);
        const restored = await previewSnap();
        assert.equal(restored.previewCurves, 0);
        assert.deepEqual(restored.previewing, []);

        if (w.label === '1000') {
          // Hover focus dims other harnesses with zero SVG re-render; click locks; Esc unlocks.
          await pop.locator('.up-acct-row[data-k="codex"] .up-acct-name').hover();
          await page.waitForFunction(() => parseFloat(getComputedStyle(document.querySelector('.up-ser[data-k="claude"]')).opacity) <= 0.22);
          const focusCheck = await previewSnap();
          assert.equal(focusCheck.sameSvgs, true, `${theme}: zero SVG re-render on focus hover`);
          await pop.locator('.up-acct-row[data-k="codex"] .up-acct-name').click();
          await page.mouse.move(10, 10);
          assert.equal(await pop.locator('.up-acct-row[data-k="codex"].is-focus').count(), 1, `${theme}: click locks focus`);
          await page.keyboard.press('Escape');
          assert.equal(await pop.isVisible(), true, `${theme}: first Escape unlocks focus without closing popover`);
          assert.equal(await pop.locator('.up-acct-row[data-k="codex"].is-focus').count(), 0);

          // The hold controller times presses with Date.now; let the pinned fixture clock
          // advance at real speed from here so 0.75s of wall time reaches completion.
          await page.evaluate(() => { const base = Date.now(), t0 = performance.now(); Date.now = () => base + Math.round(performance.now() - t0); });

          // A short tap (< 0.75s) does not switch; it shows the hold hint inside the row.
          const posts0 = (await switchPosts(page)).length;
          await pressOn(page, workRow);
          await page.mouse.up();
          const tip = workRow.locator('.up-hold-tip');
          await tip.waitFor({ state: 'visible' });
          assert.equal(await tip.textContent(), '0.75초 길게 눌러 계정 전환');
          assert.equal(await workRow.locator('.up-acct-id .up-hold-tip').count(), 0, 'hint never enters the label column');
          await page.waitForTimeout(900);
          assert.equal((await switchPosts(page)).length, posts0, `${theme}: short tap posts nothing`);
          if (theme === 'dark') await pop.screenshot({ path: path.join(outDir, `hold-hint-${theme}-1000.png`) });

          // Escape during a hold cancels it without closing the popover or switching.
          await pressOn(page, workRow);
          await page.keyboard.press('Escape');
          const afterEsc = await workRow.evaluate(n => ({ state: n.getAttribute('data-hold-state'), p: n.style.getPropertyValue('--hold-p') }));
          assert.equal(afterEsc.state, null, `${theme}: Escape clears the hold state`);
          assert.ok(!afterEsc.p || Number(afterEsc.p) === 0, `${theme}: Escape resets hold progress (${afterEsc.p})`);
          assert.equal(await pop.isVisible(), true, `${theme}: Escape during a hold keeps the popover open`);
          await page.waitForTimeout(900);
          await page.mouse.up();
          assert.equal((await switchPosts(page)).length, posts0, `${theme}: cancelled hold posts nothing`);

          // A full 0.75s pointer hold switches with exactly one POST {harness, slot_id}.
          await pressOn(page, workRow);
          await page.waitForFunction(() => Number(document.querySelector('.usage-pop [data-hold-state="holding"]').style.getPropertyValue('--hold-p')) > 0.3);
          if (theme === 'dark') await pop.screenshot({ path: path.join(outDir, `hold-progress-${theme}-1000.png`) });
          await page.waitForFunction(n => window.__fetchLog.filter(x => x.url === '/api/account/slots/switch').length > n, posts0);
          await page.mouse.up();
          await pop.locator('.up-rbanner').waitFor({ state: 'visible' });
          await page.waitForTimeout(300);
          const posts1 = await switchPosts(page);
          assert.equal(posts1.length - posts0, 1, `${theme}: hold posts exactly one switch`);
          assert.deepEqual(posts1.at(-1), { harness: 'claude', slot_id: 'work' });
          await pop.locator('.up-hg[data-slot-harness="claude"] .up-acct-row[data-slot-id="work"][data-active="true"]').waitFor();

          // AgY whole-block hold switches the AgY account.
          await page.mouse.move(10, 10);
          await pressOn(page, pop.locator('.up-ag-acct-block[data-slot-id="work"]'));
          await page.waitForFunction(n => window.__fetchLog.filter(x => x.url === '/api/account/slots/switch').length > n, posts1.length);
          await page.mouse.up();
          await page.waitForTimeout(300);
          const posts2 = await switchPosts(page);
          assert.equal(posts2.length - posts1.length, 1, `${theme}: AgY block hold posts exactly one switch`);
          assert.deepEqual(posts2.at(-1), { harness: 'agy', slot_id: 'work' });
          await pop.locator('.up-ag-acct-block[data-slot-id="work"][data-active="true"]').waitFor();

          // Sessions drawer: upward placement and queue confirm action.
          assert.equal(await pop.locator('.up-bottom-split').getAttribute('data-split'), '2');
          assert.equal(await pop.locator('.up-w-slim').count(), 1);
          const hd = pop.locator('.up-sess-hd');
          if ((await hd.getAttribute('aria-expanded')) !== 'true') await hd.click();
          await pop.locator('.up-sess-body').waitFor({ state: 'visible' });
          await checkAboveBar(`${theme}/1000/drawer-open`);
          await pop.locator('.up-srow[data-conv-id="x-201"] .up-sp[data-slot-id="team-a"]').click();
          await pop.locator('.up-confirm').waitFor({ state: 'visible' });
          await pop.locator('.up-confirm .up-cbtn[data-mode="queue"]').click();
          await page.waitForFunction(n => window.__fetchLog.filter(x => x.url === '/api/account/slots/switch').length > n, posts2.length);
          assert.deepEqual((await switchPosts(page)).at(-1), { conversation_id: 'x-201', slot_id: 'team-a', mode: 'queue' });

          // Escape now closes popover since neither focus nor a hold is active.
          await page.keyboard.press('Escape');
          await pop.waitFor({ state: 'hidden' });
        }

        assert.deepEqual(errors, [], `${theme}/${w.label}: zero page errors`);
        await page.close();
      }

      // 3. Partial cache, over-pace (stale) and unauth smoke checks at 1000px.
      for (const [scn, cache] of [['expanded', 'partial'], ['over', 'full'], ['unauth', 'full']]) {
        const { page, errors } = await mountScenarioPage(context, theme, 1280, scn, cache);
        const pop = await openPopover(page);
        if (cache === 'partial') {
          const alt = pop.locator('.up-acct-row[data-slot-id="alt"]');
          assert.equal(await alt.locator('.up-acct-nocache').textContent(), '미조회 · 전환 시 갱신');
          const agyWork = pop.locator('.up-ag-acct-block[data-slot-id="work"]');
          assert.equal(await agyWork.locator('.up-acct-nocache').count(), 1, 'unprobed AgY account collapses to one line');
          assert.equal(await agyWork.locator('.up-ag-subrow').count(), 0);
          await alt.locator('.up-acct-name').hover();
          const nc = await page.evaluate(() => [...document.querySelectorAll('.usage-pop .up-nocache-callout')].filter(n => !n.hidden).map(n => n.textContent));
          assert.ok(nc.length >= 1 && nc.every(t => t.includes('미조회')), nc.join('|'));
          const clip = await measureClipping(pop);
          assert.deepEqual(clip.bad, [], `${theme}/partial: zero clipping`);
        } else if (scn === 'over') {
          assert.equal(await pop.locator('.up-sync').getAttribute('data-tone'), 'warn');
          await pop.locator('.up-as-opt[data-v="timeline"]').click();
          const staleDotLeft = await pop.evaluate(() => {
            const panel = document.querySelector('.up-cpanel[data-kind="five_hour"]');
            const dot = panel.querySelector('.up-ser[data-k="claude"] .usage-point-current');
            const nowLine = panel.querySelector('.usage-now');
            return Number(dot.getAttribute('cx')) < Number(nowLine.getAttribute('x1')) - 5;
          });
          assert.equal(staleDotLeft, true, `${theme}/over: stale Claude pin anchored at X(s.at), not Now`);
        } else {
          assert.ok((await pop.locator('.up-pill.fail').count()) >= 1, `${theme}/unauth: sign-in CTA shown`);
        }
        assert.deepEqual(errors, [], `${theme}/${scn}/${cache}: zero page errors`);
        await page.close();
      }

      assert.deepEqual(netRequests, [], `${theme}: zero external network requests`);
      await mockPage.close();
      await context.close();
    }
    console.log('Usage popover account tree + hold switch + hover preview browser checks passed; PNGs written to ' + path.resolve(outDir));
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
