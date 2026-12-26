// Offline Chromium coverage over the shipped explorer fragments.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');
const tables = path.resolve(__dirname, '../../wsi18n/tables');
(async () => {
  const browser = await chromium.launch({ headless: true });
  const page = await browser.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    const css = readAssetSource('wswhiteboard', 'page.css') + readAssetSource('wsdashboard', 'dashboard.css');
    const source = readAssetSource('wsdashboard', 'files.js');
    async function mount(options = {}) {
      await page.setContent('<style>' + css + '</style><section class="fpane" style="width:700px;height:500px"></section>');
      await page.evaluate(options => {
        window.wsT = (key, ...args) => (window.labels[key] || key).replace(/\{(\d+)\}/g, (_, n) => args[n]);
        window.wsTn = window.wsT;
        window.WsCards = { icon: () => '<svg width="16" height="16"></svg>', register() {} };
        window.requests = []; window.entries = [{ name: 'src', dir: true }];
        window.failStatus = 0; window.failBody = ''; window.lastSelection = null;
        window.fetch = async (url, init = {}) => {
          const u = new URL(url, 'http://fixture');
          requests.push({ url: u.pathname, method: init.method || 'GET', body: init.body && JSON.parse(init.body) });
          if (u.pathname.endsWith('/mkdir')) {
            if (window.failStatus) return { ok: false, status: window.failStatus, text: async () => window.failBody };
            const body = JSON.parse(init.body);
            window.entries.push({ name: body.name, dir: true, ign: body.name === 'ignored' });
            return { ok: true };
          }
          return { ok: true, json: async () => ({ root: options.root || '/project', session: !options.root, name: 'project', abs: options.root || '/project', sep: '/', dir: u.searchParams.get('dir') || '', entries: window.entries.slice() }) };
        };
      }, options);
      await page.evaluate(labels => { window.labels = labels; }, JSON.parse(fs.readFileSync(path.join(tables, (options.lang || 'en') + '.json'))));
      await page.addScriptTag({ content: source });
      await page.evaluate(options => {
        const pane = document.querySelector('.fpane');
        window.api = WsFiles.create(pane, {
          rid: options.picker ? 'host0' : 'fixture', local: options.local !== false,
          directoriesOnly: !!options.picker, post: options.noPost ? null : function () {},
          location: { root: options.root || '', dir: options.dir || '' },
          onSelection: s => { window.lastSelection = s; },
          attachment: options.picker ? function (slot, api) {
            const b = slot.appendChild(document.createElement('button')); b.className = 'picker-select';
            api.on('selection', s => { b.textContent = s ? s.absolute : ''; b.disabled = !s; });
          } : undefined
        }); api.shown();
      }, options);
      await page.waitForFunction(() => !!document.querySelector('.fentry'));
    }
    async function create(name) {
      await page.locator('.fnew-folder').click();
      assert(await page.locator('.fmkdir input').evaluate(n => n === document.activeElement));
      await page.locator('.fmkdir input').fill(name);
      await page.locator('.fmkdir input').press('Enter');
    }
    async function assertNewFolderButton() {
      const button = page.locator('.fnew-folder');
      const expected = await page.evaluate(() => labels['js.files.mkdir']);
      assert.equal(await button.getAttribute('aria-label'), expected);
      assert.equal(await button.getAttribute('title'), expected);
      assert.equal(await button.locator('span:visible').count(), 0);
      assert.equal((await button.textContent()).trim(), '');
      assert.equal(await button.locator('svg').count(), 1);
      const geometry = await button.evaluate(node => {
        const row = node.closest('.fsrow');
        const buttonRect = node.getBoundingClientRect();
        const rowRect = row.getBoundingClientRect();
        const rowStyle = getComputedStyle(row);
        return {
          buttonTop: buttonRect.top,
          buttonBottom: buttonRect.bottom,
          rowTop: rowRect.top,
          rowBottom: rowRect.bottom,
          buttonRight: buttonRect.right,
          rowContentRight: rowRect.right - parseFloat(rowStyle.paddingRight) - parseFloat(rowStyle.borderRightWidth)
        };
      });
      assert(geometry.buttonTop >= geometry.rowTop && geometry.buttonBottom <= geometry.rowBottom,
        'new-folder button is vertically clipped: ' + JSON.stringify(geometry));
      assert(Math.abs(geometry.buttonRight - geometry.rowContentRight) <= 1,
        'new-folder button is not flush with the fsrow content edge: ' + JSON.stringify(geometry));
    }
    for (const [view, index] of [['details', 0], ['list', 1], ['icon', 2], ['column', 4]]) {
      await mount({ root: '/alternate', dir: 'src' });
      await assertNewFolderButton();
      await page.locator('.fview-modes button').nth(index).click();
      await create('new-' + view);
      const row = page.locator('.fdirectory [data-entry="src/new-' + view + '"]');
      await row.waitFor();
      assert.equal(await row.getAttribute('aria-selected'), 'true');
      assert(await row.evaluate(n => n === document.activeElement));
      const request = await page.evaluate(() => requests.find(r => r.method === 'POST'));
      assert.deepEqual(request, { url: '/s/fixture/fs/mkdir', method: 'POST', body: { root: '/alternate', dir: 'src', name: 'new-' + view } });
      assert.equal(await page.evaluate(() => lastSelection.path), 'src/new-' + view);
    }
    console.log('PASS: details/list/grid/Miller refresh, selection, focus, alternate root and nested dir');
    await mount({ picker: true, root: '/home', noPost: true });
    await assertNewFolderButton();
    await create('picked');
    await page.waitForFunction(() => document.querySelector('.picker-select').textContent === '/home/picked');
    assert.equal(await page.locator('.picker-select').isDisabled(), false);
    assert.equal(await page.evaluate(() => requests.find(r => r.method === 'POST').url), '/s/host0/fs/mkdir');
    console.log('PASS: local folder picker without post hook updates footer selection');
    // The daemon's error text wins; the localized text per status is the
    // fallback for a response that carries none.
    const serverError = JSON.stringify({ error: 'raw backend English', code: 'test' });
    for (const [status, key] of [[409, 'js.files.mkdir.exists'], [400, 'js.files.mkdir.invalid'], [403, 'js.files.mkdir.refused'], [500, 'js.files.failed']]) {
      for (const body of [serverError, '']) {
        await mount(); await page.evaluate(([status, body]) => { window.failStatus = status; window.failBody = body; }, [status, body]);
        await create('keep input');
        const want = body ? 'raw backend English' : await page.evaluate(key => labels[key], key);
        await page.waitForFunction(want => document.querySelector('.fmkdir .fmkdir-error').textContent === want, want);
        assert.equal(await page.locator('.fmkdir input').inputValue(), 'keep input');
        assert(await page.locator('.fmkdir input').evaluate(n => n === document.activeElement));
        await page.locator('.fmkdir input').press('Escape');
        assert.equal(await page.locator('.fmkdir').isVisible(), false);
        assert.equal(await page.evaluate(() => requests.filter(r => r.method === 'POST').length), 1);
      }
    }
    console.log('PASS: 400/403/409/500 show the server text or the localized fallback, preserving input and focus; Escape cancels');
    await mount();
    await create('../bad');
    assert.equal(await page.evaluate(() => requests.filter(r => r.method === 'POST').length), 0);
    await page.locator('.fmkdir input').press('Escape');
    await create('session-folder');
    await page.waitForFunction(() => !!document.querySelector('[data-entry="session-folder"]'));
    assert.deepEqual(await page.evaluate(() => requests.find(r => r.method === 'POST').body), { dir: '', name: 'session-folder' });
    console.log('PASS: invalid segment rejected locally; session request omits root');
    await mount();
    await page.locator('.fhd button').nth(2).click();
    await page.locator('.fpop input[type=checkbox]').nth(0).uncheck();
    await page.locator('.fhd button').nth(2).click();
    await create('ignored');
    await page.locator('.fdirectory [data-entry="ignored"]').waitFor();
    assert.equal(await page.locator('.fdirectory [data-entry="ignored"]').getAttribute('aria-selected'), 'true');
    await page.locator('.fhd button').nth(2).click();
    await page.locator('.fpop input[type=checkbox]').nth(1).check();
    await page.locator('.fhd button').nth(2).click();
    await create('.hidden');
    await page.locator('.fdirectory [data-entry=".hidden"]').waitFor();
    console.log('PASS: ignored and dot folders remain visible and selected after creation');
    for (const opts of [{ local: false }, { noPost: true }]) {
      await mount(opts);
      assert.equal(await page.locator('.fnew-folder').isVisible(), false);
    }
    for (const lang of fs.readdirSync(tables).filter(n => n.endsWith('.json'))) {
      const table = JSON.parse(fs.readFileSync(path.join(tables, lang)));
      for (const key of ['js.files.mkdir', 'js.files.mkdir.name', 'js.files.mkdir.create', 'js.files.mkdir.cancel', 'js.files.mkdir.invalid', 'js.files.mkdir.exists', 'js.files.mkdir.refused', 'js.files.mkdir.refresh']) assert(table[key], lang + ': ' + key);
    }
    await mount({ lang: 'ko' });
    assert.equal(await page.locator('.fnew-folder').getAttribute('aria-label'), '새 폴더');
    assert.equal(await page.locator('.fnew-folder').getAttribute('title'), '새 폴더');
    assert.equal(await page.locator('.fnew-folder span:visible').count(), 0);
    assert.equal((await page.locator('.fnew-folder').textContent()).trim(), '');
    assert.equal(await page.locator('.fnew-folder svg').count(), 1);
    assert(await page.locator('.fnew-folder').evaluate(n => n.previousElementSibling.classList.contains('fview-modes')));
    assert.deepEqual(errors, []);
    console.log('PASS: remote/read-only gates, all 11 locale keys and Korean toolbar label; no page errors');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
