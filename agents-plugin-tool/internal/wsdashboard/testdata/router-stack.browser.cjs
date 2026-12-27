// TestRouterStackBrowser serves the real dashboard frame, scripts, styles,
// composer storage and session fragments. Only the remote replies are scripted.
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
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
    reads: [], writes: [], sends: [], snapshot: null, receipt: null, failStatus: 0,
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
      if (server.failStatus) return new Response(null, { status: server.failStatus });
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
  assert.equal(await frame.locator('#scbadge .scbadge-label').count(), 0);
  assert.equal(await frame.locator('#scbadge > svg.i use[href="#i-send"]').count(), 1);
  assert.equal(await frame.locator('#scbadge > #scbadge-cnt').count(), 1);
  assert.equal(await frame.locator('#scbadge').evaluate(n => n.textContent.replace(/\s+/g, '')), '');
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

async function setPreRouterEnabled(frame, enabled) {
  await frame.evaluate(on => {
    let trigger = document.getElementById('session-controls-trigger');
    if (!trigger) {
      trigger = document.createElement('button');
      trigger.id = 'session-controls-trigger';
      trigger.type = 'button';
      trigger.hidden = true;
      (document.querySelector('#composer .cfoot-actions') || document.querySelector('#composer') || document.body).appendChild(trigger);
    }
    trigger.setAttribute('data-pre-router', on ? '1' : '0');
  }, !!enabled);
}

