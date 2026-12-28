'use strict';
// What happens to portable updates after the app was replaced: confirms a
// healthy start, reports failed and interrupted updates, and removes what they
// leave behind. portable-handoff.cjs lists the files; this module adds
// records/healthy.json (type 5, the attempt's binding), which also tells
// recover.cmd that the backup may be gone.
//
// Only files the attempt itself lists are deleted, only after its exact helper
// has ended. A work directory holding previous/, even an empty one, stays whole
// unless healthy.json exists and every record that identifies it is there and
// agrees. Anything unknown, malformed, contradictory or bound to another
// install stays as it is.
const nodeFs = require('node:fs');
const path = require('node:path');
const { WINDOWS_EXE } = require('./identity.cjs');
const { WORK_PREFIX, NONCE, attemptPaths, binding } = require('./portable-contract.cjs');
const { parseOwnership } = require('./portable-ownership.cjs');
const { realClock, until, validIdentity, pidGone, probeProcess } = require('./portable-process.cjs');
const { parseSemver } = require('./update-feed.cjs');

const FIELDS = Object.keys(binding({}));
const MAX_BYTES = 40 * 1024 * 1024; // two lists of owned files
// A helper normally ends about two seconds after it starts the new version.
const HELPER_MS = 60_000;
// Each costs one PowerShell process, only for a process id that is still taken.
const MAX_PROBES = 4;

// In deletion order: what identifies an attempt goes last.
const WORK_FILES = ['recover.cmd', 'swap.ps1', 'ready.json', 'cancel.json.tmp', 'commit.json.tmp', 'cancel.json',
  'commit.json', 'helper.json', 'plan.json', 'attempt.json'];
const HEALTHY_TEMP = 'healthy.json.tmp';
const RECORD_FILES = ['failure.json', 'launched.json', HEALTHY_TEMP, 'healthy.json', 'helper.log', 'attempt.json.tmp'];
const WORK_TEMP = /^(?:helper|ready)\.json\.\d{1,10}\.tmp$/;
const RECORD_TEMP = /^(?:launched|failure)\.json\.\d{1,10}\.tmp$/;

const missing = error => error?.code === 'ENOENT';
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
const isObject = value => !!value && typeof value === 'object' && !Array.isArray(value);
const hasKeys = (value, keys) => isObject(value) && same(Object.keys(value).sort(), [...keys].sort());

function parentsOf(files) {
  const dirs = new Set();
  for (const file of files) {
    for (let at = file.lastIndexOf('/'); at > 0 && !dirs.has(file.slice(0, at)); at = file.lastIndexOf('/', at - 1)) dirs.add(file.slice(0, at));
  }
  return dirs;
}

