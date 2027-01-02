'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, away, scenario] = process.argv.slice(2);

async function session(page) {
  await page.waitForFunction(() =>
    document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement.dataset.rid === 'livesession');
  const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
  await frame.waitForFunction(() => window.WsCards?.bound() && window.WsPreview && window.WsCardOpen);
  return frame;
}

// Observe the production event stream without replacing its WebSocket or handlers.
async function dashboard(browser, options = {}, sharedContext) {
  const context = sharedContext || await browser.newContext({
    viewport: { width: 2400, height: 1000 }, locale: 'en-US', reducedMotion: 'reduce', ...options,
  });
  applyDefaultTimeouts(context);
  const page = await context.newPage(), errors = [], events = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('websocket', ws => {
    if (!ws.url().includes('/events')) return;
    ws.on('framereceived', ({ payload }) => {
      const { event, data } = JSON.parse(payload);
      if (event === 'global-panels' || event === 'card-open') events.push({ event, data });
    });
  });
  await page.goto(base + '/s/livesession');
  return { page, frame: await session(page), errors, events };
}

async function open(frame, name, pin = false) {
  const accepted = await frame.evaluate(({ file, pin }) => {
    if (!window.WsPreview.takes(file)) return false;
    const card = window.WsPreview.open(file, { out: true, keep: true, line: pin ? 2 : undefined });
    if (pin) { card.pin(true); card.show(); }
    return !!card;
  }, { file: path.join(away, name), pin });
  assert.ok(accepted, name);
  return frame.locator('.bcard[data-kind="preview"]').filter({ has: frame.locator('.bc-hd', { hasText: name }) });
}

async function markdown(scope, tab) {
  const img = scope.locator('img[src*="/fs/ofile/"]');
  await img.waitFor();
  assert.deepEqual(await img.evaluate(async el => {
    await el.decode();
    return [el.naturalWidth, el.naturalHeight];
  }), [13, 7]);
  const link = scope.locator('a[href*="/fs/ofile/"]', { hasText: 'Details' });
  const href = await link.evaluate(el => el.href);
  assert.match(new URL(href).pathname, /^\/s\/livesession\/fs\/ofile\/[^/]+\/details\.txt$/);
  assert.equal((await tab.goto(href)).status(), 200);
  assert.equal(await tab.locator('body').innerText(), 'outside relative destination');
}

