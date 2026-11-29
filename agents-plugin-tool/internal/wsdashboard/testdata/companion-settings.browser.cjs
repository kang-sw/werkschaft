// Run by TestCompanionSettingsBrowser with real pages and disposable stores.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);

const persona = { name: 'Fixture Fox', voice: 'Speaks in short, upbeat lines.\nNever uses more than one exclamation mark.', quipLanguage: 'en' };

async function shot(page, name) {
  if (!shots) return;
  fs.mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: path.join(shots, name + '.png') });
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist']
  });
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 900 }, colorScheme: 'dark' });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const writes = [];
    await context.route('**/*', async route => {
      const request = route.request(), url = new URL(request.url());
      if (url.origin !== base) return route.abort();
      if (url.pathname === '/api/config/set' && request.method() === 'POST') {
        writes.push(JSON.parse(request.postData()));
        return route.continue();
      }
      if (url.pathname === '/api/companion/packs' && request.method() === 'GET') {
        const response = await route.fetch();
        const catalog = await response.json();
        for (const pack of catalog.packs) if (pack.id === 'studio-vrm') pack.persona = persona;
        return route.fulfill({ response, json: catalog });
      }
      return route.continue();
    });
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('.ws-companion-hit:not([hidden])').waitFor();
    await page.waitForTimeout(400);
    assert.ok(await page.evaluate(() => document.documentElement.hasAttribute('data-sysopen')), 'the local shell may write settings');

    // The messenger+gear dock sits at the bottom-left of the VRM slot and the resize grip at bottom-right; gear appears on dock hover.
    const gear = page.locator('.ws-companion-gear');
    const restPlacement = await page.evaluate(() => {
      const chatNode = document.getElementById('companion-chat-btn');
      const chatBtn = chatNode.getBoundingClientRect();
      const chatSvg = chatNode.querySelector('svg').getBoundingClientRect();
      const chatStyle = getComputedStyle(chatNode);
      const botBar = document.querySelector('.shell-bottom')?.getBoundingClientRect();
      return {
        fabW: chatBtn.width,
        fabH: chatBtn.height,
        svgW: chatSvg.width,
        svgH: chatSvg.height,
        bg: chatStyle.backgroundColor,
        color: chatStyle.color,
        radius: chatStyle.borderRadius,
        opacity: Number(chatStyle.opacity),
        clearOfBotBar: !!botBar && chatBtn.bottom <= botBar.top + 0.5
      };
    });
    assert.ok(restPlacement.fabW >= 42 && restPlacement.fabW <= 46 && restPlacement.fabH >= 42 && restPlacement.fabH <= 46 && restPlacement.svgW >= 22 && restPlacement.svgW <= 26 && restPlacement.svgH >= 22 && restPlacement.svgH <= 26,
      'rest FAB must be scaled ~80% (~44px button, ~24px icon): ' + JSON.stringify(restPlacement));
    const bgAlphaMatch = /^rgba\(26,\s*115,\s*232,\s*([0-9.]+)\)$/.exec(restPlacement.bg);
    const bgAlpha = bgAlphaMatch ? Number(bgAlphaMatch[1]) : NaN;
    assert.ok(bgAlpha > 0.5 && bgAlpha < 1,
      'rest FAB must use translucent Material Blue rgba(26, 115, 232, a) with 0.5 < a < 1: ' + JSON.stringify(restPlacement));
    assert.ok(/^rgba?\(255,\s*255,\s*255(?:,\s*0\.9\d*)?\)$/.test(restPlacement.color),
      'rest FAB icon must be crisp white-ish foreground: ' + JSON.stringify(restPlacement));
    assert.equal(restPlacement.opacity, 1, 'rest FAB must be full opacity');
    assert.equal(restPlacement.clearOfBotBar, true, 'rest FAB must not overlap bottom nav bar');

    const hoverDock = async () => {
      const box = await page.locator('.ws-companion-dock').boundingBox();
      await page.mouse.move(box.x + 12, box.y + box.height * 0.5);
    };
    assert.equal(await gear.evaluate(el => getComputedStyle(el).opacity), '0', 'gear hidden until dock hover');
    await hoverDock();
    await page.waitForFunction(() => Number(getComputedStyle(document.querySelector('.ws-companion-gear')).opacity) >= 0.45, null, { timeout: 2000 });
    await page.waitForTimeout(180);
    const placement = await page.evaluate(() => {
      const dock = document.querySelector('.ws-companion-dock').getBoundingClientRect();
      const chatNode = document.getElementById('companion-chat-btn');
      const chatBtn = chatNode.getBoundingClientRect();
      const chatSvg = chatNode.querySelector('svg').getBoundingClientRect();
      const chatStyle = getComputedStyle(chatNode);
      const grip = document.querySelector('.ws-companion-resize').getBoundingClientRect();
      const gearEl = document.querySelector('.ws-companion-gear').getBoundingClientRect();
      const slot = document.getElementById('rail-companion-slot').getBoundingClientRect();
      const botBar = document.querySelector('.shell-bottom')?.getBoundingClientRect();
      return {
        opacity: Number(getComputedStyle(document.querySelector('.ws-companion-gear')).opacity),
        sameRow: Math.abs(chatBtn.bottom - gearEl.bottom) <= 2 && Math.abs(grip.bottom - gearEl.bottom) < 1,
        gearRightOfChat: gearEl.left >= chatBtn.right - 1,
        gripClearOfDock: grip.left > dock.right,
        dockBottomLeft: Math.abs(dock.left - slot.left) < 2 && Math.abs(dock.bottom - slot.bottom) < 2,
        fabW: chatBtn.width,
        fabH: chatBtn.height,
        svgW: chatSvg.width,
        svgH: chatSvg.height,
        fabBg: chatStyle.backgroundColor,
        fabColor: chatStyle.color,
        clearOfBotBar: !!botBar && chatBtn.bottom <= botBar.top + 0.5
      };
    });
    assert.ok(placement.opacity >= 0.45, 'gear revealed on dock hover: ' + placement.opacity);
    assert.ok(placement.sameRow && placement.gearRightOfChat && placement.gripClearOfDock && placement.dockBottomLeft,
      'dock at bottom-left with chatBtn + gear and resize grip clear at bottom-right: ' + JSON.stringify(placement));
    assert.ok(placement.fabW >= 42 && placement.fabW <= 46 && placement.fabH >= 42 && placement.fabH <= 46 && placement.svgW >= 22 && placement.svgW <= 26 && placement.svgH >= 22 && placement.svgH <= 26 && placement.clearOfBotBar,
      'scaled Material Blue FAB (~44px, ~24px icon) clear of bottom nav bar: ' + JSON.stringify(placement));
    await shot(page, 'companion-gear-hover');

    // Clicking the gear opens Dashboard Settings on ?section=companion (no legacy floating modal).
    await gear.click();
    assert.equal(await page.locator('dialog.ws-companion-settings').count(), 0, 'retired floating modal must not render');
    const settingsDialog = page.locator('#workflow-settings[open]');
    await settingsDialog.waitFor();
    const sframe = page.frameLocator('#workflow-settings[open] > iframe');
    const panel = sframe.locator('[data-companion-settings-panel]');
    await panel.waitFor();

    // Verify 3 left-rail sub-pages under Companion group label, hidden scope/filter chrome, and General sub-page.
    const generalState = await sframe.locator('[data-settings-view]').evaluate(view => {
      const sc = document.querySelector('.scontent') || document.documentElement;
      const el = view.querySelector('[data-companion-settings-panel]');
      const navBtns = [...view.querySelectorAll('[data-settings-section^="companion"]')].map(b => b.dataset.settingsSection);
      const grpLbl = view.querySelector('.snav-group-lbl[data-settings-nav-group="companion"]');
      const prec = view.querySelector('[data-settings-precedence]');
      const filters = view.querySelector('.filter-bar');
      const groups = [...el.querySelectorAll('[data-companion-group]')].map(g => g.dataset.companionGroup);
      const cooldownInput = el.querySelector('[data-config-key="dashboard.companion_agent_cooldown_seconds"] input');
      const capInput = el.querySelector('[data-config-key="dashboard.companion_agent_hourly_cap"] input');
      return {
        subpage: el.dataset.subpage,
        navBtns,
        hasGrpLbl: !!grpLbl,
        machineMode: view.classList.contains('account-active'),
        precHidden: !prec || prec.hidden || getComputedStyle(prec).display === 'none',
        filtersHidden: !filters || filters.hidden || getComputedStyle(filters).display === 'none',
        groups,
        cooldownDisabled: cooldownInput?.disabled,
        capDisabled: capInput?.disabled,
        overflow: sc.scrollWidth > sc.clientWidth + 1
      };
    });
    assert.equal(generalState.subpage, 'companion');
    assert.deepEqual(generalState.navBtns, ['companion', 'companion_avatars', 'companion_soul']);
    assert.equal(generalState.hasGrpLbl, true, 'Companion left-rail group label renders');
    assert.equal(generalState.machineMode, true, 'Companion General uses machine-wide chrome');
    assert.equal(generalState.precHidden, true, 'top scope precedence bar hidden on Companion General');
    assert.equal(generalState.filtersHidden, true, 'top filter bar hidden on Companion General');
    assert.ok(generalState.groups.includes('core'), 'core group renders on Companion General');
    assert.equal(generalState.cooldownDisabled, true, 'cooldown gated when director=rules');
    assert.equal(generalState.capDisabled, true, 'hourly cap gated when director=rules');
    assert.equal(generalState.overflow, false, 'zero horizontal overflow on Companion General');
    await shot(page, 'companion-settings-dashboard');

    // Switch director to "agent" -> cooldown & hourly cap unlock -> write integer 45.
    const directorRow = panel.locator('[data-config-key="dashboard.companion_director"]');
    await directorRow.locator('.seg button').nth(1).click();
    await directorRow.locator('button[type="submit"]').click();
    await page.waitForTimeout(250);
    const cooldownRow = panel.locator('[data-config-key="dashboard.companion_agent_cooldown_seconds"]');
    await cooldownRow.locator('input[type="number"]').waitFor();
    assert.equal(await cooldownRow.locator('input[type="number"]').isDisabled(), false, 'cooldown enabled under agent director');
    await cooldownRow.locator('input[type="number"]').fill('45');
    await cooldownRow.locator('button[type="submit"]').click();
    await page.waitForTimeout(250);
    assert.ok(writes.some(w => w.scope === 'global' && w.key === 'dashboard.companion_agent_cooldown_seconds' && w.value === 45),
      'cooldown integer write recorded: ' + JSON.stringify(writes));

    // Toggle companion_enabled OFF -> disabled-but-editable banner appears on General.
    const enabledRow = panel.locator('[data-config-key="dashboard.companion_enabled"]');
    await enabledRow.locator('button[role="switch"]').click();
    await enabledRow.locator('button[type="submit"]').click();
    await panel.locator('[data-companion-disabled-banner]').waitFor();
    assert.equal(await panel.locator('[data-companion-status-pill]').getAttribute('data-companion-status-pill'), 'off');

    // Switch to Avatars & Packs sub-page -> VRM hero, persona, no 2D wardrobe, dropzone & sources remain editable while disabled.
    await sframe.locator('[data-settings-section="companion_avatars"]').click();
    await panel.locator('[data-companion-avatar-hero][data-active-renderer="vrm"]').waitFor();
    const avatarState = await sframe.locator('[data-settings-view]').evaluate(view => {
      const sc = document.querySelector('.scontent') || document.documentElement;
      const el = view.querySelector('[data-companion-settings-panel]');
      const groups = [...el.querySelectorAll('[data-companion-group]')].map(g => g.dataset.companionGroup);
      const personaText = el.querySelector('.cs-avatar-persona')?.textContent || '';
      return {
        subpage: el.dataset.subpage,
        machineMode: view.classList.contains('account-active'),
        groups,
        personaText,
        wardrobeCount: el.querySelectorAll('[data-companion-wardrobe-grid]').length,
        overflow: sc.scrollWidth > sc.clientWidth + 1
      };
    });
    assert.equal(avatarState.subpage, 'companion_avatars');
    assert.equal(avatarState.machineMode, true, 'Avatars & Packs stays in machine-wide chrome');
    assert.deepEqual(avatarState.groups, ['avatar', 'sources', 'advanced']);
    assert.equal(avatarState.wardrobeCount, 0, 'legacy 2D wardrobe grid is retired');
    assert.match(avatarState.personaText, /Fixture Fox/);
    assert.match(avatarState.personaText, /short, upbeat lines/);
    assert.equal(avatarState.overflow, false, 'zero horizontal overflow on Avatars & Packs');
    assert.equal(await panel.locator('[data-companion-vrm-choose]').isDisabled(), false, 'VRM upload stays editable when disabled');
    assert.equal(await panel.locator('[data-companion-source-input]').isDisabled(), false, 'Pack Sources stays editable when disabled');

    // Switch to Soul & Memory sub-page -> verify 4 tabs, consolidated companion_soul_dir, scrubber approval flow, and left-rail .cnt badge.
    await sframe.locator('[data-settings-section="companion_soul"]').click();
    await panel.locator('[data-companion-soul-editor="profile.md"]').waitFor();
    assert.equal(await panel.locator('[data-config-key="dashboard.companion_soul_dir"]').count(), 0, 'companion_soul_dir hidden outside Sync & Backup');
    await panel.locator('[data-companion-soul-editor="profile.md"]').fill('Contact dev@corp.example for weekly recap');
    await panel.locator('[data-companion-soul-save="profile.md"]').click();
    await panel.locator('[data-companion-memory-feedback="warn"]').waitFor();
    await page.waitForTimeout(150);
    assert.equal(await sframe.locator('[data-settings-section="companion_soul"] .cnt').textContent(), '1', 'left-rail companion_soul .cnt shows pending approval count');
    await panel.locator('[data-companion-memory-tab="approvals"]').click();
    await panel.locator('[data-companion-pending-list]').waitFor();
    await panel.locator('[data-companion-pending-editor]').first().fill('Prefers concise weekly recaps.');
    await panel.locator('[data-companion-pending-approve]').first().click();
    await panel.locator('[data-companion-memory-feedback="ok"]').waitFor();
    await page.waitForTimeout(150);
    assert.equal(await sframe.locator('[data-settings-section="companion_soul"] .cnt').textContent(), '', 'left-rail companion_soul .cnt clears once approved');
    await panel.locator('[data-companion-memory-tab="episodes"]').click();
    await panel.locator('[data-companion-episodes-search]').waitFor();
    await panel.locator('[data-companion-memory-tab="sync"]').click();
    await panel.locator('[data-config-key="dashboard.companion_soul_dir"]').waitFor();
    await panel.locator('[data-companion-soul-export]').waitFor();
    const soulOverflow = await panel.evaluate(() => {
      const sc = document.querySelector('.scontent') || document.documentElement;
      return sc.scrollWidth > sc.clientWidth + 1;
    });
    assert.equal(soulOverflow, false, 'zero horizontal overflow on Soul & Memory');

    // Switch back to Companion General and re-enable companion.
    await sframe.locator('[data-settings-section="companion"]').click();
    const enabledRow2 = panel.locator('[data-config-key="dashboard.companion_enabled"]');
    await enabledRow2.locator('button[role="switch"]').click();
    await enabledRow2.locator('button[type="submit"]').click();
    await panel.locator('[data-companion-status-pill="on"]').waitFor();

    // Close Dashboard Settings via close button.
    await sframe.locator('[data-settings-close]').click();
    await page.locator('#workflow-settings').waitFor({ state: 'hidden' });

    // Open Settings from a non-global scope (project) directly at ?section=companion -> controls stay editable and write to global scope!
    const writesBeforeNonGlobal = writes.length;
    await page.goto(base + '/settings?scope=project&section=companion');
    await settingsDialog.waitFor();
    const sessFrame = page.frameLocator('#workflow-settings[open] > iframe');
    const standaloneView = sessFrame.locator('[data-settings-view]');
    await standaloneView.waitFor();
    await sessFrame.locator('[data-companion-settings-panel]').waitFor();
    assert.equal(await standaloneView.evaluate(el => el.classList.contains('account-active')), true, 'non-global scope URL hides scope/filter bar on Companion');
    const sessDirectorRow = sessFrame.locator('[data-config-key="dashboard.companion_director"]');
    assert.equal(await sessDirectorRow.locator('.seg button').nth(0).isDisabled(), false, 'Companion controls stay editable when opened from project scope');
    await sessDirectorRow.locator('.seg button').nth(0).click();
    await sessDirectorRow.locator('button[type="submit"]').click();
    await page.waitForTimeout(250);
    assert.ok(writes.slice(writesBeforeNonGlobal).some(w => w.scope === 'global' && w.target === '' && w.key === 'dashboard.companion_director' && w.value === 'rules'),
      'Companion save from project scope writes to global scope: ' + JSON.stringify(writes.slice(writesBeforeNonGlobal)));
    await sessFrame.locator('[data-settings-section="companion_avatars"]').click();
    await sessFrame.locator('[data-companion-vrm-choose]').waitFor();
    assert.equal(await sessFrame.locator('[data-companion-vrm-choose]').isDisabled(), false, 'Avatars & Packs stays editable from project scope');
    await sessFrame.locator('[data-settings-section="companion_soul"]').click();
    await sessFrame.locator('[data-companion-soul-editor="persona.md"]').waitFor();
    assert.equal(await sessFrame.locator('[data-companion-soul-editor="persona.md"]').isEditable(), true, 'Soul & Memory stays editable from project scope');

    // Return to live session to verify quick-menu -> settings handoff and directed quip.
    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();

    // Re-ensure companion stage is visible, then open quick menu and verify "Companion settings" opens Dashboard Settings.
    await page.evaluate(() => {
      document.dispatchEvent(new CustomEvent('ws-companion-config', {
        detail: { enabled: true, director: 'rules', pack: 'studio-vrm', preset: '' }
      }));
    });
    await page.locator('.ws-companion-hit:not([hidden])').waitFor();
    await page.locator('.ws-companion-character').dispatchEvent('contextmenu', { bubbles: true, cancelable: true });
    const qmenu = page.locator('.ws-companion-menu:not([hidden])');
    await qmenu.waitFor();
    await qmenu.getByRole('button', { name: /settings|설정/i }).click();
    await settingsDialog.waitFor();
    await sframe.locator('[data-companion-settings-panel]').waitFor();
    assert.equal(await page.locator('dialog.ws-companion-settings').count(), 0, 'quick menu never opens legacy modal');
    await sframe.locator('[data-settings-close]').click();
    await page.locator('#workflow-settings').waitFor({ state: 'hidden' });
    await page.mouse.move(5, 5);

    // A directed command for another session is ignored; one for the shown
    // session plays its quip as text that never takes the pointer.
    const send = command => page.evaluate(detail => document.dispatchEvent(new CustomEvent('ws-companion-command', { detail })), command);
    await send({ sessionId: 'some-other-session', quip: 'not for this window', ttl_ms: 3000 });
    await page.waitForTimeout(200);
    assert.equal(await page.locator('.ws-companion-quip:not([hidden])').count(), 0, 'other-session command ignored');
    const quipText = '<b>Nice</b> commit — on to the next one';
    await send({ sessionId: 'livesession', expression: 'happy', fx: 'sparkle', gesture: 'no-such-gesture', quip: quipText, ttl_ms: 2500 });
    const quip = page.locator('.ws-companion-quip:not([hidden])');
    await quip.waitFor();
    await page.waitForTimeout(300);
    const bubble = await page.evaluate(() => {
      const q = document.querySelector('.ws-companion-quip');
      const b = q.getBoundingClientRect();
      const under = document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2);
      return { text: q.textContent, children: q.children.length, pointer: getComputedStyle(q).pointerEvents,
        blocks: !!under && q.contains(under), scenario: document.querySelector('.ws-companion').dataset.scenario };
    });
    assert.equal(bubble.text, quipText, 'quip rendered as text');
    assert.equal(bubble.children, 0, 'no markup from the quip');
    assert.equal(bubble.pointer, 'none');
    assert.equal(bubble.blocks, false, 'the quip never takes the pointer');
    assert.equal(bubble.scenario, 'directed');
    await shot(page, 'companion-directed-quip');
    await page.waitForFunction(() => !document.querySelector('.ws-companion-quip:not([hidden])'), null, { timeout: 5000 });
    assert.equal(await page.evaluate(() => document.querySelector('.ws-companion').dataset.scenario), '', 'rules engine resumes after the TTL');

    assert.deepEqual(errors, [], 'no page errors');
    console.log('companion settings browser: ok', JSON.stringify({ writes: writes.length }));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
