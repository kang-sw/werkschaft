// TestRouterStackBrowser serves the real dashboard frame, scripts, styles,
// composer storage and session fragments. Only the remote replies are scripted.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const base = process.argv[2];
const desktop = { width: 1440, height: 960 };
const mobile = { width: 390, height: 844 };
const cardSelector = '#erouter-dock > #erouter-scroll > article.ecard[data-id]';
const pop = '#sidecar-hist-pop';

// Preserve the browser's Request/Response parsing and deliberately allow a
// cancelled read to resolve late. The UI must ignore it even after decoding.
function installTransport() {
  if (window === window.top) return;
  const fetch = window.fetch.bind(window);
  const server = window.routerFixture = {
    reads: [], writes: [], sends: [], snapshot: null, receipt: null,
  };
  window.fetch = async (url, init) => {
    const path = new URL(url instanceof Request ? url.url : url, location.href).pathname;
    const match = /^\/s\/([^/]+)\/(message|router)$/.exec(path);
    if (!match) return fetch(url, init);
    const req = new Request(url, init);
    const rid = match[1];
    if (match[2] === 'message') {
      const record = { rid, method: req.method, header: req.headers.get('X-WS-Router'), body: await req.json() };
      server.sends.push(record);
      return Response.json(server.receipt);
    }
    const snapshot = server.snapshot;
    if (req.method === 'GET') {
      server.reads.push(rid);
      const reply = snapshot ? Response.json(snapshot) : new Response(null, { status: 404 });
      if (server.hold) {
        server.hold = false;
        server.signal = req.signal;
        await new Promise(resolve => { server.release = resolve; });
      }
      return reply;
    }
    const body = await req.json();
    server.writes.push({ rid, method: req.method, body });
    const target = snapshot.cards.find(c => c.id === body.id);
    if (!target || body.generation !== snapshot.generation) return new Response(null, { status: 409 });
    target.dismissed = body.dismissed;
    snapshot.revision++;
    return Response.json(snapshot);
  };
}

async function openFixture(browser) {
  const page = await browser.newPage({ viewport: desktop, locale: 'ko-KR', timezoneId: 'Asia/Seoul',
    colorScheme: 'dark', reducedMotion: 'reduce' });
  applyDefaultTimeouts(page);
  const errors = [], sockets = [];
  page.on('pageerror', err => errors.push(err.message));
  await page.context().addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
  await page.addInitScript(installTransport);
  await page.routeWebSocket(/\/s\/(livesession|livepeer)\/events\?/, socket => {
    const stream = { socket, pongs: 0, rid: new URL(socket.url()).pathname.split('/')[2] };
    socket.onMessage(raw => { if (JSON.parse(raw).event === 'pong') stream.pongs++; });
    sockets.push(stream);
  });
  // Same-origin shell messages drive the real in-place session swap.
  await page.route('**/__router_host', route => route.fulfill({ contentType: 'text/html',
    body: '<!doctype html><style>iframe{position:fixed;inset:0;width:100%;height:100%;border:0}</style>' +
      '<iframe src="/s/livesession?frame=1"></iframe>' }));
  await page.goto(base + '/__router_host');
  const frame = await (await page.locator('iframe').elementHandle()).contentFrame();
  const post = message => page.evaluate(m => document.querySelector('iframe').contentWindow.postMessage(m, location.origin), message);
  await post({ wsShell: 'shown', shown: true });
  await frame.waitForFunction(() => window.WsSessionState?.().draftLoaded);
  assert.equal(await frame.evaluate(() => typeof window.WsRouterStack?.mount), 'function');
  assert.equal(await frame.locator('#scbadge .scbadge-label').textContent(), '사이드카 이력');
  await waitUntil('Lead stream opened', () => sockets.length > 0);

  // A pong fences preceding messages. A following scheduler write fences
  // the stack's queued fetch, including the cases that should issue no GET.
  const flush = () => frame.evaluate(() => new Promise(resolve => window.wsLayoutScheduler.writePhase(() => resolve())));
  async function emit(event, data, copies = 1) {
    const s = sockets.at(-1);
    const before = s.pongs;
    for (let i = 0; i < copies; i++) s.socket.send(JSON.stringify({ event, data }));
    s.socket.send('{"event":"ping","data":{}}');
    await waitUntil(event + ' processed', () => s.pongs > before);
    await flush();
  }
  const reads = () => frame.evaluate(() => window.routerFixture.reads);
  const sends = () => frame.evaluate(() => window.routerFixture.sends);
  let serial = 0;
  async function publish(snapshot, rev = 'opaque/' + ++serial) {
    const before = await reads();
    await frame.evaluate(s => { window.routerFixture.snapshot = s; }, snapshot);
    await emit('router', { rev }, 3);
    await flush();
    assert.deepEqual(await reads(), [...before, sockets.at(-1).rid], 'one read for repeated ' + rev);
    return rev;
  }
  async function reconnect() {
    const n = sockets.length;
    await sockets.at(-1).socket.close();
    await waitUntil('dashboard reconnected', () => sockets.length > n);
    assert.equal(sockets.length, n + 1);
  }
  async function swap() {
    await post({ wsShell: 'swap', rid: 'livepeer', path: '/s/livepeer', hash: '', anchor: '' });
    await waitUntil('peer stream opened', () => sockets.at(-1).rid === 'livepeer');
    await frame.waitForFunction(() => window.WsSessionState?.().rid === 'livepeer' && window.WsSessionState().draftLoaded);
  }
  return { page, frame, errors, flush, emit, reads, sends, publish, reconnect, swap };
}

