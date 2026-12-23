'use strict';
// daemon.rs connect_with / fall_back / attach_winner / replacement, over an
// injected Lifecycle (daemon-lifecycle.cjs is the native one; tests use a
// fixture). Every lifecycle method may return a value or a Promise.
const { versionCore, versionText, sameCore, comparePrecedence } = require('./daemon-version.cjs');
const { LkgState, starter } = require('./diagnostics.cjs');
const { Floor, eligible } = require('./lkg.cjs');
const { normalizeCutoverOwnerProof } = require('./remote-lock-rescue.cjs');
const { sanitizeDiagnostics } = require('./daemon-recover.cjs');

const PYTHON_REQUIRED = 'Python 3 is required';
const STAGING_FAILED = 'Could not prepare the replacement daemon. Retry later.';
const VERSION_UNKNOWN = 'Cannot determine the daemon version. Update the plugin before retrying.';
const NEWER_RUNNING = 'The running daemon is newer than this app. Update Werkschaft before retrying.';
const REPLACEMENT_FAILED = 'No healthy replacement was found. Keeping the current connection.';
const HEALTH_UNCERTAIN = 'Could not recheck the daemon after staging. Retry later.';
const PACKAGE_REJECTED = 'Werkschaft could not start the bundled daemon';
const NOT_HEALTHY = 'Dashboard did not become healthy. Retry to reconnect.';
const START_FAILED = 'Could not start the dashboard daemon. Retry to reconnect.';
const CANNOT_SELECT = 'Cannot select the replacement daemon. Keeping the current connection.';
const CANNOT_AUTHENTICATE = 'Cannot authenticate the replacement. Keeping the current connection.';
const PYTHON_FOR_REPLACE = 'Python 3 is required to replace the daemon. Keeping the current connection.';
const NONE_AFTER_REPLACEMENT = 'No healthy daemon was found after replacement. Retry to reconnect.';
const OLDER_ATTACHED = 'Another daemon is serving an older core than this app. Attaching to it.';
const OLDER_WON = 'An older or unidentified daemon won the handoff. Retry to reconnect.';
const CUTOVER_HOLDERS_ACTIVE = 'Active 0.55.x sessions or holders must stop before 0.56.0 can start.';
const CUTOVER_RECORDS_UNRESOLVED = 'Some 0.55.x session records could not be resolved. Finish or close the original 0.55.x owner, then retry.';
const BELOW_FLOOR = 'The selected daemon is below the daemon-minor floor and will not be started.';
const FORWARD_RETRY = 'The daemon did not finish starting, and the daemon-minor floor has already advanced, so no older version can be started instead. Retry to finish starting the staged update.';
const FLOOR_UNKNOWN = 'The daemon version history could not be verified, so nothing was stopped and no older version was started. Install a current Werkschaft release, then retry.';
const CUTOVER_OWNER_CORE = [0, 55];

// Stable codes for callers (recovery page, dashboard bridge).
const REFUSAL_CODES = new Map([
  [STAGING_FAILED, 'staging-failed'], [VERSION_UNKNOWN, 'version-unknown'], [NEWER_RUNNING, 'newer-running'],
  [REPLACEMENT_FAILED, 'replacement-failed'], [HEALTH_UNCERTAIN, 'unhealthy'], [CANNOT_SELECT, 'no-package'],
  [CANNOT_AUTHENTICATE, 'unauthenticated'], [PYTHON_FOR_REPLACE, 'python-missing'], [OLDER_ATTACHED, 'older-attached'],
  [CUTOVER_HOLDERS_ACTIVE, 'cutover-holders-active'], [CUTOVER_RECORDS_UNRESOLVED, 'cutover-records-unresolved'],
  [BELOW_FLOOR, 'below-floor'], [FORWARD_RETRY, 'below-floor-forward'], [FLOOR_UNKNOWN, 'floor-unknown'],
]);

// Go's optional `reason` on an unavailable starter result, mapped to Electron's
// refusal code. Unknown reasons stay ignored for forward compatibility.
const CUTOVER_REASONS = new Map([
  ['cutover_holders_active', { refusal: CUTOVER_HOLDERS_ACTIVE, code: 'cutover-holders-active' }],
  ['cutover_records_unresolved', { refusal: CUTOVER_RECORDS_UNRESOLVED, code: 'cutover-records-unresolved' }],
]);
const cutoverReason = value => CUTOVER_REASONS.get(value) || null;

