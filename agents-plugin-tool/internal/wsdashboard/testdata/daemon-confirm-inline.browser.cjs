// Run by TestDaemonConfirmInlineBrowser. argv: <daemonBase> <ctrlBase> [shotsDir]
// Covers inline docking of the daemon confirmation card: open Companion
// Messenger (inline, inside its rect, clear of the header), live handoff on
// close/reopen (conversation pane <-> messenger, Brain iframe untouched, the
// countdown keeps running), the top-level shell fallback, narrow widths, the
// trusted-click + bridge-reply contract and the clean teardown.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, ctrl, shots] = process.argv.slice(2);

async function ctrlJSON(p, body) {
  const res = await fetch(ctrl + p, body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : undefined);
  assert.equal(res.status, 200, `${p} returned ${res.status}`);
  return res.json();
}
async function waitFor(label, fn, timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < deadline) {
    try { const v = await fn(); if (v) return v; } catch (e) { last = e; }
    await new Promise(r => setTimeout(r, 60));
  }
  throw new Error(`timed out waiting for ${label}` + (last ? `: ${last.message}` : ''));
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, locale: 'en-US', serviceWorkers: 'block' });
    const page = await context.newPage();
    const theme = v => page.locator(`#gmenu [data-theme-set="${v}"]`).dispatchEvent('click');
    const errors = [], posts = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
    page.on('request', r => { if (r.url().endsWith('/api/daemon/bridge-reply')) posts.push(r.postDataJSON()); });
    const shot = async name => { await page.mouse.move(2, 2); await page.waitForTimeout(450); if (shots) { fs.mkdirSync(shots, { recursive: true }); await page.screenshot({ path: path.join(shots, name + '.png') }); } };

    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#convo').waitFor({ state: 'attached' });
    await page.locator('#companion-narrow-entry').waitFor({ state: 'attached' });
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    const tab = await page.evaluate(() => window.wsDaemonTabId);
    await waitFor('tab registered', async () => (await ctrlJSON('/ctrl/tabs')).tabs.length > 0);

    const card = page.locator('section[data-daemon-confirm]');
    const request = (summary, extra) => ctrlJSON('/ctrl/confirm', { tab_id: tab, tool: 'daemon.ui', summary, ...extra });
    const probe = () => page.evaluate(() => {
      const rect = el => { if (!el) return null; const b = el.getBoundingClientRect(); return { left: b.left, top: b.top, right: b.right, bottom: b.bottom, width: b.width, height: b.height }; };
      const c = document.querySelector('section[data-daemon-confirm]');
      const pop = document.querySelector('#companion-messenger');
      const frame = document.querySelector('.sframe.on');
      const iframe = pop && pop.querySelector('iframe.ws-cm-frame');
      const timer = c && c.querySelector('.daemon-confirm-timer');
      const hd = pop && pop.querySelector('.ws-cm-header');
      return {
        cards: document.querySelectorAll('section[data-daemon-confirm]').length,
        parent: c && c.parentElement ? (c.parentElement.id || c.parentElement.className) : null,
        dock: c && c.getAttribute('data-dc-dock'),
        hidden: c ? c.hidden : null,
        rootAttr: document.documentElement.hasAttribute('data-daemon-confirm'),
        outerBanners: document.querySelectorAll('.dwrap > section[data-daemon-confirm]').length,
        paneHosts: document.querySelectorAll('.dc-pane-host').length,
        left: timer ? Number((timer.textContent.match(/\d+/) || [0])[0]) : null,
        card: rect(c), pop: rect(pop), header: rect(hd), frame: rect(frame),
        close: rect(pop && pop.querySelector('[data-action="close-messenger"]')),
        comp: rect(pop && pop.querySelector('.ws-cm-composer')),
        copyOverflow: c && c.querySelector('.daemon-confirm-copy') ? c.querySelector('.daemon-confirm-copy').scrollHeight > c.querySelector('.daemon-confirm-copy').clientHeight + 1 : false,
        scrollW: c ? c.scrollWidth : 0, clientW: c ? c.clientWidth : 0,
        buttons: c ? [...c.querySelectorAll('button')].map(b => rect(b)) : [],
        popOpen: !!pop && !pop.classList.contains('is-closed'),
        brain: iframe ? { same: iframe === window.__dcIframe, mark: !!(iframe.contentWindow && iframe.contentWindow.__dcMark) } : null,
        requestId: c && c.getAttribute('data-request-id')
      };
    });
    const inside = (a, b, label) => {
      assert.ok(a.left >= b.left - 0.5 && a.right <= b.right + 0.5 && a.top >= b.top - 0.5 && a.bottom <= b.bottom + 0.5, `${label}: ${JSON.stringify(a)} not inside ${JSON.stringify(b)}`);
    };
    const toggleMessenger = async open => {
      if (open) await page.locator('#companion-narrow-entry').click();
      else await page.locator('#companion-messenger [data-action="close-messenger"]').click();
      await page.waitForFunction(o => !document.querySelector('#companion-messenger').classList.contains('is-closed') === o, open);
    };
    const markBrain = async () => {
      await page.waitForSelector('#companion-messenger iframe.ws-cm-frame', { state: 'attached' });
      await page.evaluate(() => { const i = document.querySelector('#companion-messenger iframe.ws-cm-frame'); window.__dcIframe = i; i.contentWindow.__dcMark = 1; });
    };

    // A: messenger closed, a visible conversation pane -> docks over the pane.
    const callA = request('POST /rail/memos A');
    await card.waitFor({ state: 'visible' });
    let p = await probe();
    assert.equal(p.dock, 'pane', 'closed messenger + visible #convo docks in the conversation pane: ' + JSON.stringify(p));
    assert.equal(p.cards, 1); assert.equal(p.rootAttr, false, 'pane dock does not reserve the shell slot');
    assert.equal(p.outerBanners, 0, 'no outer shell banner while docked in the pane');
    inside(p.card, p.frame, 'pane card inside the session frame');
    await shot('confirm-in-conv-pane-dark');

    // Opening the messenger mid-confirmation moves the same live card inline.
    const leftBefore = p.left, requestIdBefore = p.requestId;
    await toggleMessenger(true);
    await markBrain();
    p = await waitFor('card inline in the open messenger', async () => { const q = await probe(); return q.dock === 'messenger' && q; });
    assert.equal(p.requestId, requestIdBefore, 'same live request survives the handoff');
    assert.equal(p.cards, 1); assert.equal(p.paneHosts, 0, 'pane host torn down'); assert.equal(p.outerBanners, 0);
    assert.equal(p.parent, 'companion-messenger'); assert.equal(p.rootAttr, false);
    inside(p.card, p.pop, 'messenger card');
    assert.ok(p.card.top >= p.header.bottom - 0.5, 'card clear of .ws-cm-header');
    assert.ok(p.left <= leftBefore, 'countdown preserved across the handoff');
    await page.waitForTimeout(1200);
    assert.ok((await probe()).left < p.left, 'countdown keeps ticking inline');

    // Closing mid-confirmation hands the card back to the pane; reopening
    // returns it inline; the Brain iframe is never reloaded or replaced.
    await toggleMessenger(false);
    p = await waitFor('card back in the pane', async () => { const q = await probe(); return q.dock === 'pane' && q; });
    assert.equal(p.cards, 1); assert.equal((await page.locator('#companion-messenger section[data-daemon-confirm]').count()), 0);
    await toggleMessenger(true);
    p = await waitFor('card inline again', async () => { const q = await probe(); return q.dock === 'messenger' && q; });
    assert.deepEqual(p.brain, { same: true, mark: true }, 'Brain iframe element and document survive the handoffs');
    assert.equal(p.paneHosts, 0);

    // Anti-self-approval + trusted Approve POSTs the exact reply and clears.
    await page.evaluate(() => { const b = document.querySelector('section[data-daemon-confirm] [data-daemon-confirm-action="approve"]'); b.click(); b.dispatchEvent(new MouseEvent('click', { bubbles: true })); });
    await page.waitForTimeout(200);
    assert.equal(posts.length, 0, 'untrusted clicks never POST');
    await card.locator('[data-daemon-confirm-action="approve"]').click();
    const resA = await callA;
    assert.equal(resA.approved, true);
    assert.equal(posts.length, 1);
    assert.equal(posts[0].request_id, p.requestId); assert.equal(posts[0].tab_id, tab);
    assert.equal(posts[0].decision, 'approve'); assert.ok(typeof posts[0].nonce === 'string' && posts[0].nonce.length > 8);
    await waitFor('card cleared', async () => (await probe()).hidden === true);
    p = await probe();
    assert.equal(p.parent, 'dwrap', 'cleared card returns to its shell slot'); assert.equal(p.dock, null); assert.equal(p.rootAttr, false);
    assert.equal((await probe()).brain.same, true);

    // B: a request arriving while the messenger is open docks inline at once.
    const callB = request('PUT /agents/livesession/settings https://example.com/' + 'very-long-segment-'.repeat(12), { method: 'PUT', path: '/agents/livesession/settings' });
    await card.waitFor({ state: 'visible' });
    p = await waitFor('inline on arrival', async () => { const q = await probe(); return q.dock === 'messenger' && q; });
    inside(p.card, p.pop, 'arrival card'); assert.ok(p.card.top >= p.header.bottom - 0.5);
    assert.ok(p.close && p.card.top >= p.close.bottom - 0.5, 'card never covers the close button');
    assert.ok(!p.comp || p.comp.width === 0 || p.card.bottom <= p.comp.top + 0.5, 'card docks above the composer when shown');
    // Legacy messenger mode shows .ws-cm-composer: the card must stay above it.
    await page.evaluate(() => { const m = document.querySelector('#companion-messenger'); m.dataset.mode = 'legacy'; m.querySelector('.ws-cm-composer').hidden = false; });
    p = await waitFor('legacy composer visible', async () => { const q = await probe(); return q.comp && q.comp.width > 0 && q; });
    assert.ok(p.card.bottom <= p.comp.top + 0.5, 'legacy: card above the visible .ws-cm-composer');
    inside(p.card, p.pop, 'legacy card inside the messenger');
    await page.evaluate(() => { const m = document.querySelector('#companion-messenger'); m.dataset.mode = 'brain'; m.querySelector('.ws-cm-composer').hidden = true; });
    assert.ok(p.scrollW <= p.clientW + 1, 'long summary wraps without horizontal overflow');
    p.buttons.forEach(b => inside(b, p.card, 'button inside the card'));
    assert.ok(p.buttons.every(b => b.width >= 32 && b.height >= 32), 'tappable buttons');
    await shot('confirm-in-messenger-dark');
    await theme('light');
    await page.waitForTimeout(250);
    await shot('confirm-in-messenger-light');
    await theme('dark');
    await card.locator('[data-daemon-confirm-action="deny"]').click();
    assert.equal((await callB).approved, false);
    await waitFor('card cleared', async () => (await probe()).hidden === true);

    // C: narrow 320px viewport, messenger open: nothing clipped.
    await page.setViewportSize({ width: 320, height: 640 });
    await page.waitForTimeout(300);
    const callC = request('DELETE /rail/memos/narrow ' + 'very long summary text '.repeat(60));
    await card.waitFor({ state: 'visible' });
    p = await waitFor('inline at 320px', async () => { const q = await probe(); return q.dock === 'messenger' && q; });
    inside(p.card, p.pop, '320px card'); inside(p.pop, { left: 0, top: 0, right: 320, bottom: 640 }, '320px messenger');
    assert.ok(p.scrollW <= p.clientW + 1, '320px: no horizontal overflow');
    assert.ok(p.copyOverflow, 'long summary scrolls inside the copy area');
    assert.ok(!p.comp || p.comp.width === 0 || p.card.bottom <= p.comp.top + 0.5, '320px: card above the composer');
    p.buttons.forEach(b => { inside(b, p.card, '320px button'); assert.ok(b.width >= 32 && b.height >= 32); });
    await shot('confirm-in-messenger-320');
    await card.locator('[data-daemon-confirm-action="dismiss"]').click();
    assert.equal((await callC).approved, false);
    await page.setViewportSize({ width: 1280, height: 800 });

    // E: messenger closed. Pane dock follows a framed popover/modal lift (falls
    // back to the shell strip above .frames), in-frame tab switches and the
    // viewport size, and always ends back in the pane.
    await toggleMessenger(false);
    const callE = request('POST /rail/memos E');
    await card.waitFor({ state: 'visible' });
    await waitFor('pane dock', async () => (await probe()).dock === 'pane');
    for (const flag of ['data-fpopover', 'data-fdim']) {
      await page.evaluate(f => document.documentElement.setAttribute(f, ''), flag);
      p = await waitFor(flag + ' falls back to the shell slot', async () => { const q = await probe(); return q.dock === null && q.parent === 'dwrap' && q; });
      assert.equal(p.rootAttr, true); assert.equal(p.paneHosts, 0);
      await page.evaluate(f => document.documentElement.removeAttribute(f), flag);
      await waitFor(flag + ' cleared: back in the pane', async () => (await probe()).dock === 'pane');
    }
    const setCtab = v => page.evaluate(x => document.querySelector('.sframe.on').contentDocument.getElementById('grid').setAttribute('data-ctab', x), v);
    await setCtab('files');
    p = await waitFor('files tab hides #convo: shell slot', async () => { const q = await probe(); return q.dock === null && q.parent === 'dwrap' && q; });
    assert.equal(p.rootAttr, true);
    await setCtab('convo');
    await waitFor('convo tab: pane again', async () => (await probe()).dock === 'pane');
    await page.setViewportSize({ width: 900, height: 700 });
    p = await waitFor('resized pane dock stays inside the frame', async () => { const q = await probe(); return q.dock === 'pane' && q.frame && q.card.bottom <= 700 && q; });
    inside(p.card, p.frame, 'resized pane card');
    await page.setViewportSize({ width: 1280, height: 800 });
    await card.locator('[data-daemon-confirm-action="deny"]').click();
    assert.equal((await callE).approved, false);
    await waitFor('E cleared', async () => (await probe()).hidden === true);

    // D: no messenger and no conversation pane (Home) -> the top-level slot.
    await page.goto(base + '/');
    await page.locator('.dwrap').waitFor();
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    const tabHome = await page.evaluate(() => window.wsDaemonTabId);
    await waitFor('home tab registered', async () => (await ctrlJSON('/ctrl/tabs')).tabs.some(t => t.tab_id === tabHome));
    const callD = ctrlJSON('/ctrl/confirm', { tab_id: tabHome, tool: 'daemon.ui', summary: 'home fallback' });
    await card.waitFor({ state: 'visible' });
    p = await probe();
    assert.equal(p.dock, null, 'no inline dock on Home'); assert.equal(p.parent, 'dwrap'); assert.equal(p.rootAttr, true);
    assert.equal(p.paneHosts, 0);
    await card.locator('[data-daemon-confirm-action="deny"]').click();
    assert.equal((await callD).approved, false);
    await waitFor('home card cleared', async () => (await probe()).hidden === true);
    assert.equal((await probe()).rootAttr, false);
    // F: the messenger disposed mid-confirmation (element removed) re-hosts the
    // card instead of leaving it detached from the document.
    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#convo').waitFor({ state: 'attached' });
    await page.locator('#companion-narrow-entry').waitFor({ state: 'attached' });
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    const tabF = await page.evaluate(() => window.wsDaemonTabId);
    await waitFor('session tab registered', async () => (await ctrlJSON('/ctrl/tabs')).tabs.some(t => t.tab_id === tabF));
    await toggleMessenger(true);
    const callF = ctrlJSON('/ctrl/confirm', { tab_id: tabF, tool: 'daemon.ui', summary: 'disposed messenger' });
    await card.waitFor({ state: 'visible' });
    await waitFor('inline before dispose', async () => (await probe()).dock === 'messenger');
    await page.evaluate(() => document.querySelector('#companion-messenger').remove());
    p = await waitFor('card re-hosted after dispose', async () => { const q = await probe(); return q.dock === 'pane' && q.card && q.card.width > 0 && q; });
    assert.equal(p.cards, 1); inside(p.card, p.frame, 'recovered card');
    await card.locator('[data-daemon-confirm-action="deny"]').click();
    assert.equal((await callF).approved, false);
    assert.deepEqual(errors, [], 'zero page errors');
    console.log('daemon confirm inline browser: ok');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
