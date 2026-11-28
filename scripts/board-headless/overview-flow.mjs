export function createOverviewFlow({ overviewReady, setOverviewFace, ovEnter, ovExit, ovDone, ovAt, checkFold, checkRestore, capture, qa, assert, log, sleep, waitQuiet, waitFor, locationRid, IN_PAGE, OVERVIEW_PAGE }) {
async function scenarioOverview(ctx) {
  const { page, tab, kind } = await overviewReady(ctx);
  await setOverviewFace(page, ctx.args['face-width']);
  // Capture shell bridge messages, including unexpected Esc forwarding.
  await tab.evaluate(() => { window.__ovMessages = []; addEventListener('message', (e) => { if (e.data && e.data.wsShell) __ovMessages.push(e.data); }); });
  await tab.emulateMedia({ reducedMotion: 'reduce' });
  const selected = ctx.args.case;
  assert(!selected || ['recap', 'anchors', 'rail', 'picker', 'actions', 'palette', 'controls', 'reload'].includes(selected), 'unknown overview --case');
  if (selected) log('focused overview case: ' + selected + ' (other checkpoints not run)');
  if (selected === 'recap') {
    await ovEnter(page);
    await checkFold(page);
    await capture(ctx, tab, kind + '-recap-overview', await page.evaluate(() => __bh.ovFold()));
    await ovExit(page);
    return;
  }
  if (!selected || selected === 'anchors' || selected === 'rail') {
  if (selected !== 'rail') {
  await page.evaluate(() => { __bh.hints = 0; const show = WsToast.show; WsToast.show = function (text, ...args) { if (text === wsT('js.board.overview.hint')) __bh.hints++; return show.call(this, text, ...args); }; });
  for (const where of ['middle', 'bottom']) {
    const before = await ovAt(page, where);
    qa(before.key && before.y < before.top, where + ' entry has a partly-visible negative-offset anchor', before);
    await ovEnter(page);
    const folded = await page.evaluate(() => __bh.ovState());
    const display = await page.evaluate((key) => {
      const n = __bh.ovFind(key), s = __bh.ovScroller(n), v = __bh.ovViewport(s);
      return { top: v.top, pad: parseFloat(getComputedStyle(s).scrollPaddingTop) || 0, head: __bh.ovHeadState(n),
        saved: JSON.parse(sessionStorage.getItem('ws.dashboard.overview.' + document.documentElement.dataset.rid)) };
    }, before.key);
    const shown = display.top + Math.max(before.y - before.top, display.pad);
    qa(folded.here === before.key && Math.abs(folded.hereY - shown) <= 1 && Math.abs(folded.width - before.width) <= 1 &&
      Math.abs(display.saved.offset - (before.y - before.top)) <= 1 && display.head.ownsCenter && display.head.exposed,
      where + ' folded anchor clears the face while retaining original return offset and board width', { before, folded, display, shown });
    // Test the sibling performance rule while folded, independently of
    // scroll restoration: do not change the unfolded board's intrinsic
    // sizes between recording an anchor and entering overview.
    await page.evaluate(() => { __bh.ovItems().filter((n) => n.matches('section.topic')).forEach((n) => { n.dataset.bhCv = n.style.contentVisibility; n.style.contentVisibility = 'auto'; }); });
    await checkFold(page);
    await page.evaluate(() => { __bh.ovItems().filter((n) => n.matches('section.topic')).forEach((n) => { n.style.contentVisibility = n.dataset.bhCv; delete n.dataset.bhCv; }); });
    await capture(ctx, tab, kind + '-' + where + '-overview');
    await tab.keyboard.press('Escape'); await checkRestore(page, before, where + ' Escape');
  }
  qa(await page.evaluate(() => __bh.hints === 1), 'entry hint appears once in this tab, not on second entry');
  const top = await ovAt(page, 'top');
  await ovEnter(page);
  qa(await page.evaluate(() => !document.querySelector('.overview-here')), 'toolbar-visible entry has no here anchor');
  // Actual toolbar action; unlike locator.click on an offscreen toolbar,
  // this does not silently scroll the board and invalidate an anchor test.
  await page.click('.board-overview'); await checkRestore(page, top, 'Overview button');
  qa(Math.abs((await page.evaluate(() => __bh.ovState())).toolbar.top - top.toolbar.top) <= 1, 'no-anchor exit preserves toolbar screen y');
  }
  const outsides = selected === 'rail' ? ['shell-rail'] : kind === 'adapter' ? ['composer', 'shell-header'] : ['shell-header'];
  if (!selected) outsides.push('shell-rail');
  for (const outside of outsides) {
    const before = await ovAt(page, 'middle');
    if (outside === 'shell-rail') { await tab.evaluate(() => document.querySelector('#railbtn').click()); await sleep(300); }
    await ovEnter(page); await sleep(300);
    await page.evaluate(() => { __bh.outsideFired = 0; document.querySelector('#ctext')?.addEventListener('click', () => __bh.outsideFired++); });
    const urls = tab.frames().map((f) => f.url()), requests = [];
    const onRequest = (r) => { if (r.method() !== 'GET') requests.push(r.url()); };
    tab.on('request', onRequest);
    const focus = await page.evaluate(() => __bh.ovId(document.activeElement));
    if (outside === 'composer') {
      const r = await page.locator('#ctext').boundingBox(); assert(r, 'composer must be visible for physical outside click');
      await tab.mouse.click(r.x + 5, r.y + r.height / 2);
    } else if (outside === 'shell-rail') {
      const rail = tab.locator('#rail a[href]').first(), r = await rail.boundingBox();
      assert(r && r.x >= 0, 'scenario needs an open shell rail row');
      qa(await tab.evaluate(() => getComputedStyle(document.querySelector('#rail')).pointerEvents === 'none'), 'dim shell rail passes pointer events through to frame');
      await tab.mouse.click(r.x + r.width / 2, r.y + r.height / 2);
    } else {
      const r = await tab.locator('.dwrap > .top').boundingBox(); assert(r, 'scenario needs the iframe shell header');
      await tab.mouse.click(r.x + r.width - 5, r.y + r.height / 2);
    }
    await checkRestore(page, before, outside + ' outside click');
    tab.off('request', onRequest);
    qa(!requests.length && JSON.stringify(urls) === JSON.stringify(tab.frames().map((f) => f.url())) && await page.evaluate(() => !__bh.outsideFired && document.activeElement.id !== 'ctext'), outside + ' click is swallowed (no activation, navigation, POST or composer focus)', { requests, focus });
    if (outside === 'shell-rail') await tab.evaluate(() => { if (document.documentElement.classList.contains('rail-open')) document.querySelector('#railbtn').click(); });
  }
  }
  if (!selected || selected === 'picker') {
  // Roving focus and Enter use the stack's own DOM order (toolbar excluded).
  await ovAt(page, 'middle'); await ovEnter(page);
  qa(await page.evaluate(() => {
    const n = document.querySelector('.overview-here .tbar'), r = n.getBoundingClientRect(), before = __bh.ovState().order;
    n.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, isPrimary: true, button: 0, pointerId: 42, pointerType: 'mouse', clientX: r.left + 50, clientY: r.top + 10 }));
    document.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, isPrimary: true, pointerId: 42, clientX: r.left + 100, clientY: r.top + 80 }));
    const dragging = WsCards.dragging();
    document.dispatchEvent(new PointerEvent('pointerup', { bubbles: true, isPrimary: true, pointerId: 42 }));
    return !dragging && JSON.stringify(before) === JSON.stringify(__bh.ovState().order);
  }), 'overview prevents drag start and preserves stack order');
  const roving = await page.evaluate(() => { const a = __bh.ovItems().filter((n) => __bh.board_().contains(n)), i = a.indexOf(document.activeElement); return { first: __bh.ovId(a[i]), next: __bh.ovId(a[i + 1]), third: __bh.ovId(a[i + 2]) }; });
  assert(roving.third, 'fixture needs two stack items after anchor');
  await tab.keyboard.press('ArrowDown'); qa(await page.evaluate((k) => __bh.ovId(document.activeElement) === k, roving.next), 'ArrowDown roves to next stack item');
  await tab.keyboard.press('ArrowUp'); qa(await page.evaluate((k) => __bh.ovId(document.activeElement) === k, roving.first), 'ArrowUp roves back to anchor');
  await tab.keyboard.press('ArrowDown'); await tab.keyboard.press('ArrowDown'); await tab.keyboard.press('Enter'); await ovDone(page, false);
  qa(await page.evaluate((k) => { const n = __bh.ovFind(k); return n.classList.contains('overview-flash') && Math.abs(__bh.ovLandingError(n)) <= 1 && getComputedStyle(n).animationName === 'none' && parseFloat(getComputedStyle(n).outlineWidth) >= 2; }, roving.third), 'Enter on third roving item lands top with static reduced-motion flash');
  await sleep(1250); qa(await page.evaluate((k) => !__bh.ovFind(k).classList.contains('overview-flash'), roving.third), 'static landing cue removed after 1.2s');
  // Clicking a faded head control must pick, not invoke its own action.
  await ovAt(page, 'middle'); await ovEnter(page);
  const pick = await page.evaluate(() => { const n = document.querySelector('.overview-here'); const key = __bh.ovId(n); n.querySelector('.tpin').click(); return key; });
  await ovDone(page, false);
  qa(await page.evaluate((k) => { const n = __bh.ovFind(k); return !n.hasAttribute('data-pinned') && n.classList.contains('overview-flash') && Math.abs(__bh.ovLandingError(n)) <= 1; }, pick), 'head-control click picks/lands/flashes topic rather than pinning it');
  // Card header-only folding and landing use a real Card with inert body.
  await ovAt(page, 'top'); await ovEnter(page);
  await page.evaluate(() => __bh.board_().querySelector('.bcard').click()); await ovDone(page, false);
  qa(await page.evaluate(() => { const n = document.querySelector('.bcard.overview-flash'); return n && Math.abs(__bh.ovLandingError(n)) <= 1; }), 'card click lands top and flashes like a topic');
  // Inject through socket onmessage, not a DOM append or direct morph call.
  await ovAt(page, 'middle'); await ovEnter(page);
  const heldBefore = await page.evaluate(() => ({ order: __bh.ovState().order, hash: __bh.board_().dataset.h, count: document.querySelector('.board-count').textContent }));
  const held = await page.evaluate(() => __bh.update([], [{ from: __bh.topics()[0].dataset.topic, name: 'BHHELD' }], { held: true }));
  qa(await page.evaluate((b) => __bh.board_().dataset.h === b.hash && JSON.stringify(__bh.ovState().order) === JSON.stringify(b.order) && !__bh.section('BHHELD'), heldBefore), 'injected board update changes nothing during overview');
  await ovExit(page);
  qa(await page.evaluate((h) => __bh.board_().dataset.h === h && !!__bh.section('BHHELD'), held.hash), 'held update lands after exit');
  await waitQuiet(page);
  qa(await page.evaluate((s) => document.querySelector('.board-count').textContent !== s, heldBefore.count), 'toolbar count updates on released swap');
  }
  if (!selected || selected === 'actions' || selected === 'palette') {
  // Palette stays over overview until a board pick. Both key variants must
  // route through WsOverview, not a raw scroll into folded content.
  for (const keep of [false, true]) {
    await ovAt(page, 'top'); await ovEnter(page);
    if (selected === 'palette') await tab.keyboard.press('Control+k'); else await page.click('.board-search');
    await page.waitForFunction(() => document.querySelector('#tkqpop').open, null, { timeout: 3000 });
    qa(await page.evaluate(() => WsOverview.active()), 'Search keeps overview open');
    // This palette clears a nonempty query on the first Escape; test the
    // top-layer close with an empty query, not against that separate rule.
    await page.fill('#tkqin', '');
    await tab.keyboard.press('Escape');
    qa(await page.evaluate(() => !document.querySelector('#tkqpop').open && WsOverview.active()), 'Escape closes only palette');
    // Let the native dialog close event finish before another user opens it.
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
    if (selected === 'palette') await tab.keyboard.press('Control+k'); else await page.click('.board-search');
    await page.waitForFunction(() => document.querySelector('#tkqpop').open, null, { timeout: 3000 });
    await page.fill('#tkqin', 'T09');
    await page.waitForFunction(() => document.querySelector('#tkqpop [data-qs="board"][role="option"]'));
    await tab.keyboard.press('Alt+Digit1');
    await tab.keyboard.press(keep ? 'Control+Enter' : 'Enter'); await ovDone(page, false);
    // The frame reporter can deliver a restored height after exit returns.
    // Give the shared keep writer its next frame, within the flash window.
    await page.waitForFunction(() => Math.abs(__bh.ovLandingError(__bh.section('T09'))) <= 1, null, { polling: 'raf', timeout: 1000 }).catch(() => {});
    const r = await page.evaluate(() => { const n = __bh.section('T09'); return { palette: document.querySelector('#tkqpop').open, flash: n.classList.contains('overview-flash'), dy: __bh.ovLandingError(n) }; });
    qa(r.palette === keep && r.flash && Math.abs(r.dy) <= 1, (keep ? 'Ctrl+Enter' : 'Enter') + ' palette board pick exits/lands/flashes with correct palette lifetime', r);
    if (keep) { await page.fill('#tkqin', ''); await tab.keyboard.press('Escape'); }
  }
  }
  if (!selected || selected === 'actions' || selected === 'controls' || selected === 'palette') {
  await ovAt(page, 'top'); await ovEnter(page);
  await page.click('.tnew'); await tab.keyboard.press('Escape');
  qa(await page.evaluate(() => document.querySelector('.tpop').hidden && WsOverview.active()), 'Escape closes only terminal popover');
  await ovExit(page);
  await sleep(50);
  const messages = await tab.evaluate(() => __ovMessages);
  qa(messages.some((m) => m.wsShell === 'layout' && Math.abs(m.dim - .72) < .001) && messages.some((m) => m.wsShell === 'layout' && m.dim === 0) && !messages.some((m) => m.wsShell === 'key' && m.key === 'esc'), 'shell receives dim .72 / 0 and no forwarded Escape', messages);
  if (selected !== 'palette') {
    await ovAt(page, 'top');
    await page.evaluate(() => WsCards.list()[0].maxBtn.click());
    qa(await page.evaluate(() => { WsOverview.toggle(); return !WsOverview.holding() && !!document.querySelector('.bcard[data-max]'); }), 'overview entry is blocked while a card is maximized');
    await page.evaluate(() => WsCards.list()[0].minBtn.click());
    let postState = null;
    await tab.route('**/terminals', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      postState = await page.evaluate(() => ({ active: WsOverview.active(), held: WsOverview.holding() }));
      await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify({ id: 'bh-overview-terminal', cwd: '/tmp', state: 'exited' }) });
    });
    await ovAt(page, 'top'); await ovEnter(page); await page.click('.tnew'); await page.click('.topts .topt:first-child');
    await page.waitForFunction(() => WsCards.list('terminal').some((c) => c.data.tid === 'bh-overview-terminal'));
    qa(postState && !postState.active && !postState.held && await page.evaluate(() => __bh.board_().querySelector(':scope > .bcard, :scope > section.topic').dataset.kind === 'terminal'), 'terminal folder pick exits fully before POST/card creation (browser-local fixture)', postState);
    await ovAt(page, 'top'); await ovEnter(page);
    await tab.keyboard.press('Control+Backquote'); await ovDone(page, false); await sleep(50);
    qa(await tab.evaluate(() => __ovMessages.some((m) => m.wsShell === 'key' && m.key === 'rail')), 'rail hotkey exits overview before forwarding rail action');
    await tab.evaluate(() => { if (document.documentElement.classList.contains('rail-open')) document.querySelector('#railbtn').click(); });
  }
  if (kind === 'adapter') {
    await ovAt(page, 'top'); await ovEnter(page); await page.click('.board-files'); await ovDone(page, false);
    qa(await page.evaluate(() => document.querySelector('.fpane').getClientRects().length && document.activeElement.closest('.fpane') && document.activeElement.matches('input')), 'Files exits overview then reveals Files and focuses filter');
    if (await page.locator('#tabbar').isVisible()) await page.click('#tabbar [data-tab="board"]');
  }
  }
  if (!selected || selected === 'reload') {
  // Restore a genuine server anchor, not the injected BHHELD topic that a
  // reload intentionally discards. Storage is per rid and session-only.
  await page.evaluate(() => { const s = __bh.scroller(), n = __bh.section('T10'); s.scrollTop += n.getBoundingClientRect().top - __bh.viewTop(s) + 36; });
  await waitQuiet(page);
  const beforeReload = await page.evaluate(() => __bh.ovState()); await ovEnter(page);
  const saved = await page.evaluate(() => Object.entries(sessionStorage).filter(([k]) => k.startsWith('ws.dashboard.overview.')));
  qa(saved.some(([k, v]) => k.endsWith(locationRid(ctx.args.url)) && JSON.parse(v).on), 'overview persists in per-session sessionStorage', saved);
  await tab.reload({ waitUntil: 'load' });
  const reloadPage = tab.frames().find((f) => /[?&]frame=1/.test(f.url())) || tab;
  await reloadPage.evaluate(IN_PAGE); await reloadPage.evaluate(OVERVIEW_PAGE);
  await reloadPage.waitForFunction(() => WsOverview.active());
  qa(await reloadPage.evaluate(() => !document.querySelector('[data-overview-motion],.overview-ghost')), 'reload opens folded without motion');
  await reloadPage.evaluate(() => WsOverview.exit()); await ovDone(reloadPage, false);
  await waitQuiet(reloadPage);
  // The injected extra topic changes absolute scrollTop across reload; the
  // actual contract is the stored anchor offset, not stale pixel scroll.
  const reloaded = await reloadPage.evaluate((k) => { const n = __bh.ovFind(k); return n && n.getBoundingClientRect().top - __bh.viewTop(__bh.scroller()); }, beforeReload.key);
  qa(Math.abs(reloaded - (beforeReload.y - beforeReload.top)) <= 1, 'reload exit restores stored anchor offset within 1px', { reloaded, before: beforeReload.y - beforeReload.top });
  await capture(ctx, tab, kind + '-reload-exit');
  if (ctx.args['other-url']) {
    await ovAt(reloadPage, 'top'); await ovEnter(reloadPage);
    const other = new URL(ctx.args['other-url']); other.searchParams.set('frame', '1');
    assert(other.origin === new URL(ctx.args.url).origin && locationRid(other.href) !== locationRid(ctx.args.url), '--other-url must be another session on the same isolated daemon');
    await tab.evaluate((src) => { const f = document.createElement('iframe'); f.id = 'bh-other'; f.src = src; f.style.cssText = 'position:fixed;inset:0;width:100%;height:100%;z-index:-1'; document.body.appendChild(f); }, other.href);
    const second = await waitFor(() => tab.frames().find((f) => f.url() === other.href), 5000, 'second session document');
    await second.waitForLoadState('load');
    qa(await second.evaluate(() => !WsOverview.active()), 'second session does not inherit first session overview state');
    await second.evaluate(() => {
      document.querySelector('#tabbar [data-tab="board"]')?.click();
      window.__otherHints = 0; const show = WsToast.show;
      WsToast.show = function (text, ...args) { if (text === wsT('js.board.overview.hint')) __otherHints++; return show.call(this, text, ...args); };
      WsOverview.toggle();
    });
    await second.waitForFunction(() => WsOverview.active());
    qa(await second.evaluate(() => !window.__otherHints), 'entry hint does not repeat in second session frame in same tab');
    await ovExit(reloadPage);
    qa(await second.evaluate(() => WsOverview.active()), 'exiting first session leaves second session overview open');
    await second.evaluate(() => WsOverview.exit());
    await tab.evaluate(() => document.querySelector('#bh-other').remove());
  } else log('SKIP second session frame: use --other-url for same-tab isolation and shared hint checks');
  log('SKIP deferred reorder-hold release: only Phase 1 is present; no release scheduler exists');
  log('SKIP real terminal PTY lifecycle and private cards.js maximize() call during overview (not exported); UI max entry guard is in controls case');
  await ovAt(reloadPage, 'top'); await ovEnter(reloadPage); await sleep(300);
  const darkroom = await reloadPage.evaluate(() => ({ drawer: document.querySelector('#drawer') && getComputedStyle(document.querySelector('#drawer')).filter, composer: document.querySelector('.composer') && getComputedStyle(document.querySelector('.composer')).filter }));
  log('LOOK diagnostic (owner owns known #drawer omission): ' + JSON.stringify(darkroom));
  await ovExit(reloadPage);
  }
}

