'use strict';
// Stable Windows releases pause at two flat artifact boundaries. Signing is
// performed by the workflow; Authenticode verification also belongs there.
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const app = require('./package-app.cjs');
const win = require('./package-win.cjs');
const packaging = require('./package.cjs');
const { PLATFORMS, payloadNames, releaseVersion } = require('./release.cjs');
const { publicKey } = require('./release-signature.cjs');
const { layouts, checkReturned } = require('../../scripts/signpath-artifacts.cjs');

function validateStageOptions(options) {
  if (!options.release || !['prepare', 'package', 'finish'].includes(options.signpathStage))
    throw new Error('--signpath-stage requires --release and prepare, package or finish');
  if (options.bundles?.length) throw new Error('--signpath-stage always builds all Windows formats');
  if (options.signpathStage !== 'prepare' && (options.speechAddon || options.electronDist))
    throw new Error('Only SignPath prepare accepts --speech-addon or --electron-dist');
  if (options.signpathStage === 'prepare' && !options.speechAddon)
    throw new Error('SignPath prepare requires --speech-addon');
}

function stageConfig(options, env, platform, arch) {
  validateStageOptions(options);
  if (platform !== 'win32' || arch !== 'x64') throw new Error('SignPath stages require win32-x64');
  for (const name of ['WERKSCHAFT_SIGNPATH_DIR', 'WERKSCHAFT_DAEMON_INPUT', 'WERKSCHAFT_RELEASE_OUTPUT']) {
    if (!env[name] || !path.isAbsolute(env[name])) throw new Error(`${name} must name an absolute directory`);
  }
  const version = releaseVersion(env.WERKSCHAFT_EXPECTED_VERSION).version;
  if (!/^\d+\.\d+\.\d+$/.test(version) || env.WERKSCHAFT_EVALUATION === '1')
    throw new Error('SignPath stages require a stable production release');
  const pubkey = (env.WERKSCHAFT_UPDATER_PUBLIC_KEY || '').trim();
  publicKey(pubkey);
  if (options.signpathStage !== 'finish' &&
      (env.TAURI_SIGNING_PRIVATE_KEY || env.TAURI_SIGNING_PRIVATE_KEY_PASSWORD))
    throw new Error('Only SignPath finish may receive the private Minisign key/password');
  return { root: env.WERKSCHAFT_SIGNPATH_DIR, version, pubkey,
    daemon: env.WERKSCHAFT_DAEMON_INPUT, output: env.WERKSCHAFT_RELEASE_OUTPUT };
}

function checkChangedReturns(round, root) {
  const submitted = path.join(root, round), returned = path.join(root, `${round}-signed`);
  checkReturned(round, submitted);
  for (const name of checkReturned(round, returned)) {
    if (fs.readFileSync(path.join(submitted, name)).equals(fs.readFileSync(path.join(returned, name))))
      throw new Error(`SignPath ${round} returned unchanged artifact: ${name}`);
  }
  return returned;
}

function innerFiles(tree) {
  return [path.join(tree, win.EXE), path.join(tree, 'resources', 'native', app.SPEECH_ADDON_FILE)];
}

function saveState(config, phase) {
  // Build-local state, never a release payload or credential store.
  fs.writeFileSync(path.join(config.root, 'state.json'), JSON.stringify({ ...config, phase }) + '\n');
}

function readState(config, phase) {
  const state = JSON.parse(fs.readFileSync(path.join(config.root, 'state.json'), 'utf8'));
  if (state.phase !== phase || Object.entries(config).some(([key, value]) => state[key] !== value))
    throw new Error(`SignPath workspace does not match this ${phase} release`);
}

function verifyTree(config) {
  const tree = path.join(config.root, 'work', 'win-unpacked');
  // Compare against the original assembled input, not a newly staged copy.
  packaging.verifyWinTree(tree, config.daemon, config.version);
  for (const file of innerFiles(tree)) fs.accessSync(file);
  return tree;
}

