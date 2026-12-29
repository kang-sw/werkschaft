const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

// Optional absolute artifact directory for TestComposerAttachBrowser.
const shots = process.env.COMPOSER_ATTACH_SHOTS;
const session = process.argv[3] + '/s/livesession';
const modes = ['dark', 'light'];
const radii = { default: 10, butter: 6, skyline: 17, forest: 17, mint: 16, channel: 5 };
const presets = Object.keys(radii);

async function capture(locator, name) {
  if (!shots) return;
  await locator.scrollIntoViewIfNeeded();
  const { x, y, width, height } = await locator.boundingBox();
  // Include the part of the status rail that straddles the card's top edge.
  await locator.page().screenshot({
    path: path.join(shots, name + '.png'), animations: 'disabled',
    clip: { x, y: y - 16, width, height: height + 16 }
  });
}

async function references(browser) {
  if (!shots) return;
  const page = await browser.newPage({ viewport: { width: 1440, height: 1080 } });
  applyDefaultTimeouts(page);
  const ref = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/index.html');
  await page.goto(pathToFileURL(ref).href);
  for (const theme of modes) for (const preset of presets) {
    await page.evaluate(({ theme, preset }) => {
      document.querySelector('[data-theme-choice="' + theme + '"]').click();
      document.querySelector('[data-preset-card="' + preset + '"]').click();
    }, { theme, preset });
    await capture(page.locator('#live-cm-popup[data-cm-theme="' + preset + '"] .ws-cm-composer'), theme + '-' + preset + '-reference');
  }
  await page.close();
}

// Allow one CSS pixel for fractional row and font metrics.
function near(actual, expected, label) {
  assert.ok(Math.abs(actual - expected) <= 1, label + ': ' + actual + ' vs ' + expected);
}

async function checkRow(card, label, compact, secondary = false) {
  if (compact) await card.locator('.cbadges').evaluate(async rail => {
    // The modal doesn't normally expose agents. Its input handler syncs rail
    // visibility, so populate the test badge after that update.
    if (rail.closest('.cq')) {
      rail.hidden = false;
      rail.innerHTML = '<span class="sbadge">3 agents</span>';
    }
    await Promise.all(rail.getAnimations({ subtree: true })
      .filter(a => a.animationName === 'ibadge-rise').map(a => a.finished));
  });
  const m = await card.evaluate((el, secondary) => {
    const rect = selector => el.querySelector(selector).getBoundingClientRect().toJSON();
    return {
      padding: getComputedStyle(el).paddingTop,
      row: rect(secondary ? '.cc-row' : '.crow'),
      send: rect(secondary ? '.cc-send' : '#csend'),
      field: rect(secondary ? '.cc-well' : '.cfield'),
      badges: [...el.querySelectorAll('.cbadges :is(.ibadge,.sbadge):not([hidden])')]
        .map(b => b.getBoundingClientRect().toJSON()),
      revert: el.querySelector('#csend-revert:not([hidden])') && rect('#csend-revert')
    };
  }, secondary);
  for (const key of ['top', 'bottom', 'height']) near(m.send[key], m.row[key], label + ' send ' + key);
  assert.ok(m.row.height > 0, label);
  if (m.revert) {
    near(m.revert.top, m.send.top - 5, label + ' revert top');
    near(m.revert.right, m.send.right + 5, label + ' revert right');
  }
  if (compact) {
    assert.equal(m.padding, '13px', label);
    assert.ok(m.badges.length, label + ' missing rail');
    for (const badge of m.badges) {
      near(badge.height, 24, label);
      assert.ok(badge.width > 0 && badge.bottom <= Math.min(m.send.top, m.field.top),
        label + ' rail clearance ' + JSON.stringify(m));
    }
  }
  return m;
}

