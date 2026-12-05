// Run by TestCompanionNarrowEntryBrowser.
// The entry uses the persistent wide rail footer, and the existing top
// placement for overlay drawers and collapsed rails. It must clear the
// composer and controls at desktop, tablet and phone sizes, preserve symmetric
// composer geometry in both themes, and open a usable Companion Messenger.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, colorScheme: 'dark' });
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
    const consoleErrors = [];
    const failedUrls = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') consoleErrors.push(m.text()); });
    page.on('response', r => { if (r.status() >= 400) failedUrls.push(r.status() + ' ' + r.url()); });

    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('#companion-narrow-entry').waitFor({ state: 'attached' });
    await page.waitForTimeout(300);

    const shot = async name => { if (shots) { fs.mkdirSync(shots, { recursive: true }); await page.screenshot({ path: path.join(shots, name + '.png') }); } };

    const probe = () => page.evaluate(() => {
      const rect = el => { const b = el.getBoundingClientRect(); return { left: b.left, top: b.top, right: b.right, bottom: b.bottom, width: b.width, height: b.height }; };
      const visible = el => { const b = el.getBoundingClientRect(); const s = getComputedStyle(el); return b.width > 0 && b.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; };
      const entry = document.querySelector('#companion-narrow-entry');
      const slot = document.querySelector('#rail-companion-slot');
      const pop = document.querySelector('#companion-messenger');
      const style = getComputedStyle(entry);
      const frame = document.querySelector('.sframe.on');
      const fb = frame.getBoundingClientRect();
      const inner = frame.contentDocument;
      // Controls the chip must never cover, in page coordinates: the shell
      // topbar buttons, the session frame's drawer handles, the composer and
      // its send button.
      const guarded = [];
      const add = (name, el, dx = 0, dy = 0) => {
        if (!el || !visible(el)) return;
        const b = el.getBoundingClientRect();
        guarded.push({ name, left: b.left + dx, top: b.top + dy, right: b.right + dx, bottom: b.bottom + dy });
      };
      document.querySelectorAll('.dwrap > .top button').forEach(el => add('topbar button', el));
      inner.querySelectorAll('.dr-handle, .dr-fold').forEach(el => add('drawer handle', el, fb.left, fb.top));
      add('composer', inner.querySelector('.composer'), fb.left, fb.top);
      add('send', inner.querySelector('.csend'), fb.left, fb.top);
      const pbox = pop ? rect(pop) : null;
      return {
        width: window.innerWidth,
        height: window.innerHeight,
        entryDisplay: style.display,
        entryBorder: style.borderTopWidth,
        entryBox: rect(entry),
        slotDisplay: slot ? getComputedStyle(slot).display : 'missing',
        expanded: entry.getAttribute('aria-expanded'),
        label: entry.getAttribute('aria-label'),
        popupOpen: !!pop && !pop.classList.contains('is-closed') && pop.getAttribute('aria-hidden') !== 'true',
        brainSrc: pop?.querySelector('iframe.ws-cm-frame')?.getAttribute('src') || '',
        popupBox: pbox,
        place: entry.closest('.ws-companion-entry')?.dataset.place || '',
        // Entry visibility and placement must never inset the composer.
        insetAttr: inner.documentElement.hasAttribute('data-companion-entry-float'),
        composerMargins: (() => { const c = inner.querySelector('.composer'); const s = c && getComputedStyle(c); return s ? [s.marginLeft, s.marginRight] : []; })(),
        composerBox: rect(inner.querySelector('.composer')),
        guarded
      };
    });

    const overlaps = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
    const assertClear = (p, label) => {
      const hit = p.guarded.filter(g => overlaps(p.entryBox, g)).map(g => g.name);
      assert.deepEqual(hit, [], label + ': the entry covers ' + hit.join(', '));
      assert.ok(p.guarded.some(g => g.name === 'composer') && p.guarded.some(g => g.name === 'send'),
        label + ': the composer and its send button were measured');
    };
    const assertInset = (p, label) => {
      assert.equal(p.insetAttr, false, label + ': no obsolete composer inset attribute');
      assert.equal(p.composerMargins[0], p.composerMargins[1], label + ': composer margins remain symmetric');
    };
    const assertInside = (p, label) => {
      const b = p.entryBox;
      assert.ok(b.left >= 0 && b.top >= 0 && b.right <= p.width && b.bottom <= p.height, label + ': entry sits inside the viewport ' + JSON.stringify(b));
    };
    // The entry is the real hit target: elementFromPoint at its center is the entry itself.
    const assertReachable = async label => {
      const hit = await page.evaluate(() => {
        const e = document.querySelector('#companion-narrow-entry');
        const b = e.getBoundingClientRect();
        const el = document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2);
        return !!el && (el === e || e.contains(el));
      });
      assert.ok(hit, label + ': nothing covers the entry center');
    };
    const openAndClose = async (label, p) => {
      await page.locator('#companion-narrow-entry').click();
      await page.locator('#companion-messenger:not(.is-closed)').waitFor();
      await page.waitForTimeout(300);
      const open = await probe();
      assert.equal(open.expanded, 'true', label + ': entry reports the open messenger');
      assert.equal(open.popupOpen, true, label + ': messenger popup opens');
      assert.equal(open.brainSrc, '/s/boardsession?frame=1&compact=1', label + ': the ready Brain frame is mounted');
      assert.ok(open.popupBox.left >= 0 && open.popupBox.top >= 0 && open.popupBox.right <= open.width && open.popupBox.bottom <= open.height,
        label + ': popup stays inside the viewport ' + JSON.stringify(open.popupBox));
      assert.ok(open.popupBox.width >= 240 && open.popupBox.height >= 240, label + ': popup keeps a usable size');
      await shot(label.replace(/\W+/g, '-') + '-open');
      // Where the popup is a sheet that covers the chip (a phone-wide
      // viewport), its own close button is the way out; elsewhere the chip toggles.
      const covered = open.popupBox.left < open.entryBox.right && open.entryBox.left < open.popupBox.right &&
        open.popupBox.top < open.entryBox.bottom && open.entryBox.top < open.popupBox.bottom;
      if (covered) await page.locator('#companion-messenger [data-action="close-messenger"]').click();
      else await page.locator('#companion-narrow-entry').click();
      await page.waitForFunction(() => document.querySelector('#companion-messenger').classList.contains('is-closed'));
      assert.equal((await probe()).expanded, 'false', label + ': the messenger closes');
      return { ...open, covered };
    };

    // Hiding the entry reserves no composer space in either theme.
    const checkThemes = async () => {
      for (const theme of ['dark', 'light']) {
        await page.evaluate(theme => {
          document.documentElement.setAttribute('data-theme', theme);
          document.querySelector('.sframe.on').contentDocument.documentElement.setAttribute('data-theme', theme);
        }, theme);
        const shown = await probe();
        assertInside(shown, theme);
        assertClear(shown, theme);
        await page.evaluate(() => document.querySelector('.ws-companion-entry').style.display = 'none');
        const hidden = await probe();
        assert.deepEqual(hidden.composerBox, shown.composerBox, theme + ': hiding entry leaves composer edges unchanged');
        assertInset(shown, theme + ' entry shown');
        assertInset(hidden, theme + ' entry hidden');
        await page.evaluate(() => document.querySelector('.ws-companion-entry').style.removeProperty('display'));
      }
    };
    await checkThemes();

    // 1280x800: the original narrow-rail check.
    const narrow = await probe();
    assert.equal(narrow.slotDisplay, 'none', 'closed drawer reserves no entry footer');
    assert.equal(narrow.entryDisplay, 'grid', 'narrow entry is shown below 1600px');
    assert.equal(narrow.entryBorder, '0px', 'entry is borderless');
    assert.ok(narrow.entryBox.width >= 32 && narrow.entryBox.height >= 32, 'entry is a usable tap target');
    assertInside(narrow, '1280x800');
    assertClear(narrow, '1280x800');
    assert.equal(narrow.place, 'top', '1280x800 closed drawer: entry uses top chrome');
    assertInset(narrow, '1280x800');
    assert.ok(narrow.label, 'entry has a localized label');
    assert.equal(narrow.popupOpen, false);
    await shot('narrow-entry-closed');
    const open = await openAndClose('1280x800', narrow);
    assert.equal(open.covered, false, '1280x800: popup anchors above the entry without covering it');

    await page.evaluate(() => document.documentElement.classList.add('rail-open'));
    await page.waitForTimeout(300);
    const drawer = await probe();
    assert.equal(drawer.place, 'top', '1280x800 open drawer: entry uses top chrome');
    assertInside(drawer, '1280x800 open drawer');
    assertClear(drawer, '1280x800 open drawer');
    await assertReachable('1280x800 open drawer');
    await checkThemes();
    await page.evaluate(() => document.documentElement.classList.remove('rail-open'));
    await page.waitForTimeout(300);

    // 768x1024 and 390x844: the one-column layout puts the full-width composer
    // above the bottom bar; the entry must clear it, the topbar and the drawer handles.
    const small = {};
    for (const [w, h] of [[768, 1024], [390, 844]]) {
      const label = w + 'x' + h;
      await page.setViewportSize({ width: w, height: h });
      await page.waitForTimeout(350);
      const p = await probe();
      assert.equal(p.entryDisplay, 'grid', label + ': narrow entry is visible');
      assert.ok(p.entryBox.width >= 32 && p.entryBox.height >= 32, label + ': entry is a usable tap target');
      assertInside(p, label);
      assertClear(p, label);
      assert.equal(p.place, 'top', label + ': the entry sits top-right');
      assertInset(p, label);
      await assertReachable(label);
      await checkThemes();
      await shot('narrow-entry-' + label + '-closed');
      small[label] = { entryBox: p.entryBox, popupBox: (await openAndClose(label, p)).popupBox };
    }

    // 1680x900: this fixture docks no VRM (empty pack), so nothing in the rail
    // slot can open the messenger and the entry stays (the VRM-docked hide is
    // covered by companion-body-click.browser.cjs); collapsing the rail keeps
    // it visible and clickable.
    await page.setViewportSize({ width: 1680, height: 900 });
    await page.waitForTimeout(300);
    const wide = await probe();
    assert.equal(wide.entryDisplay, 'grid', 'narrow entry stays on a wide viewport with no VRM docked');
    assertInside(wide, '1680x900 no VRM');
    assertClear(wide, '1680x900 no VRM');
    assert.equal(wide.place, 'rail', '1680x900 no VRM: the entry rides the rail footer');
    assertInset(wide, '1680x900 no VRM');
    await assertReachable('1680x900 no VRM');
    await checkThemes();
    await page.evaluate(() => document.documentElement.setAttribute('data-rail-collapsed', 'true'));
    await page.waitForTimeout(300);
    const collapsed = await probe();
    assert.equal(collapsed.entryDisplay, 'grid', '1680x900 collapsed rail: entry is visible');
    assertInside(collapsed, '1680x900 collapsed');
    assertClear(collapsed, '1680x900 collapsed');
    assert.equal(collapsed.place, 'top', '1680x900 collapsed: entry uses top chrome');
    assertInset(collapsed, '1680x900 collapsed');
    await assertReachable('1680x900 collapsed');
    await checkThemes();
    await shot('narrow-entry-1680-collapsed');
    await openAndClose('1680x900 collapsed', collapsed);

    // The fixture has no tracker store; that unrelated 404 is the only tolerated one.
    const appFailedUrls = failedUrls.filter(u => !u.includes('/tracker/stores'));
    const trackerMissing = failedUrls.length - appFailedUrls.length;
    const appConsoleErrors = consoleErrors.filter(msg =>
      !(trackerMissing > 0 && msg.includes('Failed to load resource') && msg.includes('404')));
    assert.deepEqual(blocked, [], 'no external requests left the daemon');
    assert.deepEqual(errors, [], 'zero page errors');
    assert.deepEqual(appFailedUrls, [], 'zero failed asset/companion requests');
    assert.deepEqual(appConsoleErrors, [], 'zero console errors');
    console.log('companion narrow-entry browser: ok', JSON.stringify({ narrow, open, small, wide, collapsed: collapsed.entryBox, brainFrame: open.brainSrc }));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
