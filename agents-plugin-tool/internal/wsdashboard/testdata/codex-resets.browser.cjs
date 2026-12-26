// End-to-end headless Chromium verification of the Codex reset credits triggers
// and modal inside the Plan Usage popover (single/multi-slot slot_id wiring,
// manual refresh header, modal focus trap & Escape layering, WsHoldConfirm 1500ms
// bar, busy gating, reset_credits_not_loaded re-fetch, and usage live update).
//
// Usage:
//   WS_PLAYWRIGHT_MODULE=/path/to/playwright node testdata/codex-resets.browser.cjs
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');

const css = [
  readAssetSource('wswhiteboard', 'page.css'),
  readAssetSource('wsdashboard', 'dashboard.css'),
  readAssetSource('wsdashboard', 'dashboard-ide-shell.css'),
  readAssetSource('wsdashboard', 'usage.css'),
].join('\n');
const scripts = ['hold-confirm.js', 'ws-input.js', 'rail.js', 'usage.js', 'dashboard.js']
  .map(p => readAssetSource('wsdashboard', p));
const enTable = JSON.parse(fs.readFileSync(path.join(__dirname, '..', '..', 'wsi18n', 'tables', 'en.json'), 'utf8'));

const AT = Date.UTC(2026, 11, 6, 12, 0);
const R5 = AT + 3 * 3600000;
const R7 = AT + 5 * 86400000;

function win(p5, p7, asOf = AT) {
  return [
    { kind: 'five_hour', percent: p5, asOf, resetsAt: R5 },
    { kind: 'seven_day', percent: p7, asOf, resetsAt: R7 },
  ];
}

function buildHtml(theme) {
  return `<!doctype html><html data-theme="${theme}" data-mode="index" data-shell data-sysopen><head><style>${css}</style><style>
    body { margin: 0; background: var(--wb-bg); color: var(--wb-fg); min-height: 100vh; }
    .rail { position: fixed; top: 0; left: -300px; width: 260px; }
  </style></head><body>
    <div class="dwrap"><div class="top"></div></div>
    <aside class="rail" id="rail"><div id="r-rail"></div></aside>
    <footer class="shell-bottom" id="shell-bottom" role="contentinfo">
      <div class="bot-left" id="slot-bot-left"></div>
      <div class="bot-center" id="slot-bot-center"><span class="talert" id="talert" hidden></span></div>
      <div class="bot-right" id="slot-bot-right">
        <button class="usage-toggle" type="button" aria-label="Plan usage" aria-expanded="false"></button>
      </div>
    </footer>
  </body></html>`;
}

function createDeferred() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}

