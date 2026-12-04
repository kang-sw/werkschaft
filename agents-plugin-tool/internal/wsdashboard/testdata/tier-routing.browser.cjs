// Run by TestTierRoutingUIBrowser against the production settings backend:
// the graph view, previews, and saves are the daemon's own. The new-session
// popover's /support/choices and /agents routes are answered here (no runner
// is part of the fixture); its named tiers are the bundles the daemon's
// graph view lists, resolved as the daemon reports them.
// argv: <login link> <shots dir|"">
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login, shots, projectPath, project2Path, ws1ID, ws2ID, wt1ID, wt2ID, replyID1] = process.argv.slice(2);
const shot = name => shots ? path.join(shots, name) : undefined;
const SIZES = ['small', 'medium', 'large', 'xlarge'];
// Objects from the page's realm compare by shape only through JSON.
const plain = value => JSON.parse(JSON.stringify(value));

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1800 }, locale: 'en-US', serviceWorkers: 'block' });
    const page = await context.newPage();
    page.setDefaultTimeout(8000);
    const errors = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
    page.on('console', m => { if (m.type() === 'error' && !/Failed to load resource|serviceWorker/.test(m.text())) errors.push('console: ' + m.text()); });
    await page.goto(login);
    await page.waitForURL(url => url.pathname === '/settings' && !url.searchParams.has('login'));
    const theme = v => page.locator(`#gmenu [data-theme-set="${v}"]`).dispatchEvent('click');
    await theme('light');
    const origin = new URL(page.url()).origin;
    const frame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const card = frame.locator('[data-tier-routing]');
    const view = async (scope, harness, leadHarness, opts = {}) => {
      const sc = scope || 'global';
      const qs = new URLSearchParams({ scope: sc, harness: harness || 'claude', lead_harness: leadHarness || '' });
      if (sc === 'project') {
        qs.set('target', opts.target || ws1ID);
        qs.set('worktree', opts.worktree || wt1ID);
      } else if (sc === 'global') {
        qs.set('worktree', opts.worktree || wt1ID);
      }
      return (await page.request.get(`${origin}/api/config/tier-routing?${qs.toString()}`)).json();
    };
    const nodeOf = (v, name) => v.nodes.find(n => n.name === name);
    const routeOf = (v, name, size) => nodeOf(v, name).routes.find(r => r.size === size);
    const traceOf = (v, name, size) => routeOf(v, name, size).trace;
    const settle = ms => page.waitForTimeout(ms || 250);
    async function openSettings() {
      await frame.locator('[data-settings-section=tier_routing]').click();
      await card.locator('.node').first().waitFor();
      await settle(400);
    }
    const badge = () => card.locator('.scope-badge').first().getAttribute('data-state');
    async function setScope(scope) {
      const current = card.locator('[data-tier-inspector]');
      if (await current.count()) await current.locator('.close').click();
      await frame.locator(`[data-settings-precedence] [data-settings-scope=${scope}]`).click();
      if (scope === 'global' || scope === 'project') {
        await card.locator(`[data-tier-scope-ident=${scope}]`).waitFor();
        await card.locator('.node').first().waitFor();
      }
      await settle(300);
    }
    // drag moves the pointer from a source's centre to a target's centre in
    // small steps, as a person would; the 5px threshold is crossed at once.
    async function drag(from, to, opts = {}) {
      // A floating inspector can cover a different source after scroll flips it.
      const current = card.locator('[data-tier-inspector]');
      if (await current.count()) await current.locator('.close').click();
      // Centre the span between both endpoints in the settings scroller, out
      // from under its sticky header, so both can be reached by the mouse.
      await from.evaluate((el, toHandle) => {
        const box = el.closest('.scontent');
        const a = el.getBoundingClientRect(), b = toHandle.getBoundingClientRect(), c = box.getBoundingClientRect();
        box.scrollTop += (a.top + b.bottom) / 2 - (c.top + c.height / 2);
      }, await to.elementHandle());
      await settle(120);
      const a = await from.boundingBox(), b = await to.boundingBox();
      assert.ok(a && b, 'drag endpoints are on screen');
      await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
      await page.mouse.down();
      await page.mouse.move(a.x + a.width / 2 + 9, a.y + a.height / 2 + 9, { steps: 3 });
      await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 14 });
      if (opts.hold) await opts.hold();
      if (opts.cancel) { await page.keyboard.press('Escape'); await page.mouse.up(); return; }
      await page.mouse.up();
      await settle(300);
    }
    async function openEditor(selector) {
      const current = card.locator('[data-tier-inspector]');
      if (await current.count()) await current.locator('.close').click();
      await card.locator(selector).click();
    }
    const toast = () => card.locator('.toast.on');
    const dirtyOn = () => card.locator('.dock .dirty.on');
    async function save() {
      const wrote = page.waitForResponse(r => /\/api\/config\/(set|reset)$/.test(new URL(r.url()).pathname));
      const reread = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/tier-routing' && r.request().method() === 'GET');
      await card.locator('.dock .tr-save').click();
      const res = await wrote;
      assert.equal(res.status(), 200, await res.text());
      await reread;
      await settle(300);
    }

    const matrix = card.locator('[data-bundle-matrix=global]');
    const panel = card.locator('[data-tier-inspector]');
    const bundle = name => matrix.locator('[data-bundle="' + name + '"]');
    const matrixRow = name => matrix.locator('tbody tr:has([data-bundle="' + name + '"])');
    const slot = size => panel.locator('[data-bundle-slot="' + size + '"]');
    const closePanel = () => panel.locator('.close').click();
    async function captureComparison(name) {
      if (!shots) return;
      const dialog = page.locator('#workflow-settings');
      const height = await dialog.evaluate(el => {
        const previous = el.style.height;
        el.style.height = 'calc(100% - 32px)';
        return previous;
      });
      const scrollTop = await card.evaluate(el => el.closest('.scontent').scrollTop);
      try {
        await card.evaluate(el => el.scrollIntoView({ block: 'start' }));
        await card.screenshot({ path: shot(name) });
      } finally {
        await dialog.evaluate((el, previous) => { el.style.height = previous; }, height);
        await card.evaluate((el, previous) => { el.closest('.scontent').scrollTop = previous; }, scrollTop);
      }
    }
    await page.route('**/support/choices', route => route.fulfill({ json: { harnesses: [
      { harness: 'claude', available: true, models: [{ id: 'haiku' }, { id: 'claude-sonnet-4-6' }, { id: 'opus' }], efforts: ['low', 'medium', 'high', 'max'] },
      { harness: 'codex', available: true, models: [{ id: 'gpt-5.6-luna' }], efforts: ['medium'] }
    ] } }));
    await openSettings();
    const roleHelp = card.locator('.node.kind-role').first();
    const roleTip = card.locator('.playbook-tip');
    await roleHelp.hover();
    await roleTip.waitFor({state: 'visible'});
    const geometry = await roleHelp.evaluate(el => {
      const tip = el.closest('.tr-card').querySelector('.playbook-tip');
      const r = el.getBoundingClientRect(), t = tip.getBoundingClientRect();
      return {left: t.left, anchorLeft: r.left, top: t.top, bottom: t.bottom,
        anchorTop: r.top, anchorBottom: r.bottom, pointerEvents: getComputedStyle(tip).pointerEvents};
    });
    assert.ok(Math.abs(geometry.left - geometry.anchorLeft - 8) < 1);
    assert.ok(Math.abs(geometry.top - geometry.anchorBottom - 8) < 1 ||
      Math.abs(geometry.anchorTop - geometry.bottom - 8) < 1);
    assert.equal(geometry.pointerEvents, 'none');
    const helpText = await roleTip.locator('p').textContent();
    assert.ok(helpText.trim());
    await roleHelp.locator('[data-port]').first().hover();
    assert.equal(await roleTip.isVisible(), false);
    await roleHelp.click();
    assert.equal(await roleTip.isVisible(), false);
    assert.equal(await card.locator('aside.insp .playbook-description').textContent(), helpText);
    assert.equal(await card.locator('aside.insp').evaluate(el => el.children[1].className), 'playbook-description');
    await closePanel();
    for (const name of ['caller', 'lead']) {
      assert.equal(await card.locator('[data-node="' + name + '"]').count(), 1);
      assert.equal(await matrix.locator('[data-bundle="' + name + '-bundle"]').count(), 1);
    }
    assert.deepEqual(await matrix.locator('thead th').allTextContents(), ['Bundle', 'S', 'M', 'L', 'XL', 'Refs']);
    assert.match(await matrixRow('cost-saver').locator('.is-sink').textContent(), /caller/i);
    assert.equal(await matrixRow('opus-max').locator('td[colspan="4"]').count(), 1);
    await captureComparison('global-matrix.png');
    await bundle('cost-saver').click();
    assert.deepEqual(await panel.locator('[data-bundle-slot]').evaluateAll(rows => rows.map(row => row.dataset.bundleSlot)), SIZES);
    assert.equal(await panel.locator('.bm-preview-cell').count(), 4);
    assert.equal(await panel.locator('.bm-preview-cell .is-sink').textContent(), 'caller.large');
    assert.match(traceOf(await view('global'), 'budget-review', 'large'), /claude\.large \[caller_sink\]/);
    await captureComparison('global-multi-editor.png');
    await closePanel();
    await bundle('opus-max').click();
    assert.equal(await slot('*').locator('.tr-bundle-model').inputValue(), 'opus');
    await captureComparison('global-legacy-editor.png');
    await closePanel();
    await matrix.locator('.addb').click();
    assert.equal(await panel.locator('[data-bundle-slot]').count(), 4);
    assert.equal(await panel.locator('[data-bundle-slot] .is-sink').count(), 4);
    await captureComparison('global-new-editor.png');
    await slot('small').getByRole('button', { name: '+ Assign', exact: true }).click();
    const newHarness = slot('small').locator('.tr-bundle-harness');
    assert.equal(await newHarness.locator('option[value=pi-rpc]').count(), 1, 'a new bundle slot offers pi-rpc');
    assert.equal(await newHarness.locator('option[value=pi]').count(), 0, 'a new bundle slot excludes retired pi');
    await closePanel();
    await card.screenshot({ path: shot('global-light.png') });

    // 1. Layout: the cards are one line each and nothing overflows sideways,
    // on desktop and a narrow viewport; retired pi stays hidden.
    for (const [width, height] of [[1440, 1800], [820, 1400], [420, 1400]]) {
      await page.setViewportSize({ width, height });
      await settle(300);
      const metrics = await card.evaluate(el => {
        const content = el.closest('.scontent') || document.documentElement;
        const heights = Array.from(el.querySelectorAll('.node')).filter(n => !n.querySelector('.ovs .ov:nth-child(2)')).map(n => Math.round(n.getBoundingClientRect().height));
        return {
          overflow: content.scrollWidth - content.clientWidth,
          docOverflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          cardOverflow: el.scrollWidth - el.clientWidth,
          max: Math.max(...heights), count: heights.length
        };
      });
      assert.ok(metrics.count > 5, `nodes render: ${JSON.stringify(metrics)}`);
      assert.ok(metrics.max <= 44, `a one-line card is taller than 44px at ${width}: ${JSON.stringify(metrics)}`);
      assert.ok(metrics.overflow <= 1 && metrics.docOverflow <= 1 && metrics.cardOverflow <= 1, `horizontal overflow at ${width}: ${JSON.stringify(metrics)}`);
    }
    await page.setViewportSize({ width: 1440, height: 1800 });
    await settle(300);
    assert.equal(await card.locator('[data-id="h:pi"]').count(), 0, 'retired pi has no terminal');
    assert.equal(await card.locator('[data-tier-caller=pi]').count(), 0, 'retired pi is no caller');
    assert.equal(await card.locator('[data-tier-caller=pi-rpc]').count(), 1, 'pi-rpc stays a caller');
    assert.equal(await card.locator('[data-id="h:pi-rpc"]').count(), 1, 'pi-rpc always appears in the palette');
    assert.equal(await card.locator('[data-node=lead-explore] .tag.mine').textContent(), 'custom group', 'custom L1 group is labelled custom group');
    assert.equal(await card.locator('[data-node=lead-explore] .tag.caller-pill').textContent(), '→ Caller', 'empty custom L1 group shows Caller pill');
    assert.equal(await card.locator('[data-node=review] .tag.caller-pill').count(), 0, 'pointed group omits Caller pill');
    // Role per-size override dropdown uses "Inherit default (*)" and never "Caller (no pointer)".
    await openEditor('[data-node=ticket-reviewer-design]');
    await card.locator('[data-tier-inspector] [data-exception=small] select').first().waitFor();
    const roleExcOpts = await card.locator('[data-tier-inspector] [data-exception=small] select').first().locator('option').evaluateAll(os => os.map(o => ({ v: o.value, t: o.textContent })));
    assert.equal(roleExcOpts[0].v, 'inherit:');
    assert.equal(roleExcOpts[0].t, 'Inherit default (*)');
    assert.equal(roleExcOpts.some(o => o.v === 'none:' || /Caller \(no pointer\)/.test(o.t)), false, 'role per-size dropdown never offers Caller (no pointer)');
    // Empty custom group keeps Caller wording on its * and per-size slots + caller hint.
    await openEditor('[data-node=lead-explore]');
    await card.locator('[data-tier-inspector] .tr-caller-hint').waitFor();
    assert.match(await card.locator('[data-tier-inspector] .prow select').first().locator('option[value="none:"]').textContent(), /Caller \(no pointer\)/);
    assert.equal(await card.locator('[data-tier-inspector] .prow select').first().locator('option[value="harness:pi-rpc"]').count(), 1, 'pi-rpc is offered in pointer-target dropdowns');
    assert.equal(await card.locator('[data-tier-inspector] .prow select').first().locator('option[value="harness:pi"]').count(), 0, 'retired pi is hidden from pointer-target dropdowns');
    assert.equal(await card.locator('[data-tier-inspector] [data-exception=small] select').first().locator('option[value="inherit:"]').textContent(), 'Caller (no pointer)');
    await card.locator('[data-tier-inspector] .close').click();
    console.log('layout: one-line cards, no horizontal overflow at 1440/820/420, pi hidden');

    // 2. Scope model: no per-card scope bar; global shows machine identity + save path and no bare card; project inherits and shows workspace name + project path.
    let v = await view('global');
    assert.equal(await card.locator('.scope-box').count(), 0, 'per-card scope bar is removed');
    assert.equal(await badge(), 'global');
    assert.match(await card.locator('[data-tier-scope-ident=global]').textContent(), /Global/);
    assert.match(await card.locator('[data-tier-save-path]').textContent(), /config\.json$/);
    assert.equal(await card.locator('[data-tier-bare]').count(), 0, 'bare is project-only');
    assert.equal(await card.locator('[data-tier-reset]').getAttribute('data-tier-reset'), 'global');
    assert.equal(await card.locator('.node').count(), v.nodes.length, 'one card per daemon node');
    await setScope('project');
    assert.equal(await card.locator('.scope-box').count(), 0, 'per-card scope bar is removed on project');
    assert.equal(await badge(), 'inherit');
    assert.match(await card.locator('[data-tier-scope-ident=project]').textContent(), /devenv/);
    assert.equal(await card.locator('[data-tier-save-path]').textContent(), projectPath);
    assert.equal(await card.locator('[data-tier-bare]').count(), 1, 'project scope shows the bare card');
    assert.equal(await card.locator('[data-bare]').count(), 4, 'four bare rows');
    assert.match(await card.locator('.prec').textContent(), /devenv.*Global.*Package defaults/s);
    assert.equal(await card.locator('[data-tier-reset=project]').isDisabled(), true, 'nothing to reset while inheriting');
    const pv = await view('project');
    assert.equal(pv.scope, 'project');
    assert.equal(pv.inherits, true);
    assert.equal((await view('global')).project_override, undefined, 'no shadow notice without a project value');
    await card.screenshot({ path: shot('project-inherit-light.png') });
    assert.equal(await matrix.locator('.addb').count(), 0);
    await bundle('cost-saver').click();
    assert.equal(await slot('small').locator('.tr-bundle-model').isDisabled(), true);
    assert.equal(await slot('small').locator('.tr-bundle-harness').isDisabled(), true);
    assert.equal(await panel.locator('.bm-mode, .tr-delete, .bm-slot-action button').count(), 0);
    await captureComparison('project-read-only.png');
    await panel.locator('.bm-jump').click();
    await panel.locator('.bm-mode').waitFor();
    assert.equal(await badge(), 'global');
    const model = slot('small').locator('.tr-bundle-model');
    const options = frame.locator('.scb-pop:visible .scb-opt-id');
    await model.fill('clson46');
    await options.first().waitFor();
    assert.deepEqual(await options.allTextContents(), ['claude-sonnet-4-6']);
    await model.press('ArrowDown');
    await model.press('Enter');
    await dirtyOn().waitFor();
    await save();
    assert.equal((await view('global')).stored.bundles['cost-saver'].slots.small.model, 'claude-sonnet-4-6');
    // Saving clicks outside the floating inspector and dismisses it.
    await bundle('cost-saver').click();
    await slot('small').locator('.bm-slot-action .x').click();
    await panel.locator('.bm-preview-cell').first().locator('.is-sink').waitFor();
    assert.equal(await panel.locator('.bm-preview-cell').first().locator('.is-sink').textContent(), 'caller.small');
    await card.locator('.tr-discard').click();
    await setScope('project');
    console.log('scope: global has no bare card; project inherits and shows it with the precedence chain');

    // 3. Silent copy-on-first-edit: one drag in the inheriting project
    // overrides it, undo returns to inheriting, and the second edit saves.
    const review = card.locator('[data-node=review]');
    await drag(review, card.locator('[data-drop="harness:claude:*"]'));
    assert.equal(await badge(), 'override', 'the first edit overrides silently');
    await dirtyOn().waitFor();
    await card.locator('.tr-undo').click();
    await settle(200);
    assert.equal(await badge(), 'inherit', 'undo of the first edit returns to inheriting');
    assert.equal(await dirtyOn().count(), 0);
    await drag(review, card.locator('[data-drop="harness:claude:*"]'));
    assert.equal(await badge(), 'override');
    await save();
    assert.equal(await badge(), 'override');
    let proj = await view('project');
    assert.ok(!proj.inherits);
    assert.ok(proj.stored);
    assert.match(traceOf(proj, 'review', 'large'), /claude\.\*|claude\.large/);
    assert.match(traceOf(await view('global'), 'review', 'large'), /codex/, 'the global graph is untouched');
    console.log('copy-on-edit: silent override, undo, save wrote the project layer only');

    // 4. Bare rows: inline selector, drag a port onto a size chip, x reset.
    const row = size => card.locator(`[data-bare=${size}]`);
    await row('small').locator('select').selectOption('codex.medium');
    await settle(300);
    await drag(row('large').locator('[data-port]'), card.locator('[data-drop="harness:codex:small"]'));
    assert.equal(await row('large').locator('select').inputValue(), 'codex.small', 'a port drag onto a size chip pins the bare size');
    assert.equal(await row('small').locator('select').inputValue(), 'codex.medium');
    await row('small').locator('button.x').click();
    await settle(200);
    assert.equal(await row('small').locator('select').inputValue(), '', 'x resets a bare row to the caller default');
    await save();
    proj = await view('project');
    assert.deepEqual(proj.bare.filter(b => b.pointer).map(b => [b.size, b.pointer]), [['large', 'codex.small']]);
    await card.screenshot({ path: shot('project-bare-light.png') });
    console.log('bare: inline select, port drag onto a chip, x reset, saved');


    // Explicit dynamic pointers are saved through the real Project backend,
    // with caller and root-lead simulation travelling over both transports.
    const simulationRequests = [];
    const recordSimulation = req => {
      const url = new URL(req.url());
      if (url.pathname === '/api/config/tier-routing') simulationRequests.push({get:url.searchParams.get('lead_harness')});
      if (url.pathname === '/api/config/tier-routing/preview') simulationRequests.push({post:req.postDataJSON()});
    };
    page.on('request', recordSimulation);
    await card.locator('[data-tier-caller=codex]').click();
    await settle(250);
    await card.locator('[data-tier-lead=claude]').click();
    await settle(250);
    assert.equal(await card.locator('[data-id="@caller"] .tsub').textContent(), 'codex.*');
    assert.equal(await card.locator('[data-id="@lead"] .tsub').textContent(), 'claude.*');
    // A defaulted role dragged onto Caller now stores an explicit pointer.
    await drag(card.locator('[data-node=implementer]'), card.locator('[data-id=caller]'));
    await save();
    proj = await view('project', 'codex', 'claude');
    assert.equal(proj.stored.nodes['implementer']['*'], '@caller.*');
    await openEditor('[data-node=implementer]');
    assert.equal(await panel.locator('.prow select').first().inputValue(), 'caller:@caller');
    assert.match(await panel.locator('.tr-explicit-hint').textContent(), /skip project bare/);
    assert.match(await panel.locator('[data-via="@caller"]').first().textContent(), /codex/);
    const defaultTarget = () => panel.locator('.prow select').first();
    await defaultTarget().selectOption('lead:@lead');
    await settle(250);
    await panel.locator('.prow .sizesel').first().selectOption('large');
    await settle(250);
    await panel.locator('[data-exception=small] select').first().selectOption('caller:@caller');
    await settle(250);
    assert.match(await card.locator('[data-node=implementer] .ovs').textContent(), /@caller/);
    assert.match(await panel.locator('[data-via="@lead"]').first().textContent(), /claude/);
    assert.ok(await card.locator('.wire.explicit-lead').count());
    assert.ok(await card.locator('.wire.explicit-caller').count());
    await closePanel();
    for (const kind of ['caller','lead']) for (const size of ['*',...SIZES]) {
      assert.equal(await row('small').locator('option[value="@' + kind + '.' + size + '"]').count(), 1);
    }
    await row('small').locator('select').selectOption('@caller.medium');
    await settle(250);
    await drag(row('large').locator('[data-port]'), card.locator('[data-id="@lead"]'));
    await save();
    proj = await view('project', 'codex', 'claude');
    assert.equal(proj.stored.nodes['implementer']['*'], '@lead.large');
    assert.equal(proj.stored.nodes['implementer'].small, '@caller.*');
    assert.equal(proj.stored.bare.small, '@caller.medium');
    assert.equal(proj.stored.bare.large, '@lead.*');
    assert.match(traceOf(proj, 'implementer', 'large'), /claude.large \[@lead\]/);
    assert.match(traceOf(proj, 'implementer', 'small'), /codex.small \[@caller\]/);
    await drag(card.locator('[data-node=implementer] .ov').first(), card.locator('[data-id="@lead"]'));
    await save();
    proj = await view('project', 'codex', 'claude');
    assert.equal(proj.stored.nodes.implementer.small, '@lead.*', 'exception chip drop preserves its selector');
    assert.equal(proj.stored.nodes.implementer['*'], '@lead.large', 'exception drop leaves default pointer intact');
    assert.ok(simulationRequests.some(x => x.get === 'claude'));
    assert.ok(simulationRequests.some(x => x.post?.lead_harness === 'claude' && x.post.harness === 'codex'));
    page.off('request', recordSimulation);
    await card.locator('[data-tier-lead=""]').click();
    await settle(250);
    await card.locator('[data-tier-caller=claude]').click();
    await settle(250);
    console.log('dynamic: caller/root-lead simulator GET and preview POST, role drops, exceptions, bare pointers, and real project saves passed');

    // 5. Staged reset to global: undoable, committed by Save.
    await card.locator('[data-tier-reset=project]').click();
    await settle(200);
    assert.equal(await badge(), 'inherit', 'reset stages inheriting');
    assert.equal(await dirtyOn().count(), 1, 'the reset is an unsaved draft');
    assert.ok(!(await view('project')).inherits, 'nothing is written before Save');
    await card.locator('.tr-undo').click();
    await settle(200);
    assert.equal(await badge(), 'override', 'undo restores the override');
    await card.locator('[data-tier-reset=project]').click();
    await settle(200);
    await save();
    assert.equal(await badge(), 'inherit');
    proj = await view('project');
    assert.ok(!proj.stored);
    assert.equal(proj.inherits, true);
    console.log('reset: staged, undone, then saved by unsetting the project layer');

    // 6. Global graph: card drops onto a harness card and a size chip, with
    // the cycle refusal and Esc cancellation.
    await setScope('global');
    await drag(card.locator('[data-node=explore]'), card.locator('[data-drop="harness:claude:*"]'));
    await drag(card.locator('[data-node=review]'), card.locator('[data-drop="harness:claude:medium"]'));
    assert.equal(await badge(), 'global');
    await dirtyOn().waitFor();
    await save();
    v = await view('global');
    assert.match(traceOf(v, 'explore', 'large'), /claude\.large/);
    assert.match(traceOf(v, 'review', 'large'), /claude\.medium/, 'a size chip pins the size');
    // Cycle: g1 onto g2, then g2 onto g1; reserved tier name refusal; initial target select.
    await openEditor('.tr-add-group');
    await card.locator('.grp-form input').fill('small');
    await card.locator('.grp-form input').press('Enter');
    await card.locator('.grp-form .grp-err').waitFor();
    assert.match(await card.locator('.grp-form .grp-err').textContent(), /reserved/i);
    await card.locator('.grp-form input').fill('grp-codex');
    await card.locator('.grp-form .grp-target').selectOption('codex.*');
    await card.locator('.grp-form input').press('Enter');
    await settle(300);
    assert.equal(await card.locator('[data-node=grp-codex] .tag.caller-pill').count(), 0);
    for (const name of ['grp-a', 'grp-b']) {
      await openEditor('.tr-add-group');
      await card.locator('.grp-form input').fill(name);
      await card.locator('.grp-form input').press('Enter');
      await settle(300);
    }
    await drag(card.locator('[data-node=grp-a]'), card.locator('[data-drop="node:grp-b"]'));
    assert.equal(await card.locator('[data-node=grp-a] .port').count() >= 1, true);
    await drag(card.locator('[data-node=grp-b]'), card.locator('[data-drop="node:grp-a"]'));
    await toast().waitFor();
    assert.match(await toast().textContent(), /cycle/i, 'a cycle drop is refused with the reason');
    await settle(2800);
    // Esc cancels a drag in flight: nothing changes.
    const before = await card.locator('.dock .dirty .dinfo').textContent();
    await drag(card.locator('[data-node=grp-b]'), card.locator('[data-drop="harness:codex:*"]'), { cancel: true });
    await settle(250);
    assert.equal(await card.locator('.dock .dirty .dinfo').textContent(), before, 'Esc cancels the drag');
    await card.locator('.tr-discard').click();
    await settle(250);
    console.log('drag: harness card and size chip drops, cycle refused with a toast, Esc cancels');

    // 6b. A save in one scope refreshes the other scope's inherited base: the
    // Project view reads the global graph saved above without a reload.
    await setScope('project');
    assert.equal(await badge(), 'inherit');
    await openEditor('[data-node=explore]');
    await card.locator('[data-tier-inspector] .tlines').waitFor();
    const inherited = await card.locator('[data-tier-inspector] .tlines').textContent();
    assert.match(inherited, /claude/, 'the project view inherits the global graph just saved');
    assert.doesNotMatch(inherited, /codex/, 'no stale pre-save base in the project view');
    assert.match(traceOf(await view('project'), 'explore', 'large'), /claude\.large/);
    await setScope('global');
    console.log('cross-scope: a global save shows in the inheriting project view at once');

    // 7. Every editor/creator floats below its trigger without resizing the
    // graph. Coordinates are measured within the Settings iframe viewport.
    const insp = card.locator('[data-tier-inspector]');
    await frame.locator('body').evaluate(() => {
      const tracked = [];
      window.__tierListenerTrack = tracked;
      for (const target of [window, document]) {
        const add = target.addEventListener, remove = target.removeEventListener;
        const capture = options => options === true || !!options?.capture;
        target.addEventListener = function(type, fn, options) {
          if (['resize','scroll','pointerdown','keydown','pagehide'].includes(type) &&
              !tracked.some(x => x.target === target && x.type === type && x.fn === fn && x.capture === capture(options))) {
            tracked.push({target,type,fn,capture:capture(options)});
          }
          return add.call(this,type,fn,options);
        };
        target.removeEventListener = function(type, fn, options) {
          const i = tracked.findIndex(x => x.target === target && x.type === type && x.fn === fn && x.capture === capture(options));
          if (i >= 0) tracked.splice(i,1);
          return remove.call(this,type,fn,options);
        };
      }
    });
    const surfaces = ['[data-node=implementer]', '[data-node=review]',
      '[data-node=lead-explore]', '.term[data-bundle=deep-design]', '.tr-add-group', '.addb'];
    async function metrics(selector) {
      return card.evaluate((el, selector) => {
        const r = n => { const b = n.getBoundingClientRect(); return {left:b.left, right:b.right, top:b.top, bottom:b.bottom, width:b.width, height:b.height}; };
        const pop = el.querySelector('[data-tier-inspector]');
        return {anchor:r(el.querySelector(selector)), pop:pop && r(pop),
          stage:r(el.querySelector('.stage-wrap')), canvas:r(el.querySelector('.gscroll')),
          graph:r(el.querySelector('.graph')), vw:innerWidth, vh:innerHeight,
          parent:pop && pop.parentElement === el, position:pop && getComputedStyle(pop).position,
          z:pop && getComputedStyle(pop).zIndex, maxHeight:pop && parseFloat(getComputedStyle(pop).maxHeight)};
      }, selector);
    }
    function near(actual, expected, label) {
      assert.ok(Math.abs(actual - expected) <= 2, label + ': ' + actual + ' vs ' + expected);
    }
    const park = sel => card.locator(sel).evaluate(el => {
      const box = el.closest('.scontent');
      box.scrollTop += el.getBoundingClientRect().top - box.getBoundingClientRect().top - 80;
    });
    for (const width of [1440, 800]) {
      await page.setViewportSize({width, height:1800});
      await settle(250);
      for (const selector of surfaces) {
        if (await insp.count()) await insp.locator('.close').click();
        await card.locator(selector).scrollIntoViewIfNeeded();
        await park(selector);
        await settle(60);
        const before = await metrics(selector);
        await card.locator(selector).click();
        await insp.waitFor();
        await settle(100);
        const m = await metrics(selector);
        near(m.canvas.width, before.canvas.width, width + ' canvas width ' + selector);
        near(m.graph.width, before.graph.width, width + ' graph width ' + selector);
        near(m.stage.width, before.stage.width, width + ' stage width ' + selector);
        near(m.pop.top, m.anchor.bottom + 6, 'below trigger ' + selector + ' ' + JSON.stringify(m));
        near(m.pop.left, Math.max(8, Math.min(m.anchor.left, m.vw - m.pop.width - 8)), 'horizontal clamp');
        assert.equal(m.parent, true, 'popover stays inside card');
        assert.equal(m.position, 'fixed');
        assert.equal(m.z, '3500');
        assert.ok(m.pop.bottom <= m.vh - 7 && m.pop.left >= 7 && m.pop.right <= m.vw - 7);
        if (selector === '.tr-add-group') {
          assert.equal(await card.locator('.tool-bar .grp-form').count(), 0);
          await insp.locator('input').fill('unsubmitted-draft');
          await frame.locator('.scontent').evaluate(el => { el.scrollTop += 12; });
          await settle(60);
          assert.equal(await insp.locator('input').inputValue(), 'unsubmitted-draft', 'scroll patches position only');
          const scrolled = await metrics(selector);
          near(scrolled.pop.top, scrolled.anchor.bottom + 6, 'follows vertical scroll');
          await card.locator('.gscroll').evaluate(el => { el.scrollLeft = el.scrollLeft ? 0 : el.scrollWidth - el.clientWidth; });
          await settle(60);
          const panned = await metrics(selector);
          near(panned.pop.left, Math.max(8, Math.min(panned.anchor.left, panned.vw - panned.pop.width - 8)), 'follows horizontal graph pan');
          assert.equal(await insp.locator('input').inputValue(), 'unsubmitted-draft', 'horizontal pan patches position only');
        }
        await insp.locator('.close').click();
      }
      console.log('floating: full canvas width and below-anchor alignment for six surfaces at ' + width);
    }

    // A real viewport resize leaves only a little room below a tall inspector.
    await frame.locator('.scontent').evaluate(el => { el.scrollTop = 0; });
    await card.locator('[data-node=review]').scrollIntoViewIfNeeded();
    await openEditor('[data-node=review]');
    const tall = await metrics('[data-node=review]');
    await page.setViewportSize({width:800, height:Math.round(tall.anchor.bottom + 120)});
    await settle(200);
    const flipped = await metrics('[data-node=review]');
    near(flipped.pop.bottom, flipped.anchor.top - 6, 'flips directly above');
    assert.ok(flipped.pop.top >= 7 && flipped.pop.bottom <= flipped.vh - 7, 'tall inspector is constrained inside viewport');
    assert.ok(flipped.pop.height <= flipped.maxHeight + 1);
    await insp.locator('.close').click();
    await page.setViewportSize({width:1440, height:1800});

    // Nested menus are fixed siblings of the panel at z-index 4000. Pointer
    // selection and Escape each operate on only one layer.
    await openEditor('.addb');
    await slot('small').getByRole('button', { name: '+ Assign', exact: true }).click();
    await insp.locator('.tr-bundle-model').fill('sonnet');
    const menu = frame.locator('.scb-pop:not([hidden])');
    await menu.locator('.scb-opt').first().waitFor();
    assert.equal(await menu.evaluate(el => getComputedStyle(el).zIndex), '4000');
    await menu.locator('.scb-opt').first().click();
    assert.equal(await insp.count(), 1, 'model suggestion keeps bundle popover open');
    assert.equal(await insp.locator('.tr-bundle-model').inputValue(), 'claude-sonnet-4-6');
    await insp.locator('.tr-bundle-effort').selectOption('high');
    assert.equal(await insp.count(), 1, 'effort selection keeps bundle popover open');
    await insp.locator('.tr-bundle-model').fill('sonnet');
    await menu.waitFor();
    await page.keyboard.press('Escape');
    assert.equal(await menu.count(), 0);
    assert.equal(await insp.count(), 1, 'first Escape closes only combobox');
    await page.keyboard.press('Escape');
    assert.equal(await insp.count(), 0, 'second Escape closes popover');
    assert.equal(await page.locator('#workflow-settings[open]').count(), 1, 'Escape preserves Settings');
    await openEditor('.tr-add-group');
    await card.locator('.title-line').click();
    assert.equal(await insp.count(), 0, 'outside pointer closes creator');
    // Re-acquire a horizontally panned bundle anchor after an async preview.
    // Anchor high: a low one makes the panel flip above.
    await park('.term[data-bundle=deep-design]');
    await openEditor('.term[data-bundle=deep-design]');
    const bundleBefore = await metrics('.term[data-bundle=deep-design]');
    await insp.locator('.tr-bundle-effort').selectOption('max');
    await settle(250);
    const bundleAfter = await metrics('.term[data-bundle=deep-design]');
    near(bundleAfter.pop.top, bundleAfter.anchor.bottom + 6, 'preview anchor reacquired');
    near(bundleAfter.canvas.width, bundleBefore.canvas.width, 'preview preserves canvas');
    await card.screenshot({path:shot('inspector-floating-light.png')});
    console.log('floating: flip, height clamp, nested menus, Escape, outside dismissal and preview anchors');

    await insp.locator('.close').click();
    // Exercise the production Settings chat dock, including the resulting
    // iframe resize. The fixture mounts the regular messenger without a runner.
    await page.evaluate(() => {
      window.WsCompanionMessenger.mount({reflex:false});
      window.WsCompanionMessenger.syncSettings();
    });
    await page.locator('#workflow-settings[data-settings-chat]').waitFor();
    const chatBefore = await metrics('[data-node=review]');
    await openEditor('[data-node=review]');
    await settle(100);
    const chatAfter = await metrics('[data-node=review]');
    near(chatAfter.canvas.width, chatBefore.canvas.width, 'side chat canvas stays full width');
    near(chatAfter.pop.top, chatAfter.anchor.bottom + 6, 'side chat anchor');
    assert.ok(chatAfter.pop.left >= 7 && chatAfter.pop.right <= chatAfter.vw - 7);
    await page.locator('#workflow-settings').screenshot({path:shot('inspector-floating-side-chat-light.png')});
    await theme('dark');
    await page.locator('#workflow-settings').screenshot({path:shot('inspector-floating-side-chat-dark.png')});
    await theme('light');
    await insp.locator('.close').click();
    await page.evaluate(() => window.WsCompanionMessenger.dispose());
    await page.waitForFunction(() => !document.querySelector('#workflow-settings').hasAttribute('data-settings-chat'));
    console.log('floating: Settings side chat alignment, unchanged canvas width, dark/light themes');

    // Remount once under the listener probe, then remove an open inspector
    // through actual Settings navigation. All lifetime and popup hooks leave.
    await frame.locator('[data-settings-section=workflow]').click();
    await openSettings();
    await openEditor('.tr-add-group');
    await frame.locator('[data-settings-section=workflow]').click();
    await settle(80);
    assert.deepEqual(await frame.locator('body').evaluate(() =>
      window.__tierListenerTrack.map(x => x.type + ':' + x.fn.name)), [], 'section unmount releases all Tier Routing global listeners');
    await openSettings();

    // 8. Dark theme: both scopes render without console errors.
    await theme('dark');
    await settle(300);
    await card.screenshot({ path: shot('inspector-floating-dark.png') });
    await setScope('project');
    await card.screenshot({ path: shot('project-dark.png') });
    await setScope('global');
    await theme('light');

    // 8b. Retired pi and the project override. A project value holding stored
    // pi routes loads; the editor never offers pi, keeps the labelled retired
    // option and terminal for what is stored, and a stale pi caller falls back.
    const projectWrite = async (path, value) => {
      const data = { scope: 'project', target: ws1ID, context: { worktree: wt1ID, session: '' }, key: 'agent.tier_routing', selectors: {}, revision: (await view('project')).revision };
      if (value !== undefined) data.value = value;
      const res = await page.request.post(origin + path, { headers: { Origin: origin }, data });
      assert.equal(res.status(), 200, await res.text());
    };
    // Simulate configuration written by an older release before Project
    // bundle creation was forbidden. Use the real backend for all UI saves.
    fs.mkdirSync(path.dirname(projectPath), { recursive: true });
    fs.writeFileSync(projectPath, JSON.stringify({ structured_overrides: { 'agent.tier_routing': {
      nodes: { review: { '*': 'pi.*' }, 'pi-user': { '*': 'pi-bundle' },
        'opus-max': { '*': 'claude.*' }, 'project-budget': { '*': 'cost-saver:*', medium: 'cost-saver:small' },
        dangling: { '*': 'missing-bundle:small' } },
      bundles: { 'pi-bundle': { harness: 'pi', model: 'pi-model' } }
    } } }));
    await page.evaluate(() => localStorage.setItem('ws.settings.tierCaller', 'pi'));
    await page.reload();
    await openSettings();
    assert.equal(await card.locator('[data-tier-caller=pi]').count(), 0, 'a stale pi caller is not offered');
    const shownCaller = (await view('project', 'pi')).harness;
    assert.notEqual(shownCaller, 'pi', 'the daemon resets a retired caller');
    assert.equal(await card.locator(`[data-tier-caller=${shownCaller}]`).getAttribute('aria-pressed'), 'true', 'the shown caller is the daemon-reset one');
    assert.equal(await card.locator('[data-id="h:pi"]').count(), 0, 'global stores no pi route');
    await setScope('project');
    assert.equal(await badge(), 'override');
    assert.equal(await card.locator('[data-id="h:pi"] [data-tier-retired=pi]').count(), 1, 'the stored pi route keeps its retired terminal');
    assert.equal(await card.locator('[data-bundle-matrix=legacy] [data-bundle=pi-bundle]').count(), 1, 'the stored pi bundle loads');
    assert.match(await card.locator('[data-bundle-matrix=legacy]').textContent(), /legacy/i);
    assert.match(await matrixRow('opus-max').locator('.tr-warning').textContent(), /shadow/i);
    assert.match(await card.locator('[data-node=opus-max] .tr-warning').textContent(), /shadow/i);
    await openEditor('[data-node=dangling]');
    assert.match(await panel.locator('.tr-dangling select').first().getAttribute('title'), /missing-bundle/);
    await openEditor('[data-node=project-budget]');
    assert.equal(await panel.locator('[data-exception=medium] select').last().inputValue(), 'small');
    await openEditor('[data-bundle-matrix=legacy] [data-bundle=pi-bundle]');
    const bh = panel.locator('.tr-bundle-harness');
    await bh.waitFor();
    assert.equal(await bh.inputValue(), 'pi');
    assert.equal(await bh.isDisabled(), true);
    assert.match(await bh.locator('option[value=pi]').textContent(), /^pi \(.+\)$/);
    assert.equal(await panel.locator('.tr-delete').isEnabled(), true);
    // A stored pi pointer keeps its labelled retired option; other nodes never get one.
    await openEditor('[data-node=review]');
    const primary = card.locator('[data-tier-inspector] .prow select').first();
    await primary.waitFor();
    assert.equal(await primary.inputValue(), 'harness:pi');
    assert.match(await primary.locator('option[value="harness:pi"]').textContent(), /^pi \(.+\)$/);
    await card.locator('[data-exception=small] select').first().selectOption('harness:claude');
    await settle(300);
    await openEditor('[data-node=explore]');
    await card.locator('[data-tier-inspector] .prow select').first().waitFor();
    assert.equal(await card.locator('[data-tier-inspector] select option[value="harness:pi"]').count(), 0, 'pi is no target for a node that does not store it');
    await save();
    proj = await view('project');
    assert.deepEqual(plain(proj.stored.nodes.review), { '*': 'pi.*', small: 'claude.*' }, 'the pi pointer survives an edit and save');
    assert.deepEqual(plain(proj.stored.bundles['pi-bundle']), { harness: 'pi', model: 'pi-model' }, 'the legacy bundle survives a pointer save');
    assert.deepEqual(plain(proj.stored.nodes['pi-user']), { '*': 'pi-bundle' });
    assert.equal(await card.locator('[data-id="h:pi"] [data-tier-retired=pi]').count(), 1);
    // Rename commits immediately. Global references are rewritten and the
    // loaded Project references remain visible as dangling pointers.
    await setScope('global');
    await openEditor('[data-bundle-matrix=global] [data-bundle=cost-saver]');
    const globalBeforeRename = await view('global');
    const concurrent = plain(globalBeforeRename.stored);
    concurrent.bundles['opus-max'].effort = 'medium';
    const otherWrite = await page.request.post(origin + '/api/config/set', {
      headers: { Origin: origin },
      data: { scope: 'global', key: 'agent.tier_routing', selectors: {}, revision: globalBeforeRename.revision, value: concurrent }
    });
    assert.equal(otherWrite.status(), 200, await otherWrite.text());
    async function renameBudget() {
      await panel.locator('.bm-meta-bar input').fill('budget-mix');
      const reply = page.waitForResponse(r => r.url().endsWith('/api/config/set') && r.request().method() === 'POST');
      await panel.locator('.bm-meta-bar').getByRole('button', { name: 'Rename bundle', exact: true }).click();
      return reply;
    }
    for (let attempt = 0; attempt < 2; attempt++) {
      const refused = await renameBudget();
      assert.equal(refused.status(), 409, await refused.text());
      assert.equal(refused.request().postDataJSON().revision, globalBeforeRename.revision);
      await card.locator('.note[role=alert]').waitFor();
    }
    assert.equal((await view('global')).stored.bundles['opus-max'].effort, 'medium');
    await card.locator('.tr-discard').click();
    await card.locator('.note[role=alert]').waitFor({ state: 'hidden' });
    assert.equal(await panel.count(), 0, 'Discard dismisses the inspector through outside pointerdown');
    await openEditor('[data-bundle-matrix=global] [data-bundle=cost-saver]');
    const renamed = await renameBudget();
    assert.equal(renamed.status(), 200, await renamed.text());
    assert.equal((await view('global')).stored.bundles['opus-max'].effort, 'medium');
    assert.equal((await renamed.json()).project_references_left.length, 2);
    await bundle('budget-mix').waitFor();
    assert.equal((await view('global')).stored.nodes['budget-review']['*'], 'budget-mix:*');
    assert.equal((await view('project')).stored.nodes['project-budget'].medium, 'cost-saver:small');
    // A new bundle never offers pi, even with stored pi routes around.
    await openEditor('.addb');
    await slot('small').getByRole('button', { name: '+ Assign', exact: true }).click();
    const nh = card.locator('.tr-bundle-harness');
    await nh.waitFor();
    assert.equal(await nh.locator('option[value=pi]').count(), 0, 'a new bundle does not offer pi');
    assert.equal(await nh.locator('option[value=pi-rpc]').count(), 1, 'a new bundle offers pi-rpc');
    assert.ok(await nh.locator('option').count() > 1);
    await openEditor('[data-node=explore]');
    console.log('pi: stale caller reset, no pi offered, stored pi route and bundle kept through edit and save');
    await setScope('project');
    await openEditor('[data-node=project-budget]');
    assert.equal(await panel.locator('.tr-dangling').count(), 2);

    // Remove the legacy bundle after its inbound pointer has been removed.
    await openEditor('[data-node=pi-user]');
    await panel.locator('.tr-delete').click();
    await openEditor('[data-bundle-matrix=legacy] [data-bundle=pi-bundle]');
    await panel.locator('.tr-delete').click();
    await save();
    assert.equal(await card.locator('[data-bundle-matrix=legacy]').count(), 0);
    console.log('Project legacy, shadow, dangling, and Global rename cases passed');

    // A stale Project revision names itself and keeps the draft.
    await setScope('global');
    assert.equal(await card.locator('[data-tier-shadowed]').count(), 1, 'the global view notes the project override at once');
    assert.ok((await view('global')).project_override, 'the daemon reports the override');
    await setScope('project');
    // Another writer changes the project value behind the page's revision.
    const elsewhere = plain((await view('project')).stored);
    elsewhere.nodes['other-writer'] = { '*': 'claude.*' };
    await projectWrite('/api/config/set', elsewhere);
    await openEditor('[data-node=explore]');
    await card.locator('[data-exception=medium] select').first().selectOption('harness:codex');
    await settle(300);
    const conflict = page.waitForResponse(r => /\/api\/config\/(set|reset)$/.test(new URL(r.url()).pathname));
    await card.locator('.dock .tr-save').click();
    assert.equal((await conflict).status(), 409, 'a stale revision is refused');
    await card.locator('[role=alert]').first().waitFor();
    const alertText = await card.locator('[role=alert]').first().textContent();
    assert.ok(alertText.trim() && !/^js\./.test(alertText.trim()), `the refusal reads as text: ${alertText}`);
    await dirtyOn().waitFor();
    await card.locator('.tr-discard').click();
    await settle(250);
    await card.locator('[data-tier-reset=project]').click();
    await settle(200);
    await save();
    assert.equal(await badge(), 'inherit');
    await setScope('global');
    assert.equal(await card.locator('[data-tier-shadowed]').count(), 0, 'resetting the project clears the global override note');
    assert.equal((await view('global')).project_override, undefined);
    await page.evaluate(() => localStorage.removeItem('ws.settings.tierCaller'));
    console.log('override: global notes the project value, stale revision refused with text, reset clears it');

    // 9. After a reload the drawn graph matches the daemon's.
    await page.reload();
    await openSettings();
    v = await view('global');
    assert.equal(await card.locator('.node').count(), v.nodes.length);


    // Ordinary caller/lead bundle names remain in the user namespace too.
    // Replace the empty nodes with bundles, then render and save an unrelated edit.
    const named = plain(v.stored);
    for (const name of ['caller', 'lead']) {
      assert.deepEqual(named.nodes[name], {});
      delete named.nodes[name];
      named.bundles[name] = {harness:'claude', model:'sonnet'};
    }
    const namedWrite = await page.request.post(origin + '/api/config/set', {
      headers:{Origin:origin}, data:{scope:'global',key:'agent.tier_routing',selectors:{},revision:v.revision,value:named}
    });
    assert.equal(namedWrite.status(), 200, await namedWrite.text());
    await page.reload();
    await openSettings();
    for (const name of ['caller', 'lead']) assert.equal(await matrix.locator('[data-bundle="' + name + '"]').count(), 1);
    await openEditor('[data-node=review]');
    await panel.locator('[data-exception=xlarge] select').first().selectOption('lead:@lead');
    await settle(250);
    await save();
    v = await view('global');
    for (const name of ['caller', 'lead']) assert.deepEqual(v.stored.bundles[name], {harness:'claude',model:'sonnet'});
    console.log('namespace: ordinary caller/lead nodes and bundles survive real saves');

    // 9b. Builtin read-only view exposes + Group and jumps into Global group creation.
    await frame.locator('[data-settings-precedence] [data-settings-scope=builtin]').click();
    await card.locator('.tr-add-group-ro').waitFor();
    await card.locator('.node').first().waitFor();
    assert.equal(await card.locator('[data-tier-open-scope=global]').count(), 1);
    await openEditor('.tr-add-group-ro');
    await card.locator('.grp-form input').waitFor();
    await card.locator('.node').first().waitFor();
    await card.locator('.grp-form button', { hasText: 'Cancel' }).click();

    // 9c. Unsupported repo/session scopes render read-only banner with zero tier-routing requests and links back to Global/Project.
    const unsupportedReqs = [];
    const trackTierReqs = req => {
      const u = new URL(req.url());
      if (u.pathname.startsWith('/api/config/tier-routing')) unsupportedReqs.push(u.pathname + u.search);
    };
    page.on('request', trackTierReqs);
    await frame.locator('[data-settings-precedence] [data-settings-scope=repo]').click();
    await card.locator('[data-tier-unsupported=repo]').waitFor();
    await settle(250);
    assert.deepEqual(unsupportedReqs, [], 'repo scope issues zero tier-routing API requests');
    assert.equal(await card.locator('[data-tier-unsupported=repo] [data-tier-open-scope=global]').count(), 1);
    assert.equal(await card.locator('[data-tier-unsupported=repo] [data-tier-open-scope=project]').count(), 1);
    await frame.locator('[data-settings-precedence] [data-settings-scope=session]').click();
    await card.locator('[data-tier-unsupported=session]').waitFor();
    await settle(250);
    assert.deepEqual(unsupportedReqs, [], 'session scope issues zero tier-routing API requests');
    page.off('request', trackTierReqs);
    await card.locator('[data-tier-unsupported=session] [data-tier-open-scope=global]').click();
    await card.locator('[data-tier-scope-ident=global]').waitFor();
    await card.locator('.node').first().waitFor();
    console.log('unsupported: repo and session scopes show banner with zero tier-routing requests and working links');

    // 9d. Two-workspace Project isolation & Global worktree context (Decision 2165).
    await setScope('project');
    await drag(card.locator('[data-node=review]'), card.locator('[data-drop="harness:codex:*"]'));
    await save();
    assert.equal(await badge(), 'override');
    // Second workspace remains inheriting with its own save path and name.
    await page.goto(`${origin}/settings?scope=project&target=${encodeURIComponent(ws2ID)}&worktree=${encodeURIComponent(wt2ID)}&section=tier_routing`);
    await card.locator('[data-tier-scope-ident=project]').waitFor();
    await card.locator('.node').first().waitFor();
    assert.equal(await badge(), 'inherit', 'second workspace does not inherit first workspace project override');
    assert.match(await card.locator('[data-tier-scope-ident=project]').textContent(), /second-app/);
    assert.equal(await card.locator('[data-tier-save-path]').textContent(), project2Path);
    // Global with worktree2 sees no shadow; Global with worktree1 sees shadow and sends worktree without target.
    const globalReqs = [];
    const trackGlobal = req => {
      const u = new URL(req.url());
      if (u.pathname === '/api/config/tier-routing') globalReqs.push({ scope: u.searchParams.get('scope'), target: u.searchParams.get('target'), worktree: u.searchParams.get('worktree') });
    };
    page.on('request', trackGlobal);
    await page.goto(`${origin}/settings?scope=global&worktree=${encodeURIComponent(wt2ID)}&section=tier_routing`);
    await card.locator('[data-tier-scope-ident=global]').waitFor();
    await card.locator('.node').first().waitFor();
    assert.equal(await card.locator('[data-tier-shadowed]').count(), 0, 'global with second-app worktree is not shadowed');
    assert.ok(globalReqs.some(r => r.scope === 'global' && r.target === null && r.worktree === wt2ID), 'global carries worktree without target: ' + JSON.stringify(globalReqs));
    await page.goto(`${origin}/settings?scope=global&worktree=${encodeURIComponent(wt1ID)}&section=tier_routing`);
    await card.locator('[data-tier-scope-ident=global]').waitFor();
    await card.locator('.node').first().waitFor();
    assert.equal(await card.locator('[data-tier-shadowed]').count(), 1, 'global with devenv worktree shows workspace-scoped shadow');
    assert.match(await card.locator('[data-tier-shadowed]').textContent(), /devenv/);
    page.off('request', trackGlobal);
    console.log('isolation: two workspaces keep isolated project overrides, paths, and global shadow context');

    // 9e. Legacy-copy notice at project scope across sections: Clear (with cancel + confirm) and Keep.
    const writeLegacy = (p, lang) => {
      fs.mkdirSync(path.dirname(p), { recursive: true });
      fs.writeFileSync(p, JSON.stringify({
        schema_version: 1,
        overrides: { 'workflow.lang': lang },
        legacy_copy: { source: '/legacy/machine-project.json', copied_at: '2026-11-15T12:00:00Z' }
      }));
    };
    writeLegacy(projectPath, 'Korean');
    writeLegacy(project2Path, 'Japanese');
    // Workspace 1: visible on Workflow and Tier Routing; Cancel preserves notice; Confirm clears overrides & notice.
    await page.goto(`${origin}/settings?scope=project&target=${encodeURIComponent(ws1ID)}&worktree=${encodeURIComponent(wt1ID)}&section=workflow`);
    const legacyNotice = frame.locator('[data-settings-legacy-notice]:not([hidden])');
    await legacyNotice.waitFor();
    assert.match(await legacyNotice.textContent(), /\/legacy\/machine-project\.json/);
    assert.match(await legacyNotice.textContent(), /2026-11-15/);
    await frame.locator('[data-settings-section=tier_routing]').click();
    await card.locator('.node').first().waitFor();
    assert.equal(await legacyNotice.isVisible(), true, 'legacy-copy notice renders on Tier Routing section too');
    await legacyNotice.locator('[data-legacy-copy-clear]').click();
    await legacyNotice.locator('[data-legacy-copy-confirm-text]').waitFor();
    await legacyNotice.locator('[data-legacy-copy-clear-cancel]').click();
    assert.equal(await legacyNotice.locator('[data-legacy-copy-confirm-text]').count(), 0, 'Cancel closes confirm box');
    assert.equal(await legacyNotice.isVisible(), true, 'Cancel leaves notice visible');
    await legacyNotice.locator('[data-legacy-copy-clear]').click();
    const clearResp = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/project/clear');
    await legacyNotice.locator('[data-legacy-copy-clear-confirm]').click();
    assert.equal((await clearResp).status(), 200);
    await frame.locator('[data-settings-legacy-notice]').waitFor({ state: 'hidden' });
    const clearedFile = JSON.parse(fs.readFileSync(projectPath, 'utf8'));
    assert.equal(clearedFile.legacy_copy, undefined, 'Clear removes legacy_copy');
    assert.equal(clearedFile.overrides?.['workflow.lang'], undefined, 'Clear wipes project overrides');

    // Workspace 2: Keep preserves overrides and clears legacy_copy marker.
    await page.goto(`${origin}/settings?scope=project&target=${encodeURIComponent(ws2ID)}&worktree=${encodeURIComponent(wt2ID)}&section=workflow`);
    await legacyNotice.waitFor();
    const keepResp = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/project/keep');
    await legacyNotice.locator('[data-legacy-copy-keep]').click();
    assert.equal((await keepResp).status(), 200);
    await frame.locator('[data-settings-legacy-notice]').waitFor({ state: 'hidden' });
    const keptFile = JSON.parse(fs.readFileSync(project2Path, 'utf8'));
    assert.equal(keptFile.legacy_copy, undefined, 'Keep clears legacy_copy marker');
    assert.equal(keptFile.overrides?.['workflow.lang'], 'Japanese', 'Keep preserves existing project overrides');
    console.log('legacy-copy notice: visible across sections, Clear (cancel + confirm) and Keep verified');

    // 10. The new-session picker offers the saved bundles.
    await page.unroute('**/support/choices');
    const tiers = v.bundles.flatMap(b => b.slots
      ? SIZES.filter(size => b.slots[size]).map(size => ({ name: b.name + ':' + size, ...b.slots[size] }))
      : [{ name: b.name, ...b.route }]);
    const MODES = ['auto', 'default', 'acceptEdits', 'plan'];
    const choices = {
      harnesses: [
        { harness: 'claude', lead: true, available: true, models: [{ id: 'claude-opus-4-6' }, { id: 'sonnet-4.6' }], efforts: ['low', 'medium', 'high', 'max'], permission_modes: MODES, permission_levels: ['read-only', 'workdir-write', 'full'] },
        { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5.5' }, { id: 'gpt-5.5-mini' }], efforts: ['low', 'medium', 'high'], permission_modes: ['read-only', 'workspace-write'], permission_levels: ['read-only', 'workdir-write', 'full'] }
      ],
      last: {},
      tiers
    };
    const posts = [];
    await page.route('**/support/choices', route => route.fulfill({ json: choices, headers: { 'Cache-Control': 'no-store' } }));
    await page.route('**/agents/leads**', route => {
      posts.push({ path: new URL(route.request().url()).pathname, body: route.request().postDataJSON() });
      return route.fulfill({ status: 500, body: 'fixture: not starting a session' });
    });
    await page.goto(origin + '/');
    if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
      await page.locator('#railbtn').click();
    }
    await page.locator('#rail .rnew').first().click();
    const pop = page.locator('.rpop:not([hidden])').filter({ has: page.locator('.pmsec') });
    await pop.waitFor();
    const picker = pop.locator('[data-tier-picker]');
    await picker.waitFor();
    await settle(200);
    await picker.click();
    const names = ['', ...tiers.map(t => t.name)];
    assert.deepEqual(await pop.locator('.ns-tier .ns-cb-list li').evaluateAll(os => os.map(o => o.getAttribute('data-val'))), names);
    await page.keyboard.press('Escape');
    const pick = tiers.find(t => t.name === 'deep-design');
    await picker.click();
    await pop.locator(`.ns-tier .ns-cb-list li[data-val="${pick.name}"]`).dispatchEvent('mousedown');
    assert.equal(await pop.locator('[data-harness=claude]').getAttribute('aria-checked'), 'true');
    assert.equal(await pop.locator('[data-model-input]').inputValue(), pick.model);
    await pop.locator('.ns-cta.go').click();
    await settle(600);
    assert.equal(posts.length, 1, JSON.stringify(posts));
    assert.equal(posts[0].body.model, pick.model);
    assert.equal(JSON.stringify(posts[0].body).includes(pick.name), false, 'the launch carries concrete fields, no tier name');
    console.log('picker: saved bundles fill harness/model/effort; launch stays concrete');

    assert.deepEqual(errors, []);
    console.log('tier routing UI cases passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
