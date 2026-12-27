'use strict';
// ui/recovery.js (the bundled connect/recovery view) against a stubbed DOM.
// Ported from scripts/recovery.test.cjs: the WKWebView / WebView2 transports
// are replaced by the Electron preload's `werkschaftLocal` API.

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const vm = require('node:vm');

const uiDir = path.resolve(__dirname, '../ui');
const indexHtml = fs.readFileSync(path.join(uiDir, 'index.html'), 'utf8');
const recoveryJs = fs.readFileSync(path.join(uiDir, 'recovery.js'), 'utf8');
const { splashStrings } = require('../electron/i18n.cjs');

class FakeElement {
  constructor(tag, { k, act, notice = false, hidden = false } = {}) {
    this.tagName = tag.toUpperCase();
    this.dataset = {};
    if (k !== undefined) this.dataset.k = k;
    if (act !== undefined) this.dataset.act = act;
    this.isNotice = notice;
    this.hidden = hidden;
    this.textContent = '';
    this.className = '';
    this.style = {};
    this.href = undefined;
    this.parentNode = null;
    this.children = [];
    this.listeners = new Map();
  }

  appendChild(child) {
    return this.insertBefore(child, null);
  }

  insertBefore(child, ref) {
    if (child.parentNode) {
      const siblings = child.parentNode.children;
      const idx = siblings.indexOf(child);
      if (idx !== -1) siblings.splice(idx, 1);
    }
    child.parentNode = this;
    if (ref) {
      const idx = this.children.indexOf(ref);
      if (idx === -1) throw new Error('Reference node is not a child');
      this.children.splice(idx, 0, child);
    } else {
      this.children.push(child);
    }
    return child;
  }

  get nextElementSibling() {
    if (!this.parentNode) return null;
    const siblings = this.parentNode.children;
    const idx = siblings.indexOf(this);
    return idx >= 0 && idx + 1 < siblings.length ? siblings[idx + 1] : null;
  }

  removeAttribute(name) {
    if (name === 'href') delete this.href;
  }

  closest(selector) {
    if (selector !== '[data-act]') return null;
    for (let cur = this; cur; cur = cur.parentNode) {
      if (cur.dataset && cur.dataset.act !== undefined) return cur;
    }
    return null;
  }

  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(fn);
  }

  click() {
    for (const fn of this.listeners.get('click') || []) fn({ target: this });
  }
}

function buildDom() {
  const keyed = {};
  const notices = [];
  const actions = [];

  const node = (tag, opts = {}) => {
    const el = new FakeElement(tag, opts);
    if (opts.k) keyed[opts.k] = el;
    if (opts.notice) notices.push(el);
    if (opts.act) actions.push(el);
    return el;
  };

  const main = node('main');

  const idle = node('section', { k: 'idle' });
  idle.appendChild(node('h1', { k: 'idleTitle' }));
  idle.appendChild(node('p', { k: 'idleCopy' }));
  const startupProgress = node('div', { k: 'startupProgress', hidden: true });
  startupProgress.appendChild(node('span', { k: 'startupLabel' }));
  startupProgress.appendChild(node('span', { k: 'startupStep' }));
  startupProgress.appendChild(node('div', { k: 'startupFill' }));
  idle.appendChild(startupProgress);
  idle.appendChild(node('button', { act: 'retry' }));
  idle.appendChild(node('p', { notice: true, hidden: true }));
  main.appendChild(idle);

  const crash = node('section', { k: 'crash', hidden: true });
  for (const k of [
    'cTag', 'cExitPill', 'cTitle', 'cCopy', 'cReason', 'cExitRow', 'cExit',
    'cDumpsRow', 'cDumpsPath', 'cDumpRow', 'cLatestDump',
  ]) crash.appendChild(node('span', { k }));
  const crashHtml = indexHtml.match(/<section [^>]*data-k="crash"[^>]*>([\s\S]*?)<\/section>/)[1];
  for (const [, act] of crashHtml.matchAll(/data-act="([^"]+)"/g)) crash.appendChild(node('button', { act }));
  crash.appendChild(node('p', { notice: true, hidden: true }));
  main.appendChild(crash);

  const failure = node('section', { k: 'failure', hidden: true });
  for (const k of [
    'fTag', 'fBundle', 'fReason', 'fCopy', 'fVariant',
    'fPathRow', 'fPath', 'fBundledRow', 'fBundled', 'fDetail', 'fLkg', 'fLog',
  ]) {
    failure.appendChild(node('span', { k }));
  }
  const fRetry = node('button', { act: 'retry' });
  const fRetryLabel = node('span');
  fRetry.appendChild(fRetryLabel);
  failure.appendChild(fRetry);
  failure.appendChild(node('button', { act: 'copy-diagnostics' }));
  failure.appendChild(node('button', { act: 'open-logs' }));
  failure.appendChild(node('p', { notice: true, hidden: true }));
  main.appendChild(failure);

  const blocked = node('section', { k: 'blocked', hidden: true });
  for (const k of [
    'bFloorPill', 'bTitle', 'bCopy', 'bBundledRow', 'bBundled',
    'bFloorRow', 'bFloor', 'bLkgRow', 'bLkg',
  ]) {
    blocked.appendChild(node('span', { k }));
  }
  const bActions = node('div', { k: 'bActions' });
  bActions.appendChild(node('button', { act: 'retry' }));
  bActions.appendChild(node('button', { act: 'open-logs' }));
  bActions.appendChild(node('button', { act: 'copy-diagnostics' }));
  blocked.appendChild(bActions);
  blocked.appendChild(node('p', { notice: true, hidden: true }));
  main.appendChild(blocked);

  const update = node('section', { k: 'update', hidden: true });
  for (const k of ['uPill', 'uTag', 'uTitle', 'uCopy', 'uProgress', 'uProgressLabel', 'uActions']) {
    update.appendChild(node('div', { k }));
  }
  update.appendChild(node('button', { k: 'uDownload' }));
  update.appendChild(node('button', { k: 'uRestart' }));
  update.appendChild(node('button', { k: 'uCheck' }));
  update.appendChild(node('a', { k: 'uLink', hidden: true }));
  main.appendChild(update);

  const diag = node('details', { k: 'diag', hidden: true });
  for (const k of ['dCode', 'dExit', 'dLogRow', 'dLog', 'dStage', 'dTail']) {
    diag.appendChild(node('span', { k }));
  }
  main.appendChild(diag);

  return { main, el: keyed, notices, actions, fRetryLabel };
}

