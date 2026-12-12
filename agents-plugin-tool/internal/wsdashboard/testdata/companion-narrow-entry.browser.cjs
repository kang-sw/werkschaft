// Run by TestCompanionNarrowEntryBrowser.
// The entry uses the persistent wide rail footer (and Home), and a draggable
// floating launcher for overlay drawers and collapsed rails. It starts at the
// measured lower-left of the right board in two-column layouts and lower-left
// above the composer in one-column layouts, stays clear of composer/mic/send/
// dial/toolbar/drawer/bottom-bar controls, preserves symmetric composer
// geometry in both themes, persists per-layout positions, clamps temporarily
// on resize, survives frame/dock transitions, and opens a usable Companion
// Messenger in all four directions.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);
const POS_KEY = 'ws.companion.launcher.position';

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

    const probe = () => page.evaluate((posKey) => {
      const rect = el => {
        if (!el) return null;
        const b = el.getBoundingClientRect();
        return { left: b.left, top: b.top, right: b.right, bottom: b.bottom, width: b.width, height: b.height };
      };
      const visible = el => {
        if (!el) return false;
        const b = el.getBoundingClientRect();
        const win = el.ownerDocument?.defaultView || window;
        const s = win.getComputedStyle(el);
        return b.width > 0 && b.height > 0 && s.visibility !== 'hidden' && s.display !== 'none';
      };
      const entry = document.querySelector('#companion-narrow-entry');
      const box = entry?.closest('.ws-companion-entry') || null;
      const slot = document.querySelector('#rail-companion-slot');
      const gear = box?.querySelector('.ws-companion-entry-gear:not(.ws-companion-remote)') || null;
      const remote = box?.querySelector('.ws-companion-remote') || null;
      const badge = entry?.querySelector('.ws-companion-unread') || null;
      const pop = document.querySelector('#companion-messenger');
      const style = entry ? getComputedStyle(entry) : null;
      const frame = document.querySelector('.sframe.on');
      const fb = frame && visible(frame) ? frame.getBoundingClientRect() : null;
      const inner = frame ? (() => { try { return frame.contentDocument; } catch (_) { return null; } })() : null;

      const guarded = [];
      const add = (name, el, dx = 0, dy = 0) => {
        if (!el || !visible(el)) return;
        const b = el.getBoundingClientRect();
        guarded.push({ name, left: b.left + dx, top: b.top + dy, right: b.right + dx, bottom: b.bottom + dy, width: b.width, height: b.height });
      };
      const innerRect = sel => {
        if (!inner || !fb) return null;
        const el = inner.querySelector(sel);
        if (!el || !visible(el)) return null;
        const b = el.getBoundingClientRect();
        return { left: b.left + fb.left, top: b.top + fb.top, right: b.right + fb.left, bottom: b.bottom + fb.top, width: b.width, height: b.height };
      };

      document.querySelectorAll('.dwrap > .top button').forEach(el => add('topbar button', el));
      add('bottom bar', document.querySelector('#shell-bottom'));
      if (inner && fb) {
        inner.querySelectorAll('.dr-handle, .dr-fold').forEach(el => add('drawer handle', el, fb.left, fb.top));
        add('composer', inner.querySelector('.composer'), fb.left, fb.top);
        add('send', inner.querySelector('.csend'), fb.left, fb.top);
        add('mic', inner.querySelector('#cvox'), fb.left, fb.top);
        add('dial', inner.querySelector('.d-board-dial'), fb.left, fb.top);
        add('board toolbar', inner.querySelector('.board-toolbar'), fb.left, fb.top);
      }

      const compEl = inner?.querySelector('.composer') || null;
      const compStyle = compEl && inner?.defaultView ? inner.defaultView.getComputedStyle(compEl) : null;
      return {
        width: window.innerWidth,
        height: window.innerHeight,
        entryDisplay: style ? style.display : 'missing',
        entryBorder: style ? style.borderTopWidth : '',
        entryBox: rect(entry),
        slotDisplay: slot ? getComputedStyle(slot).display : 'missing',
        inSlot: !!(slot && box && slot.contains(box)),
        gearVisible: visible(gear),
        gearDisplay: gear ? getComputedStyle(gear).display : 'missing',
        remotePresent: !!remote,
        remoteVisible: visible(remote),
        remoteDisplay: remote ? getComputedStyle(remote).display : 'missing',
        badgeHidden: badge ? badge.hidden : true,
        badgeText: badge ? badge.textContent : '',
        expanded: entry?.getAttribute('aria-expanded') || '',
        label: entry?.getAttribute('aria-label') || '',
        popupOpen: !!pop && !pop.classList.contains('is-closed') && pop.getAttribute('aria-hidden') !== 'true',
        brainSrc: pop?.querySelector('iframe.ws-cm-frame')?.getAttribute('src') || '',
        popupBox: rect(pop),
        place: box?.dataset.place || '',
        storedPos: localStorage.getItem(posKey),
        topbarBox: rect(document.querySelector('.dwrap > .top')),
        bottomBarBox: rect(document.querySelector('#shell-bottom')),
        rightBoardBox: innerRect('#bcol'),
        leftPaneBox: innerRect('#conv-gal') || innerRect('.convo-shell') || innerRect('#convo'),
        composerBox: innerRect('.composer'),
        insetAttr: inner ? inner.documentElement.hasAttribute('data-companion-entry-float') : false,
        composerMargins: compStyle ? [compStyle.marginLeft, compStyle.marginRight] : [],
        guarded
      };
    }, POS_KEY);

    const overlaps = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
    const assertClear = (p, label, requireComposer = true) => {
      const hit = p.guarded.filter(g => overlaps(p.entryBox, g)).map(g => g.name);
      assert.deepEqual(hit, [], label + ': the entry covers ' + hit.join(', ') + ' entry=' + JSON.stringify(p.entryBox));
      if (requireComposer) {
        assert.ok(p.guarded.some(g => g.name === 'composer') && p.guarded.some(g => g.name === 'send'),
          label + ': the composer and its send button were measured');
      }
      assert.ok(p.guarded.some(g => g.name === 'bottom bar'), label + ': bottom bar was measured');
    };
    const assertInset = (p, label) => {
      assert.equal(p.insetAttr, false, label + ': no obsolete composer inset attribute');
      assert.equal(p.composerMargins[0], p.composerMargins[1], label + ': composer margins remain symmetric');
    };
    const assertInside = (p, label) => {
      const b = p.entryBox;
      assert.ok(b.left >= 0 && b.top >= 0 && b.right <= p.width + 0.5 && b.bottom <= p.height + 0.5, label + ': entry sits inside the viewport ' + JSON.stringify(b));
      if (p.topbarBox && p.place === 'float') {
        assert.ok(b.top >= p.topbarBox.bottom - 0.5, label + ': floating entry stays below topbar');
      }
      if (p.bottomBarBox && p.place === 'float') {
        assert.ok(b.bottom <= p.bottomBarBox.top + 0.5, label + ': floating entry stays above #shell-bottom');
      }
    };
    const assertReachable = async label => {
      const hit = await page.evaluate(() => {
        const e = document.querySelector('#companion-narrow-entry');
        const b = e.getBoundingClientRect();
        const el = document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2);
        return !!el && (el === e || e.contains(el));
      });
      assert.ok(hit, label + ': nothing covers the entry center');
    };
    // Verify real hit targets at the centers of visible frame controls & bottom bar:
    // the shell floating launcher must never intercept clicks destined for them.
    const assertControlHitTargets = async label => {
      const blockedControls = await page.evaluate(() => {
        const box = document.querySelector('.ws-companion-entry');
        const frame = document.querySelector('.sframe.on');
        const fb = frame ? frame.getBoundingClientRect() : null;
        const inner = frame ? (() => { try { return frame.contentDocument; } catch (_) { return null; } })() : null;
        const hits = [];
        const checkShellPoint = (name, x, y) => {
          const el = document.elementFromPoint(x, y);
          if (el && box && (el === box || box.contains(el))) hits.push(name);
        };
        const bottom = document.querySelector('#shell-bottom');
        if (bottom) {
          const b = bottom.getBoundingClientRect();
          if (b.width > 0 && b.height > 0) checkShellPoint('bottom bar', b.left + b.width / 2, b.top + b.height / 2);
        }
        if (inner && fb) {
          const sels = [
            ['composer', '.composer'],
            ['send', '.csend'],
            ['mic', '#cvox'],
            ['dial', '.d-board-dial'],
            ['board toolbar', '.board-toolbar']
          ];
          for (const [name, sel] of sels) {
            const el = inner.querySelector(sel);
            if (!el) continue;
            const cs = inner.defaultView?.getComputedStyle(el);
            const r = el.getBoundingClientRect();
            if (!cs || cs.display === 'none' || cs.visibility === 'hidden' || !(r.width > 0) || !(r.height > 0)) continue;
            const px = fb.left + r.left + r.width / 2;
            const py = fb.top + r.top + r.height / 2;
            if (px >= 0 && px < window.innerWidth && py >= 0 && py < window.innerHeight) {
              checkShellPoint(name, px, py);
            }
          }
        }
        return hits;
      });
      assert.deepEqual(blockedControls, [], label + ': launcher intercepts control hit target(s): ' + blockedControls.join(', '));
    };

    const openAndClose = async (label) => {
      await page.locator('#companion-narrow-entry').click();
      await page.locator('#companion-messenger:not(.is-closed)').waitFor();
      await page.waitForTimeout(300);
      const open = await probe();
      assert.equal(open.expanded, 'true', label + ': entry reports the open messenger');
      assert.equal(open.popupOpen, true, label + ': messenger popup opens');
      assert.equal(open.brainSrc, '/s/boardsession?frame=1&compact=1', label + ': the ready Brain frame is mounted');
      assert.ok(open.popupBox.left >= 0 && open.popupBox.top >= 0 && open.popupBox.right <= open.width + 0.5 && open.popupBox.bottom <= open.height + 0.5,
        label + ': popup stays inside the viewport ' + JSON.stringify(open.popupBox));
      assert.ok(open.popupBox.width >= 240 && open.popupBox.height >= 240, label + ': popup keeps a usable size');
      await shot(label.replace(/\W+/g, '-') + '-open');
      const covered = overlaps(open.popupBox, open.entryBox);
      if (covered) await page.locator('#companion-messenger [data-action="close-messenger"]').click();
      else await page.locator('#companion-narrow-entry').click();
      await page.waitForFunction(() => document.querySelector('#companion-messenger').classList.contains('is-closed'));
      assert.equal((await probe()).expanded, 'false', label + ': the messenger closes');
      return { ...open, covered };
    };

    const dragLauncherTo = async (targetX, targetY) => {
      const before = await probe();
      const sx = before.entryBox.left + before.entryBox.width / 2;
      const sy = before.entryBox.top + before.entryBox.height / 2;
      await page.mouse.move(sx, sy);
      await page.mouse.down();
      await page.mouse.move((sx + targetX) / 2, (sy + targetY) / 2, { steps: 4 });
      await page.mouse.move(targetX, targetY, { steps: 6 });
      await page.mouse.up();
      await page.waitForTimeout(120);
      return probe();
    };

    // Hiding the entry reserves no composer space in either theme.
    const checkThemes = async () => {
      for (const theme of ['dark', 'light']) {
        await page.evaluate(theme => {
          document.documentElement.setAttribute('data-theme', theme);
          const inner = document.querySelector('.sframe.on')?.contentDocument;
          if (inner) inner.documentElement.setAttribute('data-theme', theme);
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

    // Ensure microphone button (#cvox) is visible inside the fixture frame so
    // default clearance and hit-target assertions exercise it directly too.
    await page.evaluate(() => {
      const inner = document.querySelector('.sframe.on')?.contentDocument;
      const mic = inner?.querySelector('#cvox');
      if (mic) mic.hidden = false;
    });
    await page.waitForTimeout(150);

    await checkThemes();

    // 1. Automatic two-column at 1280x800 (above 1100px threshold):
    // starts at lower-left of the visible right board, clear of controls.
    const narrow = await probe();
    assert.equal(narrow.slotDisplay, 'none', 'closed drawer reserves no entry footer');
    assert.equal(narrow.entryDisplay, 'grid', 'floating entry is shown below 1600px');
    assert.equal(narrow.entryBorder, '0px', 'entry is borderless');
    assert.ok(narrow.entryBox.width >= 43 && narrow.entryBox.height >= 43, 'entry keeps 44x44 tap target');
    assert.equal(narrow.place, 'float', '1280x800 closed drawer: floating launcher');
    assert.equal(narrow.gearVisible, false, '1280x800 float: gear hidden');
    if (narrow.remotePresent) assert.equal(narrow.remoteVisible, false, '1280x800 float: remote hidden');
    assert.ok(narrow.rightBoardBox, '1280x800: right board measured');
    assert.ok(narrow.entryBox.left >= narrow.rightBoardBox.left && narrow.entryBox.left <= narrow.rightBoardBox.left + 40,
      '1280x800 split default sits at lower-left of right board: ' + JSON.stringify({ entry: narrow.entryBox, board: narrow.rightBoardBox }));
    assert.ok(narrow.entryBox.bottom <= narrow.bottomBarBox.top && narrow.entryBox.bottom >= narrow.rightBoardBox.bottom - 90,
      '1280x800 split default sits near the bottom of right board above bottom bar');
    assertInside(narrow, '1280x800');
    assertClear(narrow, '1280x800');
    assertInset(narrow, '1280x800');
    await assertReachable('1280x800');
    await assertControlHitTargets('1280x800');
    assert.ok(narrow.label, 'entry has a localized label');
    assert.equal(narrow.popupOpen, false);
    await shot('narrow-entry-closed');
    const open = await openAndClose('1280x800');
    assert.equal(open.covered, false, '1280x800: popup opens above the lower-left launcher without covering it');
    assert.ok(open.popupBox.bottom <= open.entryBox.top + 1, '1280x800: popup sits above the launcher');

    // Open overlay drawer at 1280x800: launcher remains floating and valid.
    await page.evaluate(() => document.documentElement.classList.add('rail-open'));
    await page.waitForTimeout(300);
    const drawer = await probe();
    assert.equal(drawer.place, 'float', '1280x800 open drawer: stays floating');
    assertInside(drawer, '1280x800 open drawer');
    assertClear(drawer, '1280x800 open drawer');
    await checkThemes();
    await page.evaluate(() => document.documentElement.classList.remove('rail-open'));
    await page.waitForTimeout(300);

    // 2. Forced tabs at 1280x800 (#grid data-layout="tabs"):
    // switches to one-column lower-left above the visible composer.
    await page.evaluate(() => {
      const grid = document.querySelector('.sframe.on').contentDocument.querySelector('#grid');
      grid.setAttribute('data-layout', 'tabs');
      grid.setAttribute('data-tab', 'convo');
    });
    await page.waitForTimeout(250);
    const forcedTabs = await probe();
    assert.equal(forcedTabs.place, 'float', 'forced tabs: floating launcher');
    assert.ok(forcedTabs.composerBox, 'forced tabs: composer visible');
    assert.ok(Math.abs(forcedTabs.entryBox.left - forcedTabs.composerBox.left) <= 4,
      'forced tabs: aligned to left edge of composer ' + JSON.stringify({ entry: forcedTabs.entryBox, composer: forcedTabs.composerBox }));
    assert.ok(forcedTabs.entryBox.bottom <= forcedTabs.composerBox.top,
      'forced tabs: sits above visible composer');
    assertInside(forcedTabs, '1280x800 forced tabs');
    assertClear(forcedTabs, '1280x800 forced tabs');
    await assertReachable('1280x800 forced tabs');
    await assertControlHitTargets('1280x800 forced tabs');
    await page.evaluate(() => {
      const grid = document.querySelector('.sframe.on').contentDocument.querySelector('#grid');
      grid.removeAttribute('data-layout');
    });
    await page.waitForTimeout(250);

    // 3. Drag cancellation (Escape), cross-divider drag into left column,
    // click suppression, 4-direction popup placement, temporary clamp, reload persistence & keyboard reset.
    const splitOrigin = (await probe()).entryBox;
    // Escape cancels mid-drag without saving or opening popup (far drag AND short drag
    // staying inside the 44x44 button with delayed release over the restored button).
    await page.mouse.move(splitOrigin.left + 22, splitOrigin.top + 22);
    await page.mouse.down();
    await page.mouse.move(140, 260, { steps: 6 });
    await page.keyboard.press('Escape');
    await page.mouse.up();
    await page.waitForTimeout(120);
    const afterEscape = await probe();
    assert.ok(Math.abs(afterEscape.entryBox.left - splitOrigin.left) <= 2 && Math.abs(afterEscape.entryBox.top - splitOrigin.top) <= 2,
      'Escape restores launcher to its pre-drag origin');
    assert.equal(afterEscape.popupOpen, false, 'cancelled drag never opens popup');
    assert.equal(afterEscape.storedPos, null, 'cancelled drag writes no storage');

    // Short 8px horizontal drag inside the button -> Escape -> wait 80ms -> release over restored button
    await page.mouse.move(splitOrigin.left + 22, splitOrigin.top + 22);
    await page.mouse.down();
    await page.mouse.move(splitOrigin.left + 30, splitOrigin.top + 22, { steps: 3 });
    await page.keyboard.press('Escape');
    await page.waitForTimeout(80);
    await page.mouse.up();
    await page.waitForTimeout(120);
    const afterShortEscape = await probe();
    assert.ok(Math.abs(afterShortEscape.entryBox.left - splitOrigin.left) <= 2 && Math.abs(afterShortEscape.entryBox.top - splitOrigin.top) <= 2,
      'short Escape restores launcher to origin');
    assert.equal(afterShortEscape.popupOpen, false, 'short Escape + delayed release over restored button never toggles popup');
    assert.equal(afterShortEscape.storedPos, null, 'short Escape writes no storage');
    // Subsequent clean click still opens and closes Messenger normally
    await openAndClose('1280x800 after short Escape');

    // Drag across two-column divider into the left column (clear of fixed bars)
    const draggedLeft = await dragLauncherTo(140, 260);
    assert.equal(draggedLeft.popupOpen, false, 'completing a drag never opens the popup');
    assert.ok(draggedLeft.leftPaneBox && draggedLeft.entryBox.left < draggedLeft.rightBoardBox.left,
      'two-column drag crosses the divider into the left column: ' + JSON.stringify({ entry: draggedLeft.entryBox, board: draggedLeft.rightBoardBox }));
    assertInside(draggedLeft, '1280x800 dragged left');
    assert.ok(draggedLeft.storedPos && JSON.parse(draggedLeft.storedPos).split, 'split drag persisted to localStorage');
    // Clicking after drag opens and closes cleanly
    await openAndClose('1280x800 dragged');

    // Four popup directions: below (top-left), right (mid-left short), left (mid-right short)
    const nearTop = await dragLauncherTo(80, 66);
    assertInside(nearTop, '1280x800 near top');
    const belowOpen = await openAndClose('1280x800 popup below');
    assert.ok(belowOpen.popupBox.top >= belowOpen.entryBox.bottom - 1, 'near-top launcher opens popup below');

    await page.setViewportSize({ width: 1280, height: 640 });
    await page.waitForTimeout(250);
    await dragLauncherTo(42, 330);
    const rightOpen = await openAndClose('1280x640 popup right');
    assert.ok(rightOpen.popupBox.left >= rightOpen.entryBox.right - 1, 'mid-left launcher opens popup to the right');

    await dragLauncherTo(1220, 330);
    const leftOpen = await openAndClose('1280x640 popup left');
    assert.ok(leftOpen.popupBox.right <= leftOpen.entryBox.left + 1, 'mid-right launcher opens popup to the left');

    // Save a far-right split coordinate at 1280x800 and test temporary clamp + reload persistence
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.waitForTimeout(250);
    const savedSplitState = await dragLauncherTo(1160, 420);
    const savedSplitJson = savedSplitState.storedPos;
    const savedSplitBox = savedSplitState.entryBox;
    assert.ok(savedSplitBox.left > 1000, 'saved split coordinate sits far right');

    // Temporary viewport shrink (manual split at 820x560; iframe width >= 760px) clamps visually without overwriting stored split
    await page.setViewportSize({ width: 820, height: 560 });
    // Let the shell's resize -> sync -> settings roundtrip settle before forcing manual split.
    await page.waitForTimeout(120);
    await page.evaluate(() => {
      const grid = document.querySelector('.sframe.on').contentDocument.querySelector('#grid');
      grid.setAttribute('data-layout', 'split');
    });
    await page.waitForTimeout(250);
    const clampedSplit = await probe();
    assertInside(clampedSplit, '820x560 clamped split');
    assert.equal(clampedSplit.storedPos, savedSplitJson, 'temporary clamp preserves saved split preference');

    // Growing back to 1280x800 restores exact saved split coordinate
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.evaluate(() => {
      const grid = document.querySelector('.sframe.on').contentDocument.querySelector('#grid');
      grid.removeAttribute('data-layout');
    });
    await page.waitForTimeout(250);
    const restoredSplit = await probe();
    assert.ok(Math.abs(restoredSplit.entryBox.left - savedSplitBox.left) <= 2 && Math.abs(restoredSplit.entryBox.top - savedSplitBox.top) <= 2,
      'growing back restores exact split coordinate');

    // Reload persistence at 1280x800
    await page.reload();
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.waitForFunction(() => {
      const d = document.querySelector('.sframe.on')?.contentDocument;
      return d?.readyState === 'complete' && d?.querySelector('#grid')?.getAttribute('data-layout') === 'auto';
    });
    await page.locator('#companion-narrow-entry').waitFor({ state: 'visible' });
    await page.waitForTimeout(300);
    const reloadedSplit = await probe();
    assert.ok(Math.abs(reloadedSplit.entryBox.left - savedSplitBox.left) <= 2 && Math.abs(reloadedSplit.entryBox.top - savedSplitBox.top) <= 2,
      'reload restores persisted split coordinate');

    // Keyboard Arrow movement and Home reset
    await page.locator('#companion-narrow-entry').focus();
    await page.keyboard.press('ArrowLeft');
    await page.waitForTimeout(80);
    const afterArrow = await probe();
    assert.ok(Math.abs((reloadedSplit.entryBox.left - afterArrow.entryBox.left) - 16) <= 1, 'ArrowLeft moves launcher 16px left');
    await page.keyboard.press('Home');
    await page.waitForTimeout(120);
    const afterHome = await probe();
    assert.ok(afterHome.entryBox.left >= afterHome.rightBoardBox.left && afterHome.entryBox.left <= afterHome.rightBoardBox.left + 40,
      'Home resets split launcher back to right-board lower-left');
    assert.equal(afterHome.storedPos, null, 'Home removes saved split position');

    // 4. Manual split from 760px (820x800 shell -> iframe >= 760px and < 1100px with data-layout="split"):
    await page.setViewportSize({ width: 820, height: 800 });
    // Let the shell's resize -> sync -> settings roundtrip settle before forcing manual split.
    await page.waitForTimeout(120);
    await page.evaluate(() => {
      const grid = document.querySelector('.sframe.on').contentDocument.querySelector('#grid');
      grid.setAttribute('data-layout', 'split');
    });
    await page.waitForTimeout(250);
    const manualSplit = await probe();
    assert.equal(manualSplit.place, 'float', '820x800 manual split: floating launcher');
    assert.ok(manualSplit.rightBoardBox, '820x800 manual split: right board visible');
    assert.ok(manualSplit.entryBox.left >= manualSplit.rightBoardBox.left && manualSplit.entryBox.left <= manualSplit.rightBoardBox.left + 40,
      '820x800 manual split starts at lower-left of right board: ' + JSON.stringify({ entry: manualSplit.entryBox, board: manualSplit.rightBoardBox }));
    assertInside(manualSplit, '820x800 manual split');
    assertClear(manualSplit, '820x800 manual split');
    await assertReachable('820x800 manual split');
    await assertControlHitTargets('820x800 manual split');
    await page.evaluate(() => {
      const grid = document.querySelector('.sframe.on').contentDocument.querySelector('#grid');
      grid.removeAttribute('data-layout');
    });

    // 5. One-column narrow screens (768x1024 and 390x844):
    // lower-left above composer, composer growth tracking, independent single persistence, board-tab fallback.
    const small = {};
    for (const [w, h] of [[768, 1024], [390, 844]]) {
      const label = w + 'x' + h;
      await page.setViewportSize({ width: w, height: h });
      await page.waitForTimeout(350);
      const p = await probe();
      assert.equal(p.entryDisplay, 'grid', label + ': floating entry is visible');
      assert.ok(p.entryBox.width >= 43 && p.entryBox.height >= 43, label + ': 44x44 tap target');
      assert.equal(p.place, 'float', label + ': floating launcher');
      assert.equal(p.gearVisible, false, label + ': gear hidden');
      assert.ok(p.composerBox, label + ': composer measured');
      assert.ok(Math.abs(p.entryBox.left - p.composerBox.left) <= 4, label + ': aligned to left edge of composer');
      assert.ok(p.entryBox.bottom <= p.composerBox.top, label + ': sits above the composer');
      assertInside(p, label);
      assertClear(p, label);
      assertInset(p, label);
      await assertReachable(label);
      await assertControlHitTargets(label);
      await checkThemes();
      await shot('narrow-entry-' + label + '-closed');
      small[label] = { entryBox: p.entryBox, popupBox: (await openAndClose(label)).popupBox };
    }

    // Composer growth at 390x844 pushes default one-column launcher upward cleanly (no polling)
    const beforeGrow = await probe();
    await page.evaluate(() => {
      const comp = document.querySelector('.sframe.on').contentDocument.querySelector('.composer');
      comp.style.minHeight = '180px';
    });
    await page.waitForTimeout(250);
    const afterGrow = await probe();
    assert.ok(afterGrow.entryBox.bottom <= afterGrow.composerBox.top, 'composer growth: launcher stays above grown composer');
    assert.ok(afterGrow.entryBox.top < beforeGrow.entryBox.top - 20, 'composer growth: launcher moved upward');
    await page.evaluate(() => {
      const comp = document.querySelector('.sframe.on').contentDocument.querySelector('.composer');
      comp.style.removeProperty('min-height');
    });
    await page.waitForTimeout(200);

    // One-column board tab (no visible composer): starts above #shell-bottom
    await page.evaluate(() => {
      const grid = document.querySelector('.sframe.on').contentDocument.querySelector('#grid');
      grid.setAttribute('data-tab', 'board');
    });
    await page.waitForTimeout(250);
    const boardOnly = await probe();
    assert.equal(boardOnly.composerBox, null, 'board tab: composer hidden');
    assertInside(boardOnly, '390x844 board tab');
    assertClear(boardOnly, '390x844 board tab', false);
    assert.ok(boardOnly.entryBox.bottom <= boardOnly.bottomBarBox.top && boardOnly.entryBox.bottom >= boardOnly.bottomBarBox.top - 40,
      'board tab: launcher rests just above #shell-bottom');
    await page.evaluate(() => {
      const grid = document.querySelector('.sframe.on').contentDocument.querySelector('#grid');
      grid.setAttribute('data-tab', 'convo');
    });
    await page.waitForTimeout(250);

    // Drag in one-column mode -> independent 'single' preference survives reload
    const draggedSingle = await dragLauncherTo(280, 240);
    const savedSingleBox = draggedSingle.entryBox;
    assert.ok(draggedSingle.storedPos && JSON.parse(draggedSingle.storedPos).single, 'single-column drag persisted');
    await page.reload();
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.waitForFunction(() => {
      const d = document.querySelector('.sframe.on')?.contentDocument;
      return d?.readyState === 'complete' && d?.querySelector('#grid')?.getAttribute('data-layout') === 'auto';
    });
    await page.locator('#companion-narrow-entry').waitFor({ state: 'visible' });
    await page.waitForTimeout(300);
    const reloadedSingle = await probe();
    assert.ok(Math.abs(reloadedSingle.entryBox.left - savedSingleBox.left) <= 2 && Math.abs(reloadedSingle.entryBox.top - savedSingleBox.top) <= 2,
      'reload restores persisted single-column coordinate');
    await page.locator('#companion-narrow-entry').focus();
    await page.keyboard.press('Home');
    await page.waitForTimeout(100);

    // 6. In-shell active frame change (/s/livesession -> /s/boardsession -> /s/livesession) at 1280x800:
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.waitForTimeout(200);
    const hasBoardLink = await page.locator('#rail a[href="/s/boardsession"]').count();
    if (hasBoardLink > 0) {
      await page.evaluate(() => document.querySelector('#rail a[href="/s/boardsession"]').click());
      await page.waitForFunction(() => {
        const path = document.querySelector('.sframe.on')?.contentWindow?.location?.pathname || '';
        return location.pathname === '/s/boardsession' && path === '/s/boardsession';
      });
    } else {
      await page.goto(base + '/s/boardsession');
    }
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('#companion-narrow-entry').waitFor({ state: 'visible' });
    await page.waitForTimeout(300);
    const switched = await probe();
    assert.equal(switched.place, 'float', 'frame change: floating launcher remains active');
    assertInside(switched, 'boardsession 1280x800');
    assertClear(switched, 'boardsession 1280x800', false);
    await assertReachable('boardsession 1280x800');
    await openAndClose('boardsession 1280x800');

    // Switch back to livesession in-shell for wide dock, collapsed rail, unread badge & dock roundtrip checks
    const hasLiveLink = await page.locator('#rail a[href="/s/livesession"]').count();
    if (hasLiveLink > 0) {
      await page.evaluate(() => document.querySelector('#rail a[href="/s/livesession"]').click());
      await page.waitForFunction(() => {
        const path = document.querySelector('.sframe.on')?.contentWindow?.location?.pathname || '';
        return location.pathname === '/s/livesession' && path === '/s/livesession';
      });
    } else {
      await page.goto(base + '/s/livesession');
    }
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('#companion-narrow-entry').waitFor({ state: 'visible' });
    await page.waitForTimeout(300);

    // Save a split position before dock/undock transition
    const preDock = await dragLauncherTo(200, 320);

    // 7. Wide 1680x900 expanded dock, unread badge, auxiliary controls & collapsed rail roundtrip:
    await page.setViewportSize({ width: 1680, height: 900 });
    await page.waitForTimeout(300);
    await page.evaluate(() => {
      document.dispatchEvent(new CustomEvent('ws-companion-brain-unread', { detail: { epoch: 'test-unread', seq: 9, unread: 3 } }));
      document.dispatchEvent(new CustomEvent('ws-companion-phone', { detail: { seq: 9, unreadClient: 3, unreadAgent: 0 } }));
    });
    await page.waitForTimeout(100);
    const wide = await probe();
    assert.equal(wide.entryDisplay, 'grid', 'entry stays on a wide viewport with no VRM docked');
    assert.equal(wide.place, 'rail', '1680x900 no VRM: the entry rides the rail footer');
    assert.equal(wide.inSlot, true, '1680x900 no VRM: inside #rail-companion-slot');
    assert.equal(wide.gearDisplay === 'none', false, '1680x900 docked: gear is mounted and shown');
    if (wide.remotePresent) assert.equal(wide.remoteDisplay === 'none', false, '1680x900 docked: remote is mounted and shown');
    assert.equal(wide.badgeHidden, false, '1680x900 docked: unread badge visible');
    assert.equal(wide.badgeText, '3', '1680x900 docked: unread count displayed');
    assertInside(wide, '1680x900 no VRM');
    assertClear(wide, '1680x900 no VRM');
    assertInset(wide, '1680x900 no VRM');
    await assertReachable('1680x900 no VRM');
    await checkThemes();

    await page.evaluate(() => document.documentElement.setAttribute('data-rail-collapsed', 'true'));
    await page.waitForTimeout(300);
    const collapsed = await probe();
    assert.equal(collapsed.entryDisplay, 'grid', '1680x900 collapsed rail: entry is visible');
    assert.equal(collapsed.place, 'float', '1680x900 collapsed: floating launcher');
    assert.equal(collapsed.gearVisible, false, '1680x900 collapsed float: gear hidden');
    if (collapsed.remotePresent) assert.equal(collapsed.remoteVisible, false, '1680x900 collapsed float: remote hidden');
    assert.equal(collapsed.badgeHidden, false, '1680x900 collapsed float: unread badge visible');
    assert.equal(collapsed.badgeText, '3', '1680x900 collapsed float: unread count preserved');
    assert.ok(Math.abs(collapsed.entryBox.left - preDock.entryBox.left) <= 2 && Math.abs(collapsed.entryBox.top - preDock.entryBox.top) <= 2,
      'dock -> undock roundtrip preserves saved split position');
    assertInside(collapsed, '1680x900 collapsed');
    assertInset(collapsed, '1680x900 collapsed');
    await assertReachable('1680x900 collapsed');
    await shot('narrow-entry-1680-collapsed');
    await openAndClose('1680x900 collapsed');
    await page.evaluate(() => {
      document.documentElement.removeAttribute('data-rail-collapsed');
      document.dispatchEvent(new CustomEvent('ws-companion-brain-unread', { detail: { epoch: 'test-unread', seq: 10, unread: 0 } }));
      document.dispatchEvent(new CustomEvent('ws-companion-phone', { detail: { seq: 10, unreadClient: 0, unreadAgent: 0 } }));
    });

    // 8. Avatar takeover: when vrmDocked() is true, messengerEntry stands down ('hidden')
    const takeoverPlace = await page.evaluate(() => {
      const probeEntry = window.WsCompanion.messengerEntry({
        vrmDocked: () => true,
        openSettings: () => {}
      });
      probeEntry.refresh();
      const place = probeEntry.place();
      const box = probeEntry.button.closest('.ws-companion-entry');
      const rect = probeEntry.button.getBoundingClientRect();
      const disp = box ? getComputedStyle(box).display : 'missing';
      probeEntry.dispose();
      return { place, disp, width: rect.width, height: rect.height };
    });
    assert.deepEqual(takeoverPlace, { place: 'hidden', disp: 'none', width: 0, height: 0 }, 'avatar takeover hides the launcher completely');

    // 9. Home (/) docks in the rail slot at both wide and narrow viewports:
    for (const [w, h] of [[1680, 900], [768, 1024]]) {
      await page.setViewportSize({ width: w, height: h });
      await page.goto(base + '/');
      await page.waitForFunction(() => document.documentElement.hasAttribute('data-home-rail'));
      await page.locator('#companion-narrow-entry').waitFor({ state: 'visible' });
      await page.waitForTimeout(250);
      const home = await probe();
      assert.equal(home.place, 'rail', `Home ${w}x${h}: docks in rail slot`);
      assert.equal(home.inSlot, true, `Home ${w}x${h}: inside #rail-companion-slot`);
      assert.equal(home.gearDisplay === 'none', false, `Home ${w}x${h}: gear stays available in docked rail`);
    }

    // The fixture omits tracker stores, lock broker, support choices (Home), and
    // cross-kind session-swap fragment matches (409 falls back to full frame load).
    const isFixtureMissing = u =>
      u.includes('/tracker/stores') ||
      u.includes('/api/locks') ||
      u.includes('/support/choices') ||
      (u.startsWith('409 ') && u.includes('/fragment?'));
    const appFailedUrls = failedUrls.filter(u => !isFixtureMissing(u));
    const toleratedFailed = failedUrls.length - appFailedUrls.length;
    const appConsoleErrors = consoleErrors.filter(msg =>
      !(toleratedFailed > 0 && msg.includes('Failed to load resource') && /\b(404|409|503)\b/.test(msg)));
    assert.deepEqual(blocked, [], 'no external requests left the daemon');
    assert.deepEqual(errors, [], 'zero page errors');
    assert.deepEqual(appFailedUrls, [], 'zero failed asset/companion requests');
    assert.deepEqual(appConsoleErrors, [], 'zero console errors');
    console.log('companion narrow-entry browser: ok', JSON.stringify({
      narrow: narrow.entryBox,
      forcedTabs: forcedTabs.entryBox,
      manualSplit: manualSplit.entryBox,
      draggedLeft: draggedLeft.entryBox,
      small,
      wide: wide.entryBox,
      collapsed: collapsed.entryBox,
      brainFrame: open.brainSrc
    }));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
