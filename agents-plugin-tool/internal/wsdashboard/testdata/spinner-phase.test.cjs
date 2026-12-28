const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

function animationContext() {
  const source = fs.readFileSync(path.join(__dirname, '../assets/dashboard-animation.js'), 'utf8');
  const root = { paused: false, hasAttribute(name) { return name === 'data-animation-paused' && this.paused; } };
  const doc = { documentElement: root, timeline: { currentTime: 0 } };
  const context = vm.createContext({ doc, Math });
  vm.runInContext(source, context);
  return { context, doc, root };
}

function element(owner) {
  return {
    style: { animationDelay: '', setProperty(k, v) { this[k] = v; }, getPropertyValue(k) { return this[k] || ''; }, removeProperty(k) { delete this[k]; } },
    closest() { return owner; }
  };
}

test('animation period table matches CSS durations', () => {
  const { context } = animationContext();
  const motion = fs.readFileSync(path.join(__dirname, '../assets/dashboard-motion.css'), 'utf8');
  assert.deepEqual(JSON.parse(JSON.stringify(context.ANIMATION_PERIOD_MS)), { thinking: 1000, tool: 1000, hbr: 1000, xring: 1000, spin: 750, tracker: 1000 });
  assert.match(motion, /animation: ws-ring-chase var\(--T8\) steps\(8, end\) infinite/);
  assert.match(motion, /animation-delay: calc\(var\(--ws-phase, 0ms\) \+ var\(--T8\) \* -6 \/ 8\)/);
  assert.match(motion, /animation-delay: var\(--ws-phase, 0ms\)/);
  assert.match(readAssetSource('wsdashboard', 'dashboard-composer.css'), /\.tt-cmp \.d-now::before \{[^}]*animation: ws-wave8 var\(--T8\) steps\(8, end\) infinite;/);
  assert.match(readAssetSource('wsdashboard', 'tracker.css'), /\.tk \.tk-job-spin \{[^}]*animation: ws-step-rot var\(--T8\) steps\(8, end\) infinite;/);
});

test('phase offsets are deterministic and bounded for each animation period', () => {
  const { context: a } = animationContext();
  const { context: b } = animationContext();
  assert.equal(a.animationPhaseOffset('agent-h3', 900), b.animationPhaseOffset('agent-h3', 900));
  assert.equal(a.animationPhaseOffset('', 900), 0);
  for (const period of Object.values(a.ANIMATION_PERIOD_MS)) {
    for (const key of ['agent-h3', 'agent-h5', 'session-123', '한글']) {
      const offset = a.animationPhaseOffset(key, period);
      assert(Number.isInteger(offset) && offset >= 0 && offset < period, `${key}: ${offset}/${period}`);
      assert.equal(offset % 125, 0, `${key}: ${offset} aligns to 8fps 125ms beat for frame coalescing`);
    }
  }
  assert.notEqual(a.animationPhaseOffset('agent-h3', 900), a.animationPhaseOffset('agent-h5', 900));
});

test('shell and iframe timelines share the same global wall-clock 8fps beat', () => {
  const source = fs.readFileSync(path.join(__dirname, '../assets/dashboard-animation.js'), 'utf8');
  function makeFrame(timeOrigin, currentTime) {
    const root = { hasAttribute() { return false; } };
    const doc = { documentElement: root, timeline: { currentTime } };
    const ctx = vm.createContext({ doc, Math, performance: { timeOrigin, now: () => currentTime } });
    vm.runInContext(source, ctx);
    return ctx;
  }
  const shell = makeFrame(1700000000100.4, 250);
  const iframe = makeFrame(1700000000300.4, 50);
  const a = element(null), b = element(null);
  shell.animationPhaseDelay(a, 1000, 'same-ring', 'hbr');
  iframe.animationPhaseDelay(b, 1000, 'same-ring', 'hbr');
  assert.equal(a.style['--ws-phase'], b.style['--ws-phase']);
});

test('a remounted ring resumes the global phase while a stable ring keeps its delay', () => {
  const { context, doc, root } = animationContext();
  const old = element(null), fresh = element(null);
  const period = context.ANIMATION_PERIOD_MS.tool;
  doc.timeline.currentTime = 123.25;
  context.animationPhaseDelay(old, period, 'h3', 'tool');
  const originalDelay = Number.parseFloat(old.style['--ws-phase']);
  assert(originalDelay <= 0 && originalDelay > -period);
  doc.timeline.currentTime = 345.25;
  context.animationPhaseDelay(old, period, 'h3', 'tool');
  assert.equal(Number.parseFloat(old.style['--ws-phase']), originalDelay, 'same stamp does not restart animation');
  context.animationPhaseDelay(fresh, period, 'h3', 'tool');
  const resumedPhase = ((-Number.parseFloat(fresh.style['--ws-phase'])) % period + period) % period;
  const oldPhase = ((-originalDelay + 222) % period + period) % period;
  assert(Math.abs(resumedPhase - oldPhase) < 0.11, `${resumedPhase} vs ${oldPhase}`);
  context.animationPhaseDelay(old, context.ANIMATION_PERIOD_MS.thinking, 'h3', 'ws-ring-chase');
  assert.match(old.wsAnimationStamp, /^ws-ring-chase\|h3\|1000$/);
  assert(Number.parseFloat(old.style['--ws-phase']) > -1000);
  const spinDelay = old.style['--ws-phase'];
  doc.timeline.currentTime = 600;
  context.animationPhaseDelay(old, context.ANIMATION_PERIOD_MS.tool, 'h3', 'ws-ring-chase');
  assert.equal(old.style['--ws-phase'], spinDelay, 'shared ws-ring-chase stateKey keeps identical delay across thinking <-> tool');
  root.paused = true;
  const paused = element(null);
  context.animationPhaseDelay(paused, period, 'h3', 'tool');
  assert.equal(Number.parseFloat(paused.style['--ws-phase']), -context.animationPhaseOffset('h3', period));
});

