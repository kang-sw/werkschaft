'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');

const { resolveLocale, translate, messages, localizeDaemonReason, splashStrings } = require('../electron/i18n.cjs');
const policy = require('../electron/main-policy.cjs');
const trayMenu = require('../electron/tray-menu.cjs');
const closeModule = require('../electron/close.cjs');
const shellUpdater = require('../electron/shell-updater.cjs');
const runtimeManager = require('../electron/runtime-manager.cjs');
const rescue = require('../electron/remote-lock-rescue.cjs');
const daemonNotice = require('../electron/daemon-notice.cjs');

const placeholders = (text) => [...text.matchAll(/\{([A-Za-z0-9_]+)\}/g)].map((m) => m[1]).sort();

test('resolveLocale: ko tags select ko, everything else falls back to en', () => {
  assert.equal(resolveLocale(), 'en');
  assert.equal(resolveLocale('en'), 'en');
  assert.equal(resolveLocale('en-US'), 'en');
  assert.equal(resolveLocale('fr-FR'), 'en');
  assert.equal(resolveLocale(''), 'en');
  assert.equal(resolveLocale(undefined), 'en');
  assert.equal(resolveLocale(null), 'en');
  assert.equal(resolveLocale('ko'), 'ko');
  assert.equal(resolveLocale('ko-KR'), 'ko');
  assert.equal(resolveLocale('KO_kr'), 'ko');
  assert.equal(resolveLocale(' ko-KP '), 'ko');
  assert.equal(resolveLocale(() => 'ko-KR'), 'ko');
  assert.equal(resolveLocale(() => 'en-US'), 'en');
  assert.equal(resolveLocale(() => { throw new Error('no locale'); }), 'en');
  assert.equal(resolveLocale(() => undefined), 'en');
});

test('catalog parity: identical nonempty en/ko keys with identical placeholders', () => {
  const enKeys = Object.keys(messages.en).sort();
  const koKeys = Object.keys(messages.ko).sort();
  assert.deepEqual(koKeys, enKeys);
  assert.ok(enKeys.length > 50, 'catalog covers the dialog surface');
  for (const key of enKeys) {
    assert.equal(typeof messages.en[key], 'string', key);
    assert.equal(typeof messages.ko[key], 'string', key);
    assert.ok(messages.en[key].trim().length > 0, `en ${key} nonempty`);
    assert.ok(messages.ko[key].trim().length > 0, `ko ${key} nonempty`);
    assert.deepEqual(placeholders(messages.ko[key]), placeholders(messages.en[key]), key);
  }
});

test('every catalog key expands fully in both locales with complete placeholder values', () => {
  const sentinel = (name) => `TESTVAL-${name}-TESTVAL`;
  for (const key of Object.keys(messages.en)) {
    const names = [...new Set([...placeholders(messages.en[key]), ...placeholders(messages.ko[key])])];
    const values = Object.fromEntries(names.map((name) => [name, sentinel(name)]));
    for (const locale of ['en', 'ko']) {
      const output = translate(locale, key, values);
      assert.equal(typeof output, 'string', `${locale} ${key}`);
      assert.ok(output.trim().length > 0, `${locale} ${key} nonempty after expansion`);
      assert.equal(/\{[A-Za-z0-9_]+\}/.test(output), false, `${locale} ${key} has no unexpanded placeholder: ${output}`);
      for (const name of names) {
        assert.ok(output.includes(sentinel(name)), `${locale} ${key} expands {${name}}`);
      }
    }
  }
});

test('no ampersand anywhere in the catalog (no Win32 mnemonic truncation)', () => {
  for (const locale of ['en', 'ko']) {
    for (const [key, value] of Object.entries(messages[locale])) {
      assert.equal(value.includes('&'), false, `${locale} ${key} must not contain an ampersand`);
    }
  }
});

