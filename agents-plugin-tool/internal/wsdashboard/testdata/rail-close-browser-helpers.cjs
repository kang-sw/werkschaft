// The Go rail fixtures persist actual close mutations and stream new rows.
// Serve the two read-only endpoints here and check the plan at both boundaries.
const assert = require('node:assert/strict');
const path = require('node:path');

async function closeFixture(page, plans, forward = false) {
  const calls = [];
  let token, current, submitted;
  await page.route(/\/agents\/[^/]+\/close(?:-preview|-outcome)?$/, async route => {
    const req = route.request();
    const [id, action] = new URL(req.url()).pathname.split('/').slice(-2);
    const plan = plans[id];
    calls.push(id + '/' + action);
    assert.equal(req.method(), 'POST');
    assert.equal(req.headers()['content-type'], 'application/json');
    assert.deepEqual(req.postDataJSON(), {});
    assert.ok(plan, 'unexpected close target ' + id);
    const header = req.headers()['x-ws-close-plan'];
    const headers = { 'Cache-Control': 'no-store' };
    if (action === 'close-preview') {
      assert.equal(header, undefined);
      current = id;
      token = 'plan-' + calls.length;
      submitted = false;
      const { target, affected = [], excluded = [] } = plan;
      return route.fulfill({ headers, json: { complete: true, token, target, affected, excluded } });
    }
    assert.equal(current, id);
    assert.equal(header, token);
    if (action === 'close') {
      assert.equal(submitted, false, 'plan submitted twice');
      submitted = true;
      if (forward) return route.continue();
      return route.fulfill({ json: { id, status: 'closed', can_control: true } });
    }
    assert.ok(submitted, 'outcome requested before close');
    current = null;
    return route.fulfill({ headers, json: {
      closed: [...(plan.affected || []).map(node => node.id), id], failed: [], unattempted: [],
      stale: false, pre_cascade_failure: false, ...plan.outcome,
    } });
  });
  return calls;
}

const INACTIVE_STATES = new Set(['idle', 'parked', 'archived', 'handed_off', 'closed']);

async function readRows(section) {
  return section.locator('li[data-rid]').evaluateAll(rows => rows.map(row => ({
    id: row.dataset.rid,
    title: row.getAttribute('title'),
    label: row.querySelector('bdi')?.textContent ?? null,
    rid: row.querySelector('code.rail-close-rid')?.textContent ?? null,
    state: row.querySelector('.rail-close-chip')?.textContent ?? null,
  })));
}

async function expectedRows(frame, nodes, showID) {
  return frame.evaluate(({ nodes, showID }) => nodes.map(n => {
    const key = 'js.rail.close.state.' + n.state;
    const translated = wsT(key);
    return {
      id: n.id,
      title: n.id,
      label: n.label,
      rid: showID ? n.id : null,
      state: translated === key ? n.state : translated,
    };
  }), { nodes, showID });
}

async function preview(frame, { target, affected = [], excluded = [] }) {
  const dialog = frame.locator('dialog.ws-confirm');
  await dialog.locator('.rail-close').waitFor();
  assert.ok(await dialog.evaluate(el => el.matches(':modal')));
  assert.equal(await dialog.locator('.danger').textContent(), await frame.evaluate(() => wsT('js.rail.close.accept')));
  assert.equal(await dialog.locator('.rail-close-notice').textContent(), await frame.evaluate(() => wsT('js.rail.close.effects')));

  assert.deepEqual(
    await readRows(dialog.locator('[data-group="target"]')),
    await expectedRows(frame, [target], false),
    'target row',
  );

  if (!affected.length) {
    assert.equal(await dialog.locator('[data-group="affected"]').count(), 0);
  } else {
    const sec = dialog.locator('[data-group="affected"]');
    const active = affected.filter(n => !INACTIVE_STATES.has(n.state));
    const hasInactive = active.length < affected.length;
    assert.deepEqual(await readRows(sec), await expectedRows(frame, active, false), 'affected collapsed rows');
    const disc = sec.locator('.rail-close-disc');
    assert.equal(await disc.count(), hasInactive ? 1 : 0);
    if (hasInactive) {
      await disc.click();
      assert.deepEqual(await readRows(sec), await expectedRows(frame, affected, true), 'affected expanded cascade order');
      await disc.click();
    }
  }

  if (!excluded.length) {
    assert.equal(await dialog.locator('[data-group="excluded"]').count(), 0);
  } else {
    const sec = dialog.locator('[data-group="excluded"]');
    assert.deepEqual(await readRows(sec), [], 'excluded starts collapsed');
    const disc = sec.locator('.rail-close-disc');
    assert.equal(await disc.count(), 1);
    await disc.click();
    assert.deepEqual(await readRows(sec), await expectedRows(frame, excluded, true), 'excluded expanded rows');
    await disc.click();
  }
  return dialog;
}

async function capture(page, name) {
  const dir = process.env.WS_RAIL_CAPTURE_DIR;
  if (!dir) return;
  const html = page.locator('html');
  const original = await html.getAttribute('data-theme');
  try {
    for (const theme of ['dark', 'light']) {
      await html.evaluate((el, theme) => el.dataset.theme = theme, theme);
      await page.screenshot({ path: path.join(dir, name + '-' + theme + '.png'), animations: 'disabled' });
    }
  } finally {
    await html.evaluate((el, theme) => {
      if (theme === null) delete el.dataset.theme;
      else el.dataset.theme = theme;
    }, original);
  }
}

module.exports = { closeFixture, preview, capture };
