'use strict';

// One line protocol, compatible with old starters that emit JSON and exit.
// Identity ownership ends before Ensure work; readiness ends caller pipe use.
//
// Deadline phases mirror the Go successor wait budget
// (internal/wsdashboard/ensure.go): the caller's timeoutMs bounds the
// initial window, the first `cutover` progress stage arms a distinct
// CUTOVER_PHASE_MS (Go's CutoverPhaseWait = SuccessorLockWait = 180s)
// stop/reconcile window, and the first `cutover-recovered` stage arms a
// distinct readiness window (Go's DefaultStartWait = 180s + 15s). Each
// transition arms exactly once, so repeated progress never extends a
// deadline. Go emits cutover stages with seq=0/total=0 (no canonical
// stage number); seq/total are never treated as malformed here — the
// stage name alone drives phasing, and the object is forwarded verbatim.
const CUTOVER_PHASE_MS = 180 * 1000;
const CUTOVER_RECOVERED_PHASE_MS = 195 * 1000;
// Closed-set sanitizers for the additive T0 starter diagnostics
// (sub_reason/survivors/quarantine_path/floor): hostile or unknown values
// drop here and never reach connect results, errors or logs raw.
const { sanitizeDiagnostics } = require('./daemon-recover.cjs');
function runStarter({ spawn, binary, args, cwd, env, input, timers, onSpawned = () => {}, onProgress = null,
  timeoutMs, expectedHash, releasePublisher = () => {}, emptyLaunch, tailCollector, drainMs }) {
  return new Promise(resolve => {
    let child;
    try { child = spawn(binary, args, { cwd, env, stdio: ['pipe', 'pipe', 'pipe'], windowsHide: true, detached: true }); }
    catch { releasePublisher(); resolve(emptyLaunch()); return; }
    if (!child || child.pid == null) {
      if (child) child.once('error', () => {});
      releasePublisher(); resolve(emptyLaunch()); return;
    }
    onSpawned();
    const stderr = tailCollector();
    const drainTimeout = typeof drainMs === 'number' ? drainMs : 500;
    let done = false, killed = false, wrote = true, exited = false, identity = false;
    let timer = null, sawCutover = false, sawCutoverRecovered = false, progressing = false, deferredProgressing = false;
    let pending = '', stdoutDone = !child.stdout, stderrDone = !child.stderr, drain = null, exitCode = null;
    let unavailableReason = null;
    let unavailableDiagnostics = null;
    let successDiagnostics = null;
    let starterEvidence = null;
    const cleanup = () => {
      timers.clearTimeout(timer);
      if (drain !== null) timers.clearTimeout(drain);
      releasePublisher();
      child.removeListener('exit', onExit);
      if (child.stdout) {
        child.stdout.removeListener('data', onData);
        for (const name of ['end', 'close', 'error']) child.stdout.removeListener(name, onStdoutDone);
        // A deferred progressing daemon keeps serving after we stop
        // waiting: detach from its pipes without destroying them, so
        // its own output writer is not torn down underneath it.
        if (!deferredProgressing && child.stdout.destroy) child.stdout.destroy();
        else if (child.stdout.unref) child.stdout.unref();
      }
      if (child.stderr) {
        child.stderr.removeListener('data', onStderr);
        for (const name of ['end', 'close', 'error']) child.stderr.removeListener(name, onStderrDone);
        if (!deferredProgressing && child.stderr.destroy) child.stderr.destroy();
        else if (child.stderr.unref) child.stderr.unref();
      }
      if (child.stdin && child.stdin.destroy) child.stdin.destroy();
      if (child.unref) child.unref();
    };
    const finish = (started, code) => {
      if (done) return;
      done = true; cleanup();
      const result = { spawned: true, started: started && wrote && !killed, exitCode: code, stderr: stderr.value() };
      if (deferredProgressing) result.progressing = true;
      if (starterEvidence) result.starterEvidence = starterEvidence;
      // A typed cutover refusal is meaningful only on an unavailable result.
      if (unavailableReason) result.reason = unavailableReason;
      if (unavailableDiagnostics) Object.assign(result, unavailableDiagnostics);
      // A successful start that remediated quarantine keeps its sanitized
      // quarantine_path on the launch result (diagnostics only; the path
      // text is never logged raw by the starter seam).
      if (successDiagnostics) Object.assign(result, successDiagnostics);
      resolve(result);
    };
    const fail = message => {
      stderr.push(message + '\n');
      killed = true;
      try { child.kill(); } catch {}
      finish(false, null);
    };
    const onDeadline = () => {
      // A post-floor daemon that reported cutover progress is still
      // progressing in this process (WS_MCP_DAEMON_START_SERVE=1): even
      // after Go's own observer budget expires, killing the starter
      // would kill the daemon mid-boot. Defer without killing — the
      // caller settles/discovers the daemon it goes on to publish.
      // A starter with no cutover progress is bounded-waited as before
      // and killed at the deadline (competitors and other failures
      // still finish through their outcome/exit paths above).
      if (progressing && !exited) {
        deferredProgressing = true;
        stderr.push('Daemon starter launch deadline exceeded while startup was progressing; leaving the daemon to finish starting\n');
        finish(false, null);
        return;
      }
      fail('Daemon starter launch deadline exceeded');
    };
    const armTimer = ms => {
      if (timer !== null) timers.clearTimeout(timer);
      timer = timers.setTimeout(onDeadline, Math.max(0, ms));
    };
    armTimer(timeoutMs);
    const onStderr = chunk => stderr.push(chunk);
    const streamsSettled = () => stdoutDone && stderrDone;
    const maybeFinish = () => { if (!done && exited && streamsSettled()) finish(exitCode === 0, exitCode); };
    function handleLine(line) {
      if (line.startsWith('WS_EXECUTABLE_IDENTITY ')) {
        if (!expectedHash || identity || line !== 'WS_EXECUTABLE_IDENTITY ' + expectedHash) {
          fail('Unexpected executable identity line'); return;
        }
        identity = true;
        releasePublisher();
        return;
      }
      let msg;
      try { msg = JSON.parse(line); } catch { return; }
      if (msg && typeof msg === 'object' && msg.startup_progress && typeof msg.startup_progress === 'object' && !('outcome' in msg)) {
        const stage = typeof msg.startup_progress.stage === 'string' ? msg.startup_progress.stage.trim() : '';
        if (stage === 'cutover' && !sawCutover) { sawCutover = true; progressing = true; armTimer(CUTOVER_PHASE_MS); }
        else if (stage === 'cutover-recovered' && !sawCutoverRecovered) { sawCutoverRecovered = true; progressing = true; armTimer(CUTOVER_RECOVERED_PHASE_MS); }
        else if (stage === 'cutover' || stage === 'cutover-recovered') progressing = true;
        if (typeof onProgress === 'function') {
          try { onProgress(msg.startup_progress); } catch {}
        }
        return;
      }
      if (!msg || !['running', 'started', 'replaced', 'unavailable'].includes(msg.outcome)) return;
      // Only a 'started' outcome is success evidence: it names the process
      // this starter created. A 'running' winner was started by someone
      // else, so it deliberately carries no evidence (and launch results
      // keep their legacy shape for every other outcome).
      if (msg.outcome === 'started') {
        starterEvidence = { outcome: msg.outcome, pid: msg.pid, port: msg.port, version: msg.version };
        // Success quarantine remediation: preserve the sanitized
        // quarantine_path into the evidence (and, via finish, the launch
        // result) instead of dropping it. Hostile/unknown fields drop in
        // sanitizeDiagnostics; invalid quarantine values never survive.
        const diagnostics = sanitizeDiagnostics(msg);
        if (diagnostics.quarantine_path) starterEvidence.quarantine_path = diagnostics.quarantine_path;
      }
      if (msg.outcome === 'unavailable' && typeof msg.reason === 'string' && msg.reason) {
        unavailableReason = msg.reason;
        const diagnostics = sanitizeDiagnostics(msg);
        unavailableDiagnostics = Object.keys(diagnostics).length ? diagnostics : null;
      } else if (msg.outcome !== 'unavailable') {
        const diagnostics = sanitizeDiagnostics(msg);
        if (diagnostics.quarantine_path) successDiagnostics = { quarantine_path: diagnostics.quarantine_path };
      }
      // Legacy binaries ignore expected-hash/serve env and emit no identity.
      // Their outcome is a safe terminal boundary for publisher ownership.
      const code = exited ? exitCode : (typeof child.exitCode === 'number' ? child.exitCode : null);
      finish(msg.outcome !== 'unavailable' && (code === null || code === 0), code);
    }
    const onStderrDone = () => {
      stderrDone = true;
      maybeFinish();
    };
    const onStdoutDone = () => {
      if (done) return;
      if (pending) {
        const line = pending.replace(/\r$/, '');
        pending = '';
        handleLine(line);
        if (done) return;
      }
      stdoutDone = true;
      maybeFinish();
    };
    const onExit = code => {
      exited = true;
      exitCode = typeof code === 'number' ? code : null;
      releasePublisher();
      timers.clearTimeout(timer);
      if (done) return;
      if (streamsSettled()) { finish(code === 0, exitCode); return; }
      // Exit can precede stdout delivery. Keep the pipes alive for a bounded
      // drain so an unavailable JSON line (and its reason) is not lost.
      if (drain === null) drain = timers.setTimeout(() => finish(exitCode === 0, exitCode), drainTimeout);
    };
    const onData = chunk => {
      pending += chunk.toString('utf8');
      for (;;) {
        const end = pending.indexOf('\n');
        if (end < 0) break;
        const line = pending.slice(0, end).replace(/\r$/, '');
        pending = pending.slice(end + 1);
        handleLine(line);
        if (done) return;
      }
      if (pending.length > 64 * 1024) fail('Daemon starter stdout line too long');
    };
    child.on('error', () => {});
    child.once('exit', onExit);
    if (child.stdout) {
      child.stdout.on('data', onData);
      for (const name of ['end', 'close', 'error']) child.stdout.once(name, onStdoutDone);
    }
    if (child.stderr) {
      child.stderr.on('data', onStderr);
      for (const name of ['end', 'close', 'error']) child.stderr.once(name, onStderrDone);
    }
    if (child.stdin) {
      child.stdin.on('error', () => { wrote = false; });
      try { child.stdin.end(input); } catch { wrote = false; }
    } else wrote = false;
  });
}
module.exports = { runStarter, CUTOVER_PHASE_MS, CUTOVER_RECOVERED_PHASE_MS };
