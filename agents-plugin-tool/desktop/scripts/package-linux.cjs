'use strict';
// Linux x64 AppDir assembled from the pinned native Electron distribution.
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const app = require('./package-app.cjs');
const { validateAppImage } = require('../electron/update-appimage.cjs');
const EXE = 'werkschaft-desktop';

// AppRun launcher script embedded at the root of Werkschaft.AppDir.
//
// Sandbox posture:
// - ELECTRON_RUN_AS_NODE=1 invokes Electron as Node.js (e.g. packaged smoke
//   signature verification); skip Chromium sandbox flags so Node does not try
//   to parse them.
// - If the caller already passed --no-sandbox, forward "$@" unchanged without
//   duplicating the flag.
// - If chrome-sandbox is root-owned SUID (e.g. an extracted tree configured by
//   an administrator), let Chromium use the SUID sandbox directly.
// - Otherwise (standard AppImage squashfs/FUSE mount or unprivileged extract),
//   first check /proc/sys/kernel/{unprivileged_userns_clone,
//   apparmor_restrict_unprivileged_userns} (overridable via WS_APPRUN_PROC_SYS
//   in tests) so Ubuntu 23.10+/24.04 AppArmor restrictions on arbitrary
//   AppImage Electron binaries are never bypassed by an unconfined
//   /usr/bin/unshare profile, then probe `unshare -Ur true` when available
//   (covering container/seccomp filters and other runtime restrictions).
//   Pass --disable-setuid-sandbox when userns is permitted, or fall back to
//   --no-sandbox when userns is unavailable so Chromium does not abort.
const APP_RUN = [
  '#!/bin/sh',
  '# Werkschaft Linux AppImage launcher.',
  '# Probes unprivileged userns availability before starting Chromium:',
  '# - ELECTRON_RUN_AS_NODE set: run as Node.js without Chromium sandbox flags.',
  '# - Caller passed --no-sandbox: forward "$@" unchanged.',
  '# - Root-owned SUID chrome-sandbox present: let Chromium use the SUID sandbox.',
  '# - Unprivileged userns allowed (sysctl restriction checks + unshare -Ur true):',
  '#   pass --disable-setuid-sandbox so Chromium uses the userns sandbox.',
  '# - Userns restricted (e.g. Ubuntu 24.04 AppArmor userns, unprivileged_userns_clone=0,',
  '#   or container/seccomp): fall back to --no-sandbox instead of aborting.',
  '',
  'if [ -n "${APPDIR:-}" ]; then',
  '  appdir=$APPDIR',
  'else',
  '  case "$0" in',
  '    */*) appdir=${0%/*}; [ -n "$appdir" ] || appdir=/ ;;',
  '    *) appdir=. ;;',
  '  esac',
  '  appdir=$(CDPATH= cd -- "$appdir" && pwd)',
  'fi',
  '',
  'if [ -n "${ELECTRON_RUN_AS_NODE:-}" ]; then',
  '  exec "$appdir/werkschaft-desktop" "$@"',
  'fi',
  '',
  'for arg in "$@"; do',
  '  if [ "$arg" = "--no-sandbox" ]; then',
  '    exec "$appdir/werkschaft-desktop" "$@"',
  '  fi',
  'done',
  '',
  'has_suid_sandbox() {',
  '  [ -u "$appdir/chrome-sandbox" ] || return 1',
  '  (',
  '    set -- $(LC_ALL=C ls -ln -- "$appdir/chrome-sandbox" 2>/dev/null)',
  '    [ "${3:-}" = "0" ]',
  '  )',
  '}',
  '',
  'userns_available() {',
  '  _ws_proc_sys=${WS_APPRUN_PROC_SYS:-/proc/sys/kernel}',
  '  if [ -r "$_ws_proc_sys/unprivileged_userns_clone" ]; then',
  '    _ws_val=',
  '    read -r _ws_val < "$_ws_proc_sys/unprivileged_userns_clone" 2>/dev/null || true',
  '    [ "$_ws_val" = "0" ] && return 1',
  '  fi',
  '  if [ -r "$_ws_proc_sys/apparmor_restrict_unprivileged_userns" ]; then',
  '    _ws_val=',
  '    read -r _ws_val < "$_ws_proc_sys/apparmor_restrict_unprivileged_userns" 2>/dev/null || true',
  '    [ "$_ws_val" = "1" ] && return 1',
  '  fi',
  '  if command -v unshare >/dev/null 2>&1; then',
  '    unshare -Ur true >/dev/null 2>&1',
  '    return $?',
  '  fi',
  '  return 0',
  '}',
  '',
  'if has_suid_sandbox; then',
  '  exec "$appdir/werkschaft-desktop" "$@"',
  'fi',
  '',
  'if userns_available; then',
  '  exec "$appdir/werkschaft-desktop" --disable-setuid-sandbox "$@"',
  'fi',
  '',
  'exec "$appdir/werkschaft-desktop" --no-sandbox "$@"',
  '',
].join('\n');

function assembleLinuxApp({ dist, work, daemon, version, pubkey, evaluation, root = app.desktop, repoRoot = app.repoRoot }) {
  app.checkArchitecture(path.join(dist, 'electron'), 'linux');
  const target = path.join(work, 'Werkschaft.AppDir');
  if (fs.existsSync(target)) throw new Error(`Remove the previous app first: ${target}`);
  fs.cpSync(dist, target, { recursive: true, errorOnExist: true, force: false });
  fs.renameSync(path.join(target, 'electron'), path.join(target, EXE));
  const resources = path.join(target, 'resources');
  fs.rmSync(path.join(resources, 'default_app.asar'), { force: true });
  app.stageApp(path.join(resources, 'app'), { version, pubkey, evaluation }, root);
  require('./daemon-stage.cjs').copyPackage(daemon, path.join(resources, 'daemon'), 'bundled', 'linux');
  app.stageNotices(resources, { repoRoot });
  app.openDirectories(target);
  for (const file of [EXE, 'chrome_crashpad_handler', 'chrome-sandbox', 'resources/daemon/ws-mcp'])
    fs.chmodSync(path.join(target, file), 0o755);
  app.writeBundleType(resources, app.BUNDLE_TYPES.appimage);
  fs.copyFileSync(path.join(root, 'icons', 'icon.png'), path.join(target, 'werkschaft.png'));
  fs.writeFileSync(path.join(target, 'werkschaft.desktop'), '[Desktop Entry]\nType=Application\nName=Werkschaft\nExec=werkschaft-desktop %U\nIcon=werkschaft\nCategories=Development;\nTerminal=false\n');
  fs.writeFileSync(path.join(target, 'AppRun'), APP_RUN, { mode: 0o755 });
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