function isCutoverOwner(version) {
  const core = versionCore(version);
  return !!core && core[0] === CUTOVER_OWNER_CORE[0] && core[1] === CUTOVER_OWNER_CORE[1];
}

// The starter JSON line is the only launch-time proof of which process this
// starter created: a positive pid/port and the version it started, under an
// outcome of exactly 'started'. 'running' means Go found a winner someone
// else started, and a starter that emitted no outcome line (legacy/exit-only
// fakes) proves nothing. The settled daemon must be that same process and
// version, or the evidence does not bind to it.
function starterEvidenceMatches(launch, daemon) {
  const evidence = launch && launch.starterEvidence;
  if (!evidence || evidence.outcome !== 'started') return false;
  if (!Number.isSafeInteger(evidence.pid) || evidence.pid <= 0) return false;
  if (!Number.isSafeInteger(evidence.port) || evidence.port <= 0 || evidence.port > 65535) return false;
  if (typeof evidence.version !== 'string' || !evidence.version) return false;
  const endpoint = daemon && daemon.endpoint;
  if (!endpoint || endpoint.pid !== evidence.pid || endpoint.port !== evidence.port) return false;
  return evidence.version === daemon.version;
}

class ConnectionError extends Error {
  constructor(reason, { pythonRequired = false, diagnostics = null, code = 'connect-failed' } = {}) {
    super(reason);
    this.reason = reason;
    this.pythonRequired = pythonRequired;
    this.diagnostics = diagnostics;
    this.code = code;
  }
}

const sameDaemon = (a, b) => a === b || (!!a && !!b && (typeof a.equals === 'function' ? a.equals(b) : false));

// Whether a candidate of `candidate` core replaces a daemon running `running`.
// -> { replace: boolean } | { refuse: reason }
// The version a candidate/package actually declares: its versionText, its
// metadata version, or versionText of its core version array (the shapes
// daemon-package.cjs produces), tolerating a plain version string.
function candidateVersion(candidate) {
  if (!candidate) return null;
  if (typeof candidate === 'string') return candidate;
  if (Array.isArray(candidate)) return versionText(candidate);
  if (candidate.versionText) return candidate.versionText;
  if (candidate.metadata?.version) return candidate.metadata.version;
  if (Array.isArray(candidate.version)) return versionText(candidate.version);
  return typeof candidate.version === 'string' ? candidate.version : null;
}
function replacement(candidate, running, intent) {
  const daemon = typeof running === 'string' ? { version: running } : running;
  const order = comparePrecedence(candidateVersion(candidate), daemon.version);
  if (order === null) return { refuse: VERSION_UNKNOWN };
  if (order > 0) return { replace: true };
  if (order < 0) return intent === 'replace' ? { refuse: NEWER_RUNNING } : { replace: false };
  const sameContent = candidate.binarySha256 && daemon.contentHash &&
    candidate.binarySha256.toLowerCase() === daemon.contentHash.toLowerCase();
  return { replace: !!(intent === 'replace' || (!sameContent && candidate.buildTime > 0 &&
    daemon.buildTime > 0 && candidate.buildTime > daemon.buildTime)) };
}

const answer = (daemon, extra = {}) => ({ daemon, refusal: null, refusalCode: null, fallback: null, launched: null, attempted: false, candidate: null, ...extra });
const refuse = (daemon, reason, extra = {}) => answer(daemon, { refusal: reason, refusalCode: REFUSAL_CODES.get(reason) || 'refused', ...extra });

// The floor is re-read at every decision point: a first-crossing
// candidate commits it during its own launch, so any value read before
// that launch is stale for quarantine/rollback decisions afterwards.
// An unreadable local floor may be upgraded by trusted read-only
// evidence only (NativeLifecycle.floorWithEvidence via the Go helper
// inspect): a known effective floor admits on its merits, while
// floor_unknown keeps the fail-closed unreadable verdict — never an
// LKG downgrade under an unknown fence.
async function readFloor(lc, candidateVersionHint = null) {
  let floor;
  try { floor = await lc.floor(); } catch { floor = Floor.UNREADABLE; }
  if (floor && floor.kind === 'unreadable' && typeof lc.floorWithEvidence === 'function') {
    try {
      const evidence = await lc.floorWithEvidence(candidateVersionHint);
      if (evidence && evidence.kind === 'at') return evidence;
    } catch {}
  }
  return floor || Floor.UNREADABLE;
}

