'use strict';
// Chromium acceptance for the tab-scoped live-watch intent of preview cards
// (assets/preview-track.js): what re-arms a watch, and what ends the intent.
// Run by TestPreviewTrackBrowser, one process per scenario:
//   node preview-track-persist.browser.cjs <base> <project> <scenario> <snapshot of livetrack>
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, root, scenario, snapshotPath] = process.argv.slice(2);
const HOME = 'livesession', PEER = 'livepeer', STORE = 'ws.dashboard.preview-track.';
const file = 'preview-track-persist-' + scenario + '.txt', other = 'preview-track-persist-' + scenario + '-b.txt';
const write = (name, text) => fs.writeFileSync(path.join(root, name), text);
const errors = [], dialogs = [], previews = [], watches = [];
let ctx, tab, page;

const refresh = id => page.locator('[data-card="' + id + '"] .bc-acts [data-pv-refresh], [data-global-card="' + id + '"] [data-pv-refresh]');
const cardEl = id => page.locator('.bcard[data-card="' + id + '"]');
const text = id => page.locator('[data-card="' + id + '"] .pv-txt, [data-global-card="' + id + '"] .pv-txt');
const editor = id => cardEl(id).locator('textarea.pv-editor');
const notice = id => cardEl(id).locator('[data-pv-banner="track-error"]');
const openSockets = () => watches.filter(w => !w.closed);
const frames = () => page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));

