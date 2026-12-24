// Compact Companion Brain choice on the composer's harness card
// (dashboard-leads.js composerAdapter + dashboard-lead-hero.js presets).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const {
  extractSlice, makeEnv, SAMPLE_CHOICES, WERK_CHOICES,
  heroParts, pickTarget, pickModel, pickEffort
} = require('./testdata/harness-switch-env.cjs');

const leadsSrc = readAssetSource('wsdashboard', 'dashboard-leads.js');

const BRAIN = {
  id: 'brain-1', lead: true, can_control: true, status: 'idle',
  backend: 'alpha', model: 'alpha-1', effort: 'low', companion_role: 'companion-work'
};
// alpha-2 answers only the high effort; beta-pro carries a provider.
const CHOICES = {
  harnesses: SAMPLE_CHOICES.harnesses.map(h => h.harness !== 'alpha' ? h : Object.assign({}, h, {
    models: h.models.concat([{ id: 'alpha-2', display_name: 'Alpha 2', efforts: ['high'] }])
  }))
};
const OPTIONS = [
  { value: 'auto', kind: 'auto', harness: 'alpha', model: 'alpha-1', effort: 'low' },
  { value: 'alpha.large', kind: 'tier', harness: 'alpha', model: 'alpha-1', effort: 'high' },
  { value: 'brain', kind: 'alias', target: 'beta.large', harness: 'beta', model: 'beta-pro', effort: 'high' }
];
const BRAIN_NO_ROLE = Object.assign({}, BRAIN, { effort: 'high', companion_role: undefined });
const AUTO_WORK = { configured: 'auto', harness: 'alpha', model: 'alpha-1', effort: 'low', available: true };

function setup(opts = {}) {
  const env = makeEnv({
    rid: 'brain-1',
    composer: true,
    compact: opts.compact ?? true,
    supChoices: opts.choices || CHOICES,
    state: opts.state === null ? null : Object.assign({}, BRAIN, opts.state || {})
  });
  const { ctx } = env;
  ctx.composerSync(ctx.lead.st);
  const agentFetches = () => env.fetches.filter(f => f.route === '/api/companion/agents');
  function answerAgents(work = AUTO_WORK, options = OPTIONS) {
    const f = agentFetches().at(-1);
    assert.ok(f, 'agents readback requested');
    f.done(200, { resolved_agents: { work, body: { configured: 'auto' }, options } });
  }
  function open(work) {
    if (!ctx.harnessPopover || ctx.harnessPopover.el.hidden) ctx.harnessPopoverOpen(env.composerTrigger, ctx.composerAdapter);
    if (work !== false && agentFetches().length) answerAgents(work);
    return heroParts({ el: ctx.harnessPopover.el });
  }
  const presetBox = h => h.hero.querySelector('[data-hs-presets="1"]');
  const preset = (h, v) => h.hero.querySelector(`[data-hs-preset="${v}"]`);
  const statusLine = h => h.hero.querySelector('[data-hs-status="1"]');
  const checkedPreset = h => {
    const b = presetBox(h).find(n => n.getAttribute('aria-checked') === 'true');
    return b ? b.getAttribute('data-hs-preset') : null;
  };
  const choicePosts = () => env.posts.filter(p => p.route === '/agents/brain-1/companion-choice');
  const choiceChannels = () => env.channels.filter(c => c.name === 'ws-companion-choice');
  const saved = extra => Object.assign({}, BRAIN, extra);
  return { env, ctx, open, answerAgents, agentFetches, presetBox, preset, statusLine, checkedPreset, choicePosts, choiceChannels, saved };
}

