'use strict';
// Package-local translations: callers inject a locale tag or a lazy app.getLocale
// reader so pre-connection dialogs need no background service or filesystem I/O.
// User-facing vocabulary is limited to three terms: Werkschaft, the background
// service, and sessions. No label contains an ampersand, so a native dialog
// can never render a Win32 mnemonic-truncated button.
const messages = {
  en: require('./i18n-en.cjs'),
  ko: require('./i18n-ko.cjs'),
};

function resolveLocale(input = 'en') {
  let tag = input;
  try { if (typeof tag === 'function') tag = tag(); } catch { tag = 'en'; }
  return typeof tag === 'string' && /^ko(?:$|[-_])/i.test(tag.trim()) ? 'ko' : 'en';
}

function translate(locale, key, values = {}) {
  const text = messages[resolveLocale(locale)][key] ?? messages.en[key];
  if (typeof text !== 'string') throw new Error(`Unknown Desktop translation: ${key}`);
  return text.replace(/\{([A-Za-z0-9_]+)\}/g, (placeholder, name) =>
    Object.prototype.hasOwnProperty.call(values, name) ? String(values[name]) : placeholder);
}

// Presentation-only mapping for the fixed English refusal reasons the
// background-service connection layer produces. Exact-match only: known
// raw reasons become the plain catalog copy above, already-localized
// plain copy maps back to the same key (idempotent across sinks), and
// any unknown or future text passes through untouched. Structured
// refusal fields and codes are never read or changed here.
const DAEMON_REASON_KEYS = new Map([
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
  ['The update did not finish starting, and the daemon-minor floor has already advanced, so rolling back to an older version is not safe. The staged update was kept — retry the upgrade to finish it forward.', 'cutover.abort.postFloor'],
  ['Invalid cutover owner proof', 'daemonRefusal.invalidCutoverProof'],
]);
const DAEMON_REASON_PLAIN_KEYS = (() => {
  const byPlainText = new Map();
  for (const key of new Set(DAEMON_REASON_KEYS.values())) {
    for (const locale of ['en', 'ko']) byPlainText.set(messages[locale][key], key);
  }
  return byPlainText;
})();

function localizeDaemonReason(reason, locale = 'en') {
  if (typeof reason !== 'string' || !reason) return reason;
  const key = DAEMON_REASON_KEYS.get(reason) || DAEMON_REASON_PLAIN_KEYS.get(reason);
  return key ? translate(locale, key) : reason;
}

// Resolved copy bundle passed over IPC to bundled splash/connect and reload
// overlay renderers so sandboxed UI scripts never need Node/catalog access.
function splashStrings(locale = 'en') {
  const loc = resolveLocale(locale);
  const t = (key) => translate(loc, key);
  return Object.freeze({
    locale: loc,
    connectingTitle: t('splash.connectingTitle'),
    connectingCopy: t('splash.connectingCopy'),
    startingTitle: t('splash.startingTitle'),
    stepOf: t('splash.stepOf'),
    retry: t('splash.retry'),
    copyDiagnostics: t('splash.copyDiagnostics'),
    openLogs: t('splash.openLogs'),
    stages: Object.freeze({
      lock: t('splash.stage.lock'),
      metadata: t('splash.stage.metadata'),
      subsystems: t('splash.stage.subsystems'),
      agents: t('splash.stage.agents'),
      server: t('splash.stage.server'),
      index: t('splash.stage.index'),
      ready: t('splash.stage.ready'),
      cutover: t('splash.stage.cutover'),
      'cutover-recovered': t('splash.stage.cutoverRecovered'),
    }),
    stageFallback: t('splash.stage.fallback'),
    overlay: Object.freeze({
      badge: t('reloadOverlay.badge'),
      badgeFailed: t('reloadOverlay.badgeFailed'),
      badgeDraft: t('reloadOverlay.badgeDraft'),
      title: t('reloadOverlay.title'),
      subtitle: t('reloadOverlay.subtitle'),
      indeterminate: t('reloadOverlay.indeterminate'),
      draining: t('reloadOverlay.draining'),
      failedTitle: t('reloadOverlay.failedTitle'),
      failedCopy: t('reloadOverlay.failedCopy'),
      draftVetoTitle: t('reloadOverlay.draftVetoTitle'),
      draftVetoCopy: t('reloadOverlay.draftVetoCopy'),
      retry: t('reloadOverlay.retry'),
      connectView: t('reloadOverlay.connectView'),
      reloadNow: t('reloadOverlay.reloadNow'),
    }),
  });
}

module.exports = { resolveLocale, translate, messages, localizeDaemonReason, splashStrings };
