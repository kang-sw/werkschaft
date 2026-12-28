// Run by TestHTTPAuthCaptureBrowser against an isolated fixture daemon.
// argv: <base> <control url> <mockup index.html> <shots dir|"">
// Drives Settings → HTTP Auth Store, the registration modal, the lead request
// cards, and the session slot grants with real input, then checks the result
// through the Go test's control server. With a shots dir it also composes
// side-by-side sheets against the approved mockup. Secrets are synthetic, come
// from the control server, and must appear only in the /save request body.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, control, mockup, shots] = process.argv.slice(2);

const API = '/api/http-auth';
const HINT = {
  ko: '이 빌드에는 GitHub.com 기기 로그인이 구성되어 있지 않습니다. 대신 개인 액세스 토큰을 사용하세요.',
  de: 'Die GitHub.com-Geräteanmeldung ist in diesem Build nicht konfiguriert. Verwenden Sie stattdessen ein persönliches Zugriffstoken.'
};
const CONFLICT = 'openrouter 이름 또는 별칭을 사용하는 슬롯이 이미 있습니다. 충돌하는 슬롯을 삭제하거나, 별칭만 겹치면 별칭을 변경하세요.';
const CHOICES = {
  harnesses: [{
    harness: 'claude', lead: true, available: true, whiteboard_sidecar: true, dashboard_control: true,
    computer_use_access: true, curl_slots: true, user_message_pre_router: true,
    models: [{ id: 'claude-opus-4-7' }], efforts: ['low', 'high'],
    permission_modes: ['auto', 'plan'], permission_levels: ['read-only', 'workdir-write', 'full']
  }],
  last: { harness: 'claude' }
};
const VIEW = { width: 1440, height: 1500 };
const ha = key => `.d-ha-modal [data-ha="${key}"]`;
const secretIn = kind => `.d-ha-modal [data-ha-secret="${kind}"]`;

