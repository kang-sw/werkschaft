'use strict';

// One line protocol, compatible with old starters that emit JSON and exit.
// Identity ownership ends before Ensure work; readiness ends caller pipe use.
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
    let pending = '', stdoutDone = !child.stdout, stderrDone = !child.stderr, drain = null, exitCode = null;
    let unavailableReason = null;
    let starterEvidence = null;
    const cleanup = () => {
      timers.clearTimeout(timer);
      if (drain !== null) timers.clearTimeout(drain);
      releasePublisher();
      child.removeListener('exit', onExit);
      if (child.stdout) {
        child.stdout.removeListener('data', onData);
        for (const name of ['end', 'close', 'error']) child.stdout.removeListener(name, onStdoutDone);
        child.stdout.destroy();
      }
      if (child.stderr) {
        child.stderr.removeListener('data', onStderr);
        for (const name of ['end', 'close', 'error']) child.stderr.removeListener(name, onStderrDone);
        child.stderr.destroy();
      }
      if (child.stdin && child.stdin.destroy) child.stdin.destroy();
      if (child.unref) child.unref();
    };
    const finish = (started, code) => {
      if (done) return;
      done = true; cleanup();
      const result = { spawned: true, started: started && wrote && !killed, exitCode: code, stderr: stderr.value() };
      if (starterEvidence) result.starterEvidence = starterEvidence;
      // A typed cutover refusal is meaningful only on an unavailable result.
      if (unavailableReason) result.reason = unavailableReason;
      resolve(result);
    };
    const fail = message => {
      stderr.push(message + '\n');
      killed = true;
      try { child.kill(); } catch {}
      finish(false, null);
    };
    const timer = timers.setTimeout(() => fail('Daemon starter launch deadline exceeded'), Math.max(0, timeoutMs));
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
      if (msg.outcome === 'started') starterEvidence = { outcome: msg.outcome, pid: msg.pid, port: msg.port, version: msg.version };
      if (msg.outcome === 'unavailable' && typeof msg.reason === 'string' && msg.reason) unavailableReason = msg.reason;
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
module.exports = { runStarter };