async function send(f, query, routed, expectedHeader = '1') {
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
  assert.deepEqual([method, header, body.text, rid], ['POST', expectedHeader, query, 'livesession']);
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
  // Disabled pre-router session (absent trigger and data-pre-router="0") must
  // omit X-WS-Router and record router_unavailable rather than sent.
  await send(f, '사전 라우터 미설정 전송', false, null);
  await setPreRouterEnabled(f.frame, false);
  await send(f, '사전 라우터 비활성 전송', false, null);
  assert.deepEqual(await f.frame.evaluate(() => window.WsRouterDiagnostics.snapshot()), {
    sent: 0,
    skips: {
      compact_no_dock: 0,
      assets_skewed: 0,
      not_live: 0,
      router_unavailable: 2,
      file_send: 0,
      direct_send: 0,
    },
  });
  // Enable pre-router on this fixture for the eligible browser sends below.
  await setPreRouterEnabled(f.frame, true);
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

// An expanded card's .ecard-bar stays pinned to the top of #erouter-scroll while
// its long answer scrolls, hands off to the next expanded card, and a collapsed
// card keeps its hover tint (no opaque sticky bar background).
async function stickyHeader(f, order, c, b, toggle) {
  const { frame } = f;
  await toggle(b).click();
  await density(frame, order, [c.id, b.id]);
  const scroll = frame.locator('#erouter-scroll');
  await frame.evaluate(() => document.head.insertAdjacentHTML('beforeend',
    '<style id="sticky-pad">#erouter-scroll .ecard-answer { display: block; min-height: 900px; }</style>'));
  const top = id => frame.evaluate(cardId => {
    const sc = document.querySelector('#erouter-scroll').getBoundingClientRect().top;
    const bar = document.querySelector('#erouter-scroll .ecard[data-id="' + cardId + '"] .ecard-bar');
    return Math.round(bar.getBoundingClientRect().top - sc);
  }, id);
  assert.equal(await scroll.evaluate(n => n.scrollHeight > n.clientHeight + 100), true, 'stack must overflow');
  const bar = card(frame, c.id).locator('.ecard-bar');
  assert.equal(await bar.evaluate(n => getComputedStyle(n).position), 'sticky');
  const alpha = await bar.evaluate(n => { const m = getComputedStyle(n).backgroundColor.match(/[\d.]+/g); return m.length > 3 ? +m[3] : 1; });
  assert.equal(alpha, 1, 'sticky bar background must be opaque');
  const badge = frame.locator('#scbadge');
  assert.ok((await badge.getAttribute('title')) && (await badge.getAttribute('aria-label')), 'icon-only badge keeps accessible name');
  assert.equal(await badge.getAttribute('aria-haspopup'), 'dialog');
  assert.equal(await badge.getAttribute('aria-controls'), 'sidecar-hist-pop');
  await scroll.evaluate(n => { n.scrollTop = 150; });
  assert.ok(Math.abs(await top(c.id)) <= 4, 'first expanded bar pinned at scrollport top');
  await scroll.evaluate(n => { n.scrollTop = n.scrollHeight; });
  assert.ok(Math.abs(await top(b.id)) <= 4, 'second expanded bar pinned after hand-off');
  await scroll.evaluate(n => { n.scrollTop = 0; });
  await frame.evaluate(() => document.getElementById('sticky-pad').remove());
  await toggle(b).click();
  await density(frame, order, [c.id]);
  const collapsed = card(frame, b.id);
  assert.equal(await collapsed.locator('.ecard-bar').evaluate(n => getComputedStyle(n).position), 'static');
  const bg = () => collapsed.evaluate(n => getComputedStyle(n).backgroundColor);
  await f.page.mouse.move(0, 0);
  await frame.waitForFunction(id => !document.querySelector('.ecard[data-id="' + id + '"]').matches(':hover'), b.id);
  const rest = await bg();
  await collapsed.hover();
  await frame.waitForFunction(([id, prev]) => getComputedStyle(document.querySelector('.ecard[data-id="' + id + '"]')).backgroundColor !== prev, [b.id, rest]);
  assert.notEqual(await bg(), rest, 'collapsed hover tint visible');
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
  await stickyHeader(f, order, c, b, toggle);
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
  // The handoff is a compact capsule naming the card (sent as router_card_id
  // with direct_lead), never an @lead text prefix; the user's draft stays.
  const draft = await frame.locator('#ctext').inputValue();
  assert.ok(!draft.includes('@lead') && draft.includes('[handoff]') && draft.includes('작성 중인 초안'), draft);
  const chip = frame.locator('.wsc-capsule.wsc-handoff');
  assert.equal(await chip.count(), 1);
  const chipTitle = await chip.getAttribute('title');
  assert.ok(chipTitle.includes(c.query) && chipTitle.includes(c.answer), chipTitle);
  await f.flush();
  assert.deepEqual(await f.sends(), sent, 'handoff must only stage a capsule');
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
  const beforeSwapDiag = await frame.evaluate(() => window.WsRouterDiagnostics.snapshot());
  assert.ok(beforeSwapDiag.sent > 0, JSON.stringify(beforeSwapDiag));
  const state = { generation: 'session-a', revision: 1, cards: [item] };
  await f.publish(state);
  await counts(frame, 1, 1);
  assert.equal(await card(frame, item.id).locator('.ecard-query').textContent(), item.query);
  await frame.evaluate(() => { window.routerFixture.hold = true; });
  await f.publish({ ...state, revision: 2, cards: [{ ...item, id: 'late', query: 'stale response' }] });
  await frame.waitForFunction(() => !!window.routerFixture.release);
  await f.swap();
  assert.deepEqual(await frame.evaluate(() => window.WsRouterDiagnostics.snapshot()), {
    sent: 0,
    skips: {
      compact_no_dock: 0,
      assets_skewed: 0,
      not_live: 0,
      router_unavailable: 0,
      file_send: 0,
      direct_send: 0,
    },
  });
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
  // Sending while skewed must omit X-WS-Router and record assets_skewed.
  await setPreRouterEnabled(frame, true);
  const sendsBeforeSkew = (await f.sends()).length;
  await frame.evaluate(() => { window.routerFixture.receipt = { id: '20261217T000000.000000099Z-00000099' }; });
  await editor(frame).press('Control+Enter');
  await frame.waitForFunction(n => window.routerFixture.sends.length > n, sendsBeforeSkew);
  assert.equal((await f.sends()).at(-1).header, null);
  assert.equal((await frame.evaluate(() => window.WsRouterDiagnostics.snapshot())).skips.assets_skewed, 1);
}

const KO_ESC = { sending: '리드에 전달 중…', sent: '리드에 전달됨', failed: '리드 전달 실패' };

// Explore-to-Lead escalation badges: state-only revisions before and after
// settlement, the sent/failed handoff rule, and an icon-only compact badge
// whose spinner or check/warning shape stays visible inside a fitting bar.
async function escalationBadges(f) {
  const { page, frame } = f;
  await page.setViewportSize(desktop);
  await frame.waitForFunction(w => innerWidth === w, desktop.width);
  const at = minute => Date.UTC(2026, 11, 17, 3, minute);
  const ids = { sent: 'esc-sent', failed: 'esc-failed', late: 'esc-late', pending: 'esc-pending' };
  const snap = { generation: 'escalation', revision: 1, cards: [
    makeCard(ids.sent, 'running', { sent_at: at(0), query: '전달될 탐색 질문' }),
    makeCard(ids.failed, 'running', { sent_at: at(1), query: '전달 실패할 탐색 질문' }),
    makeCard(ids.late, 'running', { sent_at: at(2), query: '정착 후 전달될 질문' }),
  ] };
  const byId = id => snap.cards.find(c => c.id === id);
  const revise = async changes => {
    for (const [id, extra] of Object.entries(changes)) Object.assign(byId(id), extra);
    snap.revision++;
    await f.publish(snap);
  };
  const badge = id => card(frame, id).locator('.ecard-bar .esc-badge');
  const info = id => badge(id).evaluate(b => {
    const r = b.getBoundingClientRect(), icon = b.firstElementChild, ir = icon.getBoundingClientRect();
    const label = b.querySelector('.esc-label'), ics = getComputedStyle(icon);
    return {
      cls: b.className, title: b.title, aria: b.getAttribute('aria-label'), label: label.textContent,
      labelShown: getComputedStyle(label).display !== 'none' && label.getClientRects().length > 0,
      labelClipped: label.scrollWidth > label.clientWidth + 1,
      icon: icon.localName === 'svg' ? icon.querySelector('path').getAttribute('d') : icon.className,
      iconSize: [ir.width, ir.height],
      iconShown: ics.display !== 'none' && ics.visibility !== 'hidden' && +ics.opacity > 0,
      iconInside: ir.left >= r.left - 0.5 && ir.right <= r.right + 0.5 && ir.top >= r.top - 0.5 && ir.bottom <= r.bottom + 0.5,
      size: [r.width, r.height], clipped: b.scrollWidth > b.clientWidth + 1,
    };
  });
  async function expectBadge(id, state, compact) {
    const got = await info(id);
    const detail = id + ' ' + JSON.stringify(got);
    assert.equal(got.cls, 'esc-badge is-' + state, detail);
    assert.deepEqual([got.title, got.aria, got.label], [KO_ESC[state], KO_ESC[state], KO_ESC[state]], detail);
    assert.equal(got.labelShown, !compact, detail);
    if (!compact) assert.equal(got.labelClipped, false, detail);
    assert.ok(got.iconShown && got.iconInside && got.iconSize.every(n => n >= 9), detail);
    assert.equal(got.clipped, false, detail);
    if (compact) assert.ok(got.size[0] >= 18 && got.size[1] >= 18, detail);
    if (state === 'sending') assert.equal(got.icon, 'spin', detail);
    else assert.match(got.icon, /^M/, detail);
    return got.icon;
  }
  async function setExpanded(id, want) {
    const node = card(frame, id);
    if (await node.evaluate(n => !n.classList.contains('is-collapsed')) !== want) await node.locator('[data-act=toggle]').click();
    await frame.waitForFunction(([cid, open]) => document.querySelector('#erouter-scroll .ecard[data-id="' + cid + '"]')
      .classList.contains('is-collapsed') !== open, [id, want]);
  }
  const handoff = id => card(frame, id).locator('.ecard-foot [data-act=handoff]');
  const sameNodes = () => frame.locator(cardSelector).evaluateAll(nodes =>
    nodes.every(n => window.escNodes.get(n.dataset.id) === n));

  await f.publish(snap);
  await counts(frame, 3, 3);
  assert.equal(await frame.locator(cardSelector + ' .esc-badge').count(), 0, 'no escalation, no badge');
  await frame.locator(cardSelector).evaluateAll(nodes => {
    window.escNodes = new Map(nodes.map(n => [n.dataset.id, n]));
  });

  // State-only revisions before settlement patch the badge in place.
  await revise({ [ids.sent]: { escalation_state: 'sending' }, [ids.failed]: { escalation_state: 'sending' } });
  await expectBadge(ids.sent, 'sending', false);
  await expectBadge(ids.failed, 'sending', false);
  assert.equal(await badge(ids.late).count(), 0);
  assert.equal(await frame.locator(cardSelector + ' .ecard-state.state-t1 .spin').count(), 3, 'still running');
  assert.ok(await sameNodes(), 'escalation must not recreate a card');
  await revise({ [ids.sent]: { escalation_state: 'sent' }, [ids.failed]: { escalation_state: 'failed' } });
  const check = await expectBadge(ids.sent, 'sent', false);
  const warn = await expectBadge(ids.failed, 'failed', false);
  assert.notEqual(check, warn, 'sent and failed differ by shape, not only color');
  assert.equal(await frame.locator(cardSelector + ' .ecard-state.state-t1 .spin').count(), 3);
  assert.ok(await sameNodes());

  // Settlement keeps each badge; sent hides the handoff, failed and none keep it.
  for (const c of snap.cards) Object.assign(c, { status: 'done', answer: '응답 ' + c.id, citations: ['src/' + c.id + '.go:7'] });
  snap.revision++;
  await f.publish(snap);
  assert.equal(await expectBadge(ids.sent, 'sent', false), check);
  assert.equal(await expectBadge(ids.failed, 'failed', false), warn);
  for (const [id, want] of [[ids.sent, 0], [ids.failed, 1], [ids.late, 1]]) {
    await setExpanded(id, true);
    assert.deepEqual(await card(frame, id).locator('.cite-chip').allTextContents(), ['src/' + id + '.go:7']);
    assert.equal(await handoff(id).count(), want, id);
    assert.equal(await card(frame, id).locator('[data-act=dismiss]').count(), 1, id);
  }

  // A state-only revision after settlement removes only the handoff control.
  const answer = () => card(frame, ids.late).locator('.ecard-answer').evaluate(n => n === window.escLateAnswer);
  await card(frame, ids.late).locator('.ecard-answer').evaluate(n => { window.escLateAnswer = n; });
  await revise({ [ids.late]: { escalation_state: 'sent' } });
  assert.equal(await expectBadge(ids.late, 'sent', false), check);
  assert.equal(await handoff(ids.late).count(), 0, 'sent removes the handoff');
  assert.ok(await answer(), 'the answer stays mounted');
  assert.equal(await card(frame, ids.late).locator('.cite-chip').count(), 1);

  // The failed card's handoff still stages a capsule without sending.
  const capsules = frame.locator('.wsc-capsule.wsc-handoff');
  const capsuleCount = await capsules.count();
  const sent = await f.sends();
  await handoff(ids.failed).click();
  assert.equal(await capsules.count(), capsuleCount + 1);
  assert.ok((await capsules.last().getAttribute('title')).includes(byId(ids.failed).query));
  await f.flush();
  assert.deepEqual(await f.sends(), sent, 'handoff must only stage a capsule');
  await editor(frame).fill('');

  // A sending sibling arrives while the others stay settled.
  snap.cards.push(makeCard(ids.pending, 'running', { sent_at: at(3), query: '전달 중인 탐색 질문', escalation_state: 'sending' }));
  snap.revision++;
  await f.publish(snap);
  await counts(frame, 4, 4);
  await expectBadge(ids.pending, 'sending', false);
  for (const id of Object.values(ids)) await setExpanded(id, false);
  await setExpanded(ids.failed, true);

  // History rows keep the full label and the same shape.
  await frame.locator('#scbadge').click();
  const hbadge = row(frame, ids.failed).locator('.hrow-top .esc-badge');
  assert.equal(await hbadge.locator('.esc-label').textContent(), KO_ESC.failed);
  assert.equal(await hbadge.locator('svg.i path').getAttribute('d'), warn);
  await page.keyboard.press('Escape');
  assert.equal(await frame.locator(pop).isVisible(), false);

  const dir = process.env.WS_ROUTER_CAPTURE_DIR;
  const capture = async name => {
    if (!dir) return;
    await fs.mkdir(dir, { recursive: true });
    await frame.evaluate(() => document.fonts.ready.then(() => true));
    await page.mouse.move(0, 0);
    await frame.locator('#erouter-dock').screenshot({ path: path.join(dir, name + '.png'), animations: 'disabled' });
  };
  await capture('escalation-desktop');

  // Compact widths: icon-only badges, distinct cues, and controls that fit.
  for (const [i, viewport] of [mobile, { width: 340, height: 740 }].entries()) {
    await page.setViewportSize(viewport);
    await frame.waitForFunction(w => innerWidth === w, viewport.width);
    await f.flush();
    assert.equal(await frame.locator('#erouter-dock').evaluate(n => n.getBoundingClientRect().width <= 420), true);
    assert.equal(await expectBadge(ids.pending, 'sending', true), 'spin');
    assert.equal(await expectBadge(ids.sent, 'sent', true), check);
    assert.equal(await expectBadge(ids.late, 'sent', true), check);
    assert.equal(await expectBadge(ids.failed, 'failed', true), warn);
    for (const id of Object.values(ids)) {
      const fit = await card(frame, id).locator('.ecard-bar').evaluate(bar => {
        const r = bar.getBoundingClientRect();
        const parts = Array.from(bar.querySelectorAll('.route-badge, .esc-badge, .ecard-state, .ecard-acts button'))
          .filter(n => n.getClientRects().length);
        return {
          overflow: bar.scrollWidth > bar.clientWidth + 1,
          outside: parts.filter(n => { const k = n.getBoundingClientRect(); return k.left < r.left - 0.5 || k.right > r.right + 0.5; })
            .map(n => n.className),
          buttons: Array.from(bar.querySelectorAll('.ecard-acts button'), b => {
            const k = b.getBoundingClientRect();
            return [k.width, k.height];
          }),
        };
      });
      const detail = id + ' ' + JSON.stringify({ viewport, fit });
      assert.equal(fit.overflow, false, detail);
      assert.deepEqual(fit.outside, [], detail);
      assert.deepEqual(fit.buttons, [[24, 24], [24, 24]], detail);
    }
    const action = handoff(ids.failed);
    assert.equal(await action.isVisible(), true);
    const [box, foot] = await Promise.all([action.boundingBox(), card(frame, ids.failed).locator('.ecard-foot').boundingBox()]);
    assert.ok(box.width > 0 && box.x >= foot.x - 0.5 && box.x + box.width <= foot.x + foot.width + 0.5 &&
      box.x + box.width <= viewport.width, JSON.stringify({ viewport, box, foot }));
    if (!i) await capture('escalation-compact');
  }

  await page.setViewportSize(desktop);
  await frame.waitForFunction(w => innerWidth === w, desktop.width);
  await f.publish({ generation: 'escalation-clean', revision: 0, cards: [] });
  await counts(frame, 0, 0);
  assert.deepEqual(f.errors, []);
}

// A finished sidecar-pre card is dismissed by the server. The collapsed card it
// uncovers must not pop open.
async function autoDismiss(f) {
  const { frame } = f;
  const at = minute => Date.UTC(2026, 11, 17, 4, minute);
  const older = makeCard('auto-older', 'done', { sent_at: at(0), query: '이전 탐색 질문', answer: '이전 응답' });
  const pre = makeCard('auto-pre', 'running', { sent_at: at(1), query: '사전 기록 질문',
    agent: 'whiteboard-executor', route: 'sidecar-pre' });
  const snap = { generation: 'auto-dismiss', revision: 1, cards: [older] };
  await f.publish(snap);
  await counts(frame, 1, 1);
  snap.cards.push(pre);
  snap.revision++;
  await f.publish(snap);
  await counts(frame, 2, 2, 1);
  await density(frame, [pre.id, older.id], [pre.id]);

  const writes = await frame.evaluate(() => window.routerFixture.writes.length);
  Object.assign(pre, { status: 'done', answer: '기록 완료', dismissed: true });
  snap.revision++;
  await f.publish(snap);
  await counts(frame, 1, 2, 1);
  await density(frame, [older.id], []);
  assert.equal(await frame.evaluate(() => window.routerFixture.writes.length), writes);

  await f.publish({ generation: 'auto-dismiss-clean', revision: 0, cards: [] });
  await counts(frame, 0, 0);
  assert.deepEqual(f.errors, []);
}

// Classifier rationale on routed cards: a one-line plain-text caption on stack
// and history cards, the same text in both tooltips, and nothing on cards from a
// daemon that sends no route_reason.
async function routeReasons(f) {
  const { page, frame } = f;
  const at = minute => Date.UTC(2026, 11, 17, 5, minute);
  await page.setViewportSize(desktop);
  await frame.waitForFunction(w => innerWidth === w, desktop.width);
  const hostile = '<img src=x onerror="window.__reasonPwned=1"><b>굵게</b> 파일 위치를 묻는 읽기 전용 질문이므로 탐색으로 보냅니다. ' + 'x'.repeat(160);
  const boardReason = '화이트보드에 기록된 결정 사항을 묻는 질문이라 보드 사이드카가 답하는 것이 가장 적절하다고 판단했으며, 리드의 진행 중인 작업은 중단하지 않습니다. '.repeat(3).trim();
  const explore = makeCard('why-explore', 'done', { sent_at: at(2), query: '근거가 있는 탐색 질문', answer: '탐색 응답', route_reason: hostile });
  const board = makeCard('why-board', 'running', { sent_at: at(1), query: '근거가 있는 보드 질문',
    agent: 'whiteboard-executor', route: 'sidecar-direct', route_reason: boardReason });
  const old = makeCard('why-old', 'done', { sent_at: at(0), query: '이전 데몬의 질문', answer: '이전 응답' });
  const snap = { generation: 'route-reason', revision: 1, cards: [old, board, explore] };
  await f.publish(snap);
  await counts(frame, 3, 3, 1);

  const caption = c => '판단 근거 · ' + c.route_reason;
  const tooltip = c => c.agent + ' · ' + c.route + (c.route_reason ? '\n' + caption(c) : '');
  async function setExpanded(c, want) {
    const node = card(frame, c.id);
    if (await node.evaluate(n => !n.classList.contains('is-collapsed')) !== want) await node.locator('[data-act=toggle]').click();
    await frame.waitForFunction(([id, open]) => document.querySelector('#erouter-scroll .ecard[data-id="' + id + '"]')
      .classList.contains('is-collapsed') !== open, [c.id, want]);
  }
  async function expectCaption(node, c) {
    const line = node.locator(':scope > .route-reason');
    assert.equal(await line.count(), 1, c.id);
    assert.equal(await line.textContent(), caption(c));
    assert.equal(await line.getAttribute('title'), caption(c));
    assert.equal(await node.locator('.route-badge').getAttribute('title'), tooltip(c));
    assert.equal(await line.evaluate(n => n.childElementCount), 0, 'reason must be text, not markup');
  }
  async function expectOneLine(node, c) {
    const line = node.locator(':scope > .route-reason');
    assert.equal(await line.isVisible(), true, c.id);
    const got = await line.evaluate(n => {
      const cs = getComputedStyle(n), r = n.getBoundingClientRect(), p = n.parentElement.getBoundingClientRect();
      return {
        overflow: [cs.overflowX, cs.overflowY], whiteSpace: cs.whiteSpace, textOverflow: cs.textOverflow,
        lines: (n.clientHeight - parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom)) / parseFloat(cs.lineHeight),
        clipped: n.scrollWidth > n.clientWidth,
        inside: r.left >= p.left - 0.5 && r.right <= p.right + 0.5 && r.right <= innerWidth + 0.5,
        parentOverflow: n.parentElement.scrollWidth - n.parentElement.clientWidth,
      };
    });
    const detail = c.id + ' ' + JSON.stringify(got);
    assert.deepEqual([got.overflow, got.whiteSpace, got.textOverflow], [['hidden', 'hidden'], 'nowrap', 'ellipsis'], detail);
    assert.ok(got.lines > 0.8 && got.lines < 1.5, detail);
    assert.equal(got.clipped, true, detail);
    assert.equal(got.inside, true, detail);
    assert.ok(got.parentOverflow <= 1, detail);
  }
  async function expectNone(node, c) {
    assert.equal(await node.count(), 1, c.id);
    assert.equal(await node.locator('.route-reason').count(), 0, c.id);
    assert.equal(await node.locator('.route-badge').getAttribute('title'), tooltip(c));
  }
  const inert = async () => {
    assert.equal(await frame.locator('#erouter-dock img, ' + pop + ' img, .route-reason *').count(), 0);
    assert.equal(await frame.evaluate(() => window.__reasonPwned), undefined);
  };
  const dir = process.env.WS_ROUTER_CAPTURE_DIR;
  const capture = async (name, selector) => {
    if (!dir) return;
    await fs.mkdir(dir, { recursive: true });
    await frame.evaluate(() => document.fonts.ready.then(() => true));
    await page.mouse.move(0, 0);
    await frame.locator(selector).screenshot({ path: path.join(dir, name + '.png'), animations: 'disabled' });
  };

  for (const c of [explore, board]) {
    await setExpanded(c, false);
    await expectCaption(card(frame, c.id), c);
    assert.equal(await card(frame, c.id).locator(':scope > .route-reason').isVisible(), false, 'collapsed card stays one line');
    await setExpanded(c, true);
    await expectOneLine(card(frame, c.id), c);
  }
  await setExpanded(old, true);
  await expectNone(card(frame, old.id), old);
  await inert();
  await capture('route-reason-desktop', '#erouter-dock');

  // Settlement keeps the caption on the running board card.
  Object.assign(board, { status: 'done', answer: '보드 응답' });
  snap.revision++;
  await f.publish(snap);
  await expectCaption(card(frame, board.id), board);

  // History rows show the caption without opening the preview.
  async function history(tag) {
    await frame.locator('#scbadge').click();
    for (const c of [explore, board]) {
      await expectCaption(row(frame, c.id), c);
      assert.equal(await row(frame, c.id).locator('[data-hact=preview]').getAttribute('aria-expanded'), 'false');
      await expectOneLine(row(frame, c.id), c);
    }
    await expectNone(row(frame, old.id), old);
    await inert();
    await capture(tag, pop);
    await page.keyboard.press('Escape');
    assert.equal(await frame.locator(pop).isVisible(), false);
  }
  await history('route-reason-history');

  for (const viewport of [mobile, { width: 340, height: 740 }]) {
    await page.setViewportSize(viewport);
    await frame.waitForFunction(w => innerWidth === w, viewport.width);
    await f.flush();
    for (const c of [explore, board]) {
      await setExpanded(c, true);
      await expectOneLine(card(frame, c.id), c);
    }
    await capture('route-reason-compact-' + viewport.width, '#erouter-dock');
    await history('route-reason-history-compact-' + viewport.width);
  }

  await page.setViewportSize(desktop);
  await frame.waitForFunction(w => innerWidth === w, desktop.width);
  await f.publish({ generation: 'route-reason-clean', revision: 0, cards: [] });
  await counts(frame, 0, 0);
  assert.deepEqual(f.errors, []);
}