function attach(t) {
  t.on('pageerror', e => errors.push(e.message));
  t.on('console', m => {
    if (m.type() !== 'error') return;
    const location = m.location().url || '';
    if (/favicon|\/tracker\/stores|\/tickets\/graph|\/api\/voice\/capabilities/.test(location)) return;
    errors.push(m.text() + ' ' + location);
  });
  t.on('dialog', async d => { dialogs.push(d.type() + ': ' + d.message()); await d.dismiss(); });
  t.on('request', r => { if (/\/fs\/preview\?/.test(r.url())) previews.push(r.url()); });
  t.on('websocket', ws => {
    if (!/\/fs\/watch\?/.test(ws.url())) return;
    const w = { url: ws.url(), closed: false };
    watches.push(w);
    ws.on('close', () => { w.closed = true; });
  });
}
// Only a page with a conversation gallery can swap sessions in place.
async function ready(f, rid) {
  await f.waitForFunction(rid => window.WsPreview && window.WsSessionState && WsSessionState().rid === rid &&
    window.WsCards && WsCards.bound() && WsCards.gallery() && !WsCards.gallery().hasAttribute('data-session-hold') && (window.wsCanSwapSession || !document.getElementById('conv-gal')), rid);
}
async function resolveFrame(t, rid) {
  let f = null;
  await waitUntil('session frame of ' + rid, async () => {
    const h = await t.locator('iframe.sframe.on').elementHandle();
    f = h && await h.contentFrame();
    return !!f && !f.isDetached() && await f.evaluate(rid => !!window.WsSessionState && WsSessionState().rid === rid, rid).catch(() => false);
  });
  await ready(f, rid);
  return f;
}
// A draft write still in flight, as right after a swap, makes the page ask
// before it unloads. Finish it first: the prompt is not under test here.
const settleDraft = () => waitUntil('draft written', () => page.evaluate(() => window.wsPersistDraftForWindowClose()));
async function visit(rid) {
  if (page) await settleDraft();
  await tab.goto(base + '/s/' + rid, { waitUntil: 'domcontentloaded' });
  page = await resolveFrame(tab, rid);
}
async function reload(rid = HOME) {
  await settleDraft();
  await tab.reload({ waitUntil: 'domcontentloaded' });
  page = await resolveFrame(tab, rid);
}
const nav = rid => page.evaluate(rid => parent.postMessage({ wsShell: 'nav', href: '/s/' + rid, force: true }, location.origin), rid);
// A warm swap keeps the frame's document, so the marker must survive it.
async function swap(rid) {
  await page.evaluate(() => { window.__warm = true; });
  await nav(rid);
  await ready(page, rid);
  assert.equal(await page.evaluate(() => window.__warm), true, 'the session changed by a warm swap');
}
const stored = (scope = HOME) => page.evaluate(k => sessionStorage.getItem(k), STORE + scope);
async function entry(id, scope) { return (JSON.parse(await stored(scope) || '{}'))[id] || null; }
async function kept(id, scope, name = file) {
  const e = await entry(id, scope);
  assert.equal(e && e.path, name, 'the entry of the card is kept');
}
async function cleared(scope) { await waitUntil('entry cleared', async () => await stored(scope) === null); }
const attr = (id, name) => refresh(id).getAttribute(name);
const tracking = (id, on) => waitUntil('data-tracking=' + on, async () => await attr(id, 'data-tracking') === String(on));
const trackable = id => waitUntil('watchable answer', async () => await refresh(id).count() === 1 && await attr(id, 'data-trackable') === 'true');
const shows = (id, want) => waitUntil('card shows ' + want, async () => await text(id).count() === 1 && (await text(id).textContent()).includes(want));
async function open(name = file, options = { keep: true }) {
  const id = await page.evaluate(({ name, options }) => WsPreview.open(name, options).id, { name, options });
  await trackable(id);
  return id;
}
async function press(id, before) {
  await refresh(id).scrollIntoViewIfNeeded();
  const b = await refresh(id).boundingBox();
  await tab.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
  if (before) await before();
  await tab.mouse.down();
}
// watchHold records, inside the page, the button as the next hold begins on it
// and whether that hold has left the button again.
const watchHold = id => refresh(id).evaluate(b => {
  const log = window.__hold = { began: null, ended: false };
  new MutationObserver((_, observer) => {
    const on = b.classList.contains('is-holding');
    if (on && !log.began) log.began = { tracking: b.getAttribute('data-tracking'), sockets: window.__watchSockets.length };
    if (!on && log.began) { log.ended = true; observer.disconnect(); }
  }).observe(b, { attributes: true, attributeFilter: ['class'] });
});
const holdEnded = () => waitUntil('the hold ran to its end', () => page.evaluate(() => window.__hold.ended));
// holdThrough keeps the button down for the whole hold, whatever it changes.
async function holdThrough(id) {
  await press(id, () => watchHold(id));
  await holdEnded();
  await tab.mouse.up();
}
// holdPreview keeps back every preview answer for name until release.
async function holdPreview(name) {
  let release, asked = 0;
  const held = new Promise(resolve => { release = resolve; });
  const match = url => url.pathname.endsWith('/fs/preview') && url.searchParams.get('path') === name;
  await tab.route(match, async route => { asked++; await held; await route.continue(); });
  return { asked: () => waitUntil('preview asked for ' + name, () => asked > 0), release };
}
// failPreview answers every preview request for name with status, until the
// returned function takes the route away and accounts for the reports.
async function failPreview(name, status) {
  let failed = 0;
  const match = url => url.pathname.endsWith('/fs/preview') && url.searchParams.get('path') === name;
  await tab.route(match, route => { failed++; return route.fulfill({ status, body: 'refused by the scenario' }); });
  return async () => {
    await tab.unroute(match);
    await waitUntil('failed answer reported', () => failed > 0 && errors.length === failed);
    for (const error of errors) assert.match(error, new RegExp('\\b' + status + '\\b.*/fs/preview\\?'), 'only the injected answer is reported');
    errors.length = 0;
  };
}
const says = async (id, key) => {
  const want = await page.evaluate(k => wsT(k), key);
  await waitUntil('card says ' + key, async () => (await cardEl(id).textContent()).includes(want));
};
const remember = (value, scope = HOME) => page.evaluate(([k, v]) => sessionStorage.setItem(k, v), [STORE + scope, value]);
async function dirty(id) {
  await cardEl(id).locator('[data-pv-eye]').click();
  await editor(id).waitFor({ state: 'visible' });
  await cleared();
  await editor(id).fill('unsaved draft\n');
  await page.waitForFunction(id => WsPreview.isDirty(WsCards.list().find(c => c.id === id)), id);
}
async function hold(id, on) {
  await press(id);
  await tracking(id, on);
  await tab.mouse.up();
}
// arm holds Refresh and returns once the watch is open and remembered.
async function arm(id, scope) {
  const n = watches.length;
  await hold(id, true);
  await waitUntil('watch socket', () => watches.length === n + 1 && !watches[n].closed);
  await waitUntil('entry stored', async () => !!await entry(id, scope));
}
async function rearmed(id, n) {
  await tracking(id, true);
  await waitUntil('new watch socket', () => watches.length === n + 1 && !watches[n].closed);
}
// idle is the causal barrier for "does not re-arm": the card holds the applied
// answer re-arm runs on and is trackable, and the frames after it have settled.
async function idle(id, n) {
  await trackable(id);
  await page.waitForFunction(id => {
    const c = WsCards.list().find(c => c.id === id), t = c && c._pvTrack;
    return !!(t && t.answer && t.answerFor && t.lastSync);
  }, id);
  await frames();
  assert.equal(await attr(id, 'data-tracking'), 'false', 'the card is not watching');
  assert.equal(watches.length, n, 'no watch socket was opened');
}
async function staysIdle(id) {
  const n = watches.length;
  await swap(PEER); await swap(HOME);
  await idle(id, n);
  await reload();
  await idle(id, n);
  assert.equal(await stored(), null, 'nothing is remembered');
}
// drop closes the live socket under the page, which reaches WsOpenStream's
// drop path like a lost connection.
async function drop() {
  await page.evaluate(() => window.__watchSockets[window.__watchSockets.length - 1].close());
  await waitUntil('watch sockets closed', () => openSockets().length === 0);
}
const exitPage = () => page.evaluate(() => { window.dispatchEvent(new Event('beforeunload')); });
async function api(body) {
  const r = await page.evaluate(async body => {
    const r = await fetch('/api/gallery/global-panels', { method: 'POST', credentials: 'same-origin', cache: 'no-store', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    return { status: r.status, body: await r.json() };
  }, body);
  assert.equal(r.status, 200, JSON.stringify(r));
  return r.body;
}
// fillWatchCap takes every free file watch of the daemon with real event
// streams, until the route itself answers 429.
async function fillWatchCap() {
  const held = [], cookie = (await ctx.cookies(base)).map(c => c.name + '=' + c.value).join('; ');
  for (let i = 0; i < 120; i++) {
    const name = 'file' + String(i).padStart(3, '0') + '.txt';
    const res = await new Promise((resolve, reject) => {
      http.get(base + '/s/' + HOME + '/fs/watch?path=' + name, { agent: false, headers: { cookie } }, resolve).on('error', reject);
    });
    res.on('error', () => {});
    if (res.statusCode === 429) { res.destroy(); return held; }
    assert.equal(res.statusCode, 200, 'filler watch ' + name);
    held.push(res);
  }
  throw new Error('the watch cap was never reached');
}

const tests = {
  async swap_rearm() {
    const id = await open();
    await arm(id);
    const n = watches.length;
    await swap(PEER);
    await waitUntil('the swap closed the watch', () => openSockets().length === 0);
    write(file, 'edited while away\n');
    await swap(HOME);
    await rearmed(id, n);
    await shows(id, 'edited while away');
    await kept(id);
    write(file, 'edited after return\n');
    await shows(id, 'edited after return');
    // A failed answer on return keeps the intent; a later good one resumes it.
    const m = watches.length;
    await swap(PEER);
    await waitUntil('the swap closed the watch', () => openSockets().length === 0);
    const restore = await failPreview(file, 500);
    await swap(HOME);
    await says(id, 'js.preview.failed');
    await frames();
    assert.equal(await attr(id, 'data-tracking'), 'false');
    assert.equal(watches.length, m, 'a failed answer arms nothing');
    await kept(id);
    await restore();
    await refresh(id).click();
    await rearmed(id, m);
    await shows(id, 'edited after return');
    await kept(id);
  },
  async reload_rearm() {
    const id = await open();
    await arm(id);
    const n = watches.length;
    // The edit lands while the reload is on its way to the server.
    let away = 0;
    await tab.route(base + '/s/' + HOME, async route => {
      if (route.request().isNavigationRequest() && !away++) write(file, 'edited while away\n');
      await route.continue();
    });
    await reload();
    assert(away > 0, 'the edit was made during the reload');
    await rearmed(id, n);
    await shows(id, 'edited while away');
    await kept(id);
    write(file, 'edited after return\n');
    await shows(id, 'edited after return');
  },
  async stop_clears() {
    const id = await open();
    await arm(id);
    await kept(id);
    const saved = await stored();
    await hold(id, false);
    await cleared();
    await staysIdle(id);
    // A stop while no watch runs yet: the start still waits on the discard
    // prompt, and the intent is back as another frame of the tab would put it.
    const n = watches.length;
    await dirty(id);
    await remember(saved);
    await holdThrough(id);
    const guard = cardEl(id).locator('[data-pv-banner="guard"]');
    await guard.waitFor({ state: 'visible' });
    await kept(id);
    await holdThrough(id);
    await cleared();
    assert.equal(await attr(id, 'data-tracking'), 'false');
    assert.equal(watches.length, n, 'nothing was watched');
    await guard.locator('[data-pv-guard="cancel"]').click();
  },
  async close_clears() {
    let id = await open();
    await arm(id);
    await kept(id);
    await cardEl(id).locator('.bc-close').click();
    await cardEl(id).waitFor({ state: 'detached' });
    await cleared();
    const n = watches.length;
    await swap(PEER); await swap(HOME);
    id = await open();
    await idle(id, n);
    await reload();
    await idle(id, n);
    assert.equal(await stored(), null);
  },
  async retarget_clears() {
    write(other, 'second file\n');
    const id = await open(file, {});
    await arm(id);
    await kept(id);
    assert.equal(await page.evaluate(name => WsPreview.open(name).id, other), id, 'the transient card is reused');
    await tracking(id, false);
    await shows(id, 'second file');
    await cleared();
    // A retarget while no watch runs. The new file's answer is held, so only
    // the stop itself can have cleared the intent.
    await remember(JSON.stringify({ [id]: { path: other, root: '' } }));
    await kept(id, HOME, other);
    const answer = await holdPreview(file);
    assert.equal(await page.evaluate(name => WsPreview.open(name).id, file), id, 'the transient card is reused');
    await answer.asked();
    await cleared();
    answer.release();
    await shows(id, 'first text');
    await staysIdle(id);
    // A restored intent for another path than the card shows is dropped.
    await trackable(id);
    const n = watches.length;
    await remember(JSON.stringify({ [id]: { path: other, root: '' } }));
    await reload();
    await idle(id, n);
    assert.equal(await stored(), null, 'the mismatched intent is cleared');
  },
  async delete_clears() {
    const id = await open();
    await arm(id);
    await kept(id);
    // A missing-file answer under a live watch does not end it by itself.
    const restore = await failPreview(file, 404);
    await refresh(id).click();
    await says(id, 'js.preview.missing');
    await frames();
    assert.equal(await attr(id, 'data-tracking'), 'true');
    await kept(id);
    await restore();
    await refresh(id).click();
    await shows(id, 'first text');
    // Deleted under a live watch.
    fs.unlinkSync(path.join(root, file));
    await notice(id).waitFor({ state: 'visible' });
    await cleared();
    write(file, 'created again\n');
    await staysIdle(id);
    // Deleted while the session is away: the missing-file answer ends it.
    await arm(id);
    let n = watches.length;
    await swap(PEER);
    await waitUntil('the swap closed the watch', () => openSockets().length === 0);
    fs.unlinkSync(path.join(root, file));
    await swap(HOME);
    await cleared();
    assert.equal(watches.length, n, 'a missing file is not watched');
    // The missing file is this scenario's own input: exactly one report.
    await waitUntil('missing file reported', () => errors.length > 0);
    assert.equal(errors.length, 1, JSON.stringify(errors));
    assert.match(errors[0], /\b404\b.*\/fs\/preview\?/, 'the preview answered 404');
    errors.length = 0;
    write(file, 'created once more\n');
    await reload();
    await idle(id, n);
  },
  async edit_clears() {
    const id = await open();
    await arm(id);
    await kept(id);
    await cardEl(id).locator('[data-pv-eye]').click();
    await editor(id).waitFor({ state: 'visible' });
    await tracking(id, false);
    await cleared();
    await staysIdle(id);
  },
  async failed_clears() {
    const id = await open();
    await arm(id);
    const n = watches.length;
    await swap(PEER);
    await waitUntil('the swap closed the watch', () => openSockets().length === 0);
    const held = await fillWatchCap();
    try {
      await swap(HOME);
      await waitUntil('the resumed watch was tried', () => watches.length === n + 1);
      await notice(id).waitFor({ state: 'visible' });
      await cleared();
      await tracking(id, false);
      // The refused handshake is this scenario's own input: exactly one report.
      await waitUntil('refusal reported', () => errors.length > 0);
      assert.equal(errors.length, 1, JSON.stringify(errors));
      assert.match(errors[0], /\/fs\/watch\?.*\b429\b/, 'the daemon refused the watch with 429');
      errors.length = 0;
      await reload();
      await idle(id, n + 1);
      assert.equal(await stored(), null, 'a failed watch is not remembered');
      console.log('watch cap filled by ' + held.length + ' real streams; attempts=' + (watches.length - n));
    } finally {
      held.forEach(res => res.destroy());
    }
  },
  async dirty_skips() {
    const id = await open();
    await arm(id);
    const saved = await stored();
    await dirty(id);
    // Entering edit ended the entry, so put it back as another frame of the
    // tab would, then close a page-exit window: that runs re-arm right now.
    await remember(saved);
    const n = watches.length;
    await exitPage();
    await page.evaluate(() => { window.__ended = 0; window.addEventListener('keyup', () => { window.__ended++; }); });
    await tab.keyboard.press('Shift');
    await page.waitForFunction(() => window.__ended === 1);
    await idle(id, n);
    assert.equal(await cardEl(id).locator('[data-pv-banner="guard"]').count(), 0, 'no discard prompt');
    assert.equal(await editor(id).inputValue(), 'unsaved draft\n', 'the draft is untouched');
    await kept(id);
  },
  async second_tab() {
    const id = await open();
    await arm(id);
    const n = watches.length, first = { tab, page };
    tab = await ctx.newPage();
    page = null;
    attach(tab);
    await visit(HOME);
    assert.equal(await stored(), null, 'a fresh tab starts with an empty sessionStorage');
    await idle(id, n);
    ({ tab, page } = first);
    await tab.bringToFront();
    assert.equal(await attr(id, 'data-tracking'), 'true', 'the first tab keeps watching');
    await kept(id);
  },
  async deferred_keeps() {
    const id = await open();
    await arm(id);
    // Only a folded, docked or late card is deferred; its opener is a frame
    // callback, held here so the card is never opened.
    await page.evaluate(id => {
      WsCards.list().find(c => c.id === id).fold(true);
      const raf = window.requestAnimationFrame.bind(window);
      window.requestAnimationFrame = cb => /_deferredOpen/.test(Function.prototype.toString.call(cb)) ? (window.__heldOpeners = (window.__heldOpeners || 0) + 1, 1e9) : raf(cb);
    }, id);
    const n = watches.length;
    const waiting = async () => {
      await page.waitForFunction(() => window.__heldOpeners > 0);
      await frames();
      assert.deepEqual(await page.evaluate(id => {
        const c = WsCards.list().find(c => c.id === id);
        return [!!c._deferredOpen, !!c._pvTrack];
      }, id), [true, false], 'the card was never opened');
      assert.equal(watches.length, n);
      await kept(id);
    };
    await swap(PEER); await swap(HOME);
    await waiting();
    await page.evaluate(() => { window.__heldOpeners = 0; });
    await swap(PEER); await swap(HOME);
    await waiting();
    await page.evaluate(id => WsCards.list().find(c => c.id === id).close(), id);
    await cleared();
    assert.equal(await cardEl(id).count(), 0);
  },
  async global_card() {
    const { panel: { id } } = await api({ action: 'add', kind: 'preview', title: file, data: { root, path: file } });
    try {
      await page.locator('.gal-dot.global[data-global="' + id + '"]').waitFor({ state: 'attached' });
      await page.evaluate(id => WsCards.showGlobal(id), id);
      await trackable(id);
      await arm(id, 'global');
      let n = watches.length;
      write(file, 'global edit one\n');
      await shows(id, 'global edit one');
      await reload();
      await rearmed(id, n);
      await swap(PEER);
      write(file, 'global edit after a warm swap\n');
      await shows(id, 'global edit after a warm swap');
      assert.equal(await attr(id, 'data-tracking'), 'true');
      // The reload dropped the old document's sockets without close events, so
      // count the ones this document holds.
      await waitUntil('one watch after the swap', () => page.evaluate(() => window.__watchSockets.filter(s => s.readyState < WebSocket.CLOSING).length === 1));
      await kept(id, 'global');
      n = watches.length;
      await visit(PEER);
      await rearmed(id, n);
      await kept(id, 'global');
      write(file, 'global edit two\n');
      await shows(id, 'global edit two');
    } finally {
      await api({ action: 'remove', id });
    }
    await cleared('global');
    await waitUntil('the removed card stops watching', () => watches[watches.length - 1].closed);
  },
  async hidden_defers() {
    const id = await open();
    await arm(id);
    await shows(id, 'first text');
    // The shell keeps a hidden frame only under its diagnostic cache limit and
    // only without cards. Lifting both runs its own hide and show code.
    await tab.evaluate(() => { window.WsShell.cacheLimit = 2; });
    await page.evaluate(() => { window.wsCanCacheSession = () => true; window.__warm = true; });
    const home = page;
    await nav(PEER);
    page = await resolveFrame(tab, PEER);
    assert.notEqual(page, home, 'the peer has its own frame');
    await home.waitForFunction(() => !window.frameElement.classList.contains('on'));
    const seen = () => previews.filter(u => u.includes(encodeURIComponent(file))).length;
    const pending = id => { const c = WsCards.list().find(c => c.id === id); return !!(c._pvTrack.tracking && c._pvTrack.pending); };
    assert.equal(await home.evaluate(() => document.hidden), false, 'only the shell hides the frame');
    const n = seen();
    write(file, 'changed while hidden\n');
    await home.waitForFunction(pending, id);
    assert.equal(seen(), n, 'a hidden frame fetches nothing');
    assert.equal(await home.evaluate(id => WsCards.list().find(c => c.id === id)._pvTrack.timer, id), 0, 'a hidden frame keeps no counter timer');
    await nav(HOME);
    page = await resolveFrame(tab, HOME);
    assert.equal(page, home, 'the cached frame is shown again');
    await shows(id, 'changed while hidden');
    await frames();
    assert.equal(seen(), n + 1, 'showing the frame reloads once');
    assert.equal(await attr(id, 'data-tracking'), 'true');
  },
  async no_convo_gallery() {
    const rid = 'livetrack', id = 'cvtrack', key = STORE + rid;
    const live = fs.readFileSync(snapshotPath, 'utf8');
    const publish = raw => { fs.writeFileSync(snapshotPath + '.track', raw); fs.renameSync(snapshotPath + '.track', snapshotPath); };
    const served = async want => waitUntil('page ' + (want ? 'with' : 'without') + ' a conversation gallery', async () =>
      (await page.evaluate(async rid => (await fetch('/s/' + rid + '?frame=1', { cache: 'no-store' })).text(), rid)).includes('id="conv-gal"') === want);
    await page.evaluate(([rid, id, path]) => {
      localStorage.setItem('ws.dashboard.cards.' + rid + '.convo', JSON.stringify({
        v: 2, activeTabId: 'cv1', rev: 1, tabs: [{ id: 'main', main: true }, { id: 'cv1', root: { card: id } }],
        cards: [{ id, kind: 'preview', at: 1, data: { path } }]
      }));
    }, [rid, id, file]);
    await visit(rid);
    await page.locator('#conv-gal [data-card="' + id + '"]').waitFor({ state: 'attached' });
    await page.evaluate(() => WsCards.convo.activate('cv1'));
    await refresh(id).waitFor({ state: 'visible' });
    await trackable(id);
    await arm(id, rid);
    // An entry of no card at all shows which mounts prune.
    await page.evaluate(k => { const m = JSON.parse(sessionStorage.getItem(k)); m.ghost = { path: 'ghost.txt', root: '' }; sessionStorage.setItem(k, JSON.stringify(m)); }, key);
    const n = watches.length;
    try {
      await visit(PEER);
      publish(JSON.stringify({ ...JSON.parse(live), adapter: '' }));
      await served(false);
      await visit(rid);
      assert.equal(await page.locator('#conv-gal').count(), 0, 'the page has no conversation gallery');
      await frames();
      await kept(id, rid);
      assert(await entry('ghost', rid), 'a page that cannot see every card prunes nothing');
      assert.equal(watches.length, n);
      await visit(PEER);
    } finally {
      publish(live);
    }
    await served(true);
    await visit(rid);
    await rearmed(id, n);
    assert.equal(await entry('ghost', rid), null, 'the full page prunes entries without a card');
    await kept(id, rid);
  },
  async exit_window() {
    const id = await open();
    await arm(id);
    const n = watches.length;
    await page.evaluate(() => {
      window.__ups = window.__repeats = 0;
      window.addEventListener('keyup', () => { window.__ups++; });
      window.addEventListener('keydown', e => { if (e.repeat) window.__repeats++; });
    });
    // The reload shortcut's key goes down before the page starts to leave.
    await refresh(id).focus();
    await tab.keyboard.down('Shift');
    await exitPage();
    // The key is still held, so it repeats inside the window.
    await tab.keyboard.down('Shift');
    await page.waitForFunction(() => window.__repeats === 1);
    await drop();
    await tracking(id, false);
    await kept(id);
    assert.equal(await notice(id).count(), 0, 'a page exit is not a failure');
    await tab.keyboard.up('Shift');
    await page.waitForFunction(() => window.__ups === 1);
    await idle(id, n);
    await kept(id);
    // A whole gesture inside the window means the page stayed.
    await tab.keyboard.press('Shift');
    await page.waitForFunction(() => window.__ups === 2);
    await rearmed(id, n);
    await kept(id);
    write(file, 'edited after a cancelled exit\n');
    await shows(id, 'edited after a cancelled exit');
    // A page kept for back/forward restore: pagehide, then pageshow.
    const m = watches.length;
    const transition = type => page.evaluate(type => { window.dispatchEvent(new PageTransitionEvent(type, { persisted: true })); }, type);
    await transition('pagehide');
    await drop();
    await tracking(id, false);
    await kept(id);
    assert.equal(await notice(id).count(), 0, 'a hidden page is not a failure');
    await transition('pageshow');
    await rearmed(id, m);
    await kept(id);
  },
  async exit_outside() {
    const id = await open();
    await arm(id);
    await kept(id);
    await drop();
    await notice(id).waitFor({ state: 'visible' });
    assert.equal(await notice(id).locator('.pv-banner-meta').textContent(), await page.evaluate(() => wsT('js.preview.track.error.failed')));
    await cleared();
    await staysIdle(id);
  },
  async exit_hold_refresh() {
    const id = await open();
    await arm(id);
    const n = watches.length;
    await exitPage();
    await drop();
    await tracking(id, false);
    await kept(id);
    assert.equal(await notice(id).count(), 0, 'a page exit is not a failure');
    const sockets = await page.evaluate(() => window.__watchSockets.length);
    await press(id, () => watchHold(id));
    await holdEnded();
    // Closing the window as the gesture starts would have resumed the watch
    // before the hold began.
    assert.deepEqual(await page.evaluate(() => window.__hold.began), { tracking: 'false', sockets }, 'the window stays open while the button is down');
    await rearmed(id, n);
    await tab.mouse.up();
    await frames();
    assert.equal(await attr(id, 'data-tracking'), 'true', 'releasing the hold keeps the new watch');
    assert.equal(watches.length, n + 1, 'the hold and the window close start one watch');
    await kept(id);
  },
  async hold_resume_race() {
    const id = await open();
    await arm(id);
    const saved = await stored();
    await hold(id, false);
    await cleared();
    // A plain reload whose answer is held: the card stays answered and idle,
    // with the intent back as another frame of the tab would put it.
    const answer = await holdPreview(file);
    await refresh(id).click();
    await answer.asked();
    await remember(saved);
    const n = watches.length;
    assert.equal(await attr(id, 'data-tracking'), 'false');
    // Frame callbacks wait while paused, so the hold cannot finish before the
    // answer has resumed the watch.
    await page.evaluate(() => {
      const raf = window.requestAnimationFrame.bind(window);
      window.__held = [];
      window.requestAnimationFrame = cb => window.__pause ? (window.__held.push(cb), 0) : raf(cb);
    });
    await press(id, async () => {
      await watchHold(id);
      await page.evaluate(() => { window.__pause = true; });
    });
    answer.release();
    await rearmed(id, n);
    assert.deepEqual(await page.evaluate(() => [window.__hold.began.tracking, window.__hold.ended]), ['false', false], 'the watch resumed under the hold');
    await page.evaluate(() => { window.__pause = false; window.__held.splice(0).forEach(cb => requestAnimationFrame(cb)); });
    await holdEnded();
    await tab.mouse.up();
    await frames();
    assert.equal(await attr(id, 'data-tracking'), 'true', 'a hold that began as a start does not stop');
    assert.equal(watches.length, n + 1);
    assert.equal(openSockets().length, 1);
    await kept(id);
    write(file, 'edited after the hold\n');
    await shows(id, 'edited after the hold');
  },
  async malformed_store() {
    const id = await open();
    for (const raw of ['{', '[1,2]', '"text"', 'null', JSON.stringify({ [id]: 5 }), JSON.stringify({ [id]: { path: 7, root: '' } })]) {
      await page.evaluate(([k, v]) => sessionStorage.setItem(k, v), [STORE + HOME, raw]);
      await reload();
      await shows(id, 'first text');
      await idle(id, watches.length);
      await page.evaluate(([k, v]) => sessionStorage.setItem(k, v), [STORE + HOME, raw]);
      await arm(id);
      await kept(id);
      await hold(id, false);
      await cleared();
    }
  },
  async throwing_store() {
    // Blocked storage throws on the property itself; a full or broken one on
    // its methods. Only the session frame's preview code is under test.
    for (const mode of ['methods', 'property']) {
      await ctx.close();
      await start(async c => c.addInitScript(mode => {
        const refuse = () => { throw new DOMException('denied', 'SecurityError'); };
        if (mode === 'property') {
          Object.defineProperty(window, 'sessionStorage', { configurable: true, get: refuse });
          return;
        }
        for (const name of ['getItem', 'setItem', 'removeItem']) {
          const real = Storage.prototype[name];
          Storage.prototype[name] = function (k, ...rest) { return String(k).startsWith('ws.dashboard.preview-track.') ? refuse() : real.call(this, k, ...rest); };
        }
      }, mode));
      assert.equal(await page.evaluate(k => { try { sessionStorage.getItem(k); return 'readable'; } catch { return 'throws'; } }, STORE + HOME), 'throws');
      write(file, 'first text\n');
      const id = await open(), n = watches.length;
      await shows(id, 'first text');
      await hold(id, true);
      await rearmed(id, n);
      write(file, 'edited without storage\n');
      await shows(id, 'edited without storage');
      await hold(id, false);
      await waitUntil('watch sockets closed', () => openSockets().length === 0);
      await reload();
      await idle(id, n + 1);
      console.log('storage throws on its ' + mode);
    }
  },
};

let browser;
async function start(prepare) {
  ctx = await browser.newContext({ viewport: { width: 1920, height: 1100 }, locale: 'ko-KR', colorScheme: 'dark', deviceScaleFactor: 1 });
  applyDefaultTimeouts(ctx);
  await ctx.addCookies([
    { name: 'ws_dashboard_lang', value: 'ko', url: base },
    { name: 'ws_dashboard_theme', value: 'dark', url: base },
  ]);
  await ctx.addInitScript(() => {
    const Native = window.WebSocket;
    window.__watchSockets = [];
    window.WebSocket = class extends Native {
      constructor(...args) { super(...args); if (/\/fs\/watch\?/.test(String(args[0]))) window.__watchSockets.push(this); }
    };
  });
  if (prepare) await prepare(ctx);
  page = null;
  tab = await ctx.newPage();
  attach(tab);
  await visit(HOME);
}
(async () => {
  assert(tests[scenario], 'unknown scenario ' + scenario);
  write(file, 'first text\n');
  browser = await chromium.launch({ headless: true });
  try {
    await start();
    try { await tests[scenario](); } catch (e) {
      const shots = process.env.WS_PREVIEW_TRACK_SHOT_DIR;
      if (shots) await tab.screenshot({ path: path.join(shots, 'persist-' + scenario + '-failed.png') }).catch(() => {});
      throw e;
    }
    assert.deepEqual(dialogs, [], 'no native dialogs');
    assert.deepEqual(errors, [], 'no pageerror or unexpected console.error');
    console.log('PASS ' + scenario + '; preview fetches=' + previews.length + '; watch sockets=' + watches.length);
  } finally {
    if (errors.length) console.log('Observed JS errors: ' + JSON.stringify(errors));
    if (dialogs.length) console.log('Observed dialogs: ' + JSON.stringify(dialogs));
    if (page && !page.isDetached()) await page.evaluate(() => WsPreview.allowUnload(true)).catch(() => {});
    await browser.close();
  }
})().catch(e => { console.error(e.stack || e); process.exitCode = 1; });
