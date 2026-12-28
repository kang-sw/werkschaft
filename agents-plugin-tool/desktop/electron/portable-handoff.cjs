'use strict';
// Starts the Windows helper (portable-swap.ps1) for a verified, extracted
// update and agrees with it before the app quits. All files here are type 5:
// both processes read them, and they must outlive either one.
//
//   work/plan.json       everything the helper needs (this module)
//   work/helper.json     { nonce, pid, created } (bootstrap or helper)
//   work/attempt.json    { ...binding, state: 'pending', oldFiles, newFiles }
//   work/ready.json      { ...binding, holders: [{ pid, name }], problem }
//   work/cancel.json     { nonce }; the helper must never move anything
//   work/commit.json     { ...binding }; the app is about to quit
//   work/journal.jsonl   one line before each change to the install (helper)
//   records/attempt.json same bytes as work/attempt.json, only once committed
//   records/{launched,failure}.json, records/helper.log (helper)
const path = require('node:path');
const { BOOT_NONCE, attemptPaths, binding, PortableError } = require('./portable-contract.cjs');
const { WINDOWS_EXE } = require('./identity.cjs');
const { realClock, until, validIdentity, runPowerShell, pidGone, probeProcess } = require('./portable-process.cjs');

const WORK_ENV = 'WERKSCHAFT_PORTABLE_WORK';
const HELPER_SOURCE = path.join(__dirname, 'portable-swap.ps1');
const BOOTSTRAP_MS = 30_000;
const READY_MS = 60_000;
const GONE_MS = 15_000;
const LOCK_SECONDS = 10;
// The bootstrap's exit code for "Start-Process failed; no helper exists".
const NOT_STARTED = 3;

const loader = mode => `& ([ScriptBlock]::Create([IO.File]::ReadAllText([IO.Path]::Combine($env:${WORK_ENV}, 'swap.ps1')))) -Mode ${mode}`;

// Finds its folder through %~dp0, so no path is written in a code page that
// cmd.exe might read differently.
const RECOVER_CMD = ['@echo off', 'setlocal DisableDelayedExpansion', `set "${WORK_ENV}=%~dp0"`,
  '"%SystemRoot%\\System32\\WindowsPowerShell\\v1.0\\powershell.exe" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass ' +
    `-Command "${loader('Recover')}"`, 'pause', ''].join('\r\n');

async function writeDurable(fsp, file, text) {
  const handle = await fsp.open(file, 'wx');
  try { await handle.writeFile(text, 'utf8'); await handle.sync(); } finally { await handle.close(); }
}