// Closed-set T0 diagnostics from one starter launch (sub_reason,
// survivors, quarantine_path, floor), already sanitized at the starter
// seam and re-sanitized here for direct fixture launches.
function launchDiagnostics(launch) {
  return sanitizeDiagnostics(launch || {});
}

// Digests that must never be offered as fallback: an explicit exclude
// set or the lifecycle's excludeSha (rollback passes the quarantined
// update's digest there). The failed candidate's own digest is NOT
// auto-excluded: a previously health-verified LKG stage holding the
// same bytes under a different stage is a legitimate fallback (the
// bundled cold-start path depends on it); the just-launched stage
// itself is excluded by name in fallBack.
function excludedShas(lc, extra = {}) {
  const out = new Set();
  const add = value => { if (typeof value === 'string' && value) out.add(value.toLowerCase()); };
  for (const value of extra.excludeSha || []) add(value);
  for (const value of lc.excludeSha || []) add(value);
  return out;
}

function attachWinner(daemon, running, candidate) {
  const decision = replacement(candidate, daemon, 'connect');
  if (!decision.refuse && !decision.replace) return answer(daemon);
  if (!decision.refuse && running) {
    const order = comparePrecedence(daemon.version, running.version);
    if (order > 0 || (order === 0 && (running.buildTime <= 0 ||
        daemon.buildTime <= 0 || daemon.buildTime >= running.buildTime))) {
      return refuse(daemon, OLDER_ATTACHED);
    }
  }
  throw new ConnectionError(OLDER_WON, { code: 'handoff-lost' });
}

async function retryConnection(lc, options, running, previous) {
  // Replace applied to the original incumbent. Re-evaluate a late winner as
  // a normal connection, retaining work already attempted if this retry exits early.
  const provenance = value => ({ ...previous, ...value,
    attempted: previous.attempted || !!value.attempted,
    launched: value.launched || previous.launched || null,
  });
  try {
    return provenance(await connectWith(lc, 'connect', { ...options, running, replacementRetried: true }));
  } catch (error) {
    Object.assign(error, provenance(error));
    throw error;
  }
}

