'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { createWorld, fn } = require('./board-scroll-update-harness.cjs');
const { readAssetSource } = require('./asset-source.cjs');

function clickWorld() {
  const w = createWorld(4), { c, board, aux, nodes } = w;
  const errors = [], warnings = [], attempts = [], badges = [];
  c.console = { error: (...args) => errors.push(args), warn: (...args) => warnings.push(args) };
  c.grid = null;
  c.entriesBox = () => aux;
  c.boardQ = selector => board.querySelectorAll(selector);
  c.hasWindowCapture = c.returnedWindowCaptureSlots = () => {};
  for (const file of ['dashboard-composer-selections-frames.js', 'dashboard-conv-navigation-history.js']) {
    vm.runInContext(readAssetSource('wsdashboard', file), c, { filename: file });
  }
  vm.runInContext(['resolveTarget', 'navigate'].map(name =>
    fn('stream-navigation.js', name, 'wswhiteboard')).join('\n'), c);
  c.wbHistory.navigate = c.navigate;
  nodes[0].setAttribute('id', 'topic-aa');
  function identifyEntry(topic) {
    const entry = topic.querySelector('p');
    entry.setAttribute('id', 'e7');
    entry.setAttribute('data-entry', 'e7');
  }
  identifyEntry(nodes[0]);
  c.boardSeed();
  c.boardPendingBadge();
  c.wbPill.update = () => badges.push(c.wbPill.pending);
  const prepare = c.prepareSwap;
  c.prepareSwap = (...args) => {
    if (args[0] === 'board') attempts.push([args[1], c.boardRelease]);
    return prepare(...args);
  };
  const card = w.el('div', { cls: ['wbupdate-topic'], attrs: { 'data-wb-topic': 'topic-aa' } });
  const chip = w.el('span', { attrs: { 'data-wb-topic': 'topic-aa', 'data-wb-nav': 'topic-aa' } });
  aux.appendChild(card);
  aux.appendChild(chip);
  function selectText(node) {
    c.getSelection = () => ({ isCollapsed: false, rangeCount: 1, getRangeAt: () => ({
      collapsed: false, intersectsNode: el => el.contains(node)
    }) });
  }
  function stage(hard) {
    w.select(0);
    const fresh = w.createCard('t0', false, 'r2');
    fresh.setAttribute('id', 'topic-aa');
    identifyEntry(fresh);
    const changes = { t0: fresh };
    if (hard) {
      const editor = w.el('textarea');
      editor.value = 'unsent draft';
      editor.defaultValue = '';
      nodes[1].appendChild(editor);
      selectText(nodes[2].querySelector('p'));
      for (const key of ['t1', 't2']) changes[key] = w.createCard(key, false, 'r2');
    }
    c.applyRegions([{ name: 'board', hash: 'b2', html: w.input(changes) }]);
    assert.deepEqual({ ...c.boardPending }, hard ? { t0: 'read', t1: 'edit', t2: 'selection' } : { t0: 'read' });
    assert.deepEqual(badges, [hard ? 3 : 1]);
    assert.deepEqual(warnings, []);
    attempts.length = badges.length = 0;
  }
  function click(target) {
    const event = { target, type: 'click', button: 0, preventDefault() { this.defaultPrevented = true; } };
    if (target === chip) c.conversationBoardActivate(event);
    else c.effectJumpClick(event);
    return !!event.defaultPrevented;
  }
  function inject(phase, count) {
    const owner = phase === 'morph' ? c.WsCards : c;
    const key = { prepare: 'readAnswers', morph: 'weave', 'hash write': 'indexFrames' }[phase];
    const original = owner[key], failures = [];
    owner[key] = (...args) => {
      if (failures.length >= count) return original(...args);
      failures.push([c.boardRendered.topics.t0.getAttribute('data-th'), c.boardSeen['t:t0'],
        board.querySelector('#topic-aa p').getAttribute('data-revision'), board.getAttribute('data-h')]);
      throw Error('SECRET entry body');
    };
    return failures;
  }
  return { ...w, card, chip, stage, click, selectText, inject, attempts, badges, errors, warnings };
}