async function installToastSpy(frame) {
  await frame.evaluate(() => {
    document.querySelectorAll('#wstoasts .wstoast').forEach(n => n.remove());
    window.__routerToasts = [];
    if (window.WsToast && !window.WsToast.__routerSpied) {
      const orig = window.WsToast.show;
      window.WsToast.show = function (content, opts) {
        window.__routerToasts.push({
          content: String(content),
          kind: opts?.kind || 'info',
          hasOnClick: typeof opts?.onClick === 'function',
          actions: Array.isArray(opts?.actions) ? opts.actions.map(a => String(a.label)) : [],
        });
        return orig.call(this, content, opts);
      };
      window.WsToast.__routerSpied = true;
    }
  });
}

function makeCard(id, status, extra = {}) {
  return {
    id,
    route: 'explore_new',
    agent: 'explore-a01',
    query: '질문 ' + id,
    sent_at: Date.UTC(2026, 11, 17, 2, 0),
    status,
    ...extra,
  };
}

const KO_TIER_TOAST = '사전 라우터가 실패했습니다. 티어 라우팅 설정을 확인해 주세요.';
const KO_GENERAL_TOAST = '사전 라우터가 실패했습니다.';
const KO_TRANSPORT_TOAST = '사이드카 이력을 업데이트할 수 없습니다.';
const KO_TIER_ACTION = '티어 라우팅';