function createHarness({
  transport = true,
  transportThrows = false,
  userActivation = { isActive: true },
  initialUpdateBridge = false,
  early = {},
  locale,
  strings,
} = {}) {
  const dom = buildDom();
  const posted = [];
  const timers = [];
  const docListeners = new Map();
  const winListeners = new Map();
  const subscribed = {};

  // The preload's werkschaftLocal: action() plus the two replaying listeners.
  // `early` holds values pushed before recovery.js registered.
  const local = {
    locale,
    strings,
    action(act) {
      if (transportThrows) throw new Error('transport closed');
      posted.push(act);
    },
    onRecovery(cb) { subscribed.recovery = cb; if ('recovery' in early) cb(early.recovery); },
    onStartupProgress(cb) { subscribed.startupProgress = cb; if ('startupProgress' in early) cb(early.startupProgress); },
    onNotice(cb) { subscribed.notice = cb; if ('notice' in early) cb(early.notice); },
  };

  const apiCalls = [];
  let statusHandler = null;
  const makeUpdateBridge = () => ({
    onStatus(cb) { statusHandler = cb; },
    download() { apiCalls.push('download'); },
    restart() { apiCalls.push('restart'); },
    check() { apiCalls.push('check'); },
  });

  const ctx = {
    Element: FakeElement,
    navigator: userActivation === undefined ? {} : { userActivation },
    document: {
      documentElement: { lang: 'en' },
      querySelectorAll(selector) {
        if (selector === '[data-k]') return Object.values(dom.el);
        if (selector === '[data-notice]') return dom.notices;
        if (selector === '[data-act]') return dom.actions;
        return [];
      },
      addEventListener(type, fn) {
        if (!docListeners.has(type)) docListeners.set(type, []);
        docListeners.get(type).push(fn);
      },
    },
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    setTimeout(fn, ms) {
      timers.push({ fn, ms });
      return timers.length;
    },
  };

  if (transport) ctx.werkschaftLocal = local;
  if (initialUpdateBridge) {
    ctx.werkschaftDesktop = { update: makeUpdateBridge() };
  }

  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(recoveryJs, ctx, { filename: 'recovery.js' });

  const dispatchDocClick = (target) => {
    for (const fn of docListeners.get('click') || []) fn({ target });
  };
  const attachUpdateBridge = () => {
    ctx.werkschaftDesktop = { update: makeUpdateBridge() };
    for (const fn of winListeners.get('werkschaft-update-ready') || []) fn();
  };
  const emitUpdateStatus = (next) => {
    assert.equal(typeof statusHandler, 'function', 'onStatus callback should be registered');
    statusHandler(next);
  };

  return {
    ctx,
    ...dom,
    posted,
    subscribed,
    timers,
    apiCalls,
    dispatchDocClick,
    attachUpdateBridge,
    emitUpdateStatus,
  };
}

test('harness covers every data-k key declared in ui/index.html', () => {
  const htmlKeys = Array.from(indexHtml.matchAll(/data-k="([^"]+)"/g), (m) => m[1]).sort();
  const { el } = createHarness();
  assert.deepEqual(Object.keys(el).sort(), htmlKeys);
});

test('initial state shows idle and hides failure, blocked, diag, and update before WAIT_MS', () => {
  const h = createHarness();
  assert.equal(h.el.idle.hidden, false);
  assert.equal(h.el.failure.hidden, true);
  assert.equal(h.el.blocked.hidden, true);
  assert.equal(h.el.diag.hidden, true);
  assert.equal(h.el.update.hidden, true);
  assert.equal(h.el.update.parentNode, h.main);
  assert.equal(h.el.update.nextElementSibling, h.el.diag);
  assert.equal(h.timers.length, 1);
  assert.equal(h.timers[0].ms, 1500);
});

