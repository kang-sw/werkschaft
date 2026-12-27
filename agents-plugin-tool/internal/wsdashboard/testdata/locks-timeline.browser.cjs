// Run by TestLocksTimelineBrowser against a disposable daemon whose /api/locks
// is the real projection and history store. "STEP <name>" lines ask the Go
// test for a live transition; it answers on stdin with the service's call
// record once the projector has changed. argv: <base> [<shots dir>] [<mockup>]
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const readline = require('node:readline');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots, mockup] = process.argv.slice(2);

const replies = [];
let waiting = null;
readline.createInterface({ input: process.stdin }).on('line', l => {
  if (waiting) { const w = waiting; waiting = null; w(l); } else replies.push(l);
});
function step(name) {
  console.log('STEP ' + name);
  return new Promise(r => { if (replies.length) r(replies.shift()); else waiting = r; }).then(JSON.parse);
}
const sleep = ms => new Promise(r => setTimeout(r, ms));
function shot(target, name, opts) {
  if (!shots) return Promise.resolve();
  fs.mkdirSync(shots, { recursive: true });
  return target.screenshot(Object.assign({ path: path.join(shots, name + '.png'), animations: 'disabled' }, opts || {}));
}

const VP = { desktop: { width: 1440, height: 900 }, mobile: { width: 390, height: 844 } };
// An idle daemon, fulfilled: nothing active, queued, or remembered.
const IDLE = { rev: 1, can_fence: true, summary: { active: 0, remote_active: 0, queued: 0, has_suspect: false, has_fencing: false },
  hosts: [{ id: 'local', name: 'Local', domain: 'local', status: 'online', slots: [{ key: 'heavy', lane: 'heavy' }] },
    { id: 'builder', name: 'builder', domain: 'remote', status: 'idle', slots: [{ key: 'heavy', lane: 'heavy' }, { key: 'light', lane: 'light' }] }],
  active: [], queued: [], history: [] };

async function openPage(browser, { theme, vp, idle, metrics, locksView, lang = 'en' }) {
  const context = await browser.newContext({ viewport: VP[vp], colorScheme: theme, permissions: ['clipboard-read', 'clipboard-write'] });
  await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }, { name: 'ws_dashboard_lang', value: lang, url: base }]);
  await context.addInitScript(() => {
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    // Track the modal text timer; metrics cadence is covered by the Node suite.
    const T = window.__lkTimers = { set: 0, live: new Set(), metrics: new Map() };
    const si = window.setInterval, ci = window.clearInterval;
    window.setInterval = function (fn, ms, ...rest) {
      const id = si.call(this, fn, ms, ...rest);
      if (fn && fn.name === 'lkTick') { T.set++; T.live.add(id); }
      if (fn && String(fn).includes('lkMetricsLoad(')) T.metrics.set(id, fn);
      return id;
    };
    window.clearInterval = function (id) { T.live.delete(id); T.metrics.delete(id); return ci.call(this, id); };
  });
  const posts = [], reads = [], readQ = [];
  await context.route('**/*', route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== base) return route.abort();
    if (locksView && url.pathname === '/api/locks' && req.method() === 'GET') {
      const payload = typeof locksView === 'function' ? locksView(url.searchParams) : locksView;
      return route.fulfill({ json: payload, headers: { 'Cache-Control': 'no-store' } });
    }
    if (idle && url.pathname === '/api/locks' && req.method() === 'GET') return route.fulfill({ json: IDLE, headers: { 'Cache-Control': 'no-store' } });
    if (metrics && url.pathname === '/api/locks/metrics') {
      return route.fulfill({ status: metrics.status, json: metrics.payload || {}, headers: { 'Cache-Control': 'no-store' } });
    }
    return route.continue();
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', e => { errors.push(e.message); console.error('PAGEERROR ' + (e.stack || e.message)); });
  page.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
  page.on('console', m => { if (m.type() === 'error' && m.text()) console.error('BROWSER CONSOLE ' + m.text()); });
  page.__locksErrors = errors;
  page.on('request', r => {
    const u = new URL(r.url());
    if (u.pathname === '/api/locks') { reads.push(Date.now()); readQ.push(u.search); }
    else if (u.pathname.startsWith('/api/locks/')) posts.push({ path: u.pathname, body: r.postData() });
  });
  page.on('response', r => {
    const u = new URL(r.url()), p = posts.find(x => x.path === u.pathname && x.status === undefined);
    if (p) p.status = r.status();
  });
  await page.goto(base + '/s/livesession');
  await page.locator('#locks-trigger').waitFor();
  const T = key => page.evaluate(k => window.wsT(k), key);
  return { context, page, errors, posts, reads, readQ, T };
}

const label = page => page.locator('#lk-pill-label').textContent();
async function waitLabel(page, want, msg) {
  try { await page.waitForFunction(w => document.querySelector('#lk-pill-label').textContent === w, want, { timeout: 10000 }); } catch (e) {
    assert.fail(msg + ': label ' + JSON.stringify(await label(page)) + ', want ' + JSON.stringify(want) + '; pageerrors=' + JSON.stringify(page.__locksErrors));
  }
}
// The capsule's accessible name: "<title> (`) — {local} local · {remote} remote[ · {n} queued]...".
// The #lk-pill-label count is the LOCAL holders only (active minus remote).
async function waitSummary(page, counts, msg) {
  const want = await page.evaluate(c => {
    let s = window.wsT('js.lk.pill.split', c.active - c.remote, c.remote);
    if (c.queued) s += ' · ' + window.wsT('js.lk.pill.queued', c.queued);
    return s;
  }, counts);
  try {
    await page.waitForFunction(w => (document.querySelector('#locks-trigger').getAttribute('aria-label') || '').includes(' — ' + w), want, { timeout: 10000 });
  } catch (e) {
    assert.fail(msg + ': aria-label ' + JSON.stringify(await page.locator('#locks-trigger').getAttribute('aria-label')) + ', want summary ' + JSON.stringify(want));
  }
}
const rect = (page, sel) => page.evaluate(s => { const e = document.querySelector(s); if (!e) return null; const r = e.getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height, r: r.right, b: r.bottom }; }, sel);
const overlap = (a, b) => a.x < b.r && b.x < a.r && a.y < b.b && b.y < a.b;

async function openModal(page) {
  await page.locator('#locks-trigger').click();
  await page.locator('#lk-modal').waitFor();
  await page.waitForFunction(() => document.querySelectorAll('.lk-host-group').length > 0);
}
async function closeModal(page) {
  await page.keyboard.press('Escape');
  await page.waitForFunction(() => document.querySelector('#lk-backdrop').hidden);
}

// The trigger's bar placement and the modal's fit for this viewport.
async function checkPlacement(page, vp, tag) {
  const order = await page.evaluate(() => [...document.querySelectorAll('#shell-bottom button[id$="-trigger"]')].map(b => b.id));
  const i = order.indexOf('locks-trigger');
  assert.ok(i >= 0, `${tag}: trigger in the bottom bar (${order})`);
  for (const id of ['ephemeral-trigger', 'holders-trigger']) {
    const j = order.indexOf(id);
    if (j < 0) continue;
    assert.ok(id === 'ephemeral-trigger' ? j === i - 1 : j === i + 1, `${tag}: #locks-trigger sits between ephemeral and holders (${order})`);
    assert.ok(!overlap(await rect(page, '#locks-trigger'), await rect(page, '#' + id)), `${tag}: #locks-trigger does not overlap #${id}`);
  }
  assert.ok(order.includes('holders-trigger'), `${tag}: the holders neighbor renders`);
  const fit = await page.evaluate(() => { const l = document.querySelector('#lk-pill-label'); return { sw: l.scrollWidth, cw: l.clientWidth, vis: l.getClientRects().length > 0 }; });
  assert.ok(fit.vis && fit.sw <= fit.cw + 1, `${tag}: the full label shows (${JSON.stringify(fit)})`);
  if (vp === 'mobile') {
    // (2839)=a: with #talert visible the label stays whole and insights yields.
    assert.ok(await page.evaluate(() => !!document.querySelector('#talert') && !!document.querySelector('#talert').closest('.shell-bottom')), `${tag}: #talert sits in the bottom bar`);
    await page.evaluate(() => { const a = document.querySelector('#talert'); a.hidden = false; a.textContent = 'Build finished'; });
    const m = await page.evaluate(() => {
      const l = document.querySelector('#lk-pill-label'), ins = document.querySelector('#shell-bottom .d-ins-entry');
      return { sw: l.scrollWidth, cw: l.clientWidth, ins: ins ? getComputedStyle(ins).display : 'none', text: l.textContent };
    });
    assert.equal(m.ins, 'none', `${tag}: .d-ins-entry hides beside a visible #talert`);
    assert.ok(m.sw <= m.cw + 1 && /^\d+$/.test(m.text), `${tag}: the numeric label survives #talert (${JSON.stringify(m)})`);
    for (const id of ['holders-trigger', 'ephemeral-trigger']) {
      const r = await rect(page, '#' + id);
      if (r && r.w) assert.ok(!overlap(await rect(page, '#locks-trigger'), r), `${tag}: no overlap with #${id} under #talert`);
    }
    await page.evaluate(() => { const a = document.querySelector('#talert'); a.textContent = ''; a.hidden = true; });
  }
}
// The capsule: lock glyph, a local chip and a remote chip; queued work is split by host
// onto the chip that owns it, and the remote chip's attention flag stays hidden while
// anything is queued. CPU and Memory readings sit side by side with no divider.
async function checkCapsule(page, tag) {
  const c = await page.evaluate(() => {
    const t = document.querySelector('#locks-trigger'), chip = s => t.querySelector(`.lk-chip[data-side="${s}"]`);
    const q = c => { const e = c.querySelector('[data-k="q"]'); return e.hidden ? 0 : Number(e.querySelector('.lk-qn').textContent); };
    return {
      kids: [...t.children].map(e => e.tagName.toLowerCase() + (e.className && e.className.baseVal === undefined ? '.' + e.className.split(' ')[0] : '')),
      local: chip('local').querySelector('.lk-n').textContent, remote: chip('remote').querySelector('.lk-n').textContent,
      ql: q(chip('local')), qr: q(chip('remote')), flag: !chip('remote').querySelector('[data-k="flag"]').hidden,
      retired: t.querySelectorAll('.lk-dot, .lk-label, .lk-tele-sep, .lk-tele-gap').length,
      busy: [chip('local').dataset.busy, chip('remote').dataset.busy],
      sep: [...t.querySelectorAll('.lk-tele-it')].map(e => getComputedStyle(e, '::before').content),
    };
  });
  assert.deepEqual(c.kids, ['svg', 'span.lk-chip', 'span.lk-chip'], `${tag}: capsule = lock glyph + local chip + remote chip`);
  assert.deepEqual([c.local, c.remote], ['1', '2'], `${tag}: local = active - remote_active, remote = remote_active`);
  assert.equal(c.ql + c.qr, 2, `${tag}: queued work lands on the chips (${JSON.stringify(c)})`);
  assert.equal(c.flag, false, `${tag}: the attention flag yields to queued pills`);
  assert.equal(c.retired, 0, `${tag}: the dot, text label and telemetry separators are gone`);
  assert.deepEqual(c.busy, ['true', 'true'], `${tag}: both chips are busy`);
  for (const s of c.sep) assert.ok(s === 'none' || s === 'normal', `${tag}: no ::before divider on telemetry items (${s})`);
}
async function checkModalFit(page, vp, tag) {
  const m = await rect(page, '#lk-modal'), W = VP[vp].width, H = VP[vp].height;
  assert.ok(m.x >= 0 && m.y >= 0 && m.r <= W + 0.5 && m.b <= H + 0.5, `${tag}: modal inside the viewport ${JSON.stringify(m)}`);
  if (vp === 'desktop') assert.ok(Math.abs(m.w - Math.min(0.92 * W, 1380)) < 2 && Math.abs(m.h - 0.76 * H) < 2, `${tag}: desktop modal is min(92vw,1380px) x 76vh ${JSON.stringify(m)}`);
  else assert.ok(m.w >= W - 14 && m.h >= H - 14, `${tag}: mobile modal fills the viewport ${JSON.stringify(m)}`);
  const sc = await page.evaluate(() => { const s = document.querySelector('#lk-tl-scroll'); return { sh: s.scrollHeight, ch: s.clientHeight, sw: s.scrollWidth, cw: s.clientWidth }; });
  assert.ok(sc.sw <= sc.cw + 1, `${tag}: the timeline never scrolls sideways ${JSON.stringify(sc)}`);
}