const editor = frame => frame.locator('#composer .cfield [contenteditable]').first();
const card = (frame, id) => frame.locator(cardSelector + '[data-id="' + id + '"]');
const row = (frame, id) => frame.locator(pop + ' .hrow[data-id="' + id + '"]');
const ids = locator => locator.evaluateAll(nodes => nodes.map(n => n.dataset.id));

async function send(f, query, routed) {
  const before = (await f.sends()).length;
  const id = '20261217T000000.00000000' + before + 'Z-0000000' + before;
  // A legacy response has no routing field at all.
  await f.frame.evaluate(receipt => { window.routerFixture.receipt = receipt; }, routed ? { id, routed } : { id });
  await editor(f.frame).fill(query);
  await editor(f.frame).press('Control+Enter');
  await f.frame.waitForFunction(n => window.routerFixture.sends.length > n &&
    !document.querySelector('.d-outbox-row') && !document.querySelector('#ctext').value, before);
  const sent = await f.sends();
  assert.equal(sent.length, before + 1);
  const { method, header, body, rid } = sent.at(-1);
  assert.deepEqual([method, header, body.text, rid], ['POST', '1', query, 'livesession']);
  const bubble = f.frame.locator('#convo .msg.user.held[data-entry="' + id + '"]');
  assert.equal(await bubble.count(), routed ? 0 : 1, query);
  if (!routed) assert.ok((await bubble.textContent()).includes(query));
  return id;
}

async function counts(frame, active, total, boards = 0) {
  await frame.waitForFunction(value => document.querySelector('#scbadge-cnt').textContent === value, active + '/' + total);
  assert.equal(await frame.locator('#spop-stats').textContent(), '전체 ' + total + ' · 보관 ' + (total - active));
  assert.deepEqual(await frame.locator(pop + ' [data-filter] .cnt').allTextContents(), [total, total - boards, boards].map(String));
  assert.equal(await frame.locator(cardSelector).count(), active);
  assert.equal(await frame.locator('#scbadge').isVisible(), total > 0);
  assert.equal(await frame.locator('#erouter-dock').isVisible(), active > 0);
}

async function density(frame, active, expanded) {
  assert.deepEqual(await ids(frame.locator(cardSelector)), active);
  assert.deepEqual(await ids(frame.locator(cardSelector + ':not(.is-collapsed)')), expanded);
  assert.deepEqual(await ids(frame.locator(cardSelector + ' [data-act=toggle][aria-expanded=true]')), expanded);
}

