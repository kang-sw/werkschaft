'use strict';
// Flat ZIP roots for the three SignPath artifact configurations. Only these
// files may cross each boundary. Windows CI checks Authenticode separately.
const fs = require('node:fs');
const path = require('node:path');
const { PLATFORMS } = require('../desktop/scripts/release.cjs');

const layouts = {
  runtime: ['ws-mcp-windows-amd64.exe', 'ws-mcp-windows-arm64.exe'],
  inner: ['werkschaft-desktop.exe', 'werkschaft-speech.node', 'uninstall.exe'],
  outer: [PLATFORMS.win32.assets['windows-x86_64-nsis'], PLATFORMS.win32.assets['windows-x86_64-msi']],
};

function checkReturned(round, directory) {
  const names = layouts[round];
  const entries = fs.readdirSync(directory, { withFileTypes: true });
  if (entries.length !== names.length || entries.some(entry =>
    !entry.isFile() || !names.includes(entry.name) || !fs.statSync(path.join(directory, entry.name)).size)) {
    throw new Error(`Expected exactly these nonempty SignPath ${round} files: ${names.join(', ')}`);
  }
  return names;
}

if (require.main === module) checkReturned(process.argv[2], process.argv[3]);
module.exports = { layouts, checkReturned };
