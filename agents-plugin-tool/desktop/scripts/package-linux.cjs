'use strict';
// Linux x64 AppDir assembled from the pinned native Electron distribution.
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const app = require('./package-app.cjs');
const { validateAppImage } = require('../electron/update-appimage.cjs');
const EXE = 'werkschaft-desktop';

function assembleLinuxApp({ dist, work, daemon, version, pubkey, evaluation, root = app.desktop }) {
  app.checkArchitecture(path.join(dist, 'electron'), 'linux');
  const target = path.join(work, 'Werkschaft.AppDir');
  if (fs.existsSync(target)) throw new Error(`Remove the previous app first: ${target}`);
  fs.cpSync(dist, target, { recursive: true, errorOnExist: true, force: false });
  fs.renameSync(path.join(target, 'electron'), path.join(target, EXE));
  const resources = path.join(target, 'resources');
  fs.rmSync(path.join(resources, 'default_app.asar'), { force: true });
  app.stageApp(path.join(resources, 'app'), { version, pubkey, evaluation }, root);
  require('./daemon-stage.cjs').copyPackage(daemon, path.join(resources, 'daemon'), 'bundled', 'linux');
  app.openDirectories(target);
  for (const file of [EXE, 'chrome_crashpad_handler', 'chrome-sandbox', 'resources/daemon/ws-mcp'])
    fs.chmodSync(path.join(target, file), 0o755);
  app.writeBundleType(resources, app.BUNDLE_TYPES.appimage);
  fs.copyFileSync(path.join(root, 'icons', 'icon.png'), path.join(target, 'werkschaft.png'));
  fs.writeFileSync(path.join(target, 'werkschaft.desktop'), '[Desktop Entry]\nType=Application\nName=Werkschaft\nExec=werkschaft-desktop %U\nIcon=werkschaft\nCategories=Development;\nTerminal=false\n');
  // The squashfs mount cannot provide a root-owned SUID sandbox. Use the
  // Chromium sandbox supported on hosts with unprivileged user namespaces.
  fs.writeFileSync(path.join(target, 'AppRun'), '#!/bin/sh\nappdir=${APPDIR:-$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)}\nexec "$appdir/werkschaft-desktop" --disable-setuid-sandbox "$@"\n', { mode: 0o755 });
  return target;
}

function verifyLinuxTree(tree, daemon, version) {
  for (const file of [EXE, 'chrome_crashpad_handler', 'chrome-sandbox', 'resources/daemon/ws-mcp', 'AppRun'])
    fs.accessSync(path.join(tree, file), fs.constants.X_OK);
  app.checkArchitecture(path.join(tree, EXE), 'linux');
  app.checkArchitecture(path.join(tree, 'resources', 'daemon', 'ws-mcp'), 'linux');
  if (fs.readFileSync(path.join(tree, 'resources', 'bundle-type'), 'utf8') !== 'appimage')
    throw new Error('Linux bundle-type must be appimage');
  const manifest = JSON.parse(fs.readFileSync(path.join(tree, 'resources', 'app', 'package.json')));
  if (manifest.version !== version) throw new Error('Linux app version differs from release');
  require('./package.cjs').comparePackage(daemon, path.join(tree, 'resources', 'daemon'), 'linux');
}

function buildAppImage(tree, output, { run = execFileSync, env = process.env } = {}) {
  if (fs.existsSync(output)) throw new Error(`Archive already exists: ${output}`);
  const tool = env.WERKSCHAFT_APPIMAGETOOL || 'appimagetool';
  const runtime = env.WERKSCHAFT_APPIMAGE_RUNTIME;
  if (!runtime || !path.isAbsolute(runtime)) throw new Error('WERKSCHAFT_APPIMAGE_RUNTIME must name an absolute type-2 runtime');
  validateAppImage(fs.readFileSync(runtime));
  run(tool, ['--no-appstream', '--runtime-file', runtime, tree, output], {
    stdio: 'inherit', env: { ...env, ARCH: 'x86_64', APPIMAGE_EXTRACT_AND_RUN: '1' },
  });
  validateAppImage(fs.readFileSync(output));
  fs.chmodSync(output, 0o755);
  // Round-trip the actual squashfs payload; this does not need FUSE.
  const extracted = fs.mkdtempSync(path.join(path.dirname(tree), 'appimage-check-'));
  try {
    run(output, ['--appimage-extract'], { cwd: extracted, stdio: 'ignore' });
    const unpacked = path.join(extracted, 'squashfs-root');
    const manifest = JSON.parse(fs.readFileSync(path.join(tree, 'resources', 'app', 'package.json')));
    verifyLinuxTree(unpacked, path.join(tree, 'resources', 'daemon'), manifest.version);
  } finally { fs.rmSync(extracted, { recursive: true, force: true }); }
  return output;
}

module.exports = { EXE, assembleLinuxApp, verifyLinuxTree, buildAppImage };