test('translate interpolates named values and leaves missing placeholders intact', () => {
  assert.equal(translate('en', 'updater.restartLabel', { version: '1.2.3' }), 'Restart to Update (v1.2.3)');
  assert.equal(translate('ko', 'updater.restartLabel', { version: '1.2.3' }), '업데이트 적용을 위해 재시작 (v1.2.3)');
  assert.equal(translate('ko-KR', 'common.ok'), '확인');
  assert.match(translate('en', 'updater.restartLabel'), /\{version\}/);
  assert.throws(() => translate('en', 'no.such.key'), /Unknown Desktop translation/);
});

test('cutover consent copy is verbatim in both locales with runtime versions', () => {
  const en = translate('en', 'cutover.consent.message', { target: '0.57.0', prev: '0.56.2' });
  assert.match(en, /Active sessions from the previous version \(0\.56\.2\) must stop before Werkschaft 0\.57\.0 can start\./);
  assert.match(en, /• Stop Sessions and Upgrade: Stops running sessions and background jobs, then starts the 0\.57\.0 upgrade\./);
  assert.match(en, /force-stops its remaining background processes and retries automatically/);
  assert.match(en, /or shows the normal connection failure if it cannot continue/);
  assert.equal(en.includes('앱이 종료됩니다'), false);
  const enForce = translate('en', 'cutover.forceRetry.message', { reason: 'termination_failed', survivors: '• ws-mcp.exe (PID 4242)' });
  assert.match(enForce, /Reason: termination_failed/);
  assert.match(enForce, /• ws-mcp\.exe \(PID 4242\)/);
  assert.match(enForce, /Force-Stop All ws-mcp and Retry/);
  assert.equal(translate('en', 'common.forceStopAllWerkschaftRetry'), 'Force-Stop All ws-mcp and Retry');
  assert.equal(translate('ko', 'common.forceStopAllWerkschaftRetry'), '모든 ws-mcp 강제 종료 후 재시도');
  assert.match(translate('en', 'cutover.floorUnknown'), /nothing was stopped/);
  assert.match(translate('en', 'cutover.floorUnknown'), /Install a current Werkschaft release, then retry\./);
  assert.match(translate('ko', 'cutover.floorUnknown'), /최신 Werkschaft 릴리스를 설치한 뒤 다시 시도하세요/);
  assert.match(en, /• Cancel: Keeps your current sessions running\./);
  const ko = translate('ko', 'cutover.consent.message', { target: '0.57.0', prev: '0.56.2' });
  assert.match(ko, /Werkschaft 0\.57\.0 버전을 시작하려면 이전 버전\(0\.56\.2\)에서 실행 중인 세션과 작업을 먼저 종료해야 합니다\./);
  assert.equal(translate('en', 'cutover.consent.title'), 'Stop running sessions and upgrade?');
  assert.equal(translate('ko', 'cutover.consent.title'), '실행 중인 세션을 종료하고 업그레이드할까요?');
  assert.equal(translate('en', 'common.stopSessionsAndUpgrade'), 'Stop Sessions and Upgrade');
  assert.equal(translate('ko', 'common.stopSessionsAndUpgrade'), '세션 종료 후 업그레이드');
});

test('remote rescue prompt localizes counts, profiles and legacy phrasing', () => {
  const en = rescue.buildRescuePromptMessage({ count: 2, profiles: ['builder-1'] });
  assert.equal(en, '2 remote job records could not be verified as finished.\nProfiles: builder-1.\n\nContinuing will stop the background service without confirming remote cleanup. Unverified remote work may still be running.');
  const ko = rescue.buildRescuePromptMessage({ count: 1, profiles: ['builder-1', 'offload2'], locale: 'ko' });
  assert.match(ko, /원격 작업 기록이 1건 남아 있습니다\.\n프로필: builder-1, offload2\./);
  assert.match(ko, /백그라운드 서비스를 종료합니다\. 원격 서버에서 작업이 계속 실행될 수 있습니다\./);
  const legacyKo = rescue.buildRescuePromptMessage({ count: 3, legacy: true, profiles: [], locale: 'ko' });
  assert.match(legacyKo, /백그라운드 서비스를 종료한 뒤 업그레이드를 시도합니다\./);
  assert.equal(rescue.remoteLockRescueMessage(null, 'ko'), '확인되지 않은 원격 작업이 계속 실행 중일 수 있습니다.');
  assert.equal(rescue.remoteLockRescueMessage(null), rescue.REMOTE_LOCK_RESCUE_FALLBACK);
  assert.equal(rescue.REMOTE_LOCK_RESCUE_TITLE, 'Unverified remote jobs detected');
});

