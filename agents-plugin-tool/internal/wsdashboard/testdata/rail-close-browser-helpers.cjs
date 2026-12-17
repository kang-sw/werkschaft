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

async function preview(frame, { target, affected = [], excluded = [] }) {
  const dialog = frame.locator('dialog.ws-confirm');
  await dialog.locator('.rail-close').waitFor();
  assert.ok(await dialog.evaluate(el => el.matches(':modal')));
  assert.equal(await dialog.locator('.danger').textContent(), await frame.evaluate(() => wsT('js.rail.close.accept')));
  assert.equal(await dialog.locator('.rdnote').textContent(), await frame.evaluate(() => wsT('js.rail.close.effects')));
  for (const [group, nodes] of Object.entries({ target: [target], affected, excluded })) {
    const items = dialog.locator('[data-group="' + group + '"] li[data-rid]');
    const actual = await items.evaluateAll(rows => rows.map(row => [
      row.dataset.rid, ...[...row.children].map(el => el.innerText),
    ]));
    const expected = await frame.evaluate(nodes => nodes.map(n =>
      [n.id, n.label, n.id, wsT('js.rail.close.state.' + n.state)]), nodes);
    assert.deepEqual(actual, expected, group + ' in cascade order');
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
