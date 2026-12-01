#!/usr/bin/env node
'use strict';
// Builds the native speech addon and copies the cdylib to
// `werkschaft-speech.node`, the file electron/speech-loader.cjs loads from
// `<resources>/native/werkschaft-speech.node`.
//
//   node native/speech/build.cjs                       # host platform
//   node native/speech/build.cjs --platform win32 --arch x64
//   node native/speech/build.cjs --out <dir> [--debug] [--dry-run]
//
// Default output: native/speech/dist/<platform>-<arch>/werkschaft-speech.node.
// Packaging copies that file to `<resources>/native/werkschaft-speech.node`
// (electron-builder `extraResources: [{ from, to: 'native/werkschaft-speech.node' }]`).
// Cargo comes from $CARGO, else PATH, else ~/.cargo/bin.
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');

const CRATE_DIR = __dirname;
const ADDON_FILE = 'werkschaft-speech.node';
const TRIPLES = {
  'darwin-arm64': 'aarch64-apple-darwin',
  'darwin-x64': 'x86_64-apple-darwin',
  'win32-x64': 'x86_64-pc-windows-msvc',
  'win32-arm64': 'aarch64-pc-windows-msvc',
  'linux-x64': 'x86_64-unknown-linux-gnu',
  'linux-arm64': 'aarch64-unknown-linux-gnu',
};

function artifactName(platform) {
  if (platform === 'darwin') return 'libwerkschaft_speech.dylib';
  if (platform === 'win32') return 'werkschaft_speech.dll';
  return 'libwerkschaft_speech.so';
}

function plan({ platform = process.platform, arch = process.arch, out, debug = false } = {}) {
  const key = `${platform}-${arch}`;
  const triple = TRIPLES[key];
  if (!triple) throw new Error(`unsupported platform ${key}`);
  const profile = debug ? 'debug' : 'release';
  const args = ['build', '--locked', '--target', triple];
  if (!debug) args.push('--release');
  const outDir = out ? path.resolve(out) : path.join(CRATE_DIR, 'dist', key);
  return {
    key,
    triple,
    args,
    artifact: path.join(CRATE_DIR, 'target', triple, profile, artifactName(platform)),
    output: path.join(outDir, ADDON_FILE),
  };
}

function findCargo(env = process.env) {
  if (env.CARGO) return env.CARGO;
  const exe = process.platform === 'win32' ? 'cargo.exe' : 'cargo';
  for (const dir of (env.PATH || '').split(path.delimiter)) {
    if (dir && fs.existsSync(path.join(dir, exe))) return path.join(dir, exe);
  }
  const home = path.join(os.homedir(), '.cargo', 'bin', exe);
  return fs.existsSync(home) ? home : exe;
}

function build(options = {}) {
  const steps = plan(options);
  const cargo = findCargo();
  if (options.dryRun) {
    console.log(`${cargo} ${steps.args.join(' ')}  (cwd ${CRATE_DIR})`);
    console.log(`copy ${steps.artifact} -> ${steps.output}`);
    return steps;
  }
  const result = spawnSync(cargo, steps.args, { cwd: CRATE_DIR, stdio: 'inherit' });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`cargo build failed (exit ${result.status})`);
  fs.mkdirSync(path.dirname(steps.output), { recursive: true });
  fs.copyFileSync(steps.artifact, steps.output);
  console.log(`wrote ${steps.output}`);
  return steps;
}

function parseArgs(argv) {
  const options = {};
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--debug') options.debug = true;
    else if (arg === '--dry-run') options.dryRun = true;
    else if (arg === '--platform' || arg === '--arch' || arg === '--out') options[arg.slice(2)] = argv[++i];
    else throw new Error(`unknown argument ${arg}`);
  }
  return options;
}

if (require.main === module) {
  try {
    build(parseArgs(process.argv.slice(2)));
  } catch (error) {
    console.error(`build.cjs: ${error.message || error}`);
    process.exit(1);
  }
}

module.exports = { build, plan, artifactName, TRIPLES, ADDON_FILE };
