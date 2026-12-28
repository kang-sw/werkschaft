'use strict';
// The app inside the portable installs of ../portable-windows.test.cjs, run by
// the install's own werkschaft-desktop.exe, which there is a copy of node.exe.
//   run                  does what the test sends it, until told to quit
//   relaunch <config>    what the helper starts: portable maintenance, then one
//                        report. config: { userData, reports, healthy }
const fs = require('node:fs');
const path = require('node:path');
const { installPortable } = require('../../electron/update-portable.cjs');
const { startPortableMaintenance } = require('../../electron/portable-sweep.cjs');
const { realClock } = require('../../electron/portable-process.cjs');
const { BOOT_NONCE } = require('../../electron/portable-contract.cjs');

// --- a helper that is ready too late ---

const READY = 'Publish-Json $readyFile (New-Record @{ holders = @($holders';
// It has passed its last look for a cancellation and now waits for the test.
// The limit only keeps it from outliving a test run that was killed.
const BARRIER = `$gate = [IO.Path]::GetDirectoryName($target); $giveUp = [DateTime]::UtcNow.AddMinutes(10)
  [IO.File]::WriteAllText([IO.Path]::Combine($gate, 'helper-held'), '')
  while (-not [IO.File]::Exists([IO.Path]::Combine($gate, 'helper-release')) -and [DateTime]::UtcNow -lt $giveUp) { Start-Sleep -Milliseconds 50 }
  `;

function holdReady(script) {
  const parts = script.split(READY);
  if (parts.length !== 2) throw new Error('The helper no longer reports ready in the one expected place');
  return parts.join(BARRIER + READY);
}

// Only the helper's copy of its script and the app's patience are changed.
// After `expire` the next two waits, for ready and for the helper's end, run
// out at their first pause; everything else takes its real time.
let expiring = 0, skipped = 0;
const lateReady = {
  fs: { ...fs, promises: { ...fs.promises, async readFile(file, ...rest) {
    const data = await fs.promises.readFile(file, ...rest);
    return path.basename(String(file)) === 'portable-swap.ps1' ? Buffer.from(holdReady(data.toString('utf8'))) : data;
  } } },
  clock: { now: () => realClock.now() + skipped, sleep(ms) {
    if (expiring) { expiring--; skipped += 61_000; }
    return realClock.sleep(ms);
  } },
};

// --- roles ---

function run() {
  let handoff;
  const actions = {
    async install({ zip, options, late }) {
      handoff = await installPortable({ ...options, execPath: process.execPath, bytes: fs.readFileSync(zip), ...(late && lateReady) });
      return { event: 'ready', plan: handoff.plan, binding: handoff.binding };
    },
    async cancel() { return { event: 'cancelled', removed: await handoff.cancel() }; },
    commit() { handoff.commit(); process.exit(0); },
    expire() { expiring = 2; },
    quit() { process.exit(0); },
  };
  process.on('message', async message => {
    let reply;
    try { reply = await actions[message.action](message); } catch (error) {
      reply = { event: 'refused', reason: error.reason, details: error.details, stack: error.stack };
    }
    if (reply) process.send(reply);
  });
  process.on('disconnect', () => process.exit(0)); // the test is gone
}

async function relaunch(configFile) {
  const { userData, reports, healthy } = JSON.parse(fs.readFileSync(configFile, 'utf8'));
  const version = fs.readFileSync(path.join(path.dirname(process.execPath), 'resources', 'app', 'version.txt'), 'utf8');
  const nonce = process.env[BOOT_NONCE];
  const report = { version, nonce: nonce ?? null, cwd: process.cwd(), incidents: [], logs: [] };
  try {
    const maintenance = startPortableMaintenance({ execPath: process.execPath, userData, version, nonce,
      onIncident: incident => report.incidents.push(incident), log: line => report.logs.push(line) });
    await Promise.all([maintenance.started, healthy && maintenance.healthy()]);
  } catch (error) { report.error = error.stack; }
  const file = path.join(reports, `${version}.json`);
  fs.writeFileSync(`${file}.tmp`, JSON.stringify(report));
  fs.renameSync(`${file}.tmp`, file);
}

if (require.main === module) {
  const [role, ...args] = process.argv.slice(2);
  ({ run, relaunch })[role](...args);
}

module.exports = { holdReady };
