const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const base = process.argv[2];
assert(base, 'missing base URL argument');

const SESS_1 = 'livesession';
const SESS_2 = 'livesess2';
const SESS_3 = 'livesess3';

async function activeFrame(shellPage) {
  const loc = shellPage.locator('iframe.sframe.on');
  await loc.waitFor({ state: 'visible' });
  const handle = await loc.elementHandle();
  const frame = await handle.contentFrame();
  assert(frame, 'missing iframe contentFrame');
  return frame;
}

async function settleFrames(target) {
  await target.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
}

async function waitForRid(shellPage, rid) {
  await shellPage.waitForFunction(want => {
    const f = document.querySelector('iframe.sframe.on');
    const doc = f && f.contentDocument;
    const root = doc && doc.documentElement;
    return !!(root && root.getAttribute('data-rid') === want && f.contentWindow && f.contentWindow.WsCards && f.contentWindow.WsCards.bound && f.contentWindow.WsCards.bound());
  }, rid, { timeout: 10000 });
  const frame = await activeFrame(shellPage);
  await settleFrames(frame);
  await settleFrames(shellPage);
  return frame;
}

async function waitForSelectorVisible(target, selector) {
  await target.locator(selector).first().waitFor({ state: 'visible', timeout: 10000 });
}

async function measure(target, rid) {
  await settleFrames(target);
  return target.evaluate(sessionId => {
    const root = document.documentElement;
    const bgal = document.getElementById('bgal');
    const convo = document.getElementById('conv-gal') || document.querySelector('.dgrid.live > .convo');
    const bcol = document.getElementById('bcol');
    const grid = document.querySelector('.dgrid.live');
    const r = k => localStorage.getItem(k);
    const cardKey = 'ws.dashboard.cards.' + sessionId;
    const rawCard = r(cardKey);
    const parsedCard = rawCard ? JSON.parse(rawCard) : null;
    const rect = el => {
      if (!el) return null;
      const b = el.getBoundingClientRect();
      return { left: b.left, width: b.width, height: b.height };
    };
    return {
      rid: root.getAttribute('data-rid'),
      pincol: root.hasAttribute('data-pincol'),
      galMode: root.getAttribute('data-gal') || null,
      railCollapsed: root.getAttribute('data-rail-collapsed') === 'true',
      bgalWProp: root.style.getPropertyValue('--bgal-w') || null,
      bgalEffProp: root.style.getPropertyValue('--bgal-eff-w') || null,
      convowProp: root.style.getPropertyValue('--convow') || null,
      galWidthProp: bgal ? bgal.style.getPropertyValue('--gal-width') || null : null,
      galLeftProp: bgal ? bgal.style.getPropertyValue('--gal-left') || null : null,
      gridCols: grid ? getComputedStyle(grid).gridTemplateColumns : null,
      bgalRect: rect(bgal),
      convoRect: rect(convo),
      bcolRect: rect(bcol),
      storedConvow: r('ws.dashboard.convow'),
      storedBgalW: r('ws.dashboard.bgal.w'),
      storedCardCw: parsedCard && Object.prototype.hasOwnProperty.call(parsedCard, 'cw') ? parsedCard.cw : undefined
    };
  }, rid);
}

async function dragEdge(shellPage, frame, edgeSelector, dx) {
  await waitForSelectorVisible(frame, edgeSelector);
  const edge = frame.locator(edgeSelector);
  const box = await edge.boundingBox();
  assert(box && box.width > 0 && box.height > 0, 'missing box for ' + edgeSelector);
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await shellPage.mouse.move(x, y);
  await shellPage.mouse.down();
  await shellPage.mouse.move(x + dx, y, { steps: 6 });
  await settleFrames(frame);
  const mid = await frame.evaluate(() => ({
    bgal: localStorage.getItem('ws.dashboard.bgal.w'),
    convow: localStorage.getItem('ws.dashboard.convow'),
    convoWidth: (document.getElementById('conv-gal') || document.querySelector('.dgrid.live > .convo')).getBoundingClientRect().width,
    bgalWidth: document.getElementById('bgal').getBoundingClientRect().width
  }));
  await shellPage.mouse.up();
  await settleFrames(frame);
  await settleFrames(shellPage);
  return mid;
}

