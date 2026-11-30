// Run by TestUsageTokenMatrixBrowser against a disposable fixture session.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);

function syntheticUsagePayload(now) {
  const bMs = 3 * 3600000;
  const weekMs = 7 * 86400000;
  const end3h = (Math.floor(now / bMs) + 1) * bMs;
  const start3h = end3h - 56 * bMs;

  const mkWeeks = (anchorEnd, model, mult) => {
    const out = [];
    for (let i = 0; i < 5; i++) {
      const s = anchorEnd - (5 - i) * weekMs;
      const e = s + weekMs;
      const f = (i + 1) * mult;
      const tot = { input: 18000 * f, output: 4200 * f, cacheRead: 250000 * f, cacheWrite: 15000 * f, turns: 5 * f };
      out.push({ startMs: s, endMs: e, current: i === 4, totals: tot, models: [{ model, ...tot }] });
    }
    return out;
  };
  const sumW = ws => ws.reduce((acc, w) => ({
    input: acc.input + w.totals.input,
    output: acc.output + w.totals.output,
    cacheRead: acc.cacheRead + w.totals.cacheRead,
    cacheWrite: acc.cacheWrite + w.totals.cacheWrite,
    turns: acc.turns + w.totals.turns,
  }), { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0 });

  const claudeW = mkWeeks(now + 2 * 86400000, 'claude-sonnet-4-5', 2);
  const codexW = mkWeeks(now + 3 * 86400000, 'gpt-5-codex', 1);
  const agyW = mkWeeks(now + 1 * 86400000, 'gemini-2.5-pro-extremely-long-variant-name-preview', 3);
  const werkW = mkWeeks(now, 'openai/gpt-5', 1);
  const piW = mkWeeks(now, 'anthropic/claude-opus-4-1', 1);

  const claude3h = [];
  for (let b = 0; b < 56; b += 4) {
    const t = { input: 5000, output: 1200, cacheRead: 140000, cacheWrite: 6000, turns: 3 };
    claude3h.push({ bucketStart: start3h + b * bMs, totals: t, models: [{ model: 'claude-sonnet-4-5', ...t }] });
  }
  const pi3h = [
    {
      bucketStart: start3h + 52 * bMs,
      totals: { input: 9000, output: 2400, cacheRead: 980000, cacheWrite: 21000, turns: 6 },
      models: [{ model: 'anthropic/claude-opus-4-1', input: 9000, output: 2400, cacheRead: 980000, cacheWrite: 21000, turns: 6 }]
    }
  ];

  const claude5Res = now + 3600000, claude7Res = now + 2 * 86400000;
  const codex5Res = now + 4500000, codex7Res = now + 3 * 86400000;
  return {
    entries: [
      {
        harness: 'claude',
        label: 'Claude',
        source: 'local',
        status: 'ok',
        asOf: now,
        windows: [
          { kind: 'five_hour', percent: 34, asOf: now, resetsAt: claude5Res },
          { kind: 'seven_day', percent: 48, asOf: now, resetsAt: claude7Res }
        ]
      },
      {
        harness: 'codex',
        label: 'Codex',
        source: 'local',
        status: 'ok',
        asOf: now,
        windows: [
          { kind: 'five_hour', percent: 18, asOf: now, resetsAt: codex5Res },
          { kind: 'seven_day', percent: 22, asOf: now, resetsAt: codex7Res }
        ]
      }
    ],
    history: {
      schema_version: 1,
      status: 'ok',
      samples: [
        { harness: 'claude', kind: 'five_hour', source: 'local', resetsAt: claude5Res, asOf: now - 3600000, percent: 20 },
        { harness: 'claude', kind: 'five_hour', source: 'local', resetsAt: claude5Res, asOf: now, percent: 34 },
        { harness: 'claude', kind: 'seven_day', source: 'local', resetsAt: claude7Res, asOf: now - 86400000, percent: 35 },
        { harness: 'claude', kind: 'seven_day', source: 'local', resetsAt: claude7Res, asOf: now, percent: 48 },
        { harness: 'codex', kind: 'five_hour', source: 'local', resetsAt: codex5Res, asOf: now - 3600000, percent: 10 },
        { harness: 'codex', kind: 'five_hour', source: 'local', resetsAt: codex5Res, asOf: now, percent: 18 },
        { harness: 'codex', kind: 'seven_day', source: 'local', resetsAt: codex7Res, asOf: now - 86400000, percent: 14 },
        { harness: 'codex', kind: 'seven_day', source: 'local', resetsAt: codex7Res, asOf: now, percent: 22 }
      ]
    },
    warnPercent: 80,
    critPercent: 95,
    tokenMatrix: {
      schemaVersion: 1,
      bucketMs: 3600000,
      bucket3hMs: bMs,
      retentionDays: 35,
      weeklyCount: 5,
      window3hStart: start3h - 8 * bMs,
      window3hEnd: end3h,
      harnesses: {
        claude: {
          harness: 'claude', resetAnchor: 'seven_day', resetsAt: now + 2 * 86400000,
          totals7d: claudeW[4].totals, totals35d: sumW(claudeW),
          models7d: claudeW[4].models, models35d: [{ model: 'claude-sonnet-4-5', ...sumW(claudeW) }],
          weeklyWindows: claudeW, buckets3h: claude3h
        },
        codex: {
          harness: 'codex', resetAnchor: 'seven_day', resetsAt: now + 3 * 86400000,
          totals7d: codexW[4].totals, totals35d: sumW(codexW),
          models7d: codexW[4].models, models35d: [{ model: 'gpt-5-codex', ...sumW(codexW) }],
          weeklyWindows: codexW, buckets3h: []
        },
        agy: {
          harness: 'agy', resetAnchor: 'seven_day', resetsAt: now + 1 * 86400000,
          totals7d: agyW[4].totals, totals35d: sumW(agyW),
          models7d: agyW[4].models, models35d: [{ model: 'gemini-2.5-pro-extremely-long-variant-name-preview', ...sumW(agyW) }],
          weeklyWindows: agyW, buckets3h: []
        },
        werk: {
          harness: 'werk', resetAnchor: 'utc_week', resetsAt: 0,
          totals7d: werkW[4].totals, totals35d: sumW(werkW),
          models7d: werkW[4].models, models35d: [{ model: 'openai/gpt-5', ...sumW(werkW) }],
          weeklyWindows: werkW, buckets3h: []
        },
        'pi-rpc': {
          harness: 'pi-rpc', resetAnchor: 'utc_week', resetsAt: 0,
          totals7d: piW[4].totals, totals35d: sumW(piW),
          models7d: piW[4].models, models35d: [{ model: 'anthropic/claude-opus-4-1', ...sumW(piW) }],
          weeklyWindows: piW, buckets3h: pi3h
        }
      }
    }
  };
}