async function mountPage(context, { theme = 'dark', viewport = { width: 1280, height: 900 }, slots = {}, usagePayload, onResetGet, onConsumePost, useClock = false }) {
  const page = await context.newPage();
  await page.setViewportSize(viewport);
  const errors = [];
  page.on('pageerror', err => errors.push(err.message));

  if (useClock) await page.clock.install({ time: AT });

  const requests = [];
  await page.route('http://codex.test/**', async route => {
    const req = route.request();
    const u = new URL(req.url());
    const p = u.pathname + u.search;
    requests.push({ method: req.method(), path: p, headers: req.headers(), body: req.postData() });

    if (u.pathname === '/index.html') {
      return route.fulfill({ status: 200, contentType: 'text/html', body: buildHtml(theme) });
    }
    if (u.pathname === '/api/bootstrap') {
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ account_switcher: true }) });
    }
    if (u.pathname === '/api/account/status') {
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ loopback_peer: true, slots, harness_auth: [], conversations: [] }) });
    }
    if (u.pathname === '/api/account/slots/switch') {
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ queued_count: 0 }) });
    }
    if (u.pathname === '/rail/usage') {
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(usagePayload) });
    }
    if (u.pathname === '/rail/usage/codex-resets') {
      const res = await onResetGet(u, req);
      return route.fulfill({ status: res.status || 200, contentType: 'application/json', body: JSON.stringify(res.body) });
    }
    if (u.pathname === '/rail/usage/codex-resets/consume') {
      const body = JSON.parse(req.postData() || '{}');
      const res = await onConsumePost(body, req);
      return route.fulfill({ status: res.status || 200, contentType: 'application/json', body: JSON.stringify(res.body) });
    }
    return route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
  });

  await page.addInitScript(({ i18n, nowMs, fakeClock }) => {
    window.WsTextFile = Object.fromEntries([
      'isValidTextAttachmentName', 'textAttachmentBaseName', 'cleanTextFileName',
      'countTextFileLines', 'decodeUtf8PrefixTrimmed', 'decodeUtf8Fatal',
      'parseTextBlocks', 'stripTextBlocks', 'planSendTextBudget', 'skipTextFile',
    ].map(name => [name, () => '']));
    window.wsI18n = { lang: 'en', t: i18n };
    window.wsT = function (key, ...args) {
      if (!Object.prototype.hasOwnProperty.call(window.wsI18n.t, key)) throw new Error('missing i18n: ' + key);
      return window.wsI18n.t[key].replace(/\{(\d+)\}/g, (m, i) => (i < args.length ? String(args[i]) : m));
    };
    window.wsTn = key => key;
    window.WebSocket = undefined;
    if (!fakeClock) {
      const t0 = performance.now();
      Date.now = () => nowMs + Math.round(performance.now() - t0);
    }
  }, { i18n: enTable, nowMs: AT, fakeClock: useClock });

  await page.goto('http://codex.test/index.html', { waitUntil: 'domcontentloaded' });
  for (const src of scripts) await page.addScriptTag({ content: src });
  assert.deepEqual(errors, [], 'script init errors');
  await page.locator('.usage-toggle .usage-harness .hb[data-h="codex"]').waitFor({ state: 'attached' });
  return { page, errors, requests };
}

async function openPopover(page) {
  await page.locator('.usage-toggle').click();
  const pop = page.locator('.usage-pop');
  await pop.waitFor({ state: 'visible' });
  return pop;
}