async function geometry(f, viewport) {
  const { page, frame } = f;
  await page.setViewportSize(viewport);
  await frame.waitForFunction(width => {
    const convo = document.querySelector('#convo'), dock = document.querySelector('#erouter-dock');
    const height = dock.getBoundingClientRect().height;
    return innerWidth === width && height > 0 && Math.abs(parseFloat(convo.style.paddingBottom) - height - 34) < 1;
  }, viewport.width);
  // Check a real transcript bubble at the end of scrolling, including the
  // content clearance after ResizeObserver reacts to changes in dock height.
  await frame.locator('#convo').evaluate(el => { el.scrollTop = el.scrollHeight; });
  await f.flush();
  const rect = await frame.evaluate(() => {
    const box = el => el.getBoundingClientRect().toJSON();
    const last = Array.from(document.querySelectorAll('#convo .msg .bub')).filter(n => n.getClientRects().length).at(-1);
    return {
      last: box(last), convo: box(document.querySelector('#convo')), dock: box(document.querySelector('#erouter-dock')),
      badge: box(document.querySelector('#composer .cbadges .sbwrap > .scbadge')),
      composer: box(document.querySelector('#composer')),
      borders: Array.from(document.querySelectorAll('.ecard, #scbadge'), n => getComputedStyle(n).borderWidth),
    };
  });
  const detail = JSON.stringify({ viewport, rect });
  assert.ok(rect.last.bottom <= rect.dock.top + 1 && rect.last.bottom > rect.convo.top, detail);
  assert.ok(rect.dock.bottom <= rect.badge.top + 1 && rect.badge.top <= rect.composer.top, detail);
  assert.ok(rect.dock.left >= 0 && rect.dock.right <= viewport.width + 1, detail);
  assert.equal(rect.badge.height, 24, detail);
  assert.ok(rect.borders.every(b => b === '0px'), detail);
  await frame.locator('#scbadge').click();
  const menu = await frame.locator(pop).boundingBox();
  assert.ok(menu && menu.x >= 0 && menu.y >= 0 && menu.height > 0 && menu.x + menu.width <= viewport.width, JSON.stringify(menu));
  assert.ok(Math.abs(rect.composer.right - menu.x - menu.width - 10) <= 2, detail);
  assert.ok(Math.abs(rect.composer.top - menu.y - menu.height - 18) <= 2, detail);
  await page.keyboard.press('Escape');
  assert.equal(await frame.locator(pop).isVisible(), false);
  assert.equal(await frame.locator('#scbadge:focus').count(), 1);
}

async function ordinary(f) {
  await f.emit('assets', { bootId: 'original' });
  // Old server ignores the header and never emits a router revision.
  await send(f, '기존 서버 전달 확인', false);
  assert.deepEqual(await f.reads(), [], 'mount and ordinary receipts must not probe an old server');
  // A current daemon with routing disabled advertises empty history but
  // still accepts ordinary inbox sends.
  await f.publish({ generation: 'lead', revision: 0, cards: [] });
  await counts(f.frame, 0, 0);
  await send(f, '관리자가 라우팅을 비활성화한 세션', false);
  await counts(f.frame, 0, 0);
  assert.deepEqual(await f.reads(), ['livesession']);
}

