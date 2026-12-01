'use strict';
// Archive/helper files are opaque type-5 blobs, staged once on apply. Waiting
// and replacement run only in the detached helper after the shell quits.
const nodeFs = require('node:fs');
const path = require('node:path');
const { spawnDetached, handoffEnv, WAIT_SECONDS } = require('./update-portable.cjs');

function appImagePath({ env = process.env, fs = nodeFs } = {}) {
  const target = env.APPIMAGE;
  if (typeof target !== 'string' || !path.posix.isAbsolute(target)) return null;
  try { return fs.lstatSync(target).isFile() ? target : null; } catch { return null; }
}

function validateAppImage(bytes) {
  if (bytes.length < 64 || !bytes.subarray(0, 4).equals(Buffer.from([127, 69, 76, 70])) ||
      bytes[4] !== 2 || bytes[5] !== 1 || bytes[6] !== 1 || bytes.readUInt16LE(18) !== 62 ||
      ![2, 3].includes(bytes.readUInt16LE(16)) || !bytes.subarray(8, 11).equals(Buffer.from([65, 73, 2]))) {
    throw new Error('The update is not an x64 type-2 AppImage');
  }
}

const sh = value => `'${String(value).replace(/'/g, `'\\''`)}'`;

function appImageScript({ target, staged, backup, work, pid, waitSeconds = WAIT_SECONDS, args = [] }) {
  return `#!/bin/sh
target=${sh(target)}
staged=${sh(staged)}
backup=${sh(backup)}
work=${sh(work)}
set -- ${args.map(sh).join(' ')}
remaining=${waitSeconds}
while kill -0 ${pid} 2>/dev/null; do
  if [ "$remaining" -le 0 ]; then
    printf '%s\\n' 'Timed out waiting for Werkschaft to exit' > "$work/failure.txt"
    exit 1
  fi
  remaining=$((remaining - 1))
  sleep 1
done
launch() {
  # Mounted AppImage variables describe the exiting mount, not the new one.
  (unset APPDIR ARGV0; cd ${sh(path.posix.dirname(target))} && exec "$target" "$@") >/dev/null 2>&1 &
  child=$!
  sleep 1
  if ! kill -0 "$child" 2>/dev/null; then wait "$child"; else return 0; fi
}
if ! mv "$target" "$backup"; then
  printf '%s\\n' 'Could not back up AppImage; original unchanged' > "$work/failure.txt"
  launch "$@"
  exit 1
fi
if ! mv "$staged" "$target"; then
  if mv "$backup" "$target"; then launch "$@"; fi
  printf '%s\\n' 'AppImage replacement failed; retained recovery files' > "$work/failure.txt"
  exit 1
fi
if ! launch "$@"; then
  # Keep both copies if either recovery move fails.
  if mv "$target" "$staged" && mv "$backup" "$target"; then launch "$@"; fi
  printf '%s\\n' 'AppImage launch failed; retained recovery files' > "$work/failure.txt"
  exit 1
fi
rm -rf "$work"
`;
}

async function installAppImage({ bytes, env = process.env, fs = nodeFs, spawn, pid = process.pid, args = [], waitSeconds = WAIT_SECONDS, cwd = process.cwd() }) {
  validateAppImage(bytes);
  env = handoffEnv(env, 'linux', cwd);
  const target = appImagePath({ env, fs });
  if (!target) throw new Error('The installed AppImage path is unavailable');
  const fsp = fs.promises;
  const work = await fsp.mkdtemp(path.join(path.dirname(target), '.Werkschaft.appimage-update-'));
  try {
    const plan = { target, staged: path.join(work, 'next.AppImage'), backup: path.join(work, 'previous.AppImage'), work, pid, waitSeconds, args };
    await fsp.writeFile(plan.staged, bytes, { flag: 'wx', mode: 0o755 });
    const helper = path.join(work, 'swap.sh');
    await fsp.writeFile(helper, appImageScript(plan), { flag: 'wx', mode: 0o700 });
    await spawnDetached(spawn, '/bin/sh', [helper], { cwd: path.dirname(work), env });
    return { helper, plan };
  } catch (error) {
    await fsp.rm(work, { recursive: true, force: true }).catch(() => {});
    throw error;
  }
}

module.exports = { appImagePath, validateAppImage, appImageScript, installAppImage };