async function pressBtn(page, locator) {
  const box = await locator.boundingBox();
  assert.ok(box && box.width > 0 && box.height > 0, 'target has bounding box');
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, colorScheme: 'dark', serviceWorkers: 'block' });

    // 1. Single-account fallback ("default") & sole named slot ("sole-id"), refresh header, empty & error banners.
    {
      let mode = 'empty';
      const { page, errors, requests } = await mountPage(context, {
        slots: {},
        usagePayload: {
          warnPercent: 80, critPercent: 95,
          entries: [{ harness: 'codex', plan: 'pro', source: 'via Codex CLI', asOf: AT, windows: win(44, 21) }],
        },
        onResetGet: u => {
          if (mode === 'auth_expired') {
            return { body: { slot_id: u.searchParams.get('slot_id'), available_count: 0, error_code: 'auth_expired', status_code: 401, credits: [] } };
          }
          if (mode === 'api_key') {
            return { body: { slot_id: u.searchParams.get('slot_id'), available_count: 0, error_code: 'api_key_mode', status_code: 200, credits: [] } };
          }
          return { body: { slot_id: u.searchParams.get('slot_id'), available_count: 0, fetched_at: AT, credits: [] } };
        },
        onConsumePost: () => ({ body: {} }),
      });
      const pop = await openPopover(page);
      const trigger = pop.locator('.up-hr[data-k="codex"] .up-rst-btn');
      assert.equal(await trigger.getAttribute('data-resets-slot-id'), 'default');
      await trigger.click();
      const dlg = pop.locator('.up-rm');
      await dlg.waitFor({ state: 'visible' });
      assert.equal(await dlg.locator('.up-rm-empty').textContent(), enTable['js.usage.rst_empty']);

      mode = 'auth_expired';
      await dlg.locator('.up-rm-refresh').click();
      await dlg.locator('.up-rm-msg').waitFor({ state: 'visible' });
      const refReq = requests.filter(r => r.path.startsWith('/rail/usage/codex-resets?')).at(-1);
      assert.equal(refReq.path, '/rail/usage/codex-resets?slot_id=default&refresh=1');
      assert.equal(refReq.headers['x-ws-usage-refresh'], '1');
      assert.ok((await dlg.locator('.up-rm-msg').textContent()).includes('Codex session expired'));

      mode = 'api_key';
      await dlg.locator('.up-rm-refresh').click();
      await page.waitForFunction(() => document.querySelector('.up-rm-msg')?.textContent.includes('API key mode'));
      assert.deepEqual(errors, []);
      await page.close();
    }

    // 2. Single non-default slot ("work-solo") uses exact slot_id.
    {
      const { page, errors, requests } = await mountPage(context, {
        slots: { codex: [{ id: 'work-solo', harness: 'codex', label: 'Work Solo', active: true }] },
        usagePayload: {
          warnPercent: 80, critPercent: 95,
          entries: [{ harness: 'codex', plan: 'pro', source: 'via Codex CLI', asOf: AT, windows: win(12, 18) }],
        },
        onResetGet: u => ({ body: { slot_id: u.searchParams.get('slot_id'), available_count: 0, fetched_at: AT, credits: [] } }),
        onConsumePost: () => ({ body: {} }),
      });
      const pop = await openPopover(page);
      const trigger = pop.locator('.up-hr[data-k="codex"] .up-rst-btn');
      assert.equal(await trigger.getAttribute('data-resets-slot-id'), 'work-solo');
      await trigger.click();
      await pop.locator('.up-rm-empty').waitFor({ state: 'visible' });
      assert.equal(requests.find(r => r.path.startsWith('/rail/usage/codex-resets?')).path, '/rail/usage/codex-resets?slot_id=work-solo');
      assert.deepEqual(errors, []);
      await page.close();
    }

    // 3. Multi-slot exact slot_id, nocache preservation, modal accessibility/focus/Escape,
    //    1500ms holdbar cancellation + busy gating + consume live update + error/outcome handling.
    {
      const usagePayload = {
        warnPercent: 80, critPercent: 95,
        entries: [{ harness: 'codex', plan: 'pro', source: 'via Codex CLI', asOf: AT, windows: win(84, 52) }],
        slotPreviews: { codex: { team: { asOf: AT - 600000, windows: win(65, 22, AT - 600000), samples: [] } } },
        codex_reset_credits: { team: { available_count: 2, fetched_at: AT } },
      };
      let consumeGate = null;
      let getCount = 0;
      let nextConsumeMode = 'redeemed';
      const { page, errors, requests } = await mountPage(context, {
        useClock: true,
        slots: {
          codex: [
            { id: 'default', harness: 'codex', label: 'Personal', active: true, implicit: true },
            { id: 'team', harness: 'codex', label: 'Team Work', active: false },
            { id: 'spare', harness: 'codex', label: 'Spare Cold', active: false },
          ],
        },
        usagePayload,
        onResetGet: u => {
          getCount++;
          const sid = u.searchParams.get('slot_id');
          if (sid === 'spare') {
            return {
              body: {
                slot_id: 'spare',
                available_count: 2,
                fetched_at: String(AT),
                status_code: 200,
                credits: [
                  {
                    credit_id: 'cred_1',
                    status: 'available',
                    title: '5h & 7d reset',
                    description: 'Reset rate-limit counters',
                    granted_at: AT - 3600000,
                    expires_at: String(AT + 7 * 86400000),
                    windows_reset: ['five_hour', { kind: 'seven_day' }],
                  },
                  {
                    credit_id: 'cred_2',
                    status: 'available',
                    title: 'Spare fallback credit',
                    granted_at: AT - 7200000,
                    windows_reset: ['five_hour'],
                  },
                ],
              },
            };
          }
          return { body: { slot_id: sid, available_count: 0, fetched_at: AT, credits: [] } };
        },
        onConsumePost: async body => {
          if (consumeGate) await consumeGate.promise;
          if (nextConsumeMode === 'not_loaded') {
            nextConsumeMode = 'redeemed';
            return { status: 409, body: { error: 'reset_credits_not_loaded' } };
          }
          if (nextConsumeMode === 'nothing') {
            return {
              body: {
                outcome: 'nothingToReset',
                resets: {
                  slot_id: body.slot_id,
                  available_count: 2,
                  fetched_at: AT + 4000,
                  credits: [
                    { credit_id: 'cred_1', status: 'available', title: '5h & 7d reset', granted_at: AT - 3600000, windows_reset: ['five_hour', 'seven_day'] },
                    { credit_id: 'cred_2', status: 'available', title: 'Spare fallback credit', granted_at: AT - 7200000, windows_reset: ['five_hour'] },
                  ],
                },
                usage: usagePayload,
              },
            };
          }
          return {
            body: {
              outcome: 'redeemed',
              resets: {
                slot_id: body.slot_id,
                available_count: 1,
                fetched_at: AT + 5000,
                credits: [
                  { credit_id: 'cred_1', status: 'redeemed', title: '5h & 7d reset', granted_at: AT - 3600000, windows_reset: ['five_hour', 'seven_day'] },
                  { credit_id: 'cred_2', status: 'available', title: 'Spare fallback credit', granted_at: AT - 7200000, windows_reset: ['five_hour'] },
                ],
              },
              usage: {
                warnPercent: 80, critPercent: 95,
                entries: [{ harness: 'codex', plan: 'pro', source: 'via Codex CLI', asOf: AT + 5000, windows: win(5, 8, AT + 5000) }],
                slotPreviews: usagePayload.slotPreviews,
              },
            },
          };
        },
      });

      const pop = await openPopover(page);
      const teamRow = pop.locator('.up-acct-row[data-slot-harness="codex"][data-slot-id="team"]');
      const spareRow = pop.locator('.up-acct-row[data-slot-harness="codex"][data-slot-id="spare"]');
      assert.equal(await teamRow.locator('.up-rst-btn').getAttribute('data-resets-count'), '2');
      assert.equal(await spareRow.locator('.up-acct-nocache').textContent(), enTable['js.usage.preview_no_cache']);

      // Clicking unprobed spare trigger fetches slot_id=spare (not default) and never triggers slot switch.
      const spareTrigger = spareRow.locator('.up-rst-btn');
      await spareTrigger.click();
      const dlg = pop.locator('.up-rm');
      await dlg.locator('.up-rm-card[data-credit-id="cred_1"]').waitFor({ state: 'visible' });
      assert.equal(requests.filter(r => r.path.startsWith('/api/account/slots/switch')).length, 0);
      assert.equal(requests.find(r => r.path.startsWith('/rail/usage/codex-resets?')).path, '/rail/usage/codex-resets?slot_id=spare');
      assert.equal(await dlg.getAttribute('role'), 'dialog');
      assert.equal(await dlg.getAttribute('aria-modal'), 'true');
      assert.equal(await spareTrigger.getAttribute('data-resets-count'), '2');
      const cardMeta = await dlg.locator('.up-rm-card[data-credit-id="cred_1"] .up-rm-card-meta').textContent();
      assert.ok(cardMeta.includes('5h limit') && cardMeta.includes('Weekly limit'), cardMeta);
      assert.equal(await dlg.evaluate(el => /sk-|acct_secret|Bearer/.test(el.textContent)), false);

      // Geometry / clipping check inside modal and popover.
      const overflow = await pop.evaluate(el => {
        const bad = [];
        for (const n of el.querySelectorAll('.up-acct-name, .up-nc .up-nc-r, .up-rm-title')) {
          if (n.clientWidth > 0 && n.scrollWidth > n.clientWidth + 1) bad.push(n.textContent);
        }
        return bad;
      });
      assert.deepEqual(overflow, [], 'zero text clipping in popover and modal');

      // Focus trap: Shift+Tab from first focusable wraps to last button inside dialog; Tab wraps forward.
      await dlg.locator('.up-rm-refresh').focus();
      await page.keyboard.press('Shift+Tab');
      const wrappedBack = await page.evaluate(() => document.activeElement?.getAttribute('data-credit-id'));
      assert.equal(wrappedBack, 'cred_2', 'Shift+Tab wraps from first element to last dialog control');
      await page.keyboard.press('Tab');
      const wrappedFwd = await page.evaluate(() => document.activeElement?.classList.contains('up-rm-refresh'));
      assert.equal(wrappedFwd, true, 'Tab wraps from last element to first dialog control');

      // Escape closes modal cleanly without closing popover and restores focus to spare trigger.
      await page.keyboard.press('Escape');
      await page.waitForFunction(() => document.querySelector('.up-rm-backdrop')?.hidden === true);
      assert.equal(await pop.isVisible(), true, 'Escape from modal keeps popover open');
      assert.equal(await page.evaluate(() => document.activeElement?.getAttribute('data-resets-slot-id')), 'spare');

      // Backdrop click closes modal without closing popover; clicking inside dialog keeps it open.
      await spareTrigger.click();
      await dlg.locator('.up-rm-card[data-credit-id="cred_1"]').waitFor({ state: 'visible' });
      await dlg.locator('.up-rm-title').click();
      assert.equal(await dlg.isVisible(), true);
      await pop.locator('.up-rm-backdrop').click({ position: { x: 4, y: 4 } });
      await page.waitForFunction(() => document.querySelector('.up-rm-backdrop')?.hidden === true);
      assert.equal(await pop.isVisible(), true);

      // Re-open for WsHoldConfirm interaction tests.
      await spareTrigger.click();
      const btn1 = dlg.locator('.up-rm-redeem[data-credit-id="cred_1"]');
      const btn2 = dlg.locator('.up-rm-redeem[data-credit-id="cred_2"]');
      await btn1.waitFor({ state: 'visible' });

      // Early release (< 1500ms): zero consume POSTs, shows short-hold hint.
      await pressBtn(page, btn1);
      await page.clock.runFor(450);
      await page.mouse.up();
      await dlg.locator('.up-rm-msg.is-hint').waitFor({ state: 'visible' });
      assert.equal(requests.filter(r => r.path.includes('/consume')).length, 0);

      // Direct retry after early release must complete exactly one POST.
      // Error outcome 409 reset_credits_not_loaded re-fetches GET snapshot automatically.
      const beforeGets = getCount;
      nextConsumeMode = 'not_loaded';
      await pressBtn(page, btn1);
      await page.clock.runFor(1600);
      await page.mouse.up();
      await page.waitForFunction(() => document.querySelector('.up-rm-msg')?.textContent.includes('Account credentials changed'));
      assert.equal(getCount, beforeGets + 1, 'reset_credits_not_loaded triggers automatic re-fetch');
      assert.equal(requests.filter(r => r.path.includes('/consume')).length, 1);

      // Pointerleave mid-hold cancels cleanly.
      await pressBtn(page, btn1);
      await page.clock.runFor(450);
      const headerBox = await dlg.locator('.up-rm-title').boundingBox();
      await page.mouse.move(headerBox.x + 3, headerBox.y + 3);
      await page.clock.runFor(200);
      await page.mouse.up();
      assert.equal(requests.filter(r => r.path.includes('/consume')).length, 1);

      // Window blur mid-hold cancels cleanly.
      await pressBtn(page, btn1);
      await page.clock.runFor(450);
      await page.evaluate(() => window.dispatchEvent(new Event('blur')));
      await page.mouse.up();
      assert.equal(requests.filter(r => r.path.includes('/consume')).length, 1);

      // Escape mid-hold cancels hold WITHOUT closing modal or popover!
      await pressBtn(page, btn1);
      await page.clock.runFor(450);
      await page.keyboard.press('Escape');
      await page.mouse.up();
      assert.equal(await dlg.isVisible(), true, 'Escape during hold keeps modal open');
      assert.equal(await pop.isVisible(), true, 'Escape during hold keeps popover open');
      assert.equal(requests.filter(r => r.path.includes('/consume')).length, 1);

      // Non-redeemed outcome: nothingToReset preserves credit and warns user.
      nextConsumeMode = 'nothing';
      await pressBtn(page, btn1);
      await page.clock.runFor(1600);
      await page.mouse.up();
      await page.waitForFunction(() => document.querySelector('.up-rm-msg')?.textContent.includes('Nothing to reset'));
      assert.equal(await spareTrigger.getAttribute('data-resets-count'), '2');

      // Full >=1500ms hold with deterministic in-flight busy gating -> redeemed live update!
      nextConsumeMode = 'redeemed';
      consumeGate = createDeferred();
      await pressBtn(page, btn1);
      await page.clock.runFor(1600);
      await page.mouse.up();
      await page.waitForFunction(() => document.querySelector('.up-rm-redeem[data-credit-id="cred_1"]')?.disabled === true);
      assert.equal(await btn2.isDisabled(), true, 'sibling credit disabled while redeeming');
      assert.equal(await dlg.locator('.up-rm-refresh').isDisabled(), true, 'refresh button disabled while redeeming');
      assert.ok((await btn1.textContent()).includes('Redeeming'));

      // Finish POST consume and verify modal badge + parent usage bars update.
      consumeGate.resolve();
      consumeGate = null;
      await page.waitForFunction(() => document.querySelector('.up-rm-msg')?.textContent.includes('Credit redeemed'));
      const consumeReqs = requests.filter(r => r.path === '/rail/usage/codex-resets/consume');
      assert.equal(consumeReqs.length, 3);
      assert.deepEqual(JSON.parse(consumeReqs.at(-1).body), { slot_id: 'spare', credit_id: 'cred_1' });
      assert.equal(await spareTrigger.getAttribute('data-resets-count'), '1');
      assert.equal(await pop.locator('.up-rm-card[data-credit-id="cred_1"] .up-rm-redeem').count(), 0, 'redeemed card hides hold button');
      const liveCodex = page.locator('.usage-toggle .usage-harness .usage-meter[data-kind="five_hour"]').first();
      assert.match(await liveCodex.getAttribute('title'), /: 5%(;|$)/, 'parent bottom bar Codex usage updated from res.usage');
      assert.equal(await liveCodex.locator('.qm-fill').evaluate(e => e.style.getPropertyValue('--w')), '3px', 'parent bottom bar Codex meter fill follows res.usage');
      assert.deepEqual(errors, []);
      await page.close();
    }

    // 4. Narrow 360px mobile viewport & Light theme check: zero clipping and dialog fits within popover.
    {
      const lightCtx = await browser.newContext({ viewport: { width: 376, height: 820 }, colorScheme: 'light', serviceWorkers: 'block' });
      const { page, errors } = await mountPage(lightCtx, {
        theme: 'light',
        viewport: { width: 376, height: 820 },
        slots: { codex: [{ id: 'default', harness: 'codex', label: 'Default', active: true }] },
        usagePayload: {
          warnPercent: 80, critPercent: 95,
          entries: [{ harness: 'codex', plan: 'pro', source: 'via Codex CLI', asOf: AT, windows: win(50, 30) }],
        },
        onResetGet: u => ({
          body: {
            slot_id: u.searchParams.get('slot_id'),
            available_count: 1,
            fetched_at: AT,
            credits: [{ credit_id: 'm1', status: 'available', title: 'Mobile limit reset', windows_reset: ['five_hour', 'seven_day'] }],
          },
        }),
        onConsumePost: () => ({ body: {} }),
      });
      const pop = await openPopover(page);
      await pop.locator('.up-hr[data-k="codex"] .up-rst-btn').click();
      const dlg = pop.locator('.up-rm');
      await dlg.locator('.up-rm-card[data-credit-id="m1"]').waitFor({ state: 'visible' });
      const fits = await pop.evaluate(el => {
        const pr = el.getBoundingClientRect();
        const dr = el.querySelector('.up-rm').getBoundingClientRect();
        return dr.left >= pr.left - 1 && dr.right <= pr.right + 1 && dr.top >= pr.top - 1 && dr.bottom <= pr.bottom + 1;
      });
      assert.equal(fits, true, 'light/360px dialog fits inside popover bounds');
      assert.deepEqual(errors, []);
      await lightCtx.close();
    }

    console.log('Codex reset credits Chromium browser checks passed (single/multi-slot, accessibility, hold confirm, busy gating, live update, 360px light).');
  } finally {
    await browser.close();
  }
})();