// NOW at 75% of every track, the future zone the last quarter, per window.
async function checkWindows(page, tag) {
  const initialPressed = await page.evaluate(() => [...document.querySelectorAll('.lk-seg-btn[aria-pressed="true"]')].map(b => b.dataset.windowHours));
  assert.deepEqual(initialPressed, ['1'], `${tag}: modal initially opens with 1h active`);
  const labels = await page.evaluate(() => Object.fromEntries([...document.querySelectorAll('.lk-seg-btn[data-window-hours]')].map(b => [b.dataset.windowHours, b.textContent.trim()])));
  assert.deepEqual([labels['48'], labels['168']], ['48h', '7d'], `${tag}: the 48h and 7d presets (${JSON.stringify(labels)})`);
  for (const h of [1, 3, 9, 24, 48, 168]) {
    await page.locator(`.lk-seg-btn[data-window-hours="${h}"]`).click();
    const g = await page.evaluate(() => {
      const tr = document.querySelector('.lk-slot-track'), r = tr.getBoundingClientRect(), now = tr.querySelector('.lk-now-line').getBoundingClientRect(), fz = tr.querySelector('.lk-future-zone').getBoundingClientRect();
      const ticks = [...document.querySelectorAll('#lk-axis-ticks .lk-tick')].map(t => parseFloat(t.style.left));
      return { frac: (now.x - r.x) / r.width, fz: (fz.x - r.x) / r.width, fzw: fz.width / r.width, ticks, pressed: [...document.querySelectorAll('.lk-seg-btn[aria-pressed="true"]')].map(b => b.dataset.windowHours), pill: !!document.querySelector('#lk-axis-ticks .lk-now-pill') };
    });
    assert.ok(Math.abs(g.frac - 0.75) < 0.006, `${tag} ${h}h: NOW at 75% (${g.frac})`);
    assert.ok(Math.abs(g.fz - 0.75) < 0.006 && Math.abs(g.fzw - 0.25) < 0.006, `${tag} ${h}h: 3/4 past + 1/4 future (${g.fz}, ${g.fzw})`);
    // Which ticks render depends on the wall clock: lkTicks drops one within ~20 px of the right
    // edge, the renderer hides one within 3.5% of NOW, and a narrow track keeps fewer (9h desktop
    // can end at 55%, mobile 1h can show one). So no tick count or runway floor holds at every
    // clock. What does hold: at least one tick renders, and every rendered tick sits strictly
    // inside the track (an empty list would pass the every() on its own).
    assert.ok(g.ticks.length >= 1, `${tag} ${h}h: at least one tick renders`);
    assert.ok(g.ticks.every(p => p > 0 && p < 100), `${tag} ${h}h: ticks inside the track (${JSON.stringify(g.ticks)})`);
    assert.deepEqual(g.pressed, [String(h)], `${tag} ${h}h: one pressed window`);
    assert.ok(g.pill, `${tag} ${h}h: the NOW pill shows`);
  }
  await page.locator('.lk-seg-btn[data-window-hours="1"]').click();
}

async function checkShortcut(page) {
  await page.evaluate(() => {
    const fire = (target, opts = {}) => {
      const e = new KeyboardEvent('keydown', {bubbles: true, cancelable: true, code: 'Backquote', key: '`', ...opts});
      if (opts.prevented) e.preventDefault();
      target.dispatchEvent(e);
    };
    const open = () => !!document.querySelector('#lk-backdrop:not([hidden])');
    for (const key of ['`', '₩']) {
      fire(document.body, {key}); if (!open()) throw Error('shortcut open ' + key + ' blockers=' + [...document.querySelectorAll('#sh-modal:not([hidden]), .cq-back:not([hidden]), dialog[open]')].map(e => e.outerHTML.slice(0,200)));
      fire(document.querySelector('#lk-modal'), {key}); if (open()) throw Error('shortcut close ' + key);
    }
    for (const opts of [{shiftKey:true}, {altKey:true}, {metaKey:true}, {isComposing:true}, {keyCode:229}, {repeat:true}, {prevented:true}]) {
      fire(document.body, opts); if (open()) throw Error('guard ' + JSON.stringify(opts));
    }
    for (const html of ['<input>', '<textarea></textarea>', '<select></select>', '<div contenteditable="true"><span></span></div>', '<div class="xterm"><span></span></div>', '<div class="tm-host"><span></span></div>']) {
      const host = document.createElement('div'); host.innerHTML = html; document.body.append(host);
      fire(host.querySelector('span') || host.firstChild); host.remove();
      if (open()) throw Error('editable guard ' + html);
    }
    fire(document.body);
    fire(document.querySelector('#lk-search'));
    if (!open()) throw Error('search must keep modal open');
    fire(document.querySelector('#lk-modal'));
  });
}

// Mount a real sandboxed document in the session conversation, using the shipped
// frame runtime. Its message must pass conversation attribution and activation
// before reaching the shell through the session iframe.
async function checkConversationShortcut(page) {
  const session = page.frames().find(f => f !== page.mainFrame() && new URL(f.url()).pathname === '/s/livesession');
  assert.ok(session, 'session iframe mounted');
  const wbAssets = path.join(__dirname, '../../wswhiteboard/assets');
  const runtime = ['layout-phase.js','svg-view.js','ago.js','chg.js','code.js','panel-diff.js','doc-frame.js']
    .map(name => fs.readFileSync(path.join(wbAssets,name),'utf8')).join('\n');
  await session.evaluate(runtime => {
    const box = document.querySelector('.centries');
    if (!box) throw Error('conversation entries missing');
    const f = document.createElement('iframe');
    f.id = 'locks-conversation-probe'; f.className = 'doc-frame';
    f.setAttribute('sandbox','allow-scripts');
    f.setAttribute('data-doc','entry:locks-shortcut');
    f.setAttribute('data-doc-key','entry:locks-shortcut');
    f.style.cssText = 'display:block;width:300px;height:100px';
    f.srcdoc = '<meta name="wb-doc-key" content="entry:locks-shortcut"><div class="doc-body"><button id="plain">Plain content</button><input id="edit"></div><script>' + runtime.replace(/<\/script/gi, '<\\/script') + '</script>';
    box.append(f);
  }, runtime);
  const frame = session.frameLocator('#locks-conversation-probe');
  await frame.locator('#plain').click();
  await frame.locator('#plain').press('Backquote');
  await page.waitForFunction(() => !!document.querySelector('#lk-backdrop:not([hidden])'));
  await closeModal(page);
  await frame.locator('#edit').fill('editable');
  await frame.locator('#edit').press('Backquote');
  assert.equal(await page.locator('#lk-backdrop').isHidden(),true,'conversation input owns backtick');
  await session.locator('#locks-conversation-probe').evaluate(f => f.remove());
}

// The detail panel: folded behind a one-line hint by default, one holder at a time,
// toggled by re-clicking the same bar, closed by x / Esc with focus handed back to the
// bar it opened from, never scrolling internally, and its copy button confirms in place.
async function detailChecks(page, w2, tag) {
  const state = () => page.evaluate(() => {
    const m = document.querySelector('#lk-modal'), w = document.querySelector('.lk-d-wrap'), d = document.querySelector('.lk-detail'), h = document.querySelector('.lk-d-hintbar');
    const hr = h.getBoundingClientRect();
    return { modal: m.dataset.detail, open: w.dataset.open, inert: d.inert, h: document.querySelector('.lk-d-clip').getBoundingClientRect().height, hint: getComputedStyle(h).display !== 'none' && hr.height > 0, id: d.getAttribute('data-lk-id') };
  });
  const settle = (open) => page.waitForFunction(o => { const h = document.querySelector('.lk-d-clip').getBoundingClientRect().height; return o ? h > 40 : h < 2; }, open, { timeout: 5000 });
  const bar = `.lk-bar.is-running[data-lk-id="${w2.w2_s1}"]`;
  await settle(false);
  let s = await state();
  assert.deepEqual([s.modal, s.open, s.inert, s.hint], ['closed', 'false', true, true], `${tag}: the detail starts folded behind the hint bar (${JSON.stringify(s)})`);
  assert.equal(await page.locator('.lk-d-hintbar .lk-d-hint-txt').textContent(), await page.evaluate(() => window.wsT('js.lk.d.hint')), `${tag}: the hint bar teaches the interaction`);

  await page.locator(bar).click();
  await settle(true);
  s = await state();
  assert.deepEqual([s.modal, s.open, s.inert, s.hint, s.id], ['open', 'true', false, false, w2.w2_s1], `${tag}: a bar opens the detail and replaces the hint (${JSON.stringify(s)})`);
  const scroll = await page.evaluate(() => [...document.querySelectorAll('.lk-detail, .lk-detail *')].filter(el => {
    const cs = getComputedStyle(el);
    return (/auto|scroll/.test(cs.overflowY) && el.scrollHeight > el.clientHeight + 1) || (el.matches('.lk-detail, .lk-d-main') && el.scrollHeight > el.clientHeight + 1);
  }).map(el => el.className));
  assert.deepEqual(scroll, [], `${tag}: the detail never scrolls internally`);

  // Copy confirms inside the button and restores its label with no JS timer.
  const copy = page.locator('.lk-detail .lk-d-copy');
  const [copyLbl, copiedLbl] = await page.evaluate(() => [window.wsT('js.lk.d.copy'), window.wsT('js.lk.d.copied')]);
  assert.equal(await copy.locator('.t').textContent(), copyLbl);
  await copy.click();
  await page.waitForFunction(t => document.querySelector('.lk-detail .lk-d-copy .t').textContent === t, copiedLbl, { timeout: 3000 });
  assert.equal(await copy.evaluate(b => b.classList.contains('is-done')), true, `${tag}: the copy button shows its done state`);
  await page.waitForFunction(t => document.querySelector('.lk-detail .lk-d-copy .t').textContent === t, copyLbl, { timeout: 5000 });
  assert.equal(await copy.evaluate(b => b.classList.contains('is-done')), false, `${tag}: the copy label comes back`);

  // Re-clicking the open holder toggles the detail closed.
  await page.locator(bar).click();
  await settle(false);
  assert.equal((await state()).modal, 'closed', `${tag}: re-clicking the same bar folds the detail`);
  // The fold rebuilds the timeline, so the bar that held focus is replaced: focus must land on its successor.
  const focusId = () => page.evaluate(() => ({ id: document.activeElement && document.activeElement.getAttribute('data-lk-id'), cls: document.activeElement && document.activeElement.className }));
  const refocused = await focusId();
  assert.equal(refocused.id, w2.w2_s1, `${tag}: re-click returns focus to the rebuilt bar (${JSON.stringify(refocused)})`);

  // The close button folds it and returns focus to the originating bar.
  await page.locator(bar).click();
  await settle(true);
  await page.locator('.lk-detail .lk-d-close').click();
  await settle(false);
  const focus = await focusId();
  assert.equal(focus.id, w2.w2_s1, `${tag}: x returns focus to the bar that opened it (${JSON.stringify(focus)})`);
  assert.equal(await page.locator('#lk-modal').isVisible(), true, `${tag}: x keeps the modal open`);

  // Keyboard: Esc folds the detail, the next Esc would close the modal.
  await page.locator(bar).click();
  await settle(true);
  await page.keyboard.press('Escape');
  await settle(false);
  assert.deepEqual([(await state()).modal, await page.locator('#lk-modal').isVisible()], ['closed', true], `${tag}: Esc folds the detail and keeps the modal`);
  const escFocus = await focusId();
  assert.equal(escFocus.id, w2.w2_s1, `${tag}: Esc returns focus to the bar that opened it (${JSON.stringify(escFocus)})`);

  // Esc returns focus to the origin even when focus had moved to another modal control.
  await page.locator(bar).click();
  await settle(true);
  await page.locator('#lk-modal input').first().focus();
  await page.keyboard.press('Escape');
  await settle(false);
  const escOther = await focusId();
  assert.equal(escOther.id, w2.w2_s1, `${tag}: Esc from another control still returns focus to the origin bar (${JSON.stringify(escOther)})`);
  assert.equal(await page.locator('#lk-modal').isVisible(), true, `${tag}: that Esc keeps the modal open`);
}