// Resolves to { binding, plan, commit, cancel } when the helper is ready and
// nothing else holds an installed file. Otherwise throws a PortableError after
// making sure the helper can never apply this update.
//   commit()  synchronous, once, immediately before the app quits. If it
//             throws, stay open and await cancel().
//   cancel()  resolves to true when the attempt is removed; false when it was
//             committed, or when the helper may still exist and so was kept.
async function startHandoff({ nonce, target, userData, outgoing, incoming, oldFiles, newFiles, args, env, cwd, pid,
  waitSeconds, updaterPids, fs, spawn, processKill, clock = realClock }) {
  const fsp = fs.promises;
  const paths = attemptPaths(target, userData, nonce);
  const p = target.includes('\\') ? path.win32 : path;
  const inWork = name => p.join(paths.work, name);
  const recorded = p.join(paths.records, 'attempt.json');
  env = Object.fromEntries(Object.entries(env).filter(([name]) => name.toUpperCase() !== BOOT_NONCE));
  let mayRun = false, identity = null, bound = null, readyAt = 0, state = 'starting', cancelled = null;

  // Absent, still being renamed, or unreadable all mean "not yet".
  const read = async name => { try { return JSON.parse(await fsp.readFile(inWork(name), 'utf8')); } catch { return null; } };
  const readIdentity = async () => {
    const value = await read('helper.json');
    return value?.nonce === nonce && validIdentity(value) ? { pid: value.pid, created: value.created } : null;
  };

  function cancel() {
    if (state === 'committed') return Promise.resolve(false);
    state = 'cancelled';
    return cancelled ??= (async () => {
      if (mayRun) {
        // A helper that starts late finds this before it does anything. Without
        // it, a missing commit still keeps the helper from moving files.
        try {
          await writeDurable(fsp, inWork('cancel.json.tmp'), JSON.stringify({ nonce }));
          await fsp.rename(inWork('cancel.json.tmp'), inWork('cancel.json'));
        } catch {}
        identity ??= await until(clock, GONE_MS, readIdentity);
        if (!identity) return false;
        const gone = await until(clock, GONE_MS, () => pidGone(identity.pid, processKill)) ||
          await probeProcess(identity, { env, spawn, processKill, clock }) === 'gone';
        if (!gone) return false;
      }
      try {
        const remove = { recursive: true, force: true, maxRetries: 3 };
        await fsp.rm(paths.records, remove);
        // The records needed to recognize a leftover go last.
        await fsp.rm(p.join(paths.work, 'unpacked'), remove);
        await fsp.rm(paths.work, remove);
        return true;
      } catch { return false; }
    })();
  }

  function commit() {
    const refuse = (reason, problem) => { state = 'refused'; throw new PortableError(reason, { problem }); };
    if (state !== 'ready') throw new PortableError('handshake', { problem: `cannot commit when ${state}` });
    // Quitting now with no helper left would just close the app.
    if (clock.now() - readyAt > waitSeconds * 500) refuse('handshake', 'the helper is about to give up');
    if (pidGone(bound.pid, processKill)) refuse('handshake', 'the helper has exited');
    try {
      fs.renameSync(`${recorded}.tmp`, recorded);
      fs.renameSync(inWork('commit.json.tmp'), inWork('commit.json'));
    } catch (error) { refuse('failed', error.message); }
    state = 'committed';
  }

  try {
    const plan = { version: 1, nonce, target, outgoing, incoming, work: paths.work, records: paths.records, exe: WINDOWS_EXE,
      arguments: args, parent: pid, ignore: updaterPids(), lockSeconds: LOCK_SECONDS, waitSeconds, oldFiles, newFiles };
    await fsp.mkdir(paths.records, { recursive: true });
    await fsp.writeFile(paths.helper, await fsp.readFile(HELPER_SOURCE), { flag: 'wx' });
    await fsp.writeFile(inWork('recover.cmd'), RECOVER_CMD, { flag: 'wx' });
    await writeDurable(fsp, inWork('plan.json'), JSON.stringify(plan));

    // PowerShell started directly with detached, console-less handles has exited
    // without running its script. An attached one starts the real helper.
    mayRun = true;
    const boot = await runPowerShell(loader('Bootstrap'),
      { env: { ...env, [WORK_ENV]: paths.work }, cwd, limitMs: BOOTSTRAP_MS, spawn, clock });
    if (!boot.started || boot.code === NOT_STARTED) mayRun = false;
    if (boot.code !== 0) throw new PortableError('handshake', { problem: `helper launch: ${boot.stderr.trim() || `exit ${boot.code}`}` });
    identity = await readIdentity();
    if (!identity) throw new PortableError('handshake', { problem: 'the helper launch reported no process' });

    bound = binding({ ...plan, ...identity });
    const attempt = JSON.stringify({ ...bound, state: 'pending', oldFiles, newFiles });
    await writeDurable(fsp, inWork('attempt.json'), attempt);
    await writeDurable(fsp, `${recorded}.tmp`, attempt);
    await writeDurable(fsp, inWork('commit.json.tmp'), JSON.stringify(bound));

    const ready = await until(clock, READY_MS, async () => {
      const gone = pidGone(bound.pid, processKill);
      return await read('ready.json') || (gone && { problem: 'the helper exited' });
    });
    if (ready?.problem) throw new PortableError('handshake', { problem: ready.problem });
    if (!ready || !Array.isArray(ready.holders) || Object.keys(bound).some(key => ready[key] !== bound[key])) {
      throw new PortableError('handshake', { problem: ready ? 'the helper answered for another update' : 'the helper did not get ready' });
    }
    // Asked again: the app may have started or ended children since the plan.
    const own = new Set([pid, bound.pid, ...plan.ignore, ...updaterPids()]);
    const holder = ready.holders.find(entry => !own.has(entry.pid));
    if (holder) throw new PortableError('blocked', { name: holder.name, pid: holder.pid });
    readyAt = clock.now();
    state = 'ready';
    return { binding: bound, plan, commit, cancel };
  } catch (error) {
    const removed = await cancel();
    const failure = error instanceof PortableError ? error : new PortableError('failed', { problem: error.message });
    if (!removed) failure.details.kept = paths.work;
    throw failure;
  }
}

module.exports = { WORK_ENV, startHandoff };
