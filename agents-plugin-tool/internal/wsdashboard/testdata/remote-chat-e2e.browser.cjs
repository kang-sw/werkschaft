// Real Go daemon + bridge + relay. Only the external agent/CLI and OAuth process
// are driven through the Go fixture's control seam; production requests are never intercepted.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const cfg = JSON.parse(process.argv[2]);
const visual = process.env.WS_REMOTE_VISUAL_DIR;
const row = id => `#r-rail .rs[data-rid="${id}"]`;
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
async function until(label, predicate) {
  const deadline = Date.now() + 20000;
  while (Date.now() < deadline) { const value = await predicate(); if (value) return value; await sleep(50); }
  throw new Error('Timed out: ' + label);
}
async function control(data) {
  const response = await fetch(cfg.control, { method: 'POST', body: JSON.stringify(data) });
  assert.equal(response.status, 200, await response.text());
}
async function delivery(text, session) {
  return until('plaintext in real session mailbox: ' + text, async () =>
    (await (await fetch(cfg.control)).json()).find(d => d.SessionReplyID === session && d.Envelope.content.includes(text)));
}
const allErrors = [];
function monitor(page) {
  const errors = allErrors;
  page.on('response', r => { if (r.status() >= 400) console.error('HTTP', r.status(), new URL(r.url()).pathname); });
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') { errors.push(m.text()); console.error('BROWSER:', m.text()); } });
  return errors;
}
async function shot(page, name) {
  if (!visual) return;
  fs.mkdirSync(visual, { recursive: true });
  await page.screenshot({ path: path.join(visual, name + '.png') });
}
async function healthy(page) {
  const sizes = await page.evaluate(() => [...document.querySelectorAll('.rc-root,.rc-shell,.rc-mid-col,.rc-chat-col')].filter(e => e.getClientRects().length).map(e => ({
    name: e.className, scroll: e.scrollWidth, client: e.clientWidth
  })));
  for (const size of sizes) assert.ok(size.scroll <= size.client, JSON.stringify(size));
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth));
  const text = await page.locator('.rc-root').innerText();
  for (const jargon of ['1:1', '1:N', 'Host #0', '(Hosted)', '(수동 폴링)', '원격 노출 ON']) assert.ok(!text.includes(jargon), jargon);
  assert.ok(!/(^|\s)로컬($|\s)/m.test(text));
}
async function tab(page, name) {
  if (await page.locator('#rc-drawer').count() && !await page.locator('#rc-drawer').isVisible()) await page.locator('#rc-trigger-btn').click();
  const mobile = await page.locator('.rc-root').getAttribute('data-layout') === 'mobile';
  if (mobile && await page.locator('.rc-mobile-back').isVisible()) await page.locator('.rc-mobile-back').click();
  if (mobile && ['PC 추가', '백업/가져오기'].includes(name)) {
    await page.locator('[data-rc-tab="settings"]').click();
    await page.locator('.rc-settings').getByRole('button', { name, exact: true }).click();
  } else await page.locator(mobile ? '.rc-mob-tabbar' : '.rc-icon-rail').getByRole('button', { name, exact: true }).click(); }