test('ordinary sessions keep /settings and /harness without presets or a readback', () => {
  for (const variant of [{ compact: false }, { state: { companion_role: undefined } }]) {
    const t = setup(variant);
    const h = t.open();
    assert.equal(t.agentFetches().length, 0, 'no Companion readback');
    assert.equal(t.presetBox(h).hidden, true, 'no presets');
    pickEffort(h, 'high');
    assert.deepEqual(t.env.posts.map(p => [p.route, p.body]), [['/agents/brain-1/settings', { effort: 'high' }]]);
    t.env.posts[0].done(200, t.saved({ effort: 'high', companion_role: variant.state ? undefined : 'companion-work' }), '');
    pickTarget(h, 'beta');
    h.submit.click();
    const last = t.env.posts.at(-1);
    assert.deepEqual([last.route, last.body], ['/agents/brain-1/harness', { harness: 'beta' }], 'the legacy switch omits a blank model');
    assert.equal(t.choiceChannels().length, 0);
  }
});

test('presets sit inside the card and the saved one is checked; a direct choice checks none', () => {
  const t = setup();
  const h = t.open({ configured: 'alpha.large', harness: 'alpha', model: 'alpha-1', effort: 'high', available: true });
  assert.equal(t.presetBox(h).hidden, false);
  assert.deepEqual(t.presetBox(h).all(n => n.hasAttribute('data-hs-preset')).map(b => b.getAttribute('data-hs-preset')), ['auto', 'alpha.large', 'brain']);
  assert.equal(t.checkedPreset(h), 'alpha.large');
  assert.equal(t.preset(h, 'auto').getAttribute('role'), 'radio');
  assert.match(t.preset(h, 'brain').textContent, /brain → beta\.large/);
  assert.match(t.preset(h, 'auto').textContent, /^js\.lmenu\.choice\.auto/);
  assert.doesNotMatch(h.hero.textContent, /companion_work_binding/, 'no raw marker');
  t.ctx.composerAdapter.load(() => {});
  t.answerAgents({ direct: true, configured: '', harness: 'alpha', model: 'alpha-1', effort: 'low', available: true });
  assert.equal(t.checkedPreset(h), null);
  // An unknown saved preset reads as auto rather than a raw value.
  t.ctx.composerAdapter.load(() => {});
  t.answerAgents({ configured: 'gone.tier', harness: 'alpha', model: 'alpha-1', effort: 'low', available: true });
  assert.equal(t.checkedPreset(h), 'auto');
});

test('a same-harness preset saves once, shows saving, and a role-less answer is an error', () => {
  const t = setup();
  const h = t.open();
  t.preset(h, 'alpha.large').click();
  assert.deepEqual(t.choicePosts().map(p => p.body), [{ preset: 'alpha.large' }]);
  assert.equal(t.statusLine(h).hidden, false);
  assert.equal(t.statusLine(h).textContent, 'js.lmenu.choice.saving');
  assert.equal(t.statusLine(h).classList.contains('is-pending'), true);
  assert.equal(t.env.composerTrigger.disabled, true, 'trigger locked while saving');
  t.preset(h, 'auto').click();
  t.ctx.composerAdapter.choosePreset('alpha.large');
  pickEffort(h, 'high');
  assert.equal(t.env.posts.length, 1, 'rapid picks while saving send nothing');

  const fetchesBefore = t.ctx.leadFetchCalls;
  t.choicePosts()[0].done(200, t.saved({ effort: 'high', companion_role: undefined }), '');
  assert.equal(t.ctx.lead.st.effort, 'low', 'an answer without the role is not shown as saved');
  assert.equal(t.ctx.leadFetchCalls, fetchesBefore + 1, 'the session is read again');
  assert.equal(h.err.hidden, false);
  assert.equal(h.err.textContent, 'js.lmenu.choice.err.role');
  assert.equal(t.choiceChannels().length, 0, 'no saved signal');
  assert.equal(t.env.composerTrigger.disabled, false);
  assert.equal(t.preset(h, 'alpha.large').disabled, false, 'actionable after the error');
});

