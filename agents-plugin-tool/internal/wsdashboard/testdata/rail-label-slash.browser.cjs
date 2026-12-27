// Real pointer gestures against railDragFixture. A fresh document checks
// daemon state after settlement, including intercepted lost responses.
'use strict';

const assert = require('node:assert/strict');
const { closeFixture, preview } = require('./rail-close-browser-helpers.cjs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, scenario, shots] = process.argv.slice(2);

const row = id => `#r-rail .rs[data-rid="${id}"]`;
const folder = name => `#r-rail .rsessions > button.rlabel-folder[data-folder-path="${name}"]`;
const child = 'execfour';
const parent = 'mainlead';
const legacy = '자식/123';
const prefix = '폴더';
const ids = ['discuss', parent, 'cirow', 'sosterm', 'execone', 'exectwo', 'execthree', 'execfive'];
const layout = '/rail/layout';
const routeFor = id => '/s/' + id + '/label';

async function post(page, url, data) {
  const response = await page.evaluate(async ([url, data]) => {
    const res = await fetch(url, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data),
    });
    return { status: res.status, text: await res.text() };
  }, [url, data]);
  assert.equal(response.status, 200, url + ' ' + response.text);
  return JSON.parse(response.text);
}

async function seed(page, labels) {
  await page.goto(base + '/');
  await page.locator(row(parent)).waitFor({ state: 'attached' });
  for (const [id, label] of Object.entries({ [child]: legacy, ...labels })) {
    assert.equal((await post(page, routeFor(id), { label })).label, label);
  }
  assert.ok((await post(page, layout, { op: 'attach', rid: child, parent })).applied);
  for (const [i, rid] of ids.entries()) {
    const where = i ? { after: ids[i - 1] } : { before: parent };
    await post(page, layout, { op: 'move', rid, ...where });
  }
  await open(page);
  assert.deepEqual(await order(page), ids);
}

async function open(page, id) {
  await page.goto(base + (id ? '/s/' + id : '/'));
  await page.waitForFunction(() => window.WsLabelFolders && document.querySelector('#r-rail .rlabel-folder'));
  await page.locator(row('discuss')).waitFor();
}

async function order(page, projected = false) {
  return page.locator(row('discuss')).evaluate((node, projected) => {
    const box = node.parentElement;
    const rows = projected ? [...box.querySelectorAll(':scope > .rs')] : window.WsLabelFolders.serverRows(box);
    return rows.map(r => r.dataset.rid);
  }, projected);
}

async function labelIs(page, id, label) {
  await page.locator(row(id) + ` .drren[data-label="${label}"]`).waitFor({ state: 'attached' });
}

async function checkName(page, id, full, display) {
  await labelIs(page, id, full);
  const name = page.locator(row(id) + ' .rl .rid');
  assert.equal(await name.textContent(), display);
  if (display !== full) assert.ok((await name.getAttribute('title')).includes(full));
}

function writes(page) {
  const log = [];
  page.on('request', request => {
    const url = new URL(request.url()).pathname;
    if (request.method() === 'POST' && (url === layout || url.endsWith('/label'))) {
      log.push([url, request.postDataJSON()]);
    }
  });
  return log;
}

async function rootBar(page) {
  return page.locator(row(parent)).evaluate(node =>
    node.closest('.rwt') ? '#r-rail .rwt:has(.rs[data-rid="mainlead"]) > .wthd' :
      '#r-rail .rws:has(.rs[data-rid="mainlead"]) > .wsbar');
}

const rootControl = '#r-rail .rsessions > button.rlabel-root';
const background = '#r-rail .rsessions:has(> .rs[data-rid="discuss"])';
const tr = (page, key, ...args) => page.evaluate(([key, args]) => wsT(key, ...args), [key, args]);
const toast = (page, text) => page.locator('.wstoast .wst-body', { hasText: text }).last().waitFor();
const success = async (page, name) => toast(page, await tr(page, 'js.rail.drag.success', name));

async function placement(page, path, label) {
  return tr(page, 'js.rail.drag.preview', path || await tr(page, 'js.rail.drag.root'), label);
}

async function feedback(page, text, refused = false) {
  const hint = page.locator(refused ? 'html.drno .drhint' : '.drhint.rplacement');
  await hint.waitFor();
  assert.equal(await hint.textContent(), text);
  if (refused) {
    assert.equal(await hint.evaluate(() => getComputedStyle(document.documentElement).cursor), 'not-allowed');
    assert.ok(await page.locator('.rdrop').isHidden());
  }
}

async function lineBefore(page, selector) {
  const line = page.locator('.rdrop');
  await line.waitFor();
  const edge = await page.locator(selector).boundingBox();
  const rect = await line.boundingBox();
  assert.ok(edge && rect && Math.abs(rect.y - edge.y) <= 2, JSON.stringify({ selector, rect, edge }));
}

async function capture(page, name) {
  if (!shots) return;
  const html = page.locator('html');
  const original = await html.getAttribute('data-theme');
  try {
    for (const theme of ['dark', 'light']) {
      await html.evaluate((el, theme) => el.dataset.theme = theme, theme);
      // The hint, line and toasts are siblings of the rail.
      await page.screenshot({ path: path.join(shots, 'slash-' + name + '-' + theme + '.png') });
    }
  } finally {
    await html.evaluate((el, theme) => {
      if (theme === null) delete el.dataset.theme;
      else el.dataset.theme = theme;
    }, original);
  }
}

async function startDrag(page, from) {
  const source = page.locator(row(from) + ' .rid');
  await source.hover();
  const s = await source.boundingBox();
  await page.mouse.down();
  await page.mouse.move(s.x + s.width / 2, s.y + s.height / 2 + 9, { steps: 2 });
}

