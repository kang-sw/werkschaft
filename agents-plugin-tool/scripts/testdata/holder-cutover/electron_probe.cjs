'use strict';
// Exercise the real frozen v0.55.11 Electron daemon-connect/LKG modules
// against an isolated dashboard directory and stage index.
const fs = require('node:fs');
const path = require('node:path');

const [electronDir, dashboardDir, workDir, scenario] = process.argv.slice(2);
if (!electronDir || !dashboardDir || !workDir || !scenario) {
  console.error('usage: electron_probe.cjs <electron dir> <dashboard dir> <work dir> <scenario>');
  process.exit(2);
}
const connect = require(path.join(electronDir, 'daemon-connect.cjs'));
const lkg = require(path.join(electronDir, 'lkg.cjs'));
const diagnostics = require(path.join(electronDir, 'diagnostics.cjs'));
const SHA = 'b'.repeat(64);
const STAGE = 'daemon-Old05511';

function makeLifecycle(selectedVersion, candidateFails) {
  const stages = path.join(workDir, 'daemon-stages');
  const events = [];
  const logs = [];
  const daemon = { version: '0.55.11', id: 'old-daemon' };
  const lc = {
    log(message) { logs.push(message); },
    async discover() { events.push('discover'); return null; },
    async pythonAvailable() { events.push('python'); return true; },
    async select() { events.push('select'); return { version: [0, 55, 11], versionText: selectedVersion, source: 'bundled' }; },
    async bundledVersion() { return selectedVersion; },
    async stage(candidate) { events.push('stage'); return { candidate, name: 'daemon-New05511' }; },
    async discard() { events.push('discard'); },
    async stillHealthy() { return false; },
    stageRef(staged) { return { name: staged.name, version: staged.candidate.versionText, binarySha256: SHA }; },
    async launch() {
      events.push('launch');
      return { spawned: true, started: false, exitCode: 1, stderr: Buffer.from('frozen old StartDaemon refused by 0.56 minor floor\n') };
    },
    async settle() {
      events.push('settle');
      if (!candidateFails && events.filter(e => e === 'settle').length >= 2) return daemon;
      return null;
    },
    async became() { return false; },
    async record() { events.push('record'); },
    async floor() { return lkg.Floor.read(dashboardDir); },
    async recorded() { return lkg.load(stages); },
    async reopen(entry) {
      events.push('reopen');
      return { stageName: entry.stage, version: entry.version };
    },
    async launchKept(pkg) {
      events.push('launchKept');
      return { spawned: true, started: true, exitCode: 0, stderr: Buffer.alloc(0) };
    },
    async collect() { events.push('collect'); },
    diagnostics(reason) { return diagnostics.createDiagnostics(reason, { home: workDir, platform: process.platform }); },
    events,
    logs,
    stages,
  };
  return lc;
}

(async () => {
  const stages = path.join(workDir, 'daemon-stages');
  fs.mkdirSync(stages, { recursive: true });
  const recorded = lkg.record(stages, {
    stage: STAGE, version: '0.55.11', binary_sha256: SHA, verified_at: 1700000000,
  });
  if (!recorded) throw new Error('failed to record LKG stage');
  const opts = { diagnostics: { home: workDir, platform: process.platform } };
  const result = { scenario, dashboard_dir: dashboardDir };
  if (scenario === 'positive-control') {
    const lc = makeLifecycle('0.55.11', false);
    const answer = await connect.connectWith(lc, 'connect', opts);
    if (!answer || !answer.lkgEntry || answer.lkgEntry.stage !== STAGE) {
      throw new Error('positive control did not launch the recorded LKG stage: ' + JSON.stringify(answer));
    }
    if (!answer.fallback || answer.fallback.lkg !== 'running') {
      throw new Error('positive control fallback did not run: ' + JSON.stringify(answer));
    }
    if (!lc.events.includes('reopen') || !lc.events.includes('launchKept')) {
      throw new Error('positive control did not reopen/launch the old stage: ' + JSON.stringify(lc.events));
    }
    result.attempted = true;
    result.lkg = answer.fallback.lkg;
  } else {
    const lc = makeLifecycle('0.55.11', true);
    let failure = null;
    try {
      await connect.connectWith(lc, 'connect', opts);
    } catch (error) {
      failure = error;
    }
    if (!failure) throw new Error('frozen Electron daemon-connect admitted the old candidate/fallback');
    const d = failure.diagnostics || {};
    if (d.lkg !== 'blocked' || d.floorBlocked !== true) {
      throw new Error('frozen Electron fallback was not floor-blocked: ' + JSON.stringify(d));
    }
    if (d.lkgVersion !== '0.55.11') {
      throw new Error('frozen Electron fallback diagnostics lost old version: ' + JSON.stringify(d));
    }
    if (lc.events.includes('reopen') || lc.events.includes('launchKept')) {
      throw new Error('frozen Electron attempted old LKG takeover: ' + JSON.stringify(lc.events));
    }
    if (scenario === 'malformed' || scenario === 'unreadable') {
      if (d.minorFloor !== 'unreadable') {
        throw new Error('malformed/unreadable floor was not unreadable: ' + JSON.stringify(d));
      }
    } else if (d.minorFloor !== '0.56') {
      throw new Error('expected 0.56 floor label, got ' + JSON.stringify(d));
    }
    result.refusal = failure.code;
    result.diagnostics = d;
  }
  console.log(JSON.stringify(result));
})().catch(error => {
  console.error(error && error.stack ? error.stack : String(error));
  process.exit(1);
});