async function api(page, method, route, data) {
  return page.evaluate(async ({ method, route, data }) => {
    const response = await fetch('/api/remote/' + route, { method, headers: { 'Content-Type': 'application/json' }, body: data === undefined ? undefined : JSON.stringify(data) });
    if (!response.ok) throw new Error(route + ': ' + response.status);
    return response.json();
  }, { method, route, data });
}
async function address(page, name) {
  await tab(page, '주소록');
  const local = page.locator('.rc-ab-toggle').filter({ hasText: '이 PC' });
  if (await local.count() && await local.getAttribute('aria-expanded') === 'false') await local.click();
  await page.locator('.rc-ab-session-row').filter({ has: page.locator('.rc-ab-label', { hasText: name }) }).first().click();
  await page.waitForFunction(name => document.querySelector('.rc-chat-title')?.textContent === name, name);
}
async function send(page, text) {
  await page.locator('.rc-composer-input').fill(text);
  await page.locator('.rc-send-btn').click();
  await page.locator('.rc-msg-human').filter({ hasText: text }).waitFor();
}
async function issue(page) {
  await tab(page, 'Serve');
  const response = page.waitForResponse(r => r.url().endsWith('/api/remote/pair/create') && r.request().method() === 'POST');
  await page.getByRole('button', { name: 'QR 발급 / 재발급', exact: true }).click();
  const issued = await (await response).json();
  await page.waitForFunction(uri => document.querySelector('.rc-serve-uri')?.value === uri, issued.pwa_pair_url);
  await page.locator('.rc-serve-qr svg').waitFor();
  const uri = await page.locator('.rc-serve-uri').inputValue();
  assert.ok(issued.pair_uri.startsWith('ws-pair://v1'));
  assert.ok(uri.includes('#pair='));
  assert.match(await page.locator('.rc-serve-card').filter({ hasText: '1회용 기기 페어링' }).innerText(), /0[45]:[0-5][0-9]/);
  // Render the actual inline Go SVG at a decodable size, without a native QR API.
  const png = await page.locator('.rc-serve-qr svg').evaluate(async svg => {
    // A viewBox-only SVG has a default 300x150 intrinsic image box. Give the
    // rasterizer an explicit square at an integer module scale, retaining the
    // actual Go paths/colors and quiet zone without distortion or interpolation.
    const source = svg.cloneNode(true);
    const side = svg.viewBox.baseVal.width * 8;
    source.setAttribute('width', String(side)); source.setAttribute('height', String(side));
    const image = new Image();
    image.src = 'data:image/svg+xml;base64,' + btoa(new XMLSerializer().serializeToString(source));
    await image.decode();
    const canvas = document.createElement('canvas'); canvas.width = canvas.height = side;
    const context = canvas.getContext('2d'); context.imageSmoothingEnabled = false;
    context.drawImage(image, 0, 0);
    return canvas.toDataURL('image/png').split(',')[1];
  });
  return { uri, png: Buffer.from(png, 'base64') };
}
async function pair(page, pairing, label, image = false) {
  await tab(page, 'PC 추가');
  const dialog = page.locator('.rc-modal-card');
  await dialog.getByRole('textbox', { name: '기기 이름 (선택)', exact: true }).fill(label);
  if (image) {
    await dialog.getByLabel('QR 이미지 업로드', { exact: true }).setInputFiles({ name: 'pair.png', mimeType: 'image/png', buffer: pairing.png });
    await page.waitForFunction(uri => document.querySelector('.rc-modal-card textarea')?.value === uri || !!document.querySelector('.rc-modal-card .rc-modal-error')?.textContent, pairing.uri);
    assert.equal(await dialog.locator('.rc-modal-error').innerText(), '', 'Go QR upload decodes in pure JavaScript');
    assert.equal(await dialog.getByRole('textbox', { name: '페어링 링크 또는 URI', exact: true }).inputValue(), pairing.uri);
  } else await dialog.getByRole('textbox', { name: '페어링 링크 또는 URI', exact: true }).fill(pairing.uri);
  await dialog.getByRole('button', { name: '페어링 연결', exact: true }).click();
  await page.waitForFunction(() => !document.querySelector('.rc-modal-card') || !!document.querySelector('.rc-modal-card .rc-modal-error')?.textContent);
  if (await dialog.count()) throw new Error('Pairing: ' + await dialog.locator('.rc-modal-error').innerText());
  await dialog.waitFor({ state: 'detached' });
  await tab(page, '주소록');
  await page.locator('.rc-ab-session-row').filter({ hasText: '설계' }).first().waitFor();
}
async function drag(page, selector, kind, target) {
  await tab(page, '주소록');
  const data = await page.locator(selector).first().evaluate(source => {
    const dt = new DataTransfer();
    source.dispatchEvent(new DragEvent('dragstart', { bubbles: true, cancelable: true, dataTransfer: dt }));
    return dt.getData('application/x-ws-drag');
  });
  const payload = JSON.parse(data);
  assert.equal(payload.kind, kind);
  assert.ok(payload.sessionIds.length > 0);
  await page.locator('.rc-root').evaluate((root, data) => {
    const dt = new DataTransfer(); dt.setData('application/x-ws-drag', data);
    root.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer: dt }));
  }, data);
  await page.locator('.rc-new-room-dropzone').waitFor();
  assert.equal(await page.locator('.rc-mid-title').innerText(), '채팅');
  assert.equal(await page.locator('.rc-new-room-dropzone').evaluate(e => getComputedStyle(e).borderStyle), 'dashed');
  const dest = page.locator(target).first();
  await dest.evaluate((el, data) => {
    const dt = new DataTransfer(); dt.setData('application/x-ws-drag', data);
    el.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer: dt }));
  }, data);
  assert.ok(await dest.evaluate(e => e.classList.contains('rc-drop-hover')));
  if (target.includes('rc-conv-item')) await dest.locator('.rc-conv-drop-cue').waitFor();
  await dest.evaluate((el, data) => {
    const dt = new DataTransfer(); dt.setData('application/x-ws-drag', data);
    el.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: dt }));
  }, data);
  await page.locator(selector).first().dispatchEvent('dragend');
  await page.locator('.rc-new-room-dropzone').waitFor({ state: 'hidden' });
}
async function backup(page) {
  await tab(page, '주소록');
  await page.getByRole('button', { name: '백업/가져오기', exact: true }).click();
  await page.waitForFunction(() => document.querySelector('textarea[aria-label="백업 JSON"]')?.value.startsWith('{'));
  const raw = await page.getByRole('textbox', { name: '백업 JSON', exact: true }).inputValue();
  for (const forbidden of ['slotToken', 'slot_token', 'device_private_key', 'vapid_private_jwk', 'privateKey']) assert.ok(!raw.includes(forbidden), forbidden);
  const secretValues = await page.evaluate(async () => {
    const { IndexedDBStore } = await import('./app.mjs');
    const store = new IndexedDBStore();
    try {
      const hosts = await store.listHosts(), vapid = await store.getVapidKey();
      return [...hosts.flatMap(h => [h.slot_token, h.device_private_key]), vapid?.vapid_private_jwk?.d].filter(Boolean);
    } finally { store.close(); }
  });
  assert.ok(secretValues.length >= 3, 'actual slot token, X25519 and VAPID secrets exist');
  for (const secret of secretValues) assert.ok(!raw.includes(secret), 'snapshot excludes actual private material');
  await page.getByRole('dialog').getByRole('button', { name: '닫기', exact: true }).click();
  return JSON.parse(raw);
}
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const desktop = await browser.newContext({ viewport: { width: 1680, height: 900 }, locale: 'ko-KR', colorScheme: 'dark' });
    await desktop.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: cfg.base }, { name: 'ws_dashboard_theme', value: 'dark', url: cfg.base }]);
    const pc = await desktop.newPage(), desktopErrors = monitor(pc);
    const localSockets = [];
    pc.on('websocket', ws => { if (ws.url().includes('/api/remote/local/ws')) localSockets.push(ws); });
    await pc.goto(cfg.base + '/s/hosted');
    await pc.locator(row('hosted')).waitFor({ state: 'attached' });
    if (!await pc.locator(row('hosted')).isVisible()) await pc.locator('#railbtn').click();
    await pc.locator('#rc-trigger-btn').click();
    await pc.locator('.rc-root').waitFor();
    await pc.waitForFunction(() => document.querySelector('.rc-ab-toggle'));
    assert.equal(await pc.locator('.rc-shell').evaluate(e => getComputedStyle(e).gridTemplateColumns.split(' ').length), 3);
    await pc.evaluate(() => { window.acceptanceRoot = document.querySelector('.rc-root'); });
    const geometry = await pc.evaluate(() => {
      document.documentElement.dataset.desktopTitlebar = '1';
      window.dispatchEvent(new CustomEvent('ws-titlebar-change', { detail: { inset: 138 } }));
      document.querySelector('.dwrap > .top').style.setProperty('--sh-right-w', '140px');
      const slot = document.querySelector('#slot-top-right'), btn = document.querySelector('#rc-trigger-btn');
      return { frameInset: getComputedStyle(document.querySelector('.tb-frame-inset')).pointerEvents, slot: getComputedStyle(slot).pointerEvents, trigger: getComputedStyle(btn).pointerEvents,
        captionClearance: innerWidth - btn.getBoundingClientRect().right,
        drag: getComputedStyle(btn).webkitAppRegion, clearance: slot.getBoundingClientRect().right - btn.getBoundingClientRect().right };
    });
    const triggerBox = await pc.locator('#rc-trigger-btn').boundingBox();
    let handlesChecked = 0;
    for (const frame of pc.frames().filter(f => f !== pc.mainFrame())) {
      await frame.waitForFunction(() => getComputedStyle(document.documentElement).getPropertyValue('--desktop-caption-inset').trim() === '138px');
      for (const selector of ['.dr-handle', '.tk-handles']) {
        for (const handles of await frame.locator(selector).all()) {
          const box = await handles.boundingBox();
          if (!box || !box.width || !box.height) continue;
          handlesChecked++;
          assert.ok(box.x + box.width <= triggerBox.x - 6, selector + ' sits left of rightmost trigger with a gap');
          assert.equal(await handles.evaluate(el => el.contains(el.ownerDocument.elementFromPoint(el.getBoundingClientRect().x + 4, el.getBoundingClientRect().y + 4))), true, selector + ' hit testing');
        }
      }
    }
    assert.ok(handlesChecked > 0, 'real iframe tracker handles were checked');
    assert.ok(geometry.captionClearance >= 138, 'trigger clears native caption controls');
    assert.equal(geometry.frameInset, 'none'); assert.equal(geometry.slot, 'auto'); assert.equal(geometry.trigger, 'auto'); assert.equal(geometry.drag, 'no-drag'); assert.ok(Math.abs(geometry.clearance) < 1);
    await pc.locator('#rc-trigger-btn').click(); assert.equal(await pc.locator('#rc-drawer').isVisible(), false);
    await pc.locator('#rc-trigger-btn').click();
    await tab(pc, '주소록');
    assert.equal(await pc.locator('.rc-ab-toggle').first().getAttribute('aria-expanded'), 'true');

    assert.ok((await pc.locator('.rc-ab-toggle').first().innerText()).endsWith('▾'));
    await pc.waitForFunction(() => [...document.querySelectorAll('.rc-ab-line2')].some(e => e.title === 'Project · topic'));
    await address(pc, '지난 작업');
    await pc.locator('.rc-composer-input:disabled').waitFor();
    await tab(pc, '채팅');
    const archive = pc.locator('.rc-conv-item.rc-stopped').filter({ hasText: '지난 작업' });
    await archive.waitFor();
    assert.ok(Number(await archive.evaluate(e => getComputedStyle(e).opacity)) < 1);
    assert.equal(await pc.locator('.rc-conv-item').last().innerText(), await archive.innerText());
    await pc.locator('.rc-section-label').getByText('종료됨 (읽기 전용)', { exact: true }).waitFor();
    await address(pc, '설계');
    await send(pc, 'desktop hello');
    const desktopDelivery = await delivery('desktop hello', 'hosted');
    await control({ EventID: desktopDelivery.EventID, Action: 'reply', Text: '데스크톱 연결을 확인했습니다.' });
    await pc.locator('.rc-messages').getByText('데스크톱 연결을 확인했습니다.', { exact: true }).waitFor();
    await pc.locator('.rc-composer-input').fill('iframe draft');
    await pc.locator(row('manual') + ' .rl').click();
    await pc.waitForURL('**/s/manual');
    assert.equal(await pc.evaluate(() => window.acceptanceRoot === document.querySelector('.rc-root')), true);
    assert.equal(localSockets.length, 1);
    assert.equal(await pc.locator('.rc-composer-input').inputValue(), 'iframe draft');
    await pc.locator('.rc-messages').getByText('데스크톱 연결을 확인했습니다.', { exact: true }).waitFor();
    await pc.locator('.rc-composer-input').fill('');
    console.log('PASS desktop: persistent shell/root/socket/messages/draft, titlebar hit regions, three columns, explicit directory metadata');

    // All binding mutations pass through real Go APIs and their real WS deltas.
    await pc.locator(row('hosted')).click({ button: 'right' });
    const exposure = pc.getByRole('menuitemcheckbox', { name: '원격 채팅 노출 (Remote Serve)', exact: true });
    // Translated label is supplied by the production rail; fallback uses its role.
    const toggle = await exposure.count() ? exposure : pc.getByRole('menuitemcheckbox').filter({ hasText: /Remote Serve/ });
    await toggle.click();
    await pc.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="hosted"]')?.dataset.remoteBinding === 'local_only');
    await tab(pc, 'Serve');
    await pc.getByRole('switch', { name: '설계 원격 노출', exact: true }).click();
    await pc.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="hosted"]')?.dataset.remoteBinding === 'remote_bound');
    assert.equal(await pc.locator(row('hosted') + ' .hosted').count(), 0);
    assert.equal(await pc.locator(row('hosted') + ' .hiw .remote-dot').count(), 1);
    await pc.locator(row('manual')).hover();
    await pc.locator(row('manual') + ' .rc-rail-more').click(); await toggle.click();
    await pc.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="manual"]')?.dataset.remoteBinding === 'unbound');
    await pc.getByRole('switch', { name: '검토 원격 노출', exact: true }).click();
    await pc.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="manual"]')?.dataset.remoteBinding === 'remote_bound');
    for (const [theme, color] of [['dark', 'rgb(86, 211, 100)'], ['light', 'rgb(46, 160, 67)']]) {
      await pc.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
      for (const id of ['hosted', 'manual']) {
        const dot = pc.locator(row(id) + ' .hiw .remote-dot');
        assert.equal(await dot.count(), 1);
        assert.equal(await dot.getAttribute('role'), 'img');
        assert.equal(await dot.getAttribute('title'), '원격 채팅에 노출됨');
        assert.equal(await dot.getAttribute('aria-label'), '원격 채팅에 노출됨');
        assert.equal(await dot.evaluate(e => getComputedStyle(e).backgroundColor), color);
        assert.equal(await dot.evaluate(e => getComputedStyle(e).width), '7px');
        assert.equal(await dot.evaluate(e => getComputedStyle(e).height), '7px');
      }
    }
    await pc.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
    // Explicit unbind hides the existing DM immediately.
    await api(pc, 'PUT', 'sessions/hosted/binding', { binding_mode: 'unbound' });
    await tab(pc, '채팅');
    await pc.locator('.rc-conv-item').filter({ hasText: '설계' }).waitFor({ state: 'detached' });
    await api(pc, 'PUT', 'sessions/hosted/binding', { binding_mode: 'remote_bound' });
    await pc.locator('.rc-conv-item').filter({ hasText: '설계' }).waitFor();

    await drag(pc, row('free'), 'session', '.rc-conv-item');
    await pc.waitForFunction(() => document.querySelectorAll('.rc-member-pill').length >= 2);
    assert.equal((await api(pc, 'GET', 'sessions')).entries.find(e => e.session_reply_id === 'free').binding_mode, 'local_only');
    assert.equal(await pc.locator(row('free')).getAttribute('data-remote-binding'), 'local_only');
    assert.equal(await pc.locator(row('free') + ' .hiw .remote-dot').count(), 0);
    await drag(pc, '#r-rail .wthd', 'branch', '.rc-new-room-dropzone');
    await pc.waitForFunction(() => document.querySelectorAll('.rc-member-pill').length >= 3);
    await drag(pc, '#r-rail .wsbar', 'workspace', '.rc-conv-item');
    assert.equal((await api(pc, 'GET', 'sessions')).entries.find(e => e.session_reply_id === 'free').binding_mode, 'local_only');
    console.log('PASS desktop: read-only stopped archive, context/more/Serve binding synchronization, immediate unbind, three-level DnD preserves local_only');

    await tab(pc, 'Serve');
    assert.equal(await pc.locator('.rc-serve-advanced').evaluate(e => e.open), false);
    await pc.locator('.rc-serve-advanced summary').click();
    await pc.getByRole('textbox', { name: 'Worker URL', exact: true }).fill(cfg.relay);
    await pc.getByRole('textbox', { name: 'HOST_TOKEN', exact: true }).fill('acceptance-host-token');
    await pc.getByRole('textbox', { name: 'PC 이름 (선택)', exact: true }).fill('작업 PC');
    await pc.getByRole('button', { name: '연결 테스트', exact: true }).click();
    await pc.locator('.rc-serve-advanced').getByText('200 OK', { exact: true }).waitFor();
    await pc.getByRole('button', { name: '저장', exact: true }).click();
    await until('bridge connected to real relay', async () => (await api(pc, 'GET', 'serve/status')).connection_state === 'connected');
    await pc.locator('.rc-serve-advanced summary').click();
    const firstPair = await issue(pc);
    console.log('PASS Serve: real health 200, saved credentials, connected relay, Go SVG/URI/countdown');

    const mobileContext = await browser.newContext({ viewport: { width: 390, height: 844 }, locale: 'ko-KR', colorScheme: 'dark', permissions: ['notifications'] });
    let phone = await mobileContext.newPage(), mobileErrors = monitor(phone);
    // Explicitly remove native detection: uploaded Go QR must use the bundled JS decoder.
    await mobileContext.addInitScript(() => { Object.defineProperty(window, 'BarcodeDetector', { value: undefined }); });
    await phone.goto(cfg.mobile + '/');
    await phone.locator('.rc-root').waitFor();
    assert.equal(await phone.locator('link[rel="manifest"]').getAttribute('href'), './manifest.webmanifest');
    const manifest = await (await mobileContext.request.get(cfg.mobile + '/manifest.webmanifest')).json();
    assert.equal(manifest.start_url, './'); assert.equal(manifest.scope, './'); assert.equal(manifest.display, 'standalone');
    for (const icon of manifest.icons) assert.equal((await mobileContext.request.get(cfg.mobile + '/' + icon.src.replace(/^\.\//, ''))).status(), 200);
    await phone.waitForFunction(async () => {
      const reg = await navigator.serviceWorker.ready;
      return reg.scope === location.origin + '/' && (await (await caches.open('ws-remote-shell-v2')).keys()).length >= 7;
    });
    assert.equal(await phone.locator('[data-rc-tab="serve"]').count(), 0);
    await mobileContext.grantPermissions(['notifications']);
    await phone.evaluate(() => { window.notificationMessages = []; navigator.serviceWorker.addEventListener('message', e => window.notificationMessages.push(e.data)); });
    const worker = mobileContext.serviceWorkers().find(w => w.url().endsWith('/sw.js'));
    assert.ok(worker, 'real registered worker');
    await phone.bringToFront();
    const notice = await worker.evaluate(async () => {
      const original = self.registration.showNotification;
      const focus = WindowClient.prototype.focus;
      let notice;
      let focused = false;
      // Synthetic notification events have no trusted OS activation; the page is
      // already foregrounded. Keep the real WindowClient and its postMessage.
      WindowClient.prototype.focus = async function () { focused = true; return this; };
      // The OS notification API is unavailable in headless Chromium. The actual
      // worker listener still parses the real push payload and supplies all copy.
      self.registration.showNotification = async (title, options) => { notice = { title, ...options }; };
      try {
        const jobs = [];
        const event = new PushEvent('push', { data: JSON.stringify({ text: 'secret plaintext must stay private', slot_token: 'secret-slot' }) });
        Object.defineProperty(event, 'waitUntil', { value: job => jobs.push(job) });
        self.dispatchEvent(event); await Promise.all(jobs);
        const click = new Event('notificationclick');
        Object.defineProperties(click, { notification: { value: { close() {} } }, waitUntil: { value: job => jobs.push(job) } });
        self.dispatchEvent(click); await Promise.all(jobs);
        if (!focused) throw new Error('notification did not focus the live PWA client');
        return notice;
      } finally { self.registration.showNotification = original; WindowClient.prototype.focus = focus; }
    });
    assert.equal(notice.title, 'Werkschaft Remote');
    assert.equal(notice.body, 'New remote activity. Open Werkschaft to view it.');
    assert.equal(notice.data.url, './?focus=latest');
    assert.equal(notice.tag, 'ws-remote-activity');
    assert.ok(!JSON.stringify(notice).includes('secret'));
    await phone.waitForFunction(() => window.notificationMessages.some(m => m.type === 'remote_focus_latest'));
    // Exercise the no-client URL branch without opening an OS window from a
    // synthetic notification event (Chromium requires a trusted OS activation).
    const fallback = await worker.evaluate(async () => {
      const match = self.clients.matchAll, open = self.clients.openWindow;
      let url;
      self.clients.matchAll = async () => [];
      self.clients.openWindow = async target => { url = target; };
      try {
        const jobs = [];
        const notification = { close() {} };
        const event = new Event('notificationclick');
        Object.defineProperties(event, { notification: { value: notification }, waitUntil: { value: job => jobs.push(job) } });
        self.dispatchEvent(event); await Promise.all(jobs); return url;
      } finally { self.clients.matchAll = match; self.clients.openWindow = open; }
    });
    assert.equal(fallback, cfg.mobile + '/?focus=latest');
    await pair(phone, firstPair, '휴대폰 QR', true);
    assert.equal(await phone.locator('.rc-mid-col').isVisible(), true);
    assert.equal(await phone.locator('.rc-chat-col').isVisible(), false);
    assert.equal(await phone.locator('.rc-ab-toggle').first().getAttribute('aria-expanded'), 'true');
    await address(phone, '설계');
    assert.equal(await phone.locator('.rc-mid-col').isVisible(), false);
    assert.equal(await phone.locator('.rc-chat-col').isVisible(), true);
    await send(phone, 'mobile encrypted hello');
    const hello = await delivery('mobile encrypted hello', 'hosted');
    assert.equal(hello.Class, 'auto-wake');
    await control({ EventID: hello.EventID, Action: 'reply', Text: '암호화된 왕복 연결을 확인했습니다.' });
    await phone.locator('.rc-messages').getByText('암호화된 왕복 연결을 확인했습니다.', { exact: true }).waitFor();
    await send(phone, 'silent turn');
    const silent = await delivery('silent turn', 'hosted');
    await control({ EventID: silent.EventID, Action: 'end' });
    await phone.locator('.rc-msg-divider').waitFor();
    await address(phone, '검토');
    await send(phone, 'manual queued hello');
    const manual = await delivery('manual queued hello', 'manual');
    assert.equal(manual.Class, 'manual-poll');
    await phone.waitForFunction(() => [...document.querySelectorAll('.rc-msg-human')].some(e => e.dataset.receipt === '대기열 보관 · 미수신'));
    await control({ EventID: manual.EventID, Action: 'claim' });
    await phone.waitForFunction(() => [...document.querySelectorAll('.rc-msg-human')].some(e => e.dataset.receipt === 'CLI 수신 확인'));
    console.log('PASS mobile: manifest/icons, real SW shell cache, stacked navigation, JS decode of Go QR, real E2E roundtrip, CLI receipt, silent DM turn');

    // Create a group through production UI, close the client, emit a real encrypted
    // reply while disconnected, then reopen persisted state and exercise both choices.
    await tab(phone, '채팅');
    await phone.getByRole('button', { name: '+ 새 단톡방', exact: true }).click();
    await phone.getByRole('textbox', { name: '단톡방 이름', exact: true }).fill('함께 검토');
    for (const name of ['설계', '검토']) await phone.locator('.rc-modal-pick').filter({ hasText: name }).locator('input').check();
    await phone.getByRole('button', { name: '단톡방 생성', exact: true }).click();
    await send(phone, 'group roundtrip');
    const group = await delivery('group roundtrip', 'hosted');
    for (const choice of ['건너뛰기', '전달하기']) {
      await phone.close();
      const reply = '오프라인 응답 ' + choice;
      await control({ EventID: group.EventID, Action: 'reply', Text: reply });
      phone = await mobileContext.newPage(); const currentErrors = monitor(phone);
      await phone.goto(cfg.mobile + '/');
      await phone.locator('.rc-conv-item').filter({ hasText: '함께 검토' }).click();
      await phone.locator('.rc-flush-bar').waitFor();
      await phone.locator('.rc-messages').getByText(reply, { exact: true }).waitFor();
      const before = (await (await fetch(cfg.control)).json()).length;
      await phone.locator('.rc-flush-bar').getByRole('button', { name: choice, exact: true }).click();
      await phone.locator('.rc-flush-bar').waitFor({ state: 'hidden' });
      await phone.locator('.rc-messages').getByText(reply, { exact: true }).waitFor();
      if (choice === '전달하기') await delivery(reply, 'manual');
      else assert.equal((await (await fetch(cfg.control)).json()).length, before);
      assert.deepEqual(currentErrors, []);
    }
    // Seed a real device VAPID key without contacting an external browser push
    // service; the export must omit it alongside the real pairing credentials.
    await phone.evaluate(async () => {
      const { IndexedDBStore, generateVapidKeyPair } = await import('./app.mjs');
      const store = new IndexedDBStore();
      try {
        const key = await generateVapidKeyPair();
        await store.putVapidKey({ id: 'device', vapid_public_key: key.publicKey, vapid_private_jwk: key.privateKey, created_at: new Date().toISOString() });
      } finally { store.close(); }
    });
    const exported = await backup(phone);
    assert.ok(exported.messages.some(m => m.text === 'manual queued hello'));
    await address(phone, '설계'); await send(phone, 'newer local message');
    await tab(phone, '주소록'); await phone.getByRole('button', { name: '백업/가져오기', exact: true }).click();
    await phone.getByRole('textbox', { name: '가져올 JSON', exact: true }).fill(JSON.stringify(exported));
    await phone.getByRole('dialog').getByRole('button', { name: '가져오기', exact: true }).click();
    await phone.getByRole('dialog').getByRole('status').waitFor();
    await phone.getByRole('dialog').getByRole('button', { name: '닫기', exact: true }).click();
    const merged = await backup(phone);
    assert.ok(merged.messages.some(m => m.text === 'newer local message'));
    assert.equal(new Set(merged.messages.map(m => m.event_id)).size, merged.messages.length);
    await tab(phone, '주소록');
    await phone.bringToFront();
    await worker.evaluate(async () => {
      const focus = WindowClient.prototype.focus;
      WindowClient.prototype.focus = async function () { return this; };
      try {
        const jobs = [];
        const event = new Event('notificationclick');
        Object.defineProperties(event, { notification: { value: { close() {} } }, waitUntil: { value: job => jobs.push(job) } });
        self.dispatchEvent(event); await Promise.all(jobs);
      } finally { WindowClient.prototype.focus = focus; }
    });
    // The real SW postMessage reaches the new persisted PWA window and invokes
    // the production reconnect/focus handler, opening a chat from the list pane.
    await phone.locator('.rc-chat-col').waitFor();
    assert.equal(await phone.locator('.rc-mid-col').isVisible(), false);
    console.log('PASS mobile: neutral push and notificationclick routing, persisted reconnect Flush skip/forward, zero-secret export and additive import preserves newer local messages');

    // Pair a second independent browser device using URI paste, then revoke it.
    const secondPair = await issue(pc);
    const spareContext = await browser.newContext({ viewport: { width: 390, height: 844 }, locale: 'ko-KR' });
    const spare = await spareContext.newPage(); monitor(spare); await spare.goto(cfg.mobile + '/'); await spare.locator('.rc-root').waitFor();
    await pair(spare, secondPair, 'URI 기기');
    await tab(pc, '채팅'); await tab(pc, 'Serve');
    await pc.locator('.rc-serve-device').filter({ hasText: 'URI 기기' }).waitFor();
    await pc.setViewportSize({ width: 1440, height: 900 });
    await pc.locator('.rc-mid-scroll').evaluate(e => { e.scrollTop = 0; });
    await shot(pc, 'real-desktop-serve-dark');
    await pc.setViewportSize({ width: 1680, height: 900 });
    await spareContext.close();
    const revoke = pc.locator('.rc-serve-device').filter({ hasText: 'URI 기기' }).locator('.rc-hold-btn');
    await revoke.scrollIntoViewIfNeeded();
    // Pointer leave, Escape, blur and early release must cancel before confirmation.
    await revoke.dispatchEvent('pointerdown', { button: 0 }); await revoke.dispatchEvent('pointerleave');
    await revoke.focus(); await pc.keyboard.down('Space'); await pc.keyboard.press('Escape'); await pc.keyboard.up('Space');
    assert.equal(await revoke.evaluate(e => e.classList.contains('rc-holding')), false);
    await pc.bringToFront(); await tab(pc, 'Serve');
    await revoke.focus(); await pc.keyboard.down('Enter');
    assert.equal(await revoke.evaluate(e => e.classList.contains('rc-holding')), true);
    await pc.locator('.rc-serve-device').filter({ hasText: 'URI 기기' }).waitFor({ state: 'detached' });
    await pc.keyboard.up('Enter');
    const thirdPair = await issue(pc);
    const pointerContext = await browser.newContext({ viewport: { width: 390, height: 844 }, locale: 'ko-KR' });
    const pointerPhone = await pointerContext.newPage(); monitor(pointerPhone); await pointerPhone.goto(cfg.mobile + '/'); await pointerPhone.locator('.rc-root').waitFor();
    await pair(pointerPhone, thirdPair, '포인터 기기');
    await pointerContext.close();
    await pc.bringToFront();
    await tab(pc, '채팅'); await tab(pc, 'Serve');
    const pointerRevoke = pc.locator('.rc-serve-device').filter({ hasText: '포인터 기기' }).locator('.rc-hold-btn');
    await pointerRevoke.scrollIntoViewIfNeeded();
    const box = await pointerRevoke.boundingBox(); await pc.mouse.move(box.x + 10, box.y + 10); await pc.mouse.down();
    await pointerRevoke.waitFor({ state: 'detached' }); await pc.mouse.up();
    // Compare real desktop and standalone phone in both palettes with the same data.
    await tab(pc, '채팅');
    await address(pc, '설계');
    await send(pc, '설계와 검토 내용을 함께 확인합니다.');
    const captureDelivery = await delivery('설계와 검토 내용을 함께 확인합니다.', 'hosted');
    await control({ EventID: captureDelivery.EventID, Action: 'reply', Text: '검토 내용을 정리했습니다. 다음 작업을 진행할 수 있습니다.' });
    await pc.locator('.rc-messages').getByText('검토 내용을 정리했습니다. 다음 작업을 진행할 수 있습니다.', { exact: true }).waitFor();
    await pc.setViewportSize({ width: 1440, height: 900 });
    for (const theme of ['dark', 'light']) {
      await pc.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
      for (const frame of pc.frames().filter(f => f !== pc.mainFrame())) await frame.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
      await healthy(pc); await shot(pc, 'real-desktop-' + theme);
      await phone.evaluate(theme => { document.documentElement.dataset.theme = theme; const root = document.querySelector('.rc-root'); delete root.dataset.theme; }, theme);
      await address(phone, '설계');
      await healthy(phone); await shot(phone, 'real-mobile-' + theme);
    }
    await pc.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
    await pc.setViewportSize({ width: 1680, height: 900 });
    await pair(pc, { uri: cfg.peer_pair }, '데스크톱 주소록');
    await pc.setViewportSize({ width: 1440, height: 900 });
    await tab(pc, '주소록');
    for (const frame of pc.frames().filter(f => f !== pc.mainFrame())) await frame.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
    await pc.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
    const remoteHost = pc.locator('.rc-ab-host').filter({ hasText: '원격 PC' });
    assert.equal(await remoteHost.locator('.rc-ab-toggle').getAttribute('aria-expanded'), 'true');
    assert.equal(await remoteHost.locator('.rc-ab-line2').first().getAttribute('title'), 'Project · topic');
    assert.ok(!(await remoteHost.innerText()).includes('원격 노출 ON'));
    const local = pc.locator('.rc-ab-toggle').filter({ hasText: '이 PC' });
    if (await local.getAttribute('aria-expanded') === 'true') await local.click();
    await shot(pc, 'real-desktop-addressbook-dark');
    assert.deepEqual(desktopErrors, []); assert.deepEqual(mobileErrors, []);
    await mobileContext.close();
    await pc.setViewportSize({ width: 1680, height: 900 });
    await pc.bringToFront(); await tab(pc, 'Serve');
    await pc.getByRole('button', { name: 'Cloudflare로 로그인 & 자동 연결', exact: true }).click();
    await pc.locator('.rc-serve-link').waitFor();
    assert.match(await pc.locator('.rc-serve-link').getAttribute('href'), /^https:\/\/dash.cloudflare.com/);
    await pc.getByRole('button', { name: '취소', exact: true }).click();
    await pc.waitForFunction(() => document.querySelector('.rc-serve-progress')?.textContent.includes('cancelled'));
    await pc.getByRole('button', { name: '다시 시도', exact: true }).click();
    await pc.waitForFunction(() => document.querySelector('.rc-serve-progress')?.textContent.includes('failed'));
    // Reduced motion keeps the timed keyboard hold with a static translucent fill.
    await pc.emulateMedia({ reducedMotion: 'reduce' });
    pc.once('dialog', () => assert.fail('reduced-motion hold must not open a dialog'));
    const phoneRevoke = pc.locator('.rc-serve-device').filter({ hasText: '휴대폰 QR' }).locator('.rc-hold-btn');
    await phoneRevoke.focus(); await pc.keyboard.press('Space');
    assert.equal(await phoneRevoke.evaluate(e => e.classList.contains('rc-holding')), false);
    await pc.keyboard.down('Space');
    const fill = await phoneRevoke.evaluate(e => { const s = getComputedStyle(e, '::before'); return { animation: s.animationName, opacity: s.opacity, transform: s.transform }; });
    assert.equal(fill.animation, 'none'); assert.equal(fill.opacity, '0.28');
    assert.equal(fill.transform, 'matrix(1, 0, 0, 1, 0, 0)');
    await phoneRevoke.waitFor({ state: 'detached' }); await pc.keyboard.up('Space');
    await pc.emulateMedia({ reducedMotion: 'no-preference' });
    console.log('PASS Serve: real OAuth runner progress/cancel/error, URI fallback pairing, pointer and Enter hold revocation, Space/Escape cancellation, reduced-motion timed hold');

    assert.deepEqual(allErrors, []);

    if (cfg.mockup) {
      const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
      const mock = await context.newPage(); await mock.goto(cfg.mockup);
      for (const theme of ['dark', 'light']) {
        await mock.locator('[data-theme-val="' + theme + '"]').click();
        await shot(mock, 'mockup-desktop-' + theme);
      }
      await mock.locator('[data-viewport="mobile"]').click();
      await mock.setViewportSize({ width: 390, height: 1100 });
      await mock.locator('#mobile-phone-bezel').evaluate(e => { e.style.height = '844px'; e.style.maxHeight = 'none'; e.style.flexShrink = '0'; });
      for (const theme of ['dark', 'light']) {
        await mock.locator('[data-theme-val="' + theme + '"]').click();
        const bezel = mock.locator('#mobile-phone-bezel');
        await bezel.scrollIntoViewIfNeeded();
        const box = await bezel.boundingBox();
        await mock.screenshot({ path: path.join(visual, 'mockup-mobile-' + theme + '.png'), clip: { x: Math.round(box.x), y: Math.round(box.y), width: 390, height: 844 } });
      }
      await context.close();
    }
    console.log('PASS live acceptance and dark/light desktop/mobile visual captures');
    await desktop.close();
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