test('the connect view opens in a neutral connecting state and never asks for a manual Retry', () => {
  // The markup is what paints before recovery.js runs.
  assert.match(indexHtml, /data-k="idleTitle">Connecting to your dashboard…</);
  assert.match(indexHtml, /data-k="idleCopy">Starting or attaching to the background service\.</);
  const stale = /Connect to your dashboard|Choose Connection/;
  assert.doesNotMatch(indexHtml, stale);
  assert.doesNotMatch(recoveryJs, stale);
  const h = createHarness();
  const connecting = (when) => {
    assert.equal(h.el.idle.hidden, false, when);
    assert.equal(h.el.idleTitle.textContent, 'Connecting to your dashboard…', when);
    assert.equal(h.el.idleCopy.textContent, 'Waiting for the background service to become ready.', when);
    assert.equal(h.el.idleCopy.hidden, false, when);
    assert.equal(h.el.startupProgress.hidden, true, when);
  };
  connecting('initial load');
  h.ctx.__werkschaftStartupProgress(null);
  connecting('null progress without a prior stage');
  h.ctx.__werkschaftStartupProgress({ stage: 'server', seq: 5, total: 7 });
  h.ctx.__werkschaftStartupProgress(null);
  connecting('progress cleared');
});

const STAGE_NAMES = ['lock', 'metadata', 'subsystems', 'agents', 'server', 'index', 'ready', 'cutover', 'cutover-recovered'];
const LOCALIZED = {
  en: { step: 'Step 1 of 7', retry: 'Retry', logs: 'Open Logs', lock: 'Acquiring daemon lock' },
  ko: { step: '7단계 중 1단계', retry: '다시 시도', logs: '로그 열기', lock: '백그라운드 서비스 잠금 확보 중' },
};

function assertLocalized(h, locale) {
  const strings = splashStrings(locale), expected = LOCALIZED[locale];
  assert.equal(h.ctx.document.documentElement.lang, locale);
  const labels = { retry: strings.retry, 'copy-diagnostics': strings.copyDiagnostics, 'open-logs': strings.openLogs };
  assert.equal(labels.retry, expected.retry);
  assert.equal(labels['open-logs'], expected.logs);
  for (const act of Object.keys(labels)) assert.ok(h.actions.some((button) => button.dataset.act === act), act);
  for (const button of h.actions) assert.equal(button.textContent, labels[button.dataset.act], button.dataset.act);
  assert.equal(strings.stages.lock, expected.lock);
  STAGE_NAMES.forEach((stage, i) => {
    // The cutover stages carry seq 0 on the wire and stay indeterminate.
    const seq = i < 7 ? i + 1 : 0;
    h.ctx.__werkschaftStartupProgress({ stage, seq, total: 7 });
    assert.equal(h.el.idleTitle.textContent, strings.startingTitle);
    assert.equal(h.el.startupLabel.textContent, strings.stages[stage], stage);
    assert.equal(h.el.startupStep.hidden, seq === 0, stage);
    assert.equal(h.el.startupStep.textContent, seq ? expected.step.replace('1', String(seq)) : '', stage);
  });
  for (const stage of ['custom-stage', 'constructor']) {
    h.ctx.__werkschaftStartupProgress({ stage, seq: null, total: null });
    assert.equal(h.el.startupLabel.textContent, strings.stageFallback, stage);
  }
  h.ctx.__werkschaftStartupProgress(null);
  assert.equal(h.el.idleTitle.textContent, strings.connectingTitle);
  assert.equal(h.el.idleCopy.textContent, strings.connectingCopy);
}

test('the connect view renders every stage, the step counter and the buttons in en and ko', () => {
  assert.equal(splashStrings('en').copyDiagnostics, 'Copy Diagnostics');
  assert.equal(splashStrings('ko').copyDiagnostics, '진단 정보 복사');
  for (const locale of ['en', 'ko']) {
    assertLocalized(createHarness({ locale, strings: splashStrings(locale) }), locale);
    // The page's built-in copy must equal the catalog the shell sends.
    assertLocalized(createHarness({ locale }), locale);
  }
  assertLocalized(createHarness({ locale: 'ko-KR' }), 'ko');
  assertLocalized(createHarness({ locale: 'fr-FR' }), 'en');
  assertLocalized(createHarness({ transport: false }), 'en');
});