const clearToasts = frame => frame.evaluate(() => {
  document.querySelectorAll('#wstoasts .wstoast').forEach(n => n.remove());
});

async function assertWarnToastDOM(frame, { body, action }) {
  const toast = frame.locator('#wstoasts .wstoast.warn');
  await toast.first().waitFor({ state: 'visible' });
  assert.equal(await toast.count(), 1);
  assert.equal(await toast.locator('.wst-body').textContent(), body);
  if (action) {
    assert.equal(await toast.locator('.wst-act').count(), 1);
    assert.equal(await toast.locator('.wst-act').textContent(), action);
    assert.equal(await toast.getAttribute('role'), 'button');
    assert.equal(await toast.evaluate(el => el.classList.contains('click')), true);
  } else {
    assert.equal(await toast.locator('.wst-acts').count(), 0);
    assert.equal(await toast.locator('.wst-act').count(), 0);
    assert.equal(await toast.getAttribute('role'), null);
    assert.equal(await toast.evaluate(el => el.classList.contains('click')), false);
  }
  return toast;
}

async function failures(f) {
  const { frame } = f;
  await installToastSpy(frame);
  const warns = () => frame.evaluate(() => window.__routerToasts.filter(t => t.kind === 'warn'));
  let errSerial = 0;
  async function failFetch(status) {
    const before = await f.reads();
    await frame.evaluate(code => { window.routerFixture.failStatus = code; }, status);
    // Emit a single event: independent WebSocket frames can straddle animation
    // frames, and router-stack.ts only remembers `fetched = rev` after a
    // successful GET, so a trailing copy can legitimately trigger a retry read.
    await f.emit('router', { rev: 'err/' + ++errSerial });
    await f.flush();
    assert.deepEqual(await f.reads(), [...before, 'livesession']);
  }

  // 1. Stale failures on generation change baseline silently.
  const snap = {
    generation: 'fail-g1',
    revision: 1,
    cards: [makeCard('f-base', 'failed', { answer: 'old failure' })],
    runtime_failure: { id: 'rf-base', reason: 'classifier_acquire_failed' },
  };
  await f.publish(snap);
  assert.deepEqual(await warns(), []);

  // 2. Failed card transition with an already-seen tier marker emits one plain general toast,
  // proving a seen marker cannot misclassify a card failure, and dedups across refreshes/dismissal.
  snap.cards.push(makeCard('f-run', 'running'));
  snap.revision++;
  await f.publish(snap);
  assert.equal((await warns()).length, 0);

  await clearToasts(frame);
  snap.cards[1] = makeCard('f-run', 'failed', { answer: 'worker failed' });
  snap.revision++;
  await f.publish(snap);
  await assertWarnToastDOM(frame, { body: KO_GENERAL_TOAST, action: null });
  assert.equal((await warns()).length, 1);
  assert.deepEqual((await warns())[0], {
    content: KO_GENERAL_TOAST,
    kind: 'warn',
    hasOnClick: false,
    actions: [],
  });

  // Polling refresh with another done card and dismissing the failed card must not re-toast.
  snap.cards.push(makeCard('f-ok', 'done', { answer: 'ok' }));
  snap.revision++;
  await f.publish(snap);
  snap.cards[1].dismissed = true;
  snap.revision++;
  await f.publish(snap);
  assert.equal((await warns()).length, 1);

  // 3. Pre-card markers: verify actual DOM body/actions for BOTH localized variants and same-marker dedup.
  const markerCases = [
    { marker: { id: 'rf-acq', reason: 'classifier_acquire_failed' }, tier: true },
    { marker: { id: 'rf-exec', reason: 'classifier_execute_failed' }, tier: true },
    { marker: { id: 'rf-exp-tier', reason: 'explore_spec_failed', sub_reason: 'tier_resolution' }, tier: true },
    { marker: { id: 'rf-brd-tier', reason: 'board_spec_failed', sub_reason: 'tier_resolution' }, tier: true },
    { marker: { id: 'rf-exp-ceil', reason: 'explore_spec_failed', sub_reason: 'parent_permission_ceiling' }, tier: false },
    { marker: { id: 'rf-exp-legacy', reason: 'explore_spec_failed' }, tier: false },
    { marker: { id: 'rf-brd-legacy', reason: 'board_spec_failed' }, tier: false },
    { marker: { id: 'rf-admit-tr', reason: 'board_admission_failed', sub_reason: 'tier_resolution' }, tier: false },
  ];
  for (const tc of markerCases) {
    const beforeCount = (await warns()).length;
    await clearToasts(frame);
    snap.runtime_failure = tc.marker;
    snap.revision++;
    await f.publish(snap);
    await assertWarnToastDOM(frame, {
      body: tc.tier ? KO_TIER_TOAST : KO_GENERAL_TOAST,
      action: tc.tier ? KO_TIER_ACTION : null,
    });
    const list = await warns();
    assert.equal(list.length, beforeCount + 1, tc.marker.id);
    assert.deepEqual(list.at(-1), {
      content: tc.tier ? KO_TIER_TOAST : KO_GENERAL_TOAST,
      kind: 'warn',
      hasOnClick: tc.tier,
      actions: tc.tier ? [KO_TIER_ACTION] : [],
    });
    // Unchanged marker on next refresh must not re-toast.
    snap.revision++;
    await f.publish(snap);
    assert.equal((await warns()).length, beforeCount + 1, tc.marker.id + ' refresh dedup');
  }

  // 3b. Partial-target markers with a surviving target card (non-tier and tier variants) + same-marker dedup on settlement.
  for (const tc of [
    {
      cardId: 'f-survive-nt',
      marker: { id: 'rf-partial-nt', reason: 'explore_spec_failed', sub_reason: 'parent_permission_ceiling' },
      tier: false,
    },
    {
      cardId: 'f-survive-tier',
      marker: { id: 'rf-partial-tier', reason: 'explore_spec_failed', sub_reason: 'tier_resolution' },
      tier: true,
    },
  ]) {
    const beforeCount = (await warns()).length;
    await clearToasts(frame);
    snap.cards.push(makeCard(tc.cardId, 'running', { route: 'sidecar-direct', agent: 'whiteboard-executor' }));
    snap.runtime_failure = tc.marker;
    snap.revision++;
    await f.publish(snap);
    await card(frame, tc.cardId).waitFor({ state: 'visible' });
    await assertWarnToastDOM(frame, {
      body: tc.tier ? KO_TIER_TOAST : KO_GENERAL_TOAST,
      action: tc.tier ? KO_TIER_ACTION : null,
    });
    assert.equal((await warns()).length, beforeCount + 1, tc.marker.id);
    // Settling the surviving target with the same marker must not re-toast.
    snap.cards[snap.cards.length - 1] = makeCard(tc.cardId, 'done', {
      route: 'sidecar-direct',
      agent: 'whiteboard-executor',
      answer: 'surviving target done',
    });
    snap.revision++;
    await f.publish(snap);
    assert.equal((await warns()).length, beforeCount + 1, tc.marker.id + ' settlement dedup');
  }

  // Pre-admission failure still permits normal Lead delivery without extra failure toasts.
  const countBeforeLead = (await warns()).length;
  await send(f, '사전 분류 실패 후 리드 전달', false);
  assert.equal((await warns()).length, countBeforeLead);

  // 4. Post-card worker launch failure publishes failed card only (no runtime_failure marker) -> plain general toast.
  delete snap.runtime_failure;
  snap.cards.push(makeCard('f-post', 'running'));
  snap.revision++;
  await f.publish(snap);
  assert.equal((await warns()).length, countBeforeLead);
  await clearToasts(frame);
  snap.cards[snap.cards.length - 1] = makeCard('f-post', 'failed', { answer: 'post-card launch failed' });
  snap.revision++;
  await f.publish(snap);
  await assertWarnToastDOM(frame, { body: KO_GENERAL_TOAST, action: null });
  assert.equal((await warns()).length, countBeforeLead + 1);
  assert.deepEqual((await warns()).at(-1), {
    content: KO_GENERAL_TOAST,
    kind: 'warn',
    hasOnClick: false,
    actions: [],
  });

  // 5. Normal skips / cancelled (interrupted) / done cards emit no warning toast.
  snap.cards.push(
    makeCard('f-int', 'interrupted', { answer: 'cancelled' }),
    makeCard('f-done2', 'done', { answer: 'done' }),
  );
  snap.revision++;
  await f.publish(snap);
  assert.equal((await warns()).length, countBeforeLead + 1);

  // 6. Reconnect with changed rev in same generation rebaselines silently; next new tier failure toasts.
  await f.reconnect();
  snap.cards.push(makeCard('f-reconn', 'failed', { answer: 'during disconnect' }));
  snap.runtime_failure = { id: 'rf-reconn', reason: 'board_spec_failed', sub_reason: 'tier_resolution' };
  snap.revision++;
  await f.publish(snap);
  assert.equal((await warns()).length, countBeforeLead + 1, 'reconnect must baseline silently');

  await clearToasts(frame);
  snap.runtime_failure = { id: 'rf-after-reconn', reason: 'classifier_execute_failed' };
  snap.revision++;
  await f.publish(snap);
  await assertWarnToastDOM(frame, { body: KO_TIER_TOAST, action: KO_TIER_ACTION });
  assert.equal((await warns()).length, countBeforeLead + 2);

  // Generation change rebaselines silently.
  const g2 = {
    generation: 'fail-g2',
    revision: 1,
    cards: [makeCard('f-g2', 'failed', { answer: 'old gen2' })],
    runtime_failure: { id: 'rf-g2', reason: 'classifier_acquire_failed' },
  };
  await f.publish(g2);
  assert.equal((await warns()).length, countBeforeLead + 2);

  // 7. Transport status error window: single plain toast (no Tier routing action) across retries/reconnects, resets after recovery.
  await clearToasts(frame);
  await failFetch(500);
  await assertWarnToastDOM(frame, { body: KO_TRANSPORT_TOAST, action: null });
  const afterErr = await warns();
  assert.equal(afterErr.length, countBeforeLead + 3);
  assert.deepEqual(afterErr.at(-1), {
    content: KO_TRANSPORT_TOAST,
    kind: 'warn',
    hasOnClick: false,
    actions: [],
  });
  await failFetch(503);
  assert.equal((await warns()).length, countBeforeLead + 3, 'repeat error in window must dedup');
  await f.reconnect();
  await failFetch(502);
  assert.equal((await warns()).length, countBeforeLead + 3, 'reconnect inside error window must not repeat');

  await frame.evaluate(() => { window.routerFixture.failStatus = 0; });
  g2.cards.push(makeCard('f-outage', 'failed', { answer: 'during outage' }));
  g2.runtime_failure = { id: 'rf-outage', reason: 'classifier_acquire_failed' };
  g2.revision++;
  await f.publish(g2);
  assert.equal((await warns()).length, countBeforeLead + 3, 'recovery after reconnect baselines silently');

  await clearToasts(frame);
  await failFetch(500);
  await assertWarnToastDOM(frame, { body: KO_TRANSPORT_TOAST, action: null });
  assert.equal((await warns()).length, countBeforeLead + 4, 'fresh error window after recovery toasts once');
  assert.deepEqual((await warns()).at(-1), {
    content: KO_TRANSPORT_TOAST,
    kind: 'warn',
    hasOnClick: false,
    actions: [],
  });

  await frame.evaluate(() => { window.routerFixture.failStatus = 0; });
  await f.publish({ generation: 'fail-clean', revision: 0, cards: [] });
  await clearToasts(frame);
}