// `options.diagnostics` = { home, platform } for redaction in tests.
async function connectWith(lc, intent, options = {}) {
  const log = lc.log ? (msg) => lc.log(msg) : () => {};
  const running = options.running || await lc.discover();
  if (intent === 'recover' && running) return answer(running);
  if (!running && !(await lc.pythonAvailable())) {
    throw new ConnectionError(PYTHON_REQUIRED, { pythonRequired: true, code: 'python-missing' });
  }
  let selected;
  try { selected = await lc.select(); } catch (error) {
    if (running) return intent === 'replace' ? refuse(running, CANNOT_SELECT) : answer(running);
    log(`The bundled daemon package was rejected: ${error.message}`);
    const d = lc.diagnostics(PACKAGE_REJECTED);
    d.variant = error.variant || 'Unavailable';
    d.tree = error.tree || null;
    d.path = error.path || null;
    d.detail = error.message || null;
    d.bundledVersion = (await lc.bundledVersion()) || null;
    return fallBack(lc, PACKAGE_REJECTED, d, null, 'no-package', { selectFailed: true });
  }
  const core = selected.version;
  let identity = null;
  if (running) {
    const decision = replacement(selected, running, intent);
    if (decision.refuse) return refuse(running, decision.refuse, { candidate: selected });
    if (!decision.replace) return answer(running, { candidate: selected });
    // Never hand a flagged holder-stop launch to a running predecessor; the
    // cutover state machine revalidates absence before asking for it.
    if (options.cutoverStopHolders) return refuse(running, CUTOVER_HOLDERS_ACTIVE, { candidate: selected });
    try { identity = running.predecessor(); } catch { return refuse(running, CANNOT_AUTHENTICATE, { candidate: selected }); }
    if (!(await lc.pythonAvailable())) return refuse(running, PYTHON_FOR_REPLACE, { candidate: selected });
  }
  // Never launch a selected candidate below the committed floor
  // (bundled included): re-read the floor now, at launch decision time.
  // With a daemon running, keep that connection; with none, fall back
  // to an eligible LKG at/above the floor instead of launching below it.
  {
    const floorNow = await readFloor(lc, candidateVersion(selected));
    if (!Floor.admits(floorNow, candidateVersion(selected))) {
      if (floorNow.kind === 'unreadable') {
        // Unrecoverable provenance: actionable forward guidance through
        // the normal startup failure, never a kill and never an LKG
        // downgrade under an unknown fence.
        if (running) return refuse(running, FLOOR_UNKNOWN, { candidate: selected });
        log('The daemon-minor floor could not be verified; not launching');
        const d = lc.diagnostics(FLOOR_UNKNOWN);
        d.bundledVersion = versionText(core);
        return fallBack(lc, FLOOR_UNKNOWN, d, null, 'floor-unknown', { candidate: selected });
      }
      if (running) return refuse(running, BELOW_FLOOR, { candidate: selected });
      log(`The selected daemon v${versionText(core)} is below the daemon-minor floor; not launching it`);
      const d = lc.diagnostics(BELOW_FLOOR);
      d.bundledVersion = versionText(core);
      return fallBack(lc, BELOW_FLOOR, d, null, 'below-floor', { candidate: selected });
    }
  }
  let staged;
  try { staged = await lc.stage(selected); } catch (error) {
    if (running) return refuse(running, STAGING_FAILED, { candidate: selected, attempted: true });
    const reason = error.message || 'Cannot stage daemon package';
    log(`Could not stage the bundled daemon: ${reason}`);
    const d = lc.diagnostics(reason);
    d.bundledVersion = versionText(core);
    return fallBack(lc, reason, d, null, 'launch-failed', { candidate: selected, attempted: true });
  }
  const current = await lc.discover();
  if (!sameDaemon(current, running)) {
    await lc.discard(staged);
    if (current) {
      if (!options.replacementRetried && !options.cutoverRetry && replacement(selected, current, 'connect').replace) {
        if (options.cutoverStopHolders) return refuse(current, CUTOVER_HOLDERS_ACTIVE, { candidate: selected, attempted: true });
        return retryConnection(lc, options, current, { candidate: selected, attempted: true });
      }
      return { ...attachWinner(current, running, selected), candidate: selected, attempted: true };
    }
    if (running && (await lc.stillHealthy(running))) return refuse(running, HEALTH_UNCERTAIN, { candidate: selected, attempted: true });
    throw Object.assign(new ConnectionError(HEALTH_UNCERTAIN, { code: 'unhealthy' }), { candidate: selected, attempted: true });
  }
  const stage = await lc.stageRef(staged);
  const cutoverStopHolders = !!options.cutoverStopHolders && !running;
  // The flagged launch carries the normalized dead-owner proof (exact
  // {pid, 0.55.<patch>, content_hash} shape Go validates) or none. A
  // supplied but unnormalizable proof fails closed before any launch:
  // it must never reach the starter env, and no implicit retry follows.
  let cutoverOwnerProof = null;
  if (cutoverStopHolders && options.cutoverOwnerProof != null) {
    cutoverOwnerProof = normalizeCutoverOwnerProof(options.cutoverOwnerProof);
    if (!cutoverOwnerProof) {
      await lc.discard(staged);
      throw Object.assign(new ConnectionError('Invalid cutover owner proof', { code: 'cutover-proof-invalid' }),
        { attempted: true, candidate: selected });
    }
  }
  const launch = await lc.launch(staged, identity, intent === 'replace', cutoverStopHolders, cutoverOwnerProof);
  const settled = await lc.settle();
  const cutover = cutoverReason(launch && launch.reason);
  if (cutover) {
    const launchedStage = stage ? stage.name : null;
    const extra = { launched: launchedStage, attempted: true, candidate: selected, became: false, launch,
      ...launchDiagnostics(launch) };
    // Same-daemon refusal keeps the running daemon; absence is a typed error.
    if (running && (!settled || sameDaemon(settled, running))) {
      const daemon = settled && sameDaemon(settled, running) ? settled : running;
      const result = refuse(daemon, cutover.refusal, extra);
      await lc.collect(launchedStage, result.daemon);
      return result;
    }
    await lc.collect(launchedStage, settled || null);
    const error = new ConnectionError(cutover.refusal, { code: cutover.code });
    Object.assign(error, { attempted: true, candidate: selected, launched: launchedStage, launch,
      ...launchDiagnostics(launch) });
    throw error;
  }
  if (settled && !sameDaemon(settled, running) && !options.replacementRetried && !options.cutoverRetry &&
      replacement(selected, settled, 'connect').replace && !options.cutoverStopHolders) {
    await lc.collect(stage ? stage.name : null, settled);
    return retryConnection(lc, options, settled, {
      launched: stage ? stage.name : null, candidate: selected, attempted: true, became: false, launch,
    });
  }
  // Only the stage whose own process became the daemon is last known good.
  let became = false;
  if (settled && stage && launch.spawned && !sameDaemon(settled, running) && (await lc.became(settled, stage))) {
    became = true;
    await lc.record(stage, settled);
  }
  const launched = stage ? stage.name : null;
  // Sanitized launch diagnostics ride the success result too (not only
  // cutover refusals): a started candidate that remediated quarantine
  // keeps its quarantine_path for the caller's diagnostics, re-sanitized
  // here so direct fixture launches cannot smuggle raw fields through.
  const extra = { launched, attempted: true, candidate: selected, became, launch, ...launchDiagnostics(launch) };
  let result, failure = null;
  if (settled && sameDaemon(settled, running)) result = refuse(settled, REPLACEMENT_FAILED, extra);
  else if (settled) {
    try { result = { ...attachWinner(settled, running, selected), ...extra }; } catch (error) { failure = error; }
  } else if (running) failure = new ConnectionError(NONE_AFTER_REPLACEMENT, { code: 'unhealthy' });
  else {
    const reason = launch.started ? NOT_HEALTHY : START_FAILED;
    log(`The bundled daemon v${versionText(core)} did not start: ${reason} (exit code ${launch.exitCode})`);
    const d = lc.diagnostics(reason);
    d.bundledVersion = versionText(core);
    starter(d, launch.exitCode, launch.stderr, options.diagnostics);
    if (d.stderrTail) log(`daemon-start stderr (tail):\n${d.stderrTail}`);
    return fallBack(lc, reason, d, launched, launch.started ? 'unhealthy' : 'launch-failed', extra);
  }
  await lc.collect(launched, result ? result.daemon : null);
  if (failure) throw Object.assign(failure, { attempted: true, candidate: selected, launched });
  return result;
}

