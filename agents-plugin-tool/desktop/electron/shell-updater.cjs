'use strict';
// updates.rs Controller parity for the Electron shell: background checks, the
// stable/canary/stable-return offers, skip, verified staging, the restart that
// installs, the menu/tray label, and the status objects the page bridge
// (`__werkschaftUpdateStatus`) receives. Electron objects arrive by injection.
const { EventEmitter } = require('node:events');
const nodeFs = require('node:fs');
const childProcess = require('node:child_process');
const nodeOs = require('node:os');
const feedModule = require('./update-feed.cjs');
const cache = require('./update-cache.cjs');
const endpoint = require('./daemon-endpoint.cjs');
const { comparePrecedence } = require('./daemon-version.cjs');
const install = require('./update-install.cjs');
const { preflightPortable } = require('./portable-ownership.cjs');
const { PortableError } = require('./portable-contract.cjs');
const { resolveLocale, translate } = require('./i18n.cjs');

const { ACTIONS, Feed, actionLabel, isCanary, parseSemver, releasePage, platformFor } = feedModule;

const FIRST_CHECK_MS = 8_000;
const INTERVAL_MS = 6 * 60 * 60 * 1000;
const MIN_CHECK_INTERVAL_MS = 2_000;
const CHECK_LABEL = 'Check for Updates…';
const UNAVAILABLE = 'This build of Werkschaft does not update itself. Install a release build of Werkschaft to receive updates.';
const BUSY = 'An update check or download is already running. Try again in a moment.';
// Decision (6303): one normalization boundary for every manual check-error
// message at this Electron status boundary. Only recognized fixed feed/
// runtime reasons (and digit-only parameterized variants) reach the status
// event; anything else -- raw URLs with query strings, credentials, raw
// response text, unclassified Go/runtime errors -- falls back to generic
// text. The raw message still goes to the local shell log only.
const CHECK_ERROR_GENERIC = 'Could not check for updates. Check the network connection and try again.';
const RUNTIME_CHECK_ERROR_FALLBACK = 'The runtime update could not be downloaded. Retry from Check for Updates.';
const RECOGNIZED_CHECK_ERRORS = new Set([
  'Timed out contacting the update feed.',
  'Could not reach the update feed.',
  'The update server refused the request.',
  'The update metadata is invalid.',
  'The release list is missing.',
  'The stable release is missing valid update assets.',
  'The update manifest is missing.',
  'The release and update versions differ.',
  'The shell revision is invalid.',
  'The installed version is invalid.',
  'The release is missing valid update integrity data.',
  'The update version is invalid.',
  'The signed update metadata is invalid.',
  'The update response exceeded its expected size.',
  'The update download was interrupted.',
  'Shell update storage is unavailable.',
  'Could not clear the previous shell update.',
  'Runtime update service request failed.',
  'The runtime version differs from the selected release.',
  'The runtime update target is invalid.',
  RUNTIME_CHECK_ERROR_FALLBACK,
  CHECK_ERROR_GENERIC,
]);

// Exact English feed/runtime reasons mapped to catalog keys. The English
// strings remain the only recognized inputs; localization happens only
// after this closed-set check, so an unrecognized message can never ride
// along into a localized dialog.
const CHECK_ERROR_KEYS = new Map([
  ['Timed out contacting the update feed.', 'updater.error.timeout'],
  ['Could not reach the update feed.', 'updater.error.unreachable'],
  ['The update server refused the request.', 'updater.error.refused'],
  ['The update metadata is invalid.', 'updater.error.invalidMetadata'],
  ['The release list is missing.', 'updater.error.releaseListMissing'],
  ['The stable release is missing valid update assets.', 'updater.error.stableAssetsMissing'],
  ['The update manifest is missing.', 'updater.error.manifestMissing'],
  ['The release and update versions differ.', 'updater.error.versionDiffer'],
  ['The shell revision is invalid.', 'updater.error.shellRevisionInvalid'],
  ['The installed version is invalid.', 'updater.error.installedVersionInvalid'],
  ['The release is missing valid update integrity data.', 'updater.error.integrityMissing'],
  ['The update version is invalid.', 'updater.error.updateVersionInvalid'],
  ['The signed update metadata is invalid.', 'updater.error.signedMetadataInvalid'],
  ['The update response exceeded its expected size.', 'updater.error.responseTooLarge'],
  ['The update download was interrupted.', 'updater.error.downloadInterrupted'],
  ['Shell update storage is unavailable.', 'updater.error.storageUnavailable'],
  ['Could not clear the previous shell update.', 'updater.error.clearPreviousFailed'],
  ['Runtime update service request failed.', 'updater.error.runtimeServiceFailed'],
  ['The runtime version differs from the selected release.', 'updater.error.runtimeVersionDiffer'],
  ['The runtime update target is invalid.', 'updater.error.runtimeTargetInvalid'],
  [RUNTIME_CHECK_ERROR_FALLBACK, 'updater.error.runtimeFallback'],
  [CHECK_ERROR_GENERIC, 'updater.error.generic'],
]);
const DOWNLOAD_ERROR_KEYS = new Map([
  ['The update file did not match its release checksum.', 'updater.error.downloadChecksum'],
  ['The update signature could not be verified.', 'updater.error.downloadSignature'],
  ['The update file is missing.', 'updater.error.downloadFileMissing'],
]);

