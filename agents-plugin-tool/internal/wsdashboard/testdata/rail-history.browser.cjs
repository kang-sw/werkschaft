// Run by TestRailHistoryBrowser against a disposable dashboard daemon.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [scenario, base, controlBase] = process.argv.slice(2);

// Polls pace on the page's own animation frames (a causal browser tick) instead
// of a fixed sleep; a destroyed context mid-navigation falls back to a yield.
async function nextFrame(page) {
  try {
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => r())));
  } catch (_) {
    await new Promise((r) => setTimeout(r, 0));
  }
}

async function until(page, what, fn, ms = 12000) {
  const end = Date.now() + ms;
  for (;;) {
    if (await fn()) return;
    if (Date.now() > end) throw new Error('timed out waiting for ' + what);
    await nextFrame(page);
  }
}

async function ctrl(path, method = 'GET') {
  const res = await fetch(controlBase + path, { method });
  if (!res.ok) {
    throw new Error(`control ${method} ${path} -> ${res.status}: ${await res.text()}`);
  }
  const ct = res.headers.get('content-type') || '';
  return ct.includes('application/json') ? res.json() : res.text();
}

async function stats(page) {
  return page.evaluate(() => window.WsRailHistory.stats());
}

async function rowIds(page) {
  return page.evaluate(() =>
    [...document.querySelectorAll('#rail-history [data-rail-history-list] .rhs')].map((el) => ({
      id: el.getAttribute('data-rid'),
      bucket: el.getAttribute('data-bucket'),
      act: Number(el.getAttribute('data-act')),
      loc: el.getAttribute('data-hist-loc'),
    }))
  );
}

function assertNewestFirst(rows) {
  for (let i = 1; i < rows.length; i++) {
    const prev = rows[i - 1];
    const cur = rows[i];
    if (prev.bucket !== cur.bucket) {
      assert.ok(prev.bucket > cur.bucket, `bucket order violation at ${i}: ${prev.bucket} before ${cur.bucket}`);
    } else if (prev.act !== cur.act) {
      assert.ok(prev.act >= cur.act, `activity order violation at ${i}: ${prev.act} before ${cur.act}`);
    } else {
      assert.ok(prev.id < cur.id, `tie-break ID order violation at ${i}: ${prev.id} before ${cur.id}`);
    }
  }
}

async function newContextAndPage(browser) {
  const ctx = await browser.newContext({
    viewport: { width: 1680, height: 900 },
    colorScheme: 'dark',
    locale: 'en-US',
  });
  await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
  const page = await ctx.newPage();
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  return { ctx, page, errors };
}

async function openHistoryPanel(page) {
  const toggle = page.locator('[data-rail-history-toggle]');
  await toggle.waitFor();
  await toggle.click();
  await page.locator('#rail-history:not([hidden])').waitFor();
}