test('shared spinner sync seeds from owner identity and respects existing stamps', () => {
  const { context, doc } = animationContext();
  doc.timeline.currentTime = 401;
  const owner = { getAttribute(name) { return { 'data-sid': 'session-a', 'data-key': 'other-key' }[name] || null; } };
  const hbr = element(owner), spin = element(owner);
  const root = {
    matches() { return false; },
    querySelectorAll(selector) { return selector === '.hb .hbr' ? [hbr] : selector === '.spin' ? [spin] : []; }
  };
  context.syncSpinnerPhases(root);
  assert.equal(hbr.wsAnimationStamp, 'hbr|session-a|1000');
  assert.equal(spin.wsAnimationStamp, 'spin|session-a|750');
  assert.equal(hbr.style['--ws-phase'], (-((401 + context.animationPhaseOffset('session-a', 1000)) % 1000)).toFixed(1) + 'ms');
  assert.equal(spin.style.animationDelay, (-((401 + context.animationPhaseOffset('session-a', 750)) % 750)).toFixed(1) + 'ms');
  const prior = spin.style.animationDelay;
  doc.timeline.currentTime = 700;
  context.syncSpinnerPhases(root);
  assert.equal(spin.style.animationDelay, prior);
});

test('HUD and exec sync preserve identity, skip static states and share thinking/tool phase', () => {
  const { context, doc } = animationContext();
  const owner = attrs => ({ getAttribute(k) { return attrs[k] || null; } });
  const hudAttrs = { 'data-state': 'thinking', 'data-id': 'agent-a' };
  const execAttrs = { 'data-st': 'running', 'data-xid': 'job-a' };
  const hud = element(owner(hudAttrs)), exec = element(owner(execAttrs));
  const idle = element(owner({ 'data-state': 'idle', 'data-id': 'idle-a' }));
  const stopped = element(owner({ 'data-st': 'stopped', 'data-xid': 'stopped-a' }));
  const root = { querySelectorAll(sel) { return sel === '.hud-ring' ? [hud, idle] : sel === '.xring' ? [exec, stopped] : []; } };
  doc.timeline.currentTime = 401;
  context.syncSpinnerPhases(root);
  assert.equal(hud.wsAnimationStamp, 'ws-ring-chase|agent-a|1000');
  assert.equal(exec.wsAnimationStamp, 'xring|job-a|1000');
  assert.equal(exec.style['--ws-phase'], (-((401 + context.animationPhaseOffset('job-a', 1000)) % 1000)).toFixed(1) + 'ms');
  assert.equal(idle.wsAnimationStamp, undefined, 'idle HUD is not stamped');
  assert.equal(stopped.wsAnimationStamp, undefined, 'stopped exec is not stamped');
  assert.equal(idle.style['--ws-phase'], undefined);
  assert.equal(stopped.style['--ws-phase'], undefined);
  const prior = hud.style['--ws-phase'], execPrior = exec.style['--ws-phase'];
  hudAttrs['data-state'] = 'tool';
  doc.timeline.currentTime = 777;
  context.syncSpinnerPhases(root);
  assert.equal(hud.wsAnimationStamp, 'ws-ring-chase|agent-a|1000');
  assert.equal(hud.style['--ws-phase'], prior, 'thinking -> tool keeps phase');
  assert.equal(exec.style['--ws-phase'], execPrior, 'same exec identity keeps phase');
  hudAttrs['data-state'] = 'thinking';
  context.syncSpinnerPhases(root);
  assert.equal(hud.style['--ws-phase'], prior, 'tool -> thinking keeps phase');
});

test('horizontal blocks reuse the original pill slot with three decorative cells and no timers', () => {
  const { context, doc } = animationContext();
  doc.createElement = tag => ({ tagName: tag, children: [], attrs: {},
    setAttribute(k, v) { this.attrs[k] = v; }, appendChild(n) { this.children.push(n); } });
  const host = doc.createElement('span');
  host.className = 'spin';
  assert.equal(context.animationSpinBlocks(host), host);
  assert.equal(host.className, 'ws-spin-blocks');
  assert.equal(host.attrs['aria-hidden'], 'true');
  assert.deepEqual(host.children.map(n => n.tagName), ['i', 'i', 'i']);
  assert.equal(context.animationSpinBlocks(null), undefined, 'already-converted slots need no work');
  assert.equal(context.animationSpinBlocks().children.length, 3, 'delivery rows get a fresh strip');
});

test('standalone spinners carry a nonrecursive local mask, duration fallback and pause/hidden guards', () => {
  for (const [file, prefix] of [['login-gate.css', 'lg'], ['dashboard-companion-rig-studio.css', 'rs']]) {
    const css = fs.readFileSync(path.join(__dirname, '../assets', file), 'utf8');
    assert.match(css, new RegExp('--' + prefix + '-ring-mask: url\\("data:image/svg\\+xml'));
    assert.doesNotMatch(css, new RegExp('--' + prefix + '-ring-mask: var\\(--' + prefix + '-ring-mask'));
    assert.match(css, /var\(--T6, 0.75s\) steps\(6, end\) infinite/);
    assert.match(css, /:root\[data-animation-paused\]/);
    assert.match(css, /prefers-reduced-motion: reduce/);
    assert.match(css, /animation-play-state: paused !important/);
    assert.match(css, /:is\(\[hidden\], \[hidden\] \*\)::after \{ animation: none !important/);
  }
});