function overviewEase(p) {
  let lo = 0, hi = 1, t = p;
  for (let i = 0; i < 24; i++) { t = (lo + hi) / 2; const x = .6 * t * (1 - t) + t * t * t; if (x < p) lo = t; else hi = t; }
  return p <= 0 ? 0 : p >= 1 ? 1 : 2.4 * t * (1 - t) ** 2 + 3 * t * t * (1 - t) + t ** 3;
}
function validateMotion(run, entering, anchorY) {
  const samples = run.samples, initial = samples[0], last = samples.at(-1);
  assert(!run.timeout, 'overview motion never completed');
  qa(run.clockObserved, 'sampler observes the real motion clock without changing timestamps');
  const animated = initial.rows.filter((r) => r.motion);
  qa(animated.length > 0, 'motion starts near-viewport rows synchronously');
  qa(run.clicks === 0, 'clicks during motion are swallowed');
  const end = samples.find((s) => !s.rows.some((r) => r.motion));
  const gaps = samples.slice(1).map((s, i) => s.t - samples[i].t).sort((a, b) => a - b), frame = gaps[Math.floor(gaps.length / 2)];
  qa(end.t >= 240 - frame - 2 && end.t <= 240 + frame + 2, 'one 240ms clock completes within one animation frame', { end: end.t, frame, setup: run.setupMs });
  const initialIds = animated.map((r) => r.id);
  qa(samples.every((s) => s.rows.filter((r) => r.motion).every((r) => initialIds.includes(r.id))), 'no stagger / no row starts after initial frame');
  const reference = animated.find((r) => Math.abs(last.rows.find((x) => x.id === r.id).r.height - r.r.height) > 20);
  assert(reference, 'fixture needs a row that changes height');
  const refEnd = last.rows.find((r) => r.id === reference.id).r.height;
  let worstSync = 0, worstCurve = 0, worstAnchor = 0, worstRow = null;
  for (const s of samples) {
    const ref = s.rows.find((r) => r.id === reference.id), e = (ref.r.height - reference.r.height) / (refEnd - reference.r.height);
    const clock = entering ? overviewEase(Math.min(1, s.t / 240)) : 1 - overviewEase(1 - Math.min(1, s.t / 240));
    worstCurve = Math.max(worstCurve, Math.abs(e - clock) * Math.abs(refEnd - reference.r.height));
    for (const a of animated) {
      const b = last.rows.find((r) => r.id === a.id), r = s.rows.find((r) => r.id === a.id);
      const expected = a.r.height + (b.r.height - a.r.height) * e, delta = Math.abs(r.r.height - expected);
      if (delta > worstSync) { worstSync = delta; worstRow = { id: r.id, t: s.t, expected, actual: r.r.height, inline: r.height }; }
      assert(r.transition.split(',').every((x) => parseFloat(x) === 0), 'row height must be driven by rAF, not CSS transitions');
    }
    if (anchorY !== null && s.here !== null) {
      const expectedAnchor = typeof anchorY === 'number' ? anchorY : anchorY.from + (anchorY.to - anchorY.from) * e;
      worstAnchor = Math.max(worstAnchor, Math.abs(s.here - expectedAnchor));
    }
    for (const [i, g] of s.ghosts.entries()) {
      assert(!g.unsafe && g.children.length === 2 && /tophead|bc-hd/.test(g.children[0]) && g.children[1] === 'overview-ghost-body', 'ghost must be header-only plus a plain collapsing body box');
      const from = initial.ghosts[i].r;
      assert(['top', 'left', 'width', 'height'].every((k) => Math.abs(g.r[k] - (from[k] + (g.target[k] - from[k]) * e)) <= 1), 'every ghost tracks its live target on the same curve within 1px');
    }
    if (initial.ghosts.length) assert(Math.abs(s.slot.height - (initial.slot.height + (last.slot.height - initial.slot.height) * e)) <= 1, 'pin slot and folds share the same clock within 1px');
  }
  qa(worstSync <= 1, 'all animated heights share one progress curve within 1px', { entering, worstSync, worstRow });
  qa(worstCurve <= 1, 'clock follows cubic-bezier(.2,.8,.2,1), reversed on exit, within 1px', { worstCurve });
  if (entering && anchorY !== null) qa(worstAnchor <= 1, 'anchor follows its exposed-offset curve within 1px on every animation frame', { worstAnchor, anchorY });
  const outside = initial.rows.filter((r) => !r.motion);
  if (entering) assert(outside.length > 0, 'entry fixture must include far-offscreen rows');
  qa(outside.every((r) => samples.every((s) => Math.abs(s.rows.find((x) => x.id === r.id).r.height - last.rows.find((x) => x.id === r.id).r.height) <= 1)), 'offscreen rows switch instantly, with no animation');
  for (const land of run.lands) {
    const diff = (a, b) => Math.max(...['top', 'left', 'width', 'height'].map((k) => Math.abs(a[k] - b[k])));
    qa(land.connected && diff(land.from, land.to) <= 1 && land.next && diff(land.to, land.next) <= 1, 'pin clone lands exactly on live target and does not jump next frame', land);
  }
  return { animated: initialIds, final: last.rows.map((r) => ({ id: r.id, h: r.r.height })) };
}
async function scenarioOverviewMotion(ctx) {
  const { page, tab, kind } = await overviewReady(ctx, { pins: ctx.width >= 1600 ? 5 : 2, cards: false });
  await tab.emulateMedia({ reducedMotion: 'no-preference' });
  const selected = ctx.args.case;
  assert(!selected || ['enter-top', 'enter-middle', 'enter-bottom', 'pins'].includes(selected), 'unknown overview-motion --case');
  if (selected) log('focused motion case: ' + selected + ' (other checkpoints not run)');
  const positions = selected === 'pins' ? [] : selected ? [selected.slice(6)] : ['middle', 'bottom'];
  for (const where of positions) {
    const before = await ovAt(page, where);
    const shown = before.key && await page.evaluate(([key, offset]) => {
      const n = __bh.ovFind(key), s = __bh.ovScroller(n), v = __bh.ovViewport(s);
      return v.top + Math.max(offset, parseFloat(getComputedStyle(s).scrollPaddingTop) || 0);
    }, [before.key, before.y - before.top]);
    const enter = await page.evaluate(() => __bh.ovMotion(true));
    await capture(ctx, tab, kind + '-' + where + '-enter', enter);
    let result;
    try { result = validateMotion(enter, true, before.key ? { from: before.y, to: shown } : null); }
    catch (e) { console.error('per-frame enter trace:\n' + JSON.stringify(enter, null, 2)); throw e; }
    qa(await page.evaluate((w) => Math.abs(__bh.ovState().width - w) <= 1, before.width), 'board width unchanged while pin list is in overview');
    if (selected && selected.startsWith('enter-')) { log('SKIP exit/end-state equivalence in focused enter-only case'); return; }
    const exit = await page.evaluate(() => __bh.ovMotion(false));
    await capture(ctx, tab, kind + '-' + where + '-exit', exit);
    try { validateMotion(exit, false, null); }
    catch (e) { console.error('per-frame exit trace:\n' + JSON.stringify(exit, null, 2)); throw e; }
    await checkRestore(page, before, where + ' animated exit');
    // At common eased progress, a forward and reversed curve must traverse
    // the same heights within 1px. Endpoints must be exact too.
    const enterStart = enter.samples[0], exitEnd = exit.samples.at(-1);
    qa(result.animated.every((id) => Math.abs(enterStart.rows.find((r) => r.id === id).r.height - exitEnd.rows.find((r) => r.id === id).r.height) <= 1), 'reverse motion returns exact unfolded heights');
    await tab.emulateMedia({ reducedMotion: 'reduce' });
    const instant = await page.evaluate(() => { WsOverview.toggle(); return { active: WsOverview.active(), motion: !!document.querySelector('[data-overview-motion],.overview-ghost'), heights: __bh.ovItems().map((n) => ({ id: __bh.ovId(n), h: n.getBoundingClientRect().height })) }; });
    qa(instant.active && !instant.motion && instant.heights.every((r) => Math.abs(r.h - result.final.find((x) => x.id === r.id).h) <= 1), 'reduced motion switches instantly to identical folded end state');
    await page.evaluate(() => WsOverview.exit());
    qa(await page.evaluate(() => !WsOverview.holding() && !document.querySelector('[data-overview-motion],.overview-ghost')), 'reduced-motion exit completes synchronously without transition');
    await tab.emulateMedia({ reducedMotion: 'no-preference' });
  }
  if (ctx.width >= 1600) {
    if (selected === 'pins') await tab.emulateMedia({ reducedMotion: 'reduce' });
    const wide = await ovAt(page, 'top');
    qa(wide.pincol, '1900px fixture enables actual pinned column');
    await page.evaluate(() => { const p = document.querySelector('#bpins'); p.scrollTop = 160; });
    const scroll = await page.evaluate(() => document.querySelector('#bpins').scrollTop);
    qa(scroll > 0, 'wide pinned list overflows and is independently scrolled', scroll);
    await ovEnter(page);
    qa(await page.evaluate(() => document.querySelector('#bpins').parentElement.id === 'r-board' && document.querySelector('.board-toolbar').nextElementSibling.id === 'bpins' && !document.querySelector('#bpcol').children.length && getComputedStyle(document.querySelector('#bpins'), '::before').display === 'none'), 'wide overview empties column and places pins directly under toolbar without label');
    await ovExit(page); await waitQuiet(page);
    qa(await page.evaluate((s) => document.querySelector('#bpins').parentElement.id === 'bpcol' && Math.abs(document.querySelector('#bpins').scrollTop - s) <= 1, scroll), 'pinned-column scroll restores through overview');
    await ovEnter(page);
    await tab.setViewportSize({ width: 1400, height: ctx.height }); await sleep(150);
    qa(await page.evaluate(() => WsOverview.active() && document.querySelector('#bpins').parentElement.id === 'r-board' && !document.documentElement.hasAttribute('data-pincol')), 'crossing below PIN_WIDE keeps overview pins in board');
    await ovExit(page);
    qa(await page.evaluate(() => document.querySelector('#bpins').parentElement.id === 'r-board'), 'exit uses new narrow pin placement');
    await ovEnter(page); await tab.setViewportSize({ width: 1900, height: ctx.height }); await sleep(150);
    qa(await page.evaluate(() => WsOverview.active() && document.querySelector('#bpins').parentElement.id === 'r-board' && document.documentElement.hasAttribute('data-pincol')), 'crossing above PIN_WIDE still holds pin list in board');
    await ovExit(page);
    qa(await page.evaluate(() => document.querySelector('#bpins').parentElement.id === 'bpcol'), 'exit uses new wide pin placement');
    await ovEnter(page);
    const target = await page.evaluate(() => { const n = document.querySelector('#bpins').lastElementChild; n.click(); return __bh.ovId(n); });
    await ovDone(page, false);
    qa(await page.evaluate((k) => { const n = __bh.ovFind(k), p = document.querySelector('#bpins'), r = n.getBoundingClientRect(), v = p.getBoundingClientRect(); return p.parentElement.id === 'bpcol' && n.classList.contains('overview-flash') && r.top >= v.top - 1 && r.top < v.bottom; }, target), 'pinned pick returns to column, scrolls to target and flashes');
  } else log('SKIP pin flights/column scrolling at this width: PIN_WIDE=1600 (run --width 1900)');
}

return { scenarioOverview, scenarioOverviewMotion };
}