async function drag(page, from, selector, mode = 'drop', fraction = 0.5) {
  await startDrag(page, from);
  await page.locator('html.rdragging').waitFor({ state: 'attached' });
  const target = page.locator(selector);
  // The root button mounts only after the drag threshold. Blank space in
  // the list beside an indented row must hit the list itself.
  const t = await target.boundingBox();
  assert.ok(t, from + ' -> ' + selector);
  if (selector === background) {
    const member = await page.locator(row('discuss')).boundingBox();
    const x = (t.x + member.x) / 2, y = member.y + member.height / 2;
    assert.ok(await target.evaluate((el, [x, y]) => document.elementFromPoint(x, y) === el, [x, y]));
    await page.mouse.move(x, y, { steps: 6 });
  } else {
    await page.mouse.move(t.x + t.width / 2, t.y + t.height * fraction, { steps: 6 });
  }
  if (typeof mode === 'function') await mode(target);
  else await page.locator(selector + '.rdkid').waitFor();
  if (mode === 'cancel') await page.keyboard.press('Escape');
  await page.mouse.up();
  await page.locator('html.rdragging').waitFor({ state: 'detached' });
}

async function invalidDrop(page, path, label, reason, ...args) {
  const text = [await placement(page, path, label), await tr(page, reason, ...args),
    await tr(page, 'js.rail.layout.label')].join('\n');
  await feedback(page, text, true);
}

async function detach(page) {
  await seed(page, { discuss: '폴더/one', cirow: '폴더/sub/two' });
  const root = scenario === 'root';
  const intended = root ? '123' : '폴더/123';
  const after = root ? parent : 'cirow';
  const log = writes(page);
  const observed = [];
  const refreshes = [];
  page.on('request', r => {
    if (r.url() === base + '/' && r.resourceType() === 'fetch') refreshes.push(log.length);
  });

  // Observe the held row at every write boundary, including restoration.
  await page.route(/\/(rail\/layout|s\/execfour\/label)$/, async route => {
    const request = route.request();
    const op = request.url().endsWith(layout) ? 'detach' : 'label';
    observed.push(await page.locator(row(child)).evaluate(el => [
      el.closest('.rkids')?.dataset.parent, el.querySelector('.drren').dataset.label,
    ]));
    if (!scenario.startsWith(op + '-') || request.postDataJSON().label === legacy) return route.continue();
    if (scenario.endsWith('-refused')) {
      return route.fulfill({ status: 409, json: { applied: false, reason: 'level' } });
    }
    if (scenario.endsWith('-applied') || scenario.endsWith('-conflict')) {
      const response = await route.fetch(scenario.endsWith('-conflict') ? { postData: { label: 'concurrent' } } : {});
      assert.equal(response.status(), 200);
    }
    await route.abort('failed');
  });

  // The promise covers reconciliation even when no DOM change is expected.
  await page.evaluate(() => {
    const view = window.WsLabelFolders;
    const commit = view.commitLabelDrop;
    view.commitLabelDrop = (...args) => {
      const pending = commit(...args);
      pending.then(() => { window.dropSettled = true; });
      return pending;
    };
  });
  await drag(page, child, root ? await rootBar(page) : folder(prefix), async () => {
    await feedback(page, await placement(page, root ? '' : prefix, intended));
    await lineBefore(page, root ? row('sosterm') : row(parent));
  });
  await page.waitForFunction(() => window.dropSettled);
  const detached = ['folder', 'root', 'label-applied', 'detach-applied'].includes(scenario);
  const rollback = ['detach-refused', 'detach-unapplied'].includes(scenario);
  const expected = [[routeFor(child), { label: intended }]];
  if (detached || rollback) expected.push([layout, { op: 'detach', rid: child, after }]);
  if (rollback) expected.push([routeFor(child), { label: legacy }]);
  assert.deepEqual(log, expected);
  assert.deepEqual(observed, expected.map(() => [parent, legacy]));
  if (scenario.startsWith('label-') && scenario !== 'label-refused') assert.ok(refreshes.includes(1));
  if (scenario.startsWith('detach-')) assert.ok(refreshes.includes(2));

  const label = detached ? intended : scenario === 'label-conflict' ? 'concurrent' : legacy;
  const sorted = [...ids];
  if (detached) sorted.splice(ids.indexOf(after) + 1, 0, child);
  async function check() {
    await checkName(page, child, label, detached ? '123' : label);
    assert.deepEqual(await order(page), sorted);
    assert.equal(await page.locator(row(child)).evaluate(el => el.closest('.rkids')?.dataset.parent || null),
      detached ? null : parent);
  }
  await check();
  await open(page);
  await check();
}

async function move(page) {
  const leaf = '😀'.repeat(61);
  await seed(page, { discuss: '폴더/one', mainlead: '다른/세션/123', cirow: leaf, sosterm: leaf + 'z' });
  const log = writes(page);
  const leader = () => page.locator('#r-rail .rs[data-squad-leader]').evaluateAll(rows => rows.map(r => r.dataset.rid));
  const before = await leader();
  assert.deepEqual(before, ['discuss']);
  await drag(page, parent, folder(prefix), 'cancel');
  await drag(page, 'discuss', folder(prefix), async () => {
    await feedback(page, await placement(page, prefix, '폴더/one') + '\n' +
      await tr(page, 'js.rail.drag.unchanged', '폴더/one'), true);
  });
  assert.deepEqual(log, []);
  await page.route('**/s/mainlead/label', route =>
    route.fulfill({ status: 409, body: 'label refused' }), { times: 1 });
  await drag(page, parent, folder(prefix));
  await page.locator('.wstoast').filter({ hasText: 'label refused' }).waitFor();
  await checkName(page, parent, '다른/세션/123', '123');
  await drag(page, parent, folder(prefix));
  await checkName(page, parent, '폴더/123', '123');
  await checkName(page, child, legacy, legacy);
  await drag(page, parent, await rootBar(page));
  await checkName(page, parent, '123', '123');
  await drag(page, 'sosterm', folder(prefix), () =>
    invalidDrop(page, prefix, '폴더/' + leaf + 'z', 'js.label.too-long', 65, 64));
  await drag(page, 'cirow', folder(prefix));
  await checkName(page, 'cirow', '폴더/' + leaf, leaf);
  assert.deepEqual(log, [
    [routeFor(parent), { label: '폴더/123' }], // refused
    [routeFor(parent), { label: '폴더/123' }],
    [routeFor(parent), { label: '123' }],
    [routeFor('cirow'), { label: '폴더/' + leaf }],
  ]);
  await open(page);
  await checkName(page, 'sosterm', leaf + 'z', leaf + 'z');
  await checkName(page, parent, '123', '123');
  await checkName(page, 'cirow', '폴더/' + leaf, leaf);
  assert.deepEqual(await order(page), ids);
  assert.deepEqual(await leader(), before);
}