async function staticRun(browser, theme, vp) {
  const tag = `${theme}/${vp}`, { context, page, errors } = await openPage(browser, { theme, vp });
  try {
    assert.deepEqual(errors, [], tag + ': initialization');
    await waitLabel(page, '1', tag);
    await waitSummary(page, { active: 3, remote: 2, queued: 2 }, `${tag} summary`);
    assert.equal(await page.locator('#locks-trigger').getAttribute('data-state'), 'warn', `${tag}: queued work warns`);
    await checkCapsule(page, tag);
    await checkPlacement(page, vp, tag);
    await checkShortcut(page);
    await openModal(page);
    await checkModalFit(page, vp, tag);
    await checkWindows(page, tag);
    if (vp === 'mobile' && theme === 'dark') await shot(page, 'mobile-impl');
    await closeModal(page);
    assert.deepEqual(errors, [], `${tag}: no page errors`);
  } finally { await context.close(); }
}

async function idleRun(browser) {
  const tag = 'dark/desktop/idle', { context, page, errors } = await openPage(browser, { theme: 'dark', vp: 'desktop', idle: true });
  try {
    await waitLabel(page, '0', tag);
    await waitSummary(page, { active: 0, remote: 0, queued: 0 }, `${tag} idle summary`);
    const st = await page.evaluate(() => {
      const t = document.querySelector('#locks-trigger'), probe = document.createElement('span');
      probe.style.color = 'color-mix(in srgb, var(--wb-muted-fg) 78%, transparent)';
      t.parentNode.appendChild(probe);
      const want = getComputedStyle(probe).color;
      probe.remove();
      return { state: t.dataset.state, color: getComputedStyle(t).color, want };
    });
    assert.equal(st.state, 'idle', `${tag}: idle trigger state`);
    assert.equal(st.color, st.want, `${tag}: numeric zero is muted`);
    await openModal(page);
    const q = await page.evaluate(() => [...document.querySelectorAll('.lk-host-qbadge')].map(b => ({ empty: b.dataset.empty, sup: b.querySelector('.lk-qb-sup').textContent, wait: b.querySelector('.lk-qb-wait').textContent, color: getComputedStyle(b.querySelector('.lk-qb-wait')).color })));
    const muted = await page.evaluate(() => { const p = document.createElement('span'); p.style.color = 'var(--wb-muted-fg)'; document.querySelector('#lk-modal').appendChild(p); const c = getComputedStyle(p).color; p.remove(); return c; });
    for (const b of q) assert.deepEqual(b, { empty: 'true', sup: '0', wait: '0:00:00', color: muted }, `${tag}: muted empty queue badge`);
    assert.equal(await page.locator('#lk-clear-history').count(), 0, `${tag}: history has no clear control`);
    assert.equal(await page.locator('.lk-retired-fold').count(), 0, `${tag}: no retired fold without retired rows`);
    await shot(page, 'idle-impl');
    await closeModal(page);
    assert.deepEqual(errors, [], `${tag}: no page errors`);
  } finally { await context.close(); }
}