test('a locale on a progress push relabels the page in place', () => {
  const h = createHarness({ locale: 'en', strings: splashStrings('en') });
  h.ctx.__werkschaftStartupProgress({ stage: 'lock', seq: 1, total: 7, locale: 'ko' });
  assert.equal(h.ctx.document.documentElement.lang, 'ko');
  assert.equal(h.el.startupLabel.textContent, LOCALIZED.ko.lock);
  assert.equal(h.el.startupStep.textContent, LOCALIZED.ko.step);
  assertLocalized(h, 'ko');
  h.ctx.__werkschaftStartupProgress({ stage: 'lock', seq: 1, total: 7 });
  assert.equal(h.el.startupLabel.textContent, LOCALIZED.ko.lock, 'a push without a locale keeps the current one');
  h.ctx.__werkschaftStartupProgress({ stage: 'lock', seq: 1, total: 7, locale: 'en' });
  assert.equal(h.el.startupStep.textContent, LOCALIZED.en.step);
  assertLocalized(h, 'en');
});

test('__werkschaftRecovery renders package error, start failure, LKG variants, and diagnostics', () => {
  const h = createHarness();

  // Package error with full metadata and LKG failed.
  h.ctx.__werkschaftRecovery({
    variant: 'DigestMismatch',
    bundledVersion: '0.52.2',
    reason: 'Bundled daemon failed digest verification',
    detail: 'sha256 mismatch',
    path: '/app/ws-mcp',
    logPath: '/tmp/shell.log',
    lkg: 'failed',
    lkgVersion: '0.52.1',
    exitCode: 42,
    stderrTail: 'fatal: bad digest\n',
  });

  assert.equal(h.el.idle.hidden, true);
  assert.equal(h.el.failure.hidden, false);
  assert.equal(h.el.blocked.hidden, true);
  assert.equal(h.el.diag.hidden, false);

  assert.equal(h.el.fTag.textContent, 'Daemon Package Error');
  assert.equal(h.el.fBundle.textContent, 'Bundled v0.52.2 · LKG v0.52.1 failed');
  assert.equal(h.el.fReason.textContent, 'Bundled daemon failed digest verification');
  assert.match(h.el.fCopy.textContent, /Package integrity validation rejected/);
  assert.match(h.el.fCopy.textContent, /Last-Known-Good \(LKG\) stage v0\.52\.1 did not become healthy/);
  assert.equal(h.el.fVariant.textContent, 'DaemonPackageError::DigestMismatch');
  assert.equal(h.el.fVariant.className, 'code code-fail');
  assert.equal(h.el.fPathRow.hidden, false);
  assert.equal(h.el.fPath.textContent, '/app/ws-mcp');
  assert.equal(h.el.fBundledRow.hidden, false);
  assert.equal(h.el.fBundled.textContent, 'v0.52.2');
  assert.equal(h.el.fDetail.textContent, '(sha256 mismatch)');
  assert.equal(h.el.fLkg.textContent, 'v0.52.1 did not become healthy');
  assert.equal(h.el.fLog.hidden, false);
  assert.equal(h.el.fLog.textContent, '/tmp/shell.log');

  // Diagnostics preview
  assert.equal(h.el.dCode.hidden, false);
  assert.equal(h.el.dExit.textContent, '42');
  assert.equal(h.el.dLogRow.hidden, false);
  assert.equal(h.el.dLog.textContent, '/tmp/shell.log');
  assert.equal(
    h.el.dStage.textContent,
    'daemon-start (exit_code=42, bundled=0.52.2, lkg=failed:0.52.1)'
  );
  assert.equal(h.el.dTail.textContent, 'fatal: bad digest\n');

  // Start failure with minimal fields and no exitCode/stderrTail.
  h.ctx.__werkschaftRecovery({ lkg: 'none' });
  assert.equal(h.el.fTag.textContent, 'Start Failed');
  assert.equal(h.el.fBundle.textContent, 'LKG None');
  assert.equal(h.el.fReason.textContent, 'Werkschaft could not start the bundled daemon');
  assert.match(h.el.fCopy.textContent, /could not bring the dashboard up, and no previous Last-Known-Good/);
  assert.equal(h.el.fVariant.textContent, '—');
  assert.equal(h.el.fVariant.className, '');
  assert.equal(h.el.fPathRow.hidden, true);
  assert.equal(h.el.fBundledRow.hidden, true);
  assert.equal(h.el.fLog.hidden, true);
  assert.equal(h.el.dCode.hidden, true);
  assert.equal(h.el.dLogRow.hidden, true);
  assert.equal(h.el.dStage.textContent, 'startup (lkg=none)');
  assert.equal(h.el.dTail.textContent, 'No daemon-start output was captured.');

  // Remaining LKG states: invalid, running, blocked, default.
  h.ctx.__werkschaftRecovery({ lkg: 'invalid' });
  assert.equal(h.el.fBundle.textContent, 'LKG Invalid');
  assert.equal(h.el.fLkg.textContent, 'Recorded stage failed revalidation');
  assert.match(h.el.fCopy.textContent, /failed revalidation\./);

  h.ctx.__werkschaftRecovery({ lkg: 'running', lkgVersion: 'v0.51.0' });
  assert.equal(h.el.fBundle.textContent, 'LKG v0.51.0 (running)');
  assert.equal(h.el.fLkg.textContent, 'Running on v0.51.0');
  assert.match(h.el.fCopy.textContent, /running the Last-Known-Good \(LKG\) stage v0\.51\.0\./);

  h.ctx.__werkschaftRecovery({ lkg: 'blocked', lkgVersion: '0.50.9' });
  assert.equal(h.el.fBundle.textContent, 'LKG v0.50.9 (blocked)');
  assert.equal(h.el.fLkg.textContent, 'v0.50.9 blocked by the minor floor');

  h.ctx.__werkschaftRecovery({});
  assert.equal(h.el.fBundle.textContent, 'LKG Not tried');
  assert.equal(h.el.fLkg.textContent, 'Not attempted');
  assert.equal(h.el.fCopy.textContent, 'Werkschaft could not bring the dashboard up.');

  // Reset to idle with null.
  h.ctx.__werkschaftRecovery(null);
  assert.equal(h.el.idle.hidden, false);
  assert.equal(h.el.failure.hidden, true);
  assert.equal(h.el.diag.hidden, true);
});