// No daemon runs and the selected package could not start: start the newest
// health-verified stage `daemon-minor-floor` admits, revalidated where it is.
// The floor is re-read before this generic rollback (a failed candidate may
// have committed it), again after each reopen, and immediately before each
// launch, so a floor race can never launch a below-floor stage. The failed
// candidate's just-launched stage and any lifecycle-excluded digest are
// excluded, and every
// eligible entry is validated in turn: a reopen/version failure or a launch
// that never becomes healthy moves on to the next eligible LKG.
async function fallBack(lc, reason, diagnostics, launched, code, extra = {}) {
  const log = lc.log ? (msg) => lc.log(msg) : () => {};
  const hint = candidateVersion(extra.candidate);
  let floor = await readFloor(lc, hint);
  diagnostics.minorFloor = Floor.label(floor);
  const excluded = excludedShas(lc, extra);
  const launchedStage = typeof launched === 'string' ? launched : (extra.launched || null);
  const recordedAll = await lc.recorded();
  const recorded = (recordedAll || []).filter(entry => entry.stage !== launchedStage);
  const usable = eligible(recorded, floor, excluded);
  if (!usable.length) {
    if (!recordedAll.length) {
      diagnostics.lkg = LkgState.NONE;
      log('No last known good stage is recorded');
    } else if (!recorded.length || !eligible(recorded, floor).length) {
      const newest = eligible(recorded, Floor.ABSENT, excluded)[0] || eligible(recordedAll, Floor.ABSENT)[0];
      diagnostics.lkg = LkgState.BLOCKED;
      diagnostics.floorBlocked = true;
      log(`The fallback to v${newest ? newest.version : '?'} is blocked by daemon-minor-floor (${Floor.label(floor) || ''})`);
      diagnostics.lkgVersion = newest ? newest.version : null;
    } else {
      // Floor-eligible stages exist but every one is the failed
      // candidate itself: no fallback to offer.
      diagnostics.lkg = LkgState.NONE;
      diagnostics.floorBlocked = floor && floor.kind === 'at';
      log('The only eligible last known good stage is the failed candidate itself');
      diagnostics.lkgVersion = eligible(recorded, floor)[0]?.version || null;
    }
  } else {
    diagnostics.lkg = LkgState.INVALID;
    for (const entry of usable) {
      diagnostics.lkgVersion = entry.version;
      floor = await readFloor(lc, entry.version);
      diagnostics.minorFloor = Floor.label(floor);
      if (!Floor.admits(floor, entry.version)) {
        diagnostics.lkg = LkgState.BLOCKED;
        diagnostics.floorBlocked = true;
        log(`The fallback to v${entry.version} is blocked by daemon-minor-floor (${Floor.label(floor) || ''})`);
        break;
      }
      let pkg;
      try { pkg = await lc.reopen(entry); } catch (error) {
        log(`Last known good stage ${entry.stage} (v${entry.version}) failed revalidation: ${error.message}`);
        continue;
      }
      const actual = candidateVersion(pkg);
      if (actual && versionCore(actual) && !sameCore(versionCore(actual), versionCore(entry.version))) {
        log(`Last known good stage ${entry.stage} (v${entry.version}) reopened as v${actual}; not launching it`);
        continue;
      }
      if (pkg && typeof pkg.binarySha256 === 'string' && excluded.has(pkg.binarySha256.toLowerCase())) {
        log(`Last known good stage ${entry.stage} (v${entry.version}) is the failed candidate itself; not relaunching it`);
        continue;
      }
      floor = await readFloor(lc, actual && versionCore(actual) ? actual : entry.version);
      diagnostics.minorFloor = Floor.label(floor);
      if (!Floor.admits(floor, actual && versionCore(actual) ? actual : entry.version)) {
        diagnostics.lkg = LkgState.BLOCKED;
        diagnostics.floorBlocked = true;
        log(`The fallback to v${entry.version} is blocked by daemon-minor-floor (${Floor.label(floor) || ''})`);
        break;
      }
      log(`Starting last known good stage ${entry.stage} (v${entry.version})`);
      const launch = await lc.launchKept(pkg);
      const daemon = await lc.settle();
      if (daemon) {
        await lc.collect(launched, daemon);
        diagnostics.lkg = LkgState.RUNNING;
        const fallback = sameCore(versionCore(daemon.version), versionCore(entry.version));
        // A settled daemon of another version is a competitor that won
        // the handoff: attach to it, but never claim it as this LKG stage.
        return { ...answer(daemon), ...extra, launched, fallback: fallback ? diagnostics : null, lkgEntry: fallback ? entry : null, lkgPackage: fallback ? pkg : null };
      }
      diagnostics.lkg = LkgState.FAILED;
      diagnostics.lkgVersion = entry.version;
      log(`Last known good v${entry.version} did not become healthy (exit code ${launch.exitCode})`);
    }
  }
  await lc.collect(launched, null);
  // After a floor commitment with no eligible fallback, the actionable
  // recovery is retrying forward — never a below-floor rollback.
  let finalReason = reason;
  if (floor && floor.kind === 'unreadable') {
    // Unrecoverable provenance: the normal startup failure carries the
    // forward guidance; no older stage was launched under the unknown
    // fence (eligible() admits nothing) and nothing was killed.
    diagnostics.floorUnknown = true;
    finalReason = FLOOR_UNKNOWN;
  } else if (diagnostics.floorBlocked && floor && floor.kind === 'at') {
    const candidateCore = versionCore(candidateVersion(extra.candidate));
    const atOrAboveFloor = !candidateCore || candidateCore[0] > floor.at[0] ||
      (candidateCore[0] === floor.at[0] && candidateCore[1] >= floor.at[1]);
    if (atOrAboveFloor) finalReason = FORWARD_RETRY;
  }
  throw Object.assign(new ConnectionError(finalReason, { diagnostics, code }), { attempted: !!extra.attempted, candidate: extra.candidate || null, launched });
}