async function liveRun(browser) {
  const tag = 'dark/desktop/live', { context, page, errors, posts, reads, readQ, T } = await openPage(browser, { theme: 'dark', vp: 'desktop' });
  try {
    const ids = await step('calls');
    await waitLabel(page, '1', tag);
    await waitSummary(page, { active: 3, remote: 2, queued: 2 }, `${tag} summary`);
    await checkPlacement(page, 'desktop', tag);

    // Idle: no lock timer and no polling while the modal is closed.
    const r0 = reads.length;
    await sleep(2500);
    assert.equal(reads.length, r0, `${tag}: a closed modal never polls /api/locks`);
    assert.equal(await page.evaluate(() => window.__lkTimers.live.size), 0, `${tag}: no timer while closed`);
    assert.ok(readQ.length > 0 && readQ.every(q => q === '?history=0'), `${tag}: closed-modal reads skip history (${JSON.stringify(readQ)})`);

    // Opening always reads the full view, even at an unchanged revision.
    const q0 = readQ.length;
    await openModal(page);
    assert.deepEqual(
      await page.evaluate(() => [...document.querySelectorAll('.lk-seg-btn[aria-pressed="true"]')].map(b => b.dataset.windowHours)),
      ['1'],
      `${tag}: modal initially opens with 1h active`,
    );
    for (let i = 0; i < 250 && !readQ.slice(q0).includes(''); i++) await sleep(20);
    assert.ok(readQ.slice(q0).includes(''), `${tag}: opening issues a full read (${JSON.stringify(readQ.slice(q0))})`);
    await page.waitForFunction(() => document.querySelectorAll('.lk-retired-fold').length > 0);
    assert.equal(await page.evaluate(() => window.__lkTimers.live.size), 1, `${tag}: one 1s timer while open`);
    await page.evaluate(() => { Object.defineProperty(document, 'hidden', { configurable: true, get: () => true }); document.dispatchEvent(new Event('visibilitychange')); });
    assert.equal(await page.evaluate(() => window.__lkTimers.live.size), 0, `${tag}: no timer while the page is hidden`);
    await page.evaluate(() => { delete document.hidden; document.dispatchEvent(new Event('visibilitychange')); });
    assert.equal(await page.evaluate(() => window.__lkTimers.live.size), 1, `${tag}: the timer resumes when shown`);
    await checkModalFit(page, 'desktop', tag);
    await shot(page, 'default-impl');

    // 12+ slot rows scroll vertically under a sticky axis.
    const rows = await page.locator('.lk-slot-row').count();
    assert.ok(rows >= 12, `${tag}: ${rows} slot rows`);
    const sc = await page.evaluate(() => {
      const s = document.querySelector('#lk-tl-scroll'), ax = () => document.querySelector('.lk-sticky-axis').getBoundingClientRect().top;
      const a0 = ax(), h = s.scrollHeight > s.clientHeight;
      s.scrollTop = s.scrollHeight;
      const r = { h, moved: s.scrollTop > 0, axis: Math.abs(ax() - a0) < 1 };
      s.scrollTop = 0;
      return r;
    });
    assert.deepEqual(sc, { h: true, moved: true, axis: true }, `${tag}: vertical scroll with a sticky axis`);

    // The running bar starts at its startTime; its label runs past NOW.
    const geo = await page.evaluate(async run => {
      const v = await (await fetch('/api/locks')).json(), a = v.active.find(x => x.attempt_id === run);
      const bar = document.querySelector(`.lk-bar.is-running[data-lk-id="${run}"]`), tr = bar.parentElement, r = tr.getBoundingClientRect(), b = bar.getBoundingClientRect();
      const now = Date.now(), total = 1 * 3600000, start = now - 0.75 * total;
      const now0 = tr.querySelector('.lk-now-line').getBoundingClientRect().x;
      return { want: (a.started_at - start) / total * 100, left: parseFloat(bar.style.left), px: (b.x - r.x) / r.width * 100, right: b.right, now: now0, content: bar.querySelector('.lk-run-content').getBoundingClientRect().right, addr: bar.querySelector('.lk-run-addr').textContent };
    }, ids.run);
    assert.ok(Math.abs(geo.left - geo.want) < 0.05 && Math.abs(geo.px - geo.want) < 0.2, `${tag}: running bar left equals its startTime position ${JSON.stringify(geo)}`);
    assert.ok(geo.right > geo.now + 20 && geo.content > geo.now, `${tag}: the running label extends past NOW ${JSON.stringify(geo)}`);
    assert.ok(/topic/.test(geo.addr), `${tag}: running bars name their session (${geo.addr})`);
    const ext = await T('js.lk.external');
    const addrs = await page.evaluate(() => ({
      running: [...document.querySelectorAll('.lk-bar.is-running .lk-run-addr')].map(e => e.textContent),
      hist: [...document.querySelectorAll('.lk-bar.is-hist')].filter(b => b.querySelector('.lk-run-addr') || /workspace\/topic/.test(b.textContent)).length,
    }));
    assert.ok(addrs.running.includes(ext), `${tag}: the local holder is labeled external (${addrs.running})`);
    assert.equal(addrs.hist, 0, `${tag}: history bars never name a session`);

    // The builder queue badge: <sup> count and a normal-aligned live wait.
    const qb = '.lk-host-qbadge[data-host-qbadge="builder"]';
    const badge = await page.evaluate(sel => {
      const b = document.querySelector(sel), sup = b.querySelector('.lk-qb-sup'), w = b.querySelector('.lk-qb-wait');
      return { tag: sup.tagName, sup: sup.textContent, wait: w.textContent, supTop: sup.getBoundingClientRect().top, waitTop: w.getBoundingClientRect().top, empty: b.dataset.empty, localEmpty: document.querySelector('.lk-host-qbadge[data-host-qbadge="local"]').dataset.empty };
    }, qb);
    assert.equal(badge.tag, 'SUP');
    assert.equal(badge.sup, '2', `${tag}: two queued on builder`);
    assert.ok(/^0:0[34]:\d\d$/.test(badge.wait), `${tag}: longest wait counts from the oldest enqueue (${badge.wait})`);
    assert.ok(badge.supTop < badge.waitTop, `${tag}: the count is raised, the wait is not`);
    assert.deepEqual([badge.empty, badge.localEmpty], ['false', 'true'], `${tag}: empty badges are muted`);
    const w0 = badge.wait;
    await page.waitForFunction(([sel, w]) => document.querySelector(sel + ' .lk-qb-wait').textContent !== w, [qb, w0]);

    // The popover: title + wait rows, no position numbers or close crosses.
    assert.equal(await page.locator('.lk-q-popover').isHidden(), true, `${tag}: the popover is invisible until its badge opens it`);
    assert.equal(await page.locator('.lk-tl-tip').isHidden(), true, `${tag}: the bar tooltip is invisible until hover`);
    await page.locator(qb).click();
    await page.locator('.lk-q-popover:not([hidden])').waitFor();
    const pop = await page.evaluate(() => {
      const p = document.querySelector('.lk-q-popover'), m = document.querySelector('#lk-modal').getBoundingClientRect(), r = p.getBoundingClientRect();
      return { rows: [...p.querySelectorAll('.lk-qrow')].map(r => ({ text: r.textContent, kids: [...r.children].map(c => c.className), inner: r.querySelectorAll('button').length })), inside: r.x >= m.x && r.right <= m.right && r.y >= m.y && r.bottom <= m.bottom };
    });
    assert.equal(pop.rows.length, 2, `${tag}: two popover rows`);
    for (const r of pop.rows) {
      assert.ok(!/#\d/.test(r.text) && !/[✕×]/.test(r.text) && r.inner === 0, `${tag}: row without #N or close (${r.text})`);
      // The optional cwd/subagent sub line sits between the title and the wait.
      assert.deepEqual(r.kids.filter(k => k !== 'lk-qrow-sub'), ['lk-qrow-title', 'lk-qrow-wait']);
    }
    assert.ok(pop.inside, `${tag}: popover inside the modal`);

    // Remote Dequeue stays disabled until the target has a queue-only handshake.
    // Picking a queue row hands over to the detail panel and closes the popover.
    assert.equal(await page.locator('#lk-modal').getAttribute('data-detail'), 'closed', `${tag}: no detail before a pick`);
    await page.locator(`.lk-qrow[data-lk-id="${ids.q2}"]`).click();
    assert.equal(await page.locator('.lk-q-popover').isHidden(), true, `${tag}: a queue-row pick closes the popover`);
    assert.equal(await page.locator('#lk-modal').getAttribute('data-detail'), 'open', `${tag}: the pick opens the detail`);
    assert.equal(await page.locator('.lk-detail .lk-act-btn').isDisabled(), true, `${tag}: standalone waiter is not dequeueable`);
    assert.equal(await page.locator('#lk-dequeue-why').textContent(), await T('js.lk.dequeue.why'));
    await page.locator(qb).click();
    await page.locator('.lk-q-popover:not([hidden])').waitFor();
    await page.locator(`.lk-qrow[data-lk-id="${ids.q1}"]`).click();
    assert.equal(await page.locator('.lk-detail .lk-act-btn').isDisabled(), true, `${tag}: remote hosted waiter is not dequeueable`);
    assert.equal(posts.filter(p => p.path === '/api/locks/cancel').length, 0);
    assert.deepEqual((await step('calls')).canceled || [], [], `${tag}: no remote controller was stopped`);
    await step('remote-dequeue');
    await page.waitForFunction(sel => document.querySelector(sel + ' .lk-qb-sup').textContent === '1', qb);
    await waitLabel(page, '1', `${tag} remote dequeue`);
    await waitSummary(page, { active: 3, remote: 2, queued: 1 }, `${tag} remote dequeue summary`);
    // Escape is tested against an open popover.
    if (await page.locator('.lk-q-popover').isHidden()) await page.locator(qb).click();
    await page.locator('.lk-q-popover:not([hidden])').waitFor();
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('.lk-q-popover').isHidden(), true, `${tag}: Escape closes the popover first`);
    assert.equal(await page.locator('#lk-modal').isVisible(), true, `${tag}: the first Escape keeps the modal open`);

    // Live stream: enqueue, acquire, release reach the trigger and the modal.
    const live = (await step('enqueue')).live;
    await waitLabel(page, '1', `${tag} enqueue`);
    await waitSummary(page, { active: 3, remote: 2, queued: 2 }, `${tag} enqueue summary`);
    try { await page.waitForFunction(sel => document.querySelector(sel + ' .lk-qb-sup').textContent === '2', qb, { timeout: 10000 }); } catch (e) {
      const st = await page.evaluate(sel => ({ open: !document.querySelector('#lk-backdrop, .lk-backdrop').hidden, sups: [...document.querySelectorAll('.lk-qb-sup')].map(s => s.textContent), badge: (document.querySelector(sel) || {}).outerHTML, summary: (document.querySelector('.lk-mhd-summary') || {}).textContent }), qb);
      assert.fail(`${tag} enqueue badge: ${JSON.stringify(st)} errors=${JSON.stringify(errors)}`);
    }
    await step('acquire');
    await waitLabel(page, '1', `${tag} acquire`);
    await waitSummary(page, { active: 4, remote: 3, queued: 1 }, `${tag} acquire summary`);
    await page.locator(`.lk-slot-row[data-slot="lane-05"] .lk-bar.is-running[data-lk-id="${live}"]`).waitFor();
    await step('release');
    await waitLabel(page, '1', `${tag} release`);
    await waitSummary(page, { active: 3, remote: 2, queued: 1 }, `${tag} release summary`);
    await page.locator(`.lk-slot-row[data-slot="lane-05"] .lk-bar.is-hist.out-pass[data-lk-id="${live}"]`).waitFor();

    // Fence: a click only explains; a 1.5 s hold sends, through a stream re-read.
    await page.locator(`.lk-bar.is-running[data-lk-id="${ids.run}"]`).click();
    const hold = page.locator('.lk-detail .lk-hold-btn');
    // The hint changes text while the hold runs; the button must not move under the pointer.
    await hold.hover();
    const holdY = (await hold.boundingBox()).y;
    await hold.click();
    await page.waitForFunction(t => document.querySelector('.lk-hold-hint').textContent === t, await T('js.lk.hold.short'));
    assert.equal((await hold.boundingBox()).y, holdY, `${tag}: the fence button keeps its place while the hint changes`);
    await sleep(300);
    assert.equal(posts.filter(p => p.path === '/api/locks/fence').length, 0, `${tag}: a short click never fences`);
    assert.equal((await step('calls')).fenced, 0);
    async function holdFence() {
      await hold.evaluate(b => { window.__held = b; });
      const hb = await hold.boundingBox();
      await page.mouse.move(hb.x + hb.width / 2, hb.y + hb.height / 2);
      await page.mouse.down();
      await sleep(500);
      const n = reads.length;
      await step('bump');
      for (let i = 0; i < 50 && reads.length === n; i++) await sleep(20);
      assert.ok(reads.length > n, `${tag}: the stream re-read during the hold`);
      assert.ok(await page.evaluate(() => window.__held.isConnected && window.__held === document.querySelector('.lk-detail .lk-hold-btn')), `${tag}: a re-read keeps the held button`);
      await sleep(1250);
      await page.mouse.up();
    }
    await holdFence();
    // Wait for the fence answer.
    for (let i = 0; i < 250 && !posts.some(p => p.path === '/api/locks/fence' && p.status); i++) await sleep(20);
    await page.waitForFunction(t => document.querySelector('#lk-banner').dataset.tone === 'warn' || document.querySelector('#lk-banner').textContent === t, await T('js.lk.uac'), { timeout: 5000 }).catch(() => {});
    const uac = await page.evaluate(() => ({ text: document.querySelector('#lk-banner').textContent, tone: document.querySelector('#lk-banner').dataset.tone }));
    assert.deepEqual(uac, { text: await T('js.lk.uac'), tone: 'warn' }, `${tag}: uac_elevation_required banner`);
    let fp = posts.filter(p => p.path === '/api/locks/fence');
    assert.equal(fp.length, 1);
    assert.deepEqual(JSON.parse(fp[0].body), { domain: ids.run, lane: 'heavy', profile: 'builder' });
    assert.equal(fp[0].status, 409);
    assert.equal((await step('calls')).fenced, 1);
    await step('fence-ok');
    await page.locator('.lk-detail .lk-hold-btn:not([disabled])').waitFor();
    await holdFence();
    await page.waitForFunction(t => document.querySelector('#lk-banner').textContent === t, await T('js.lk.fence.done'));
    await page.locator(`.lk-bar.is-running.st-fencing[data-lk-id="${ids.run}"]`).waitFor();
    fp = posts.filter(p => p.path === '/api/locks/fence');
    assert.deepEqual([fp.length, fp[1].status, (await step('calls')).fenced], [2, 204, 2], `${tag}: the hold fenced once more`);

    // The timeout history detail: exit 124, localized outcome and limit, fetch_status.
    // Switch from the 1h default to 9h so the seeded 3h/4h history bars are in view.
    await page.locator('.lk-seg-btn[data-window-hours="9"]').click();
    await page.locator('.lk-bar.is-hist.out-timeout').waitFor();
    await page.locator('.lk-bar.is-hist.out-timeout').click();
    const insp = await page.evaluate(() => ({
      chip: document.querySelector('.lk-detail .lk-exit-chip').textContent, is124: document.querySelector('.lk-detail .lk-exit-chip').classList.contains('is-124'),
      grid: document.querySelector('.lk-detail .lk-d-grid').textContent, result: document.querySelector('.lk-detail .lk-d-chip.is-timeout').textContent,
      strip: [...document.querySelectorAll('.lk-detail .lk-d-strip')].map(s => s.textContent).join('|'),
      fetch: document.querySelector('.lk-detail .lk-fetch-status').textContent,
      paths: [...document.querySelectorAll('.lk-detail .lk-fetch-path')].map(b => b.textContent), badge: !!document.querySelector('.lk-bar.is-hist.out-timeout .lk-bar-124'),
    }));
    assert.equal(insp.chip, await T('js.lk.exit124'));
    assert.ok(insp.is124 && insp.badge, `${tag}: 124 is marked on the bar and the chip`);
    assert.equal(insp.result, await T('js.lk.out.timeout'), `${tag}: the result chip is the localized outcome`);
    assert.ok(insp.grid.includes(await page.evaluate(() => window.wsT('js.lk.d.limit', '30:00'))), `${tag}: the 1800 s limit reads 30:00 (${insp.grid})`);
    assert.ok(insp.strip.includes(await page.evaluate(() => window.wsT('js.lk.d.timeout.note', '30:00'))), `${tag}: the timeout strip explains the limit (${insp.strip})`);
    assert.doesNotMatch(insp.grid, /lock_outcome|timeout_sec/, `${tag}: raw wire keys are gone from the grid`);
    assert.equal(insp.fetch, 'fetch_status ok');
    assert.deepEqual(insp.paths, ['out/e2e/report.xml', 'out/e2e/trace.zip']);
    // The metadata grid is valid WHATWG HTML5: a div stack holding two populated
    // dl.lk-d-card groups whose direct div.lk-d-f children are bare dt + dd pairs.
    const conform = await page.evaluate(() => {
      const grid = document.querySelector('.lk-detail .lk-d-grid');
      const cards = [...grid.querySelectorAll(':scope > dl.lk-d-card')];
      const fields = cards.flatMap(c => [...c.querySelectorAll(':scope > div.lk-d-f')]);
      return {
        gridTag: grid.tagName,
        cards: cards.length,
        populated: cards.every(c => c.textContent.trim().length > 0),
        validFields: fields.length > 0 && fields.every(f => f.parentElement.tagName === 'DL' && f.children.length === 2 && f.children[0].tagName === 'DT' && f.children[1].tagName === 'DD'),
        nestedDivs: document.querySelectorAll('.lk-detail dl div div').length,
      };
    });
    assert.deepEqual(conform, { gridTag: 'DIV', cards: 2, populated: true, validFields: true, nestedDivs: 0 }, `${tag}: the metadata grid is two valid dl.lk-d-card groups`);
    await page.mouse.move(2, 2);
    assert.equal(await page.locator('.lk-tl-tip').isHidden(), true, `${tag}: the tooltip leaves with the pointer after a re-render`);
    await shot(page, 'timeout-fetch-impl');

    // History has no clear control; retired rows fold under one collapsed row per host.
    assert.equal(await page.locator('#lk-clear-history').count(), 0, `${tag}: history has no clear control`);
    const api = await page.evaluate(async () => {
      const v = await (await fetch('/api/locks')).json();
      const fold = id => {
        const h = v.hosts.find(x => x.id === id), keys = new Set(h.slots.filter(s => s.retired || h.retired).map(s => s.key));
        return { retired: !!h.retired, keys: [...keys].sort(), n: keys.size, m: v.history.filter(x => x.host_id === id && keys.has(x.slot)).length };
      };
      return { local: fold('local'), oldbox: fold('oldbox'), constructor: fold('constructor'), proto: fold('__proto__'), pool: v.hosts.find(x => x.id === 'local').slots.filter(s => s.lane === 'pool').map(s => [s.key, s.capacity, !!s.retired]) };
    });
    assert.deepEqual(api.local.keys, ['legacy', 'light', 'pool#2', 'pool#3'], `${tag}: local retired rows ${JSON.stringify(api)}`);
    assert.ok(api.local.m >= 6 && api.oldbox.retired && api.oldbox.n === 1 && api.oldbox.m === 2 && api.constructor.retired && api.constructor.n === 1 && api.constructor.m === 1 && api.proto.retired && api.proto.n === 1 && api.proto.m === 1, `${tag}: retired history counts ${JSON.stringify(api)}`);
    assert.deepEqual(api.pool, [['pool#0', 4, false], ['pool#1', 4, false], ['pool#2', 4, true], ['pool#3', 4, true]], `${tag}: the pool lane keeps its history-expanded capacity`);
    const foldText = (n, m) => page.evaluate(([a, b]) => window.wsT('js.lk.retired.fold', a, b), [n, m]);
    const folded = await page.evaluate(() => ({
      folds: [...document.querySelectorAll('.lk-retired-fold')].map(b => {
        const box = document.getElementById(b.getAttribute('aria-controls'));
        return { host: b.dataset.host, expanded: b.getAttribute('aria-expanded'), text: b.querySelector('.lk-retired-txt').textContent, hidden: !!box && box.hidden };
      }),
      retiredRows: document.querySelectorAll('.lk-slot-row.is-retired').length,
      old: (g => g && { cls: g.classList.contains('is-retired'), data: g.dataset.retired, text: g.textContent, qbadge: !!document.querySelector('.lk-host-qbadge[data-host-qbadge="oldbox"]') })(document.querySelector('.lk-host-group[data-host="oldbox"]')),
      pool: [...document.querySelectorAll('.lk-host-group[data-host="local"] .lk-slot-row[data-lane="pool"]')].map(r => [r.dataset.slot, r.dataset.capacity, (r.querySelector('.lk-slot-cap') || {}).textContent || '']),
    }));
    assert.deepEqual(folded.folds, [
      { host: 'local', expanded: 'false', text: await foldText(4, api.local.m), hidden: true },
      { host: '__proto__', expanded: 'false', text: await foldText(1, 1), hidden: true },
      { host: 'constructor', expanded: 'false', text: await foldText(1, 1), hidden: true },
      { host: 'oldbox', expanded: 'false', text: await foldText(1, 2), hidden: true },
    ], `${tag}: one collapsed fold per host with retired rows`);
    assert.equal(folded.retiredRows, 0, `${tag}: collapsed folds render no retired rows`);
    assert.ok(folded.old && folded.old.cls && folded.old.data === 'true' && folded.old.text.includes(await T('js.lk.retired.host')) && !folded.old.qbadge, `${tag}: the retired host is marked and has no queue badge ${JSON.stringify(folded.old)}`);
    for (const host of ['constructor', '__proto__']) {
      const fold = page.locator(`.lk-retired-fold[data-host="${host}"]`);
      await fold.click();
      await page.waitForFunction(id => document.querySelector(`.lk-retired-fold[data-host="${id}"]`).getAttribute('aria-expanded') === 'true', host);
      assert.equal(await fold.getAttribute('aria-expanded'), 'true', `${tag}: ${host} expands on first toggle`);
      assert.equal(await page.locator(`.lk-retired-rows#lk-retired-${host} .lk-slot-row`).count(), 1, `${tag}: ${host} renders its retired row when expanded`);
      await fold.click();
      await page.waitForFunction(id => document.querySelector(`.lk-retired-fold[data-host="${id}"]`).getAttribute('aria-expanded') === 'false', host);
      assert.equal(await fold.getAttribute('aria-expanded'), 'false', `${tag}: ${host} collapses on second toggle`);
      assert.equal(await page.locator(`.lk-retired-rows#lk-retired-${host} .lk-slot-row`).count(), 0, `${tag}: ${host} removes retired rows when collapsed`);
    }
    const cap2 = await page.evaluate(() => window.wsT('js.lk.slot.cap', 2));
    assert.deepEqual(folded.pool, [['pool#0', '4', cap2], ['pool#1', '4', '']], `${tag}: the lane head counts only its current rows`);
    await shot(page, 'retired-collapsed');

    const lf = page.locator('.lk-retired-fold[data-host="local"]');
    await lf.click();
    await page.waitForFunction(() => document.querySelector('.lk-retired-fold[data-host="local"]').getAttribute('aria-expanded') === 'true');
    const opened = await page.evaluate(() => ({
      focus: document.activeElement && document.activeElement.matches('.lk-retired-fold[data-host="local"]'),
      hidden: document.getElementById('lk-retired-local').hidden,
      rows: [...document.querySelectorAll('#lk-retired-local .lk-slot-row')].map(r => ({ slot: r.dataset.slot, retired: r.classList.contains('is-retired') && r.dataset.retired === 'true', bars: r.querySelectorAll('.lk-bar.is-hist').length, cap: !!r.querySelector('.lk-slot-cap'), text: r.querySelector('.lk-slot-label').textContent })),
      other: document.querySelectorAll('.lk-host-group[data-host="oldbox"] .lk-slot-row').length,
    }));
    const inactive = await T('js.lk.retired.slot');
    assert.ok(opened.focus && !opened.hidden && opened.other === 0, `${tag}: expanding keeps focus and opens only its host ${JSON.stringify(opened)}`);
    assert.deepEqual(opened.rows.map(r => r.slot).sort(), api.local.keys, `${tag}: the expanded fold lists the retired rows`);
    assert.ok(opened.rows.every(r => r.retired && r.bars >= 1 && !r.cap && r.text.includes(inactive)), `${tag}: retired rows keep their history bars ${JSON.stringify(opened.rows)}`);
    await shot(page, 'retired-expanded');

    // Retired bars keep tooltip, detail, and filter behavior.
    const rbar = page.locator('#lk-retired-local .lk-slot-row[data-slot="pool#3"] .lk-bar.is-hist').first();
    await rbar.hover();
    await page.locator('.lk-tl-tip:not([hidden])').waitFor();
    const tipText = await page.locator('.lk-tl-tip .lk-tip-hd').textContent();
    assert.ok(tipText.includes('pool · #3'), `${tag}: a retired bar has a tooltip naming its slot (${tipText})`);
    const rid = await rbar.getAttribute('data-lk-id');
    await rbar.click();
    await page.locator(`#lk-retired-local .lk-bar.is-selected[data-lk-id="${rid}"]`).waitFor();
    assert.equal(await page.locator('#lk-modal').getAttribute('data-detail'), 'open', `${tag}: a retired bar opens the detail`);
    assert.ok((await page.locator('.lk-detail').textContent()).includes('go test ./pool/...'), `${tag}: the detail shows the retired attempt`);
    await page.locator('.lk-fchip[data-status-filter="fail"]').click();
    const dim = await page.evaluate(() => ['pool#2', 'pool#3'].map(s => document.querySelector(`#lk-retired-local .lk-slot-row[data-slot="${s}"] .lk-bar.is-hist`).classList.contains('is-dimmed')));
    assert.deepEqual(dim, [false, true], `${tag}: the fail filter dims retired pass bars only`);
    await page.locator('.lk-fchip[data-status-filter="all"]').click();
    await page.mouse.move(2, 2);

    // The 7d window: report the history-bar DOM cost against the fixture size.
    await page.locator('.lk-seg-btn[data-window-hours="168"]').click();
    const seven = await page.evaluate(async () => ({
      bars: document.querySelectorAll('.lk-bar.is-hist').length,
      retired: document.querySelectorAll('.lk-slot-row.is-retired .lk-bar.is-hist').length,
      history: (await (await fetch('/api/locks')).json()).history.length,
    }));
    console.log('HISTBARS 7d ' + JSON.stringify(seven));
    assert.ok(seven.bars >= 1 && seven.bars <= seven.history, `${tag}: at most one bar per history record at 7d ${JSON.stringify(seven)}`);
    await page.locator('.lk-seg-btn[data-window-hours="1"]').click();
    assert.equal(posts.filter(p => p.path === '/api/locks/history/clear').length, 0, `${tag}: nothing posts a history clear`);

    // Wave 2a: multi-slot non-overlapping tracks, capacity-1 parity, user/exclusive badges, and notice surfaces.
    const w2 = await step('wave2a');
    await page.locator(`.lk-slot-row.is-multi[data-slot="multi#0"] .lk-bar.is-running[data-lk-id="${w2.w2_s0}"]`).waitFor({ timeout: 10000 });
    await page.locator(`.lk-slot-row.is-multi[data-slot="multi#1"] .lk-bar.is-running[data-lk-id="${w2.w2_s1}"]`).waitFor({ timeout: 10000 });
    await page.locator(`.lk-slot-row.is-multi[data-slot="excl-lane#1"] .lk-excl-span[data-lk-excl-for="${w2.w2_excl}"]`).waitFor({ timeout: 10000 });
    // The open fold survives the stream re-render; collapsing removes its rows.
    assert.deepEqual(await page.evaluate(() => [document.querySelector('.lk-retired-fold[data-host="local"]').getAttribute('aria-expanded'), document.querySelectorAll('#lk-retired-local .lk-slot-row.is-retired').length]), ['true', 4], `${tag}: the fold stays open across re-renders`);
    await page.locator('.lk-retired-fold[data-host="local"]').click();
    await page.waitForFunction(() => document.querySelectorAll('.lk-slot-row.is-retired').length === 0);

    // Capacity 1 keeps exact Wave 1 compact single-slot DOM.
    const singleRow = await page.evaluate(() => {
      const r = document.querySelector('.lk-host-group[data-host="builder"] .lk-slot-row[data-slot="heavy"]');
      return r ? { multi: r.classList.contains('is-multi'), name: r.querySelector('.lk-slot-name').textContent, cap: !!r.querySelector('.lk-slot-cap') } : null;
    });
    assert.deepEqual(singleRow, { multi: false, name: 'heavy', cap: false }, `${tag}: capacity 1 keeps compact parity`);

    // Capacity 3 renders 3 grouped tracks with zero overlap between concurrent active bars.
    const multiInfo = await page.evaluate(() => {
      const rows = [...document.querySelectorAll('.lk-host-group[data-host="builder"] .lk-slot-row[data-lane="multi"]')];
      return rows.map(r => ({
        slot: r.dataset.slot, cap: r.dataset.capacity, head: r.classList.contains('is-lane-head'),
        cont: r.classList.contains('is-lane-cont'), name: r.querySelector('.lk-slot-name').textContent,
        capPill: (r.querySelector('.lk-slot-cap') || {}).textContent || '',
      }));
    });
    const cap3Label = await page.evaluate(() => window.wsT('js.lk.slot.cap', 3));
    assert.deepEqual(multiInfo, [
      { slot: 'multi#0', cap: '3', head: true, cont: false, name: 'multi · #0', capPill: cap3Label },
      { slot: 'multi#1', cap: '3', head: false, cont: true, name: 'multi · #1', capPill: '' },
      { slot: 'multi#2', cap: '3', head: false, cont: true, name: 'multi · #2', capPill: '' },
    ], `${tag}: multi-slot grouped track structure`);
    const s0Sel = `.lk-bar.is-running[data-lk-id="${w2.w2_s0}"]`;
    const s1Sel = `.lk-bar.is-running[data-lk-id="${w2.w2_s1}"]`;
    await page.locator(s0Sel).scrollIntoViewIfNeeded();
    const b0 = await rect(page, s0Sel);
    const b1 = await rect(page, s1Sel);
    assert.ok(b0 && b1 && !overlap(b0, b1) && b0.b <= b1.y + 0.5, `${tag}: concurrent multi-slot bars do not overlap (${JSON.stringify({ b0, b1 })})`);

    // User badge on bar, plus tooltip notice & breakaway badge on hover, and inspector on click.
    assert.equal(await page.locator(`${s0Sel} .lk-badge.is-user[data-lk-badge="user"]`).count(), 1, `${tag}: user priority badge on running bar`);
    await page.locator(s0Sel).hover();
    await page.locator('.lk-tl-tip:not([hidden])').waitFor();
    const tipW2 = await page.evaluate(() => ({
      user: !!document.querySelector('.lk-tl-tip .lk-badge.is-user'),
      breakaway: !!document.querySelector('.lk-tl-tip .lk-badge.is-breakaway'),
      notice: (document.querySelector('.lk-tl-tip .lk-tip-notice[data-lk-notice="true"]') || {}).textContent || '',
    }));
    assert.ok(tipW2.user && tipW2.breakaway && /job_breakaway enabled/.test(tipW2.notice), `${tag}: tooltip surfaces badges & notice (${JSON.stringify(tipW2)})`);
    await page.locator(s0Sel).click();
    const inspS0 = await page.evaluate(() => ({
      loc: document.querySelector('.lk-detail .lk-d-loc').textContent,
      user: !!document.querySelector('.lk-detail .lk-badge.is-user'),
      breakaway: !!document.querySelector('.lk-detail .lk-badge.is-breakaway'),
      head: document.querySelector('.lk-detail .lk-d-hd').textContent,
      notice: (document.querySelector('.lk-detail [data-lk-notice="true"]') || {}).textContent || '',
      noticeCls: (document.querySelector('.lk-detail [data-lk-notice="true"]') || {}).className || '',
    }));
    assert.equal(inspS0.loc, 'builder · multi · #0');
    assert.ok(inspS0.user && inspS0.breakaway && inspS0.head.includes(cap3Label) && /job_breakaway enabled/.test(inspS0.notice), `${tag}: detail surfaces user/breakaway/cap/notice (${JSON.stringify(inspS0)})`);
    assert.ok(inspS0.noticeCls.includes('is-info'), `${tag}: a running holder's notice is informational, not an alarm (${inspS0.noticeCls})`);
    await page.mouse.move(2, 2);

    // Exclusive active attempt spans sibling track without overlap and selects into inspector.
    const exPrimarySel = `.lk-slot-row[data-slot="excl-lane#0"] .lk-bar.is-running.is-excl[data-lk-id="${w2.w2_excl}"]`;
    const exSpanSel = `.lk-slot-row.is-excl-held[data-slot="excl-lane#1"] .lk-excl-span[data-lk-excl-for="${w2.w2_excl}"]`;
    await page.locator(exPrimarySel).scrollIntoViewIfNeeded();
    const exB0 = await rect(page, exPrimarySel);
    const exB1 = await rect(page, exSpanSel);
    assert.ok(exB0 && exB1 && !overlap(exB0, exB1), `${tag}: exclusive primary bar and sibling span do not overlap`);
    assert.equal(await page.locator(`${exPrimarySel} .lk-badge.is-excl[data-lk-badge="exclusive"]`).count(), 1, `${tag}: exclusive badge on running bar`);
    assert.equal(await page.locator('.lk-slot-row[data-slot="excl-lane#1"] .lk-slot-dot.excl').count(), 1, `${tag}: sibling track dot marks exclusive hold`);
    await page.locator(exSpanSel).click();
    const inspEx = await page.evaluate(() => ({
      loc: document.querySelector('.lk-detail .lk-d-loc').textContent,
      excl: !!document.querySelector('.lk-detail .lk-badge.is-excl'),
      user: !!document.querySelector('.lk-detail .lk-badge.is-user'),
    }));
    assert.deepEqual(inspEx, { loc: 'builder · excl-lane · #0–#1', excl: true, user: true }, `${tag}: exclusive inspector shows range & badges`);

    // Queue popover renders user & exclusive badges on priority/exclusive queued rows.
    await page.locator(qb).click();
    await page.locator('.lk-q-popover:not([hidden])').waitFor();
    const qRowSel = `.lk-qrow[data-lk-id="${w2.w2_q}"]`;
    const qBadges = await page.evaluate(sel => {
      const r = document.querySelector(sel);
      return r ? { user: !!r.querySelector('.lk-badge.is-user'), excl: !!r.querySelector('.lk-badge.is-excl') } : null;
    }, qRowSel);
    assert.deepEqual(qBadges, { user: true, excl: true }, `${tag}: queue popover displays user & exclusive badges`);
    await page.locator(qRowSel).click();
    const inspQ = await page.evaluate(() => ({
      user: !!document.querySelector('.lk-detail .lk-badge.is-user'),
      excl: !!document.querySelector('.lk-detail .lk-badge.is-excl'),
    }));
    assert.deepEqual(inspQ, { user: true, excl: true }, `${tag}: queued detail displays user & exclusive badges`);
    // Esc folds the detail first (the popover already closed on the pick); the modal stays.
    assert.equal(await page.locator('.lk-q-popover').isHidden(), true);
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('#lk-modal').getAttribute('data-detail'), 'closed', `${tag}: Escape folds the detail`);
    assert.equal(await page.locator('#lk-modal').isVisible(), true, `${tag}: the modal survives the detail's Escape`);
    await detailChecks(page, w2, tag);
    // Clear the pointer off the bar clicked in detailChecks so a layout-collapse or
    // 1s-tick hover cannot reopen #lk-tip and intercept Escape in closeModal.
    await page.mouse.move(2, 2);

    await closeModal(page);
    assert.equal(await page.evaluate(() => window.__lkTimers.live.size), 0, `${tag}: closing stops the timer`);
    assert.equal(await page.evaluate(() => document.activeElement && document.activeElement.id), 'locks-trigger', `${tag}: focus returns to the trigger`);

    // The Exec HUD chip shows the queued lock position instead of a clock.
    const view = page.frames().find(x => x !== page.mainFrame() && x.url().includes('/s/livesession'));
    assert.ok(view, 'session frame');
    // At the 1440 desktop width, beside the fixture's interrupt, background,
    // subagent and command badges, the queued chip must fit the strip.
    try { await view.waitForSelector('.xgroup .xchip .xq', { timeout: 15000 }); } catch (e) {
      const d = await view.evaluate(() => {
        const c = document.querySelector('.composer, #composer'), cb = document.querySelector('.cbadges');
        const w = el => el ? { w: el.clientWidth, sw: el.scrollWidth, hidden: el.hidden } : null;
        return { vw: innerWidth, composer: w(c), cbadges: w(cb), group: w(document.querySelector('.xgroup')), chips: [...document.querySelectorAll('.xgroup > *')].map(x => [x.className, x.hidden, x.offsetWidth]),
          sibs: ['bgbadge', 'monbadge', 'sbadge', 'hbadge', 'ucmdbadge', 'ibadge'].map(id => { const x = document.getElementById(id); return [id, x ? x.hidden : 'none', x ? x.offsetWidth : 0]; }) };
      });
      assert.fail(`${tag}: Exec HUD chip hidden: ${JSON.stringify(d)}`);
    }
    assert.equal(await view.locator('.xgroup .xchip[data-xid="exec_lock-queued-agent"]').count(), 0, `${tag}: agent-origin queued chip stays out of the owner strip`);
    const want = await view.evaluate(() => [window.wsT('js.xhud.queued', '1', 'heavy/builder'), window.wsT('js.xhud.queued.eta', '12m')]);
    const chip = await view.evaluate(() => {
      const q = document.querySelector('.xgroup .xchip .xq'), b = q.closest('.xchip');
      return { text: q.textContent, whole: q.scrollWidth <= q.clientWidth, label: b.getAttribute('aria-label'), clock: !!b.querySelector('.xel'), w: b.offsetWidth };
    });
    assert.equal(chip.text, want[0], `${tag}: Exec HUD Queued #N · lane/profile badge`);
    assert.ok(chip.whole && !chip.clock, `${tag}: the queued text is whole and replaces the clock (${JSON.stringify(chip)})`);
    assert.ok(chip.label.includes(want[0] + ' · ' + want[1]), `${tag}: the chip label carries the ETA (${chip.label})`);
    await view.locator('.xgroup .xchip[data-xid="exec_lock-queued-job"]').click();
    await view.waitForFunction(t => { const p = document.querySelector('.xp-meta .xq'); return p && p.textContent === t; }, want[0] + ' · ' + want[1], { timeout: 10000 });
    assert.deepEqual(errors, [], `${tag}: no page errors`);
  } finally { await context.close(); }
}