test('close helpers localize questions, successor and full-stop reports', () => {
  assert.equal(closeModule.fullQuitQuestion(0, true, 'ko'), null);
  assert.match(closeModule.fullQuitQuestion(1, true, 'ko'), /실행 중인 세션 1개/);
  assert.match(closeModule.fullQuitQuestion(3, false, 'ko'), /실행 중인 세션 3개/);
  assert.match(closeModule.fullQuitQuestion(3, false, 'ko'), /저장하지 않은 내용이 있을 수 있습니다\./);
  assert.match(closeModule.fullQuitQuestion(null, true, 'ko'), /셀 수 없습니다/);
  assert.ok(closeModule.successorMessage('0.57.0', 'ko').includes('새 빈 백그라운드 서비스를 시작했습니다 (버전 0.57.0).'));
  const report = closeModule.fullStopReport({ kind: 'unsupported' }, undefined, 'ko');
  assert.match(report.message, /백그라운드 서비스가 이 앱보다 오래되어/);
  assert.equal(closeModule.fullStopReport(null, new Error('SECRET'), 'ko').message.includes('SECRET'), false);
});

test('shell updater error normalization stays strict before localization', () => {
  const n = shellUpdater.normalizeCheckErrorMessage;
  assert.equal(n('Could not reach the update feed.'), 'Could not reach the update feed.');
  assert.equal(n('Could not reach the update feed.', 'ko'), '업데이트 피드에 연결하지 못했습니다.');
  assert.equal(n('https://example.invalid/x?token=SECRET', 'ko'), '업데이트를 확인하지 못했습니다. 네트워크 연결을 확인하고 다시 시도하세요.');
  assert.equal(n(undefined, 'ko'), '업데이트를 확인하지 못했습니다. 네트워크 연결을 확인하고 다시 시도하세요.');
  assert.equal(n('GitHub API rate limit exceeded (HTTP 403). Retry later.', 'ko'),
    'GitHub API 사용 제한을 초과했습니다(HTTP 403). 나중에 다시 시도하세요.');
  assert.match(n('runtime needs shell API 3, this shell provides 2', 'ko'), /API는 3이지만.*API는 2입니다\./);
  assert.equal(shellUpdater.normalizeDownloadErrorMessage('The update signature could not be verified.', 'ko'),
    '업데이트 서명을 검증하지 못했습니다.');
  assert.equal(shellUpdater.normalizeDownloadErrorMessage('raw SECRET error', 'ko'), 'Werkschaft 업데이트를 다운로드하지 못했습니다.');
  assert.equal(shellUpdater.normalizeDownloadErrorMessage('raw SECRET error', 'en'), 'raw SECRET error');
  assert.equal(shellUpdater.menuLabel(null, 'ko'), '업데이트 확인…');
  assert.equal(shellUpdater.menuLabel('1.3.0', 'ko'), '업데이트 적용을 위해 재시작 (v1.3.0)');
  assert.equal(trayMenu.menuLabel('1.3.0', 'ko'), '업데이트 적용을 위해 재시작 (v1.3.0)');
});

test('tray and app menus localize in ko while en defaults stay unchanged', () => {
  const tray = trayMenu.trayTemplate(trayMenu.menuLabel(null, 'ko'), () => {}, null, 'ko');
  assert.deepEqual(tray.map((i) => (i.type === 'separator' ? '-' : i.label)),
    ['Werkschaft 열기', '업데이트 확인…', '진단', '-', '강제 새로고침', '창 다시 열기', '-', '창 닫기', '백그라운드까지 완전 종료…']);
  const menu = trayMenu.appMenuTemplate({ platform: 'win32', updateLabel: 'x', click: () => {}, locale: 'ko' });
  assert.equal(menu.find((m) => m.label === '연결').submenu.find((i) => i.id === trayMenu.MENU.COPY_LOGIN).label, '브라우저 로그인 링크 복사');
  assert.ok(menu.find((m) => m.label === '보기'));
  assert.equal(trayMenu.devtoolsItem('darwin', 'ko').label, '개발자 도구 토글');
  assert.equal(trayMenu.devtoolsItem('win32').label, 'Open Developer Tools');
  assert.equal(trayMenu.CHECK_LABEL, 'Check for Updates…');
});

