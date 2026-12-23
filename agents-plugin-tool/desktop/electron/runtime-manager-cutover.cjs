'use strict';
// First-crossing cutover flow extracted verbatim from RuntimeManager._cutoverFlow.
// Bound via cutover.cutoverFlow.call(this, intent, options) so all this.* calls
// and injected RuntimeManager seams stay identical.

function createCutover(deps = {}) {
  const path = deps.path || require('node:path');
  const fs = deps.fs || require('node:fs');
  const lkg = deps.lkg || require('./lkg.cjs');
  const daemonConnect = deps.daemonConnect || require('./daemon-connect.cjs');
  const daemonVersion = deps.daemonVersion || require('./daemon-version.cjs');
  const daemonRecover = deps.daemonRecover || require('./daemon-recover.cjs');
  const helpers = deps.helpers || require('./runtime-manager-helpers.cjs');
  const { connectWith, ConnectionError, sameDaemon, reopenCutoverOwner, isCutoverOwner } = daemonConnect;
  const { versionCore } = daemonVersion;
  const { sanitizeDiagnostics, sanitizeSurvivors, sanitizeResult } = daemonRecover;
  const {
    isCutoverCode, CUTOVER_ABORT_REASONS, safeFullStopKind,
    candidateVersionText, floorBelowCutover, floorBelowMinor,
    versionBelowMinor, atLeastCutover,
  } = helpers;

  async function cutoverFlow(intent, options) {
    const diagnostics = { env: this.env, platform: this.platform };
    let activeCandidate = options.candidate || null;
    let lc = null;
    let consent = null;
    const raw = async (opts, cutoverStopHolders, cutoverRetry = false, cutoverOwnerProof = null) => {
      const lifecycle = this._lifecycle(opts);
      lc = lifecycle;
      try {
        // Cutover retries pass replacementRetried/cutoverRetry so connectWith
        // never performs an implicit retryConnection launch inside them:
        // retries stay exactly the launches this flow chooses.
        const retryFlags = cutoverRetry ? { replacementRetried: true, cutoverRetry: true } : {};
        const result = await connectWith(lifecycle, intent, {
          diagnostics, cutoverStopHolders: !!cutoverStopHolders,
          cutoverOwnerProof: cutoverStopHolders ? (cutoverOwnerProof ?? null) : null,
          ...retryFlags,
        });
        return { lc: lifecycle, result, error: null };
      } catch (error) {
        if (error instanceof ConnectionError && isCutoverCode(error.code)) return { lc: lifecycle, result: null, error };
        throw error;
      }
    };
    const finish = async (result, useLc) => this._finish(result, useLc);
    const cutoverOf = (entry) => {
      if (entry.result && isCutoverCode(entry.result.refusalCode)) {
        return { code: entry.result.refusalCode, alive: true, result: entry.result, error: null,
          lc: entry.lc, candidate: entry.result.candidate || activeCandidate };
      }
      if (entry.error && isCutoverCode(entry.error.code)) {
        return { code: entry.error.code, alive: false, result: null, error: entry.error,
          lc: entry.lc, candidate: entry.error.candidate || activeCandidate };
      }
      return null;
    };
    const askConsent = (context = {}) => {
      if (!consent) {
        consent = (async () => {
          if (typeof this.confirmCutoverStopHolders !== 'function') {
            this.log('cutover stop consent cancelled');
            return false;
          }
          this.log('cutover stop consent modal shown');
          try {
            const answer = (await this.confirmCutoverStopHolders(context)) === true;
            this.log(answer ? 'cutover stop consent confirmed' : 'cutover stop consent cancelled');
            return answer;
          } catch {
            // A throwing dialog is a refusal; its error text is never logged.
            this.log('cutover stop consent cancelled');
            return false;
          }
        })();
      }
      return consent;
    };
    const attachCurrent = (daemon, useLc) => {
      // Every caller attaches a rediscovered current 0.56+ winner after
      // revalidation; only that fixed classification is logged.
      this.log('cutover owner revalidated (winner=current)');
      return finish({
        daemon, refusal: null, refusalCode: null, fallback: null, attempted: true, launched: null, candidate: activeCandidate,
      }, useLc);
    };

    // Hung-predecessor preflight: a prior daemon wedged on the starter
    // lock may never produce a typed refusal. Only when discovery
    // finds no healthy daemon but a prior endpoint record exists do we
    // consult the read-only helper inspect; a proven crossing marks a
    // *candidate* hung predecessor. It qualifies for the consent flow
    // only together with an unavailable start (a typed launch failure
    // from the unflagged attempt below) — never on a generic catch, so
    // unrelated failures (python missing, staging, selection) can
    // never become force-stop triggers. No endpoint / no crossing /
    // any other failure changes nothing.
    const firstEntry = await (async () => {
      let hung = null;
      try {
        const probeLc = this._lifecycle({ ...options });
        lc = probeLc;
        const discovered = await probeLc.discover().catch(() => null);
        if (!discovered && probeLc.dashboard &&
            fs.existsSync(path.join(probeLc.dashboard, 'endpoint.json'))) {
          // The helper must run the binary whose version decides the
          // crossing: the explicitly-threaded candidate when there is
          // one, otherwise this lifecycle's own selection (staged
          // runtime or bundled) — never a hardcoded bundled fallback.
          let probeCandidate = options.candidate || null;
          if (!probeCandidate) {
            try { probeCandidate = (await probeLc.select()) || null; } catch {}
          }
          const insp = await this._runDaemonRecover('inspect', {
            candidate: probeCandidate, cache: probeLc.cache,
          });
          if (insp.crossing) hung = insp;
        }
      } catch {}
      try {
        return { entry: await raw({ ...options }, false), hung };
      } catch (error) {
        // Confirmed hung predecessor + unavailable start qualifies:
        // only a typed ConnectionError from the launch/fallback path
        // (launch-failed / unhealthy / connect-failed) counts as the
        // unavailable start. Every other throw keeps its ordinary
        // startup-failure surface and never enters this flow.
        const unavailableStart = error instanceof ConnectionError &&
          (error.code === 'launch-failed' || error.code === 'unhealthy' ||
            error.code === 'connect-failed');
        if (hung && unavailableStart && error && typeof error === 'object') {
          return { entry: { lc, error }, hung };
        }
        throw error;
      }
    })();
    const first = firstEntry.entry;
    const firstCutover = cutoverOf(first) || (firstEntry.hung && first.error ? {
      code: 'cutover-holders-active', alive: false, result: null, error: first.error,
      lc: first.lc, candidate: first.error.candidate || activeCandidate, hung: true,
    } : null);
    if (!firstCutover) return finish(first.result, first.lc);
    activeCandidate = firstCutover.candidate || activeCandidate;
    const retryOptions = activeCandidate ? { ...options, candidate: activeCandidate } : { ...options };
    lc = firstCutover.lc;

    // Both pre-consent blockers (holders active and records unresolved)
    // enter this same single-consent flow; neither is an OK-only stop.
    // Dynamic candidate check: the candidate's major.minor decides
    // prior/same-minor, never a hardcoded pair, and the Go helper
    // re-proves the crossing under launcher-start.lock before any kill.
    const candidateCore = versionCore(candidateVersionText(activeCandidate) || this.shellVersion || '');
    const daemonMinorCompare = version => {
      const core = versionCore(version);
      if (!core || !candidateCore) return null;
      if (core[0] !== candidateCore[0]) return core[0] < candidateCore[0] ? -1 : 1;
      if (core[1] !== candidateCore[1]) return core[1] < candidateCore[1] ? -1 : 1;
      return 0;
    };
    const isSameOrNewerDaemon = daemon => {
      const cmp = daemonMinorCompare(daemon && daemon.version);
      if (cmp !== null) return cmp >= 0;
      return atLeastCutover(daemon && daemon.version) && !isCutoverOwner(daemon && daemon.version);
    };
    // Prior-minor predicate for the decline paths: dynamic against the
    // candidate core when known, legacy 0.55.x owner otherwise.
    const isPriorDaemon = version =>
      candidateCore ? versionBelowMinor(version, candidateCore) : isCutoverOwner(version);
    const floorBelowCandidate = floor =>
      candidateCore ? floorBelowMinor(floor, candidateCore) : floorBelowCutover(floor);
    const withDiag = (target, source) => ({ ...target, ...sanitizeDiagnostics(source || {}) });
    const recover = action => this._runDaemonRecover(action, {
      candidate: activeCandidate, cache: (lc && lc.cache) || null,
    });

    // Preflight inspect: strictly read-only admission evidence. It also
    // covers a hung predecessor that blocks the starter lock before any
    // typed refusal could arrive. floor_unknown never kills: pin a live
    // daemon if there is one, otherwise fail forward through the normal
    // startup-failure surface.
    const preflight = await recover('inspect');
    if (preflight.sub_reason === 'floor_unknown') {
      this.log('cutover floor unknown; nothing will be stopped');
      const guidance = this.t('cutover.floorUnknown');
      if (firstCutover.result) {
        return finish(withDiag({ ...firstCutover.result, refusal: guidance }, preflight), firstCutover.lc);
      }
      throw Object.assign(new ConnectionError(guidance, { code: firstCutover.code }),
        withDiag({ candidate: activeCandidate, attempted: true }, preflight));
    }
    const floorBelowDynamic = state => {
      if (state && floorBelowCandidate(state.floor)) return true;
      const floorCore = preflight && preflight.floor ? lkg.Floor.parse(preflight.floor) : null;
      return !!(candidateCore && floorCore &&
        (floorCore[0] < candidateCore[0] || (floorCore[0] === candidateCore[0] && floorCore[1] < candidateCore[1])));
    };

    const abortCutover = async (message, { lc: context = null, aliveResult = null, lkg: lkgContext = null, reason = 'unknown', diagnostics = null } = {}) => {
      // No OK-only modal: log the closed classification (plus sanitized
      // sub_reason), pin a still-running daemon when possible, and
      // otherwise throw the normal typed failure carrying diagnostics.
      const classification = CUTOVER_ABORT_REASONS.has(reason) ? reason : 'unknown';
      const diag = sanitizeDiagnostics(diagnostics || aliveResult || {});
      this.log(`cutover aborted (reason=${classification}${diag.sub_reason ? ` sub_reason=${diag.sub_reason}` : ''})`);
      const useLc = context || lc || firstCutover.lc;
      let current = null;
      try { current = await useLc.discover(); } catch { current = null; }
      const fallback = !current ? 'none' : lkgContext ? 'lkg' : 'current';
      this.log(`cutover abort rediscovery (current=${!!current} fallback=${fallback})`);
      if (current) {
        if (lkgContext) {
          return finish(withDiag({ daemon: current, refusal: message, refusalCode: firstCutover.code, fallback: null,
            attempted: true, launched: null, lkgEntry: lkgContext.lkgEntry, lkgPackage: lkgContext.lkgPackage,
            candidate: activeCandidate }, diag), useLc);
        }
        const base = aliveResult ? { ...aliveResult } : {};
        return finish(withDiag({ ...base, daemon: current, refusal: message,
          refusalCode: (aliveResult && aliveResult.refusalCode) || firstCutover.code,
          attempted: base.attempted !== undefined ? base.attempted : true, candidate: base.candidate || activeCandidate }, diag), useLc);
      }
      throw Object.assign(new ConnectionError(message, { code: firstCutover.code || 'cutover-holders-active' }),
        withDiag({ attempted: true, candidate: activeCandidate }, diag));
    };

    const askForceRetry = async result => {
      if (typeof this.confirmCutoverForceStop !== 'function') {
        this.log('cutover force-stop retry unavailable');
        return false;
      }
      try {
        const answer = await this.confirmCutoverForceStop({
          target: candidateVersionText(activeCandidate) || this.shellVersion || '',
          subReason: (result && result.sub_reason) || 'termination_failed',
          survivors: sanitizeSurvivors(result && result.survivors) || [],
        });
        this.log(answer === true ? 'cutover force-stop retry confirmed' : 'cutover force-stop retry cancelled');
        return answer === true;
      } catch {
        this.log('cutover force-stop retry cancelled');
        return false;
      }
    };

    // One flagged launch attempt. A same-or-newer-minor daemon is
    // attached, never force-stopped; a prior-minor daemon still present
    // is reported blocked for the escalation step; with no daemon the
    // flagged launch runs and Go's locked startup handles dead-record
    // remediation itself.
    const launchFlaggedOnce = async (cutoverOwnerProof = null) => {
      const state = await this._cutoverState(lc);
      if (state.current && isSameOrNewerDaemon(state.current)) {
        return { done: true, value: await attachCurrent(state.current, lc) };
      }
      if (state.current) return { blockedCurrent: true, state };
      this.log(`cutover direct flagged launch requested (proof=${cutoverOwnerProof ? 'captured' : 'none'})`);
      const flagged = await raw(retryOptions, true, true, cutoverOwnerProof);
      const flaggedCutover = cutoverOf(flagged);
      if (!flaggedCutover) return { done: true, value: await finish(flagged.result, flagged.lc) };
      return { cutover: flaggedCutover, flagged };
    };

    // Post-consent automatic escalation: the vetted helper re-proves
    // the dynamic crossing under the launcher lock and force-stops to
    // verified zero survivors; bounded retries (two automatic helper
    // attempts, then at most one post-dialog attempt), then the single
    // OS refusal dialog (Force-Stop All ws-mcp and Retry / Cancel).
    // Only a verified-zero helper result reaches the flagged launch.
    // The OS dialog is reserved for a demonstrated OS-level failure
    // (`termination_failed`, the helper's own verified-survivors
    // refusal): arbitrary helper/stage/lock failures keep the ordinary
    // typed-failure surface (a forward retry) and never re-force.
    const escalateAndLaunch = async (cutoverOwnerProof = null) => {
      let last = null;
      for (let attempt = 0; attempt < 2; attempt++) {
        last = await recover('cutover');
        if (last.ok) {
          const launched = await launchFlaggedOnce(cutoverOwnerProof);
          if (launched.done) return launched.value;
          if (launched.cutover) {
            last = sanitizeResult({ ok: false, crossing: true,
              ...sanitizeDiagnostics(launched.cutover.result || launched.cutover.error || {}) });
            break;
          }
          continue;
        }
        if (last.sub_reason === 'floor_unknown') {
          return abortCutover(this.t('cutover.floorUnknown'),
            { lc, reason: 'state-unreadable-before-stop', diagnostics: last });
        }
        if (last.sub_reason === 'not_crossing' || last.sub_reason === 'below_floor') {
          const state = await this._cutoverState(lc);
          if (state.current && isSameOrNewerDaemon(state.current)) return attachCurrent(state.current, lc);
          return abortCutover(this.t('cutover.abort.stillActive'),
            { lc, aliveResult: firstCutover.result, reason: 'holders-still-active', diagnostics: last });
        }
      }
      if (last && last.sub_reason === 'termination_failed' && await askForceRetry(last)) {
        // The floor may have advanced (or a same/newer winner arrived)
        // while the dialog was up: never re-force on stale consent.
        // Re-read fresh state and require the crossing to still hold
        // before the one bounded post-dialog helper attempt.
        const fresh = await this._cutoverState(lc);
        if (fresh.current && isSameOrNewerDaemon(fresh.current)) {
          return attachCurrent(fresh.current, lc);
        }
        if (!floorBelowCandidate(fresh.floor)) {
          return abortCutover(this.t('cutover.abort.stateChangedBeforeStop'),
            { lc, reason: 'state-changed-after-stop', diagnostics: last });
        }
        const again = await recover('cutover');
        if (again.ok) {
          const launched = await launchFlaggedOnce(cutoverOwnerProof);
          if (launched.done) return launched.value;
          if (launched.cutover) {
            last = sanitizeResult({ ok: false, crossing: true,
              ...sanitizeDiagnostics(launched.cutover.result || launched.cutover.error || {}) });
          } else last = again;
        } else last = again;
      }
      return abortCutover(this.t('cutover.abort.stillActive'),
        { lc, aliveResult: firstCutover.result, reason: 'holders-still-active', diagnostics: last });
    };

    const launchFlagged = async (cutoverOwnerProof = null) => {
      const firstTry = await launchFlaggedOnce(cutoverOwnerProof);
      if (firstTry.done) return firstTry.value;
      return escalateAndLaunch(cutoverOwnerProof);
    };

    // Recheck before prompting: a late same-or-newer-minor winner is
    // attached as-is with no modal. With neither a below-candidate
    // floor nor a helper-proven crossing there is nothing a consent
    // could safely stop, so fail without prompting (pin/throw, no OK
    // modal). A proven crossing with a hung/inaccessible predecessor
    // still prompts: the helper decides under the lock after consent.
    const beforeModal = await this._cutoverState(lc);
    if (beforeModal.current && isSameOrNewerDaemon(beforeModal.current)) {
      return attachCurrent(beforeModal.current, lc);
    }
    if (!floorBelowDynamic(beforeModal) && !(preflight && preflight.crossing)) {
      return abortCutover(this.t('cutover.abort.stateUnreadableBeforeStop'),
        { lc, aliveResult: firstCutover.result, reason: 'state-unreadable-before-stop', diagnostics: preflight });
    }

    const yes = await askConsent({
      target: candidateVersionText(activeCandidate) || this.shellVersion || '',
      subReason: (preflight && preflight.sub_reason) || '',
      prev: (beforeModal.current && beforeModal.current.version) ||
        (firstCutover.result && firstCutover.result.daemon && firstCutover.result.daemon.version) ||
        (firstCutover.error && firstCutover.error.daemon && firstCutover.error.daemon.version) || '',
    });
    if (!yes) {
      if (firstCutover.result) {
        // The refusal's daemon may have stopped or been replaced while the
        // prompt was up: revalidate it instead of finishing on that stale
        // result, and stay on whatever eligible background is running now.
        const state = await this._cutoverState(lc);
        if (state.current && sameDaemon(state.current, firstCutover.result.daemon)) {
          this.log('cutover owner revalidated (same=true)');
          return finish({ ...firstCutover.result, daemon: state.current }, lc);
        }
        if (state.current && isSameOrNewerDaemon(state.current)) {
          return attachCurrent(state.current, lc);
        }
        if (state.current && isPriorDaemon(state.current.version)) {
          return finish({ ...firstCutover.result, daemon: state.current, cutoverDeclined: true }, lc);
        }
        // Original gone: fall through to the eligible LKG fallback below.
      }
      const opened = await reopenCutoverOwner(lc);
      if (opened.daemon) {
        this.log('cutover fallback reopened (fallback=lkg)');
        return finish({ daemon: opened.daemon, refusal: null, refusalCode: null, fallback: null,
          attempted: true, launched: null, lkgEntry: opened.lkgEntry, lkgPackage: opened.lkgPackage,
          cutoverDeclined: true }, firstCutover.lc);
      }
      // A background that appeared while the LKG launch failed is still a
      // safe place to stay when declining; it is never stopped here.
      const settledState = await this._cutoverState(lc);
      if (settledState.current && isSameOrNewerDaemon(settledState.current)) {
        return attachCurrent(settledState.current, lc);
      }
      if (settledState.current && isPriorDaemon(settledState.current.version)) {
        return finish({ daemon: settledState.current,
          refusal: firstCutover.result ? firstCutover.result.refusal : null,
          refusalCode: firstCutover.result ? firstCutover.code : null, fallback: null,
          attempted: true, launched: null, candidate: activeCandidate, cutoverDeclined: true }, lc);
      }
      // Declined with nothing safe to stay on: do not quit silently and
      // do not loop an OK modal. The normal typed failure surfaces with
      // recovery options; the staged update is kept for a later retry.
      throw Object.assign(firstCutover.error || new ConnectionError(
        firstCutover.result ? firstCutover.result.refusal : this.t('cutover.abort.declined'),
        { code: firstCutover.code }),
        withDiag({ candidate: activeCandidate, attempted: true }, preflight));
    }

    // Yes: revalidate floor/endpoint after consent. Consent binds only to
    // the daemon named by the original refusal, or to an explicitly
    // reopened 0.55.x LKG owner — never to a replacement 0.55.x process
    // that appeared in between.
    const afterConsent = await this._cutoverState(lc);
    if (afterConsent.current && isSameOrNewerDaemon(afterConsent.current)) {
      return attachCurrent(afterConsent.current, lc);
    }
    let expectedDaemon = null;
    if (firstCutover.result) {
      expectedDaemon = firstCutover.result.daemon;
      if (!afterConsent.current || !sameDaemon(afterConsent.current, expectedDaemon)) {
        this.log('cutover owner changed after consent; delegating to the locked helper check');
        if (afterConsent.current) return escalateAndLaunch(null);
        return launchFlagged(null);
      }
      this.log('cutover owner revalidated (same=true)');
    } else {
      if (afterConsent.current) return escalateAndLaunch(null);
      // Hung predecessor with no active response: it may still hold the
      // starter lock, so a direct flagged launch would be doomed like
      // the unflagged one. Route promptly to the vetted helper, which
      // serializes on a separate recovery lock and, only after bounded
      // waits prove the lock still busy and the crossing still holds,
      // discharges the stable verified daemon-start holder(s) before
      // reacquiring the starter lock, rechecking, force-stopping to
      // verified zero, and only then launching flagged — all on this
      // one consent.
      if (firstCutover.hung) return escalateAndLaunch(null);
      // No active daemon (force-crashed/stopped predecessor): the one
      // consent already given is the whole gate — launch the staged
      // candidate flagged exactly once, with no LKG-reopen prerequisite
      // and no stop attempt. Go revalidates under the floor and handles
      // dead-holder records itself.
      return launchFlagged(null);
    }

    const outcome = await this.fullStop({ daemon: expectedDaemon, lifecycle: lc, callerVersion: candidateVersionText(activeCandidate) });
    if (!outcome || outcome.kind !== 'stopped' || outcome.exited !== true) {
      // Graceful HTTP and the verified targeted stop did not finish
      // (hung, failed, or missing proof — the legacy PowerShell/hash
      // proof is never the sole gate): automatically fall back to the
      // vetted helper under the same single consent, then launch.
      this.log(`cutover graceful stop incomplete (kind=${safeFullStopKind(outcome)})`);
      return escalateAndLaunch(outcome && outcome.cutoverOwnerProof ? outcome.cutoverOwnerProof : null);
    }

    // Confirmed stopped + exited: attach only a same-or-newer winner.
    // Any other successor delegates to the locked helper check (it
    // re-proves the crossing under the lock and refuses same-minor);
    // with no successor the flagged launch runs and Go's locked
    // startup handles dead records and quarantine remediation.
    const afterStop = await this._cutoverState(lc);
    if (afterStop.current && isSameOrNewerDaemon(afterStop.current)) {
      return attachCurrent(afterStop.current, lc);
    }
    if (afterStop.current) return escalateAndLaunch(outcome.cutoverOwnerProof || null);
    return launchFlagged(outcome.cutoverOwnerProof || null);
  }

  return { cutoverFlow };
}

module.exports = { createCutover, ...createCutover() };