test('an accepted preset publishes the State, signals Settings, and reads the choice back', () => {
  const t = setup();
  const h = t.open();
  t.preset(h, 'alpha.large').click();
  const reads = t.agentFetches().length;
  t.choicePosts()[0].done(200, t.saved({ effort: 'high' }), '');
  assert.equal(t.ctx.lead.st.effort, 'high');
  assert.equal(t.env.composerTrigger.querySelector('.harness-value').textContent, 'alpha-1 · high');
  assert.equal(JSON.stringify(t.choiceChannels().map(c => [c.sent, c.closed])), JSON.stringify([[[{ saved: true }], true]]));
  assert.equal(t.agentFetches().length, reads + 1, 'saved readback reloads');
  assert.equal(t.statusLine(h).hidden, true);
  assert.equal(h.err.hidden, true);
});

test('a failed save shows its error and leaves every control actionable', () => {
  const t = setup();
  const h = t.open();
  t.preset(h, 'alpha.large').click();
  t.choicePosts()[0].done(500, null, 'boom');
  assert.equal(h.err.hidden, false);
  assert.match(h.err.textContent, /boom|500/);
  assert.equal(t.ctx.lead.st.effort, 'low');
  assert.equal(t.preset(h, 'alpha.large').disabled, false);
  t.preset(h, 'alpha.large').click();
  assert.equal(t.choicePosts().length, 2, 'retry sends again');
  assert.equal(h.err.hidden, true, 'a retry clears the error');
});

test('a late answer after the session reset does not publish', () => {
  const t = setup();
  const h = t.open();
  t.preset(h, 'alpha.large').click();
  t.ctx.composerGeneration++;
  t.choicePosts()[0].done(200, t.saved({ effort: 'high' }), '');
  assert.equal(t.ctx.lead.st.effort, 'low');
  assert.equal(t.choiceChannels().length, 0);
  // A stale readback is ignored as well.
  const t2 = setup();
  t2.open(false);
  t2.ctx.composerAdapter.load(() => {});
  const [older, newer] = t2.agentFetches().slice(-2);
  newer.done(200, { resolved_agents: { work: AUTO_WORK, options: OPTIONS } });
  older.done(200, { resolved_agents: { work: AUTO_WORK, options: [] } });
  const h2 = heroParts({ el: t2.ctx.harnessPopover.el });
  assert.equal(t2.presetBox(h2).hidden, false, 'the older readback did not replace the newer one');
});

test('a cross-harness preset stages for confirmation, then saves the preset', () => {
  const t = setup();
  const h = t.open();
  t.preset(h, 'brain').click();
  assert.equal(t.env.posts.length, 0, 'staged, not sent');
  assert.equal(t.checkedPreset(h), 'brain');
  assert.match(h.flow.textContent, /alpha → beta · brain → beta\.large/);
  assert.equal(h.submit.disabled, false);
  h.submit.click();
  assert.deepEqual(t.env.posts.map(p => [p.route, p.body]), [['/agents/brain-1/companion-choice', { preset: 'brain' }]]);
});

test('picking a model while a preset is staged turns it into a direct choice', () => {
  const t = setup();
  const h = t.open();
  t.preset(h, 'brain').click();
  pickModel(h, 'beta-fast');
  assert.equal(t.checkedPreset(h), null, 'the preset is cleared');
  pickEffort(h, 'medium');
  h.submit.click();
  assert.deepEqual(t.choicePosts().map(p => p.body), [{ harness: 'beta', model: 'beta-fast', effort: 'medium' }]);
});

test('a cross-harness default is explicit: model "" through companion-choice with its provider-free body', () => {
  const t = setup();
  const h = t.open();
  pickTarget(h, 'beta');
  pickModel(h, '');
  pickEffort(h, 'high');
  h.submit.click();
  assert.deepEqual(t.choicePosts().map(p => p.body), [{ harness: 'beta', model: '', effort: 'high' }]);
});