test('renderer recovery keys exist in both locales without ampersands (261224, (7365)c)', () => {
  const keys = ['tray.reopenWindow', 'recovery.unresponsive.title', 'recovery.unresponsive.message',
    'recovery.unresponsive.detail', 'recovery.unresponsive.keepWaiting', 'recovery.unresponsive.forceReload',
    'recovery.unresponsive.reopenWindow'];
  for (const key of keys) {
    for (const locale of ['en', 'ko']) {
      const value = messages[locale][key];
      assert.equal(typeof value, 'string', `${locale} ${key}`);
      assert.ok(value.length > 0, `${locale} ${key}`);
      assert.equal(value.includes('&'), false, `${locale} ${key}`);
    }
  }
  assert.equal(messages.en['recovery.unresponsive.keepWaiting'], 'Keep Waiting');
  assert.equal(messages.ko['recovery.unresponsive.forceReload'], messages.ko['tray.forceReload']);
  assert.equal(messages.ko['tray.reopenWindow'], '창 다시 열기');
});

test('main-policy titles localize fallback and recovery surfaces', () => {
  assert.equal(policy.fallbackTitle('1.2.3'), 'Werkschaft — Safe Fallback v1.2.3');
  assert.equal(policy.fallbackTitle('1.2.3', 'ko'), 'Werkschaft — 안전 폴백 v1.2.3');
  assert.equal(policy.windowOptions({ main: true, platform: 'darwin', locale: 'ko' }).title, 'Werkschaft — 연결 중…');
  assert.equal(policy.windowOptions({ main: true, platform: 'darwin' }).title, policy.MAIN_TITLE_CONNECTING);
  assert.equal(policy.localTitle('connect', {}, 'ko'), 'Werkschaft — 복구 중');
  assert.equal(policy.localTitle('connect', { floor_blocked: true }, 'ko'), 'Werkschaft — 복구 중(폴백 차단됨)');
  assert.match(policy.fallbackText('1.0.0', 'ko'), /안전 폴백 v1\.0\.0으로 실행 중입니다/);
  const notice = policy.connectNotice({ fallback: { lkgVersion: '0.9.0' } }, 'ko');
  assert.equal(notice.title, 'Werkschaft — 안전 폴백 v0.9.0');
});

test('runtime-manager messages and daemon notice localize without losing en defaults', () => {
  assert.match(runtimeManager.fullStopMessage({ kind: 'unsupported' }, 'ko'), /백그라운드 서비스가 이 앱보다 오래되어/);
  assert.match(runtimeManager.fullStopMessage({ kind: 'incomplete', remaining: 2 }, 'ko'), /세션 2개를 종료하지 못해/);
  assert.equal(runtimeManager.fullStopMessage({ kind: 'stopped' }),
    'Every session was stopped, but the background service did not exit. Werkschaft stays open.');
  const ko = daemonNotice.daemonNoticeScript('http://127.0.0.1:1', 'reason', true, 'ko');
  assert.ok(ko.includes('닫기') && ko.includes('업데이트 확인'));
  assert.equal(ko.includes('Dismiss'), false);
  const en = daemonNotice.daemonNoticeScript('http://127.0.0.1:1', 'reason', true);
  assert.ok(en.includes('"Dismiss"') && en.includes('"Check for Updates"'));
});