async function keyboard(page) {
  await seed(page, { discuss: 'f/x', mainlead: 'B', cirow: 'f/y' });
  const grouped = ['discuss', 'cirow', parent, ...ids.slice(3)];
  const promoted = [parent, 'discuss', 'cirow', ...ids.slice(3)];
  assert.deepEqual(await order(page, true), grouped);
  const link = page.locator(row(parent) + ' .rl');
  const log = writes(page);
  // Hold the response until the optimistic placement is observable.
  let refuse;
  const release = new Promise(resolve => { refuse = resolve; });
  await page.route('**/rail/layout', async route => {
    await release;
    await route.fulfill({ status: 409, json: { applied: false, reason: 'level' } });
  }, { times: 1 });
  const first = page.waitForRequest('**/rail/layout');
  await link.press('Alt+ArrowUp');
  await first;
  assert.deepEqual(await order(page, true), promoted);
  refuse();
  await page.locator('.wstoast').first().waitFor();
  assert.deepEqual(await order(page), ids);
  assert.deepEqual(await order(page, true), grouped);
  assert.equal(await page.locator(row(parent) + ' + .rkids[data-parent="mainlead"]').count(), 1);
  const saved = page.waitForResponse('**/rail/layout');
  await link.press('Alt+ArrowUp');
  assert.ok((await (await saved).json()).applied);
  assert.deepEqual(await order(page, true), promoted);
  assert.deepEqual(log.map(([, body]) => body.op), ['move', 'move']);
  await open(page);
  assert.equal(await page.locator(row(parent)).getAttribute('data-squad-leader'), '1');
  assert.deepEqual(await order(page), promoted);
  assert.deepEqual(await order(page, true), promoted);
}

async function edit(page, id, head) {
  console.log('edit', id, head ? 'header' : 'rail');
  const box = page.locator(head ? '#r-head .sname' : row(id));
  await box.locator(head ? '.snm' : '.rid').hover();
  await box.locator(head ? '.sren' : '.drren').click();
  const input = box.locator(head ? '.sinp' : '.drinp');
  await input.waitFor();
  assert.ok(await input.evaluate(el => el === document.activeElement));
  return input;
}

async function rejectEdit(page, input, value, key, ...args) {
  await input.fill(value);
  await input.press('Enter');
  assert.equal(await input.getAttribute('aria-invalid'), 'true');
  assert.equal(await input.inputValue(), value);
  await toast(page, await tr(page, key, ...args));
}

async function rename(page) {
  await seed(page, { discuss: 'a/review', mainlead: 'b/review' });
  await open(page, child);
  const log = writes(page);
  for (const head of [false, true]) {
    let input = await edit(page, child, head);
    assert.equal(await input.inputValue(), legacy);
    await input.press('Enter');
    await input.waitFor({ state: 'detached' });
    input = await edit(page, child, head);
    await rejectEdit(page, input, 'new/path', 'js.label.child-slash');
    await input.press('Escape');
    await input.waitFor({ state: 'detached' });
    await checkName(page, child, legacy, legacy);
  }
  await open(page, parent);
  assert.deepEqual(log, [], 'unchanged and rejected children never post');
  await checkName(page, 'discuss', 'a/review', 'review');
  await checkName(page, parent, 'b/review', 'review');
  console.log('checking command modal');
  await page.keyboard.press('Control+k');
  const modal = page.locator('.cq-modal');
  await modal.waitFor();
  assert.match(await modal.textContent(), /b\/review/);
  const titles = await page.evaluate(() => window.WsBoardPaletteBridge.rows()
    .filter(r => r.kind === 'session' && ['/s/discuss', '/s/mainlead'].includes(r.href)).map(r => r.title));
  assert.deepEqual(titles, ['a/review', 'b/review']);
  await page.keyboard.press('Escape');
  await modal.waitFor({ state: 'hidden' });
  let current = 'b/review';
  for (const head of [false, true]) {
    const name = head ? 'final/검토' : '개발/검토';
    const input = await edit(page, parent, head);
    assert.equal(await input.inputValue(), current);
    await rejectEdit(page, input, '/lead', 'js.label.empty-segment');
    await rejectEdit(page, input, 'trail/', 'js.label.empty-segment');
    await rejectEdit(page, input, 'a//b', 'js.label.empty-segment');
    await rejectEdit(page, input, 'a/ b', 'js.label.padded-segment');
    await rejectEdit(page, input, 'a/b ', 'js.label.padded-segment');
    await rejectEdit(page, input, 'bad"quote', 'js.session.label.no_double_quotes');
    await rejectEdit(page, input, 'bad\u2028line', 'js.label.malformed');
    await rejectEdit(page, input, '😀'.repeat(65), 'js.label.too-long', 65, 64);
    await input.dispatchEvent('compositionstart');
    await input.fill(name);
    await input.press('Enter');
    await input.evaluate(el => el.blur());
    await input.dispatchEvent('compositionend');
    assert.ok(await input.evaluate(el => el === document.activeElement));
    assert.equal(log.length, Number(head));
    await input.press('Enter');
    await input.waitFor({ state: 'detached' });
    await checkName(page, parent, name, '검토');
    await page.locator(`#r-head .sname[data-label="${name}"] .snm`).waitFor();
    assert.equal(await page.locator('#r-head .snm').textContent(), name);
    assert.equal(await page.locator(folder(current.split('/')[0])).count(), 0);
    current = name;
  }
  assert.deepEqual(log, [[routeFor(parent), { label: '개발/검토' }], [routeFor(parent), { label: current }]]);
  await open(page, parent);
  console.log('checking hover');
  await page.locator(row(parent) + ' .rid').hover();
  await page.locator('.rpop.shp .rhc-title').filter({ hasText: current }).waitFor();
}