async function checkFooter(card, board, compact, label) {
  const g = await card.evaluate(el => {
    const rect = selector => el.querySelector(selector)?.getBoundingClientRect().toJSON();
    const attach = el.querySelector('#cattach'), foot = attach.closest('.cfoot');
    return {
      inRow: !!attach.closest('.crow,.cacts'), hidden: foot.hidden || foot.hasAttribute('data-cfoot-empty'),
      border: getComputedStyle(attach).borderTopWidth, attach: rect('#cattach'), foot: rect('.cfoot'),
      wb: rect('#session-controls-trigger'), ctx: rect('[data-region="ctx"]'), ring: rect('.cc-real-ring'),
      card: el.getBoundingClientRect().toJSON(), row: rect('.crow'),
      images: rect('.cimgs'), chips: rect('.cchips')
    };
  });
  assert.equal(g.inRow || g.hidden, false, label);
  assert.equal(g.attach.width, 24, label);
  assert.equal(g.attach.height, 24, label);
  assert.equal(g.border, '0px', label);
  if (compact) {
    assert.ok(!g.wb?.width, label);
    const gap = g.ctx.left - g.attach.right;
    assert.ok(gap >= 0 && gap <= 6, label + ' context gap ' + gap);
    assert.equal(g.ring.width, 18, label);
    assert.ok(g.ring.left >= g.ctx.left && g.ring.right <= g.card.right &&
      g.ring.top >= g.row.bottom && g.ring.bottom <= g.card.bottom, label);
  } else if (board) {
    assert.ok(Math.abs(g.wb.x - g.attach.right - 3) < 1, label);
  } else assert.ok(Math.abs(g.attach.right - g.foot.right) < 1, label);
  return g;
}

async function previews(card, label) {
  const initial = await checkFooter(card, false, true, label);
  near(initial.row.top - initial.card.top, 13, label + ' empty preview gap');
  for (const state of ['images', 'both', 'chips', 'empty']) {
    await card.evaluate((el, state) => {
      const image = state === 'images' || state === 'both', chip = state === 'chips' || state === 'both';
      el.querySelector('.cimgs').innerHTML = image
        ? '<div class="ichip"><img alt="preview" src="data:image/svg+xml,%3Csvg xmlns=%22http://www.w3.org/2000/svg%22 width=%2256%22 height=%2256%22%3E%3Ccircle cx=%2228%22 cy=%2228%22 r=%2222%22 fill=%22teal%22/%3E%3C/svg%3E"></div>' : '';
      el.querySelector('.cchips').innerHTML = chip ? '<span class="achip">notes.txt</span>' : '';
      for (const box of el.querySelectorAll('.cimgs,.cchips')) box.hidden = !box.firstChild;
    }, state);
    const g = await checkFooter(card, false, true, label + ' ' + state);
    let top = g.card.top + 13;
    for (const key of ['images', 'chips']) {
      const visible = state === key || state === 'both';
      assert.equal(g[key].height > 0, visible, label + ' ' + state);
      if (!visible) continue;
      near(g[key].top, top, label + ' ' + key);
      assert.ok(g[key].bottom <= Math.min(g.row.top, g.foot.top), label + ' ' + key);
      top = g[key].bottom + 5;
    }
    near(g.row.top, top, label + ' ' + state + ' input');
    if (state === 'empty') near(g.card.height, initial.card.height, label + ' after removal');
    if (state === 'both') await capture(card, label + '-previews');
  }
  await deliveryRows(card, label, initial);
}