async function ctl(p, method = 'GET') {
  const res = await fetch(control + p, { method });
  assert.equal(res.status, 200, `control ${p.split('?')[0]}`);
  return res.json();
}

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const seed = await ctl('/seed');
  const T = seed.typed;
  const secrets = [...Object.values(seed.typed), ...Object.values(seed.held)];
  const leaked = text => secrets.some(s => text.includes(s));
  const problems = [], posts = [], reads = [], authorize = [], layout = [], sheets = [];
  let failSave = false, checked = 0;

  // Name resolution is off as well: a redirect is not re-intercepted by a
  // Playwright route, so this is what keeps the run on loopback.
  const browser = await chromium.launch({ headless: true, args: ['--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1'] });
  try {
    async function open(lang, colorScheme = 'dark') {
      const context = await browser.newContext({ viewport: VIEW, colorScheme, locale: lang === 'ko' ? 'ko-KR' : 'de-DE' });
      applyDefaultTimeouts(context);
      await context.addCookies([{ name: 'ws_dashboard_lang', value: lang, url: base }]);
      await context.addInitScript(() => {
        try { Object.getPrototypeOf(navigator.serviceWorker).register = async () => { throw new Error('No service workers in fixture'); }; } catch { /* sandboxed frame */ }
      });
      context.on('request', req => {
        const url = new URL(req.url());
        if (/^https?:$/.test(url.protocol) && url.origin !== base) problems.push('external request to ' + url.host);
        if (leaked(req.url()) && url.pathname !== API + '/oauth/callback') problems.push('secret in a request URL: ' + url.pathname);
        if (req.method() !== 'POST') return;
        posts.push(url.pathname);
        if ((req.postData() || '').includes(seed.held.account)) problems.push('Account key in POST ' + url.pathname);
        if (leaked(req.postData() || '') && url.pathname !== API + '/save') problems.push('secret posted to ' + url.pathname);
      });
      context.on('response', res => {
        const p = new URL(res.url()).pathname;
        if (!p.startsWith(API) && !p.startsWith('/agents/') && !p.startsWith('/api/account/')) return;
        // The page sees the stub consent page here, which carries the forge's
        // code; the route below checks the dashboard's own redirect.
        if (p.startsWith(API + '/oauth/authorize/')) return;
        // A page closed mid-response has no body left to read.
        reads.push(res.text().then(text => { checked++; if (leaked(text)) problems.push('secret in the response of ' + p); }, () => {}));
      });
      context.on('page', page => {
        page.on('console', m => { if (leaked(m.text())) problems.push('secret in the console'); });
        page.on('pageerror', e => problems.push('page error: ' + e.message));
      });
      await context.route('**/*', async route => {
        const url = new URL(route.request().url()), p = url.pathname;
        if (url.origin !== base) return route.abort();
        // The dashboard shell polls services outside this auth fixture.
        if (route.request().method() === 'GET') {
          if (p === '/api/locks') return route.fulfill({ json: { hosts: [], active: [], queued: [], history: [] } });
          if (p === '/api/alerts/history') return route.fulfill({ json: { rev: 0, entries: [], total_unread: 0, alarm_unread: 0, armed: [] } });
          if (p === '/tracker/stores') return route.fulfill({ json: { rev: 1, stores: [] } });
          if (p === '/s/livesession/exec/changes') return route.fulfill({ json: { cursor: 'empty', reset: true, upserts: [], removed: [] } });
          if (p === '/s/livesession/user-commands') return route.fulfill({ json: { commands: [] } });
          if (['/s/livesession/exec/jobs', '/s/livesession/composer-exec', '/s/livesession/cron'].includes(p)) return route.fulfill({ json: { jobs: [], enabled: false } });
        }
        if (p === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
        if (p === '/support/choices') return route.fulfill({ json: CHOICES, headers: { 'Cache-Control': 'no-store' } });
        if (p === '/api/ext/chat/plugins') return route.fulfill({ json: { plugins: [] } });
        if (p === API + '/save' && failSave) {
          failSave = false;
          return route.fulfill({ status: 503, json: { error: 'unavailable' } });
        }
        if (p.startsWith(API + '/oauth/authorize/')) {
          // Stand in for the forge's own consent page.
          const res = await route.fetch({ maxRedirects: 0 });
          if (leaked(JSON.stringify(res.headers()) + await res.text())) problems.push('secret in the authorize redirect');
          const to = new URL(res.headers().location), q = to.searchParams;
          authorize.push({ status: res.status(), origin: to.origin, path: to.pathname, client: q.get('client_id'), method: q.get('code_challenge_method'), redirect: q.get('redirect_uri') });
          const back = q.get('redirect_uri') + '?' + new URLSearchParams({ state: q.get('state'), code: T.pkce_code });
          return route.fulfill({ contentType: 'text/html', body: `<!doctype html><title>forge</title><a id="approve" href="${back.replace(/&/g, '&amp;')}">approve</a>` });
        }
        return route.continue();
      });
      return context;
    }

    const count = p => posts.filter(x => x === API + p).length;
    async function shot(target, name) {
      if (!shots) return '';
      const file = path.join(shots, name + '.png');
      await target.screenshot({ path: file, animations: 'disabled' });
      return file;
    }
    // Horizontal overflow and clipped text are reported, not failed: visual
    // gaps are the owner's call.
    async function measure(target, name) {
      layout.push(await target.evaluate((root, name) => {
        const r = root.getBoundingClientRect(), odd = [];
        for (const el of root.querySelectorAll('*')) {
          const b = el.getBoundingClientRect(), s = getComputedStyle(el);
          if (!b.width || !b.height || s.visibility === 'hidden') continue;
          const cls = '.' + String(el.className && el.className.baseVal === undefined ? el.className : el.tagName).trim().replace(/\s+/g, '.');
          if (b.right > r.right + 1 || b.left < r.left - 1) odd.push('outside ' + cls);
          else if (el.scrollWidth > el.clientWidth + 1 && s.overflowX !== 'visible' && el.clientWidth && el.tagName !== 'INPUT') odd.push('clipped ' + cls);
        }
        return { name, width: Math.round(r.width), overflow: root.scrollWidth - root.clientWidth, odd: [...new Set(odd)].slice(0, 8) };
      }, name));
    }
    // Layout contract at every width: the surface and its controls stay inside
    // the viewport sideways, nothing inside spills or is cut off, and the named
    // controls keep a usable size.
    async function fits(target, name, controls = []) {
      const bad = await target.evaluate((root, controls) => {
        const out = [], r = root.getBoundingClientRect(), vw = document.documentElement.clientWidth;
        const label = el => el.tagName.toLowerCase() + '.' + String(el.getAttribute('class') || '').trim().replace(/\s+/g, '.');
        if (r.left < -1 || r.right > vw + 1) out.push(`surface ${Math.round(r.left)}..${Math.round(r.right)} of ${vw}`);
        if (root.scrollWidth > root.clientWidth + 1) out.push(`scrolls sideways by ${root.scrollWidth - root.clientWidth}`);
        for (const el of root.querySelectorAll('*')) {
          const b = el.getBoundingClientRect(), s = getComputedStyle(el);
          if (!b.width || !b.height || s.visibility === 'hidden') continue;
          if (b.left < r.left - 1 || b.right > r.right + 1) out.push('outside ' + label(el));
          else if (el.tagName !== 'INPUT' && s.overflowX !== 'visible' && el.clientWidth && el.scrollWidth > el.clientWidth + 1) {
            const edge = b.left + el.clientLeft + el.clientWidth;
            const wide = [...el.querySelectorAll('*')].filter(c => c.getBoundingClientRect().right > edge + 1).slice(-1).map(label);
            out.push(`cut off ${label(el)} by ${el.scrollWidth - el.clientWidth} ${wide}`.trim());
          }
        }
        for (const selector of controls) {
          const found = [...root.querySelectorAll(selector)];
          if (!found.length) out.push('missing ' + selector);
          for (const el of found) {
            const b = el.getBoundingClientRect();
            if (b.width < 14 || b.height < 14) out.push(`${selector} is ${Math.round(b.width)}x${Math.round(b.height)}`);
            if (b.left < 0 || b.right > vw) out.push(selector + ' leaves the viewport');
          }
        }
        return [...new Set(out)];
      }, controls);
      assert.deepEqual(bad, [], name + ' layout');
    }
    const CARD = '[data-hs-openrouter]', REGISTER = CARD + ' [data-hs-register]';
    const STORE = ['[data-hs-sign-in]', '[data-hs-add]', '[data-hs-filter]', '[data-hs-search]', '.hs-slot', '.hs-ibtn', CARD, REGISTER];
    const MODAL = ['[data-ha="close"]', '[data-ha="save"]', '.d-ha-method', '.d-ha-vis button'];
    const QUEUE = ['.d-hire-x', '.d-hq-slot', '.d-hq-btn', '.d-hq-age'];
    // The curl keys start folded behind the summary bar and the shared count line.
    async function openSlots(panel) {
      for (const sel of ['.d-sc-curl-expand', '.d-sc-curl-shared-toggle']) {
        const el = panel.locator(sel);
        await el.waitFor();
        assert.equal(await el.getAttribute('aria-expanded'), 'false', sel + ' starts folded');
        assert.doesNotMatch(await el.innerText(), /js\.controls|\{\d+\}/);
        await el.click();
      }
    }
    // Slot names and targets stay readable beside their checkbox.
    async function slotsClear(panel, name) {
      await fits(panel.locator('.d-sc-curl'), name, ['.d-sc-curl-slot', '.d-sc-check', '.d-sc-curl-chip']);
      assert.deepEqual(await panel.locator('.d-sc-curl').evaluate(root => {
        const out = [];
        const hits = (a, b) => a.left < b.right - .5 && b.left < a.right - .5 && a.top < b.bottom - .5 && b.top < a.bottom - .5;
        const parent = root.closest('.d-session-controls').querySelector('[data-control="computerUse"]');
        const right = parent.getBoundingClientRect().right;
        const bar = root.querySelector('.d-sc-curl-bar');
        const expand = bar.querySelector('.d-sc-curl-expand').getBoundingClientRect();
        const store = bar.querySelector('.d-sc-curl-store').getBoundingClientRect();
        if (store.top >= expand.bottom || store.bottom <= expand.top) out.push('summary bar wraps');
        for (const row of root.querySelectorAll('[data-curl-slot]')) {
          if (row.getBoundingClientRect().right !== right) out.push('curl grant is misaligned');
          const check = row.querySelector('.d-sc-check').getBoundingClientRect();
          for (const el of row.parentElement.querySelectorAll('.d-sc-curl-target, .d-sc-curl-slot, .d-sc-hint')) {
            if ([...el.getClientRects()].some(b => hits(b, check))) out.push(el.textContent + ' under its checkbox');
          }
        }
        for (const chip of root.querySelectorAll('.d-sc-curl-chip')) {
          const range = document.createRange(), c = chip.getBoundingClientRect();
          range.selectNodeContents(chip);
          const t = range.getBoundingClientRect();
          if (t.top < c.top - 1 || t.bottom > c.bottom + 1) out.push(chip.textContent + ' spills out of its chip');
        }
        // A count may be a single digit, so it is held to one whole line, not a size.
        const counts = [...root.querySelectorAll('.d-sc-curl-counts')];
        if (!counts.length) out.push('no slot counts');
        for (const n of counts) {
          const range = document.createRange();
          range.selectNodeContents(n);
          const lines = new Set([...range.getClientRects()].map(b => Math.round(b.top)));
          if (lines.size !== 1 || n.scrollWidth > n.clientWidth + 1) out.push('count ' + JSON.stringify(n.textContent) + ' is broken up or cut off');
        }
        return out;
      }), [], name + ' overlaps');
    }
    // However the title wraps, close stays in the top right corner, clear of it.
    async function closeInCorner(modal, name) {
      assert.deepEqual(await modal.evaluate(root => {
        const m = root.getBoundingClientRect(), x = root.querySelector('[data-ha="close"]').getBoundingClientRect();
        const out = [];
        if (m.right - x.right > 20 || x.top - m.top > 20) out.push(`close is ${Math.round(m.right - x.right)} from the right, ${Math.round(x.top - m.top)} from the top`);
        for (const el of root.querySelectorAll('.d-ha-m-hd h3, .d-ha-m-hd .d-ha-src')) {
          const b = el.getBoundingClientRect();
          if (b.left < x.right && x.left < b.right && b.top < x.bottom && x.top < b.bottom) out.push(el.textContent + ' under close');
        }
        return out;
      }), [], name + ' close button');
    }
    async function clickToOpenModal(page, selector) {
      await page.locator(selector).click();
      await page.locator('.d-ha-modal .d-ha-m-ft').waitFor();
    }
    async function save(page) {
      await page.locator(ha('save') + ':enabled').click();
      await page.locator('.d-ha-scrim').waitFor({ state: 'detached' });
    }
    async function focused(store, selector, what) {
      await waitUntil(what + ' to take focus', () => store.locator(selector).evaluateAll(nodes =>
        nodes.length === 1 && nodes[0] === document.activeElement));
      assert.equal(await store.locator('.d-ha-scrim').count(), 0, what + ' opens no modal');
    }
    async function pressUntilReady(page, store, selector) {
      await store.locator(selector + ':enabled').hover();
      await page.mouse.down();
      await store.locator(selector + '[data-hold-state="ready"]').waitFor();
    }
    // One real hold on the dashed card: nothing is sent before the release,
    // then exactly one nonce and the save that spends it.
    async function register(page, store) {
      const minted = count('/registrations'), saved = count('/save');
      const ids = async () => (await ctl('/state')).slots.map(s => s.id).sort();
      const held = await ids();
      await pressUntilReady(page, store, REGISTER);
      assert.deepEqual(await ids(), held, 'nothing is stored before the release');
      assert.deepEqual([count('/registrations'), count('/save')], [minted, saved], 'nothing is sent before the release');
      const answer = p => page.waitForResponse(res => res.request().method() === 'POST' && res.url() === base + API + p);
      const [mint, save] = await Promise.all([answer('/registrations'), answer('/save'), page.mouse.up()]);
      assert.deepEqual(mint.request().postDataJSON(), {});
      const { nonce } = await mint.json();
      assert.ok(typeof nonce === 'string' && nonce, 'the registration mints a nonce');
      assert.deepEqual(save.request().postDataJSON(), {
        nonce, linked_provider: 'openrouter',
        profile: {
          slot: 'openrouter', alias: 'openrouter', visibility: 'explicit-grant',
          auth_method: 'bearer', target_url: 'https://openrouter.ai/',
        },
      });
      return {
        status: save.status(),
        once: () => assert.deepEqual([count('/registrations'), count('/save')], [minted + 1, saved + 1], 'one hold registers once'),
      };
    }
    const row = name => `.hs-row:has(.hs-slot:text-matches("(^|[^a-z0-9-])${name}$"))`;
    const slotRow = id => `.hs-row[data-slot-id="${id}"]`;
    async function openSettings(page) {
      await page.goto(base + '/settings?section=http_auth');
      const host = page.locator('#workflow-settings[open] #workflow-settings-card > iframe');
      await host.waitFor();
      const settings = await (await host.elementHandle()).contentFrame();
      await settings.locator('.hs-store[data-http-auth-store]').waitFor();
      await settings.locator(slotRow(seed.slots.github)).waitFor();
      return settings;
    }
    async function openSession(page) {
      await page.goto(base + '/s/livesession');
      await page.locator('#d-hq-badge').waitFor();
      const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await frame.waitForFunction(() => document.readyState === 'complete' && !!window.WsSessionControls);
      await frame.locator('#session-controls-trigger').click();
      const panel = frame.locator('#session-controls-popover [data-surface="composer"]');
      await panel.locator('.d-sc-curl-expand').waitFor();
      return { frame, panel };
    }
    const cards = page => page.locator('.d-hq-pop .d-hq-card');
    const card = id => `.d-hq-pop .d-hq-card[data-hq-id="${id}"]`;
    const cardKey = (act, id) => `.d-hq-pop [data-hq-key="${act}:${id}"]`;
    async function openQueue(page) {
      if (!await page.locator('.d-hq-pop').count()) await page.locator('#d-hq-badge').click();
      await cards(page).first().waitFor();
    }

    await require('./http-auth-surfaces.cjs')({
      open, base, seed, openSettings, openQueue, clickToOpenModal, cardKey, ha, secretIn, fits, count,
    });
    // --- 0. No Account key: the card only points at Account -----------------------
    // The Go test needs the Account key unchanged, so only this read is altered.
    const guided = await open('ko');
    const gp = await guided.newPage();
    await gp.route(url => url.pathname === API + '/slots', async route => {
      const res = await route.fetch();
      await route.fulfill({ response: res, json: { ...await res.json(), linked_key_configured: false } });
    });
    const beforeGuided = count('/registrations');
    const guide = await openSettings(gp);
    await guide.locator(CARD).waitFor();
    assert.equal(await guide.locator('[data-hs-register]').count(), 0, 'no registration without an Account key');
    await fits(guide.locator(CARD), 'guided card ko', ['[data-hs-account]']);
    await guide.locator(CARD + ' [data-hs-account]').click();
    await guide.locator('[data-settings-section="account"][aria-current="true"]').waitFor();
    const unset = guide.locator('[data-account-curl-chip="unset"]');
    await unset.waitFor();
    assert.equal(await unset.isDisabled(), true);
    assert.ok(await unset.evaluate(chip => document.activeElement !== document.body && document.activeElement.contains(chip)),
      'the jump lands on the Account OpenRouter row');
    assert.equal(count('/registrations'), beforeGuided);
    await gp.unrouteAll({ behavior: 'wait' });
    await guided.close();

    const real = {};
    const ko = await open('ko');
    const page = await ko.newPage();

    // --- 1. Settings store ----------------------------------------------------
    let store = await openSettings(page);
    assert.equal(await store.locator('.hs-row').count(), 7, 'only the seven seeded slots');
    assert.equal(await store.locator('.hs-row[data-linked]').count(), 0, 'an Account key alone creates no slot');
    real.settings = await shot(store.locator('.hs-store'), 'real-settings-ko');
    await measure(store.locator('.hs-store'), 'settings ko 1440');
    await fits(store.locator('.hs-store'), 'settings ko 1440', STORE);
    for (const [filter, rows] of [['shared', 1], ['explicit', 6], ['oauth', 3], ['all', 7]]) {
      await store.locator(`[data-hs-filter="${filter}"]`).click();
      await store.waitForFunction(n => document.querySelectorAll('.hs-row').length === n, rows);
    }
    assert.equal(await store.locator(CARD).count(), 1, 'the segment filters never hide the card');
    await store.locator('[data-hs-search]').fill('jira');
    await store.waitForFunction(() => document.querySelectorAll('.hs-row').length === 1);
    assert.equal(await store.locator(CARD).count(), 0, 'an unrelated search hides the card');
    await store.locator('[data-hs-search]').fill('');
    await store.waitForFunction(() => document.querySelectorAll('.hs-row').length === 7);

    // Add Slot offers no link. An ordinary openrouter slot on the same domain blocks the card.
    await clickToOpenModal(store, '[data-hs-add]');
    assert.equal(await store.locator(ha('link-openrouter')).count(), 0);
    assert.equal(await store.locator(ha('url')).isEditable(), true);
    await store.locator(ha('url')).fill('https://openrouter.ai/');
    await store.locator(ha('slot')).fill('openrouter');
    await store.locator(secretIn('value')).fill(T.bearer);
    await save(store);
    const manual = (await ctl('/state')).slots.find(s => s.slot === 'openrouter');
    await store.locator(slotRow(manual.id)).waitFor();
    const clash = await register(page, store);
    assert.equal(clash.status, 409);
    const alert = store.locator(CARD + ' [role="alert"]');
    await alert.waitFor();
    assert.equal(await alert.textContent(), CONFLICT);
    await store.locator(REGISTER + ':enabled').waitFor();
    assert.equal(await alert.textContent(), CONFLICT, 'the reload keeps the error');
    assert.equal(await store.locator(REGISTER).getAttribute('data-hold-state'), null);
    await fits(store.locator(CARD), 'conflict card ko', ['[data-hs-register]']);
    assert.equal(await store.locator('.hs-row[data-linked]').count(), 0);
    clash.once();
    await store.locator(`[data-hs-key="delete:${manual.id}"]`).click();
    await pressUntilReady(page, store, `[data-hs-key="hold:${manual.id}"]`);
    await page.mouse.up();
    await store.locator(slotRow(manual.id)).waitFor({ state: 'detached' });

    // The Account chip lands on the card, even one that a search had hidden.
    const create = '[data-account-curl-chip="create"]';
    const manage = '[data-account-curl-chip="manage"]';
    await store.locator('[data-hs-search]').fill('jira');
    await store.locator(CARD).waitFor({ state: 'detached' });
    await store.locator('[data-settings-section="account"]').click();
    await store.locator(create).click();
    await focused(store, CARD, 'the dashed card');
    assert.equal(await store.locator('[data-hs-search]').inputValue(), '');
    assert.equal(await alert.count(), 0, 'leaving the section drops the old error');

    // A scripted press, a short click, leaving the button, and Escape send nothing.
    const beforeLink = [count('/registrations'), count('/save')];
    assert.equal(await store.locator(REGISTER).evaluate(el => {
      const init = { bubbles: true, button: 0, isPrimary: true, pointerId: 1 };
      el.dispatchEvent(new PointerEvent('pointerdown', init));
      const held = el.getAttribute('data-hold-state');
      el.dispatchEvent(new PointerEvent('pointerup', init));
      el.click();
      return held;
    }), null, 'a scripted press starts no hold');
    const idle = store.locator(REGISTER + ':enabled:not([data-hold-state])');
    await store.locator(REGISTER).click();
    await idle.waitFor();
    await pressUntilReady(page, store, REGISTER);
    await page.mouse.move(1, 1);
    await idle.waitFor();
    await page.mouse.up();
    await store.locator(REGISTER).focus();
    await page.keyboard.down('Enter');
    await store.locator(REGISTER + '[data-hold-state="ready"]').waitFor();
    await page.keyboard.press('Escape');
    await idle.waitFor();
    await page.keyboard.up('Enter');
    assert.equal((await ctl('/state')).slots.some(s => s.slot === 'openrouter'), false);
    assert.deepEqual([count('/registrations'), count('/save')], beforeLink, 'a cancelled hold sends nothing');

    const link = await register(page, store);
    assert.equal(link.status, 200);
    const linked = (await ctl('/state')).slots.find(s => s.slot === 'openrouter');
    assert.match(linked.id, /^slt_/);
    assert.equal(linked.visibility, 'explicit-grant');
    const linkedRow = store.locator(slotRow(linked.id) + '[data-linked]');
    await linkedRow.waitFor();
    assert.equal(await store.locator(CARD).count(), 0, 'the linked row replaces the card');
    assert.equal(await store.locator('.hs-row').count(), 8);
    assert.deepEqual([count('/registrations'), count('/save')], beforeLink.map(n => n + 1), 'only the full hold registers');

    // The linked chip lands on the row, even one that a filter had hidden.
    await store.locator('[data-hs-filter="shared"]').click();
    await linkedRow.waitFor({ state: 'detached' });
    await store.locator('[data-settings-section="account"]').click();
    await store.locator(manage).click();
    await focused(store, slotRow(linked.id) + '[data-linked]', 'the linked row');
    assert.equal(await store.locator('[data-hs-filter="all"]').getAttribute('aria-checked'), 'true');
    link.once();

    // Editing the link never asks for a secret. The grant checks below need it explicit again.
    for (const visibility of ['default-shared', 'explicit-grant']) {
      await clickToOpenModal(store, `[data-hs-key="edit:${linked.id}"]`);
      assert.equal(await store.locator(ha('link-openrouter')).count(), 0);
      assert.equal(await store.locator('.d-ha-modal .d-ha-method, .d-ha-modal [data-ha-secret]').count(), 0);
      assert.equal(await store.locator(ha('url')).isEditable(), false);
      assert.equal(await store.locator(ha('url')).inputValue(), 'https://openrouter.ai');
      await store.locator(ha('path')).fill('/api');
      await store.locator(ha('vis-' + visibility)).click();
      const [edit] = await Promise.all([
        page.waitForRequest(req => req.method() === 'POST' && req.url() === base + API + '/save'),
        save(store),
      ]);
      const body = edit.postDataJSON();
      assert.deepEqual(Object.keys(body).sort(), ['nonce', 'profile', 'slot_id']);
      assert.equal(body.slot_id, linked.id);
      const stored = (await ctl('/state')).slots.find(s => s.id === linked.id);
      assert.deepEqual([stored.target_url, stored.visibility], ['https://openrouter.ai/api', visibility]);
    }
    await linkedRow.locator('.hs-host', { hasText: 'https://openrouter.ai/api' }).waitFor();
    await linkedRow.locator('[data-hs-account]').click();
    await store.locator(manage).waitFor();
    assert.equal(leaked(await store.content()), false, 'no secret in the Account DOM');

    // --- 2. Session slot grants -------------------------------------------------
    let { frame, panel } = await openSession(page);
    assert.equal(await panel.locator('[data-control="curlAccess"]').count(), 0);
    await openSlots(panel);
    const firstSlot = panel.locator('.d-sc-curl [data-curl-slot]').first();
    await firstSlot.evaluate(el => el.click());
    assert.equal(await firstSlot.getAttribute('aria-checked'), 'false');
    assert.equal(posts.filter(p => p === '/agents/livesession/settings').length, 0, 'a scripted click grants nothing');
    assert.equal(await panel.locator('.d-sc-curl [data-curl-slot]').count(), 7);
    const grants = async () => ((await ctl('/state')).grants.livesession || []).slice().sort();
    assert.deepEqual(await grants(), []);
    seed.slots.openrouter = linked.id;
    async function toggle(key, on) {
      const el = panel.locator(`[data-curl-slot="${seed.slots[key]}"]:not([disabled])`);
      assert.equal(await el.getAttribute('aria-checked'), String(!on));
      await el.click();
      await panel.locator(`[data-curl-slot="${seed.slots[key]}"][aria-checked="${on}"]:not([disabled])`).waitFor();
      assert.equal((await grants()).includes(seed.slots[key]), on, `${key} grant on the server`);
    }
    await toggle('openrouter', true);
    await toggle('github', true);
    await toggle('release-bot', true);
    real.session = await shot(panel, 'real-session-ko');
    await measure(panel, 'session ko');
    await slotsClear(panel, 'session ko');
    await toggle('webhook-q', true);
    await toggle('release-bot', false);
    assert.deepEqual(await grants(), [seed.slots.github, seed.slots['webhook-q'], linked.id].sort());

    await panel.locator('.d-sc-curl-bar button.d-sc-curl-store').click();
    await waitUntil('the store link to open Settings', async () => {
      for (const p of ko.pages()) {
        for (const f of p.frames()) if (await f.locator('.hs-store[data-http-auth-store]').count()) return true;
      }
      return false;
    });
    for (const p of ko.pages()) if (p !== page) await p.close();

    // --- 3. Lead request cards ---------------------------------------------------
    await page.goto(base + '/s/livesession');
    await page.locator('#d-hq-badge').waitFor();
    assert.match(await page.locator('#d-hq-badge').textContent(), /3/);
    assert.equal(await page.locator('.d-hq-toast').count(), 0, 'requests known at load never toast');
    await openQueue(page);
    assert.equal(await cards(page).count(), 3);
    // The requester reads as the rail's own label beside its reply ID.
    const railLabel = (await page.locator('#rail .rs[data-rid="livesession"] .rid').first().textContent()).trim();
    assert.ok(railLabel && railLabel !== 'livesession', 'the fixture rail names the requester');
    const linearCard = page.locator(card(seed.requests.linear));
    assert.equal(await linearCard.locator('.d-hq-who-label').textContent(), railLabel);
    assert.equal(await linearCard.locator('.d-hq-who-id').textContent(), 'livesession');
    real.requests = await shot(page.locator('.d-hq-pop'), 'real-requests-ko');
    await measure(page.locator('.d-hq-pop'), 'requests ko');
    await fits(page.locator('.d-hq-pop'), 'requests ko', QUEUE);

    // New slot: consent starts off, Later keeps it pending, save + grant.
    const R = seed.requests, beforeReview = count('/registrations');
    await page.locator(cardKey('review', R.linear)).evaluate(el => el.click());
    await clickToOpenModal(page, cardKey('review', R.linear));
    assert.equal(count('/registrations'), beforeReview + 1, 'a scripted review click opens nothing');
    assert.equal(await page.locator(ha('grant')).isChecked(), false, 'the session grant is opt-in');
    assert.equal(await page.locator(ha('save')).isDisabled(), true);
    for (const [key, text] of [['requester-label', railLabel], ['requester-id', 'livesession']]) {
      const shown = await page.locator(ha(key)).allTextContents();
      assert.ok(shown.length >= 2, 'badge and lock name the requester');
      assert.deepEqual([...new Set(shown)], [text]);
    }
    real.lead = await shot(page.locator('.d-ha-modal'), 'real-lead-new-ko');
    await measure(page.locator('.d-ha-modal'), 'lead-new ko');
    await fits(page.locator('.d-ha-modal'), 'lead-new ko', MODAL);
    await page.locator(ha('later')).click();
    await page.locator('.d-ha-scrim').waitFor({ state: 'detached' });
    assert.equal((await ctl('/state')).pending.length, 3, 'Later leaves the request pending');
    await openQueue(page);
    await clickToOpenModal(page, cardKey('review', R.linear));
    await page.locator(secretIn('value')).fill(T.linear);
    await page.locator(ha('grant')).check();
    await save(page);
    await page.locator(card(R.linear)).waitFor({ state: 'detached' });
    let state = await ctl('/state');
    const linear = state.slots.find(s => s.slot === 'linear-ops');
    assert.ok(state.grants.livesession.includes(linear.id), 'the checked grant reached the requester');

    // Mutation of a stored slot: red diff, explicit ack, reject recommended.
    await openQueue(page);
    assert.match(await page.locator(card(R.mutation)).getAttribute('class'), /is-mut/);
    await clickToOpenModal(page, cardKey('review', R.mutation));
    assert.ok(await page.locator('.d-ha-diff-tbl [data-ha-changed="1"]').count() >= 3, 'target, method, and injection show as changed');
    assert.equal(await page.locator(ha('save')).isDisabled(), true);
    assert.equal(await page.locator(ha('mut-keep')).isDisabled(), true, 'no secret reuse before the ack');
    real.mutation = await shot(page.locator('.d-ha-modal'), 'real-lead-mutation-ko');
    await measure(page.locator('.d-ha-modal'), 'lead-mutation ko');
    await fits(page.locator('.d-ha-modal'), 'lead-mutation ko', MODAL);
    await page.locator(ha('reject')).click();
    await page.locator(card(R.mutation)).waitFor({ state: 'detached' });

    // Plain HTTP on a private address needs the owner's opt-in.
    await openQueue(page);
    await clickToOpenModal(page, cardKey('review', R.lan));
    await page.locator(secretIn('value')).fill(T.lan);
    assert.equal(await page.locator(ha('save')).isDisabled(), true, 'plaintext HTTP blocks the save');
    await page.locator(ha('optin')).check();
    await save(page);
    await waitUntil('the queue to empty', async () => (await ctl('/state')).pending.length === 0);
    assert.ok(!(await ctl('/state')).grants.boardsession, 'an unchecked grant grants nothing');

    // Arrival, then restart recovery of an interrupted save.
    const dropped = (await ctl('/request?key=dropped', 'POST')).id;
    const recovered = (await ctl('/request?key=recovered&interrupt=1', 'POST')).id;
    await page.evaluate(() => window.dispatchEvent(new CustomEvent('ws:http-auth-changed', { detail: {} })));
    await page.locator('.d-hq-toast [data-hq-act="toast-review"]').click();
    await page.locator(card(recovered)).waitFor();
    await page.reload();
    await page.locator('#d-hq-badge').waitFor();
    assert.equal(await page.locator('.d-hq-toast').count(), 0, 'a reload restores without a toast');
    await openQueue(page);
    assert.equal(await cards(page).count(), 2);
    await page.locator(card(recovered) + ' .d-hq-interrupted').waitFor();
    await clickToOpenModal(page, cardKey('review', recovered));
    assert.ok(await page.locator('.d-ha-modal .d-ha-note.warn').count() >= 1, 'the modal repeats the interrupted warning');
    await page.locator(secretIn('value')).fill(T.recovered);
    await save(page);
    await page.locator(card(recovered)).waitFor({ state: 'detached' });
    await openQueue(page);
    await page.locator(cardKey('reject', dropped)).click();
    await page.locator(card(dropped)).waitFor({ state: 'detached' });
    await waitUntil('both decisions to settle', async () => (await ctl('/state')).pending.length === 0);

    // --- 4. Registration modal from Settings ----------------------------------------
    store = await openSettings(page);
    await clickToOpenModal(store, '[data-hs-add]');
    real.modal = await shot(store.locator('.d-ha-modal'), 'real-modal-new-ko');
    await measure(store.locator('.d-ha-modal'), 'modal-new ko');
    await fits(store.locator('.d-ha-modal'), 'modal-new ko', MODAL);
    assert.ok(await store.locator('.d-ha-field:has([data-ha="alias"]) > label').evaluate(el => {
      const line = parseFloat(getComputedStyle(el).fontSize) * 1.5;
      return el.getBoundingClientRect().height <= line * 2 + 4;
    }), 'the alias label takes ordinary lines');
    await store.locator(ha('url')).fill('https://api.direct.example/v1');
    await store.locator(ha('slot')).fill('direct-api');
    await store.locator(ha('alias')).fill('direct');
    // A script-written value is dropped; a scripted Save is refused.
    await store.locator(secretIn('value')).evaluate(el => { el.value = 'scripted'; el.dispatchEvent(new Event('input', { bubbles: true })); });
    assert.equal(await store.locator(secretIn('value')).inputValue(), '');
    await store.locator(secretIn('value')).fill(T.bearer);
    const saves = count('/save');
    await store.locator(ha('save') + ':enabled').evaluate(el => el.click());
    await store.locator('.d-ha-modal .d-ha-err:not([hidden])').first().waitFor();
    assert.equal(count('/save'), saves, 'a scripted Save sends nothing');
    // A failed save keeps the typed secret, and the retry re-mints its nonce.
    failSave = true;
    const minted = count('/registrations');
    await store.locator(ha('save') + ':enabled').click();
    await waitUntil('the failed save to be reported', async () => !failSave && await store.locator(ha('save') + ':enabled').count() === 1);
    assert.equal((await store.locator(secretIn('value')).inputValue()).length, T.bearer.length, 'the secret survives a failed save');
    await save(store);
    assert.equal(count('/save'), saves + 2);
    assert.equal(count('/registrations'), minted + 1);
    await store.locator(row('direct-api')).waitFor();

    // github.com with no built-in client ID (8149): device sign-in is off and
    // says why, the PAT path works.
    await clickToOpenModal(store, '[data-hs-sign-in]');
    const browserTab = store.locator(ha('tab-browser'));
    assert.equal(await browserTab.isDisabled(), true);
    assert.equal(await browserTab.getAttribute('title'), null);
    assert.equal(await store.locator(ha('tab-pat')).getAttribute('aria-selected'), 'true');
    assert.equal((await store.locator('.d-ha-fields .d-ha-note.warn').textContent()).trim(), HINT.ko);
    assert.equal(await store.locator(ha('flow-start')).count(), 0);
    await store.locator('.d-ha-fields .d-ha-note.warn').scrollIntoViewIfNeeded();
    real.github = await shot(store.locator('.d-ha-modal'), 'real-github-disabled-ko');
    await measure(store.locator('.d-ha-modal'), 'github-disabled ko');
    await store.locator(ha('slot')).fill('gh-pat');
    await store.locator(secretIn('value')).fill(T.github_pat);
    await save(store);
    await store.locator(row('gh-pat')).waitFor();

    // GitHub Enterprise with the owner's client ID: device flow.
    await clickToOpenModal(store, '[data-hs-sign-in]');
    await store.locator(ha('git-host')).fill('ghe.example.test');
    await store.locator(ha('tab-browser') + ':enabled').click();
    await store.locator(ha('forge-client-id')).fill('ghe-app');
    await store.locator(ha('slot')).fill('ghe');
    await store.locator(ha('flow-start')).click();
    await store.locator(ha('user-code')).waitFor();
    assert.equal(await store.locator(ha('user-code')).textContent(), 'WDJB-MJHT');
    assert.equal(await store.locator(ha('save')).isDisabled(), true, 'no save before the sign-in completes');
    await store.locator(ha('user-code')).scrollIntoViewIfNeeded();
    real.device = await shot(store.locator('.d-ha-modal'), 'real-ghe-device-ko');
    await ctl('/approve', 'POST');
    await store.locator('.d-ha-connected').waitFor();
    await save(store);
    await store.locator(row('ghe')).waitFor();

    // Self-hosted GitLab: PKCE through the real authorize and callback routes.
    await clickToOpenModal(store, '[data-hs-sign-in]');
    await store.locator(ha('provider-gitlab')).click();
    await store.locator(ha('git-host')).fill('gitlab.example.test');
    await store.locator(ha('forge-client-id')).fill('gl-app');
    await store.locator(ha('slot')).fill('gl-self');
    await store.locator(ha('flow-start')).click();
    const popup = ko.waitForEvent('page');
    await store.locator(ha('open-authorize')).click();
    await (await popup).locator('#approve').click();
    await store.locator('.d-ha-connected').waitFor();
    assert.deepEqual(authorize, [{ status: 303, origin: 'https://gitlab.example.test', path: '/oauth/authorize', client: 'gl-app', method: 'S256', redirect: base + API + '/oauth/callback' }]);
    await save(store);
    await store.locator(row('gl-self')).waitFor();

    // GitLab PAT.
    await clickToOpenModal(store, '[data-hs-sign-in]');
    await store.locator(ha('provider-gitlab')).click();
    await store.locator(ha('tab-pat')).click();
    await store.locator(ha('slot')).fill('gl-pat');
    await store.locator(secretIn('value')).fill(T.gitlab_pat);
    await save(store);
    await store.locator(row('gl-pat')).waitFor();

    // Unlinking purges the granted slot and restores the card and the Account shortcut.
    await store.locator(`[data-hs-key="delete:${linked.id}"]`).click();
    const unlink = `[data-hs-key="hold:${linked.id}"]`;
    await store.locator(unlink).hover();
    await page.mouse.down();
    await store.locator(unlink + '[data-hold-state="ready"]').waitFor();
    await page.mouse.up();
    await store.locator(slotRow(linked.id)).waitFor({ state: 'detached' });
    state = await ctl('/state');
    assert.equal(state.slots.some(s => s.id === linked.id), false);
    assert.ok(state.purged.includes(linked.id) && !state.grants.livesession.includes(linked.id));
    await store.locator(REGISTER + ':enabled').waitFor();
    await store.locator('[data-settings-section="account"]').click();
    await store.locator(create).waitFor();
    await store.locator('[data-settings-section="http_auth"]').click();

    // Hold to delete also withdraws the session grant.
    const hook = seed.slots['webhook-q'];
    await store.locator(`[data-hs-key="delete:${hook}"]`).click();
    await store.locator(`[data-hs-key="hold:${hook}"]`).hover();
    real.hold = await shot(store.locator(slotRow(hook)), 'real-delete-idle-ko');
    await page.mouse.down();
    await store.locator(`[data-hs-key="hold:${hook}"][data-hold-state="ready"]`).waitFor();
    real.ready = await shot(store.locator(slotRow(hook)), 'real-delete-ready-ko');
    assert.deepEqual(await store.locator(`[data-hs-key="hold:${hook}"]`).evaluate(el => [
      getComputedStyle(el).isolation, getComputedStyle(el, '::before').zIndex,
    ]), ['isolate', '-1'], 'the hold fill paints behind the label');
    assert.equal((await ctl('/state')).slots.some(s => s.id === hook), true, 'nothing is deleted before the release');
    await page.mouse.up();
    await store.locator(slotRow(hook)).waitFor({ state: 'detached' });
    state = await ctl('/state');
    assert.ok(state.purged.includes(hook) && !state.grants.livesession.includes(hook), 'delete purges the grant');
    assert.equal(leaked(await store.content()), false, 'no secret in the settings DOM');

    // --- 5. German long strings, wide and narrow ---------------------------------------
    await ctl('/request?key=jira', 'POST');
    const de = await open('de');
    const dp = await de.newPage();
    const smoke = [];
    for (const width of [1440, 390]) {
      await dp.setViewportSize({ width, height: width === 390 ? 844 : VIEW.height });
      store = await openSettings(dp);
      await measure(store.locator('.hs-store'), `settings de ${width}`);
      await fits(store.locator('.hs-store'), `settings de ${width}`, STORE);
      smoke.push([`settings de ${width}`, await shot(store.locator('.hs-store'), `real-settings-de-${width}`)]);
      await clickToOpenModal(store, '[data-hs-sign-in]');
      assert.equal((await store.locator('.d-ha-fields .d-ha-note.warn').textContent()).trim(), HINT.de);
      await store.locator('.d-ha-fields .d-ha-note.warn').scrollIntoViewIfNeeded();
      await measure(store.locator('.d-ha-modal'), `github-disabled de ${width}`);
      await fits(store.locator('.d-ha-modal'), `github-disabled de ${width}`, MODAL);
      await closeInCorner(store.locator('.d-ha-modal'), `github-disabled de ${width}`);
      smoke.push([`github.com disabled de ${width}`, await shot(store.locator('.d-ha-modal'), `real-github-disabled-de-${width}`)]);
      await dp.goto(base + '/s/livesession');
      await openQueue(dp);
      await measure(dp.locator('.d-hq-pop'), `requests de ${width}`);
      await fits(dp.locator('.d-hq-pop'), `requests de ${width}`, QUEUE);
      smoke.push([`request card de ${width}`, await shot(dp.locator('.d-hq-pop'), `real-requests-de-${width}`)]);
      await clickToOpenModal(dp, '.d-hq-pop [data-hq-key^="review:"]');
      await measure(dp.locator('.d-ha-modal'), `lead-mutation de ${width}`);
      await fits(dp.locator('.d-ha-modal'), `lead-mutation de ${width}`, MODAL);
      await closeInCorner(dp.locator('.d-ha-modal'), `lead-mutation de ${width}`);
      smoke.push([`mutation de ${width}`, await shot(dp.locator('.d-ha-modal'), `real-lead-mutation-de-${width}`)]);
      const s = await openSession(dp);
      await openSlots(s.panel);
      await s.panel.locator('.d-sc-curl [data-curl-slot]').first().waitFor();
      await measure(s.panel, `session de ${width}`);
      await slotsClear(s.panel, `session de ${width}`);
      smoke.push([`session de ${width}`, await shot(s.panel, `real-session-de-${width}`)]);
    }

    // --- 6. Side-by-side sheets -----------------------------------------------------------
    if (shots) {
      const mc = await browser.newContext({ viewport: VIEW, colorScheme: 'dark', locale: 'ko-KR' });
      applyDefaultTimeouts(mc);
      const m = await mc.newPage();
      await m.goto(pathToFileURL(mockup).href);
      const mock = {};
      // The mockup fills each view from an async mock API, so wait for its content.
      const view = async (name, surface, key, filled) => {
        await m.locator(`.wbx-tab[data-view="${name}"]`).click();
        await m.locator(surface).waitFor();
        if (filled) await m.locator(surface).locator(filled).first().waitFor();
        if (key) mock[key] = await shot(m.locator(surface), 'mockup-' + key);
      };
      await view('settings', '.d-ha-store', 'settings', '.d-ha-row');
      await view('requests', '.d-ha-feed', 'requests', '.d-ha-req');
      await view('session', '.d-session-controls', 'session', 'text=myorg.atlassian.net');
      await view('modal', '.d-ha-launch', '');
      for (const [key, text] of [['modal', '빈 양식'], ['github', 'GitHub 로그인 (Device Flow)'], ['lead', '새 슬롯 · linear-ops'], ['mutation', '변경 요청 · default']]) {
        await m.locator('.d-ha-launch-item', { hasText: text }).click();
        mock[key] = await shot(m.locator('.d-ha-modal'), 'mockup-' + key);
        await m.locator('.d-ha-modal .d-ha-m-hd .d-hire-x').click();
        await m.locator('.d-ha-modal').waitFor({ state: 'detached' });
      }
      const sheet = async (name, cells) => {
        const s = await mc.newPage();
        await s.setViewportSize({ width: Math.min(1900, 40 + cells.length * 740), height: 900 });
        const img = f => 'data:image/png;base64,' + fs.readFileSync(f).toString('base64');
        await s.setContent('<body style="margin:0;padding:14px;background:#3a3f4b;color:#fff;font:600 15px sans-serif;display:flex;gap:14px;align-items:flex-start">' +
          cells.map(([label, file]) => `<figure style="margin:0;flex:1 1 0;min-width:0"><figcaption style="padding:4px 0 8px">${label}</figcaption><img style="max-width:100%;display:block" src="${img(file)}"></figure>`).join('') + '</body>');
        await s.waitForFunction(() => [...document.images].every(i => i.complete && i.naturalWidth));
        const file = path.join(shots, `sheet-${name}.png`);
        await s.screenshot({ path: file, fullPage: true });
        await s.close();
        sheets.push(file);
      };
      for (const [name, key] of [['1-settings', 'settings'], ['2-modal-new', 'modal'], ['3-github-disabled', 'github'], ['4-lead-new', 'lead'], ['5-lead-mutation', 'mutation'], ['6-requests', 'requests'], ['7-session', 'session']]) {
        await sheet(name, [['real fixture (ko)', real[key]], ['approved mockup', mock[key]]]);
      }
      await sheet('8-ghe-device', [['real fixture: GHE device flow (ko)', real.device], ['approved mockup: github.com device tab', mock.github]]);
      await sheet('11-delete-hold', [['real fixture: delete strip (ko)', real.hold], ['real fixture: hold ready to release (ko)', real.ready]]);
      await sheet('9-de-1440', smoke.slice(0, 5));
      await sheet('10-de-390', smoke.slice(5));
    }

    await Promise.all(reads);
    assert.ok(checked > 40, `checked ${checked} API responses for secrets`);
    assert.deepEqual([...new Set(problems)], []);
    for (const l of layout) console.log('layout ' + JSON.stringify(l));
    for (const s of sheets) console.log('sheet ' + s);
    console.log(`ok: ${posts.length} posts, ${checked} API responses checked`);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err.stack || err); process.exit(1); });