async function runFirstPagePaginationDedupRetryAndIndexing(page) {
  // Put daemon in indexing (unclassified) state before opening toggle.
  await ctrl('/indexing?on=1', 'POST');

  await page.goto(base + '/s/hotmain01');
  await page.locator('#r-rail .rs[data-rid="hotmain01"]').waitFor();

  const toggle = page.locator('[data-rail-history-toggle]');
  await toggle.click();
  await page.locator('#rail-history:not([hidden])').waitFor();

  const more = page.locator('[data-rail-history-more]');
  const status = page.locator('[data-rail-history-status]');

  await until(page, 'indexing status on unclassified catalog', async () =>
    page.evaluate(() => {
      const p = document.getElementById('rail-history');
      const st = p.querySelector('[data-rail-history-status]');
      const btn = p.querySelector('[data-rail-history-more]');
      return st.textContent === p.dataset.strIndexing && btn.textContent === p.dataset.strRetry;
    })
  );
  assert.equal((await stats(page)).residentRows, 0, 'indexing state keeps 0 resident rows');

  // Switch catalog to classified and retry to load page 1.
  await ctrl('/indexing?on=0', 'POST');
  await more.click();
  await until(page, 'first page loaded (50 rows)', async () => (await stats(page)).residentRows === 50);

  let rows = await rowIds(page);
  assert.equal(rows.length, 50);
  assertNewestFirst(rows);
  assert.equal(rows[0].bucket, '20261212', 'first row is from newest date bucket');

  // In-flight dedup: gate page 2 fetch and double-click Load More.
  let page2Requests = 0;
  let releasePage2;
  const page2Gate = new Promise((resolve) => {
    releasePage2 = resolve;
  });
  let interceptPage2 = true;
  await page.route('**/rail/history*', async (route) => {
    if (!interceptPage2) return route.continue();
    page2Requests++;
    await page2Gate;
    await route.continue();
  });

  const fetchesBefore = (await stats(page)).fetches;
  await more.dblclick();
  await until(page, 'in-flight aria-busy and aria-disabled', async () =>
    (await more.getAttribute('aria-disabled')) === 'true' &&
    (await page.locator('[data-rail-history-list]').getAttribute('aria-busy')) === 'true'
  );
  assert.equal(page2Requests, 1, 'double click issued only one in-flight request');
  assert.equal((await stats(page)).fetches, fetchesBefore + 1, 'fetches counter incremented once');

  interceptPage2 = false;
  releasePage2();
  await until(page, 'second page loaded (100 rows)', async () => (await stats(page)).residentRows === 100);
  await page.unroute('**/rail/history*');

  rows = await rowIds(page);
  assert.equal(rows.length, 100);
  assertNewestFirst(rows);
  assert.ok(rows.some((r) => r.bucket === '20261211'), 'second bucket present');

  // Inject failure via route abort -> failed/retry state, then unroute and retry to exhausted.
  let abortNext = true;
  await page.route('**/rail/history*', async (route) => {
    if (abortNext) {
      abortNext = false;
      return route.abort('failed');
    }
    return route.continue();
  });

  await more.click();
  await until(page, 'retryable failure status and Retry label', async () =>
    page.evaluate(() => {
      const p = document.getElementById('rail-history');
      const st = p.querySelector('[data-rail-history-status]');
      const btn = p.querySelector('[data-rail-history-more]');
      return st.textContent === p.dataset.strFailed && btn.textContent === p.dataset.strRetry;
    })
  );
  await page.unroute('**/rail/history*');

  await more.click();
  await until(page, 'third page loaded and exhausted (115 rows)', async () =>
    page.evaluate(() => {
      const p = document.getElementById('rail-history');
      const st = p.querySelector('[data-rail-history-status]');
      const btn = p.querySelector('[data-rail-history-more]');
      return window.WsRailHistory.stats().residentRows === 115 &&
        btn.hidden === true &&
        st.textContent === p.dataset.strExhausted;
    })
  );

  rows = await rowIds(page);
  assert.equal(rows.length, 115);
  assertNewestFirst(rows);
  assert.equal(rows[rows.length - 1].bucket, '20261210', 'oldest bucket loaded at tail');
  assert.equal(await status.textContent(), await page.evaluate(() => document.getElementById('rail-history').dataset.strExhausted));
}