test('__werkschaftRecovery renders readable and unreadable floor-blocked states and relocates #update', () => {
  const h = createHarness();

  // Readable minor floor -> #update moves inside #blocked before #bActions.
  h.ctx.__werkschaftRecovery({
    floorBlocked: true,
    minorFloor: '0.52',
    bundledVersion: '0.52.2',
    lkg: 'blocked',
    lkgVersion: '0.51.9',
  });

  assert.equal(h.el.idle.hidden, true);
  assert.equal(h.el.failure.hidden, true);
  assert.equal(h.el.blocked.hidden, false);
  assert.equal(h.el.diag.hidden, false);
  assert.equal(h.el.bFloorPill.textContent, 'daemon-minor-floor: 0.52');
  assert.equal(h.el.bTitle.textContent, 'Cannot fall back to v0.51.9 to protect data compatibility');
  assert.match(h.el.bCopy.textContent, /advanced to minor floor 0\.52/);
  assert.match(h.el.bCopy.textContent, /Rolling back to LKG v0\.51\.9 is blocked/);
  assert.equal(h.el.bBundledRow.hidden, false);
  assert.equal(h.el.bBundled.textContent, 'v0.52.2');
  assert.equal(h.el.bFloorRow.hidden, false);
  assert.equal(h.el.bFloor.textContent, '0.52');
  assert.equal(h.el.bLkgRow.hidden, false);
  assert.equal(h.el.bLkg.textContent, 'v0.51.9 (blocked · cross-minor)');
  assert.match(h.el.dStage.textContent, /minor_floor=0\.52, floor_blocked=true/);
  assert.equal(h.el.update.parentNode, h.el.blocked);
  assert.equal(h.el.update.nextElementSibling, h.el.bActions);

  // Unreadable minor floor -> distinct title/copy/LKG label, #update stays inside #blocked.
  h.ctx.__werkschaftRecovery({
    floorBlocked: true,
    minorFloor: 'unreadable',
    bundledVersion: '0.52.2',
    lkg: 'blocked',
    lkgVersion: '0.51.9',
  });
  assert.equal(h.el.bFloorPill.textContent, 'daemon-minor-floor: unreadable');
  assert.equal(h.el.bTitle.textContent, 'Cannot fall back: daemon-minor-floor is unreadable');
  assert.match(h.el.bCopy.textContent, /daemon-minor-floor record could not be read/);
  assert.equal(h.el.bLkg.textContent, 'v0.51.9 (blocked · floor unreadable)');
  assert.equal(h.el.update.parentNode, h.el.blocked);
  assert.equal(h.el.update.nextElementSibling, h.el.bActions);

  // Leaving floor-blocked relocates #update back above #diag.
  h.ctx.__werkschaftRecovery({ reason: 'start failed' });
  assert.equal(h.el.blocked.hidden, true);
  assert.equal(h.el.failure.hidden, false);
  assert.equal(h.el.update.parentNode, h.main);
  assert.equal(h.el.update.nextElementSibling, h.el.diag);
});

test('__werkschaftRecoveryNotice updates and hides all notice elements', () => {
  const h = createHarness();
  assert.equal(h.notices.length, 4);
  for (const n of h.notices) assert.equal(n.hidden, true);

  h.ctx.__werkschaftRecoveryNotice('Diagnostics copied to clipboard.');
  for (const n of h.notices) {
    assert.equal(n.hidden, false);
    assert.equal(n.textContent, 'Diagnostics copied to clipboard.');
  }

  h.ctx.__werkschaftRecoveryNotice('   ');
  for (const n of h.notices) {
    assert.equal(n.hidden, true);
    assert.equal(n.textContent, '');
  }
});

test('WAIT_MS fallback reveals unavailable update card when no bridge binds', () => {
  const h = createHarness();
  assert.equal(h.el.update.hidden, true);
  assert.equal(h.timers.length, 1);
  assert.equal(h.timers[0].ms, 1500);

  h.timers[0].fn();
  assert.equal(h.el.update.hidden, false);
  assert.equal(h.el.uPill.className, 'pill');
  assert.equal(h.el.uPill.textContent, 'Unavailable');
  assert.equal(h.el.uTitle.textContent, 'Self-Update');
  assert.match(h.el.uCopy.textContent, /Self-update is unavailable in this build/);
  assert.equal(h.el.uProgress.hidden, true);
  assert.equal(h.el.uDownload.hidden, true);
  assert.equal(h.el.uRestart.hidden, true);
  assert.equal(h.el.uCheck.hidden, true);
  assert.equal(h.el.uLink.hidden, true);
  assert.equal(h.el.uActions.hidden, true);
});

