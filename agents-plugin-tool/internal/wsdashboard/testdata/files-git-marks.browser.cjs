// Run only through TestFilesExplorerGitMarksBrowser: argv = base, assembled
// FilesScript path, Lucide sprite path, directory outside every session root,
// optional shot dir. The harness page is served on the daemon's origin with a
// local explorer, so /fs/list and /fs/git-marks reach the real routes; only
// the page shell around the .fpane is synthetic.
// Geometry and mark failures are collected, tagged by defect, and asserted at
// the end, so one run reports every broken view.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const [base, scriptPath, spritePath, OUTSIDE, shots] = process.argv.slice(2);
const tables = path.resolve(__dirname, '../../wsi18n/tables');
const css = readAssetSource('wswhiteboard', 'page.css') + readAssetSource('wsdashboard', 'dashboard.css');
const filesScript = fs.readFileSync(scriptPath, 'utf8');
const sprite = fs.readFileSync(spritePath, 'utf8');
const TABS_KEY = 'ws.dashboard.files.tabs.livesession';
const VIEWS = ['details', 'list', 'icon', 'gallery', 'column'];

const LONG_MOD = 'a-very-long-modified-file-name-that-has-to-be-cut-off-in-narrow-views.txt';
const LONG_DIR = 'changed-directory-with-a-very-long-name-that-has-to-be-cut-off';
// The marks of repo/, as name -> letter ('*' is the changed-directory dot).
const REPO_MARKS = { changed: '*', [LONG_DIR]: '*', [LONG_MOD]: 'M', 'mod.txt': 'M', 'new.txt': 'U' };
const TREE_MARKS = { 'repo/changed': '*', ['repo/' + LONG_DIR]: '*' };

function harness(q) {
  const labels = JSON.parse(fs.readFileSync(path.join(tables, 'en.json'), 'utf8'));
  const json = v => JSON.stringify(v).replace(/</g, '\\u003c');
  const record = { active: 0, tabs: [{ root: q.get('root') || '', dir: q.get('dir') || '', view: q.get('view') || 'details' }] };
  return `<!doctype html><html lang="en" data-theme="dark"><head><meta charset="utf-8"><style>${css}</style>
<style>html,body{margin:0;background:var(--wb-bg);color:var(--wb-fg)}body{padding:16px}.fpane{display:flex;width:${+q.get('w') || 1100}px;height:520px}</style></head>
<body>${sprite}<section class="fpane"></section>
<script>window.labels=${json(labels)};window.wsI18n={lang:'en'};
window.wsT=function(k){var a=arguments;return String(window.labels[k]||k).replace(/\\{(\\d+)\\}/g,function(_,n){return a[+n+1];});};
window.wsTn=function(k,n){return window.wsT.apply(null,[k+(n===1?'.one':'.other'),n].concat([].slice.call(arguments,2)));};
window.WsCards={icon:function(n){return '<svg class="li" aria-hidden="true"><use href="#l-'+n+'"/></svg>';},register:function(){}};</script>
<script>${filesScript}</script>
<script>localStorage.clear();localStorage.setItem(${json(TABS_KEY)},${json(JSON.stringify(record))});
window.api=WsFiles.create(document.querySelector('.fpane'),{rid:'livesession',local:true,
load:function(k){return localStorage.getItem(k);},save:function(k,v){localStorage.setItem(k,v);}});api.shown();</script></body></html>`;
}