async function shellNavigationAndReload(browser) {
  const page = await browser.newPage({ viewport: desktop, locale: 'ko-KR', timezoneId: 'Asia/Seoul',
    colorScheme: 'dark', reducedMotion: 'reduce' });
  applyDefaultTimeouts(page);
  const errors = [], sockets = [];
  page.on('pageerror', err => errors.push(err.message));
  await page.context().addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
  await page.addInitScript(installTransport);
  await page.routeWebSocket(/\/s\/livesession\/events\?/, socket => {
    const stream = { socket, pongs: 0 };
    socket.onMessage(raw => { if (JSON.parse(raw).event === 'pong') stream.pongs++; });
    sockets.push(stream);
  });

  async function waitSessionReady(minSockets) {
    await page.locator('iframe.sframe.on').waitFor({ state: 'attached' });
    const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await frame.waitForFunction(() => window.WsSessionState?.().draftLoaded && typeof window.WsRouterStack?.mount === 'function');
    await waitUntil('real shell session stream opened', () => sockets.length >= minSockets);
    const flush = () => frame.evaluate(() => new Promise(resolve => window.wsLayoutScheduler.writePhase(() => resolve())));
    async function emit(event, data) {
      const s = sockets.at(-1);
      const before = s.pongs;
      s.socket.send(JSON.stringify({ event, data }));
      s.socket.send('{"event":"ping","data":{}}');
      await waitUntil('shell ' + event + ' processed', () => s.pongs > before);
      await flush();
    }
    let rev = 0;
    async function publish(snapshot) {
      const before = await frame.evaluate(() => window.routerFixture.reads.length);
      await frame.evaluate(s => { window.routerFixture.snapshot = s; }, snapshot);
      await emit('router', { rev: 'shell-' + minSockets + '-' + ++rev });
      await frame.waitForFunction(n => window.routerFixture.reads.length > n, before);
      await flush();
    }
    return { frame, flush, publish };
  }

  async function assertTierRoutingModalOpened() {
    const dlg = page.locator('#workflow-settings[open]');
    await dlg.waitFor({ state: 'visible' });
    const iframe = page.locator('#workflow-settings-card > iframe');
    await iframe.waitFor({ state: 'visible' });
    const settingsFrame = await (await iframe.elementHandle()).contentFrame();
    await settingsFrame.locator('[data-settings-section="tier_routing"][aria-current="true"]').waitFor({ state: 'visible' });
    const parsed = new URL(settingsFrame.url());
    assert.equal(parsed.pathname, '/settings');
    assert.equal(parsed.searchParams.get('section'), 'tier_routing');
    assert.equal(parsed.searchParams.get('modal'), '1');
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => !document.querySelector('#workflow-settings')?.hasAttribute('open'));
  }

  try {
    await page.goto(base + '/s/livesession');
    const first = await waitSessionReady(1);
    await installToastSpy(first.frame);

    // Baseline clean snapshot, then emit fresh tier spec failure and click action button to open settings modal.
    await first.publish({ generation: 'shell-g1', revision: 1, cards: [] });
    await first.publish({
      generation: 'shell-g1',
      revision: 2,
      cards: [],
      runtime_failure: { id: 'shell-rf-1', reason: 'explore_spec_failed', sub_reason: 'tier_resolution' },
    });
    const tierActToast = await assertWarnToastDOM(first.frame, { body: KO_TIER_TOAST, action: KO_TIER_ACTION });
    await tierActToast.locator('.wst-act').click();
    await assertTierRoutingModalOpened();

    // Emit failed card transition with already-seen tier marker: must render general toast with no action/click.
    await first.publish({
      generation: 'shell-g1',
      revision: 3,
      cards: [makeCard('shell-c1', 'running')],
      runtime_failure: { id: 'shell-rf-1', reason: 'explore_spec_failed', sub_reason: 'tier_resolution' },
    });
    const cardOnlySnap = {
      generation: 'shell-g1',
      revision: 4,
      cards: [makeCard('shell-c1', 'failed', { answer: 'shell launch fail' })],
      runtime_failure: { id: 'shell-rf-1', reason: 'explore_spec_failed', sub_reason: 'tier_resolution' },
    };
    await clearToasts(first.frame);
    await first.publish(cardOnlySnap);
    const generalToast = await assertWarnToastDOM(first.frame, { body: KO_GENERAL_TOAST, action: null });
    await generalToast.locator('.wst-body').click();
    await first.flush();
    await page.evaluate(() => new Promise(resolve => {
      const ch = new MessageChannel();
      ch.port1.onmessage = () => resolve();
      ch.port2.postMessage(null);
    }));
    assert.equal(await page.locator('#workflow-settings[open]').count(), 0, 'non-tier toast click must not open settings');
    await clearToasts(first.frame);

    // Emit fresh classifier failure and click toast body to navigate through real shell.
    const failedSnap = {
      ...cardOnlySnap,
      revision: 5,
      runtime_failure: { id: 'shell-rf-2', reason: 'classifier_execute_failed' },
    };
    await first.publish(failedSnap);
    const bodyClickToast = await assertWarnToastDOM(first.frame, { body: KO_TIER_TOAST, action: KO_TIER_ACTION });
    await bodyClickToast.locator('.wst-body').click();
    await assertTierRoutingModalOpened();

    // Real page reload silences stale failed card and stale tier runtime_failure marker.
    const countBeforeReload = sockets.length;
    await page.reload();
    const reloaded = await waitSessionReady(countBeforeReload + 1);
    await installToastSpy(reloaded.frame);
    await reloaded.publish(failedSnap);
    await counts(reloaded.frame, 1, 1);
    assert.deepEqual(await reloaded.frame.evaluate(() => window.__routerToasts.filter(t => t.kind === 'warn')), []);

    // A genuinely new tier failure after reload still renders actionable toast and navigates on click.
    await reloaded.publish({
      ...failedSnap,
      revision: 6,
      runtime_failure: { id: 'shell-rf-3', reason: 'classifier_acquire_failed' },
    });
    const postReloadToast = await assertWarnToastDOM(reloaded.frame, { body: KO_TIER_TOAST, action: KO_TIER_ACTION });
    assert.equal(await reloaded.frame.evaluate(() => window.__routerToasts.filter(t => t.kind === 'warn').length), 1);
    await postReloadToast.locator('.wst-act').click();
    await assertTierRoutingModalOpened();
    assert.deepEqual(errors, []);
  } finally {
    await page.close();
  }
}