// WCAG 2.x contrast of the think-ink text on the exclusive badge (a running bar
// and a finished pass bar) and on the striped exclusive span. Colours come from
// computed styles resolved through a canvas; every wash must be opaque, so the
// ratio is against the painted colour, and the minimum over stripes is checked.
const contrastOf = (page, sel) => page.evaluate(s => {
  const el = document.querySelector(s);
  if (!el) return null;
  const cx = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
  const px = css => {
    cx.fillStyle = '#010203';
    cx.fillStyle = css;
    if (cx.fillStyle === '#010203') return null; // canvas ignored a colour it cannot parse
    cx.clearRect(0, 0, 1, 1);
    cx.fillRect(0, 0, 1, 1);
    return [...cx.getImageData(0, 0, 1, 1).data];
  };
  const lum = c => {
    const v = c.slice(0, 3).map(x => { x /= 255; return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); });
    return 0.2126 * v[0] + 0.7152 * v[1] + 0.0722 * v[2];
  };
  const cs = getComputedStyle(el);
  const fg = px(cs.color);
  const washes = [cs.backgroundColor, ...(cs.backgroundImage.match(/(?:rgba?|color)\([^)]*\)/g) || [])].map(px).filter(c => c && c[3] > 0);
  const ratios = fg && washes.length ? washes.map(bg => {
    const a = lum(fg), b = lum(bg);
    return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
  }) : [];
  return { ink: cs.color, washes: washes.length, opaque: washes.every(c => c[3] === 255), min: ratios.length ? Math.min(...ratios) : 0 };
}, sel);