const failures = [];
function expect(cause, ok, what) { if (!ok) failures.push(`[${cause}] ${what}`); }

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1180, height: 600 }, deviceScaleFactor: 2, locale: 'en-US' });
    applyDefaultTimeouts(context);
    await context.route(u => new URL(u).pathname === '/__fgm', route => route.fulfill({ contentType: 'text/html; charset=utf-8', body: harness(new URL(route.request().url()).searchParams) }));
    // While gate is set, mark overlays are held, so rows stay pending.
    let gate = null;
    await context.route(u => new URL(u).pathname.endsWith('/fs/git-marks'), async route => {
      if (gate) await gate;
      // A held request of a page that has since navigated away is gone.
      await route.continue().catch(() => {});
    });
    const page = await context.newPage(), errors = [];
    applyDefaultTimeouts(page);
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push('console: ' + m.text()); });

    const DIR_ROWS = '.fdirectory .fentry', TREE_ROWS = '.ftree .fr[data-path]';
    const entry = p => page.locator(`.fdirectory .fentry[data-entry="${p}"]`);
    const treeRow = p => page.locator(`.ftree .fr[data-path="${p}"]`);
    async function mount({ root = '', dir = '', view = 'details', w = 1100 }) {
      await page.goto(`${base}/__fgm?${new URLSearchParams({ root, dir, view, w })}`);
    }
    async function settled(selector) {
      await page.waitForFunction(s => {
        const rows = [...document.querySelectorAll(s)];
        return rows.length > 0 && rows.every(n => n.getAttribute('data-marks') !== 'pending');
      }, selector);
    }
    const measure = selector => page.evaluate(s => [...document.querySelectorAll(s)].map(n => {
      const box = e => { if (!e) return null; const r = e.getBoundingClientRect(); return { x: r.x, y: r.y, r: r.right, b: r.bottom, h: r.height }; };
      const g = n.querySelector('.gmk'), fn = n.querySelector('.fn');
      return {
        path: n.getAttribute('data-entry') || n.getAttribute('data-path'), marks: n.getAttribute('data-marks'),
        column: n.closest('.fcolumn') ? n.closest('.fcolumn').getAttribute('data-column') : null,
        level: n.getAttribute('aria-level'), pad: parseFloat(getComputedStyle(n).paddingLeft),
        row: box(n), gmk: box(g), name: box(fn), cut: fn.scrollWidth > fn.clientWidth,
        chevron: box(n.querySelector('.fcolumn-chevron')), lead: box(n.querySelector('.ch')), first: n.firstElementChild.getAttribute('class'),
        text: g ? (g.classList.contains('dot') ? '*' : g.textContent) : null,
        title: g ? g.title : '', description: n.getAttribute('aria-description'),
      };
    }), selector);
    const short = p => p.length > 34 ? p.slice(0, 31) + '...' : p;
    const n1 = v => Math.round(v * 10) / 10;
    function report(what, rows) {
      console.log(`GEOMETRY ${what}\n` + rows.map(r => `  ${short(r.path)} marks=${r.marks} row=${n1(r.row.y)}..${n1(r.row.b)} name.x=${n1(r.name.x - r.row.x)} name.y=${n1(r.name.y)}..${n1(r.name.b)}` +
        (r.gmk ? ` gmk=${JSON.stringify(r.text)} x=${n1(r.gmk.x - r.row.x)} y=${n1(r.gmk.y)}..${n1(r.gmk.b)}` : ' gmk=none') +
        (r.lead ? ` first=${r.first} ch.x=${n1(r.lead.x - r.row.x)}` : '')).join('\n'));
    }
    const mid = b => (b.y + b.b) / 2;
    const spread = values => values.length ? Math.max(...values) - Math.min(...values) : 0;
    // Grid rows (Miller and details): one 22px line, one name x, marks clear
    // of the name and the chevron.
    function gridRows(cause, what, rows) {
      report(what, rows);
      for (const r of rows) {
        const at = `${what}: ${short(r.path)}`;
        expect(cause, Math.abs(r.row.h - 22) < 0.5, `${at} row height ${r.row.h}`);
        expect(cause, Math.abs(mid(r.name) - mid(r.row)) <= 2, `${at} name off the row's middle by ${n1(mid(r.name) - mid(r.row))}`);
        if (!r.gmk) continue;
        expect(cause, r.gmk.y >= r.row.y - 0.5 && r.gmk.b <= r.row.b + 0.5, `${at} mark ${n1(r.gmk.y)}..${n1(r.gmk.b)} outside row ${n1(r.row.y)}..${n1(r.row.b)}`);
        expect(cause, Math.abs(mid(r.gmk) - mid(r.name)) <= 2, `${at} mark off the name's line by ${n1(mid(r.gmk) - mid(r.name))}`);
        expect(cause, r.name.r <= r.gmk.x + 0.5, `${at} mark overlaps the name (name right ${n1(r.name.r)}, mark left ${n1(r.gmk.x)})`);
        expect(cause, r.gmk.r <= r.row.r + 0.5, `${at} mark past the row's right edge`);
        if (r.chevron) expect(cause, r.gmk.r <= r.chevron.x + 0.5, `${at} mark overlaps the chevron`);
      }
      expect(cause, spread(rows.map(r => r.name.x - r.row.x)) < 0.5, `${what}: name x differs between rows`);
      for (const column of new Set(rows.map(r => r.column))) {
        const marked = rows.filter(r => r.column === column && r.gmk);
        expect(cause, spread(marked.map(r => r.gmk.r - r.row.x)) < 0.5, `${what}: marks do not share a right edge`);
      }
    }
    // Tree rows: the chevron leads, nothing pushes the content right.
    function treeRows(what, rows) {
      report(what, rows);
      for (const r of rows) {
        const at = `${what}: ${short(r.path)}`;
        expect('iv', r.first === 'ch', `${at} first child is ${r.first}`);
        expect('iv', Math.abs(r.lead.x - r.row.x - r.pad) < 0.5, `${at} content pushed ${n1(r.lead.x - r.row.x - r.pad)}px right`);
        expect('iv', Math.abs(r.row.h - 22) < 0.5, `${at} row height ${r.row.h}`);
        if (r.gmk) expect('iv', r.name.r <= r.gmk.x + 0.5 && Math.abs(mid(r.gmk) - mid(r.name)) <= 3, `${at} mark overlaps or leaves the name's line`);
      }
      for (const level of new Set(rows.map(r => r.level)))
        expect('iv', spread(rows.filter(r => r.level === level).map(r => r.name.x - r.row.x)) < 0.5, `${what}: name x differs at level ${level}`);
    }
    const marksOf = (rows, folder) => Object.fromEntries(rows.filter(r => r.gmk).map(r => [folder ? r.path.slice(folder.length + 1) : r.path, r.text]));
    function sameMarks(cause, what, got, want) {
      const sorted = o => JSON.stringify(Object.keys(o).sort().map(k => [k, o[k]]));
      expect(cause, sorted(got) === sorted(want), `${what}: marks ${sorted(got)}, want ${sorted(want)}`);
    }
    function described(what, rows) {
      for (const r of rows.filter(r => r.gmk)) expect('v', !!r.title && r.description === r.title, `${what}: ${short(r.path)} mark title ${JSON.stringify(r.title)} / aria-description ${JSON.stringify(r.description)}`);
    }
    async function noOverflow(what) {
      const bad = await page.evaluate(() => {
        const box = document.querySelector('.fdirectory'), edge = box.getBoundingClientRect().right, bad = [];
        if (box.scrollWidth > box.clientWidth) bad.push(['.fdirectory', box.scrollWidth, box.clientWidth]);
        box.querySelectorAll('.fentry, .fdetail-head').forEach(n => {
          if (n.scrollWidth > n.clientWidth || n.getBoundingClientRect().right > edge + 0.5) bad.push([n.getAttribute('data-entry') || n.className, n.scrollWidth, n.clientWidth]);
        });
        return bad;
      });
      expect('geo', !bad.length, `${what}: horizontal overflow ${JSON.stringify(bad)}`);
    }
    async function shot(name, selector = '.fpane') {
      if (!shots) return;
      await page.mouse.move(0, 0);
      await page.evaluate(() => { if (document.activeElement) document.activeElement.blur(); });
      await page.locator(selector).screenshot({ path: path.join(shots, name + '.png') });
    }

    // --- marks that are unavailable (outside) or absent (plain folder) -------
    for (const scene of [
      { name: 'outside', root: OUTSIDE, dir: 'sub', top: '', expand: 'sub', inside: 'sub/inner.txt', only: 'outside-only.txt', state: 'unavailable', cause: 'i' },
      { name: 'plain', root: '', dir: 'plain', top: 'plain', expand: 'plain', inside: 'plain/inner/x.txt', only: 'plain/file.txt', state: 'ready', cause: 'i' },
    ]) {
      const bare = async (what, selector) => {
        const rows = await measure(selector);
        assert(rows.every(r => r.marks === scene.state), `${what}: data-marks ${JSON.stringify(rows.map(r => r.marks))}, want ${scene.state}`);
        expect(scene.cause, !rows.some(r => r.gmk), `${what}: ${rows.filter(r => r.gmk).length} of ${rows.length} ${scene.state} rows hold a .gmk (${JSON.stringify([...new Set(rows.map(r => r.text))])})`);
        return rows;
      };
      // Miller: the chain's last column is the folder itself.
      await mount({ root: scene.root, dir: scene.name === 'outside' ? 'sub' : 'plain/inner', view: 'column' });
      await entry(scene.inside).waitFor();
      await settled(DIR_ROWS);
      await shot(`${scene.name}-miller`);
      const columnRows = (await measure(DIR_ROWS)).filter(r => scene.name === 'outside' || r.column !== '');
      expect(scene.cause, !columnRows.some(r => r.gmk), `${scene.name} miller: ${columnRows.filter(r => r.gmk).length} of ${columnRows.length} rows hold a .gmk`);
      assert(columnRows.every(r => r.marks === scene.state), `${scene.name} miller data-marks ${JSON.stringify(columnRows.map(r => r.marks))}`);
      gridRows('ii', `${scene.name} miller`, columnRows);

      for (const view of ['details', 'list', 'icon', 'gallery']) {
        for (const w of view === 'details' ? [1100, 460, 340] : [1100]) {
          await mount({ root: scene.root, dir: scene.top, view, w });
          await entry(scene.only).waitFor();
          await settled(DIR_ROWS);
          if (view === 'details' && w !== 460) await shot(`${scene.name}-details-${w === 1100 ? 'wide' : 'narrow'}`);
          const rows = await bare(`${scene.name} ${view} ${w}px`, DIR_ROWS);
          if (view === 'details') { gridRows('iii', `${scene.name} details ${w}px`, rows); await noOverflow(`${scene.name} details ${w}px`); }
        }
      }

      await mount({ root: scene.root, dir: '', view: 'details' });
      await treeRow(scene.expand).click();
      await treeRow(scene.expand + '/' + (scene.name === 'outside' ? 'deeper' : 'inner')).waitFor();
      await settled(TREE_ROWS);
      await shot(`${scene.name}-tree`, '.ftree');
      let rows = await measure(TREE_ROWS);
      if (scene.name === 'plain') rows = rows.filter(r => r.path === 'plain' || r.path.startsWith('plain/'));
      assert(rows.every(r => r.marks === scene.state || r.path === 'plain'), `${scene.name} tree data-marks ${JSON.stringify(rows.map(r => r.marks))}`);
      expect(scene.cause, !rows.some(r => r.gmk), `${scene.name} side tree: ${rows.filter(r => r.gmk).length} of ${rows.length} rows hold a .gmk`);
      treeRows(`${scene.name} tree`, rows);
    }

    // --- real marks in a repository ------------------------------------------
    const repoRows = async () => (await measure(DIR_ROWS)).filter(r => r.path.startsWith('repo/') && r.path.split('/').length === 2);
    async function repoScene(what, opts, cause) {
      await mount({ dir: 'repo', ...opts });
      await entry('repo/mod.txt').waitFor();
      if (opts.view === 'column') await entry('plain').waitFor();
      await settled(DIR_ROWS);
      const rows = await repoRows();
      sameMarks(cause, what, marksOf(rows, 'repo'), REPO_MARKS);
      described(what, rows);
      return rows;
    }
    await repoScene('repo miller', { view: 'column' }, 'b');
    await shot('repo-miller');
    const millerRows = await measure(DIR_ROWS);
    gridRows('ii', 'repo miller', millerRows);
    // The last column takes the spare width, so long names are only cut off in
    // a pane with room for two minimum columns.
    await repoScene('repo miller narrow', { view: 'column', w: 440 }, 'b');
    const narrowRows = await measure(DIR_ROWS);
    gridRows('ii', 'repo miller narrow', narrowRows);
    expect('ii', narrowRows.some(r => r.path === 'repo/' + LONG_DIR && r.cut) && narrowRows.some(r => r.path === 'repo/' + LONG_MOD && r.cut), 'repo miller narrow: long names are not cut off');
    for (const w of [1100, 460, 340]) {
      const rows = await repoScene(`repo details ${w}px`, { view: 'details', w }, 'b');
      if (w !== 460) await shot(`repo-details-${w === 1100 ? 'wide' : 'narrow'}`);
      gridRows('iii', `repo details ${w}px`, rows);
      await noOverflow(`repo details ${w}px`);
      if (w === 340) expect('iii', rows.some(r => r.path === 'repo/' + LONG_MOD && r.cut), 'repo details 340px: the long name is not cut off');
    }

    // Side tree with the repository expanded.
    await mount({ dir: '', view: 'details' });
    await treeRow('repo').click();
    await treeRow('repo/changed').waitFor();
    await entry('repo/mod.txt').waitFor();
    await settled(TREE_ROWS);
    await shot('repo-tree', '.ftree');
    let tree = await measure(TREE_ROWS);
    sameMarks('b', 'repo side tree', marksOf(tree), TREE_MARKS);
    treeRows('repo tree', tree);

    // --- re-renders keep the marks (the listing is already ready) -------------
    async function afterRender(what) {
      await settled(DIR_ROWS);
      const rows = await repoRows();
      sameMarks('v', what, marksOf(rows, 'repo'), REPO_MARKS);
      described(what, rows);
    }
    await repoScene('before re-render', { view: 'details' }, 'b');
    for (const view of ['column', 'details', 'list', 'icon', 'gallery', 'details']) {
      await page.locator('.fview-modes button').nth(VIEWS.indexOf(view)).click();
      await page.locator(`.fdirectory[data-view="${view}"]`).waitFor();
      await afterRender(`after switching to ${view}`);
    }
    await page.locator('.fdetail-head .fh[data-sort="name"]').click();
    await afterRender('after sorting by name');

    // A deleted entry makes the overlay take the full re-render path.
    await mount({ dir: 'repo-del', view: 'details' });
    await entry('repo-del/gone.txt').waitFor();
    await settled(DIR_ROWS);
    sameMarks('v', 'listing with a deleted entry', marksOf((await measure(DIR_ROWS)), 'repo-del'), { 'gone.txt': 'D', 'mod.txt': 'M' });

    // --- git -> non-git -> git ------------------------------------------------
    await mount({ dir: '', view: 'details' });
    await treeRow('repo').click();
    await entry('repo/mod.txt').waitFor();
    await settled(DIR_ROWS);
    await treeRow('plain').click();
    await entry('plain/file.txt').waitFor();
    await settled(DIR_ROWS);
    await settled(TREE_ROWS);
    let plain = await measure(DIR_ROWS);
    expect('c', !plain.some(r => r.gmk), `after leaving the repository the plain listing holds ${plain.filter(r => r.gmk).length} .gmk`);
    tree = await measure(TREE_ROWS);
    assert.equal(await treeRow('repo').getAttribute('aria-expanded'), 'true', 'the repository stays expanded in the side tree');
    sameMarks('c', 'side tree after leaving the repository', marksOf(tree), TREE_MARKS);
    await page.evaluate(() => window.api.navigate('repo'));
    await entry('repo/mod.txt').waitFor();
    await afterRender('after returning to the repository');

    await mount({ dir: 'repo', view: 'column' });
    await entry('repo/mod.txt').waitFor();
    await entry('plain').click();
    await entry('plain/file.txt').waitFor();
    await settled(DIR_ROWS);
    plain = await measure(DIR_ROWS);
    expect('c', !plain.some(r => r.gmk), `miller after leaving the repository holds ${plain.filter(r => r.gmk).length} .gmk`);

    // --- pending: the '…' shares the mark slot --------------------------------
    for (const [view, w] of [['column', 1100], ['details', 1100], ['details', 460], ['details', 340]]) {
      let release;
      gate = new Promise(resolve => { release = resolve; });
      await mount({ dir: 'repo', view, w });
      await entry('repo/mod.txt').waitFor();
      if (view === 'column') await entry('plain').waitFor();
      const rows = await measure(DIR_ROWS);
      assert(rows.every(r => r.marks === 'pending'), 'rows are pending while the overlay is held');
      expect('pending', rows.every(r => r.text === '…'), `${view} ${w}px: pending rows without '…'`);
      gridRows(view === 'column' ? 'ii' : 'iii', `pending ${view} ${w}px`, rows);
      if (view === 'details' && w === 1100) {
        const pendingTree = await measure(TREE_ROWS);
        assert(pendingTree.length && pendingTree.every(r => r.marks === 'pending'), 'tree rows are pending while the overlay is held');
        await shot('pending-tree', '.ftree');
        treeRows('pending tree', pendingTree);
      }
      release();
      gate = null;
      await settled(DIR_ROWS);
    }

    // --- failed or late mark answers -------------------------------------------
    const quiet = errors.length;
    const asked = [];
    let onMarks = null;
    await context.route(u => new URL(u).pathname.endsWith('/fs/git-marks'), async route => {
      const url = new URL(route.request().url());
      asked.push(url.searchParams.get('dir') || '');
      if (onMarks) await onMarks(route, url);
      else await route.fallback();
    });
    const pendingCount = () => page.evaluate(() => document.querySelectorAll('.fdirectory [data-marks="pending"]').length);

    // A folder deleted between its listing and its marks request is one
    // listing's problem: it is not asked again, and other folders keep marks.
    await mount({ dir: '', view: 'details' });
    await entry('vanish').waitFor();
    await settled(DIR_ROWS);
    let answer = '';
    onMarks = async (route, url) => {
      if (url.searchParams.get('dir') !== 'vanish') return route.fallback();
      const listed = await (await context.request.get(`${base}/s/livesession/fs/list?dir=vanish&marks=0`)).json();
      fs.rmSync(listed.abs, { recursive: true });
      const response = await route.fetch();
      answer = `${response.status()} ${(await response.text()).trim()}`;
      await route.fulfill({ response });
    };
    await page.evaluate(() => window.api.navigate('vanish'));
    await entry('vanish/file.txt').waitFor();
    await settled(DIR_ROWS);
    assert.equal(answer, '404 not found', 'the deleted folder is refused by the handler');
    for (const view of ['list', 'details']) await page.locator('.fview-modes button').nth(VIEWS.indexOf(view)).click();
    await page.evaluate(() => window.api.navigate('repo'));
    await entry('repo/mod.txt').waitFor();
    await settled(DIR_ROWS);
    sameMarks('gone', 'repository after a deleted folder', marksOf(await repoRows(), 'repo'), REPO_MARKS);
    await page.evaluate(() => window.api.navigate('vanish'));
    await entry('vanish/file.txt').waitFor();
    await settled(DIR_ROWS);
    expect('gone', asked.filter(d => d === 'vanish').length === 1, `the deleted folder was asked ${asked.filter(d => d === 'vanish').length} times`);

    // A daemon without the route answers the router's own 404: ask once, then
    // leave marks off for the whole explorer.
    asked.length = 0;
    onMarks = async (route, url) => {
      url.pathname += '-absent';
      const response = await route.fetch({ url: url.toString() });
      await route.fulfill({ response });
    };
    await mount({ dir: '', view: 'details' });
    await entry('repo').waitFor();
    await settled(DIR_ROWS);
    await page.evaluate(() => window.api.navigate('repo'));
    await entry('repo/mod.txt').waitFor();
    await settled(DIR_ROWS);
    expect('old', asked.length === 1, `a missing route was asked ${asked.length} times: ${JSON.stringify(asked)}`);
    expect('old', !(await repoRows()).some(r => r.gmk || r.marks !== 'unavailable'), 'rows without the route are unavailable and unmarked');
    onMarks = null;

    // The pane hides after the answer and before the repaint it scheduled: no
    // row may still wait when the pane comes back without a refresh.
    let release;
    gate = new Promise(resolve => { release = resolve; });
    await mount({ dir: 'repo-del', view: 'details' });
    await entry('repo-del/mod.txt').waitFor();
    assert(await pendingCount() > 0, 'rows are pending while the overlay is held');
    await page.evaluate(() => {
      window.__frames = [];
      window.__raf = window.requestAnimationFrame;
      window.requestAnimationFrame = fn => window.__frames.push(fn);
    });
    release();
    gate = null;
    // Timer polling: the default polls on the frame source replaced above.
    await page.waitForFunction(() => window.__frames.some(fn => String(fn).includes('marksReconcile')), null, { polling: 20 });
    await page.evaluate(() => {
      window.api.hidden();
      window.requestAnimationFrame = window.__raf;
      window.__frames.forEach(fn => fn(performance.now()));
      window.api.shown({ refresh: false });
    });
    const stale = await pendingCount();
    expect('hidden', stale === 0, `${stale} rows still pending after the pane came back`);

    // Chromium logs each refused request; nothing else may be new.
    const unexpected = errors.splice(quiet).filter(e => !/status of 404/.test(e));
    errors.push(...unexpected);

    assert.deepEqual(errors, [], 'no page or console errors');
    if (failures.length) {
      const byCause = {};
      for (const f of failures) { const c = f.slice(1, f.indexOf(']')); byCause[c] = (byCause[c] || 0) + 1; }
      console.log(`FAILURES by cause: ${JSON.stringify(byCause)}\n` + failures.join('\n'));
    }
    assert.equal(failures.length, 0, `${failures.length} mark/geometry failures, first: ${failures[0]}`);
    console.log('PASS: no placeholder where marks are absent; marks stay on one 22px line at every width, survive re-renders and navigation');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