test('an unpicked cross-harness switch keeps /harness; an accepted role answer signals the save', () => {
  const t = setup();
  const h = t.open();
  pickTarget(h, 'beta');
  h.submit.click();
  assert.deepEqual(t.env.posts.map(p => [p.route, p.body]), [['/agents/brain-1/harness', { harness: 'beta' }]]);
  assert.equal(t.statusLine(h).textContent, 'js.lmenu.choice.saving');
  t.env.posts[0].done(200, t.saved({ backend: 'beta', model: 'beta-fast', effort: 'medium' }), '');
  assert.equal(t.ctx.lead.st.backend, 'beta');
  assert.equal(t.choiceChannels().length, 1);
  // A role-less switch answer is refused as the saved choice.
  const t2 = setup();
  const h2 = t2.open();
  pickTarget(h2, 'beta');
  h2.submit.click();
  t2.env.posts[0].done(200, t2.saved({ backend: 'beta', companion_role: undefined }), '');
  assert.equal(t2.ctx.lead.st.backend, 'alpha');
  assert.equal(h2.err.textContent, 'js.lmenu.choice.err.role');
  assert.equal(t2.choiceChannels().length, 0);
});

const switchToasts = env => env.toasts.filter(x => /^js\.hswitch\.done/.test(x.msg)).map(x => x.msg);

test('a Brain /harness switch announces itself only when the answer is accepted', () => {
  const t = setup();
  const h = t.open();
  pickTarget(h, 'beta');
  h.submit.click();
  t.env.posts[0].done(200, t.saved({ backend: 'beta', model: 'beta-fast', effort: 'medium' }), '');
  assert.deepEqual(switchToasts(t.env), ['js.hswitch.done(beta)'], 'an accepted switch is announced');
  assert.equal(h.err.hidden, true);

  // A role-less answer is a failed save: no switch toast, the staged
  // target stays for a retry, and the card shows the role error.
  const t2 = setup();
  const h2 = t2.open();
  pickTarget(h2, 'beta');
  h2.submit.click();
  t2.env.posts[0].done(200, t2.saved({ backend: 'beta', companion_role: undefined }), '');
  assert.deepEqual(switchToasts(t2.env), [], 'no success toast beside the role error');
  assert.equal(h2.err.hidden, false);
  assert.equal(h2.err.textContent, 'js.lmenu.choice.err.role');
  assert.match(h2.flow.textContent, /alpha → beta/, 'the staged target is not reset');
  assert.equal(h2.submit.disabled, false, 'the retry stays actionable');
  assert.equal(t2.choiceChannels().length, 0);

  // A Brain answer landing after its session left says nothing about it.
  const t3 = setup();
  const h3 = t3.open();
  pickTarget(h3, 'beta');
  h3.submit.click();
  t3.ctx.composerGeneration++;
  t3.env.posts[0].done(200, t3.saved({ backend: 'beta' }), '');
  assert.deepEqual(switchToasts(t3.env), []);
  assert.equal(t3.choiceChannels().length, 0);

  // An ordinary session's late answer keeps its toast.
  const t4 = setup({ compact: false });
  const h4 = t4.open();
  pickTarget(h4, 'beta');
  h4.submit.click();
  t4.ctx.composerGeneration++;
  t4.env.posts[0].done(200, t4.saved({ backend: 'beta', companion_role: undefined }), '');
  assert.deepEqual(switchToasts(t4.env), ['js.hswitch.done(beta)']);
});