async function runAppendOnlyDomPatching(page) {
  await page.goto(base + '/s/hotmain01');
  await page.locator('#r-rail .rs[data-rid="hotmain01"]').waitFor();

  await openHistoryPanel(page);
  await until(page, 'page 1 loaded (50 rows)', async () => (await stats(page)).residentRows === 50);
  assert.equal((await stats(page)).domMutations, 50, 'page 1 inserted 50 rows');

  // Install MutationObservers on seg 1 and #rlist and snapshot DOM node identity.
  await page.evaluate(() => {
    const seg1 = document.querySelector('#rail-history .rhist-seg[data-seg="1"]');
    const rlist = document.querySelector('#r-rail #rlist');
    window.__p1Nodes = [...seg1.querySelectorAll('.rhs')];
    window.__hotNodes = [...rlist.querySelectorAll('.rs')];
    window.__seg1Mutations = 0;
    window.__rlistMutations = 0;
    window.__listAddedNodes = 0;
    const obs1 = new MutationObserver((recs) => {
      window.__seg1Mutations += recs.length;
    });
    obs1.observe(seg1, { childList: true, subtree: true, attributes: true });
    const obsHot = new MutationObserver((recs) => {
      window.__rlistMutations += recs.length;
    });
    obsHot.observe(rlist, { childList: true, subtree: true });
    const list = document.querySelector('#rail-history [data-rail-history-list]');
    const obsList = new MutationObserver((recs) => {
      for (const r of recs) window.__listAddedNodes += r.addedNodes.length;
    });
    obsList.observe(list, { childList: true });
  });

  const more = page.locator('[data-rail-history-more]');
  await more.click();
  await until(page, 'page 2 loaded (100 rows)', async () => (await stats(page)).residentRows === 100);

  const afterPage2 = await page.evaluate(() => {
    const seg1 = document.querySelector('#rail-history .rhist-seg[data-seg="1"]');
    const seg2 = document.querySelector('#rail-history .rhist-seg[data-seg="2"]');
    const rlist = document.querySelector('#r-rail #rlist');
    const curP1 = [...seg1.querySelectorAll('.rhs')];
    const curHot = [...rlist.querySelectorAll('.rs')];
    return {
      stats: window.WsRailHistory.stats(),
      seg1Mutations: window.__seg1Mutations,
      rlistMutations: window.__rlistMutations,
      listAddedNodes: window.__listAddedNodes,
      p1SameNodes: curP1.length === window.__p1Nodes.length && curP1.every((n, i) => n === window.__p1Nodes[i]),
      hotSameNodes: curHot.length === window.__hotNodes.length && curHot.every((n, i) => n === window.__hotNodes[i]),
      seg2Count: seg2 ? seg2.querySelectorAll('.rhs').length : 0,
    };
  });
  assert.equal(afterPage2.stats.domMutations, 100, 'page 2 added only 50 DOM row insertions');
  assert.equal(afterPage2.seg1Mutations, 0, 'page 1 segment had zero DOM mutations during page 2');
  assert.equal(afterPage2.rlistMutations, 0, 'hot rail #rlist had zero DOM mutations during page 2');
  assert.equal(afterPage2.listAddedNodes, 1, 'only 1 new segment wrapper inserted on page 2');
  assert.equal(afterPage2.p1SameNodes, true, 'page 1 row DOM nodes preserved by identity');
  assert.equal(afterPage2.hotSameNodes, true, 'hot rail row DOM nodes preserved by identity');
  assert.equal(afterPage2.seg2Count, 50, 'seg 2 holds 50 rows');

  // Snapshot page 2 nodes as well before page 3 (10 rows).
  await page.evaluate(() => {
    window.__p2Nodes = [...document.querySelectorAll('#rail-history .rhist-seg[data-seg="2"] .rhs')];
    window.__seg2Mutations = 0;
    const obs2 = new MutationObserver((recs) => {
      window.__seg2Mutations += recs.length;
    });
    obs2.observe(document.querySelector('#rail-history .rhist-seg[data-seg="2"]'), { childList: true, subtree: true, attributes: true });
  });

  await more.click();
  await until(page, 'page 3 loaded (110 rows)', async () => (await stats(page)).residentRows === 110);

  const afterPage3 = await page.evaluate(() => {
    const curP2 = [...document.querySelectorAll('#rail-history .rhist-seg[data-seg="2"] .rhs')];
    return {
      stats: window.WsRailHistory.stats(),
      seg1Mutations: window.__seg1Mutations,
      seg2Mutations: window.__seg2Mutations,
      rlistMutations: window.__rlistMutations,
      listAddedNodes: window.__listAddedNodes,
      p2SameNodes: curP2.length === window.__p2Nodes.length && curP2.every((n, i) => n === window.__p2Nodes[i]),
    };
  });
  assert.equal(afterPage3.stats.domMutations, 110, 'page 3 added only 10 DOM row insertions');
  assert.equal(afterPage3.seg1Mutations, 0, 'page 1 untouched during page 3');
  assert.equal(afterPage3.seg2Mutations, 0, 'page 2 untouched during page 3');
  assert.equal(afterPage3.rlistMutations, 0, 'hot rail #rlist untouched during page 3');
  assert.equal(afterPage3.listAddedNodes, 2, 'only 1 additional segment wrapper inserted on page 3');
  assert.equal(afterPage3.p2SameNodes, true, 'page 2 row DOM nodes preserved by identity');
}