// Populated delivery containers must take explicit full-width tracks above .crow.
async function deliveryRows(card, label, initial) {
  const states = [['outbox'], ['recovery'], ['outbox', 'recovery'], ['outbox', 'recovery', 'images', 'chips']];
  for (const state of states) {
    await card.evaluate((el, state) => {
      const row = el.querySelector('.crow');
      const make = (cls, text) => {
        const box = document.createElement('div');
        box.className = cls;
        box.innerHTML = '<div class="d-outbox-row"><span class="d-outbox-text">' + text + '</span><button type="button">Cancel</button></div>';
        row.before(box);
      };
      // DOM order is outbox then recovery; the template must still put recovery first.
      if (state.includes('outbox')) make('d-outbox', 'queued message');
      if (state.includes('recovery')) make('d-outbox d-outbox-recovery', 'paused message');
      if (state.includes('images')) el.querySelector('.cimgs').innerHTML = '<div class="ichip" style="width:56px;height:56px"></div>';
      if (state.includes('chips')) el.querySelector('.cchips').innerHTML = '<span class="achip">notes.txt</span>';
      for (const box of el.querySelectorAll('.cimgs,.cchips')) box.hidden = !box.firstChild;
    }, state);
    const g = await checkFooter(card, false, true, label + ' delivery ' + state);
    const r = await card.evaluate(el => {
      const rect = s => el.querySelector(s)?.getBoundingClientRect().toJSON();
      return { outbox: rect('.d-outbox:not(.d-outbox-recovery)'), recovery: rect('.d-outbox-recovery'), row: rect('.crow'), foot: rect('.cfoot'), ctx: rect('[data-region="ctx"]'), card: el.getBoundingClientRect().toJSON(), images: rect('.cimgs'), chips: rect('.cchips') };
    });
    const tag = label + ' delivery ' + state;
    let top = g.card.top + 13;
    for (const key of ['images', 'chips', 'recovery', 'outbox']) {
      if (!state.includes(key)) continue;
      const box = r[key];
      assert.ok(box.height > 0, tag + ' ' + key);
      near(box.top, top, tag + ' ' + key + ' top');
      near(box.left, r.row.left, tag + ' ' + key + ' left');
      near(box.right, r.row.right, tag + ' ' + key + ' width');
      top = box.bottom + 5;
    }
    near(r.row.top, top, tag + ' input');
    assert.ok(r.foot.top >= r.row.bottom && r.ctx.top >= r.row.bottom, tag + ' footer below input');
    assert.ok(r.foot.bottom <= r.card.bottom && r.ctx.bottom <= r.card.bottom, tag + ' footer inside card');
    await capture(card, label + '-delivery-' + state.join('-'));
    await card.evaluate(el => {
      el.querySelectorAll('.d-outbox').forEach(box => { box.hidden = true; });
      el.querySelector('.cimgs').innerHTML = '';
      el.querySelector('.cchips').innerHTML = '';
      for (const box of el.querySelectorAll('.cimgs,.cchips')) box.hidden = !box.firstChild;
    });
    const after = await checkFooter(card, false, true, tag + ' hidden');
    near(after.row.top - after.card.top, 13, tag + ' hidden gap');
    near(after.card.height, initial.card.height, tag + ' hidden height');
    await card.evaluate(el => el.querySelectorAll('.d-outbox').forEach(box => box.remove()));
  }
}

// Exercise the cascade in each hold state without sending the fixture draft.
async function checkPaint(send, preset, label) {
  const paint = await send.evaluate((button, preset) => {
    const token = document.createElement('span');
    button.append(token);
    const resolve = value => {
      token.style.color = value;
      return getComputedStyle(token).color;
    };
    const style = getComputedStyle(button);
    const idle = [style.backgroundColor, style.color];
    const expected = preset === 'default'
      ? [resolve('color-mix(in srgb, var(--wb-primary) 14%, var(--wb-card))'), resolve('var(--wb-primary)')]
      : [resolve('var(--cm-send-bg)'), resolve('var(--cm-send-fg)')];
    const hold = name => resolve('var(--csend-hold-' + name + ')');
    button.classList.add('ws-csend-hold-active');
    const before = getComputedStyle(button, '::before');
    const active = [style.color, before.backgroundColor];
    button.classList.add('ws-csend-hold-armed');
    const armed = [style.color, style.backgroundColor, before.backgroundColor];
    const shadow = style.boxShadow;
    button.classList.remove('ws-csend-hold-active', 'ws-csend-hold-armed');
    const cues = {
      active: [hold('active-ink'), hold('fill')],
      armed: [hold('armed-ink'), hold('armed-bg'), hold('armed-bg')],
      ring: hold('ring')
    };
    token.remove();
    return { idle, expected, active, armed, cues, shadow, radius: style.borderRadius };
  }, preset);
  assert.equal(paint.radius, radii[preset] + 'px', label);
  assert.deepEqual(paint.idle, paint.expected, label);
  assert.deepEqual(paint.active, paint.cues.active, label);
  assert.deepEqual(paint.armed, paint.cues.armed, label);
  assert.ok(paint.shadow.includes(paint.cues.ring) && paint.shadow.includes('1.5px') &&
    paint.shadow.includes('inset'), label + ' ' + paint.shadow);
}