async function settlement(f) {
  const { frame } = f;
  const snapshot = { generation: 'lead', revision: 0, cards: [] };
  const cards = snapshot.cards;
  const originalHeight = await frame.locator('#convo').evaluate(n => getComputedStyle(n).paddingBottom);
  const queries = ['현재 탐색 중인 파일은?', '남은 티켓은 몇 개인가요?', '어떤 테스트가 실행됐나요?'];
  const order = [];
  for (const [i, query] of queries.entries()) {
    const id = await send(f, query, true);
    const agent = 'explore-' + ['a01', 'b02', 'c03'][i];
    cards.push({ id, query, agent, route: 'explore_new', sent_at: Date.UTC(2026, 11, 17, 1, i), status: 'running' });
    order.unshift(id);
    snapshot.revision++;
    await f.publish(snapshot);
    await counts(frame, i + 1, i + 1);
    await density(frame, order, [id]);
    const node = card(frame, id);
    if (!i) {
      await frame.waitForFunction(pad => getComputedStyle(document.querySelector('#convo')).paddingBottom !== pad, originalHeight);
    }
    assert.equal(await node.locator('.ecard-query').textContent(), query);
    assert.equal(await node.locator('.route-badge').textContent(), 'Explore ' + 'ABC'[i] + ' (신규)');
    assert.equal(await node.getAttribute('data-agent'), agent);
    assert.equal(await frame.locator(cardSelector + ' .ecard-state.state-t1 .spin').count(), i + 1);
    await node.evaluate(el => { (window.reservations ??= new Map()).set(el.dataset.id, el); });
  }
  const [a, b, c] = cards;
  const toggle = item => card(frame, item.id).locator('[data-act=toggle]');
  await card(frame, b.id).locator('.ecard-query').click();
  await density(frame, order, [c.id, b.id]);
  await toggle(b).press('Space');
  await density(frame, order, [c.id]);
  await toggle(b).press('Enter');
  for (const [i, item] of [...cards].reverse().entries()) {
    Object.assign(item, { status: 'done', answer: '응답 ' + item.agent + ' <em>원문</em>', citations: ['src/' + item.agent + ':42'] });
    snapshot.revision++;
    await f.publish(snapshot);
    await density(frame, order, [c.id, b.id]);
    assert.ok(await frame.locator(cardSelector).evaluateAll(nodes =>
      nodes.every(n => n === window.reservations.get(n.dataset.id))), 'T2 replaced a reserved article');
    assert.equal(await frame.locator(cardSelector + ' .state-t1').count(), 2 - i);
    const node = card(frame, item.id);
    assert.deepEqual(await node.locator('.state-t2-quiet .t2-dot').evaluate(el => [el.offsetWidth, el.offsetHeight]), [6, 6]);
    assert.match(await node.locator('.state-t2-quiet time').textContent(), /^\d\d:\d\d$/);
    assert.ok(!(await node.textContent()).includes('다음 턴 앰비언트 예약됨'));
    if (item === a) await toggle(a).click();
    assert.equal(await node.locator('.ecard-answer').textContent(), item.answer);
    assert.deepEqual(await node.locator('.cite-chip').allTextContents(), item.citations);
  }
  await toggle(a).click();
  await toggle(b).click();
  await density(frame, order, [c.id]);
  const transcript = await frame.locator('#convo').textContent();
  for (const item of cards) {
    assert.ok(!transcript.includes(item.query) && !transcript.includes(item.answer), 'private Q&A leaked into transcript');
  }
  await geometry(f, desktop);
  await geometry(f, mobile);
  await f.page.setViewportSize(desktop);
  await frame.waitForFunction(w => innerWidth === w, desktop.width);

  // A normal acknowledgement must still show a held bubble after routed sends.
  await send(f, '리드에게 전달할 후속 작업', false);
  await counts(frame, 3, 3);
  const follow = { ...a, id: await send(f, '첫 번째 파일의 위치는?', true),
    route: 'explore_reuse(' + a.agent + ')', query: '첫 번째 파일의 위치는?', sent_at: c.sent_at + 60000 };
  const board = { ...b, id: '20261217T000000.000000007Z-00000007', agent: 'whiteboard-executor',
    route: 'sidecar-direct', query: '화이트보드 결정 사항은?', sent_at: follow.sent_at + 60000,
    answer: '보드에 기록된 결정', citations: ['wb:decisions'] };
  cards.push(follow, board);
  snapshot.revision++;
  await f.publish(snapshot);
  await counts(frame, 5, 5, 1);
  await density(frame, [board.id, follow.id, ...order], [board.id]);
  assert.equal(await card(frame, follow.id).locator('.route-badge').textContent(), 'Explore A (재사용)');
  return { snapshot, a, b, c, follow, board };
}