async function runResidencyCapProtectionGapReloadAndLedger(page) {
  // Navigate directly to a session in seg 1 so it is the selected (/s/<id>) row.
  const selectedID = 'histrow0310';
  await page.goto(base + '/s/' + selectedID);
  await page.locator('#r-rail .rs[data-rid="hotmain01"]').waitFor();

  await openHistoryPanel(page);
  await until(page, 'seg 1 loaded (50 rows)', async () => (await stats(page)).residentRows === 50);

  // Verify selected row in seg 1 is marked .cur with aria-current="page".
  await until(page, 'selected row highlighted in seg 1', async () =>
    page.evaluate((id) => {
      const row = document.querySelector(`#rail-history .rhs[data-rid="${id}"]`);
      return !!row && row.classList.contains('cur') && row.querySelector('a')?.getAttribute('aria-current') === 'page';
    }, selectedID)
  );

  // Load segments 2, 3, 4 (up to cap = 200).
  const more = page.locator('[data-rail-history-more]');
  for (const target of [100, 150, 200]) {
    await more.click();
    await until(page, `residentRows == ${target}`, async () => (await stats(page)).residentRows === target);
  }

  // Record a row in seg 2 to protect via focus and a row in seg 3 that will be evicted into a gap.
  const seg2FocusID = await page.evaluate(() =>
    document.querySelector('#rail-history .rhist-seg[data-seg="2"] .rhs')?.getAttribute('data-rid')
  );
  const seg3FirstID = await page.evaluate(() =>
    document.querySelector('#rail-history .rhist-seg[data-seg="3"] .rhs')?.getAttribute('data-rid')
  );
  assert.ok(seg2FocusID && seg3FirstID, 'seg 2 and seg 3 rows present');

  // Focus seg 2 row and verify residency ledger reports surface "other" + pinned + focus-ime leases.
  await page.locator(`#rail-history .rhs[data-rid="${seg2FocusID}"] a`).focus();
  const ledgerBefore = await page.evaluate(() => window.wsResidencyLedger.snapshot());
  assert.ok(ledgerBefore.connectedNodes.other > 0, 'residency ledger tracks surface "other" nodes');
  const otherLeases = ledgerBefore.protectedResidency.leases.filter((l) => l.surface === 'other');
  assert.ok(otherLeases.some((l) => l.reason === 'pinned' && l.owner === 'rail-history/1'), 'pinned lease on seg 1');
  assert.ok(otherLeases.some((l) => l.reason === 'focus-ime' && l.owner === 'rail-history/2'), 'focus-ime lease on seg 2');

  // Gate page 5 so we can hold focus on seg 2's row without scrolling back to seg 2,
  // keeping seg 4 as the reading anchor so farthest unprotected seg 3 is evicted.
  await page.evaluate(async () => {
    const list = document.querySelector('#rail-history [data-rail-history-list]');
    list.scrollTop = list.scrollHeight;
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  });
  let releasePage5;
  const page5Gate = new Promise((r) => {
    releasePage5 = r;
  });
  let gated = true;
  await page.route('**/rail/history*', async (route) => {
    if (gated) {
      gated = false;
      await page5Gate;
    }
    await route.continue();
  });

  await more.click();
  await until(page, 'page 5 fetch in-flight', async () =>
    (await page.locator('[data-rail-history-list]').getAttribute('aria-busy')) === 'true'
  );
  // Restore focus to seg 2 row without scrolling while page 5 is in flight (focus-ime protects seg 2 during trim).
  await page.evaluate((id) => {
    document.querySelector(`#rail-history .rhs[data-rid="${id}"] a`).focus({ preventScroll: true });
  }, seg2FocusID);
  releasePage5();

  await until(page, 'page 5 settled with gap created for seg 3', async () =>
    page.evaluate(() =>
      document.querySelectorAll('#rail-history .rhist-gap[data-cursor]').length === 1 &&
      window.WsRailHistory.stats().segments === 4
    )
  );
  await page.unroute('**/rail/history*');

  const afterEvict = await page.evaluate(({ selID, focID, evID }) => {
    const st = window.WsRailHistory.stats();
    const domRows = document.querySelectorAll('#rail-history .rhs').length;
    const snap = window.wsResidencyLedger.snapshot();
    return {
      stats: st,
      domRows,
      hasSelected: !!document.querySelector(`#rail-history .rhs[data-rid="${selID}"]`),
      hasFocused: !!document.querySelector(`#rail-history .rhs[data-rid="${focID}"]`),
      hasEvictedSeg3Row: !!document.querySelector(`#rail-history .rhs[data-rid="${evID}"]`),
      gapCount: document.querySelectorAll('#rail-history .rhist-gap[data-cursor]').length,
      otherNodes: snap.connectedNodes.other,
    };
  }, { selID: selectedID, focID: seg2FocusID, evID: seg3FirstID });

  assert.ok(afterEvict.stats.residentRows <= 200, `residentRows ${afterEvict.stats.residentRows} <= 200`);
  assert.equal(afterEvict.domRows, afterEvict.stats.residentRows, 'DOM rows match residentRows');
  assert.equal(afterEvict.hasSelected, true, 'selected row survived eviction');
  assert.equal(afterEvict.hasFocused, true, 'focused row survived eviction');
  assert.equal(afterEvict.hasEvictedSeg3Row, false, 'evicted seg 3 removed from DOM');
  assert.equal(afterEvict.gapCount, 1, 'evicted middle segment turned into .rhist-gap[data-cursor]');
  assert.ok(afterEvict.otherNodes > 0, 'residency ledger surface "other" remains active');

  // Revisit the evicted segment by clicking its gap reload button -> seg 3 reloads via keyset!
  const gapBtn = page.locator('#rail-history .rhist-gap[data-cursor] button');
  await gapBtn.click();
  await until(page, 'gap reloaded seg3 rows', async () =>
    page.evaluate((evID) =>
      !!document.querySelector(`#rail-history .rhs[data-rid="${evID}"]`) &&
      window.WsRailHistory.stats().residentRows <= 200,
    seg3FirstID)
  );
  const afterReload = await stats(page);
  assert.ok(afterReload.residentRows <= 200, `residentRows after gap reload ${afterReload.residentRows} <= 200`);
  assert.equal(
    await page.locator(`#rail-history .rhs[data-rid="${selectedID}"]`).count(),
    1,
    'selected row still survives after gap reload'
  );

  // Hiding the panel keeps connected DOM accounted in wsResidencyLedger while releasing leases.
  const otherBeforeHide = await page.evaluate(() => window.wsResidencyLedger.snapshot().connectedNodes.other);
  await page.locator('[data-rail-history-close]').click();
  await page.locator('#rail-history').waitFor({ state: 'hidden' });
  const afterHide = await page.evaluate(() => window.wsResidencyLedger.snapshot());
  assert.equal(
    afterHide.connectedNodes.other,
    otherBeforeHide,
    'hiding panel keeps connected history DOM accounted in residency ledger'
  );
  assert.equal(
    afterHide.protectedResidency.leases.filter((l) => l.surface === 'other').length,
    0,
    'hiding panel releases history leases'
  );
}

