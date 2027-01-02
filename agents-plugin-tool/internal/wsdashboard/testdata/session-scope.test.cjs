// Offline VM contract only: no server, browser, executable probe or child process.
// dashboard-session-scope.js: what a session starts is disposed of, newest
// first, exactly once, at the reset before the next session boots.
const assert = require('node:assert/strict');
const test = require('node:test');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

function scope() {
  const timers = new Map();
  let next = 0;
  const context = vm.createContext({
    setInterval(fn, ms) { const id = ++next; timers.set(id, { fn, ms, kind: 'interval' }); return id; },
    clearInterval(id) { timers.delete(id); },
    setTimeout(fn, ms) { const id = ++next; timers.set(id, { fn, ms, kind: 'timeout' }); return id; },
    clearTimeout(id) { timers.delete(id); },
    requestAnimationFrame(fn) { const id = ++next; timers.set(id, { fn, kind: 'raf' }); return id; },
    cancelAnimationFrame(id) { timers.delete(id); },
    AbortController,
  });
  context.window = context;
  vm.runInContext('(function () {' + readAssetSource('wsdashboard', 'dashboard-session-scope.js') +
    '\nthis.api = { sessionScoped, sessionInterval, sessionTimeout, sessionRaf, sessionObserve, sessionOn, sessionAbort, sessionDispose,' +
    ' onSessionReset, onSessionBoot, sessionCurrent, sessionRun, hooks: function () { return [sessionResetHooks, sessionBootHooks]; },' +
    ' bump: function () { sessionEpoch++; }, size: function () { return sessionScope.length; } };\n}).call(this);', context);
  return { api: context.api, timers };
}

test('a reset disposes of every registration newest first, once', () => {
  const { api, timers } = scope();
  const order = [];
  api.sessionScoped(() => order.push('a'));
  api.sessionInterval(() => {}, 1000);
  api.sessionTimeout(() => {}, 50);
  api.sessionRaf(() => {});
  const observer = { disconnected: 0, disconnect() { this.disconnected++; } };
  assert.equal(api.sessionObserve(observer), observer);
  const target = { added: [], removed: [], addEventListener(t, fn) { this.added.push(t); }, removeEventListener(t, fn) { this.removed.push(t); } };
  api.sessionOn(target, 'scroll', () => {});
  const ctl = api.sessionAbort();
  api.sessionScoped(() => order.push('b'));
  assert.equal(timers.size, 3);
  assert.deepEqual(target.added, ['scroll']);
  assert.equal(api.sessionDispose(), 8);
  assert.deepEqual(order, ['b', 'a']);
  assert.equal(timers.size, 0);
  assert.equal(observer.disconnected, 1);
  assert.deepEqual(target.removed, ['scroll']);
  assert.equal(ctl.signal.aborted, true);
  assert.equal(api.size(), 0);
  assert.equal(api.sessionDispose(), 0, 'a second reset has nothing left');
  assert.deepEqual(order, ['b', 'a']);
});

test('an early disposal is skipped at the reset, and a failure blocks no other', () => {
  const { api } = scope();
  let runs = 0, after = 0;
  const early = api.sessionScoped(() => runs++);
  early();
  early();
  api.sessionScoped(() => after++);
  api.sessionScoped(() => { throw new Error('boom'); });
  api.sessionDispose();
  assert.equal(runs, 1);
  assert.equal(after, 1);
  assert.equal(api.sessionScoped(null), null, 'a non-function is not registered');
  assert.equal(api.size(), 0);
});

test('registrations after a reset belong to the next session', () => {
  const { api, timers } = scope();
  api.sessionInterval(() => {}, 1000);
  api.sessionDispose();
  api.sessionInterval(() => {}, 1000);
  assert.equal(timers.size, 1);
  api.sessionDispose();
  assert.equal(timers.size, 0);
});