function normalizeCheckErrorMessage(message, locale = 'en') {
  if (typeof message !== 'string') return translate(locale, 'updater.error.generic');
  const key = CHECK_ERROR_KEYS.get(message);
  if (key) return translate(locale, key);
  let match = /^GitHub API rate limit exceeded \(HTTP (403|429)\)\. Retry later\.$/.exec(message);
  if (match) return translate(locale, 'updater.error.rateLimited', { code: match[1] });
  match = /^The update server refused the request \(HTTP (\d{3})\)\.$/.exec(message);
  if (match) return translate(locale, 'updater.error.refusedHttp', { code: match[1] });
  // The Go runtime fetch's fixed incompatibility reason (Reason is never in
  // JSON; a runtime outcome may still carry it as its error text). Digits
  // only, so nothing else can ride along.
  match = /^runtime needs shell API (\d+), this shell provides (\d+)$/.exec(message);
  if (match) return translate(locale, 'updater.error.runtimeApiNeeds', { required: match[1], provided: match[2] });
  match = /^no runtime package for platform ([a-z0-9][a-z0-9-]*)$/.exec(message);
  if (match) return translate(locale, 'updater.error.runtimePlatformMissing', { platform: match[1] });
  return translate(locale, 'updater.error.generic');
}

// Download failures keep their English status-event text (the page bridge
// contract); only the native dialog localizes, through the same exact-match
// boundary. English keeps the message unchanged, other locales fall back to
// a fixed sentence rather than showing raw error text.
function normalizeDownloadErrorMessage(message, locale = 'en') {
  if (resolveLocale(locale) === 'en') return message;
  const key = typeof message === 'string' ? DOWNLOAD_ERROR_KEYS.get(message) : undefined;
  if (key) return translate(locale, key);
  if (typeof message === 'string' && RECOGNIZED_CHECK_ERRORS.has(message)) {
    return normalizeCheckErrorMessage(message, locale);
  }
  return translate(locale, 'updater.downloadFallback');
}