async function exerciseChat(tab, page, compact) {
  const card = page.locator('#composer');
  const editor = card.locator('.crow .wsc-editor');
  const revert = card.locator('#csend-revert');
  await editor.waitFor();
  if (compact) {
    await card.locator('.cc-real-ring').waitFor();
    await card.evaluate(el => {
      const rail = el.querySelector('.cbadges');
      rail.hidden = false;
      rail.innerHTML = '<button class="ibadge">Interrupt</button><span class="sbadge">3 agents</span>';
    });
  }
  for (const theme of modes) for (const preset of compact ? presets : ['default']) {
    const label = theme + '-' + (compact ? preset : 'regular');
    await page.evaluate(({ theme, preset }) => {
      document.documentElement.dataset.theme = theme;
      document.documentElement.dataset.cmTheme = preset === 'default' ? '' : preset;
    }, { theme, preset });
    await editor.fill('First line');
    await revert.waitFor({ state: 'hidden' });
    const single = await checkRow(card, label, compact);
    const width = preset === 'mint' ? 32 : 34;
    assert.equal(single.send.width, width, label);
    await checkPaint(card.locator('#csend'), preset, label);
    await capture(card, label + '-single');
    await editor.fill('First line\nSecond line\nThird line');
    await revert.waitFor();
    const multi = await checkRow(card, label, compact);
    assert.ok(multi.revert && multi.row.height > single.row.height, label + ' must grow');
    assert.equal(multi.send.width, compact ? width : 48, label);
    await capture(card, label + '-multi');
    await revert.click();
    await tab.mouse.move(0, 0);
    await revert.waitFor({ state: 'hidden' });
    assert.equal(await card.locator('#csend.is-multiline').count(), 0, label);
    assert.match(await card.locator('#ctext').inputValue(), /Third line/, label);
    const restored = await checkRow(card, label, compact);
    near(restored.row.height, multi.row.height, label + ' reverted draft');
    await checkPaint(card.locator('#csend'), preset, label);
    if (compact) await previews(card, label);
    console.log(label, 'send heights', single.send.height, multi.send.height,
      'revert offsets', multi.revert.top - multi.send.top, multi.send.right - multi.revert.right);
  }
}

async function grow(page, card, label, capsules, programmatic) {
  const editor = card.locator(capsules ? '.cc-well .wsc-editor' : '.cc-input');
  await editor.waitFor();
  assert.equal(await card.locator('.wsc-backing').count(), capsules ? 1 : 0, label);
  if (programmatic) {
    assert.equal(await editor.inputValue(), '@', label + ' modal prefix');
    assert.equal(await editor.evaluate(e => e.style.height), '', label + ' stale inline height');
    await editor.focus();
    await editor.press('End');
  } else await editor.fill('one');
  const height = async () => (await editor.boundingBox()).height;
  const start = await height();
  assert.equal(start, 30, label);
  await checkRow(card, label, true, true);
  await page.keyboard.insertText('\ntwo');
  const grown = await height();
  assert.ok(grown > 30 && grown < 88, label + ' two lines ' + grown);
  await checkRow(card, label, true, true);
  await page.keyboard.insertText('\nthree\nfour\nfive\nsix\nseven');
  const capped = await height();
  assert.equal(capped, 88, label);
  const scroll = await editor.evaluate(e => {
    e.scrollTop = 0;
    e.scrollTop = e.scrollHeight;
    return { overflow: getComputedStyle(e).overflowY, top: e.scrollTop };
  });
  assert.match(scroll.overflow, /^(auto|scroll)$/, label);
  assert.ok(scroll.top > 0, label + ' scroll');
  await capture(card, label);
  await editor.fill('short');
  assert.equal(await height(), 30, label + ' shrink');
  console.log(label, 'heights', start, grown, capped, 30, 'scrollTop', scroll.top);
}

