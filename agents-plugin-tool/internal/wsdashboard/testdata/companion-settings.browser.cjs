// Run by TestCompanionSettingsBrowser with real pages and disposable stores.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { brainReadsBackOnly } = require('./companion-choice-views.browser.cjs');
const [base, shots] = process.argv.slice(2);

const persona = { name: 'Fixture Fox', voice: 'Speaks in short, upbeat lines.\nNever uses more than one exclamation mark.', quipLanguage: 'en' };

// The fixture daemon has no harness registry behind /api/companion/agents (the
// MCP server installs one); a fixed readback lets the Brain and Body tier rows draw.
const agentsReadback = {
  body: { configured: 'ws-pin-saved', harness: 'codex', tier: 'large', model: 'saved-model', effort: 'max', available: true },
  work: { configured: 'ws-pin-saved', harness: 'codex', tier: 'large', model: 'saved-model', effort: 'max', available: true },
  options: [
    { value: 'auto', kind: 'auto' },
    { value: 'claude.small', kind: 'harness', harness: 'claude', tier: 'small', model: 'claude-small', effort: 'low' },
    { value: 'ws-pin-hidden', kind: 'tier', harness: 'codex', tier: 'large', model: 'hidden-model', effort: 'high' },
    { value: 'ws-pin-saved', kind: 'tier', harness: 'codex', tier: 'large', model: 'saved-model', effort: 'max' }
  ]
};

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
      if (url.pathname === '/api/companion/agents') return route.fulfill({ json: { resolved_agents: agentsReadback } });
      // Nor a tracker store or a Brain host; idle answers keep the console clean.
      if (url.pathname === '/tracker/stores') return route.fulfill({ json: { rev: 1, stores: [] } });
      if (url.pathname === '/api/companion/brain') return route.fulfill({ json: { replyId: '', ready: false } });
      if (url.pathname === '/support/choices') return route.fulfill({ json: { harnesses: [] } });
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
    const consoleErrors = [];
    page.on('console', m => { if (m.type() === 'error') consoleErrors.push(m.text()); });
    const failedUrls = [];
    page.on('response', r => { if (r.status() >= 400) failedUrls.push(r.status() + ' ' + r.url()); });
    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('.ws-companion-hit:not([hidden])').waitFor();
    await page.waitForTimeout(400);
    assert.ok(await page.evaluate(() => document.documentElement.hasAttribute('data-sysopen')), 'the local shell may write settings');

    // The gear dock sits at the bottom-left of the VRM slot and the resize grip at bottom-right; gear appears on dock hover.
    // The docked body is the messenger trigger, so neither a dock chat button nor the narrow entry shows.
    const gear = page.locator('.ws-companion-gear:not(.ws-companion-remote)');
    const restPlacement = await page.evaluate(() => {
      const entry = document.getElementById('companion-narrow-entry');
      const dock = document.querySelector('.ws-companion-dock');
      return {
        chatBtn: !!document.getElementById('companion-chat-btn'),
        dockKids: Array.from(dock.children).map(el => el.className),
        entryDisplay: entry ? getComputedStyle(entry).display : 'missing',
        bodyLabel: document.querySelector('.ws-companion-character').getAttribute('aria-controls')
      };
    });
    assert.equal(restPlacement.chatBtn, false, 'the dock chat button is gone: ' + JSON.stringify(restPlacement));
    assert.deepEqual(restPlacement.dockKids, ['ws-companion-gear', 'ws-companion-gear ws-companion-remote'], 'the dock holds the corner gear and remote toggle');
    assert.equal(restPlacement.entryDisplay, 'none', 'the narrow entry hides while the docked VRM body is the trigger');
    assert.equal(restPlacement.bodyLabel, 'companion-messenger', 'the docked body controls the messenger');

    const hoverDock = async () => {
      const box = await page.locator('.ws-companion-dock').boundingBox();
      await page.mouse.move(box.x + 12, box.y + box.height * 0.5);
    };
    assert.equal(await gear.evaluate(el => getComputedStyle(el).opacity), '0', 'gear hidden until dock hover');
    await hoverDock();
    await page.waitForFunction(() => Number(getComputedStyle(document.querySelector('.ws-companion-gear:not(.ws-companion-remote)')).opacity) >= 0.45, null, { timeout: 2000 }).catch(async err => {
      const diag = await page.evaluate(() => {
        const dock = document.querySelector('.ws-companion-dock');
        const gearEl = document.querySelector('.ws-companion-gear:not(.ws-companion-remote)');
        const dr = dock?.getBoundingClientRect();
        const gr = gearEl?.getBoundingClientRect();
        const px = dr ? dr.left + 12 : 0, py = dr ? dr.top + dr.height * 0.5 : 0;
        const under = document.elementFromPoint(px, py);
        return {
          dockRect: dr, gearRect: gr,
          gearOpacity: gearEl ? getComputedStyle(gearEl).opacity : null,
          dockHover: dock?.matches(':hover'), gearHover: gearEl?.matches(':hover'),
          fdim: document.documentElement.hasAttribute('data-fdim'),
          under: under ? (under.className || under.tagName) : null,
          dockPe: dock ? getComputedStyle(dock).pointerEvents : null,
          gearPe: gearEl ? getComputedStyle(gearEl).pointerEvents : null,
          hidden: dock?.hidden, gearHidden: gearEl?.hidden,
        };
      });
      throw new Error(`gear hover timeout: ${err.message}; diag=${JSON.stringify(diag)}; failedUrls=${JSON.stringify(failedUrls)}`);
    });
    await page.waitForTimeout(180);
    const placement = await page.evaluate(() => {
      const dock = document.querySelector('.ws-companion-dock').getBoundingClientRect();
      // Throttle knobs of the current window mode; an unused one has no box.
      const knobs = [...document.querySelectorAll('.ws-companion-resize, .ws-companion-crown-resize')]
        .filter(el => el.getClientRects().length).map(el => el.getBoundingClientRect());
      const gearEl = document.querySelector('.ws-companion-gear:not(.ws-companion-remote)').getBoundingClientRect();
      const slot = document.getElementById('rail-companion-slot').getBoundingClientRect();
      const botBar = document.querySelector('.shell-bottom')?.getBoundingClientRect();
      return {
        opacity: Number(getComputedStyle(document.querySelector('.ws-companion-gear:not(.ws-companion-remote)')).opacity),
        knobAboveGear: knobs.length > 0 && knobs.every(knob => knob.bottom <= gearEl.top + 0.5),
        // Flush: the dock's 4px inset, no gap left by the retired chat button.
        gearAtCorner: gearEl.left - slot.left <= 5 && slot.bottom - gearEl.bottom <= 5,
        dockBottomLeft: Math.abs(dock.left - slot.left) < 2 && Math.abs(dock.bottom - slot.bottom) < 2,
        clearOfBotBar: !!botBar && gearEl.bottom <= botBar.top + 0.5
      };
    });
    assert.ok(placement.opacity >= 0.45, 'gear revealed on dock hover: ' + placement.opacity);
    assert.ok(placement.knobAboveGear && placement.gearAtCorner && placement.dockBottomLeft && placement.clearOfBotBar,
      'dock at bottom-left with the gear at the corner and the throttle knob above it: ' + JSON.stringify(placement));
    await shot(page, 'companion-gear-hover');

    // Clicking the gear opens Dashboard Settings on ?section=companion (no legacy floating modal).
    await gear.click();
    assert.equal(await page.locator('dialog.ws-companion-settings').count(), 0, 'retired floating modal must not render');
    const settingsDialog = page.locator('#workflow-settings[open]');
    await settingsDialog.waitFor();
    const sframe = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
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
    assert.deepEqual(generalState.groups, ['core', 'brain', 'body'], 'level, Brain, and Body cards render on Companion General');
    assert.equal(await panel.locator('[data-companion-level-choice="avatar"]').getAttribute('aria-checked'), 'true', 'the fixture starts at the avatar level');
    assert.equal(await panel.locator('[data-config-key="dashboard.companion_enabled"]').count(), 0, 'no row writes the legacy companion_enabled key');
    assert.equal(generalState.cooldownDisabled, true, 'cooldown gated when director=rules');
    assert.equal(generalState.capDisabled, true, 'hourly cap gated when director=rules');
    assert.equal(generalState.overflow, false, 'zero horizontal overflow on Companion General');
    await shot(page, 'companion-settings-dashboard');
    // The Brain choice reads back only (its picker lives in the Messenger);
    // the Body keeps its select at the avatar level.
    const brainRow = await brainReadsBackOnly(panel, { source: /saved-model.*max/i, readback: /codex.*saved-model.*max/ });
    assert.equal(await brainRow.evaluate(el => el.classList.contains('cs-agent-readonly')), true);
    assert.equal(await brainRow.locator('[data-companion-agent-source="work"]').textContent(), 'saved-model · max');
    assert.equal(await panel.locator('[data-companion-agent-role="body"] select').count(), 1, 'the Body select stays');
    assert.equal(await panel.locator('[data-companion-agent-role="body"] option[value="ws-pin-hidden"]').count(), 0, 'unselected pin options stay hidden');
    // The Body's own saved pin stays selected and reads as its binding, never as the generated id.
    const bodySelect = panel.locator('[data-companion-agent-role="body"] select');
    assert.equal(await bodySelect.inputValue(), 'ws-pin-saved', 'the saved pin stays selected on the Body row');
    assert.equal(await panel.locator('[data-companion-agent-role="body"] option[value="ws-pin-saved"]').count(), 1, 'the saved pin is the one pin option kept');
    assert.equal(await bodySelect.locator('option:checked').textContent(), 'saved-model · max');
    assert.doesNotMatch(await bodySelect.locator('option:checked').textContent(), /ws-pin-/);
    // The stage scene rows live on the Scenery page, not on Companion General.
    assert.equal(await panel.locator('[data-config-key="dashboard.companion_stage_scene"]').count(), 0, 'Companion General carries no scene row');
    await sframe.locator('[data-settings-section="scenery"]').click();
    await panel.locator('[data-config-key="dashboard.companion_stage_scene"]').waitFor();
    const sceneRow = panel.locator('[data-config-key="dashboard.companion_stage_scene"]');
    const scene = sceneRow.locator('select');
    assert.equal(await scene.inputValue(), 'ocean');
    assert.deepEqual(await scene.locator('option').allTextContents(),
      ['Off', 'Ocean', 'Waterline', 'Meadow', 'City', 'Clouds', 'Forest', 'Earth']);
    await scene.selectOption('midwater');
    const [sceneSave] = await Promise.all([
      page.waitForResponse(response => new URL(response.url()).pathname === '/api/config/set'),
      sceneRow.locator('button[type="submit"]').click()
    ]);
    assert.equal(sceneSave.ok(), true);
    assert.ok(writes.some(w => w.key === 'dashboard.companion_stage_scene' && w.scope === 'global' && w.value === 'midwater'));
    await sframe.locator('[data-settings-section="companion"]').click();
    await panel.locator('[data-companion-group="core"]').waitFor();

    // Switch director to "agent" -> cooldown & hourly cap unlock -> write integer 45.
    const directorRow = panel.locator('[data-config-key="dashboard.companion_director"]');
    await directorRow.locator('.seg button').nth(1).click();
    await directorRow.locator('button[type="submit"]').click();
    await page.waitForTimeout(250);
    const cooldownRow = panel.locator('[data-config-key="dashboard.companion_agent_cooldown_seconds"]');
    await cooldownRow.locator('input[inputmode="numeric"]').waitFor();
    assert.equal(await cooldownRow.locator('input[inputmode="numeric"]').isDisabled(), false, 'cooldown enabled under agent director');
    await cooldownRow.locator('input[inputmode="numeric"]').fill('45');
    await cooldownRow.locator('button[type="submit"]').click();
    await page.waitForTimeout(250);
    assert.ok(writes.some(w => w.scope === 'global' && w.key === 'dashboard.companion_agent_cooldown_seconds' && w.value === 45),
      'cooldown integer write recorded: ' + JSON.stringify(writes));

    // Pick the off level -> the off banner appears and Brain and Body dim.
    const levelWrites = () => writes.filter(w => w.key === 'dashboard.companion_level').map(w => w.scope + ':' + w.value);
    await panel.locator('[data-companion-level-choice="off"]').click();
    await panel.locator('[data-companion-disabled-banner]').waitFor();
    assert.equal(await panel.locator('[data-companion-status-pill]').getAttribute('data-companion-status-pill'), 'off');
    assert.equal(await panel.locator('[data-companion-group="brain"]').getAttribute('data-dim'), '1', 'off dims Brain');
    assert.equal(await panel.locator('[data-companion-body-controls]').getAttribute('data-dim'), '1', 'off dims the Body controls');
    await shot(page, 'companion-settings-off');

    // The off banner's switch moves to messenger: Brain wakes, Body keeps its
    // crisp header with the avatar-only badge over dimmed controls.
    await panel.locator('[data-companion-disabled-banner] [data-companion-switch-level="messenger"]').click();
    await panel.locator('[data-companion-status-pill="messenger"]').waitFor();
    assert.equal(await panel.locator('[data-companion-disabled-banner]').count(), 0);
    assert.equal(await panel.locator('[data-companion-group="brain"]').getAttribute('data-dim'), null, 'messenger runs the Brain');
    assert.equal(await panel.locator('[data-companion-group="body"]').getAttribute('data-dim'), null, 'the Body header stays crisp');
    assert.equal(await panel.locator('[data-companion-avatar-only="1"]').count(), 1, 'the avatar-only badge shows');
    assert.equal(await panel.locator('[data-companion-body-controls]').getAttribute('data-dim'), '1', 'messenger dims the Body controls');
    assert.equal(await panel.locator('[data-companion-group="body"] [data-companion-switch-level="avatar"]').count(), 1, 'the Body card offers the 1-click switch');
    assert.equal(await bodySelect.evaluate(node => !!node.closest('[inert]')), true);
    await shot(page, 'companion-settings-messenger');
    assert.deepEqual(levelWrites(), ['global:off', 'global:messenger']);

    // Switch to Avatars & Packs sub-page at the messenger level -> the callout sits above the dimmed pack grid.
    await sframe.locator('[data-settings-section="companion_avatars"]').click();
    await panel.locator('[data-companion-avatar-hero][data-active-renderer="vrm"]').waitFor();
    await panel.locator('[data-companion-avatar-callout]').waitFor();
    const dimmedAvatars = await panel.evaluate(el => [...el.querySelectorAll('[data-companion-group]')].map(g => g.dataset.dim + ':' + g.hasAttribute('inert')));
    assert.ok(dimmedAvatars.length > 0 && dimmedAvatars.every(v => v === '1:true'), 'messenger dims and disables every avatars card: ' + dimmedAvatars);
    assert.equal(await panel.locator('[data-companion-vrm-choose]').isDisabled(), true, 'the VRM upload is out of reach below the avatar level');
    await shot(page, 'companion-settings-avatars-messenger');
    // The callout's 1-click switch moves to the avatar level and wakes the grid.
    await panel.locator('[data-companion-avatar-callout] [data-companion-switch-level="avatar"]').click();
    await panel.locator('[data-companion-avatar-callout]').waitFor({ state: 'detached' });
    assert.deepEqual(levelWrites(), ['global:off', 'global:messenger', 'global:avatar']);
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
    assert.equal(await panel.locator('[data-companion-vrm-choose]').isDisabled(), false, 'VRM upload is editable at the avatar level');
    assert.equal(await panel.locator('[data-companion-source-input]').isDisabled(), false, 'Pack Sources is editable at the avatar level');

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

    // Switch back to Companion General: the avatar level runs every card.
    await sframe.locator('[data-settings-section="companion"]').click();
    await panel.locator('[data-companion-status-pill="avatar"]').waitFor();
    assert.equal(await panel.locator('[data-companion-body-controls]').getAttribute('data-dim'), null, 'avatar wakes the Body controls');
    assert.equal(await panel.locator('[data-companion-avatar-only="0"]').count(), 1);
    await shot(page, 'companion-settings-avatar');
    assert.equal(writes.some(w => w.key === 'dashboard.companion_enabled'), false, 'no UI wrote the legacy companion_enabled key');

    // Close Dashboard Settings via close button.
    await sframe.locator('[data-settings-close]').click();
    await page.locator('#workflow-settings').waitFor({ state: 'hidden' });

    // Open Settings from a non-global scope (project) directly at ?section=companion -> controls stay editable and write to global scope!
    const writesBeforeNonGlobal = writes.length;
    const wsTarget = await page.locator('.rail .wsbar [data-scope-entry="project"]').first().getAttribute('data-settings-target');
    assert.ok(wsTarget, 'rail exposes a workspace settings target');
    await page.goto(base + '/settings?scope=project&target=' + encodeURIComponent(wsTarget) + '&section=companion');
    await settingsDialog.waitFor();
    const sessFrame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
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
    assert.deepEqual(failedUrls, [], 'no failed requests');
    assert.deepEqual(consoleErrors, [], 'no console errors');
    console.log('companion settings browser: ok', JSON.stringify({ writes: writes.length }));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