test('self-update card state machine covers all 8 states and invokes bridge actions', () => {
  const h = createHarness();
  h.attachUpdateBridge();

  // 1. unchecked (initial null status after binding)
  assert.equal(h.el.update.hidden, false);
  assert.equal(h.el.uPill.className, 'pill');
  assert.equal(h.el.uPill.textContent, 'Not Checked');
  assert.equal(h.el.uTag.textContent, 'Self-Update Recovery');
  assert.equal(h.el.uTitle.textContent, 'Check for a Werkschaft update');
  assert.equal(h.el.uCheck.hidden, false);
  assert.equal(h.el.uDownload.hidden, true);
  assert.equal(h.el.uRestart.hidden, true);
  assert.equal(h.el.uActions.hidden, false);

  // 2. available (nested phase form)
  h.emitUpdateStatus({ state: 'phase', phase: { phase: 'available', version: '0.53.0' } });
  assert.equal(h.el.uPill.className, 'pill pill-ok');
  assert.equal(h.el.uPill.textContent, 'Update Available · v0.53.0');
  assert.equal(h.el.uTag.textContent, 'Self-Update Recovery');
  assert.equal(h.el.uTitle.textContent, 'Update to Werkschaft v0.53.0');
  assert.equal(h.el.uDownload.hidden, false);
  assert.equal(h.el.uRestart.hidden, true);
  assert.equal(h.el.uCheck.hidden, true);
  assert.equal(h.el.uProgress.hidden, true);

  // Blocked mode changes tag and title for available/ready.
  h.ctx.__werkschaftRecovery({ floorBlocked: true, minorFloor: '0.52' });
  assert.equal(h.el.uTag.textContent, 'Recommended Recovery');
  assert.equal(h.el.uTitle.textContent, 'Install a compatible hotfix');
  h.ctx.__werkschaftRecovery(null);

  // 3. downloading
  h.emitUpdateStatus({ state: 'downloading', version: 'v0.53.0' });
  assert.equal(h.el.uPill.className, 'pill pill-primary');
  assert.equal(h.el.uPill.textContent, 'Downloading · v0.53.0');
  assert.equal(h.el.uProgress.hidden, false);
  assert.equal(h.el.uProgressLabel.textContent, 'Downloading v0.53.0…');
  assert.equal(h.el.uActions.hidden, true);

  // 4. ready
  h.emitUpdateStatus({ state: 'ready', version: '0.53.0' });
  assert.equal(h.el.uPill.className, 'pill pill-ok');
  assert.equal(h.el.uPill.textContent, 'Ready to Install · v0.53.0');
  assert.equal(h.el.uRestart.hidden, false);
  assert.equal(h.el.uRestart.textContent, 'Restart to Update (v0.53.0)');
  assert.equal(h.el.uProgress.hidden, true);
  assert.equal(h.el.uActions.hidden, false);

  // 5. error (with custom message + downloadPage link)
  h.emitUpdateStatus({
    state: 'error',
    message: 'Network offline',
    downloadPage: 'https://example.invalid/releases',
  });
  assert.equal(h.el.uPill.className, 'pill pill-fail');
  assert.equal(h.el.uPill.textContent, 'Check Failed');
  assert.equal(h.el.uTitle.textContent, 'Could not check for updates');
  assert.equal(h.el.uCopy.textContent, 'Network offline');
  assert.equal(h.el.uCheck.hidden, false);
  assert.equal(h.el.uLink.hidden, false);
  assert.equal(h.el.uLink.href, 'https://example.invalid/releases');

  // 6. download-error (fallback message, no downloadPage removes href)
  h.emitUpdateStatus({ state: 'download-error', version: '0.53.0' });
  assert.equal(h.el.uPill.className, 'pill pill-fail');
  assert.equal(h.el.uPill.textContent, 'Download Failed');
  assert.equal(h.el.uTitle.textContent, 'Could not download Werkschaft v0.53.0');
  assert.equal(h.el.uCopy.textContent, 'The update download failed. Try again in a moment.');
  assert.equal(h.el.uLink.hidden, true);
  assert.equal(h.el.uLink.href, undefined);

  // 7. apply-error
  h.emitUpdateStatus({ state: 'apply-error', version: '0.53.0' });
  assert.equal(h.el.uPill.className, 'pill pill-fail');
  assert.equal(h.el.uPill.textContent, 'Install Failed');
  assert.equal(h.el.uTitle.textContent, 'Could not install Werkschaft v0.53.0');
  assert.equal(h.el.uCopy.textContent, 'The update could not be applied. Try again in a moment.');
  assert.equal(h.el.uCheck.hidden, false);

  // 8. default (e.g. up-to-date)
  h.emitUpdateStatus({ state: 'up-to-date' });
  assert.equal(h.el.uPill.className, 'pill');
  assert.equal(h.el.uPill.textContent, 'No Update Found');
  assert.equal(h.el.uTitle.textContent, 'No update is available right now');
  assert.equal(h.el.uCheck.hidden, false);

  // Blocked mode changes unchecked/default titles.
  h.ctx.__werkschaftRecovery({ floorBlocked: true, minorFloor: '0.52' });
  assert.equal(h.el.uTitle.textContent, 'No compatible hotfix yet');
  h.emitUpdateStatus({ state: 'unchecked' });
  assert.equal(h.el.uTitle.textContent, 'Look for a compatible hotfix');

  // Button click handlers call the bridge API.
  h.el.uDownload.click();
  h.el.uRestart.click();
  h.el.uCheck.click();
  assert.deepEqual(h.apiCalls, ['download', 'restart', 'check']);
});

