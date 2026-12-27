// Redesign acceptance against the production daemon, relay and standalone PWA.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const visual = process.env.WS_REMOTE_VISUAL_DIR;
async function shot(page, name) {
  if (!visual) return;
  fs.mkdirSync(visual, { recursive: true });
  await page.screenshot({ path: path.join(visual, name + '.png') });
}
async function healthy(page) {
  await page.locator('.rc-chat-col').evaluateAll(async panes => {
    await Promise.all(panes.flatMap(e => e.getAnimations()).map(a => a.finished));
  });
  const sizes = await page.evaluate(() => [...document.querySelectorAll('.rc-root,.rc-mid-col,.rc-chat-col,.rc-serve-main')]
    .filter(e => e.checkVisibility({ visibilityProperty: true })).map(e => ({ name: e.className, scroll: e.scrollWidth, client: e.clientWidth })));
  for (const size of sizes) assert.ok(size.scroll <= size.client, JSON.stringify(size));
  const shell = await page.locator('.rc-shell').evaluate(e => {
    const r = e.getBoundingClientRect();
    return { clips: ['hidden', 'clip'].includes(getComputedStyle(e).overflowX),
      panesFit: [...e.children].filter(c => c.checkVisibility({ visibilityProperty: true })).every(c => {
        const p = c.getBoundingClientRect(); return p.x >= r.x - 1 && p.right <= r.right + 1;
      }) };
  });
  // The mobile pop screen remains translated outside the shell while hidden.
  // Assert clipping and visible pane geometry rather than its offscreen scroll extent.
  assert.deepEqual(shell, { clips: true, panesFit: true });
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth));
  if (await page.locator('#rc-pwa-root').count()) {
    const pwa = await page.locator('#rc-pwa-root').evaluate(host => {
      const app = host.querySelector('.rc-root'), box = app.getBoundingClientRect();
      return { text: [...host.childNodes].filter(node => node.nodeType === Node.TEXT_NODE).map(node => node.textContent.trim()).join(''),
        top: box.top, bottom: box.bottom, height: box.height, viewport: innerHeight };
    });
    assert.equal(pwa.text, '', 'loading text is replaced by the mounted app');
    assert.equal(pwa.top, 0); assert.equal(pwa.height, pwa.viewport); assert.ok(pwa.bottom <= pwa.viewport);
  }
  const text = await page.locator('.rc-root').innerText();
  // Match 1:1 with non-digit boundaries so ISO timestamps (e.g. 00:41:14Z in device last_seen_at) do not false-positive.
  assert.ok(!/(?<![0-9])1:1(?![0-9])/.test(text), '1:1');
  for (const jargon of ['1:N', 'Host #0', '(Hosted)', '(수동 폴링)', '원격 노출 ON']) assert.ok(!text.includes(jargon), jargon);
  assert.ok(!/(^|\s)로컬($|\s)/m.test(text));
}
async function issue(page, tab) {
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
  return { ...issued, uri, png: Buffer.from(png, 'base64') };
}

