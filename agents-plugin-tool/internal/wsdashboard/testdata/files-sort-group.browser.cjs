// Run only through TestFilesSortGroupBrowser: argv = base, assembled
// FilesScript path, Lucide sprite path, fixed clock (ms), optional shot dir.
// The harness page is served on the daemon's origin, so the explorer's
// /s/livesession/fs/list requests reach the real route over the disposable
// session root; only the page shell around the .fpane is synthetic.
// Env WS_FILES_SORT_GROUP_MOCKUP=<index.html> adds the approved mockup's
// captures at matching sizes next to the implementation's.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');
const [base, scriptPath, spritePath, nowArg, shots] = process.argv.slice(2);
const NOW = Number(nowArg);
const mockup = process.env.WS_FILES_SORT_GROUP_MOCKUP || '';
const tables = path.resolve(__dirname, '../../wsi18n/tables');
const css = readAssetSource('wswhiteboard', 'page.css') + readAssetSource('wsdashboard', 'dashboard.css');
const filesScript = fs.readFileSync(scriptPath, 'utf8');
const sprite = fs.readFileSync(spritePath, 'utf8');
const TABS_KEY = 'ws.dashboard.files.tabs.livesession';

// Expected orders, written out rather than derived: folders first always.
const DIRS = ['alpha', 'many', 'Zeta'];
const SERVER = [...DIRS, 'apple.txt', 'Banana.md', 'cherry.go', 'date.json', 'elder.csv', 'fig.png', 'gone.txt', 'grape.log', 'honey.TXT', 'item10.txt', 'item9.txt'];
const NAME_ASC = [...DIRS, 'apple.txt', 'Banana.md', 'cherry.go', 'date.json', 'elder.csv', 'fig.png', 'gone.txt', 'grape.log', 'honey.TXT', 'item9.txt', 'item10.txt'];
const NAME_DESC = ['Zeta', 'many', 'alpha', 'item10.txt', 'item9.txt', 'honey.TXT', 'grape.log', 'gone.txt', 'fig.png', 'elder.csv', 'date.json', 'cherry.go', 'Banana.md', 'apple.txt'];
// Missing metadata (folders' size, gone's size and mtime) sorts last in its half either way, ties by name.
const MTIME_DESC = ['alpha', 'Zeta', 'many', 'apple.txt', 'Banana.md', 'cherry.go', 'date.json', 'elder.csv', 'fig.png', 'grape.log', 'item10.txt', 'item9.txt', 'honey.TXT', 'gone.txt'];
const MTIME_ASC = ['many', 'Zeta', 'alpha', 'honey.TXT', 'item9.txt', 'item10.txt', 'grape.log', 'fig.png', 'elder.csv', 'date.json', 'cherry.go', 'Banana.md', 'apple.txt', 'gone.txt'];
const TYPE_ASC = [...DIRS, 'elder.csv', 'cherry.go', 'date.json', 'grape.log', 'Banana.md', 'fig.png', 'apple.txt', 'gone.txt', 'honey.TXT', 'item9.txt', 'item10.txt'];
const TYPE_DESC = [...DIRS, 'apple.txt', 'gone.txt', 'honey.TXT', 'item9.txt', 'item10.txt', 'fig.png', 'Banana.md', 'grape.log', 'date.json', 'cherry.go', 'elder.csv'];
const SIZE_DESC = [...DIRS, 'fig.png', 'date.json', 'Banana.md', 'grape.log', 'item10.txt', 'honey.TXT', 'apple.txt', 'item9.txt', 'elder.csv', 'cherry.go', 'gone.txt'];
const SIZE_ASC = [...DIRS, 'cherry.go', 'elder.csv', 'item9.txt', 'apple.txt', 'honey.TXT', 'item10.txt', 'grape.log', 'Banana.md', 'date.json', 'fig.png', 'gone.txt'];
const CYCLES = {
  name: [['ascending', NAME_ASC], ['descending', NAME_DESC]],
  mtime: [['descending', MTIME_DESC], ['ascending', MTIME_ASC]],
  type: [['ascending', TYPE_ASC], ['descending', TYPE_DESC]],
  size: [['descending', SIZE_DESC], ['ascending', SIZE_ASC]],
};
// Date groups with the sort cleared: server order inside each group.
const GROUPS = [
  ['today', ['alpha', 'apple.txt']], ['yesterday', ['Banana.md']], ['earlier_this_week', ['cherry.go']],
  ['last_week', ['date.json']], ['earlier_this_month', ['elder.csv']], ['last_month', ['Zeta', 'fig.png']],
  ['earlier_this_year', ['grape.log', 'item10.txt', 'item9.txt']], ['long_ago', ['many', 'honey.TXT']], ['unknown', ['gone.txt']],
];
const GROUPS_MTIME_ASC = [
  ['long_ago', ['many', 'honey.TXT']], ['earlier_this_year', ['item9.txt', 'item10.txt', 'grape.log']], ['last_month', ['Zeta', 'fig.png']],
  ['earlier_this_month', ['elder.csv']], ['last_week', ['date.json']], ['earlier_this_week', ['cherry.go']],
  ['yesterday', ['Banana.md']], ['today', ['alpha', 'apple.txt']], ['unknown', ['gone.txt']],
];