async function runDeepLinkReadOnlyInShellAndNoHydration(page) {
  const coldID = 'colddeep01';
  const clickID = 'coldclick02';
  const conflictID = 'coldconf03';
  const historyRequests = [];
  page.on('request', (req) => {
    if (req.url().includes('/rail/history')) historyRequests.push(req.url());
  });

  // 1. Deep link directly to an unloaded archived ID.
  await page.goto(base + '/s/' + coldID);
  await page.locator('#r-rail .rs[data-rid="hotmain01"]').waitFor();
  await until(page, 'deep-linked archived iframe loaded read-only', async () => {
    for (const f of page.frames()) {
      if (f === page.mainFrame()) continue;
      try {
        const info = await f.evaluate(() => ({
          rid: document.documentElement.getAttribute('data-rid'),
          canEdit: document.documentElement.hasAttribute('data-can-edit-settings'),
          hosted: document.documentElement.hasAttribute('data-hosted'),
          text: document.getElementById('convo')?.textContent || '',
        }));
        if (info.rid === coldID && info.text.includes('cold deep transcript')) {
          assert.equal(info.canEdit, false, 'cold archived page is read-only (no data-can-edit-settings)');
          assert.equal(info.hosted, false, 'cold archived page is not hosted');
          return true;
        }
      } catch {
        // Frame still navigating.
      }
    }
    return false;
  });

  // Deep linking must NOT fetch /rail/history, adopt runners, or wake trees.
  assert.equal(historyRequests.length, 0, 'deep link does not call /rail/history');
  const sAfterDeep = await ctrl('/stats');
  assert.ok(sAfterDeep.coldReaderCalls >= 1, 'server coldReader served deep link');
  assert.equal(sAfterDeep.adopted.length, 0, 'deep link never adopts runner');
  assert.equal(sAfterDeep.detached.length, 0, 'deep link never detaches runner');

  // 2. Open history panel -> listing cold rows must NOT call coldReader, read registrations, or hydrate runners.
  const statsBeforeList = await ctrl('/stats');
  await openHistoryPanel(page);
  await until(page, 'history list loaded with coldclick02', async () =>
    (await page.locator(`#rail-history .rhs[data-rid="${clickID}"]`).count()) === 1
  );
  const statsAfterList = await ctrl('/stats');
  assert.equal(statsAfterList.coldReaderCalls, statsBeforeList.coldReaderCalls, 'listing cold rows never calls coldReader');
  assert.equal(statsAfterList.coldReadsLoads, statsBeforeList.coldReadsLoads, 'listing cold rows never loads cold transcripts');
  assert.equal(statsAfterList.registrationReads, statsBeforeList.registrationReads, 'listing cold rows never reads registration files');
  assert.equal(statsAfterList.factsCollected, statsBeforeList.factsCollected, 'listing cold rows never collects archive facts');
  assert.equal(statsAfterList.adopted.length, 0, 'listing cold rows never adopts runner');
  assert.equal(statsAfterList.detached.length, 0, 'listing cold rows never detaches runner');

  // 3. Clicking a normal history row opens via in-shell path (top-level document stays intact).
  await page.evaluate(() => {
    window.__wsStayInShell = true;
  });
  await page.locator(`#rail-history .rhs[data-rid="${clickID}"] a.rhs-open`).click();
  await until(page, 'in-shell navigation updated pathname and selected row', async () =>
    page.evaluate((id) => {
      if (window.__wsStayInShell !== true) throw new Error('unexpected full page reload on in-shell click');
      const row = document.querySelector(`#rail-history .rhs[data-rid="${id}"]`);
      return location.pathname === '/s/' + id && !!row && row.classList.contains('cur');
    }, clickID)
  );
  await until(page, 'clicked cold row iframe loaded read-only', async () => {
    for (const f of page.frames()) {
      if (f === page.mainFrame()) continue;
      try {
        const info = await f.evaluate(() => ({
          rid: document.documentElement.getAttribute('data-rid'),
          canEdit: document.documentElement.hasAttribute('data-can-edit-settings'),
          text: document.getElementById('convo')?.textContent || '',
        }));
        if (info.rid === clickID && info.text.includes('cold click transcript')) {
          assert.equal(info.canEdit, false, 'clicked cold row is read-only');
          return true;
        }
      } catch {}
    }
    return false;
  });
  assert.equal(await page.evaluate(() => window.__wsStayInShell), true, 'normal history row navigated in-shell');

  // 4. Conflict row uses ?copy=archive and triggers a normal full-shell load.
  await Promise.all([
    page.waitForNavigation({ url: (u) => u.pathname === '/s/' + conflictID && u.search === '?copy=archive' }),
    page.locator(`#rail-history .rhs[data-rid="${conflictID}"] a.rhs-open`).click(),
  ]);
  assert.equal(await page.evaluate(() => window.__wsStayInShell === undefined), true, 'conflict row ?copy=archive performed full shell load');
}