async function projection(page) {
  const flat = { execone: '/a', exectwo: 'a/', execthree: 'a//b', execfive: 'FE / BE' };
  await seed(page, { mainlead: 'a/b/c', cirow: 'a/b/check', sosterm: 'a/review', ...flat });
  const outer = page.locator(folder('a')), inner = page.locator(folder('a/b'));
  await checkName(page, parent, 'a/b/c', 'c');
  await checkName(page, child, legacy, legacy);
  for (const [id, name] of Object.entries(flat)) await checkName(page, id, name, name);
  assert.deepEqual(await page.locator('#r-rail .rlabel-folder').evaluateAll(nodes =>
    nodes.map(n => n.dataset.folderPath)), ['a', 'a/b']);
  await inner.press('ArrowLeft');
  assert.equal(await inner.getAttribute('aria-expanded'), 'false');
  assert.equal(await page.locator(row(parent) + '.rlabel-hidden + .rkids.rlabel-hidden > .rs').count(), 1);
  await open(page);
  assert.equal(await inner.getAttribute('aria-expanded'), 'false');
  await outer.press('Space');
  assert.ok(await outer.evaluate(el => el === document.activeElement));
  assert.ok(await inner.evaluate(el => el.classList.contains('rlabel-hidden')));
  assert.equal(await outer.locator('.wt-rollup-cnt').textContent(), '4');
  await open(page, child);
  await page.locator(row(child)).waitFor();
  assert.equal(await inner.getAttribute('aria-expanded'), 'true');
  assert.equal(await outer.getAttribute('aria-expanded'), 'true');

  // A separate writer wakes the real rail stream. No local rename callback
  // can update this row or restore the focused header.
  await open(page);
  await outer.focus();
  await post(page, routeFor('sosterm'), { label: 'a/updated' });
  await checkName(page, 'sosterm', 'a/updated', 'updated');
  assert.ok(await outer.evaluate(el => el === document.activeElement));
  await inner.press('Enter');
  await page.mouse.move(900, 500);
  for (const theme of ['dark', 'light']) {
    await page.context().addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
    await open(page);
    await page.evaluate(() => document.fonts.ready);
    const metrics = await inner.evaluate(header => {
      const root = document.querySelector('#r-rail');
      const row = root.querySelector('.rs[data-rid="execfour"]');
      // railDragFixture provides live activity but no ask or call_user source.
      const ask = document.createElement('span');
      ask.className = 'qbn';
      ask.innerHTML = '<span class="d-qbn-sub">×2</span>';
      row.querySelector('.rl').append(ask);
      window.WsLabelFolders.project(root, '');
      const slot = header.querySelector('.wt-rollup');
      const questions = slot.querySelector('.wt-rollup-qbn')?.textContent;
      ask.remove();
      row.classList.add('attn');
      window.WsLabelFolders.project(root, '');
      const alertOnly = !!slot.querySelector('.wt-rollup-dot') && !slot.querySelector('.wt-rollup-qbn');
      row.querySelector('.rl').append(ask);
      const before = [...root.querySelectorAll('.rs, .rkids, .rlabel-folder')];
      const started = performance.now();
      header.click();
      header.click();
      const elapsed = performance.now() - started;
      const rect = header.getBoundingClientRect(), rail = document.querySelector('#rail').getBoundingClientRect();
      const badges = [...slot.children].map(el => el.getBoundingClientRect());
      return {
        nodes: root.querySelectorAll('*').length, units: before.length,
        retained: before.filter(el => root.contains(el)).length, togglePairMs: elapsed,
        rail: [rail.width, rail.height], folder: [rect.width, rect.height],
        inside: rect.left >= rail.left && rect.right <= rail.right && rect.top >= rail.top && rect.bottom <= rail.bottom,
        fit: badges.every((b, i) => b.width > 0 && b.right <= rect.right + 1 && (!i || b.left >= badges[i - 1].right - 1)),
        questions, alertOnly, status: slot.dataset.sig, background: getComputedStyle(document.body).backgroundColor,
      };
    });
    console.log(theme, JSON.stringify(metrics));
    assert.ok(metrics.inside && metrics.fit);
    assert.equal(metrics.retained, metrics.units);
    assert.equal(metrics.questions, '×2');
    assert.ok(metrics.alertOnly);
    assert.equal(await inner.locator('.wt-rollup-cnt').textContent(), '3');
    assert.ok(await page.locator(row('discuss') + ' .sq-ov').isVisible());
    assert.ok(await inner.locator('.wt-rollup-sbn').isVisible());
    assert.equal(await inner.locator('.wt-rollup-sbn').textContent(), '5');
    assert.ok(await inner.locator('.wt-rollup-dot').isVisible());
    if (shots) await page.locator('#rail').screenshot({ path: path.join(shots, 'slash-' + theme + '.png') });
    await outer.press('ArrowLeft');
    assert.equal(await outer.locator('.wt-rollup-qbn').textContent(), '×2');
    assert.equal(await outer.locator('.wt-rollup-cnt').textContent(), '4');
    await outer.press('ArrowRight');
  }
  await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pagehide')));
  assert.ok(await page.evaluate(() => !window.WsLabelFolders));
}

// railDragFixture has a single active section. Give the projection another
// workspace with its own identity, rebuilt from the same label after reload.
async function addWorkspace(page) {
  await page.locator(row('cirow')).evaluate(source => {
    const workspace = source.closest('.rws');
    const other = workspace.cloneNode(false);
    other.id = 'slash-other';
    other.dataset.ws += '-other';
    other.innerHTML = '<div class="wsbody"><div class="rsessions"></div></div>';
    const copy = source.cloneNode(true);
    copy.dataset.rid = 'otherreview';
    other.querySelector('.rsessions').append(copy);
    workspace.after(other);
    window.WsLabelFolders.project(other, '');
  });
}