async function run(h) {
  const { browser, pc, cfg, tab, api, address, send, delivery, control, until, monitor } = h;
  const defaultOrigin = 'https://kang-sw.github.io/werkschaft/remote/';
  const mobileOrigin = cfg.mobile + '/';
  const dimensions = { desktop: { width: 1440, height: 900 }, tablet: { width: 1024, height: 768 }, mobile: { width: 390, height: 844 } };
  const pairs = [];
  const mockContext = visual ? await browser.newContext({ viewport: { width: 1500, height: 1100 } }) : null;
  const mock = mockContext ? await mockContext.newPage() : null;
  if (mock) { assert.ok(cfg.mockup); await mock.goto(cfg.mockup); }
  async function capture(page, host, state, theme = 'dark') {
    await healthy(page);
    if (!visual) return;
    const name = host + '-' + state + '-' + theme;
    await shot(page, 'live-' + name);
    const viewport = host === 'desktop' ? 'desktop-drawer' : host + '-pwa';
    await mock.locator('[data-set-viewport="' + viewport + '"]').click();
    await mock.locator('[data-set-preset="' + (state === 'gap' ? 'retention-gap' : state === 'empty' ? 'empty' : 'active') + '"]').click();
    await mock.locator('#preview-bar [data-set-theme="' + theme + '"]').click();
    if (host === 'mobile') await mock.locator('[data-mobile-tab="' + (state === 'settings' ? 'settings' : 'chats') + '"]').click();
    else await mock.locator('[data-tablet-tab="' + (state === 'serve' ? 'serve' : 'chats') + '"]').click();
    if (host === 'mobile' && ['chat', 'gap'].includes(state)) await mock.locator('[data-open-conv]').first().click();
    const selector = host === 'desktop' ? '.desk-shell' : host === 'tablet' ? '.tablet-frame' : '.phone-frame';
    // The approved preview adds a toolbar and constrains its bezels to the window.
    // Size only the capture frame, leaving all content and production styles intact.
    await mock.locator(selector).evaluate((el, size) => {
      Object.assign(el.style, { width: size.width + 'px', height: size.height + 'px', minWidth: size.width + 'px', maxWidth: 'none', minHeight: size.height + 'px', maxHeight: 'none', flexShrink: '0' });
    }, dimensions[host]);
    await mock.locator('#preview-stage').evaluate(el => { el.style.alignItems = 'flex-start'; });
    const frame = mock.locator(selector);
    const box = await frame.boundingBox();
    assert.equal(Math.round(box.width), dimensions[host].width);
    assert.equal(Math.round(box.height), dimensions[host].height);
    assert.equal(await frame.evaluate(el => el.scrollWidth <= el.clientWidth), true, 'mockup frame has no horizontal overflow');
    await frame.screenshot({ path: path.join(visual, 'mockup-' + name + '.png') });
    pairs.push('live-' + name + '.png', 'mockup-' + name + '.png');
  }
  async function origin(value) {
    await tab(pc, 'Serve');
    const card = pc.locator('.rc-pwa-origin');
    const response = pc.waitForResponse(r => r.url().endsWith('/serve/pwa-origin') && r.request().method() === 'PUT');
    if (value === '') await card.getByRole('button', { name: '기본값 복원', exact: true }).click();
    else { await card.locator('input').fill(value); await card.getByRole('button', { name: '적용', exact: true }).click(); }
    assert.equal((await response).status(), 200);
    const columns = await pc.locator('.rc-mid-col,.rc-serve-main').evaluateAll(elements => elements.map(e => { const r = e.getBoundingClientRect(); return { x: r.x, right: r.right, width: r.width }; }));
    assert.equal(Math.round(columns[0].width), 248); assert.ok(columns[1].x >= columns[0].right - 1);
    const saved = await api(pc, 'GET', 'serve/status');
    assert.equal(saved.pwa_origin, value || defaultOrigin);
    assert.equal(saved.connection_state, 'connected', 'changing a PWA launch URL retains the active relay');
    return saved;
  }
  async function layout(page, value) {
    await page.waitForFunction(value => document.querySelector('#rc-pwa-root')?.dataset.remoteChatLayout === value, value);
    assert.equal(await page.locator('#rc-pwa-root').getAttribute('data-remote-chat-mode'), 'mobile');
    assert.equal(await page.locator('.rc-root').getAttribute('data-layout'), value);
  }
  async function palette(page, theme) {
    await tab(page, '설정');
    await page.locator('.rc-settings-theme').getByRole('button', { name: theme === 'light' ? '라이트' : '다크', exact: true }).click();
    const state = await page.evaluate(() => ({ theme: localStorage.getItem('theme'), html: document.documentElement.dataset.theme,
      metas: [...document.querySelectorAll('meta[name="theme-color"]')].map(el => ({ color: el.content, media: el.hasAttribute('media') })) }));
    assert.deepEqual(state, { theme, html: theme, metas: [{ color: theme === 'light' ? '#e7e7e2' : '#111216', media: false }] });
  }
  async function gapVisible(page) {
    await page.locator('.rc-gap-banner').waitFor();
    assert.match(await page.locator('.rc-gap-banner').innerText(), /이력 누락/);
    const geometry = await page.evaluate(() => {
      const gap = document.querySelector('.rc-gap-banner').getBoundingClientRect();
      const timeline = document.querySelector('.rc-messages').getBoundingClientRect();
      return { bottom: gap.bottom, timeline: timeline.top, height: gap.height };
    });
    assert.ok(geometry.height > 0 && geometry.bottom <= geometry.timeline + 1, JSON.stringify(geometry));
    await healthy(page);
  }
  let scanContext;
  try {
    await pc.setViewportSize(dimensions.desktop);
    if (!await pc.evaluate(() => document.documentElement.classList.contains('rail-open'))) await pc.locator('#railbtn').click();
    await pc.locator('#rail').evaluate(async el => { await Promise.all(el.getAnimations().map(a => a.finished)); });
    await tab(pc, 'Serve');
    await pc.locator('.rc-mid-col .rc-serve-devices').waitFor();
    await pc.locator('.rc-mid-col .rc-serve-sessions').waitFor();
    const exposure = pc.locator('.rc-mid-col .rc-serve-sessions');
    const single = exposure.locator('.rc-serve-workspace').filter({ has: pc.locator('.rc-serve-workspace-header').filter({ hasText: 'Project' }) });
    const multiple = exposure.locator('.rc-serve-workspace').filter({ has: pc.locator('.rc-serve-workspace-header').filter({ hasText: 'ZRepo' }) });
    assert.equal(await single.locator('.rc-serve-worktree').count(), 0);
    assert.match(await single.locator('.rc-serve-workspace-header').innerText(), /Project · topic/);
    assert.equal(await multiple.locator('.rc-serve-worktree').count(), 2);
    assert.equal(await exposure.getByRole('switch', { name: '지난 작업 원격 노출', exact: true }).count(), 0);
    assert.equal(await single.locator('.rc-serve-count').innerText(), '2/3');
    assert.equal(await multiple.locator('.rc-serve-count').first().innerText(), '0/2');
    const multipleHeader = multiple.locator('.rc-serve-workspace-header');
    await multipleHeader.click();
    assert.equal(await multiple.getByRole('switch').count(), 0);
    assert.equal(await single.getByRole('switch').count(), 3, 'other workspace stays usable');
    await multipleHeader.click();
    console.log('PASS redesign Serve: active-only single/multi-worktree hierarchy and independent workspace collapse');

    // d74bde6017 added a second .rc-serve-advanced.rc-acct-join disclosure for account-shared relays.
    for (const selector of ['.rc-serve-advanced:not(.rc-acct-join)', '.rc-serve-qr', '.rc-pwa-origin']) assert.equal(await pc.locator('.rc-serve-main ' + selector).count(), 1);
    const saved = await api(pc, 'GET', 'serve/status');
    const card = pc.locator('.rc-pwa-origin');
    await card.locator('input').fill('http://localhost:8080');
    await card.getByRole('button', { name: '적용', exact: true }).click();
    await pc.waitForFunction(() => !!document.querySelector('.rc-pwa-error')?.textContent);
    assert.equal((await api(pc, 'GET', 'serve/status')).pwa_origin, saved.pwa_origin);
    await origin(mobileOrigin);
    const custom = await issue(pc, tab);
    assert.ok(custom.pwa_pair_url.startsWith(mobileOrigin + '#pair=')); assert.ok(custom.pair_uri.startsWith('ws-pair://v1'));
    await origin('');
    assert.ok((await issue(pc, tab)).pwa_pair_url.startsWith(defaultOrigin + '#pair='));
    await capture(pc, 'desktop', 'serve');
    console.log('PASS redesign Serve split, invalid/custom/reset origins and connected relay');

    await origin(mobileOrigin);
    const scanned = await issue(pc, tab);
    scanContext = await browser.newContext({ viewport: dimensions.mobile, locale: 'ko-KR', colorScheme: 'dark', permissions: ['clipboard-read', 'clipboard-write'] });
    const scan = await scanContext.newPage(); monitor(scan);
    // Observe the real boot boundary without intercepting a single request:
    // the synchronous head script must scrub #pair= before manifest, icon, app,
    // and service-worker requests, and clear the temporary handoff property.
    const resourceRequests = [];
    scan.on('request', req => {
      const p = new URL(req.url()).pathname;
      if (['/manifest.webmanifest', '/icon.svg', '/icon-192.png', '/app.mjs', '/sw.js'].includes(p)) {
        resourceRequests.push({ path: p, frameUrl: req.frame().url() });
      }
    });
    await scan.addInitScript(() => {
      window.bootEvents = [];
      const replaceState = History.prototype.replaceState;
      History.prototype.replaceState = function (...args) {
        const result = replaceState.apply(this, args);
        window.bootEvents.push({ kind: 'scrub', hash: location.hash });
        return result;
      };
      const register = ServiceWorkerContainer.prototype.register;
      ServiceWorkerContainer.prototype.register = function (...args) {
        window.bootEvents.push({ kind: 'sw', hash: location.hash });
        return register.apply(this, args);
      };
      new PerformanceObserver(list => {
        for (const entry of list.getEntries()) {
          if (/\/(manifest\.webmanifest|icon\.svg|icon-192\.png|app\.mjs)$/.test(entry.name)) {
            window.bootEvents.push({ kind: 'resource:' + new URL(entry.name).pathname, hash: location.hash });
          }
        }
      }).observe({ type: 'resource', buffered: true });
    });
    await scan.goto(scanned.pwa_pair_url);
    assert.equal(await scan.evaluate(() => location.hash), '');
    assert.equal(await scan.evaluate(() => '__wsInitialPairPayload' in window), false, 'temporary handoff slot deleted after boot');
    const dialog = scan.getByRole('dialog'); await dialog.waitFor();
    assert.equal(await dialog.locator('.rc-pair-host').innerText(), '작업 PC');
    assert.ok((await dialog.innerText()).includes(new URL(cfg.relay).origin));
    assert.match(await dialog.locator('.rc-guidance').innerText(), /홈 화면/);
    await dialog.getByRole('button', { name: '설치된 앱용 페어링 링크 복사', exact: true }).click();
    assert.equal(await scan.evaluate(() => navigator.clipboard.readText()), scanned.pwa_pair_url);
    const bootEvents = await scan.evaluate(() => window.bootEvents);
    assert.equal(bootEvents[0]?.kind, 'scrub', 'head script scrubs #pair= before initial resource requests: ' + JSON.stringify(bootEvents));
    assert.ok(bootEvents.some(e => e.kind === 'resource:/manifest.webmanifest' || e.kind === 'resource:/icon.svg' || e.kind === 'resource:/app.mjs'), JSON.stringify(bootEvents));
    assert.ok(bootEvents.some(e => e.kind === 'sw'), JSON.stringify(bootEvents));
    for (const ev of bootEvents) assert.equal(ev.hash, '', JSON.stringify(ev));
    assert.ok(resourceRequests.some(r => r.path === '/manifest.webmanifest' || r.path === '/app.mjs'), JSON.stringify(resourceRequests));
    for (const req of resourceRequests) assert.equal(new URL(req.frameUrl).hash, '', 'initial resource request must not see #pair=: ' + JSON.stringify(req));
    await dialog.getByRole('button', { name: '승인', exact: true }).click();
    await dialog.waitFor({ state: 'detached' });
    await address(scan, '설계');
    // Several acknowledged envelopes give the later stale-cursor probe a real gap.
    for (let i = 0; i < 3; i++) {
      await send(scan, 'scan encrypted roundtrip ' + i);
      const delivered = await delivery('scan encrypted roundtrip ' + i, 'hosted');
      await control({ EventID: delivered.EventID, Action: 'reply', Text: 'scan encrypted reply ' + i });
      await scan.locator('.rc-messages').getByText('scan encrypted reply ' + i, { exact: true }).waitFor();
    }
    await origin('');
    console.log('PASS scan-to-open: pre-network hash scrub, host/relay confirmation, home-screen guidance, clipboard and encrypted roundtrip');

    await scan.setViewportSize(dimensions.tablet); await layout(scan, 'tablet');
    assert.equal(await scan.locator('.rc-shell').evaluate(el => getComputedStyle(el).gridTemplateColumns.split(' ').length), 3);
    assert.equal(await scan.locator('[data-rc-tab="serve"]').count(), 0);
    assert.equal(await scan.locator('.rc-drawer-close').count(), 0);
    for (const name of ['테마', '알림', '백업/가져오기']) await scan.locator('.rc-icon-rail').getByRole('button', { name, exact: true }).waitFor();
    const active = await scan.locator('.rc-chat-title').innerText();
    await tab(scan, '채팅'); await capture(scan, 'tablet', 'active');
    await scan.locator('.rc-icon-rail').getByRole('button', { name: '테마', exact: true }).click();
    await capture(scan, 'tablet', 'active', 'light');
    await scan.locator('.rc-icon-rail').getByRole('button', { name: '테마', exact: true }).click();
    await scan.setViewportSize(dimensions.mobile); await layout(scan, 'mobile');
    assert.equal(await scan.locator('.rc-shell').getAttribute('data-pane'), 'chat');
    assert.equal(await scan.locator('.rc-chat-title').innerText(), active);
    await capture(scan, 'mobile', 'chat');
    await tab(scan, '설정');
    assert.equal(await scan.locator('[data-rc-tab="settings"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await scan.locator('.rc-mob-tabbar [data-rc-tab]').count(), 3);
    await capture(scan, 'mobile', 'settings');
    await scan.setViewportSize(dimensions.tablet); await layout(scan, 'tablet');
    assert.equal(await scan.locator('[data-rc-tab="chats"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await scan.locator('.rc-chat-title').innerText(), active);
    await scan.setViewportSize(dimensions.mobile); await layout(scan, 'mobile');
    await tab(scan, '채팅'); await capture(scan, 'mobile', 'list');
    await palette(scan, 'light');
    await scan.reload(); await layout(scan, 'mobile');
    assert.equal(await scan.evaluate(() => document.documentElement.dataset.theme), 'light');
    assert.equal(await scan.locator('meta[name="theme-color"]').getAttribute('content'), '#e7e7e2');
    assert.equal(await scan.locator('meta[name="theme-color"]').count(), 1);
    assert.equal(await scan.locator('meta[name="theme-color"]').getAttribute('media'), null);
    await address(scan, '설계'); await capture(scan, 'mobile', 'chat', 'light');
    await palette(scan, 'dark');
    await address(scan, '설계');
    console.log('PASS tablet/mobile live breakpoint preserves conversation and maps settings to chats; theme/localStorage/browser chrome persist across reload');

    const frames = [];
    scan.on('websocket', socket => socket.on('framereceived', ({ payload }) => { try { frames.push(JSON.parse(String(payload))); } catch {} }));
    await scan.evaluate(async () => {
      const { IndexedDBStore } = await import('./app.mjs'); const store = new IndexedDBStore();
      try {
        const host = (await store.listHosts()).find(h => h.status === 'paired');
        if (!host || host.last_seq < 3) throw new Error('Need acknowledged relay history before rewinding the cursor');
        await store.putHost({ ...host, last_seq: 1 });
      } finally { store.close(); }
    });
    await scan.reload(); await address(scan, '설계');
    await until('real relay gap_detected frame', () => frames.some(f => f.type === 'gap_detected' && f.earliest_seq > 2));
    await gapVisible(scan); await capture(scan, 'mobile', 'gap');
    await scan.setViewportSize(dimensions.tablet); await layout(scan, 'tablet');
    await gapVisible(scan); await capture(scan, 'tablet', 'gap');
    await scan.getByRole('button', { name: '이력 누락 배너 닫기', exact: true }).click();
    await scan.locator('.rc-gap-banner').waitFor({ state: 'hidden' });
    console.log('PASS real relay stale-cursor gap banner above timeline, responsive rendering and dismissal');

    await address(pc, '설계'); await tab(pc, '채팅');
    await pc.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
    await capture(pc, 'desktop', 'active');
    await pc.evaluate(() => { document.documentElement.dataset.theme = 'light'; });
    await capture(pc, 'desktop', 'active', 'light');
    await pc.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
    // Capture the existing production broker at its next natural transport event.
    // Its public receive method supplies inspectable gap state for the local drawer,
    // whose local daemon adapter has no relay replay cursor of its own.
    await pc.evaluate(async () => {
      const url = performance.getEntriesByType('resource').find(e => /\/s\/remote-chat-[a-f0-9]+\.mjs$/.test(e.name)).name;
      const { RemoteChatBroker } = await import(url);
      const receive = RemoteChatBroker.prototype.receive;
      RemoteChatBroker.prototype.receive = function (...args) { RemoteChatBroker.prototype.receive = receive; window.redesignBroker = this; return receive.apply(this, args); };
    });
    await send(pc, 'drawer gap observation');
    const observed = await delivery('drawer gap observation', 'hosted');
    await control({ EventID: observed.EventID, Action: 'reply', Text: 'drawer gap observation reply' });
    await pc.waitForFunction(() => !!window.redesignBroker);
    await pc.evaluate(async () => {
      const broker = window.redesignBroker;
      const host = broker.listHosts().find(h => h.is_local);
      if (!host) throw new Error('Missing local drawer host');
      // The daemon adapter has no relay cursor. Supply an acknowledged baseline
      // for this synthetic gap; production ignores gaps before any acknowledgement.
      await broker.store.putHost({ ...host, last_seq: 1 });
      await broker.reloadFromStore();
      await broker.receive(host.host_id, { type: 'gap_detected', earliestSeq: 700 });
    });
    await gapVisible(pc); await capture(pc, 'desktop', 'gap');
    await pc.getByRole('button', { name: '이력 누락 배너 닫기', exact: true }).click();
    await pc.locator('.rc-gap-banner').waitFor({ state: 'hidden' });
    await pc.evaluate(() => { delete window.redesignBroker; });

    // Empty views use independent real stores rather than removing live DOM/data.
    for (const host of ['desktop', 'tablet']) {
      const context = await browser.newContext({ viewport: dimensions[host], locale: 'ko-KR', colorScheme: 'dark' });
      try {
        if (host === 'desktop') await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: cfg.base }, { name: 'ws_dashboard_theme', value: 'dark', url: cfg.base }]);
        const empty = await context.newPage(); monitor(empty);
        await empty.goto(host === 'desktop' ? cfg.base + '/s/hosted' : mobileOrigin);
        if (host === 'desktop') {
          await empty.locator('#rc-trigger-btn').click();
          await empty.locator('#railbtn').click();
          await empty.locator('#rail').evaluate(async el => { await Promise.all(el.getAnimations().map(a => a.finished)); });
        }
        await empty.locator('.rc-empty').waitFor();
        await capture(empty, host, 'empty');
      } finally { await context.close(); }
    }
    if (visual) {
      assert.equal(pairs.length, 28);
      for (const file of pairs) assert.ok(fs.statSync(path.join(visual, file)).size > 0, file);
      console.log('PASS paired visual captures: ' + pairs.join(', '));
    }
  } finally {
    await origin('');
    if (scanContext) await scanContext.close();
    if (mockContext) await mockContext.close();
    if (await pc.evaluate(() => document.documentElement.classList.contains('rail-open'))) await pc.keyboard.press('Control+Backquote');
    await pc.setViewportSize({ width: 1680, height: 900 });
  }
}
async function drag(page, selector, kind, target, tab) {
  await tab(page, '주소록');
  await page.evaluate(async () => {
    const url = performance.getEntriesByType('resource').find(e => /\/s\/remote-chat-[a-f0-9]+\.mjs$/.test(e.name)).name;
    const { RemoteChatBroker } = await import(url);
    const original = RemoteChatBroker.prototype.handleRailDrop;
    window.restoreDropObserver = () => { RemoteChatBroker.prototype.handleRailDrop = original; };
    window.observedRailDrop = null;
    RemoteChatBroker.prototype.handleRailDrop = function (payload, ...args) {
      window.observedRailDrop = payload;
      return original.call(this, payload, ...args);
    };
  });
  try {
    const source = page.locator(selector).first().locator(kind === 'session' ? '.rid' : kind === 'branch' ? '.br' : '.nm');
    await source.scrollIntoViewIfNeeded();
    const box = await source.boundingBox();
    await page.mouse.move(box.x + 6, box.y + box.height / 2); await page.mouse.down();
    await page.mouse.move(box.x + 55, box.y + box.height / 2, { steps: 8 });
    // Enter the real drawer under pointer capture to switch Address Book to Chats.
    const header = await page.locator('.rc-mid-header').boundingBox();
    await page.mouse.move(header.x + header.width / 2, header.y + header.height / 2, { steps: 12 });
    await page.locator('.rc-new-room-dropzone').waitFor();
    assert.equal(await page.locator('.rc-mid-title').innerText(), '채팅');
    const style = await page.locator('.rc-new-room-dropzone').evaluate(e => ({ border: getComputedStyle(e).borderStyle, background: getComputedStyle(e).backgroundColor }));
    assert.equal(style.border, 'none'); assert.notEqual(style.background, 'rgba(0, 0, 0, 0)');
    const dest = page.locator(target).first(), destination = await dest.boundingBox();
    await page.mouse.move(destination.x + 30, destination.y + destination.height / 2, { steps: 12 });
    assert.ok(await dest.evaluate(e => e.classList.contains('rc-drop-hover')));
    if (target.includes('rc-conv-item')) await dest.locator('.rc-conv-drop-cue').waitFor();
    await page.mouse.up();
    await page.waitForFunction(() => !!window.observedRailDrop);
    const payload = await page.evaluate(() => window.observedRailDrop);
    assert.equal(payload.kind, kind); assert.ok(payload.sessionIds.length > 0);
    await page.locator('.rc-new-room-dropzone').waitFor({ state: 'hidden' });
  } finally {
    await page.mouse.up();
    await page.evaluate(() => { window.restoreDropObserver(); delete window.restoreDropObserver; delete window.observedRailDrop; });
  }
}
module.exports = { shot, healthy, issue, run, drag };