async function runPromoteSSEResilienceAndSinceCatchup(page) {
  await page.goto(base + '/s/hotmain01');
  await page.locator('#r-rail .rs[data-rid="hotmain01"]').waitFor();

  await openHistoryPanel(page);
  await until(page, 'page 1 loaded (50 rows)', async () => (await stats(page)).residentRows === 50);

  // Load page 2 as well so multiple pages are resident (100 rows total, still more unloaded).
  await page.locator('[data-rail-history-more]').click();
  await until(page, 'page 2 loaded (100 rows)', async () => (await stats(page)).residentRows === 100);

  // Snapshot page 2 first row ID and range bounds (newest row + oldest row in resident slots).
  const initialMeta = await page.evaluate(() => {
    const seg2 = document.querySelector('#rail-history .rhist-seg[data-seg="2"]');
    const rows = [...document.querySelectorAll('#rail-history .rhs')];
    return {
      firstID: rows[0].getAttribute('data-rid'),
      firstAct: Number(rows[0].getAttribute('data-act')),
      lastAct: Number(rows[rows.length - 1].getAttribute('data-act')),
      seg2Nodes: [...seg2.querySelectorAll('.rhs')].map((n) => n.getAttribute('data-rid')),
      promoteTargetID: rows[1].getAttribute('data-rid'),
    };
  });

  // 1. Hot rail SSE update during pagination keeps loaded history intact.
  await ctrl('/hot-update?id=hotmain01&label=HotUpdatedViaSSE', 'POST');
  await until(page, 'hot rail SSE update landed', async () =>
    (await page.locator('#r-rail .rs[data-rid="hotmain01"]').textContent()).includes('HotUpdatedViaSSE')
  );
  assert.equal((await stats(page)).residentRows, 100, 'SSE hot rail update kept all 100 loaded history rows');

  // 2. Promote an archived session via POST /meta/session-promote while panel is open.
  const promID = initialMeta.promoteTargetID;
  await ctrl('/promote?id=' + encodeURIComponent(promID), 'POST');
  await until(page, 'promoted row disappears from history and appears in hot rail', async () => {
    const inHist = await page.locator(`#rail-history .rhs[data-rid="${promID}"]`).count();
    const inHot = await page.locator(`#r-rail .rs[data-rid="${promID}"]`).count();
    return inHist === 0 && inHot === 1;
  });
  // Verify the rest of page 2 stayed intact.
  const remainingSeg2 = await page.evaluate(() =>
    [...document.querySelectorAll('#rail-history .rhist-seg[data-seg="2"] .rhs')].map((n) => n.getAttribute('data-rid'))
  );
  assert.deepEqual(remainingSeg2, initialMeta.seg2Nodes, 'page 2 rows remained intact after promotion');

  // 3. Newly archived session OUTSIDE resident range (older than tail) does NOT appear via since catch-up;
  //    newly archived session INSIDE resident range appears via since catch-up.
  //    Seed outside-range first so once inside-range appears via catch-up, seq has covered both commits.
  const midAct = Math.floor((initialMeta.firstAct + initialMeta.lastAct) / 2);
  const lowAct = initialMeta.lastAct - 50000;
  await ctrl(`/archive-new?id=newoutrange1&bucket=20261210&act=${lowAct}&label=OutsideRangeRow`, 'POST');
  await ctrl(`/archive-new?id=newinrange1&bucket=20261212&act=${midAct}&label=InsideRangeRow`, 'POST');

  await until(page, 'since catch-up inserts in-range archived session', async () =>
    (await page.locator('#rail-history .rhs[data-rid="newinrange1"]').count()) === 1 &&
    (await page.locator('[data-rail-history-list]').getAttribute('aria-busy')) === 'false'
  );
  assert.equal(
    await page.locator('#rail-history .rhs[data-rid="newoutrange1"]').count(),
    0,
    'out-of-range newly archived session does not appear via since catch-up'
  );

  // 4. Newly archived session NEWER than the resident head inserts at the top of the list.
  const highAct = initialMeta.firstAct + 60000;
  await ctrl(`/archive-new?id=newtophead1&bucket=20261212&act=${highAct}&label=TopHeadRow`, 'POST');
  await until(page, 'since catch-up inserts newer-than-head archived session at top', async () =>
    (await page.locator('#rail-history .rhs[data-rid="newtophead1"]').count()) === 1 &&
    (await page.locator('[data-rail-history-list]').getAttribute('aria-busy')) === 'false'
  );
  const afterTopRows = await rowIds(page);
  assert.equal(afterTopRows[0].id, 'newtophead1', 'newer-than-head since row appears at top of list');

  // 5. Stale/lower seq with more=false must not throw "Stalled history cursor" or regress model.seq.
  let spoofedOnce = false;
  await page.route('**/rail/history?since=*', async (route) => {
    if (!spoofedOnce) {
      spoofedOnce = true;
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ state: 'ok', rows: [], more: false, seq: 1 }),
      });
    }
    return route.continue();
  });
  const fetchesBeforeStale = (await stats(page)).fetches;
  await ctrl(`/archive-new?id=staleskip01&bucket=20261212&act=${highAct + 1000}&label=StaleSkip`, 'POST');
  await until(page, 'spoofed low-seq since reply settled without stalled error', async () =>
    spoofedOnce && (await page.locator('[data-rail-history-list]').getAttribute('aria-busy')) === 'false'
  );
  await page.unroute('**/rail/history?since=*');
  assert.equal(
    await page.evaluate(() => {
      const p = document.getElementById('rail-history');
      return {
        status: p.querySelector('[data-rail-history-status]').textContent,
        retry: p.querySelector('[data-rail-history-more]').textContent === p.dataset.strRetry,
      };
    }).then((s) => s.retry),
    false,
    'more=false with seq<=model.seq does not enter stalled retry state'
  );
  assert.equal((await stats(page)).fetches, fetchesBeforeStale + 1, 'no tight catchUp retry loop after stale seq reply');

  // A subsequent archive advances #r-rhseq and delivers both rows cleanly.
  await ctrl(`/archive-new?id=afterstale1&bucket=20261212&act=${highAct + 2000}&label=AfterStale`, 'POST');
  await until(page, 'subsequent since delivers afterstale1 and staleskip01', async () =>
    (await page.locator('#rail-history .rhs[data-rid="afterstale1"]').count()) === 1 &&
    (await page.locator('#rail-history .rhs[data-rid="staleskip01"]').count()) === 1
  );
}