async function diagnosticsBrowser(browser) {
  // 1. Compact iframe (?frame=1&compact=1): no router dock, header omitted, compact_no_dock counted.
  const compactPage = await browser.newPage({ viewport: desktop, locale: 'ko-KR', timezoneId: 'Asia/Seoul',
    colorScheme: 'dark', reducedMotion: 'reduce' });
  applyDefaultTimeouts(compactPage);
  const compactErrors = [];
  compactPage.on('pageerror', err => compactErrors.push(err.message));
  try {
    await compactPage.context().addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
    await compactPage.addInitScript(installTransport);
    await compactPage.routeWebSocket(/\/s\/livesession\/events\?/, socket => {
      socket.onMessage(() => {});
    });
    await compactPage.route('**/__router_compact', route => route.fulfill({ contentType: 'text/html',
      body: '<!doctype html><style>iframe{position:fixed;inset:0;width:100%;height:100%;border:0}</style>' +
        '<iframe src="/s/livesession?frame=1&compact=1"></iframe>' }));
    await compactPage.goto(base + '/__router_compact');
    const cframe = await (await compactPage.locator('iframe').elementHandle()).contentFrame();
    await cframe.waitForFunction(() => window.WsSessionState?.().draftLoaded);
    assert.equal(await cframe.evaluate(() => document.documentElement.hasAttribute('data-compact')), true);
    assert.equal(await cframe.evaluate(() => document.getElementById('erouter-dock')), null);
    assert.equal(await cframe.evaluate(() => typeof window.WsRouterDiagnostics?.snapshot), 'function');
    await cframe.evaluate(() => { window.routerFixture.receipt = { id: '20261217T000000.000000101Z-00000101' }; });
    await editor(cframe).fill('컴팩트 프레임 메시지');
    await editor(cframe).press('Control+Enter');
    await cframe.waitForFunction(() => window.routerFixture.sends.length === 1);
    assert.equal(await cframe.evaluate(() => window.routerFixture.sends[0].header), null);
    assert.deepEqual(await cframe.evaluate(() => window.WsRouterDiagnostics.snapshot()), {
      sent: 0,
      skips: {
        compact_no_dock: 1,
        assets_skewed: 0,
        not_live: 0,
        router_unavailable: 0,
        file_send: 0,
        direct_send: 0,
      },
    });
    assert.deepEqual(compactErrors, []);
  } finally {
    await compactPage.close();
  }

  // 2. Attachments now reach the pre-router; direct_send, router_unavailable and not_live still skip.
  const df = await openFixture(browser);
  try {
    const { frame } = df;
    await setPreRouterEnabled(frame, true);
    await frame.evaluate(() => { window.routerFixture.receipt = { id: '20261217T000000.000000201Z-00000201' }; });

    // Binary file attachment outbox send -> routed with the header (sent).
    await frame.locator('#cfile').setInputFiles({
      name: 'sample.bin',
      mimeType: 'application/octet-stream',
      buffer: Buffer.from([0x00, 0xff, 0x01, 0x02]),
    });
    await frame.waitForFunction(() => document.querySelector('#ctext')?.value.includes('[File #1]'));
    await editor(frame).focus();
    await editor(frame).press('End');
    await editor(frame).type(' 바이너리 첨부 전송');
    await editor(frame).press('Control+Enter');
    await frame.waitForFunction(() => window.routerFixture.sends.length === 1);
    const fileSend = (await df.sends())[0];
    assert.equal(fileSend.header, '1');
    assert.ok(Array.isArray(fileSend.body.files) && fileSend.body.files.length === 1, JSON.stringify(fileSend.body));

    // Direct command send via user-command agent request -> direct_send, header omitted.
    await frame.locator('#ucmdbadge').click();
    await frame.locator('.ucmd-add-btn[aria-expanded]').click();
    await frame.locator('.ucmd-agent-ta').fill('테스트 명령 등록 요청');
    await frame.locator('.ucmd-btn-primary[data-act="send"]').click();
    await frame.waitForFunction(() => window.routerFixture.sends.length === 2);
    assert.equal((await df.sends())[1].header, null);

    // Non-compact live frame with router unavailable (detached dock) -> router_unavailable.
    await frame.evaluate(() => { document.getElementById('erouter-dock')?.remove(); });
    await editor(frame).fill('도크 분리 상태 전송');
    await editor(frame).press('Control+Enter');
    await frame.waitForFunction(() => window.routerFixture.sends.length === 3);
    assert.equal((await df.sends())[2].header, null);

    // Non-live mode transition while holding draft -> not_live.
    await editor(frame).fill('비라이브 모드 전송');
    await df.emit('region', { name: 'mode', hash: 'm-nonlive', html: 'history' });
    await editor(frame).press('Control+Enter');
    await frame.waitForFunction(() => window.routerFixture.sends.length === 4);
    assert.equal((await df.sends())[3].header, null);

    assert.deepEqual(await frame.evaluate(() => window.WsRouterDiagnostics.snapshot()), {
      sent: 1,
      skips: {
        compact_no_dock: 0,
        assets_skewed: 0,
        not_live: 1,
        router_unavailable: 1,
        file_send: 0,
        direct_send: 1,
      },
    });
    assert.deepEqual(df.errors, []);
  } finally {
    await df.page.close();
  }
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
    await escalationBadges(f);
    await autoDismiss(f);
    await routeReasons(f);
    await failures(f);
    await switchAndRestart(f, { ...items.a, dismissed: false });
    assert.deepEqual(f.errors, []);
    await f.page.close();
    await shellNavigationAndReload(browser);
    await diagnosticsBrowser(browser);
    await require('./router-card-view.browser.cjs')(browser, { openFixture, editor, cardSelector });
    console.log('Router stack passed on the bundled dashboard at desktop and mobile widths');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