async function sections(page) {
  await seed(page, { cirow: 'shared/review', mainlead: 'keep/task' });
  const folders = page.locator(folder('shared'));
  const home = page.locator('#r-rail .rws:not(#slash-other) [data-folder-path="shared"]');
  const other = page.locator('#slash-other [data-folder-path="shared"]');
  const keep = page.locator(folder('keep'));
  async function state(a, b) {
    assert.equal(await folders.count(), 2);
    assert.equal(await home.getAttribute('aria-expanded'), String(a));
    assert.equal(await other.getAttribute('aria-expanded'), String(b));
    assert.equal(await page.locator(row('cirow')).isVisible(), a);
    assert.equal(await page.locator(row('otherreview')).isVisible(), b);
  }
  await addWorkspace(page);
  await state(true, true);
  await other.click();
  await state(true, false);
  await open(page);
  await addWorkspace(page);
  await state(true, false);
  await keep.click();
  await home.click();
  await state(false, false);
  // Remove the only member in the original section. Recreating the same
  // path on reload should retain neither its old header nor its closed bit.
  await page.locator(row('cirow')).evaluate(node => {
    node.querySelector('.drren').dataset.label = 'flat';
    window.WsLabelFolders.project(node.closest('.rws'), '');
  });
  assert.equal(await home.count(), 0);
  await open(page);
  await addWorkspace(page);
  await state(true, false);
  assert.equal(await keep.getAttribute('aria-expanded'), 'false');

  // Exercise the real fold popover with the hidden sources emitted by rfold.
  await page.locator(row('cirow')).evaluate(source => {
    const group = source.closest('.rwt, .rws');
    for (const k of ['arch', 'del']) {
      const button = group.querySelector('.rfh[data-k="' + k + '"]');
      button.dataset.count = '1';
      button.dataset.empty = '0';
      const list = document.createElement('div');
      list.className = 'rended';
      list.dataset.k = k;
      list.innerHTML = '<div class="rsessions"></div>';
      const copy = source.cloneNode(true);
      copy.dataset.rid = 'history' + k;
      copy.classList.add(k === 'arch' ? 'archived' : 'ended');
      copy.querySelector('.rid').textContent = copy.querySelector('.drren').dataset.label;
      list.firstChild.append(copy);
      source.parentElement.append(list);
    }
    window.WsLabelFolders.project(group, '');
  });
  const bar = await rootBar(page);
  for (const k of ['arch', 'del']) {
    const id = 'history' + k;
    await checkName(page, id, 'shared/review', 'shared/review');
    await checkPopup(page, bar, k, id, 'shared/review');
  }
}

async function checkPopup(page, bar, k, id, label) {
  await page.locator(bar + ' .rfh[data-k="' + k + '"]').click();
  const popup = page.locator('.rfpop');
  await popup.waitFor();
  assert.equal(await popup.locator('[data-rid="' + id + '"] .rid').textContent(), label);
  assert.equal(await page.locator('.rfpop .rlabel-folder, .rended .rlabel-folder, .rfpop .drgrip').count(), 0);
  await popup.locator('.rfx').click();
  await popup.waitFor({ state: 'hidden' });
}

async function collapseRetention(page) {
  const history = [['arch', 'cirow', 'saved'], ['del', 'sosterm', 'ended']];
  await seed(page, { discuss: 'keep/one', cirow: 'saved/sub/A', sosterm: 'ended/sub/B' });
  const bar = await rootBar(page);
  for (const [, , path] of history) {
    await page.locator(folder(path + '/sub')).press('ArrowLeft');
    await page.locator(folder(path)).press('ArrowLeft');
  }
  // Model a server render with both last members folded. Use the actual
  // cold-source strip and popup materialization on the same list.
  const box = page.locator(background);
  const cold = await box.evaluate((box, history) => {
    for (const [kind, id] of history) {
      const button = box.closest('.rwt, .rws').querySelector('.rfh[data-k="' + kind + '"]');
      Object.assign(button.dataset, { count: '1', empty: '0' });
      const source = document.createElement('div');
      source.className = 'rended';
      source.dataset.k = kind;
      source.innerHTML = '<div class="rsessions"></div>';
      const member = box.querySelector('.rs[data-rid="' + id + '"]');
      member.classList.remove('rlabel-hidden');
      member.classList.add(kind === 'arch' ? 'archived' : 'ended');
      member.querySelector('.rid').textContent = window.WsRail.fullName(member);
      source.firstChild.append(member);
      box.append(source);
    }
    window.WsRail.hoverUpdates(box);
    window.WsLabelFolders.project(box.closest('.rws'), '');
    return [...window.WsRail.foldedLabels(box)];
  }, history);
  assert.deepEqual(cold, ['saved/sub/A', 'ended/sub/B']);
  assert.equal(await box.locator('.rended').count(), 0);
  assert.deepEqual(await box.locator('.rlabel-folder').evaluateAll(nodes => nodes.map(n => n.dataset.folderPath)), ['keep']);
  for (const [i, [kind, id]] of history.entries()) await checkPopup(page, bar, kind, id, cold[i]);
  await box.evaluate(box => window.WsLabelFolders.project(box.closest('.rws'), ''));
  assert.deepEqual(await box.evaluate(box => [...window.WsRail.foldedLabels(box)]), []);
  assert.equal(await box.locator('.rended').count(), 2);
  assert.equal(await box.locator('.rlabel-folder').count(), 1);

  // Reload the active daemon rows without opening either as current.
  await open(page);
  for (const [, id, path] of history) {
    for (const key of [path, path + '/sub']) {
      assert.equal(await page.locator(folder(key)).getAttribute('aria-expanded'), 'false');
    }
    assert.ok(await page.locator(row(id)).isHidden());
    await page.locator(folder(path)).press('ArrowRight');
    assert.ok(await page.locator(row(id)).isHidden());
  }
  await capture(page, 'collapsed-reentry');
}