test('a fired timeout or frame leaves the list; one pending stays until the reset', () => {
  const { api, timers } = scope();
  const ran = [];
  const fire = id => { const t = timers.get(id); timers.delete(id); t.fn(7); };
  const a = api.sessionTimeout(() => ran.push('a'), 10);
  const b = api.sessionRaf(t => ran.push('b' + t));
  api.sessionTimeout(() => ran.push('c'), 10);
  assert.equal(api.size(), 3);
  fire(a);
  fire(b);
  assert.deepEqual(ran, ['a', 'b7']);
  assert.equal(api.size(), 1, 'only the pending timeout is left');
  for (let i = 0; i < 50; i++) fire(api.sessionTimeout(() => {}, 1));
  assert.equal(api.size(), 1, 'many fired timers never grow the list');
  assert.equal(api.sessionDispose(), 1);
  assert.equal(timers.size, 0);
});

test('hooks outlive resets, and a check holds only until the next one', () => {
  const { api } = scope();
  const ran = [];
  api.onSessionReset(() => ran.push('reset'));
  api.onSessionReset(() => { throw new Error('boom'); });
  api.onSessionReset(() => ran.push('reset2'));
  api.onSessionBoot(() => ran.push('boot'));
  api.onSessionBoot('not a function');
  const [resets, boots] = api.hooks();
  assert.equal(resets.length, 5);
  assert.equal(boots.length, 1);
  api.sessionRun(resets);
  api.sessionRun(resets);
  api.sessionRun(boots);
  assert.deepEqual(ran, ['reset', 'reset2', 'reset', 'reset2', 'boot']);
  const current = api.sessionCurrent();
  assert.equal(current(), true);
  api.bump();
  assert.equal(current(), false, 'an answer started before a reset is late');
  assert.equal(api.sessionCurrent()(), true);
});

function scopeWithClock(nowValues, opts) {
  const timers = new Map();
  const stages = [];
  let next = 0, i = 0;
  const now = () => { const v = nowValues[Math.min(i, nowValues.length - 1)]; i++; return v; };
  const ctxObj = {
    setInterval(fn, ms) { const id = ++next; timers.set(id, { fn, ms, kind: 'interval' }); return id; },
    clearInterval(id) { timers.delete(id); },
    setTimeout(fn, ms) { const id = ++next; timers.set(id, { fn, ms, kind: 'timeout' }); return id; },
    clearTimeout(id) { timers.delete(id); },
    performance: { now },
    WsJank: { stage(phase, meta, t0, durMs) { stages.push({ phase, meta: { op: meta.op, site: meta.site }, t0, durMs }); } },
    AbortController,
  };
  if (!opts || !opts.noRaf) {
    ctxObj.requestAnimationFrame = fn => { const id = ++next; timers.set(id, { fn, kind: 'raf' }); return id; };
    ctxObj.cancelAnimationFrame = id => { timers.delete(id); };
  }
  const context = vm.createContext(ctxObj);
  context.window = context;
  vm.runInContext('(function () {' + readAssetSource('wsdashboard', 'dashboard-session-scope.js') +
    '\nthis.api = { sessionRaf, sessionDispose, size: function () { return sessionScope.length; } };\n}).call(this);', context);
  return { api: context.api, timers, stages };
}