// Non-text stroke on a conversation summary body. The element is built as a body
// child, outside .cc-ag, so the composer's local --ring-think override cannot mask
// an undefined global token. An undefined var() drops the whole border-left
// declaration (style becomes none), so the solid/2px/opaque checks catch it.
const strokeOf = page => page.evaluate(() => {
  const host = document.createElement('div');
  host.className = 'd-summary';
  host.innerHTML = '<summary></summary><div class="d-body"><p>x</p></div>';
  document.body.appendChild(host);
  try {
    const cs = getComputedStyle(host.querySelector('.d-body'));
    const cx = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
    const px = css => {
      cx.fillStyle = '#010203';
      cx.fillStyle = css;
      if (cx.fillStyle === '#010203') return null;
      cx.clearRect(0, 0, 1, 1);
      cx.fillRect(0, 0, 1, 1);
      return [...cx.getImageData(0, 0, 1, 1).data];
    };
    const lum = c => {
      const v = c.slice(0, 3).map(x => { x /= 255; return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); });
      return 0.2126 * v[0] + 0.7152 * v[1] + 0.0722 * v[2];
    };
    const stroke = px(cs.borderLeftColor), card = px(cs.backgroundColor);
    const a = stroke ? lum(stroke) : 0, b = card ? lum(card) : 0;
    return {
      style: cs.borderLeftStyle, width: cs.borderLeftWidth, stroke: cs.borderLeftColor,
      alpha: stroke ? stroke[3] : -1, card: cs.backgroundColor,
      ratio: stroke && card ? (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05) : 0,
    };
  } finally { host.remove(); }
});

async function contrastRun(browser, theme) {
  const tag = `${theme}/desktop/contrast`, { context, page, errors } = await openPage(browser, { theme, vp: 'desktop' });
  try {
    const ids = await step('calls');
    await openModal(page);
    const targets = {
      'running exclusive badge': `.lk-slot-row[data-slot="excl-lane#0"] .lk-bar.is-running.is-excl[data-lk-id="${ids.w2_excl}"] .lk-badge.is-excl[data-lk-badge="exclusive"]`,
      'pass-bar exclusive badge': '.lk-bar.is-hist.out-pass .lk-badge.is-excl[data-lk-badge="exclusive"]',
      'exclusive span': `.lk-slot-row.is-excl-held[data-slot="excl-lane#1"] .lk-excl-span[data-lk-excl-for="${ids.w2_excl}"]`,
    };
    for (const [name, sel] of Object.entries(targets)) {
      await page.locator(sel).first().waitFor({ state: 'attached', timeout: 10000 });
      const m = await contrastOf(page, sel);
      assert.ok(m && m.washes > 0 && m.opaque && m.min >= 4.5, `${tag} ${name}: needs >= 4.5:1 ${JSON.stringify(m)}`);
    }
    const stroke = await strokeOf(page);
    assert.ok(stroke.style === 'solid' && stroke.width === '2px' && stroke.alpha === 255 && stroke.ratio >= 3,
      `${tag} conversation summary stroke: needs solid 2px opaque >= 3:1 on card ${JSON.stringify(stroke)}`);
    assert.deepEqual(errors, [], `${tag}: no page errors`);
  } finally { await context.close(); }
}