async function switchViaRail(shellPage, rid) {
  const link = shellPage.locator(`.rail a[href="/s/${rid}"]`).first();
  await link.waitFor({ state: 'attached', timeout: 10000 });
  if (await link.isVisible()) await link.click();
  else await link.evaluate(a => a.click());
  return waitForRid(shellPage, rid);
}

async function toggleRail(shellPage, wantCollapsed) {
  const cur = await shellPage.evaluate(() => document.documentElement.getAttribute('data-rail-collapsed') === 'true');
  if (cur !== wantCollapsed) {
    const usedApi = await shellPage.evaluate(want => {
      if (window.WsIdeShell) {
        if (window.WsIdeShell.isCollapsed() !== want) window.WsIdeShell.toggleCollapse();
        return true;
      }
      return false;
    }, wantCollapsed);
    if (!usedApi) {
      await shellPage.keyboard.press('Control+Backquote');
    }
  }
  await shellPage.waitForFunction(want => (document.documentElement.getAttribute('data-rail-collapsed') === 'true') === want, wantCollapsed, { timeout: 5000 });
  const frame = await activeFrame(shellPage);
  await frame.waitForFunction(want => (document.documentElement.getAttribute('data-rail-collapsed') === 'true') === want, wantCollapsed, { timeout: 5000 });
  await settleFrames(frame);
  await settleFrames(shellPage);
  return frame;
}

// galFollows waits until #bcol's box differs from `was` and the narrow view's
// fixed #bgal sits on it again (left and width), then returns that box.
async function galFollows(frame, was, msg) {
  const boxes = () => frame.evaluate(() => Object.fromEntries(['bcol', 'bgal'].map(id => {
    const b = document.getElementById(id).getBoundingClientRect();
    return [id, { left: b.left, width: b.width }];
  })));
  try {
    await frame.waitForFunction(old => {
      const col = document.getElementById('bcol').getBoundingClientRect();
      const gal = document.getElementById('bgal').getBoundingClientRect();
      const changed = Math.abs(col.left - old.left) > 1.5 || Math.abs(col.width - old.width) > 1.5;
      return changed && Math.abs(gal.left - col.left) <= 1.5 && Math.abs(gal.width - col.width) <= 1.5;
    }, was);
  } catch (e) {
    assert.fail(`${msg}: #bcol was ${JSON.stringify(was)}, now ${JSON.stringify(await boxes())} (${e.message.split('\n')[0]})`);
  }
  return (await boxes()).bcol;
}

