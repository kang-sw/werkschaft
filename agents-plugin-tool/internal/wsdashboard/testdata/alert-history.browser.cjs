// Run by TestAlertHistoryBrowser with a real shell page, a disposable history
// store and armed alarms from two hosted leads. Every wait is a DOM, network
// or durable-state condition; nothing sleeps.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, control, shots, mockup] = process.argv.slice(2);

// The same viewport for the dashboard and the mockup's simulated window.
const VIEW = { width: 1200, height: 620 };

async function ctl(route, body) {
  const res = await fetch(control + route, body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const json = await res.json();
  assert.ok(res.ok, `control ${route}: ${res.status} ${JSON.stringify(json)}`);
  return json;
}

// untilState polls the durable store (through the control server) until the
// predicate holds; the dashboard writes asynchronously after a click.
async function untilState(what, pred) {
  const deadline = Date.now() + 15000;
  let last;
  for (;;) {
    last = await ctl('/state');
    if (pred(last)) return last;
    if (Date.now() > deadline) throw new Error(`durable state never reached: ${what}; last ${JSON.stringify(last)}`);
    await new Promise(r => setImmediate(r));
  }
}
const entry = (s, id) => s.entries.find(e => e.alert_id === id);

async function newContext(browser, theme) {
  const context = await browser.newContext({ viewport: VIEW, colorScheme: theme, locale: 'ko-KR', reducedMotion: 'reduce' });
  await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
  await context.addInitScript(() => {
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
  });
  await context.route('**/*', route => (new URL(route.request().url()).origin === base ? route.continue() : route.abort()));
  return context;
}

async function openShell(context, errors) {
  const page = await context.newPage();
  page.on('pageerror', e => errors.push(e.message));
  await page.goto(base + '/s/livesession');
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await page.locator('#ah-btn').waitFor({ state: 'visible' });
  return page;
}

async function openPopover(page) {
  if (await page.locator('#ah-pop').isVisible()) return;
  await page.locator('#ah-btn').click();
  await page.locator('#ah-pop').waitFor({ state: 'visible' });
}

const rowKeys = page => page.locator('#ah-list .ah-li').evaluateAll(els => els.map(e => e.getAttribute('data-key')));
const keyRow = (page, key) => page.locator(`#ah-list .ah-li[data-key="${key}"]`);

// waitTopicRevealed waits (shared waitUntil budget) in the visible shell
// frame for the reveal-only outcome in the expected session: its Plan
// topic section carries the tabindex the reveal path sets immediately
// before focusing it, and no note-editor popup is open. End-state focus is
// recorded in the wait detail but not required: on a cold frame the boot
// focus pass legitimately moves focus after the reveal, while the
// tabindex+rid pair still proves this frame executed the reveal branch.
// The frame is acquired through Playwright's frame handle each poll (the
// shell swaps srcdoc documents under the same iframe element).
async function waitTopicRevealed(page, rid) {
  let last = null;
  await waitUntil(`topic revealed in ${rid}`, async () => {
    const handle = await page.locator('iframe.sframe.on').elementHandle().catch(() => null);
    const frame = handle ? await handle.contentFrame().catch(() => null) : null;
    last = frame ? await frame.evaluate(expectedRid => {
      const s = document.querySelector('section.topic[data-topic="Plan"]');
      return {
        rid: document.documentElement.getAttribute('data-rid'),
        topics: [...document.querySelectorAll('section.topic[data-topic]')].map(x => x.getAttribute('data-topic')),
        tabindex: s && s.getAttribute('tabindex'), focused: !!s && document.activeElement === s,
        popOpen: [...document.querySelectorAll('.bpc-pop')].some(p => !p.hidden && p.getClientRects().length),
        expectedRid,
      };
    }, rid).catch(e => ({ error: String(e && e.message || e) })) : null;
    const ok = !!(last && last.rid === rid && last.tabindex === '-1' && !last.popOpen);
    return { ok, detail: JSON.stringify(last) };
  });
}

async function pickFilter(page, f) {
  await page.locator(`#ah-pop .ah-f[data-f="${f}"]`).click();
  await page.locator(`#ah-pop .ah-f[data-f="${f}"][aria-pressed="true"]`).waitFor();
}

// trigger reads the bell's state, badge text and the badge's painted colour
// next to probes painted with the semantic tokens.
function trigger(page) {
  return page.evaluate(() => {
    const btn = document.getElementById('ah-btn'), b = btn.querySelector('.ah-badge');
    const probe = v => {
      const p = document.createElement('span');
      p.style.background = `var(${v})`;
      btn.parentElement.append(p);
      const c = getComputedStyle(p).backgroundColor;
      p.remove();
      return c;
    };
    return {
      state: btn.getAttribute('data-state'), hidden: btn.hidden, badge: b.hidden ? '' : b.textContent,
      badgeBg: getComputedStyle(b).backgroundColor, warn: probe('--wb-warn'), primary: probe('--wb-primary'),
      armed: !btn.querySelector('.ah-armed').hidden,
    };
  });
}
const untilBadge = (page, text, state) => page.waitForFunction(([text, state]) => {
  const btn = document.getElementById('ah-btn'), b = btn && btn.querySelector('.ah-badge');
  return b && (b.hidden ? '' : b.textContent) === text && btn.getAttribute('data-state') === state;
}, [text, state]);

// Exercise real footer geometry, including constrained widths and empty metadata.
async function checkFooter(page, key) {
  const results = await keyRow(page, key).evaluate(row => {
    const pop = row.closest('.ah-pop');
    const originalWidth = pop.style.width;
    const checks = [];
    for (const width of [408, 380, 320]) {
      pop.style.width = width + 'px';
      const clone = row.cloneNode(true);
      row.after(clone);
      const chips = clone.querySelector('.ah-l3');
      const topic = chips.querySelector('.ah-chip-t') || document.createElement('span');
      topic.className = 'ah-chip ah-chip-t';
      topic.textContent = 'rust-parity-and-embed-ui-very-long-topic-name'.repeat(3);
      chips.append(topic);
      const open = clone.querySelector('.ah-open');
      const a = open.getBoundingClientRect(), b = topic.getBoundingClientRect();
      checks.push({ width, overlap: Math.min(a.bottom,b.bottom) > Math.max(a.top,b.top), separate: b.right <= a.left, visible: a.right <= clone.getBoundingClientRect().right });
      chips.replaceChildren();
      const empty = open.getBoundingClientRect();
      checks.push({ width, empty: true, aligned: Math.abs(empty.right-a.right)<1, compact: Math.abs(empty.top-a.top)<1 });
      clone.remove();
    }
    pop.style.width = originalWidth;
    return checks;
  });
  for (const result of results) {
    assert.ok(result.empty ? result.aligned && result.compact : result.overlap && result.separate && result.visible, JSON.stringify(result));
  }
}

// --- colours ---------------------------------------------------------------
function parseColor(s) {
  let m = s.match(/^rgba?\(([^)]+)\)$/);
  if (m) {
    const p = m[1].split(/[ ,/]+/).filter(Boolean).map(Number);
    return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1];
  }
  m = s.match(/^color\(srgb ([^)]+)\)$/);
  if (m) {
    const p = m[1].split(/[ /]+/).filter(Boolean).map(Number);
    return [p[0] * 255, p[1] * 255, p[2] * 255, p.length > 3 ? p[3] : 1];
  }
  throw new Error('unparsed colour ' + s);
}
function luminance([r, g, b]) {
  const c = v => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); };
  return 0.2126 * c(r) + 0.7152 * c(g) + 0.0722 * c(b);
}
function contrast(fg, bg) {
  const f = parseColor(fg), b = parseColor(bg);
  // Blend a translucent ink over its (opaque) surface first.
  const mix = f.slice(0, 3).map((v, i) => v * f[3] + b[i] * (1 - f[3]));
  const [l1, l2] = [luminance(mix), luminance(b)].sort((x, y) => y - x);
  return (l1 + 0.05) / (l2 + 0.05);
}

