'use strict';
// Shared build-time version selection for published assets and Windows smoke.
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');

function resolveVersion(input = '', toolDir = path.resolve(__dirname, '..')) {
  let version = input.trim();
  if (!version) {
    try {
      version = execFileSync('git', ['describe', '--tags', '--exact-match'], {
        cwd: toolDir, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'],
      }).trim();
    } catch {
      const contract = JSON.parse(fs.readFileSync(path.join(toolDir, '../agents-plugin-wsflow/runtime.json'), 'utf8'));
      version = contract.plugin_version + '-dev';
    }
  }
  return version.replace(/^v/, '');
}

if (require.main === module) process.stdout.write(resolveVersion(process.argv[2]) + '\n');
module.exports = { resolveVersion };