async function prepare(config, options, { env, platform, arch, run }) {
  fs.mkdirSync(config.root); // A pre-existing workspace must never be reused.
  try {
    if (fs.existsSync(config.output)) throw new Error('WERKSCHAFT_RELEASE_OUTPUT must be fresh');
    const { dist } = app.electronDist({ explicit: options.electronDist, env });
    const { stage, selected } = packaging.stageDaemonPackage({ input: config.daemon, platform, arch });
    try {
      if (selected.contract.plugin !== 'wsflow' || selected.metadata.version !== config.version)
        throw new Error('SignPath release requires the expected assembled wsflow version');
      const work = path.join(config.root, 'work');
      fs.mkdirSync(work);
      const tree = win.assembleWinApp({ dist, work, daemon: selected.root, version: config.version,
        pubkey: config.pubkey, evaluation: false, speechAddon: options.speechAddon });
      verifyTree(config);
      const inner = path.join(config.root, 'inner');
      fs.mkdirSync(inner);
      innerFiles(tree).forEach((file, i) => fs.copyFileSync(file, path.join(inner, layouts.inner[i])));
      win.extractUninstaller({ source: tree, work, version: config.version, env, run,
        exportUninstaller: path.join(inner, layouts.inner[2]) });
      checkReturned('inner', inner);
      saveState(config, 'prepared');
      return { tree, inner };
    } finally { fs.rmSync(stage, { recursive: true, force: true, maxRetries: 5 }); }
  } catch (error) {
    fs.rmSync(config.root, { recursive: true, force: true });
    throw error;
  }
}

async function packageSigned(config, { env, run }) {
  readState(config, 'prepared');
  const signed = checkChangedReturns('inner', config.root);
  const tree = verifyTree(config);
  const uninstaller = path.join(signed, layouts.inner[2]);
  win.verifyInstaller(uninstaller, 'nsis');
  require('./windows-version-info.cjs').resources(fs.readFileSync(uninstaller));
  // Only these two first-party files return to the tree. The daemon and all
  // third-party runtime files retain the bytes assembled before submission.
  innerFiles(tree).forEach((file, i) => fs.copyFileSync(path.join(signed, layouts.inner[i]), file));
  verifyTree(config);
  const outer = path.join(config.root, 'outer');
  fs.mkdirSync(outer);
  const work = path.join(config.root, 'work');
  const portable = path.join(work, PLATFORMS.win32.assets['windows-x86_64-portable']);
  try {
    await packaging.packageWinTree(tree, { work, daemon: config.daemon, version: config.version },
      { nsis: path.join(outer, layouts.outer[0]), msi: path.join(outer, layouts.outer[1]), portable },
      { env, run, signedUninstaller: uninstaller });
    verifyTree(config);
    checkReturned('outer', outer);
    saveState(config, 'packaged');
    return { tree, outer, portable };
  } catch (error) {
    fs.rmSync(outer, { recursive: true, force: true });
    fs.rmSync(portable, { force: true });
    throw error;
  }
}

async function finish(config, env) {
  readState(config, 'packaged');
  const keys = packaging.releaseKeys(env);
  const signed = checkChangedReturns('outer', config.root);
  win.verifyInstaller(path.join(signed, layouts.outer[0]), 'nsis');
  win.verifyInstaller(path.join(signed, layouts.outer[1]), 'msi');
  verifyTree(config);
  fs.mkdirSync(config.output);
  try {
    for (const name of payloadNames('win32')) {
      const source = layouts.outer.includes(name) ? path.join(signed, name) : path.join(config.root, 'work', name);
      fs.copyFileSync(source, path.join(config.output, name), fs.constants.COPYFILE_EXCL);
    }
    await packaging.signRelease(config.output, 'win32', config.version, keys);
    saveState(config, 'finished');
    return { output: config.output };
  } catch (error) {
    fs.rmSync(config.output, { recursive: true, force: true });
    throw error;
  }
}

async function buildSignpathStage(options, { env = process.env, platform = process.platform,
  arch = process.arch, run = execFileSync } = {}) {
  const config = stageConfig(options, env, platform, arch);
  if (options.signpathStage === 'prepare') return prepare(config, options, { env, platform, arch, run });
  if (options.signpathStage === 'package') return packageSigned(config, { env, run });
  return finish(config, env);
}

module.exports = { validateStageOptions, checkChangedReturns, buildSignpathStage };