// The status bar is a size container: the Memory reading folds away at <=540px and the
// whole telemetry group at <=440px of bar width. Containment must not capture fixed
// descendants of the bar (the popovers anchored to it), so none may be position:fixed.
async function containerChecks(page) {
  const probe = () => page.evaluate(() => {
    const sb = document.querySelector('#shell-bottom'), vis = s => { const e = document.querySelector(s); return !!e && getComputedStyle(e).display !== 'none' && e.getClientRects().length > 0; };
    return { w: sb.getBoundingClientRect().width, type: getComputedStyle(sb).containerType, tele: vis('.lk-tele'), cpu: vis('.lk-tele-it[data-k="cpu"]'), mem: vis('.lk-tele-it[data-k="mem"]'),
      fixed: [...sb.querySelectorAll('*')].filter(e => getComputedStyle(e).position === 'fixed').map(e => e.id || e.className) };
  });
  const vp = page.viewportSize();
  try {
    for (const width of [1440, 520, 420]) {
      await page.setViewportSize({ width, height: vp.height });
      const p = await probe();
      assert.equal(p.type, 'inline-size', 'the status bar is an inline-size container');
      assert.deepEqual(p.fixed, [], 'containment captures no fixed descendant of the bar');
      assert.deepEqual([p.tele, p.cpu, p.mem], [p.w > 440, p.w > 440, p.w > 540], `bar ${p.w}px: telemetry folds at 440 (whole) and 540 (memory)`);
      if (width === 1440) assert.deepEqual([p.cpu, p.mem], [true, true], 'a wide bar shows both readings');
      if (width === 520) assert.ok(p.w > 440 && p.w <= 540, 'the 520px viewport exercises the memory fold: ' + p.w);
      if (width === 420) assert.ok(p.w <= 440, 'the 420px viewport exercises the full fold: ' + p.w);
    }
  } finally { await page.setViewportSize(vp); }
}

// Real production metrics -> modal/SVG/pill path, with route fixtures replacing
// only the optional collector. Poll callbacks are captured above so transitions
// wait for rendered state rather than sleeping for a cadence.
async function telemetryRun(browser, theme) {
  const metrics = { status: 404 };
  const { context, page, errors } = await openPage(browser, { theme, vp: 'desktop', idle: true, metrics, lang: 'de' });
  const pill = page.locator('.lk-tele');
  const hiddenPill = async () => {
    await page.waitForFunction(() => {
      const el = document.querySelector('.lk-tele');
      return el && el.hidden && getComputedStyle(el).display === 'none';
    });
    assert.equal(await pill.isVisible(), false);
    assert.equal(await pill.locator('.lk-tele-v').allTextContents().then(a => a.join('')), '', 'no stale percentages on failure');
  };
  const poll = () => page.evaluate(() => {
    if (!window.__lkTimers.metrics.size) throw Error('metrics poll not installed');
    for (const fn of window.__lkTimers.metrics.values()) fn();
  });
  try {
    await hiddenPill(); // Initial 404 on >760px must not render "| CPU MEM".
    const now = Date.now(), series = Array.from({ length: 17280 }, (_, i) => ({
      ts: now - 86400000 + i * 5000, cpu_pct: 25 + i % 50, mem_pct: 45 + i % 20,
      disk_read_bps: (i % 10) * 1048576, disk_write_bps: 1048576,
    }));
    metrics.status = 200;
    metrics.payload = { hosts: {
      local: { status: 'ok', cpu_pct: 42, mem_pct: 53, mem_used_bytes: 17 * 1073741824,
        mem_total_bytes: 32 * 1073741824, disk_read_bps: 1048576, disk_write_bps: 2097152,
        sampled_at: new Date(now).toISOString(), series },
      builder: { status: 'ok', cpu_pct: 62, mem_pct: 71, series },
    } };
    await page.reload(); // New page retries the optional collector after initial-404 backoff.
    await page.waitForFunction(() => document.querySelector('.lk-tele-v')?.textContent === '42%');
    assert.equal(await pill.isVisible(), true);
    assert.deepEqual(await pill.locator('.lk-tele-v').allTextContents(), ['42%', '17.0G'], 'CPU percent and used-memory GiB');
    // (3087)=a: CPU and Memory are separated by spacing only - no divider element or pseudo-element.
    const tele = await page.evaluate(() => {
      const t = document.querySelector('.lk-tele'), its = [...t.querySelectorAll('.lk-tele-it')];
      const r = its.map(e => e.getBoundingClientRect());
      return {
        kids: [...t.children].map(e => e.className), items: its.map(e => [e.dataset.k, e.dataset.tone, e.querySelectorAll('svg').length, e.children.length]),
        before: [t, ...its].map(e => getComputedStyle(e, '::before').content), after: [t, ...its].map(e => getComputedStyle(e, '::after').content),
        dividers: document.querySelectorAll('#locks-trigger .lk-tele-sep, #locks-trigger .lk-tele-gap, #locks-trigger .lk-tele-lbl').length,
        gap: r[1].left - r[0].right, inLocal: !!t.closest('.lk-chip.local'),
      };
    });
    assert.deepEqual(tele.kids, ['lk-tele-it', 'lk-tele-it'], 'the pill holds two readings and nothing between them');
    assert.deepEqual(tele.items, [['cpu', '', 1, 2], ['mem', '', 1, 2]], 'each reading is icon + value, 42% and 53% are below the warm threshold');
    assert.equal(tele.dividers, 0);
    for (const c of [...tele.before, ...tele.after]) assert.ok(c === 'none' || c === 'normal', 'no pseudo-element divider: ' + c);
    assert.ok(tele.gap >= 0 && tele.gap <= 14, 'the readings are close, separated by spacing only: ' + tele.gap);
    assert.equal(tele.inLocal, true, 'telemetry belongs to the local chip');
    await containerChecks(page);
    await openModal(page);
    const host = page.locator('.lk-host-group[data-host="local"]');
    await page.waitForFunction(() => document.querySelector('.lk-host-group[data-host="local"] .lk-graph-cpu')?.getAttribute('d')?.includes('L'));
    for (const id of ['local', 'builder']) {
      const g = page.locator('.lk-host-group[data-host="' + id + '"]');
      for (const k of ['area', 'cpu', 'mem', 'io']) {
        const d = await g.locator('.lk-graph-' + k).getAttribute('d');
        assert.match(d, /M[-\d.]+,[-\d.]+.*L/, id + ' ' + k + ' real SVG');
        assert.doesNotMatch(d, /NaN|Infinity/);
        assert.ok((d.match(/[ML]/g) || []).length < 16000, 'full-day history produces bounded vertices');
      }
    }
    assert.equal(await host.locator('.lk-m-cpu .lk-m-v').textContent(), '42%');
    assert.equal(await host.locator('.lk-m-mem .lk-m-v').textContent(), '53%');
    assert.equal(await host.locator('.lk-m-mem em').textContent(), 'RAM', 'German telemetry uses the registered locale table');
    assert.match(await host.locator('.lk-host-tele').getAttribute('title'), /Datenträger/);
    assert.equal(await page.locator('.lk-seg-btn[data-window-hours="1"][aria-pressed="true"]').count(), 1, 'telemetry modal initially opens with 1h active');
    const oldPath = await host.locator('.lk-graph-cpu').getAttribute('d');
    await page.locator('.lk-seg-btn[data-window-hours="9"]').click();
    await page.waitForFunction(old => document.querySelector('.lk-host-group[data-host="local"] .lk-graph-cpu').getAttribute('d') !== old, oldPath);
    const path9h = await host.locator('.lk-graph-cpu').getAttribute('d');
    await page.locator('.lk-seg-btn[data-window-hours="1"]').click();
    await page.waitForFunction(old => document.querySelector('.lk-host-group[data-host="local"] .lk-graph-cpu').getAttribute('d') !== old, path9h);
    const track = host.locator('.lk-host-graph-track');
    await track.hover({ position: { x: (await track.boundingBox()).width / 2, y: 20 } });
    await page.waitForFunction(() => document.querySelector('.lk-graph-tip:not([hidden])')?.textContent.includes('Datenträger'));
    // A changed successful payload must patch values and curve without a window change.
    metrics.payload.hosts.local = { ...metrics.payload.hosts.local, cpu_pct: 96, series: series.map(p => ({ ...p, cpu_pct: 96 })) };
    const secondPath = await host.locator('.lk-graph-cpu').getAttribute('d');
    await poll();
    await page.waitForFunction(() => document.querySelector('.lk-tele-v')?.textContent === '96%');
    assert.notEqual(await host.locator('.lk-graph-cpu').getAttribute('d'), secondPath);
    metrics.status = 500;
    await poll();
    await hiddenPill();
    assert.equal(await page.locator('.lk-host-graph-row').first().isVisible(), false);
    // A successful sample followed specifically by 404 also clears and hides.
    metrics.status = 200;
    await page.reload();
    await page.waitForFunction(() => document.querySelector('.lk-tele-v')?.textContent === '96%');
    metrics.status = 404;
    await poll();
    await hiddenPill();
    assert.deepEqual(errors, [], 'telemetry has no page errors');
    console.log('PASS locks telemetry ' + theme + ': 24h SVG, window switch, hover, localized metrics, pill, initial 404 and success -> 500/404');
  } finally { await context.close(); }
}

async function mockupShots(browser) {
  if (!mockup || !shots) return;
  for (const s of ['default', 'timeout-fetch', 'idle', 'mobile']) {
    const page = await browser.newPage({ viewport: VP.desktop });
    await page.goto(pathToFileURL(mockup).href);
    await page.locator('[data-theme-btn="dark"]').click();
    await page.locator(`[data-scenario="${s}"]`).click();
    await sleep(400);
    await shot(s === 'mobile' ? page.locator('#sim-frame') : page, s + '-mockup');
    await page.close();
  }
}