async function runEmptyArchiveThenSinceInsert(page) {
  await page.goto(base + '/s/hotmain01');
  await page.locator('#r-rail .rs[data-rid="hotmain01"]').waitFor();

  await openHistoryPanel(page);
  await until(page, 'empty archive panel reaches exhausted state', async () =>
    page.evaluate(() => {
      const p = document.getElementById('rail-history');
      const btn = p.querySelector('[data-rail-history-more]');
      const st = p.querySelector('[data-rail-history-status]');
      return window.WsRailHistory.stats().residentRows === 0 && btn.hidden === true && st.textContent === p.dataset.strExhausted;
    })
  );

  const act1 = Date.UTC(2026, 11, 12, 20, 0, 0);
  await ctrl(`/archive-new?id=emptyfirst1&bucket=20261212&act=${act1}&label=FirstAfterEmpty`, 'POST');
  await until(page, 'since populates empty exhausted panel with first archived row', async () =>
    (await page.locator('#rail-history .rhs[data-rid="emptyfirst1"]').count()) === 1 &&
    (await stats(page)).residentRows === 1
  );

  const act2 = Date.UTC(2026, 11, 11, 20, 0, 0);
  await ctrl(`/archive-new?id=emptyolder1&bucket=20261211&act=${act2}&label=OlderAfterEmpty`, 'POST');
  await until(page, 'since appends older archived row when exhausted', async () =>
    (await page.locator('#rail-history .rhs[data-rid="emptyolder1"]').count()) === 1 &&
    (await stats(page)).residentRows === 2
  );
  const rows = await rowIds(page);
  assert.deepEqual(rows.map((r) => r.id), ['emptyfirst1', 'emptyolder1'], 'empty exhausted panel orders since rows newest-first');
}