function harness(q) {
  const lang = q.get('lang') || 'en', theme = q.get('theme') || 'dark', w = +q.get('w') || 1100, h = +q.get('h') || 640;
  const labels = JSON.parse(fs.readFileSync(path.join(tables, lang + '.json'), 'utf8'));
  const json = v => JSON.stringify(v).replace(/</g, '\\u003c');
  return `<!doctype html><html lang="${lang}" data-theme="${theme}"><head><meta charset="utf-8"><style>${css}</style>
<style>html,body{margin:0;background:var(--wb-bg);color:var(--wb-fg)}body{padding:16px}.fpane{display:flex;width:${w}px;height:${h}px}</style></head>
<body>${sprite}<section class="fpane"></section>
<script>window.labels=${json(labels)};window.wsI18n={lang:${json(lang)}};
window.wsT=function(k){var a=arguments;return String(window.labels[k]||k).replace(/\\{(\\d+)\\}/g,function(_,n){return a[+n+1];});};
window.wsTn=function(k,n){return window.wsT.apply(null,[k+(n===1?'.one':'.other'),n].concat([].slice.call(arguments,2)));};
window.WsCards={icon:function(n){return '<svg class="li" aria-hidden="true"><use href="#l-'+n+'"/></svg>';},register:function(){}};</script>
<script>${filesScript}</script>
<script>window.api=WsFiles.create(document.querySelector('.fpane'),{rid:'livesession',local:false,
load:function(k){return localStorage.getItem(k);},save:function(k,v){localStorage.setItem(k,v);},
onSelection:function(s){window.lastSelection=s;}});api.shown();</script></body></html>`;
}

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1180, height: 760 }, timezoneId: 'Asia/Seoul', locale: 'en-US' });
    // Every page sees the fixed instant; time still advances from it.
    await context.addInitScript(now => { const real = Date.now.bind(Date), off = now - real(); Date.now = () => real() + off; }, NOW);
    await context.route(u => new URL(u).pathname === '/__fsg', route => route.fulfill({ contentType: 'text/html; charset=utf-8', body: harness(new URL(route.request().url()).searchParams) }));
    const page = await context.newPage(), errors = [], lists = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push('console: ' + m.text()); });
    page.on('request', r => { if (new URL(r.url()).pathname.endsWith('/fs/list')) lists.push(new URL(r.url()).search); });

    const rows = () => page.evaluate(() => [...document.querySelectorAll('.fdirectory .fentry')].map(n => n.getAttribute('data-entry').split('/').pop()));
    async function expectRows(expected, what) {
      await page.waitForFunction(exp => JSON.stringify([...document.querySelectorAll('.fdirectory .fentry')].map(n => n.getAttribute('data-entry').split('/').pop())) === exp,
        JSON.stringify(expected), { timeout: 10000 }).catch(() => {});
      assert.deepEqual(await rows(), expected, what);
    }
    const ariaSorts = () => page.evaluate(() => Object.fromEntries([...document.querySelectorAll('.fdetail-head .fh')].map(b => [b.dataset.sort, b.getAttribute('aria-sort')])));
    const groups = () => page.evaluate(() => [...document.querySelectorAll('.fdirectory section.fgroup')].map(s =>
      [s.dataset.group, [...s.querySelectorAll('.fentry')].map(n => n.getAttribute('data-entry').split('/').pop())]));
    const selected = () => page.evaluate(() => [...document.querySelectorAll('.fdirectory .fentry.sel')].map(n => n.getAttribute('data-entry').split('/').pop()));
    const active = () => page.evaluate(() => { const a = document.activeElement; return a && a.classList.contains('fentry') ? a.getAttribute('data-entry').split('/').pop() : a && a.className; });
    const row = name => page.locator(`.fdirectory .fentry[data-entry="${name}"]`);
    const viewBtn = page.locator('.fhd button').nth(2);
    const pop = page.locator('.fview-pop');
    async function openPop() { if (await pop.isHidden()) await viewBtn.click(); await pop.waitFor(); }
    async function closePop() { if (await pop.isVisible()) await viewBtn.click(); await pop.waitFor({ state: 'hidden' }); }
    async function view(i) { await page.locator('.fview-modes button').nth(i).click(); }
    async function mount(q) {
      await page.goto(`${base}/__fsg?${new URLSearchParams(q)}`);
      await page.locator('.fdirectory .fentry').first().waitFor();
    }
    async function overflow(what) {
      const m = await page.evaluate(() => {
        const box = document.querySelector('.fdirectory'), bad = [];
        if (box.scrollWidth > box.clientWidth) bad.push(['.fdirectory', box.scrollWidth, box.clientWidth]);
        box.querySelectorAll('.fentry, .fdetail-head, .fgroup-hd').forEach(n => {
          const r = n.getBoundingClientRect(), b = box.getBoundingClientRect();
          if (n.scrollWidth > n.clientWidth || r.right > b.right + 0.5) bad.push([n.getAttribute('data-entry') || n.className, n.scrollWidth, n.clientWidth]);
        });
        const shown = s => { const n = document.querySelector(s); return !!n && getComputedStyle(n).display !== 'none'; };
        return { bad, width: document.querySelector('.fpane').getBoundingClientRect().width, cols: getComputedStyle(document.querySelector('.fdetail-head')).gridTemplateColumns,
          date: shown('.fdetail-head .fh-date'), type: shown('.fdetail-head .fh-type'), size: shown('.fdetail-head .fh-size'), name: shown('.fdetail-head .fh-name') };
      });
      assert.deepEqual(m.bad, [], `${what}: horizontal overflow ${JSON.stringify(m)}`);
      return m;
    }
    const labels = JSON.parse(fs.readFileSync(path.join(tables, 'en.json'), 'utf8'));

    // --- 1. Details: four columns, raw server order, cells ---------------------
    await mount({ theme: 'dark', w: 1100 });
    // Hide dot entries (the fixture's .git) through the existing View toggle.
    await openPop(); await pop.locator('input[type=checkbox]').nth(1).check(); await closePop();
    await expectRows(SERVER, 'unsorted Details keeps the server order');
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll('.fdetail-head .fh')].map(b => [b.dataset.sort, b.querySelector('.fh-t').textContent])),
      [['name', labels['js.files.column.name']], ['mtime', labels['js.files.column.modified']], ['type', labels['js.files.column.type']], ['size', labels['js.files.column.size']]]);
    assert.deepEqual(await ariaSorts(), { name: 'none', mtime: 'none', type: 'none', size: 'none' });
    const cells = await page.evaluate(() => Object.fromEntries([...document.querySelectorAll('.fdirectory .fentry')].map(n =>
      [n.getAttribute('data-entry'), [n.querySelector('.fdate').textContent, n.querySelector('.ftype').textContent, n.querySelector('.fsize').textContent]])));
    assert.equal(cells['cherry.go'][2], '0 B', 'a zero-byte file shows 0 B');
    assert.equal(cells['gone.txt'][2], '—', 'a gone entry has no size');
    assert.equal(cells['gone.txt'][0], '—', 'a gone entry has no date');
    assert.equal(cells['alpha'][2], '', 'folders show no size');
    assert.equal(cells['alpha'][1], labels['js.files.folder']);
    assert.equal(cells['fig.png'][2], '3.0 MB');
    assert.equal(cells['Banana.md'][2], '2.0 KB');
    assert.match(cells['apple.txt'][0], /^2026-12-18 /);
    assert.match(cells['alpha'][0], /^2026-12-18 /, 'folders carry their modification date');
    assert.match(cells['honey.TXT'][0], /^2024-03-01 /);
    assert.deepEqual(await page.evaluate(() => ['alpha', 'apple.txt'].map(p => getComputedStyle(document.querySelector(`.fentry[data-entry="${p}"] .fn`)).fontWeight)), ['600', '400'], 'Details folder names are semibold');
    const wide = await overflow('wide dark');
    assert(wide.name && wide.date && wide.type && wide.size, 'wide pane shows all four columns: ' + JSON.stringify(wide));
    console.log('PASS: four Details columns over the real listing, server order, 0 B / — / folder cells, no overflow at ' + wide.width + 'px');

    // --- 2. Three-click header cycle on every column, no fetch ----------------
    const before = lists.length;
    for (const col of ['name', 'mtime', 'type', 'size']) {
      const header = page.locator(`.fdetail-head .fh[data-sort="${col}"]`);
      for (const [aria, order] of CYCLES[col]) {
        await header.click();
        await expectRows(order, `${col} ${aria}`);
        const sorts = await ariaSorts();
        assert.equal(sorts[col], aria, `${col} aria-sort`);
        assert.deepEqual(Object.entries(sorts).filter(([c, v]) => c !== col && v !== 'none'), [], 'one sorted column at a time');
        assert(await page.evaluate(c => document.activeElement && document.activeElement.matches(`.fh[data-sort="${c}"]`), col), 'focus stays on the header');
      }
      await header.click();
      await expectRows(SERVER, `${col} third click restores server order`);
      assert.deepEqual(await ariaSorts(), { name: 'none', mtime: 'none', type: 'none', size: 'none' });
    }
    assert.equal(lists.length, before, 'header sorting fetched nothing');
    console.log('PASS: name/mtime/type/size cycle default -> reversed -> server order with aria-sort, folders first, 0 /fs/list fetches');

    // --- 3. Date grouping, collapse, selection and keys over groups -----------
    await openPop();
    await pop.locator('[data-group-by="date"]').click();
    assert.deepEqual(await groups(), GROUPS, 'date groups in Windows order with server order inside');
    assert.equal(await pop.locator('[data-group-by="date"]').getAttribute('aria-pressed'), 'true');
    await page.mouse.move(0, 0);
    assert.deepEqual(await pop.evaluate(p => [...p.querySelectorAll('label.opt')].map(l => [getComputedStyle(l).backgroundColor, getComputedStyle(l).boxShadow])),
      [['rgba(0, 0, 0, 0)', 'none'], ['rgba(0, 0, 0, 0)', 'none']], 'the View checkboxes sit flat, without the whiteboard option chip');
    assert.deepEqual(await pop.evaluate(p => [...p.querySelectorAll('.fseg button')].filter(b => b.scrollWidth > b.clientWidth).map(b => b.textContent)), [], 'no popover segment label is truncated');
    await closePop();
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll('.fgroup-hd')].map(b => [b.dataset.group, b.querySelector('.fgl').textContent, b.querySelector('.fgn').textContent])),
      GROUPS.map(([k, items]) => [k, labels['js.files.group.' + k], '(' + items.length + ')']));
    await page.locator('.fdetail-head .fh[data-sort="mtime"]').click();
    assert.deepEqual((await groups()).map(g => g[0]), GROUPS.map(g => g[0]), 'Date descending keeps newest groups first');
    await page.locator('.fdetail-head .fh[data-sort="mtime"]').click();
    assert.deepEqual(await groups(), GROUPS_MTIME_ASC, 'Date ascending reverses the dated groups; Unspecified stays last');
    await page.locator('.fdetail-head .fh[data-sort="mtime"]').click();
    assert.deepEqual(await groups(), GROUPS, 'cleared sort keeps the grouping in server order');
    await overflow('grouped wide');
    const hd = page.locator('.fgroup-hd[data-group="earlier_this_week"]');
    await hd.click();
    assert.equal(await hd.getAttribute('aria-expanded'), 'false');
    assert.equal(await page.locator('section.fgroup[data-group="earlier_this_week"]').getAttribute('data-collapsed'), 'true');
    assert.equal(await row('cherry.go').count(), 0, 'a collapsed group draws no rows');
    assert(await hd.evaluate(n => n === document.activeElement), 'focus stays on the group header');
    await hd.click();
    assert.equal(await hd.getAttribute('aria-expanded'), 'true');
    await row('cherry.go').waitFor();
    // Shift range across groups follows the displayed order.
    await row('apple.txt').click();
    await row('elder.csv').click({ modifiers: ['Shift'] });
    assert.deepEqual(await selected(), ['apple.txt', 'Banana.md', 'cherry.go', 'date.json', 'elder.csv'], 'Shift range spans groups in display order');
    await hd.click();
    assert.deepEqual(await selected(), ['apple.txt', 'Banana.md', 'date.json', 'elder.csv'], 'collapsing drops its rows from the selection');
    assert(!(await page.evaluate(() => window.lastSelection && JSON.stringify(window.lastSelection))).includes('cherry.go'), 'the published selection excludes collapsed rows');
    await row('Banana.md').click();
    await row('date.json').click({ modifiers: ['Shift'] });
    assert.deepEqual(await selected(), ['Banana.md', 'date.json'], 'Shift range skips a collapsed group');
    await row('alpha').focus();
    const walk = [];
    for (const key of ['ArrowDown', 'ArrowDown', 'ArrowDown', 'ArrowUp', 'ArrowDown', 'ArrowDown']) { await page.keyboard.press(key); walk.push(await active()); }
    assert.deepEqual(walk, ['apple.txt', 'Banana.md', 'date.json', 'Banana.md', 'date.json', 'elder.csv'], 'arrows skip group headers and collapsed rows');
    await row('alpha').focus(); await page.keyboard.press('ArrowUp');
    assert.equal(await active(), 'alpha', 'ArrowUp stops at the first row');
    await page.locator('.fgroup-hd[data-group="unknown"]').click();
    await row('honey.TXT').focus(); await page.keyboard.press('ArrowDown');
    assert.equal(await active(), 'honey.TXT', 'ArrowDown stops before a trailing collapsed group');
    await page.locator('.fgroup-hd[data-group="unknown"]').click();
    await hd.click();
    assert.equal(lists.length, before, 'grouping, collapsing and selection fetched nothing');
    console.log('PASS: 9 date groups (incl. Unspecified), Date asc reversal with Unspecified last, collapse/expand, Shift range and arrows skip collapsed rows; 0 fetches');

    // --- 4. Responsive columns and both themes --------------------------------
    const widths = {};
    for (const theme of ['dark', 'light']) {
      await page.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
      for (const w of [1100, 560, 420, 340]) {
        await page.evaluate(w => { document.querySelector('.fpane').style.width = w + 'px'; }, w);
        for (const grouped of [true, false]) {
          await openPop(); await pop.locator(`[data-group-by="${grouped ? 'date' : 'none'}"]`).click(); await closePop();
          const m = await overflow(`${theme} ${w}px ${grouped ? 'grouped' : 'flat'}`);
          widths[`${theme}-${w}`] = m;
          assert(m.name && m.size, `${w}px keeps Name and Size`);
          assert.equal(m.type, w > 480, `${w}px Type column`);
          assert.equal(m.date, w > 360, `${w}px Date column`);
        }
      }
    }
    const tone = await page.evaluate(() => getComputedStyle(document.querySelector('.fdetail-head')).backgroundColor);
    await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
    assert.notEqual(tone, await page.evaluate(() => getComputedStyle(document.querySelector('.fdetail-head')).backgroundColor), 'themes repaint the header band');
    await page.evaluate(() => { document.querySelector('.fpane').style.width = '1100px'; });
    console.log('PASS: dark/light at 1100/560/420/340px, grouped and flat: no horizontal overflow; Type drops <=480px, Date <=360px');

    // --- 5. Other views: name sort, view-switch state, tree order -------------
    await openPop(); await pop.locator('[data-group-by="date"]').click(); await closePop();
    await page.locator('.fdetail-head .fh[data-sort="size"]').click();
    const detailsState = { sorts: await ariaSorts(), groups: await groups() };
    await view(1);
    await expectRows(NAME_ASC, 'list view sorts by name ascending');
    await openPop();
    assert.equal(await pop.locator('[data-group-by="date"]').isDisabled(), true, 'grouping is Details only');
    assert.equal(await pop.locator('[data-sort-by]').count(), 0, 'non-Details views offer the name direction only');
    const fetched = lists.length;
    await pop.locator('[data-name-dir="desc"]').click();
    assert.equal(await pop.locator('[data-name-dir="desc"]').getAttribute('aria-pressed'), 'true');
    await closePop();
    for (const i of [1, 2, 3]) { await view(i); await expectRows(NAME_DESC, `view ${i} follows the descending name sort`); }
    assert.equal(lists.length, fetched, 'name direction toggles fetched nothing');
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll('.ftree .fr[data-path]')].map(n => n.dataset.path)), DIRS, 'side tree keeps server order');
    await view(0);
    assert.deepEqual({ sorts: await ariaSorts(), groups: await groups() }, detailsState, 'Details sort and grouping survive other views');
    await view(1);
    await expectRows(NAME_DESC, 'name direction survives Details');
    await row('alpha').dblclick();
    await row('alpha/beta').waitFor();
    await expectRows(['gamma', 'beta', 'Y.txt', 'x.txt'], 'list view in a subfolder follows the name direction');
    await row('alpha/beta').dblclick();
    await row('alpha/beta/one.txt').waitFor();
    await expectRows(['two.txt', 'Three.txt', 'one.txt'], 'nested list view');
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll('.ftree .fr[data-path]')].map(n => n.dataset.path)),
      ['alpha', 'alpha/beta', 'alpha/gamma', 'many', 'Zeta'], 'side tree keeps server order while the pane sorts descending');
    await view(4);
    await page.locator('.fcolumn[data-column="alpha/beta"] .fentry').first().waitFor();
    const chain = await page.evaluate(() => [...document.querySelectorAll('.fdirectory .fcolumn')].map(c => [c.dataset.column, [...c.querySelectorAll('.fentry')].map(n => n.getAttribute('data-entry').split('/').pop())]));
    assert.deepEqual(chain, [['', NAME_DESC], ['alpha', ['gamma', 'beta', 'Y.txt', 'x.txt']], ['alpha/beta', ['two.txt', 'Three.txt', 'one.txt']]], 'every column in the chain follows the name direction');
    await openPop(); await pop.locator('[data-name-dir="asc"]').click(); await closePop();
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll('.fdirectory .fcolumn')].map(c => [...c.querySelectorAll('.fentry')].map(n => n.getAttribute('data-entry').split('/').pop()))),
      [NAME_ASC, ['beta', 'gamma', 'x.txt', 'Y.txt'], ['one.txt', 'Three.txt', 'two.txt']], 'ascending applies to the whole chain');
    await openPop(); await pop.locator('[data-name-dir="desc"]').click(); await closePop();
    await view(0);
    await page.locator('.fhome').click();
    await row('apple.txt').waitFor();
    assert.deepEqual({ sorts: await ariaSorts(), groups: await groups() }, detailsState, 'Details state unchanged after column view and navigation');
    console.log('PASS: list/icon/gallery/column name sort asc/desc (whole column chain), side tree in server order, Details state preserved across views; 0 fetches on toggles');

    // --- 6. The 2,000-entry cap ----------------------------------------------
    assert.equal(await page.locator('.fcap').isVisible(), false, 'no cap pill on a complete listing');
    await row('many').dblclick();
    await page.locator('.fdirectory .fentry[data-entry="many/n0000.txt"]').waitFor();
    const capped = await page.evaluate(() => ({ rows: document.querySelectorAll('.fdirectory .fentry').length, pill: document.querySelector('.fcap').textContent,
      hidden: document.querySelector('.fcap').hidden, title: document.querySelector('.fcap').title }));
    assert.equal(capped.rows, 2000);
    assert.equal(capped.hidden, false);
    assert.equal(capped.pill, labels['js.files.cap.pill'].replaceAll('{0}', '2,000'));
    assert.equal(capped.title, labels['js.files.cap.tip'].replaceAll('{0}', '2,000'));
    await openPop();
    assert.equal(await pop.locator('[data-cap]').textContent(), labels['js.files.cap.hint'].replaceAll('{0}', '2,000'));
    await closePop();
    const capFetch = lists.length;
    await page.locator('.fdetail-head .fh[data-sort="name"]').click();
    await page.locator('.fdetail-head .fh[data-sort="name"]').click();
    assert.equal((await rows())[0], 'n1999.txt', 'descending within the returned 2,000');
    assert.equal(lists.length, capFetch, 'sorting a capped listing fetched nothing');
    await overflow('capped listing');
    await page.locator('.fhome').click();
    await row('apple.txt').waitFor();
    assert.equal(await page.locator('.fcap').isVisible(), false, 'the pill leaves with the capped listing');
    console.log('PASS: more:true shows the footer pill and popover hint; sorting stays within 2,000 rows without fetching');

    // --- 7. Reload persistence and tolerant records ---------------------------
    await page.locator('.fdetail-head .fh[data-sort="size"]').click(); // name desc -> size desc
    await page.locator('.fdetail-head .fh[data-sort="size"]').click(); // size asc
    await page.locator('.fgroup-hd[data-group="today"]').click(); // collapse state is not persisted
    const record = await page.evaluate(k => JSON.parse(localStorage.getItem(k)), TABS_KEY);
    const tab = record.tabs[record.active];
    assert.deepEqual([tab.sortCol, tab.sortDir, tab.groupBy, tab.nonDetailsDir], ['size', 'asc', 'date', 'desc']);
    const persisted = await groups();
    await page.reload();
    await row('apple.txt').waitFor();
    // The deleted gone.txt, alone in Unspecified, arrives with the git overlay after the listing.
    await page.locator('section.fgroup[data-group="unknown"]').waitFor();
    assert.deepEqual(await ariaSorts(), { name: 'none', mtime: 'none', type: 'none', size: 'ascending' }, 'sort survives reload');
    assert.deepEqual((await groups()).map(g => g[0]), persisted.map(g => g[0]), 'grouping survives reload');
    assert.equal(await page.locator('section.fgroup[data-collapsed="true"]').count(), 0, 'collapsed groups reopen after reload');
    await view(1);
    await expectRows(NAME_DESC, 'name direction survives reload');
    await page.evaluate(k => localStorage.setItem(k, JSON.stringify({ active: 0, tabs: [{ dir: '', view: 'details', sortCol: 'bogus', sortDir: 'up', groupBy: 'type', nonDetailsDir: 7 }] })), TABS_KEY);
    await page.reload();
    await row('apple.txt').waitFor();
    assert.deepEqual(await ariaSorts(), { name: 'none', mtime: 'none', type: 'none', size: 'none' }, 'unknown sort falls back to none');
    assert.equal(await page.locator('section.fgroup').count(), 0, 'unknown grouping falls back to none');
    await expectRows(SERVER, 'defaults keep the server order');
    await view(1);
    await expectRows(NAME_ASC, 'unknown name direction falls back to ascending');
    await view(0);
    console.log('PASS: per-tab sortCol/sortDir/groupBy/nonDetailsDir survive reload; collapse state does not; bad records fall back to defaults');

    assert.deepEqual(errors, [], 'no page or console errors');
    console.log('PASS: no page errors; /fs/list requests in total: ' + lists.length);

    // --- 8. Visual acceptance captures -----------------------------------------
    if (shots) await captures(context, page);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });

async function captures(context, page) {
  const record = (dir, sortCol, sortDir, groupBy) => JSON.stringify({ active: 0, tabs: [{ root: '', dir, view: 'details', sortCol, sortDir, groupBy, nonDetailsDir: 'asc' }] });
  const settle = async p => { await p.mouse.move(0, 0); await p.evaluate(() => { if (document.activeElement) document.activeElement.blur(); }); };
  const files = [];
  for (const theme of ['dark', 'light']) {
    for (const w of [1100, 420]) {
      await page.setViewportSize({ width: w + 60, height: 720 });
      for (const [name, dir, sortCol, sortDir, groupBy, popOpen] of [
        ['flat', '', 'mtime', 'desc', 'none', false], ['grouped', '', 'mtime', 'desc', 'date', false],
        ['grouped-pop', '', 'mtime', 'desc', 'date', true], ['more-pop', 'many', null, null, 'none', true]]) {
        if (name === 'more-pop' && w !== 1100) continue;
        await page.evaluate(([k, v]) => localStorage.setItem(k, v), [TABS_KEY, record(dir, sortCol, sortDir, groupBy)]);
        await page.goto(`${base}/__fsg?${new URLSearchParams({ theme, w, h: 640, lang: 'ko' })}`);
        await page.locator('.fdirectory .fentry').first().waitFor();
        if (popOpen) { await page.locator('.fhd button').nth(2).click(); await page.locator('.fview-pop').waitFor(); }
        await settle(page);
        const file = path.join(shots, `impl-${theme}-${w}-${name}.png`);
        await page.locator('.fpane').screenshot({ path: file }); files.push(file);
      }
    }
  }
  if (mockup && fs.existsSync(mockup)) {
    const p = await context.newPage();
    for (const theme of ['dark', 'light']) {
      for (const w of [1100, 420]) {
        await p.setViewportSize({ width: w + 60, height: 900 });
        for (const [name, scenario, popOpen] of [['flat', 'normal', false], ['grouped', 'grouped', false], ['grouped-pop', 'grouped', true], ['more-pop', 'more', true]]) {
          if (name === 'more-pop' && w !== 1100) continue;
          await p.goto('file://' + mockup);
          await p.locator(`[data-theme-set="${theme}"]`).click();
          await p.evaluate(w => { const f = document.querySelector('.mk-frame'); f.style.transition = 'none'; f.style.width = w + 'px'; f.style.height = '640px'; }, w);
          await p.locator(`[data-scenario="${scenario}"]`).click();
          await p.locator('.fdirectory .fentry').first().waitFor();
          if (name === 'flat') { await p.locator('.fh[data-sort="mtime"]').click(); }
          if (popOpen) { await p.locator('.fviewbtn').click(); await p.locator('.fpop:not([hidden])').waitFor(); }
          await settle(p);
          const file = path.join(shots, `mockup-${theme}-${w}-${name}.png`);
          await p.locator('.mk-frame').screenshot({ path: file }); files.push(file);
        }
      }
    }
    await p.close();
  }
  console.log('captures:\n' + files.join('\n'));
}