async function history(f, { snapshot, a, b, c, follow, board }) {
  const { frame, page } = f;
  const badge = frame.locator('#scbadge');
  const historyIDs = () => ids(frame.locator(pop + ' .hrow[data-id]'));
  const mutations = [];
  async function change(item, dismissed) {
    if (dismissed) await card(frame, item.id).locator('[data-act=dismiss]').click();
    else await row(frame, item.id).locator('[data-hact=restore]').click();
    item.dismissed = dismissed;
    snapshot.revision++;
    mutations.push({ rid: 'livesession', method: 'POST', body: { generation: 'lead', id: item.id, dismissed } });
    await counts(frame, snapshot.cards.filter(c => !c.dismissed).length, snapshot.cards.length, 1);
    assert.deepEqual(await frame.evaluate(() => window.routerFixture.writes), mutations);
    return f.publish(snapshot);
  }
  const rev = await change(a, true);
  const reads = await f.reads();
  await f.reconnect();
  await f.emit('router', { rev });
  assert.deepEqual(await f.reads(), reads, 'unchanged revision reused its retained snapshot');
  await counts(frame, 4, 5, 1);
  await f.reconnect();
  // A changed revision in the same generation restores both memberships.
  b.dismissed = true;
  snapshot.revision++;
  await f.publish(snapshot);
  await counts(frame, 3, 5, 1);
  await density(frame, [board.id, follow.id, c.id], [board.id]);
  await badge.press('Enter');
  const overlapHit = await frame.evaluate(() => {
    const steer = document.querySelector('#convo-steer-all-btn');
    const popEl = document.querySelector('#sidecar-hist-pop');
    const composer = document.querySelector('#composer');
    const a = steer.getBoundingClientRect();
    const b = popEl.getBoundingClientRect();
    const left = Math.max(a.left, b.left), right = Math.min(a.right, b.right);
    const top = Math.max(a.top, b.top), bottom = Math.min(a.bottom, b.bottom);
    if (right <= left || bottom <= top) return { visible: !steer.hidden, overlap: false, a, b };
    const el = document.elementFromPoint((left + right) / 2, (top + bottom) / 2);
    return {
      visible: !steer.hidden && a.width > 0 && a.height > 0,
      overlap: true,
      inPop: popEl.contains(el),
      inSteer: steer.contains(el),
      composerZ: getComputedStyle(composer).zIndex,
      hitClass: el?.className || el?.tagName,
    };
  });
  assert.ok(overlapHit.visible && overlapHit.overlap && overlapHit.inPop && !overlapHit.inSteer, JSON.stringify(overlapHit));
  const filter = async (key, expected) => {
    assert.equal(await frame.locator(pop + ' [data-filter]:focus[aria-pressed=true]').getAttribute('data-filter'), key);
    assert.deepEqual(await historyIDs(), expected);
  };
  const all = [board.id, follow.id, c.id, b.id, a.id];
  await filter('all', all);
  await page.keyboard.press('ArrowRight');
  await filter('explore', all.slice(1));
  await page.keyboard.press('End');
  await filter('sidecar', [board.id]);
  await frame.locator(pop + ' [data-filter=all]').click();
  await filter('all', all);
  const archived = row(frame, a.id);
  const preview = archived.locator('[data-hact=preview]');
  await preview.click();
  assert.equal(await archived.locator('.ecard-answer').innerText(), a.answer);
  assert.deepEqual(await archived.locator('.cite-chip').allTextContents(), a.citations);
  await preview.click();
  assert.equal(await archived.locator('.hrow-preview').isVisible(), false);
  await change(a, false);
  await density(frame, [board.id, follow.id, c.id, a.id], [a.id]);
  assert.equal(await card(frame, a.id).locator('[data-act=toggle]:focus').count(), 1);
  await badge.click();
  await row(frame, c.id).locator('[data-hact=focus]').click();
  assert.equal(await frame.locator(pop).isVisible(), false);
  assert.equal(await card(frame, c.id).locator('[data-act=toggle]:focus').count(), 1);
  await change(a, true);
  await badge.click();
  await row(frame, a.id).locator('[data-hact=preview]').click();
  const scrolledDown = await frame.locator('#spop-list').evaluate(el => {
    if (el.scrollHeight > el.clientHeight && el.scrollTop === 0) el.scrollTop = el.scrollHeight;
    return el.scrollTop;
  });
  assert.ok(scrolledDown > 0, 'expected #spop-list to overflow and scroll before close');
  snapshot.cards.shift(); // Evict the oldest acknowledged, dismissed card.
  snapshot.revision++;
  await f.publish(snapshot);
  await counts(frame, 3, 4, 1);
  assert.deepEqual(await historyIDs(), all.slice(0, -1));
  assert.equal(await row(frame, a.id).count(), 0);
  assert.equal(await row(frame, b.id).locator('[data-hact=restore]').count(), 1);
  assert.equal(await card(frame, follow.id).locator('.route-badge').textContent(), 'Explore A (재사용)');
  await page.keyboard.press('Escape');
  assert.equal(await badge.evaluate(el => document.activeElement === el), true);
  assert.equal(await frame.locator('#composer').evaluate(el => getComputedStyle(el).zIndex), '6');

  const sent = await f.sends();
  await editor(frame).fill('작성 중인 초안');
  await card(frame, c.id).locator('[data-act=handoff]').click();
  const draft = await frame.locator('#ctext').inputValue();
  assert.ok(draft.startsWith('@lead ') && draft.includes(c.query) && draft.includes(c.answer) &&
    draft.endsWith('작성 중인 초안'), draft);
  await f.flush();
  assert.deepEqual(await f.sends(), sent, 'handoff must only prefill');
  await editor(frame).fill('');
  await badge.click();
  assert.equal(await frame.locator('#spop-list').evaluate(el => el.scrollTop), 0);
  // A stale restore after the server replaces its generation returns 409.
  // The browser should re-read without re-posting the obsolete reference.
  const before = await f.reads();
  const fresh = { generation: 'reopened', revision: 0, cards: [] };
  await frame.evaluate(s => { window.routerFixture.snapshot = s; }, fresh);
  await frame.locator('#spop-list').evaluate(el => { el.scrollTop = el.scrollHeight; });
  await row(frame, b.id).locator('[data-hact=restore]').click();
  await counts(frame, 0, 0);
  assert.deepEqual(await f.reads(), [...before, 'livesession']);
  assert.equal(await frame.evaluate(() => window.routerFixture.writes.length), mutations.length + 1);
  assert.equal(await frame.locator(pop).isVisible(), false);
  assert.deepEqual(await historyIDs(), []);
  assert.equal(await frame.locator('#convo').evaluate(el => el.style.paddingBottom), '');
}