test('an accepted save is the readback at once; a failed re-read does not restore the old choice', () => {
  // Preset: the submitted preset with the binding the State runs.
  const t = setup();
  const h = t.open();
  assert.equal(t.checkedPreset(h), 'auto');
  t.preset(h, 'alpha.large').click();
  assert.equal(t.ctx.companionPick.data.work.configured, 'auto', 'nothing provisional before the answer');
  t.choicePosts()[0].done(200, t.saved({ effort: 'high' }), '');
  assert.equal(t.checkedPreset(h), 'alpha.large');
  t.agentFetches().at(-1).done(503, null, '');
  assert.equal(t.checkedPreset(h), 'alpha.large', 'the failed re-read keeps the accepted preset');
  assert.equal(t.statusLine(h).hidden, true, 'no pending note for the saved choice');
  assert.doesNotMatch(t.statusLine(h).textContent, /js\.lmenu\.choice\.pending/);

  // The harness default row: a direct choice, so no preset stays checked.
  const t2 = setup();
  const h2 = t2.open();
  pickModel(h2, '');
  t2.choicePosts()[0].done(200, t2.saved({ model: '' }), '');
  t2.agentFetches().at(-1).done(503, null, '');
  assert.equal(t2.checkedPreset(h2), null, 'auto is no longer shown as saved');
  assert.equal(t2.statusLine(h2).hidden, true);
  assert.equal(JSON.stringify(t2.ctx.companionPick.data.work), JSON.stringify(
    { direct: true, configured: '', harness: 'alpha', model: '', effort: 'low', available: true }));

  // A legacy /harness switch saved the target's profile-filled binding.
  const t3 = setup();
  const h3 = t3.open();
  pickTarget(h3, 'beta');
  h3.submit.click();
  t3.env.posts[0].done(200, t3.saved({ backend: 'beta', model: 'beta-pro', effort: 'high', provider: 'acme' }), '');
  t3.agentFetches().at(-1).done(503, null, '');
  const h3b = t3.open(false);
  assert.equal(t3.checkedPreset(h3b), null);
  assert.equal(t3.statusLine(h3b).hidden, true);
  assert.equal(JSON.stringify(t3.ctx.companionPick.data.work), JSON.stringify(
    { direct: true, configured: '', harness: 'beta', model: 'beta-pro', effort: 'high', available: true, provider: 'acme' }));

  // A failed or role-less save leaves the old readback as it was.
  for (const [status, body] of [[500, null], [200, BRAIN_NO_ROLE]]) {
    const t4 = setup();
    const h4 = t4.open();
    t4.preset(h4, 'alpha.large').click();
    t4.choicePosts()[0].done(status, body, 'boom');
    assert.equal(t4.checkedPreset(h4), 'auto');
    assert.equal(t4.ctx.companionPick.data.work.configured, 'auto');
  }
});

test('the harness default row is distinct from auto and sends model "" with the supported effort', () => {
  const t = setup();
  const h = t.open();
  pickModel(h, '');
  assert.deepEqual(t.choicePosts().map(p => p.body), [{ harness: 'alpha', model: '', effort: 'low' }]);
  assert.equal(t.checkedPreset(h), 'auto', 'auto stays a separate preset');
});

test('without a readback the card offers no presets yet keeps the explicit default row', () => {
  const t = setup();
  const h = t.open(false);
  t.agentFetches().at(-1).done(500, null);
  assert.equal(t.presetBox(h).hidden, true);
  assert.equal(t.statusLine(h).hidden, true);
  pickModel(h, 'alpha-1');
  assert.equal(t.env.posts.length, 0, 'an unknown saved choice reads as the live direct one');
  pickModel(h, '');
  assert.deepEqual(t.choicePosts().map(p => p.body), [{ harness: 'alpha', model: '', effort: 'low' }]);
});

test('the same model moves from a preset to a direct choice and back', () => {
  const t = setup();
  const h = t.open();
  pickModel(h, 'alpha-1');
  assert.deepEqual(t.choicePosts().map(p => p.body), [{ harness: 'alpha', model: 'alpha-1', effort: 'low' }], 'the same model becomes direct');
  t.choicePosts()[0].done(200, t.saved(), '');
  t.answerAgents({ direct: true, configured: '', harness: 'alpha', model: 'alpha-1', effort: 'low', available: true });
  pickModel(h, 'alpha-1');
  pickEffort(h, 'low');
  assert.equal(t.choicePosts().length, 1, 'an unchanged direct choice sends nothing');
  t.preset(h, 'auto').click();
  assert.deepEqual(t.choicePosts()[1].body, { preset: 'auto' }, 'back to the preset');
});