// Run last in a fresh context. Only this case writes to the fixture inbox.
async function binaryAttachment(browser) {
  const bytes = Buffer.from([0x41, 0x00, 0xff, 0x80, 0x0d, 0x0a, 0x42]);
  const output = process.env.BINARY_ATTACH_SHOTS;
  const page = await browser.newPage({ reducedMotion: 'reduce' });
  applyDefaultTimeouts(page);
  const dir = fs.mkdtempSync(path.join(require('node:os').tmpdir(), 'composer-binary-'));
  const name = 'sample.bin', file = path.join(dir, name);
  try {
    fs.writeFileSync(file, bytes);
    await page.goto(session);
    const view = await page.locator('html').getAttribute('data-mode') === 'shell'
      ? page.frameLocator('iframe.sframe.on') : page;
    const card = view.locator('#composer');
    await view.locator('#grid:not([inert]) #composer .crow .wsc-editor').waitFor();
    const [picker] = await Promise.all([page.waitForEvent('filechooser'), card.locator('#cattach').click()]);
    assert.equal(await picker.element().getAttribute('id'), 'cfile');
    await picker.setFiles(file);

    async function checkTile(tile) {
      await tile.waitFor();
      assert.equal(await tile.getAttribute('data-binfile-n'), '1');
      assert.equal(await tile.getAttribute('data-binfile-bytes'), String(bytes.length));
      assert.equal(await tile.locator('.txtfile-label').innerText(), name);
      assert.equal(await tile.locator('.txtfile-meta').innerText(), bytes.length + ' B');
    }
    async function clickPost(button, route) {
      const [response] = await Promise.all([
        page.waitForResponse(r => r.url() === session + '/' + route && r.request().method() === 'POST'),
        button.click()
      ]);
      if (response.status() !== 200) assert.fail(route + ' returned ' + response.status() + ' ' + await response.text());
      return { body: response.request().postDataJSON(), ack: await response.json() };
    }

    const chip = card.locator('#cimgs .txtchip[data-binfile-n]');
    async function send(ref) {
      await checkTile(chip);
      assert.equal((await card.locator('#ctext').inputValue()).trim(), '[File #1]');
      if (!ref && output) await card.screenshot({ path: path.join(output, 'binary-chip.png') });
      const { body, ack } = await clickPost(card.locator('#csend'), 'message');
      assert.equal(body.text.trim(), '[File #1]');
      assert.deepEqual(body.files, ref ? undefined : [{ name, data: bytes.toString('base64'), n: 1 }]);
      assert.deepEqual(body.fileRefs, ref ? [{ ref, name, n: 1 }] : undefined);
      assert.equal(ack.files, 1);
      assert.equal(ack.textFiles, 0);
      assert.ok(ack.id);
      await chip.waitFor({ state: 'hidden' });

      // The temporary outbox tile has no download until the server supplies a basename.
      const held = view.locator('#r-convlive .msg.user.held[data-entry="' + ack.id + '"]');
      const link = held.locator('.thumbs a[data-binfile-n]');
      await checkTile(link);
      assert.equal(await link.getAttribute('download'), name);
      const href = await link.getAttribute('href');
      assert.match(href, /^\/s\/livesession\/attachment\/[0-9a-f]{16}-[1-9][0-9]?\.bin$/);
      assert.equal(await link.getAttribute('data-binfile-src'), href);
      if (ref) assert.equal(path.posix.basename(href), ref);
      if (!ref && output) await held.screenshot({ path: path.join(output, 'binary-held.png') });
      const download = await page.request.get(new URL(href, session).href);
      assert.equal(download.status(), 200);
      assert.equal(download.headers()['content-type'], 'application/octet-stream');
      assert.equal(download.headers()['content-disposition'], 'attachment');
      assert.deepEqual(await download.body(), bytes);
      return { held, id: ack.id, ref: path.posix.basename(href) };
    }

    const first = await send();
    const cancel = await clickPost(first.held.locator('[data-cancel]'), 'cancel');
    assert.equal(cancel.body.id, first.id);
    assert.ok(cancel.ack.text.includes('<file id="#1" bytes="' + bytes.length + '" name="' + name + '" path="'));
    assert.ok(cancel.ack.text.includes(first.ref + '"/>'));
    await first.held.waitFor({ state: 'detached' });
    const second = await send(first.ref);
    assert.notEqual(second.id, first.id);
  } finally {
    try { await page.close(); } finally { fs.rmSync(dir, { recursive: true, force: true }); }
  }
}