function checkTopics(w, revision, pending) {
  const { c, board } = w;
  assert.deepEqual({ ...c.boardPending }, pending);
  assert.equal(c.wbPill.pending, Object.keys(pending).length);
  assert.equal(c.boardRelease, false);
  for (const [key, rev] of Object.entries({ t0: revision, t1: 'r1', t2: 'r1' })) {
    const section = board.querySelector('[data-topic="' + key + '"]');
    assert.equal(section.querySelector('p').getAttribute('data-revision'), rev);
    assert.equal(c.boardRendered.topics[key].getAttribute('data-th'), rev);
    if (key !== 't0') assert.ok(section === w.nodes[Number(key[1])], 'protected live ' + key);
    if (key !== 't0' || revision === 'r2') assert.equal(c.boardSeen['t:' + key], rev);
  }
}

for (const action of ['boardHome', 'wbPill.apply', 'effectJumpClick']) {
  for (const [phase, count] of [['prepare', 1], ['morph', 1], ['hash write', 1], ['morph', 2]]) {
    test(action + ' recovers after ' + phase + ' failure x' + count + ' with active edit and selection', () => {
      const w = clickWorld(), { c } = w;
      w.stage(true);
      if (action === 'boardHome') w.select(1, { keep: true });
      const failures = w.inject(phase, count);
      if (action === 'boardHome') c.boardHome();
      if (action === 'wbPill.apply') assert.equal(c.wbPill.apply(), false);
      if (action === 'effectJumpClick') {
        assert.equal(w.click(w.card), true);
        assert.ok(c.doc.activeElement === w.board.querySelector('#topic-aa'));
      }
      assert.equal(c.BoardViewport.selectedKey(), 't:t0');
      assert.deepEqual(w.attempts, [['b2', true], ['b2', true]]);
      const fault = { prepare: ['r2', 'r1', 'r1', 'b2'], morph: ['r2', 'r2', 'r1', 'b2'],
        'hash write': ['r2', 'r2', 'r2', 'b2'] }[phase];
      assert.deepEqual(failures, Array(count).fill(fault));
      assert.deepEqual(w.errors.map(line => line.slice(0, 2)), count === 2
        ? [['Board apply failed', 'apply'], ['Board apply failed', 'resync apply']]
        : [['Board apply failed', phase === 'prepare' ? 'prepare' : 'apply']]);
      assert.doesNotMatch(JSON.stringify(w.errors), /SECRET/);
      const held = { t1: 'edit', t2: 'selection' };
      if (count === 2) {
        checkTopics(w, 'r1', { t0: 'read', ...held });
        assert.notEqual(c.boardSeen['t:t0'], 'r2');
        assert.deepEqual(w.badges, [3]);
        assert.equal(c.wbPill.apply(), false);
        assert.equal(w.attempts.length, 3);
      }
      checkTopics(w, 'r2', held);
      assert.equal(w.badges.at(-1), 2);
      assert.equal(c.boardFailed, null);
      assert.equal(w.nodes[1].querySelector('textarea').value, 'unsent draft');
      assert.equal(c.hostSelectionHeld, true);
    });
  }
}

for (const kind of ['card', 'chip']) {
  test(kind + ' reaches a different live topic only for an unrelated range and preserves either host hold', () => {
    for (const held of [false, true]) {
      const w = clickWorld(), { c } = w;
      w.select(1);
      c.hostSelectionHeld = held;
      w.selectText(w[kind]);
      assert.equal(w.click(w[kind]), false);
      assert.equal(c.BoardViewport.selectedKey(), 't:t1');
      assert.equal(c.hostSelectionHeld, held);
      assert.deepEqual(w.warnings, [['Board navigation skipped', 'selection']]);
      w.selectText(kind === 'chip' ? w.card : w.chip);
      assert.equal(w.click(w[kind]), true);
      assert.ok(c.doc.activeElement === w.nodes[0]);
      assert.equal(c.BoardViewport.selectedKey(), 't:t0');
      assert.equal(c.hostSelectionHeld, held);
      assert.equal(w.warnings.length, 1);
      assert.deepEqual(w.errors, []);
    }
  });
}

for (const reason of ['edit', 'selection']) {
  test('a lone ' + reason + ' hold prevents pull success and logs only on explicit action', () => {
    const w = clickWorld(), { c } = w;
    w.stage(true);
    if (reason === 'edit') c.getSelection = () => ({ isCollapsed: true });
    else w.nodes[1].querySelector('textarea').remove();
    assert.equal(c.wbPill.apply(null, { lifecycle: true }), false);
    assert.deepEqual(w.warnings, []);
    assert.equal(c.wbPill.apply(), false);
    const key = reason === 'edit' ? 't1' : 't2';
    assert.deepEqual({ ...c.boardPending }, { [key]: reason });
    assert.equal(c.wbPill.pending, 1);
    assert.equal(w.board.querySelector('[data-topic="' + key + '"] p').getAttribute('data-revision'), 'r1');
    assert.deepEqual(w.warnings, [['Board apply skipped', reason]]);
    assert.deepEqual(w.errors, []);
  });
}