async function runKeyboardNavigationAndFocus(page) {
  await page.goto(base + '/s/hotmain01');
  await page.locator('#r-rail .rs[data-rid="hotmain01"]').waitFor();

  const toggle = page.locator('[data-rail-history-toggle]');
  await toggle.focus();
  await page.keyboard.press('Enter');
  await page.locator('#rail-history:not([hidden])').waitFor();
  await until(page, 'first page loaded after keyboard open', async () => (await stats(page)).residentRows === 50);

  // Close button gets focus on open.
  assert.equal(
    await page.evaluate(() => document.activeElement?.hasAttribute('data-rail-history-close')),
    true,
    'opening panel moves focus to close button'
  );

  // Escape closes panel and returns focus to toggle.
  await page.keyboard.press('Escape');
  await page.locator('#rail-history').waitFor({ state: 'hidden' });
  assert.equal(
    await page.evaluate(() => document.getElementById('rail-history')?.hasAttribute('hidden')),
    true,
    'panel has hidden attribute after Escape'
  );
  assert.equal(
    await page.evaluate(() => document.activeElement?.hasAttribute('data-rail-history-toggle')),
    true,
    'Escape returns focus to toggle button'
  );

  // Re-open with Space, focus Load More, trigger with Enter -> Load More keeps focus while loading and after.
  await page.keyboard.press('Space');
  await page.locator('#rail-history:not([hidden])').waitFor();
  const more = page.locator('[data-rail-history-more]');
  await more.focus();
  await page.keyboard.press('Enter');
  await until(page, 'page 2 loaded (100 rows)', async () => (await stats(page)).residentRows === 100);
  assert.equal(
    await page.evaluate(() => document.activeElement?.hasAttribute('data-rail-history-more')),
    true,
    'Load More keeps focus after non-exhausted page'
  );

  // Trigger final Load More -> exhausted hides Load More and moves focus to status.
  await page.keyboard.press('Enter');
  await until(page, 'exhausted after page 3 (110 rows)', async () =>
    (await stats(page)).residentRows === 110 && (await more.isHidden())
  );
  assert.equal(
    await page.evaluate(() => document.activeElement?.hasAttribute('data-rail-history-status')),
    true,
    'Exhausted Load More moves focus to status region'
  );
}

const scenarios = {
  FirstPagePaginationDedupRetryAndIndexing: runFirstPagePaginationDedupRetryAndIndexing,
  AppendOnlyDomPatching: runAppendOnlyDomPatching,
  ResidencyCapProtectionGapReloadAndLedger: runResidencyCapProtectionGapReloadAndLedger,
  DeepLinkReadOnlyInShellAndNoHydration: runDeepLinkReadOnlyInShellAndNoHydration,
  PromoteSSEResilienceAndSinceCatchup: runPromoteSSEResilienceAndSinceCatchup,
  KeyboardNavigationAndFocus: runKeyboardNavigationAndFocus,
  EmptyArchiveThenSinceInsert: runEmptyArchiveThenSinceInsert,
};

(async () => {
  const fn = scenarios[scenario];
  if (!fn) {
    throw new Error('unknown scenario: ' + scenario);
  }
  const browser = await chromium.launch({ headless: true });
  try {
    const { ctx, page, errors } = await newContextAndPage(browser);
    await fn(page);
    assert.deepEqual(errors, [], 'zero uncaught page errors');
    await ctx.close();
    console.log('rail history browser scenario passed:', scenario);
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