test('self-update binds immediately when bridge is already present at script load', () => {
  const h = createHarness({ initialUpdateBridge: true });
  assert.equal(h.el.update.hidden, false);
  assert.equal(h.el.uPill.textContent, 'Not Checked');
});

test('[data-act] clicks go to werkschaftLocal.action, gated on userActivation', () => {
  const h = createHarness();
  // Direct button click and nested child click both resolve via closest('[data-act]').
  const copyBtn = h.actions.find((a) => a.dataset.act === 'copy-diagnostics');
  const logsBtn = h.actions.find((a) => a.dataset.act === 'open-logs');
  h.dispatchDocClick(h.fRetryLabel);
  h.dispatchDocClick(copyBtn);
  h.dispatchDocClick(logsBtn);
  // Non-Element target and Element without [data-act] ancestor are ignored.
  h.dispatchDocClick({ notAnElement: true });
  h.dispatchDocClick(h.el.fReason);
  assert.deepEqual(h.posted, ['retry', 'copy-diagnostics', 'open-logs']);

  // Inactive userActivation blocks dispatch.
  const blocked = createHarness({ userActivation: { isActive: false } });
  blocked.dispatchDocClick(blocked.actions[0]);
  assert.deepEqual(blocked.posted, []);

  // Missing navigator.userActivation still allows dispatch.
  const legacy = createHarness({ userActivation: undefined });
  legacy.dispatchDocClick(legacy.actions[0]);
  assert.deepEqual(legacy.posted, ['retry']);

  // A throwing transport does not surface an uncaught error.
  const broken = createHarness({ transportThrows: true });
  assert.doesNotThrow(() => broken.dispatchDocClick(broken.actions[0]));
  assert.deepEqual(broken.posted, []);

  // No transport at all (the page opened outside the shell): clicks do nothing.
  const bare = createHarness({ transport: false });
  assert.doesNotThrow(() => bare.dispatchDocClick(bare.actions[0]));
});

test('the shell\'s pushes reach the page, including ones sent before it loaded', () => {
  const h = createHarness({ early: { recovery: { reason: 'early failure', lkg: 'none' }, notice: 'Diagnostics copied to the clipboard' } });
  assert.equal(h.el.failure.hidden, false);
  assert.equal(h.el.fReason.textContent, 'early failure');
  for (const n of h.notices) assert.equal(n.textContent, 'Diagnostics copied to the clipboard');
  assert.equal(h.subscribed.recovery, h.ctx.__werkschaftRecovery);
  assert.equal(h.subscribed.notice, h.ctx.__werkschaftRecoveryNotice);
  h.subscribed.recovery(null);
  assert.equal(h.el.idle.hidden, false);
  h.subscribed.notice('');
  for (const n of h.notices) assert.equal(n.hidden, true);
  // Registration happens after the first render, so idle is right without a push.
  const quiet = createHarness();
  assert.equal(quiet.el.idle.hidden, false);
});

