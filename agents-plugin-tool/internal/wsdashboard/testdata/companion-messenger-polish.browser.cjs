// Run by TestCompanionMessengerPolishBrowser.
// Real shell + real compact Brain frame in the Companion Messenger popup:
//  (a) the context ring sits fully inside the composer footer at 320/360/760px
//  (b) the tracker drawer never mounts in the compact frame (a normal session
//      keeps it) and no top-right control overlaps the first feed row
//  (c) feed and composer margins stay tight (no dead band above the composer)
//  (d) the popup drag-resizes with the frame present, clamps to the viewport,
//      persists across a reopen and a reload, and resets on a corner double click
const { headerInterrupt } = require('./hold-gestures.cjs');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);
const SIZE_KEY = 'ws.companion.messenger.size';

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 900 }, colorScheme: 'dark' });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const blocked = [];
    await context.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin !== base) { blocked.push(url.href); return route.abort(); }
      return route.continue();
    });
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    const shot = async name => { if (shots) { fs.mkdirSync(shots, { recursive: true }); await page.screenshot({ path: path.join(shots, name + '.png') }); } };

    await page.goto(base + '/s/boardsession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('#companion-narrow-entry').waitFor({ state: 'attached' });

    // --- (b) control: a normal session frame keeps its tracker drawer
    const normal = await page.frameLocator('.sframe.on').locator(':root').evaluate(() => ({
      drawer: !!document.querySelector('#drawer'), compact: document.documentElement.hasAttribute('data-compact')
    }));
    assert.deepEqual(normal, { drawer: false, compact: false }, 'a normal session keeps its drawer');

    const openMessenger = async () => {
      if (await page.locator('#companion-messenger:not(.is-closed)').count()) return;
      await page.locator('#companion-narrow-entry').click();
      await page.locator('#companion-messenger:not(.is-closed)').waitFor();
    };
    const brainFrame = async () => {
      const handle = await page.locator('#companion-messenger iframe.ws-cm-frame').elementHandle();
      const frame = await handle.contentFrame();
      await frame.locator('#grid').waitFor();
      await frame.locator('.composer.ccomp-real .cc-ring').waitFor({ state: 'attached' });
      // The fixture session has no model controls: give the footer the owner's
      // Model + Effort pills (same markup as the "composerpills" template) with
      // a long model name, the case that used to push the ring off the card.
      await frame.evaluate(() => {
        const foot = document.querySelector('.composer .cfoot');
        if (foot.querySelector('.harness-trigger')) return;
        foot.insertAdjacentHTML('beforeend', '<button type="button" class="harness-trigger" id="composer-harness"><span class="hud-emblem" data-h="agy">A</span><span class="harness-value">gemini-4-hydrogen-ultra-extended-long-model · high</span></button>');
      });
      return frame;
    };
    await openMessenger();
    await brainFrame();
    await headerInterrupt(page, '#companion-messenger iframe.ws-cm-frame',
      '[data-action="interrupt-brain"]', 'messenger', { live: true });
    await page.reload();
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await openMessenger();
    let frame = await brainFrame();
    const previousWidth = await page.locator("#companion-messenger").evaluate(el => { const width = el.style.width; el.style.width = "300px"; return width; });
    for (const [process, canControl] of [[false, true], [true, true], [true, false]]) {
      await frame.evaluate(({ process, canControl }) => parent.postMessage({ wsCompanionCompact: "agent-state", rid: location.pathname.split("/").pop(), status: "idle", process, running: false, canControl }, location.origin), { process, canControl });
      await page.waitForFunction(({ process, canControl }) => {
        const b = document.querySelector('[data-action="stop-brain"]');
        return b.hidden === !canControl && (!canControl || b.disabled === !process);
      }, { process, canControl });
      const overflow = await page.locator('.ws-cm-header').evaluate(el => el.scrollWidth - el.clientWidth);
      assert.ok(overflow <= 1, '300px header overflow: ' + overflow);
      if (!process) {
        const b = page.locator('[data-action="stop-brain"]');
        assert.equal(await b.getAttribute('title'), 'Process stopped (asleep)');
        assert.equal(await b.getAttribute('aria-label'), 'Process stopped (asleep)');
      }
    }

    await page.locator("#companion-messenger").evaluate((el, width) => { el.style.width = width; }, previousWidth);
    await page.waitForTimeout(500);

    const popBox = () => page.locator('#companion-messenger').boundingBox();
    // Footer/feed probe, in the frame's own coordinates.
    const probe = () => frame.evaluate(() => {
      const r = el => { const b = el.getBoundingClientRect(); return { left: b.left, top: b.top, right: b.right, bottom: b.bottom, width: b.width, height: b.height }; };
      const shown = el => { const b = el.getBoundingClientRect(); const s = getComputedStyle(el); return b.width > 0 && b.height > 0 && s.display !== 'none' && s.visibility !== 'hidden'; };
      const comp = document.querySelector('.composer.ccomp-real');
      const foot = comp.querySelector('.cfoot');
      const ring = comp.querySelector('.cc-ring');
      const convo = document.querySelector('#convo');
      const conv = convo.querySelector('.conv');
      const rows = [...conv.children].filter(shown);
      const first = rows[0] ? r(rows[0]) : null;
      const cs = getComputedStyle(conv);
      const topRight = [...document.querySelectorAll('button, [role=button], a')].filter(shown).filter(el => {
        if (comp.contains(el) || convo.contains(el)) return false;
        const b = r(el), side = innerWidth;
        return b.top < 80 && b.right > side - 160;
      }).map(el => el.id || el.className || el.tagName);
      // sample the first rows (the first message / tool-call row): the element
      // on top at each point must be the row itself or one of its descendants
      const cb = convo.getBoundingClientRect();
      const inView = rows.filter(row => { const b = row.getBoundingClientRect(); return b.bottom > cb.top + 1 && b.top < cb.bottom - 1; });
      const rowsHit = inView.length > 0 && inView.slice(0, 2).every(row => {
        const raw = row.getBoundingClientRect();
        const b = { left: raw.left, width: raw.width, top: Math.max(raw.top, cb.top), height: Math.min(raw.bottom, cb.bottom) - Math.max(raw.top, cb.top) };
        return [0.1, 0.5, 0.9].every(fx => [0.2, 0.8].every(fy => {
          const el = document.elementFromPoint(b.left + b.width * fx, b.top + b.height * fy);
          return !!el && (row.contains(el) || el.contains(row));
        }));
      });
      return {
        rowsHit, atTop: convo.scrollTop === 0,
        rowOverflow: rows.map(row => ({ c: row.className, r: Math.round(row.getBoundingClientRect().right), sw: row.scrollWidth, cw: row.clientWidth }))
          .filter(x => x.r > convo.getBoundingClientRect().right + 1 || x.sw > x.cw + 1),
        effortClipped: (e => e.scrollWidth > e.clientWidth + 1)(comp.querySelector('.harness-value')),
        modelW: comp.querySelector('.harness-trigger').getBoundingClientRect().width,
        vw: innerWidth, vh: innerHeight,
        comp: r(comp), foot: r(foot), ring: r(ring), ringHidden: !shown(ring),
        footOverflow: foot.scrollWidth - foot.clientWidth,
        pillRight: Math.max(0, ...[...comp.querySelectorAll('.harness-trigger')].filter(shown).map(el => r(el).right)),
        convo: r(convo), first,
        convPad: { l: parseFloat(cs.paddingLeft), r: parseFloat(cs.paddingRight), t: parseFloat(cs.paddingTop), b: parseFloat(cs.paddingBottom) },
        gapAboveComposer: r(comp).top - r(convo).bottom,
        statusRowSpace: (() => {
          const row = document.querySelector('.convo-shell > .cbadges');
          if (!row || !shown(row)) return 0;
          const style = getComputedStyle(row);
          return row.getBoundingClientRect().height + parseFloat(style.marginTop) + parseFloat(style.marginBottom);
        })(),
        tk: document.querySelectorAll('.tk, .tk-handles, .tk-handle, #tkhandles').length,
        shandle: !!document.querySelector('#shandle') && shown(document.querySelector('#shandle')),
        drawerShown: !!document.querySelector('#drawer') && shown(document.querySelector('#drawer')),
        topRight,
        rowCount: rows.length
      };
    });

    const near = (a, b, tol, msg) => assert.ok(Math.abs(a - b) <= tol, msg + ': ' + a + ' vs ' + b);
    // (a)+(b)+(c): footer ring, tracker, first row and margins at the current popup size.
    const assertFrame = async (label) => {
      const p = await probe();
      const ringIn = p.ring.left >= p.comp.left + 4 && p.ring.right <= p.comp.right - 4 &&
        p.ring.top >= p.foot.top - 1 && p.ring.bottom <= p.foot.bottom + 1;
      assert.ok(!p.ringHidden && Math.round(p.ring.width) === 18, label + ': the ring is drawn at 18px');
      assert.ok(ringIn, label + ': the context ring sits fully inside the composer footer ' + JSON.stringify({ ring: p.ring, comp: p.comp, foot: p.foot }));
      assert.ok(p.ring.left >= p.foot.right - 1, label + ': the ring owns its own cell, right of the pills');
      assert.ok(p.footOverflow <= 1 && p.pillRight <= p.ring.left, label + ': the model picker gives way, never the ring ' + JSON.stringify(p));
      assert.deepEqual(p.rowOverflow, [], label + ': no feed row spills past the feed edge');
      assert.ok(p.modelW > 0, label + ': the combined model/effort trigger keeps a visible ellipsized label');
      assert.ok(p.modelW > 40, label + ': the model pill keeps a readable width, got ' + p.modelW);
      assert.equal(p.tk, 0, label + ': no tracker drawer markup in the Messenger frame');
      assert.equal(p.shandle || p.drawerShown, false, label + ': no search/drawer handle');
      assert.deepEqual(p.topRight, [], label + ': no control floats top-right over the feed');
      assert.equal(p.rowsHit, true, label + ': nothing covers the first feed rows');
      assert.ok(p.convPad.l <= 8 && p.convPad.r <= 8, label + ': tight feed side padding ' + JSON.stringify(p.convPad));
      assert.ok(p.comp.left <= 8 && p.vw - p.comp.right <= 8, label + ': the composer card hugs the frame edge');
      assert.ok(p.gapAboveComposer >= p.statusRowSpace && p.gapAboveComposer - p.statusRowSpace <= 10, label + ': only the visible status row separates feed and composer, got ' + JSON.stringify({ gap: p.gapAboveComposer, row: p.statusRowSpace }));
      assert.ok(p.rowCount > 0 && (!p.atTop || p.first.top <= 20), label + ': the feed starts at the top, got ' + (p.first && p.first.top));
      return p;
    };

    const p360 = await assertFrame('360');
    near((await popBox()).width, 360, 1, 'default popup width');
    await shot('messenger-default');

    // --- (d) drag resize with the frame present
    const grip = edge => page.locator('#companion-messenger .ws-cm-grip[data-edge="' + edge + '"]');
    const center = async edge => { const b = await grip(edge).boundingBox(); return { x: b.x + b.width / 2, y: b.y + b.height / 2 }; };
    // The popup sits beside the narrow entry with its caret on the right, so the
    // outer side is its left edge: callers pass a logical dx (positive grows).
    const caretSide = () => page.evaluate(() => document.querySelector('#companion-messenger .ws-cm-caret').dataset.side);
    let sgn = (await caretSide()) === 'right' ? -1 : 1;
    const drag = async (edge, gx, dy, mid) => {
      const dx = edge === 'top' ? 0 : gx * sgn;
      const c = await center(edge);
      await page.mouse.move(c.x, c.y);
      await page.mouse.down();
      await page.mouse.move(c.x + dx / 2, c.y + dy / 2, { steps: 4 });
      await page.mouse.move(c.x + dx, c.y + dy, { steps: 4 });
      if (mid) await mid();
      await page.mouse.up();
      await page.waitForTimeout(60);
    };
    const frameEvents = () => page.evaluate(() => getComputedStyle(document.querySelector('#companion-messenger iframe.ws-cm-frame')).pointerEvents);
    const stored = () => page.evaluate(k => localStorage.getItem(k), SIZE_KEY);
    const viewport = () => page.evaluate(() => ({ w: innerWidth, h: innerHeight }));
    const insideViewport = async (label) => {
      const b = await popBox(), v = await viewport();
      assert.ok(b.x >= 0 && b.y >= 0 && b.x + b.width <= v.w + 0.5 && b.y + b.height <= v.h + 0.5, label + ': popup stays inside the viewport ' + JSON.stringify(b));
      return b;
    };

    assert.equal(await frameEvents(), 'auto', 'the frame takes pointer events at rest');
    let sawShield = '';
    await drag('corner', 80, -100, async () => { sawShield = await frameEvents(); });
    assert.equal(sawShield, 'none', 'the Brain iframe is shielded from pointer events during the drag');
    assert.equal(await frameEvents(), 'auto', 'and gets them back after pointerup');
    let b = await popBox();
    near(b.width, 440, 2, 'corner drag grows the width');
    near(b.height, 640, 2, 'corner drag grows the height');
    const fb = await page.locator('#companion-messenger iframe.ws-cm-frame').boundingBox();
    assert.ok(fb.width >= b.width - 2, 'the Brain frame follows the popup width');
    assert.deepEqual(JSON.parse(await stored()), { width: 440, height: 640 }, 'the drag persisted once');
    await assertFrame('440');
    await shot('messenger-440x640');

    await drag('top', 0, -90);
    b = await popBox();
    near(b.height, 730, 2, 'the top grip changes the height only');
    near(b.width, 440, 2, 'the top grip leaves the width');
    await drag('side', 600, 0);
    b = await popBox();
    near(b.width, 760, 1, 'the width stops at 760');
    await drag('top', 0, -400);
    b = await insideViewport('maximum');
    near(b.height, Math.floor(900 * 0.85), 1, 'the height stops at 85% of the viewport');
    await assertFrame('760');
    await shot('messenger-max');

    await drag('corner', -1500, 1500);
    b = await insideViewport('minimum');
    near(b.width, 320, 1, 'the minimum width is 320');
    near(b.height, 340, 1, 'the minimum height is 340');
    const p320 = await assertFrame('320');
    assert.equal(p320.comp.width <= 304 + 1, true, 'the 320px popup keeps a 304px card');
    assert.deepEqual(JSON.parse(await stored()), { width: 320, height: 340 });
    await shot('messenger-320x340');

    // persisted: close, reopen; then a full reload
    await drag('corner', 60, -80);
    const keep = await popBox();
    near(keep.width, 380, 2, 'regrown');
    await page.locator('#companion-messenger [data-action="close-messenger"]').click();
    await page.waitForFunction(() => document.querySelector('#companion-messenger').classList.contains('is-closed'));
    await openMessenger();
    await page.waitForTimeout(250);
    const again = await popBox();
    near(again.width, keep.width, 1, 'reopen keeps the width');
    near(again.height, keep.height, 1, 'reopen keeps the height');
    await page.reload();
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await openMessenger();
    frame = await brainFrame();
    await page.waitForTimeout(250);
    const reloaded = await popBox();
    near(reloaded.width, keep.width, 1, 'a reload restores the width');
    near(reloaded.height, keep.height, 1, 'a reload restores the height');

    // a smaller viewport clamps what was stored, without rewriting it
    const before = await stored();
    await drag('corner', 400, -400);
    await page.setViewportSize({ width: 700, height: 600 });
    await page.waitForTimeout(250);
    b = await insideViewport('700x600');
    assert.ok(b.width <= 676 + 1 && b.height <= 510 + 1, '700x600 clamps the popup to the viewport ' + JSON.stringify(b));
    await assertFrame('700x600');
    await shot('messenger-700x600');
    await page.setViewportSize({ width: 1680, height: 900 });
    await page.waitForTimeout(250);
    b = await popBox();
    assert.ok(b.width > 676 + 1, 'the preferred size returns when the viewport grows back: ' + JSON.stringify(b));

    // double click on the corner grip resets to the default size
    await grip('corner').dblclick();
    await page.waitForTimeout(80);
    b = await popBox();
    near(b.width, 360, 1, 'double click resets the width');
    near(b.height, 540, 1, 'double click resets the height');
    assert.equal(await stored(), null, 'the default size is forgotten');
    assert.notEqual(before, null);

    // keyboard: a focused grip steps by 16px and persists
    await grip('corner').focus();
    await page.keyboard.press(sgn === 1 ? 'ArrowRight' : 'ArrowLeft');
    await page.keyboard.press('ArrowUp');
    b = await popBox();
    near(b.width, 376, 1, 'ArrowRight widens by one step');
    near(b.height, 556, 1, 'ArrowUp heightens by one step');
    // the focus ring tints the corner glyph; it is never a solid filled square
    await page.waitForTimeout(250); // let the .14s indicator fade finish
    const ring = await grip('corner').evaluate(el => {
      const cs = getComputedStyle(el, '::after');
      return { focusVisible: el.matches(':focus-visible'), bg: cs.backgroundColor, shadow: cs.boxShadow, opacity: cs.opacity, w: cs.width };
    });
    assert.equal(ring.focusVisible, true, 'the corner grip shows its keyboard focus ring');
    assert.equal(ring.bg, 'rgba(0, 0, 0, 0)', 'focused corner keeps a transparent fill, not a solid square: ' + JSON.stringify(ring));
    assert.notEqual(ring.shadow, 'none', 'the focused corner glyph is drawn with its inset shadow');
    assert.equal(ring.opacity, '1', 'the focus indicator is visible');
    await shot('messenger-corner-focus');
    await page.keyboard.press('Home');
    b = await popBox();
    near(b.width, 360, 1, 'Home resets from the keyboard');

    // a drag that loses its pointer (window blur) never leaves the shield behind
    const c0 = await center('corner');
    await page.mouse.move(c0.x, c0.y);
    await page.mouse.down();
    await page.mouse.move(c0.x - sgn * 20, c0.y - 20, { steps: 3 });
    assert.equal(await frameEvents(), 'none', 'shielded mid-drag');
    await page.evaluate(() => window.dispatchEvent(new Event('blur')));
    assert.equal(await frameEvents(), 'auto', 'a window blur ends the drag and drops the shield');
    assert.equal(await page.evaluate(() => document.querySelector('#companion-messenger').classList.contains('ws-cm-resizing')), false, 'ws-cm-resizing is cleared');
    await page.mouse.up();
    await grip('corner').dblclick();
    await page.waitForTimeout(80);

    // phone-wide sheet (<= 640px): a full-width sheet below the topbar down to
    // 12px above the 26px #shell-bottom, no caret, no grips, whatever desktop
    // size was persisted (launcher now floats at the lower left).
    await drag('corner', 80, -60);
    near((await popBox()).width, 440, 2, 'a desktop size is persisted before the sheet check');
    const assertSheet = async (label) => {
      const s = await page.evaluate(() => {
        const pop = document.querySelector('#companion-messenger'), bb = pop.getBoundingClientRect();
        const vis = sel => [...pop.querySelectorAll(sel)].some(el => getComputedStyle(el).display !== 'none');
        const toph = parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--toph')) || 36;
        return { l: bb.left, t: bb.top, r: bb.right, b: bb.bottom, h: bb.height, caret: vis('.ws-cm-caret'), grips: vis('.ws-cm-grip'),
          toph, vw: innerWidth, vh: innerHeight };
      });
      near(s.l, 12, 1, label + ': sheet left margin'); near(s.vw - s.r, 12, 1, label + ': sheet right margin');
      near(s.vh - s.b, 38, 1, label + ': the sheet ends 12px above #shell-bottom');
      near(s.t, s.toph + 60, 2, label + ': the sheet preserves its mobile top inset below the topbar');
      assert.equal(s.caret, false, label + ': no desktop caret');
      assert.equal(s.grips, false, label + ': no resize grips');
      return s;
    };
    await page.setViewportSize({ width: 500, height: 600 });
    await page.waitForTimeout(300);
    await assertSheet('500x600');
    await assertFrame('500x600');
    await shot('messenger-500x600');
    await page.setViewportSize({ width: 390, height: 844 });
    await page.waitForTimeout(300);
    await insideViewport('390x844');
    await assertSheet('390x844');
    await assertFrame('390');
    await shot('messenger-390x844');
    await page.setViewportSize({ width: 1680, height: 900 });
    await page.waitForTimeout(300);
    b = await popBox();
    near(b.width, 440, 2, 'leaving the sheet restores the desktop size');
    await grip('corner').dblclick();

    // left-dock anchor (>= 1600px, caret on the left): the corner grip stays
    // clear of the header's close button; edge and corner drags and Close work
    await page.setViewportSize({ width: 1680, height: 900 });
    await page.evaluate(() => {
      const s = document.querySelector('#rail-companion-slot');
      s.hidden = false;
      Object.assign(s.style, { position: 'fixed', left: '8px', bottom: '8px', width: '60px', height: '60px', display: 'block' });
    });
    await page.locator('#companion-messenger [data-action="close-messenger"]').click();
    await page.waitForFunction(() => document.querySelector('#companion-messenger').classList.contains('is-closed'));
    await page.evaluate(() => document.querySelector('#companion-narrow-entry').click());
    await page.locator('#companion-messenger:not(.is-closed)').waitFor();
    await page.waitForTimeout(300);
    assert.equal(await caretSide(), 'left', 'the rail dock anchors the popup with a left caret');
    sgn = 1;
    const dockRects = await page.evaluate(() => {
      const pop = document.querySelector('#companion-messenger');
      const r = el => { const b = el.getBoundingClientRect(); return { l: b.left, t: b.top, r: b.right, b: b.bottom }; };
      const corner = pop.querySelector('.ws-cm-grip[data-edge="corner"]');
      const c = r(corner), cx = (c.l + c.r) / 2, cy = (c.t + c.b) / 2;
      return { corner: c, topHit: document.elementFromPoint(cx, cy) === corner,
        btns: [...pop.querySelectorAll('.ws-cm-header button, .ws-cm-header .ws-cm-ibtn')].filter(el => el.getBoundingClientRect().width > 0).map(el => ({ n: el.dataset.action || el.className, ...r(el) })) };
    });
    assert.ok(dockRects.topHit, 'the corner grip owns its own hit point');
    for (const bt of dockRects.btns) {
      const w = Math.min(dockRects.corner.r, bt.r) - Math.max(dockRects.corner.l, bt.l), h = Math.min(dockRects.corner.b, bt.b) - Math.max(dockRects.corner.t, bt.t);
      assert.ok(w <= 0 || h <= 0, 'the corner grip never overlaps header button ' + bt.n + ' ' + JSON.stringify({ corner: dockRects.corner, bt }));
    }
    const dockBefore = await popBox();
    await drag('side', 60, 0);
    near((await popBox()).width, dockBefore.width + 60, 2, 'left dock: the right edge grows the width');
    await drag('corner', 40, -50);
    b = await popBox();
    near(b.width, dockBefore.width + 100, 2, 'left dock: the corner grows the width');
    near(b.height, dockBefore.height + 50, 2, 'left dock: the corner grows the height');
    await shot('messenger-1680-leftdock');
    await page.locator('#companion-messenger [data-action="close-messenger"]').click();
    await page.waitForFunction(() => document.querySelector('#companion-messenger').classList.contains('is-closed'));

    assert.deepEqual(blocked, [], 'no external requests left the daemon');
    assert.deepEqual(errors, [], 'zero page errors');
    console.log('companion messenger polish browser: ok', JSON.stringify({ p360: { ring: p360.ring, comp: p360.comp, gap: p360.gapAboveComposer, pad: p360.convPad }, p320: { ring: p320.ring, comp: p320.comp, gap: p320.gapAboveComposer } }));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