function assertClose(a, b, msg, tol = 1.5) {
  assert(typeof a === 'number' && typeof b === 'number' && Math.abs(a - b) <= tol, `${msg}: got ${a} vs ${b}`);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 2560, height: 1000 } });
    await context.addInitScript(() => {
      if (!window.WsTextFile) {
        window.WsTextFile = Object.fromEntries([
          'isValidTextAttachmentName', 'textAttachmentBaseName', 'cleanTextFileName',
          'countTextFileLines', 'decodeUtf8PrefixTrimmed', 'decodeUtf8Fatal',
          'parseTextBlocks', 'stripTextBlocks', 'planSendTextBudget', 'skipTextFile'
        ].map(n => [n, () => '']));
      }
    });
    const pageErrors = [];

    // =========================================================================
    // Scenario 1: Two sessions with different legacy `cw` and no prior global `ws.dashboard.convow`
    // =========================================================================
    {
      const p = await context.newPage();
      p.on('pageerror', e => pageErrors.push(String(e)));
      await p.goto(`${base}/s/${SESS_1}`);
      await waitForRid(p, SESS_1);
      await p.evaluate(({ s1, s2 }) => {
        localStorage.clear();
        localStorage.setItem('ws.dashboard.cards.' + s1, JSON.stringify({ cards: [], topics: [], cw: 460 }));
        localStorage.setItem('ws.dashboard.cards.' + s2, JSON.stringify({ cards: [], topics: [], cw: 720 }));
      }, { s1: SESS_1, s2: SESS_2 });
      await p.goto(`${base}/s/${SESS_1}`);
      let f = await waitForRid(p, SESS_1);
      const m1 = await measure(f, SESS_1);
      assert.equal(m1.storedConvow, '460');
      assert.equal(m1.convowProp, '460px');
      // A mount only reads the card record (writes wait for a user edit), so
      // the migrated legacy cw stays in it, unused.
      assert.equal(m1.storedCardCw, 460);
      assertClose(m1.convoRect.width, 460, 'Scenario 1 S1 convo width');
      assert.equal(m1.galMode, 'col');

      f = await switchViaRail(p, SESS_2);
      const m2 = await measure(f, SESS_2);
      assert.equal(m2.storedConvow, '460');
      assert.equal(m2.convowProp, '460px');
      assert.equal(m2.storedCardCw, 720);
      assertClose(m2.convoRect.width, m1.convoRect.width, 'Scenario 1 S2 convo matches S1');
      assertClose(m2.bgalRect.width, m1.bgalRect.width, 'Scenario 1 S2 bgal matches S1');

      f = await switchViaRail(p, SESS_1);
      const m1Back = await measure(f, SESS_1);
      assertClose(m1Back.convoRect.width, m1.convoRect.width, 'Scenario 1 S1 return convo unchanged');
      assertClose(m1Back.bgalRect.width, m1.bgalRect.width, 'Scenario 1 S1 return bgal unchanged');
      await p.close();
      console.log('PASS Scenario 1: legacy cw migrates once and isolates sessions cleanly');
    }

    // =========================================================================
    // Scenario 2: Drag Pinned Gallery (.bp-edge) BEFORE any convo drag, then switch back & forth
    // =========================================================================
    {
      const p = await context.newPage();
      p.on('pageerror', e => pageErrors.push(String(e)));
      await p.goto(`${base}/s/${SESS_1}`);
      await waitForRid(p, SESS_1);
      await p.evaluate(() => localStorage.clear());
      await p.goto(`${base}/s/${SESS_1}`);
      let f = await waitForRid(p, SESS_1);

      // Pin one topic in SESS_1 so SESS_1 has 1 pinned page while SESS_2 has 0.
      // Header actions have no width until the header is hovered.
      const head = f.locator('section.topic > .tophead').first();
      await head.hover();
      await head.locator('.tpin').click();
      await f.waitForFunction(() => document.querySelectorAll('#bgal .gal-page:not(.gal-plus):not(.gal-sys-page):not(.gal-global-page)').length >= 1, null, { timeout: 5000 });

      const beforeDrag = await measure(f, SESS_1);
      assert.equal(beforeDrag.storedBgalW, null);
      assert.equal(beforeDrag.storedConvow, null);
      assert.equal(beforeDrag.bgalWProp, '540px');
      assertClose(beforeDrag.bgalRect.width, 540, 'Scenario 2 initial bgal width');

      const mid = await dragEdge(p, f, '.bp-edge', -140);
      assert.equal(mid.bgal, null, 'bgal.w must not write before release');
      assert.equal(mid.convow, null, 'convow must not write before release');

      const afterDrag = await measure(f, SESS_1);
      assert.equal(afterDrag.storedBgalW, '680');
      assert.equal(afterDrag.bgalWProp, '680px');
      assert.equal(afterDrag.bgalEffProp, '680px');
      assertClose(afterDrag.bgalRect.width, 680, 'Scenario 2 widened bgal width');
      assertClose(afterDrag.convoRect.width, mid.convoWidth, 'Scenario 2 no convo jump at mouseup');
      assert.equal(afterDrag.storedCardCw, undefined, 'Scenario 2 must not write per-session cw');

      for (const sid of [SESS_2, SESS_3, SESS_1, SESS_2, SESS_1]) {
        const prevLS = await f.evaluate(k => localStorage.getItem(k), 'ws.dashboard.convow');
        f = await switchViaRail(p, sid);
        const cur = await measure(f, sid);
        assert.equal(cur.galMode, 'col', `Scenario 2 ${sid} keeps 4-col`);
        assert.equal(cur.pincol, true, `Scenario 2 ${sid} keeps data-pincol`);
        assert.equal(cur.bgalWProp, '680px');
        assert.equal(cur.bgalEffProp, '680px');
        assertClose(cur.bgalRect.width, afterDrag.bgalRect.width, `Scenario 2 ${sid} bgal DOM width`);
        assertClose(cur.convoRect.width, afterDrag.convoRect.width, `Scenario 2 ${sid} convo DOM width`);
        assert.equal(cur.storedConvow, prevLS, `Scenario 2 ${sid} does not mutate convow`);
        assert.equal(cur.storedCardCw, undefined, `Scenario 2 ${sid} writes no per-session cw`);
      }
      await p.close();
      console.log('PASS Scenario 2: gallery drag before convo drag keeps identical widths across all sessions');
    }

    // =========================================================================
    // Scenario 3: Cached frame activation (shown) & cross-tab storage + warm swap sync
    // =========================================================================
    {
      const p1 = await context.newPage();
      const p2 = await context.newPage();
      p1.on('pageerror', e => pageErrors.push(String(e)));
      p2.on('pageerror', e => pageErrors.push(String(e)));

      await p1.goto(`${base}/s/${SESS_1}`);
      let f1 = await waitForRid(p1, SESS_1);
      await p1.evaluate(() => localStorage.clear());
      await p1.goto(`${base}/s/${SESS_1}`);
      f1 = await waitForRid(p1, SESS_1);

      // Hide p1's frame from the shell parent (real event.source === window.parent).
      await p1.evaluate(() => {
        const f = document.querySelector('iframe.sframe.on');
        f.contentWindow.postMessage({ wsShell: 'shown', shown: false }, location.origin);
      });
      await settleFrames(f1);

      // Mutate localStorage from inside f1 so no cross-tab storage event fires on f1 itself,
      // leaving f1 with genuinely stale width custom properties until `shown: true`.
      await f1.evaluate(() => {
        localStorage.setItem('ws.dashboard.bgal.w', '660');
        localStorage.setItem('ws.dashboard.convow', '600');
      });
      await settleFrames(f1);
      const stale = await measure(f1, SESS_1);
      assert.equal(stale.bgalWProp, '540px', 'Scenario 3 pre-shown bgal stays stale without storage event');
      assert.equal(stale.convowProp, null, 'Scenario 3 pre-shown convo stays stale without storage event');

      // Re-activate p1 via shell parent postMessage({ wsShell: 'shown', shown: true })
      await p1.evaluate(() => {
        const f = document.querySelector('iframe.sframe.on');
        f.contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin);
      });
      const shownSynced = await measure(f1, SESS_1);
      assert.equal(shownSynced.bgalWProp, '660px', 'Scenario 3 shown handler refreshes --bgal-w');
      assert.equal(shownSynced.convowProp, '600px', 'Scenario 3 shown handler refreshes --convow');
      assertClose(shownSynced.bgalRect.width, 660, 'Scenario 3 shown handler updates bgal DOM width');
      assertClose(shownSynced.convoRect.width, 600, 'Scenario 3 shown handler updates convo DOM width');

      // Open session 2 in another tab and drag BOTH .dcv-edge and .bp-edge
      await p2.goto(`${base}/s/${SESS_2}`);
      const f2 = await waitForRid(p2, SESS_2);
      await dragEdge(p2, f2, '.dcv-edge', 80);
      await dragEdge(p2, f2, '.bp-edge', -60);
      const m2 = await measure(f2, SESS_2);

      // Verify p1 synced via cross-tab storage AND keeps widths across warm swaps
      const m1Synced = await measure(f1, SESS_1);
      assert.equal(m1Synced.storedBgalW, m2.storedBgalW);
      assert.equal(m1Synced.storedConvow, m2.storedConvow);
      assert.equal(m1Synced.bgalWProp, m2.bgalWProp);
      assert.equal(m1Synced.convowProp, m2.convowProp);
      assertClose(m1Synced.bgalRect.width, m2.bgalRect.width, 'Scenario 3 storage sync bgal DOM matches');
      assertClose(m1Synced.convoRect.width, m2.convoRect.width, 'Scenario 3 storage sync convo DOM matches');

      // Also warm-swap p1 -> SESS_3 -> SESS_1 after drags in p2
      f1 = await switchViaRail(p1, SESS_3);
      const m3 = await measure(f1, SESS_3);
      assertClose(m3.bgalRect.width, m2.bgalRect.width, 'Scenario 3 warm swap S3 bgal DOM matches');
      assertClose(m3.convoRect.width, m2.convoRect.width, 'Scenario 3 warm swap S3 convo DOM matches');

      await p1.close();
      await p2.close();
      console.log('PASS Scenario 3: cached frame parent shown message, storage events, and warm swap sync global widths');
    }

    // =========================================================================
    // Scenario 3b: Concurrent two-tab drag + deferred sync + cancel isolation
    // =========================================================================
    {
      const p1 = await context.newPage();
      const p2 = await context.newPage();
      p1.on('pageerror', e => pageErrors.push(String(e)));
      p2.on('pageerror', e => pageErrors.push(String(e)));

      // Part A: Tab A holds .dcv-edge drag while Tab B drags .bp-edge and releases ->
      // Tab A defers sync during drag, then adopts Tab B's new bgal.w on release.
      await p1.goto(`${base}/s/${SESS_1}`);
      await waitForRid(p1, SESS_1);
      await p1.evaluate(() => localStorage.clear());
      await p1.goto(`${base}/s/${SESS_1}`);
      const f1 = await waitForRid(p1, SESS_1);
      await p2.goto(`${base}/s/${SESS_2}`);
      const f2 = await waitForRid(p2, SESS_2);

      await waitForSelectorVisible(f1, '.dcv-edge');
      const dcvBox1 = await f1.locator('.dcv-edge').boundingBox();
      const dcvX = dcvBox1.x + dcvBox1.width / 2, dcvY = dcvBox1.y + dcvBox1.height / 2;
      await p1.mouse.move(dcvX, dcvY);
      await p1.mouse.down();
      await p1.mouse.move(dcvX + 70, dcvY, { steps: 4 });
      await settleFrames(f1);

      // While Tab A holds .dcv-edge, Tab B widens .bp-edge by 100px (540 -> 640)
      await dragEdge(p2, f2, '.bp-edge', -100);
      const midA = await measure(f1, SESS_1);
      assert.equal(midA.bgalWProp, '540px', 'Scenario 3b Part A active drag defers bgal sync until release');

      await p1.mouse.up();
      await settleFrames(f1);
      await settleFrames(p1);
      const endA = await measure(f1, SESS_1);
      assert.equal(endA.storedBgalW, '640', 'Scenario 3b Part A keeps Tab B bgal.w');
      assert.equal(endA.bgalWProp, '640px', 'Scenario 3b Part A adopts deferred bgal.w on release');
      assertClose(endA.bgalRect.width, 640, 'Scenario 3b Part A adopts deferred bgal DOM width on release');

      // Part B: Auto convoWanted (0) + Tab A starts .bp-edge (freezing convo);
      // Tab B updates ws.dashboard.convow concurrently; Tab A releases .bp-edge ->
      // Tab A must NOT overwrite Tab B's convow with frozen track, and adopts it cleanly.
      await p1.evaluate(() => localStorage.clear());
      await p1.goto(`${base}/s/${SESS_1}`);
      const f1b = await waitForRid(p1, SESS_1);
      await p2.goto(`${base}/s/${SESS_2}`);
      const f2b = await waitForRid(p2, SESS_2);

      await waitForSelectorVisible(f1b, '.bp-edge');
      const bpBox = await f1b.locator('.bp-edge').boundingBox();
      const bpX = bpBox.x + bpBox.width / 2, bpY = bpBox.y + bpBox.height / 2;
      await p1.mouse.move(bpX, bpY);
      await p1.mouse.down();
      await p1.mouse.move(bpX - 90, bpY, { steps: 4 });
      await settleFrames(f1b);

      await dragEdge(p2, f2b, '.dcv-edge', 95);
      const m2b = await measure(f2b, SESS_2);

      await p1.mouse.up();
      await settleFrames(f1b);
      await settleFrames(p1);
      const endB = await measure(f1b, SESS_1);
      assert.equal(endB.storedBgalW, '630', 'Scenario 3b Part B keeps Tab A dragged bgal.w');
      assert.equal(endB.storedConvow, m2b.storedConvow, 'Scenario 3b Part B does not clobber concurrent convow');
      assert.equal(endB.convowProp, m2b.convowProp, 'Scenario 3b Part B adopts concurrent convow on release');
      assertClose(endB.convoRect.width, m2b.convoRect.width, 'Scenario 3b Part B convo DOM matches Tab B');

      // Part C: Tab A drags .bp-edge (-70px), Tab B concurrently drags .dcv-edge (-60px),
      // then Tab A receives pointercancel -> reverts bgal to 630 AND adopts Tab B's new convow.
      const bpBoxC = await f1b.locator('.bp-edge').boundingBox();
      const bpXC = bpBoxC.x + bpBoxC.width / 2, bpYC = bpBoxC.y + bpBoxC.height / 2;
      await p1.mouse.move(bpXC, bpYC);
      await p1.mouse.down();
      await p1.mouse.move(bpXC - 70, bpYC, { steps: 4 });
      await settleFrames(f1b);

      await dragEdge(p2, f2b, '.dcv-edge', -60);
      const m2c = await measure(f2b, SESS_2);

      await f1b.evaluate(() => {
        const edge = document.querySelector('.bp-edge');
        edge.dispatchEvent(new PointerEvent('pointercancel', { bubbles: true, pointerId: 1 }));
      });
      await p1.mouse.up().catch(() => {});
      await settleFrames(f1b);
      await settleFrames(p1);
      const endC = await measure(f1b, SESS_1);
      assert.equal(endC.bgalWProp, '630px', 'Scenario 3b Part C cancel reverts bgalW cleanly');
      assert.equal(endC.storedConvow, m2c.storedConvow, 'Scenario 3b Part C cancel keeps concurrent convow');
      assert.equal(endC.convowProp, m2c.convowProp, 'Scenario 3b Part C cancel adopts concurrent convow');
      assertClose(endC.convoRect.width, m2c.convoRect.width, 'Scenario 3b Part C cancel convo DOM matches Tab B');

      // Part D: Tab A drags .dcv-edge (+70px), Tab B concurrently drags .bp-edge (-50px),
      // then Tab A receives pointercancel -> reverts convow AND adopts Tab B's new bgal.w.
      const dcvBoxD = await f1b.locator('.dcv-edge').boundingBox();
      const dcvXD = dcvBoxD.x + dcvBoxD.width / 2, dcvYD = dcvBoxD.y + dcvBoxD.height / 2;
      await p1.mouse.move(dcvXD, dcvYD);
      await p1.mouse.down();
      await p1.mouse.move(dcvXD + 70, dcvYD, { steps: 4 });
      await settleFrames(f1b);

      await dragEdge(p2, f2b, '.bp-edge', -50);
      const m2d = await measure(f2b, SESS_2);

      await f1b.evaluate(() => {
        const edge = document.querySelector('.dcv-edge');
        edge.dispatchEvent(new PointerEvent('pointercancel', { bubbles: true, pointerId: 1 }));
      });
      await p1.mouse.up().catch(() => {});
      await settleFrames(f1b);
      await settleFrames(p1);
      const endD = await measure(f1b, SESS_1);
      assert.equal(endD.storedConvow, m2c.storedConvow, 'Scenario 3b Part D cancel keeps convow untouched');
      assert.equal(endD.convowProp, m2c.convowProp, 'Scenario 3b Part D cancel reverts convow cleanly');
      assert.equal(endD.storedBgalW, m2d.storedBgalW, 'Scenario 3b Part D cancel keeps concurrent bgal.w');
      assert.equal(endD.bgalWProp, m2d.bgalWProp, 'Scenario 3b Part D cancel adopts concurrent bgal.w');
      assertClose(endD.bgalRect.width, m2d.bgalRect.width, 'Scenario 3b Part D cancel bgal DOM matches Tab B');

      await p1.close();
      await p2.close();
      console.log('PASS Scenario 3b: deferred sync & concurrent pref clobber protection across release and cancel');
    }

    // =========================================================================
    // Scenario 4: Toggling rail collapse (4-col <-> 3-col boundary + within 4-col)
    // =========================================================================
    {
      const p = await context.newPage();
      await p.setViewportSize({ width: 2200, height: 1000 });
      p.on('pageerror', e => pageErrors.push(String(e)));

      // Establish known global widths first
      await p.goto(`${base}/s/${SESS_1}`);
      let f = await waitForRid(p, SESS_1);
      await f.evaluate(() => {
        localStorage.setItem('ws.dashboard.bgal.w', '600');
        localStorage.setItem('ws.dashboard.convow', '520');
      });
      await p.goto(`${base}/s/${SESS_1}`);
      f = await waitForRid(p, SESS_1);

      // At 2200px with rail OPEN: 3-col narrow mode
      let mOpen1 = await measure(f, SESS_1);
      assert.equal(mOpen1.galMode, 'narrow', 'Scenario 4 at 2200px rail-open is 3-col narrow');
      assert.equal(mOpen1.pincol, false);
      assert.equal(mOpen1.convowProp, '520px');
      assertClose(mOpen1.bgalRect.width, mOpen1.bcolRect.width, 'Scenario 4 3-col #bgal matches #bcol width');
      assertClose(mOpen1.bgalRect.left, mOpen1.bcolRect.left, 'Scenario 4 3-col #bgal matches #bcol left');

      // Drag .dcv-edge in 3-col narrow mode and verify #bgal (--gal-width) follows resized #bcol
      await dragEdge(p, f, '.dcv-edge', 70);
      const mOpenDragged1 = await measure(f, SESS_1);
      assert.equal(mOpenDragged1.convowProp, '590px');
      assertClose(mOpenDragged1.bgalRect.width, mOpenDragged1.bcolRect.width, 'Scenario 4 3-col #bgal tracks resized #bcol');

      await f.evaluate(() => { document.wsInPlaceMarker = true; });
      f = await switchViaRail(p, SESS_2);
      assert.equal(await f.evaluate(() => document.wsInPlaceMarker === true), true, 'Scenario 4 rail switch swaps the session in the same iframe document');
      const mOpenDragged2 = await measure(f, SESS_2);
      assertClose(mOpenDragged2.convoRect.width, mOpenDragged1.convoRect.width, 'Scenario 4 3-col S2 convo matches S1');
      assertClose(mOpenDragged2.bgalRect.width, mOpenDragged1.bgalRect.width, 'Scenario 4 3-col S2 #bgal matches S1');
      assert.equal(mOpenDragged2.storedCardCw, undefined);

      // The swapped-in session still moves the fixed #bgal with #bcol: under a
      // .dcv-edge drag, then under a resize that stays narrow.
      await dragEdge(p, f, '.dcv-edge', -40);
      const draggedCol = await galFollows(f, mOpenDragged2.bcolRect, 'Scenario 4 after swap #bgal follows a .dcv-edge drag');
      await dragEdge(p, f, '.dcv-edge', 40);
      const restoredCol = await galFollows(f, draggedCol, 'Scenario 4 after swap #bgal follows the drag back');
      assert.equal((await measure(f, SESS_2)).convowProp, '590px');
      await p.setViewportSize({ width: 2100, height: 1000 });
      const resizedCol = await galFollows(f, restoredCol, 'Scenario 4 after swap #bgal follows a narrow viewport resize');
      assert.equal((await measure(f, SESS_2)).galMode, 'narrow');
      await p.setViewportSize({ width: 2200, height: 1000 });
      await galFollows(f, resizedCol, 'Scenario 4 after swap #bgal follows the viewport back');

      // Collapse rail -> at 2200px this flips cleanly to 4-col (data-pincol, data-gal="col")
      f = await toggleRail(p, true);
      const mCol2 = await measure(f, SESS_2);
      assert.equal(mCol2.galMode, 'col', 'Scenario 4 at 2200px rail-collapsed flips to 4-col');
      assert.equal(mCol2.pincol, true);
      assert.equal(mCol2.bgalWProp, '600px');
      assert.equal(mCol2.bgalEffProp, '600px');
      assert.equal(mCol2.convowProp, '590px');
      assertClose(mCol2.bgalRect.width, 600, 'Scenario 4 4-col bgal DOM width');
      assertClose(mCol2.convoRect.width, 590, 'Scenario 4 4-col convo DOM width');

      f = await switchViaRail(p, SESS_1);
      const mCol1 = await measure(f, SESS_1);
      assert.equal(mCol1.galMode, 'col');
      assertClose(mCol1.bgalRect.width, mCol2.bgalRect.width, 'Scenario 4 4-col S1 bgal matches S2');
      assertClose(mCol1.convoRect.width, mCol2.convoRect.width, 'Scenario 4 4-col S1 convo matches S2');

      // Expand rail -> flips back to 3-col narrow cleanly and stays consistent across swap
      f = await toggleRail(p, false);
      const mReopen1 = await measure(f, SESS_1);
      assert.equal(mReopen1.galMode, 'narrow');
      assert.equal(mReopen1.convowProp, '590px');
      assertClose(mReopen1.bgalRect.width, mReopen1.bcolRect.width, 'Scenario 4 reopen 3-col #bgal tracks #bcol');
      assertClose(mReopen1.bgalRect.width, mOpenDragged1.bgalRect.width, 'Scenario 4 reopen 3-col #bgal restores exact width');

      f = await switchViaRail(p, SESS_2);
      const mReopen2 = await measure(f, SESS_2);
      assertClose(mReopen2.convoRect.width, mReopen1.convoRect.width, 'Scenario 4 reopen 3-col S2 convo matches S1');
      assertClose(mReopen2.bgalRect.width, mReopen1.bgalRect.width, 'Scenario 4 reopen 3-col S2 #bgal matches S1');

      await toggleRail(p, false);
      await p.close();
      console.log('PASS Scenario 4a: rail collapse toggle across 3-col/4-col boundary and session switches keeps exact widths');
    }

    // =========================================================================
    // Scenario 4b: Toggling rail collapse within 4-col (2560x1000) keeps widths & storage clean
    // =========================================================================
    {
      const p = await context.newPage();
      await p.setViewportSize({ width: 2560, height: 1000 });
      p.on('pageerror', e => pageErrors.push(String(e)));

      await p.goto(`${base}/s/${SESS_1}`);
      let f = await waitForRid(p, SESS_1);
      await f.evaluate(() => {
        localStorage.setItem('ws.dashboard.bgal.w', '640');
        localStorage.setItem('ws.dashboard.convow', '580');
      });
      await p.goto(`${base}/s/${SESS_1}`);
      f = await waitForRid(p, SESS_1);

      const mOpen = await measure(f, SESS_1);
      assert.equal(mOpen.galMode, 'col');
      assertClose(mOpen.bgalRect.width, 640, 'Scenario 4b rail-open bgal width');
      assertClose(mOpen.convoRect.width, 580, 'Scenario 4b rail-open convo width');

      f = await toggleRail(p, true);
      const mCol1 = await measure(f, SESS_1);
      assert.equal(mCol1.galMode, 'col');
      assertClose(mCol1.bgalRect.width, 640, 'Scenario 4b rail-collapsed S1 bgal width');
      assertClose(mCol1.convoRect.width, 580, 'Scenario 4b rail-collapsed S1 convo width');

      f = await switchViaRail(p, SESS_2);
      const mCol2 = await measure(f, SESS_2);
      assert.equal(mCol2.galMode, 'col');
      assertClose(mCol2.bgalRect.width, 640, 'Scenario 4b rail-collapsed S2 bgal width');
      assertClose(mCol2.convoRect.width, 580, 'Scenario 4b rail-collapsed S2 convo width');
      assert.equal(mCol2.storedBgalW, '640');
      assert.equal(mCol2.storedConvow, '580');
      assert.equal(mCol2.storedCardCw, undefined);

      f = await toggleRail(p, false);
      const mReopen2 = await measure(f, SESS_2);
      assertClose(mReopen2.bgalRect.width, 640, 'Scenario 4b rail-reopen S2 bgal width');
      assertClose(mReopen2.convoRect.width, 580, 'Scenario 4b rail-reopen S2 convo width');

      await p.close();
      console.log('PASS Scenario 4b: rail collapse toggle within 4-col keeps exact global widths');
    }

    assert.deepEqual(pageErrors, [], 'unexpected page errors: ' + pageErrors.join('; '));
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exitCode = 1;
});