async function themeColours(page) {
  return page.evaluate(() => {
    const cs = sel => { const el = document.querySelector(sel); return el && getComputedStyle(el); };
    const pop = cs('#ah-pop');
    return {
      pop: pop.backgroundColor, ink: pop.color,
      title: cs('#ah-pop .ah-title').color,
      rowTitle: cs('#ah-list .ah-it[data-unread="1"] .ah-it-t').color,
      msg: cs('#ah-list .ah-msg').color,
      time: cs('#ah-list .ah-time').color,
      pill: cs('#ah-pop .ah-f[aria-pressed="false"]').color, pillBg: cs('#ah-pop .ah-f[aria-pressed="false"]').backgroundColor,
      act: cs('#ah-readall').color,
      body: getComputedStyle(document.body).backgroundColor,
    };
  });
}

// --- visual capture (opt-in) -------------------------------------------------
async function composite(browser, left, right, out, label) {
  const uri = f => 'data:image/png;base64,' + fs.readFileSync(path.join(shots, f)).toString('base64');
  const page = await browser.newPage({ viewport: { width: 400, height: 300 } });
  await page.setContent(`<body style="margin:0;background:#777;font:12px sans-serif;color:#fff"><div style="display:flex;gap:8px;padding:8px;width:max-content">
    <figure style="margin:0"><figcaption>${label} · implementation</figcaption><img src="${uri(left)}"></figure>
    <figure style="margin:0"><figcaption>${label} · approved mockup</figcaption><img src="${uri(right)}"></figure></div></body>`);
  await page.waitForFunction(() => [...document.images].every(i => i.complete && i.naturalWidth > 0));
  await page.locator('body > div').screenshot({ path: path.join(shots, out) });
  await page.close();
}