async function assertNoHorizontalOverflow(page, label) {
  const report = await page.evaluate(() => {
    const selectors = ['.usage-pop', '.up-scroll', '.up-tm', '.up-tm-table-wrap'];
    return selectors.map(sel => {
      const el = document.querySelector(sel);
      if (!el) return { sel, missing: true };
      const r = el.getBoundingClientRect();
      return { sel, scrollWidth: el.scrollWidth, clientWidth: el.clientWidth, rectW: Math.round(r.width) };
    });
  });
  for (const item of report) {
    assert.ok(!item.missing, `${label}: missing ${item.sel}`);
    assert.ok(item.scrollWidth <= item.clientWidth + 1, `${label}: horizontal overflow on ${item.sel}: scrollWidth=${item.scrollWidth} > clientWidth=${item.clientWidth}`);
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const ctx = await browser.newContext({
      viewport: { width: 1440, height: 900 },
      locale: 'ko-KR',
      extraHTTPHeaders: { 'Accept-Language': 'ko-KR,ko;q=0.9' },
    });
    await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
    const page = await ctx.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push('pageerror: ' + e.message));
    page.on('console', msg => {
      if (msg.type() === 'error') errors.push('console.error: ' + msg.text());
    });

    const payload = syntheticUsagePayload(Date.now());
    await page.route('**/rail/usage*', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(payload)
    }));
    await page.route('**/tracker/stores', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ stores: [] })
    }));

    await page.goto(base + '/s/livesession');
    const toggle = page.locator('.usage-toggle');
    await toggle.waitFor({ state: 'visible' });
    await toggle.click();

    const tm = page.locator('.usage-pop .up-tm');
    await tm.waitFor({ state: 'visible' });

    // Check harness pills (All + 5 harnesses)
    const pillKeys = await tm.locator('.up-tm-hpill').evaluateAll(els => els.map(e => e.getAttribute('data-tm-harness')));
    assert.deepEqual(pillKeys, ['all', 'claude', 'codex', 'agy', 'werk', 'pi-rpc']);

    // Default 7D mode checks
    const activeMode = await tm.locator('.up-tm-mbtn.on').getAttribute('data-tm-mode');
    assert.equal(activeMode, '7d');
    assert.equal(await tm.locator('.up-tm-wcard').count(), 6);
    assert.equal(await tm.locator('.up-tm-table tbody tr').count(), 5);
    assert.equal(await tm.locator('.up-tm-table tfoot tr').count(), 1);
    await assertNoHorizontalOverflow(page, 'desktop-7d-all');

    // Click week 0 and All 35d, then filter to Werk
    await tm.locator('.up-tm-wcard[data-tm-week="0"]').click();
    assert.equal(await tm.locator('.up-tm-wcard.on').getAttribute('data-tm-week'), '0');
    await tm.locator('.up-tm-wcard[data-tm-week="all35d"]').click();
    assert.equal(await tm.locator('.up-tm-wcard.on').getAttribute('data-tm-week'), 'all35d');

    await tm.locator('.up-tm-hpill[data-tm-harness="werk"]').click();
    assert.equal(await tm.locator('.up-tm-table tbody tr').count(), 1);
    const werkAnchor = await tm.locator('.up-tm-anchor').textContent();
    assert.ok(werkAnchor.includes('UTC 주간'), `unexpected werk anchor: ${werkAnchor}`);

    // Switch back to All, toggle to 3H rolling mode
    await tm.locator('.up-tm-hpill[data-tm-harness="all"]').click();
    await tm.locator('.up-tm-mbtn[data-tm-mode="3h"]').click();
    const svg = tm.locator('.up-tm-svg');
    await svg.waitFor({ state: 'visible' });
    const barCount = await svg.locator('.up-tm-bar').count();
    assert.ok(barCount > 0, 'expected 3H stacked bars in SVG');
    await assertNoHorizontalOverflow(page, 'desktop-3h-all');

    // Hover a populated 3H bucket (bucket 52 Pi bucket near right end of chart)
    const hitBox = await svg.locator('.up-tm-hit').boundingBox();
    assert.ok(hitBox && hitBox.width > 100, 'missing .up-tm-hit boundingBox');
    await page.evaluate(() => { window.__tmSvgBefore = document.querySelector('.up-tm-svg'); });
    await page.mouse.move(hitBox.x + hitBox.width * (52.5 / 56), hitBox.y + hitBox.height * 0.5);
    const tip = tm.locator('.up-tm-tip');
    await tip.waitFor({ state: 'visible' });
    const tipText = await tip.textContent();
    assert.ok(tipText.includes('캐시 읽기') && tipText.includes('출력'), `unexpected tooltip text: ${tipText}`);
    const sameSvg = await page.evaluate(() => document.querySelector('.up-tm-svg') === window.__tmSvgBefore);
    assert.equal(sameSvg, true, '3H SVG should not rebuild on pointer hover');

    // Mobile narrow viewport (420x820): reopen popover cleanly and check zero horizontal overflow in both 3H and 7D modes
    await page.setViewportSize({ width: 420, height: 820 });
    await page.waitForTimeout(150);
    await assertNoHorizontalOverflow(page, 'mobile-420-3h');
    await tm.locator('.up-tm-mbtn[data-tm-mode="7d"]').click();
    await assertNoHorizontalOverflow(page, 'mobile-420-7d');

    assert.deepEqual(errors, []);
    console.log('PASS: Token Usage Matrix Playwright checks (7D, 3H, hover tooltip, 5 harnesses, desktop + 420px zero overflow, 0 errors)');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