// Overflow diagnostics reach the local log only as a rebuilt object of
// validated safe fields. Never forward the raw exception or diagnostic
// object: extra fields, raw URLs, headers, and bodies must not ride along.
function safeUpdateDiagnostic(diagnostic) {
  if (!diagnostic || typeof diagnostic !== 'object' || Array.isArray(diagnostic)) return null;
  const safe = {};
  if (typeof diagnostic.host === 'string' && diagnostic.host &&
      !/[\s/@?#\\\u0000-\u001f\u007f]/.test(diagnostic.host)) safe.host = diagnostic.host;
  if (typeof diagnostic.pathname === 'string' && diagnostic.pathname.startsWith('/') &&
      !/[\s?#\\\u0000-\u001f\u007f]/.test(diagnostic.pathname)) safe.pathname = diagnostic.pathname;
  if (Number.isSafeInteger(diagnostic.limitBytes) && diagnostic.limitBytes > 0) {
    safe.limitBytes = diagnostic.limitBytes;
  }
  if (Number.isSafeInteger(diagnostic.observedBytes) && diagnostic.observedBytes >= 0) {
    safe.observedBytes = diagnostic.observedBytes;
  }
  return Object.keys(safe).length ? safe : null;
}

function forwardUpdateDiagnostic(log, diagnostic) {
  const safe = safeUpdateDiagnostic(diagnostic);
  if (safe) log(`Shell update overflow diagnostic: ${JSON.stringify(safe)}`);
}

const COMMANDS = Object.freeze({
  check: ACTIONS.STABLE, canary: ACTIONS.CANARY, 'stable-return': ACTIONS.STABLE_RETURN,
});

function menuLabel(ready, locale = 'en') {
  return ready ? translate(locale, 'updater.restartLabel', { version: ready }) : translate(locale, 'updater.checkLabel');
}

// A returned shutdown answer is a refusal only when it positively says
// so: the real endpoint throws on refusal and returns nothing, so
// undefined/legacy numeric answers stay on the drained path, while an
// explicit false, a failure kind/status, or an HTTP error status is a
// structured refusal the install must not run over.
const DRAIN_REFUSAL_KINDS = new Set([
  'refused', 'failed', 'error', 'incomplete', 'unknown', 'stalled', 'not-stopped',
]);
function isDrainRefusal(answer) {
  if (answer === false || answer === 'refused') return true;
  if (!answer || typeof answer !== 'object' || Array.isArray(answer)) return false;
  if (answer.ok === false || answer.accepted === false || answer.drained === false || answer.stopped === false) return true;
  if (typeof answer.status === 'number' && answer.status >= 400) return true;
  const kind = typeof answer.kind === 'string' ? answer.kind
    : typeof answer.status === 'string' ? answer.status : '';
  return DRAIN_REFUSAL_KINDS.has(kind);
}

// The fixed sentence for each PortableError reason. What went wrong in detail
// (`problem`, paths) goes to the local log only.
const PORTABLE_ERROR_KEYS = new Map([
  ['root', 'updater.portable.root'],
  ['mixed', 'updater.portable.mixed'],
  ['ownership', 'updater.portable.ownership'],
  ['data', 'updater.portable.data'],
  ['writable', 'updater.portable.writable'],
  ['collision', 'updater.portable.collision'],
  ['handshake', 'updater.portable.handshake'],
  ['blocked', 'updater.portable.blocked'],
  ['drain', 'updater.install.drainFailed'],
]);

// A process name comes from another program: one short printable line.
const processName = name => String(name ?? '').replace(/\p{C}+/gu, ' ').trim().slice(0, 64) || '?';

function installErrorMessage(error, locale = 'en') {
  const key = (error instanceof PortableError && PORTABLE_ERROR_KEYS.get(error.reason)) || 'updater.install.failed';
  const { name, pid } = (error instanceof PortableError && error.details) || {};
  return translate(locale, key, { name: processName(name), pid: Number.isSafeInteger(pid) ? pid : '?' });
}

function installErrorLog(error) {
  const { problem, path, kept } = (error instanceof PortableError && error.details) || {};
  return [error.message, problem, path && `at ${path}`, kept && `kept ${kept}`].filter(Boolean).join('; ');
}

function failure(state, version, message) {
  return { state, version, message, downloadPage: releasePage(version) };
}

class ShellUpdater extends EventEmitter {
  constructor({
    paths, shellVersion, shellRevision, runtimeUpdate = async () => null, platform = process.platform, arch = process.arch, execPath = process.execPath,
    env = process.env, fetch = globalThis.fetch, spawn = childProcess.spawn, log = () => {},
    timers = { setTimeout, clearTimeout }, now = Date.now, pubkey = '', draftReady = async () => true,
    quit = () => {}, relaunch, releaseDrafts, waitForConnection = async () => {}, ask = async () => false, tell = async () => {}, locale = 'en',
    bundleType, resourcesDir = process.resourcesPath, evaluation = false, args = [], fs = nodeFs, tmpdir = nodeOs.tmpdir(),
    updaterPids = () => [], exiting = () => false, portableIo = {},
    discoverDaemon = () => endpoint.discoverAt(endpoint.activeCacheRoot({ env, platform }), { fetch, timers, now }),
  } = {}) {
    super();
    this.paths = paths;
    this.discoverDaemon = discoverDaemon;
    this.version = shellVersion;
    this.runtimeUpdate = runtimeUpdate;
    this.platformName = platform;
    this.execPath = execPath;
    this.env = env;
    this.spawn = spawn;
    this.log = log;
    this.timers = timers;
    this.now = now;
    this.draftReady = draftReady;
    this.quit = quit;
    this.relaunch = relaunch;
    this.releaseDrafts = releaseDrafts;
    this.waitForConnection = waitForConnection;
    this.ask = ask;
    this.tell = tell;
    this.locale = locale;
    this.args = args;
    this.fs = fs;
    this.tmpdir = tmpdir;
    // Portable updates: the app's own processes, whether the app is already
    // quitting, and test seams ({ processKill, clock }).
    this.updaterPids = updaterPids;
    this.exiting = exiting;
    this.portableIo = portableIo;
    this.incidents = new Map(); // attempt nonce -> incident no dashboard has shown yet
    this.portableFailure = null; // latest post-drain failure, retained across documents until a user retries
    this.portableFailureSerial = 0;
    this.bundleType = bundleType === undefined ? install.detectBundleType({ platform, execPath, resourcesDir, env, fs }) : bundleType;
    this.platform = platformFor(this.bundleType, platform, arch);
    // updates.rs: an empty updater pubkey means no updater at all.
    this.configured = String(pubkey || '').trim() !== '';
    this.feed = this.available() ? new Feed({ platform: this.platform, fetch, pubkey, shellRevision, evaluation, timers }) : null;
    this.state = { checked: false, busy: true, lastCheck: null, skipped: null, selected: null };
    this.cache = null;
    this.closing = false;
    this.installing = false;
    this.label = translate(locale, 'updater.checkLabel');
    this.timer = null;
    this.started = false;
  }

  available() { return this.configured && !!this.platform; }

  // The `channel` object the page bridge receives (inject parity).
  channel() {
    return { version: this.version, canary: isCanary(parseSemver(this.version)) };
  }

  phase() {
    const { selected, checked, skipped } = this.state;
    if (!selected) return { phase: checked ? 'none' : 'unchecked' };
    return {
      phase: selected.ready ? 'ready' : 'available',
      version: selected.offer.version,
      action: actionLabel(selected.offer.action),
      skipped: skipped === selected.offer.version,
    };
  }

  readyVersion() {
    const selected = this.state.selected;
    return selected && selected.ready ? selected.offer.version : null;
  }

  // The status a freshly loaded page starts from (inject parity); later
  // changes arrive as 'status' events. null when this build has no updater.
  status() {
    return this.available() ? { state: 'phase', phase: this.phase() } : null;
  }

  // An earlier portable update that failed or was interrupted
  // (portable-sweep.cjs onIncident), held until a dashboard has shown it.
  // Durable state is the sweep's: it reports again at the next start.
  reportIncident(incident) {
    if (this.incidents.has(incident.nonce)) return;
    this.incidents.set(incident.nonce, incident);
    this.emit('notice');
  }

  // The held incidents as the page bridge's own apply-error status.
  notices() {
    const notices = [...this.incidents].map(([id, incident]) => ({ id, status: {
      ...failure('apply-error', incident.incoming, this.incidentMessage(incident)), phase: this.phase() } }));
    if (this.portableFailure) notices.push(this.portableFailure);
    return notices;
  }

  // A retiring document may acknowledge just before reconnection replaces it.
  // Session failures survive that acknowledgement; durable incidents keep their own lifecycle.
  acknowledgeNotice(id) { return this.incidents.delete(id); }

  incidentMessage({ reason, outgoing, incoming, work }) {
    const key = reason === 'failed' ? (work ? 'failedKept' : 'failed') : (work ? 'interrupted' : 'notStarted');
    return this.t(`updater.incident.${key}`, { outgoing, incoming, work });
  }

  resolvedLocale() { return resolveLocale(this.locale); }

  t(key, values) { return translate(this.resolvedLocale(), key, values); }

  menuLabel() { return menuLabel(this.readyVersion(), this.resolvedLocale()); }

  publish(event) {
    const status = { ...event, phase: this.phase() };
    const label = this.menuLabel();
    if (label !== this.label) {
      this.label = label;
      this.emit('menu-label', label);
    }
    this.emit('status', status);
    return status;
  }

  // Restores the skip and a previously verified package, then checks after
  // FIRST_CHECK and every INTERVAL after each check finishes.
  start() {
    if (!this.available() || this.started) return this.ready;
    this.started = true;
    this.ready = (async () => {
      try { await this.restore(); } catch (error) { this.log(`Could not restore shell updates: ${error.message}`); }
      this.state.busy = false;
      if (!this.started) return;
      this.publish({ state: 'phase' });
      this.schedule(FIRST_CHECK_MS);
    })();
    return this.ready;
  }

  stop() {
    this.started = false;
    if (this.timer) this.timers.clearTimeout(this.timer);
    this.timer = null;
  }

  schedule(delay) {
    if (!this.started) return;
    this.timer = this.timers.setTimeout(async () => {
      this.timer = null;
      if (this.beginCheck(false)) await this.check(ACTIONS.STABLE, false);
      this.schedule(INTERVAL_MS);
    }, delay);
  }

  async restore() {
    try {
      this.cache = await cache.Cache.open(this.paths.updates, { fs: this.fs });
    } catch (error) {
      this.log(`Could not open shell update storage: ${error.message}`);
      return;
    }
    this.state.skipped = this.cache.skipped();
    const stage = this.cache.stage;
    let header = null, exists = true, restored = null;
    try {
      header = await cache.loadHeader(stage, { fs: this.fs });
      exists = header !== null;
    } catch {}
    if (header) {
      try {
        const offer = this.feed.restore(header.metadata, this.version);
        if (offer) {
          const bytes = await cache.loadBytes(stage, header.offset, offer.size(), { fs: this.fs });
          offer.verify(bytes);
          restored = { offer, ready: true };
        }
      } catch {}
    }
    // This also clears the former stage after the updated app relaunches.
    if (exists && !restored) await this.cache.discardStage().catch(() => {});
    this.state.selected = restored;
  }

  beginCheck(manual) {
    const { state } = this;
    const waiting = state.selected && (state.selected.ready || state.selected.offer.action !== ACTIONS.STABLE);
    if (state.busy || (!manual && waiting) ||
        (state.lastCheck !== null && this.now() - state.lastCheck < MIN_CHECK_INTERVAL_MS)) return false;
    if (manual) this.portableFailure = null;
    state.lastCheck = this.now();
    state.busy = true;
    return true;
  }

  async acceptOffer(offer) {
    const ready = this.state.selected && this.state.selected.ready ? this.state.selected : null;
    if (ready && ready.offer.version === offer.version && ready.offer.action === offer.action) return true;
    if (ready) {
      if (!this.cache) throw new Error('Shell update storage is unavailable.');
      try { await this.cache.discardStage(); } catch { throw new Error('Could not clear the previous shell update.'); }
    }
    this.state.selected = { offer, ready: false };
    return false;
  }

  // Checks the feed and publishes the outcome, which it also returns.
  async check(action, manual) {
    let result;
    try {
      const { offer, limited, runtime } = await this.feed.check(action, this.version);
      if (runtime) {
        // A previously staged shell must never bypass the revision decision.
        if (this.state.selected?.ready && this.cache) await this.cache.discardStage();
        this.state.selected = null;
        const outcome = await this.runtimeUpdate(runtime);
        result = { ok: true, limited, runtime, outcome };
      } else result = { ok: true, limited, offer: offer ? { version: offer.version, same: await this.acceptOffer(offer) } : null };
    } catch (error) {
      result = { ok: false, message: error.message, updateDiagnostic: error?.updateDiagnostic };
    }
    const { state } = this;
    state.busy = false;
    const label = actionLabel(action);
    let event;
    if (result.ok && result.runtime) {
      state.checked = true;
      const outcome = result.outcome;
      const failed = !outcome || ['error', 'incompatible', 'quarantined'].includes(outcome.status);
      if (failed && !manual) this.log('Background runtime update check failed: ' + (outcome?.error || outcome?.status || 'no answer'));
      event = { state: manual ? (failed ? 'error' : 'runtime') : 'phase', runtimeStatus: outcome?.status, version: result.runtime.version, action: label,
        message: failed ? normalizeCheckErrorMessage(outcome?.error || RUNTIME_CHECK_ERROR_FALLBACK, this.resolvedLocale()) : undefined };
    } else if (result.ok && result.offer) {
      state.checked = true;
      const { version, same } = result.offer;
      const skipped = state.skipped === version && action !== ACTIONS.STABLE_RETURN;
      event = { state: same ? 'ready' : skipped && !manual ? 'phase' : 'available',
        version, current: this.version, skipped, action: label };
    } else if (result.ok) {
      state.checked = true;
      if (state.selected && !state.selected.ready && state.selected.offer.action === action) state.selected = null;
      event = { state: manual ? 'current' : 'phase', version: this.version, action: label, limited: result.limited };
    } else {
      this.log(`Shell update check failed: ${result.message}`);
      forwardUpdateDiagnostic(this.log, result.updateDiagnostic);
      event = { state: manual ? 'error' : 'phase', action: label,
        ...(manual ? { message: normalizeCheckErrorMessage(result.message, this.resolvedLocale()) } : null) };
    }
    return this.publish(event);
  }

  async verifyAndStage(offer, bytes) {
    offer.verify(bytes);
    if (!this.cache) throw new Error('Shell update storage is unavailable.');
    try {
      await cache.stage(this.cache.stage, offer.metadata, bytes, { fs: this.fs });
    } catch {
      throw new Error('Could not save the verified shell update.');
    }
  }

  beginSelection(command) {
    const { state } = this;
    const selected = state.selected;
    if (!selected || state.busy) return null;
    const valid = command === 'download' ? !selected.ready
      : command === 'restart' ? selected.ready
        : command === 'skip' ? !selected.ready && selected.offer.action !== ACTIONS.STABLE_RETURN &&
          state.skipped !== selected.offer.version
          : false;
    if (!valid) return null;
    this.portableFailure = null;
    state.busy = true;
    return selected.offer;
  }

  // Downloads, verifies and stages an offer; publishes and returns the outcome.
  async download(offer) {
    if (this.bundleType === 'portable') {
      // A folder that cannot be updated is refused before a large download.
      try {
        await preflightPortable({ ...this.portableInstall(), fs: this.fs });
      } catch (error) {
        this.log(`Shell update refused before download: ${installErrorLog(error)}`);
        this.state.busy = false;
        return this.publish(failure('apply-error', offer.version, installErrorMessage(error, this.resolvedLocale())));
      }
    }
    this.publish({ state: 'downloading', version: offer.version });
    let error = null;
    try {
      const bytes = await this.feed.download(offer);
      await this.verifyAndStage(offer, bytes);
    } catch (caught) {
      error = caught;
    }
    this.state.busy = false;
    if (!error) {
      this.state.selected.ready = true;
      return this.publish({ state: 'ready', version: offer.version, action: actionLabel(offer.action) });
    }
    this.log(`Shell update download failed: ${error.message}`);
    forwardUpdateDiagnostic(this.log, error?.updateDiagnostic);
    return this.publish(failure('download-error', offer.version, error.message));
  }

  async skip(version) {
    if (this.cache) {
      try { await this.cache.skip(version); } catch { this.log('Could not save the skipped shell update'); }
    }
    this.state.skipped = version;
    this.state.busy = false;
    this.publish({ state: 'phase' });
  }

  // The staged package, read back and verified again right before install.
  async stagedBytes(offer) {
    const header = await cache.loadHeader(this.cache.stage, { fs: this.fs });
    if (!header) throw new Error('The verified shell update is missing.');
    const bytes = await cache.loadBytes(this.cache.stage, header.offset, offer.size(), { fs: this.fs });
    offer.verify(bytes);
    return bytes;
  }

  // Structured pre-update drain handoff: { status, version? } with
  // status 'none' (no daemon discovered), 'unavailable' (discovery
  // itself failed, so no live daemon is proven), 'newer' (a strictly
  // newer daemon is preserved untouched), 'drained', 'refused'
  // (shutdown threw or returned a refusal), or 'stalled'
  // (waitStopped reported the daemon still answering). The caller
  // installs only on none/unavailable/newer/drained; refused and
  // stalled abort the update instead of installing over a live
  // daemon. Raw drain errors are never propagated into status text:
  // only the fixed local log line below carries the failure.
  async preDrainDaemon(version) {
    let daemon;
    try {
      // Discovery queries live /health with a 2s bound.
      daemon = await this.discoverDaemon();
    } catch (error) {
      this.log('Could not pre-drain the dashboard daemon; the next launch will reconcile it.');
      return { status: 'unavailable' };
    }
    if (!daemon) return { status: 'none' };
    let order;
    try {
      order = comparePrecedence(daemon.version, version);
    } catch (error) {
      this.log('Could not pre-drain the dashboard daemon; the next launch will reconcile it.');
      return { status: 'refused' };
    }
    // Never drain a newer daemon.
    if (order > 0) return { status: 'newer', version: daemon.version };
    let answer;
    try {
      // Drain on behalf of the offered successor, which may be newer than this shell.
      answer = await daemon.shutdown({ callerVersion: version, intent: 'pre-update-drain' });
    } catch (error) {
      this.log('Could not pre-drain the dashboard daemon; the next launch will reconcile it.');
      return { status: 'refused' };
    }
    if (isDrainRefusal(answer)) {
      this.log('Could not pre-drain the dashboard daemon; the next launch will reconcile it.');
      return { status: 'refused' };
    }
    let stopped;
    try {
      stopped = await daemon.waitStopped(45000);
    } catch (error) {
      this.log('Could not pre-drain the dashboard daemon; the next launch will reconcile it.');
      return { status: 'refused' };
    }
    if (stopped === false) {
      this.log('Could not pre-drain the dashboard daemon; the next launch will reconcile it.');
      return { status: 'stalled' };
    }
    return { status: 'drained', version: daemon.version };
  }

  portableInstall() {
    return { execPath: this.execPath, userData: this.paths.userData,
      selectedData: [endpoint.activeCacheRoot({ env: this.env, platform: this.platformName })] };
  }

  // Returns the function to call immediately before quitting. When that can
  // still be undone, it has a `cancel`. Only the portable installer calls
  // `beforeHandoff`; the daemon is already stopped for the others.
  async installPackage(offer, bytes, beforeHandoff) {
    const common = { bytes, fs: this.fs, spawn: this.spawn, tmpdir: this.tmpdir, log: this.log };
    if (this.bundleType === 'app') {
      const { bundle } = await install.installMac({ ...common, bundle: install.macBundlePath(this.execPath) });
      return () => (this.relaunch ? this.relaunch() : install.relaunchMac({ bundle, spawn: this.spawn }));
    }
    if (this.bundleType === 'portable') {
      const { commit, cancel } = await install.installPortable({ ...this.portableInstall(), ...this.portableIo, bytes, fs: this.fs,
        spawn: this.spawn, env: this.env, args: this.args, outgoing: this.version, incoming: offer.version,
        updaterPids: this.updaterPids, beforeHandoff });
      return Object.assign(() => commit(), { cancel });
    }
    if (this.bundleType === 'appimage') {
      await install.installAppImage({ ...common, env: this.env, args: this.args });
      return () => {};
    }
    await install.installWindows({ ...common, bundleType: this.bundleType, version: offer.version,
      args: this.args, env: this.env, locale: this.locale });
    // The installer relaunches the app after it replaces it (/R, AUTOLAUNCHAPP).
    return () => {};
  }

  // Installs the verified update and restarts, or returns why it did not.
  async install(offer, requester) {
    const owns = !this.closing;
    if (owns) this.closing = true;
    let message;
    let drafted = false, cancelled = false, drainAttempted = false;
    if (!owns) {
      message = this.t('updater.install.windowClosing');
    } else {
      try { drafted = (await this.draftReady({ requester })) === true; } catch { drafted = false; }
      if (!drafted) {
        message = this.t('updater.install.draftSaveFailed');
      } else {
        this.installing = true;
        let applied = false;
        try {
          await this.waitForConnection();
          const bytes = await this.stagedBytes(offer);
          const portable = this.bundleType === 'portable';
          // Quitting is the user's own answer: an update that is not
          // committed yet must not start the app again.
          const stay = () => { if (portable && this.exiting()) throw new PortableError('cancelled'); };
          const drain = async () => {
            stay();
            drainAttempted = true;
            const result = await this.preDrainDaemon(offer.version);
            // A proven live daemon that refused or stalled the drain
            // blocks the install: overwriting its files would lock or
            // orphan it. Discovery-unavailable, newer, none and drained
            // outcomes proceed; a preDrainDaemon override returning a
            // legacy undefined keeps the drained path. Cancellation and
            // draft release below are preserved on this abort.
            if (result && (result.status === 'refused' || result.status === 'stalled')) throw new PortableError('drain');
          };
          // A portable update stops the daemon only after the extracted
          // package has passed every check.
          if (!portable) await drain();
          const restart = await this.installPackage(offer, bytes, drain);
          try {
            stay();
            restart();
          } catch (error) {
            // Only a helper that can never apply this update lets the app stay.
            if (restart.cancel && !(await restart.cancel())) this.log('Shell update helper files were kept for a later cleanup');
            throw error;
          }
          this.quit(); // nothing may be awaited after restart()
          applied = true;
          return null;
        } catch (error) {
          cancelled = error instanceof PortableError && error.reason === 'cancelled';
          if (!cancelled) {
            this.log(`Shell update install failed: ${installErrorLog(error)}`);
            message = installErrorMessage(error, this.resolvedLocale());
          }
        } finally {
          this.installing = false;
          this.emit('install-settled', { failed: !applied, drainAttempted });
        }
      }
    }
    this.log(cancelled ? 'Shell update cancelled: Werkschaft is closing' : `Shell update not applied: ${message}`);
    if (owns) {
      if (drafted && this.releaseDrafts) { try { this.releaseDrafts({ requester }); } catch {} }
      this.closing = false;
    }
    this.state.busy = false;
    if (cancelled) return null;
    const status = this.publish(failure('apply-error', offer.version, message));
    if (this.bundleType === 'portable' && drainAttempted) {
      this.portableFailure = { id: `portable-session:${++this.portableFailureSerial}`, status };
      this.emit('notice');
    }
    return message;
  }

  // A page bridge command ('check'|'canary'|'stable-return'|'download'|'skip'|'restart').
  // Resolves when its work finishes; ignored commands resolve to null.
  async command(cmd) {
    if (!this.available()) return null;
    if (Object.hasOwn(COMMANDS, cmd)) {
      const action = COMMANDS[cmd];
      if ((action === ACTIONS.STABLE_RETURN && !isCanary(parseSemver(this.version))) || !this.beginCheck(true)) return null;
      return this.check(action, true);
    }
    if (cmd !== 'download' && cmd !== 'skip' && cmd !== 'restart') return null;
    const offer = this.beginSelection(cmd);
    if (!offer) return null;
    if (cmd === 'download') return this.download(offer);
    if (cmd === 'skip') return this.skip(offer.version);
    return this.install(offer, 'page');
  }

  // check_soon parity: a background check unless one ran or an update waits.
  checkSoon() {
    if (this.available() && this.beginCheck(false)) return this.check(ACTIONS.STABLE, false);
    return null;
  }

  // The Connection menu's and the tray's update item: native dialogs only.
  async menuCheck() {
    if (!this.available()) return this.tell('info', this.t('updater.unavailableTitle'), this.t('updater.unavailable'));
    if (this.readyVersion()) return this.offerRestart();
    if (!this.beginCheck(true)) return this.tell('info', this.t('updater.busyTitle'), this.t('updater.busy'));
    const event = await this.check(ACTIONS.STABLE, true);
    const version = event.version || '';
    switch (event.state) {
      case 'ready': return this.offerRestart();
      case 'available': {
        const proceed = await this.ask(this.t('updater.availableTitle', { version }),
          this.t('updater.availableMessage', { version }), this.t('common.download'));
        if (!proceed) return undefined;
        const offer = this.beginSelection('download');
        if (!offer) return this.tell('info', this.t('updater.busyTitle'), this.t('updater.busy'));
        const result = await this.download(offer);
        if (result.state === 'ready') return this.offerRestart();
        if (result.state === 'apply-error') return this.tell('warning', this.t('updater.notAppliedTitle'), result.message);
        return this.tell('warning', this.t('updater.notDownloadedTitle'),
          normalizeDownloadErrorMessage(result.message, this.resolvedLocale()) || this.t('updater.downloadFallback'));
      }
      case 'runtime':
        return this.tell('info', this.t('updater.runtimeCheckedTitle'),
          event.runtimeStatus === 'up-to-date' ? this.t('updater.runtimeUpToDate') : this.t('updater.runtimeDashboard'));
      case 'current':
        return this.tell('info', this.t('updater.upToDateTitle'), this.t('updater.upToDateMessage', { version }));
      default:
        return this.tell('warning', this.t('updater.checkFailedTitle'),
          event.message || this.t('updater.error.generic'));
    }
  }

  async offerRestart() {
    const version = this.readyVersion();
    if (!version) return;
    const proceed = await this.ask(this.t('updater.restartTitle', { version }),
      this.t('updater.restartMessage', { version }), this.t('common.restartNow'));
    if (!proceed) return;
    const offer = this.beginSelection('restart');
    if (!offer) return;
    const failed = await this.install(offer, 'menu');
    if (failed) await this.tell('warning', this.t('updater.notAppliedTitle'), failed);
  }
}

module.exports = {
  ShellUpdater, FIRST_CHECK_MS, INTERVAL_MS, MIN_CHECK_INTERVAL_MS, CHECK_LABEL, UNAVAILABLE, BUSY, menuLabel,
  normalizeCheckErrorMessage, normalizeDownloadErrorMessage, isDrainRefusal, installErrorMessage,
};