async function switchAndRestart(f, item) {
  const { frame } = f;
  const state = { generation: 'session-a', revision: 1, cards: [item] };
  await f.publish(state);
  await counts(frame, 1, 1);
  assert.equal(await card(frame, item.id).locator('.ecard-query').textContent(), item.query);
  await frame.evaluate(() => { window.routerFixture.hold = true; });
  await f.publish({ ...state, revision: 2, cards: [{ ...item, id: 'late', query: 'stale response' }] });
  await frame.waitForFunction(() => !!window.routerFixture.release);
  await f.swap();
  assert.ok(await frame.evaluate(() => window.routerFixture.signal?.aborted), 'old Lead read was not aborted in place');
  assert.equal(await frame.locator(cardSelector).count(), 0);
  assert.equal(await frame.locator('#scbadge').isVisible(), false);
  const peer = { ...item, query: '새 세션의 질문', answer: '새 세션의 응답' };
  await f.publish({ generation: 'session-b', revision: 1, cards: [peer] });
  await counts(frame, 1, 1);
  await frame.evaluate(() => window.routerFixture.release());
  await f.flush();
  assert.deepEqual(await ids(frame.locator(cardSelector)), [peer.id]);
  assert.equal(await card(frame, peer.id).locator('.ecard-query').textContent(), peer.query);
  assert.equal(await card(frame, peer.id).locator('.ecard-answer').textContent(), peer.answer);
  // A held draft blocks automatic navigation, making the boot reset observable.
  await editor(frame).fill('보존할 초안');
  await frame.locator('#scbadge').click();
  assert.equal(await frame.locator('#spop-list').evaluate(el => el.scrollTop), 0);
  await f.emit('assets', { bootId: 'original' });
  await f.emit('assets', { bootId: 'new-daemon' });
  assert.equal(await frame.locator('#ctext').inputValue(), '보존할 초안');
  assert.equal(await frame.locator('#scbadge').isVisible(), false);
  assert.equal(await frame.locator(pop).isVisible(), false);
  assert.equal(await frame.locator('.ecard, .hrow').count(), 0);
  assert.equal(await frame.locator('#convo').evaluate(el => el.style.paddingBottom), '');
}

(async () => {
  const browser = await chromium.launch();
  try {
    const f = await openFixture(browser);
    await ordinary(f);
    const items = await settlement(f);
    await history(f, items);
    if (process.env.WS_ROUTER_CAPTURE_DIR) {
      await require('./router-stack-capture.cjs')(browser, f, desktop, process.env.WS_ROUTER_CAPTURE_DIR);
    }
    await switchAndRestart(f, { ...items.a, dismissed: false });
    assert.deepEqual(f.errors, []);
    console.log('Router stack passed on the bundled dashboard at desktop and mobile widths');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