async function captureMockup(browser, theme) {
  const page = await browser.newPage({ viewport: { width: 1400, height: 900 }, reducedMotion: 'reduce' });
  await page.goto(pathToFileURL(mockup).href);
  // Web mode: no Electron caption inset, as in a browser tab.
  await page.locator('[data-ctl="mode"] button[data-v="web"]').click();
  await page.locator(`[data-ctl="theme"] button[data-v="${theme}"]`).click();
  await page.waitForFunction(t => (document.documentElement.getAttribute('data-theme') === 'light') === (t === 'light'), theme);
  await page.locator('#ah-btn').click();
  await page.locator('#ah-list .ah-it').first().waitFor();
  await page.locator('#win').screenshot({ path: path.join(shots, `mock-${theme}.png`) });
  const box = await page.locator('#ah-pop').boundingBox();
  const bell = await page.locator('#ah-btn').boundingBox();
  await page.screenshot({ path: path.join(shots, `mock-pop-${theme}.png`), clip: popClip(box, bell) });
  await page.close();
}

// popClip frames the bell and the whole open popover with a small margin.
function popClip(pop, bell) {
  const x = Math.min(pop.x, bell.x) - 12, y = bell.y - 12;
  const r = Math.max(pop.x + pop.width, bell.x + bell.width) + 12, b = pop.y + pop.height + 12;
  return { x: Math.max(0, x), y: Math.max(0, y), width: r - Math.max(0, x), height: b - Math.max(0, y) };
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const errors = [];
  try {
    // --- Dark and Light render (and the visual capture) ---------------------
    const colours = {};
    for (const theme of ['dark', 'light']) {
      const context = await newContext(browser, theme);
      const page = await openShell(context, errors);
      await page.waitForFunction(t => (document.documentElement.getAttribute('data-theme') || 'dark') === t || (t === 'dark' && document.documentElement.getAttribute('data-theme') !== 'light'), theme);
      await openPopover(page);
      await page.locator('#ah-list .ah-li').nth(7).waitFor();
      const c = await themeColours(page);
      colours[theme] = c;
      for (const k of ['ink', 'title', 'rowTitle', 'msg', 'time', 'act']) {
        const ratio = contrast(c[k], c.pop);
        assert.ok(ratio >= 4.5, `${theme}: ${k} ${c[k]} on popover ${c.pop} is readable (contrast ${ratio.toFixed(2)})`);
      }
      assert.ok(contrast(c.pill, c.pillBg) >= 4.5, `${theme}: filter pill text ${c.pill} on ${c.pillBg} is readable`);
      if (shots) {
        fs.mkdirSync(shots, { recursive: true });
        await page.mouse.move(VIEW.width - 4, VIEW.height - 4);
        await page.screenshot({ path: path.join(shots, `impl-${theme}.png`) });
        const box = await page.locator('#ah-pop').boundingBox(), bell = await page.locator('#ah-btn').boundingBox();
        await page.screenshot({ path: path.join(shots, `impl-pop-${theme}.png`), clip: popClip(box, bell) });
      }
      await context.close();
    }
    for (const k of ['pop', 'ink', 'rowTitle', 'body']) {
      assert.notEqual(colours.dark[k], colours.light[k], `Dark and Light paint ${k} differently`);
    }
    assert.ok(luminance(parseColor(colours.dark.pop)) < luminance(parseColor(colours.light.pop)), 'Dark popover surface is darker than Light');
    if (shots && mockup) {
      for (const theme of ['dark', 'light']) {
        await captureMockup(browser, theme);
        await composite(browser, `impl-${theme}.png`, `mock-${theme}.png`, `side-${theme}.png`, theme);
        await composite(browser, `impl-pop-${theme}.png`, `mock-pop-${theme}.png`, `side-pop-${theme}.png`, theme + ' popover');
      }
    }

    // --- interaction --------------------------------------------------------
    const context = await newContext(browser, 'dark');
    const a = await openShell(context, errors);
    await a.evaluate(() => { window.__ahNoReload = 1; });
    const initial = await ctl('/state');
    const armed = Object.fromEntries(initial.armed.map(x => [x.reply_id, x.id]));
    assert.ok(armed.livesession && armed.boardsession, 'armed alarms from two leads');

    // Unread badge: one urgent among four unread paints the alarm accent.
    let tr = await trigger(a);
    assert.deepEqual([tr.state, tr.badge, tr.armed], ['alarm', '4', true], 'urgent unread: amber badge with count, armed indicator');
    assert.equal(tr.badgeBg, tr.warn, 'alarm badge uses the warning accent');

    // Filters.
    await openPopover(a);
    await checkFooter(a, 'e:e-urgent');
    const labels = await a.locator('#ah-pop .ah-f').evaluateAll(els => els.map(e => e.firstChild.textContent.trim()));
    assert.deepEqual(labels, ['전체', '미확인', '긴급', '예약 알람'], 'the four filter pills');
    const sort = k => [...k].sort();
    const A = { live: `a:livesession:${armed.livesession}`, board: `a:boardsession:${armed.boardsession}` };
    const expect = {
      all: [A.live, A.board, 'e:e-urgent', 'e:e-normal', 'e:e-extra', 'e:e-gone', 'e:e-fired', 'e:e-cancelled'],
      unread: ['e:e-urgent', 'e:e-normal', 'e:e-extra', 'e:e-gone'],
      alarm: ['e:e-urgent'],
      scheduled: [A.live, A.board, 'e:e-fired', 'e:e-cancelled'],
    };
    for (const f of ['unread', 'alarm', 'scheduled', 'all']) {
      await pickFilter(a, f);
      await a.waitForFunction(n => document.querySelectorAll('#ah-list .ah-li').length === n, expect[f].length);
      assert.deepEqual(sort(await rowKeys(a)), sort(expect[f]), `filter ${f} rows`);
      assert.equal(await a.locator(`#ah-pop .ah-f[data-f="${f}"] .ah-n`).textContent(), String(expect[f].length), `filter ${f} count`);
    }
    assert.equal(await keyRow(a, A.live).locator('.ah-cancel').count(), 1, 'armed rows carry a cancel button');
    assert.equal(await keyRow(a, 'e:e-urgent').locator('.ah-cancel').count(), 0, 'history rows carry none');

    // Live update over the alert-history SSE event, in two tabs, no reload.
    const b = await openShell(context, errors);
    await ctl('/dispatch', { alert_id: 'e-live', reply_id: 'boardsession', urgency: 'normal', message: 'Arrived while the popover was open.', command: {label:'Verify',line:'echo inspected',description:'One shot'} });
    await untilBadge(a, '5', 'alarm');
    await untilBadge(b, '5', 'alarm');
    await keyRow(a, 'e:e-live').waitFor();
    assert.equal(await keyRow(a, 'e:e-live').locator('.ah-it').getAttribute('data-unread'), '1', 'the new alert arrives unread');
    assert.equal(await a.evaluate(() => window.__ahNoReload), 1, 'the open page was not reloaded');

    // The user-opened popover wins over the top-centre banner while open:
    // its header and filter pills stay hit-testable under the banner.
    const banner = a.locator('.d-ualert', { hasText: 'Arrived while the popover was open.' });
    await banner.waitFor({ state: 'visible' });
    const hits = await a.evaluate(() => {
      const pop = document.getElementById('ah-pop');
      const banners = [...document.querySelectorAll('.d-ualert')].map(n => n.getBoundingClientRect()).filter(r => r.width && r.height);
      return [pop.querySelector('.ah-hd'), ...pop.querySelectorAll('.ah-f')].map(el => {
        const r = el.getBoundingClientRect(), x = r.left + r.width / 2, y = r.top + r.height / 2;
        return {
          what: el.className + (el.dataset.f ? ':' + el.dataset.f : ''),
          inside: pop.contains(document.elementFromPoint(x, y)),
          covered: banners.some(b => x >= b.left && x <= b.right && y >= b.top && y <= b.bottom),
        };
      });
    });
    assert.ok(hits.some(h => h.covered), `the banner overlaps the popover header or filters: ${JSON.stringify(hits)}`);
    for (const h of hits) assert.ok(h.inside, `${h.what} hit-tests inside the popover under the banner`);
    const covered = hits.find(h => h.covered && h.what.includes(':'));
    const via = covered ? covered.what.split(':')[1] : 'scheduled';
    await pickFilter(a, via === 'all' ? 'scheduled' : via);
    await pickFilter(a, 'all');
    assert.ok(await banner.isVisible(), 'the banner is still showing after the filter clicks');

    // Read an unread live alert into a separate silent card. The read endpoint
    // emits a live-dismiss echo, which must leave this history instance intact.
    await a.evaluate(() => {
      window.__reopenSounds=0; window.__reopenNotices=0;
      const Audio=window.AudioContext;
      if (Audio) window.AudioContext=class extends Audio { constructor(...args){super(...args);window.__reopenSounds++} };
      window.werkschaftNotify={notify(){window.__reopenNotices++;return true}};
    });
    await checkFooter(a, 'e:e-live');
    assert.equal(await keyRow(a,'e:e-live').locator('.ah-command').count(),1);
    assert.equal(await keyRow(a,'e:e-live').locator('pre,.d-ualert-play').count(),0,'compact row only');
    assert.equal(await a.locator('#ah-pop button button').count(),0,'no nested buttons');
    const readResponse=a.waitForResponse(r=>r.url().endsWith('/api/alerts/read')&&r.request().method()==='POST');
    await keyRow(a,'e:e-live').locator('.ah-it').click();
    assert.equal((await readResponse).status(),200);
    await b.waitForFunction(()=>!document.querySelector('.d-ualert[data-alert-id="e-live"]'));
    await banner.waitFor({state:'visible'});
    assert.ok((await banner.locator('pre').textContent()).includes('echo inspected'));
    assert.ok((await banner.locator('pre').textContent()).split(String.fromCharCode(10))[1].length>0,'resolved cwd');
    assert.equal(await a.evaluate(()=>window.__reopenSounds+window.__reopenNotices),0,'history is silent');
    const play=banner.locator('.d-ualert-play');
    await play.click();
    assert.equal(entry(await ctl('/state'),'e-live').command.status,'pending','ordinary click never runs');
    await play.focus();
    await a.keyboard.down('Space');
    await play.locator('xpath=self::*[@data-hold-state="ready"]').waitFor();
    await a.keyboard.up('Space');
    await banner.locator('.d-ualert-command-status[data-status="running"]').waitFor();
    assert.ok(await banner.isVisible(),'run retains banner');
    assert.ok((await banner.textContent()).includes('alert-browser-job'),'async exec id on banner');
    await openPopover(b);
    await keyRow(b,'e:e-live').locator('.ah-command', {hasText:'실행 중'}).waitFor();
    await keyRow(b,'e:e-live').locator('.ah-it').click();
    await b.locator('.d-ualert[data-alert-id="e-live"] .d-ualert-command-status[data-status="running"]').waitFor();
    await ctl('/complete',{});
    for(const p of [a,b]) await p.locator('.d-ualert[data-alert-id="e-live"] .d-ualert-command-status[data-status="succeeded"]').waitFor();
    await untilState('one-shot complete',s=>entry(s,'e-live').command.status==='succeeded');
    await b.locator('.d-ualert[data-alert-id="e-live"] .d-ualert-dismiss').click();
    await banner.locator('.d-ualert-dismiss').click();
    await untilBadge(a, '4', 'alarm');
    await untilBadge(b, '4', 'alarm');
    await untilState('banner dismiss reads e-live', s => entry(s, 'e-live').read_at !== '' && entry(s, 'e-live').dismissed_at !== '');
    for (const p of [a, b]) await p.waitForFunction(() => ![...document.querySelectorAll('.d-ualert')].some(n => n.getClientRects().length));
    await openPopover(a);
    await a.waitForFunction(() => document.querySelector('#ah-list .ah-li[data-key="e:e-live"] .ah-it')?.getAttribute('data-unread') === '0');

    // A row whose session is gone: read, inline hint, no navigation (tab B);
    // tab A's badge and open popover follow.
    await openPopover(b);
    const bPath = await b.evaluate(() => location.pathname + location.hash);
    let posted = b.waitForResponse(r => r.url().endsWith('/api/alerts/read') && r.request().method() === 'POST');
    await keyRow(b, 'e:e-gone').locator('.ah-open').click();
    let res = await posted;
    assert.equal(res.status(), 200);
    assert.deepEqual(JSON.parse(res.request().postData()), { id: 'e-gone' });
    await keyRow(b, 'e:e-gone').locator('.ah-hint').waitFor();
    assert.equal(await keyRow(b, 'e:e-gone').locator('.ah-hint').textContent(), '이 세션은 더 이상 열 수 없습니다.');
    assert.ok(await b.locator('#ah-pop').isVisible(), 'the popover stays open on an unavailable session');
    assert.equal(await b.evaluate(() => location.pathname + location.hash), bPath, 'no navigation for an unavailable session');
    await untilState('e-gone read', s => entry(s, 'e-gone').read_at !== '');
    await untilBadge(a, '3', 'alarm');
    await untilBadge(b, '3', 'alarm');
    await a.waitForFunction(() => document.querySelector('#ah-list .ah-li[data-key="e:e-gone"] .ah-it')?.getAttribute('data-unread') === '0');
    assert.ok(await a.locator('#ah-pop').isVisible(), 'tab A popover stayed open through the sync');
    assert.equal(await keyRow(a, 'e:e-gone').locator('.ah-dot .ah-sr').count(), 0, 'tab A unread dot is gone');
    await b.close();

    // Row click: read and jump to the session's topic, like the banner.
    posted = a.waitForResponse(r => r.url().endsWith('/api/alerts/read') && r.request().method() === 'POST');
    await keyRow(a, 'e:e-urgent').locator('.ah-open').click();
    res = await posted;
    assert.equal(res.status(), 200);
    assert.deepEqual(JSON.parse(res.request().postData()), { id: 'e-urgent' });
    await a.waitForFunction(() => location.pathname === '/s/boardsession' && location.hash === '#ws-topic=Plan' && document.documentElement.getAttribute('data-rid') === 'boardsession');
    assert.equal(await a.locator('#ah-pop').isVisible(), false, 'the popover closes on navigation');
    // Cross-session hash jump is reveal-only in the target frame: the topic
    // section is revealed and focused, and no note editor opens.
    await waitTopicRevealed(a, 'boardsession');
    await untilState('e-urgent read', s => entry(s, 'e-urgent').read_at !== '');
    // Only normal unread remain: the badge turns to the primary accent.
    await untilBadge(a, '2', 'normal');
    tr = await trigger(a);
    assert.notEqual(tr.warn, tr.primary);
    assert.equal(tr.badgeBg, tr.primary, 'normal-only badge uses the primary accent');
    await openPopover(a);
    assert.equal(await keyRow(a, 'e:e-urgent').locator('.ah-it').getAttribute('data-unread'), '0', 'the clicked row reads as read');

    // Row click without a topic: the session itself.
    posted = a.waitForResponse(r => r.url().endsWith('/api/alerts/read') && r.request().method() === 'POST');
    await keyRow(a, 'e:e-normal').locator('.ah-open').click();
    assert.equal((await posted).status(), 200);
    await a.waitForFunction(() => location.pathname === '/s/livesession' && location.hash === '' && document.documentElement.getAttribute('data-rid') === 'livesession');
    await untilBadge(a, '1', 'normal');

    // Armed cancel: DELETE to the owning lead; the fake records it.
    await openPopover(a);
    await pickFilter(a, 'scheduled');
    const deleted = a.waitForResponse(r => r.request().method() === 'DELETE' && new URL(r.url()).pathname.startsWith('/s/'));
    await keyRow(a, A.live).locator('.ah-cancel').click();
    res = await deleted;
    assert.equal(new URL(res.url()).pathname, `/s/livesession/alarms/${armed.livesession}`);
    assert.equal(res.status(), 200);
    await untilState('cancel recorded', s => s.cancels.length === 1);
    assert.deepEqual((await ctl('/state')).cancels, [{ reply_id: 'livesession', id: armed.livesession }]);
    await keyRow(a, A.live).waitFor({ state: 'detached' });
    assert.equal(await keyRow(a, A.board).count(), 1, 'the other lead keeps its alarm');

    // Mark all read zeroes the badge.
    await pickFilter(a, 'all');
    posted = a.waitForResponse(r => r.url().endsWith('/api/alerts/read') && r.request().method() === 'POST');
    await a.locator('#ah-readall').click();
    res = await posted;
    assert.deepEqual(JSON.parse(res.request().postData()), { all: true });
    await untilBadge(a, '', 'none');
    await untilState('all read', s => s.entries.every(e => e.read_at !== ''));
    assert.equal(await a.locator('#ah-list .ah-it[data-unread="1"]').count(), 0);
    assert.ok(await a.locator('#ah-readall').isDisabled(), 'mark-all disables at zero unread');

    // Clear history (1.5s hold): entries go, armed rows stay, nothing cancelled.
    const clear = a.locator('#ah-clear');
    const cb = await clear.boundingBox();
    const cleared = a.waitForResponse(r => r.url().endsWith('/api/alerts/history') && r.request().method() === 'DELETE');
    await a.mouse.move(cb.x + cb.width / 2, cb.y + cb.height / 2);
    await a.mouse.down();
    await a.waitForFunction(() => document.getElementById('ah-clear').getAttribute('data-hold-state') === 'ready', null, { timeout: 10000 });
    await a.mouse.up();
    assert.equal((await cleared).status(), 200);
    await untilState('history cleared', s => s.entries.length === 0);
    await a.waitForFunction(() => document.querySelectorAll('#ah-list .ah-li').length === 1);
    assert.deepEqual(await rowKeys(a), [A.board], 'only the armed alarm remains');
    const after = await ctl('/state');
    assert.equal(after.cancels.length, 1, 'clearing history cancelled no alarm');
    assert.equal(after.armed.length, 1, 'the armed alarm survived the clear');
    tr = await trigger(a);
    assert.deepEqual([tr.state, tr.badge, tr.armed], ['none', '', true], 'zero unread: clean bell, armed indicator stays');
    await a.keyboard.press('Escape');
    await a.locator('#ah-pop').waitFor({ state: 'hidden' });

    // Same-session banner jump through the shell: cached-frame hash routing
    // reveals the topic in the live frame (no note editor). The direct
    // non-shell userAlertGo branch is covered in board-navigation.test.cjs.
    await ctl('/dispatch', { alert_id: 'e-sametopic', reply_id: 'livesession', urgency: 'normal', message: 'Same-session topic jump.', topic: 'Plan' });
    const sameCard = a.locator('.d-ualert[data-alert-id="e-sametopic"]');
    await sameCard.waitFor({ state: 'visible' });
    await sameCard.locator('.d-ualert-go').click();
    await waitTopicRevealed(a, 'livesession');

    // Commands older than live TTL remain inspectable while the lead is open.
    await ctl('/seed-old-commands',{});
    await openPopover(a);
    await keyRow(a,'e:old-boardsession').waitFor();
    await keyRow(a,'e:old-boardsession').locator('.ah-it').click();
    const oldCard=a.locator('.d-ualert[data-alert-id="old-boardsession"]');
    await oldCard.locator('.d-ualert-play').waitFor();
    await oldCard.locator('.d-ualert-dismiss').click();
    // Same ID with a newer generation and a closed lead both fail closed.
    await ctl('/reopen-lead',{});
    await openPopover(a);
    for (const id of ['boardsession','livesession']) {
      await keyRow(a,'e:old-'+id).locator('.ah-command', {hasText:'사용 불가'}).waitFor();
      await keyRow(a,'e:old-'+id).locator('.ah-it').click();
      const card=a.locator('.d-ualert[data-alert-id="old-'+id+'"]');
      await card.locator('.d-ualert-command-status[data-status="unavailable"]').waitFor();
      assert.equal(await card.locator('.d-ualert-play').count(),0,'unavailable command has no Play');
      await card.locator('.d-ualert-dismiss').click();
      await openPopover(a);
    }

    // Unbound history: GET answers 503 and the bell stays hidden.
    await ctl('/unbind', {});
    const c = await context.newPage();
    c.on('pageerror', e => errors.push(e.message));
    const got = c.waitForResponse(r => r.url().endsWith('/api/alerts/history') && r.request().method() === 'GET');
    await c.goto(base + '/s/livesession');
    assert.equal((await got).status(), 503);
    await c.frameLocator('.sframe.on').locator('#grid').waitFor();
    await c.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    assert.equal(await c.locator('#ah-btn').isVisible(), false, 'unbound history keeps the bell hidden');
    assert.equal(await c.locator('#ah-btn').getAttribute('hidden'), '', 'the bell keeps its hidden attribute');

    assert.deepEqual(errors, [], 'no page errors');
    console.log('alert-history browser: PASS' + (shots ? ' (captures in ' + shots + ')' : ''));
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e && e.stack || e);
  process.exit(1);
});