test('known daemon refusal reasons localize at presentation sinks only, unknown text is preserved', () => {
  const rawToKey = new Map([
    ['Python 3 is required', 'policy.pythonRequired'],
    ['Could not prepare the replacement daemon. Retry later.', 'daemonRefusal.stagingFailed'],
    ['Cannot determine the daemon version. Update the plugin before retrying.', 'daemonRefusal.versionUnknown'],
    ['The running daemon is newer than this app. Update Werkschaft before retrying.', 'daemonRefusal.newerRunning'],
    ['No healthy replacement was found. Keeping the current connection.', 'daemonRefusal.replacementFailed'],
    ['Could not recheck the daemon after staging. Retry later.', 'daemonRefusal.healthUncertain'],
    ['Werkschaft could not start the bundled daemon', 'daemonRefusal.packageRejected'],
    ['Dashboard did not become healthy. Retry to reconnect.', 'daemonRefusal.notHealthy'],
    ['Could not start the dashboard daemon. Retry to reconnect.', 'daemonRefusal.startFailed'],
    ['Cannot select the replacement daemon. Keeping the current connection.', 'daemonRefusal.cannotSelect'],
    ['Cannot authenticate the replacement. Keeping the current connection.', 'daemonRefusal.cannotAuthenticate'],
    ['Python 3 is required to replace the daemon. Keeping the current connection.', 'daemonRefusal.pythonForReplace'],
    ['No healthy daemon was found after replacement. Retry to reconnect.', 'daemonRefusal.noneAfterReplacement'],
    ['Another daemon is serving an older core than this app. Attaching to it.', 'daemonRefusal.olderAttached'],
    ['An older or unidentified daemon won the handoff. Retry to reconnect.', 'daemonRefusal.olderWon'],
    ['Active 0.55.x sessions or holders must stop before 0.56.0 can start.', 'cutover.abort.holdersActiveRefusal'],
    ['Some 0.55.x session records could not be resolved. Finish or close the original 0.55.x owner, then retry.', 'cutover.abort.recordsUnresolved'],
    ['The selected daemon is below the daemon-minor floor and will not be started.', 'daemonRefusal.belowFloor'],
  ['The daemon version history could not be verified, so nothing was stopped and no older version was started. Install a current Werkschaft release, then retry.', 'cutover.floorUnknown'],
    ['The daemon did not finish starting, and the daemon-minor floor has already advanced, so no older version can be started instead. Retry to finish starting the staged update.', 'cutover.abort.postFloor'],
    ['Invalid cutover owner proof', 'daemonRefusal.invalidCutoverProof'],
  ]);
  for (const [raw, key] of rawToKey) {
    assert.equal(localizeDaemonReason(raw, 'en'), translate('en', key), key);
    assert.equal(localizeDaemonReason(raw, 'ko'), translate('ko', key), key);
    assert.equal(localizeDaemonReason(raw), translate('en', key), `${key} default locale`);
  }
  assert.equal(localizeDaemonReason('Could not prepare the replacement daemon. Retry later.', 'en'),
    'Could not prepare the replacement background service. Retry later.');
  assert.equal(localizeDaemonReason('Could not prepare the replacement daemon. Retry later.', 'ko'),
    '교체할 백그라운드 서비스를 준비하지 못했습니다. 나중에 다시 시도하세요.');
  assert.equal(localizeDaemonReason('The selected daemon is below the daemon-minor floor and will not be started.', 'ko'),
    messages.ko['daemonRefusal.belowFloor']);
  assert.equal(localizeDaemonReason('The daemon did not finish starting, and the daemon-minor floor has already advanced, so no older version can be started instead. Retry to finish starting the staged update.', 'en'),
    'The update did not finish starting after the data format moved forward, so rolling back to an older version is not safe. The staged update was kept. Retry the upgrade to finish it forward.');
  // Already-localized plain copy is idempotent, and converts across locales.
  const raw = 'Active 0.55.x sessions or holders must stop before 0.56.0 can start.';
  const koPlain = localizeDaemonReason(raw, 'ko');
  assert.equal(localizeDaemonReason(koPlain, 'ko'), koPlain);
  assert.equal(localizeDaemonReason(koPlain, 'en'), translate('en', 'cutover.abort.holdersActiveRefusal'));
  assert.equal(localizeDaemonReason(localizeDaemonReason(raw, 'en'), 'en'), translate('en', 'cutover.abort.holdersActiveRefusal'));
  // Unknown and non-string payloads pass through untouched.
  assert.equal(localizeDaemonReason('A future refusal from 2030', 'ko'), 'A future refusal from 2030');
  assert.equal(localizeDaemonReason('A future refusal from 2030', 'en'), 'A future refusal from 2030');
  assert.equal(localizeDaemonReason('', 'ko'), '');
  assert.equal(localizeDaemonReason(null, 'ko'), null);
  assert.equal(localizeDaemonReason(42, 'ko'), 42);
  assert.equal(runtimeManager.POST_FLOOR_RETAIN_MESSAGE, translate('en', 'cutover.abort.postFloor'));
  assert.equal(runtimeManager.POST_FLOOR_RETAIN_MESSAGE.includes('daemon-minor floor'), false);
});

