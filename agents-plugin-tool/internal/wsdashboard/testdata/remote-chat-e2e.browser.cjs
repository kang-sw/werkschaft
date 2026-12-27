// Real Go daemon + bridge + relay. Only the external agent/CLI and OAuth process
// are driven through the Go fixture's control seam; production requests are never intercepted.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const cfg = JSON.parse(process.argv[2]);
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
const redesign = require('./remote-chat-redesign.browser.cjs');
const { shot, healthy } = redesign;
async function tab(page, name) {
  if (await page.locator('#rc-drawer').count() && !await page.locator('#rc-drawer').isVisible()) await page.locator('#rc-trigger-btn').click();
  const mobile = await page.locator('.rc-root').getAttribute('data-layout') === 'mobile';
  if (mobile && await page.locator('.rc-mobile-back').isVisible()) await page.locator('.rc-mobile-back').click();
  if (mobile && ['PC 추가', '백업/가져오기'].includes(name)) {
    await page.locator('[data-rc-tab="settings"]').click();
    await page.locator('.rc-settings').getByRole('button', { name, exact: true }).click();
  } else if (!mobile && name === '백업/가져오기') {
    await tab(page, '주소록');
    await page.locator('.rc-mid-header').getByRole('button', { name, exact: true }).click();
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
  const group = page.locator('.rc-ab-host').filter({ has: page.locator('.rc-ab-label', { hasText: name }) }).first();
  const toggle = group.locator('.rc-ab-toggle');
  await toggle.waitFor();
  if (await toggle.getAttribute('aria-expanded') === 'false') await toggle.click();
  await page.locator('.rc-ab-session-row').filter({ has: page.locator('.rc-ab-label', { hasText: name }) }).first().click();
  await page.waitForFunction(name => document.querySelector('.rc-chat-title')?.textContent === name, name);
}
async function send(page, text) {
  await page.locator('.rc-composer-input').fill(text);
  await page.locator('.rc-send-btn').click();
  await page.locator('.rc-msg-human').filter({ hasText: text }).waitFor();
}
const issue = page => redesign.issue(page, tab);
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
  const group = page.locator('.rc-ab-host').filter({ has: page.locator('.rc-ab-label', { hasText: '설계' }) }).first();
  const toggle = group.locator('.rc-ab-toggle'); await toggle.waitFor();
  if (await toggle.getAttribute('aria-expanded') === 'false') await toggle.click();
  await group.locator('.rc-ab-session-row').filter({ hasText: '설계' }).first().waitFor();
}
const drag = (page, selector, kind, target) => redesign.drag(page, selector, kind, target, tab);
async function backup(page) {
  await tab(page, '백업/가져오기');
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
    assert.equal(geometry.frameInset, 'none'); assert.equal(geometry.slot, 'auto'); assert.equal(geometry.trigger, 'auto'); assert.equal(geometry.drag, 'none'); assert.ok(Math.abs(geometry.clearance) < 1);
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
    const workspace = name => pc.locator('.rc-serve-workspace').filter({
      has: pc.locator('.rc-serve-workspace-header').filter({ hasText: name }),
    });
    const projectTree = workspace('Project'), multiTree = workspace('ZRepo');
    await projectTree.waitFor();
    assert.equal(await projectTree.locator('.rc-serve-worktree').count(), 0, 'single worktree is flattened');
    assert.equal(await projectTree.locator('.rc-serve-session').count(), 3);
    assert.equal(await multiTree.locator('.rc-serve-worktree').count(), 2, 'linked worktrees share one workspace');
    assert.equal(await multiTree.locator('.rc-serve-session').count(), 2);
    const projectHeader = projectTree.locator('.rc-serve-workspace-header');
    assert.equal(await projectHeader.getAttribute('aria-expanded'), 'true');
    await projectHeader.click();
    assert.equal(await projectHeader.getAttribute('aria-expanded'), 'false');
    assert.equal(await projectTree.getByRole('switch').count(), 0, 'collapsed sessions leave the accessibility tree');
    await projectHeader.click();
    const linkedTree = multiTree.locator('.rc-serve-worktree').filter({ has: pc.locator('.rc-serve-worktree-header').filter({ hasText: 'tree-topic' }) });
    const linkedHeader = linkedTree.locator('.rc-serve-worktree-header');
    await linkedHeader.click();
    assert.equal(await linkedHeader.getAttribute('aria-expanded'), 'false');
    assert.equal(await multiTree.getByRole('switch').count(), 1, 'sibling worktree stays expanded');
    await linkedHeader.click();
    const count = tree => tree.locator('.rc-serve-count').first();
    await until('single-worktree exposure count after rail unbind', async () => (await count(projectTree).innerText()).replace(/\s/g, '') === '1/3');
    const nestedToggle = multiTree.getByRole('switch', { name: '트리 작업 원격 노출', exact: true });
    await nestedToggle.click();
    await until('nested binding persisted', async () => (await api(pc, 'GET', 'sessions')).entries.find(e => e.session_reply_id === 'treelinked').binding_mode === 'remote_bound');
    await until('workspace exposure count updated', async () => (await count(multiTree).innerText()).replace(/\s/g, '') === '1/2');
    await nestedToggle.click();
    await until('nested binding disabled', async () => (await api(pc, 'GET', 'sessions')).entries.find(e => e.session_reply_id === 'treelinked').binding_mode !== 'remote_bound');
    await until('workspace exposure count cleared', async () => (await count(multiTree).innerText()).replace(/\s/g, '') === '0/2');
    console.log('PASS Serve hierarchy: flattened single worktree, nested linked worktrees, independent collapse, persisted toggles and exposure counts');
    await pc.getByRole('switch', { name: '설계 원격 노출', exact: true }).click();
    await pc.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="hosted"]')?.dataset.remoteBinding === 'remote_bound');
    await until('Serve exposure count after enable', async () => (await count(projectTree).innerText()).replace(/\s/g, '') === '2/3');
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
    await drag(pc, '#r-rail .wthd:has(.br:text-is("topic"))', 'branch', '.rc-new-room-dropzone');
    await pc.waitForFunction(() => document.querySelectorAll('.rc-member-pill').length >= 3);
    await drag(pc, '#r-rail .wsbar:has(.nm:text-is("Project"))', 'workspace', '.rc-conv-item');
    assert.equal((await api(pc, 'GET', 'sessions')).entries.find(e => e.session_reply_id === 'free').binding_mode, 'local_only');
    console.log('PASS desktop: read-only stopped archive, context/more/Serve binding synchronization, immediate unbind, three-level DnD preserves local_only');

    await tab(pc, 'Serve');
    assert.equal(await pc.locator('.rc-serve-advanced:not(.rc-acct-join)').evaluate(e => e.open), false);
    await pc.locator('.rc-serve-advanced:not(.rc-acct-join) summary').click();
    await pc.getByRole('textbox', { name: 'Worker URL', exact: true }).fill(cfg.relay);
    await pc.getByRole('textbox', { name: 'HOST_TOKEN', exact: true }).fill('acceptance-host-token');
    await pc.getByRole('textbox', { name: 'PC 이름 (선택)', exact: true }).fill('작업 PC');
    await pc.getByRole('button', { name: '연결 테스트', exact: true }).click();
    await pc.locator('.rc-serve-advanced:not(.rc-acct-join)').getByText('200 OK', { exact: true }).waitFor();
    await pc.getByRole('button', { name: '저장', exact: true }).click();
    await until('bridge connected to real relay', async () => (await api(pc, 'GET', 'serve/status')).connection_state === 'connected');
    await pc.locator('.rc-serve-advanced:not(.rc-acct-join) summary').click();
    const firstPair = await issue(pc);
    console.log('PASS Serve: real health 200, saved credentials, connected relay, Go SVG/URI/countdown');

    const mobileContext = await browser.newContext({ viewport: { width: 390, height: 844 }, locale: 'ko-KR', colorScheme: 'dark', permissions: ['notifications'] });
    let phone = await mobileContext.newPage(), mobileErrors = monitor(phone);
    // Explicitly remove native detection: uploaded Go QR must use the bundled JS decoder.
    // Headless Chromium 1255 crashes the service worker on OS notification/badge queries
    // triggered on focus/push/click, so stub them alongside showNotification below.
    await mobileContext.addInitScript(() => {
      Object.defineProperty(window, 'BarcodeDetector', { value: undefined });
      if (typeof ServiceWorkerRegistration !== 'undefined') ServiceWorkerRegistration.prototype.getNotifications = async () => [];
      if (typeof Navigator !== 'undefined') {
        Navigator.prototype.clearAppBadge = async () => {};
        Navigator.prototype.setAppBadge = async () => {};
      }
    });
    await phone.goto(cfg.mobile + '/');
    await phone.locator('.rc-root').waitFor();
    assert.equal(await phone.locator('link[rel="manifest"]').getAttribute('href'), './manifest.webmanifest');
    const manifest = await (await mobileContext.request.get(cfg.mobile + '/manifest.webmanifest')).json();
    assert.equal(manifest.start_url, './'); assert.equal(manifest.scope, './'); assert.equal(manifest.display, 'standalone');
    for (const icon of manifest.icons) assert.equal((await mobileContext.request.get(cfg.mobile + '/' + icon.src.replace(/^\.\//, ''))).status(), 200);
    await until('service worker ready and shell cached', () => phone.evaluate(async () => {
      const reg = await navigator.serviceWorker.ready;
      return !!navigator.serviceWorker.controller && reg.scope === location.origin + '/' && (await (await caches.open('ws-remote-shell-v6')).keys()).length >= 7;
    }));
    assert.equal(await phone.locator('[data-rc-tab="serve"]').count(), 0);
    await mobileContext.grantPermissions(['notifications']);
    await phone.evaluate(() => { window.notificationMessages = []; navigator.serviceWorker.addEventListener('message', e => window.notificationMessages.push(e.data)); });
    const worker = mobileContext.serviceWorkers().find(w => w.url().endsWith('/sw.js'));
    assert.ok(worker, 'real registered worker');
    await phone.bringToFront();
    const notice = await worker.evaluate(async () => {
      const original = self.registration.showNotification;
      const getNotifications = self.registration.getNotifications;
      const clearAppBadge = self.navigator.clearAppBadge;
      const setAppBadge = self.navigator.setAppBadge;
      const focus = WindowClient.prototype.focus;
      let notice;
      let focused = false;
      // Synthetic notification events have no trusted OS activation; the page is
      // already foregrounded. Keep the real WindowClient and its postMessage.
      WindowClient.prototype.focus = async function () { focused = true; return this; };
      // The OS notification/badge APIs are unavailable in headless Chromium and
      // crash the headless worker on Mojo reply. The actual worker listener still
      // parses the real push payload and supplies all copy.
      self.registration.showNotification = async (title, options) => { notice = { title, ...options }; };
      self.registration.getNotifications = async () => [];
      self.navigator.clearAppBadge = async () => {};
      self.navigator.setAppBadge = async () => {};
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
      } finally {
        self.registration.showNotification = original;
        self.registration.getNotifications = getNotifications;
        self.navigator.clearAppBadge = clearAppBadge;
        self.navigator.setAppBadge = setAppBadge;
        WindowClient.prototype.focus = focus;
      }
    });
    assert.equal(notice.title, 'Werkschaft Remote');
    assert.equal(notice.body, '새 원격 활동이 있습니다. Werkschaft를 열어 확인하세요.');
    assert.equal(notice.data.url, './?focus=latest');
    assert.equal(notice.tag, 'ws-remote-activity');
    assert.ok(!JSON.stringify(notice).includes('secret'));
    await phone.waitForFunction(() => window.notificationMessages.some(m => m.type === 'remote_focus_latest'));
    // Exercise the no-client URL branch without opening an OS window from a
    // synthetic notification event (Chromium requires a trusted OS activation).
    const fallback = await worker.evaluate(async () => {
      const match = self.clients.matchAll, open = self.clients.openWindow;
      const getNotifications = self.registration.getNotifications;
      const clearAppBadge = self.navigator.clearAppBadge;
      const setAppBadge = self.navigator.setAppBadge;
      let url;
      self.registration.getNotifications = async () => [];
      self.navigator.clearAppBadge = async () => {};
      self.navigator.setAppBadge = async () => {};
      self.clients.matchAll = async () => [];
      self.clients.openWindow = async target => { url = target; };
      try {
        const jobs = [];
        const notification = { close() {} };
        const event = new Event('notificationclick');
        Object.defineProperties(event, { notification: { value: notification }, waitUntil: { value: job => jobs.push(job) } });
        self.dispatchEvent(event); await Promise.all(jobs); return url;
      } finally {
        self.clients.matchAll = match; self.clients.openWindow = open;
        self.registration.getNotifications = getNotifications;
        self.navigator.clearAppBadge = clearAppBadge;
        self.navigator.setAppBadge = setAppBadge;
      }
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
    await tab(phone, '백업/가져오기');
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
      const getNotifications = self.registration.getNotifications;
      const clearAppBadge = self.navigator.clearAppBadge;
      const setAppBadge = self.navigator.setAppBadge;
      WindowClient.prototype.focus = async function () { return this; };
      self.registration.getNotifications = async () => [];
      self.navigator.clearAppBadge = async () => {};
      self.navigator.setAppBadge = async () => {};
      try {
        const jobs = [];
        const event = new Event('notificationclick');
        Object.defineProperties(event, { notification: { value: { close() {} } }, waitUntil: { value: job => jobs.push(job) } });
        self.dispatchEvent(event); await Promise.all(jobs);
      } finally {
        WindowClient.prototype.focus = focus;
        self.registration.getNotifications = getNotifications;
        self.navigator.clearAppBadge = clearAppBadge;
        self.navigator.setAppBadge = setAppBadge;
      }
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
    await redesign.run({ browser, pc, phone, cfg, tab, api, address, send, delivery, control, until, monitor });
    await mobileContext.close();
    await pc.setViewportSize({ width: 1680, height: 900 });
    await pc.bringToFront(); await tab(pc, 'Serve');
    await pc.getByRole('button', { name: 'Cloudflare로 로그인 & 자동 연결', exact: true }).click();
    await pc.locator('.rc-serve-link:not(.rc-serve-worker-link)').waitFor();
    assert.match(await pc.locator('.rc-serve-link:not(.rc-serve-worker-link)').getAttribute('href'), /^https:\/\/dash.cloudflare.com/);
    await pc.getByRole('button', { name: '취소', exact: true }).click();
    // d74bde6017 prepended an account-relay card with its own .rc-serve-progress before the legacy per-host card.
    await pc.waitForFunction(() => [...document.querySelectorAll('.rc-serve-progress')].some(el => el.textContent.includes('cancelled')));
    await pc.getByRole('button', { name: '다시 시도', exact: true }).click();
    await pc.waitForFunction(() => [...document.querySelectorAll('.rc-serve-progress')].some(el => el.textContent.includes('failed')));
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

    console.log('PASS live acceptance and dark/light desktop/mobile visual captures');
    await desktop.close();
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