async function traceDumpRun(browser) {
  const now = Date.now(), min = 60000;
  const fixture = {
    rev: 9,
    can_fence: true,
    summary: { active: 1, remote_active: 0, queued: 1, has_suspect: false, has_fencing: false },
    hosts: [
      {
        id: 'local',
        name: 'Local',
        domain: 'local',
        status: 'online',
        slots: [
          { key: 'default', lane: 'default', capacity: 1 },
          { key: 'legacy', lane: 'legacy', capacity: 1, retired: true },
        ],
      },
      {
        id: 'oldbox',
        name: 'oldbox',
        domain: 'remote',
        status: 'idle',
        retired: true,
        slots: [{ key: 'default', lane: 'default', capacity: 1, retired: true }],
      },
    ],
    active: [
      {
        attempt_id: 'att-active-fb',
        host_id: 'local',
        slot: 'default',
        lane: 'default',
        requested_lane: 'heavy',
        lane_fallback: true,
        state: 'running',
        enqueued_at: now - 8 * min,
        started_at: now - 6 * min,
        command: 'go test ./pkg/alpha',
        cwd: '/work/alpha',
        owner: 'livesession',
        exec_id: 'exec_fb_run',
      },
    ],
    queued: [
      {
        attempt_id: 'att-queued-fb',
        host_id: 'local',
        slot: 'default',
        lane: 'default',
        requested_lane: 'heavy',
        lane_fallback: true,
        state: 'queued',
        queue_position: 1,
        enqueued_at: now - 3 * min,
        command: 'go test ./pkg/beta',
        cwd: '/work/alpha',
        owner: 'livesession',
        exec_id: 'exec_fb_q',
      },
    ],
    history: [
      {
        attempt_id: 'att-hist-match',
        host_id: 'local',
        slot: 'default',
        lane: 'default',
        requested_lane: 'gpu',
        lane_fallback: true,
        outcome: 'pass',
        exit_code: 0,
        enqueued_at: now - 40 * min,
        started_at: now - 38 * min,
        finished_at: now - 30 * min,
        duration_ms: 8 * min,
        command: 'go test ./pkg/gamma',
        cwd: '/work/alpha',
      },
      {
        attempt_id: 'att-hist-dim',
        host_id: 'local',
        slot: 'default',
        lane: 'default',
        outcome: 'fail',
        exit_code: 1,
        enqueued_at: now - 25 * min,
        started_at: now - 24 * min,
        finished_at: now - 20 * min,
        duration_ms: 4 * min,
        command: 'npm run lint',
        cwd: '/work/other',
      },
      {
        attempt_id: 'att-hist-retired-slot',
        host_id: 'local',
        slot: 'legacy',
        lane: 'legacy',
        outcome: 'pass',
        exit_code: 0,
        started_at: now - 50 * min,
        finished_at: now - 45 * min,
        duration_ms: 5 * min,
        command: 'go test ./pkg/legacy',
        cwd: '/work/alpha',
      },
      {
        attempt_id: 'att-hist-retired-host',
        host_id: 'oldbox',
        slot: 'default',
        lane: 'default',
        outcome: 'pass',
        exit_code: 0,
        started_at: now - 55 * min,
        finished_at: now - 51 * min,
        duration_ms: 4 * min,
        command: 'go test ./pkg/oldbox',
        cwd: '/work/alpha',
      },
    ],
  };

  // Run English full suite (a)-(e), double-submit guard, Backquote guard, no-session guard.
  const enPage = await openPage(browser, { theme: 'dark', vp: 'desktop', locksView: fixture, lang: 'en' });
  try {
    const { page, errors, T } = enPage;
    assert.deepEqual(errors, [], 'trace-dump en: initialization');
    const posted = [];
    let holdPost = null;
    await page.route('**/s/*/message', async route => {
      const req = route.request();
      const url = new URL(req.url());
      const body = JSON.parse(req.postData() || '{}');
      posted.push({ path: url.pathname, body });
      if (holdPost) {
        const waiter = holdPost;
        holdPost = null;
        await waiter.promise;
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ id: '20261211T120000.000000001Z-abcdef01', merged: false, textFiles: 1, steered: false }),
      });
    });

    await openModal(page);
    await checkModalFit(page, 'desktop', 'trace-dump en');

    // (b) Fallback item renders on the default slot row (no phantom heavy row) with verbatim requested_lane + fallback note.
    const fbNoteEn = await T('js.lk.lane.fallback');
    assert.equal(await page.locator('.lk-slot-row[data-lane="heavy"]').count(), 0, 'no phantom heavy row');
    assert.equal(await page.locator('.lk-slot-row[data-slot="default"]').count(), 1, 'default slot row exists');
    const rowLabelText = await page.locator('.lk-slot-row[data-slot="default"] .lk-slot-label').textContent();
    assert.ok(rowLabelText.includes('heavy') && rowLabelText.includes(fbNoteEn), 'slot row label annotates fallback: ' + rowLabelText);
    const activeBarText = await page.locator('.lk-bar[data-lk-id="att-active-fb"]').textContent();
    assert.ok(activeBarText.includes('heavy') && activeBarText.includes(fbNoteEn), 'active bar annotates fallback: ' + activeBarText);
    const histBarText = await page.locator('.lk-bar[data-lk-id="att-hist-match"]').textContent();
    assert.ok(histBarText.includes('gpu') && histBarText.includes(fbNoteEn), 'history bar annotates fallback: ' + histBarText);

    // Hover tooltip shows fallback note.
    await page.locator('.lk-bar[data-lk-id="att-active-fb"]').hover();
    await page.waitForFunction(() => !document.querySelector('.lk-tl-tip').hidden);
    const tipText = await page.locator('.lk-tl-tip').textContent();
    assert.ok(tipText.includes('heavy') && tipText.includes(fbNoteEn), 'tooltip annotates fallback: ' + tipText);

    // Queued popover row shows fallback note.
    await page.locator('.lk-host-qbadge[data-host-qbadge="local"]').click();
    await page.waitForFunction(() => !document.querySelector('.lk-q-popover').hidden);
    const qRowText = await page.locator('.lk-qrow[data-lk-id="att-queued-fb"]').textContent();
    assert.ok(qRowText.includes('heavy') && qRowText.includes(fbNoteEn), 'queued row annotates fallback: ' + qRowText);

    // Detail panel shows fallback note.
    await page.locator('.lk-qrow[data-lk-id="att-queued-fb"]').click();
    await page.waitForFunction(() => document.querySelector('#lk-modal').getAttribute('data-detail') === 'open');
    const detailText = await page.locator('#lk-detail').textContent();
    assert.ok(detailText.includes('heavy') && detailText.includes(fbNoteEn), 'detail panel annotates fallback: ' + detailText);
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => document.querySelector('#lk-modal').getAttribute('data-detail') === 'closed');

    // Backquote while analyze input is focused must NOT close the modal.
    const analyzeInput = page.locator('#lk-analyze-input');
    await analyzeInput.focus();
    await page.keyboard.press('Backquote');
    assert.equal(await page.locator('#lk-backdrop').evaluate(el => el.hidden), false, 'Backquote inside analyze input keeps modal open');

    // (a) + (c) Filter + query, collapsed retired folds excluded, switched data-rid targeted.
    await page.locator('#lk-search').fill('go test');
    await page.waitForFunction(() => document.querySelector('.lk-bar[data-lk-id="att-hist-dim"]')?.classList.contains('is-dimmed'));
    // Confirm retired folds remain collapsed.
    assert.equal(await page.locator('.lk-bar[data-lk-id="att-hist-retired-slot"]').count(), 0, 'retired slot fold collapsed');
    assert.equal(await page.locator('.lk-bar[data-lk-id="att-hist-retired-host"]').count(), 0, 'retired host fold collapsed');

    const renderedIds = await page.evaluate(() => [...document.querySelectorAll('.lk-bar:not(.is-dimmed)')].map(el => el.getAttribute('data-lk-id')).sort());
    assert.deepEqual(renderedIds, ['att-active-fb', 'att-hist-match'], 'rendered non-dimmed timeline bars');

    // Switch data-rid on <html> before submit to prove live active-session targeting.
    await page.evaluate(() => document.documentElement.setAttribute('data-rid', 'switched-session-rid'));
    await analyzeInput.fill('Find slow tests please');

    // Also verify double-submit guard while the first POST is pending.
    let releaseFirst;
    holdPost = { promise: new Promise(r => { releaseFirst = r; }) };
    await page.locator('#lk-analyze-btn').click();
    await page.waitForFunction(() => document.querySelector('#lk-analyze-btn').disabled === true);
    assert.equal(await page.locator('#lk-analyze-btn').getAttribute('aria-busy'), 'true');
    // Attempt a second submit while in flight: must be ignored.
    await page.evaluate(() => document.querySelector('#lk-analyze-form').dispatchEvent(new Event('submit', { cancelable: true })));
    releaseFirst();

    const sentText = await T('js.lk.analyze.sent');
    await page.waitForFunction(want => document.querySelector('#lk-analyze-status')?.textContent === want, sentText);
    assert.equal(await analyzeInput.inputValue(), '', 'input cleared after send');
    assert.equal(posted.length, 1, 'double-submit sent only one request');
    assert.equal(posted[0].path, '/s/switched-session-rid/message');
    assert.equal(posted[0].body.text, 'Find slow tests please\n\n[Text #1]');
    assert.deepEqual(posted[0].body.chips, []);
    assert.deepEqual(posted[0].body.topics, []);
    assert.deepEqual(posted[0].body.mentions, []);
    assert.equal(posted[0].body.textFiles.length, 1);
    assert.equal(posted[0].body.textFiles[0].name, 'lock-monitor-trace.md');
    assert.equal(posted[0].body.textFiles[0].n, 1);
    const decoded = Buffer.from(posted[0].body.textFiles[0].data, 'base64').toString('utf8');
    const dumpIds = [...decoded.matchAll(/attempt=`([^`]+)`/g)].map(m => m[1]).sort();
    assert.deepEqual(dumpIds, ['att-active-fb', 'att-hist-match', 'att-queued-fb'], 'dump matches rendered non-dimmed bars + queued row, excluding dimmed and collapsed retired folds');
    assert.match(decoded, /- excluded_dimmed: 1/);
    assert.doesNotMatch(decoded, /att-hist-dim|att-hist-retired-slot|att-hist-retired-host/);
    assert.match(decoded, /requested_lane=`heavy` \(not in lane profile; default fallback\)/);

    // (e) Zero visible rows posts nothing and shows inline notice.
    await page.locator('#lk-search').fill('__no_matching_item__');
    await page.waitForFunction(() => document.querySelectorAll('.lk-bar:not(.is-dimmed)').length === 0);
    await page.locator('#lk-analyze-btn').click();
    const emptyText = await T('js.lk.analyze.empty');
    await page.waitForFunction(want => document.querySelector('#lk-analyze-status')?.textContent === want, emptyText);
    assert.equal(posted.length, 1, 'zero visible rows sends nothing');

    // Missing data-rid posts nothing and shows no-session error.
    await page.locator('#lk-search').fill('');
    await page.evaluate(() => document.documentElement.setAttribute('data-rid', ''));
    await page.locator('#lk-analyze-btn').click();
    const noSessText = await T('js.lk.analyze.nosession');
    await page.waitForFunction(want => document.querySelector('#lk-analyze-status')?.textContent === want, noSessText);
    assert.equal(posted.length, 1, 'missing rid sends nothing');

    assert.deepEqual(errors, [], 'trace-dump en: no page errors');
  } finally { await enPage.context.close(); }

  // (d) Korean locale: empty input posts localized default prompt equal to placeholder, and fallback note uses exact Korean copy.
  const koPage = await openPage(browser, { theme: 'light', vp: 'desktop', locksView: fixture, lang: 'ko' });
  try {
    const { page, errors, T } = koPage;
    assert.deepEqual(errors, [], 'trace-dump ko: initialization');
    const posted = [];
    await page.route('**/s/*/message', async route => {
      posted.push({ path: new URL(route.request().url()).pathname, body: JSON.parse(route.request().postData() || '{}') });
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ id: '20261211T120000.000000002Z-12345678', merged: false, textFiles: 1, steered: false }),
      });
    });

    await openModal(page);
    const fbNoteKo = await T('js.lk.lane.fallback');
    assert.equal(fbNoteKo, '프로필 미등록 (default 폴백)');
    const barKo = await page.locator('.lk-bar[data-lk-id="att-active-fb"]').textContent();
    assert.ok(barKo.includes('heavy') && barKo.includes(fbNoteKo), 'ko active bar fallback note: ' + barKo);

    const placeholder = await page.locator('#lk-analyze-input').getAttribute('placeholder');
    assert.equal(placeholder, await T('js.lk.analyze.placeholder'));
    assert.ok(placeholder.length > 0);
    await page.locator('#lk-analyze-input').fill('   ');
    await page.locator('#lk-analyze-input').press('Enter');
    const sentKo = await T('js.lk.analyze.sent');
    await page.waitForFunction(want => document.querySelector('#lk-analyze-status')?.textContent === want, sentKo);
    assert.equal(posted.length, 1);
    assert.equal(posted[0].body.text, placeholder + '\n\n[Text #1]');
    assert.equal(posted[0].body.textFiles.length, 1);
    const decodedKo = Buffer.from(posted[0].body.textFiles[0].data, 'base64').toString('utf8');
    assert.match(decodedKo, /# Lock Monitor Trace/);
    assert.deepEqual(errors, [], 'trace-dump ko: no page errors');
  } finally { await koPage.context.close(); }
  console.log('PASS locks trace-dump: fallback annotation (en/ko), visible-row dump, switched rid, default prompt, zero-visible notice, double-submit guard, Backquote guard');
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    if (process.env.WS_LOCKS_TRACE_DUMP_ONLY) {
      await traceDumpRun(browser);
      return;
    }
    if (process.env.WS_LOCKS_TELEMETRY_ONLY) {
      await telemetryRun(browser, 'dark');
      await telemetryRun(browser, 'light');
      return;
    }
    if (process.env.WS_LOCKS_SHORTCUT_ONLY) {
      const {context, page, errors} = await openPage(browser, {theme:'dark', vp:'desktop', idle:true});
      try { assert.deepEqual(errors, [], 'shortcut initialization'); await checkShortcut(page); await checkConversationShortcut(page); assert.deepEqual(errors, []); }
      finally { await context.close(); }
      console.log('PASS locks bare Backquote shortcut: EN/Korean, modifiers, IME, repeat, prevented, editable/terminal/search guards');
      return;
    }
    await staticRun(browser, 'light', 'desktop');
    await staticRun(browser, 'dark', 'mobile');
    await staticRun(browser, 'light', 'mobile');
    await idleRun(browser);
    await liveRun(browser);
    await contrastRun(browser, 'light');
    await contrastRun(browser, 'dark');
    await mockupShots(browser);
    console.log('PASS locks timeline: light/desktop, dark/mobile, light/mobile, dark/desktop/idle, dark/desktop/live, light+dark think-ink contrast');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; }).finally(() => process.stdin.destroy());
