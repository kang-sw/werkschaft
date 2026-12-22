'use strict';
// daemon-notice.js port: the dashboard toast that tells the user the shell
// fell back to an older daemon (or why a daemon start reported something).
// The script runs in the main window's dashboard top frame by
// executeJavaScript and answers 1 when the toast is shown, 0 otherwise (wrong
// frame or origin, no WsToast, a toast that did not open). A fallback notice
// is sticky, dismissible, and offers "Check for Updates" through the update
// bridge when the page has one; it replaces any earlier daemon notice.

// The page function, kept verbatim from src/daemon-notice.js.
const DAEMON_NOTICE_SOURCE = `(origin, reason, fallback) => {
  if (window !== window.top || location.origin !== origin) return 0;
  if (!window.WsToast || typeof window.WsToast.show !== "function") return 0;
  if (typeof window.__werkschaftDaemonToast?.close === "function") {
    window.__werkschaftDaemonToast.close();
  }
  const update = fallback ? window.werkschaftDesktop?.update : null;
  const options = fallback ? {
    kind: "warn", sticky: true, dismiss: "Dismiss",
    actions: update ? [{ label: "Check for Updates", run: () => update.check() }] : [],
  } : { kind: "warn" };
  const notice = window.WsToast.show(reason, options);
  if (!notice || typeof notice.close !== "function") return 0;
  window.__werkschaftDaemonToast = notice;
  return 1;
}`;

const { translate } = require('./i18n.cjs');

// The expression evaluated in the page: the function applied to JSON
// literals, so no argument is ever spliced in as code. The English source
// above stays verbatim for existing readers; other locales swap only the
// two injected button labels inside it.
function daemonNoticeScript(origin, reason, fallback, locale = 'en') {
  const dismiss = translate(locale, 'notice.dismiss');
  const checkLabel = translate(locale, 'notice.checkForUpdates');
  const source = dismiss === 'Dismiss' && checkLabel === 'Check for Updates'
    ? DAEMON_NOTICE_SOURCE
    : DAEMON_NOTICE_SOURCE
      .replace('"Dismiss"', JSON.stringify(dismiss))
      .replace('"Check for Updates"', JSON.stringify(checkLabel));
  const args = [String(origin || ''), String(reason || ''), Boolean(fallback)].map((value) => JSON.stringify(value));
  return `(${source})(${args.join(', ')})`;
}

// Shows the notice in `webContents`; resolves true when the page showed it.
async function showDaemonNotice(webContents, origin, reason, fallback, locale = 'en') {
  try {
    if (!webContents || (typeof webContents.isDestroyed === 'function' && webContents.isDestroyed())) return false;
    if (!origin || !reason) return false;
    const shown = await webContents.executeJavaScript(daemonNoticeScript(origin, reason, fallback, locale), false);
    return shown === 1;
  } catch {
    return false;
  }
}

module.exports = { DAEMON_NOTICE_SOURCE, daemonNoticeScript, showDaemonNotice };