async function formats(browser) {
  // Same single black VP8 frame as fullscreen-width.browser.cjs.
  fs.writeFileSync(path.join(away, 'clip.webm'), Buffer.from('GkXfo59ChoEBQveBAULygQRC84EIQoKEd2VibUKHgQJChYECGFOAZwEAAAAAAAHmEU2bdLpNu4tTq4QVSalmU6yBoU27i1OrhBZUrmtTrIHWTbuMU6uEElTDZ1OsggEjTbuMU6uEHFO7a1OsggHQ7AEAAAAAAABZAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAVSalmsCrXsYMPQkBNgIxMYXZmNjEuNy4xMDBXQYxMYXZmNjEuNy4xMDBEiYhAWQAAAAAAABZUrmvIrgEAAAAAAAA/14EBc8WIgVIPrr26QeCcgQAitZyDdW5kiIEAhoVWX1ZQOIOBASPjg4QF9eEA4JCwgRC6gRCagQJVsIRVuYEBElTDZ/tzc59jwIBnyJlFo4dFTkNPREVSRIeMTGF2ZjYxLjcuMTAwc3PWY8CLY8WIgVIPrr26QeBnyKFFo4dFTkNPREVSRIeUTGF2YzYxLjE5LjEwMSBsaWJ2cHhnyKFFo4hEVVJBVElPTkSHkzAwOjAwOjAwLjEwMDAwMDAwMAAfQ7Z1qOeBAKOjgQAAgBACAJ0BKhAAEAAARwiFhYiFhIgCAgAMDWAA/v+rUIAcU7trkbuPs4EAt4r3gQHxggGj8IED', 'base64'));
  const { page, frame, errors } = await dashboard(browser);
  const tab = await page.context().newPage();
  const fileURL = name => base + '/s/livesession/file?' + new URLSearchParams({ path: path.join(away, name) });
  const html = await tab.goto(fileURL('index.htm'));
  assert.match(new URL(html.url()).pathname, /^\/s\/livesession\/fs\/oview\//);
  assert.match(html.headers()['content-security-policy'], /sandbox/);
  assert.equal(await tab.locator('h1').innerText(), 'Outside site');
  assert.equal(await tab.locator('img').evaluate(el => el.naturalWidth), 13);
  assert.equal((await tab.goto(fileURL('readme.md'))).status(), 200);
  await markdown(tab, tab);
  const doc = await open(frame, 'readme.md');
  await markdown(doc.locator('.pv-md'), tab);
  await tab.close();

  const site = await open(frame, 'index.htm');
  const rendered = site.frameLocator('.pv-sand iframe');
  assert.equal(await rendered.locator('h1').innerText(), 'Outside site');
  assert.equal(await rendered.locator('img').evaluate(async el => { await el.decode(); return el.naturalWidth; }), 13);

  const pdf = await open(frame, 'sheet.pdf');
  const link = pdf.locator('.pv-pdf-open');
  await link.waitFor();
  assert.equal(await link.getAttribute('target'), '_blank');
  const src = await link.evaluate(el => el.href);
  assert.match(new URL(src).pathname, /\/fs\/ocap\//);
  const response = await page.context().request.get(src);
  assert.equal(response.status(), 200);
  assert.equal(response.headers()['content-type'], 'application/pdf');
  assert.equal((await response.body()).subarray(0, 5).toString(), '%PDF-');
  const viewer = await frame.evaluate(() => navigator.pdfViewerEnabled === true);
  const iframe = pdf.locator('.pv-pdf iframe');
  if (viewer) {
    assert.equal(await iframe.evaluate(el => el.src), src);
  } else {
    assert.equal(await iframe.count(), 0);
    // Headless shell lacks a native viewer. Exercise selection only, without
    // claiming the extension rendered a PDF or navigating a real desktop.
    await frame.evaluate(() => Object.defineProperty(navigator, 'pdfViewerEnabled', { configurable: true, value: true }));
    await open(frame, 'sheet.pdf');
    assert.equal(await iframe.evaluate(el => el.src), await link.evaluate(el => el.href));
    await frame.evaluate(() => { delete navigator.pdfViewerEnabled; });
  }

  for (const [name, tag] of [['silent.wav', 'audio'], ['clip.webm', 'video']]) {
    const media = (await open(frame, name)).locator(tag);
    await media.waitFor();
    await waitUntil(name + ' metadata', () => media.evaluate(el => el.readyState >= el.HAVE_METADATA));
    const state = await media.evaluate(el => ({
      controls: el.controls, src: new URL(el.currentSrc).pathname, duration: el.duration, width: el.videoWidth,
    }));
    assert.ok(state.controls && state.duration > 0);
    assert.match(state.src, /\/fs\/ocap\//);
    if (tag === 'video') assert.equal(state.width, 16);
  }
  assert.equal(await frame.evaluate(() => window.WsPreview.takes('archive.zip')), false);
  const gone = await frame.evaluate(() => window.wsT('js.preview.gone'));
  assert.ok(gone && gone !== 'js.preview.gone');
  const missing = await open(frame, 'absent.txt');
  const missingText = missing.locator('.pv-none p');
  await missingText.waitFor({ state: 'attached' });
  await missingText.scrollIntoViewIfNeeded();
  await waitUntil('missing file preview text', async () => {
    const state = await missingText.evaluate(el => {
      const cardBody = el.closest('.bc-body');
      return {
        innerText: el.innerText,
        textContent: el.textContent,
        contentVisibility: cardBody ? getComputedStyle(cardBody).contentVisibility : null,
      };
    });
    return {
      ok: state.innerText === gone,
      detail: `innerText=${JSON.stringify(state.innerText)} textContent=${JSON.stringify(state.textContent)} contentVisibility=${JSON.stringify(state.contentVisibility)}`,
    };
  });
  assert.deepEqual(errors, []);
  console.log('HTML, Markdown, PDF MIME and viewer selection, audio, video and missing file passed. Native PDF viewer:', viewer);
}

async function gallery(browser) {
  // The product's reload shortcut is desktop-only. Use its UA gate with a
  // non-Mac platform to exercise the actual Ctrl+R listener in headless shell.
  const owner = await dashboard(browser, { userAgent: 'Mozilla/5.0 Werkschaft/1.0' });
  const peer = await dashboard(browser);
  const { page } = owner;
  let frame = owner.frame;
  const name = 'private-note.txt', file = path.join(away, name);
  const dot = f => f.locator('#bgal .gal-dot.global[data-kind="preview_outside"]');
  const body = f => f.locator('.gal-global-page[data-active] [data-kind="preview_outside"] .pv-txt');
  const mint = p => p.waitForResponse(r => r.url() === base + '/s/host0/fs/outside' &&
    r.request().method() === 'POST' && r.request().postDataJSON().path === file);
  const hydration = p => p.waitForResponse(async r => r.url() === base + '/api/gallery/global-panels' &&
    r.request().method() === 'GET' && (await r.json()).panels.some(item => item.data.path === file));
  await peer.frame.locator('#bgal .gal-group-global').waitFor({ state: 'attached' });
  const card = await open(frame, name, true);
  await card.locator('.pv-mark').waitFor({ state: 'attached' });
  await card.locator('button.bc-menu').click();
  const [pin, read, host] = await Promise.all([
    page.waitForResponse(r => r.url() === base + '/api/gallery/preview-outside'),
    hydration(peer.page), mint(page),
    frame.locator('.gal-card-menu [data-act="promote"]').click(),
  ]);
  assert.equal(pin.status(), 200);
  assert.equal(host.status(), 200);
  const [panel] = (await read.json()).panels;
  assert.equal(panel.kind, 'preview_outside');
  assert.equal(panel.data.out, true);
  assert.equal(panel.data.line, 2);
  assert.ok(panel.data.ref);
  await dot(peer.frame).waitFor();
  assert.equal(await dot(peer.frame).getAttribute('data-global'), panel.id);
  await dot(peer.frame).click();
  await body(peer.frame).filter({ hasText: 'original outside content' }).waitFor();
  await waitUntil('opaque outside panel publication', () => peer.events.some(e =>
    e.event === 'global-panels' && e.data.panels.some(p => p.id === panel.id)));
  for (const event of peer.events.filter(e => e.event === 'global-panels')) {
    assert.ok(!JSON.stringify(event).includes(name));
    for (const row of event.data.panels.filter(p => p.id === panel.id)) {
      assert.deepEqual(row.data, { ref: panel.data.ref, line: 2 });
      assert.ok(!row.source_workspace);
    }
  }
  await body(frame).filter({ hasText: 'original outside content' }).waitFor();
  assert.equal(await frame.evaluate(() => window.WsCards.list('preview').length), 0);
  const [restored, reminted] = await Promise.all([hydration(page), mint(page), page.reload()]);
  assert.equal((await restored.json()).panels[0].data.ref, panel.data.ref);
  assert.equal(reminted.status(), 200);
  frame = await session(page);
  await body(frame).filter({ hasText: 'original outside content' }).waitFor();
  await page.evaluate(() => document.querySelector('iframe.sframe.on').contentWindow.postMessage({
    wsShell: 'swap', rid: 'boardsession', path: '/s/boardsession', hash: '', anchor: '',
  }, location.origin));
  await frame.waitForFunction(() => window.WsSessionState().rid === 'boardsession' && window.WsCards.bound());
  await body(frame).filter({ hasText: 'original outside content' }).waitFor();
  await frame.evaluate(() => {
    Object.defineProperty(navigator, 'platform', { value: 'Linux' });
    Object.defineProperty(navigator, 'userAgentData', { value: undefined });
  });
  await body(frame).click();
  fs.writeFileSync(file, 'first line\nchanged on disk\n');
  const [reloaded] = await Promise.all([mint(page), page.keyboard.press('Control+r')]);
  assert.equal(reloaded.status(), 200);
  await body(frame).filter({ hasText: 'changed on disk' }).waitFor();
  await frame.locator('.gal-global-page[data-active] button.bc-menu').click();
  await frame.locator('.gal-card-menu [data-act="demote"]').click();
  const returned = frame.locator('.gal-page[data-active] .bcard[data-kind="preview"]');
  await returned.locator('.pv-txt', { hasText: 'changed on disk' }).waitFor();
  await returned.locator('.pv-mark').waitFor({ state: 'attached' });
  assert.deepEqual(await frame.evaluate(() => window.WsCards.list('preview').map(c =>
    [c.data.path, c.data.out, c.data.line])), [[file, true, 2]]);
  for (const f of [frame, peer.frame]) await dot(f).waitFor({ state: 'detached' });
  assert.deepEqual([...owner.errors, ...peer.errors], []);
  console.log('Private gallery hydration, shared updates, reload, session swap, Ctrl+R and return to session passed');
}

async function run(check) {
  const browser = await chromium.launch({ headless: true });
  try {
    await check(browser);
  } finally {
    await browser.close();
  }
}

module.exports = { dashboard, session, run };
if (require.main === module) {
  run({ formats, gallery }[scenario]).catch(e => { console.error(e); process.exitCode = 1; });
}
