'use strict';
// One-step direct stop of a live prior-minor (0.55.x) daemon for the
// consented 0.56 cutover: capture the authenticated-health owner proof
// (through the daemon's own fresh-health method, plus actual OS
// listener ownership of the recorded port), best-effort POST
// /shutdown/all, POST /shutdown (upgrade intent) fallback on
// 409/legacy/stall, bounded exit waits, and — only when graceful stop
// fails or stalls — termination of the prior daemon PID after
// re-verifying the exact OS process instance (pid + start token +
// image path + sha256 image hash bound to the proof), the recorded
// endpoint identity, and the minor floor. The owner proof is bound to
// the captured OS instance (listener pid + image hash) before any
// destructive step; when fresh health becomes unavailable during a
// stall, termination may still proceed only on positive capture plus
// a fresh same-instance OS reproof (probe + listener), the endpoint
// record still unchanged (compared inside the Daemon), and the floor
// still below the cutover — never on a bare pid. One stall shape
// needs the listener itself to be positively vacant: a daemon that
// accepted graceful shutdown closes its listener at once (before
// agent/index/SQLite teardown, long before it removes its endpoint
// record), so a still-living captured instance can stall with health
// gone and no listener on the recorded port. Only then — graceful
// shutdown observed, health loss observed, unchanged endpoint plus
// pre-cutover floor reproved, identical OS instance reproved, and a
// positive vacant-port enumeration — may that same-instance
// termination proceed. A failed/ambiguous/malformed listener probe,
// multiple owners, or a foreign rebind always refuses. Any failed
// verification fails safe: nothing is killed. Exit after a kill is
// verified positively against the OS (same-handle wait on Windows,
// ESRCH / verified start mismatch on POSIX), never inferred from a
// stale endpoint record. Step logs carry closed-set tokens only —
// never a pid, token, cookie, endpoint, or error text. Holder
// termination after the daemon exits is the Go flagged launch's job
// (--cutover-stop-holders).
const { normalizeCutoverOwnerProof } = require('./remote-lock-rescue.cjs');
const {
  DAEMON_IMAGE_BASENAMES, DEFAULT_EXIT_WAIT_MS,
  WINDOWS_TERMINATE_WAIT_MS, WINDOWS_EXEC_TIMEOUT_MS, WINDOWS_TERMINATE_EXEC_TIMEOUT_MS,
  LISTENER_UNKNOWN, isPort, ownValue, listenerOwner,
  normalizeSnapshot, snapshotMatches,
  parsePsStartToken, parseLsofTxt, parseWindowsProbeJson, parseWindowsListenerPids,
  parseLsofListenerPid, parseLsofListenerPids, parseSsListenerPid, parseSsListenerPids,
  parseLsofListenerStatus, parseSsListenerStatus, parseWindowsListenerRows,
  parseWindowsListenerStatus, normalizeListenerStatus,
  safeKind, safeCategoryOf, failureOutcome, stoppedOutcome,
} = require('./cutover-process-parsers.cjs');
const {
  WINDOWS_SCRIPT, windowsListenerScript, createCutoverProcessTools,
} = require('./cutover-process-tools.cjs');

// The normalized dead-owner proof for a verified prior-minor daemon.
// The proof comes only from the daemon's own method (`Daemon.
// cutoverOwnerProof`, on the prototype: it re-discovers through
// authenticated health so version/hash are fresh, never the
// construction-time fields) — there is no stale-field fallback, and
// a daemon without that method proves nothing. /health is
// unauthenticated, so the captured proof additionally requires
// actual OS listener ownership: the pid owning the listening socket
// on the recorded port must be the proof pid, checked through the
// process tools at capture time. The bearer token never leaves the
// Daemon methods. A tools object without a listener verdict proves nothing
// (fail closed); callers that pass no tools get the real OS tools.
// The listener verdict from any tools seam, normalized closed-set.
// Real tools answer listenerStatus directly; a seam exposing only
// listenerPid (the pre-vacant contract) can prove ownership but can
// NEVER prove vacancy — its null conflates vacant with failed,
// ambiguous, and multi-owner scans, so it maps to owner-or-unknown
// here. A throwing or malformed seam answer is unknown. Callers
// must treat anything but the exact verdict they need as refusal.
async function queryListenerStatus(processTools, port) {
  if (!isPort(port) || !processTools ||
      (typeof processTools !== 'object' && typeof processTools !== 'function')) {
    return LISTENER_UNKNOWN;
  }
  try {
    if (typeof processTools.listenerStatus === 'function') {
      return normalizeListenerStatus(await processTools.listenerStatus(port));
    }
    if (typeof processTools.listenerPid === 'function') {
      return listenerOwner(await processTools.listenerPid(port));
    }
    return LISTENER_UNKNOWN;
  } catch { return LISTENER_UNKNOWN; }
}