async function targets(page) {
  await seed(page, {
    discuss: 'f/review', mainlead: 'B', cirow: 'f/y', sosterm: 'g/review',
    execone: 'ordinary', exectwo: 'a//b',
  });
  const log = writes(page);
  const grouped = ['discuss', 'cirow', parent, ...ids.slice(3)];
  assert.deepEqual(await order(page, true), grouped);
  for (const [id, name, peer, other] of [
    ['discuss', 'f/review', 'sosterm', 'g/review'],
    ['sosterm', 'g/review', 'discuss', 'f/review'],
  ]) {
    await page.locator(row(id) + ' .rid').click({ button: 'right' });
    const menu = page.locator('.lmenu-pop');
    await menu.waitFor();
    assert.equal(await menu.locator('.lmenu-id-title').textContent(), name);
    assert.equal((await menu.locator('.rmsub [aria-label$=" · ' + peer + '"]').textContent()).trim(), other);
    await page.keyboard.press('Escape');
    await menu.waitFor({ state: 'hidden' });
  }

  // Label alone puts B in the requested gap. The header extracts it
  // without moving the parent and its child to the head of the list.
  const bar = await rootBar(page);
  await drag(page, parent, row('discuss'), async () => {
    await feedback(page, await placement(page, 'f', 'f/B'));
    assert.ok(await page.locator('.rdrop').isHidden());
  }, 0.9);
  await success(page, 'f/B');
  await checkName(page, parent, 'f/B', 'B');
  assert.deepEqual(await order(page, true), ids);
  await drag(page, parent, bar);
  await success(page, 'B');
  await checkName(page, parent, 'B', 'B');
  assert.deepEqual(await order(page), ids);
  assert.deepEqual(await order(page, true), grouped);
  const labels = [[routeFor(parent), { label: 'f/B' }], [routeFor(parent), { label: 'B' }]];
  assert.deepEqual(log, labels);
  const saved = page.waitForResponse('**/rail/layout');
  await drag(page, 'cirow', row('discuss'), async () => {
    await feedback(page, await placement(page, 'f', 'f/y'));
    await lineBefore(page, row('discuss'));
  }, 0.1);
  assert.ok((await (await saved).json()).applied);
  await success(page, 'f/y');
  const moved = ['cirow', 'discuss', parent, ...ids.slice(3)];
  assert.deepEqual(await order(page, true), moved);
  await open(page);
  assert.deepEqual(await order(page), moved);
  assert.deepEqual(log, [...labels, [layout, { op: 'move', rid: 'cirow', before: 'discuss' }]]);

  // Observe the optimistic child before refusing the attach. Undo must
  // restore the missing folder header and the original projected position.
  let refuse;
  const release = new Promise(resolve => { refuse = resolve; });
  await page.route('**/rail/layout', async route => {
    await release;
    await route.fulfill({ status: 409, json: { applied: false, reason: 'level' } });
  }, { times: 1 });
  const attach = page.waitForRequest('**/rail/layout');
  try {
    await drag(page, 'sosterm', row('discuss'));
    assert.deepEqual((await attach).postDataJSON(), { op: 'attach', rid: 'sosterm', parent: 'discuss' });
    await page.locator(row('discuss') + ' + .rkids > .rs[data-rid="sosterm"]').waitFor();
    await checkName(page, 'sosterm', 'g/review', 'g/review');
    assert.equal(await page.locator(folder('g')).count(), 0);
  } finally {
    refuse();
  }
  await page.locator(folder('g')).waitFor();
  await checkName(page, 'sosterm', 'g/review', 'review');
  assert.deepEqual(await order(page, true), moved);

  await precedence(page, bar);
  assert.deepEqual(log.slice(labels.length), [
    [layout, { op: 'move', rid: 'cirow', before: 'discuss' }],
    [layout, { op: 'attach', rid: 'sosterm', parent: 'discuss' }],
  ]);
}

async function precedence(page, bar) {
  // The disposable sessions have no hosted process. Supply its DOM facts
  // and intercept Archive so the same row can still be dragged to Delete.
  const plan = { target: { id: 'sosterm', label: 'g/review', state: 'running' } };
  const calls = await closeFixture(page, { sosterm: plan });
  const hides = [];
  await page.route('**/agents/sosterm/hide', async route => {
    assert.equal(route.request().method(), 'POST');
    hides.push(route.request().postDataJSON());
    await route.fulfill({ json: { id: 'sosterm', hidden: true, can_control: true, lead: true } });
  });
  await page.locator(row('sosterm')).evaluate(node => {
    document.documentElement.setAttribute('data-can-control', '1');
    document.documentElement.setAttribute('data-sysopen', '1');
    Object.assign(node.querySelector('.drgrip').dataset, { host: '1', proc: '1' });
  });
  for (const k of ['arch', 'del']) {
    await drag(page, 'sosterm', bar + ' .rfh[data-k="' + k + '"]', async target => {
      const hint = page.locator('.drhint[data-life="' + k + '"]');
      await hint.waitFor();
      assert.ok((await hint.innerText()).includes('g/review'));
      assert.ok(await target.evaluate((el, k) => el.classList.contains('d-rdrop-' + k), k));
      assert.equal(await page.locator('.rdkid').count(), 0);
    });
    if (k === 'arch') {
      const toast = await page.evaluate(() => wsT('js.rail.archive.success', 'g/review'));
      await page.locator('.wstoast', { hasText: toast }).waitFor();
      assert.deepEqual(hides, [{}]);
      assert.deepEqual(calls, []);
      assert.equal(await page.locator('dialog.ws-confirm[open]').count(), 0);
    } else {
      const dialog = await preview(page, plan);
      await dialog.locator('.pbtn:not(.danger)').click();
      await dialog.waitFor({ state: 'detached' });
      assert.deepEqual(calls, ['sosterm/close-preview']);
    }
  }
  await addWorkspace(page);
  await page.evaluate(() => {
    window.WsRailMigrate.open = ({ rid, label, mode, workspace }) => {
      window.migration = { rid, label, mode, workspace };
    };
  });
  await drag(page, 'sosterm', '#slash-other .rlabel-folder', async () => {
    await page.locator('#slash-other.d-rmig-target').waitFor();
    await page.locator('.drhint.rmig').waitFor();
  });
  assert.deepEqual(await page.evaluate(() => window.migration), {
    rid: 'sosterm', label: 'g/review', mode: 'move',
    workspace: await page.locator('#slash-other').getAttribute('data-ws'),
  });
}