async function secondary(browser, mode) {
  const page = await browser.newPage({ reducedMotion: 'reduce' });
  applyDefaultTimeouts(page);
  const capsules = mode === 'capsules';
  const raw = mode.startsWith('raw');
  await page.goto(session);
  await page.waitForFunction(() => window.WsCommandModal && window.WsInput && window.WsCapsules);
  // Disable both the JS capability check and the actual CSS behavior in Chromium.
  if (mode === 'raw-mirror') {
    await page.addStyleTag({ content: '.ccomp .cc-input { field-sizing: fixed !important }' });
    await page.evaluate(() => {
      const supports = CSS.supports.bind(CSS);
      CSS.supports = (...args) => args[0] === 'field-sizing' ? false : supports(...args);
    });
  } else assert.ok(await page.evaluate(() => CSS.supports('field-sizing', 'content')));
  await page.evaluate(({ capsules, raw }) => {
    if (!capsules) window.WsCapsules = undefined;
    if (raw) window.WsInput = undefined;
  }, { capsules, raw });

  if (!raw) {
    // Mount the production tracker adapter with a loaded store and no live conversation.
    const source = fs.readFileSync(path.join(__dirname, '../assets/dashboard-tracker-support.js'), 'utf8');
    await page.addScriptTag({ content: `(() => {
      const doc = document, inputMode = 'enter', wsT = window.wsT || (key => key);
      function subBadge() {}
      ${source}
      const chat = supChat('fixture');
      chat.loaded = true;
      chat.sel = { harness: 'claude' };
      supDraw(chat);
      chat.cc.setSubagents(3, 0);
      const host = doc.createElement('div');
      host.className = 'tk';
      host.style = 'position:fixed;inset:64px auto auto 20px;width:380px;height:320px;z-index:1000';
      host.append(chat.root);
      doc.body.append(host);
    })();` });
    await grow(page, page.locator('.tk .supcomp'), 'tracker-' + mode, capsules, false);
  }

  await page.evaluate(() => window.WsCommandModal.open('@'));
  const card = page.locator('.cq .ccomp');
  await card.waitFor();
  assert.equal(await card.locator('.cc-size-mirror').count(), mode === 'raw-mirror' ? 1 : 0, mode);
  await grow(page, card, 'modal-' + mode, capsules, raw);
  await page.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport: { width: 420, height: 800 }, reducedMotion: 'reduce' });
    applyDefaultTimeouts(tab);
    for (const board of [false, true]) {
      await tab.goto(process.argv[2] + (board ? '/board' : '/plain'));
      for (const theme of modes) {
        await tab.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
        await checkFooter(tab.locator('#composer'), board, false, theme + ' board=' + board);
      }
    }
    await tab.goto(session);
    for (const compact of [false, true]) {
      await tab.evaluate(url => {
        const frame = document.createElement('iframe');
        frame.src = url;
        frame.style = 'width:100%;height:780px;border:0';
        document.body.replaceChildren(frame);
      }, session + '?frame=1' + (compact ? '&compact=1' : ''));
      const frame = await (await tab.locator('iframe').elementHandle()).contentFrame();
      await exerciseChat(tab, frame, compact);
    }
    await tab.close();
    for (const mode of ['capsules', 'plain', 'raw-native', 'raw-mirror']) await secondary(browser, mode);
    await references(browser);
    await binaryAttachment(browser);
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