test('summary click across topics focuses the replacement after successful resync', () => {
  const w = clickWorld(), { c } = w;
  w.stage(false);
  w.select(1, { keep: true });
  assert.equal(c.BoardViewport.selectedKey(), 't:t1');
  w.inject('morph', 1);
  assert.equal(w.click(w.card), true);
  assert.deepEqual(w.attempts, [['b2', true], ['b2', true]]);
  assert.equal(w.errors.length, 1);
  assert.equal(c.BoardViewport.selectedKey(), 't:t0');
  assert.ok(c.doc.activeElement === w.board.querySelector('#topic-aa'));
  checkTopics(w, 'r2', {});
  assert.deepEqual(w.badges, [0]);
});

test('explicit pull clears a sole read hold after a morph failure and returns success', () => {
  const w = clickWorld();
  w.stage(false);
  const failures = w.inject('morph', 1);
  assert.equal(w.c.wbPill.apply(), true);
  assert.deepEqual(failures, [['r2', 'r2', 'r1', 'b2']]);
  checkTopics(w, 'r2', {});
  assert.deepEqual(w.badges, [0]);
  assert.deepEqual(w.warnings, []);
  assert.equal(w.errors.length, 1);
});

for (const history of [true, false]) {
  test('summary click across topics bounds failed resync and focuses live node, history=' + history, () => {
    const w = clickWorld(), { c } = w;
    w.stage(false);
    w.select(1, { keep: true });
    assert.equal(c.BoardViewport.selectedKey(), 't:t1');
    if (!history) delete c.wbHistory.navigate;
    const failures = w.inject('morph', 2);
    assert.equal(w.click(w.card), true);
    assert.deepEqual(w.attempts, [['b2', true], ['b2', true]]);
    assert.equal(failures.length, 2);
    assert.equal(w.errors.length, 2);
    assert.equal(c.BoardViewport.selectedKey(), 't:t0');
    assert.ok(c.doc.activeElement === w.board.querySelector('#topic-aa'));
    checkTopics(w, 'r1', { t0: 'read' });
    assert.deepEqual(w.badges, [1]);
    assert.equal(w.click(w.card), true);
    assert.equal(w.attempts.length, 3);
    checkTopics(w, 'r2', {});
    assert.ok(c.doc.activeElement === w.board.querySelector('#topic-aa'));
  });
}

test('a cross-topic chip keeps the failed update pending when loadTarget lands an entry', () => {
  const w = clickWorld(), { c } = w;
  w.stage(false);
  w.select(1, { keep: true });
  const entry = w.board.querySelector('#topic-aa p');
  w.chip.setAttribute('data-wb-nav', 'e7');
  vm.runInContext(['loadTarget', 'landTarget', 'openTarget'].map(name =>
    fn('stream-navigation.js', name, 'wswhiteboard')).join('\n'), c);
  c.valid = id => id === 'e7';
  c.materialize = (root, id) => root.querySelector('#' + id);
  c.wbHistory.loadTarget = c.loadTarget;
  w.inject('morph', 2);
  assert.equal(w.click(w.chip), true);
  assert.deepEqual(w.attempts, [['b2', true], ['b2', true]]);
  assert.equal(c.BoardViewport.selectedKey(), 't:t0');
  assert.ok(c.doc.activeElement === entry && entry.isConnected);
  checkTopics(w, 'r1', { t0: 'read' });
});

for (const history of [true, false]) {
  test('direct cross-topic navigation releases pending updates, history=' + history, () => {
    const w = clickWorld(), { c } = w;
    w.stage(false);
    w.select(1, { keep: true });
    const topic = w.board.querySelector('#topic-aa');
    if (history) c.wbHistory.navigate(topic);
    else c.WsBoardAnchor.select(topic);
    assert.deepEqual(w.attempts, [['b2', true]]);
    assert.equal(c.BoardViewport.selectedKey(), 't:t0');
    checkTopics(w, 'r2', {});
  });
}