test('button labels carry no ampersand and safe defaults stay explicit in modules', () => {
  const buttonKeys = Object.keys(messages.en).filter((key) =>
    /(^|\.)(ok|cancel|continue|download|restart|close|stay|stopAndQuit|stopSessionsAndUpgrade|checkForUpdates|dismiss|show|retry|copyLogin|fullQuit)$/.test(key) ||
    key.startsWith('tray.') || key === 'common.checkForUpdates');
  for (const key of buttonKeys) {
    for (const locale of ['en', 'ko']) {
      const value = translate(locale, key, { version: '1.0.0' });
      assert.equal(value.includes('&'), false, `${locale} ${key}`);
    }
  }
  const closeSource = require('node:fs').readFileSync(require.resolve('../electron/close.cjs'), 'utf8');
  assert.match(closeSource, /defaultId: 0, cancelId: 0/, 'close confirm stays destructive-safe');
  const mainSource = require('node:fs').readFileSync(require.resolve('../electron/main.cjs'), 'utf8');
  assert.match(mainSource, /defaultId: 1, cancelId: 0/, 'updater ask stays proceed-on-Enter');
  assert.match(mainSource, /buttons: \[t\('common\.ok'\)\], defaultId: 0, cancelId: 0/, 'tell stays explicit 0/0');
});

test('splashStrings: a frozen, complete bundle for the splash and the reload overlay', () => {
  const bundles = { en: splashStrings('en'), ko: splashStrings('ko') };
  const leaves = (value, prefix = '') => Object.entries(value).flatMap(([key, item]) =>
    (typeof item === 'object' ? leaves(item, `${prefix}${key}.`) : [[prefix + key, item]]));
  for (const [locale, bundle] of Object.entries(bundles)) {
    assert.equal(bundle.locale, locale);
    assert.ok(Object.isFrozen(bundle) && Object.isFrozen(bundle.stages) && Object.isFrozen(bundle.overlay));
    assert.deepEqual(Object.keys(bundle.stages),
      ['lock', 'metadata', 'subsystems', 'agents', 'server', 'index', 'ready', 'cutover', 'cutover-recovered']);
    assert.deepEqual(Object.keys(bundle.overlay).sort(), ['badge', 'badgeDraft', 'badgeFailed', 'connectView', 'draftVetoCopy',
      'draftVetoTitle', 'draining', 'failedCopy', 'failedTitle', 'indeterminate', 'reloadNow', 'retry', 'subtitle', 'title']);
    for (const [key, value] of leaves(bundle)) {
      assert.ok(typeof value === 'string' && value.trim(), `${locale} ${key}`);
      // translate() answers an unknown key with the key itself.
      assert.doesNotMatch(value, /&|^(splash|reloadOverlay)\./, `${locale} ${key}`);
    }
    assert.deepEqual(placeholders(bundle.stepOf), ['seq', 'total']);
  }
  const [en, ko] = [leaves(bundles.en), leaves(bundles.ko)];
  assert.deepEqual(ko.map(([key]) => key), en.map(([key]) => key));
  assert.deepEqual(ko.filter(([, value], i) => value === en[i][1]), [], 'every string is translated');
  assert.equal(splashStrings().locale, 'en');
  assert.deepEqual(splashStrings(() => 'ko-KR'), bundles.ko);
});