async function rootDrop(page) {
  await seed(page, {
    discuss: 'first/deep/lead', mainlead: 'work/nested/B', cirow: 'work/C', sosterm: 'work/S',
    execone: 'ordinary', exectwo: 'a//b',
  });
  const log = writes(page), bar = await rootBar(page);
  const leader = id => page.locator(row(id) + '[data-squad-leader="1"]').waitFor({ state: 'attached' });
  await leader('discuss');
  for (const [id, name] of [['execone', 'ordinary'], ['exectwo', 'a//b']]) {
    for (const target of [bar, background]) {
      const reason = await tr(page, 'js.rail.drag.unchanged', name);
      await drag(page, id, target, async () => {
        await feedback(page, await placement(page, '', name) + '\n' + reason, true);
      });
      await toast(page, reason);
      await checkName(page, id, name, name);
      assert.deepEqual(await order(page), ids);
    }
  }
  assert.deepEqual(log, []);
  await leader('discuss');
  await drag(page, 'sosterm', background, async () => {
    await feedback(page, await placement(page, '', 'S'));
    assert.ok(await page.locator('.rdrop').isHidden());
  });
  await success(page, 'S');
  await checkName(page, 'sosterm', 'S', 'S');
  assert.deepEqual(await order(page), ids);
  assert.deepEqual(log, [[routeFor('sosterm'), { label: 'S' }]]);
  await open(page);
  await leader('discuss');

  // The first reference is hidden, but the insertion line belongs above
  // its outer folder. Measure the gesture before any optional screenshots.
  await page.locator(folder('first')).press('ArrowLeft');
  assert.ok(await page.locator(row('discuss')).isHidden());
  await page.evaluate(() => {
    const rail = document.querySelector('#r-rail');
    const stats = { nodes: rail.querySelectorAll('*').length, moves: 0, mutations: 0 };
    const observer = new MutationObserver(records => stats.mutations += records.length);
    const move = () => stats.moves++;
    document.addEventListener('pointerdown', () => {
      stats.start = performance.now();
      observer.observe(rail, { attributes: true, childList: true, subtree: true });
      document.addEventListener('pointermove', move, true);
    }, { once: true, capture: true });
    window.previewCosts = () => {
      observer.disconnect();
      document.removeEventListener('pointermove', move, true);
      return { ...stats, gestureMs: performance.now() - stats.start, previewNodes: rail.querySelectorAll('*').length };
    };
  });
  await drag(page, parent, rootControl, async button => {
    await page.locator(rootControl + '.rdkid').waitFor();
    assert.equal(await button.getAttribute('aria-label'), await tr(page, 'js.rail.drag.root_action'));
    await feedback(page, await placement(page, '', 'B'));
    await lineBefore(page, folder('first'));
    console.log('root preview', JSON.stringify(await page.evaluate(() => window.previewCosts())));
    await capture(page, 'root-line');
  });
  await success(page, 'B');
  const promoted = [parent, 'discuss', ...ids.slice(2)];
  const expected = [[routeFor('sosterm'), { label: 'S' }], [routeFor(parent), { label: 'B' }],
    [layout, { op: 'move', rid: parent, before: 'discuss' }]];
  assert.deepEqual(log, expected);
  await checkName(page, parent, 'B', 'B');
  assert.deepEqual(await order(page), promoted);
  assert.deepEqual(await order(page, true), promoted);
  assert.equal(await page.locator(folder('work/nested')).count(), 0);
  await page.locator(folder('first')).press('ArrowRight');
  await open(page);
  await leader(parent);
  assert.deepEqual(await order(page), promoted);
  assert.deepEqual(await order(page, true), promoted);

  const button = page.locator(rootControl);
  async function focusRoot(id, name, first) {
    const link = page.locator(row(id) + ' .rl');
    await link.press('Alt+Home');
    await button.waitFor();
    assert.ok(await button.evaluate(el => el === document.activeElement));
    const text = await placement(page, '', name);
    await feedback(page, text);
    assert.equal(await page.locator('.rlive').textContent(), text);
    await lineBefore(page, row(first));
    return link;
  }
  const link = await focusRoot('cirow', 'C', parent);
  await page.keyboard.press('Escape');
  await button.waitFor({ state: 'detached' });
  assert.ok(await link.evaluate(el => el === document.activeElement));
  await focusRoot('cirow', 'C', parent);
  await page.locator(row(parent) + ' .rl').focus();
  await button.waitFor({ state: 'detached' });
  assert.deepEqual(log, expected);

  for (const [id, name, key] of [['cirow', 'C', 'Enter'], ['sosterm', 'S', 'Space']]) {
    const first = promoted[0];
    await focusRoot(id, name, first);
    await page.keyboard.press(key);
    await button.waitFor({ state: 'detached' });
    await success(page, name);
    if (id === 'cirow') expected.push([routeFor(id), { label: name }]);
    expected.push([layout, { op: 'move', rid: id, before: first }]);
    assert.deepEqual(log, expected);
    promoted.splice(promoted.indexOf(id), 1);
    promoted.unshift(id);
    assert.deepEqual(await order(page), promoted);
    assert.deepEqual(await order(page, true), promoted);
  }
  await open(page);
  assert.deepEqual(await order(page), promoted);
  await checkName(page, 'exectwo', 'a//b', 'a//b');
}

async function childLeafPreview(page) {
  const labels = { discuss: 'f/one', cirow: 'f/sub/two' };
  await seed(page, { ...labels, [child]: 'x//y' });
  const log = writes(page);
  await drag(page, child, folder('f'), async () => {
    await invalidDrop(page, 'f', 'f/x//y', 'js.label.empty-segment');
    await capture(page, 'child-refused');
  });
  await toast(page, await tr(page, 'js.rail.layout.label'));
  assert.deepEqual(log, []);
  await checkName(page, child, 'x//y', 'x//y');
  assert.deepEqual(await order(page), ids);
  await drag(page, child, background, async () => {
    await feedback(page, await placement(page, '', 'x//y'));
    await lineBefore(page, row('sosterm'));
  });
  await success(page, 'x//y');
  assert.deepEqual(log, [[layout, { op: 'detach', rid: child, after: parent }]]);
  await checkName(page, child, 'x//y', 'x//y');
  assert.deepEqual(await order(page), [...ids.slice(0, 2), child, ...ids.slice(2)]);

  await seed(page, { ...labels, [child]: 'x/y' });
  log.length = 0;
  await checkName(page, child, 'x/y', 'x/y');
  assert.equal(await page.locator(folder('x')).count(), 0);
  await drag(page, child, folder('f'), async () => {
    await page.locator(rootControl).waitFor();
    await feedback(page, await placement(page, 'f', 'f/y'));
    await lineBefore(page, row(parent));
    await capture(page, 'child-preview');
    assert.deepEqual(log, []);
  });
  await success(page, 'f/y');
  assert.deepEqual(log, [[routeFor(child), { label: 'f/y' }], [layout, { op: 'detach', rid: child, after: 'cirow' }]]);
  await checkName(page, child, 'f/y', 'y');
  assert.deepEqual(await order(page), [...ids.slice(0, 3), child, ...ids.slice(3)]);
  assert.deepEqual(await order(page, true), ['discuss', 'cirow', child, parent, ...ids.slice(3)]);
}