test('unsupported efforts are dropped and the model provider is sent', () => {
  const t = setup();
  const h = t.open();
  pickModel(h, 'alpha-2');
  assert.deepEqual(t.choicePosts()[0].body, { harness: 'alpha', model: 'alpha-2' });
  const t2 = setup({ state: { backend: 'beta', model: 'beta-fast', effort: 'medium' } });
  const h2 = t2.open({ configured: 'auto', harness: 'beta', model: 'beta-fast', effort: 'medium', available: true });
  pickModel(h2, 'beta-pro');
  assert.deepEqual(t2.choicePosts()[0].body, { harness: 'beta', model: 'beta-pro', provider: 'vendor-b', effort: 'medium' });
});

// withAlpha replaces the alpha harness listing; null drops it entirely.
function withAlpha(alpha, extra = {}) {
  const harnesses = CHOICES.harnesses
    .map(h => h.harness !== 'alpha' ? h : alpha && Object.assign({}, h, alpha))
    .filter(Boolean);
  return Object.assign({ harnesses }, extra);
}
const DIRECT_HIGH = model => ({ direct: true, configured: '', harness: 'alpha', model, effort: 'high', available: true });
const effortText = h => h.hero.querySelector('.lmenu-eff-val').textContent;
const effortStops = h => h.stops.children.map(b => b.getAttribute('data-effort-stop'));

test('an accepted effort shows while the listing has no level data, still not editable', () => {
  for (const model of ['', 'alpha-1']) {
    for (const [condition, choices, editable] of [
      ['warm', withAlpha({ models: [{ id: 'alpha-1' }], efforts: ['low', 'high'] }), true],
      ['pending', withAlpha({ models: [], efforts: [] }, { pickers_pending: true }), false],
      ['unavailable', withAlpha({ models: [], efforts: [], error: 'unavailable' }), false],
      ['hidden', withAlpha({ available: false }), false],
      ['absent', withAlpha(null), false]
    ]) {
      const where = condition + ' / ' + (model || 'harness default');
      const t = setup({ choices, state: { model, effort: 'high' } });
      const h = t.open(DIRECT_HIGH(model));
      assert.equal(effortText(h), 'high', where);
      if (editable) {
        assert.deepEqual(effortStops(h), ['', 'low', 'high'], where);
        continue;
      }
      assert.deepEqual(effortStops(h), [], where + ': no invented levels');
      assert.equal(h.hero.querySelector('.lmenu-eff-val').classList.contains('is-muted'), true, where);
      assert.equal(t.choicePosts().length, 0, where + ': nothing saved');
    }
  }
});

test('known unsupported efforts and ordinary sessions still read as unsupported', () => {
  const unsupported = 'js.lmenu.effort.unsupported';
  // A thinking=false model and a harness listing without levels for an
  // ordinary (non-Companion) session keep the shared rendering.
  const t = setup({ choices: withAlpha({ models: [{ id: 'alpha-1', thinking: false }] }), state: { effort: 'high' } });
  const h = t.open(DIRECT_HIGH('alpha-1'));
  assert.equal(effortText(h), unsupported);
  assert.deepEqual(effortStops(h), []);
  for (const variant of [{ compact: false }, { state: { companion_role: undefined } }]) {
    const t2 = setup(Object.assign({ choices: withAlpha({ models: [], efforts: [] }, { pickers_pending: true }) }, variant,
      { state: Object.assign({ effort: 'high' }, variant.state) }));
    const h2 = t2.open();
    assert.equal(effortText(h2), unsupported, JSON.stringify(variant));
    assert.deepEqual(effortStops(h2), []);
  }
});

test('a model edit keeps the inherited effort unless the listing rules it out', () => {
  for (const [condition, efforts, row, model, want] of [
    ['supported', ['low', 'high'], {}, 'alpha-next', 'high'],
    ['low-only', ['low'], {}, 'alpha-next', undefined],
    ['no-thinking', ['low', 'high'], { thinking: false }, 'alpha-next', undefined],
    ['partial', [], {}, 'alpha-next', 'high'],
    ['partial-default', [], {}, '', 'high'],
    ['partial-high', [], { efforts: ['low', 'high'] }, 'alpha-next', 'high'],
    ['partial-low-only', [], { efforts: ['low'] }, 'alpha-next', undefined],
    ['partial-no-thinking', [], { thinking: false }, 'alpha-next', undefined]
  ]) {
    const choices = withAlpha({ models: [{ id: 'alpha-1' }, Object.assign({ id: 'alpha-next' }, row)], efforts });
    const t = setup({ choices, state: { effort: 'high' } });
    const h = t.open(DIRECT_HIGH('alpha-1'));
    pickModel(h, model);
    const body = { harness: 'alpha', model };
    if (want) body.effort = want;
    assert.deepEqual(t.choicePosts().map(p => p.body), [body], condition);
  }
});