async function captureCutoverOwnerProof(daemon, tools = null) {
  try {
    if (!daemon || (typeof daemon !== 'object' && typeof daemon !== 'function')) return null;
    if (typeof daemon.cutoverOwnerProof !== 'function') return null;
    const proof = normalizeCutoverOwnerProof(await daemon.cutoverOwnerProof());
    if (!proof) return null;
    const processTools = tools || createCutoverProcessTools({});
    if (typeof processTools.listenerStatus !== 'function' &&
        typeof processTools.listenerPid !== 'function') return null;
    const endpoint = daemon.endpoint;
    const port = endpoint && typeof endpoint === 'object' ? endpoint.port : undefined;
    // Positive prior ownership only: the recorded port's sole
    // listener must be the proof pid at capture time. A vacant or
    // unknown verdict here captures nothing (the closed-listener
    // allowance below is earned by shutdown observations that have
    // not happened yet at capture).
    const status = await queryListenerStatus(processTools, port);
    return status.state === 'owner' && status.pid === proof.pid ? proof : null;
  } catch { return null; }
}

// The direct-stop sequence. `verifyOwner()` (floor + endpoint identity
// recheck owned by the caller, through fresh health) returns the
// still-verified daemon or null and runs before every destructive
// step after the first; `daemon.fullStop()` re-verifies its own
// identity before sending, as the first step's recheck. When fresh
// health is unavailable after a graceful stall, `reproveOwner()`
// (floor still below the cutover + endpoint record unchanged,
// compared privately inside the Daemon) plus a fresh same-instance
// OS reproof (probe + listener) may still authorize the verified
// termination — and is rechecked before any escalation retry.
// Never throws: every failure is a closed-set outcome the caller
// turns into one fixed dialog message.
async function stopPriorDaemonDirect({
  daemon,
  callerVersion = null,
  verifyOwner = null,
  reproveOwner = null,
  captureProof = captureCutoverOwnerProof,
  logOutcome = null,
  tools = null,
  log = () => {},
  waitStoppedMs = DEFAULT_EXIT_WAIT_MS,
} = {}) {
  const step = (name, result) => {
    try { log(`cutover direct stop step=${name} result=${result}`); } catch {}
  };
  const processTools = tools || createCutoverProcessTools({});
  const ownPid = Number.isSafeInteger(processTools.ownPid) ? processTools.ownPid : process.pid;
  const waitExited = async target => {
    try { return !!target && typeof target.waitStopped === 'function' &&
      (await target.waitStopped(waitStoppedMs)) === true; } catch { return false; }
  };
  const reverify = async () => {
    if (typeof verifyOwner === 'function') {
      try { return (await verifyOwner()) || null; } catch { return null; }
    }
    return daemon || null;
  };

  try {
    if (!daemon || typeof daemon.fullStop !== 'function') {
      step('owner', 'unavailable');
      return failureOutcome('changed');
    }

    // 1. Authenticated proof + OS instance snapshot, before anything
    // destructive. The proof comes from the daemon's own fresh-health
    // method (with OS listener ownership checked at capture); the
    // snapshot binds the pid to its start token and image hash so a
    // later termination can never hit a reused pid. A snapshot whose
    // image hash is not the proof hash (or whose pid differs) was
    // never the health-named instance: the proof is discarded whole,
    // before any destructive step.
    let proof = null;
    try { proof = captureProof ? await captureProof(daemon, processTools) : null; }
    catch { proof = null; }
    let normalizedProof = normalizeCutoverOwnerProof(proof);
    step('proof', normalizedProof ? 'captured' : 'unavailable');
    let capturedSnapshot = null;
    if (normalizedProof) {
      try { capturedSnapshot = normalizeSnapshot(await processTools.probe(normalizedProof.pid)); }
      catch { capturedSnapshot = null; }
    }
    if (normalizedProof && capturedSnapshot &&
        (capturedSnapshot.pid !== normalizedProof.pid ||
         capturedSnapshot.imageHash !== normalizedProof.content_hash)) {
      step('process-snapshot', 'mismatch');
      normalizedProof = null;
      capturedSnapshot = null;
    } else {
      step('process-snapshot', capturedSnapshot ? 'captured' : 'unavailable');
    }

    const fail = (kind, base) => failureOutcome(kind, base);
    // Exit is verified first by the daemon's own endpoint-based wait;
    // a stale endpoint record left by a killed process can keep that
    // wait reporting alive forever, so direct cutover additionally
    // accepts positive OS death of the captured instance only
    // (tools.exitStatus: same-handle wait on Windows, ESRCH / verified
    // start mismatch on POSIX). No failed probe counts as death.
    const finishIfExited = async () => {
      // An endpoint record replaced by someone else makes the
      // endpoint-based wait report "gone". While a captured OS
      // instance is being tracked, that shortcut alone is not
      // trusted — a hijacked/replaced record over a still-living
      // captured process would otherwise read as exited — so the
      // positive OS death check below must prove it. The replacement
      // check runs again AFTER the (potentially long) endpoint wait:
      // a record replaced during the wait must not retroactively
      // validate that wait while the captured instance still lives.
      // Without a captured instance (no proof/snapshot) or an
      // exitStatus seam, the daemon's own wait keeps its original
      // semantics (a successor replacing the record after a verified
      // stop is the caller's revalidation to handle).
      const replacedNow = () => {
        try {
          return typeof daemon.endpointReplaced === 'function' &&
            daemon.endpointReplaced() === true;
        } catch { return false; }
      };
      const replacedBefore = replacedNow();
      const osTracked = !!normalizedProof && !!capturedSnapshot &&
        typeof processTools.exitStatus === 'function';
      const endpointGone = await waitExited(daemon);
      if (endpointGone) {
        const replaced = replacedBefore || replacedNow();
        if (!replaced || !osTracked) {
          step('exit-wait', 'exited');
          return stoppedOutcome(normalizedProof);
        }
      }
      if (normalizedProof && capturedSnapshot &&
          typeof processTools.exitStatus === 'function') {
        let status = null;
        try { status = await processTools.exitStatus(capturedSnapshot); } catch { status = null; }
        if (status && ownValue(status, 'gone') === true) {
          step('process-exit', 'gone');
          step('exit-wait', 'exited');
          return stoppedOutcome(normalizedProof);
        }
      }
      return null;
    };

    // 2. Best-effort graceful full stop. Two observations gate the
    // closed-listener allowance in step 4: a graceful shutdown was
    // actually observed (/shutdown/all stopped, the daemon itself
    // reporting already-stopping, or an accepted /shutdown upgrade),
    // and fresh health was later observed lost. Neither is inferred
    // from a bare failure kind or a missing process answer.
    let gracefulShutdownObserved = false;
    let healthLostObserved = false;
    let failureKind = 'unknown';
    let failureBase = {};
    let allOutcome = null;
    try { allOutcome = await daemon.fullStop(); } catch (error) {
      allOutcome = { kind: 'error', failureCategory: safeCategoryOf(error) };
    }
    if (!allOutcome || typeof allOutcome !== 'object' || Array.isArray(allOutcome)) {
      allOutcome = { kind: 'unknown' };
    }
    if (ownValue(allOutcome, 'kind') === 'stopped') {
      gracefulShutdownObserved = true;
      step('shutdown-all', 'stopped');
      const done = await finishIfExited();
      if (done) return done;
      step('exit-wait', 'stalled');
      failureKind = 'stopped';
    } else {
      failureKind = safeKind(ownValue(allOutcome, 'kind'));
      failureBase = allOutcome;
      if (failureKind === 'already-stopping') gracefulShutdownObserved = true;
      step('shutdown-all', failureKind);
      // Preserve the sanitized 409 evidence (projected remaining
      // items only) exactly once before the fallback replaces the
      // outcome, mirroring the Full Quit log contract.
      if (failureKind === 'incomplete' && typeof logOutcome === 'function') {
        try { logOutcome(allOutcome); } catch {}
      }
    }

    // 3. Upgrade-intent shutdown fallback (409 / legacy / stall),
    // after re-verifying the owner identity. When fresh health is
    // unavailable (the stall this fallback exists for), no
    // authenticated request can be sent — skip it (never invent a
    // duplicate destructive request) and let the termination gate
    // reprove the captured instance, when the caller supplies
    // reproveOwner; without a reproof path this still fails closed.
    const stillVerified = await reverify();
    if (!stillVerified) {
      healthLostObserved = true;
      const done = await finishIfExited();
      if (done) return done;
      if (typeof reproveOwner !== 'function') {
        step('owner-recheck', 'changed');
        return fail(failureKind, failureBase);
      }
      step('owner-recheck', 'unproven');
    } else {
      let upgradeAccepted = false;
      try {
        if (typeof stillVerified.shutdown !== 'function') throw new Error('unavailable');
        await stillVerified.shutdown({ callerVersion, intent: 'upgrade' });
        upgradeAccepted = true;
        gracefulShutdownObserved = true;
        step('shutdown-upgrade', 'accepted');
      } catch {
        step('shutdown-upgrade', 'refused');
      }
      if (upgradeAccepted) {
        const done = await finishIfExited();
        if (done) return done;
        step('exit-wait', 'stalled');
      }
    }

    // 4. Verified prior-PID termination fallback. Requires the proof,
    // the snapshot captured before any destructive step, and either a
    // still-valid fresh-health owner binding for the same pid, or —
    // when fresh health is unavailable after the stall — the reproof
    // path: positive capture + caller reproof (floor + unchanged
    // endpoint record) + a fresh probe matching the captured instance
    // exactly (start token + image hash = proof) + the recorded port
    // still owned by the proof pid at the OS listener. The one
    // exception to "still owned": after an observed graceful
    // shutdown and observed health loss, the reproof path may accept
    // a POSITIVELY VACANT port (the daemon closes its listener before
    // its long teardown finishes) — never an unknown/ambiguous/
    // multi-owner/foreign listener verdict. An endpoint owner change,
    // a wrong-role or non-daemon listener, pid reuse, or a floor
    // change refuses termination outright. The same reproof runs
    // again before any escalation retry.
    if (!normalizedProof || !capturedSnapshot || normalizedProof.pid === ownPid) {
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    const expectedPort = daemon.endpoint && typeof daemon.endpoint === 'object'
      ? daemon.endpoint.port : undefined;
    // The authorization mode of the most recent authorizeOwner():
    // 'health' (fresh-health binding answered for the proof pid) or
    // 'reproof' (health unanswered, caller reproof passed). The
    // vacant-port allowance requires 'reproof' both when the port
    // is sampled and again at the post-sample authorization, so a
    // health answer returning between the two refuses the kill.
    let lastAuthorizeMode = null;
    const freshInstance = async () => {
      let current = null;
      try { current = normalizeSnapshot(await processTools.probe(normalizedProof.pid)); }
      catch { current = null; }
      if (!snapshotMatches(capturedSnapshot, current) ||
          !current || current.imageHash !== normalizedProof.content_hash) return null;
      const status = await queryListenerStatus(processTools, expectedPort);
      if (status.state === 'owner' && status.pid === normalizedProof.pid) {
        step('listener', 'owner');
        return { snapshot: current, vacant: false };
      }
      if (status.state === 'owner') {
        step('listener', 'foreign');
        return null;
      }
      if (status.state === 'vacant') {
        step('listener', 'vacant');
        if (gracefulShutdownObserved && healthLostObserved &&
            lastAuthorizeMode === 'reproof') {
          return { snapshot: current, vacant: true };
        }
        return null;
      }
      step('listener', 'unproven');
      return null;
    };
    // Owner authorization for a termination signal: a fresh-health
    // binding for the proof pid when health answers, and — whenever
    // the caller supplies it — the reproof (floor still below the
    // cutover + private endpoint record unchanged). This runs before
    // the OS rechecks AND again immediately before the signal: the
    // probe/listener queries inside freshInstance can be slow
    // (PowerShell startup, image hashing), and a floor commit or
    // endpoint change landing during them must refuse the kill.
    const authorizeOwner = async () => {
      const bound = await reverify();
      let mode;
      if (bound) {
        const boundPid = ownValue(bound, 'endpoint')
          ? ownValue(ownValue(bound, 'endpoint'), 'pid') : undefined;
        if (boundPid !== normalizedProof.pid) { lastAuthorizeMode = null; return null; }
        mode = 'health';
      } else {
        healthLostObserved = true;
        if (typeof reproveOwner !== 'function') { lastAuthorizeMode = null; return null; }
        mode = 'reproof';
      }
      if (typeof reproveOwner === 'function') {
        let reproved = false;
        try { reproved = (await reproveOwner()) === true; } catch { reproved = false; }
        step('owner-reproof', reproved ? 'verified' : 'refused');
        if (!reproved) { lastAuthorizeMode = null; return null; }
      }
      lastAuthorizeMode = mode;
      return mode;
    };
    if (!(await authorizeOwner())) {
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    const fresh = await freshInstance();
    if (!fresh) {
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    const modeAfterFresh = await authorizeOwner();
    if (!modeAfterFresh || (fresh.vacant && modeAfterFresh !== 'reproof')) {
      step('process-verify', 'changed');
      step('process-terminate', 'unverified');
      return fail(failureKind, failureBase);
    }
    let current = fresh.snapshot;
    step('process-verify', 'verified');
    for (const force of [false, true]) {
      let result = null;
      try { result = await processTools.terminate(current, { force }); } catch { result = null; }
      const issued = result === true || (!!result && ownValue(result, 'ok') === true);
      const gone = !!result && ownValue(result, 'gone') === true;
      const exited = !!result && ownValue(result, 'exited') === true;
      step('process-terminate', issued ? 'issued' : gone ? 'gone' : 'failed');
      if (exited) {
        // The Windows same-handle wait already proved this exit.
        step('exit-wait', 'exited');
        return stoppedOutcome(normalizedProof);
      }
      const done = await finishIfExited();
      if (done) return done;
      if (!issued && !gone) break;
      if (force) break;
      // Escalation reproof: floor + endpoint (caller), fresh instance
      // and listener ownership (OS) must all still bind the captured
      // instance before the forced retry may be issued — including a
      // final authorization after the slow fresh-instance recheck,
      // immediately before the forced signal. A vacant-port first
      // signal additionally needs the final authorization to still
      // be in reproof (health-lost) mode.
      if (!(await authorizeOwner())) {
        step('process-verify', 'changed');
        break;
      }
      const again = await freshInstance();
      if (!again) {
        step('process-verify', 'changed');
        break;
      }
      const escalateMode = await authorizeOwner();
      if (!escalateMode || (again.vacant && escalateMode !== 'reproof')) {
        step('process-verify', 'changed');
        break;
      }
      current = again.snapshot;
    }
    return fail(failureKind, failureBase);
  } catch {
    return failureOutcome('unknown');
  }
}

module.exports = {
  DAEMON_IMAGE_BASENAMES, DEFAULT_EXIT_WAIT_MS, WINDOWS_SCRIPT, windowsListenerScript,
  WINDOWS_TERMINATE_WAIT_MS, WINDOWS_EXEC_TIMEOUT_MS, WINDOWS_TERMINATE_EXEC_TIMEOUT_MS,
  normalizeSnapshot, snapshotMatches,
  parsePsStartToken, parseLsofTxt, parseWindowsProbeJson, parseWindowsListenerPids,
  parseLsofListenerPid, parseLsofListenerPids, parseSsListenerPid, parseSsListenerPids,
  parseLsofListenerStatus, parseSsListenerStatus, parseWindowsListenerRows,
  parseWindowsListenerStatus, normalizeListenerStatus,
  createCutoverProcessTools, captureCutoverOwnerProof, stopPriorDaemonDirect,
};
