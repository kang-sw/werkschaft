// Step 3 browser contract, called by onboarding.browser.cjs against its live Home frame.
const assert = require('node:assert/strict');
const { vrm1 } = require('./companion-zip-fixture.cjs');
module.exports = async function companionStep({ page, home, checkNoOverflow, shot, pinTheme, toc, snapVal }) {

    // This fixture daemon has no runtime resolver; the API shape is covered by Go tests.
    await page.route('**/api/companion/agents', route => route.fulfill({ json: { resolved_agents: {
      work: { configured: 'auto', harness: 'claude', model: 'sonnet', effort: 'high', available: true },
      body: { configured: 'auto', harness: 'claude', model: '', available: true },
      options: [{ value: 'auto', kind: 'auto' }]
    } } }));
    // Home never reads the Soul or wakes the Messenger; the Brain link only
    // opens the Messenger's picker on a click.
    const soulReads = [];
    page.on('request', req => { if (/\/api\/companion\/soul/.test(new URL(req.url()).pathname)) soulReads.push(req.url()); });
    const agentsVisible = async (avatar) => {
      await home.locator('[data-companion-agent-readback="work"].ok').waitFor();
      const work = home.locator('[data-companion-agent-role="work"][data-companion-agent-readonly="1"]');
      assert.equal(await work.isVisible(), true, 'the Brain choice reads back only');
      assert.equal(await home.locator('[data-onboarding-agent="work"]').count(), 0, 'no Brain select in the Guide');
      assert.match(await home.locator('[data-companion-agent-source="work"]').textContent(), /auto/i);
      assert.doesNotMatch(await work.textContent(), /companion_work_binding|js\.settings\./, 'no raw marker or key');
      assert.equal(await home.locator('[data-onboarding-agent="body"]').count(), avatar ? 1 : 0);
      assert.equal(await home.locator('[data-onboarding-persona]').isVisible(), true);
      assert.equal(await home.locator('[data-onboarding-persona-note]').count(), avatar ? 1 : 0);
      const text = await home.locator('[data-companion-agent-readback="work"]').textContent();
      assert.match(text, /claude.*sonnet.*high/);
      assert.equal(text.includes('js.settings.'), false, 'Home bundles the shared readback translations');
      if (avatar) {
        assert.equal(await home.locator('[data-companion-agent-readback="body"]').isVisible(), true);
        assert.match(await home.locator('[data-onboarding-persona-note]').textContent(), /independently/);
        assert.ok(await home.locator('.wob-vrm').evaluate(el => {
          const children = Array.from(el.children);
          return children.indexOf(el.querySelector('[data-tier="enable"]')) <
            children.indexOf(el.querySelector('[data-tier="agents"]')) &&
            children.indexOf(el.querySelector('[data-tier="agents"]')) <
            children.indexOf(el.querySelector('[data-tier="official"]'));
        }), 'launch bindings sit between the level choice and VRM cards');
      }
    };

    // --- Ch. 3: Companion & Live Tour ----------------------------------------------
    const bothThemes = async (name) => {
      await checkNoOverflow(name);
      await home.locator('.wob-main').evaluate(el => el.scrollIntoView({ block: 'start' }));
      await shot(page, name + '-dark.png', home);
      const agents = home.locator('[data-tier="agents"]');
      if (await agents.count()) {
        await agents.evaluate(el => el.scrollIntoView({ block: 'start' }));
        await shot(page, name + '-agents-dark.png', home);
      }
      await pinTheme(page, 'light');
      await checkNoOverflow(name + '-light');
      if (await agents.count()) await shot(page, name + '-agents-light.png', home);
      await home.locator('.wob-main').evaluate(el => el.scrollIntoView({ block: 'start' }));
      await shot(page, name + '-light.png', home);
      await pinTheme(page, 'dark');
    };
    await home.locator('.wob-next').click();
    const vrm = home.locator('.wob-vrm[data-state="empty"]');
    await vrm.waitFor();
    assert.equal(await home.locator('[data-onboarding-tour-section]').count(), 1, 'Live Tour section is embedded inside Ch. 3');
    assert.deepEqual(await home.locator('.wob-feat').evaluateAll(n => n.map(f => f.dataset.feature)), ['chat', 'avatar', 'guide']);
    assert.deepEqual(await home.locator('[data-onboarding-level]').evaluateAll(n => n.map(b => b.dataset.onboardingLevel)), ['off', 'messenger', 'avatar']);
    if (await vrm.getAttribute('data-level') !== 'off') {
      await home.locator('[data-onboarding-level="off"]').click();
      await home.locator('.wob-vrm[data-level="off"]').waitFor();
    }
    // Off: the step stays unfinished; the cast is one collapsed, dimmed, inert note.
    assert.equal(await home.locator('.wob-tier[data-tier="avatar"]').getAttribute('data-dim'), '1', 'off dims the avatar opt-in');
    assert.equal(await home.locator('.wob-tier[data-tier="official"], .wob-tier[data-tier="byo"]').count(), 0, 'off keeps the cast collapsed');
    assert.equal(await toc(home, 'vrm').getAttribute('data-status'), 'todo', 'off leaves the step unfinished');
    assert.equal(await home.locator('[data-onboarding-agent], [data-onboarding-persona]').count(), 0);
    await bothThemes('f2-step2-off');

    // Messenger: done at once, with the confirmation and its quick links.
    await home.locator('[data-onboarding-level="messenger"]').click();
    await home.locator('.wob-vrm[data-level="messenger"] [data-onboarding-ready="messenger"]').waitFor();
    assert.equal(await home.locator('[data-onboarding-level="messenger"]').getAttribute('aria-checked'), 'true');
    await home.locator('.wob-toc-item[data-chapter="vrm"][data-status="done"]').waitFor();
    assert.equal((await home.locator('[data-onboarding-badge]').textContent()).trim(), '3 of 3 done', 'messenger finishes the step');
    assert.equal(await home.locator('[data-onboarding-open-messenger]').isVisible(), true, 'the framed Home offers to open the Messenger');
    assert.equal(await home.locator('[data-onboarding-persona]').isVisible(), true);
    assert.equal(await home.locator('.wob-tier[data-tier="avatar"]').getAttribute('data-dim'), '1', 'the VRM picker stays collapsed and muted');
    await agentsVisible(false);
    assert.equal(await page.evaluate(() => !!(window.WsCompanionMessenger && window.WsCompanionMessenger.isOpen())), false, 'Step 3 never opens the Messenger by itself');
    await bothThemes('f2-step2-messenger');
    const pickerLink = home.locator('[data-companion-agent-open="work"]');
    if (await pickerLink.count()) {
      await pickerLink.click();
      await page.waitForFunction(() => window.WsCompanionMessenger && window.WsCompanionMessenger.isOpen(), null, { timeout: 5000 });
      await page.evaluate(() => window.WsCompanionMessenger.close());
      await page.waitForFunction(() => !window.WsCompanionMessenger.isOpen());
    }
    await home.locator('[data-onboarding-open-messenger]').click();
    await page.waitForFunction(() => window.WsCompanionMessenger && window.WsCompanionMessenger.isOpen(), null, { timeout: 5000 });
    await page.evaluate(() => window.WsCompanionMessenger.close());
    await page.waitForFunction(() => !window.WsCompanionMessenger.isOpen());

    // Avatar: the official cast and bring-your-own expand; done only with a pack.
    await home.locator('[data-onboarding-level="avatar"]').click();
    await home.locator('.wob-vrm[data-level="avatar"] .wob-tier[data-tier="official"]:not([data-dim])').waitFor();
    assert.equal(await home.locator('[data-onboarding-level="avatar"]').getAttribute('aria-checked'), 'true');
    assert.equal(await home.locator('[data-onboarding-official]').isEnabled(), true);
    await home.locator('.wob-toc-item[data-chapter="vrm"][data-status="todo"]').waitFor();
    await agentsVisible(true);
    await bothThemes('f2-step2-avatar');
    await home.locator('[data-onboarding-official]').click();
    const note = home.locator('[data-onboarding-official-note="empty"]');
    await note.waitFor();
    assert.match(await note.textContent(), /publishing soon/i, 'an empty catalog gets the honest note');
    assert.equal(await home.locator('[data-onboarding-official]').isDisabled(), true);
    assert.deepEqual(await home.locator('.wob-castcard').evaluateAll(n => n.map(c => c.dataset.cast)), ['official', 'byo'], 'the official cast and your own .vrm, no placeholder');
    assert.equal(await home.locator('[data-onboarding-file]').getAttribute('accept'), '.vrm');
    assert.equal(await home.locator('[data-onboarding-settings="companion"]').count(), 0, 'no installed packs yet, no quick-pick list');
    assert.equal(await toc(home, 'vrm').getAttribute('data-status'), 'todo', 'avatar without a pack is not done');
    // Bring your own: the pill opens the picker; the import activates the new pack.
    const [chooser] = await Promise.all([page.waitForEvent('filechooser'), home.locator('[data-onboarding-byo]').click()]);
    assert.equal(chooser.isMultiple(), false);
    await chooser.setFiles({ name: 'Onboarding Mine.vrm', mimeType: 'model/gltf-binary', buffer: vrm1(5) });
    await home.locator('[data-onboarding-byo]', { hasText: 'In use' }).waitFor();
    await home.locator('.wob-toc-item[data-chapter="vrm"][data-status="done"]').waitFor();
    assert.match(await home.locator('[data-onboarding-ready="avatar"]').textContent(), /Onboarding Mine/, 'the imported pack answers');
    assert.equal((await home.locator('[data-onboarding-badge]').textContent()).trim(), '3 of 3 done');
    assert.equal(await home.locator('.wob-pack[data-active]').count(), 1, 'the quick picks list the import as active');
    assert.equal(await home.locator('[data-onboarding-settings="companion"]').isVisible(), true);
    const cfg = await home.evaluate(() => fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' }).then(r => r.json()));
    const value = (k) => { const e = (cfg.entries || []).find(x => x.key === k); return e ? e.value : undefined; };
    assert.equal(value('dashboard.companion_level'), 'avatar');
    assert.ok(value('dashboard.companion_pack'), 'the uploaded pack is the active one');
    await agentsVisible(true);
    await bothThemes('live-ch3-wide');
    assert.deepEqual(soulReads, [], 'Step 3 never reads the Soul');

};