// Call once per start of a Windows portable install, before the daemon
// connects. Returns at once; nothing here throws or rejects.
//   version     the running version, spelled as installPortable's `outgoing`
//   nonce       the BOOT_NONCE this process was started with, if any
//   onIncident  ({ reason, nonce, outgoing, incoming, work, backup, log })
//               reason  'failed': the previous version was put back;
//                       'interrupted': it was not, or nobody knows
//               work    the kept folder holding recover.cmd, or null
//               backup  the previous version's folder in it, or null
//               log     the helper's log; recovery steps are at its top
//               At most once per attempt and start. There is nothing to
//               acknowledge: it repeats on each start until the outgoing
//               version no longer runs, or while files wait to be recovered.
// Returns { started, healthy, stop }:
//   started     promise: the attempts found at startup are dealt with
//   healthy()   call when the daemon is connected AND the main window is
//               ready; returns a promise that need not be awaited
//   stop()      synchronous; an unfinished cleanup continues at the next start
function startPortableMaintenance({ execPath, userData, version, nonce, onIncident = () => {}, log = () => {},
  platform = process.platform, env = process.env, fs = nodeFs, spawn, processKill, clock = realClock }) {
  const fsp = fs.promises;
  const p = execPath.includes('\\') ? path.win32 : path;
  const reported = new Set(), noted = new Set(), queues = new Map();
  let target = null, stopped = false, confirmed = false, probes = 0, others = Promise.resolve();

  const report = message => { try { log(`Portable update: ${message}`); } catch {} };
  const note = (id, message) => { if (!noted.has(id + message)) { noted.add(id + message); report(`${id}: ${message}`); } };

  // --- reading an attempt; every doubt throws, which leaves it untouched ---

  // The names in a real directory, or null when it does not exist.
  async function list(dir) {
    try {
      if (!(await fsp.lstat(dir)).isDirectory()) throw new Error(`not a directory: ${dir}`);
      return new Set(await fsp.readdir(dir));
    } catch (error) {
      if (missing(error)) return null;
      throw error;
    }
  }

  async function load(dir, names, name) {
    if (!names?.has(name)) return null;
    const file = p.join(dir, name), stat = await fsp.lstat(file);
    if (!stat.isFile() || stat.size > MAX_BYTES) throw new Error(`not a record: ${name}`);
    const text = await fsp.readFile(file, 'utf8');
    return { text, value: JSON.parse(text) };
  }

  async function inspect(id) {
    const paths = attemptPaths(target, userData, id);
    const refuse = problem => { throw new Error(problem); };
    const work = await list(paths.work), records = await list(paths.records);
    if (!work && !records) return null;
    // All that a finished cleanup can leave behind.
    if (!work && !records.size) { await fsp.rmdir(paths.records); return null; }
    const inWork = name => load(paths.work, work, name), inRecords = name => load(paths.records, records, name);

    const recorded = await inRecords('attempt.json');
    const draft = await inRecords('attempt.json.tmp');
    if (recorded && draft && recorded.text !== draft.text) refuse('its two records differ');
    const copy = await inWork('attempt.json'), plan = await inWork('plan.json'), helper = await inWork('helper.json');
    const record = recorded || draft;
    if (record && copy && record.text !== copy.text) refuse('its two records differ');
    // An emptied work directory is a cleanup that could not finish.
    if (recorded && work?.size && !copy) refuse('its work record is missing');

    // An app that ended early left a plan and a helper but no attempt.
    let attempt = (record || copy)?.value;
    if (attempt) {
      if (!hasKeys(attempt, [...FIELDS, 'state', 'oldFiles', 'newFiles']) || attempt.state !== 'pending') refuse('unknown attempt record');
    } else if (isObject(plan?.value) && isObject(helper?.value)) {
      attempt = { ...plan.value, pid: helper.value.pid, created: helper.value.created };
    } else refuse('nothing identifies its helper');
    const bound = binding(attempt);
    if (bound.nonce !== id || bound.target !== target || bound.work !== paths.work) refuse('it belongs to another install');
    if (!validIdentity(bound) || !parseSemver(bound.outgoing) || !parseSemver(bound.incoming)) refuse('invalid attempt record');
    const [oldFiles, newFiles] = [attempt.oldFiles, attempt.newFiles].map(files => parseOwnership(JSON.stringify({ version: 1, files })));

    if (plan) {
      const { value } = plan;
      const expected = { ...bound, version: 1, records: paths.records, exe: WINDOWS_EXE, oldFiles, newFiles };
      delete expected.pid;
      delete expected.created;
      if (!isObject(value) || Object.keys(expected).some(key => !same(value[key], expected[key]))) refuse('its plan differs');
    }
    const check = (found, name, extra = [], expected = bound) => {
      if (!found) return false;
      const keys = Object.keys(expected);
      if (!hasKeys(found.value, [...keys, ...extra]) || keys.some(key => found.value[key] !== expected[key])) refuse(`${name} differs`);
      return true;
    };
    check(helper, 'helper.json', [], { nonce: id, pid: bound.pid, created: bound.created });
    const cancelled = check(await inWork('cancel.json'), 'cancel.json', [], { nonce: id });
    const committed = check(await inWork('commit.json'), 'commit.json');
    check(await inWork('ready.json'), 'ready.json', ['holders', 'problem']);
    const failure = await inRecords('failure.json');
    if (check(failure, 'failure.json', ['reason']) && failure.value.reason !== 'failed') refuse('unknown failure reason');
    const previous = !!work?.has('previous');
    return {
      id, paths, bound, oldFiles, newFiles, work: !!work, recorded: !!recorded, failure: !!failure, committed, previous,
      // The journal is not asked for: a cleanup deletes it first, and must be
      // able to continue without it. These records go only after the backup.
      proven: previous && !!copy && !!plan && !!helper && committed && !cancelled &&
        (await fsp.lstat(paths.backup)).isDirectory(),
      launched: check(await inRecords('launched.json'), 'launched.json'),
      healthy: check(await inRecords('healthy.json'), 'healthy.json'),
      // The helper creates these before it moves the first file.
      moved: !!work && (work.has('journal.jsonl') || previous),
    };
  }

  // --- deleting ---

  // Directory listings report every reparse point as a link. A cloud
  // placeholder is an ordinary file; a junction or mounted volume is not.
  async function kindOf(entry, file, parent) {
    if (entry.isFile()) return 'file';
    if (entry.isDirectory()) return 'dir';
    const stat = await fsp.lstat(file);
    if (stat.isFile()) return 'file';
    return stat.isDirectory() && (await fsp.stat(file)).dev === (await fsp.stat(parent)).dev ? 'dir' : 'other';
  }

  // Deletes the listed files and then the listed directories that are empty.
  // True when nothing is left.
  async function prune(dir, files, dirs, prefix = '') {
    let entries;
    try {
      if (!prefix && !(await fsp.lstat(dir)).isDirectory()) return false;
      entries = await fsp.readdir(dir, { withFileTypes: true });
    } catch (error) {
      if (missing(error)) return true;
      throw error;
    }
    let empty = true;
    for (const entry of entries) {
      if (stopped) return false;
      const rel = prefix + entry.name, file = p.join(dir, entry.name);
      const kind = await kindOf(entry, file, dir);
      if (kind === 'dir' && dirs.has(rel)) empty = await prune(file, files, dirs, `${rel}/`) && empty;
      else if (kind === 'file' && files.has(rel)) await fsp.unlink(file).catch(error => { if (!missing(error)) empty = false; });
      else empty = false;
    }
    if (empty) await fsp.rmdir(dir);
    return empty;
  }

  // Deletes the known files of one flat directory, unless it holds others.
  async function clear(dir, order, temp) {
    const names = await list(dir);
    if (!names) return true;
    const temps = [...names].filter(name => temp.test(name));
    if ([...names].some(name => !order.includes(name) && !temp.test(name))) return false;
    for (const name of [...temps, ...order]) {
      if (stopped) return false;
      if (names.has(name)) await fsp.unlink(p.join(dir, name));
    }
    await fsp.rmdir(dir);
    return true;
  }

  // True when the work directory is gone. All of it stays while it holds a
  // backup that may still be needed.
  async function removeWork(a) {
    if (!a.work) return true;
    if (a.previous && !(a.recorded && a.launched && a.healthy && !a.failure && a.proven)) {
      note(a.id, `kept ${a.paths.work}, which has a folder for ${a.bound.outgoing}; recovery steps are in ${a.paths.log}`);
      return false;
    }
    // Windows refuses this while the helper or recover.cmd has it open.
    try { await fsp.unlink(p.join(a.paths.work, 'journal.jsonl')); } catch (error) { if (!missing(error)) throw error; }
    const staged = a.newFiles.map(file => `Werkschaft/${file}`);
    const cleared = [
      await prune(p.dirname(a.paths.staged), new Set(staged), parentsOf(staged)),
      !a.previous || await prune(a.paths.backup, new Set(a.oldFiles), parentsOf(a.oldFiles)),
    ].every(Boolean) && await clear(a.paths.work, WORK_FILES, WORK_TEMP);
    if (!cleared && !stopped) note(a.id, `some files stay in ${a.paths.work}`);
    return cleared;
  }

  // Ends the attempt in one step: from here on it can never look like an
  // interrupted or failed update again, however little of it is deleted.
  async function discard(a) {
    if (!a.recorded) return;
    const file = p.join(a.paths.records, 'attempt.json');
    await fsp.rename(file, `${file}.tmp`);
    a.recorded = false;
  }

  // Only once the work directory is gone: recover.cmd needs these files, and
  // the recovery steps are in helper.log.
  async function removeRecords(a) {
    await discard(a);
    const foreign = await tempState(a) === 'foreign';
    const cleared = await clear(a.paths.records, RECORD_FILES.filter(name => !foreign || name !== HEALTHY_TEMP), RECORD_TEMP);
    if (!cleared && !stopped) note(a.id, `some files stay in ${a.paths.records}`);
  }

  // 'own' is what a confirm() that was cut short left behind: a plain file
  // holding the beginning of exactly what it writes.
  async function tempState(a) {
    const file = p.join(a.paths.records, HEALTHY_TEMP), text = Buffer.from(JSON.stringify(a.bound));
    try {
      const stat = await fsp.lstat(file);
      if (!stat.isFile() || stat.size > text.length) return 'foreign';
      const found = await fsp.readFile(file);
      return text.subarray(0, found.length).equals(found) ? 'own' : 'foreign';
    } catch (error) {
      if (missing(error)) return 'absent';
      throw error;
    }
  }

  // --- deciding ---

  function incident(a, reason, kept) {
    if (reported.has(a.id)) return;
    reported.add(a.id);
    const { nonce: attempt, outgoing, incoming } = a.bound;
    report(`${a.id}: ${outgoing} to ${incoming} ${reason}; ${kept ? `kept ${a.paths.work}; ` : ''}see ${a.paths.log}`);
    try {
      onIncident({ reason, nonce: attempt, outgoing, incoming, work: kept ? a.paths.work : null,
        backup: kept && a.previous ? a.paths.backup : null, log: a.paths.log });
    } catch (error) { report(`reporting ${a.id} failed: ${error.message}`); }
  }

  async function helperGone(bound) {
    if (await until(clock, HELPER_MS, () => stopped || pidGone(bound.pid, processKill))) return true;
    if (probes >= MAX_PROBES) return false;
    probes++;
    return await probeProcess(bound, { env, spawn, processKill, clock }) === 'gone';
  }

  async function confirm(a) {
    const temp = p.join(a.paths.records, HEALTHY_TEMP), found = await tempState(a);
    // Looked at first, because on Windows even an exclusive create goes through
    // a link whose target does not exist.
    if (found === 'foreign') throw new Error(`cannot confirm it: ${temp} is not its own`);
    if (found === 'own') await fsp.unlink(temp);
    const handle = await fsp.open(temp, 'wx');
    try { await handle.writeFile(JSON.stringify(a.bound), 'utf8'); await handle.sync(); } finally { await handle.close(); }
    await fsp.rename(temp, p.join(a.paths.records, 'healthy.json'));
    a.healthy = true;
    note(a.id, `${a.bound.incoming} started normally`);
  }

  // Reads one attempt and does all that can be done about it now. Resolves to
  // its helper's identity when that has to end first, else to nothing.
  async function step(id, gone) {
    if (stopped) return;
    const a = await inspect(id);
    if (!a || stopped) return;
    const outgoingRuns = a.bound.outgoing === version;
    // The helper starts the previous version last, so this can be told now.
    if (a.recorded && a.failure && outgoingRuns) incident(a, 'failed', a.previous);

    if (a.recorded && a.launched && !a.failure && !a.healthy && a.work) {
      // Not written before launched.json: until then the helper may still
      // roll back, and recover.cmd must keep working if that fails.
      if (!confirmed || id !== nonce || a.bound.incoming !== version) {
        return note(id, `${a.bound.outgoing} is kept in ${a.paths.backup} until ${a.bound.incoming} has started normally; recovery steps are in ${a.paths.log}`);
      }
      await confirm(a);
    }
    if (!gone) return a.bound;

    if (!a.recorded) {
      // With failure.json it is a discarded failure, not a lost record.
      if (a.work && !a.failure && (a.committed || a.moved)) return note(id, `kept ${a.paths.work}: its record is missing`);
      if (await removeWork(a)) await removeRecords(a);
    } else if (a.failure) {
      // First, so that nothing kept or in use can bring the notice back.
      if (!outgoingRuns) await discard(a);
      if (await removeWork(a) && !outgoingRuns) await removeRecords(a);
    } else if (a.launched) {
      if (await removeWork(a)) await removeRecords(a);
    } else if (a.moved) {
      incident(a, 'interrupted', true);
    } else {
      // It ended before the first move, so there is nothing to recover.
      if (outgoingRuns) incident(a, 'interrupted', false);
      if (await removeWork(a) && !outgoingRuns) await removeRecords(a);
    }
  }

  // An attempt's records can be large, so attempts are read and cleaned one
  // after another. Only the one that started this process never waits for them.
  function inTurn(id, run) {
    if (id === nonce) return run();
    const result = others.then(run);
    others = result.catch(() => {});
    return result;
  }

  async function settle(id) {
    for (let gone = false; !stopped;) {
      const helper = await inTurn(id, () => step(id, gone));
      if (!helper) return;
      // Waits outside its turn; the next step reads what the helper wrote last.
      gone = await helperGone(helper);
      if (!gone) return note(id, 'its helper may still be running');
    }
  }

  // One attempt is handled by one run at a time.
  function enqueue(id) {
    const next = (queues.get(id) || Promise.resolve()).then(() => settle(id))
      .catch(error => { note(id, `skipped: ${error.message}`); });
    queues.set(id, next);
    return next;
  }

  // The attempts to look at. Leaves target unset when nothing may be touched.
  async function locate() {
    if (platform !== 'win32' || p.basename(execPath).toLowerCase() !== WINDOWS_EXE) return [];
    if (!parseSemver(version)) throw new Error('the running version is invalid');
    const real = await fsp.realpath(p.dirname(execPath)); // as preflightPortable
    const found = [...await list(p.join(userData, 'portable-updates')) || []];
    try {
      for (const name of await fsp.readdir(p.dirname(real))) {
        if (name.startsWith(WORK_PREFIX)) found.push(name.slice(WORK_PREFIX.length));
      }
    } catch (error) { report(`cannot list ${p.dirname(real)}: ${error.message}`); }
    target = real;
    return [...new Set(found)].filter(name => NONCE.test(name));
  }

  const located = locate().catch(error => { report(`maintenance is off: ${error.message}`); return []; });
  const started = located.then(async found => { await Promise.all(found.map(enqueue)); });
  return {
    started,
    healthy() {
      if (confirmed || stopped) return located.then(() => queues.get(nonce));
      confirmed = true;
      // Must not wait for `started`: another attempt's helper can take a while.
      return located.then(() => (target && NONCE.test(nonce ?? '') ? enqueue(nonce) : undefined));
    },
    stop() { stopped = true; },
  };
}

module.exports = { startPortableMaintenance };
