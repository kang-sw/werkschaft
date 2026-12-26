// Relevant, offline behavior checks only; no visual matrix or runtime install.
const assert = require('node:assert/strict');
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { LOCALES, footerNames, locksMetrics, footerReady, setAlert, addOptionalTriggers, removeOptionalTriggers, followFooter } = require('./footer-fit.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, emptyBase, fixtureMode] = process.argv.slice(2);
const pointerOnly = fixtureMode === 'pointer-only';

// followFooter checks the painted mini, centre hits, and the left/alert/right
// edges, including every visible right-hand control. Also require the expected
// controls to be there and actually operate the button at its measured centre.
async function checkNarrowAlerts(page, footer, lang, entries) {
  const table = require(`../../wsi18n/tables/${lang}.json`);
  const heading = table['js.usage.heading'], weekly = table['js.usage.weekly'];
  const name = percent => table['js.usage.footer_summary'].replace('{0}', heading).replace('{1}',
    `Claude ${table['js.usage.fivehour']} 20%, ${weekly} 53%; Codex / GPT ${weekly} ${percent}%`);
  const bar = page.locator('#shell-bottom.bu');
  const button = percent => bar.getByRole('button', { name: name(percent), exact: true });
  const dialog = page.getByRole('dialog', { name: heading, exact: true });
  const short = 'Approval waiting', long = 'Approval waiting for a tool call that has been running in another session';

  async function check(width, text, optional = false) {
    const tag = `${lang}@${width} ${text === long ? 'long' : 'short'}${optional ? ' +triggers' : ''}`;
    await setAlert(page, text);
    const m = await footer.to(width, tag);
    assert.equal(m.seen.handle, 'mini', tag);
    assert.equal(m.kids[0].w, 24, tag);
    assert.deepEqual(m.kids.slice(1).map(k => k.id), optional
      ? ['ephemeral-trigger', 'locks-trigger', 'holders-trigger'] : ['locks-trigger'], tag);
    assert.equal(await bar.locator('.d-ins-entry').evaluate(el => getComputedStyle(el).display), 'none', tag);
    const counts = await bar.locator('#locks-trigger .lk-n').evaluateAll(nodes => nodes.map(el => {
      const r = el.getBoundingClientRect(), host = el.closest('button').getBoundingClientRect();
      return /^\d+$/.test(el.textContent) && getComputedStyle(el).visibility === 'visible' &&
        r.width > 0 && r.left >= host.left && r.right <= host.right && el.scrollWidth <= el.clientWidth;
    }));
    assert.deepEqual(counts, [true, true], `${tag}: local and remote lock counts stay readable`);

    const alert = await bar.locator('#talert').evaluate(el => {
      const css = getComputedStyle(el), rect = el.getBoundingClientRect(), parent = el.parentElement.getBoundingClientRect();
      const ctx = document.createElement('canvas').getContext('2d');
      ctx.font = css.font;
      return {
        text: el.textContent, overflow: el.scrollWidth - el.clientWidth,
        visible: css.visibility === 'visible' && rect.height > 0 && rect.left >= parent.left - .5 && rect.right <= parent.right + .5,
        room: el.clientWidth - parseFloat(css.paddingLeft) - parseFloat(css.paddingRight),
        // The first character on the line remains even when it has to clip.
        ellipsis: ctx.measureText(el.textContent[0] + '…').width,
        style: [css.display, css.whiteSpace, css.overflowX, css.textOverflow]
      };
    });
    const detail = `${tag}: ${JSON.stringify(alert)}`;
    assert.equal(alert.text, text, detail);
    assert.ok(alert.visible && alert.room >= alert.ellipsis, detail);
    assert.deepEqual(alert.style, ['block', 'nowrap', 'hidden', 'ellipsis'], detail);
    if (text === long) assert.ok(alert.overflow > 0, `long alert must overflow, ${detail}`);

    const toggle = bar.locator('.usage-toggle');
    assert.equal(await toggle.getAttribute('aria-label'), name(38), tag);
    assert.ok(await button(38).isVisible(), `${tag}: mini exposes the localized levels`);
    assert.equal(await toggle.getAttribute('aria-expanded'), 'false', tag);
    const edges = await toggle.evaluate(el => {
      const r = el.getBoundingClientRect(), x = r.left + r.width / 2, y = r.top + r.height / 2;
      const hit = (px, py) => el.contains(document.elementFromPoint(px, py));
      return { left: hit(r.left + 1, y), right: hit(r.right - 1, y), top: hit(x, r.top + 1), bottom: hit(x, r.bottom - 1) };
    });
    assert.deepEqual(edges, { left: true, right: true, top: true, bottom: true }, `${tag}: all four usage button edges accept pointer hits`);
    const box = await toggle.boundingBox();
    await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
    await dialog.waitFor({ state: 'visible' });
    assert.equal(await toggle.getAttribute('aria-expanded'), 'true', tag);
    await page.keyboard.press('Escape');
    await page.locator('.usage-pop').waitFor({ state: 'hidden' });
    assert.equal(await toggle.getAttribute('aria-expanded'), 'false', tag);
    if (optional) await button(39).waitFor({ state: 'visible' });
  }

  for (const width of [600, 560, 390, 360]) {
    await check(width, short);
    await check(width, long);
  }
  if (lang === 'en') {
    await addOptionalTriggers(page);
    // Opening the popover requests a refresh. The mini must expose its new value too.
    const refreshed = structuredClone(entries);
    refreshed[1].windows[0].percent = 39;
    await page.route(url => url.origin === base && url.pathname === '/rail/usage' && url.searchParams.has('refresh'),
      route => route.fulfill({ json: { entries: refreshed, warnPercent: 80, critPercent: 95 } }), { times: 1 });
    await check(600, long, true);
    await removeOptionalTriggers(page);
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1700, height: 900 }, serviceWorkers: 'allow', reducedMotion: 'reduce' });
    applyDefaultTimeouts(context);
    // Playwright's built-in blocker throws in opaque sandboxed topic frames.
    // Match the existing dashboard fixtures: forbid registration without
    // reading Navigator.serviceWorker in an opaque origin.
    const forbidWorkers = () => {
      if (self.origin === 'null') return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('Service workers forbidden in isolated Settings fixture'); };
    };
    await context.addInitScript(forbidWorkers);
    const errors = [];
    const at = Date.now();
    const entries = [{ harness: 'claude', asOf: at, windows: [
      { kind: 'five_hour', percent: 20, asOf: at, resetsAt: at + 3 * 3600000 },
      { kind: 'seven_day', percent: 53, asOf: at, resetsAt: at + 4 * 86400000 }
    ] }, { harness: 'codex', asOf: at, windows: [{ kind: 'seven_day', percent: 38, asOf: at, resetsAt: at + 4 * 86400000 }] }];
    const offlineRoute = route => {
      const url = new URL(route.request().url());
      if (![base, emptyBase].includes(url.origin)) return route.abort();
      if (url.pathname === '/rail/usage') return route.fulfill({ json: { entries: url.origin === emptyBase ? [] : entries, warnPercent: 80, critPercent: 95 } });
      if (url.pathname === '/api/locks/metrics') return route.fulfill({ json: locksMetrics() });
      return route.continue();
    };
    await context.route('**/*', offlineRoute);
    const page = await context.newPage();
    page.on('pageerror', e => errors.push(e.message));
    const current = () => page.frameLocator('iframe.sframe.on');
    const gear = page.locator('.settings-toggle');
    const editor = '#ctext + .wsc-editor';
    const dialog = page.locator('#gmenu');
    async function openSettings() {
      if (!await gear.isVisible()) await page.locator('#railbtn').click();
      await gear.click();
      await dialog.waitFor({ state: 'visible' });
    }
    async function rootIsEmpty() {
      await page.waitForFunction(() => document.documentElement.getAttribute('data-rid') === '').catch(() => {});
      await current().locator('#grid .dlanding').waitFor();
      assert.equal(await page.locator('html').getAttribute('data-rid'), '');
      assert.equal(await page.locator('.rs.cur').count(), 0);
      // The empty main panel holds only the landing lockup (d2921cf02 puts
      // the landing inside #grid); no session card is mounted.
      assert.deepEqual(await current().locator('#grid').evaluate(e => [...e.children].map(c => c.className)), ['dlanding']);
      assert.equal(await current().locator('[data-region="sessions"], #finding, #composer').count(), 0);
    }
    // Bottom-left footer: Home / Memo / Werkschaft settings / UI settings all
    // show a label (#gear included under data-can-control) without wrapping,
    // clipping or horizontal overflow.
    async function assertFooterLabels(labels) {
      assert.equal(await page.locator('html').evaluate(e => e.hasAttribute('data-can-control')), true, 'fixture grants data-can-control');
      // #upbtn unhides once the updates popover module has booted.
      await page.locator('#upbtn').waitFor({ state: 'visible' });
      const buttons = page.locator('#slot-bot-left > .bot-btn:not([hidden])');
      assert.equal(await buttons.count(), 5);
      assert.deepEqual(await buttons.locator('.bot-lbl').allTextContents(), labels);
      assert.deepEqual(await buttons.evaluateAll(els => els.map(e => e.getAttribute('aria-label'))), labels);
      assert.equal(await page.locator('#gear .bot-lbl').isVisible(), true, '#gear label is visible under data-can-control');
      const m = await page.locator('#slot-bot-left').evaluate(left => ({
        overflow: left.scrollWidth > left.clientWidth,
        pageOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth,
        parts: [...left.querySelectorAll('.bot-btn:not([hidden])')].map(b => {
          const l = b.querySelector('.bot-lbl'), br = b.getBoundingClientRect(), lr = l.getBoundingClientRect(), pr = left.getBoundingClientRect();
          const lh = parseFloat(getComputedStyle(l).lineHeight) || lr.height;
          return { shown: getComputedStyle(l).display !== 'none' && getComputedStyle(l).visibility === 'visible', clipped: b.scrollWidth > b.clientWidth, wrapped: lr.height > lh * 1.5, inside: br.left >= pr.left - .5 && br.right <= pr.right + .5, w: br.width };
        })
      }));
      assert.equal(m.overflow, false, 'bottom-left footer does not overflow horizontally');
      assert.equal(m.pageOverflow, false, 'page has no horizontal overflow');
      for (const [i, part] of m.parts.entries()) {
        assert.equal(part.shown, true, `footer button ${i} paints its label`);
        assert.equal(part.clipped, false, `footer button ${i} label is not clipped`);
        assert.equal(part.wrapped, false, `footer button ${i} label does not wrap`);
        assert.equal(part.inside, true, `footer button ${i} sits inside #slot-bot-left`);
        assert.ok(part.w > 30, `footer button ${i} shows icon plus label`);
      }
    }
    await page.goto(base + '/');
    await rootIsEmpty();
    await page.locator('.usage-meter').first().waitFor();
    await assertFooterLabels(['Home', 'Memo', 'Werkschaft settings', 'UI settings', 'Updates']);
    assert.equal(await gear.count(), 1);
    assert.equal(await current().locator('#gear, #gmenu, #p-settings').count(), 0);
    await gear.focus(); await page.keyboard.press('Enter');
    await dialog.waitFor({ state: 'visible' });
    assert.equal(await gear.getAttribute('aria-expanded'), 'true');
    assert.equal(await dialog.evaluate(e => e === document.activeElement), true);
    await page.keyboard.press('Escape'); await dialog.waitFor({ state: 'hidden' });
    assert.equal(await gear.evaluate(e => e === document.activeElement), true);
    await openSettings(); await page.locator('#settings-close').click();
    assert.equal(await gear.evaluate(e => e === document.activeElement), true);
    await openSettings(); await page.mouse.click(1600, 700);
    await dialog.waitFor({ state: 'hidden' });
    assert.equal(await gear.getAttribute('aria-expanded'), 'false');

    await page.locator('.rl[href="/s/livesession"]').click();
    // #ctext stays the composer's value owner but is a hidden backing field
    // under its rich editor sibling (44d01be77): wait for and type into the
    // visible editor, and read the canonical value from the backing field.
    await current().locator(editor).waitFor();
    assert.equal(await page.locator('html').getAttribute('data-rid'), 'livesession');
    const oldHint = await current().locator('#ctext').getAttribute('placeholder');
    const sessionFrame = page.frame({ url: /\/s\/livesession\?frame=1(?:&|$)/ });
    assert.ok(sessionFrame, 'loaded session frame is available for pointer assertions');
    if (pointerOnly) {
      await sessionFrame.evaluate(() => {
        window.__settingsFramePointerEvents = [];
        for (const type of ['pointerdown', 'click']) {
          document.addEventListener(type, event => {
            window.__settingsFramePointerEvents.push({ type, target: event.target?.tagName?.toLowerCase() || '' });
          }, true);
        }
      });
    }
    await page.evaluate(() => {
      window.__settingsPointerDown = [];
      document.addEventListener('pointerdown', e => {
        const chain = [];
        for (let node = e.target; node && chain.length < 5; node = node.parentElement) {
          const cls = typeof node.className === 'string' && node.className ? `.${node.className.split(/\s+/).join('.')}` : '';
          chain.push(`${node.tagName.toLowerCase()}${node.id ? `#${node.id}` : ''}${cls}`);
        }
        window.__settingsPointerDown.push({ chain });
      }, true);
    });
    await openSettings();
    const suppressedTarget = await page.evaluate(() => {
      const frames = document.querySelector('.frames');
      const menu = document.querySelector('#gmenu');
      const opener = document.querySelector('.settings-toggle');
      const box = frames.getBoundingClientRect();
      const points = [
        { x: box.left + box.width * .5, y: box.top + box.height * .5 },
        { x: box.left + box.width * .75, y: box.top + box.height * .25 },
        { x: box.left + 8, y: box.top + 8 }
      ];
      const point = points.find(candidate => {
        const target = document.elementFromPoint(candidate.x, candidate.y);
        return target && !menu.contains(target) && !opener.contains(target);
      });
      if (!point) throw new Error('no point over the suppressed .frames area outside #gmenu and its opener');
      const target = document.elementFromPoint(point.x, point.y);
      const cls = typeof target.className === 'string' && target.className ? `.${target.className.split(/\s+/).join('.')}` : '';
      return {
        point,
        target: `${target.tagName.toLowerCase()}${target.id ? `#${target.id}` : ''}${cls}`,
        inMenu: menu.contains(target),
        isOpener: opener.contains(target),
        framesPointerEvents: getComputedStyle(frames).pointerEvents
      };
    });
    console.log('Settings loaded-session actual suppressed-frame hit target:', JSON.stringify(suppressedTarget));
    assert.equal(suppressedTarget.inMenu, false);
    assert.equal(suppressedTarget.isOpener, false);
    assert.equal(suppressedTarget.target, 'body.dash.live.shell');
    assert.equal(suppressedTarget.framesPointerEvents, 'none');
    await page.mouse.move(suppressedTarget.point.x, suppressedTarget.point.y);
    await page.mouse.down();
    const outsidePointer = await page.evaluate(() => window.__settingsPointerDown.at(-1));
    assert.equal(outsidePointer.chain.some(name => name.startsWith('gmenu#') || name.includes('#gmenu.')), false, 'outside pointerdown target is not #gmenu');
    assert.equal(outsidePointer.chain.some(name => name.includes('settings-toggle')), false, 'outside pointerdown target is not the settings opener');
    assert.equal(await dialog.isVisible(), false, 'settings closes on the captured pointerdown');
    await page.mouse.up();
    if (pointerOnly) {
      assert.deepEqual(await sessionFrame.evaluate(() => window.__settingsFramePointerEvents), [], 'the suppressed first gesture does not reach the session frame');
    }
    assert.equal(await page.locator('html').getAttribute('data-settings-open'), null);
    assert.equal(await page.locator('.frames').evaluate(e => getComputedStyle(e).pointerEvents), 'auto');
    assert.equal(await page.locator('html').getAttribute('data-rid'), 'livesession', 'outside dismissal does not click through into the session');
    await openSettings();
    const inside = await page.locator('#gmenu [data-extra-motion="off"]').boundingBox();
    await page.mouse.move(inside.x + inside.width / 2, inside.y + inside.height / 2);
    await page.mouse.down();
    const insidePointer = await page.evaluate(() => window.__settingsPointerDown.at(-1));
    assert.equal(insidePointer.chain.some(name => name.startsWith('div#gmenu') || name.includes('#gmenu.')), true, 'inside pointerdown target remains in #gmenu');
    assert.equal(await dialog.isVisible(), true, 'inside settings pointerdown is excluded');
    await page.mouse.up();
    assert.equal(await dialog.isVisible(), true, 'inside settings control remains open');
    if (pointerOnly) {
      await current().locator('html[data-extra-motion="off"]').waitFor();
      assert.equal(await page.locator('#gmenu [data-extra-motion="off"]').getAttribute('aria-pressed'), 'true', 'inside settings control changes the loaded session');
    }
    await page.keyboard.press('Escape');
    await openSettings();
    assert.equal(await dialog.isVisible(), true, 'settings opener opens the dialog');
    const opener = await gear.boundingBox();
    await page.mouse.move(opener.x + opener.width / 2, opener.y + opener.height / 2);
    await page.mouse.down();
    const openerPointer = await page.evaluate(() => window.__settingsPointerDown.at(-1));
    assert.equal(openerPointer.chain.some(name => name.includes('settings-toggle')), true, 'opener pointerdown target remains on the opener');
    assert.equal(await dialog.isVisible(), true, 'settings opener pointerdown is excluded');
    await page.mouse.up();
    await dialog.waitFor({ state: 'hidden' });
    assert.equal(await gear.getAttribute('aria-expanded'), 'false', 'settings opener toggles the dialog closed');
    if (pointerOnly) {
      await page.mouse.click(suppressedTarget.point.x, suppressedTarget.point.y);
      await waitUntil('session frame receives post-dismissal click', async () => {
        const events = await sessionFrame.evaluate(() => window.__settingsFramePointerEvents);
        return { ok: events.some(event => event.type === 'pointerdown') && events.some(event => event.type === 'click'), detail: JSON.stringify(events) };
      });
      const frameEvents = await sessionFrame.evaluate(() => window.__settingsFramePointerEvents);
      assert.deepEqual(frameEvents.map(event => event.type), ['pointerdown', 'click'], 'a second deliberate click reaches the session frame after close');
      console.log('Settings loaded-session outside pointer: exact suppressed hit target, blocked first gesture, inside control effect, opener toggle, and post-close frame hit-testing passed.');
      await context.close();
      return;
    }
    await openSettings();
    assert.equal(await page.locator('#gmenu [data-layout]').count(), 0, 'obsolete layout switcher is removed');
    await page.locator('#gmenu [data-extra-motion="off"]').click();
    await page.locator('#gmenu [data-input="mod"]').click();
    await page.locator('#gmenu [data-theme-set="dark"]').click();
    await current().locator('#grid[data-layout="auto"]').waitFor();
    await current().locator('html[data-extra-motion="off"]').waitFor();
    await current().locator('html[data-theme="dark"]').waitFor();
    await page.waitForFunction(old => document.querySelector('.sframe.on').contentDocument.getElementById('ctext').placeholder !== old, oldHint);
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.dashboard.input')), 'mod');
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.dashboard.extraMotion')), 'off');
    assert.equal(await page.locator('#gmenu [data-extra-motion="off"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('html').getAttribute('data-theme'), 'dark');
    await page.keyboard.press('Escape');
    await current().locator(editor).fill('Preserve this stored draft');
    // Changing language while the active session frame holds a draft waits
    // (0bc7fcf24): the shell toasts instead of reloading, keeps the page
    // language and the draft, and applies ko on the user's own reload.
    await openSettings();
    await page.locator('#glang').selectOption('ko');
    assert.equal((await context.cookies()).find(c => c.name === 'ws_dashboard_lang').value, 'ko');
    await page.locator('#wstoasts .wstoast', { hasText: 'The language changed. Reload to apply it.' }).waitFor();
    assert.equal(await page.locator('html').getAttribute('data-lang'), 'en', 'the held reload leaves the page language unchanged');
    await page.keyboard.press('Escape');
    await dialog.waitFor({ state: 'hidden' });
    assert.equal(await current().locator('#ctext').inputValue(), 'Preserve this stored draft', 'the draft survives the held language change');
    await page.goBack();
    await page.waitForURL(base + '/');
    await rootIsEmpty();
    await page.locator('.rl[href="/s/livesession"]').click();
    await current().locator(editor).waitFor();
    await page.waitForFunction(() => document.querySelector('.sframe.on')?.contentDocument?.getElementById('ctext')?.value === 'Preserve this stored draft');
    await page.reload();
    await current().locator('#grid[data-layout="auto"]').waitFor();
    await current().locator('html[data-extra-motion="off"]').waitFor();
    assert.equal(await page.locator('html').getAttribute('data-lang'), 'ko');
    await current().locator(editor).waitFor();
    await page.waitForFunction(() => document.querySelector('.sframe.on')?.contentDocument?.getElementById('ctext')?.value === 'Preserve this stored draft');
    await current().locator(editor).fill('');
    await openSettings();
    assert.equal(await gear.getAttribute('aria-label'), 'UI 설정');
    assert.equal(await page.locator('#gmenu .sphd').evaluate(e => e.firstChild.textContent.trim()), 'UI 설정');
    assert.equal(await page.locator('#gmenu .settings-page-link').count(), 1);
    assert.equal((await page.locator('#gmenu .settings-page-link').textContent()).trim(), 'Werkschaft 설정');
    await page.keyboard.press('Escape');
    await assertFooterLabels(['홈', '메모', 'Werkschaft 설정', 'UI 설정', '업데이트']);
    await openSettings();
    assert.equal(await page.locator('#glang').inputValue(), 'ko');
    assert.equal(await page.locator('#gmenu [data-input="mod"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('html').getAttribute('data-theme'), 'dark');
    await page.keyboard.press('Escape');

    await page.setViewportSize({ width: 360, height: 760 });
    assert.equal(await page.locator('#rail .rfoot').count(), 0, 'retired .rfoot is absent from shell rail');
    assert.equal(await gear.isVisible(), true, '#gear is reachable in #shell-bottom without opening the rail at 360px');
    await openSettings();
    assert.equal(await dialog.evaluate(e => e.scrollWidth <= e.clientWidth), true);
    assert.equal(await page.locator('#slot-bot-left').evaluate(e => e.scrollWidth <= e.clientWidth), true);
    const bar = await page.locator('#shell-bottom').boundingBox();
    const gearBox = await gear.boundingBox();
    assert.ok(gearBox.x >= bar.x && gearBox.y >= bar.y, 'gear sits inside the bottom status bar');
    await page.locator('#settings-close').click();
    if (await page.locator('html').evaluate(e => e.classList.contains('rail-open'))) {
      await page.keyboard.press('Escape');
      await page.waitForFunction(() => !document.documentElement.classList.contains('rail-open'));
    }
    await page.locator('#shell-bottom .usage-toggle').click();
    // The page is Korean by now (#glang above); the popup's label is
    // localized (5fb017bc9), so it is js.usage.heading in ko.
    await page.getByRole('dialog', { name: '플랜 사용량', exact: true }).waitFor({ state: 'visible' });
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('.usage-toggle').getAttribute('aria-expanded'), 'false');

    await page.goto(emptyBase + '/');
    await rootIsEmpty();
    await openSettings();
    assert.equal(await page.locator('.settings-version').count(), 1);
    assert.equal(await page.locator('.lanbox').count(), 0);
    assert.equal(await page.locator('.usage-meter, .usage-column').count(), 0);
    await page.keyboard.press('Escape');
    // Footer matrix: in every locale the two sides of the bar never overlap, clip or
    // scroll, and the left labels all show or all fold where the measured widths say.
    // One page per locale is resized through every case. The in-page .rfoot (unframed
    // pages) wraps instead of truncating at 220-360px, checked in four locales.
    const footerLocale = async lang => {
      const names = footerNames(lang);
      const localized = await browser.newContext({ viewport: { width: 1700, height: 800 }, serviceWorkers: 'allow', reducedMotion: 'reduce' });
      applyDefaultTimeouts(localized);
      await localized.addInitScript(forbidWorkers);
      await localized.route('**/*', offlineRoute);
      await localized.addCookies([{ name: 'ws_dashboard_lang', value: lang, url: base }]);
      const mp = await localized.newPage();
      await mp.goto(base + '/');
      await footerReady(mp);
      assert.equal(await mp.locator('html').getAttribute('data-lang'), lang);
      const named = async () => {
        const buttons = mp.locator('#slot-bot-left > .bot-btn:not([hidden])');
        assert.deepEqual(await buttons.evaluateAll(els => els.map(e => e.getAttribute('aria-label'))), names, `${lang}: accessible names`);
        assert.deepEqual(await buttons.locator('.bot-lbl').allTextContents(), names, `${lang}: label texts`);
      };
      const footer = followFooter(mp, 1700);
      assert.equal((await footer.check(lang)).seen.labels, true, `${lang}: a bar with room folds no label`);
      await named();
      for (const w of [1100, 901, 700, 640, 601, 560, 360]) await footer.to(w, lang);
      await named();
      const trigger = await footer.band(lang);
      await footer.to(1700, lang);
      await setAlert(mp, 'Quota nearly exhausted for the current plan window');
      for (const w of [1700, 1100, 901, 1100, 700, 640, 601, 560]) {
        assert.ok((await footer.to(w, `${lang}+alert`)).alert > 0, `${lang}@${w}: the alert is on`);
      }
      if (['en', 'pt-BR', 'de', 'ko'].includes(lang)) await checkNarrowAlerts(mp, footer, lang, entries);
      await setAlert(mp, '');
      // Wide counts: Memo keeps its number and Updates shows a dot, inside their buttons.
      await mp.evaluate(() => {
        const count = document.getElementById('upcnt');
        document.querySelector('#memo-trigger .memo-badge').textContent = '128';
        count.textContent = '12';
        count.hidden = false;
      });
      const counted = await footer.to(601, `${lang}+counts`);
      assert.ok(counted.memo === true && counted.count, `${lang}: both counts are on`);
      const countsShown = async tag => {
        const m = await footer.to(1700, tag);
        assert.ok(m.seen.labels === true && m.memo === true && m.count && m.count.number, `${tag}: both counts show beside their labels`);
      };
      const countedTrigger = await footer.band(`${lang}+counts`);
      await countsShown(`${lang}+counts`);
      // (9285): both optional right-side triggers.
      await addOptionalTriggers(mp);
      assert.equal((await footer.to(601, `${lang}+triggers`)).kids.length, counted.kids.length + 2, `${lang}: both triggers are on`);
      const triggersTrigger = await footer.band(`${lang}+triggers`);
      await countsShown(`${lang}+triggers`);
      await removeOptionalTriggers(mp);
      console.log(`footer trigger ${lang}: ${trigger}px, with counts ${countedTrigger}px, with counts and both optional triggers ${triggersTrigger}px`);
      await mp.setViewportSize({ width: 1700, height: 800 });
      for (const w of ['en', 'ko', 'de', 'fr'].includes(lang) ? [220, 280, 360] : []) {
        const r = await mp.evaluate(({ w, labels }) => {
          const aside = document.createElement('aside');
          aside.className = 'rail'; aside.setAttribute('data-test-rfoot', '');
          aside.style.cssText = `position:fixed;left:0;top:80px;width:${w}px;height:auto;display:flex;flex-direction:column;transform:none;z-index:99`;
          const mk = (cls, label, icon) => `<button type="button" class="btn gear ${cls}" aria-label="${label}">${icon}</button>`;
          const gear = document.querySelector('#gear svg').outerHTML, house = '<svg class="i li" aria-hidden="true"><use href="#l-house"/></svg>';
          aside.innerHTML = `<div class="rfoot">${mk('settings-toggle', labels[3], gear)}${mk('r-config-global', labels[2], gear)}${mk('rail-home', labels[0], house)}</div>`;
          document.body.appendChild(aside);
          const foot = aside.querySelector('.rfoot'), probe = document.createElement('span');
          probe.style.cssText = 'position:absolute;visibility:hidden;white-space:nowrap;font:700 12px system-ui,sans-serif';
          document.body.appendChild(probe);
          const out = [...foot.children].map(b => {
            probe.textContent = b.getAttribute('aria-label');
            const cs = getComputedStyle(b);
            const need = probe.getBoundingClientRect().width + 14 + parseFloat(cs.columnGap || 6) + parseFloat(cs.paddingLeft) + parseFloat(cs.paddingRight);
            return { need: Math.ceil(need), width: b.getBoundingClientRect().width, shown: cs.display !== 'none', clipped: b.scrollWidth > b.clientWidth };
          });
          const res = { out, footOverflow: foot.scrollWidth > foot.clientWidth + 1, railWidth: aside.getBoundingClientRect().width };
          aside.remove(); probe.remove();
          return res;
        }, { w, labels: names });
        assert.equal(r.footOverflow, false, `${lang}: .rfoot at ${w}px does not overflow`);
        for (const b of r.out) assert.ok(b.shown && !b.clipped && b.width >= b.need - 1, `${lang}: .rfoot label fits at ${w}px (${JSON.stringify(b)})`);
      }
      await localized.unrouteAll({ behavior: 'ignoreErrors' });
      await localized.close();
    };
    // Four at a time: one after the other, eleven locales take over a minute.
    const locales = [...LOCALES];
    const lane = async () => { while (locales.length) await footerLocale(locales.shift()); };
    await Promise.all([lane(), lane(), lane(), lane()]);
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
    // /settings: the title is the unified label, never "... · Werkschaft".
    const settingsPage = await context.newPage();
    await settingsPage.goto(base + '/settings');
    await settingsPage.waitForFunction(() => [...document.querySelectorAll('iframe')].some(f => /\/settings\?/.test(f.src) && f.contentDocument?.getElementById('settings-title')));
    const settingsFrame = settingsPage.frames().find(f => f !== settingsPage.mainFrame() && /\/settings\?/.test(f.url()));
    assert.ok(settingsFrame, '/settings loads its framed page');
    assert.equal(await settingsFrame.locator('#settings-title').textContent(), 'Werkschaft 설정');
    const frameTitle = await settingsFrame.title();
    assert.equal(frameTitle, 'Werkschaft 설정');
    assert.equal((frameTitle.match(/Werkschaft/g) || []).length, 1, '/settings <title> names Werkschaft once');
    // The shell host keeps its own tab title; the framed settings title must
    // never be spliced into it as "Werkschaft 설정 · Werkschaft".
    assert.equal(await settingsPage.title(), 'Werkschaft (alpha)', 'host tab title is exactly the shell title');
    await settingsPage.close();
    assert.deepEqual(context.serviceWorkers(), []);
    assert.deepEqual(errors, []);
    console.log('Settings/root: keyboard, focus, dismissal, frame preferences, cookies/reload, stored draft, empty selection, narrow geometry, usage interaction and no-session reachability passed.');
    await context.unrouteAll({ behavior: 'ignoreErrors' });
    await context.close();

    // Persistence is optional: the shell's current choice must still reach
    // visible and freshly loaded frames when storage is denied or full.
    for (const failure of ['denied', 'writes']) {
      const locked = await browser.newContext({ viewport: { width: 1700, height: 900 }, serviceWorkers: 'allow', reducedMotion: 'reduce' });
      applyDefaultTimeouts(locked);
      await locked.addInitScript(failure => {
        if (self.origin === 'null') return;
        const workers = navigator.serviceWorker;
        if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('Service workers forbidden in isolated Settings fixture'); };
        const refuse = () => { throw new DOMException('Fixture storage unavailable', 'SecurityError'); };
        if (failure === 'denied') Object.defineProperty(window, 'localStorage', { get: refuse });
        else {
          Storage.prototype.setItem = refuse;
          Storage.prototype.removeItem = refuse;
        }
      }, failure);
      const sends = [], lockedErrors = [];
      await locked.route('**/*', route => {
        if (new URL(route.request().url()).pathname === '/s/livesession/message') {
          sends.push(route.request().postDataJSON());
          return route.fulfill({ json: {} });
        }
        return offlineRoute(route);
      });
      const tab = await locked.newPage();
      tab.on('pageerror', e => lockedErrors.push(e.message));
    try {
      await tab.goto(base + '/');
      await tab.locator('.rl[href="/s/livesession"]').click();
      await tab.frameLocator('.sframe.on').locator(editor).waitFor();
      const previous = tab.frame({ url: /\/s\/livesession\?frame=1(?:&|$)/ });
      // Whether the shell retains the left session frame (cd1c99614) follows
      // the frame's own cache-safety check, which turns true only once its
      // draft store has loaded. Settle that before leaving so the assertions
      // below follow one contract rather than a race.
      const retained = await waitUntil('session cache readiness', () => previous.evaluate(() => window.wsCanCacheSession && window.wsCanCacheSession()).catch(() => false)).then(() => true, () => false);
      await tab.goBack();
      await tab.waitForURL(base + '/');
      await tab.frameLocator('.sframe.on').locator('#grid .dlanding').waitFor();
      await tab.locator('#gear').click();
      await tab.locator('#gmenu [data-extra-motion="off"]').click();
      await tab.locator('#gmenu [data-input="mod"]').click();
      // Under CACHE_LIMIT=1 (d7270f2bc), a cache-safe frame navigates in place
      // via location.replace (keeping one persistent iframe); an unsafe frame is
      // torn down after the switch's own transition.
      if (retained) {
        // The shell's settings message carries both choices; only motion marks the page root.
        await tab.frameLocator('.sframe.on').locator('html[data-extra-motion="off"]').waitFor();
        assert.equal(previous.isDetached(), false, 'a cache-safe previous session frame is reused in place');
        assert.equal(await tab.locator('iframe.sframe').count(), 1);
      } else {
        await waitUntil('previous session frame detaches', () => previous.isDetached());
        assert.equal(previous.isDetached(), true, 'session switch destroys the previous iframe');
        assert.equal(await tab.locator('iframe.sframe').count(), 1);
      }
      await tab.keyboard.press('Escape');
      await tab.locator('#gear').click();
      assert.equal(await tab.locator('#gmenu [data-extra-motion="off"]').getAttribute('aria-pressed'), 'true');
      assert.equal(await tab.locator('#gmenu [data-input="mod"]').getAttribute('aria-pressed'), 'true');
      await tab.keyboard.press('Escape');
      await tab.goForward();
      await tab.waitForURL(base + '/s/livesession');
      await tab.frameLocator('.sframe.on').locator(editor).waitFor();
      await tab.frameLocator('.sframe.on').locator('html[data-extra-motion="off"]').waitFor();
      const fresh = tab.frame({ url: /\/s\/livesession\?frame=1(?:&|$)/ });
      assert.ok(fresh, 'session frame loaded on forward navigation');
      assert.notEqual(fresh, previous, 'leaving the empty landing mounts a fresh session frame under CACHE_LIMIT=1');
      await fresh.waitForFunction(() => document.getElementById('ctext').placeholder === window.wsT('js.hint.mod'));
      // Keys go to the visible rich editor; the hidden #ctext backing field
      // keeps the canonical value (44d01be77).
      const textarea = fresh.locator('#ctext'), box = fresh.locator(editor);
      await box.waitFor();
      await box.fill('Actual send-key mode');
      await box.press('Enter');
      assert.equal(await textarea.inputValue(), 'Actual send-key mode\n');
      assert.equal(sends.length, 0, failure + ': plain Enter must not send in modifier mode');
      const sent = tab.waitForResponse(r => new URL(r.url()).pathname === '/s/livesession/message');
      await box.press('Control+Enter'); await sent;
      await fresh.waitForFunction(() => document.getElementById('ctext').value === '');
      assert.equal(sends.length, 1, failure + ': modifier Enter sends despite failed persistence');
      await tab.locator('#gear').click();
      await tab.locator('#gmenu [data-extra-motion="on"]').click();
      await tab.locator('#gmenu [data-input="enter"]').click();
      await fresh.locator('html[data-extra-motion="on"]').waitFor();
      await tab.keyboard.press('Escape');
      // The frame learns the mode change asynchronously; Enter before its
      // placeholder flips still means "add a line" and never sends.
      await fresh.waitForFunction(() => document.getElementById('ctext').placeholder === window.wsT('js.hint.enter'));
      await box.fill('Enter sends again');
      const sentAgain = tab.waitForResponse(r => new URL(r.url()).pathname === '/s/livesession/message');
      await box.press('Enter'); await sentAgain;
      assert.equal(sends.length, 2, failure + ': active-frame mode changes immediately');
      assert.deepEqual(lockedErrors, []);
      assert.deepEqual(locked.serviceWorkers(), []);
      console.log('Storage ' + failure + ': fresh-frame layout, retained shell choice and actual send keys passed.');
    } finally {
      await locked.unrouteAll({ behavior: 'ignoreErrors' }).catch(() => {});
      await locked.close().catch(() => {});
    }
    }
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