test('the explicit effort clear still sends no effort', () => {
  const t = setup({ state: { effort: 'high' } });
  const h = t.open(DIRECT_HIGH('alpha-1'));
  pickEffort(h, '');
  assert.deepEqual(t.choicePosts().map(p => p.body), [{ harness: 'alpha', model: 'alpha-1' }]);
});

test('a model ID shared across a portable harness\'s providers keeps the listed provider', () => {
  // A hosted and a local listing both offer gpt-5 (local entries follow hosted).
  const DUP = { harnesses: CHOICES.harnesses.concat([{
    harness: 'werk', lead: true, available: true, harness_switch: true,
    models: [{ id: 'gpt-5' }, { id: 'gpt-5-mini' }, { id: 'gpt-5', provider: 'local/ollama' }, { id: 'llama', provider: 'local/ollama' }],
    efforts: ['low', 'high'], model_providers: ['openrouter', 'local/ollama']
  }]) };
  const local = { backend: 'werk', model: 'llama', provider: 'local/ollama', effort: 'low' };
  const work = extra => Object.assign({ configured: 'auto', harness: 'werk', model: 'llama', provider: 'local/ollama', effort: 'low', available: true }, extra);
  const t = setup({ choices: DUP, state: local });
  const h = t.open(work());
  pickModel(h, 'gpt-5');
  assert.deepEqual(t.choicePosts()[0].body, { harness: 'werk', model: 'gpt-5', provider: 'local/ollama', effort: 'low' }, 'the session keeps its local provider');

  const t2 = setup({ choices: DUP, state: { backend: 'werk', model: 'gpt-5-mini', effort: 'low' } });
  const h2 = t2.open(work({ model: 'gpt-5-mini', provider: '' }));
  h2.trig.click();
  assert.equal(h2.list.querySelector('[data-model-id="llama"]'), null, 'another provider\'s entries are not offered');
  pickModel(h2, 'gpt-5');
  assert.deepEqual(t2.choicePosts()[0].body, { harness: 'werk', model: 'gpt-5', effort: 'low' }, 'the hosted listing sends no local provider');

  const t3 = setup({ choices: DUP });
  const h3 = t3.open();
  pickTarget(h3, 'werk');
  h3.trig.click();
  assert.equal(h3.list.querySelector('[data-model-id="llama"]'), null, 'a target offers only its listed entries');
  pickModel(h3, 'gpt-5');
  h3.submit.click();
  assert.deepEqual(t3.choicePosts()[0].body, { harness: 'werk', model: 'gpt-5' }, 'no swap to another provider');
});

test('the saved provider counts in the pending readback, effective default included', () => {
  const DUP = { harnesses: CHOICES.harnesses.concat([{
    harness: 'werk', lead: true, available: true, harness_switch: true,
    models: [{ id: 'gpt-5' }, { id: 'gpt-5', provider: 'local/ollama' }],
    efforts: ['low'], model_providers: ['openrouter', 'local/ollama']
  }]) };
  const saved = provider => ({ configured: 'auto', harness: 'werk', model: 'gpt-5', provider, effort: 'low', available: true });
  const t = setup({ choices: DUP, state: { backend: 'werk', model: 'gpt-5', provider: 'local/ollama', effort: 'low' } });
  const h = t.open(saved(''));
  assert.equal(t.statusLine(h).hidden, false, 'same model and effort on another provider is pending');
  assert.equal(t.statusLine(h).textContent, 'js.lmenu.choice.pending(werk · gpt-5 · low)');
  t.ctx.composerAdapter.load(() => {});
  t.answerAgents(saved('local/ollama'));
  assert.equal(t.statusLine(h).hidden, true, 'the same provider is the live choice');
  const t2 = setup({ choices: DUP, state: { backend: 'werk', model: 'gpt-5', effort: 'low' } });
  const h2 = t2.open(saved('openrouter'));
  assert.equal(t2.statusLine(h2).hidden, true, 'an unnamed provider is the default route');
  t2.ctx.composerAdapter.load(() => {});
  t2.answerAgents(saved('local/ollama'));
  assert.equal(t2.statusLine(h2).textContent, 'js.lmenu.choice.pending(werk · gpt-5 · local/ollama · low)', 'the readback names the saved provider');
});