// Compose the exact destination owners with the real gate, history and anchor.
// No rendered Overview overlay or remote history transport is needed here.
function landingWorld(action) {
  const w = clickWorld(), { c, board } = w;
  w.stage(true);
  w.select(1, { keep: true });
  const topic = () => board.querySelector('#topic-aa');
  const entry = () => topic().querySelector('p');
  function load(file, names, pkg) {
    vm.runInContext(names.map(name => fn(file, name, pkg)).join('\n'), c, { filename: file });
  }
  load('dashboard-frames-nav.js', ['boardJump', 'cancelBoardJump']);
  load('dashboard-composer-references.js', ['focusTopicNote']);
  load('dashboard-tracker-palette.js', ['paletteEnd', 'paletteCancel', 'palettePick', 'paletteLand']);
  load('stream.js', ['find'], 'wswhiteboard');
  load('stream-navigation.js', ['targetIn', 'materialize', 'loadTarget', 'openTarget', 'landTarget'], 'wswhiteboard');
  load('stream-hydrate.js', ['seekIds', 'seekLazyBody', 'seekLand', 'seekPalette'], 'wswhiteboard');
  Object.assign(c, {
    boardNoteMeta: topic => ({ topic }), paletteNav: null, sessionCurrent: () => () => true,
    boardStubTarget: topic, loadClosedTopic: () => true, historyEpoch: 1, rangeBoard: () => board,
    seeks: new Set(), seekHold() {}, seekPanel: () => null, isStub: () => false,
    valid: id => id === 'e7',
  });
  c.WsCards.unfoldTopic = () => {};
  Object.assign(c.wbHistory, { loadTarget: c.loadTarget, seekPalette: c.seekPalette });
  if (action.startsWith('Overview')) {
    const source = readAssetSource('wsdashboard', 'overview.js');
    vm.runInContext(source.replace('window.WsOverview = {', 'window.WsOverview = { showFixture() { on = true; },'), c);
    c.WsOverview.mount({ board, place() {}, keep() {} });
    if (action.endsWith('fallback')) c.WsBoardAnchor.free = c.WsBoardAnchor.bounded = () => false;
    const tile = w.el('div', { attrs: { 'data-ov-topic': 't0' } });
    w.land = () => { c.WsOverview.showFixture(); assert.equal(c.WsOverview.pick(tile), true); };
  } else if (action === 'home') {
    w.land = () => c.wbPill.home();
  } else if (action === 'note') {
    w.land = () => c.focusTopicNote('t0', { revealOnly: true });
  } else if (action.startsWith('palette')) {
    const kind = action === 'palette entry' ? 'board-entry' : 'board-topic';
    w.land = () => c.palettePick({ topic: 't0', kind, entry: 'e7' });
  } else if (action.startsWith('pill')) {
    load('pill.js', ['itemKey', 'click'], 'wswhiteboard');
    c.st = c.wbPill;
    c.d = {
      querySelector: c.doc.querySelector,
      getElementById(id) {
        if (action === 'pill gap') return null;
        const node = c.doc.getElementById(id);
        node.scrollIntoView = () => assert.ok(node.isConnected);
        return node;
      },
    };
    c.target = { top: {} };
    const activate = c.click('top');
    w.land = () => {
      c.target.top.open = entry();
      activate({ target: { closest: s => s === '.oq-seg' ? { getAttribute: () => 'open' } : null } });
    };
  } else if (action === 'recap') {
    load('stream-events.js', ['jump'], 'wswhiteboard');
    c.cancel = () => {};
    c.FLASH = 2000;
    w.land = () => c.jump({ closest: topic, getAttribute: () => 'e7' });
  } else if (action === 'reply') {
    load('stream-panels.js', ['chipJump'], 'wswhiteboard');
    w.land = () => c.chipJump({ getAttribute: () => 'e7' });
  } else {
    if (action === 'jump navigate' || action === 'jump no history') c.wbHistory.loadTarget = () => null;
    w.land = () => c.boardJump(action === 'jump topic' ? 'topic-aa' : 'e7');
  }
  if (action.endsWith('no history')) delete c.wbHistory.navigate;
  w.checkLanding = () => {
    assert.equal(c.BoardViewport.selectedKey(), 't:t0');
    if (action.startsWith('Overview')) assert.ok(topic().classList.contains('overview-flash'));
    if (/^(Overview|note|palette)/.test(action)) {
      assert.ok(c.doc.activeElement === (action === 'palette entry' ? entry() : topic()));
      assert.ok(c.doc.activeElement.isConnected);
    }
  };
  return w;
}

