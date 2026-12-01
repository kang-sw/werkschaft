'use strict';
// Build-time only: hash shell inputs, never the freshly bundled daemon or
// generated artifacts. Keep release stamps out so runtime-only tags agree.
const fs = require('node:fs');
const path = require('node:path');
const { createHash } = require('node:crypto');

const desktop = path.resolve(__dirname, '..');
const SOURCE_DIRS = ['electron', 'ui', 'icons', 'installer', 'native/speech', 'scripts'];
const ROOT_FILES = ['package.json', 'package-lock.json', 'Info.plist', 'entitlements.plist', 'shell-revision.salt'];
const OUTPUT_DIRS = new Set(['node_modules', 'target', 'build', 'dist', 'generated', 'gen', 'daemon', 'runtime', 'runtime-updates', '__pycache__']);
const RUNTIME_SCRIPTS = new Set(['runtime-manifest.cjs', 'runtime-archive.cjs', 'assemble-daemon-input.cjs',
  'daemon-fixture.cjs', 'build-slot.py', 'stage-workflow-package.py', 'evaluation-feed.py']);

function shellSourceFiles(root = desktop) {
  const files = [];
  function walk(relative) {
    const dir = path.join(root, relative);
    if (!fs.existsSync(dir)) return;
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      if (entry.name.startsWith('.') || OUTPUT_DIRS.has(entry.name)) continue;
      const name = relative + '/' + entry.name;
      if (entry.isDirectory()) walk(name);
      else if (entry.isFile()) {
        if (/\.(?:test|spec)\.[^.]+$/.test(entry.name) || /^(?:tests?[-_.]|smoke-|runtime-manifest-e2e)/.test(entry.name) ||
            /\.(?:md|pyc|node|o|obj)$/.test(entry.name) || RUNTIME_SCRIPTS.has(entry.name)) continue;
        files.push(name);
      } else throw new Error('Shell sources must be regular files: ' + name);
    }
  }
  for (const dir of SOURCE_DIRS) walk(dir);
  for (const name of ROOT_FILES) if (fs.existsSync(path.join(root, name))) files.push(name);
  return files.sort();
}

function fingerprintBytes(root, name) {
  const bytes = fs.readFileSync(path.join(root, name));
  if (name !== 'package.json' && name !== 'package-lock.json') return bytes;
  const value = JSON.parse(bytes);
  // Only the app's release stamp is normalized. Dependency versions,
  // including the pinned Electron package and its lock entry, stay hashed.
  delete value.version;
  if (name === 'package.json' && value.werkschaft) delete value.werkschaft.shellRevision;
  if (name === 'package-lock.json' && value.packages?.['']) delete value.packages[''].version;
  return Buffer.from(JSON.stringify(value));
}

function shellRevision(root = desktop) {
  const hash = createHash('sha256');
  for (const name of shellSourceFiles(root)) {
    const bytes = fingerprintBytes(root, name);
    hash.update(JSON.stringify([name, bytes.length]) + '\n');
    hash.update(bytes);
  }
  return hash.digest('hex').slice(0, 16);
}

function validShellRevision(value) {
  return typeof value === 'string' && /^[0-9a-f]{16}$/.test(value);
}

module.exports = { shellSourceFiles, shellRevision, validShellRevision };
