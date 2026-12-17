// Real native input, focus, top-layer, and request checks in the Korean dashboard.
const assert = require('node:assert/strict');
const path = require('node:path');
const { hour, quotaFixture, tokenFixture, slotIDs, telemetrySlots, telemetryResult } = require('./usage-token-fixture.cjs');

async function exerciseTelemetry(page, pop, now, out) {
  const pinned = pop.locator('.up-pinned');
  const custom = pinned.locator('.up-tv-d-custom[data-range="custom"]');
  const dialog = pinned.locator('dialog.up-tv-d-dialog');
  const status = pinned.locator('.up-tv-d-status[data-state="ready"]');
  const slot = pinned.locator('select.up-tv-d-slot');
  const reset = pinned.locator('select.up-tv-d-reset');
  const all = pinned.locator('input.up-tv-d-all');
  const requests = [];
  const slots = telemetrySlots(now);
  const agy = slots.find(item => item.id === slotIDs.agy);
  const first = agy.resets.gemini;
  const next = first + hour;
  const geminiID = at => agy.id + ':gemini:' + at;
  const option = at => reset.locator('option[value="' + geminiID(at) + '"]');
  // This page uses Asia/Seoul, so both endpoints are on the same local day.
  const date = new Date(now - 48 * hour).toISOString().slice(0, 10);
  const startMs = Date.parse(date + 'T09:07:13+09:00');
  const endMs = Date.parse(date + 'T10:29:43+09:00');
  await page.route(/\/rail\/usage\/telemetry(?:\?|$)/, route => {
    const request = route.request();
    const params = new URL(request.url()).searchParams;
    requests.push([request.method(), [...params].sort()]);
    const group = params.get('group');
    const result = group
      ? telemetryResult(agy.resets[group] - 5 * hour, now, { agy: group === 'gemini' ? 'gemini-3' : 'claude-4' })
      : telemetryResult(startMs, endMs);
    if (params.get('scope') === 'all') {
      const { totals, models } = result.harnesses.agy;
      models.push({ ...models[0], model: 'claude-4' });
      for (const key of Object.keys(totals)) totals[key] *= 2;
    }
    return route.fulfill({ json: result });
  });
  async function checkRequest(count, expected) {
    await status.waitFor();
    assert.equal(requests.length, count);
    assert.deepEqual(requests.at(-1), ['GET', [...new URLSearchParams(expected)].sort()]);
  }

  async function checkClock(at) {
    assert.ok(await option(at).isEnabled());
    const expected = await page.evaluate(ms => new Intl.DateTimeFormat('ko', {
      month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit'
    }).format(ms), at);
    assert.ok((await option(at).textContent()).endsWith(expected));
  }
  async function checkApplied(at, total, count, capture) {
    assert.equal(await reset.inputValue(), geminiID(at));
    await checkClock(at);
    const label = await reset.locator('option:checked').textContent();
    assert.match(label, /Gemini/);
    assert.doesNotMatch(label, /리셋 정보 없음/);
    assert.ok((await reset.getAttribute('title')).endsWith(label));
    const seoul = ms => new Date(ms + 9 * hour).toISOString().replace('T', ' ').replace(/(?:\.000)?Z$/, '');
    const message = await status.textContent();
    assert.match(message, /Gemini/);
    assert.ok(message.includes('[' + seoul(at - 5 * hour) + ', ' + seoul(now) + ')'), message);
    assert.equal(await pinned.locator('.up-tv-d-stat b').first().getAttribute('title'), total);
    assert.equal(await pop.locator('.up-tv-d-table-wrap tfoot td').nth(5).getAttribute('title'), total);
    assert.equal(requests.length, count);
    if (out && capture) await pop.screenshot({ path: path.join(out, 'telemetry-reset-' + capture + '.png') });
  }
  async function refresh(gemini) {
    agy.resets.gemini = gemini;
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    await option(gemini || 0).waitFor({ state: 'attached' });
  }

  assert.equal(await custom.textContent(), '직접 지정');
  for (const action of ['cancel', 'close', 'Escape']) {
    await custom.click();
    await dialog.locator('.up-tv-d-start-time').fill('08:01:59');
    if (action === 'Escape') await page.keyboard.press('Escape');
    else await dialog.locator('.up-tv-d-' + action).click();
    await dialog.waitFor({ state: 'detached' });
    assert.ok(await pop.isVisible());
    assert.ok(await custom.evaluate(button => document.activeElement === button));
    assert.equal(requests.length, 0);
  }

  await custom.click();
  assert.ok(await dialog.evaluate(node => node.matches(':modal') && node.contains(document.activeElement)));
  for (const name of ['start', 'end']) {
    await dialog.locator('.up-tv-d-' + name + '-date').fill(date);
    const time = dialog.locator('.up-tv-d-' + name + '-time');
    assert.equal(await time.getAttribute('step'), '1');
    await time.fill('09:07:13');
  }
  const apply = dialog.locator('.up-tv-d-apply');
  assert.equal(await apply.textContent(), '적용');
  await apply.click();
  assert.ok((await dialog.locator('.up-tv-d-validation').textContent()).length > 0);
  await dialog.locator('.up-tv-d-end-time').fill('10:29:43');
  assert.equal(await dialog.locator('.up-tv-d-validation').textContent(), '');
  assert.equal(requests.length, 0);
  if (out) await page.screenshot({ path: path.join(out, 'telemetry-custom-dialog.png') });
  await apply.click();
  await dialog.waitFor({ state: 'detached' });
  await checkRequest(1, { startMs, endMs });
  assert.equal(await custom.getAttribute('aria-pressed'), 'true');
  assert.ok((await status.textContent()).includes('[' + date + ' 09:07:13, ' + date + ' 10:29:43)'));
  assert.equal(await pinned.locator('.up-tv-d-stat b').first().getAttribute('title'), '3,000');
  assert.equal(await pop.locator('.up-tv-d-model[data-model="openai/gpt-5.2"]').count(), 1);
  if (out) await pop.screenshot({ path: path.join(out, 'telemetry-custom-selected.png') });

  await slot.selectOption(slotIDs.unified);
  await checkRequest(2, { startMs, endMs, slot: slotIDs.unified });
  for (const id of [slotIDs.idle, slotIDs.router, slotIDs.pi, slotIDs.historical]) {
    assert.ok(await reset.locator('option[value="' + id + ':five_hour:0"]').isDisabled());
  }
  assert.equal(await all.isVisible(), false);
  const query = { reset: 1, group: 'gemini', slot: agy.id };
  await reset.selectOption(geminiID(first));
  await checkRequest(3, query);
  assert.equal(await slot.inputValue(), agy.id);
  await all.check();
  await checkRequest(4, { ...query, scope: 'all' });
  await checkApplied(first, '2,000', 4);

  const history = '**/rail/usage?history=1*';
  const serveHistory = route => route.fulfill({ json: {
    entries: quotaFixture(now), history: { samples: [] }, tokenMatrix: { ...tokenFixture(now), slots }
  } });
  await page.route(history, serveHistory);
  try {
    await refresh(next);
    await checkClock(next);
    assert.ok(await all.isChecked());
    await checkApplied(first, '2,000', 4, 'applied-refresh');

    await reset.selectOption(geminiID(next));
    await checkRequest(5, query);
    assert.equal(await option(first).count(), 0);
    assert.equal(await all.isChecked(), false);
    await checkApplied(next, '1,000', 5, 'replacement');

    await refresh();
    assert.ok(await option(0).isDisabled());
    assert.match(await option(0).textContent(), /리셋 정보 없음/);
    await checkApplied(next, '1,000', 5, 'missing');
  } finally {
    await page.unroute(history, serveHistory);
  }

  await reset.selectOption(agy.id + ':claude_gpt:' + agy.resets.claude_gpt);
  await checkRequest(6, { reset: 1, group: 'claude_gpt', slot: agy.id });
  assert.equal(await all.isChecked(), false);
  assert.equal(await pop.locator('.up-tv-d-model[data-model="claude-4"]').count(), 1);
  await slot.selectOption({ value: '' });
  assert.equal(await all.isVisible(), false);
  assert.equal(await status.isVisible(), false);
  assert.equal(await pinned.locator('[data-range="7d"]').getAttribute('aria-pressed'), 'true');
  assert.equal(requests.length, 6);
}

module.exports = { exerciseTelemetry };