async function refusalReasons(page) {
  await seed(page, { discuss: 'f/one', mainlead: 'work/sub/B', cirow: 'f/two', sosterm: 'flat', execone: 'f/three' });
  const log = writes(page);
  const live = page.locator('.rlive');
  await page.locator(row('execfive') + ' .rl').press('Alt+ArrowDown');
  assert.equal(await live.textContent(), await tr(page, 'js.rail.layout.edge'));

  await drag(page, child, await rootBar(page) + ' .rfh[data-k="arch"]', async () => {
    await feedback(page, await tr(page, 'js.rail.archive.child'), true);
  });
  await drag(page, 'sosterm', await rootBar(page), async () => {
    await feedback(page, await placement(page, '', 'flat') + '\n' +
      await tr(page, 'js.rail.drag.unchanged', 'flat'), true);
  });
  // A stale folder path is different from a reference that disappears
  // after an accepted preview. Neither may fall through to the root.
  await page.locator(folder('f')).evaluate(el => el.dataset.folderPath = 'gone');
  await drag(page, parent, folder('gone'), async () => {
    await feedback(page, await tr(page, 'js.rail.layout.missing-folder'), true);
    await capture(page, 'missing-folder');
  });
  await toast(page, await tr(page, 'js.rail.layout.missing-folder'));
  await drag(page, parent, row('cirow'), async target => {
    await feedback(page, await placement(page, 'f', 'f/B'));
    await lineBefore(page, row('execone'));
    await target.evaluate(el => el.remove());
    await toast(page, await tr(page, 'js.rail.layout.missing-reference'));
  }, 0.9);
  await open(page);
  assert.deepEqual(log, []);
  assert.deepEqual(await order(page), ids);
  assert.deepEqual(await order(page, true), ['discuss', 'cirow', 'execone', parent, 'sosterm', ...ids.slice(5)]);

  async function blocked(text) {
    await startDrag(page, 'sosterm');
    await page.mouse.move(900, 500);
    await page.mouse.up();
    await toast(page, text);
    assert.equal(await page.locator('html.rdragging, .rlabel-root').count(), 0);
  }
  await edit(page, 'cirow', false);
  await blocked(await tr(page, 'js.rail.drag.editing'));
  assert.deepEqual(log, []);

  // Hold the second request so another gesture sees a real pending save.
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route('**/rail/layout', async route => { await gate; await route.continue(); }, { times: 1 });
  const pending = page.waitForRequest('**/rail/layout');
  const expected = [[routeFor(parent), { label: 'f/B' }], [layout, { op: 'move', rid: parent, after: 'cirow' }]];
  try {
    await drag(page, parent, row('cirow'), async () => {
      await feedback(page, await placement(page, 'f', 'f/B'));
      await lineBefore(page, row('execone'));
      await capture(page, 'foldered-row');
    }, 0.9);
    await pending;
    assert.deepEqual(log, expected);
    await checkName(page, parent, 'work/sub/B', 'B');
    const busy = await tr(page, 'js.rail.drag.pending', 'flat');
    await blocked(busy);
    await page.locator(row('sosterm') + ' .rl').press('Alt+Home');
    assert.equal(await live.textContent(), busy);
    await capture(page, 'pending');
  } finally {
    release();
  }
  await success(page, 'f/B');
  const moved = ['discuss', 'cirow', parent, ...ids.slice(3)];
  for (const reload of [false, true]) {
    if (reload) await open(page);
    await checkName(page, parent, 'f/B', 'B');
    await checkName(page, child, legacy, legacy);
    assert.equal(await page.locator(folder('work')).count(), 0);
    assert.deepEqual(await order(page), moved);
    assert.deepEqual(await order(page, true), ['discuss', 'cirow', parent, 'execone', 'sosterm', ...ids.slice(5)]);
  }
  assert.deepEqual(log, expected);

  // The other direction uses an unfoldered row's exact root boundary.
  await drag(page, parent, row('exectwo'), async () => {
    await feedback(page, await placement(page, '', 'B'));
    await lineBefore(page, row('exectwo'));
  }, 0.1);
  await success(page, 'B');
  expected.push([routeFor(parent), { label: 'B' }], [layout, { op: 'move', rid: parent, before: 'exectwo' }]);
  assert.deepEqual(log, expected);
  await checkName(page, parent, 'B', 'B');
  assert.deepEqual(await order(page), ['discuss', 'cirow', 'sosterm', 'execone', parent, ...ids.slice(5)]);
  assert.deepEqual(await order(page, true), ['discuss', 'cirow', 'execone', 'sosterm', parent, ...ids.slice(5)]);

  const input = await edit(page, 'sosterm', false);
  const limit = '😀'.repeat(64);
  await rejectEdit(page, input, limit + '😀', 'js.label.too-long', 65, 64);
  await rejectEdit(page, input, 'a//b', 'js.label.empty-segment');
  assert.deepEqual(log, expected);
  await input.fill(limit);
  await input.press('Enter');
  await input.waitFor({ state: 'detached' });
  await checkName(page, 'sosterm', limit, limit);
  assert.deepEqual(log, [...expected, [routeFor('sosterm'), { label: limit }]]);
}

async function main() {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({ viewport: { width: 1800, height: 1100 }, reducedMotion: 'reduce' });
    applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    const run = { projection, rename, move, keyboard, sections, targets,
      rootDrop, childLeafPreview, collapseRetention, refusalReasons }[scenario] || detach;
    await run(page);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
}

main().catch(err => { console.error(err); process.exitCode = 1; });