test('__werkschaftStartupProgress renders live stages, indeterminate fallback, early replay, and clears on null or failure', () => {
  const h = createHarness({
    early: { startupProgress: { stage: 'lock', seq: 1, total: 7 } },
  });
  assert.equal(h.subscribed.startupProgress, h.ctx.__werkschaftStartupProgress);
  assert.equal(h.el.idleTitle.textContent, 'Starting your dashboard');
  assert.equal(h.el.idleCopy.hidden, true);
  assert.equal(h.el.startupProgress.hidden, false);
  assert.equal(h.el.startupLabel.textContent, 'Acquiring daemon lock');
  assert.equal(h.el.startupStep.hidden, false);
  assert.equal(h.el.startupStep.textContent, 'Step 1 of 7');
  assert.equal(h.el.startupFill.className, 'progress-fill startup-fill');
  assert.equal(h.el.startupFill.style.width, '14%');

  const cases = [
    [{ stage: 'metadata', seq: 2, total: 7 }, 'Loading workspace metadata', 'Step 2 of 7', '29%'],
    [{ stage: 'subsystems', seq: 3, total: 7 }, 'Initializing subsystems', 'Step 3 of 7', '43%'],
    [{ stage: 'agents', seq: 4, total: 7 }, 'Reattaching sessions', 'Step 4 of 7', '57%'],
    [{ stage: 'server', seq: 5, total: 7 }, 'Starting dashboard server', 'Step 5 of 7', '71%'],
    [{ stage: 'index', seq: 6, total: 7 }, 'Refreshing session index', 'Step 6 of 7', '86%'],
    [{ stage: 'ready', seq: 9, total: 7 }, 'Ready', 'Step 7 of 7', '100%'],
  ];
  for (const [ev, label, step, width] of cases) {
    h.ctx.__werkschaftStartupProgress(ev);
    assert.equal(h.el.startupLabel.textContent, label);
    assert.equal(h.el.startupStep.textContent, step);
    assert.equal(h.el.startupFill.style.width, width);
  }

  // Indeterminate fallback when seq/total are omitted or invalid, and unknown stage fallback.
  h.ctx.__werkschaftStartupProgress({ stage: 'custom-stage', seq: null, total: null });
  assert.equal(h.el.startupProgress.hidden, false);
  assert.equal(h.el.startupLabel.textContent, 'Starting dashboard…');
  assert.equal(h.el.startupStep.hidden, true);
  assert.equal(h.el.startupStep.textContent, '');
  assert.equal(h.el.startupFill.className, 'progress-fill startup-fill is-indeterminate');
  assert.equal(h.el.startupFill.style.width, '');

  // Clearing with null restores the neutral connecting copy (older-daemon fallback).
  h.ctx.__werkschaftStartupProgress(null);
  assert.equal(h.el.idleTitle.textContent, 'Connecting to your dashboard…');
  assert.equal(h.el.idleCopy.hidden, false);
  assert.equal(h.el.startupProgress.hidden, true);
  assert.equal(h.el.startupLabel.textContent, '');
  assert.equal(h.el.startupStep.textContent, '');
  assert.equal(h.el.startupFill.className, 'progress-fill startup-fill');
  assert.equal(h.el.startupFill.style.width, '0%');

  // Failure clears any active startupProgress and stays clear when returning to idle.
  h.ctx.__werkschaftStartupProgress({ stage: 'agents', seq: 4, total: 7 });
  h.ctx.__werkschaftRecovery({ reason: 'start failed', lkg: 'none' });
  assert.equal(h.el.idle.hidden, true);
  assert.equal(h.el.startupProgress.hidden, true);
  h.ctx.__werkschaftRecovery(null);
  assert.equal(h.el.idle.hidden, false);
  assert.equal(h.el.idleTitle.textContent, 'Connecting to your dashboard…');
  assert.equal(h.el.idleCopy.hidden, false);
  assert.equal(h.el.startupProgress.hidden, true);
});

test('renderer crash recovery replaces daemon diagnostics and hides stale progress and updates', () => {
  const recovery = {
    kind: 'renderer-crash-loop', reason: 'oom', exitCode: -9,
    crashDumpsPath: '~/Crashpad', latestDump: 'last.dmp',
  };
  const h = createHarness({ early: { recovery } });
  const { el } = h;
  h.subscribed.startupProgress({ stage: 'metadata', seq: 2, total: 7 });
  h.timers[0].fn();
  h.attachUpdateBridge();
  h.emitUpdateStatus({ state: 'phase', phase: { phase: 'available', version: '2.0.0' } });
  for (const key of ['idle', 'failure', 'blocked', 'diag', 'update', 'startupProgress']) assert.ok(el[key].hidden, key);
  for (const key of ['crash', 'cExitPill', 'cExitRow', 'cDumpsRow', 'cDumpRow']) assert.equal(el[key].hidden, false, key);
  assert.match(el.cTitle.textContent, /renderer/i);
  assert.equal(el.cReason.textContent, 'oom');
  assert.equal(el.cExit.textContent, '-9');
  assert.equal(el.cDumpsPath.textContent, '~/Crashpad');
  assert.equal(el.cLatestDump.textContent, 'last.dmp');
  for (const button of h.actions.filter(a => a.parentNode === el.crash)) h.dispatchDocClick(button);
  assert.deepEqual(h.posted.sort(), ['copy-diagnostics', 'open-logs', 'retry']);
  h.subscribed.recovery({ ...recovery, exitCode: null, latestDump: null });
  assert.ok(el.cExitPill.hidden);
  assert.equal(el.cExit.textContent, 'Unavailable');
  assert.equal(el.cLatestDump.textContent, 'None captured');
  h.subscribed.recovery(null);
  assert.equal(el.idle.hidden, false);
  assert.ok(el.crash.hidden);
  assert.ok(el.startupProgress.hidden);
  assert.equal(el.cReason.textContent, '');
  h.subscribed.recovery({ reason: 'daemon failed', lkg: 'none' });
  assert.equal(el.failure.hidden, false);
  assert.equal(el.diag.hidden, false);
  assert.ok(el.crash.hidden);
});