// Explicit filtered, verified 0.55.x-only LKG reopen/launch for the first
// cutover. Uses Floor.admits plus the 0.55.x core filter, revalidates the kept
// stage with lc.reopen, and launches it with lc.launchKept; never reselects a
// candidate and never starts a 0.56 candidate, so it cannot create a refusal loop.
async function cutoverOwnerEntries(lc) {
  const floor = await readFloor(lc);
  const recorded = await lc.recorded();
  return eligible(recorded, floor).filter(entry => isCutoverOwner(entry.version));
}

// -> { eligible, daemon, lkgEntry, lkgPackage, launch }
// Only a daemon provably from the reopened 0.55.x package is returned: the
// package's own declared version must match the recorded entry, the floor
// must still admit it immediately before launch, and after launch the
// starter's own 'started' evidence (pid/port/version) must match the settled
// daemon AND lc.became must bind that daemon to this package's binary digest
// (sameCore version alone would also match a different build, or a late
// winner another client started from the same version). Anything else is
// an uncertain owner and is never handed to a caller as one to stop: in
// particular a same-version late winner that Go merely reported as
// 'running' is rejected, so an affirmative caller aborts instead of
// stopping a process this launch never created.
async function reopenCutoverOwner(lc) {
  const log = lc.log ? (msg) => lc.log(msg) : () => {};
  const entries = await cutoverOwnerEntries(lc);
  if (!entries.length) return { eligible: false, daemon: null, lkgEntry: null, lkgPackage: null, launch: null };
  let launch = null;
  for (const entry of entries) {
    let pkg;
    try { pkg = await lc.reopen(entry); } catch (error) {
      log(`Last known good stage ${entry.stage} (v${entry.version}) failed revalidation: ${error.message}`);
      continue;
    }
    const actual = candidateVersion(pkg);
    if (!actual || !isCutoverOwner(actual) || !sameCore(versionCore(actual), versionCore(entry.version))) {
      log(`Last known good stage ${entry.stage} (v${entry.version}) reopened as v${actual || '?'}; not launching it as the 0.55.x owner`);
      continue;
    }
    let floorNow;
    try { floorNow = await readFloor(lc, entry.version); } catch { floorNow = Floor.UNREADABLE; }
    if (!floorNow || !Floor.admits(floorNow, entry.version)) {
      log(`The upgrade floor no longer admits the last known good v${entry.version}; not launching it as the 0.55.x owner`);
      continue;
    }
    log(`Starting last known good stage ${entry.stage} (v${entry.version})`);
    launch = await lc.launchKept(pkg);
    const daemon = await lc.settle();
    if (!daemon) {
      log(`Last known good v${entry.version} did not become healthy (exit code ${launch && launch.exitCode})`);
      break;
    }
    if ((launch && launch.started === false) || !starterEvidenceMatches(launch, daemon) ||
        !sameCore(versionCore(daemon.version), versionCore(entry.version))) {
      log(`The daemon after launching last known good v${entry.version} is not proven to be that package's process; not treating it as the 0.55.x owner`);
      break;
    }
    let became = false;
    try { became = typeof lc.became === 'function' ? await lc.became(daemon, pkg) : false; } catch { became = false; }
    if (!became) {
      log(`The daemon after launching last known good v${entry.version} does not match that package's running digest; not treating it as the 0.55.x owner`);
      break;
    }
    return { eligible: true, daemon, lkgEntry: entry, lkgPackage: pkg, launch };
  }
  return { eligible: true, daemon: null, lkgEntry: null, lkgPackage: null, launch };
}

module.exports = {
  PYTHON_REQUIRED, STAGING_FAILED, VERSION_UNKNOWN, NEWER_RUNNING, REPLACEMENT_FAILED, HEALTH_UNCERTAIN, PACKAGE_REJECTED,
  NOT_HEALTHY, START_FAILED, CANNOT_SELECT, CANNOT_AUTHENTICATE, PYTHON_FOR_REPLACE, NONE_AFTER_REPLACEMENT, OLDER_ATTACHED, OLDER_WON,
  CUTOVER_HOLDERS_ACTIVE, CUTOVER_RECORDS_UNRESOLVED, BELOW_FLOOR, FORWARD_RETRY, FLOOR_UNKNOWN, REFUSAL_CODES,
  ConnectionError, sameDaemon, replacement, attachWinner, connectWith, fallBack,
  cutoverReason, isCutoverOwner, cutoverOwnerEntries, reopenCutoverOwner, starterEvidenceMatches,
};
