const assert = require('node:assert/strict');

// Look up the live body portal in the owning frame, outside the hero card.
const popup = page => page.locator('body > .ws-model-pop[data-ready]');
const option = (page, id) => popup(page).locator(`.ws-model-option[role="option"][data-model-id="${id}"]`);

async function openModel(page, trigger = page.locator('.lmenu-model-trig')) {
  await trigger.click();
  const pop = popup(page);
  await pop.waitFor();
  const search = pop.locator('.ws-model-search[role="combobox"]');
  const list = await pop.locator('.ws-model-list[role="listbox"]').getAttribute('id');
  assert.ok(list);
  assert.equal(await trigger.getAttribute('role'), 'combobox');
  for (const control of [trigger, search]) {
    assert.equal(await control.getAttribute('aria-expanded'), 'true');
    assert.equal(await control.getAttribute('aria-controls'), list);
  }
  assert.equal(await search.evaluate(e => document.activeElement === e), true);
  return search;
}

async function closedModel(page, trigger) {
  assert.equal(await page.locator('.ws-model-pop').count(), 0);
  assert.equal(await trigger.getAttribute('aria-expanded'), 'false');
  assert.equal(await trigger.getAttribute('aria-activedescendant'), null);
  assert.equal(await trigger.evaluate(e => document.activeElement === e), true);
}

module.exports = { popup, option, openModel, closedModel };