for (const action of ['Overview', 'Overview fallback', 'note', 'jump topic', 'jump entry',
  'jump navigate', 'jump no history', 'palette topic', 'palette entry', 'pill', 'pill gap',
  'pill no history', 'recap', 'reply']) {
  test(action + ' lands once across topics and retries only on another click', async () => {
    const w = landingWorld(action), { c } = w;
    const weave = c.WsCards.weave;
    w.inject('morph', Infinity);
    await w.land();
    assert.deepEqual(w.attempts, [['b2', true], ['b2', true]]);
    const held = { t1: 'edit', t2: 'selection' };
    checkTopics(w, 'r1', { t0: 'read', ...held });
    w.checkLanding();
    c.WsCards.weave = weave;
    w.inject('morph', 1);
    await w.land();
    assert.equal(w.attempts.length, 4);
    checkTopics(w, 'r2', held);
    assert.equal(w.nodes[0].isConnected, false);
    w.checkLanding();
    assert.equal(c.hostSelectionHeld, true);
    assert.equal(w.nodes[1].querySelector('textarea').value, 'unsent draft');
    assert.equal(w.errors.length, 3);
    assert.doesNotMatch(JSON.stringify([w.errors, w.warnings]), /SECRET|unsent draft/);
  });
}

for (const source of ['jump', 'effect']) {
  for (const supersede of [false, true]) {
    test(source + ' resumes a history lookup through Overview, superseded=' + supersede, async () => {
      const w = landingWorld('jump entry'), { c } = w;
      w.inject('morph', 2);
      // Reopen Overview between the miss and its asynchronous continuation.
      const history = c.wbHistory;
      history.loadTarget = () => null;
      c.virtualHydrateLazyTopics = () => false;
      history.loading = () => {
        history.loadTarget = c.loadTarget;
        return Promise.resolve(true);
      };
      if (source === 'jump') w.land();
      else c.effectJump('topic-aa', 'e7', null, { boardWide: true });
      let holding = true;
      const resume = await new Promise(resolve => {
        c.WsOverview = { holding: () => holding, after: resolve };
      });
      assert.equal(c.BoardViewport.selectedKey(), 't:t1');
      assert.equal(w.attempts.length, 2);
      if (supersede) c.focusTopicNote('t3', { revealOnly: true });
      holding = false;
      resume();
      assert.equal(c.boardAfterApply.overviewNav, null);
      assert.equal(w.attempts.length, supersede ? 3 : 2);
      assert.equal(c.BoardViewport.selectedKey(), supersede ? 't:t3' : 't:t0');
      if (supersede) assert.ok(c.doc.activeElement === w.nodes[3]);
      else assert.equal(c.boardPending.t0, 'read');
    });
  }
}

test('palette exit rechecks Overview without repeating the failed apply', async () => {
  const w = landingWorld('palette entry'), { c } = w;
  w.inject('morph', 2);
  const pick = w.land();
  let holding = true, exits = 0;
  c.WsOverview = {
    holding: () => holding,
    exit(target, done) { exits++; holding = false; done(); }
  };
  await pick;
  assert.equal(exits, 1);
  assert.equal(w.attempts.length, 2);
  assert.equal(c.boardPending.t0, 'read');
  w.checkLanding();
});

for (const action of ['home', 'pill without ID']) {
  test(action + ' waits for Overview and applies once before landing', () => {
    const w = landingWorld(action), { c } = w;
    let holding = true, resume;
    c.WsOverview = { holding: () => holding, after: fn => { resume = fn; } };
    w.inject('morph', 2);
    if (action === 'pill without ID') w.nodes[0].querySelector('p').removeAttribute('id');
    w.land();
    assert.equal(w.attempts.length, 0);
    holding = false;
    resume();
    assert.equal(w.attempts.length, 2);
    w.checkLanding();
  });
}

for (const action of ['jump entry', 'palette entry', 'pill', 'reply']) {
  test(action + ' without a gate leaves release to the anchor', async () => {
    const w = landingWorld(action);
    delete w.c.wbPill.beforeNavigate;
    await w.land();
    assert.deepEqual(w.attempts, [['b2', true]]);
    checkTopics(w, 'r2', { t1: 'edit', t2: 'selection' });
  });
}