test('sessionRaf emits WsJank.stage only when durMs >= 16 and preserves 1-arg backward compatibility', () => {
  const { api, timers, stages } = scopeWithClock([10, 26, 30, 30, 40, 55.9, 60, 80, 100, 125]);
  const fire = id => { const t = timers.get(id); timers.delete(id); t.fn(1); };

  // Threshold boundary: durMs === 16 emits with fn.name fallback
  function namedCb() {}
  fire(api.sessionRaf(namedCb));
  assert.equal(stages.length, 1);
  assert.deepEqual(stages[0], { phase: 'raf', meta: { op: 'namedCb', site: 'namedCb' }, t0: 10, durMs: 16 });

  // Fast frames emit nothing (0ms and 15.9ms)
  fire(api.sessionRaf(() => {}, 'fastZero'));
  fire(api.sessionRaf(() => {}, 'fastUnder'));
  assert.equal(stages.length, 1);

  // Anonymous fallback when 1-arg and no name
  fire(api.sessionRaf(() => {}));
  assert.equal(stages.length, 2);
  assert.deepEqual(stages[1], { phase: 'raf', meta: { op: 'anonymous', site: 'anonymous' }, t0: 60, durMs: 20 });

  // Explicit tag overrides fn.name
  function otherName() {}
  fire(api.sessionRaf(otherName, 'explicitTag'));
  assert.equal(stages.length, 3);
  assert.deepEqual(stages[2], { phase: 'raf', meta: { op: 'explicitTag', site: 'explicitTag' }, t0: 100, durMs: 25 });
});

test('sessionRaf records slow throwing callbacks without swallowing errors and covers setTimeout fallback', () => {
  const { api, timers, stages } = scopeWithClock([5, 25]);
  const id = api.sessionRaf(() => { throw new Error('raf-boom'); }, 'throwTag');
  const entry = timers.get(id);
  timers.delete(id);
  assert.throws(() => entry.fn(0), /raf-boom/);
  assert.equal(stages.length, 1);
  assert.deepEqual(stages[0], { phase: 'raf', meta: { op: 'throwTag', site: 'throwTag' }, t0: 5, durMs: 20 });

  const fb = scopeWithClock([10, 30], { noRaf: true });
  let fbCalled = false;
  const fbId = fb.api.sessionRaf(() => { fbCalled = true; }, 'fallbackTag');
  const fbEntry = fb.timers.get(fbId);
  fb.timers.delete(fbId);
  fbEntry.fn();
  assert.equal(fbCalled, true);
  assert.equal(fb.stages.length, 1);
  assert.deepEqual(fb.stages[0], { phase: 'raf', meta: { op: 'fallbackTag', site: 'fallbackTag' }, t0: 10, durMs: 20 });
});

test('all production sessionRaf call sites pass an explicit non-empty tag or named function', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  const assetsDir = path.join(__dirname, '..', 'assets');
  const files = fs.readdirSync(assetsDir).filter(f => f.endsWith('.js'));
  const untagged = [];
  for (const file of files) {
    const src = fs.readFileSync(path.join(assetsDir, file), 'utf8');
    const re = /\bsessionRaf\s*\(/g;
    let m;
    while ((m = re.exec(src))) {
      // Skip the function declaration itself.
      const before = src.slice(Math.max(0, m.index - 12), m.index);
      if (/function\s+$/.test(before)) continue;
      // Find matching closing paren for this invocation.
      let depth = 1, i = m.index + m[0].length, hasTopComma = false;
      while (i < src.length && depth > 0) {
        const ch = src[i];
        if (ch === '"' || ch === "'" || ch === '`') {
          const q = ch; i++;
          while (i < src.length && src[i] !== q) { if (src[i] === '\\') i++; i++; }
        } else if (ch === '(') depth++;
        else if (ch === ')') depth--;
        else if (ch === ',' && depth === 1) hasTopComma = true;
        i++;
      }
      const argsText = src.slice(m.index + m[0].length, i - 1);
      const line = src.slice(0, m.index).split('\n').length;
      const isNamedIdent = /^[A-Za-z_$][A-Za-z0-9_$]*$/.test(argsText.trim());
      if (hasTopComma) {
        const lastComma = argsText.lastIndexOf(',');
        const tagText = argsText.slice(lastComma + 1).trim();
        if (!/^["'][^"']+["']$/.test(tagText)) untagged.push(`${file}:${line} (${tagText})`);
      } else if (!isNamedIdent) {
        untagged.push(`${file}:${line}`);
      }
    }
  }
  assert.deepEqual(untagged, []);
});