test('a harness that requires a concrete model offers no default row', () => {
  const t = setup({ choices: WERK_CHOICES });
  const h = t.open();
  if (h.pop.hidden) h.trig.click();
  assert.ok(h.list.querySelector('[data-model-id=""]'), 'the current harness keeps its default');
  h.trig.click();
  pickTarget(h, 'werk');
  h.trig.click();
  assert.equal(h.list.querySelector('[data-model-id=""]'), null);
});

test('a saved choice the session does not run yet shows as pending', () => {
  const t = setup();
  const h = t.open({ configured: 'alpha.large', harness: 'alpha', model: 'alpha-1', effort: 'high', available: true });
  assert.equal(t.statusLine(h).hidden, false);
  assert.equal(t.statusLine(h).textContent, 'js.lmenu.choice.pending(alpha · alpha-1 · high)');
  assert.equal(t.statusLine(h).classList.contains('is-pending'), false);
});

test('the Messenger picker request opens the card once state loads, compact frames only', () => {
  const t = setup({ state: null });
  const fetches = t.ctx.leadFetchCalls;
  t.ctx.companionRequestPicker();
  assert.equal(t.ctx.leadFetchCalls, fetches + 1, 'reads the session first');
  assert.ok(!t.ctx.harnessPopover || t.ctx.harnessPopover.el.hidden);
  t.ctx.lead.st = Object.assign({}, BRAIN);
  t.ctx.composerSync(t.ctx.lead.st);
  assert.equal(t.ctx.harnessPopover.el.hidden, false, 'opens once state arrives');
  t.ctx.composerSync(t.ctx.lead.st);
  assert.equal(t.ctx.harnessPopover.el.hidden, false, 'a later sync does not toggle it closed');
  t.ctx.companionRequestPicker();
  assert.equal(t.ctx.harnessPopover.el.hidden, false, 'a repeat request keeps it open');

  const t2 = setup({ compact: false });
  t2.ctx.companionRequestPicker();
  assert.ok(!t2.ctx.harnessPopover, 'ordinary pages ignore the request');
});

test('leadFetch reads again when a choice settled while the read was in flight', () => {
  const fetches = [];
  let draws = 0;
  const ctx = {
    hostedPage: true, handedPage: false, rid: 'brain-1', encodeURIComponent,
    window: { fetch() {} },
    lead: { st: { id: 'brain-1', effort: 'high' }, busy: false, again: false, gone: false },
    tkFetch: (route, _o, done) => fetches.push({ route, done }),
    leadDraw: () => { draws++; }
  };
  vm.createContext(ctx);
  vm.runInContext(extractSlice(leadsSrc, '  var leadEpoch = 0;', '  function apChanged('), ctx);
  ctx.leadFetch();
  ctx.leadEpoch++;
  fetches[0].done(200, { id: 'brain-1', effort: 'low' });
  assert.equal(ctx.lead.st.effort, 'high', 'a read begun before the choice does not publish over it');
  assert.equal(draws, 0);
  assert.equal(fetches.length, 2, 'it reads again');
  fetches[1].done(200, { id: 'brain-1', effort: 'medium' });
  assert.equal(ctx.lead.st.effort, 'medium');
  assert.equal(draws, 1);
});
